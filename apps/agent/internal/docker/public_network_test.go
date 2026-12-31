// SPDX-License-Identifier: AGPL-3.0-or-later
package docker

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPublicNetworkIntegration(t *testing.T) {
	image := os.Getenv("ZAKURA_EGRESS_TEST_IMAGE")
	if image == "" {
		t.Skip("set ZAKURA_EGRESS_TEST_IMAGE to a local workspace image")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	run := func(args ...string) string {
		t.Helper()
		out, err := CommandContext(ctx, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %s %v", args[0], out, err)
		}
		return strings.TrimSpace(string(out))
	}
	create := func(ports ...Port) string {
		t.Helper()
		spec := RunSpec{Image: image, Name: "zakura-egress-test-" + strings.ToLower(rand.Text()), Network: publicNetwork, Restart: "no", Ports: ports}
		if len(ports) == 0 {
			spec.Env = map[string]string{"ZAKURA_ENABLE_BROWSER": "1"}
		}
		c, err := Create(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cleanup, done := context.WithTimeout(context.Background(), 25*time.Second)
			defer done()
			if err := Stop(cleanup, c.DockerID, true); err != nil {
				t.Error(err)
			}
		})
		if len(ports) > 0 && (len(c.Ports) != 1 || c.Ports[0].HostPort == 0 || c.Ports[0].HostIP != "127.0.0.1") {
			t.Fatalf("missing loopback port allocation: %+v", c.Ports)
		}
		return c.DockerID
	}
	a, b := create(), create(Port{ContainerPort: 8765, HostIP: "127.0.0.1"})
	owner := func(id string) string {
		return strings.TrimPrefix(run("inspect", "-f", "{{.HostConfig.NetworkMode}}", id), "container:")
	}
	first, second := owner(a), owner(b)
	if first == second || !fullContainerID.MatchString(first) || !fullContainerID.MatchString(second) {
		t.Fatal("expected distinct namespaces")
	}
	run("exec", "-d", b, "python3", "-m", "http.server", "8765")
	run("exec", b, "curl", "-fsS", "--retry", "4", "--retry-connrefused", "http://127.0.0.1:8765/")
	peer := run("inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", second)
	run("exec", a, "python3", "-c", `import socket,sys,errno
for ip in [sys.argv[1], '169.254.169.254', '10.0.0.1', '192.168.1.1', '172.16.0.1', '100.64.0.1']:
    sock=socket.socket(); sock.settimeout(2)
    code=sock.connect_ex((ip,8765)); sock.close()
    assert code==errno.EACCES,(ip,code)`, peer)
	run("exec", a, "sh", "-ec", `grep -Eq '^CapEff:[[:space:]]+0+$' /proc/self/status; curl -fsSI --max-time 15 https://deb.debian.org/; apt-get -qq update -o APT::Update::Error-Mode=any; apt-get -qq install -y hello; hello`)
	run("exec", a, "sh", "-ec", `timeout 30 sh -c 'until test -f /var/lib/zakura-features/.display-ready; do sleep .25; done'
curl -fsS -X PUT 'http://127.0.0.1:9222/json/new?https://example.com/' >/dev/null
timeout 30 sh -c 'until curl -fsS http://127.0.0.1:9222/json/list | grep -q "Example Domain"; do sleep .5; done'`)
	if err := Stop(ctx, a, false); err != nil {
		t.Fatal(err)
	}
	run("stop", first)
	if _, err := Start(ctx, a); err != nil {
		t.Fatal(err)
	}
	run("exec", a, "curl", "-fsSI", "--max-time", "15", "https://deb.debian.org/")
	if err := Stop(ctx, a, true); err != nil {
		t.Fatal(err)
	}
	if got := run("ps", "-aq", "--filter", "id="+first); got != "" {
		t.Fatal("orphaned namespace")
	}
	run("exec", b, "curl", "-fsS", "http://127.0.0.1:8765/")
}

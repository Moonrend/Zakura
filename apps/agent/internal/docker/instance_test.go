package docker

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestRunnerContainerScope(t *testing.T) {
	t.Setenv("ZAKURA_AGENT_LEGACY_DATA", "0")
	const one = "server-api.test-0000000000000001"
	const two = "server-api.test-0000000000000002"
	t.Setenv("ZAKURA_AGENT_INSTANCE", one)
	c := ContainerInfo{Name: engineName("same"), Labels: map[string]string{instanceLabel: one}}
	if mine, ok := scopedContainer(c); !ok || mine.Name != "same" || c.Name == "same" {
		t.Fatal("lost logical name")
	}
	for _, other := range []string{two, "api.test", ""} {
		t.Setenv("ZAKURA_AGENT_INSTANCE", other)
		if _, ok := scopedContainer(c); ok || engineName("same") == c.Name {
			t.Fatal("cross-Runner workload", other)
		}
	}
}

func TestRunnerContainerScopeIntegration(t *testing.T) {
	if os.Getenv("ZAKURA_DOCKER_LIFECYCLE_INTEGRATION") != "1" {
		t.Skip("requires a local Docker daemon and busybox:latest")
	}
	ctx := t.Context()
	image, _, err := imageID(ctx, "busybox:latest")
	if err != nil || image == "" {
		t.Fatal("cached busybox required", err)
	}
	key := strings.ToLower(rand.Text())
	spec := RunSpec{Name: "zakura-test-" + key, Image: image, Network: "none", Restart: "no", Command: []string{"sleep", "60"}, Labels: map[string]string{"zakura.scope-test": key}}
	t.Setenv("ZAKURA_AGENT_LEGACY_DATA", "0")
	var first string
	for _, scope := range []string{"server-example.test-0000000000000001", "server-example.test-0000000000000002"} {
		t.Setenv("ZAKURA_AGENT_INSTANCE", scope)
		// Each cleanup runs before its Setenv is restored, in reverse order.
		t.Cleanup(func() {
			cleanup := context.Background()
			list, err := List(cleanup, "zakura.scope-test="+key)
			if err != nil {
				t.Error(err)
				return
			}
			for _, c := range list {
				if c.Name == spec.Name && c.Labels[instanceLabel] == scope && c.Labels["zakura.scope-test"] == key {
					if err := Stop(cleanup, c.DockerID, true); err != nil {
						t.Error(err)
					}
				}
			}
		})
		c, err := Run(ctx, spec)
		if err != nil || c.Name != spec.Name || c.Labels[instanceLabel] != scope {
			t.Fatalf("scope %s create: %+v %v", scope, c, err)
		}
		list, err := List(ctx, "zakura.scope-test="+key)
		if err != nil || len(list) != 1 || list[0].DockerID != c.DockerID {
			t.Fatalf("scoped list: %+v %v", list, err)
		}
		if first != "" {
			if own, err := Inspect(ctx, spec.Name); err != nil || own.DockerID != c.DockerID {
				t.Fatalf("logical name resolved to wrong container: %v %v", own, err)
			}
			if out, _, code, err := Exec(ctx, spec.Name, []string{"echo", "ok"}, "", nil); err != nil || code != 0 || out != "ok\n" {
				t.Fatalf("own exec: %q %d %v", out, code, err)
			}
			for _, current := range []string{scope, ""} {
				t.Setenv("ZAKURA_AGENT_INSTANCE", current)
				_, inspectErr := Inspect(ctx, first)
				_, startErr := Start(ctx, first)
				_, logErr := Logs(ctx, first, 1)
				_, _, _, execErr := Exec(ctx, first, []string{"true"}, "", nil)
				for op, err := range map[string]error{
					"inspect": inspectErr, "start": startErr, "logs": logErr, "exec": execErr,
					"stop": Stop(ctx, first, false), "batch": StopRemoveAll(ctx, []string{c.DockerID, first}),
					"copy": Copy(ctx, first+":/etc/hostname", t.TempDir()),
				} {
					if !errors.Is(err, errForeignContainer) {
						t.Fatalf("%s: %s failed to reject foreign container: %v", current, op, err)
					}
				}
			}
			rows, err := inspectContainers(ctx, []string{first, c.DockerID})
			if err != nil || rows[0].Status != "running" || rows[1].Status != "running" || rows[0].Name == rows[1].Name {
				t.Fatalf("same-name interference: %+v %v", rows, err)
			}
		}
		first = c.DockerID
	}
}

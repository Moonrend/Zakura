package docker

import (
	"context"
	"encoding/json"
	"fmt"
	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestWorkspaceResources(t *testing.T) {
	t.Setenv("ZAKURA_CONTAINER_CPUS", "")
	t.Setenv("ZAKURA_CONTAINER_MEMORY", "")
	r := protocol.Resources{CPU: 500, Memory: 1024, Storage: 5}
	if err := r.Validate(true); err != nil {
		t.Fatal(err)
	}
	if args := resourceArgs(&r); !slices.Equal(args, []string{"--cpus", "0.5", "--memory", "1024m", "--memory-swap", "2048m"}) {
		t.Fatal(args)
	}
	if args := resourceArgs(nil); !slices.Equal(args, []string{"--memory", "4g", "--cpus", "2"}) {
		t.Fatal(args)
	}
	var unlimited protocol.Resources
	if len(resourceArgs(&unlimited)) != 0 || unlimited.Validate(true) == nil || unlimited.Validate(false) != nil {
		t.Fatal("unlimited policy")
	}
	for _, bad := range []string{`{}`, `{"cpuMillis":0,"memoryMiB":512}`, `{"cpuMillis":-1,"memoryMiB":0,"storageGiB":0}`, `{"cpuMillis":1000,"memoryMiB":512,"storageGiB":999999}`} {
		var x protocol.Resources
		if json.Unmarshal([]byte(bad), &x) == nil {
			t.Fatal(bad)
		}
	}
	t.Setenv("ZAKURA_CONTAINER_CPUS", "0.5")
	t.Setenv("ZAKURA_CONTAINER_MEMORY", "1g")
	if ValidateResources(r) != nil || ValidateResources(unlimited) == nil {
		t.Fatal("node caps")
	}
	r.Memory = 2048
	if ValidateResources(r) == nil {
		t.Fatal("exceeded memory cap")
	}
	r.Memory = 512
	r.CPU = 1000
	if ValidateResources(r) == nil {
		t.Fatal("exceeded CPU cap")
	}
}

func TestWorkspaceResourcesDocker(t *testing.T) {
	image := os.Getenv("ZAKURA_TEST_RESOURCE_IMAGE")
	if image == "" {
		t.Skip("set ZAKURA_TEST_RESOURCE_IMAGE for real Docker test")
	}
	ctx := context.Background()
	out, err := CommandContext(ctx, "run", "--rm", "-d", "--cap-drop=ALL", "--network=none", "--memory=1g", "--cpus=1", "--entrypoint=sleep", image, "90").Output()
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(out))
	defer CommandContext(ctx, "rm", "-f", id).Run()
	for _, r := range []protocol.Resources{{CPU: 500, Memory: 512}, {CPU: 2000, Memory: 2048}, {}, {CPU: 1000, Memory: 1024}} {
		if err := UpdateResources(ctx, id, r); err != nil {
			t.Fatal(err)
		}
		out, err := CommandContext(ctx, "inspect", "-f", "{{.HostConfig.NanoCpus}} {{.HostConfig.Memory}} {{.State.Running}}", id).Output()
		if err != nil {
			t.Fatal(err)
		}
		t.Log(string(out))
		if r.CPU != 0 && strings.TrimSpace(string(out)) != fmt.Sprintf("%d %d true", int64(r.CPU)*1000000, int64(r.Memory)<<20) {
			t.Fatal(string(out))
		}
	}
}

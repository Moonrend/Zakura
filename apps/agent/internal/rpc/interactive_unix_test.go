//go:build !windows

package rpc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDirectHostFileCommandAndTerminal(t *testing.T) {
	t.Setenv("ZAKURA_AGENT_DESKTOP", "0")
	t.Setenv("ZAKURA_SANDBOX_ENABLED", "0")
	t.Setenv("ZAKURA_DOCKER", filepath.Join(t.TempDir(), "no-docker"))
	h := New("computer", t.TempDir())
	defer h.CloseStreams()
	root := filepath.Join(h.StorageRoot, "computers", "test-runtime", "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if msg := createReceiptRPCCall(t, h, "host.fs.write", map[string]string{"root": root, "path": "/probe", "content": "host-file"}); msg.Error != "" {
		t.Fatal(msg.Error)
	}
	p := map[string]any{"executionMode": "host", "workingDir": root, "command": []string{"/bin/sh", "-c", "cat probe > result && cat result"}}
	msg := createReceiptRPCCall(t, h, "host.exec", p)
	var result struct {
		ExecutionMode, Stdout string
		Isolated              bool
	}
	if msg.Error != "" || json.Unmarshal(msg.Result, &result) != nil || result.Isolated || result.ExecutionMode != "host" || result.Stdout != "host-file" {
		t.Fatalf("direct command: %+v", msg)
	}
	if data, err := os.ReadFile(filepath.Join(root, "result")); err != nil || string(data) != "host-file" {
		t.Fatal("missing host-side result", err)
	}
	p["command"] = []string{"/bin/sh", "-c", "test -t 0 && cat result"}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan Msg, 10)
	h.Dispatch(t.Context(), Msg{ID: "start", Method: "host.pty.start", Params: raw}, func(m Msg) { events <- m })
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	var output string
	for {
		select {
		case m := <-events:
			if m.Error != "" {
				t.Fatal(m.Error)
			}
			if m.Chan == "stdout" {
				part, err := base64.StdEncoding.DecodeString(m.Data)
				if err != nil {
					t.Fatal(err)
				}
				output += string(part)
			}
			if m.Chan == "exit" {
				if output != "host-file" {
					t.Fatalf("host PTY output: %q", output)
				}
				return
			}
		case <-deadline.C:
			t.Fatalf("host PTY timed out: %q", output)
		}
	}
}

func TestDockerStdioDefaultsNonTTYAndReportsExit(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "docker")
	script := `#!/bin/sh
if [ "$1" = version ]; then printf 'test\n'; exit 0; fi
if [ "$1" = inspect ]; then
  [ "$#" = 2 ] && [ "$2" = login-container ] || exit 97
  printf '[{"Id":"login-container","Config":{"Labels":{}}}]\n'
  exit 0
fi
[ "$1" = exec ] && [ "$2" = -i ] && [ "$3" = login-container ] || exit 99
[ ! -t 0 ] && [ ! -t 1 ] || exit 98
printf '{"jsonrpc":"2.0"}\n'
exit 7
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZAKURA_DOCKER", bin)
	h := New("server", t.TempDir())
	events := make(chan Msg, 20)
	h.Dispatch(context.Background(), Msg{ID: "start", Method: "docker.exec.start", Params: json.RawMessage(`{"id":"login-container","command":["json-rpc"]}`)}, func(msg Msg) { events <- msg })
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	gotPipe, gotOutput, gotExit := false, false, false
	for !gotPipe || !gotOutput || !gotExit {
		select {
		case msg := <-events:
			if msg.Error != "" {
				t.Fatal(msg.Error)
			}
			if msg.ID == "start" {
				var out struct{ Mode string }
				_ = json.Unmarshal(msg.Result, &out)
				if out.Mode != "pipe" {
					t.Fatalf("default transport=%q", out.Mode)
				}
				gotPipe = true
			}
			if msg.Chan == "stdout" {
				data, _ := base64.StdEncoding.DecodeString(msg.Data)
				gotOutput = gotOutput || strings.Contains(string(data), `"jsonrpc":"2.0"`)
			}
			if msg.Chan == "exit" {
				data, _ := base64.StdEncoding.DecodeString(msg.Data)
				var out struct {
					ExitCode int `json:"exitCode"`
				}
				if json.Unmarshal(data, &out) != nil || out.ExitCode != 7 {
					t.Fatalf("exit=%s", data)
				}
				gotExit = true
			}
		case <-deadline.C:
			t.Fatalf("missing stream events pipe=%v output=%v exit=%v", gotPipe, gotOutput, gotExit)
		}
	}
}

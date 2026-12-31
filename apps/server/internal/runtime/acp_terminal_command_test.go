// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Agents such as Grok Build send a whole command line in terminal/create's
// command with no args: it runs through /bin/sh -c, like other ACP clients.
// command + args keeps argv; a missing program is named.
func TestACPTerminalCommandLineArgsAndMissingProgram(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	node := "node"
	store := NewStore(d)
	space, err := store.CreateSpace(context.Background(), "tenant", Space{Name: "S", WorkspaceKind: "host", RuntimeNodeID: &node, Config: json.RawMessage(`{"approvals":{"policy":"allow_all"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent(context.Background(), "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Kind: "acp"})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	started := map[string]map[string]any{}
	replies := make(chan map[string]any, 20)
	h := builtinToolHarness(t, d, "rnr_acp-terminal-command", func(method string, params map[string]any) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "sys.info":
			return map[string]any{"storageRoot": "/srv/zakura", "version": "test", "kind": "computer", "capabilities": map[string]any{"host": true}}, nil
		case "host.exec.start":
			argv := stringSlice(params["command"])
			if argv[0] == "/opt/missing" {
				return nil, errors.New(`fork/exec /opt/missing: no such file or directory`)
			}
			id := fmt.Sprintf("job-%d", len(started)+1)
			started[id] = params
			return map[string]any{"id": id}, nil
		case "host.exec.get":
			if argv := stringSlice(started[params["id"].(string)]["command"]); argv[0] == "nosuchprog" {
				return map[string]any{"stderr": `exec: "nosuchprog": executable file not found in $PATH`, "exitCode": 127}, nil
			}
			return map[string]any{"stdout": "ok\n", "exitCode": 0}, nil
		case "host.pty.write":
			raw, _ := base64.StdEncoding.DecodeString(params["base64"].(string))
			var response map[string]any
			_ = json.Unmarshal(raw, &response)
			replies <- response
			return map[string]any{}, nil
		}
		return nil, fmt.Errorf("unexpected %s", method)
	})
	runner, _ := h.hub.get("node")
	rt := &acpLiveRuntime{manager: &acpRuntimeManager{h: h}, runner: runner, tenantID: "tenant", agentID: agent.ID, spaceID: space.ID, sid: session.ID, acpSessionID: "acp-1", workingDir: "/workspace/site", processID: "adapter", writeMethod: "host.pty.write", done: make(chan struct{}), terminals: map[string]*acpTerminal{}, inbound: map[string]acpInbound{}, pending: map[string]chan acpRPCReply{}}
	t.Cleanup(func() { close(rt.done) })
	call := func(id int, method string, params map[string]any) map[string]any {
		t.Helper()
		params["sessionId"] = "acp-1"
		rt.handleCallback(method, json.RawMessage(fmt.Sprint(id)), params)
		select {
		case response := <-replies:
			return response
		case <-time.After(time.Second):
			t.Fatal("callback reply blocked")
			return nil
		}
	}
	argvOf := func(response map[string]any) ([]string, string) {
		t.Helper()
		result, _ := response["result"].(map[string]any)
		id, _ := result["terminalId"].(string)
		mu.Lock()
		defer mu.Unlock()
		if started[id] == nil {
			t.Fatalf("not started: %#v", response)
		}
		return stringSlice(started[id]["command"]), started[id]["workingDir"].(string)
	}
	line := `/usr/bin/bash -lc "ls -la /workspace && echo ok"`
	argv, cwd := argvOf(call(1, "terminal/create", map[string]any{"command": line}))
	if !slices.Equal(argv, []string{"/bin/sh", "-c", line}) || cwd != "/workspace/site" {
		t.Fatalf("command line ran as %q in %s", argv, cwd)
	}
	argv, cwd = argvOf(call(2, "terminal/create", map[string]any{"command": "printf", "args": []any{"%s", "a b"}, "cwd": "src"}))
	if !slices.Equal(argv, []string{"printf", "%s", "a b"}) || cwd != "/workspace/site/src" {
		t.Fatalf("argv %q in %s", argv, cwd)
	}
	// A missing program, reported at exit (exit 127) ...
	created := call(3, "terminal/create", map[string]any{"command": "nosuchprog"})
	id := created["result"].(map[string]any)["terminalId"].(string)
	call(4, "terminal/wait_for_exit", map[string]any{"terminalId": id})
	out := call(5, "terminal/output", map[string]any{"terminalId": id})["result"].(map[string]any)
	if out["output"] != "nosuchprog: command not found in the workspace\n" || out["exitStatus"].(map[string]any)["exitCode"] != float64(127) {
		t.Fatalf("missing program output %#v", out)
	}
	// ... or when the start fails.
	failed := call(6, "terminal/create", map[string]any{"command": "/opt/missing", "args": []any{"-v"}})
	message := fmt.Sprint(failed["error"])
	if !strings.Contains(message, "/opt/missing: command not found in the workspace") {
		t.Fatalf("missing program start error %v", failed["error"])
	}
}

func TestACPTerminalArgv(t *testing.T) {
	for command, want := range map[string][]string{
		"ls":              {"ls"},
		"/usr/bin/env":    {"/usr/bin/env"},
		"ls -la":          {"/bin/sh", "-c", "ls -la"},
		"echo $HOME":      {"/bin/sh", "-c", "echo $HOME"},
		"make&&make test": {"/bin/sh", "-c", "make&&make test"},
		"cat<in":          {"/bin/sh", "-c", "cat<in"},
	} {
		if got := acpTerminalArgv(command, nil); !slices.Equal(got, want) {
			t.Errorf("%q -> %q", command, got)
		}
	}
	if got := acpTerminalArgv("ls -la", []string{"x"}); !slices.Equal(got, []string{"ls -la", "x"}) {
		t.Errorf("args given: %q", got)
	}
}

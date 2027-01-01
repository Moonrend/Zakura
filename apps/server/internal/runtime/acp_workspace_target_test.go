// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestACPCustomRuntimeRequiresCanonicalWorkspace(t *testing.T) {
	for _, scenario := range []string{"canonical", "multiple", "foreign-tenant", "foreign-space", "incomplete", "stopped"} {
		t.Run(scenario, func(t *testing.T) {
			d := testDeps(t)
			seedTenant(t, d, "tenant")
			ctx := context.Background()
			store := NewStore(d)
			node := "node"
			space, err := store.CreateSpace(ctx, "tenant", Space{Name: "ACP target", RuntimeNodeID: &node, WorkspaceKind: "container"})
			if err != nil {
				t.Fatal(err)
			}
			a, err := store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: space.ID})
			if err != nil {
				t.Fatal(err)
			}
			session, err := store.CreateSession(ctx, "tenant", "", a.ID, Session{Kind: "acp"})
			if err != nil {
				t.Fatal(err)
			}
			container := computerContainer{DockerID: "canonical", Status: "running", Labels: map[string]string{"zakura.tenant": "tenant", "zakura.space": space.ID, "zakura.purpose": "workspace"}}
			switch scenario {
			case "foreign-tenant":
				container.Labels["zakura.tenant"] = "other"
			case "foreign-space":
				container.Labels["zakura.space"] = "other"
			case "incomplete":
				container.DockerID = ""
			case "stopped":
				container.Status = "exited"
			}
			containers := []computerContainer{container}
			if scenario == "multiple" {
				other := container
				other.DockerID = "ambiguous"
				containers = append(containers, other)
			}
			var starts atomic.Int32
			h := codemodeToolHarness(t, d, "rnr_acp_canonical", func(method string, params map[string]any, emit func(string, string, any)) (any, func()) {
				switch method {
				case "sys.info":
					return codemodeInfo(), nil
				case "docker.list":
					return containers, nil
				case "docker.exec.start":
					starts.Add(1)
					if params["id"] != "canonical" {
						t.Errorf("ACP selected wrong container: %#v", params)
					}
					return map[string]any{"id": "adapter"}, nil
				case "docker.exec.write":
					rpc := decodeCodemodeParams(params)
					result := map[string]any{}
					if rpc["method"] == "initialize" {
						init, _ := rpc["params"].(map[string]any)
						caps, _ := init["clientCapabilities"].(map[string]any)
						auth, _ := caps["auth"].(map[string]any)
						if auth["terminal"] != true {
							t.Error("custom container command did not advertise terminal login")
						}
					}
					if rpc["method"] == "session/new" {
						result["sessionId"] = "protocol-session"
					}
					return map[string]any{}, func() {
						if rpc["id"] != nil {
							emit("adapter", "stdout", map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": result})
						}
					}
				default:
					return map[string]any{"ok": true}, nil
				}
			})
			manager := newACPRuntimeManager(h)
			defer manager.closeAll()
			rt, err := manager.start(ctx, "tenant", a.ID, session.ID, "codex", "", session, map[string]any{"command": "fake-adapter", "args": []string{"--stdio"}})
			if scenario == "canonical" {
				if err != nil || rt == nil || starts.Load() != 1 || rt.workspaceContainerID != "canonical" || rt.containerID != "" {
					t.Fatalf("canonical launch starts=%d runtime=%v err=%v", starts.Load(), rt != nil, err)
				}
				rt.close(nil)
			} else if err == nil || starts.Load() != 0 {
				t.Fatalf("unverified workspace started ACP: starts=%d err=%v", starts.Load(), err)
			}
		})
	}
}

func decodeCodemodeParams(params map[string]any) map[string]any {
	raw, _ := base64.StdEncoding.DecodeString(builtinStringArg(params, "base64"))
	var message map[string]any
	_ = json.Unmarshal(raw, &message)
	return message
}

func TestACPCustomTerminalAuthBridge(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, node := NewStore(d), "node"
	space, err := store.CreateSpace(ctx, "tenant", Space{Name: "ACP", RuntimeNodeID: &node, WorkspaceKind: "container", EnableComputer: true})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := store.CreateSession(ctx, "tenant", "", agent.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"example-cli"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var starts atomic.Int32
	h := codemodeToolHarness(t, d, "rnr_acp_terminal_custom", func(method string, params map[string]any, emit func(string, string, any)) (any, func()) {
		switch method {
		case "sys.info":
			return codemodeInfo(), nil
		case "docker.list":
			return []computerContainer{{DockerID: "ws", Status: "running", Labels: map[string]string{"zakura.tenant": "tenant", "zakura.space": space.ID, "zakura.purpose": "workspace"}}}, nil
		case "docker.stop", "docker.create":
			t.Error("login changed the workspace container")
		case "docker.exec.start":
			if params["id"] != "ws" || params["workingDir"] != "/workspace" {
				t.Error("wrong workspace login target")
			}
			if params["tty"] == true {
				args, _ := json.Marshal(params["command"])
				env, _ := params["env"].(map[string]any)
				if string(args) != `["example","stdio","login","two words"]` || env["BASE"] != "kept" || env["MODE"] != "interactive" {
					t.Error("terminal did not replay the configured command with descriptor overrides")
				}
				return map[string]any{"id": "login"}, nil
			}
			return map[string]any{"id": fmt.Sprintf("proc-%d", starts.Add(1))}, nil
		case "docker.exec.write":
			id := params["id"].(string)
			if id == "login" {
				return map[string]any{}, func() { emit(id, "exit", map[string]any{"exitCode": 0}) }
			}
			rpc := decodeCodemodeParams(params)
			result := map[string]any{}
			switch rpc["method"] {
			case "initialize":
				result["authMethods"] = []any{map[string]any{"type": "terminal", "id": "interactive", "args": []string{"login", "two words"}, "env": map[string]string{"MODE": "interactive"}}}
			case "session/new":
				result["sessionId"] = "example-session"
			case "authenticate":
				t.Error("terminal login issued authenticate")
			}
			return map[string]any{}, func() { emit(id, "stdout", acpInitializeReply(rpc, result)) }
		}
		return map[string]any{"ok": true}, nil
	})
	h.acp = newACPRuntimeManager(h)
	defer h.acp.closeAll()
	setup := map[string]any{"enabled": true, "command": "example", "args": []string{"stdio"}, "env": map[string]string{"BASE": "kept", "MODE": "normal"}, "setupMode": "self"}
	if err = h.saveSpaceACP(ctx, "tenant", space.ID, map[string]any{"agents": map[string]any{"example-cli": setup}}); err != nil {
		t.Fatal(err)
	}
	if _, err = h.acp.ensure(ctx, "tenant", agent.ID, sess.ID); err != nil {
		t.Fatal(err)
	}
	attempt, err := h.resolveACPTerminalAuth(ctx, "tenant", agent.ID, sess.ID, "interactive")
	if err != nil {
		t.Fatal(err)
	}
	token, err := h.issueACPTerminalAuth(ctx, attempt, acpLoginPrincipal())
	if err != nil {
		t.Fatal(err)
	}
	attempt, err = h.consumeACPTerminalAuth(ctx, token, agent.ID, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	server, client := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	bridge := &workspaceBridge{conn: server, rw: bufio.NewReadWriter(bufio.NewReader(server), bufio.NewWriter(server))}
	go func() { defer server.Close(); h.bridgeACPTerminalAuth(ctx, bridge, attempt) }()
	reader := bufio.NewReader(client)
	if ready, err := readRunnerServerText(reader); err != nil || !strings.Contains(ready, `"type":"ready"`) {
		t.Fatal(ready, err)
	}
	writeMaskedText(t, client, `{"type":"input","data":"done"}`)
	if exit, err := readRunnerServerText(reader); err != nil || !strings.Contains(exit, `"code":0`) || starts.Load() != 2 {
		t.Fatal("missing reconnect after successful terminal login", exit, err)
	}
}

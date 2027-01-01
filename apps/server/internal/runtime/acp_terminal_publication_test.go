// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestACPLoginOAuthHomeByAdapter(t *testing.T) {
	for _, profile := range []string{"claude-code", "codex", "grok", "copilot", "kimi-code", "fx", "pi", "opencode", "gemini-cli", "cursor"} {
		t.Run(profile, func(t *testing.T) {
			h, d, space, state := acpLoginRig(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			setup := map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}
			if profile == "cursor" {
				setup["setupMode"] = "self"
			}
			if err := h.saveSpaceACP(ctx, "tenant", space.ID, map[string]any{"agents": map[string]any{profile: setup}}); err != nil {
				t.Fatal(err)
			}
			target, err := h.resolveACPLogin(ctx, "tenant", space.ID, profile)
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := h.issueACPLoginTicket(ctx, target, acpLoginPrincipal())
			if err != nil {
				t.Fatal(err)
			}
			target, err = h.consumeACPLoginTicket(ctx, ticket, space.ID, profile)
			if err != nil {
				t.Fatal(err)
			}
			server, client := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(5 * time.Second))
			bridge := &workspaceBridge{conn: server, rw: bufio.NewReadWriter(bufio.NewReader(server), bufio.NewWriter(server))}
			go func() { defer server.Close(); h.bridgeACPLogin(ctx, bridge, target) }()
			reader := bufio.NewReader(client)
			ready, err := readRunnerServerText(reader)
			if err != nil || !strings.Contains(ready, `"interactiveLogin":"`+profile+`"`) {
				t.Fatal(ready, err)
			}
			state.mu.Lock()
			var env map[string]any
			for _, call := range state.calls {
				if call.method == "docker.create" {
					env = call.params["env"].(map[string]any)
				}
			}
			state.exit = map[string]any{"exitCode": 0}
			state.mu.Unlock()
			home, _ := env["HOME"].(string)
			if home == "" || profile == "gemini-cli" && env["NO_BROWSER"] != "true" {
				t.Fatal("missing login environment")
			}
			if profile == "cursor" && (!strings.Contains(ready, `"autoBoot":false`) || env["NO_OPEN_BROWSER"] != "1" || env["AGENT_CLI_CREDENTIAL_STORE"] != "file") {
				t.Fatal("Cursor should run one headless CLI login with file storage")
			}
			// A successful CLI can use a keychain, an unknown file format or a new path.
			if agent, ok := acpRegistryAgentFor(profile); ok && agent.Auth.Account.Credential != "" && profile != "pi" {
				state.home.mu.Lock()
				state.home.put(strings.TrimPrefix(home, "/workspace")+"/"+agent.Auth.Account.Credential, "opaque\x00storage")
				state.home.mu.Unlock()
			}
			writeMaskedText(t, client, `{"type":"input","data":"done"}`)
			result, err := readRunnerServerText(reader)
			if err != nil || !strings.Contains(result, `"code":0`) {
				t.Fatal(result, err)
			}
			fresh := &handler{deps: d, store: NewStore(d), hub: h.hub}
			b, err := fresh.lookupACPHome(ctx, target.runner, target.exec, target.setup, target.ticket.Principal, false)
			if err != nil || b.candidate {
				t.Fatal("account not found after restart", err)
			}
			next, err := fresh.prepareACPFilesTracked(ctx, target.runner, target.exec, profile, target.setup, "", acpManagedFS{binding: b, launch: true})
			if err != nil || next["HOME"] != home {
				t.Fatal("different account selected after restart", err)
			}
			if profile == "cursor" && (next["AGENT_CLI_CREDENTIAL_STORE"] != "file" || next["XDG_CONFIG_HOME"] != env["XDG_CONFIG_HOME"]) {
				t.Fatal("Cursor runtime did not reuse the CLI credential store")
			}
			state.mu.Lock()
			defer state.mu.Unlock()
			for _, call := range state.calls {
				if call.method == "host.fs.read" || call.method == "host.fs.managedRead" || call.method == "host.fs.write" {
					if !strings.HasSuffix(call.params["path"].(string), "/"+acpManagedManifest) {
						t.Fatalf("unexpected CLI file access via %s", call.method)
					}
				}
			}
		})
	}
}

// Drive the real one-use ticket, websocket bridge, SQL writer lease and
// restart lookup. Only the Runner's filesystem and CLI are simulated.
func TestACPLoginOfficialTerminalPublication(t *testing.T) {
	h, d, space, state := acpLoginRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var active string
	for _, scenario := range []string{"success", "nonzero", "missing-exit", "malformed-exit", "missing-file", "empty-token", "insecure", "disconnect", "switch", "cleanup-failed"} {
		t.Run(scenario, func(t *testing.T) {
			target, err := h.resolveACPLogin(ctx, "tenant", space.ID, "codex")
			if err != nil {
				t.Fatal(err)
			}
			token, err := h.issueACPLoginTicket(ctx, target, acpLoginPrincipal())
			if err != nil {
				t.Fatal(err)
			}
			target, err = h.consumeACPLoginTicket(ctx, token, space.ID, "codex")
			if err != nil {
				t.Fatal(err)
			}
			server, client := net.Pipe()
			defer client.Close()
			defer server.Close()
			_ = client.SetDeadline(time.Now().Add(4 * time.Second))
			bridge := &workspaceBridge{conn: server, rw: bufio.NewReadWriter(bufio.NewReader(server), bufio.NewWriter(server))}
			done := make(chan struct{})
			go func() { defer close(done); defer server.Close(); h.bridgeACPLogin(ctx, bridge, target) }()
			reader := bufio.NewReader(client)
			ready, err := readRunnerServerText(reader)
			if err != nil || !strings.Contains(ready, `"autoBoot":false`) {
				t.Fatal("browser must not run a second login command", err)
			}
			state.mu.Lock()
			var dir string
			var command any
			for _, call := range state.calls {
				switch call.method {
				case "docker.create":
					dir = call.params["env"].(map[string]any)["CODEX_HOME"].(string)
				case "docker.exec.start":
					command = call.params["command"]
				}
			}
			state.failCleanup = scenario == "cleanup-failed"
			state.exit = map[string]any{"exitCode": 0}
			switch scenario {
			case "nonzero":
				state.exit["exitCode"] = 7
			case "missing-exit":
				delete(state.exit, "exitCode")
			case "malformed-exit":
				state.exit["exitCode"] = "0"
			}
			state.mu.Unlock()
			if fmt.Sprint(command) != fmt.Sprint(acpLoginCommand("codex")) || !strings.Contains(fmt.Sprint(command), "exec codex login --device-auth") || dir == "" || dir == active {
				t.Fatal("wrong command or reused active directory")
			}
			state.home.mu.Lock()
			name := strings.TrimPrefix(dir, "/workspace") + "/auth.json"
			if scenario != "missing-file" {
				state.home.put(name, `{"auth_mode":"chatgpt","tokens":{"access_token":"fixture"}}`)
			}
			if scenario == "empty-token" {
				state.home.put(name, `{"tokens":{"access_token":""}}`)
			}
			if scenario == "insecure" {
				state.home.modes[name] = "-rw-r--r--"
			}
			state.home.mu.Unlock()
			var result struct {
				Type string
				Code *int
			}
			if scenario == "disconnect" {
				_ = client.Close()
			} else {
				writeMaskedText(t, client, `{"type":"input","data":"done"}`)
				text, e := readRunnerServerText(reader)
				if e != nil || json.Unmarshal([]byte(text), &result) != nil {
					t.Fatal("terminal did not report an outcome", e)
				}
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("bridge not closed")
			}
			var locks int
			if err = d.DB.QueryRow(`SELECT count(*) FROM acp_profile_auth_locks WHERE space_id=?`, space.ID).Scan(&locks); err != nil {
				t.Fatal(err)
			}
			if locks != 0 {
				t.Fatal("terminal blocked retry")
			}
			if scenario == "success" || scenario == "switch" || scenario == "missing-file" || scenario == "empty-token" || scenario == "insecure" {
				if result.Type != "exit" || result.Code == nil || *result.Code != 0 {
					t.Fatal("login configuration was not saved", result.Type)
				}
				active = dir
			} else if scenario == "nonzero" {
				if result.Type != "exit" || result.Code == nil || *result.Code != 7 {
					t.Fatal("nonzero status lost")
				}
			} else if scenario != "disconnect" && result.Type != "error" {
				t.Fatal("unconfirmed login reported success")
			}
			fresh := &handler{deps: d, store: NewStore(d), hub: h.hub}
			b, err := fresh.lookupACPHome(ctx, target.runner, target.exec, target.setup, target.ticket.Principal, false)
			if err != nil || b.candidate {
				t.Fatal("restart lost signed account", err)
			}
			env, err := fresh.prepareACPFilesTracked(ctx, target.runner, target.exec, "codex", target.setup, "", acpManagedFS{binding: b, launch: scenario != "cleanup-failed", preflight: scenario == "cleanup-failed"})
			if err != nil || env["CODEX_HOME"] != active {
				t.Fatal("restart selected wrong account", err)
			}
			state.mu.Lock()
			defer state.mu.Unlock()
			if !state.failCleanup && len(state.containers) != 0 {
				t.Fatal("login container leaked")
			}
		})
		if t.Failed() {
			return
		}
	}
}

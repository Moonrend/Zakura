// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func acpLoginLabels(t acpLoginTicket, name string) map[string]string {
	return map[string]string{"zakura.purpose": "acp-login", "zakura.tenant": t.Tenant, "zakura.space": t.Space, "zakura.computer": t.Computer, "zakura.adapter": t.Profile, "zakura.login": name, acpInstanceLabel: acpProcessInstance}
}

func (h *handler) startACPLogin(ctx context.Context, target *acpLoginTarget, name string, pending *bool) (string, error) {
	b, err := h.lookupACPHome(ctx, target.runner, target.exec, target.setup, target.ticket.Principal, true)
	if err != nil {
		return "", err
	}
	target.binding = b
	env, err := h.prepareACPFilesTracked(ctx, target.runner, target.exec, target.ticket.Profile, target.setup, "", acpManagedFS{binding: b, launch: true})
	if err != nil {
		return "", err
	}
	switch acpAdapterID(target.ticket.Profile) {
	case "gemini-cli":
		env["NO_BROWSER"] = "true"
	case "cursor":
		env["NO_OPEN_BROWSER"] = "1"
	}
	if target.exec.workspace != nil {
		target.streamOwner, err = workspaceStreamOwner(ctx, target.runner)
		if err != nil {
			return "", err
		}
	}
	pullCtx, cancelPull := context.WithTimeout(ctx, computerImagePullTimeout)
	defer cancelPull()
	if runCtx := h.deps.RunContext(); runCtx != nil {
		stop := context.AfterFunc(runCtx, cancelPull)
		defer func() { _ = stop() }()
	}
	if err = ensureACPAdapterImage(pullCtx, target.runner, target.image); err != nil {
		return "", err
	}
	var container acpSidecarContainer
	// The adapter PID1 waits on its open stdin. Login happens in a distinct exec
	// TTY; JSON-RPC attach remains non-TTY. No socket, ports, privilege or arbitrary
	// host path is granted, and no runtime/chat container is reused or removed.
	*pending = true
	err = h.createWorkspaceSidecar(pullCtx, target.runner, target.exec, map[string]any{
		"name": name, "image": target.image, "stdinOpen": true, "restart": "no", "workingDir": "/workspace", "env": env,
		"labels": acpLoginLabels(target.ticket, name),
	}, &container)
	if err != nil {
		return "", err
	}
	if container.DockerID == "" {
		return "", errors.New("login container unavailable")
	}
	return container.DockerID, nil
}

func (h *handler) bridgeACPLogin(ctx context.Context, bridge *workspaceBridge, target *acpLoginTarget) {
	ticket := target.ticket
	ctx, finish, err := h.attachProfileLogin(ctx, ticket)
	if err != nil {
		_ = bridge.write(0x1, acpAuthErrorFrame(err, "terminal login"))
		return
	}
	defer finish()
	defer context.AfterFunc(ctx, func() { _ = bridge.conn.Close() })()
	unblock, err := h.acp.drainProfile(ctx, ticket.Tenant, ticket.Space, ticket.Profile, nil)
	if err != nil {
		// No sidecar was created; release only this consumed ticket.
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = h.releaseACPAuthLock(release, ticket.Tenant, ticket.Space, ticket.Profile, ticket.Nonce)
		_ = bridge.write(0x1, acpAuthErrorFrame(err, "terminal login"))
		return
	}
	defer unblock()
	name := "zakura-acp-login-" + acpLoginDigest([]byte(target.ticket.Nonce))[:24]
	cleanupKnown, remoteStarted := true, false
	exited := make(chan *int, 1)
	command := acpLoginCommand(ticket.Profile)
	defer func() {
		var code *int
		var failure error
		if remoteStarted && h.cleanupACPLoginContainer(ctx, target, name, cleanupKnown) != nil {
			failure = errACPCleanupUnconfirmed
		} else if ctx.Err() == nil {
			select {
			case code = <-exited:
				if code == nil || *code < 0 {
					failure = errACPManagedConflict
				} else if *code == 0 {
					verify, stop := context.WithTimeout(ctx, acpLoginHandshake)
					failure = h.confirmTerminalHome(verify, target)
					stop()
				}
			default:
			}
		}
		releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.releaseACPAuthLock(releaseCtx, ticket.Tenant, ticket.Space, ticket.Profile, ticket.Nonce); err != nil {
			failure = errACPAuthLockLost
		}
		if failure != nil {
			raw, _ := json.Marshal(map[string]any{"type": "error", "message": acpLoginStartMessage(failure, "未能确认登录，已保留原登录。请重试。")})
			_ = bridge.write(0x1, raw)
		} else if code != nil {
			raw, _ := json.Marshal(map[string]any{"type": "exit", "code": code})
			_ = bridge.write(0x1, raw)
		}
	}()
	setupCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	container, err := h.startACPLogin(setupCtx, target, name, &remoteStarted)
	cancel()
	if err != nil {
		// A timed-out create or credential write may still complete remotely.
		cleanupKnown = !remoteStarted
		message := acpLoginStartMessage(err, "ACP login terminal could not start")
		raw, _ := json.Marshal(map[string]any{"type": "error", "message": message})
		_ = bridge.write(0x1, raw)
		return
	}
	var started struct {
		ID   string `json:"id"`
		Mode string `json:"mode"`
	}
	if err = h.executionRemote(target.runner, target.exec).call(ctx, "docker.exec.start", map[string]any{"id": container, "command": command, "workingDir": "/workspace", "tty": true, "cols": 80, "rows": 24}, &started); err != nil || started.ID == "" {
		_ = bridge.write(0x1, acpAuthErrorFrame(err, "terminal login"))
		return
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = target.closeStream(closeCtx, started.ID)
	}()
	unsubscribe := target.runner.onStream(started.ID, func(channel string, data []byte) {
		switch channel {
		case "stdout":
			raw, _ := json.Marshal(map[string]any{"type": "output", "data": string(data)})
			if bridge.write(0x1, raw) != nil {
				_ = bridge.conn.Close()
			}
		case "error":
			_ = bridge.write(0x1, acpAuthErrorFrame(errors.New("runtime node agent is offline"), "terminal login"))
			_ = bridge.conn.Close()
		case "exit":
			code := acpTerminalExitCode(data)
			select {
			case exited <- code:
			default:
			}
			_ = bridge.conn.SetReadDeadline(time.Now())
		}
	})
	defer unsubscribe()
	// Recheck membership/config periodically while an authorized shell is open.
	// A revoked key/member cannot retain an indefinite long-running session.
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
				if _, err := h.workspaceTicketActor(watchCtx, target.ticket); err != nil {
					_ = bridge.conn.Close()
					return
				}
				if h.renewACPAuthLock(watchCtx, target.ticket.Tenant, target.ticket.Space, target.ticket.Profile, target.ticket.Nonce, acpLoginSessionLimit) != nil {
					_ = bridge.conn.Close()
					return
				}
				current, e := h.resolveACPLogin(watchCtx, target.ticket.Tenant, target.ticket.Space, target.ticket.Profile)
				if e != nil || current.ticket.ConfigHash != target.ticket.ConfigHash || current.ticket.Node != target.ticket.Node || current.ticket.Computer != target.ticket.Computer {
					_ = bridge.conn.Close()
					return
				}
			}
		}
	}()
	ready, _ := json.Marshal(map[string]any{"type": "ready", "command": ticket.Profile, "autoBoot": command[0] == "bash", "interactiveLogin": acpAdapterID(ticket.Profile)})
	if bridge.write(0x1, ready) != nil {
		return
	}
	for {
		opcode, payload, err := readWSFrameSized(bridge.rw.Reader, 64<<10)
		if err != nil || opcode == 0x8 {
			return
		}
		if opcode == 0x9 {
			if bridge.write(0xA, payload) != nil {
				return
			}
			continue
		}
		if opcode != 0x1 {
			continue
		}
		var message struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		if json.Unmarshal(payload, &message) != nil {
			continue
		}
		switch message.Type {
		case "input":
			err = h.executionRemote(target.runner, target.exec).call(ctx, "docker.exec.write", map[string]any{"id": started.ID, "base64": base64.StdEncoding.EncodeToString([]byte(message.Data))}, nil)
		case "resize":
			if message.Cols < 1 || message.Rows < 1 || message.Cols > 1000 || message.Rows > 1000 {
				continue
			}
			err = h.executionRemote(target.runner, target.exec).call(ctx, "docker.exec.resize", map[string]any{"id": started.ID, "cols": message.Cols, "rows": message.Rows}, nil)
		}
		if err != nil {
			return
		}
	}
}

// Decoding a string into *int may allocate a zero value even on error.
// Only an explicit numeric exit status can acknowledge the command.
func acpTerminalExitCode(data []byte) *int {
	var status struct {
		ExitCode *int `json:"exitCode"`
	}
	if json.Unmarshal(data, &status) != nil {
		return nil
	}
	return status.ExitCode
}

func acpLoginCommand(profile string) []string {
	if acpAdapterID(profile) == "cursor" {
		// The registry installs the CLI outside the container's default PATH.
		return []string{"/opt/zakura/acp/bin/cursor-agent", "login"}
	}
	agent, _ := acpRegistryAgentFor(profile)
	switch agent.Auth.Account.Login {
	case "claude-token":
		// The agent SDK bundles a platform-specific Claude executable outside PATH.
		return []string{"sh", "-c", `umask 077; if command -v claude >/dev/null; then exec claude auth login --claudeai; fi; exec /usr/local/lib/node_modules/@agentclientprotocol/claude-agent-acp/node_modules/@anthropic-ai/claude-agent-sdk-linux-*/claude auth login --claudeai`}
	case "gemini":
		return []string{"sh", "-c", `umask 077; exec gemini`}
	case "pi":
		return []string{"sh", "-c", `umask 077; exec pi --no-session`}
	case "codex-device":
		// codex-acp 2.x images install the Codex CLI on PATH (registry
		// extraPackages); 1.x images only had the adapter's private copy.
		return []string{"sh", "-c", `umask 077; if command -v codex >/dev/null; then exec codex login --device-auth; fi; exec /usr/local/lib/node_modules/@agentclientprotocol/codex-acp/node_modules/.bin/codex login --device-auth`}
	case "opencode-auth":
		return []string{"opencode", "auth", "login"}
	case "fx-login":
		return []string{"fx", "login"}
	case "kiro-login":
		return []string{"kiro-cli", "login"}
	case "grok-device":
		return []string{"grok", "login", "--device-auth"}
	case "kimi":
		return []string{"kimi", "login"}
	case "hermes":
		return []string{"hermes", "model"}
	case "copilot":
		return []string{"copilot", "login", "--device-code"}
	default:
		return []string{"bash", "--noprofile", "--norc", "-i"}
	}
}

func (h *handler) confirmTerminalHome(ctx context.Context, target *acpLoginTarget) error {
	t, b := target.ticket, target.binding
	if b == nil || !b.native || t.Principal != b.principal {
		return errACPManagedConflict
	}
	actor, err := h.workspaceTicketActor(ctx, t)
	if err != nil {
		return errACPAuthLockLost
	}
	ctx = httpx.WithPrincipal(ctx, actor)
	current, err := h.resolveACPLogin(ctx, t.Tenant, t.Space, t.Profile)
	if err != nil || current.runner != target.runner || current.ticket.ConfigHash != t.ConfigHash || current.ticket.Node != t.Node || current.ticket.Computer != t.Computer {
		return errACPAuthLockLost
	}
	return h.confirmACPHome(ctx, b, t.Nonce)
}

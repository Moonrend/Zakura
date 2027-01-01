// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// These are untrusted, user-clicked links. Never fetch them on the server or
// include a challenge in the conversation snapshot, events or diagnostics.
func acpBrowserURL(raw string) bool {
	u, ok := mcpSafeElicitationURL(raw)
	if !ok || u.Port() != "" || strings.ContainsAny(raw, "\\\x00") {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	return strings.Contains(host, ".") && !strings.HasSuffix(host, ".localhost") && net.ParseIP(host) == nil
}

func (reg *acpLoginRegistry) offerLoginLink(ctx context.Context, s *acpLoginSession, uri, code, challenge string, accepted chan string) bool {
	if !acpBrowserURL(uri) {
		return false
	}
	reg.Lock()
	defer reg.Unlock()
	if ctx.Err() != nil || s.view.Status != acpLoginPending || s.accepted != nil || (s.view.VerificationURI != "" && accepted == nil && code == "") {
		return false
	}
	s.view.VerificationURI, s.view.UserCode, s.view.ChallengeID = uri, code, challenge
	s.accepted = accepted
	select {
	case <-s.urlReady:
	default:
		close(s.urlReady)
	}
	return true
}

func (h *handler) openACPLoginChallenge(w http.ResponseWriter, r *http.Request) {
	if !h.requireACPLoginManage(w, r) {
		return
	}
	key, err := h.loginScope(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	var body struct{ AttemptID, ChallengeID, Action string }
	if httpx.DecodeJSON(r, &body) != nil || body.ChallengeID == "" || body.Action != "" && body.Action != "accept" && body.Action != "decline" && body.Action != "cancel" {
		httpx.Error(w, 400, "challengeId required")
		return
	}
	h.logins.Lock()
	s := h.logins.items[key]
	ok := s != nil && s.view.AttemptID == body.AttemptID && s.public().ChallengeID == body.ChallengeID && s.accepted != nil
	if ok {
		if body.Action == "" {
			body.Action = "accept"
		}
		s.accepted <- body.Action
		if body.Action != "accept" {
			s.view.VerificationURI = ""
		}
		s.accepted = nil
		s.view.ChallengeID = ""
	}
	h.logins.Unlock()
	if !ok {
		httpx.Error(w, 409, "登录请求已变更，请重新检查登录。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// An agent can ask to open a URL before session/new succeeds. Consent belongs
// to the user who initiated this login, never to a shared timeline card.
func (rt *acpLiveRuntime) elicitLoginLink(ctx context.Context, s *acpLoginSession, id json.RawMessage, params map[string]any) {
	h := rt.manager.h
	accepted := make(chan string, 1)
	uri, _ := params["url"].(string)
	action := "cancel"
	if h.logins.offerLoginLink(ctx, s, uri, "", h.store.id(), accepted) {
		select {
		case action = <-accepted:
		case <-ctx.Done():
		case <-s.done:
		}
		h.logins.Lock()
		if s.accepted == accepted {
			s.accepted = nil
			s.view.ChallengeID, s.view.VerificationURI = "", ""
		}
		h.logins.Unlock()
	}
	_ = rt.respond(id, map[string]any{"action": action}, nil)
}

func (rt *acpLiveRuntime) authenticateRPC(ctx context.Context, method string, s *acpLoginSession) error {
	if s != nil {
		watch, stop := context.WithCancel(ctx)
		defer stop()
		rt.forwardLoginBrowser(watch, s)
		rt.mu.Lock()
		rt.loginPrompt = &acpLoginPrompt{session: s, ctx: watch}
		rt.mu.Unlock()
		defer func() {
			rt.mu.Lock()
			rt.loginPrompt = nil
			rt.mu.Unlock()
		}()
	}
	var result map[string]any
	if err := rt.call(ctx, "authenticate", map[string]any{"methodId": method}, &result); err != nil {
		return err
	}
	if result == nil {
		return errors.New("ACP authenticate returned no result object")
	}
	return nil
}

type acpLoginPrompt struct {
	request string
	session *acpLoginSession
	ctx     context.Context
	line    string
}

// Some headless programs print an authorization instruction and keep the
// authenticate request open. Read complete lines only, scoped to this RPC.
// Never mix device challenges into the diagnostic tail.
var acpLoginInstruction = regexp.MustCompile(`(?i)\b(?:visit|open|authorize|authenticate|sign in|log in|login|verification|device)\b[^\r\n]{0,120}?(https://[^\s<>"'\x1b]+)`)

func (rt *acpLiveRuntime) handleACPStderr(data []byte) {
	rt.mu.Lock()
	prompt := rt.loginPrompt
	if prompt == nil {
		rt.mu.Unlock()
		rt.stderr.append(data)
		return
	}
	text := prompt.line + string(data)
	end := strings.LastIndexByte(text, '\n') + 1
	prompt.line = text[max(end, len(text)-8192):]
	rt.mu.Unlock()
	if match := acpLoginInstruction.FindStringSubmatch(text[:end]); match != nil {
		rt.manager.h.logins.offerLoginLink(prompt.ctx, prompt.session, match[1], "", "", nil)
	}
}

// Some agent methods invoke the OS browser and wait for confirmation inside
// authenticate. Give headless registry images a temporary xdg-open only when
// missing. Never modify a shared workspace, a warm shell, or a host's PATH.
// Keep the URL in a private directory outside the mounted credential HOME.
const acpInstallLoginBrowser = `set -eu
command -v xdg-open >/dev/null && exit 0
umask 077
dir=$(mktemp -d /tmp/acp-browser.XXXXXXXXXX)
printf '%s\n' '#!/bin/sh' 'umask 077' "dir=$dir" 'printf "%s" "$1" > "$dir/url.tmp" && mv "$dir/url.tmp" "$dir/url"' > "$dir/open"
chmod 700 "$dir/open"
ln -s "$dir/open" /opt/zakura/acp/bin/xdg-open || { rm -f "$dir/open"; rmdir "$dir"; exit 0; }
printf '%s' "$dir"`

const acpReadLoginBrowser = `if [ -f "$1/url" ]; then head -c 4097 "$1/url"; fi`

const acpRemoveLoginBrowser = `set -eu
link=/opt/zakura/acp/bin/xdg-open
if [ "$(readlink "$link")" = "$1/open" ]; then rm -f "$link"; fi
rm -f "$1/open" "$1/url.tmp" "$1/url"
rmdir "$1" || :`

func (rt *acpLiveRuntime) forwardLoginBrowser(ctx context.Context, s *acpLoginSession) {
	if rt.containerID == "" || rt.shell != nil || rt.homeBinding == nil || !rt.homeBinding.candidate {
		return
	}
	exec := func(ctx context.Context, script string, args ...string) string {
		var result struct{ Stdout string }
		cmd := append([]string{"sh", "-c", script, "acp-login"}, args...)
		if rt.workspaceRemote().call(ctx, "docker.exec", map[string]any{"id": rt.containerID, "command": cmd, "timeoutMs": 3000, "maxOutputBytes": 4097}, &result) != nil {
			return ""
		}
		return result.Stdout
	}
	install, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	dir := exec(install, acpInstallLoginBrowser)
	suffix, ok := strings.CutPrefix(dir, "/tmp/acp-browser.")
	if !ok || len(suffix) != 10 || strings.ContainsAny(suffix, "/\x00") {
		return
	}
	go func() {
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			exec(cleanup, acpRemoveLoginBrowser, dir)
		}()
		// docker.exec holds the runner's workspace lock. Never sleep inside it
		// while waiting for the adapter to receive the authenticate request.
		read, stop := context.WithTimeout(ctx, acpLoginURLWait)
		defer stop()
		for delay := 250 * time.Millisecond; ; delay = min(2*delay, 2*time.Second) {
			select {
			case <-read.Done():
				return
			case <-s.urlReady:
				return
			case <-time.After(delay):
			}
			if uri := exec(read, acpReadLoginBrowser, dir); uri != "" {
				rt.manager.h.logins.offerLoginLink(ctx, s, uri, "", "", nil)
				return
			}
		}
	}()
}

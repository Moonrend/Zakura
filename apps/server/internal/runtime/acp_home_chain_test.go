// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// Simulated registry adapter. It only accepts the device issuer fixture's
// credentials at the actual container's CODEX_HOME, never a test-supplied path.
func (r *deviceTestRig) chatRPC(method string, params map[string]any, emit func(string, string, any)) (any, func()) {
	switch method {
	case "docker.images":
		return []any{}, nil
	case "docker.create":
		env, _ := params["env"].(map[string]any)
		dir, _ := env["CODEX_HOME"].(string)
		r.fs.mu.Lock()
		raw := r.fs.files[strings.TrimPrefix(dir, "/workspace")+"/auth.json"]
		r.fs.mu.Unlock()
		var auth struct {
			Tokens struct {
				Access string `json:"access_token"`
			} `json:"tokens"`
		}
		if dir != fmt.Sprint(env["HOME"])+"/.codex" || json.Unmarshal([]byte(raw), &auth) != nil || auth.Tokens.Access != "access-secret" {
			return errors.New("device login missing at runtime"), nil
		}
		r.launchVerified.Store(true)
		return map[string]any{"dockerId": "test-adapter"}, nil
	case "docker.attach":
		return map[string]any{"id": "adapter-stream"}, nil
	case "docker.exec.write":
		raw, _ := base64.StdEncoding.DecodeString(fmt.Sprint(params["base64"]))
		var rpc struct {
			ID     any
			Method string
		}
		if json.Unmarshal(raw, &rpc) != nil {
			return errors.New("invalid ACP frame"), nil
		}
		return map[string]any{"ok": true}, func() {
			if rpc.ID == nil {
				return
			}
			result := map[string]any{}
			switch rpc.Method {
			case "initialize":
				result["authenticated"] = r.launchVerified.Load()
				result["agentCapabilities"] = map[string]any{}
			case "session/new":
				result["sessionId"] = "simulated"
			case "session/prompt":
				emit("adapter-stream", "stdout", map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "simulated", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "fixture first reply"}}}})
				result["stopReason"] = "end_turn"
			}
			emit("adapter-stream", "stdout", map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
		}
	}
	return map[string]any{"ok": true}, nil
}

func TestACPHomeDeviceGrantToFirstReply(t *testing.T) {
	r := newDeviceTestRig(t)
	r.complete(t, r.start(t))
	r.adapter.Store(true)
	h := r.h
	h.acp = newACPRuntimeManager(h)
	defer h.acp.closeAll()
	ctx, cancel := context.WithTimeout(httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", UserID: "user", Role: "owner"}), 10*time.Second)
	defer cancel()
	a, err := h.store.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: r.space.ID})
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.store.CreateSession(ctx, "tenant", "", a.ID, Session{Kind: "acp", Origin: json.RawMessage(`{"acpProfileId":"codex"}`)})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := h.acp.ensure(ctx, "tenant", a.ID, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !r.launchVerified.Load() || rt.homeBinding.candidate || rt.homeBinding.actor != acpSpaceHomeActor(r.space.ID) || rt.homeBinding.principal != "user:user" {
		t.Fatal("wrong login selected")
	}
	other := httpx.WithPrincipal(ctx, httpx.Principal{TenantID: "tenant", UserID: "other", Role: "owner"})
	if _, err = h.acp.ensure(other, "tenant", a.ID, s.ID); err == nil {
		t.Fatal("shared live runtime crossed account boundary")
	}
	root := strings.TrimPrefix(rt.homeBinding.fs.home, "/workspace")
	credential := root + "/.codex/auth.json"
	journal := root + "/.codex/sessions/test.jsonl"
	r.fs.put(journal, "retained")
	r.fs.put(credential, strings.Replace(r.fs.files[credential], "access-secret", "rotated", 1))
	run, err := h.store.StartRun(ctx, "tenant", a.ID, s.ID, "hello", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = rt.prompt(ctx, run.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	if b := r.home(t, "user:user", nil); b.candidate || b.fs.home != "/workspace"+root || r.fs.files[journal] != "retained" {
		t.Fatal("rotation lost the signed HOME")
	}
	r.fs.put(credential, "opaque CLI storage")
	if b := r.home(t, "user:user", nil); b.candidate || b.fs.home != "/workspace"+root {
		t.Fatal("CLI file format changed the selected account directory")
	}
	events, err := h.store.ListEvents(ctx, "tenant", a.ID, s.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "assistant_message" && strings.Contains(string(event.Payload), "fixture first reply") {
			return
		}
	}
	t.Fatal("first reply was not persisted")
}

func TestACPHomeCancelWhilePersisting(t *testing.T) {
	for _, action := range []string{"cancel", "replace"} {
		t.Run(action, func(t *testing.T) { checkACPHomeInterruptedSave(t, action) })
	}
}

func checkACPHomeInterruptedSave(t *testing.T, action string) {
	r := newDeviceTestRig(t)
	ctx := context.Background()
	r.complete(t, r.start(t))
	before := r.home(t, "user:user", nil)
	a, err := r.h.startDeviceLogin(ctx, "user", "tenant", r.space.ID, "codex", true)
	if err != nil {
		t.Fatal(err)
	}
	r.advance(6 * time.Second)
	r.blockWrite = make(chan struct{})
	r.resumeWrite = make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := r.h.pollACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, "codex", a.AttemptID)
		done <- err
	}()
	select {
	case <-r.blockWrite:
	case <-time.After(5 * time.Second):
		t.Fatal("save did not start")
	}
	var replacement *acpLoginTarget
	if action == "replace" {
		// A terminal on another handler must fence the device save before the
		// runner acknowledges it. The test runner handles one RPC at a time.
		fresh := &handler{deps: r.h.deps, store: r.h.store, hub: r.h.hub}
		var ticket string
		replacement, err = fresh.resolveACPLogin(ctx, "tenant", r.space.ID, "codex")
		if err == nil {
			ticket, err = fresh.issueACPLoginTicket(ctx, replacement, acpLoginPrincipal())
		}
		if err == nil {
			replacement, err = fresh.consumeACPLoginTicket(ctx, ticket, r.space.ID, "codex")
		}
	} else {
		err = r.h.cancelACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, "codex", a.AttemptID)
	}
	close(r.resumeWrite)
	if err != nil {
		t.Fatal(err)
	}
	if err = <-done; !errors.Is(err, errACPDeviceConflict) {
		t.Fatal("late writer was not fenced", err)
	}
	if action == "replace" {
		if token, kind := authLockOwner(t, r.h.deps, r.space.ID, "codex"); token != replacement.ticket.Nonce || kind != "terminal" {
			t.Fatal("old writer changed the replacement attempt")
		}
		if err := r.h.releaseACPAuthLock(ctx, "tenant", r.space.ID, "codex", replacement.ticket.Nonce); err != nil {
			t.Fatal(err)
		}
	}
	assertACPHomeReleased(t, r)
	if r.home(t, "user:user", nil).fs.home != before.fs.home || r.start(t).Status != "success" {
		t.Fatal("cancellation changed active login")
	}
}

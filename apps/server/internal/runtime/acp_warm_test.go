// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func TestACPWarmDomain(t *testing.T) {
	t.Setenv("ZAKURA_ACP_WARM_SLOTS", "1")
	p := newACPWarmPool()
	runner := &runnerSession{done: make(chan struct{})}
	remote := &remoteWorkspace{runner: runner}
	actor := httpx.Principal{TenantID: "tenant", UserID: "user", SessionID: "login"}
	ctx := httpx.WithPrincipal(context.Background(), actor)
	exec := &resolvedExecution{spaceID: "space"}
	exec.computer.ID = "computer"
	exec.computer.TenantID = "tenant"
	space := Space{ID: "space", WorkspaceGeneration: 1}
	agent := Agent{ID: "agent", SpaceID: space.ID}
	sess := Session{ID: "session", AgentID: agent.ID, CreatedByUserID: optionalString(actor.UserID)}
	setup := acpSetup{ID: "codex", SetupMode: "oauth", ModelProvider: "native"}
	image := "sha256:" + strings.Repeat("a", 64)
	cwd := "/workspace"
	env := map[string]string{}
	var files [32]byte
	get := func() *acpShell {
		return p.candidate(ctx, remote, exec, space, agent, sess, setup, image, cwd, env, files)
	}
	slot := get()
	if slot == nil {
		t.Fatal("eligible shell rejected")
	}
	sess.ID = "another"
	if get().key != slot.key {
		t.Fatal("compatible session missed")
	}
	changed := func(field string) {
		t.Helper()
		if c := get(); c != nil && c.key == slot.key {
			t.Fatalf("reused after %s change", field)
		}
	}
	actor.SessionID = "different"
	ctx = httpx.WithPrincipal(ctx, actor)
	changed("login")
	actor.SessionID = "login"
	actor.APIKey = true
	ctx = httpx.WithPrincipal(ctx, actor)
	changed("credential type")
	actor.APIKey = false
	actor.TenantID = "other"
	ctx = httpx.WithPrincipal(ctx, actor)
	changed("tenant")
	actor.TenantID = "tenant"
	actor.UserID = "other"
	ctx = httpx.WithPrincipal(ctx, actor)
	changed("user")
	actor.UserID = "user"
	ctx = httpx.WithPrincipal(ctx, actor)
	ctx = context.WithValue(ctx, disabledToolsKey{}, map[string]bool{"shell_exec": true})
	changed("tools")
	ctx = httpx.WithPrincipal(context.Background(), actor)
	remote.runner = &runnerSession{}
	changed("runner connection")
	remote.runner = runner
	agent.Config = raw(map[string]bool{"enableTools": false})
	changed("agent policy")
	agent.Config = nil
	space.WorkspaceGeneration++
	changed("workspace generation")
	space.WorkspaceGeneration--
	sess.ID = acpTaskPrefix + "task"
	changed("task")
	sess.ID = "another"
	cwd = "/workspace/project"
	changed("cwd")
	cwd = "/workspace"
	setup.Command = "custom"
	changed("command")
	setup.Command = ""
	env["X"] = "1"
	changed("environment")
	delete(env, "X")
	files[0] = 1
	changed("OAuth credential")
	files[0] = 0
	image = "sha256:" + strings.Repeat("b", 64)
	changed("digest")
	if !p.put(slot) || p.put(&acpShell{key: slot.key}) {
		t.Fatal("slot bound violated")
	}
	// A full pool keeps the most recent domain (e.g. the latest project).
	other := get()
	if !p.put(other) || len(p.idle) != 1 || p.take(slot.key) != nil || p.take(other.key) != other {
		t.Fatal("LRU did not evict the oldest slot")
	}
	if !p.put(slot) {
		t.Fatal("cannot park after eviction")
	}
	var hits atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if p.take(slot.key) != nil {
				hits.Add(1)
			}
		}()
	}
	wg.Wait()
	if hits.Load() != 1 {
		t.Fatal("non-exclusive lease")
	}
	next := &acpShell{key: slot.key}
	if !p.put(next) {
		t.Fatal("cannot park")
	}
	p.evict(slot)
	if p.take(slot.key) != next {
		t.Fatal("old timer removed newer lease")
	}
	close(runner.done)
	if p.put(next) {
		t.Fatal("parked after disconnect")
	}
}

func TestACPWarmIdentityAndAbsence(t *testing.T) {
	s := &acpShell{id: strings.Repeat("b", 64), name: "unique", key: acpShellKey{tenant: "t", space: "space", computer: "c", image: "digest"}}
	c := acpSidecarContainer{DockerID: s.id, Name: s.name, Image: "digest", Status: "running", ACPShellHealthy: true, Labels: map[string]string{"zakura.acp-shell": "v1", "zakura.purpose": "acp-adapter", "zakura.tenant": "t", "zakura.space": "space", "zakura.computer": "c"}}
	if !s.matches(c) {
		t.Fatal("healthy shell rejected")
	}
	c.Status = "exited"
	if s.matches(c) || !s.owns(c) {
		t.Fatal("stopped shell admitted")
	}
	c.Status = "running"
	c.ACPShellHealthy = false
	if s.matches(c) {
		t.Fatal("missing mount checks")
	}
	c.ACPShellHealthy = true
	for k, v := range c.Labels {
		delete(c.Labels, k)
		if s.owns(c) {
			t.Fatalf("missing %s", k)
		}
		c.Labels[k] = v
	}
	if s.absent(context.DeadlineExceeded) || s.absent(errors.New("docker inspect: error: no such object: another")) || !s.absent(errors.New("docker inspect: Error: No such object: "+s.id)) {
		t.Fatal("incorrect absence classification")
	}
}

func TestACPHungPromptRetiresStream(t *testing.T) {
	for _, mode := range []string{"cancel", "timeout", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			started := make(chan struct{}, 2)
			fake := &fakeACPAdapter{onRPC: func(_ string, msg map[string]any, send func(any)) bool {
				if msg["method"] == "session/prompt" {
					started <- struct{}{}
					return true
				}
				return false
			}}
			m, agent, sess := acpAuthHarness(t, fake)
			ctx := context.Background()
			rt, err := m.ensure(ctx, "tenant", agent.ID, sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			run, err := m.h.store.StartRun(ctx, "tenant", agent.ID, sess.ID, "work", nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			budget := 5 * time.Second
			if mode == "timeout" {
				budget = 300 * time.Millisecond
			}
			request, cancel := context.WithTimeout(ctx, budget)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- rt.prompt(request, run.ID, "once") }()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("missing prompt")
			}
			if err := rt.patch(ctx, map[string]any{"modelId": "large"}); err == nil || !strings.Contains(err.Error(), "active") {
				t.Fatalf("patch did not reject active turn: %v", err)
			}
			switch mode {
			case "cancel":
				cancel()
			case "disconnect":
				fake.mu.Lock()
				conn := fake.conn
				fake.mu.Unlock()
				_ = conn.Close()
			}
			select {
			case err := <-result:
				if err == nil {
					t.Fatal("unknown outcome became a success")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("stuck prompt")
			}
			rt.handleUpdate(map[string]any{"sessionId": "acp-session-1", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "late"}}})
			if state := rt.snapshot(); state["state"] != "error" {
				t.Fatal(state)
			}
			rt.mu.Lock()
			defer rt.mu.Unlock()
			if rt.assistant.Len() != 0 || len(rt.pending) != 0 || len(started) != 0 {
				t.Fatal("replayed request or accepted late update")
			}
		})
	}
}

func TestACPRejectedMethodsOnlyFallbackBeforeExecution(t *testing.T) {
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, errors.New("disconnect"), &acpRPCError{Code: -32603}, &acpRPCError{Code: -32000}} {
		if acpMethodRejected(err) {
			t.Errorf("unsafe fallback for %v", err)
		}
	}
	if !acpMethodRejected(&acpRPCError{Code: -32601}) {
		t.Fatal("legacy unsupported method cannot fall back")
	}
}

func TestACPExistingDecisionAndLateLoadDoNotRestart(t *testing.T) {
	var sessions atomic.Int32
	fake := &fakeACPAdapter{onRPC: func(_ string, rpc map[string]any, send func(any)) bool {
		switch rpc["method"] {
		case "session/new":
			sessions.Add(1)
		case "session/load":
			send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "error": map[string]any{"code": -32603, "message": "uncertain failure"}})
			return true
		}
		return false
	}}
	m, a, s := acpAuthHarness(t, fake)
	ctx := context.Background()
	stale := context.WithValue(ctx, acpExistingOnlyKey{}, true)
	if _, err := m.ensure(stale, "tenant", a.ID, s.ID); err == nil || fake.has("initialize") {
		t.Fatal("stale decision launched adapter")
	}
	rt, err := m.ensure(ctx, "tenant", a.ID, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.close(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ensure(stale, "tenant", a.ID, s.ID); err == nil {
		t.Fatal("stale decision reopened adapter")
	}
	if _, err := m.ensure(ctx, "tenant", a.ID, s.ID); err == nil || sessions.Load() != 1 || fake.loadCount() != 1 {
		t.Fatalf("load error triggered new session: %v, news=%d loads=%d", err, sessions.Load(), fake.loadCount())
	}
}

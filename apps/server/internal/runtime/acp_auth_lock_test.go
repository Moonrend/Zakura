// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestACPAuthLockFencesProfileWriters(t *testing.T) {
	d := testDeps(t)
	h := &handler{deps: d, store: NewStore(d)}
	ctx := context.Background()
	if err := h.acquireACPAuthLock(ctx, "tenant", "space", "codex", "terminal-pending", "first", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := h.acquireACPAuthLock(ctx, "tenant", "space", "codex", "device", "second", time.Minute); !errors.Is(err, errACPAuthBusy) {
		t.Fatalf("overlapping login accepted: %v", err)
	}
	if err := h.renewACPAuthLock(ctx, "tenant", "space", "codex", "second", time.Minute); !errors.Is(err, errACPAuthLockLost) {
		t.Fatalf("foreign renewal accepted: %v", err)
	}
	if err := h.releaseACPAuthLock(ctx, "tenant", "space", "codex", "second"); err != nil {
		t.Fatal(err)
	}
	if err := h.renewACPAuthLock(ctx, "tenant", "space", "codex", "first", time.Minute); err != nil {
		t.Fatalf("foreign release removed owner: %v", err)
	}
	if _, err := d.DB.ExecContext(ctx, `UPDATE acp_profile_auth_locks SET expires_at=0`); err != nil {
		t.Fatal(err)
	}
	if err := h.renewACPAuthLock(ctx, "tenant", "space", "codex", "first", time.Minute); !errors.Is(err, errACPAuthLockLost) {
		t.Fatalf("expired owner resurrected: %v", err)
	}
	if err := h.acquireACPAuthLock(ctx, "tenant", "space", "codex", "device", "second", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := h.releaseACPAuthLock(ctx, "tenant", "space", "codex", "first"); err != nil {
		t.Fatal(err)
	}
	if err := h.renewACPAuthLock(ctx, "tenant", "space", "codex", "second", time.Minute); err != nil {
		t.Fatalf("stale owner removed replacement: %v", err)
	}
	if err := h.acquireACPAuthLock(ctx, "tenant", "other", "codex", "terminal", "third", time.Minute); err != nil {
		t.Fatalf("unrelated Space blocked: %v", err)
	}
}

func TestACPTransientAuthLockWaitsForActiveProtocolAndFailsFastOnUncertain(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := &handler{deps: d, store: NewStore(d)}
	ctx := context.Background()
	space, err := h.store.CreateSpace(ctx, "tenant", Space{Name: "S", WorkspaceKind: "host"})
	if err != nil {
		t.Fatal(err)
	}

	lease, err := h.acquireSpaceInfrastructure(ctx, "tenant", space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.acquireACPAuthLock(ctx, "tenant", space.ID, "codex", "protocol", "owner-1", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := lease.bindSharedProfile(ctx, "codex"); err != nil {
		t.Fatal(err)
	}

	go func() {
		time.Sleep(180 * time.Millisecond)
		_ = h.releaseACPAuthLock(ctx, "tenant", space.ID, "codex", "owner-1")
		lease.release()
	}()

	if err := h.acquireACPTransientAuthLock(ctx, "tenant", space.ID, "codex", "protocol", "owner-2", time.Minute); err != nil {
		t.Fatalf("expected transient protocol lock to wait and succeed, got %v", err)
	}
	if err := h.releaseACPAuthLock(ctx, "tenant", space.ID, "codex", "owner-2"); err != nil {
		t.Fatal(err)
	}

	// Uncertain quarantined protocol lock must fail fast without waiting 15s.
	quarantineLease, err := h.acquireSpaceInfrastructure(ctx, "tenant", space.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.acquireACPAuthLock(ctx, "tenant", space.ID, "codex", "protocol", "quarantined", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := quarantineLease.bindSharedProfile(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	_ = quarantineLease.uncertain(errors.New("remote write unconfirmed"))
	quarantineLease.release()

	start := time.Now()
	if err := h.acquireACPTransientAuthLock(ctx, "tenant", space.ID, "codex", "protocol", "blocked", time.Minute); !errors.Is(err, errACPAuthBusy) {
		t.Fatalf("expected quarantined protocol lock to return errACPAuthBusy, got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("quarantined protocol lock should fail fast, took %v", time.Since(start))
	}
}

func TestNormalizeACPAuthMethodsCursorRequiresCLILogin(t *testing.T) {
	raw := []any{
		map[string]any{"id": "cursor_login", "name": "Cursor Login"},
		map[string]any{"id": "other", "type": "agent"},
	}
	methods := normalizeACPAuthMethods("cursor", "image", raw)
	if len(methods) != 1 || methods[0].(map[string]any)["id"] != "other" {
		t.Fatalf("unexpected Cursor methods: %#v", methods)
	}
	if len(normalizeACPAuthMethods("cursor", "", raw)) != 2 || len(normalizeACPAuthMethods("other", "image", raw)) != 2 {
		t.Fatal("filtered an unrelated adapter")
	}
	if got := strings.Join(acpLoginCommand("cursor.p-0123456789abcdef"), " "); got != "/opt/zakura/acp/bin/cursor-agent login" {
		t.Fatalf("Cursor login command = %q", got)
	}
}

func TestNormalizeACPAuthMethodsFiltersHeadlessCodexContainerMethods(t *testing.T) {
	raw := []any{
		map[string]any{"id": "chatgpt", "name": "Log in with ChatGPT"},
		map[string]any{"id": "openai-api-key", "name": "Use OPENAI_API_KEY", "type": "agent"},
		map[string]any{"id": "tty", "name": "Device Login", "type": "terminal"},
	}
	filtered := normalizeACPAuthMethods("codex", "ghcr.io/moonrend/acp-registry/codex-acp:1.10.0", raw)
	if len(filtered) != 1 || filtered[0].(map[string]any)["id"] != "tty" {
		t.Fatalf("expected only terminal method for containerized codex, got %#v", filtered)
	}
	unfilteredHost := normalizeACPAuthMethods("codex", "", raw)
	if len(unfilteredHost) != 3 {
		t.Fatalf("expected custom host adapter methods to remain intact, got %#v", unfilteredHost)
	}
	unfilteredClaude := normalizeACPAuthMethods("claude-code", "ghcr.io/moonrend/acp-registry/claude-code:1.0.0", raw)
	if len(unfilteredClaude) != 3 {
		t.Fatalf("expected non-codex methods to remain intact, got %#v", unfilteredClaude)
	}
}

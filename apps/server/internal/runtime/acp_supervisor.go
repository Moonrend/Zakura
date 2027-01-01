// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"
)

// A session has one startup (starting) and one published generation (runtimes).
// Retirement stops admission but lets the current operation receive its replies.
// Only close sets retiring, revokes callbacks and closes done. Calling close a
// second time joins the same cleanup, including its error, before replacement.
var errACPCredentialBusy = fmt.Errorf("%w: credentials are in use, retry when the profile is idle", errACPRuntimeBusy)

// errACPTurnRunning is the only refusal caused by work: a member's turn (or a
// form, terminal or tool call of one) is still running on the profile.
var errACPTurnRunning = fmt.Errorf("%w: a turn is running", errACPCredentialBusy)

// How long a credential change waits for standbys, unused drafts and
// conversations that are still starting to stop (a variable for tests).
var acpDrainStopWait = 30 * time.Second

// Installed at initialization by the configuration provider. The input is the
// resolved launch profile. No raw credential goes into runtime snapshots.
var acpLaunchFingerprint func(profile map[string]any) string

// Sessions on one Space profile share the same on-disk HOME. The durable lock
// also checks workspace instance and generation before allowing a writer.
type acpProfileKey struct{ tenant, space, profile string }

func (rt *acpLiveRuntime) profileKey() acpProfileKey {
	return acpProfileKey{rt.tenantID, rt.spaceID, rt.profileID}
}

func (rt *acpLiveRuntime) isClosed() bool {
	select {
	case <-rt.done:
		return true
	default:
		return false
	}
}

// Recheck after obtaining authMu. A pointer obtained from ensure just before
// a drain or retirement is not permission to start a new operation.
func (rt *acpLiveRuntime) beginOperation() bool {
	if !rt.authMu.TryLock() {
		return false
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.leases != 0 || rt.retired.Load() || rt.retiring.Load() || rt.isClosed() {
		rt.authMu.Unlock()
		return false
	}
	rt.leases++
	return true
}

func (rt *acpLiveRuntime) endOperation() {
	rt.mu.Lock()
	rt.leases--
	rt.authMu.Unlock()
	rt.mu.Unlock()
	rt.touchIdle()
}

func (rt *acpLiveRuntime) releaseLease() {
	rt.mu.Lock()
	rt.leases--
	rt.mu.Unlock()
	rt.touchIdle()
}

// The caller holds rt.mu. A form remains outstanding after its callback
// returns, and a terminal can outlive the request that created it.
func (rt *acpLiveRuntime) quietLocked() bool {
	return rt.leases == 0 && rt.noWorkLocked()
}

func (rt *acpLiveRuntime) noWorkLocked() bool {
	for _, child := range rt.subagents {
		if child.active() {
			return false
		}
	}
	return rt.currentRunID == "" && len(rt.pending) == 0 && len(rt.inbound) == 0 && len(rt.terminals) == 0 && len(rt.callbackSlots) == 0
}

func (rt *acpLiveRuntime) closeRetired() error {
	if rt.isClosed() {
		return rt.close(nil)
	}
	rt.mu.Lock()
	if !rt.retired.Load() || !rt.quietLocked() || rt.retiring.Swap(true) {
		rt.mu.Unlock()
		return errACPRuntimeBusy
	}
	rt.mu.Unlock()
	// Exactly one caller claimed the idle generation. A concurrent reconnect
	// or rejected operation can still briefly hold authMu. Don't lose the last
	// wake-up or block an admission check waiting for that lock.
	if !rt.authMu.TryLock() {
		go func() {
			rt.authMu.Lock()
			defer rt.authMu.Unlock()
			_ = rt.close(nil)
		}()
		return errACPRuntimeBusy
	}
	defer rt.authMu.Unlock()
	return rt.close(nil)
}

// Deletion is allowed to force-close a busy process. Keep it visible to Drain
// until the remote close is confirmed, and never remove a newer generation.
func (m *acpRuntimeManager) closeAndForget(rt *acpLiveRuntime, reason error) {
	if rt.close(reason) != nil {
		return
	}
	key := rt.tenantID + "\x00" + rt.sid
	m.mu.Lock()
	if m.runtimes[key] == rt {
		delete(m.runtimes, key)
	}
	m.mu.Unlock()
}

func (rt *acpLiveRuntime) streamEnded(channel string) {
	reason := errors.New("ACP adapter stream failed")
	if channel == "exit" {
		reason = errors.New("ACP adapter exited")
	} else if !rt.runner.online() {
		reason = errors.New("ACP runner disconnected")
	}
	if tail := rt.stderr.summary(); tail != "" && !rt.retiring.Load() {
		slog.Warn("ACP stream ended", "session", rt.sid, "profile", rt.profileID, "reason", reason, "stderr", tail)
	}
	_ = rt.close(reason)
}

// Only a dedicated adapter container proves that detached children are gone.
// A successful PTY close in a shared workspace does not establish that.
func (rt *acpLiveRuntime) closeQuiesced(reason error) (bool, error) {
	err := rt.close(reason)
	return err == nil && rt.containerID != "", err
}

// retireProfileProcesses invalidates old credentials without interrupting a
// running turn. An in-flight start must not publish an obsolete generation.
func (m *acpRuntimeManager) retireProfileProcesses(tenant, space, profile string, reason error, except ...*acpLiveRuntime) int {
	if m == nil {
		return 0
	}
	key := acpProfileKey{tenant, space, profile}
	m.mu.Lock()
	var targets []*acpLiveRuntime
	for _, rt := range m.runtimes {
		if rt.profileKey() == key && !slices.Contains(except, rt) && !rt.isClosed() && !rt.retired.Swap(true) {
			targets = append(targets, rt)
		}
	}
	count := len(targets)
	for _, flight := range m.starting {
		// A chat start can itself settle a pending device login while it is
		// acquiring the writer claim. It has not read the old HOME or started
		// an adapter; it will launch against the newly committed credentials.
		if flight.tenantID == tenant && flight.spaceID == space && flight.profileID == profile && !flight.retired && !flight.claiming.Load() {
			flight.retired = true
			count++
		}
	}
	m.mu.Unlock()
	for _, rt := range targets {
		// endOperation and callback completion retry this for busy runtimes.
		go rt.closeRetired()
	}
	if count != 0 && reason != nil {
		slog.Info("Retiring ACP runtimes", "space", space, "profile", profile, "count", count, "reason", acpRedactSecrets(reason.Error()))
	}
	return count
}

func (m *acpRuntimeManager) checkLaunch(ctx context.Context, rt *acpLiveRuntime) error {
	if !rt.retired.Load() && acpLaunchFingerprint != nil && rt.launchFingerprint != "" {
		profile, err := m.h.acpProfile(ctx, rt.tenantID, rt.agentID, rt.profileID)
		if err != nil {
			return err
		}
		if acpLaunchFingerprint(profile) != rt.launchFingerprint {
			rt.retired.Store(true)
		}
	}
	if rt.retired.Load() {
		return rt.closeRetired()
	}
	return nil
}

// A drain holds off new starts through the credential write. Never wait for
// an active turn or start, or close half a profile before discovering one.
// The caller owns keep's exclusive operation lease for the protocol RPC.
func (m *acpRuntimeManager) drainProfile(ctx context.Context, tenant, space, profile string, keep *acpLiveRuntime) (func(), error) {
	return m.drainProfiles(ctx, map[acpProfileKey]bool{{tenant, space, profile}: true}, keep)
}

// A settings save can rotate several profiles in a single CAS. Reserve them
// together. Display names, approval rules and installation logs are not launch
// inputs and must not interrupt work or prevent a security policy update.
func changedACPProfiles(tenant, space string, before, after map[string]acpSetup) map[acpProfileKey]bool {
	changed := make(map[acpProfileKey]bool)
	for id, a := range before {
		b, ok := after[id]
		if !ok || a.Enabled != b.Enabled || a.SetupMode != b.SetupMode || a.ModelProvider != b.ModelProvider ||
			a.Command != b.Command || a.PinnedVersion != b.PinnedVersion || !slices.Equal(a.Args, b.Args) ||
			!maps.Equal(a.Env, b.Env) || !maps.Equal(a.Managed, b.Managed) {
			changed[acpProfileKey{tenant, space, id}] = true
		}
	}
	for id := range after {
		if _, ok := before[id]; !ok {
			changed[acpProfileKey{tenant, space, id}] = true
		}
	}
	return changed
}

func (m *acpRuntimeManager) drainProfiles(ctx context.Context, keys map[acpProfileKey]bool, keep *acpLiveRuntime) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m == nil || len(keys) == 0 {
		return func() {}, nil
	}
	// Standbys hold no work: stop them (waiting for a confirmed exit) before
	// credentials change and bring them back once the change is done. No
	// standby starts in between.
	pool := m.standbys()
	replacing := len(keys) == 1
	for key := range keys {
		replacing = replacing && replacingACPLogin(ctx, key)
	}
	pool.pause(keys)
	stopCtx, stopCancel := context.WithTimeout(ctx, acpDrainStopWait)
	defer stopCancel()
	restart, err := pool.stopProfiles(stopCtx, keys)
	restarted := false
	defer func() {
		if !restarted { // refused: nothing changes
			pool.resume(keys)
			if len(restart) > 0 {
				go pool.restart(restart)
			}
		}
	}()
	if err != nil {
		m.reconcileCleanupLater(keys)
		if !replacing || stopCtx.Err() != nil {
			return nil, errors.Join(errACPCleanupUnconfirmed, err)
		}
	}
	// Resolving the initial profile can itself repair its stored launch
	// settings. Only that exact pre-launch caller may pass its own start.
	resolving, _ := ctx.Value(acpStartupKey{}).(*acpRuntimeStart)
	for {
		m.mu.Lock()
		for key := range keys {
			if m.drains[key] || m.stopped {
				m.mu.Unlock()
				return nil, errACPCredentialBusy
			}
		}
		// A conversation that is still starting becomes an idle draft (closed
		// below) or fails: wait for it instead of refusing.
		var wait chan struct{}
		for _, flight := range m.starting {
			if flight != resolving && keys[acpProfileKey{flight.tenantID, flight.spaceID, flight.profileID}] {
				wait = flight.done
				break
			}
		}
		if wait == nil {
			break // m.mu stays held
		}
		m.mu.Unlock()
		select {
		case <-wait:
		case <-stopCtx.Done():
			return nil, errACPCredentialBusy
		}
	}
	var held, closing []*acpLiveRuntime
	refuseWith := func(reason error) (func(), error) {
		for _, rt := range held {
			rt.mu.Unlock()
			rt.authMu.Unlock()
		}
		m.mu.Unlock()
		return nil, reason
	}
	refuse := func() (func(), error) { return refuseWith(errACPCredentialBusy) }
	for _, rt := range m.runtimes {
		if rt == keep || !keys[rt.profileKey()] {
			continue
		}
		if rt.isClosed() {
			// done revokes callbacks, but an existing tool may still be
			// unwinding. Don't drain across its lease. Join cleanup below.
			if !rt.mu.TryLock() {
				return refuse()
			}
			busy := rt.leases != 0 || len(rt.callbackSlots) != 0
			rt.mu.Unlock()
			if busy {
				return refuse()
			}
			closing = append(closing, rt)
			continue
		}
		if !rt.authMu.TryLock() {
			// An operation (a turn, or another login step) holds it.
			return refuseWith(errACPTurnRunning)
		}
		if !rt.mu.TryLock() {
			rt.authMu.Unlock()
			return refuse()
		}
		held = append(held, rt)
		if !rt.quietLocked() {
			return refuseWith(errACPTurnRunning)
		}
	}
	// Check the kept process last while every sibling is reserved. The
	// caller holds its exclusive lease, but a form or terminal can outlive
	// the previous turn. Keep callback admission frozen through the commit.
	if keep != nil {
		if !keys[keep.profileKey()] || !keep.mu.TryLock() {
			return refuse()
		}
		if keep.leases != 1 || !keep.noWorkLocked() || keep.retired.Load() || keep.retiring.Load() || keep.isClosed() {
			busy := !keep.noWorkLocked()
			keep.mu.Unlock()
			if busy {
				return refuseWith(errACPTurnRunning)
			}
			return refuse()
		}
	}
	if m.drains == nil {
		m.drains = make(map[acpProfileKey]bool)
	}
	maps.Copy(m.drains, keys)
	if keep != nil {
		keep.mu.Unlock()
	}
	for _, rt := range held {
		rt.retired.Store(true)
		rt.mu.Unlock()
		rt.authMu.Unlock()
	}
	m.mu.Unlock()
	restarted = true
	release := sync.OnceFunc(func() {
		m.mu.Lock()
		for key := range keys {
			delete(m.drains, key)
		}
		m.mu.Unlock()
		pool.resume(keys)
		if len(restart) > 0 {
			go pool.restart(restart)
		}
	})
	// Close in parallel outside m.mu. If the caller times out the block stays
	// up until all cleanups finish. A new login uses a fresh credential directory.
	all := append(held, closing...)
	results := make(chan error, len(all))
	for _, rt := range all {
		go func() { results <- rt.close(nil) }()
	}
	var cleanup error
	for i := range all {
		select {
		case err := <-results:
			cleanup = errors.Join(cleanup, err)
		case <-ctx.Done():
			go func() {
				for range all[i:] {
					<-results
				}
				release()
			}()
			return nil, ctx.Err()
		}
	}
	if cleanup != nil && replacing {
		m.reconcileCleanupLater(keys)
		cleanup = nil
	}
	if cleanup != nil || ctx.Err() != nil {
		release()
		if cleanup != nil {
			m.reconcileCleanupLater(keys)
			if !errors.Is(cleanup, errACPCleanupUnconfirmed) {
				cleanup = errors.Join(errACPCleanupUnconfirmed, cleanup)
			}
		}
		return nil, errors.Join(cleanup, ctx.Err())
	}
	return release, nil
}

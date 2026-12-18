// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import "context"

// Device credentials are not generated API-key files and must never be entered
// into the cleanup manifest. An existing OAuth credential requires explicit user
// action rather than being silently replaced by another device authorization,
// unless it was previously provisioned by Zakura's own device flow on this target.
func (h *handler) requireEmptyACPDeviceAuth(ctx context.Context, runner *runnerSession, exec *resolvedExecution, profile string) error {
	return h.requireWritableACPDeviceAuth(ctx, runner, exec, acpDeviceAttempt{ProfileID: profile})
}

func (h *handler) requireWritableACPDeviceAuth(ctx context.Context, runner *runnerSession, exec *resolvedExecution, a acpDeviceAttempt) error {
	fs := acpManagedFS{call: h.executionRemote(runner, exec).callAny, space: exec.spaceID, home: "/workspace/.zakura/acp/" + a.ProfileID + "/home"}
	_, exists, err := fs.inspect(ctx, fs.home+"/.codex/auth.json")
	if err != nil || !exists {
		return err
	}
	if a.TenantID == "" || a.SpaceID == "" {
		return acpManagedConflict()
	}
	var prior int64
	if err := h.deps.Gorm.WithContext(ctx).Table(acpDeviceTable).Where("tenant_id=? AND space_id=? AND profile_id=? AND workspace_instance_id=? AND workspace_generation=? AND status='succeeded'", a.TenantID, a.SpaceID, a.ProfileID, a.WorkspaceInstanceID, a.WorkspaceGeneration).Count(&prior).Error; err != nil {
		return err
	}
	if prior == 0 {
		return acpManagedConflict()
	}
	data, present, err := fs.read(ctx, ".codex/auth.json")
	if err != nil {
		return err
	}
	if present && !acpUnmanagedOAuthSafe(a.ProfileID, ".codex/auth.json", data) {
		return acpManagedConflict()
	}
	return nil
}

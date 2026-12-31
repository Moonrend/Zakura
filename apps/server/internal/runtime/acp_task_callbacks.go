// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// Interactive ACP sessions can have runless callbacks. A delegated process
// only has authority while its one prompt is in flight. Check again after
// waiting for approval, including when the caller cancels during the wait.
func (rt *acpLiveRuntime) activeACPTask(ctx context.Context, run string) (acpTask, error) {
	var task acpTask
	if run == "" || rt.runner == nil {
		return task, ErrConflict
	}
	h := rt.manager.h
	err := h.deps.Gorm.WithContext(ctx).Table("acp_tasks t").Select("t.*").
		Joins("JOIN cloud_agent_runs r ON r.id=t.run_id AND r.session_id=t.id AND r.status='running' AND r.cancel_requested=FALSE").
		Joins("JOIN cloud_agent_sessions s ON s.id=t.id AND s.active_run_id=t.run_id").
		Joins("JOIN cloud_agent_runs src ON src.id=t.source_run AND src.session_id=t.parent_id AND src.status<>'cancelled' AND src.cancel_requested=FALSE").
		Where("t.tenant_id=? AND t.agent_id=? AND t.id=? AND t.run_id=? AND t.status='running'", rt.tenantID, rt.agentID, rt.sid, run).Take(&task).Error
	if err != nil {
		return task, ErrConflict
	}
	actor, ok := httpx.PrincipalFrom(ctx)
	if !ok || actor.UserID != task.UserID || actor.SessionID != task.ActorSessionID {
		return task, ErrNotFound
	}
	parent, err := h.store.GetSession(ctx, rt.tenantID, rt.agentID, task.ParentID)
	if err != nil {
		return task, err
	}
	scope, err := h.store.acpTaskScope(ctx, rt.tenantID, parent)
	if err != nil {
		return task, err
	}
	target := task.executor()
	if scope.ProjectID != target.ProjectID || scope.WorkingDir != rt.workingDir || scope.SpaceID != rt.spaceID || target.NodeID != rt.runner.nodeID || rt.profileID != target.ProfileID {
		return task, ErrConflict
	}
	space, cfg, err := h.acpSpace(ctx, rt.tenantID, rt.agentID, rt.spaceID)
	if err != nil {
		return task, err
	}
	if space.WorkspaceGeneration != target.Generation || space.RuntimeNodeID == nil || *space.RuntimeNodeID != target.NodeID {
		return task, ErrConflict
	}
	sandbox, err := h.agentSandboxRequired(ctx, rt.tenantID, rt.agentID)
	if err != nil || sandbox || !parseACPConfig(acpMap(cfg)).Agents[rt.profileID].Enabled {
		return task, ErrNotFound
	}
	a, err := h.store.GetAgent(ctx, rt.tenantID, rt.agentID)
	if err != nil {
		return task, err
	}
	if !parseCloudConfig(a.Config).EnableTools {
		return task, ErrNotFound
	}
	return task, nil
}

// Resolve relative paths against the same logical directory passed to
// session/new. Never clean traversal away or accept a sibling prefix.
func (rt *acpLiveRuntime) acpCallbackPath(value string) (string, error) {
	if !strings.HasPrefix(rt.sid, acpTaskPrefix) {
		// A relative path or cwd is relative to the session's working
		// directory (a project), as for the adapter itself.
		if value != "" && !strings.HasPrefix(value, "/") && rt.workingDir != "" {
			value = rt.workingDir + "/" + value
		}
		return acpWorkspacePath(value)
	}
	if value == "" || rt.workingDir == "" {
		return "", ErrNotFound
	}
	if !strings.HasPrefix(value, "/") {
		value = rt.workingDir + "/" + value
	}
	resolved, err := acpWorkspacePath(value)
	if err != nil || resolved != rt.workingDir && !strings.HasPrefix(resolved, rt.workingDir+"/") {
		return "", errors.New("ACP callback is outside the task workspace")
	}
	return resolved, nil
}

func (rt *acpLiveRuntime) checkACPTaskCallback(ctx context.Context, method string, params map[string]any) error {
	disabled := disabledToolsFromContext(ctx)
	tool := ""
	switch method {
	case "fs/read_text_file":
		tool = "fs_read"
	case "fs/write_text_file":
		tool = "fs_write"
	case "terminal/create":
		tool = "shell_exec"
	case "elicitation/create":
		// An unattended task cannot solicit credentials or answers from the user.
		return ErrNotFound
	case "session/request_permission":
		call, _ := params["toolCall"].(map[string]any)
		switch gwStr(call["kind"]) {
		case "read":
			tool = "fs_read"
		case "edit", "delete", "move":
			tool = "fs_write"
		case "execute":
			tool = "shell_exec"
		}
		locations, ok := call["locations"].([]any)
		if !ok && call["locations"] != nil {
			return ErrNotFound
		}
		for _, raw := range locations {
			loc, _ := raw.(map[string]any)
			resolved, err := rt.acpCallbackPath(gwStr(loc["path"]))
			if err != nil {
				return err
			}
			loc["path"] = resolved
		}
	}
	if toolNameDisabled(disabled, method) || toolNameDisabled(disabled, tool) {
		return ErrNotFound
	}
	return nil
}

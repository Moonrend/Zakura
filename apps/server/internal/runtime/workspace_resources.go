// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/workspaces"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func instanceResources(i workspaces.Instance) (*protocol.Resources, error) {
	var cfg workspaces.Config
	if err := json.Unmarshal(i.Config, &cfg); err != nil {
		return nil, err
	}
	return cfg.Resources, nil
}

var errStorageExceeded = errors.New("数据盘用量超过限制，请扩容或清理文件后再启动")

func (h *handler) checkStorage(ctx context.Context, runner *runnerSession, d workspaces.Disk, limit int) error {
	if limit == 0 {
		return nil
	}
	if err := h.observeWorkspaceDisk(ctx, runner, d); err != nil {
		return err
	}
	disk, err := h.workspaceStore().Disk(ctx, d.TenantID, d.SpaceID, d.ID)
	if err != nil {
		return err
	}
	if disk.Wire() != d.Wire() || disk.UsedBytes == nil {
		return workspaces.ErrUnverified
	}
	if *disk.UsedBytes > int64(limit)<<30 {
		return fmt.Errorf("%w（已用 %.2f GiB，限制 %d GiB）", errStorageExceeded, float64(*disk.UsedBytes)/(1<<30), limit)
	}
	return nil
}

func (h *handler) checkResources(ctx context.Context, runner *runnerSession, d workspaces.Disk, r protocol.Resources) error {
	var shared bool
	if runner.nodeID != d.NodeID {
		return workspaces.ErrUnverified
	}
	if err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT is_shared FROM runtime_nodes WHERE id=? AND incarnation=? AND (tenant_id=? OR is_shared=TRUE)`), d.NodeID, d.NodeIncarnation, d.TenantID).Scan(&shared); err != nil {
		return err
	}
	if err := r.Validate(shared); err != nil {
		return err
	}
	var ack protocol.Resources
	if err := runner.call(ctx, "workspace.resources.validate", r, &ack); err != nil {
		return fmt.Errorf("节点未能确认资源设置，请检查节点上限和代理版本（%w）", err)
	}
	if ack != r {
		return workspaces.ErrUnverified
	}
	return h.checkStorage(ctx, runner, d, r.Storage)
}

func (h *handler) resizeWorkspace(w http.ResponseWriter, r *http.Request) {
	if !h.manageComputerScope(w, r) {
		return
	}
	var input struct {
		InstanceID string              `json:"expectedInstanceId"`
		Resources  *protocol.Resources `json:"resources"`
	}
	if httpx.DecodeJSON(r, &input) != nil || input.Resources == nil || !protocol.ValidIdentity(input.InstanceID) {
		httpx.Error(w, 400, "请填写完整的工作区资源限制")
		return
	}
	ctx, p, id := r.Context(), principal(r), chi.URLParam(r, "id")
	space, err := h.store.GetSpace(ctx, p.TenantID, id)
	if err != nil {
		statusErr(w, err)
		return
	}
	if space.RuntimeNodeID == nil || space.CurrentWorkspaceInstanceID == nil || *space.CurrentWorkspaceInstanceID != input.InstanceID || space.WorkspaceKind != "container" {
		workspaceStatusError(w, workspaces.ErrTargetRevoked)
		return
	}
	if err = h.authorizeLocalNode(ctx, p, *space.RuntimeNodeID); err != nil {
		statusErr(w, err)
		return
	}
	lease, err := h.acquireSpaceWorkspace(ctx, p.TenantID, id, "configuring", false, &workspaceConfig{Resources: input.Resources})
	if err != nil {
		h.serverComputerLifecycleError(w, err)
		return
	}
	defer lease.release()
	if !sameWorkspaceInstance(space, lease.Space) {
		workspaceStatusError(w, workspaces.ErrTargetRevoked)
		return
	}
	if err = h.applyResources(ctx, lease, *input.Resources); err != nil {
		httpx.Error(w, 409, err.Error())
		return
	}
	httpx.JSON(w, 200, map[string]any{"resources": input.Resources})
}

func (h *handler) applyResources(ctx context.Context, l *workspaceLease, r protocol.Resources) error {
	remote, err := l.remoteWorkspace(ctx)
	if err != nil {
		return err
	}
	i, d, err := h.workspaceStore().Resolve(ctx, remote.workspace.Target)
	if err != nil {
		return err
	}
	if err = h.checkResources(ctx, remote.runner, d, r); err != nil {
		return err
	}
	obs, err := h.observeSpaceWorkspace(ctx, l.Space)
	if err != nil {
		return err
	}
	var cfg map[string]json.RawMessage
	if err = json.Unmarshal(i.Config, &cfg); err != nil || cfg == nil {
		return workspaces.ErrUnverified
	}
	cfg["resources"], err = json.Marshal(r)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	id := obs.Container.DockerID
	if id == "" && (i.DockerID != nil || i.CreateOperationID != nil) || id != "" && (i.DockerID == nil || *i.DockerID != id) {
		return workspaces.ErrUnverified
	}
	// Keep the lifecycle lease until both the exact container and its persisted
	// settings have been updated, even if the browser disconnects mid-request.
	if err = l.check(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer cancel()
	if id != "" {
		var ack struct {
			ID        string              `json:"id"`
			Resources *protocol.Resources `json:"resources"`
		}
		if err = remote.call(ctx, "docker.resources", map[string]any{"id": id, "resources": r}, &ack); err != nil {
			if ctx.Err() != nil {
				return l.uncertain(err)
			}
			return err
		}
		l.retained = true
		if ack.ID != id || ack.Resources == nil || *ack.Resources != r {
			return l.uncertain(workspaces.ErrUnverified)
		}
	}
	err = l.fenced(ctx, func(tx *gorm.DB) error {
		result := tx.Table("workspace_instances").Where("tenant_id=? AND space_id=? AND id=? AND generation=? AND revoked_at IS NULL", i.TenantID, i.SpaceID, i.InstanceID, i.Generation).Updates(map[string]any{"config_json": string(raw), "updated_at": runtimeTimeString(h.store.now())})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return workspaces.ErrTargetRevoked
		}
		return nil
	})
	if err != nil {
		return err
	}
	return l.finish(ctx, l.Intent.PreviousStatus, map[string]any{"last_error": nil})
}

// Bind mounts and named volume subdirectories have no portable filesystem
// quota. Sample only configured data disks, never the entire Docker pool.
func (h *handler) monitorStorage(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.sampleWorkspaceStorage(ctx)
		}
	}
}

func (h *handler) sampleWorkspaceStorage(ctx context.Context) {
	var rows []struct {
		TenantID   string `gorm:"column:tenant_id"`
		SpaceID    string `gorm:"column:space_id"`
		ID         string `gorm:"column:id"`
		ConfigJSON string `gorm:"column:config_json"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("workspace_instances i").Select("i.tenant_id,i.space_id,i.id,i.config_json").Joins("JOIN spaces s ON s.tenant_id=i.tenant_id AND s.id=i.space_id AND s.current_workspace_instance_id=i.id").Where("s.workspace_status='running' AND i.revoked_at IS NULL").Scan(&rows).Error; err != nil {
		return
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		var cfg workspaces.Config
		if json.Unmarshal([]byte(row.ConfigJSON), &cfg) != nil || cfg.Resources == nil || cfg.Resources.Storage == 0 {
			continue
		}
		call, cancel := context.WithTimeout(ctx, 45*time.Second)
		h.enforceStorage(call, row.TenantID, row.SpaceID, row.ID)
		cancel()
	}
}

func (h *handler) enforceStorage(ctx context.Context, tenant, space, id string) {
	i, err := h.workspaceStore().Instance(ctx, tenant, space, id)
	if err != nil {
		return
	}
	_, d, err := h.workspaceStore().Resolve(ctx, i.Target)
	if err != nil {
		return
	}
	limits, err := instanceResources(i)
	if err != nil || limits == nil || limits.Storage == 0 {
		return
	}
	runner, err := h.hub.get(d.NodeID)
	if err != nil {
		return
	}
	if !errors.Is(h.checkStorage(ctx, runner, d, limits.Storage), errStorageExceeded) {
		return
	}
	l, err := h.acquireSpaceWorkspace(ctx, tenant, space, "stopping", false, nil)
	if err != nil {
		return
	}
	defer l.release()
	if l.Space.CurrentWorkspaceInstanceID == nil || *l.Space.CurrentWorkspaceInstanceID != id || l.Intent.PreviousStatus != "running" {
		return
	}
	// A resize or cleanup can win the race with the first sample.
	i, d, err = h.workspaceStore().Resolve(ctx, i.Target)
	if err != nil {
		return
	}
	limits, err = instanceResources(i)
	if err != nil || limits == nil {
		return
	}
	err = h.checkStorage(ctx, runner, d, limits.Storage)
	if !errors.Is(err, errStorageExceeded) {
		return
	}
	if stopErr := h.stopSpaceWorkspaceWithLease(ctx, l); stopErr != nil {
		l.recordFailure(stopErr)
		return
	}
	_ = l.finish(ctx, "stopped", map[string]any{"last_error": err.Error()})
}

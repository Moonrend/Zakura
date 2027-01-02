// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/workspaces"
	"gorm.io/gorm"
)

type workspaceImageTarget struct {
	space     Space
	container computerContainer
	imageID   string
}

func workspaceImageRef(s Space) string {
	if s.WorkspaceImage != nil && strings.TrimSpace(*s.WorkspaceImage) != "" {
		return strings.TrimSpace(*s.WorkspaceImage)
	}
	return serverComputerImage
}

// Docker engines can be shared by multiple runners and tenants. An engine-wide
// runningStale flag neither identifies the affected Space nor authorizes a write.
func (h *handler) workspaceImagePlan(ctx context.Context, tenant string, runner *runnerSession, only string, pull bool) ([]map[string]any, []workspaceImageTarget, error) {
	spaces, err := h.store.ListSpaces(ctx, tenant)
	if err != nil {
		return nil, nil, err
	}
	byImage := map[string][]Space{}
	var images []string
	for _, s := range spaces {
		if s.RuntimeNodeID == nil || *s.RuntimeNodeID != runner.nodeID || s.WorkspaceKind != "container" {
			continue
		}
		if s.CurrentWorkspaceInstanceID == nil && s.WorkspaceGeneration != 0 {
			continue // Retired instance awaiting disk cleanup.
		}
		ref := workspaceImageRef(s)
		if only != "" && only != ref {
			continue
		}
		if _, ok := byImage[ref]; !ok {
			images = append(images, ref)
		}
		byImage[ref] = append(byImage[ref], s)
	}
	entries := []map[string]any{}
	if len(images) == 0 {
		return entries, nil, nil
	}
	if pull {
		for _, image := range images {
			if err := runner.call(ctx, "docker.pull", map[string]any{"image": image}, nil); err != nil {
				return nil, nil, err
			}
		}
	}
	if err := runner.call(ctx, "docker.images", map[string]any{"images": images, "presenceOnly": true}, &entries); err != nil {
		return nil, nil, err
	}
	if len(entries) != len(images) {
		return nil, nil, errors.New("incomplete workspace image inventory")
	}
	var targets []workspaceImageTarget
	for _, entry := range entries {
		ref, _ := entry["image"].(string)
		id, _ := entry["id"].(string)
		group, ok := byImage[ref]
		if !ok {
			return nil, nil, errors.New("unexpected workspace image inventory")
		}
		delete(byImage, ref)
		entry["kind"], entry["runningStale"], entry["updateAvailable"] = "workspace", false, false
		if id == "" {
			if only != "" {
				return nil, nil, errors.New("pulled workspace image is missing")
			}
			if entry["error"] == nil {
				entry["error"] = "workspace image is missing"
			}
			continue
		}
		for _, s := range group {
			obs, err := h.observeSpaceWorkspace(ctx, s)
			if err != nil {
				return nil, nil, err
			}
			c := obs.Container
			// An old stopped container would boot the old image on the next start.
			// Only remove it for a managed instance with an exact create receipt.
			stopped := c.Status == "exited" && s.WorkspaceStatus == "stopped" && s.CurrentWorkspaceInstanceID != nil && c.Labels["zakura.create-operation"] != ""
			if (c.Status != "running" && !stopped) || c.Image != ref || c.ImageID == id {
				continue
			}
			if c.ImageID == "" {
				const upgrade = "请先更新设备代理，以便核对每个工作区实际使用的镜像"
				if only != "" {
					return nil, nil, errors.New(upgrade)
				}
				entry["error"] = upgrade
				continue
			}
			entry["updateAvailable"] = true
			if c.Status == "running" {
				entry["runningStale"] = true
			}
			targets = append(targets, workspaceImageTarget{s, c, id})
		}
	}
	return entries, targets, nil
}

// Older upgrades retained a starting lease when connection preflight failed,
// before docker.stop was sent. Replace just that intent in the transaction
// acquiring its successor. A live start or an ambiguous Docker write must wait.
func releaseBlockedUpgrade(tx *gorm.DB, planned, current Space) error {
	if planned.TenantID != current.TenantID || planned.ID != current.ID || !sameWorkspaceInstance(planned, current) || current.CurrentWorkspaceInstanceID == nil ||
		planned.RuntimeNodeID == nil || current.RuntimeNodeID == nil || *planned.RuntimeNodeID != *current.RuntimeNodeID ||
		current.LastError == nil || (*current.LastError != errWorkspaceAllocationUnconfirmed.Error() && *current.LastError != errWorkspaceExecutorChanged.Error()) {
		return nil
	}
	var old struct {
		Token  string `gorm:"column:token"`
		Intent string `gorm:"column:intent_json"`
	}
	q := tx.Table("computer_workspace_leases").Where("tenant_id=? AND space_id=? AND operation='starting' AND workspace_instance_id=? AND workspace_generation=?", current.TenantID, current.ID, *current.CurrentWorkspaceInstanceID, current.WorkspaceGeneration)
	if err := q.Session(&gorm.Session{}).Select("token,intent_json").Take(&old).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	var intent workspaceIntent
	if json.Unmarshal([]byte(old.Intent), &intent) != nil || !intent.Uncertain || intent.LastError != *current.LastError || intent.SharedProfile != "" || intent.DesiredConfig != nil {
		return nil
	}
	result := q.Where("token=? AND intent_json=?", old.Token, old.Intent).Delete(map[string]any{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errWorkspaceLeaseLost
	}
	return nil
}

// Only canonical terminal/desktop sockets of a managed instance run exclusively
// via docker exec in its primary container. After a lost start reply or executor
// change, keep the journal until the exact container has been removed.
func (h *handler) prepareImageReplacement(ctx context.Context, lease *workspaceLease, old computerContainer) ([]string, error) {
	s := lease.Space
	if old.DockerID == "" || s.RuntimeNodeID == nil {
		return nil, workspaces.ErrUnverified
	}
	if s.CurrentWorkspaceInstanceID == nil {
		return nil, h.stopSpaceWorkspaceWithLease(ctx, lease)
	}
	if err := lease.check(ctx); err != nil {
		return nil, err
	}
	if err := h.closeInstanceWorkspaceBridges(ctx, s.TenantID, s.ID, *s.CurrentWorkspaceInstanceID); err != nil {
		return nil, err
	}
	var rows []workspaceConnection
	if err := h.deps.Gorm.WithContext(ctx).Table("workspace_connections").Where("tenant_id=? AND space_id=? AND workspace_instance_id=?", s.TenantID, s.ID, *s.CurrentWorkspaceInstanceID).Find(&rows).Error; err != nil {
		return nil, err
	}
	var pending []string
	known := rows[:0]
	for _, row := range rows {
		if row.NodeID != *s.RuntimeNodeID || row.StreamOwner == "" || (row.Kind != "terminal" && row.Kind != "desktop") || row.ComputerID != nil || row.RuntimeID != nil || row.Incarnation != nil {
			return nil, workspaces.ErrUnverified
		}
		if row.StreamID == nil && row.CloseMethod == nil && (row.State == "allocating" || row.State == "unknown") {
			pending = append(pending, row.ID)
			continue
		}
		if row.CloseMethod == nil || *row.CloseMethod != "docker.exec.close" || row.StreamID == nil || *row.StreamID == "" || (row.State != "active" && row.State != "unknown") {
			return nil, workspaces.ErrUnverified
		}
		known = append(known, row)
	}
	for _, row := range known {
		err := h.recoverConnectionRow(ctx, row, lease.fenced)
		if errors.Is(err, errWorkspaceExecutorChanged) {
			pending = append(pending, row.ID)
		} else if err != nil {
			return nil, err
		}
	}
	if old.Status == "exited" {
		return pending, nil
	}
	return pending, h.stopWorkspaceContainer(ctx, lease, old.DockerID)
}

func (h *handler) upgradeWorkspace(ctx context.Context, runner *runnerSession, target workspaceImageTarget) (computerContainer, error) {
	s, old := target.space, target.container
	lease, err := h.acquireExclusiveWorkspace(ctx, s.TenantID, s.ID, "starting", false, nil, &s)
	if err != nil {
		return computerContainer{}, err
	}
	defer lease.release()
	current := lease.Space
	if !sameWorkspaceInstance(s, current) || current.RuntimeNodeID == nil || *current.RuntimeNodeID != runner.nodeID || current.WorkspaceKind != "container" || workspaceImageRef(current) != old.Image {
		return computerContainer{}, workspaces.ErrTargetRevoked
	}
	obs, err := h.observeSpaceWorkspace(ctx, current)
	if err != nil {
		return computerContainer{}, err
	}
	stoppedOnly := old.Status == "exited" && current.CurrentWorkspaceInstanceID != nil && lease.Intent.PreviousStatus == "stopped"
	if (old.Status != "running" && !stoppedOnly) || obs.Container.DockerID != old.DockerID || obs.Container.Status != old.Status || obs.Container.Image != old.Image || obs.Container.ImageID != old.ImageID {
		return computerContainer{}, workspaces.ErrConflict
	}
	op, err := h.workspaceCreateOperation(ctx, current)
	if err != nil {
		return computerContainer{}, err
	}
	if op == nil || (current.CurrentWorkspaceInstanceID != nil && op.target == nil) {
		return computerContainer{}, workspaces.ErrUnverified
	}
	if err = h.reconcileWorkspaceCreate(ctx, lease, runner, op, obs); err != nil {
		return computerContainer{}, err
	}
	if op.target != nil {
		remote, e := lease.remoteWorkspace(ctx)
		if e != nil {
			return computerContainer{}, e
		}
		if remote.runner != runner {
			return computerContainer{}, workspaces.ErrUnverified
		}
		i, d, e := h.workspaceStore().Resolve(ctx, remote.workspace.Target)
		if e != nil {
			return computerContainer{}, e
		}
		limits, e := instanceResources(i)
		if e != nil {
			return computerContainer{}, e
		}
		if limits != nil {
			if e = h.checkResources(ctx, runner, d, *limits); e != nil {
				return computerContainer{}, e
			}
		}
		if _, e = remote.mount(ctx); e != nil {
			return computerContainer{}, e
		}
		var exact computerContainer
		if e = remote.call(ctx, "docker.inspect", map[string]any{"id": old.DockerID}, &exact); e != nil {
			return computerContainer{}, e
		}
		if exact.DockerID != old.DockerID || exact.ImageID != old.ImageID {
			return computerContainer{}, workspaces.ErrUnverified
		}
	}
	// A mutable tag or a policy change between planning and stop must not
	// discard a usable container before the replacement can be started.
	if !isAllowedWorkspaceImage(old.Image) {
		var shared bool
		if err = h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT is_shared FROM runtime_nodes WHERE id=? AND tenant_id=?`), runner.nodeID, s.TenantID).Scan(&shared); err != nil {
			return computerContainer{}, err
		}
		if shared {
			return computerContainer{}, errors.New("workspace image is not in the approved allowlist")
		}
	}
	var images []computerImageStatus
	if err = runner.call(ctx, "docker.images", map[string]any{"images": []string{old.Image}, "presenceOnly": true}, &images); err != nil {
		return computerContainer{}, err
	}
	if len(images) != 1 || images[0].Image != old.Image || images[0].ID != target.imageID || images[0].Error != "" {
		return computerContainer{}, workspaces.ErrConflict
	}
	if err = ctx.Err(); err != nil {
		return computerContainer{}, err
	}
	// A phone disconnect must not strand a verified disk between stop and start.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	pending, err := h.prepareImageReplacement(ctx, lease, old)
	if err != nil {
		return computerContainer{}, err
	}
	stopped, err := h.observeSpaceWorkspace(ctx, current)
	if err != nil {
		return computerContainer{}, lease.uncertain(err)
	}
	if stopped.Container.DockerID != old.DockerID || stopped.Container.Status != "exited" || stopped.Container.ImageID != old.ImageID {
		return computerContainer{}, lease.uncertain(workspaces.ErrConflict)
	}
	if stoppedOnly {
		// Pin the ID for the post-removal absence check even if metadata was missing.
		if err := lease.recordObservation(ctx, stopped); err != nil {
			return computerContainer{}, err
		}
	}
	if err = lease.removeStoppedWorkspace(ctx, stopped); err != nil {
		return computerContainer{}, lease.uncertain(err)
	}
	if len(pending) > 0 {
		// removeStoppedWorkspace confirmed removal and re-observed the original
		// Docker ID as absent. No delayed exec can attach to its replacement.
		err = lease.fenced(ctx, func(tx *gorm.DB) error {
			return tx.Table("workspace_connections").Where("tenant_id=? AND space_id=? AND workspace_instance_id=? AND node_id=? AND id IN ?", current.TenantID, current.ID, *current.CurrentWorkspaceInstanceID, runner.nodeID, pending).
				Where("kind IN ('terminal','desktop') AND computer_id IS NULL AND runtime_id IS NULL AND incarnation IS NULL").
				Where("(state IN ('allocating','unknown') AND stream_id IS NULL AND close_method IS NULL) OR (state IN ('active','unknown') AND stream_id <> '' AND close_method='docker.exec.close')").Delete(map[string]any{}).Error
		})
		if err != nil {
			return computerContainer{}, lease.uncertain(err)
		}
	}
	if stoppedOnly {
		// Clear the old receipt only after Docker confirms that exact ID is gone.
		// The owner can start the new image later using the same disk.
		after, err := h.observeSpaceWorkspace(ctx, current)
		if err != nil {
			return computerContainer{}, lease.uncertain(err)
		}
		if err := h.reconcileWorkspaceCreate(ctx, lease, runner, op, after); !errors.Is(err, errWorkspaceCreateVoided) {
			if err == nil {
				err = workspaces.ErrUnverified
			}
			return computerContainer{}, lease.uncertain(err)
		}
		return computerContainer{}, lease.finish(ctx, "stopped", map[string]any{"last_error": nil})
	}
	if err = h.startSpaceWorkspaceWithLease(ctx, lease); err != nil {
		return computerContainer{}, lease.uncertain(err)
	}
	after, err := h.observeSpaceWorkspace(ctx, current)
	if err != nil {
		return computerContainer{}, lease.uncertain(err)
	}
	if after.Container.Status != "running" || after.Container.ImageID != target.imageID || after.Container.DockerID == old.DockerID {
		return computerContainer{}, lease.uncertain(fmt.Errorf("工作区 %s 新镜像未确认", s.Name))
	}
	return after.Container, lease.finish(ctx, "running", map[string]any{"last_error": nil})
}

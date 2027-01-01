// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/workspaces"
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
			if c.Status != "running" || c.Image != ref || c.ImageID == id {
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
			entry["runningStale"], entry["updateAvailable"] = true, true
			targets = append(targets, workspaceImageTarget{s, c, id})
		}
	}
	return entries, targets, nil
}

func (h *handler) upgradeWorkspace(ctx context.Context, runner *runnerSession, target workspaceImageTarget) (computerContainer, error) {
	s, old := target.space, target.container
	lease, err := h.acquireSpaceWorkspace(ctx, s.TenantID, s.ID, "starting", false, nil)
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
	if obs.Container.DockerID != old.DockerID || obs.Container.Status != "running" || obs.Container.Image != old.Image || obs.Container.ImageID != old.ImageID {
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
	if err = h.stopSpaceWorkspaceWithLease(ctx, lease); err != nil {
		return computerContainer{}, err
	}
	stopped, err := h.observeSpaceWorkspace(ctx, current)
	if err != nil {
		return computerContainer{}, lease.uncertain(err)
	}
	if stopped.Container.DockerID != old.DockerID || stopped.Container.Status != "exited" {
		return computerContainer{}, lease.uncertain(workspaces.ErrConflict)
	}
	if err = lease.removeStoppedWorkspace(ctx, stopped); err != nil {
		return computerContainer{}, lease.uncertain(err)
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

package runtime

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/workspaces"
	"github.com/go-chi/chi/v5"
)

func (h *handler) serverComputerState(ctx context.Context, tenant, spaceID string) (map[string]any, error) {
	space, err := h.store.GetSpace(ctx, tenant, spaceID)
	if err != nil {
		return nil, err
	}
	computer, err := h.serverComputerRecord(ctx, tenant, spaceID)
	if err != nil {
		return nil, err
	}
	var lease struct {
		Token     string `json:"token" gorm:"column:token"`
		Operation string `json:"operation" gorm:"column:operation"`
		ExpiresAt int64  `json:"expiresAt" gorm:"column:expires_at"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("computer_workspace_leases").Select("token,operation,expires_at").Where("space_id=? AND tenant_id=?", space.ID, tenant).Find(&lease).Error; err != nil {
		return nil, err
	}
	var sharedLeases []struct {
		Token     string `json:"token" gorm:"column:token"`
		Operation string `json:"operation" gorm:"column:operation"`
		ExpiresAt int64  `json:"expiresAt" gorm:"column:expires_at"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("computer_workspace_shared_leases").Select("token,operation,expires_at").Where("space_id=? AND tenant_id=?", space.ID, tenant).Order("updated_at ASC").Find(&sharedLeases).Error; err != nil {
		return nil, err
	}
	state := map[string]any{"computer": computer, "space": map[string]any{"id": space.ID, "runtimeNodeId": space.RuntimeNodeID, "workspaceKind": space.WorkspaceKind, "workspaceImage": space.WorkspaceImage, "enableComputer": space.EnableComputer, "workspaceStatus": space.WorkspaceStatus, "lastError": space.LastError, "currentWorkspaceInstanceId": space.CurrentWorkspaceInstanceID, "workspaceGeneration": space.WorkspaceGeneration}, "workspaceInstance": nil, "workspaceDisk": nil}
	if space.CurrentWorkspaceInstanceID == nil && space.WorkspaceGeneration == 0 && space.RuntimeNodeID != nil {
		key, e := h.workspaceStore().LegacyDeletionTarget(ctx, tenant, spaceID)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
		state["legacyDeletionTarget"] = key
	}
	if space.CurrentWorkspaceInstanceID != nil {
		instance, err := h.workspaceStore().Instance(ctx, tenant, spaceID, *space.CurrentWorkspaceInstanceID)
		if err != nil {
			return nil, err
		}
		disk, err := h.workspaceStore().Disk(ctx, tenant, spaceID, instance.DiskID)
		if err != nil {
			return nil, err
		}
		state["workspaceInstance"], state["workspaceDisk"] = instance, disk
		limits, err := instanceResources(instance)
		if err != nil {
			return nil, err
		}
		state["resources"] = limits
	}
	cleanups, err := h.workspaceStore().Cleanups(ctx, tenant, spaceID)
	if err != nil {
		return nil, err
	}
	state["workspaceCleanups"] = cleanups
	if lease.Token != "" {
		state["workspaceOperation"] = lease
	} else if len(sharedLeases) > 0 {
		state["workspaceOperation"] = sharedLeases[0]
	}
	if len(sharedLeases) > 0 {
		state["workspaceSharedOperations"] = sharedLeases
	}
	return state, nil
}
func (h *handler) getServerComputer(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	spaceID := chi.URLParam(r, "id")
	if !computerScopeAllowed(p, spaceID, "") {
		httpx.Error(w, http.StatusForbidden, "computer scope denied")
		return
	}
	state, err := h.serverComputerState(r.Context(), p.TenantID, spaceID)
	if err != nil {
		computerStatusError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, state)
}

// Deletion revokes access immediately; remote release runs from the durable job.
func (h *handler) deleteServerComputer(w http.ResponseWriter, r *http.Request) {
	if !h.manageComputerScope(w, r) {
		return
	}
	p := principal(r)
	spaceID := chi.URLParam(r, "id")
	var in struct {
		ExpectedInstanceID string `json:"expectedInstanceId"`
		RequestID          string `json:"requestId"`
		DeleteDisk         bool   `json:"deleteDisk"`
	}
	if httpx.DecodeJSON(r, &in) != nil || !protocol.ValidIdentity(in.ExpectedInstanceID) || !protocol.ValidIdentity(in.RequestID) {
		httpx.Error(w, http.StatusBadRequest, "expectedInstanceId and requestId are required")
		return
	}
	if _, err := h.store.GetSpace(r.Context(), p.TenantID, spaceID); err != nil {
		statusErr(w, err)
		return
	}
	if strings.HasPrefix(in.ExpectedInstanceID, "legacy-") {
		if in.DeleteDisk {
			httpx.Error(w, 409, "legacy workspace data must be retained")
			return
		}
		job, e := h.workspaceStore().RetireLegacy(r.Context(), p.TenantID, spaceID, in.ExpectedInstanceID, in.RequestID, h.store.id(), h.store.id(), h.store.now())
		if e != nil {
			workspaceStatusError(w, e)
			return
		}
		h.disconnectInstanceWorkspaceBridges(p.TenantID, spaceID, "")
		httpx.JSON(w, 202, map[string]any{"operationId": job.ID, "operation": job})
		return
	}
	instance, err := h.workspaceStore().Instance(r.Context(), p.TenantID, spaceID, in.ExpectedInstanceID)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Error(w, http.StatusConflict, "the selected workspace instance is no longer current")
		return
	}
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	job, err := h.workspaceStore().Retire(r.Context(), instance.Target, in.RequestID, h.store.id(), in.DeleteDisk, h.store.now())
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	h.disconnectInstanceWorkspaceBridges(p.TenantID, spaceID, instance.InstanceID)
	httpx.JSON(w, http.StatusAccepted, map[string]any{"operationId": job.ID, "operation": job})
}

func (h *handler) configureServerComputer(w http.ResponseWriter, r *http.Request) {
	if !h.manageComputerScope(w, r) {
		return
	}
	p := principal(r)
	spaceID := chi.URLParam(r, "id")
	var in workspaceConfig
	if httpx.DecodeJSON(r, &in) != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid server computer configuration")
		return
	}
	space, err := h.store.GetSpace(r.Context(), p.TenantID, spaceID)
	if err != nil {
		statusErr(w, err)
		return
	}
	if in.DiskID != "" || space.WorkspaceGeneration != 0 {
		h.configureWorkspaceInstance(w, r, space, in)
		return
	}
	if in.RuntimeNodeID == nil || strings.TrimSpace(*in.RuntimeNodeID) == "" {
		httpx.Error(w, http.StatusBadRequest, "choose a runtime node")
		return
	}
	nodeID := strings.TrimSpace(*in.RuntimeNodeID)
	if err := h.authorizeLocalNode(r.Context(), p, nodeID); err != nil {
		statusErr(w, err)
		return
	}
	if space.RuntimeNodeID != nil && *space.RuntimeNodeID != "" {
		if nodeID != *space.RuntimeNodeID {
			httpx.Error(w, http.StatusConflict, "move the workspace through migration")
			return
		}
		// Initialization is idempotent, even while the existing workspace runs.
		state, err := h.serverComputerState(r.Context(), p.TenantID, spaceID)
		if err != nil {
			computerStatusError(w, err)
			return
		}
		httpx.JSON(w, http.StatusOK, state)
		return
	}
	var count int64
	if err := h.deps.Gorm.WithContext(r.Context()).Table("runtime_nodes").Where("id=? AND (tenant_id=? OR is_shared=TRUE) AND kind='server'", nodeID, p.TenantID).Count(&count).Error; err != nil {
		statusErr(w, err)
		return
	}
	if count != 1 {
		httpx.Error(w, http.StatusBadRequest, "runtime node is unavailable")
		return
	}
	image := serverComputerImage
	in = workspaceConfig{RuntimeNodeID: &nodeID, WorkspaceKind: "container", WorkspaceImage: &image, EnableComputer: true}
	lease, err := h.acquireSpaceWorkspace(r.Context(), p.TenantID, spaceID, "configuring", true, &in)
	if err != nil {
		h.serverComputerLifecycleError(w, err)
		return
	}
	defer lease.release()
	obs, err := h.observeSpaceWorkspace(r.Context(), lease.Space)
	if err != nil {
		h.serverComputerLifecycleError(w, workspaceRunnerError{err})
		return
	}
	if err = lease.recordObservation(r.Context(), obs); err != nil {
		h.serverComputerLifecycleError(w, err)
		return
	}
	if obs.Container.Status == "running" {
		_ = lease.finish(r.Context(), "running", nil)
		h.serverComputerLifecycleError(w, errWorkspaceStarting)
		return
	}
	old := lease.Space
	sameString := func(a, b *string) bool {
		if a == nil {
			return b == nil
		}
		return b != nil && *a == *b
	}
	if !sameString(old.RuntimeNodeID, in.RuntimeNodeID) || !sameString(old.WorkspaceImage, in.WorkspaceImage) || old.WorkspaceKind != in.WorkspaceKind || old.EnableComputer != in.EnableComputer {
		if err = lease.removeStoppedWorkspace(r.Context(), obs); err != nil {
			h.serverComputerLifecycleError(w, err)
			return
		}
	}
	if err = lease.applyConfig(r.Context(), in); err != nil {
		h.serverComputerLifecycleError(w, err)
		return
	}
	state, err := h.serverComputerState(r.Context(), p.TenantID, spaceID)
	if err != nil {
		computerStatusError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, state)
}
func (h *handler) startServerComputer(w http.ResponseWriter, r *http.Request) {
	if !h.manageComputerScope(w, r) {
		return
	}
	p := principal(r)
	space, err := h.store.GetSpace(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if err == nil && space.RuntimeNodeID != nil {
		// A removed device never comes back online: say so instead of
		// waiting on it like an offline one.
		if reason, nodeErr := h.runtimeNodeState(r.Context(), p, *space.RuntimeNodeID); nodeErr == nil && reason == accessNodeMissing {
			writeComputerError(w, http.StatusConflict, accessNodeMissing, "the space's runtime node no longer exists; choose another one in the space settings", nil)
			return
		}
		err = h.authorizeLocalNode(r.Context(), p, *space.RuntimeNodeID)
	}
	if err == nil {
		err = h.startSpaceWorkspace(r.Context(), space)
	}
	if err != nil {
		h.serverComputerLifecycleError(w, err)
		return
	}
	state, err := h.serverComputerState(r.Context(), p.TenantID, space.ID)
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, state)
}
func (h *handler) stopServerComputer(w http.ResponseWriter, r *http.Request) {
	if !h.manageComputerScope(w, r) {
		return
	}
	p := principal(r)
	space, err := h.store.GetSpace(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if err == nil && space.RuntimeNodeID != nil {
		err = h.authorizeLocalNode(r.Context(), p, *space.RuntimeNodeID)
	}
	if err == nil {
		err = h.stopSpaceWorkspace(r.Context(), space)
	}
	if err != nil {
		h.serverComputerLifecycleError(w, err)
		return
	}
	state, err := h.serverComputerState(r.Context(), p.TenantID, space.ID)
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, state)
}

var errWorkspaceNodeRequired = errors.New("bind a runtime node before starting the workspace")
var errWorkspaceStarting = errors.New("workspace operation in progress; retry shortly")

type workspaceRunnerError struct{ error }

func (h *handler) serverComputerLifecycleError(w http.ResponseWriter, err error) {
	var runnerErr workspaceRunnerError
	switch {
	case errors.Is(err, errWorkspaceNodeRequired), errors.Is(err, errWorkspaceStarting), errors.Is(err, errWorkspaceLeaseLost), errors.Is(err, errLegacyHostWorkspace), errors.Is(err, workspaces.ErrConflict), errors.Is(err, workspaces.ErrTargetRevoked), errors.Is(err, workspaces.ErrUnverified):
		httpx.Error(w, http.StatusConflict, err.Error())
	case errors.As(err, &runnerErr):
		httpx.Error(w, http.StatusBadGateway, err.Error())
	default:
		statusErr(w, err)
	}
}
func (h *handler) startSpaceWorkspace(ctx context.Context, space Space) error {
	lease, err := h.acquireSpaceWorkspace(ctx, space.TenantID, space.ID, "starting", false, nil)
	if err != nil {
		return err
	}
	defer lease.release()
	if !sameWorkspaceInstance(space, lease.Space) {
		return workspaces.ErrTargetRevoked
	}
	if err = h.startSpaceWorkspaceWithLease(ctx, lease); err != nil {
		lease.recordFailure(err)
		return err
	}
	return lease.finish(ctx, "running", map[string]any{"last_error": nil})
}

// Migration keeps its original claim across stop, transfer and restart.
func (h *handler) startSpaceWorkspaceWithLease(ctx context.Context, lease *workspaceLease) error {
	space := lease.Space
	if err := lease.check(ctx); err != nil {
		return err
	}
	if space.RuntimeNodeID == nil || *space.RuntimeNodeID == "" {
		return errWorkspaceNodeRequired
	}
	runner, err := h.hub.get(*space.RuntimeNodeID)
	if err != nil {
		return err
	}
	obs, err := h.observeSpaceWorkspace(ctx, space)
	if err != nil {
		// Observation cannot create or stop a workspace. Retain the durable
		// claim only after an ambiguous lifecycle effect, not a failed preflight.
		return workspaceRunnerError{err}
	}
	op, err := h.workspaceCreateOperation(ctx, space)
	if err != nil {
		return err
	}
	if op != nil {
		if err := h.reconcileWorkspaceCreate(ctx, lease, runner, op, obs); err != nil {
			if !errors.Is(err, errWorkspaceCreateVoided) {
				return lease.uncertain(err)
			}
			// The recorded create effect is gone; the Space has no workspace and
			// the create path below starts a fresh operation.
			op = nil
		}
	}
	if err = lease.recordObservation(ctx, obs); err != nil {
		return err
	}
	var remote *remoteWorkspace
	var mount workspaceMount
	var limits *protocol.Resources
	if space.CurrentWorkspaceInstanceID != nil {
		remote, err = lease.remoteWorkspace(ctx)
		if err != nil {
			return err
		}
		mount, err = remote.mount(ctx)
		if err != nil {
			return workspaceRunnerError{err}
		}
		instance, disk, e := h.workspaceStore().Resolve(ctx, remote.workspace.Target)
		if e != nil {
			return e
		}
		limits, e = instanceResources(instance)
		if e != nil {
			return e
		}
		if limits != nil {
			if e = h.checkResources(ctx, runner, disk, *limits); e != nil {
				return workspaceRunnerError{e}
			}
		}
	} else {
		var mkdir struct {
			Abs string `json:"abs"`
		}
		if err = runner.call(ctx, "host.fs.mkdir", map[string]any{"spaceId": space.ID, "path": "/"}, &mkdir); err != nil {
			return workspaceRunnerError{err}
		}
		mount = workspaceMount{HostPath: mkdir.Abs, ContainerPath: "/workspace"}
	}
	call := runner.call
	if remote != nil {
		call = func(ctx context.Context, method string, params any, out any) error {
			return remote.call(ctx, method, params.(map[string]any), out)
		}
	}
	if space.WorkspaceKind != "host" {
		if strings.TrimSpace(mount.HostPath) == "" && mount.VolumeName == "" {
			return workspaceRunnerError{errors.New("runtime node returned no workspace mount")}
		}
		if obs.Container.DockerID != "" && obs.Container.Status != "running" {
			if err = lease.check(ctx); err != nil {
				return err
			}
			lease.retained = true
			if err = call(ctx, "docker.start", map[string]any{"id": obs.Container.DockerID}, nil); err != nil {
				return lease.uncertain(err)
			}
		} else if obs.Container.DockerID == "" {
			image := serverComputerImage
			if space.WorkspaceImage != nil && strings.TrimSpace(*space.WorkspaceImage) != "" {
				candidate := strings.TrimSpace(*space.WorkspaceImage)
				if !isValidOCIImageRef(candidate) {
					return errors.New("invalid workspace image")
				}
				var isShared bool
				_ = h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Select("is_shared").Where("id = ?", *space.RuntimeNodeID).Scan(&isShared).Error
				p, hasPrincipal := httpx.PrincipalFrom(ctx)
				if (isShared || (hasPrincipal && !p.IsPlatformAdmin)) && !isAllowedWorkspaceImage(candidate) {
					return errors.New("workspace image is not in the approved allowlist")
				}
				image = candidate
			}
			present, err := computerImagePresent(ctx, runner, image)
			if err != nil {
				return workspaceRunnerError{err}
			}
			if !present {
				// Startup uses a cached image; explicit image refresh owns updates.
				// Keep the caller context so cancellation cannot outlive this lease.
				if err = runner.call(ctx, "docker.pull", map[string]any{"image": image}, nil); err != nil {
					return workspaceRunnerError{err}
				}
			}
			if err = lease.check(ctx); err != nil {
				return err
			}
			display := "0"
			if space.EnableComputer {
				display = "1"
			}
			op, err = h.beginWorkspaceCreate(ctx, lease, runner)
			if err != nil {
				return err
			}
			lease.retained = true
			params := map[string]any{
				"name": op.Name, "image": image, "operation": op.wire(),
				"env":     map[string]string{"ZAKURA_SPACE_ID": space.ID, "ZAKURA_ENABLE_COMPUTER": display, "ZAKURA_ENABLE_BROWSER": display},
				"labels":  op.labels(),
				"volumes": []workspaceMount{mount}, "ports": []any{}, "workingDir": "/workspace", "restart": "unless-stopped",
			}
			if limits != nil {
				params["resources"] = limits
			}
			if err = call(ctx, "docker.create", params, nil); err != nil {
				return lease.uncertain(err)
			}
		}
		obs, err = h.observeSpaceWorkspace(ctx, space)
		if err != nil {
			return lease.uncertain(err)
		}
		if obs.Container.DockerID == "" || obs.Container.Status != "running" {
			return lease.uncertain(errors.New("workspace container did not start"))
		}
		if op != nil {
			if err := h.reconcileWorkspaceCreate(ctx, lease, runner, op, obs); err != nil {
				return lease.uncertain(err)
			}
		}
		if err = lease.recordObservation(ctx, obs); err != nil {
			return lease.uncertain(err)
		}
	}
	return nil
}

// Configuration removes only a verified stopped container, never bind-mounted files.
func (l *workspaceLease) removeStoppedWorkspace(ctx context.Context, obs workspaceObservation) error {
	if obs.Container.DockerID == "" {
		return nil
	}
	if obs.Container.Status == "running" {
		return errWorkspaceStarting
	}
	if err := l.check(ctx); err != nil {
		return err
	}
	runner, err := l.h.hub.get(*l.Space.RuntimeNodeID)
	if err != nil {
		return err
	}
	var remote *remoteWorkspace
	if l.Space.CurrentWorkspaceInstanceID != nil {
		remote, err = l.remoteWorkspace(ctx)
		if err != nil {
			return err
		}
		if remote.runner != runner {
			return workspaces.ErrUnverified
		}
	}
	l.retained = true
	if err = cleanupWorkspaceContainer(ctx, runner, remote, obs.Container.DockerID); err != nil {
		// A lost reply may follow successful removal. Replay only the pinned,
		// idempotent cleanup after Docker confirms absence, so the Runner also
		// confirms release in its durable ledger before we create a replacement.
		if remote == nil || l.Operation != "starting" || ctx.Err() != nil {
			return l.uncertain(err)
		}
		gone, inspectErr := l.h.workspaceContainerGone(ctx, runner, obs.Container.DockerID)
		if inspectErr != nil || !gone {
			return l.uncertain(err)
		}
		if checkErr := l.check(ctx); checkErr != nil {
			return checkErr
		}
		if err = cleanupWorkspaceContainer(ctx, runner, remote, obs.Container.DockerID); err != nil {
			return l.uncertain(err)
		}
	}
	after, err := l.h.observeSpaceWorkspace(ctx, l.Space)
	if err != nil {
		return l.uncertain(err)
	}
	if after.Container.DockerID != "" {
		return l.uncertain(errors.New("workspace container removal is not confirmed"))
	}
	return l.recordObservation(ctx, after)
}
func (h *handler) stopSpaceWorkspace(ctx context.Context, space Space) error {
	lease, err := h.acquireSpaceWorkspace(ctx, space.TenantID, space.ID, "stopping", false, nil)
	if err != nil {
		return err
	}
	defer lease.release()
	if !sameWorkspaceInstance(space, lease.Space) {
		return workspaces.ErrTargetRevoked
	}
	if err = h.stopSpaceWorkspaceWithLease(ctx, lease); err != nil {
		lease.recordFailure(err)
		return err
	}
	return lease.finish(ctx, "stopped", map[string]any{"last_error": nil})
}

func (h *handler) stopSpaceWorkspaceWithLease(ctx context.Context, lease *workspaceLease) error {
	space := lease.Space
	if err := lease.check(ctx); err != nil {
		return err
	}
	var closeErr error
	if space.CurrentWorkspaceInstanceID == nil {
		closeErr = h.closeSpaceWorkspaceBridges(ctx, space.TenantID, space.ID)
	} else {
		closeErr = h.closeInstanceWorkspaceBridges(ctx, space.TenantID, space.ID, *space.CurrentWorkspaceInstanceID)
	}
	if closeErr != nil {
		return lease.uncertain(closeErr)
	}
	if err := h.recoverWorkspaceConnections(ctx, lease); err != nil {
		return lease.uncertain(err)
	}
	return h.stopWorkspaceContainer(ctx, lease, "")
}

func (h *handler) stopWorkspaceContainer(ctx context.Context, lease *workspaceLease, expectedID string) error {
	space := lease.Space
	obs, err := h.observeSpaceWorkspace(ctx, space)
	if err != nil {
		// Observation cannot create or stop a workspace. Retain the durable
		// claim only after an ambiguous lifecycle effect, not a failed preflight.
		return workspaceRunnerError{err}
	}
	if expectedID != "" && (obs.Container.DockerID != expectedID || obs.Container.Status != "running") {
		return workspaces.ErrConflict
	}
	if err = lease.recordObservation(ctx, obs); err != nil {
		return err
	}
	if obs.Container.DockerID != "" {
		if err = lease.check(ctx); err != nil {
			return err
		}
		runner, err := h.hub.get(*space.RuntimeNodeID)
		if err != nil {
			return err
		}
		lease.retained = true
		params := map[string]any{"id": obs.Container.DockerID, "remove": false}
		if space.CurrentWorkspaceInstanceID != nil {
			remote, e := lease.remoteWorkspace(ctx)
			if e != nil {
				return e
			}
			err = remote.call(ctx, "docker.stop", params, nil)
		} else {
			err = runner.call(ctx, "docker.stop", params, nil)
		}
		if err != nil {
			return lease.uncertain(err)
		}
		obs, err = h.observeSpaceWorkspace(ctx, space)
		if err != nil {
			return lease.uncertain(err)
		}
		if obs.Container.Status == "running" {
			return lease.uncertain(errors.New("workspace container stop is not confirmed"))
		}
		if err = lease.recordObservation(ctx, obs); err != nil {
			return lease.uncertain(err)
		}
	}
	return nil
}

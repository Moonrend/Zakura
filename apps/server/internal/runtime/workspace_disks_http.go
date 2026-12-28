package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/workspaces"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func (h *handler) workspaceStore() workspaces.Store {
	return workspaces.Store{DB: h.deps.DB, Rebind: h.deps.Rebind}
}

func (h *handler) registerWorkspaceDisks(r chi.Router) {
	r.Get("/spaces/{id}/disks", h.listWorkspaceDisks)
	r.Post("/spaces/{id}/disks", h.createWorkspaceDisk)
	r.Patch("/spaces/{id}/disks/{diskId}", h.renameWorkspaceDisk)
	r.Post("/spaces/{id}/disks/{diskId}/refresh", h.refreshWorkspaceDisk)
	r.Delete("/spaces/{id}/disks/{diskId}", h.deleteWorkspaceDisk)
	r.Get("/spaces/{id}/workspace-cleanups/{operationId}", h.getWorkspaceCleanup)
}

func workspaceStatusError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		httpx.Error(w, http.StatusNotFound, "workspace resource not found")
	case errors.Is(err, workspaces.ErrConflict), errors.Is(err, workspaces.ErrTargetRevoked), errors.Is(err, workspaces.ErrUnverified):
		httpx.Error(w, http.StatusConflict, err.Error())
	default:
		statusErr(w, err)
	}
}

func (h *handler) listWorkspaceDisks(w http.ResponseWriter, r *http.Request) {
	p, space := principal(r), chi.URLParam(r, "id")
	if !computerScopeAllowed(p, space, "") {
		httpx.Error(w, 403, "workspace scope denied")
		return
	}
	if _, err := h.store.GetSpace(r.Context(), p.TenantID, space); err != nil {
		statusErr(w, err)
		return
	}
	disks, err := h.workspaceStore().Disks(r.Context(), p.TenantID, space)
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	cleanups, err := h.workspaceStore().Cleanups(r.Context(), p.TenantID, space)
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"disks": disks, "cleanups": cleanups})
}

func (h *handler) workspaceDiskNode(ctx context.Context, tenant, node string) (*runnerSession, string, error) {
	var incarnation string
	var generation int64
	if err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT incarnation,connection_generation FROM runtime_nodes WHERE id=? AND (tenant_id=? OR is_shared=TRUE) AND kind IN ('server','computer')`), node, tenant).Scan(&incarnation, &generation); err != nil {
		return nil, "", err
	}
	if strings.HasPrefix(incarnation, "legacy:") || (incarnation != "" && !protocol.ValidIdentity(incarnation)) {
		return nil, "", workspaces.ErrUnverified
	}
	runner := h.hub.current(node, generation)
	if runner == nil {
		return nil, "", errors.New("runtime node agent is offline")
	}
	var info struct {
		Capabilities struct {
			WorkspaceV2 bool `json:"workspaceProtocolV2"`
		} `json:"capabilities"`
	}
	if err := runner.call(ctx, "sys.info", map[string]any{}, &info); err != nil {
		return nil, "", err
	}
	if !info.Capabilities.WorkspaceV2 {
		return nil, "", errors.New("update the runtime node to support managed workspace disks")
	}
	if incarnation == "" {
		pinned, err := h.pinEmptyWorkspaceNodeIncarnation(ctx, runner, node)
		if err != nil {
			return nil, "", err
		}
		return runner, pinned, nil
	}
	if err := verifyWorkspaceNode(ctx, runner, incarnation); err != nil {
		return nil, "", err
	}
	return runner, incarnation, nil
}

func (h *handler) pinEmptyWorkspaceNodeIncarnation(ctx context.Context, runner *runnerSession, node string) (string, error) {
	var identity struct {
		Version     int    `json:"version"`
		Incarnation string `json:"incarnation"`
	}
	if err := runner.call(ctx, "workspace.identity", map[string]any{}, &identity); err != nil {
		return "", err
	}
	if identity.Version != 1 || !protocol.ValidIdentity(identity.Incarnation) || strings.HasPrefix(identity.Incarnation, "legacy:") {
		return "", workspaces.ErrUnverified
	}
	var installationIncarnation string
	err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT COALESCE(node_incarnation,'') FROM node_installations WHERE node_id=?`), node).Scan(&installationIncarnation)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if installationIncarnation != "" && installationIncarnation != identity.Incarnation {
		return "", workspaces.ErrUnverified
	}
	if err := h.syncWorkspaceRevocations(ctx, runner); err != nil {
		return "", err
	}
	// Recheck the live installation, token and socket generation at the write
	// as well. A racing periodic probe may only pin the very same identity.
	runner.refreshMu.Lock()
	defer runner.refreshMu.Unlock()
	if current, err := h.hub.get(node); err != nil || current != runner {
		return "", workspaces.ErrTargetRevoked
	}
	bound := runner.binding(ctx, runner.generation).Where("kind IN ('server','computer')")
	res := bound.Session(&gorm.Session{}).Where("incarnation=''").UpdateColumns(map[string]any{"incarnation": identity.Incarnation, "updated_at": runtimeTimeString(h.store.now())})
	if res.Error != nil {
		return "", res.Error
	}
	if res.RowsAffected == 0 {
		var matches int64
		if err := bound.Where("incarnation=?", identity.Incarnation).Count(&matches).Error; err != nil {
			return "", err
		}
		if matches != 1 {
			return "", workspaces.ErrUnverified
		}
	}
	if previous := runner.info.Load(); previous != nil {
		pinned := *previous
		pinned.incarnation = identity.Incarnation
		runner.info.Store(&pinned)
	}
	return identity.Incarnation, nil
}

func verifyWorkspaceNode(ctx context.Context, runner *runnerSession, incarnation string) error {
	var identity struct {
		Version     int    `json:"version"`
		Incarnation string `json:"incarnation"`
	}
	if err := runner.call(ctx, "workspace.identity", map[string]any{}, &identity); err != nil {
		return err
	}
	if identity.Version != 1 || identity.Incarnation != incarnation {
		return workspaces.ErrUnverified
	}
	return nil
}

func (h *handler) createWorkspaceDisk(w http.ResponseWriter, r *http.Request) {
	if !h.manageComputerScope(w, r) {
		return
	}
	var in struct {
		Name   string `json:"name"`
		NodeID string `json:"nodeId"`
	}
	if httpx.DecodeJSON(r, &in) != nil || strings.TrimSpace(in.Name) == "" || len(strings.TrimSpace(in.Name)) > 200 || !protocol.ValidIdentity(in.NodeID) {
		httpx.Error(w, 400, "disk name and nodeId required")
		return
	}
	p, space := principal(r), chi.URLParam(r, "id")
	runner, incarnation, err := h.workspaceDiskNode(r.Context(), p.TenantID, in.NodeID)
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	disk, err := h.workspaceStore().RegisterDisk(r.Context(), p.TenantID, space, h.store.id(), in.Name, in.NodeID, incarnation, h.store.now())
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	if err := h.observeWorkspaceDisk(r.Context(), runner, disk); err != nil {
		// Allocation intent survives a lost reply. Refresh retries this exact disk.
		_ = h.workspaceStore().DiskError(r.Context(), disk, err, h.store.now())
	}
	disk, err = h.workspaceStore().Disk(r.Context(), p.TenantID, space, disk.ID)
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"disk": disk})
}

func (h *handler) observeWorkspaceDisk(ctx context.Context, runner *runnerSession, disk workspaces.Disk) error {
	method := "workspace.disk.usage"
	if disk.State == "pending" {
		method = "workspace.disk.allocate"
	}
	var result struct {
		Disk      protocol.Disk `json:"disk"`
		UsedBytes int64         `json:"usedBytes"`
	}
	if err := runner.call(ctx, method, disk.Wire(), &result); err != nil {
		return err
	}
	if result.Disk != disk.Wire() || result.UsedBytes < 0 {
		return workspaces.ErrUnverified
	}
	if disk.State == "pending" {
		return h.workspaceStore().VerifyDisk(ctx, disk, result.UsedBytes, h.store.now())
	}
	return h.workspaceStore().SampleUsage(ctx, disk, result.UsedBytes, h.store.now())
}

func (h *handler) refreshWorkspaceDisk(w http.ResponseWriter, r *http.Request) {
	if !h.manageComputerScope(w, r) {
		return
	}
	p, space, id := principal(r), chi.URLParam(r, "id"), chi.URLParam(r, "diskId")
	disk, err := h.workspaceStore().Disk(r.Context(), p.TenantID, space, id)
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	if disk.NodeRemovedAt != nil || disk.State != "pending" && disk.State != "available" && disk.State != "attached" {
		workspaceStatusError(w, workspaces.ErrConflict)
		return
	}
	runner, incarnation, err := h.workspaceDiskNode(r.Context(), p.TenantID, disk.NodeID)
	if err == nil && incarnation != disk.NodeIncarnation {
		err = workspaces.ErrUnverified
	}
	if err == nil {
		err = h.observeWorkspaceDisk(r.Context(), runner, disk)
	}
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	disk, err = h.workspaceStore().Disk(r.Context(), p.TenantID, space, id)
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"disk": disk})
}

func (h *handler) renameWorkspaceDisk(w http.ResponseWriter, r *http.Request) {
	if !h.manageComputerScope(w, r) {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if httpx.DecodeJSON(r, &in) != nil || strings.TrimSpace(in.Name) == "" || len(strings.TrimSpace(in.Name)) > 200 {
		httpx.Error(w, 400, "disk name required (maximum 200 bytes)")
		return
	}
	p, space, id := principal(r), chi.URLParam(r, "id"), chi.URLParam(r, "diskId")
	if err := h.workspaceStore().RenameDisk(r.Context(), p.TenantID, space, id, in.Name, h.store.now()); err != nil {
		workspaceStatusError(w, err)
		return
	}
	disk, err := h.workspaceStore().Disk(r.Context(), p.TenantID, space, id)
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"disk": disk})
}

func (h *handler) deleteWorkspaceDisk(w http.ResponseWriter, r *http.Request) {
	if !h.manageComputerScope(w, r) {
		return
	}
	var in struct {
		RequestID string `json:"requestId"`
	}
	if httpx.DecodeJSON(r, &in) != nil || !protocol.ValidIdentity(in.RequestID) {
		httpx.Error(w, 400, "requestId required")
		return
	}
	p, space, id := principal(r), chi.URLParam(r, "id"), chi.URLParam(r, "diskId")
	operation, err := h.workspaceStore().DeleteDisk(r.Context(), p.TenantID, space, id, in.RequestID, h.store.id(), h.store.now())
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"operationId": operation.ID, "operation": operation})
}

func (h *handler) getWorkspaceCleanup(w http.ResponseWriter, r *http.Request) {
	p, space := principal(r), chi.URLParam(r, "id")
	if !computerScopeAllowed(p, space, "") {
		httpx.Error(w, 403, "workspace scope denied")
		return
	}
	if _, err := h.store.GetSpace(r.Context(), p.TenantID, space); err != nil {
		statusErr(w, err)
		return
	}
	operation, err := h.workspaceStore().Cleanup(r.Context(), p.TenantID, space, chi.URLParam(r, "operationId"))
	if err != nil {
		workspaceStatusError(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"operation": operation})
}

func supportsWorkspaceProtocol(raw string) bool {
	var capabilities struct {
		WorkspaceV2 bool `json:"workspaceProtocolV2"`
	}
	return json.Unmarshal([]byte(raw), &capabilities) == nil && capabilities.WorkspaceV2
}

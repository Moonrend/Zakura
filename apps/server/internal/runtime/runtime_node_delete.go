package runtime

import (
	"context"
	"errors"
	"net/http"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

var errRuntimeNodeBound = errors.New("delete or move the current workspaces before removing this node")
var errRuntimeNodeHasComputers = errors.New("remove the computers attached to this node before removing it")

func (h *handler) deleteRuntimeNode(w http.ResponseWriter, r *http.Request) {
	p, id := principal(r), chi.URLParam(r, "id")
	if p.SpaceID != "" || p.AgentID != "" || p.APIKey && !APIKeyScopeAllows(p, "computers:manage") {
		httpx.Error(w, http.StatusForbidden, "node management permission required")
		return
	}
	if !requirePermission(w, r, perm.DevicesManage) {
		return
	}
	err := h.removeRuntimeNode(r.Context(), p.TenantID, id)
	if err != nil {
		switch {
		case errors.Is(err, errRuntimeNodeBound):
			runtimeNodeError(w, http.StatusConflict, codeRuntimeNodeBound, "这台设备上还有工作区，请先删除或迁移这些工作区")
		case errors.Is(err, errRuntimeNodeHasComputers):
			runtimeNodeError(w, http.StatusConflict, codeRuntimeNodeHasComputers, "还有电脑绑定在这台设备上，请先在空间设置中移除这些电脑")
		default:
			statusErr(w, err)
		}
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "synchronizationStopped": true})
}

func (h *handler) removeRuntimeNode(ctx context.Context, tenant, id string) error {
	now := h.store.now()
	var rev directRevocation
	err := h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock owners in the same order as attachment and retirement. A concurrent
		// replacement on a different node remains independent of this deletion.
		if err := tx.Exec(`UPDATE spaces SET workspace_generation=workspace_generation WHERE tenant_id=? AND (runtime_node_id=? OR id IN (SELECT space_id FROM computers WHERE tenant_id=? AND runtime_node_id=? AND provider='remote_agent'))`, tenant, id, tenant, id).Error; err != nil {
			return err
		}
		result := tx.Table("runtime_nodes").Where("tenant_id=? AND id=? AND is_shared=FALSE AND kind<>'local'", tenant, id).UpdateColumn("status", gorm.Expr("status"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrNotFound
		}
		var bound int64
		if err := tx.Table("spaces").Where("runtime_node_id=?", id).Count(&bound).Error; err != nil {
			return err
		}
		if bound != 0 {
			return errRuntimeNodeBound
		}
		// Direct bindings follow the device. Retain historical run pins but
		// remove the device from every catalog and future chat selection.
		if err := rev.revoke(tx, tenant, "", id); err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE computers SET runtime_node_id=NULL WHERE tenant_id=? AND runtime_node_id=? AND provider='remote_agent'`, tenant, id).Error; err != nil {
			return err
		}
		// Server computers follow their Space; other attachments still block deletion.
		if err := tx.Table("computers").Where("tenant_id=? AND runtime_node_id=? AND role<>'server' AND deletion_pending=FALSE", tenant, id).Count(&bound).Error; err != nil {
			return err
		}
		if bound != 0 {
			return errRuntimeNodeHasComputers
		}
		if err := tx.Exec(`UPDATE node_installations SET revoked=TRUE WHERE tenant_id=? AND node_id=?`, tenant, id).Error; err != nil {
			return err
		}
		message := "Node removed; synchronization stopped. Remote files and processes were not confirmed deleted."
		if err := tx.Exec(`UPDATE workspace_cleanup_tombstones SET pending=FALSE,phase='node_removed',token='',last_error=?,updated_at=? WHERE tenant_id=? AND node_id=? AND pending=TRUE`, message, now.UnixMilli(), tenant, id).Error; err != nil {
			return err
		}
		// Preserve attachment and release evidence. Node removal is never a disk
		// release acknowledgment and must not make a retained disk reusable.
		if err := tx.Exec(`UPDATE workspace_disks SET node_removed_at=?,state=CASE WHEN state='delete_pending' THEN 'deleted' ELSE state END,last_error=?,updated_at=? WHERE tenant_id=? AND node_id=? AND state<>'deleted'`, runtimeTimeString(now), message, runtimeTimeString(now), tenant, id).Error; err != nil {
			return err
		}
		return tx.Where("tenant_id=? AND id=?", tenant, id).Delete(&models.RuntimeNode{}).Error
	})
	if err != nil {
		return err
	}
	runnerTokenCache.Delete(id)
	if h.hub != nil {
		h.hub.mu.RLock()
		session := h.hub.sessions[id]
		h.hub.mu.RUnlock()
		if session != nil {
			session.ready.Store(false)
			session.close(errors.New("runtime node removed"))
			h.hub.remove(session)
		}
	}
	h.finishDirectRevocation(ctx, tenant, rev, "deleted")
	return nil
}

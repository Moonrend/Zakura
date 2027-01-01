package runtime

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

type directAccessRow struct {
	NodeID  string `gorm:"column:node_id" json:"nodeId"`
	SpaceID string `gorm:"column:space_id" json:"spaceId"`
	Name    string `gorm:"column:name" json:"name"`
	Enabled bool   `gorm:"column:enabled" json:"enabled"`
	Online  bool   `gorm:"-" json:"online"`
}

func (h *handler) directOnline(node string) bool {
	session, err := h.hub.get(node)
	if err != nil {
		return false
	}
	info := session.info.Load()
	return info != nil && info.Kind == "computer"
}

// Read the same grants from either the device or the Space settings page.
func (h *handler) listDirectAccess(w http.ResponseWriter, r *http.Request) {
	p, ctx := principal(r), r.Context()
	space, node := chi.URLParam(r, "id"), chi.URLParam(r, "node")
	if space != "" {
		if !h.manageComputerScope(w, r) {
			return
		}
	} else if !canManageComputers(p, "") {
		httpx.Error(w, http.StatusForbidden, "computer management permission required")
		return
	}
	name, filter, value := "n.name", "s.id=? AND n.last_seen_at IS NOT NULL", space
	if node != "" {
		name, filter, value = "s.name", "n.id=?", node
	}
	rows := []directAccessRow{}
	err := h.deps.Gorm.WithContext(ctx).Raw(`SELECT n.id AS node_id,s.id AS space_id,`+name+` AS name, x.node_id IS NULL AS enabled
 FROM spaces s JOIN runtime_nodes n ON n.tenant_id=s.tenant_id
 LEFT JOIN direct_computer_exclusions x ON x.tenant_id=s.tenant_id AND x.space_id=s.id AND x.node_id=n.id
 WHERE s.tenant_id=? AND s.deletion_pending=FALSE AND n.kind='computer' AND n.is_shared=FALSE AND `+filter+` ORDER BY `+name+`,s.id,n.id`, p.TenantID, value).Scan(&rows).Error
	if err != nil {
		statusErr(w, err)
		return
	}
	for i := range rows {
		rows[i].Online = h.directOnline(rows[i].NodeID)
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, 200, rows)
}

func (h *handler) setDirectAccess(w http.ResponseWriter, r *http.Request) {
	if !h.manageComputerScope(w, r) {
		return
	}
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if httpx.DecodeJSON(r, &input) != nil || input.Enabled == nil {
		httpx.Error(w, 400, "enabled is required")
		return
	}
	ctx, tenant := r.Context(), principal(r).TenantID
	space, node := chi.URLParam(r, "id"), chi.URLParam(r, "node")
	if err := h.changeDirectAccess(ctx, tenant, space, node, *input.Enabled); err != nil {
		computerStatusError(w, err)
		return
	}
	httpx.JSON(w, 200, input)
}

// Serialize access changes with ticket issuance and Store.SetSessionDefault.
func lockDirectAccess(tx *gorm.DB, tenant, space string) error {
	lock := tx.Exec(`UPDATE spaces SET deletion_pending=FALSE WHERE id=? AND tenant_id=? AND deletion_pending=FALSE`, space, tenant)
	if lock.Error != nil {
		return lock.Error
	}
	if lock.RowsAffected != 1 {
		return sql.ErrNoRows
	}
	return nil
}

type directRevocation struct {
	bindings []struct {
		Space string `gorm:"column:space_id"`
		ID    string `gorm:"column:id"`
	}
	released []struct {
		Session  string `gorm:"column:session_id"`
		Computer string `gorm:"column:computer_id"`
		Name     string `gorm:"column:name"`
	}
}

// An empty Space means the device itself is being removed from this tenant.
func (rev *directRevocation) revoke(tx *gorm.DB, tenant, space, node string) error {
	query := tx.Table("computers").Select("id,space_id").Where("tenant_id=? AND provider='remote_agent' AND runtime_node_id=?", tenant, node)
	if space != "" {
		query = query.Where("space_id=?", space)
	}
	if err := query.Scan(&rev.bindings).Error; err != nil || len(rev.bindings) == 0 {
		return err
	}
	ids := make([]string, len(rev.bindings))
	for i, binding := range rev.bindings {
		ids[i] = binding.ID
	}
	if err := tx.Raw(`SELECT d.session_id,d.computer_id,CASE WHEN c.id LIKE 'direct:%' THEN n.name ELSE c.name END AS name
 FROM session_computer_defaults d JOIN computers c ON c.id=d.computer_id AND c.tenant_id=d.tenant_id AND c.space_id=d.space_id
 JOIN runtime_nodes n ON n.id=c.runtime_node_id AND n.tenant_id=c.tenant_id
 WHERE d.tenant_id=? AND d.computer_id IN ?`, tenant, ids).Scan(&rev.released).Error; err != nil {
		return err
	}
	if err := tx.Exec(`UPDATE session_computer_defaults SET computer_id=NULL WHERE tenant_id=? AND computer_id IN ?`, tenant, ids).Error; err != nil {
		return err
	}
	return tx.Exec(`DELETE FROM runtime_connection_tickets WHERE tenant_id=? AND node_id=? AND computer_id IN ?`, tenant, node, ids).Error
}

func (h *handler) changeDirectAccess(ctx context.Context, tenant, space, node string, enabled bool) error {
	var rev directRevocation
	err := h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDirectAccess(tx, tenant, space); err != nil {
			return err
		}
		var count int64
		if err := tx.Table("runtime_nodes").Where("tenant_id=? AND id=? AND kind='computer' AND is_shared=FALSE", tenant, node).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return sql.ErrNoRows
		}
		if enabled {
			return tx.Exec(`DELETE FROM direct_computer_exclusions WHERE tenant_id=? AND space_id=? AND node_id=?`, tenant, space, node).Error
		}
		if err := tx.Exec(`INSERT INTO direct_computer_exclusions(tenant_id,space_id,node_id) VALUES(?,?,?) ON CONFLICT DO NOTHING`, tenant, space, node).Error; err != nil {
			return err
		}
		return rev.revoke(tx, tenant, space, node)
	})
	if err != nil {
		return err
	}
	h.finishDirectRevocation(ctx, tenant, rev, "disabled")
	return nil
}

func (h *handler) finishDirectRevocation(ctx context.Context, tenant string, rev directRevocation, reason string) {
	// Revocation is durable before closing sockets. Another server also checks
	// the grant on each input, frame, and ticket renewal.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, binding := range rev.bindings {
		_ = h.closeMatchingWorkspaceBridges(cleanup, tenant, binding.Space, binding.ID, "")
	}
	for _, selection := range rev.released {
		_ = h.deps.Gorm.WithContext(cleanup).Transaction(func(tx *gorm.DB) error {
			_, err := h.store.appendEventTx(cleanup, tx, selection.Session, sessionComputerReleasedEvent, nil, map[string]any{"reason": reason, "computerId": selection.Computer, "computerName": selection.Name, "provider": "remote_agent"})
			return err
		})
	}
}

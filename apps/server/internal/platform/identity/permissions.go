// SPDX-License-Identifier: AGPL-3.0-or-later
package identity

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
)

func registerPermissionRoutes(pr chi.Router, s *Service) {
	pr.Get("/api/me/permissions", s.myPermissions)
	pr.Get("/api/tenant/permissions", s.tenantPermissions)
	pr.Put("/api/tenant/permissions/member-defaults", s.putDefaults(memberDefaultsSpec))
	pr.Put("/api/tenant/permissions/agent-defaults", s.putDefaults(agentDefaultsSpec))
	pr.Put("/api/tenant/members/{id}/permissions", s.putMemberPermissions)
	pr.Get("/api/agents/{id}/permissions", s.agentPermissions)
	pr.Put("/api/agents/{id}/permissions", s.putAgentPermissions)
}

// Granting permissions is owner/admin work and never itself grantable.
func permissionAdmin(w http.ResponseWriter, r *http.Request) (httpx.Principal, bool) {
	p, _ := httpx.PrincipalFrom(r.Context())
	if p.APIKey || p.OAuth || p.IsResourceBound() || (p.Role != "owner" && p.Role != "admin") {
		httpx.Error(w, 403, "Admin only")
		return p, false
	}
	return p, true
}

func (s *Service) myPermissions(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	httpx.JSON(w, 200, map[string]any{"role": p.Role, "permissions": p.Permissions.Map()})
}

func (s *Service) tenantPermissions(w http.ResponseWriter, r *http.Request) {
	p, ok := permissionAdmin(w, r)
	if !ok {
		return
	}
	var tenant models.Tenant
	if err := s.gdb(r.Context()).Select("member_permissions_json,agent_permissions_json").Where("id = ?", p.TenantID).Take(&tenant).Error; err != nil {
		httpx.Error(w, 500, "query failed")
		return
	}
	httpx.JSON(w, 200, map[string]any{"catalog": perm.Catalog, "memberDefaults": perm.MemberDefaults(tenant.MemberPermissionsJSON).Map(), "agentDefaults": perm.AgentDefaults(tenant.AgentPermissionsJSON).Map()})
}

type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Service) memberDefaultsJSON(ctx context.Context, q rowQueryer, tenantID string) (string, error) {
	var raw string
	err := q.QueryRowContext(ctx, s.q(`SELECT member_permissions_json FROM tenants WHERE id=?`), tenantID).Scan(&raw)
	return raw, err
}

func (s *Service) agentDefaultsJSON(ctx context.Context, q rowQueryer, tenantID string) (string, error) {
	var raw string
	err := q.QueryRowContext(ctx, s.q(`SELECT agent_permissions_json FROM tenants WHERE id=?`), tenantID).Scan(&raw)
	return raw, err
}

// defaultsSpec is one team-level default set: members or Agents.
type defaultsSpec struct {
	column, action, responseKey string
	load                        func(*Service, context.Context, rowQueryer, string) (string, error)
	apply                       func(string) perm.Set
}

var (
	memberDefaultsSpec = defaultsSpec{"member_permissions_json", "tenant.permissions.member_defaults_updated", "memberDefaults", (*Service).memberDefaultsJSON, perm.MemberDefaults}
	agentDefaultsSpec  = defaultsSpec{"agent_permissions_json", "tenant.permissions.agent_defaults_updated", "agentDefaults", (*Service).agentDefaultsJSON, perm.AgentDefaults}
)

func unknownPermission(w http.ResponseWriter, key string) {
	httpx.JSON(w, 400, map[string]any{"error": "unknown permission: " + key, "code": "unknown_permission", "permission": key})
}

func (s *Service) putDefaults(spec defaultsSpec) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := permissionAdmin(w, r)
		if !ok {
			return
		}
		var b struct {
			Permissions map[string]bool `json:"permissions"`
		}
		if httpx.DecodeJSON(r, &b) != nil || b.Permissions == nil {
			httpx.Error(w, 400, "permissions required")
			return
		}
		for key := range b.Permissions {
			if !perm.Known(key) {
				unknownPermission(w, key)
				return
			}
		}
		var after map[string]bool
		err := appdeps.InTx(r.Context(), s.deps.DB, func(tx *sql.Tx) error {
			raw, e := spec.load(s, r.Context(), tx, p.TenantID)
			if e != nil {
				return e
			}
			before := spec.apply(raw).Map()
			after = spec.apply(raw).Map()
			for key, on := range b.Permissions {
				after[key] = on
			}
			encoded, _ := json.Marshal(after)
			if _, e = tx.ExecContext(r.Context(), s.q(`UPDATE tenants SET `+spec.column+`=?,updated_at=? WHERE id=?`), string(encoded), s.now(), p.TenantID); e != nil {
				return e
			}
			return s.appendAuditTx(r.Context(), tx, p.TenantID, spec.action, p.UserID, "tenant", p.TenantID, map[string]any{"before": before, "after": after})
		})
		if err != nil {
			httpx.Error(w, 500, "update failed")
			return
		}
		httpx.JSON(w, 200, map[string]any{spec.responseKey: after})
	}
}

// decodeOverrides reads {overrides: {key: "allow" | "deny" | null}}.
func decodeOverrides(w http.ResponseWriter, r *http.Request) (map[string]*string, bool) {
	var b struct {
		Overrides map[string]*string `json:"overrides"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.Overrides == nil {
		httpx.Error(w, 400, "overrides required")
		return nil, false
	}
	for key, value := range b.Overrides {
		if !perm.Known(key) {
			unknownPermission(w, key)
			return nil, false
		}
		if value != nil && *value != perm.Allow && *value != perm.Deny {
			httpx.Error(w, 400, "override must be allow, deny or null")
			return nil, false
		}
	}
	return b.Overrides, true
}

func mergeOverrides(raw string, changes map[string]*string) (before, after map[string]string, encoded string) {
	before, after = perm.Overrides(raw), perm.Overrides(raw)
	for key, value := range changes {
		if value == nil {
			delete(after, key)
		} else {
			after[key] = *value
		}
	}
	b, _ := json.Marshal(after)
	return before, after, string(b)
}

// agentPermissions is what keys bound to the Agent may do; anyone who can see
// the Agent may read it.
func (s *Service) agentPermissions(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	agentID := httpx.Param(r, "id")
	if err := httpx.AuthorizeResource(r.Context(), s.deps, p, "", agentID); err != nil {
		httpx.Error(w, 404, "agent not found")
		return
	}
	var agent models.Agent
	if err := s.gdb(r.Context()).Select("permission_overrides_json").Where("id = ? AND tenant_id = ?", agentID, p.TenantID).Take(&agent).Error; err != nil {
		httpx.Error(w, 404, "agent not found")
		return
	}
	var tenant models.Tenant
	if err := s.gdb(r.Context()).Select("agent_permissions_json").Where("id = ?", p.TenantID).Take(&tenant).Error; err != nil {
		httpx.Error(w, 500, "query failed")
		return
	}
	httpx.JSON(w, 200, map[string]any{"permissions": perm.EffectiveAgent(tenant.AgentPermissionsJSON, agent.PermissionOverridesJSON).Map(), "overrides": perm.Overrides(agent.PermissionOverridesJSON)})
}

func (s *Service) putAgentPermissions(w http.ResponseWriter, r *http.Request) {
	p, ok := permissionAdmin(w, r)
	if !ok {
		return
	}
	changes, ok := decodeOverrides(w, r)
	if !ok {
		return
	}
	agentID := httpx.Param(r, "id")
	var result map[string]any
	err := appdeps.InTx(r.Context(), s.deps.DB, func(tx *sql.Tx) error {
		var raw string
		if e := tx.QueryRowContext(r.Context(), s.q(`SELECT permission_overrides_json FROM agents WHERE id=? AND tenant_id=?`), agentID, p.TenantID).Scan(&raw); e != nil {
			return e
		}
		before, after, encoded := mergeOverrides(raw, changes)
		if _, e := tx.ExecContext(r.Context(), s.q(`UPDATE agents SET permission_overrides_json=? WHERE id=? AND tenant_id=?`), encoded, agentID, p.TenantID); e != nil {
			return e
		}
		defaults, e := s.agentDefaultsJSON(r.Context(), tx, p.TenantID)
		if e != nil {
			return e
		}
		result = map[string]any{"permissions": perm.EffectiveAgent(defaults, encoded).Map(), "overrides": after}
		return s.appendAuditTx(r.Context(), tx, p.TenantID, "agent.permissions_updated", p.UserID, "agent", agentID, map[string]any{"before": before, "after": after})
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		httpx.Error(w, 404, "agent not found")
	case err != nil:
		httpx.Error(w, 500, "update failed")
	default:
		httpx.JSON(w, 200, result)
	}
}

var errAdminHasAll = errors.New("admin has all permissions")

func (s *Service) putMemberPermissions(w http.ResponseWriter, r *http.Request) {
	p, ok := permissionAdmin(w, r)
	if !ok {
		return
	}
	changes, ok := decodeOverrides(w, r)
	if !ok {
		return
	}
	memberID := httpx.Param(r, "id")
	var result map[string]any
	err := appdeps.InTx(r.Context(), s.deps.DB, func(tx *sql.Tx) error {
		var userID, role, raw string
		var admin bool
		if e := tx.QueryRowContext(r.Context(), s.q(`SELECT m.user_id,m.role,m.permission_overrides_json,u.is_platform_admin FROM tenant_memberships m JOIN users u ON u.id=m.user_id WHERE m.id=? AND m.tenant_id=?`), memberID, p.TenantID).Scan(&userID, &role, &raw, &admin); e != nil {
			return e
		}
		if perm.AllRoles(role, false) {
			return errAdminHasAll
		}
		before, after, encoded := mergeOverrides(raw, changes)
		if _, e := tx.ExecContext(r.Context(), s.q(`UPDATE tenant_memberships SET permission_overrides_json=? WHERE id=? AND tenant_id=?`), encoded, memberID, p.TenantID); e != nil {
			return e
		}
		defaults, e := s.memberDefaultsJSON(r.Context(), tx, p.TenantID)
		if e != nil {
			return e
		}
		result = map[string]any{"id": memberID, "overrides": after, "permissions": perm.Effective(role, admin, defaults, encoded).Map()}
		return s.appendAuditTx(r.Context(), tx, p.TenantID, "tenant.member.permissions_updated", p.UserID, "membership", memberID, map[string]any{"userId": userID, "before": before, "after": after})
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		httpx.Error(w, 404, "member not found")
	case errors.Is(err, errAdminHasAll):
		httpx.JSON(w, 409, map[string]any{"error": "所有者和管理员拥有全部权限，不能单独设置。", "code": "role_has_all_permissions"})
	case err != nil:
		httpx.Error(w, 500, "update failed")
	default:
		httpx.JSON(w, 200, result)
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func validModelCapability(capability string) bool {
	switch capability {
	case "chat", "embedding", "rerank", "image", "video", "evaluation":
		return true
	}
	return false
}

func (h *handler) patchUpstream(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	m, e := decodeMap(r)
	if e != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	currentUpstream, e := h.store.GetUpstream(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	effectiveProtocol := currentUpstream.Protocol
	if value, exists := m["protocol"]; exists {
		protocol, ok := value.(string)
		if !ok || ((protocol == "typesafe") != (currentUpstream.Protocol == "typesafe")) {
			httpx.Error(w, 400, "Jev provider protocol cannot be changed")
			return
		}
		effectiveProtocol = protocol
		if protocol != currentUpstream.Protocol && (subscriptionKind(protocol) != "" || subscriptionKind(currentUpstream.Protocol) != "") {
			httpx.Error(w, 400, "请为不同订阅协议创建独立供应商")
			return
		}
	}
	if err := validateUpstreamForSaaS(h.deps, effectiveProtocol, nil); err != nil {
		statusErr(w, err)
		return
	}
	sets := []string{}
	args := []any{}
	for k, col := range map[string]string{"name": "name", "slug": "slug", "protocol": "protocol", "status": "status"} {
		if v, ok := m[k]; ok {
			sets = append(sets, col+"=?")
			args = append(args, v)
		}
	}
	if v, ok := m["config"]; ok {
		cfg, _ := v.(map[string]any)
		if cfg == nil {
			httpx.Error(w, 400, "config must be an object")
			return
		}
		cur, err := h.store.GetUpstream(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
		if err != nil {
			statusErr(w, err)
			return
		}
		curCfg := map[string]any{}
		if json.Unmarshal(cur.Config, &curCfg) != nil || curCfg == nil {
			httpx.Error(w, 400, "invalid stored upstream config")
			return
		}
		oldEnvelope, _ := curCfg["credentialEnc"].(string)
		// Normalize legacy plaintext before overlaying a blank/redacted client
		// value, so a no-op save cannot accidentally erase its credential.
		if err := protectModelConfig(h.deps.Secret, principal(r).TenantID, cur.ID, curCfg, oldEnvelope); err != nil {
			statusErr(w, err)
			return
		}
		oldEnvelope, _ = curCfg["credentialEnc"].(string)
		delete(curCfg, "credentialEnc")
		for key, value := range cfg {
			if key != "credentialEnc" {
				curCfg[key] = value
			}
		}
		cfg = curCfg
		mergedRaw, _ := json.Marshal(cfg)
		if err := validateUpstreamForSaaS(h.deps, effectiveProtocol, mergedRaw); err != nil {
			statusErr(w, err)
			return
		}
		if e := protectModelConfig(h.deps.Secret, principal(r).TenantID, chi.URLParam(r, "id"), cfg, oldEnvelope); e != nil {
			statusErr(w, e)
			return
		}
		b, _ := json.Marshal(cfg)
		sets = append(sets, "config_json=?")
		args = append(args, string(b))
	}
	if len(sets) == 0 {
		h.getUpstream(w, r)
		return
	}
	sets = append(sets, "updated_at=?")
	args = append(args, runtimeTimeString(h.store.now()), principal(r).TenantID, chi.URLParam(r, "id"))
	query := `UPDATE model_upstreams SET ` + strings.Join(sets, ",") + ` WHERE tenant_id=? AND id=?`
	_, changesConfig := m["config"]
	if changesConfig {
		query += ` AND config_json=?`
		args = append(args, string(currentUpstream.Config))
	}
	res := h.deps.Gorm.WithContext(r.Context()).Exec(query, args...)
	if res.Error != nil {
		statusErr(w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		if changesConfig {
			httpx.Error(w, http.StatusConflict, "provider configuration changed; reload and retry")
		} else {
			statusErr(w, ErrNotFound)
		}
		return
	}
	u, e := h.store.GetUpstream(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	mc := map[string]any{"removed": 0}
	list, err := h.fetchUpstreamModelList(r.Context(), principal(r).TenantID, u)
	if err != nil {
		mc["status"] = "unhealthy"
		mc["liveModels"] = 0
		mc["message"] = err.Error()
	} else if len(list) == 0 {
		mc["status"] = "empty"
		mc["liveModels"] = 0
	} else {
		mc["status"] = "healthy"
		mc["liveModels"] = len(list)
	}
	var resp map[string]any
	if e := json.Unmarshal(rawJSON(redactUpstream(u)), &resp); e != nil {
		statusErr(w, e)
		return
	}
	resp["modelCheck"] = mc
	httpx.JSON(w, 200, resp)
}
func (h *handler) getModelRoute(w http.ResponseWriter, r *http.Request) {
	var row struct {
		ID         string  `gorm:"column:id"`
		Name       string  `gorm:"column:name"`
		Slug       string  `gorm:"column:slug"`
		Capability string  `gorm:"column:capability"`
		Alias      *string `gorm:"column:alias"`
		UpstreamID string  `gorm:"column:upstream_id"`
		Model      string  `gorm:"column:model"`
		Options    string  `gorm:"column:options_json"`
		Priority   string  `gorm:"column:priority"`
		Weight     string  `gorm:"column:weight"`
		IsDefault  bool    `gorm:"column:is_default"`
		Status     string  `gorm:"column:status"`
		LastError  *string `gorm:"column:last_error"`
		CreatedAt  string  `gorm:"column:created_at"`
		UpdatedAt  string  `gorm:"column:updated_at"`
	}
	e := h.deps.Gorm.WithContext(r.Context()).Table("model_routes").Select("id,name,slug,capability,alias,upstream_id,model,options_json,priority,weight,is_default,status,last_error,created_at,updated_at").Where("tenant_id=? AND id=?", principal(r).TenantID, chi.URLParam(r, "id")).Take(&row).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		e = ErrNotFound
	}
	if e != nil {
		statusErr(w, e)
		return
	}
	x := ModelRoute{ID: row.ID, Name: row.Name, Slug: row.Slug, Capability: row.Capability, Alias: row.Alias, UpstreamID: row.UpstreamID, Model: row.Model, Options: json.RawMessage(row.Options), IsDefault: row.IsDefault, Status: row.Status, LastError: row.LastError, CreatedAt: parseTime(row.CreatedAt), UpdatedAt: parseTime(row.UpdatedAt)}
	x.Priority, _ = strconv.Atoi(row.Priority)
	x.Weight, _ = strconv.Atoi(row.Weight)
	httpx.JSON(w, 200, x)
}
func (h *handler) patchModelRoute(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	m, e := decodeMap(r)
	if e != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	current, e := h.loadModelRouteForTenant(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	capability, upstreamID := current.Capability, current.UpstreamID
	if value, exists := m["capability"]; exists {
		capability, _ = value.(string)
	}
	if value, exists := m["upstreamId"]; exists {
		upstreamID, _ = value.(string)
	}
	upstream, e := h.store.GetUpstream(r.Context(), principal(r).TenantID, upstreamID)
	if e != nil {
		statusErr(w, e)
		return
	}
	if e := validateProviderCapability(upstream.Protocol, capability); e != nil {
		httpx.Error(w, 400, e.Error())
		return
	}
	sets := []string{}
	args := []any{}
	for k, col := range map[string]string{"name": "name", "slug": "slug", "capability": "capability", "alias": "alias", "upstreamId": "upstream_id", "model": "model", "priority": "priority", "weight": "weight", "status": "status"} {
		if v, ok := m[k]; ok {
			sets = append(sets, col+"=?")
			args = append(args, v)
		}
	}
	if v, ok := m["options"]; ok {
		b, _ := json.Marshal(v)
		sets = append(sets, "options_json=?")
		args = append(args, string(b))
	}
	if len(sets) == 0 {
		h.getModelRoute(w, r)
		return
	}
	sets = append(sets, "updated_at=?")
	args = append(args, runtimeTimeString(h.store.now()), principal(r).TenantID, chi.URLParam(r, "id"))
	res := h.deps.Gorm.WithContext(r.Context()).Exec(`UPDATE model_routes SET `+strings.Join(sets, ",")+` WHERE tenant_id=? AND id=?`, args...)
	if res.Error != nil {
		statusErr(w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		statusErr(w, ErrNotFound)
		return
	}
	h.getModelRoute(w, r)
}

func (h *handler) loadModelRouteForTenant(ctx context.Context, tenant, id string) (ModelRoute, error) {
	var row struct {
		ID         string  `gorm:"column:id"`
		Name       string  `gorm:"column:name"`
		Slug       string  `gorm:"column:slug"`
		Capability string  `gorm:"column:capability"`
		Alias      *string `gorm:"column:alias"`
		UpstreamID string  `gorm:"column:upstream_id"`
		Model      string  `gorm:"column:model"`
		Options    string  `gorm:"column:options_json"`
		Priority   string  `gorm:"column:priority"`
		Weight     string  `gorm:"column:weight"`
		IsDefault  bool    `gorm:"column:is_default"`
		Status     string  `gorm:"column:status"`
		LastError  *string `gorm:"column:last_error"`
		CreatedAt  string  `gorm:"column:created_at"`
		UpdatedAt  string  `gorm:"column:updated_at"`
	}
	e := h.deps.Gorm.WithContext(ctx).Table("model_routes").Select("id,name,slug,capability,alias,upstream_id,model,options_json,priority,weight,is_default,status,last_error,created_at,updated_at").Where("tenant_id=? AND id=?", tenant, id).Take(&row).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return ModelRoute{}, ErrNotFound
	}
	if e != nil {
		return ModelRoute{}, e
	}
	x := ModelRoute{ID: row.ID, Name: row.Name, Slug: row.Slug, Capability: row.Capability, Alias: row.Alias, UpstreamID: row.UpstreamID, Model: row.Model, Options: json.RawMessage(row.Options), IsDefault: row.IsDefault, Status: row.Status, LastError: row.LastError, CreatedAt: parseTime(row.CreatedAt), UpdatedAt: parseTime(row.UpdatedAt)}
	x.Priority, _ = strconv.Atoi(row.Priority)
	x.Weight, _ = strconv.Atoi(row.Weight)
	return x, nil
}

func (h *handler) setDefaultModelRoute(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	httpx.Error(w, http.StatusGone, "Model defaults are now per Space. Use PUT /api/spaces/{id}/gateway/config")
}

// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type UpstreamModel struct {
	ID             string          `json:"id"`
	UpstreamID     string          `json:"upstreamId"`
	NativeModel    string          `json:"nativeModel"`
	CanonicalModel string          `json:"canonicalModel"`
	DisplayName    *string         `json:"displayName"`
	Capability     string          `json:"capability"`
	Weight         float64         `json:"weight"`
	IsDefault      bool            `json:"isDefault"`
	Options        json.RawMessage `json:"options"`
	Meta           json.RawMessage `json:"meta"`
	Status         string          `json:"status"`
	LastError      *string         `json:"lastError"`
	SyncedAt       *string         `json:"syncedAt"`
	CreatedAt      string          `json:"createdAt"`
	UpdatedAt      string          `json:"updatedAt"`
}

type LogicalModel struct {
	CanonicalModel string          `json:"canonicalModel"`
	DisplayName    string          `json:"displayName"`
	Capability     string          `json:"capability"`
	IsDefault      bool            `json:"isDefault"`
	Deployments    []UpstreamModel `json:"deployments"`
}

type remoteModel struct {
	Meta       map[string]any `json:"meta,omitempty"`
	ID         string         `json:"id"`
	Name       string         `json:"name,omitempty"`
	OwnedBy    string         `json:"ownedBy,omitempty"`
	Capability string         `json:"capability,omitempty"`
}

type modelItem struct {
	Slug         string         `json:"slug"`
	Meta         map[string]any `json:"-"`
	Capability   string         `json:"capability"`
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Model        string         `json:"model"`
	ModelID      string         `json:"modelId"`
	DisplayName  string         `json:"display_name"`
	OwnedBySnake string         `json:"owned_by"`
	OwnedByCamel string         `json:"ownedBy"`
}

func (m *modelItem) UnmarshalJSON(data []byte) error {
	type item modelItem
	if err := json.Unmarshal(data, (*item)(m)); err != nil {
		return err
	}
	fields := catalogMetaJSON(string(data))
	m.Meta = gatewayModelMetadata(ModelRoute{}, string(raw(fields["metadata"])), string(data))
	delete(m.Meta, "name")
	delete(m.Meta, "context_length")
	delete(m.Meta, "max_output_tokens")
	if len(m.Meta) == 0 {
		m.Meta = nil
	}
	if !validModelCapability(m.Capability) || m.Capability == "evaluation" {
		m.Capability = "chat"
		outputs := gwMap(fields["modalities"])["output"]
		if outputs == nil {
			outputs = gwMap(fields["architecture"])["output_modalities"]
		}
		if outputs == nil {
			outputs = fields["output_modalities"]
		}
		if outputs == nil {
			name := strings.ToLower(catalogBaseID(firstNonEmpty(m.ID, m.Name, m.Model, m.ModelID)))
			switch {
			case strings.HasPrefix(name, "grok-imagine-video"), strings.HasPrefix(name, "sora-"), strings.HasPrefix(name, "veo-"):
				m.Capability = "video"
			case strings.HasPrefix(name, "gpt-image-"), strings.HasPrefix(name, "grok-imagine-image"), strings.HasPrefix(name, "dall-e-"), strings.HasPrefix(name, "imagen-"), strings.HasPrefix(name, "gemini-") && strings.Contains(name, "-image"):
				m.Capability = "image"
			}
		}
		for _, kind := range []string{"video", "image", "embedding"} {
			if containsCatalogString(outputs, kind) {
				m.Capability = kind
				break
			}
		}
	}
	return nil
}

func (h *handler) fetchUpstreamModelList(ctx context.Context, tenant string, u Upstream) ([]remoteModel, error) {
	if u.Protocol == "typesafe" {
		return []remoteModel{{ID: jevDefaultModel, Name: "Jev", OwnedBy: "jev", Capability: "evaluation"}}, nil
	}
	cfg, err := h.service.gateway.authorizedConfig(ctx, tenant, u)
	if err != nil {
		return nil, err
	}
	if cfg.BaseURL == "" {
		return nil, errors.New("baseUrl not configured")
	}
	if u.Protocol == "cursor" {
		return listCursorModels(ctx, cfg.APIKey)
	}
	endpoint := "/v1/models"
	if u.Protocol == "codex" {
		endpoint = "/backend-api/codex/models"
	}
	if u.Protocol == "gemini-cli" {
		endpoint = "/v1internal:fetchAvailableModels"
	}
	target, e := h.providerURL(cfg.BaseURL, endpoint)
	if e != nil {
		return nil, e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if e != nil {
		return nil, e
	}
	applyUpstreamHeaders(req, u.Protocol, cfg)
	if u.Protocol == "codex" {
		req.URL.RawQuery = "client_version=0.153.4"
	}
	if u.Protocol == "gemini-cli" {
		req.Method = http.MethodPost
		req.Body = io.NopCloser(strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
	}
	client := h.service.gateway.providerHTTPClient()
	if cfg.Timeout > 0 {
		clone := *client
		clone.Timeout = time.Duration(cfg.Timeout) * time.Millisecond
		client = &clone
	}
	resp, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	limit := int64(16 << 20)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		limit = maxProviderErrorResponse
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, limit))
	if e != nil {
		return nil, e
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if u.Protocol == "gemini-cli" && (resp.StatusCode == 400 || resp.StatusCode == 403 || resp.StatusCode == 404 || resp.StatusCode == 501) {
			return h.service.gateway.geminiQuotaModels(ctx, cfg)
		}
		if subscriptionKind(u.Protocol) != "" {
			return nil, fmt.Errorf("%s 模型列表请求失败（HTTP %d）", u.Protocol, resp.StatusCode)
		}
		return nil, fmt.Errorf("model list status %d: %.300s", resp.StatusCode, raw)
	}
	var items []modelItem
	if u.Protocol == "gemini-cli" {
		var catalog struct {
			Models map[string]modelItem `json:"models"`
		}
		if json.Unmarshal(raw, &catalog) == nil && catalog.Models != nil {
			items = make([]modelItem, 0, len(catalog.Models))
			for id, m := range catalog.Models {
				m.ID = id
				items = append(items, m)
			}
			slices.SortFunc(items, func(a, b modelItem) int { return strings.Compare(a.ID, b.ID) })
		}
	}
	if items == nil && json.Unmarshal(raw, &items) != nil {
		var result struct {
			Data   []modelItem `json:"data"`
			Models []modelItem `json:"models"`
		}
		if e := json.Unmarshal(raw, &result); e != nil {
			return nil, errors.New("invalid model catalog")
		}
		if len(result.Data) > 0 {
			items = result.Data
		} else {
			items = result.Models
		}
	}
	out := make([]remoteModel, 0, len(items))
	for _, m := range items {
		id := firstNonEmpty(m.ID, m.Slug, m.Name, m.Model, m.ModelID)
		if id == "" {
			continue
		}
		rm := remoteModel{ID: id, Capability: m.Capability, Meta: m.Meta}
		if m.Name != "" && m.Name != id {
			rm.Name = m.Name
		} else if m.DisplayName != "" && m.DisplayName != id {
			rm.Name = m.DisplayName
		}
		if m.OwnedBySnake != "" {
			rm.OwnedBy = m.OwnedBySnake
		} else {
			rm.OwnedBy = m.OwnedByCamel
		}
		out = append(out, rm)
	}
	if u.Protocol == "gemini-cli" && len(out) == 0 {
		return h.service.gateway.geminiQuotaModels(ctx, cfg)
	}
	return out, nil
}

func (h *handler) queryUpstreamModels(r *http.Request, upstream string) ([]UpstreamModel, error) {
	q := h.deps.Gorm.WithContext(r.Context()).Table("upstream_models").Select("id,upstream_id,native_model,canonical_model,display_name,capability,weight,is_default,options_json,meta_json,status,last_error,synced_at,created_at,updated_at").Where("tenant_id=?", principal(r).TenantID)
	if upstream != "" {
		q = q.Where("upstream_id=?", upstream)
	}
	var rows []struct {
		ID             string  `gorm:"column:id"`
		UpstreamID     string  `gorm:"column:upstream_id"`
		NativeModel    string  `gorm:"column:native_model"`
		CanonicalModel string  `gorm:"column:canonical_model"`
		DisplayName    *string `gorm:"column:display_name"`
		Capability     string  `gorm:"column:capability"`
		Weight         string  `gorm:"column:weight"`
		IsDefault      bool    `gorm:"column:is_default"`
		OptionsJSON    string  `gorm:"column:options_json"`
		MetaJSON       string  `gorm:"column:meta_json"`
		Status         string  `gorm:"column:status"`
		LastError      *string `gorm:"column:last_error"`
		SyncedAt       *string `gorm:"column:synced_at"`
		CreatedAt      string  `gorm:"column:created_at"`
		UpdatedAt      string  `gorm:"column:updated_at"`
	}
	if e := q.Order("canonical_model,native_model").Find(&rows).Error; e != nil {
		return nil, e
	}
	out := make([]UpstreamModel, 0, len(rows))
	for _, row := range rows {
		weight, _ := strconv.ParseFloat(row.Weight, 64)
		out = append(out, UpstreamModel{ID: row.ID, UpstreamID: row.UpstreamID, NativeModel: row.NativeModel, CanonicalModel: row.CanonicalModel, DisplayName: row.DisplayName, Capability: row.Capability, Weight: weight, IsDefault: row.IsDefault, Options: json.RawMessage(row.OptionsJSON), Meta: json.RawMessage(row.MetaJSON), Status: row.Status, LastError: row.LastError, SyncedAt: row.SyncedAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt})
	}
	return out, nil
}
func groupUpstreamModels(rows []UpstreamModel) []LogicalModel {
	groups := make([]LogicalModel, 0)
	index := map[string]int{}
	for _, row := range rows {
		key := row.CanonicalModel + "\x00" + row.Capability
		i, ok := index[key]
		if !ok {
			groups = append(groups, LogicalModel{CanonicalModel: row.CanonicalModel, Capability: row.Capability, Deployments: []UpstreamModel{}})
			i = len(groups) - 1
			index[key] = i
		}
		if groups[i].DisplayName == "" && row.DisplayName != nil && strings.TrimSpace(*row.DisplayName) != "" {
			groups[i].DisplayName = *row.DisplayName
		}
		if row.IsDefault {
			groups[i].IsDefault = true
		}
		groups[i].Deployments = append(groups[i].Deployments, row)
	}
	for i := range groups {
		if groups[i].DisplayName == "" {
			groups[i].DisplayName = groups[i].CanonicalModel
		}
	}
	return groups
}
func (h *handler) listUpstreamModels(w http.ResponseWriter, r *http.Request) {
	x, e := h.queryUpstreamModels(r, r.URL.Query().Get("upstreamId"))
	if e != nil {
		statusErr(w, e)
		return
	}
	models := any(x)
	if r.URL.Query().Get("grouped") == "1" {
		models = groupUpstreamModels(x)
	}
	httpx.JSON(w, 200, map[string]any{"models": models, "capabilities": []map[string]any{{"id": "chat", "name": "Chat"}, {"id": "embedding", "name": "Embedding"}, {"id": "rerank", "name": "Rerank"}, {"id": "image", "name": "Image"}, {"id": "video", "name": "Video"}, {"id": "evaluation", "name": "Evaluation"}}})
}
func (h *handler) modelsForUpstream(w http.ResponseWriter, r *http.Request) {
	u, e := h.store.GetUpstream(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	list, e := h.fetchUpstreamModelList(r.Context(), principal(r).TenantID, u)
	if e != nil {
		httpx.Error(w, 502, e.Error())
		return
	}
	httpx.JSON(w, 200, map[string]any{"models": list})
}
func (h *handler) createUpstreamModel(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	var x UpstreamModel
	if httpx.DecodeJSON(r, &x) != nil || x.UpstreamID == "" || x.NativeModel == "" {
		httpx.Error(w, 400, "upstreamId and nativeModel required")
		return
	}
	u, e := h.store.GetUpstream(r.Context(), principal(r).TenantID, x.UpstreamID)
	if e != nil {
		statusErr(w, e)
		return
	}
	if x.Capability == "" && u.Protocol == "typesafe" {
		x.Capability = "evaluation"
	}
	if e := validateProviderCapability(u.Protocol, firstNonEmpty(x.Capability, "chat")); e != nil {
		httpx.Error(w, 400, e.Error())
		return
	}
	if x.CanonicalModel == "" {
		x.CanonicalModel = x.NativeModel
	}
	if x.Capability == "" {
		x.Capability = "chat"
	}
	if x.Weight == 0 {
		x.Weight = 100
	}
	if x.Status == "" {
		x.Status = "ready"
	}
	now := runtimeTimeString(h.store.now())
	x.ID = h.store.id()
	x.IsDefault = false
	e = h.deps.Gorm.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("upstream_models").Create(map[string]any{"id": x.ID, "tenant_id": principal(r).TenantID, "upstream_id": x.UpstreamID, "native_model": x.NativeModel, "canonical_model": x.CanonicalModel, "display_name": x.DisplayName, "capability": x.Capability, "weight": strconv.FormatFloat(x.Weight, 'f', -1, 64), "is_default": x.IsDefault, "options_json": validJSON(x.Options, "{}"), "meta_json": validJSON(x.Meta, "{}"), "status": x.Status, "last_error": nil, "synced_at": now, "created_at": now, "updated_at": now}).Error; err != nil {
			return err
		}
		if x.Status != "ready" || x.Capability == "evaluation" {
			return nil
		}
		name := x.NativeModel
		if x.DisplayName != nil {
			name = *x.DisplayName
		}
		return h.ensureAutoRoute(tx, principal(r).TenantID, x.UpstreamID, x.NativeModel, name, x.Capability)
	})
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, http.StatusCreated, x)
}
func (h *handler) patchUpstreamModel(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	m, e := decodeMap(r)
	if e != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	var current struct {
		UpstreamID string `gorm:"column:upstream_id"`
		Capability string `gorm:"column:capability"`
		Native     string `gorm:"column:native_model"`
		Status     string `gorm:"column:status"`
	}
	if err := h.deps.Gorm.WithContext(r.Context()).Table("upstream_models").Select("upstream_id,capability,native_model,status").Where("tenant_id=? AND id=?", principal(r).TenantID, chi.URLParam(r, "id")).Take(&current).Error; err != nil {
		statusErr(w, err)
		return
	}
	previousCapability := current.Capability
	if value, exists := m["capability"]; exists {
		current.Capability, _ = value.(string)
	}
	upstream, err := h.store.GetUpstream(r.Context(), principal(r).TenantID, current.UpstreamID)
	if err != nil {
		statusErr(w, err)
		return
	}
	if err := validateProviderCapability(upstream.Protocol, current.Capability); err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	sets := []string{}
	args := []any{}
	for k, col := range map[string]string{"nativeModel": "native_model", "canonicalModel": "canonical_model", "displayName": "display_name", "capability": "capability", "weight": "weight", "status": "status"} {
		if v, ok := m[k]; ok {
			sets = append(sets, col+"=?")
			args = append(args, v)
		}
	}
	for k, col := range map[string]string{"options": "options_json", "meta": "meta_json"} {
		if v, ok := m[k]; ok {
			b, _ := json.Marshal(v)
			sets = append(sets, col+"=?")
			args = append(args, string(b))
		}
	}
	if len(sets) == 0 {
		httpx.Error(w, 400, "no supported fields")
		return
	}
	sets = append(sets, "updated_at=?")
	args = append(args, runtimeTimeString(h.store.now()), principal(r).TenantID, chi.URLParam(r, "id"))
	tenant := principal(r).TenantID
	err = h.deps.Gorm.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		res := tx.Exec(`UPDATE upstream_models SET `+strings.Join(sets, ",")+` WHERE tenant_id=? AND id=?`, args...)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		if current.Capability == "evaluation" {
			return nil
		}
		native := firstNonEmpty(gwStr(m["nativeModel"]), current.Native)
		status := firstNonEmpty(gwStr(m["status"]), current.Status)
		name := firstNonEmpty(gwStr(m["displayName"]), native)
		if previousCapability != current.Capability || native != current.Native || status != current.Status {
			// Only follow edits for routes created by discovery or migration.
			oldSlug := slugify(current.Native + "-" + previousCapability)
			slugs := []string{oldSlug, slugify(oldSlug + "-" + current.UpstreamID), "legacy-" + chi.URLParam(r, "id")}
			if err := tx.Table("model_routes").Where("tenant_id=? AND upstream_id=? AND capability=? AND model=? AND alias=? AND slug IN ?", tenant, current.UpstreamID, previousCapability, current.Native, current.Native, slugs).Updates(map[string]any{"model": native, "alias": native, "name": name, "capability": current.Capability, "status": status, "slug": slugify(native + "-" + current.Capability + "-" + current.UpstreamID), "updated_at": runtimeTimeString(h.store.now())}).Error; err != nil {
				return err
			}
		}
		if status != "ready" {
			return nil
		}
		return h.ensureAutoRoute(tx, tenant, current.UpstreamID, native, name, current.Capability)
	})
	if err != nil {
		statusErr(w, err)
		return
	}
	models, e := h.queryUpstreamModels(r, "")
	if e != nil {
		statusErr(w, e)
		return
	}
	for _, model := range models {
		if model.ID == chi.URLParam(r, "id") {
			httpx.JSON(w, http.StatusOK, model)
			return
		}
	}
	statusErr(w, ErrNotFound)
}
func (h *handler) deleteUpstreamModel(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	tenant := principal(r).TenantID
	id := chi.URLParam(r, "id")
	e := h.deps.Gorm.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		upstreamID, native, canonical, e := lookupUpstreamModelTx(tx, tenant, id)
		if e != nil {
			return e
		}
		if e := deleteRoutesForModelTx(tx, tenant, upstreamID, native, canonical); e != nil {
			return e
		}
		res := tx.Where("tenant_id=? AND id=?", tenant, id).Delete(&models.UpstreamModel{})
		return res.Error
	})
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func decodeIDs(r *http.Request) ([]string, error) {
	var b struct {
		IDs []string `json:"ids"`
	}
	e := httpx.DecodeJSON(r, &b)
	return b.IDs, e
}
func (h *handler) batchDeleteUpstreamModels(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	var body struct {
		IDs        []string `json:"ids"`
		UpstreamID string   `json:"upstreamId"`
	}
	if err := httpx.DecodeJSON(r, &body); err != nil || len(body.IDs) == 0 {
		httpx.Error(w, 400, "ids required")
		return
	}
	tenant := principal(r).TenantID
	slices.Sort(body.IDs)
	ids := slices.Compact(body.IDs)
	var n int64
	e := h.deps.Gorm.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		for batch := range slices.Chunk(ids, 200) {
			var rows []struct {
				ID         string `gorm:"column:id"`
				UpstreamID string `gorm:"column:upstream_id"`
				Native     string `gorm:"column:native_model"`
				Canonical  string `gorm:"column:canonical_model"`
			}
			q := tx.Table("upstream_models").Select("id,upstream_id,native_model,canonical_model").Where("tenant_id=? AND id IN ?", tenant, batch)
			if body.UpstreamID != "" {
				q = q.Where("upstream_id=?", body.UpstreamID)
			}
			if err := q.Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Find(&rows).Error; err != nil {
				return err
			}
			groups := make(map[string][]string)
			matched := make([]string, 0, len(rows))
			for _, row := range rows {
				matched = append(matched, row.ID)
				groups[row.UpstreamID] = append(groups[row.UpstreamID], row.Native)
				if row.Canonical != "" && row.Canonical != row.Native {
					groups[row.UpstreamID] = append(groups[row.UpstreamID], row.Canonical)
				}
			}
			for upstream, aliases := range groups {
				if err := tx.Table("model_routes").Where("tenant_id=? AND upstream_id=? AND (alias IN ? OR model IN ?)", tenant, upstream, aliases, aliases).Delete(nil).Error; err != nil {
					return err
				}
			}
			if len(matched) > 0 {
				res := tx.Where("tenant_id=? AND id IN ?", tenant, matched).Delete(&models.UpstreamModel{})
				if res.Error != nil {
					return res.Error
				}
				n += res.RowsAffected
			}
		}
		return nil
	})
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"deleted": n})
}
func (h *handler) batchDeleteUpstreams(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	ids, e := decodeIDs(r)
	if e != nil || len(ids) == 0 {
		httpx.Error(w, 400, "ids required")
		return
	}
	tenant := principal(r).TenantID
	n := int64(0)
	e = h.deps.Gorm.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		for _, id := range ids {
			if e := tx.Table("model_routes").Where("tenant_id=? AND upstream_id=?", tenant, id).Delete(nil).Error; e != nil {
				return e
			}
			res := tx.Where("tenant_id=? AND id=?", tenant, id).Delete(&models.ModelUpstream{})
			if res.Error != nil {
				return res.Error
			}
			n += res.RowsAffected
		}
		return nil
	})
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"deleted": n})
}
func (h *handler) syncUpstreamModels(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	var body struct {
		ModelIDs []string `json:"modelIds"`
	}
	_ = httpx.DecodeJSON(r, &body)
	tenant := principal(r).TenantID
	id := chi.URLParam(r, "id")
	u, e := h.store.GetUpstream(r.Context(), tenant, id)
	if e != nil {
		statusErr(w, e)
		return
	}
	if u.Protocol == "typesafe" {
		if e := h.store.ensureJevPreset(r.Context(), tenant, u); e != nil {
			statusErr(w, e)
			return
		}
	}
	list, e := h.fetchUpstreamModelList(r.Context(), tenant, u)
	if e != nil {
		httpx.Error(w, 502, e.Error())
		return
	}
	found := map[string]bool{}
	for _, m := range list {
		found[m.ID] = true
	}
	targets := list
	unmatched := []map[string]any{}
	if body.ModelIDs != nil {
		want := map[string]bool{}
		for _, mid := range body.ModelIDs {
			want[mid] = true
		}
		targets = make([]remoteModel, 0, len(body.ModelIDs))
		for _, m := range list {
			if want[m.ID] {
				targets = append(targets, m)
			}
		}
		for _, mid := range body.ModelIDs {
			if !found[mid] {
				unmatched = append(unmatched, map[string]any{"nativeModel": mid})
			}
		}
	}
	existing := []string{}
	if e := h.deps.Gorm.WithContext(r.Context()).Table("upstream_models").Where("tenant_id = ? AND upstream_id = ?", tenant, id).Pluck("native_model", &existing).Error; e != nil {
		statusErr(w, e)
		return
	}
	known := map[string]bool{}
	for _, m := range existing {
		known[m] = true
	}
	now := runtimeTimeString(h.store.now())
	created, updated := 0, 0
	for _, m := range targets {
		if e := h.syncRemoteModel(r.Context(), tenant, id, now, m); e != nil {
			statusErr(w, e)
			return
		}
		if known[m.ID] {
			updated++
		} else {
			created++
			known[m.ID] = true
		}
	}
	httpx.JSON(w, 200, map[string]any{"synced": len(targets), "created": created, "updated": updated, "unmatchedModels": unmatched})
}

// ensureJevPreset is local-only and must never probe /v1/models. It creates no
// default route and never merges providers by their URL, name, or credentials.
func (s *Store) ensureJevPreset(ctx context.Context, tenant string, u Upstream) error {
	if u.Protocol != "typesafe" {
		return nil
	}
	return s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := runtimeTimeString(s.now())
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "upstream_id"}, {Name: "native_model"}, {Name: "capability"}},
			DoUpdates: clause.Assignments(map[string]any{"synced_at": now, "updated_at": now}),
		}).Table("upstream_models").Create(map[string]any{"id": s.id(), "tenant_id": tenant, "upstream_id": u.ID, "native_model": jevDefaultModel, "canonical_model": jevDefaultModel, "display_name": "Jev", "capability": "evaluation", "weight": "100", "is_default": false, "options_json": "{}", "meta_json": "{}", "status": "ready", "last_error": nil, "synced_at": now, "created_at": now, "updated_at": now}).Error; err != nil {
			return err
		}
		var existing struct {
			ID    string  `gorm:"column:id"`
			Alias *string `gorm:"column:alias"`
		}
		err := tx.Table("model_routes").Select("id,alias").Where("tenant_id=? AND upstream_id=? AND model=? AND capability=?", tenant, u.ID, jevDefaultModel, "evaluation").Order("id").Take(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil && existing.Alias != nil && strings.TrimSpace(*existing.Alias) != "" {
			return nil
		}
		alias := "jev-" + u.ID
		if existing.ID != "" {
			return tx.Table("model_routes").Where("tenant_id=? AND id=?", tenant, existing.ID).Updates(map[string]any{"alias": alias, "updated_at": now}).Error
		}
		return tx.Table("model_routes").Create(map[string]any{"id": s.id(), "tenant_id": tenant, "name": "Jev", "slug": alias, "capability": "evaluation", "alias": alias, "upstream_id": u.ID, "model": jevDefaultModel, "options_json": "{}", "priority": "100", "weight": "100", "is_default": false, "status": "ready", "last_error": nil, "created_at": now, "updated_at": now}).Error
	})
}

func (h *handler) discoverUpstreamModels(ctx context.Context, tenant, id string) (int, error) {
	u, e := h.store.GetUpstream(ctx, tenant, id)
	if e != nil {
		return 0, e
	}
	if u.Protocol == "typesafe" {
		if err := h.store.ensureJevPreset(ctx, tenant, u); err != nil {
			return 0, err
		}
		return 1, nil
	}
	list, e := h.fetchUpstreamModelList(ctx, tenant, u)
	if e != nil {
		return 0, e
	}
	now := runtimeTimeString(h.store.now())
	count := 0
	for _, m := range list {
		if e := h.syncRemoteModel(ctx, tenant, id, now, m); e != nil {
			return count, e
		}
		count++
	}
	return count, nil
}
func (h *handler) matchModelCatalog(w http.ResponseWriter, r *http.Request) {
	term := strings.ToLower(r.URL.Query().Get("q"))
	models, e := h.queryUpstreamModels(r, "")
	if e != nil {
		statusErr(w, e)
		return
	}
	out := make([]UpstreamModel, 0)
	for _, x := range models {
		if term == "" || strings.Contains(strings.ToLower(x.NativeModel+" "+x.CanonicalModel), term) {
			out = append(out, x)
		}
	}
	httpx.JSON(w, 200, map[string]any{"models": out})
}
func (h *handler) refreshModelCatalog(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	result, err := h.refreshCatalogMetadata(r.Context(), principal(r).TenantID)
	if err != nil {
		if len(result.Failed) == len(modelCatalogSources) {
			details := []string{err.Error()}
			for _, source := range modelCatalogSources {
				details = append(details, source.name+": "+result.Failed[source.name])
			}
			httpx.Error(w, http.StatusBadGateway, strings.Join(details, "; "))
		} else {
			statusErr(w, err)
		}
		return
	}
	httpx.JSON(w, 200, result)
}
func (h *handler) importModelCatalog(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	var b struct {
		Models []UpstreamModel `json:"models"`
	}
	if httpx.DecodeJSON(r, &b) != nil || len(b.Models) == 0 {
		httpx.Error(w, 400, "models required")
		return
	}
	count := 0
	for _, m := range b.Models {
		if m.UpstreamID == "" || m.NativeModel == "" {
			continue
		}
		if m.CanonicalModel == "" {
			m.CanonicalModel = m.NativeModel
		}
		upstream, err := h.store.GetUpstream(r.Context(), principal(r).TenantID, m.UpstreamID)
		if err != nil {
			httpx.Error(w, 400, "invalid upstream reference")
			return
		}
		if m.Capability == "" {
			m.Capability = "chat"
			if upstream.Protocol == "typesafe" {
				m.Capability = "evaluation"
			}
		}
		if err := validateProviderCapability(upstream.Protocol, m.Capability); err != nil {
			httpx.Error(w, 400, err.Error())
			return
		}
		if m.Weight == 0 {
			m.Weight = 100
		}
		m.IsDefault = false
		now := runtimeTimeString(h.store.now())
		res := h.deps.Gorm.WithContext(r.Context()).
			Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "tenant_id"}, {Name: "upstream_id"}, {Name: "native_model"}, {Name: "capability"}},
				DoUpdates: clause.Assignments(map[string]any{
					"canonical_model": m.CanonicalModel, "display_name": m.DisplayName,
					"meta_json": validJSON(m.Meta, "{}"), "updated_at": now,
				}),
			}).
			Table("upstream_models").
			Create(map[string]any{"id": h.store.id(), "tenant_id": principal(r).TenantID, "upstream_id": m.UpstreamID, "native_model": m.NativeModel, "canonical_model": m.CanonicalModel, "display_name": m.DisplayName, "capability": m.Capability, "weight": strconv.FormatFloat(m.Weight, 'f', -1, 64), "is_default": m.IsDefault, "options_json": validJSON(m.Options, "{}"), "meta_json": validJSON(m.Meta, "{}"), "status": "ready", "last_error": nil, "synced_at": now, "created_at": now, "updated_at": now})
		if res.Error == nil && m.Capability != "evaluation" {
			if err := h.ensureAutoRoute(h.deps.Gorm.WithContext(r.Context()), principal(r).TenantID, m.UpstreamID, m.NativeModel, m.CanonicalModel, m.Capability); err != nil {
				statusErr(w, err)
				return
			}
		}
		if res.Error == nil {
			count++
		}
	}
	httpx.JSON(w, 201, map[string]any{"imported": count})
}

func (h *handler) syncRemoteModel(ctx context.Context, tenant, id, now string, m remoteModel) error {
	db := h.deps.Gorm.WithContext(ctx)
	meta := map[string]any{}
	if len(m.Meta) > 0 {
		meta = mergeCatalogMeta(meta, nil, m.Meta, false)
		meta["discovered"] = m.Meta
	}
	res := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "upstream_id"}, {Name: "native_model"}, {Name: "capability"}},
		DoUpdates: clause.Assignments(map[string]any{"display_name": nullString(m.Name), "synced_at": now, "updated_at": now, "status": "ready", "last_error": nil}),
	}).Table("upstream_models").Create(map[string]any{"id": h.store.id(), "tenant_id": tenant, "upstream_id": id, "native_model": m.ID, "canonical_model": m.ID, "display_name": nullString(m.Name), "capability": m.Capability, "weight": "100", "is_default": false, "options_json": "{}", "meta_json": string(raw(meta)), "status": "ready", "last_error": nil, "synced_at": now, "created_at": now, "updated_at": now})
	if res.Error != nil {
		return res.Error
	}
	if len(m.Meta) > 0 {
		var previous string
		q := db.Table("upstream_models").Where("tenant_id=? AND upstream_id=? AND native_model=? AND capability=?", tenant, id, m.ID, m.Capability)
		if err := q.Session(&gorm.Session{}).Select("meta_json").Row().Scan(&previous); err != nil {
			return err
		}
		current := catalogMetaJSON(previous)
		next := mergeCatalogMeta(current, gwMap(current["discovered"]), m.Meta, false)
		next["discovered"] = m.Meta
		if encoded := string(raw(next)); encoded != previous {
			if err := q.Where("meta_json=?", previous).Update("meta_json", encoded).Error; err != nil {
				return err
			}
		}
	}
	if m.Capability == "evaluation" {
		return nil
	}
	return h.ensureAutoRoute(db, tenant, id, m.ID, m.Name, m.Capability)
}

func (h *handler) ensureAutoRoute(db *gorm.DB, tenant, upstreamID, modelID, displayName, capability string) error {
	var existing int64
	if e := db.Table("model_routes").Where("tenant_id=? AND upstream_id=? AND capability=? AND model=?", tenant, upstreamID, capability, modelID).Count(&existing).Error; e != nil {
		return e
	}
	if existing > 0 {
		return nil
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = modelID
	}
	slug := slugify(modelID + "-" + capability + "-" + upstreamID)
	if slug == "" {
		slug = "model"
	}
	now := runtimeTimeString(h.store.now())
	return db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "slug"}}, DoNothing: true}).Table("model_routes").Create(map[string]any{"id": h.store.id(), "tenant_id": tenant, "name": name, "slug": slug, "capability": capability, "alias": modelID, "upstream_id": upstreamID, "model": modelID, "options_json": "{}", "priority": "100", "weight": "100", "is_default": false, "status": "ready", "last_error": nil, "created_at": now, "updated_at": now}).Error
}

func lookupUpstreamModelTx(tx *gorm.DB, tenant, id string) (string, string, string, error) {
	var row struct {
		UpstreamID     string `gorm:"column:upstream_id"`
		NativeModel    string `gorm:"column:native_model"`
		CanonicalModel string `gorm:"column:canonical_model"`
	}
	e := tx.Table("upstream_models").Select("upstream_id,native_model,canonical_model").Where("tenant_id=? AND id=?", tenant, id).Take(&row).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return "", "", "", ErrNotFound
	}
	if e != nil {
		return "", "", "", e
	}
	return row.UpstreamID, row.NativeModel, row.CanonicalModel, nil
}

func deleteRoutesForModelTx(tx *gorm.DB, tenant, upstreamID, nativeModel, canonicalModel string) error {
	aliases := []string{nativeModel}
	if canonicalModel != "" && canonicalModel != nativeModel {
		aliases = append(aliases, canonicalModel)
	}
	return tx.Table("model_routes").Where("tenant_id=? AND upstream_id=? AND (alias IN ? OR model IN ?)", tenant, upstreamID, aliases, aliases).Delete(nil).Error
}

var _ = sql.ErrNoRows
var _ = errors.Is
var _ = url.URL{}

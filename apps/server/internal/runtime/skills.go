// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

type skillFile struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Encoding string `json:"encoding,omitempty"`
	Size     int    `json:"size"`
}

func (h *handler) registerSkills(r chi.Router) {
	h.registerSpaceSkills(r)
	r.Get("/skills/stores", h.skillStores)
	r.Get("/skills/repos", h.listSkillRepos)
	r.Post("/skills/repos/{owner}/{repo}/sync", gated(perm.PluginsManage, h.syncSkillRepo))
	r.Post("/skills/repos/*", gated(perm.PluginsManage, h.syncSkillRepoBySlug))
	r.Get("/skills/cache", h.skillCacheStatus)
	r.Get("/skills/auto-update", h.skillAutoUpdateStatus)
	r.Post("/skills/check-updates", gated(perm.PluginsManage, h.checkSkillUpdates))
	r.Get("/skills/tokens", h.listSkillTokens)
	r.Put("/skills/tokens/{provider}", h.putSkillToken)
	r.Delete("/skills/tokens/{provider}", h.deleteSkillToken)
	r.Post("/skills/resolve", h.resolveSkill)
	r.Get("/skills", h.listSkills)
	r.Post("/skills/install", gated(perm.PluginsManage, h.installSkill))
	r.Get("/skills/search", h.searchSkillStore)
	r.Get("/skills/{id}", h.getSkill)
	r.Patch("/skills/{id}", gated(perm.PluginsManage, h.patchSkill))
	r.Post("/skills/{id}/update", gated(perm.PluginsManage, h.updateSkill))
	r.Delete("/skills/{id}", gated(perm.PluginsManage, h.deleteSkill))
	r.Patch("/skills/{id}/auto-update", gated(perm.PluginsManage, h.patchSkillAutoUpdate))
	r.Get("/memory-providers/meta", h.memoryProviderMeta)
	r.Get("/memory-providers", h.listMemoryProviders)
	r.Post("/memory-providers", h.createMemoryProvider)
	r.Get("/memory-providers/{id}", h.getMemoryProvider)
	r.Patch("/memory-providers/{id}", h.patchMemoryProvider)
	r.Delete("/memory-providers/{id}", h.deleteMemoryProvider)
	r.Post("/memory-providers/{id}/health", h.healthMemoryProvider)
}
func runtimeTimeString(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func skillFromModel(m models.Skill) Skill {
	x := Skill{Name: m.Name, Title: m.Title, Description: m.Description, Version: m.Version, Builtin: m.Builtin, Homepage: m.Homepage, License: m.License, FileCount: int(m.FileCount), SizeBytes: int64(m.SizeBytes), RepoKey: m.RepoKey, AutoUpdate: m.AutoUpdate}
	if m.ID != nil {
		x.ID = *m.ID
	}
	x.Source = json.RawMessage(m.SourceJSON)
	x.Files = json.RawMessage(m.FilesJSON)
	var c, u flexibleTime
	_ = c.Scan(m.CreatedAt)
	_ = u.Scan(m.UpdatedAt)
	x.CreatedAt, x.UpdatedAt = c.Time, u.Time
	return x
}

func (h *handler) skillByID(r *http.Request, id string) (Skill, error) {
	var m models.Skill
	e := h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND id = ?", principal(r).TenantID, id).Take(&m).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		e = ErrNotFound
	}
	if e != nil {
		return Skill{}, e
	}
	out := []Skill{skillFromModel(m)}
	h.enrichSkillRepoState(r.Context(), out)
	return out[0], nil
}

func (h *handler) skillByIDOrName(r *http.Request, idOrName string) (Skill, error) {
	x, err := h.skillByID(r, idOrName)
	if err == nil || !errors.Is(err, ErrNotFound) {
		return x, err
	}
	tenant := principal(r).TenantID
	var m models.Skill
	e := h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND name = ?", tenant, idOrName).Take(&m).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		h.syncBuiltinSkills(r.Context(), tenant)
		e = h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND name = ?", tenant, idOrName).Take(&m).Error
	}
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return Skill{}, ErrNotFound
	}
	if e != nil {
		return Skill{}, e
	}
	out := []Skill{skillFromModel(m)}
	h.enrichSkillRepoState(r.Context(), out)
	return out[0], nil
}

func (h *handler) listSkills(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorizeSkillSpace(w, r); !ok {
		return
	}
	p := principal(r)
	h.syncBuiltinSkills(r.Context(), p.TenantID)
	tenantRows, e := h.loadTenantSkills(r.Context(), p.TenantID)
	if e != nil {
		statusErr(w, e)
		return
	}
	q := h.deps.Gorm.WithContext(r.Context()).Model(&models.Skill{}).Where("tenant_id = ?", p.TenantID)
	if term := strings.TrimSpace(r.URL.Query().Get("q")); term != "" {
		x := "%" + strings.ToLower(term) + "%"
		q = q.Where(`(LOWER(name) LIKE ? OR LOWER(title) LIKE ? OR LOWER(description) LIKE ?)`, x, x, x)
	}
	var ms []models.Skill
	if e := q.Order("builtin DESC, name").Find(&ms).Error; e != nil {
		statusErr(w, e)
		return
	}
	out := make([]Skill, 0, len(ms))
	for _, m := range ms {
		x := skillFromModel(m)
		x.Files = nil
		out = append(out, x)
	}
	h.enrichSkillRepoState(r.Context(), out)
	onlyInstalled := r.URL.Query().Get("installed") == "1"
	dtos := make([]map[string]any, 0, len(out))
	for _, x := range out {
		dto := tenantCatalogSkillDTO(x, tenantRows)
		if onlyInstalled && dto["globalInstalled"] != true {
			continue
		}
		dtos = append(dtos, dto)
	}
	httpx.JSON(w, 200, map[string]any{"skills": dtos, "items": dtos})
}

func (h *handler) getSkill(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorizeSkillSpace(w, r); !ok {
		return
	}
	x, e := h.skillByIDOrName(r, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	files := []skillFile{}
	_ = json.Unmarshal(x.Files, &files)
	tenantRows, _ := h.loadTenantSkills(r.Context(), principal(r).TenantID)
	httpx.JSON(w, 200, map[string]any{"skill": tenantCatalogSkillDTO(x, tenantRows), "files": files})
}

func (h *handler) patchSkill(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorizeSkillSpace(w, r); !ok {
		return
	}
	var b struct {
		Enabled    *bool `json:"enabled"`
		AutoUpdate *bool `json:"autoUpdate"`
	}
	if httpx.DecodeJSON(r, &b) != nil || (b.Enabled == nil && b.AutoUpdate == nil) {
		httpx.Error(w, 400, "enabled or autoUpdate is required")
		return
	}
	ctx := r.Context()
	tenant := principal(r).TenantID
	skill, err := h.skillByIDOrName(r, chi.URLParam(r, "id"))
	if err != nil {
		statusErr(w, err)
		return
	}
	now := runtimeTimeString(h.store.now())
	if b.AutoUpdate != nil {
		if err := h.deps.Gorm.WithContext(ctx).Model(&models.Skill{}).Where("tenant_id = ? AND id = ?", tenant, skill.ID).Updates(map[string]any{"auto_update": *b.AutoUpdate, "updated_at": now}).Error; err != nil {
			statusErr(w, err)
			return
		}
		_ = h.deps.Gorm.WithContext(ctx).Model(&tenantSkill{}).Where("tenant_id = ? AND skill_id = ?", tenant, skill.ID).Updates(map[string]any{"auto_update": *b.AutoUpdate, "updated_at": now}).Error
		skill.AutoUpdate = *b.AutoUpdate
	}
	if b.Enabled != nil {
		var existing tenantSkill
		err := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND (skill_id = ? OR name = ?)", tenant, skill.ID, skill.Name).Take(&existing).Error
		if err == nil {
			updates := map[string]any{"enabled": *b.Enabled, "updated_at": now}
			if b.AutoUpdate != nil {
				updates["auto_update"] = *b.AutoUpdate
			}
			if err := h.deps.Gorm.WithContext(ctx).Model(&tenantSkill{}).Where("id = ?", existing.ID).Updates(updates).Error; err != nil {
				statusErr(w, err)
				return
			}
			if *b.Enabled {
				var files []skillFile
				if json.Unmarshal([]byte(existing.FilesJSON), &files) == nil {
					if norm, _, nErr := normalizeSkillFiles(files); nErr == nil {
						_, _ = h.stageTenantSkillToAllSpaces(ctx, tenant, existing.Name, norm, false)
					}
				}
			}
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			if *b.Enabled {
				_, files, _, uErr := h.upsertTenantSkillSnapshot(ctx, tenant, skill, true, b.AutoUpdate)
				if uErr != nil {
					statusErr(w, uErr)
					return
				}
				_, _ = h.stageTenantSkillToAllSpaces(ctx, tenant, skill.Name, files, false)
			}
		} else {
			statusErr(w, err)
			return
		}
	}
	updated, err := h.skillByID(r, skill.ID)
	if err != nil {
		statusErr(w, err)
		return
	}
	updated.Files = nil
	tenantRows, _ := h.loadTenantSkills(ctx, tenant)
	httpx.JSON(w, 200, map[string]any{"skill": tenantCatalogSkillDTO(updated, tenantRows)})
}

func (h *handler) deleteSkill(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorizeSkillSpace(w, r); !ok {
		return
	}
	ctx := r.Context()
	tenant := principal(r).TenantID
	paramID := chi.URLParam(r, "id")
	targetID := paramID
	targetName := ""
	isBuiltin := false
	if skill, err := h.skillByIDOrName(r, paramID); err == nil {
		targetID = skill.ID
		targetName = skill.Name
		isBuiltin = skill.Builtin
	} else if !errors.Is(err, ErrNotFound) {
		statusErr(w, err)
		return
	}

	var tRow tenantSkill
	wasGlobal := false
	if err := h.deps.Gorm.WithContext(ctx).
		Where("tenant_id = ? AND (id = ? OR skill_id = ? OR name = ?)", tenant, paramID, targetID, func() string {
			if targetName != "" {
				return targetName
			}
			return paramID
		}()).
		Take(&tRow).Error; err == nil {
		wasGlobal = true
		targetID = tRow.SkillID
		targetName = tRow.Name
		if err := h.deps.Gorm.WithContext(ctx).Where("id = ?", tRow.ID).Delete(&tenantSkill{}).Error; err != nil {
			statusErr(w, err)
			return
		}
		_, _ = h.stageTenantSkillToAllSpaces(ctx, tenant, tRow.Name, nil, true)
		h.deleteScopedPluginOverrides(ctx, tenant, "skill", targetID, "space")
		var spaceRefs, agentRefs int64
		_ = h.deps.Gorm.WithContext(ctx).Model(&spaceSkill{}).Where("tenant_id = ? AND skill_id = ?", tenant, targetID).Count(&spaceRefs).Error
		_ = h.deps.Gorm.WithContext(ctx).Model(&agentSkill{}).Where("tenant_id = ? AND skill_id = ?", tenant, targetID).Count(&agentRefs).Error
		if spaceRefs == 0 && agentRefs == 0 {
			h.deleteScopedPluginOverrides(ctx, tenant, "skill", targetID)
			if !isBuiltin {
				_ = h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND id = ? AND builtin = false", tenant, targetID).Delete(&models.Skill{}).Error
			}
		}
		httpx.JSON(w, 200, map[string]any{"ok": true})
		return
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		statusErr(w, err)
		return
	}

	var rows []spaceSkill
	if err := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND skill_id = ?", tenant, targetID).Find(&rows).Error; err != nil {
		skillHTTPError(w, err)
		return
	}
	for _, row := range rows {
		if err := h.replaceSpaceSnapshot(ctx, row, nil, nil, true); err != nil {
			skillHTTPError(w, err)
			return
		}
	}
	var aRows []agentSkill
	if err := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND skill_id = ?", tenant, targetID).Find(&aRows).Error; err != nil {
		skillHTTPError(w, err)
		return
	}
	for _, row := range aRows {
		if err := h.replaceAgentSnapshot(ctx, row, nil, nil, true); err != nil {
			skillHTTPError(w, err)
			return
		}
	}
	h.deleteScopedPluginOverrides(ctx, tenant, "skill", targetID)
	if isBuiltin {
		httpx.Error(w, 404, "Not found or builtin skill")
		return
	}
	res := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND id = ? AND builtin = false", tenant, targetID).Delete(&models.Skill{})
	if res.Error != nil {
		statusErr(w, res.Error)
		return
	}
	if res.RowsAffected == 0 && !wasGlobal {
		httpx.Error(w, 404, "Not found or builtin skill")
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) patchSkillAutoUpdate(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorizeSkillSpace(w, r); !ok {
		return
	}
	var b struct {
		Enabled *bool `json:"enabled"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.Enabled == nil {
		httpx.Error(w, 400, "enabled required")
		return
	}
	res := h.deps.Gorm.WithContext(r.Context()).Model(&models.Skill{}).Where("tenant_id = ? AND id = ?", principal(r).TenantID, chi.URLParam(r, "id")).Updates(map[string]any{"auto_update": *b.Enabled, "updated_at": runtimeTimeString(h.store.now())})
	if res.Error != nil {
		statusErr(w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		statusErr(w, ErrNotFound)
		return
	}
	x, _ := h.skillByID(r, chi.URLParam(r, "id"))
	httpx.JSON(w, 200, map[string]any{"skill": x})
}

func (h *handler) memoryProviderMeta(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, 200, map[string]any{"kinds": memoryProviderKinds()})
}

func memoryProviderKinds() []map[string]any {
	return []map[string]any{
		{"kind": "builtin", "name": "Built-in", "description": "Local layered memory with keyword, graph, and optional embedding retrieval", "storesLocally": true},
		{"kind": "traditional", "name": "Traditional memory", "description": "Plain text notes returned as a complete context", "storesLocally": true},
		{"kind": "mem0", "name": "mem0", "description": "Connect an existing mem0 deployment", "storesLocally": false},
		{"kind": "openviking", "name": "OpenViking", "description": "Connect an OpenViking context filesystem", "storesLocally": false},
	}
}

func memoryProviderKindMeta(kind string) map[string]any {
	for _, item := range memoryProviderKinds() {
		if item["kind"] == kind {
			return item
		}
	}
	return map[string]any{"kind": kind, "name": kind, "description": "", "storesLocally": false}
}

func memoryProviderTime(v string) time.Time {
	var t flexibleTime
	_ = t.Scan(v)
	return t.Time
}

func (h *handler) memoryProviderDTO(id, tenant, name, slug, kind, configRaw string, isDefault bool, status string, lastError *string, created, updated time.Time) map[string]any {
	config := map[string]any{}
	_ = json.Unmarshal([]byte(configRaw), &config)
	configured := false
	if _, ok := config["apiKeyEnc"].(string); ok {
		configured = true
		delete(config, "apiKeyEnc")
	}
	if key, ok := config["apiKey"].(string); ok && key != "" {
		configured = true
	}
	if configured {
		config["apiKey"] = "***"
	} else {
		delete(config, "apiKey")
	}
	return map[string]any{"id": id, "tenantId": tenant, "name": name, "slug": slug, "kind": kind, "config": config, "isDefault": isDefault, "status": status, "lastError": lastError, "createdAt": created, "updatedAt": updated, "meta": memoryProviderKindMeta(kind)}
}

func (h *handler) listMemoryProviders(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var ms []models.MemoryProvider
	if e := h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ?", p.TenantID).Order("created_at").Find(&ms).Error; e != nil {
		statusErr(w, e)
		return
	}
	out := make([]map[string]any, 0, len(ms))
	for _, m := range ms {
		id := ""
		if m.ID != nil {
			id = *m.ID
		}
		out = append(out, h.memoryProviderDTO(id, m.TenantID, m.Name, m.Slug, m.Kind, m.ConfigJSON, m.IsDefault, m.Status, m.LastError, memoryProviderTime(m.CreatedAt), memoryProviderTime(m.UpdatedAt)))
	}
	agents := []map[string]any{}
	var ams []models.Agent
	if e := h.deps.Gorm.WithContext(r.Context()).Select("id,name,slug,enable_memory,space_id,memory_provider_id").Where("tenant_id = ?", p.TenantID).Order("name").Find(&ams).Error; e == nil {
		for _, a := range ams {
			id := ""
			if a.ID != nil {
				id = *a.ID
			}
			agents = append(agents, map[string]any{"id": id, "name": a.Name, "slug": a.Slug, "enableMemory": effectiveAgentMemoryEnabled(r.Context(), h.store, p.TenantID, Agent{EnableMemory: a.EnableMemory, SpaceID: a.SpaceID}), "memoryProviderId": a.MemoryProviderID})
		}
	}
	httpx.JSON(w, 200, map[string]any{"providers": out, "agents": agents, "kinds": memoryProviderKinds(), "note": "Manage memory providers here; select one for each Agent on its memory page."})
}
func (h *handler) createMemoryProvider(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name, Kind, Slug string
		Config           map[string]any `json:"config"`
		IsDefault        bool           `json:"isDefault"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.Name == "" || b.Kind == "" {
		httpx.Error(w, 400, "name and kind required")
		return
	}
	if !listContains([]string{"builtin", "traditional", "mem0", "openviking"}, b.Kind) {
		httpx.Error(w, http.StatusBadRequest, "invalid kind")
		return
	}
	p := principal(r)
	if !p.Can(perm.PluginsManage) {
		httpx.PermissionDenied(w, perm.PluginsManage)
		return
	}
	if b.Slug == "" {
		b.Slug = slugify(b.Name)
	}
	id := h.store.id()
	if b.Config != nil {
		delete(b.Config, "apiKeyEnc")
	}
	if key, ok := b.Config["apiKey"].(string); ok && key != "" {
		plain, _ := json.Marshal(map[string]any{"apiKey": key})
		enc, err := secretBox(h.deps.Secret, "memory-provider:"+id, plain)
		if err != nil {
			statusErr(w, err)
			return
		}
		delete(b.Config, "apiKey")
		b.Config["apiKeyEnc"] = enc
	}
	now := h.store.now()
	nowStr := runtimeTimeString(now)
	var existing int64
	_ = h.deps.Gorm.WithContext(r.Context()).Model(&models.MemoryProvider{}).Where("tenant_id = ?", p.TenantID).Count(&existing).Error
	if existing == 0 {
		b.IsDefault = true
	}
	if b.IsDefault {
		h.deps.Gorm.WithContext(r.Context()).Model(&models.MemoryProvider{}).Where("tenant_id = ?", p.TenantID).Updates(map[string]any{"is_default": false, "updated_at": nowStr})
	}
	configRaw, _ := json.Marshal(b.Config)
	m := models.MemoryProvider{ID: &id, TenantID: p.TenantID, Name: strings.TrimSpace(b.Name), Slug: strings.ToLower(b.Slug), Kind: b.Kind, ConfigJSON: string(configRaw), SecretJSON: "{}", Enabled: true, IsDefault: b.IsDefault, Status: "ready", CreatedAt: nowStr, UpdatedAt: nowStr}
	if e := h.deps.Gorm.WithContext(r.Context()).Create(&m).Error; e != nil {
		statusErr(w, e)
		return
	}
	var stored models.MemoryProvider
	if e := h.deps.Gorm.WithContext(r.Context()).Where("id = ?", id).Take(&stored).Error; e != nil {
		statusErr(w, e)
		return
	}
	sid := id
	if stored.ID != nil {
		sid = *stored.ID
	}
	httpx.JSON(w, http.StatusCreated, h.memoryProviderDTO(sid, stored.TenantID, stored.Name, stored.Slug, stored.Kind, stored.ConfigJSON, stored.IsDefault, stored.Status, stored.LastError, memoryProviderTime(stored.CreatedAt), memoryProviderTime(stored.UpdatedAt)))
}
func (h *handler) getMemoryProvider(w http.ResponseWriter, r *http.Request) {
	var m models.MemoryProvider
	e := h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND id = ?", principal(r).TenantID, chi.URLParam(r, "id")).Take(&m).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		statusErr(w, ErrNotFound)
		return
	}
	if e != nil {
		statusErr(w, e)
		return
	}
	id := ""
	if m.ID != nil {
		id = *m.ID
	}
	httpx.JSON(w, 200, h.memoryProviderDTO(id, m.TenantID, m.Name, m.Slug, m.Kind, m.ConfigJSON, m.IsDefault, m.Status, m.LastError, memoryProviderTime(m.CreatedAt), memoryProviderTime(m.UpdatedAt)))
}
func (h *handler) patchMemoryProvider(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !p.Can(perm.PluginsManage) {
		httpx.PermissionDenied(w, perm.PluginsManage)
		return
	}
	m, e := decodeMap(r)
	if e != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	updates := map[string]any{}
	for k, col := range map[string]string{"name": "name", "status": "status", "lastError": "last_error"} {
		if v, ok := m[k]; ok {
			updates[col] = v
		}
	}
	if v, ok := m["config"]; ok {
		var existingRow struct {
			ConfigJSON string `gorm:"column:config_json"`
		}
		if e = h.deps.Gorm.WithContext(r.Context()).Table("memory_providers").Select("config_json").Where("tenant_id = ? AND id = ?", p.TenantID, chi.URLParam(r, "id")).Take(&existingRow).Error; e != nil {
			statusErr(w, ErrNotFound)
			return
		}
		existing := map[string]any{}
		_ = json.Unmarshal([]byte(existingRow.ConfigJSON), &existing)
		patch, _ := v.(map[string]any)
		for key, value := range patch {
			if key == "apiKeyEnc" {
				continue
			}
			existing[key] = value
		}
		if key, ok := existing["apiKey"].(string); ok {
			if key == "***" {
				delete(existing, "apiKey")
			} else if key != "" {
				plain, _ := json.Marshal(map[string]any{"apiKey": key})
				enc, encErr := secretBox(h.deps.Secret, "memory-provider:"+chi.URLParam(r, "id"), plain)
				if encErr != nil {
					statusErr(w, encErr)
					return
				}
				delete(existing, "apiKey")
				existing["apiKeyEnc"] = enc
			}
		}
		b, _ := json.Marshal(existing)
		updates["config_json"] = string(b)
	}
	if value, ok := m["isDefault"].(bool); ok && value {
		h.deps.Gorm.WithContext(r.Context()).Model(&models.MemoryProvider{}).Where("tenant_id = ?", p.TenantID).Updates(map[string]any{"is_default": false, "updated_at": runtimeTimeString(h.store.now())})
		updates["is_default"] = true
	}
	if len(updates) == 0 {
		h.getMemoryProvider(w, r)
		return
	}
	updates["updated_at"] = runtimeTimeString(h.store.now())
	res := h.deps.Gorm.WithContext(r.Context()).Model(&models.MemoryProvider{}).Where("tenant_id = ? AND id = ?", p.TenantID, chi.URLParam(r, "id")).Updates(updates)
	if res.Error != nil {
		statusErr(w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		statusErr(w, ErrNotFound)
		return
	}
	h.getMemoryProvider(w, r)
}
func (h *handler) deleteMemoryProvider(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !p.Can(perm.PluginsManage) {
		httpx.PermissionDenied(w, perm.PluginsManage)
		return
	}
	var bound int64
	_ = h.deps.Gorm.WithContext(r.Context()).Model(&models.Agent{}).Where("tenant_id = ? AND memory_provider_id = ?", p.TenantID, chi.URLParam(r, "id")).Count(&bound).Error
	if bound > 0 {
		httpx.Error(w, http.StatusBadRequest, "agents are still bound to this provider")
		return
	}
	var wasDefault bool
	var mp models.MemoryProvider
	if e := h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND id = ?", p.TenantID, chi.URLParam(r, "id")).Take(&mp).Error; e == nil {
		wasDefault = mp.IsDefault
	}
	res := h.deps.Gorm.WithContext(r.Context()).Where("tenant_id = ? AND id = ?", p.TenantID, chi.URLParam(r, "id")).Delete(&models.MemoryProvider{})
	if res.Error != nil {
		statusErr(w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		statusErr(w, ErrNotFound)
		return
	}
	if wasDefault {
		h.deps.Gorm.WithContext(r.Context()).Exec(`UPDATE memory_providers SET is_default=TRUE,updated_at=? WHERE id=(SELECT id FROM memory_providers WHERE tenant_id=? ORDER BY created_at,id LIMIT 1)`, runtimeTimeString(h.store.now()), p.TenantID)
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) healthMemoryProvider(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !p.Can(perm.PluginsManage) {
		httpx.PermissionDenied(w, perm.PluginsManage)
		return
	}
	var row struct {
		Kind       string `gorm:"column:kind"`
		ConfigJSON string `gorm:"column:config_json"`
	}
	if e := h.deps.Gorm.WithContext(r.Context()).Table("memory_providers").Select("kind, config_json").Where("tenant_id = ? AND id = ?", p.TenantID, chi.URLParam(r, "id")).Take(&row).Error; errors.Is(e, gorm.ErrRecordNotFound) {
		statusErr(w, ErrNotFound)
		return
	} else if e != nil {
		statusErr(w, e)
		return
	}
	kind, cfgRaw := row.Kind, row.ConfigJSON
	if kind == "builtin" || kind == "traditional" {
		httpx.JSON(w, http.StatusOK, map[string]any{"status": "healthy", "message": "local store"})
		return
	}
	config := map[string]any{}
	_ = json.Unmarshal([]byte(cfgRaw), &config)
	baseURL, _ := config["baseUrl"].(string)
	if baseURL == "" {
		httpx.JSON(w, http.StatusOK, map[string]any{"status": "unhealthy", "message": "baseUrl required"})
		return
	}
	u, e := h.providerURL(baseURL, func() string {
		if kind == "openviking" {
			return "health"
		}
		return "health"
	}())
	if e != nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"status": "unhealthy", "message": e.Error()})
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
	resp, e := h.service.gateway.providerHTTPClient().Do(req)
	if e != nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"status": "unhealthy", "message": e.Error()})
		return
	}
	_ = resp.Body.Close()
	status := "healthy"
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status = "unhealthy"
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"status": status, "message": resp.Status})
}

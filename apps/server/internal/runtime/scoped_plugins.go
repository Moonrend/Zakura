// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/runtime/builtins"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	legacyTenantGlobalSkillsSettingKey = "skills.global"
	legacySpaceAgentSkillsSettingKey   = "skills.agent_scopes"
	legacyAgentDisabledMCPsSettingKey  = "mcp.disabled"
)

type tenantSkill struct {
	ID         string  `gorm:"column:id;primaryKey" json:"id"`
	TenantID   string  `gorm:"column:tenant_id" json:"-"`
	SkillID    string  `gorm:"column:skill_id" json:"skillId"`
	Name       string  `gorm:"column:name" json:"name"`
	Version    *string `gorm:"column:version" json:"version"`
	Revision   string  `gorm:"column:revision" json:"revision"`
	FilesJSON  string  `gorm:"column:files_json" json:"-"`
	AutoUpdate bool    `gorm:"column:auto_update" json:"autoUpdate"`
	Enabled    bool    `gorm:"column:enabled" json:"enabled"`
	Status     string  `gorm:"column:status" json:"status"`
	Error      *string `gorm:"column:error" json:"error"`
	CreatedAt  string  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt  string  `gorm:"column:updated_at" json:"updatedAt"`
}

func (tenantSkill) TableName() string { return "tenant_skills" }

type agentSkill struct {
	ID         string  `gorm:"column:id;primaryKey" json:"id"`
	TenantID   string  `gorm:"column:tenant_id" json:"-"`
	SpaceID    string  `gorm:"column:space_id" json:"spaceId"`
	AgentID    string  `gorm:"column:agent_id" json:"agentId"`
	SkillID    string  `gorm:"column:skill_id" json:"skillId"`
	Name       string  `gorm:"column:name" json:"name"`
	Version    *string `gorm:"column:version" json:"version"`
	Revision   string  `gorm:"column:revision" json:"revision"`
	FilesJSON  string  `gorm:"column:files_json" json:"-"`
	Path       string  `gorm:"column:path" json:"path"`
	AutoUpdate bool    `gorm:"column:auto_update" json:"autoUpdate"`
	Enabled    bool    `gorm:"column:enabled" json:"enabled"`
	Status     string  `gorm:"column:status" json:"status"`
	Error      *string `gorm:"column:error" json:"error"`
	CreatedAt  string  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt  string  `gorm:"column:updated_at" json:"updatedAt"`
}

func (agentSkill) TableName() string { return "agent_skills" }

type scopedPluginOverride struct {
	ID         string `gorm:"column:id;primaryKey"`
	TenantID   string `gorm:"column:tenant_id"`
	PluginKind string `gorm:"column:plugin_kind"`
	PluginID   string `gorm:"column:plugin_id"`
	ScopeKind  string `gorm:"column:scope_kind"`
	ScopeID    string `gorm:"column:scope_id"`
	Enabled    bool   `gorm:"column:enabled"`
	UpdatedAt  string `gorm:"column:updated_at"`
}

func (scopedPluginOverride) TableName() string { return "scoped_plugin_overrides" }

type effectiveSkill struct {
	SkillID     string
	Name        string
	Title       string
	Description string
	Path        string
	FilesJSON   string
}

func agentBaseSkillDir(agentID string) string {
	return "/agents/" + agentID + "/skills"
}

func (h *handler) loadScopedPluginOverrides(ctx context.Context, tenantID, pluginKind, scopeKind, scopeID string) (map[string]bool, error) {
	out := map[string]bool{}
	tenantID = strings.TrimSpace(tenantID)
	scopeID = strings.TrimSpace(scopeID)
	if tenantID == "" || scopeID == "" {
		return out, nil
	}
	var rows []scopedPluginOverride
	if err := h.deps.Gorm.WithContext(ctx).
		Where("tenant_id = ? AND plugin_kind = ? AND scope_kind = ? AND scope_id = ?", tenantID, pluginKind, scopeKind, scopeID).
		Find(&rows).Error; err != nil {
		return out, err
	}
	for _, row := range rows {
		if row.PluginID != "" {
			out[row.PluginID] = row.Enabled
		}
	}
	return out, nil
}

func (h *handler) upsertScopedPluginOverride(ctx context.Context, tenantID, pluginKind, pluginID, scopeKind, scopeID string, enabled bool) error {
	now := runtimeTimeString(h.store.now())
	row := scopedPluginOverride{
		ID:         h.store.id(),
		TenantID:   tenantID,
		PluginKind: pluginKind,
		PluginID:   pluginID,
		ScopeKind:  scopeKind,
		ScopeID:    scopeID,
		Enabled:    enabled,
		UpdatedAt:  now,
	}
	return h.deps.Gorm.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "plugin_kind"}, {Name: "plugin_id"}, {Name: "scope_kind"}, {Name: "scope_id"}},
			DoUpdates: clause.Assignments(map[string]any{
				"tenant_id":  tenantID,
				"enabled":    enabled,
				"updated_at": now,
			}),
		}).
		Create(&row).Error
}

func (h *handler) deleteScopedPluginOverrides(ctx context.Context, tenantID, pluginKind, pluginID string, scopeKind ...string) {
	if tenantID == "" || pluginID == "" {
		return
	}
	q := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND plugin_kind = ? AND plugin_id = ?", tenantID, pluginKind, pluginID)
	if len(scopeKind) > 0 && scopeKind[0] != "" {
		q = q.Where("scope_kind = ?", scopeKind[0])
	}
	_ = q.Delete(&scopedPluginOverride{}).Error
}

func (h *handler) loadTenantSkills(ctx context.Context, tenantID string) ([]tenantSkill, error) {
	if strings.TrimSpace(tenantID) == "" {
		return nil, nil
	}
	var rows []tenantSkill
	err := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("name").Find(&rows).Error
	return rows, err
}

func findTenantSkill(rows []tenantSkill, idOrName, skillName string) (tenantSkill, bool) {
	for _, row := range rows {
		if (idOrName != "" && (row.SkillID == idOrName || row.ID == idOrName || row.Name == idOrName)) ||
			(skillName != "" && row.Name == skillName) {
			return row, true
		}
	}
	return tenantSkill{}, false
}

func (h *handler) tenantSkillRecord(ctx context.Context, tenantID, idOrName string) (tenantSkill, error) {
	var row tenantSkill
	err := h.deps.Gorm.WithContext(ctx).
		Where("tenant_id = ? AND (skill_id = ? OR id = ? OR name = ?)", tenantID, idOrName, idOrName, idOrName).
		Take(&row).Error
	return row, err
}

func (h *handler) agentSkillRecord(ctx context.Context, tenantID, agentID, idOrName string) (agentSkill, error) {
	var row agentSkill
	err := h.deps.Gorm.WithContext(ctx).
		Where("tenant_id = ? AND agent_id = ? AND (skill_id = ? OR id = ? OR name = ?)", tenantID, agentID, idOrName, idOrName, idOrName).
		Take(&row).Error
	return row, err
}

func isRecommendedBuiltinSkill(name string) bool {
	if name == "" {
		return false
	}
	for _, def := range builtins.Recommended() {
		if def.Name == name {
			return true
		}
	}
	return false
}

func tenantCatalogSkillDTO(x Skill, tenantRows []tenantSkill) map[string]any {
	dto := object(x)
	row, globalInstalled := findTenantSkill(tenantRows, x.ID, x.Name)
	dto["globalInstalled"] = globalInstalled
	if globalInstalled {
		dto["enabled"] = row.Enabled
		dto["autoUpdate"] = row.AutoUpdate
		dto["installScope"] = "tenant"
		dto["installationId"] = row.ID
		dto["revision"] = row.Revision
		dto["status"] = row.Status
		dto["error"] = row.Error
		dto["path"] = "/skills/global/" + row.Name
	} else {
		dto["enabled"] = false
	}
	dto["recommended"] = x.Builtin && isRecommendedBuiltinSkill(x.Name)
	return dto
}

func (h *handler) buildScopedSkillBaseDTO(ctx context.Context, tenantID, skillID string, version *string, autoUpdate bool, filesJSON, createdAt, updatedAt string) (map[string]any, error) {
	var m models.Skill
	if err := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, skillID).Take(&m).Error; err != nil {
		return nil, err
	}
	skill := skillFromModel(m)
	skill.Version = version
	skill.AutoUpdate = autoUpdate
	skill.CreatedAt = memoryProviderTime(createdAt)
	skill.UpdatedAt = memoryProviderTime(updatedAt)
	var files []skillFile
	_ = json.Unmarshal([]byte(filesJSON), &files)
	skill.FileCount = len(files)
	skill.SizeBytes = 0
	for _, f := range files {
		b, _ := skillFileBytes(f)
		skill.SizeBytes += int64(len(b))
	}
	out := []Skill{skill}
	h.enrichSkillRepoState(ctx, out)
	raw, _ := json.Marshal(out[0])
	dto := map[string]any{}
	_ = json.Unmarshal(raw, &dto)
	delete(dto, "files")
	return dto, nil
}

func (h *handler) inheritedTenantSkillSpaceDTO(ctx context.Context, row tenantSkill, spaceID string, spaceOverrides map[string]bool) (map[string]any, error) {
	dto, err := h.buildScopedSkillBaseDTO(ctx, row.TenantID, row.SkillID, row.Version, row.AutoUpdate, row.FilesJSON, row.CreatedAt, row.UpdatedAt)
	if err != nil {
		return nil, err
	}
	spaceOv := true
	if ov, has := spaceOverrides[row.SkillID]; has {
		spaceOv = ov
	}
	dto["enabled"] = row.Enabled && spaceOv
	dto["tenantEnabled"] = row.Enabled
	dto["spaceId"] = spaceID
	dto["installationId"] = row.ID
	dto["path"] = "/skills/global/" + row.Name
	dto["revision"] = row.Revision
	dto["status"] = row.Status
	dto["error"] = row.Error
	dto["globalInstalled"] = true
	dto["installScope"] = "tenant"
	return dto, nil
}

func (h *handler) ownedAgentSkillDTO(ctx context.Context, row agentSkill) (map[string]any, error) {
	dto, err := h.buildScopedSkillBaseDTO(ctx, row.TenantID, row.SkillID, row.Version, row.AutoUpdate, row.FilesJSON, row.CreatedAt, row.UpdatedAt)
	if err != nil {
		return nil, err
	}
	dto["enabled"] = row.Enabled
	dto["spaceId"] = row.SpaceID
	dto["agentId"] = row.AgentID
	dto["ownerAgentId"] = row.AgentID
	dto["installationId"] = row.ID
	dto["path"] = row.Path
	dto["revision"] = row.Revision
	dto["status"] = row.Status
	dto["error"] = row.Error
	dto["globalInstalled"] = false
	dto["installScope"] = "agent"
	return dto, nil
}

func (h *handler) upsertTenantSkillSnapshot(ctx context.Context, tenantID string, skill Skill, enabled bool, autoUpdate *bool) (tenantSkill, []skillFile, bool, error) {
	var files []skillFile
	if err := json.Unmarshal(skill.Files, &files); err != nil {
		return tenantSkill{}, nil, false, err
	}
	files, _, err := normalizeSkillFiles(files)
	if err != nil {
		return tenantSkill{}, nil, false, err
	}
	revision := skillRevision(files)
	raw, _ := json.Marshal(files)
	au := skill.AutoUpdate
	if autoUpdate != nil {
		au = *autoUpdate
	}
	now := runtimeTimeString(h.store.now())

	var prev tenantSkill
	wasExisting := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND name = ?", tenantID, skill.Name).Take(&prev).Error == nil

	row := tenantSkill{
		ID:         h.store.id(),
		TenantID:   tenantID,
		SkillID:    skill.ID,
		Name:       skill.Name,
		Version:    skill.Version,
		Revision:   revision,
		FilesJSON:  string(raw),
		AutoUpdate: au,
		Enabled:    enabled,
		Status:     "installed",
		Error:      nil,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := h.deps.Gorm.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "tenant_id"}, {Name: "name"}},
			DoUpdates: clause.Assignments(map[string]any{
				"skill_id":    skill.ID,
				"version":     skill.Version,
				"revision":    revision,
				"files_json":  string(raw),
				"auto_update": au,
				"enabled":     enabled,
				"status":      "installed",
				"error":       nil,
				"updated_at":  now,
			}),
		}).
		Create(&row).Error; err != nil {
		return tenantSkill{}, nil, false, err
	}
	var stored tenantSkill
	if err := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND name = ?", tenantID, skill.Name).Take(&stored).Error; err != nil {
		return row, files, wasExisting, nil
	}
	return stored, files, wasExisting, nil
}

func (h *handler) stageTenantSkillToAllSpaces(ctx context.Context, tenantID, name string, files []skillFile, remove bool) ([]map[string]any, []string) {
	spaces, err := h.store.ListSpaces(ctx, tenantID)
	if err != nil {
		return nil, []string{err.Error()}
	}
	staged := make([]map[string]any, 0, len(spaces))
	warnings := []string{}
	for _, sp := range spaces {
		finish, sErr := h.stageSkillAtDir(ctx, tenantID, sp.ID, "/skills/global", name, files, true, remove)
		if sErr == nil {
			sErr = finish(true)
		}
		if sErr != nil {
			warnings = append(warnings, fmt.Sprintf("space %s: %v", sp.ID, sErr))
			continue
		}
		if !remove {
			staged = append(staged, map[string]any{
				"spaceId":      sp.ID,
				"name":         name,
				"path":         "/skills/global/" + name,
				"installScope": "tenant",
			})
		}
	}
	return staged, warnings
}

func (h *handler) syncTenantGlobalSkillsToSpace(ctx context.Context, tenantID, spaceID string) {
	if tenantID == "" || spaceID == "" {
		return
	}
	var rows []tenantSkill
	if err := h.deps.Gorm.WithContext(ctx).
		Where("tenant_id = ? AND status = 'installed'", tenantID).
		Order("name").
		Find(&rows).Error; err != nil || len(rows) == 0 {
		return
	}
	for _, row := range rows {
		var files []skillFile
		if json.Unmarshal([]byte(row.FilesJSON), &files) != nil {
			continue
		}
		normalized, _, err := normalizeSkillFiles(files)
		if err != nil {
			continue
		}
		finish, err := h.stageSkillAtDir(ctx, tenantID, spaceID, "/skills/global", row.Name, normalized, true, false)
		if err == nil {
			_ = finish(true)
		}
	}
}

func (h *handler) installAgentSnapshot(ctx context.Context, tenant string, agent Agent, skill Skill, enabled bool, autoUpdate *bool) (agentSkill, error) {
	var files []skillFile
	if err := json.Unmarshal(skill.Files, &files); err != nil {
		return agentSkill{}, err
	}
	files, _, err := normalizeSkillFiles(files)
	if err != nil {
		return agentSkill{}, err
	}
	revision := skillRevision(files)
	au := skill.AutoUpdate
	if autoUpdate != nil {
		au = *autoUpdate
	}
	unlock := lockSkillSpace(tenant, agent.SpaceID)
	defer unlock()
	ctx, finishWrite, err := h.claimSharedWorkspaceWrite(ctx, tenant, agent.SpaceID)
	if err != nil {
		return agentSkill{}, err
	}
	defer finishWrite(nil)
	var result agentSkill
	workspace, err := h.skillWorkspace(ctx, tenant, agent.SpaceID)
	if err != nil {
		return result, err
	}
	defer workspace.close()
	ctx = context.WithValue(ctx, skillWorkspaceKey{}, workspace)
	baseDir := agentBaseSkillDir(agent.ID)
	var pending func(bool) error
	err = h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSpaceSkillTx(tx, tenant, agent.SpaceID); err != nil {
			return err
		}
		var old agentSkill
		err := tx.Where("tenant_id = ? AND agent_id = ? AND name = ?", tenant, agent.ID, skill.Name).Take(&old).Error
		if err == nil {
			if old.Status != "installed" || old.SkillID != skill.ID || old.Revision != revision {
				return errSkillConflict
			}
			updates := map[string]any{}
			if old.Enabled != enabled {
				updates["enabled"] = enabled
				old.Enabled = enabled
			}
			if autoUpdate != nil && old.AutoUpdate != *autoUpdate {
				updates["auto_update"] = *autoUpdate
				old.AutoUpdate = *autoUpdate
			}
			if len(updates) > 0 {
				updates["updated_at"] = runtimeTimeString(h.store.now())
				if uErr := tx.Model(&agentSkill{}).Where("id = ?", old.ID).Updates(updates).Error; uErr != nil {
					return uErr
				}
			}
			result = old
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		finish, err := h.stageSkillAtDir(ctx, tenant, agent.SpaceID, baseDir, skill.Name, files, false, false)
		if err != nil {
			return err
		}
		committed := false
		defer func() {
			if !committed {
				_ = finish(false)
			}
		}()
		raw, _ := json.Marshal(files)
		now := runtimeTimeString(h.store.now())
		result = agentSkill{
			ID:         h.store.id(),
			TenantID:   tenant,
			SpaceID:    agent.SpaceID,
			AgentID:    agent.ID,
			SkillID:    skill.ID,
			Name:       skill.Name,
			Version:    skill.Version,
			Revision:   revision,
			FilesJSON:  string(raw),
			Path:       baseDir + "/" + skill.Name,
			AutoUpdate: au,
			Enabled:    enabled,
			Status:     "installed",
			CreatedAt:  now,
			UpdatedAt:  now,
		}
		if err = tx.Create(&result).Error; err != nil {
			return err
		}
		committed = true
		pending = finish
		return nil
	})
	if pending != nil {
		if e := pending(err == nil); err == nil && e != nil {
			err = e
		}
	}
	return result, err
}

func (h *handler) replaceAgentSnapshot(ctx context.Context, row agentSkill, files []skillFile, version *string, remove bool) error {
	normalized, _, err := normalizeSkillFiles(files)
	if !remove && err != nil {
		return err
	}
	unlock := lockSkillSpace(row.TenantID, row.SpaceID)
	defer unlock()
	ctx, finishWrite, err := h.claimSharedWorkspaceWrite(ctx, row.TenantID, row.SpaceID)
	if err != nil {
		return err
	}
	defer finishWrite(nil)
	workspace, err := h.skillWorkspace(ctx, row.TenantID, row.SpaceID)
	if err != nil {
		return err
	}
	defer workspace.close()
	ctx = context.WithValue(ctx, skillWorkspaceKey{}, workspace)
	baseDir := agentBaseSkillDir(row.AgentID)
	var finish func(bool) error
	err = h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSpaceSkillTx(tx, row.TenantID, row.SpaceID); err != nil {
			return err
		}
		var current agentSkill
		if err := tx.Where("id = ? AND revision = ?", row.ID, row.Revision).Take(&current).Error; err != nil {
			return errSkillConflict
		}
		if !remove && current.Status != "installed" {
			return errSkillConflict
		}
		if !remove {
			exists, err := workspace.exists(ctx, current.Path)
			if err != nil {
				return err
			}
			if exists {
				actual, err := readSkillWorkspaceFiles(ctx, workspace, skillRelative(current.Path))
				if err != nil {
					return err
				}
				if skillRevision(actual) != current.Revision {
					return errors.New("installed skill files changed locally; refusing to overwrite local edits")
				}
			}
		}
		var e error
		finish, e = h.stageSkillAtDir(ctx, row.TenantID, row.SpaceID, baseDir, row.Name, normalized, true, remove)
		if e != nil {
			return e
		}
		if remove {
			return tx.Where("id = ?", row.ID).Delete(&agentSkill{}).Error
		}
		raw, _ := json.Marshal(normalized)
		now := runtimeTimeString(h.store.now())
		return tx.Model(&agentSkill{}).Where("id = ?", row.ID).Updates(map[string]any{
			"files_json": string(raw),
			"revision":   skillRevision(normalized),
			"version":    version,
			"status":     "installed",
			"error":      nil,
			"updated_at": now,
		}).Error
	})
	if finish != nil {
		if e := finish(err == nil); err == nil && e != nil {
			err = e
		}
	}
	return err
}

func (h *handler) cleanupDeletedAgentPlugins(ctx context.Context, tenantID string, agent Agent) {
	if tenantID == "" || agent.ID == "" {
		return
	}
	_ = h.deps.Gorm.WithContext(ctx).
		Where("tenant_id = ? AND scope_kind = 'agent' AND scope_id = ?", tenantID, agent.ID).
		Delete(&scopedPluginOverride{}).Error
	if agent.SpaceID != "" {
		if fs, err := h.skillWorkspace(ctx, tenantID, agent.SpaceID); err == nil {
			_ = fs.remove(ctx, "/agents/"+agent.ID)
			fs.close()
		}
	}
}

func (h *handler) cleanupDeletedSpacePlugins(ctx context.Context, tenantID, spaceID string) {
	if tenantID == "" || spaceID == "" {
		return
	}
	_ = h.deps.Gorm.WithContext(ctx).
		Where("tenant_id = ? AND scope_kind = 'space' AND scope_id = ?", tenantID, spaceID).
		Delete(&scopedPluginOverride{}).Error
}

func (h *handler) authorizeSkillAgent(w http.ResponseWriter, r *http.Request) (Agent, bool) {
	p := principal(r)
	agentID := strings.TrimSpace(chi.URLParam(r, "agentId"))
	if agentID == "" {
		httpx.Error(w, http.StatusNotFound, "Not found")
		return Agent{}, false
	}
	agent, err := h.store.GetAgent(r.Context(), p.TenantID, agentID)
	if err != nil {
		skillHTTPError(w, err)
		return Agent{}, false
	}
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, agent.SpaceID, agent.ID); err != nil {
		skillHTTPError(w, err)
		return Agent{}, false
	}
	return agent, true
}

func (h *handler) buildAgentInheritedSkillDTO(ctx context.Context, baseDTO map[string]any, skillID string, spaceEnabled bool, agentOverrides map[string]bool) map[string]any {
	agentOv := true
	if ov, has := agentOverrides[skillID]; has {
		agentOv = ov
	}
	baseDTO["spaceEnabled"] = spaceEnabled
	baseDTO["enabled"] = spaceEnabled && agentOv
	return baseDTO
}

func (h *handler) listAgentSkills(w http.ResponseWriter, r *http.Request) {
	agent, ok := h.authorizeSkillAgent(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tenant := principal(r).TenantID
	includeInherited := r.URL.Query().Get("includeInherited") == "1"

	var agentRows []agentSkill
	if err := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND agent_id = ?", tenant, agent.ID).Order("name").Find(&agentRows).Error; err != nil {
		skillHTTPError(w, err)
		return
	}

	if !includeInherited {
		out := make([]map[string]any, 0, len(agentRows))
		for _, aRow := range agentRows {
			dto, err := h.ownedAgentSkillDTO(ctx, aRow)
			if err != nil {
				skillHTTPError(w, err)
				return
			}
			out = append(out, dto)
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"skills": out, "agentId": agent.ID, "spaceId": agent.SpaceID})
		return
	}

	tenantRows, err := h.loadTenantSkills(ctx, tenant)
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	var spaceRows []spaceSkill
	if err := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND space_id = ?", tenant, agent.SpaceID).Order("name").Find(&spaceRows).Error; err != nil {
		skillHTTPError(w, err)
		return
	}
	spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, tenant, "skill", "space", agent.SpaceID)
	agentOverrides, _ := h.loadScopedPluginOverrides(ctx, tenant, "skill", "agent", agent.ID)

	byName := map[string]map[string]any{}
	tenantNames := map[string]bool{}
	for _, tRow := range tenantRows {
		tenantNames[tRow.Name] = true
		dto, err := h.inheritedTenantSkillSpaceDTO(ctx, tRow, agent.SpaceID, spaceOverrides)
		if err != nil {
			skillHTTPError(w, err)
			return
		}
		spaceEnabled, _ := dto["enabled"].(bool)
		byName[tRow.Name] = h.buildAgentInheritedSkillDTO(ctx, dto, tRow.SkillID, spaceEnabled, agentOverrides)
	}
	for _, sRow := range spaceRows {
		if tenantNames[sRow.Name] {
			continue
		}
		dto, err := h.spaceSkillOwnedDTO(ctx, sRow)
		if err != nil {
			skillHTTPError(w, err)
			return
		}
		byName[sRow.Name] = h.buildAgentInheritedSkillDTO(ctx, dto, sRow.SkillID, sRow.Enabled, agentOverrides)
	}
	for _, aRow := range agentRows {
		dto, err := h.ownedAgentSkillDTO(ctx, aRow)
		if err != nil {
			skillHTTPError(w, err)
			return
		}
		byName[aRow.Name] = dto
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]map[string]any, 0, len(names))
	for _, name := range names {
		out = append(out, byName[name])
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"skills": out, "agentId": agent.ID, "spaceId": agent.SpaceID})
}

func (h *handler) resolveAgentSkillForRead(ctx context.Context, tenant string, agent Agent, idOrName string) (dto map[string]any, filesJSON, resolvedScope, resolvedSkillID string, aRow agentSkill, sRow spaceSkill, tRow tenantSkill, err error) {
	spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, tenant, "skill", "space", agent.SpaceID)
	agentOverrides, _ := h.loadScopedPluginOverrides(ctx, tenant, "skill", "agent", agent.ID)

	if row, e := h.agentSkillRecord(ctx, tenant, agent.ID, idOrName); e == nil {
		d, dErr := h.ownedAgentSkillDTO(ctx, row)
		if dErr != nil {
			return nil, "", "", "", agentSkill{}, spaceSkill{}, tenantSkill{}, dErr
		}
		return d, row.FilesJSON, "agent", row.SkillID, row, spaceSkill{}, tenantSkill{}, nil
	} else if !errors.Is(e, gorm.ErrRecordNotFound) {
		return nil, "", "", "", agentSkill{}, spaceSkill{}, tenantSkill{}, e
	}

	if row, e := h.tenantSkillRecord(ctx, tenant, idOrName); e == nil {
		d, dErr := h.inheritedTenantSkillSpaceDTO(ctx, row, agent.SpaceID, spaceOverrides)
		if dErr != nil {
			return nil, "", "", "", agentSkill{}, spaceSkill{}, tenantSkill{}, dErr
		}
		spaceEnabled, _ := d["enabled"].(bool)
		d = h.buildAgentInheritedSkillDTO(ctx, d, row.SkillID, spaceEnabled, agentOverrides)
		return d, row.FilesJSON, "tenant", row.SkillID, agentSkill{}, spaceSkill{}, row, nil
	} else if !errors.Is(e, gorm.ErrRecordNotFound) {
		return nil, "", "", "", agentSkill{}, spaceSkill{}, tenantSkill{}, e
	}

	if row, e := h.spaceSkillRecord(ctx, tenant, agent.SpaceID, idOrName); e == nil {
		d, dErr := h.spaceSkillOwnedDTO(ctx, row)
		if dErr != nil {
			return nil, "", "", "", agentSkill{}, spaceSkill{}, tenantSkill{}, dErr
		}
		d = h.buildAgentInheritedSkillDTO(ctx, d, row.SkillID, row.Enabled, agentOverrides)
		return d, row.FilesJSON, "space", row.SkillID, agentSkill{}, row, tenantSkill{}, nil
	} else if !errors.Is(e, gorm.ErrRecordNotFound) {
		return nil, "", "", "", agentSkill{}, spaceSkill{}, tenantSkill{}, e
	}

	return nil, "", "", "", agentSkill{}, spaceSkill{}, tenantSkill{}, ErrNotFound
}

func (h *handler) getAgentSkill(w http.ResponseWriter, r *http.Request) {
	agent, ok := h.authorizeSkillAgent(w, r)
	if !ok {
		return
	}
	tenant := principal(r).TenantID
	dto, filesJSON, _, _, _, _, _, err := h.resolveAgentSkillForRead(r.Context(), tenant, agent, chi.URLParam(r, "skillId"))
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	files := []skillFile{}
	_ = json.Unmarshal([]byte(filesJSON), &files)
	httpx.JSON(w, http.StatusOK, map[string]any{"skill": dto, "files": files})
}

func (h *handler) getAgentSkillFile(w http.ResponseWriter, r *http.Request) {
	agent, ok := h.authorizeSkillAgent(w, r)
	if !ok {
		return
	}
	tenant := principal(r).TenantID
	_, filesJSON, _, _, _, _, _, err := h.resolveAgentSkillForRead(r.Context(), tenant, agent, chi.URLParam(r, "skillId"))
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	writeSkillFile(w, r, filesJSON)
}

func (h *handler) patchAgentSkill(w http.ResponseWriter, r *http.Request) {
	agent, ok := h.authorizeSkillAgent(w, r)
	if !ok {
		return
	}
	var b struct {
		Enabled    *bool `json:"enabled"`
		AutoUpdate *bool `json:"autoUpdate"`
	}
	if httpx.DecodeJSON(r, &b) != nil || (b.Enabled == nil && b.AutoUpdate == nil) {
		httpx.Error(w, http.StatusBadRequest, "enabled or autoUpdate is required")
		return
	}
	ctx := r.Context()
	tenant := principal(r).TenantID
	paramID := chi.URLParam(r, "skillId")
	_, _, scope, resolvedSkillID, aRow, sRow, tRow, err := h.resolveAgentSkillForRead(ctx, tenant, agent, paramID)
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	now := runtimeTimeString(h.store.now())
	if scope == "agent" {
		updates := map[string]any{"updated_at": now}
		if b.Enabled != nil {
			updates["enabled"] = *b.Enabled
		}
		if b.AutoUpdate != nil {
			updates["auto_update"] = *b.AutoUpdate
		}
		if err := h.deps.Gorm.WithContext(ctx).Model(&agentSkill{}).Where("id = ?", aRow.ID).Updates(updates).Error; err != nil {
			skillHTTPError(w, err)
			return
		}
	} else {
		if b.Enabled != nil {
			if err := h.upsertScopedPluginOverride(ctx, tenant, "skill", resolvedSkillID, "agent", agent.ID, *b.Enabled); err != nil {
				statusErr(w, err)
				return
			}
		}
		if b.AutoUpdate != nil {
			if scope == "space" {
				if err := h.deps.Gorm.WithContext(ctx).Model(&spaceSkill{}).Where("id = ?", sRow.ID).Updates(map[string]any{
					"auto_update": *b.AutoUpdate,
					"updated_at":  now,
				}).Error; err != nil {
					skillHTTPError(w, err)
					return
				}
			} else if scope == "tenant" {
				if err := h.deps.Gorm.WithContext(ctx).Model(&tenantSkill{}).Where("id = ?", tRow.ID).Updates(map[string]any{
					"auto_update": *b.AutoUpdate,
					"updated_at":  now,
				}).Error; err != nil {
					skillHTTPError(w, err)
					return
				}
			}
		}
	}
	dto, _, _, _, _, _, _, err := h.resolveAgentSkillForRead(ctx, tenant, agent, paramID)
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"skill": dto})
}

func (h *handler) deleteAgentSkill(w http.ResponseWriter, r *http.Request) {
	agent, ok := h.authorizeSkillAgent(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tenant := principal(r).TenantID
	paramID := chi.URLParam(r, "skillId")
	if row, err := h.agentSkillRecord(ctx, tenant, agent.ID, paramID); err == nil {
		if err := h.replaceAgentSnapshot(ctx, row, nil, nil, true); err != nil {
			skillHTTPError(w, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		skillHTTPError(w, err)
		return
	}

	if _, err := h.tenantSkillRecord(ctx, tenant, paramID); err == nil {
		httpx.Error(w, http.StatusBadRequest, "inherited skill cannot be deleted at Agent scope")
		return
	}
	if _, err := h.spaceSkillRecord(ctx, tenant, agent.SpaceID, paramID); err == nil {
		httpx.Error(w, http.StatusBadRequest, "inherited skill cannot be deleted at Agent scope")
		return
	}
	httpx.Error(w, http.StatusNotFound, "Not found")
}

func buildEffectiveSkillRecord(skillID, name, pkgTitle, pkgDesc, skillPath, filesJSON string) effectiveSkill {
	title := strings.TrimSpace(pkgTitle)
	desc := strings.TrimSpace(pkgDesc)
	var files []skillFile
	if json.Unmarshal([]byte(filesJSON), &files) == nil {
		for _, f := range files {
			if f.Path == "SKILL.md" {
				fmTitle, fmDesc := skillManifestMeta(f.Content, name)
				if title == "" {
					title = strings.TrimSpace(fmTitle)
				}
				if desc == "" {
					desc = strings.TrimSpace(fmDesc)
				}
				break
			}
		}
	}
	if title == "" {
		title = name
	}
	return effectiveSkill{
		SkillID:     skillID,
		Name:        name,
		Title:       title,
		Description: desc,
		Path:        skillPath,
		FilesJSON:   filesJSON,
	}
}

func (h *handler) effectiveSkillsForTarget(ctx context.Context, tenant, spaceID, agentID string) ([]effectiveSkill, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID != "" {
		if a, err := h.store.GetAgent(ctx, tenant, agentID); err == nil {
			agentID = a.ID
			if spaceID == "" {
				spaceID = a.SpaceID
			}
		}
	}

	spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, tenant, "skill", "space", spaceID)
	var agentOverrides map[string]bool
	if agentID != "" {
		agentOverrides, _ = h.loadScopedPluginOverrides(ctx, tenant, "skill", "agent", agentID)
	}

	type joinedRow struct {
		SkillID     string `gorm:"column:skill_id"`
		Name        string `gorm:"column:name"`
		Enabled     bool   `gorm:"column:enabled"`
		Path        string `gorm:"column:path"`
		FilesJSON   string `gorm:"column:files_json"`
		Title       string `gorm:"column:title"`
		Description string `gorm:"column:description"`
	}

	byName := map[string]effectiveSkill{}
	tenantGoverned := map[string]bool{}

	var tenantRows []joinedRow
	if err := h.deps.Gorm.WithContext(ctx).
		Table("tenant_skills AS i").
		Select("i.skill_id AS skill_id, i.name AS name, i.enabled AS enabled, i.files_json AS files_json, COALESCE(s.title,'') AS title, COALESCE(s.description,'') AS description").
		Joins("LEFT JOIN skills s ON s.id = i.skill_id AND s.tenant_id = i.tenant_id").
		Where("i.tenant_id = ? AND i.status = 'installed'", tenant).
		Order("i.name").
		Scan(&tenantRows).Error; err != nil {
		return nil, err
	}
	for _, row := range tenantRows {
		tenantGoverned[row.Name] = true
		spaceOv := true
		if ov, has := spaceOverrides[row.SkillID]; has {
			spaceOv = ov
		}
		agentOv := true
		if agentID != "" {
			if ov, has := agentOverrides[row.SkillID]; has {
				agentOv = ov
			}
		}
		if row.Enabled && spaceOv && agentOv {
			byName[row.Name] = buildEffectiveSkillRecord(row.SkillID, row.Name, row.Title, row.Description, "/skills/global/"+row.Name, row.FilesJSON)
		}
	}

	if spaceID != "" {
		var spaceRows []joinedRow
		if err := h.deps.Gorm.WithContext(ctx).
			Table("space_skills AS i").
			Select("i.skill_id AS skill_id, i.name AS name, i.enabled AS enabled, i.path AS path, i.files_json AS files_json, COALESCE(s.title,'') AS title, COALESCE(s.description,'') AS description").
			Joins("LEFT JOIN skills s ON s.id = i.skill_id AND s.tenant_id = i.tenant_id").
			Where("i.tenant_id = ? AND i.space_id = ? AND i.status = 'installed'", tenant, spaceID).
			Order("i.name").
			Scan(&spaceRows).Error; err != nil {
			return nil, err
		}
		for _, row := range spaceRows {
			if tenantGoverned[row.Name] {
				continue
			}
			agentOv := true
			if agentID != "" {
				if ov, has := agentOverrides[row.SkillID]; has {
					agentOv = ov
				}
			}
			if row.Enabled && agentOv {
				byName[row.Name] = buildEffectiveSkillRecord(row.SkillID, row.Name, row.Title, row.Description, row.Path, row.FilesJSON)
			}
		}
	}

	if agentID != "" {
		var agentRows []joinedRow
		if err := h.deps.Gorm.WithContext(ctx).
			Table("agent_skills AS i").
			Select("i.skill_id AS skill_id, i.name AS name, i.enabled AS enabled, i.path AS path, i.files_json AS files_json, COALESCE(s.title,'') AS title, COALESCE(s.description,'') AS description").
			Joins("LEFT JOIN skills s ON s.id = i.skill_id AND s.tenant_id = i.tenant_id").
			Where("i.tenant_id = ? AND i.agent_id = ? AND i.status = 'installed'", tenant, agentID).
			Order("i.name").
			Scan(&agentRows).Error; err != nil {
			return nil, err
		}
		for _, row := range agentRows {
			if row.Enabled {
				byName[row.Name] = buildEffectiveSkillRecord(row.SkillID, row.Name, row.Title, row.Description, row.Path, row.FilesJSON)
			} else {
				delete(byName, row.Name)
			}
		}
	}

	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]effectiveSkill, 0, len(names))
	for _, name := range names {
		out = append(out, byName[name])
	}
	return out, nil
}

// --- Unified Three-Tier MCP Helpers & Endpoints ---

func mcpInstallScopeOfConfig(raw json.RawMessage) string {
	var cfg struct {
		InstallScope string `json:"installScope"`
		OwnerAgentID string `json:"ownerAgentId"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &cfg) == nil {
		switch strings.TrimSpace(cfg.InstallScope) {
		case "tenant":
			return "tenant"
		case "agent":
			return "agent"
		case "space":
			return "space"
		}
		if strings.TrimSpace(cfg.OwnerAgentID) != "" {
			return "agent"
		}
	}
	return ""
}

func mcpInstallScope(raw json.RawMessage, agentID *string) string {
	return canonicalMCPInstallScope("", raw, agentID, nil)
}

func mcpOwnerAgentID(raw json.RawMessage, agentID *string) string {
	return canonicalMCPOwnerAgentID(nil, raw, agentID)
}

func canonicalMCPInstallScope(colScope string, raw json.RawMessage, agentID *string, ownerAgentCol *string) string {
	switch strings.TrimSpace(colScope) {
	case "tenant":
		return "tenant"
	case "agent":
		return "agent"
	}
	if cfgScope := mcpInstallScopeOfConfig(raw); cfgScope == "tenant" || cfgScope == "agent" {
		return cfgScope
	}
	if (ownerAgentCol != nil && strings.TrimSpace(*ownerAgentCol) != "") ||
		(agentID != nil && strings.TrimSpace(*agentID) != "") {
		return "agent"
	}
	return "space"
}

func canonicalMCPOwnerAgentID(ownerAgentCol *string, raw json.RawMessage, agentID *string) string {
	if ownerAgentCol != nil && strings.TrimSpace(*ownerAgentCol) != "" {
		return strings.TrimSpace(*ownerAgentCol)
	}
	var cfg struct {
		OwnerAgentID string `json:"ownerAgentId"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &cfg) == nil && strings.TrimSpace(cfg.OwnerAgentID) != "" {
		return strings.TrimSpace(cfg.OwnerAgentID)
	}
	if agentID != nil && strings.TrimSpace(*agentID) != "" {
		return strings.TrimSpace(*agentID)
	}
	return ""
}

func canonicalMCPOwnerSpaceID(ownerSpaceCol *string, raw json.RawMessage) string {
	if ownerSpaceCol != nil && strings.TrimSpace(*ownerSpaceCol) != "" {
		return strings.TrimSpace(*ownerSpaceCol)
	}
	var cfg struct {
		OwnerSpaceID string `json:"ownerSpaceId"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &cfg) == nil && strings.TrimSpace(cfg.OwnerSpaceID) != "" {
		return strings.TrimSpace(cfg.OwnerSpaceID)
	}
	return ""
}

func mcpTransportKind(raw json.RawMessage) string {
	var cfg struct {
		Command string `json:"command"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &cfg) == nil && strings.TrimSpace(cfg.Command) != "" {
		return "stdio"
	}
	return "http"
}

func ptrStrValue(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func (h *handler) reconcileMCPScopeColumns(ctx context.Context, tenantID string) {
	type mcpRow struct {
		ID           string  `gorm:"column:id"`
		TenantID     string  `gorm:"column:tenant_id"`
		AgentID      *string `gorm:"column:agent_id"`
		InstallScope string  `gorm:"column:install_scope"`
		OwnerSpaceID *string `gorm:"column:owner_space_id"`
		OwnerAgentID *string `gorm:"column:owner_agent_id"`
		ConfigJSON   string  `gorm:"column:config_json"`
	}
	var rows []mcpRow
	q := h.deps.Gorm.WithContext(ctx).Table("component_instances").
		Select("id, tenant_id, agent_id, install_scope, owner_space_id, owner_agent_id, config_json").
		Where("component_type = 'mcp'")
	if strings.TrimSpace(tenantID) != "" {
		q = q.Where("tenant_id = ?", tenantID)
	}
	if err := q.Find(&rows).Error; err != nil || len(rows) == 0 {
		return
	}

	for _, row := range rows {
		rawCfg := json.RawMessage(row.ConfigJSON)
		cfgExplicitScope := mcpInstallScopeOfConfig(rawCfg)
		scope := canonicalMCPInstallScope(row.InstallScope, rawCfg, row.AgentID, row.OwnerAgentID)
		ownerAgent := canonicalMCPOwnerAgentID(row.OwnerAgentID, rawCfg, row.AgentID)
		ownerSpace := canonicalMCPOwnerSpaceID(row.OwnerSpaceID, rawCfg)

		if ownerSpace == "" && ownerAgent != "" {
			if a, err := h.store.GetAgent(ctx, row.TenantID, ownerAgent); err == nil {
				ownerSpace = a.SpaceID
			}
		}

		isStdio := mcpTransportKind(rawCfg) == "stdio"
		if scope != "agent" && (!isStdio || ownerSpace == "") {
			var boundSpaces []string
			_ = h.deps.Gorm.WithContext(ctx).Table("agent_bindings").
				Where("tenant_id = ? AND instance_id = ? AND space_id IS NOT NULL AND agent_id IS NULL", row.TenantID, row.ID).
				Order("created_at").
				Pluck("space_id", &boundSpaces).Error
			boundSpaces = uniqueStrings(boundSpaces)
			if !isStdio {
				if cfgExplicitScope == "" && row.InstallScope == "space" && len(boundSpaces) > 1 && ptrStrValue(row.OwnerSpaceID) == "" {
					scope = "tenant"
				}
				if ownerSpace == "" && len(boundSpaces) > 0 {
					ownerSpace = boundSpaces[0]
				}
			}
		}

		if row.InstallScope != scope || ptrStrValue(row.OwnerSpaceID) != ownerSpace || ptrStrValue(row.OwnerAgentID) != ownerAgent {
			updates := map[string]any{
				"install_scope":  scope,
				"owner_space_id": nullString(ownerSpace),
				"owner_agent_id": nullString(ownerAgent),
			}
			_ = h.deps.Gorm.WithContext(ctx).Table("component_instances").
				Where("tenant_id = ? AND id = ?", row.TenantID, row.ID).
				Updates(updates).Error
		}
	}
}

func isMCPDisabledByOverrides(spaceOverrides, agentOverrides map[string]bool, instanceID string, isAgentOwned bool) bool {
	if !isAgentOwned {
		if ov, has := spaceOverrides[instanceID]; has && !ov {
			return true
		}
	}
	if ov, has := agentOverrides[instanceID]; has && !ov {
		return true
	}
	return false
}

type scopedMCPInstanceRow struct {
	ID           string  `gorm:"column:id"`
	AgentID      *string `gorm:"column:agent_id"`
	InstallScope string  `gorm:"column:install_scope"`
	OwnerSpaceID *string `gorm:"column:owner_space_id"`
	OwnerAgentID *string `gorm:"column:owner_agent_id"`
	Type         string  `gorm:"column:component_type"`
	Ref          string  `gorm:"column:component_ref"`
	Name         string  `gorm:"column:name"`
	Config       string  `gorm:"column:config_json"`
	Status       string  `gorm:"column:status"`
	LastError    *string `gorm:"column:last_error"`
	CreatedAt    string  `gorm:"column:created_at"`
	UpdatedAt    string  `gorm:"column:updated_at"`
}

func (c scopedMCPInstanceRow) instance() Instance {
	return Instance{
		ID:           c.ID,
		AgentID:      c.AgentID,
		InstallScope: c.InstallScope,
		OwnerSpaceID: c.OwnerSpaceID,
		OwnerAgentID: c.OwnerAgentID,
		Type:         c.Type,
		Ref:          c.Ref,
		Name:         c.Name,
		Config:       json.RawMessage(c.Config),
		Status:       c.Status,
		LastError:    c.LastError,
		CreatedAt:    c.CreatedAt,
		UpdatedAt:    c.UpdatedAt,
	}
}

const scopedMCPInstanceSelect = "id,agent_id,install_scope,owner_space_id,owner_agent_id,component_type,component_ref,name,config_json,status,last_error,created_at,updated_at"

func mcpStatusActive(status string) bool {
	return status == "running" || status == "ready"
}

func mcpInstanceHealthy(inst Instance) bool {
	if !mcpStatusActive(inst.Status) {
		return false
	}
	if inst.LastError != nil && strings.TrimSpace(*inst.LastError) != "" {
		return false
	}
	return true
}

func (h *handler) resolveSpaceEffectiveMCPDTOs(ctx context.Context, tenantID, spaceID string) ([]map[string]any, error) {
	h.reconcileMCPScopeColumns(ctx, tenantID)

	var allRows []scopedMCPInstanceRow
	if err := h.deps.Gorm.WithContext(ctx).Table("component_instances").
		Select(scopedMCPInstanceSelect).
		Where("tenant_id = ? AND component_type = 'mcp'", tenantID).
		Order("name, id").
		Find(&allRows).Error; err != nil {
		return nil, err
	}

	var boundIDs []string
	if err := h.deps.Gorm.WithContext(ctx).Table("agent_bindings").
		Where("tenant_id = ? AND space_id = ? AND agent_id IS NULL", tenantID, spaceID).
		Pluck("instance_id", &boundIDs).Error; err != nil {
		return nil, err
	}
	boundSet := make(map[string]bool, len(boundIDs))
	for _, id := range boundIDs {
		boundSet[id] = true
	}

	spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, tenantID, "mcp", "space", spaceID)

	out := []map[string]any{}
	for _, row := range allRows {
		inst := row.instance()
		scope := canonicalMCPInstallScope(inst.InstallScope, inst.Config, inst.AgentID, inst.OwnerAgentID)
		if scope == "agent" {
			continue
		}
		ownerSpace := canonicalMCPOwnerSpaceID(inst.OwnerSpaceID, inst.Config)
		if scope != "tenant" && ownerSpace != spaceID && !boundSet[inst.ID] {
			continue
		}
		dto := h.instanceDTO(ctx, tenantID, inst, false)
		overrideAllowed := true
		if ov, has := spaceOverrides[inst.ID]; has {
			overrideAllowed = ov
		}
		effectiveBound := boundSet[inst.ID] && overrideAllowed
		effectiveEnabled := effectiveBound && mcpInstanceHealthy(inst)
		dto["bound"] = effectiveBound
		dto["spaceEnabled"] = effectiveEnabled
		dto["enabled"] = effectiveEnabled
		out = append(out, dto)
	}
	return out, nil
}

func (h *handler) listTenantMCPInstances(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if (p.APIKey || p.OAuth) && (p.SpaceID != "" || p.AgentID != "") {
		statusErr(w, ErrNotFound)
		return
	}
	h.reconcileMCPScopeColumns(r.Context(), p.TenantID)

	var rows []scopedMCPInstanceRow
	if err := h.deps.Gorm.WithContext(r.Context()).Table("component_instances").
		Select(scopedMCPInstanceSelect).
		Where("tenant_id = ? AND component_type = 'mcp'", p.TenantID).
		Order("name, id").
		Find(&rows).Error; err != nil {
		statusErr(w, err)
		return
	}

	includeAll := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("scope")), "all")
	out := []map[string]any{}
	for _, row := range rows {
		inst := row.instance()
		scope := canonicalMCPInstallScope(inst.InstallScope, inst.Config, inst.AgentID, inst.OwnerAgentID)
		if !includeAll && scope != "tenant" {
			continue
		}
		dto := h.instanceDTO(r.Context(), p.TenantID, inst, false)
		dto["enabled"] = mcpInstanceHealthy(inst)
		out = append(out, dto)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"instances": out})
}

func (h *handler) listSpaceMCP(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	spaceID := strings.TrimSpace(chi.URLParam(r, "spaceId"))
	if _, err := h.store.GetSpace(r.Context(), p.TenantID, spaceID); err != nil {
		statusErr(w, err)
		return
	}
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, spaceID, ""); err != nil {
		statusErr(w, ErrNotFound)
		return
	}
	includeInherited := r.URL.Query().Get("includeInherited") == "1"
	all, err := h.resolveSpaceEffectiveMCPDTOs(r.Context(), p.TenantID, spaceID)
	if err != nil {
		statusErr(w, err)
		return
	}
	out := all
	if !includeInherited {
		out = make([]map[string]any, 0, len(all))
		for _, dto := range all {
			if dto["installScope"] == "space" {
				out = append(out, dto)
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"spaceId": spaceID, "instances": out})
}

func (h *handler) patchSpaceMCP(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	spaceID := strings.TrimSpace(chi.URLParam(r, "spaceId"))
	instanceID := strings.TrimSpace(chi.URLParam(r, "instanceId"))
	if _, err := h.store.GetSpace(r.Context(), p.TenantID, spaceID); err != nil {
		statusErr(w, err)
		return
	}
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, spaceID, ""); err != nil {
		statusErr(w, ErrNotFound)
		return
	}
	var b struct {
		Enabled *bool `json:"enabled"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.Enabled == nil {
		httpx.Error(w, http.StatusBadRequest, "enabled is required")
		return
	}

	ctx := r.Context()
	h.reconcileMCPScopeColumns(ctx, p.TenantID)
	inst, err := h.getInstance(ctx, p.TenantID, instanceID)
	if err != nil || inst.Type != "mcp" {
		statusErr(w, ErrNotFound)
		return
	}
	scope := canonicalMCPInstallScope(inst.InstallScope, inst.Config, inst.AgentID, inst.OwnerAgentID)
	if scope == "agent" {
		statusErr(w, ErrNotFound)
		return
	}
	ownerSpace := canonicalMCPOwnerSpaceID(inst.OwnerSpaceID, inst.Config)

	if *b.Enabled {
		if err := h.ValidateMCPBinding(ctx, p.TenantID, spaceID, instanceID); err != nil {
			statusErr(w, err)
			return
		}
	} else {
		var boundCount int64
		_ = h.deps.Gorm.WithContext(ctx).Table("agent_bindings").
			Where("tenant_id = ? AND space_id = ? AND instance_id = ? AND agent_id IS NULL", p.TenantID, spaceID, instanceID).
			Count(&boundCount).Error
		if scope != "tenant" && ownerSpace != spaceID && boundCount == 0 {
			statusErr(w, ErrNotFound)
			return
		}
		if ownerSpace == "" && boundCount > 0 {
			_ = h.deps.Gorm.WithContext(ctx).Table("component_instances").
				Where("tenant_id = ? AND id = ? AND owner_space_id IS NULL", p.TenantID, instanceID).
				Update("owner_space_id", spaceID).Error
		}
	}

	if err := h.upsertScopedPluginOverride(ctx, p.TenantID, "mcp", instanceID, "space", spaceID, *b.Enabled); err != nil {
		statusErr(w, err)
		return
	}
	if *b.Enabled {
		if _, err := h.upsertSpaceBinding(ctx, p.TenantID, spaceID, instanceID); err != nil {
			statusErr(w, err)
			return
		}
	} else {
		if err := h.deps.Gorm.WithContext(ctx).Table("agent_bindings").
			Where("tenant_id = ? AND space_id = ? AND instance_id = ? AND agent_id IS NULL", p.TenantID, spaceID, instanceID).
			Delete(nil).Error; err != nil {
			statusErr(w, err)
			return
		}
	}
	h.invalidateTenantToolCatalogs(ctx, p.TenantID)
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "bound": *b.Enabled, "enabled": *b.Enabled && mcpInstanceHealthy(inst)})
}

func (h *handler) listAgentMCP(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	agentID := strings.TrimSpace(chi.URLParam(r, "agentId"))
	agent, err := h.store.GetAgent(r.Context(), p.TenantID, agentID)
	if err != nil {
		statusErr(w, err)
		return
	}
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, agent.SpaceID, agent.ID); err != nil {
		statusErr(w, ErrNotFound)
		return
	}

	ctx := r.Context()
	includeInherited := r.URL.Query().Get("includeInherited") == "1"
	var spaceDTOs []map[string]any
	if includeInherited {
		spaceDTOs, err = h.resolveSpaceEffectiveMCPDTOs(ctx, p.TenantID, agent.SpaceID)
		if err != nil {
			statusErr(w, err)
			return
		}
	} else {
		h.reconcileMCPScopeColumns(ctx, p.TenantID)
	}
	agentOverrides, _ := h.loadScopedPluginOverrides(ctx, p.TenantID, "mcp", "agent", agent.ID)

	var agentOwnedRows []scopedMCPInstanceRow
	if err := h.deps.Gorm.WithContext(ctx).Table("component_instances").
		Select(scopedMCPInstanceSelect).
		Where("tenant_id = ? AND component_type = 'mcp' AND (owner_agent_id = ? OR agent_id = ?)", p.TenantID, agent.ID, agent.ID).
		Order("name, id").
		Find(&agentOwnedRows).Error; err != nil {
		statusErr(w, err)
		return
	}

	seen := map[string]bool{}
	out := make([]map[string]any, 0, len(spaceDTOs)+len(agentOwnedRows))
	for _, dto := range spaceDTOs {
		id, _ := dto["id"].(string)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		spaceBound, _ := dto["bound"].(bool)
		spaceEnabled, _ := dto["spaceEnabled"].(bool)
		agentDisabled := false
		if ov, has := agentOverrides[id]; has && !ov {
			agentDisabled = true
		}
		dto["spaceBound"] = spaceBound
		dto["spaceEnabled"] = spaceEnabled
		dto["agentDisabled"] = agentDisabled
		dto["enabled"] = spaceEnabled && !agentDisabled
		out = append(out, dto)
	}
	for _, row := range agentOwnedRows {
		if seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		inst := row.instance()
		dto := h.instanceDTO(ctx, p.TenantID, inst, false)
		agentDisabled := false
		if ov, has := agentOverrides[inst.ID]; has && !ov {
			agentDisabled = true
		}
		dto["installScope"] = "agent"
		dto["ownerAgentId"] = agent.ID
		dto["spaceBound"] = false
		dto["spaceEnabled"] = false
		dto["agentDisabled"] = agentDisabled
		dto["enabled"] = !agentDisabled && mcpInstanceHealthy(inst)
		out = append(out, dto)
	}

	httpx.JSON(w, http.StatusOK, map[string]any{"agentId": agent.ID, "spaceId": agent.SpaceID, "instances": out})
}

func (h *handler) patchAgentMCP(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	agentID := strings.TrimSpace(chi.URLParam(r, "agentId"))
	instanceID := strings.TrimSpace(chi.URLParam(r, "instanceId"))
	agent, err := h.store.GetAgent(r.Context(), p.TenantID, agentID)
	if err != nil {
		statusErr(w, err)
		return
	}
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, agent.SpaceID, agent.ID); err != nil {
		statusErr(w, ErrNotFound)
		return
	}
	var b struct {
		Enabled *bool `json:"enabled"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.Enabled == nil {
		httpx.Error(w, http.StatusBadRequest, "enabled is required")
		return
	}
	ctx := r.Context()
	h.reconcileMCPScopeColumns(ctx, p.TenantID)
	inst, err := h.getInstance(ctx, p.TenantID, instanceID)
	if err != nil || inst.Type != "mcp" {
		statusErr(w, ErrNotFound)
		return
	}
	scope := canonicalMCPInstallScope(inst.InstallScope, inst.Config, inst.AgentID, inst.OwnerAgentID)
	ownerAgent := canonicalMCPOwnerAgentID(inst.OwnerAgentID, inst.Config, inst.AgentID)
	ownerSpace := canonicalMCPOwnerSpaceID(inst.OwnerSpaceID, inst.Config)
	if scope == "agent" || ownerAgent != "" {
		if ownerAgent != agent.ID {
			statusErr(w, ErrNotFound)
			return
		}
	} else if scope != "tenant" && ownerSpace != agent.SpaceID {
		var count int64
		if err := h.deps.Gorm.WithContext(ctx).Table("agent_bindings").
			Where("tenant_id = ? AND space_id = ? AND instance_id = ? AND agent_id IS NULL", p.TenantID, agent.SpaceID, instanceID).
			Count(&count).Error; err != nil || count == 0 {
			statusErr(w, ErrNotFound)
			return
		}
	}
	if err := h.upsertScopedPluginOverride(ctx, p.TenantID, "mcp", instanceID, "agent", agent.ID, *b.Enabled); err != nil {
		statusErr(w, err)
		return
	}
	h.invalidateTenantToolCatalogs(ctx, p.TenantID)
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "bound": *b.Enabled, "enabled": *b.Enabled && mcpInstanceHealthy(inst)})
}

func (h *handler) bindTenantGlobalMCPsToSpace(ctx context.Context, tenantID, spaceID string) {
	if tenantID == "" || spaceID == "" {
		return
	}
	h.reconcileMCPScopeColumns(ctx, tenantID)
	var rows []struct {
		ID           string  `gorm:"column:id"`
		AgentID      *string `gorm:"column:agent_id"`
		InstallScope string  `gorm:"column:install_scope"`
		OwnerAgentID *string `gorm:"column:owner_agent_id"`
		ConfigJSON   string  `gorm:"column:config_json"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("component_instances").
		Select("id, agent_id, install_scope, owner_agent_id, config_json").
		Where("tenant_id = ? AND component_type = 'mcp'", tenantID).
		Order("created_at, id").
		Find(&rows).Error; err != nil {
		return
	}
	spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, tenantID, "mcp", "space", spaceID)
	now := runtimeTimeString(h.store.now())
	boundAny := false
	for _, row := range rows {
		if canonicalMCPInstallScope(row.InstallScope, json.RawMessage(row.ConfigJSON), row.AgentID, row.OwnerAgentID) != "tenant" {
			continue
		}
		if ov, has := spaceOverrides[row.ID]; has && !ov {
			continue
		}
		err := h.deps.Gorm.WithContext(ctx).Table("agent_bindings").
			Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "space_id"}, {Name: "instance_id"}},
				DoNothing: true,
			}).
			Create(map[string]any{
				"id":          h.store.id(),
				"tenant_id":   tenantID,
				"space_id":    spaceID,
				"agent_id":    nil,
				"instance_id": row.ID,
				"created_at":  now,
			}).Error
		if err == nil {
			boundAny = true
		}
	}
	if boundAny {
		h.invalidateTenantToolCatalogs(ctx, tenantID)
	}
}

// migrateLegacyScopedPlugins reconciles component_instances scope columns and
// adopts any pre-0038 settings blobs (skills.global, skills.agent_scopes,
// mcp.disabled) into the canonical relational tables on startup.
func (h *handler) migrateLegacyScopedPlugins(ctx context.Context) {
	h.reconcileMCPScopeColumns(ctx, "")

	type settingRow struct {
		ID       string `gorm:"column:id"`
		OwnerKey string `gorm:"column:owner_key"`
		Key      string `gorm:"column:key"`
		Value    string `gorm:"column:value"`
	}
	var rows []settingRow
	if err := h.deps.Gorm.WithContext(ctx).Table("settings").
		Where("key IN ?", []string{legacyTenantGlobalSkillsSettingKey, legacySpaceAgentSkillsSettingKey, legacyAgentDisabledMCPsSettingKey}).
		Find(&rows).Error; err != nil || len(rows) == 0 {
		return
	}

	for _, row := range rows {
		switch row.Key {
		case legacyTenantGlobalSkillsSettingKey:
			tenantID := strings.TrimPrefix(row.OwnerKey, "tenant:")
			if tenantID == "" || tenantID == row.OwnerKey {
				continue
			}
			var cfg struct {
				Skills map[string]struct {
					SkillID string `json:"skillId"`
					Name    string `json:"name"`
					Enabled bool   `json:"enabled"`
				} `json:"skills"`
			}
			if json.Unmarshal([]byte(row.Value), &cfg) != nil {
				continue
			}
			for key, entry := range cfg.Skills {
				sid := entry.SkillID
				if sid == "" {
					sid = key
				}
				var m models.Skill
				err := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND (id = ? OR name = ?)", tenantID, sid, entry.Name).Take(&m).Error
				if err != nil {
					continue
				}
				skill := skillFromModel(m)
				if _, files, _, uErr := h.upsertTenantSkillSnapshot(ctx, tenantID, skill, entry.Enabled, nil); uErr == nil {
					_, _ = h.stageTenantSkillToAllSpaces(ctx, tenantID, skill.Name, files, false)
				}
			}
			_ = h.deps.Gorm.WithContext(ctx).Table("settings").Where("id = ?", row.ID).Delete(nil).Error

		case legacySpaceAgentSkillsSettingKey:
			spaceID := strings.TrimPrefix(row.OwnerKey, "space:")
			if spaceID == "" || spaceID == row.OwnerKey {
				continue
			}
			var sp models.Space
			if h.deps.Gorm.WithContext(ctx).Where("id = ?", spaceID).Take(&sp).Error != nil {
				continue
			}
			var cfg struct {
				AgentOnly      map[string]map[string]bool `json:"agentOnly"`
				AgentOverrides map[string]map[string]bool `json:"agentOverrides"`
			}
			if json.Unmarshal([]byte(row.Value), &cfg) != nil {
				continue
			}
			for skillID, agentsMap := range cfg.AgentOnly {
				var m models.Skill
				if h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND id = ?", sp.TenantID, skillID).Take(&m).Error != nil {
					continue
				}
				skill := skillFromModel(m)
				for agentID, enabled := range agentsMap {
					if agent, err := h.store.GetAgent(ctx, sp.TenantID, agentID); err == nil {
						_, _ = h.installAgentSnapshot(ctx, sp.TenantID, agent, skill, enabled, nil)
					}
				}
				var sRow spaceSkill
				if h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND space_id = ? AND skill_id = ?", sp.TenantID, spaceID, skillID).Take(&sRow).Error == nil {
					_ = h.replaceSpaceSnapshot(ctx, sRow, nil, nil, true)
				}
			}
			for agentID, overrides := range cfg.AgentOverrides {
				if _, err := h.store.GetAgent(ctx, sp.TenantID, agentID); err != nil {
					continue
				}
				for skillID, enabled := range overrides {
					_ = h.upsertScopedPluginOverride(ctx, sp.TenantID, "skill", skillID, "agent", agentID, enabled)
				}
			}
			_ = h.deps.Gorm.WithContext(ctx).Table("settings").Where("id = ?", row.ID).Delete(nil).Error

		case legacyAgentDisabledMCPsSettingKey:
			agentID := strings.TrimPrefix(row.OwnerKey, "agent:")
			if agentID == "" || agentID == row.OwnerKey {
				continue
			}
			var ag models.Agent
			if h.deps.Gorm.WithContext(ctx).Where("id = ?", agentID).Take(&ag).Error != nil {
				continue
			}
			var cfg struct {
				DisabledIDs []string `json:"disabledIds"`
			}
			if json.Unmarshal([]byte(row.Value), &cfg) != nil {
				continue
			}
			for _, instID := range cfg.DisabledIDs {
				if trimmed := strings.TrimSpace(instID); trimmed != "" {
					_ = h.upsertScopedPluginOverride(ctx, ag.TenantID, "mcp", trimmed, "agent", agentID, false)
				}
			}
			_ = h.deps.Gorm.WithContext(ctx).Table("settings").Where("id = ?", row.ID).Delete(nil).Error
		}
	}
}

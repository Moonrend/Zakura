// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func validateSkillFiles(files []skillFile) (int64, error) {
	_, size, err := normalizeSkillFiles(files)
	return size, err
}

type skillInstallBody struct {
	SpaceID       string          `json:"spaceId"`
	AgentID       string          `json:"agentId"`
	Scope         string          `json:"scope"`
	Source        json.RawMessage `json:"source"`
	SkillID       string          `json:"skillId"`
	Names         []string        `json:"names"`
	WorkspacePath string          `json:"workspacePath"`
	Name          string          `json:"name"`
	Title         string          `json:"title"`
	Description   string          `json:"description"`
	Version       *string         `json:"version"`
	Homepage      *string         `json:"homepage"`
	License       *string         `json:"license"`
	Files         []skillFile     `json:"files"`
	AutoUpdate    *bool           `json:"autoUpdate"`
	Enabled       *bool           `json:"enabled"`
}

func (h *handler) installSkill(w http.ResponseWriter, r *http.Request) {
	routeAgent := strings.TrimSpace(chi.URLParam(r, "agentId"))
	if routeAgent != "" {
		agent, ok := h.authorizeSkillAgent(w, r)
		if !ok {
			return
		}
		var b skillInstallBody
		if httpx.DecodeJSON(r, &b) != nil {
			httpx.Error(w, 400, "invalid JSON")
			return
		}
		if bodyAgent := strings.TrimSpace(b.AgentID); bodyAgent != "" && bodyAgent != agent.ID && bodyAgent != routeAgent {
			httpx.Error(w, 400, "conflicting agentId")
			return
		}
		if bodySpace := strings.TrimSpace(b.SpaceID); bodySpace != "" && bodySpace != agent.SpaceID {
			httpx.Error(w, 400, "conflicting spaceId")
			return
		}
		if scope := strings.TrimSpace(b.Scope); scope != "" && scope != "agent" {
			httpx.Error(w, 400, "conflicting scope")
			return
		}
		h.performAgentSkillInstall(w, r, agent, b)
		return
	}
	routeSpace := chi.URLParam(r, "spaceId")
	if routeSpace != "" {
		if _, ok := h.authorizeSkillSpace(w, r); !ok {
			return
		}
	}
	var b skillInstallBody
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	space := routeSpace
	bodySpace := strings.TrimSpace(b.SpaceID)
	if space != "" && bodySpace != "" && bodySpace != space {
		httpx.Error(w, 400, "conflicting spaceId")
		return
	}
	if space == "" {
		space = bodySpace
	}
	p := principal(r)
	if strings.TrimSpace(b.Scope) == "agent" {
		targetAgentID := strings.TrimSpace(b.AgentID)
		if targetAgentID == "" && p.AgentID != "" {
			targetAgentID = p.AgentID
		}
		if targetAgentID == "" {
			if p.APIKey && (p.SpaceID != "" || p.AgentID != "") {
				httpx.Error(w, 404, "Not found")
				return
			}
			httpx.Error(w, 400, "agentId is required")
			return
		}
		agent, err := h.store.GetAgent(r.Context(), p.TenantID, targetAgentID)
		if err != nil {
			skillHTTPError(w, err)
			return
		}
		if space != "" && space != agent.SpaceID {
			httpx.Error(w, 400, "conflicting spaceId")
			return
		}
		if err := httpx.AuthorizeResource(r.Context(), h.deps, p, agent.SpaceID, agent.ID); err != nil {
			skillHTTPError(w, err)
			return
		}
		h.performAgentSkillInstall(w, r, agent, b)
		return
	}
	if routeSpace == "" && space == "" && strings.TrimSpace(b.Scope) == "tenant" {
		if p.APIKey && (p.SpaceID != "" || p.AgentID != "") {
			httpx.Error(w, 404, "Not found")
			return
		}
		h.performTenantSkillInstall(w, r, b)
		return
	}
	if space == "" {
		if p.APIKey && (p.SpaceID != "" || p.AgentID != "") {
			httpx.Error(w, 404, "Not found")
			return
		}
		httpx.Error(w, 400, "spaceId is required")
		return
	}
	if routeSpace == "" {
		if err := httpx.AuthorizeResource(r.Context(), h.deps, p, space, ""); err != nil {
			skillHTTPError(w, err)
			return
		}
	}
	if _, err := h.store.GetSpace(r.Context(), p.TenantID, space); err != nil {
		skillHTTPError(w, err)
		return
	}
	h.performSkillInstall(w, r, space, b)
}

func (h *handler) resolveInstallSkills(w http.ResponseWriter, r *http.Request, b skillInstallBody) ([]Skill, []string, bool) {
	ctx := r.Context()
	tenant := principal(r).TenantID
	skills := []Skill{}
	warnings := []string{}
	if b.SkillID != "" {
		skill, err := h.skillByID(r, b.SkillID)
		if err != nil {
			skillHTTPError(w, err)
			return nil, nil, false
		}
		skills = append(skills, skill)
	} else if len(b.Source) > 0 && string(b.Source) != "null" {
		var input string
		if err := json.Unmarshal(b.Source, &input); err != nil {
			if yes, id := builtinSourceRef(b.Source); yes {
				input = "builtin:" + id
			} else {
				httpx.Error(w, 400, "source must be an installation string")
				return nil, nil, false
			}
		}
		src, packages, notes, err := h.resolveSkillPackages(ctx, tenant, input)
		if err != nil {
			skillHTTPError(w, err)
			return nil, nil, false
		}
		warnings = append(warnings, notes...)
		if len(b.Names) > 0 {
			selected := []skillCachedPackage{}
			for _, pkg := range packages {
				if listContains(b.Names, pkg.Name) {
					selected = append(selected, pkg)
				}
			}
			if len(selected) != len(b.Names) {
				httpx.Error(w, 400, "selected skill not found in source")
				return nil, nil, false
			}
			packages = selected
		}
		if len(packages) == 0 {
			httpx.Error(w, 404, "source contains no skills")
			return nil, nil, false
		}
		if src.Kind == "builtin" {
			h.syncBuiltinSkills(ctx, tenant)
			for _, pkg := range packages {
				var m models.Skill
				if err := h.deps.Gorm.WithContext(ctx).Where("tenant_id=? AND name=? AND builtin=true", tenant, pkg.Name).Take(&m).Error; err != nil {
					skillHTTPError(w, err)
					return nil, nil, false
				}
				skills = append(skills, skillFromModel(m))
			}
		} else {
			key := repoKeyOfSource(src)
			source := skillSourceJSON(src)
			// Validate every conflict before registering or materializing any selection.
			for _, pkg := range packages {
				var old models.Skill
				err := h.deps.Gorm.WithContext(ctx).Where("tenant_id=? AND name=?", tenant, pkg.Name).Take(&old).Error
				if err == nil && !skillSourceMatches(old.SourceJSON, string(source)) {
					skillHTTPError(w, errSkillConflict)
					return nil, nil, false
				}
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					skillHTTPError(w, err)
					return nil, nil, false
				}
			}
			for _, pkg := range packages {
				skill, err := h.registerSkillPackage(ctx, tenant, pkg, source, &key)
				if err != nil {
					skillHTTPError(w, err)
					return nil, nil, false
				}
				skill.Files, _ = json.Marshal(pkg.Files)
				if pkg.Version != "" {
					version := pkg.Version
					skill.Version = &version
				}
				skills = append(skills, skill)
			}
		}
	} else if len(b.Files) > 0 {
		version := ""
		if b.Version != nil {
			version = *b.Version
		}
		source := json.RawMessage(`{"kind":"upload"}`)
		skill, err := h.registerSkillPackage(ctx, tenant, skillCachedPackage{Name: slugify(b.Name), Title: b.Title, Description: b.Description, Version: version, Files: b.Files, Homepage: b.Homepage, License: b.License}, source, nil)
		if err != nil {
			skillHTTPError(w, err)
			return nil, nil, false
		}
		skills = append(skills, skill)
	} else if len(b.Names) > 0 || b.Name != "" {
		names := b.Names
		if len(names) == 0 {
			names = []string{b.Name}
		}
		for _, name := range names {
			var m models.Skill
			if err := h.deps.Gorm.WithContext(ctx).Where("tenant_id=? AND name=?", tenant, slugify(name)).Take(&m).Error; err != nil {
				skillHTTPError(w, err)
				return nil, nil, false
			}
			skills = append(skills, skillFromModel(m))
		}
	} else {
		httpx.Error(w, 400, "source, skillId or workspacePath required")
		return nil, nil, false
	}
	return skills, warnings, true
}

func (h *handler) performTenantSkillInstall(w http.ResponseWriter, r *http.Request, b skillInstallBody) {
	ctx := r.Context()
	tenant := principal(r).TenantID
	if strings.TrimSpace(b.WorkspacePath) != "" {
		httpx.Error(w, 400, "workspacePath requires a specific spaceId")
		return
	}
	skills, warnings, ok := h.resolveInstallSkills(w, r, b)
	if !ok {
		return
	}
	enabled := true
	if b.Enabled != nil {
		enabled = *b.Enabled
	}
	now := runtimeTimeString(h.store.now())
	installs := []map[string]any{}
	for i := range skills {
		if b.AutoUpdate != nil {
			_ = h.deps.Gorm.WithContext(ctx).Model(&models.Skill{}).Where("tenant_id = ? AND id = ?", tenant, skills[i].ID).Updates(map[string]any{"auto_update": *b.AutoUpdate, "updated_at": now}).Error
			skills[i].AutoUpdate = *b.AutoUpdate
		}
		row, files, wasExisting, err := h.upsertTenantSkillSnapshot(ctx, tenant, skills[i], enabled, b.AutoUpdate)
		if err != nil {
			skillHTTPError(w, err)
			return
		}
		if !wasExisting {
			h.deleteScopedPluginOverrides(ctx, tenant, "skill", row.SkillID, "space")
		}
		stagedSpaces, spaceWarnings := h.stageTenantSkillToAllSpaces(ctx, tenant, row.Name, files, false)
		warnings = append(warnings, spaceWarnings...)
		if len(stagedSpaces) == 0 {
			installs = append(installs, map[string]any{
				"id":           row.ID,
				"skillId":      row.SkillID,
				"name":         row.Name,
				"enabled":      row.Enabled,
				"path":         "/skills/global/" + row.Name,
				"version":      row.Version,
				"status":       row.Status,
				"error":        row.Error,
				"installScope": "tenant",
			})
		} else {
			for _, item := range stagedSpaces {
				installs = append(installs, map[string]any{
					"id":           row.ID,
					"spaceId":      item["spaceId"],
					"skillId":      row.SkillID,
					"name":         row.Name,
					"enabled":      row.Enabled,
					"path":         "/skills/global/" + row.Name,
					"version":      row.Version,
					"status":       row.Status,
					"error":        row.Error,
					"installScope": "tenant",
				})
			}
		}
	}
	h.enrichSkillRepoState(ctx, skills)
	tenantRows, _ := h.loadTenantSkills(ctx, tenant)
	installedSkills := make([]map[string]any, 0, len(skills))
	for _, s := range skills {
		installedSkills = append(installedSkills, tenantCatalogSkillDTO(s, tenantRows))
	}
	httpx.JSON(w, 201, map[string]any{"skills": installedSkills, "installs": installs, "warnings": warnings, "installScope": "tenant"})
}

func (h *handler) performAgentSkillInstall(w http.ResponseWriter, r *http.Request, agent Agent, b skillInstallBody) {
	ctx := r.Context()
	tenant := principal(r).TenantID
	if strings.TrimSpace(b.WorkspacePath) != "" {
		httpx.Error(w, 400, "workspacePath cannot be installed at Agent scope")
		return
	}
	skills, warnings, ok := h.resolveInstallSkills(w, r, b)
	if !ok {
		return
	}
	enabled := true
	if b.Enabled != nil {
		enabled = *b.Enabled
	}
	installed := make([]agentSkill, 0, len(skills))
	completed := []map[string]any{}
	failInstall := func(err error) {
		if len(completed) == 0 {
			skillHTTPError(w, err)
			return
		}
		code := 400
		if errors.Is(err, errSkillConflict) {
			code = 409
		}
		httpx.JSON(w, code, map[string]any{"error": err.Error(), "partial": true, "installed": completed, "warnings": warnings})
	}
	now := runtimeTimeString(h.store.now())
	for _, skill := range skills {
		if b.SkillID != "" {
			existing, e := h.agentSkillRecord(ctx, tenant, agent.ID, skill.ID)
			if e == nil {
				if existing.Status != "installed" {
					failInstall(errSkillConflict)
					return
				}
				updates := map[string]any{}
				if b.Enabled != nil && existing.Enabled != enabled {
					updates["enabled"] = enabled
					existing.Enabled = enabled
				}
				if b.AutoUpdate != nil && existing.AutoUpdate != *b.AutoUpdate {
					updates["auto_update"] = *b.AutoUpdate
					existing.AutoUpdate = *b.AutoUpdate
				}
				if len(updates) > 0 {
					updates["updated_at"] = now
					if uErr := h.deps.Gorm.WithContext(ctx).Model(&agentSkill{}).Where("id = ?", existing.ID).Updates(updates).Error; uErr != nil {
						failInstall(uErr)
						return
					}
				}
				installed = append(installed, existing)
				completed = append(completed, map[string]any{"spaceId": agent.SpaceID, "agentId": agent.ID, "skillId": skill.ID, "name": skill.Name})
				continue
			}
			if !errors.Is(e, gorm.ErrRecordNotFound) {
				failInstall(e)
				return
			}
		}
		row, err := h.installAgentSnapshot(ctx, tenant, agent, skill, enabled, b.AutoUpdate)
		if err != nil {
			failInstall(err)
			return
		}
		installed = append(installed, row)
		completed = append(completed, map[string]any{"spaceId": agent.SpaceID, "agentId": agent.ID, "skillId": skill.ID, "name": skill.Name})
	}
	h.enrichSkillRepoState(ctx, skills)
	installedSkills := make([]map[string]any, 0, len(skills))
	for _, s := range skills {
		dto := object(s)
		dto["installScope"] = "agent"
		dto["ownerAgentId"] = agent.ID
		dto["agentId"] = agent.ID
		dto["enabled"] = enabled
		dto["globalInstalled"] = false
		dto["path"] = agentBaseSkillDir(agent.ID) + "/" + s.Name
		installedSkills = append(installedSkills, dto)
	}
	installs := make([]map[string]any, 0, len(installed))
	for _, row := range installed {
		installs = append(installs, map[string]any{
			"id":           row.ID,
			"spaceId":      row.SpaceID,
			"agentId":      agent.ID,
			"ownerAgentId": agent.ID,
			"skillId":      row.SkillID,
			"name":         row.Name,
			"enabled":      row.Enabled,
			"path":         row.Path,
			"version":      row.Version,
			"status":       row.Status,
			"error":        row.Error,
			"installScope": "agent",
		})
	}
	httpx.JSON(w, 201, map[string]any{
		"skills":       installedSkills,
		"installs":     installs,
		"warnings":     warnings,
		"installScope": "agent",
		"ownerAgentId": agent.ID,
		"agentId":      agent.ID,
		"spaceId":      agent.SpaceID,
	})
}

func (h *handler) performSkillInstall(w http.ResponseWriter, r *http.Request, space string, b skillInstallBody) {
	ctx := r.Context()
	p := principal(r)
	tenant := p.TenantID
	if b.WorkspacePath != "" {
		skill, err := h.registerWorkspaceSnapshot(ctx, tenant, space, b.WorkspacePath)
		if err != nil {
			skillHTTPError(w, err)
			return
		}
		b.SkillID = skill.ID
	}
	skills, warnings, ok := h.resolveInstallSkills(w, r, b)
	if !ok {
		return
	}

	installed := make([]spaceSkill, 0, len(skills))
	completed := []map[string]any{}
	failInstall := func(err error) {
		if len(completed) == 0 {
			skillHTTPError(w, err)
			return
		}
		code := 400
		if errors.Is(err, errSkillConflict) {
			code = 409
		}
		httpx.JSON(w, code, map[string]any{"error": err.Error(), "partial": true, "installed": completed, "warnings": warnings})
	}
	for _, skill := range skills {
		if b.SkillID != "" {
			existing, e := h.spaceSkillRecord(ctx, tenant, space, skill.ID)
			if e == nil {
				if existing.Status != "installed" {
					failInstall(errSkillConflict)
					return
				}
				installed = append(installed, existing)
				completed = append(completed, map[string]any{"spaceId": space, "skillId": skill.ID, "name": skill.Name})
				continue
			}
			if !errors.Is(e, gorm.ErrRecordNotFound) {
				failInstall(e)
				return
			}
		}
		row, err := h.installSpaceSnapshot(ctx, tenant, space, skill)
		if err != nil {
			failInstall(err)
			return
		}
		installed = append(installed, row)
		completed = append(completed, map[string]any{"spaceId": space, "skillId": skill.ID, "name": skill.Name})
	}
	if b.Enabled != nil {
		enabled := *b.Enabled
		for i, row := range installed {
			if row.Enabled != enabled {
				if err := h.deps.Gorm.WithContext(ctx).Model(&spaceSkill{}).Where("id=?", row.ID).Updates(map[string]any{"enabled": enabled, "updated_at": runtimeTimeString(h.store.now())}).Error; err != nil {
					failInstall(err)
					return
				}
				installed[i].Enabled = enabled
			}
		}
	}
	installs := make([]map[string]any, 0, len(installed))
	for _, row := range installed {
		installs = append(installs, map[string]any{
			"id":           row.ID,
			"spaceId":      row.SpaceID,
			"skillId":      row.SkillID,
			"name":         row.Name,
			"enabled":      row.Enabled,
			"path":         row.Path,
			"version":      row.Version,
			"status":       row.Status,
			"error":        row.Error,
			"installScope": "space",
		})
	}
	httpx.JSON(w, 201, map[string]any{"skills": skills, "installs": installs, "warnings": warnings, "installScope": "space"})
}

func (h *handler) resolveSkill(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorizeSkillSpace(w, r); !ok {
		return
	}
	var b struct {
		Source  string `json:"source"`
		RepoKey string `json:"repoKey"`
		Name    string `json:"name"`
		AgentID string `json:"agentId"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	if strings.TrimSpace(b.Source) == "" {
		httpx.Error(w, 400, "source required")
		return
	}
	p := principal(r)
	spaceID := strings.TrimSpace(chi.URLParam(r, "spaceId"))
	agentID := strings.TrimSpace(b.AgentID)
	if agentID != "" {
		ag, err := h.store.GetAgent(r.Context(), p.TenantID, agentID)
		if err != nil {
			skillHTTPError(w, err)
			return
		}
		if err := httpx.AuthorizeResource(r.Context(), h.deps, p, ag.SpaceID, ag.ID); err != nil {
			skillHTTPError(w, ErrNotFound)
			return
		}
		agentID = ag.ID
	}
	src, packages, warnings, err := h.resolveSkillPackages(r.Context(), p.TenantID, b.Source)
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	skills := []map[string]any{}
	for _, pkg := range packages {
		files := []map[string]any{}
		var total int
		body := ""
		for _, f := range pkg.Files {
			raw, _ := skillFileBytes(f)
			total += len(raw)
			files = append(files, map[string]any{"path": f.Path, "size": len(raw)})
			if f.Path == "SKILL.md" {
				body = skillBody(f.Content)
			}
		}
		var count int64
		if agentID != "" {
			_ = h.deps.Gorm.WithContext(r.Context()).Model(&agentSkill{}).Where("tenant_id=? AND agent_id=? AND name=? AND status='installed'", p.TenantID, agentID, pkg.Name).Count(&count).Error
		} else if spaceID != "" {
			_ = h.deps.Gorm.WithContext(r.Context()).Model(&spaceSkill{}).Where("tenant_id=? AND space_id=? AND name=? AND status='installed'", p.TenantID, spaceID, pkg.Name).Count(&count).Error
		} else {
			_ = h.deps.Gorm.WithContext(r.Context()).Model(&tenantSkill{}).Where("tenant_id=? AND name=? AND status='installed'", p.TenantID, pkg.Name).Count(&count).Error
		}
		skills = append(skills, map[string]any{"name": pkg.Name, "title": pkg.Title, "description": pkg.Description, "body": body, "files": files, "sizeBytes": total, "version": pkg.Version, "homepage": pkg.Homepage, "license": pkg.License, "installed": count > 0})
	}
	source := skillSourceJSON(src)
	httpx.JSON(w, 200, map[string]any{"source": source, "skills": skills, "warnings": warnings})
}

// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var errSkillConflict = errors.New("skill name conflicts with an existing Space installation; remove it explicitly before installing a different source or revision")
var skillSpaceLocks sync.Map

func lockSkillSpace(tenant, space string) func() {
	value, _ := skillSpaceLocks.LoadOrStore(tenant+"/"+space, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	return lock.Unlock
}

type spaceSkill struct {
	ID         string  `gorm:"column:id;primaryKey" json:"id"`
	TenantID   string  `gorm:"column:tenant_id" json:"-"`
	SpaceID    string  `gorm:"column:space_id" json:"spaceId"`
	SkillID    string  `gorm:"column:skill_id" json:"skillId"`
	Name       string  `gorm:"column:name" json:"name"`
	Enabled    bool    `gorm:"column:enabled" json:"enabled"`
	Version    *string `gorm:"column:version" json:"version"`
	Revision   string  `gorm:"column:revision" json:"revision"`
	FilesJSON  string  `gorm:"column:files_json" json:"-"`
	Path       string  `gorm:"column:path" json:"path"`
	AutoUpdate bool    `gorm:"column:auto_update" json:"autoUpdate"`
	Status     string  `gorm:"column:status" json:"status"`
	Error      *string `gorm:"column:error" json:"error"`
	CreatedAt  string  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt  string  `gorm:"column:updated_at" json:"updatedAt"`
}

func (spaceSkill) TableName() string { return "space_skills" }
func skillRevision(files []skillFile) string {
	copyFiles := append([]skillFile(nil), files...)
	sort.Slice(copyFiles, func(i, j int) bool { return copyFiles[i].Path < copyFiles[j].Path })
	hash := sha256.New()
	for _, f := range copyFiles {
		b, _ := skillFileBytes(f)
		fmt.Fprintf(hash, "%d:%s:%d:", len(f.Path), f.Path, len(b))
		_, _ = hash.Write(b)
	}
	return hex.EncodeToString(hash.Sum(nil))
}
func sameSkillVersion(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
func skillHTTPError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errSkillConflict):
		httpx.Error(w, 409, err.Error())
	case errors.Is(err, httpx.ErrResourceScope), errors.Is(err, ErrNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		httpx.Error(w, 404, "Not found")
	default:
		statusErr(w, err)
	}
}

// Scope routes use spaceId so skill IDs and Agent aliases cannot be confused.
func (h *handler) registerSpaceSkills(r chi.Router) {
	r.Get("/spaces/{spaceId}/skills", h.listSpaceSkills)
	r.Get("/spaces/{spaceId}/skills/stores", h.skillStores)
	r.Get("/spaces/{spaceId}/skills/repos", h.listSkillRepos)
	r.Get("/spaces/{spaceId}/skills/search", h.searchSkillStore)
	r.Post("/spaces/{spaceId}/skills/resolve", h.resolveSkill)
	r.Post("/spaces/{spaceId}/skills/install", gated(perm.PluginsManage, h.installSkill))
	r.Post("/spaces/{spaceId}/skills/register", gated(perm.PluginsManage, h.registerSpaceSkill))
	r.Get("/spaces/{spaceId}/skills/{skillId}", h.getSpaceSkill)
	r.Patch("/spaces/{spaceId}/skills/{skillId}", gated(perm.PluginsManage, h.patchSpaceSkill))
	r.Post("/spaces/{spaceId}/skills/{skillId}/update", gated(perm.PluginsManage, h.updateSpaceSkill))
	r.Patch("/spaces/{spaceId}/skills/{skillId}/auto-update", gated(perm.PluginsManage, h.patchSpaceSkillAutoUpdate))
	r.Delete("/spaces/{spaceId}/skills/{skillId}", gated(perm.PluginsManage, h.deleteSpaceSkill))
	r.Get("/spaces/{spaceId}/skills/{skillId}/file", h.getSpaceSkillFile)

	r.Get("/agents/{agentId}/skills", h.listAgentSkills)
	r.Post("/agents/{agentId}/skills/install", gated(perm.PluginsManage, h.installSkill))
	r.Get("/agents/{agentId}/skills/{skillId}", h.getAgentSkill)
	r.Patch("/agents/{agentId}/skills/{skillId}", gated(perm.PluginsManage, h.patchAgentSkill))
	r.Delete("/agents/{agentId}/skills/{skillId}", gated(perm.PluginsManage, h.deleteAgentSkill))
	r.Get("/agents/{agentId}/skills/{skillId}/file", h.getAgentSkillFile)
}
func (h *handler) authorizeSkillSpace(w http.ResponseWriter, r *http.Request) (string, bool) {
	space := chi.URLParam(r, "spaceId")
	if space == "" {
		p := principal(r)
		if p.IsResourceBound() {
			httpx.Error(w, 404, "Not found")
			return "", false
		}
		return "", true
	}
	if err := httpx.AuthorizeResource(r.Context(), h.deps, principal(r), space, ""); err != nil {
		skillHTTPError(w, err)
		return "", false
	}
	return space, true
}

func (h *handler) spaceSkillRecord(ctx context.Context, tenant, space, id string) (spaceSkill, error) {
	var row spaceSkill
	err := h.deps.Gorm.WithContext(ctx).Where("tenant_id=? AND space_id=? AND (skill_id=? OR id=? OR name=?)", tenant, space, id, id, id).Take(&row).Error
	return row, err
}
func (h *handler) spaceSkillDTO(ctx context.Context, row spaceSkill) (map[string]any, error) {
	if tRow, err := h.tenantSkillRecord(ctx, row.TenantID, row.SkillID); err == nil {
		spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, row.TenantID, "skill", "space", row.SpaceID)
		return h.inheritedTenantSkillSpaceDTO(ctx, tRow, row.SpaceID, spaceOverrides)
	}
	return h.spaceSkillOwnedDTO(ctx, row)
}

func (h *handler) spaceSkillOwnedDTO(ctx context.Context, row spaceSkill) (map[string]any, error) {
	dto, err := h.buildScopedSkillBaseDTO(ctx, row.TenantID, row.SkillID, row.Version, row.AutoUpdate, row.FilesJSON, row.CreatedAt, row.UpdatedAt)
	if err != nil {
		return nil, err
	}
	dto["enabled"] = row.Enabled
	dto["spaceId"] = row.SpaceID
	dto["installationId"] = row.ID
	dto["path"] = row.Path
	dto["revision"] = row.Revision
	dto["status"] = row.Status
	dto["error"] = row.Error
	dto["globalInstalled"] = false
	dto["installScope"] = "space"
	return dto, nil
}

func (h *handler) resolveSpaceSkillForRead(ctx context.Context, tenant, space, idOrName string) (dto map[string]any, filesJSON, scope string, tRow tenantSkill, sRow spaceSkill, err error) {
	spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, tenant, "skill", "space", space)
	if row, e := h.tenantSkillRecord(ctx, tenant, idOrName); e == nil {
		d, dErr := h.inheritedTenantSkillSpaceDTO(ctx, row, space, spaceOverrides)
		if dErr != nil {
			return nil, "", "", tenantSkill{}, spaceSkill{}, dErr
		}
		return d, row.FilesJSON, "tenant", row, spaceSkill{}, nil
	} else if !errors.Is(e, gorm.ErrRecordNotFound) {
		return nil, "", "", tenantSkill{}, spaceSkill{}, e
	}
	if row, e := h.spaceSkillRecord(ctx, tenant, space, idOrName); e == nil {
		d, dErr := h.spaceSkillOwnedDTO(ctx, row)
		if dErr != nil {
			return nil, "", "", tenantSkill{}, spaceSkill{}, dErr
		}
		return d, row.FilesJSON, "space", tenantSkill{}, row, nil
	} else if !errors.Is(e, gorm.ErrRecordNotFound) {
		return nil, "", "", tenantSkill{}, spaceSkill{}, e
	}
	return nil, "", "", tenantSkill{}, spaceSkill{}, ErrNotFound
}

func (h *handler) listSpaceSkills(w http.ResponseWriter, r *http.Request) {
	space, ok := h.authorizeSkillSpace(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tenant := principal(r).TenantID
	includeInherited := r.URL.Query().Get("includeInherited") == "1"

	var rows []spaceSkill
	if err := h.deps.Gorm.WithContext(ctx).Where("tenant_id=? AND space_id=?", tenant, space).Order("name").Find(&rows).Error; err != nil {
		skillHTTPError(w, err)
		return
	}

	if !includeInherited {
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			dto, err := h.spaceSkillOwnedDTO(ctx, row)
			if err != nil {
				skillHTTPError(w, err)
				return
			}
			out = append(out, dto)
		}
		httpx.JSON(w, 200, map[string]any{"skills": out, "unregistered": h.unregisteredSpaceSkills(ctx, tenant, space, rows)})
		return
	}

	tenantRows, err := h.loadTenantSkills(ctx, tenant)
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, tenant, "skill", "space", space)
	byName := map[string]map[string]any{}
	for _, tRow := range tenantRows {
		dto, err := h.inheritedTenantSkillSpaceDTO(ctx, tRow, space, spaceOverrides)
		if err != nil {
			skillHTTPError(w, err)
			return
		}
		byName[tRow.Name] = dto
	}
	for _, row := range rows {
		if _, exists := byName[row.Name]; exists {
			continue
		}
		dto, err := h.spaceSkillOwnedDTO(ctx, row)
		if err != nil {
			skillHTTPError(w, err)
			return
		}
		byName[row.Name] = dto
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
	httpx.JSON(w, 200, map[string]any{"skills": out, "unregistered": h.unregisteredSpaceSkills(ctx, tenant, space, rows)})
}
func (h *handler) getSpaceSkill(w http.ResponseWriter, r *http.Request) {
	space, ok := h.authorizeSkillSpace(w, r)
	if !ok {
		return
	}
	dto, filesJSON, _, _, _, err := h.resolveSpaceSkillForRead(r.Context(), principal(r).TenantID, space, chi.URLParam(r, "skillId"))
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	files := []skillFile{}
	_ = json.Unmarshal([]byte(filesJSON), &files)
	httpx.JSON(w, 200, map[string]any{"skill": dto, "files": files})
}

// DB row lock complements the process lock for multiple server replicas.
func lockSpaceSkillTx(tx *gorm.DB, tenant, space string) error {
	var row models.Space
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND id=?", tenant, space).Take(&row).Error
}
func (h *handler) installSpaceSnapshot(ctx context.Context, tenant, space string, skill Skill) (spaceSkill, error) {
	var files []skillFile
	if err := json.Unmarshal(skill.Files, &files); err != nil {
		return spaceSkill{}, err
	}
	files, _, err := normalizeSkillFiles(files)
	if err != nil {
		return spaceSkill{}, err
	}
	revision := skillRevision(files)
	unlock := lockSkillSpace(tenant, space)
	defer unlock()
	// Acquire before opening the workspace or taking the snapshot transaction's
	// Space row lock. stageSkill reuses this context without another DB claim.
	ctx, finishWrite, err := h.claimSharedWorkspaceWrite(ctx, tenant, space)
	if err != nil {
		return spaceSkill{}, err
	}
	defer finishWrite(nil)
	var result spaceSkill
	workspace, err := h.skillWorkspace(ctx, tenant, space)
	if err != nil {
		return result, err
	}
	defer workspace.close()
	ctx = context.WithValue(ctx, skillWorkspaceKey{}, workspace)
	var pending func(bool) error
	err = h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSpaceSkillTx(tx, tenant, space); err != nil {
			return err
		}
		var old spaceSkill
		err := tx.Where("tenant_id=? AND space_id=? AND name=?", tenant, space, skill.Name).Take(&old).Error
		if err == nil {
			if old.Status != "installed" || old.SkillID != skill.ID || old.Revision != revision {
				return errSkillConflict
			}
			result = old
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		finish, err := h.stageSkill(ctx, tenant, space, skill.Name, files, false, false)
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
		result = spaceSkill{ID: h.store.id(), TenantID: tenant, SpaceID: space, SkillID: skill.ID, Name: skill.Name, Enabled: true, Version: skill.Version, Revision: revision, FilesJSON: string(raw), Path: "/skills/" + skill.Name, AutoUpdate: skill.AutoUpdate, Status: "installed", CreatedAt: now, UpdatedAt: now}
		if err = tx.Create(&result).Error; err != nil {
			return err
		}
		committed = true
		// Finalization is deferred until the transaction itself commits below.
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

func (h *handler) replaceSpaceSnapshot(ctx context.Context, row spaceSkill, files []skillFile, version *string, remove bool) error {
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
	var finish func(bool) error
	err = h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSpaceSkillTx(tx, row.TenantID, row.SpaceID); err != nil {
			return err
		}
		var current spaceSkill
		if err := tx.Where("id=? AND revision=?", row.ID, row.Revision).Take(&current).Error; err != nil {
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
		finish, e = h.stageSkill(ctx, row.TenantID, row.SpaceID, row.Name, normalized, true, remove)
		if e != nil {
			return e
		}
		if remove {
			return tx.Where("id=?", row.ID).Delete(&spaceSkill{}).Error
		}
		raw, _ := json.Marshal(normalized)
		now := runtimeTimeString(h.store.now())
		return tx.Model(&spaceSkill{}).Where("id=?", row.ID).Updates(map[string]any{"files_json": string(raw), "revision": skillRevision(normalized), "version": version, "status": "installed", "error": nil, "updated_at": now}).Error
	})
	if finish != nil {
		if e := finish(err == nil); err == nil && e != nil {
			err = e
		}
	}
	return err
}
func (h *handler) deleteSpaceSkill(w http.ResponseWriter, r *http.Request) {
	space, ok := h.authorizeSkillSpace(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tenant := principal(r).TenantID
	paramID := chi.URLParam(r, "skillId")
	if _, err := h.tenantSkillRecord(ctx, tenant, paramID); err == nil {
		httpx.Error(w, http.StatusBadRequest, "inherited skill cannot be deleted at Space scope")
		return
	}
	row, err := h.spaceSkillRecord(ctx, tenant, space, paramID)
	if err == nil {
		err = h.replaceSpaceSnapshot(ctx, row, nil, nil, true)
	}
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) patchSpaceSkill(w http.ResponseWriter, r *http.Request) {
	space, ok := h.authorizeSkillSpace(w, r)
	if !ok {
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
	paramID := chi.URLParam(r, "skillId")
	_, _, scope, tRow, sRow, err := h.resolveSpaceSkillForRead(ctx, tenant, space, paramID)
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	now := runtimeTimeString(h.store.now())
	if scope == "tenant" {
		if b.AutoUpdate != nil && !interactiveCan(principal(r), perm.PluginsManage) {
			httpx.PermissionDenied(w, perm.PluginsManage)
			return
		}
		if b.Enabled != nil {
			if err := h.upsertScopedPluginOverride(ctx, tenant, "skill", tRow.SkillID, "space", space, *b.Enabled); err != nil {
				statusErr(w, err)
				return
			}
		}
		if b.AutoUpdate != nil {
			if err := h.deps.Gorm.WithContext(ctx).Model(&tenantSkill{}).Where("id = ?", tRow.ID).Updates(map[string]any{
				"auto_update": *b.AutoUpdate,
				"updated_at":  now,
			}).Error; err != nil {
				skillHTTPError(w, err)
				return
			}
			tRow.AutoUpdate = *b.AutoUpdate
		}
		spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, tenant, "skill", "space", space)
		dto, err := h.inheritedTenantSkillSpaceDTO(ctx, tRow, space, spaceOverrides)
		if err != nil {
			skillHTTPError(w, err)
			return
		}
		httpx.JSON(w, 200, map[string]any{"skill": dto})
		return
	}
	updates := map[string]any{"updated_at": now}
	if b.Enabled != nil {
		updates["enabled"] = *b.Enabled
	}
	if b.AutoUpdate != nil {
		updates["auto_update"] = *b.AutoUpdate
	}
	if err = h.deps.Gorm.WithContext(ctx).Model(&spaceSkill{}).Where("id=?", sRow.ID).Updates(updates).Error; err != nil {
		skillHTTPError(w, err)
		return
	}
	row, err := h.spaceSkillRecord(ctx, tenant, space, sRow.ID)
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	dto, err := h.spaceSkillOwnedDTO(ctx, row)
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"skill": dto})
}
func (h *handler) patchSpaceSkillAutoUpdate(w http.ResponseWriter, r *http.Request) {
	space, ok := h.authorizeSkillSpace(w, r)
	if !ok {
		return
	}
	var b struct {
		Enabled *bool `json:"enabled"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.Enabled == nil {
		httpx.Error(w, 400, "enabled is required")
		return
	}
	ctx := r.Context()
	tenant := principal(r).TenantID
	paramID := chi.URLParam(r, "skillId")
	if tRow, err := h.tenantSkillRecord(ctx, tenant, paramID); err == nil {
		if !interactiveCan(principal(r), perm.PluginsManage) {
			httpx.PermissionDenied(w, perm.PluginsManage)
			return
		}
		if err := h.deps.Gorm.WithContext(ctx).Model(&tenantSkill{}).Where("id=?", tRow.ID).Updates(map[string]any{"auto_update": *b.Enabled, "updated_at": runtimeTimeString(h.store.now())}).Error; err != nil {
			skillHTTPError(w, err)
			return
		}
		h.getSpaceSkill(w, r)
		return
	}
	row, err := h.spaceSkillRecord(ctx, tenant, space, paramID)
	if err == nil {
		err = h.deps.Gorm.WithContext(ctx).Model(&spaceSkill{}).Where("id=?", row.ID).Updates(map[string]any{"auto_update": *b.Enabled, "updated_at": runtimeTimeString(h.store.now())}).Error
	}
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	h.getSpaceSkill(w, r)
}
func (h *handler) updateSpaceSkill(w http.ResponseWriter, r *http.Request) {
	space, ok := h.authorizeSkillSpace(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tenant := principal(r).TenantID
	paramID := chi.URLParam(r, "skillId")
	if tRow, err := h.tenantSkillRecord(ctx, tenant, paramID); err == nil {
		if !interactiveCan(principal(r), perm.PluginsManage) {
			httpx.PermissionDenied(w, perm.PluginsManage)
			return
		}
		if _, err := h.updateSkillFromCache(ctx, tenant, tRow.SkillID); err != nil {
			skillHTTPError(w, err)
			return
		}
		h.getSpaceSkill(w, r)
		return
	}
	row, err := h.spaceSkillRecord(ctx, tenant, space, paramID)
	if err == nil {
		var files []skillFile
		var version *string
		files, version, err = h.cachedSkillUpdate(ctx, row.TenantID, row.SkillID)
		if err == nil {
			err = h.replaceSpaceSnapshot(ctx, row, files, version, false)
		}
	}
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	h.getSpaceSkill(w, r)
}
func (h *handler) cachedSkillUpdate(ctx context.Context, tenant, id string) ([]skillFile, *string, error) {
	var skill models.Skill
	if err := h.deps.Gorm.WithContext(ctx).Where("tenant_id=? AND id=?", tenant, id).Take(&skill).Error; err != nil {
		return nil, nil, err
	}
	if skill.RepoKey == nil {
		return nil, nil, errors.New("skill has no cached repository source")
	}
	var repo models.PlatformSkillRepo
	if err := h.deps.Gorm.WithContext(ctx).Where("repo_key=?", *skill.RepoKey).Take(&repo).Error; err != nil {
		return nil, nil, err
	}
	var packages []skillCachedPackage
	if err := json.Unmarshal([]byte(repo.PackagesJSON), &packages); err != nil {
		return nil, nil, err
	}
	for _, p := range packages {
		if p.Name == skill.Name {
			version := p.Version
			if version == "" && repo.Version != nil {
				version = *repo.Version
			}
			return p.Files, &version, nil
		}
	}
	return nil, nil, ErrNotFound
}
func (h *handler) getSpaceSkillFile(w http.ResponseWriter, r *http.Request) {
	space, ok := h.authorizeSkillSpace(w, r)
	if !ok {
		return
	}
	_, filesJSON, _, _, _, err := h.resolveSpaceSkillForRead(r.Context(), principal(r).TenantID, space, chi.URLParam(r, "skillId"))
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	writeSkillFile(w, r, filesJSON)
}
func writeSkillFile(w http.ResponseWriter, r *http.Request, raw string) {
	requested := r.URL.Query().Get("path")
	if requested == "" {
		requested = "SKILL.md"
	}
	var files []skillFile
	_ = json.Unmarshal([]byte(raw), &files)
	for _, f := range files {
		if f.Path == requested {
			if f.Encoding == "" {
				f.Encoding = "utf8"
			}
			httpx.JSON(w, 200, f)
			return
		}
	}
	httpx.Error(w, 404, "Not found")
}

func (h *handler) updateSkillFromCache(ctx context.Context, tenant, skillID string) (Skill, error) {
	files, version, err := h.cachedSkillUpdate(ctx, tenant, skillID)
	if err != nil {
		return Skill{}, err
	}
	files, size, err := normalizeSkillFiles(files)
	if err != nil {
		return Skill{}, err
	}
	raw, _ := json.Marshal(files)
	now := runtimeTimeString(h.store.now())
	var tRows []tenantSkill
	if err = h.deps.Gorm.WithContext(ctx).Where("tenant_id=? AND skill_id=?", tenant, skillID).Find(&tRows).Error; err != nil {
		return Skill{}, err
	}
	for _, tRow := range tRows {
		if err = h.deps.Gorm.WithContext(ctx).Model(&tenantSkill{}).Where("id=?", tRow.ID).Updates(map[string]any{
			"files_json": string(raw),
			"revision":   skillRevision(files),
			"version":    version,
			"status":     "installed",
			"error":      nil,
			"updated_at": now,
		}).Error; err != nil {
			return Skill{}, err
		}
		_, _ = h.stageTenantSkillToAllSpaces(ctx, tenant, tRow.Name, files, false)
	}
	var rows []spaceSkill
	if err = h.deps.Gorm.WithContext(ctx).Where("tenant_id=? AND skill_id=?", tenant, skillID).Find(&rows).Error; err != nil {
		return Skill{}, err
	}
	for _, row := range rows {
		if err = h.replaceSpaceSnapshot(ctx, row, files, version, false); err != nil {
			return Skill{}, err
		}
	}
	var aRows []agentSkill
	if err = h.deps.Gorm.WithContext(ctx).Where("tenant_id=? AND skill_id=?", tenant, skillID).Find(&aRows).Error; err != nil {
		return Skill{}, err
	}
	for _, row := range aRows {
		if err = h.replaceAgentSnapshot(ctx, row, files, version, false); err != nil {
			return Skill{}, err
		}
	}
	if err = h.deps.Gorm.WithContext(ctx).Model(&models.Skill{}).Where("tenant_id=? AND id=?", tenant, skillID).Updates(map[string]any{"files_json": string(raw), "version": version, "file_count": len(files), "size_bytes": size, "updated_at": now}).Error; err != nil {
		return Skill{}, err
	}
	var m models.Skill
	err = h.deps.Gorm.WithContext(ctx).Where("tenant_id=? AND id=?", tenant, skillID).Take(&m).Error
	return skillFromModel(m), err
}
func (h *handler) enabledSpacePromptSkills(ctx context.Context, tenant, agent string) []promptSkill {
	a, err := h.store.GetAgent(ctx, tenant, agent)
	if err != nil {
		return nil
	}
	effective, err := h.effectiveSkillsForTarget(ctx, tenant, a.SpaceID, a.ID)
	if err != nil {
		return nil
	}
	out := make([]promptSkill, 0, len(effective))
	for _, item := range effective {
		out = append(out, promptSkill{Name: item.Name, Description: item.Description, Path: path.Join(item.Path, "SKILL.md")})
	}
	return out
}
func (h *handler) unregisteredSpaceSkills(ctx context.Context, tenant, space string, rows []spaceSkill) []string {
	out := []string{}
	fs, err := h.skillWorkspace(ctx, tenant, space)
	if err != nil {
		return out
	}
	defer fs.close()
	entries, err := fs.list(ctx, "/skills")
	if err != nil {
		return out
	}
	known := map[string]bool{}
	for _, row := range rows {
		known[row.Name] = true
	}
	for _, entry := range entries {
		if entry.Name == "global" || strings.HasPrefix(entry.Name, ".") {
			continue
		}
		if entry.IsDir && !known[entry.Name] && entry.Name == slugify(entry.Name) {
			if _, err := fs.read(ctx, "/skills/"+entry.Name+"/SKILL.md"); err == nil {
				out = append(out, entry.Name)
			}
		}
	}
	sort.Strings(out)
	return out
}
func (h *handler) workspaceSkillFiles(ctx context.Context, tenant, space, workspacePath string) ([]skillFile, error) {
	p := strings.TrimPrefix(workspacePath, "/workspace")
	p = strings.TrimPrefix(p, "/")
	if path.Clean(p) != p || !strings.HasPrefix(p, "skills/") || len(strings.Split(p, "/")) != 2 {
		return nil, errors.New("workspacePath must identify /skills/<name>")
	}
	fs, err := h.skillWorkspace(ctx, tenant, space)
	if err != nil {
		return nil, err
	}
	defer fs.close()
	return readSkillWorkspaceFiles(ctx, fs, p)
}
func readSkillWorkspaceFiles(ctx context.Context, fs *skillWorkspace, p string) ([]skillFile, error) {
	var err error
	files := []skillFile{}
	var walk func(string) error
	walk = func(dir string) error {
		entries, err := fs.list(ctx, "/"+path.Join(p, dir))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Name != path.Base(entry.Name) || strings.ContainsAny(entry.Name, "\\\x00:") {
				return errors.New("invalid workspace entry")
			}
			rel := path.Join(dir, entry.Name)
			if entry.IsDir {
				if strings.Count(rel, "/") > 12 {
					return errors.New("skill directory too deep")
				}
				if err = walk(rel); err != nil {
					return err
				}
				continue
			}
			if len(files) >= 64 {
				return errors.New("skill has too many files")
			}
			b, e := fs.read(ctx, "/"+path.Join(p, rel))
			if e != nil {
				return e
			}
			files = append(files, skillFileFromBytes(rel, b))
		}
		return nil
	}
	if err = walk(""); err != nil {
		return nil, err
	}
	files, _, err = normalizeSkillFiles(files)
	return files, err
}
func (h *handler) registerSpaceSkill(w http.ResponseWriter, r *http.Request) {
	space, ok := h.authorizeSkillSpace(w, r)
	if !ok {
		return
	}
	var b struct {
		WorkspacePath string `json:"workspacePath"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.WorkspacePath == "" {
		httpx.Error(w, 400, "workspacePath required")
		return
	}
	skill, err := h.registerWorkspaceSnapshot(r.Context(), principal(r).TenantID, space, b.WorkspacePath)
	if err != nil {
		skillHTTPError(w, err)
		return
	}
	httpx.JSON(w, 201, map[string]any{"skills": []Skill{skill}, "installs": []any{}, "warnings": []string{}})
}
func (h *handler) registerWorkspaceSnapshot(ctx context.Context, tenant, space, p string) (Skill, error) {
	files, err := h.workspaceSkillFiles(ctx, tenant, space, p)
	if err != nil {
		return Skill{}, err
	}
	name := path.Base(p)
	manifest := ""
	for _, f := range files {
		if f.Path == "SKILL.md" {
			manifest = f.Content
		}
	}
	title, description := skillManifestMeta(manifest, name)
	raw, _ := json.Marshal(files)
	source, _ := json.Marshal(map[string]any{"kind": "workspace", "path": p})
	skill, err := h.registerSkillPackage(ctx, tenant, skillCachedPackage{Name: name, Title: title, Description: description, Files: files, Version: skillRevision(files)}, source, nil)
	if err != nil {
		return Skill{}, err
	}
	unlock := lockSkillSpace(tenant, space)
	defer unlock()
	now := runtimeTimeString(h.store.now())
	row := spaceSkill{ID: h.store.id(), TenantID: tenant, SpaceID: space, SkillID: skill.ID, Name: name, Enabled: true, Version: skill.Version, Revision: skillRevision(files), FilesJSON: string(raw), Path: "/skills/" + name, AutoUpdate: false, Status: "installed", CreatedAt: now, UpdatedAt: now}
	err = h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSpaceSkillTx(tx, tenant, space); err != nil {
			return err
		}
		var old spaceSkill
		e := tx.Where("space_id=? AND name=?", space, name).Take(&old).Error
		if e == nil {
			if old.SkillID == row.SkillID && old.Revision == row.Revision {
				return nil
			}
			return errSkillConflict
		}
		if !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		return tx.Create(&row).Error
	})
	return skill, err
}

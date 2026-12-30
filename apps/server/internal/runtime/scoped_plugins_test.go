// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
)

func seedSpaceAPIKey(t *testing.T, d *appdeps.Dependencies, tenant, spaceID string) string {
	t.Helper()
	raw := "zak_space_" + spaceID
	sum := sha256.Sum256([]byte(raw))
	now := runtimeTimeString(d.Clock())
	if _, err := d.DB.Exec(d.Rebind(`INSERT INTO api_keys(id,tenant_id,space_id,name,key_prefix,key_hash,scopes,created_at) VALUES(?,?,?,?,?,?,?,?)`), "key-space-"+spaceID, tenant, spaceID, "space-key", raw[:9], hex.EncodeToString(sum[:]), `["*"]`, now); err != nil {
		t.Fatal(err)
	}
	return raw
}

func findSkillInList(items []any, name string) (map[string]any, bool) {
	for _, raw := range items {
		m, ok := raw.(map[string]any)
		if ok && m["name"] == name {
			return m, true
		}
	}
	return nil, false
}

func stringSliceFromAny(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TestScopedSkillsTenantGlobalAndSpaceIsolation(t *testing.T) {
	t.Setenv("ZAKURA_WORKSPACE_ROOT", t.TempDir())
	d := testDeps(t)
	token := seedTenant(t, d, "tenant")
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()

	// Create two initial Spaces.
	code, spA := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Space A"})
	if code != http.StatusCreated {
		t.Fatalf("create space A: %d %#v", code, spA)
	}
	spaceA := spA["id"].(string)

	code, spB := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Space B"})
	if code != http.StatusCreated {
		t.Fatalf("create space B: %d %#v", code, spB)
	}
	spaceB := spB["id"].(string)

	// Initially no skills are tenant-globally installed.
	code, listed := doJSON(t, client, http.MethodGet, server.URL+"/api/skills?installed=1", token, nil)
	if code != http.StatusOK || len(listed["skills"].([]any)) != 0 {
		t.Fatalf("initial installed=1 expected empty: %d %#v", code, listed)
	}

	// Space-only skill install should belong only to spaceA and not pollute spaceB or tenant global installed list.
	code, spOnly := doJSON(t, client, http.MethodPost, server.URL+"/api/skills/install", token, map[string]any{
		"spaceId":     spaceA,
		"name":        "space-local-only",
		"title":       "Space Local Only",
		"description": "Only for Space A",
		"files":       []map[string]any{{"path": "SKILL.md", "content": "---\nname: space-local-only\ndescription: Only for Space A\n---\nSpace A skill"}},
	})
	if code != http.StatusCreated {
		t.Fatalf("install space-only skill: %d %#v", code, spOnly)
	}

	code, spASkills := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceA+"/skills", token, nil)
	if code != http.StatusOK {
		t.Fatalf("list spaceA skills: %d %#v", code, spASkills)
	}
	localDTO, ok := findSkillInList(spASkills["skills"].([]any), "space-local-only")
	if !ok || localDTO["installScope"] != "space" || localDTO["globalInstalled"] != false {
		t.Fatalf("expected installScope=space for space-local-only: %#v", localDTO)
	}

	code, spBSkills := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceB+"/skills", token, nil)
	if code != http.StatusOK || len(spBSkills["skills"].([]any)) != 0 {
		t.Fatalf("spaceB should not have spaceA skill: %d %#v", code, spBSkills)
	}
	code, listed = doJSON(t, client, http.MethodGet, server.URL+"/api/skills?installed=1", token, nil)
	if code != http.StatusOK || len(listed["skills"].([]any)) != 0 {
		t.Fatalf("space-only install must not pollute tenant installed=1: %d %#v", code, listed)
	}

	// Guard checks on tenant install: workspacePath rejected, Space-scoped API key blocked at middleware (403) and handler (404).
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/skills/install", token, map[string]any{"scope": "tenant", "workspacePath": "/skills/foo"}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for tenant install with workspacePath, got %d", code)
	}
	spaceKey := seedSpaceAPIKey(t, d, "tenant", spaceA)
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/skills/install", spaceKey, map[string]any{"scope": "tenant", "source": "builtin:find-skills"}); code != http.StatusForbidden {
		t.Fatalf("expected 403 from resourceScopeMiddleware for Space-bound API key tenant install, got %d", code)
	}
	directHandler := &handler{deps: d, store: NewStore(d)}
	if code, _ := skillRequest(t, directHandler, httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: spaceA, Permissions: perm.All}, http.MethodPost, "/skills/install", map[string]any{"scope": "tenant", "source": "builtin:find-skills"}); code != http.StatusNotFound {
		t.Fatalf("expected 404 from installSkill defense-in-depth for Space-bound API key, got %d", code)
	}

	// Install builtin:find-skills at tenant scope.
	code, globalInstall := doJSON(t, client, http.MethodPost, server.URL+"/api/skills/install", token, map[string]any{
		"scope":  "tenant",
		"source": "builtin:find-skills",
	})
	if code != http.StatusCreated || globalInstall["installScope"] != "tenant" {
		t.Fatalf("tenant skill install: %d %#v", code, globalInstall)
	}
	installedSkills := globalInstall["skills"].([]any)
	if len(installedSkills) != 1 {
		t.Fatalf("expected 1 installed skill, got %#v", installedSkills)
	}
	skillID := installedSkills[0].(map[string]any)["id"].(string)

	// Verify GET /api/skills?installed=1 reports globalInstalled: true and installScope: "tenant".
	code, listed = doJSON(t, client, http.MethodGet, server.URL+"/api/skills?installed=1", token, nil)
	if code != http.StatusOK || len(listed["skills"].([]any)) != 1 {
		t.Fatalf("GET /api/skills?installed=1: %d %#v", code, listed)
	}
	globalDTO := listed["skills"].([]any)[0].(map[string]any)
	if globalDTO["id"] != skillID || globalDTO["globalInstalled"] != true || globalDTO["enabled"] != true || globalDTO["installScope"] != "tenant" {
		t.Fatalf("unexpected global skill DTO: %#v", globalDTO)
	}

	// Verify tenant_skills relational storage (NOT duplicated into space_skills) and /skills/global/<name> staging across Spaces A and B.
	var tenantSkillCount, spaceSkillDupCount int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM tenant_skills WHERE tenant_id='tenant' AND name='find-skills'`).Scan(&tenantSkillCount); err != nil || tenantSkillCount != 1 {
		t.Fatalf("expected 1 tenant_skills row for find-skills, got count=%d err=%v", tenantSkillCount, err)
	}
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM space_skills WHERE tenant_id='tenant' AND name='find-skills'`).Scan(&spaceSkillDupCount); err != nil || spaceSkillDupCount != 0 {
		t.Fatalf("expected 0 duplicate space_skills rows for tenant skill find-skills, got count=%d err=%v", spaceSkillDupCount, err)
	}
	for _, spID := range []string{spaceA, spaceB} {
		// Default Space list only returns Space-owned skills (no tenant skills leaked into Space Installed).
		code, spOwned := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spID+"/skills", token, nil)
		if code != http.StatusOK {
			t.Fatalf("list space %s owned skills: %d %#v", spID, code, spOwned)
		}
		if _, leaked := findSkillInList(spOwned["skills"].([]any), "find-skills"); leaked {
			t.Fatalf("space %s default skills list must NOT leak tenant skill find-skills: %#v", spID, spOwned)
		}
		if unreg := stringSliceFromAny(spOwned["unregistered"]); slices.Contains(unreg, "global") {
			t.Fatalf("reserved /skills/global directory leaked as unregistered skill in space %s: %v", spID, unreg)
		}

		// ?includeInherited=1 returns effective inherited tenant skills too.
		code, spSkills := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spID+"/skills?includeInherited=1", token, nil)
		if code != http.StatusOK {
			t.Fatalf("list space %s inherited skills: %d %#v", spID, code, spSkills)
		}
		dto, found := findSkillInList(spSkills["skills"].([]any), "find-skills")
		if !found || dto["installScope"] != "tenant" || dto["globalInstalled"] != true || dto["enabled"] != true || dto["path"] != "/skills/global/find-skills" {
			t.Fatalf("space %s missing tenant find-skills under includeInherited=1: %#v", spID, dto)
		}
		manifestPath := filepath.Join(os.Getenv("ZAKURA_WORKSPACE_ROOT"), "tenant", spID, "skills", "global", "find-skills", "SKILL.md")
		if _, err := os.Stat(manifestPath); err != nil {
			t.Fatalf("expected materialized /skills/global/find-skills/SKILL.md in space %s: %v", spID, err)
		}
	}

	// Space-level override on inherited tenant skill: disable in Space B only via scoped_plugin_overrides, cannot delete at Space scope.
	if code, _ := doJSON(t, client, http.MethodDelete, server.URL+"/api/spaces/"+spaceB+"/skills/"+skillID, token, nil); code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting inherited tenant skill at Space scope, got %d", code)
	}
	code, spBPatch := doJSON(t, client, http.MethodPatch, server.URL+"/api/spaces/"+spaceB+"/skills/"+skillID, token, map[string]any{"enabled": false})
	if code != http.StatusOK || spBPatch["skill"].(map[string]any)["enabled"] != false {
		t.Fatalf("PATCH disable inherited skill in Space B: %d %#v", code, spBPatch)
	}
	_, spAAfterBDisable := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceA+"/skills?includeInherited=1", token, nil)
	if dtoA, ok := findSkillInList(spAAfterBDisable["skills"].([]any), "find-skills"); !ok || dtoA["enabled"] != true {
		t.Fatalf("Space B override leaked to Space A: %#v", dtoA)
	}
	// Re-enable in Space B before global toggle tests.
	if code, _ := doJSON(t, client, http.MethodPatch, server.URL+"/api/spaces/"+spaceB+"/skills/"+skillID, token, map[string]any{"enabled": true}); code != http.StatusOK {
		t.Fatalf("re-enable inherited skill in Space B failed: %d", code)
	}

	// Verify auto-propagation to a newly created Space C (default list empty, includeInherited=1 has find-skills).
	code, spC := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Space C"})
	if code != http.StatusCreated {
		t.Fatalf("create space C: %d %#v", code, spC)
	}
	spaceC := spC["id"].(string)

	code, spCOwned := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceC+"/skills", token, nil)
	if code != http.StatusOK || len(spCOwned["skills"].([]any)) != 0 {
		t.Fatalf("expected new Space C default owned skills list to be empty: %d %#v", code, spCOwned)
	}
	code, spCSkills := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceC+"/skills?includeInherited=1", token, nil)
	if code != http.StatusOK {
		t.Fatalf("list space C inherited skills: %d %#v", code, spCSkills)
	}
	if _, leaked := findSkillInList(spCSkills["skills"].([]any), "space-local-only"); leaked {
		t.Fatalf("space-only skill leaked to new Space C: %#v", spCSkills)
	}
	dtoC, foundC := findSkillInList(spCSkills["skills"].([]any), "find-skills")
	if !foundC || dtoC["installScope"] != "tenant" || dtoC["globalInstalled"] != true || dtoC["enabled"] != true {
		t.Fatalf("new Space C missing auto-propagated tenant skill: %#v", spCSkills)
	}

	// Toggle enabled=false via PATCH /api/skills/{id} and verify across Spaces + new Space D.
	code, patched := doJSON(t, client, http.MethodPatch, server.URL+"/api/skills/"+skillID, token, map[string]any{"enabled": false})
	if code != http.StatusOK {
		t.Fatalf("PATCH /api/skills/%s disable: %d %#v", skillID, code, patched)
	}
	patchedSkill := patched["skill"].(map[string]any)
	if patchedSkill["enabled"] != false || patchedSkill["globalInstalled"] != true || patchedSkill["installScope"] != "tenant" {
		t.Fatalf("unexpected patched skill DTO: %#v", patchedSkill)
	}
	for _, spID := range []string{spaceA, spaceB, spaceC} {
		_, spSkills := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spID+"/skills?includeInherited=1", token, nil)
		dto, found := findSkillInList(spSkills["skills"].([]any), "find-skills")
		if !found || dto["enabled"] != false {
			t.Fatalf("space %s did not disable global skill: %#v", spID, dto)
		}
	}

	code, spD := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Space D"})
	if code != http.StatusCreated {
		t.Fatalf("create space D: %d %#v", code, spD)
	}
	spaceD := spD["id"].(string)
	_, spDSkills := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceD+"/skills?includeInherited=1", token, nil)
	if dtoD, found := findSkillInList(spDSkills["skills"].([]any), "find-skills"); !found || dtoD["enabled"] != false || dtoD["installScope"] != "tenant" {
		t.Fatalf("new Space D did not inherit disabled=false global skill state: %#v", dtoD)
	}

	// Re-enable via PATCH /api/skills/{id}.
	code, patched = doJSON(t, client, http.MethodPatch, server.URL+"/api/skills/"+skillID, token, map[string]any{"enabled": true})
	if code != http.StatusOK || patched["skill"].(map[string]any)["enabled"] != true {
		t.Fatalf("PATCH re-enable failed: %d %#v", code, patched)
	}

	// Remove via DELETE /api/skills/{id}.
	code, delOut := doJSON(t, client, http.MethodDelete, server.URL+"/api/skills/"+skillID, token, nil)
	if code != http.StatusOK || delOut["ok"] != true {
		t.Fatalf("DELETE global builtin skill: %d %#v", code, delOut)
	}
	code, listed = doJSON(t, client, http.MethodGet, server.URL+"/api/skills?installed=1", token, nil)
	if code != http.StatusOK || len(listed["skills"].([]any)) != 0 {
		t.Fatalf("expected empty installed=1 after delete: %d %#v", code, listed)
	}
	for _, spID := range []string{spaceA, spaceB, spaceC, spaceD} {
		_, spSkills := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spID+"/skills?includeInherited=1", token, nil)
		if _, found := findSkillInList(spSkills["skills"].([]any), "find-skills"); found {
			t.Fatalf("space %s still has deleted global skill", spID)
		}
	}
	// Deleting a builtin skill NOT in skills.global must still return 404.
	if code, _ := doJSON(t, client, http.MethodDelete, server.URL+"/api/skills/"+skillID, token, nil); code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting non-global builtin skill, got %d", code)
	}
}

func TestScopedMCPTenantGlobalBindingsImmutabilityAndNewSpacePropagation(t *testing.T) {
	d := testDeps(t)
	token := seedTenant(t, d, "tenant")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req rpcEnvelope
		_ = json.NewDecoder(r.Body).Decode(&req)
		result := any(map[string]any{})
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "mock", "version": "1.0"}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "ping", "description": "ping tool", "inputSchema": map[string]any{"type": "object"}}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer upstream.Close()

	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()

	// Installing tenant-global MCP before any Space exists fails cleanly.
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":         "Global Before Space",
		"url":          upstream.URL,
		"installScope": "tenant",
	}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 when 0 spaces exist, got %d", code)
	}

	// Create Space A (default slug) and Space B.
	code, spA := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Default", "slug": "default"})
	if code != http.StatusCreated {
		t.Fatalf("create space A: %d %#v", code, spA)
	}
	spaceA := spA["id"].(string)

	code, spB := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Engineering"})
	if code != http.StatusCreated {
		t.Fatalf("create space B: %d %#v", code, spB)
	}
	spaceB := spB["id"].(string)

	// Guard checks: Space-bound API key cannot install tenant MCP; stdio MCP cannot use installScope="tenant".
	spaceKey := seedSpaceAPIKey(t, d, "tenant", spaceA)
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", spaceKey, map[string]any{
		"name":         "Unauthorized Global",
		"url":          upstream.URL,
		"installScope": "tenant",
	}); code != http.StatusForbidden {
		t.Fatalf("expected 403 from resourceScopeMiddleware for Space-bound API key tenant MCP import, got %d", code)
	}
	directHandler := &handler{deps: d, store: NewStore(d)}
	if _, err := directHandler.installMCP(context.Background(), httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: spaceA}, stdioImportBody{Name: "Unauthorized Global", URL: upstream.URL, InstallScope: "tenant"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound from installMCP defense-in-depth for Space-bound API key, got %v", err)
	}
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import-stdio", token, map[string]any{
		"name":         "Global Stdio",
		"command":      "npx",
		"installScope": "tenant",
	}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for stdio MCP with installScope=tenant, got %d", code)
	}

	// Install a Space-scoped HTTP MCP into Space A only.
	code, spaceImport := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":    "Space A Only MCP",
		"url":     upstream.URL,
		"spaceId": spaceA,
	})
	if code != http.StatusCreated {
		t.Fatalf("import space MCP: %d %#v", code, spaceImport)
	}
	spaceInstID := spaceImport["instance"].(map[string]any)["id"].(string)

	// Install a Tenant-scoped HTTP MCP across all Spaces.
	code, globalImport := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":         "Global Shared MCP",
		"url":          upstream.URL,
		"installScope": "tenant",
	})
	if code != http.StatusCreated || globalImport["installScope"] != "tenant" {
		t.Fatalf("import tenant MCP: %d %#v", code, globalImport)
	}
	globalInst := globalImport["instance"].(map[string]any)
	globalInstID := globalInst["id"].(string)
	if globalInst["installScope"] != "tenant" || globalInst["ownerSpaceId"] != spaceA {
		t.Fatalf("expected installScope=tenant and ownerSpaceId=%s (default space), got %#v", spaceA, globalInst)
	}

	// Verify GET /api/instances exposes installScope, ownerSpaceId, and boundSpaceIds.
	code, instances := doArray(t, client, http.MethodGet, server.URL+"/api/instances", token)
	if code != http.StatusOK || len(instances) != 2 {
		t.Fatalf("GET /api/instances: %d %#v", code, instances)
	}
	byID := map[string]map[string]any{}
	for _, raw := range instances {
		m := raw.(map[string]any)
		byID[m["id"].(string)] = m
	}
	if byID[spaceInstID]["installScope"] != "space" {
		t.Fatalf("expected space installScope, got %#v", byID[spaceInstID])
	}
	if bound := stringSliceFromAny(byID[spaceInstID]["boundSpaceIds"]); len(bound) != 1 || bound[0] != spaceA {
		t.Fatalf("expected space MCP bound only to spaceA, got %v", bound)
	}
	if byID[globalInstID]["installScope"] != "tenant" {
		t.Fatalf("expected tenant installScope, got %#v", byID[globalInstID])
	}
	globalBound := stringSliceFromAny(byID[globalInstID]["boundSpaceIds"])
	if len(globalBound) != 2 || !slices.Contains(globalBound, spaceA) || !slices.Contains(globalBound, spaceB) {
		t.Fatalf("expected global MCP bound to spaceA and spaceB, got %v", globalBound)
	}

	// Verify immutability of installScope on PATCH /api/instances/{id}.
	if code, _ := doJSON(t, client, http.MethodPatch, server.URL+"/api/instances/"+globalInstID, token, map[string]any{
		"config": map[string]any{"installScope": "space"},
	}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 mutating installScope tenant->space, got %d", code)
	}
	if code, _ := doJSON(t, client, http.MethodPatch, server.URL+"/api/instances/"+spaceInstID, token, map[string]any{
		"config": map[string]any{"installScope": "tenant"},
	}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 mutating installScope space->tenant, got %d", code)
	}
	code, patchedInst := doJSON(t, client, http.MethodPatch, server.URL+"/api/instances/"+globalInstID, token, map[string]any{
		"name":   "Global Shared MCP v2",
		"config": map[string]any{"installScope": "tenant"},
	})
	if code != http.StatusOK || patchedInst["installScope"] != "tenant" || patchedInst["name"] != "Global Shared MCP v2" {
		t.Fatalf("expected preserving installScope=tenant on PATCH to succeed: %d %#v", code, patchedInst)
	}

	// Create a new Space C and verify auto-binding of tenant-global MCP (and NOT space-only MCP).
	code, spC := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Research"})
	if code != http.StatusCreated {
		t.Fatalf("create space C: %d %#v", code, spC)
	}
	spaceC := spC["id"].(string)

	code, instances = doArray(t, client, http.MethodGet, server.URL+"/api/instances", token)
	if code != http.StatusOK {
		t.Fatalf("GET /api/instances after space C: %d", code)
	}
	for _, raw := range instances {
		m := raw.(map[string]any)
		byID[m["id"].(string)] = m
	}
	globalBound = stringSliceFromAny(byID[globalInstID]["boundSpaceIds"])
	if len(globalBound) != 3 || !slices.Contains(globalBound, spaceC) {
		t.Fatalf("expected global MCP auto-bound to new spaceC, got %v", globalBound)
	}
	if bound := stringSliceFromAny(byID[spaceInstID]["boundSpaceIds"]); len(bound) != 1 || bound[0] != spaceA {
		t.Fatalf("space-only MCP unexpectedly bound to new spaceC: %v", bound)
	}

	// Verify Space C inventory & live MCP tools report the global MCP.
	code, invC := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceC+"/mcp/inventory", token, nil)
	if code != http.StatusOK {
		t.Fatalf("spaceC MCP inventory: %d %#v", code, invC)
	}
	invItems := invC["instances"].([]any)
	if len(invItems) != 1 || invItems[0].(map[string]any)["id"] != globalInstID || invItems[0].(map[string]any)["installScope"] != "tenant" {
		t.Fatalf("unexpected spaceC MCP inventory: %#v", invItems)
	}
	code, toolsC := doArray(t, client, http.MethodGet, server.URL+"/api/mcp/tools?spaceId="+spaceC, token)
	if code != http.StatusOK || len(toolsC) != 1 || toolsC[0].(map[string]any)["localName"] != "ping" {
		t.Fatalf("expected global MCP tool 'ping' in spaceC, got %d %#v", code, toolsC)
	}
}

func seedAgentAPIKey(t *testing.T, d *appdeps.Dependencies, tenant, spaceID, agentID string) string {
	t.Helper()
	raw := "zak_agent_" + agentID
	sum := sha256.Sum256([]byte(raw))
	now := runtimeTimeString(d.Clock())
	if _, err := d.DB.Exec(d.Rebind(`INSERT INTO api_keys(id,tenant_id,space_id,agent_id,name,key_prefix,key_hash,scopes,created_at) VALUES(?,?,?,?,?,?,?,?,?)`), "key-agent-"+agentID, tenant, spaceID, agentID, "agent-key", raw[:9], hex.EncodeToString(sum[:]), `["*"]`, now); err != nil {
		t.Fatal(err)
	}
	return raw
}

func findInstanceInList(items []any, id string) (map[string]any, bool) {
	for _, raw := range items {
		m, ok := raw.(map[string]any)
		if ok && m["id"] == id {
			return m, true
		}
	}
	return nil, false
}

func TestAgentScopedSkillsOverridesPromotionAndDeletion(t *testing.T) {
	t.Setenv("ZAKURA_WORKSPACE_ROOT", t.TempDir())
	d := testDeps(t)
	token := seedTenant(t, d, "tenant")
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()

	code, sp := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Team Space"})
	if code != http.StatusCreated {
		t.Fatalf("create space: %d %#v", code, sp)
	}
	spaceID := sp["id"].(string)

	code, agA := doJSON(t, client, http.MethodPost, server.URL+"/api/agents", token, map[string]any{"name": "Agent Alpha", "spaceId": spaceID})
	if code != http.StatusCreated {
		t.Fatalf("create agent A: %d %#v", code, agA)
	}
	agentA := agA["id"].(string)

	code, agB := doJSON(t, client, http.MethodPost, server.URL+"/api/agents", token, map[string]any{"name": "Agent Beta", "spaceId": spaceID})
	if code != http.StatusCreated {
		t.Fatalf("create agent B: %d %#v", code, agB)
	}
	agentB := agB["id"].(string)

	// Install a Tenant-global skill and a Space-wide skill.
	code, globalOut := doJSON(t, client, http.MethodPost, server.URL+"/api/skills/install", token, map[string]any{
		"scope":  "tenant",
		"source": "builtin:find-skills",
	})
	if code != http.StatusCreated {
		t.Fatalf("install global skill: %d %#v", code, globalOut)
	}
	globalSkillID := globalOut["skills"].([]any)[0].(map[string]any)["id"].(string)

	code, spaceOut := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces/"+spaceID+"/skills/install", token, map[string]any{
		"name":        "space-shared-guide",
		"title":       "Space Shared Guide",
		"description": "Shared across the Space",
		"files":       []map[string]any{{"path": "SKILL.md", "content": "---\nname: space-shared-guide\ndescription: Shared across the Space\n---\nSpace guide body"}},
	})
	if code != http.StatusCreated {
		t.Fatalf("install space skill: %d %#v", code, spaceOut)
	}
	spaceSkillID := spaceOut["skills"].([]any)[0].(map[string]any)["id"].(string)

	// Reject workspacePath on Agent-scoped skill install.
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/agents/"+agentA+"/skills/install", token, map[string]any{"workspacePath": "/skills/foo"}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for workspacePath on Agent install, got %d", code)
	}

	// Install an Agent-scoped skill specifically to Agent A.
	code, agentInstall := doJSON(t, client, http.MethodPost, server.URL+"/api/agents/"+agentA+"/skills/install", token, map[string]any{
		"name":        "alpha-private-skill",
		"title":       "Alpha Private Skill",
		"description": "Only for Agent Alpha",
		"files":       []map[string]any{{"path": "SKILL.md", "content": "---\nname: alpha-private-skill\ndescription: Only for Agent Alpha\n---\nSecret instructions for Alpha"}},
	})
	if code != http.StatusCreated || agentInstall["installScope"] != "agent" || agentInstall["ownerAgentId"] != agentA {
		t.Fatalf("install agent skill: %d %#v", code, agentInstall)
	}
	agentPrivateSkillID := agentInstall["skills"].([]any)[0].(map[string]any)["id"].(string)

	// Default GET /api/agents/{agentA}/skills ONLY returns Agent A's own skills (no Space or Tenant skills leaked!).
	code, listA := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/skills", token, nil)
	if code != http.StatusOK || len(listA["skills"].([]any)) != 1 {
		t.Fatalf("expected default list agentA skills to return ONLY 1 agent-owned skill: %d %#v", code, listA)
	}
	dtoPrivateA, ok := findSkillInList(listA["skills"].([]any), "alpha-private-skill")
	if !ok || dtoPrivateA["installScope"] != "agent" || dtoPrivateA["ownerAgentId"] != agentA || dtoPrivateA["globalInstalled"] != false || dtoPrivateA["enabled"] != true {
		t.Fatalf("unexpected agent-private DTO on Agent A: %#v", dtoPrivateA)
	}
	// ?includeInherited=1 returns all 3 (tenant, space, agent).
	code, listAInherited := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/skills?includeInherited=1", token, nil)
	if code != http.StatusOK {
		t.Fatalf("list agentA inherited skills: %d %#v", code, listAInherited)
	}
	if dtoGlobalA, ok := findSkillInList(listAInherited["skills"].([]any), "find-skills"); !ok || dtoGlobalA["installScope"] != "tenant" || dtoGlobalA["enabled"] != true {
		t.Fatalf("missing inherited tenant skill on Agent A under includeInherited=1: %#v", dtoGlobalA)
	}
	if dtoSpaceA, ok := findSkillInList(listAInherited["skills"].([]any), "space-shared-guide"); !ok || dtoSpaceA["installScope"] != "space" || dtoSpaceA["enabled"] != true {
		t.Fatalf("missing inherited space skill on Agent A under includeInherited=1: %#v", dtoSpaceA)
	}

	// GET single skill & file work for Agent A, and 404 for sibling Agent B.
	if code, _ := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/skills/"+agentPrivateSkillID, token, nil); code != http.StatusOK {
		t.Fatalf("expected 200 getting Agent A private skill, got %d", code)
	}
	if code, fileOut := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/skills/"+agentPrivateSkillID+"/file?path=SKILL.md", token, nil); code != http.StatusOK || fileOut["path"] != "SKILL.md" {
		t.Fatalf("expected 200 reading Agent A private skill file: %d %#v", code, fileOut)
	}
	if code, _ := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentB+"/skills/"+agentPrivateSkillID, token, nil); code != http.StatusNotFound {
		t.Fatalf("expected 404 getting Agent A private skill via Agent B, got %d", code)
	}
	if code, _ := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentB+"/skills/"+agentPrivateSkillID+"/file?path=SKILL.md", token, nil); code != http.StatusNotFound {
		t.Fatalf("expected 404 reading Agent A private skill file via Agent B, got %d", code)
	}

	// Sibling Agent B and Space-wide skill list MUST NOT see alpha-private-skill, and unregistered MUST NOT report it!
	code, listB := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentB+"/skills", token, nil)
	if code != http.StatusOK {
		t.Fatalf("list agentB skills: %d %#v", code, listB)
	}
	if _, leaked := findSkillInList(listB["skills"].([]any), "alpha-private-skill"); leaked {
		t.Fatalf("Agent A private skill leaked to sibling Agent B: %#v", listB)
	}

	code, spaceSkills := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceID+"/skills", token, nil)
	if code != http.StatusOK {
		t.Fatalf("list space skills: %d %#v", code, spaceSkills)
	}
	if _, leaked := findSkillInList(spaceSkills["skills"].([]any), "alpha-private-skill"); leaked {
		t.Fatalf("Agent A private skill leaked to Space skills list: %#v", spaceSkills)
	}
	if unreg := stringSliceFromAny(spaceSkills["unregistered"]); slices.Contains(unreg, "alpha-private-skill") {
		t.Fatalf("Agent A private skill falsely reported as unregistered workspace directory: %v", unreg)
	}

	// Runtime enforcement: enabledSpacePromptSkills, runSkillTool, and composer!
	h := &handler{deps: d, store: NewStore(d)}
	ctx := context.Background()
	promptSkillsA := h.enabledSpacePromptSkills(ctx, "tenant", agentA)
	promptNamesA := []string{}
	for _, ps := range promptSkillsA {
		promptNamesA = append(promptNamesA, ps.Name)
	}
	if !slices.Contains(promptNamesA, "alpha-private-skill") || !slices.Contains(promptNamesA, "find-skills") {
		t.Fatalf("Agent A prompt skills missing expected entries: %v", promptNamesA)
	}
	promptSkillsB := h.enabledSpacePromptSkills(ctx, "tenant", agentB)
	for _, ps := range promptSkillsB {
		if ps.Name == "alpha-private-skill" {
			t.Fatalf("Agent A private skill leaked into Agent B prompt skills: %#v", promptSkillsB)
		}
	}

	listToolRawA, err := h.runSkillTool(ctx, "tenant", spaceID, agentA, "list_skills", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("runSkillTool list_skills A: %v", err)
	}
	var listToolA map[string]any
	_ = json.Unmarshal(listToolRawA, &listToolA)
	if _, ok := findSkillInList(listToolA["skills"].([]any), "alpha-private-skill"); !ok {
		t.Fatalf("Agent A list_skills missing alpha-private-skill: %#v", listToolA)
	}
	if _, err := h.runSkillTool(ctx, "tenant", spaceID, agentA, "read_skill", json.RawMessage(`{"name":"alpha-private-skill"}`)); err != nil {
		t.Fatalf("Agent A read_skill failed on own private skill: %v", err)
	}

	listToolRawB, err := h.runSkillTool(ctx, "tenant", spaceID, agentB, "list_skills", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("runSkillTool list_skills B: %v", err)
	}
	var listToolB map[string]any
	_ = json.Unmarshal(listToolRawB, &listToolB)
	if _, leaked := findSkillInList(listToolB["skills"].([]any), "alpha-private-skill"); leaked {
		t.Fatalf("Agent A private skill leaked to Agent B list_skills: %#v", listToolB)
	}
	if _, err := h.runSkillTool(ctx, "tenant", spaceID, agentB, "read_skill", json.RawMessage(`{"name":"alpha-private-skill"}`)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound when Agent B calls read_skill on Agent A private skill, got %v", err)
	}
	// Space-level MCP builtin call (agent == "") must also hide Agent-only skills.
	if _, err := h.runSkillTool(ctx, "tenant", spaceID, "", "read_skill", json.RawMessage(`{"name":"alpha-private-skill"}`)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound when Space-level caller reads Agent-only skill, got %v", err)
	}

	code, compA := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/cloud/composer", token, nil)
	if code != http.StatusOK {
		t.Fatalf("composer A: %d %#v", code, compA)
	}
	if _, ok := findSkillInList(compA["skills"].([]any), "alpha-private-skill"); !ok {
		t.Fatalf("Agent A composer missing alpha-private-skill: %#v", compA)
	}
	code, compB := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentB+"/cloud/composer", token, nil)
	if code != http.StatusOK {
		t.Fatalf("composer B: %d %#v", code, compB)
	}
	if _, leaked := findSkillInList(compB["skills"].([]any), "alpha-private-skill"); leaked {
		t.Fatalf("Agent A private skill leaked to Agent B composer: %#v", compB)
	}

	// Per-Agent override on inherited Tenant-global skill: disable find-skills for Agent A only!
	code, patchA := doJSON(t, client, http.MethodPatch, server.URL+"/api/agents/"+agentA+"/skills/"+globalSkillID, token, map[string]any{"enabled": false})
	if code != http.StatusOK {
		t.Fatalf("PATCH agentA global skill override: %d %#v", code, patchA)
	}
	patchedSkillA := patchA["skill"].(map[string]any)
	if patchedSkillA["enabled"] != false || patchedSkillA["spaceEnabled"] != true || patchedSkillA["installScope"] != "tenant" {
		t.Fatalf("unexpected patched inherited skill DTO: %#v", patchedSkillA)
	}
	for _, ps := range h.enabledSpacePromptSkills(ctx, "tenant", agentA) {
		if ps.Name == "find-skills" {
			t.Fatalf("disabled per-Agent override skill still in Agent A prompt skills")
		}
	}
	if _, err := h.runSkillTool(ctx, "tenant", spaceID, agentA, "read_skill", json.RawMessage(`{"name":"find-skills"}`)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound reading disabled skill on Agent A, got %v", err)
	}
	// Sibling Agent B still sees find-skills enabled!
	foundOnB := false
	for _, ps := range h.enabledSpacePromptSkills(ctx, "tenant", agentB) {
		if ps.Name == "find-skills" {
			foundOnB = true
		}
	}
	if !foundOnB {
		t.Fatalf("Agent A skill override affected sibling Agent B!")
	}
	if _, err := h.runSkillTool(ctx, "tenant", spaceID, agentB, "read_skill", json.RawMessage(`{"name":"find-skills"}`)); err != nil {
		t.Fatalf("Agent B should still read find-skills: %v", err)
	}

	// Inherited skills cannot be deleted at Agent scope.
	if code, _ := doJSON(t, client, http.MethodDelete, server.URL+"/api/agents/"+agentA+"/skills/"+globalSkillID, token, nil); code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting inherited skill at Agent scope, got %d", code)
	}

	// Installing an already Space-wide skill at Agent scope must NOT steal it from Space or sibling Agent B!
	disabled := false
	code, _ = doJSON(t, client, http.MethodPost, server.URL+"/api/skills/install", token, map[string]any{
		"scope":   "agent",
		"agentId": agentA,
		"skillId": spaceSkillID,
		"enabled": disabled,
	})
	if code != http.StatusCreated {
		t.Fatalf("install existing space skill at agent scope failed: %d", code)
	}
	_, spaceSkillsAfter := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceID+"/skills", token, nil)
	if _, stillInSpace := findSkillInList(spaceSkillsAfter["skills"].([]any), "space-shared-guide"); !stillInSpace {
		t.Fatalf("Agent install stole existing Space-wide skill into AgentOnly!")
	}
	if _, err := h.runSkillTool(ctx, "tenant", spaceID, agentB, "read_skill", json.RawMessage(`{"name":"space-shared-guide"}`)); err != nil {
		t.Fatalf("Agent B lost access to Space-wide skill after Agent A install call: %v", err)
	}

	// Verify Agent-exclusive skill lives in agent_skills at /agents/<agentId>/skills/<name> (NOT in space_skills or /skills/<name>).
	var agentSkillCount, spacePrivateLeakCount int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM agent_skills WHERE tenant_id='tenant' AND agent_id=? AND name='alpha-private-skill'`, agentA).Scan(&agentSkillCount); err != nil || agentSkillCount != 1 {
		t.Fatalf("expected 1 agent_skills row for alpha-private-skill, got count=%d err=%v", agentSkillCount, err)
	}
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM space_skills WHERE tenant_id='tenant' AND name='alpha-private-skill'`).Scan(&spacePrivateLeakCount); err != nil || spacePrivateLeakCount != 0 {
		t.Fatalf("expected 0 space_skills rows for Agent-only skill, got count=%d err=%v", spacePrivateLeakCount, err)
	}
	alphaPrivateFSPath := filepath.Join(os.Getenv("ZAKURA_WORKSPACE_ROOT"), "tenant", spaceID, "agents", agentA, "skills", "alpha-private-skill", "SKILL.md")
	if _, err := os.Stat(alphaPrivateFSPath); err != nil {
		t.Fatalf("expected Agent skill staged at %s: %v", alphaPrivateFSPath, err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("ZAKURA_WORKSPACE_ROOT"), "tenant", spaceID, "skills", "alpha-private-skill")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Agent-only skill must NOT stage under /skills/<name>, err=%v", err)
	}

	// Independent per-Agent installations in agent_skills (/agents/<agentId>/skills/<name>):
	code, twoAgentOut := doJSON(t, client, http.MethodPost, server.URL+"/api/skills/install", token, map[string]any{
		"scope":       "agent",
		"agentId":     agentA,
		"name":        "dual-agent-skill",
		"title":       "Dual Agent Skill",
		"description": "Installed on A and B individually",
		"files":       []map[string]any{{"path": "SKILL.md", "content": "---\nname: dual-agent-skill\n---\nDual"}},
	})
	if code != http.StatusCreated {
		t.Fatalf("install dual-agent-skill on A: %d %#v", code, twoAgentOut)
	}
	dualSkillID := twoAgentOut["skills"].([]any)[0].(map[string]any)["id"].(string)
	code, _ = doJSON(t, client, http.MethodPost, server.URL+"/api/skills/install", token, map[string]any{
		"scope":   "agent",
		"agentId": agentB,
		"skillId": dualSkillID,
	})
	if code != http.StatusCreated {
		t.Fatalf("install dual-agent-skill on B: %d", code)
	}
	dualPathA := filepath.Join(os.Getenv("ZAKURA_WORKSPACE_ROOT"), "tenant", spaceID, "agents", agentA, "skills", "dual-agent-skill", "SKILL.md")
	dualPathB := filepath.Join(os.Getenv("ZAKURA_WORKSPACE_ROOT"), "tenant", spaceID, "agents", agentB, "skills", "dual-agent-skill", "SKILL.md")
	if _, err := os.Stat(dualPathA); err != nil {
		t.Fatalf("expected Agent A dual-agent-skill at %s: %v", dualPathA, err)
	}
	if _, err := os.Stat(dualPathB); err != nil {
		t.Fatalf("expected Agent B dual-agent-skill at %s: %v", dualPathB, err)
	}
	// Delete from A -> A's /agents/<agentA>/skills/dual-agent-skill is removed while B's remains intact!
	if code, _ := doJSON(t, client, http.MethodDelete, server.URL+"/api/agents/"+agentA+"/skills/"+dualSkillID, token, nil); code != http.StatusOK {
		t.Fatalf("delete dual-agent-skill from A failed: %d", code)
	}
	if _, err := os.Stat(filepath.Dir(dualPathA)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected Agent A dual-agent-skill directory removed, err=%v", err)
	}
	if _, err := h.runSkillTool(ctx, "tenant", spaceID, agentB, "read_skill", json.RawMessage(`{"name":"dual-agent-skill"}`)); err != nil {
		t.Fatalf("Agent B lost dual-agent-skill when Agent A uninstalled: %v", err)
	}
	if _, err := os.Stat(dualPathB); err != nil {
		t.Fatalf("expected Agent B dual-agent-skill files to remain while Agent B still owns it: %v", err)
	}
	if code, _ := doJSON(t, client, http.MethodDelete, server.URL+"/api/agents/"+agentB+"/skills/"+dualSkillID, token, nil); code != http.StatusOK {
		t.Fatalf("delete dual-agent-skill from B failed: %d", code)
	}
	if _, err := os.Stat(filepath.Dir(dualPathB)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected Agent B dual-agent-skill directory removed after Agent B deleted it, err=%v", err)
	}

	// Installing alpha-private-skill at Space level makes it Space-owned without leaking into Agent B's default Agent-owned list!
	code, promoteOut := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces/"+spaceID+"/skills/install", token, map[string]any{
		"skillId": agentPrivateSkillID,
	})
	if code != http.StatusCreated {
		t.Fatalf("promote alpha-private-skill to Space: %d %#v", code, promoteOut)
	}
	_, spaceSkillsPromoted := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceID+"/skills", token, nil)
	if dto, ok := findSkillInList(spaceSkillsPromoted["skills"].([]any), "alpha-private-skill"); !ok || dto["installScope"] != "space" {
		t.Fatalf("expected promoted skill in Space list with installScope=space, got %#v", dto)
	}
	_, listBOwned := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentB+"/skills", token, nil)
	if len(listBOwned["skills"].([]any)) != 0 {
		t.Fatalf("expected sibling Agent B default owned list to remain empty, got %#v", listBOwned)
	}
	_, listBPromoted := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentB+"/skills?includeInherited=1", token, nil)
	if dto, ok := findSkillInList(listBPromoted["skills"].([]any), "alpha-private-skill"); !ok || dto["installScope"] != "space" {
		t.Fatalf("expected sibling Agent B to inherit promoted Space skill under includeInherited=1, got %#v", dto)
	}
}

func TestAgentScopedMCPServersSiblingIsolationAndPerAgentOverrides(t *testing.T) {
	d := testDeps(t)
	token := seedTenant(t, d, "tenant")

	makeUpstream := func(toolName string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req rpcEnvelope
			_ = json.NewDecoder(r.Body).Decode(&req)
			result := any(map[string]any{})
			switch req.Method {
			case "initialize":
				result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": toolName, "version": "1.0"}}
			case "tools/list":
				result = map[string]any{"tools": []map[string]any{{"name": toolName, "description": toolName + " tool", "inputSchema": map[string]any{"type": "object"}}}}
			case "tools/call":
				result = map[string]any{"content": []map[string]any{{"type": "text", "text": "called:" + toolName}}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}))
	}
	globalUpstream := makeUpstream("global_tool")
	defer globalUpstream.Close()
	spaceUpstream := makeUpstream("space_tool")
	defer spaceUpstream.Close()
	agentUpstream := makeUpstream("alpha_secret_tool")
	defer agentUpstream.Close()

	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()

	code, sp := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Default", "slug": "default"})
	if code != http.StatusCreated {
		t.Fatalf("create space: %d %#v", code, sp)
	}
	spaceID := sp["id"].(string)

	code, agA := doJSON(t, client, http.MethodPost, server.URL+"/api/agents", token, map[string]any{"name": "Alpha", "spaceId": spaceID})
	if code != http.StatusCreated {
		t.Fatalf("create agent A: %d %#v", code, agA)
	}
	agentA := agA["id"].(string)

	code, agB := doJSON(t, client, http.MethodPost, server.URL+"/api/agents", token, map[string]any{"name": "Beta", "spaceId": spaceID})
	if code != http.StatusCreated {
		t.Fatalf("create agent B: %d %#v", code, agB)
	}
	agentB := agB["id"].(string)

	keyA := seedAgentAPIKey(t, d, "tenant", spaceID, agentA)
	keyB := seedAgentAPIKey(t, d, "tenant", spaceID, agentB)

	// Validation: installScope="agent" requires exactly one agentId.
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":         "Missing Agent",
		"url":          agentUpstream.URL,
		"installScope": "agent",
	}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 when agentId missing for installScope=agent, got %d", code)
	}
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":         "Multi Agent",
		"url":          agentUpstream.URL,
		"installScope": "agent",
		"agentIds":     []string{agentA, agentB},
	}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 when multiple agentIds supplied for installScope=agent, got %d", code)
	}

	// Install Tenant-global MCP, Space MCP, Agent A HTTP MCP, and Agent A Stdio MCP.
	code, globalImp := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":         "Global MCP",
		"url":          globalUpstream.URL,
		"installScope": "tenant",
	})
	if code != http.StatusCreated {
		t.Fatalf("import global MCP: %d %#v", code, globalImp)
	}
	globalMcpID := globalImp["instance"].(map[string]any)["id"].(string)

	code, spaceImp := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":    "Space MCP",
		"url":     spaceUpstream.URL,
		"spaceId": spaceID,
	})
	if code != http.StatusCreated {
		t.Fatalf("import space MCP: %d %#v", code, spaceImp)
	}
	spaceMcpID := spaceImp["instance"].(map[string]any)["id"].(string)

	code, agentImp := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":         "Alpha Private MCP",
		"url":          agentUpstream.URL,
		"installScope": "agent",
		"agentId":      agentA,
	})
	if code != http.StatusCreated || agentImp["installScope"] != "agent" || agentImp["ownerAgentId"] != agentA {
		t.Fatalf("import agent HTTP MCP: %d %#v", code, agentImp)
	}
	agentMcpInst := agentImp["instance"].(map[string]any)
	agentMcpID := agentMcpInst["id"].(string)
	if agentMcpInst["installScope"] != "agent" || agentMcpInst["ownerAgentId"] != agentA || agentMcpInst["ownerSpaceId"] != spaceID {
		t.Fatalf("unexpected agent MCP DTO: %#v", agentMcpInst)
	}
	if bound := stringSliceFromAny(agentMcpInst["boundSpaceIds"]); len(bound) != 0 {
		t.Fatalf("Agent-private MCP must NOT have Space-wide agent_bindings, got %v", bound)
	}

	startFalse := false
	code, agentStdioImp := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import-stdio", token, map[string]any{
		"name":         "Alpha Stdio MCP",
		"command":      "npx",
		"args":         []string{"-y", "@demo/mcp"},
		"installScope": "agent",
		"agentId":      agentA,
		"start":        startFalse,
	})
	if code != http.StatusCreated || agentStdioImp["installScope"] != "agent" || agentStdioImp["ownerAgentId"] != agentA {
		t.Fatalf("import agent Stdio MCP: %d %#v", code, agentStdioImp)
	}
	agentStdioID := agentStdioImp["instance"].(map[string]any)["id"].(string)

	// Immutability check on ownerAgentId via PATCH /api/instances/{id}.
	if code, _ := doJSON(t, client, http.MethodPatch, server.URL+"/api/instances/"+agentMcpID, token, map[string]any{
		"config": map[string]any{"ownerAgentId": agentB},
	}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 mutating ownerAgentId, got %d", code)
	}
	// Agent-private MCP cannot be bound Space-wide via POST /api/spaces/{id}/bindings.
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces/"+spaceID+"/bindings", token, map[string]any{"instanceId": agentMcpID}); code != http.StatusBadRequest {
		t.Fatalf("expected 400 binding Agent-private MCP to Space, got %d", code)
	}

	// Authorization check: Agent A key can read /api/agents/{agentA}/mcp, Agent B key gets 404.
	if code, _ := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/mcp", keyA, nil); code != http.StatusOK {
		t.Fatalf("expected 200 for Agent A key on own /mcp, got %d", code)
	}
	if code, _ := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/mcp", keyB, nil); code != http.StatusNotFound {
		t.Fatalf("expected 404 for sibling Agent B key on Agent A /mcp, got %d", code)
	}
	h := &handler{deps: d, store: NewStore(d)}
	h.service = NewService(h.store)
	instRecord, err := h.getInstance(context.Background(), "tenant", agentMcpID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.authorizeInstanceOwner(context.Background(), httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: spaceID, AgentID: agentB}, instRecord); err == nil {
		t.Fatalf("expected authorizeInstanceOwner to reject sibling Agent B key on Agent A MCP")
	}
	if err := h.authorizeInstanceOwner(context.Background(), httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: spaceID, AgentID: agentA}, instRecord); err != nil {
		t.Fatalf("expected authorizeInstanceOwner to allow Agent A key on own MCP, got %v", err)
	}

	// Default GET /api/agents/{agentA}/mcp lists ONLY Agent-owned MCPs (Agent HTTP enabled: true, Agent Stdio stopped -> enabled: false).
	code, mcpListA := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/mcp", token, nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/agents/%s/mcp: %d %#v", agentA, code, mcpListA)
	}
	itemsA := mcpListA["instances"].([]any)
	if len(itemsA) != 2 {
		t.Fatalf("expected ONLY 2 Agent-owned MCP instances for Agent A by default, got %d: %#v", len(itemsA), itemsA)
	}
	if dto, ok := findInstanceInList(itemsA, agentMcpID); !ok || dto["installScope"] != "agent" || dto["ownerAgentId"] != agentA || dto["enabled"] != true || dto["spaceBound"] != false {
		t.Fatalf("unexpected Agent A HTTP MCP entry: %#v", dto)
	}
	if dto, ok := findInstanceInList(itemsA, agentStdioID); !ok || dto["installScope"] != "agent" || dto["ownerAgentId"] != agentA || dto["enabled"] != false {
		t.Fatalf("unexpected Agent A Stdio MCP entry: %#v", dto)
	}
	if _, leaked := findInstanceInList(itemsA, spaceMcpID); leaked {
		t.Fatalf("Space MCP leaked into default GET /api/agents/%s/mcp!", agentA)
	}
	if _, leaked := findInstanceInList(itemsA, globalMcpID); leaked {
		t.Fatalf("Global MCP leaked into default GET /api/agents/%s/mcp!", agentA)
	}

	// ?includeInherited=1 returns Global + Space + Agent MCPs (4 total).
	code, mcpListAInherited := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/mcp?includeInherited=1", token, nil)
	if code != http.StatusOK || len(mcpListAInherited["instances"].([]any)) != 4 {
		t.Fatalf("expected 4 MCP instances for Agent A with includeInherited=1, got %d: %#v", code, mcpListAInherited)
	}

	// Sibling Agent B default list MUST be empty (0 Agent-owned MCPs), and includeInherited=1 has 2 inherited MCPs without Agent A's MCPs!
	code, mcpListB := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentB+"/mcp", token, nil)
	if code != http.StatusOK || len(mcpListB["instances"].([]any)) != 0 {
		t.Fatalf("expected 0 owned MCPs for Agent B by default, got %d %#v", code, mcpListB)
	}
	code, mcpListBInherited := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentB+"/mcp?includeInherited=1", token, nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/agents/%s/mcp?includeInherited=1: %d %#v", agentB, code, mcpListBInherited)
	}
	itemsB := mcpListBInherited["instances"].([]any)
	if len(itemsB) != 2 {
		t.Fatalf("expected only 2 inherited MCPs for Agent B under includeInherited=1, got %d: %#v", len(itemsB), itemsB)
	}
	if _, leaked := findInstanceInList(itemsB, agentMcpID); leaked {
		t.Fatalf("Agent A HTTP MCP leaked to Agent B!")
	}

	// Space-level inventory & providers MUST NOT include Agent A's private MCPs!
	code, spaceInv := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceID+"/mcp/inventory", token, nil)
	if code != http.StatusOK || len(spaceInv["instances"].([]any)) != 2 {
		t.Fatalf("expected Space inventory without agentId to have only 2 Space-wide MCPs, got %d %#v", code, spaceInv)
	}
	code, agentInvA := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceID+"/mcp/inventory?agentId="+agentA, token, nil)
	if code != http.StatusOK || len(agentInvA["instances"].([]any)) != 4 {
		t.Fatalf("expected Space inventory with ?agentId=agentA to have 4 MCPs, got %d %#v", code, agentInvA)
	}
	code, spaceProvs := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+spaceID+"/providers", token, nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/spaces/%s/providers: %d %#v", spaceID, code, spaceProvs)
	}
	provInstances := spaceProvs["mcp"].(map[string]any)["instances"].([]any)
	if _, leaked := findInstanceInList(provInstances, agentMcpID); leaked {
		t.Fatalf("Agent-private MCP leaked into Space providers list: %#v", provInstances)
	}

	// Runtime tool catalog, /api/mcp/tools, composer, and /api/mcp/call isolation!
	ctx := context.Background()
	toolsA := h.agentMCPCatalogTools(ctx, "tenant", agentA, spaceID)
	toolNamesA := []string{}
	for _, tool := range toolsA {
		toolNamesA = append(toolNamesA, tool.LocalName)
	}
	if !slices.Contains(toolNamesA, "global_tool") || !slices.Contains(toolNamesA, "space_tool") || !slices.Contains(toolNamesA, "alpha_secret_tool") {
		t.Fatalf("Agent A catalog tools missing expected MCP tools: %v", toolNamesA)
	}

	toolsB := h.agentMCPCatalogTools(ctx, "tenant", agentB, spaceID)
	for _, tool := range toolsB {
		if tool.LocalName == "alpha_secret_tool" {
			t.Fatalf("Agent A private MCP tool leaked into Agent B catalog: %#v", toolsB)
		}
	}

	code, httpToolsA := doArray(t, client, http.MethodGet, server.URL+"/api/mcp/tools?spaceId="+spaceID+"&agentId="+agentA, token)
	if code != http.StatusOK || len(httpToolsA) != 3 {
		t.Fatalf("expected 3 MCP tools for Agent A via /api/mcp/tools, got %d %#v", code, httpToolsA)
	}
	code, httpToolsB := doArray(t, client, http.MethodGet, server.URL+"/api/mcp/tools?spaceId="+spaceID+"&agentId="+agentB, token)
	if code != http.StatusOK || len(httpToolsB) != 2 {
		t.Fatalf("expected 2 MCP tools for Agent B via /api/mcp/tools, got %d %#v", code, httpToolsB)
	}
	code, httpToolsSpace := doArray(t, client, http.MethodGet, server.URL+"/api/mcp/tools?spaceId="+spaceID, token)
	if code != http.StatusOK || len(httpToolsSpace) != 2 {
		t.Fatalf("expected 2 Space-wide MCP tools via /api/mcp/tools, got %d %#v", code, httpToolsSpace)
	}

	// /api/mcp/call allowed for Agent A, blocked (404) for sibling Agent B and Space-wide call.
	if code, callOut := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/call", token, map[string]any{
		"spaceId":    spaceID,
		"agentId":    agentA,
		"instanceId": agentMcpID,
		"toolName":   "alpha_secret_tool",
		"arguments":  map[string]any{},
	}); code != http.StatusOK || callOut["ok"] != true {
		t.Fatalf("expected Agent A /api/mcp/call on own MCP to succeed: %d %#v", code, callOut)
	}
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/call", token, map[string]any{
		"spaceId":    spaceID,
		"agentId":    agentB,
		"instanceId": agentMcpID,
		"toolName":   "alpha_secret_tool",
		"arguments":  map[string]any{},
	}); code != http.StatusNotFound {
		t.Fatalf("expected 404 when sibling Agent B calls Agent A private MCP, got %d", code)
	}
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/call", token, map[string]any{
		"spaceId":    spaceID,
		"instanceId": agentMcpID,
		"toolName":   "alpha_secret_tool",
		"arguments":  map[string]any{},
	}); code != http.StatusNotFound {
		t.Fatalf("expected 404 when Space-level call targets Agent A private MCP without agentId, got %d", code)
	}

	// Per-Agent MCP toggle: disable Global MCP for Agent A without affecting Agent B or Space!
	if code, _ := doJSON(t, client, http.MethodPatch, server.URL+"/api/agents/"+agentB+"/mcp/"+agentMcpID, token, map[string]any{"enabled": false}); code != http.StatusNotFound {
		t.Fatalf("expected 404 when Agent B tries to toggle Agent A private MCP, got %d", code)
	}
	code, toggleOut := doJSON(t, client, http.MethodPatch, server.URL+"/api/agents/"+agentA+"/mcp/"+globalMcpID, token, map[string]any{"enabled": false})
	if code != http.StatusOK || toggleOut["ok"] != true || toggleOut["enabled"] != false {
		t.Fatalf("PATCH disable Global MCP on Agent A: %d %#v", code, toggleOut)
	}

	_, mcpListAAfter := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/mcp?includeInherited=1", token, nil)
	if dto, ok := findInstanceInList(mcpListAAfter["instances"].([]any), globalMcpID); !ok || dto["enabled"] != false || dto["agentDisabled"] != true {
		t.Fatalf("expected Global MCP disabled on Agent A DTO: %#v", dto)
	}
	for _, tool := range h.agentMCPCatalogTools(ctx, "tenant", agentA, spaceID) {
		if tool.InstanceID == globalMcpID || tool.LocalName == "global_tool" {
			t.Fatalf("disabled Global MCP still exposed in Agent A catalog tools: %#v", tool)
		}
	}
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/call", token, map[string]any{
		"spaceId":    spaceID,
		"agentId":    agentA,
		"instanceId": globalMcpID,
		"toolName":   "global_tool",
		"arguments":  map[string]any{},
	}); code != http.StatusNotFound {
		t.Fatalf("expected 404 calling disabled Global MCP for Agent A, got %d", code)
	}
	_, compA := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agentA+"/cloud/composer", token, nil)
	for _, rawGroup := range compA["groups"].([]any) {
		if rawGroup.(map[string]any)["id"] == "mcp:"+globalMcpID {
			t.Fatalf("disabled Global MCP still present in Agent A composer")
		}
	}

	// Verify sibling Agent B STILL sees and can call Global MCP (and Space MCP remains untouched)!
	foundGlobalOnB := false
	for _, tool := range h.agentMCPCatalogTools(ctx, "tenant", agentB, spaceID) {
		if tool.InstanceID == globalMcpID && tool.LocalName == "global_tool" {
			foundGlobalOnB = true
		}
		if tool.InstanceID == spaceMcpID && tool.LocalName != "space_tool" {
			t.Fatalf("unexpected space tool on Agent B: %#v", tool)
		}
	}
	if !foundGlobalOnB {
		t.Fatalf("Agent A MCP disable leaked to sibling Agent B!")
	}
	if code, _ := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/call", token, map[string]any{
		"spaceId":    spaceID,
		"agentId":    agentB,
		"instanceId": globalMcpID,
		"toolName":   "global_tool",
		"arguments":  map[string]any{},
	}); code != http.StatusOK {
		t.Fatalf("expected Agent B /api/mcp/call on Global MCP to still succeed, got %d", code)
	}

	// Re-enable Global MCP on Agent A and verify it returns!
	code, toggleOut = doJSON(t, client, http.MethodPatch, server.URL+"/api/agents/"+agentA+"/mcp/"+globalMcpID, token, map[string]any{"enabled": true})
	if code != http.StatusOK || toggleOut["enabled"] != true {
		t.Fatalf("re-enable Global MCP on Agent A: %d %#v", code, toggleOut)
	}
	code, httpToolsAReenabled := doArray(t, client, http.MethodGet, server.URL+"/api/mcp/tools?spaceId="+spaceID+"&agentId="+agentA, token)
	if code != http.StatusOK || len(httpToolsAReenabled) != 3 {
		t.Fatalf("expected 3 MCP tools after re-enabling Global MCP on Agent A, got %d %#v", code, httpToolsAReenabled)
	}
}

func TestUnifiedScopedMCPSymmetricVisibilityCustomSlugsAndSpaceToggle(t *testing.T) {
	d := testDeps(t)
	token := seedTenant(t, d, "tenant")

	makeUpstream := func(toolName string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req rpcEnvelope
			_ = json.NewDecoder(r.Body).Decode(&req)
			result := any(map[string]any{})
			switch req.Method {
			case "initialize":
				result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": toolName, "version": "1.0"}}
			case "tools/list":
				result = map[string]any{"tools": []map[string]any{{"name": toolName, "description": toolName + " tool", "inputSchema": map[string]any{"type": "object"}}}}
			case "tools/call":
				result = map[string]any{"content": []map[string]any{{"type": "text", "text": "ok:" + toolName}}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}))
	}
	deepwikiUp := makeUpstream("ask_question")
	defer deepwikiUp.Close()
	githubUp := makeUpstream("list_prs")
	defer githubUp.Close()
	agentSlackUp := makeUpstream("post_message")
	defer agentSlackUp.Close()

	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()

	code, sp1 := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Space One", "slug": "default"})
	if code != http.StatusCreated {
		t.Fatalf("create space1: %d %#v", code, sp1)
	}
	space1 := sp1["id"].(string)

	code, sp2 := doJSON(t, client, http.MethodPost, server.URL+"/api/spaces", token, map[string]any{"name": "Space Two"})
	if code != http.StatusCreated {
		t.Fatalf("create space2: %d %#v", code, sp2)
	}
	space2 := sp2["id"].(string)

	code, ag1 := doJSON(t, client, http.MethodPost, server.URL+"/api/agents", token, map[string]any{"name": "Agent One", "spaceId": space1})
	if code != http.StatusCreated {
		t.Fatalf("create agent1: %d %#v", code, ag1)
	}
	agent1 := ag1["id"].(string)

	// 1. Install custom-slug Tenant MCP ("deepwiki"), Space MCP ("github"), Space stdio MCP ("filesystem"), and Agent MCP ("slack").
	code, dwOut := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":         "DeepWiki",
		"slug":         "deepwiki",
		"url":          deepwikiUp.URL,
		"installScope": "tenant",
	})
	if code != http.StatusCreated {
		t.Fatalf("import deepwiki: %d %#v", code, dwOut)
	}
	deepwikiID := dwOut["instance"].(map[string]any)["id"].(string)

	code, ghOut := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":    "GitHub",
		"slug":    "github",
		"url":     githubUp.URL,
		"spaceId": space1,
	})
	if code != http.StatusCreated {
		t.Fatalf("import github: %d %#v", code, ghOut)
	}
	githubID := ghOut["instance"].(map[string]any)["id"].(string)

	startFalse := false
	code, fsOut := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import-stdio", token, map[string]any{
		"name":    "Filesystem",
		"slug":    "filesystem",
		"command": "npx",
		"args":    []string{"-y", "@modelcontextprotocol/server-filesystem", "/workspace"},
		"spaceId": space1,
		"start":   startFalse,
	})
	if code != http.StatusCreated {
		t.Fatalf("import filesystem stdio: %d %#v", code, fsOut)
	}
	filesystemID := fsOut["instance"].(map[string]any)["id"].(string)

	code, slOut := doJSON(t, client, http.MethodPost, server.URL+"/api/mcp/import", token, map[string]any{
		"name":         "Slack Private",
		"slug":         "slack",
		"url":          agentSlackUp.URL,
		"installScope": "agent",
		"agentId":      agent1,
	})
	if code != http.StatusCreated {
		t.Fatalf("import slack agent MCP: %d %#v", code, slOut)
	}
	slackAgentID := slOut["instance"].(map[string]any)["id"].(string)

	// Also seed a legacy MCP row without ownerSpaceId in config_json and 0 bindings to prove authorizeStoredMCPInstance never drops it for console users!
	now := runtimeTimeString(d.Clock())
	if _, err := d.DB.Exec(`INSERT INTO component_instances(id,tenant_id,component_type,component_ref,name,config_json,secret_json,status,created_at,updated_at) VALUES('legacy-unbound','tenant','mcp','sentry','Sentry Legacy','{"url":"https://example.com/mcp"}','{}','stopped',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}

	// Verify first-class SQL columns on component_instances.
	var colScope, colSpace, colAgent string
	if err := d.DB.QueryRow(`SELECT install_scope, COALESCE(owner_space_id,''), COALESCE(owner_agent_id,'') FROM component_instances WHERE id=?`, slackAgentID).Scan(&colScope, &colSpace, &colAgent); err != nil {
		t.Fatal(err)
	}
	if colScope != "agent" || colSpace != space1 || colAgent != agent1 {
		t.Fatalf("expected canonical columns agent/%s/%s, got %s/%s/%s", space1, agent1, colScope, colSpace, colAgent)
	}

	// 2. Verify GET /api/instances includes all 5 MCPs with type="mcp" and kind="http"|"stdio" (none dropped!).
	code, allInstances := doArray(t, client, http.MethodGet, server.URL+"/api/instances", token)
	if code != http.StatusOK || len(allInstances) != 5 {
		t.Fatalf("expected all 5 MCP instances in GET /api/instances, got code=%d len=%d %#v", code, len(allInstances), allInstances)
	}
	for _, raw := range allInstances {
		m := raw.(map[string]any)
		if m["type"] != "mcp" {
			t.Fatalf("instanceDTO missing type=mcp: %#v", m)
		}
		expectedKind := "http"
		if m["id"] == filesystemID {
			expectedKind = "stdio"
		}
		if m["kind"] != expectedKind {
			t.Fatalf("instance %v expected kind=%s, got %#v", m["id"], expectedKind, m["kind"])
		}
	}

	// 3. Verify GET /api/mcp/instances returns ONLY Tenant-scoped MCP ("deepwiki").
	code, tenantMCP := doJSON(t, client, http.MethodGet, server.URL+"/api/mcp/instances", token, nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/mcp/instances: %d %#v", code, tenantMCP)
	}
	tenantList := tenantMCP["instances"].([]any)
	if len(tenantList) != 1 || tenantList[0].(map[string]any)["id"] != deepwikiID || tenantList[0].(map[string]any)["slug"] != "deepwiki" {
		t.Fatalf("expected only deepwiki in GET /api/mcp/instances, got %#v", tenantList)
	}

	// 4. Verify strict per-scope ownership by default on GET /api/spaces/{space1}/mcp and GET /api/agents/{agent1}/mcp,
	// and effective union when ?includeInherited=1 is passed!
	code, sp1MCP := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+space1+"/mcp", token, nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/spaces/%s/mcp: %d %#v", space1, code, sp1MCP)
	}
	sp1Items := sp1MCP["instances"].([]any)
	if len(sp1Items) != 2 {
		t.Fatalf("expected ONLY 2 Space-owned MCPs (github, filesystem) in Space 1 by default, got %d: %#v", len(sp1Items), sp1Items)
	}
	for _, wantID := range []string{githubID, filesystemID} {
		if _, ok := findInstanceInList(sp1Items, wantID); !ok {
			t.Fatalf("Space 1 missing expected Space-owned MCP %s: %#v", wantID, sp1Items)
		}
	}
	if _, leaked := findInstanceInList(sp1Items, deepwikiID); leaked {
		t.Fatalf("Tenant-global deepwiki MCP leaked into default GET /api/spaces/%s/mcp!", space1)
	}
	if _, leaked := findInstanceInList(sp1Items, slackAgentID); leaked {
		t.Fatalf("Agent-private slack MCP leaked into GET /api/spaces/%s/mcp!", space1)
	}

	code, ag1MCP := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agent1+"/mcp", token, nil)
	if code != http.StatusOK || len(ag1MCP["instances"].([]any)) != 1 || ag1MCP["instances"].([]any)[0].(map[string]any)["id"] != slackAgentID {
		t.Fatalf("expected ONLY 1 Agent-owned MCP (slack) on Agent 1 by default, got %d %#v", code, ag1MCP)
	}

	code, ag1Inherited := doJSON(t, client, http.MethodGet, server.URL+"/api/agents/"+agent1+"/mcp?includeInherited=1", token, nil)
	if code != http.StatusOK || len(ag1Inherited["instances"].([]any)) != 4 {
		t.Fatalf("expected 4 MCPs (3 Space/Tenant + 1 Agent) on Agent 1 with includeInherited=1, got %d %#v", code, ag1Inherited)
	}

	// 5. Toggle Space-scoped "github" AND Tenant-scoped "deepwiki" to enabled=false in Space 1:
	// MUST unmount from runtime in Space 1, Space-owned "github" MUST NOT vanish from GET /api/spaces/{space1}/mcp, and "deepwiki" MUST remain active in Space 2!
	for _, toggleID := range []string{githubID, deepwikiID} {
		code, pOut := doJSON(t, client, http.MethodPatch, server.URL+"/api/spaces/"+space1+"/mcp/"+toggleID, token, map[string]any{"enabled": false})
		if code != http.StatusOK || pOut["enabled"] != false {
			t.Fatalf("PATCH disable %s in Space 1: %d %#v", toggleID, code, pOut)
		}
	}

	code, sp1OwnedAfterDisable := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+space1+"/mcp", token, nil)
	if code != http.StatusOK || len(sp1OwnedAfterDisable["instances"].([]any)) != 2 {
		t.Fatalf("disabled Space-owned MCP vanished from GET /api/spaces/%s/mcp! got %#v", space1, sp1OwnedAfterDisable)
	}
	code, sp1AfterDisable := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+space1+"/mcp?includeInherited=1", token, nil)
	if code != http.StatusOK || len(sp1AfterDisable["instances"].([]any)) != 3 {
		t.Fatalf("disabled MCPs vanished from GET /api/spaces/%s/mcp?includeInherited=1! got %#v", space1, sp1AfterDisable)
	}
	for _, toggleID := range []string{githubID, deepwikiID} {
		dto, ok := findInstanceInList(sp1AfterDisable["instances"].([]any), toggleID)
		if !ok || dto["bound"] != false || dto["enabled"] != false {
			t.Fatalf("expected %s to remain listed with bound=false, enabled=false, got %#v", toggleID, dto)
		}
	}

	// Runtime tools in Space 1 are now 0, while Space 2 still has "deepwiki" bound and active!
	code, sp1Tools := doArray(t, client, http.MethodGet, server.URL+"/api/mcp/tools?spaceId="+space1, token)
	if code != http.StatusOK || len(sp1Tools) != 0 {
		t.Fatalf("expected 0 active MCP tools in Space 1 after disabling github & deepwiki, got %d %#v", code, sp1Tools)
	}
	code, sp2Tools := doArray(t, client, http.MethodGet, server.URL+"/api/mcp/tools?spaceId="+space2, token)
	if code != http.StatusOK || len(sp2Tools) != 1 || sp2Tools[0].(map[string]any)["providerId"] != "deepwiki" {
		t.Fatalf("expected deepwiki to remain active in Space 2, got %d %#v", code, sp2Tools)
	}

	// Re-enable "github" in Space 1 and verify it re-binds and exposes tools immediately!
	code, reOut := doJSON(t, client, http.MethodPatch, server.URL+"/api/spaces/"+space1+"/mcp/"+githubID, token, map[string]any{"enabled": true})
	if code != http.StatusOK || reOut["enabled"] != true {
		t.Fatalf("PATCH re-enable github in Space 1: %d %#v", code, reOut)
	}
	code, sp1Reenabled := doJSON(t, client, http.MethodGet, server.URL+"/api/spaces/"+space1+"/mcp", token, nil)
	if ghDTO, ok := findInstanceInList(sp1Reenabled["instances"].([]any), githubID); !ok || ghDTO["bound"] != true || ghDTO["enabled"] != true {
		t.Fatalf("expected github bound=true, enabled=true after re-enabling, got %#v", ghDTO)
	}
	code, sp1ToolsAfter := doArray(t, client, http.MethodGet, server.URL+"/api/mcp/tools?spaceId="+space1, token)
	if code != http.StatusOK || len(sp1ToolsAfter) != 1 || sp1ToolsAfter[0].(map[string]any)["providerId"] != "github" {
		t.Fatalf("expected github tool active again in Space 1, got %d %#v", code, sp1ToolsAfter)
	}
}

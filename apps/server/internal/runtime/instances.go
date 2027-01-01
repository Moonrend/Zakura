// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Instance struct {
	ID           string          `json:"id"`
	AgentID      *string         `json:"agentId"`
	InstallScope string          `json:"installScope"`
	OwnerSpaceID *string         `json:"ownerSpaceId"`
	OwnerAgentID *string         `json:"ownerAgentId"`
	Type         string          `json:"type"`
	Ref          string          `json:"ref"`
	Name         string          `json:"name"`
	Config       json.RawMessage `json:"config"`
	Status       string          `json:"status"`
	LastError    *string         `json:"lastError"`
	CreatedAt    string          `json:"createdAt"`
	UpdatedAt    string          `json:"updatedAt"`
}

func (h *handler) registerInstances(r chi.Router) {
	r.Get("/instances", h.listInstances)
	r.Post("/instances", gated(perm.PluginsManage, h.createInstance))
	r.Get("/instances/{id}", h.getInstanceHTTP)
	r.Patch("/instances/{id}", gated(perm.PluginsManage, h.patchInstance))
	r.Delete("/instances/{id}", gated(perm.PluginsManage, h.deleteInstance))
	r.Post("/instances/{id}/start", gated(perm.PluginsManage, h.startInstance))
	r.Post("/instances/{id}/stop", gated(perm.PluginsManage, h.stopInstance))
	r.Post("/instances/{id}/rebuild", gated(perm.PluginsManage, h.rebuildInstance))
	r.Get("/instances/{id}/runtime", h.instanceRuntime)
	r.Get("/instances/reconcile", h.reconcileInstances)
	r.Post("/instances/reconcile", gated(perm.PluginsManage, h.reconcileInstances))
	r.Get("/spaces/{id}/bindings", h.listSpaceBindings)
	r.Post("/spaces/{id}/bindings", gated(perm.PluginsManage, h.createSpaceBinding))
	r.Delete("/spaces/{id}/bindings/{instanceId}", gated(perm.PluginsManage, h.deleteSpaceBinding))
	r.Get("/spaces/{id}/providers", h.spaceProviders)
	r.Put("/spaces/{id}/providers", gated(perm.PluginsManage, h.putSpaceProviders))
	r.Post("/agents/{id}/start", h.startAgent)
	r.Post("/agents/{id}/stop", h.stopAgent)
	r.Get("/agents/{id}/progress", h.agentProgress)
	r.Get("/containers", h.listContainers)
	r.Post("/containers/allocate", h.allocateContainer)
	r.Post("/containers/{id}/stop", h.stopContainer)
	r.Get("/instances/{id}/containers/{containerId}/logs", h.containerLogs)
}
func (h *handler) getInstance(ctx context.Context, tenant, id string) (Instance, error) {
	var c scopedMCPInstanceRow
	e := h.deps.Gorm.WithContext(ctx).Table("component_instances").Select(scopedMCPInstanceSelect).Where("tenant_id = ? AND id = ?", tenant, id).Take(&c).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return Instance{}, ErrNotFound
	}
	if e != nil {
		return Instance{}, e
	}
	return c.instance(), nil
}
func (h *handler) authorizeInstanceOwner(ctx context.Context, p httpx.Principal, instance Instance) error {
	if instance.Type == "mcp" {
		inst, e := h.getMCPInstance(ctx, p.TenantID, instance.ID)
		if e != nil {
			return e
		}
		owner, e := h.authorizeStoredMCPInstance(ctx, p, inst)
		if e != nil {
			return e
		}
		if !p.OAuth && (!p.APIKey || (p.SpaceID == "" && p.AgentID == "")) {
			return nil
		}
		if canonicalMCPInstallScope(inst.InstallScope, inst.Config, inst.AgentID, inst.OwnerAgentID) == "tenant" && owner == "" {
			return nil
		}
		targetAgent := canonicalMCPOwnerAgentID(inst.OwnerAgentID, inst.Config, inst.AgentID)
		return httpx.AuthorizeResource(ctx, h.deps, p, owner, targetAgent)
	}
	if instance.AgentID != nil && *instance.AgentID != "" {
		return httpx.AuthorizeResource(ctx, h.deps, p, "", *instance.AgentID)
	}
	if p.IsResourceBound() {
		return ErrNotFound
	}
	return nil
}

func canManageRuntimeLifecycle(p httpx.Principal) bool {
	if p.APIKey || p.IsResourceBound() {
		return false
	}
	return p.Can(perm.ComputersManage)
}

func (h *handler) mcpCredentialStatus(inst mcpInstance) map[string]any {
	hasToken := false
	hasClientSecret := false
	headerNames := []string{}
	envKeys := []string{}

	var cfg struct {
		EnvVars []string          `json:"environmentVariables"`
		Headers map[string]string `json:"headers"`
	}
	if len(inst.Config) > 0 && json.Unmarshal(inst.Config, &cfg) == nil {
		envKeys = append(envKeys, cfg.EnvVars...)
		for k, v := range cfg.Headers {
			if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
				headerNames = append(headerNames, k)
			}
		}
	}

	var envelope struct {
		Enc      string   `json:"enc"`
		HasToken bool     `json:"hasToken"`
		EnvVars  []string `json:"environmentVariables"`
	}
	if len(inst.Secret) > 0 && json.Unmarshal(inst.Secret, &envelope) == nil {
		if envelope.HasToken {
			hasToken = true
		}
		envKeys = append(envKeys, envelope.EnvVars...)
		if envelope.Enc != "" {
			if plain, err := openSecretBox(h.deps.Secret, "mcp:"+inst.ID, envelope.Enc); err == nil {
				var sec struct {
					Token            string            `json:"token"`
					APIKey           string            `json:"apiKey"`
					AccessToken      string            `json:"access_token"`
					AccessTokenCamel string            `json:"accessToken"`
					ClientSecret     string            `json:"clientSecret"`
					Headers          map[string]string `json:"headers"`
					Env              map[string]string `json:"env"`
				}
				if json.Unmarshal(plain, &sec) == nil {
					if strings.TrimSpace(sec.Token) != "" ||
						strings.TrimSpace(sec.APIKey) != "" ||
						strings.TrimSpace(sec.AccessToken) != "" ||
						strings.TrimSpace(sec.AccessTokenCamel) != "" {
						hasToken = true
					}
					if strings.TrimSpace(sec.ClientSecret) != "" {
						hasClientSecret = true
					}
					for k, v := range sec.Headers {
						if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
							headerNames = append(headerNames, k)
						}
					}
					for k, v := range sec.Env {
						if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
							envKeys = append(envKeys, k)
						}
					}
				}
			}
		}
	}

	headerNames = uniqueStrings(headerNames)
	envKeys = uniqueStrings(envKeys)
	return map[string]any{
		"hasToken":        hasToken,
		"hasHeaders":      len(headerNames) > 0,
		"headerNames":     headerNames,
		"hasClientSecret": hasClientSecret,
		"envKeys":         envKeys,
	}
}

func (h *handler) instanceDTO(ctx context.Context, tenant string, instance Instance, details bool) map[string]any {
	hasLastErr := instance.LastError != nil && strings.TrimSpace(*instance.LastError) != ""
	out := map[string]any{
		"id": instance.ID, "type": instance.Type, "name": instance.Name, "slug": instance.Ref, "providerId": instance.Ref,
		"status": instance.Status, "healthStatus": func() string {
			if (instance.Status == "running" || instance.Status == "ready") && !hasLastErr {
				return "healthy"
			}
			if instance.Status == "error" || hasLastErr {
				return "unhealthy"
			}
			return "unknown"
		}(),
		"lastError": instance.LastError, "createdAt": instance.CreatedAt, "updatedAt": instance.UpdatedAt,
	}
	config := map[string]any{}
	_ = json.Unmarshal(instance.Config, &config)
	out["config"] = redactConfig(config)
	if instance.Type == "mcp" {
		var public map[string]any
		_ = json.Unmarshal(mcpPublicConfig(instance.Config), &public)
		out["config"] = public
		out["kind"] = mcpTransportKind(instance.Config)
		boundSpaces := []string{}
		_ = h.deps.Gorm.WithContext(ctx).Table("agent_bindings").Where("tenant_id = ? AND instance_id = ? AND space_id IS NOT NULL AND agent_id IS NULL", tenant, instance.ID).Distinct().Pluck("space_id", &boundSpaces).Error
		out["boundSpaceIds"] = boundSpaces
		out["installScope"] = canonicalMCPInstallScope(instance.InstallScope, instance.Config, instance.AgentID, instance.OwnerAgentID)
		if owner := canonicalMCPOwnerSpaceID(instance.OwnerSpaceID, instance.Config); owner != "" {
			out["ownerSpaceId"] = owner
		} else {
			out["ownerSpaceId"] = nil
		}
		if ownerAgent := canonicalMCPOwnerAgentID(instance.OwnerAgentID, instance.Config, instance.AgentID); ownerAgent != "" {
			out["ownerAgentId"] = ownerAgent
		} else {
			out["ownerAgentId"] = nil
		}
	}
	if endpoint, _ := config["url"].(string); endpoint != "" {
		out["endpointUrl"] = endpoint
	} else if endpoint, _ := config["mcpUrl"].(string); endpoint != "" {
		out["endpointUrl"] = endpoint
	} else {
		out["endpointUrl"] = nil
	}
	var providerRow struct {
		Name string `gorm:"column:name"`
		Kind string `gorm:"column:kind"`
	}
	if e := h.deps.Gorm.WithContext(ctx).Table("provider_catalog").Select("name, kind").Where("id = ?", instance.Ref).Take(&providerRow).Error; e == nil {
		out["provider"] = map[string]any{"id": instance.Ref, "name": providerRow.Name, "category": providerRow.Kind}
	} else {
		out["provider"] = nil
	}
	var containerRows []struct {
		ID       string  `gorm:"column:id"`
		Name     string  `gorm:"column:name"`
		Image    string  `gorm:"column:image"`
		Status   string  `gorm:"column:status"`
		DockerID *string `gorm:"column:docker_id"`
		Ports    string  `gorm:"column:ports_json"`
	}
	containers := []map[string]any{}
	if err := h.deps.Gorm.WithContext(ctx).Table("managed_containers").Select("id,name,image,status,docker_id,ports_json").Where("tenant_id = ? AND instance_id = ?", tenant, instance.ID).Order("created_at").Find(&containerRows).Error; err == nil {
		for _, cr := range containerRows {
			containers = append(containers, map[string]any{"id": cr.ID, "name": cr.Name, "image": cr.Image, "status": cr.Status, "dockerId": cr.DockerID, "portsJson": cr.Ports})
		}
	}
	out["containers"] = containers
	if !details {
		return out
	}
	out["tools"], out["resources"], out["prompts"], out["resourceTemplates"] = []any{}, []any{}, []any{}, []any{}
	if instance.Type != "mcp" {
		return out
	}
	mcp, err := h.getMCPInstance(ctx, tenant, instance.ID)
	if err != nil {
		return out
	}
	out["credentialStatus"] = h.mcpCredentialStatus(mcp)
	if instance.Status != "running" && instance.Status != "ready" {
		return out
	}
	call := func(method string, target any) error {
		callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		result, rpcErr := h.mcpRPC(callCtx, mcp, method, map[string]any{})
		if rpcErr == nil {
			_ = json.Unmarshal(result, target)
		}
		return rpcErr
	}
	var tools struct {
		Tools []map[string]any `json:"tools"`
	}
	if toolsErr := call("tools/list", &tools); toolsErr != nil && ctx.Err() == nil &&
		(strings.HasPrefix(toolsErr.Error(), "MCP status 401") || strings.HasPrefix(toolsErr.Error(), "MCP status 403")) {
		errMsg := toolsErr.Error()
		_ = h.setInstanceStatus(context.WithoutCancel(ctx), tenant, instance.ID, "error", &errMsg)
		out["status"] = "error"
		out["healthStatus"] = "unhealthy"
		out["lastError"] = errMsg
		return out
	}
	for _, tool := range tools.Tools {
		name, _ := tool["name"].(string)
		tool["localName"], tool["qualifiedName"], tool["instanceId"], tool["providerId"] = name, slugify(instance.Ref)+"__"+name, instance.ID, instance.Ref
	}
	out["tools"] = tools.Tools
	var resources struct {
		Resources []map[string]any `json:"resources"`
	}
	_ = call("resources/list", &resources)
	out["resources"] = resources.Resources
	var prompts struct {
		Prompts []map[string]any `json:"prompts"`
	}
	_ = call("prompts/list", &prompts)
	out["prompts"] = prompts.Prompts
	var templates struct {
		ResourceTemplates []map[string]any `json:"resourceTemplates"`
	}
	_ = call("resources/templates/list", &templates)
	out["resourceTemplates"] = templates.ResourceTemplates
	return out
}

func (h *handler) listInstances(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	h.reconcileMCPScopeColumns(r.Context(), p.TenantID)
	var rows []scopedMCPInstanceRow
	if e := h.deps.Gorm.WithContext(r.Context()).Table("component_instances").Select(scopedMCPInstanceSelect).Where("tenant_id = ?", p.TenantID).Order("created_at DESC").Find(&rows).Error; e != nil {
		statusErr(w, e)
		return
	}
	instances := make([]Instance, 0, len(rows))
	for _, c := range rows {
		instances = append(instances, c.instance())
	}
	out := make([]map[string]any, 0, len(instances))
	for _, instance := range instances {
		if h.authorizeInstanceOwner(r.Context(), p, instance) != nil {
			continue
		}
		out = append(out, h.instanceDTO(r.Context(), p.TenantID, instance, false))
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) createInstance(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SpaceID        string  `json:"spaceId"`
		InstallScope   string  `json:"installScope"`
		AgentID        *string `json:"agentId"`
		OwnerAgentID   *string `json:"ownerAgentId"`
		ProviderID     string  `json:"providerId"`
		Type           string  `json:"type"`
		Ref            string  `json:"ref"`
		Slug           string  `json:"slug"`
		Name           string  `json:"name"`
		Start          bool    `json:"start"`
		Config, Secret json.RawMessage
	}
	if httpx.DecodeJSON(r, &body) != nil || body.Name == "" || (body.ProviderID == "" && body.Ref == "") {
		httpx.Error(w, http.StatusBadRequest, "providerId and name required")
		return
	}
	p := principal(r)
	if body.AgentID == nil && body.OwnerAgentID != nil {
		body.AgentID = body.OwnerAgentID
	}
	if body.AgentID != nil && strings.TrimSpace(*body.AgentID) != "" {
		if _, err := h.store.GetAgent(r.Context(), p.TenantID, strings.TrimSpace(*body.AgentID)); err != nil {
			statusErr(w, err)
			return
		}
	}
	if body.Type == "" {
		body.Type = "mcp"
	}
	if body.Ref == "" {
		body.Ref = body.ProviderID
	}
	if body.Slug != "" {
		body.Ref = body.Slug
	}
	now, id := h.store.now(), h.store.id()
	configPlain := validJSON(body.Config, "{}")
	secretValues := map[string]any{}
	_ = json.Unmarshal([]byte(validJSON(body.Secret, "{}")), &secretValues)
	owner := body.SpaceID
	bindSpaces := []string{}
	if body.Type == "mcp" {
		configValues := map[string]any{}
		_ = json.Unmarshal([]byte(configPlain), &configValues)
		command, packageManager, _, hasCommand, controlErr := stdioConfigControls(json.RawMessage(configPlain))
		if controlErr != nil {
			httpx.Error(w, http.StatusBadRequest, controlErr.Error())
			return
		}
		delete(configValues, stdioOCIApprovalKey)
		installScope := strings.TrimSpace(body.InstallScope)
		if installScope == "" {
			if configuredScope, _ := configValues["installScope"].(string); configuredScope != "" {
				installScope = strings.TrimSpace(configuredScope)
			}
		}
		isTenantScope := installScope == "tenant"
		isAgentScope := installScope == "agent"
		if isAgentScope {
			if hasCommand && command != "" {
				approved, approvalErr := authorizeStdioOCI(p, command, packageManager)
				if approvalErr != nil {
					statusErr(w, approvalErr)
					return
				}
				if approved {
					configValues[stdioOCIApprovalKey] = true
				}
			}
			if configured, _ := configValues["ownerSpaceId"].(string); configured != "" {
				if owner != "" && owner != configured {
					httpx.Error(w, 400, "conflicting Space ownership")
					return
				}
				owner = configured
			}
			targetAgentID := ""
			if body.AgentID != nil && strings.TrimSpace(*body.AgentID) != "" {
				targetAgentID = strings.TrimSpace(*body.AgentID)
			}
			if configuredAgent, _ := configValues["ownerAgentId"].(string); strings.TrimSpace(configuredAgent) != "" {
				if targetAgentID != "" && targetAgentID != strings.TrimSpace(configuredAgent) {
					httpx.Error(w, 400, "conflicting Agent ownership")
					return
				}
				targetAgentID = strings.TrimSpace(configuredAgent)
			}
			if targetAgentID == "" {
				httpx.Error(w, 400, "agent MCP requires exactly one agentId")
				return
			}
			agent, e := h.store.GetAgent(r.Context(), p.TenantID, targetAgentID)
			if e != nil {
				statusErr(w, ErrNotFound)
				return
			}
			if owner != "" && owner != agent.SpaceID {
				httpx.Error(w, 400, "Agent belongs to another Space")
				return
			}
			owner = agent.SpaceID
			if _, _, e := h.authorizeMCPScope(r.Context(), p, agent.SpaceID, agent.ID); e != nil {
				statusErr(w, e)
				return
			}
			agentIDCopy := agent.ID
			body.AgentID = &agentIDCopy
			configValues["ownerSpaceId"] = owner
			configValues["ownerAgentId"] = agent.ID
			configValues["installScope"] = "agent"
			bindSpaces = nil
		} else if isTenantScope {
			if (p.APIKey || p.OAuth) && (p.SpaceID != "" || p.AgentID != "") {
				statusErr(w, ErrNotFound)
				return
			}
			if hasCommand && command != "" {
				httpx.Error(w, http.StatusBadRequest, "stdio MCP requires a specific Space")
				return
			}
			allSpaces, err := h.store.ListSpaces(r.Context(), p.TenantID)
			if err != nil {
				statusErr(w, err)
				return
			}
			if len(allSpaces) == 0 {
				httpx.Error(w, http.StatusBadRequest, "at least one Space is required")
				return
			}
			spaceSet := make(map[string]bool, len(allSpaces))
			defaultSpaceID := ""
			for _, sp := range allSpaces {
				spaceSet[sp.ID] = true
				bindSpaces = append(bindSpaces, sp.ID)
				if sp.Slug == "default" && defaultSpaceID == "" {
					defaultSpaceID = sp.ID
				}
			}
			if configured, _ := configValues["ownerSpaceId"].(string); configured != "" {
				if owner != "" && owner != configured {
					httpx.Error(w, 400, "conflicting Space ownership")
					return
				}
				owner = configured
			}
			if owner != "" {
				if !spaceSet[owner] {
					statusErr(w, ErrNotFound)
					return
				}
			} else if defaultSpaceID != "" {
				owner = defaultSpaceID
			} else {
				owner = allSpaces[0].ID
			}
			if e := httpx.AuthorizeResource(r.Context(), h.deps, p, owner, ""); e != nil {
				statusErr(w, e)
				return
			}
			body.AgentID = nil
			configValues["ownerSpaceId"] = owner
			configValues["installScope"] = "tenant"
		} else {
			if hasCommand && command != "" {
				approved, approvalErr := authorizeStdioOCI(p, command, packageManager)
				if approvalErr != nil {
					statusErr(w, approvalErr)
					return
				}
				if approved {
					configValues[stdioOCIApprovalKey] = true
				}
			}
			if configured, _ := configValues["ownerSpaceId"].(string); configured != "" {
				if owner != "" && owner != configured {
					httpx.Error(w, 400, "conflicting Space ownership")
					return
				}
				owner = configured
			}
			if body.AgentID != nil && *body.AgentID != "" {
				agent, e := h.store.GetAgent(r.Context(), p.TenantID, *body.AgentID)
				if e != nil {
					statusErr(w, e)
					return
				}
				if owner != "" && owner != agent.SpaceID {
					httpx.Error(w, 400, "Agent belongs to another Space")
					return
				}
				owner = agent.SpaceID
			}
			if e := httpx.AuthorizeResource(r.Context(), h.deps, p, owner, ""); e != nil {
				statusErr(w, e)
				return
			}
			body.AgentID = nil
			configValues["ownerSpaceId"] = owner
			configValues["installScope"] = "space"
			bindSpaces = []string{owner}
		}
		for _, key := range []string{"token", "apiKey", "accessToken", "access_token", "headers", "credentials", "secret", "env", "clientSecret"} {
			if value, ok := configValues[key]; ok {
				secretValues[key] = value
				delete(configValues, key)
			}
		}
		encoded, _ := json.Marshal(configValues)
		configPlain = string(encoded)
	}
	secretPlain, _ := json.Marshal(secretValues)
	enc, encErr := secretBox(h.deps.Secret, "mcp:"+id, []byte(secretPlain))
	if encErr != nil {
		statusErr(w, encErr)
		return
	}
	secretStored, _ := json.Marshal(map[string]any{"enc": enc, "configured": len(secretValues) > 0})
	resolvedInstallScope := "space"
	if body.Type == "mcp" {
		resolvedInstallScope = canonicalMCPInstallScope("", json.RawMessage(configPlain), body.AgentID, body.AgentID)
	}
	err := h.deps.Gorm.WithContext(r.Context()).Table("component_instances").Create(map[string]any{
		"id":             id,
		"tenant_id":      p.TenantID,
		"agent_id":       body.AgentID,
		"install_scope":  resolvedInstallScope,
		"owner_space_id": nullString(owner),
		"owner_agent_id": body.AgentID,
		"component_type": body.Type,
		"component_ref":  body.Ref,
		"name":           body.Name,
		"config_json":    configPlain,
		"secret_json":    string(secretStored),
		"status":         "stopped",
		"last_error":     nil,
		"created_at":     runtimeTimeString(now),
		"updated_at":     runtimeTimeString(now),
	}).Error
	if err != nil {
		statusErr(w, err)
		return
	}
	if body.Type == "mcp" {
		for _, spID := range bindSpaces {
			if _, err = h.upsertSpaceBinding(r.Context(), p.TenantID, spID, id); err != nil {
				statusErr(w, err)
				return
			}
		}
		h.invalidateTenantToolCatalogs(r.Context(), p.TenantID)
	}
	instance, _ := h.getInstance(r.Context(), p.TenantID, id)
	if body.Start {
		if err := h.startInstanceValue(r.Context(), p.TenantID, &instance); err != nil {
			result := h.instanceDTO(r.Context(), p.TenantID, instance, false)
			result["error"] = err.Error()
			httpx.JSON(w, http.StatusCreated, result)
			return
		}
	}
	httpx.JSON(w, http.StatusCreated, h.instanceDTO(r.Context(), p.TenantID, instance, false))
}

func (h *handler) getInstanceHTTP(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	instance, err := h.getInstance(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if err != nil {
		statusErr(w, err)
		return
	}
	if err = h.authorizeInstanceOwner(r.Context(), p, instance); err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, h.instanceDTO(r.Context(), p.TenantID, instance, true))
}

func (h *handler) patchInstance(w http.ResponseWriter, r *http.Request) {
	m, err := decodeMap(r)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	p := principal(r)
	id := chi.URLParam(r, "id")
	instance, err := h.getInstance(r.Context(), p.TenantID, id)
	if err != nil {
		statusErr(w, err)
		return
	}
	if err = h.authorizeInstanceOwner(r.Context(), p, instance); err != nil {
		statusErr(w, err)
		return
	}
	if instance.Type == "mcp" {
		updates := map[string]any{"updated_at": runtimeTimeString(h.store.now())}
		if _, ok := m["agentId"]; ok {
			httpx.Error(w, 400, "MCP ownership belongs to Space; use bindings")
			return
		}
		if value, ok := m["name"]; ok {
			name, valid := value.(string)
			if !valid || strings.TrimSpace(name) == "" {
				httpx.Error(w, 400, "name required")
				return
			}
			updates["name"] = name
		}
		if value, ok := m["config"]; ok {
			raw, e := json.Marshal(value)
			if e != nil {
				statusErr(w, e)
				return
			}
			config, secret, e := h.patchMCPConfig(r.Context(), p.TenantID, id, raw, p)
			if e != nil {
				statusErr(w, e)
				return
			}
			updates["config_json"] = config
			updates["secret_json"] = secret
		}
		for key := range m {
			if key != "name" && key != "config" {
				httpx.Error(w, 400, "unsupported MCP patch field")
				return
			}
		}
		if err = h.deps.Gorm.WithContext(r.Context()).Table("component_instances").Where("tenant_id = ? AND id = ?", p.TenantID, id).Updates(updates).Error; err != nil {
			statusErr(w, err)
			return
		}
		h.invalidateTenantToolCatalogs(r.Context(), p.TenantID)
		h.getInstanceHTTP(w, r)
		return
	}
	sets, args := []string{}, []any{}
	for key, column := range map[string]string{"name": "name", "agentId": "agent_id", "config": "config_json"} {
		if value, ok := m[key]; ok {
			if key == "agentId" {
				if value != nil {
					agentID, valid := value.(string)
					if !valid {
						httpx.Error(w, http.StatusBadRequest, "invalid agentId")
						return
					}
					agentID = strings.TrimSpace(agentID)
					if agentID == "" {
						value = nil
					} else {
						if _, err := h.store.GetAgent(r.Context(), p.TenantID, agentID); err != nil {
							statusErr(w, err)
							return
						}
						if err := httpx.AuthorizeResource(r.Context(), h.deps, p, "", agentID); err != nil {
							statusErr(w, err)
							return
						}
						value = agentID
					}
				}
			}
			if key == "config" {
				encoded, _ := json.Marshal(value)
				value = string(encoded)
			}
			sets, args = append(sets, column+"=?"), append(args, value)
		}
	}
	if len(sets) == 0 {
		h.getInstanceHTTP(w, r)
		return
	}
	sets, args = append(sets, "updated_at=?"), append(args, runtimeTimeString(h.store.now()), principal(r).TenantID, chi.URLParam(r, "id"))
	result := h.deps.Gorm.WithContext(r.Context()).Exec(`UPDATE component_instances SET `+strings.Join(sets, ",")+` WHERE tenant_id=? AND id=?`, args...)
	if err := result.Error; err != nil {
		statusErr(w, err)
		return
	}
	if result.RowsAffected == 0 {
		statusErr(w, ErrNotFound)
		return
	}
	h.getInstanceHTTP(w, r)
}

func (h *handler) deleteInstance(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	instance, err := h.getInstance(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if err != nil {
		statusErr(w, err)
		return
	}
	if err = h.authorizeInstanceOwner(r.Context(), p, instance); err != nil {
		statusErr(w, err)
		return
	}
	if instance.Type == "mcp" {
		if err = h.MCPInstanceLifecycle().Delete(r.Context(), p.TenantID, instance.ID); err != nil {
			statusErr(w, err)
			return
		}
		httpx.JSON(w, 200, map[string]any{"ok": true})
		return
	}
	res := h.deps.Gorm.WithContext(r.Context()).Table("component_instances").Where("tenant_id = ? AND id = ?", p.TenantID, chi.URLParam(r, "id")).Delete(nil)
	if res.Error != nil {
		statusErr(w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		statusErr(w, ErrNotFound)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) setInstanceStatus(ctx context.Context, tenant, id, status string, errText *string) error {
	res := h.deps.Gorm.WithContext(ctx).Table("component_instances").Where("tenant_id = ? AND id = ?", tenant, id).Updates(map[string]any{"status": status, "last_error": errText, "updated_at": runtimeTimeString(h.store.now())})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
func (h *handler) startInstanceValue(ctx context.Context, tenant string, instance *Instance) error {
	if instance.Type == "mcp" {
		if e := h.startMCPInstance(ctx, tenant, instance.ID); e != nil {
			return e
		}
		updated, e := h.getInstance(ctx, tenant, instance.ID)
		if e != nil {
			return e
		}
		*instance = updated
		return nil
	}
	if err := h.setInstanceStatus(ctx, tenant, instance.ID, "running", nil); err != nil {
		return err
	}
	instance.Status = "running"
	return nil
}
func (h *handler) startInstance(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	instance, err := h.getInstance(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if err != nil {
		statusErr(w, err)
		return
	}
	if err = h.authorizeInstanceOwner(r.Context(), p, instance); err != nil {
		statusErr(w, err)
		return
	}
	if err = h.startInstanceValue(r.Context(), p.TenantID, &instance); err != nil {
		httpx.Error(w, http.StatusBadGateway, err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, h.instanceDTO(r.Context(), p.TenantID, instance, true))
}
func (h *handler) stopInstance(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	instanceID := chi.URLParam(r, "id")
	instance, e := h.getInstance(r.Context(), p.TenantID, instanceID)
	if e != nil {
		statusErr(w, e)
		return
	}
	if e = h.authorizeInstanceOwner(r.Context(), p, instance); e != nil {
		statusErr(w, e)
		return
	}
	if instance.Type == "mcp" {
		if e = h.stopMCPInstance(r.Context(), p.TenantID, instanceID); e != nil {
			statusErr(w, e)
			return
		}
		httpx.JSON(w, 200, map[string]any{"ok": true})
		return
	}
	var rows []struct {
		ID     string  `gorm:"column:id"`
		Docker *string `gorm:"column:docker_id"`
		Node   *string `gorm:"column:runtime_node_id"`
	}
	if e := h.deps.Gorm.WithContext(r.Context()).Table("managed_containers").Select("id,docker_id,runtime_node_id").Where("tenant_id = ? AND instance_id = ? AND docker_id IS NOT NULL AND status IN ('created','running')", p.TenantID, instanceID).Find(&rows).Error; e != nil {
		statusErr(w, e)
		return
	}
	type activeContainer struct{ id, docker, node string }
	containers := []activeContainer{}
	for _, item := range rows {
		if item.Docker != nil && item.Node != nil {
			containers = append(containers, activeContainer{id: item.ID, docker: *item.Docker, node: *item.Node})
		}
	}
	for _, item := range containers {
		runner, err := h.hub.get(item.node)
		if err != nil {
			httpx.Error(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		if err = runner.call(r.Context(), "docker.stop", map[string]any{"id": item.docker, "remove": true}, nil); err != nil {
			httpx.Error(w, http.StatusBadGateway, err.Error())
			return
		}
		_ = h.deps.Gorm.WithContext(r.Context()).Table("managed_containers").Where("id = ? AND tenant_id = ?", item.id, p.TenantID).Updates(map[string]any{"status": "removed", "docker_id": nil, "updated_at": runtimeTimeString(h.store.now())}).Error
	}
	e = h.setInstanceStatus(r.Context(), p.TenantID, instanceID, "stopped", nil)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) rebuildInstance(w http.ResponseWriter, r *http.Request) { h.startInstance(w, r) }
func (h *handler) instanceRuntime(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	instance, e := h.getInstance(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	if e = h.authorizeInstanceOwner(r.Context(), p, instance); e != nil {
		statusErr(w, e)
		return
	}
	var stored []struct {
		ID     string  `gorm:"column:id"`
		Docker *string `gorm:"column:docker_id"`
		Node   *string `gorm:"column:runtime_node_id"`
	}
	if e := h.deps.Gorm.WithContext(r.Context()).Table("managed_containers").Select("id,docker_id,runtime_node_id").Where("tenant_id = ? AND instance_id = ?", p.TenantID, chi.URLParam(r, "id")).Order("created_at").Find(&stored).Error; e != nil {
		statusErr(w, e)
		return
	}
	out := []map[string]any{}
	for _, item := range stored {
		var live any
		if item.Docker != nil && item.Node != nil {
			if runner, err := h.hub.get(*item.Node); err == nil {
				var inspected map[string]any
				if runner.call(r.Context(), "docker.inspect", map[string]any{"id": *item.Docker}, &inspected) == nil {
					live = inspected
				}
			}
		}
		out = append(out, map[string]any{"id": item.ID, "runtime": live})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"containers": out})
}
func (h *handler) reconcileInstances(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	res := h.deps.Gorm.WithContext(r.Context()).Table("component_instances").Where("tenant_id = ? AND status = 'starting' AND updated_at < ?", p.TenantID, runtimeTimeString(h.store.now().Add(-10*time.Minute))).Updates(map[string]any{"status": "stopped", "updated_at": runtimeTimeString(h.store.now())})
	if res.Error != nil {
		statusErr(w, res.Error)
		return
	}
	httpx.JSON(w, 200, map[string]any{"reconciled": res.RowsAffected})
}

func (h *handler) upsertSpaceBinding(ctx context.Context, tenant, spaceID, instanceID string) (string, error) {
	var count int64
	if e := h.deps.Gorm.WithContext(ctx).Table("component_instances").Where("tenant_id = ? AND id = ?", tenant, instanceID).Count(&count).Error; e != nil || count == 0 {
		return "", ErrNotFound
	}
	if e := h.ValidateMCPBinding(ctx, tenant, spaceID, instanceID); e != nil {
		return "", e
	}
	id := h.store.id()
	e := h.deps.Gorm.WithContext(ctx).Table("agent_bindings").
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "space_id"}, {Name: "instance_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"agent_id"}),
		}).
		Create(map[string]any{"id": id, "tenant_id": tenant, "space_id": spaceID, "agent_id": nil, "instance_id": instanceID, "created_at": runtimeTimeString(h.store.now())}).Error
	if e != nil {
		return "", e
	}
	return id, nil
}
func (h *handler) listSpaceBindings(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if _, err := h.store.GetSpace(r.Context(), p.TenantID, chi.URLParam(r, "id")); err != nil {
		statusErr(w, err)
		return
	}
	var rows []struct {
		ID           string  `gorm:"column:id"`
		Instance     string  `gorm:"column:instance_id"`
		CreatedAt    string  `gorm:"column:created_at"`
		Name         string  `gorm:"column:name"`
		Type         string  `gorm:"column:component_type"`
		Status       string  `gorm:"column:status"`
		Config       string  `gorm:"column:config_json"`
		InstallScope string  `gorm:"column:install_scope"`
		AgentID      *string `gorm:"column:agent_id"`
		OwnerAgentID *string `gorm:"column:owner_agent_id"`
	}
	if e := h.deps.Gorm.WithContext(r.Context()).Raw(`SELECT b.id,b.instance_id,b.created_at,i.name,i.component_type,i.status,i.config_json,i.install_scope,i.agent_id,i.owner_agent_id FROM agent_bindings b JOIN component_instances i ON i.id=b.instance_id WHERE b.tenant_id=? AND b.space_id=? ORDER BY b.created_at`, p.TenantID, chi.URLParam(r, "id")).Scan(&rows).Error; e != nil {
		statusErr(w, e)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, item := range rows {
		entry := map[string]any{"id": item.ID, "instanceId": item.Instance, "createdAt": item.CreatedAt, "name": item.Name, "type": item.Type, "status": item.Status}
		if item.Type == "mcp" {
			entry["installScope"] = canonicalMCPInstallScope(item.InstallScope, json.RawMessage(item.Config), item.AgentID, item.OwnerAgentID)
			entry["kind"] = mcpTransportKind(json.RawMessage(item.Config))
		}
		out = append(out, entry)
	}
	httpx.JSON(w, http.StatusOK, out)
}
func (h *handler) createSpaceBinding(w http.ResponseWriter, r *http.Request) {
	var b struct {
		InstanceID string `json:"instanceId"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.InstanceID == "" {
		httpx.Error(w, 400, "instanceId required")
		return
	}
	p := principal(r)
	space, err := h.store.GetSpace(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if err != nil {
		statusErr(w, err)
		return
	}
	if err = httpx.AuthorizeResource(r.Context(), h.deps, p, space.ID, ""); err != nil {
		statusErr(w, err)
		return
	}
	if p.IsResourceBound() {
		if inst, mcpErr := h.getMCPInstance(r.Context(), p.TenantID, b.InstanceID); mcpErr == nil {
			scope := canonicalMCPInstallScope(inst.InstallScope, inst.Config, inst.AgentID, inst.OwnerAgentID)
			owner := canonicalMCPOwnerSpaceID(inst.OwnerSpaceID, inst.Config)
			if scope == "space" && owner != space.ID {
				if _, authErr := h.authorizeStoredMCPInstance(r.Context(), p, inst); authErr != nil {
					statusErr(w, authErr)
					return
				}
			}
		}
	}
	id, err := h.upsertSpaceBinding(r.Context(), p.TenantID, space.ID, b.InstanceID)
	if err != nil {
		statusErr(w, err)
		return
	}
	_ = h.upsertScopedPluginOverride(r.Context(), p.TenantID, "mcp", b.InstanceID, "space", space.ID, true)
	h.invalidateTenantToolCatalogs(r.Context(), p.TenantID)
	httpx.JSON(w, http.StatusCreated, map[string]any{"id": id, "instanceId": b.InstanceID, "agentId": nil, "spaceId": space.ID, "createdAt": h.store.now()})
}
func (h *handler) deleteSpaceBinding(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	spaceID := chi.URLParam(r, "id")
	instanceID := chi.URLParam(r, "instanceId")
	if e := httpx.AuthorizeResource(r.Context(), h.deps, p, spaceID, ""); e != nil {
		statusErr(w, e)
		return
	}
	h.reconcileMCPScopeColumns(r.Context(), p.TenantID)
	res := h.deps.Gorm.WithContext(r.Context()).Table("agent_bindings").Where("tenant_id = ? AND space_id = ? AND instance_id = ?", p.TenantID, spaceID, instanceID).Delete(nil)
	if res.Error != nil {
		statusErr(w, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		statusErr(w, ErrNotFound)
		return
	}
	_ = h.upsertScopedPluginOverride(r.Context(), p.TenantID, "mcp", instanceID, "space", spaceID, false)
	h.invalidateTenantToolCatalogs(r.Context(), p.TenantID)
	httpx.JSON(w, 200, map[string]any{"ok": true})
}

func (h *handler) mergeSpaceMCPProviders(ctx context.Context, tenant, spaceID string, mcp any) error {
	_, err := h.store.mutateSpaceConfig(ctx, tenant, spaceID, func(cfg map[string]any) error {
		providers, _ := cfg["providers"].(map[string]any)
		if providers == nil {
			providers = map[string]any{}
		}
		if mcp == nil {
			delete(providers, "mcp")
		} else if patch, ok := mcp.(map[string]any); ok {
			current, _ := providers["mcp"].(map[string]any)
			if current == nil {
				current = map[string]any{}
			}
			mergeConfigPatch(current, patch)
			providers["mcp"] = current
		} else {
			return errors.New("MCP configuration must be an object")
		}
		cfg["providers"] = providers
		return nil
	})
	return err
}

func spaceMemoryEnabled(providers map[string]any) bool {
	if mem, ok := providers["memory"].(map[string]any); ok {
		if enabled, ok := mem["enabled"].(bool); ok {
			return enabled
		}
	}
	return true
}

func spaceConfigMemoryEnabled(raw json.RawMessage) bool {
	return spaceMemoryEnabled(nestedMap(configMap(raw), "providers"))
}

func effectiveAgentMemoryEnabled(ctx context.Context, store *Store, tenant string, agent Agent) bool {
	if !agent.EnableMemory {
		return false
	}
	if agent.SpaceID == "" || store == nil {
		return true
	}
	space, err := store.GetSpace(ctx, tenant, agent.SpaceID)
	if err != nil {
		return true
	}
	return spaceConfigMemoryEnabled(space.Config)
}

func mergeMemoryProviderPatch(providers, patch map[string]any) error {
	rawMemory, hasMemory := patch["memory"]
	if !hasMemory {
		return nil
	}
	if rawMemory == nil {
		delete(providers, "memory")
		return nil
	}
	fields, ok := rawMemory.(map[string]any)
	if !ok {
		return errors.New("memory must be an object")
	}
	var nextEnabled *bool
	clearMemory := false
	for field, v := range fields {
		switch field {
		case "enabled":
			if v == nil {
				clearMemory = true
				continue
			}
			b, ok := v.(bool)
			if !ok {
				return errors.New("enabled must be boolean")
			}
			nextEnabled = &b
		default:
			return errors.New("unsupported memory field " + field)
		}
	}
	if nextEnabled != nil {
		providers["memory"] = map[string]any{"enabled": *nextEnabled}
	} else if clearMemory {
		delete(providers, "memory")
	}
	return nil
}

func (h *handler) mergeSpaceMemoryProviders(ctx context.Context, tenant, spaceID string, patch map[string]any) error {
	if _, ok := patch["memory"]; !ok {
		return nil
	}
	_, err := h.store.mutateSpaceConfig(ctx, tenant, spaceID, func(cfg map[string]any) error {
		providers := nestedMap(cfg, "providers")
		if err := mergeMemoryProviderPatch(providers, patch); err != nil {
			return err
		}
		cfg["providers"] = providers
		return nil
	})
	return err
}

func (h *handler) buildSpaceProviders(ctx context.Context, tenant, spaceID string) (map[string]any, error) {
	space, err := h.store.GetSpace(ctx, tenant, spaceID)
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{}
	_ = json.Unmarshal(space.Config, &cfg)
	providers, _ := cfg["providers"].(map[string]any)
	mcpCfg, _ := providers["mcp"].(map[string]any)
	mode, _ := mcpCfg["mode"].(string)
	if mode != "selected" {
		mode = "all"
	}
	exposeWorkspaceFS, ok := mcpCfg["exposeWorkspaceFs"].(bool)
	if !ok {
		exposeWorkspaceFS = true
	}
	var rows []struct {
		ID           string  `gorm:"column:id"`
		Name         string  `gorm:"column:name"`
		Slug         string  `gorm:"column:component_ref"`
		Status       string  `gorm:"column:status"`
		Config       string  `gorm:"column:config_json"`
		InstallScope string  `gorm:"column:install_scope"`
		AgentID      *string `gorm:"column:agent_id"`
		OwnerAgentID *string `gorm:"column:owner_agent_id"`
		Bound        bool    `gorm:"column:bound"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Raw(`SELECT i.id,i.name,i.component_ref,i.status,i.config_json,i.install_scope,i.agent_id,i.owner_agent_id,CASE WHEN b.id IS NULL THEN false ELSE true END AS bound FROM component_instances i LEFT JOIN agent_bindings b ON b.instance_id=i.id AND b.space_id=? AND b.agent_id IS NULL WHERE i.tenant_id=? AND i.component_type='mcp' AND (i.agent_id IS NULL OR i.agent_id='') AND (i.owner_agent_id IS NULL OR i.owner_agent_id='') ORDER BY i.name`, spaceID, tenant).Scan(&rows).Error; err != nil {
		return nil, err
	}
	spaceOverrides, _ := h.loadScopedPluginOverrides(ctx, tenant, "mcp", "space", spaceID)
	instances := []map[string]any{}
	for _, item := range rows {
		if h.ValidateMCPBinding(ctx, tenant, spaceID, item.ID) != nil {
			continue
		}
		rawCfg := json.RawMessage(item.Config)
		overrideAllowed := true
		if ov, has := spaceOverrides[item.ID]; has {
			overrideAllowed = ov
		}
		instances = append(instances, map[string]any{
			"id":           item.ID,
			"type":         "mcp",
			"kind":         mcpTransportKind(rawCfg),
			"name":         item.Name,
			"slug":         item.Slug,
			"providerId":   item.Slug,
			"status":       item.Status,
			"bound":        item.Bound && overrideAllowed,
			"installScope": canonicalMCPInstallScope(item.InstallScope, rawCfg, item.AgentID, item.OwnerAgentID),
		})
	}
	var defaultMemory struct {
		Name string `gorm:"column:name"`
	}
	memoryConfigured := false
	if err := h.deps.Gorm.WithContext(ctx).Table("memory_providers").Select("name").Where("tenant_id = ? AND enabled = TRUE", tenant).Order("is_default DESC, created_at ASC").Limit(1).Take(&defaultMemory).Error; err == nil {
		memoryConfigured = true
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	memoryOption := map[string]any{
		"enabled":    spaceMemoryEnabled(providers),
		"configured": memoryConfigured,
	}
	if memoryConfigured && defaultMemory.Name != "" {
		memoryOption["defaultProviderName"] = defaultMemory.Name
	}
	options := map[string]any{
		"mcp":    map[string]any{"mode": mode, "exposeWorkspaceFs": exposeWorkspaceFS, "instances": instances},
		"memory": memoryOption,
	}
	webOptions, err := h.webProviderOptions(ctx, tenant, spaceID, "")
	if err != nil {
		return nil, err
	}
	for key, value := range webOptions {
		options[key] = value
	}
	return options, nil
}

func (h *handler) spaceProviders(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	spaceID := chi.URLParam(r, "id")
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, spaceID, ""); err != nil {
		statusErr(w, err)
		return
	}
	options, err := h.buildSpaceProviders(r.Context(), p.TenantID, spaceID)
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, options)
}

func (h *handler) putSpaceProviders(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if httpx.DecodeJSON(r, &patch) != nil || patch == nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	p := principal(r)
	spaceID := chi.URLParam(r, "id")
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, spaceID, ""); err != nil {
		statusErr(w, err)
		return
	}
	space, err := h.store.GetSpace(r.Context(), p.TenantID, spaceID)
	if err != nil {
		statusErr(w, err)
		return
	}
	if value, ok := patch["mcp"]; ok {
		if err = h.mergeSpaceMCPProviders(r.Context(), p.TenantID, space.ID, value); err != nil {
			statusErr(w, err)
			return
		}
	}
	if err = h.mergeSpaceWebProviders(r.Context(), p.TenantID, space.ID, patch); err != nil {
		statusErr(w, err)
		return
	}
	if err = h.mergeSpaceMemoryProviders(r.Context(), p.TenantID, space.ID, patch); err != nil {
		statusErr(w, err)
		return
	}
	h.invalidateTenantToolCatalogs(r.Context(), p.TenantID)
	options, err := h.buildSpaceProviders(r.Context(), p.TenantID, space.ID)
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, options)
}

func (h *handler) startAgent(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !canManageRuntimeLifecycle(p) {
		if p.APIKey || p.IsResourceBound() {
			httpx.Error(w, http.StatusForbidden, "computer management permission required")
		} else {
			httpx.PermissionDenied(w, perm.ComputersManage)
		}
		return
	}
	agent, err := h.store.GetAgent(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if err != nil {
		statusErr(w, err)
		return
	}
	space, err := h.store.GetSpace(r.Context(), p.TenantID, agent.SpaceID)
	if err == nil && space.RuntimeNodeID != nil {
		err = h.authorizeLocalNode(r.Context(), p, *space.RuntimeNodeID)
	}
	if err == nil {
		err = h.startSpaceWorkspace(r.Context(), space)
	}
	if err != nil {
		h.serverComputerLifecycleError(w, err)
		return
	}
	// Agent lifecycle does not start or reassign Space-owned MCP services.
	agent, _ = h.store.GetAgent(r.Context(), p.TenantID, agent.ID)
	result := h.agentDTO(r.Context(), p.TenantID, agent)
	result["starting"] = true
	httpx.JSON(w, http.StatusOK, result)
}

func (h *handler) failWorkspaceStart(ctx context.Context, tenant, spaceID string, cause error) {
	message := cause.Error()
	_ = h.deps.Gorm.WithContext(context.WithoutCancel(ctx)).Table("spaces").Where("tenant_id = ? AND id = ?", tenant, spaceID).Updates(map[string]any{"workspace_status": "error", "last_error": message, "updated_at": runtimeTimeString(h.store.now())}).Error
}

func (h *handler) stopAgent(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !canManageRuntimeLifecycle(p) {
		if p.APIKey || p.IsResourceBound() {
			httpx.Error(w, http.StatusForbidden, "computer management permission required")
		} else {
			httpx.PermissionDenied(w, perm.ComputersManage)
		}
		return
	}
	agent, err := h.store.GetAgent(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if err != nil {
		statusErr(w, err)
		return
	}
	space, err := h.store.GetSpace(r.Context(), p.TenantID, agent.SpaceID)
	if err == nil && space.RuntimeNodeID != nil {
		err = h.authorizeLocalNode(r.Context(), p, *space.RuntimeNodeID)
	}
	if err == nil {
		err = h.stopSpaceWorkspace(r.Context(), space)
	}
	if err != nil {
		h.serverComputerLifecycleError(w, err)
		return
	}
	// Stopping an Agent is not a Space MCP lifecycle operation.
	agent, _ = h.store.GetAgent(r.Context(), p.TenantID, agent.ID)
	httpx.JSON(w, http.StatusOK, h.agentDTO(r.Context(), p.TenantID, agent))
}

func (h *handler) agentProgress(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	agent, err := h.store.GetAgent(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if err != nil {
		statusErr(w, err)
		return
	}
	space, err := h.store.GetSpace(r.Context(), p.TenantID, agent.SpaceID)
	if err != nil {
		statusErr(w, err)
		return
	}
	workspaceStatus := space.WorkspaceStatus
	if workspaceStatus == "" {
		if space.EnableComputer {
			workspaceStatus = "idle"
		} else {
			workspaceStatus = "none"
		}
	}
	var containerRow struct {
		DockerID *string `gorm:"column:docker_id"`
		Image    *string `gorm:"column:image"`
		Status   *string `gorm:"column:status"`
	}
	err = workspaceContainerRows(h.deps.Gorm.WithContext(r.Context()), space).Select("docker_id,image,status").Order("created_at DESC").Take(&containerRow).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		statusErr(w, err)
		return
	}
	if containerRow.Status != nil && workspaceStatus != "error" {
		workspaceStatus = *containerRow.Status
	}
	workspaceImage := any(nil)
	if containerRow.Image != nil {
		workspaceImage = *containerRow.Image
	} else if space.WorkspaceImage != nil {
		workspaceImage = *space.WorkspaceImage
	}
	phase := "idle"
	var progressError any
	running := workspaceStatus == "starting"
	done := workspaceStatus == "running"
	if running {
		phase = "starting"
	} else if done {
		phase = "ready"
	} else if workspaceStatus == "error" {
		phase = "error"
		// An Agent-scoped client need not have access to Space diagnostics.
		progressError = "Workspace unavailable"
	}
	percent := 0
	if done {
		percent = 100
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"agent": map[string]any{"id": agent.ID, "lastError": nil},
		"workspace": map[string]any{
			"status": workspaceStatus, "dockerId": containerRow.DockerID, "image": workspaceImage,
			"running": workspaceStatus == "running",
		},
		"progress": map[string]any{
			"agentId": agent.ID, "phase": phase, "percent": percent, "running": running,
			"done": done, "error": progressError, "events": []any{}, "updatedAt": h.store.now().UnixMilli(),
		},
	})
}

func nullableString(value sql.NullString) any {
	if value.Valid {
		return value.String
	}
	return nil
}

func (h *handler) listContainers(w http.ResponseWriter, r *http.Request) {
	var rows []struct {
		ID        string  `gorm:"column:id"`
		Instance  *string `gorm:"column:instance_id"`
		Space     *string `gorm:"column:space_id"`
		Agent     *string `gorm:"column:agent_id"`
		DockerID  *string `gorm:"column:docker_id"`
		Name      string  `gorm:"column:name"`
		Image     string  `gorm:"column:image"`
		Purpose   string  `gorm:"column:purpose"`
		Status    string  `gorm:"column:status"`
		Labels    string  `gorm:"column:labels_json"`
		Ports     string  `gorm:"column:ports_json"`
		Allocated *string `gorm:"column:allocated_to"`
		Node      *string `gorm:"column:runtime_node_id"`
		CreatedAt string  `gorm:"column:created_at"`
		UpdatedAt string  `gorm:"column:updated_at"`
	}
	if e := h.deps.Gorm.WithContext(r.Context()).Table("managed_containers").Select("id,instance_id,space_id,agent_id,docker_id,name,image,purpose,status,labels_json,ports_json,allocated_to,runtime_node_id,created_at,updated_at").Where("tenant_id = ?", principal(r).TenantID).Order("created_at DESC").Find(&rows).Error; e != nil {
		statusErr(w, e)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, c := range rows {
		out = append(out, map[string]any{"id": c.ID, "instanceId": c.Instance, "spaceId": c.Space, "agentId": c.Agent, "dockerId": c.DockerID, "name": c.Name, "image": c.Image, "purpose": c.Purpose, "status": c.Status, "labels": json.RawMessage(c.Labels), "ports": json.RawMessage(c.Ports), "allocatedTo": c.Allocated, "runtimeNodeId": c.Node, "createdAt": c.CreatedAt, "updatedAt": c.UpdatedAt})
	}
	httpx.JSON(w, http.StatusOK, out)
}
func (h *handler) allocateContainer(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !p.IsPlatformAdmin {
		httpx.Error(w, http.StatusForbidden, "platform admin required")
		return
	}
	var b struct {
		InstanceID, SpaceID, AgentID *string
		RuntimeNodeID                *string `json:"runtimeNodeId"`
		Name, Image, Purpose         string
		Labels                       map[string]string
		Env                          map[string]string
		Command                      []string
		AllocatedTo                  string `json:"allocatedTo"`
	}
	if httpx.DecodeJSON(r, &b) != nil || strings.TrimSpace(b.Image) == "" {
		httpx.Error(w, 400, "image required")
		return
	}
	b.Image = strings.TrimSpace(b.Image)
	if !isValidOCIImageRef(b.Image) {
		httpx.Error(w, http.StatusBadRequest, "invalid image")
		return
	}
	if b.Name == "" {
		b.Name = "zakura-" + strings.ToLower(h.store.id())
	}
	if strings.HasPrefix(b.Name, "-") || !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`).MatchString(b.Name) {
		httpx.Error(w, 400, "invalid container name")
		return
	}
	for k := range b.Labels {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(k)), "zakura.") {
			httpx.Error(w, http.StatusBadRequest, "reserved zakura.* label override not allowed")
			return
		}
	}
	if b.SpaceID != nil && strings.TrimSpace(*b.SpaceID) != "" {
		spaceID := strings.TrimSpace(*b.SpaceID)
		if _, err := h.store.GetSpace(r.Context(), p.TenantID, spaceID); err != nil {
			statusErr(w, err)
			return
		}
		b.SpaceID = &spaceID
	}
	if b.AgentID != nil && strings.TrimSpace(*b.AgentID) != "" {
		agentID := strings.TrimSpace(*b.AgentID)
		agent, err := h.store.GetAgent(r.Context(), p.TenantID, agentID)
		if err != nil {
			statusErr(w, err)
			return
		}
		if b.SpaceID != nil && *b.SpaceID != "" && agent.SpaceID != *b.SpaceID {
			httpx.Error(w, http.StatusBadRequest, "agent belongs to another space")
			return
		}
		b.AgentID = &agentID
	}
	if b.InstanceID != nil && strings.TrimSpace(*b.InstanceID) != "" {
		instanceID := strings.TrimSpace(*b.InstanceID)
		if _, err := h.getInstance(r.Context(), p.TenantID, instanceID); err != nil {
			statusErr(w, err)
			return
		}
		b.InstanceID = &instanceID
	}
	if b.RuntimeNodeID == nil || strings.TrimSpace(*b.RuntimeNodeID) == "" {
		var nodeRow struct {
			NodeID *string `gorm:"column:runtime_node_id"`
		}
		if b.SpaceID != nil {
			_ = h.deps.Gorm.WithContext(r.Context()).Table("spaces").Select("runtime_node_id").Where("tenant_id = ? AND id = ?", p.TenantID, *b.SpaceID).Take(&nodeRow).Error
		} else if b.AgentID != nil {
			_ = h.deps.Gorm.WithContext(r.Context()).Raw(`SELECT s.runtime_node_id FROM agents a JOIN spaces s ON s.id=a.space_id WHERE a.tenant_id=? AND a.id=?`, p.TenantID, *b.AgentID).Scan(&nodeRow).Error
		}
		b.RuntimeNodeID = nodeRow.NodeID
	}
	if b.RuntimeNodeID == nil || strings.TrimSpace(*b.RuntimeNodeID) == "" {
		httpx.Error(w, http.StatusConflict, "runtimeNodeId is required")
		return
	}
	nodeID := strings.TrimSpace(*b.RuntimeNodeID)
	b.RuntimeNodeID = &nodeID
	var nodeCount int64
	if err := h.deps.Gorm.WithContext(r.Context()).Table("runtime_nodes").Where("id = ? AND (tenant_id = ? OR is_shared = TRUE) AND kind='server'", nodeID, p.TenantID).Count(&nodeCount).Error; err != nil {
		statusErr(w, err)
		return
	}
	if nodeCount == 0 {
		statusErr(w, ErrNotFound)
		return
	}
	if err := h.authorizeLocalNode(r.Context(), p, nodeID); err != nil {
		statusErr(w, err)
		return
	}
	runner, e := h.hub.get(*b.RuntimeNodeID)
	if e != nil {
		httpx.Error(w, http.StatusServiceUnavailable, e.Error())
		return
	}
	if e = runner.call(r.Context(), "docker.pull", map[string]any{"image": b.Image}, nil); e != nil {
		httpx.Error(w, http.StatusBadGateway, e.Error())
		return
	}
	var created struct {
		DockerID string            `json:"dockerId"`
		Name     string            `json:"name"`
		Image    string            `json:"image"`
		Status   string            `json:"status"`
		Labels   map[string]string `json:"labels"`
		Ports    any               `json:"ports"`
	}
	e = runner.call(r.Context(), "docker.run", map[string]any{"name": b.Name, "image": b.Image, "command": b.Command, "env": b.Env, "labels": b.Labels}, &created)
	if e != nil || created.DockerID == "" {
		if e == nil {
			e = errors.New("runner returned no container ID")
		}
		httpx.Error(w, http.StatusBadGateway, e.Error())
		return
	}
	labels, _ := json.Marshal(b.Labels)
	ports, _ := json.Marshal(created.Ports)
	if string(ports) == "null" {
		ports = []byte("[]")
	}
	now := h.store.now()
	id := h.store.id()
	e = h.deps.Gorm.WithContext(r.Context()).Table("managed_containers").Create(map[string]any{"id": id, "tenant_id": p.TenantID, "instance_id": b.InstanceID, "space_id": b.SpaceID, "agent_id": b.AgentID, "docker_id": created.DockerID, "name": b.Name, "image": b.Image, "purpose": b.Purpose, "status": "running", "labels_json": string(labels), "ports_json": string(ports), "env_enc": nil, "allocated_to": nullString(b.AllocatedTo), "runtime_node_id": b.RuntimeNodeID, "created_at": runtimeTimeString(now), "updated_at": runtimeTimeString(now)}).Error
	if e != nil {
		_ = runner.call(context.WithoutCancel(r.Context()), "docker.stop", map[string]any{"id": created.DockerID, "remove": true}, nil)
		statusErr(w, e)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"id": id, "dockerId": created.DockerID, "name": b.Name, "image": b.Image, "purpose": b.Purpose, "status": "running", "labelsJson": string(labels), "portsJson": string(ports), "runtimeNodeId": b.RuntimeNodeID, "createdAt": now, "updatedAt": now})
}
func (h *handler) stopContainer(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !canManageRuntimeLifecycle(p) {
		if p.APIKey || p.IsResourceBound() {
			httpx.Error(w, http.StatusForbidden, "computer management permission required")
		} else {
			httpx.PermissionDenied(w, perm.ComputersManage)
		}
		return
	}
	var row struct {
		DockerID string `gorm:"column:docker_id"`
		NodeID   string `gorm:"column:runtime_node_id"`
	}
	e := h.deps.Gorm.WithContext(r.Context()).Table("managed_containers").Select("docker_id,runtime_node_id").Where("tenant_id = ? AND id = ?", p.TenantID, chi.URLParam(r, "id")).Take(&row).Error
	if e != nil {
		statusErr(w, ErrNotFound)
		return
	}
	dockerID, nodeID := row.DockerID, row.NodeID
	if e = h.authorizeLocalNode(r.Context(), p, nodeID); e != nil {
		statusErr(w, e)
		return
	}
	runner, e := h.hub.get(nodeID)
	if e != nil {
		httpx.Error(w, http.StatusServiceUnavailable, e.Error())
		return
	}
	var body struct {
		Remove *bool `json:"remove"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	remove := true
	if body.Remove != nil {
		remove = *body.Remove
	}
	if e = runner.call(r.Context(), "docker.stop", map[string]any{"id": dockerID, "remove": remove}, nil); e != nil {
		httpx.Error(w, http.StatusBadGateway, e.Error())
		return
	}
	status := "stopped"
	if remove {
		status = "removed"
	}
	e = h.deps.Gorm.WithContext(r.Context()).Exec(`UPDATE managed_containers SET status=?,docker_id=CASE WHEN ? THEN NULL ELSE docker_id END,updated_at=? WHERE tenant_id=? AND id=?`, status, remove, runtimeTimeString(h.store.now()), p.TenantID, chi.URLParam(r, "id")).Error
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) containerLogs(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	instance, e := h.getInstance(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	if e = h.authorizeInstanceOwner(r.Context(), p, instance); e != nil {
		statusErr(w, e)
		return
	}
	var row struct {
		DockerID string `gorm:"column:docker_id"`
		NodeID   string `gorm:"column:runtime_node_id"`
	}
	e = h.deps.Gorm.WithContext(r.Context()).Table("managed_containers").Select("docker_id,runtime_node_id").Where("tenant_id = ? AND id = ? AND instance_id = ?", p.TenantID, chi.URLParam(r, "containerId"), chi.URLParam(r, "id")).Take(&row).Error
	if e != nil {
		statusErr(w, ErrNotFound)
		return
	}
	runner, e := h.hub.get(row.NodeID)
	if e != nil {
		httpx.Error(w, http.StatusServiceUnavailable, e.Error())
		return
	}
	var result struct {
		Logs string `json:"logs"`
	}
	e = runner.call(r.Context(), "docker.logs", map[string]any{"id": row.DockerID, "tail": 500}, &result)
	if e != nil {
		httpx.Error(w, http.StatusBadGateway, e.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"logs": result.Logs})
}

var _ = time.Now

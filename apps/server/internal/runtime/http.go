// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Moonrend/Zakura/apps/agent/bootstrap"
	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
)

type handler struct {
	deps             *appdeps.Dependencies
	nodeInstallation *bootstrap.Installation
	store            *Store
	service          *Service
	hub              *runnerHub
	pendingTunnels   atomic.Int32
	acp              *acpRuntimeManager
	logins           acpLoginRegistry
	mcpMu            sync.Mutex
	mcpSessions      map[string]spaceMCPSession
	agentToolMu      sync.Mutex
	agentToolCache   map[string]cachedCatalog
	loadedToolMu     sync.Mutex
	loadedToolCache  map[string]cachedLoaded
	trigramMu        sync.Mutex
	trigramStates    map[string]string
	authOwners       sync.Map // acpProfileKey -> *acpAuthHeartbeat, scoped to this server
	otelLimits       *otelLimiter
}

func RegisterRoutes(r chi.Router, deps *appdeps.Dependencies) MCPInstanceLifecycle {
	h := &handler{deps: deps, store: NewStore(deps), mcpSessions: map[string]spaceMCPSession{}, otelLimits: newOTelLimiter()}
	if err := h.store.protectStoredSpaceApprovals(deps.RunContext()); err != nil {
		panic(fmt.Errorf("initialize tool approval protection: %w", err))
	}
	if _, err := h.store.RecoverRuns(deps.RunContext()); err != nil {
		panic(fmt.Errorf("recover interrupted runs and approvals: %w", err))
	}
	if err := h.registerNodeInstallation(); err != nil {
		panic(fmt.Errorf("initialize Compose node installation: %w", err))
	}
	h.hub = newRunnerHub(deps)
	h.service = NewService(h.store)
	h.acp = newACPRuntimeManager(h)
	deps.BeforeShutdown = h.acp.shutdown
	h.migrateLegacyComponentConfigs(deps.RunContext())
	h.migrateLegacyScopedPlugins(deps.RunContext())
	h.service.acpQueueAdmission = h.admitACPQueue
	h.service.acpQueueRequired = h.requiresACPQueueReceipt
	h.service.acpRunner = h.runACP
	deps.BeforeTenantDelete = h.beforeTenantDelete
	deps.AfterMemberRemoved = h.afterMemberRemoved
	h.service.catalogProvider = func(ctx context.Context, tenant, agent string) (agentCatalog, error) {
		return h.cachedAgentToolCatalog(ctx, tenant, agent)
	}
	h.service.loadedTools = h.sessionLoadedTools
	h.service.toolRunner = h.dispatchAgentTool
	h.service.toolAuthorizer = h.authorizeAgentTool
	h.wireAgentService()
	h.service.recoverBotQueues(deps.RunContext())
	h.service.wakeACPTasks(deps.RunContext(), "")
	r.Post("/api/routines/{id}/hook", h.routineHook)
	r.Get("/api/files/shared/{token}", h.downloadSharedFile)
	r.Get("/api/mcp/upstream-oauth/callback", h.mcpOAuthCallback)
	r.Get(mcpClientMetadataPath, h.mcpClientMetadataDocument)
	r.Post("/api/runtime-nodes/installation/enroll", h.enrollComposeNode)
	r.Get(transport.DeviceTunnelPath, h.deviceTunnel)
	r.Post("/api/runtime-nodes/register", h.registerRuntimeNode)
	r.Post("/api/runtime-nodes/{id}/certificate", h.deviceCertificate)
	r.Get("/api/runtime-nodes/{id}/certificate", h.recoverDeviceCertificate)
	r.Post("/api/runtime-nodes/{id}/certificate/renew", h.deviceCertificate)
	r.Handle("/api/runtime-nodes/hub", http.HandlerFunc(h.runnerHubHTTP))
	r.Post("/api/runtime-nodes/{id}/heartbeat", h.runtimeHeartbeat)
	r.Get("/api/runtime-nodes/{id}/install.sh", h.runtimeInstallSh)
	r.Get("/api/runtime-nodes/{id}/install.ps1", h.runtimeInstallPS)
	r.Get("/api/runtime-nodes/{id}/setup.sh", h.runtimeAgentSetup)
	r.Get("/api/runtime-nodes/{id}/setup.ps1", h.runtimeAgentSetup)
	r.Get("/api/runtime-nodes/{id}/bootstrap.sh", h.runtimeBootstrapSh)
	r.Get("/api/otel/config", h.getOTelConfig)
	r.With(httpx.Auth(deps), RequireAPIScope).Post("/api/otel/v1/logs", h.ingestOTelLogs)
	r.Get("/api/zakurabot/ws", h.zakuraBotWS)
	r.Get("/api/agents/{id}/desktop-proxy", h.desktopProxy)
	r.Get("/api/agents/{id}/terminal-proxy", h.terminalProxy)
	r.Get("/api/agents/{id}/sessions/{sid}/acp/terminal-proxy", h.acpTerminalAuthProxy)
	r.Get("/api/spaces/{spaceId}/acp/agents/{profileId}/terminal-proxy", h.acpTerminalProxy)
	r.Get("/api/spaces/{id}/desktop-proxy", h.spaceDesktopProxy)
	r.Get("/api/spaces/{id}/workspace-terminal-proxy", h.spaceTerminalProxy)
	r.Get("/api/spaces/{id}/computers/{cid}/terminal-proxy", h.computerTerminalProxy)
	r.Get("/api/spaces/{id}/computers/{cid}/desktop-proxy", h.computerDesktopProxy)
	r.Get("/api/runtime-nodes/agent-binaries/{os}/{arch}", h.runtimeAgentBinary)
	r.Head("/api/runtime-nodes/agent-binaries/{os}/{arch}", h.runtimeAgentBinary)
	r.Handle("/api/socket.io", http.HandlerFunc(h.socketIO))
	r.Handle("/api/socket.io/", http.HandlerFunc(h.socketIO))
	r.Handle("/mcp", http.HandlerFunc(h.mcpEntry))
	r.Route("/api", func(api chi.Router) {
		api.Use(httpx.Auth(deps))
		api.Use(RequireAPIScope)
		api.Use(h.resourceScopeMiddleware)
		h.registerCore(api)
		h.registerComputers(api)
		h.registerWorkspaceDisks(api)
		h.registerAutomation(api)
		h.registerInteractions(api)
		h.registerZakuraBotApp(api)
		h.registerSkills(api)
		h.registerMCP(api)
		h.registerWorkspace(api)
	})
	h.startScheduler(deps.RunContext())
	h.startSkillRefresh(deps.RunContext())
	h.startComputerCleanup(deps.RunContext())
	h.startWorkspaceCleanup(deps.RunContext())
	r.Group(func(g chi.Router) {
		g.Use(httpx.Auth(deps))
		g.Get("/v1/models", h.listGatewayModels)
		g.Post("/v1/responses", h.gateway("chat", "responses"))
		g.Post("/v1/chat/completions", h.gateway("chat", "chat"))
		g.Post("/v1/messages", h.gateway("chat", "messages"))
		g.Post("/v1/images/generations", h.gateway("image", "images"))
		g.Post("/v1/videos", h.gateway("video", "videos"))
		g.Post("/v1/embeddings", h.gateway("embedding", "embeddings"))
		g.Post("/v1/rerank", h.gateway("rerank", "rerank"))
	})
	return h.MCPInstanceLifecycle()
}

func (h *handler) registerCore(r chi.Router) {
	r.Get("/spaces", h.listSpaces)
	r.Post("/spaces", gated(perm.SpacesManage, h.createSpace))
	r.Get("/spaces/{id}", h.getSpace)
	r.Patch("/spaces/{id}", gated(perm.SpacesManage, h.patchSpace))
	r.Delete("/spaces/{id}", h.deleteSpace)
	r.Get("/spaces/{id}/gateway/sessions", h.gatewaySessionRoute(h.listSessions))
	r.Get("/spaces/{id}/gateway/sessions/{sid}", h.gatewaySessionRoute(h.getSession))
	r.Patch("/spaces/{id}/gateway/sessions/{sid}", h.gatewaySessionRoute(h.patchSession))
	r.Delete("/spaces/{id}/gateway/sessions/{sid}", h.gatewaySessionRoute(h.deleteSession))
	r.Get("/spaces/{id}/gateway/config", h.spaceGatewayConfig)
	r.Put("/spaces/{id}/gateway/config", gated(perm.SpacesManage, h.spaceGatewayConfig))
	r.Get("/spaces/{id}/approvals", h.spaceApprovalConfig)
	r.Put("/spaces/{id}/approvals", h.spaceApprovalConfig)
	r.Get("/agents", h.listAgents)
	r.Post("/agents", gated(perm.AgentsManage, h.createAgent))
	r.Get("/agents/{id}", h.getAgent)
	r.Patch("/agents/{id}", gated(perm.AgentsManage, h.patchAgent))
	r.Delete("/agents/{id}", gated(perm.AgentsManage, h.deleteAgent))
	r.Post("/agents/{id}/duplicate", gated(perm.AgentsManage, h.duplicateAgent))
	r.Get("/cloud/search", h.searchSessions)
	r.Get("/agents/{id}/cloud/sessions", h.listSessions)
	r.Get("/agents/{id}/gateway/sessions", h.listSessions)
	r.Post("/agents/{id}/cloud/sessions", h.createSession)
	r.Get("/agents/{id}/cloud/sessions/{sid}", h.getSession)
	r.Patch("/agents/{id}/cloud/sessions/{sid}", h.patchSession)
	r.Delete("/agents/{id}/cloud/sessions/{sid}", h.deleteSession)
	r.Put("/agents/{id}/cloud/sessions/{sid}/ui-state", h.saveUIState)
	r.Post("/agents/{id}/cloud/sessions/{sid}/messages", h.sendMessage)
	r.Post("/agents/{id}/cloud/sessions/{sid}/cancel", h.cancelRun)
	r.Post("/agents/{id}/cloud/sessions/{sid}/retry", h.retryRun)
	r.Post("/agents/{id}/cloud/sessions/{sid}/regenerate", h.retryRun)
	r.Post("/agents/{id}/cloud/sessions/{sid}/continue", h.continueRun)
	r.Post("/agents/{id}/cloud/sessions/{sid}/compact", h.compactSession)
	r.Post("/agents/{id}/cloud/sessions/{sid}/fork", h.forkSession)
	r.Get("/agents/{id}/cloud/sessions/{sid}/tools", h.sessionTools)
	r.Patch("/agents/{id}/cloud/sessions/{sid}/queue/{messageId}", h.patchQueue)
	r.Delete("/agents/{id}/cloud/sessions/{sid}/queue/{messageId}", h.deleteQueue)
	r.Post("/agents/{id}/cloud/sessions/{sid}/queue/{messageId}/interrupt", h.interruptQueue)
	r.Get("/agents/{id}/cloud/config", h.cloudConfig)
	r.Put("/agents/{id}/cloud/config", gated(perm.AgentsManage, h.updateCloudConfig))
	r.Get("/agents/{id}/cloud/composer", h.composer)
	r.Get("/agents/{id}/memory", h.memoryOverview)
	r.Get("/agents/{id}/memory/items", h.listMemory)
	r.Get("/agents/{id}/memory/search", h.listMemory)
	r.Post("/agents/{id}/memory/items", h.createMemory)
	r.Patch("/agents/{id}/memory/items/{memId}", h.patchMemory)
	r.Delete("/agents/{id}/memory/items/{memId}", h.deleteMemory)
	r.Delete("/agents/{id}/memory", gated(perm.AgentsManage, h.clearMemory))
	r.Get("/agents/{id}/memory/graph", h.memoryGraph)
	r.Post("/agents/{id}/memory/edges", h.createMemoryEdge)
	r.Delete("/agents/{id}/memory/edges/{edgeId}", h.deleteMemoryEdge)
	r.Post("/agents/{id}/memory/reembed", h.reembedMemory)
	r.Get("/agents/{id}/memory/embedding-stats", h.memoryEmbeddingStats)
	r.Get("/model-router/meta", h.modelMeta)
	r.Get("/model-upstreams", h.listUpstreams)
	r.Post("/model-upstreams", h.createUpstream)
	r.Get("/model-upstreams/{id}", h.getUpstream)
	r.Patch("/model-upstreams/{id}", h.patchUpstream)
	r.Delete("/model-upstreams/{id}", h.deleteUpstream)
	r.Post("/model-upstreams/{id}/health", gated(perm.ModelsManage, h.healthUpstream))
	r.Get("/model-upstreams/{id}/models", h.modelsForUpstream)
	r.Post("/model-upstreams/{id}/sync-models", h.syncUpstreamModels)
	r.Post("/model-upstreams/batch-delete", h.batchDeleteUpstreams)
	r.Get("/upstream-models", h.listUpstreamModels)
	r.Post("/upstream-models", h.createUpstreamModel)
	r.Patch("/upstream-models/{id}", h.patchUpstreamModel)
	r.Delete("/upstream-models/{id}", h.deleteUpstreamModel)
	r.Post("/upstream-models/batch-delete", h.batchDeleteUpstreamModels)
	r.Get("/model-catalog/match", h.matchModelCatalog)
	r.Post("/model-catalog/refresh", h.refreshModelCatalog)
	r.Post("/model-catalog/import", h.importModelCatalog)
	r.Get("/model-routes", h.listModelRoutes)
	r.Post("/model-routes", h.createModelRoute)
	r.Put("/model-routes/default", h.setDefaultModelRoute)
	r.Get("/model-routes/{id}", h.getModelRoute)
	r.Patch("/model-routes/{id}", h.patchModelRoute)
	r.Delete("/model-routes/{id}", h.deleteModelRoute)
	r.Post("/model-router/chat", h.gateway("chat", "chat"))
	r.Post("/model-router/embed", h.gateway("embedding", "embeddings"))
	r.Post("/model-router/rerank", h.gateway("rerank", "rerank"))
	r.Post("/model-router/image", h.gateway("image", "images"))
	r.Post("/model-router/video", h.gateway("video", "videos"))
	r.Get("/tool-calls", h.listToolCalls)
	r.Get("/tool-calls/stats", h.toolCallStats)
	r.Get("/tool-calls/{id}", h.getToolCall)
	r.Get("/agents/{id}/tool-calls", h.listToolCalls)
	r.Get("/agents/{id}/tool-calls/stats", h.toolCallStats)
	h.registerInstances(r)
	h.registerACP(r)
	h.registerSpaceACPAgentMeta(r)
	h.registerACPLogin(r)
	h.registerACPSpaceAccount(r)
	h.registerNetwork(r)
	h.registerPlatformServices(r)
	h.registerMisc(r)
}
func principal(r *http.Request) httpx.Principal { p, _ := httpx.PrincipalFrom(r.Context()); return p }
func decodeMap(r *http.Request) (map[string]any, error) {
	var v map[string]any
	e := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20)).Decode(&v)
	return v, e
}
func statusErr(w http.ResponseWriter, e error) {
	var admission workspaceAdmissionConflict
	switch {
	case errors.As(e, &admission):
		httpx.Error(w, http.StatusConflict, admission.Error())
	case errors.Is(e, errACPCredentialBusy):
		writeACPAuthError(w, e, "ACP credentials are busy")
	case errors.Is(e, errSaaSWorkspaceNodeRequired):
		httpx.Error(w, http.StatusConflict, e.Error())
	case errors.Is(e, errSaaSLocalAccessForbidden):
		httpx.Error(w, http.StatusBadRequest, e.Error())
	case errors.Is(e, errLocalRunnerForbidden), errors.Is(e, errStdioOCIPlatformAdminRequired):
		httpx.Error(w, 403, e.Error())
	case errors.Is(e, ErrNotFound):
		httpx.Error(w, 404, "Not found")
	case errors.Is(e, ErrConflict):
		httpx.Error(w, 409, "conflict")
	default:
		httpx.Error(w, 400, e.Error())
	}
}
func raw(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

func object(v any) map[string]any {
	b, _ := json.Marshal(v)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}
func (h *handler) spaceDTO(ctx context.Context, tenant string, x Space) map[string]any {
	out := object(x)
	var count int64
	_ = h.deps.Gorm.WithContext(ctx).Model(&models.Agent{}).Where("tenant_id=? AND space_id=?", tenant, x.ID).Count(&count).Error
	out["agentCount"] = count
	out["workspaceRevision"] = nil
	out["lastMigrationId"] = nil
	if h.disallowLocalHostAccess() {
		out["workspaceHostPath"] = ""
	} else {
		root := os.Getenv("ZAKURA_WORKSPACE_ROOT")
		if root == "" {
			root = filepath.Join("data", "workspaces")
		}
		out["workspaceHostPath"] = filepath.Join(root, tenant, x.ID)
	}
	out["isDefault"] = x.Slug == "default"
	out["mcpUrl"] = strings.TrimRight(h.deps.PublicURL, "/") + "/mcp"
	return out
}
func (h *handler) agentDTO(ctx context.Context, tenant string, a Agent) map[string]any {
	out := object(a)
	out["lastError"] = nil // Nullable for older clients. Run failures belong to their messages.
	space, e := h.store.GetSpace(ctx, tenant, a.SpaceID)
	if e == nil {
		needs := space.EnableComputer && space.WorkspaceKind == "container"
		status := space.WorkspaceStatus
		if status == "" {
			status = "none"
			if needs {
				status = "idle"
			}
		}
		var container struct {
			DockerID sql.NullString `gorm:"column:docker_id"`
			Image    sql.NullString `gorm:"column:image"`
			Status   sql.NullString `gorm:"column:status"`
		}
		if err := workspaceContainerRows(h.deps.Gorm.WithContext(ctx), space).Select("docker_id,image,status").Order("created_at DESC").Take(&container).Error; err == nil && status != "error" {
			status = container.Status.String
		}
		out["spaceName"] = space.Name
		out["enableMemory"] = a.EnableMemory && spaceConfigMemoryEnabled(space.Config)
		out["enableComputer"] = space.EnableComputer
		out["workspaceImage"] = space.WorkspaceImage
		out["runtimeNodeId"] = space.RuntimeNodeID
		out["workspaceKind"] = space.WorkspaceKind
		out["workspaceStatus"] = space.WorkspaceStatus
		out["workspaceRevision"] = nil
		out["lastMigrationId"] = nil
		if h.disallowLocalHostAccess() {
			out["workspaceHostPath"] = ""
		} else {
			root := os.Getenv("ZAKURA_WORKSPACE_ROOT")
			if root == "" {
				root = filepath.Join("data", "workspaces")
			}
			out["workspaceHostPath"] = filepath.Join(root, tenant, space.ID)
		}
		out["needsContainer"] = needs
		if space.EnableComputer {
			out["stackMode"] = "display"
		} else {
			out["stackMode"] = "none"
		}
		profile := "lite"
		if space.EnableComputer {
			profile = "full"
		}
		workspaceImage := any(space.WorkspaceImage)
		if container.Image.Valid {
			workspaceImage = container.Image.String
		}
		out["workspace"] = map[string]any{"status": status, "dockerId": nullableString(container.DockerID), "image": workspaceImage, "running": status == "running", "profile": profile}
	}
	return out
}
func (h *handler) createAgentAPIKey(ctx context.Context, p httpx.Principal, a Agent) (map[string]any, error) {
	secretBytes := make([]byte, 32)
	if _, e := rand.Read(secretBytes); e != nil {
		return nil, e
	}
	rawKey := "zak_" + base64.RawURLEncoding.EncodeToString(secretBytes)
	sum := sha256.Sum256([]byte(rawKey))
	prefix := rawKey
	if len(prefix) > 11 {
		prefix = prefix[:11]
	}
	id := h.store.id()
	name := "agent:" + a.Slug
	var user, group any = p.UserID, nil
	scopes := `["*"]`
	if p.APIKey {
		// A key minted by a key gets no wider scopes than its parent, and one
		// minted by an Agent key stays in that Agent's permission group.
		user, scopes = nil, p.APIKeyScopes
		var parent models.APIKey
		if err := h.deps.Gorm.WithContext(ctx).Select("agent_id,permission_agent_id").Where("id = ? AND tenant_id = ?", p.APIKeyID, p.TenantID).Take(&parent).Error; err != nil {
			return nil, err
		}
		if parentGroup := firstNonEmpty(ptrStrValue(parent.PermissionAgentID), ptrStrValue(parent.AgentID)); parentGroup != "" {
			group = parentGroup
		}
	}
	e := h.deps.Gorm.WithContext(ctx).Table("api_keys").Create(map[string]any{"id": id, "tenant_id": p.TenantID, "user_id": user, "agent_id": a.ID, "space_id": a.SpaceID, "permission_agent_id": group, "name": name, "key_prefix": prefix, "key_hash": hex.EncodeToString(sum[:]), "scopes": scopes, "expires_at": nil, "last_used_at": nil, "revoked_at": nil, "created_at": runtimeTimeString(h.store.now())}).Error
	if e != nil {
		return nil, e
	}
	return map[string]any{"id": id, "name": name, "keyPrefix": prefix, "rawKey": rawKey}, nil
}
func (h *handler) agentCreateResponse(ctx context.Context, p httpx.Principal, a Agent, withKey bool) (map[string]any, error) {
	out := h.agentDTO(ctx, p.TenantID, a)
	out["starting"] = false
	out["apiKey"] = nil
	if withKey {
		key, e := h.createAgentAPIKey(ctx, p, a)
		if e != nil {
			return nil, e
		}
		out["apiKey"] = key
	}
	return out, nil
}

func (h *handler) listSpaces(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	x, e := h.store.ListSpaces(r.Context(), p.TenantID)
	if e != nil {
		statusErr(w, e)
		return
	}
	out := make([]map[string]any, 0, len(x))
	for _, space := range x {
		if p.IsAgentBound() {
			continue
		}
		if p.IsResourceBound() && p.SpaceID != "" && p.SpaceID != space.ID {
			continue
		}
		out = append(out, h.spaceDTO(r.Context(), p.TenantID, space))
	}
	httpx.JSON(w, 200, out)
}
func (h *handler) createSpace(w http.ResponseWriter, r *http.Request) {
	var in Space
	if httpx.DecodeJSON(r, &in) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	if in.RuntimeNodeID != nil || in.WorkspaceImage != nil || in.WorkspaceKind != "" && in.WorkspaceKind != "container" {
		httpx.Error(w, http.StatusBadRequest, "create the workspace after creating the Space")
		return
	}
	in.WorkspaceKind = "container"
	in.EnableComputer = true
	x, e := h.store.CreateSpace(r.Context(), principal(r).TenantID, in)
	if e != nil {
		statusErr(w, e)
		return
	}
	h.syncTenantGlobalSkillsToSpace(r.Context(), principal(r).TenantID, x.ID)
	h.bindTenantGlobalMCPsToSpace(r.Context(), principal(r).TenantID, x.ID)
	httpx.JSON(w, 201, h.spaceDTO(r.Context(), principal(r).TenantID, x))
}
func (h *handler) getSpace(w http.ResponseWriter, r *http.Request) {
	x, e := h.store.GetSpace(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, h.spaceDTO(r.Context(), principal(r).TenantID, x))
}
func (h *handler) patchSpace(w http.ResponseWriter, r *http.Request) {
	p, e := decodeMap(r)
	if e != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	for _, key := range []string{"enableComputer", "workspaceImage", "runtimeNodeId", "workspaceKind"} {
		if _, ok := p[key]; ok {
			httpx.Error(w, http.StatusConflict, "configure the server computer through /api/spaces/{id}/computer/config")
			return
		}
	}
	actor := principal(r)
	spaceID := chi.URLParam(r, "id")
	if rawCfg, hasConfig := p["config"]; hasConfig {
		current, err := h.store.GetSpace(r.Context(), actor.TenantID, spaceID)
		if err != nil {
			statusErr(w, err)
			return
		}
		var incoming map[string]any
		encoded, err := json.Marshal(rawCfg)
		if err != nil || json.Unmarshal(encoded, &incoming) != nil || incoming == nil {
			httpx.Error(w, http.StatusBadRequest, "invalid space configuration")
			return
		}
		existing := configMap(current.Config)
		if !reflect.DeepEqual(existing["approvals"], incoming["approvals"]) && !interactiveCan(actor, perm.ApprovalsManage) {
			httpx.PermissionDenied(w, perm.ApprovalsManage)
			return
		}
	}
	x, e := h.store.UpdateSpace(r.Context(), actor.TenantID, spaceID, p)
	if e != nil {
		statusErr(w, e)
		return
	}
	if _, hasConfig := p["config"]; hasConfig {
		if e = h.acp.enforceApprovalPolicies(actor.TenantID, "", x.ID); e != nil {
			statusErr(w, e)
			return
		}
	}
	httpx.JSON(w, 200, h.spaceDTO(r.Context(), actor.TenantID, x))
}
func (h *handler) deleteSpace(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.SpacesDelete) {
		return
	}
	p := principal(r)
	space := chi.URLParam(r, "id")
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, space, ""); err != nil {
		statusErr(w, err)
		return
	}
	if err := h.prepareSpaceDeletion(r.Context(), p.TenantID, space); err != nil {
		computerStatusError(w, err)
		return
	}
	e := h.store.DeleteSpace(r.Context(), p.TenantID, space)
	if e != nil {
		statusErr(w, e)
		return
	}
	h.cleanupDeletedSpacePlugins(r.Context(), p.TenantID, space)
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) listAgents(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	x, e := h.store.ListAgents(r.Context(), p.TenantID)
	if e != nil {
		statusErr(w, e)
		return
	}
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	spaceFilter := strings.TrimSpace(r.URL.Query().Get("spaceId"))
	out := make([]map[string]any, 0, len(x))
	for _, a := range x {
		if p.IsResourceBound() && (p.AgentID != "" && p.AgentID != a.ID || p.SpaceID != "" && p.SpaceID != a.SpaceID) {
			continue
		}
		if (spaceFilter != "" && a.SpaceID != spaceFilter) || (ref != "" && ref != a.ID && ref != a.Slug) {
			continue
		}
		out = append(out, h.agentDTO(r.Context(), p.TenantID, a))
	}
	httpx.JSON(w, 200, out)
}
func (h *handler) createAgent(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name             string          `json:"name"`
		SpaceID          string          `json:"spaceId"`
		Description      string          `json:"description"`
		Config           json.RawMessage `json:"config"`
		EnableMemory     *bool           `json:"enableMemory"`
		MemoryProviderID *string         `json:"memoryProviderId"`
		CreateAPIKey     *bool           `json:"createApiKey"`
		LegacyLastError  *string         `json:"lastError"` // Accept and ignore older clients' echoed field.
		EnableComputer   *bool           `json:"enableComputer"`
		WorkspaceImage   *string         `json:"workspaceImage"`
		AvatarColor      *string         `json:"avatarColor"`
		AvatarShape      *string         `json:"avatarShape"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	p := principal(r)
	var workspaceImage *string
	if b.WorkspaceImage != nil && strings.TrimSpace(*b.WorkspaceImage) != "" {
		candidate := strings.TrimSpace(*b.WorkspaceImage)
		if !p.IsPlatformAdmin && !isAllowedWorkspaceImage(candidate) {
			httpx.Error(w, http.StatusForbidden, "custom workspace images require platform administrator")
			return
		}
		workspaceImage = &candidate
	}
	if b.SpaceID == "" {
		spaces, e := h.store.ListSpaces(r.Context(), p.TenantID)
		if e != nil {
			statusErr(w, e)
			return
		}
		if len(spaces) == 0 {
			space, e := h.store.CreateSpace(r.Context(), p.TenantID, Space{Name: "Default", Slug: "default", EnableComputer: b.EnableComputer == nil || *b.EnableComputer, WorkspaceImage: workspaceImage, WorkspaceKind: "container", WorkspaceStatus: "ready"})
			if e != nil {
				statusErr(w, e)
				return
			}
			h.syncTenantGlobalSkillsToSpace(r.Context(), p.TenantID, space.ID)
			h.bindTenantGlobalMCPsToSpace(r.Context(), p.TenantID, space.ID)
			b.SpaceID = space.ID
		} else {
			b.SpaceID = spaces[0].ID
		}
	}
	enableMemory := true
	if b.EnableMemory != nil {
		enableMemory = *b.EnableMemory
	}
	var avatarColor, avatarShape *string
	if b.AvatarColor != nil && strings.TrimSpace(*b.AvatarColor) != "" {
		trimmed := strings.TrimSpace(*b.AvatarColor)
		avatarColor = &trimmed
	}
	if b.AvatarShape != nil && strings.TrimSpace(*b.AvatarShape) != "" {
		trimmed := strings.TrimSpace(*b.AvatarShape)
		avatarShape = &trimmed
	}
	x, e := h.store.CreateAgent(r.Context(), p.TenantID, Agent{Name: b.Name, SpaceID: b.SpaceID, Description: b.Description, Config: b.Config, EnableMemory: enableMemory, MemoryProviderID: b.MemoryProviderID, AvatarColor: avatarColor, AvatarShape: avatarShape})
	if e != nil {
		statusErr(w, e)
		return
	}
	h.installRecommendedSkills(r.Context(), p.TenantID, x.ID)
	withKey := true
	if b.CreateAPIKey != nil {
		withKey = *b.CreateAPIKey
	}
	out, e := h.agentCreateResponse(r.Context(), p, x, withKey)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 201, out)
}
func (h *handler) getAgent(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	x, e := h.store.GetAgent(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	out := h.agentDTO(r.Context(), p.TenantID, x)
	// The MCP inventory asks every MCP server in the Space for its lists, which
	// can take seconds. Profile readers (the Bot settings) pass inventory=0.
	if r.URL.Query().Get("inventory") != "0" {
		tools, resources, prompts, templates, e := h.scopedMCPInventory(r.Context(), p, x.SpaceID, x.ID)
		if e != nil {
			statusErr(w, e)
			return
		}
		out["tools"] = tools
		out["resources"] = resources
		out["prompts"] = prompts
		out["resourceTemplates"] = templates
	}
	var container struct {
		ID        string `gorm:"column:id"`
		DockerID  string `gorm:"column:docker_id"`
		Name      string `gorm:"column:name"`
		Image     string `gorm:"column:image"`
		Status    string `gorm:"column:status"`
		CreatedAt string `gorm:"column:created_at"`
		UpdatedAt string `gorm:"column:updated_at"`
	}
	space, spaceErr := h.store.GetSpace(r.Context(), p.TenantID, x.SpaceID)
	if spaceErr == nil && workspaceContainerRows(h.deps.Gorm.WithContext(r.Context()), space).Select("id,COALESCE(docker_id,'') AS docker_id,name,image,status,created_at,updated_at").Order("created_at DESC").Take(&container).Error == nil {
		out["workspaceContainer"] = map[string]any{"id": container.ID, "dockerId": container.DockerID, "name": container.Name, "image": container.Image, "status": container.Status, "createdAt": container.CreatedAt, "updatedAt": container.UpdatedAt}
	} else {
		out["workspaceContainer"] = nil
	}
	if spaceErr == nil {
		supported := space.EnableComputer && space.WorkspaceKind != "host"
		out["desktop"] = map[string]any{"enabled": supported, "supported": supported, "computer": supported, "browser": supported, "display": func() any {
			if supported {
				return ":99"
			}
			return nil
		}(), "containerStatus": space.WorkspaceStatus, "dockerId": container.DockerID, "novncUrl": nil, "novncPort": nil, "cdpUrl": nil, "cdpPort": nil, "vncPort": nil, "width": 1280, "height": 720}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) patchAgent(w http.ResponseWriter, r *http.Request) {
	p, e := decodeMap(r)
	if e != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	actor := principal(r)
	current, e := h.store.GetAgent(r.Context(), actor.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	for _, key := range []string{"enableComputer", "workspaceImage", "runtimeNodeId", "workspaceKind"} {
		if _, ok := p[key]; ok {
			httpx.Error(w, http.StatusConflict, "configure the Space server computer through /api/spaces/{id}/computer/config")
			return
		}
	}
	delete(p, "restart")
	x, e := h.store.UpdateAgent(r.Context(), actor.TenantID, current.ID, p)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, h.agentDTO(r.Context(), actor.TenantID, x))
}
func (h *handler) deleteAgent(w http.ResponseWriter, r *http.Request) {
	tenant := principal(r).TenantID
	agentID := chi.URLParam(r, "id")
	agent, _ := h.store.GetAgent(r.Context(), tenant, agentID)
	e := h.store.DeleteAgent(r.Context(), tenant, agentID)
	if e != nil {
		statusErr(w, e)
		return
	}
	h.cleanupDeletedAgentPlugins(r.Context(), tenant, agent)
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) duplicateAgent(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	a, e := h.store.GetAgent(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	a.ID = ""
	a.Name += " Copy"
	a.Slug = ""
	x, e := h.store.CreateAgent(r.Context(), p.TenantID, a)
	if e != nil {
		statusErr(w, e)
		return
	}
	out, e := h.agentCreateResponse(r.Context(), p, x, true)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 201, out)
}

func (h *handler) createSession(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Session
		InitialComputerID string `json:"initialComputerId"`
	}
	if httpx.DecodeJSON(r, &in) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	var origin botOrigin
	if len(in.Origin) > 0 && json.Unmarshal(in.Origin, &origin) != nil || origin.BotMode || origin.Platform == "zakurabot" || origin.Platform == "agent-peer" || origin.Platform == "bot-work" || origin.Platform == "group-member" || origin.Platform == "zakurabot-group" || origin.Platform == "acp-task" || in.Kind == "bot-work" {
		httpx.Error(w, 400, "reserved conversation origin")
		return
	}
	p := principal(r)
	userID := p.UserID
	if p.APIKey {
		userID = ""
	}
	agentID := chi.URLParam(r, "id")
	if in.InitialComputerID != "" {
		if in.Kind == "acp" {
			writeACPComputerFixed(w)
			return
		}
		a, err := h.store.GetAgent(r.Context(), p.TenantID, agentID)
		if err != nil {
			statusErr(w, err)
			return
		}
		if !computerScopeAllowed(p, a.SpaceID, agentID) || httpx.AuthorizeResource(r.Context(), h.deps, p, a.SpaceID, agentID) != nil {
			httpx.Error(w, http.StatusForbidden, "computer scope denied")
			return
		}
		var ok bool
		in.InitialComputerID, ok = h.prepareChatComputer(w, r, a.SpaceID, in.InitialComputerID)
		if !ok {
			return
		}
	}
	x, e := h.store.createSessionWithComputer(r.Context(), p.TenantID, userID, agentID, in.Session, in.InitialComputerID)
	if e != nil {
		if errors.Is(e, sql.ErrNoRows) && in.InitialComputerID != "" {
			computerStatusError(w, e)
			return
		}
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 201, struct {
		Session
		InitialComputerID string `json:"initialComputerId,omitempty"`
	}{x, in.InitialComputerID})
}
func (h *handler) listSessions(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	ks := strings.Split(strings.TrimSpace(r.URL.Query().Get("kinds")), ",")
	if len(ks) == 1 && (ks[0] == "" || ks[0] == "all") {
		ks = nil
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	x, e := h.store.ListSessions(r.Context(), p.TenantID, chi.URLParam(r, "id"), ks, limit, offset)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"sessions": x})
}
func (h *handler) getSession(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	a, sid := chi.URLParam(r, "id"), chi.URLParam(r, "sid")
	x, e := h.store.GetSession(r.Context(), p.TenantID, a, sid)
	if e != nil {
		statusErr(w, e)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("afterSeq"), 10, 64)
	if space, gateway := gatewaySpace(a); gateway {
		before, _ := strconv.ParseInt(r.URL.Query().Get("beforeSeq"), 10, 64)
		end := x.LastSeq
		if before > 0 {
			end = min(end, before-1)
		}
		start := after
		if after == 0 {
			start = max(int64(0), end-500)
		}
		events, err := h.store.gatewayEvents(r.Context(), p.TenantID, space, sid, start, 500)
		if err != nil {
			statusErr(w, err)
			return
		}
		kept := events[:0]
		for _, event := range events {
			if event.Seq <= end {
				kept = append(kept, event)
			}
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"session": x, "events": kept, "hasMore": start > 0, "hasMoreAfter": after > 0 && after+int64(len(kept)) < end, "queue": []any{}})
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("beforeSeq"), 10, 64)
	around, _ := strconv.ParseInt(r.URL.Query().Get("aroundSeq"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 1000 {
		limit = 200
	}
	page, e := h.store.ListEventsPage(r.Context(), p.TenantID, a, sid, after, before, around, limit)
	if e != nil {
		statusErr(w, e)
		return
	}
	queue, _ := h.store.PendingQueue(r.Context(), p.TenantID, a, sid)
	httpx.JSON(w, http.StatusOK, map[string]any{"session": x, "events": page.Events, "hasMore": page.HasMore, "hasMoreAfter": page.HasMoreAfter, "queue": queue})
}
func (h *handler) patchSession(w http.ResponseWriter, r *http.Request) {
	m, e := decodeMap(r)
	if e != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	p := principal(r)
	if requested, moving := m["project"]; moving {
		if switched, handled, err := h.patchACPProject(r.Context(), p, chi.URLParam(r, "id"), chi.URLParam(r, "sid"), requested); handled {
			if errors.Is(err, errACPProjectSwitchBusy) {
				httpx.JSON(w, http.StatusConflict, map[string]any{"error": "Agent 正在运行或启动，请等它结束后再切换项目。", "code": acpCodeBusy})
				return
			}
			if err != nil {
				statusErr(w, err)
				return
			}
			if delete(m, "project"); len(m) == 0 {
				httpx.JSON(w, http.StatusOK, switched)
				return
			}
		}
	}
	x, e := h.store.UpdateSession(r.Context(), p.TenantID, chi.URLParam(r, "id"), chi.URLParam(r, "sid"), m)
	if e != nil {
		statusErr(w, e)
		return
	}
	if title, renamed := m["title"].(string); renamed && x.Kind == "acp" {
		h.userRenamedACPSession(r.Context(), p.TenantID, x.AgentID, x.ID, title)
		x, _ = h.store.GetSession(r.Context(), p.TenantID, x.AgentID, x.ID)
	}
	httpx.JSON(w, http.StatusOK, x)
}
func (h *handler) deleteSession(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	sid := chi.URLParam(r, "sid")
	e := h.store.DeleteSession(r.Context(), p.TenantID, chi.URLParam(r, "id"), sid)
	if e != nil {
		statusErr(w, e)
		return
	}
	// An unused draft's adapter goes back to the standby pool.
	if h.acp != nil && !h.acp.reclaimDraft(p.TenantID, sid) {
		h.acp.cancelDeletedSession(p.TenantID, sid)
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) searchSessions(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	owner := r.URL.Query().Get("agentId")
	space, agent := "", owner
	if id, ok := gatewaySpace(owner); ok {
		space, agent = id, ""
	}
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, space, agent); err != nil {
		statusErr(w, ErrNotFound)
		return
	}
	x, e := h.store.searchHistory(r.Context(), p.TenantID, owner, r.URL.Query().Get("q"), r.URL.Query().Get("kind"), r.URL.Query().Get("sessionId"), limit)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"results": x})
}

type messageBody struct {
	MessageID    string          `json:"messageId"`
	Content      string          `json:"content"`
	Context      *MessageContext `json:"context,omitempty"`
	Attachments  json.RawMessage `json:"attachments"`
	Options      json.RawMessage `json:"options"`
	FollowUpMode string          `json:"followUpMode"`
	FollowUp     string          `json:"followUp"`
	ParentRunID  *string         `json:"parentRunId"`
	hasParent    bool
}

func (b *messageBody) UnmarshalJSON(data []byte) error {
	type body messageBody
	var decoded body
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for name := range fields {
		switch name {
		case "messageId", "content", "context", "attachments", "options", "followUpMode", "followUp", "parentRunId":
		default:
			return fmt.Errorf("json: unknown field %q", name)
		}
	}
	*b = messageBody(decoded)
	_, b.hasParent = fields["parentRunId"]
	return nil
}

func (h *handler) sendMessage(w http.ResponseWriter, r *http.Request) {
	var b messageBody
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	p := principal(r)
	agentID, sid := chi.URLParam(r, "id"), chi.URLParam(r, "sid")
	if sess, err := h.store.GetSession(r.Context(), p.TenantID, agentID, sid); err != nil || !canAccessSession(p, string(sess.Origin)) {
		statusErr(w, ErrNotFound)
		return
	}
	mode := b.FollowUp
	if mode == "" {
		mode = b.FollowUpMode
	}
	run, q, e := h.service.Start(r.Context(), TurnRequest{
		Tenant: p.TenantID, Agent: agentID, Session: sid,
		Content: b.Content, Context: b.Context, MessageID: b.MessageID, Attachments: b.Attachments, Options: b.Options,
		FollowUpMode: mode, QueueOnConflict: mode != "interrupt",
		ParentRunID: b.ParentRunID, HasParent: b.hasParent, UserID: p.UserID,
	})
	if e != nil {
		statusErr(w, e)
		return
	}
	if q != nil {
		httpx.JSON(w, 202, map[string]any{"queued": true, "messageId": q.ID, "mode": q.Mode})
		return
	}
	httpx.JSON(w, 202, map[string]any{"runId": run.ID})
}
func (h *handler) cancelRun(w http.ResponseWriter, r *http.Request) {
	if h.internalBotSession(r) {
		statusErr(w, ErrNotFound)
		return
	}
	p := principal(r)
	x, e := h.service.Cancel(r.Context(), p.TenantID, chi.URLParam(r, "id"), chi.URLParam(r, "sid"))
	if e != nil {
		if errors.Is(e, ErrConflict) {
			httpx.JSON(w, 200, map[string]any{"ok": false, "runId": nil})
			return
		}
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true, "runId": x.ID})
}
func (h *handler) retryRun(w http.ResponseWriter, r *http.Request) {
	h.restartRun(w, r, false)
}
func (h *handler) continueRun(w http.ResponseWriter, r *http.Request) {
	h.restartRun(w, r, true)
}
func (h *handler) restartRun(w http.ResponseWriter, r *http.Request, resume bool) {
	var b struct {
		MessageID string          `json:"messageId"`
		Options   json.RawMessage `json:"options"`
	}
	if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
		if httpx.DecodeJSON(r, &b) != nil {
			httpx.Error(w, 400, "invalid JSON")
			return
		}
	}
	p := principal(r)
	run, _, e := h.service.Start(r.Context(), TurnRequest{
		Tenant: p.TenantID, Agent: chi.URLParam(r, "id"), Session: chi.URLParam(r, "sid"),
		Options: b.Options, ReplyToMessageID: b.MessageID, UserID: p.UserID,
		Retry: !resume, SkipUserMessage: !resume, Continue: resume,
	})
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 202, map[string]any{"runId": run.ID})
}
func (h *handler) patchQueue(w http.ResponseWriter, r *http.Request) {
	if h.internalBotSession(r) {
		statusErr(w, ErrNotFound)
		return
	}
	var b messageBody
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	p := principal(r)
	x, e := h.store.UpdateQueued(r.Context(), p.TenantID, chi.URLParam(r, "id"), chi.URLParam(r, "sid"), chi.URLParam(r, "messageId"), QueueMessage{Content: b.Content, Context: b.Context, Attachments: b.Attachments, Options: b.Options})
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true, "item": x})
}
func (h *handler) deleteQueue(w http.ResponseWriter, r *http.Request) {
	if h.internalBotSession(r) {
		statusErr(w, ErrNotFound)
		return
	}
	p := principal(r)
	a, sid, mid := chi.URLParam(r, "id"), chi.URLParam(r, "sid"), chi.URLParam(r, "messageId")
	items, e := h.store.PendingQueue(r.Context(), p.TenantID, a, sid)
	if e != nil {
		statusErr(w, e)
		return
	}
	var hit *QueueMessage
	for i := range items {
		if items[i].ID == mid {
			hit = &items[i]
			break
		}
	}
	if hit == nil {
		httpx.JSON(w, 200, map[string]any{"ok": true, "removed": false})
		return
	}
	if e = h.store.DeleteQueued(r.Context(), p.TenantID, a, sid, mid); e != nil {
		statusErr(w, e)
		return
	}
	h.service.forgetACPQueueReceipt(p.TenantID, a, sid, mid)
	httpx.JSON(w, 200, map[string]any{"ok": true, "removed": true, "item": hit})
}
func (h *handler) interruptQueue(w http.ResponseWriter, r *http.Request) {
	if h.internalBotSession(r) {
		statusErr(w, ErrNotFound)
		return
	}
	p := principal(r)
	a, sid, mid := chi.URLParam(r, "id"), chi.URLParam(r, "sid"), chi.URLParam(r, "messageId")
	if e := h.service.Interrupt(r.Context(), p.TenantID, a, sid, mid); e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}

func (h *handler) cloudConfig(w http.ResponseWriter, r *http.Request) {
	a, e := h.store.GetAgent(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	config := map[string]any{}
	_ = json.Unmarshal(a.Config, &config)
	cloud, _ := config["cloud"].(map[string]any)
	if cloud == nil {
		cloud = map[string]any{}
	}
	delete(cloud, "approvals")
	var routes int64
	_ = h.deps.Gorm.WithContext(r.Context()).Model(&models.ModelRoute{}).Where("tenant_id=? AND capability='chat' AND status='ready'", principal(r).TenantID).Count(&routes).Error
	var defaults cloudConfig
	if space, err := h.store.GetSpace(r.Context(), principal(r).TenantID, a.SpaceID); err == nil {
		defaults = parseCloudConfig(space.Config)
	}
	httpx.JSON(w, 200, map[string]any{"cloud": cloud, "hasChatRoute": routes > 0, "spaceDefaults": map[string]string{"model": defaults.Model, "modelRouteId": defaults.ModelRouteID, "compactModel": defaults.CompactModel, "compactModelRouteId": defaults.CompactModelRouteID}})
}
func (h *handler) updateCloudConfig(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if json.NewDecoder(r.Body).Decode(&patch) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	delete(patch, "approvals")
	p := principal(r)
	var cloud map[string]any
	_, e := h.store.updateAgentConfig(r.Context(), p.TenantID, chi.URLParam(r, "id"), nil, func(cfg map[string]any) error {
		cloud, _ = cfg["cloud"].(map[string]any)
		if cloud == nil {
			cloud = map[string]any{}
		}
		delete(cloud, "approvals")
		mergeConfigPatch(cloud, patch)
		cfg["cloud"] = cloud
		return nil
	})
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"cloud": cloud})
}
func (h *handler) composer(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	agent, e := h.store.GetAgent(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	effectiveSkills, e := h.effectiveSkillsForTarget(r.Context(), p.TenantID, agent.SpaceID, agent.ID)
	if e != nil {
		statusErr(w, e)
		return
	}
	skills := make([]map[string]any, 0, len(effectiveSkills))
	for _, row := range effectiveSkills {
		title := row.Title
		if strings.TrimSpace(title) == "" {
			title = row.Name
		}
		skills = append(skills, map[string]any{"name": row.Name, "title": title, "description": row.Description})
	}
	groups := []map[string]any{
		{"id": "builtin:sessions", "kind": "builtin", "label": "Sessions", "tools": []string{"list_sessions", "search_sessions", "get_messages", "import_session"}},
		{"id": "builtin:automation", "kind": "builtin", "label": "Routine", "tools": []string{"list_routines", "create_routine", "update_routine", "pause_routine", "delete_routine", "run_routine", "list_automation_runs"}},
		{"id": "builtin:ask-user", "kind": "builtin", "label": "Ask user", "tools": []string{"ask_user"}},
		{"id": "builtin:delegate", "kind": "builtin", "label": "Delegate agent", "tools": []string{"delegate_agent"}},
		{"id": "builtin:acp-agents", "kind": "builtin", "label": "ACP agents", "tools": []string{"acp_agents"}},
	}
	space, _ := h.store.GetSpace(r.Context(), p.TenantID, agent.SpaceID)
	if space.EnableComputer {
		groups = append(groups,
			map[string]any{"id": "builtin:computer", "kind": "builtin", "label": "Computer environment", "tools": []string{"fs_list", "fs_read", "fs_write", "shell_exec", "apply_patch"}},
			map[string]any{"id": "builtin:desktop", "kind": "builtin", "label": "Desktop control", "tools": []string{"computer_screenshot", "computer_click", "computer_type", "computer_key", "desktop_info"}},
			map[string]any{"id": "builtin:browser", "kind": "builtin", "label": "Browser", "tools": []string{"browser_open", "browser_snapshot", "browser_click", "browser_type", "browser_back", "browser_screenshot"}},
		)
	}
	if agent.EnableMemory && spaceConfigMemoryEnabled(space.Config) {
		groups = append(groups, map[string]any{"id": "builtin:memory", "kind": "builtin", "label": "Memory", "tools": []string{"memory_search", "memory_remember"}})
	}
	connectorRefs := []string{}
	if e := h.deps.Gorm.WithContext(r.Context()).Model(&models.AgentConnectorInstallation{}).Where("tenant_id=? AND agent_id=? AND enabled=TRUE", p.TenantID, agent.ID).Order("connector_ref").Pluck("connector_ref", &connectorRefs).Error; e != nil {
		statusErr(w, e)
		return
	}
	for _, ref := range connectorRefs {
		var provider struct {
			ManifestJSON string `gorm:"column:manifest_json"`
		}
		if h.deps.Gorm.WithContext(r.Context()).Table("provider_catalog").Select("manifest_json").Where("id=? AND enabled=TRUE", ref).Take(&provider).Error == nil {
			var manifest struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			}
			_ = json.Unmarshal([]byte(provider.ManifestJSON), &manifest)
			tools := make([]string, 0, len(manifest.Tools))
			for _, tool := range manifest.Tools {
				if tool.Name != "" {
					tools = append(tools, slugify(ref)+"__"+tool.Name)
				}
			}
			if len(tools) > 0 {
				groups = append(groups, map[string]any{"id": "connector:" + ref, "kind": "connector", "label": ref, "tools": tools})
			}
		}
	}
	type mcpSummary struct {
		ID         string `gorm:"column:id"`
		Name       string `gorm:"column:name"`
		Ref        string `gorm:"column:component_ref"`
		AgentOwned bool   `gorm:"-"` // set after the scan, not a column
	}
	var spaceMCPInstances []mcpSummary
	if e := h.deps.Gorm.WithContext(r.Context()).Raw(`SELECT i.id AS id,i.name AS name,i.component_ref AS component_ref FROM component_instances i JOIN agent_bindings b ON b.instance_id=i.id WHERE b.tenant_id=? AND b.space_id=? AND b.agent_id IS NULL AND (i.agent_id IS NULL OR i.agent_id='') AND (i.owner_agent_id IS NULL OR i.owner_agent_id='') AND i.component_type='mcp' AND i.status IN ('ready','running') ORDER BY i.name`, p.TenantID, agent.SpaceID).Scan(&spaceMCPInstances).Error; e != nil {
		statusErr(w, e)
		return
	}
	var agentOwnedMCPInstances []mcpSummary
	if e := h.deps.Gorm.WithContext(r.Context()).Raw(`SELECT id AS id,name AS name,component_ref AS component_ref FROM component_instances WHERE tenant_id=? AND (owner_agent_id=? OR agent_id=?) AND component_type='mcp' AND status IN ('ready','running') ORDER BY name`, p.TenantID, agent.ID, agent.ID).Scan(&agentOwnedMCPInstances).Error; e != nil {
		statusErr(w, e)
		return
	}
	for i := range agentOwnedMCPInstances {
		agentOwnedMCPInstances[i].AgentOwned = true
	}
	spaceMCPOverrides, _ := h.loadScopedPluginOverrides(r.Context(), p.TenantID, "mcp", "space", agent.SpaceID)
	agentMCPOverrides, _ := h.loadScopedPluginOverrides(r.Context(), p.TenantID, "mcp", "agent", agent.ID)
	policies, policyErr := h.effectiveMCPPolicies(r.Context(), p.TenantID, agent.ID, agent.SpaceID)
	seenMCP := map[string]bool{}
	mcpInstances := make([]mcpSummary, 0, len(spaceMCPInstances)+len(agentOwnedMCPInstances))
	for _, item := range append(spaceMCPInstances, agentOwnedMCPInstances...) {
		if item.ID == "" || seenMCP[item.ID] || isMCPDisabledByOverrides(spaceMCPOverrides, agentMCPOverrides, item.ID, item.AgentOwned) {
			continue
		}
		if policyErr == nil && !policies.instanceAllowed(item.ID) {
			continue
		}
		seenMCP[item.ID] = true
		mcpInstances = append(mcpInstances, item)
	}
	for _, summary := range mcpInstances {
		id, name, ref := summary.ID, summary.Name, summary.Ref
		instance, err := h.getMCPInstance(r.Context(), p.TenantID, id)
		if err != nil {
			continue
		}
		// From the per-instance tools/list cache (see mcp_tools_cache.go).
		listed, err := h.listMCPToolDefinitions(r.Context(), instance)
		if err != nil {
			continue
		}
		tools := make([]string, 0, len(listed))
		for _, tool := range listed {
			if name, _ := tool["name"].(string); name != "" {
				tools = append(tools, slugify(ref)+"__"+name)
			}
		}
		if len(tools) > 0 {
			groups = append(groups, map[string]any{"id": "mcp:" + id, "kind": "mcp", "label": name, "tools": tools})
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"skills": skills, "groups": groups})
}

func (h *handler) memoryOverview(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	agent, e := h.store.GetAgent(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	type providerRow struct {
		ID         string `gorm:"column:id"`
		Name       string `gorm:"column:name"`
		Kind       string `gorm:"column:kind"`
		ConfigJSON string `gorm:"column:config_json"`
		IsDefault  bool   `gorm:"column:is_default"`
		Status     string `gorm:"column:status"`
	}
	var providerRows []providerRow
	if e := h.deps.Gorm.WithContext(r.Context()).Table("memory_providers").Select("id,name,kind,config_json,is_default,status").Where("tenant_id=? AND enabled=TRUE", p.TenantID).Order("is_default DESC,name").Find(&providerRows).Error; e != nil {
		statusErr(w, e)
		return
	}
	providers := []map[string]any{}
	var resolved map[string]any
	for _, row := range providerRows {
		item := map[string]any{"id": row.ID, "name": row.Name, "kind": row.Kind, "isDefault": row.IsDefault, "status": row.Status, "meta": map[string]any{"name": row.Kind, "description": "", "storesLocally": row.Kind != "traditional"}}
		providers = append(providers, item)
		if (agent.MemoryProviderID != nil && *agent.MemoryProviderID == row.ID) || (agent.MemoryProviderID == nil && row.IsDefault) {
			cfg := map[string]any{}
			_ = json.Unmarshal([]byte(row.ConfigJSON), &cfg)
			resolved = map[string]any{"id": row.ID, "name": row.Name, "kind": row.Kind, "config": redactConfig(cfg), "storesLocally": row.Kind != "traditional"}
		}
	}
	byLayer := map[string]int{}
	var total, pinned int
	var statRows []struct {
		Layer       string `gorm:"column:layer"`
		Count       int    `gorm:"column:count"`
		PinnedCount int    `gorm:"column:pinned_count"`
	}
	if e := memoryRows(r.Context(), h.deps.Gorm, p.TenantID, agent.ID).Select("layer,COUNT(*) AS count,SUM(CASE WHEN " + memoryPinnedPredicate + " THEN 1 ELSE 0 END) AS pinned_count").Group("layer").Find(&statRows).Error; e == nil {
		for _, row := range statRows {
			byLayer[row.Layer], total, pinned = row.Count, total+row.Count, pinned+row.PinnedCount
		}
	}
	embeddingStats := h.memoryEmbeddingCounts(r.Context(), p.TenantID, agent.ID)
	embCfg, _ := h.agentEmbeddingConfig(r.Context(), p.TenantID, agent.ID)
	var embModel any
	if embCfg != nil {
		embModel = embCfg.Model
		if embCfg.RouteSlug != "" {
			embModel = embCfg.RouteSlug
		}
		if embCfg.RouteID != "" {
			embModel = embCfg.RouteID
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"enabled": effectiveAgentMemoryEnabled(r.Context(), h.store, p.TenantID, agent), "memoryProviderId": agent.MemoryProviderID, "provider": resolved, "providers": providers, "layers": []string{"identity", "preference", "project", "fact", "episode", "note"}, "stats": map[string]any{"total": total, "pinned": pinned, "byLayer": byLayer}, "embedding": map[string]any{"enabled": embCfg != nil, "model": embModel, "stats": embeddingStats}})
}
func (h *handler) listMemory(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, e := h.store.ListMemories(r.Context(), p.TenantID, chi.URLParam(r, "id"), r.URL.Query().Get("q"), r.URL.Query().Get("layer"), limit)
	if e != nil {
		statusErr(w, e)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/search") {
		httpx.JSON(w, http.StatusOK, map[string]any{"results": items})
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "layers": []string{"identity", "preference", "project", "fact", "episode", "note"}})
}
func (h *handler) createMemory(w http.ResponseWriter, r *http.Request) {
	var in Memory
	if httpx.DecodeJSON(r, &in) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	p := principal(r)
	x, e := h.store.CreateMemory(r.Context(), p.TenantID, chi.URLParam(r, "id"), in)
	if e != nil {
		statusErr(w, e)
		return
	}
	responseRaw, _ := json.Marshal(x)
	response := map[string]any{}
	_ = json.Unmarshal(responseRaw, &response)
	if cfg, cfgErr := h.agentEmbeddingConfig(r.Context(), p.TenantID, chi.URLParam(r, "id")); cfgErr == nil && cfg != nil {
		if vector, model, embedErr := h.embedMemoryText(r.Context(), p.TenantID, cfg, x.Content); embedErr != nil {
			response["embeddingWarning"] = embedErr.Error()
		} else if embedErr = h.setMemoryEmbedding(r.Context(), p.TenantID, chi.URLParam(r, "id"), x.ID, x.Content, vector, model); embedErr != nil {
			response["embeddingWarning"] = embedErr.Error()
		}
	}
	httpx.JSON(w, http.StatusCreated, response)
}
func (h *handler) deleteMemory(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	e := h.store.DeleteMemory(r.Context(), p.TenantID, chi.URLParam(r, "id"), chi.URLParam(r, "memId"))
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) clearMemory(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	n, e := h.store.ClearMemories(r.Context(), p.TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true, "deleted": n})
}

func (h *handler) modelMeta(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, 200, map[string]any{"protocols": []string{"openai", "anthropic", "openai-compatible", "typesafe", "codex", "claude-code", "gemini-cli", "grok-build", "cursor"}, "capabilities": []string{"chat", "embedding", "rerank", "image", "video", "evaluation"}})
}
func (h *handler) listUpstreams(w http.ResponseWriter, r *http.Request) {
	x, e := h.store.ListUpstreams(r.Context(), principal(r).TenantID)
	if e != nil {
		statusErr(w, e)
		return
	}
	for i := range x {
		x[i] = redactUpstream(x[i])
	}
	httpx.JSON(w, 200, map[string]any{"upstreams": x})
}
func (h *handler) createUpstream(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	var in Upstream
	if httpx.DecodeJSON(r, &in) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	x, e := h.store.CreateUpstream(r.Context(), principal(r).TenantID, in)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 201, redactUpstream(x))
}
func (h *handler) getUpstream(w http.ResponseWriter, r *http.Request) {
	x, e := h.store.GetUpstream(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, redactUpstream(x))
}
func (h *handler) deleteUpstream(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	e := h.store.DeleteUpstream(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) healthUpstream(w http.ResponseWriter, r *http.Request) {
	u, e := h.store.GetUpstream(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	list, e := h.fetchUpstreamModelList(r.Context(), principal(r).TenantID, u)
	if e != nil {
		httpx.JSON(w, 200, map[string]any{"status": "unhealthy", "message": sanitizeOutboundErrorForSaaS(h.deps, e)})
		return
	}
	if len(list) == 0 {
		httpx.JSON(w, 200, map[string]any{"status": "empty", "message": "连接正常，但上游没有返回模型"})
		return
	}
	httpx.JSON(w, 200, map[string]any{"status": "healthy", "message": fmt.Sprintf("返回 %d 个模型", len(list)), "models": len(list)})
}
func (h *handler) listModelRoutes(w http.ResponseWriter, r *http.Request) {
	x, e := h.store.ListRoutes(r.Context(), principal(r).TenantID, r.URL.Query().Get("capability"))
	if e != nil {
		statusErr(w, e)
		return
	}
	routes, e := h.modelRoutesWithMetadata(r.Context(), principal(r).TenantID, x)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"routes": routes, "capabilities": []string{"chat", "embedding", "rerank", "image", "video", "evaluation"}})
}
func (h *handler) createModelRoute(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	var in ModelRoute
	if httpx.DecodeJSON(r, &in) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	in.IsDefault = false // Older clients include a tenant-wide preference in route payloads.
	x, e := h.store.CreateRoute(r.Context(), principal(r).TenantID, in)
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 201, x)
}
func (h *handler) deleteModelRoute(w http.ResponseWriter, r *http.Request) {
	if !requireInteractivePermission(w, r, perm.ModelsManage) {
		return
	}
	e := h.store.DeleteRoute(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) gateway(capability, operation string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := principal(r)
		if !gatewayPrincipalAllowed(p) || !apiKeyScopeAllows(p, "gateway", "gateway:"+capability) {
			writeGatewayError(w, operation, http.StatusForbidden, "API key is not bound to a Space or lacks Gateway permission", "insufficient_scope")
			return
		}
		space, err := h.store.GetSpace(r.Context(), p.TenantID, p.SpaceID)
		if err != nil {
			writeGatewayFailure(w, operation, err)
			return
		}
		var v map[string]any
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20))
		decoder.UseNumber()
		if decoder.Decode(&v) != nil || v == nil || decoder.Decode(new(any)) != io.EOF {
			writeGatewayError(w, operation, http.StatusBadRequest, "invalid JSON body", "invalid_request")
			return
		}
		var cfg map[string]any
		_ = json.Unmarshal(space.Config, &cfg)
		cloud := gwMap(cfg["cloud"])
		applyGatewayDefaults(operation, v, gwMap(cloud["gatewayRequestDefaults"]))
		model := gwStr(v["model"])
		if mapped := gwStr(gwMap(cloud["gatewayModelMap"])[model]); mapped != "" {
			model = mapped
		}
		if model == "" {
			model = spaceModelSelector(cloud, capability)
			if capability == "chat" && (gatewayHasImage(v["messages"]) || gatewayHasImage(v["input"])) {
				model = firstNonEmpty(spaceModelSelector(cloud, "vision"), model)
			}
		}
		v["model"] = model
		allowed, err := restrictGatewayTools(operation, v)
		if err != nil {
			writeGatewayFailure(w, operation, err)
			return
		}
		upstreamBody := v
		if operation == "responses" && v["previous_response_id"] != nil {
			upstreamBody, err = h.resumeGatewayResponse(r.Context(), p, v)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					writeGatewayError(w, operation, 404, "Previous response unavailable", "previous_response_not_found")
				} else {
					writeGatewayFailure(w, operation, err)
				}
				return
			}
		}
		body, _ := json.Marshal(upstreamBody)
		capture := h.captureGateway(w, p, r.Header, operation, v)
		storeResponse := operation == "responses" && v["store"] != false && p.APIKeyID != ""
		if storeResponse && capture == nil {
			writeGatewayError(w, operation, 503, "Response storage is busy", "server_error")
			return
		}
		if capture != nil {
			w = capture
			defer func() { capture.finish(err) }()
		}
		tracked := &gatewayResponseWriter{ResponseWriter: w}
		w = tracked
		ctx, cancel := context.WithCancel(withGatewayClientHeaders(r.Context(), r.Header))
		defer cancel()
		if streaming, _ := v["stream"].(bool); streaming && gwChatOperation(operation) {
			stream := newGatewayStreamWriter(ctx, w, cancel, gatewayKeepaliveInterval)
			defer stream.close()
			w = stream
		}
		resp, err := h.service.gateway.Do(ctx, p.TenantID, capability, operation, model, body)
		if err != nil {
			writeGatewayFailure(w, operation, err)
			return
		}
		resp.IncludeUsage, _ = gwMap(v["stream_options"])["include_usage"].(bool)
		resp.AllowedTools = allowed
		if capture != nil {
			resp.reportUsage = func(usage gwUsage) { capture.upstreamUsage = usage }
		}
		if storeResponse {
			resp.saveResponse = func(response map[string]any) error { return h.saveGatewayResponse(ctx, capture, v, response) }
		}
		err = copyProviderResponse(w, resp)
		if err != nil && tracked.committed.Load() && tracked.streaming.Load() {
			panic(http.ErrAbortHandler)
		}
	}
}
func (h *handler) listGatewayModels(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !gatewayPrincipalAllowed(p) || !apiKeyScopeAllows(p, "gateway", "gateway:models") {
		writeGatewayError(w, "chat", http.StatusForbidden, "API key is not bound to a Space or lacks Gateway permission", "insufficient_scope")
		return
	}
	if _, err := h.store.GetSpace(r.Context(), p.TenantID, p.SpaceID); err != nil {
		writeGatewayFailure(w, "chat", err)
		return
	}
	models, err := h.gatewayModels(r.Context(), p.TenantID)
	if err != nil {
		writeGatewayFailure(w, "chat", err)
		return
	}
	data := make([]map[string]any, 0, len(models))
	for _, model := range models {
		item := map[string]any{"id": model.ID, "object": "model", "owned_by": "zakura"}
		for key, value := range model.Metadata {
			item[key] = value
		}
		data = append(data, item)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// MCP Apps (io.modelcontextprotocol/ui, stable revision 2026-01-26), host side.
// https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx
//
// Zakura learns which tools have a UI from tools/list, hands the chat a small
// reference ({instanceId, tool, resourceUri}) in tool events, and serves the
// UI resource and the app's own tools/call and resources/read through
// endpoints that apply the normal MCP policy and approval path.

const (
	mcpAppMaxHTMLBytes   = 2 << 20
	mcpAppCacheMaxBytes  = 32 << 20
	mcpAppDefaultTTL     = 5 * time.Minute
	mcpAppMaxTTL         = time.Hour
	mcpAppMaxCSPDomains  = 32
	mcpAppToolListMaxAge = 10 * time.Minute
)

type mcpAppToolsKey struct{}

type mcpToolUI struct {
	ResourceURI string
	Visibility  []string
	seen        time.Time
}

func (u mcpToolUI) modelVisible() bool {
	return len(u.Visibility) == 0 || slices.Contains(u.Visibility, "model")
}

func (u mcpToolUI) appCallable() bool {
	return len(u.Visibility) == 0 || slices.Contains(u.Visibility, "app")
}

// mcpToolUIOf reads _meta.ui (and the deprecated flat _meta["ui/resourceUri"]).
func mcpToolUIOf(tool map[string]any) (mcpToolUI, bool) {
	meta, _ := tool["_meta"].(map[string]any)
	if meta == nil {
		return mcpToolUI{}, false
	}
	ui, _ := meta["ui"].(map[string]any)
	uri, _ := ui["resourceUri"].(string)
	if uri == "" {
		uri, _ = meta["ui/resourceUri"].(string)
	}
	if !strings.HasPrefix(uri, "ui://") || len(uri) > 2048 {
		uri = ""
	}
	out := mcpToolUI{ResourceURI: uri}
	if list, ok := ui["visibility"].([]any); ok {
		for _, v := range list {
			if s, _ := v.(string); s == "model" || s == "app" {
				out.Visibility = append(out.Visibility, s)
			}
		}
		if len(out.Visibility) == 0 {
			// An explicit empty list grants neither audience.
			out.Visibility = []string{"none"}
		}
	}
	return out, out.ResourceURI != "" || out.Visibility != nil
}

var mcpToolUICache sync.Map // instanceID \x00 tool -> mcpToolUI

func mcpToolUIKey(instanceID, tool string) string { return instanceID + "\x00" + tool }

func mcpRecordToolUI(instanceID, tool string, ui mcpToolUI, has bool) {
	if !has {
		mcpToolUICache.Delete(mcpToolUIKey(instanceID, tool))
		return
	}
	ui.seen = time.Now()
	mcpToolUICache.Store(mcpToolUIKey(instanceID, tool), ui)
}

func mcpLookupToolUI(instanceID, tool string) (mcpToolUI, bool) {
	v, ok := mcpToolUICache.Load(mcpToolUIKey(instanceID, tool))
	if !ok {
		return mcpToolUI{}, false
	}
	return v.(mcpToolUI), true
}

// mcpToolAppRef is the reference carried by tool events for a tool with a UI.
func mcpToolAppRef(tool agentTool) map[string]any {
	if tool.Kind != "mcp" {
		return nil
	}
	ui, ok := mcpLookupToolUI(tool.InstanceID, tool.LocalName)
	if !ok || ui.ResourceURI == "" {
		return nil
	}
	return map[string]any{"instanceId": tool.InstanceID, "tool": tool.LocalName, "resourceUri": ui.ResourceURI}
}

// --- UI resource cache ---------------------------------------------------

type mcpAppResource struct {
	URI           string         `json:"uri"`
	MimeType      string         `json:"mimeType"`
	HTML          string         `json:"html"`
	Digest        string         `json:"digest"`
	CSP           map[string]any `json:"csp"`
	Permissions   map[string]any `json:"permissions,omitempty"`
	PrefersBorder *bool          `json:"prefersBorder,omitempty"`
	expires       time.Time
}

var mcpAppCache = struct {
	sync.Mutex
	m     map[string]*mcpAppResource
	bytes int
}{m: map[string]*mcpAppResource{}}

func mcpAppCacheGet(key string) *mcpAppResource {
	mcpAppCache.Lock()
	defer mcpAppCache.Unlock()
	r := mcpAppCache.m[key]
	if r == nil || time.Now().After(r.expires) {
		return nil
	}
	return r
}

func mcpAppCachePut(key string, r *mcpAppResource) {
	mcpAppCache.Lock()
	defer mcpAppCache.Unlock()
	if old := mcpAppCache.m[key]; old != nil {
		mcpAppCache.bytes -= len(old.HTML)
	}
	now := time.Now()
	for k, v := range mcpAppCache.m {
		if mcpAppCache.bytes+len(r.HTML) <= mcpAppCacheMaxBytes && now.Before(v.expires) {
			continue
		}
		mcpAppCache.bytes -= len(v.HTML)
		delete(mcpAppCache.m, k)
	}
	mcpAppCache.m[key] = r
	mcpAppCache.bytes += len(r.HTML)
}

var mcpCSPSource = regexp.MustCompile(`^(https|wss)://(\*\.)?[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*(:[0-9]{1,5})?$`)

// mcpAppCSP keeps only well-formed https/wss origins from the declared
// policy; anything else is dropped, which can only make the policy stricter.
// Zakura's own origins (hosts, given lower-case "host[:port]") are never
// allowed as connect or frame targets, so an app cannot reach Zakura's API or
// frame its pages with the user's cookies.
func mcpAppCSP(raw map[string]any, zakuraHosts ...string) map[string]any {
	out := map[string]any{}
	for _, key := range []string{"connectDomains", "resourceDomains", "frameDomains", "baseUriDomains"} {
		list, _ := raw[key].([]any)
		kept := []string{}
		for _, v := range list {
			s, _ := v.(string)
			if !mcpCSPSource.MatchString(s) || len(kept) >= mcpAppMaxCSPDomains {
				continue
			}
			s = strings.ToLower(s)
			if (key == "connectDomains" || key == "frameDomains") && mcpCSPCoversHost(s, zakuraHosts) {
				continue
			}
			kept = append(kept, s)
		}
		out[key] = kept
	}
	return out
}

// mcpCSPCoversHost reports whether a source ("https://host[:port]" or
// "https://*.domain[:port]") would match any of the hosts.
func mcpCSPCoversHost(source string, hosts []string) bool {
	_, rest, _ := strings.Cut(source, "://")
	pattern, port, hasPort := strings.Cut(rest, ":")
	for _, h := range hosts {
		host, hport, hHasPort := strings.Cut(h, ":")
		if hasPort && hHasPort && port != hport {
			continue
		}
		if domain, wildcard := strings.CutPrefix(pattern, "*."); wildcard {
			if host == domain || strings.HasSuffix(host, "."+domain) {
				return true
			}
		} else if host == pattern {
			return true
		}
	}
	return false
}

// mcpZakuraHosts are this deployment's API and web origins.
func (h *handler) mcpZakuraHosts() []string {
	out := []string{}
	for _, raw := range []string{h.deps.PublicURL, h.deps.WebURL} {
		if u, err := url.Parse(strings.TrimSpace(raw)); err == nil && u.Host != "" {
			out = append(out, strings.ToLower(u.Host))
		}
	}
	return out
}

func mcpAppPermissions(raw map[string]any) map[string]any {
	out := map[string]any{}
	for _, key := range []string{"camera", "microphone", "geolocation", "clipboardWrite"} {
		if _, ok := raw[key].(map[string]any); ok {
			out[key] = map[string]any{}
		}
	}
	return out
}

// fetchMCPAppResource reads a ui:// resource from the instance that declared
// it, validates and caps it, and caches it for the server's ttlMs.
func (h *handler) fetchMCPAppResource(ctx context.Context, tenant, agent string, inst mcpInstance, uri string) (*mcpAppResource, error) {
	cacheKey := mcpDiscoverKey(inst) + "\x00" + uri
	privateKey := cacheKey + "\x00" + agent
	if r := mcpAppCacheGet(privateKey); r != nil {
		return r, nil
	}
	if r := mcpAppCacheGet(cacheKey); r != nil {
		return r, nil
	}
	raw, err := h.runAgentMCPCall(ctx, tenant, agent, inst, "resources/read", map[string]any{"uri": uri})
	if err != nil {
		return nil, err
	}
	var read struct {
		Contents []struct {
			URI      string         `json:"uri"`
			MimeType string         `json:"mimeType"`
			Text     *string        `json:"text"`
			Blob     *string        `json:"blob"`
			Meta     map[string]any `json:"_meta"`
		} `json:"contents"`
		TTLMs      *int64 `json:"ttlMs"`
		CacheScope string `json:"cacheScope"`
	}
	if json.Unmarshal(raw, &read) != nil {
		return nil, errors.New("invalid MCP App resource")
	}
	for _, c := range read.Contents {
		if c.URI != uri {
			continue
		}
		if !strings.EqualFold(strings.ReplaceAll(c.MimeType, " ", ""), mcpAppMimeType) {
			return nil, errors.New("MCP App resource is not text/html;profile=mcp-app")
		}
		var html string
		switch {
		case c.Text != nil:
			html = *c.Text
		case c.Blob != nil:
			if base64.StdEncoding.DecodedLen(len(*c.Blob)) > mcpAppMaxHTMLBytes+3 {
				return nil, errors.New("MCP App resource is too large")
			}
			decoded, err := base64.StdEncoding.DecodeString(*c.Blob)
			if err != nil {
				return nil, errors.New("invalid MCP App resource encoding")
			}
			html = string(decoded)
		default:
			return nil, errors.New("MCP App resource has no content")
		}
		if len(html) > mcpAppMaxHTMLBytes {
			return nil, errors.New("MCP App resource is too large")
		}
		ui, _ := c.Meta["ui"].(map[string]any)
		csp, _ := ui["csp"].(map[string]any)
		permissions, _ := ui["permissions"].(map[string]any)
		sum := sha256.Sum256([]byte(html))
		res := &mcpAppResource{URI: uri, MimeType: mcpAppMimeType, HTML: html, Digest: "sha256:" + hex.EncodeToString(sum[:]), CSP: mcpAppCSP(csp, h.mcpZakuraHosts()...), Permissions: mcpAppPermissions(permissions)}
		if border, ok := ui["prefersBorder"].(bool); ok {
			res.PrefersBorder = &border
		}
		ttl := mcpAppDefaultTTL
		if read.TTLMs != nil && *read.TTLMs >= 0 {
			ttl = time.Duration(*read.TTLMs) * time.Millisecond
		}
		if ttl > mcpAppMaxTTL {
			ttl = mcpAppMaxTTL
		}
		if ttl > 0 {
			res.expires = time.Now().Add(ttl)
			key := privateKey
			if read.CacheScope == "public" {
				key = cacheKey
			}
			mcpAppCachePut(key, res)
		}
		return res, nil
	}
	return nil, errors.New("MCP App resource not returned by the server")
}

// --- Endpoints -----------------------------------------------------------

func (h *handler) registerMCPApps(r chi.Router) {
	r.Get("/mcp/apps/resource", h.mcpAppResourceHTTP)
	r.Post("/mcp/apps/call", h.mcpAppCallHTTP)
	r.Post("/mcp/apps/read", h.mcpAppReadHTTP)
}

type mcpAppTarget struct {
	tenant, agent, session string
	inst                   mcpInstance
	tool                   string
	ui                     mcpToolUI
}

// mcpAppScope authorizes an app request: a user session that can see the
// Agent session, an instance that belongs to the Agent, and a source tool on
// that instance which declares a UI. Everything an app does is bound to that
// one instance.
// runID is the run whose tool call rendered the app: MCP calls are bound to
// that run's immutable computer target, like the original call.
func (h *handler) mcpAppScope(r *http.Request, agent, session, runID, instanceID, tool string) (context.Context, mcpAppTarget, error) {
	p := principal(r)
	ctx := r.Context()
	if p.APIKey || p.IsResourceBound() {
		return ctx, mcpAppTarget{}, ErrNotFound
	}
	if agent == "" || session == "" || runID == "" || instanceID == "" || tool == "" {
		return ctx, mcpAppTarget{}, errors.New("agentId, sessionId, runId, instanceId and tool are required")
	}
	if err := httpx.AuthorizeResource(ctx, h.deps, p, "", agent); err != nil {
		return ctx, mcpAppTarget{}, err
	}
	sess, err := h.store.GetSession(ctx, p.TenantID, agent, session)
	if err != nil {
		return ctx, mcpAppTarget{}, err
	}
	if !canAccessSession(p, string(sess.Origin)) {
		return ctx, mcpAppTarget{}, ErrNotFound
	}
	var belongs int
	if err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT 1 FROM cloud_agent_runs WHERE id=? AND session_id=?`), runID, session).Scan(&belongs); err != nil {
		return ctx, mcpAppTarget{}, ErrNotFound
	}
	ctx = context.WithValue(ctx, computerRunKey{}, runID)
	inst, err := h.getMCPInstance(ctx, p.TenantID, instanceID)
	if err != nil {
		return ctx, mcpAppTarget{}, err
	}
	ui, ok := mcpLookupToolUI(inst.ID, tool)
	if !ok || time.Since(ui.seen) > mcpAppToolListMaxAge {
		// Refresh what the instance declares (including app-only tools).
		listCtx, err := h.mcpAgentContext(context.WithValue(ctx, mcpAppToolsKey{}, true), p.TenantID, agent)
		if err != nil {
			return ctx, mcpAppTarget{}, err
		}
		if _, err := h.runAgentMCPCall(listCtx, p.TenantID, agent, inst, "tools/list", map[string]any{}); err != nil {
			return ctx, mcpAppTarget{}, err
		}
		ui, ok = mcpLookupToolUI(inst.ID, tool)
	}
	if !ok || ui.ResourceURI == "" {
		return ctx, mcpAppTarget{}, ErrNotFound
	}
	return ctx, mcpAppTarget{tenant: p.TenantID, agent: agent, session: session, inst: inst, tool: tool, ui: ui}, nil
}

func (h *handler) mcpAppResourceHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ctx, target, err := h.mcpAppScope(r, q.Get("agentId"), q.Get("sessionId"), q.Get("runId"), q.Get("instanceId"), q.Get("tool"))
	if err != nil {
		writeMCPError(w, err)
		return
	}
	res, err := h.fetchMCPAppResource(ctx, target.tenant, target.agent, target.inst, target.ui.ResourceURI)
	if err != nil {
		writeMCPError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"resource": res, "server": target.inst.Name, "instanceId": target.inst.ID, "tool": target.tool})
}

// mcpAppCallHTTP proxies an app's tools/call. The target tool must be on the
// app's own instance and callable by apps; the call then passes the same
// policy, approval and audit path as an Agent's tool call.
func (h *handler) mcpAppCallHTTP(w http.ResponseWriter, r *http.Request) {
	var b struct {
		AgentID    string          `json:"agentId"`
		SessionID  string          `json:"sessionId"`
		RunID      string          `json:"runId"`
		InstanceID string          `json:"instanceId"`
		Tool       string          `json:"tool"`
		Name       string          `json:"name"`
		Arguments  json.RawMessage `json:"arguments"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.Name == "" {
		httpx.Error(w, http.StatusBadRequest, "name required")
		return
	}
	ctx, target, err := h.mcpAppScope(r, b.AgentID, b.SessionID, b.RunID, b.InstanceID, b.Tool)
	if err != nil {
		writeMCPError(w, err)
		return
	}
	if len(b.Arguments) == 0 || string(b.Arguments) == "null" {
		b.Arguments = json.RawMessage(`{}`)
	}
	var object map[string]any
	if json.Unmarshal(b.Arguments, &object) != nil || object == nil {
		httpx.Error(w, http.StatusBadRequest, "arguments must be an object")
		return
	}
	if ui, ok := mcpLookupToolUI(target.inst.ID, b.Name); ok && !ui.appCallable() {
		httpx.Error(w, http.StatusForbidden, "tool is not callable by apps")
		return
	}
	modelName := mcpToolModelName(target.inst.Ref, target.inst.Name, b.Name)
	callID := "mcp-app:" + h.store.id()
	check, err := h.service.toolExecutionGuard(ctx, target.tenant, target.agent, target.session, "", callID, modelName, b.Arguments)
	if err != nil {
		writeMCPError(w, err)
		return
	}
	if err := check(); err != nil {
		writeMCPError(w, err)
		return
	}
	result, err := h.runAgentMCPCall(ctx, target.tenant, target.agent, target.inst, "tools/call", map[string]any{"name": b.Name, "arguments": b.Arguments})
	if err != nil {
		writeMCPError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"result": json.RawMessage(result)})
}

// mcpAppReadHTTP proxies an app's resources/read on its own instance.
func (h *handler) mcpAppReadHTTP(w http.ResponseWriter, r *http.Request) {
	var b struct {
		AgentID    string `json:"agentId"`
		SessionID  string `json:"sessionId"`
		RunID      string `json:"runId"`
		InstanceID string `json:"instanceId"`
		Tool       string `json:"tool"`
		URI        string `json:"uri"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.URI == "" || len(b.URI) > 4096 {
		httpx.Error(w, http.StatusBadRequest, "uri required")
		return
	}
	ctx, target, err := h.mcpAppScope(r, b.AgentID, b.SessionID, b.RunID, b.InstanceID, b.Tool)
	if err != nil {
		writeMCPError(w, err)
		return
	}
	result, err := h.runAgentMCPCall(ctx, target.tenant, target.agent, target.inst, "resources/read", map[string]any{"uri": b.URI})
	if err != nil {
		writeMCPError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"result": json.RawMessage(result)})
}

// mcpAppOnlyToolTarget resolves the model-style name of an app-only tool
// (hidden from the Agent's catalog) to its instance, so approval rules
// written against mcp__server__tool still apply to app calls.
func (h *handler) mcpAppOnlyToolTarget(ctx context.Context, tenant, agent, space, name string) (string, string) {
	for _, inst := range h.agentMCPInstances(ctx, tenant, agent, space) {
		found := ""
		mcpToolUICache.Range(func(key, value any) bool {
			instanceID, local, _ := strings.Cut(key.(string), "\x00")
			if instanceID == inst.ID && !value.(mcpToolUI).modelVisible() && mcpToolModelName(inst.Ref, inst.Name, local) == name {
				found = local
				return false
			}
			return true
		})
		if found != "" {
			return inst.ID, found
		}
	}
	return "", ""
}

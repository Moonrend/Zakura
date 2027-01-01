// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/install"
	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

var runnerTokenCache sync.Map

func newRunnerToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, e := rand.Read(raw); e != nil {
		return "", "", e
	}
	token := "rnr_" + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}

func (h *handler) authorizeRunnerNode(r *http.Request, nodeID string) bool {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.Header.Values("Authorization")) != 1 {
		return false
	}
	for key := range query {
		if strings.EqualFold(key, "token") || strings.EqualFold(key, "access_token") {
			return false
		}
	}
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer || !strings.HasPrefix(token, "rnr_") || len(token) > 4096 {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	var expectedRow struct {
		TokenHash string `gorm:"column:token_hash"`
	}
	q := h.deps.Gorm.WithContext(r.Context()).Table("runtime_nodes").Select("token_hash").Where("id = ? AND token_hash IS NOT NULL AND kind<>'local' AND NOT EXISTS (SELECT 1 FROM node_installations WHERE node_id=runtime_nodes.id)", nodeID)
	// Public script downloads may use historical manual credentials only.
	// A device's runtime bearer is scoped to the authenticated mTLS listener.
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		q = q.Where("device_certificate='' AND install_nonce=''")
	}
	if err := q.Take(&expectedRow).Error; err != nil {
		return false
	}
	expected := expectedRow.TokenHash
	return subtle.ConstantTimeCompare([]byte(expected), []byte(hex.EncodeToString(sum[:]))) == 1
}
func (h *handler) registerRuntimeNode(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID, Token, Endpoint, AgentVersion string
		Capabilities, HostInfo            json.RawMessage
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	if auth := r.Header.Values("Authorization"); len(auth) != 0 {
		if len(auth) != 1 || b.Token != "" || !strings.HasPrefix(auth[0], "Bearer ") {
			httpx.Error(w, 400, "ambiguous node authorization")
			return
		}
		b.Token = strings.TrimPrefix(auth[0], "Bearer ")
	}
	if !strings.HasPrefix(b.Token, "rnr_") || len(b.Token) > 4096 {
		httpx.Error(w, 400, "token (rnr_*) is required")
		return
	}
	// Constrain the existing token lookup to the authenticated node, including
	// legacy requests without an explicit ID.
	if b.ID == "" && r.TLS != nil && len(r.TLS.PeerCertificates) > 0 && len(r.TLS.PeerCertificates[0].URIs) == 1 {
		b.ID = strings.TrimPrefix(r.TLS.PeerCertificates[0].URIs[0].String(), "spiffe://zakura/node/")
	}
	if !h.runnerIdentity(r, "node", b.ID) || r.URL.RawQuery != "" {
		httpx.Error(w, http.StatusForbidden, "node registration denied")
		return
	}
	if strings.TrimSpace(b.Endpoint) == "" {
		httpx.Error(w, 400, "endpoint is required")
		return
	}
	h.reportRuntimeNode(w, r, b.ID, b.Token, b.Endpoint, runnerInfo{Version: b.AgentVersion, HostInfo: b.HostInfo, Capabilities: b.Capabilities})
}

// Legacy POSTs never establish an execution channel or replace a hub's report.
func (h *handler) reportRuntimeNode(w http.ResponseWriter, r *http.Request, id, token, endpoint string, info runnerInfo) {
	sum := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(sum[:])
	record, err := h.runnerRecord(r.Context(), id, hash)
	if err != nil {
		httpx.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	id = *record.ID
	installation, err := h.cacheRuntimeNodeToken(r.Context(), id, token)
	if err != nil || installation != "" {
		httpx.Error(w, http.StatusForbidden, "Compose nodes must connect through the runtime hub")
		return
	}
	if record.Status == "offline" {
		now := runtimeTimeString(h.store.now())
		updates := record.reportChanges(info, endpoint, now)
		if len(updates) > 0 {
			updates["updated_at"] = now
			res := h.deps.Gorm.WithContext(r.Context()).Table("runtime_nodes").
				Where(`id=? AND kind<>'local' AND token_hash=? AND connection_generation=? AND incarnation=? AND status='offline' AND updated_at=? AND NOT EXISTS (SELECT 1 FROM node_installations i WHERE i.node_id=runtime_nodes.id)`, id, hash, record.Generation, record.Incarnation, record.UpdatedAt).
				Where(map[string]any{"host_info_json": record.HostInfoJSON, "capabilities_json": record.CapabilitiesJSON, "agent_version": record.AgentVersion, "endpoint": record.Endpoint, "last_seen_at": record.LastSeenAt}).
				UpdateColumns(updates)
			if res.Error != nil {
				statusErr(w, res.Error)
				return
			}
			record, err = h.runnerRecord(r.Context(), id, hash)
			if err != nil {
				httpx.Error(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			if res.RowsAffected == 0 && record.Status == "offline" {
				// A concurrent identical report is already satisfied. Never replay
				// a losing update against a newer generation or unrelated change.
				if len(record.reportChanges(info, endpoint, now)) != 0 {
					httpx.Error(w, http.StatusConflict, "runtime node changed while reporting")
					return
				}
			}
		}
	}
	if endpoint != "" {
		runnerTokenCache.Delete(id)
	}
	node := h.projectRuntimeNode(record)
	httpx.JSON(w, http.StatusOK, map[string]any{"node": node})
}
func (h *handler) runtimeMeshStatus(w http.ResponseWriter, r *http.Request) {
	if h.loadPlatformHeadscaleResolved(r.Context()).Enabled {
		httpx.JSON(w, http.StatusOK, map[string]any{"meshConnected": true, "hasAuthKey": true, "tags": []any{}, "hostJoinsTailscale": true, "meshProvider": "headscale-platform"})
		return
	}
	cfg, err := h.getSetting(r.Context(), "tenant:"+principal(r).TenantID, "network:mesh")
	if err != nil {
		cfg = map[string]any{}
	}
	connected, _ := cfg["connected"].(bool)
	tags, _ := cfg["tags"].([]any)
	if tags == nil {
		tags = []any{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"meshConnected": connected, "hasAuthKey": cfg["authKeyEnc"] != nil, "tags": tags, "hostJoinsTailscale": false, "meshProvider": cfg["provider"]})
}
func (h *handler) runtimeAgentBinary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	osName, arch := chi.URLParam(r, "os"), chi.URLParam(r, "arch")
	if !runnerPlatformPart.MatchString(osName) || !runnerPlatformPart.MatchString(arch) {
		httpx.Error(w, 400, "invalid platform")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		httpx.Error(w, 401, "unauthorized")
		return
	}
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ins_") {
		if _, ok := h.validGrant(r, r.Header.Get("X-Zakura-Node")); !ok || len(r.Header.Values("X-Zakura-Node")) != 1 || len(query) != 0 && !(len(query) == 1 && len(query["version"]) == 1) {
			httpx.Error(w, 401, "unauthorized")
			return
		}
	} else if query.Has("ticket") {
		if len(r.Header.Values("Authorization")) != 0 || len(query) != 2 || len(query["ticket"]) != 1 || len(query["expires"]) != 1 || !h.authorizedBinaryTicket(r, osName, arch) {
			httpx.Error(w, http.StatusUnauthorized, "unauthorized")
			return
		}
	} else {
		token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		sum := sha256.Sum256([]byte(token))
		var count int64
		validQuery := len(query) == 0 || len(query) == 1 && len(query["version"]) == 1
		if !validQuery || !bearer || len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(token, "rnr_") || len(token) > 4096 {
			httpx.Error(w, 401, "unauthorized")
			return
		}
		err = h.deps.Gorm.WithContext(r.Context()).Table("runtime_nodes").
			Where("token_hash = ? AND device_certificate='' AND install_nonce='' AND kind<>'local' AND NOT EXISTS (SELECT 1 FROM node_installations WHERE node_id=runtime_nodes.id)", hex.EncodeToString(sum[:])).Count(&count).Error
		if err != nil || count == 0 {
			httpx.Error(w, 401, "unauthorized")
			return
		}
	}
	http.ServeFile(w, r, runnerBinaryPath(osName, arch))
}
func runnerBinaryDir() string {
	base := os.Getenv("ZAKURA_AGENT_BINARIES_DIR")
	if base == "" {
		base = os.Getenv("ZAKURA_AGENT_BINARY_DIR")
	}
	if base == "" {
		base = "../agent/dist"
	}
	return base
}

func runnerBinaryPath(osName, arch string) string {
	base := runnerBinaryDir()
	name := "zakura-agent_" + osName + "_" + arch
	legacyName := "zakura-agent"
	if osName == "windows" {
		name += ".exe"
		legacyName += ".exe"
	}
	file := filepath.Join(base, name)
	if _, err := os.Stat(file); os.IsNotExist(err) {
		// Compatibility with installations that published nested artifacts.
		file = filepath.Join(base, osName+"-"+arch, legacyName)
	}
	return file
}
func (h *handler) runtimeInstallInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := h.authorizeRuntimeNodeInstall(r.Context(), principal(r), chi.URLParam(r, "id")); err != nil {
		if errors.Is(err, errRuntimeNodeInstallForbidden) {
			httpx.Error(w, http.StatusForbidden, err.Error())
		} else {
			statusErr(w, err)
		}
		return
	}
	node, e := h.getRuntimeNodeMap(r)
	if e != nil {
		statusErr(w, e)
		return
	}
	if node["status"] == "online" || node["executable"] == true {
		installChanged(w)
		return
	}
	var revision string
	token := h.installCredential(r.Context(), chi.URLParam(r, "id"))
	if _, dev := h.devRunnerControlURL(); dev {
		s, ok := h.installSnapshot(w, r)
		if !ok {
			return
		}
		sum := sha256.Sum256([]byte(token))
		if token == "" || hex.EncodeToString(sum[:]) != s.TokenHash {
			if s.mayHaveManualInstall() {
				httpx.JSON(w, http.StatusConflict, map[string]string{
					"code": codeRunnerDevReconnect, "revision": h.installRevision(principal(r), s),
					"error": "请用原命令重新启动本地代理，或确认生成新命令。",
				})
				return
			}
			h.issueDevRunnerInstall(w, r, node, s, false)
			return
		}
	}
	if token == "" {
		s, ok := h.installSnapshot(w, r)
		if !ok {
			return
		}
		token = h.grantToken(s.offlineGrant(h.deps.Clock().Add(15 * time.Minute).Unix()))
		revision = h.installRevision(principal(r), s)
	}
	h.writeRunnerInstallInfo(w, r, node, token, revision)
}

func (h *handler) issueDevRunnerInstall(w http.ResponseWriter, r *http.Request, node map[string]any, s runnerInstallSnapshot, confirmed bool) {
	token, err := h.rotateDevRunnerToken(r.Context(), s, confirmed)
	if errors.Is(err, ErrConflict) {
		installChanged(w)
		return
	}
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "cannot prepare local device installation")
		return
	}
	h.writeRunnerInstallInfo(w, r, node, token, "")
}

func (h *handler) writeRunnerInstallInfo(w http.ResponseWriter, r *http.Request, node map[string]any, token, revision string) {
	loginServer, tsAvailable := h.runnerTailscaleMeta(r.Context(), principal(r).TenantID)
	install := h.runnerInstallPackage(node, token, "")
	if install["mode"] == "dev" {
		tsAvailable = false
	}
	installTailscale := any(nil)
	if tsAvailable {
		installTailscale = h.runnerInstallPackage(node, token, loginServer)
	}
	var meshProvider any
	if tsAvailable {
		meshProvider = "headscale-platform"
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"node": node, "revision": revision, "install": install, "installTailscale": installTailscale, "meshConnected": tsAvailable, "hostJoinsTailscale": tsAvailable, "meshProvider": meshProvider, "tokenHint": nil})
}

func (h *handler) runtimeNodeDetail(w http.ResponseWriter, r *http.Request) {
	node, err := h.getRuntimeNodeMap(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	containers, err := h.runtimeNodeContainerRows(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if err != nil {
		statusErr(w, err)
		return
	}
	loginServer, tsAvailable := h.runnerTailscaleMeta(r.Context(), principal(r).TenantID)
	var install, installTailscale any
	shared, _ := node["isShared"].(bool)
	if !shared && h.authorizeRuntimeNodeInstall(r.Context(), principal(r), chi.URLParam(r, "id")) == nil {
		if token := h.installCredential(r.Context(), chi.URLParam(r, "id")); token != "" {
			install = h.runnerInstallPackage(node, token, "")
			if tsAvailable {
				installTailscale = h.runnerInstallPackage(node, token, loginServer)
			}
		}
	}
	var meshProvider any
	if tsAvailable {
		meshProvider = "headscale-platform"
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"node": node, "containers": containers, "install": install, "installTailscale": installTailscale, "meshConnected": tsAvailable, "hostJoinsTailscale": tsAvailable, "meshProvider": meshProvider, "tailscaleError": nil, "tokenHint": nil})
}

func (h *handler) runnerInstallPackage(node map[string]any, token string, tailscaleLoginServer string) map[string]any {
	id, _ := node["id"].(string)
	slug, _ := node["slug"].(string)
	kind, _ := node["kind"].(string)
	if kind != "server" {
		kind = "computer"
	}
	query := "?kind=" + kind
	enableTailscale := tailscaleLoginServer != ""
	var tsHostname any
	if enableTailscale {
		tsHostname = runnerTailscaleHostname(slug)
		query += "&tailscale=1"
	}
	pkg := map[string]any{"compose": "", "filename": "install.sh", "script": "", "dockerRun": "", "enableTailscale": enableTailscale, "tsHostname": tsHostname, "slug": slug, "hasAuthKey": enableTailscale, "meshConnected": enableTailscale, "needsReinstall": false}
	control, server, ok := h.runnerInstallURLs()
	if !ok {
		// No HTTP installer script. A loopback dev server still accepts runner
		// tokens over plain HTTP, so offer a from-source command instead.
		if dev, isDev := h.devRunnerControlURL(); isDev && strings.HasPrefix(token, "rnr_") && !enableTailscale {
			pkg["mode"], pkg["nodeId"], pkg["devToken"] = "dev", id, token
			pkg["devCommand"] = devRunnerCommand(dev, id, kind, token)
		}
		return pkg
	}
	base := control + "/api/runtime-nodes/" + url.PathEscape(id)
	shURL, psURL := base+"/install.sh"+query, base+"/install.ps1?kind="+kind
	pkg["nodeId"], pkg["installToken"] = id, token
	pkg["kind"], pkg["controlUrl"], pkg["runnerUrl"] = kind, control, server
	if tail, ok := strings.CutPrefix(token, "ins_"); ok {
		seconds, _, _ := strings.Cut(tail, "_")
		pkg["installExpires"], _ = strconv.ParseInt(seconds, 10, 64)
	}
	pkg["bootstrapUrl"] = base + "/bootstrap.sh" + query
	pkg["installShUrl"], pkg["installPs1Url"] = shURL, psURL
	pkg["installCurl"], pkg["installPs1"] = install.ShellCommand(shURL, token), install.PowerShellCommand(psURL, token)
	pkg["script"] = runnerShellInstaller(control, server, id, kind, "")
	return pkg
}

func validRunnerInstallURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, "?#\\ \t\r\n")
}

func (h *handler) runnerInstallURLs() (control, server string, ok bool) {
	control = strings.TrimRight(h.deps.PublicURL, "/")
	// The public API cannot establish a node identity when mTLS is disabled.
	server = strings.TrimRight(h.deps.RunnerURL, "/")
	if !validRunnerInstallURL(control) || !validRunnerInstallURL(server) {
		return control, server, false
	}
	public, _ := url.Parse(control)
	hub, _ := url.Parse(server)
	if strings.EqualFold(public.Host, hub.Host) {
		return control, server, false
	}
	internal := transport.Loopback(hub.Hostname()) || strings.EqualFold(hub.Hostname(), "server") || strings.EqualFold(hub.Hostname(), "host.docker.internal")
	if internal && h.deps.DeviceIssuer != nil && h.deps.RunnerListener != nil {
		return control, control + transport.DeviceTunnelPath, len(h.deps.DeviceIssuer.ServerRoots) > 0
	}
	return control, server, !internal || transport.Loopback(public.Hostname())
}

func (h *handler) runnerTailscaleMeta(ctx context.Context, tenantID string) (string, bool) {
	resolved := h.loadPlatformHeadscaleResolved(ctx)
	if !resolved.Enabled || !validRunnerInstallURL(resolved.URL) {
		return "", false
	}
	integration := h.loadPlatformIntegration(ctx, tenantID)
	if integration == nil || integration.Status != "connected" {
		return "", false
	}
	return resolved.URL, true
}

func runnerTailscaleHostname(slug string) string {
	slug = strings.ToLower(strings.TrimSpace(slug))
	var b strings.Builder
	for _, r := range slug {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	safe := strings.Trim(b.String(), "-")
	if len(safe) > 48 {
		safe = safe[:48]
	}
	if safe == "" {
		safe = "runner"
	}
	return "zakura-" + safe
}

func (h *handler) runnerTailscalePrelude(ctx context.Context, nodeID string) string {
	var row struct {
		TenantID string `gorm:"column:tenant_id"`
		Slug     string `gorm:"column:slug"`
	}
	if e := h.deps.Gorm.WithContext(ctx).Raw(`SELECT tenant_id, slug FROM runtime_nodes WHERE id = ?`, nodeID).Scan(&row).Error; e != nil || row.TenantID == "" {
		return ""
	}
	resolved := h.loadPlatformHeadscaleResolved(ctx)
	if !validRunnerInstallURL(resolved.URL) {
		return ""
	}
	client := h.headscaleClientFor(resolved)
	if client == nil {
		return ""
	}
	if integration := h.loadPlatformIntegration(ctx, row.TenantID); integration == nil || integration.Status != "connected" {
		return ""
	}
	created, e := client.createTenantPreAuthKey(ctx, row.TenantID, false, false, 0)
	if e != nil {
		return ""
	}
	return fmt.Sprintf(`command -v tailscale >/dev/null 2>&1 || { echo 'Install Tailscale first' >&2; exit 1; }
printf '%%s\n' %s > "$tmp/ts-key"
tailscale up --login-server=%s --auth-key="file:$tmp/ts-key" --hostname=%s --accept-routes`, shellQuote(created.Key), shellQuote(resolved.URL), shellQuote(runnerTailscaleHostname(row.Slug)))
}

// projectRuntimeNode derives reachability from the actual execution channel,
// never the historical persisted status. Draining remains an operator state.
func (h *handler) projectRuntimeNode(record runnerRecord) map[string]any {
	node := runtimeNodeFromModel(record.RuntimeNode)
	node["autoUpdate"] = record.AutoUpdate
	s := h.hub.current(*record.ID, record.Generation)
	node["executable"] = s != nil
	node["status"] = runnerStatus(record.Status, s)
	if s != nil {
		node["lastSeenAt"] = runtimeTimeString(time.UnixMilli(s.lastSeen.Load()))
		if info := s.info.Load(); info != nil {
			node["hostInfo"] = json.RawMessage(validJSON(info.HostInfo, info.stable.host))
			node["capabilities"] = json.RawMessage(validJSON(info.Capabilities, info.stable.capabilities))
			if info.Version != "" {
				node["agentVersion"] = info.Version
			}
		}
	} else {
		// Old rows may still contain probes. Never display them as current.
		stable := record.metadata()
		node["hostInfo"] = json.RawMessage(stable.host)
		node["capabilities"] = json.RawMessage(stable.capabilities)
	}
	return node
}

func runnerShellInstaller(control, server, id, kind, prelude string) string {
	return "#!/bin/sh\nset +x\nset -eu\nexport ZAKURA_AGENT_SERVER=" + shellQuote(server) +
		"\nZAKURA_INSTALL_NODE=" + shellQuote(id) + "\nZAKURA_INSTALL_CONTROL=" + shellQuote(control) +
		"\nZAKURA_INSTALL_INSTANCE=" + shellQuote(install.Instance(control)) +
		"\nZAKURA_NODE_INSTANCE=" + shellQuote(install.NodeInstance(control, id, kind)) +
		"\nexport ZAKURA_AGENT_DOWNLOAD_BASE=" + shellQuote(control+"/api/runtime-nodes/agent-binaries") +
		"\nexport ZAKURA_AGENT_KIND=" + shellQuote(kind) + "\n" + strings.Replace(install.Shell, "# ZAKURA_AGENT_MESH_SETUP", prelude, 1)
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }

var errRuntimeNodeUpdateForbidden = errors.New("platform admin required")
var errRuntimeNodeInstallForbidden = errors.New("node installation permission required")

func (h *handler) authorizeRuntimeNodeInstall(ctx context.Context, actor httpx.Principal, nodeID string) error {
	if actor.APIKey || actor.OAuth || actor.SpaceID != "" || actor.AgentID != "" || !actor.Can(perm.DevicesManage) {
		return errRuntimeNodeInstallForbidden
	}
	var node struct {
		IsShared bool `gorm:"column:is_shared"`
	}
	err := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Select("is_shared").Where("tenant_id=? AND id=? AND kind<>'local'", actor.TenantID, nodeID).Take(&node).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if node.IsShared && !actor.IsPlatformAdmin {
		return errRuntimeNodeInstallForbidden
	}
	return nil
}

func (h *handler) authorizeRuntimeNodeUpdate(ctx context.Context, actor httpx.Principal, nodeID string) error {
	if !actor.IsPlatformAdmin {
		return errRuntimeNodeUpdateForbidden
	}
	var count int64
	if err := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Where("tenant_id=? AND id=?", actor.TenantID, nodeID).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return ErrNotFound
	}
	return nil
}

func (h *handler) getRuntimeNodeMap(r *http.Request) (map[string]any, error) {
	p := principal(r)
	var record runnerRecord
	err := h.deps.Gorm.WithContext(r.Context()).Where("(tenant_id=? OR is_shared=TRUE) AND id=? AND kind<>'local'", p.TenantID, chi.URLParam(r, "id")).Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	node := h.projectRuntimeNode(record)
	node["access"] = "owned"
	if record.IsShared {
		node["access"] = "shared"
	}
	h.redactRuntimeNode(p, node)
	return node, nil
}

// This public entry file contains no credentials, node metadata or mesh keys.
// It only downloads the authenticated installer from the configured HTTPS origin.
func (h *handler) runtimeAgentSetup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	control, _, ok := h.runnerInstallURLs()
	id := chi.URLParam(r, "id")
	q, err := url.ParseQuery(r.URL.RawQuery)
	if !ok || r.TLS == nil || err != nil || len(id) == 0 || len(id) > 128 || strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") != "" ||
		len(q["kind"]) != 1 || q.Get("kind") != installKind(q.Get("kind")) ||
		len(q) != 1 && !(len(q) == 2 && len(q["tailscale"]) == 1 && q.Get("tailscale") == "1") {
		http.Error(w, "Invalid installer URL", http.StatusBadRequest)
		return
	}
	base := control + "/api/runtime-nodes/" + id
	if strings.HasSuffix(r.URL.Path, "/setup.ps1") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, strings.Replace(install.SetupPowerShell, "__INSTALL_URL__", "'"+strings.ReplaceAll(base+"/install.ps1?"+q.Encode(), "'", "''")+"'", 1))
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	_, _ = io.WriteString(w, strings.NewReplacer("__INSTALL_URL__", shellQuote(base+"/install.sh?"+q.Encode()), "__KIND__", shellQuote(q.Get("kind"))).Replace(install.SetupShell))
}

func (h *handler) runnerInstallerRequest(w http.ResponseWriter, r *http.Request) (control, server, kind, proof string, ok bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	id := chi.URLParam(r, "id")
	if g, valid := h.validGrant(r, id); valid {
		proof = install.LegacyProof(id, g.TokenHash)
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q["kind"]) != 1 || q.Get("kind") != installKind(g.Kind) || len(q) != 1 && !(len(q) == 2 && len(q["tailscale"]) == 1 && q.Get("tailscale") == "1") {
			http.Error(w, "Unauthorized", 401)
			return
		}
	} else if r.TLS == nil || !h.authorizeRunnerNode(r, id) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	control, server, ok = h.runnerInstallURLs()
	if !ok {
		http.Error(w, "HTTPS installation URLs required", http.StatusServiceUnavailable)
		return
	}
	kind = "computer"
	if r.URL.Query().Get("kind") == "server" {
		kind = "server"
	}
	return
}

func (h *handler) runtimeInstallSh(w http.ResponseWriter, r *http.Request) {
	control, server, kind, proof, ok := h.runnerInstallerRequest(w, r)
	if !ok {
		return
	}
	tailscalePrelude := ""
	if r.URL.Query().Get("tailscale") == "1" {
		tailscalePrelude = h.runnerTailscalePrelude(r.Context(), chi.URLParam(r, "id"))
		if tailscalePrelude == "" {
			http.Error(w, "HTTPS mesh installation unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	script := runnerShellInstaller(control, server, chi.URLParam(r, "id"), kind, tailscalePrelude)
	_, _ = io.WriteString(w, strings.Replace(script, "# ZAKURA_AGENT_LEGACY_PROOF", "ZAKURA_LEGACY_PROOF="+shellQuote(proof), 1))
}

func (h *handler) runtimeInstallPS(w http.ResponseWriter, r *http.Request) {
	control, server, kind, proof, ok := h.runnerInstallerRequest(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "$InstallInstance = '%s'\n", install.Instance(control))
	fmt.Fprintf(w, "$NodeInstance = '%s'\n", install.NodeInstance(control, chi.URLParam(r, "id"), kind))
	fmt.Fprintf(w, "$LegacyProof = '%s'\n", proof)
	fmt.Fprintf(w, "$InstallNode = '%s'\n$InstallControl = '%s'\n", strings.ReplaceAll(chi.URLParam(r, "id"), "'", "''"), strings.ReplaceAll(control, "'", "''"))
	fmt.Fprintf(w, "$env:ZAKURA_AGENT_SERVER = '%s'\n$env:ZAKURA_AGENT_DOWNLOAD_BASE = '%s/api/runtime-nodes/agent-binaries'\n$env:ZAKURA_AGENT_KIND = '%s'\n", strings.ReplaceAll(server, "'", "''"), strings.ReplaceAll(control, "'", "''"), kind)
	_, _ = io.WriteString(w, install.PowerShell)
}

func (h *handler) runtimeBootstrapSh(w http.ResponseWriter, r *http.Request) {
	h.runtimeInstallSh(w, r)
}

type runnerUpdateJob struct {
	automatic       bool
	bundled         bool
	ID              string `json:"id"`
	NodeID          string `json:"nodeId"`
	Phase           string `json:"phase"`
	DownloadedBytes int64  `json:"downloadedBytes"`
	TotalBytes      int64  `json:"totalBytes"`
	StartedAt       int64  `json:"startedAt"`
	UpdatedAt       int64  `json:"updatedAt"`
	FinishedAt      *int64 `json:"finishedAt,omitempty"`
	Version         string `json:"version,omitempty"`
	Error           string `json:"error,omitempty"`
	Note            string `json:"note,omitempty"`
}

var runnerUpdateJobs = struct {
	sync.RWMutex
	values map[string]runnerUpdateJob
}{values: map[string]runnerUpdateJob{}}

func (h *handler) runtimeNodeVersion(w http.ResponseWriter, r *http.Request) {
	node, err := h.getRuntimeNodeMap(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	reported, _ := node["agentVersion"]
	result := map[string]any{"version": reported, "image": nil, "containerId": nil, "live": false, "reportedVersion": reported}
	if session, err := h.hub.get(chi.URLParam(r, "id")); err == nil && node["executable"] == true {
		if info := session.info.Load(); info != nil && info.Version != "" {
			result["version"], result["live"] = info.Version, true
			if node["access"] != "shared" || principal(r).IsPlatformAdmin {
				result["image"] = info.BinPath
			}
		}
	}
	httpx.JSON(w, http.StatusOK, result)
}
func (h *handler) runtimeUpdateInfo(w http.ResponseWriter, r *http.Request) {
	if err := h.authorizeRuntimeNodeUpdate(r.Context(), principal(r), chi.URLParam(r, "id")); err != nil {
		if errors.Is(err, errRuntimeNodeUpdateForbidden) {
			httpx.Error(w, http.StatusForbidden, err.Error())
		} else {
			statusErr(w, err)
		}
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		httpx.Error(w, http.StatusBadRequest, "id required")
		return
	}
	runnerUpdateJobs.RLock()
	job, ok := runnerUpdateJobs.values[id]
	runnerUpdateJobs.RUnlock()
	if !ok || job.NodeID != chi.URLParam(r, "id") {
		statusErr(w, ErrNotFound)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"update": job})
}
func (h *handler) runtimeUpdateRunner(w http.ResponseWriter, r *http.Request) {
	if err := h.authorizeRuntimeNodeUpdate(r.Context(), principal(r), chi.URLParam(r, "id")); err != nil {
		if errors.Is(err, errRuntimeNodeUpdateForbidden) {
			httpx.Error(w, http.StatusForbidden, err.Error())
		} else {
			statusErr(w, err)
		}
		return
	}
	session, err := h.hub.get(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusConflict, err.Error())
		return
	}
	var body struct {
		Image, URL, SHA256, Version string
		RecreateDelayMS             int `json:"recreateDelayMs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.URL != "" || body.Image != "" || body.SHA256 != "" {
		if !validRunnerUpdate(gwOr(body.URL, body.Image), body.SHA256) {
			httpx.Error(w, 400, "自定义升级需要 HTTPS 二进制地址和对应文件的 SHA-256")
			return
		}
		body.SHA256 = strings.TrimSpace(body.SHA256)
	}
	if body.Version == "" {
		body.Version = os.Getenv("ZAKURA_AGENT_VERSION")
	}
	if body.Image == "" {
		body.Image = body.URL
	}
	jobID := h.store.id()
	now := h.store.now().UnixMilli()
	job := runnerUpdateJob{ID: jobID, NodeID: chi.URLParam(r, "id"), Phase: "queued", StartedAt: now, UpdatedAt: now, Version: body.Version}
	runnerUpdateJobs.Lock()
	runnerUpdateJobs.values[jobID] = job
	runnerUpdateJobs.Unlock()
	go h.runRunnerUpdate(h.deps.RunContext(), session, job, body.URL, body.Image, body.SHA256, body.RecreateDelayMS)
	httpx.JSON(w, http.StatusAccepted, map[string]any{"image": body.Image, "scheduled": true, "version": body.Version, "update": job})
}
func (h *handler) runRunnerUpdate(ctx context.Context, session *runnerSession, job runnerUpdateJob, downloadURL, image, sha string, delay int) {
	streamID := "update-" + job.ID
	set := func(update func(*runnerUpdateJob)) {
		runnerUpdateJobs.Lock()
		value := runnerUpdateJobs.values[job.ID]
		update(&value)
		value.UpdatedAt = h.store.now().UnixMilli()
		runnerUpdateJobs.values[job.ID] = value
		runnerUpdateJobs.Unlock()
	}
	unsubscribe := session.onStream(streamID, func(channel string, data []byte) {
		if channel != "progress" {
			return
		}
		var progress struct {
			Phase                       string
			DownloadedBytes, TotalBytes int64
		}
		if json.Unmarshal(data, &progress) == nil {
			set(func(j *runnerUpdateJob) {
				if progress.Phase != "" {
					j.Phase = progress.Phase
				}
				j.DownloadedBytes = progress.DownloadedBytes
				j.TotalBytes = progress.TotalBytes
			})
		}
	})
	defer unsubscribe()
	set(func(j *runnerUpdateJob) { j.Phase = "downloading" })
	session.updateNotice("downloading")
	type updateResult struct {
		OK              bool   `json:"ok"`
		AlreadyCurrent  bool   `json:"alreadyCurrent"`
		InstalledSHA256 string `json:"installedSha256"`
		Note            string `json:"note"`
	}
	var result updateResult
	ctx, cancel := context.WithTimeout(ctx, 12*time.Minute)
	defer cancel()
	var err error
	if downloadURL == "" {
		downloadURL = image
	}
	if downloadURL == "" {
		downloadURL, sha, err = h.bundledRunnerUpdate(ctx, session)
	}
	params := map[string]any{"url": downloadURL, "sha256": sha, "version": job.Version, "automatic": job.automatic, "restart": true, "recreateDelayMs": delay, "progressStream": streamID}
	for pass := 0; pass < 2 && err == nil; pass++ {
		if job.automatic && !session.autoUpdateEnabled(ctx) {
			err = errors.New("设备自动更新已关闭或不可用")
			break
		}
		result = updateResult{}
		err = session.call(ctx, "sys.update", params, &result)
		if pass == 1 && err == nil && result.OK && (result.AlreadyCurrent || result.InstalledSHA256 == "") {
			err = errors.New("Mac 代理未确认新的签名身份")
		}
		if err != nil || !result.OK || result.AlreadyCurrent {
			break
		}
		set(func(j *runnerUpdateJob) { j.Phase = "restarting" })
		// Mac bundles are signed locally after verifying the release. Check the
		// new process against the exact signed executable before reporting success.
		expected := sha
		macBundle := session.hasMenu() && result.InstalledSHA256 != ""
		if macBundle {
			expected = result.InstalledSHA256
		}
		var migration *runnerSession
		migration, err = h.waitForRunnerDigest(ctx, job.NodeID, expected)
		if err != nil || migration == nil || !macBundle {
			break
		}
		// Never loop on a failed migration or resolve a different release.
		if pass != 0 {
			err = errors.New("Mac 代理签名迁移未完成")
			break
		}
		session = migration
	}
	finished := h.store.now().UnixMilli()
	set(func(j *runnerUpdateJob) {
		j.FinishedAt = &finished
		if err != nil || !result.OK {
			j.Phase = "failed"
			if err != nil {
				j.Error = err.Error()
			} else {
				j.Error = result.Note
			}
		} else {
			j.Phase = "completed"
			j.Note = result.Note
		}
	})
	if err != nil || !result.OK {
		session.updateNotice("failed")
	} else if result.AlreadyCurrent {
		session.updateNotice("current")
	} else if current, e := h.hub.get(job.NodeID); e == nil {
		current.updateNotice("completed")
	}
}
func (h *handler) refreshWorkspaceImage(w http.ResponseWriter, r *http.Request) {
	if err := h.authorizeRuntimeNodeUpdate(r.Context(), principal(r), chi.URLParam(r, "id")); err != nil {
		if errors.Is(err, errRuntimeNodeUpdateForbidden) {
			httpx.Error(w, http.StatusForbidden, err.Error())
		} else {
			statusErr(w, err)
		}
		return
	}
	var servers int64
	if err := h.deps.Gorm.WithContext(r.Context()).Table("runtime_nodes").Where("id=? AND tenant_id=? AND kind='server'", chi.URLParam(r, "id"), principal(r).TenantID).Count(&servers).Error; err != nil {
		statusErr(w, err)
		return
	}
	if servers != 1 {
		httpx.Error(w, http.StatusBadRequest, "只有 Docker 服务器支持工作区镜像更新")
		return
	}
	var body struct {
		Image           string `json:"image"`
		RecreateRunning *bool  `json:"recreateRunning"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.Image == "" {
		body.Image = "sunwuyuan/zakura-workspace-dev:latest"
	}
	if !isValidOCIImageRef(body.Image) {
		httpx.Error(w, http.StatusBadRequest, "invalid workspace image")
		return
	}
	session, err := h.hub.get(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err = session.call(r.Context(), "docker.pull", map[string]any{"image": body.Image}, nil); err != nil {
		httpx.Error(w, http.StatusBadGateway, err.Error())
		return
	}
	recreated := []map[string]any{}
	removed := []map[string]any{}
	if body.RecreateRunning == nil || *body.RecreateRunning {
		_, targets, err := h.workspaceImagePlan(r.Context(), principal(r).TenantID, session, body.Image, false)
		if err != nil {
			httpx.Error(w, http.StatusBadGateway, err.Error())
			return
		}
		for _, target := range targets {
			item, err := h.upgradeWorkspace(r.Context(), session, target)
			if err != nil {
				h.serverComputerLifecycleError(w, err)
				return
			}
			removed = append(removed, map[string]any{"spaceId": target.space.ID, "dockerId": target.container.DockerID, "name": target.container.Name})
			if item.DockerID != "" {
				recreated = append(recreated, map[string]any{"agentId": item.Labels["zakura.agent"], "spaceId": target.space.ID, "dockerId": item.DockerID, "name": item.Name})
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"image": body.Image, "images": []string{body.Image}, "status": "updated", "recreated": recreated, "removed": removed})
}
func (h *handler) runtimeImageUpdates(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	nodeID := chi.URLParam(r, "id")
	var nodeCount int64
	if err := h.deps.Gorm.WithContext(r.Context()).Table("runtime_nodes").Where("id=? AND (tenant_id=? OR is_shared=TRUE) AND kind='server'", nodeID, p.TenantID).Count(&nodeCount).Error; err != nil {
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
	session, err := h.hub.get(nodeID)
	if err != nil {
		httpx.Error(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	result, _, err := h.workspaceImagePlan(r.Context(), p.TenantID, session, "", false)
	if err != nil {
		httpx.Error(w, http.StatusBadGateway, err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"images": result, "checkedAt": h.store.now().UnixMilli()})
}
func (h *handler) runtimeNodeContainers(w http.ResponseWriter, r *http.Request) {
	out, err := h.runtimeNodeContainerRows(r.Context(), principal(r).TenantID, chi.URLParam(r, "id"))
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"containers": out})
}

func (h *handler) runtimeNodeContainerRows(ctx context.Context, tenant, nodeID string) ([]map[string]any, error) {
	rows, err := h.deps.Gorm.WithContext(ctx).Raw(`SELECT id,docker_id,name,image,purpose,status,allocated_to,runtime_node_id,created_at,updated_at,labels_json FROM managed_containers WHERE tenant_id=? AND runtime_node_id=? ORDER BY created_at DESC,id`, tenant, nodeID).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, image, purpose, status, c, u string
		var docker, allocated, node *string
		var labels string
		if err := rows.Scan(&id, &docker, &name, &image, &purpose, &status, &allocated, &node, &c, &u, &labels); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "dockerId": docker, "name": name, "image": image, "purpose": purpose, "status": status, "allocatedTo": allocated, "runtimeNodeId": node, "createdAt": c, "updatedAt": u, "orchestration": containerOrchestration(labels)})
	}
	return out, rows.Err()
}

type containerGroup struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Service string `json:"service,omitempty"`
}

func containerOrchestration(raw string) *containerGroup {
	var labels map[string]string
	if json.Unmarshal([]byte(raw), &labels) != nil {
		return nil
	}
	if stack := strings.TrimSpace(labels["com.docker.stack.namespace"]); stack != "" {
		return &containerGroup{Kind: "swarm", Name: stack, Service: labels["com.docker.swarm.service.name"]}
	}
	if project := strings.TrimSpace(labels["com.docker.compose.project"]); project != "" {
		return &containerGroup{Kind: "compose", Name: project, Service: labels["com.docker.compose.service"]}
	}
	if name := strings.TrimSpace(labels["com.zakura.group"]); name != "" {
		return &containerGroup{Kind: "group", Name: name}
	}
	return nil
}
func (h *handler) runtimeNodeAllocate(w http.ResponseWriter, r *http.Request) {
	var b map[string]any
	if json.NewDecoder(r.Body).Decode(&b) != nil {
		httpx.Error(w, 400, "invalid JSON")
		return
	}
	b["runtimeNodeId"] = chi.URLParam(r, "id")
	raw, _ := json.Marshal(b)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	h.allocateContainer(w, r)
}
func (h *handler) deleteWorkspaceResidual(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !requireInteractivePermission(w, r, perm.DevicesManage) {
		return
	}
	nodeID := chi.URLParam(r, "nodeId")
	agentID := chi.URLParam(r, "agentId")
	var nodeSpaceRow struct {
		Storage         string  `gorm:"column:storage_root"`
		SpaceID         string  `gorm:"column:space_id"`
		RuntimeNodeID   *string `gorm:"column:runtime_node_id"`
		WorkspaceStatus string  `gorm:"column:workspace_status"`
	}
	e := h.deps.Gorm.WithContext(r.Context()).Raw(`SELECT n.storage_root AS storage_root,a.space_id AS space_id,s.runtime_node_id AS runtime_node_id,s.workspace_status AS workspace_status FROM runtime_nodes n JOIN agents a ON a.tenant_id=n.tenant_id JOIN spaces s ON s.tenant_id=a.tenant_id AND s.id=a.space_id WHERE n.tenant_id=? AND n.id=? AND a.id=?`, p.TenantID, nodeID, agentID).Take(&nodeSpaceRow).Error
	if e != nil {
		statusErr(w, ErrNotFound)
		return
	}
	storage, space := strings.TrimSpace(nodeSpaceRow.Storage), nodeSpaceRow.SpaceID
	if nodeSpaceRow.RuntimeNodeID != nil && *nodeSpaceRow.RuntimeNodeID == nodeID && (nodeSpaceRow.WorkspaceStatus == "running" || nodeSpaceRow.WorkspaceStatus == "starting") {
		httpx.Error(w, http.StatusConflict, "workspace is actively running on this node")
		return
	}
	var activeContainers int64
	if err := h.deps.Gorm.WithContext(r.Context()).Table("managed_containers").Where("tenant_id=? AND runtime_node_id=? AND space_id=? AND status IN ('created','running','starting')", p.TenantID, nodeID, space).Count(&activeContainers).Error; err != nil {
		statusErr(w, err)
		return
	}
	if activeContainers > 0 {
		httpx.Error(w, http.StatusConflict, "workspace is actively running on this node")
		return
	}
	if p.TenantID == "" || space == "" || filepath.Base(p.TenantID) != p.TenantID || filepath.Base(space) != space || p.TenantID == "." || p.TenantID == ".." || space == "." || space == ".." {
		httpx.Error(w, http.StatusForbidden, "Forbidden")
		return
	}
	dataDir := strings.TrimSpace(h.deps.DataDir)
	if dataDir == "" || storage == "" {
		httpx.Error(w, http.StatusForbidden, "Forbidden")
		return
	}
	absDataDir, e := filepath.Abs(filepath.Clean(dataDir))
	if e != nil {
		httpx.Error(w, http.StatusForbidden, "Forbidden")
		return
	}
	if resolvedDataDir, resolveErr := filepath.EvalSymlinks(absDataDir); resolveErr == nil {
		absDataDir = resolvedDataDir
	}
	absStorage, e := filepath.Abs(filepath.Clean(storage))
	if e != nil {
		httpx.Error(w, http.StatusForbidden, "Forbidden")
		return
	}
	if resolvedStorage, resolveErr := filepath.EvalSymlinks(absStorage); resolveErr == nil {
		absStorage = resolvedStorage
	}
	relStorage, e := filepath.Rel(absDataDir, absStorage)
	if e != nil || relStorage == ".." || strings.HasPrefix(relStorage, ".."+string(filepath.Separator)) || filepath.IsAbs(relStorage) {
		httpx.Error(w, http.StatusForbidden, "Forbidden")
		return
	}
	base := filepath.Join(absStorage, "workspaces")
	root := filepath.Join(base, p.TenantID, space)
	if resolvedRoot, resolveErr := filepath.EvalSymlinks(root); resolveErr == nil {
		root = resolvedRoot
	} else if !errors.Is(resolveErr, os.ErrNotExist) {
		httpx.Error(w, http.StatusForbidden, "Forbidden")
		return
	} else {
		parent := filepath.Dir(root)
		if resolvedParent, pErr := filepath.EvalSymlinks(parent); pErr == nil {
			root = filepath.Join(resolvedParent, filepath.Base(root))
		}
	}
	relBase, e := filepath.Rel(base, root)
	if e != nil || relBase == "." || relBase == ".." || strings.HasPrefix(relBase, ".."+string(filepath.Separator)) || filepath.IsAbs(relBase) {
		httpx.Error(w, http.StatusForbidden, "Forbidden")
		return
	}
	relDataDir, e := filepath.Rel(absDataDir, root)
	if e != nil || relDataDir == "." || relDataDir == ".." || strings.HasPrefix(relDataDir, ".."+string(filepath.Separator)) || filepath.IsAbs(relDataDir) {
		httpx.Error(w, http.StatusForbidden, "Forbidden")
		return
	}
	if e = os.RemoveAll(root); e != nil {
		statusErr(w, e)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (h *handler) runtimeDocker(w http.ResponseWriter, r *http.Request) {
	if !principal(r).IsPlatformAdmin {
		httpx.Error(w, http.StatusForbidden, "platform admin required")
		return
	}
	raw, _, e := dockerCall(r.Context(), http.MethodGet, "/version", nil)
	if e != nil {
		httpx.JSON(w, 200, map[string]any{"available": false, "error": e.Error()})
		return
	}
	var version any
	_ = json.Unmarshal(raw, &version)
	httpx.JSON(w, 200, map[string]any{"available": true, "version": version, "goos": runtime.GOOS, "goarch": runtime.GOARCH})
}

var _ = context.Background
var _ = errors.Is

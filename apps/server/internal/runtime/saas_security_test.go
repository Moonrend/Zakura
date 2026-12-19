// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/go-chi/chi/v5"
)

func testSaaSDeps(t *testing.T) *appdeps.Dependencies {
	t.Helper()
	d := testDeps(t)
	d.Edition = "saas"
	d.MultiTenant = true
	// Simulate production SaaS: even if AllowPrivateUpstreams was set true by
	// loopback reverse-proxy config, AllowPrivateProviders() must be false.
	d.AllowPrivateUpstreams = true
	d.ProviderTestPrivate = false
	if d.AllowPrivateProviders() {
		t.Fatal("expected AllowPrivateProviders() to be false in production SaaS mode")
	}
	return d
}

func doRecorderJSON(t *testing.T, router http.Handler, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.NewDecoder(rec.Body).Decode(&out)
	return rec.Code, out
}

func TestSaaSBlocksLocalModelUpstreamsAndMCPAndSSH(t *testing.T) {
	deps := testSaaSDeps(t)
	tok := seedProviderAdmin(t, deps, "saas-tenant")
	router := chi.NewRouter()
	RegisterRoutes(router, deps)

	// 1. Ollama protocol must be blocked in SaaS mode.
	code, out := doRecorderJSON(t, router, http.MethodPost, "/api/model-upstreams", tok, map[string]any{
		"name":     "Local Ollama",
		"protocol": "ollama",
		"config":   map[string]any{"baseUrl": "https://ollama.example.com/v1"},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for ollama upstream in SaaS, got %d: %#v", code, out)
	}

	// 2. Local / loopback / docker internal / RFC1918 Base URLs must be blocked in SaaS mode.
	for _, unsafeURL := range []string{
		"http://127.0.0.1:11434/v1",
		"http://localhost:8000/v1",
		"http://host.docker.internal:11434/v1",
		"http://192.168.1.50:8080/v1",
		"http://10.0.0.8:8080/v1",
		"http://169.254.169.254/latest/meta-data",
	} {
		code, out = doRecorderJSON(t, router, http.MethodPost, "/api/model-upstreams", tok, map[string]any{
			"name":     "Unsafe",
			"protocol": "openai-compatible",
			"config":   map[string]any{"baseUrl": unsafeURL, "apiKey": "sk-test"},
		})
		if code != http.StatusBadRequest {
			t.Fatalf("expected 400 for unsafe upstream URL %s in SaaS, got %d: %#v", unsafeURL, code, out)
		}
	}

	// 3. Public HTTPS upstream succeeds, and PATCHing it to a local URL is blocked.
	code, out = doRecorderJSON(t, router, http.MethodPost, "/api/model-upstreams", tok, map[string]any{
		"name":     "Public OpenAI",
		"protocol": "openai",
		"config":   map[string]any{"baseUrl": "https://api.openai.com/v1", "apiKey": "sk-public"},
	})
	if code != http.StatusCreated {
		t.Fatalf("expected public upstream to succeed in SaaS, got %d: %#v", code, out)
	}
	upID := out["id"].(string)

	code, out = doRecorderJSON(t, router, http.MethodPatch, "/api/model-upstreams/"+upID, tok, map[string]any{
		"config": map[string]any{"baseUrl": "http://127.0.0.1:11434/v1"},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected PATCH to local baseUrl to fail with 400, got %d: %#v", code, out)
	}

	// 4. MCP probe & import to localhost/private IPs must be blocked in SaaS mode.
	code, out = doRecorderJSON(t, router, http.MethodPost, "/api/mcp/probe", tok, map[string]any{
		"url": "http://127.0.0.1:3000/mcp",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for local MCP probe in SaaS, got %d: %#v", code, out)
	}

	code, spaceOut := doRecorderJSON(t, router, http.MethodPost, "/api/spaces", tok, map[string]any{"name": "Main"})
	if code != http.StatusCreated {
		t.Fatalf("create space: %d %#v", code, spaceOut)
	}
	spaceID := spaceOut["id"].(string)

	code, out = doRecorderJSON(t, router, http.MethodPost, "/api/mcp/import", tok, map[string]any{
		"name":    "Local MCP",
		"url":     "http://host.docker.internal:8080/mcp",
		"spaceId": spaceID,
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for local MCP import in SaaS, got %d: %#v", code, out)
	}

	// 5. SSH computer targeting localhost/private IP must be blocked at save time in SaaS mode.
	code, out = doRecorderJSON(t, router, http.MethodPost, "/api/spaces/"+spaceID+"/computers", tok, map[string]any{
		"name":     "Local SSH",
		"provider": "ssh",
		"config": map[string]string{
			"host":       "127.0.0.1",
			"port":       "22",
			"user":       "root",
			"privateKey": "-----BEGIN OPENSSH PRIVATE KEY-----\ntest\n-----END OPENSSH PRIVATE KEY-----",
		},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for local SSH host in SaaS, got %d: %#v", code, out)
	}
}

func TestSaaSBlocksLocalFilesystemAndRedactsHostInfo(t *testing.T) {
	t.Setenv("ZAKURA_WORKSPACE_ROOT", "/var/lib/zakura-secret-host-root")
	deps := testSaaSDeps(t)
	tok := seedProviderAdmin(t, deps, "saas-tenant")
	router := chi.NewRouter()
	RegisterRoutes(router, deps)

	// 1. Space & Agent DTOs must NOT leak ZAKURA_WORKSPACE_ROOT in SaaS mode.
	code, spaceOut := doRecorderJSON(t, router, http.MethodPost, "/api/spaces", tok, map[string]any{"name": "Cloud Space"})
	if code != http.StatusCreated {
		t.Fatalf("create space: %d %#v", code, spaceOut)
	}
	if hostPath, _ := spaceOut["workspaceHostPath"].(string); hostPath != "" {
		t.Fatalf("leaked space workspaceHostPath in SaaS mode: %q", hostPath)
	}
	spaceID := spaceOut["id"].(string)

	code, agentOut := doRecorderJSON(t, router, http.MethodPost, "/api/agents", tok, map[string]any{
		"name":    "Assistant",
		"spaceId": spaceID,
	})
	if code != http.StatusCreated {
		t.Fatalf("create agent: %d %#v", code, agentOut)
	}
	if hostPath, _ := agentOut["workspaceHostPath"].(string); hostPath != "" {
		t.Fatalf("leaked agent workspaceHostPath in SaaS mode: %q", hostPath)
	}

	// 2. Accessing /api/spaces/{id}/fs without a bound isolated runtime node MUST NOT touch local server disk.
	code, fsOut := doRecorderJSON(t, router, http.MethodGet, "/api/spaces/"+spaceID+"/fs/list", tok, nil)
	if code != http.StatusConflict {
		t.Fatalf("expected 409 when accessing uninitialized workspace fs in SaaS mode, got %d: %#v", code, fsOut)
	}

	// 3. Shared platform runtime node must redact endpoint, storageRoot, and hostInfo IPs/hostname/interfaces for tenant users,
	//    and reject attaching non-container remote_agent computers to shared platform nodes.
	seedTenant(t, deps, "platform-tenant")
	now := deps.Clock().UTC().Format(time.RFC3339Nano)
	rawHostInfo := `{"os":"linux","arch":"amd64","platform":"ubuntu-24.04","hostname":"prod-saas-worker-01.internal","primaryIp":"10.24.0.15","storageRoot":"/var/lib/zakura","interfaces":[{"name":"eth0","mac":"aa:bb:cc:dd:ee:ff","ipv4":["10.24.0.15"]}]}`
	if _, err := deps.DB.Exec(
		deps.Rebind(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,endpoint,capabilities_json,host_info_json,storage_root,labels_json,is_shared,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,TRUE,?,?)`),
		"shared-node-1", "platform-tenant", "SaaS Cloud Pool", "saas-cloud-pool", "server", "online", "http://10.24.0.15:9090", `{"docker":true,"dockerCreateReceipts":true}`, rawHostInfo, "/var/lib/zakura-host", `{}`, now, now,
	); err != nil {
		t.Fatal(err)
	}

	code, nodesOut := doRecorderJSON(t, router, http.MethodGet, "/api/runtime-nodes", tok, nil)
	if code != http.StatusOK {
		t.Fatalf("list runtime nodes: %d %#v", code, nodesOut)
	}
	nodes, _ := nodesOut["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("expected 1 shared node, got %#v", nodesOut)
	}
	sharedNode := nodes[0].(map[string]any)
	if sharedNode["endpoint"] != nil {
		t.Fatalf("leaked shared node internal endpoint: %#v", sharedNode["endpoint"])
	}
	if sharedNode["storageRoot"] != "" {
		t.Fatalf("leaked shared node storageRoot: %#v", sharedNode["storageRoot"])
	}
	hostInfoMap, _ := sharedNode["hostInfo"].(map[string]any)
	for _, forbidden := range []string{"hostname", "primaryIp", "interfaces", "storageRoot", "tailscale"} {
		if _, exists := hostInfoMap[forbidden]; exists {
			t.Fatalf("leaked shared node hostInfo[%s]: %#v", forbidden, hostInfoMap)
		}
	}
	if hostInfoMap["os"] != "linux" || hostInfoMap["arch"] != "amd64" {
		t.Fatalf("expected safe platform fields preserved, got %#v", hostInfoMap)
	}

	// 4. Tenant cannot attach a host-level remote_agent computer to a shared platform node.
	code, attachOut := doRecorderJSON(t, router, http.MethodPost, "/api/spaces/"+spaceID+"/computers", tok, map[string]any{
		"name":          "Escape Attempt",
		"provider":      "remote_agent",
		"runtimeNodeId": "shared-node-1",
	})
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 attaching remote_agent to shared platform node, got %d: %#v", code, attachOut)
	}
}

func TestSanitizeOutboundErrorForSaaS(t *testing.T) {
	deps := testSaaSDeps(t)
	rawErr := errors.New(`Get "http://10.24.0.15:8080/v1/models": open /var/lib/zakura/certs/ca.pem: no such file`)
	sanitized := sanitizeOutboundErrorForSaaS(deps, rawErr)
	if strings.Contains(sanitized, "10.24.0.15") || strings.Contains(sanitized, "/var/lib/zakura") {
		t.Fatalf("expected private IP and host path scrubbed, got %q", sanitized)
	}
}

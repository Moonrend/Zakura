package runtime

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func runtimeNodeCreateServer(t *testing.T, devHTTP bool) (*httptest.Server, string) {
	t.Helper()
	d := testDeps(t)
	d.DevHTTP = devHTTP
	if devHTTP {
		d.PublicURL = "http://localhost:8787"
	}
	token := seedProviderAdmin(t, d, "tenant")
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return server, token
}

// Chinese names have no ASCII slug. Two such devices, or two devices with the
// same name, previously collided on UNIQUE(tenant_id,slug) and leaked 23505.
func TestCreateRuntimeNodeSlugsAreUniquePerTenant(t *testing.T) {
	server, token := runtimeNodeCreateServer(t, true)
	slugs := map[string]bool{}
	for _, name := range []string{"我的电脑", "办公室服务器", "我的电脑", "Build Box", "Build Box"} {
		code, out := doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes", token, map[string]any{"name": name, "kind": "computer"})
		if code != 201 {
			t.Fatalf("create %q: %d %#v", name, code, out)
		}
		node := out["node"].(map[string]any)
		slug, _ := node["slug"].(string)
		if slug == "" || slugs[slug] || node["name"] != name {
			t.Fatalf("create %q: slug %q (seen %v)", name, slug, slugs)
		}
		slugs[slug] = true
	}
	if !slugs["build-box"] {
		t.Fatalf("ASCII names keep their readable slug: %v", slugs)
	}
}

func TestCreateRuntimeNodeExplicitDuplicateSlugIsCodedConflict(t *testing.T) {
	server, token := runtimeNodeCreateServer(t, true)
	body := map[string]any{"name": "一号机", "slug": "lab-1", "kind": "computer"}
	if code, out := doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes", token, body); code != 201 {
		t.Fatalf("first: %d %#v", code, out)
	}
	code, out := doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes", token, body)
	if code != 409 || out["code"] != "runtime_node_slug_taken" {
		t.Fatalf("duplicate slug: %d %#v", code, out)
	}
	message, _ := out["error"].(string)
	if strings.Contains(message, "constraint") || strings.Contains(message, "UNIQUE") || strings.Contains(message, "pq:") {
		t.Fatalf("raw database error surfaced: %q", message)
	}
	code, out = doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes", token, map[string]any{"name": "x", "slug": "Bad Slug!", "kind": "computer"})
	if code != 400 || out["code"] != "runtime_node_slug_invalid" {
		t.Fatalf("invalid slug: %d %#v", code, out)
	}
	code, out = doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes", token, map[string]any{"name": "  "})
	if code != 400 || out["code"] != "runtime_node_name_required" {
		t.Fatalf("blank name: %d %#v", code, out)
	}
}

// Local development has no mTLS listener or device issuer. The device must
// still get a usable loopback command instead of an empty install package.
func TestCreateRuntimeNodeLocalDevelopmentCommand(t *testing.T) {
	server, token := runtimeNodeCreateServer(t, true)
	code, out := doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes", token, map[string]any{"name": "本机", "kind": "server"})
	if code != 201 {
		t.Fatalf("create: %d %#v", code, out)
	}
	install, _ := out["install"].(map[string]any)
	command, _ := install["devCommand"].(string)
	runnerToken, _ := out["token"].(string)
	if install["mode"] != "dev" || !strings.Contains(command, "ZAKURA_DEV_HTTP=1") || !strings.Contains(command, "-server 'http://localhost:8787'") ||
		!strings.Contains(command, "-kind server") || !strings.Contains(command, "'"+runnerToken+"'") {
		t.Fatalf("dev install command: %#v", install)
	}
	node := out["node"].(map[string]any)["id"].(string)
	// A dev server restart drops the in-memory token cache. Reopening the
	// device must issue a fresh loopback token instead of failing.
	runnerTokenCache.Delete(node)
	code, info := doJSON(t, server.Client(), "GET", server.URL+"/api/runtime-nodes/"+node+"/install", token, nil)
	again, _ := info["install"].(map[string]any)
	if code != 200 || again["mode"] != "dev" || again["devToken"] == runnerToken || !strings.HasPrefix(again["devToken"].(string), "rnr_") {
		t.Fatalf("dev reopen: %d %#v", code, info)
	}
	code, out = doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes/register", runnerToken, map[string]any{"id": node, "endpoint": "https://127.0.0.1:9000"})
	if code != 401 {
		t.Fatalf("rotated dev token still registers: %d %#v", code, out)
	}
	code, out = doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes/register", again["devToken"].(string), map[string]any{"id": node, "endpoint": "https://127.0.0.1:9000"})
	if code != 200 {
		t.Fatalf("fresh dev token: %d %#v", code, out)
	}
	// Once a device has used its token, viewing must not invalidate it.
	runnerTokenCache.Delete(node)
	code, info = doJSON(t, server.Client(), "GET", server.URL+"/api/runtime-nodes/"+node+"/install", token, nil)
	if code != 409 || info["code"] != "runner_install_dev_reconnect" {
		t.Fatalf("dev reopen after connect: %d %#v", code, info)
	}
	code, out = doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes/register", again["devToken"].(string), map[string]any{"id": node, "endpoint": "https://127.0.0.1:9000"})
	if code != 200 {
		t.Fatalf("used dev token was rotated by a read: %d %#v", code, out)
	}
	code, info = doJSON(t, server.Client(), "GET", server.URL+"/api/runtime-nodes/"+node+"/install", token, nil)
	if code != 409 || info["revision"] == nil {
		t.Fatal("missing dev reissue confirmation")
	}
	code, out = doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes/"+node+"/install/reissue", token, map[string]any{"confirm": true, "revision": info["revision"]})
	if code != 200 {
		t.Fatalf("confirmed local reissue: %d", code)
	}
	replacement := out["install"].(map[string]any)["devToken"].(string)
	for candidate, want := range map[string]int{again["devToken"].(string): 401, replacement: 200} {
		code, _ = doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes/register", candidate, map[string]any{"id": node, "endpoint": "https://127.0.0.1:9000"})
		if code != want {
			t.Fatalf("registration after reissue: got %d, want %d", code, want)
		}
	}
}

// Without a node listener a device can never connect. Do not create an
// orphan row; tell the operator what to configure.
func TestCreateRuntimeNodeWithoutRunnerListenerIsCoded(t *testing.T) {
	server, token := runtimeNodeCreateServer(t, false)
	code, out := doJSON(t, server.Client(), "POST", server.URL+"/api/runtime-nodes", token, map[string]any{"name": "远程", "kind": "computer"})
	if code != 503 || out["code"] != "runner_listener_unconfigured" {
		t.Fatalf("create without listener: %d %#v", code, out)
	}
	code, list := doJSON(t, server.Client(), "GET", server.URL+"/api/runtime-nodes", token, nil)
	if code != 200 || len(list["nodes"].([]any)) != 0 {
		t.Fatalf("orphan node created: %d %#v", code, list)
	}
}

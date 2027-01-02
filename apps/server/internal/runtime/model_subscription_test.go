// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func TestSubscriptionAuthorization(t *testing.T) {
	for _, protocol := range []string{"codex", "grok-build", "claude-code", "gemini-cli", "cursor"} {
		t.Run(protocol, func(t *testing.T) {
			h, r := newTestSecurityHandler(t)
			seedTenant(t, h.deps, "tenant")
			actor := httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "owner"}
			ctx := context.Background()
			up, err := h.store.CreateUpstream(ctx, "tenant", Upstream{Name: protocol, Protocol: protocol})
			if err != nil {
				t.Fatal(err)
			}
			path := "/api/model-upstreams/" + up.ID
			if up.Status != "auth_required" || redactUpstream(up).Auth.LoggedIn {
				t.Fatal("fresh subscription already logged in")
			}
			post := func(action string, body any, want int) map[string]any {
				t.Helper()
				w := serveAs(r, actor, "POST", path+"/auth/"+action, body)
				if w.Code != want || strings.Contains(w.Body.String(), "secret-") {
					t.Fatalf("%s: http %d %s", action, w.Code, w.Body.String())
				}
				var result map[string]any
				_ = json.Unmarshal(w.Body.Bytes(), &result)
				return result
			}
			var challenge string
			var polls int
			if protocol == "cursor" {
				if _, err := exec.LookPath("node"); err != nil {
					t.Skip("requires Node.js")
				}
				file := filepath.Join(t.TempDir(), "test.mjs")
				if err := os.WriteFile(file, []byte(`if(process.argv[2]==="login") {console.log(JSON.stringify({url:"https://cursor.com/login"}));console.log(JSON.stringify({apiKey:"secret-access",apiKeyExpiresAtMs:Date.now()+3600000}))}else{console.log('[{"id":"model"}]')}`), 0600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("ZAKURA_CURSOR_HELPER", file)
			}
			client := &http.Client{Transport: deviceRoundTripper(func(req *http.Request) (*http.Response, error) {
				token := `{"access_token":"secret-access","refresh_token":"secret-refresh","expires_in":3600}`
				switch req.URL.String() {
				case grokDeviceURL:
					if req.FormValue("client_id") != grokClientID || !strings.Contains(req.FormValue("scope"), "grok-cli:access") {
						t.Fatal("missing Grok client")
					}
					return deviceResponse(200, `{"device_code":"secret-device","user_code":"ABCD","verification_uri":"https://accounts.x.ai/device","interval":8}`), nil
				case grokTokenURL:
					if req.FormValue("device_code") != "secret-device" {
						t.Fatal("lost device code")
					}
					polls++
					if polls == 1 {
						return deviceResponse(400, `{"error":"slow_down"}`), nil
					}
					return deviceResponse(200, token), nil
				case codexDeviceIssuer + "/api/accounts/deviceauth/usercode":
					return deviceResponse(200, `{"device_auth_id":"secret-device","user_code":"ABCD","interval":"7"}`), nil
				case codexDeviceIssuer + "/api/accounts/deviceauth/token":
					polls++
					if polls == 1 {
						return deviceResponse(403, `{}`), nil
					}
					return deviceResponse(200, `{"authorization_code":"secret-code","code_verifier":"secret-verifier"}`), nil
				case codexDeviceIssuer + "/oauth/token":
					if req.FormValue("code_verifier") != "secret-verifier" || req.FormValue("code") != "secret-code" {
						t.Fatal("bad exchange")
					}
					return deviceResponse(200, token), nil
				case claudeTokenURL, geminiTokenURL:
					var fields map[string]string
					if protocol == "claude-code" {
						_ = json.NewDecoder(req.Body).Decode(&fields)
					} else {
						fields = map[string]string{"code": req.FormValue("code"), "code_verifier": req.FormValue("code_verifier")}
					}
					sum := sha256.Sum256([]byte(fields["code_verifier"]))
					if fields["code"] != "secret-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
						t.Fatal("PKCE verifier missing")
					}
					return deviceResponse(200, token), nil
				}
				if req.Header.Get("Authorization") != "Bearer secret-access" {
					t.Fatal("missing bearer")
				}
				if protocol == "claude-code" && req.Header.Get("anthropic-beta") == "" {
					t.Fatal("missing OAuth beta")
				}
				if protocol == "grok-build" && req.Header.Get("X-Grok-Client-Version") == "" {
					t.Fatal("missing Grok client version on model discovery")
				}
				switch req.URL.Path {
				case "/backend-api/codex/models":
					return deviceResponse(200, `{"models":[{"slug":"model"}]}`), nil
				case "/v1internal:fetchAvailableModels":
					return deviceResponse(200, `{"models":{"model":{}}}`), nil
				case "/v1/models":
					return deviceResponse(200, `{"data":[{"id":"model"}]}`), nil
				}
				t.Fatalf("unexpected URL %s", req.URL.Path)
				return nil, nil
			})}
			h.deps.HTTPClient = client
			h.service.gateway.providerClient = client
			start := post("start", nil, 200)
			id := start["loginId"]
			body := map[string]any{"loginId": id}
			if id == nil || start["kind"] != subscriptionKind(protocol) || start["verificationUrl"] == nil {
				t.Fatal(start)
			}
			actor.UserID = "other"
			post("cancel", body, 200)
			actor.UserID = "owner"
			var done map[string]any
			switch start["kind"] {
			case "device":
				pending := post("poll", body, 200)
				if pending["status"] != "pending" || protocol == "grok-build" && pending["interval"] != float64(13) {
					t.Fatal(pending)
				}
				done = post("poll", body, 200)
			case "pkce":
				link, _ := url.Parse(start["verificationUrl"].(string))
				challenge = link.Query().Get("code_challenge")
				code := "secret-code"
				if protocol == "claude-code" {
					post("submit", map[string]any{"loginId": id, "code": "wrong#state"}, 400)
					code += "#" + link.Query().Get("state")
				}
				done = post("submit", map[string]any{"loginId": id, "code": code}, 200)
			case "sdk":
				deadline := time.Now().Add(10 * time.Second)
				for time.Now().Before(deadline) {
					done = post("poll", body, 200)
					if done["status"] != "pending" {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			if done["status"] != "complete" {
				t.Fatal(done)
			}
			post("poll", body, 404)
			saved, err := h.store.GetUpstream(ctx, "tenant", up.ID)
			if err != nil || saved.Status != "ready" || strings.Contains(string(saved.Config), "secret-") || !redactUpstream(saved).Auth.LoggedIn {
				t.Fatal("encrypted credentials not published", err)
			}
			for _, endpoint := range []string{path, "/api/model-upstreams"} {
				w := serveAs(r, actor, "GET", endpoint, nil)
				if w.Code != 200 || !strings.Contains(w.Body.String(), `"loggedIn":true`) || strings.Contains(w.Body.String(), "credentialEnc") {
					t.Fatal("bad login snapshot", w.Code)
				}
			}
			list, err := h.fetchUpstreamModelList(ctx, "tenant", saved)
			if err != nil || len(list) != 1 || list[0].ID != "model" {
				t.Fatal("model discovery", err, list)
			}
			post("logout", nil, 200)
			cleared, _ := h.store.GetUpstream(ctx, "tenant", up.ID)
			if redactUpstream(cleared).Auth.LoggedIn || strings.Contains(string(cleared.Config), "credentialEnc") {
				t.Fatal("logout retained credentials")
			}
		})
	}
}

func TestSubscriptionImportRefresh(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant")
	ctx := context.Background()
	actor := httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "owner"}
	u, err := h.store.CreateUpstream(ctx, "tenant", Upstream{Name: "Gemini", Protocol: "gemini-cli"})
	if err != nil {
		t.Fatal(err)
	}
	post := func(b any, want int) {
		t.Helper()
		w := serveAs(r, actor, "POST", "/api/model-upstreams/"+u.ID+"/auth/submit", b)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	for _, s := range []string{"", `{}`, `{"tokens":{}}`, `{"access_token":"***"}`, `{"access_token":"bad token"}`} {
		post(map[string]any{"credentialsJson": s}, 400)
	}
	post(map[string]any{"code": "never-save-code"}, 400)
	var count atomic.Int32
	h.service.gateway.providerClient = &http.Client{Transport: deviceRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v1internal:fetchAvailableModels" {
			if req.Header.Get("Authorization") == "Bearer rejected" {
				return deviceResponse(401, `{}`), nil
			}
			return deviceResponse(200, `{"models":{"gemini":{}}}`), nil
		}
		count.Add(1)
		if req.URL.String() != geminiTokenURL || req.FormValue("refresh_token") != "refresh" || req.FormValue("client_secret") == "" {
			t.Error("bad refresh")
		}
		return deviceResponse(200, `{"access_token":"renewed","expires_in":3600}`), nil
	})}
	post(map[string]any{"credentialsJson": fmt.Sprintf(`{"credentials":{"access_token":"initial","refresh_token":"refresh","expiry_date":%d}}`, time.Now().Add(30*time.Second).UnixMilli())}, 200)
	post(map[string]any{"credentialsJson": `{"access_token":"rejected"}`}, 400)
	before, _ := h.store.GetUpstream(ctx, "tenant", u.ID)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cfg, err := h.service.gateway.authorizedConfig(ctx, "tenant", before)
			if err != nil || cfg.APIKey != "renewed" || cfg.RefreshToken != "refresh" {
				t.Error("failed refresh", err)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal("refresh count", count.Load())
	}
	post(map[string]any{"credentialsJson": `{"tokens":{"accessToken":"replacement"}}`}, 200)
	after, _ := h.store.GetUpstream(ctx, "tenant", u.ID)
	cfg, err := loadUpstreamConfig(h.deps.Secret, "tenant", after)
	if err != nil || cfg.APIKey != "replacement" || cfg.RefreshToken != "" || cfg.ExpiresAt != 0 {
		t.Fatal("leaked old account")
	}
	var old map[string]any
	_ = json.Unmarshal(before.Config, &old)
	if h.service.gateway.storeSubscription(ctx, "tenant", before, old, subscriptionToken{Access: "late"}) == nil {
		t.Fatal("stale credential overwrote account")
	}
}

func TestSubscriptionRefreshFailure(t *testing.T) {
	h, _ := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant")
	ctx := context.Background()
	u, err := h.store.CreateUpstream(ctx, "tenant", Upstream{Name: "Gemini", Protocol: "gemini-cli", Config: raw(map[string]any{"accessToken": "expired", "refreshToken": "refresh", "oauthExpiresAt": time.Now().Add(-time.Hour).UnixMilli()})})
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []int{503, 400} {
		h.service.gateway.providerClient = &http.Client{Transport: deviceRoundTripper(func(req *http.Request) (*http.Response, error) {
			return deviceResponse(status, `{"error":"invalid_grant"}`), nil
		})}
		if _, err = h.service.gateway.authorizedConfig(ctx, "tenant", u); err == nil {
			t.Fatal("expired token accepted")
		}
		saved, err := h.store.GetUpstream(ctx, "tenant", u.ID)
		if err != nil || redactUpstream(saved).Auth.LoggedIn != (status == 503) || string(saved.Config) != string(u.Config) {
			t.Fatal("incorrect status after refresh failure", status, err)
		}
	}
}

func TestSubscriptionGateway(t *testing.T) {
	for _, protocol := range []string{"codex", "gemini-cli", "grok-build", "claude-code", "cursor"} {
		t.Run(protocol, func(t *testing.T) {
			h, _ := newTestSecurityHandler(t)
			g := h.service.gateway
			if protocol == "cursor" {
				if _, err := exec.LookPath("node"); err != nil {
					t.Skip("requires Node.js")
				}
				file := filepath.Join(t.TempDir(), "test.mjs")
				if err := os.WriteFile(file, []byte(`import {readFileSync} from 'node:fs';const req=JSON.parse(readFileSync(0,'utf8'));if(process.argv[2]==="prompt" && req.apiKey==="sentinel" && req.model==="my-model" && req.text.includes("hi"))console.log('{"text":"answer"}')`), 0600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("ZAKURA_CURSOR_HELPER", file)
			}
			g.providerClient = &http.Client{Transport: deviceRoundTripper(func(req *http.Request) (*http.Response, error) {
				if req.Header.Get("Authorization") != "Bearer sentinel" {
					t.Fatal("missing access token")
				}
				if version := req.Header.Get("X-Grok-Client-Version"); (version != "") != (protocol == "grok-build") {
					t.Fatalf("unexpected Grok client version %q for %s", version, protocol)
				}
				var body map[string]any
				if json.NewDecoder(req.Body).Decode(&body) != nil {
					t.Fatal("invalid request")
				}
				if req.URL.Path == "/v1internal:loadCodeAssist" {
					return deviceResponse(200, `{"cloudaicompanionProject":"my-project"}`), nil
				}
				if body["model"] != "my-model" {
					t.Fatal("missing model")
				}
				switch req.URL.Path {
				case "/backend-api/codex/responses":
					if body["stream"] != true || body["store"] != false || body["instructions"] != "test" || len(gwSlice(body["input"])) != 1 {
						t.Fatal(body)
					}
					resp := deviceResponse(200, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"answer\"}\n\n"+`data: {"type":"response.completed","response":{"object":"response","status":"completed","model":"my-model","output":[{"role":"assistant","type":"message","content":[{"type":"output_text","text":"answer"}]}],"usage":{"input_tokens":2,"output_tokens":1}}}`+"\n\n")
					resp.Header.Set("Content-Type", "text/event-stream")
					return resp, nil
				case "/v1internal:generateContent":
					if body["project"] != "my-project" || len(gwSlice(gwMap(body["request"])["contents"])) != 1 {
						t.Fatal(body)
					}
					return deviceResponse(200, `{"response":{"candidates":[{"content":{"parts":[{"text":"answer"}]}}]}}`), nil
				case "/v1/messages":
					if req.Header.Get("x-api-key") != "" || req.Header.Get("anthropic-beta") == "" {
						t.Fatal("incorrect Claude headers")
					}
					return deviceResponse(200, `{"content":[{"type":"text","text":"answer"}]}`), nil
				case "/v1/chat/completions":
					if protocol != "grok-build" {
						t.Fatal("incorrect provider dialect")
					}
					return deviceResponse(200, `{"choices":[{"message":{"role":"assistant","content":"answer"}}]}`), nil
				}
				t.Fatal(req.URL.Path)
				return nil, nil
			})}
			for _, stream := range []bool{false, true} {
				query := fmt.Sprintf(`{"messages":[{"role":"system","content":"test"},{"role":"user","content":"hi"}],"stream":%v}`, stream)
				resp, err := g.doCandidate(context.Background(), "tenant", "chat", []byte(query), ModelRoute{Model: "my-model"}, Upstream{Protocol: protocol, Config: raw(map[string]string{"accessToken": "sentinel"})})
				if err != nil {
					t.Fatal(err)
				}
				result, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil || strings.Count(string(result), "answer") != 1 || stream && protocol == "codex" && !strings.Contains(string(result), "[DONE]") {
					t.Fatal(string(result), err)
				}
			}
		})
	}
}

func TestCursorToolChoice(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node.js")
	}
	file := filepath.Join(t.TempDir(), "cursor.mjs")
	if err := os.WriteFile(file, []byte(`import {readFileSync} from 'node:fs';
const req = JSON.parse(readFileSync(0, 'utf8'));
if (req.text === 'user: hi\n' && !req.tools) console.log('{"text":"answer"}');`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZAKURA_CURSOR_HELPER", file)
	h, _ := newTestSecurityHandler(t)
	upstream := Upstream{Protocol: "cursor", Config: raw(map[string]string{"accessToken": "sentinel"})}
	for _, tc := range []struct {
		choice string
		reject bool
	}{
		{``, false}, {`,"tool_choice":"auto"`, false}, {`,"tool_choice":"none"`, false},
		{`,"tool_choice":"required"`, true},
		{`,"tool_choice":{"type":"function","function":{"name":"search"}}`, true},
	} {
		query := `{"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"search"}}]` + tc.choice + `}`
		resp, err := h.service.gateway.doCandidate(context.Background(), "tenant", "chat", []byte(query), ModelRoute{Model: "my-model"}, upstream)
		if resp != nil {
			resp.Body.Close()
		}
		if tc.reject {
			if _, ok := err.(gatewayParameterError); !ok {
				t.Fatalf("expected parameter error for %q, got %v", tc.choice, err)
			}
		} else if err != nil || resp == nil {
			t.Fatalf("expected text reply for %q, got %v", tc.choice, err)
		}
	}
}

func TestSubscriptionGeminiQuotaDiscovery(t *testing.T) {
	h, _ := newTestSecurityHandler(t)
	h.service.gateway.providerClient = &http.Client{Transport: deviceRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer test-token" || req.Method != "POST" {
			t.Fatal("incorrect Gemini request")
		}
		switch req.URL.Path {
		case "/v1internal:fetchAvailableModels":
			return deviceResponse(404, `{}`), nil
		case "/v1internal:loadCodeAssist":
			return deviceResponse(200, `{"cloudaicompanionProject":"my-project"}`), nil
		case "/v1internal:retrieveUserQuota":
			var body map[string]string
			if json.NewDecoder(req.Body).Decode(&body) != nil || body["project"] != "my-project" {
				t.Fatal("missing project")
			}
			return deviceResponse(200, `{"buckets":[{"modelId":"gemini-pro"},{"modelId":"gemini-flash"},{"modelId":"gemini-pro"},{}]}`), nil
		}
		t.Fatal(req.URL.Path)
		return nil, nil
	})}
	models, err := h.fetchUpstreamModelList(context.Background(), "tenant", Upstream{Protocol: "gemini-cli", Config: raw(map[string]string{"accessToken": "test-token"})})
	if err != nil || len(models) != 2 || models[0].ID != "gemini-flash" || models[1].ID != "gemini-pro" {
		t.Fatal(models, err)
	}
}

func TestACPLoginCommandsByProfile(t *testing.T) {
	for profile, want := range map[string]string{"claude-code": "claude auth login --claudeai", "codex": "codex login --device-auth", "copilot": "copilot login --device-code", "grok": "grok login --device-auth", "gemini-cli": "exec gemini", "kimi-code": "kimi login", "fx": "fx login", "opencode": "opencode auth login", "pi": "pi --no-session"} {
		t.Run(profile, func(t *testing.T) {
			cmd := acpLoginCommand(profile + ".p-0123456789abcdef")
			if !strings.Contains(strings.Join(cmd, " "), want) {
				t.Fatal(cmd)
			}
		})
	}
}

func TestSubscriptionCancelAndRegionDenial(t *testing.T) {
	h, r := newTestSecurityHandler(t)
	seedTenant(t, h.deps, "tenant")
	ctx := context.Background()
	actor := httpx.Principal{TenantID: "tenant", Role: "owner", UserID: "owner"}
	u, err := h.store.CreateUpstream(ctx, "tenant", Upstream{Name: "Codex", Protocol: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/model-upstreams/" + u.ID + "/auth/"
	h.deps.HTTPClient = &http.Client{Transport: deviceRoundTripper(func(req *http.Request) (*http.Response, error) {
		return deviceResponse(403, `{"error":{"code":"unsupported_country_region_territory","message":"do-not-relay"}}`), nil
	})}
	w := serveAs(r, actor, "POST", path+"start", nil)
	if w.Code != 409 || !strings.Contains(w.Body.String(), codexServerRegionCode) || strings.Contains(w.Body.String(), "do-not-relay") {
		t.Fatal(w.Code, w.Body.String())
	}
	h.deps.HTTPClient = &http.Client{Transport: deviceRoundTripper(func(req *http.Request) (*http.Response, error) {
		return deviceResponse(200, `{"device_auth_id":"dc","user_code":"code"}`), nil
	})}
	w = serveAs(r, actor, "POST", path+"start", nil)
	var snap map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &snap) != nil {
		t.Fatal(w.Code)
	}
	body := map[string]any{"loginId": snap["loginId"]}
	if w = serveAs(r, actor, "POST", path+"cancel", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w = serveAs(r, actor, "POST", path+"poll", body); w.Code != 404 {
		t.Fatal("cancelled flow could be resumed")
	}
	h.service.gateway.providerClient = &http.Client{Transport: deviceRoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer imported" || req.URL.Host != "chatgpt.com" {
			t.Fatal("invalid import validation")
		}
		return deviceResponse(200, `{"models":[]}`), nil
	})}
	w = serveAs(r, actor, "POST", path+"submit", map[string]string{"credentialsJson": `{"tokens":{"access_token":"imported","refresh_token":"rotate"}}`})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	saved, _ := h.store.GetUpstream(ctx, "tenant", u.ID)
	if !redactUpstream(saved).Auth.LoggedIn {
		t.Fatal("failed to import")
	}
}

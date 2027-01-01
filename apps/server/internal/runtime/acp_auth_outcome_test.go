// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
)

func TestACPRPCErrorIncludesRedactedDataDetails(t *testing.T) {
	var reply struct {
		Error *acpRPCError `json:"error"`
	}
	// Real codex-acp reply for a browser OAuth method in a headless container.
	raw := `{"error":{"code":-32603,"message":"Internal error","data":{"details":"spawn xdg-open ENOENT"}}}`
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		t.Fatal(err)
	}
	if got := reply.Error.Error(); got != "ACP error -32603: spawn xdg-open ENOENT" {
		t.Fatalf("detail not surfaced: %q", got)
	}
	reply.Error.Data = json.RawMessage(`{"message":"account expired", "details":"less specific"}`)
	if got := reply.Error.Error(); got != "ACP error -32603: account expired" {
		t.Fatalf("data.message must take priority: %q", got)
	}
	device := &acpRPCError{Code: -32603, Message: `https://accounts.x.ai/oauth2/device?user_code=PRIVATE user_code="SECRET" device_code=CONFIDENTIAL Device code: TEST-CODE`}
	if got := device.Error(); strings.Contains(got, "PRIVATE") || strings.Contains(got, "SECRET") || strings.Contains(got, "CONFIDENTIAL") || strings.Contains(got, "TEST-CODE") {
		t.Fatalf("device sign-in leaked: %q", got)
	}
	leaky := &acpRPCError{Code: -32603, Message: "Internal error", Data: json.RawMessage(`{"details":"401 for Authorization: Bearer zak_acp_abcdefghijklmnop api_key=sk-live1234567890"}`)}
	if got := leaky.Error(); strings.Contains(got, "zak_acp_abcdefghijklmnop") || strings.Contains(got, "sk-live1234567890") || !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("secret leaked: %q", got)
	}
	structured := &acpRPCError{Code: -32601, Message: "Method not found", Data: json.RawMessage(`{"method":"session/set_model"}`)}
	if got := structured.Error(); got != "ACP error -32601: Method not found" {
		t.Fatalf("non-textual data should not be appended: %q", got)
	}
	long := &acpRPCError{Code: -32603, Message: "Internal error", Data: json.RawMessage(`"` + strings.Repeat("x ", 600) + `"`)}
	if got := long.Error(); len(got) > 500 {
		t.Fatalf("detail not bounded: %d", len(got))
	}
}

func TestACPAuthOutcomeDefinite(t *testing.T) {
	rejected := &acpAuthStepError{Step: "authenticate", Err: &acpRPCError{Code: -32603, Message: "Internal error"}}
	ctx := context.Background()
	rt := &acpLiveRuntime{runner: &runnerSession{done: make(chan struct{})}, done: make(chan struct{})}
	if !rt.authOutcomeDefinite(ctx, rejected) || acpAuthStep(rejected) != "authenticate" {
		t.Fatal("JSON-RPC reply must be a definite outcome")
	}
	for _, err := range []error{
		&acpAuthStepError{Step: "authenticate", Err: context.DeadlineExceeded},
		&acpAuthStepError{Step: "authenticate", Err: errors.New("ACP adapter closed")},
		context.Canceled,
	} {
		if rt.authOutcomeDefinite(ctx, err) {
			t.Fatalf("lost response treated as definite: %v", err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if rt.authOutcomeDefinite(cancelled, rejected) || !errors.Is(rt.replyError(cancelled, rejected), context.Canceled) {
		t.Fatal("cancelled RPC treated as an answer")
	}
	close(rt.runner.done)
	if rt.authOutcomeDefinite(ctx, rejected) {
		t.Fatal("disconnected runner treated as an answer")
	}
	rt.runner = nil
	close(rt.done)
	if rt.authOutcomeDefinite(ctx, rejected) || acpAuthRequired(rt.replyError(ctx, &acpRPCError{Code: -32000})) {
		t.Fatal("closed adapter treated as an answer")
	}
}

func TestACPAuthOutcomeRetryAfterReopenFailureOrConfirmedStop(t *testing.T) {
	for _, phase := range []string{"reopen", "lost-reply"} {
		t.Run(phase, func(t *testing.T) {
			fake := &fakeACPAdapter{requireAuth: true}
			fake.onRPC = func(process string, rpc map[string]any, send func(any)) bool {
				if phase == "lost-reply" && rpc["method"] == "authenticate" {
					fake.exit(process)
					return true
				}
				if rpc["method"] == "session/new" && fake.authenticated {
					// No session ID: a local protocol error after authentication.
					send(map[string]any{"jsonrpc": "2.0", "id": rpc["id"], "result": map[string]any{}})
					return true
				}
				return false
			}
			m, agent, sess := acpAuthHarness(t, fake)
			m.h.acp = m
			live, err := m.ensure(context.Background(), "tenant", agent.ID, sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := "会话没能重新打开"
			if phase == "lost-reply" {
				live.containerID = "fake-container"
				want = `"code":"auth_interrupted"`
			}
			w := httptest.NewRecorder()
			actor := httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: agent.SpaceID, APIKeyScopes: `["*"]`, Permissions: perm.All}
			m.h.acpAuthenticate(w, acpInfrastructureRequest(actor, agent.ID, sess.ID, `{"methodId":"login"}`))
			if !fake.has("authenticate") || w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), want) || strings.Contains(w.Body.String(), "outcome unknown") {
				t.Fatalf("unexpected authentication result: %d %s", w.Code, w.Body.String())
			}
			assertACPInfrastructureClaims(t, m.h, agent.SpaceID, false)
		})
	}
}

func TestACPAuthRequiredExplicitStatusOnly(t *testing.T) {
	for _, tc := range []struct {
		code int
		data string
		want bool
	}{
		{-32000, `null`, true}, {-32603, `{"http_status":401}`, true}, {-32603, `{"http_status":403}`, true},
		{-32603, `{"http_status":429}`, false}, {-32603, `{"http_status":"401"}`, false},
		{-32603, `{"message":"401 sign in"}`, false}, {-32603, `"403"`, false}, {-32603, `null`, false},
	} {
		err := &acpAuthStepError{Step: "session/new", Err: &acpRPCError{Code: tc.code, Message: "Authentication required", Data: json.RawMessage(tc.data)}}
		if got := acpAuthRequired(err); got != tc.want {
			t.Errorf("code=%d data=%s: auth required=%t", tc.code, tc.data, got)
		}
	}
}

func TestACPStderrTailBoundedAndRedacted(t *testing.T) {
	var tail acpStderrTail
	tail.append([]byte("WARNING: The requested image's platform (linux/amd64) does not match\n"))
	for i := 0; i < 2000; i++ {
		tail.append([]byte("noise line\n"))
	}
	tail.append([]byte("Error: token=ghp_abcdefghijklmnopqrstuvwx rejected\n"))
	summary := tail.summary()
	if strings.Contains(summary, "ghp_abcdefghijklmnopqrstuvwx") || !strings.Contains(summary, "rejected") || strings.Contains(summary, "platform") {
		t.Fatalf("bad summary: %q", summary)
	}
	if len(tail.buf) > acpStderrTailBytes || len(summary) > 2100 {
		t.Fatalf("tail not bounded: buf=%d summary=%d", len(tail.buf), len(summary))
	}
}

func TestACPAuthMethodTypesFromMetaAndAuthRequiredError(t *testing.T) {
	// Qwen Code marks its terminal login only in _meta.
	methods := normalizeACPAuthMethods("qwen-code", "image", []any{map[string]any{"id": "openai", "_meta": map[string]any{"type": "terminal"}}})
	if methods[0].(map[string]any)["type"] != "terminal" {
		t.Fatalf("_meta type ignored: %#v", methods)
	}
	// Kimi advertises "login" untyped in initialize but typed in session/new.
	rt := &acpLiveRuntime{state: map[string]any{"authMethods": []any{map[string]any{"id": "login", "name": "Login"}, map[string]any{"id": "agent", "type": "agent"}}}}
	rt.refineAuthMethods(&acpRPCError{Code: -32000, Message: "Authentication required", Data: json.RawMessage(`{"authMethods":[{"id":"login","type":"terminal","args":["login"]},{"id":"agent","type":"terminal"}]}`)})
	got := rt.state["authMethods"].([]any)
	if got[0].(map[string]any)["type"] != "terminal" {
		t.Fatalf("auth-required error type not applied: %#v", got)
	}
	descriptor, err := rt.terminalAuthDescriptor("login")
	if err != nil || len(descriptor.Args) != 1 || descriptor.Args[0] != "login" {
		t.Fatal("auth-required error lost terminal arguments", err)
	}
	if got[1].(map[string]any)["type"] != "agent" {
		t.Fatalf("explicit initialize type overridden: %#v", got)
	}
}

func TestACPCoreModelIDMatching(t *testing.T) {
	available := []acpOption{{ID: "custom:probe-model"}, {ID: "openrouter:anthropic/x"}}
	if got := acpMatchAvailableModelID("probe-model", available); got != "custom:probe-model" {
		t.Fatalf("hermes id not matched: %q", got)
	}
	if got := acpMatchAvailableModelID("zakura/probe-model", []acpOption{{ID: "$runtime|openai|probe-model(openai)"}}); got != "$runtime|openai|probe-model(openai)" {
		t.Fatalf("qwen id not matched: %q", got)
	}
	if got := acpCoreModelID("gpt-oss:free"); got != "gpt-oss:free" {
		t.Fatalf("unknown prefix stripped: %q", got)
	}
}

func routedSetup(id string) acpSetup {
	return acpSetup{ID: id, Enabled: true, SetupMode: "api_key", ModelProvider: "zakura", Managed: map[string]string{"zakura_api_key": "zak_acp_KEY", "zakura_base_url": "https://gw.example/v1"}}
}

func runtimeFileMap(files []acpRuntimeFile) map[string]string {
	out := map[string]string{}
	for _, file := range files {
		out[file.Path] = file.Content
	}
	return out
}

func TestACPZakuraRouteFilesPerAgent(t *testing.T) {
	home := "/workspace/.zakura/acp/x/home"
	models := []acpGatewayModel{{ID: "gw-model"}}

	files, env := acpRuntimeFiles(home, routedSetup("grok"), models, "")
	grok := runtimeFileMap(files)[home+"/.grok/config.toml"]
	if !strings.Contains(grok, `xai_api_base_url = "https://gw.example/v1"`) || !strings.Contains(grok, `models_base_url = "https://gw.example/v1"`) {
		t.Fatalf("grok endpoints missing: %q", grok)
	}
	setup := routedSetup("grok")
	if resolveACPLaunch(acpProfileForSetup(setup), setup).Env["GROK_TITLE_REFRESH"] != "0" || !strings.Contains(grok, `session_summary = "gw-model"`) || !strings.Contains(grok, `default = "gw-model"`) || !strings.Contains(grok, `preferred_method = "api_key"`) {
		t.Fatal("Grok title or credentials still use the native defaults")
	}

	files, env = acpRuntimeFiles(home, routedSetup("kimi-code"), models, "")
	kimi := runtimeFileMap(files)
	if env["KIMI_SHARE_DIR"] != home+"/.zakura/kimi" {
		t.Fatalf("kimi share dir: %#v", env)
	}
	config := kimi[home+"/.zakura/kimi/config.toml"]
	if !strings.Contains(config, `default_model = "zakura/gw-model"`) || !strings.Contains(config, `api_key = "zak_acp_KEY"`) || !strings.Contains(config, `base_url = "https://gw.example/v1"`) {
		t.Fatalf("kimi config: %q", config)
	}
	if _, ok := kimi[home+"/.zakura/kimi/credentials/kimi-code.json"]; !ok {
		t.Fatal("kimi token gate file missing")
	}

	files, env = acpRuntimeFiles(home, routedSetup("hermes"), models, "")
	hermes := runtimeFileMap(files)[home+"/config.yaml"]
	if !strings.Contains(hermes, "default: gw-model") || !strings.Contains(hermes, "api_key: zak_acp_KEY") || !strings.Contains(hermes, "provider: custom") {
		t.Fatalf("hermes config: %q", hermes)
	}

	_, env = acpRuntimeFiles(home, routedSetup("goose"), models, "zakura/gw-model")
	if env["GOOSE_MODEL"] != "gw-model" {
		t.Fatalf("goose model fallback: %#v", env)
	}
	_, env = acpRuntimeFiles(home, routedSetup("fast-agent"), models, "")
	if env["FAST_AGENT_MODEL"] != "generic.gw-model" {
		t.Fatalf("fast-agent model fallback: %#v", env)
	}
	// Qwen only reads OPENAI_API_KEY/OPENAI_BASE_URL when OPENAI_MODEL is set.
	_, env = acpRuntimeFiles(home, routedSetup("qwen-code"), models, "")
	if env["OPENAI_MODEL"] != "gw-model" || env["ZAKURA_MODEL"] != "gw-model" {
		t.Fatalf("qwen model env: %#v", env)
	}

	explicit := routedSetup("goose")
	explicit.Managed["model"] = "chosen"
	if _, env = acpRuntimeFiles(home, explicit, models, ""); env["GOOSE_MODEL"] != "" {
		t.Fatalf("explicit model must stay in launch env, not be overridden: %#v", env)
	}
}

func TestACPHermesHomeExpands(t *testing.T) {
	env := acpProfileStorageEnv("hermes", "/h")
	if env["HERMES_HOME"] != "/h" || env["HOME"] != "/h" {
		t.Fatalf("HOME_DIR placeholder not expanded: %#v", env)
	}
}

func TestACPZakuraRouteUnsupportedFailsExplicitly(t *testing.T) {
	raw := map[string]any{"agents": map[string]any{"fx": map[string]any{"enabled": true, "modelProvider": "zakura", "managed": map[string]any{"zakura_api_key": "zak_acp_KEY", "zakura_base_url": "https://gw.example/v1"}}}}
	if _, err := acpRuntimeProfile(raw, "fx"); err == nil || !strings.Contains(err.Error(), "cannot use the Zakura route") {
		t.Fatalf("fx route should fail explicitly: %v", err)
	}
}

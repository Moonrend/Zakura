// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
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
	if got := reply.Error.Error(); got != "ACP error -32603: Internal error (spawn xdg-open ENOENT)" {
		t.Fatalf("detail not surfaced: %q", got)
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
	if !acpAuthOutcomeDefinite(rejected) || acpAuthStep(rejected) != "authenticate" {
		t.Fatal("JSON-RPC reply must be a definite outcome")
	}
	for _, err := range []error{
		&acpAuthStepError{Step: "authenticate", Err: context.DeadlineExceeded},
		&acpAuthStepError{Step: "authenticate", Err: errors.New("ACP adapter closed")},
		context.Canceled,
	} {
		if acpAuthOutcomeDefinite(err) {
			t.Fatalf("lost response treated as definite: %v", err)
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

// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestACPLaunchReprojectsGrokWithoutCachedAccount(t *testing.T) {
	fixture := newACPHomeFixture()
	fs := acpHomeTestFS(fixture, "grok")
	fs.launch = true
	root := strings.TrimPrefix(fs.home, "/workspace")
	config, login := root+"/.grok/config.toml", root+"/.grok/auth.json"
	marker := "[marketplace]\ndefault_skills_installs_purged = true\n"
	fixture.put(config, marker)
	fixture.put(login, `{"token":"stale-account"}`)
	fixture.put(root+"/.grok/user.pem", "keep")
	setup := routedSetup("grok")
	project := func() {
		t.Helper()
		files, _ := acpRuntimeFiles(fs.home, setup, nil, "alias")
		if err := fs.reconcile(context.Background(), setup, files); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := acpRuntimeFiles(fs.home, setup, nil, "alias")
	if err := fs.reconcile(context.Background(), setup, files); !errors.Is(err, errACPManagedConflict) || !strings.Contains(err.Error(), ".grok/auth.json") || fixture.writes+fixture.removes != 0 {
		t.Fatal("shadowing login did not stop key launch")
	}
	b := acpHomeBinding{profile: "grok", fs: fs}
	if err := b.reserve(context.Background()); err != nil {
		t.Fatal(err)
	}
	fs = b.fs
	original := config
	config = strings.TrimPrefix(fs.home, "/workspace") + "/.grok/config.toml"
	project()
	if fixture.files[login] != `{"token":"stale-account"}` || fixture.files[original] != marker || fixture.files[root+"/.grok/user.pem"] != "keep" {
		t.Fatal("original Grok directory changed")
	}
	writes := fixture.writes
	project()
	if fixture.writes != writes+1 {
		t.Fatal("a new launch must rewrite even an unchanged managed config, without receipt churn")
	}
	fixture.files[config] += "\n" + marker
	project()
	project()
	if fixture.writes != writes+1 {
		t.Fatal("CLI marker rewritten")
	}
	setup.Managed["zakura_base_url"] = "https://new.invalid/v1/"
	files, _ = acpRuntimeFiles(fs.home, setup, nil, "alias")
	if err := fs.reconcile(context.Background(), setup, files); !errors.Is(err, errACPManagedConflict) || fixture.writes != writes+1 {
		t.Fatal("modified route must not be overwritten")
	}
	setup.ModelProvider, setup.SetupMode = "native", "oauth"
	fs = acpHomeTestFS(fixture, "grok")
	fs.launch = true
	if err := fs.reconcile(context.Background(), setup, []acpRuntimeFile{{Path: fs.home + "/.grok/config.toml", Content: "\n"}}); err != nil || fixture.files[login] != `{"token":"stale-account"}` || fixture.files[original] != marker {
		t.Fatal("native Grok login lost", err)
	}
}

func TestACPLaunchRefusesUntrustedGrokFiles(t *testing.T) {
	for _, name := range []string{".grok/auth.json", ".grok/config.toml"} {
		fixture := newACPHomeFixture()
		fs := acpHomeTestFS(fixture, "grok")
		fs.launch = true
		target := strings.TrimPrefix(fs.home, "/workspace") + "/" + name
		fixture.put(target, "user content")
		if name == ".grok/auth.json" {
			fixture.modes[target] = "Lrwxrwxrwx"
		}
		setup := routedSetup("grok")
		files, _ := acpRuntimeFiles(fs.home, setup, nil, "alias")
		if err := fs.reconcile(context.Background(), setup, files); !errors.Is(err, errACPManagedConflict) || fixture.writes+fixture.removes != 0 {
			t.Fatalf("unsafe %s modified: %v", name, err)
		}
	}
}

func TestACPLaunchShellFingerprintUsesProjectedFiles(t *testing.T) {
	fixture := newACPHomeFixture()
	fs := acpHomeTestFS(fixture, "codex")
	fs.launch, fs.shell = true, &acpShellEligibility{}
	fs.call = func(ctx context.Context, method string, params, out any) error {
		switch method {
		case "sys.info":
			return json.Unmarshal([]byte(`{"capabilities":{"privateAtomicFS":true,"filesystemNoFollowStat":true,"managedReadV1":true,"acpShellV1":true}}`), out)
		case "host.fs.managedRead":
			content, exists := fixture.files[params.(map[string]any)["path"].(string)]
			raw, _ := json.Marshal(map[string]any{"exists": exists, "mode": "-rw-------", "base64": base64.StdEncoding.EncodeToString([]byte(content))})
			return json.Unmarshal(raw, out)
		default:
			return fixture.call(ctx, method, params, out)
		}
	}
	setup := acpSetup{ID: "codex", SetupMode: "oauth", ModelProvider: "native"}
	project := func() [32]byte {
		t.Helper()
		if err := fs.reconcile(context.Background(), setup, []acpRuntimeFile{{Path: fs.home + "/.codex/config.toml", Content: "\n"}}); err != nil {
			t.Fatal(err)
		}
		if !fs.shell.enabled {
			t.Fatal("fast runner did not supply a shell identity")
		}
		return fs.shell.files
	}
	first := project()
	writes := fixture.writes
	if project() != first || fixture.writes != writes+1 {
		t.Fatal("rewriting a blank config should not invalidate the warm shell")
	}
	fixture.put(strings.TrimPrefix(fs.home, "/workspace")+"/.codex/auth.json", `{"tokens":{"access_token":"new-account"}}`)
	if project() == first {
		t.Fatal("native account change was absent from the shell fingerprint")
	}
}

// These two golden files are also checked by packages/shared/test/acp-route-files.test.ts.
func TestACPLaunchKimiRouteFiles(t *testing.T) {
	const home = "/home"
	const dir = home + "/.zakura/kimi"
	setup := routedSetup("kimi-code")
	setup.Managed["zakura_api_key"] = "gateway-key"
	setup.Managed["zakura_base_url"] = "https://gw.invalid/v1/"
	models := []acpGatewayModel{{ID: "a"}, {ID: "b", ContextLimit: 32768}}
	for _, preferred := range []string{"zakura/b", "openai-compatible/b"} {
		files, env := acpRuntimeFiles(home, setup, models, preferred)
		if len(files) != 2 || env["KIMI_SHARE_DIR"] != dir || env["ZAKURA_MODEL"] != "b" {
			t.Fatalf("unexpected Kimi route for %q", preferred)
		}
		got := runtimeFileMap(files)
		for dest, sample := range map[string]string{
			dir + "/config.toml":                "testdata/kimi-route.toml",
			dir + "/credentials/kimi-code.json": "testdata/kimi-route-marker.json",
		} {
			want, err := os.ReadFile(sample)
			if err != nil {
				t.Fatal(err)
			}
			if got[dest] != string(want) {
				t.Errorf("%s for %q differs from %s", dest, preferred, sample)
			}
		}
	}
	files, _ := acpRuntimeFiles(home, setup, []acpGatewayModel{{ID: "zakura/b"}}, "zakura/b")
	if !strings.HasPrefix(runtimeFileMap(files)[dir+"/config.toml"], `default_model = "zakura/zakura/b"`) {
		t.Fatal("an exact gateway alias must win over prefix stripping")
	}
}

func TestACPLaunchCredentialsAndConfigReset(t *testing.T) {
	setup := acpSetup{ID: "claude-code", SetupMode: "api_key", ModelProvider: "native", Env: map[string]string{
		"CLAUDE_CODE_OAUTH_TOKEN": "stale", "ANTHROPIC_AUTH_TOKEN": "stale", "OPENAI_API_KEY": "stale", "HOME": "/other", "SSL_CERT_FILE": "/ca",
	}, Managed: map[string]string{"api_key": "key", "oauth_token": "oauth"}}
	profile := acpProfileForSetup(setup)
	env := resolveACPLaunch(profile, setup).Env
	if env["ANTHROPIC_API_KEY"] != "key" || env["SSL_CERT_FILE"] != "/ca" || len(env) != 2 {
		t.Fatal("official launch inherited unrelated overrides")
	}
	setup.Managed["base_url"] = "https://other.invalid"
	env = resolveACPLaunch(profile, setup).Env
	if env["ANTHROPIC_AUTH_TOKEN"] != "key" || env["ANTHROPIC_BASE_URL"] == "" || len(env) != 3 {
		t.Fatal("custom endpoint must use Bearer only")
	}
	setup.SetupMode = "oauth"
	env = resolveACPLaunch(profile, setup).Env
	if env["CLAUDE_CODE_OAUTH_TOKEN"] != "oauth" || len(env) != 2 {
		t.Fatal("OAuth launch inherited key auth")
	}
	setup = acpSetup{ID: "codex", SetupMode: "api_key", ModelProvider: "native", Managed: map[string]string{"api_key": "key"}}
	files, _ := acpRuntimeFiles("/home", setup, nil, "")
	got := runtimeFileMap(files)
	if config, ok := got["/home/.codex/config.toml"]; !ok || strings.TrimSpace(config) != "" || !strings.Contains(got["/home/.codex/auth.json"], `"OPENAI_API_KEY": "key"`) {
		t.Fatal("Codex did not reset config and project the native key")
	}
	if strings.ContainsAny(acpTOMLString("a\"\n[unexpected]\x7f"), "\n\x7f") {
		t.Fatal("unsafe TOML alias")
	}
}

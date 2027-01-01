package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/agent/install"
	"github.com/go-chi/chi/v5"
)

func TestRunnerBinaryAuthorizationAndArtifactLayouts(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	token := "rnr_binary-fixture"
	sum := sha256.Sum256([]byte(token))
	if err := d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,token_hash,storage_root,created_at,updated_at) VALUES('node','tenant','node','node','computer','offline',?,'/tmp','before','before')`, hex.EncodeToString(sum[:])).Error; err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, store: NewStore(d)}
	dir := t.TempDir()
	t.Setenv("ZAKURA_AGENT_BINARIES_DIR", dir)
	t.Setenv("ZAKURA_AGENT_BINARY_DIR", t.TempDir())
	call := func(token, query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/runtime-nodes/agent-binaries/linux/amd64"+query, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		route := chi.NewRouteContext()
		route.URLParams.Add("os", "linux")
		route.URLParams.Add("arch", "amd64")
		r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, route))
		w := httptest.NewRecorder()
		h.runtimeAgentBinary(w, r)
		return w
	}
	if err := os.WriteFile(filepath.Join(dir, "zakura-agent_linux_amd64"), []byte("flat-artifact"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"", "?version=latest"} {
		if w := call(token, query); w.Code != 200 || w.Body.String() != "flat-artifact" {
			t.Fatalf("valid token flat: %d %s", w.Code, w.Body.String())
		}
	}
	for _, query := range []string{"?token=fixture", "?version=x&version=y", "?ticket=x&expires=1", "?version=x&token=y"} {
		if w := call(token, query); w.Code != 401 {
			t.Fatalf("accepted ambiguous download query: %s", query)
		}
	}
	if w := call("rnr_invalid", ""); w.Code != 401 {
		t.Fatalf("invalid token accepted: %d", w.Code)
	}
	legacy := t.TempDir()
	t.Setenv("ZAKURA_AGENT_BINARIES_DIR", "")
	t.Setenv("ZAKURA_AGENT_BINARY_DIR", legacy)
	if err := os.Mkdir(filepath.Join(legacy, "linux-amd64"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "linux-amd64", "zakura-agent"), []byte("legacy-artifact"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := call(token, ""); w.Code != 200 || w.Body.String() != "legacy-artifact" {
		t.Fatalf("legacy artifact: %d %s", w.Code, w.Body.String())
	}
}

func TestRunnerInstallerCommands(t *testing.T) {
	d := testDeps(t)
	d.PublicURL, d.RunnerURL = "https://control.test/", "https://runner.test:9443/"
	h := &handler{deps: d}
	node := map[string]any{"id": "node", "slug": "runner", "kind": "computer"}
	const token = "rnr_fixture"
	pkg := h.runnerInstallPackage(node, token, "https://mesh.test")
	if pkg["nodeId"] != "node" || pkg["installToken"] != token || pkg["installShUrl"] != "https://control.test/api/runtime-nodes/node/install.sh?kind=computer&tailscale=1" {
		t.Fatal("expected separate install credential and control-plane URL")
	}
	for _, field := range []string{"script", "installShUrl", "installPs1Url", "bootstrapUrl", "installCurl", "installPs1"} {
		value := pkg[field].(string)
		if strings.Contains(value, token) || strings.Contains(value, "?token=") || strings.Contains(value, "-token ") {
			t.Fatalf("%s embeds a credential", field)
		}
	}
	for field, required := range map[string][]string{
		"script":      {"ZAKURA_AGENT_SERVER='https://runner.test:9443'", "ZAKURA_AGENT_DOWNLOAD_BASE='https://control.test/api/runtime-nodes/agent-binaries'", "ZAKURA_AGENT_TOKEN_FILE", "systemctl restart", "launchctl bootstrap"},
		"installCurl": {"Authorization: Bearer %s", "--proto '=https'", "--header @-", `"$status_code" = 200`},
		"installPs1":  {`Authorization="Bearer $RunnerInstallToken"`, "-MaximumRedirection 0", "StatusCode -ne 200"},
	} {
		for _, text := range required {
			if !strings.Contains(pkg[field].(string), text) {
				t.Fatalf("%s missing %q", field, text)
			}
		}
	}
	for _, raw := range []string{"http://localhost", "https://bad@example.test", "https://example.test?token=wrong", "https://example.test#fragment"} {
		d.PublicURL = raw
		if pkg := h.runnerInstallPackage(node, token, ""); pkg["installToken"] != nil || pkg["installCurl"] != nil || pkg["installPs1"] != nil {
			t.Fatal("generated an insecure installation package")
		}
	}
	d.PublicURL = "https://control.test"
	for _, endpoint := range []string{"", "http://localhost"} {
		d.RunnerURL = endpoint
		if pkg := h.runnerInstallPackage(node, token, ""); pkg["installToken"] != nil || pkg["installCurl"] != nil || pkg["installPs1"] != nil {
			t.Fatal("generated an installation credential without a secure Runner listener")
		}
	}
}

func TestRunnerInstallerDownloads(t *testing.T) {
	d := testDeps(t)
	d.PublicURL, d.RunnerURL = "https://control.test", "https://runner.test:9443"
	seedTenant(t, d, "tenant")
	const token = "rnr_install-fixture"
	sum := sha256.Sum256([]byte(token))
	if err := d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,token_hash,storage_root,created_at,updated_at) VALUES('node','tenant','node','node','computer','offline',?,'/tmp','before','before')`, hex.EncodeToString(sum[:])).Error; err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d}
	router := chi.NewRouter()
	router.Get("/{id}/install.sh", h.runtimeInstallSh)
	router.Get("/{id}/install.ps1", h.runtimeInstallPS)
	router.Get("/{id}/bootstrap.sh", h.runtimeBootstrapSh)
	for _, script := range []string{"install.sh", "install.ps1", "bootstrap.sh"} {
		for _, tc := range []struct {
			origin, query, auth string
			status              int
		}{
			{"https://control.test/node/", "?kind=server", "Bearer " + token, 200},
			{"https://control.test/node/", "?token=" + token, "", 401},
			{"https://control.test/node/", "?kind=server&token=x", "Bearer " + token, 401},
			{"https://control.test/node/", "?ACCESS_TOKEN=x", "Bearer " + token, 401},
			{"https://control.test/node/", "", token, 401},
			{"https://control.test/other/", "", "Bearer " + token, 401},
			{"http://control.test/node/", "", "Bearer " + token, 401},
		} {
			r := httptest.NewRequest(http.MethodGet, tc.origin+script+tc.query, nil)
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Set("Authorization", tc.auth)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			body := w.Body.String()
			if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Location") != "" || strings.Contains(body, token) {
				t.Fatalf("unexpected %s response or leaked credential: status %d, expected %d", script, w.Code, tc.status)
			}
			if w.Code == 200 {
				for _, expected := range []string{"https://runner.test:9443", "https://control.test/api/runtime-nodes/agent-binaries", "ZAKURA_AGENT_TOKEN_FILE", "ZAKURA_AGENT_CA_FILE", "ZAKURA_AGENT_CERT_FILE", "ZAKURA_AGENT_KEY_FILE"} {
					if !strings.Contains(body, expected) {
						t.Fatalf("%s missing %s", script, expected)
					}
				}
				if script == "install.ps1" && (!strings.Contains(body, "AllowAutoRedirect = $false") || strings.Contains(body, "-token ") || !strings.Contains(body, "$Token | & $stage -prepare-device") || !strings.Contains(body, "Set-Acl -LiteralPath $deviceDir") || !strings.Contains(body, "ZAKURA_AGENT_DEVICE_DIR=$deviceDir")) {
					t.Fatal("Windows binary download or service command is insecure")
				}
			}
		}
	}
}

// Exercise actual installer shell logic with only local fixtures, not a TLS or service-manager test.
func TestRunnerInstallerUnix(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	d := testDeps(t)
	d.PublicURL, d.RunnerURL = "https://control.test", "https://runner.test:9443"
	h := &handler{deps: d}
	pkg := h.runnerInstallPackage(map[string]any{"id": "node"}, "rnr_fixture", "")
	bin := t.TempDir()
	// Isolate PATH so the test cannot invoke sudo, use a real downloader or start a service.
	for _, name := range []string{"bash", "sh", "env", "mkdir", "rmdir", "mktemp", "rm", "cp", "mv", "chmod", "tr", "dirname", "sed", "grep", "cat"} {
		path, err := exec.LookPath(name)
		if err != nil || os.Symlink(path, filepath.Join(bin, name)) != nil {
			t.Fatalf("cannot provide %s utility", name)
		}
	}
	for name, stub := range map[string]string{
		"id": "printf 1000", "uname": `if [ "$1" = -s ]; then printf '%s' "$SYSTEM"; else printf x86_64; fi`,
		"systemctl": "exit 0", "launchctl": `if [ "$1" = print ]; then exit 1; fi`, "docker": `exit "${DOCKER_STATUS:-0}"`, "sleep": "exit 0",
		"curl": `
case "$*" in *setup.sh*) cat "$HOME/setup"; exit 0 ;; esac
[ "$1" = -q ] || exit 10
case "$*" in *rnr_fixture*|*ins_123_*|*--insecure*|*--location*) exit 11 ;; esac
IFS= read -r header
case "$header" in 'Authorization: Bearer rnr_fixture'|'Authorization: Bearer ins_123_'*) ;; *) exit 12 ;; esac
while [ "$#" -gt 1 ]; do
  if [ "$1" = --output ]; then out=$2; fi
  shift
done
case "$1" in
  https://*.test/api/runtime-nodes/node/install.sh*) cp "$HOME/installer" "$out"; printf '%s' "$SCRIPT_STATUS" ;;
  https://*.test/api/runtime-nodes/agent-binaries/*/amd64)
    if [ -n "${AGENT_FIXTURE:-}" ]; then
      IFS= read -r target
      [ "$target" = 'X-Zakura-Node: node' ] || exit 14
      cp "$AGENT_FIXTURE" "$out"
    else printf 'fixture' > "$out"; fi
    printf '%s' "$BINARY_STATUS" ;;
  *) exit 13 ;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nset -eu\n"+stub+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ system, script, binary string }{{"Linux", "200", "200"}, {"Darwin", "200", "200"}, {"Linux", "302", "200"}, {"Linux", "200", "307"}} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "installer"), []byte(pkg["script"].(string)), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash")
		cmd.Stdin = strings.NewReader(pkg["installCurl"].(string) + "\n")
		cmd.Env = []string{"HOME=" + home, "PATH=" + bin, "TMPDIR=" + home, "SYSTEM=" + tc.system, "SCRIPT_STATUS=" + tc.script, "BINARY_STATUS=" + tc.binary, "ZAKURA_AGENT_TOKEN=rnr_fixture"}
		for _, kind := range []string{"CA", "CERT", "KEY"} {
			file := filepath.Join(home, kind+" path.pem")
			if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			cmd.Env = append(cmd.Env, "ZAKURA_AGENT_"+kind+"_FILE="+file)
		}
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), "rnr_fixture") {
			t.Fatal("installer logged a credential")
		}
		file := filepath.Join(home, ".config/zakura/zakura-agent-control.test/agent.token")
		if tc.script != "200" || tc.binary != "200" {
			if _, statErr := os.Stat(file); err == nil || !os.IsNotExist(statErr) {
				t.Fatalf("redirect accepted: %+v", tc)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s fixture: %v (%s)", tc.system, err, out)
		}
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("token file is not private")
		}
		if key, err := os.ReadFile(file); err != nil || string(key) != "rnr_fixture" {
			t.Fatal("wrong credential persisted")
		}
		service := ".config/systemd/user/zakura-agent-control.test.service"
		if tc.system == "Darwin" {
			service = "Library/LaunchAgents/dev.zakura.agent.control.test.plist"
		}
		body, err := os.ReadFile(filepath.Join(home, service))
		if err != nil || strings.Contains(string(body), "rnr_fixture") {
			t.Fatal("missing service definition or credential visible there")
		}
		for _, value := range []string{file, d.RunnerURL, "CA path.pem", "CERT path.pem", "KEY path.pem"} {
			if !strings.Contains(string(body), value) {
				t.Fatalf("service missing %s", value)
			}
		}
	}

	// No user TLS settings, CA file, key, or runtime token. Exercise the real
	// preparation binary, substituting only the network and service managers.
	agent := filepath.Join(bin, "agent-fixture")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", agent, "./cmd/zakura-agent")
	build.Dir = filepath.Join("..", "..", "..", "agent")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	grant := "ins_123_" + strings.Repeat("a", 43)
	pkg = h.runnerInstallPackage(map[string]any{"id": "node", "kind": "server"}, grant, "")
	writeSetup := func(home, control, kind string) {
		t.Helper()
		router := chi.NewRouter()
		router.Get("/api/runtime-nodes/{id}/setup.sh", h.runtimeAgentSetup)
		original := d.PublicURL
		d.PublicURL = control
		defer func() { d.PublicURL = original }()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", control+"/api/runtime-nodes/node/setup.sh?kind="+kind, nil))
		if w.Code != 200 || strings.Contains(w.Body.String(), grant) || os.WriteFile(filepath.Join(home, "setup"), w.Body.Bytes(), 0600) != nil {
			t.Fatal("invalid public setup")
		}
	}
	firstName := install.NodeInstance(d.PublicURL, "node", "server")
	for _, system := range []string{"Linux", "Darwin"} {
		home := t.TempDir()
		// Isolate launchd's pre-existing system service check as well. A real
		// installation on the developer's Mac must neither affect nor be touched by this test.
		daemon := filepath.Join(home, "system.plist")
		writeSetup(home, d.PublicURL, "server")
		script := strings.ReplaceAll(pkg["script"].(string), "/Library/LaunchDaemons/dev.zakura.agent.plist", daemon)
		if err := os.WriteFile(filepath.Join(home, "installer"), []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash")
		cmd.Stdin = strings.NewReader(pkg["installCurl"].(string) + "\n")
		cmd.Env = []string{"HOME=" + home, "PATH=" + bin, "TMPDIR=" + home, "SYSTEM=" + system, "SCRIPT_STATUS=200", "BINARY_STATUS=200", "AGENT_FIXTURE=" + agent}
		out, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(out), grant) {
			t.Fatalf("%s auto installer: %v %s", system, err, strings.ReplaceAll(string(out), grant, "[redacted]"))
		}
		dir := filepath.Join(home, ".config/zakura/zakura-agent-"+firstName+"/device")
		identity, err := os.ReadFile(filepath.Join(dir, "identity.json"))
		var got struct {
			ID, Server, Control, Grant string
			PrivateKey                 []byte
		}
		if err != nil || json.Unmarshal(identity, &got) != nil || got.ID != "node" || got.Grant != grant || len(got.PrivateKey) == 0 || got.Server != d.RunnerURL || got.Control != d.PublicURL {
			t.Fatal("missing bound private device state")
		}
		service := ".config/systemd/user/zakura-agent-" + firstName + ".service"
		if system == "Darwin" {
			service = "Library/LaunchAgents/dev.zakura.agent." + firstName + ".plist"
		}
		raw, err := os.ReadFile(filepath.Join(home, service))
		if err != nil || strings.Contains(string(raw), grant) || !strings.Contains(string(raw), dir) {
			t.Fatal("invalid automatic service definition")
		}
		// Exercise two actual one-liners in the same account. An unrelated
		// legacy installation must survive until its own replacement installs.
		oldService := filepath.Join(home, ".config/systemd/user/zakura-agent.service")
		oldBin := filepath.Join(home, ".local/bin/zakura-agent")
		definition := "ExecStart=" + oldBin + " -server https://second.test -token rnr_old -kind server\n"
		if system == "Darwin" {
			oldService = filepath.Join(home, "Library/LaunchAgents/dev.zakura.agent.plist")
			definition = "<string>" + oldBin + "</string><string>-token</string><string>rnr_old</string>"
		}
		for path, content := range map[string]string{oldService: definition, oldBin: "old"} {
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		for step, control := range []string{"control.test", "second.test", "second.test", "second.test"} {
			target := "https://" + control
			hash := sha256.Sum256([]byte("rnr_old"))
			if control == "control.test" {
				hash = sha256.Sum256([]byte("rnr_other"))
			}
			proof := install.LegacyProof("node", hex.EncodeToString(hash[:]))
			writeSetup(home, target, "server")
			script := runnerShellInstaller(target, d.RunnerURL, "node", "server", "")
			script = strings.ReplaceAll(script, "/Library/LaunchDaemons/dev.zakura.agent.plist", daemon)
			script = strings.Replace(script, "# ZAKURA_AGENT_LEGACY_PROOF", "ZAKURA_LEGACY_PROOF="+proof, 1)
			if step >= 2 {
				script = strings.Replace(script, `until "$bin" -check-device`, `until true -check-device`, 1)
			}
			if err := os.WriteFile(filepath.Join(home, "installer"), []byte(script), 0600); err != nil {
				t.Fatal(err)
			}
			shell := "bash"
			if _, err := exec.LookPath("zsh"); system == "Darwin" && err == nil {
				shell = "zsh"
			}
			run := exec.Command(shell, "-f")
			run.Env = cmd.Env
			run.Stdin = strings.NewReader(install.ShellCommand(target+"/api/runtime-nodes/node/install.sh?kind=server", grant) + "\n")
			if out, err := run.CombinedOutput(); (err != nil) != (step == 1) || strings.Contains(string(out), grant) {
				t.Fatalf("%s %s: %v %s", system, control, err, strings.ReplaceAll(string(out), grant, "[redacted]"))
			}
			for _, path := range []string{oldService, oldBin} {
				if _, err := os.Stat(path); os.IsNotExist(err) != (step >= 2) {
					t.Fatal("incorrect migration", path)
				}
			}
		}
		if first, err := os.ReadFile(filepath.Join(dir, "identity.json")); err != nil || string(first) != string(identity) {
			t.Fatal("other server identity was changed")
		}
		for _, host := range []string{"control.test", "second.test"} {
			name := install.NodeInstance("https://"+host, "node", "server")
			unit, err := os.ReadFile(filepath.Join(home, strings.Replace(service, firstName, name, 1)))
			if err != nil || !strings.Contains(string(unit), "zakura-agent-"+name) || !strings.Contains(string(unit), "ZAKURA_AGENT_INSTANCE") || !strings.Contains(string(unit), d.RunnerURL) {
				t.Fatal("missing scoped service", host)
			}
			if system == "Darwin" && (!strings.Contains(string(unit), "<key>ZAKURA_AGENT_MENU</key><string>0</string>") || strings.Contains(string(unit), "Zakura Runner.app")) {
				t.Fatal("server must stay headless")
			}
			_, err = os.Stat(filepath.Join(home, ".config/zakura/zakura-agent-"+name, "legacy-data"))
			if (err == nil) != (host == "second.test") {
				t.Fatal("lost legacy workspace association")
			}
		}
		// Direct installs share the account with both servers. Use the actual
		// binary for planning and preparation. Stub only the successful Hub check.
		installDirect := func(control string, confirm bool) error {
			t.Helper()
			writeSetup(home, control, "computer")
			script := strings.ReplaceAll(runnerShellInstaller(control, d.RunnerURL, "node", "computer", ""), "/Library/LaunchDaemons/dev.zakura.agent.plist", daemon)
			if confirm {
				script = strings.Replace(script, `until "$bin" -check-device`, `until true -check-device`, 1)
			}
			if err := os.WriteFile(filepath.Join(home, "installer"), []byte(script), 0600); err != nil {
				t.Fatal(err)
			}
			run := exec.Command("bash")
			run.Env = append(cmd.Env, "DOCKER_STATUS=1")
			run.Stdin = strings.NewReader(install.ShellCommand(control+"/api/runtime-nodes/node/install.sh?kind=computer", grant) + "\n")
			out, err := run.CombinedOutput()
			if strings.Contains(string(out), grant) {
				t.Fatal("leaked grant")
			}
			if system == "Darwin" && confirm {
				instance := install.NodeInstance(control, "node", "computer")
				contents := filepath.Join(home, "Applications/Zakura/zakura-agent-"+instance, "Zakura Runner.app/Contents")
				device := filepath.Join(home, ".config/zakura/zakura-agent-"+instance, "device")
				_, prefsErr := os.Stat(filepath.Join(device, "preferences.json"))
				_, setupErr := os.Stat(filepath.Join(device, "show-setup"))
				if (os.IsNotExist(prefsErr) && setupErr != nil) || (prefsErr == nil && !os.IsNotExist(setupErr)) {
					t.Fatal("unexpected setup prompt on install or upgrade", prefsErr, setupErr)
				}
				for path, marker := range map[string]string{
					filepath.Join(contents, "Info.plist"):                                 "<key>LSUIElement</key><true/>",
					filepath.Join(contents, "Resources/Runner.icns"):                      "icns",
					filepath.Join(home, strings.Replace(service, firstName, instance, 1)): filepath.Join(contents, "MacOS/Zakura Runner"),
				} {
					data, e := os.ReadFile(path)
					if e != nil || !strings.Contains(string(data), marker) || strings.Contains(string(data), grant) {
						t.Fatalf("invalid Mac setup %s: %v", path, e)
					}
					if strings.HasSuffix(path, instance+".plist") && (!strings.Contains(string(data), "<key>SuccessfulExit</key><false/>") || !strings.Contains(string(data), "<key>ZAKURA_AGENT_MENU</key><string>1</string>")) {
						t.Fatal("menu must not restart on Quit")
					}
				}
			}
			if err != nil {
				t.Log(string(out))
			}
			return err
		}
		old := install.NodeInstance(d.PublicURL, "node", "computer")
		oldUnit := filepath.Join(home, strings.Replace(service, firstName, old, 1))
		if err := installDirect(d.PublicURL, false); err != nil {
			t.Fatal(err)
		}
		if system == "Darwin" {
			device := filepath.Join(home, ".config/zakura/zakura-agent-"+old, "device")
			if err := os.Remove(filepath.Join(device, "show-setup")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(device, "preferences.json"), []byte(`{"desktop":true}`), 0600); err != nil {
				t.Fatal(err)
			}
			// A pre-menu LaunchAgent for the same identity used a bare executable.
			cli := filepath.Join(home, ".local/bin/zakura-agent-"+old)
			app := filepath.Join(home, "Applications/Zakura/zakura-agent-"+old, "Zakura Runner.app")
			unit, err := os.ReadFile(oldUnit)
			if err != nil {
				t.Fatal(err)
			}
			legacy := strings.Replace(string(unit), filepath.Join(app, "Contents/MacOS/Zakura Runner"), cli, 1)
			if err = os.WriteFile(oldUnit, []byte(legacy), 0600); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(cli, []byte("old"), 0700); err != nil {
				t.Fatal(err)
			}
			if err = installDirect(d.PublicURL, true); err != nil {
				t.Fatal(err)
			}
			if _, err = os.Stat(cli); !os.IsNotExist(err) {
				t.Fatal("old executable remains", err)
			}
			if _, err = os.Stat(app + ".bak"); err != nil {
				t.Fatal("missing previous bundle", err)
			}
		}
		if err := installDirect("https://second.test", false); err == nil {
			t.Fatal("unconfirmed replacement succeeded")
		}
		if _, err := os.Stat(oldUnit); err != nil {
			t.Fatal("previous service lost on failure", err)
		}
		if err := installDirect("https://second.test", true); err != nil {
			t.Fatal(err)
		}
		for _, removed := range []string{oldUnit, filepath.Join(home, ".local/bin/zakura-agent-"+old), filepath.Join(home, "Applications/Zakura/zakura-agent-"+old, "Zakura Runner.app"), filepath.Join(home, "Applications/Zakura/zakura-agent-"+old, "Zakura Runner.app.bak"), filepath.Join(home, ".config/zakura/zakura-agent-"+old, "device/identity.json")} {
			if _, err := os.Stat(removed); !os.IsNotExist(err) {
				t.Fatal("previous service still present", removed)
			}
		}
		if first, err := os.ReadFile(filepath.Join(dir, "identity.json")); err != nil || string(first) != string(identity) {
			t.Fatal("direct install changed server identity")
		}
	}
}

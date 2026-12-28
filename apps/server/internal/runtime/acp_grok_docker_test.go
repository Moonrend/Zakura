// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Opt in on Docker Desktop with a local registry image and host.docker.internal
// access to loopback. No pull, user HOME, account login or real API key. This
// exercises the image entrypoint, not a replacement CLI command. In 1.0.24 the
// otherwise invisible title call used grok-4.6 even when the prompt did not.
func TestACPGrokRouteDocker(t *testing.T) {
	if os.Getenv("ZAKURA_ACP_TEST_GROK_DOCKER") != "1" {
		t.Skip("set ZAKURA_ACP_TEST_GROK_DOCKER=1 to probe the local Grok image")
	}
	const key, model = "zak_acp_DOCKER_TEST", "probe-model"
	const prompt = "Reply with the word hello."
	type hit struct {
		path, model, purpose string
		keyOK                bool
	}
	var mu sync.Mutex
	var hits []hit
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"object":"list","data":[{"id":%q,"object":"model","owned_by":"zakura"}]}`, model)
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if r.Method != http.MethodPost || err != nil || json.Unmarshal(raw, &body) != nil {
			http.NotFound(w, r)
			return
		}
		// The title request may also quote the prompt. Identify its instruction
		// first, and retain only request metadata, never the body or headers.
		purpose := "other"
		switch {
		case strings.Contains(string(raw), "generating the session title"):
			purpose = "title"
		case strings.Contains(string(raw), prompt):
			purpose = "prompt"
		}
		mu.Lock()
		hits = append(hits, hit{r.URL.Path, body.Model, purpose, r.Header.Get("Authorization") == "Bearer "+key})
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		switch r.URL.Path {
		case "/v1/chat/completions":
			fmt.Fprintf(w, "data: "+`{"id":"chat1","object":"chat.completion.chunk","created":1,"model":%q,"choices":[{"index":0,"delta":{"role":"assistant","content":"hello"},"finish_reason":null}]}`+"\n\n", model)
			fmt.Fprintf(w, "data: "+`{"id":"chat1","object":"chat.completion.chunk","created":1,"model":%q,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n", model)
		case "/v1/responses":
			fmt.Fprint(w, `event: response.output_text.delta
data: {"type":"response.output_text.delta","item_id":"msg1","output_index":0,"content_index":0,"delta":"Test session"}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp1","object":"response","status":"completed","model":"probe-model","output":[{"type":"message","id":"msg1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Test session","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2,"input_tokens_details":{"cached_tokens":0},"output_tokens_details":{"reasoning_tokens":0}}}}

`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer gw.Close()

	setup := routedSetup("grok")
	setup.Managed["zakura_api_key"] = key
	setup.Managed["zakura_base_url"] = strings.Replace(gw.URL, "127.0.0.1", "host.docker.internal", 1) + "/v1"
	b := acpHomeBinding{profile: "grok", fs: acpManagedFS{call: newACPHomeFixture().call}}
	if err := b.reserve(context.Background()); err != nil {
		t.Fatal(err)
	}
	home := b.fs.home
	env := resolveACPLaunch(acpProfileForSetup(setup), setup).Env
	files, fileEnv := acpRuntimeFiles(home, setup, []acpGatewayModel{{ID: model}}, "")
	for k, v := range fileEnv {
		env[k] = v
	}
	for k, v := range acpProfileStorageEnv(setup.ID, home) {
		env[k] = v
	}
	workspace := t.TempDir()
	native := filepath.Join(workspace, ".zakura/acp/grok/home/.grok")
	if err := os.MkdirAll(native, 0700); err != nil {
		t.Fatal(err)
	}
	login := filepath.Join(native, "auth.json")
	if err := os.WriteFile(login, []byte("fixture-only"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(workspace, strings.TrimPrefix(home, "/workspace/"))
	for _, f := range files {
		rel, ok := strings.CutPrefix(f.Path, home+"/")
		if !ok || !filepath.IsLocal(rel) {
			t.Fatal("unexpected runtime file destination")
		}
		dest := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(f.Content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Reconcile the image's real first-run edits against the signed projection.
	t.Cleanup(func() {
		if data, err := os.ReadFile(login); err != nil || string(data) != "fixture-only" {
			t.Error("native login changed")
		}
		fixture := newACPHomeFixture()
		fs := acpHomeTestFS(fixture, "grok")
		fs.launch, fs.home = true, home
		if err := fs.reconcile(context.Background(), setup, files); err != nil {
			t.Fatal(err)
		}
		config, err := os.ReadFile(filepath.Join(dir, ".grok/config.toml"))
		if err != nil {
			t.Fatal("missing Grok config")
		}
		name := strings.TrimPrefix(home, "/workspace") + "/.grok/config.toml"
		fixture.put(name, string(config))
		fs.requireReceipt, fs.preflight = true, true
		if err := fs.reconcile(context.Background(), setup, nil); err != nil {
			t.Error("publication after real CLI edit failed", err)
		}
		fs.preflight = false
		if err := fs.reconcile(context.Background(), setup, files); err != nil || fixture.files[name] != string(config) {
			t.Error("same route retry after real CLI edit failed", err)
		}
	})
	cid := filepath.Join(t.TempDir(), "container-id") // not mounted into the adapter
	args := []string{"run", "--pull=never", "--rm", "-i", "--cidfile", cid, "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "-v", workspace + ":/workspace", "-w", "/tmp"}
	for k, v := range env {
		args = append(args, "-e", k+"="+v)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", append(args, acpAdapterImage("grok", ""))...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = in.Close()
		if raw, err := os.ReadFile(cid); err == nil {
			cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			if output, err := exec.CommandContext(cleanup, "docker", "rm", "-f", strings.TrimSpace(string(raw))).CombinedOutput(); err != nil && !strings.Contains(string(output), "No such container") {
				t.Errorf("probe container cleanup unconfirmed: %v", err)
			}
		}
		cancel()
		_ = cmd.Wait()
	}()
	reader := bufio.NewScanner(out)
	reader.Buffer(nil, 4<<20)
	encoder := json.NewEncoder(in)
	call := func(method string, params any) map[string]any {
		t.Helper()
		if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": method, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		for reader.Scan() {
			var message struct {
				ID     any            `json:"id"`
				Method string         `json:"method"`
				Result map[string]any `json:"result"`
				Error  *acpRPCError   `json:"error"`
			}
			if json.Unmarshal(reader.Bytes(), &message) != nil || message.ID == nil {
				continue
			}
			if message.Method != "" {
				t.Fatalf("unexpected client callback during routing probe: %s", message.Method)
			}
			if message.ID != method || message.Error != nil {
				t.Fatalf("unexpected %s reply: %v", method, message.Error)
			}
			return message.Result
		}
		t.Fatalf("no %s reply from local image: read=%v context=%v", method, reader.Err(), ctx.Err())
		return nil
	}
	call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}, "clientInfo": map[string]string{"name": "zakura", "version": "test"}})
	if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized", "params": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	session := call("session/new", map[string]any{"cwd": "/tmp", "mcpServers": []any{}})
	// Inspect requests after the adapter has stopped and gw.Close has waited
	// for in-flight handlers, even if the CLI rejects a mock stream.
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		primary, title := false, false
		for _, request := range hits {
			t.Logf("%s POST %s model=%s keyMatched=%t", request.purpose, request.path, request.model, request.keyOK)
			if !request.keyOK || request.model != model {
				t.Error("request escaped the selected gateway model or credential")
			}
			title = title || request.purpose == "title"
			primary = primary || (request.purpose == "prompt" && request.path == "/v1/chat/completions")
		}
		if !title {
			t.Log("no separate title request identified at the mock gateway")
		}
		if !primary {
			t.Error("no Grok prompt reached the mock chat endpoint")
		}
	})
	call("session/prompt", map[string]any{"sessionId": session["sessionId"], "prompt": []any{map[string]string{"type": "text", "text": prompt}}})
}

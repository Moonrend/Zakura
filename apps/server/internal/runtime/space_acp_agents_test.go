// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

type acpAgentsHarness struct {
	h       *handler
	space   Space
	agent   Agent
	session Session
	user    context.Context
}

func newACPAgentsHarness(t *testing.T) acpAgentsHarness {
	t.Helper()
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := &handler{deps: d, store: NewStore(d)}
	h.service = NewService(h.store)
	h.acp = &acpRuntimeManager{h: h, runtimes: map[string]*acpLiveRuntime{}}
	ctx := context.Background()
	space, err := h.store.CreateSpace(ctx, "tenant", Space{Name: "ACP"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := h.store.CreateAgent(ctx, "tenant", Agent{Name: "Builder", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	user := acpMCPUser(t, h)
	user.Role = "member"
	user = httpx.WithLoadedPermissions(ctx, h.deps, user)
	sess, err := h.store.CreateSession(ctx, "tenant", user.UserID, agent.ID, Session{Kind: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	return acpAgentsHarness{h: h, space: space, agent: agent, session: sess, user: httpx.WithPrincipal(ctx, user)}
}

func (x acpAgentsHarness) run(t *testing.T, ctx context.Context, args map[string]any) (map[string]any, error) {
	t.Helper()
	raw, _ := json.Marshal(args)
	out, err := x.h.runACPAgentsTool(ctx, "tenant", x.agent.ID, x.session.ID, raw)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatal(err)
	}
	return result, nil
}

func (x acpAgentsHarness) stored(t *testing.T) (acpConfig, map[string]acpAgentMeta) {
	t.Helper()
	_, cfg, err := x.h.acpSpace(context.Background(), "tenant", "", x.space.ID)
	if err != nil {
		t.Fatal(err)
	}
	return parseACPConfig(acpMap(cfg)), readACPAgentMeta(cfg)
}

func (x acpAgentsHarness) seed(t *testing.T, setups ...acpSetup) {
	t.Helper()
	if _, err := x.h.mutateSpaceACP(context.Background(), "tenant", x.space.ID, nil, func(previous map[string]any) (map[string]any, error) {
		parsed := parseACPConfig(previous)
		for _, setup := range setups {
			parsed.Agents[setup.ID] = setup
		}
		return acpConfigJSON(parsed, previous), nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (x acpAgentsHarness) audits(t *testing.T, action string) []string {
	t.Helper()
	var details []string
	x.h.deps.Gorm.Table("security_audit_logs").Where("tenant_id='tenant' AND action=? AND actor_type='agent' AND actor_id=?", action, x.agent.ID).Pluck("detail_json", &details)
	return details
}

func TestACPAgentsToolCreateListUpdateDelete(t *testing.T) {
	x := newACPAgentsHarness(t)
	created, err := x.run(t, x.user, map[string]any{"action": "create", "name": "My Agent", "description": "Reviews code", "command": "my-agent", "args": []string{"--acp"}, "env": map[string]any{"MODE": "fast"}})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := created["id"].(string)
	if id != "my-agent" || created["runsIn"] != "container" || created["kind"] != "custom" {
		t.Fatalf("created %#v", created)
	}
	cfg, meta := x.stored(t)
	setup := cfg.Agents[id]
	if !setup.Enabled || setup.Command != "my-agent" || setup.Env["MODE"] != "fast" || setup.SetupMode != "self" {
		t.Fatalf("stored %#v", setup)
	}
	by := meta[id].CreatedBy
	if by == nil || by.Kind != "agent" || by.AgentID != x.agent.ID || by.SessionID != x.session.ID || by.UserID != "acp-user" || by.At == "" {
		t.Fatalf("createdBy %#v", by)
	}
	if again, err := x.run(t, x.user, map[string]any{"action": "create", "name": "My Agent", "command": "my-agent"}); err != nil || again["id"] != "my-agent-2" {
		t.Fatalf("second create %#v %v", again, err)
	}

	listed, err := x.run(t, x.user, map[string]any{"action": "list"})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(listed)
	if !strings.Contains(string(encoded), `"envNames":["MODE"]`) || strings.Contains(string(encoded), "fast") || !strings.Contains(string(encoded), `"createdBy"`) {
		t.Fatalf("list %s", encoded)
	}

	updated, err := x.run(t, x.user, map[string]any{"action": "update", "id": id, "enabled": false, "args": []string{"--acp", "--quiet"}})
	if err != nil || updated["enabled"] != false {
		t.Fatalf("update %#v %v", updated, err)
	}
	if _, err := x.run(t, x.user, map[string]any{"action": "delete", "id": id}); err != nil {
		t.Fatal(err)
	}
	cfg, meta = x.stored(t)
	if _, ok := cfg.Agents[id]; ok {
		t.Fatal("delete kept the profile")
	}
	if _, ok := meta[id]; ok {
		t.Fatal("delete kept the meta")
	}
	for _, action := range []string{"acp_agent.create", "acp_agent.update", "acp_agent.delete"} {
		if len(x.audits(t, action)) == 0 {
			t.Fatalf("no audit for %s", action)
		}
	}
	update := x.audits(t, "acp_agent.update")[0]
	if !strings.Contains(update, `"before"`) || !strings.Contains(update, `"--quiet"`) || !strings.Contains(update, `"userId":"acp-user"`) {
		t.Fatalf("update audit %s", update)
	}
}

func TestACPAgentsToolRefusesSecrets(t *testing.T) {
	x := newACPAgentsHarness(t)
	for _, args := range []map[string]any{
		{"action": "create", "command": "a", "env": map[string]any{"OPENAI_API_KEY": "x"}},
		{"action": "create", "command": "a", "env": map[string]any{"SERVICE_TOKEN": "x"}},
		{"action": "create", "command": "a", "env": map[string]any{"DB_PASSWORD": "x"}},
		{"action": "create", "command": "a", "env": map[string]any{"CLIENT_SECRET": "x"}},
		{"action": "create", "command": "a", "env": map[string]any{"MODE": "sk-proj-abcdefghijklmnop"}},
		{"action": "create", "command": "a", "env": map[string]any{"MODE": "ghp_0123456789abcdefABCDEF0123456789"}},
		{"action": "create", "command": "a", "args": []string{"--api-key", "abc"}},
		{"action": "create", "command": "a", "args": []string{"--token=abc"}},
	} {
		if _, err := x.run(t, x.user, args); toolCode(err) != codeACPAgentSecretRefused {
			t.Fatalf("%#v accepted: %v", args, err)
		}
	}
	if _, err := x.run(t, x.user, map[string]any{"action": "create", "command": "a", "env": map[string]any{"PROJECT_ID": "6f9619ff-8b86-d011-b42d-00c04fc964ff", "LOG_LEVEL": "debug"}, "args": []string{"--model", "gpt-5"}}); err != nil {
		t.Fatalf("plain values refused: %v", err)
	}
	cfg, _ := x.stored(t)
	if len(cfg.Agents) != 1 {
		t.Fatalf("refused calls stored profiles: %d", len(cfg.Agents))
	}
}

func TestACPAgentsToolPeopleConfigsAndCatalog(t *testing.T) {
	x := newACPAgentsHarness(t)
	x.seed(t,
		acpSetup{ID: "human-cli", Enabled: true, SetupMode: "self", DisplayName: "Human", Command: "human-cli", Env: map[string]string{"MODE": "a", "SERVICE_TOKEN": "supersecret-value"}, Managed: map[string]string{"api_key": "sk-live-1234567890"}, ModelProvider: "native"},
		acpSetup{ID: "codex", Enabled: true, SetupMode: "oauth", Managed: map[string]string{}, ModelProvider: "native"},
	)
	if _, err := x.run(t, x.user, map[string]any{"action": "update", "id": "human-cli", "name": "Human 2", "env": map[string]any{"MODE": "b"}}); err != nil {
		t.Fatalf("person's custom config not editable: %v", err)
	}
	cfg, meta := x.stored(t)
	human := cfg.Agents["human-cli"]
	if human.DisplayName != "Human 2" || human.Env["MODE"] != "b" || human.Env["SERVICE_TOKEN"] != "supersecret-value" || human.Managed["api_key"] != "sk-live-1234567890" {
		t.Fatalf("person's credentials changed: %#v", human)
	}
	if meta["human-cli"].CreatedBy != nil || meta["human-cli"].UpdatedBy == nil {
		t.Fatalf("meta %#v", meta["human-cli"])
	}
	audit := x.audits(t, "acp_agent.update")
	if len(audit) != 1 || strings.Contains(audit[0], "supersecret") || strings.Contains(audit[0], "sk-live") || !strings.Contains(audit[0], "SERVICE_TOKEN") {
		t.Fatalf("audit %v", audit)
	}
	for _, action := range []string{"update", "delete", "test"} {
		_, err := x.run(t, x.user, map[string]any{"action": action, "id": "codex", "name": "Mine"})
		want := codeACPAgentCatalogReadonly
		if action == "test" {
			want = codeACPAgentTestCustomOnly
		}
		if toolCode(err) != want {
			t.Fatalf("catalog %s: %v", action, err)
		}
	}
	if _, err := x.run(t, x.user, map[string]any{"action": "delete", "id": "human-cli"}); err != nil {
		t.Fatalf("person's custom config not deletable: %v", err)
	}
}

func TestACPAgentsToolHostModeAndAuthorization(t *testing.T) {
	x := newACPAgentsHarness(t)
	create := map[string]any{"action": "create", "command": "a"}
	apiKey := httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", APIKey: true, APIKeyID: "k", SpaceID: x.space.ID})
	if _, err := x.run(t, apiKey, create); toolCode(err) != codeACPAgentForbidden {
		t.Fatalf("API key created: %v", err)
	}
	if _, err := x.run(t, context.Background(), create); toolCode(err) != codeACPAgentForbidden {
		t.Fatalf("actorless run created: %v", err)
	}
	now := runtimeTimeString(x.h.store.now())
	if _, err := x.h.deps.DB.Exec(`INSERT INTO users(id,email,password_hash,status,created_at,updated_at) VALUES('outsider','outsider@example.test','unused','active',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	outsider := httpx.WithPrincipal(context.Background(), httpx.Principal{TenantID: "tenant", UserID: "outsider"})
	if _, err := x.run(t, outsider, create); toolCode(err) != codeACPAgentForbidden {
		t.Fatalf("user without membership created: %v", err)
	}
	if _, err := x.h.deps.DB.Exec(`UPDATE tenant_memberships SET status='suspended' WHERE user_id='acp-user'`); err != nil {
		t.Fatal(err)
	}
	if _, err := x.run(t, x.user, create); toolCode(err) != codeACPAgentForbidden {
		t.Fatalf("suspended member created: %v", err)
	}
	if _, err := x.h.deps.DB.Exec(`UPDATE tenant_memberships SET status='active' WHERE user_id='acp-user'`); err != nil {
		t.Fatal(err)
	}
	origin, _ := json.Marshal(botOrigin{Platform: "zakurabot", BotMode: true, UserID: "acp-user"})
	if _, err := x.h.deps.DB.Exec(`UPDATE cloud_agent_sessions SET origin_json=? WHERE id=?`, string(origin), x.session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := x.run(t, x.user, create); err == nil {
		t.Fatal("bot-mode session created an ACP agent")
	}
	if _, err := x.h.deps.DB.Exec(`UPDATE cloud_agent_sessions SET origin_json='{}' WHERE id=?`, x.session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := x.run(t, apiKey, map[string]any{"action": "list"}); err != nil {
		t.Fatalf("list needs no change rights: %v", err)
	}
	if _, err := x.h.deps.DB.Exec(`UPDATE spaces SET workspace_kind='host' WHERE id=?`, x.space.ID); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{create, {"action": "test", "id": "a"}} {
		if _, err := x.run(t, x.user, args); toolCode(err) != codeACPAgentContainerRequired {
			t.Fatalf("host-mode %v: %v", args["action"], err)
		}
	}
	if len(x.audits(t, "acp_agent.create")) != 0 {
		t.Fatal("refused calls were audited as changes")
	}
}

func TestACPAgentsViaACPCaller(t *testing.T) {
	x := newACPCallerHarness(t)
	raw, err := x.call(t, "acp_agents", map[string]any{"action": "create", "command": "helper-agent", "name": "Helper"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"kind":"agent"`) {
		t.Fatalf("created %s", raw)
	}
	var detail string
	if err := x.h.deps.DB.QueryRow(`SELECT detail_json FROM security_audit_logs WHERE action='acp_agent.create'`).Scan(&detail); err != nil || !strings.Contains(detail, `"via":"acp"`) || !strings.Contains(detail, x.rt.sid) {
		t.Fatalf("audit %q %v", detail, err)
	}
}

func TestACPAgentTestOutputParsing(t *testing.T) {
	missing := acpAgentTestFromOutput("x", "__ZAKURA_ACP_MISSING__\n", errors.New("exit 127"), false)
	if missing.OK || missing.Code != codeACPAgentCommandMissing || !strings.Contains(missing.Message, "shell_exec") {
		t.Fatalf("missing %#v", missing)
	}
	if got := acpAgentTestFromOutput("x", "__ZAKURA_ACP_NO_REPLY__\n", nil, false); got.Code != codeACPAgentNotACP {
		t.Fatalf("no reply %#v", got)
	}
	if got := acpAgentTestFromOutput("x", `{"jsonrpc":"2.0","id":1,"error":{"message":"bad"}}`, nil, false); got.Code != codeACPAgentNotACP {
		t.Fatalf("error reply %#v", got)
	}
	ok := acpAgentTestFromOutput("x", "noise\n"+`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true},"authMethods":[{"id":"a"}],"agentInfo":{"name":"fake","version":"0.1"}}}`, nil, false)
	if !ok.OK || ok.AgentName != "fake" || ok.AgentVersion != "0.1" || ok.Capabilities["loadSession"] != true || len(ok.AuthMethods) != 1 {
		t.Fatalf("ok %#v", ok)
	}
	if got := acpAgentTestFromOutput("x", "", errors.New("runner offline"), false); got.Code != codeACPAgentTestFailed {
		t.Fatalf("runner failure %#v", got)
	}
}

// TestACPAgentTestScript runs the probe script with the local sh against a
// fake agent, a missing command and a command that is not ACP.
func TestACPAgentTestScript(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "fake-agent")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nread line\nprintf '%s\\n' \"$MODE\" >&2\necho 'log line'\necho '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":1,\"agentCapabilities\":{},\"authMethods\":[],\"agentInfo\":{\"name\":\"fake\",\"version\":\"'\"$MODE\"'\"}}}'\nsleep 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(setup acpSetup) acpAgentTestRecord {
		argv := acpAgentTestArgv(setup)
		out, err := exec.Command(argv[0], argv[1:]...).Output()
		return acpAgentTestFromOutput(setup.Command, string(out), err, false)
	}
	got := run(acpSetup{Command: fake, Env: map[string]string{"MODE": "2.5", "API_TOKEN": "hidden"}})
	if !got.OK || got.AgentName != "fake" || got.AgentVersion != "2.5" {
		t.Fatalf("fake agent %#v", got)
	}
	for _, arg := range acpAgentTestArgv(acpSetup{Command: "x", Env: map[string]string{"API_TOKEN": "hidden"}}) {
		if strings.Contains(arg, "hidden") {
			t.Fatal("secret env reached the command line")
		}
	}
	if got := run(acpSetup{Command: "zakura-no-such-command"}); got.Code != codeACPAgentCommandMissing {
		t.Fatalf("missing %#v", got)
	}
	if got := run(acpSetup{Command: "true"}); got.Code != codeACPAgentNotACP {
		t.Fatalf("not ACP %#v", got)
	}
}

func TestACPAgentMetaEndpoint(t *testing.T) {
	x := newACPAgentsHarness(t)
	if _, err := x.run(t, x.user, map[string]any{"action": "create", "command": "meta-agent"}); err != nil {
		t.Fatal(err)
	}
	if err := x.h.updateACPAgentMeta(context.Background(), "tenant", x.space.ID, func(meta map[string]acpAgentMeta) {
		meta["gone"] = acpAgentMeta{CreatedBy: &acpAgentActorRecord{Kind: "agent"}}
	}); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	x.h.registerSpaceACPAgentMeta(router)
	r := httptest.NewRequest(http.MethodGet, "/spaces/"+x.space.ID+"/acp/agent-meta", nil).WithContext(x.user)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `"meta-agent"`) || strings.Contains(body, `"gone"`) || !strings.Contains(body, `"createdBy"`) {
		t.Fatalf("%d %s", w.Code, body)
	}
}

func TestACPAgentMarkClearedWhenPersonDeletes(t *testing.T) {
	x := newACPAgentsHarness(t)
	if _, err := x.run(t, x.user, map[string]any{"action": "create", "id": "reused", "command": "reused-agent"}); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	x.h.registerSpaceACP(router)
	x.h.registerSpaceACPAgentMeta(router)
	do := func(method, path string, body any) string {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(raw))).WithContext(x.user)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	base := "/spaces/" + x.space.ID + "/acp"
	do(http.MethodDelete, base+"/agents/reused", nil)
	do(http.MethodPut, base+"/agents/reused", map[string]any{"enabled": true, "setupMode": "self", "command": "person-agent"})
	if body := do(http.MethodGet, base+"/agent-meta", nil); strings.Contains(body, "reused") {
		t.Fatalf("recreated config inherited the agent mark: %s", body)
	}
	if _, meta := x.stored(t); meta["reused"].CreatedBy != nil {
		t.Fatal("meta kept after a person deleted the config")
	}
}

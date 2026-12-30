// SPDX-License-Identifier: AGPL-3.0-or-later
package integrations

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func TestChannelBotIdentityIsKeyedFingerprint(t *testing.T) {
	secret := bytes.Repeat([]byte("k"), 32)
	token := "123456789:AAH-secret-part"
	id := channelBotIdentity(secret, "ta", "telegram", map[string]any{"botToken": token})
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		t.Fatalf("identity should be a hex HMAC, got %q", id)
	}
	for _, plain := range []string{token, "123456789", "AAH-secret-part"} {
		if strings.Contains(id, plain) {
			t.Fatalf("identity leaks %q", plain)
		}
	}
	// A rotated token for the same bot (same bot id) is the same bot.
	if rotated := channelBotIdentity(secret, "ta", "telegram", map[string]any{"botToken": "123456789:BBB-rotated"}); rotated != id {
		t.Fatal("same Telegram bot id should give the same identity")
	}
	if other := channelBotIdentity(secret, "ta", "telegram", map[string]any{"botToken": "987654321:AAH-secret-part"}); other == id {
		t.Fatal("different bots must not collide")
	}
	if other := channelBotIdentity(secret, "tb", "telegram", map[string]any{"botToken": token}); other == id {
		t.Fatal("identities must be tenant-scoped")
	}
	if other := channelBotIdentity(bytes.Repeat([]byte("x"), 32), "ta", "telegram", map[string]any{"botToken": token}); other == id {
		t.Fatal("identities must depend on the server secret")
	}
	if got := channelBotIdentity(secret, "ta", "twilio", map[string]any{"accountSid": "AC1"}); got != "" {
		t.Fatal("incomplete identifying fields should not produce an identity")
	}
	if got := channelBotIdentity(secret, "ta", "zakurabot", map[string]any{"clientId": "x"}); got != "" {
		t.Fatal("zakurabot is not compared")
	}
}

func TestRemoteChannelsAllowSeveralBindingsPerPlatform(t *testing.T) {
	d, token, _ := setup(t)
	now := d.Clock().Format("2006-01-02T15:04:05Z07:00")
	if _, e := d.DB.Exec(`INSERT INTO agents(id,tenant_id,space_id,name,slug,description,enable_memory,config_json,created_at,updated_at) VALUES('agent-ta2','ta','space-ta','agent 2','agent-ta2','',true,'{}',?,?)`, now, now); e != nil {
		t.Fatal(e)
	}
	r := chi.NewRouter()
	RegisterRoutes(r, d)
	srv := httptest.NewServer(r)
	defer srv.Close()
	d.PublicURL = srv.URL
	client := srv.Client()

	create := func(agent, label, botToken, signing string) (int, map[string]any) {
		return request(t, client, http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
			"agentId":     agent,
			"platform":    "slack",
			"label":       label,
			"enabled":     true,
			"credentials": map[string]any{"botToken": botToken, "signingSecret": signing},
			"settings":    map[string]any{"allowAll": true},
		})
	}
	code, out := create("agent-ta", "Slack", "xoxb-first", "sign-a")
	if code != http.StatusCreated {
		t.Fatalf("create first: %d %#v", code, out)
	}
	first := out["binding"].(map[string]any)
	code, out = create("agent-ta2", "Slack 2", "xoxb-second", "sign-b")
	if code != http.StatusCreated {
		t.Fatalf("create second binding of the same platform: %d %#v", code, out)
	}
	second := out["binding"].(map[string]any)
	firstID, secondID := first["id"].(string), second["id"].(string)
	if first["webhookUrl"] == "" || first["webhookUrl"] == second["webhookUrl"] {
		t.Fatalf("bindings need distinct webhooks: %v %v", first["webhookUrl"], second["webhookUrl"])
	}

	body := []byte(`{"type":"event_callback","event_id":"Ev-1","event":{"type":"message","user":"U1","text":"hi","channel":"C1","ts":"1.1"}}`)
	code, out = signedWebhookRequest(t, client, second["webhookUrl"].(string), body, slackWebhookSignature("sign-b", body))
	if code != http.StatusAccepted {
		t.Fatalf("inbound to second: %d %#v", code, out)
	}
	countFor := func(id string) int {
		var n int
		if e := d.DB.QueryRow(`SELECT COUNT(*) FROM agent_channel_events WHERE tenant_id='ta' AND binding_id=?`, id).Scan(&n); e != nil {
			t.Fatal(e)
		}
		return n
	}
	if countFor(secondID) != 1 || countFor(firstID) != 0 {
		t.Fatalf("event routed to the wrong binding: first=%d second=%d", countFor(firstID), countFor(secondID))
	}
	var payload string
	if e := d.DB.QueryRow(`SELECT payload_json FROM channel_events WHERE tenant_id='ta' AND external_id LIKE ?`, secondID+":%").Scan(&payload); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(payload, `"agentId":"agent-ta2"`) || !strings.Contains(payload, `"bindingId":"`+secondID+`"`) {
		t.Fatalf("event should reply as the second binding's agent: %s", payload)
	}
	// The first binding's secret doesn't open the second binding's webhook.
	code, _ = signedWebhookRequest(t, client, second["webhookUrl"].(string), body, slackWebhookSignature("sign-a", body))
	if code != http.StatusUnauthorized {
		t.Fatalf("cross-binding signature should be refused, got %d", code)
	}

	// The same bot twice would fight over one webhook.
	code, out = create("agent-ta2", "Slack 3", "xoxb-first", "sign-c")
	if code != http.StatusConflict || out["code"] != duplicateBotCode || !strings.Contains(strVal(out["error"]), "「Slack」") {
		t.Fatalf("duplicate bot should be refused: %d %#v", code, out)
	}
	code, out = request(t, client, http.MethodPatch, srv.URL+"/api/remote-channels/"+secondID, token, map[string]any{
		"credentials": map[string]any{"botToken": "xoxb-first"},
	})
	if code != http.StatusConflict || out["code"] != duplicateBotCode {
		t.Fatalf("switching to a bot in use should be refused: %d %#v", code, out)
	}
	// Saving a binding with its own credentials is not a duplicate of itself.
	code, out = request(t, client, http.MethodPatch, srv.URL+"/api/remote-channels/"+firstID, token, map[string]any{
		"label": "Slack", "credentials": map[string]any{"botToken": "xoxb-first"},
	})
	if code != http.StatusOK {
		t.Fatalf("re-saving own credentials: %d %#v", code, out)
	}

	var stored string
	if e := d.DB.QueryRow(`SELECT settings_json || config_enc FROM agent_channel_bindings WHERE id=?`, firstID).Scan(&stored); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(stored, "xoxb-first") {
		t.Fatal("bot token stored in plaintext")
	}

	if code, out = request(t, client, http.MethodDelete, srv.URL+"/api/remote-channels/"+firstID, token, nil); code != http.StatusOK {
		t.Fatalf("delete first: %d %#v", code, out)
	}
	if code, out = create("agent-ta2", "Slack 3", "xoxb-first", "sign-c"); code != http.StatusCreated {
		t.Fatalf("bot should be free again after delete: %d %#v", code, out)
	}
}

func TestConcurrentAddsOfOneBotAdmitExactlyOne(t *testing.T) {
	d, token, _ := setup(t)
	r := chi.NewRouter()
	RegisterRoutes(r, d)
	srv := httptest.NewServer(r)
	defer srv.Close()

	codes := make(chan int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code, _ := request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
				"agentId":     "agent-ta",
				"platform":    "slack",
				"label":       fmt.Sprintf("Slack %d", i),
				"enabled":     true,
				"credentials": map[string]any{"botToken": "xoxb-race", "signingSecret": fmt.Sprintf("sign-%d", i)},
			})
			codes <- code
		}(i)
	}
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for code := range codes {
		got[code]++
	}
	if got[http.StatusCreated] != 1 || got[http.StatusConflict] != 1 {
		t.Fatalf("expected one 201 and one 409, got %v", got)
	}
	var n int
	if e := d.DB.QueryRow(`SELECT COUNT(*) FROM agent_channel_bindings WHERE tenant_id='ta' AND platform='slack'`).Scan(&n); e != nil || n != 1 {
		t.Fatalf("expected one stored binding, got %d (%v)", n, e)
	}
}

func TestListFlagsBindingsThatAlreadyShareABot(t *testing.T) {
	d, token, _ := setup(t)
	r := chi.NewRouter()
	RegisterRoutes(r, d)
	srv := httptest.NewServer(r)
	defer srv.Close()

	code, out := request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
		"agentId": "agent-ta", "platform": "slack", "label": "Slack", "enabled": true,
		"credentials": map[string]any{"botToken": "xoxb-legacy", "signingSecret": "s1"},
	})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %#v", code, out)
	}
	firstID := out["binding"].(map[string]any)["id"].(string)
	// A connection saved before duplicates were refused.
	legacyID := "legacy-dup"
	enc, e := encrypt(d.Secret, "ta:"+legacyID, []byte(`{"botToken":"xoxb-legacy","signingSecret":"s2"}`))
	if e != nil {
		t.Fatal(e)
	}
	later := time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano)
	if _, e = d.DB.Exec(`INSERT INTO agent_channel_bindings(id,tenant_id,space_id,agent_id,platform,profile_key,label,enabled,settings_json,config_enc,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		legacyID, "ta", "space-ta", "agent-ta", "slack", "remote-slack", "Slack 2", true, "{}", enc, later, later); e != nil {
		t.Fatal(e)
	}

	code, out = request(t, srv.Client(), http.MethodGet, srv.URL+"/api/remote-channels", token, nil)
	if code != http.StatusOK {
		t.Fatalf("list: %d %#v", code, out)
	}
	flagged := map[string]any{}
	for _, raw := range out["bindings"].([]any) {
		b := raw.(map[string]any)
		flagged[b["id"].(string)] = b["duplicateOf"]
	}
	if flagged[firstID] != nil {
		t.Fatalf("the older connection should not be flagged: %#v", flagged[firstID])
	}
	dup, _ := flagged[legacyID].(map[string]any)
	if dup["id"] != firstID || dup["label"] != "Slack" {
		t.Fatalf("the later connection should point at the older one: %#v", flagged[legacyID])
	}
}

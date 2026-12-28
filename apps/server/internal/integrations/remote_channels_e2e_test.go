// SPDX-License-Identifier: AGPL-3.0-or-later
package integrations

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	internalruntime "github.com/Moonrend/Zakura/apps/server/internal/runtime"
	"github.com/go-chi/chi/v5"
)

type telegramAPICall struct {
	Token  string
	Method string
	Body   map[string]any
}

type mockTelegramAPI struct {
	mu           sync.Mutex
	validTokens  map[string]string // token -> username
	failMarkdown bool
	calls        []telegramAPICall
}

func newMockTelegramAPI(tokens map[string]string) *mockTelegramAPI {
	return &mockTelegramAPI{validTokens: tokens}
}

func (m *mockTelegramAPI) client(fallback http.RoundTripper) *http.Client {
	if fallback == nil {
		fallback = http.DefaultTransport
	}
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Scheme == "https" && strings.EqualFold(req.URL.Host, "api.telegram.org") {
				return m.handle(req), nil
			}
			return fallback.RoundTrip(req)
		}),
	}
}

func (m *mockTelegramAPI) handle(req *http.Request) *http.Response {
	// Path shape: /bot<token>/<method>
	trimmed := strings.TrimPrefix(req.URL.Path, "/bot")
	rawTok, method, _ := strings.Cut(trimmed, "/")
	token, _ := url.PathUnescape(rawTok)

	var bodyMap map[string]any
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		if len(raw) > 0 {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			_ = dec.Decode(&bodyMap)
		}
	}

	m.mu.Lock()
	m.calls = append(m.calls, telegramAPICall{Token: token, Method: method, Body: bodyMap})
	username, valid := m.validTokens[token]
	failMD := m.failMarkdown
	m.mu.Unlock()

	jsonResp := func(status int, payload map[string]any) *http.Response {
		b, _ := json.Marshal(payload)
		return &http.Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(b)),
		}
	}

	if !valid {
		return jsonResp(http.StatusUnauthorized, map[string]any{
			"ok":          false,
			"error_code":  401,
			"description": "Unauthorized",
		})
	}

	switch method {
	case "getMe":
		return jsonResp(http.StatusOK, map[string]any{
			"ok":     true,
			"result": map[string]any{"id": 999001, "is_bot": true, "first_name": "Zakura Bot", "username": username},
		})
	case "setWebhook", "deleteWebhook", "setMyCommands", "sendChatAction", "answerCallbackQuery":
		return jsonResp(http.StatusOK, map[string]any{"ok": true, "result": true})
	case "sendMessage":
		if failMD && strVal(bodyMap["parse_mode"]) != "" {
			return jsonResp(http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error_code":  400,
				"description": "Bad Request: can't parse entities",
			})
		}
		return jsonResp(http.StatusOK, map[string]any{
			"ok":     true,
			"result": map[string]any{"message_id": 101},
		})
	default:
		return jsonResp(http.StatusNotFound, map[string]any{"ok": false, "description": "unknown method"})
	}
}

func (m *mockTelegramAPI) snapshotCalls(method string) []telegramAPICall {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []telegramAPICall
	for _, c := range m.calls {
		if method == "" || c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestTelegramCatalogHasSingleFieldAndRejectsPolling(t *testing.T) {
	d, token, _ := setup(t)
	d.PublicURL = "https://zakura.example.test"
	tg := newMockTelegramAPI(map[string]string{"123:valid": "zakura_bot"})

	r := chi.NewRouter()
	registerRoutesWithClient(r, d, tg.client(nil))
	srv := httptest.NewServer(r)
	defer srv.Close()

	code, out := request(t, srv.Client(), http.MethodGet, srv.URL+"/api/connectors", token, nil)
	if code != http.StatusOK {
		t.Fatalf("list connectors: %d %#v", code, out)
	}
	var tgConn map[string]any
	for _, raw := range out["connectors"].([]any) {
		item := raw.(map[string]any)
		if item["ref"] == "remote-telegram" {
			tgConn = item
			break
		}
	}
	if tgConn == nil {
		t.Fatal("remote-telegram missing from catalog")
	}
	auth := tgConn["auth"].(map[string]any)
	fields := auth["fields"].([]any)
	if len(fields) != 1 || fields[0].(map[string]any)["key"] != "botToken" {
		t.Fatalf("expected remote-telegram to expose ONLY botToken field, got: %#v", fields)
	}
	serialized, _ := json.Marshal(tgConn)
	if strings.Contains(string(serialized), "polling") || strings.Contains(string(serialized), "轮询") {
		t.Fatalf("remote-telegram catalog still references polling: %s", serialized)
	}

	// Explicitly passing mode="polling" via API must be rejected.
	code, out = request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
		"agentId":     "agent-ta",
		"platform":    "telegram",
		"enabled":     true,
		"credentials": map[string]any{"botToken": "123:valid", "mode": "polling"},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected polling mode to be rejected with 400, got %d %#v", code, out)
	}

	// Bettermail skips polling when inboundSecret push webhook is configured without pollIntervalSeconds.
	cfgRaw, _ := json.Marshal(map[string]any{
		"baseUrl":        srv.URL,
		"apiToken":       "bm-tok",
		"mailbox":        "inbox@example.com",
		"inboundEnabled": true,
		"inboundAgentId": "agent-ta",
		"allowedEmails":  "*",
		"inboundSecret":  "push-webhook-secret",
	})
	enc, err := encrypt(d.Secret, "ta:email:bm-webhook-only", cfgRaw)
	if err != nil {
		t.Fatal(err)
	}
	now := d.Clock().Format(time.RFC3339Nano)
	if err := d.Gorm.Create(&models.EmailConnectorInstance{
		ID: strPtr("bm-webhook-only"), TenantID: "ta", Name: "BM", Product: "bettermail",
		Enabled: true, ConfigEnc: enc, CreatedAt: now, UpdatedAt: now,
	}).Error; err != nil {
		t.Fatal(err)
	}
	h := &handler{deps: d, client: srv.Client()}
	if active := h.pollEmail(context.Background(), &emailPollerState{lastPoll: map[string]int64{}}); active {
		t.Fatal("bettermail with inboundSecret and no pollIntervalSeconds should not activate polling")
	}
}

func TestTelegramAutoWebhookLifecycleAndCredentialMerge(t *testing.T) {
	d, token, _ := setup(t)
	d.PublicURL = "https://zakura.example.test"
	tg := newMockTelegramAPI(map[string]string{
		"111:bot-one": "zakura_one_bot",
		"222:bot-two": "zakura_two_bot",
	})

	r := chi.NewRouter()
	registerRoutesWithClient(r, d, tg.client(nil))
	srv := httptest.NewServer(r)
	defer srv.Close()

	// 1. Invalid Bot Token is rejected cleanly without saving an orphaned binding.
	code, out := request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
		"agentId":     "agent-ta",
		"platform":    "telegram",
		"enabled":     true,
		"credentials": map[string]any{"botToken": "999:bad-token"},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected invalid Telegram bot token to return 400, got %d %#v", code, out)
	}
	var count int
	if err := d.DB.QueryRow(`SELECT COUNT(*) FROM agent_channel_bindings WHERE tenant_id='ta'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed create left %d bindings err=%v", count, err)
	}

	// 2. Valid 1-field Telegram setup auto-generates secretToken, validates getMe, and registers setWebhook.
	code, out = request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
		"agentId":     "agent-ta",
		"platform":    "telegram",
		"enabled":     true,
		"credentials": map[string]any{"botToken": "111:bot-one"},
		"settings":    map[string]any{"allowAll": true},
	})
	if code != http.StatusCreated {
		t.Fatalf("create telegram channel: %d %#v", code, out)
	}
	binding := out["binding"].(map[string]any)
	bindingID := binding["id"].(string)
	if binding["webhookStatus"] != "active" || binding["botUsername"] != "zakura_one_bot" || binding["autoWebhook"] != true {
		t.Fatalf("unexpected auto-webhook binding view: %#v", binding)
	}
	fields := binding["configuredFields"].([]any)
	if len(fields) != 1 || fields[0] != "botToken" {
		t.Fatalf("configuredFields should only list user-provided botToken, got: %#v", fields)
	}
	rawList, _ := json.Marshal(out)
	if strings.Contains(string(rawList), "111:bot-one") {
		t.Fatalf("botToken leaked in response: %s", rawList)
	}

	setCalls := tg.snapshotCalls("setWebhook")
	if len(setCalls) != 1 {
		t.Fatalf("expected 1 setWebhook call, got %d", len(setCalls))
	}
	wantWebhookURL := "https://zakura.example.test/api/remote-channels/ta/" + bindingID + "/webhook"
	if setCalls[0].Token != "111:bot-one" || setCalls[0].Body["url"] != wantWebhookURL {
		t.Fatalf("unexpected setWebhook call: %#v", setCalls[0])
	}
	autoSecret := strVal(setCalls[0].Body["secret_token"])
	if len(autoSecret) < 32 {
		t.Fatalf("expected auto-generated secret_token >= 32 chars, got %q", autoSecret)
	}

	// 3. Editing label/settings with blank botToken in credentials preserves both botToken and secretToken!
	code, out = request(t, srv.Client(), http.MethodPatch, srv.URL+"/api/remote-channels/"+bindingID, token, map[string]any{
		"label":       "客服 Telegram",
		"credentials": map[string]any{"botToken": ""},
		"settings":    map[string]any{"allowAll": false, "allowedUsers": []string{"42"}},
	})
	if code != http.StatusOK {
		t.Fatalf("patch telegram channel with blank credentials: %d %#v", code, out)
	}
	setCalls = tg.snapshotCalls("setWebhook")
	if len(setCalls) != 2 || strVal(setCalls[1].Body["secret_token"]) != autoSecret || setCalls[1].Token != "111:bot-one" {
		t.Fatalf("expected preserved botToken & secretToken on patch, got calls: %#v", setCalls)
	}

	// 4. Manual webhook re-sync endpoint works.
	code, out = request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels/"+bindingID+"/webhook/sync", token, map[string]any{})
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("manual sync failed: %d %#v", code, out)
	}
	if len(tg.snapshotCalls("setWebhook")) != 3 {
		t.Fatalf("expected 3 setWebhook calls after manual sync")
	}

	// 5. Rotating to a new botToken deletes webhook on old token and registers on new token.
	code, out = request(t, srv.Client(), http.MethodPatch, srv.URL+"/api/remote-channels/"+bindingID, token, map[string]any{
		"credentials": map[string]any{"botToken": "222:bot-two"},
	})
	if code != http.StatusOK {
		t.Fatalf("rotate botToken: %d %#v", code, out)
	}
	if out["binding"].(map[string]any)["botUsername"] != "zakura_two_bot" {
		t.Fatalf("expected updated botUsername zakura_two_bot, got %#v", out["binding"])
	}
	delCalls := tg.snapshotCalls("deleteWebhook")
	if len(delCalls) != 1 || delCalls[0].Token != "111:bot-one" {
		t.Fatalf("expected deleteWebhook on old token 111:bot-one, got %#v", delCalls)
	}

	// 6. Disabling channel unregisters webhook; deleting channel also cleans up webhook.
	code, out = request(t, srv.Client(), http.MethodPatch, srv.URL+"/api/remote-channels/"+bindingID, token, map[string]any{
		"enabled": false,
	})
	if code != http.StatusOK || out["binding"].(map[string]any)["webhookStatus"] != "disabled" {
		t.Fatalf("disable channel: %d %#v", code, out)
	}
	if len(tg.snapshotCalls("deleteWebhook")) != 2 {
		t.Fatalf("expected deleteWebhook on disable")
	}

	code, _ = request(t, srv.Client(), http.MethodDelete, srv.URL+"/api/remote-channels/"+bindingID, token, nil)
	if code != http.StatusOK {
		t.Fatalf("delete channel: %d", code)
	}
	if len(tg.snapshotCalls("deleteWebhook")) != 3 {
		t.Fatalf("expected deleteWebhook on delete")
	}
}

func TestTelegramEndToEndWebhookConversationAndCommands(t *testing.T) {
	t.Setenv("ZAKURA_DEV_HTTP", "1") // loopback model fixture
	d, token, _ := setup(t)
	d.PublicURL = "https://zakura.example.test"
	d.ProviderTestPrivate = true

	// Mock OpenAI-compatible LLM upstream to verify real multi-turn Agent execution & outbound Telegram replies.
	var llmMu sync.Mutex
	var llmPrompts [][]map[string]any
	useChatReplyTool := false
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		isStreamTurn, _ := body["stream"].(bool)
		msgs, _ := body["messages"].([]any)
		recorded := make([]map[string]any, 0, len(msgs))
		hasToolResult := false
		for _, raw := range msgs {
			if m, ok := raw.(map[string]any); ok {
				recorded = append(recorded, m)
				if m["role"] == "tool" {
					hasToolResult = true
				}
			}
		}
		if !isStreamTurn {
			// Background postRun auto-title / memory extraction request.
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "chatcmpl-post",
				"object":  "chat.completion",
				"model":   "test-model",
				"choices": []map[string]any{{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": "[]"}}},
			})
			return
		}
		llmMu.Lock()
		llmPrompts = append(llmPrompts, recorded)
		callTool := useChatReplyTool && !hasToolResult
		turnNum := len(llmPrompts)
		llmMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if callTool {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "chatcmpl-tool",
				"object":  "chat.completion",
				"model":   "test-model",
				"choices": []map[string]any{{"index": 0, "finish_reason": "tool_calls", "message": map[string]any{"role": "assistant", "content": "", "tool_calls": []map[string]any{{"id": "call_tg_1", "type": "function", "function": map[string]any{"name": "chat_reply", "arguments": `{"text":"通过 chat_reply 发送的即时回复"}`}}}}}},
			})
			return
		}
		replyText := fmt.Sprintf("AI_REPLY_%d_unmatched_underscore", turnNum)
		if hasToolResult {
			replyText = "INTERNAL_DONE_AFTER_CHAT_REPLY"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-1",
			"object":  "chat.completion",
			"model":   "test-model",
			"choices": []map[string]any{{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": replyText}}},
		})
	}))
	defer llm.Close()

	// Seed model upstream + default route for tenant "ta" and enable tools on agent-ta.
	rtStore := internalruntime.NewStore(d)
	upCfg, _ := json.Marshal(map[string]any{"baseUrl": llm.URL})
	up, err := rtStore.CreateUpstream(context.Background(), "ta", internalruntime.Upstream{
		Name: "Mock", Protocol: "openai", Config: upCfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rtStore.CreateRoute(context.Background(), "ta", internalruntime.ModelRoute{
		Name: "default", Capability: "chat", UpstreamID: up.ID, Model: "test-model", Priority: 100, Weight: 100, IsDefault: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DB.Exec(`UPDATE agents SET config_json='{"cloud":{"enableTools":true}}' WHERE id='agent-ta'`); err != nil {
		t.Fatal(err)
	}

	tg := newMockTelegramAPI(map[string]string{"777:tg-live": "zakura_live_bot"})
	// Simulate Telegram rejecting unmatched '_' in Markdown to test automatic plain-text fallback!
	tg.failMarkdown = true

	r := chi.NewRouter()
	mcpLifecycle := internalruntime.RegisterRoutes(r, d)
	registerRoutesWithClient(r, d, tg.client(nil), mcpLifecycle)
	srv := httptest.NewServer(r)
	defer srv.Close()

	// Create Telegram channel (allowAll = false initially).
	code, out := request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
		"agentId":     "agent-ta",
		"platform":    "telegram",
		"enabled":     true,
		"credentials": map[string]any{"botToken": "777:tg-live"},
		"settings":    map[string]any{"allowAll": false, "allowedUsers": []string{}},
	})
	if code != http.StatusCreated {
		t.Fatalf("create telegram channel: %d %#v", code, out)
	}
	bindingID := out["binding"].(map[string]any)["id"].(string)
	setCalls := tg.snapshotCalls("setWebhook")
	if len(setCalls) != 1 {
		t.Fatalf("expected setWebhook call, got %d", len(setCalls))
	}
	secretToken := strVal(setCalls[0].Body["secret_token"])
	webhookURL := srv.URL + "/api/remote-channels/ta/" + bindingID + "/webhook"

	// 1. Wrong X-Telegram-Bot-Api-Secret-Token must return 401.
	badPayload := []byte(`{"update_id":1,"message":{"message_id":1,"from":{"id":5001,"username":"alice"},"chat":{"id":9001,"type":"private"},"text":"hi"}}`)
	code, _ = signedWebhookRequest(t, srv.Client(), webhookURL, badPayload, map[string]string{
		"X-Telegram-Bot-Api-Secret-Token": "wrong-secret",
	})
	if code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong Telegram secret token, got %d", code)
	}

	// 2. Unapproved user triggers pending quarantine + single polite User ID reply.
	code, out = signedWebhookRequest(t, srv.Client(), webhookURL, badPayload, map[string]string{
		"X-Telegram-Bot-Api-Secret-Token": secretToken,
	})
	if code != http.StatusAccepted || out["pending"] != true {
		t.Fatalf("expected 202 pending, got %d %#v", code, out)
	}
	waitForCondition(t, 2*time.Second, "pending access Telegram notice", func() bool {
		msgs := tg.snapshotCalls("sendMessage")
		return len(msgs) >= 1 && strings.Contains(strVal(msgs[0].Body["text"]), "5001")
	})

	// 3. Approve user 5001.
	code, _ = request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels/"+bindingID+"/access/approve", token, map[string]any{
		"userKey": "5001",
	})
	if code != http.StatusOK {
		t.Fatalf("approve 5001 failed: %d", code)
	}

	// 4. Bot's own echo messages (is_bot: true) must be ignored without creating sessions.
	botEcho := []byte(`{"update_id":2,"message":{"message_id":2,"from":{"id":999001,"is_bot":true,"username":"zakura_live_bot"},"chat":{"id":9001,"type":"private"},"text":"echo"}}`)
	code, out = signedWebhookRequest(t, srv.Client(), webhookURL, botEcho, map[string]string{
		"X-Telegram-Bot-Api-Secret-Token": secretToken,
	})
	if code != http.StatusAccepted || out["ignored"] != true {
		t.Fatalf("expected bot echo to be ignored, got %d %#v", code, out)
	}

	// 5. Turn 1: Approved user sends message -> instant event-driven delivery -> LLM reply sent back to Telegram (with plain-text fallback after Markdown 400).
	msg1 := []byte(`{"update_id":3,"message":{"message_id":3,"from":{"id":5001,"first_name":"Alice"},"chat":{"id":9001,"type":"private"},"text":"记住暗号：樱花盛开"}}`)
	code, out = signedWebhookRequest(t, srv.Client(), webhookURL, msg1, map[string]string{
		"X-Telegram-Bot-Api-Secret-Token": secretToken,
	})
	if code != http.StatusAccepted {
		t.Fatalf("turn 1 webhook failed: %d %#v", code, out)
	}

	waitForCondition(t, 4*time.Second, "turn 1 outbound Telegram reply", func() bool {
		for _, c := range tg.snapshotCalls("sendMessage") {
			if strVal(c.Body["parse_mode"]) == "" && strings.Contains(strVal(c.Body["text"]), "AI_REPLY_1_unmatched_underscore") {
				return true
			}
		}
		return false
	})

	var firstSessionID string
	if err := d.DB.QueryRow(`SELECT session_id FROM agent_channel_threads WHERE binding_id=? AND external_thread_key='9001'`, bindingID).Scan(&firstSessionID); err != nil || firstSessionID == "" {
		t.Fatalf("expected persistent thread session mapping, got id=%q err=%v", firstSessionID, err)
	}

	// 6. Turn 2 in same Telegram chat reuses the SAME session and carries history!
	msg2 := []byte(`{"update_id":4,"message":{"message_id":4,"from":{"id":5001,"first_name":"Alice"},"chat":{"id":9001,"type":"private"},"text":"刚才的暗号是什么？"}}`)
	code, _ = signedWebhookRequest(t, srv.Client(), webhookURL, msg2, map[string]string{
		"X-Telegram-Bot-Api-Secret-Token": secretToken,
	})
	if code != http.StatusAccepted {
		t.Fatalf("turn 2 webhook failed: %d", code)
	}

	waitForCondition(t, 4*time.Second, "turn 2 outbound Telegram reply", func() bool {
		for _, c := range tg.snapshotCalls("sendMessage") {
			if strVal(c.Body["parse_mode"]) == "" && strings.Contains(strVal(c.Body["text"]), "AI_REPLY_2_unmatched_underscore") {
				return true
			}
		}
		return false
	})

	var secondSessionID string
	if err := d.DB.QueryRow(`SELECT session_id FROM agent_channel_threads WHERE binding_id=? AND external_thread_key='9001'`, bindingID).Scan(&secondSessionID); err != nil || secondSessionID != firstSessionID {
		t.Fatalf("expected multi-turn reuse of session %q, got %q err=%v", firstSessionID, secondSessionID, err)
	}
	llmMu.Lock()
	secondPromptDump, _ := json.Marshal(llmPrompts[1])
	llmMu.Unlock()
	if !strings.Contains(string(secondPromptDump), "樱花盛开") {
		t.Fatalf("second turn LLM context did not include first turn message: %s", secondPromptDump)
	}

	// 7. Slash command /new resets thread session and replies immediately; next message gets a new session and tests chat_reply tool without duplicate reply!
	cmdNew := []byte(`{"update_id":5,"message":{"message_id":5,"from":{"id":5001,"first_name":"Alice"},"chat":{"id":9001,"type":"private"},"text":"/new@zakura_live_bot"}}`)
	code, out = signedWebhookRequest(t, srv.Client(), webhookURL, cmdNew, map[string]string{
		"X-Telegram-Bot-Api-Secret-Token": secretToken,
	})
	if code != http.StatusAccepted || out["handled"] != true {
		t.Fatalf("expected /new to be handled directly, got %d %#v", code, out)
	}
	waitForCondition(t, 2*time.Second, "/new confirmation reply", func() bool {
		for _, c := range tg.snapshotCalls("sendMessage") {
			if strVal(c.Body["parse_mode"]) == "" && strings.Contains(strVal(c.Body["text"]), "已开启新会话") {
				return true
			}
		}
		return false
	})

	llmMu.Lock()
	useChatReplyTool = true
	llmMu.Unlock()

	msg3 := []byte(`{"update_id":6,"message":{"message_id":6,"from":{"id":5001,"first_name":"Alice"},"chat":{"id":9001,"type":"private"},"text":"测试 chat_reply 工具"}}`)
	code, _ = signedWebhookRequest(t, srv.Client(), webhookURL, msg3, map[string]string{
		"X-Telegram-Bot-Api-Secret-Token": secretToken,
	})
	if code != http.StatusAccepted {
		t.Fatalf("turn 3 webhook failed: %d", code)
	}
	waitForCondition(t, 4*time.Second, "chat_reply tool delivery", func() bool {
		for _, c := range tg.snapshotCalls("sendMessage") {
			if strVal(c.Body["parse_mode"]) == "" && strings.Contains(strVal(c.Body["text"]), "通过 chat_reply 发送的即时回复") {
				return true
			}
		}
		return false
	})
	// Give onRemoteRunEnd a moment to settle and ensure INTERNAL_DONE_AFTER_CHAT_REPLY was NOT duplicated.
	time.Sleep(120 * time.Millisecond)
	for _, c := range tg.snapshotCalls("sendMessage") {
		if strings.Contains(strVal(c.Body["text"]), "INTERNAL_DONE_AFTER_CHAT_REPLY") {
			t.Fatalf("assistant internal completion was echoed despite explicit chat_reply: %#v", c)
		}
	}

	var thirdSessionID string
	if err := d.DB.QueryRow(`SELECT session_id FROM agent_channel_threads WHERE binding_id=? AND external_thread_key='9001'`, bindingID).Scan(&thirdSessionID); err != nil || thirdSessionID == "" || thirdSessionID == firstSessionID {
		t.Fatalf("expected /new to create a fresh session != %q, got %q err=%v", firstSessionID, thirdSessionID, err)
	}
}

func TestMultiPlatformWebhookHandshakesAndVerification(t *testing.T) {
	d, token, _ := setup(t)
	r := chi.NewRouter()
	RegisterRoutes(r, d)
	srv := httptest.NewServer(r)
	defer srv.Close()
	d.PublicURL = srv.URL

	// 1. WhatsApp: auto-generated verifyToken GET hub.challenge + X-Hub-Signature-256 POST + status receipt ignore.
	code, out := request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
		"agentId":     "agent-ta",
		"platform":    "whatsapp",
		"enabled":     true,
		"credentials": map[string]any{"accessToken": "wa-tok", "phoneNumberId": "1001", "appSecret": "wa-app-secret"},
		"settings":    map[string]any{"allowAll": true},
	})
	if code != http.StatusCreated {
		t.Fatalf("create whatsapp: %d %#v", code, out)
	}
	waID := out["binding"].(map[string]any)["id"].(string)
	genSecrets := out["generatedSecrets"].(map[string]any)
	verifyToken := strVal(genSecrets["verifyToken"])
	if verifyToken == "" {
		t.Fatalf("expected auto-generated verifyToken for whatsapp, got %#v", out)
	}
	waURL := srv.URL + "/api/remote-channels/ta/" + waID + "/webhook"

	resp, err := srv.Client().Get(waURL + "?hub.mode=subscribe&hub.verify_token=" + url.QueryEscape(verifyToken) + "&hub.challenge=meta_challenge_ok")
	if err != nil {
		t.Fatal(err)
	}
	chalBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(chalBytes) != "meta_challenge_ok" {
		t.Fatalf("WhatsApp GET verification failed: %d %q", resp.StatusCode, string(chalBytes))
	}

	statusBody := []byte(`{"entry":[{"changes":[{"value":{"statuses":[{"id":"wamid.1","status":"delivered"}]}}]}]}`)
	mac := hmac.New(sha256.New, []byte("wa-app-secret"))
	mac.Write(statusBody)
	code, out = signedWebhookRequest(t, srv.Client(), waURL, statusBody, map[string]string{
		"X-Hub-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil)),
	})
	if code != http.StatusAccepted || out["ignored"] != true {
		t.Fatalf("WhatsApp delivery status receipt should be ignored cleanly: %d %#v", code, out)
	}

	// 2. Slack: url_verification handshake returns 200 {"challenge": ...}.
	code, out = request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
		"agentId":     "agent-ta",
		"platform":    "slack",
		"enabled":     true,
		"credentials": map[string]any{"botToken": "xoxb-1", "signingSecret": "slack-sign-sec"},
		"settings":    map[string]any{"allowAll": false},
	})
	if code != http.StatusCreated {
		t.Fatalf("create slack: %d %#v", code, out)
	}
	slackID := out["binding"].(map[string]any)["id"].(string)
	slackURL := srv.URL + "/api/remote-channels/ta/" + slackID + "/webhook"
	slackChal := []byte(`{"type":"url_verification","challenge":"slack_verify_123"}`)
	code, out = signedWebhookRequest(t, srv.Client(), slackURL, slackChal, slackWebhookSignature("slack-sign-sec", slackChal))
	if code != http.StatusOK || out["challenge"] != "slack_verify_123" {
		t.Fatalf("Slack url_verification failed: %d %#v", code, out)
	}

	// 3. Discord: Ed25519 signature verification + PING (type: 1) -> PONG (type: 1).
	pubKey, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	code, out = request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
		"agentId":     "agent-ta",
		"platform":    "discord",
		"enabled":     true,
		"credentials": map[string]any{"botToken": "disc-bot", "publicKey": hex.EncodeToString(pubKey)},
		"settings":    map[string]any{"allowAll": true},
	})
	if code != http.StatusCreated {
		t.Fatalf("create discord: %d %#v", code, out)
	}
	discordID := out["binding"].(map[string]any)["id"].(string)
	discordURL := srv.URL + "/api/remote-channels/ta/" + discordID + "/webhook"
	pingBody := []byte(`{"id":"inter-1","type":1}`)
	ts := "1700000000"
	sig := ed25519.Sign(privKey, append([]byte(ts), pingBody...))
	code, out = signedWebhookRequest(t, srv.Client(), discordURL, pingBody, map[string]string{
		"X-Signature-Ed25519":   hex.EncodeToString(sig),
		"X-Signature-Timestamp": ts,
	})
	if code != http.StatusOK || fmt.Sprint(out["type"]) != "1" {
		t.Fatalf("Discord PING failed: %d %#v", code, out)
	}

	// 4. Twilio: application/x-www-form-urlencoded + X-Twilio-Signature.
	code, out = request(t, srv.Client(), http.MethodPost, srv.URL+"/api/remote-channels", token, map[string]any{
		"agentId":     "agent-ta",
		"platform":    "twilio",
		"enabled":     true,
		"credentials": map[string]any{"accountSid": "AC123", "authToken": "tw-auth-tok", "phoneNumber": "+15550009"},
		"settings":    map[string]any{"allowAll": true},
	})
	if code != http.StatusCreated {
		t.Fatalf("create twilio: %d %#v", code, out)
	}
	twID := out["binding"].(map[string]any)["id"].(string)
	twURL := srv.URL + "/api/remote-channels/ta/" + twID + "/webhook"
	formVals := url.Values{"Body": {"Hello from SMS"}, "From": {"+15551234"}}
	formBody := []byte(formVals.Encode())
	twMac := hmac.New(sha1.New, []byte("tw-auth-tok"))
	twMac.Write([]byte(twURL + "BodyHello from SMSFrom+15551234"))
	twSig := base64.StdEncoding.EncodeToString(twMac.Sum(nil))
	code, out = signedWebhookRequest(t, srv.Client(), twURL, formBody, map[string]string{
		"Content-Type":       "application/x-www-form-urlencoded",
		"X-Twilio-Signature": twSig,
	})
	if code != http.StatusAccepted || out["accepted"] != true {
		t.Fatalf("Twilio form webhook failed: %d %#v", code, out)
	}
}

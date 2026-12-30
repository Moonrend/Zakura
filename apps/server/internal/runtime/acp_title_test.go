// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const acpTitleReply = "Patched the login handler."

// acpTitleHarness returns an ACP session whose runner records a reply, with
// post-run work enabled as in production.
func acpTitleHarness(t *testing.T, title string, serve http.HandlerFunc) (*Service, Agent, Session) {
	t.Helper()
	service, agent, _ := loopHarness(t, serve)
	acpModel := "gpt-5-codex"
	sess, err := service.store.CreateSession(context.Background(), "tenant", "", agent.ID, Session{Title: title, Kind: "acp", Model: &acpModel, Origin: raw(map[string]any{"runtime": "acp", "acpProfileId": "codex"})})
	if err != nil {
		t.Fatal(err)
	}
	service.postRun = true
	service.acpRunner = func(ctx context.Context, tenant, agent, session, run, _ string) error {
		_, err := service.store.AppendEvent(ctx, tenant, agent, session, "assistant_message", &run, map[string]any{"messageId": "reply", "content": acpTitleReply, "provider": "acp"})
		return err
	}
	return service, agent, sess
}

func waitSessionTitle(t *testing.T, service *Service, agent, session string, ok func(string) bool) Session {
	t.Helper()
	var current Session
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var err error
		current, err = service.store.GetSession(context.Background(), "tenant", agent, session)
		if err == nil && current.ActiveRunID == nil && ok(current.Title) {
			return current
		}
	}
	t.Fatalf("title not reached: %q", current.Title)
	return current
}

func sessionTitleEvents(t *testing.T, service *Service, agent, session string) []string {
	t.Helper()
	events, err := service.store.ListEvents(context.Background(), "tenant", agent, session, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, ev := range events {
		if ev.Type == "session_title" {
			var p map[string]any
			_ = json.Unmarshal(ev.Payload, &p)
			titles = append(titles, gwStr(p["title"]))
		}
	}
	return titles
}

func TestACPTurnReplacesDefaultAndLegacyTitles(t *testing.T) {
	for name, initial := range map[string]string{"empty": "", "chinese": "新对话", "legacy": "ACP · Codex"} {
		t.Run(name, func(t *testing.T) {
			var prompt atomic.Value
			service, agent, sess := acpTitleHarness(t, initial, func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Messages []struct{ Content string } `json:"messages"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				if len(body.Messages) == 2 {
					prompt.Store(body.Messages[1].Content)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, textCompletion(`**"Fix login bug!"**`))
			})
			if _, _, err := service.StartTurn(context.Background(), "tenant", agent.ID, sess.ID, "Please fix the login bug", nil, nil, false); err != nil {
				t.Fatal(err)
			}
			waitSessionTitle(t, service, agent.ID, sess.ID, func(title string) bool { return title == "Fix login bug" })
			content, _ := prompt.Load().(string)
			if !strings.HasPrefix(content, "Please fix the login bug\n\n") || !strings.Contains(content, acpTitleReply) {
				t.Fatalf("title prompt = %q", content)
			}
			if got := sessionTitleEvents(t, service, agent.ID, sess.ID); len(got) != 1 || got[0] != "Fix login bug" {
				t.Fatalf("session_title events = %v", got)
			}
		})
	}
}

func TestACPTurnKeepsTitleRenamedDuringGeneration(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	service, agent, sess := acpTitleHarness(t, "ACP · Codex", func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, textCompletion("Generated title"))
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.afterACPTurn(TurnRequest{Tenant: "tenant", Agent: agent.ID, Session: sess.ID, Content: "hello"}, agent, "run")
	}()
	<-started
	if _, err := service.store.UpdateSession(context.Background(), "tenant", agent.ID, sess.ID, map[string]any{"title": "My explicit title"}); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done
	current, _ := service.store.GetSession(context.Background(), "tenant", agent.ID, sess.ID)
	if current.Title != "My explicit title" || len(sessionTitleEvents(t, service, agent.ID, sess.ID)) != 0 {
		t.Fatalf("manual title overwritten: %q", current.Title)
	}
}

func TestACPTurnTitleFallsBackToFirstLine(t *testing.T) {
	content := "\n  Please   fix the login bug on the settings page today\nsecond line"
	const want = "Please fix the login bug on…"
	t.Run("completion_fails", func(t *testing.T) {
		service, agent, sess := acpTitleHarness(t, "", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "boom", http.StatusBadRequest)
		})
		if _, _, err := service.StartTurn(context.Background(), "tenant", agent.ID, sess.ID, content, nil, nil, false); err != nil {
			t.Fatal(err)
		}
		waitSessionTitle(t, service, agent.ID, sess.ID, func(title string) bool { return title == want })
	})
	t.Run("empty_completion", func(t *testing.T) {
		service, agent, sess := acpTitleHarness(t, "", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, textCompletion("  \n"))
		})
		service.afterACPTurn(TurnRequest{Tenant: "tenant", Agent: agent.ID, Session: sess.ID, Content: content}, agent, "run")
		if current, _ := service.store.GetSession(context.Background(), "tenant", agent.ID, sess.ID); current.Title != want {
			t.Fatalf("title = %q", current.Title)
		}
	})
	t.Run("no_model", func(t *testing.T) {
		var calls atomic.Int32
		service, agent, sess := acpTitleHarness(t, "ACP · Codex", func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, textCompletion("Generated title"))
		})
		if err := service.store.deps.Gorm.Table("spaces").Where("id=?", agent.SpaceID).Update("config_json", `{"cloud":{"titleModel":"missing-route"}}`).Error; err != nil {
			t.Fatal(err)
		}
		service.afterACPTurn(TurnRequest{Tenant: "tenant", Agent: agent.ID, Session: sess.ID, Content: "短问题"}, agent, "run")
		if current, _ := service.store.GetSession(context.Background(), "tenant", agent.ID, sess.ID); current.Title != "短问题" || calls.Load() != 0 {
			t.Fatalf("title = %q calls=%d", current.Title, calls.Load())
		}
	})
}

func TestACPTurnTitleRespectsAutoTitleAndOrigin(t *testing.T) {
	var calls atomic.Int32
	service, agent, sess := acpTitleHarness(t, "ACP · Codex", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, textCompletion("Generated title"))
	})
	req := TurnRequest{Tenant: "tenant", Agent: agent.ID, Session: sess.ID, Content: "hello"}
	off := agent
	off.Config = raw(map[string]any{"cloud": map[string]any{"autoTitle": false}})
	service.afterACPTurn(req, off, "run")
	if err := service.store.deps.Gorm.Table("cloud_agent_sessions").Where("id=?", sess.ID).Update("origin_json", `{"platform":"zakurabot","runtime":"acp"}`).Error; err != nil {
		t.Fatal(err)
	}
	service.afterACPTurn(req, agent, "run")
	current, _ := service.store.GetSession(context.Background(), "tenant", agent.ID, sess.ID)
	if current.Title != "ACP · Codex" || calls.Load() != 0 {
		t.Fatalf("title = %q calls=%d", current.Title, calls.Load())
	}
}

func TestPostRunTitleForNormalChatUnchanged(t *testing.T) {
	var reply atomic.Value
	reply.Store("**Generated title.**")
	service, agent, session := loopHarness(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, textCompletion(reply.Load().(string)))
	})
	req := TurnRequest{Tenant: "tenant", Agent: agent.ID, Session: session.ID, Content: "hello"}
	service.afterTurn(req, agent, session, cloudConfig{AutoTitle: true}, "m", "world")
	current, _ := service.store.GetSession(context.Background(), "tenant", agent.ID, session.ID)
	if current.Title != "Generated title" || len(sessionTitleEvents(t, service, agent.ID, session.ID)) != 1 {
		t.Fatalf("title = %q", current.Title)
	}
	// Normal chats keep a legacy-looking title; an empty answer falls back to the message.
	reply.Store("")
	for title, want := range map[string]string{"ACP · Codex": "ACP · Codex", "New conversation": "hello"} {
		if _, err := service.store.UpdateSession(context.Background(), "tenant", agent.ID, session.ID, map[string]any{"title": title}); err != nil {
			t.Fatal(err)
		}
		current, _ = service.store.GetSession(context.Background(), "tenant", agent.ID, session.ID)
		service.afterTurn(req, agent, current, cloudConfig{AutoTitle: true}, "m", "world")
		if after, _ := service.store.GetSession(context.Background(), "tenant", agent.ID, session.ID); after.Title != want {
			t.Fatalf("title %q became %q, want %q", title, after.Title, want)
		}
	}
}

func TestTidySessionTitle(t *testing.T) {
	for in, want := range map[string]string{
		"「数据库连接池优化方案与性能调优实践总结」":                            "数据库连接池优化方案与性能调",
		"Debugging the Flaky Login Integration Test Suite": "Debugging the Flaky Login",
		"使用 React Server Components 重构首页":                  "使用 React Server Components",
		"Supercalifragilisticexpialidocious":               "Supercalifragilisticexpialid",
		"**Title:** \"Fix login bug!\"\nmore text":         "Fix login bug",
		"# 修复登录问题。":                                        "修复登录问题",
		"`deploy` script fails...":                         "deploy script fails",
		"学习 C#":                                            "学习 C#",
		"🚀 Launch plan ✨":                                  "Launch plan",
		"  \n ":                                            "",
		`""`:                                               "",
		"🎉":                                                "",
	} {
		if got := tidyTitle(in, false); got != want {
			t.Errorf("tidyTitle(%q) = %q, want %q", in, got, want)
		}
	}
	if got := excerptTitle(strings.Repeat("改", 50)); got != strings.Repeat("改", 13)+"…" {
		t.Errorf("CJK excerpt = %q", got)
	}
	if got := finishSessionTitle("🎉", "  hi   there \nmore"); got != "hi there" {
		t.Errorf("fallback = %q", got)
	}
	if got := finishSessionTitle("", " "); got != "New conversation" {
		t.Errorf("default = %q", got)
	}
}

func TestACPTaskSessionTitleFromInstruction(t *testing.T) {
	target := string(raw(map[string]any{"name": "Codex"}))
	for instruction, want := range map[string]string{
		"\n  Review   the diff\nthen report": "Review the diff",
		strings.Repeat("改", 50):              strings.Repeat("改", 13) + "…",
		" \n ":                               "Codex",
	} {
		if got := (acpTask{Instruction: instruction, Target: target}).session().Title; got != want {
			t.Fatalf("instruction %q: title %q, want %q", instruction, got, want)
		}
	}
}

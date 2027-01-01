// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// acpProjectSwitch is persisted in the session origin after a used ACP
// conversation moves to another project. The next start opens a new ACP
// session in the new mount (load/resume are bound to the original cwd), and
// its first prompt carries a bounded transcript excerpt.
type acpProjectSwitch struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Pending bool   `json:"pending"`
}

const (
	acpSwitchTranscriptLimit = 8000
	acpSessionCloseTimeout   = 3 * time.Second
)

var errACPProjectSwitchBusy = errors.New("ACP turn or startup in progress")

func acpProjectSwitchNotice(to string) string {
	if to == "" {
		return "已切换到整个工作区，Agent 在新目录里开始新会话，已附上之前的对话摘录。"
	}
	return "已切换到项目 " + to + "，Agent 在新目录里开始新会话，已附上之前的对话摘录。"
}

// acpProjectFromPatch normalizes the requested project the same way the
// runtime does ("" means no project).
func acpProjectFromPatch(value any) (string, bool) {
	switch v := value.(type) {
	case nil:
		return "", true
	case string:
		project := Session{Project: &v}
		return acpSessionProject(project), true
	}
	return "", false
}

// switchACPProject applies a project change to a used ACP conversation. It
// returns handled=false when the ordinary PATCH path applies (not ACP, an
// unused draft, or no change). The live runtime is detached under the
// manager lock and closed in the background; the next ensure waits for that
// close, so two processes never run in different mounts.
func (h *handler) switchACPProject(ctx context.Context, tenant, agent string, sess Session, requested any) (Session, bool, error) {
	if h.acp == nil || sess.Kind != "acp" || strings.HasPrefix(sess.ID, acpTaskPrefix) {
		return Session{}, false, nil
	}
	to, ok := acpProjectFromPatch(requested)
	from := acpSessionProject(sess)
	if !ok || to == from {
		return Session{}, false, nil
	}
	var runs int64
	if err := h.deps.Gorm.WithContext(ctx).Table("cloud_agent_runs").Where("session_id=?", sess.ID).Count(&runs).Error; err != nil {
		return Session{}, true, err
	}
	if runs == 0 && len(readACPSetup(sess).Projects) == 0 {
		return Session{}, false, nil // unused draft: today's restart-in-place path
	}
	if sess.ActiveRunID != nil {
		return Session{}, true, errACPProjectSwitchBusy
	}
	m := h.acp
	key := tenant + "\x00" + sess.ID
	m.mu.Lock()
	if m.starting[key] != nil {
		m.mu.Unlock()
		return Session{}, true, errACPProjectSwitchBusy
	}
	rt := m.runtimes[key]
	if rt != nil {
		rt.mu.Lock()
		busy := !rt.isClosed() && !rt.quietLocked()
		rt.mu.Unlock()
		if busy {
			m.mu.Unlock()
			return Session{}, true, errACPProjectSwitchBusy
		}
		// New prompts must not reach this adapter: ensure waits for its close.
		rt.projectSwitching.Store(true)
	}
	m.mu.Unlock()
	var project any
	if to != "" {
		project = to
	}
	updated, err := h.store.UpdateSession(ctx, tenant, agent, sess.ID, map[string]any{"project": project})
	if err == nil {
		err = h.markACPProjectSwitch(ctx, tenant, agent, sess.ID, acpProjectSwitch{From: from, To: to, Pending: runs > 0})
	}
	if err != nil {
		if rt != nil {
			rt.projectSwitching.Store(false)
		}
		return Session{}, true, err
	}
	if rt != nil {
		go func() {
			closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), acpSessionCloseTimeout)
			defer cancel()
			rt.closeACPSession(closeCtx)
			if err := rt.close(nil); err != nil {
				slog.Warn("ACP runtime close after project switch unconfirmed", "session", sess.ID, "error", err)
			}
		}()
	}
	_, _ = h.store.AppendEvent(context.WithoutCancel(ctx), tenant, agent, sess.ID, "acp.runtime.updated", nil, map[string]any{
		"runtimeId": "", "sessionId": sess.ID, "state": "closed",
		"projectSwitch": map[string]any{"from": from, "to": to}, "notice": acpProjectSwitchNotice(to),
	})
	if updated, err = h.store.GetSession(ctx, tenant, agent, sess.ID); err != nil {
		return Session{}, true, err
	}
	return updated, true, nil
}

// markACPProjectSwitch records the switch and drops the ACP session ID, so the
// next start uses session/new instead of loading the old cwd's session.
func (h *handler) markACPProjectSwitch(ctx context.Context, tenant, agent, sid string, marker acpProjectSwitch) error {
	sess, err := h.store.GetSession(ctx, tenant, agent, sid)
	if err != nil {
		return err
	}
	origin := map[string]any{}
	_ = json.Unmarshal(sess.Origin, &origin)
	delete(origin, "acpSessionId")
	delete(origin, "acpAdditionalProjects")
	delete(origin, "acpInitialOptions")
	if state, _ := origin["acpRuntimeState"].(map[string]any); state != nil {
		delete(state, "acpSessionId")
		delete(state, "additionalDirectories")
	}
	if marker.Pending {
		origin["acpProjectSwitch"] = marker
	} else {
		delete(origin, "acpProjectSwitch")
	}
	raw, _ := json.Marshal(origin)
	return h.deps.Gorm.WithContext(ctx).Exec(`UPDATE cloud_agent_sessions SET origin_json=? WHERE tenant_id=? AND agent_id=? AND id=?`, string(raw), tenant, agent, sid).Error
}

func acpPendingProjectSwitch(sess Session) *acpProjectSwitch {
	var origin struct {
		Switch *acpProjectSwitch `json:"acpProjectSwitch"`
	}
	if json.Unmarshal(sess.Origin, &origin) != nil || origin.Switch == nil || !origin.Switch.Pending {
		return nil
	}
	return origin.Switch
}

// acpSwitchTranscript is the labeled context block sent with the first prompt
// after a project switch: recent user and assistant text only, newest kept,
// about acpSwitchTranscriptLimit characters. Never sent as a system prompt.
func (h *handler) acpSwitchTranscript(ctx context.Context, sid string, marker acpProjectSwitch) string {
	var rows []struct {
		Type string `gorm:"column:type"`
		Raw  string `gorm:"column:payload_json"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").Select("type,payload_json").
		Where("session_id=? AND type IN ?", sid, []string{"user_message", "assistant_message"}).
		Order("seq DESC").Limit(200).Find(&rows).Error; err != nil || len(rows) == 0 {
		return ""
	}
	lines := []string{}
	used := 0
	for _, row := range rows {
		var payload struct {
			Content string `json:"content"`
		}
		if json.Unmarshal([]byte(row.Raw), &payload) != nil {
			continue
		}
		text := strings.TrimSpace(payload.Content)
		if text == "" {
			continue
		}
		speaker := "User"
		if row.Type == "assistant_message" {
			speaker = "Assistant"
		}
		remaining := acpSwitchTranscriptLimit - used
		if remaining <= 200 {
			break
		}
		if len(text) > remaining {
			text = "…" + text[len(text)-remaining+1:]
			for len(text) > 0 && !utf8RuneStart(text[0]) {
				text = text[1:]
			}
		}
		used += len(text)
		lines = append(lines, speaker+": "+text)
	}
	if len(lines) == 0 {
		return ""
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	where := func(p string) string {
		if p == "" {
			return "the whole workspace"
		}
		return "project " + p + " (" + acpProjectDir(p) + ")"
	}
	return "[Zakura context, not a new request] This conversation was moved from " + where(marker.From) + " to " + where(marker.To) +
		". You are in a new session in the new directory. Excerpt of the earlier conversation (user and assistant messages only):\n\n" +
		strings.Join(lines, "\n\n") + "\n\n[End of excerpt]"
}

// closeACPSession sends session/close when the agent advertises it. Errors
// are ignored: the process is stopped right after.
func (rt *acpLiveRuntime) closeACPSession(ctx context.Context) {
	rt.mu.Lock()
	sessionID, supported := rt.acpSessionID, rt.closeSupported
	rt.mu.Unlock()
	if !supported || sessionID == "" || rt.isClosed() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, acpSessionCloseTimeout)
	defer cancel()
	_ = rt.call(ctx, "session/close", map[string]any{"sessionId": sessionID}, nil)
}

// patchACPProject is the cloud-session PATCH hook for {project} on ACP sessions.
func (h *handler) patchACPProject(ctx context.Context, p httpx.Principal, agent, sid string, requested any) (Session, bool, error) {
	sess, err := h.store.GetSession(ctx, p.TenantID, agent, sid)
	if err != nil {
		return Session{}, false, nil // the ordinary path reports it
	}
	return h.switchACPProject(ctx, p.TenantID, agent, sess, requested)
}

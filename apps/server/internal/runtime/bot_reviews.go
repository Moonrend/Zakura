// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

//go:embed builtin_labels.json
var builtinLabelData []byte
var builtinToolLabels = func() map[string]string {
	var labels map[string]string
	if err := json.Unmarshal(builtinLabelData, &labels); err != nil {
		panic(err)
	}
	return labels
}()

func (h *handler) botReviewScope(r *http.Request) (tenant, agent, session string, err error) {
	actor := principal(r)
	agent = chi.URLParam(r, "id")
	binding, err := h.zakuraAccess(r, agent)
	if err != nil {
		return "", "", "", ErrNotFound
	}
	state, err := h.zakuraSessionStatus(r.Context(), actor, agent, binding)
	if err != nil {
		return "", "", "", err
	}
	session, _ = state["sessionId"].(string)
	return actor.TenantID, agent, session, nil
}
func botReviewView(row models.AgentToolApproval) map[string]any {
	var ai struct {
		Key      string `json:"botGrantKey"`
		Reason   string `json:"reason"`
		Degraded bool   `json:"degraded"`
	}
	_ = json.Unmarshal([]byte(row.AiJSON), &ai)
	reason := map[string]string{"policy_ask": "当前策略要求在执行此操作前征得批准。", "ai_low_confidence": "自动审查无法确定此操作是否符合授权范围。", "ai_deny_escalate": "自动审查建议拒绝此操作，当前策略要求由你决定。", "ai_decision": "自动审查已依据当前策略完成判断。"}[row.Reason]
	if ai.Degraded {
		reason = "自动审查服务不可用，需要人工决定。"
	} else if ai.Reason != "" {
		reason = ai.Reason
	}
	var args any
	_ = json.Unmarshal([]byte(row.ArgsJSON), &args)
	redacted := redactApprovalInput(args)
	details, _ := json.MarshalIndent(redacted, "", "  ")
	section := "详情"
	if fields, ok := redacted.(map[string]any); ok && (row.ToolName == "shell_exec" || row.ToolName == "re_shell_exec" || row.ToolName == "Bash") {
		if command, ok := fields["command"].(string); ok && command != "" && len(fields) == 1 {
			details = []byte(command)
			section = "命令"
		}
	}

	return map[string]any{"id": row.ID, "action": row.ToolName, "actionLabel": builtinToolLabels[strings.TrimPrefix(row.ToolName, "re_")], "detailLabel": section, "reason": reason, "details": string(details), "status": row.Status, "rememberable": ai.Key != "", "remembered": row.AlwaysAllow, "expiresAt": row.ExpiresAt, "createdAt": row.CreatedAt}
}
func (h *handler) botReviews(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	tenant, agent, sid, err := h.botReviewScope(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	out := []map[string]any{}
	if sid != "" {
		var rows []models.AgentToolApproval
		err = h.deps.Gorm.WithContext(r.Context()).Where("tenant_id=? AND agent_id=? AND session_id=? AND reason<>?", tenant, agent, sid, "ai_decision").Order("CASE WHEN status='pending' THEN 0 ELSE 1 END, created_at DESC").Limit(100).Find(&rows).Error
		if err != nil {
			statusErr(w, err)
			return
		}
		for _, row := range rows {
			out = append(out, botReviewView(row))
		}
	}
	httpx.JSON(w, 200, map[string]any{"reviews": out})
}
func (h *handler) answerBotReview(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	tenant, agent, sid, err := h.botReviewScope(r)
	if err != nil || sid == "" {
		statusErr(w, ErrNotFound)
		return
	}
	var body struct {
		Decision string `json:"decision"`
	}
	if httpx.DecodeJSON(r, &body) != nil {
		httpx.Error(w, 400, "Invalid decision")
		return
	}
	id := chi.URLParam(r, "reviewId")
	err = h.deps.Gorm.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var row models.AgentToolApproval
		q := tx.Where("tenant_id=? AND agent_id=? AND session_id=? AND id=?", tenant, agent, sid, id)
		if e := q.Take(&row).Error; e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return e
		}
		decision := body.Decision
		remember := decision == "always"
		if decision == "revoke" && row.AlwaysAllow {
			return tx.Model(&row).Update("always_allow", false).Error
		}
		if remember {
			if botReviewView(row)["rememberable"] != true {
				return ErrConflict
			}
			decision = "approved"
		}
		if decision != "approved" && decision != "denied" {
			return ErrConflict
		}
		return h.store.settleScopedApprovalTx(r.Context(), tx, tenant, agent, sid, id, decision, "user", remember)
	})
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]bool{"ok": true})
}

func (h *handler) botReviewPolicy(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	p := principal(r)
	agent := chi.URLParam(r, "id")
	binding, err := h.zakuraAccess(r, agent)
	if err != nil {
		statusErr(w, ErrNotFound)
		return
	}
	state, err := h.zakuraSessionStatus(r.Context(), p, agent, binding)
	if err != nil {
		statusErr(w, err)
		return
	}
	sid, _ := state["sessionId"].(string)
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if r.Method == http.MethodPut {
		if httpx.DecodeJSON(r, &body) != nil || body.Enabled == nil {
			httpx.Error(w, 400, "enabled required")
			return
		}
		if sid == "" {
			sid, err = h.zakuraBotSession(r.Context(), p, agent, binding)
			if err != nil {
				statusErr(w, err)
				return
			}
		}
	}
	enabled := false
	if sid != "" {
		sess, err := h.store.GetSession(r.Context(), p.TenantID, agent, sid)
		if err != nil {
			statusErr(w, err)
			return
		}
		var origin map[string]any
		if json.Unmarshal(sess.Origin, &origin) != nil || origin["platform"] != "zakurabot" {
			statusErr(w, ErrConflict)
			return
		}
		enabled, _ = origin["botAutoReview"].(bool)
		if body.Enabled != nil && enabled != *body.Enabled {
			enabled = *body.Enabled
			origin["botAutoReview"] = enabled
			res := h.deps.Gorm.WithContext(r.Context()).Table("cloud_agent_sessions").Where("id=? AND tenant_id=? AND agent_id=? AND origin_json=?", sid, p.TenantID, agent, string(sess.Origin)).Update("origin_json", string(rawJSON(origin)))
			if res.Error != nil {
				statusErr(w, res.Error)
				return
			}
			if res.RowsAffected != 1 {
				statusErr(w, ErrConflict)
				return
			}
		}
	}
	httpx.JSON(w, 200, map[string]bool{"enabled": enabled})
}

// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
)

const acpTaskPrefix = "acp-task-"
const acpTaskTimeout = 20 * time.Minute
const maxACPAttempts = 3

type acpTask struct {
	ID             string  `gorm:"column:id"`
	TenantID       string  `gorm:"column:tenant_id"`
	AgentID        string  `gorm:"column:agent_id"`
	UserID         string  `gorm:"column:user_id"`
	ActorSessionID string  `gorm:"column:actor_session_id"`
	ParentID       string  `gorm:"column:parent_id"`
	SourceRun      string  `gorm:"column:source_run"`
	SourceMessage  string  `gorm:"column:source_message"`
	CallID         string  `gorm:"column:call_id"`
	RunID          string  `gorm:"column:run_id"`
	RetryOf        *string `gorm:"column:retry_of"`
	Attempt        int     `gorm:"column:attempt"`
	Instruction    string  `gorm:"column:instruction"`
	Target         string  `gorm:"column:target"`
	Options        string  `gorm:"column:options"`
	Status         string  `gorm:"column:status"`
	Dispatched     int     `gorm:"column:dispatched"`
	Result         string  `gorm:"column:result"`
	Error          string  `gorm:"column:error"`
	WakeRun        *string `gorm:"column:wake_run"`
	CreatedAt      string  `gorm:"column:created_at"`
}

func (t acpTask) session() Session {
	e := t.executor()
	title := excerptTitle(t.Instruction)
	if title == "" {
		title = e.Name
	}
	return Session{ID: t.ID, AgentID: t.AgentID, Kind: "acp", Title: title, Status: "active", Project: optionalString(e.Project), CreatedByUserID: &t.UserID, CreatedAt: parseTime(t.CreatedAt), Origin: raw(map[string]any{
		"platform": "acp-task", "userId": t.UserID, "runtime": "acp", "acpProfileId": e.ProfileID, "acpComputerId": e.ComputerID, "parentSessionId": t.ParentID, "parentRunId": t.SourceRun, "parentToolCallId": t.CallID,
	})}
}

func (t acpTask) retryable() bool {
	return t.Status == "failed" && t.Dispatched == 0 && t.Attempt < maxACPAttempts
}
func (t acpTask) record() map[string]any {
	return map[string]any{
		"taskId": t.ID, "sessionId": t.ParentID, "runId": t.RunID, "toolCallId": t.CallID,
		"sourceRunId": t.SourceRun, "sourceMessageId": t.SourceMessage,
		"executor": t.executor(), "status": t.Status, "result": t.Result, "error": t.Error,
		"attempt": t.Attempt, "retryOf": t.RetryOf, "retryable": t.retryable(),
		"outcomeUnknown": t.Dispatched != 0 && (t.Status == "failed" || t.Status == "cancelled"),
	}
}

type acpTaskCommand struct{ Action, ProfileID, Instruction, TaskID, RetryOf string }

// Only text goes over ACP. No path/attachment/transport overrides or fallback
// to a host directory, even when an adapter uses the same display name.
var acpLocalPath = regexp.MustCompile(`(?i)(?:file://|[a-z]:[/\\]|~[/\\]|\.\.[/\\]|\\\\|(?:^|[^a-z0-9_./-])/[^/])`)

func (h *handler) runACPTask(ctx context.Context, tenant, agent, session, call string, args json.RawMessage) (json.RawMessage, error) {
	parent, base, err := h.authorizeACPTask(ctx, tenant, agent, session)
	if err != nil {
		return nil, err
	}
	var c acpTaskCommand
	d := json.NewDecoder(bytes.NewReader(args))
	d.DisallowUnknownFields()
	if call == "" || !json.Valid(args) || d.Decode(&c) != nil {
		return nil, errors.New("invalid acp_task command")
	}
	p, _ := httpx.PrincipalFrom(ctx)
	db := h.deps.Gorm.WithContext(ctx)
	scope := func() *gorm.DB {
		return db.Table("acp_tasks").Where("tenant_id=? AND agent_id=? AND parent_id=? AND user_id=?", tenant, agent, session, p.UserID)
	}
	load := func(id string) (acpTask, error) {
		var t acpTask
		if id == "" || scope().Where("id=?", id).Take(&t).Error != nil || t.executor().ProjectID != base.ProjectID {
			return t, ErrNotFound
		}
		return t, nil
	}
	reply := func(t acpTask) (json.RawMessage, error) { return builtinJSON(map[string]any{"task": t.record()}) }
	switch c.Action {
	case "status", "cancel":
		t, err := load(c.TaskID)
		if err != nil {
			return nil, err
		}
		if c.Action == "cancel" && t.Status == "running" {
			if _, err = h.service.Cancel(ctx, tenant, agent, t.ID); err != nil && !errors.Is(err, ErrConflict) {
				return nil, err
			}
			t, err = load(t.ID)
			if err != nil {
				return nil, err
			}
		}
		return reply(t)
	case "list", "start", "retry":
	default:
		return nil, errors.New("unknown acp_task action")
	}
	choices, err := h.acpExecutors(ctx, tenant, parent, base)
	if err != nil {
		return nil, err
	}
	if c.Action == "list" {
		return builtinJSON(map[string]any{"executors": choices})
	}
	var target acpExecutor
	for _, e := range choices {
		if e.ProfileID == c.ProfileID {
			target = e
			break
		}
	}
	if target.ProfileID == "" {
		return nil, ErrNotFound
	}
	run := *parent.ActiveRunID
	mu := h.service.sessionLock("acp-dispatch:" + session)
	mu.Lock()
	defer mu.Unlock()
	var prior acpTask
	err = scope().Where("source_run=? AND call_id=?", run, call).Take(&prior).Error
	if err == nil {
		if prior.executor().ProfileID != c.ProfileID || prior.RetryOf == nil && (c.Action != "start" || prior.Instruction != strings.TrimSpace(c.Instruction)) || prior.RetryOf != nil && (c.Action != "retry" || *prior.RetryOf != c.RetryOf) {
			return nil, ErrConflict
		}
		return reply(prior)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	t := acpTask{ID: acpTaskPrefix + h.store.id(), TenantID: tenant, AgentID: agent, ParentID: session, UserID: p.UserID, ActorSessionID: p.SessionID, SourceRun: run, CallID: call, Attempt: 1, Target: string(raw(target)), Status: "running", CreatedAt: runtimeTimeString(h.store.now())}
	var wake acpTask
	err = scope().Where("wake_run=?", run).Take(&wake).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if c.Action == "retry" {
		previous := wake.executor()
		if wake.ID == "" || wake.ID != c.RetryOf || !wake.retryable() || previous.ProjectID != base.ProjectID || previous.SpaceID != target.SpaceID || previous.Generation != target.Generation || previous.NodeID != target.NodeID || c.Instruction != "" {
			return nil, errors.New("only a confirmed pre-dispatch failure may be retried during its continuation")
		}
		t.Instruction = wake.Instruction
		t.SourceMessage = wake.SourceMessage
		t.RetryOf = &wake.ID
		t.Attempt = wake.Attempt + 1
		t.Options = wake.Options
	} else {
		if wake.ID != "" || c.RetryOf != "" {
			return nil, errors.New("cannot start new tasks from an ACP completion")
		}
		t.Instruction = strings.TrimSpace(c.Instruction)
		if t.Instruction == "" || len(t.Instruction) > 32<<10 || strings.ContainsRune(t.Instruction, 0) || acpLocalPath.MatchString(t.Instruction) {
			return nil, errors.New("use a self-contained text instruction with workspace-relative paths only (32 KiB maximum)")
		}
		var payload string
		if err := db.Table("cloud_agent_events").Select("payload_json").Where("session_id=? AND run_id=? AND type='run_start'", session, run).Scan(&payload).Error; err != nil {
			return nil, err
		}
		var start struct {
			ReplyToMessageID string          `json:"replyToMessageId"`
			Options          json.RawMessage `json:"options"`
		}
		if json.Unmarshal([]byte(payload), &start) != nil || start.ReplyToMessageID == "" {
			return nil, ErrConflict
		}
		t.SourceMessage = start.ReplyToMessageID
		t.Options = validJSON(start.Options, "{}")
		var existing acpTask
		err = scope().Where("source_message=? AND instruction=?", t.SourceMessage, t.Instruction).Order("attempt DESC").Take(&existing).Error
		if err == nil {
			return reply(existing)
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}
	runRow, _, err := h.service.Start(ctx, TurnRequest{Tenant: tenant, Agent: agent, Session: t.ID, acpDispatch: &t, Content: "Execute only this task within the assigned workspace. Do not transfer files between devices. Return evidence and any errors to the caller.\n" + t.Instruction, UserID: p.UserID, Options: json.RawMessage(t.Options)})
	if err != nil {
		return nil, err
	}
	t.RunID = runRow.ID
	return reply(t)
}

// Called in the worker run transaction. The task, child, target snapshot and
// parent event are all committed before any adapter is allowed to start.
func (s *Store) insertACPTaskTx(ctx context.Context, tx *gorm.DB, t acpTask, run string) error {
	res := tx.Exec("UPDATE cloud_agent_sessions SET updated_at=updated_at WHERE tenant_id=? AND agent_id=? AND id=? AND active_run_id=? AND status='active' AND COALESCE(project,'')=? AND EXISTS (SELECT 1 FROM cloud_agent_runs src WHERE src.id=? AND src.status='running' AND src.cancel_requested=FALSE)", t.TenantID, t.AgentID, t.ParentID, t.SourceRun, t.executor().Project, t.SourceRun)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrConflict
	}
	t.RunID = run
	// ACP runs on the Space workspace regardless of the user's tool default.
	if err := tx.Table("run_computer_targets").Where("run_id=?", run).Update("computer_id", nullString(t.executor().ComputerID)).Error; err != nil {
		return err
	}
	if err := tx.Table("acp_tasks").Create(&t).Error; err != nil {
		return err
	}
	_, err := s.appendEventTx(ctx, tx, t.ParentID, "acp_task", &t.SourceRun, t.record())
	return err
}

// The terminal run CAS is the only authority for outcomes. Late adapter data
// never reopens the receipt, including after explicit cancellation or restart.
func (s *Store) finishACPTaskTx(ctx context.Context, tx *gorm.DB, id, run, status string, errText *string) error {
	var t acpTask
	err := tx.Table("acp_tasks").Where("id=? AND run_id=? AND status='running'", id, run).Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	t.Status = status
	if status == "completed" {
		var payload string
		if err := tx.Table("cloud_agent_events").Select("payload_json").Where("session_id=? AND run_id=? AND type='assistant_message'", id, run).Order("seq DESC").Limit(1).Scan(&payload).Error; err != nil {
			return err
		}
		var msg struct{ Content string }
		_ = json.Unmarshal([]byte(payload), &msg)
		t.Result = truncateText(msg.Content, 16000)
	} else if errText != nil {
		t.Error = truncateText(*errText, 2000)
	}
	if err := tx.Table("acp_tasks").Where("id=?", id).Updates(map[string]any{"status": t.Status, "result": t.Result, "error": t.Error}).Error; err != nil {
		return err
	}
	_, err = s.appendEventTx(ctx, tx, t.ParentID, "acp_task", &t.SourceRun, t.record())
	return err
}

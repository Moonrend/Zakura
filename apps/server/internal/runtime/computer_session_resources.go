package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

// Session events about the chat's computer selection. They are ordinary
// session events, so every client of the chat sees them, and they let the
// resource check below remember a deletion after the selection was cleared.
const (
	sessionComputerReleasedEvent = "computer.selection_released"
	sessionComputerAckEvent      = "computer.notice_acknowledged"
)

// Stable codes for a chat whose model can no longer be used.
const (
	modelCodeUnavailable      = "model_unavailable"
	modelCodeRouteUnavailable = "model_route_unavailable"
	modelCodeNoRoute          = "model_no_route"
)

type sessionComputerRef struct {
	ComputerID   string `json:"computerId"`
	ComputerName string `json:"computerName"`
}

// sessionComputerProblem describes a chat whose chosen computer is gone or
// cannot be used. Runtime lifecycle states that the user resolves on the
// computer itself (approval, reconciliation, replacement) are reported by the
// runtime routes, not here.
type sessionComputerProblem struct {
	Code string `json:"code"`
	// Reason refines computer_unavailable: node_missing (its device was
	// removed) or adapter_unavailable (the provider is not wired here).
	Reason       string `json:"reason,omitempty"`
	ComputerID   string `json:"computerId"`
	ComputerName string `json:"computerName,omitempty"`
	Provider     string `json:"provider,omitempty"`
	// Selected is true while the chat still points at the computer; false when
	// the server already fell back and only the notice remains.
	Selected bool               `json:"selected"`
	EventSeq int64              `json:"eventSeq,omitempty"`
	Fallback sessionComputerRef `json:"fallback"`
}

type sessionModelRef struct {
	Model        string `json:"model"`
	ModelRouteID string `json:"modelRouteId"`
	Label        string `json:"label"`
	Automatic    bool   `json:"automatic,omitempty"`
}

// sessionModelProblem describes a chat whose model would fail its next turn.
// Source is "session" for the chat's own choice and "default" when the Agent
// or Space default is broken. Fallback is what the server uses after the chat's
// choice is cleared, or nil when that would fail too.
type sessionModelProblem struct {
	Code     string           `json:"code"`
	Reason   string           `json:"reason"`
	Source   string           `json:"source"`
	Model    string           `json:"model,omitempty"`
	RouteID  string           `json:"modelRouteId,omitempty"`
	Label    string           `json:"label"`
	Fallback *sessionModelRef `json:"fallback,omitempty"`
}

type sessionResources struct {
	Computer *sessionComputerProblem `json:"computer"`
	Model    *sessionModelProblem    `json:"model"`
}

func (h *handler) getSessionResources(w http.ResponseWriter, r *http.Request) {
	space, ok := h.sessionComputerScope(w, r)
	if !ok {
		return
	}
	p := principal(r)
	agent, session := chi.URLParam(r, "id"), chi.URLParam(r, "sid")
	computer, err := h.sessionComputerProblem(r.Context(), p.TenantID, space, session)
	if err != nil {
		computerStatusError(w, err)
		return
	}
	model, err := h.sessionModelProblem(r.Context(), p.TenantID, agent, session)
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, 200, sessionResources{Computer: computer, Model: model})
}

// acknowledgeSessionResources clears a deletion notice for every client of the
// chat. It is idempotent and never changes the selection itself.
func (h *handler) acknowledgeSessionResources(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.sessionComputerScope(w, r); !ok {
		return
	}
	var in struct {
		Kind string `json:"kind"`
	}
	if httpx.DecodeJSON(r, &in) != nil || in.Kind != "computer" {
		httpx.Error(w, 400, `kind must be "computer"`)
		return
	}
	if err := h.acknowledgeComputerNotice(r.Context(), chi.URLParam(r, "sid")); err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
}

// announceReleasedComputerSelections tells each chat whose selection a deletion
// cleared. Delivery is best effort: the deletion and the fallback to the server
// computer have already committed and stay correct without the notice.
func (h *handler) announceReleasedComputerSelections(ctx context.Context, deleted computers.Computer, sessions []string) {
	if len(sessions) == 0 {
		return
	}
	fallback := sessionComputerRef{}
	if server, err := h.computerStore().ServerComputer(ctx, deleted.TenantID, deleted.SpaceID); err == nil {
		fallback = sessionComputerRef{ComputerID: server.ID, ComputerName: server.Name}
	}
	payload := map[string]any{
		"reason":       "deleted",
		"computerId":   deleted.ID,
		"computerName": deleted.Name,
		"provider":     deleted.Provider,
		"fallback":     fallback,
	}
	for _, session := range sessions {
		_ = h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			_, err := h.store.appendEventTx(ctx, tx, session, sessionComputerReleasedEvent, nil, payload)
			return err
		})
	}
}

type computerNoticeEvent struct {
	Seq  int64  `gorm:"column:seq"`
	Type string `gorm:"column:type"`
	Raw  string `gorm:"column:payload_json"`
}

// latestComputerNotice returns the newest release or acknowledgement event.
func (h *handler) latestComputerNotice(ctx context.Context, session string) (computerNoticeEvent, bool, error) {
	var row computerNoticeEvent
	err := h.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").Select("seq,type,payload_json").
		Where("session_id=? AND type IN ?", session, []string{sessionComputerReleasedEvent, sessionComputerAckEvent}).
		Order("seq DESC").Limit(1).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row, false, nil
	}
	return row, err == nil, err
}

func (h *handler) acknowledgeComputerNotice(ctx context.Context, session string) error {
	latest, ok, err := h.latestComputerNotice(ctx, session)
	if err != nil || !ok || latest.Type != sessionComputerReleasedEvent {
		return err
	}
	return h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, err := h.store.appendEventTx(ctx, tx, session, sessionComputerAckEvent, nil, map[string]any{"seq": latest.Seq})
		return err
	})
}

func (h *handler) sessionComputerProblem(ctx context.Context, tenant, space, session string) (*sessionComputerProblem, error) {
	s := h.computerStore()
	server, err := h.serverComputerRecord(ctx, tenant, space)
	if err != nil {
		return nil, err
	}
	fallback := sessionComputerRef{ComputerID: server.ID, ComputerName: server.Name}
	if h.isACPConversation(ctx, tenant, session) {
		return nil, nil // always the server computer, whatever was selected before
	}
	selected, err := s.SessionDefault(ctx, tenant, space, session)
	if err != nil {
		return nil, err
	}
	if selected == nil {
		latest, ok, err := h.latestComputerNotice(ctx, session)
		if err != nil || !ok || latest.Type != sessionComputerReleasedEvent {
			return nil, err
		}
		var payload struct {
			Reason       string `json:"reason"`
			ComputerID   string `json:"computerId"`
			ComputerName string `json:"computerName"`
			Provider     string `json:"provider"`
		}
		_ = json.Unmarshal([]byte(latest.Raw), &payload)
		problem := &sessionComputerProblem{Code: computers.CodeDeleted, ComputerID: payload.ComputerID, ComputerName: payload.ComputerName, Provider: payload.Provider, EventSeq: latest.Seq, Fallback: fallback}
		if payload.Reason == "disabled" {
			problem.Code, problem.Reason = computers.CodeUnavailable, "disabled"
		}
		return problem, nil
	}
	c, err := s.Get(ctx, tenant, space, *selected)
	if errors.Is(err, sql.ErrNoRows) {
		return &sessionComputerProblem{Code: computers.CodeDeleted, ComputerID: *selected, Selected: true, Fallback: fallback}, nil
	}
	if err != nil {
		return nil, err
	}
	problem := &sessionComputerProblem{ComputerID: c.ID, ComputerName: c.Name, Provider: string(c.Provider), Selected: true, Fallback: fallback}
	var deleting bool
	if err = h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT deletion_pending FROM computers WHERE tenant_id=? AND space_id=? AND id=?`), tenant, space, c.ID).Scan(&deleting); err != nil {
		return nil, err
	}
	if deleting {
		problem.Code = computers.CodeDeleting
		return problem, nil
	}
	if !c.IsServer() && !computerLifecycleAdapterAvailable(c.Provider) {
		problem.Code, problem.Reason = computers.CodeUnavailable, "adapter_unavailable"
		return problem, nil
	}
	if c.RuntimeNodeID != "" && !c.IsServer() {
		var node int64
		if err = h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Where("id=?", c.RuntimeNodeID).Count(&node).Error; err != nil {
			return nil, err
		}
		if node == 0 {
			problem.Code, problem.Reason = computers.CodeUnavailable, "node_missing"
			return problem, nil
		}
	}
	return nil, nil
}

// sessionModelProblem mirrors Service.turnModel and Gateway.resolveCandidates
// so the composer can warn before the user sends a turn that would fail.
func (h *handler) sessionModelProblem(ctx context.Context, tenant, agentID, session string) (*sessionModelProblem, error) {
	sess, err := h.store.GetSession(ctx, tenant, agentID, session)
	if err != nil {
		return nil, err
	}
	if sess.Kind == "acp" || strings.HasPrefix(sess.ID, acpTaskPrefix) {
		return nil, nil
	}
	agent, err := h.store.GetAgent(ctx, tenant, agentID)
	if err != nil {
		return nil, err
	}
	space, err := h.store.GetSpace(ctx, tenant, agent.SpaceID)
	if err != nil {
		return nil, err
	}
	routes, err := h.store.ListRoutes(ctx, tenant, "chat")
	if err != nil {
		return nil, err
	}
	upstreams := map[string]bool{}
	ready := func(route ModelRoute) bool {
		if route.Status != "ready" {
			return false
		}
		ok, seen := upstreams[route.UpstreamID]
		if !seen {
			upstream, err := h.store.GetUpstream(ctx, tenant, route.UpstreamID)
			ok = err == nil && upstream.Status == "ready"
			upstreams[route.UpstreamID] = ok
		}
		return ok
	}
	cloud, base := parseCloudConfig(agent.Config), parseCloudConfig(space.Config)
	defaults := sessionModelRef{Model: base.Model, ModelRouteID: base.ModelRouteID}
	if cloud.ModelRouteID != "" || cloud.Model != "" {
		defaults = sessionModelRef{Model: cloud.Model, ModelRouteID: cloud.ModelRouteID}
	}
	choice, source := defaults, "default"
	if sess.Model != nil && *sess.Model != "" {
		choice, source = sessionModelRef{Model: *sess.Model}, "session"
	}
	if sess.ModelRouteID != nil && *sess.ModelRouteID != "" {
		choice.ModelRouteID, source = *sess.ModelRouteID, "session"
	}
	problem := modelChoiceProblem(routes, ready, choice)
	if problem == nil {
		return nil, nil
	}
	problem.Source = source
	if source == "session" {
		if modelChoiceProblem(routes, ready, defaults) == nil {
			fallback := defaults
			fallback.Label = modelChoiceLabel(routes, defaults)
			fallback.Automatic = defaults.Model == "" && defaults.ModelRouteID == ""
			problem.Fallback = &fallback
		}
	}
	return problem, nil
}

// modelChoiceProblem reports why a model choice cannot serve a chat turn, or
// nil when it can.
func modelChoiceProblem(routes []ModelRoute, ready func(ModelRoute) bool, choice sessionModelRef) *sessionModelProblem {
	label := modelChoiceLabel(routes, choice)
	if choice.ModelRouteID != "" {
		for _, route := range routes {
			if route.ID != choice.ModelRouteID {
				continue
			}
			if ready(route) {
				return nil
			}
			reason := "route_disabled"
			if route.Status == "ready" {
				reason = "upstream_disabled"
			}
			return &sessionModelProblem{Code: modelCodeRouteUnavailable, Reason: reason, Model: choice.Model, RouteID: choice.ModelRouteID, Label: label}
		}
		return &sessionModelProblem{Code: modelCodeRouteUnavailable, Reason: "route_deleted", Model: choice.Model, RouteID: choice.ModelRouteID, Label: label}
	}
	if choice.Model == "" {
		for _, route := range routes {
			if ready(route) {
				return nil
			}
		}
		return &sessionModelProblem{Code: modelCodeNoRoute, Reason: "no_route", Label: label}
	}
	known := false
	for _, name := range []string{choice.Model, catalogBaseID(choice.Model)} {
		if name == "" {
			continue
		}
		for _, route := range routes {
			if route.Model == name || route.Slug == name || (route.Alias != nil && *route.Alias == name) {
				known = true
				if ready(route) {
					return nil
				}
			}
		}
		if !strings.Contains(choice.Model, "/") {
			break
		}
	}
	reason := "model_removed"
	if known {
		reason = "model_disabled"
	}
	return &sessionModelProblem{Code: modelCodeUnavailable, Reason: reason, Model: choice.Model, Label: label}
}

// modelChoiceLabel prefers the model name the composer shows; a bare route
// falls back to its configured name. Empty means automatic routing.
func modelChoiceLabel(routes []ModelRoute, choice sessionModelRef) string {
	if choice.Model != "" || choice.ModelRouteID == "" {
		return choice.Model
	}
	for _, route := range routes {
		if route.ID == choice.ModelRouteID {
			return route.Name
		}
	}
	return ""
}

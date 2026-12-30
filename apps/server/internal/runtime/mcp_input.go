// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// Multi round-trip requests (SEP-2322) and elicitation, as an MCP client.
// https://modelcontextprotocol.io/specification/2026-07-28/basic/patterns/mrtr

const (
	mcpMaxInputRounds      = 8
	mcpMaxInputRequests    = 8
	mcpInputDeadline       = 15 * time.Minute
	mcpElicitationDeadline = 10 * time.Minute
	mcpMaxLogEventsPerCall = 20
)

// mcpElicitation is one elicitation/create request from an upstream server.
type mcpElicitation struct {
	Mode    string // "form" or "url"
	Message string
	Schema  map[string]any // form mode
	URL     string         // url mode, validated https
	Raw     json.RawMessage
}

// mcpInputBroker reaches the user who can answer an upstream's questions. The
// gateway relay (a downstream MCP client session) and an interactive Agent
// run each provide one; absence means nobody can answer.
type mcpInputBroker interface {
	// elicitModes reports the elicitation modes this broker can present now
	// (nil when no user can answer).
	elicitModes(ctx context.Context) (form, url bool)
	elicit(ctx context.Context, inst mcpInstance, req mcpElicitation) (json.RawMessage, error)
	// progress and log are best effort and must not block.
	progress(ctx context.Context, message string)
	log(ctx context.Context, inst mcpInstance, level, logger string, data json.RawMessage)
}

type mcpBrokerKey struct{}

func withMCPInputBroker(ctx context.Context, b mcpInputBroker) context.Context {
	return context.WithValue(ctx, mcpBrokerKey{}, b)
}

// mcpBrokerFrom picks who answers: the ACP conversation of an ACP caller, the
// downstream modern MCP client (pass-through), the gateway relay (a legacy
// downstream session), then the run that dispatched the tool.
func (h *handler) mcpBrokerFrom(ctx context.Context) mcpInputBroker {
	// An ACP agent's call is answered in its ACP conversation, not by the
	// adapter's MCP client.
	if caller, ok := acpMCPCallerFrom(ctx); ok {
		return &mcpACPBroker{h: h, c: caller}
	}
	if pass, ok := ctx.Value(mcpPassthroughKey{}).(*mcpPassthrough); ok {
		return pass
	}
	if relay, _ := ctx.Value(mcpRelayKey{}).(*mcpCallRelay); relay != nil {
		return &mcpRelayBroker{relay: relay}
	}
	b, _ := ctx.Value(mcpBrokerKey{}).(mcpInputBroker)
	return b
}

// mcpElicitationCapability is the per-request capability for what the broker
// can present right now.
func mcpElicitationCapability(ctx context.Context, b mcpInputBroker) map[string]any {
	if b == nil {
		return nil
	}
	form, urlMode := b.elicitModes(ctx)
	if !form && !urlMode {
		return nil
	}
	out := map[string]any{}
	if form {
		out["form"] = map[string]any{}
	}
	if urlMode {
		out["url"] = map[string]any{}
	}
	return out
}

var mcpElicitPropertyTypes = map[string]bool{"string": true, "number": true, "integer": true, "boolean": true, "array": true}

// mcpValidFormSchema checks the restricted flat schema form elicitation allows.
func mcpValidFormSchema(schema map[string]any) bool {
	if schema == nil {
		return false
	}
	if t, ok := schema["type"].(string); ok && t != "object" {
		return false
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		_, has := schema["properties"]
		return !has
	}
	if len(props) > 64 {
		return false
	}
	for _, raw := range props {
		prop, ok := raw.(map[string]any)
		if !ok {
			return false
		}
		t, _ := prop["type"].(string)
		if !mcpElicitPropertyTypes[t] {
			return false
		}
		if t == "array" {
			items, _ := prop["items"].(map[string]any)
			if items == nil || (items["enum"] == nil && items["anyOf"] == nil) {
				return false
			}
		}
	}
	return true
}

// mcpParseElicitation validates an elicitation/create request. ok=false means
// the request is unusable and is answered with a decline.
func mcpParseElicitation(raw json.RawMessage) (mcpElicitation, bool) {
	var p struct {
		Mode            string         `json:"mode"`
		Message         string         `json:"message"`
		RequestedSchema map[string]any `json:"requestedSchema"`
		URL             string         `json:"url"`
	}
	if json.Unmarshal(raw, &p) != nil || strings.TrimSpace(p.Message) == "" || len(p.Message) > 4000 {
		return mcpElicitation{}, false
	}
	out := mcpElicitation{Mode: p.Mode, Message: p.Message, Raw: raw}
	switch p.Mode {
	case "", "form":
		out.Mode = "form"
		if !mcpValidFormSchema(p.RequestedSchema) {
			return out, false
		}
		out.Schema = p.RequestedSchema
	case "url":
		u, ok := mcpSafeElicitationURL(p.URL)
		if !ok {
			return out, false
		}
		out.URL = u.String()
	default:
		return out, false
	}
	return out, true
}

// mcpValidateElicitContent checks a user's form answer against the schema.
func mcpValidateElicitContent(schema map[string]any, content map[string]any) error {
	props, _ := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]any)
	for _, r := range required {
		name, _ := r.(string)
		if _, ok := content[name]; !ok {
			return fmt.Errorf("%s is required", name)
		}
	}
	for key, value := range content {
		raw, ok := props[key].(map[string]any)
		if !ok {
			return fmt.Errorf("unknown field %s", key)
		}
		switch raw["type"] {
		case "string":
			s, ok := value.(string)
			if !ok || len(s) > 16<<10 {
				return fmt.Errorf("%s must be a string", key)
			}
			if enum, ok := raw["enum"].([]any); ok && !mcpEnumContains(enum, s) {
				return fmt.Errorf("%s is not an allowed value", key)
			}
			if one, ok := raw["oneOf"].([]any); ok && !mcpConstContains(one, s) {
				return fmt.Errorf("%s is not an allowed value", key)
			}
		case "number":
			if _, ok := value.(float64); !ok {
				return fmt.Errorf("%s must be a number", key)
			}
		case "integer":
			f, ok := value.(float64)
			if !ok || f != float64(int64(f)) {
				return fmt.Errorf("%s must be an integer", key)
			}
		case "boolean":
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("%s must be a boolean", key)
			}
		case "array":
			list, ok := value.([]any)
			if !ok || len(list) > 256 {
				return fmt.Errorf("%s must be a list", key)
			}
			items, _ := raw["items"].(map[string]any)
			for _, item := range list {
				s, ok := item.(string)
				if !ok {
					return fmt.Errorf("%s must be a list of strings", key)
				}
				if enum, ok := items["enum"].([]any); ok && !mcpEnumContains(enum, s) {
					return fmt.Errorf("%s has a value that is not allowed", key)
				}
				if options, ok := items["anyOf"].([]any); ok && !mcpConstContains(options, s) {
					return fmt.Errorf("%s has a value that is not allowed", key)
				}
			}
		}
	}
	return nil
}

func mcpEnumContains(enum []any, s string) bool {
	for _, v := range enum {
		if v == s {
			return true
		}
	}
	return false
}

func mcpConstContains(options []any, s string) bool {
	for _, raw := range options {
		if option, _ := raw.(map[string]any); option != nil && option["const"] == s {
			return true
		}
	}
	return false
}

var (
	mcpDeclineResult = json.RawMessage(`{"action":"decline"}`)
	mcpCancelResult  = json.RawMessage(`{"action":"cancel"}`)
)

// mcpFulfilInput answers one round of inputRequests. Requests that need a
// user fail before anything is answered when nobody can answer, so an
// unattended run has no partial effects.
func (h *handler) mcpFulfilInput(ctx context.Context, inst mcpInstance, broker mcpInputBroker, requests map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	if len(requests) > mcpMaxInputRequests {
		return nil, mcpCoded(mcpCodeInputInvalid, fmt.Sprintf("upstream asked for %d inputs at once (limit %d)", len(requests), mcpMaxInputRequests))
	}
	type pending struct {
		key, method string
		params      json.RawMessage
	}
	keys := make([]string, 0, len(requests))
	for key := range requests {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := make([]pending, 0, len(keys))
	needsUser := false
	for _, key := range keys {
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(requests[key], &req) != nil {
			return nil, mcpCoded(mcpCodeInputInvalid, "malformed input request "+key)
		}
		switch req.Method {
		case "elicitation/create":
			needsUser = true
		case "roots/list":
		case "sampling/createMessage":
			return nil, mcpCoded(mcpCodeSamplingUnsupported, "upstream requested sampling, which Zakura declines (deprecated in MCP 2026-07-28)")
		default:
			return nil, mcpCoded(mcpCodeInputInvalid, fmt.Sprintf("unsupported input request %q", req.Method))
		}
		items = append(items, pending{key, req.Method, req.Params})
	}
	if needsUser {
		if form, urlMode := mcpBrokerModes(ctx, broker); !form && !urlMode {
			return nil, mcpCoded(mcpCodeInputUnavailable, "the MCP server needs user input, but this run has no user who can answer")
		}
	}
	out := make(map[string]json.RawMessage, len(items))
	for _, item := range items {
		if item.method == "roots/list" {
			// Roots are deprecated; Zakura exposes none.
			out[item.key] = json.RawMessage(`{"roots":[]}`)
			continue
		}
		elicitation, ok := mcpParseElicitation(item.params)
		form, urlMode := mcpBrokerModes(ctx, broker)
		if !ok || elicitation.Mode == "form" && !form || elicitation.Mode == "url" && !urlMode {
			out[item.key] = mcpDeclineResult
			continue
		}
		answer, err := broker.elicit(ctx, inst, elicitation)
		if err != nil {
			return nil, err
		}
		out[item.key] = answer
	}
	return out, nil
}

func mcpBrokerModes(ctx context.Context, b mcpInputBroker) (bool, bool) {
	if b == nil {
		return false, false
	}
	return b.elicitModes(ctx)
}

// mcpResultType reads the top-level resultType without decoding the whole
// result in the common case.
func mcpResultType(raw json.RawMessage) string {
	// Only input_required and task need work; their values appear unescaped
	// only as JSON string tokens, so a miss on both is a complete result.
	if !bytes.Contains(raw, []byte(`"resultType"`)) || !bytes.Contains(raw, []byte(`"input_required"`)) && !bytes.Contains(raw, []byte(`"task"`)) {
		return ""
	}
	var shape struct {
		ResultType string `json:"resultType"`
	}
	_ = json.Unmarshal(raw, &shape)
	return shape.ResultType
}

func mcpInputCapable(method string) bool {
	return method == "tools/call" || method == "prompts/get" || method == "resources/read"
}

// mcpResolveResult completes a result: it answers input_required rounds and
// awaits task handles. Results without resultType are complete.
func (h *handler) mcpResolveResult(ctx context.Context, inst mcpInstance, method string, params any, result json.RawMessage) (json.RawMessage, error) {
	kind := mcpResultType(result)
	if kind == "" || kind == "complete" {
		return result, nil
	}
	if !mcpInputCapable(method) {
		return nil, fmt.Errorf("unsupported MCP resultType %q for %s", kind, method)
	}
	broker := h.mcpBrokerFrom(ctx)
	deadline := time.Now().Add(mcpInputDeadline)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	for round := 0; ; round++ {
		switch kind {
		case "", "complete":
			return result, nil
		case "task":
			if method != "tools/call" {
				return nil, fmt.Errorf("unsupported MCP task result for %s", method)
			}
			return h.mcpAwaitTask(ctx, inst, broker, result)
		case "input_required":
		default:
			return nil, fmt.Errorf("unsupported MCP resultType %q", kind)
		}
		if round >= mcpMaxInputRounds {
			return nil, mcpCoded(mcpCodeInputRoundLimit, fmt.Sprintf("the MCP server still needed input after %d rounds", mcpMaxInputRounds))
		}
		var ir struct {
			InputRequests map[string]json.RawMessage `json:"inputRequests"`
			RequestState  *string                    `json:"requestState"`
		}
		if json.Unmarshal(result, &ir) != nil || len(ir.InputRequests) == 0 && ir.RequestState == nil {
			return nil, mcpCoded(mcpCodeInputInvalid, "input_required result carries neither inputRequests nor requestState")
		}
		if pass, ok := broker.(*mcpPassthrough); ok {
			// The downstream client answers and retries; see mcp_passthrough.go.
			return nil, pass.passInput(inst, method, params, ir.InputRequests, ir.RequestState)
		}
		responses, err := h.mcpFulfilInput(ctx, inst, broker, ir.InputRequests)
		if err != nil {
			return nil, mcpInputContextError(ctx, err)
		}
		// The retry is a new request (new JSON-RPC id) with the original params.
		retry := mcpParamsMap(params)
		delete(retry, "inputResponses")
		delete(retry, "requestState")
		if len(responses) > 0 {
			retry["inputResponses"] = responses
		}
		if ir.RequestState != nil {
			retry["requestState"] = *ir.RequestState
		}
		result, err = h.mcpRPCAuthed(ctx, inst, method, retry)
		if err != nil {
			return nil, mcpInputContextError(ctx, err)
		}
		kind = mcpResultType(result)
	}
}

func mcpInputContextError(ctx context.Context, err error) error {
	if ctx.Err() == context.DeadlineExceeded && mcpErrorCode(err) == "" {
		return &mcpCodedError{Code: mcpCodeInputTimeout, Message: "the MCP input exchange timed out", Err: err}
	}
	return err
}

// --- Gateway relay broker -------------------------------------------------

type mcpRelayBroker struct{ relay *mcpCallRelay }

func (b *mcpRelayBroker) elicitModes(context.Context) (bool, bool) {
	r := b.relay
	r.h.mcpMu.Lock()
	sess, ok := r.h.mcpSessions[r.session]
	r.h.mcpMu.Unlock()
	if !ok || sess.Owner != r.owner {
		return false, false
	}
	return sess.Elicit, sess.Elicit && sess.ElicitURL
}

func (b *mcpRelayBroker) elicit(ctx context.Context, _ mcpInstance, req mcpElicitation) (json.RawMessage, error) {
	params := req.Raw
	if req.Mode == "url" {
		// Downstream clients on 2025-11-25 correlate URL elicitations by id.
		var p map[string]any
		_ = json.Unmarshal(req.Raw, &p)
		p["url"], p["elicitationId"] = req.URL, b.relay.h.store.id()
		params, _ = json.Marshal(p)
	}
	answer, err := b.relay.ask(ctx, params)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return mcpCancelResult, nil
	}
	return answer, nil
}

func (b *mcpRelayBroker) progress(_ context.Context, message string) {
	r := b.relay
	if r.progress == nil {
		return
	}
	n := atomic.AddInt64(&r.progressCount, 1)
	_ = r.emit(rpcEnvelope{JSONRPC: "2.0", Method: "notifications/progress", Params: map[string]any{"progressToken": r.progress, "progress": n, "message": message}})
}

func (b *mcpRelayBroker) log(context.Context, mcpInstance, string, string, json.RawMessage) {}

// --- Interactive Agent run broker -----------------------------------------

// mcpRunBroker belongs to one tool call of an Agent run. Form and URL
// elicitations become elicitation_request events in the run's session; the
// chat (or ZakuraBot) answers through resolveMCPElicitation.
type mcpRunBroker struct {
	h                                   *handler
	tenant, agent, session, run, callID string
	logs                                atomic.Int32
	mu                                  sync.Mutex
	lastProgress                        string
}

func (h *handler) withMCPRunBroker(ctx context.Context, tenant, agent, session, toolCallID string) context.Context {
	run, _ := ctx.Value(computerRunKey{}).(string)
	if session == "" || run == "" {
		return ctx
	}
	return withMCPInputBroker(ctx, &mcpRunBroker{h: h, tenant: tenant, agent: agent, session: session, run: run, callID: toolCallID})
}

// Interactivity is a property of the run; look it up once per run.
var mcpInteractiveRuns struct {
	sync.Mutex
	m map[string]bool
}

func (b *mcpRunBroker) interactive(ctx context.Context) bool {
	if _, bypass := ctx.Value(automationApprovalBypassKey{}).(automationApprovalBypass); bypass {
		return false
	}
	key := fmt.Sprintf("%p\x00%s\x00%s\x00%s", b.h.store, b.tenant, b.session, b.run)
	mcpInteractiveRuns.Lock()
	v, ok := mcpInteractiveRuns.m[key]
	mcpInteractiveRuns.Unlock()
	if ok {
		return v
	}
	sess, err := b.h.store.GetSession(ctx, b.tenant, b.agent, b.session)
	v = err == nil && sess.CreatedByUserID != nil && acpTaskCaller(sess)
	if err != nil {
		return false
	}
	mcpInteractiveRuns.Lock()
	if mcpInteractiveRuns.m == nil || len(mcpInteractiveRuns.m) > 4096 {
		mcpInteractiveRuns.m = map[string]bool{}
	}
	mcpInteractiveRuns.m[key] = v
	mcpInteractiveRuns.Unlock()
	return v
}

func (b *mcpRunBroker) elicitModes(ctx context.Context) (bool, bool) {
	ok := b.interactive(ctx)
	return ok, ok
}

type mcpElicitAnswer struct {
	Action  string
	Content map[string]any
}

type mcpPendingElicitation struct {
	tenant, agent, session string
	mode                   string
	schema                 map[string]any
	answer                 chan mcpElicitAnswer
	done                   atomic.Bool
}

var mcpPendingElicitations sync.Map // requestId -> *mcpPendingElicitation

func (b *mcpRunBroker) elicit(ctx context.Context, inst mcpInstance, req mcpElicitation) (json.RawMessage, error) {
	run := b.run
	return b.h.mcpSessionElicit(ctx, mcpSessionTarget{tenant: b.tenant, agent: b.agent, session: b.session, run: &run, callID: b.callID}, inst, req)
}

// mcpSessionTarget is where an elicitation is shown and answered.
type mcpSessionTarget struct {
	tenant, agent, session string
	run                    *string // nil: run-less (shown at the end of the conversation)
	callID                 string
	// closed ends the wait when the conversation's runtime goes away; check
	// revalidates the user before an answer is used. Both are optional.
	closed <-chan struct{}
	check  func(context.Context) error
}

var errMCPElicitationClosed = errors.New("the conversation closed before the MCP request was answered")

// mcpSessionElicit shows an elicitation_request (source "mcp") in a session
// and waits for resolveMCPElicitation, a timeout, cancellation, or closure.
func (h *handler) mcpSessionElicit(ctx context.Context, target mcpSessionTarget, inst mcpInstance, req mcpElicitation) (json.RawMessage, error) {
	if target.check != nil {
		if err := target.check(ctx); err != nil {
			return nil, err
		}
	}
	id := "mcpel_" + h.store.id()
	pending := &mcpPendingElicitation{tenant: target.tenant, agent: target.agent, session: target.session, mode: req.Mode, schema: req.Schema, answer: make(chan mcpElicitAnswer, 1)}
	mcpPendingElicitations.Store(id, pending)
	defer mcpPendingElicitations.Delete(id)
	timeout := mcpElicitationDeadline
	if d, ok := ctx.Deadline(); ok && time.Until(d) < timeout {
		timeout = time.Until(d)
	}
	expires := time.Now().Add(timeout)
	payload := map[string]any{"requestId": id, "source": "mcp", "server": inst.Name, "serverId": inst.ID, "mode": req.Mode, "message": req.Message, "title": req.Message, "expiresAt": expires.UTC().Format(time.RFC3339)}
	if target.callID != "" {
		payload["toolCallId"] = target.callID
	}
	if req.Mode == "url" {
		u, _ := url.Parse(req.URL)
		payload["url"], payload["urlHost"] = req.URL, u.Hostname()
	} else {
		payload["requestedSchema"] = req.Schema
	}
	if _, err := h.store.AppendEvent(ctx, target.tenant, target.agent, target.session, "elicitation_request", target.run, payload); err != nil {
		return nil, err
	}
	settle := func(fields map[string]any) {
		if !pending.done.CompareAndSwap(false, true) {
			return
		}
		fields["requestId"] = id
		fields["source"] = "mcp"
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_, _ = h.store.AppendEvent(settleCtx, target.tenant, target.agent, target.session, "elicitation_resolved", target.run, fields)
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case answer := <-pending.answer:
		if target.check != nil && answer.Action == "accept" {
			if err := target.check(ctx); err != nil {
				return nil, err
			}
		}
		result := map[string]any{"action": answer.Action}
		if answer.Action == "accept" && req.Mode == "form" {
			if answer.Content == nil {
				answer.Content = map[string]any{}
			}
			result["content"] = answer.Content
		}
		return json.Marshal(result)
	case <-timer.C:
		settle(map[string]any{"action": "cancel", "cancelled": true, "reason": "timeout"})
		return mcpCancelResult, nil
	case <-target.closed:
		settle(map[string]any{"action": "cancel", "cancelled": true, "reason": "closed"})
		return nil, errMCPElicitationClosed
	case <-ctx.Done():
		settle(map[string]any{"action": "cancel", "cancelled": true, "reason": "cancelled"})
		return nil, ctx.Err()
	}
}

func (b *mcpRunBroker) progress(ctx context.Context, message string) {
	b.mu.Lock()
	same := message == b.lastProgress
	b.lastProgress = message
	b.mu.Unlock()
	if same || message == "" {
		return
	}
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_, _ = b.h.store.AppendEvent(settle, b.tenant, b.agent, b.session, "tool_call_progress", &b.run, map[string]any{"toolCallId": b.callID, "message": gwTruncate(message, 500)})
}

var mcpLogLevels = map[string]int{"debug": 0, "info": 1, "notice": 2, "warning": 3, "error": 4, "critical": 5, "alert": 6, "emergency": 7}

// mcpRunLogLevel is what interactive runs request: run_log shows warnings and
// worse; nothing is requested where logs would be discarded.
const mcpRunLogLevel = "warning"

func (b *mcpRunBroker) log(ctx context.Context, inst mcpInstance, level, logger string, data json.RawMessage) {
	if _, ok := mcpLogLevels[level]; !ok || mcpLogLevels[level] < mcpLogLevels[mcpRunLogLevel] {
		return
	}
	if b.logs.Add(1) > mcpMaxLogEventsPerCall {
		return
	}
	message := string(data)
	var text string
	if json.Unmarshal(data, &text) == nil {
		message = text
	}
	if !utf8.ValidString(message) {
		message = strings.ToValidUTF8(message, "?")
	}
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_, _ = b.h.store.AppendEvent(settle, b.tenant, b.agent, b.session, "run_log", &b.run, map[string]any{"level": mcpRunLogEventLevel(level), "message": gwTruncate(message, 2000), "data": map[string]any{"source": "mcp", "server": inst.Name, "toolCallId": b.callID, "logger": gwTruncate(logger, 200), "mcpLevel": level}})
}

func mcpRunLogEventLevel(level string) string {
	if mcpLogLevels[level] >= mcpLogLevels["error"] {
		return "error"
	}
	return "warn"
}

// resolveMCPElicitation delivers a user's answer to a pending elicitation of
// the given session. It fails when the request is unknown, belongs to another
// session, or has already been answered.
func (h *handler) resolveMCPElicitation(ctx context.Context, tenant, agent, session, requestID, action string, content map[string]any) error {
	value, ok := mcpPendingElicitations.Load(requestID)
	if !ok {
		return ErrConflict
	}
	pending := value.(*mcpPendingElicitation)
	if pending.tenant != tenant || pending.agent != agent || pending.session != session {
		return ErrConflict
	}
	switch action {
	case "accept":
		if pending.mode == "form" {
			if content == nil {
				content = map[string]any{}
			}
			if err := mcpValidateElicitContent(pending.schema, content); err != nil {
				return err
			}
		} else {
			content = nil
		}
	case "decline", "cancel":
		content = nil
	default:
		return fmt.Errorf("invalid elicitation action %q", action)
	}
	if !pending.done.CompareAndSwap(false, true) {
		return ErrConflict
	}
	pending.answer <- mcpElicitAnswer{Action: action, Content: content}
	_, _ = h.store.AppendEvent(ctx, tenant, agent, session, "elicitation_resolved", nil, map[string]any{"requestId": requestID, "source": "mcp", "action": action, "cancelled": action != "accept"})
	return nil
}

const (
	mcpMetaLogLevel = "io.modelcontextprotocol/logLevel"
	mcpUIExtension  = "io.modelcontextprotocol/ui"
	mcpAppMimeType  = "text/html;profile=mcp-app"
)

var (
	mcpUIExtensionSettings    = map[string]any{"mimeTypes": []string{mcpAppMimeType}}
	mcpTasksExtensionSettings = map[string]any{}
)

// mcpRequestCapabilities builds the client capabilities for one request:
// legacy for an initialize handshake, modern for per-request _meta. They
// reflect what this call can actually do: elicitation only when a user can
// answer, MCP Apps only outside the gateway (Zakura renders them itself),
// Tasks on tools/call, and a log level only where logs reach the run log.
func mcpRequestCapabilities(ctx context.Context, broker mcpInputBroker, gateway bool, method string) (legacy map[string]any, modernCaps any, logLevel string) {
	if broker == nil {
		// The common case shares prebuilt, never-mutated maps.
		return mcpStaticCaps(gateway, method == "tools/call")
	}
	legacy, modern := map[string]any{}, map[string]any{}
	if elicitation := mcpElicitationCapability(ctx, broker); elicitation != nil {
		modern["elicitation"] = elicitation
		if _, form := elicitation["form"]; form {
			legacy["elicitation"] = map[string]any{}
		}
	}
	extensions := map[string]any{}
	if !gateway {
		extensions[mcpUIExtension] = mcpUIExtensionSettings
		legacy["extensions"] = map[string]any{mcpUIExtension: mcpUIExtensionSettings}
	}
	if method == "tools/call" {
		extensions[mcpTasksExtension] = mcpTasksExtensionSettings
	}
	if len(extensions) > 0 {
		modern["extensions"] = extensions
	}
	if run, ok := broker.(*mcpRunBroker); ok && mcpInputCapable(method) && run.interactive(ctx) {
		logLevel = mcpRunLogLevel
	}
	return legacy, modern, logLevel
}

// resolveMCPElicitationHTTP answers an MCP elicitation_request of a chat run:
// {requestId, action: accept|decline|cancel, content}. Only a user session
// that can see the session may answer.
func (h *handler) resolveMCPElicitationHTTP(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.APIKey || p.IsResourceBound() {
		httpx.Error(w, http.StatusForbidden, "answering MCP requests requires a user session")
		return
	}
	agent, session := chi.URLParam(r, "id"), chi.URLParam(r, "sid")
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, "", agent); err != nil {
		statusErr(w, err)
		return
	}
	sess, err := h.store.GetSession(r.Context(), p.TenantID, agent, session)
	if err != nil {
		statusErr(w, err)
		return
	}
	if !canAccessSession(p, string(sess.Origin)) {
		statusErr(w, ErrNotFound)
		return
	}
	var b struct {
		RequestID string         `json:"requestId"`
		Action    string         `json:"action"`
		Content   map[string]any `json:"content"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.RequestID == "" {
		httpx.Error(w, http.StatusBadRequest, "requestId required")
		return
	}
	if err := h.resolveMCPElicitation(r.Context(), p.TenantID, agent, session, b.RequestID, b.Action, b.Content); err != nil {
		if errors.Is(err, ErrConflict) {
			httpx.Error(w, http.StatusConflict, "request is missing, expired, or already answered")
			return
		}
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true})
}

var mcpStaticCapSets = func() (out [2][2]struct {
	legacy map[string]any
	modern json.RawMessage
}) {
	for g := 0; g < 2; g++ {
		for t := 0; t < 2; t++ {
			legacy, modern := map[string]any{}, map[string]any{}
			extensions := map[string]any{}
			if g == 0 {
				extensions[mcpUIExtension] = mcpUIExtensionSettings
				legacy["extensions"] = map[string]any{mcpUIExtension: mcpUIExtensionSettings}
			}
			if t == 1 {
				extensions[mcpTasksExtension] = mcpTasksExtensionSettings
			}
			if len(extensions) > 0 {
				modern["extensions"] = extensions
			}
			encoded, _ := json.Marshal(modern)
			out[g][t].legacy, out[g][t].modern = legacy, encoded
		}
	}
	return out
}()

func mcpStaticCaps(gateway, toolsCall bool) (map[string]any, any, string) {
	g, t := 0, 0
	if gateway {
		g = 1
	}
	if toolsCall {
		t = 1
	}
	set := mcpStaticCapSets[g][t]
	return set.legacy, set.modern, ""
}

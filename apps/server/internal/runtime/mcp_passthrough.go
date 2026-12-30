// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// Multi round-trip pass-through for modern (2026-07-28) clients of Zakura's
// /mcp: an upstream input_required result is returned to the downstream
// client with Zakura's own requestState, an HMAC-authenticated envelope that
// binds the principal, instance, method, upstream name and argument hash and
// carries the upstream requestState, round count and deadline. On the retry
// Zakura verifies and unwraps it and forwards inputResponses upstream.

const mcpPassthroughStatePrefix = "zk1."

type mcpPassthroughKey struct{}

type mcpPassthroughBinding struct {
	Tenant string `json:"t"`
	User   string `json:"u,omitempty"`
	Key    string `json:"k,omitempty"`
	Agent  string `json:"a,omitempty"`
	Space  string `json:"s,omitempty"`
}

type mcpPassthroughState struct {
	Version  int                   `json:"v"`
	Binding  mcpPassthroughBinding `json:"b"`
	Instance string                `json:"i"`
	Method   string                `json:"m"`
	Name     string                `json:"n"`
	ArgsHash string                `json:"h"`
	Round    int                   `json:"r"`
	Deadline int64                 `json:"d"` // unix ms
	Upstream *string               `json:"us,omitempty"`
}

// mcpPassthrough is the input broker for one gateway request from a modern
// downstream client. It never answers itself: input_required results are
// handed back to the client.
type mcpPassthrough struct {
	secret         []byte
	binding        mcpPassthroughBinding
	clientCaps     map[string]any
	retry          *mcpPassthroughState
	inputResponses json.RawMessage
	applied        atomic.Bool
}

// mcpPassthroughInput is returned from mcpRPC when the downstream client must
// answer; the gateway turns it into an input_required result.
type mcpPassthroughInput struct {
	InputRequests map[string]json.RawMessage
	RequestState  string
}

func (e *mcpPassthroughInput) Error() string { return "MCP input required from the client" }

func (p *mcpPassthrough) elicitModes(context.Context) (bool, bool) {
	elicitation, ok := p.clientCaps["elicitation"].(map[string]any)
	if !ok {
		return false, false
	}
	_, form := elicitation["form"]
	_, urlMode := elicitation["url"]
	return form || !urlMode, urlMode
}

// A legacy upstream asking mid-stream cannot be passed through.
func (p *mcpPassthrough) elicit(context.Context, mcpInstance, mcpElicitation) (json.RawMessage, error) {
	return mcpDeclineResult, nil
}
func (p *mcpPassthrough) progress(context.Context, string)                                  {}
func (p *mcpPassthrough) log(context.Context, mcpInstance, string, string, json.RawMessage) {}

func (p *mcpPassthrough) sign(payload string) string {
	mac := hmac.New(sha256.New, p.secret)
	mac.Write([]byte("zakura-mcp-mrtr:"))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (p *mcpPassthrough) encode(state mcpPassthroughState) string {
	raw, _ := json.Marshal(state)
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return mcpPassthroughStatePrefix + payload + "." + p.sign(payload)
}

var errMCPPassthroughState = errors.New("invalid or expired requestState")

func (p *mcpPassthrough) decode(value string, now time.Time) (*mcpPassthroughState, error) {
	rest, ok := strings.CutPrefix(value, mcpPassthroughStatePrefix)
	payload, sig, ok2 := strings.Cut(rest, ".")
	if !ok || !ok2 || len(value) > 64<<10 || !hmac.Equal([]byte(sig), []byte(p.sign(payload))) {
		return nil, errMCPPassthroughState
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return nil, errMCPPassthroughState
	}
	var state mcpPassthroughState
	if json.Unmarshal(raw, &state) != nil || state.Version != 1 || state.Binding != p.binding || now.UnixMilli() > state.Deadline {
		return nil, errMCPPassthroughState
	}
	return &state, nil
}

// mcpArgsHash hashes canonical JSON (object keys sorted) of the arguments.
func mcpArgsHash(params map[string]any) string {
	var value any
	switch v := params["arguments"].(type) {
	case json.RawMessage:
		_ = json.Unmarshal(v, &value)
	case nil:
	default:
		raw, _ := json.Marshal(v)
		_ = json.Unmarshal(raw, &value)
	}
	canonical, _ := json.Marshal(value)
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// mcpNewPassthrough prepares pass-through for a modern gateway request. It
// fails when the request carries a requestState that Zakura did not issue to
// this principal or that has expired.
func (h *handler) mcpNewPassthrough(binding mcpPassthroughBinding, params map[string]any) (*mcpPassthrough, error) {
	meta, _ := params["_meta"].(map[string]any)
	caps, _ := meta[mcpMetaClientCapabilities].(map[string]any)
	p := &mcpPassthrough{secret: h.deps.Secret, binding: binding, clientCaps: caps}
	state, hasState := params["requestState"]
	responses, hasResponses := params["inputResponses"]
	if !hasState {
		if hasResponses {
			return nil, errors.New("inputResponses require the requestState Zakura returned")
		}
		return p, nil
	}
	s, _ := state.(string)
	retry, err := p.decode(s, time.Now())
	if err != nil {
		return nil, err
	}
	p.retry = retry
	if hasResponses {
		if _, ok := responses.(map[string]any); !ok {
			return nil, errors.New("inputResponses must be an object")
		}
		p.inputResponses, _ = json.Marshal(responses)
	}
	return p, nil
}

// mcpApplyPassthroughRetry turns the downstream retry into the upstream
// retry: same params plus the client's inputResponses and the unwrapped
// upstream requestState. The envelope must match this exact request.
func mcpApplyPassthroughRetry(ctx context.Context, inst mcpInstance, method string, params any) (any, error) {
	p, ok := ctx.Value(mcpPassthroughKey{}).(*mcpPassthrough)
	if !ok || p.retry == nil || !mcpInputCapable(method) {
		return params, nil
	}
	m := mcpParamsMap(params)
	name, _ := mcpRequestName(method, m)
	if p.retry.Method != method || p.retry.Instance != inst.ID || p.retry.Name != name || p.retry.ArgsHash != mcpArgsHash(m) {
		return nil, mcpCoded(mcpCodeInputInvalid, "requestState does not belong to this request")
	}
	if !p.applied.CompareAndSwap(false, true) {
		return params, nil
	}
	delete(m, "inputResponses")
	delete(m, "requestState")
	if len(p.inputResponses) > 0 {
		m["inputResponses"] = json.RawMessage(p.inputResponses)
	}
	if p.retry.Upstream != nil {
		m["requestState"] = *p.retry.Upstream
	}
	return m, nil
}

// passInput hands an upstream input_required result to the downstream
// client, enforcing the round cap and deadline across rounds.
func (p *mcpPassthrough) passInput(inst mcpInstance, method string, params any, requests map[string]json.RawMessage, upstreamState *string) error {
	for key, raw := range requests {
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(raw, &req) != nil {
			return mcpCoded(mcpCodeInputInvalid, "malformed input request "+key)
		}
		switch req.Method {
		case "elicitation/create":
			e, ok := mcpParseElicitation(req.Params)
			form, urlMode := p.elicitModes(context.Background())
			if !ok || e.Mode == "form" && !form || e.Mode == "url" && !urlMode {
				return mcpCoded(mcpCodeInputUnavailable, "the MCP server needs user input that this client did not declare it can provide")
			}
		case "roots/list":
			if _, ok := p.clientCaps["roots"].(map[string]any); !ok {
				return mcpCoded(mcpCodeInputUnavailable, "the MCP server asked for roots, which this client did not declare")
			}
		case "sampling/createMessage":
			if _, ok := p.clientCaps["sampling"].(map[string]any); !ok {
				return mcpCoded(mcpCodeSamplingUnsupported, "the MCP server asked for sampling, which this client did not declare")
			}
		default:
			return mcpCoded(mcpCodeInputInvalid, fmt.Sprintf("unsupported input request %q", req.Method))
		}
	}
	if len(requests) > mcpMaxInputRequests {
		return mcpCoded(mcpCodeInputInvalid, fmt.Sprintf("upstream asked for %d inputs at once (limit %d)", len(requests), mcpMaxInputRequests))
	}
	now := time.Now()
	state := mcpPassthroughState{Version: 1, Binding: p.binding, Instance: inst.ID, Method: method, Round: 1, Deadline: now.Add(mcpInputDeadline).UnixMilli(), Upstream: upstreamState}
	m := mcpParamsMap(params)
	state.Name, _ = mcpRequestName(method, m)
	state.ArgsHash = mcpArgsHash(m)
	if p.retry != nil {
		state.Round, state.Deadline = p.retry.Round+1, p.retry.Deadline
	}
	if state.Round > mcpMaxInputRounds {
		return mcpCoded(mcpCodeInputRoundLimit, fmt.Sprintf("the MCP server still needed input after %d rounds", mcpMaxInputRounds))
	}
	if now.UnixMilli() > state.Deadline {
		return mcpCoded(mcpCodeInputTimeout, "the MCP input exchange timed out")
	}
	return &mcpPassthroughInput{InputRequests: requests, RequestState: p.encode(state)}
}

// mcpPassthroughReply is the downstream result for a pass-through error.
func mcpPassthroughReply(err error) (map[string]any, bool) {
	var pass *mcpPassthroughInput
	if !errors.As(err, &pass) {
		return nil, false
	}
	return map[string]any{"resultType": "input_required", "inputRequests": pass.InputRequests, "requestState": pass.RequestState}, true
}

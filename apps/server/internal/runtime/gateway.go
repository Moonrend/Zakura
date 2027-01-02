// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	maxProviderResponse      = 64 << 20
	maxProviderErrorResponse = 4 << 10
)

type Gateway struct {
	refreshMu                              [32]sync.Mutex
	streamHeaderTimeout, streamIdleTimeout time.Duration
	store                                  *Store
	client                                 *http.Client
	providerClient                         *http.Client
	allowPrivate                           bool
	captureSlots                           chan struct{}
	captureMu                              sync.Mutex
	captureTails                           map[*gatewayCapture]gatewayCaptureKey
}

func NewGateway(store *Store) *Gateway {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = 256
	transport.MaxIdleConnsPerHost = 64
	transport.ResponseHeaderTimeout = 90 * time.Second
	allowPrivate := store != nil && store.deps.AllowPrivateProviders()
	return &Gateway{store: store, client: &http.Client{Transport: transport}, providerClient: newProviderHTTPClient(allowPrivate), allowPrivate: allowPrivate, captureSlots: make(chan struct{}, gatewayCaptureSlots)}
}

type upstreamConfig struct {
	BaseURL          string            `json:"baseUrl"`
	APIKey           string            `json:"apiKey"`
	AccessToken      string            `json:"accessToken"`
	RefreshToken     string            `json:"refreshToken"`
	ExpiresAt        int64             `json:"oauthExpiresAt"`
	CredentialEnc    string            `json:"credentialEnc"`
	Headers          map[string]string `json:"headers"`
	ExtraHeaders     map[string]string `json:"extraHeaders"`
	AnthropicVersion string            `json:"anthropicVersion"`
	Timeout          int               `json:"timeoutMs"`
}

// ProviderResponse carries the raw upstream body in the upstream's own dialect.
// Protocol/Operation tell the HTTP layer which client dialect to translate into;
// internal callers read Body directly.
type ProviderResponse struct {
	Status    int
	Header    http.Header
	Body      io.ReadCloser
	Protocol  string
	Operation string
	// Stream reports whether the client asked for an event stream.
	IncludeUsage bool
	AllowedTools map[string]bool
	reportUsage  func(gwUsage)
	saveResponse func(map[string]any) error
	Stream       bool
	Model        string
	UpstreamName string
	Tenant       string
	started      time.Time
}

// gatewayRouteError is returned when every candidate route failed. The last
// upstream HTTP failure is kept so the HTTP layer can surface a faithful status.
type gatewayRouteError struct {
	Attempts   []string
	Status     int
	Body       []byte
	Protocol   string
	RetryAfter string
}

func (e *gatewayRouteError) Error() string {
	return "all model routes failed: " + strings.Join(e.Attempts, "; ")
}

func isAnthropicProtocol(protocol string) bool {
	return protocol == "anthropic" || protocol == "claude-code"
}

func loadUpstreamConfig(secret []byte, tenant string, u Upstream) (upstreamConfig, error) {
	var cfg upstreamConfig
	// Never forward credentials from retired SDK configurations as OpenAI requests.
	if strings.EqualFold(strings.TrimSpace(u.Protocol), "cursor") {
		return cfg, errCursorProviderRemoved
	}
	if len(u.Config) > 0 {
		if err := json.Unmarshal(u.Config, &cfg); err != nil {
			return cfg, fmt.Errorf("invalid upstream config: %w", err)
		}
	}
	if cfg.CredentialEnc != "" {
		raw, err := openSecretBox(secret, "model:"+tenant+":"+u.ID, cfg.CredentialEnc)
		if err != nil {
			return cfg, errors.New("cannot decrypt upstream credentials")
		}
		var credentials map[string]string
		if err := json.Unmarshal(raw, &credentials); err != nil || credentials == nil {
			return cfg, errors.New("invalid encrypted upstream credentials")
		}
		cfg.APIKey = credentials["apiKey"]
		cfg.AccessToken = credentials["accessToken"]
		cfg.RefreshToken = credentials["refreshToken"]
	}
	if cfg.APIKey == "" {
		cfg.APIKey = cfg.AccessToken
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = subscriptionBases[u.Protocol]
	}
	return cfg, nil
}

func applyUpstreamHeaders(req *http.Request, protocol string, cfg upstreamConfig) {
	if protocol == "grok-build" {
		// Grok's CLI proxy returns HTTP 426 when the client version is missing.
		req.Header.Set("X-Grok-Client-Version", "1.0.122")
	}
	if protocol == "codex" {
		req.Header.Set("originator", "codex_cli_rs")
		if account, err := codexTokenAccount(cfg.AccessToken); err == nil && account != nil {
			req.Header.Set("ChatGPT-Account-ID", account.(string))
		}
	}
	if isAnthropicProtocol(protocol) {
		version := strings.TrimSpace(cfg.AnthropicVersion)
		if version == "" {
			version = "2023-06-01"
		}
		req.Header.Set("anthropic-version", version)
		if cfg.APIKey != "" {
			if protocol == "claude-code" {
				req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
				req.Header.Set("anthropic-beta", "oauth-2025-04-20")
			} else {
				req.Header.Set("x-api-key", cfg.APIKey)
			}
		}
	} else if cfg.APIKey != "" {
		if protocol == "azure-openai" {
			req.Header.Set("api-key", cfg.APIKey)
		} else {
			req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		}
	}
	for _, headers := range []map[string]string{cfg.ExtraHeaders, cfg.Headers} {
		for k, v := range headers {
			switch http.CanonicalHeaderKey(k) {
			case "Host", "Content-Length":
				continue
			}
			req.Header.Set(k, v)
		}
	}
}

func clientWithTimeout(client *http.Client, timeoutMs int) *http.Client {
	if timeoutMs <= 0 {
		return client
	}
	clone := *client
	clone.Timeout = time.Duration(timeoutMs) * time.Millisecond
	return &clone
}

func (g *Gateway) providerURL(baseURL, endpoint string) (*url.URL, error) {
	return secureUpstreamURL(baseURL, endpoint, g.allowPrivate)
}

func (g *Gateway) providerHTTPClient() *http.Client {
	if g.providerClient != nil {
		return g.providerClient
	}
	return newProviderHTTPClient(g.allowPrivate)
}

// endpointFor maps a client operation onto the upstream's native endpoint. The
// three chat dialects (chat, responses, messages) are all bridged onto whatever
// chat surface the upstream protocol actually serves.
func endpointFor(protocol, operation string) string {
	switch operation {
	case "embeddings":
		return "/v1/embeddings"
	case "rerank":
		return "/v1/rerank"
	case "images":
		return "/v1/images/generations"
	case "videos":
		return "/v1/videos"
	}
	if isAnthropicProtocol(protocol) {
		return "/v1/messages"
	}
	if protocol == "codex" {
		return "/backend-api/codex/responses"
	}
	if protocol == "gemini-cli" {
		return "/v1internal:generateContent"
	}
	return "/v1/chat/completions"
}

// failoverStatus reports upstream statuses that are specific to one deployment
// (credentials, missing model, overload) and therefore worth trying elsewhere.
func failoverStatus(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return true
	}
	return status >= 500
}

func retrySameUpstream(status int) bool {
	// A gateway timeout already spent an upstream waiting period. Let Do try
	// the next candidate or return the error while the client is still connected.
	if status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout || status == 524 {
		return false
	}
	return status == http.StatusTooManyRequests || status >= 500
}

func (g *Gateway) Do(ctx context.Context, tenant, capability, operation, model string, payload []byte) (*ProviderResponse, error) {
	candidates, err := g.resolveCandidates(ctx, tenant, capability, model)
	if err != nil {
		return nil, err
	}
	preferContextRoute(ctx, candidates)
	failure := &gatewayRouteError{}
	incompatible := 0
	var incompatibility error
	for i, candidate := range candidates {
		if i > 0 && ctx.Err() == nil {
			if notify, ok := ctx.Value(gatewayRetryKey{}).(func(int)); ok {
				notify(i)
			}
		}
		resp, callErr := g.doCandidate(ctx, tenant, operation, payload, candidate.Route, candidate.Upstream)
		if callErr == nil && !failoverStatus(resp.Status) {
			if resp.Status >= 200 && resp.Status < 300 {
				rememberContextRoute(ctx, candidate.Route.ID)
			}
			return resp, nil
		}
		if resp != nil {
			body := readGatewayErrorBody(ctx, resp.Body)
			resp.Body.Close()
			failure.Status = resp.Status
			failure.Body = body
			failure.Protocol = resp.Protocol
			failure.RetryAfter = resp.Header.Get("Retry-After")
			attempt := fmt.Sprintf("%s: HTTP %d", candidate.Upstream.Name, resp.Status)
			if detail := gwErrorMessage(body); detail != "" {
				attempt += ": " + gwTruncate(detail, 200)
			}
			failure.Attempts = append(failure.Attempts, attempt)
		} else if callErr != nil {
			var parameter gatewayParameterError
			if errors.Is(callErr, errGatewayJSONObject) || errors.As(callErr, &parameter) {
				incompatibility = callErr
				incompatible++
			}
			failure.Attempts = append(failure.Attempts, candidate.Upstream.Name+": "+callErr.Error())
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if incompatible > 0 && incompatible == len(candidates) {
		return nil, incompatibility
	}
	return nil, failure
}

type gatewayClientHeadersKey struct{}
type gatewayRetryKey struct{}

// withGatewayClientHeaders lets the HTTP layer forward a small allowlist of
// client headers (Anthropic beta flags) without widening Gateway.Do.
func withGatewayClientHeaders(ctx context.Context, h http.Header) context.Context {
	forward := http.Header{}
	if v := h.Values("anthropic-beta"); len(v) > 0 {
		forward["Anthropic-Beta"] = append([]string(nil), v...)
	}
	if len(forward) == 0 {
		return ctx
	}
	return context.WithValue(ctx, gatewayClientHeadersKey{}, forward)
}

func (g *Gateway) doCandidate(ctx context.Context, tenant, operation string, originalPayload []byte, route ModelRoute, upstream Upstream) (*ProviderResponse, error) {
	if upstream.Protocol == "typesafe" || route.Capability == "evaluation" {
		return nil, errors.New("evaluation models cannot be used for chat or generation")
	}
	cfg, err := g.authorizedConfig(ctx, tenant, upstream)
	if err != nil {
		return nil, err
	}
	if cfg.BaseURL == "" {
		return nil, errors.New("upstream baseUrl is not configured")
	}
	if subscriptionKind(upstream.Protocol) != "" && !gwChatOperation(operation) {
		return nil, gatewayParameterError("subscription operation " + operation)
	}
	u, err := g.providerURL(cfg.BaseURL, endpointFor(upstream.Protocol, operation))
	if err != nil {
		return nil, err
	}
	payload, streaming, err := prepareGatewayPayload(ctx, upstream.Protocol, operation, route, originalPayload)
	if err != nil {
		return nil, err
	}
	switch upstream.Protocol {
	case "codex", "gemini-cli":
		chat, err := decodeGatewayBody(payload)
		if err != nil {
			return nil, err
		}
		switch upstream.Protocol {
		case "codex":
			payload = rawJSON(codexRequest(chat))
		case "gemini-cli":
			project, err := g.geminiProject(ctx, cfg)
			if err != nil {
				return nil, err
			}
			payload = rawJSON(geminiRequest(chat, project))
		}
	}
	client := clientWithTimeout(g.providerHTTPClient(), cfg.Timeout)
	// ResponseHeaderTimeout stops governing the request once headers arrive.
	// Bound silent response bodies as well when the route has no explicit deadline.
	if cfg.Timeout <= 0 && client.Timeout == 0 {
		client = clientWithTimeout(client, int((10 * time.Minute).Milliseconds()))
	}
	forwarded, _ := ctx.Value(gatewayClientHeadersKey{}).(http.Header)
	var lastErr error
	attempts := 3
	if streaming {
		attempts = 2
	}
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			if notify, ok := ctx.Value(gatewayRetryKey{}).(func(int)); ok && ctx.Err() == nil {
				notify(attempt)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
			}
		}
		started := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if upstream.Protocol == "codex" || streaming && upstream.Protocol != "gemini-cli" {
			req.Header.Set("Accept", "text/event-stream")
		} else {
			req.Header.Set("Accept", "application/json")
		}
		applyUpstreamHeaders(req, upstream.Protocol, cfg)
		if isAnthropicProtocol(upstream.Protocol) && operation == "messages" {
			for _, v := range forwarded.Values("Anthropic-Beta") {
				req.Header.Add("anthropic-beta", v)
			}
		}
		// A stalled request to a streaming endpoint used to consume three
		// consecutive 90s header timeouts. Honor explicit provider timeouts.
		var watch *gatewayProgressBody
		if streaming && cfg.Timeout <= 0 {
			header, idle := g.streamHeaderTimeout, g.streamIdleTimeout
			if header <= 0 {
				header = 25 * time.Second
			}
			if idle <= 0 {
				idle = 75 * time.Second
			}
			attemptCtx, cancel := context.WithCancelCause(ctx)
			watch = &gatewayProgressBody{ctx: attemptCtx, cancel: func() { cancel(nil) }, timer: time.AfterFunc(header, func() { cancel(errGatewayNoProgress) }), idle: idle}
			req = req.WithContext(attemptCtx)
		}
		resp, err := client.Do(req)
		if err != nil {
			if watch != nil {
				watch.timer.Stop()
				if req.Context().Err() != nil && ctx.Err() == nil {
					err = errors.New("model provider did not return headers in time")
				}
				watch.cancel()
			}
			lastErr = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		if watch != nil {
			watch.ReadCloser = resp.Body
			watch.sse = isEventStream(resp.Header.Get("Content-Type"))
			watch.timer.Reset(watch.idle)
			resp.Body = watch
		}
		if retrySameUpstream(resp.StatusCode) && attempt+1 < attempts {
			resp.Body.Close()
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 && (upstream.Protocol == "codex" || upstream.Protocol == "gemini-cli") {
			if err := normalizeSubscriptionResponse(resp, upstream.Protocol, route.Model, streaming); err != nil {
				return nil, err
			}
		}
		if streaming && resp.StatusCode >= 200 && resp.StatusCode < 300 && isEventStream(resp.Header.Get("Content-Type")) {
			committed, e := commitStream(resp.Body)
			if e != nil {
				idle := watch != nil && req.Context().Err() != nil && ctx.Err() == nil
				resp.Body.Close()
				if idle {
					return nil, errors.New("model provider stream timed out before its first event")
				}
				lastErr = e
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
			resp.Body = committed
		}
		return &ProviderResponse{Status: resp.StatusCode, Header: resp.Header.Clone(), Body: resp.Body, Protocol: upstream.Protocol, Operation: operation, Stream: streaming, Model: route.Model, UpstreamName: upstream.Name, Tenant: tenant, started: started}, nil
	}
	return nil, fmt.Errorf("upstream unavailable: %w", lastErr)
}

func decodeGatewayBody(payload []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var body map[string]any
	if err := dec.Decode(&body); err != nil || body == nil {
		return nil, errors.New("invalid JSON body")
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid JSON body")
	}
	return body, nil
}

type structReadCloser struct {
	io.Reader
	io.Closer
}

func isEventStream(contentType string) bool {
	return strings.Contains(strings.ToLower(contentType), "text/event-stream")
}

// commitStream is the failover barrier for streams: nothing is handed to the
// caller until the upstream has produced one complete event, so a connection
// that dies (or reports an error) before its first event can still fail over.
func commitStream(body io.ReadCloser) (io.ReadCloser, error) {
	br := bufio.NewReaderSize(body, 4096)
	prefix, err := readStreamCommit(br)
	if err != nil {
		return nil, err
	}
	if msg, failed := firstEventError(prefix); failed {
		return nil, fmt.Errorf("upstream stream error: %s", msg)
	}
	return structReadCloser{Reader: io.MultiReader(bytes.NewReader(prefix), br), Closer: body}, nil
}

func firstEventError(raw []byte) (string, bool) {
	ev, _ := gwNewSSEReader(bytes.NewReader(raw)).Next()
	data := strings.TrimSpace(ev.Data)
	if ev.Event == "error" {
		return gwOr(gwErrorMessage([]byte(data)), "error event"), true
	}
	if !strings.HasPrefix(data, "{") {
		return "", false
	}
	var probe struct {
		Type    string          `json:"type"`
		Error   json.RawMessage `json:"error"`
		Choices json.RawMessage `json:"choices"`
	}
	if json.Unmarshal([]byte(data), &probe) != nil {
		return "", false
	}
	if probe.Type == "error" || (len(probe.Error) > 0 && string(probe.Error) != "null" && len(probe.Choices) == 0) {
		return gwOr(gwErrorMessage([]byte(data)), "error event"), true
	}
	return "", false
}

func rawJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func redactUpstream(u Upstream) Upstream {
	u.Auth = nil
	cfg := map[string]any{}
	if json.Unmarshal(u.Config, &cfg) != nil || cfg == nil {
		u.Config = json.RawMessage(`{}`)
		return u
	}
	for _, key := range modelCredentialKeys {
		flag := "has" + strings.ToUpper(key[:1]) + key[1:]
		if value, ok := cfg[key].(string); ok && value != "" {
			cfg[flag] = true
		}
		delete(cfg, key)
	}
	if envelope, _ := cfg["credentialEnc"].(string); envelope != "" {
		// Old envelopes predate existence flags; never expose their contents.
		if _, known := cfg["hasApiKey"]; !known {
			cfg["hasApiKey"] = true
		}
	}
	delete(cfg, "credentialEnc")
	if kind := subscriptionKind(u.Protocol); kind != "" {
		expires := subscriptionExpiry(cfg)
		loggedIn := u.Status != "auth_required" && (cfg["hasAccessToken"] == true || cfg["hasApiKey"] == true)
		if expires > 0 && expires <= time.Now().UnixMilli() && cfg["hasRefreshToken"] != true {
			loggedIn = false
		}
		u.Auth = &subscriptionStatus{LoggedIn: loggedIn, LoginKind: kind, ExpiresAt: expires}
	}
	for _, key := range []string{"token", "password", "secret"} {
		delete(cfg, key)
	}
	for _, key := range []string{"headers", "extraHeaders"} {
		if headers, ok := cfg[key].(map[string]any); ok {
			for name := range headers {
				if sensitiveEvaluationKey(name) {
					delete(headers, name)
				}
			}
		}
	}
	u.Config, _ = json.Marshal(cfg)
	return u
}

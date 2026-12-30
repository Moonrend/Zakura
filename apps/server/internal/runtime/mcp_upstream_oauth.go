// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// Upstream MCP authorization (Zakura as OAuth client), per
// https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization.

type mcpProtectedResource struct {
	// Resource is the RFC 8707 resource indicator sent in authorization and
	// token requests.
	Resource             string
	AuthorizationServers []string
	ChallengeScope       string
	ScopesSupported      []string
	// FromMetadata is false when the server publishes no RFC 9728 document
	// (2025-03-26 servers); the MCP origin is then the authorization server.
	FromMetadata bool
}

type mcpAuthorizationServer struct {
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
	RegistrationEndpoint  string
	IssParameterSupported bool
	CIMDSupported         bool
}

// parseBearerChallenge returns the auth-params of the Bearer challenge in a
// WWW-Authenticate header (RFC 6750 §3, RFC 9728 §5.1).
func parseBearerChallenge(header string) map[string]string {
	out := map[string]string{}
	lower := strings.ToLower(header)
	idx := -1
	for i := 0; i+6 <= len(lower); i++ {
		if lower[i:i+6] == "bearer" && (i == 0 || lower[i-1] == ' ' || lower[i-1] == ',') && (i+6 == len(lower) || lower[i+6] == ' ') {
			idx = i
			break
		}
	}
	if idx < 0 {
		return out
	}
	rest := header[idx+len("bearer"):]
	for {
		rest = strings.TrimLeft(rest, " \t,")
		eq := strings.IndexByte(rest, '=')
		if eq <= 0 {
			return out
		}
		key := strings.ToLower(strings.TrimSpace(rest[:eq]))
		if strings.ContainsAny(key, " \t") {
			// Start of the next challenge scheme.
			return out
		}
		rest = strings.TrimLeft(rest[eq+1:], " \t")
		var value string
		if strings.HasPrefix(rest, `"`) {
			var b strings.Builder
			i := 1
			for ; i < len(rest); i++ {
				if rest[i] == '\\' && i+1 < len(rest) {
					i++
					b.WriteByte(rest[i])
					continue
				}
				if rest[i] == '"' {
					break
				}
				b.WriteByte(rest[i])
			}
			value = b.String()
			if i < len(rest) {
				i++
			}
			rest = rest[i:]
		} else {
			end := strings.IndexAny(rest, ", \t")
			if end < 0 {
				end = len(rest)
			}
			value, rest = rest[:end], rest[end:]
		}
		if _, seen := out[key]; !seen {
			out[key] = value
		}
	}
}

// mcpCanonicalResource is the canonical server URI of RFC 8707 §2: lowercase
// scheme and host, no fragment, no trailing slash on the path.
func mcpCanonicalResource(u *url.URL) string {
	c := *u
	c.Scheme = strings.ToLower(c.Scheme)
	c.Host = strings.ToLower(c.Host)
	c.Fragment, c.RawFragment = "", ""
	c.User = nil
	if c.Path == "/" {
		c.Path, c.RawPath = "", ""
	} else {
		c.Path = strings.TrimRight(c.Path, "/")
		c.RawPath = strings.TrimRight(c.RawPath, "/")
	}
	return c.String()
}

// mcpResourceCovers reports whether protected-resource metadata announcing
// resource applies to the MCP endpoint: same origin, and the endpoint path
// equals or lies under the announced path.
func mcpResourceCovers(resource string, endpoint *url.URL) bool {
	r, err := url.Parse(resource)
	if err != nil || !r.IsAbs() || r.Fragment != "" || r.Host == "" {
		return false
	}
	if !strings.EqualFold(r.Scheme, endpoint.Scheme) || !strings.EqualFold(r.Host, endpoint.Host) {
		return false
	}
	want := strings.TrimRight(r.Path, "/")
	have := strings.TrimRight(endpoint.Path, "/")
	return want == "" || have == want || strings.HasPrefix(have, want+"/")
}

// probeMCPChallenge sends one unauthenticated request so a protected server
// answers 401 with its WWW-Authenticate challenge.
func (h *handler) probeMCPChallenge(ctx context.Context, endpoint *url.URL) map[string]string {
	callCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	payload, _ := json.Marshal(rpcEnvelope{JSONRPC: "2.0", ID: "zakura-auth-probe", Method: "server/discover", Params: mcpModernParams(nil, mcpProtocolVersion, nil)})
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", mcpProtocolVersion)
	req.Header.Set("Mcp-Method", "server/discover")
	resp, err := h.service.gateway.providerHTTPClient().Do(req)
	if err != nil {
		return nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMCPErrorBytes))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		return nil
	}
	for _, value := range resp.Header.Values("WWW-Authenticate") {
		if params := parseBearerChallenge(value); len(params) > 0 {
			return params
		}
	}
	return nil
}

// discoverMCPProtectedResource implements RFC 9728 discovery: the
// resource_metadata URL from the 401 challenge, else the path-inserted and
// root well-known URIs. Metadata whose resource does not cover the endpoint
// is rejected.
func (h *handler) discoverMCPProtectedResource(ctx context.Context, endpoint *url.URL) (mcpProtectedResource, error) {
	out := mcpProtectedResource{Resource: mcpCanonicalResource(endpoint)}
	challenge := h.probeMCPChallenge(ctx, endpoint)
	out.ChallengeScope = strings.TrimSpace(challenge["scope"])
	origin := endpoint.Scheme + "://" + endpoint.Host
	candidates := []string{}
	if metadataURL := strings.TrimSpace(challenge["resource_metadata"]); metadataURL != "" {
		candidates = append(candidates, metadataURL)
	} else {
		if endpoint.Path != "" && endpoint.Path != "/" {
			candidates = append(candidates, origin+"/.well-known/oauth-protected-resource"+strings.TrimRight(endpoint.EscapedPath(), "/"))
		}
		candidates = append(candidates, origin+"/.well-known/oauth-protected-resource")
	}
	var mismatch error
	for _, candidate := range candidates {
		var prm struct {
			Resource             string   `json:"resource"`
			AuthorizationServers []string `json:"authorization_servers"`
			ScopesSupported      []string `json:"scopes_supported"`
		}
		if !h.fetchOAuthJSON(ctx, candidate, &prm) || len(prm.AuthorizationServers) == 0 {
			continue
		}
		if prm.Resource != "" {
			if !mcpResourceCovers(prm.Resource, endpoint) {
				mismatch = errors.New("受保护资源元数据（RFC 9728）声明的 resource 与该 MCP 地址不符，已拒绝")
				continue
			}
			out.Resource = prm.Resource
		}
		out.AuthorizationServers = prm.AuthorizationServers
		out.ScopesSupported = prm.ScopesSupported
		out.FromMetadata = true
		return out, nil
	}
	if mismatch != nil {
		return out, mismatch
	}
	out.AuthorizationServers = []string{origin}
	return out, nil
}

func mcpAuthorizationServerMetadataURLs(issuer string) []string {
	u, err := url.Parse(issuer)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil
	}
	base := u.Scheme + "://" + u.Host
	path := strings.TrimRight(u.EscapedPath(), "/")
	if path != "" {
		return []string{
			base + "/.well-known/oauth-authorization-server" + path,
			base + "/.well-known/openid-configuration" + path,
			base + path + "/.well-known/openid-configuration",
		}
	}
	return []string{base + "/.well-known/oauth-authorization-server", base + "/.well-known/openid-configuration"}
}

// discoverMCPAuthorizationServer fetches RFC 8414 / OIDC metadata for each
// candidate issuer and only accepts a document whose issuer is identical to
// the identifier used to build its URL.
func (h *handler) discoverMCPAuthorizationServer(ctx context.Context, issuers []string) (mcpAuthorizationServer, error) {
	sawMismatch := false
	for _, issuer := range uniqueStrings(issuers) {
		for _, candidate := range mcpAuthorizationServerMetadataURLs(issuer) {
			var meta struct {
				Issuer                string `json:"issuer"`
				AuthorizationEndpoint string `json:"authorization_endpoint"`
				TokenEndpoint         string `json:"token_endpoint"`
				RegistrationEndpoint  string `json:"registration_endpoint"`
				IssSupported          bool   `json:"authorization_response_iss_parameter_supported"`
				CIMDSupported         bool   `json:"client_id_metadata_document_supported"`
			}
			if !h.fetchOAuthJSON(ctx, candidate, &meta) || meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" {
				continue
			}
			if meta.Issuer != issuer && meta.Issuer != strings.TrimRight(issuer, "/") {
				sawMismatch = true
				continue
			}
			return mcpAuthorizationServer{Issuer: meta.Issuer, AuthorizationEndpoint: meta.AuthorizationEndpoint, TokenEndpoint: meta.TokenEndpoint, RegistrationEndpoint: meta.RegistrationEndpoint, IssParameterSupported: meta.IssSupported, CIMDSupported: meta.CIMDSupported}, nil
		}
	}
	if sawMismatch {
		return mcpAuthorizationServer{}, errors.New("授权服务器元数据中的 issuer 与其发现地址不一致，已拒绝（RFC 8414 §3.3）")
	}
	return mcpAuthorizationServer{}, errors.New("该服务未公开标准 OAuth 授权端点，请改用 API Key / 访问令牌进行认证")
}

// mcpUnionScopes joins scope strings, keeping first-seen order.
func mcpUnionScopes(sets ...string) string {
	seen := map[string]bool{}
	out := []string{}
	for _, set := range sets {
		for _, scope := range strings.Fields(set) {
			if !seen[scope] {
				seen[scope] = true
				out = append(out, scope)
			}
		}
	}
	return strings.Join(out, " ")
}

// mcpSelectScope follows the MCP scope selection strategy: requested (stored
// or explicit) scopes plus the challenged ones; with neither, the protected
// resource's scopes_supported.
func mcpSelectScope(requested string, prm mcpProtectedResource) string {
	if scope := mcpUnionScopes(requested, prm.ChallengeScope); scope != "" {
		return scope
	}
	return strings.Join(prm.ScopesSupported, " ")
}

const mcpClientMetadataPath = "/api/mcp/upstream-oauth/client-metadata.json"

// mcpClientMetadataURL is Zakura's OAuth Client ID Metadata Document URL. The
// document must be fetchable by the authorization server over HTTPS.
func (h *handler) mcpClientMetadataURL() string {
	base := strings.TrimRight(strings.TrimSpace(h.deps.PublicURL), "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return base + mcpClientMetadataPath
}

func (h *handler) mcpClientMetadataDocument(w http.ResponseWriter, r *http.Request) {
	clientID := h.mcpClientMetadataURL()
	if clientID == "" {
		http.NotFound(w, r)
		return
	}
	base := strings.TrimRight(h.deps.PublicURL, "/")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	httpx.JSON(w, http.StatusOK, map[string]any{
		"client_id":                  clientID,
		"client_name":                "Zakura MCP",
		"client_uri":                 base,
		"redirect_uris":              []string{base + "/api/mcp/upstream-oauth/callback"},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
		"application_type":           "web",
	})
}

// mcpOAuthStateSecret is the encrypted per-flow record stored in the state
// row: the client secret plus the values the callback must check (RFC 9207
// issuer) and resend (RFC 8707 resource).
type mcpOAuthStateSecret struct {
	Version      int    `json:"v"`
	ClientSecret string `json:"clientSecret,omitempty"`
	Issuer       string `json:"issuer,omitempty"`
	IssRequired  bool   `json:"issRequired,omitempty"`
	Resource     string `json:"resource,omitempty"`
}

func decodeMCPOAuthStateSecret(plain []byte) mcpOAuthStateSecret {
	var out mcpOAuthStateSecret
	if json.Unmarshal(plain, &out) == nil && out.Version == 2 {
		return out
	}
	// Rows written before the envelope held only the raw client secret.
	return mcpOAuthStateSecret{ClientSecret: string(plain)}
}

// mcpValidateAuthorizationIssuer applies RFC 9207 §2.4 as profiled by MCP:
// a present iss must equal the recorded issuer by simple string comparison;
// an absent iss is rejected when the server advertised support.
func mcpValidateAuthorizationIssuer(query url.Values, state mcpOAuthStateSecret) error {
	values, present := query["iss"]
	if state.Issuer == "" {
		return nil
	}
	if present {
		if len(values) != 1 || values[0] != state.Issuer {
			return errors.New("授权响应的 issuer 与发起授权的服务器不一致，已拒绝（RFC 9207）")
		}
		return nil
	}
	if state.IssRequired {
		return errors.New("授权响应缺少 iss 参数，已拒绝（RFC 9207）")
	}
	return nil
}

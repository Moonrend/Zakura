// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// MCP protocol revisions Zakura speaks, newest first. 2026-07-28 is the
// stateless ("modern") revision: every request carries its version in _meta and
// there is no initialize handshake. The older revisions negotiate a version in
// initialize ("legacy"). See
// https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning.
const (
	mcpProtocolVersion       = "2026-07-28"
	mcpLegacyProtocolVersion = "2025-11-25"

	mcpMetaProtocolVersion    = "io.modelcontextprotocol/protocolVersion"
	mcpMetaClientInfo         = "io.modelcontextprotocol/clientInfo"
	mcpMetaClientCapabilities = "io.modelcontextprotocol/clientCapabilities"
	mcpMetaServerInfo         = "io.modelcontextprotocol/serverInfo"
	mcpMetaSubscriptionID     = "io.modelcontextprotocol/subscriptionId"

	mcpErrHeaderMismatch      = -32020
	mcpErrMissingCapability   = -32021
	mcpErrUnsupportedProtocol = -32022
)

var (
	mcpModernProtocolVersions = []string{mcpProtocolVersion}
	mcpLegacyProtocolVersions = []string{mcpLegacyProtocolVersion, "2025-06-18", "2025-03-26"}
)

func mcpSupportedProtocolVersions() []string {
	return append(slices.Clone(mcpModernProtocolVersions), mcpLegacyProtocolVersions...)
}

func mcpIsModernVersion(v string) bool { return slices.Contains(mcpModernProtocolVersions, v) }
func mcpIsLegacyVersion(v string) bool { return slices.Contains(mcpLegacyProtocolVersions, v) }

// mcpNegotiateLegacyVersion implements the initialize rule: echo the client's
// version when supported, otherwise offer the newest legacy revision.
func mcpNegotiateLegacyVersion(requested string) string {
	if mcpIsLegacyVersion(requested) {
		return requested
	}
	return mcpLegacyProtocolVersion
}

// mcpSelectVersion picks Zakura's most preferred version among those a server
// advertises (DiscoverResult.supportedVersions or UnsupportedProtocolVersion data).
func mcpSelectVersion(offered []string) (string, bool) {
	for _, v := range mcpSupportedProtocolVersions() {
		if slices.Contains(offered, v) {
			return v, true
		}
	}
	return "", false
}

func mcpImplementationInfo() map[string]any {
	return map[string]any{"name": "zakura", "title": "Zakura", "version": "go-rewrite"}
}

func mcpUnsupportedVersionError(requested string) map[string]any {
	return map[string]any{"code": mcpErrUnsupportedProtocol, "message": "Unsupported protocol version", "data": map[string]any{"supported": mcpSupportedProtocolVersions(), "requested": requested}}
}

// mcpParamsMap returns a shallow copy of request params as an object so
// metadata can be merged without mutating the caller's value.
func mcpParamsMap(params any) map[string]any {
	switch v := params.(type) {
	case nil:
		return map[string]any{}
	case map[string]any:
		return mcpCloneMap(v)
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return map[string]any{}
	}
	out := map[string]any{}
	if json.Unmarshal(raw, &out) != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func mcpCloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}

// mcpMergeMeta adds entries to params._meta, keeping existing keys.
func mcpMergeMeta(params map[string]any, entries map[string]any) map[string]any {
	meta, _ := params["_meta"].(map[string]any)
	next := map[string]any{}
	for k, v := range meta {
		next[k] = v
	}
	for k, v := range entries {
		if _, ok := next[k]; !ok {
			next[k] = v
		}
	}
	params["_meta"] = next
	return params
}

// mcpSetMeta sets entries in params._meta, overriding existing keys.
func mcpSetMeta(params map[string]any, entries map[string]any) map[string]any {
	meta, _ := params["_meta"].(map[string]any)
	next := map[string]any{}
	for k, v := range meta {
		next[k] = v
	}
	for k, v := range entries {
		next[k] = v
	}
	params["_meta"] = next
	return params
}

// mcpClientInfoJSON is encoded once; it is identical on every request.
var mcpClientInfoJSON, _ = json.Marshal(mcpImplementationInfo())

// mcpModernParams adds the per-request metadata. caps is a capabilities map
// or its pre-encoded JSON.
func mcpModernParams(params any, version string, caps any) map[string]any {
	if caps == nil {
		caps = json.RawMessage(`{}`)
	}
	if m, ok := caps.(map[string]any); ok && m == nil {
		caps = json.RawMessage(`{}`)
	}
	return mcpMergeMeta(mcpParamsMap(params), map[string]any{
		mcpMetaProtocolVersion:    version,
		mcpMetaClientInfo:         json.RawMessage(mcpClientInfoJSON),
		mcpMetaClientCapabilities: caps,
	})
}

// mcpRequestName is the body value mirrored into the Mcp-Name header.
func mcpRequestName(method string, params map[string]any) (string, bool) {
	switch method {
	case "tools/call", "prompts/get":
		v, ok := params["name"].(string)
		return v, ok
	case "resources/read":
		v, ok := params["uri"].(string)
		return v, ok
	}
	return "", false
}

func mcpHeaderSafe(value string) bool {
	if value == "" {
		return true
	}
	if value[0] == ' ' || value[0] == '\t' || value[len(value)-1] == ' ' || value[len(value)-1] == '\t' {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c != '\t' && (c < 0x20 || c > 0x7e) {
			return false
		}
	}
	return !(strings.HasPrefix(value, "=?base64?") && strings.HasSuffix(value, "?="))
}

// mcpEncodeHeaderValue applies the Streamable HTTP value encoding: plain ASCII
// as-is, everything else as =?base64?…?=.
func mcpEncodeHeaderValue(value string) string {
	if mcpHeaderSafe(value) {
		return value
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(value)) + "?="
}

func mcpDecodeHeaderValue(value string) (string, error) {
	if strings.HasPrefix(value, "=?base64?") && strings.HasSuffix(value, "?=") && len(value) >= len("=?base64??=") {
		raw, err := base64.StdEncoding.DecodeString(value[len("=?base64?") : len(value)-len("?=")])
		if err != nil {
			return "", errors.New("invalid base64 header value")
		}
		return string(raw), nil
	}
	for i := 0; i < len(value); i++ {
		if c := value[i]; c != '\t' && (c < 0x20 || c > 0x7e) {
			return "", errors.New("header value contains invalid characters")
		}
	}
	return value, nil
}

func mcpIsTokenChar(c byte) bool {
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}

// mcpToolHeaderParams validates a tool's x-mcp-header annotations and returns
// header name -> property path. Invalid annotations make the tool invalid.
func mcpToolHeaderParams(schema map[string]any) (map[string][]string, error) {
	out := map[string][]string{}
	seen := map[string]bool{}
	var walk func(node any, path []string) error
	walk = func(node any, path []string) error {
		switch v := node.(type) {
		case map[string]any:
			if raw, ok := v["x-mcp-header"]; ok {
				name, _ := raw.(string)
				if name == "" {
					return errors.New("x-mcp-header must be a non-empty string")
				}
				for i := 0; i < len(name); i++ {
					if !mcpIsTokenChar(name[i]) {
						return fmt.Errorf("x-mcp-header %q is not an HTTP token", name)
					}
				}
				if seen[strings.ToLower(name)] {
					return fmt.Errorf("x-mcp-header %q is duplicated", name)
				}
				seen[strings.ToLower(name)] = true
				reachable := len(path) > 0 && len(path)%2 == 0
				props := []string{}
				for i := 0; reachable && i < len(path); i += 2 {
					reachable = path[i] == "properties"
					props = append(props, path[i+1])
				}
				if !reachable {
					return fmt.Errorf("x-mcp-header %q is not statically reachable through properties", name)
				}
				switch typ, _ := v["type"].(string); typ {
				case "string", "integer", "boolean":
				default:
					return fmt.Errorf("x-mcp-header %q must annotate a string, integer, or boolean", name)
				}
				out[name] = props
			}
			for key, child := range v {
				if err := walk(child, append(slices.Clone(path), key)); err != nil {
					return err
				}
			}
		case []any:
			for i, child := range v {
				if err := walk(child, append(slices.Clone(path), strconv.Itoa(i))); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(schema, nil); err != nil {
		return nil, err
	}
	return out, nil
}

func mcpHeaderParamValue(args map[string]any, path []string) (string, bool) {
	var cur any = args
	for _, key := range path {
		obj, ok := cur.(map[string]any)
		if !ok {
			return "", false
		}
		cur, ok = obj[key]
		if !ok {
			return "", false
		}
	}
	switch v := cur.(type) {
	case string:
		return mcpEncodeHeaderValue(v), true
	case bool:
		return strconv.FormatBool(v), true
	case float64:
		if v != math.Trunc(v) || math.Abs(v) > 1<<53-1 {
			return "", false
		}
		return strconv.FormatInt(int64(v), 10), true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return strconv.FormatInt(n, 10), true
		}
	}
	return "", false
}

// x-mcp-header mappings learned from tools/list, keyed by endpoint and tool.
var mcpToolHeaderCache sync.Map

func mcpToolHeaderKey(endpoint, tool string) string { return endpoint + "\x00" + tool }

// mcpFilterListedTools drops tools whose x-mcp-header annotations are invalid
// (required of Streamable HTTP clients) and records valid mappings.
func mcpFilterListedTools(endpoint string, raw json.RawMessage) json.RawMessage {
	return mcpProcessListedTools(endpoint, "", true, raw)
}

// mcpProcessListedTools validates x-mcp-header annotations and records MCP
// Apps metadata per instance. Tools whose MCP Apps visibility excludes the
// model are removed unless includeAppOnly (the app bridge lists them).
func mcpProcessListedTools(endpoint, instanceID string, includeAppOnly bool, raw json.RawMessage) json.RawMessage {
	var result map[string]json.RawMessage
	if json.Unmarshal(raw, &result) != nil {
		return raw
	}
	var tools []map[string]any
	if json.Unmarshal(result["tools"], &tools) != nil {
		return raw
	}
	kept := make([]map[string]any, 0, len(tools))
	changed := false
	for _, tool := range tools {
		name, _ := tool["name"].(string)
		schema, _ := tool["inputSchema"].(map[string]any)
		headers, err := mcpToolHeaderParams(schema)
		if err != nil {
			slog.Warn("mcp: rejecting tool with invalid x-mcp-header", "tool", name, "error", err)
			changed = true
			continue
		}
		if len(headers) > 0 {
			mcpToolHeaderCache.Store(mcpToolHeaderKey(endpoint, name), headers)
		} else {
			mcpToolHeaderCache.Delete(mcpToolHeaderKey(endpoint, name))
		}
		if instanceID != "" {
			ui, has := mcpToolUIOf(tool)
			mcpRecordToolUI(instanceID, name, ui, has)
			if has && !includeAppOnly && !ui.modelVisible() {
				changed = true
				continue
			}
		}
		kept = append(kept, tool)
	}
	if !changed {
		return raw
	}
	result["tools"], _ = json.Marshal(kept)
	out, _ := json.Marshal(result)
	return out
}

// Era cache: endpoint -> negotiated legacy version. Absent means try modern.
var mcpUpstreamLegacy sync.Map

type mcpRPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *mcpRPCError) Error() string {
	return fmt.Sprintf("MCP %d: %s", e.Code, boundedMCPErrorDetail([]byte(e.Message)))
}

// mcpModernError recognizes the JSON-RPC errors only modern servers return, as
// used by the Streamable HTTP backward-compatibility probe.
func mcpModernError(status int, body []byte) *mcpRPCError {
	var frame struct {
		Error *mcpRPCError `json:"error"`
	}
	if json.Unmarshal(body, &frame) != nil || frame.Error == nil {
		return nil
	}
	switch frame.Error.Code {
	case mcpErrHeaderMismatch, mcpErrMissingCapability, mcpErrUnsupportedProtocol:
		return frame.Error
	case -32601:
		if status == 404 {
			return frame.Error
		}
	}
	return nil
}

func mcpUnsupportedVersions(e *mcpRPCError) []string {
	if e == nil || e.Code != mcpErrUnsupportedProtocol {
		return nil
	}
	var data struct {
		Supported []string `json:"supported"`
	}
	_ = json.Unmarshal(e.Data, &data)
	return data.Supported
}

// mcpCompleteResult treats results without resultType as complete (required of
// clients talking to earlier servers) and rejects MRTR interim results, which
// Zakura cannot satisfy on behalf of the agent.
func mcpCompleteResult(raw json.RawMessage) error {
	var shape struct {
		ResultType string `json:"resultType"`
	}
	if json.Unmarshal(raw, &shape) != nil || shape.ResultType == "" || shape.ResultType == "complete" {
		return nil
	}
	if shape.ResultType == "input_required" {
		return errors.New("MCP server requires additional client input (input_required), which Zakura does not support yet")
	}
	return fmt.Errorf("unsupported MCP resultType %q", shape.ResultType)
}

// mcpDiscoverAsInitialize maps a DiscoverResult onto the InitializeResult shape
// existing callers read.
func mcpDiscoverAsInitialize(raw json.RawMessage, version string) json.RawMessage {
	var d struct {
		SupportedVersions []string        `json:"supportedVersions"`
		Capabilities      json.RawMessage `json:"capabilities"`
		Instructions      string          `json:"instructions,omitempty"`
		Meta              map[string]any  `json:"_meta"`
		TTLMs             *int64          `json:"ttlMs"`
	}
	_ = json.Unmarshal(raw, &d)
	if len(d.Capabilities) == 0 {
		d.Capabilities = json.RawMessage(`{}`)
	}
	out := map[string]any{"protocolVersion": version, "capabilities": d.Capabilities, "supportedVersions": d.SupportedVersions}
	if info, ok := d.Meta[mcpMetaServerInfo]; ok {
		out["serverInfo"] = info
	}
	if d.Instructions != "" {
		out["instructions"] = d.Instructions
	}
	if d.TTLMs != nil {
		out["ttlMs"] = *d.TTLMs
	}
	encoded, _ := json.Marshal(out)
	return encoded
}

// mcpSafeElicitationURL accepts only absolute https URLs without credentials.
func mcpSafeElicitationURL(raw string) (*url.URL, bool) {
	if len(raw) == 0 || len(raw) > 4096 || strings.ContainsAny(raw, " \t\r\n") {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil || u.Host == "" || u.Hostname() == "" || u.Opaque != "" {
		return nil, false
	}
	return u, true
}

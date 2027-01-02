// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

var (
	errSaaSLocalAccessForbidden  = errors.New("SaaS 模式禁止访问本地或内网资源")
	errSaaSWorkspaceNodeRequired = errors.New("SaaS 模式需绑定隔离的电脑节点后才能访问工作区文件系统")
)

var (
	saasUnixPathPattern = regexp.MustCompile(`(?i)(?:^|[\s"'(=:])(/(?:var|etc|usr|opt|srv|home|Users|root|tmp|private|proc|sys)(?:/[^\s"'):,]*)?)`)
	saasIPv4Pattern     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
)

func (s *Store) isSaaS() bool {
	return s != nil && s.deps != nil && s.deps.IsSaaS()
}

func (s *Store) disallowLocalHostAccess() bool {
	return s != nil && s.deps != nil && s.deps.DisallowLocalTenantAccess()
}

func (h *handler) isSaaS() bool {
	return h != nil && h.deps != nil && h.deps.IsSaaS()
}

func (h *handler) disallowLocalHostAccess() bool {
	return h != nil && h.deps != nil && h.deps.DisallowLocalTenantAccess()
}

func isForbiddenLocalHostname(rawHost string) bool {
	host := strings.TrimSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(rawHost), "[]")), ".")
	if host == "" {
		return true
	}
	if host == "localhost" ||
		host == "host.docker.internal" ||
		host == "gateway.docker.internal" ||
		host == "kubernetes.default" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".lan") ||
		strings.HasSuffix(host, ".home.arpa") {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return !publicProviderIP(addr)
	}
	return false
}

var errCursorProviderRemoved = fmt.Errorf("Cursor 模型提供商已移除，请选择其他提供商")

func validateUpstreamForSaaS(deps *appdeps.Dependencies, protocol string, rawConfig json.RawMessage) error {
	normProto := strings.ToLower(strings.TrimSpace(protocol))
	if normProto == "cursor" {
		return errCursorProviderRemoved
	}
	if deps != nil && deps.DisallowLocalTenantAccess() && normProto == "ollama" {
		return fmt.Errorf("%w: 本地模型协议 (Ollama) 在 SaaS 模式下不可用", errSaaSLocalAccessForbidden)
	}
	if deps == nil || deps.AllowPrivateProviders() {
		return nil
	}
	if len(rawConfig) == 0 {
		return nil
	}
	var cfg map[string]any
	if json.Unmarshal(rawConfig, &cfg) != nil || cfg == nil {
		return nil
	}
	for _, key := range []string{"baseUrl", "rerankBaseUrl"} {
		rawURL := strings.TrimSpace(mapStringValue(cfg[key]))
		if rawURL == "" {
			continue
		}
		parsed, err := url.Parse(rawURL)
		if err != nil {
			return fmt.Errorf("%w: %s 格式无效", errSaaSLocalAccessForbidden, key)
		}
		if isForbiddenLocalHostname(parsed.Hostname()) {
			return fmt.Errorf("%w: %s 不允许指向本地或内网地址", errSaaSLocalAccessForbidden, key)
		}
		if err := validateProviderURL(parsed, false); err != nil {
			return fmt.Errorf("%w: %v", errSaaSLocalAccessForbidden, err)
		}
	}
	return nil
}

func validateSSHHostForSaaS(deps *appdeps.Dependencies, rawHost string) error {
	if deps == nil || deps.AllowPrivateProviders() {
		return nil
	}
	host := strings.TrimSpace(rawHost)
	if isForbiddenLocalHostname(host) {
		return fmt.Errorf("%w: SSH 主机不允许指向本地或内网地址", errSaaSLocalAccessForbidden)
	}
	return nil
}

func sanitizeSharedHostInfo(raw any) json.RawMessage {
	var data []byte
	switch v := raw.(type) {
	case json.RawMessage:
		data = v
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		b, _ := json.Marshal(v)
		data = b
	}
	var parsed map[string]any
	if len(data) == 0 || json.Unmarshal(data, &parsed) != nil || len(parsed) == 0 {
		return json.RawMessage(`{}`)
	}
	safe := map[string]any{}
	for _, key := range []string{"os", "arch", "platform"} {
		if val, ok := parsed[key].(string); ok && strings.TrimSpace(val) != "" {
			safe[key] = strings.TrimSpace(val)
		}
	}
	out, err := json.Marshal(safe)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(out)
}

func (h *handler) redactRuntimeNode(actor httpx.Principal, node map[string]any) {
	if h == nil || node == nil || !h.disallowLocalHostAccess() || actor.IsPlatformAdmin {
		return
	}
	shared, _ := node["isShared"].(bool)
	if shared {
		node["endpoint"] = nil
		node["storageRoot"] = ""
		node["hostInfo"] = sanitizeSharedHostInfo(node["hostInfo"])
	}
}

func sanitizeOutboundErrorForSaaS(deps *appdeps.Dependencies, err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if deps == nil || !deps.DisallowLocalTenantAccess() {
		return msg
	}
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "unsafe upstream address") ||
		strings.Contains(lower, "non-public address") ||
		strings.Contains(lower, "禁止访问本地或内网") {
		return "SaaS 模式禁止连接本地或内网地址"
	}
	if strings.Contains(lower, "dial tcp") ||
		strings.Contains(lower, "connect: connection refused") ||
		strings.Contains(lower, "no route to host") ||
		strings.Contains(lower, "network is unreachable") {
		return "上游服务连接失败，请检查公网地址与凭证配置"
	}
	scrubbed := saasUnixPathPattern.ReplaceAllString(msg, " [redacted-path]")
	scrubbed = saasIPv4Pattern.ReplaceAllStringFunc(scrubbed, func(candidate string) string {
		if addr, parseErr := netip.ParseAddr(candidate); parseErr == nil && !publicProviderIP(addr) {
			return "[redacted-ip]"
		}
		return candidate
	})
	return strings.TrimSpace(scrubbed)
}

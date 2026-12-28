// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"
)

// Keep the original HOME and receipt scope until the user explicitly selects
// a separate directory. Slots never enter the profile lock key. Native account,
// provider key and gateway have independent selections, even for the same slot.
func acpHomeSlot(setup acpSetup) string {
	field := "home_native"
	if setup.ModelProvider == "zakura" {
		field = "home_route"
	} else if setup.SetupMode == "api_key" {
		field = "home_api"
	}
	switch slot := setup.Managed[field]; slot {
	case "":
		return "home"
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		return field + "-" + slot
	default:
		return ""
	}
}

func acpProfileHome(profile string, setup acpSetup) string {
	return "/workspace/.zakura/acp/" + profile + "/" + acpHomeSlot(setup)
}

var errACPHomeRead = errors.New("ACP HOME could not be verified")

type acpHomeIssue struct {
	profile, file, reason string
	cause                 error
}

func (e *acpHomeIssue) Unwrap() error { return e.cause }
func (e *acpHomeIssue) Error() string {
	label := "ACP HOME conflict"
	action := "请在 ACP 代理设置中选择未使用的登录目录后重试。切回原目录可使用已有登录。"
	if e.cause == errACPHomeRead {
		label = "ACP HOME read failed"
		action = "请检查 Runner 连接和文件权限后重试。"
	}
	return fmt.Sprintf("%s (%s) %s — %s。%s", label, e.profile, e.file, e.reason, action)
}

// Neither a runner error nor an arbitrary path from a receipt belongs in logs
// or terminal/HTTP responses. Only registry constants can name a file.
func (f acpManagedFS) issue(name, reason string, cause error) error {
	profile := f.profile
	agent, known := acpRegistryAgentFor(profile)
	if !known {
		profile = "agent"
	}
	switch name {
	case acpManagedManifest, ".codex/config.toml", ".codex/auth.json", ".codex/models-catalog.json", ".grok/config.toml", ".grok/auth.json", ".config/opencode/zakura.json", ".zakura/kimi/config.toml", ".zakura/kimi/credentials/kimi-code.json", ".pi/agent/models.json":
	default:
		safe := false
		for _, entries := range []map[string]string{agent.Integration.Dotenv, agent.Integration.RuntimeFiles} {
			for key := range entries {
				if acpManagedName(name) && strings.TrimPrefix(key, "/") == name {
					safe = true
				}
			}
		}
		if !safe {
			name = acpManagedManifest
		}
	}
	slog.Warn("ACP HOME check failed", "profile", profile, "file", name, "reason", reason)
	return &acpHomeIssue{profile, name, reason, cause}
}
func (f acpManagedFS) conflict(name, reason string) error {
	return f.issue(name, reason, errACPManagedConflict)
}
func (f acpManagedFS) readFailure(name string) error {
	return f.issue(name, "Runner 未能确认文件安全性或文件已变化", errACPHomeRead)
}

// Conservative screening, not a TOML parser. Only whole comment lines are
// ignored. Escaped keys or ambiguous overrides require a separate directory.
func acpNativeSettingsSafe(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	for _, line := range strings.Split(strings.ToLower(string(data)), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		for _, marker := range []string{`\u`, `\x`, "\x00", "model_provider", "base_url", "api_key", "requires_openai_auth", "experimental_bearer_token", "preferred_method", "endpoints", "forced_login_method", "cli_auth_credentials_store", "model_catalog_json"} {
			if strings.Contains(line, marker) {
				return false
			}
		}
	}
	return true
}

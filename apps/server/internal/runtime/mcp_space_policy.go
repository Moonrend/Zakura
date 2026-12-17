// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func mcpURLOrigin(raw string) (scheme, host, port string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return "", "", "", false
	}
	scheme = strings.ToLower(u.Scheme)
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(u.Hostname(), "[]")), ".")
	port = u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else if scheme == "http" {
			port = "80"
		}
	}
	return scheme, host, port, true
}

func mcpURLOriginChanged(oldRaw, newRaw string) bool {
	if strings.TrimSpace(oldRaw) == strings.TrimSpace(newRaw) {
		return false
	}
	os, oh, op, ook := mcpURLOrigin(oldRaw)
	ns, nh, np, nok := mcpURLOrigin(newRaw)
	if !ook || !nok {
		return true
	}
	return os != ns || oh != nh || op != np
}

func (h *handler) authorizeMCPPolicy(ctx context.Context, p httpx.Principal, space, agent *string) error {
	s, a := "", ""
	if space != nil {
		s = *space
	}
	if agent != nil {
		a = *agent
	}
	if s == "" && a == "" {
		if p.IsResourceBound() {
			return ErrNotFound
		}
		return nil
	}
	_, _, err := h.authorizeMCPScope(ctx, p, s, a)
	if err != nil {
		return err
	}
	// An Agent-bound credential can only alter its own narrowing, never the Space ceiling.
	if p.IsAgentBound() && a != p.AgentID {
		return ErrNotFound
	}
	return nil
}
func (h *handler) authorizeMCPPolicyID(ctx context.Context, p httpx.Principal, id string) (*string, *string, error) {
	var row struct {
		SpaceID *string `gorm:"column:space_id"`
		AgentID *string `gorm:"column:agent_id"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("mcp_policies").Select("space_id,agent_id").Where("tenant_id=? AND id=?", p.TenantID, id).Take(&row).Error; err != nil {
		return nil, nil, ErrNotFound
	}
	return row.SpaceID, row.AgentID, h.authorizeMCPPolicy(ctx, p, row.SpaceID, row.AgentID)
}
func validateMCPPolicy(raw json.RawMessage) error {
	var p map[string]any
	if json.Unmarshal(raw, &p) != nil || p == nil {
		return errors.New("policy object required")
	}
	for _, key := range []string{"instanceIds", "toolAllowlist", "toolDenylist", "resourceAllowlist", "resourceDenylist", "promptAllowlist", "promptDenylist"} {
		value, exists := p[key]
		if !exists || value == nil {
			continue
		}
		items, ok := value.([]any)
		if !ok {
			return errors.New("policy lists must be arrays or null")
		}
		for _, item := range items {
			if _, ok := item.(string); !ok {
				return errors.New("policy list entries must be strings")
			}
		}
	}
	return nil
}

// PatchMCPConfig preserves the encrypted credential envelope and forbids API
// callers from rewriting the canonical owner or provisioning provenance.
func (h *handler) PatchMCPConfig(ctx context.Context, tenant, id string, patch json.RawMessage) (string, string, error) {
	return h.patchMCPConfig(ctx, tenant, id, patch, httpx.Principal{})
}

func (h *handler) patchMCPConfig(ctx context.Context, tenant, id string, patch json.RawMessage, actor httpx.Principal) (string, string, error) {
	inst, err := h.getMCPInstance(ctx, tenant, id)
	if err != nil {
		return "", "", err
	}
	current := map[string]any{}
	next := map[string]any{}
	if json.Unmarshal(inst.Config, &current) != nil || json.Unmarshal(patch, &next) != nil {
		return "", "", errors.New("invalid MCP config")
	}
	if err = validateStdioConfigControlKeys(next); err != nil {
		return "", "", err
	}
	if _, ok := next[stdioOCIApprovalKey]; ok {
		return "", "", errors.New("OCI platform approval is server-managed")
	}
	if value, ok := next["exposure"]; ok {
		exposure, valid := value.(string)
		if !valid || !mcpExposureValue(exposure) {
			return "", "", errors.New("exposure must be direct, deferred or hidden")
		}
	}
	if value, ok := next["toolExposure"]; ok {
		overrides, valid := value.(map[string]any)
		if !valid {
			return "", "", errors.New("toolExposure must be an object")
		}
		for name, value := range overrides {
			exposure, valid := value.(string)
			if name == "" || !valid || !mcpExposureValue(exposure) {
				return "", "", errors.New("toolExposure values must be direct, deferred or hidden")
			}
		}
	}
	for _, key := range []string{"ownerSpaceId", "ownerAgentId", "installScope", "serverComputerId", "runtimeNodeId", "dataSpaceId", "dataPath", "workspaceTarget"} {
		if value, ok := next[key]; ok {
			curVal := current[key]
			if key == "installScope" && curVal == nil {
				curVal = canonicalMCPInstallScope(inst.InstallScope, inst.Config, inst.AgentID, inst.OwnerAgentID)
			}
			if key == "ownerSpaceId" && curVal == nil {
				if ownerSpace := canonicalMCPOwnerSpaceID(inst.OwnerSpaceID, inst.Config); ownerSpace != "" {
					curVal = ownerSpace
				}
			}
			if key == "ownerAgentId" && curVal == nil {
				if ownerAgent := canonicalMCPOwnerAgentID(inst.OwnerAgentID, inst.Config, inst.AgentID); ownerAgent != "" {
					curVal = ownerAgent
				}
			}
			a, _ := json.Marshal(value)
			b, _ := json.Marshal(curVal)
			if string(a) != string(b) {
				return "", "", errors.New("MCP ownership and runtime provenance cannot be patched")
			}
		}
	}
	ociExecutionChanged := false
	for _, key := range []string{"command", "args", "env", "workingDir", "packageManager", "bridgeImage"} {
		if value, ok := next[key]; ok {
			switch key {
			case "command", "workingDir", "packageManager", "bridgeImage":
				if _, valid := value.(string); !valid {
					return "", "", errors.New("stdio execution fields must use their declared types")
				}
			case "args":
				items, valid := value.([]any)
				if !valid {
					return "", "", errors.New("stdio args must be a string array")
				}
				for _, item := range items {
					if _, valid = item.(string); !valid {
						return "", "", errors.New("stdio args must be a string array")
					}
				}
			case "env":
				values, valid := value.(map[string]any)
				if !valid {
					return "", "", errors.New("stdio env must be a string map")
				}
				for _, item := range values {
					if _, valid = item.(string); !valid {
						return "", "", errors.New("stdio env must be a string map")
					}
				}
			}
			a, _ := json.Marshal(value)
			b, _ := json.Marshal(current[key])
			if string(a) != string(b) {
				ociExecutionChanged = true
			}
		}
	}
	if rawBridgeImage, hasBridgeImage := next["bridgeImage"]; hasBridgeImage {
		newImage, valid := rawBridgeImage.(string)
		if !valid {
			return "", "", errors.New("stdio execution fields must use their declared types")
		}
		curImage, _ := current["bridgeImage"].(string)
		if strings.TrimSpace(newImage) != "" && strings.TrimSpace(newImage) != strings.TrimSpace(curImage) {
			if actor.APIKey || actor.IsResourceBound() || (!actor.IsPlatformAdmin && actor.Role != "owner" && actor.Role != "admin") {
				return "", "", errors.New("custom stdio images require an administrator")
			}
		}
	}
	urlOriginChanged := false
	currentURL, _ := current["url"].(string)
	if strings.TrimSpace(currentURL) == "" {
		currentURL, _ = current["mcpUrl"].(string)
	}
	for _, urlKey := range []string{"url", "mcpUrl"} {
		if rawURL, hasURL := next[urlKey]; hasURL {
			newURL, valid := rawURL.(string)
			if !valid {
				return "", "", errors.New("url must be a string")
			}
			if mcpURLOriginChanged(currentURL, newURL) {
				urlOriginChanged = true
			}
		}
	}
	ociApproved, _ := current[stdioOCIApprovalKey].(bool)
	currentCommand, _ := current["command"].(string)
	currentPackageManager, _ := current["packageManager"].(string)
	currentOCI := currentCommand != "" && stdioPackageManager(currentCommand, currentPackageManager) == "oci"
	var envelope struct {
		Enc string `json:"enc"`
	}
	_ = json.Unmarshal(inst.Secret, &envelope)
	secret := map[string]any{}
	if envelope.Enc != "" {
		plain, e := openSecretBox(h.deps.Secret, "mcp:"+id, envelope.Enc)
		if e != nil {
			return "", "", e
		}
		if e = json.Unmarshal(plain, &secret); e != nil {
			return "", "", e
		}
	}
	if urlOriginChanged {
		for _, key := range []string{"token", "apiKey", "accessToken", "access_token", "headers", "credentials", "secret", "clientSecret", "oauthClientSecret", "bridgeToken"} {
			delete(secret, key)
		}
	}
	for key, value := range next {
		current[key] = value
	}
	command, _ := current["command"].(string)
	packageManager, _ := current["packageManager"].(string)
	candidateOCI := command != "" && stdioPackageManager(command, packageManager) == "oci"
	if currentOCI && ociExecutionChanged && !actor.IsPlatformAdmin {
		return "", "", errStdioOCIPlatformAdminRequired
	}
	if candidateOCI {
		if !ociApproved || ociExecutionChanged {
			ociApproved, err = authorizeStdioOCI(actor, command, packageManager)
			if err != nil {
				return "", "", err
			}
		}
		current[stdioOCIApprovalKey] = ociApproved
	} else {
		delete(current, stdioOCIApprovalKey)
	}
	for _, key := range []string{"token", "apiKey", "accessToken", "access_token", "headers", "credentials", "secret", "env", "clientSecret"} {
		if value, ok := current[key]; ok {
			secret[key] = value
			delete(current, key)
		}
	}
	configRaw, _ := json.Marshal(current)
	secretRaw, _ := json.Marshal(secret)
	enc, err := secretBox(h.deps.Secret, "mcp:"+id, secretRaw)
	if err != nil {
		return "", "", err
	}
	stored, _ := json.Marshal(map[string]any{"enc": enc, "configured": len(secret) > 0})
	return string(configRaw), string(stored), nil
}

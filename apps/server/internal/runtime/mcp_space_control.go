// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// Control-plane operations (authorization, configuration) can reach a stopped
// installation, but never bypass ownership or exact credential bindings.
func (h *handler) authorizeStoredMCPInstance(ctx context.Context, p httpx.Principal, inst mcpInstance) (string, error) {
	if p.TenantID == "" || (inst.TenantID != "" && inst.TenantID != p.TenantID) {
		return "", ErrNotFound
	}
	scope := canonicalMCPInstallScope(inst.InstallScope, inst.Config, inst.AgentID, inst.OwnerAgentID)
	isTenantWidePrincipal := !p.OAuth && (!p.APIKey || (p.SpaceID == "" && p.AgentID == ""))
	if isTenantWidePrincipal {
		owner := canonicalMCPOwnerSpaceID(inst.OwnerSpaceID, inst.Config)
		if owner == "" {
			if resolved, err := h.mcpOwnerSpace(ctx, inst); err == nil {
				owner = resolved
			}
		}
		if owner != "" {
			if _, err := h.store.GetSpace(ctx, p.TenantID, owner); err == nil {
				return owner, nil
			}
		}
		return owner, nil
	}
	if scope == "tenant" {
		if (p.APIKey || p.OAuth) && (p.SpaceID != "" || p.AgentID != "") {
			return "", ErrNotFound
		}
		owner, _ := h.mcpOwnerSpace(ctx, inst)
		if owner != "" {
			if _, err := h.store.GetSpace(ctx, p.TenantID, owner); err == nil {
				return owner, nil
			}
		}
		return "", nil
	}
	owner, err := h.mcpOwnerSpace(ctx, inst)
	if err != nil {
		return "", err
	}
	targetAgent := canonicalMCPOwnerAgentID(inst.OwnerAgentID, inst.Config, inst.AgentID)
	if owner == "" {
		var spaces []string
		if err = h.deps.Gorm.WithContext(ctx).Table("agent_bindings").Where("tenant_id=? AND instance_id=?", p.TenantID, inst.ID).Distinct().Pluck("space_id", &spaces).Error; err != nil {
			return "", err
		}
		if targetAgent != "" {
			a, e := h.store.GetAgent(ctx, p.TenantID, targetAgent)
			if e != nil {
				return "", e
			}
			spaces = append(spaces, a.SpaceID)
		}
		spaces = uniqueStrings(spaces)
		if len(spaces) != 1 {
			return "", ErrNotFound
		}
		owner = spaces[0]
	}
	authAgent := p.AgentID
	if targetAgent != "" {
		authAgent = targetAgent
	}
	_, _, err = h.authorizeMCPScope(ctx, p, owner, authAgent)
	return owner, err
}

func mcpPublicConfig(raw json.RawMessage) json.RawMessage {
	config := map[string]any{}
	if json.Unmarshal(raw, &config) != nil {
		return json.RawMessage(`{}`)
	}
	for _, key := range []string{"env", "headers", "token", "apiKey", "accessToken", "access_token", "credentials", "secret", "clientSecret"} {
		delete(config, key)
	}
	out, _ := json.Marshal(config)
	return out
}

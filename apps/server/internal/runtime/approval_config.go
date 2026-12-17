// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
)

// Space JSON is always a public representation. Internal callers keep Config raw.
func (s Space) MarshalJSON() ([]byte, error) {
	type plain Space
	v := plain(s)
	v.Config = publicSpaceConfig(s.Config)
	return json.Marshal(v)
}

// Agent JSON is always a public representation. Internal callers keep Config raw.
func (a Agent) MarshalJSON() ([]byte, error) {
	type plain Agent
	v := plain(a)
	v.Config = publicAgentConfig(a.Config)
	return json.Marshal(v)
}

func publicSpaceConfig(raw json.RawMessage) json.RawMessage {
	var cfg map[string]any
	if json.Unmarshal(raw, &cfg) != nil || cfg == nil {
		return json.RawMessage(`{}`)
	}
	if approvals, ok := cfg["approvals"].(map[string]any); ok {
		if gate, ok := approvals["aiGate"].(map[string]any); ok {
			redactApprovalGate(gate)
		}
	}
	encoded, _ := json.Marshal(cfg)
	return encoded
}

func publicAgentConfig(raw json.RawMessage) json.RawMessage {
	var cfg map[string]any
	if json.Unmarshal(raw, &cfg) != nil || cfg == nil {
		return json.RawMessage(`{}`)
	}
	if cloud, ok := cfg["cloud"].(map[string]any); ok {
		delete(cloud, "approvals")
	}
	encoded, _ := json.Marshal(cfg)
	return encoded
}

func redactApprovalGate(gate map[string]any) {
	if gate == nil {
		return
	}
	if _, ok := gate["jevApiKey"]; ok {
		gate["jevMigrationPending"] = true
	}
	for _, key := range []string{"jevApiKey", "jevMigrationEnc", "apiKey", "credentialEnc", "accessToken", "refreshToken"} {
		delete(gate, key)
	}
}

func spaceApprovalGate(cfg map[string]any, create bool) map[string]any {
	approvals, _ := cfg["approvals"].(map[string]any)
	if approvals == nil && create {
		approvals = map[string]any{}
		cfg["approvals"] = approvals
	}
	gate, _ := approvals["aiGate"].(map[string]any)
	if gate == nil && create {
		gate = map[string]any{}
		approvals["aiGate"] = gate
	}
	return gate
}

func preserveSpaceApprovalMigration(cfg map[string]any, encrypted string) {
	if encrypted != "" {
		gate := spaceApprovalGate(cfg, true)
		gate["jevMigrationEnc"] = encrypted
		gate["jevMigrationPending"] = true
	}
}

func discardClientSpaceApprovalEnvelope(cfg map[string]any) {
	if gate := spaceApprovalGate(cfg, false); gate != nil {
		delete(gate, "jevMigrationEnc")
		delete(gate, "jevMigrationPending")
	}
}

func protectSpaceApprovals(secret []byte, tenant, spaceID string, cfg map[string]any) error {
	approvals, _ := cfg["approvals"].(map[string]any)
	if approvals == nil {
		return nil
	}
	if policy, _ := approvals["policy"].(string); policy == "ask" {
		approvals["policy"] = "always_ask"
	}
	if gate, ok := approvals["aiGate"].(map[string]any); ok {
		return protectLegacyJevGate(secret, tenant, "space:"+spaceID, gate)
	}
	return nil
}

// Protect old private credentials on Space approval configurations before any
// routes or background workers run.
func (s *Store) protectStoredSpaceApprovals(ctx context.Context) error {
	cursor := ""
	for {
		var rows []struct {
			ID       string `gorm:"column:id"`
			TenantID string `gorm:"column:tenant_id"`
		}
		if err := s.deps.Gorm.WithContext(ctx).Table("spaces").Select("id,tenant_id").Where("id>? AND config_json LIKE ?", cursor, `%"approvals"%`).Order("id").Limit(100).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			_, err := s.mutateSpaceConfig(ctx, row.TenantID, row.ID, func(cfg map[string]any) error {
				return protectSpaceApprovals(s.deps.Secret, row.TenantID, row.ID, cfg)
			})
			if err != nil {
				return fmt.Errorf("protect stored Space approval configuration: %w", err)
			}
			cursor = row.ID
		}
		if len(rows) < 100 {
			return nil
		}
	}
}

func (s *Store) protectStoredAgentApprovals(ctx context.Context) error {
	return s.protectStoredSpaceApprovals(ctx)
}

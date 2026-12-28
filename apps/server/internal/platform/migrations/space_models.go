// SPDX-License-Identifier: AGPL-3.0-or-later
package migrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// Video wasn't a capability in the old inventory. Reclassify only unrouted,
// non-default deployments whose metadata declares an exclusively media output.
func migrateMediaCapabilities(ctx context.Context, tx *sql.Tx, bind func(string) string) error {
	rows, err := tx.QueryContext(ctx, `SELECT m.id,m.meta_json FROM upstream_models m
		WHERE m.capability='chat' AND m.status='ready' AND m.is_default=FALSE
		AND NOT EXISTS (SELECT 1 FROM model_routes r WHERE r.tenant_id=m.tenant_id AND r.upstream_id=m.upstream_id AND r.model=m.native_model)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	changes := map[string]string{}
	for rows.Next() {
		var id, meta string
		if err := rows.Scan(&id, &meta); err != nil {
			return err
		}
		var item struct {
			Modalities struct {
				Output []string `json:"output"`
			} `json:"modalities"`
		}
		if json.Unmarshal([]byte(meta), &item) != nil || len(item.Modalities.Output) != 1 {
			continue
		}
		if kind := item.Modalities.Output[0]; kind == "image" || kind == "video" {
			changes[id] = kind
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for id, kind := range changes {
		if _, err := tx.ExecContext(ctx, bind(`UPDATE upstream_models SET capability=? WHERE id=? AND NOT EXISTS (
			SELECT 1 FROM upstream_models other WHERE other.upstream_id=upstream_models.upstream_id AND other.tenant_id=upstream_models.tenant_id AND other.native_model=upstream_models.native_model AND other.capability=?)`), kind, id, kind); err != nil {
			return err
		}
	}
	return nil
}

// Snapshot the old per-tenant choices just once. Keep existing Space pins,
// agent overrides and unrelated config (including encrypted fields) intact.
func migrateSpaceModels(ctx context.Context, tx *sql.Tx, bind func(string) string) error {
	type selection struct{ model, route string }
	defaults := map[string]map[string]selection{}
	if err := migrateMediaCapabilities(ctx, tx, bind); err != nil {
		return err
	}
	// Older onboarding and imports could leave a ready deployment without a
	// route. Backfill only missing routes, including non-default summary choices.
	if _, err := tx.ExecContext(ctx, `INSERT INTO model_routes
		(id, tenant_id, name, slug, capability, alias, upstream_id, model, is_default, created_at, updated_at)
		SELECT 'legacy-' || m.id, m.tenant_id, COALESCE(NULLIF(m.display_name,''),m.native_model), 'legacy-' || m.id,
		m.capability, m.native_model, m.upstream_id, m.native_model, FALSE, m.created_at, m.updated_at
		FROM upstream_models m JOIN model_upstreams u ON u.id=m.upstream_id AND u.tenant_id=m.tenant_id
		WHERE m.status='ready' AND u.status='ready'
		AND m.capability IN ('chat','image','video','embedding','rerank') AND u.protocol<>'typesafe'
		AND NOT EXISTS (SELECT 1 FROM model_routes r WHERE r.tenant_id=m.tenant_id AND r.upstream_id=m.upstream_id AND r.capability=m.capability AND r.model=m.native_model)`); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.tenant_id,r.capability,COALESCE(NULLIF(r.alias,''),r.model),r.id
		FROM model_routes r JOIN model_upstreams u ON u.id=r.upstream_id AND u.tenant_id=r.tenant_id
		LEFT JOIN upstream_models m ON m.tenant_id=r.tenant_id AND m.upstream_id=r.upstream_id AND m.native_model=r.model AND m.capability=r.capability
		WHERE (r.is_default=TRUE OR (m.is_default=TRUE AND m.status='ready')) AND r.status='ready' AND u.status='ready'
		ORDER BY r.is_default DESC, CAST(r.priority AS INTEGER),m.updated_at DESC,r.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var tenant, capability string
		var pick selection
		if err = rows.Scan(&tenant, &capability, &pick.model, &pick.route); err != nil {
			return err
		}
		key := capability + "Model"
		switch capability {
		case "chat":
			key = "model"
		case "image", "video", "embedding", "rerank", "evaluation":
		default:
			continue
		}
		if defaults[tenant] == nil {
			defaults[tenant] = map[string]selection{}
		}
		if _, exists := defaults[tenant][key]; !exists {
			defaults[tenant][key] = pick
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for tenant, picks := range defaults {
		spaces, err := tx.QueryContext(ctx, bind(`SELECT id, config_json FROM spaces WHERE tenant_id=?`), tenant)
		if err != nil {
			return err
		}
		configs := map[string]string{}
		for spaces.Next() {
			var id, raw string
			if err = spaces.Scan(&id, &raw); err != nil {
				spaces.Close()
				return err
			}
			configs[id] = raw
		}
		if err = spaces.Err(); err != nil {
			return err
		}
		for id, original := range configs {
			var config, cloud map[string]json.RawMessage
			if json.Unmarshal([]byte(original), &config) != nil || config == nil {
				continue
			}
			if value := config["cloud"]; value != nil && json.Unmarshal(value, &cloud) != nil {
				continue
			}
			if cloud == nil {
				cloud = map[string]json.RawMessage{}
			}
			changed := false
			for key, pick := range picks {
				present := func(v json.RawMessage) bool { return len(v) > 0 && string(v) != "null" && string(v) != `""` }
				if present(cloud[key]) || present(cloud[key+"RouteId"]) {
					continue
				}
				cloud[key], _ = json.Marshal(pick.model)
				cloud[key+"RouteId"], _ = json.Marshal(pick.route)
				changed = true
			}
			if !changed {
				continue
			}
			config["cloud"], _ = json.Marshal(cloud)
			raw, err := json.Marshal(config)
			if err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, bind(`UPDATE spaces SET config_json=? WHERE tenant_id=? AND id=? AND config_json=?`), string(raw), tenant, id, original)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return fmt.Errorf("space %s changed during migration", id)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE model_routes SET is_default=FALSE WHERE is_default=TRUE`); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE upstream_models SET is_default=FALSE WHERE is_default=TRUE`)
	return err
}

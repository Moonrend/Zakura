// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
)

type modelRouteWithMetadata struct {
	ModelRoute
	Meta     map[string]any `json:"meta"`
	limits   map[string]any
	Upstream map[string]string `json:"upstream,omitempty"`
}

func (h *handler) modelRoutesWithMetadata(ctx context.Context, tenant string, routes []ModelRoute) ([]modelRouteWithMetadata, error) {
	return h.store.routesWithMetadata(ctx, tenant, routes)
}

func (s *Store) routesWithMetadata(ctx context.Context, tenant string, routes []ModelRoute) ([]modelRouteWithMetadata, error) {
	// Load inventory and the matching local catalog rows in one round trip.
	// Only expose the upstream name and status, never its configuration.
	ids := map[string]bool{}
	chat := false
	for _, route := range routes {
		ids[route.Model] = true
		if route.Capability == "chat" {
			chat = true
			ids[catalogBaseID(route.Model)] = true
		}
	}
	names := make([]string, 0, len(ids))
	for id := range ids {
		names = append(names, id)
	}
	type inventoryRow struct {
		UpstreamID     string `gorm:"column:upstream_id"`
		UpstreamName   string `gorm:"column:upstream_name"`
		UpstreamStatus string `gorm:"column:upstream_status"`
		Config         string `gorm:"column:config_json"`
		NativeModel    string `gorm:"column:native_model"`
		Canonical      string `gorm:"column:canonical_model"`
		Capability     string `gorm:"column:capability"`
		MetaJSON       string `gorm:"column:meta_json"`
		OptionsJSON    string `gorm:"column:options_json"`
		Source         string `gorm:"column:source"`
	}
	var rows []inventoryRow
	query := `WITH inventory AS (SELECT u.id AS upstream_id,u.name AS upstream_name,u.status AS upstream_status,u.config_json,
		m.native_model,m.canonical_model,m.capability,m.meta_json,m.options_json,'' AS source
		FROM model_upstreams u LEFT JOIN upstream_models m ON u.tenant_id=m.tenant_id AND u.id=m.upstream_id AND m.status='ready'
		AND (m.native_model IN ? OR m.canonical_model IN ?)
		WHERE u.tenant_id=? AND u.id IN ?) SELECT * FROM inventory`
	upstreamIDs := make([]string, 0, len(routes))
	seen := map[string]bool{}
	for _, r := range routes {
		if !seen[r.UpstreamID] {
			seen[r.UpstreamID] = true
			upstreamIDs = append(upstreamIDs, r.UpstreamID)
		}
	}
	args := []any{names, names, tenant, upstreamIDs}
	if chat {
		query += ` UNION ALL SELECT provider_id,provider_name,'','',model_id,'','',meta_json,'',source FROM model_catalog_entries WHERE tenant_id=? AND (model_id IN ? OR model_id IN (SELECT canonical_model FROM inventory WHERE canonical_model<>native_model))`
		args = append(args, tenant, names)
	}
	if err := s.deps.Gorm.WithContext(ctx).Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	type key struct{ upstream, model, capability string }
	inventory := make(map[key]inventoryRow, len(rows))
	upstreams := map[string]map[string]string{}
	baseURLs := map[string]string{}
	var entries []catalogEntry
	for _, row := range rows {
		if row.Source != "" {
			entries = append(entries, catalogEntry{row.Source, row.UpstreamID, row.UpstreamName, row.NativeModel, catalogMetaJSON(row.MetaJSON)})
			continue
		}
		if upstreams[row.UpstreamID] == nil {
			upstreams[row.UpstreamID] = map[string]string{"name": row.UpstreamName, "status": row.UpstreamStatus}
			baseURLs[row.UpstreamID] = gwStr(catalogMetaJSON(row.Config)["baseUrl"])
		}
		inventory[key{row.UpstreamID, row.NativeModel, row.Capability}] = row
	}
	for _, row := range rows {
		if row.Canonical != "" {
			k := key{row.UpstreamID, row.Canonical, row.Capability}
			if _, ok := inventory[k]; !ok {
				inventory[k] = row
			}
		}
	}
	catalog := newCatalogIndex(entries)
	out := make([]modelRouteWithMetadata, 0, len(routes))
	for _, route := range routes {
		row := inventory[key{route.UpstreamID, route.Model, route.Capability}]
		layers := []string{row.MetaJSON, row.OptionsJSON}
		meta := map[string]any{}
		for _, value := range append(layers, string(route.Options)) {
			var fields map[string]any
			if json.Unmarshal([]byte(value), &fields) == nil {
				for name, value := range fields {
					meta[name] = value
				}
			}
		}
		limits := gatewayModelMetadata(route, layers...)
		if route.Capability == "chat" && inputWindow(limits) == 0 && upstreams[route.UpstreamID] != nil {
			if e := catalog.match(firstNonEmpty(row.NativeModel, route.Model), row.Canonical, "chat", baseURLs[route.UpstreamID]); e != nil {
				for k, v := range gatewayModelMetadata(ModelRoute{}, string(raw(e.Meta))) {
					if _, exists := limits[k]; !exists {
						limits[k] = v
					}
				}
			}
		}
		for name, value := range limits {
			meta[name] = value
		}
		out = append(out, modelRouteWithMetadata{ModelRoute: route, Meta: meta, limits: limits, Upstream: upstreams[route.UpstreamID]})
	}
	return out, nil
}

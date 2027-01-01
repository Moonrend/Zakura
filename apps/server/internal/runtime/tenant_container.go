// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"maps"
	"os"
	"strings"
)

// Apply this at the RPC boundary so the workspace, temporary computers and
// their ACP/MCP sidecars cannot select different policies via labels or images.
func (s *runnerSession) tenantContainerParams(ctx context.Context, method string, params any) (any, error) {
	if s.hub == nil || s.hub.deps == nil || s.hub.deps.DB == nil {
		return nil, errors.New("cannot verify container node ownership")
	}
	var shared bool
	d := s.hub.deps
	if err := d.DB.QueryRowContext(ctx, d.Rebind(`SELECT is_shared FROM runtime_nodes WHERE id=? AND kind='server'`), s.nodeID).Scan(&shared); err != nil {
		return nil, err
	}
	if !shared {
		return params, nil
	}
	// docker.run deletes an existing container by name, regardless of owner.
	if method == "docker.run" {
		return nil, errors.New("replacing containers by name is disabled on shared nodes")
	}
	spec, ok := params.(map[string]any)
	if !ok || spec == nil {
		return nil, errors.New("invalid shared container parameters")
	}
	result := maps.Clone(spec)
	// The agent provisions a filtered network namespace per workload. Older
	// agents must not silently fall back to the default bridge.
	result["network"] = "zakura-public-v1"
	// Nodes with an existing externally managed egress policy can keep it.
	for _, id := range strings.Split(os.Getenv("ZAKURA_ISOLATED_EGRESS_NODES"), ",") {
		if s.nodeID != "" && strings.TrimSpace(id) == s.nodeID {
			result["network"] = "zakura-isolated-egress"
			break
		}
	}
	return result, nil
}

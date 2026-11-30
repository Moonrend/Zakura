// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

var errLocalRunnerForbidden = errors.New("embedded local Runner has been retired; select a registered Runner")

func (h *handler) authorizeLocalNode(ctx context.Context, p httpx.Principal, node string) error {
	if node == "" {
		return nil
	}
	var kind string
	if err := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Select("kind").Where("id=? AND (tenant_id=? OR is_shared=TRUE)", node, p.TenantID).Scan(&kind).Error; err != nil {
		return err
	}
	if kind == "local" {
		return errLocalRunnerForbidden
	}
	return nil
}

func (h *handler) authorizeContextLocalNode(ctx context.Context, tenant, node string) error {
	p, _ := httpx.PrincipalFrom(ctx)
	if p.TenantID != "" && p.TenantID != tenant {
		return errLocalRunnerForbidden
	}
	p.TenantID = tenant
	return h.authorizeLocalNode(ctx, p, node)
}

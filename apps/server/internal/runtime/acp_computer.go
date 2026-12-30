// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"net/http"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// ACP conversations always run on the Space server computer: the adapter is
// started there and pinned (acpComputerId). A computer chosen earlier for an
// ACP session is ignored.
const acpCodeComputerFixed = "acp_computer_fixed"

func (h *handler) isACPConversation(ctx context.Context, tenant, session string) bool {
	if session == "" {
		return false
	}
	var kind string
	if err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT COALESCE(kind,'') FROM cloud_agent_sessions WHERE tenant_id=? AND id=?`), tenant, session).Scan(&kind); err != nil {
		return false
	}
	return kind == "acp"
}

func writeACPComputerFixed(w http.ResponseWriter) {
	httpx.JSON(w, http.StatusConflict, map[string]any{"error": "ACP 对话固定在空间的服务器电脑上，不能切换电脑。", "code": acpCodeComputerFixed})
}

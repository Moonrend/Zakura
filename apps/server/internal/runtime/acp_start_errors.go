// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// Stable codes for ACP draft and startup failures. Clients map the code; the
// Chinese error text is a ready-to-show fallback and errorDetail the cause.
const (
	acpCodeProfileNotFound = "acp_profile_not_found"
	acpCodeDisabled        = "acp_disabled"
	acpCodeProfileInvalid  = "acp_profile_invalid"
	acpCodeImageNotReady   = "acp_image_not_ready"
	acpCodeLoginRequired   = "acp_login_required"
	acpCodeBusy            = "acp_busy"
	acpCodeMCPUnavailable  = "acp_mcp_unavailable"
	acpCodeStartFailed     = "acp_start_failed"
	acpCodeBadRequest      = "acp_bad_request"
	acpCodeProjectMount    = "acp_project_unavailable"
	acpCodeWorkspaceTrust  = "acp_workspace_trust_required"
)

// errACPProfileDisabled keeps errors.Is(err, ErrNotFound) for existing callers.
var errACPProfileDisabled error = acpNotFoundError{"ACP profile is disabled"}
var errACPWorkspaceTrust = errors.New("ACP workspace trust required")

type acpNotFoundError struct{ text string }

func (e acpNotFoundError) Error() string        { return e.text }
func (e acpNotFoundError) Is(target error) bool { return target == ErrNotFound }

// acpProfileInvalidError is an incomplete or unsupported Agent configuration.
type acpProfileInvalidError struct{ text string }

func (e acpProfileInvalidError) Error() string { return e.text }

// acpImageError is a missing or unpullable adapter image.
type acpImageError struct{ err error }

func (e acpImageError) Error() string { return "pull ACP adapter: " + e.err.Error() }
func (e acpImageError) Unwrap() error { return e.err }

// acpMCPUnavailableError is a Zakura MCP attachment that blocks the session
// for a security reason (actor, grant or OAuth lifetime), not configuration.
type acpMCPUnavailableError struct{ err error }

func (e acpMCPUnavailableError) Error() string { return e.err.Error() }
func (e acpMCPUnavailableError) Unwrap() error { return e.err }

// acpStartFailedError marks an otherwise unclassified startup failure.
type acpStartFailedError struct{ err error }

func (e acpStartFailedError) Error() string { return e.err.Error() }
func (e acpStartFailedError) Unwrap() error { return e.err }

type acpErrorClass struct {
	status        int
	code, message string
}

// Fail before creating a draft or disturbing a reconnecting session. Only
// diagnose a disconnect when the authorized execution target is known. Other
// resolution errors are handled by the normal start under its workspace lease.
func (h *handler) checkACPNode(ctx context.Context, tenant, agent, sid string) error {
	exec, err := resolveACPHost(ctx, h, tenant, agent, sid)
	if err != nil {
		return nil
	}
	_, err = h.hub.get(exec.nodeID)
	return err
}

// classifyACPStartError returns ok=false for errors that are not startup
// failures, so later runtime errors keep their plain text.
func classifyACPStartError(err error) (acpErrorClass, bool) {
	var invalid acpProfileInvalidError
	var image acpImageError
	var mcp acpMCPUnavailableError
	var started acpStartFailedError
	switch {
	case err == nil:
		return acpErrorClass{}, false
	case errors.Is(err, errACPProfileDisabled):
		return acpErrorClass{http.StatusConflict, acpCodeDisabled, "此 Agent 已在空间设置中停用，请先启用。"}, true
	case errors.Is(err, ErrNotFound):
		return acpErrorClass{http.StatusNotFound, acpCodeProfileNotFound, "找不到此 Agent 的配置，请在空间设置中添加。"}, true
	case errors.As(err, &invalid):
		return acpErrorClass{http.StatusBadRequest, acpCodeProfileInvalid, "此 Agent 的配置不完整，请在空间设置中检查登录方式和必填项。"}, true
	case acpAuthNodeOffline(err):
		return acpErrorClass{http.StatusServiceUnavailable, acpAuthCodeNodeOffline, acpTextNodeOffline}, true
	case errors.As(err, &image):
		return acpErrorClass{http.StatusServiceUnavailable, acpCodeImageNotReady, "Agent 镜像尚未就绪，请在空间设置中下载镜像后重试。"}, true
	case acpAuthRequired(err):
		return acpErrorClass{http.StatusConflict, acpCodeLoginRequired, "此 Agent 需要先登录，请在空间设置中完成登录。"}, true
	case errors.Is(err, errACPWorkspaceTrust):
		return acpErrorClass{http.StatusConflict, acpCodeWorkspaceTrust, "Cursor 需要信任当前目录。请在 Agent 设置中确认工作区信任后重连。"}, true
	case errors.Is(err, errACPCleanupUnconfirmed):
		// A quarantine left by an earlier cleanup; a reconcile lifts it.
		return acpErrorClass{http.StatusConflict, acpAuthCodeCleanupPending, acpTextCleanupPending}, true
	case errors.Is(err, errACPCredentialBusy), errors.Is(err, errACPRuntimeBusy), errors.Is(err, errACPAuthBusy):
		return acpErrorClass{http.StatusConflict, acpCodeBusy, "Agent 正在登录或运行中，请稍后再试。"}, true
	case strings.Contains(err.Error(), "workspace subpath"):
		// The runner refused a project mount (missing, not a directory, symlink).
		return acpErrorClass{http.StatusConflict, acpCodeProjectMount, "无法只挂载这个项目的目录：目录不存在、不是文件夹或是符号链接。请检查项目目录后重试。"}, true
	case errors.As(err, &mcp):
		return acpErrorClass{http.StatusBadGateway, acpCodeMCPUnavailable, "无法为此 Agent 连接 Zakura 的工具（MCP），请重新连接；如果仍然失败，请检查空间的 MCP 配置和发起人的权限。"}, true
	case errors.As(err, &started):
		return acpErrorClass{http.StatusBadGateway, acpCodeStartFailed, "Agent 启动失败，请稍后重试；详情见运行日志。"}, true
	}
	return acpErrorClass{}, false
}

// acpStartFailure classifies any startup error, defaulting to acp_start_failed.
func acpStartFailure(err error) acpErrorClass {
	if class, ok := classifyACPStartError(err); ok {
		return class
	}
	class, _ := classifyACPStartError(acpStartFailedError{err})
	return class
}

// setACPErrorState records a coded startup failure in a runtime snapshot.
func setACPErrorState(state map[string]any, err error, class acpErrorClass) {
	state["state"], state["error"], state["code"], state["errorDetail"] = "error", class.message, class.code, err.Error()
}

func writeACPStartError(w http.ResponseWriter, err error) {
	class := acpStartFailure(err)
	httpx.JSON(w, class.status, map[string]any{"error": class.message, "code": class.code, "errorDetail": err.Error()})
}

func writeACPBadRequest(w http.ResponseWriter, err error) {
	httpx.JSON(w, http.StatusBadRequest, map[string]any{"error": "创建对话的请求无效。", "code": acpCodeBadRequest, "errorDetail": err.Error()})
}

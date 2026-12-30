// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"errors"
	"net/http"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// Coded MCP client errors. The code prefixes Error() so it survives the
// plain-text paths (tool results, run logs, last_error) and the UI can match it.
const (
	// An upstream request needs user input but no user can answer: automations,
	// background runs, Space MCP connections without an interactive client.
	mcpCodeInputUnavailable = "mcp_input_unavailable"
	// The upstream kept returning input_required past the round cap.
	mcpCodeInputRoundLimit = "mcp_input_round_limit"
	// The multi round-trip exchange exceeded its overall deadline.
	mcpCodeInputTimeout = "mcp_input_timeout"
	// A malformed input_required result or task.
	mcpCodeInputInvalid = "mcp_input_invalid"
	// Sampling is deprecated and never declared; requests for it are declined.
	mcpCodeSamplingUnsupported = "mcp_sampling_unsupported"
	mcpCodeTaskFailed          = "mcp_task_failed"
	mcpCodeTaskCancelled       = "mcp_task_cancelled"
	mcpCodeTaskTimeout         = "mcp_task_timeout"
	// The upstream rejected the credential and refreshing it failed (or is
	// impossible). The UI offers to reconnect the server.
	mcpCodeAuthRequired = "mcp_auth_required"
)

type mcpCodedError struct {
	Code    string
	Message string
	Err     error
}

func (e *mcpCodedError) Error() string { return e.Code + ": " + e.Message }
func (e *mcpCodedError) Unwrap() error { return e.Err }

func mcpCoded(code, message string) error { return &mcpCodedError{Code: code, Message: message} }

// mcpErrorCode returns the coded MCP error in err, if any.
func mcpErrorCode(err error) string {
	var coded *mcpCodedError
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

// writeMCPError writes coded MCP errors as {error, code} so HTTP callers can
// branch on the code; other errors keep the usual status mapping.
func writeMCPError(w http.ResponseWriter, err error) {
	if code := mcpErrorCode(err); code != "" {
		httpx.JSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": code})
		return
	}
	statusErr(w, err)
}

package runtime

import (
	"net/http"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

// computerErrorBody carries a stable code next to the diagnostic message so
// clients never have to show or parse the English text. Runtime, when present,
// is the runtime the client should continue with (for example an ended runtime
// it may replace).
type computerErrorBody struct {
	Error   string                   `json:"error"`
	Code    string                   `json:"code,omitempty"`
	Runtime *computerRuntimeResponse `json:"runtime,omitempty"`
}

func writeComputerError(w http.ResponseWriter, status int, code, message string, runtime *computerRuntimeResponse) {
	httpx.JSON(w, status, computerErrorBody{Error: message, Code: code, Runtime: runtime})
}

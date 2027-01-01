package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"path"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// Provider adapters expose list/read/write. Use full binary reads for the
// editor and downloads so the agent's text preview limit cannot truncate a save.
func (h *handler) providerWorkspace(exec *resolvedExecution) *remoteWorkspace {
	return &remoteWorkspace{spaceID: exec.spaceID, providerCall: func(ctx context.Context, method string, params map[string]any, out any) error {
		target := builtinStringArg(params, "path")
		var op string
		switch method {
		case "host.fs.list":
			op = "list"
		case "host.fs.read":
			op = "readFile"
		case "host.fs.write":
			op = "write"
			data, err := base64.StdEncoding.DecodeString(builtinStringArg(params, "base64"))
			if err != nil {
				return err
			}
			params["content"] = string(data)
		default:
			return errors.New("这台电脑不支持此文件操作")
		}
		raw, err := h.computerFiles(ctx, exec, op, params)
		if err != nil {
			return err
		}
		if op == "list" {
			var listing struct {
				Entries []runnerFSEntry `json:"entries"`
			}
			if err = json.Unmarshal(raw, &listing); err != nil {
				return err
			}
			// Provider paths may already include /workspace or the login home.
			for i, entry := range listing.Entries {
				listing.Entries[i].Path = path.Join("/", target, entry.Name)
			}
			raw, err = json.Marshal(map[string]any{"path": target, "entries": listing.Entries})
			if err != nil {
				return err
			}
		}
		return json.Unmarshal(raw, out)
	}}
}

func providerReadLimit(op string, args map[string]any) int64 {
	if max, ok := args["max"].(int64); op == "readFile" && ok && max > 0 && max <= maxWorkspaceUpload {
		return max + 1
	}
	return agentFSReadMaxBytes
}

func providerReadResult(op, resolved string, args map[string]any, raw []byte) (json.RawMessage, error) {
	if op == "readFile" {
		if int64(len(raw)) >= providerReadLimit(op, args) {
			return nil, errors.New("文件过大")
		}
		return builtinJSON(map[string]any{"path": args["path"], "base64": raw})
	}
	offset, limit := fsReadWindow(args)
	return fsReadContent(resolved, raw, offset, limit)
}

// Bind every workbench request to the computer that showed the file. An old
// editor must never save into the new selection, even if the paths match.
func (h *handler) computerFilesRoute(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session := chi.URLParam(r, "sid")
		space, ok := h.workbenchSpace(w, r, session)
		if !ok {
			return
		}
		ctx, tenant, id := r.Context(), principal(r).TenantID, computerIDParam(r)
		if err := h.requireSpaceNotDeleting(ctx, tenant, space); err != nil {
			statusErr(w, err)
			return
		}
		var c computers.Computer
		var err error
		switch {
		case session == "":
			c, err = h.computerStore().Get(ctx, tenant, space, id)
		case h.isACPConversation(ctx, tenant, session):
			c, err = h.computerStore().ServerComputer(ctx, tenant, space)
		default:
			c, _, err = h.computerStore().SessionComputer(ctx, tenant, space, session)
		}
		if err != nil {
			computerStatusError(w, err)
			return
		}
		if c.ID != id {
			httpx.Error(w, http.StatusConflict, "对话使用的电脑已更改")
			return
		}
		if c.IsServer() {
			h.withWorkspaceWrite(w, r, space, next)
			return
		}
		if err = h.authorizeContextLocalNode(ctx, tenant, c.RuntimeNodeID); err != nil {
			httpx.Error(w, http.StatusForbidden, "computer scope denied")
			return
		}
		exec, err := h.resolveReadyComputer(ctx, tenant, space, c, session, computers.Files)
		if err != nil {
			httpx.Error(w, http.StatusConflict, "这台电脑的文件暂时不可用")
			return
		}
		next(w, r.WithContext(context.WithValue(ctx, computerExecKey{}, exec)))
	}
}

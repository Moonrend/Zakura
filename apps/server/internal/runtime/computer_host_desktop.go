package runtime

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
)

// A host desktop is a live grant from an opted-in, tenant-owned login session.
// Never infer it from the provider, OS, Docker readiness or an offline record.
func (h *handler) hostDisplayAvailable(ctx context.Context, c computers.Computer) bool {
	if c.Provider != computers.RemoteAgent || c.IsServer() || !c.Has(computers.PTY) || !c.Has(computers.Commands) || !c.Has(computers.Files) || h.hub == nil {
		return false
	}
	s, err := h.hub.get(c.RuntimeNodeID)
	if err != nil {
		return false
	}
	info := s.info.Load()
	var caps struct{ HostDesktop bool }
	if info == nil || info.Kind != "computer" || json.Unmarshal(info.Capabilities, &caps) != nil || !caps.HostDesktop {
		return false
	}
	var count int64
	return s.binding(ctx, s.generation).Where("EXISTS ("+approvedDirectRuntime+")", c.TenantID, c.SpaceID, c.ID, c.RuntimeNodeID).Count(&count).Error == nil && count == 1
}

func (h *handler) runHostDesktop(ctx context.Context, exec *resolvedExecution, name string, args map[string]any) (json.RawMessage, error) {
	if !h.directRuntimeCurrent(ctx, exec) || !h.hostDisplayAvailable(ctx, exec.computer) {
		return nil, errors.New("直连电脑的桌面不可用，请检查本机授权")
	}
	s, err := h.hub.get(exec.nodeID)
	if err != nil {
		return nil, err
	}
	if name == "computer_screenshot" {
		var jpg []byte
		if err = s.call(ctx, "host.desktop", map[string]string{"action": "frame"}, &jpg); err != nil {
			return nil, err
		}
		if len(jpg) == 0 || len(jpg) > screenshotImageMaxB64*3/4 {
			return nil, errors.New("invalid desktop frame")
		}
		path := "/.zakura/screenshots/shot-" + rand.Text() + ".jpg"
		remote := remoteWorkspace{runner: s, root: exec.hostRoot, spaceID: exec.spaceID, privateWrites: true, validate: h.directFileValidator(exec)}
		if _, err = remote.write(ctx, path, jpg); err != nil {
			return nil, err
		}
		out := map[string]any{"size": len(jpg), "path": path}
		if wantsToolImages(ctx) {
			out["image"] = map[string]any{"mimeType": "image/jpeg", "data": base64.StdEncoding.EncodeToString(jpg)}
		}
		return builtinJSON(out)
	}
	switch name {
	case "computer_click", "computer_type", "computer_key", "desktop_info":
	default:
		return nil, errors.New("unsupported desktop action")
	}
	params := map[string]any{"action": name}
	for _, k := range []string{"x", "y", "button", "count", "move_first", "text", "delay_ms", "key"} {
		if v, ok := args[k]; ok {
			params[k] = v
		}
	}
	var out json.RawMessage
	if err = s.call(ctx, "host.desktop", params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (h *handler) computerDesktopProxy(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("token")
	ticket, err := h.verifyComputerChannel(r.Context(), raw, chi.URLParam(r, "id"), computerIDParam(r), "desktop")
	if err != nil {
		httpx.Error(w, 401, "invalid desktop ticket")
		return
	}
	lease, err := h.acquireSpaceInfrastructure(r.Context(), ticket.TenantID, ticket.SpaceID)
	if err != nil {
		h.serverComputerLifecycleError(w, err)
		return
	}
	defer lease.release()
	exec, actorCtx, err := h.computerTicketTarget(r.Context(), ticket)
	if err != nil {
		httpx.Error(w, 409, "desktop unavailable")
		return
	}
	s, err := h.hub.get(exec.nodeID)
	if err != nil || h.consumeComputerTicket(actorCtx, ticket, raw) != nil {
		httpx.Error(w, 401, "desktop ticket unavailable")
		return
	}
	// TransportBoundary validates configured Web origins for every upgrade.
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	actor, _ := httpx.PrincipalFrom(actorCtx)
	ticket.UserID = actor.UserID
	ctx, cancel := context.WithCancel(httpx.WithPrincipal(h.deps.RunContext(), actor))
	defer cancel()
	conn := &desktopConn{Conn: websocket.NetConn(ctx, ws, websocket.MessageBinary), ws: ws, cancel: cancel}
	defer conn.Close()
	ws.SetReadLimit(32768)
	bridge := &workspaceBridge{conn: conn, done: make(chan struct{})}
	liveWorkspaceBridges.Lock()
	liveWorkspaceBridges.items[bridge] = ticket
	liveWorkspaceBridges.Unlock()
	defer func() {
		liveWorkspaceBridges.Lock()
		delete(liveWorkspaceBridges.items, bridge)
		close(bridge.done)
		liveWorkspaceBridges.Unlock()
	}()
	lease.release()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	go h.watchComputerTerminal(ctx, bridge, ticket, ticker.C)
	// One frame per request provides backpressure without accumulating images.
	frames := time.NewTicker(100 * time.Millisecond)
	defer frames.Stop()
	for {
		kind, data, err := ws.Read(ctx)
		if err != nil || kind != websocket.MessageText {
			return
		}
		var params map[string]any
		if json.Unmarshal(data, &params) != nil {
			return
		}
		action, _ := params["action"].(string)
		switch action {
		case "frame":
			select {
			case <-ctx.Done():
				return
			case <-frames.C:
			}
		case "computer_key", "computer_type", "computer_click", "scroll":
		default:
			return
		}
		call, stop := context.WithTimeout(ctx, 5*time.Second)
		if !h.directRuntimeCurrent(call, exec) {
			stop()
			return
		}
		if action == "frame" {
			var jpg []byte
			err = s.call(call, "host.desktop", map[string]string{"action": "frame"}, &jpg)
			if err == nil && (len(jpg) == 0 || len(jpg) > screenshotImageMaxB64*3/4) {
				err = errors.New("invalid desktop frame")
			}
			if err == nil {
				err = ws.Write(call, websocket.MessageBinary, jpg)
			}
		} else {
			params["delay_ms"] = 0
			err = s.call(call, "host.desktop", params, nil)
		}
		stop()
		if err != nil {
			return
		}
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

type acpRemoteRef struct {
	session, user string
	expires       time.Time
	version       uint64
}

func (h *handler) acpSessionControl(r *http.Request) (*acpLiveRuntime, error) {
	p := principal(r)
	agent, sid := chi.URLParam(r, "id"), chi.URLParam(r, "sid")
	if p.APIKey || p.IsResourceBound() || strings.HasPrefix(sid, acpTaskPrefix) || h.acp == nil {
		return nil, ErrNotFound
	}
	if err := httpx.AuthorizeResource(r.Context(), h.deps, p, "", agent); err != nil {
		return nil, err
	}
	s, err := h.store.GetSession(r.Context(), p.TenantID, agent, sid)
	if err != nil || !canAccessSession(p, string(s.Origin)) {
		return nil, ErrNotFound
	}
	return h.acp.ensure(context.WithValue(r.Context(), acpExistingOnlyKey{}, true), p.TenantID, agent, sid)
}

func (h *handler) acpCancelChild(w http.ResponseWriter, r *http.Request) {
	rt, err := h.acpSessionControl(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	var b struct {
		ChildSessionID string `json:"childSessionId"`
		RuntimeID      string `json:"runtimeId"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid request")
		return
	}
	rt.mu.Lock()
	child := rt.subagents[b.ChildSessionID]
	ok := child.active() && child.cancel && rt.loadRPC == "" && b.RuntimeID == rt.processID
	rt.mu.Unlock()
	if !ok {
		statusErr(w, ErrConflict)
		return
	}
	if err = rt.notify(r.Context(), "session/cancel", map[string]any{"sessionId": b.ChildSessionID}); err != nil {
		statusErr(w, err)
		return
	}
	rt.mu.Lock()
	var pending []acpInbound
	for _, cb := range rt.callbackCancels {
		if cb.child == b.ChildSessionID {
			cb.requested = true
			cb.cancel()
		}
	}
	for k, p := range rt.inbound {
		if p.child == b.ChildSessionID && rt.callbackCancels[k] == nil {
			pending = append(pending, rt.takeFormLocked(k))
		}
	}
	rt.mu.Unlock()
	for _, p := range pending {
		rt.cancelForm(p)
	}
	httpx.JSON(w, 200, map[string]bool{"requested": true})
}

func (h *handler) acpRemoteSessions(w http.ResponseWriter, r *http.Request) {
	if !h.requireACPLoginManage(w, r) {
		return
	}
	rt, err := h.acpSessionControl(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	var body struct {
		Cursor  *string `json:"cursor"`
		Token   string  `json:"token"`
		Confirm bool    `json:"confirm"`
	}
	if httpx.DecodeJSON(r, &body) != nil {
		httpx.Error(w, 400, "invalid request")
		return
	}
	if !rt.beginOperation() {
		statusErr(w, ErrConflict)
		return
	}
	defer rt.endOperation()
	ctx, cancel := context.WithTimeout(r.Context(), acpRPCShortTimeout)
	defer cancel()
	user := principal(r).UserID
	w.Header().Set("Cache-Control", "no-store")
	rt.mu.Lock()
	version := rt.authStatusUpdates
	current := rt.acpSessionID
	rt.mu.Unlock()
	if current == "" {
		statusErr(w, ErrConflict)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/delete") {
		ref, ok := rt.remoteSessions[body.Token]
		if !ok || !rt.deleteSupported || !body.Confirm || ref.user != user || ref.version != version || time.Now().After(ref.expires) || ref.session == current {
			statusErr(w, ErrConflict)
			return
		}
		h.acp.mu.Lock()
		busy := false
		for _, other := range h.acp.runtimes {
			if other.profileKey() == rt.profileKey() && !other.isClosed() {
				other.mu.Lock()
				busy = busy || other.acpSessionID == ref.session || other.subagents[ref.session] != nil
				other.mu.Unlock()
			}
		}
		h.acp.mu.Unlock()
		if busy {
			httpx.Error(w, 409, "请先关闭正在使用该会话的进程")
			return
		}
		err = rt.call(ctx, "session/delete", map[string]any{"sessionId": ref.session}, nil)
		var rpc *acpRPCError
		if err != nil && !(errors.As(err, &rpc) && rpc.Code == -32002) {
			httpx.Error(w, 502, "远端会话删除失败")
			return
		}
		delete(rt.remoteSessions, body.Token)
		httpx.JSON(w, 200, map[string]bool{"deleted": true})
		return
	}
	if !rt.listSupported {
		statusErr(w, ErrConflict)
		return
	}
	params := map[string]any{"cwd": rt.workingDir}
	if body.Cursor != nil {
		params["cursor"] = *body.Cursor
	}
	var page struct {
		Sessions []struct {
			ID                    string `json:"sessionId"`
			Cwd, Title, UpdatedAt string
			AdditionalDirectories []string
		}
		Next *string `json:"nextCursor"`
	}
	if err = rt.call(ctx, "session/list", params, &page); err != nil {
		httpx.Error(w, 502, "无法读取远端会话")
		return
	}
	rt.mu.Lock()
	changed := version != rt.authStatusUpdates
	rt.mu.Unlock()
	if changed {
		statusErr(w, ErrConflict)
		return
	}
	if rt.remoteSessions == nil || body.Cursor == nil {
		rt.remoteSessions = map[string]acpRemoteRef{}
	}
	items := []map[string]any{}
	for _, s := range page.Sessions {
		if s.Cwd != rt.workingDir || s.ID == "" {
			continue
		}
		allowed := true
		for _, dir := range s.AdditionalDirectories {
			if clean, e := acpWorkspacePath(dir); e != nil || clean != dir || !insideACPRoots(dir, rt.workingDir, rt.additionalDirectories) {
				allowed = false
			}
		}
		if !allowed {
			continue
		}
		item := map[string]any{"sessionId": s.ID, "title": s.Title, "updatedAt": s.UpdatedAt, "current": s.ID == current}
		if rt.deleteSupported && s.ID != current && len(rt.remoteSessions) < 1000 {
			token := newEventID()
			rt.remoteSessions[token] = acpRemoteRef{s.ID, user, time.Now().Add(5 * time.Minute), version}
			item["token"] = token
		}
		items = append(items, item)
	}
	httpx.JSON(w, 200, map[string]any{"sessions": items, "nextCursor": page.Next})
}

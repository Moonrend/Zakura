// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

type zakuraBotSocket struct {
	h       *handler
	conn    net.Conn
	rw      *bufio.ReadWriter
	writeMu sync.Mutex
	spaceID string
	actor   httpx.Principal
}

var liveZakuraBotSockets = struct {
	sync.Mutex
	items map[*zakuraBotSocket]httpx.Principal
}{items: map[*zakuraBotSocket]httpx.Principal{}}

func (s *zakuraBotSocket) send(value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(raw) > 1_000_000 {
		return errors.New("channel output frame too large")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return writeWSFrame(s.rw.Writer, 0x1, raw)
}

func (s *zakuraBotSocket) fail(message string, code uint16, fatal bool, correlation map[string]any) {
	frame := map[string]any{"type": "error", "message": message, "fatal": fatal}
	for key, value := range correlation {
		frame[key] = value
	}
	_ = s.send(frame)
	reason := []byte(message)
	if len(reason) > 100 {
		reason = reason[:100]
	}
	payload := append([]byte{byte(code >> 8), byte(code)}, reason...)
	s.writeMu.Lock()
	_ = writeWSFrame(s.rw.Writer, 0x8, payload)
	s.writeMu.Unlock()
}

func (h *handler) zakuraBotWS(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || !strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") {
		httpx.Error(w, http.StatusUpgradeRequired, "websocket upgrade required; authenticate with a hello frame")
		return
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	hijacker, ok := w.(http.Hijacker)
	if !ok || key == "" {
		httpx.Error(w, http.StatusBadRequest, "invalid websocket handshake")
		return
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	sum := sha1.Sum([]byte(key + wsGUID))
	accept := base64.StdEncoding.EncodeToString(sum[:])
	_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + accept + "\r\n\r\n")
	if rw.Flush() != nil {
		return
	}
	socket := &zakuraBotSocket{h: h, conn: conn, rw: rw}
	if r.URL.RawQuery != "" {
		socket.fail("Credentials must be sent in hello, never the URL", 1008, true, nil)
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	opcode, payload, err := readWSFrameSized(rw.Reader, 1_000_000)
	if err != nil {
		socket.fail("Timed out waiting for hello; reconnect and authenticate", 4408, false, nil)
		return
	}
	if opcode != 0x1 {
		socket.fail("Expected a JSON text frame", 1008, true, nil)
		return
	}
	var hello struct {
		Type     string `json:"type"`
		SpaceID  string `json:"spaceId"`
		Protocol int    `json:"protocol"`
		Token    string `json:"token"`
		Client   struct {
			Name, Version string
		} `json:"client"`
	}
	if json.Unmarshal(payload, &hello) != nil || hello.Type != "hello" {
		socket.fail("Authenticate with hello first", 4401, true, nil)
		return
	}
	if hello.Protocol != 1 || hello.Token == "" || len(hello.Token) > 4096 || hello.Client.Name == "" || hello.Client.Version == "" {
		socket.fail("Invalid channel frame or unsupported protocol", 1008, true, nil)
		return
	}
	actor, err := h.authenticateZakuraBot(r.Context(), hello.Token)
	if err != nil {
		socket.fail("Sign in with Zakura to use the channel", 4401, true, nil)
		return
	}
	socket.actor = actor
	socket.spaceID = hello.SpaceID
	liveZakuraBotSockets.Lock()
	liveZakuraBotSockets.items[socket] = actor
	liveZakuraBotSockets.Unlock()
	defer func() {
		liveZakuraBotSockets.Lock()
		delete(liveZakuraBotSockets.items, socket)
		liveZakuraBotSockets.Unlock()
	}()
	_ = conn.SetReadDeadline(actor.OAuthExpiresAt)
	agents, bindings, err := h.zakuraSpaceRoster(r.Context(), actor, socket.spaceID)
	if err != nil {
		socket.fail("Zakura Bot is temporarily unavailable", 1011, false, nil)
		return
	}
	if err := socket.send(map[string]any{"type": "ready", "protocol": 1, "agents": agents, "capabilities": []string{"agents", "history", "files", "desktop_frames", "interactions"}}); err != nil {
		return
	}
	streamCtx, stopStream := context.WithCancel(r.Context())
	defer stopStream()
	go h.watchZakuraBotMessages(streamCtx, socket, actor)
	for {
		opcode, payload, err = readWSFrameSized(rw.Reader, 1_000_000)
		if err != nil {
			return
		}
		switch opcode {
		case 0x8:
			socket.writeMu.Lock()
			_ = writeWSFrame(rw.Writer, 0x8, nil)
			socket.writeMu.Unlock()
			return
		case 0x9:
			socket.writeMu.Lock()
			_ = writeWSFrame(rw.Writer, 0xA, payload)
			socket.writeMu.Unlock()
			continue
		case 0x1:
		default:
			socket.fail("Expected a JSON text frame", 1008, true, nil)
			return
		}
		var frame struct {
			Type            string       `json:"type"`
			AgentID         string       `json:"agentId"`
			ClientMessageID string       `json:"clientMessageId"`
			RequestID       string       `json:"requestId"`
			Text            string       `json:"text"`
			Attachments     []botFileRef `json:"attachments"`
		}
		if json.Unmarshal(payload, &frame) != nil {
			socket.fail("Malformed channel JSON", 1008, true, nil)
			return
		}
		switch frame.Type {
		case "ping":
			if nextAgents, nextBindings, err := h.zakuraSpaceRoster(r.Context(), actor, socket.spaceID); err == nil {
				bindings = nextBindings
				_ = socket.send(map[string]any{"type": "agents", "agents": nextAgents})
			}
			_ = socket.send(map[string]any{"type": "pong"})
		case "send":
			if frame.AgentID == "" || frame.ClientMessageID == "" || len(frame.AgentID) > 256 || len(frame.ClientMessageID) > 200 || (strings.TrimSpace(frame.Text) == "" && len(frame.Attachments) == 0) || len(frame.Attachments) > 10 || len([]rune(frame.Text)) > 4000 {
				_ = socket.send(map[string]any{"type": "error", "message": "Use 1–4000 characters per message", "agentId": frame.AgentID, "clientMessageId": frame.ClientMessageID})
				continue
			}
			if grp, grpErr := h.authorizeBotGroup(r.Context(), actor, frame.AgentID); grpErr == nil {
				var rawRefs json.RawMessage
				if len(frame.Attachments) > 0 {
					rawRefs, _ = json.Marshal(frame.Attachments)
				}
				atts, attErr := h.normalizeGroupAttachments(r.Context(), actor.TenantID, grp.ID, rawRefs)
				if attErr != nil {
					_ = socket.send(map[string]any{"type": "error", "message": attErr.Error(), "agentId": frame.AgentID, "clientMessageId": frame.ClientMessageID})
					continue
				}
				ev, _, sendErr := h.sendGroupUserMessage(r.Context(), actor, grp.ID, frame.ClientMessageID, strings.TrimSpace(frame.Text), "", atts)
				if sendErr != nil {
					_ = socket.send(map[string]any{"type": "error", "message": sendErr.Error(), "agentId": frame.AgentID, "clientMessageId": frame.ClientMessageID})
					continue
				}
				_ = socket.send(groupEventToWSFrame(grp.ID, ev))
				continue
			}
			bindingID := bindings[frame.AgentID]
			if bindingID == "" {
				_ = socket.send(map[string]any{"type": "error", "message": "This device cannot access the requested agent", "agentId": frame.AgentID, "clientMessageId": frame.ClientMessageID})
				continue
			}
			if err := h.zakuraBotSend(r.Context(), socket, actor, frame.AgentID, bindingID, frame.ClientMessageID, strings.TrimSpace(frame.Text), frame.Attachments...); err != nil {
				_ = socket.send(map[string]any{"type": "error", "message": err.Error(), "agentId": frame.AgentID, "clientMessageId": frame.ClientMessageID})
			}
		case "interrupt":
			if len(frame.RequestID) > 256 {
				socket.fail("Invalid stop request", 1008, true, nil)
				return
			}
			if grp, grpErr := h.authorizeBotGroup(r.Context(), actor, frame.AgentID); grpErr == nil {
				h.interruptBotGroup(r.Context(), actor, grp)
				ack := map[string]any{"type": "interrupt_ack", "agentId": frame.AgentID}
				if frame.RequestID != "" {
					ack["requestId"] = frame.RequestID
				}
				_ = socket.send(ack)
				continue
			}
			bindingID := bindings[frame.AgentID]
			if bindingID == "" {
				_ = socket.send(map[string]any{"type": "error", "message": "This conversation is no longer available", "agentId": frame.AgentID})
				continue
			}
			if err := h.interruptZakuraBot(r.Context(), actor, frame.AgentID, bindingID); err != nil {
				_ = socket.send(map[string]any{"type": "error", "message": "Could not stop this reply. Try again.", "agentId": frame.AgentID, "turnEnded": false})
				continue
			}
			// A queued turn may already be running. Only the watcher reports activity.
			ack := map[string]any{"type": "interrupt_ack", "agentId": frame.AgentID}
			if frame.RequestID != "" {
				ack["requestId"] = frame.RequestID
			}
			_ = socket.send(ack)
		case "hello":
			socket.fail("Wait for ready before sending channel data", 1008, true, nil)
			return
		default:
			socket.fail("Invalid channel frame or unsupported protocol", 1008, true, nil)
			return
		}
	}
}

func (h *handler) authenticateZakuraBot(ctx context.Context, raw string) (httpx.Principal, error) {
	p, err := httpx.AuthenticateOAuthAccess(ctx, h.deps, raw)
	if err != nil {
		return httpx.Principal{}, err
	}
	for _, scope := range strings.Fields(p.OAuthScope) {
		if scope == "api" {
			return p, nil
		}
	}
	return httpx.Principal{}, errors.New("insufficient scope")
}

func (h *handler) zakuraBotRoster(ctx context.Context, actor httpx.Principal) ([]map[string]any, map[string]string, error) {
	return h.zakuraSpaceRoster(ctx, actor, "")
}

func (h *handler) zakuraSpaceRoster(ctx context.Context, actor httpx.Principal, space string) ([]map[string]any, map[string]string, error) {
	if space == "" {
		space = actor.SpaceID
	}
	query := h.deps.Gorm.WithContext(ctx).Table("agents AS a")
	if space != "" {
		query = query.Where("a.space_id = ?", space)
	}
	if actor.SpaceID != "" {
		query = query.Where("a.space_id = ?", actor.SpaceID)
	}
	if actor.AgentID != "" {
		query = query.Where("a.id = ?", actor.AgentID)
	}

	type rosterAgent struct {
		ID             string  `gorm:"column:id"`
		Name           string  `gorm:"column:name"`
		Description    string  `gorm:"column:description"`
		SpaceID        string  `gorm:"column:space_id"`
		SpaceName      string  `gorm:"column:space_name"`
		AvatarColor    *string `gorm:"column:avatar_color"`
		AvatarShape    *string `gorm:"column:avatar_shape"`
		AvatarURL      *string `gorm:"column:avatar_url"`
		EnableComputer bool    `gorm:"column:enable_computer"`
	}
	var loaded []rosterAgent
	err := query.Select("a.id AS id, a.name AS name, a.description AS description, a.space_id AS space_id, s.name AS space_name, a.avatar_color AS avatar_color, a.avatar_shape AS avatar_shape, a.avatar_url AS avatar_url, s.enable_computer AS enable_computer").Joins("JOIN spaces s ON s.id = a.space_id").Where("a.tenant_id = ? AND a.description != 'Bot group' AND a.config_json NOT LIKE '%\"botGroupMembers\"%'", actor.TenantID).Order("a.created_at, a.id").Find(&loaded).Error
	if err != nil {
		return nil, nil, err
	}
	deref := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	agents := []map[string]any{}
	bindings := map[string]string{}
	for _, item := range loaded {
		if httpx.AuthorizeResource(ctx, h.deps, actor, item.SpaceID, item.ID) != nil {
			continue
		}
		var bindingID string

		var bindingRow struct {
			ID string `gorm:"column:id"`
		}
		err := h.deps.Gorm.WithContext(ctx).Table("agent_channel_bindings").Select("id").Where("tenant_id = ? AND agent_id = ? AND platform = 'zakurabot'", actor.TenantID, item.ID).Order("created_at, id").Take(&bindingRow).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			bindingID = "account-agent:" + item.ID
			now := runtimeTimeString(h.store.now())
			err = h.deps.Gorm.WithContext(ctx).Exec(`INSERT INTO agent_channel_bindings(id,tenant_id,space_id,agent_id,platform,profile_key,label,enabled,settings_json,config_enc,created_at,updated_at) VALUES(?,?,?,?,?,'remote-zakurabot','Zakura Bot',TRUE,'{"allowAll":true}','',?,?) ON CONFLICT(id) DO NOTHING`, bindingID, actor.TenantID, item.SpaceID, item.ID, "zakurabot", now, now).Error

		} else if err == nil {
			bindingID = bindingRow.ID
		}
		if err != nil {
			return nil, nil, err
		}
		bindings[item.ID] = bindingID
		agents = append(agents, map[string]any{
			"id": item.ID, "kind": "bot", "name": item.Name, "status": "idle", "color": "#1084fe", "unread": false,
			"title": "Zakura Bot", "bindingId": bindingID, "description": item.Description, "spaceId": item.SpaceID, "spaceName": item.SpaceName,
			"avatarColor": deref(item.AvatarColor), "avatarShape": deref(item.AvatarShape), "avatarUrl": deref(item.AvatarURL),
			"capabilities": map[string]any{"files": true, "desktop": item.EnableComputer, "interactions": true},
		})
	}
	return agents, bindings, nil
}

func (h *handler) zakuraBotSend(ctx context.Context, socket *zakuraBotSocket, actor httpx.Principal, agentID, bindingID, clientMessageID, text string, refs ...botFileRef) error {
	sessionID, err := h.zakuraBotSession(ctx, actor, agentID, bindingID)
	if err != nil {
		return err
	}
	// Serialize admission and acknowledgement separately from the run lock.
	mu := h.service.sessionLock("bot-send:" + sessionID)
	mu.Lock()
	defer mu.Unlock()
	var existing struct {
		FrameJSON string `gorm:"column:frame_json"`
	}
	err = h.deps.Gorm.WithContext(ctx).Table("zakurabot_messages").Select("frame_json").Where("tenant_id=? AND device_id=? AND binding_id=? AND agent_id=? AND client_message_id=?", actor.TenantID, actor.UserID, bindingID, agentID, clientMessageID).Take(&existing).Error
	if err == nil {
		var saved struct {
			Message struct {
				Text        string `json:"text"`
				Attachments []struct {
					ID string `json:"id"`
				} `json:"attachments"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(existing.FrameJSON), &saved) != nil || saved.Message.Text != text {
			return ErrConflict
		}
		if len(saved.Message.Attachments) != len(refs) {
			return ErrConflict
		}
		for i, attachment := range saved.Message.Attachments {
			if attachment.ID != refs[i].FileID {
				return ErrConflict
			}
		}
		return socket.send(json.RawMessage(existing.FrameJSON))
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	attachments, err := h.botAttachments(ctx, actor, agentID, bindingID, refs)
	if err != nil {
		return err
	}
	var user struct {
		Name string `gorm:"column:name"`
	}
	_ = h.deps.Gorm.WithContext(ctx).Table("users").Select("name").Where("id=?", actor.UserID).Take(&user).Error
	h.store.touchBotUserProfile(ctx, actor.TenantID, agentID, actor.UserID, user.Name, "dm", "", "")
	_, _, err = h.service.Start(httpx.WithPrincipal(ctx, actor), TurnRequest{Tenant: actor.TenantID, Agent: agentID, Session: sessionID, Content: text, Attachments: attachments, MessageID: clientMessageID, UserID: actor.UserID, UserName: user.Name, QueueOnConflict: true, FollowUpMode: queueModeQueue})
	if err != nil {
		return err
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("zakurabot_messages").Select("frame_json").Where("tenant_id=? AND device_id=? AND binding_id=? AND agent_id=? AND client_message_id=?", actor.TenantID, actor.UserID, bindingID, agentID, clientMessageID).Take(&existing).Error; err != nil {
		return err
	}
	return socket.send(json.RawMessage(existing.FrameJSON))
}

func (h *handler) zakuraBotSession(ctx context.Context, actor httpx.Principal, agentID, bindingID string) (string, error) {
	if grp, err := h.authorizeBotGroup(ctx, actor, agentID); err == nil {
		return grp.ID, nil
	}
	key := "zakurabot:" + actor.TenantID + ":" + actor.UserID + ":" + bindingID + ":" + agentID
	mu := h.service.sessionLock("bot-thread:" + key)
	mu.Lock()
	defer mu.Unlock()
	var thread models.AgentChannelThread
	err := h.deps.Gorm.WithContext(ctx).Where("tenant_id = ? AND binding_id = ? AND external_thread_key = ?", actor.TenantID, bindingID, key).Take(&thread).Error
	if err == nil {
		return thread.SessionID, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	origin, _ := json.Marshal(map[string]any{"platform": "zakurabot", "bindingId": bindingID, "userId": actor.UserID})
	createdBy := actor.UserID
	if actor.APIKey {
		createdBy = ""
	}
	session, err := h.store.CreateSession(ctx, actor.TenantID, createdBy, agentID, Session{Title: "Zakura Bot", Kind: "system", Origin: origin})
	if err != nil {
		return "", err
	}
	now := runtimeTimeString(h.store.now())
	tid := h.store.id()
	thread = models.AgentChannelThread{ID: &tid, TenantID: actor.TenantID, BindingID: bindingID, SessionID: session.ID, ExternalThreadKey: key, ExternalUserKey: &actor.UserID, CreatedAt: now, UpdatedAt: now}
	err = h.deps.Gorm.WithContext(ctx).Create(&thread).Error
	return session.ID, err
}

func (h *handler) interruptZakuraBot(ctx context.Context, actor httpx.Principal, agentID, bindingID string) error {
	state, err := h.zakuraSessionStatus(ctx, actor, agentID, bindingID)
	if err != nil || state["status"] != "running" {
		return err
	}
	sessionID, _ := state["sessionId"].(string)
	_, err = h.service.Cancel(ctx, actor.TenantID, agentID, sessionID)
	if errors.Is(err, ErrConflict) {
		return nil // The turn finished while the stop request was arriving.
	}
	return err
}

// Only a coarse visual state crosses the Bot channel. Parallel calls retain their start order.
type botActivityCall struct{ id, mood string }
type botActivityTracker struct {
	run   string
	seq   int32
	calls []botActivityCall
}

func (t *botActivityTracker) apply(event models.CloudAgentEvent) {
	t.seq = event.Seq
	var p struct {
		ToolCallID string `json:"toolCallId"`
		Name       string `json:"name"`
	}
	if json.Unmarshal([]byte(event.PayloadJSON), &p) != nil || p.ToolCallID == "" {
		return
	}
	for i, call := range t.calls {
		if call.id == p.ToolCallID {
			t.calls = append(t.calls[:i], t.calls[i+1:]...)
			break
		}
	}
	if event.Type != "tool_call_start" {
		return
	}
	name := strings.TrimPrefix(strings.ToLower(p.Name), "re_")
	mood := "working"
	switch {
	case strings.Contains(name, "search"), strings.Contains(name, "lookup"), strings.Contains(name, "find"):
		mood = "searching"
	case strings.Contains(name, "write"), strings.Contains(name, "patch"), strings.Contains(name, "edit"), strings.Contains(name, "remember"):
		mood = "writing"
	case strings.Contains(name, "read"), strings.Contains(name, "list"), strings.Contains(name, "fetch"), strings.HasPrefix(name, "get_"), name == "browser_open":
		mood = "receiving"
	case strings.Contains(name, "reply"), strings.Contains(name, "send"):
		mood = "sending"
	case strings.Contains(name, "upload"):
		mood = "uploading"
	case name == "ask_user":
		mood = "listening"
	}
	t.calls = append(t.calls, botActivityCall{p.ToolCallID, mood})
}

func groupEventToWSFrame(groupID string, ev BotGroupEvent) map[string]any {
	var p map[string]any
	_ = json.Unmarshal(ev.Payload, &p)
	msgID := gwStr(p["messageId"])
	if msgID == "" && ev.MessageID != nil {
		msgID = *ev.MessageID
	}
	switch ev.Type {
	case "user_message":
		return map[string]any{
			"type": "message",
			"seq":  ev.Seq,
			"message": map[string]any{
				"id":              msgID,
				"clientMessageId": msgID,
				"agentId":         groupID,
				"groupId":         groupID,
				"role":            "user",
				"kind":            "text",
				"text":            gwStr(p["content"]),
				"senderName":      ev.SenderName,
				"attachments":     p["attachments"],
				"replyTo":         p["replyTo"],
				"createdAt":       ev.CreatedAt.UnixMilli(),
			},
		}
	case "bot_message":
		return map[string]any{
			"type":      "chat_reply",
			"seq":       ev.Seq,
			"agentId":   groupID,
			"groupId":   groupID,
			"messageId": msgID,
			"createdAt": ev.CreatedAt.UnixMilli(),
			"payload": map[string]any{
				"text":          gwStr(p["content"]),
				"format":        "markdown",
				"senderAgentId": ev.SenderID,
				"botName":       ev.SenderName,
				"attachments":   p["attachments"],
				"replyTo":       p["replyTo"],
			},
		}
	}
	return nil
}

func (h *handler) watchZakuraBotMessages(ctx context.Context, socket *zakuraBotSocket, actor httpx.Principal) {
	cursors := map[string]int64{}
	groupCursors := map[string]int64{}
	busy := map[string]bool{}
	groupBusy := map[string]bool{}
	activities := map[string]string{}
	trackers := map[string]*botActivityTracker{}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var bindings map[string]string
	var groups []BotGroup
	var rosterAt time.Time
	for {
		if time.Since(rosterAt) >= 5*time.Second {
			var err error
			_, bindings, err = h.zakuraSpaceRoster(ctx, actor, socket.spaceID)
			if err != nil {
				return
			}
			groups, _ = h.store.ListBotGroups(ctx, actor.TenantID, socket.spaceID)
			rosterAt = time.Now()
		}
		for _, grp := range groups {
			if httpx.AuthorizeResource(ctx, h.deps, actor, grp.SpaceID, "") != nil {
				continue
			}
			gCursor, initialized := groupCursors[grp.ID]
			var evs []BotGroupEvent
			if initialized {
				evs, _, _ = h.store.ListGroupEvents(ctx, actor.TenantID, grp.ID, gCursor, 0, 200)
			} else {
				evs, _, _ = h.store.ListGroupEvents(ctx, actor.TenantID, grp.ID, 0, 0, 100)
			}
			for _, ev := range evs {
				if frame := groupEventToWSFrame(grp.ID, ev); frame != nil {
					if err := socket.send(frame); err != nil {
						return
					}
				}
				if ev.Seq > gCursor {
					gCursor = ev.Seq
				}
			}
			groupCursors[grp.ID] = gCursor
			activeMembers := groupCoordinator.listActive(grp.ID)
			isActive := len(activeMembers) > 0
			primaryMood := ""
			if isActive {
				primaryMood = activeMembers[0].Mood
			}
			if len(evs) > 0 || groupBusy[grp.ID] != isActive {
				groupBusy[grp.ID] = isActive
				if err := socket.send(map[string]any{
					"type":          "typing",
					"agentId":       grp.ID,
					"groupId":       grp.ID,
					"active":        isActive,
					"executing":     primaryMood != "" && primaryMood != "thinking",
					"activity":      primaryMood,
					"activeMembers": activeMembers,
				}); err != nil {
					return
				}
			}
		}
		for agent, binding := range bindings {
			key := agent + ":" + binding
			cursor, initialized := cursors[key]
			var rows []models.ZakurabotMessage
			query := h.deps.Gorm.WithContext(ctx).Scopes(visibleBotDeliveries).Where("tenant_id=? AND device_id=? AND binding_id=? AND agent_id=?", actor.TenantID, actor.UserID, binding, agent)
			if initialized {
				query = query.Where("seq > ?", cursor).Order("seq ASC").Limit(200)
			} else {
				query = query.Order("seq DESC").Limit(100)
			}
			if query.Find(&rows).Error != nil {
				return
			}
			if !initialized {
				for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
					rows[i], rows[j] = rows[j], rows[i]
				}
			}
			for _, row := range rows {
				if err := socket.send(json.RawMessage(row.FrameJSON)); err != nil {
					return
				}
				cursor = int64(row.Seq)
			}
			cursors[key] = cursor
			state, err := h.zakuraSessionStatus(ctx, actor, agent, binding)
			if err != nil {
				continue
			}
			active := state["status"] == "running"
			activity := ""
			if rid, ok := state["activeRunId"].(*string); active && ok && rid != nil {
				tracker := trackers[key]
				if tracker == nil || tracker.run != *rid {
					tracker = &botActivityTracker{run: *rid}
					trackers[key] = tracker
				}
				var events []models.CloudAgentEvent
				err := h.deps.Gorm.WithContext(ctx).Select("seq,type,payload_json").Where("session_id=? AND run_id=? AND seq>? AND type IN ?", state["sessionId"], *rid, tracker.seq, []string{"tool_call_start", "tool_call_result"}).Order("seq ASC").Find(&events).Error
				if err != nil {
					continue
				}
				for _, event := range events {
					tracker.apply(event)
				}
				if n := len(tracker.calls); n > 0 {
					activity = tracker.calls[n-1].mood
				}
			} else {
				delete(trackers, key)
			}
			if len(rows) > 0 || busy[key] != active || activities[key] != activity {
				activities[key] = activity
				if err := socket.send(map[string]any{"type": "typing", "agentId": agent, "active": active, "executing": activity != "", "activity": activity}); err != nil {
					return
				}
				busy[key] = active
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func readWSFrame(r *bufio.Reader) (byte, []byte, error) {
	head := make([]byte, 2)
	if _, e := io.ReadFull(r, head); e != nil {
		return 0, nil, e
	}
	opcode := head[0] & 0x0f
	masked := head[1]&0x80 != 0
	if !masked {
		return 0, nil, errors.New("client websocket frames must be masked")
	}
	n := uint64(head[1] & 0x7f)
	if n == 126 {
		var b [2]byte
		if _, e := io.ReadFull(r, b[:]); e != nil {
			return 0, nil, e
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	} else if n == 127 {
		var b [8]byte
		if _, e := io.ReadFull(r, b[:]); e != nil {
			return 0, nil, e
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > 2<<20 {
		return 0, nil, errors.New("websocket frame too large")
	}
	var mask [4]byte
	if _, e := io.ReadFull(r, mask[:]); e != nil {
		return 0, nil, e
	}
	payload := make([]byte, n)
	if _, e := io.ReadFull(r, payload); e != nil {
		return 0, nil, e
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return opcode, payload, nil
}
func writeWSFrame(w *bufio.Writer, opcode byte, payload []byte) error {
	head := []byte{0x80 | opcode}
	n := len(payload)
	if n < 126 {
		head = append(head, byte(n))
	} else if n <= 65535 {
		head = append(head, 126, byte(n>>8), byte(n))
	} else {
		head = append(head, 127, 0, 0, 0, 0, byte(uint64(n)>>24), byte(uint64(n)>>16), byte(uint64(n)>>8), byte(n))
	}
	if _, e := w.Write(head); e != nil {
		return e
	}
	if _, e := w.Write(payload); e != nil {
		return e
	}
	return w.Flush()
}

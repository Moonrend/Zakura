// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
)

func (h *handler) registerBotGroupRoutes(r chi.Router) {
	r.Get("/zakurabot/groups", h.listBotGroupsHTTP)
	r.Get("/zakurabot/groups/{groupId}", h.getBotGroupHTTP)
	r.Patch("/zakurabot/groups/{groupId}", h.patchBotGroupHTTP)
	r.Delete("/zakurabot/groups/{groupId}", h.deleteBotGroupHTTP)
	r.Post("/zakurabot/groups/{groupId}/messages", h.postBotGroupMessageHTTP)
	r.Post("/zakurabot/groups/{groupId}/stop", h.stopBotGroupHTTP)
	r.Post("/zakurabot/groups/{groupId}/files", h.uploadBotGroupFileHTTP)
	r.Get("/zakurabot/groups/{groupId}/files/{fileId}", h.downloadBotGroupFileHTTP)
	r.Get("/zakurabot/groups/{groupId}/messages/{messageId}/reactions", h.listBotGroupReactionsHTTP)
	r.Post("/zakurabot/groups/{groupId}/messages/{messageId}/reactions", h.addBotGroupReactionHTTP)
	r.Delete("/zakurabot/groups/{groupId}/messages/{messageId}/reactions", h.deleteBotGroupReactionHTTP)
}

func (h *handler) authorizeBotGroup(ctx context.Context, actor httpx.Principal, groupID string) (BotGroup, error) {
	group, err := h.store.GetBotGroup(ctx, actor.TenantID, groupID)
	if err != nil {
		return BotGroup{}, err
	}
	if err := httpx.AuthorizeResource(ctx, h.deps, actor, group.SpaceID, ""); err != nil {
		return BotGroup{}, ErrNotFound
	}
	if actor.AgentID != "" {
		isMember := false
		for _, m := range group.Members {
			if m.ID == actor.AgentID {
				isMember = true
				break
			}
		}
		if !isMember {
			return BotGroup{}, ErrNotFound
		}
	}
	return group, nil
}

func (h *handler) groupRosterEntries(ctx context.Context, actor httpx.Principal, spaceID string) ([]map[string]any, error) {
	if actor.AgentID != "" {
		return nil, nil
	}
	targetSpace := spaceID
	if targetSpace == "" {
		targetSpace = actor.SpaceID
	}
	groups, err := h.store.ListBotGroups(ctx, actor.TenantID, targetSpace)
	if err != nil {
		return nil, err
	}
	deref := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	out := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		if httpx.AuthorizeResource(ctx, h.deps, actor, g.SpaceID, "") != nil {
			continue
		}
		active := groupCoordinator.listActive(g.ID)
		status := "idle"
		if len(active) > 0 {
			status = "busy"
		}
		preview := h.latestGroupPreview(ctx, actor.TenantID, g)
		members := make([]map[string]any, 0, len(g.Members))
		for _, m := range g.Members {
			members = append(members, map[string]any{
				"id":          m.ID,
				"name":        m.Name,
				"slug":        m.Slug,
				"description": m.Description,
				"avatarColor": deref(m.AvatarColor),
				"avatarShape": deref(m.AvatarShape),
				"avatarUrl":   deref(m.AvatarURL),
			})
		}
		desc := g.Description
		if desc == "" {
			names := make([]string, 0, len(g.Members))
			for _, m := range g.Members {
				names = append(names, m.Name)
			}
			desc = strings.Join(names, "、")
		}
		out = append(out, map[string]any{
			"id":            g.ID,
			"kind":          "group",
			"isGroup":       true,
			"name":          g.Name,
			"status":        status,
			"color":         "#1084fe",
			"unread":        false,
			"title":         "Zakura Bot Group",
			"description":   desc,
			"preview":       preview,
			"spaceId":       g.SpaceID,
			"spaceName":     g.SpaceName,
			"avatarColor":   deref(g.AvatarColor),
			"avatarShape":   deref(g.AvatarShape),
			"avatarUrl":     deref(g.AvatarURL),
			"members":       members,
			"activeMembers": active,
			"capabilities":  map[string]any{"files": true, "desktop": false, "interactions": false},
		})
	}
	return out, nil
}

func (h *handler) latestGroupPreview(ctx context.Context, tenant string, g BotGroup) string {
	var row struct {
		SenderName string `gorm:"column:sender_name"`
		Payload    string `gorm:"column:payload_json"`
	}
	err := h.deps.Gorm.WithContext(ctx).Table("bot_group_events").
		Select("sender_name,payload_json").
		Where("tenant_id = ? AND group_id = ? AND type IN ('user_message','bot_message')", tenant, g.ID).
		Order("seq DESC").Take(&row).Error
	if err != nil {
		return ""
	}
	var p map[string]any
	if json.Unmarshal([]byte(row.Payload), &p) != nil {
		return ""
	}
	txt := strings.TrimSpace(gwStr(p["content"]))
	if txt == "" && hasAttachments(raw(p["attachments"])) {
		txt = "[附件]"
	}
	if txt == "" {
		return ""
	}
	txt = strings.ReplaceAll(txt, "\n", " ")
	if row.SenderName != "" {
		return truncateText(row.SenderName+": "+txt, 80)
	}
	return truncateText(txt, 80)
}

func (h *handler) listBotGroupsHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	actor := h.zakuraActor(r)
	spaceID := strings.TrimSpace(r.URL.Query().Get("spaceId"))
	if spaceID != "" {
		if err := httpx.AuthorizeResource(r.Context(), h.deps, actor, spaceID, ""); err != nil {
			statusErr(w, ErrNotFound)
			return
		}
	}
	entries, err := h.groupRosterEntries(r.Context(), actor, spaceID)
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"groups": entries})
}

func (h *handler) getBotGroupHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	actor := h.zakuraActor(r)
	group, err := h.authorizeBotGroup(r.Context(), actor, chi.URLParam(r, "groupId"))
	if err != nil {
		statusErr(w, err)
		return
	}
	limit := 100
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		if n, parseErr := strconv.Atoi(rawLimit); parseErr == nil && n >= 1 && n <= 500 {
			limit = n
		}
	}
	var afterSeq, beforeSeq int64
	if rawAfter := r.URL.Query().Get("afterSeq"); rawAfter != "" {
		afterSeq, _ = strconv.ParseInt(rawAfter, 10, 64)
	}
	if rawBefore := r.URL.Query().Get("beforeSeq"); rawBefore != "" {
		beforeSeq, _ = strconv.ParseInt(rawBefore, 10, 64)
	}
	events, hasMore, err := h.store.ListGroupEvents(r.Context(), actor.TenantID, group.ID, afterSeq, beforeSeq, limit)
	if err != nil {
		statusErr(w, err)
		return
	}
	reactionsMap := h.loadGroupReactionsForEvents(r.Context(), actor.TenantID, group.ID, events)
	httpx.JSON(w, http.StatusOK, map[string]any{
		"group":         group,
		"events":        events,
		"hasMore":       hasMore,
		"activeMembers": groupCoordinator.listActive(group.ID),
		"reactions":     reactionsMap,
	})
}

func (h *handler) loadGroupReactionsForEvents(ctx context.Context, tenant, groupID string, events []BotGroupEvent) map[string][]map[string]any {
	out := map[string][]map[string]any{}
	msgIDs := make([]string, 0, len(events))
	seen := map[string]bool{}
	for _, ev := range events {
		if (ev.Type == "user_message" || ev.Type == "bot_message") && ev.MessageID != nil && *ev.MessageID != "" && !seen[*ev.MessageID] {
			seen[*ev.MessageID] = true
			msgIDs = append(msgIDs, *ev.MessageID)
		}
	}
	if len(msgIDs) == 0 {
		return out
	}
	var rows []struct {
		MessageID string `gorm:"column:message_id"`
		ActorKind string `gorm:"column:actor_kind"`
		ActorID   string `gorm:"column:actor_id"`
		ActorName string `gorm:"column:actor_name"`
		Emoji     string `gorm:"column:emoji"`
		CreatedAt string `gorm:"column:created_at"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("bot_group_reactions").
		Select("message_id,actor_kind,actor_id,actor_name,emoji,created_at").
		Where("tenant_id = ? AND group_id = ? AND message_id IN ?", tenant, groupID, msgIDs).
		Order("created_at ASC").Scan(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.MessageID] = append(out[r.MessageID], map[string]any{
			"messageId": r.MessageID,
			"emoji":     r.Emoji,
			"actorKind": r.ActorKind,
			"actorId":   r.ActorID,
			"actorName": r.ActorName,
			"userId":    r.ActorID,
			"createdAt": parseTime(r.CreatedAt).UnixMilli(),
		})
	}
	return out
}

func (h *handler) patchBotGroupHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	actor := principal(r)
	if actor.APIKey || actor.AgentID != "" {
		httpx.Error(w, http.StatusForbidden, "administrator required")
		return
	}
	if !requirePermission(w, r, perm.AgentsManage) {
		return
	}
	group, err := h.authorizeBotGroup(r.Context(), actor, chi.URLParam(r, "groupId"))
	if err != nil {
		statusErr(w, err)
		return
	}
	var input struct {
		Name        *string  `json:"name"`
		Description *string  `json:"description"`
		AvatarColor *string  `json:"avatarColor"`
		AvatarShape *string  `json:"avatarShape"`
		Members     []string `json:"members"`
	}
	if httpx.DecodeJSON(r, &input) != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid group update")
		return
	}
	now := runtimeTimeString(h.store.now())
	updates := map[string]any{"updated_at": now}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" || utf8.RuneCountInString(name) > 100 {
			httpx.Error(w, http.StatusBadRequest, "provide a name of 1–100 characters")
			return
		}
		updates["name"] = name
	}
	if input.Description != nil {
		desc := strings.TrimSpace(*input.Description)
		if utf8.RuneCountInString(desc) > 1000 {
			httpx.Error(w, http.StatusBadRequest, "description exceeds 1000 characters")
			return
		}
		updates["description"] = desc
	}
	if input.AvatarColor != nil {
		updates["avatar_color"] = nullString(strings.TrimSpace(*input.AvatarColor))
	}
	if input.AvatarShape != nil {
		updates["avatar_shape"] = nullString(strings.TrimSpace(*input.AvatarShape))
	}

	var validatedMembers []Agent
	if input.Members != nil {
		if len(input.Members) < 2 || len(input.Members) > 8 {
			httpx.Error(w, http.StatusBadRequest, "choose two to eight members")
			return
		}
		seen := map[string]bool{}
		for _, mid := range input.Members {
			mid = strings.TrimSpace(mid)
			if mid == "" || seen[mid] {
				httpx.Error(w, http.StatusBadRequest, "group members must be distinct bots in this Space")
				return
			}
			a, getErr := h.store.GetAgent(r.Context(), actor.TenantID, mid)
			if getErr != nil || a.SpaceID != group.SpaceID {
				httpx.Error(w, http.StatusBadRequest, "group members must be distinct bots in this Space")
				return
			}
			seen[mid] = true
			validatedMembers = append(validatedMembers, a)
		}
	}

	err = h.deps.Gorm.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("bot_groups").Where("tenant_id = ? AND id = ?", actor.TenantID, group.ID).Updates(updates).Error; err != nil {
			return err
		}
		if validatedMembers != nil {
			if err := tx.Table("bot_group_members").Where("tenant_id = ? AND group_id = ?", actor.TenantID, group.ID).Delete(nil).Error; err != nil {
				return err
			}
			for idx, m := range validatedMembers {
				if err := tx.Table("bot_group_members").Create(map[string]any{
					"group_id":   group.ID,
					"tenant_id":  actor.TenantID,
					"agent_id":   m.ID,
					"position":   idx,
					"created_at": now,
				}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		statusErr(w, err)
		return
	}
	updated, err := h.store.GetBotGroup(r.Context(), actor.TenantID, group.ID)
	if err != nil {
		statusErr(w, err)
		return
	}
	for _, m := range updated.Members {
		_, _, _, _ = h.store.ensureGroupMemberCursor(r.Context(), actor.TenantID, updated, m.ID)
	}
	_, _ = h.store.appendGroupEvent(r.Context(), actor.TenantID, updated.ID, "group_updated", "user", actor.UserID, "", "", "", map[string]any{
		"name":        updated.Name,
		"description": updated.Description,
		"members":     updated.Members,
	})
	httpx.JSON(w, http.StatusOK, map[string]any{"group": updated})
}

func (h *handler) deleteBotGroupHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	actor := principal(r)
	if actor.APIKey || actor.AgentID != "" {
		httpx.Error(w, http.StatusForbidden, "administrator required")
		return
	}
	if !requirePermission(w, r, perm.AgentsManage) {
		return
	}
	group, err := h.authorizeBotGroup(r.Context(), actor, chi.URLParam(r, "groupId"))
	if err != nil {
		statusErr(w, err)
		return
	}
	for _, m := range group.Members {
		if sid, _, _, curErr := h.store.ensureGroupMemberCursor(r.Context(), actor.TenantID, group, m.ID); curErr == nil && sid != "" {
			_, _ = h.service.Cancel(r.Context(), actor.TenantID, m.ID, sid)
		}
	}
	res := h.deps.Gorm.WithContext(r.Context()).Table("bot_groups").Where("tenant_id = ? AND id = ?", actor.TenantID, group.ID).Delete(nil)
	if res.Error != nil {
		statusErr(w, res.Error)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"deleted": res.RowsAffected > 0})
}

func (h *handler) postBotGroupMessageHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	actor := h.zakuraActor(r)
	group, err := h.authorizeBotGroup(r.Context(), actor, chi.URLParam(r, "groupId"))
	if err != nil {
		statusErr(w, err)
		return
	}
	var body struct {
		MessageID        string          `json:"messageId"`
		Content          string          `json:"content"`
		ReplyToMessageID string          `json:"replyToMessageId"`
		Attachments      json.RawMessage `json:"attachments"`
	}
	if httpx.DecodeJSON(r, &body) != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid message payload")
		return
	}
	resolvedAtts, err := h.normalizeGroupAttachments(r.Context(), actor.TenantID, group.ID, body.Attachments)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	ev, replayed, err := h.sendGroupUserMessage(r.Context(), actor, group.ID, strings.TrimSpace(body.MessageID), body.Content, strings.TrimSpace(body.ReplyToMessageID), resolvedAtts)
	if err != nil {
		if errors.Is(err, ErrConflict) {
			httpx.Error(w, http.StatusConflict, err.Error())
			return
		}
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	httpx.JSON(w, status, map[string]any{"event": ev, "messageId": ev.MessageID, "replayed": replayed})
}

func (h *handler) normalizeGroupAttachments(ctx context.Context, tenant, groupID string, rawAtts json.RawMessage) (json.RawMessage, error) {
	if len(rawAtts) == 0 || string(rawAtts) == "null" || string(rawAtts) == "[]" {
		return nil, nil
	}
	var items []map[string]any
	if err := json.Unmarshal(rawAtts, &items); err != nil {
		return nil, errors.New("invalid attachments array")
	}
	if len(items) > 10 {
		return nil, errors.New("use at most 10 attachments per message")
	}
	resolved := make([]map[string]any, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		fid := strings.TrimSpace(gwStr(item["fileId"]))
		if fid == "" {
			fid = strings.TrimSpace(gwStr(item["id"]))
		}
		if fid == "" || seen[fid] {
			return nil, errors.New("invalid attachment reference")
		}
		seen[fid] = true
		var meta struct {
			ID   string `gorm:"column:id"`
			Path string `gorm:"column:path"`
			Name string `gorm:"column:name"`
			Mime string `gorm:"column:mime"`
			Size int    `gorm:"column:size"`
		}
		if err := h.deps.Gorm.WithContext(ctx).Table("bot_group_files").Select("id,path,name,mime,size").
			Where("tenant_id = ? AND group_id = ? AND id = ?", tenant, groupID, fid).Take(&meta).Error; err != nil {
			return nil, errors.New("attachment is unavailable in this group")
		}
		resolved = append(resolved, map[string]any{
			"id":   meta.ID,
			"path": meta.Path,
			"name": meta.Name,
			"mime": meta.Mime,
			"size": meta.Size,
			"kind": mediaKind(meta.Mime),
			"type": mediaKind(meta.Mime),
			"url":  strings.TrimRight(h.deps.PublicURL, "/") + "/api/zakurabot/groups/" + groupID + "/files/" + meta.ID,
		})
	}
	return json.Marshal(resolved)
}

func (h *handler) stopBotGroupHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	actor := h.zakuraActor(r)
	group, err := h.authorizeBotGroup(r.Context(), actor, chi.URLParam(r, "groupId"))
	if err != nil {
		statusErr(w, err)
		return
	}
	stopped := h.interruptBotGroup(r.Context(), actor, group)
	httpx.JSON(w, http.StatusOK, map[string]any{"stopped": stopped})
}

func (h *handler) interruptBotGroup(ctx context.Context, actor httpx.Principal, group BotGroup) int {
	stopped := 0
	for _, m := range group.Members {
		sid, _, _, err := h.store.ensureGroupMemberCursor(ctx, actor.TenantID, group, m.ID)
		if err != nil || sid == "" {
			continue
		}
		if _, cancelErr := h.service.Cancel(ctx, actor.TenantID, m.ID, sid); cancelErr == nil {
			stopped++
		}
	}
	return stopped
}

func (h *handler) uploadBotGroupFileHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	actor := h.zakuraActor(r)
	group, err := h.authorizeBotGroup(r.Context(), actor, chi.URLParam(r, "groupId"))
	if err != nil {
		statusErr(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, (16<<20)+(64<<10))
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		httpx.Error(w, http.StatusRequestEntityTooLarge, "File upload is too large")
		return
	}
	file, head, err := r.FormFile("file")
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "multipart file is required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 16<<20+1))
	if err != nil || len(data) == 0 || len(data) > 16<<20 {
		httpx.Error(w, http.StatusRequestEntityTooLarge, "Files must be nonempty and at most 16 MiB")
		return
	}
	name := safeUploadName(head.Filename)
	mimeType := head.Header.Get("Content-Type")
	if mimeType == "" {
		mimeType = mime.TypeByExtension(filepath.Ext(name))
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	saved, err := h.store.storeGroupFile(r.Context(), actor.TenantID, group.ID, "user", actor.UserID, name, mimeType, data)
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"file": saved})
}

func (h *handler) downloadBotGroupFileHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	actor := h.zakuraActor(r)
	group, err := h.authorizeBotGroup(r.Context(), actor, chi.URLParam(r, "groupId"))
	if err != nil {
		statusErr(w, ErrNotFound)
		return
	}
	name, mimeType, data, err := h.store.readGroupFile(r.Context(), actor.TenantID, group.ID, chi.URLParam(r, "fileId"), 16<<20)
	if err != nil {
		statusErr(w, ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (h *handler) listBotGroupReactionsHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	actor := h.zakuraActor(r)
	group, err := h.authorizeBotGroup(r.Context(), actor, chi.URLParam(r, "groupId"))
	if err != nil {
		statusErr(w, ErrNotFound)
		return
	}
	var rows []struct {
		MessageID string `gorm:"column:message_id"`
		ActorKind string `gorm:"column:actor_kind"`
		ActorID   string `gorm:"column:actor_id"`
		ActorName string `gorm:"column:actor_name"`
		Emoji     string `gorm:"column:emoji"`
		CreatedAt string `gorm:"column:created_at"`
	}
	err = h.deps.Gorm.WithContext(r.Context()).Table("bot_group_reactions").
		Select("message_id,actor_kind,actor_id,actor_name,emoji,created_at").
		Where("tenant_id = ? AND group_id = ? AND message_id = ?", actor.TenantID, group.ID, chi.URLParam(r, "messageId")).
		Order("created_at ASC").Scan(&rows).Error
	if err != nil {
		statusErr(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"messageId": row.MessageID,
			"emoji":     row.Emoji,
			"actorKind": row.ActorKind,
			"actorId":   row.ActorID,
			"actorName": row.ActorName,
			"userId":    row.ActorID,
			"createdAt": parseTime(row.CreatedAt).UnixMilli(),
		})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"reactions": out})
}

func (h *handler) addBotGroupReactionHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	actor := h.zakuraActor(r)
	group, err := h.authorizeBotGroup(r.Context(), actor, chi.URLParam(r, "groupId"))
	if err != nil {
		statusErr(w, ErrNotFound)
		return
	}
	var body struct {
		Emoji string `json:"emoji"`
	}
	if httpx.DecodeJSON(r, &body) != nil || !validEmoji(body.Emoji) {
		httpx.Error(w, http.StatusBadRequest, "emoji must be 1-16 characters")
		return
	}
	userName := actor.Email
	var u struct {
		Name string `gorm:"column:name"`
	}
	if h.deps.Gorm.WithContext(r.Context()).Table("users").Select("name").Where("id = ?", actor.UserID).Take(&u).Error == nil && strings.TrimSpace(u.Name) != "" {
		userName = strings.TrimSpace(u.Name)
	}
	reaction, err := h.addOrRemoveGroupReaction(r.Context(), actor.TenantID, group.ID, chi.URLParam(r, "messageId"), "user", actor.UserID, userName, body.Emoji, false)
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"reaction": reaction})
}

func (h *handler) deleteBotGroupReactionHTTP(w http.ResponseWriter, r *http.Request) {
	zakuraNoStore(w)
	actor := h.zakuraActor(r)
	group, err := h.authorizeBotGroup(r.Context(), actor, chi.URLParam(r, "groupId"))
	if err != nil {
		statusErr(w, ErrNotFound)
		return
	}
	var body struct {
		Emoji string `json:"emoji"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Emoji == "" {
		body.Emoji = r.URL.Query().Get("emoji")
	}
	if !validEmoji(body.Emoji) {
		httpx.Error(w, http.StatusBadRequest, "emoji must be 1-16 characters")
		return
	}
	res, err := h.addOrRemoveGroupReaction(r.Context(), actor.TenantID, group.ID, chi.URLParam(r, "messageId"), "user", actor.UserID, "", body.Emoji, true)
	if err != nil {
		statusErr(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"mime"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

type botFileRef struct {
	FileID string `json:"fileId"`
}

func (h *handler) botAttachments(ctx context.Context, actor httpx.Principal, agent, binding string, refs []botFileRef) (json.RawMessage, error) {
	return h.store.resolveBotAttachments(ctx, actor, agent, binding, refs)
}

func (h *Store) resolveBotAttachments(ctx context.Context, actor httpx.Principal, agent, binding string, refs []botFileRef) (json.RawMessage, error) {
	if len(refs) > 10 {
		return nil, errors.New("use at most 10 attachments per message")
	}
	files := []map[string]any{}
	seen := map[string]bool{}
	for _, ref := range refs {
		if ref.FileID == "" || seen[ref.FileID] {
			return nil, errors.New("invalid attachment reference")
		}
		seen[ref.FileID] = true
		var file models.ZakurabotFile
		if err := h.deps.Gorm.WithContext(ctx).Where("id=? AND tenant_id=? AND device_id=? AND binding_id=? AND agent_id=?", ref.FileID, actor.TenantID, actor.UserID, binding, agent).Take(&file).Error; err != nil {
			return nil, errors.New("attachment is unavailable in this conversation")
		}
		files = append(files, map[string]any{"id": ref.FileID, "path": file.Path, "name": file.Name, "mime": file.Mime, "size": file.Size, "kind": mediaKind(file.Mime)})
	}
	return json.Marshal(files)
}

func botPublicAttachments(baseURL, agent string, attachments json.RawMessage) []map[string]any {
	var files []map[string]any
	_ = json.Unmarshal(attachments, &files)
	out := []map[string]any{}
	for _, file := range files {
		id, _ := file["id"].(string)
		if id == "" {
			continue
		}
		out = append(out, map[string]any{"id": id, "name": file["name"], "mime": file["mime"], "size": file["size"], "type": file["kind"], "url": strings.TrimRight(baseURL, "/") + "/api/zakurabot/agents/" + url.PathEscape(agent) + "/files/" + url.PathEscape(id)})
	}
	return out
}

type botFileOriginKey struct{}

func withBotFileOrigin(ctx context.Context, session Session) context.Context {
	var origin botOrigin
	if json.Unmarshal(session.Origin, &origin) != nil || (origin.Platform != "zakurabot" && origin.Platform != "zakurabot-group") {
		return ctx
	}
	return context.WithValue(ctx, botFileOriginKey{}, origin)
}

const botFilePrefix = "chat-files/"

func (s *Store) storeBotFile(ctx context.Context, tenant, user, binding, agent, name, mime string, data []byte) (models.ZakurabotFile, error) {
	var file models.ZakurabotFile
	err := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		file, err = s.insertBotFile(tx, tenant, user, binding, agent, name, mime, data)
		return err
	})
	return file, err
}
func (s *Store) insertBotFile(tx *gorm.DB, tenant, user, binding, agent, name, mime string, data []byte) (models.ZakurabotFile, error) {
	id := s.id()
	f := models.ZakurabotFile{ID: &id, TenantID: tenant, DeviceID: user, BindingID: binding, AgentID: agent, Path: botFilePrefix + id + "/" + name, Name: name, Mime: mime, Size: int32(len(data)), CreatedAt: runtimeTimeString(s.now())}
	if err := tx.Create(&f).Error; err != nil {
		return f, err
	}
	return f, tx.Exec("INSERT INTO zakurabot_file_contents(file_id,data) VALUES(?,?)", id, data).Error
}
func (s *Store) readBotFile(ctx context.Context, tenant, user, binding, agent, path string, max int64) ([]byte, error) {
	var data []byte
	err := s.deps.DB.QueryRowContext(ctx, s.deps.Rebind(`SELECT c.data FROM zakurabot_files f JOIN zakurabot_file_contents c ON c.file_id=f.id WHERE f.tenant_id=? AND f.agent_id=? AND f.device_id=? AND f.binding_id=? AND f.path=? AND f.size<=?`), tenant, agent, user, binding, path, max).Scan(&data)
	return data, err
}

type botReplyFile struct {
	FileID string  `json:"fileId"`
	Name   string  `json:"name"`
	Text   *string `json:"text"`
	Base64 *string `json:"base64"`
}

func (s *Store) replyFiles(tx *gorm.DB, tenant, user, binding, agent string, inputs []botReplyFile) (json.RawMessage, error) {
	files := []map[string]any{}
	total := 0
	for _, input := range inputs {
		var f models.ZakurabotFile
		if input.FileID != "" && input.Text == nil && input.Base64 == nil {
			if err := tx.Where("id=? AND tenant_id=? AND device_id=? AND binding_id=? AND agent_id=?", input.FileID, tenant, user, binding, agent).Take(&f).Error; err != nil {
				return nil, ErrNotFound
			}
		} else {
			if input.FileID != "" || input.Name == "" || (input.Text == nil) == (input.Base64 == nil) {
				return nil, errors.New("provide a fileId or a name with text or base64")
			}
			var data []byte
			var err error
			if input.Text != nil {
				data = []byte(*input.Text)
			} else {
				data, err = base64.StdEncoding.DecodeString(*input.Base64)
			}
			total += len(data)
			if err != nil || len(data) == 0 || total > 16<<20 {
				return nil, errors.New("invalid attachment contents or size")
			}
			name := safeUploadName(input.Name)
			mt := mime.TypeByExtension(filepath.Ext(name))
			if mt == "" {
				mt = "application/octet-stream"
			}
			f, err = s.insertBotFile(tx, tenant, user, binding, agent, name, mt, data)
			if err != nil {
				return nil, err
			}
		}
		files = append(files, map[string]any{"id": *f.ID, "path": f.Path, "name": f.Name, "mime": f.Mime, "size": f.Size, "kind": mediaKind(f.Mime)})
	}
	return json.Marshal(files)
}
func (h *handler) readConversationFile(ctx context.Context, tenant, agent, session string, args json.RawMessage) (json.RawMessage, error) {
	var input struct {
		FileID string `json:"fileId"`
		Offset int    `json:"offset"`
	}
	if json.Unmarshal(args, &input) != nil || input.FileID == "" || input.Offset < 0 {
		return nil, errors.New("invalid fileId or offset")
	}
	origin, err := botOriginTx(h.deps.Gorm.WithContext(ctx), session)
	if err != nil {
		return nil, ErrNotFound
	}
	if origin.Platform == "zakurabot-group" && origin.GroupID != "" {
		fileName, _, data, readErr := h.store.readGroupFile(ctx, tenant, origin.GroupID, input.FileID, 16<<20)
		if readErr != nil {
			return nil, ErrNotFound
		}
		if input.Offset > len(data) {
			return nil, errors.New("offset exceeds file size")
		}
		end := min(input.Offset+16384, len(data))
		chunk := data[input.Offset:end]
		out := map[string]any{"name": fileName, "size": len(data), "nextOffset": end, "eof": end == len(data)}
		if utf8.Valid(chunk) {
			out["text"] = string(chunk)
		} else {
			out["base64"] = base64.StdEncoding.EncodeToString(chunk)
		}
		return builtinJSON(out)
	}
	if origin.Platform != "zakurabot" {
		return nil, ErrNotFound
	}
	var file models.ZakurabotFile
	if err := h.deps.Gorm.WithContext(ctx).Where("id=? AND tenant_id=? AND agent_id=? AND device_id=? AND binding_id=?", input.FileID, tenant, agent, origin.UserID, origin.BindingID).Take(&file).Error; err != nil {
		return nil, ErrNotFound
	}
	data, err := h.readAgentAttachment(context.WithValue(ctx, botFileOriginKey{}, origin), tenant, agent, file.Path, 16<<20)
	if err != nil {
		return nil, err
	}
	if input.Offset > len(data) {
		return nil, errors.New("offset exceeds file size")
	}
	end := min(input.Offset+16384, len(data))
	chunk := data[input.Offset:end]
	out := map[string]any{"name": file.Name, "size": len(data), "nextOffset": end, "eof": end == len(data)}
	if utf8.Valid(chunk) {
		out["text"] = string(chunk)
	} else {
		out["base64"] = base64.StdEncoding.EncodeToString(chunk)
	}
	return builtinJSON(out)
}

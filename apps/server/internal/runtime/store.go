// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand"
	"strconv"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/agentconfig"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
)

func canAccessSession(p httpx.Principal, originJSON string) bool {
	if strings.TrimSpace(originJSON) == "" {
		return true
	}
	var origin botOrigin
	if json.Unmarshal([]byte(originJSON), &origin) != nil {
		return true
	}
	if origin.Platform == "acp-task" || origin.BotMode || origin.Platform == "zakurabot" && origin.UserID != "" {
		return !p.APIKey && p.UserID != "" && p.UserID == origin.UserID
	}
	return true
}

type historyToolKey struct{}

// Cross-session model tools never inherit the human viewer's access to
// private Bot transcripts, including when invoked by unattended automation.
func historyViewer(ctx context.Context) (httpx.Principal, bool) {
	if ctx.Value(historyToolKey{}) == true {
		return httpx.Principal{}, true
	}
	return httpx.PrincipalFrom(ctx)
}

func zakuraBotSessionVisibilitySQL(pg bool, alias string, p httpx.Principal) (string, []any) {
	platformExpr := "coalesce(" + alias + ".origin_json->>'$.platform','')"
	userExpr := "coalesce(" + alias + ".origin_json->>'$.userId','')"
	if pg {
		platformExpr = "coalesce(" + alias + ".origin_json::jsonb->>'platform','')"
		userExpr = "coalesce(" + alias + ".origin_json::jsonb->>'userId','')"
	}
	private := "coalesce(" + alias + ".origin_json->>'$.botMode',0) = 1"
	if pg {
		private = "coalesce(" + alias + ".origin_json::jsonb->>'botMode','') = 'true'"
	}
	private = "(" + private + " OR " + platformExpr + " = 'acp-task')"
	if p.APIKey || p.UserID == "" {
		return "NOT (" + private + ") AND (" + platformExpr + " <> 'zakurabot' OR " + userExpr + " = '')", nil
	}
	return "((NOT (" + private + ") AND (" + platformExpr + " <> 'zakurabot' OR " + userExpr + " = '')) OR " + userExpr + " = ?)", []any{p.UserID}
}

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

type Store struct{ deps *appdeps.Dependencies }

func NewStore(deps *appdeps.Dependencies) *Store { return &Store{deps: deps} }
func (s *Store) now() time.Time {
	if s.deps.Clock != nil {
		return s.deps.Clock().UTC()
	}
	return time.Now().UTC()
}
func (s *Store) id() string {
	if s.deps.NewID != nil {
		return s.deps.NewID()
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}

type flexibleTime struct{ time.Time }

func (t *flexibleTime) Scan(v any) error {
	switch x := v.(type) {
	case time.Time:
		t.Time = x.UTC()
		return nil
	case string:
		return t.parse(x)
	case []byte:
		return t.parse(string(x))
	case nil:
		t.Time = time.Time{}
		return nil
	default:
		return fmt.Errorf("unsupported time %T", v)
	}
}
func (t *flexibleTime) parse(v string) error {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, v); err == nil {
			t.Time = parsed.UTC()
			return nil
		}
	}
	return fmt.Errorf("invalid timestamp %q", v)
}

func validJSON(raw json.RawMessage, fallback string) string {
	if len(raw) > 0 && json.Valid(raw) {
		return string(raw)
	}
	return fallback
}

func slugify(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	var b strings.Builder
	dash := false
	for _, r := range v {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if b.Len() > 0 && !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

type spaceColumns struct {
	ID                         string  `gorm:"column:id"`
	TenantID                   string  `gorm:"column:tenant_id"`
	Name                       string  `gorm:"column:name"`
	Slug                       string  `gorm:"column:slug"`
	Description                string  `gorm:"column:description"`
	EnableComputer             bool    `gorm:"column:enable_computer"`
	WorkspaceImage             *string `gorm:"column:workspace_image"`
	RuntimeNodeID              *string `gorm:"column:runtime_node_id"`
	WorkspaceKind              string  `gorm:"column:workspace_kind"`
	WorkspaceStatus            string  `gorm:"column:workspace_status"`
	CurrentWorkspaceInstanceID *string `gorm:"column:current_workspace_instance_id"`
	WorkspaceGeneration        int64   `gorm:"column:workspace_generation"`
	Config                     string  `gorm:"column:config_json"`
	LastError                  *string `gorm:"column:last_error"`
	CreatedAt                  string  `gorm:"column:created_at"`
	UpdatedAt                  string  `gorm:"column:updated_at"`
}

func (c spaceColumns) space() Space {
	return Space{ID: c.ID, TenantID: c.TenantID, Name: c.Name, Slug: c.Slug, Description: c.Description, EnableComputer: c.EnableComputer, WorkspaceImage: c.WorkspaceImage, RuntimeNodeID: c.RuntimeNodeID, WorkspaceKind: c.WorkspaceKind, WorkspaceStatus: c.WorkspaceStatus, CurrentWorkspaceInstanceID: c.CurrentWorkspaceInstanceID, WorkspaceGeneration: c.WorkspaceGeneration, Config: json.RawMessage(c.Config), LastError: c.LastError, CreatedAt: parseTime(c.CreatedAt), UpdatedAt: parseTime(c.UpdatedAt)}
}

func (s *Store) ListSpaces(ctx context.Context, tenant string) ([]Space, error) {
	var rows []spaceColumns
	if err := s.deps.Gorm.WithContext(ctx).Table("spaces").Select("id,tenant_id,name,slug,description,enable_computer,workspace_image,runtime_node_id,workspace_kind,workspace_status,current_workspace_instance_id,workspace_generation,config_json,last_error,created_at,updated_at").Where("tenant_id = ?", tenant).Order("created_at, id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Space, 0, len(rows))
	for _, c := range rows {
		out = append(out, c.space())
	}
	return out, nil
}

func (s *Store) CreateSpace(ctx context.Context, tenant string, in Space) (Space, error) {
	now := s.now()
	in.ID = s.id()
	in.TenantID = tenant
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return Space{}, errors.New("name required")
	}
	if in.Slug == "" {
		in.Slug = slugify(in.Name)
	}
	if in.Slug == "" {
		return Space{}, errors.New("invalid slug")
	}
	if in.WorkspaceKind == "" {
		in.WorkspaceKind = "container"
	}
	if s.disallowLocalHostAccess() && (in.WorkspaceKind == "host" || in.WorkspaceKind == "local") {
		return Space{}, fmt.Errorf("%w: SaaS 模式仅支持容器化工作区", errSaaSLocalAccessForbidden)
	}
	if in.WorkspaceStatus == "" {
		in.WorkspaceStatus = "ready"
	}
	if len(in.Config) == 0 {
		in.Config = json.RawMessage(`{}`)
	}
	var spaceCfg map[string]any
	if json.Unmarshal(in.Config, &spaceCfg) == nil && spaceCfg != nil {
		discardClientSpaceApprovalEnvelope(spaceCfg)
		if err := protectSpaceApprovals(s.deps.Secret, tenant, in.ID, spaceCfg); err != nil {
			return Space{}, err
		}
		in.Config, _ = json.Marshal(spaceCfg)
	}
	in.CreatedAt = now
	in.UpdatedAt = now
	err := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if in.RuntimeNodeID == nil && !s.deps.MultiTenant && in.WorkspaceKind == "container" {
			var nodes []string
			if err := tx.Table("node_installations i").Joins("JOIN runtime_nodes n ON n.id=i.node_id AND n.incarnation=i.node_incarnation AND n.tenant_id=i.tenant_id").Where("i.tenant_id=? AND i.revoked=FALSE AND n.kind='server'", tenant).Limit(2).Pluck("i.node_id", &nodes).Error; err != nil {
				return err
			}
			if len(nodes) == 1 {
				in.RuntimeNodeID = &nodes[0]
			}
		}
		if err := tx.Table("spaces").Create(map[string]any{"id": in.ID, "tenant_id": tenant, "name": in.Name, "slug": in.Slug, "description": in.Description, "enable_computer": in.EnableComputer, "workspace_image": in.WorkspaceImage, "runtime_node_id": in.RuntimeNodeID, "workspace_kind": in.WorkspaceKind, "workspace_status": in.WorkspaceStatus, "config_json": validJSON(in.Config, "{}"), "last_error": in.LastError, "created_at": runtimeTimeString(now), "updated_at": runtimeTimeString(now)}).Error; err != nil {
			return err
		}
		return adoptLegacyComputer(tx, tenant, in.ID)
	})
	if err != nil {
		return Space{}, err
	}
	return in, nil
}

func (s *Store) GetSpace(ctx context.Context, tenant, id string) (Space, error) {
	var c spaceColumns
	err := s.deps.Gorm.WithContext(ctx).Table("spaces").Select("id,tenant_id,name,slug,description,enable_computer,workspace_image,runtime_node_id,workspace_kind,workspace_status,current_workspace_instance_id,workspace_generation,config_json,last_error,created_at,updated_at").Where("tenant_id = ? AND id = ?", tenant, id).Take(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Space{}, ErrNotFound
	}
	if err != nil {
		return Space{}, err
	}
	return c.space(), nil
}

func (s *Store) DeleteSpace(ctx context.Context, tenant, id string) error {
	res := s.deps.Gorm.WithContext(ctx).Table("spaces").Where("tenant_id = ? AND id = ?", tenant, id).Delete(nil)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
func (s *Store) UpdateSpace(ctx context.Context, tenant, id string, patch map[string]any) (Space, error) {
	for _, key := range []string{"enableComputer", "workspaceImage", "runtimeNodeId", "workspaceKind"} {
		if _, ok := patch[key]; ok {
			return Space{}, fmt.Errorf("%w: use workspace initialization or migration", ErrConflict)
		}
	}
	allowed := map[string]string{"name": "name", "slug": "slug", "description": "description", "enableComputer": "enable_computer", "workspaceImage": "workspace_image", "runtimeNodeId": "runtime_node_id", "workspaceKind": "workspace_kind", "config": "config_json"}
	sets := []string{}
	args := []any{}
	for k, col := range allowed {
		if v, ok := patch[k]; ok {
			if k == "config" {
				b, e := json.Marshal(v)
				if e != nil {
					return Space{}, e
				}
				var incoming map[string]any
				if json.Unmarshal(b, &incoming) != nil || incoming == nil {
					return Space{}, errors.New("invalid space configuration")
				}
				current, err := s.GetSpace(ctx, tenant, id)
				if err != nil {
					return Space{}, err
				}
				existing := configMap(current.Config)
				if err := protectSpaceApprovals(s.deps.Secret, tenant, id, existing); err != nil {
					return Space{}, err
				}
				encrypted, _ := spaceApprovalGate(existing, false)["jevMigrationEnc"].(string)
				discardClientSpaceApprovalEnvelope(incoming)
				preserveSpaceApprovalMigration(incoming, encrypted)
				if err := protectSpaceApprovals(s.deps.Secret, tenant, id, incoming); err != nil {
					return Space{}, err
				}
				b, _ = json.Marshal(incoming)
				v = string(b)
			}
			if (k == "avatarColor" || k == "avatarShape" || k == "avatarUrl") && v == "" {
				v = nil
			}
			sets = append(sets, col+"=?")
			args = append(args, v)
		}
	}
	if len(sets) == 0 {
		return s.GetSpace(ctx, tenant, id)
	}
	sets = append(sets, "updated_at=?")
	args = append(args, runtimeTimeString(s.now()), tenant, id)
	err := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Exec(`UPDATE spaces SET `+strings.Join(sets, ",")+` WHERE tenant_id=? AND id=?`, args...)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return adoptLegacyComputer(tx, tenant, id)
	})
	if err != nil {
		return Space{}, err
	}
	return s.GetSpace(ctx, tenant, id)
}

type agentColumns struct {
	ID               string  `gorm:"column:id"`
	TenantID         string  `gorm:"column:tenant_id"`
	SpaceID          string  `gorm:"column:space_id"`
	Name             string  `gorm:"column:name"`
	Slug             string  `gorm:"column:slug"`
	Description      string  `gorm:"column:description"`
	EnableMemory     bool    `gorm:"column:enable_memory"`
	MemoryProviderID *string `gorm:"column:memory_provider_id"`
	Config           string  `gorm:"column:config_json"`
	AvatarColor      *string `gorm:"column:avatar_color"`
	AvatarShape      *string `gorm:"column:avatar_shape"`
	AvatarURL        *string `gorm:"column:avatar_url"`
	CreatedAt        string  `gorm:"column:created_at"`
	UpdatedAt        string  `gorm:"column:updated_at"`
}

func (c agentColumns) agent() Agent {
	return Agent{ID: c.ID, TenantID: c.TenantID, SpaceID: c.SpaceID, Name: c.Name, Slug: c.Slug, Description: c.Description, EnableMemory: c.EnableMemory, MemoryProviderID: c.MemoryProviderID, Config: agentconfig.Read(c.Config), AvatarColor: c.AvatarColor, AvatarShape: c.AvatarShape, AvatarURL: c.AvatarURL, CreatedAt: parseTime(c.CreatedAt), UpdatedAt: parseTime(c.UpdatedAt)}
}

const agentColumnsList = "id,tenant_id,space_id,name,slug,description,enable_memory,memory_provider_id,config_json,avatar_color,avatar_shape,avatar_url,created_at,updated_at"

func isLegacyBotGroupAgent(a Agent) bool {
	if strings.TrimSpace(a.Description) == "Bot group" {
		return true
	}
	if len(a.Config) > 0 && strings.Contains(string(a.Config), `"botGroupMembers"`) {
		return true
	}
	return false
}

func (s *Store) ListAgents(ctx context.Context, tenant string) ([]Agent, error) {
	var rows []agentColumns
	if err := s.deps.Gorm.WithContext(ctx).Table("agents").Select(agentColumnsList).Where("tenant_id = ?", tenant).Order("created_at, id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Agent, 0, len(rows))
	for _, c := range rows {
		a := c.agent()
		if isLegacyBotGroupAgent(a) {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}
func (s *Store) validateMemoryProvider(ctx context.Context, tenant string, id *string) error {
	if id == nil || strings.TrimSpace(*id) == "" {
		return nil
	}
	var count int64
	if err := s.deps.Gorm.WithContext(ctx).Table("memory_providers").Where("tenant_id = ? AND id = ?", tenant, strings.TrimSpace(*id)).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateAgent(ctx context.Context, tenant string, in Agent) (Agent, error) {
	if _, err := s.GetSpace(ctx, tenant, in.SpaceID); err != nil {
		return Agent{}, err
	}
	if err := s.validateMemoryProvider(ctx, tenant, in.MemoryProviderID); err != nil {
		return Agent{}, err
	}
	now := s.now()
	in.ID = s.id()
	in.TenantID = tenant
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return Agent{}, errors.New("name required")
	}
	if in.Slug == "" {
		in.Slug = slugify(in.Name)
	}
	if in.Slug == "" {
		return Agent{}, errors.New("invalid slug")
	}
	if len(in.Config) == 0 {
		in.Config = json.RawMessage(`{}`)
	}
	config, err := agentconfig.Normalize(string(in.Config))
	if err != nil {
		return Agent{}, err
	}
	in.Config = config
	in.CreatedAt = now
	in.UpdatedAt = now
	err = s.deps.Gorm.WithContext(ctx).Table("agents").Create(map[string]any{"id": in.ID, "tenant_id": tenant, "space_id": in.SpaceID, "name": in.Name, "slug": in.Slug, "description": in.Description, "enable_memory": in.EnableMemory, "memory_provider_id": in.MemoryProviderID, "config_json": validJSON(in.Config, "{}"), "avatar_color": in.AvatarColor, "avatar_shape": in.AvatarShape, "avatar_url": in.AvatarURL, "created_at": runtimeTimeString(now), "updated_at": runtimeTimeString(now)}).Error
	if err != nil {
		return Agent{}, err
	}
	return in, nil
}
func (s *Store) GetAgent(ctx context.Context, tenant, id string) (Agent, error) {
	var c agentColumns
	err := s.deps.Gorm.WithContext(ctx).Table("agents").Select(agentColumnsList).Where("tenant_id = ? AND id = ?", tenant, id).Take(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Agent{}, ErrNotFound
	}
	if err != nil {
		return Agent{}, err
	}
	return c.agent(), nil
}
func (s *Store) DeleteAgent(ctx context.Context, tenant, id string) error {
	res := s.deps.Gorm.WithContext(ctx).Table("agents").Where("tenant_id = ? AND id = ?", tenant, id).Delete(nil)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
func (s *Store) UpdateAgent(ctx context.Context, tenant, id string, patch map[string]any) (Agent, error) {
	if destination, ok := patch["spaceId"]; ok {
		current, err := s.GetAgent(ctx, tenant, id)
		if err != nil {
			return Agent{}, err
		}
		if destination != current.SpaceID {
			return Agent{}, ErrConflict
		}
	}
	if rawProvider, ok := patch["memoryProviderId"]; ok {
		if rawProvider == nil || rawProvider == "" {
			patch["memoryProviderId"] = nil
		} else {
			providerID, ok := rawProvider.(string)
			if !ok {
				return Agent{}, errors.New("memoryProviderId must be a string or null")
			}
			if err := s.validateMemoryProvider(ctx, tenant, &providerID); err != nil {
				return Agent{}, err
			}
		}
	}
	allowed := map[string]string{"name": "name", "slug": "slug", "description": "description", "enableMemory": "enable_memory", "memoryProviderId": "memory_provider_id", "config": "config_json", "avatarColor": "avatar_color", "avatarShape": "avatar_shape", "avatarUrl": "avatar_url"}
	if value, ok := patch["config"]; ok {
		encoded, err := json.Marshal(value)
		if err != nil {
			return Agent{}, err
		}
		var incoming map[string]any
		if json.Unmarshal(encoded, &incoming) != nil || incoming == nil {
			return Agent{}, errors.New("invalid agent configuration")
		}
		encoded, _ = json.Marshal(incoming)
		columns := map[string]any{}
		for key, column := range allowed {
			if key != "config" {
				if v, ok := patch[key]; ok {
					if (key == "avatarColor" || key == "avatarShape" || key == "avatarUrl") && v == "" {
						v = nil
					}
					columns[column] = v
				}
			}
		}
		return s.updateAgentConfig(ctx, tenant, id, columns, func(current map[string]any) error {
			var replacement map[string]any
			if err := json.Unmarshal(encoded, &replacement); err != nil {
				return err
			}
			for key := range current {
				delete(current, key)
			}
			for key, value := range replacement {
				current[key] = value
			}
			return nil
		})
	}
	sets := []string{}
	args := []any{}
	for k, col := range allowed {
		if v, ok := patch[k]; ok {
			if k == "config" {
				b, e := json.Marshal(v)
				if e != nil {
					return Agent{}, e
				}
				var config map[string]any
				if json.Unmarshal(b, &config) != nil || config == nil {
					return Agent{}, errors.New("invalid agent configuration")
				}
				b, _ = json.Marshal(config)
				v = string(b)
			}
			if (k == "avatarColor" || k == "avatarShape" || k == "avatarUrl") && v == "" {
				v = nil
			}
			sets = append(sets, col+"=?")
			args = append(args, v)
		}
	}
	if len(sets) == 0 {
		return s.GetAgent(ctx, tenant, id)
	}
	sets = append(sets, "updated_at=?")
	args = append(args, runtimeTimeString(s.now()), tenant, id)
	res := s.deps.Gorm.WithContext(ctx).Exec(`UPDATE agents SET `+strings.Join(sets, ",")+` WHERE tenant_id=? AND id=?`, args...)
	if res.Error != nil {
		return Agent{}, res.Error
	}
	if res.RowsAffected == 0 {
		return Agent{}, ErrNotFound
	}
	return s.GetAgent(ctx, tenant, id)
}

type sessionColumns struct {
	ID              string  `gorm:"column:id"`
	AgentID         string  `gorm:"column:agent_id"`
	Title           string  `gorm:"column:title"`
	Status          string  `gorm:"column:status"`
	Kind            string  `gorm:"column:kind"`
	Project         *string `gorm:"column:project"`
	Origin          string  `gorm:"column:origin_json"`
	Model           *string `gorm:"column:model"`
	ModelRouteID    *string `gorm:"column:model_route_id"`
	Reasoning       *string `gorm:"column:reasoning"`
	DraftText       string  `gorm:"column:draft_text"`
	LastSeq         int64   `gorm:"column:last_seq"`
	ActiveRunID     *string `gorm:"column:active_run_id"`
	CreatedByUserID *string `gorm:"column:created_by_user_id"`
	CreatedAt       string  `gorm:"column:created_at"`
	UpdatedAt       string  `gorm:"column:updated_at"`
}

func (c sessionColumns) session() Session {
	return Session{ID: c.ID, AgentID: c.AgentID, Title: c.Title, Status: c.Status, Kind: c.Kind, Project: c.Project, Origin: json.RawMessage(c.Origin), Model: c.Model, ModelRouteID: c.ModelRouteID, Reasoning: c.Reasoning, DraftText: c.DraftText, LastSeq: c.LastSeq, ActiveRunID: c.ActiveRunID, CreatedByUserID: c.CreatedByUserID, CreatedAt: parseTime(c.CreatedAt), UpdatedAt: parseTime(c.UpdatedAt)}
}

const sessionColumnsList = "id,agent_id,title,status,kind,project,origin_json,model,model_route_id,reasoning,draft_text,last_seq,active_run_id,created_by_user_id,created_at,updated_at"

func (s *Store) CreateSession(ctx context.Context, tenant, user, agent string, in Session) (Session, error) {
	return s.createSessionWithComputer(ctx, tenant, user, agent, in, "")
}

func (s *Store) createSessionWithComputer(ctx context.Context, tenant, user, agent string, in Session, computer string) (Session, error) {
	a, e := s.GetAgent(ctx, tenant, agent)
	if e != nil {
		return Session{}, e
	}
	now := s.now()
	in.ID = s.id()
	in.AgentID = agent
	if in.Title == "" {
		in.Title = "New conversation"
	}
	if in.Status == "" {
		in.Status = "active"
	}
	if in.Kind == "" {
		in.Kind = "chat"
	}
	if len(in.Origin) == 0 {
		in.Origin = json.RawMessage(`{}`)
	}
	if user != "" {
		in.CreatedByUserID = &user
	}
	in.CreatedAt = now
	in.UpdatedAt = now
	e = s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if computer == "" {
			return insertSessionTx(tx, tenant, agent, in)
		}
		if err := lockDirectAccess(tx, tenant, a.SpaceID); err != nil {
			return err
		}
		if err := insertSessionTx(tx, tenant, agent, in); err != nil {
			return err
		}
		result := tx.Exec(computers.SetSessionDefaultSQL, in.ID, tenant, a.SpaceID, computer)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return sql.ErrNoRows
		}
		return nil
	})
	if e != nil {
		return Session{}, e
	}
	if user != "" && s.deps.RecordUsage != nil {
		_ = s.deps.RecordUsage(context.WithoutCancel(ctx), appdeps.UsageRecord{TenantID: tenant, UserID: user, ActorKind: "user", Category: "session", Action: "session_created", Status: "ok", AgentID: agent, SessionID: in.ID, ResourceKind: "session", ResourceID: in.ID, Summary: in.Title})
	}
	return in, nil
}
func insertSessionTx(tx *gorm.DB, tenant, agent string, in Session) error {
	if e := tx.Table("cloud_agent_sessions").Create(map[string]any{"id": in.ID, "tenant_id": tenant, "agent_id": agent, "title": in.Title, "status": in.Status, "kind": in.Kind, "project": in.Project, "origin_json": validJSON(in.Origin, "{}"), "model": in.Model, "model_route_id": in.ModelRouteID, "reasoning": in.Reasoning, "draft_text": in.DraftText, "created_by_user_id": in.CreatedByUserID, "last_seq": 0, "active_run_id": nil, "created_at": runtimeTimeString(in.CreatedAt), "updated_at": runtimeTimeString(in.CreatedAt)}).Error; e != nil {
		return e
	}
	return tx.Exec(computers.InitializeSessionDefaultSQL, in.ID, tenant).Error
}

func (s *Store) getSessionRaw(ctx context.Context, tenant, agent, id string) (Session, error) {
	if space, ok := gatewaySpace(agent); ok {
		return s.getGatewaySession(ctx, tenant, space, id)
	}
	var c sessionColumns
	e := s.deps.Gorm.WithContext(ctx).Table("cloud_agent_sessions").Select(sessionColumnsList).Where("tenant_id = ? AND agent_id = ? AND id = ?", tenant, agent, id).Take(&c).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return Session{}, ErrNotFound
	}
	if e != nil {
		return Session{}, e
	}
	return c.session(), nil
}
func (s *Store) GetSession(ctx context.Context, tenant, agent, id string) (Session, error) {
	sess, err := s.getSessionRaw(ctx, tenant, agent, id)
	if err != nil {
		return Session{}, err
	}
	if p, ok := httpx.PrincipalFrom(ctx); ok && !canAccessSession(p, string(sess.Origin)) {
		return Session{}, ErrNotFound
	}
	return sess, nil
}
func (s *Store) ListSessions(ctx context.Context, tenant, agent string, kinds []string, limit, offset int) ([]Session, error) {
	if space, ok := gatewaySpace(agent); ok {
		return s.listGatewaySessions(ctx, tenant, space, limit, offset)
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	db := s.deps.Gorm.WithContext(ctx)
	query := db.Table("cloud_agent_sessions AS s").Select(sessionColumnsList).Where("s.tenant_id = ? AND s.agent_id = ? AND s.id NOT LIKE ?", tenant, agent, acpTaskPrefix+"%")
	if len(kinds) > 0 {
		query = query.Where("s.kind IN ?", kinds)
	}
	actor, hasActor := historyViewer(ctx)
	if hasActor {
		cond, condArgs := zakuraBotSessionVisibilitySQL(db.Dialector.Name() == "postgres", "s", actor)
		query = query.Where(cond, condArgs...)
	}
	var rows []sessionColumns
	if err := query.Order("s.updated_at DESC, s.id DESC").Limit(limit).Offset(offset).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(rows))
	for _, c := range rows {
		sess := c.session()
		if hasActor && !canAccessSession(actor, string(sess.Origin)) {
			continue
		}
		out = append(out, sess)
	}
	return out, nil
}
func literalSearchPattern(q string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(q) + "%"
}

func (s *Store) SearchSessions(ctx context.Context, tenant, owner, q string, limit int) ([]Session, error) {

	return s.searchHistory(ctx, tenant, owner, q, "", "", limit)
}
func (s *Store) UpdateSession(ctx context.Context, tenant, agent, id string, patch map[string]any) (Session, error) {
	if space, ok := gatewaySpace(agent); ok {
		return s.updateGatewaySession(ctx, tenant, space, id, patch)
	}
	sess, err := s.GetSession(ctx, tenant, agent, id)
	if err != nil {
		return Session{}, err
	}
	if _, moving := patch["project"]; moving && (sessionBotOrigin(sess).BotMode || strings.HasPrefix(sess.ID, acpTaskPrefix)) {
		return Session{}, ErrConflict
	}
	allowed := map[string]string{"title": "title", "status": "status", "project": "project", "model": "model", "modelRouteId": "model_route_id", "reasoning": "reasoning", "draftText": "draft_text"}
	sets := []string{}
	args := []any{}
	for key, col := range allowed {
		if v, ok := patch[key]; ok {
			sets = append(sets, col+"=?")
			args = append(args, v)
		}
	}
	if len(sets) == 0 {
		return s.GetSession(ctx, tenant, agent, id)
	}
	sets = append(sets, "updated_at=?")
	args = append(args, runtimeTimeString(s.now()), tenant, agent, id)
	res := s.deps.Gorm.WithContext(ctx).Exec(`UPDATE cloud_agent_sessions SET `+strings.Join(sets, ",")+` WHERE tenant_id=? AND agent_id=? AND id=?`, args...)
	if res.Error != nil {
		return Session{}, res.Error
	}
	if res.RowsAffected == 0 {
		return Session{}, ErrNotFound
	}
	return s.GetSession(ctx, tenant, agent, id)
}
func (s *Store) DeleteSession(ctx context.Context, tenant, agent, id string) error {
	if space, ok := gatewaySpace(agent); ok {
		result := s.deps.Gorm.WithContext(ctx).Table("gateway_sessions").Where("tenant_id=? AND space_id=? AND id=?", tenant, space, id).Delete(nil)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	}
	if sess, err := s.GetSession(ctx, tenant, agent, id); err != nil {
		return err
	} else if sessionBotOrigin(sess).BotMode || strings.HasPrefix(id, acpTaskPrefix) {
		return ErrConflict
	}
	return s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.cancelApprovalsTx(ctx, tx, tenant, agent, id, ""); err != nil {
			return err
		}
		res := tx.Table("cloud_agent_sessions").Where("tenant_id = ? AND agent_id = ? AND id = ?", tenant, agent, id).Delete(nil)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) appendEventTx(ctx context.Context, tx *gorm.DB, sessionID, typ string, runID *string, payload any) (Event, error) {
	raw, e := json.Marshal(payload)
	if e != nil {
		return Event{}, e
	}
	var seq int64
	e = tx.Raw(`UPDATE cloud_agent_sessions SET last_seq=last_seq+1, updated_at=? WHERE id=? RETURNING last_seq`, runtimeTimeString(s.now()), sessionID).Row().Scan(&seq)
	if errors.Is(e, sql.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if e != nil {
		return Event{}, e
	}
	ev := Event{ID: s.id(), SessionID: sessionID, Seq: seq, Type: typ, RunID: runID, Payload: raw, CreatedAt: s.now()}
	e = tx.Table("cloud_agent_events").Create(map[string]any{"id": ev.ID, "session_id": sessionID, "seq": seq, "type": typ, "run_id": runID, "payload_json": string(raw), "created_at": runtimeTimeString(ev.CreatedAt)}).Error
	if e == nil && strings.HasPrefix(sessionID, acpTaskPrefix) && (typ == "tool_approval_request" || typ == "tool_approval_resolved") {
		e = s.forwardACPApprovalTx(ctx, tx, ev)
	}
	return ev, e
}
func (s *Store) AppendEvent(ctx context.Context, tenant, agent, session, typ string, runID *string, payload any) (Event, error) {
	if _, e := s.GetSession(ctx, tenant, agent, session); e != nil {
		return Event{}, e
	}
	var out Event
	e := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var x error
		out, x = s.appendEventTx(ctx, tx, session, typ, runID, payload)
		return x
	})
	return out, e
}

type EventsPage struct {
	Events       []Event
	HasMore      bool
	HasMoreAfter bool
}

type rawEventRow struct {
	ID        string  `gorm:"column:id"`
	SessionID string  `gorm:"column:session_id"`
	Seq       int64   `gorm:"column:seq"`
	Type      string  `gorm:"column:type"`
	RunID     *string `gorm:"column:run_id"`
	Raw       string  `gorm:"column:payload_json"`
	CreatedAt string  `gorm:"column:created_at"`
}

func decodeRawEvents(rows []rawEventRow, reverse bool) []Event {
	out := make([]Event, 0, len(rows))
	if reverse {
		for i := len(rows) - 1; i >= 0; i-- {
			c := rows[i]
			out = append(out, Event{ID: c.ID, SessionID: c.SessionID, Seq: c.Seq, Type: c.Type, RunID: c.RunID, Payload: json.RawMessage(c.Raw), CreatedAt: parseTime(c.CreatedAt)})
		}
		return out
	}
	for _, c := range rows {
		out = append(out, Event{ID: c.ID, SessionID: c.SessionID, Seq: c.Seq, Type: c.Type, RunID: c.RunID, Payload: json.RawMessage(c.Raw), CreatedAt: parseTime(c.CreatedAt)})
	}
	return out
}

func (s *Store) ListEventsPage(ctx context.Context, tenant, agent, session string, after, before, around int64, limit int) (EventsPage, error) {
	if _, e := s.GetSession(ctx, tenant, agent, session); e != nil {
		return EventsPage{}, e
	}
	if limit < 1 || limit > 1000 {
		limit = 200
	}
	hidden := []string{"context.messages", "context.template", "context.checkpoint"}
	base := func() *gorm.DB {
		return s.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").
			Select("id,session_id,seq,type,run_id,payload_json,created_at").
			Where("session_id = ?", session).
			Where("type NOT IN ?", hidden)
	}
	if around > 0 {
		half := max(1, limit/2)
		var olderRows []rawEventRow
		if e := base().Where("seq < ?", around).Order("seq DESC").Limit(half + 1).Scan(&olderRows).Error; e != nil {
			return EventsPage{}, e
		}
		hasMore := len(olderRows) > half
		if hasMore {
			olderRows = olderRows[:half]
		}
		rem := max(1, limit-len(olderRows))
		var newerRows []rawEventRow
		if e := base().Where("seq >= ?", around).Order("seq ASC").Limit(rem + 1).Scan(&newerRows).Error; e != nil {
			return EventsPage{}, e
		}
		hasMoreAfter := len(newerRows) > rem
		if hasMoreAfter {
			newerRows = newerRows[:rem]
		}
		events := append(decodeRawEvents(olderRows, true), decodeRawEvents(newerRows, false)...)
		return EventsPage{Events: events, HasMore: hasMore, HasMoreAfter: hasMoreAfter}, nil
	}
	if before > 0 {
		var rows []rawEventRow
		if e := base().Where("seq < ?", before).Order("seq DESC").Limit(limit + 1).Scan(&rows).Error; e != nil {
			return EventsPage{}, e
		}
		hasMore := len(rows) > limit
		if hasMore {
			rows = rows[:limit]
		}
		return EventsPage{Events: decodeRawEvents(rows, true), HasMore: hasMore}, nil
	}
	if after > 0 {
		var rows []rawEventRow
		if e := base().Where("seq > ?", after).Order("seq ASC").Limit(limit + 1).Scan(&rows).Error; e != nil {
			return EventsPage{}, e
		}
		hasMoreAfter := len(rows) > limit
		if hasMoreAfter {
			rows = rows[:limit]
		}
		return EventsPage{Events: decodeRawEvents(rows, false), HasMoreAfter: hasMoreAfter}, nil
	}
	var rows []rawEventRow
	if e := base().Order("seq DESC").Limit(limit + 1).Scan(&rows).Error; e != nil {
		return EventsPage{}, e
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	return EventsPage{Events: decodeRawEvents(rows, true), HasMore: hasMore}, nil
}

func (s *Store) ListEvents(ctx context.Context, tenant, agent, session string, after int64, limit int) ([]Event, error) {
	if space, ok := gatewaySpace(agent); ok {
		return s.gatewayEvents(ctx, tenant, space, session, after, limit)
	}
	if _, e := s.GetSession(ctx, tenant, agent, session); e != nil {
		return nil, e
	}
	if limit < 1 || limit > 1000 {
		limit = 200
	}
	var rows []rawEventRow
	if e := s.deps.Gorm.WithContext(ctx).Table("cloud_agent_events").Select("id,session_id,seq,type,run_id,payload_json,created_at").Where("session_id = ? AND seq > ?", session, after).Where("type NOT IN ?", []string{"context.messages", "context.template", "context.checkpoint"}).Order("seq").Limit(limit).Scan(&rows).Error; e != nil {
		return nil, e
	}
	return decodeRawEvents(rows, false), nil
}
func (s *Store) StartRun(ctx context.Context, tenant, agent, session, content string, attachments, options json.RawMessage) (Run, error) {
	return s.StartRunWith(ctx, tenant, agent, session, runStartSpec{Content: content, Attachments: attachments, Options: options})
}

// runStartSpec describes the user_message/run_start pair a new run writes.
// SkipUserMessage is set when regenerating: the run answers an existing
// message (ReplyTo) instead of appending a new one.
type runStartSpec struct {
	acpDispatch     *acpTask
	acpWake         string
	fromBotQueue    bool
	MessageID       string
	Content         string
	Context         *MessageContext
	Attachments     json.RawMessage
	Options         json.RawMessage
	HasParent       bool
	ParentRunID     *string
	Continue        bool
	SkipUserMessage bool
	ReplyTo         string
	UserID          string
	UserName        string
}

func (s *Store) StartRunWith(ctx context.Context, tenant, agent, session string, spec runStartSpec) (Run, error) {
	if !spec.SkipUserMessage && strings.TrimSpace(spec.Content) == "" && !hasAttachments(spec.Attachments) {
		return Run{}, errors.New("content or attachments required")
	}
	var sess Session
	if spec.acpDispatch != nil {
		sess = spec.acpDispatch.session()
	} else {
		if strings.HasPrefix(session, acpTaskPrefix) {
			return Run{}, ErrNotFound
		}
		var lookupErr error
		sess, lookupErr = s.GetSession(ctx, tenant, agent, session)
		if lookupErr != nil {
			return Run{}, lookupErr
		}
	}
	if spec.MessageID == "" && !spec.SkipUserMessage {
		spec.MessageID = s.id()
	}
	replyTo := spec.ReplyTo
	if replyTo == "" {
		replyTo = spec.MessageID
	}
	now := s.now()
	run := Run{ID: s.id(), SessionID: session, Status: "running", StartedAt: &now, CreatedAt: now}
	e := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.guardAgentWorkspaceTx(tx, tenant, agent); err != nil {
			return err
		}
		if spec.acpDispatch != nil {
			if err := insertSessionTx(tx, tenant, agent, sess); err != nil {
				return err
			}
		}
		res := tx.Table("cloud_agent_sessions").Where("tenant_id = ? AND agent_id = ? AND id = ? AND active_run_id IS NULL", tenant, agent, session).Updates(map[string]any{"active_run_id": run.ID, "updated_at": runtimeTimeString(now)})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrConflict
		}
		if e := tx.Table("cloud_agent_runs").Create(map[string]any{"id": run.ID, "session_id": session, "status": run.Status, "cancel_requested": false, "error": nil, "started_at": runtimeTimeString(now), "completed_at": nil, "created_at": runtimeTimeString(now)}).Error; e != nil {
			return e
		}
		if spec.acpWake != "" {
			if err := s.claimACPWakeTx(tx, spec.acpWake, session, run.ID); err != nil {
				return err
			}
		} else if e := tx.Exec(computers.SnapshotRunTargetSQL, run.ID, tenant).Error; e != nil {
			return e
		}
		if spec.acpDispatch != nil {
			if err := s.insertACPTaskTx(ctx, tx, *spec.acpDispatch, run.ID); err != nil {
				return err
			}
		}
		if spec.fromBotQueue {
			items, err := queueState(tx, session)
			if err != nil {
				return err
			}
			if len(items) == 0 || items[0].ID != spec.MessageID || items[0].Content != spec.Content {
				return ErrConflict
			}
			if _, err = s.appendEventTx(ctx, tx, session, "queue_update", nil, map[string]any{"items": items[1:]}); err != nil {
				return err
			}
		}
		if sess.Kind == "bot-work" {
			res := tx.Table("bot_work_requests").Where("task_id=? AND message_id=? AND run_id IS NULL", session, spec.MessageID).Update("run_id", run.ID)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return ErrConflict
			}
		}
		if !spec.SkipUserMessage {
			payload := map[string]any{"messageId": spec.MessageID, "content": spec.Content, "attachments": json.RawMessage(validJSON(spec.Attachments, "[]")), "options": json.RawMessage(validJSON(spec.Options, "{}"))}
			if spec.Context != nil {
				payload["context"] = spec.Context
			}
			if spec.HasParent {
				if spec.ParentRunID != nil && *spec.ParentRunID != "" {
					payload["parentRunId"] = *spec.ParentRunID
				} else {
					payload["parentRunId"] = nil
				}
			}
			if spec.acpWake != "" {
				payload["acpTaskId"] = spec.acpWake
				payload["continue"] = true
			}
			if spec.Continue {
				payload["continue"] = true
			}
			if spec.UserID != "" {
				payload["userId"] = spec.UserID
				if spec.UserName != "" {
					payload["userName"] = spec.UserName
				}
			}
			eventType := "user_message"
			var peer struct {
				Platform      string
				SenderAgentID string `json:"senderAgentId"`
			}
			if strings.HasPrefix(session, "peer-") && json.Unmarshal(sess.Origin, &peer) == nil && peer.Platform == "agent-peer" {
				eventType = "agent_message"
				delete(payload, "userId")
				delete(payload, "userName")
				payload["senderAgentId"] = peer.SenderAgentID
				payload["recipientAgentId"] = agent
			}
			if _, e := s.appendEventTx(ctx, tx, session, eventType, &run.ID, payload); e != nil {
				return e
			}
			if spec.acpWake == "" {
				if e := s.persistBotUserTx(ctx, tx, tenant, agent, session, spec.MessageID, spec.Content, spec.Attachments); e != nil {
					return e
				}
			}
		}
		start := map[string]any{"runId": run.ID, "status": "running", "replyToMessageId": replyTo}
		if len(spec.Options) > 0 && json.Valid(spec.Options) && string(spec.Options) != "{}" && string(spec.Options) != "null" {
			start["options"] = json.RawMessage(spec.Options)
		}
		_, e := s.appendEventTx(ctx, tx, session, "run_start", &run.ID, start)
		return e
	})
	if e == nil {
		if sess, lookupErr := s.GetSession(context.WithoutCancel(ctx), tenant, agent, session); lookupErr == nil && sess.CreatedByUserID != nil && s.deps.RecordUsage != nil {
			_ = s.deps.RecordUsage(context.WithoutCancel(ctx), appdeps.UsageRecord{TenantID: tenant, UserID: *sess.CreatedByUserID, ActorKind: "user", Category: "run", Action: "run_started", Status: "ok", AgentID: agent, SessionID: session, ResourceKind: "run", ResourceID: run.ID, Summary: "Run started"})
		}
	}
	return run, e
}
func (s *Store) GetRun(ctx context.Context, tenant, agent, session, runID string) (Run, error) {
	if _, e := s.GetSession(ctx, tenant, agent, session); e != nil {
		return Run{}, e
	}
	var c struct {
		ID              string  `gorm:"column:id"`
		SessionID       string  `gorm:"column:session_id"`
		Status          string  `gorm:"column:status"`
		CancelRequested bool    `gorm:"column:cancel_requested"`
		Error           *string `gorm:"column:error"`
		StartedAt       *string `gorm:"column:started_at"`
		CompletedAt     *string `gorm:"column:completed_at"`
		CreatedAt       string  `gorm:"column:created_at"`
	}
	e := s.deps.Gorm.WithContext(ctx).Table("cloud_agent_runs").Select("id,session_id,status,cancel_requested,error,started_at,completed_at,created_at").Where("session_id = ? AND id = ?", session, runID).Take(&c).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return Run{}, ErrNotFound
	}
	if e != nil {
		return Run{}, e
	}
	x := Run{ID: c.ID, SessionID: c.SessionID, Status: c.Status, CancelRequested: c.CancelRequested, Error: c.Error, CreatedAt: parseTime(c.CreatedAt)}
	if c.StartedAt != nil {
		t := parseTime(*c.StartedAt)
		x.StartedAt = &t
	}
	if c.CompletedAt != nil {
		t := parseTime(*c.CompletedAt)
		x.CompletedAt = &t
	}
	return x, nil
}
func (s *Store) FinishRun(ctx context.Context, tenant, agent, session, runID, status string, errText *string, payload any) error {
	if status != "completed" && status != "failed" && status != "cancelled" {
		return errors.New("invalid terminal status")
	}
	sess, e := s.GetSession(ctx, tenant, agent, session)
	if e != nil {
		return e
	}
	e = s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := s.now()
		res := tx.Table("cloud_agent_runs").Where("id = ? AND session_id = ? AND status IN ('running','queued')", runID, session).Updates(map[string]any{"status": status, "error": errText, "completed_at": runtimeTimeString(now)})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrConflict
		}
		if e := tx.Table("cloud_agent_sessions").Where("id = ? AND active_run_id = ?", session, runID).Updates(map[string]any{"active_run_id": nil, "updated_at": runtimeTimeString(now)}).Error; e != nil {
			return e
		}
		if e := s.cancelApprovalsTx(ctx, tx, tenant, agent, session, runID); e != nil {
			return e
		}
		if sess.Kind == "bot-work" && sessionBotOrigin(sess).BotMode {
			if err := s.reportBotWorkTx(ctx, tx, tenant, sess, runID, status, ""); err != nil {
				return err
			}
		}
		if strings.HasPrefix(session, acpTaskPrefix) {
			if err := s.finishACPTaskTx(ctx, tx, session, runID, status, errText); err != nil {
				return err
			}
		}
		terminalPayload := map[string]any{"runId": runID, "status": status}
		if errText != nil {
			terminalPayload["error"] = *errText
		}
		terminalPayload["result"] = payload
		if status == "failed" {
			if e := s.persistBotFailureTx(ctx, tx, tenant, agent, session, runID); e != nil {
				return e
			}
			message := "run failed"
			if errText != nil && *errText != "" {
				message = *errText
			}
			terminalPayload["message"] = message
			if _, e := s.appendEventTx(ctx, tx, session, "run_error", &runID, terminalPayload); e != nil {
				return e
			}
			// run_end is what clients key "run finished" on; run_error alone
			// leaves the UI believing the run is still active.
			_, e := s.appendEventTx(ctx, tx, session, "run_end", &runID, map[string]any{"runId": runID, "status": status, "error": message})
			return e
		}
		_, e := s.appendEventTx(ctx, tx, session, "run_end", &runID, terminalPayload)
		return e
	})
	if e == nil {
		s.recordRunTerminal(context.WithoutCancel(ctx), tenant, agent, session, runID, status)
	}
	return e
}

func (s *Store) recordRunTerminal(ctx context.Context, tenant, agent, session, runID, status string) {
	if s.deps.RecordUsage == nil {
		return
	}
	sess, err := s.GetSession(ctx, tenant, agent, session)
	if err != nil || sess.CreatedByUserID == nil || *sess.CreatedByUserID == "" {
		return
	}
	run, err := s.GetRun(ctx, tenant, agent, session, runID)
	if err != nil {
		return
	}
	duration := int64(0)
	if run.StartedAt != nil && run.CompletedAt != nil {
		duration = run.CompletedAt.Sub(*run.StartedAt).Milliseconds()
		if duration < 0 {
			duration = 0
		}
	}
	action, usageStatus := "run_"+status, "ok"
	if status == "failed" || status == "cancelled" {
		usageStatus = "error"
	}
	_ = s.deps.RecordUsage(ctx, appdeps.UsageRecord{TenantID: tenant, UserID: *sess.CreatedByUserID, ActorKind: "user", Category: "run", Action: action, Status: usageStatus, DurationMS: duration, AgentID: agent, SessionID: session, ResourceKind: "run", ResourceID: runID, Summary: "Run " + status})
}
func (s *Store) CancelRun(ctx context.Context, tenant, agent, session string) (Run, error) {
	sess, e := s.GetSession(ctx, tenant, agent, session)
	if e != nil {
		return Run{}, e
	}
	if sess.ActiveRunID == nil {
		return Run{}, ErrConflict
	}
	rid := *sess.ActiveRunID
	now := s.now()
	e = s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Table("cloud_agent_runs").Where("id = ? AND session_id = ? AND status IN ('queued','running')", rid, session).Updates(map[string]any{"cancel_requested": true, "status": "cancelled", "completed_at": runtimeTimeString(now)})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrConflict
		}
		res = tx.Table("cloud_agent_sessions").Where("id = ? AND active_run_id = ?", session, rid).Updates(map[string]any{"active_run_id": nil, "updated_at": runtimeTimeString(now)})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrConflict
		}
		if e := s.cancelApprovalsTx(ctx, tx, tenant, agent, session, rid); e != nil {
			return e
		}
		_, e := s.appendEventTx(ctx, tx, session, "run_end", &rid, map[string]any{"runId": rid, "status": "cancelled"})
		return e
	})
	if e != nil {
		return Run{}, e
	}
	run, e := s.GetRun(ctx, tenant, agent, session, rid)
	if e == nil {
		s.recordRunTerminal(context.WithoutCancel(ctx), tenant, agent, session, rid, "cancelled")
	}
	return run, e
}
func (s *Store) RecoverRuns(ctx context.Context) (int64, error) {
	type recovered struct {
		Cancelled bool   `gorm:"column:cancel_requested"`
		Tenant    string `gorm:"column:tenant_id"`
		Agent     string `gorm:"column:agent_id"`
		Session   string `gorm:"column:session_id"`
		Run       string `gorm:"column:run_id"`
	}
	items := []recovered{}
	if err := s.deps.Gorm.WithContext(ctx).Raw(`SELECT cs.tenant_id,cs.agent_id,cs.id AS session_id,r.id AS run_id,r.cancel_requested FROM cloud_agent_runs r JOIN cloud_agent_sessions cs ON cs.id=r.session_id WHERE r.status='running'`).Scan(&items).Error; err != nil {
		return 0, err
	}
	now := s.now()
	var recoveredCount int64
	for _, item := range items {
		status := "failed"
		reason := "server restarted"
		message := &reason
		if item.Cancelled {
			status = "cancelled"
			message = nil
		}
		err := s.FinishRun(ctx, item.Tenant, item.Agent, item.Session, item.Run, status, message, nil)
		if errors.Is(err, ErrConflict) {
			continue
		}
		if err != nil {
			return recoveredCount, err
		}
		recoveredCount++
	}
	if err := s.deps.Gorm.WithContext(ctx).Exec(`UPDATE cloud_agent_sessions SET active_run_id=NULL,updated_at=? WHERE active_run_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM cloud_agent_runs r WHERE r.id=cloud_agent_sessions.active_run_id AND r.status='running')`, runtimeTimeString(now)).Error; err != nil {
		return recoveredCount, err
	}
	// Protocol processes and human waits cannot safely survive this process.
	// Cancel runless ACP requests too; replay must never grant fresh execution.
	var pending []struct {
		Tenant  string `gorm:"column:tenant_id"`
		Agent   string `gorm:"column:agent_id"`
		Session string `gorm:"column:session_id"`
	}
	if err := s.deps.Gorm.WithContext(ctx).Table("agent_tool_approvals").Select("DISTINCT tenant_id,agent_id,session_id").Where("status='pending'").Find(&pending).Error; err != nil {
		return recoveredCount, err
	}
	for _, approval := range pending {
		if err := s.cancelApprovals(ctx, approval.Tenant, approval.Agent, approval.Session, ""); err != nil {
			return recoveredCount, err
		}
	}
	return recoveredCount, nil
}

func (s *Store) ListMemories(ctx context.Context, tenant, agent, q, layer string, limit int) ([]Memory, error) {
	if _, e := s.GetAgent(ctx, tenant, agent); e != nil {
		return nil, e
	}
	if limit < 1 || limit > 500 {
		limit = 100
	}
	query := memoryRows(ctx, s.deps.Gorm, tenant, agent).Select(memoryCandidateColumns)
	if q != "" {
		pattern := literalSearchPattern(q)
		query = query.Where("(LOWER(content) LIKE LOWER(?) ESCAPE '!' OR LOWER(tags_json) LIKE LOWER(?) ESCAPE '!' OR LOWER(metadata_json) LIKE LOWER(?) ESCAPE '!')", pattern, pattern, pattern)
	}
	if layer != "" {
		query = query.Where("layer = ?", layer)
	}
	var rows []struct {
		ID             string  `gorm:"column:id"`
		AgentID        string  `gorm:"column:agent_id"`
		ProviderID     *string `gorm:"column:provider_id"`
		UserID         *string `gorm:"column:user_id"`
		ScopeKind      string  `gorm:"column:scope_kind"`
		ScopeID        *string `gorm:"column:scope_id"`
		Layer          string  `gorm:"column:layer"`
		Content        string  `gorm:"column:content"`
		Tags           string  `gorm:"column:tags_json"`
		Pinned         bool    `gorm:"column:pinned"`
		Importance     string  `gorm:"column:importance"`
		Source         string  `gorm:"column:source"`
		Metadata       string  `gorm:"column:metadata_json"`
		RecallCount    int     `gorm:"column:recall_count"`
		LastRecalledAt *string `gorm:"column:last_recalled_at"`
		CreatedAt      string  `gorm:"column:created_at"`
		UpdatedAt      string  `gorm:"column:updated_at"`
	}
	if e := query.Order("pinned DESC, updated_at DESC").Limit(limit).Scan(&rows).Error; e != nil {
		return nil, e
	}
	out := make([]Memory, 0, len(rows))
	for _, c := range rows {
		var lastRecalled *time.Time
		if c.LastRecalledAt != nil && *c.LastRecalledAt != "" {
			parsed := parseTime(*c.LastRecalledAt)
			lastRecalled = &parsed
		}
		out = append(out, Memory{
			ID:             c.ID,
			AgentID:        c.AgentID,
			ProviderID:     c.ProviderID,
			UserID:         c.UserID,
			ScopeKind:      c.ScopeKind,
			ScopeID:        c.ScopeID,
			Layer:          c.Layer,
			Content:        c.Content,
			Tags:           json.RawMessage(c.Tags),
			Pinned:         c.Pinned,
			Importance:     c.Importance,
			Source:         c.Source,
			Metadata:       json.RawMessage(c.Metadata),
			RecallCount:    c.RecallCount,
			LastRecalledAt: lastRecalled,
			CreatedAt:      parseTime(c.CreatedAt),
			UpdatedAt:      parseTime(c.UpdatedAt),
		})
	}
	return out, nil
}
func (s *Store) CreateMemory(ctx context.Context, tenant, agent string, in Memory) (Memory, error) {
	a, err := s.GetAgent(ctx, tenant, agent)
	if err != nil {
		return Memory{}, err
	}
	if scope := memoryTurnScopeFromContext(ctx); scope.ScopeKind == botMemoryScope && scope.SpaceID != a.SpaceID {
		return Memory{}, ErrNotFound
	}
	if err := bindMemoryScope(ctx, agent, &in); err != nil {
		return Memory{}, err
	}
	in.Content = strings.TrimSpace(in.Content)
	if in.Content == "" {
		return Memory{}, errors.New("content required")
	}
	if in.Layer == "" {
		in.Layer = "fact"
	}
	if in.ScopeKind == "" {
		in.ScopeKind = "global"
	}
	if in.Importance == "" {
		in.Importance = "3"
	}
	if in.Source == "" {
		in.Source = "manual"
	}
	if len(in.Tags) == 0 {
		in.Tags = json.RawMessage(`[]`)
	}
	if len(in.Metadata) == 0 {
		in.Metadata = json.RawMessage(`{}`)
	}
	now := s.now()
	in.ID = s.id()
	in.AgentID = agent
	in.CreatedAt = now
	in.UpdatedAt = now
	pinned := 0
	if in.Pinned {
		pinned = 1
	}
	var userID, scopeID any
	if in.UserID != nil && strings.TrimSpace(*in.UserID) != "" {
		trimmed := strings.TrimSpace(*in.UserID)
		in.UserID = &trimmed
		userID = trimmed
	}
	if in.ScopeID != nil && strings.TrimSpace(*in.ScopeID) != "" {
		trimmed := strings.TrimSpace(*in.ScopeID)
		in.ScopeID = &trimmed
		scopeID = trimmed
	}
	e := s.deps.Gorm.WithContext(ctx).Table("memories").Create(map[string]any{
		"id":            in.ID,
		"tenant_id":     tenant,
		"agent_id":      agent,
		"provider_id":   in.ProviderID,
		"user_id":       userID,
		"scope_kind":    in.ScopeKind,
		"scope_id":      scopeID,
		"layer":         in.Layer,
		"content":       in.Content,
		"tags_json":     validJSON(in.Tags, "[]"),
		"pinned":        pinned,
		"importance":    in.Importance,
		"source":        in.Source,
		"metadata_json": validJSON(in.Metadata, "{}"),
		"created_at":    runtimeTimeString(now),
		"updated_at":    runtimeTimeString(now),
	}).Error
	return in, e
}
func (s *Store) DeleteMemory(ctx context.Context, tenant, agent, id string) error {
	res := memoryRows(ctx, s.deps.Gorm, tenant, agent).Where("id = ?", id).Delete(nil)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
func (s *Store) ClearMemories(ctx context.Context, tenant, agent string) (int64, error) {
	res := memoryRows(ctx, s.deps.Gorm, tenant, agent).Delete(nil)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

type upstreamColumns struct {
	ID        string  `gorm:"column:id"`
	Name      string  `gorm:"column:name"`
	Slug      string  `gorm:"column:slug"`
	Protocol  string  `gorm:"column:protocol"`
	Config    string  `gorm:"column:config_json"`
	Status    string  `gorm:"column:status"`
	LastError *string `gorm:"column:last_error"`
	CreatedAt string  `gorm:"column:created_at"`
	UpdatedAt string  `gorm:"column:updated_at"`
}

func (c upstreamColumns) upstream() Upstream {
	return Upstream{ID: c.ID, Name: c.Name, Slug: c.Slug, Protocol: c.Protocol, Config: json.RawMessage(c.Config), Status: c.Status, LastError: c.LastError, CreatedAt: parseTime(c.CreatedAt), UpdatedAt: parseTime(c.UpdatedAt)}
}

func (s *Store) ListUpstreams(ctx context.Context, tenant string) ([]Upstream, error) {
	var rows []upstreamColumns
	if e := s.deps.Gorm.WithContext(ctx).Table("model_upstreams").Select("id,name,slug,protocol,config_json,status,last_error,created_at,updated_at").Where("tenant_id = ?", tenant).Order("created_at, id").Scan(&rows).Error; e != nil {
		return nil, e
	}
	out := make([]Upstream, 0, len(rows))
	for _, c := range rows {
		out = append(out, c.upstream())
	}
	return out, nil
}
func (s *Store) CreateUpstream(ctx context.Context, tenant string, in Upstream) (Upstream, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" && in.Protocol == "typesafe" {
		in.Name = "Jev"
	}
	if in.Name == "" {
		return Upstream{}, errors.New("name required")
	}
	if in.Slug == "" {
		in.Slug = slugify(in.Name)
	}
	if in.Protocol == "" {
		in.Protocol = "openai"
	}
	if in.Status == "" {
		in.Status = "ready"
	}
	if len(in.Config) == 0 {
		in.Config = json.RawMessage(`{}`)
	}
	if err := validateUpstreamForSaaS(s.deps, in.Protocol, in.Config); err != nil {
		return Upstream{}, err
	}
	now := s.now()
	in.ID = s.id()
	var protected map[string]any
	if json.Unmarshal(in.Config, &protected) != nil || protected == nil {
		return Upstream{}, errors.New("config must be an object")
	}
	if base := subscriptionBases[in.Protocol]; base != "" && mapStringValue(protected["baseUrl"]) == "" {
		protected["baseUrl"] = base
	}
	if in.Protocol == "typesafe" && mapStringValue(protected["baseUrl"]) == "" {
		protected["baseUrl"] = "https://api.typesafe.ai"
	}
	if e := protectModelConfig(s.deps.Secret, tenant, in.ID, protected, ""); e != nil {
		return Upstream{}, e
	}
	if subscriptionKind(in.Protocol) != "" && in.Status == "ready" && protected["hasAccessToken"] != true && protected["hasApiKey"] != true {
		in.Status = "auth_required"
	}
	in.Config, _ = json.Marshal(protected)
	in.CreatedAt = now
	in.UpdatedAt = now
	e := s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("model_upstreams").Create(map[string]any{"id": in.ID, "tenant_id": tenant, "name": in.Name, "slug": in.Slug, "protocol": in.Protocol, "config_json": validJSON(in.Config, "{}"), "status": in.Status, "last_error": in.LastError, "created_at": runtimeTimeString(now), "updated_at": runtimeTimeString(now)}).Error; err != nil {
			return err
		}
		local := *s
		deps := *s.deps
		deps.Gorm = tx
		local.deps = &deps
		return local.ensureJevPreset(ctx, tenant, in)
	})
	return in, e
}
func (s *Store) GetUpstream(ctx context.Context, tenant, id string) (Upstream, error) {
	var c upstreamColumns
	e := s.deps.Gorm.WithContext(ctx).Table("model_upstreams").Select("id,name,slug,protocol,config_json,status,last_error,created_at,updated_at").Where("tenant_id = ? AND id = ?", tenant, id).Take(&c).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return Upstream{}, ErrNotFound
	}
	if e != nil {
		return Upstream{}, e
	}
	return c.upstream(), nil
}
func (s *Store) DeleteUpstream(ctx context.Context, tenant, id string) error {
	return s.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := tx.Table("model_routes").Where("tenant_id = ? AND upstream_id = ?", tenant, id).Delete(nil).Error; e != nil {
			return e
		}
		res := tx.Table("model_upstreams").Where("tenant_id = ? AND id = ?", tenant, id).Delete(nil)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}
func (s *Store) ListRoutes(ctx context.Context, tenant, capability string) ([]ModelRoute, error) {
	query := s.deps.Gorm.WithContext(ctx).Table("model_routes").Select("id,name,slug,capability,alias,upstream_id,model,options_json,priority,weight,is_default,status,last_error,created_at,updated_at").Where("tenant_id = ?", tenant)
	if capability != "" {
		query = query.Where("capability = ?", capability)
	}
	var rows []struct {
		ID         string  `gorm:"column:id"`
		Name       string  `gorm:"column:name"`
		Slug       string  `gorm:"column:slug"`
		Capability string  `gorm:"column:capability"`
		Alias      *string `gorm:"column:alias"`
		UpstreamID string  `gorm:"column:upstream_id"`
		Model      string  `gorm:"column:model"`
		Options    string  `gorm:"column:options_json"`
		Priority   string  `gorm:"column:priority"`
		Weight     string  `gorm:"column:weight"`
		IsDefault  bool    `gorm:"column:is_default"`
		Status     string  `gorm:"column:status"`
		LastError  *string `gorm:"column:last_error"`
		CreatedAt  string  `gorm:"column:created_at"`
		UpdatedAt  string  `gorm:"column:updated_at"`
	}
	if e := query.Order("is_default DESC, CAST(priority AS INTEGER), id").Scan(&rows).Error; e != nil {
		return nil, e
	}
	out := make([]ModelRoute, 0, len(rows))
	for _, c := range rows {
		priority, _ := strconv.Atoi(c.Priority)
		weight, _ := strconv.Atoi(c.Weight)
		out = append(out, ModelRoute{ID: c.ID, Name: c.Name, Slug: c.Slug, Capability: c.Capability, Alias: c.Alias, UpstreamID: c.UpstreamID, Model: c.Model, Options: json.RawMessage(c.Options), Priority: priority, Weight: weight, IsDefault: c.IsDefault, Status: c.Status, LastError: c.LastError, CreatedAt: parseTime(c.CreatedAt), UpdatedAt: parseTime(c.UpdatedAt)})
	}
	return out, nil
}
func (s *Store) CreateRoute(ctx context.Context, tenant string, in ModelRoute) (ModelRoute, error) {
	upstream, upstreamErr := s.GetUpstream(ctx, tenant, in.UpstreamID)
	if upstreamErr != nil {
		return ModelRoute{}, upstreamErr
	}
	if in.Name == "" {
		return ModelRoute{}, errors.New("name required")
	}
	if in.Slug == "" {
		in.Slug = slugify(in.Name)
	}
	if in.Capability == "" {
		in.Capability = "chat"
	}
	if err := validateProviderCapability(upstream.Protocol, in.Capability); err != nil {
		return ModelRoute{}, err
	}
	if in.Model == "" {
		return ModelRoute{}, errors.New("model required")
	}
	if in.Priority == 0 {
		in.Priority = 100
	}
	if in.Weight == 0 {
		in.Weight = 100
	}
	if in.Status == "" {
		in.Status = "ready"
	}
	if len(in.Options) == 0 {
		in.Options = json.RawMessage(`{}`)
	}
	now := s.now()
	in.ID = s.id()
	in.CreatedAt = now
	in.UpdatedAt = now
	e := s.deps.Gorm.WithContext(ctx).Table("model_routes").Create(map[string]any{"id": in.ID, "tenant_id": tenant, "name": in.Name, "slug": in.Slug, "capability": in.Capability, "alias": in.Alias, "upstream_id": in.UpstreamID, "model": in.Model, "options_json": validJSON(in.Options, "{}"), "priority": strconv.Itoa(in.Priority), "weight": strconv.Itoa(in.Weight), "is_default": in.IsDefault, "status": in.Status, "last_error": in.LastError, "created_at": runtimeTimeString(now), "updated_at": runtimeTimeString(now)}).Error
	return in, e
}
func (s *Store) DeleteRoute(ctx context.Context, tenant, id string) error {
	res := s.deps.Gorm.WithContext(ctx).Table("model_routes").Where("tenant_id = ? AND id = ?", tenant, id).Delete(nil)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ResolveModel(ctx context.Context, tenant, capability, model string) (ModelRoute, Upstream, error) {
	candidates, e := s.ResolveCandidates(ctx, tenant, capability, model)
	if e != nil {
		return ModelRoute{}, Upstream{}, e
	}
	return candidates[0].Route, candidates[0].Upstream, nil
}

type ModelCandidate struct {
	Route    ModelRoute
	Upstream Upstream
}

func (s *Store) ResolveCandidates(ctx context.Context, tenant, capability, model string) ([]ModelCandidate, error) {
	routes, e := s.ListRoutes(ctx, tenant, capability)
	if e != nil {
		return nil, e
	}
	var candidates []ModelRoute
	for _, r := range routes {
		if r.Status != "ready" {
			continue
		}
		if model == "" && r.IsDefault {
			candidates = append(candidates, r)
		} else if r.Model == model || (r.Alias != nil && *r.Alias == model) || r.Slug == model {
			candidates = append(candidates, r)
		}
	}
	if model == "" {
		for _, r := range routes {
			if r.Status != "ready" || r.IsDefault {
				continue
			}
			candidates = append(candidates, r)
		}
	}
	if len(candidates) == 0 && model != "" {
		for _, r := range routes {
			if r.Status == "ready" {
				candidates = append(candidates, r)
			}
		}
	}
	if len(candidates) == 0 {
		return nil, ErrNotFound
	}
	// Weighted choice determines the first attempt while every remaining route is
	// retained as an ordered failover candidate. Restrict the draw to the best
	// priority tier so a low-priority fallback cannot steal normal traffic.
	best := candidates[0].Priority
	total := 0
	for _, r := range candidates {
		if r.Priority != best {
			break
		}
		if r.Weight > 0 {
			total += r.Weight
		}
	}
	chosen := 0
	if total > 0 {
		draw := mathrand.Intn(total)
		for i, r := range candidates {
			if r.Priority != best {
				break
			}
			draw -= max(r.Weight, 0)
			if draw < 0 {
				chosen = i
				break
			}
		}
	}
	if chosen > 0 {
		picked := candidates[chosen]
		copy(candidates[1:chosen+1], candidates[0:chosen])
		candidates[0] = picked
	}
	// Deduplicate upstreams before loading. A single upstream is the common
	// case; keep its indexed lookup cheap even when several routes share it.
	ids := make([]string, 0, len(candidates))
	upstreams := make(map[string]Upstream, len(candidates))
	for _, route := range candidates {
		if _, seen := upstreams[route.UpstreamID]; !seen {
			ids = append(ids, route.UpstreamID)
			upstreams[route.UpstreamID] = Upstream{}
		}
	}
	clear(upstreams)
	if len(ids) == 1 {
		up, err := s.GetUpstream(ctx, tenant, ids[0])
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		if err == nil && up.Status == "ready" {
			upstreams[up.ID] = up
		}
	} else {
		query := s.deps.Gorm.WithContext(ctx).Table("model_upstreams").
			Select("id,name,slug,protocol,config_json,status,last_error,created_at,updated_at").
			Where("tenant_id = ? AND status = ?", tenant, "ready")
		if len(ids) <= 500 {
			query = query.Where("id IN ?", ids)
		} else {
			// Avoid database bind-parameter limits for very large catalogs.
			routeIDs := s.deps.Gorm.Table("model_routes").Select("upstream_id").Where("tenant_id = ? AND status = ?", tenant, "ready")
			if capability != "" {
				routeIDs = routeIDs.Where("capability = ?", capability)
			}
			query = query.Where("id IN (?)", routeIDs)
		}
		var rows []upstreamColumns
		if err := query.Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			upstreams[row.ID] = row.upstream()
		}
	}
	out := make([]ModelCandidate, 0, len(candidates))
	for _, route := range candidates {
		if up, ok := upstreams[route.UpstreamID]; ok {
			out = append(out, ModelCandidate{Route: route, Upstream: up})
		}
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, nil
}

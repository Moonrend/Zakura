// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Incarnation identifies the workspace storage. Generation identifies one
// authenticated socket, including reconnects to the same storage on another hub.
type runnerRecord struct {
	models.RuntimeNode
	AutoUpdate  bool   `gorm:"column:auto_update"`
	Incarnation string `gorm:"column:incarnation"`
	Generation  int64  `gorm:"column:connection_generation"`
}

func (h *handler) runnerRecord(ctx context.Context, id, hash string) (runnerRecord, error) {
	var node runnerRecord
	q := h.deps.Gorm.WithContext(ctx).Table("runtime_nodes").Where("token_hash=? AND kind<>'local'", hash)
	if id != "" {
		q = q.Where("id=?", id)
	}
	err := q.Take(&node).Error
	return node, err
}

// runnerInfo is published as one immutable value, only after identity checks
// and storage updates succeed. It is discarded along with the socket.
type runnerInfo struct {
	Version      string          `json:"version"`
	BinPath      string          `json:"binPath"`
	Kind         string          `json:"kind"`
	StorageRoot  string          `json:"storageRoot"`
	HostInfo     json.RawMessage `json:"hostInfo"`
	Capabilities json.RawMessage `json:"capabilities"`
	incarnation  string
	stable       runnerMetadata
}

// Retain the address used to pin MCP connections and the node's advertised
// interface. Disk usage, Docker/volume readiness, IP inventories and load are
// probes. In particular workspaceProtocolV2 depends on a live volume check.
var runnerHostFields = []string{"hostname", "platform", "os", "arch", "primaryIp"}
var runnerCapabilityFields = []string{
	"host", "pty", "privateAtomicFS", "boundedExecOutput", "boundedDockerExecInputOutput",
	"filesystemNoFollowStat", "filesystemWorkspaceMigration", "dockerCreateReceipts",
}

func runnerFields(raw json.RawMessage, keys []string) string {
	return mergeRunnerFields("{}", raw, keys)
}

// Older HTTP clients can send just one property. Only the hub's full sys.info
// report can withdraw an omitted capability or address.
func mergeRunnerFields(base string, raw json.RawMessage, keys []string) string {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil {
		return base
	}
	stable := make(map[string]any, len(keys))
	if base != "{}" {
		_ = json.Unmarshal([]byte(base), &stable)
	}
	for _, key := range keys {
		switch value := fields[key].(type) {
		case string, bool:
			stable[key] = value
		}
	}
	b, _ := json.Marshal(stable)
	return string(b)
}

type runnerMetadata struct {
	host, capabilities, version, storageRoot string
}

func (r runnerRecord) metadata() runnerMetadata {
	m := runnerMetadata{
		host:         runnerFields(json.RawMessage(r.HostInfoJSON), runnerHostFields),
		capabilities: runnerFields(json.RawMessage(r.CapabilitiesJSON), runnerCapabilityFields),
		storageRoot:  r.StorageRoot,
	}
	if r.AgentVersion != nil {
		m.version = *r.AgentVersion
	}
	return m
}

func (r runnerRecord) reportChanges(info runnerInfo, endpoint, now string) map[string]any {
	previous := r.metadata()
	info.HostInfo = json.RawMessage(mergeRunnerFields(previous.host, info.HostInfo, runnerHostFields))
	info.Capabilities = json.RawMessage(mergeRunnerFields(previous.capabilities, info.Capabilities, runnerCapabilityFields))
	updates := info.changes(previous)
	if endpoint != "" && (r.Endpoint == nil || *r.Endpoint != endpoint) {
		updates["endpoint"] = endpoint
	}
	if r.LastSeenAt == nil {
		updates["last_seen_at"] = now
	}
	return updates
}

// Compare the same projection on both sides, including older rows containing
// full sys.info results. Simply reading/reconnecting never rewrites those blobs.
func (info *runnerInfo) changes(previous runnerMetadata) map[string]any {
	updates := map[string]any{}
	m := previous
	// Missing, null or probe-only reports carry no stable information.
	if host := runnerFields(info.HostInfo, runnerHostFields); host != "{}" && host != previous.host {
		m.host = host
		updates["host_info_json"] = host
	}
	if caps := runnerFields(info.Capabilities, runnerCapabilityFields); caps != "{}" && caps != previous.capabilities {
		m.capabilities = caps
		updates["capabilities_json"] = caps
	}
	if info.Version != "" && info.Version != previous.version {
		m.version = info.Version
		updates["agent_version"] = info.Version
	}
	if info.StorageRoot != "" && info.StorageRoot != previous.storageRoot {
		m.storageRoot = info.StorageRoot
		updates["storage_root"] = info.StorageRoot
	}
	info.stable = m
	return updates
}

// Check authorization even on an idle connection or a failed probe. Apply the
// same predicate to writes, since the peer may be replaced while an RPC runs.
func (s *runnerSession) binding(ctx context.Context, generation int64) *gorm.DB {
	return s.boundRow(s.hub.deps.Gorm.WithContext(ctx), generation)
}

func (s *runnerSession) boundRow(db *gorm.DB, generation int64) *gorm.DB {
	q := db.Table("runtime_nodes").Where("id=? AND kind<>'local' AND token_hash=? AND connection_generation=?", s.nodeID, s.tokenHash, generation)
	if s.installation == "" {
		return q.Where("NOT EXISTS (SELECT 1 FROM node_installations i WHERE i.node_id=runtime_nodes.id)")
	}
	return q.Where(`kind='server' AND incarnation=? AND EXISTS (SELECT 1 FROM node_installations i WHERE i.node_id=runtime_nodes.id AND i.tenant_id=runtime_nodes.tenant_id AND i.node_incarnation=runtime_nodes.incarnation AND i.revoked=FALSE)`, s.installation)
}

func (s *runnerSession) checkOwner(ctx context.Context) error {
	info := s.info.Load()
	if info == nil || s.hub.current(s.nodeID, s.generation) != s {
		return errInstallationRevoked
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var matches int64
	q := s.binding(ctx, s.generation)
	if info.incarnation != "" {
		q = q.Where("incarnation=?", info.incarnation)
	}
	if err := q.Count(&matches).Error; err != nil {
		return err
	}
	if matches != 1 {
		s.close(errInstallationRevoked)
		return errInstallationRevoked
	}
	return nil
}

func (h *handler) probeRunner(ctx context.Context, s *runnerSession, incarnation string, initial bool) (*runnerInfo, error) {
	info := &runnerInfo{incarnation: incarnation}
	if err := s.call(ctx, "sys.info", map[string]any{}, info); err != nil {
		return nil, err
	}
	if s.installation != "" || !strings.HasPrefix(incarnation, "legacy:") && (incarnation != "" || supportsWorkspaceProtocol(string(info.Capabilities))) {
		var identity struct {
			Version     int    `json:"version"`
			Incarnation string `json:"incarnation"`
		}
		if err := s.call(ctx, "workspace.identity", map[string]any{}, &identity); err != nil {
			return nil, err
		}
		if identity.Version != 1 || !protocol.ValidIdentity(identity.Incarnation) || strings.HasPrefix(identity.Incarnation, "legacy:") ||
			(incarnation != "" && identity.Incarnation != incarnation) ||
			(s.installation != "" && (identity.Incarnation != s.installation || info.Kind != "server")) {
			return nil, errInstallationRevoked
		}
		info.incarnation = identity.Incarnation
	}
	if initial || info.incarnation != incarnation {
		if err := h.syncWorkspaceRevocations(ctx, s); err != nil {
			return nil, err
		}
	}
	return info, nil
}

func (h *handler) admitRunner(ctx context.Context, s *runnerSession, node runnerRecord) error {
	info, err := h.probeRunner(ctx, s, node.Incarnation, true)
	if err != nil {
		return err
	}
	// Only serialize the local claim and install. No SQL lock is held over RPC.
	h.hub.admissionMu.Lock()
	defer h.hub.admissionMu.Unlock()
	err = h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Compare with the row at claim time. The previous owner may have
		// reported changed metadata while this handshake was in flight.
		q := s.boundRow(tx, node.Generation).Where("incarnation=? AND kind=?", node.Incarnation, node.Kind).Session(&gorm.Session{})
		var current runnerRecord
		if err := q.Clauses(clause.Locking{Strength: "UPDATE"}).Select("endpoint,host_info_json,capabilities_json,agent_version,storage_root").Take(&current).Error; err != nil {
			return err
		}
		select {
		case <-s.done:
			return errInstallationRevoked
		default:
		}
		updates := info.changes(current.metadata())
		updates["connection_generation"] = s.generation
		updates["last_seen_at"] = runtimeTimeString(time.UnixMilli(s.lastSeen.Load()))
		updates["status"] = gorm.Expr("CASE WHEN status='draining' THEN status ELSE 'online' END")
		if current.Endpoint != nil {
			updates["endpoint"] = nil
		}
		if node.Kind == "runner" && (info.Kind == "computer" || info.Kind == "server") {
			updates["kind"] = info.Kind
		}
		if info.incarnation != node.Incarnation {
			updates["incarnation"] = info.incarnation
		}
		updates["updated_at"] = runtimeTimeString(h.store.now())
		result := q.UpdateColumns(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errInstallationRevoked
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.info.Store(info)
	s.ready.Store(true)
	h.hub.install(s)
	return nil
}

func (h *handler) refreshRunnerSession(ctx context.Context, s *runnerSession) error {
	if s == nil || h.hub == nil || h.deps == nil || h.deps.Gorm == nil {
		return errInstallationRevoked
	}
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	previous := s.info.Load()
	if current, err := h.hub.get(s.nodeID); current != s || err != nil || previous == nil {
		return errInstallationRevoked
	}
	var row struct {
		Incarnation string `gorm:"column:incarnation"`
	}
	err := s.binding(ctx, s.generation).Select("incarnation").Take(&row).Error
	if err != nil {
		// A failed authorization read cannot be rescued by a pong.
		return errors.Join(errInstallationRevoked, err)
	}
	if previous.incarnation != "" && previous.incarnation != row.Incarnation {
		return errInstallationRevoked
	}
	info, err := h.probeRunner(ctx, s, row.Incarnation, false)
	if err != nil {
		return err
	}
	if current, err := h.hub.get(s.nodeID); current != s || err != nil {
		return errInstallationRevoked
	}
	updates := info.changes(previous.stable)
	if info.incarnation != row.Incarnation {
		updates["incarnation"] = info.incarnation
	}
	if len(updates) > 0 {
		updates["updated_at"] = runtimeTimeString(h.store.now())
		result := s.binding(ctx, s.generation).Where("incarnation=?", row.Incarnation).UpdateColumns(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errInstallationRevoked
		}
	}
	s.info.Store(info)
	return nil
}

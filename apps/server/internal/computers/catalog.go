package computers

import (
	"context"
	"database/sql"
	"time"
)

// DirectAccessSQL applies to a computers row aliased as c, including legacy
// cards for the same device. Recheck it at dispatch for already pinned targets.
const DirectAccessSQL = `NOT EXISTS (SELECT 1 FROM direct_computer_exclusions x
 WHERE x.tenant_id=c.tenant_id AND x.space_id=c.space_id AND x.node_id=c.runtime_node_id)`

const visibleComputer = `(c.provider<>'remote_agent' OR (c.deletion_pending=FALSE AND c.runtime_node_id IS NOT NULL AND ` + DirectAccessSQL + `))`

// Only materialize the Space binding, never a host directory or a runtime.
// The deterministic id makes concurrent first reads idempotent. Existing
// attachments keep their original ids, workspace directories and Run pins.
func (s Store) DiscoverDirectComputers(ctx context.Context, tenant, space string) error {
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.DB.ExecContext(ctx, s.query(`INSERT INTO computers(id,tenant_id,space_id,name,provider,role,runtime_node_id,created_at,updated_at)
 SELECT 'direct:' || length(s.id) || ':' || s.id || ':' || n.id,s.tenant_id,s.id,n.name,'remote_agent','attached',n.id,?,?
 FROM spaces s JOIN runtime_nodes n ON n.tenant_id=s.tenant_id
 WHERE s.tenant_id=? AND s.id=? AND s.deletion_pending=FALSE AND n.kind='computer' AND n.is_shared=FALSE AND n.last_seen_at IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM direct_computer_exclusions x WHERE x.tenant_id=s.tenant_id AND x.space_id=s.id AND x.node_id=n.id)
 AND NOT EXISTS (SELECT 1 FROM computers c WHERE c.tenant_id=s.tenant_id AND c.space_id=s.id AND c.runtime_node_id=n.id AND c.provider='remote_agent')
 ON CONFLICT(id) DO NOTHING`), stamp, stamp, tenant, space)
	return err
}

// List returns public configuration only; provider credentials and settings are
// deliberately excluded even when the caller has configuration privileges. The
// Space's server computer is always listed first.
func (s Store) List(ctx context.Context, tenant, space string) ([]Computer, error) {
	rows, err := s.DB.QueryContext(ctx, s.query(computerSelect+` WHERE c.tenant_id=? AND c.space_id=? AND `+visibleComputer+`
 AND (c.provider<>'remote_agent' OR (n.kind='computer' AND n.is_shared=FALSE AND n.last_seen_at IS NOT NULL))
 ORDER BY CASE WHEN c.role='server' THEN 0 ELSE 1 END,c.created_at,c.id`), tenant, space)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Computer, 0)
	for rows.Next() {
		c, err := scanComputer(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

// SessionDefault is read-only and returns the chat's explicit choice. Nil means
// the chat follows the Space server computer; a missing chat is sql.ErrNoRows.
func (s Store) SessionDefault(ctx context.Context, tenant, space, session string) (*string, error) {
	var id sql.NullString
	err := s.DB.QueryRowContext(ctx, s.query(`SELECT d.computer_id FROM cloud_agent_sessions cs
 JOIN agents a ON a.id=cs.agent_id AND a.tenant_id=cs.tenant_id
 LEFT JOIN session_computer_defaults d ON d.session_id=cs.id AND d.tenant_id=cs.tenant_id AND d.space_id=a.space_id
 WHERE cs.tenant_id=? AND a.space_id=? AND cs.id=?`), tenant, space, session).Scan(&id)
	if err != nil {
		return nil, err
	}
	if !id.Valid {
		return nil, nil
	}
	return &id.String, nil
}

// SessionComputer resolves the computer a chat's next Run will use: its
// explicit choice, otherwise the Space server computer. explicit is false when
// the chat follows the server computer.
func (s Store) SessionComputer(ctx context.Context, tenant, space, session string) (c Computer, explicit bool, err error) {
	selected, err := s.SessionDefault(ctx, tenant, space, session)
	if err != nil {
		return Computer{}, false, err
	}
	if selected == nil {
		c, err = s.ServerComputer(ctx, tenant, space)
		return c, false, err
	}
	c, err = s.Get(ctx, tenant, space, *selected)
	return c, true, err
}

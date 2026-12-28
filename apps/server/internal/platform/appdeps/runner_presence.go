package appdeps

import (
	"context"
	"encoding/json"

	"gorm.io/gorm"
)

// RunnerPresence contains only the live values used for list and aggregate queries.
type RunnerPresence struct {
	ID         string `json:"id"`
	Generation int64  `json:"generation"`
	LastSeenAt string `json:"seen"`
}

// RunnerRows joins one request's in-memory snapshot before filtering, sorting
// or paginating. A node left 'online' by a crashed process has no live match.
func (d *Dependencies) RunnerRows(ctx context.Context) *gorm.DB {
	var live []RunnerPresence
	if d.LiveRunners != nil {
		live = d.LiveRunners()
	}
	db := d.Gorm.WithContext(ctx)
	rows := db.Table("runtime_nodes n").Where("n.kind<>'local'")
	const columns = `n.id,n.name,n.slug,n.kind,n.is_shared,n.tenant_id,n.created_by_user_id,n.created_at,n.connection_generation,`
	if len(live) == 0 {
		rows = rows.Select(columns + `CASE WHEN n.status='draining' THEN 'draining' ELSE 'offline' END AS status,n.last_seen_at`)
	} else {
		data, _ := json.Marshal(live)
		source := `(SELECT json_extract(value,'$.id') AS id,json_extract(value,'$.generation') AS generation,json_extract(value,'$.seen') AS seen FROM json_each(?))`
		if d.Dialect == "postgres" {
			source = `jsonb_to_recordset(CAST(? AS jsonb)) AS live(id text,generation bigint,seen text)`
		} else {
			source += ` AS live`
		}
		rows = rows.Joins(`LEFT JOIN `+source+` ON live.id=n.id AND live.generation=n.connection_generation`, string(data)).
			Select(columns + `CASE WHEN n.status='draining' THEN 'draining' WHEN live.id IS NULL THEN 'offline' ELSE 'online' END AS status,COALESCE(live.seen,CAST(n.last_seen_at AS TEXT)) AS last_seen_at`)
	}
	return db.Table("(?) AS rn", rows)
}

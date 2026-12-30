// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sync"
	"time"
)

// A client retries POST /acp/draft after a lost response with the same
// requestId. Within acpDraftReplayWindow the same user, agent and profile get
// the session that request already created instead of a duplicate.
const acpDraftReplayWindow = 10 * time.Minute

var acpDraftRequestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

var errACPDraftRequestID = errors.New("requestId must be 1-64 characters of A-Z, a-z, 0-9, '.', '_', ':' or '-'")

// acpDraftLocks serializes concurrent retries of one requestId in this process.
var acpDraftLocks sync.Map

func acpDraftLock(key string) func() {
	value, _ := acpDraftLocks.LoadOrStore(key, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// findACPDraft returns the session an earlier draft request created, if any.
func (h *handler) findACPDraft(ctx context.Context, tenant, user, agent, profile, requestID string) (*Session, error) {
	rows, err := h.deps.DB.QueryContext(ctx, h.deps.Rebind(`SELECT id, origin_json FROM cloud_agent_sessions WHERE tenant_id=? AND agent_id=? AND kind='acp' AND COALESCE(created_by_user_id,'')=? AND origin_json LIKE ? ORDER BY created_at DESC LIMIT 20`),
		tenant, agent, user, `%`+requestID+`%`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id, raw string
		if rows.Scan(&id, &raw) != nil {
			continue
		}
		var origin struct {
			ProfileID string `json:"acpProfileId"`
			RequestID string `json:"acpDraftRequestId"`
		}
		// LIKE is only a prefilter ('_' is a wildcard); match exactly here.
		if json.Unmarshal([]byte(raw), &origin) == nil && origin.RequestID == requestID && origin.ProfileID == profile {
			ids = append(ids, id)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		sess, err := h.store.GetSession(ctx, tenant, agent, id)
		if err != nil {
			continue
		}
		if h.store.now().Sub(sess.CreatedAt) <= acpDraftReplayWindow {
			return &sess, nil
		}
	}
	return nil, nil
}

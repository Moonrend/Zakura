// SPDX-License-Identifier: AGPL-3.0-or-later
package migrations

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"time"
)

// goRecoveryCodeCount is the size of a recovery-code set issued by the Go
// server. The legacy Node server issued 8 and never wrote recovery_codes_json.
const goRecoveryCodeCount = 10

// Earlier Go releases wrote each recovery-code set to both users.recovery_codes_json
// and user_recovery_codes, but consumed codes only from the JSON copy. Make the
// table the single store: a hash missing from a Go-managed JSON copy was used,
// a hash only in the JSON copy was lost by a failed insert, and the JSON copy
// is then emptied. Legacy Node sets (table only, JSON '[]') are left alone.
// Pending authenticator setups started before re-verification was required
// are dropped so they cannot be confirmed afterwards.
func migrateRecoveryCodes(ctx context.Context, tx *sql.Tx, bind func(string) string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rows, err := tx.QueryContext(ctx, `SELECT u.id,u.recovery_codes_json FROM users u
		WHERE u.recovery_codes_json <> '[]' OR EXISTS (SELECT 1 FROM user_recovery_codes c WHERE c.user_id=u.id AND c.used_at IS NULL)`)
	if err != nil {
		return err
	}
	stored := map[string][]string{}
	for rows.Next() {
		var userID, raw string
		if err := rows.Scan(&userID, &raw); err != nil {
			rows.Close()
			return err
		}
		var hashes []string
		_ = json.Unmarshal([]byte(raw), &hashes)
		stored[userID] = hashes
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for userID, hashes := range stored {
		type code struct {
			id   string
			used bool
		}
		existing := map[string]code{}
		codeRows, err := tx.QueryContext(ctx, bind(`SELECT id,code_hash,used_at IS NOT NULL FROM user_recovery_codes WHERE user_id=?`), userID)
		if err != nil {
			return err
		}
		for codeRows.Next() {
			var id, hash string
			var used bool
			if err := codeRows.Scan(&id, &hash, &used); err != nil {
				codeRows.Close()
				return err
			}
			existing[hash] = code{id: id, used: used}
		}
		codeRows.Close()
		if err := codeRows.Err(); err != nil {
			return err
		}
		if len(hashes) == 0 && len(existing) != goRecoveryCodeCount {
			continue
		}
		unused := map[string]bool{}
		for _, hash := range hashes {
			unused[hash] = true
			if _, ok := existing[hash]; ok {
				continue
			}
			id, err := randomID()
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, bind(`INSERT INTO user_recovery_codes(id,user_id,code_hash,created_at) VALUES(?,?,?,?)`), id, userID, hash, now); err != nil {
				return err
			}
		}
		for hash, row := range existing {
			if row.used || unused[hash] {
				continue
			}
			if _, err := tx.ExecContext(ctx, bind(`UPDATE user_recovery_codes SET used_at=? WHERE id=? AND used_at IS NULL`), now, row.id); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET recovery_codes_json='[]' WHERE recovery_codes_json <> '[]'`); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE users SET totp_pending_secret=NULL WHERE totp_pending_secret IS NOT NULL`)
	return err
}

func randomID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

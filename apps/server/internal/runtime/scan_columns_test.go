// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"testing"
	"time"
)

// Expired tool approvals must be settled as "timeout", not left pending.
func TestExpireInteractionsSettlesTimedOutApprovals(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	s := NewStore(d)
	ctx := context.Background()
	space, err := s.CreateSpace(ctx, "tenant", Space{Name: "S"})
	if err != nil {
		t.Fatal(err)
	}
	agent, _ := s.CreateAgent(ctx, "tenant", Agent{Name: "A", SpaceID: space.ID})
	sess, err := s.CreateSession(ctx, "tenant", "", agent.ID, Session{Kind: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	timeout := 1
	id, err := s.CreateApproval(ctx, "tenant", agent.ID, sess.ID, "", "", ApprovalRequest{ToolName: "shell", TimeoutSeconds: &timeout})
	if err != nil {
		t.Fatal(err)
	}
	later := s.now().Add(time.Minute)
	d.Clock = func() time.Time { return later }
	n, err := s.ExpireInteractions(ctx)
	if err != nil {
		t.Fatalf("ExpireInteractions: %v", err)
	}
	var status string
	if err := d.DB.QueryRow(`SELECT status FROM agent_tool_approvals WHERE id=?`, id).Scan(&status); err != nil || status != "timeout" || n != 1 {
		t.Fatalf("expired approval status=%q n=%d err=%v, want timeout and 1", status, n, err)
	}
}

// GORM reads the gorm key whatever the tag order, and embedded column
// structs map their own tags: the shapes scanlint used to flag scan correctly.
func TestScanTagShapesFlaggedByScanlint(t *testing.T) {
	d := testDeps(t)
	var row struct {
		Seq  int64  `json:"seq" gorm:"column:seq"`
		Text string `json:"text" gorm:"column:body"`
	}
	if err := d.Gorm.Raw(`SELECT 7 AS seq,'hi' AS body`).Scan(&row).Error; err != nil || row.Seq != 7 || row.Text != "hi" {
		t.Fatalf("json-first tags: %+v %v", row, err)
	}
	var embedded struct {
		Base      sessionColumns `gorm:"embedded"`
		MatchType string         `gorm:"column:match_type"`
	}
	if err := d.Gorm.Raw(`SELECT 's1' AS id,'a1' AS agent_id,'T' AS title,'title' AS match_type`).Scan(&embedded).Error; err != nil || embedded.Base.ID != "s1" || embedded.Base.AgentID != "a1" || embedded.MatchType != "title" {
		t.Fatalf("embedded columns: %+v %v", embedded, err)
	}
}

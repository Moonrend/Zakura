// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
)

// Each link stores only its own input and output. Following the parent IDs
// reconstructs the exact branch even when two requests share a transcript.
type gatewayResponseTurn struct {
	Parent string `json:"parent,omitempty"`
	Items  []any  `json:"items"`
}

func responseInputItems(input any) []any {
	if text, ok := input.(string); ok {
		return []any{map[string]any{"role": "user", "content": text}}
	}
	return gwSlice(input)
}

func (h *handler) saveGatewayResponse(ctx context.Context, c *gatewayCapture, body, response map[string]any) error {
	id := gwStr(response["id"])
	if id == "" || gwStr(response["object"]) != "response" {
		return errors.New("invalid upstream response")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.admitted:
	}
	if c.session == "" {
		return errors.New("could not persist response context")
	}
	turn := gatewayResponseTurn{Parent: gwStr(body["previous_response_id"]), Items: append(slices.Clone(responseInputItems(body["input"])), gwSlice(response["output"])...)}
	snapshot, err := json.Marshal(turn)
	if err != nil {
		return err
	}
	return h.deps.Gorm.WithContext(ctx).Exec(`INSERT INTO gateway_response_links(session_id,response_id,turn_json) VALUES(?,?,?)`, c.session, id, string(snapshot)).Error
}

func (h *handler) resumeGatewayResponse(ctx context.Context, p httpx.Principal, body map[string]any) (map[string]any, error) {
	id := gwStr(body["previous_response_id"])
	if id == "" || p.APIKeyID == "" {
		return nil, ErrNotFound
	}
	var turns [][]any
	size := len(rawJSON(body))
	for id != "" {
		var row struct {
			TurnJSON string `gorm:"column:turn_json"`
		}
		err := h.deps.Gorm.WithContext(ctx).Table("gateway_response_links l").Select("l.turn_json").Joins("JOIN gateway_sessions s ON s.id=l.session_id").Where("l.response_id=? AND s.tenant_id=? AND s.space_id=? AND s.scope_key=? AND l.turn_json IS NOT NULL", id, p.TenantID, p.SpaceID, p.APIKeyID).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		size += len(row.TurnJSON)
		if size > 8<<20 || len(turns) >= 1024 {
			return nil, gatewayParameterError("previous_response_id (context limit exceeded)")
		}
		var turn gatewayResponseTurn
		dec := json.NewDecoder(strings.NewReader(row.TurnJSON))
		dec.UseNumber()
		if err = dec.Decode(&turn); err != nil {
			return nil, err
		}
		turns = append(turns, turn.Items)
		id = turn.Parent
	}
	items := []any{}
	for _, turn := range slices.Backward(turns) {
		items = append(items, turn...)
	}
	expanded := map[string]any{}
	for k, v := range body {
		if k != "previous_response_id" {
			expanded[k] = v
		}
	}
	expanded["input"] = append(items, responseInputItems(body["input"])...)
	return expanded, nil
}

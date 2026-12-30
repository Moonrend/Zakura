// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
)

// mcpACPBroker answers upstream input requests for a Zakura tool call made
// by an ACP agent through Zakura's MCP gateway. The question is shown in that
// ACP conversation (never relayed to the adapter's MCP client) and answered
// through the same /mcp/elicitations endpoint for the ACP session.
type mcpACPBroker struct {
	h *handler
	c acpMCPCaller
}

func (b *mcpACPBroker) closed() bool {
	rt := b.c.rt
	return rt == nil || rt.manager == nil || rt.isClosed()
}

func (b *mcpACPBroker) elicitModes(context.Context) (bool, bool) {
	if b.closed() {
		return false, false
	}
	return true, true
}

func (b *mcpACPBroker) elicit(ctx context.Context, inst mcpInstance, req mcpElicitation) (json.RawMessage, error) {
	if b.closed() {
		return nil, errMCPElicitationClosed
	}
	rt := b.c.rt
	rt.mu.Lock()
	run, turnDone := rt.currentRunID, rt.turnDone
	rt.mu.Unlock()
	target := mcpSessionTarget{tenant: b.c.TenantID, agent: b.c.AgentID, session: b.c.SessionID, check: b.c.checkActor}
	if run != "" {
		target.run = &run
	}
	// Fail closed when the runtime or the current turn ends.
	closed := make(chan struct{})
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-rt.done:
		case <-turnDone: // nil outside a turn: never ready
		case <-stop:
			return
		}
		close(closed)
	}()
	target.closed = closed
	return b.h.mcpSessionElicit(ctx, target, inst, req)
}

// ACP tool calls cannot be mapped to the adapter's toolCallId here, so task
// progress is not shown for them.
func (b *mcpACPBroker) progress(context.Context, string) {}

func (b *mcpACPBroker) log(context.Context, mcpInstance, string, string, json.RawMessage) {}

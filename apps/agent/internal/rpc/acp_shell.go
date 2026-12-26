// SPDX-License-Identifier: AGPL-3.0-or-later
package rpc

import (
	"context"
	"encoding/hex"
	"log/slog"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/internal/docker"
	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
)

// A shell belongs to one hub connection. A replacement connection cannot
// adopt it. Remember only confirmed creates, never discover targets by label.
func (h *Handler) rememberACPShell(c docker.ContainerInfo, binding *protocol.Binding) {
	if !c.ACPShellHealthy || c.Labels["zakura.purpose"] != "acp-adapter" {
		return
	}
	if id, err := hex.DecodeString(c.DockerID); err != nil || len(id) != 32 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.acpShells == nil {
		h.acpShells = make(map[string]*protocol.Binding)
	}
	h.acpShells[c.DockerID] = binding
}
func (h *Handler) forgetACPShell(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.acpShells, id)
}

// Called after the old connection's workers have stopped registering streams.
func (h *Handler) CloseACPShells() {
	h.mu.Lock()
	shells := h.acpShells
	h.acpShells = nil
	h.mu.Unlock()
	if len(shells) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for id, binding := range shells {
		var err error
		if binding != nil {
			err = h.cleanupWorkspaceContainer(ctx, *binding, id)
		} else {
			err = docker.Stop(ctx, id, true)
		}
		if err != nil {
			slog.Warn("disconnected ACP container cleanup unconfirmed", "container", id)
		}
	}
}

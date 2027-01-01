// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"errors"
	"time"
)

// Retry only this ticket's container. A timed-out create can arrive after
// the first empty list, so repeat observation even if the first check succeeds.
func (h *handler) cleanupACPLoginContainer(ctx context.Context, target *acpLoginTarget, name string, createKnown bool) error {
	if ctx.Err() != nil {
		// The next login is waiting for this bridge to release its drain.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
	}
	err := h.finalizeACPLoginContainer(ctx, target, name)
	if err == nil && createKnown {
		return nil
	}
	go func() {
		for _, delay := range []time.Duration{2 * time.Second, 8 * time.Second, 30 * time.Second} {
			select {
			case <-h.deps.RunContext().Done():
				return
			case <-time.After(delay):
			}
			if h.finalizeACPLoginContainer(h.deps.RunContext(), target, name) == nil && createKnown {
				return
			}
		}
	}()
	return errACPCleanupUnconfirmed
}

// finalizeACPLoginContainer observes exact ownership both before and after
// removal. A transport timeout is not proof the remote login process stopped.
// Callers must skip publication whenever this returns an error.
func (h *handler) finalizeACPLoginContainer(ctx context.Context, target *acpLoginTarget, name string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if target.exec != nil && target.exec.workspace != nil {
		op := workspaceCreateOperation{OperationID: name, TenantID: target.exec.computer.TenantID, SpaceID: target.exec.spaceID, ComputerID: target.exec.computer.ID, Name: name, target: &target.exec.workspace.Target}
		params := op.wire()
		delete(params, "id")
		params["operationId"], params["name"], params["purpose"] = name, name, "acp-login"
		var receipt struct {
			State     string
			Container *acpSidecarContainer
		}
		if err := target.runner.call(ctx, "docker.create.status", params, &receipt); err != nil {
			return err
		}
		if receipt.State != "committed" || receipt.Container == nil || receipt.Container.DockerID == "" {
			return errors.New("login creation is still unconfirmed")
		}
		return cleanupWorkspaceContainer(ctx, target.runner, h.executionRemote(target.runner, target.exec), receipt.Container.DockerID)
	}
	expected := acpLoginLabels(target.ticket, name)
	owned := func(c acpSidecarContainer) bool {
		if c.DockerID == "" {
			return false
		}
		for key, value := range expected {
			if c.Labels[key] != value {
				return false
			}
		}
		return true
	}
	var before []acpSidecarContainer
	if err := target.runner.call(ctx, "docker.list", map[string]any{"label": "zakura.login=" + name}, &before); err != nil {
		return err
	}
	for _, container := range before {
		if owned(container) {
			if err := target.runner.call(ctx, "docker.stop", map[string]any{"id": container.DockerID, "remove": true}, nil); err != nil {
				return err
			}
		}
	}
	var after []acpSidecarContainer
	if err := target.runner.call(ctx, "docker.list", map[string]any{"label": "zakura.login=" + name}, &after); err != nil {
		return err
	}
	for _, container := range after {
		if owned(container) {
			return errors.New("login container removal is not confirmed")
		}
	}
	return nil
}

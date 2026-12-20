package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
)

// computerContainerExec routes commands into the pinned computer's own
// container. There is no per-call restricted mode yet: CheckTarget refuses
// restricted requests before this runs, and a sandbox request here is a
// downgrade attempt that must fail closed.
func (h *handler) computerContainerExec(ctx context.Context, exec *resolvedExecution, mode string, executionTimeoutMS int64, command string, args ...string) (map[string]any, error) {
	if mode == "sandbox" {
		return nil, errors.New("restricted execution is unavailable on this computer; refusing downgrade")
	}
	if exec.computer.Provider == computers.E2B {
		return h.e2bComputerExec(ctx, exec, executionTimeoutMS, command, args...)
	}
	if exec.computer.Provider == computers.SSH || exec.computer.Provider == computers.Railway {
		return h.computerSSHExec(ctx, exec, executionTimeoutMS, command, args...)
	}
	if exec.computer.Provider == computers.RemoteAgent {
		return h.remoteAgentComputerExec(ctx, exec, executionTimeoutMS, command, args...)
	}
	if exec.containerID == "" || exec.nodeID == "" {
		return nil, errors.New("computer runtime has no verified container")
	}
	session, err := h.hub.get(exec.nodeID)
	if err != nil {
		return nil, err
	}
	call := func(ctx context.Context, method string, params map[string]any, out any) error {
		return session.call(ctx, method, params, out)
	}
	if exec.workspace != nil {
		remote, err := h.remotePinnedWorkspace(ctx, exec)
		if err != nil {
			return nil, err
		}
		call = remote.call
	}
	argv := append([]string{command}, args...)
	timeoutMS := executionTimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = 30_000
	}
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline).Milliseconds(); remaining > 0 {
			if executionTimeoutMS <= 0 || remaining < timeoutMS {
				timeoutMS = remaining
			}
		} else {
			return nil, context.DeadlineExceeded
		}
	}
	if executionTimeoutMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
		defer cancel()
	}
	result := map[string]any{}
	// docker.exec is synchronous on the runner and bounded by the RPC context.
	err = call(ctx, "docker.exec", map[string]any{
		"id": exec.containerID, "command": argv, "workingDir": "/workspace", "timeoutMs": timeoutMS,
	}, &result)
	if err != nil && result == nil {
		return nil, err
	}
	executionErr := err
	// A dedicated computer container isolates the workspace but does not apply
	// the restricted sandbox policy.
	result["executionMode"] = "workspace-container"
	result["isolated"] = true
	result["restrictedPolicyApplied"] = false
	if executionErr != nil {
		return result, executionErr
	}
	if code, ok := result["exitCode"].(float64); ok && code != 0 {
		return result, fmt.Errorf("command exited %d: %v", int(code), result["stderr"])
	}
	return result, nil
}

func (h *handler) remoteAgentComputerExec(ctx context.Context, exec *resolvedExecution, executionTimeoutMS int64, command string, args ...string) (map[string]any, error) {
	if strings.TrimSpace(exec.nodeID) == "" || strings.TrimSpace(exec.hostRoot) == "" {
		return nil, errors.New("computer runtime has no verified workspace")
	}
	if err := h.authorizeContextLocalNode(ctx, exec.computer.TenantID, exec.nodeID); err != nil {
		return nil, err
	}
	var owned int
	if err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT 1 FROM runtime_nodes WHERE id=? AND tenant_id=? AND is_shared=FALSE AND kind<>'local'`), exec.nodeID, exec.computer.TenantID).Scan(&owned); err != nil {
		return nil, errors.New("runtime node is unavailable for host computer execution")
	}
	session, err := h.hub.get(exec.nodeID)
	if err != nil {
		return nil, err
	}
	argv := append([]string{command}, args...)
	timeoutMS := executionTimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = 30_000
	}
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline).Milliseconds(); remaining > 0 {
			if executionTimeoutMS <= 0 || remaining < timeoutMS {
				timeoutMS = remaining
			}
		} else {
			return nil, context.DeadlineExceeded
		}
	}
	if executionTimeoutMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
		defer cancel()
	}
	result := map[string]any{}
	err = session.call(ctx, "host.exec", map[string]any{
		"command":       argv,
		"workingDir":    exec.hostRoot,
		"timeoutMs":     timeoutMS,
		"executionMode": "host",
	}, &result)
	if err != nil && result == nil {
		return nil, err
	}
	executionErr := err
	if result["executionMode"] == "sandbox" {
		return nil, errors.New("runtime node enforced sandbox policy on host computer")
	}
	result["executionMode"] = "host"
	result["isolated"] = false
	result["restrictedPolicyApplied"] = false
	if executionErr != nil {
		return result, executionErr
	}
	if code, ok := result["exitCode"].(float64); ok && code != 0 {
		return result, fmt.Errorf("command exited %d: %v", int(code), result["stderr"])
	}
	return result, nil
}

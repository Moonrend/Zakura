// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// Tasks extension (io.modelcontextprotocol/tasks, SEP-2663) as a requester.
// https://github.com/modelcontextprotocol/ext-tasks (schema 2026-07-28)

const (
	mcpTasksExtension       = "io.modelcontextprotocol/tasks"
	mcpTaskDefaultDeadline  = 30 * time.Minute
	mcpTaskMinPoll          = 200 * time.Millisecond
	mcpTaskMaxPoll          = 30 * time.Second
	mcpTaskInitialBackoff   = 500 * time.Millisecond
	mcpTaskMaxBackoff       = 10 * time.Second
	mcpTaskPollersPerRun    = 4
	mcpTaskCancelGrace      = 5 * time.Second
	mcpTaskMaxStatusChanges = 10000
)

type mcpTaskState struct {
	TaskID         string                     `json:"taskId"`
	Status         string                     `json:"status"`
	StatusMessage  string                     `json:"statusMessage"`
	PollIntervalMs *int64                     `json:"pollIntervalMs"`
	InputRequests  map[string]json.RawMessage `json:"inputRequests"`
	Result         json.RawMessage            `json:"result"`
	Error          *mcpRPCError               `json:"error"`
}

// Polling concurrency is bounded per run so one run cannot fan out without
// limit; callers outside a run share a slot pool per instance.
var mcpTaskSlots = struct {
	sync.Mutex
	m map[string]*mcpTaskSlot
}{m: map[string]*mcpTaskSlot{}}

type mcpTaskSlot struct {
	ch   chan struct{}
	refs int
}

func mcpAcquireTaskSlot(ctx context.Context, key string) (func(), error) {
	mcpTaskSlots.Lock()
	slot := mcpTaskSlots.m[key]
	if slot == nil {
		slot = &mcpTaskSlot{ch: make(chan struct{}, mcpTaskPollersPerRun)}
		mcpTaskSlots.m[key] = slot
	}
	slot.refs++
	mcpTaskSlots.Unlock()
	release := func() {
		mcpTaskSlots.Lock()
		slot.refs--
		if slot.refs == 0 {
			delete(mcpTaskSlots.m, key)
		}
		mcpTaskSlots.Unlock()
	}
	select {
	case slot.ch <- struct{}{}:
		return func() { <-slot.ch; release() }, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}

func mcpTaskPollDelay(hint *int64, backoff time.Duration) time.Duration {
	if hint != nil && *hint > 0 {
		d := time.Duration(*hint) * time.Millisecond
		if d < mcpTaskMinPoll {
			d = mcpTaskMinPoll
		}
		if d > mcpTaskMaxPoll {
			d = mcpTaskMaxPoll
		}
		return d
	}
	return backoff
}

// mcpAwaitTask follows a CreateTaskResult to its terminal state: it polls
// tasks/get (server hint first, else exponential backoff), answers
// input_required through the same input path as MRTR, and cancels the task
// when the caller's context ends.
func (h *handler) mcpAwaitTask(ctx context.Context, inst mcpInstance, broker mcpInputBroker, created json.RawMessage) (json.RawMessage, error) {
	var task mcpTaskState
	if json.Unmarshal(created, &task) != nil || task.TaskID == "" || len(task.TaskID) > 512 {
		return nil, mcpCoded(mcpCodeInputInvalid, "task result has no taskId")
	}
	slotKey := "inst:" + inst.ID
	if run, _ := ctx.Value(computerRunKey{}).(string); run != "" {
		slotKey = "run:" + run
	}
	release, err := mcpAcquireTaskSlot(ctx, slotKey)
	if err != nil {
		return nil, err
	}
	defer release()
	parent := ctx
	deadline := time.Now().Add(mcpTaskDefaultDeadline)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	cancelTask := func() {
		cctx, ccancel := context.WithTimeout(context.WithoutCancel(parent), mcpTaskCancelGrace)
		defer ccancel()
		_, _ = h.mcpRPCAuthed(cctx, inst, "tasks/cancel", map[string]any{"taskId": task.TaskID})
	}
	backoff := mcpTaskInitialBackoff
	lastMessage := ""
	inputRounds := 0
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for step := 0; step < mcpTaskMaxStatusChanges; step++ {
		if task.StatusMessage != "" && task.StatusMessage != lastMessage && broker != nil {
			lastMessage = task.StatusMessage
			broker.progress(ctx, task.StatusMessage)
		}
		switch task.Status {
		case "completed":
			if len(task.Result) == 0 || task.Result[0] != '{' {
				return nil, mcpCoded(mcpCodeInputInvalid, "completed task has no result")
			}
			return task.Result, nil
		case "failed":
			message := "task failed"
			if task.Error != nil && task.Error.Message != "" {
				message = boundedMCPErrorDetail([]byte(task.Error.Message))
			}
			return nil, mcpCoded(mcpCodeTaskFailed, message)
		case "cancelled":
			return nil, mcpCoded(mcpCodeTaskCancelled, "the MCP server cancelled the task")
		case "input_required":
			if inputRounds++; inputRounds > mcpMaxInputRounds {
				cancelTask()
				return nil, mcpCoded(mcpCodeInputRoundLimit, fmt.Sprintf("the task still needed input after %d rounds", mcpMaxInputRounds))
			}
			responses, err := h.mcpFulfilInput(ctx, inst, broker, task.InputRequests)
			if err != nil {
				cancelTask()
				return nil, mcpTaskContextError(parent, ctx, err)
			}
			if _, err := h.mcpRPCAuthed(ctx, inst, "tasks/update", map[string]any{"taskId": task.TaskID, "inputResponses": responses}); err != nil {
				cancelTask()
				return nil, mcpTaskContextError(parent, ctx, err)
			}
			backoff = mcpTaskInitialBackoff
		case "working":
		default:
			cancelTask()
			return nil, mcpCoded(mcpCodeInputInvalid, fmt.Sprintf("unknown task status %q", task.Status))
		}
		timer.Reset(mcpTaskPollDelay(task.PollIntervalMs, backoff))
		select {
		case <-ctx.Done():
			cancelTask()
			return nil, mcpTaskContextError(parent, ctx, ctx.Err())
		case <-timer.C:
		}
		if backoff = backoff * 3 / 2; backoff > mcpTaskMaxBackoff {
			backoff = mcpTaskMaxBackoff
		}
		raw, err := h.mcpRPCAuthed(ctx, inst, "tasks/get", map[string]any{"taskId": task.TaskID})
		if err != nil {
			cancelTask()
			return nil, mcpTaskContextError(parent, ctx, err)
		}
		previous := task.TaskID
		task = mcpTaskState{}
		if json.Unmarshal(raw, &task) != nil {
			cancelTask()
			return nil, mcpCoded(mcpCodeInputInvalid, "malformed tasks/get result")
		}
		task.TaskID = previous
	}
	cancelTask()
	return nil, mcpCoded(mcpCodeTaskTimeout, "the task did not finish")
}

// The caller's own cancellation stays a context error; our deadline is coded.
func mcpTaskContextError(parent, ctx context.Context, err error) error {
	if parent.Err() == context.Canceled {
		return parent.Err()
	}
	if ctx.Err() == context.DeadlineExceeded {
		return &mcpCodedError{Code: mcpCodeTaskTimeout, Message: "the MCP task did not finish before the tool deadline", Err: err}
	}
	return err
}

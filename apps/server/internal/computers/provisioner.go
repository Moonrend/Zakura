package computers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrProviderUnavailable = errors.New("computer provider adapter is unavailable")
var ErrCreationUncertain = errors.New("computer creation outcome is uncertain; reconciliation is required")
var ErrReplaceUnavailable = errors.New("this provider cannot verify the instance is gone; replacement is manual")

// CreationResult carries the observed provider instance identity plus optional
// provider-issued access material. AccessTokenEnc is a sealed computer-v1
// envelope bound to the computer identity as AAD; CompleteCreation persists it
// verbatim and never sees plaintext. Empty when the provider issues none.
type CreationResult struct {
	ExternalID     string
	RootPath       string
	AccessTokenEnc string
}

// CreationProvider is a control-plane interface, never exposed to execution tools.
// Create must tag the instance with CreateOperationID. Find must only observe
// that operation in the exact computer/account scope; it MUST NOT create, retry,
// or search another account. Empty ID means not yet observed, not safe to retry.
// Implementations load credentials using r's persisted tenant/computer identity.
type CreationProvider interface {
	Create(context.Context, Runtime) (CreationResult, error)
	Find(context.Context, Runtime) (CreationResult, error)
}

// Provisioner coordinates durable approval with provider effects. Only the CAS
// winner calls Create. A crash after approval leaves Creating for observation,
// not another Create. Authorization and explicit confirmation belong to callers.
type Provisioner struct {
	Store     Store
	Providers map[Provider]CreationProvider
	Now       func() time.Time
}

func (p Provisioner) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p Provisioner) adapter(ctx context.Context, t Target) (Runtime, CreationProvider, error) {
	r, err := p.Store.GetRuntime(ctx, t)
	if err != nil {
		return r, nil, err
	}
	var provider Provider
	err = p.Store.DB.QueryRowContext(ctx, p.Store.query(`SELECT provider FROM computers WHERE tenant_id=? AND space_id=? AND id=?`), r.TenantID, r.SpaceID, r.ComputerID).Scan(&provider)
	if err != nil {
		return r, nil, err
	}
	adapter := p.Providers[provider]
	if adapter == nil {
		return r, nil, ErrProviderUnavailable
	}
	return r, adapter, nil
}

func (p Provisioner) ApproveAndCreate(ctx context.Context, t Target, operation, actor string) (Runtime, error) {
	r, adapter, err := p.adapter(ctx, t)
	if err != nil {
		return r, err
	}
	if r.CreateOperationID != operation {
		return r, ErrTransitionConflict
	}
	if r.State != PendingApproval {
		return p.approvedOutcome(r)
	}
	if err = p.Store.ApproveCreation(ctx, t, operation, actor, p.now()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Another tab or request won the approval. Report its outcome instead
			// of a conflict; this caller never reaches Create.
			current, readErr := p.Store.GetRuntime(ctx, t)
			if readErr != nil || current.State == PendingApproval || current.CreateOperationID != operation {
				return r, ErrTransitionConflict
			}
			return p.approvedOutcome(current)
		}
		return r, err
	}
	r.State = Creating
	result, createErr := adapter.Create(ctx, r)
	// A disconnected client must not prevent persisting an observed instance.
	// Bound this detached DB-only work; no extra provider calls are made here.
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if createErr != nil || strings.TrimSpace(result.ExternalID) == "" {
		err = p.Store.Transition(persist, t, Creating, Unknown, p.now().UTC().Format(time.RFC3339Nano))
		if err != nil {
			return r, errors.Join(ErrCreationUncertain, err)
		}
		r.State = Unknown
		// Provider errors may contain credentials or signed URLs. Never surface them.
		return r, ErrCreationUncertain
	}
	completed, err := p.completeObserved(persist, t, operation, result)
	if err != nil {
		return r, fmt.Errorf("record provider instance (reconcile before retry): %w", err)
	}
	return completed, nil
}

// completeObserved records an observed instance. Losing the race to a
// reconciler that recorded the very same instance is success; a different
// provider ID is never accepted.
func (p Provisioner) completeObserved(ctx context.Context, t Target, operation string, result CreationResult) (Runtime, error) {
	err := p.Store.CompleteCreation(ctx, t, operation, result, p.now())
	if errors.Is(err, ErrTransitionConflict) {
		current, readErr := p.Store.GetRuntime(ctx, t)
		if readErr == nil && current.State == Ready && current.ExternalID == result.ExternalID {
			return current, nil
		}
	}
	if err != nil {
		return Runtime{}, err
	}
	return p.Store.GetRuntime(ctx, t)
}

// approvedOutcome answers a repeated approval of an operation that is no
// longer pending. It never calls Create: a ready instance is returned as is, an
// in-flight creation reports ErrCreationInProgress, an uncertain one
// ErrCreationUncertain and an ended one ErrRuntimeEnded.
func (p Provisioner) approvedOutcome(r Runtime) (Runtime, error) {
	switch r.State {
	case Ready, Disconnected, Stopping:
		return r, nil
	case Creating:
		// Usually another request's Create is still running. A Creating left by
		// a crash is settled by ReconcileCreation, not by repeating approval.
		return r, ErrCreationInProgress
	case Unknown:
		// Approval is never a reconciliation: the caller verifies explicitly.
		return r, ErrCreationUncertain
	case Expired, Destroyed, Failed:
		return r, ErrRuntimeEnded
	}
	return r, ErrTransitionConflict
}

// ReconcileCreation is safe after restarts and ambiguous network failures. It
// deliberately never calls Create, even when Find reports no matching instance.
func (p Provisioner) ReconcileCreation(ctx context.Context, t Target) (Runtime, error) {
	r, adapter, err := p.adapter(ctx, t)
	if err != nil {
		return r, err
	}
	switch r.State {
	case Ready:
		return r, nil
	case Disconnected, Stopping:
		// Creation already settled; the instance lifecycle has moved on.
		if r.ExternalID != "" {
			return r, nil
		}
	case PendingApproval:
		return r, ErrApprovalRequired
	case Expired, Destroyed, Failed:
		return r, ErrRuntimeEnded
	}
	if (r.State != Creating && r.State != Unknown) || r.ExternalID != "" {
		return r, ErrTransitionConflict
	}
	// Verify persisted approval before any provider read/credential access.
	var approved int
	err = p.Store.DB.QueryRowContext(ctx, p.Store.query(`SELECT 1 FROM computer_creation_approvals WHERE runtime_id=? AND create_operation_id=?`), r.ID, r.CreateOperationID).Scan(&approved)
	if err != nil {
		return r, ErrApprovalRequired
	}
	result, err := adapter.Find(ctx, r)
	if err != nil || strings.TrimSpace(result.ExternalID) == "" {
		return r, ErrCreationUncertain
	}
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// Another reconciler may have completed the same observation. Accept only
	// that exact instance; never treat a different provider ID as success.
	current, err := p.completeObserved(persist, t, r.CreateOperationID, result)
	if err != nil {
		return r, err
	}
	return current, nil
}

// PrepareReplacement resolves a terminal (unknown, failed, expired or destroyed) runtime and, only
// for providers whose Find can definitively report the instance is gone, reserves
// a fresh pending runtime so the active slot is freed. An instance Find still
// observes is completed in place instead, so a live container is never
// duplicated. Cloud providers cannot verify absence without dialing the remote
// side and return ErrReplaceUnavailable with the runtime untouched. It never
// calls Create; the returned runtime still requires the normal approve flow.
func (p Provisioner) PrepareReplacement(ctx context.Context, t Target, actor string) (Runtime, error) {
	r, adapter, err := p.adapter(ctx, t)
	if err != nil {
		return r, err
	}
	switch r.State {
	case Unknown:
	case Failed, Expired, Destroyed:
		// Another tab may already have replaced this runtime: return that one
		// instead of reporting a conflict.
		if active, readErr := p.Store.ActiveRuntime(ctx, r.TenantID, r.SpaceID, r.ComputerID, r.SessionScope); readErr == nil && active.ID != r.ID {
			return active, nil
		}
		if r.State != Failed {
			// A deliberate end: the instance was destroyed or its removal is a
			// durable cleanup intent, so nothing is uncertain and no provider is
			// read. The fresh runtime still needs the normal approval.
			return p.Store.ReserveReplacementRuntime(ctx, r.TenantID, r.SpaceID, r.ComputerID, r.SessionScope, p.now())
		}
	default:
		return r, ErrTransitionConflict
	}
	var provider Provider
	err = p.Store.DB.QueryRowContext(ctx, p.Store.query(`SELECT provider FROM computers WHERE tenant_id=? AND space_id=? AND id=?`), r.TenantID, r.SpaceID, r.ComputerID).Scan(&provider)
	if err != nil {
		return r, err
	}
	if provider != Server && provider != Temporary {
		return r, ErrReplaceUnavailable
	}
	result, findErr := adapter.Find(ctx, r)
	if findErr != nil {
		return r, ErrCreationUncertain
	}
	if strings.TrimSpace(result.ExternalID) != "" {
		persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err = p.Store.CompleteCreation(persist, t, r.CreateOperationID, result, p.now()); err != nil {
			if errors.Is(err, ErrTransitionConflict) {
				current, readErr := p.Store.GetRuntime(persist, t)
				if readErr == nil && current.State == Ready && current.ExternalID == result.ExternalID {
					return current, nil
				}
			}
			return r, err
		}
		return p.Store.GetRuntime(persist, t)
	}
	replacement, err := p.Store.ReserveReplacementRuntime(ctx, r.TenantID, r.SpaceID, r.ComputerID, r.SessionScope, p.now())
	if err != nil {
		return r, err
	}
	return replacement, nil
}

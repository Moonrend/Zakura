package computers

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// Two tabs approving the same creation: the second sees the first one's
// outcome instead of "computer runtime state changed or target does not exist",
// and the provider is called exactly once.
func TestRepeatedApprovalReportsTheFirstOutcome(t *testing.T) {
	stub := &creationStub{create: func(context.Context, Runtime) (CreationResult, error) {
		return CreationResult{ExternalID: "vm1"}, nil
	}}
	p, r, target := provisionFixture(t, stub)
	ctx := context.Background()
	if _, err := p.ApproveAndCreate(ctx, target, r.CreateOperationID, "admin"); err != nil {
		t.Fatal(err)
	}
	again, err := p.ApproveAndCreate(ctx, target, r.CreateOperationID, "admin")
	if err != nil || again.State != Ready || again.ExternalID != "vm1" {
		t.Fatalf("second approval: %+v %v", again, err)
	}
	if stub.creates.Load() != 1 || stub.finds.Load() != 0 {
		t.Fatalf("creates=%d finds=%d", stub.creates.Load(), stub.finds.Load())
	}
}

// A creation whose response was lost stays uncertain. Approving it again is
// coded computer_creation_uncertain and still never creates or reads.
func TestRepeatedApprovalAfterUncertainCreationIsCoded(t *testing.T) {
	stub := &creationStub{create: func(context.Context, Runtime) (CreationResult, error) {
		return CreationResult{}, errors.New("timeout")
	}}
	p, r, target := provisionFixture(t, stub)
	ctx := context.Background()
	if _, err := p.ApproveAndCreate(ctx, target, r.CreateOperationID, "admin"); ErrorCode(err) != CodeCreationUncertain {
		t.Fatalf("first approval: %v", err)
	}
	current, err := p.ApproveAndCreate(ctx, target, r.CreateOperationID, "admin")
	if ErrorCode(err) != CodeCreationUncertain || current.State != Unknown {
		t.Fatalf("second approval: %+v %v", current, err)
	}
	if stub.creates.Load() != 1 || stub.finds.Load() != 0 {
		t.Fatalf("creates=%d finds=%d", stub.creates.Load(), stub.finds.Load())
	}
}

// Expired and destroyed runtimes (deadline reclamation of temporary and E2B
// computers) used to be refused by replace with ErrTransitionConflict, leaving
// the chat stuck on "computer runtime ended". They are deliberate ends, so a
// fresh pending runtime is reserved without reading the provider, and a second
// tab replacing the same runtime gets that same fresh runtime.
func TestPrepareReplacementAfterRuntimeEnded(t *testing.T) {
	for _, provider := range []Provider{E2B, Temporary} {
		for _, state := range []State{Expired, Destroyed} {
			t.Run(fmt.Sprintf("%s-%s", provider, state), func(t *testing.T) {
				stub := &creationStub{}
				p, store, r, target := replacementFixture(t, provider, stub, state)
				fresh, err := p.PrepareReplacement(context.Background(), target, "admin")
				if err != nil || fresh.State != PendingApproval || fresh.ID == r.ID {
					t.Fatalf("replacement: %+v %v", fresh, err)
				}
				again, err := p.PrepareReplacement(context.Background(), target, "admin")
				if err != nil || again.ID != fresh.ID {
					t.Fatalf("second tab: %+v %v", again, err)
				}
				if stub.finds.Load() != 0 || stub.creates.Load() != 0 {
					t.Fatal("provider contacted for a deliberately ended runtime")
				}
				var prior string
				if err := store.DB.QueryRow(`SELECT state FROM computer_runtimes WHERE id='rt'`).Scan(&prior); err != nil || prior != string(state) {
					t.Fatalf("ended runtime rewritten: %q %v", prior, err)
				}
			})
		}
	}
}

func TestReconcileEndedRuntimeIsCoded(t *testing.T) {
	p, _, _, target := replacementFixture(t, E2B, &creationStub{}, Expired)
	if _, err := p.ReconcileCreation(context.Background(), target); ErrorCode(err) != CodeRuntimeEnded {
		t.Fatalf("reconcile ended: %v", err)
	}
}

// Deleting a computer reports exactly the chats whose selection fell back, so
// they can be told, and clears their selection in the same transaction.
func TestDeleteReleasingSelections(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.SetSessionDefault(ctx, "tenant", "space", "chat-space", "computer-space"); err != nil {
		t.Fatal(err)
	}
	released, err := s.DeleteReleasingSelections(ctx, "tenant", "space", "computer-space")
	if err != nil || len(released) != 1 || released[0] != "chat-space" {
		t.Fatalf("released: %v %v", released, err)
	}
	selected, err := s.SessionDefault(ctx, "tenant", "space", "chat-space")
	if err != nil || selected != nil {
		t.Fatalf("selection not cleared: %v %v", selected, err)
	}
}

func TestErrorCodes(t *testing.T) {
	for err, code := range map[error]string{
		ErrOwnerDeleting:       CodeDeleting,
		ErrProviderUnavailable: CodeUnavailable,
		ErrApprovalRequired:    CodePendingApproval,
		ErrCreationInProgress:  CodeCreating,
		errors.Join(ErrCreationUncertain, ErrTransitionConflict): CodeCreationUncertain,
		fmt.Errorf("x: %w", ErrRuntimeEnded):                     CodeRuntimeEnded,
		ErrReplaceUnavailable:                                    CodeReplaceManual,
		ErrComputerInUse:                                         CodeInUse,
		ErrServerComputerManaged:                                 CodeServerManaged,
		ErrTransitionConflict:                                    CodeStateChanged,
		errors.New("other"):                                      "",
	} {
		if got := ErrorCode(err); got != code {
			t.Errorf("%v: %q, want %q", err, got, code)
		}
	}
}

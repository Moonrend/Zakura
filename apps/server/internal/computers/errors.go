package computers

import "errors"

// ErrCreationInProgress reports that an approved creation is still running in
// another request. Repeating the approval is safe and never creates again.
var ErrCreationInProgress = errors.New("computer creation is still in progress")

// Stable machine-readable error codes. Clients map these to their own wording;
// the English error text is diagnostic only and may change.
const (
	CodeDeleted           = "computer_deleted"
	CodeDeleting          = "computer_deleting"
	CodeUnavailable       = "computer_unavailable"
	CodePendingApproval   = "computer_pending_approval"
	CodeCreating          = "computer_creating"
	CodeCreationUncertain = "computer_creation_uncertain"
	CodeRuntimeEnded      = "computer_runtime_ended"
	CodeStateChanged      = "computer_state_changed"
	CodeReplaceManual     = "computer_replace_unavailable"
	CodeInUse             = "computer_in_use"
	CodeServerManaged     = "computer_server_managed"
)

// ErrorCode returns the stable code of a computer domain error, or "" when the
// error is not one. sql.ErrNoRows is left to the caller, which knows whether
// the missing row was the computer or one of its runtimes.
func ErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrOwnerDeleting):
		return CodeDeleting
	case errors.Is(err, ErrProviderUnavailable):
		return CodeUnavailable
	case errors.Is(err, ErrApprovalRequired):
		return CodePendingApproval
	case errors.Is(err, ErrCreationInProgress):
		return CodeCreating
	case errors.Is(err, ErrCreationUncertain):
		return CodeCreationUncertain
	case errors.Is(err, ErrRuntimeEnded):
		return CodeRuntimeEnded
	case errors.Is(err, ErrReplaceUnavailable):
		return CodeReplaceManual
	case errors.Is(err, ErrComputerInUse):
		return CodeInUse
	case errors.Is(err, ErrServerComputerManaged), errors.Is(err, ErrSpaceDefaultFixed):
		return CodeServerManaged
	case errors.Is(err, ErrTransitionConflict):
		return CodeStateChanged
	}
	return ""
}

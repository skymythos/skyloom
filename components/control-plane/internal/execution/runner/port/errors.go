// Package runnerport owns the Control Plane view of a remote Runner. Its
// models and errors are transport-neutral and deliberately independent of the
// local demo runtime.
package runnerport

import "errors"

var ErrSessionChanged = errors.New("session changed")

var (
	ErrSessionContinuationUnavailable = errors.New("session continuation unavailable")
	ErrSessionContinuationBusy        = errors.New("session continuation busy")
	ErrSessionModelUnavailable        = errors.New("session model unavailable")
	ErrQuestionConflict               = errors.New("task question changed or its execution ended")
	ErrQuestionNotFound               = errors.New("task question not found")
	ErrInvalidRequest                 = errors.New("invalid runner request")
	ErrExecutionManifestInvalid       = errors.New("invalid frozen execution manifest")
	ErrProtocolViolation              = errors.New("runner protocol violation")
	ErrRemoteFailure                  = errors.New("runner remote operation failed")
	ErrTaskNotFound                   = errors.New("task not found")
	ErrStageNotRunning                = errors.New("worknode is not running")
	ErrStageNotRestartable            = errors.New("worknode is not restartable")
	ErrStageNotResumable              = errors.New("worknode is not resumable")
	ErrResumeBlocked                  = errors.New("resume consistency barrier is blocked")
	ErrSideEffectConfirmationRequired = errors.New("resume requires external side-effect confirmation")
	ErrEventContentNotFound           = errors.New("event content not found")
	ErrInvalidEventContent            = errors.New("invalid event content request")
	ErrStageFileNotFound              = errors.New("worknode file not found")
	ErrStageFilesUnavailable          = errors.New("worknode files unavailable")
	ErrInvalidStageFile               = errors.New("invalid worknode file request")
	ErrRuntimeArchiveInvalid          = errors.New("invalid runtime archive")
	ErrRuntimeArchiveAssigned         = errors.New("runner already owns a task")
)

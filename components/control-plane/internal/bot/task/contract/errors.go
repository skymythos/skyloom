package taskcontract

import "errors"

var ErrSessionChanged = errors.New("session changed")

var (
	ErrSessionContinuationUnavailable = errors.New("session continuation unavailable")
	ErrSessionContinuationBusy        = errors.New("session continuation busy")
	ErrSessionModelUnavailable        = errors.New("session model unavailable")
	ErrTaskNotFound                   = errors.New("task not found")
	ErrSandboxRouteUnavailable        = errors.New("sandbox application route is unavailable")
	ErrStageNotRunning                = errors.New("worknode is not running")
	ErrStageNotRestartable            = errors.New("worknode is not restartable")
	ErrStageNotResumable              = errors.New("worknode is not resumable")
	ErrResumeBlocked                  = errors.New("resume consistency barrier is blocked")
	ErrEventContentNotFound           = errors.New("event content not found")
	ErrInvalidEventContent            = errors.New("invalid event content")
	ErrStageFileNotFound              = errors.New("worknode file not found")
	ErrStageFilesUnavailable          = errors.New("worknode files unavailable")
	ErrInvalidStageFile               = errors.New("invalid worknode file request")
	ErrSideEffectConfirmationRequired = errors.New("resume requires external side-effect confirmation")
	ErrUnsupportedFlow                = errors.New("flow is not available in the local runtime")
	ErrRestoreUnavailable             = errors.New("runtime restore is unavailable")
	ErrRestoreConflict                = errors.New("runtime restore conflicts with another transition")
	ErrTaskCreationConflict           = errors.New("task creation idempotency key conflicts with another request")
	ErrTaskCreationNotRetryable       = errors.New("task creation is not retryable")
	ErrTaskLearningNotRetryable       = errors.New("task learning is not retryable")
)

package threadsettlement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	StageLoadRoot              = "load_root"
	StageVerifyAuthority       = "verify_authority"
	StagePinTarget             = "pin_target"
	StageInspectTurn           = "inspect_turn"
	StageCorroborateWork       = "corroborate_work"
	StageInspectSource         = "inspect_source"
	StageWaitStopped           = "wait_stopped"
	StageVerifyPostExit        = "verify_post_exit"
	StageExtractUsage          = "extract_usage"
	StageCommitSettlement      = "commit_settlement"
	StageReclaimInspect        = "reclaim_inspect_turn"
	StageReclaimCancel         = "reclaim_cancel_turn"
	StageReclaimSource         = "reclaim_inspect_source"
	StageReclaimWaitStopped    = "reclaim_wait_stopped"
	StageReclaimVerifyPostExit = "reclaim_verify_post_exit"
	StageReclaimCommit         = "reclaim_commit_settlement"
)

var ErrBackoffDeferred = errors.New("thread execution observation deferred by backoff")

type StageError struct {
	Stage string
	Code  string
	Err   error
}

func (e *StageError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return fmt.Sprintf("thread settlement %s: %s", e.Stage, e.Code)
	}
	return fmt.Sprintf("thread settlement %s (%s): %v", e.Stage, e.Code, e.Err)
}

func (e *StageError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type Repository interface {
	Now(context.Context) (time.Time, error)
	GetRoot(context.Context, string) (collaborationrun.Root, error)
	RequestStop(context.Context, string, collaborationrun.StopKind, string) (collaborationrun.Root, bool, error)
	ThreadExecution(context.Context, string) (collaborationrun.ThreadExecution, error)
	PendingThreadExecutions(context.Context, string) ([]collaborationrun.ThreadExecution, error)
	CompleteThreadExecution(context.Context, string, int64, string, json.RawMessage) error
	RecordThreadExecutionWorkBinding(context.Context, string, string, uint64, uint64) error
	RecordThreadExecutionDiagnostic(context.Context, string, string, string, time.Duration) error
	FindMemberRootForTurn(context.Context, string, string, string, string) (string, string, error)
	SettleYieldedThreadExecution(context.Context, collaborationrun.SettleYieldedThreadInput) error
	WaitResumePending(context.Context, string) (bool, error)
	CancelThreadWaitByResumeExecution(context.Context, string, string) error
}

type TurnInspector interface {
	GetThreadTurnExecution(context.Context, string, string, string, string) (api.TurnExecution, error)
}

type TurnStopper interface {
	WaitThreadTurnStopped(context.Context, string, string, string, string) (api.TurnStopped, error)
}

type EvidenceFallback interface {
	GetConversationEvidence(context.Context, identity.Principal, string, string) (workspaceagent.ConversationDetail, error)
}

type EventUsageProjector func([]workspaceagent.Event, string) (json.RawMessage, error)

type WorkCorroborator interface {
	CorroborateThreadExecutionWork(context.Context, identity.Principal, string, string, string, string, string, string) (workspaceagent.ThreadWorkBinding, error)
}

type DispatchSourceReader interface {
	ListPendingProjectThreadDispatchSources(context.Context, identity.Principal, string, string, string) ([]workspaceagent.ProjectThreadDispatchSource, error)
}

type Reclaimer interface {
	InspectRegisteredTurn(context.Context, conversationworkspace.RegisteredTurn) (api.TurnExecution, error)
	CancelRegisteredTurn(context.Context, conversationworkspace.RegisteredTurn, uint64) error
	WaitRegisteredTurnStopped(context.Context, conversationworkspace.RegisteredTurn) (api.TurnStopped, error)
}

type BatchReport struct {
	Settled  int
	Failed   int
	Deferred int
	Cursor   string
	Err      error
}

type Config struct {
	Repo            Repository
	Authority       func(context.Context, string, string) (identity.Principal, error)
	PinTarget       func(context.Context, string, collaborationrun.ExecutionTarget) (context.Context, error)
	Inspector       TurnInspector
	WaitInspector   WaitInspector
	Stopper         TurnStopper
	Fallback        EvidenceFallback
	ProjectUsage    EventUsageProjector
	Corroborator    WorkCorroborator
	DispatchSources DispatchSourceReader
	Reclaimer       Reclaimer
	BatchTimeout    time.Duration
	ItemTimeout     time.Duration
}

type Settler struct {
	cfg Config
}

func New(cfg Config) *Settler {
	if cfg.BatchTimeout <= 0 {
		cfg.BatchTimeout = 15 * time.Second
	}
	if cfg.ItemTimeout <= 0 {
		cfg.ItemTimeout = 2 * time.Second
	}
	return &Settler{cfg: cfg}
}

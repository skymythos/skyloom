// Package collaborationrun owns the durable admission, budget, lease and
// reconciliation primitives for automatic role-Bot collaboration.
//
// It is an independent domain: it deliberately does not import bot/collaboration
// or bot/chat; bootstrap connects its narrow ports to the runtime.
// Every external authority (human root proof, live target facts, execution
// control, token/cost enforcement, revocation) is a mandatory narrow port; a
// missing port makes the constructor fail and there is no default-allow or
// in-memory production store.
package collaborationrun

import (
	"errors"
	"time"
)

const (
	// MaxAmount caps every token/cost limit so sums of a bounded number of
	// values can never overflow int64 and PG bigint checks stay meaningful.
	MaxAmount int64 = 1_000_000_000_000_000
	// MaxParticipants bounds the frozen target set of one root.
	MaxParticipants = 16
	// MaxIDLength bounds every caller supplied identifier.
	MaxIDLength = 200
	// DelegationDepth is the only supported depth in phase 1: the root
	// coordinator delegates directly to participants.
	DelegationDepth = 1
	// WindowSeconds is the fixed accounting window (one UTC day). It is a
	// constant, not policy input, so changing a policy version or rootId can
	// never reset the accumulated usage.
	WindowSeconds = 86400
)

var (
	ErrInvalid                  = errors.New("collaboration run input is invalid")
	ErrForbidden                = errors.New("collaboration run operation is forbidden")
	ErrNotFound                 = errors.New("collaboration run record not found")
	ErrConflict                 = errors.New("collaboration run state conflicts with the request")
	ErrIdempotencyConflict      = errors.New("collaboration run idempotency key conflicts with a different request")
	ErrPolicyMissing            = errors.New("collaboration policy is missing")
	ErrPolicyDisabled           = errors.New("collaboration policy is disabled")
	ErrRootAuthorityUnavailable = errors.New("collaboration root authority is unavailable")
	ErrRootAuthorityRejected    = errors.New("collaboration root request is not a valid current human request")
	ErrRootFromContinuation     = errors.New("collaboration continuation cannot become a new root")
	ErrGroupProofRequired       = errors.New("collaboration group audience requires verified group proof")
	ErrRootExists               = errors.New("collaboration conversation already has an active root")
	ErrRootNotActive            = errors.New("collaboration root is not active")
	ErrDeadlineExceeded         = errors.New("collaboration root deadline is exceeded")
	ErrDepthExceeded            = errors.New("collaboration delegation depth is exceeded")
	ErrSelfDelegation           = errors.New("collaboration delegation to the coordinator itself is forbidden")
	ErrNotCoordinator           = errors.New("only the root coordinator may delegate")
	ErrTargetNotInRoot          = errors.New("collaboration target is not in the frozen root participant set")
	ErrTargetMismatch           = errors.New("collaboration target no longer matches the frozen participant")
	ErrTargetUnavailable        = errors.New("collaboration target verifier is unavailable")
	ErrEnforcementUnavailable   = errors.New("collaboration token/cost/deadline enforcement is unavailable")
	ErrAdmissionBlocked         = errors.New("collaboration root admission is blocked")
	ErrConcurrencyLimit         = errors.New("collaboration concurrency limit is reached")
	ErrTotalDelegationLimit     = errors.New("collaboration total delegation limit is reached")
	ErrTokenBudget              = errors.New("collaboration token budget is exhausted")
	ErrCostBudget               = errors.New("collaboration cost budget is exhausted")
	ErrWindowLimit              = errors.New("collaboration window limit is reached")
	ErrReworkLimit              = errors.New("collaboration rework limit is reached")
	ErrContinuationLimit        = errors.New("collaboration continuation limit is reached")
	ErrFenceMismatch            = errors.New("collaboration lease fence is stale")
	ErrLeaseHeld                = errors.New("collaboration lease is held by another worker")
	ErrLeaseExpired             = errors.New("collaboration lease expired before the write")
	ErrAlreadyDispatched        = errors.New("collaboration delegation was already dispatched; Start must not be sent again")
	ErrAlreadyConsumed          = errors.New("collaboration result is already consumed by a continuation")
	ErrAuthorityDependency      = errors.New("collaboration authority dependency failed")
	ErrExecutionUnverifiable    = errors.New("collaboration remote execution cannot be verified")
	ErrCurrencyMismatch         = errors.New("collaboration currency does not match the root")
	ErrOverflow                 = errors.New("collaboration amount overflows")
	ErrMembershipNotActive      = errors.New("collaboration member is not an active binding")
	ErrExternalRoleExcluded     = errors.New("external A2A roles are outside fusion bot enrollment")
	ErrDeliveryRequired         = errors.New("collaboration delivery judgment does not match the current requirement")
	ErrAmbiguousWork            = errors.New("collaboration work target is ambiguous")
)

const (
	// ContractLegacy 是既有“先确认成员再开根”的合同。零成员和自动招募不作用于这些根。
	ContractLegacy = 1
	// ContractFusionBot 固定 Fusion Bot 为协调者，允许零个专业成员，并用招募/变更 pending 挡住收尾。
	ContractFusionBot = 2
	// FusionBotAgentID 是本人固定的 Main。专业角色会话使用自己的 AgentBotID，不能用它打开 contract=2。
	FusionBotAgentID = "assistant"
)

const (
	MembershipActive   = "active"
	MembershipRetiring = "retiring"
	MembershipRetired  = "retired"
)

const (
	EnrollmentPreparing = "preparing"
	EnrollmentPrepared  = "prepared"
	EnrollmentJoined    = "joined"
	EnrollmentBlocked   = "blocked"
	EnrollmentCancelled = "cancelled"
)

const (
	DispatchNone     = "none"
	DispatchPending  = "pending"
	DispatchAdmitted = "admitted"
	DispatchRejected = "rejected"
)

const (
	WorkChangeHuman  = "human_direct"
	WorkChangeMember = "member_proposal"
	WorkChangeMain   = "main"
)

const (
	ReviewCurrent = "current"
	ReviewStale   = "stale"
)

type SourceKind string

const (
	SourceWebTurn   SourceKind = "web_turn"
	SourceIMMessage SourceKind = "im_message"
	// SourceShareContinuation 仅用于读取存量 Root；新分享续执行不再准入。
	SourceShareContinuation SourceKind = "share_continuation"
	SourceGroupInvocation   SourceKind = "group_invocation"
)

type AudienceKind string

const (
	AudienceDirect AudienceKind = "direct"
	AudienceGroup  AudienceKind = "group"
)

// ProjectAuthority names where a project reference is authoritative. The
// shared knowledge project is intentionally not representable.
type ProjectAuthority string

const (
	ProjectConversationWorkspace ProjectAuthority = "conversation_workspace"
	ProjectExecution             ProjectAuthority = "execution_project"
)

type ProjectRef struct {
	Authority ProjectAuthority
	ID        string
}

type Audience struct {
	Kind AudienceKind
	ID   string
}

type ExecutionTargetKind string

const (
	TargetDevelopmentEnvironment ExecutionTargetKind = "development_environment"
	TargetPersonalMachine        ExecutionTargetKind = "personal_machine"
)

// ExecutionTarget is the original machine and its generation. Generation is
// frozen so a re-provisioned machine cannot inherit an old root's authority.
type ExecutionTarget struct {
	Kind       ExecutionTargetKind
	ID         string
	Generation int64
}

type RootState string

const (
	RootActive     RootState = "active"
	RootPaused     RootState = "paused"
	RootCancelling RootState = "cancelling"
	RootCompleted  RootState = "completed"
	RootFailed     RootState = "failed"
	RootCancelled  RootState = "cancelled"
	RootExpired    RootState = "expired"
)

func (s RootState) Terminal() bool {
	switch s {
	case RootCompleted, RootFailed, RootCancelled, RootExpired:
		return true
	}
	return false
}

// deadlineExpired 只检查显式启用的共享时限；无预算根没有伪造的远期截止时间。
func (r Root) deadlineExpired(now time.Time) bool {
	return r.Limits.BudgetMode != BudgetNone && !now.Before(r.DeadlineAt)
}

type StopKind string

const (
	StopCancel StopKind = "cancel"
	StopExpire StopKind = "expire"
	StopRevoke StopKind = "revoke"
)

type DelegationKind string

const (
	KindDelegate DelegationKind = "delegate"
	KindRework   DelegationKind = "rework"
)

type DelegationState string

const (
	// DelegationAdmitted: budget is reserved but Start may not have been sent.
	DelegationAdmitted DelegationState = "admitted"
	// DelegationDispatching: Start may have been sent; the outcome is unknown.
	DelegationDispatching DelegationState = "dispatching"
	// DelegationAccepted: the execution capability acknowledged the execution.
	DelegationAccepted DelegationState = "accepted"
	// DelegationWaitingInput: the execution is alive but waits for input; it
	// still holds its slot.
	DelegationWaitingInput DelegationState = "waiting_input"
	// DelegationCancelling: a cancel was accepted; this is not an exit.
	DelegationCancelling DelegationState = "cancelling"
	// DelegationUnknown: the remote state cannot be verified; the slot is held.
	DelegationUnknown DelegationState = "unknown"

	DelegationSucceeded DelegationState = "succeeded"
	DelegationFailed    DelegationState = "failed"
	DelegationCancelled DelegationState = "cancelled"
	DelegationExpired   DelegationState = "expired"
	// DelegationAbandoned: proven never dispatched; reservation is released.
	DelegationAbandoned DelegationState = "abandoned"
)

// HoldsSlot reports whether the state still occupies a concurrency slot. Only
// a real terminal (or an abandoned never-dispatched row) releases it.
func (s DelegationState) HoldsSlot() bool {
	switch s {
	case DelegationAdmitted, DelegationDispatching, DelegationAccepted, DelegationWaitingInput, DelegationCancelling, DelegationUnknown:
		return true
	}
	return false
}

// Terminal reports only the explicitly enumerated exits. An empty or unknown
// (for example future) state is neither terminal nor slot-holding: it can never
// prove the remote execution exited, so no code path may release a slot on it.
func (s DelegationState) Terminal() bool {
	switch s {
	case DelegationSucceeded, DelegationFailed, DelegationCancelled, DelegationExpired, DelegationAbandoned:
		return true
	}
	return false
}

// Known reports whether the state is one this package understands.
func (s DelegationState) Known() bool { return s.HoldsSlot() || s.Terminal() }

// RealTerminal reports the states a remote execution can report as its exit.
func (s DelegationState) RealTerminal() bool {
	switch s {
	case DelegationSucceeded, DelegationFailed, DelegationCancelled, DelegationExpired:
		return true
	}
	return false
}

type ContinuationState string

const (
	ContinuationSubmitting ContinuationState = "submitting"
	ContinuationSubmitted  ContinuationState = "submitted"
	ContinuationSuppressed ContinuationState = "suppressed"
)

// Participant is one frozen member of a root. The same shape is produced by
// the live TargetVerifier so the repository can compare frozen and current
// facts field by field inside the admission transaction.
type Participant struct {
	EmployeeID     string
	SessionID      string
	AgentID        string
	ReleaseID      string
	ReleaseVersion string
	ReleaseDigest  string
	OwnerUserID    string
	OrganizationID string
	WorkspaceID    string
	Project        ProjectRef
	Execution      ExecutionTarget
	AudienceDigest string
	// BindingRevision、MembershipState、ProfileDigest 是协作控制事实。
	// 实时目标核对只比较发布身份和执行目标，不能因为这些控制字段把仍有效的目标判成不匹配。
	BindingRevision int64
	MembershipState string
	ProfileDigest   string
}

// SameTarget 比较冻结执行身份。成员状态、绑定版本和个人配置摘要不参与比较。
func (p Participant) SameTarget(other Participant) bool {
	return p.SessionID == other.SessionID && p.AgentID == other.AgentID && p.ReleaseID == other.ReleaseID &&
		p.ReleaseVersion == other.ReleaseVersion && p.ReleaseDigest == other.ReleaseDigest && p.OwnerUserID == other.OwnerUserID &&
		p.OrganizationID == other.OrganizationID && p.WorkspaceID == other.WorkspaceID && p.Project == other.Project &&
		p.Execution == other.Execution && p.AudienceDigest == other.AudienceDigest
}

// AcceptsNewDelegation 只允许当前绑定接受新委派。空状态是迁移前的内存对象，按 active 处理。
// retiring 仍可核对旧执行，但不能再接新工作。
func (p Participant) AcceptsNewDelegation() bool {
	return p.MembershipState == "" || p.MembershipState == MembershipActive
}

// CurrentAuthorityParticipants 去掉已真实退出的历史绑定。
// retiring 仍要复核在途执行；retired 不能再把整项 Root 判成撤权。
func CurrentAuthorityParticipants(all []Participant) []Participant {
	out := make([]Participant, 0, len(all))
	for _, participant := range all {
		if participant.MembershipState == MembershipRetired {
			continue
		}
		out = append(out, participant)
	}
	return out
}

// Root is one human request's collaboration budget scope.
type Root struct {
	ID                     string
	OrganizationID         string
	WorkspaceID            string
	ConversationID         string
	OwnerUserID            string
	RootRequestKey         string
	ProofDigest            string
	Source                 SourceKind
	SourceTurnID           string
	SourceMessageID        string
	CoordinatorID          string
	Project                ProjectRef
	Audience               Audience
	PolicyVersion          int64
	Limits                 Limits
	DeadlineAt             time.Time
	AdmittedCount          int
	ActiveCount            int
	ContinuationCount      int
	ReservedTokens         int64
	SettledTokens          int64
	OverageTokens          int64
	ReservedCostMicros     int64
	SettledCostMicros      int64
	OverageCostMicros      int64
	AdmissionBlocked       bool
	BlockReason            string
	State                  RootState
	StopKind               StopKind
	StopReason             string
	AuthorityCheckedAt     time.Time
	Revision               int64
	CreatedAt              time.Time
	UpdatedAt              time.Time
	TerminalAt             *time.Time
	ContractVersion        int
	RequirementRevision    int64
	ParticipantSetRevision int64
	CoordinatorSessionID   string
}

// Delegation is one admitted execution. Its ID is the stable invocation ID the
// caller derives deterministically, so every retry maps to the same row.
type Delegation struct {
	SourceTurnID        string
	RequirementRevision int64
	BindingRevision     int64
	ID                  string
	RootID              string
	TaskID              string
	Kind                DelegationKind
	ReworkOf            string
	Depth               int
	CoordinatorID       string
	TargetSessionID     string
	TargetAgentID       string
	RequestDigest       string
	InputSHA256         string
	State               DelegationState
	SlotHeld            bool
	Fence               int64
	LeaseOwner          string
	LeaseUntil          time.Time
	NextObserveAt       *time.Time
	ObservePolls        int
	ExecutionID         string
	CompletionID        string
	WaitSeq             int
	Execution           ExecutionTarget
	ReservedTokens      int64
	ReservedCostMicros  int64
	SettledTokens       int64
	SettledCostMicros   int64
	OverageTokens       int64
	OverageCostMicros   int64
	UsageKnown          bool
	// Reported* keep the raw execution report verbatim (nil = not reported).
	ReportedTokens     *int64
	ReportedCostMicros *int64
	ReportedCurrency   string
	UsageAnomaly       string
	Enforcement        EnforcementProof
	CancelRequestedAt  *time.Time
	Attempts           int
	LastError          string
	CreatedAt          time.Time
	UpdatedAt          time.Time
	TerminalAt         *time.Time
}

// Usage is what the execution capability reported. Unknown dimensions are
// settled at the full reservation, never at zero.
type Usage struct {
	TokensKnown bool
	Tokens      int64
	CostKnown   bool
	CostMicros  int64
	Currency    string
}

// TerminalEvidence is proof that the remote execution really exited.
type TerminalEvidence struct {
	CompletionID string
	State        DelegationState
	ExecutionID  string
	Usage        Usage
}

func (e TerminalEvidence) validate() error {
	if !e.State.RealTerminal() || !validID(e.CompletionID) {
		return ErrInvalid
	}
	if e.ExecutionID != "" && !validID(e.ExecutionID) {
		return ErrInvalid
	}
	// Usage is deliberately not range-checked here: a real exit with unusable
	// usage must still be recorded, and assessUsage keeps the raw report.
	return nil
}

// ExecutionLimits is what an admitted delegation may consume. They come from
// the frozen root, never from model parameters.
type ExecutionLimits struct {
	DeadlineAt    time.Time
	MaxTokens     int64
	MaxCostMicros int64
	Currency      string
}

func validID(value string) bool {
	if value == "" || len(value) > MaxIDLength {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

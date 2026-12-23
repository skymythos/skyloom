package runnerport

import (
	"encoding/json"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	"io"
	"time"

	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	workspacecheckpoint "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/checkpoint/v1"
)

type ExecutionScope struct {
	WorkspaceID string
	TaskID      string
}

// PublishMergeRequestRequest contains an invocation-scoped credential resolved
// by the Control Plane. It is never copied into a Task Snapshot or route state.
type PublishMergeRequestRequest struct {
	ExecutionScope
	Publish PublishConfig
}

type StartExecutionRequest struct {
	Spec           FrozenExecutionSpec
	IdempotencyKey string
	Publish        PublishConfig
	// ModelAPIKey is invocation-scoped material for the in-process managed runner.
	ModelAPIKey string `json:"-"`
}

type StartExecutionResult struct {
	TaskID              string
	ExecutionGeneration uint64
}

type FrozenExecutionSpec struct {
	ManifestSchema string
	ManifestYAML   []byte
	ManifestSHA256 string
	FrozenAt       time.Time
	SpecDigest     string
}

type GitSelection struct {
	ConnectorID         string
	ConnectorRevision   uint64
	CredentialRevision  uint64
	Provider            string
	RepositoryAuthority string
	BaseRevision        string
}

type PublishConfig struct {
	GitToken     string
	Provider     string
	BaseURL      string
	APIBaseURL   string
	ProxyAddress string
	ProxyUser    string
	ProxyToken   string
}

type ExecutionStatus string

const (
	ExecutionPending   ExecutionStatus = "pending"
	ExecutionRunning   ExecutionStatus = "running"
	ExecutionPaused    ExecutionStatus = "paused"
	ExecutionCompleted ExecutionStatus = "completed"
	ExecutionFailed    ExecutionStatus = "failed"
	ExecutionCanceled  ExecutionStatus = "canceled"
)

type StageStatus string

const (
	StagePending    StageStatus = "pending"
	StageRunning    StageStatus = "running"
	StageCompleted  StageStatus = "completed"
	StageFailed     StageStatus = "failed"
	StageSuperseded StageStatus = "superseded"
)

type Execution struct {
	ObservationFacts    []observation.Fact
	Checkpoint          *workspacecheckpoint.Ref
	Questions           []uq.Question
	TaskID              string
	WorkspaceID         string
	Status              ExecutionStatus
	RuntimeGeneration   uint64
	ExecutionGeneration uint64
	LastEventSequence   uint64
	WorkNodes           []WorkNode
	Artifacts           []Artifact
	FailureCode         string
	FailureMessage      string
	ApprovalJournal     []ApprovalRecord
	PendingApproval     *PendingApproval
	MergeRequest        *MergeRequest
}

type PendingApproval struct {
	RequestVersionSupported bool
	ID                      string
	WorkNodeID              string
	Attempt                 uint32
	ExecutionGeneration     uint64
	Artifact                Artifact
	RequestedAt             time.Time
	ExpiresAt               time.Time
}

type WorkNode struct {
	Generation     uint32
	ID             string
	Status         StageStatus
	Attempt        uint32
	StartedAt      time.Time
	CompletedAt    time.Time
	FailureCode    string
	FailureMessage string
	CodeRevision   string
	Result         string
}

type Artifact struct {
	WorkNodeID string
	Attempt    uint32
	Name       string
	Path       string
	SizeBytes  int64
	Digest     string
	MediaType  string
}

type WatchExecutionRequest struct {
	ExecutionScope
	AfterSequence uint64
}

type EventType string

const (
	EventRuntimeStarted     EventType = "runtime.started"
	EventStageStarted       EventType = "worknode.started"
	EventStageCompleted     EventType = "worknode.completed"
	EventStageFailed        EventType = "worknode.failed"
	EventApprovalRequired   EventType = "approval.required"
	EventArtifactPublished  EventType = "artifact.published"
	EventTaskCompleted      EventType = "task.completed"
	EventTaskFailed         EventType = "task.failed"
	EventRuntimeUnreachable EventType = "runtime.unreachable"
	EventAgentSession       EventType = "agent.session"
	EventQuestionUpdated    EventType = "task.question.updated"
)

type Event struct {
	TaskID     string
	Sequence   uint64
	OccurredAt time.Time
	Type       EventType
	WorkNodeID string
	Attempt    uint32
	Execution  *Execution
	ContentRef string
	Session    *SessionEvent
}

type SessionEvent struct {
	SchemaVersion    uint32
	EventType        string
	SessionID        string
	Message          string
	ContentID        string
	ContentSize      int64
	ContentSHA256    string
	ContentPreview   uint32
	Summary          string
	ToolName         string
	ToolCallID       string
	DurationMillis   int64
	InputTokens      int64
	OutputTokens     int64
	ReasoningTokens  int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ProviderID       string
	ModelID          string
	Runtime          string
	AgentName        string
	DataJSON         []byte
}

type Subscription struct {
	ID              string
	CurrentSequence uint64
	Events          <-chan Event
}

type ApplyCommandRequest struct {
	ExecutionScope
	RequestedByUserID string
	IdempotencyKey    string
	Command           Command
}

type Command interface{ runnerCommand() }

type PauseCommand struct{}
type CancelCommand struct{ Reason string }
type RestartStageCommand struct {
	WorkNodeID string
	Git        GitSelection
	Publish    PublishConfig
}
type ResumeStageCommand struct {
	WorkNodeID                  string
	Instruction                 string
	ExpectedExecutionGeneration uint64
	ExpectedAttempt             int
	ExpectedSessionID           string
	ExpectedRuntimeGeneration   int
	Directive                   *ResumeDirective
	Git                         GitSelection
	Publish                     PublishConfig
	ConfirmSideEffects          bool
}
type SendMessageCommand struct {
	WorkNodeID string
	Message    string
}
type InterveneCommand struct {
	WorkNodeID string
	Message    string
}
type SessionModelMessageCommand struct {
	MessageID                   string
	ComposerRuntimeJSON         json.RawMessage
	WorkNodeID                  string
	Message                     string
	ModelSelectionJSON          json.RawMessage
	ExpectedSessionID           string
	ExpectedAttempt             int
	ExpectedExecutionGeneration uint64
	ExpectedRuntimeGeneration   int
	Force                       bool
}
type SessionQueueCommand struct {
	WorkNodeID                       string
	ControlJSON, ComposerRuntimeJSON json.RawMessage
}

func (SessionQueueCommand) runnerCommand() {}

type SessionComposerRequest struct {
	ExecutionScope
	WorkNodeID, ExpectedSessionID, RequestedByUserID, Kind string
	ModelSelectionJSON                                     json.RawMessage
}
type StopSessionCommand struct {
	WorkNodeID string
}
type ApprovalDecision string

const (
	ApprovalApprove        ApprovalDecision = "approve"
	ApprovalRequestChanges ApprovalDecision = "request_changes"
	ApprovalReject         ApprovalDecision = "reject"
	ApprovalTimeout        ApprovalDecision = "timeout"
)

type RespondQuestionCommand struct {
	QuestionID                  string
	Action                      string
	Answers                     json.RawMessage
	ExpectedRevision            uint64
	WorkNodeID                  string
	Attempt                     uint32
	ExpectedExecutionGeneration uint64
}

func (RespondQuestionCommand) runnerCommand() {}

type ApprovalDecisionCommand struct {
	ExpectedArtifactDigest      string
	ExpectedRequestedAt         time.Time
	ExpectedWorkNodeID          string
	ApprovalID                  string
	ExpectedExecutionGeneration uint64
	Decision                    ApprovalDecision
	Reason                      string
	// Publish is re-resolved for each dispatch and never stored. An approval
	// can complete a Task whose Runner restarted and lost the credential.
	Publish PublishConfig
}

func (PauseCommand) runnerCommand()               {}
func (CancelCommand) runnerCommand()              {}
func (RestartStageCommand) runnerCommand()        {}
func (ResumeStageCommand) runnerCommand()         {}
func (SessionModelMessageCommand) runnerCommand() {}
func (SendMessageCommand) runnerCommand()         {}
func (InterveneCommand) runnerCommand()           {}
func (StopSessionCommand) runnerCommand()         {}
func (ApprovalDecisionCommand) runnerCommand()    {}

type ResumeDirective struct {
	ID               string
	TargetWorkNodeID string
	Text             string
	TextSHA256       string
	TextSize         int64
	Markdown         string
	MarkdownSHA256   string
	MarkdownSize     int64
	Filename         string
	CreatedBy        string
	CreatedAt        time.Time
}

type ReadEventContentRequest struct {
	ExecutionScope
	ContentRef string
	Offset     int64
	Limit      int32
}

type EventContentChunk struct {
	ContentRef string
	Offset     int64
	Content    []byte
	NextOffset int64
	Size       int64
	EOF        bool
}

type StageFileScope string

const (
	StageFileWorkspace StageFileScope = "workspace"
	StageFileArtifacts StageFileScope = "artifacts"
)

type ListStageFilesRequest struct {
	ExecutionScope
	WorkNodeID string
	Scope      StageFileScope
}

type StageFile struct {
	Path            string
	SizeBytes       int64
	Directory       bool
	Digest          string
	DigestAlgorithm string
	MediaType       string
	Text            bool
}

type StageFileList struct {
	WorkNodeID string
	Scope      StageFileScope
	Revision   string
	Files      []StageFile
}

type ReadStageFileRequest struct {
	ExecutionScope
	WorkNodeID string
	Scope      StageFileScope
	Path       string
	Offset     int64
	Limit      int32
}

type StageFileChunk struct {
	WorkNodeID      string
	Scope           StageFileScope
	Path            string
	SizeBytes       int64
	Digest          string
	DigestAlgorithm string
	MediaType       string
	Text            bool
	Revision        string
	Offset          int64
	Content         []byte
	NextOffset      int64
	EOF             bool
}

type ReadTaskDiffRequest struct {
	ExecutionScope
	WorkNodeID string
	Offset     int64
	Limit      int32
}

type TaskDiffChunk struct {
	WorkNodeID   string
	BaseRevision string
	Revision     string
	Offset       int64
	Content      []byte
	NextOffset   int64
	EOF          bool
}

type MergeRequest struct {
	Provider string
	Branch   string
	URL      string
	Number   int
}

type RuntimeArchiveManifest struct {
	Version             uint32
	TaskID              string
	WorkspaceID         string
	RuntimeGeneration   uint64
	ExecutionGeneration uint64
	CreatedAt           time.Time
}

type ExportRuntimeRequest struct {
	ExecutionScope
	SnapshotID string
}

type ExportedRuntime struct {
	SnapshotID string
	Manifest   RuntimeArchiveManifest
	Body       io.ReadCloser
}

type ImportRuntimeRequest struct {
	SnapshotID              string
	SourceManifest          RuntimeArchiveManifest
	TargetRuntimeGeneration uint64
	Body                    io.Reader
}

type VerifyRuntimeRestoreRequest struct {
	ExecutionScope
	SnapshotID          string
	RuntimeGeneration   uint64
	ExecutionGeneration uint64
}

// ApprovalRecord 保留 Runner 的实际决定；审批过期时 Decision 为 timeout。
type ApprovalRecord struct {
	RequestedAt         time.Time
	ExecutionGeneration uint64
	ArtifactDigest      string
	WorkNodeID          string
	CommandID           string
	ApprovalID          string
	Decision            ApprovalDecision
	Reason              string
	DecidedAt           time.Time
}

// CommandResultStatus 描述持久证据，not_found 和 unknown 均不授予自动重放权限。
type CommandResultStatus string

const (
	CommandResultNotFound       CommandResultStatus = "not_found"
	CommandResultInProgress     CommandResultStatus = "in_progress"
	CommandResultOutcomeUnknown CommandResultStatus = "outcome_unknown"
	CommandResultCompleted      CommandResultStatus = "completed"
	CommandResultConflict       CommandResultStatus = "conflict"
)

// CommandResult 仅在 completed 时携带保存的执行结果，不代表当前实时状态。
type CommandResult struct {
	Status    CommandResultStatus
	Execution *Execution
}

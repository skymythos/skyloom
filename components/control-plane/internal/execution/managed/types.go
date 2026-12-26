// Package managed implements control-plane managed agent execution over E2B sandboxes
// and zstd-compressed S3 transcript storage with lease fencing and live memory fanout.
package managed

import (
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed/automationstep"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

var (
	ErrRunNotFound        = errors.New("managed run not found")
	ErrInvocationNotFound = errors.New("managed invocation not found")
	ErrInvalidSpec        = errors.New("invalid managed run spec")
	ErrBranchProtected    = errors.New("git branch is protected; push must target refs/heads/fusion/task-<id>")
	ErrLeaseLost          = errors.New("managed run lease superseded")
	ErrRunBusy            = errors.New("managed run is currently active")
	ErrStageFenceMismatch = errors.New("managed stage resume fence does not match current execution state")
	ErrUnknownNode        = errors.New("managed run does not contain target node")
)

// Domain classifies whether a managed run serves Automation or Coding Task orchestration.
type Domain string

const (
	DomainAutomation Domain = "automation"
	DomainTask       Domain = "task"
	DomainSession    Domain = "session"
)

type MemoryAudienceKind string

const (
	MemoryAudiencePersonal MemoryAudienceKind = "personal"
	MemoryAudienceIMDirect MemoryAudienceKind = "im_direct"
	MemoryAudienceIMGroup  MemoryAudienceKind = "im_group"
)

// RunState tracks durable lifecycle status of a managed run.
type RunState string

const (
	StateQueued    RunState = "queued"
	StateRunning   RunState = "running"
	StateWaiting   RunState = "waiting"
	StateCompleted RunState = "completed"
	StateFailed    RunState = "failed"
	StateCanceled  RunState = "canceled"
)

// Terminal reports whether s is a finished lifecycle state.
func (s RunState) Terminal() bool {
	return s == StateCompleted || s == StateFailed || s == StateCanceled
}

// InvocationState tracks an Automation -> Child Task handoff lifecycle.
type InvocationState string

const (
	InvocationPending   InvocationState = "pending"
	InvocationCompleted InvocationState = "completed"
	InvocationFailed    InvocationState = "failed"
	InvocationCanceled  InvocationState = "canceled"
)

// ModelSpec carries runtime model routing and ephemeral credential values injected only in process env.
type ModelSpec struct {
	RuntimeID string `json:"runtimeId,omitempty"`
	ModelID   string `json:"modelId,omitempty"`
	BaseURL   string `json:"baseUrl,omitempty"`
	Protocol  string `json:"protocol,omitempty"`
	APIKeyEnv string `json:"apiKeyEnv,omitempty"`
	APIKey    string `json:"-"` // never persisted to spec_json
	modelv1.RuntimeCapabilities
	Instructions string `json:"instructions,omitempty"`
}

// GitSpec defines repository clone/push behavior inside the remote E2B sandbox.
type GitSpec struct {
	Provider      string `json:"provider,omitempty"`
	BaseURL       string `json:"baseUrl,omitempty"`
	APIBaseURL    string `json:"apiBaseUrl,omitempty"`
	RepositoryURL string `json:"repositoryUrl,omitempty"`
	BaseBranch    string `json:"baseBranch,omitempty"`
	BaseRevision  string `json:"baseRevision,omitempty"`
	TargetBranch  string `json:"targetBranch,omitempty"`
	WorkspacePath string `json:"workspacePath,omitempty"`
	AuthHeader    string `json:"-"` // never persisted to spec_json
}

// ChildTaskSpec defines an optional Coding Task invoked asynchronously by an Automation node.
type ChildTaskSpec struct {
	FlowID          string            `json:"flowId,omitempty"`
	Title           string            `json:"title,omitempty"`
	Prompt          string            `json:"prompt,omitempty"`
	CreatedByUserID string            `json:"createdByUserId,omitempty"`
	Repository      string            `json:"repository,omitempty"`
	BaseBranch      string            `json:"baseBranch,omitempty"`
	FlowInputs      map[string]string `json:"flowInputs,omitempty"`
}

// GateOutputSpec declares a stage output artifact that controls upstream rework.
type GateOutputSpec struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	GateKind string `json:"gateKind"`
	Required bool   `json:"required,omitempty"`
}

// ReworkPolicy caps stage gate-triggered upstream rework iterations.
type ReworkPolicy struct {
	MaxReworksPerTarget int `json:"maxReworksPerTarget,omitempty"`
	MaxTotalReworks     int `json:"maxTotalReworks,omitempty"`
}

// VaultSecretBinding references a secretvault-managed environment variable whose real value
// never enters the sandbox; execution issues a sandbox-scoped fph_* placeholder instead.
type VaultSecretBinding struct {
	EnvName      string   `json:"envName"`
	EntryID      string   `json:"entryId"`
	OrgID        string   `json:"orgId,omitempty"`
	WorkspaceID  string   `json:"workspaceId,omitempty"`
	OwnerID      string   `json:"ownerId,omitempty"`
	Purpose      string   `json:"purpose,omitempty"`
	AllowedHosts []string `json:"allowedHosts,omitempty"`
}

type AutomationStep = automationstep.Spec

// NodeSpec defines one DAG step inside a managed run.
type NodeSpec struct {
	Automation            *AutomationStep          `json:"automation,omitempty"`
	ID                    string                   `json:"id"`
	DependsOn             []string                 `json:"dependsOn,omitempty"`
	Name                  string                   `json:"name,omitempty"`
	Prompt                string                   `json:"prompt,omitempty"`
	TaskRequirementDigest string                   `json:"taskRequirementDigest,omitempty"`
	WorkDir               string                   `json:"workDir,omitempty"`
	RuntimeID             string                   `json:"runtimeId,omitempty"`
	CommandOverride       []string                 `json:"commandOverride,omitempty"`
	Env                   map[string]string        `json:"-"` // transient per-dispatch environment
	VaultSecrets          []VaultSecretBinding     `json:"vaultSecrets,omitempty"`
	Model                 ModelSpec                `json:"model,omitzero"`
	GateCommand           []string                 `json:"gateCommand,omitempty"`
	MaxGateRepairs        int                      `json:"maxGateRepairs,omitempty"`
	AwaitApproval         bool                     `json:"awaitApproval,omitempty"`
	OutputPaths           []string                 `json:"outputPaths,omitempty"`
	GateOutputs           []GateOutputSpec         `json:"gateOutputs,omitempty"`
	ChildTask             *ChildTaskSpec           `json:"childTask,omitempty"`
	ToolPolicies          *ToolPolicySet           `json:"toolPolicies,omitempty"`
	Materialize           *NodeMaterializationSpec `json:"-"` // transient per-dispatch capabilities and leases
}

type WorkspaceInputFile struct {
	RelPath string
	Data    []byte
}

type WorkspaceInputFileRef struct {
	RelPath   string `json:"relPath"`
	SizeBytes int64  `json:"sizeBytes"`
	SHA256    string `json:"sha256"`
}

// RunSpec freezes non-secret execution metadata for one managed run.
type RunSpec struct {
	MaterialDigest      string                     `json:"materialDigest,omitempty"`
	RequiresSecrets     bool                       `json:"requiresSecrets,omitempty"`
	WorkspaceID         string                     `json:"workspaceId"`
	RunID               string                     `json:"runId"`
	Domain              Domain                     `json:"domain"`
	Title               string                     `json:"title,omitempty"`
	AgentID             string                     `json:"agentId,omitempty"`
	AgentName           string                     `json:"agentName,omitempty"`
	ActorUserID         string                     `json:"actorUserId,omitempty"`
	AudienceKind        MemoryAudienceKind         `json:"audienceKind,omitempty"`
	AudienceID          string                     `json:"audienceId,omitempty"`
	MemoryScopeKind     string                     `json:"memoryScopeKind,omitempty"`
	MemorySharedOwner   string                     `json:"memorySharedOwner,omitempty"`
	IncludePersonalMem  bool                       `json:"includePersonalMem,omitempty"`
	IsExternalIM        bool                       `json:"isExternalIm,omitempty"`
	IsMultiUserSession  bool                       `json:"isMultiUserSession,omitempty"`
	ClusterID           string                     `json:"clusterId"`
	TemplateKey         string                     `json:"templateKey,omitempty"`
	ImageDigest         string                     `json:"imageDigest,omitempty"`
	InitialSandboxID    string                     `json:"initialSandboxId,omitempty"`
	RetainSandboxOnExit bool                       `json:"retainSandboxOnExit,omitempty"`
	WorkspaceScope      *workspacesync.TenantScope `json:"workspaceScope,omitempty"`
	InitialInputFiles   []WorkspaceInputFileRef    `json:"initialInputFiles,omitempty"`
	Parallelism         int                        `json:"parallelism,omitempty"`
	TimeoutSeconds      int                        `json:"timeoutSeconds,omitempty"`
	WaitTimeoutSeconds  int                        `json:"waitTimeoutSeconds,omitempty"`
	Rework              ReworkPolicy               `json:"rework,omitzero"`
	Nodes               []NodeSpec                 `json:"nodes"`
	Git                 *GitSpec                   `json:"git,omitempty"`
	Automation          *AutomationExecution       `json:"automation,omitempty"`
	Session             *SessionSpec               `json:"session,omitempty"`
}

// AutomationExecution identifies the frozen Automation execution observed by the control plane.
type AutomationExecution struct {
	Digest     string `json:"digest"`
	Generation uint64 `json:"generation"`
}

// RedactedCopy strips any secret-bearing transient fields before JSON persistence.
func (s RunSpec) RedactedCopy() RunSpec {
	out := s
	if s.Automation != nil {
		identity := *s.Automation
		out.Automation = &identity
	}
	if s.Git != nil {
		g := *s.Git
		g.AuthHeader = ""
		out.Git = &g
	}
	if len(s.InitialInputFiles) > 0 {
		out.InitialInputFiles = append([]WorkspaceInputFileRef(nil), s.InitialInputFiles...)
	}
	out.Nodes = make([]NodeSpec, len(s.Nodes))
	for i, n := range s.Nodes {
		n.Env = nil
		n.Model.APIKey = ""
		n.Materialize = nil
		out.Nodes[i] = n
	}
	return out
}

// Validate verifies required structural identifiers on RunSpec.
func (s RunSpec) Validate() error {
	if strings.TrimSpace(s.WorkspaceID) == "" || strings.TrimSpace(s.RunID) == "" {
		return ErrInvalidSpec
	}
	if strings.TrimSpace(s.ClusterID) == "" || len(s.Nodes) == 0 {
		return ErrInvalidSpec
	}
	if s.Domain != DomainAutomation && s.Domain != DomainTask && s.Domain != DomainSession {
		return ErrInvalidSpec
	}
	return nil
}

// ModelUsage records cumulative token counts observed by ModelProxy for a node or run.
type ModelUsage struct {
	InputTokens      uint64 `json:"inputTokens,omitempty"`
	OutputTokens     uint64 `json:"outputTokens,omitempty"`
	CacheReadTokens  uint64 `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens uint64 `json:"cacheWriteTokens,omitempty"`
}

// ArtifactRef records an output or large build artifact stored in S3 BlobSink.
type ArtifactRef struct {
	Path      string `json:"path"`
	ObjectKey string `json:"objectKey"`
	SizeBytes int64  `json:"sizeBytes"`
	SHA256    string `json:"sha256,omitempty"`
}

// NodeResult captures per-node output and execution telemetry.
type NodeResult struct {
	AutomationOutput     automation.Values `json:"automationOutput,omitempty"`
	retryOutput          bool
	recoveryErr          error
	NodeID               string                   `json:"nodeId"`
	Attempt              int                      `json:"attempt"`
	State                string                   `json:"state"`
	WaitingForChildTasks bool                     `json:"waitingForChildTasks,omitempty"`
	PendingApproval      *ToolApprovalRequest     `json:"pendingApproval,omitempty"`
	ExternalWait         *automation.ExternalWait `json:"externalWait,omitempty"`
	ACPSessionID         string                   `json:"acpSessionId,omitempty"`
	OutputText           string                   `json:"outputText,omitempty"`
	Outputs              map[string]string        `json:"outputs,omitempty"`
	Error                string                   `json:"error,omitempty"`
	StartedAt            time.Time                `json:"startedAt,omitzero"`
	FinishedAt           time.Time                `json:"finishedAt,omitzero"`
	Usage                ModelUsage               `json:"usage,omitzero"`
	Artifacts            []ArtifactRef            `json:"artifacts,omitempty"`
}

// NodeSessionState tracks the live ACP session ID and shim PID scoped to one DAG node.
type NodeSessionState struct {
	ACPSessionID string `json:"acpSessionId,omitempty"`
	ShimPID      uint32 `json:"shimPid,omitempty"`
}

// ResumeCommandReceipt records one idempotent stage resume dispatch.
type ResumeCommandReceipt struct {
	CommandID           string `json:"commandId"`
	WorkNodeID          string `json:"workNodeId"`
	ExecutionGeneration uint64 `json:"executionGeneration"`
	RuntimeGeneration   int    `json:"runtimeGeneration"`
	CheckpointID        string `json:"checkpointId"`
	CheckpointSHA256    string `json:"checkpointSha256"`
}

// StageResumeUpdate describes a persisted stage resume transition.
type StageResumeUpdate struct {
	SandboxID           string
	WorkNodeID          string
	ResetNodes          []string
	NextAttempts        map[string]int
	Directive           string
	RuntimeGeneration   int
	ExecutionGeneration uint64
	CheckpointID        string
	CheckpointSHA256    string
	Receipt             ResumeCommandReceipt
}

// RunResult summarizes completed managed run outputs.
type RunResult struct {
	ChildWait              *childInvocationWait            `json:"childWait,omitempty"`
	ReconciliationRequired bool                            `json:"reconciliationRequired,omitempty"`
	DAGRevision            uint64                          `json:"dagRevision,omitempty"`
	NodeDispatches         map[string]nodeDispatch         `json:"nodeDispatches,omitempty"`
	Nodes                  map[string]NodeResult           `json:"nodes,omitempty"`
	RetryUsage             map[string]ModelUsage           `json:"retryUsage,omitempty"`
	NodeAttempts           map[string]int                  `json:"nodeAttempts,omitempty"`
	NodeSessions           map[string]NodeSessionState     `json:"nodeSessions,omitempty"`
	ReworkCounts           map[string]int                  `json:"reworkCounts,omitempty"`
	TotalReworks           int                             `json:"totalReworks,omitempty"`
	ReworkFeedback         map[string]string               `json:"reworkFeedback,omitempty"`
	BundleObjectKey        string                          `json:"bundleObjectKey,omitempty"`
	PendingInput           string                          `json:"pendingInput,omitempty"`
	PendingInputFiles      []WorkspaceInputFileRef         `json:"pendingInputFiles,omitempty"`
	TraceParent            string                          `json:"traceParent,omitempty"`
	Branch                 string                          `json:"branch,omitempty"`
	HeadSHA                string                          `json:"headSha,omitempty"`
	RuntimeGeneration      int                             `json:"runtimeGeneration,omitempty"`
	ExecutionGeneration    uint64                          `json:"executionGeneration,omitempty"`
	CheckpointID           string                          `json:"checkpointId,omitempty"`
	CheckpointSHA256       string                          `json:"checkpointSha256,omitempty"`
	ResumeReceipts         map[string]ResumeCommandReceipt `json:"resumeReceipts,omitempty"`
	StageDirectives        map[string]string               `json:"stageDirectives,omitempty"`
	LastApprovalDecision   *ToolApprovalDecision           `json:"lastApprovalDecision,omitempty"`
	TurnCount              int                             `json:"turnCount,omitempty"`
}

// EffectiveRuntimeGeneration returns the logical runtime generation (at least 1).
func (r RunRecord) EffectiveRuntimeGeneration() int {
	if r.Result.RuntimeGeneration > 0 {
		return r.Result.RuntimeGeneration
	}
	if r.Domain == DomainTask {
		return 1
	}
	return max(r.SandboxIncarnation, 1)
}

// EffectiveExecutionGeneration returns the logical execution generation (at least 1).
func (r RunRecord) EffectiveExecutionGeneration() uint64 {
	if r.Result.ExecutionGeneration > 0 {
		return r.Result.ExecutionGeneration
	}
	return 1
}

// RunRecord represents one persistent row in managed_runs.
type RunRecord struct {
	approvalGrant      toolApprovalGrant
	WorkspaceID        string                     `json:"workspaceId"`
	RunID              string                     `json:"runId"`
	Domain             Domain                     `json:"domain"`
	ClusterID          string                     `json:"clusterId"`
	State              RunState                   `json:"state"`
	LeaseOwner         string                     `json:"leaseOwner,omitempty"`
	LeaseUntil         *time.Time                 `json:"leaseUntil,omitempty"`
	WriterEpoch        uint64                     `json:"writerEpoch"`
	SandboxID          string                     `json:"sandboxId,omitempty"`
	SandboxIncarnation int                        `json:"sandboxIncarnation,omitempty"`
	ACPSessionID       string                     `json:"acpSessionId,omitempty"`
	ShimPID            uint32                     `json:"shimPid,omitempty"`
	CursorSeq          uint64                     `json:"cursorSeq,omitempty"`
	DAGCheckpoint      map[string]dagengine.State `json:"dagCheckpoint,omitempty"`
	Spec               RunSpec                    `json:"spec"`
	Result             RunResult                  `json:"result,omitzero"`
	ErrorMessage       string                     `json:"errorMessage,omitempty"`
	ActiveElapsedMs    int64                      `json:"activeElapsedMs,omitempty"`
	SuspendedAt        *time.Time                 `json:"suspendedAt,omitempty"`
	WaitExpiresAt      *time.Time                 `json:"waitExpiresAt,omitempty"`
	WaitRevision       uint64                     `json:"waitRevision,omitempty"`
	WaitKind           WaitKind                   `json:"waitKind,omitempty"`
	PendingApproval    *ToolApprovalRequest       `json:"pendingApproval,omitempty"`
	CreatedAt          time.Time                  `json:"createdAt"`
	UpdatedAt          time.Time                  `json:"updatedAt"`
}

// SuspendParams describes a fenced external-wait suspension snapshot with accumulated active runtime.
type SuspendParams struct {
	SandboxID       string
	DAGState        map[string]dagengine.State
	Result          RunResult
	ElapsedDeltaMs  int64
	SuspendedAt     time.Time
	WaitExpiresAt   time.Time
	WaitKind        WaitKind
	PendingApproval *ToolApprovalRequest
}

// Checkpoint captures epoch-fenced mutable runtime progress for managed_runs.
type Checkpoint struct {
	SandboxID          string
	SandboxIncarnation int
	ACPSessionID       string
	ShimPID            uint32
	CursorSeq          uint64
	NodeSessions       map[string]NodeSessionState
	DAGState           map[string]dagengine.State
	dagResult          *dagResultCheckpoint
}

// InvocationRecord records one idempotent parent -> child task linkage.
type InvocationRecord struct {
	WorkspaceID    string          `json:"workspaceId"`
	ParentRunID    string          `json:"parentRunId"`
	NodeID         string          `json:"nodeId"`
	Attempt        int             `json:"attempt"`
	IdempotencyKey string          `json:"idempotencyKey"`
	ChildTaskID    string          `json:"childTaskId"`
	State          InvocationState `json:"state"`
	ResultJSON     []byte          `json:"resultJson,omitempty"`
	CreatedAt      time.Time       `json:"createdAt"`
	UpdatedAt      time.Time       `json:"updatedAt"`
}

// LiveEvent represents one in-flight stream frame fanned out before/during S3 segmentation.
type LiveEvent struct {
	WorkspaceID string    `json:"workspaceId"`
	RunID       string    `json:"runId"`
	NodeID      string    `json:"nodeId"`
	Attempt     int       `json:"attempt"`
	Seq         uint64    `json:"seq"`
	Stream      string    `json:"stream"`
	Kind        string    `json:"kind"`
	Payload     []byte    `json:"payload"`
	Timestamp   time.Time `json:"timestamp"`
}

// PromptEventKind identifies a sanitized user or stage prompt recorded at turn start.
const PromptEventKind = "acp.prompt"

// PromptRecordPayload stores the turn prompt submitted to an ACP session.
type PromptRecordPayload struct {
	Prompt    string `json:"prompt"`
	SessionID string `json:"sessionId,omitempty"`
}

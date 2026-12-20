package taskcontract

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"

	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// ConnectorSelection 明确把本人连接绑定到一个 MCP 声明的 slot，不携带凭据或权威 revision。
type ConnectorSelection struct {
	CapabilityID string `json:"capabilityId"`
	Slot         string `json:"slot"`
	ConnectorID  string `json:"connectorId"`
}

type ModelRef struct {
	GatewayID string `json:"gatewayId"`
	Model     string `json:"model"`
}
type TaskDocument struct {
	Kind    string `json:"kind"`
	Role    string `json:"role,omitempty"`
	Title   string `json:"title"`
	Source  string `json:"source"`
	URI     string `json:"uri,omitempty"`
	Version string `json:"version"`
	Content string `json:"content,omitempty"`
}
type WorkItem struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
	Title    string `json:"title"`
	URI      string `json:"uri"`
	Status   string `json:"status"`
}

type TaskStatus string
type StageStatus string

const (
	TaskCreating  TaskStatus = "creating"
	TaskRunning   TaskStatus = "running"
	TaskPaused    TaskStatus = "paused"
	TaskCompleted TaskStatus = "completed"
	TaskFailed    TaskStatus = "failed"
	TaskCanceled  TaskStatus = "canceled"

	StagePending    StageStatus = "pending"
	StageRunning    StageStatus = "running"
	StageCompleted  StageStatus = "completed"
	StageFailed     StageStatus = "failed"
	StageSuperseded StageStatus = "superseded"
)

type CreationPhase string

const (
	CreationAccepted     CreationPhase = "accepted"
	CreationFreezing     CreationPhase = "freezing"
	CreationProvisioning CreationPhase = "provisioning"
	CreationWaitingReady CreationPhase = "waiting_ready"
	CreationStarting     CreationPhase = "starting"
	CreationDone         CreationPhase = "done"
)

type CreationStatus string

const (
	CreationQueued    CreationStatus = "queued"
	CreationRunning   CreationStatus = "running"
	CreationRetrying  CreationStatus = "retrying"
	CreationSucceeded CreationStatus = "succeeded"
	CreationFailed    CreationStatus = "failed"
)

type CreationFailure struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type CreationProgress struct {
	RunID       string           `json:"runId"`
	Status      CreationStatus   `json:"status"`
	Phase       CreationPhase    `json:"phase"`
	Attempt     int              `json:"attempt"`
	AcceptedAt  time.Time        `json:"acceptedAt"`
	UpdatedAt   time.Time        `json:"updatedAt"`
	RetryAt     *time.Time       `json:"retryAt,omitempty"`
	CompletedAt *time.Time       `json:"completedAt,omitempty"`
	Failure     *CreationFailure `json:"failure,omitempty"`
}

type PersonalSubscription struct {
	RuntimeID string `json:"runtimeId"`
	Model     string `json:"model"`
	Prompt    string `json:"prompt"`
	Result    string `json:"result,omitempty"`
	Error     string `json:"error,omitempty"`
}

type Snapshot struct {
	PersonalSubscription           *PersonalSubscription      `json:"personalSubscription,omitempty"`
	Questions                      []uq.Question              `json:"questions,omitempty"`
	ExecutionTarget                ExecutionTarget            `json:"executionTarget,omitempty"`
	TaskID                         string                     `json:"taskId"`
	CreatedByUserID                string                     `json:"createdByUserId,omitempty"`
	WorkspaceID                    string                     `json:"workspaceId"`
	ProjectID                      string                     `json:"projectId,omitempty"`
	Knowledge                      KnowledgeSnapshot          `json:"knowledge,omitempty"`
	PersonalMemory                 PersonalMemorySnapshot     `json:"personalMemory"`
	ProjectMemory                  ProjectMemorySnapshot      `json:"projectMemory"`
	MemoryContribution             *MemoryContributionStatus  `json:"memoryContribution,omitempty"`
	Title                          string                     `json:"title"`
	FlowID                         string                     `json:"flowId"`
	FlowVersion                    string                     `json:"flowVersion"`
	Repository                     string                     `json:"repository"`
	BaseBranch                     string                     `json:"baseBranch"`
	Context                        TaskContext                `json:"context"`
	Model                          ModelSelection             `json:"model"`
	Git                            GitSelection               `json:"git"`
	Runtime                        RuntimeSelection           `json:"runtime"`
	ConnectorSelections            []ConnectorSelection       `json:"connectorSelections,omitempty"`
	ArtifactConfiguration          *artifactruntime.Selection `json:"artifactConfiguration,omitempty"`
	ArtifactConfigurationSnapshots []artifactruntime.Snapshot `json:"artifactConfigurationSnapshots,omitempty"`
	MergeRequest                   *MergeRequestSnapshot      `json:"mergeRequest,omitempty"`
	Status                         TaskStatus                 `json:"status"`
	Creation                       *CreationProgress          `json:"creation,omitempty"`
	RuntimeAvailable               bool                       `json:"runtimeAvailable"`
	RuntimeGeneration              int                        `json:"runtimeGeneration"`
	ExecutionGeneration            int                        `json:"executionGeneration"`
	WorkNodes                      []StageSnapshot            `json:"worknodes"`
	PendingApproval                *PendingApproval           `json:"pendingApproval,omitempty"`

	// LarkConnectionID 只记录显式选择，不保存用户凭据或运行租约。
	LarkConnectionID string `json:"larkConnectionId,omitempty"`
}

type MemoryContributionStatus struct {
	Status    string                     `json:"status"`
	Attempts  uint                       `json:"attempts"`
	Error     string                     `json:"error,omitempty"`
	Disabled  bool                       `json:"disabled"`
	Results   []MemoryContributionResult `json:"results,omitempty"`
	UpdatedAt time.Time                  `json:"updatedAt"`
}

type MemoryContributionResult struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Revision  uint64 `json:"revision"`
	State     string `json:"state"`
	Scope     string `json:"scope"`
	ProjectID string `json:"projectId,omitempty"`
}

type PendingApproval struct {
	ID                  string           `json:"id"`
	WorkNodeID          string           `json:"workNodeId"`
	Attempt             int              `json:"attempt"`
	ExecutionGeneration int              `json:"executionGeneration"`
	Artifact            ArtifactSnapshot `json:"artifact"`
	RequestedAt         time.Time        `json:"requestedAt"`
	ExpiresAt           time.Time        `json:"expiresAt"`
}

func (snapshot Snapshot) Clone() Snapshot {
	if snapshot.PersonalSubscription != nil {
		selection := *snapshot.PersonalSubscription
		snapshot.PersonalSubscription = &selection
	}
	if snapshot.Model.SupportedProtocols != nil {
		snapshot.Model.SupportedProtocols = append([]string{}, snapshot.Model.SupportedProtocols...)
	}
	if snapshot.Model.LocalCLI != nil {
		selection := *snapshot.Model.LocalCLI
		snapshot.Model.LocalCLI = &selection
	}
	snapshot.ConnectorSelections = append([]ConnectorSelection(nil), snapshot.ConnectorSelections...)
	snapshot.ArtifactConfiguration = artifactruntime.CloneSelection(snapshot.ArtifactConfiguration)
	snapshot.ArtifactConfigurationSnapshots = append([]artifactruntime.Snapshot(nil), snapshot.ArtifactConfigurationSnapshots...)
	snapshot.Context = snapshot.Context.Clone()
	snapshot.PersonalMemory = snapshot.PersonalMemory.Clone()
	snapshot.ProjectMemory = snapshot.ProjectMemory.Clone()
	if snapshot.MemoryContribution != nil {
		value := *snapshot.MemoryContribution
		value.Results = append([]MemoryContributionResult(nil), value.Results...)
		snapshot.MemoryContribution = &value
	}
	snapshot.Questions = append([]uq.Question(nil), snapshot.Questions...)
	for index := range snapshot.Questions {
		question := &snapshot.Questions[index]
		question.Schema = append(json.RawMessage(nil), question.Schema...)
		question.Answers = append(json.RawMessage(nil), question.Answers...)
		if question.TaskScope != nil {
			scope := *question.TaskScope
			question.TaskScope = &scope
		}
		if question.AnsweredAt != nil {
			value := *question.AnsweredAt
			question.AnsweredAt = &value
		}
		if question.DeliveredAt != nil {
			value := *question.DeliveredAt
			question.DeliveredAt = &value
		}
		if question.WaitHeartbeatAt != nil {
			value := *question.WaitHeartbeatAt
			question.WaitHeartbeatAt = &value
		}
	}
	snapshot.WorkNodes = append([]StageSnapshot{}, snapshot.WorkNodes...)
	for index := range snapshot.WorkNodes {
		snapshot.WorkNodes[index] = snapshot.WorkNodes[index].Clone()
	}
	if snapshot.MergeRequest != nil {
		mergeRequest := *snapshot.MergeRequest
		snapshot.MergeRequest = &mergeRequest
	}
	if snapshot.PendingApproval != nil {
		pending := *snapshot.PendingApproval
		snapshot.PendingApproval = &pending
	}
	if snapshot.Creation != nil {
		creation := *snapshot.Creation
		if snapshot.Creation.RetryAt != nil {
			retryAt := *snapshot.Creation.RetryAt
			creation.RetryAt = &retryAt
		}
		if snapshot.Creation.Failure != nil {
			failure := *snapshot.Creation.Failure
			creation.Failure = &failure
		}
		snapshot.Creation = &creation
	}
	return snapshot
}

func (snapshot Snapshot) MarshalJSON() ([]byte, error) {
	type snapshotJSON Snapshot
	return json.Marshal(snapshotJSON(snapshot.Clone()))
}

type KnowledgeSnapshot struct {
	ProjectID        string   `json:"projectId,omitempty"`
	KnowledgeBaseIDs []string `json:"knowledgeBaseIds,omitempty"`
	SnapshotID       string   `json:"snapshotId,omitempty"`
	SHA256           string   `json:"sha256,omitempty"`
}
type PersonalMemorySnapshot struct {
	SnapshotID             string                        `json:"snapshotId,omitempty"`
	SHA256                 string                        `json:"sha256,omitempty"`
	RecallEventID          string                        `json:"recallEventId,omitempty"`
	Paused                 bool                          `json:"paused"`
	WorkflowLearningPaused bool                          `json:"workflowLearningPaused"`
	Summary                string                        `json:"summary,omitempty"`
	Profile                *PersonalAgentProfileSnapshot `json:"profile,omitempty"`
	Entries                []PersonalMemoryEntrySnapshot `json:"entries"`
}

// ProjectMemorySnapshot 是按用户、工作区和项目共同限定的冻结正文。
// 它与个人记忆完全分开，运行中的 Task 只能读取此处固定的副本。
type ProjectMemorySnapshot struct {
	SnapshotID  string                       `json:"snapshotId,omitempty"`
	SHA256      string                       `json:"sha256,omitempty"`
	UserID      string                       `json:"userId,omitempty"`
	WorkspaceID string                       `json:"workspaceId,omitempty"`
	ProjectID   string                       `json:"projectId,omitempty"`
	Entries     []ProjectMemoryEntrySnapshot `json:"entries"`
}

type ProjectMemoryEntrySnapshot struct {
	MemoryID  string `json:"memoryId"`
	Revision  uint64 `json:"revision"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	SourceURI string `json:"sourceUri,omitempty"`
}

func (snapshot ProjectMemorySnapshot) Clone() ProjectMemorySnapshot {
	snapshot.Entries = append([]ProjectMemoryEntrySnapshot(nil), snapshot.Entries...)
	return snapshot
}

type PersonalAgentProfileSnapshot struct {
	ProfileID            string   `json:"profileId"`
	Revision             uint64   `json:"revision"`
	Name                 string   `json:"name"`
	Role                 string   `json:"role"`
	BehaviorInstructions string   `json:"behaviorInstructions"`
	LongTermGoals        []string `json:"longTermGoals"`
}
type PersonalMemoryEntrySnapshot struct {
	MemoryID    string `json:"memoryId"`
	Revision    uint64 `json:"revision"`
	Layer       string `json:"layer,omitempty"`
	Category    string `json:"category"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	SourceKind  string `json:"sourceKind"`
	SourceLabel string `json:"sourceLabel"`
	SourceURI   string `json:"sourceUri,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

func (snapshot PersonalMemorySnapshot) Clone() PersonalMemorySnapshot {
	snapshot.Entries = append([]PersonalMemoryEntrySnapshot{}, snapshot.Entries...)
	if snapshot.Profile != nil {
		profile := *snapshot.Profile
		profile.LongTermGoals = append([]string{}, snapshot.Profile.LongTermGoals...)
		snapshot.Profile = &profile
	}
	return snapshot
}

type TaskContext struct {
	Objective      string                 `json:"objective"`
	FlowInputs     map[string]string      `json:"flowInputs"`
	Revision       int                    `json:"revision"`
	FrozenAt       time.Time              `json:"frozenAt"`
	Documents      []TaskDocument         `json:"documents"`
	WorkItems      []WorkItem             `json:"workItems"`
	PersonalMemory PersonalMemorySnapshot `json:"personalMemory"`
	ProjectMemory  ProjectMemorySnapshot  `json:"projectMemory"`
}

func (taskContext TaskContext) Clone() TaskContext {
	taskContext.FlowInputs = cloneStringMap(taskContext.FlowInputs)
	taskContext.Documents = append([]TaskDocument{}, taskContext.Documents...)
	taskContext.WorkItems = append([]WorkItem{}, taskContext.WorkItems...)
	taskContext.PersonalMemory = taskContext.PersonalMemory.Clone()
	taskContext.ProjectMemory = taskContext.ProjectMemory.Clone()
	return taskContext
}

func (taskContext TaskContext) MarshalJSON() ([]byte, error) {
	type taskContextJSON TaskContext
	return json.Marshal(taskContextJSON(taskContext.Clone()))
}

func cloneStringMap(source map[string]string) map[string]string {
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

type ModelSelection struct {
	Composer            *agentbotv1.ComposerSelection        `json:"composer,omitempty"`
	Source              string                               `json:"source,omitempty"`
	LocalCLI            *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	GatewayID           string                               `json:"gatewayId"`
	GatewayRevision     uint64                               `json:"gatewayRevision"`
	CredentialRevision  uint64                               `json:"credentialRevision"`
	CredentialSource    string                               `json:"credentialSource,omitempty"`
	Profile             string                               `json:"profile"`
	ProviderID          string                               `json:"providerId"`
	ModelID             string                               `json:"modelId"`
	Protocol            string                               `json:"protocol"`
	SupportedProtocols  []string                             `json:"supportedProtocols,omitempty"`
	ContextWindowTokens int                                  `json:"contextWindowTokens,omitempty"`
	MaxOutputTokens     int                                  `json:"maxOutputTokens,omitempty"`
	InputModalities     []string                             `json:"inputModalities,omitempty"`
	Pricing             llmcost.Snapshot                     `json:"pricing"`
}
type GitSelection struct {
	ConnectorID         string `json:"connectorId"`
	ConnectorRevision   uint64 `json:"connectorRevision"`
	CredentialRevision  uint64 `json:"credentialRevision"`
	Provider            string `json:"provider"`
	RepositoryAuthority string `json:"repositoryAuthority"`
	BaseRevision        string `json:"baseRevision"`
}
type RuntimeSelection struct {
	Revision            uint64 `json:"revision"`
	RunnerImage         string `json:"runnerImage"`
	CPURequestMillis    int    `json:"cpuRequestMillis"`
	MemoryRequestMiB    int    `json:"memoryRequestMiB"`
	CPULimitMillis      int    `json:"cpuLimitMillis"`
	MemoryLimitMiB      int    `json:"memoryLimitMiB"`
	MaxRetentionSeconds int64  `json:"maxRetentionSeconds"`
	ProviderInstanceID  string `json:"providerInstanceId,omitempty"`
}

// StageAgentSnapshot is the non-secret execution identity frozen for a WorkNode.
// It deliberately excludes gateway addresses, credential references, platform
// system instructions, and capability transport details while retaining the
// user-facing WorkNode prompt and non-secret Subagent execution plan.
type StageAgentSnapshot struct {
	EmployeeID string                    `json:"employeeId,omitempty"`
	Model      StageAgentModelSnapshot   `json:"model"`
	Runtime    StageAgentRuntimeSnapshot `json:"runtime"`
	Prompt     string                    `json:"prompt,omitempty"`
	Subagents  []StageSubagentSnapshot   `json:"subagents,omitempty"`
	Skills     []StageCapabilitySnapshot `json:"skills"`
	MCP        []StageCapabilitySnapshot `json:"mcp"`
}

type StageAgentModelSnapshot struct {
	ProviderID string `json:"providerId"`
	ModelID    string `json:"modelId"`
	Profile    string `json:"profile,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
}

type StageAgentRuntimeSnapshot struct {
	Driver          string `json:"driver"`
	ID              string `json:"id"`
	DisplayName     string `json:"displayName"`
	Version         string `json:"version"`
	Adapter         string `json:"adapter"`
	AdapterVersion  string `json:"adapterVersion"`
	ProtocolVersion uint32 `json:"protocolVersion"`
}

type StageCapabilitySnapshot struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type StageSubagentSnapshot struct {
	Name               string                    `json:"name"`
	Description        string                    `json:"description,omitempty"`
	Prompt             string                    `json:"prompt,omitempty"`
	ModelInheritFrom   string                    `json:"modelInheritFrom,omitempty"`
	RuntimeInheritFrom string                    `json:"runtimeInheritFrom,omitempty"`
	Skills             []StageCapabilitySnapshot `json:"skills,omitempty"`
	MCP                []string                  `json:"mcp,omitempty"`
}

func (agent StageAgentSnapshot) Clone() StageAgentSnapshot {
	agent.Skills = append([]StageCapabilitySnapshot(nil), agent.Skills...)
	agent.MCP = append([]StageCapabilitySnapshot(nil), agent.MCP...)
	agent.Subagents = append([]StageSubagentSnapshot(nil), agent.Subagents...)
	for index := range agent.Subagents {
		agent.Subagents[index].Skills = append([]StageCapabilitySnapshot(nil), agent.Subagents[index].Skills...)
		agent.Subagents[index].MCP = append([]string(nil), agent.Subagents[index].MCP...)
	}
	return agent
}

func (agent StageAgentSnapshot) Recorded() bool {
	return agent.Model.ModelID != "" || agent.Runtime.ID != ""
}

type StageSnapshot struct {
	ID           string                 `json:"id"`
	Title        string                 `json:"title"`
	DependsOn    []string               `json:"dependsOn,omitempty"`
	Inputs       []string               `json:"inputs,omitempty"`
	Outputs      []string               `json:"outputs,omitempty"`
	Status       StageStatus            `json:"status"`
	Attempt      int                    `json:"attempt"`
	Generation   int                    `json:"generation"`
	Git          GitSelection           `json:"git,omitempty"`
	Directive    *ResumeDirective       `json:"resumeDirective,omitempty"`
	Attempts     []StageAttemptSnapshot `json:"attempts,omitempty"`
	Artifacts    []ArtifactSnapshot     `json:"artifacts,omitempty"`
	Result       string                 `json:"result,omitempty"`
	Failure      string                 `json:"failure,omitempty"`
	CodeRevision string                 `json:"codeRevision,omitempty"`
	Agent        StageAgentSnapshot     `json:"agent,omitempty"`
}

func (worknode StageSnapshot) Clone() StageSnapshot {
	worknode.DependsOn = append([]string(nil), worknode.DependsOn...)
	worknode.Inputs = append([]string(nil), worknode.Inputs...)
	worknode.Outputs = append([]string(nil), worknode.Outputs...)
	worknode.Artifacts = append([]ArtifactSnapshot(nil), worknode.Artifacts...)
	worknode.Agent = worknode.Agent.Clone()
	if worknode.Directive != nil {
		directive := *worknode.Directive
		worknode.Directive = &directive
	}
	worknode.Attempts = append([]StageAttemptSnapshot(nil), worknode.Attempts...)
	for index := range worknode.Attempts {
		worknode.Attempts[index].Artifacts = append([]ArtifactSnapshot(nil), worknode.Attempts[index].Artifacts...)
		if worknode.Attempts[index].Directive != nil {
			directive := *worknode.Attempts[index].Directive
			worknode.Attempts[index].Directive = &directive
		}
	}
	return worknode
}

type StageAttemptSnapshot struct {
	Attempt      int                `json:"attempt"`
	Generation   int                `json:"generation"`
	Status       StageStatus        `json:"status"`
	Superseded   bool               `json:"superseded,omitempty"`
	Git          GitSelection       `json:"git,omitempty"`
	Directive    *ResumeDirective   `json:"resumeDirective,omitempty"`
	Artifacts    []ArtifactSnapshot `json:"artifacts,omitempty"`
	Result       string             `json:"result,omitempty"`
	Failure      string             `json:"failure,omitempty"`
	CodeRevision string             `json:"codeRevision,omitempty"`
}

type TaskDiffChunk struct {
	WorkNodeID   string `json:"workNodeId"`
	BaseRevision string `json:"baseRevision"`
	Revision     string `json:"revision"`
	Offset       int64  `json:"offset"`
	Data         string `json:"data"`
	NextOffset   int64  `json:"nextOffset"`
	Done         bool   `json:"done"`
}

type ResumeDirective struct {
	ID               string    `json:"id"`
	TargetWorkNodeID string    `json:"targetWorkNodeId"`
	Text             string    `json:"text,omitempty"`
	TextSHA256       string    `json:"textSha256,omitempty"`
	TextSize         int64     `json:"textSize,omitempty"`
	Markdown         string    `json:"markdown,omitempty"`
	MarkdownSHA256   string    `json:"markdownSha256,omitempty"`
	MarkdownSize     int64     `json:"markdownSize,omitempty"`
	Filename         string    `json:"filename,omitempty"`
	CreatedBy        string    `json:"createdBy"`
	CreatedAt        time.Time `json:"createdAt"`
}

func (directive ResumeDirective) Validate(targetWorkNodeID string) error {
	if strings.TrimSpace(directive.ID) == "" || directive.TargetWorkNodeID != targetWorkNodeID || strings.TrimSpace(directive.CreatedBy) == "" || directive.CreatedAt.IsZero() {
		return ErrStageNotResumable
	}
	textSize, markdownSize := int64(len([]byte(directive.Text))), int64(len([]byte(directive.Markdown)))
	if textSize > MaxResumeDirectiveTextBytes || markdownSize > MaxResumeDirectiveMarkdownBytes || directive.Text == "" && directive.Markdown == "" {
		return ErrStageNotResumable
	}
	if directive.Text != "" && (directive.TextSize != textSize || directive.TextSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(directive.Text)))) {
		return ErrStageNotResumable
	}
	if directive.Markdown != "" && (directive.Filename == "" || filepath.Base(directive.Filename) != directive.Filename || directive.Filename == "." || directive.Filename == ".." || directive.MarkdownSize != markdownSize || directive.MarkdownSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(directive.Markdown)))) {
		return ErrStageNotResumable
	}
	return nil
}

type ResumeStageInput struct {
	CommandID                   string `json:"-"`
	WorkspaceID                 string `json:"workspaceId"`
	TaskID                      string `json:"taskId"`
	WorkNodeID                  string `json:"workNodeId"`
	ExpectedExecutionGeneration uint64 `json:"expectedExecutionGeneration"`
	ExpectedAttempt             int    `json:"expectedAttempt"`
	ExpectedSessionID           string `json:"expectedSessionId"`
	ExpectedRuntimeGeneration   int    `json:"expectedRuntimeGeneration"`
	CreatedByUserID             string `json:"-"`
	Text                        string `json:"text,omitempty"`
	Markdown                    string `json:"markdown,omitempty"`
	Filename                    string `json:"filename,omitempty"`
	ConfirmSideEffects          bool   `json:"confirmSideEffects,omitempty"`
}

type CompletionApprovalDecision string

const (
	CompletionApprovalApprove        CompletionApprovalDecision = "approve"
	CompletionApprovalRequestChanges CompletionApprovalDecision = "request_changes"
	CompletionApprovalReject         CompletionApprovalDecision = "reject"
)

type CompletionApprovalInput struct {
	ExpectedArtifactDigest      string                     `json:"expectedArtifactDigest,omitempty"`
	ExpectedRequestedAt         time.Time                  `json:"expectedRequestedAt,omitempty"`
	ExpectedWorkNodeID          string                     `json:"expectedWorkNodeId,omitempty"`
	WorkspaceID                 string                     `json:"workspaceId"`
	TaskID                      string                     `json:"taskId"`
	ApprovalID                  string                     `json:"approvalId"`
	RequestedByUserID           string                     `json:"-"`
	IdempotencyKey              string                     `json:"idempotencyKey"`
	ExpectedExecutionGeneration uint64                     `json:"expectedExecutionGeneration"`
	Decision                    CompletionApprovalDecision `json:"decision"`
	Reason                      string                     `json:"reason,omitempty"`
}

type RestoreRequest struct {
	WorkspaceID       string
	TaskID            string
	SnapshotID        string
	RequestedByUserID string
	IdempotencyKey    string
}
type ArtifactSnapshot struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type MergeRequestSnapshot struct {
	Provider string `json:"provider"`
	Branch   string `json:"branch"`
	URL      string `json:"url"`
	Number   int    `json:"number"`
}
type EventContentRef struct {
	ID           string `json:"id"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	PreviewBytes int    `json:"previewBytes"`
}
type Event struct {
	Seq              uint64            `json:"seq"`
	SchemaVersion    uint32            `json:"schemaVersion,omitempty"`
	TaskID           string            `json:"taskId"`
	Type             string            `json:"type"`
	WorkNodeID       string            `json:"workNodeId,omitempty"`
	SessionID        string            `json:"sessionId,omitempty"`
	Message          string            `json:"message,omitempty"`
	Content          *EventContentRef  `json:"content,omitempty"`
	Summary          string            `json:"summary,omitempty"`
	ToolName         string            `json:"toolName,omitempty"`
	ToolCallID       string            `json:"toolCallId,omitempty"`
	Attempt          int               `json:"attempt,omitempty"`
	DurationMS       int64             `json:"durationMs,omitempty"`
	InputTokens      int64             `json:"inputTokens,omitempty"`
	OutputTokens     int64             `json:"outputTokens,omitempty"`
	ReasoningTokens  int64             `json:"reasoningTokens,omitempty"`
	CacheReadTokens  int64             `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64             `json:"cacheWriteTokens,omitempty"`
	ProviderID       string            `json:"providerId,omitempty"`
	ModelID          string            `json:"modelId,omitempty"`
	Cost             llmcost.Breakdown `json:"cost"`
	Runtime          string            `json:"runtime,omitempty"`
	AgentName        string            `json:"agentName,omitempty"`
	Data             json.RawMessage   `json:"data,omitempty"`
	Snapshot         *Snapshot         `json:"snapshot,omitempty"`
	At               time.Time         `json:"at"`
}
type Subscription struct {
	ID      string
	Backlog []Event
	Events  <-chan Event
}
type EventContentChunk struct {
	ID         string `json:"id"`
	Offset     int64  `json:"offset"`
	Data       string `json:"data"`
	NextOffset int64  `json:"nextOffset"`
	Size       int64  `json:"size"`
	Done       bool   `json:"done"`
}
type StageFileScope string

const (
	StageFileCode                   StageFileScope = "code"
	StageFileArtifact               StageFileScope = "artifact"
	MaxResumeDirectiveTextBytes                    = 64 << 10
	MaxResumeDirectiveMarkdownBytes                = 256 << 10
	MaxEventContentPage                            = 64 << 10
	MaxStageFilePage                               = 64 << 10
)

type StageFile struct {
	Path            string `json:"path"`
	Name            string `json:"name"`
	Size            int64  `json:"size"`
	Digest          string `json:"digest"`
	DigestAlgorithm string `json:"digestAlgorithm"`
	MediaType       string `json:"mediaType"`
	Text            bool   `json:"text"`
}
type StageFileList struct {
	WorkNodeID string         `json:"workNodeId"`
	Scope      StageFileScope `json:"scope"`
	Revision   string         `json:"revision,omitempty"`
	Files      []StageFile    `json:"files"`
}
type StageFileChunk struct {
	StageFile
	WorkNodeID string         `json:"workNodeId"`
	Scope      StageFileScope `json:"scope"`
	Revision   string         `json:"revision,omitempty"`
	Offset     int64          `json:"offset"`
	NextOffset int64          `json:"nextOffset"`
	DataBase64 string         `json:"dataBase64"`
	Done       bool           `json:"done"`
}
type RuntimeInstance struct {
	RuntimeID           string             `json:"runtimeId"`
	TaskID              string             `json:"taskId"`
	WorkspaceID         string             `json:"workspaceId"`
	TaskTitle           string             `json:"taskTitle"`
	State               string             `json:"state"`
	TaskStatus          TaskStatus         `json:"taskStatus,omitempty"`
	ProviderPhase       sandbox.Phase      `json:"providerPhase,omitempty"`
	Ready               bool               `json:"ready"`
	ReasonCode          sandbox.ReasonCode `json:"reasonCode,omitempty"`
	ProviderID          string             `json:"providerId,omitempty"`
	ProviderInstanceID  string             `json:"providerInstanceId,omitempty"`
	SandboxType         string             `json:"sandboxType,omitempty"`
	SandboxTypeVersion  string             `json:"sandboxTypeVersion,omitempty"`
	OwnerUserID         string             `json:"ownerUserId,omitempty"`
	SpecDigest          sandbox.SpecDigest `json:"specDigest,omitempty"`
	RuntimeGeneration   int                `json:"runtimeGeneration"`
	ExecutionGeneration int                `json:"executionGeneration"`
	CurrentStage        *RuntimeStage      `json:"currentStage,omitempty"`
	Runtime             RuntimeSelection   `json:"runtime"`
	CreatedAt           time.Time          `json:"createdAt"`
	TerminalAt          *time.Time         `json:"terminalAt,omitempty"`
	RetainUntil         *time.Time         `json:"retainUntil,omitempty"`
}
type RuntimeStage struct {
	ID      string      `json:"id"`
	Title   string      `json:"title"`
	Status  StageStatus `json:"status"`
	Attempt int         `json:"attempt"`
}
type FrozenRuntime struct {
	TaskID            string                    `json:"taskId"`
	WorkspaceID       string                    `json:"workspaceId"`
	Runtime           RuntimeSelection          `json:"runtime"`
	Selection         *sandboxcatalog.Selection `json:"selection,omitempty"`
	SandboxSpecDigest sandbox.SpecDigest        `json:"sandboxSpecDigest,omitempty"`
	Toolchain         toolchain.Lock            `json:"toolchain,omitempty"`
	ToolchainDigest   string                    `json:"toolchainDigest,omitempty"`
}
type ObservabilityReport = observability.Report
type SnapshotRecord = runtimesnapshot.SnapshotRecord

type ObservabilityRunDetail struct {
	Run    observabilityrun.Run `json:"run"`
	Report observability.Report `json:"report"`
	Error  string               `json:"error,omitempty"`
}

type RecoveryOperation struct {
	CommandID          string          `json:"commandId"`
	TaskID             string          `json:"taskId"`
	Status             string          `json:"status"`
	ExpectedGeneration uint64          `json:"expectedGeneration"`
	Receipt            json.RawMessage `json:"receipt,omitempty"`
	Failure            string          `json:"failure,omitempty"`
}

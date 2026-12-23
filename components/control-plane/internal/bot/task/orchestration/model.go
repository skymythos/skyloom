package remotetask

import (
	"context"
	"errors"
	"time"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/requirement"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

var (
	ErrTaskNotFound                   = taskcontract.ErrTaskNotFound
	ErrStageNotRunning                = taskcontract.ErrStageNotRunning
	ErrStageNotRestartable            = taskcontract.ErrStageNotRestartable
	ErrStageNotResumable              = taskcontract.ErrStageNotResumable
	ErrResumeBlocked                  = taskcontract.ErrResumeBlocked
	ErrSideEffectConfirmationRequired = taskcontract.ErrSideEffectConfirmationRequired
	ErrEventContentNotFound           = taskcontract.ErrEventContentNotFound
	ErrInvalidEventContent            = taskcontract.ErrInvalidEventContent
	ErrStageFileNotFound              = taskcontract.ErrStageFileNotFound
	ErrStageFilesUnavailable          = taskcontract.ErrStageFilesUnavailable
	ErrInvalidStageFile               = taskcontract.ErrInvalidStageFile
	ErrRestoreUnavailable             = taskcontract.ErrRestoreUnavailable
	ErrRestoreConflict                = taskcontract.ErrRestoreConflict
	ErrRuntimeArchiveInvalid          = errors.New("invalid runtime archive")
	ErrRuntimeArchiveAssigned         = errors.New("runner already owns a task")
	ErrTaskCreationConflict           = taskcontract.ErrTaskCreationConflict
	ErrTaskCreationNotRetryable       = taskcontract.ErrTaskCreationNotRetryable
	ErrInvalidIDEIntent               = errors.New("invalid Agent IDE intent")
)

const (
	MaxResumeDirectiveTextBytes     = taskcontract.MaxResumeDirectiveTextBytes
	MaxResumeDirectiveMarkdownBytes = taskcontract.MaxResumeDirectiveMarkdownBytes
)

type TaskStatus = taskcontract.TaskStatus

const (
	TaskCreating  = taskcontract.TaskCreating
	TaskRunning   = taskcontract.TaskRunning
	TaskPaused    = taskcontract.TaskPaused
	TaskCompleted = taskcontract.TaskCompleted
	TaskFailed    = taskcontract.TaskFailed
	TaskCanceled  = taskcontract.TaskCanceled
)

type StageStatus = taskcontract.StageStatus

const (
	StagePending    = taskcontract.StagePending
	StageRunning    = taskcontract.StageRunning
	StageCompleted  = taskcontract.StageCompleted
	StageFailed     = taskcontract.StageFailed
	StageSuperseded = taskcontract.StageSuperseded
)

// ModelResolver 按已授权用户解析模型及其私有凭据；userID 必须与 context 中的主体一致。
type ModelResolver func(ctx context.Context, userID string, reference llmgateway.ModelRef) (llmgateway.ResolvedModel, error)
type ArtifactConfigurationResolver func(context.Context, CreateRequest, string, artifactruntime.Selection) (artifactruntime.Payload, error)

type CreateRequest struct {
	CreationSource                 *taskcontract.TaskCreationSource     `json:"creationSource,omitempty"`
	ExecutionTarget                taskcontract.ExecutionTarget         `json:"executionTarget,omitempty"`
	IdempotencyKey                 string                               `json:"idempotencyKey"`
	RequirementText                string                               `json:"requirementText,omitempty"`
	TaskID                         string                               `json:"taskId,omitempty"`
	WorkspaceID                    string                               `json:"workspaceId"`
	ProjectID                      string                               `json:"projectId,omitempty"`
	KnowledgeSnapshotID            string                               `json:"knowledgeSnapshotId,omitempty"`
	KnowledgeSnapshotSHA256        string                               `json:"knowledgeSnapshotSha256,omitempty"`
	PersonalMemory                 PersonalMemorySnapshot               `json:"personalMemory"`
	ProjectMemory                  ProjectMemorySnapshot                `json:"projectMemory"`
	Title                          string                               `json:"title"`
	FlowID                         string                               `json:"flowId"`
	FlowVersion                    string                               `json:"flowVersion"`
	FrozenFlow                     *flowplanner.Snapshot                `json:"frozenFlow,omitempty"`
	ExecutableFlow                 *ExecutableFlow                      `json:"executableFlow,omitempty"`
	Repository                     string                               `json:"repository"`
	BaseBranch                     string                               `json:"baseBranch"`
	FlowInputs                     map[string]string                    `json:"flowInputs,omitempty"`
	FrozenAt                       time.Time                            `json:"frozenAt,omitempty"`
	ModelRef                       llmgateway.ModelRef                  `json:"modelRef"`
	ModelSource                    string                               `json:"modelSource,omitempty"`
	PersonalProviderModel          bool                                 `json:"personalProviderModel,omitempty"` // 仅记录普通 Task 入口已授权的官方模型用途。
	LocalCLI                       *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	Git                            GitSelection                         `json:"git,omitempty"`
	Runtime                        RuntimeSelection                     `json:"runtime,omitempty"`
	Documents                      []TaskDocument                       `json:"documents"`
	WorkItems                      []WorkItem                           `json:"workItems"`
	KnowledgeBaseIDs               []string                             `json:"knowledgeBaseIds,omitempty"`
	RequirementSnapshot            *requirement.Snapshot                `json:"requirementSnapshot,omitempty"`
	CreatedByUserID                string                               `json:"createdByUserId,omitempty"`
	RuntimeClass                   string                               `json:"runtimeClass,omitempty"`
	RuntimeSize                    string                               `json:"runtimeSize,omitempty"`
	WorkloadID                     string                               `json:"workloadId,omitempty"`
	ConnectorSelections            []taskcontract.ConnectorSelection    `json:"connectorSelections,omitempty"`
	ArtifactConfiguration          *artifactruntime.Selection           `json:"artifactConfiguration,omitempty"`
	ArtifactConfigurationSnapshots []artifactruntime.Snapshot           `json:"artifactConfigurationSnapshots,omitempty"`

	// PlanningModelProtocols 来自同一次网关解析；仅供规划时重算能力版本。
	PlanningModelProtocols []runnerv1.ModelProtocol                       `json:"-"`
	ExecutionCapabilities  *executionmanifest.ExecutionCapabilitySnapshot `json:"executionCapabilities,omitempty"`

	// LarkConnectionID 只记录显式选择，不保存用户凭据或运行租约。
	LarkConnectionID string `json:"larkConnectionId,omitempty"`
}

type CreationPhase = taskcontract.CreationPhase

const (
	CreationPhaseAccepted     = taskcontract.CreationAccepted
	CreationPhaseFreezing     = taskcontract.CreationFreezing
	CreationPhaseProvisioning = taskcontract.CreationProvisioning
	CreationPhaseWaitingReady = taskcontract.CreationWaitingReady
	CreationPhaseStarting     = taskcontract.CreationStarting
	CreationPhaseDone         = taskcontract.CreationDone
)

type CreationFailure = taskcontract.CreationFailure
type CreationProgress = taskcontract.CreationProgress

type PublishConfig struct {
	GitToken     string `json:"gitToken"`
	Provider     string `json:"provider,omitempty"`
	BaseURL      string `json:"baseUrl,omitempty"`
	APIBaseURL   string `json:"apiBaseUrl,omitempty"`
	ProxyAddress string `json:"proxyAddress,omitempty"`
	ProxyUser    string `json:"proxyUser,omitempty"`
	ProxyToken   string `json:"proxyToken,omitempty"`
}

type ResumeStageInput = taskcontract.ResumeStageInput
type GitSelection = taskcontract.GitSelection
type RuntimeSelection = taskcontract.RuntimeSelection
type ModelSelection = taskcontract.ModelSelection
type StageAgentSnapshot = taskcontract.StageAgentSnapshot
type StageAgentModelSnapshot = taskcontract.StageAgentModelSnapshot
type StageAgentRuntimeSnapshot = taskcontract.StageAgentRuntimeSnapshot
type StageCapabilitySnapshot = taskcontract.StageCapabilitySnapshot
type StageSubagentSnapshot = taskcontract.StageSubagentSnapshot
type PersonalMemorySnapshot = taskcontract.PersonalMemorySnapshot
type ProjectMemorySnapshot = taskcontract.ProjectMemorySnapshot
type ProjectMemoryEntrySnapshot = taskcontract.ProjectMemoryEntrySnapshot
type PersonalAgentProfileSnapshot = taskcontract.PersonalAgentProfileSnapshot
type PersonalMemoryEntrySnapshot = taskcontract.PersonalMemoryEntrySnapshot

type ExecutableFlow struct {
	WorkNodes []ExecutableStage `json:"worknodes"`
}

type ExecutableStage struct {
	EmployeeID         string                                  `json:"employeeId,omitempty"`
	ID                 string                                  `json:"id"`
	Title              string                                  `json:"title"`
	Prompt             string                                  `json:"prompt,omitempty"`
	Model              string                                  `json:"model,omitempty"`
	DependsOn          []string                                `json:"dependsOn,omitempty"`
	Inputs             []string                                `json:"inputs,omitempty"`
	Outputs            []string                                `json:"outputs"`
	OutputContracts    map[string]flowspec.ArtifactContract    `json:"outputContracts,omitempty"`
	CompletionApproval *flowspec.CompletionApproval            `json:"completionApproval,omitempty"`
	UnitGate           *UnitGate                               `json:"unitGate,omitempty"`
	Timeout            time.Duration                           `json:"-"`
	PromoteChanges     bool                                    `json:"promoteChanges,omitempty"`
	AgentRuntime       executionmanifest.AgentRuntime          `json:"agentRuntime,omitempty"`
	Hooks              []executionmanifest.RuntimeHook         `json:"hooks,omitempty"`
	Subagents          []executionmanifest.Subagent            `json:"subagents,omitempty"`
	AttemptBudget      executionmanifest.AttemptBudget         `json:"attemptBudget,omitempty"`
	Interaction        executionmanifest.Interaction           `json:"interaction,omitempty"`
	Environment        []executionmanifest.EnvironmentVariable `json:"environment,omitempty"`
	Caches             []executionmanifest.VersionReference    `json:"caches,omitempty"`
}

type UnitGate struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

type TaskDocument = taskcontract.TaskDocument
type WorkItem = taskcontract.WorkItem
type KnowledgeSnapshot = taskcontract.KnowledgeSnapshot
type TaskContext = taskcontract.TaskContext
type ResumeDirective = taskcontract.ResumeDirective
type ArtifactSnapshot = taskcontract.ArtifactSnapshot
type StageSnapshot = taskcontract.StageSnapshot
type StageAttemptSnapshot = taskcontract.StageAttemptSnapshot
type MergeRequestSnapshot = taskcontract.MergeRequestSnapshot
type TaskSnapshot = taskcontract.Snapshot
type MemoryContributionStatus = taskcontract.MemoryContributionStatus

type TaskEvent = taskcontract.Event
type ContentRef = taskcontract.EventContentRef
type TaskSubscription = taskcontract.Subscription
type EventContentChunk = taskcontract.EventContentChunk
type StageFileScope = taskcontract.StageFileScope

const (
	StageFileCode     = taskcontract.StageFileCode
	StageFileArtifact = taskcontract.StageFileArtifact
)

type StageFile = taskcontract.StageFile
type StageFileList = taskcontract.StageFileList
type StageFileChunk = taskcontract.StageFileChunk

type RuntimeArchiveManifest struct {
	Version             int       `json:"version"`
	TaskID              string    `json:"taskId"`
	WorkspaceID         string    `json:"workspaceId"`
	RuntimeGeneration   int       `json:"runtimeGeneration"`
	ExecutionGeneration int       `json:"executionGeneration"`
	CreatedAt           time.Time `json:"createdAt"`
}

type ImportRuntimeArchiveRequest struct {
	SnapshotID              string
	SourceManifest          RuntimeArchiveManifest
	TargetRuntimeGeneration int
}

type RunnerDialer func(endpoint, token string) (runnerport.Client, error)
type RunnerAccessDialer func(access sandbox.RunnerAccess, token string) (runnerport.Client, error)

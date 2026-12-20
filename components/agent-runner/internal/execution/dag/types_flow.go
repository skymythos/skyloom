package dagrun

import (
	"context"
	"encoding/json"
	"maps"
	"time"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type TaskStatus string

const (
	TaskRunning   TaskStatus = "running"
	TaskPaused    TaskStatus = "paused"
	TaskCompleted TaskStatus = "completed"
	TaskFailed    TaskStatus = "failed"
	TaskCanceled  TaskStatus = "canceled"
)

type StageStatus string

const (
	StagePending   StageStatus = "pending"
	StageRunning   StageStatus = "running"
	StageCompleted StageStatus = "completed"
	StageFailed    StageStatus = "failed"
	// StageSuperseded identifies an immutable attempt that was intentionally
	// replaced by a newer execution generation. It is not a failure.
	StageSuperseded StageStatus = "superseded"
)

const (
	MaxResumeDirectiveTextBytes     = 64 << 10
	MaxResumeDirectiveMarkdownBytes = 1 << 20
)

type Stage struct {
	Environment []executionmanifest.EnvironmentVariable `json:"environment,omitempty"`
	Hooks       []executionmanifest.RuntimeHook         `json:"hooks,omitempty"`
	ID          string                                  `json:"id"`
	Title       string                                  `json:"title"`
	// Prompt and Model are frozen by Task Preflight for generated Flows. They
	// travel with the executable DAG instead of being looked up at execution.
	Prompt             string                      `json:"prompt,omitempty"`
	Model              string                      `json:"model,omitempty"`
	DependsOn          []string                    `json:"dependsOn,omitempty"`
	Inputs             []string                    `json:"inputs,omitempty"`
	Outputs            []string                    `json:"outputs"`
	OutputContracts    map[string]ArtifactContract `json:"outputContracts,omitempty"`
	UnitGate           *UnitGate                   `json:"unitGate,omitempty"`
	Timeout            time.Duration               `json:"timeout,omitempty"`
	PromoteChanges     bool                        `json:"promoteChanges,omitempty"`
	AgentRuntime       AgentRuntimeSelection       `json:"agentRuntime"`
	Skills             []VersionReference          `json:"skills,omitempty"`
	MCPServers         []MCPServer                 `json:"mcpServers,omitempty"`
	ModelSelection     ModelSelection              `json:"modelSelection"`
	MaxAttempts        int                         `json:"maxAttempts,omitempty"`
	CompletionApproval *CompletionApproval         `json:"completionApproval,omitempty"`
}

type VersionReference struct{ Name, Version string }
type MCPServer = executionmanifest.MCPServer

// ArtifactContract is the executable copy of a Flow output contract. The
// contract is already frozen by Task Preflight; the Runner only validates it.
type ArtifactContract struct {
	MediaType    string `json:"mediaType,omitempty"`
	SchemaRef    string `json:"schemaRef,omitempty"`
	SchemaDigest string `json:"schemaDigest,omitempty"`
	GateKind     string `json:"gateKind,omitempty"`
	Required     bool   `json:"required"`
}

type AgentRuntimeSelection struct {
	RuntimeID       string `json:"runtimeId"`
	AdapterVersion  string `json:"adapterVersion"`
	AgentVersion    string `json:"agentVersion,omitempty"`
	ProtocolVersion uint32 `json:"protocolVersion"`
}

type UnitGate struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

type Flow struct {
	WorkNodes []Stage        `json:"worknodes"`
	Recovery  RecoveryPolicy `json:"recovery"`
}

type RecoveryPolicy struct {
	MaxAttemptsPerStage      int `json:"maxAttemptsPerStage"`
	MaxRetriesPerAttempt     int `json:"maxRetriesPerAttempt"`
	MaxReworksPerTarget      int `json:"maxReworksPerTarget"`
	MaxTotalReworks          int `json:"maxTotalReworks"`
	MaxGateRepairsPerAttempt int `json:"maxGateRepairsPerAttempt"`
}

type CompletionApproval struct {
	Artifact  string        `json:"artifact"`
	Timeout   time.Duration `json:"timeout"`
	OnTimeout string        `json:"onTimeout"`
}

func (flow Flow) Clone() Flow {
	cloned := Flow{WorkNodes: make([]Stage, len(flow.WorkNodes)), Recovery: flow.Recovery}
	for index, stage := range flow.WorkNodes {
		stage.ModelSelection = stage.ModelSelection.Clone()
		stage.DependsOn = append([]string(nil), stage.DependsOn...)
		stage.Inputs = append([]string(nil), stage.Inputs...)
		stage.Outputs = append([]string(nil), stage.Outputs...)
		stage.OutputContracts = cloneArtifactContracts(stage.OutputContracts)
		if stage.UnitGate != nil {
			gate := *stage.UnitGate
			gate.Args = append([]string(nil), gate.Args...)
			stage.UnitGate = &gate
		}
		if stage.CompletionApproval != nil {
			approval := *stage.CompletionApproval
			stage.CompletionApproval = &approval
		}
		stage.Environment = append([]executionmanifest.EnvironmentVariable(nil), stage.Environment...)
		stage.Hooks = append([]executionmanifest.RuntimeHook(nil), stage.Hooks...)
		stage.MCPServers = append([]executionmanifest.MCPServer(nil), stage.MCPServers...)
		for i := range stage.MCPServers {
			if stage.MCPServers[i].Headers == nil {
				continue
			}
			headers := make(map[string]executionmanifest.Header, len(stage.MCPServers[i].Headers))
			maps.Copy(headers, stage.MCPServers[i].Headers)
			stage.MCPServers[i].Headers = headers
		}
		cloned.WorkNodes[index] = stage
	}
	return cloned
}

func cloneArtifactContracts(contracts map[string]ArtifactContract) map[string]ArtifactContract {
	if len(contracts) == 0 {
		return nil
	}
	result := make(map[string]ArtifactContract, len(contracts))
	maps.Copy(result, contracts)
	return result
}

// AskQuestionFunc 接收已绑定的节点调用，返回用户明确决定或生命周期错误。
type AskQuestionFunc func(context.Context, string, string, json.RawMessage) (uq.Question, error)

type RunRequest struct {
	AskQuestion func(context.Context, uq.TaskScope, string, string, json.RawMessage) (uq.Question, error)
	TaskID      string
	// RuntimeGeneration fences Pod-local resources such as ACP bindings and
	// attempt-scoped IDE processes from a superseded Task Pod.
	RuntimeGeneration int
	Flow              Flow
	Metadata          TaskMetadata
	RootDir           string
	WorkDir           string
	PrepareWorkDir    func(context.Context, StageRequest) (string, error)
	FreezeArtifacts   func(context.Context, StageRequest, []ArtifactSnapshot) error
	FreezeWorkDir     func(context.Context, StageRequest) (string, error)
	CompleteWorkDir   func(context.Context, StageRequest) error
	HookDispatcher    HookDispatcher
	OnEvent           func(Event)
	OnSnapshot        func(Snapshot) error
}

// HookDispatcher invokes only platform-published handlers. Its receipts make
// hook completion observable without allowing hook delivery to change an
// already-decided WorkNode outcome.
type HookDispatcher interface {
	Dispatch(context.Context, HookDispatchRequest) []HookReceipt
}

// HookOutboxReplayer redelivers a durably recorded failed Hook. It is kept
// separate from HookDispatcher because only dispatchers with an explicit,
// platform-owned idempotency protocol may replay after a Runner restart.
type HookOutboxReplayer interface {
	HookDispatcher
	Replay(context.Context, HookReplayRequest) HookReceipt
}

type HookDispatchRequest struct {
	TaskID     string
	WorkNodeID string
	Attempt    int
	Phase      string
	Hooks      []executionmanifest.RuntimeHook
}

// HookReplayRequest is reconstructed from the durable event journal. The
// receipt identifies the original platform event; it must never create a new
// event identity while redelivering.
type HookReplayRequest struct {
	TaskID     string
	WorkNodeID string
	Attempt    int
	Receipt    HookReceipt
}

type HookReceipt struct {
	EventID string `json:"eventId"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Phase   string `json:"phase"`
	Timeout string `json:"timeout,omitempty"`
	Outcome string `json:"outcome"`
	Error   string `json:"error,omitempty"`
}

type TaskMetadata struct {
	CreatedByUserID string
	WorkspaceID     string
	ProjectID       string
	Knowledge       KnowledgeSnapshot
	PersonalMemory  PersonalMemorySnapshot
	ProjectMemory   ProjectMemorySnapshot
	Title           string
	FlowID          string
	FlowVersion     string
	Repository      string
	BaseBranch      string
	Context         TaskContext
	Model           ModelSelection
	Git             GitSelection
	Runtime         RuntimeSelection
}

type KnowledgeSnapshot struct {
	ProjectID  string `json:"projectId,omitempty"`
	SnapshotID string `json:"snapshotId,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
}

// PersonalMemorySnapshot is the non-secret, immutable projection selected at
// Task Preflight. It contains only confirmed user memories and a frozen Agent
// Profile revision; the Sandbox receives no long-term write capability.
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

// ProjectMemorySnapshot 是项目三元范围内的冻结副本，不能作为个人偏好使用。
type ProjectMemorySnapshot struct {
	SnapshotID  string
	SHA256      string
	UserID      string
	WorkspaceID string
	ProjectID   string
	Entries     []ProjectMemoryEntrySnapshot
}

type ProjectMemoryEntrySnapshot struct {
	MemoryID  string
	Revision  uint64
	Title     string
	Content   string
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

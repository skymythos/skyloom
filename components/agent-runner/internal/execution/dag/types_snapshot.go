package dagrun

import (
	"context"
	"encoding/json"
	"time"

	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	workspacecheckpoint "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/checkpoint/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

type ResolvedArtifact struct {
	Name          string
	ProducerStage string
	Path          string
	SHA256        string
}

type StageExecutor interface {
	Execute(context.Context, StageRequest) error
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
	Git          GitSelection           `json:"git,omitzero"`
	Directive    *ResumeDirective       `json:"resumeDirective,omitempty"`
	Attempts     []StageAttemptSnapshot `json:"attempts,omitempty"`
	Artifacts    []ArtifactSnapshot     `json:"artifacts,omitempty"`
	Result       string                 `json:"result,omitempty"`
	Failure      string                 `json:"failure,omitempty"`
	CodeRevision string                 `json:"codeRevision,omitempty"`
	Decision     *GateDecision          `json:"decision,omitempty"`
}

// StageAttemptSnapshot preserves completed/failed attempts when a failed Stage
// is restarted. The current attempt remains on StageSnapshot for compatibility
// with existing clients.
type StageAttemptSnapshot struct {
	Attempt      int                `json:"attempt"`
	Generation   int                `json:"generation"`
	Status       StageStatus        `json:"status"`
	Superseded   bool               `json:"superseded,omitempty"`
	Git          GitSelection       `json:"git,omitzero"`
	Directive    *ResumeDirective   `json:"resumeDirective,omitempty"`
	Artifacts    []ArtifactSnapshot `json:"artifacts,omitempty"`
	Result       string             `json:"result,omitempty"`
	Failure      string             `json:"failure,omitempty"`
	CodeRevision string             `json:"codeRevision,omitempty"`
	Decision     *GateDecision      `json:"decision,omitempty"`
}

// GateDecision is a validated, immutable gate outcome. Non-pass outcomes are
// consumed by the governed recovery state machine after their evidence freezes.
type GateDecision struct {
	Decision         string        `json:"decision"`
	TargetWorkNodeID string        `json:"targetWorkNodeId"`
	Reason           string        `json:"reason"`
	Findings         []GateFinding `json:"findings"`
}

type GateFinding struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Blocking bool   `json:"blocking"`
	Reason   string `json:"reason"`
}

func (decision *GateDecision) Clone() *GateDecision {
	if decision == nil {
		return nil
	}
	copy := *decision
	copy.Findings = append([]GateFinding(nil), decision.Findings...)
	return &copy
}

func (stage StageSnapshot) Clone() StageSnapshot {
	stage.DependsOn = append([]string(nil), stage.DependsOn...)
	stage.Inputs = append([]string(nil), stage.Inputs...)
	stage.Outputs = append([]string(nil), stage.Outputs...)
	stage.Artifacts = append([]ArtifactSnapshot(nil), stage.Artifacts...)
	if stage.Directive != nil {
		directive := stage.Directive.Clone()
		stage.Directive = &directive
	}
	stage.Decision = stage.Decision.Clone()
	stage.Attempts = append([]StageAttemptSnapshot(nil), stage.Attempts...)
	for index := range stage.Attempts {
		stage.Attempts[index].Artifacts = append([]ArtifactSnapshot(nil), stage.Attempts[index].Artifacts...)
		if stage.Attempts[index].Directive != nil {
			directive := stage.Attempts[index].Directive.Clone()
			stage.Attempts[index].Directive = &directive
		}
		stage.Attempts[index].Decision = stage.Attempts[index].Decision.Clone()
	}
	return stage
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

type Snapshot struct {
	Checkpoint          *workspacecheckpoint.Ref `json:"checkpoint,omitempty"`
	Questions           []uq.Question            `json:"questions,omitempty"`
	TaskID              string                   `json:"taskId"`
	CreatedByUserID     string                   `json:"createdByUserId,omitempty"`
	WorkspaceID         string                   `json:"workspaceId"`
	ProjectID           string                   `json:"projectId,omitempty"`
	Knowledge           KnowledgeSnapshot        `json:"knowledge"`
	PersonalMemory      PersonalMemorySnapshot   `json:"personalMemory"`
	ProjectMemory       ProjectMemorySnapshot    `json:"projectMemory"`
	Title               string                   `json:"title"`
	FlowID              string                   `json:"flowId"`
	FlowVersion         string                   `json:"flowVersion"`
	Repository          string                   `json:"repository"`
	BaseBranch          string                   `json:"baseBranch"`
	Context             TaskContext              `json:"context"`
	Model               ModelSelection           `json:"model"`
	Git                 GitSelection             `json:"git"`
	Runtime             RuntimeSelection         `json:"runtime"`
	MergeRequest        *MergeRequestSnapshot    `json:"mergeRequest,omitempty"`
	Status              TaskStatus               `json:"status"`
	RuntimeAvailable    bool                     `json:"runtimeAvailable"`
	RuntimeGeneration   int                      `json:"runtimeGeneration"`
	ExecutionGeneration int                      `json:"executionGeneration"`
	WorkNodes           []StageSnapshot          `json:"worknodes"`
	RecoveryJournal     []RecoveryTransition     `json:"recoveryJournal,omitempty"`
	PendingApproval     *PendingApproval         `json:"pendingApproval,omitempty"`
	ApprovalJournal     []ApprovalRecord         `json:"approvalJournal,omitempty"`
}

func (snapshot Snapshot) MarshalJSON() ([]byte, error) {
	type snapshotJSON Snapshot
	return json.Marshal(snapshotJSON(snapshot.Clone()))
}

func (snapshot Snapshot) Clone() Snapshot {
	if snapshot.Checkpoint != nil {
		value := *snapshot.Checkpoint
		snapshot.Checkpoint = &value
	}
	snapshot.Model = snapshot.Model.Clone()
	snapshot.Questions = append([]uq.Question(nil), snapshot.Questions...)
	for i := range snapshot.Questions {
		q := &snapshot.Questions[i]
		q.Schema = append(json.RawMessage(nil), q.Schema...)
		q.Answers = append(json.RawMessage(nil), q.Answers...)
		if q.TaskScope != nil {
			scope := *q.TaskScope
			q.TaskScope = &scope
		}
	}
	snapshot.Context = snapshot.Context.Clone()
	snapshot.PersonalMemory = snapshot.PersonalMemory.Clone()
	snapshot.ProjectMemory = snapshot.ProjectMemory.Clone()
	snapshot.WorkNodes = append([]StageSnapshot{}, snapshot.WorkNodes...)
	snapshot.RecoveryJournal = append([]RecoveryTransition(nil), snapshot.RecoveryJournal...)
	snapshot.ApprovalJournal = append([]ApprovalRecord(nil), snapshot.ApprovalJournal...)
	if snapshot.PendingApproval != nil {
		pending := *snapshot.PendingApproval
		snapshot.PendingApproval = &pending
	}
	for index := range snapshot.WorkNodes {
		snapshot.WorkNodes[index] = snapshot.WorkNodes[index].Clone()
	}
	if snapshot.MergeRequest != nil {
		mergeRequest := *snapshot.MergeRequest
		snapshot.MergeRequest = &mergeRequest
	}
	return snapshot
}

type Event struct {
	Seq                uint64            `json:"seq"`
	SchemaVersion      uint32            `json:"schemaVersion,omitempty"`
	TaskID             string            `json:"taskId"`
	Type               string            `json:"type"`
	WorkNodeID         string            `json:"workNodeId,omitempty"`
	SessionID          string            `json:"sessionId,omitempty"`
	Message            string            `json:"message,omitempty"`
	Content            *EventContentRef  `json:"content,omitempty"`
	Summary            string            `json:"summary,omitempty"`
	ToolName           string            `json:"toolName,omitempty"`
	ToolCallID         string            `json:"toolCallId,omitempty"`
	Attempt            int               `json:"attempt,omitempty"`
	DurationMS         int64             `json:"durationMs,omitempty"`
	InputTokens        int64             `json:"inputTokens,omitempty"`
	OutputTokens       int64             `json:"outputTokens,omitempty"`
	UnclassifiedTokens int64             `json:"unclassifiedTokens,omitempty"`
	ReasoningTokens    int64             `json:"reasoningTokens,omitempty"`
	CacheReadTokens    int64             `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens   int64             `json:"cacheWriteTokens,omitempty"`
	ProviderID         string            `json:"providerId,omitempty"`
	ModelID            string            `json:"modelId,omitempty"`
	ModelCallID        string            `json:"modelCallId,omitempty"`
	Cost               llmcost.Breakdown `json:"cost"`
	Runtime            string            `json:"runtime,omitempty"`
	AgentName          string            `json:"agentName,omitempty"`
	Data               json.RawMessage   `json:"data,omitempty"`
	Snapshot           *Snapshot         `json:"snapshot,omitempty"`
	At                 time.Time         `json:"at"`
}

// EventContentRef identifies immutable, task-scoped text retained by the
// Sandbox. The event stream carries this reference instead of an unbounded body.
type EventContentRef struct {
	ID           string `json:"id"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	PreviewBytes int    `json:"previewBytes"`
}

type EventContentChunk struct {
	ID         string `json:"id"`
	Offset     int64  `json:"offset"`
	Data       string `json:"data"`
	NextOffset int64  `json:"nextOffset"`
	Size       int64  `json:"size"`
	Done       bool   `json:"done"`
}

type Subscription struct {
	ID      string
	Backlog []Event
	Events  <-chan Event
}

// Package agentconversationv1 defines the owner-scoped Agent Server API.
// Conversation documents belong to the development environment, never to a
// Control Plane chat repository. Runtime credentials are transient inputs.
package agentconversationv1

import (
	"encoding/json"
	"time"

	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	chatcontentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	userquestion "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

const ServiceName = "fusion.agentconversation.v1.AgentConversations"
const Method = "/" + ServiceName + "/Call"
const MaxMessageBytes = 16 << 20
const OperationTurnWaitStopped = "turn.wait-stopped"
const OperationTurnExecutionGet = "turn.execution.get"

// TurnStopped 仅在持久化终态和同代 Runner 执行退出均已核验后返回。
type TurnStopped struct {
	WorkspaceID       string `json:"workspaceId"`
	ConversationID    string `json:"conversationId"`
	TurnID            string `json:"turnId"`
	RuntimeGeneration uint64 `json:"runtimeGeneration"`
	Status            string `json:"status"`
	Stopped           bool   `json:"stopped"`
}

type TurnExecution struct {
	WorkItemID           string      `json:"workItemId,omitempty"`
	ExecutionGeneration  uint64      `json:"executionGeneration,omitempty"`
	RequirementsRevision uint64      `json:"requirementsRevision,omitempty"`
	UserID               string      `json:"userId"`
	WorkspaceID          string      `json:"workspaceId"`
	ConversationID       string      `json:"conversationId"`
	TurnID               string      `json:"turnId"`
	ThreadID             string      `json:"threadId,omitempty"`
	ParentConversationID string      `json:"parentConversationId,omitempty"`
	ThreadSourceTurnID   string      `json:"threadSourceTurnId,omitempty"`
	Status               string      `json:"status"`
	Revision             uint64      `json:"revision"`
	RuntimeGeneration    uint64      `json:"runtimeGeneration"`
	StoppedAt            *time.Time  `json:"stoppedAt,omitempty"`
	Usage                []TurnUsage `json:"usage"`
}

type TurnUsage struct {
	Sequence                  uint64   `json:"sequence"`
	Kind                      string   `json:"kind"`
	Scope                     string   `json:"scope,omitempty"`
	InputTokens               int      `json:"inputTokens"`
	OutputTokens              int      `json:"outputTokens"`
	ReasoningTokens           int      `json:"reasoningTokens"`
	CacheReadTokens           int      `json:"cacheReadTokens"`
	CacheWriteTokens          int      `json:"cacheWriteTokens"`
	ReportedCostUSD           *float64 `json:"reportedCostUsd,omitempty"`
	ReasoningIncludedInOutput bool     `json:"reasoningIncludedInOutput,omitempty"`
}

type Conversation struct {
	// ProjectRole 区分项目讨论和固定主会话；空值兼容既有主会话。
	ProjectRole              string                  `json:"projectRole,omitempty"`
	Repositories             []RepositoryBinding     `json:"repositories,omitempty"`
	LocalDirectories         []LocalDirectoryBinding `json:"localDirectories,omitempty"`
	ThreadID                 string                  `json:"threadId,omitempty"`
	ExecutionProfileRevision string                  `json:"executionProfileRevision,omitempty"`
	// Native bindings are immutable; empty values preserve the cloud contract.
	MachineID             string     `json:"machineId,omitempty"`
	ProjectID             string     `json:"projectId,omitempty"`
	ProjectGrantID        string     `json:"projectGrantId,omitempty"`
	CLIProfileID          string     `json:"cliProfileId,omitempty"`
	ID                    string     `json:"id"`
	UserID                string     `json:"userId"`
	WorkspaceID           string     `json:"workspaceId"`
	Type                  string     `json:"type"`
	Title                 string     `json:"title"`
	RuntimeID             string     `json:"runtimeId,omitempty"`
	AgentBotID            string     `json:"agentBotId,omitempty"`
	AgentBotRevision      uint64     `json:"agentBotRevision,omitempty"`
	EnvironmentGeneration uint64     `json:"environmentGeneration,omitempty"`
	ActionMode            string     `json:"actionMode"`
	ActionModeRevision    uint64     `json:"actionModeRevision"`
	RunningTurnCount      int        `json:"runningTurnCount"`
	LastTurnStatus        string     `json:"lastTurnStatus,omitempty"`
	ExecutionState        string     `json:"executionState,omitempty"`
	Archived              bool       `json:"archived,omitempty"`
	LastMessagePreview    string     `json:"lastMessagePreview,omitempty"`
	ParentConversationID  string     `json:"parentConversationId,omitempty"`
	ParentMessageID       string     `json:"parentMessageId,omitempty"`
	ContextStartAt        *time.Time `json:"contextStartAt,omitempty"`
	CreatedAt             time.Time  `json:"createdAt"`
	UpdatedAt             time.Time  `json:"updatedAt"`
}

// MessageThreadReference 是读取时依据持久派发或回执身份生成的 Thread 深链，不从消息正文推断。
type MessageThreadReference struct {
	ProjectID      string `json:"projectId"`
	ConversationID string `json:"conversationId"`
	Relation       string `json:"relation"`
	Title          string `json:"title,omitempty"`
}

// MessageReference 是发送时冻结的同会话消息快照，不代表额外权限。
type MessageReference struct {
	ConversationID string     `json:"conversationId"`
	MessageID      string     `json:"messageId"`
	Role           string     `json:"role"`
	Text           string     `json:"text"`
	CreatedAt      *time.Time `json:"createdAt,omitempty"`
	Truncated      bool       `json:"truncated"`
}

type Message struct {
	MessageReference *MessageReference        `json:"messageReference,omitempty"`
	InputID          string                   `json:"inputId,omitempty"`
	NativeSequence   uint64                   `json:"nativeSequence,omitempty"`
	MainInput        *MainInputReceipt        `json:"mainInput,omitempty"`
	ThreadReferences []MessageThreadReference `json:"threadReferences,omitempty"`
	ID               string                   `json:"id"`
	Ordinal          int64                    `json:"ordinal,omitempty"`
	ConversationID   string                   `json:"conversationId"`
	TurnID           string                   `json:"turnId,omitempty"`
	Role             string                   `json:"role"`
	Text             string                   `json:"text"`
	Content          []chatcontentv1.Part     `json:"content,omitempty"`
	ContentRevision  uint64                   `json:"contentRevision,omitempty"`
	Action           string                   `json:"action,omitempty"`
	Sender           *MessageAgent            `json:"sender,omitempty"`
	Recipient        *MessageAgent            `json:"recipient,omitempty"`
	SkillReferences  json.RawMessage          `json:"skillReferences,omitempty"`
	CreatedAt        time.Time                `json:"createdAt"`
	DeliveredAt      *time.Time               `json:"deliveredAt,omitempty"`
}

// MessageAgent is a stable routing projection. DisplayName is a historical
// snapshot only; authorization and follow-up routing always use the IDs.
type MessageAgent struct {
	Kind         string `json:"kind"`
	AgentAssetID string `json:"agentAssetId"`
	SessionID    string `json:"sessionId"`
	DisplayName  string `json:"displayName"`
}

type Turn struct {
	ThreadSourceMessageID   string                      `json:"threadSourceMessageId,omitempty"`
	MainInputStop           bool                        `json:"mainInputStop,omitempty"`
	ThreadWorkItemID        string                      `json:"threadWorkItemId,omitempty"`
	ThreadOperationRevision uint64                      `json:"threadOperationRevision,omitempty"`
	ExecutionStopped        bool                        `json:"executionStopped,omitempty"`
	StoppedAt               *time.Time                  `json:"stoppedAt,omitempty"`
	WorkItemID              string                      `json:"workItemId,omitempty"`
	RequirementsRevision    uint64                      `json:"requirementsRevision,omitempty"`
	ExecutionGeneration     uint64                      `json:"executionGeneration,omitempty"`
	ThreadSourceTurnID      string                      `json:"threadSourceTurnId,omitempty"`
	MCPSelection            json.RawMessage             `json:"mcpSelection,omitempty"`
	QueuePriority           uint64                      `json:"queuePriority,omitempty"`
	Thinking                *agentbot.ThinkingSelection `json:"thinking,omitempty"`
	WorkRootID              string                      `json:"workRootId,omitempty"`
	// CollaborationRootTurnID 只由 Runner 从已保存的结果批次派生，不能由用户或模型声明。
	CollaborationRootTurnID      string               `json:"collaborationRootTurnId,omitempty"`
	Instructions                 *InstructionSnapshot `json:"instructions,omitempty"`
	WorkMode                     string               `json:"workMode,omitempty"`
	ID                           string               `json:"id"`
	ConversationID               string               `json:"conversationId"`
	WorkspaceID                  string               `json:"workspaceId"`
	UserID                       string               `json:"userId"`
	MessageID                    string               `json:"messageId"`
	Text                         string               `json:"text"`
	Model                        json.RawMessage      `json:"model"`
	Status                       string               `json:"status"`
	Revision                     uint64               `json:"revision"`
	NextEventSequence            uint64               `json:"nextEventSequence"`
	RetrySourceTurnID            string               `json:"retrySourceTurnId,omitempty"`
	PersonalMemorySnapshotID     string               `json:"personalMemorySnapshotId"`
	PersonalMemorySnapshotSHA256 string               `json:"personalMemorySnapshotSha256"`
	RequestSHA256                string               `json:"requestSha256"`
	DesignSession                json.RawMessage      `json:"designSession,omitempty"`
	SkillReferences              json.RawMessage      `json:"skillReferences,omitempty"`
	CreatedAt                    time.Time            `json:"createdAt"`
	UpdatedAt                    time.Time            `json:"updatedAt"`
	CompletedAt                  *time.Time           `json:"completedAt,omitempty"`
	FailureCode                  string               `json:"failureCode,omitempty"`
	FailureMessage               string               `json:"failureMessage,omitempty"`
}

type Event struct {
	Cursor     uint64          `json:"cursor"`
	TurnID     string          `json:"turnId"`
	Sequence   uint64          `json:"sequence"`
	Type       string          `json:"type"`
	Data       json.RawMessage `json:"data"`
	OccurredAt time.Time       `json:"occurredAt"`
}

type Detail struct {
	History             *HistoryMetadata        `json:"history,omitempty"`
	HistoryObservations *HistoryObservations    `json:"historyObservations,omitempty"`
	Queue               QueueState              `json:"queue"`
	Conversation        Conversation            `json:"conversation"`
	Messages            []Message               `json:"messages"`
	Turns               []Turn                  `json:"turns"`
	Events              []Event                 `json:"events"`
	Proposals           []json.RawMessage       `json:"proposals"`
	Questions           []userquestion.Question `json:"questions"`
}

type Acceptance struct {
	MainInput    *MainInputReceipt `json:"mainInput,omitempty"`
	Conversation Conversation      `json:"conversation"`
	Message      Message           `json:"message"`
	Turn         Turn              `json:"turn"`
	Job          json.RawMessage   `json:"job"`
	Events       []Event           `json:"events"`
}

// ThreadUserContinuation 是服务端认证用户续轮的绑定快照，不是受管派发证明。
type ThreadUserContinuation struct {
	WorkItemID           string `json:"workItemId"`
	OperationRevision    uint64 `json:"operationRevision"`
	RequirementsRevision uint64 `json:"requirementsRevision"`
	ExecutionGeneration  uint64 `json:"executionGeneration"`
}

type Accept struct {
	ProjectDispatch *ProjectDispatchClaim `json:"projectDispatch,omitempty"`
	// ActionMode 非空时与消息接受一并提交；省略时保留当前会话模式。
	ActionMode              string                  `json:"actionMode,omitempty"`
	ThreadSourceMessageID   string                  `json:"threadSourceMessageId,omitempty"`
	UserThreadContinuation  *ThreadUserContinuation `json:"userThreadContinuation,omitempty"`
	ThreadWorkItemID        string                  `json:"threadWorkItemId,omitempty"`
	ThreadOperationRevision uint64                  `json:"threadOperationRevision,omitempty"`

	ThreadSourceTurnID   string          `json:"threadSourceTurnId,omitempty"`
	CollaborationBatchID string          `json:"collaborationBatchId,omitempty"`
	Conversation         Conversation    `json:"conversation"`
	CreateConversation   bool            `json:"createConversation"`
	Message              Message         `json:"message"`
	Turn                 Turn            `json:"turn"`
	Job                  json.RawMessage `json:"job"`
	InitialEvent         Event           `json:"initialEvent"`
}

// Request is a closed set of business operations. There is deliberately no
// SQL, filesystem-path or generic key/value operation in the RPC interface.
type Request struct {
	ThreadWorkItemID        string `json:"threadWorkItemId,omitempty"`
	ThreadOperationRevision uint64 `json:"threadOperationRevision,omitempty"`

	GroupContext     *GroupContextOperation `json:"groupContext,omitempty"`
	Value            json.RawMessage        `json:"value,omitempty"`
	Text             string                 `json:"text,omitempty"`
	Status           string                 `json:"status,omitempty"`
	Collaboration    *Collaboration         `json:"collaboration,omitempty"`
	Operation        string                 `json:"operation"`
	WorkspaceID      string                 `json:"workspaceId"`
	ProjectID        string                 `json:"projectId,omitempty"`
	ConversationID   string                 `json:"conversationId,omitempty"`
	TurnID           string                 `json:"turnId,omitempty"`
	IdempotencyKey   string                 `json:"idempotencyKey,omitempty"`
	ExpectedRevision uint64                 `json:"expectedRevision,omitempty"`
	AfterCursor      uint64                 `json:"afterCursor,omitempty"`
	Limit            int                    `json:"limit,omitempty"`
	Title            string                 `json:"title,omitempty"`
	ActionMode       string                 `json:"actionMode,omitempty"`
	Accept           *Accept                `json:"accept,omitempty"`
	// Native is accepted only with accept/start and never stored in SQLite,
	// NDJSON, RPC responses, errors or logs.
	Native     *agentbot.RunRequest         `json:"native,omitempty"`
	Permission *agentbot.PermissionResponse `json:"permission,omitempty"`
}

type Response struct {
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

type PermissionResolution struct {
	Accepted           bool                        `json:"accepted"`
	State              string                      `json:"state,omitempty"`
	WaitState          string                      `json:"waitState,omitempty"`
	ContinuationNeeded bool                        `json:"continuationNeeded,omitempty"`
	Grant              *agentbot.ApprovedToolGrant `json:"grant,omitempty"`
}

// Collaboration mutations update the member and its event in one transaction.
type Collaboration struct {
	Kind     string          `json:"kind"`
	ID       string          `json:"id,omitempty"`
	Value    json.RawMessage `json:"value,omitempty"`
	Event    json.RawMessage `json:"event,omitempty"`
	Session  json.RawMessage `json:"session,omitempty"`
	Key      string          `json:"key,omitempty"`
	Status   string          `json:"status,omitempty"`
	Revision uint64          `json:"revision,omitempty"`
	Dispatch *DirectDispatch `json:"dispatch,omitempty"`
}

type DirectDispatch struct {
	ReadOnly       bool                 `json:"readOnly,omitempty"`
	WorkRootID     string               `json:"workRootId,omitempty"`
	Instructions   *InstructionSnapshot `json:"instructions,omitempty"`
	ActionMode     string               `json:"actionMode,omitempty"`
	SessionID      string               `json:"sessionId"`
	AgentAssetID   string               `json:"agentAssetId"`
	ReleaseVersion string               `json:"releaseVersion"`
	DisplayName    string               `json:"displayName"`
	Instruction    string               `json:"instruction"`
	MessageID      string               `json:"messageId"`
	TurnID         string               `json:"turnId"`
	RequestSHA256  string               `json:"requestSha256"`
}

type DirectDispatchAcceptance struct {
	Message Message `json:"message"`
	Turn    Turn    `json:"turn"`
	Events  []Event `json:"events"`
}

// DirectDispatchReceipt is private to the Control Plane/Development
// Environment RPC. Fresh is never projected by the public HTTP response.
type DirectDispatchReceipt struct {
	Acceptance  DirectDispatchAcceptance `json:"acceptance"`
	Fresh       bool                     `json:"fresh"`
	Status      string                   `json:"status,omitempty"`
	Text        string                   `json:"text,omitempty"`
	Content     []chatcontentv1.Part     `json:"content,omitempty"`
	ExecutionID string                   `json:"executionId,omitempty"`
}

// Package workspaceagent owns the durable, user-scoped Workspace Agent turn
// queue. It deliberately has no model/runtime dependency: an executor consumes
// the leased Turn through this package's Repository port.
package workspaceagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	chatcontentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"

	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

var (
	ErrLocalCLIApproval      = errors.New("local CLI does not support the selected approval mode")
	ErrLocalCLIAuthorization = errors.New("local CLI requires explicit local unattended authorization")
	ErrLocalCLIUnavailable   = errors.New("local CLI or managed project is unavailable")
	ErrExecutionEnvironment  = errors.New("conversation execution environment binding conflicts")
	ErrInvalid               = errors.New("workspace agent input is invalid")
	ErrForbidden             = errors.New("workspace agent operation is forbidden")
	ErrNotFound              = errors.New("workspace agent record not found")
	ErrConflict              = errors.New("workspace agent request conflicts with existing state")
	ErrTurnActive            = errors.New("workspace agent conversation already has an active turn")
	ErrJobUnavailable        = errors.New("workspace agent job is unavailable")
	ErrLeaseLost             = errors.New("workspace agent job lease was lost")
	ErrInvalidTransition     = errors.New("workspace agent turn transition is invalid")
	ErrIdempotencyConflict   = errors.New("workspace agent idempotency key conflicts with another request")
	ErrWorkspaceMismatch     = errors.New("workspace agent conversation belongs to another workspace")
	ErrCapabilityUnavailable = errors.New("workspace agent conversation does not support this capability")
	ErrRuntimeFailed         = errors.New("workspace agent runtime failed")
	ErrSidecarCapacity       = errors.New("workspace agent sidecar capacity exhausted")
	ErrSidecarStartFailed    = errors.New("workspace agent sidecar failed to start")
	ErrSidecarReadOnly       = errors.New("workspace agent sidecar read-only mode is unsupported")
	ErrWorkModeUnsupported   = errors.New("workspace agent runtime does not support the work mode")
)

type ConversationType string

const (
	ConversationTypeAssistantChat ConversationType = "assistant_chat"
	ConversationTypeAgentSession  ConversationType = "agent_session"
)

func ValidConversationType(value ConversationType) bool {
	return value == ConversationTypeAssistantChat || value == ConversationTypeAgentSession
}

// AssistantFeature 表示助手消息关联的稳定功能标签，持久化到会话以供跨设备筛选。
// 未提交标签时保持为空，不从消息文本推测历史归属。
type AssistantFeature string

const (
	AssistantFeatureAgentBot    AssistantFeature = "agentbot"
	AssistantFeatureWorkflow    AssistantFeature = "workflow"
	AssistantFeatureCowork      AssistantFeature = "cowork"
	AssistantFeatureKnowledge   AssistantFeature = "knowledge"
	AssistantFeatureMarketplace AssistantFeature = "marketplace"
	AssistantFeatureWorkspace   AssistantFeature = "workspace"
	AssistantFeatureSettings    AssistantFeature = "settings"
)

func ValidAssistantFeature(value AssistantFeature) bool {
	switch value {
	case AssistantFeatureAgentBot, AssistantFeatureWorkflow, AssistantFeatureCowork, AssistantFeatureKnowledge, AssistantFeatureMarketplace, AssistantFeatureWorkspace, AssistantFeatureSettings:
		return true
	default:
		return false
	}
}

func firstAssistantFeature(features []AssistantFeature) AssistantFeature {
	if len(features) == 0 {
		return ""
	}
	return features[0]
}

func appendAssistantFeature(features []AssistantFeature, feature AssistantFeature) []AssistantFeature {
	if feature == "" {
		return features
	}
	for _, existing := range features {
		if existing == feature {
			return features
		}
	}
	return append(features, feature)
}

func assistantFeatureStrings(features []AssistantFeature) []string {
	values := make([]string, 0, len(features))
	for _, feature := range features {
		values = append(values, string(feature))
	}
	return values
}

// hostedInControlPlane reports whether a Conversation type lives in the
// Control Plane Postgres queue instead of the owner's development machine.
func hostedInControlPlane(value ConversationType) bool {
	return value == ConversationTypeAssistantChat
}

// nativeSessionType reports whether Turns of this Conversation type run as a
// native Agent session (ACP event stream) rather than the assistant runtime.
func nativeSessionType(value ConversationType) bool {
	return value == ConversationTypeAgentSession
}

type TurnStatus string

const (
	TurnQueued    TurnStatus = "queued"
	TurnRunning   TurnStatus = "running"
	TurnSucceeded TurnStatus = "succeeded"
	TurnFailed    TurnStatus = "failed"
	TurnCanceled  TurnStatus = "canceled"
)

type JobState string

const (
	JobQueued    JobState = "queued"
	JobLeased    JobState = "leased"
	JobSucceeded JobState = "succeeded"
	JobFailed    JobState = "failed"
	JobCanceled  JobState = "canceled"
)

type EventType string

const (
	EventToolActivity          EventType = "tool.activity"
	EventTurnAccepted          EventType = "turn.accepted"
	EventTurnRunning           EventType = "turn.running"
	EventTurnSucceeded         EventType = "turn.succeeded"
	EventTurnFailed            EventType = "turn.failed"
	EventTurnCanceled          EventType = "turn.canceled"
	EventProposalCreated       EventType = "proposal.created"
	EventProposalApproved      EventType = "proposal.approved"
	EventProposalRejected      EventType = "proposal.rejected"
	EventProposalApplied       EventType = "proposal.applied"
	EventDesignChangeApplied   EventType = "design.change.applied"
	EventDesignChangePending   EventType = "design.change.pending"
	EventDesignChangeConflict  EventType = "design.change.conflict"
	EventSkybotScheduleUpdated EventType = "skybot.schedule.updated"
)

type DesignAssetKind string

const (
	DesignAssetFlow     DesignAssetKind = "flow"
	DesignAssetWorkNode DesignAssetKind = "worknode"
)

// DesignSession is frozen onto one Agent Turn by the Control Plane. The model
// never chooses the Workspace, target asset or revision used by command tools.
type DesignSession struct {
	ID           string          `json:"id,omitempty"`
	AssetKind    DesignAssetKind `json:"assetKind"`
	AssetName    string          `json:"assetName"`
	BaseRevision uint64          `json:"baseRevision"`
}

type Conversation struct {
	ProjectRole              string                                      `json:"projectRole,omitempty"`
	Repositories             []agentconversationv1.RepositoryBinding     `json:"repositories,omitempty"`
	LocalDirectories         []agentconversationv1.LocalDirectoryBinding `json:"localDirectories,omitempty"`
	MachineID                string                                      `json:"machineId,omitempty"`
	CLIProfileID             string                                      `json:"cliProfileId,omitempty"`
	ExecutionProfileRevision string                                      `json:"executionProfileRevision,omitempty"`
	RunningTurnCount         int                                         `json:"runningTurnCount"`
	LastTurnStatus           string                                      `json:"lastTurnStatus,omitempty"`
	ExecutionState           string                                      `json:"executionState,omitempty"`
	ProjectID                string                                      `json:"projectId,omitempty"`
	ThreadID                 string                                      `json:"threadId,omitempty"`
	ParentConversationID     string                                      `json:"parentConversationId,omitempty"`
	ParentMessageID          string                                      `json:"parentMessageId,omitempty"`
	ContextStartAt           *time.Time                                  `json:"contextStartAt,omitempty"`
	ID                       string                                      `json:"id"`
	UserID                   string                                      `json:"userId"`
	WorkspaceID              string                                      `json:"workspaceId"`
	Type                     ConversationType                            `json:"type"`
	Title                    string                                      `json:"title"`
	ActionMode               ActionMode                                  `json:"actionMode"`
	ActionModeRevision       uint64                                      `json:"actionModeRevision"`
	AgentBotID               string                                      `json:"agentBotId,omitempty"`
	AgentBotRevision         uint64                                      `json:"agentBotRevision,omitempty"`
	EnvironmentGeneration    uint64                                      `json:"environmentGeneration,omitempty"`
	RuntimeID                string                                      `json:"runtimeId,omitempty"`
	AssistantFeatures        []AssistantFeature                          `json:"assistantFeatures,omitempty"`
	Archived                 bool                                        `json:"archived,omitempty"`
	LastMessagePreview       string                                      `json:"lastMessagePreview,omitempty"`
	CreatedAt                time.Time                                   `json:"createdAt"`
	UpdatedAt                time.Time                                   `json:"updatedAt"`
	// OriginChannel 标记这段 Runner 会话同时被 IM 使用。历史仍在 Runner，不在这里复制。
	OriginChannel string `json:"originChannel,omitempty"`
	// StickyRecipient 表示会话最近一次用户直连派发的员工接收方，供跨标签页/跨设备恢复混合会话。
	StickyRecipient *MessageAgent `json:"stickyRecipient,omitempty"`
}

type Message struct {
	MessageReference *agentconversationv1.MessageReference        `json:"messageReference,omitempty"`
	InputID          string                                       `json:"inputId,omitempty"`
	NativeSequence   uint64                                       `json:"nativeSequence,omitempty"`
	MainInput        *agentconversationv1.MainInputReceipt        `json:"mainInput,omitempty"`
	ThreadReferences []agentconversationv1.MessageThreadReference `json:"threadReferences,omitempty"`
	TurnID           string                                       `json:"turnId,omitempty"`
	SkillReferences  []SkillReference                             `json:"skillReferences,omitempty"`
	ID               string                                       `json:"id"`
	Ordinal          int64                                        `json:"ordinal,omitempty"`
	ConversationID   string                                       `json:"conversationId"`
	Role             string                                       `json:"role"`
	Text             string                                       `json:"text"`
	Content          []chatcontentv1.Part                         `json:"content,omitempty"`
	ContentRevision  uint64                                       `json:"contentRevision,omitempty"`
	Action           string                                       `json:"action,omitempty"`
	Sender           *MessageAgent                                `json:"sender,omitempty"`
	Recipient        *MessageAgent                                `json:"recipient,omitempty"`
	CreatedAt        time.Time                                    `json:"createdAt"`
	DeliveredAt      *time.Time                                   `json:"deliveredAt,omitempty"`
}

type MessageAgent struct {
	Kind         string `json:"kind"`
	AgentAssetID string `json:"agentAssetId"`
	SessionID    string `json:"sessionId"`
	DisplayName  string `json:"displayName"`
}

type Turn struct {
	MainInputStop                bool                          `json:"mainInputStop,omitempty"`
	SuppressMemoryCapture        bool                          `json:"suppressMemoryCapture,omitempty"`
	WorkItemID                   string                        `json:"workItemId,omitempty"`
	ExecutionGeneration          uint64                        `json:"executionGeneration,omitempty"`
	RequirementsRevision         uint64                        `json:"requirementsRevision,omitempty"`
	ThreadSourceMessageID        string                        `json:"threadSourceMessageId,omitempty"`
	ThreadSourceTurnID           string                        `json:"threadSourceTurnId,omitempty"`
	MCPSelection                 *artifactruntime.Selection    `json:"mcpSelection,omitempty"`
	QueuePriority                uint64                        `json:"queuePriority,omitempty"`
	Thinking                     *agentbotv1.ThinkingSelection `json:"thinking,omitempty"`
	WorkRootID                   string                        `json:"workRootId,omitempty"`
	CollaborationRootTurnID      string                        `json:"collaborationRootTurnId,omitempty"`
	Instructions                 *InstructionSnapshot          `json:"instructions,omitempty"`
	ID                           string                        `json:"id"`
	ConversationID               string                        `json:"conversationId"`
	WorkspaceID                  string                        `json:"workspaceId"`
	UserID                       string                        `json:"userId"`
	MessageID                    string                        `json:"messageId"`
	Text                         string                        `json:"text"`
	SkillReferences              []SkillReference              `json:"skillReferences,omitempty"`
	RetrySourceTurnID            string                        `json:"retrySourceTurnId,omitempty"`
	PersonalMemorySnapshotID     string                        `json:"personalMemorySnapshotId"`
	PersonalMemorySnapshotSHA256 string                        `json:"personalMemorySnapshotSha256"`
	RequestSHA256                string                        `json:"requestSha256"`
	Model                        ModelLock                     `json:"model"`
	DesignSession                *DesignSession                `json:"designSession,omitempty"`
	WorkMode                     WorkMode                      `json:"workMode"`
	Status                       TurnStatus                    `json:"status"`
	Revision                     uint64                        `json:"revision"`
	NextEventSequence            uint64                        `json:"nextEventSequence"`
	CreatedAt                    time.Time                     `json:"createdAt"`
	UpdatedAt                    time.Time                     `json:"updatedAt"`
	CompletedAt                  *time.Time                    `json:"completedAt,omitempty"`
	FailureCode                  string                        `json:"failureCode,omitempty"`
	FailureMessage               string                        `json:"failureMessage,omitempty"`
}

// ModelLock is the non-secret, immutable execution fact captured when a Turn
// is accepted. BaseURL is required by the runtime but is never projected to
// Console clients.
type ModelLock struct {
	SubscriptionRevision string `json:"subscriptionRevision,omitempty"`
	Source               string `json:"source,omitempty"`
	// CredentialUserID 固定个人执行的凭据所属用户；平台内部执行保持为空。
	CredentialUserID string `json:"credentialUserId,omitempty"`
	// CredentialWorkspaceID 在个人未分配凭据而降级使用工作区共享凭据时记录所属工作区。
	CredentialWorkspaceID string `json:"credentialWorkspaceId,omitempty"`
	// LocalMachineID identifies a Connector-owned CLI configuration, not a platform credential.
	LocalMachineID      string `json:"localMachineId,omitempty"`
	ContextWindowTokens int    `json:"contextWindowTokens,omitempty"`
	// MaxOutputTokens is the provider-declared maximum output capacity captured
	// when the Turn is accepted. Zero means unknown; it is never inferred from
	// the context window or replaced with a fixed fallback.
	MaxOutputTokens    int                       `json:"maxOutputTokens,omitempty"`
	InputModalities    []string                  `json:"inputModalities,omitempty"`
	GatewayID          string                    `json:"gatewayId"`
	GatewayRevision    uint64                    `json:"gatewayRevision"`
	CredentialRevision uint64                    `json:"credentialRevision"`
	LogicalModel       string                    `json:"logicalModel"`
	ProviderID         string                    `json:"providerId"`
	ModelID            string                    `json:"modelId"`
	Protocol           modelconfig.ModelProtocol `json:"protocol"`
	BaseURL            string                    `json:"-"`
	Pricing            llmcost.Snapshot          `json:"pricing"`
}

// Equal 比较两个冻结的模型执行锁是否等价。
func (m ModelLock) Equal(other ModelLock) bool {
	return m.equalBinding(other) && m.equalModel(other) && m.Pricing == other.Pricing
}

func (m ModelLock) equalBinding(other ModelLock) bool {
	return m.SubscriptionRevision == other.SubscriptionRevision &&
		m.Source == other.Source &&
		m.CredentialUserID == other.CredentialUserID &&
		m.CredentialWorkspaceID == other.CredentialWorkspaceID &&
		m.LocalMachineID == other.LocalMachineID &&
		m.GatewayID == other.GatewayID &&
		m.GatewayRevision == other.GatewayRevision &&
		m.CredentialRevision == other.CredentialRevision
}

func (m ModelLock) equalModel(other ModelLock) bool {
	return m.LogicalModel == other.LogicalModel &&
		m.ProviderID == other.ProviderID &&
		m.ModelID == other.ModelID &&
		m.Protocol == other.Protocol &&
		m.BaseURL == other.BaseURL &&
		m.ContextWindowTokens == other.ContextWindowTokens &&
		m.MaxOutputTokens == other.MaxOutputTokens &&
		slices.Equal(m.InputModalities, other.InputModalities)
}

// IsZero 报告模型锁是否为空值。
func (m ModelLock) IsZero() bool {
	return m.Equal(ModelLock{})
}

type Event struct {
	// Cursor is the immutable, conversation-replay cursor. Sequence remains
	// scoped to a Turn, so it must never be used to order a Conversation with
	// more than one Turn.
	Cursor     uint64          `json:"cursor"`
	TurnID     string          `json:"turnId"`
	Sequence   uint64          `json:"sequence"`
	Type       EventType       `json:"type"`
	Data       json.RawMessage `json:"data"`
	OccurredAt time.Time       `json:"occurredAt"`
}

// EventSubscription is the public replay-and-follow seam for Workspace Agent
// events. Backlog contains every event whose Cursor is greater than the
// requested cursor; Events continues from that exact durable boundary.
// Consumers must persist Cursor after processing an event before reconnecting.
type EventSubscription struct {
	ID      string
	Backlog []Event
	Events  <-chan Event
}

type Job struct {
	RunID          string
	TurnID         string
	WorkspaceID    string
	UserID         string
	IdempotencyKey string
	RequestSHA256  string
	State          JobState
	Attempts       int
	AvailableAt    time.Time
	LeaseOwner     string
	LeaseToken     string
	LeaseUntil     *time.Time
	Checkpoint     json.RawMessage
	FailureCode    string
	FailureMessage string
	AcceptedAt     time.Time
	UpdatedAt      time.Time
	CompletedAt    *time.Time
}

type Acceptance struct {
	MainInput    *agentconversationv1.MainInputReceipt `json:"mainInput,omitempty"`
	Conversation Conversation                          `json:"conversation"`
	Message      Message                               `json:"message"`
	Turn         Turn                                  `json:"turn"`
	Job          Job                                   `json:"job"`
	Events       []Event                               `json:"events"`
}

type ConversationDetail struct {
	BuiltinEmployees    []BuiltinEmployeeObservation             `json:"builtinEmployees,omitempty"`
	History             *agentconversationv1.HistoryMetadata     `json:"history,omitempty"`
	HistoryObservations *agentconversationv1.HistoryObservations `json:"historyObservations,omitempty"`
	Queue               agentconversationv1.QueueState           `json:"queue"`
	ContextUsage        *ContextUsage                            `json:"contextUsage,omitempty"`
	RuntimeUsage        *agentbotv1.RuntimeUsage                 `json:"runtimeUsage,omitempty"`
	Conversation        Conversation                             `json:"conversation"`
	Messages            []Message                                `json:"messages"`
	Turns               []Turn                                   `json:"turns"`
	Events              []Event                                  `json:"events"`
	Proposals           []ActionProposal                         `json:"proposals"`
}

// BuiltinEmployeeObservation 是会话内置员工最近一次点名的安全摘要。
type BuiltinEmployeeObservation struct {
	EmployeeID string    `json:"employeeId"`
	TurnID     string    `json:"turnId"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type Lease struct {
	Turn Turn
	Job  Job
}

type Disposition string

const (
	Checkpoint Disposition = "checkpoint"
	Complete   Disposition = "complete"
	Retry      Disposition = "retry"
	Fail       Disposition = "fail"
)

type AcceptRequest struct {
	// ActionMode 非空时随消息接受原子更新；空值保留事务内的当前模式。
	ActionMode         ActionMode
	Conversation       Conversation
	CreateConversation bool
	QuestionResponse   *QuestionResponse
	ApprovedToolGrants []agentbotv1.ApprovedToolGrant
	Message            Message
	Turn               Turn
	Job                Job
	InitialEvent       Event
}

type ClaimRequest struct {
	WorkerID string
	LeaseTTL time.Duration
}

type Update struct {
	Disposition      Disposition
	ExpectedRevision uint64
	Checkpoint       json.RawMessage
	RetryAt          time.Time
	FailureCode      string
	FailureMessage   string
	Event            Event
	AssistantMessage *Message
}

// requestDigest fingerprints only caller-controlled request fields. The frozen
// Personal Context is a result of accepting that request, not part of its
// idempotency identity: concurrent transport retries may race while creating
// snapshots, and must still converge on the first committed Acceptance.
func requestDigest(workspaceID, userID, conversationID, text, agentBotID, retryTurnID, runtimeID string, conversationType ConversationType, assistantFeature AssistantFeature, workMode WorkMode, designSession *DesignSession, questionResponse *QuestionResponse) string {
	digestWorkMode := workMode
	if digestWorkMode == WorkModeDefault {
		// Preserve the pre-WorkMode digest for the default path so an accepted
		// request can still converge after a rolling Control Plane upgrade.
		digestWorkMode = ""
	}
	payload, _ := json.Marshal(struct {
		WorkspaceID      string            `json:"workspaceId"`
		UserID           string            `json:"userId"`
		ConversationID   string            `json:"conversationId"`
		Text             string            `json:"text"`
		AgentBotID       string            `json:"agentBotId,omitempty"`
		RetryTurnID      string            `json:"retryTurnId,omitempty"`
		RuntimeID        string            `json:"runtimeId,omitempty"`
		ConversationType ConversationType  `json:"conversationType"`
		AssistantFeature AssistantFeature  `json:"assistantFeature,omitempty"`
		WorkMode         WorkMode          `json:"workMode,omitempty"`
		DesignSession    *DesignSession    `json:"designSession,omitempty"`
		QuestionResponse *QuestionResponse `json:"questionResponse,omitempty"`
	}{strings.TrimSpace(workspaceID), strings.TrimSpace(userID), strings.TrimSpace(conversationID), strings.TrimSpace(text), strings.TrimSpace(agentBotID), strings.TrimSpace(retryTurnID), strings.TrimSpace(runtimeID), conversationType, assistantFeature, digestWorkMode, cloneDesignSession(designSession), cloneQuestionResponse(questionResponse)})
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}

func validSHA256(value string) bool {
	if len(value) != sha256.Size*2 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validLeaseTTL(ttl time.Duration) bool { return ttl >= time.Second && ttl <= time.Hour }

// Package platformbot 管理平台 Bot 的持久命令、私聊会话及运行反馈；领域执行由 Backend 提供。
package botchannel

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

var ErrNotFound = errors.New("bot record not found")
var ErrConflict = errors.New("bot state conflict")
var ErrLeaseLost = errors.New("bot lease lost")
var ErrUnauthorized = errors.New("bot actor unauthorized")

type Event struct {
	// Source 保留群内自然语言消息，未选择流程时交还原群聊分发。
	Source             *imgateway.InboundEvent `json:"source,omitempty"`
	PlatformBotID      string                  `json:"platformBotId,omitempty"`
	Provider           string                  `json:"provider"`
	TenantID           string                  `json:"tenantId"`
	ChatID             string                  `json:"chatId"`
	EventID            string                  `json:"eventId"`
	MessageID          string                  `json:"messageId"`
	ThreadID           string                  `json:"threadId,omitempty"`
	SenderID           string                  `json:"senderId"`
	Text               string                  `json:"text"`
	Group              bool                    `json:"group,omitempty"`
	UnsupportedContent bool                    `json:"unsupportedContent,omitempty"`
	ControlAction      *imgateway.CardAction   `json:"controlAction,omitempty"`
	ControlMessageID   string                  `json:"controlMessageId,omitempty"`
	ReplyAction        *ReplyAction            `json:"replyAction,omitempty"`
}

// ReplyAction 冻结按钮引用的原回答和消息；入队与执行时都重新核对服务端事实。
type ReplyAction struct {
	ReplyID           string `json:"replyId"`
	Action            string `json:"action"`
	ExternalMessageID string `json:"externalMessageId"`
}

type Actor struct {
	UserID string
	Admin  bool
}

type Skill struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Name    string `json:"name"`
}
type Message struct {
	Role string `json:"role"`
	Text string `json:"text"`
}
type Execution struct {
	AutomationRun *AutomationRunRequest `json:"automationRun,omitempty"`
	// ExternalDelivery 表示终态由领域发件箱发布，Bot 不再建立重复轮询回复。
	ExternalDelivery bool `json:"externalDelivery,omitempty"`
	// Members 保存同次派发的独立执行；Notice 保留未受理成员的结果。
	Members        []Execution `json:"members,omitempty"`
	Notice         string      `json:"notice,omitempty"`
	Name           string      `json:"name,omitempty"`
	Kind           string      `json:"kind"`
	ID             string      `json:"id"`
	ConversationID string      `json:"conversationId,omitempty"`
	WorkspaceID    string      `json:"workspaceId,omitempty"`
	MachineID      string      `json:"machineId,omitempty"`
	StartedAt      time.Time   `json:"startedAt"`
	// Operation=true 表示由 OperationBackend 推进、可改写会话的后台操作，不是只读的执行轮询。
	Operation bool `json:"operation,omitempty"`
}

// AutomationRunRequest 冻结选中的发布版本和消息输入，后台重试不重新匹配流程。
type AutomationRunRequest struct {
	ConnectorID string                    `json:"connectorId"`
	Revision    uint64                    `json:"revision"`
	Inputs      map[string]any            `json:"inputs"`
	Origin      *automation.MessageOrigin `json:"origin"`
}

// Session 只保存当前路由及显式会话配置；不保存凭据。ScopeID 是冻结的消息根标识。
type Session struct {
	// Group 由真实入站事件固定；同群各用户拥有独立状态，不继承他人的 Workspace。
	Group          bool                `json:"group,omitempty"`
	Provider       string              `json:"provider"`
	TenantID       string              `json:"tenantId"`
	ChatID         string              `json:"chatId"`
	ScopeID        string              `json:"scopeId"`
	UserID         string              `json:"userId"`
	Revision       uint64              `json:"revision"`
	ContextEpoch   uint64              `json:"contextEpoch,omitempty"`
	AnswerEpoch    uint64              `json:"answerEpoch,omitempty"`
	ModelRef       *imgateway.ModelRef `json:"modelRef,omitempty"`
	Mode           string              `json:"mode"`
	WorkspaceID    string              `json:"workspaceId,omitempty"`
	MachineID      string              `json:"machineId,omitempty"`
	EnvironmentID  string              `json:"environmentId,omitempty"`
	ProjectID      string              `json:"projectId,omitempty"`
	AutomationID   string              `json:"automationId,omitempty"`
	TargetID       string              `json:"targetId,omitempty"`
	ConversationID string              `json:"conversationId,omitempty"`
	RuntimeID      string              `json:"runtimeId,omitempty"`
	Skills         []Skill             `json:"skills,omitempty"`
	History        []Message           `json:"history,omitempty"`
	LastExecution  *Execution          `json:"lastExecution,omitempty"`
	TaskDraft      *TaskDraft          `json:"taskDraft,omitempty"`
	// PlatformAuthority 冻结个人平台代理实际读取的授权依据，回复重试前仍需重新验证。
	PlatformAuthority *PlatformAuthority `json:"platformAuthority,omitempty"`
	AssistantTurn     *AssistantTurn     `json:"assistantTurn,omitempty"`
}

// PlatformAuthority 不保存资源正文和凭据；只保存当前身份指纹及只读查询的有界复验依据。
type PlatformAuthority struct {
	Fingerprint  string              `json:"fingerprint"`
	Reads        []PlatformReadCheck `json:"reads,omitempty"`
	ResetHistory bool                `json:"resetHistory,omitempty"`
}

type PlatformReadCheck struct {
	OperationID string          `json:"operationId"`
	Query       json.RawMessage `json:"query,omitempty"`
	Body        json.RawMessage `json:"body,omitempty"`
	DataSHA256  string          `json:"dataSha256"`
}

// TaskDraft 是会话内尚未提交的 Task 创建意图；Task 领域在确认创建前不知道它的存在。
//
// 每次字段修改 Revision 加一，卡片与文本指令都以 ID+Revision 做 CAS。
// PendingConfirmRevision 只记录已展示确认摘要的修订号，不属于修改；
// Creation 非空表示确认已被接受：creating 期间草稿只读，由后台按同一幂等键创建；
// rejected 表示创建被明确拒绝，用户可返回修改。
// SubmittedRevision/SubmittedTaskID 非空后草稿只读，同修订号重复确认返回同一 TaskID。
// FlowInputSpecs 是所选 Release 输入定义的展示快照，创建前仍按服务端定义重新校验。
type TaskDraft struct {
	ID                     string              `json:"id"`
	Revision               uint64              `json:"revision"`
	WorkspaceID            string              `json:"workspaceId"`
	Title                  string              `json:"title,omitempty"`
	Requirement            string              `json:"requirement,omitempty"`
	KnowledgeBaseIDs       []string            `json:"knowledgeBaseIds,omitempty"`
	GitConnectorID         string              `json:"gitConnectorId,omitempty"`
	Repository             string              `json:"repository,omitempty"`
	RepositoryName         string              `json:"repositoryName,omitempty"`
	BaseBranch             string              `json:"baseBranch,omitempty"`
	FlowID                 string              `json:"flowId,omitempty"`
	FlowVersion            string              `json:"flowVersion,omitempty"`
	FlowInputSpecs         []TaskDraftInput    `json:"flowInputSpecs,omitempty"`
	FlowInputs             map[string]string   `json:"flowInputs,omitempty"`
	ModelRef               *imgateway.ModelRef `json:"modelRef,omitempty"`
	PendingConfirmRevision uint64              `json:"pendingConfirmRevision,omitempty"`
	Creation               *TaskDraftCreation  `json:"creation,omitempty"`
	SubmittedRevision      uint64              `json:"submittedRevision,omitempty"`
	SubmittedTaskID        string              `json:"submittedTaskId,omitempty"`
	UpdatedAt              time.Time           `json:"updatedAt"`
}

// Task 草稿创建状态。rejected 表示创建被明确拒绝（未创建）；timed_out 表示等待超时、结果未确认，
// 同一修订号可重新确认并沿用同一幂等键。
const (
	TaskDraftCreating = "creating"
	TaskDraftRejected = "rejected"
	TaskDraftTimedOut = "timed_out"
)

// TaskDraftCreation 是已被接受的一次创建。IdempotencyKey 固定为 lark-draft-<草稿ID>-r<Revision>，
// 重试与重启恢复都沿用它；Notice 只在 rejected/timed_out 时保存可展示的 Console 指引，不含原始错误。
type TaskDraftCreation struct {
	Revision       uint64    `json:"revision"`
	IdempotencyKey string    `json:"idempotencyKey"`
	State          string    `json:"state"`
	Notice         string    `json:"notice,omitempty"`
	AcceptedAt     time.Time `json:"acceptedAt"`
}

// TaskDraftInput 描述一个 Flow 输入；Required 已按“缺省即必填”展开。
type TaskDraftInput struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

// Clone 返回不与原草稿共享切片、映射或模型引用的副本；nil 返回 nil。
func (draft *TaskDraft) Clone() *TaskDraft {
	if draft == nil {
		return nil
	}
	copied := *draft
	copied.KnowledgeBaseIDs = append([]string(nil), draft.KnowledgeBaseIDs...)
	copied.FlowInputSpecs = append([]TaskDraftInput(nil), draft.FlowInputSpecs...)
	if draft.FlowInputs != nil {
		copied.FlowInputs = make(map[string]string, len(draft.FlowInputs))
		for name, value := range draft.FlowInputs {
			copied.FlowInputs[name] = value
		}
	}
	if draft.ModelRef != nil {
		model := *draft.ModelRef
		copied.ModelRef = &model
	}
	if draft.Creation != nil {
		creation := *draft.Creation
		copied.Creation = &creation
	}
	return &copied
}

type Input struct {
	// Event 来自持久 inbox，不接受用户参数；供业务冻结本次回复来源。
	Event            *Event
	PlatformBotID    string
	Command          string
	Args             []string
	Text             string
	IdempotencyKey   string
	ReplyID          string
	AssistantVersion uint64
	// Progress 发布累计可见文本，不包含推理或工具参数；错误必须停止生成。
	Progress func(context.Context, string) error
	// ProgressWithAuthority 将同一累计正文及其读取依据一起冻结到待投递快照。
	ProgressWithAuthority func(context.Context, string, PlatformAuthority) error
	// ProgressSnapshot 原子发布累计正文、读取证明和同一回合的单调显示投影。
	ProgressSnapshot func(context.Context, string, PlatformAuthority, *imgateway.AssistantTurnView) error
}

// Result.TaskDrafts 是本次处理后需要刷新的草稿卡片；每份草稿按 ID 更新同一张卡片，
// 卡片版本由渠道按保存后的 Session revision 赋值。
// Result.Operation 登记会话提交后要由后台持续推进的操作（Operation=true），与会话、回复在同一事务入队；
// 它不能与 Execution 同时出现。
// Result.AgentRuns 是需要刷新的运行卡，每次运行按 RunID 更新同一张卡片。
// Result.KeepSession 表示只投递卡片、不保存会话，用于运行卡刷新和审批这类不改变会话的操作。
type Result struct {
	PlainText   bool
	ReplyTo     string
	Threaded    bool
	Acknowledge bool

	Assistant       *imgateway.AssistantTurnView
	ReplyID         string
	QuestionUpdates []imgateway.UserQuestionView
	TaskDrafts      []imgateway.TaskDraftView
	AgentRuns       []imgateway.AgentRunView
	KeepSession     bool
	Session         Session
	Text            string
	Execution       *Execution
	Operation       *Execution
}
type PollResult struct {
	Done bool
	Text string
}

// Backend 每次重新验证 Actor 与资源权限；执行请求按 Input.IdempotencyKey 幂等。
// Process 返回的新 Session 由渠道与回复一起持久化，不能由实现自行跨会话改路由。
type Backend interface {
	Resolve(context.Context, Event) (Actor, error)
	Process(context.Context, Actor, Session, Input) (Result, error)
	Poll(context.Context, Actor, Session, Execution) (PollResult, error)
	CanDeliver(context.Context, Actor, Session) error
}

type Policy struct {
	Provider  string `json:"provider"`
	TenantID  string `json:"tenantId"`
	Threaded  bool   `json:"threaded"`
	Revision  uint64 `json:"revision"`
	UpdatedBy string `json:"updatedBy"`
}

type Route struct {
	Kind     string
	ScopeID  string
	RootID   string
	Threaded bool
}

type Job struct {
	ID         string
	Event      Event
	Snapshot   *Session
	Execution  *Execution
	ReplyTo    string
	Threaded   bool
	Attempts   int
	LeaseToken string
}

type Reply struct {
	PlainText         bool
	ID                string
	Event             Event
	Session           *Session
	Text              string
	ReplyTo           string
	Threaded          bool
	Attempts          int
	LeaseToken        string
	Streaming         bool
	Revision          int64
	Delivery          json.RawMessage
	ExternalMessageID string
	View              *imgateway.ConversationView
	Related           []Reply
}

// GatewayReply 移除平台授权所需的 Event 和 Session，只保留已冻结的发送合同。
// 输入 → 输出：ReplyTo 有值时保持原路由；否则优先冻结 Event.ThreadID，再退回
// Event.MessageID。返回值与原 Reply 共享只读 Delivery JSON，不修改租约或修订。
func (reply Reply) GatewayReply() imgateway.Reply {
	replyTo := reply.ReplyTo
	if replyTo == "" {
		replyTo = reply.Event.ThreadID
	}
	if replyTo == "" {
		replyTo = reply.Event.MessageID
	}
	chatType := imgateway.ChatTypeDirect
	if reply.Event.Group {
		chatType = imgateway.ChatTypeGroup
	}
	return imgateway.Reply{
		PlainText:         reply.PlainText,
		ID:                reply.ID,
		Provider:          reply.Event.Provider,
		TenantID:          reply.Event.TenantID,
		ChatID:            reply.Event.ChatID,
		ChatType:          chatType,
		ReplyTo:           replyTo,
		Threaded:          reply.Threaded,
		Text:              reply.Text,
		Streaming:         reply.Streaming,
		Revision:          reply.Revision,
		LeaseToken:        reply.LeaseToken,
		Delivery:          reply.Delivery,
		ExternalMessageID: reply.ExternalMessageID,
		AnswerActions:     replySupportsAnswerActions(reply),
		View:              reply.View,
	}
}

// Store 负责 durable inbox、同一外部聊天顺序处理和原子状态/回复提交。
// ClaimJob 串行化同一 provider/tenant/chat/sender；租约过期允许恢复。
type Store interface {
	Enqueue(context.Context, Event) error
	ClaimJob(context.Context, string, string, string, time.Time, time.Duration) (*Job, error)
	LoadSession(context.Context, Session) (Session, error)
	ListSessions(context.Context, Session) ([]Session, error)
	LoadPolicy(context.Context, string, string) (Policy, error)
	ResolveRoute(context.Context, Event, Policy) (Route, error)
	LookupRoute(context.Context, string, string, string, string) (Route, error)
	FinishJob(context.Context, Job, *Session, *Policy, *Reply, *Job) error
	PublishProgress(context.Context, Job, Reply) error
	RetryJob(context.Context, Job, time.Time, string) error
	ClaimReply(context.Context, string, string, string, time.Time, time.Duration) (*Reply, error)
	FinishReply(context.Context, Reply) error
	RetryReply(context.Context, Reply, time.Time, string) error
}

// Sender 只投递已授权文本；id 为稳定去重键，threaded=false 时发送到主聊天。
// AcknowledgementSender 为已受理执行添加轻量反馈；失败不撤销已创建的执行。
type AcknowledgementSender interface {
	Acknowledge(context.Context, Reply) error
}

type Sender interface {
	SendBotReply(context.Context, Reply) error
}

// ConversationBackend 复用当前会话领域服务；投影读取不改变成员、模型或问题状态。
type ConversationBackend interface {
	ProjectConversation(context.Context, Actor, Session, *Execution) (ConversationViews, error)
	ProcessControl(context.Context, Actor, Session, ControlInput) (Result, error)
}
type ConversationViews struct {
	Control   *imgateway.SessionControlView
	Answer    *imgateway.AnswerView
	Questions []imgateway.UserQuestionView
}
type ControlInput struct {
	Values           []string
	QuestionRevision uint64
	MemberRevision   uint64
	Action           string
	Value            string
	Text             string
	QuestionID       string
	ExpectedRevision uint64
	Answers          json.RawMessage
	IdempotencyKey   string
	Execution        *Execution
	// Task 草稿操作：ExpectedRevision 是草稿修订号，Field 与 Inputs 保持卡片提交的原值。
	DraftID string
	Field   string
	Inputs  map[string]string
	// Card 是被操作卡片的已保存投影；自带状态的卡片（如运行卡）据此定位对象，不依赖会话当前目标。
	Card *imgateway.ConversationView
}

// QuestionAnswerValidator 在回调被接纳前检查已持久问题的 Schema，失败时保留原表单。
// 这里只校验展示合同，异步执行仍需读取领域问题并再次校验。
type QuestionAnswerValidator interface {
	ValidateQuestionAnswer(json.RawMessage, json.RawMessage) error
}

// TaskDraftActionValidator 在草稿表单回调入队前按当前草稿校验取值；拒绝时卡片不变、
// 已填内容保留在客户端。执行阶段仍经草稿服务按修订号重新校验。
type TaskDraftActionValidator interface {
	ValidateTaskDraftAction(Session, imgateway.CardAction) error
}

// OperationBackend 推进 Result.Operation 登记的后台操作。操作任务复用执行轮询的持久队列：
// 不占用聊天顺序门，租约过期可被其他工作者领取，失败按退避重试，直到 Backend 收束或等待超时。
//
// AdvanceOperation 读取当前会话：依赖故障返回错误（渠道退避重试，Backend 必须按原幂等键重放）；
// 成功或业务拒绝都返回收束后的会话与卡片；操作已收束或不再适用时原样返回会话。
// AbandonOperation 在操作者身份已被撤销时调用，只能释放会话中的等待状态，不得调用领域服务。
// ExpireOperation 在会话已读取后的任一重试路径（身份解析故障、推进失败）上调用：等待未超时返回 false，
// 渠道继续退避；已超时返回收束为“结果未确认”的会话与卡片，渠道以会话所有人结束任务。
// 调用时身份可能无法解析，因此只能改写会话中的等待状态，不得调用领域服务或展示新的领域信息。
type OperationBackend interface {
	AdvanceOperation(context.Context, Actor, Session, Execution) (Result, error)
	AbandonOperation(Session, Execution) Result
	ExpireOperation(Session, Execution) (Result, bool)
}

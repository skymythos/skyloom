// Package agentchannel 持有聊天绑定、逐次授权与 Agent 会话投影。
// 供应商协议和卡片渲染位于 IM 插件；本包通过 imgateway 合同保留原业务事务与发件箱。
package conversation

import (
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"

	"errors"
	"strings"
	"time"
)

var (
	ErrInvalid             = imgateway.ErrInvalid
	ErrNotFound            = imgateway.ErrNotFound
	ErrForbidden           = imgateway.ErrForbidden
	ErrIdempotencyConflict = errors.New("lark channel idempotency conflict")
	// ErrConflict reports a write whose expected revision no longer matches the
	// stored row: the record was created or changed concurrently.
	ErrConflict        = imgateway.ErrConflict
	ErrGroupChatClosed = errors.New("lark channel group chat is closed")
	// ErrGroupNotBound reports a group message. A group binding is a flow
	// result destination; member messages in groups are not routed here.
	ErrGroupNotBound = errors.New("lark channel group chat does not route messages")
	// ErrChatNotBound 表示没有聊天路由，不能将其解释为登录身份无效。
	ErrChatNotBound = errors.New("lark channel chat is not bound")
	// ErrChatDisabled reports a direct chat whose binding is disabled.
	ErrChatDisabled = errors.New("lark channel chat binding is disabled")
	// ErrThreadRebound reports a thread whose frozen identity no longer
	// matches the chat binding.
	ErrThreadRebound = imgateway.ErrThreadRebound
	// ErrChatNotAllowlisted reports a chat that the Workspace's bindable-chat
	// allowlist does not contain while enforcement is on.
	ErrChatNotAllowlisted = errors.New("lark channel chat is not on the Workspace allowlist")
	ErrLeaseLost          = imgateway.ErrLeaseLost
)

// Receipt failure codes and ignore reasons recorded on EventReceipt. They are
// stable strings because operators query them directly.
const (
	FailureGroupChatClosed    = "group_chat_closed"
	FailureGroupNotBound      = "group_not_bound"
	FailureDirectChatNotBound = "direct_chat_not_bound"
	// FailureChatDisabled records a message from a direct chat whose binding
	// is disabled.
	FailureChatDisabled       = "chat_disabled"
	FailurePrincipalForbidden = "principal_forbidden"
	FailureThreadRebound      = "thread_rebound"
	// FailureChatNotAllowlisted records a message from a chat the Workspace
	// allowlist does not contain.
	FailureChatNotAllowlisted = "chat_not_allowlisted"
	// FailureSubmitFailed marks a message whose Workspace Agent submission
	// failed for a non-rejection reason. It is the only rejected receipt a
	// provider retry may re-run: the message binding keeps its submit key so
	// the retry converges on one Turn.
	FailureSubmitFailed = "submit_failed"
)

type ChatType = imgateway.ChatType

const ChatTypeDirect = imgateway.ChatTypeDirect
const ChatTypeGroup = imgateway.ChatTypeGroup

type ReceiptState string

const (
	ReceiptReceived  ReceiptState = "received"
	ReceiptSubmitted ReceiptState = "submitted"
	ReceiptRejected  ReceiptState = "rejected"
	// ReceiptIgnored records a group message that was neither rejected nor
	// submitted: the bot was not mentioned and no thread session exists yet.
	ReceiptIgnored ReceiptState = "ignored"
)

// EventReceipt makes provider-level retries safe. PayloadSHA256 rejects a
// provider that reuses an event id for different content.
type EventReceipt struct {
	Provider      string
	TenantID      string
	EventID       string
	PayloadSHA256 string
	State         ReceiptState
	FailureCode   string
	ReceivedAt    time.Time
	UpdatedAt     time.Time
}

// ThreadBinding is provisioned explicitly. Neither a Workspace nor an
// AgentBot can be inferred from an external chat id or a message body.
type ThreadBinding struct {
	Provider         string
	TenantID         string
	ExternalChatID   string
	ExternalThreadID string
	UserID           string
	WorkspaceID      string
	AgentBotID       string
	ConversationID   string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// ChatBinding is an administrator-created route. A direct binding authorizes
// one linked user to start new Agent sessions from a direct chat and can also
// receive that user's flow results. A group binding makes one group chat a
// flow result destination of its Workspace.
// Each Lark thread of a direct chat receives its own immutable ThreadBinding
// and conversation.
type ChatBinding struct {
	Provider       string    `json:"provider"`
	TenantID       string    `json:"tenantId"`
	ExternalChatID string    `json:"externalChatId"`
	ChatType       ChatType  `json:"chatType"`
	UserID         string    `json:"userId"`
	WorkspaceID    string    `json:"workspaceId"`
	AgentBotID     string    `json:"agentBotId"`
	Enabled        bool      `json:"enabled"`
	Revision       uint64    `json:"revision"`
	UpdatedBy      string    `json:"updatedBy,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// normalized fills the defaults that pre-group rows and older callers omit:
// an empty ChatType is a direct binding and an empty Revision is 1. A group
// binding is a flow result destination and never stores a user or AgentBot.
func (binding ChatBinding) Normalized() ChatBinding { return binding.normalized() }

func (binding ChatBinding) normalized() ChatBinding {
	if binding.ChatType == "" {
		binding.ChatType = ChatTypeDirect
	}
	if binding.Revision == 0 {
		binding.Revision = 1
	}
	if binding.ChatType == ChatTypeGroup {
		binding.UserID, binding.AgentBotID = "", ""
	}
	return binding
}

func (binding ChatBinding) Valid() bool { return binding.valid() }

func (binding ChatBinding) valid() bool {
	binding = binding.normalized()
	if strings.TrimSpace(binding.Provider) == "" || strings.TrimSpace(binding.TenantID) == "" || strings.TrimSpace(binding.ExternalChatID) == "" || strings.TrimSpace(binding.WorkspaceID) == "" {
		return false
	}
	switch binding.ChatType {
	case ChatTypeDirect:
		// A direct chat is a member's own Agent Session.
		return strings.TrimSpace(binding.UserID) != "" && strings.TrimSpace(binding.AgentBotID) != ""
	case ChatTypeGroup:
		// A group binding is a flow result destination of its Workspace.
		return true
	}
	return false
}

// IsGroup reports whether the binding is a group binding.
func (binding ChatBinding) IsGroup() bool { return binding.normalized().ChatType == ChatTypeGroup }

type MessageState string

const (
	MessagePending   MessageState = "pending"
	MessageSubmitted MessageState = "submitted"
	// MessageFailed records a submission that the Workspace Agent port did
	// not accept for a non-rejection reason. The row keeps its submit key;
	// BeginMessage re-arms a failed row to pending so a retry of the same
	// message re-submits under the original idempotency key.
	MessageFailed MessageState = "failed"
)

// MessageBinding is the durable message-to-Turn idempotency boundary.
type MessageBinding struct {
	Provider          string
	TenantID          string
	ExternalMessageID string
	EventID           string
	ExternalChatID    string
	ExternalThreadID  string
	SenderExternalID  string
	UserID            string
	WorkspaceID       string
	AgentBotID        string
	ConversationID    string
	SubmitKey         string
	TurnID            string
	State             MessageState
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type OutboxState = imgateway.OutboxState

const OutboxQueued = imgateway.OutboxQueued
const OutboxLeased = imgateway.OutboxLeased
const OutboxDelivered = imgateway.OutboxDelivered
const OutboxDeadLetter = imgateway.OutboxDeadLetter

type Outbox = imgateway.Outbox

type Mention = imgateway.Mention

type InboundEvent = imgateway.InboundEvent

func (binding ThreadBinding) Valid() bool { return binding.valid() }

func (binding ThreadBinding) valid() bool {
	return strings.TrimSpace(binding.Provider) != "" && strings.TrimSpace(binding.TenantID) != "" && strings.TrimSpace(binding.ExternalChatID) != "" && strings.TrimSpace(binding.ExternalThreadID) != "" && strings.TrimSpace(binding.UserID) != "" &&
		strings.TrimSpace(binding.WorkspaceID) != "" && strings.TrimSpace(binding.AgentBotID) != "" &&
		strings.TrimSpace(binding.ConversationID) != ""
}

// ThreadLocator is the provider boundary identity. Chat and thread are kept
// separate because a provider may represent an unthreaded DM with a stable
// chat id and an empty-looking root thread id; adapters must normalize both.
type ThreadLocator struct{ Provider, TenantID, ExternalChatID, ExternalThreadID string }

func (value ThreadLocator) valid() bool {
	return strings.TrimSpace(value.Provider) != "" && strings.TrimSpace(value.TenantID) != "" && strings.TrimSpace(value.ExternalChatID) != "" && strings.TrimSpace(value.ExternalThreadID) != ""
}

// KnownSender 是工作区里已经给机器人发过消息的成员。投递只使用这份名单里的 open_id。
type KnownSender struct {
	Provider       string
	TenantID       string
	ExternalUserID string
}

// ChatLocator is the delivery identity of a message that has no originating
// member message: a flow result posts into a bound chat. ThreadLocator
// cannot express that, because it requires a thread.
type ChatLocator struct{ Provider, TenantID, ExternalChatID, ExternalThreadID string }

func (value ChatLocator) valid() bool {
	return strings.TrimSpace(value.Provider) != "" && strings.TrimSpace(value.TenantID) != "" && strings.TrimSpace(value.ExternalChatID) != ""
}

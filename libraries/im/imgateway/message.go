package imgateway

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"strings"
	"time"
)

type ChatType string

const (
	ChatTypeDirect ChatType = "direct"
	ChatTypeGroup  ChatType = "group"
)

type OutboxState string

const (
	OutboxQueued     OutboxState = "queued"
	OutboxLeased     OutboxState = "leased"
	OutboxDelivered  OutboxState = "delivered"
	OutboxDeadLetter OutboxState = "dead_letter"
)

// Outbox contains a provider-neutral payload. A future Lark SDK adapter owns
// rendering and delivery, while this package owns retries and leases.
type Outbox struct {
	ID             string
	DedupeKey      string
	Kind           string
	Payload        []byte
	State          OutboxState
	Attempts       int
	AvailableAt    time.Time
	LeaseOwner     string
	LeaseToken     string
	LeaseUntil     *time.Time
	LastError      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	DeliveredAt    *time.Time
	DeadLetteredAt *time.Time
}

// Mention is one @-reference carried by an inbound message. Key is the
// provider placeholder that appears inside the text (Lark: "@_user_1").
type Mention struct {
	Key        string
	ExternalID string
	Name       string
	IsBot      bool
}

type InboundEvent struct {
	Attachments []groupcontext.Attachment `json:"attachments,omitempty"`
	Provider    string
	// Role 模式为连接命名空间，与 RoleIngress.ExternalScope 一致。
	TenantID          string
	ExternalChatID    string
	ExternalChatName  string
	EventID           string
	ExternalMessageID string
	ExternalThreadID  string
	RootMessageID     string
	ParentMessageID   string
	// ReplyInThread 由可信适配器识别已有话题或显式 /topic 指令；自身消息锚点不代表话题。
	ReplyInThread    bool
	SenderExternalID string
	ChatType         ChatType
	// GroupCoverage 由可信适配器声明；仅 @ 或订阅范围未知时不能声称掌握全部讨论。
	GroupCoverage MessageCoverage
	Text          string
	// RawText 保留供应商原文，供跨 Bot 共享日志去重；Text 保留当前 Bot 的指令解析结果。
	RawText string
	// UnsupportedContent marks an inbound non-text message. Its body is never
	// synthesized into Text, so an adapter hook may send a fixed capability
	// reply without letting untrusted attachment data reach a model.
	UnsupportedContent bool
	// MentionedBot 由适配器从可信供应商字段识别，只有定向调用才可发起群执行；
	// 它不创建新的 GroupChat 或供应商话题。MentionAll 单独记录全员提及。
	MentionedBot bool
	MentionAll   bool
	Mentions     []Mention
	Payload      []byte
	OccurredAt   time.Time

	// 以下字段只在角色 Bot 连接上由适配器从可信配置和供应商原始事件注入，绝不
	// 采信消息正文；旧的组织平台 Bot 路径保持零值。
	//
	// ConnectionID / ManagedAgentID / ExternalScope / BindingGeneration 来自冻结的
	// RoleIngress；ReceiverExternalBotID 是接收这条消息的 Bot 用户身份（Lark 为
	// bot.open_id）。它们标识“哪个角色 Bot 收到了消息”，不是平台助手 Bot。
	ConnectionID          string
	ManagedAgentID        string
	ExternalScope         string
	ReceiverExternalBotID string
	BindingGeneration     uint64
	// SenderKind 由供应商 sender_type 得到；角色事件只会以 SenderKindUser 到达
	// InboundHook。
	SenderKind SenderKind
	// SenderOpenID / SenderUnionID / SenderUserID 保持供应商原始身份命名空间：
	// open_id 随 App 变化，union_id 仅在同一开发者的多个 App 间一致，user_id
	// 需要额外权限才会返回。这里按实际有无填写；本层不恢复 Fusion 用户，调用方
	// 不能按裸 ID 或邮箱合并不同命名空间的身份。
	SenderOpenID      string
	SenderUnionID     string
	SenderUserID      string
	SenderTenantKey   string
	ReceiverTenantKey string
	// CallbackRequestID 记录供应商当前入站帧的请求 ID（如企微智能机器人 headers.req_id），供被动流式回复关联。
	CallbackRequestID string
}

// RoleIngress 返回事件上携带的角色连接身份，供消费者与自己冻结的连接记录比对。
// 旧的平台助手事件返回零值。
func (event InboundEvent) RoleIngress() RoleIngress {
	return RoleIngress{ConnectionID: event.ConnectionID, ManagedAgentID: event.ManagedAgentID, ExternalScope: event.ExternalScope, ExternalBotID: event.ReceiverExternalBotID, BindingGeneration: event.BindingGeneration}
}

func (event InboundEvent) Digest() string {
	digest := sha256.Sum256(event.Payload)
	return hex.EncodeToString(digest[:])
}

// valid requires request text except for a group message that @-mentions the
// bot: that bare mention is delivered so the member can be told to add the
// request (see IgnoreEmptyMention). Direct chats still require text.
func (event InboundEvent) Valid() bool {
	// 角色身份要么完整、要么完全没有；带角色身份的事件还必须来自明确的人类
	// 发送者，Bot、未知发送者的事件永远不是有效的入站请求。
	if role := event.RoleIngress(); !role.IsZero() {
		if active, err := role.Mode(); err != nil || !active || event.SenderKind != SenderKindUser {
			return false
		}
	}
	return strings.TrimSpace(event.Provider) != "" && strings.TrimSpace(event.TenantID) != "" && strings.TrimSpace(event.ExternalChatID) != "" && strings.TrimSpace(event.EventID) != "" && strings.TrimSpace(event.ExternalMessageID) != "" &&
		strings.TrimSpace(event.ExternalThreadID) != "" && strings.TrimSpace(event.SenderExternalID) != "" &&
		(strings.TrimSpace(event.Text) != "" || event.EmptyMention() || event.UnsupportedContent) && (event.ChatType == ChatTypeDirect || event.ChatType == ChatTypeGroup)
}

// emptyMention reports a group message that mentions the bot without text.
func (event InboundEvent) EmptyMention() bool {
	return event.ChatType == ChatTypeGroup && event.MentionedBot && strings.TrimSpace(event.Text) == ""
}

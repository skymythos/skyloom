package imgateway

import (
	"context"
	"encoding/json"
)

// Reply 是渠道无关的投递请求。Delivery 由具体渠道解释；网关只保存和回传其
// 原始 JSON 检查点，因而新增渠道状态不要求修改平台领域或持久化协调逻辑。
// 输入 → 输出：发送方收到当前 Reply 和上一次 Delivery，成功后可用新的 JSON
// 调用 ReplyDeliveryStore 保存；租约或修订的并发约束由拥有存储的实现负责。
type Reply struct {
	PlainText bool
	ID        string
	Provider  string
	TenantID  string
	ChatID    string
	// ChatType 来自原入站会话，主动发送不得按裸群 ID 或当前界面选择推断受众。
	ChatType   ChatType
	ReplyTo    string
	Threaded   bool
	Text       string
	Streaming  bool
	Revision   int64
	LeaseToken string
	Delivery   json.RawMessage
	// ProgressReplyID 由受信 outbox 在封存进度后设置，允许最终回复接管该条进度消息。
	ProgressReplyID string
	// ExternalMessageID 是已发送消息的中性定位；不包含供应商私有卡片状态。
	ExternalMessageID string
	// DeliveryReceiptID 是供应商确认受理的回执，不能用来更新或定位外部消息。
	DeliveryReceiptID string
	// InboundRequestID 为触发本轮回复的入站回调请求 ID（如企微 headers.req_id），供被动流式回复关联。
	InboundRequestID string
	// AnswerActions 仅在业务确认这是可继续的助手回答时开启。
	AnswerActions bool
	Setup         *RoleSetupCard
	Interaction   *InteractionView
	View          *ConversationView
	ScheduleProposal *ScheduleProposalCard

	// 角色 Bot 连接的冻结投递身份。它们由创建 Reply 的持久化记录注入，适配器发送
	// 前要求与自身当前的 RoleIngress 完全一致：跨连接、旧代次、不同 scope 或不同
	// Bot 身份一律拒绝，绝不改投到当前连接。ExternalBotID 是发送方 Bot 用户身份。
	// 全部为零表示组织平台 Bot 回复；平台助手适配器会拒绝带角色身份的 Reply。
	ConnectionID      string
	ManagedAgentID    string
	ExternalScope     string
	ExternalBotID     string
	BindingGeneration uint64
}

// RoleIngress 返回 Reply 冻结的角色连接身份；平台助手 Reply 返回零值。
func (reply Reply) RoleIngress() RoleIngress {
	return RoleIngress{ConnectionID: reply.ConnectionID, ManagedAgentID: reply.ManagedAgentID, ExternalScope: reply.ExternalScope, ExternalBotID: reply.ExternalBotID, BindingGeneration: reply.BindingGeneration}
}

// AcknowledgementSender 为已受理消息添加渠道反馈；同一消息重试必须幂等。
type AcknowledgementSender interface {
	Acknowledge(context.Context, Reply) error
}

// ReplySender 只接收已完成平台授权的通用回复，不能取得平台身份或会话状态。
type ReplySender interface {
	SendBotReply(context.Context, Reply) error
}

// OutboundMedia 描述待向 IM 会话主动发送的图片或文件附件。
type OutboundMedia struct {
	Name     string
	MimeType string
	Data     []byte
}

// MediaSender 为支持出站图片/文件附件上传与发送的可选适配器接口。
type MediaSender interface {
	SendBotMedia(context.Context, Reply, OutboundMedia) error
}

// ReplyDeliveryStore 在回复当前投递租约有效时保存渠道检查点。
// 输入 → 输出：reply 给出稳定回复 ID、租约和修订，delivery 是渠道拥有的有效
// JSON；成功后下一次 Reply 携带该原始 JSON。实现应拒绝失效租约，且不得解释
// delivery 的渠道字段，从而保留恢复所需的渠道私有状态。
type ReplyDeliveryStore interface {
	SaveReplyDelivery(context.Context, Reply, json.RawMessage) error
}

// InteractionView 只含已授权事项摘要；按钮携带随机token，不含可篡改的来源路由。
type InteractionView struct {
	Title   string              `json:"title"`
	State   string              `json:"state"`
	Result  string              `json:"result,omitempty"`
	Actions []InteractionButton `json:"actions"`
}
type InteractionButton struct {
	Label          string `json:"label"`
	ActionToken    string `json:"actionToken"`
	RequiresReason bool   `json:"requiresReason"`
}

type ScheduleProposalCard struct {
	ProposalID string `json:"proposalId"`
	Title      string `json:"title,omitempty"`
	State      string `json:"state,omitempty"`
}

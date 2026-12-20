package imgateway

// Outbox kinds. Every kind replies into the originating Lark thread; the
// adapter decides the rendering. turn.accepted is the design's "ack" and
// answers the exact accepted message, turn.failed is its "failure".
// turn.rejected answers a message that produced no Turn on purpose (bare
// mention, rebound thread) with a short instruction.
// OutboxKindProgress is the design's "progress": one interactive card per
// Turn, patched in place.
const (
	OutboxKindTurnAccepted   = "turn.accepted"
	OutboxKindAssistantReply = "assistant.reply"
	OutboxKindTurnFailed     = "turn.failed"
	OutboxKindTurnRejected   = "turn.rejected"
	OutboxKindProgress       = "progress"
	// OutboxKindFlowCompleted 把一次编排 Run 的结论和产物链接发到流程选定的去向。
	// 它是唯一不锚定在轮次上的类型：不回复成员消息，发一条新消息。
	OutboxKindFlowCompleted = "flow.completed"
)

// outboxPayload is the provider-neutral delivery envelope shared by all kinds.
type OutboxPayload struct {
	PlatformBotID string `json:"platformBotId,omitempty"`
	OriginAppID   string `json:"originAppId,omitempty"`
	OriginGroup   bool   `json:"originGroup,omitempty"`
	// ConnectionID 与源消息只由可信 Run 来源填入；发送时复核连接和执行代次。
	ConnectionID        string `json:"connectionId,omitempty"`
	OriginMessageID     string `json:"originMessageId,omitempty"`
	ExecutionGeneration uint64 `json:"executionGeneration,omitempty"`
	Provider            string `json:"provider"`
	TenantID            string `json:"tenantId"`
	ExternalChatID      string `json:"externalChatId"`
	// ExternalUserID 是成员 open_id。只在把编排结果发给已知成员时设置，此时 ExternalChatID 为空。
	ExternalUserID    string `json:"externalUserId,omitempty"`
	ExternalThreadID  string `json:"externalThreadId"`
	ExternalMessageID string `json:"externalMessageId,omitempty"`
	ConversationID    string `json:"conversationId"`
	TurnID            string `json:"turnId"`
	Text              string `json:"text,omitempty"`
	// FlowCompletion 由终态事件投影；适配器可以使用原生卡片，旧载荷继续使用 Text。
	FlowCompletion *FlowCompletionView `json:"flowCompletion,omitempty"`
	// Card is set for OutboxKindProgress only. The adapter renders it; the
	// envelope stays provider-neutral.
	Card *ProgressCard `json:"card,omitempty"`
	// Sequence is the design's dedupe third component (turnId + kind +
	// sequence). For a patched card it is the native-session event sequence
	// the card reflects, so an operator can tell two updates apart.
	Sequence uint64 `json:"sequence,omitempty"`
	RunID    string `json:"runId,omitempty"`
	// WorkspaceID is set for OutboxKindFlowCompleted only. It names the
	// Workspace of the Run, which the group binding must still belong to when
	// the notice is sent.
	WorkspaceID string `json:"workspaceId,omitempty"`
}

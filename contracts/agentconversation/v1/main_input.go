package agentconversationv1

import "time"

const OperationMainInputAccept = "main.input.accept"
const OperationMainTurnStop = "main.turn.stop"

const (
	MainInputReceived  = "received"
	MainInputAccepted  = "accepted"
	MainInputDelivered = "delivered"
	MainInputUnknown   = "unknown"
	MainInputCancelled = "cancelled"
	MainInputFailed    = "failed"
)

// MainInputReceipt 属于一条持久用户消息；TurnID 是实际处理它的主会话执行，
// 不为补充消息另开模型执行。received/accepted 仅证明接收，delivered 才证明
// 输入进入下一次模型上下文；这仍不代表用户要求的外部操作已经完成。
// 例如同一 idempotency key 重放返回同一 ID；未知投递保留 unknown，不能自动改成新输入。
type MainInputReceipt struct {
	ID          string    `json:"id"`
	MessageID   string    `json:"messageId"`
	TurnID      string    `json:"turnId"`
	State       string    `json:"state"`
	FailureCode string    `json:"failureCode,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

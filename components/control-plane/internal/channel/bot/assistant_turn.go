package botchannel

import (
	"encoding/json"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const AssistantConfirmationOperation = "assistant-confirmation"
const AssistantReportOperation = "assistant-report"

// AssistantTurn 是助手回合权威；模型凭据和供应商卡片状态均不进入此结构。
// 一次会话只允许一个未收束回合，确认与只读报告分为两个持久后台阶段。
type AssistantTurn struct {
	ID           string                       `json:"id"`
	Version      uint64                       `json:"version"`
	State        string                       `json:"state"`
	ReplyID      string                       `json:"replyId"`
	RequestID    string                       `json:"requestId"`
	OriginalText string                       `json:"originalText"`
	Text         string                       `json:"text"`
	ContextEpoch uint64                       `json:"contextEpoch"`
	Fingerprint  string                       `json:"fingerprint"`
	Pending      *AssistantPreparedOperation  `json:"pending,omitempty"`
	Receipt      json.RawMessage              `json:"receipt,omitempty"`
	Insights     *imgateway.AssistantInsights `json:"insights,omitempty"`
	// ConfirmationObservationID 在事务重放及阶段合并后仍能识别已计量的确认执行。
	ConfirmationObservationID string `json:"confirmationObservationId,omitempty"`
}

// AssistantPreparedOperation 冻结已校验操作；按钮仅引用 ID，不能覆盖执行参数。
type AssistantPreparedOperation struct {
	ID             string          `json:"id"`
	OperationID    string          `json:"operationId"`
	Summary        string          `json:"summary"`
	Query          json.RawMessage `json:"query,omitempty"`
	Body           json.RawMessage `json:"body,omitempty"`
	ContractDigest string          `json:"contractDigest"`
	ExpiresAt      time.Time       `json:"expiresAt"`
}

// View 返回安全展示副本；不把执行参数、身份指纹或原始回执交给渠道。
func (turn *AssistantTurn) View() *imgateway.AssistantTurnView {
	if turn == nil {
		return nil
	}
	view := &imgateway.AssistantTurnView{TurnID: turn.ID, Version: turn.Version, State: turn.State, Insights: turn.Insights}
	if turn.State == "confirmation_required" && turn.Pending != nil {
		view.Confirmation = &imgateway.AssistantConfirmationView{ID: turn.Pending.ID, OperationID: turn.Pending.OperationID, Summary: turn.Pending.Summary}
	}
	return view
}

// Clone 分离会话处理中可修改的状态，避免失败事务污染上一次读取的快照。
func (turn *AssistantTurn) Clone() *AssistantTurn {
	if turn == nil {
		return nil
	}
	copy := *turn
	copy.Receipt = append(json.RawMessage(nil), turn.Receipt...)
	if turn.Pending != nil {
		p := *turn.Pending
		p.Query = append(json.RawMessage(nil), p.Query...)
		p.Body = append(json.RawMessage(nil), p.Body...)
		copy.Pending = &p
	}
	return &copy
}

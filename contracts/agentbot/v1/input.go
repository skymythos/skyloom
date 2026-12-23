package agentbotv1

import "errors"

var ErrInputNotRunning = errors.New("input target is not running")
var ErrInputUnsupported = errors.New("input target does not support steering")

// InputRequest 仅向当前同代 Pi 主执行投递补充，不启动或取消另一个执行。
// QueryOnly=true 只查询同一 InputID；超时后通过查询对账，不重新提交未知输入。
// 例如 target turn 已退出 -> 拒绝，旧 runtime 代次 -> 拒绝，原 inputId 重放 -> 原回执。
type InputRequest struct {
	WorkspaceID       string `json:"workspaceId"`
	ConversationID    string `json:"conversationId"`
	TurnID            string `json:"turnId"`
	InputID           string `json:"inputId"`
	Text              string `json:"text"`
	RuntimeGeneration uint64 `json:"runtimeGeneration"`
	QueryOnly         bool   `json:"queryOnly,omitempty"`
}

// InputReceipt 的 accepted 仅表示原生引擎收下输入，delivered 表示该输入已进入
// 下一次模型上下文。unknown 不授予重放权限，cancelled 不证明外部副作用已撤销。
type InputReceipt struct {
	InputID string `json:"inputId"`
	State   string `json:"state"`
}

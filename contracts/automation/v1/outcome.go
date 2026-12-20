package automation

import (
	"fmt"
	"strings"
	"unicode"
)

// 结果去向的取值上限。
const (
	maxDeliverChatIDSize = 200
	// NodeSucceeded 是节点成功的状态值。
	NodeSucceeded = "succeeded"
)

// DeliverTarget 是 Run 结束后结果的去向。externalChatId 与 externalUserId 恰好一个有值：
// 前者是已启用的群或私聊，后者是已知成员。指定 PlatformBotID 时，成员使用平台企业身份接收私聊。
type DeliverTarget struct {
	PlatformBotID  string `json:"platformBotId,omitempty"`
	ExternalChatID string `json:"externalChatId,omitempty"`
	ExternalUserID string `json:"externalUserId,omitempty"`
}

func validateDeliverTarget(t *DeliverTarget) error {
	if t == nil {
		return nil
	}
	chat, user := t.ExternalChatID, t.ExternalUserID
	if t.PlatformBotID != "" && (!IsPlatformBotConnector(t.PlatformBotID) || len(t.PlatformBotID) > maxDeliverChatIDSize || chat != "" || user == "") {
		return fmt.Errorf("platformBotId requires a platform Bot and externalUserId")
	}
	if (chat == "") == (user == "") {
		return fmt.Errorf("deliverTo requires exactly one of externalChatId or externalUserId")
	}
	id := chat
	if user != "" {
		id = user
	}
	if len(id) > maxDeliverChatIDSize || strings.IndexFunc(id, unicode.IsControl) >= 0 {
		return fmt.Errorf("deliverTo requires exactly one of externalChatId or externalUserId, 1–%d bytes without control characters", maxDeliverChatIDSize)
	}
	return nil
}

// Conclusion 返回 Run 的结论：成功节点中 FinishedAt 最晚且 output.result 是
// 字符串的节点；时间相同时取 id 较大者。没有这样的节点时返回空值。
// Control Plane 的 IM 消息和 Console 都用这条规则。
func (r Run) Conclusion() (nodeID, text string) {
	var best *NodeResult
	for i := range r.Nodes {
		n := &r.Nodes[i]
		if _, ok := n.Output["result"].(string); !ok || n.Status != NodeSucceeded {
			continue
		}
		if best == nil || n.FinishedAt.After(best.FinishedAt) || (n.FinishedAt.Equal(best.FinishedAt) && n.ID > best.ID) {
			best = n
		}
	}
	if best == nil {
		return "", ""
	}
	return best.ID, best.Output["result"].(string)
}

// NotificationSuppressed 报告成功 Run 是否明确要求静默：结论节点输出 notify=false。
// 未声明该布尔字段时保持原有通知行为；失败和取消始终不被该字段静默。
func (r Run) NotificationSuppressed() bool {
	if r.Status != NodeSucceeded {
		return false
	}
	id, _ := r.Conclusion()
	silent := false
	for _, node := range r.Nodes {
		notify, ok := node.Output["notify"].(bool)
		if ok && notify {
			return false
		}
		if node.ID == id {
			silent = ok && !notify
		}
	}
	return silent
}

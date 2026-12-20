package agentconversation

import api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"

// sameCollaborationReceiptSet 核对完整且唯一的持久回执身份；确认顺序不改变批次或消息顺序。
func sameCollaborationReceiptSet(receipts []api.CollaborationReceipt, ids []string) bool {
	if len(receipts) != len(ids) {
		return false
	}
	remaining := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || remaining[id] {
			return false
		}
		remaining[id] = true
	}
	for _, receipt := range receipts {
		if !remaining[receipt.ID] {
			return false
		}
		delete(remaining, receipt.ID)
	}
	return len(remaining) == 0
}

package agentconversation

import api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"

// collaborationReceiptGroupMatches 对项目回执按来源轮隔离，避免先后两个Root的结果混批。
// 同Root不同来源可能分成多个批次，但不会把旧Root的失败和新Root的监督信号绑在一起。
// 普通成员回执继续沿用按kind聚合的合同。
func collaborationReceiptGroupMatches(batch api.CollaborationBatch, receipt api.CollaborationReceipt) bool {
	if len(batch.Receipts) == 0 {
		return true
	}
	first := batch.Receipts[0]
	if first.Kind != receipt.Kind {
		return false
	}
	return receipt.Kind != "project_thread" || receipt.SourceTurnID == first.SourceTurnID
}

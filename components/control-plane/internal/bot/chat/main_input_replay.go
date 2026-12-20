package workspaceagent

import "context"

// 输入借用当前根 Turn，但不继承该 Turn 的历史重试身份；只接受 Runner 返回的完整回执绑定。
func sameSubmissionRetry(ctx context.Context, existing Acceptance, requested string) bool {
	main, _ := ctx.Value(mainInputContextKey{}).(bool)
	if main && mainInputReceiptMatches(existing) {
		return requested == ""
	}
	return existing.Turn.RetrySourceTurnID == requested
}

func mainInputReceiptMatches(existing Acceptance) bool {
	receipt, message := existing.MainInput, existing.Message
	if receipt == nil || message.MainInput == nil || receipt.ID == "" {
		return false
	}
	return receipt.ID == message.MainInput.ID && message.MainInput.MessageID == message.ID && message.MainInput.TurnID == existing.Turn.ID && receipt.MessageID == message.ID && receipt.TurnID == existing.Turn.ID && message.TurnID == existing.Turn.ID
}

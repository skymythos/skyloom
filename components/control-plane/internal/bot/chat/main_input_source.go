package workspaceagent

import "context"

// mainInputSourceTurn 只替换已消费输入的引用，不改变执行轮身份及其授权作用域。
// received/accepted 仅代表受理，不能抢先成为正在执行工具的用户来源。
func mainInputSourceTurn(detail ConversationDetail, source Turn) Turn {
	for _, message := range detail.Messages {
		if !deliveredMainInput(message, source.ID) {
			continue
		}
		source.MessageID, source.Text = message.ID, message.Text
	}
	return source
}

func deliveredMainInput(message Message, turn string) bool {
	return turn != "" && message.ID != "" && message.Role == "user" && message.Action == "main_input" && message.TurnID == turn &&
		message.MainInput != nil && message.MainInput.ID != "" && message.MainInput.MessageID == message.ID &&
		message.MainInput.TurnID == turn && message.MainInput.State == "delivered"
}

type threadSourceMessageKey struct{}

// 来源消息只由已授权的派发记录注入，不接受客户端正文声明。
func withThreadSourceMessage(ctx context.Context, message string) context.Context {
	return context.WithValue(ctx, threadSourceMessageKey{}, message)
}

func threadSourceMessageID(ctx context.Context) string {
	message, _ := ctx.Value(threadSourceMessageKey{}).(string)
	return message
}

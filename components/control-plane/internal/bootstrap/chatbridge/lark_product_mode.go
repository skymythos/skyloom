package chatbridge

const (
	modeAssistant    = "assistant"
	modeFusionBot    = "fusion-bot"
	modeFusionTask   = "fusion-task"
	modeFusionAgents = "fusion-agents"
)

// LarkProductMode 将内部模式标识转换为当前产品名称。
func LarkProductMode(mode string) string {
	switch mode {
	case "", modeAssistant:
		return "平台助手"
	case modeFusionBot:
		return "SkyBot"
	case modeFusionTask:
		return "任务"
	case modeFusionAgents:
		return "Automations"
	default:
		return "未知模式"
	}
}

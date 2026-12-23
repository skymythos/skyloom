package workspaceagent

import "github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"

// NativeBaseInstructions 返回原生会话共用的内置基础规则，供执行与只读定义投影复用。
// 它不包含各轮叠加的项目、Workflow、个人记忆、工具及协作上下文，不能作为完整 system prompt。
func NativeBaseInstructions() string {
	return "平台工具遵守用户和 Workspace 当前权限；文件和命令由开发机本地执行。\n" + systemskills.CodeDeliveryInstructions + "\n" + platformAssistantDelegationPrompt
}

// nativeTurnBaseInstructions 只承诺本轮实际开放的付费能力。
// 群请求不能委托使用独立平台凭据的助手；普通个人会话保留原委托入口。
func nativeTurnBaseInstructions(turn Turn) string {
	if hasGroupInstruction(turn.Instructions) {
		return "平台工具遵守用户和 Workspace 当前权限；文件和命令由开发机本地执行。\n" + systemskills.CodeDeliveryInstructions + "\n本轮模型用量归属请求发起人。平台智能助手的独立付费委托在群请求中不可用；需要平台诊断时请本人在私聊中另行发起。"
	}
	return NativeBaseInstructions()
}

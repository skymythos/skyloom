package workspaceagent

import "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"

// knowledgeRetrievalRuntimeTools 固定测试检索的唯一数据入口，避免通过泛平台 API 绕过证据链。
// 文档通用读取可能返回管理者草稿，测试来源因此只使用召回中的发布版片段和精确版本链接。
// 普通助手未绑定测试范围时保留全部原有工具。
func knowledgeRetrievalRuntimeTools(turn Turn, tools []agentruntime.RuntimeTool) []agentruntime.RuntimeTool {
	if !hasKnowledgeRetrievalScope(turn) {
		return tools
	}
	selected := make([]agentruntime.RuntimeTool, 0, len(tools))
	for _, tool := range tools {
		switch tool.Definition().ProviderName() {
		case "knowledge_recall__v1", knowledgeUsageReportName, "system_skill_read__v1", "skymythos_ui_present__v1":
			selected = append(selected, tool)
		}
	}
	return selected
}

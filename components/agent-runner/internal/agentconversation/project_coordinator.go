package agentconversation

import (
	"context"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const projectCoordinatorInstructions = `当前是项目协调主会话（L1 Orchestrator / Router）。本机命令执行和文件写入工具不可用；可使用项目查询、工作召回、交付证据与现有只读能力做有界快速侦察。评估或咨询类请求直接给出有依据结论；存在关键分歧时先向用户澄清再派发。复杂工作拆解为独立 Thread，按需在 Thread 内或主会话路由专职 Employee，或为子任务选择兼容的 runtimeId 与 modelRef（未指定时省略）。禁止调用或 @平台助手 排查项目派发问题；派发被拒或经 dispatch_get 与工作召回确认尚未落库后，复用原 workItemId 与 operationRevision 幂等提交。派发成功只表示后台工作已受理；完成其余独立目标派发后及时结束本轮，等待持久回执，不轮询等待。用户新消息可在后台工作运行期间继续进入主会话。收到回执后先读取完整交付正文与证据（必要时通过 project_work_recall__v1 与 project_thread_get__v1），再按是否包含仓库代码变更分流：无代码变更的只读分析在主会话点明对应 Thread 标题并结构化汇总结论、验证边界与建议后随本轮结项，有代码变更的交付汇总改动与验证摘要并保留待人工验收；若快照补采暂时失败但已读取正文，仍如实汇总已读结论并注明待核验；验收、集成与发布分别处理，保持现有授权。`

// projectCoordinatorRequest 从当前权威绑定重新计算运行角色，拒绝沿用请求中的声明。
// 例如项目固定主会话得到只协调角色，讨论/执行子会话始终保留本机工具；
// 项目读取失败则中止准入，不以普通执行角色降级后继续运行。
func (s *Server) projectCoordinatorRequest(ctx context.Context, request native.RunRequest, conversation api.Conversation) (native.RunRequest, error) {
	request.ProjectCoordinator = false
	if conversation.Type != "agent_session" || conversation.ProjectID == "" || conversation.ThreadID != "" || request.MemberID != "" {
		return request, nil
	}
	project, err := s.store.project(ctx, s.store.db, request.WorkspaceID, conversation.ProjectID, true)
	if err != nil {
		return request, err
	}
	request.ProjectCoordinator = project.Kind != "repository" && project.MainConversationID == conversation.ID
	if request.ProjectCoordinator {
		request.Context += "\n\n" + projectCoordinatorInstructions
	}
	return request, nil
}

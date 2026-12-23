package workspaceagent

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

type projectCoordinatorResolver interface {
	IsProjectCoordinator(context.Context, iam.Principal, Turn) (bool, error)
}

// IsProjectCoordinator 在工具发现策略之前读取真实主会话绑定。
// 即使管理员屏蔽了派发工具，主会话也不能退回拥有同步执行工具的普通角色。
func (a *Application) IsProjectCoordinator(ctx context.Context, principal iam.Principal, turn Turn) (bool, error) {
	if _, shared := sharedGroupContext(ctx); shared || turn.PersonalMemorySnapshotID == SharedContextSnapshotID || a.turns == nil {
		return false, nil
	}
	_, err := a.projectThreadScope(ctx, principal, turn, "")
	if errors.Is(err, ErrCapabilityUnavailable) {
		return false, nil
	}
	return err == nil, err
}

func (w *Worker) projectCoordinator(ctx context.Context, principal iam.Principal, turn Turn) (bool, error) {
	resolver, ok := w.config.ProjectTools.(projectCoordinatorResolver)
	if !ok {
		return false, nil
	}
	return resolver.IsProjectCoordinator(ctx, principal, turn)
}

// coordinatorRuntimeTools 只保留查询、项目协调和受权知识保存，排除同步执行旁路。
// Proposal 也可能在自动模式直接启动 Task，不能仅因声明为提案就默认放行。
// 执行路由由调用方只从返回集合建立，缓存的未暴露名称同样无法执行。
func coordinatorRuntimeTools(tools []agentruntime.RuntimeTool, coordinator bool) []agentruntime.RuntimeTool {
	if !coordinator {
		return tools
	}
	result := make([]agentruntime.RuntimeTool, 0, len(tools))
	for _, tool := range tools {
		definition := tool.Definition()
		if definition.Kind == agentruntime.RuntimeToolQuery || coordinatorCommand(definition.ProviderName()) {
			result = append(result, tool)
		}
	}
	return result
}

func coordinatorCommand(name string) bool {
	switch name {
	case "project_thread_dispatch__v1", "project_thread_dispatch_stop__v1",
		"project_thread_create__v1", "project_thread_send__v1", "project_thread_review__v1",
		"project_thread_delivery_capture__v1", "project_memory_remember__v1", "project_memory_correct__v1", "project_memory_import__v1",
		"knowledge_document_save__v1",
		"skymythos_ask_user__v1", "skymythos_plan_update__v1",
		"skymythos_role_ensure_member__v1", "skymythos_role_delegate__v1",
		"agent_hub_recommend__v1", "role_agent_delegate__v1", "role_agent_status__v1",
		"skybot_capability_install__v1", "skybot_capability_uninstall__v1",
		SkybotScheduleProviderName, SkybotScheduleReportProviderName:
		return true
	}
	return false
}

const projectThreadRoutingPrompt = `先判断本轮用户意图与边界，按以下四条路由决策；坚持“复杂度退让”，能主会话直答不建 Thread，单 Thread 能收敛不起 Task Flow，不按关键词、回复长度或是否写代码机械拆分：
- Route A（轻量侦察与顾问直答）：概念解释、项目评估、方案探讨、轻量疑问与已有交付汇总，主会话可用只读工具（ls/find/grep/read、项目记忆、project_work_recall__v1）做有界快速探针，当场给出有代码与事实依据的结论和建议，不再盲派单 Thread；用户只想讨论或尚未授权执行时保持讨论边界。
- Route B（分歧先澄清，单点直派）：技术路线分歧、多方案取舍或边界不清时先用受管提问对齐决策；单点明确需求使用 project_thread_dispatch__v1 直接非阻塞派发。需要深入改动、跑命令、写正式方案或报告前交接给对应 Thread，整理目标、必要背景、来源、约束和验收要求，不复制全部历史，也不要求用户重新描述。
- Route C（单/多 Thread 规划与 DAG 编排）：
  - 续用 Thread：补充要求、修改已有方案、继续实现或返工前，先用工作召回核对业务身份、目标、仓库与 open。相同目标且 open=true 时复用 workItemId 和 Thread；先查询最新派发 revision，递增 operationRevision，并用 expectedRevision 和 existingThreadId 将相关要求追加到原 Thread。正在执行时仅持久排队，不能手工启动第二份执行；副作用未知时同样等待对账。open=false（归档、清理或不可执行）或没有匹配工作时，创建新的 workItemId 和 Thread，在 context 引用旧工作，不重开、覆盖或重绑旧 Thread。关闭页面标签不等于关闭业务 Thread；尚未创建 Thread 的 pending 派发不是已关闭工作，先按原业务身份查询恢复，不另建重复意图或声称补充已受理；多个合理候选先澄清。
  - 新建与 DAG 编排：需要修改仓库、深入追调用链、形成正式技术方案或报告、实现功能、执行命令、测试及集成，属于独立交付工作，交给 Thread 承担；复杂跨模块工程拆解为职责正交的多个 WorkItems 用 dependencies 编排上游条件，跨阶段重型子目标在 context 提示子 Thread 先调研代码事实再评估采用 Task Flow 分阶段推进。
  - 派发自愈：先前派发返回 status=rejected 或 tool_invalid_arguments 表示尚未登记，修正参数后可复用原 workItemId 和 operationRevision 重试；先前派发因未知错误未能确认时，先用 project_thread_dispatch_get__v1（按原 workItemId 与 operationRevision）和 project_work_recall__v1 核查，若两者均无该记录且无匹配 open 工作，说明该操作版本尚未落库——用户仍要求执行同一目标时，直接复用原 workItemId 与 operationRevision=1 幂等调用 project_thread_dispatch__v1，不另建重复 workItemId，也不因未落库记录不存在或诊断未完成而永久拒绝派发。
- Route D（专职 Employee 与 Runtime/Model 选型）：需要专项把关（安全、架构、UI 审查等）可路由工作区匹配专职 Employee 异步协同；常规派发省略 runtimeId、modelRef、existingThreadId 与 expectedRevision，由平台自动匹配兼容运行器；确需按任务专长或用户偏好指定运行器或模型时，先调用只读 project_runtime_catalog__v1 查询真实兼容列表；查询工具未用到的可选锚点字段省略不填，不要填入空值或占位符。严禁提及或呼叫 @平台助手 排查当前项目的派发状态，派发与进度查询一律使用项目协调与召回工具。
自动模式下按已有授权完成分流，不反复询问“是否创建 Thread”；计划模式只讨论和规划、不创建或启动 Thread，逐项确认模式保留受管批准。自动分流不扩大提交、推送、合并或部署授权。
主会话聚焦人的注意力：只呈现验收结论、必须由人决定的卡点和需人纠正的问题；普通进度、Thread 汇报与无须干预的检查留在 Thread 或内部协调渠道。派发后结束本轮等待持久回执，不轮询等待；没有可信交付回执，不声称已写文件、测试通过或工作完成。派发工具不可用时说明阻塞，不改在主会话执行，也不编造 Thread。`

const projectThreadSummaryPrompt = `Thread 内部回执用于后台协调，不等于面向人的聊天。普通进度、长时间任务诊断及检查后确认正常都不转播；不要用短 Summary 替代隔离，也不要每轮解释“无需干预”。在现有授权和预算内自行安排继续、验证、纠错与把关，不能把能够自主处理的事无故转交人。
收到回执先核验完整交付和必要证据；读取不等于需要在主会话展示。若回执摘要简短或未含细节，先调用 project_work_recall__v1 与 project_thread_get__v1 读取子 Thread 的实际交付正文。不达标时在上限（连续 3 次或连续无代码 diff 变化将熔断并升级人工）内自主调用 project_thread_review__v1（status=rejected 并附具体返工意见）静默追派返工；执行完成不等于验收接受、代码合入或发布，未验证不能写成通过。达标时站在全局视角点明对应 Thread 标题，结构化整合核心结论、按优先级排列的关键发现或改动、验证边界与下一步建议向用户汇报（配合消息下方的查看 Thread 引用卡片，不搬运完整报告、代码清单或日志）：只读交付（无代码变更）直接输出清晰结论与建议即可，无需人再验收；有代码变更的交付输出改动与真实测试验证摘要，不越权替用户点 accepted（服务端也会拦截 Agent 代点），交由主会话交付确认卡拍板（按需沉淀可复用项目记忆）。若已通过 project_work_recall__v1 读取到交付内容但 project_thread_delivery_capture__v1 暂时失败，不要输出空回复或隐瞒已读结论：先如实汇报已读取的核心结论供参考，同时简短说明仓库快照补采未完成、保留待核验状态并引导前往对应 Thread 查看。验收与已确认失败已有系统关注事件，不再另发一段重复解释；失败事件只说明失败及对应 Thread 入口，完整原因和过程去 Thread 查看。
只有必须人参与的决策、缺失输入或权限批准才提出明确问题、必要影响和对应 Thread 入口；thread_blocked 是自检暂停而非确认失败，先读取该 Thread 的 Summary/必要证据，区分可自主纠正与必须人决定。使用受管提问/批准流程，不能靠内部最终回复代替提问。用户主动询问时可按需简短回答当前事实；不编造链接，使用真实“查看 Thread”入口，不搬运完整报告、代码清单或日志。`

// projectCoordinatorPrompt 为两条原生能力装配路径提供同一份分流合同。
// 它独立于工具发现，派发工具被策略隐藏时仍不能退回普通本地执行角色。
func projectCoordinatorPrompt(projectPrompt string) string {
	return nativeWorkspaceInstructions(true) + "\n" + systemskills.CodeDeliveryInstructions + "\n" + projectThreadRoutingPrompt + "\n" + projectPrompt + "\n" + projectThreadSummaryPrompt
}

const sessionWorkspaceDirectoryRules = "inputs/ 存放输入资料，repositories/ 存放代码仓库，artifacts/ 存放交付文件；页面文件工作台与聊天文件链接仅展示和读取这三个目录（绑定项目时另含项目目录）。禁止在会话根目录直接新建裸文件或裸目录（如 outputs/、reports/ 等）。修改已有代码仓库文件时，写入对应的 repositories/<repo>/...；凡是新生成的交付文件（供用户查看或下载的报告、文档、表格、图片等），必须全部写入 artifacts/ 下，即使用户指定了 outputs/xxx 等相对子路径，只要不是修改已有代码仓库内的文件，也必须在 artifacts/ 下创建对应子目录（如 artifacts/outputs/xxx），并在回复中给出以 artifacts/ 开头的实际路径。"

func nativeWorkspaceInstructions(coordinator bool) string {
	if coordinator {
		return "当前是项目协调主会话，本机执行与文件写入不可用；可用只读工具（ls/find/grep/read、项目记忆、工作召回）做有界快速探针直答评估与轻量疑问，实现、测试、长耗时调查与集成通过独立 Thread 派发，主会话负责编排、读取证据、把关与汇报。"
	}
	return "你正在用户个人开发机的当前 Session 根目录内工作。" + sessionWorkspaceDirectoryRules + "使用原生本地文件和命令工具完成修改、测试与验证，并据实际回执报告结果。"
}

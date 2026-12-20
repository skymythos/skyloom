package agentruntime

import "errors"

var (
	// ErrRuntimeToolStateChanged 只提示重读状态，不授权按旧参数重放写操作。
	ErrRuntimeToolStateChanged = errors.New("tool_state_changed")
	// ErrRuntimeToolResourceNotFound 不证明先前写操作没有副作用，结果未知仍须先对账。
	ErrRuntimeToolResourceNotFound = errors.New("tool_resource_not_found")
	// ErrRuntimeToolManagedWorkRequiresDispatch 阻止手动重复启动已受管的工作。
	ErrRuntimeToolManagedWorkRequiresDispatch = errors.New("tool_managed_work_requires_dispatch")
	// ErrRuntimeToolInvalidArguments 表示参数不满足当前工具契约，按 Schema 修正后重试。
	ErrRuntimeToolInvalidArguments = errors.New("tool_invalid_arguments")
	// ErrRuntimeToolContractRequired 表示本轮尚未读取将要调用的操作合同。
	ErrRuntimeToolContractRequired = errors.New("tool_contract_required")
	// ErrRuntimeToolCollaborationTargetNotMember 表示目标会话尚未进入当前协作成员集合。
	ErrRuntimeToolCollaborationTargetNotMember = errors.New("tool_collaboration_target_not_member")
	// ErrRuntimeToolCollaborationMembershipInactive 表示成员绑定已停用，不能再接新委派。
	ErrRuntimeToolCollaborationMembershipInactive = errors.New("tool_collaboration_membership_inactive")
	// ErrRuntimeToolCollaborationRootInactive 表示协作工作已结束、停止或未激活。
	ErrRuntimeToolCollaborationRootInactive = errors.New("tool_collaboration_root_inactive")
	// ErrRuntimeToolCollaborationUnauthorized 表示调用方没有该协作操作的权限。
	ErrRuntimeToolCollaborationUnauthorized = errors.New("tool_collaboration_unauthorized")
	// ErrRuntimeToolCollaborationLimitReached 表示并发、返工、续接或预算限制已触发。
	ErrRuntimeToolCollaborationLimitReached = errors.New("tool_collaboration_limit_reached")
	// ErrRuntimeToolMemberNotReady 表示员工尚缺少可用配置或连接器授权。
	ErrRuntimeToolMemberNotReady = errors.New("tool_member_not_ready")
	// ErrRuntimeToolDependencyUnavailable 表示依赖当前不可用，不能据此判断权限或业务状态。
	ErrRuntimeToolDependencyUnavailable = errors.New("tool_dependency_unavailable")
	// ErrRuntimeToolLocalConnectorUnavailable 表示本机 local-connector 未配对、离线或版本过旧。
	ErrRuntimeToolLocalConnectorUnavailable = errors.New("tool_local_connector_unavailable")
	// ErrRuntimeToolLocalConnectorRejected 表示本机 local-connector 拒绝了该请求（只读模式、未授权目录、红线或参数冲突）。
	ErrRuntimeToolLocalConnectorRejected = errors.New("tool_local_connector_rejected")
)

// RuntimeToolRecovery 仅识别可信执行器的 Go 错误身份，返回不含原始参数的固定恢复指引。
// 包装的版本冲突 -> 固定 state_changed 与只读重查指引；同名文本或 JSON -> nil。
// 指引不改变授权、终止策略或业务状态，也不自动重试结果未知的副作用。
func RuntimeToolRecovery(err error) (string, error) {
	switch {
	case errors.Is(err, ErrRuntimeToolStateChanged):
		return "当前工作状态或版本已变化。先只读查询最新派发与 Thread 状态，再决定合法的下一步；不要按旧版本重复写入，也不要认定先前操作未执行。", ErrRuntimeToolStateChanged
	case errors.Is(err, ErrRuntimeToolResourceNotFound):
		return "当前授权范围中未找到该记录。先召回工作并定位有效身份；记录不存在不证明先前副作用未发生，结果未知时先对账，不自动重试写操作。", ErrRuntimeToolResourceNotFound
	case errors.Is(err, ErrRuntimeToolManagedWorkRequiresDispatch):
		return "此 Thread 由工作项派发管理。先查询最新派发，再使用同 workItemId 和 Thread 的 project_thread_dispatch 追加要求；不要使用 project_thread_send 手动启动或重复执行。", ErrRuntimeToolManagedWorkRequiresDispatch
	case errors.Is(err, ErrRuntimeToolInvalidArguments):
		return "工具参数不符合当前契约。先按工具输入 Schema 修正缺失项、类型或取值范围后重试；不要用相同参数重复调用。", ErrRuntimeToolInvalidArguments
	case errors.Is(err, ErrRuntimeToolContractRequired):
		return "本轮尚未读取该操作的合同或操作合同已变更，业务接口未被调用。请先调用 platform_operation_describe 读取同一 operationId 的当前合同，再按合同调用 platform_operation_invoke_v1；不要原样重试或据此判断连接器故障。", ErrRuntimeToolContractRequired
	case errors.Is(err, ErrRuntimeToolCollaborationTargetNotMember):
		return "目标会话尚未加入本次协作成员集合。先查询 skymythos_role_members，并用 skymythos_role_ensure_member 按 employeeId 或 agentId 准备成员，确认返回 state=joined 后再委派；不要假设同一 sessionId 的委派已经成功。", ErrRuntimeToolCollaborationTargetNotMember
	case errors.Is(err, ErrRuntimeToolCollaborationMembershipInactive):
		return "该成员绑定已停用，不能再接受新委派。先查询最新成员与派发状态；需要新工作时重新准备成员，不要按旧绑定继续写入，旧执行仍按状态单独核对。", ErrRuntimeToolCollaborationMembershipInactive
	case errors.Is(err, ErrRuntimeToolCollaborationRootInactive):
		return "本次协作工作已结束、已停止或未激活。先只读查询工作状态与最新派发；不要在旧工作上继续委派或启动新执行。", ErrRuntimeToolCollaborationRootInactive
	case errors.Is(err, ErrRuntimeToolCollaborationUnauthorized):
		return "当前调用方无权执行该协作操作，或当前请求不满足协作授权条件。先只读确认工作、成员与请求来源；不要转交根权限、让成员递归委派或用其他身份绕过。", ErrRuntimeToolCollaborationUnauthorized
	case errors.Is(err, ErrRuntimeToolCollaborationLimitReached):
		return "本次协作已触发并发、返工、续接或预算限制。先查询工作状态和现有执行；等待现有执行结束或如实告知用户，不要绕过限制重复派发。", ErrRuntimeToolCollaborationLimitReached
	case errors.Is(err, ErrRuntimeToolMemberNotReady):
		return "成员尚未就绪，缺少可用配置或连接器授权。先按返回的准备状态补齐配置或授权后重新准备；不要声称成员已加入或工作已委派。", ErrRuntimeToolMemberNotReady
	case errors.Is(err, ErrRuntimeToolDependencyUnavailable):
		return "协作依赖当前不可用，无法确认权限或执行状态。先等待依赖恢复并只读重查；不要据此声称没有权限、工作已完成或自动重试写入。", ErrRuntimeToolDependencyUnavailable
	case errors.Is(err, ErrRuntimeToolLocalConnectorUnavailable):
		return "本机 local-connector 当前未配对、已离线或客户端版本过旧。先调用 local_connector_workspaces 核对在线状态与已授权目录，并提示用户打开或更新本机 SkyBot 客户端后再试；不要据此认定本机缺少工具链或自动重试写操作。", ErrRuntimeToolLocalConnectorUnavailable
	case errors.Is(err, ErrRuntimeToolLocalConnectorRejected):
		return "本机 local-connector 拒绝了该操作（处于计划只读模式、未授权工程目录、触及安全红线或重放参数不一致）。先核对当前工作模式、已授权目录与命令参数，修正后再试；不要使用相同违规路径或参数重复调用。", ErrRuntimeToolLocalConnectorRejected
	default:
		return "", nil
	}
}

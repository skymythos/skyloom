// 类别仅保留固定建议，不改变权限、终止或重试策略；永不转发 MCP 返回的自由文本指令。
const recoveryMessages = {
  tool_state_changed: "当前工作状态或版本已变化。先只读查询最新派发与 Thread 状态，再决定合法的下一步；不要按旧版本重复写入，也不要认定先前操作未执行。",
  tool_resource_not_found: "当前授权范围中未找到该记录。先召回工作并定位有效身份；记录不存在不证明先前副作用未发生，结果未知时先对账，不自动重试写操作。",
  tool_managed_work_requires_dispatch: "此 Thread 由工作项派发管理。先查询最新派发，再使用同 workItemId 和 Thread 的 project_thread_dispatch 追加要求；不要使用 project_thread_send 手动启动或重复执行。",
  tool_invalid_arguments: "工具参数不符合当前契约。先按工具输入 Schema 修正缺失项、类型或取值范围后重试；不要用相同参数重复调用。",
  tool_contract_required: "本轮尚未读取该操作的合同，业务接口未被调用。先用 platform_operation_describe 读取同一 operationId 的当前合同，再按合同调用；历史轮次的 describe 不适用于本轮，不要原样重试或据此判断连接器故障。",
  tool_collaboration_target_not_member: "目标会话尚未加入本次协作成员集合。先查询 skymythos_role_members，并用 skymythos_role_ensure_member 按 employeeId 或 agentId 准备成员，确认返回 state=joined 后再委派；不要假设同一 sessionId 的委派已经成功。",
  tool_collaboration_membership_inactive: "该成员绑定已停用，不能再接受新委派。先查询最新成员与派发状态；需要新工作时重新准备成员，不要按旧绑定继续写入，旧执行仍按状态单独核对。",
  tool_collaboration_root_inactive: "本次协作工作已结束、已停止或未激活。先只读查询工作状态与最新派发；不要在旧工作上继续委派或启动新执行。",
  tool_collaboration_unauthorized: "当前调用方无权执行该协作操作，或当前请求不满足协作授权条件。先只读确认工作、成员与请求来源；不要转交根权限、让成员递归委派或用其他身份绕过。",
  tool_collaboration_limit_reached: "本次协作已触发并发、返工、续接或预算限制。先查询工作状态和现有执行；等待现有执行结束或如实告知用户，不要绕过限制重复派发。",
  tool_member_not_ready: "成员尚未就绪，缺少可用配置或连接器授权。先按返回的准备状态补齐配置或授权后重新准备；不要声称成员已加入或工作已委派。",
  tool_dependency_unavailable: "协作依赖当前不可用，无法确认权限或执行状态。先等待依赖恢复并只读重查；不要据此声称没有权限、工作已完成或自动重试写入。",
  tool_local_connector_unavailable: "本机 local-connector 当前未配对、已离线或客户端版本过旧。先调用 local_connector_workspaces 核对在线状态与已授权目录，并提示用户打开或更新本机 SkyBot 客户端后再试；不要据此认定本机缺少工具链或自动重试写操作。",
  tool_local_connector_rejected: "本机 local-connector 拒绝了该操作（处于计划只读模式、未授权工程目录、触及安全红线或重放参数不一致）。先核对当前工作模式、已授权目录与命令参数，修正后再试；不要使用相同违规路径或参数重复调用。",
} as const;

export type McpRecoveryCode = keyof typeof recoveryMessages;

export function mcpRecoveryMessage(code: unknown): string | undefined {
  if (typeof code !== "string" || !Object.hasOwn(recoveryMessages, code)) return undefined;
  return `${code}: ${recoveryMessages[code as McpRecoveryCode]}`;
}

const projectRecoveryCodes = new Set(["tool_state_changed", "tool_resource_not_found", "tool_invalid_arguments"]);

// 平台与交互式 invoke 使用既有错误合同；skymythos-project 只保留 Thread/项目记录冲突类别。
// 名称和类别只缩小提示保留范围，不让外部服务器获得授权或可信终止能力。
// 例如 state_changed + 恶意 nextAction -> 本地固定重查提示；未知类别 -> 通用失败。
export function platformRecoveryCode(server: string, content: unknown): McpRecoveryCode | undefined {
  const isProjectServer = server === "skymythos-project";
  if ((!isProjectServer && !["skymythos-platform", "skymythos-user-question", "skymythos-platform-interaction"].includes(server)) || !Array.isArray(content) || content.length !== 1) return undefined;
  const part = content[0];
  if (part?.type !== "text" || typeof part.text !== "string" || part.text.length > 4096) return undefined;
  try {
    const value: unknown = JSON.parse(part.text);
    if (value && typeof value === "object" && "code" in value &&
        typeof value.code === "string" && (!isProjectServer || projectRecoveryCodes.has(value.code)) &&
        mcpRecoveryMessage(value.code)) return value.code as McpRecoveryCode;
  } catch { /* 非固定业务结果继续走既有脱敏失败。 */ }
  return undefined;
}

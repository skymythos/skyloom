// 编排的运行控制。完整保存后启用运行，暂停和恢复由服务端维护。
// 内部 publish 命令只用于兼容旧接口，不进入用户操作列表。
import type { MessageKey, Translator } from "../i18n";
import type { FlowCommand, FlowDefinition, FlowState } from "./contract";

export type FlowFacts = Pick<FlowDefinition, "state" | "changed" | "publishedRevision">;

const NEXT: Record<FlowState, Partial<Record<FlowCommand, FlowState>>> = {
  draft: { publish: "active" },
  active: { publish: "active", pause: "paused" },
  paused: { publish: "paused", resume: "active" },
};

export const COMMAND_LABEL: Record<FlowCommand, MessageKey> = { publish: "agents.action.publish", pause: "agents.action.pause", resume: "agents.action.resume" };

/** 当前可用的运行控制命令。 */
export function allowedCommands(flow: FlowFacts): FlowCommand[] {
  return (Object.keys(NEXT[flow.state]) as FlowCommand[]).filter(command => command !== "publish");
}

/** 转换后的生命周期状态。 */
export function nextState(state: FlowState, command: FlowCommand): FlowState {
  return NEXT[state][command] ?? state;
}

/** 完整定义保存后可运行；未完善的配置可继续编辑和试运行。 */
export function canRun(flow: FlowFacts) {
  return flow.state !== "draft";
}

/** 编辑页的状态说明。 */
export function statusLabel(flow: FlowFacts, t: Translator): string {
  if (flow.state === "draft") return t("template.lifecycle.incomplete");
  if (flow.state === "paused") return t("agents.flows.statusPaused");
  return t("template.lifecycle.active");
}

/** 列表仅标记尚未配置完成或已暂停的资源。 */
export function listLabel(flow: FlowFacts): MessageKey | null {
  if (flow.state === "draft") return "template.lifecycle.incomplete";
  return flow.state === "paused" ? "agents.term.paused" : null;
}

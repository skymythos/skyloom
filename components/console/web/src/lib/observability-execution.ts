import { translate, type Translator } from "./i18n";
import type { ObservabilityRunDetail, ObservabilitySpan, ObservabilityTokenUsage } from "./types";

const terminalRunStatuses = new Set(["completed", "succeeded", "failed", "cancelled", "canceled", "terminated", "timed_out", "aborted"]);

/** 尚未结束或状态未确认的观测运行才继续后台轮询；终态、过期或已清理记录停止无意义刷新。 */
export function isObservabilityRunActive(detail?: ObservabilityRunDetail): boolean {
  if (!detail) return true;
  const { run } = detail;
  if (run.purgedAt || run.deletedAt || run.availability === "expired" || run.availability === "purged") return false;
  if (Boolean(run.endedAt) && terminalRunStatuses.has(run.status)) return false;
  return true;
}

const emptyUsage = (): ObservabilityTokenUsage => ({
  input: 0,
  output: 0,
  reasoning: 0,
  cacheRead: 0,
  cacheWrite: 0,
});
export const isModelCall = (span: ObservabilitySpan) =>
  Boolean(span.modelId || span.name === "llm.call");
export const isToolCall = (span: ObservabilitySpan) =>
  Boolean(span.toolCallId || span.name === "tool.call");
export const isFailure = (status: string) =>
  ["failed", "error"].includes(status);
export const isSuccess = (status: string) =>
  ["completed", "succeeded", "success", "ok"].includes(status);
export function executionStatus(status: string, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  return isFailure(status)
    ? t("task.taskListPage.failed")
    : isSuccess(status)
      ? t("observe.observabilityExecution.succeeded")
      : ({ running: t("task.taskListPage.running"), canceled: t("task.taskListPage.canceled"), pending: t("environment.agentEnvironmentOnboarding.waiting") }[status] ??
        status);
}
export function executionDuration(ms: number | undefined, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  if (ms === undefined || !Number.isFinite(ms) || ms < 0) return t("observe.executionMetrics.notCollected");
  return ms < 1000
    ? `${ms}ms`
    : ms < 60000
      ? `${(ms / 1000).toFixed(1)}s`
      : `${Math.floor(ms / 60000)}m ${Math.floor((ms % 60000) / 1000)}s`;
}
export const executionNumber = (value: number, locale: string = "zh-CN") =>
  new Intl.NumberFormat(locale, {
    notation: value >= 10000 ? "compact" : "standard",
    maximumFractionDigits: 1,
  }).format(value);
export function addUsage(spans: ObservabilitySpan[]) {
  return spans.filter(isModelCall).reduce((total, span) => {
    for (const field of [
      "input",
      "output",
      "reasoning",
      "cacheRead",
      "cacheWrite",
      "unclassified",
    ] as const)
      total[field] = (total[field] ?? 0) + (span.tokens?.[field] ?? 0);
    return total;
  }, emptyUsage());
}
export interface AgentConsumption {
  id: string;
  name: string;
  role: string;
  spans: ObservabilitySpan[];
  unassigned: boolean;
}
// 只使用显式实例身份分组；无身份的两个调用不能被推测为同一主 Agent。
// 相同 instance_id → 同组；仅有相同名称 → 保留在“未关联”组，不增加 Subagent 数。
export function executionAgents(
  spans: ObservabilitySpan[], t: Translator = (key, values) => translate("zh-CN", key, values)
): AgentConsumption[] {
  const groups = new Map<string, AgentConsumption>();
  for (const span of spans.filter(
    (item) => isModelCall(item) || isToolCall(item),
  )) {
    const attrs = span.attributes ?? {};
    const id =
      span.agentExecutionId ||
      attrs["fusion.agent.execution_id"] ||
      attrs["fusion.agent.instance_id"] ||
      attrs["agent.instance.id"] ||
      "";
    const key = id || "__unassigned__";
    const group = groups.get(key) ?? {
      id: key,
      name: id
        ? attrs["fusion.agent.name"] || attrs["gen_ai.agent.name"] || id
        : t("observe.observabilityExecution.callsWithoutAnAssociatedAgent"),
      role:
        attrs["fusion.agent.role"] ||
        (span.parentAgentExecutionId ? "subagent" : ""),
      spans: [],
      unassigned: !id,
    };
    group.spans.push(span);
    groups.set(key, group);
  }
  return [...groups.values()];
}
export function subagentCount(spans: ObservabilitySpan[], t: Translator = (key, values) => translate("zh-CN", key, values)): number | undefined {
  const groups = executionAgents(spans, t);
  return groups.length &&
    groups.every(
      (group) => !group.unassigned && ["main", "subagent"].includes(group.role),
    )
    ? groups.filter((group) => group.role === "subagent").length
    : undefined;
}
export interface ContextSnapshot {
  span: ObservabilitySpan;
  // model 为单次模型调用的请求快照；turn 为不属于单次调用的轮末快照。
  kind: "model" | "turn";
  used: number;
  capacity: number;
  percent: number;
  breakdown: { category: string; tokens: number }[];
}
export const isContextTurn = (span: ObservabilitySpan) =>
  span.name === "agent.turn" &&
  Boolean(span.attributes?.["fusion.context.used_tokens"]);
// 属性格式为 "category:tokens,..."；与总量不一致时整体丢弃，只展示总量。
function contextBreakdown(value: string | undefined, used: number) {
  if (!value) return [];
  const segments = value.split(",").map((part) => {
    const [category = "", tokens = ""] = part.split(":");
    return { category, tokens: Number(tokens) };
  });
  const valid = segments.every(
    (segment) =>
      segment.category && Number.isSafeInteger(segment.tokens) && segment.tokens > 0,
  );
  return valid &&
    segments.reduce((sum, segment) => sum + segment.tokens, 0) === used
    ? segments
    : [];
}
export function contextSnapshots(
  spans: ObservabilitySpan[],
): ContextSnapshot[] {
  return spans
    .filter((span) => isModelCall(span) || isContextTurn(span))
    .flatMap((span) => {
      const usedValue = span.attributes?.["fusion.context.used_tokens"];
      const capacityValue = span.attributes?.["fusion.context.capacity_tokens"];
      const used = Number(usedValue),
        capacity = Number(capacityValue);
      return usedValue !== undefined &&
        capacityValue !== undefined &&
        Number.isFinite(used) &&
        used >= 0 &&
        Number.isFinite(capacity) &&
        capacity > 0
        ? [
            {
              span,
              kind: isModelCall(span) ? ("model" as const) : ("turn" as const),
              used,
              capacity,
              percent: (used / capacity) * 100,
              breakdown: contextBreakdown(
                span.attributes?.["fusion.context.breakdown"],
                used,
              ),
            },
          ]
        : [];
    });
}
export function successTone(percent: number) {
  return percent >= 98
    ? "text-success"
    : percent >= 95
      ? "text-warning"
      : "text-destructive";
}
export function contextTone(percent: number) {
  return percent < 70
    ? "text-success"
    : percent < 90
      ? "text-warning"
      : "text-destructive";
}

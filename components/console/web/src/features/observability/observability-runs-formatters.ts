import { translate, type Translator } from "../../lib/i18n";
import type { ObservabilityScope } from "../../lib/observability-api";
import { totalIndexedRunTokens } from "../../lib/observability-tokens";
import type { ObservabilityRun } from "../../lib/types";

export function emptyRunTitle(scope: string, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  return scope === "workflow"
    ? t("observe.observabilityRunsPage.noMatchingWorkflowRuns")
    : scope === "serverless"
      ? t("observe.observabilityRunsPage.noMatchingAssistantRuns")
      : scope === "overview"
        ? t("observe.observabilityRunsPage.noRunsAvailable")
        : t("observe.observabilityRunsPage.noMatchingRuns");
}
export function percentile(values: number[], quantile: number) {
  if (!values.length) return 0;
  const sorted = [...values].sort((a, b) => a - b);
  return (
    sorted[
      Math.min(sorted.length - 1, Math.ceil(sorted.length * quantile) - 1)
    ] ?? 0
  );
}
export function indexedTokens(runs: ObservabilityRun[]) {
  return runs.reduce(
    (sum, run) => ({
      inputTokens: sum.inputTokens + run.inputTokens,
      outputTokens: sum.outputTokens + run.outputTokens,
      unclassifiedTokens:
        sum.unclassifiedTokens + (run.unclassifiedTokens ?? 0),
      reasoningTokens: sum.reasoningTokens + (run.reasoningTokens ?? 0),
      cacheReadTokens: sum.cacheReadTokens + (run.cacheReadTokens ?? 0),
      cacheWriteTokens: sum.cacheWriteTokens + (run.cacheWriteTokens ?? 0),
    }),
    {
      inputTokens: 0,
      outputTokens: 0,
      unclassifiedTokens: 0,
      reasoningTokens: 0,
      cacheReadTokens: 0,
      cacheWriteTokens: 0,
    },
  );
}
export function sumTokens(runs: ObservabilityRun[]) {
  return totalIndexedRunTokens(indexedTokens(runs));
}
export function hasReportedUsage(run: ObservabilityRun) {
  if (run.usageKnown !== undefined) return run.usageKnown;
  return Boolean(
    run.traceId ||
    totalIndexedRunTokens(run) > 0 ||
    run.turns > 0 ||
    run.toolCalls > 0 ||
    run.availability === "available",
  );
}
export function observedTokenTotal(runs: ObservabilityRun[], t: Translator = (key, values) => translate("zh-CN", key, values), locale: string = "zh-CN") {
  if (runs.length === 0) return t("observe.observabilityRunsPage.noStatisticsYet");
  const reported = runs.filter(hasReportedUsage);
  return reported.length ? formatNumber(sumTokens(reported), locale) : t("observe.analytics.unknown");
}
export function formatSuccess(runs: ObservabilityRun[]) {
  const terminal = runs.filter(
    (run) => run.status === "completed" || run.status === "failed",
  );
  return terminal.length
    ? `${Math.round((terminal.filter((run) => run.status === "completed").length / terminal.length) * 100)}%`
    : "—";
}
export function formatDate(value: string, locale: string = "zh-CN") {
  return new Intl.DateTimeFormat(locale, {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  }).format(new Date(value));
}
export function formatNumber(value: number, locale: string = "zh-CN") {
  return new Intl.NumberFormat(locale, {
    notation: value >= 10_000 ? "compact" : "standard",
    maximumFractionDigits: 1,
  }).format(value);
}
export function formatUSD(value = 0, locale: string = "zh-CN") {
  return value
    ? new Intl.NumberFormat(locale, {
        style: "currency",
        currency: "USD", currencyDisplay: "narrowSymbol",
        minimumFractionDigits: 4,
        maximumFractionDigits: 6,
      }).format(value)
    : "—";
}
export const observabilityScopes: readonly ObservabilityScope[] = ["all", "workflow", "development_machine", "serverless_agent_bot"];
// 旧链接里可能还带着已退役的类型，未知值一律回到全部类型。
export function observabilityScope(value: string | null): ObservabilityScope {
  return observabilityScopes.find((item) => item === value) ?? "all";
}
// 历史 Run 可能带着已退役的 workloadKind（如 agent_cowork）：原样显示，不归到任务名下。
export function isUnknownWorkload(kind?: string) {
  return Boolean(kind) && kind !== "workflow" && kind !== "serverless_agent_bot" && kind !== "development_machine";
}
export function workloadLabel(kind?: string, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  if (kind === "serverless_agent_bot") return t("observe.observabilityRunsPage.fusionBotManagedExecution");
  if (kind === "development_machine") return t("product.skybotAgentSandbox");
  return isUnknownWorkload(kind) ? kind! : "Tasks";
}
// 未知类型没有专属页面范围，回到 Run 索引。
export function workloadScope(kind?: string, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  if (kind === "serverless_agent_bot") return { value: "serverless", label: t("common.assistant") };
  if (kind === "development_machine") return { value: "machines", label: t("observe.observabilityRunsPage.developmentMachine") };
  if (isUnknownWorkload(kind)) return { value: "runs", label: kind! };
  return { value: "workflow", label: t("workflow.interface.tasks") };
}
export function availabilityLabel(value: string, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  return value === "available"
    ? t("observe.observabilityRunsPage.complete")
    : value === "degraded"
      ? t("observe.observabilityRunsPage.degraded")
      : value === "partial"
        ? t("observe.observabilityRunsPage.partial")
        : value === "expired"
          ? t("cowork.agentCoworkEventsPage.expired")
          : value === "purged"
            ? t("observe.observabilityRunsPage.cleared")
            : value;
}
export function availabilityDot(value: string) {
  return value === "available"
    ? "bg-success"
    : value === "purged"
      ? "bg-destructive"
      : "bg-warning";
}
export function runStatusLabel(value: string, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  return value === "completed"
    ? t("environment.agentEnvironmentOnboarding.completed")
    : value === "failed"
      ? t("task.taskListPage.failed")
      : value === "running"
        ? t("task.taskListPage.running")
        : value === "creating"
          ? t("task.taskListPage.creating")
          : value || t("observe.analytics.unknown");
}

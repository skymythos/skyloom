import type { CoworkUsage } from "../../api/generated/models";
import { formatDuration } from "../format";

/** 毫秒时长，与可观测性页口径一致。 */
export function formatDurationMillis(ms: number): string {
  return formatDuration(ms, { subMinuteDecimals: "auto" });
}

export function formatTokenCount(usage: CoworkUsage): string {
  const total = usage.inputTokens + usage.outputTokens;
  return total.toLocaleString();
}

/** costMicros 为美元微单位；budgetUsd 为美元，0 表示不限。 */
export function formatRunCost(usage: CoworkUsage | null, locale: string): string {
  if (!usage || (!usage.costKnown && usage.costMicros === 0)) return "—";
  const usd = usage.costMicros / 1_000_000;
  const currency = new Intl.NumberFormat(locale, { style: "currency", currency: "USD", maximumFractionDigits: usage.costKnown ? 2 : 6 });
  if (usage.costKnown && usd > 0 && usd < 0.01) return `< ${currency.format(0.01)}`;
  const formatted = currency.format(usd);
  return usage.costKnown ? formatted : `≥ ${formatted}`;
}

export function formatRunCostWithBudget(usage: CoworkUsage | null, budgetUsd: number, locale: string): string {
  const cost = formatRunCost(usage, locale);
  if (cost === "—") return cost;
  if (!budgetUsd) return cost;
  const budget = new Intl.NumberFormat(locale, { style: "currency", currency: "USD", maximumFractionDigits: 2 }).format(budgetUsd);
  return `${cost} / ${budget}`;
}

/** 配置模型与实际模型不一致时标明 fallback。 */
export function formatStepModelLabel(configured: string | undefined, actual: string | undefined, t: (key: "agents.runs.detail.modelFallback" | "agents.runs.detail.noModel", values?: Record<string, string>) => string): string {
  const used = actual || configured;
  if (!used) return t("agents.runs.detail.noModel");
  if (configured && actual && configured !== actual) return t("agents.runs.detail.modelFallback", { configured, actual });
  return used;
}

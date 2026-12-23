// 总量与分类可以来自不同时点。旧明细以自己的总量计算占比，不能按新总量伪装刷新。
export interface ContextUsage {
  usedTokens: number;
  capacityTokens: number;
  estimated: boolean;
  observedAt?: string;
  breakdown?: Array<{ category: string; tokens: number }>;
  breakdownStatus?: "available" | "stale" | "unavailable";
  breakdownReason?: string;
  breakdownObservedAt?: string;
  breakdownUsedTokens?: number;
  breakdownEstimated?: boolean;
}

export function contextStatTime(value: string | undefined, locale: string): string | undefined {
  if (!value || !Number.isFinite(Date.parse(value))) return undefined;
  return new Intl.DateTimeFormat(locale, { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false }).format(new Date(value));
}

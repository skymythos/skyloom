import type { SessionUpdate } from "@agentclientprotocol/sdk";
import type { Usage } from "@earendil-works/pi-ai";
import { scaleContextEstimate, type ContextEstimateSnapshot } from "./context-breakdown.js";

type SessionUsageUpdate = Extract<SessionUpdate, { sessionUpdate: "usage_update" }>;

// 使用调用前的分类和供应商返回的输入总量；采样时间与返回时间分别保留。
// 没有本轮估算时明确 unavailable，不借用上一轮内容制造分类。
export function piContextUsage(usage: Usage, size: number | undefined, estimate?: ContextEstimateSnapshot): SessionUsageUpdate | undefined {
  const used = usage.input + usage.cacheRead + usage.cacheWrite;
  if (!Number.isSafeInteger(used) || used < 0) return undefined;
  const capacity = Number.isSafeInteger(size) && (size as number) >= 0 ? size as number : 0;
  const segments = estimate && scaleContextEstimate(estimate.estimate, used);
  return {
    sessionUpdate: "usage_update", used, size: capacity,
    ...(usage.cost.total > 0 ? { cost: { amount: usage.cost.total, currency: "USD" } } : {}),
    _meta: {
      "fusion/usage": {
        schemaVersion: 1, scope: "model_call", inputTokens: usage.input, outputTokens: usage.output,
        reasoningTokens: 0, cacheReadTokens: usage.cacheRead, cacheWriteTokens: usage.cacheWrite, reasoningIncludedInOutput: true,
      },
      "fusion/context": {
        schemaVersion: 1, status: segments?.length ? "available" : "unavailable",
        reason: segments?.length ? undefined : "not_reported", estimated: true,
        usageObservedAt: new Date().toISOString(), observedAt: estimate?.observedAt, usedTokens: used, segments,
      },
    },
  };
}

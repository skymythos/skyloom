import assert from "node:assert/strict";
import test from "node:test";
import { piContextUsage } from "../src/context-usage.js";

const usage = { input: 60, output: 20, cacheRead: 30, cacheWrite: 10, totalTokens: 120, cost: { input: 0.1, output: 0.1, cacheRead: 0.1, cacheWrite: 0.1, total: 0.4 } };

test("Pi projects sampled input categories with their timestamp and actual input denominator", () => {
  const update = piContextUsage(usage, 1000, { estimate: { skills: 3, mcp_tools: 7 }, observedAt: "2026-10-10T16:00:00Z" })!;
  const detail = update._meta!["fusion/context"] as Record<string, unknown>;
  assert.equal(update.used, 100);
  assert.equal(detail.status, "available");
  assert.equal(detail.estimated, true);
  assert.equal(detail.observedAt, "2026-10-10T16:00:00Z");
  assert.ok(Number.isFinite(Date.parse(detail.usageObservedAt as string)));
  assert.deepEqual(detail.segments, [{ category: "skills", tokens: 30 }, { category: "mcp_tools", tokens: 70 }]);
  assert.deepEqual(update.cost, { amount: 0.4, currency: "USD" });
});

test("Pi distinguishes missing details from valid totals and does not invent unknown capacity", () => {
  const update = piContextUsage({ ...usage, cost: { ...usage.cost, total: 0 } }, 1000)!;
  const detail = update._meta!["fusion/context"] as Record<string, unknown>;
  assert.equal(detail.status, "unavailable");
  assert.equal(detail.reason, "not_reported");
  assert.equal(update.cost, undefined);
  assert.equal(piContextUsage(usage, undefined)?.size, 0);
  assert.equal(piContextUsage(usage, 0)?.used, 100);
  assert.equal(piContextUsage({ ...usage, input: -1000 }, 1000), undefined);
});

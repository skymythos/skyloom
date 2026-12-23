// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import { ActivityCalendar, RunCallHeatmap, SummaryStrip, TimeHeatmap } from "./analytics";
import type { ObservabilitySpan } from "../../lib/types";
import type { ObservabilityWorkspaceReport } from "../../lib/observability-api";

afterEach(cleanup);

const summary = {
  runs: 3, completed: 2, failed: 1, canceled: 0, running: 0,
  knownUsageRuns: 0, unknownUsageRuns: 3, knownCostRuns: 0, unknownCostRuns: 3, inputTokens: 0, outputTokens: 0,
  cacheReadTokens: 0, cacheWriteTokens: 0, reasoningTokens: 0,
  estimatedCostUsd: 0, durationMillis: 9_000,
};

it("把未采集的 Token、Cache 和成本展示为未知", () => {
  render(<MemoryRouter><SummaryStrip summary={summary} /></MemoryRouter>);
  expect(screen.getAllByText("未知")).toHaveLength(2);
  expect(screen.getByText("未知值不计作零")).toBeTruthy();
  expect(screen.queryByText("$0.0000")).toBeNull();
});

it("调用热力只归入叶子调用并可定位 Span", async () => {
  const onSpan = vi.fn();
  const make = (value: Partial<ObservabilitySpan>): ObservabilitySpan => ({ id: "root", name: "turn", status: "completed", startedAt: "2026-09-13T00:00:00.000Z", endedAt: "2026-09-13T00:00:01.000Z", durationMs: 1_000, attributes: {}, tokens: { input: 0, output: 0, reasoning: 0, cacheRead: 0, cacheWrite: 0 }, cost: { available: false, source: "unknown" }, ...value });
  const spans = [
    make({ id: "parent", name: "model turn", modelId: "m", durationMs: 900 }),
    make({ id: "leaf", parentId: "parent", name: "generation", modelId: "m", startedAt: "2026-09-13T00:00:00.100Z", endedAt: "2026-09-13T00:00:00.600Z", durationMs: 500 }),
  ];
  render(<MemoryRouter><RunCallHeatmap spans={spans} durationMillis={1_000} onSpan={onSpan} /></MemoryRouter>);
  const bucket = screen.getByRole("button", { name: /generation，500–583 ms，耗时 83ms/ });
  expect(screen.queryByText("model turn")).toBeNull();
  await userEvent.click(bucket);
  expect(onSpan).toHaveBeenCalledWith(expect.objectContaining({ id: "leaf" }));
});


function reportWith(buckets: ObservabilityWorkspaceReport["buckets"]): ObservabilityWorkspaceReport {
  return { from: buckets[0]?.start ?? "", to: buckets.at(-1)?.start ?? "", timezone: "Asia/Shanghai", bucket: "hour", summary, buckets, models: [], indexEvidence: "postgresql_run_index", detailEvidence: "not_queried" };
}
function bucket(start: string, runs: number, cost = 0) { return { start, summary: { ...summary, runs, completed: runs, failed: 0, knownUsageRuns: runs, unknownUsageRuns: 0, knownCostRuns: runs, unknownCostRuns: 0, estimatedCostUsd: cost } }; }

it.each([
  { timezone: "Mars/Olympus" }, { timezone: "" }, { timezone: null },
  { buckets: [bucket("not-a-date", 1)] }, { buckets: [bucket("", 1)] }, { buckets: [{ ...bucket("2026-09-13T00:00:00Z", 1), start: null }] },
  { buckets: [bucket("+275760-09-13T00:00:00.000Z", 1)] },
])("时间或时区无效时隔离两个图表并在新数据到达后恢复 %#", invalid => {
  const good = reportWith([bucket("2026-09-13T00:00:00Z", 1)]);
  const bad = { ...good, ...invalid } as ObservabilityWorkspaceReport;
  const onBucket = vi.fn();
  const charts = (report: ObservabilityWorkspaceReport) => <><ActivityCalendar report={report} metric="runs" onBucket={onBucket} /><TimeHeatmap report={report} metric="runs" onBucket={onBucket} /></>;
  const view = render(charts(bad));
  expect(screen.getAllByRole("alert")).toHaveLength(2);
  expect(screen.getAllByText(/报表时间或时区无效/)).toHaveLength(2);
  expect(screen.queryByRole("button")).toBeNull();
  expect(onBucket).not.toHaveBeenCalled();
  view.rerender(charts(good));
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getAllByRole("button")).toHaveLength(169);
});

it("活动日历按报表时区的自然日聚合小时桶，并以小额成本真实最大值计算色阶", () => {
  const report = reportWith([bucket("2026-09-12T16:30:00Z", 1, 0.009), bucket("2026-09-12T17:30:00Z", 2, 0.0092), bucket("2026-09-13T17:30:00Z", 1, 0.009)]);
  render(<ActivityCalendar report={report} metric="cost" onBucket={vi.fn()} />);
  const days = screen.getAllByRole("button");
  expect(days).toHaveLength(2);
  expect(days[0]?.getAttribute("aria-label")).toContain("$0.0182");
  expect(days[0]?.getAttribute("data-level")).toBe("4");
  expect(days[1]?.getAttribute("data-level")).toBe("2");
  expect(days[0]?.className).toContain("bg-success");
});

it("时段热力先聚合跨周的同一星期与小时再计算最大值", () => {
  const report = reportWith([bucket("2026-09-07T01:00:00Z", 3), bucket("2026-09-14T01:00:00Z", 4), bucket("2026-09-08T01:00:00Z", 5)]);
  render(<TimeHeatmap report={report} metric="runs" onBucket={vi.fn()} />);
  const monday = screen.getByRole("button", { name: /周一 9:00，执行 7/ });
  expect(monday.getAttribute("data-level")).toBe("4");
  expect(monday.className).toContain("bg-success");
});

it("调用恰好在 Run 右端点结束时归入最后一桶，且带模型标识的父 Span 不计入", async () => {
  const onSpan = vi.fn();
  const base = { status: "completed", attributes: {}, tokens: { input: 0, output: 0, reasoning: 0, cacheRead: 0, cacheWrite: 0 }, cost: { available: false, source: "unknown" } } as const;
  const spans: ObservabilitySpan[] = [
    { ...base, id: "session", name: "session", modelId: "m", startedAt: "2026-09-13T00:00:00Z", endedAt: "2026-09-13T00:00:01Z", durationMs: 1000 },
    { ...base, id: "leaf", parentId: "session", name: "tool", toolCallId: "tool-1", startedAt: "2026-09-13T00:00:00.900Z", endedAt: "2026-09-13T00:00:01Z", durationMs: 100 },
  ];
  render(<RunCallHeatmap spans={spans} durationMillis={1000} onSpan={onSpan} />);
  const last = screen.getByRole("button", { name: /tool，917–1000 ms，耗时 83ms/ });
  expect(screen.queryByText("session")).toBeNull();
  await userEvent.click(last);
  expect(onSpan).toHaveBeenCalledWith(expect.objectContaining({ id: "leaf" }));
});


it("调用热力可切换完成量指标并保持未知成本语义", async () => {
  const base = { status: "completed", attributes: {}, startedAt: "2026-09-13T00:00:00Z", endedAt: "2026-09-13T00:00:01Z", durationMs: 1000, tokens: { input: 12, output: 3, reasoning: 1, cacheRead: 4, cacheWrite: 2 } } as const;
  const spans: ObservabilitySpan[] = [
    { ...base, id: "model", name: "generation", modelId: "m", cost: { available: false, source: "unknown" } },
    { ...base, id: "tool", name: "search", toolCallId: "tool-1", startedAt: "2026-09-13T00:00:00.5Z", cost: { available: true, source: "provider_reported", totalUsd: 0.0182 } },
  ];
  render(<RunCallHeatmap spans={spans} durationMillis={1000} onSpan={vi.fn()} />);
  const user = userEvent.setup();
  const select = screen.getByRole("combobox", { name: "调用热力指标" });
  await user.click(select); await user.click(screen.getByRole("option", { name: "成本" }));
  expect(screen.getByRole("button", { name: /generation.*成本 未知/ }).textContent).toBe("未知");
  expect(screen.getByRole("button", { name: /search.*成本 \$0\.0182/ }).textContent).toBe("$0.0182");
  await user.click(select); await user.click(screen.getByRole("option", { name: "工具" }));
  expect(screen.getByRole("button", { name: /search.*工具 1/ }).textContent).toBe("1");
  expect(screen.getAllByText(/generation|search/).length).toBeGreaterThanOrEqual(2);
});

it("成功率使用完成结果分母和阈值色，缓存与未分类 Token 只累加一次", () => {
  render(<SummaryStrip summary={{ ...summary, completed: 98, failed: 2, running: 10, canceled: 5, knownUsageRuns: 1, inputTokens: 10, outputTokens: 4, cacheReadTokens: 3, cacheWriteTokens: 2, unclassifiedTokens: 1, estimatedCostUsd: 0.024 }} />);
  expect(screen.getByText("98.0%").closest("strong")?.className).toContain("text-success");
  expect(screen.getByText("98 / 100 次成功或失败执行")).toBeTruthy();
  expect(screen.getByText("20")).toBeTruthy();
  expect(screen.getByText("$0.0240")).toBeTruthy();
});

it("没有完成执行时成功率未知", () => {
  render(<SummaryStrip summary={{ ...summary, completed: 0, failed: 0, running: 3 }} />);
  expect(screen.getByText("—").closest("strong")?.className).toContain("text-muted-foreground");
  expect(screen.queryByText("100.0%")).toBeNull();
});

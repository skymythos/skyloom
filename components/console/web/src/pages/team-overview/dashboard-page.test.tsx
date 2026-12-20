// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { TeamOverviewSettingsPage } from "../team-settings-pages";
import { MetricChart } from "./dashboard-ui";
import { completeCost, delta, safeProviderHref, validateRunReport } from "./dashboard-data";
import type { ObservabilityWorkspaceReport } from "../../lib/observability-api";
const summary = { runs: 24, completed: 18, failed: 3, canceled: 1, running: 2, knownUsageRuns: 24, unknownUsageRuns: 0, knownCostRuns: 23, unknownCostRuns: 1, inputTokens: 100, outputTokens: 50, cacheReadTokens: 10, cacheWriteTokens: 5, reasoningTokens: 5, estimatedCostUsd: 12.34, durationMillis: 10000000, durationKnownRuns: 22, durationUnknownRuns: 2, durationP50Millis: 3600000, durationP90Millis: 7200000 };
function fixtures(url: URL, empty = false, seconds = false): unknown {
  const q = url.searchParams, from = q.get("from")!, to = q.get("to")!;
  if (url.pathname.endsWith("/chat/projects")) return [{ id: "p", name: "Platform project", workspaceId: "ws" }];
  if (url.pathname.endsWith("/observability/workspace-overview")) {
    const s = empty ? { ...summary, runs: 0, completed: 0, failed: 0, canceled: 0, running: 0, knownUsageRuns: 0, knownCostRuns: 0, unknownCostRuns: 0, estimatedCostUsd: 0, durationKnownRuns: 0, durationUnknownRuns: 0, durationP50Millis: null, durationP90Millis: null } : seconds ? { ...summary, durationP50Millis: 7000, durationP90Millis: 9905 } : summary;
    return { from, to, timezone: "Asia/Shanghai", bucket: "day", summary: s, buckets: seconds ? [{ start: from, summary: s }, { start: to, summary: { ...s, durationKnownRuns: 0, durationUnknownRuns: s.runs, durationP50Millis: null, durationP90Millis: null } }] : [{ start: from, summary: s }], models: empty ? [] : [{ providerId: "provider", modelId: "model", summary: s }], indexEvidence: "postgresql_run_index", detailEvidence: "not_queried" };
  }
  if (url.pathname.endsWith("/work/overview")) {
    const id = `work-${q.get("page") || 1}`;
    return { from, to, asOf: to, total: empty ? 0 : 25, counts: empty ? {} : { completed: 21, failed: 4 }, succeeded: empty ? 0 : 21, failed: empty ? 0 : 4, successRate: empty ? null : .84, acceptedDeliveries: null, humanIntervention: null, coverage: "task_only", buckets: [{ from, to, total: empty ? 0 : 25, succeeded: empty ? 0 : 21, failed: empty ? 0 : 4 }], items: empty ? [] : [{ id, source: "task", title: "Source work", status: "completed", createdAt: from, projectId: "p", task: { taskId: id, title: "Source work", status: "completed", worknodes: [] } }] };
  }
  if (url.pathname.endsWith("/employees/work-summary")) return { from, to, asOf: to, coverage: "authorized_employee_evidence", partial: !empty, employeeTotal: empty ? 0 : 1, items: empty ? [] : [{ employeeId: "e", name: "Digital engineer", role: "employee", records: null, succeeded: null, failed: null, cancelled: null, unknown: null, partial: true, unavailable: true, sourceTaskIds: [] }] };
  if (url.pathname.endsWith("/work/merge-requests")) return { from, to, asOf: to, coverage: "readable_task_publications", total: empty ? 0 : 2, known: empty ? 0 : 1, stale: 0, unknown: empty ? 0 : 1, createdInPeriod: empty ? 0 : null, mergedInPeriod: empty ? 0 : null, knownCreatedInPeriod: empty ? 0 : 1, knownMergedInPeriod: empty ? 0 : 1, counts: { draft: 0, open: 0, merged: empty ? 0 : 1, closed: 0, unknown: empty ? 0 : 1, stale: 0 }, items: [] };
  throw new Error(`Unexpected API ${url.pathname}`);
}
function Location() { return <output data-testid="location">{useLocation().search}</output>; }
function mount(options: { empty?: boolean; failMr?: boolean; seconds?: boolean; mode?: string } = {}) {
  const fetch = vi.fn(async (input: RequestInfo | URL) => { const url = new URL(String(input), "http://fixture"); if (options.failMr && url.pathname.endsWith("/work/merge-requests")) return new Response(JSON.stringify({ code: "unavailable", info: "offline" }), { status: 503 }); return new Response(JSON.stringify({ code: "ok", data: fixtures(url, options.empty, options.seconds), total: url.pathname.endsWith("/chat/projects") ? 1 : undefined }), { status: 200 }); });
  vi.stubGlobal("fetch", fetch);
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[`/w/ws/settings?section=team-overview${options.mode ? `&overviewMode=${options.mode}` : ""}`]}><TeamOverviewSettingsPage workspaceId="ws" currentUserId="user" /><Location /></MemoryRouter></QueryClientProvider>);
  return fetch;
}
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
it("defaults to the real dashboard, preserves unknown facts and separates source scopes", async () => {
  const fetch = mount();
  expect(screen.queryByText("交互原型 · 全部为示例数据")).toBeNull();
  expect(await screen.findByText("Digital engineer")).toBeTruthy();
  expect(screen.getAllByText("US$12.34").length).toBeGreaterThan(0);
  expect(screen.getAllByText("已确认至少 1 项，完整数量未知").length).toBeGreaterThan(0);
  expect(screen.getByText("来源不可用，计数未知")).toBeTruthy();
  expect(screen.getByText("缺少统一首次验收、拒绝与返工事件。")).toBeTruthy();
  expect(fetch.mock.calls.some(([url]) => String(url).includes("scope=team"))).toBe(true);
  expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
});
it("retired prototype query renders real data without an example mode entry", async () => {
  const fetch = mount({ mode: "prototype" });
  expect(await screen.findByText("Digital engineer")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "查看设计原型" })).toBeNull();
  expect(screen.queryByText("交互原型 · 全部为示例数据")).toBeNull();
  expect(fetch.mock.calls.some(([url]) => String(url).includes("observability/workspace-overview"))).toBe(true);
});
it("applies project and period to every source and preserves the section", async () => {
  const fetch = mount(); await screen.findByText("Digital engineer"); const user = userEvent.setup();
  await user.click(screen.getByRole("combobox", { name: "项目范围" })); await user.click(await screen.findByRole("option", { name: "Platform project" }));
  await user.click(screen.getByRole("combobox", { name: "统计周期" })); await user.click(await screen.findByRole("option", { name: "最近 30 天" }));
  await waitFor(() => { for (const path of ["work/overview", "observability/workspace-overview", "employees/work-summary", "work/merge-requests"]) expect(fetch.mock.calls.some(([raw]) => { const url = new URL(String(raw), "http://fixture"); return url.pathname.endsWith(path) && url.searchParams.get("projectId") === "p" && Date.parse(url.searchParams.get("to")!) - Date.parse(url.searchParams.get("from")!) === 30 * 86400000; })).toBe(true); });
  expect(screen.getByTestId("location").textContent).toContain("section=team-overview");
});
it("pages real work records through the source API and returns focus on Escape", async () => {
  const fetch = mount(); await screen.findByText("Digital engineer"); const user = userEvent.setup();
  const trigger = within(screen.getByLabelText("工作成效指标")).getByRole("button", { name: "25" });
  await user.click(trigger); const dialog = screen.getByRole("dialog");
  expect(await within(dialog).findByRole("link", { name: "Source work" })).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "下一页" }));
  await waitFor(() => expect(fetch.mock.calls.some(([url]) => String(url).includes("page=2"))).toBe(true));
  await user.keyboard("{Escape}"); expect(screen.queryByRole("dialog")).toBeNull(); expect(document.activeElement).toBe(trigger);
});
it("keeps other sources visible when MR fails, and empty duration remains unknown", async () => {
  mount({ failMr: true }); expect(await screen.findByText("Digital engineer")).toBeTruthy();
  expect(await screen.findByText("数据暂不可用")).toBeTruthy(); expect(screen.getByRole("table", { name: "模型消耗分布" })).toBeTruthy();
  cleanup(); mount({ empty: true }); await screen.findByText("完整成本记录 0 / 0");
  expect(screen.queryByText("0.00 小时")).toBeNull();
});
it("rejects inconsistent aggregates and unsafe external URLs", () => {
  const report = fixtures(new URL("http://fixture/observability/workspace-overview?from=2026-10-01T00:00:00Z&to=2026-10-02T00:00:00Z")) as ObservabilityWorkspaceReport;
  expect(() => validateRunReport({ ...report, summary: { ...report.summary, completed: 999 } })).toThrow();
  expect(delta(3, 0)).toBeNull(); expect(completeCost(summary)).toBe(false);
  expect(safeProviderHref("javascript:alert(1)")).toBeUndefined(); expect(safeProviderHref("https://user:secret@example.test/a")).toBeUndefined();
});

it("renders second-scale duration values and leaves unknown buckets empty", async () => {
  mount({ seconds: true });
  await screen.findByText("Digital engineer");
  const chart = await screen.findByRole("img", { name: "运行耗时分布趋势" });
  const titles = [...chart.querySelectorAll("circle title")].map(node => node.textContent);
  expect(titles).toHaveLength(2);
  expect(titles.some(title => title?.includes("P50: 7.0 秒"))).toBe(true);
  expect(titles.some(title => title?.includes("P90: 9.9 秒"))).toBe(true);
  expect(titles.every(title => !title?.includes("小时"))).toBe(true);
});

it("scales small USD amounts while retaining zero and unknown values", () => {
  const { rerender } = render(<MetricChart title="cost" note="" dates={["a", "b", "c"]} unit="USD" series={[{ name: "cost", values: [0.00364662, 0.00597522, null] }]} onDetail={() => {}} />);
  const chart = screen.getByRole("img", { name: "cost" });
  const circles = chart.querySelectorAll("circle");
  expect(circles).toHaveLength(2);
  expect(circles[0].getAttribute("cx")).toBe("72");
  expect(chart.querySelector("text[text-anchor=end]")?.getAttribute("x")).toBe("62");
  expect(Number(circles[1].getAttribute("cy"))).toBeLessThan(50);
  expect([...chart.querySelectorAll("text")].some(node => node.textContent === "0.00657")).toBe(true);
  expect(circles[0].textContent).toContain("0.00365 USD");
  rerender(<MetricChart title="cost" note="" dates={["a", "b"]} unit="USD" series={[{ name: "cost", values: [0, null] }]} onDetail={() => {}} />);
  expect(chart.querySelectorAll("circle")).toHaveLength(1);
  expect(Number(chart.querySelector("circle")?.getAttribute("cy"))).toBe(154);
});

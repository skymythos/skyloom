// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { getWorkOverview, type WorkOverview } from "../api/work-overview";
import { WorkOverviewTrend, trendWindows } from "./work-overview-trend";
vi.mock("../api/work-overview", () => ({ getWorkOverview: vi.fn() }));
afterEach(() => { cleanup(); vi.resetAllMocks(); });
const options = { from: "2026-10-22T00:00:00Z", to: "2026-10-29T00:00:00Z", page: 4, size: 20, projectId: "project-a" };
const current: WorkOverview = { from: options.from, to: options.to, items: [], total: 100, succeeded: 90, failed: 10, successRate: .9, counts: { completed: 90, failed: 10 }, acceptedDeliveries: null, humanIntervention: null, asOf: options.to, coverage: "task_only" };
function mount() {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><WorkOverviewTrend workspaceId="ws" options={options} current={current} /></QueryClientProvider>);
}
it("uses contiguous half-open windows and the same filters, independent of pagination", () => {
  const windows = trendWindows(options);
  expect(windows).toHaveLength(7);
  expect(windows[0].from).toBe("2026-10-15T00:00:00.000Z");
  expect(windows[0].to).toBe(options.from);
  expect(windows[1].from).toBe(new Date(options.from).toISOString());
  expect(windows[6].to).toBe(new Date(options.to).toISOString());
  for (let i = 2; i < windows.length; i++) expect(windows[i].from).toBe(windows[i - 1].to);
  expect(windows.every(window => window.projectId === "project-a" && window.page === 1)).toBe(true);
});
it.each([[.8, "成功率改善"], [.95, "成功率下降"], [.9, "成功率持平"], [null, "缺少可比较的终态记录"]] as const)("compares authoritative rates %s", async (rate, label) => {
  vi.mocked(getWorkOverview).mockImplementation(async (_ws, query) => ({ ...current, ...query, successRate: query.to === options.from ? rate : .9 }));
  mount();
  expect(await screen.findByText(label)).toBeTruthy();
  expect(screen.getByRole("img", { name: "执行结果趋势" })).toBeTruthy();
  expect(getWorkOverview).toHaveBeenCalledTimes(7);
});
it("keeps unavailable comparisons distinct from empty data", async () => {
  vi.mocked(getWorkOverview).mockRejectedValue(new Error("offline"));
  mount();
  expect(await screen.findByText("趋势数据暂不可用，当前统计仍可查看。")).toBeTruthy();
  expect(screen.queryByText("成功率持平")).toBeNull();
});

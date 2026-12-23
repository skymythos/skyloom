// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { WorkOverviewPage } from "./work-overview-page";

vi.mock("../api/chat-projects", () => ({ listChatProjects: vi.fn(async () => ({ items: [{ id: "project-b", name: "名称候选项目" }], total: 1 })) }));

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
const task = { source: "task", id: "task-a", title: "客户调研", status: "completed", createdAt: "2026-10-27T00:00:00Z", projectId: "project-a", task: { taskId: "task-a", title: "客户调研", status: "completed", worknodes: [] } };
const overview = { items: [task], total: 100, counts: { completed: 18, failed: 2, running: 80 }, succeeded: 18, failed: 2, successRate: 0.9, acceptedDeliveries: null, humanIntervention: null, asOf: "2026-10-27T00:00:00Z", from: "2026-10-20T00:00:00Z", to: "2026-10-27T00:00:00Z", coverage: "task_only" };
function LocationProbe() { return <output data-testid="location">{useLocation().search}</output>; }
function mount(path = "/w/ws/overview") {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[path]}><Routes><Route path="/w/:workspaceId/overview" element={<><WorkOverviewPage /><LocationProbe /></>} /></Routes></MemoryRouter></QueryClientProvider>);
}
function response(data: unknown) { return { ok: true, json: async () => ({ code: "ok", data }) }; }

describe("real work overview", () => {
  it("uses full-cohort server counts, preserves unknown delivery and links the Task", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response(overview)));
    mount();
    const link = await screen.findByRole("link", { name: "客户调研" });
    expect(link.getAttribute("href")).toBe("/w/ws/tasks/task-a");
    expect(screen.getByText("90.0%")).toBeTruthy();
    expect(screen.getByText("100")).toBeTruthy();
    expect(within(document.querySelector("dl")!).getAllByText("未知")).toHaveLength(2);
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.getAllByRole("combobox", { name: "执行状态" })).toHaveLength(1);
    await userEvent.setup().click(screen.getByRole("button", { name: "统计说明" }));
    expect(screen.getByText(/取消、进行中、暂停、未知均不进入分母/)).toBeTruthy();
  });
  it("selects a project by name and submits its ID", async () => {
    const fetch = vi.fn().mockResolvedValue(response(overview)); vi.stubGlobal("fetch", fetch);
    mount(); await screen.findByRole("link", { name: "客户调研" });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "更多筛选" }));
    await user.click(screen.getByRole("combobox", { name: "项目" }));
    await user.click(await screen.findByRole("option", { name: "名称候选项目" }));
    await waitFor(() => expect(fetch.mock.calls.some(([url]) => String(url).includes("projectId=project-b"))).toBe(true));
  });
  it("does not turn source failure or an invalid rate into a zero-success dashboard", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response({ ...overview, successRate: 2 })));
    mount(); await screen.findByText("无法读取工作数据，请重试。");
    expect(screen.queryByText("0.0%")).toBeNull();
    expect(screen.queryByRole("table", { name: "工作明细" })).toBeNull();
  });
  it("keeps a valid empty cohort rate unknown", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response({ ...overview, items: [], counts: {}, total: 0, succeeded: 0, failed: 0, successRate: null })));
    mount(); await screen.findByText("当前范围没有工作记录");
    expect(screen.queryByText("0.0%")).toBeNull();
    expect(within(document.querySelector("dl")!).getAllByText("未知")).toHaveLength(3);
  });
  it("clears obsolete source and Agent filters while preserving page and project", async () => {
    const fetch = vi.fn().mockResolvedValue(response(overview)); vi.stubGlobal("fetch", fetch);
    mount("/w/ws/overview?page=3&days=30&projectId=project-a&source=work&agentId=agent-a");
    await screen.findByRole("link", { name: "客户调研" });
    await waitFor(() => expect(fetch.mock.calls.some(([url]) => { const q = new URL(String(url), "http://fixture").searchParams; return q.get("page") === "3" && q.get("projectId") === "project-a" && !q.has("source") && !q.has("agentId"); })).toBe(true));
    expect(screen.queryByRole("combobox", { name: "工作来源" })).toBeNull();
    expect(screen.queryByRole("textbox", { name: "主责 Agent ID" })).toBeNull();
    const user = userEvent.setup();
    await user.click(screen.getByRole("link", { name: "project-a" }));
    await waitFor(() => expect(fetch.mock.calls.some(([url]) => { const q = new URL(String(url), "http://fixture").searchParams; return q.get("projectId") === "project-a" && q.get("page") === "1" && !q.has("source") && !q.has("agentId"); })).toBe(true));
  });
  it.each(["expired", "cancelling"])("recovers obsolete status %s without sending it to the API", async status => {
    const fetch = vi.fn().mockResolvedValue(response(overview)); vi.stubGlobal("fetch", fetch);
    mount(`/w/ws/overview?days=30&page=3&query=研究&projectId=project-a&status=${status}`);
    await screen.findByRole("link", { name: "客户调研" });
    await waitFor(() => {
      const location = new URLSearchParams(screen.getByTestId("location").textContent ?? "");
      expect(Object.fromEntries(location)).toMatchObject({ days: "30", query: "研究", projectId: "project-a" });
      expect(location.has("status")).toBe(false);
      expect(location.has("page")).toBe(false);
    });
    const queries = fetch.mock.calls.map(([url]) => new URL(String(url), "http://fixture").searchParams);
    expect(queries.every(q => !q.has("status") && q.get("page") === "1" && q.get("query") === "研究" && q.get("projectId") === "project-a")).toBe(true);
  });
  it("preserves an unknown execution state and excludes it from the denominator", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response({ ...overview, items: [{ ...task, status: "future_state" }], counts: { completed: 18, failed: 2, future_state: 80 } })));
    mount(); await screen.findByRole("link", { name: "客户调研" });
    expect(screen.getByText("90.0%")).toBeTruthy();
    expect(within(screen.getByRole("table", { name: "工作明细" })).getByText("未知")).toBeTruthy();
  });
  it.each([{ succeeded: 19 }, { counts: { completed: -1, failed: 101 } }, { successRate: 0 }, { asOf: "invalid" }, { total: -1 }])("rejects inconsistent metric facts %j", async patch => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response({ ...overview, ...patch })));
    mount(); await screen.findByText("无法读取工作数据，请重试。");
    expect(screen.queryByRole("table", { name: "工作明细" })).toBeNull();
  });
});

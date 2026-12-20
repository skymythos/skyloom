// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { FusionAgentsRoutes } from "./routes";

const mockGetCurrentIdentity = vi.hoisted(() => async () => ({ userId: "member", workspaceMemberships: [{ workspaceId: "w1", role: "workspace_member" }] }));
vi.mock("../../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../../lib/http-api", async importOriginal => ({
  ...await importOriginal<typeof import("../../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity,
}));
afterEach(cleanup);

function setup(api = new MockFusionAgentsApi({ stepMs: 0 })) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/w1/agents/flows"]}><Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes></MemoryRouter></QueryClientProvider>);
  return { api, client, user: userEvent.setup() };
}

const selection = (name: string) => screen.getByRole("checkbox", { name: `选择流程“${name}”` });
const selectPage = () => screen.getByRole("checkbox", { name: "选择当前页全部流程" });
const openDelete = async (user: ReturnType<typeof userEvent.setup>, count: number) => {
  await user.click(screen.getByRole("button", { name: "批量删除" }));
  return screen.findByRole("dialog", { name: `删除所选的 ${count} 个流程？` });
};

describe("Automation flow bulk deletion", () => {
  it("selects with the keyboard, supports mixed page selection, and cancels without deleting", async () => {
    const { api, user } = setup();
    const remove = vi.spyOn(api, "deleteFlow");
    await screen.findByRole("link", { name: "周报汇总" });
    expect(screen.getByRole("button", { name: "批量删除" }).hasAttribute("disabled")).toBe(true);
    selection("周报汇总").focus();
    await user.keyboard(" ");
    expect(selectPage().getAttribute("aria-checked")).toBe("mixed");
    expect(screen.getByText("已选 1 个流程")).toBeTruthy();
    const dialog = await openDelete(user, 1);
    expect(within(dialog).getByText("周报汇总")).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(remove).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "取消选择" }));
    expect(selectPage().getAttribute("aria-checked")).toBe("false");
  });

  it("deletes only the chosen flows and preserves the other rows", async () => {
    const { api, user } = setup();
    const remove = vi.spyOn(api, "deleteFlow");
    await screen.findByRole("link", { name: "周报汇总" });
    await user.click(selection("周报汇总"));
    await user.click(selection("每日发布巡检"));
    const dialog = await openDelete(user, 2);
    expect(remove).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "删除" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(remove.mock.calls.map(([id]) => id).sort()).toEqual(["daily-release", "weekly"]);
    expect(screen.queryByRole("link", { name: "周报汇总" })).toBeNull();
    expect(screen.getByRole("link", { name: "新 Issue 分诊" })).toBeTruthy();
    expect(screen.getByText("已删除 2 个流程")).toBeTruthy();
  });

  it("keeps named failures and retries only failed flows after partial success", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const original = api.deleteFlow.bind(api);
    let fail = true;
    const remove = vi.spyOn(api, "deleteFlow").mockImplementation(async id => {
      if (id === "weekly" && fail) throw new Error("workflow unavailable");
      return original(id);
    });
    const { user } = setup(api);
    await screen.findByRole("link", { name: "周报汇总" });
    await user.click(selection("周报汇总"));
    await user.click(selection("每日发布巡检"));
    const dialog = await openDelete(user, 2);
    await user.click(within(dialog).getByRole("button", { name: "删除" }));
    const remaining = await screen.findByRole("dialog", { name: "删除所选的 1 个流程？" });
    expect((await within(remaining).findByRole("alert")).textContent).toContain("周报汇总");
    expect(screen.getByText("已删除 1 个流程")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "每日发布巡检" })).toBeNull();
    fail = false;
    await user.click(within(remaining).getByRole("button", { name: "重试失败项" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(remove.mock.calls.filter(([id]) => id === "daily-release")).toHaveLength(1);
    expect(remove.mock.calls.filter(([id]) => id === "weekly")).toHaveLength(2);
    expect(screen.getByText("已删除 2 个流程")).toBeTruthy();
  });

  it("blocks duplicate submission and closing while deletion is pending", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    let finish!: () => void;
    const pending = new Promise<void>(resolve => { finish = resolve; });
    const original = api.deleteFlow.bind(api);
    const remove = vi.spyOn(api, "deleteFlow").mockImplementation(async id => { await pending; await original(id); });
    const { user } = setup(api);
    await screen.findByRole("link", { name: "周报汇总" });
    await user.click(selection("周报汇总"));
    const dialog = await openDelete(user, 1);
    const confirm = within(dialog).getByRole("button", { name: "删除" });
    await user.dblClick(confirm);
    expect(confirm.hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog")).toBeTruthy();
    expect(remove).toHaveBeenCalledTimes(1);
    await act(async () => { finish(); await pending; });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("clears selection when search or status changes so hidden flows are not deleted", async () => {
    const { user } = setup();
    await screen.findByRole("link", { name: "周报汇总" });
    await user.click(selectPage());
    expect(selectPage().getAttribute("aria-checked")).toBe("true");
    await user.type(screen.getByRole("textbox", { name: "搜索流程" }), "周报");
    expect(selection("周报汇总").getAttribute("aria-checked")).toBe("false");
    expect(screen.getByRole("button", { name: "批量删除" }).hasAttribute("disabled")).toBe(true);
    await user.clear(screen.getByRole("textbox", { name: "搜索流程" }));
    await user.click(selection("周报汇总"));
    await user.click(screen.getByRole("combobox", { name: "状态" }));
    await user.click(await screen.findByRole("option", { name: /已暂停/ }));
    expect(screen.queryByText("已选 1 个流程")).toBeNull();
    expect(screen.getByRole("button", { name: "批量删除" }).hasAttribute("disabled")).toBe(true);
  });

  it("selects only the current page and keeps selection across pages", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const [flow] = await api.listFlows();
    api.listFlows = async () => Array.from({ length: 21 }, (_, index) => ({ ...flow, id: `flow-${index}`, name: `流程 ${index}` }));
    const { user } = setup(api);
    await screen.findByRole("link", { name: "流程 0" });
    await user.click(selectPage());
    expect(screen.getByText("已选 20 个流程")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: /下一页/ }));
    expect(await screen.findByRole("link", { name: "流程 20" })).toBeTruthy();
    expect(selectPage().getAttribute("aria-checked")).toBe("false");
    await user.click(selectPage());
    expect(screen.getByText("已选 21 个流程")).toBeTruthy();
    const dialog = await openDelete(user, 21);
    expect(within(dialog).getAllByRole("listitem")).toHaveLength(21);
  });
});

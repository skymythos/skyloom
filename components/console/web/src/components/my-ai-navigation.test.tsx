// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { colleagueQueryKey, type ColleagueApi, type Employee, type Page } from "../store/colleague-store";
import { StaffNavigation } from "./my-ai-navigation";

// 保留导航真实数据层、头像和路由，仅固定翻译，避免文案更新掩盖交互合同。
vi.mock("./use-i18n", () => ({ useI18n: () => ({ t: (key: string) => key }) }));
afterEach(cleanup);
const employee = (id: string, name: string, kind: Employee["kind"] = "specialist"): Employee => ({ id, name, kind, responsibility: "协作职责", revision: 1, lifecycle: "active", status: "ready", reasons: [] });
const page = (items: Employee[], number = 1, total = items.length): Page<Employee> => ({ items, page: number, size: 50, total });
function setup(list: ColleagueApi["list"], ownerId = "alice", search = "?section=employees&employee=e2&create=1&memoryId=old&operation=old") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const api = { list } as ColleagueApi;
  const tree = (owner: string, workspaceId = "ws1") => <QueryClientProvider client={client}><MemoryRouter><StaffNavigation ownerId={owner} workspaceId={workspaceId} search={search} api={api} /></MemoryRouter></QueryClientProvider>;
  return { ...render(tree(ownerId)), client, tree };
}
it("真实查询授权员工，平铺每人入口并准确选中，排除 root 与旧上下文", async () => {
  const list = vi.fn<ColleagueApi["list"]>().mockResolvedValue(page([employee("root", "根员工", "root"), employee("e1", "设计师"), employee("e2", "开发者")]));
  const { client } = setup(list);
  const selected = await screen.findByRole("link", { name: /开发者/ });
  expect(list).toHaveBeenCalledWith({ ownerId: "alice", workspaceId: "ws1", kind: "professional", page: 1, size: 50 }, expect.any(AbortSignal));
  for (const link of screen.getAllByRole("link").filter(link => link.textContent !== "employee.catalog.market")) {
    expect(link.classList.contains("min-h-12")).toBe(true);
    expect(link.classList.contains("h-9")).toBe(false);
  }
  expect(screen.getByRole("link", { name: "employee.catalog.create" }).getAttribute("href")).toBe("/w/ws1/my-ai/agents/new");
  expect(selected.getAttribute("href")).toBe("/w/ws1/my-ai?section=employees&employee=e2&tab=overview");
  expect(selected.getAttribute("aria-current")).toBe("page");
  expect(screen.getByRole("link", { name: /设计师/ }).getAttribute("aria-current")).toBeNull();
  expect(screen.queryByRole("link", { name: /根员工/ })).toBeNull();
  expect(screen.queryByRole("link", { name: /employee.platform.directory/ })).toBeNull();
  expect(screen.getByRole("tab", { name: "employee.catalog.hired" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("tab", { name: "employee.catalog.marketTab" }).getAttribute("aria-selected")).toBe("false");
  expect(screen.queryByRole("link", { name: "employee.catalog.creations" })).toBeNull();
  expect(screen.getAllByRole("link")).toHaveLength(4);
  await act(async () => { await client.invalidateQueries({ queryKey: colleagueQueryKey({ ownerId: "alice", workspaceId: "ws1" }) }); });
  expect(list).toHaveBeenCalledTimes(2);
});
it("分页继续加载而不漏掉后续员工", async () => {
  const list = vi.fn<ColleagueApi["list"]>().mockResolvedValueOnce(page([employee("e1", "首位员工")], 1, 51)).mockResolvedValueOnce(page([employee("e2", "末位员工")], 2, 51));
  setup(list);
  fireEvent.click(await screen.findByRole("button", { name: "employee.platform.loadMore" }));
  await screen.findByRole("link", { name: /末位员工/ });
  expect(screen.getByRole("link", { name: /首位员工/ })).toBeTruthy();
  expect(list.mock.calls[1][0].page).toBe(2);
  expect(screen.queryByRole("button", { name: "employee.platform.loadMore" })).toBeNull();
});
it("失败显示重试而不是空目录", async () => {
  const list = vi.fn<ColleagueApi["list"]>().mockRejectedValueOnce(new Error("failed")).mockResolvedValueOnce(page([employee("e1", "恢复员工")]));
  setup(list);
  await screen.findByRole("alert");
  expect(screen.queryByText("employee.platform.empty")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "employee.platform.retry" }));
  await screen.findByRole("link", { name: /恢复员工/ });
  expect(screen.queryByRole("alert")).toBeNull();
});
it("owner 或 workspace 缺失不查询，切换 owner 不泄露旧员工", async () => {
  const list = vi.fn<ColleagueApi["list"]>().mockResolvedValueOnce(page([employee("e1", "Alice员工")])).mockImplementation(() => new Promise(() => {}));
  const view = setup(list, "");
  expect(list).not.toHaveBeenCalled();
  view.rerender(view.tree("alice", ""));
  expect(list).not.toHaveBeenCalled();
  view.rerender(view.tree("alice"));
  await screen.findByRole("link", { name: /Alice员工/ });
  view.rerender(view.tree("bob"));
  expect(screen.queryByRole("link", { name: /Alice员工/ })).toBeNull();
  await waitFor(() => expect(list).toHaveBeenCalledTimes(2));
  expect(list.mock.calls[1][0].ownerId).toBe("bob");
  expect(screen.getByRole("status").textContent).toBe("employee.platform.loading");
});
it("追加页失败保留已加载员工，重试只补失败页", async () => {
  const list = vi.fn<ColleagueApi["list"]>()
    .mockResolvedValueOnce(page([employee("e1", "已加载员工")], 1, 51))
    .mockRejectedValueOnce(new Error("next page failed"))
    .mockResolvedValueOnce(page([employee("e2", "后续员工")], 2, 51));
  setup(list);
  fireEvent.click(await screen.findByRole("button", { name: "employee.platform.loadMore" }));
  await screen.findByRole("alert");
  expect(screen.getByRole("link", { name: /已加载员工/ })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "employee.platform.retry" }));
  await screen.findByRole("link", { name: /后续员工/ });
  expect(list.mock.calls.map(([input]) => input.page)).toEqual([1, 2, 2]);
});

it.each([
  ["employee", "hired"],
  ["unknown", "hired"],
  ["experience", "market"],
])("创建参数 %s 只按有效经验创建选择市场区域", (create, area) => {
  const list = vi.fn<ColleagueApi["list"]>().mockResolvedValue(page([]));
  setup(list, "alice", `?create=${create}`);
  expect(screen.getByRole("tab", { name: "employee.catalog.hired" }).getAttribute("aria-selected")).toBe(String(area === "hired"));
  expect(screen.getByRole("tab", { name: "employee.catalog.marketTab" }).getAttribute("aria-selected")).toBe(String(area === "market"));
  if (area === "hired") {
    expect(screen.getByRole("link", { name: /employee.platform.skybot/ }).getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("link", { name: "employee.catalog.create" }).getAttribute("aria-current")).toBeNull();
  }
});

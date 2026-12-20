// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { StaffNavigation } from "./my-ai-navigation";
import { EmployeeCatalog } from "../pages/employee-catalog";
import { colleagueApi } from "../lib/colleague-api";
import { getCurrentIdentity, listMarketplaceAssets } from "../lib/http-api";
import type { Employee } from "../store/colleague-store";
import type { MarketplaceAsset } from "../lib/types";

vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", () => ({ getCurrentIdentity: vi.fn(), listMarketplaceAssets: vi.fn() }));
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn() } }));
vi.mock("../lib/agent-role-tags-api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/agent-role-tags-api")>();
  const defaults = [
    { id: "architect", label: "架构师", builtin: true, customized: false, sortOrder: 10, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "developer", label: "开发工程师", builtin: true, customized: false, sortOrder: 20, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "reviewer", label: "代码审查员", builtin: true, customized: false, sortOrder: 30, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "tester", label: "测试工程师", builtin: true, customized: false, sortOrder: 40, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
  ];
  return { ...actual, listAgentRoleTags: vi.fn().mockResolvedValue(defaults), useAgentRoleTags: () => ({ data: defaults, isSuccess: true, isLoading: false, isError: false, refetch: vi.fn() }) };
});
afterEach(cleanup);
const worker: Employee = { id: "worker", name: "协作甲", kind: "specialist", responsibility: "核对交付", revision: 1, lifecycle: "active", status: "ready", reasons: [] };
const definition = (id: string, roles: string[]): MarketplaceAsset => ({ id, kind: "agent", name: id, displayName: id, scope: "workspace", status: "active", authorUserId: "viewer", maintainerUserIds: [], revision: 1, tagRevision: 0, createdAt: "2026-11-01", updatedAt: "2026-11-01", releases: [], draft: { revision: 1, updatedBy: "viewer", updatedAt: "2026-11-01", content: { agentKind: "fusion_managed_role", schemaVersion: "v1", name: id, description: "定义职责", version: "1.0.0", instructions: "核对事实", capabilityRefs: [], roles } } });
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [worker], page: 1, size: 50, total: 1 });
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "viewer", displayName: "我", isAdmin: false });
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => scope === "workspace" ? [definition("开发定义", ["developer"]), definition("测试定义", ["tester"]), definition("旧定义", [])] : []);
});
function Surface() {
  const location = useLocation();
  const navigate = useNavigate();
  return <><StaffNavigation ownerId="viewer" workspaceId="ws" search={location.search} /><output aria-label="位置">{location.pathname}{location.search}</output><button onClick={() => navigate("/w/ws/my-ai?section=employees&employee=worker&tab=memory")}>工作经验位置</button><Routes><Route path="/w/:workspaceId/my-ai" element={new URLSearchParams(location.search).get("section") === "market" ? <EmployeeCatalog view="market" /> : <p>员工工作面</p>} /><Route path="/w/:workspaceId/my-ai/agents/:assetId" element={<p>员工定义详情</p>} /></Routes></>;
}
function setup(entry = "/w/ws/my-ai?section=employees&employee=worker&tab=memory") {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[entry]}><Surface /></MemoryRouter></QueryClientProvider>);
}
it("两页签分别恢复员工页签、市场分类与搜索，市场时不混入员工行", async () => {
  const user = userEvent.setup(); setup();
  await screen.findByRole("link", { name: /协作甲/ });
  await user.click(screen.getByRole("tab", { name: "员工市场" }));
  expect(screen.queryByRole("link", { name: /协作甲/ })).toBeNull();
  await user.click(screen.getByRole("link", { name: "开发工程师" }));
  await screen.findByRole("article", { name: "开发定义" });
  expect(screen.queryByRole("article", { name: "测试定义" })).toBeNull();
  await user.type(screen.getByRole("textbox", { name: "搜索员工名称或职责" }), "开发");
  await waitFor(() => expect(screen.getByLabelText("位置").textContent).toContain("q="));
  const market = screen.getByLabelText("位置").textContent;
  await user.click(screen.getByRole("tab", { name: "已雇佣" }));
  expect(screen.getByLabelText("位置").textContent).toBe("/w/ws/my-ai?section=employees&employee=worker&tab=memory");
  await user.click(screen.getByRole("tab", { name: "员工市场" }));
  await screen.findByRole("article", { name: "开发定义" });
  expect(screen.getByLabelText("位置").textContent).toBe(market);
  expect(screen.getByRole("textbox", { name: "搜索员工名称或职责" })).toHaveProperty("value", "开发");
});
it("市场详情切换出去再回来保留详情及列表返回上下文", async () => {
  const user = userEvent.setup(); setup("/w/ws/my-ai?section=market&role=developer&q=开发&pageSize=20");
  await user.click(await screen.findByRole("link", { name: "开发定义" }));
  await screen.findByText("员工定义详情");
  expect(screen.getByRole("link", { name: "开发工程师" }).getAttribute("aria-current")).toBe("page");
  await user.click(screen.getByRole("tab", { name: "已雇佣" }));
  await user.click(screen.getByRole("tab", { name: "员工市场" }));
  expect(screen.getByText("员工定义详情")).toBeTruthy();
  expect(screen.getByRole("link", { name: "开发工程师" }).getAttribute("aria-current")).toBe("page");
});
it("未分类包含没有角色标签的旧定义，我创建的仍展示真实作者的所有角色", async () => {
  const user = userEvent.setup(); setup("/w/ws/my-ai?section=market&role=uncategorized");
  await screen.findByRole("article", { name: "旧定义" });
  expect(screen.queryByRole("article", { name: "开发定义" })).toBeNull();
  await user.click(screen.getByRole("link", { name: "我的创建" }));
  await screen.findByRole("article", { name: "开发定义" });
  expect(screen.getAllByRole("article")).toHaveLength(3);
  expect(screen.getByLabelText("位置").textContent).not.toContain("role=");
  expect(screen.getByRole("heading", { level: 1, name: "我的创建" })).toBeTruthy();
});
it("完整分页识别已有雇佣，不能对后续页绑定重复展示雇佣", async () => {
  vi.mocked(colleagueApi.list).mockImplementation(async ({ page }) => page === 1 ? { items: Array.from({ length: 50 }, (_, index) => ({ ...worker, id: `other-${index}` })), total: 51, page: 1, size: 50 } : { items: [{ ...worker, templateId: "开发定义" }], total: 51, page: 2, size: 50 });
  setup("/w/ws/my-ai?section=market&role=developer");
  const open = await screen.findByRole("link", { name: "打开员工" });
  expect(open.getAttribute("href")).toContain("employee=worker");
  expect(screen.queryByRole("button", { name: "雇佣" })).toBeNull();
  expect(vi.mocked(colleagueApi.list).mock.calls.map(([input]) => input.page)).toEqual([1, 2]);
});
it("读取雇佣失败时保留定义并提供重试，不能把失败当作未雇佣", async () => {
  vi.mocked(colleagueApi.list).mockRejectedValueOnce(new Error("offline"));
  setup("/w/ws/my-ai?section=market&role=developer");
  await screen.findByText("暂时无法确认已雇佣状态，请重试后雇佣。");
  expect(screen.getByRole("article", { name: "开发定义" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "雇佣" })).toHaveProperty("disabled", true);
  await userEvent.click(screen.getByRole("button", { name: "重试" }));
  await waitFor(() => expect(screen.queryByText("暂时无法确认已雇佣状态，请重试后雇佣。")).toBeNull());
});

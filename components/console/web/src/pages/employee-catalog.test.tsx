// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { deleteMarketplaceAssetDraft, getCurrentIdentity, listMarketplaceAssets } from "../lib/http-api";
import { colleagueApi } from "../lib/colleague-api";
import { StaffNavigation } from "../components/my-ai-navigation";
import type { MarketplaceAsset } from "../lib/types";
import { EmployeeCatalog, type EmployeeCatalogView } from "./employee-catalog";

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
vi.mock("../lib/http-api", () => ({ getCurrentIdentity: vi.fn(), listMarketplaceAssets: vi.fn(), deleteMarketplaceAssetDraft: vi.fn() }));
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn(), hire: vi.fn() } }));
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
const content = { agentKind: "fusion_managed_role", schemaVersion: "v1", name: "审查员", description: "审查代码", version: "1.0.0", instructions: "核对证据", capabilityRefs: [] };
function asset(id: string, authorUserId: string, published: boolean): MarketplaceAsset {
  return { id, kind: "agent", name: id, displayName: id, scope: "workspace", status: "active", authorUserId, maintainerUserIds: ["viewer"], maintenanceWorkspaceId: "ws", revision: 1, tagRevision: 0, createdAt: "2026-10-01", updatedAt: "2026-10-01", draft: { content, revision: 1, updatedBy: authorUserId, updatedAt: "2026-10-01" }, latestVersion: published ? "1.0.0" : undefined, releases: published ? [{ id: `${id}-release`, assetId: id, version: "1.0.0", content, scope: "workspace", digest: "sha256:abc", notes: "", publishedBy: authorUserId, publishedAt: "2026-10-01" }] : [] };
}
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [], total: 0, page: 1, size: 50 });
  vi.mocked(deleteMarketplaceAssetDraft).mockResolvedValue(undefined);
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "viewer", displayName: "viewer", isAdmin: true });
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => scope === "workspace" ? [asset("mine-draft", "viewer", false), asset("external-published", "other", true), asset("mine-published", "viewer", true)] : []);
});
function TestNavigation() { const location = useLocation(); return <StaffNavigation ownerId="viewer" workspaceId="ws" search={location.search} />; }
function setup(view: EmployeeCatalogView, location = "/w/ws/my-ai?section=market", withNavigation = false) {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[location]}><Routes><Route path="/w/:workspaceId/my-ai" element={<>{withNavigation && <TestNavigation />}<EmployeeCatalog view={view} /></>} /></Routes></MemoryRouter></QueryClientProvider>);
}
it("我的创建只按真实作者筛选，管理员和维护者不获得他人创建", async () => {
  setup("creations", "/w/ws/my-ai?section=creations");
  expect(await screen.findByText("mine-draft")).toBeTruthy();
  expect(screen.getByText("mine-published")).toBeTruthy();
  expect(screen.queryByText("external-published")).toBeNull();
  expect(screen.getByRole("link", { name: "创建员工" }).getAttribute("href")).toContain("/my-ai/agents/new");
});
it("员工市场展示自己的草稿并允许创建", async () => {
  setup("market");
  expect(await screen.findByText("external-published")).toBeTruthy();
  expect(screen.getByText("mine-draft")).toBeTruthy();
  expect(screen.getByRole("link", { name: "external-published" }).getAttribute("href")).toContain("/my-ai/agents/");
  expect(screen.getByRole("link", { name: "创建员工" })).toBeTruthy();
});
it.each(["templateId", "shareAssetId"] as const)("市场定义通过 %s 关联已雇佣实例，避免重复雇佣", async association => {
  const hired = { id: "existing-employee", name: "已有员工", kind: "specialist" as const, responsibility: "审查", revision: 1, lifecycle: "active" as const, status: "ready" as const, reasons: [], avatarPreset: "diamond-blue", [association]: "mine-published" };
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [hired], total: 1, page: 1, size: 50 });
  setup("market");
  const row = (await screen.findByRole("link", { name: "mine-published" })).closest("article")!;
  const open = await within(row).findByRole("link", { name: "打开员工" });
  expect(open.getAttribute("href")).toContain("employee=existing-employee");
  expect(within(row).getByText("已雇佣", { exact: true })).toBeTruthy();
  expect(row.querySelector('[data-avatar-preset="diamond-blue"]')).toBeTruthy();
  expect(within(row).queryByRole("button", { name: "雇佣" })).toBeNull();
});

it("一个范围请求失败时明确显示失败，避免伪装成空列表", async () => {
  vi.mocked(listMarketplaceAssets).mockRejectedValue(new Error("offline"));
  setup("market");
  expect(await screen.findByText("员工目录暂不可用，请重试。")).toBeTruthy();
  expect(screen.queryByText("暂无符合条件的员工")).toBeNull();
});
it("市场头像来自当前保存内容", async () => {
  const source = asset("avatar-release", "other", true);
  source.draft!.content = { ...content, avatarPreset: "cloud-blue" };
  source.releases[0].content = { ...content, avatarPreset: "cloud-rose" };
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => scope === "workspace" ? [source] : []);
  setup("market");
  await screen.findByText("avatar-release");
  expect(document.querySelector('[data-avatar-preset="cloud-blue"]')).toBeTruthy();
  expect(document.querySelector('[data-avatar-preset="cloud-rose"]')).toBeNull();
});

it("部分来源失败保留成功员工，重试仅访问失败来源", async () => {
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => {
    if (scope === "public") throw new Error("offline");
    return scope === "workspace" ? [asset("available", "other", true)] : [];
  });
  setup("market");
  expect(await screen.findByText("available")).toBeTruthy();
  expect(screen.getByText("部分来源加载失败，已显示可用员工。")).toBeTruthy();
  vi.mocked(listMarketplaceAssets).mockClear();
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  fireEvent.click(screen.getByRole("button", { name: "重试" }));
  await waitFor(() => expect(listMarketplaceAssets).toHaveBeenCalledTimes(1));
  expect(vi.mocked(listMarketplaceAssets).mock.calls[0][0].scope).toBe("public");
  expect(screen.getByText("available")).toBeTruthy();
});

it("成功来源为空但另一个来源失败时不声称目录为空", async () => {
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => { if (scope === "public") throw new Error("offline"); return []; });
  setup("market");
  expect(await screen.findByText("员工目录暂不可用，请重试。")).toBeTruthy();
  expect(screen.queryByText("暂无符合条件的员工")).toBeNull();
  expect(screen.getByRole("button", { name: "重试" })).toBeTruthy();
});

it("URL 保留筛选上下文并隐藏他人草稿", async () => {
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => scope === "workspace" ? [asset("mine-draft", "viewer", false), asset("other-draft", "other", false), asset("other-published", "other", true)] : []);
  setup("market", "/w/ws/my-ai?section=market&scope=workspace&filter=mine&q=mine&pageSize=20");
  expect(await screen.findByText("mine-draft")).toBeTruthy();
  expect(screen.queryByText("other-draft")).toBeNull();
  expect(screen.queryByText("other-published")).toBeNull();
  expect(screen.getByRole("link", { name: "创建员工" }).getAttribute("href")).toContain("scope=workspace&filter=mine&q=mine&pageSize=20");
  expect(screen.getByRole("link", { name: "mine-draft" }).getAttribute("href")).toBe("/w/ws/my-ai/agents/mine-draft?from=market");
});
it("身份失败时我的创建显示错误，市场仍显示发布员工", async () => {
  vi.mocked(getCurrentIdentity).mockRejectedValue(new Error("offline"));
  setup("market", "/w/ws/my-ai?section=market&filter=mine");
  expect(await screen.findByText("员工目录暂不可用，请重试。")).toBeTruthy();
  expect(screen.getByRole("link", { name: "创建员工" })).toBeTruthy();
});

it.each([

  ["scope=workspace", ["workspace-owner", "workspace-other"]],
  ["scope=workspace&filter=mine", ["workspace-owner"]],
  ["filter=mine", ["workspace-owner", "public-owner"]],
])("可见范围与创建者独立筛选：%s", async (query, expected) => {
  const items: MarketplaceAsset[] = [
    asset("workspace-owner", "viewer", true),
    asset("workspace-other", "other", true),
    { ...asset("public-owner", "viewer", true), scope: "public" },
  ];
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => items.filter(item => item.scope === scope));
  setup("market", `/w/ws/my-ai?section=market&${query}`);
  await screen.findByText(expected[0]);
  for (const item of items) expect(Boolean(screen.queryByText(item.displayName))).toBe(expected.includes(item.displayName));
});

it("所有已保存员工对可见范围用户可用，目录不呈现版本或个人范围", async () => {
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => scope === "workspace" ? [asset("other-saved", "other", false)] : []);
  const user = userEvent.setup();
  setup("market");
  expect(await screen.findByText("other-saved")).toBeTruthy();
  expect(screen.queryByRole("columnheader", { name: "版本" })).toBeNull();
  await user.click(screen.getByRole("combobox", { name: "范围" }));
  expect(screen.queryByRole("option", { name: "个人" })).toBeNull();
  expect([...new Set(vi.mocked(listMarketplaceAssets).mock.calls.map(([input]) => input.scope))].sort()).toEqual(["public", "workspace"]);
});

function HistoryControls() { const location = useLocation(); const navigate = useNavigate(); return <><span data-testid="employee-location">{location.pathname}{location.search}</span><output data-testid="employee-state">{JSON.stringify(location.state)}</output><button onClick={() => navigate(-1)}>back</button></>; }
it.each([false, true])("名称或编辑入口保留列表返回状态且详情 URL 不携带筛选：%s", async editing => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "viewer", displayName: "viewer", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] });
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/ws/my-ai?section=market&scope=workspace&filter=mine&q=mine&pageSize=20"]}><Routes><Route path="/w/:workspaceId/my-ai" element={<EmployeeCatalog view="market" />} /><Route path="/w/:workspaceId/my-ai/agents/:assetId" element={<HistoryControls />} /></Routes></MemoryRouter></QueryClientProvider>);
  await screen.findByRole("link", { name: "mine-draft" });
  await user.click(screen.getByRole("link", { name: editing ? "编辑 mine-draft" : "mine-draft" }));
  expect(screen.getByTestId("employee-location").textContent).toBe(`/w/ws/my-ai/agents/mine-draft?${editing ? "edit=1&" : ""}from=market`);
  expect(JSON.parse(screen.getByTestId("employee-state").textContent!)).toEqual({ consoleListReturn: { pathname: "/w/ws/my-ai", search: "section=market&scope=workspace&filter=mine&q=mine&pageSize=20" } });
  await user.click(screen.getByText("back"));
  expect(await screen.findByRole("link", { name: "mine-draft" })).toBeTruthy();
});
it("search drafts apply with replace so back leaves the list instead of undoing each letter", async () => {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/previous", "/w/ws/my-ai?section=market"]}><HistoryControls /><Routes><Route path="/w/:workspaceId/my-ai" element={<EmployeeCatalog view="market" />} /><Route path="/previous" element={<span>previous page</span>} /></Routes></MemoryRouter></QueryClientProvider>);
  await screen.findAllByRole("article");
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "mine" } });
  expect(screen.getByTestId("employee-location").textContent).not.toContain("q=");
  await waitFor(() => expect(screen.getByTestId("employee-location").textContent).toContain("q=mine"));
  fireEvent.click(screen.getByText("back"));
  expect(screen.getByText("previous page")).toBeTruthy();
});

it("列表直接展示三个操作，工作区维护权限与发布条件独立判断，编辑保留筛选", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "viewer", displayName: "viewer", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_admin" }] });
  setup("market", "/w/ws/my-ai?section=market&scope=workspace&pageSize=20");
  const external = (await screen.findByText("external-published")).closest("article")!;
  await waitFor(() => expect(within(external).getByRole("button", { name: "雇佣" })).toHaveProperty("disabled", false));
  expect(within(external).getByRole("link", { name: "编辑 external-published" })).toBeTruthy();
  expect(within(external).getByRole("button", { name: "删除" })).toHaveProperty("disabled", false);
  const draft = screen.getByText("mine-draft").closest("article")!;
  expect(within(draft).getByRole("button", { name: "雇佣" })).toHaveProperty("disabled", true);
  const edit = within(draft).getByRole("link", { name: "编辑 mine-draft" });
  expect(edit.getAttribute("href")).toBe("/w/ws/my-ai/agents/mine-draft?edit=1&from=market");
  expect(screen.queryByRole("button", { name: /更多操作/ })).toBeNull();
});

it("从真实列表复制模板雇用后刷新真实侧栏，失败保留弹窗且取消不提交", async () => {
  const user = userEvent.setup();
  const hired = { id: "new-hire", name: "新雇佣员工", kind: "specialist" as const, responsibility: "审查", revision: 1, lifecycle: "active" as const, status: "ready" as const, reasons: [], templateId: "external-published" };
  vi.mocked(colleagueApi.hire).mockRejectedValueOnce(new Error("offline")).mockImplementationOnce(async () => { vi.mocked(colleagueApi.list).mockResolvedValue({ items: [hired], page: 1, size: 50, total: 1 }); return { employee: hired }; });
  setup("market", undefined, true);
  const row = (await screen.findByText("external-published")).closest("article")!;
  const trigger = within(row).getByRole("button", { name: "雇佣" });
  await user.click(trigger);
  await user.click(screen.getByRole("button", { name: "取消" }));
  expect(colleagueApi.hire).not.toHaveBeenCalled();
  await user.click(trigger);
  await user.click(screen.getByRole("button", { name: "确认雇用" }));
  await screen.findByRole("alert");
  expect(screen.getByRole("dialog")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "确认雇用" }));
  const openEmployee = await screen.findByRole("link", { name: "打开员工" });
  const [input] = vi.mocked(colleagueApi.hire).mock.calls[0];
  expect(input).toMatchObject({ ownerId: "viewer", workspaceId: "ws", templateId: "external-published" });
  expect(vi.mocked(colleagueApi.hire).mock.calls[1][0].idempotencyKey).toBe(input.idempotencyKey);
  await waitFor(() => expect(document.activeElement).toBe(openEmployee));
  await user.click(screen.getByRole("tab", { name: "已雇佣" }));
  await screen.findByRole("link", { name: /新雇佣员工/ });
});

it("身份读取失败时发布员工仍可查看，雇佣和维护操作均不可用", async () => {
  vi.mocked(getCurrentIdentity).mockRejectedValue(new Error("offline"));
  setup("market");
  const row = (await screen.findByRole("link", { name: "external-published" })).closest("article")!;
  for (const name of ["雇佣", "编辑", "删除"]) expect(within(row).getByRole("button", { name })).toHaveProperty("disabled", true);
});

it("只读工作区成员仍可雇佣，维护操作不可用", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "viewer", displayName: "viewer", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_viewer" }] });
  setup("market");
  const row = (await screen.findByRole("link", { name: "external-published" })).closest("article")!;
  await waitFor(() => expect(within(row).getByRole("button", { name: "雇佣" })).toHaveProperty("disabled", false));
  for (const name of ["编辑", "删除"]) expect(within(row).getByRole("button", { name })).toHaveProperty("disabled", true);
});

it.each([false, true])("直接删除当前定义（已有历史快照：%s）经过确认，失败仍保留列表", async published => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "viewer", displayName: "viewer", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] });
  const user = userEvent.setup();
  const source = asset("delete-me", "viewer", published);
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => scope === "workspace" ? [source] : []);
  const remove = vi.mocked(deleteMarketplaceAssetDraft);
  remove.mockRejectedValueOnce(new Error("offline"));
  remove.mockImplementationOnce(async () => { vi.mocked(listMarketplaceAssets).mockResolvedValue([]); });
  setup("market");
  await screen.findByText("delete-me");
  await user.click(screen.getByRole("button", { name: "删除" }));
  expect(remove).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  await screen.findByRole("alert");
  expect(screen.getByText("delete-me")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(screen.queryByRole("link", { name: "delete-me" })).toBeNull());
  expect(remove).toHaveBeenCalledWith({ assetId: "delete-me", scope: "workspace", expectedRevision: 1 });
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("link", { name: "创建员工" })));
});


it("同工作区 Member 可以编辑他人员工定义但不能删除", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "viewer", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] });
  setup("market");
  const row = (await screen.findByRole("link", { name: "external-published" })).closest("article")!;
  expect(await within(row).findByRole("link", { name: "编辑 external-published" })).toBeTruthy();
  expect(within(row).getByRole("button", { name: "删除" })).toHaveProperty("disabled", true);
  expect(deleteMarketplaceAssetDraft).not.toHaveBeenCalled();
});

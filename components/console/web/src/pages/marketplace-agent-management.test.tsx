import { colleagueApi } from "../lib/colleague-api";
// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getCurrentIdentity, getMarketplaceAsset, HTTPClientError, listAgentRuntimeCatalog, listCapabilities, listChatModels, listManagedRoleModels, saveMarketplaceAssetDraft } from "../lib/http-api";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { AgentAssetManagement } from "./agent-asset-management";
import { MarketplaceAgentDetailPage } from "./marketplace-agent-detail-page";

vi.mock("../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn(), definition: vi.fn(), save: vi.fn(),   hire: vi.fn(), get: vi.fn(),  } }));
const mockGetCurrentIdentity = vi.hoisted(() => vi.fn());
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", async (importOriginal) => ({ ...await importOriginal<typeof import("../lib/http-api")>(), getCurrentIdentity: mockGetCurrentIdentity, getMarketplaceAsset: vi.fn(), listAgentRuntimeCatalog: vi.fn(), listCapabilities: vi.fn(), listChatModels: vi.fn(), listManagedRoleModels: vi.fn(), saveMarketplaceAssetDraft: vi.fn() }));
vi.mock("../lib/agent-role-tags-api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/agent-role-tags-api")>();
  const defaults = [
    { id: "architect", label: "架构师", builtin: true, customized: false, sortOrder: 10, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "developer", label: "开发工程师", builtin: true, customized: false, sortOrder: 20, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "reviewer", label: "代码审查员", builtin: true, customized: false, sortOrder: 30, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
    { id: "tester", label: "测试工程师", builtin: true, customized: false, sortOrder: 40, revision: 1, updatedBy: "system", createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" },
  ];
  return { ...actual, useAgentRoleTags: () => ({ data: defaults, isSuccess: true, isLoading: false, isError: false, refetch: vi.fn() }) };
});

const owner: AuthIdentity = { userId: "owner", displayName: "Owner", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", workspaceName: "团队空间", role: "workspace_member" }] };
const content = { agentKind: "fusion_managed_role", schemaVersion: "v1", name: "Fusion 开发工程师", description: "实现功能并验证", version: "1.0.0", instructions: "先核对需求，再实现和验证。", roles: ["developer", "reviewer"], capabilityRefs: [] };
const original: MarketplaceAsset = { id: "agent", kind: "agent", name: "fusion-developer", displayName: "Fusion 开发工程师", scope: "workspace", maintenanceWorkspaceId: "ws", status: "active", authorUserId: "owner", maintainerUserIds: [], draft: { content, revision: 1, updatedBy: "owner", updatedAt: "2026-09-12T00:00:00Z" }, releases: [], revision: 1, tagRevision: 0, createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:00Z" };
let asset: MarketplaceAsset;

const originalMatchMedia = window.matchMedia;
beforeEach(() => {
  vi.resetAllMocks();
  // 静态表单仍渲染真实头像，按减少动态效果偏好关闭持续动画。
  vi.spyOn(window, "matchMedia").mockImplementation(query => ({ ...originalMatchMedia(query), matches: query === "(prefers-reduced-motion: reduce)" }));
  asset = structuredClone(original);
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [], page: 1, size: 100, total: 0 });
  vi.mocked(getCurrentIdentity).mockResolvedValue(owner);
  vi.mocked(getMarketplaceAsset).mockImplementation(async () => structuredClone(asset));
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue([]);
  vi.mocked(listChatModels).mockResolvedValue({ models: [] });
  vi.mocked(listManagedRoleModels).mockResolvedValue({ models: [] });
  vi.mocked(saveMarketplaceAssetDraft).mockImplementation(async input => {
    asset = { ...asset, scope: input.targetScope ?? input.scope, revision: asset.revision + 1, draft: { content: input.content, revision: asset.revision + 1, updatedBy: "owner", updatedAt: "2026-09-12T01:00:00Z" } };
    return structuredClone(asset);
  });
});
afterEach(() => { vi.restoreAllMocks(); cleanup(); vi.unstubAllGlobals(); localStorage.clear(); });

function LocationProbe() { const location = useLocation(); return <output data-testid="location">{location.pathname}{location.search}</output>; }
function setup(path = "/w/ws/my-ai/agents/agent") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><LocationProbe /><Routes><Route path="/w/:workspaceId/my-ai/agents/:assetId" element={<MarketplaceAgentDetailPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  return userEvent.setup();
}

it.each(["templateId", "shareAssetId"] as const)("定义详情接受 %s 关联的真实员工上下文", async association => {
  const employee = { id: "existing", name: "已有员工", kind: "specialist" as const, responsibility: "核对", revision: 1, lifecycle: "active" as const, status: "ready" as const, reasons: [], avatarPreset: "diamond-blue", canTrain: true, [association]: "agent" };
  vi.mocked(colleagueApi.get!).mockResolvedValue(employee);
  setup("/w/ws/my-ai/agents/agent?employee=existing");
  const link = await screen.findByRole("link", { name: "查看员工" });
  expect(link.getAttribute("href")).toContain("employee=existing");
  expect(screen.getByRole("heading", { level: 1 }).querySelector('[data-avatar-preset="diamond-blue"]')).toBeTruthy();
  await waitFor(() => expect(screen.queryByText("此员工的定义与当前页面不匹配，请返回员工工作页。" )).toBeNull());
  expect(screen.queryByRole("button", { name: "雇用为员工" })).toBeNull();
});

it("旧定义详情直接打开时沿用已雇只读员工头像", async () => {
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [{ ...thirdPartyPublished(), avatarPreset: "diamond-blue" }], page: 1, size: 100, total: 1 });
  setup();
  await waitFor(() => expect(screen.getByRole("heading", { level: 1 }).querySelector('[data-avatar-preset="diamond-blue"]')).toBeTruthy());
});

it("角色 Prompt 在只读配置工作面完整呈现，不改写源码也不保存", async () => {
  const instructions = "# 审查原则\n\n## 工作流程\n\n1. **核对范围**，阅读 `git diff`。\n2. 验证调用方。\n\n```text\nsrc/review.ts:42\n```";
  asset.draft!.content = { ...content, instructions };
  setup();
  expect(await screen.findByRole("tab", { name: /教它做事/ })).toBeTruthy();
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe(instructions);
  expect(screen.getByRole("tabpanel").textContent).toContain("做事方法 · Skills");
  expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  expect(asset.draft!.content).toEqual({ ...content, instructions });
  expect(saveMarketplaceAssetDraft).not.toHaveBeenCalled();
});






it("详情内编辑以资产 revision 做 CAS，保存后即可使用且不需要发布", async () => {
  const user = setup();
  expect(await screen.findByRole("tab", { name: /教它做事/ })).toBeTruthy();
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  expect(screen.getByTestId("location").textContent).toContain("?edit=1");
  const editor = screen.getByRole("dialog", { name: "编辑 Agent" });
  expect(screen.getByRole("dialog", { name: "编辑 Agent" })).toBeTruthy();
  const instructions = within(editor).getByLabelText("Prompt");
  await user.clear(instructions);
  await user.type(instructions, "先定位根因，再运行回归测试。");
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(screen.getByTestId("location").textContent).not.toContain("?edit=1"));
  expect(saveMarketplaceAssetDraft).toHaveBeenCalledWith({ assetId: "agent", scope: "workspace", targetScope: "workspace", workspaceId: "ws", expectedRevision: 1, content: { ...content, instructions: "先定位根因，再运行回归测试。" } });
  await waitFor(() => expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe("先定位根因，再运行回归测试。"));
  await user.click(screen.getByRole("button", { name: "更多 Fusion 开发工程师 操作" }));
  expect(screen.getByRole("menuitem", { name: "删除" })).toBeTruthy();
  expect(screen.queryByRole("menuitem", { name: "发布版本" })).toBeNull();
});

it("取消详情内编辑不写服务器，键盘可切换页签，再次打开读取原草稿", async () => {
  const user = setup();
  const trigger = await screen.findByRole("button", { name: "基本信息" });
  await user.click(trigger);
  const editor = screen.getByRole("dialog", { name: "编辑 Agent" });
  await user.type(within(editor).getByLabelText("Prompt"), "尚未保存");
  await user.click(within(editor).getByRole("tab", { name: "基本信息" }));
  await user.keyboard("{ArrowRight}");
  expect(within(editor).getByRole("tab", { name: "执行配置" }).getAttribute("aria-selected")).toBe("true");
  await user.click(within(editor).getAllByRole("button", { name: "取消" })[0]);
  expect(saveMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(screen.getByTestId("location").textContent).not.toContain("?edit=1");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "基本信息" })));
  await user.click(screen.getByRole("button", { name: "基本信息" }));
  expect((screen.getByLabelText("Prompt") as HTMLTextAreaElement).value).toBe(content.instructions);
});

it("CAS 保存失败保留输入；重试继续使用未改变的服务器 revision", async () => {
  vi.mocked(saveMarketplaceAssetDraft).mockRejectedValueOnce(new Error("revision_conflict"));
  const user = setup();
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  const instructions = screen.getByLabelText("Prompt") as HTMLTextAreaElement;
  await user.type(instructions, "保留我的输入");
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(instructions.value).toContain("保留我的输入");
  expect(screen.getByTestId("location").textContent).toContain("?edit=1");
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledTimes(2));
  expect(vi.mocked(saveMarketplaceAssetDraft).mock.calls.map(([input]) => input.expectedRevision)).toEqual([1, 1]);
});

it("保存请求未完成时不能重复提交或取消，失败仍保留编辑内容", async () => {
  let rejectSave!: (reason: Error) => void;
  vi.mocked(saveMarketplaceAssetDraft).mockReturnValue(new Promise((_, reject) => { rejectSave = reject; }));
  const user = setup();
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  await user.type(screen.getByLabelText("Prompt"), "待保存");
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect((screen.getByRole("button", { name: "正在保存…" }) as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "取消" }) as HTMLButtonElement).disabled).toBe(true);
  expect(saveMarketplaceAssetDraft).toHaveBeenCalledTimes(1);
  rejectSave(new Error("revision_conflict"));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect((screen.getByLabelText("Prompt") as HTMLTextAreaElement).value).toContain("待保存");
});

it("雇用入口绑定当前可用版本，详情不再提供临时会话入口", async () => {
  asset = { ...asset, latestVersion: "1.1.0", releases: [
    { id: "r1", assetId: "agent", version: "1.0.0", scope: "workspace", content: { ...content, instructions: "旧版说明" }, digest: "b".repeat(64), notes: "首版", publishedBy: "owner", publishedAt: "2026-09-11T00:00:00Z" },
    { id: "r2", assetId: "agent", version: "1.1.0", scope: "workspace", content: { ...content, instructions: "当前说明" }, digest: "a".repeat(64), notes: "新增说明", publishedBy: "owner", publishedAt: "2026-09-12T00:00:00Z" },
  ] };
  setup();
  expect(await screen.findByRole("button", { name: "雇用为员工" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "在 SkyBot 中协作" })).toBeNull();
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe(content.instructions);
  expect(screen.queryByRole("tab", { name: "版本历史" })).toBeNull();
  expect(screen.queryByText(/已发布 v/)).toBeNull();
});



it("修改友好名保存displayName而不改变定义协议name", async () => {
  asset.draft!.content = { ...content, name: "fusion-developer", displayName: "原名称" };
  const user = setup();
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  const name = screen.getByRole("textbox", { name: "托管角色名称" });
  await user.clear(name);
  await user.type(name, "新的友好名");
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ displayName: "新的友好名", content: { ...content, name: "fusion-developer", displayName: "新的友好名" } })));
});

it("编辑定义头像只保存资产草稿，不修改雇员实例", async () => {
  const user = setup();
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  await user.click(screen.getByRole("button", { name: "随机选择" }));
  const preset = screen.getByRole("button", { name: "随机选择" }).closest("fieldset")?.querySelector("[data-avatar-preset]")?.getAttribute("data-avatar-preset");
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ content: { ...content, avatarPreset: preset } })));
});

it("旧版本参数不再切换到历史定义，详情只呈现当前内容", async () => {
  setup("/w/ws/my-ai/agents/agent?version=missing");
  expect(await screen.findByText(content.instructions)).toBeTruthy();
  expect(screen.queryByText("此员工的指定定义快照不可用，请返回员工工作页检查当前配置。")).toBeNull();
  expect(screen.queryByRole("tab", { name: "版本历史" })).toBeNull();
});

it("历史 A2A 深链不再展示接口、编辑或协作入口", async () => {
  const card = { name: "远端审查 Agent", description: "审查代码", version: "1.0.0", supportedInterfaces: [{ url: "https://agent.example.com/a2a", protocolBinding: "JSONRPC", protocolVersion: "1.0" }], capabilities: { streaming: true }, defaultInputModes: ["text/plain"], defaultOutputModes: ["text/plain"], skills: [{ id: "review", name: "Review", description: "Review code", tags: ["code"] }] };
  asset = { ...asset, draft: { ...asset.draft!, content: card } };
  setup("/w/ws/my-ai/agents/agent?edit=1");
  expect(await screen.findByText("没有找到这个 Agent，可能已被移除或你没有访问权限。")).toBeTruthy();
  expect(screen.queryByRole("tab", { name: "接口" })).toBeNull();
  expect(screen.queryByRole("link", { name: "在 SkyBot 中协作" })).toBeNull();
  expect(screen.queryByRole("dialog", { name: "编辑 Agent" })).toBeNull();
});

it.each([404, 503])("详情 HTTP %s 区分资产缺失和服务故障", async (status) => {
  vi.mocked(getMarketplaceAsset).mockRejectedValue(new HTTPClientError(status, "marketplace.asset.not_found", "读取失败"));
  setup("/w/ws/my-ai/agents/agent?edit=1");
  expect(await screen.findByText(status === 404 ? "没有找到这个 Agent，可能已被移除或你没有访问权限。" : "Agent Hub 当前不可用，请稍后重试。")).toBeTruthy();
  expect(screen.queryByRole("dialog", { name: "编辑 Agent" })).toBeNull();
});



it("紧凑管理入口仅保留详情、详情内编辑和更多菜单；共享范围由显式操作选择", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter><AgentAssetManagement compact asset={asset} identity={owner} workspaceId="ws" onSaved={() => {}} /></MemoryRouter></QueryClientProvider>);
  const user = userEvent.setup();
  expect(screen.getByRole("link", { name: "查看 Fusion 开发工程师" }).getAttribute("href")).toBe("/w/ws/my-ai/agents/agent?from=creations");
  expect(screen.getByRole("link", { name: "编辑 Fusion 开发工程师" }).getAttribute("href")).toBe("/w/ws/my-ai/agents/agent?edit=1&from=creations");
  expect(screen.queryByRole("button", { name: "发布版本" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "更多 Fusion 开发工程师 操作" }));
  const menu = screen.getByRole("menu");
  expect(within(menu).getByRole("menuitem", { name: "删除" })).toBeTruthy();
  expect(within(menu).queryByRole("menuitem", { name: "发布版本" })).toBeNull();
  expect(within(menu).queryByRole("menuitem", { name: "共享到工作区" })).toBeNull();
});

it("SkyBot完整定义走本人root definition，复用详情页面且不请求普通资产", async () => {
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [{ id: "root-owner", kind: "root", name: "SkyBot", responsibility: "协调工作", revision: 1, lifecycle: "active", status: "ready", reasons: [] }], page: 1, size: 100, total: 1 });
  vi.mocked(colleagueApi.definition!).mockResolvedValue({ employeeId: "root-owner", displayName: "SkyBot", configuration: {responsibility: "统筹工作", instructions: "服务端返回的内置工作指令", capabilities: []} });
  setup("/w/ws/my-ai/agents/skybot?employee=root-owner");
  expect(await screen.findByText("服务端返回的内置工作指令")).toBeTruthy();
  expect(getMarketplaceAsset).not.toHaveBeenCalled();
  expect(colleagueApi.definition).toHaveBeenCalledWith({ ownerId: "owner", workspaceId: "ws", employeeId: "root-owner" }, expect.any(AbortSignal));
  expect(screen.queryByRole("button", { name: "发布员工定义" })).toBeNull();
  expect(screen.getByRole("link", { name: "返回员工平台" }).getAttribute("href")).toBe("/w/ws/my-ai?section=skybot");
});

it("SkyBot内置定义读取失败显示真实错误，不伪造指令或回退普通资产", async () => {
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [{ id: "root-owner", kind: "root", name: "SkyBot", responsibility: "协调工作", revision: 1, lifecycle: "active", status: "ready", reasons: [] }], page: 1, size: 100, total: 1 });
  vi.mocked(colleagueApi.definition!).mockRejectedValue(new Error("unsupported"));
  setup("/w/ws/my-ai/agents/skybot");
  expect(await screen.findByText("员工定义暂不可用")).toBeTruthy();
  expect(getMarketplaceAsset).not.toHaveBeenCalled();
});




function thirdPartyPublished() {
  asset = { ...asset, scope: "public", authorUserId: "other", latestVersion: "1.0.0", releases: [{ id: "fixed-release", assetId: "agent", version: "1.0.0", scope: "public", content, digest: "digest", notes: "first", publishedBy: "other", publishedAt: "2026-10-01" }] };
  return { id: "hired-worker", name: "原员工", kind: "specialist" as const, responsibility: "核对发布", revision: 7, lifecycle: "active" as const, status: "ready" as const, reasons: [], canTrain: false,  configuration: {responsibility: "检查发布", instructions: "检查发布", capabilities: []}, templateId: "agent" };
}





it("已雇上下文读取失败不会降级为市场雇用，明确提示返回工作面", async () => {
  thirdPartyPublished(); vi.mocked(colleagueApi.get).mockRejectedValue(new Error("forbidden"));
  setup("/w/ws/my-ai/agents/agent?version=1.0.0&employee=other-owner");
  expect(await screen.findByText("暂时无法读取此员工，请返回员工工作页重试。")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "雇用为员工" })).toBeNull();
  expect(screen.queryByRole("button", { name: "复制为我的创建" })).toBeNull();
});

it("没有已雇上下文的市场详情使用产品引导，不显示假复制按钮或接口术语", async () => {
  thirdPartyPublished(); setup();
  expect(await screen.findByText("雇用后可在员工工作页创建副本。")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "复制为我的创建" })).toBeNull();
  expect(screen.getByRole("button", { name: "雇用为员工" })).toBeTruthy();
  expect(colleagueApi.get).not.toHaveBeenCalled();
});


it.each(["creations", "market"] as const)("详情编辑与取消保留来源%s，不回到错误目录", async from => {
  const user = setup(`/w/ws/my-ai/agents/agent?from=${from}`);
  const backHref = from === "creations" ? "/w/ws/my-ai?section=market&filter=mine" : "/w/ws/my-ai?section=market";
  expect((await screen.findByRole("link", { name: "返回员工平台" })).getAttribute("href")).toBe(backHref);
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  expect(screen.getByTestId("location").textContent).toBe(`/w/ws/my-ai/agents/agent?edit=1&from=${from}`);
  await user.click(within(screen.getByRole("dialog", { name: "编辑 Agent" })).getAllByRole("button", { name: "取消" })[0]);
  expect(screen.getByTestId("location").textContent).toBe(`/w/ws/my-ai/agents/agent?from=${from}`);
  expect(screen.getByRole("link", { name: "返回员工平台" }).getAttribute("href")).toBe(backHref);
});

it("员工来源编辑保留employee返回上下文，草稿编辑不继承历史version", async () => {
  asset = { ...asset, latestVersion: "1.0.0", releases: [{ id: "fixed-release", assetId: "agent", version: "1.0.0", scope: "workspace", content, digest: "digest", notes: "first", publishedBy: "owner", publishedAt: "2026-10-01" }] };
  vi.mocked(colleagueApi.get).mockResolvedValue({ id: "worker", name: "员工", kind: "specialist", responsibility: "审查", revision: 1, lifecycle: "active", status: "ready", reasons: [], configuration: {responsibility: "检查发布", instructions: "检查发布", capabilities: []}, templateId: "agent" });
  const user = setup("/w/ws/my-ai/agents/agent?from=creations&employee=worker&version=1.0.0");
  expect((await screen.findByRole("link", { name: "返回员工平台" })).getAttribute("href")).toBe("/w/ws/my-ai?section=employees&employee=worker");
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  expect(screen.getByTestId("location").textContent).toBe("/w/ws/my-ai/agents/agent?edit=1&from=creations&employee=worker");
  await user.click(within(screen.getByRole("dialog", { name: "编辑 Agent" })).getAllByRole("button", { name: "取消" })[0]);
  expect(screen.getByTestId("location").textContent).toBe("/w/ws/my-ai/agents/agent?from=creations&employee=worker");
  expect(screen.getByRole("link", { name: "返回员工平台" }).getAttribute("href")).toBe("/w/ws/my-ai?section=employees&employee=worker");
});

it.each(["workspace", "public"] as const)("保存可见范围可从%s双向改变，内容立即呈现在详情", async currentScope => {
  asset.scope = currentScope;
  const targetScope = currentScope === "workspace" ? "public" : "workspace";
  const user = setup();
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  expect(screen.queryByLabelText("定义版本")).toBeNull();
  await user.click(screen.getByRole("combobox", { name: "可见范围" }));
  expect(screen.queryByRole("option", { name: "仅自己" })).toBeNull();
  await user.click(screen.getByRole("option", { name: targetScope === "public" ? "公开" : "当前工作区" }));
  const instructions = screen.getByLabelText("Prompt");
  await user.clear(instructions);
  await user.type(instructions, "保存即用的新指令");
  expect(screen.getAllByRole("button", { name: "保存" })).toHaveLength(1);
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ assetId: "agent", scope: currentScope, targetScope, workspaceId: "ws", expectedRevision: 1, content: { ...content, instructions: "保存即用的新指令" } })));
  expect(await screen.findByText("保存即用的新指令")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "发布员工定义" })).toBeNull();
  expect(screen.queryByRole("tab", { name: "版本历史" })).toBeNull();
});

it.each([
  ["owner", "other", "workspace_admin", false, false],
  ["owner", "source", "workspace_member", false, true],
  ["owner", "source", "workspace_admin", false, true],
  ["admin", "source", "workspace_admin", false, true],
  ["maintainer", "source", "workspace_member", false, true],
  ["reader", "source", "workspace_member", false, true],
  ["reader", "source", "workspace_viewer", false, false],
  ["owner", "source", "workspace_viewer", false, false],
  ["reader", "other", "workspace_member", false, false],
  ["platform-admin", "other", "workspace_viewer", true, true],
] as const)("公开资源维护按来源工作区、作者及平台身份授权：%s / %s / %s / platformAdmin=%s → %s", async (userId, workspaceId, role, isAdmin, allowed) => {
  asset = { ...asset, scope: "public", originWorkspaceId: "source", maintenanceWorkspaceId: "source", maintainerUserIds: ["maintainer"], latestVersion: "1.0.0", releases: [{ id: "public-release", assetId: asset.id, version: "1.0.0", scope: "public", content, digest: "digest", notes: "first", publishedBy: "owner", publishedAt: "2026-10-01" }] };
  vi.mocked(getCurrentIdentity).mockResolvedValue({ ...owner, userId, isAdmin, platformRole: isAdmin ? "admin" : "member", workspaceMemberships: [{ workspaceId, role }] });
  setup("/w/ws/my-ai/agents/agent?edit=1&from=creations");
  await screen.findByRole("heading", { name: "Fusion 开发工程师" });
  if (allowed) {
    expect(await screen.findByRole("region", { name: "编辑 Agent" })).toBeTruthy();
  } else {
    // 雇用按钮仅在身份加载完成后启用，避免在权限尚未解析时误判为拒绝。
    await waitFor(() => expect((screen.getByRole("button", { name: "雇用为员工" }) as HTMLButtonElement).disabled).toBe(false));
    expect(screen.queryByRole("dialog", { name: "编辑 Agent" })).toBeNull();
    expect(screen.queryByRole("button", { name: "基本信息" })).toBeNull();
    expect(screen.queryByRole("button", { name: "更多 Fusion 开发工程师 操作" })).toBeNull();
    expect(saveMarketplaceAssetDraft).not.toHaveBeenCalled();
  }
});

it("editing and canceling preserves legacy list filters through navigation state", async () => {
  const user = setup("/w/ws/my-ai/agents/agent?from=market&scope=workspace&filter=mine&q=Fusion&page=3&pageSize=20");
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  expect(screen.getByTestId("location").textContent).toBe("/w/ws/my-ai/agents/agent?edit=1&from=market&scope=workspace&filter=mine&q=Fusion&page=3&pageSize=20");
  const editor = screen.getByRole("dialog", { name: "编辑 Agent" });
  await user.click(within(editor).getAllByRole("button", { name: "取消" })[0]);
  expect(screen.getByRole("link", { name: "返回员工平台" }).getAttribute("href")).toBe("/w/ws/my-ai?section=market&scope=workspace&filter=mine&q=Fusion&page=3&pageSize=20");
});

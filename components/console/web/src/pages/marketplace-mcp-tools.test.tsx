// @vitest-environment jsdom
import { QueryClient, QueryClientProvider, focusManager } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { StrictMode } from "react";
import { Link, MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getCurrentIdentity, getMarketplaceAsset } from "../lib/http-api";
import { discoverMCPTools, getMCPAssetPolicy, MCPAssetError, saveMCPAssetPolicy } from "../lib/mcp-assets-api";
import type { MarketplaceAsset } from "../lib/types";
import { MarketplaceMCPAssetDetail } from "./marketplace-mcp-asset-detail";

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
vi.mock("../lib/http-api", async original => ({ ...await original<typeof import("../lib/http-api")>(), getCurrentIdentity: mockGetCurrentIdentity, getMarketplaceAsset: vi.fn() }));
vi.mock("../lib/mcp-assets-api", async original => ({ ...await original<typeof import("../lib/mcp-assets-api")>(), discoverMCPTools: vi.fn(), getMCPAssetPolicy: vi.fn(), saveMCPAssetPolicy: vi.fn() }));
const content = { description: "检索最新文档。", mcpServers: { context7: { type: "remote_mcp", url: "https://mcp.context7.com/mcp", auth: { type: "none" }, allowedTools: ["lookup", "repositories"] } } };
const asset: MarketplaceAsset = { id: "project-mcp", name: "context7", displayName: "context7", kind: "mcp", scope: "public", builtin: true, authorUserId: "system", status: "active", maintainerUserIds: [], revision: 1, tagRevision: 1, latestVersion: "1.0.0", releases: [{ id: "release", assetId: "project-mcp", scope: "public", version: "1.0.0", content, digest: "a", notes: "", publishedBy: "system", publishedAt: "now" }], createdAt: "now", updatedAt: "now" };
const tools = [
  { name: "lookup", description: "查找项目", inputSchema: { type: "object", properties: { limit: { type: "integer", minimum: 0, maximum: 20, default: 0 } } } },
  { name: "repositories", description: "项目仓库", inputSchema: { type: "object", properties: { projectId: { type: "string" } }, required: ["projectId"] } },
];
beforeEach(() => {
  vi.mocked(getMarketplaceAsset).mockResolvedValue(asset);
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "user", displayName: "User", isAdmin: false, workspaceMemberships: [] });
  vi.mocked(discoverMCPTools).mockResolvedValue({ tools, version: "1.0.0" });
  vi.mocked(getMCPAssetPolicy).mockResolvedValue({ assetId: "project-mcp", builtin: true, enabled: true, defaultPolicy: "", toolPolicies: {}, revision: 0 });
  vi.mocked(saveMCPAssetPolicy).mockImplementation(async input => ({ ...input, builtin: false, revision: input.expectedRevision + 1 }));
});
afterEach(() => { cleanup(); focusManager.setFocused(undefined); vi.clearAllMocks(); });
function queryClient() { return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } }); }
async function open(client = queryClient()) {
  render(<StrictMode><QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/marketplace/mcps/project-mcp"]}><Routes><Route path="/w/:workspaceId/marketplace/mcps/:capabilityId" element={<><Link to="/w/other-ws/marketplace/mcps/project-mcp">切换工作区</Link><MarketplaceMCPAssetDetail /></>} /></Routes></MemoryRouter></QueryClientProvider></StrictMode>);
  await screen.findByRole("heading", { name: "context7" });
  return userEvent.setup();
}
it("正式详情自动读取并展示参数概览，配置归页头且来源不重复", async () => {
  await open();
  const header = screen.getByRole("heading", { name: "context7" }).closest("header")!;
  expect(within(header).getByRole("link", { name: "配置连接" }).getAttribute("href")).toBe("/w/ws/connectors/mcp/project-mcp");
  expect(header.textContent?.match(/系统/g)).toHaveLength(1);
  expect(header.textContent).not.toContain("Fusion 官方内置");
  expect(await screen.findByRole("table", { name: "输入参数" })).toBeTruthy();
  expect(discoverMCPTools).toHaveBeenCalledTimes(1);
  expect(screen.getByText("minimum: 0")).toBeTruthy();
  expect(screen.getByRole("button", { name: "lookup" }).getAttribute("aria-pressed")).toBe("true");
  expect(discoverMCPTools).toHaveBeenCalledWith(expect.any(Function), { assetId: "project-mcp", workspaceId: "ws", version: "current", environmentId: "default" }, expect.any(String));
});
it("自动读取期间显示加载状态并禁用刷新，StrictMode 不重复请求", async () => {
  let finish!: (result: Awaited<ReturnType<typeof discoverMCPTools>>) => void;
  vi.mocked(discoverMCPTools).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  await open();
  const loading = screen.getByRole("button", { name: "正在发现工具…" });
  expect((loading as HTMLButtonElement).disabled).toBe(true);
  expect(loading.closest("section")?.getAttribute("aria-busy")).toBe("true");
  expect(discoverMCPTools).toHaveBeenCalledTimes(1);
  await act(async () => finish({ tools, version: "1.0.0" }));
  expect(await screen.findByRole("button", { name: "刷新工具" })).toBeTruthy();
  expect(discoverMCPTools).toHaveBeenCalledTimes(1);
});
it("切换工具重置定义页签，搜索无结果可恢复且选中语义一致", async () => {
  const user = await open();
  const first = await screen.findByRole("button", { name: "lookup" });
  const next = screen.getByRole("button", { name: "repositories" });
  await user.click(screen.getByRole("tab", { name: "完整定义" }));
  await user.click(next);
  expect(next.getAttribute("aria-pressed")).toBe("true");
  expect(first.getAttribute("aria-pressed")).toBe("false");
  expect(screen.getByRole("tab", { name: "结构化契约" }).getAttribute("aria-selected")).toBe("true");
  const search = screen.getByRole("textbox", { name: "搜索工具名称或说明" });
  await user.type(search, "unmatched");
  expect(screen.getByText("没有匹配的工具。")).toBeTruthy();
  await user.clear(search);
  expect(screen.getByRole("button", { name: "repositories" }).getAttribute("aria-pressed")).toBe("true");
});
it("刷新失败保留上次目录与选择，并明确显示结果已过期", async () => {
  const user = await open();
  await user.click(await screen.findByRole("button", { name: "repositories" }));
  vi.mocked(discoverMCPTools).mockRejectedValueOnce(new Error("offline"));
  await user.click(screen.getByRole("button", { name: "刷新工具" }));
  expect((await screen.findByRole("alert")).textContent).toContain("仍显示上次读取");
  expect(screen.getByRole("button", { name: "repositories" }).getAttribute("aria-pressed")).toBe("true");
  await user.click(screen.getByRole("button", { name: "刷新工具" }));
  await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  expect(discoverMCPTools).toHaveBeenCalledTimes(3);
});
it("首次失败不自动重试或在窗口聚焦时请求，允许手动重试并区分空目录", async () => {
  vi.mocked(discoverMCPTools).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ tools: [], version: "1.0.0" });
  const user = await open();
  await screen.findByRole("alert");
  expect(screen.queryByText(/尚未读取工具定义/)).toBeNull();
  expect(discoverMCPTools).toHaveBeenCalledTimes(1);
  await act(async () => { focusManager.setFocused(false); focusManager.setFocused(true); });
  expect(discoverMCPTools).toHaveBeenCalledTimes(1);
  await user.click(screen.getByRole("button", { name: "发现工具" }));
  expect(await screen.findByText("连接成功，服务未声明任何工具。")).toBeTruthy();
  expect(screen.queryByRole("textbox", { name: "搜索工具名称或说明" })).toBeNull();
  expect(discoverMCPTools).toHaveBeenCalledTimes(2);
});
it("切换工作区自动读取新范围，不复用旧工具定义", async () => {
  const user = await open();
  await screen.findByRole("button", { name: "lookup" });
  vi.mocked(discoverMCPTools).mockResolvedValueOnce({ tools: [{ ...tools[0], name: "other-workspace-tool" }], version: "1.0.0" });
  await user.click(screen.getByRole("link", { name: "切换工作区" }));
  await screen.findByRole("button", { name: "other-workspace-tool" });
  expect(screen.queryByRole("button", { name: "lookup" })).toBeNull();
  expect(discoverMCPTools).toHaveBeenLastCalledWith(expect.any(Function), { assetId: "project-mcp", workspaceId: "other-ws", version: "current", environmentId: "default" }, expect.any(String));
});
it.each([
  ["marketplace.mcp.upstream_http_error", { upstreamStatus: 401 }, "上游服务拒绝了凭据（HTTP 401）", "发现失败"],
  ["marketplace.mcp.upstream_http_error", { upstreamStatus: 403 }, "上游服务拒绝了访问权限（HTTP 403）", "发现失败"],
  ["marketplace.mcp.upstream_timeout", undefined, "连接上游服务超时", "发现失败"],
  ["marketplace.mcp.missing_parameters", { missingKeys: ["API_KEY"] }, "缺少连接参数：API_KEY", "待配置连接"],
] as const)("真实详情页展示 %s 的本地化原因与状态", async (code, details, message, title) => {
  const errorDetails = details && { ...details, ...("missingKeys" in details ? { missingKeys: [...details.missingKeys] } : {}) } as import("../lib/mcp-assets-api").MCPAssetErrorDetails;
  vi.mocked(discoverMCPTools).mockRejectedValueOnce(new MCPAssetError(code, message, errorDetails));
  await open();
  expect((await screen.findByRole("alert")).textContent).toContain(message);
  expect(await screen.findByText(title)).toBeTruthy();
  expect(screen.getAllByRole("link", { name: "配置连接" })).toHaveLength(2);
});
it("OAuth 缺少授权显示授权状态，手动重试恢复", async () => {
  vi.mocked(discoverMCPTools).mockRejectedValueOnce(new MCPAssetError("marketplace.mcp.authorization_required", "需要授权"));
  const user = await open();
  expect(await screen.findAllByText("需要授权")).toHaveLength(1);
  vi.mocked(discoverMCPTools).mockResolvedValueOnce({ tools, version: "1.0.0" });
  await user.click(screen.getByRole("button", { name: "发现工具" }));
  expect(await screen.findByRole("button", { name: "lookup" })).toBeTruthy();
});
it("OpenAPI 使用文档来源与读取文案且空结果不提示连接参数", async () => {
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...asset, builtin: false, releases: [{ ...asset.releases[0], content: { mcpServers: { weather: { type: "openapi", url: "", document: "openapi: 3.1.0" } } } }] });
  let finish!: (result: Awaited<ReturnType<typeof discoverMCPTools>>) => void;
  vi.mocked(discoverMCPTools).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  await open();
  expect(await screen.findAllByText("正在读取工具…")).toHaveLength(2);
  await act(async () => finish({ tools: [], version: "1.0.0" }));
  expect(await screen.findByText("此 OpenAPI 文档未声明可用工具。")).toBeTruthy();
  expect(screen.getByText(/来自 OpenAPI 文档/)).toBeTruthy();
  expect(screen.queryByText(/默认逻辑环境/)).toBeNull();
  expect(screen.queryByText(/待配置连接/)).toBeNull();
  expect(discoverMCPTools).toHaveBeenCalledTimes(1);
});
it("本地 MCP 保持运行时提示且不发送发现请求", async () => {
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...asset, builtin: false, releases: [{ ...asset.releases[0], content: { mcpServers: { local: { type: "local_mcp", command: "stdio", url: "" } } } }] });
  await open();
  expect(await screen.findByText(/工具在沙箱实际运行时获取/)).toBeTruthy();
  expect(discoverMCPTools).not.toHaveBeenCalled();
});
it("保存配置变化自动重新读取，不复用保存前的目录", async () => {
  const client = queryClient();
  await open(client);
  await screen.findByRole("button", { name: "lookup" });
  vi.mocked(discoverMCPTools).mockResolvedValueOnce({ tools: [{ ...tools[0], name: "v2-tool" }], version: "2.0.0" });
  await act(async () => { client.setQueryData(["marketplace-asset", asset.id], { ...asset, revision: 2, latestVersion: "2.0.0", releases: [...asset.releases, { ...asset.releases[0], id: "release-v2", version: "2.0.0" }] }); });
  await screen.findByRole("button", { name: "v2-tool" });
  expect(screen.queryByRole("button", { name: "lookup" })).toBeNull();
  expect(discoverMCPTools).toHaveBeenLastCalledWith(expect.any(Function), { assetId: "project-mcp", workspaceId: "ws", version: "current", environmentId: "default" }, expect.any(String));
});

it("工作台工具契约同时展示输入参数与结构化返回结构表格", async () => {
  vi.mocked(discoverMCPTools).mockResolvedValueOnce({
    tools: [{
      name: "search_docs",
      description: "检索文档",
      execution: { type: "openapi", method: "get", path: "/v1/docs" },
      inputSchema: { type: "object", required: ["q"], properties: { q: { type: "string", description: "关键词" } } },
      outputSchema: { type: "object", required: ["items"], properties: { items: { type: "array", description: "匹配结果列表" }, total: { type: "integer", description: "命中总数" } } },
    }],
    version: "1.0.0",
  });
  await open();
  expect(await screen.findByText("GET /v1/docs")).toBeTruthy();
  const inputTable = screen.getByRole("table", { name: "输入参数" });
  const outputTable = screen.getByRole("table", { name: "返回结构" });
  expect(within(inputTable).getByRole("row", { name: /q string 是 关键词/ })).toBeTruthy();
  expect(within(outputTable).getByRole("row", { name: /items array 是 匹配结果列表/ })).toBeTruthy();
  expect(within(outputTable).getByRole("row", { name: /total integer 否 命中总数/ })).toBeTruthy();
});

it("维护者可查看已禁用隐藏工具并修改默认与单工具策略保存", async () => {
  vi.mocked(getMarketplaceAsset).mockResolvedValue({
    ...asset,
    builtin: false,
    scope: "workspace",
    originWorkspaceId: "ws",
    maintenanceWorkspaceId: "ws",
    authorUserId: "owner",
  });
  vi.mocked(getCurrentIdentity).mockResolvedValue({
    userId: "owner",
    displayName: "Owner",
    isAdmin: false,
    workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }],
  });
  vi.mocked(discoverMCPTools).mockResolvedValue({ tools: [tools[0]], version: "1.0.0" });
  vi.mocked(getMCPAssetPolicy).mockResolvedValue({
    assetId: "project-mcp",
    builtin: false,
    enabled: true,
    defaultPolicy: "ask",
    toolPolicies: { hidden_drop: "deny" },
    revision: 2,
  });

  const user = await open();
  expect(await screen.findByRole("switch", { name: "向消费入口开放此 MCP" })).toBeTruthy();
  // 被设为 deny 未在发现列表返回的工具依然显示，支持恢复。
  const hiddenBtn = await screen.findByRole("button", { name: "hidden_drop" });
  expect(hiddenBtn).toBeTruthy();

  await user.click(hiddenBtn);
  const toolSelect = screen.getByRole("combobox", { name: "hidden_drop 工具策略" });
  await user.click(toolSelect);
  await user.click(await screen.findByRole("option", { name: "允许自动执行" }));

  const defaultSelect = screen.getByRole("combobox", { name: "默认工具策略" });
  await user.click(defaultSelect);
  await user.click(await screen.findByRole("option", { name: "允许自动执行" }));

  await user.click(screen.getByRole("button", { name: "保存策略" }));
  await waitFor(() =>
    expect(saveMCPAssetPolicy).toHaveBeenCalledWith({
      assetId: "project-mcp",
      enabled: true,
      defaultPolicy: "allow",
      toolPolicies: { hidden_drop: "allow" },
      expectedRevision: 2,
    }),
  );
});

it("普通成员只读查看策略标签且不渲染编辑控件", async () => {
  vi.mocked(getMCPAssetPolicy).mockResolvedValue({
    assetId: "project-mcp",
    builtin: true,
    enabled: true,
    defaultPolicy: "ask",
    toolPolicies: { lookup: "allow", repositories: "deny" },
    revision: 1,
  });
  await open();
  expect(await screen.findByText("默认：审批")).toBeTruthy();
  expect(screen.getAllByText("允许")).toHaveLength(2);
  expect(screen.getByText("禁用")).toBeTruthy();
  expect(screen.queryByRole("combobox", { name: "默认工具策略" })).toBeNull();
  expect(screen.queryByRole("button", { name: "保存策略" })).toBeNull();
});

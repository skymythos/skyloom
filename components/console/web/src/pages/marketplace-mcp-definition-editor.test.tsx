// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { getCurrentIdentity, getMarketplaceAsset, saveMarketplaceAssetDraft } from "../lib/http-api";
import type { MCPConnection } from "../lib/mcp-assets-api";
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
vi.mock("../lib/http-api", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity, getMarketplaceAsset: vi.fn(), saveMarketplaceAssetDraft: vi.fn(),
}));
afterEach(() => { cleanup(); vi.clearAllMocks(); });

const local: MCPConnection = { type: "local_mcp", url: "", command: "npx", args: ["-y", "package@1.0.0", "/workspace/docs"], env: { TOKEN: "{{artifact.TOKEN}}", TENANT: "{{artifact.TENANT}}" } };
const remote: MCPConnection = { type: "remote_mcp", url: "https://api.example.test/mcp", auth: { type: "header" }, headers: { Authorization: "Bearer {{artifact.API_KEY}}" }, transport: "sse" };

async function renderDetail(source: MCPConnection, userId = "owner", heading = "Docs") {
  const content = { description: "Original description", mcpServers: { docs: source } };
  const asset: MarketplaceAsset = { id: "mcp-docs", kind: "mcp", name: "docs", displayName: "Docs", scope: "workspace", originWorkspaceId: "source-ws", maintenanceWorkspaceId: "source-ws", status: "active", authorUserId: "owner", maintainerUserIds: [], draft: { content, revision: 7, updatedBy: "owner", updatedAt: "now" }, releases: [], revision: 7, tagRevision: 0, createdAt: "now", updatedAt: "now" };
  vi.mocked(getMarketplaceAsset).mockResolvedValue(asset);
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId, displayName: userId, isAdmin: false, workspaceMemberships: [{ workspaceId: "source-ws", role: "workspace_member" }] });
  vi.mocked(saveMarketplaceAssetDraft).mockImplementation(async input => ({ ...asset, revision: 8, draft: { ...asset.draft!, content: input.content, revision: 8 } }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/marketplace/mcps/mcp-docs?edit=1"]}><Routes><Route path="/w/:workspaceId/marketplace/mcps/:capabilityId" element={<MarketplaceMCPAssetDetail />} /></Routes></MemoryRouter></QueryClientProvider>);
  await screen.findByRole("heading", { name: heading });
  expect(screen.getByRole("tab", { name: "服务连接与鉴权定义" }).getAttribute("aria-selected")).toBe("true");
  expect(getMarketplaceAsset).toHaveBeenCalledWith("mcp-docs");
  return Object.assign(userEvent.setup(), { client });
}

it("编辑态与详情共用 3-Tab 工作台，唯一放弃更改和保存位于表单末尾，右栏展示凭据入口与 JSON", async () => {
  await renderDetail(local);
  const form = screen.getByRole("textbox", { name: "用途说明" }).closest("form")!;
  expect(form.closest('[data-slot="page-frame"]')?.getAttribute("data-variant")).toBe("workbench");
  expect(form.querySelector("fieldset")?.className).not.toMatch(/max-w-/);
  expect(screen.getAllByRole("button", { name: "保存" })).toHaveLength(1);
  expect(screen.getAllByRole("button", { name: "放弃更改" })).toHaveLength(1);
  expect(within(form.lastElementChild as HTMLElement).getByRole("button", { name: "保存" })).toBeTruthy();
  expect(within(form.lastElementChild as HTMLElement).getByRole("button", { name: "放弃更改" })).toBeTruthy();
  expect(screen.getByText("所需环境变量与凭据入口")).toBeTruthy();
  expect(screen.getByRole("link", { name: "配置个人环境" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: /^编辑/ })).toBeNull();
  expect(screen.queryByRole("button", { name: /^更多/ })).toBeNull();
});

it("放弃更改丢弃编辑草稿且不保存，返回工具默认页签", async () => {
  const user = await renderDetail(local);
  fireEvent.change(screen.getByRole("textbox", { name: "用途说明" }), { target: { value: "Unsaved draft" } });
  await user.click(screen.getByRole("button", { name: "放弃更改" }));
  expect(saveMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(screen.getByRole("tab", { name: "工具" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByText("Original description")).toBeTruthy();
  expect(screen.getByRole("heading", { name: "Docs" }).closest('[data-slot="page-frame"]')?.getAttribute("data-variant")).toBe("workbench");
});

it("本地定义编辑不展示Header且保存完整command、args、env，不附加空headers", async () => {
  const user = await renderDetail(local);
  expect(screen.queryByRole("button", { name: "添加 Header" })).toBeNull();
  expect(screen.queryByRole("textbox", { name: "Header 名" })).toBeNull();
  expect((screen.getByLabelText("命令") as HTMLInputElement).value).toBe("npx");
  expect((screen.getByLabelText("启动参数（每行一个）") as HTMLTextAreaElement).value).toBe(local.args!.join("\n"));
  fireEvent.change(screen.getByRole("textbox", { name: "用途说明" }), { target: { value: "Updated description" } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
  expect(saveMarketplaceAssetDraft).toHaveBeenCalledWith({ assetId: "mcp-docs", scope: "workspace", targetScope: "workspace", workspaceId: "source-ws", expectedRevision: 7, content: { description: "Updated description", mcpServers: { docs: local } } });
  expect(vi.mocked(saveMarketplaceAssetDraft).mock.calls[0][0].content).not.toHaveProperty("mcpServers.docs.headers");
});

it("本地编辑的环境变量引用修改传到真实草稿保存边界", async () => {
  const user = await renderDetail(local);
  fireEvent.change(screen.getByLabelText("环境变量 1 Value"), { target: { value: "{{artifact.NEXT_TOKEN}}" } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
  expect(vi.mocked(saveMarketplaceAssetDraft).mock.calls[0][0].content).toEqual({ description: "Original description", mcpServers: { docs: { ...local, env: { TENANT: "{{artifact.TENANT}}" }, parameterBindings: { env: { TOKEN: { kind: "literal", value: "{{artifact.NEXT_TOKEN}}" } } } } } });
});

it("远程Header编辑继续保存完整参数模板与传输协议", async () => {
  const user = await renderDetail(remote);
  expect((screen.getByLabelText("Headers（请求头） 1 Value") as HTMLInputElement).value).toBe("Bearer {{artifact.API_KEY}}");
  fireEvent.change(screen.getByLabelText("Headers（请求头） 1 Value"), { target: { value: "Bearer {{artifact.NEXT_API_KEY}}" } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
  expect(vi.mocked(saveMarketplaceAssetDraft).mock.calls[0][0].content).toEqual({ description: "Original description", mcpServers: { docs: { ...remote, headers: undefined, parameterBindings: { headers: { Authorization: { kind: "literal", value: "Bearer {{artifact.NEXT_API_KEY}}" } } } } } });
});

it("Query 定义编辑保留旧引用，明确选择环境变量后写入当前MCP命名空间", async () => {
  const source: MCPConnection = { type: "remote_mcp", url: "https://api.example.test/mcp", auth: { type: "query" }, query: { access_key: "{{artifact.API_KEY}}" } };
  const user = await renderDetail(source);
  const legacyValue = screen.getByLabelText("Query（URL 参数） 1 Value") as HTMLInputElement;
  expect(legacyValue.value).toBe("{{artifact.API_KEY}}");
  expect(legacyValue.placeholder).toBe("");
  await user.click(screen.getByRole("combobox", { name: "Query（URL 参数） 1 取值方式" }));
  await user.click(screen.getByRole("option", { name: "按环境各自配置" }));
  fireEvent.change(screen.getByLabelText("Query（URL 参数） 1 变量名"), { target: { value: "NEXT_KEY" } });
  expect(screen.getByText("env.DOCS_")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
  expect(vi.mocked(saveMarketplaceAssetDraft).mock.calls[0][0].content).toEqual({ description: "Original description", mcpServers: { docs: { type: "remote_mcp", url: source.url, auth: source.auth, parameterBindings: { query: { access_key: { kind: "envRef", key: "DOCS_NEXT_KEY" } } } } } });
});
it("远程Header来源切换为本地后清除旧Header且不会阻断本地保存", async () => {
  const user = await renderDetail(remote);
  await user.click(screen.getByRole("tab", { name: "本地 MCP" }));
  expect(screen.queryByLabelText("Header 模板值")).toBeNull();
  fireEvent.change(screen.getByLabelText("启动参数（每行一个）"), { target: { value: "-y\npackage@1.0.0" } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
  expect(vi.mocked(saveMarketplaceAssetDraft).mock.calls[0][0].content).toEqual({ description: "Original description", mcpServers: { docs: { type: "local_mcp", url: "", command: "npx", args: ["-y", "package@1.0.0"], env: {} } } });
});

it("同来源工作区的其他普通成员可通过编辑深链保存但不能删除 MCP 定义", async () => {
  await renderDetail(local, "member", "Docs");
  expect(screen.getByRole("tab", { name: "服务连接与鉴权定义" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.queryByRole("button", { name: /^更多/ })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: "删除" })).toBeNull();
  expect(screen.getByLabelText("命令")).toBeTruthy();
  await userEvent.setup().click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ assetId: "mcp-docs", workspaceId: "source-ws" })));
});

it("内置 MCP 忽略编辑深链并把原始定义位置显示为平台管理", async () => {
  const content = { description: "Context7 docs", mcpServers: { context7: { type: "remote_mcp", url: "https://mcp.context7.com/mcp", auth: { type: "none" }, allowedTools: ["query-docs"] } } };
  const builtin: MarketplaceAsset = { id: "platform-mcp", kind: "mcp", name: "context7", displayName: "context7", scope: "public", status: "active", authorUserId: "system", builtin: true, maintainerUserIds: [], draft: { content, revision: 1, updatedBy: "system", updatedAt: "now" }, releases: [], revision: 1, tagRevision: 0, createdAt: "now", updatedAt: "now" };
  vi.mocked(getMarketplaceAsset).mockResolvedValue(builtin);
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "user", displayName: "User", isAdmin: false, workspaceMemberships: [] });
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/ws/marketplace/mcps/platform-mcp?edit=1"]}><Routes><Route path="/w/:workspaceId/marketplace/mcps/:capabilityId" element={<MarketplaceMCPAssetDetail />} /></Routes></MemoryRouter></QueryClientProvider>);
  expect(await screen.findByRole("heading", { name: "context7" })).toBeTruthy();
  expect(screen.getByRole("tab", { name: "工具" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.queryByRole("link", { name: /^编辑/ })).toBeNull();
  await userEvent.setup().click(screen.getByRole("tab", { name: "服务连接与鉴权定义" }));
  expect(await screen.findByText("系统")).toBeTruthy();
  expect(screen.queryByText("Fusion 官方内置")).toBeNull();
  expect(screen.queryByText(/"builtin_mcp"/)).toBeNull();
});

it("OpenAPI 内联文档支持在右栏切换查看原始定义 JSON 与 OpenAPI 文档正文", async () => {
  const openapiDoc = JSON.stringify({ openapi: "3.1.0", info: { title: "Weather API" }, paths: { "/forecast": {} } });
  const user = await renderDetail({ type: "openapi", url: "https://api.example.test", document: openapiDoc, auth: { type: "none" } });
  const previewTabs = screen.getByRole("tablist", { name: "定义预览模式" });
  expect(within(previewTabs).getByRole("tab", { name: "原始定义 JSON" })).toBeTruthy();
  await user.click(within(previewTabs).getByRole("tab", { name: "OpenAPI 文档正文" }));
  const previewAside = previewTabs.closest("aside")!;
  expect(within(previewAside).getByText(/"Weather API"/)).toBeTruthy();
});


it("保存定义联动环境与能力查询，不重建个人环境身份或使冻结运行失效", async () => {
  const user = await renderDetail(remote);
  const queries = [
    ["environment-config", "variables", "personal-owner", "owner"],
    ["environment-config", "template", "mcp", "mcp-docs"],
    ["fusion-agents", "source-ws", "capabilities"],
    ["fusion-agents", "source-ws", "environments"],
    ["connector-mcp-catalog", "source-ws", "owner"],
    ["mcp-oauth-status", "source-ws", "mcp-docs", "current", "default", "owner"],
    ["mcp-tool-catalog", "scope", "owner", "source-ws", "mcp-docs", "current", "default"],
    ["environment-config", "personal", "owner"],
    ["fusion-agents", "source-ws", "revision", "frozen"],
  ];
  queries.forEach(queryKey => user.client.setQueryData(queryKey, []));
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
  await waitFor(() => expect(user.client.getQueryState(queries[0])?.isInvalidated).toBe(true));
  queries.slice(0, 7).forEach(queryKey => expect(user.client.getQueryState(queryKey)?.isInvalidated).toBe(true));
  queries.slice(7).forEach(queryKey => expect(user.client.getQueryState(queryKey)?.isInvalidated).toBe(false));
});

it("OAuth公共回读只显示已配置，编辑其它字段默认keep且不提交mask", async () => {
  const user = await renderDetail({ type: "remote_mcp", url: "https://api.example.test/mcp", auth: { type: "oauth", oauth: { clientId: "existing-client", clientSecretConfigured: true, scopes: ["read"] } } });
  expect((screen.getByLabelText("OAuth Client Secret（可选）") as HTMLInputElement).value).toBe("");
  expect(screen.getByText("已配置，留空保留原 Client Secret；填写新值将替换。")).toBeTruthy();
  fireEvent.change(screen.getByRole("textbox", { name: "用途说明" }), { target: { value: "Updated OAuth" } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
  const oauth = (vi.mocked(saveMarketplaceAssetDraft).mock.calls[0][0].content as { mcpServers: Record<string, MCPConnection> }).mcpServers.docs.auth!.oauth!;
  expect(oauth).toEqual({ clientId: "existing-client", scopes: ["read"], clientSecretAction: "keep" });
  expect(oauth).not.toHaveProperty("clientSecret");
  expect(oauth).not.toHaveProperty("clientSecretConfigured");
});
it("OAuth替换提交新secret与replace动作，清除提交clear且允许DCR", async () => {
  const user = await renderDetail({ type: "remote_mcp", url: "https://api.example.test/mcp", auth: { type: "oauth", oauth: { clientId: "existing-client", clientSecretConfigured: true } } });
  await user.type(screen.getByLabelText("OAuth Client Secret（可选）"), "fixture-replacement");
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
  expect((vi.mocked(saveMarketplaceAssetDraft).mock.calls[0][0].content as { mcpServers: Record<string, MCPConnection> }).mcpServers.docs.auth!.oauth).toEqual({ clientId: "existing-client", clientSecret: "fixture-replacement", clientSecretAction: "replace" });
  cleanup(); vi.clearAllMocks();
  const next = await renderDetail({ type: "remote_mcp", url: "https://api.example.test/mcp", auth: { type: "oauth", oauth: { clientId: "existing-client", clientSecretConfigured: true } } });
  await next.click(screen.getByRole("button", { name: "清除已有 Client Secret" }));
  fireEvent.change(screen.getByLabelText("OAuth Client ID（可选）"), { target: { value: "" } });
  await next.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
  expect((vi.mocked(saveMarketplaceAssetDraft).mock.calls[0][0].content as { mcpServers: Record<string, MCPConnection> }).mcpServers.docs.auth!.oauth).toEqual({ clientId: "", clientSecretAction: "clear" });
});
it("OAuth改ClientID不能沿用旧secret，明确清除后方可保存", async () => {
  const user = await renderDetail({ type: "remote_mcp", url: "https://api.example.test/mcp", auth: { type: "oauth", oauth: { clientId: "old-client", clientSecretConfigured: true } } });
  fireEvent.change(screen.getByLabelText("OAuth Client ID（可选）"), { target: { value: "new-client" } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByRole("alert")).toHaveProperty("textContent", "Client ID 已修改，请填写新的 Client Secret 或明确清除已有配置。");
  expect(saveMarketplaceAssetDraft).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "清除已有 Client Secret" }));
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
});

it("OAuth新输入artifact外观仍为replace，不能降级旧引用绕过密钥校验", async () => {
  const user = await renderDetail({ type: "remote_mcp", url: "https://api.example.test/mcp", auth: { type: "oauth", oauth: { clientId: "old-client", clientSecret: "{{artifact.OLD_SECRET}}" } } });
  fireEvent.change(screen.getByLabelText("OAuth Client Secret（可选）"), { target: { value: "{{artifact.NEW_SECRET}}" } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByRole("alert")).toHaveProperty("textContent", "OAuth Client Secret 请填写客户端实际密钥，不能使用旧凭据引用。");
  expect(saveMarketplaceAssetDraft).not.toHaveBeenCalled();
});

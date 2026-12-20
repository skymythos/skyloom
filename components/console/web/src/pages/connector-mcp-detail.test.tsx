// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
import { translate } from "../lib/i18n";
import { MemoryRouter } from "react-router-dom";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConnectorDraftProvider } from "./connector-drafts";
import { ConnectorOAuthProvider } from "./connector-oauth";
import { MCPConnectorDetail, type MCPConnectorDetailProps } from "./connector-mcp-detail";
import { getMarketplaceAsset } from "../lib/http-api";
import { getArtifactEnvironmentTemplate, getPersonalLogicalEnvironment, listEnvironmentVariables, listArtifactEnvironmentValues, listLogicalEnvironments, saveArtifactEnvironmentValue } from "../lib/environment-config-api";
import { beginMCPOAuth, getMCPConnectionStatus, getMCPToolCatalog, revokeMCPOAuth, saveMCPToolPolicy } from "../lib/mcp-assets-api";
import type { MarketplaceAsset, Capability } from "../lib/types";

vi.mock("../lib/http-api", () => ({ getMarketplaceAsset: vi.fn() }));
vi.mock("../lib/environment-config-api", () => ({ getArtifactEnvironmentTemplate: vi.fn(), getPersonalLogicalEnvironment: vi.fn(), listEnvironmentVariables: vi.fn(), listArtifactEnvironmentValues: vi.fn(), listLogicalEnvironments: vi.fn(), saveArtifactEnvironmentValue: vi.fn() }));
vi.mock("../lib/mcp-assets-api", async importOriginal => ({ ...(await importOriginal<typeof import("../lib/mcp-assets-api")>()), beginMCPOAuth: vi.fn(), getMCPConnectionStatus: vi.fn(), getMCPToolCatalog: vi.fn(), revokeMCPOAuth: vi.fn(), saveMCPToolPolicy: vi.fn() }));

const release = (version: string) => ({ version, content: { mcpServers: { demo: { url: "https://example.test", headers: { Authorization: "Bearer {{artifact.TOKEN}}" }, auth: { type: "header" } } } } });
const asset = { id: "asset-1", kind: "mcp", status: "active", latestVersion: "2.0.0", releases: [release("1.0.0"), release("2.0.0")] } as MarketplaceAsset;
const entry: MCPConnectorDetailProps["entry"] = { id: "mcp:asset-1", kind: "mcp", name: "Demo", description: "", status: "ready", asset };
const base: MCPConnectorDetailProps = { entry, workspaceId: "w1", userId: "u1", workspaceName: "Workspace" };
const otherProps: MCPConnectorDetailProps = { ...base, entry: { ...entry, id: "mcp:asset-2", asset: { ...asset, id: "asset-2" } } };
function mount(props = base) {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  const view = (next: MCPConnectorDetailProps) => <MemoryRouter><QueryClientProvider client={client}><ConnectorOAuthProvider><ConnectorDraftProvider scope="u1:w1"><MCPConnectorDetail {...next} /></ConnectorDraftProvider></ConnectorOAuthProvider></QueryClientProvider></MemoryRouter>;
  const rendered = render(view(props));
  return { ...rendered, client, notify, rerenderProps: (next: MCPConnectorDetailProps) => rendered.rerender(view(next)) };
}
function deferred<T>() { let resolve!: (value: T) => void; let reject!: (error: Error) => void; const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; }); return { promise, resolve, reject }; }
beforeEach(() => {
  HTMLElement.prototype.hasPointerCapture = vi.fn(() => false);
  HTMLElement.prototype.setPointerCapture = vi.fn();
  HTMLElement.prototype.scrollIntoView = vi.fn();
  vi.mocked(getMarketplaceAsset).mockResolvedValue(asset);
  vi.mocked(getPersonalLogicalEnvironment).mockResolvedValue({ id: "personal-u1", name: "个人默认环境", scope: "personal", ownerUserId: "u1", revision: 1, createdAt: "now", updatedAt: "now" });
  vi.mocked(listEnvironmentVariables).mockResolvedValue([]);
  vi.mocked(listLogicalEnvironments).mockRejectedValue(new Error("unavailable environments"));
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: false, revision: 0 }]);
  vi.mocked(getMCPConnectionStatus).mockResolvedValue({ connectionId: "c", authStatus: "not_required" });
  vi.mocked(getMCPToolCatalog).mockResolvedValue({ connectionId: "c", authStatus: "not_required", allowedTools: null, tools: [] });
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

it("Query 认证在个人连接页保存与轮换密钥，配置后解锁工具且无须 OAuth", async () => {
  const content = { mcpServers: { weather: { type: "openapi", url: "https://weather.example.test", auth: { type: "query" }, query: { access_key: "{{artifact.WEATHER_KEY}}" } } } };
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...asset, releases: [{ version: "2.0.0", content }] } as MarketplaceAsset);
  let configured = false;
  vi.mocked(listArtifactEnvironmentValues).mockImplementation(async () => [{ key: "WEATHER_KEY", configured, revision: configured ? 2 : 0 }]);
  vi.mocked(saveArtifactEnvironmentValue).mockImplementation(async () => { configured = true; return { key: "WEATHER_KEY", configured: true, revision: 2 }; });
  mount(); const user = userEvent.setup();
  const input = await screen.findByLabelText<HTMLInputElement>("access_key");
  await waitFor(() => expect(input.disabled).toBe(false));
  expect(input.type).toBe("password"); expect(getMCPToolCatalog).not.toHaveBeenCalled();
  await user.type(input, "private+key");
  await user.click(within(input.parentElement!).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(getMCPToolCatalog).toHaveBeenCalled());
  expect(input.value).toBe("");
  expect(saveArtifactEnvironmentValue).toHaveBeenCalledWith(expect.objectContaining({ key: "WEATHER_KEY", value: "private+key", artifactVersion: "current" }));
  expect(getMCPConnectionStatus).not.toHaveBeenCalled(); expect(beginMCPOAuth).not.toHaveBeenCalled();
});
it("预注册 OAuth App 的 Client ID 与 Secret 均可在真实详情中保存并解锁授权", async () => {
  const content = { mcpServers: { github: { url: "https://api.githubcopilot.com/mcp/readonly", auth: { type: "oauth", oauth: { clientId: "{{artifact.CLIENT_ID}}", clientSecret: "{{artifact.CLIENT_SECRET}}" } } } } };
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...asset, releases: [{ version: "1.0.0", content }] } as MarketplaceAsset);
  const values = ["CLIENT_ID", "CLIENT_SECRET"].map(key => ({ key, configured: false, revision: 0 }));
  vi.mocked(listArtifactEnvironmentValues).mockImplementation(async () => [...values]);
  vi.mocked(getMCPConnectionStatus).mockImplementation(async () => {
    if (values.some(value => !value.configured)) throw new Error("missing parameters");
    return { connectionId: "github", authStatus: "authorization_required" };
  });
  vi.mocked(saveArtifactEnvironmentValue).mockImplementation(async input => {
    const value = values.find(value => value.key === input.key)!;
    value.configured = true; value.revision++;
    return { ...value };
  });
  mount();
  const user = userEvent.setup();
  for (const [label, value] of [["OAuth Client ID", "test-client"], ["OAuth Client Secret", "test-secret"]]) {
    const input = await screen.findByLabelText(label) as HTMLInputElement;
    await waitFor(() => expect(input.disabled).toBe(false));
    expect(input.type).toBe("password");
    await user.type(input, value);
    await user.click(within(input.parentElement!).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(input.value).toBe(""));
    expect(screen.queryByText(value)).toBeNull();
  }
  await waitFor(() => expect(screen.getByRole("button", { name: "授权" }).hasAttribute("disabled")).toBe(false));
  expect(vi.mocked(saveArtifactEnvironmentValue).mock.calls.map(([input]) => input)).toEqual([
    { artifactKind: "mcp", artifactId: "asset-1", artifactVersion: "current", workspaceId: "w1", environmentId: "default", key: "CLIENT_ID", value: "test-client", expectedRevision: 0 },
    { artifactKind: "mcp", artifactId: "asset-1", artifactVersion: "current", workspaceId: "w1", environmentId: "default", key: "CLIENT_SECRET", value: "test-secret", expectedRevision: 0 },
  ]);
});

it("Context7 预配置直接发现工具，不要求个人密钥或 OAuth，并保存现有工具策略", async () => {
  const preset = { ...asset, name: "context7", displayName: "Context7", scope: "public", builtin: true, latestVersion: "1.0.0", releases: [{ version: "1.0.0", content: { mcpServers: { context7: { type: "remote_mcp", url: "https://mcp.context7.com/mcp", transport: "streamable-http", auth: { type: "none" }, allowedTools: ["resolve-library-id", "query-docs"] } } } }] } as MarketplaceAsset;
  vi.mocked(getMarketplaceAsset).mockResolvedValue(preset);
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([]);
  vi.mocked(getMCPToolCatalog).mockResolvedValue({ connectionId: "context7", authStatus: "not_required", allowedTools: null, tools: [{ name: "resolve-library-id", inputSchema: { type: "object" } }, { name: "query-docs", inputSchema: { type: "object" } }] });
  vi.mocked(saveMCPToolPolicy).mockResolvedValue({ connectionId: "context7", authStatus: "not_required", allowedTools: ["query-docs"] });
  mount({ ...base, entry: { ...entry, asset: preset, name: "Context7" } });
  const resolve = await screen.findByRole("checkbox", { name: "启用 resolve-library-id" });
  expect(screen.queryByPlaceholderText("输入新值以保存或轮换")).toBeNull();
  expect(screen.queryByRole("button", { name: "前往授权" })).toBeNull();
  expect(getMCPConnectionStatus).not.toHaveBeenCalled();
  const user = userEvent.setup();
  await user.click(resolve);
  await user.click(screen.getByRole("button", { name: "保存工具策略" }));
  await waitFor(() => expect(saveMCPToolPolicy).toHaveBeenCalledWith(expect.any(Function), { assetId: "asset-1", workspaceId: "w1", version: "current", environmentId: "default", allowedTools: ["query-docs"] }, expect.any(String)));
});

it("逐字段保存仅标记当前按钮，失败不发成功通知且保留其它字段草稿", async () => {
  const content = { mcpServers: { demo: { url: "https://example.test", auth: { type: "oauth", oauth: { clientId: "{{artifact.CLIENT_ID}}", clientSecret: "{{artifact.CLIENT_SECRET}}" } } } } };
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...asset, releases: [{ version: "1.0.0", content }] } as MarketplaceAsset);
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue(["CLIENT_ID", "CLIENT_SECRET"].map(key => ({ key, configured: false, revision: 0 })));
  const pending = deferred<{ key: string; configured: boolean; revision: number }>();
  vi.mocked(saveArtifactEnvironmentValue).mockReturnValueOnce(pending.promise)
    .mockResolvedValueOnce({ key: "CLIENT_SECRET", configured: true, revision: 1 })
    .mockResolvedValueOnce({ key: "CLIENT_ID", configured: true, revision: 1 });
  const page = mount(); const user = userEvent.setup();
  const clientId = await screen.findByLabelText<HTMLInputElement>("OAuth Client ID");
  const secret = screen.getByLabelText<HTMLInputElement>("OAuth Client Secret");
  await waitFor(() => expect(clientId.disabled).toBe(false));
  await user.type(clientId, "client-draft"); await user.type(secret, "secret-draft");
  await user.click(within(clientId.parentElement!).getByRole("button", { name: "保存" }));
  const saving = within(clientId.parentElement!).getByRole("button", { name: "正在保存…" });
  expect(saving.getAttribute("aria-busy")).toBe("true");
  expect(saving.hasAttribute("disabled")).toBe(true);
  expect(saving.querySelector('svg[class*="animate-spin"]')).toBeTruthy();
  expect(within(secret.parentElement!).getByRole("button", { name: "保存" }).getAttribute("aria-busy")).toBe("false");
  expect(page.notify.success).not.toHaveBeenCalled();
  await act(async () => pending.reject(new Error("offline")));
  await screen.findByRole("alert");
  expect(page.notify.success).not.toHaveBeenCalled(); expect(page.notify.error).not.toHaveBeenCalled();
  expect(clientId.value).toBe("client-draft"); expect(secret.value).toBe("secret-draft");
  await user.click(within(secret.parentElement!).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(page.notify.success).toHaveBeenCalledExactlyOnceWith("CLIENT_SECRET: 配置已保存"));
  expect(secret.value).toBe(""); expect(clientId.value).toBe("client-draft");
  await user.click(within(clientId.parentElement!).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(page.notify.success).toHaveBeenCalledTimes(2));
  expect(page.notify.success).toHaveBeenLastCalledWith("CLIENT_ID: 配置已保存");
  expect(saveArtifactEnvironmentValue).toHaveBeenNthCalledWith(3, expect.objectContaining({ key: "CLIENT_ID", value: "client-draft", expectedRevision: 0 }));
});

it("按资源隔离草稿，晚到保存只清理提交的资源", async () => {
  const pending = deferred<{ key: string; configured: boolean; revision: number }>();
  vi.mocked(saveArtifactEnvironmentValue).mockReturnValue(pending.promise);
  const page = mount(); const user = userEvent.setup();
  const input = await screen.findByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement;
  await waitFor(() => expect(input.disabled).toBe(false));
  await user.type(input, "dev-secret");
  await waitFor(() => expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false));
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(getMarketplaceAsset).toHaveBeenCalledWith("asset-1");
  expect(saveArtifactEnvironmentValue).toHaveBeenCalledWith({ artifactKind: "mcp", artifactId: "asset-1", artifactVersion: "current", workspaceId: "w1", environmentId: "default", key: "TOKEN", value: "dev-secret", expectedRevision: 0 });
  page.rerenderProps(otherProps);
  const prodInput = await screen.findByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement;
  expect(prodInput.value).toBe(""); await waitFor(() => expect(prodInput.disabled).toBe(false)); await user.type(prodInput, "prod-secret");
  await act(async () => pending.resolve({ key: "TOKEN", configured: true, revision: 1 }));
  expect((screen.getByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement).value).toBe("prod-secret");
  page.rerenderProps(base);
  expect((screen.getByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement).value).toBe("");
  page.rerenderProps(otherProps);
  expect((screen.getByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement).value).toBe("prod-secret");
});

it("保存失败保留密钥并以原 CAS 重试，成功后清空且不回显", async () => {
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: true, revision: 4 }]);
  vi.mocked(saveArtifactEnvironmentValue).mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValueOnce({ key: "TOKEN", configured: true, revision: 5 });
  const page = mount(); const user = userEvent.setup();
  const input = await screen.findByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement;
  await waitFor(() => expect(input.disabled).toBe(false));
  expect(input.type).toBe("password");
  await user.type(input, "keep-me");
  await waitFor(() => expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false));
  await user.click(screen.getByRole("button", { name: "保存" }));
  await screen.findByRole("alert"); expect(input.value).toBe("keep-me");
  expect(page.notify.success).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(input.value).toBe(""));
  expect(saveArtifactEnvironmentValue).toHaveBeenCalledTimes(2);
  for (const [request] of vi.mocked(saveArtifactEnvironmentValue).mock.calls) {
    expect(request).toEqual({ artifactKind: "mcp", artifactId: "asset-1", artifactVersion: "current", workspaceId: "w1", environmentId: "default", key: "TOKEN", value: "keep-me", expectedRevision: 4 });
  }
  expect(screen.queryByText("keep-me")).toBeNull();
  expect(page.notify.success).toHaveBeenCalledExactlyOnceWith("TOKEN: 配置已保存");
  expect(listLogicalEnvironments).not.toHaveBeenCalled();
});

it.each([false, true])("registry 只读展示当前定义，不查询或修改共享参数（有当前保存：%s）", async saved => {
  const capability: Capability = { id: "mcp:legacy", kind: "mcp", scope: "workspace_private", name: "legacy", displayName: "Legacy", owner: "u1", tagRevision: 1, draft: undefined, releases: [{ version: "1.0.0", sha256: "digest", manifestSha256: "digest", size: 1, publishedAt: "2026-01-01T00:00:00Z", manifest: { apiVersion: "v1", kind: "mcp", name: "legacy", owner: "u1", version: "1.0.0", raw: "kind: mcp\nname: legacy" } }], tags: { latest: "1.0.0" } };
  if (saved) capability.draft = { displayName: "Legacy", revision: 3, updatedAt: "2026-11-05T00:00:00Z", manifest: { ...capability.releases[0].manifest, raw: "kind: mcp\nname: current-saved" } };
  mount({ ...base, entry: { id: `registry:${capability.id}`, kind: "registry", name: "Legacy", description: "", status: "ready", capability } });
  expect(await screen.findByText("当前定义")).toBeTruthy();
  expect(screen.getByText("kind: mcp", { exact: false })).toBeTruthy();
  if (saved) expect(screen.getByText("name: current-saved", { exact: false })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "管理环境" })).toBeNull();
  expect(listLogicalEnvironments).not.toHaveBeenCalled();
  expect(getArtifactEnvironmentTemplate).not.toHaveBeenCalled();
  expect(listArtifactEnvironmentValues).not.toHaveBeenCalled();
  expect(getMarketplaceAsset).not.toHaveBeenCalled(); expect(getMCPConnectionStatus).not.toHaveBeenCalled(); expect(getMCPToolCatalog).not.toHaveBeenCalled(); expect(beginMCPOAuth).not.toHaveBeenCalled(); expect(revokeMCPOAuth).not.toHaveBeenCalled();
});

it("免认证官方远端 MCP 不请求空连接授权，直接显示环境内的工具选择", async () => {
  const remotePreset = { ...asset, builtin: true, releases: [{ version: "2.0.0", content: { mcpServers: { context7: { type: "remote_mcp", url: "https://mcp.context7.com/mcp", auth: { type: "none" }, allowedTools: ["query-docs"] } } } }] } as MarketplaceAsset;
  vi.mocked(getMarketplaceAsset).mockResolvedValue(remotePreset);
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([]);
  vi.mocked(getMCPToolCatalog).mockResolvedValue({ connectionId: "context7", authStatus: "not_required", allowedTools: ["query-docs"], tools: [{ name: "query-docs", description: "Query library docs", inputSchema: { type: "object" } }] });
  mount({ ...base, entry: { ...entry, asset: remotePreset } });
  expect(await screen.findByRole("checkbox", { name: "启用 query-docs" })).toBeTruthy();
  expect(screen.queryByPlaceholderText("输入新值以保存或轮换")).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(getMCPConnectionStatus).not.toHaveBeenCalled();
  expect(getMCPToolCatalog).toHaveBeenCalledWith(expect.any(Function), expect.objectContaining({ assetId: asset.id, version: "current", environmentId: "default" }), expect.any(String));
});

it("分栏工具搜索不改变权限，查看定义和隐藏选择仍保留完整草稿", async () => {
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: true, revision: 1 }]);
  vi.mocked(getMCPToolCatalog).mockResolvedValue({ connectionId: "c", authStatus: "not_required", allowedTools: null, tools: [
    { name: "read", description: "Read repository files", inputSchema: { type: "object", required: ["owner"], properties: { owner: { type: "string", description: "Repository owner" }, ref: { type: "string" } } } },
    { name: "search", description: "Find matching issues", inputSchema: {} },
  ] });
  vi.mocked(saveMCPToolPolicy).mockResolvedValue({ connectionId: "c", authStatus: "not_required", allowedTools: ["read"] });
  mount(); const user = userEvent.setup();
  const read = await screen.findByRole("checkbox", { name: "启用 read" });
  const search = screen.getByRole("textbox", { name: "搜索工具名称或说明" });
  const detail = screen.getByRole("region", { name: "工具定义" });
  expect(within(detail).getByRole("heading", { name: "read" })).toBeTruthy();
  expect(within(detail).getByRole("row", { name: "owner string 是 Repository owner" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "查看 search 定义" }));
  expect(read.getAttribute("aria-checked")).toBe("true");
  expect((screen.getByRole("button", { name: "保存工具策略" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(screen.getByRole("checkbox", { name: "启用 search" }));
  await user.type(search, "repository");
  expect(screen.queryByRole("checkbox", { name: "启用 search" })).toBeNull();
  expect(within(detail).getByRole("heading", { name: "read" })).toBeTruthy();
  await user.clear(search); await user.type(search, "no-match");
  expect(screen.getByText("没有匹配的工具")).toBeTruthy();
  expect(within(detail).queryByRole("heading")).toBeNull();
  await user.click(screen.getByRole("button", { name: "保存工具策略" }));
  await waitFor(() => expect(saveMCPToolPolicy).toHaveBeenCalledWith(expect.any(Function), expect.objectContaining({ allowedTools: ["read"] }), expect.any(String)));
  expect(screen.getAllByRole("button", { name: "保存工具策略" })).toHaveLength(1);
});

it("工具刷新保留脏草稿，允许保存空列表并按绑定发送", async () => {
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: true, revision: 1 }]);
  let allowedTools: string[] | null = null;
  vi.mocked(getMCPToolCatalog).mockImplementation(async () => ({ connectionId: "c", authStatus: "not_required", allowedTools, tools: [{ name: "read", inputSchema: {} }, { name: "write", inputSchema: {} }] }));
  vi.mocked(saveMCPToolPolicy).mockImplementation(async () => { allowedTools = []; return { connectionId: "c", authStatus: "not_required", allowedTools }; });
  const page = mount(); const user = userEvent.setup();
  const read = await screen.findByRole("checkbox", { name: "启用 read" });
  const write = screen.getByRole("checkbox", { name: "启用 write" });
  expect(read.getAttribute("aria-checked")).toBe("true");
  await user.click(read); await user.click(write);
  await user.click(screen.getByRole("button", { name: "刷新工具" }));
  await waitFor(() => expect(getMCPToolCatalog).toHaveBeenCalledTimes(2));
  expect(read.getAttribute("aria-checked")).toBe("false");
  expect(write.getAttribute("aria-checked")).toBe("false");
  await user.click(screen.getByRole("button", { name: "保存工具策略" }));
  await waitFor(() => expect(saveMCPToolPolicy).toHaveBeenCalledWith(expect.any(Function), { assetId: "asset-1", version: "current", workspaceId: "w1", environmentId: "default", allowedTools: [] }, expect.any(String)));
  await waitFor(() => expect(page.notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(screen.queryByText("工具策略已保存")).toBeNull();
  page.rerenderProps(otherProps); page.rerenderProps(base);
  expect((await screen.findByRole("checkbox", { name: "启用 read" })).getAttribute("aria-checked")).toBe("false");
});

it("显式空权限保持全停用，保存失败仍保留新选择", async () => {
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: true, revision: 1 }]);
  vi.mocked(getMCPToolCatalog).mockResolvedValue({ connectionId: "c", authStatus: "not_required", allowedTools: [], tools: [{ name: "read", inputSchema: {} }] });
  const pending = deferred<Awaited<ReturnType<typeof saveMCPToolPolicy>>>();
  vi.mocked(saveMCPToolPolicy).mockReturnValueOnce(pending.promise)
    .mockResolvedValueOnce({ connectionId: "c", authStatus: "not_required", allowedTools: ["read"] });
  const page = mount(); const user = userEvent.setup();
  const read = await screen.findByRole("checkbox", { name: "启用 read" });
  expect(read.getAttribute("aria-checked")).toBe("false");
  await user.click(read); await user.click(screen.getByRole("button", { name: "保存工具策略" }));
  const saving = screen.getByRole("button", { name: "正在保存…" });
  expect(saving.getAttribute("aria-busy")).toBe("true");
  expect(saving.hasAttribute("disabled")).toBe(true);
  expect(saving.querySelector('svg[class*="animate-spin"]')).toBeTruthy();
  await act(async () => pending.reject(new Error("offline")));
  await screen.findByRole("alert");
  expect(page.notify.success).not.toHaveBeenCalled(); expect(page.notify.error).not.toHaveBeenCalled();
  expect(read.getAttribute("aria-checked")).toBe("true");
  expect((screen.getByRole("button", { name: "保存工具策略" }) as HTMLButtonElement).disabled).toBe(false);
  await user.click(screen.getByRole("button", { name: "保存工具策略" }));
  await waitFor(() => expect(page.notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(saveMCPToolPolicy).toHaveBeenCalledTimes(2);
  expect(saveMCPToolPolicy).toHaveBeenLastCalledWith(expect.any(Function), { assetId: "asset-1", version: "current", workspaceId: "w1", environmentId: "default", allowedTools: ["read"] }, expect.any(String));
});

it("切换资源清理搜索与定义视图，晚到工具保存不覆盖另一资源的权限草稿", async () => {
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: true, revision: 1 }]);
  vi.mocked(getMCPToolCatalog).mockImplementation(async (_, input) => ({ connectionId: "c", authStatus: "not_required", allowedTools: input.assetId === "asset-1" ? ["read"] : [], tools: [{ name: "read", description: "Read files", inputSchema: {} }, { name: "search", description: "Find issues", inputSchema: {} }] }));
  const pending = deferred<Awaited<ReturnType<typeof saveMCPToolPolicy>>>();
  vi.mocked(saveMCPToolPolicy).mockReturnValue(pending.promise);
  const page = mount(); const user = userEvent.setup();
  const read = await screen.findByRole("checkbox", { name: "启用 read" });
  await user.click(read);
  await user.click(screen.getByRole("button", { name: "保存工具策略" }));
  await user.type(screen.getByRole("textbox", { name: "搜索工具名称或说明" }), "missing");
  page.rerenderProps(otherProps);
  const prodRead = await screen.findByRole("checkbox", { name: "启用 read" });
  await waitFor(() => expect(prodRead.hasAttribute("disabled")).toBe(false));
  expect((screen.getByRole("textbox", { name: "搜索工具名称或说明" }) as HTMLInputElement).value).toBe("");
  expect(prodRead.getAttribute("aria-checked")).toBe("false");
  await user.click(prodRead);
  await act(async () => pending.resolve({ connectionId: "c", authStatus: "not_required", allowedTools: [] }));
  expect(prodRead.getAttribute("aria-checked")).toBe("true");
  expect(screen.queryByText("工具策略已保存")).toBeNull();
  expect(screen.getByRole("button", { name: "保存工具策略" }).hasAttribute("disabled")).toBe(false);
});

it("OAuth 只把 authorized/connected 视为授权，返回路径只保留资源", async () => {
  const oauthAsset = { ...asset, releases: [{ ...release("1.0.0"), content: { mcpServers: { demo: { url: "https://example.test", auth: { type: "oauth" } } } } }] } as MarketplaceAsset;
  vi.mocked(getMarketplaceAsset).mockResolvedValue(oauthAsset);
  vi.mocked(getMCPConnectionStatus).mockResolvedValue({ connectionId: "c", authStatus: "not_required" });
  vi.mocked(beginMCPOAuth).mockRejectedValue(new Error("offline"));
  const popup = vi.spyOn(window, "open").mockReturnValue(null);
  mount(); const user = userEvent.setup();
  expect(await screen.findByText("尚未授权")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "授权" }));
  await waitFor(() => expect(beginMCPOAuth).toHaveBeenCalledWith(expect.any(Function), { assetId: "asset-1", version: "current", workspaceId: "w1", environmentId: "default", returnTo: "/w/w1/connectors?connector=mcp%3Aasset-1&authorizationReturn=1" }, expect.any(String)));
  await screen.findByRole("alert");
  expect(screen.getByRole("button", { name: "授权" }).hasAttribute("disabled")).toBe(false);
  await user.click(screen.getByRole("button", { name: "授权" }));
  await waitFor(() => expect(beginMCPOAuth).toHaveBeenCalledTimes(2));
  expect(revokeMCPOAuth).not.toHaveBeenCalled();
  popup.mockRestore();
});

it("local_mcp 仅展示运行时提示，不请求在线工具目录", async () => {
  const localAsset = { ...asset, releases: [{ ...release("1.0.0"), content: { mcpServers: { demo: { type: "local_mcp", command: "npx", args: ["server"], auth: { type: "none" } } } } }] } as MarketplaceAsset;
  vi.mocked(getMarketplaceAsset).mockResolvedValue(localAsset);
  mount();
  expect(await screen.findByText("工具由运行时发现和管理。")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "加载工具" })).toBeNull();
  expect(getMCPToolCatalog).not.toHaveBeenCalled();
});

it("参数未就绪时不发现工具；放弃工具修改保留参数输入", async () => {
  const page = mount();
  expect(await screen.findByText("请先完成个人参数和 OAuth 授权，再加载工具。")).toBeTruthy();
  expect((screen.getByRole("button", { name: "加载工具" }) as HTMLButtonElement).disabled).toBe(true);
  expect(getMCPToolCatalog).not.toHaveBeenCalled();
  page.unmount();
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: true, revision: 1 }]);
  vi.mocked(getMCPToolCatalog).mockResolvedValue({ connectionId: "c", authStatus: "not_required", allowedTools: null, tools: [{ name: "read", inputSchema: {} }] });
  mount(); const user = userEvent.setup();
  const read = await screen.findByRole("checkbox", { name: "启用 read" });
  const input = screen.getByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement;
  await waitFor(() => expect(input.disabled).toBe(false));
  await user.type(input, "unsaved-parameter"); await user.click(read);
  await user.click(screen.getByRole("button", { name: "放弃修改" }));
  expect(read.getAttribute("aria-checked")).toBe("true");
  expect(input.value).toBe("unsaved-parameter");
});

it("刷新目录失败或工具失效时禁止提交旧选择", async () => {
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: true, revision: 1 }]);
  const full = { connectionId: "c", authStatus: "not_required", allowedTools: null, tools: [{ name: "read", inputSchema: {} }, { name: "write", inputSchema: {} }] };
  vi.mocked(getMCPToolCatalog).mockResolvedValueOnce(full).mockRejectedValueOnce(new Error("offline")).mockResolvedValue({ ...full, tools: [full.tools[0]] });
  mount(); const user = userEvent.setup();
  const read = await screen.findByRole("checkbox", { name: "启用 read" });
  await user.click(read);
  await user.click(screen.getByRole("button", { name: "刷新工具" }));
  await screen.findByRole("alert");
  expect((screen.getByRole("button", { name: "保存工具策略" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(screen.getByRole("button", { name: "刷新工具" }));
  expect(await screen.findByText("工具目录已变化。请移除不可用工具后再保存。")).toBeTruthy();
  expect((screen.getByRole("button", { name: "保存工具策略" }) as HTMLButtonElement).disabled).toBe(true);
  expect(saveMCPToolPolicy).not.toHaveBeenCalled();
});

it("撤销确认只展示工作区并撤销当前资源个人授权", async () => {
  const oauthAsset = { ...asset, releases: [{ ...release("1.0.0"), content: { mcpServers: { demo: { url: "https://example.test", auth: { type: "oauth" } } } } }] } as MarketplaceAsset;
  vi.mocked(getMarketplaceAsset).mockResolvedValue(oauthAsset);
  vi.mocked(getMCPConnectionStatus).mockResolvedValueOnce({ connectionId: "c", authStatus: "authorized" })
    .mockResolvedValue({ connectionId: "c", authStatus: "revoked" });
  vi.mocked(revokeMCPOAuth).mockResolvedValue({ revoked: true });
  const page = mount(); const user = userEvent.setup();
  const revokeBtn = await screen.findByRole("button", { name: "撤销授权" });
  expect(revokeBtn.getAttribute("data-variant")).toBe("destructive-ghost");
  expect(screen.getByRole("button", { name: "授权" }).getAttribute("data-variant")).toBe("outline");
  await user.click(revokeBtn);
  const confirmation = screen.getByRole("dialog");
  expect(within(confirmation).queryByText("版本")).toBeNull();
  expect(within(confirmation).queryByText("环境")).toBeNull();
  expect(within(confirmation).getByText("Workspace")).toBeTruthy();
  await user.click(screen.getByRole("dialog").querySelector("button[data-variant='destructive']")!);
  await waitFor(() => expect(revokeMCPOAuth).toHaveBeenCalledWith(expect.any(Function), { assetId: "asset-1", version: "current", workspaceId: "w1", environmentId: "default" }, expect.any(String)));
  await waitFor(() => expect(getMCPConnectionStatus).toHaveBeenCalledTimes(2));
  expect(await screen.findByText("尚未授权")).toBeTruthy();
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("同一绑定的参数保存阻止并发撤销与工具提交", async () => {
  const oauthAsset = { ...asset, releases: [{ ...release("1.0.0"), content: { mcpServers: { demo: { url: "https://example.test", headers: { Authorization: "Bearer {{artifact.TOKEN}}" }, auth: { type: "oauth" } } } } }] } as MarketplaceAsset;
  vi.mocked(getMarketplaceAsset).mockResolvedValue(oauthAsset);
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: true, revision: 3 }]);
  vi.mocked(getMCPConnectionStatus).mockResolvedValue({ connectionId: "c", authStatus: "authorized" });
  vi.mocked(getMCPToolCatalog).mockResolvedValue({ connectionId: "c", authStatus: "authorized", allowedTools: null, tools: [{ name: "read", inputSchema: {} }] });
  const pending = deferred<{ key: string; configured: boolean; revision: number }>();
  vi.mocked(saveArtifactEnvironmentValue).mockReturnValue(pending.promise);
  mount(); const user = userEvent.setup();
  const input = await screen.findByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement;
  await waitFor(() => expect(input.disabled).toBe(false));
  await screen.findByRole("checkbox", { name: "启用 read" });
  await user.type(input, "rotate"); await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect((screen.getByRole("button", { name: "撤销授权" }) as HTMLButtonElement).disabled).toBe(true));
  expect(screen.getByRole("checkbox", { name: "启用 read" }).getAttribute("data-disabled")).toBe("");
  expect(saveArtifactEnvironmentValue).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 3, value: "rotate" }));
  await act(async () => pending.resolve({ key: "TOKEN", configured: true, revision: 4 }));
});

it("参数保存使同账号同资产环境的其它版本与工作区缓存失效", async () => {
  vi.mocked(saveArtifactEnvironmentValue).mockResolvedValue({ key: "TOKEN", configured: true, revision: 1 });
  const page = mount(); const user = userEvent.setup();
  const siblingValues = ["connector-mcp-values", "w2", "asset-1", "2.0.0", "default", "u1"];
  const siblingStatus = ["mcp-oauth-status", "w2", "asset-1", "2.0.0", "default", "u1"];
  const siblingTools = ["mcp-tool-catalog", "u1:w2", "u1", "w2", "asset-1", "2.0.0", "default"];
  const otherUser = ["connector-mcp-values", "w1", "asset-1", "2.0.0", "default", "u2"];
  for (const key of [siblingValues, siblingStatus, siblingTools, otherUser]) page.client.setQueryData(key, {});
  const input = await screen.findByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement;
  await waitFor(() => expect(input.disabled).toBe(false));
  await user.type(input, "shared-key"); await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(page.client.getQueryState(siblingValues)?.isInvalidated).toBe(true));
  expect(page.client.getQueryState(siblingStatus)?.isInvalidated).toBe(true);
  expect(page.client.getQueryState(siblingTools)?.isInvalidated).toBe(true);
  expect(page.client.getQueryState(otherUser)?.isInvalidated).toBe(false);
});

it("只使用最新保存定义，个人连接不依赖环境目录或版本选择", async () => {
  const content = { mcpServers: { demo: { url: "https://latest.test", auth: { type: "header" }, headers: { Authorization: "{{artifact.NEW_TOKEN}}" } } } };
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...asset, latestVersion: undefined, releases: [], draft: { content, revision: 3, updatedBy: "u1", updatedAt: "2026-11-05T00:00:00Z" } });
  mount();
  expect((await screen.findByLabelText("Authorization")).id).toBe("connector-mcp-NEW_TOKEN");
  expect(document.getElementById("connector-mcp-TOKEN")).toBeNull();
  expect(screen.queryByRole("combobox", { name: "版本" })).toBeNull();
  expect(screen.queryByRole("combobox", { name: "环境" })).toBeNull();
  expect(listLogicalEnvironments).not.toHaveBeenCalled();
  expect(listArtifactEnvironmentValues).toHaveBeenCalledWith({ artifactKind: "mcp", artifactId: "asset-1", artifactVersion: "current", workspaceId: "w1", environmentId: "default" });
});

it("目录变化后放弃修改以最新目录重建工具基线，保留参数草稿", async () => {
  vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([{ key: "TOKEN", configured: true, revision: 1 }]);
  const full = { connectionId: "c", authStatus: "not_required", allowedTools: null, tools: [{ name: "read", inputSchema: {} }, { name: "write", inputSchema: {} }] };
  vi.mocked(getMCPToolCatalog).mockResolvedValueOnce(full).mockResolvedValue({ ...full, allowedTools: [], tools: [full.tools[0]] });
  mount(); const user = userEvent.setup();
  const read = await screen.findByRole("checkbox", { name: "启用 read" });
  const input = screen.getByPlaceholderText("输入新值以保存或轮换") as HTMLInputElement;
  await waitFor(() => expect(input.disabled).toBe(false));
  await user.type(input, "unsaved"); await user.click(read);
  await user.click(screen.getByRole("button", { name: "刷新工具" }));
  await screen.findByText("工具目录已变化。请移除不可用工具后再保存。");
  await user.click(screen.getByRole("button", { name: "放弃修改" }));
  expect(input.value).toBe("unsaved");
  expect(screen.queryByText("工具目录已变化。请移除不可用工具后再保存。")).toBeNull();
  expect((screen.getByRole("button", { name: "保存工具策略" }) as HTMLButtonElement).disabled).toBe(true);
  expect(read.getAttribute("aria-checked")).toBe("false");
});


it("结构化环境引用支持原位填写并携带 MCP 上下文，缺值不误解锁工具", async () => {
  const content = { mcpServers: { weather_mcp: { type: "remote_mcp", url: "https://weather.example.test", auth: { type: "query" }, parameterBindings: { query: { api_key: { kind: "envRef", key: "WEATHER_MCP_API_KEY" } } } } } };
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...asset, releases: [{ version: "2.0.0", content }] } as MarketplaceAsset);
  const { client } = mount();
  const link = await screen.findByRole("link", { name: "在个人环境中管理" });
  expect(link.getAttribute("href")).toBe("/w/w1/personal-environment?mcp=asset-1");
  expect(await screen.findByText("WEATHER_MCP_API_KEY")).toBeTruthy();
  await waitFor(() => expect(listEnvironmentVariables).toHaveBeenCalledWith("personal-u1"));
  expect(screen.getByRole("textbox", { name: translate("zh-CN", "agents.environments.values.valueLabel", { key: "WEATHER_MCP_API_KEY" }) })).toBeTruthy();
  expect(listArtifactEnvironmentValues).not.toHaveBeenCalled();
  expect(saveArtifactEnvironmentValue).not.toHaveBeenCalled();
  expect(getMCPToolCatalog).not.toHaveBeenCalled();
  client.setQueryData(["environment-config", "variables", "personal-u1", "u1"], [{ key: "WEATHER_MCP_API_KEY", binding: { kind: "literal", secret: true }, secret: true, configured: true, revision: 1, resolution: { status: "resolved", secret: true, missingKeys: [] } }]);
  await waitFor(() => expect(getMCPToolCatalog).toHaveBeenCalled());
  expect(getPersonalLogicalEnvironment).toHaveBeenCalledTimes(1);
});

it("结构化固定值即便包含env外观也不查询个人环境或增加凭据表单", async () => {
  const content = { mcpServers: { weather_mcp: { type: "remote_mcp", url: "https://weather.example.test", auth: { type: "query" }, parameterBindings: { query: { token: { kind: "literal", value: "{{env.WEATHER_MCP_API_KEY}}" } } } } } };
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...asset, releases: [{ version: "2.0.0", content }] } as MarketplaceAsset);
  mount();
  await waitFor(() => expect(getMCPToolCatalog).toHaveBeenCalled());
  expect(getPersonalLogicalEnvironment).not.toHaveBeenCalled();
  expect(listEnvironmentVariables).not.toHaveBeenCalled();
  expect(screen.queryByRole("link", { name: "在个人环境中管理" })).toBeNull();
});

it("结构化引用循环不按configured标记误解锁工具，跨工作区复用个人环境身份", async () => {
  const content = { mcpServers: { oauth_mcp: { type: "remote_mcp", url: "https://mcp.example.test", auth: { type: "query" }, parameterBindings: { query: { token: { kind: "envRef", key: "OAUTH_MCP_TOKEN" } } } } } };
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...asset, releases: [{ version: "2.0.0", content }] } as MarketplaceAsset);
  vi.mocked(listEnvironmentVariables).mockResolvedValue([{ key: "OAUTH_MCP_TOKEN", binding: { kind: "envRef", key: "ALIAS" }, secret: true, configured: true, revision: 1, resolution: { status: "cycle", secret: true, missingKeys: [] } }]);
  const { client, rerenderProps } = mount();
  expect(await screen.findByText("变量引用形成循环")).toBeTruthy();
  expect(screen.getByText(translate("zh-CN", "connectors.mcp.credentialMissing"))).toBeTruthy();
  expect(getMCPToolCatalog).not.toHaveBeenCalled();
  expect(beginMCPOAuth).not.toHaveBeenCalled();
  rerenderProps({ ...base, workspaceId: "w2", workspaceName: "Other" });
  await waitFor(() => expect(listEnvironmentVariables).toHaveBeenCalled());
  expect(getPersonalLogicalEnvironment).toHaveBeenCalledTimes(1);
  expect(client.getQueryData(["environment-config", "personal", "u1"])).toMatchObject({ id: "personal-u1" });
});

it("个人连接器页为自定义 MCP 提供前往能力市场详情入口，Registry MCP 不重复渲染", async () => {
  mount();
  const marketLink = await screen.findByRole("link", { name: "查看能力市场详情" });
  expect(marketLink.getAttribute("href")).toBe("/w/w1/marketplace/mcps/asset-1");

  cleanup();
  const registryCapability: Capability = {
    id: "workspace_private:w1:mcp:legacy",
    scope: "workspace_private",
    workspaceId: "w1",
    kind: "mcp",
    name: "legacy",
    displayName: "Legacy MCP",
    owner: "Team",
    releases: [{
      version: "1.0.0",
      sha256: "a".repeat(64),
      manifestSha256: "a".repeat(64),
      size: 0,
      publishedAt: "2026-11-26T00:00:00Z",
      manifest: { apiVersion: "fusion.io/v1alpha1", kind: "mcp", name: "legacy", owner: "Team", version: "1.0.0", raw: "kind: MCP" },
    }],
    tags: { latest: "1.0.0" },
    tagRevision: 1,
  };
  mount({
    ...base,
    entry: { id: "registry:workspace_private:w1:mcp:legacy", kind: "registry", name: "Legacy MCP", description: "", status: "runtime", capability: registryCapability },
  });
  const registryLinks = await screen.findAllByRole("link", { name: "查看能力市场详情" });
  expect(registryLinks).toHaveLength(1);
  expect(registryLinks[0].getAttribute("href")).toBe(`/w/w1/marketplace/mcps/${encodeURIComponent(registryCapability.id)}`);
});

it("官方 Lark MCP 使用 enterprise_connector 授权，引导至企业连接器且不发起普通 OAuth", async () => {
  const larkId = "1f00aefa-1b21-5500-85b7-5630ebcdf5dd";
  const larkAsset: MarketplaceAsset = {
    ...asset,
    id: larkId,
    name: "lark",
    displayName: "Lark",
    scope: "public",
    builtin: true,
    latestVersion: "1.0.0",
    releases: [{
      version: "1.0.0",
      content: {
        description: "通过平台内置 Lark/Feishu MCP 按需访问当前工作区已授权的企业 Lark/Feishu 个人连接、云文档、表格、多维表格、日历、任务与消息工具。",
        mcpServers: {
          lark: {
            type: "remote_mcp",
            url: "https://open.larksuite.com/mcp",
            transport: "streamable-http",
            auth: { type: "enterprise_connector" },
          },
        },
      },
    }],
  } as MarketplaceAsset;
  vi.mocked(getMarketplaceAsset).mockResolvedValue(larkAsset);
  vi.mocked(getMCPConnectionStatus).mockResolvedValue({ connectionId: "lark-conn", authStatus: "authorized" });

  mount({
    ...base,
    entry: { id: `mcp:${larkId}`, kind: "mcp", name: "Lark", description: "", status: "connected", asset: larkAsset },
  });

  expect(await screen.findByText("企业连接器授权")).toBeTruthy();
  expect(screen.queryByText(translate("zh-CN", "connectors.lifecycle.definitionMissing"))).toBeNull();
  const manageLink = await screen.findByRole("link", { name: "管理企业连接授权" });
  expect(manageLink.getAttribute("href")).toBe("/w/w1/connectors?type=enterprise");
  expect(await screen.findByText("已授权")).toBeTruthy();
  expect(getMCPConnectionStatus).toHaveBeenCalled();
  expect(beginMCPOAuth).not.toHaveBeenCalled();
  expect(screen.queryByRole("button", { name: "授权" })).toBeNull();
});

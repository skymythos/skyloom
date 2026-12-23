// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, Route, RouterProvider, Routes, useLocation } from "react-router-dom";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { createQueryClient } from "../lib/query-feedback";
import { translate } from "../lib/i18n";
import { getCurrentIdentity, getMarketplaceAsset, listCapabilities, listMarketplaceAssets } from "../lib/http-api";
import { deleteEnvironmentVariable, getPersonalLogicalEnvironment, listEnvironmentVariables, saveEnvironmentVariable, saveLogicalEnvironment, type EnvironmentVariable } from "../lib/environment-config-api";
import { getMCPToolCatalog } from "../lib/mcp-assets-api";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { PersonalEnvironmentPage } from "./personal-environment-page";
import { MCPConnectorDetail } from "./connector-mcp-detail";
import { ConnectorDraftProvider } from "./connector-drafts";
import { ConnectorOAuthProvider } from "./connector-oauth";
import { SettingsDraftNavigationProvider } from "../components/settings-draft-navigation";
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
vi.mock("../lib/http-api", () => ({ getCurrentIdentity: vi.fn(), getMarketplaceAsset: vi.fn(), listCapabilities: vi.fn(), listMarketplaceAssets: vi.fn() }));
vi.mock("../lib/environment-config-api", async original => ({ ...await original<typeof import("../lib/environment-config-api")>(), getPersonalLogicalEnvironment: vi.fn(), listEnvironmentVariables: vi.fn(), saveEnvironmentVariable: vi.fn(), deleteEnvironmentVariable: vi.fn(), saveLogicalEnvironment: vi.fn() }));
vi.mock("../lib/mcp-assets-api", async original => ({ ...await original<typeof import("../lib/mcp-assets-api")>(), getMCPToolCatalog: vi.fn() }));
const environment = { id: "personal-u1", name: "个人默认环境", scope: "personal" as const, ownerUserId: "u1", revision: 1, createdAt: "now", updatedAt: "now" };
const value = (key: string, secret = true, literal = ""): EnvironmentVariable => ({ key, binding: { kind: "literal", ...(secret ? {} : { value: literal }) }, secret, configured: true, revision: 1, resolution: { status: "resolved", secret, missingKeys: [] } });
const makeAsset = (id: string, key: string): MarketplaceAsset => ({ id, name: id, displayName: id, kind: "mcp", status: "active", scope: "public", authorUserId: "u1", maintainerUserIds: [], tagRevision: 1, revision: 1, createdAt: "now", updatedAt: "now", releases: [], draft: { content: { mcpServers: { [id]: { type: "remote_mcp", url: "https://example.test/mcp", auth: { type: "query" }, parameterBindings: { query: { api_key: { kind: "envRef", key, secret: true } } } } } }, revision: 2, updatedBy: "u1", updatedAt: "now" } });
let assets: MarketplaceAsset[], values: EnvironmentVariable[], failureKey: string | undefined;
const label = (key: string) => translate("zh-CN", "agents.environments.values.valueLabel", { key });
function RouteLocation() { const location = useLocation(); return <output data-testid="location">{location.pathname}{location.search}</output>; }
function mount(path = "/w/w1/personal-environment") {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key, input) => translate("zh-CN", key, input) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  const scope = new ClientDraftScope("u1", "w1");
  const weather = assets[0];
  const entry = { id: "mcp:weather", kind: "mcp" as const, name: "weather", description: "", status: "unknown" as const, asset: weather };
  const router = createMemoryRouter([{ path: "*", element: <SettingsDraftNavigationProvider><ConnectorDraftProvider scope="u1:w1"><ConnectorOAuthProvider><Routes><Route path="/w/:workspaceId/personal-environment" element={<PersonalEnvironmentPage />} /><Route path="/w/:workspaceId/connectors" element={<MCPConnectorDetail entry={entry} workspaceId="w1" userId="u1" workspaceName="Workspace" />} /><Route path="/w/:workspaceId/settings" element={<h1>其他设置</h1>} /></Routes><RouteLocation /></ConnectorOAuthProvider></ConnectorDraftProvider></SettingsDraftNavigationProvider> }], { initialEntries: [path] });
  const view = render(<ClientDraftScopeContext.Provider value={scope}><QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider></ClientDraftScopeContext.Provider>);
  return { ...view, client, scope, notify, router };
}
beforeEach(() => {
  vi.resetAllMocks();
  HTMLElement.prototype.hasPointerCapture = vi.fn(() => false);
  HTMLElement.prototype.setPointerCapture = vi.fn();
  HTMLElement.prototype.releasePointerCapture = vi.fn();
  HTMLElement.prototype.scrollIntoView = vi.fn();
  assets = [makeAsset("weather", "WEATHER_API_KEY"), makeAsset("github", "GITHUB_TOKEN")];
  values = [value("TEAM_TIMEZONE", false, "Asia/Shanghai"), value("LEGACY_TOKEN")];
  failureKey = undefined;
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u1", workspaceMemberships: [{ workspaceId: "w1", workspaceName: "Workspace" }] } as AuthIdentity);
  vi.mocked(getPersonalLogicalEnvironment).mockResolvedValue(environment);
  vi.mocked(listEnvironmentVariables).mockImplementation(async () => [...values]);
  vi.mocked(getMarketplaceAsset).mockImplementation(async id => assets.find(asset => asset.id === id)!);
  vi.mocked(listMarketplaceAssets).mockImplementation(async input => input.scope === "public" ? assets : []);
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(getMCPToolCatalog).mockResolvedValue({ connectionId: "c", authStatus: "not_required", allowedTools: null, tools: [] });
  vi.mocked(saveEnvironmentVariable).mockImplementation(async input => {
    if (failureKey === input.key) { failureKey = undefined; throw new Error("offline"); }
    const previous = values.find(variable => variable.key === input.key);
    if ((previous?.revision ?? 0) !== input.expectedRevision) throw new Error("revision conflict");
    const saved = { ...value(input.key, input.secret, input.binding.value), revision: input.expectedRevision + 1 };
    values = [...values.filter(variable => variable.key !== input.key), saved];
    return saved;
  });
  vi.mocked(deleteEnvironmentVariable).mockImplementation(async input => { values = values.filter(variable => variable.key !== input.key); return { key: input.key }; });
  vi.mocked(saveLogicalEnvironment).mockImplementation(async input => ({ ...environment, name: input.environment.name, description: input.environment.description, revision: input.expectedRevision + 1 }));
});
afterEach(() => cleanup());

describe("真实 MCP 详情与个人环境组合", () => {
  it("跨页携带输入、保存返回且保留另一个 MCP 草稿，不删除无关变量", async () => {
    const { client, notify } = mount("/w/w1/connectors?connector=mcp%3Aweather");
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") }), "weather-private");
    const link = screen.getByRole("link", { name: "在个人环境中管理" });
    expect(link.getAttribute("href")).toBe("/w/w1/personal-environment?mcp=weather");
    await user.click(link);
    await screen.findByRole("heading", { name: "个人默认环境" });
    expect((await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") }) as HTMLInputElement).value).toBe("weather-private");
    await user.click(screen.getByRole("tab", { name: /全部变量/ }));
    await user.type(await screen.findByRole("textbox", { name: label("GITHUB_TOKEN") }), "other-private");
    await user.click(screen.getByRole("tab", { name: "按 MCP 查看" }));
    await user.click(await screen.findByRole("button", { name: "保存并返回 weather" }));
    await screen.findByRole("link", { name: "在个人环境中管理" });
    expect(screen.getByTestId("location").textContent).toBe("/w/w1/connectors?connector=mcp%3Aweather");
    expect(saveEnvironmentVariable).toHaveBeenCalledTimes(1);
    expect(saveEnvironmentVariable).toHaveBeenCalledWith(expect.objectContaining({ key: "WEATHER_API_KEY", environmentId: "personal-u1", expectedRevision: 0 }));
    expect(deleteEnvironmentVariable).not.toHaveBeenCalled();
    expect(JSON.stringify(client.getQueryData(["environment-config", "variables", "personal-u1", "u1"]))).not.toContain("weather-private");
    await user.click(screen.getByRole("link", { name: "在个人环境中管理" }));
    await user.click(await screen.findByRole("tab", { name: /全部变量/ }));
    expect((await screen.findByRole("textbox", { name: label("GITHUB_TOKEN") }) as HTMLInputElement).value).toBe("other-private");
    expect(screen.getByTestId("location").textContent).not.toContain("private");
    expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存");
  });
  it("全部变量只保存编辑项，未填写的其他声明不阻止保存", async () => {
    mount(); const user = userEvent.setup();
    const row = await screen.findByRole("row", { name: /TEAM_TIMEZONE/ });
    await user.click(within(row).getByRole("button", { name: "修改" }));
    const input = screen.getByRole("textbox", { name: label("TEAM_TIMEZONE") });
    await user.clear(input); await user.type(input, "UTC");
    await user.click(screen.getByRole("button", { name: "保存变量" }));
    await waitFor(() => expect(values.find(variable => variable.key === "TEAM_TIMEZONE")?.binding).toEqual({ kind: "literal", value: "UTC" }));
    expect(saveEnvironmentVariable).toHaveBeenCalledTimes(1);
    expect(values.some(variable => variable.key === "WEATHER_API_KEY")).toBe(false);
    expect(screen.getAllByRole("button", { name: "保存变量" })).toHaveLength(1);
  });
  it("新增声明即时汇总，旧值不自动删除，实际使用方不会按前缀猜测", async () => {
    values.push(value("WEATHER_API_KEY"));
    const { client } = mount("/w/w1/personal-environment?mcp=weather");
    await screen.findByRole("button", { name: "保存并返回 weather" });
    const updated = makeAsset("weather", "WEATHER_REGION");
    await act(async () => client.setQueryData(["marketplace-asset", "weather", "u1"], updated));
    await screen.findByRole("textbox", { name: label("WEATHER_REGION") });
    await userEvent.setup().click(screen.getByRole("tab", { name: /全部变量/ }));
    const old = await screen.findByRole("row", { name: /WEATHER_API_KEY/ });
    expect(within(old).getByText("无当前 MCP 引用")).toBeTruthy();
    expect(deleteEnvironmentVariable).not.toHaveBeenCalled();
  });
  it("确认删除实际值而保留 MCP 声明，取消删除不发请求", async () => {
    values.push(value("WEATHER_API_KEY"));
    mount(); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "删除 WEATHER_API_KEY 的值" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "保留" }));
    expect(deleteEnvironmentVariable).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "删除 WEATHER_API_KEY 的值" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "删除值" }));
    await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") });
    expect(deleteEnvironmentVariable).toHaveBeenCalledExactlyOnceWith({ environmentId: "personal-u1", key: "WEATHER_API_KEY", expectedRevision: 1 });
  });
  it("批量部分失败后同步已保存项，重试只创建未完成项，整批完成才报成功", async () => {
    const { notify, client } = mount(); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "添加个人变量" }));
    const dialog = screen.getByRole("dialog", { name: "批量新增变量" });
    for (const [index, key] of ["FIRST", "SECOND"].entries()) {
      await user.type(within(dialog).getByRole("textbox", { name: `第 ${index + 1} 行变量名` }), key);
      await user.type(within(dialog).getByRole("textbox", { name: `第 ${index + 1} 行值` }), `${key}-private`);
    }
    failureKey = "SECOND";
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await within(dialog).findByRole("status");
    expect(notify.success).not.toHaveBeenCalled();
    expect((within(dialog).getByDisplayValue("SECOND-private") as HTMLInputElement).value).toBe("SECOND-private");
    expect(within(dialog).queryByDisplayValue("FIRST-private")).toBeNull();
    expect(client.getQueryData<EnvironmentVariable[]>(["environment-config", "variables", "personal-u1", "u1"])?.find(variable => variable.key === "FIRST")).toMatchObject({ revision: 1 });
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(vi.mocked(saveEnvironmentVariable).mock.calls.map(([input]) => input.key)).toEqual(["FIRST", "SECOND", "SECOND"]);
    expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存");
    expect(JSON.stringify(client.getQueryData(["environment-config", "variables", "personal-u1", "u1"]))).not.toContain("-private");
  });
  it("关闭部分失败的批量弹窗后不再声称被丢弃输入仍可重试", async () => {
    mount(); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "添加个人变量" }));
    const dialog = screen.getByRole("dialog", { name: "批量新增变量" });
    for (const [index, key] of ["FIRST", "SECOND"].entries()) {
      await user.type(within(dialog).getByRole("textbox", { name: `第 ${index + 1} 行变量名` }), key);
      await user.type(within(dialog).getByRole("textbox", { name: `第 ${index + 1} 行值` }), `${key}-private`);
    }
    failureKey = "SECOND";
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await within(dialog).findByRole("status");
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(values.some(variable => variable.key === "FIRST")).toBe(true);
    expect(screen.queryByDisplayValue("SECOND-private")).toBeNull();
  });
  it("存量引用仅在明确替换后写实际值，敏感值不回显", async () => {
    values.push(value("BASE"), { ...value("ALIAS"), binding: { kind: "envRef", key: "BASE" } });
    mount(); const user = userEvent.setup();
    const row = await screen.findByRole("row", { name: /ALIAS/ });
    expect(within(row).queryByRole("textbox")).toBeNull();
    expect(screen.queryByText("取值类型")).toBeNull();
    expect(saveEnvironmentVariable).not.toHaveBeenCalled();
    await user.click(within(row).getByRole("button", { name: "修改" }));
    await user.type(within(row).getByRole("textbox", { name: label("ALIAS") }), "new-private");
    await user.click(screen.getByRole("button", { name: "保存变量" }));
    await waitFor(() => expect(saveEnvironmentVariable).toHaveBeenCalledExactlyOnceWith({ environmentId: "personal-u1", key: "ALIAS", binding: { kind: "literal", value: "new-private" }, secret: true, expectedRevision: 1 }));
    expect(values.find(variable => variable.key === "BASE")).toBeTruthy();
    expect(screen.queryByText("new-private")).toBeNull();
  });
  it("新增变量中引用外观的文本仍保存为实际值", async () => {
    mount(); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "添加个人变量" }));
    const dialog = screen.getByRole("dialog", { name: "批量新增变量" });
    await user.type(within(dialog).getByRole("textbox", { name: "第 1 行变量名" }), "EXAMPLE");
    await user.type(within(dialog).getByRole("textbox", { name: "第 1 行值" }), "env.BASE");
    await user.click(within(dialog).getByRole("checkbox", { name: "第 1 行敏感值" }));
    expect(within(dialog).queryByRole("combobox")).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(saveEnvironmentVariable).toHaveBeenCalledExactlyOnceWith({ environmentId: "personal-u1", key: "EXAMPLE", binding: { kind: "literal", value: "env.BASE" }, secret: false, expectedRevision: 0 }));
  });
  it("身份变化使用独立个人环境查询，新用户不继承原用户草稿", async () => {
    const { client } = mount(); const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") }), "alice-private-draft");
    vi.mocked(getPersonalLogicalEnvironment).mockResolvedValue({ ...environment, id: "personal-u2", ownerUserId: "u2" });
    values = [value("BOB_TOKEN")];
    await act(async () => client.setQueryData(["auth", "me"], { userId: "u2", displayName: "Bob", workspaceMemberships: [], isAdmin: false }));
    await screen.findByRole("row", { name: /BOB_TOKEN/ });
    expect(screen.queryByDisplayValue("alice-private-draft")).toBeNull();
    expect((screen.getByRole("textbox", { name: label("WEATHER_API_KEY") }) as HTMLInputElement).value).toBe("");
    expect(client.getQueryData(["environment-config", "variables", "personal-u2", "u2"])).toEqual(values);
  });
  it("没有 MCP 需求时展示空态，个人已有值仍保留", async () => {
    assets = [];
    mount(); const user = userEvent.setup();
    await screen.findByRole("row", { name: /TEAM_TIMEZONE/ });
    await user.click(screen.getByRole("tab", { name: "按 MCP 查看" }));
    await screen.findByText("当前没有需要个人变量的 MCP");
    expect(screen.queryByText("此 MCP 已无变量需求或当前不可用")).toBeNull();
    expect(deleteEnvironmentVariable).not.toHaveBeenCalled();
    await user.click(screen.getByRole("tab", { name: /全部变量/ }));
    await screen.findByRole("row", { name: /TEAM_TIMEZONE/ });
  });
  it("MCP 原位保存失败保留输入并显示安全错误，重试后才提示成功", async () => {
    const { notify } = mount("/w/w1/connectors?connector=mcp%3Aweather");
    const user = userEvent.setup();
    const input = await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") });
    await user.type(input, "weather-private");
    failureKey = "WEATHER_API_KEY";
    await user.click(screen.getByRole("button", { name: "保存变量" }));
    const error = await screen.findByRole("alert");
    expect(error.textContent).not.toContain("offline");
    expect(error.textContent).toBeTruthy();
    expect((input as HTMLInputElement).value).toBe("weather-private");
    expect(notify.success).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "保存变量" }));
    await waitFor(() => expect(notify.success).toHaveBeenCalledOnce());
    expect(saveEnvironmentVariable).toHaveBeenCalledTimes(2);
    expect(screen.queryByRole("alert")).toBeNull();
  });
  it("按 MCP 保存部分成功时保留剩余输入，重试只写未完成项", async () => {
    assets[0].draft!.content = { mcpServers: { weather: { type: "remote_mcp", url: "https://example.test/mcp", auth: { type: "query" }, parameterBindings: { query: { api_key: { kind: "envRef", key: "WEATHER_API_KEY", secret: true }, region: { kind: "envRef", key: "WEATHER_REGION", secret: false } } } } } };
    const { client, notify } = mount("/w/w1/personal-environment?mcp=weather");
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") }), "weather-private");
    await user.type(screen.getByRole("textbox", { name: label("WEATHER_REGION") }), "Shanghai");
    failureKey = "WEATHER_REGION";
    await user.click(screen.getByRole("button", { name: "保存并返回 weather" }));
    const error = await screen.findByRole("alert");
    expect(error.textContent).toContain("已保存：WEATHER_API_KEY。其余修改仍保留，请重试。");
    expect((screen.getByRole("textbox", { name: label("WEATHER_REGION") }) as HTMLInputElement).value).toBe("Shanghai");
    expect(notify.success).not.toHaveBeenCalled();
    expect(JSON.stringify(client.getQueryData(["environment-config", "variables", "personal-u1", "u1"]))).not.toContain("weather-private");
    await user.click(screen.getByRole("button", { name: "保存并返回 weather" }));
    await screen.findByRole("link", { name: "在个人环境中管理" });
    expect(vi.mocked(saveEnvironmentVariable).mock.calls.map(([input]) => input.key)).toEqual(["WEATHER_API_KEY", "WEATHER_REGION", "WEATHER_REGION"]);
    expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存");
  });
  it("删除失败保留确认目标和服务端值，可按原修订重试", async () => {
    values.push(value("WEATHER_API_KEY"));
    vi.mocked(deleteEnvironmentVariable).mockRejectedValueOnce(new Error("private-delete-error"));
    const { notify } = mount(); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "删除 WEATHER_API_KEY 的值" }));
    const dialog = screen.getByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "删除值" }));
    const error = await within(dialog).findByRole("alert");
    expect(error.textContent).not.toContain("private-delete-error");
    expect(values.some(variable => variable.key === "WEATHER_API_KEY")).toBe(true);
    expect(notify.success).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "删除值" }));
    await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") });
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(deleteEnvironmentVariable).toHaveBeenCalledTimes(2);
    expect(deleteEnvironmentVariable).toHaveBeenLastCalledWith({ environmentId: "personal-u1", key: "WEATHER_API_KEY", expectedRevision: 1 });
  });
  it("不展示多余的编辑基本信息按钮，仅保留个人默认环境标题与变量保存入口", async () => {
    mount();
    expect(await screen.findByRole("button", { name: "保存变量" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "个人默认环境", level: 1 })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "编辑基本信息" })).toBeNull();
    expect(saveLogicalEnvironment).not.toHaveBeenCalled();
  });
  it("指定 MCP 读取失败时提供重试，恢复后才能填写", async () => {
    vi.mocked(getMarketplaceAsset).mockRejectedValueOnce(new Error("private-read-error"));
    mount("/w/w1/personal-environment?mcp=weather"); const user = userEvent.setup();
    await screen.findByText("此 MCP 已无变量需求或当前不可用");
    expect(screen.queryByRole("textbox", { name: label("WEATHER_API_KEY") })).toBeNull();
    expect(document.body.textContent).not.toContain("private-read-error");
    await user.click(screen.getByRole("button", { name: translate("zh-CN", "common.retry") }));
    await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") });
    expect(screen.queryByText("此 MCP 已无变量需求或当前不可用")).toBeNull();
  });
  it("搜索支持使用方名称和无匹配状态，清除后恢复列表与 URL", async () => {
    mount(); const user = userEvent.setup();
    const search = await screen.findByRole("textbox", { name: "搜索变量名称或 MCP" });
    await screen.findByRole("row", { name: /GITHUB_TOKEN/ });
    await user.type(search, "gitHub");
    expect(screen.getByRole("row", { name: /GITHUB_TOKEN/ })).toBeTruthy();
    expect(screen.queryByRole("row", { name: /WEATHER_API_KEY/ })).toBeNull();
    await user.clear(search); await user.type(search, "unknown-variable");
    await screen.findByText("没有匹配的环境变量");
    expect(screen.getByTestId("location").textContent).toContain("q=unknown-variable");
    await user.clear(search);
    await screen.findByRole("row", { name: /WEATHER_API_KEY/ });
    expect(screen.queryByText("没有匹配的环境变量")).toBeNull();
    expect(screen.getByTestId("location").textContent).toBe("/w/w1/personal-environment");
  });
  it("状态筛选区分已配置、未保存和无引用，全部状态清除 URL 参数", async () => {
    mount("/w/w1/personal-environment?status=missing"); const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") }), "private-draft");
    const select = async (name: string) => {
      await user.click(screen.getByRole("combobox", { name: "变量状态" }));
      await user.click(screen.getByRole("option", { name }));
    };
    expect(screen.queryByRole("row", { name: /TEAM_TIMEZONE/ })).toBeNull();
    await select("未保存");
    expect(screen.getByRole("row", { name: /WEATHER_API_KEY/ })).toBeTruthy();
    expect(screen.queryByRole("row", { name: /GITHUB_TOKEN/ })).toBeNull();
    await select(translate("zh-CN", "environment.bindings.ready"));
    expect(screen.getByRole("row", { name: /LEGACY_TOKEN/ })).toBeTruthy();
    expect(screen.queryByRole("row", { name: /WEATHER_API_KEY/ })).toBeNull();
    await select("无当前 MCP 引用");
    expect(screen.getByRole("row", { name: /TEAM_TIMEZONE/ })).toBeTruthy();
    expect(screen.queryByRole("row", { name: /GITHUB_TOKEN/ })).toBeNull();
    await select("全部状态");
    expect(screen.getByRole("row", { name: /GITHUB_TOKEN/ })).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toBe("/w/w1/personal-environment");
    expect(saveEnvironmentVariable).not.toHaveBeenCalled();
  });
  it("转到其他设置前提示内存草稿，继续编辑或确认离开均保留当前输入", async () => {
    const { router } = mount(); const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") }), "private-draft");
    await act(async () => { void router.navigate("/w/w1/settings"); });
    let dialog = await screen.findByRole("dialog", { name: "离开个人环境配置？" });
    expect(within(dialog).getByText("未保存输入仅在当前账号和工作区的内存中保留，刷新或退出后会丢失。")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: translate("zh-CN", "settings.settingsDraftNavigation.continueEditing") }));
    expect((screen.getByRole("textbox", { name: label("WEATHER_API_KEY") }) as HTMLInputElement).value).toBe("private-draft");
    await act(async () => { void router.navigate("/w/w1/settings"); });
    dialog = await screen.findByRole("dialog", { name: "离开个人环境配置？" });
    await user.click(within(dialog).getByRole("button", { name: "保留输入并离开" }));
    await screen.findByRole("heading", { name: "其他设置" });
    await act(async () => { void router.navigate("/w/w1/personal-environment"); });
    expect((await screen.findByRole("textbox", { name: label("WEATHER_API_KEY") }) as HTMLInputElement).value).toBe("private-draft");
    expect(saveEnvironmentVariable).not.toHaveBeenCalled();
  });
  it("操作列收口修改与取消、使用方左对齐截断且页头提示未保存项数", async () => {
    values.push(value("WEATHER_API_KEY"));
    assets = [makeAsset("maas-admin-openapi", "WEATHER_API_KEY")];
    mount(); const user = userEvent.setup();
    expect(await screen.findByRole("columnheader", { name: "操作" })).toBeTruthy();
    const row = screen.getByRole("row", { name: /WEATHER_API_KEY/ });
    const usageLink = within(row).getByRole("link", { name: /maas-admin-openapi/ });
    expect(usageLink.className).toContain("justify-start");
    expect(usageLink.className).toContain("text-console-action");
    expect(usageLink.getAttribute("title")).toBe("maas-admin-openapi");
    expect(usageLink.querySelector("span")?.className).toContain("truncate");

    await user.click(within(row).getByRole("button", { name: "修改" }));
    const input = within(row).getByRole("textbox", { name: label("WEATHER_API_KEY") });
    await user.type(input, "secret-v2");
    expect(screen.getByText("1 项未保存")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "保存变量" })).toHaveLength(1);

    await user.click(within(row).getByRole("button", { name: "取消" }));
    expect(within(row).queryByRole("textbox")).toBeNull();
    expect(within(row).getByRole("button", { name: "修改" })).toBeTruthy();
    expect(screen.queryByText("1 项未保存")).toBeNull();
  });
  it("筛选无匹配时支持一键清除筛选并恢复列表与 URL", async () => {
    mount("/w/w1/personal-environment?status=missing&q=nope"); const user = userEvent.setup();
    await screen.findByText("没有匹配的环境变量");
    await user.click(screen.getByRole("button", { name: "清除筛选" }));
    await screen.findByRole("row", { name: /TEAM_TIMEZONE/ });
    expect(screen.getByTestId("location").textContent).toBe("/w/w1/personal-environment");
  });
});

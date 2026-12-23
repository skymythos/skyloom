// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, Route, RouterProvider, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { PageColumn, PageFrame, PageHeader } from "../components/product/page";
import { SettingsDraftNavigationProvider } from "../components/settings-draft-navigation";
import * as api from "../lib/http-api";
import { skybotPersonalRunnerSettingsGet } from "../api/generated/platform-config/platform-config";
import { getKeyManagement, verifyKeyManagement, saveKeyManagement } from "../lib/llm-gateway-key-management-api";
import { deleteLLMGateway } from "../lib/http-api";
import type { LLMGateway } from "../lib/types";
import { MaaSGatewaySettingsPage } from "./maas-gateway-settings-page";

vi.mock("../api/generated/platform-config/platform-config", async original => ({
  ...await original<typeof import("../api/generated/platform-config/platform-config")>(),
  skybotPersonalRunnerSettingsGet: vi.fn(),
}));
vi.mock("../lib/llm-gateway-key-management-api", () => ({ getKeyManagement: vi.fn(), verifyKeyManagement: vi.fn(), saveKeyManagement: vi.fn() }));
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
vi.mock("../lib/http-api", async original => ({
  ...await original<typeof import("../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity, getLLMGateways: vi.fn(), getPlatformLLMCredentials: vi.fn(),
  getPlatformAgentModel: vi.fn(), getDeveloperAgentCLIProfiles: vi.fn(), discoverLLMGatewayModels: vi.fn(),
  saveLLMGateway: vi.fn(), deleteLLMGateway: vi.fn(), setPlatformLLMCredential: vi.fn(), getEmbeddingGateways: vi.fn(),
  getEmbeddingGatewayOptions: vi.fn(), getPlatformEmbeddingCredentials: vi.fn(), listPlatformKnowledgeModels: vi.fn(),
}));
const gateway: LLMGateway = {
  id: "platform", name: "LLM Gateway", baseUrl: "https://llm.example.test/v1", revision: 4, enabled: true, protocols: ["openai-responses"],
  models: [{ logicalName: "chat", providerId: "openai", modelId: "chat", supportedProtocols: ["openai-responses"], contextWindowTokens: 128000, maxOutputTokens: 8000, pricing: {} }],
};
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(skybotPersonalRunnerSettingsGet).mockResolvedValue({ code: "ok", info: "", data: { enabled: false, revision: 3 } });
  vi.mocked(getKeyManagement).mockResolvedValue({ gatewayId: "platform", enabled: false, configured: false, revision: 0, ready: 0, pending: 0, failed: 0 });
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "admin", platformRole: "admin", isAdmin: true } as never);
  vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
  vi.mocked(api.getPlatformLLMCredentials).mockImplementation(async id => [{ gatewayId: id ?? gateway.id, configured: true, revision: 3 }]);
  vi.mocked(api.getPlatformAgentModel).mockResolvedValue(null);
  vi.mocked(api.getDeveloperAgentCLIProfiles).mockResolvedValue([]);
  vi.mocked(api.discoverLLMGatewayModels).mockResolvedValue([]);
  vi.mocked(api.saveLLMGateway).mockImplementation(async input => {
    const saved = { ...input.gateway, revision: input.expectedRevision + 1 };
    const previous = await api.getLLMGateways();
    vi.mocked(api.getLLMGateways).mockResolvedValue([...previous.filter(value => value.id !== saved.id), saved]);
    return saved;
  });
  vi.mocked(api.setPlatformLLMCredential).mockImplementation(async input => ({ gatewayId: input.gatewayId, configured: true, revision: input.expectedRevision + 1 }));
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([]);
  vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: false, models: [] }, custom: { gatewayId: "embedding" } });
  vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([]);
  vi.mocked(deleteLLMGateway).mockResolvedValue();
});
afterEach(cleanup);
function Surface() {
  const location = useLocation();
  return <PageFrame><PageColumn variant="settings"><PageHeader title="MaaS Gateway" />
    <MaaSGatewaySettingsPage userId="admin" workspaceId="one" embedded />
    <output aria-label="location">{location.search}</output>
  </PageColumn></PageFrame>;
}
function mount(search = "?section=platform-ai-gateway") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  // 与 production 的 DataRouter "*" → App 内部 Routes 保持相同导航边界。
  const element = <SettingsDraftNavigationProvider><Routes><Route path="/w/one/settings" element={<Surface />} /></Routes></SettingsDraftNavigationProvider>;
  const router = createMemoryRouter([{ path: "*", element }], { initialEntries: [`/w/one/settings${search}`] });
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>);
  return { user: userEvent.setup(), router, client };
}
async function models() {
  await screen.findByRole("button", { name: "添加模型" });
}
async function addDraftModel(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "添加模型" }));
  await screen.findByText("未查询到可用模型，请手动添加模型信息。");
  await user.type(screen.getByLabelText("手动模型 ID"), "draft-model");
  await user.click(screen.getByRole("button", { name: "加入已选模型" }));
}
it("单网关摘要与模型目录同页展示，只有一组标题、状态和模型保存入口", async () => {
  mount(); await models();
  expect(screen.queryByRole("tablist", { name: "模型服务分类" })).toBeNull();
  expect(screen.queryByRole("tab", { name: "Embedding" })).toBeNull();
  expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  expect(screen.getAllByRole("heading", { name: "LLM Gateway" })).toHaveLength(1);
  expect(screen.getAllByRole("heading", { name: "模型目录" })).toHaveLength(1);
  expect(screen.getAllByText(gateway.baseUrl)).toHaveLength(1);
  expect(screen.getAllByText("已启用", { exact: true })).toHaveLength(1);
  expect(screen.getByRole("button", { name: "编辑网关 LLM Gateway" })).toBeTruthy();
  expect(screen.getAllByRole("button", { name: "保存配置" })).toHaveLength(1);
  expect(screen.queryByRole("tab", { name: "网关连接" })).toBeNull();
  expect(screen.queryByRole("tab", { name: "模型目录" })).toBeNull();
  expect(screen.queryByRole("combobox", { name: "所属网关" })).toBeNull();
  expect(screen.queryByRole("button", { name: "添加网关" })).toBeNull();
});
it("多个网关可按URL选择和切换，模型目录来自对应连接", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([gateway, { ...gateway, id: "other", name: "Other Gateway", baseUrl: "https://other.example.test/v1", models: [] }]);
  const { user, router } = mount();
  await models();
  const connection = screen.getByRole("combobox", { name: "网关连接" });
  await user.click(connection);
  await user.click(screen.getByRole("option", { name: "Other Gateway" }));
  await screen.findByRole("heading", { name: "Other Gateway" });
  expect(screen.getByText("https://other.example.test/v1")).toBeTruthy();
  expect(screen.queryByText("chat", { selector: "span" })).toBeNull();
  expect(router.state.location.search).toContain("gatewayId=other");
  await act(async () => router.navigate(-1));
  await screen.findByRole("heading", { name: "LLM Gateway" });
  expect(screen.getByText("chat", { selector: "span" })).toBeTruthy();
  expect(api.saveLLMGateway).not.toHaveBeenCalled();
});
it.each(["connections", "models"])("旧 %s 页签链接同时显示网关摘要和模型目录", async tab => {
  mount(`?section=platform-ai-gateway&gateway=llm&gatewayTab=${tab}&gatewayId=platform`);
  await models();
  expect(screen.getByText(gateway.baseUrl)).toBeTruthy();
  expect(screen.getByText("chat", { selector: "span" })).toBeTruthy();
  expect(screen.queryByRole("tab", { name: "模型目录" })).toBeNull();
});
it("模型草稿先保存或取消再编辑连接，避免两个保存动作覆盖同一版本", async () => {
  const { user } = mount(); await models(); await addDraftModel(user);
  const edit = screen.getByRole("button", { name: "编辑网关 LLM Gateway" });
  expect(edit.hasAttribute("disabled")).toBe(true);
  expect(screen.getByText("请先保存或取消模型修改，再编辑网关连接。")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "取消" }));
  expect(edit.hasAttribute("disabled")).toBe(false);
  await user.click(edit);
  expect(screen.getByRole("dialog", { name: "编辑网关" })).toBeTruthy();
});
it("失效网关旧链接不会静默替换，用户可查看当前唯一网关", async () => {
  const { user, router } = mount("?section=platform-ai-gateway&gatewayTab=models&gatewayId=missing");
  expect((await screen.findByRole("alert")).textContent).toContain("所选网关已不可用");
  expect(new URLSearchParams(router.state.location.search).get("gatewayId")).toBe("missing");
  expect(screen.queryByRole("button", { name: "添加模型" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "查看当前网关" }));
  await models();
  expect(new URLSearchParams(router.state.location.search).get("gatewayId")).toBe("platform");
  await act(async () => router.navigate(-1));
  await screen.findByRole("alert");
  await act(async () => router.navigate(1));
  await models();
  expect(screen.getByText(gateway.baseUrl)).toBeTruthy();
});
it.each([true, false])("模型列表有内容=%s时添加动作位于表后左侧，仍可发现并输入模型", async populated => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ ...gateway, models: populated ? gateway.models : [] }]);
  const { user } = mount(); await models();
  const list = screen.getByRole("group", { name: "已启用模型" });
  const add = within(list).getByRole("button", { name: "添加模型" });
  const table = within(list).getByRole("table");
  expect(table.compareDocumentPosition(add) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(add.parentElement?.classList.contains("mt-3")).toBe(true);
  expect(add.parentElement?.classList.contains("justify-start")).toBe(true);
  expect(add.closest("section")).toBe(table.closest("section"));
  await user.click(add);
  await screen.findByText("未查询到可用模型，请手动添加模型信息。");
  expect(api.discoverLLMGatewayModels).toHaveBeenCalledOnce();
  expect(screen.getByLabelText("手动模型 ID")).toBeTruthy();
});
it("未配置时才能添加唯一网关，保存后原地显示连接与空模型目录", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([]);
  const { user, client } = mount();
  await user.click(await screen.findByRole("button", { name: "添加网关" }));
  const form = within(screen.getByRole("dialog"));
  await user.type(form.getByLabelText("名称"), "Single Gateway");
  await user.type(form.getByLabelText("API Key"), "new-secret");
  await user.click(form.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.setPlatformLLMCredential).toHaveBeenCalled());
  expect(api.saveLLMGateway).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 0, gateway: expect.objectContaining({ name: "Single Gateway", enabled: true, models: [] }) }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(client.getQueryData<LLMGateway[]>(["admin", "llm-gateways"])).toHaveLength(1);
  await models();
  expect(screen.getByRole("heading", { name: "Single Gateway" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "添加网关" })).toBeNull();
});
it("同页编辑连接后模型保存使用更新后的名称和版本，不覆盖连接修改", async () => {
  const { user } = mount(); await models();
  await user.click(screen.getByRole("button", { name: "编辑网关 LLM Gateway" }));
  const form = within(screen.getByRole("dialog", { name: "编辑网关" }));
  await user.clear(form.getByLabelText("名称"));
  await user.type(form.getByLabelText("名称"), "Renamed Gateway");
  await user.click(form.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.getByRole("heading", { name: "Renamed Gateway" })).toBeTruthy();
  await addDraftModel(user);
  await user.click(screen.getByRole("checkbox", { name: "模型 draft-model 支持 OpenAI Responses" }));
  await user.type(screen.getByRole("spinbutton", { name: "模型 draft-model 上下文容量" }), "128000");
  await user.type(screen.getByRole("spinbutton", { name: "模型 draft-model 最大输出能力" }), "8192");
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.saveLLMGateway).toHaveBeenCalledTimes(2));
  expect(api.saveLLMGateway).toHaveBeenLastCalledWith(expect.objectContaining({ expectedRevision: 5, gateway: expect.objectContaining({ id: gateway.id, name: "Renamed Gateway", baseUrl: gateway.baseUrl }) }));
});
it("连接抽屉发钥保存失败后仅重试发钥配置", async () => {
  vi.mocked(verifyKeyManagement).mockResolvedValue({ gatewayId: gateway.id, enabled: true, configured: true, revision: 0, ready: 0, pending: 0, failed: 0 });
  vi.mocked(saveKeyManagement).mockRejectedValueOnce(new Error("save failed")).mockResolvedValueOnce({ gatewayId: gateway.id, enabled: true, configured: true, revision: 1, ready: 0, pending: 0, failed: 0 });
  const { user } = mount();
  await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
  const form = within(screen.getByRole("dialog"));
  await user.click(await form.findByRole("button", { name: /自动分配密钥/ }));
  await user.click(await form.findByRole("switch", { name: "为账号自动分配密钥" }));
  await user.type(form.getByLabelText("管理 API 地址"), "https://admin.example.test");
  await user.type(form.getByLabelText("管理 Token"), "admin-token");
  await user.click(form.getByRole("button", { name: /自动分配密钥/ }));
  await user.type(form.getByLabelText("名称"), " updated");
  await user.click(form.getByRole("button", { name: "保存配置" }));
  await form.findByRole("alert");
  expect(vi.mocked(verifyKeyManagement).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(api.saveLLMGateway).mock.invocationCallOrder[0]);
  await user.click(form.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(saveKeyManagement).toHaveBeenCalledTimes(2));
  expect(api.saveLLMGateway).toHaveBeenCalledTimes(1);
});
it.each([
  { previous: undefined, next: "member-1" },
  { previous: "member-1", next: "member-2" },
  { previous: "member-1", next: undefined },
])("ApiGo 连接抽屉保存固定发钥成员 $previous → $next", async ({ previous, next }) => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ ...gateway, catalogType: "apigo" }]);
  const status = {
    gatewayId: gateway.id, enabled: true, configured: true, revision: 4, provider: "apigo" as const,
    baseUrl: "https://openapi.apigo.ai", scope: "workspace-1", memberId: previous, ready: 0, pending: 0, failed: 0,
  };
  vi.mocked(getKeyManagement).mockResolvedValue(status);
  vi.mocked(verifyKeyManagement).mockResolvedValue({ ...status, memberId: next });
  vi.mocked(saveKeyManagement).mockImplementation(async () => {
    const updated = { ...status, memberId: next, revision: 5 };
    vi.mocked(getKeyManagement).mockResolvedValue(updated);
    return updated;
  });
  const { user } = mount();
  const openSettings = async () => {
    await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
    const drawer = within(screen.getByRole("dialog", { name: "编辑网关" }));
    await user.click(await drawer.findByRole("button", { name: /自动分配密钥/ }));
    return { drawer, member: await drawer.findByRole<HTMLInputElement>("textbox", { name: "固定发钥成员 ID（可选）" }) };
  };
  const { drawer, member } = await openSettings();
  expect(member.value).toBe(previous ?? "");
  expect(drawer.getByText("留空以使用已保存的 Token。")).toBeTruthy();
  if (previous) await user.clear(member);
  if (next) await user.type(member, ` ${next} `);
  const token = drawer.getByLabelText("管理 Token");
  expect(token.hasAttribute("required")).toBe(true);
  expect(drawer.getByText("修改或清空固定发钥成员后，请重新填写管理 Token。")).toBeTruthy();
  const save = drawer.getByRole("button", { name: "保存配置" });
  expect(save.hasAttribute("disabled")).toBe(true);
  expect(verifyKeyManagement).not.toHaveBeenCalled();
  await user.type(token, "fresh-management-token");
  expect(save.hasAttribute("disabled")).toBe(false);
  await user.click(save);
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "编辑网关" })).toBeNull());
  const expected = expect.objectContaining({ scope: "workspace-1", memberId: next, token: "fresh-management-token", expectedRevision: 4 });
  expect(verifyKeyManagement).toHaveBeenCalledTimes(1);
  expect(verifyKeyManagement).toHaveBeenCalledWith(expected);
  expect(saveKeyManagement).toHaveBeenCalledTimes(1);
  expect(saveKeyManagement).toHaveBeenCalledWith(expected);
  expect(api.saveLLMGateway).not.toHaveBeenCalled();

  const reopened = await openSettings();
  expect(reopened.member.value).toBe(next ?? "");
  expect((reopened.drawer.getByLabelText("管理 Token") as HTMLInputElement).value).toBe("");
});
it("更改地址时存量模型缺容量须先补全", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ ...gateway, models: [{ ...gateway.models[0], contextWindowTokens: undefined, maxOutputTokens: undefined }] }]);
  const { user } = mount();
  await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
  const form = within(screen.getByRole("dialog"));
  const url = form.getByLabelText("Gateway 地址");
  await user.clear(url);
  await user.type(url, "https://other.example.test/v1");
  await user.type(form.getByLabelText("API Key"), "new-key");
  expect(form.getByText("更改网关地址前，请先为已有模型补全有效的上下文和输出容量。")).toBeTruthy();
  expect(form.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
});
it("连接启禁保留模型与revision；新地址缺密钥不可提交，取消不写入", async () => {
  const { user, client } = mount();
  client.setQueryData(["thread-models", "existing-thread"], [gateway.models[0]]);
  await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
  const form = within(screen.getByRole("dialog"));
  await waitFor(() => expect((form.getByLabelText("API Key") as HTMLInputElement).disabled).toBe(false));
  await user.click(form.getByRole("switch", { name: "启用网关" }));
  await user.click(form.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.saveLLMGateway).toHaveBeenCalled());
  expect(api.saveLLMGateway).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 4, gateway: expect.objectContaining({ enabled: false, models: gateway.models }) }));
  expect(client.getQueryState(["thread-models", "existing-thread"])?.isInvalidated).toBe(true);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await user.click(screen.getByRole("button", { name: "编辑网关 LLM Gateway" }));
  const edit = within(screen.getByRole("dialog"));
  await user.clear(edit.getByLabelText("Gateway 地址"));
  await user.type(edit.getByLabelText("Gateway 地址"), "https://changed.example.test/v1");
  expect(edit.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
  await user.click(edit.getByRole("button", { name: "取消" }));
  expect(api.saveLLMGateway).toHaveBeenCalledTimes(1);
});
it.each(["revoked", "read-failed"])("既有网关凭据%s时同地址停用可独立保存元数据，失败保留草稿与CAS", async status => {
  if (status === "read-failed") vi.mocked(api.getPlatformLLMCredentials).mockRejectedValue(new Error("credential read failed"));
  else vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: false, revision: 3 }]);
  vi.mocked(api.saveLLMGateway).mockRejectedValueOnce(new Error("gateway conflict"));
  const { user } = mount();
  await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
  const drawer = screen.getByRole("dialog", { name: "编辑网关" });
  const form = within(drawer);
  if (status === "read-failed") await form.findByRole("alert");
  else await waitFor(() => expect((form.getByLabelText("API Key") as HTMLInputElement).disabled).toBe(false));
  await user.click(form.getByRole("switch", { name: "启用网关" }));
  const save = form.getByRole("button", { name: "保存配置" });
  expect(save.hasAttribute("disabled")).toBe(false);
  await user.click(save);
  await waitFor(() => expect(api.saveLLMGateway).toHaveBeenCalledOnce());
  await waitFor(() => expect(save.hasAttribute("disabled")).toBe(false));
  expect(drawer.isConnected).toBe(true);
  expect(form.getByRole("switch", { name: "启用网关" }).getAttribute("aria-checked")).toBe("false");
  await user.click(save);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.saveLLMGateway).toHaveBeenLastCalledWith(expect.objectContaining({ expectedRevision: 4, gateway: expect.objectContaining({ id: gateway.id, baseUrl: gateway.baseUrl, enabled: false, models: gateway.models }) }));
  expect(api.setPlatformLLMCredential).not.toHaveBeenCalled();
});
it("停用操作不绕过新建和修改地址所需的新密钥", async () => {
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: false, revision: 3 }]);
  const { user } = mount();
  await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
  let form = within(screen.getByRole("dialog"));
  await waitFor(() => expect((form.getByLabelText("API Key") as HTMLInputElement).disabled).toBe(false));
  await user.click(form.getByRole("switch", { name: "启用网关" }));
  await user.clear(form.getByLabelText("Gateway 地址"));
  await user.type(form.getByLabelText("Gateway 地址"), "https://new.example.test/v1");
  expect(form.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
  await user.click(form.getByRole("button", { name: "取消" }));
  cleanup();
  vi.mocked(api.getLLMGateways).mockResolvedValue([]);
  const empty = mount();
  await empty.user.click(await screen.findByRole("button", { name: "添加网关" }));
  form = within(screen.getByRole("dialog"));
  await user.type(form.getByLabelText("名称"), "Disabled new gateway");
  await user.click(form.getByRole("switch", { name: "启用网关" }));
  expect(form.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
  expect(api.saveLLMGateway).not.toHaveBeenCalled();
});
it("删除网关先保护关联模型，空网关删除带CAS且失败可重试", async () => {
  const empty = { ...gateway, id: "empty", name: "Empty", models: [], revision: 8 };
  vi.mocked(deleteLLMGateway).mockRejectedValueOnce(new Error("conflict"));
  const { user, client } = mount();
  await user.click(await screen.findByRole("button", { name: "删除网关 LLM Gateway" }));
  expect(screen.getByRole("button", { name: "删除网关" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getByText("该网关仍关联模型，请先在模型目录移除相关模型。")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "取消" }));
  await act(async () => {
    vi.mocked(api.getLLMGateways).mockResolvedValue([empty]);
    client.setQueryData(["admin", "llm-gateways"], [empty]);
  });
  await user.click(await screen.findByRole("button", { name: "删除网关 Empty" }));
  await user.click(screen.getByRole("button", { name: "删除网关" }));
  await screen.findByRole("alert");
  expect(deleteLLMGateway).toHaveBeenCalledWith({ gatewayId: "empty", expectedRevision: 8 });
  await user.click(screen.getByRole("button", { name: "删除网关" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(screen.queryByRole("button", { name: "删除网关 Empty" })).toBeNull();
});
it("删除请求期间更换账号不会移除新账号缓存中的同ID网关", async () => {
  const empty = { ...gateway, models: [] };
  vi.mocked(api.getLLMGateways).mockResolvedValue([empty]);
  let finish!: () => void;
  vi.mocked(deleteLLMGateway).mockImplementationOnce(() => new Promise<void>(resolve => { finish = resolve; }));
  const { user, client } = mount();
  await user.click(await screen.findByRole("button", { name: "删除网关 LLM Gateway" }));
  await user.click(screen.getByRole("button", { name: "删除网关" }));
  await waitFor(() => expect(deleteLLMGateway).toHaveBeenCalledOnce());
  const replacement = [{ ...empty, name: "Other account gateway", revision: 55 }];
  await act(async () => {
    client.setQueryData(["auth", "me"], { userId: "other-admin", platformRole: "admin", isAdmin: true });
    client.setQueryData(["admin", "llm-gateways"], replacement);
    finish();
  });
  await waitFor(() => expect(client.getMutationCache().getAll().some(value => value.state.status === "error")).toBe(true));
  expect(client.getQueryData(["admin", "llm-gateways"])).toEqual(replacement);
});
it("连接已保存但密钥失败时保留输入，重试沿用推进后的网关版本与原密钥CAS", async () => {
  vi.mocked(api.setPlatformLLMCredential).mockRejectedValueOnce(new Error("key conflict"));
  const { user, client } = mount();
  await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
  const form = within(screen.getByRole("dialog"));
  const key = form.getByLabelText("API Key") as HTMLInputElement;
  await waitFor(() => expect(key.disabled).toBe(false));
  await user.type(key, "replacement-secret");
  await act(async () => client.setQueryData(["admin", "llm-credentials", gateway.id], [{ gatewayId: gateway.id, configured: true, revision: 99 }]));
  await user.click(form.getByRole("button", { name: "保存配置" }));
  await form.findByRole("alert");
  expect(key.value).toBe("replacement-secret");
  await user.click(form.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.setPlatformLLMCredential).toHaveBeenCalledTimes(2));
  expect(api.saveLLMGateway).not.toHaveBeenCalled();
  expect(api.setPlatformLLMCredential).toHaveBeenLastCalledWith({ gatewayId: gateway.id, apiKey: "replacement-secret", expectedRevision: 3 });
});
it("编辑旧 Auto 网关时选中自定义，重命名保留连接类型和现有凭据", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ ...gateway, catalogType: "auto" }]);
  const { user } = mount();
  await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
  const form = within(screen.getByRole("dialog"));
  expect(form.queryByRole("radio", { name: "Auto" })).toBeNull();
  expect(form.getByRole("radio", { name: "自定义" }).getAttribute("aria-checked")).toBe("true");
  await user.type(form.getByLabelText("名称"), " renamed");
  await user.click(form.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.saveLLMGateway).toHaveBeenCalledWith(expect.objectContaining({
    gateway: expect.objectContaining({ id: gateway.id, baseUrl: gateway.baseUrl, catalogType: "auto", name: "LLM Gateway renamed" }),
  })));
  expect(api.setPlatformLLMCredential).not.toHaveBeenCalled();
});

it("网关编辑抽屉随地址变化展示完整的协议请求地址", async () => {
  const { user } = mount();
  await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
  const form = within(screen.getByRole("dialog"));
  const address = form.getByLabelText("Gateway 地址");
  await user.clear(address);
  await user.type(address, "https://gateway.example.test/v1/");
  for (const path of ["responses", "messages", "chat/completions"]) {
    expect(form.getByText(`https://gateway.example.test/v1/${path}`)).toBeTruthy();
  }
  await user.clear(address);
  expect(form.queryByText("请求地址预览，协议支持以网关为准。")).toBeNull();
  expect(api.saveLLMGateway).not.toHaveBeenCalled();
});

it("地址保存后密钥失败仍要求新Key，清空或切来源不能复用旧凭据", async () => {
  vi.mocked(api.setPlatformLLMCredential).mockRejectedValueOnce(new Error("key conflict"));
  const { user } = mount();
  await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
  const form = within(screen.getByRole("dialog"));
  const key = form.getByLabelText("API Key") as HTMLInputElement;
  await waitFor(() => expect(key.disabled).toBe(false));
  await user.clear(form.getByLabelText("Gateway 地址"));
  await user.type(form.getByLabelText("Gateway 地址"), "https://new.example.test/v1");
  await user.type(key, "replacement-secret");
  const reads = vi.mocked(api.getPlatformLLMCredentials).mock.calls.length;
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: gateway.id, configured: true, revision: 99 }]);
  await user.click(form.getByRole("button", { name: "保存配置" }));
  await form.findByRole("alert");
  expect(vi.mocked(api.getPlatformLLMCredentials).mock.calls.length).toBeGreaterThan(reads);
  expect(form.getByText("连接地址已保存，仍需填写并保存新 API Key。已保存的连接不会回滚。")).toBeTruthy();
  await user.clear(key); await user.type(form.getByLabelText("名称"), " renamed");
  expect(form.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
  await user.click(form.getByRole("switch", { name: "启用网关" }));
  expect(form.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
  await user.click(form.getByRole("switch", { name: "启用网关" }));
  await user.click(form.getByRole("radio", { name: "ApiGo" }));
  await user.click(form.getByRole("radio", { name: "自定义" }));
  expect(screen.queryByRole("dialog", { name: "放弃未保存的设置？" })).toBeNull();
  await user.click(form.getByRole("button", { name: "保存配置" }));
  expect(api.saveLLMGateway).toHaveBeenCalledTimes(1);
  await user.type(key, "retried-secret");
  await user.click(form.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.saveLLMGateway).toHaveBeenLastCalledWith(expect.objectContaining({ expectedRevision: 5 }));
  expect(api.setPlatformLLMCredential).toHaveBeenLastCalledWith({ gatewayId: gateway.id, apiKey: "retried-secret", expectedRevision: 3 });
});
it.each(["escape", "outside"])("dirty连接抽屉通过%s关闭先确认，继续编辑恢复焦点，确认后回到入口", async method => {
  const { user } = mount();
  const trigger = await screen.findByRole("button", { name: "编辑网关 LLM Gateway" });
  await user.click(trigger);
  const name = within(screen.getByRole("dialog")).getByLabelText("名称") as HTMLInputElement;
  await user.type(name, " Draft");
  if (method === "escape") await user.keyboard("{Escape}");
  else await user.click(document.querySelector('[data-slot="drawer-overlay"]')!);
  await screen.findByRole("dialog", { name: "放弃未保存的设置？" });
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "放弃未保存的设置？" })).toBeNull());
  expect(name.value).toBe("LLM Gateway Draft");
  await waitFor(() => expect(document.activeElement).toBe(name));
  await user.keyboard("{Escape}");
  await user.click(within(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).getByRole("button", { name: "继续编辑" }));
  await waitFor(() => expect(document.activeElement).toBe(name));
  await user.keyboard("{Escape}");
  await user.click(within(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).getByRole("button", { name: "放弃修改并离开" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(api.saveLLMGateway).not.toHaveBeenCalled();
});
it("连接保存挂起时Escape和点击外部都不能关闭或打开丢弃确认", async () => {
  let finish!: (value: LLMGateway) => void;
  vi.mocked(api.saveLLMGateway).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  const { user } = mount();
  await user.click(await screen.findByRole("button", { name: "编辑网关 LLM Gateway" }));
  const drawer = screen.getByRole("dialog", { name: "编辑网关" });
  await user.type(within(drawer).getByLabelText("名称"), " Saved");
  const save = within(drawer).getByRole("button", { name: "保存配置" });
  await waitFor(() => expect(save.hasAttribute("disabled")).toBe(false));
  await user.click(save);
  await waitFor(() => expect(api.saveLLMGateway).toHaveBeenCalledOnce());
  await user.keyboard("{Escape}");
  await user.click(document.querySelector('[data-slot="drawer-overlay"]')!);
  expect(screen.queryByRole("dialog", { name: "放弃未保存的设置？" })).toBeNull();
  expect(drawer.isConnected).toBe(true);
  expect(within(drawer).getByRole("button", { name: "取消" }).hasAttribute("disabled")).toBe(true);
  await act(async () => finish({ ...gateway, name: "LLM Gateway Saved", revision: 5 }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});
it("空网关已有未保存模型草稿时也不能删除连接", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ ...gateway, models: [] }]);
  const { user } = mount(); await models(); await addDraftModel(user);
  await user.click(screen.getByRole("button", { name: "删除网关 LLM Gateway" }));
  expect(screen.getByRole("button", { name: "删除网关" }).hasAttribute("disabled")).toBe(true);
  expect(deleteLLMGateway).not.toHaveBeenCalled();
});
it("语言模型页面不会挂载原 Embedding 配置", async () => {
  mount(); await models();
  expect(api.getEmbeddingGateways).not.toHaveBeenCalled();
  expect(api.getPlatformEmbeddingCredentials).not.toHaveBeenCalled();
  expect(screen.queryByRole("tab")).toBeNull();
});

it.each(["?section=platform-knowledge&knowledgeTab=embedding", "?section=platform-embedding", "?section=platform-ai-gateway&gateway=embedding"])("语言模型有草稿时进入%s必须先确认离开", async search => {
  const { user, router } = mount(); await models(); await addDraftModel(user);
  await act(async () => router.navigate(`/w/one/settings${search}`));
  expect(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).toBeTruthy();
  expect(screen.getByText("draft-model", { selector: "span" })).toBeTruthy();
  expect(router.state.location.search).toBe("?section=platform-ai-gateway");
});

it("MaaS Gateway 页面不再显示本机设备配置", async () => {
  mount();
  await screen.findByRole("heading", { name: gateway.name });
  expect(screen.queryByRole("switch", { name: "允许使用个人模型资源" })).toBeNull();
  expect(skybotPersonalRunnerSettingsGet).not.toHaveBeenCalled();
});

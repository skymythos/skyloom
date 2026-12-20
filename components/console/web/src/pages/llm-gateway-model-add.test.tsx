// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { discoverLLMGatewayModels, getLLMGateways, saveLLMGateway, setPlatformLLMCredential } from "../lib/http-api";
import type { LLMGatewayDiscoveredModel } from "../lib/types";
import { verifyKeyManagement, saveKeyManagement } from "../lib/llm-gateway-key-management-api";
import { LLMGatewaySettingsPage } from "./llm-gateway-settings-page";

vi.mock("../lib/llm-gateway-key-management-api", () => ({ getKeyManagement: vi.fn().mockResolvedValue({ enabled: false, configured: false, revision: 0, ready: 0, pending: 0, failed: 0 }), verifyKeyManagement: vi.fn(), saveKeyManagement: vi.fn() }));
vi.mock("../lib/assistant-runtime-settings-api", () => ({
  getAssistantRuntimeSettings: vi.fn().mockResolvedValue({ turnTimeoutMinutes: 15, defaultMinutes: 15, minMinutes: 1, maxMinutes: 60, revision: 0 }),
  saveAssistantRuntimeSettings: vi.fn(),
}));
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
vi.mock("../lib/http-api", () => ({
  getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "admin-1", platformRole: "admin", isSystemAdmin: true, workspaceMemberships: [] }),
  getLLMGateways: vi.fn().mockResolvedValue([]),
  getPlatformAgentModel: vi.fn().mockResolvedValue(null),
  getPlatformLLMCredentials: vi.fn().mockResolvedValue([]),
  getDeveloperAgentCLIProfiles: vi.fn().mockResolvedValue([]),
  discoverLLMGatewayModels: vi.fn(),
  saveLLMGateway: vi.fn(),
  setPlatformLLMCredential: vi.fn(),
  configureDeveloperAgentCLIProfile: vi.fn(),
  selectPlatformAgentModel: vi.fn(),
}));

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(getLLMGateways).mockResolvedValue([]);
  vi.mocked(discoverLLMGatewayModels).mockReset();
  vi.mocked(saveLLMGateway).mockImplementation(async ({ gateway }) => ({ ...gateway, revision: 1 }));
  vi.mocked(setPlatformLLMCredential).mockResolvedValue({ gatewayId: "platform", configured: true, revision: 1 });
});
afterEach(cleanup);

async function setupPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const view = render(<QueryClientProvider client={client}><LLMGatewaySettingsPage embedded /></QueryClientProvider>);
  const user = userEvent.setup();
  await screen.findByLabelText("LLM Gateway Key");
  await user.click(screen.getByRole("radio", { name: "自建 LLM Gateway" }));
  const url = screen.getByLabelText("LLM Gateway 地址");
  await user.clear(url);
  await user.type(url, "https://draft.example.com/v1");
  await user.type(screen.getByLabelText("LLM Gateway Key"), "draft-key");
  return { user, client, view };
}

function deferredModels() {
  let resolve!: (models: LLMGatewayDiscoveredModel[]) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<LLMGatewayDiscoveredModel[]>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

describe("添加模型统一发现与手动填写", () => {
  it("点击添加自动查询当前草稿，不保存连接或 Key", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "auto-model" }]);
    const { user } = await setupPage();
    expect(screen.queryByRole("button", { name: "查询模型" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await screen.findByRole("checkbox", { name: "选择候选模型 auto-model" });
    expect(document.activeElement).toBe(screen.getByLabelText("搜索模型"));
    expect(discoverLLMGatewayModels).toHaveBeenCalledExactlyOnceWith({ gatewayId: undefined, baseUrl: "https://draft.example.com/v1", apiKey: "draft-key", catalogType: "custom" });
    expect(saveLLMGateway).not.toHaveBeenCalled();
    expect(setPlatformLLMCredential).not.toHaveBeenCalled();
    expect(screen.getAllByRole("button", { name: "保存配置" })).toHaveLength(1);
    await user.click(screen.getByRole("checkbox", { name: "选择候选模型 auto-model" }));
    await user.click(screen.getByRole("button", { name: /添加已选/ }));
    expect(document.activeElement).toBe(await screen.findByRole("button", { name: "编辑模型 auto-model" }));
  });

  it("新模型必须填写两个容量字段，错误与输入关联", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "missing", supportedProtocols: ["openai-responses"] }]);
    const { user } = await setupPage();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await user.click(await screen.findByRole("checkbox", { name: "选择候选模型 missing" }));
    await user.click(screen.getByRole("button", { name: /添加已选/ }));
    const context = screen.getByRole("spinbutton", { name: "模型 missing 上下文容量" });
    const output = screen.getByRole("spinbutton", { name: "模型 missing 最大输出能力" });
    expect(context.getAttribute("aria-invalid")).toBe("true");
    expect(document.getElementById(context.getAttribute("aria-describedby")!)?.textContent).toContain("正整数");
    expect(screen.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
    await user.type(context, "128000");
    expect(output.getAttribute("aria-invalid")).toBe("true");
    await user.type(output, "128001");
    expect(output.getAttribute("aria-invalid")).toBe("true");
    expect(document.getElementById(output.getAttribute("aria-describedby")!)?.textContent).toContain("不能超过");
    expect(screen.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
    await user.clear(output);
    await user.type(output, "8192");
    expect(screen.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(false);
  });

  it("发钥配置先验证，网关和凭据保存后再保存；失败重试不重写网关", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "ready", contextWindowTokens: 128000, maxOutputTokens: 8192, supportedProtocols: ["openai-responses"] }]);
    vi.mocked(verifyKeyManagement).mockResolvedValue({ gatewayId: "platform", enabled: true, configured: true, revision: 0, ready: 0, pending: 0, failed: 0 });
    vi.mocked(saveKeyManagement).mockRejectedValueOnce(new Error("save failed")).mockResolvedValueOnce({ gatewayId: "platform", enabled: true, configured: true, revision: 1, ready: 0, pending: 0, failed: 0 });
    const { user } = await setupPage();
    await user.click(screen.getByRole("button", { name: /^自动分配密钥/ }));
    await user.click(await screen.findByRole("switch", { name: "为账号自动分配密钥" }));
    await user.type(screen.getByLabelText("管理 API 地址"), "https://admin.example.com");
    await user.type(screen.getByLabelText("管理 Token"), "admin-token");
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await user.click(await screen.findByRole("checkbox", { name: "选择候选模型 ready" }));
    await user.click(screen.getByRole("button", { name: /添加已选/ }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveKeyManagement).toHaveBeenCalledTimes(1));
    expect(vi.mocked(verifyKeyManagement).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(saveLLMGateway).mock.invocationCallOrder[0]);
    expect(vi.mocked(setPlatformLLMCredential).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(saveKeyManagement).mock.invocationCallOrder[0]);
    await waitFor(() => expect(screen.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(false));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(saveKeyManagement).toHaveBeenCalledTimes(2));
    expect(saveLLMGateway).toHaveBeenCalledTimes(1);
    expect(setPlatformLLMCredential).toHaveBeenCalledTimes(1);
  });

  it("搜索无结果后继续输入并可独立手动添加", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([{ modelId: "auto-model" }]);
    const { user } = await setupPage();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await screen.findByRole("checkbox", { name: "选择候选模型 auto-model" });
    const search = screen.getByLabelText("搜索模型");
    await user.type(search, "missing-model");
    expect(document.activeElement).toBe(search);
    expect((search as HTMLInputElement).value).toBe("missing-model");
    expect(screen.getByText("匹配 0 / 共 1 个候选")).toBeTruthy();
    await user.clear(search);
    await user.type(search, "auto");
    expect(screen.getByText("匹配 1 / 共 1 个候选")).toBeTruthy();
    expect(document.activeElement).toBe(search);
    const manual = screen.getByLabelText("手动模型 ID");
    expect((manual as HTMLInputElement).value).toBe("");
    await user.type(manual, "team/custom");
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("row", { name: "模型 team/custom 配置" })).toBeTruthy();
  });

  it("查询为空时手动填写模型并在最外层保存全部信息", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([]);
    const { user } = await setupPage();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await screen.findByText("未查询到可用模型，请手动添加模型信息。");
    const manual = screen.getByLabelText("手动模型 ID");
    expect(document.activeElement).toBe(manual);
    await user.type(manual, " team/manual-model ");
    await user.keyboard("{Enter}");
    expect(document.activeElement).toBe(await screen.findByRole("button", { name: "编辑模型 team/manual-model" }));
    await user.click(screen.getByRole("checkbox", { name: "模型 team/manual-model 支持 OpenAI Responses" }));
    await user.type(screen.getByRole("spinbutton", { name: "模型 team/manual-model 上下文容量" }), "128000");
    await user.type(screen.getByRole("spinbutton", { name: "模型 team/manual-model 最大输出能力" }), "8000");
    await user.type(screen.getByRole("textbox", { name: "模型 team/manual-model 输入价格" }), "2.5");
    expect(saveLLMGateway).not.toHaveBeenCalled();
    expect(setPlatformLLMCredential).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(setPlatformLLMCredential).toHaveBeenCalledOnce());
    expect(saveLLMGateway).toHaveBeenCalledWith({ gateway: expect.objectContaining({ baseUrl: "https://draft.example.com/v1", models: [expect.objectContaining({ modelId: "team/manual-model", supportedProtocols: ["openai-responses"], contextWindowTokens: 128000, maxOutputTokens: 8000, pricing: { inputUsdPerMillion: 2.5 } })] }), expectedRevision: 0 });
    expect(setPlatformLLMCredential).toHaveBeenCalledWith({ gatewayId: "platform", apiKey: "draft-key", expectedRevision: 0 });
  });

  it.each(["gateway.discovery_failed", "gateway.discovery_unauthorized"])("%s 后显示错误并允许手动添加，保留连接草稿", async (code) => {
    vi.mocked(discoverLLMGatewayModels).mockRejectedValue(Object.assign(new Error("private upstream diagnostic"), { code }));
    const { user } = await setupPage();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    const manual = await screen.findByLabelText("手动模型 ID");
    expect(screen.getByRole("alert").textContent).toContain("可手动添加模型信息");
    expect(screen.queryByText(/private upstream diagnostic/)).toBeNull();
    expect((screen.getByLabelText("LLM Gateway Key") as HTMLInputElement).value).toBe("draft-key");
    await user.type(manual, "fallback-model");
    await user.click(screen.getByRole("button", { name: "加入已选模型" }));
    await screen.findByRole("row", { name: "模型 fallback-model 配置" });
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
    expect(saveLLMGateway).not.toHaveBeenCalled();
  });

  it("未填写有效地址时可先手动添加，不发无效查询", async () => {
    const { user } = await setupPage();
    await user.clear(screen.getByLabelText("LLM Gateway 地址"));
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await user.type(await screen.findByLabelText("手动模型 ID"), "offline-model");
    await user.click(screen.getByRole("button", { name: "加入已选模型" }));
    expect(discoverLLMGatewayModels).not.toHaveBeenCalled();
    expect(screen.getByRole("row", { name: "模型 offline-model 配置" })).toBeTruthy();
  });

  it("手动输入阻止非法或重复 ID，查询失败不能使用旧候选", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([{ id: "saved", name: "Gateway", baseUrl: "https://saved.example.com", revision: 1, protocols: ["openai-responses"], models: [{ logicalName: "selected", modelId: "selected-model", providerId: "openai", protocol: "openai-responses", pricing: {} }] }]);
    vi.mocked(discoverLLMGatewayModels).mockRejectedValue(new Error("unavailable"));
    const { user } = await setupPage();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    const manual = await screen.findByLabelText("手动模型 ID");
    await user.type(manual, "selected-model");
    expect(screen.getByText("此模型已在已选模型中。")).toBeTruthy();
    expect((screen.getByRole("button", { name: "加入已选模型" }) as HTMLButtonElement).disabled).toBe(true);
    await user.clear(manual);
    await user.type(manual, "invalid model");
    expect(manual.getAttribute("aria-invalid")).toBe("true");
    await user.keyboard("{Enter}");
    expect(screen.queryByRole("row", { name: "模型 invalid model 配置" })).toBeNull();
    expect(screen.queryByRole("checkbox", { name: /选择候选模型/ })).toBeNull();
  });

  it.each(["success", "error"])("关闭添加后忽略旧查询的 %s，重新添加发起新查询", async (outcome) => {
    const old = deferredModels();
    vi.mocked(discoverLLMGatewayModels).mockReturnValueOnce(old.promise).mockResolvedValueOnce([{ modelId: "new-model" }]);
    const { user } = await setupPage();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    expect(screen.getByRole("status").textContent).toBe("正在查询可用模型…");
    expect(screen.queryByLabelText("手动模型 ID")).toBeNull();
    await user.click(screen.getByRole("button", { name: "返回已选模型" }));
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await screen.findByRole("checkbox", { name: "选择候选模型 new-model" });
    await act(async () => { if (outcome === "success") old.resolve([{ modelId: "obsolete-model" }]); else old.reject(new Error("obsolete failure")); });
    expect(screen.getByRole("checkbox", { name: "选择候选模型 new-model" })).toBeTruthy();
    expect(screen.queryByRole("checkbox", { name: "选择候选模型 obsolete-model" })).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it.each(["LLM Gateway 地址", "LLM Gateway Key"])("修改%s后新查询使用新输入，旧响应不覆盖", async (field) => {
    const old = deferredModels();
    vi.mocked(discoverLLMGatewayModels).mockReturnValueOnce(old.promise).mockResolvedValueOnce([{ modelId: "new-connection-model" }]);
    const { user } = await setupPage();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await user.clear(screen.getByLabelText(field));
    await user.type(screen.getByLabelText(field), field.includes("地址") ? "https://new.example.com/v1" : "new-key");
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await screen.findByRole("checkbox", { name: "选择候选模型 new-connection-model" });
    expect(discoverLLMGatewayModels).toHaveBeenLastCalledWith(expect.objectContaining(field.includes("地址") ? { baseUrl: "https://new.example.com/v1" } : { apiKey: "new-key" }));
    await act(async () => old.resolve([{ modelId: "old-connection-model" }]));
    expect(screen.queryByRole("checkbox", { name: "选择候选模型 old-connection-model" })).toBeNull();
  });

  it("取消慢查询后可保存已有有效草稿，不等待旧请求", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([{ id: "saved", name: "Gateway", baseUrl: "https://saved.example.com", revision: 1, protocols: ["openai-responses"], models: [{ logicalName: "ready", modelId: "ready-model", providerId: "openai", supportedProtocols: ["openai-responses"], contextWindowTokens: 128000, maxOutputTokens: 8000, pricing: {} }] }]);
    const old = deferredModels();
    vi.mocked(discoverLLMGatewayModels).mockReturnValue(old.promise);
    const { user } = await setupPage();
    const save = screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement;
    await waitFor(() => expect(save.disabled).toBe(false));
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    expect(save.disabled).toBe(true);
    await user.click(screen.getByRole("button", { name: "返回已选模型" }));
    expect(save.disabled).toBe(false);
    await act(async () => old.resolve([]));
  });

  it("分区往返退出旧查询，重新添加可继续查询", async () => {
    const old = deferredModels();
    vi.mocked(discoverLLMGatewayModels).mockReturnValueOnce(old.promise).mockResolvedValueOnce([{ modelId: "resumed-model" }]);
    const { user, client, view } = await setupPage();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    view.rerender(<QueryClientProvider client={client}><LLMGatewaySettingsPage embedded section="chat-agent" /></QueryClientProvider>);
    view.rerender(<QueryClientProvider client={client}><LLMGatewaySettingsPage embedded section="gateway" /></QueryClientProvider>);
    expect(screen.queryByText("正在查询可用模型…")).toBeNull();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await screen.findByRole("checkbox", { name: "选择候选模型 resumed-model" });
    await act(async () => old.resolve([{ modelId: "old-section-model" }]));
    expect(screen.queryByRole("checkbox", { name: "选择候选模型 old-section-model" })).toBeNull();
  });

  it("切换账号后忽略旧查询，退出旧账号的查询状态", async () => {
    const old = deferredModels();
    vi.mocked(discoverLLMGatewayModels).mockReturnValue(old.promise);
    const { user, client } = await setupPage();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await act(async () => { client.setQueryData(["auth", "me"], { userId: "admin-2", platformRole: "admin", isSystemAdmin: true }); });
    expect(await screen.findByRole("button", { name: "添加模型" })).toBeTruthy();
    expect(screen.queryByText("正在查询可用模型…")).toBeNull();
    await act(async () => old.resolve([{ modelId: "old-owner-model" }]));
    expect(screen.queryByRole("checkbox", { name: "选择候选模型 old-owner-model" })).toBeNull();
  });

  it("键盘手动加入后的再次 Enter 不会删除模型", async () => {
    vi.mocked(discoverLLMGatewayModels).mockResolvedValue([]);
    const { user } = await setupPage();
    await user.click(screen.getByRole("button", { name: "添加模型" }));
    await user.type(await screen.findByLabelText("手动模型 ID"), "keyboard-model");
    await user.keyboard("{Enter}{Enter}");
    expect(screen.getByRole("row", { name: "模型 keyboard-model 配置" })).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "编辑模型 keyboard-model" }));
    expect(saveLLMGateway).not.toHaveBeenCalled();
  });
});

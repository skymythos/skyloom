// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, Outlet, RouterProvider } from "react-router-dom";
import { SettingsDraftNavigationProvider } from "../components/settings-draft-navigation";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { LLMGatewaySettingsPage } from "./llm-gateway-settings-page";
import { createQueryClient } from "../lib/query-feedback";
import { configureDeveloperAgentCLIProfile, getDeveloperAgentCLIProfiles, getLLMGateways, selectPlatformAgentModel } from "../lib/http-api";
import type { DeveloperAgentCLIProfile, LLMGateway } from "../lib/types";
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
  getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "admin", isAdmin: true, platformRole: "admin", workspaceMemberships: [] }),
  getLLMGateways: vi.fn(), getDeveloperAgentCLIProfiles: vi.fn(),
  getPlatformAgentModel: vi.fn().mockResolvedValue(null), getPlatformLLMCredentials: vi.fn().mockResolvedValue([]),
  configureDeveloperAgentCLIProfile: vi.fn(), selectPlatformAgentModel: vi.fn(),
  discoverLLMGatewayModels: vi.fn(), saveLLMGateway: vi.fn(), setPlatformLLMCredential: vi.fn(),
}));
vi.mock("../lib/memory-distillation-api", () => ({ getMemoryDistillation: vi.fn() }));
vi.mock("../lib/assistant-runtime-settings-api", () => ({
  getAssistantRuntimeSettings: vi.fn().mockResolvedValue({ turnTimeoutMinutes: 15, defaultMinutes: 15, minMinutes: 1, maxMinutes: 60, revision: 0 }),
  saveAssistantRuntimeSettings: vi.fn(),
}));
const gateway: LLMGateway = {
  id: "gateway", name: "Gateway", baseUrl: "https://gateway.example.com", protocols: ["openai-responses"], revision: 4,
  models: ["coding", "fast"].map((logicalName) => ({ logicalName, modelId: logicalName, providerId: "openai", protocol: "openai-responses", supportedProtocols: ["openai-responses"], pricing: {} })),
};
const profiles: DeveloperAgentCLIProfile[] = ["codex", "pi", "claude"].map((cliId, index) => ({
  cliId, requiresTokenCapacities: cliId === "pi", displayName: `${cliId} CLI`, supportedProtocols: ["openai-responses"], enabled: true,
  gatewayId: gateway.id, model: "coding", revision: index + 2, status: "available",
}));
function renderCLI() {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const queryClient = createQueryClient({ notify });
  queryClient.setDefaultOptions({ queries: { retry: false } });
  const view = render(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="agent-cli" /></QueryClientProvider>);
  return { ...view, queryClient, notify };
}
async function chooseFast(user: ReturnType<typeof userEvent.setup>, cliId: string) {
  await user.click(await screen.findByRole("combobox", { name: `${cliId} CLI 模型` }));
  await user.click(screen.getByRole("option", { name: "fast · Gateway" }));
}
function row(cliId: string) { return screen.getByRole("article", { name: `${cliId} CLI` }); }
function savedProfile(cliId: string): DeveloperAgentCLIProfile {
  const profile = profiles.find((value) => value.cliId === cliId)!;
  return { ...profile, model: "fast", revision: profile.revision + 1 };
}
beforeEach(() => {
  vi.mocked(getLLMGateways).mockResolvedValue([gateway]);
  vi.mocked(getDeveloperAgentCLIProfiles).mockResolvedValue(profiles);
  vi.mocked(configureDeveloperAgentCLIProfile).mockImplementation(async (input) => ({
    ...profiles.find((profile) => profile.cliId === input.cliId)!, ...input, revision: input.expectedRevision + 1,
  }));
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });
describe("Agent CLI 页面统一保存", () => {
  it("最外层只有一个保存按钮，一次点击提交两条 dirty profile", async () => {
    const user = userEvent.setup(); const { notify } = renderCLI();
    await chooseFast(user, "codex"); await chooseFast(user, "pi");
    expect(screen.getAllByRole("button", { name: /保存/ })).toHaveLength(1);
    const footer = document.querySelector('[data-slot="agent-cli-save-footer"]')!;
    expect(footer.parentElement?.getAttribute("data-slot")).toBe("agent-cli-view");
    expect(within(row("codex")).queryByRole("button", { name: /保存/ })).toBeNull();
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledTimes(2));
    expect(configureDeveloperAgentCLIProfile).toHaveBeenNthCalledWith(1, { cliId: "codex", enabled: true, gatewayId: "gateway", model: "fast", expectedRevision: 2 });
    expect(configureDeveloperAgentCLIProfile).toHaveBeenNthCalledWith(2, { cliId: "pi", enabled: true, gatewayId: "gateway", model: "fast", expectedRevision: 3 });
    await waitFor(() => expect(within(row("pi")).getByRole("status").textContent).toBe("设置已保存"));
    expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存");
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
  });
  it("网关停用后不可继续提交此前选择的 CLI 模型", async () => {
    const user = userEvent.setup(); const { queryClient } = renderCLI();
    await chooseFast(user, "codex");
    await act(async () => { queryClient.setQueryData(["admin", "llm-gateways"], [{ ...gateway, enabled: false }]); });
    await waitFor(() => expect(within(row("codex")).getByRole("combobox").hasAttribute("disabled")).toBe(true));
    expect(within(row("codex")).getByRole("combobox").textContent).toContain("fast · Gateway · 不可用");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    expect(await within(row("codex")).findByRole("alert")).toBeTruthy();
    expect(configureDeveloperAgentCLIProfile).not.toHaveBeenCalled();
  });
  it("任何启用项不兼容时逐行报错且零写入", async () => {
    const user = userEvent.setup(); const { queryClient } = renderCLI();
    await chooseFast(user, "codex"); await chooseFast(user, "pi");
    await act(async () => { queryClient.setQueryData(["admin", "llm-gateways"], [{ ...gateway, models: [gateway.models[0]] }]); });
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    expect(await within(row("codex")).findByRole("alert")).toBeTruthy();
    expect(within(row("pi")).getByRole("alert").textContent).toContain("兼容");
    expect(configureDeveloperAgentCLIProfile).not.toHaveBeenCalled();
    expect(within(row("codex")).getByRole("status").textContent).toBe("有未保存的修改");
  });
  it("首项失败后继续保存其他项，重试只提交失败草稿", async () => {
    vi.mocked(configureDeveloperAgentCLIProfile).mockRejectedValueOnce(new Error("revision conflict")).mockResolvedValueOnce(savedProfile("pi")).mockResolvedValueOnce(savedProfile("codex"));
    const user = userEvent.setup(); const { queryClient, notify } = renderCLI();
    await chooseFast(user, "codex"); await chooseFast(user, "pi");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(within(row("pi")).getByRole("status").textContent).toBe("设置已保存"));
    expect(notify.success).not.toHaveBeenCalled();
    expect(within(row("codex")).getByRole("alert")).toBeTruthy();
    expect(within(row("codex")).getByRole("combobox").textContent).toContain("fast");
    expect(queryClient.getQueryData<DeveloperAgentCLIProfile[]>(["admin", "developer-agent-cli-profiles"])?.find((profile) => profile.cliId === "pi")?.revision).toBe(4);
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledTimes(3));
    expect(configureDeveloperAgentCLIProfile).toHaveBeenLastCalledWith({ cliId: "codex", enabled: true, gatewayId: "gateway", model: "fast", expectedRevision: 2 });
    await waitFor(() => expect(within(row("codex")).getByRole("status").textContent).toBe("设置已保存"));
    expect(within(row("codex")).queryByRole("alert")).toBeNull();
    expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存");
  });
  it("成功项立即更新缓存与 baseline，下一次编辑使用新 revision", async () => {
    let finishPi!: (profile: DeveloperAgentCLIProfile) => void;
    vi.mocked(configureDeveloperAgentCLIProfile).mockResolvedValueOnce(savedProfile("codex")).mockImplementationOnce(() => new Promise((resolve) => { finishPi = resolve; }));
    const user = userEvent.setup(); const { queryClient } = renderCLI();
    await chooseFast(user, "codex"); await chooseFast(user, "pi");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledTimes(2));
    expect(queryClient.getQueryData<DeveloperAgentCLIProfile[]>(["admin", "developer-agent-cli-profiles"])?.find((profile) => profile.cliId === "codex")?.model).toBe("fast");
    expect(within(row("codex")).getByRole("status").textContent).toBe("设置已保存");
    await act(async () => { finishPi(savedProfile("pi")); });
    await waitFor(() => expect((within(row("codex")).getByRole("combobox") as HTMLButtonElement).disabled).toBe(false));
    await user.click(within(row("codex")).getByRole("checkbox"));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledTimes(3));
    expect(configureDeveloperAgentCLIProfile).toHaveBeenLastCalledWith({ cliId: "codex", enabled: false, expectedRevision: 3 });
  });
  it("pending 冻结所有行和 footer，双击不能重复提交", async () => {
    let finish!: (profile: DeveloperAgentCLIProfile) => void;
    vi.mocked(configureDeveloperAgentCLIProfile).mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }));
    const user = userEvent.setup(); renderCLI(); await chooseFast(user, "codex");
    const save = screen.getByRole("button", { name: "保存配置" });
    fireEvent.click(save); fireEvent.click(save);
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledOnce());
    expect((save as HTMLButtonElement).disabled).toBe(true);
    for (const profile of profiles) {
      expect((within(row(profile.cliId)).getByRole("combobox") as HTMLButtonElement).disabled).toBe(true);
      expect((within(row(profile.cliId)).getByRole("checkbox") as HTMLButtonElement).disabled).toBe(true);
    }
    await act(async () => { finish(savedProfile("codex")); });
  });
  it("后台刷新保留整条 dirty 草稿及原 revision，clean 项接纳新版本", async () => {
    const user = userEvent.setup(); const { queryClient } = renderCLI(); await chooseFast(user, "codex");
    await act(async () => { queryClient.setQueryData(["admin", "developer-agent-cli-profiles"], profiles.map((profile) => ({ ...profile, enabled: false, model: "fast", revision: 12 }))); });
    expect(within(row("codex")).getByRole("checkbox").getAttribute("aria-checked")).toBe("true");
    expect(within(row("codex")).getByRole("status").textContent).toBe("有未保存的修改");
    await waitFor(() => expect(within(row("pi")).getByRole("combobox").textContent).toContain("fast"));
    expect(within(row("pi")).getByRole("status").textContent).toBe("无未保存的修改");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledOnce());
    expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledWith({ cliId: "codex", enabled: true, gatewayId: "gateway", model: "fast", expectedRevision: 2 });
  });
  it("保存期间目录排序、移除及版本变化不会替换后续写入目标", async () => {
    let finishCodex!: (profile: DeveloperAgentCLIProfile) => void;
    vi.mocked(configureDeveloperAgentCLIProfile).mockImplementationOnce(() => new Promise((resolve) => { finishCodex = resolve; }));
    const user = userEvent.setup(); const { queryClient } = renderCLI();
    await chooseFast(user, "codex"); await chooseFast(user, "pi");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledOnce());
    await act(async () => { queryClient.setQueryData(["admin", "developer-agent-cli-profiles"], [{ ...profiles[1], gatewayId: "other", model: "other", revision: 19 }, profiles[2]]); });
    expect(within(row("codex")).getByRole("combobox").textContent).toContain("fast");
    expect(within(row("pi")).getByRole("combobox").textContent).toContain("fast");
    await act(async () => { finishCodex(savedProfile("codex")); });
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledTimes(2));
    expect(configureDeveloperAgentCLIProfile).toHaveBeenLastCalledWith({ cliId: "pi", enabled: true, gatewayId: "gateway", model: "fast", expectedRevision: 3 });
  });
  it.each(["resolve", "reject"])("首项 %s 前卸载会停止后续写入且不覆盖新 scope 缓存", async (outcome) => {
    let finish!: (profile: DeveloperAgentCLIProfile) => void;
    let fail!: (error: Error) => void;
    vi.mocked(configureDeveloperAgentCLIProfile).mockImplementationOnce(() => new Promise((resolve, reject) => { finish = resolve; fail = reject; }));
    const user = userEvent.setup(); const { queryClient, unmount } = renderCLI();
    await chooseFast(user, "codex"); await chooseFast(user, "pi");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledOnce());
    unmount();
    const replacement = [{ ...profiles[0], model: "new-account-model", revision: 50 }];
    queryClient.setQueryData(["admin", "developer-agent-cli-profiles"], replacement);
    await act(async () => { if (outcome === "resolve") finish(savedProfile("codex")); else fail(new Error("failed after unmount")); });
    await waitFor(() => expect(queryClient.getMutationCache().getAll()[0].state.status).toBe("error"));
    expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledOnce();
    expect(queryClient.getQueryData(["admin", "developer-agent-cli-profiles"])).toEqual(replacement);
  });
  it.each(["account", "section"])("首项挂起时切换 %s 会停止余项且不更新新 scope 缓存", async (scope) => {
    let finish!: (profile: DeveloperAgentCLIProfile) => void;
    vi.mocked(configureDeveloperAgentCLIProfile).mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }));
    const user = userEvent.setup(); const { queryClient, rerender } = renderCLI();
    await chooseFast(user, "codex"); await chooseFast(user, "pi");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledOnce());
    await act(async () => {
      if (scope === "account") queryClient.setQueryData(["auth", "me"], { userId: "other-admin", isAdmin: true, platformRole: "admin", workspaceMemberships: [] });
      else rerender(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="chat-agent" /></QueryClientProvider>);
    });
    const replacement = [{ ...profiles[0], model: "new-scope-model", revision: 50 }];
    await act(async () => { queryClient.setQueryData(["admin", "developer-agent-cli-profiles"], replacement); });
    await act(async () => { finish(savedProfile("codex")); });
    await waitFor(() => expect(queryClient.getMutationCache().getAll()[0].state.status).toBe("error"));
    expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledOnce();
    expect(queryClient.getQueryData(["admin", "developer-agent-cli-profiles"])).toEqual(replacement);
  });
  it("禁用失效配置仍不提交模型字段并允许保存", async () => {
    vi.mocked(getLLMGateways).mockResolvedValue([]);
    const user = userEvent.setup(); renderCLI();
    await user.click(within(await screen.findByRole("article", { name: "codex CLI" })).getByRole("checkbox"));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledOnce());
    expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledWith({ cliId: "codex", enabled: false, expectedRevision: 2 });
  });
  it.each(["dirty", "pending"])("共享草稿保护拦截 %s CLI 草稿离开并保留输入", async (state) => {
    if (state === "pending") vi.mocked(configureDeveloperAgentCLIProfile).mockImplementation(() => new Promise(() => {}));
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const router = createMemoryRouter([{ element: <QueryClientProvider client={queryClient}><SettingsDraftNavigationProvider><Outlet /></SettingsDraftNavigationProvider></QueryClientProvider>, children: [
      { path: "/settings", element: <LLMGatewaySettingsPage embedded section="agent-cli" /> },
      { path: "/other", element: <div>Other</div> },
    ] }], { initialEntries: ["/settings?section=platform-agent-cli"] });
    render(<RouterProvider router={router} />);
    const user = userEvent.setup(); await chooseFast(user, "codex");
    if (state === "pending") {
      await user.click(screen.getByRole("button", { name: "保存配置" }));
      await waitFor(() => expect(configureDeveloperAgentCLIProfile).toHaveBeenCalledOnce());
    }
    const cliRow = row("codex");
    await act(async () => { await router.navigate("/other"); });
    expect(await screen.findByRole("dialog", { name: state === "pending" ? "正在保存设置" : "放弃未保存的设置？" })).toBeTruthy();
    expect(router.state.location.pathname).toBe("/settings");
    expect(cliRow.querySelector('[role="combobox"]')?.textContent).toContain("fast");
    if (state === "dirty") await user.click(screen.getByRole("button", { name: "继续编辑" }));
  });
  it("Chat Agent 外层 footer 只有一个保存按钮", async () => {
    vi.mocked(selectPlatformAgentModel).mockResolvedValue({ gatewayId: "gateway", model: "fast", revision: 1, updatedBy: "admin", updatedAt: "2026-10-17T00:00:00Z" });
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><LLMGatewaySettingsPage embedded section="chat-agent" /></QueryClientProvider>);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("combobox", { name: "Assistant Agent 默认模型" }));
    await user.click(screen.getByRole("option", { name: "fast · Gateway" }));
    expect(screen.getAllByRole("button", { name: /保存/ })).toHaveLength(1);
    const footer = document.querySelector('[data-slot="chat-agent-save-footer"]')!;
    expect(footer.parentElement?.getAttribute("data-slot")).toBe("chat-agent-view");
    await user.click(within(footer as HTMLElement).getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(selectPlatformAgentModel).toHaveBeenCalledWith({ gatewayId: "gateway", model: "fast", expectedRevision: 0 }));
  });
});

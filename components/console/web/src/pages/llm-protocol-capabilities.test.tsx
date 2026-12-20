// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { connectorEventsService, connectorEventsServiceSave } from "../api/generated/connector-events/connector-events";
import * as api from "../lib/http-api";
import * as onboardingAPI from "../lib/onboarding-api";
import type { DeveloperAgentCLIProfile, LLMGateway } from "../lib/types";
import { translate, type MessageKey } from "../lib/i18n";
import { ConsolePreferencesProvider, type ConsoleLanguage } from "../components/console-preferences";
import { OnboardingPage } from "./onboarding-page";
import { PlatformSettingsSectionPage } from "./platform-settings-pages";
import { LLMGatewaySettingsPage } from "./llm-gateway-settings-page";

vi.mock("../api/generated/connector-events/connector-events", () => ({ connectorEventsService: vi.fn(), connectorEventsServiceSave: vi.fn() }));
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
  getCurrentIdentity: mockGetCurrentIdentity, getLLMGateways: vi.fn(), getPlatformLLMCredentials: vi.fn(),
  getPlatformAgentModel: vi.fn(), getDeveloperAgentCLIProfiles: vi.fn(), saveLLMGateway: vi.fn(),
  listDevelopmentEnvironments: vi.fn(), listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(),
  listAllAvailableModels: vi.fn(), getUserLLMCredentials: vi.fn(), getEmbeddingGateways: vi.fn(),
  getPlatformEmbeddingCredentials: vi.fn(), listAdminGitConnectors: vi.fn(), listPlatformKnowledgeModels: vi.fn(),
  getEmbeddingGatewayOptions: vi.fn(), selectPlatformAgentModel: vi.fn(),
}));
vi.mock("../lib/onboarding-api", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/onboarding-api")>(),
  getOnboardingState: vi.fn(), getHiddenOnboardingConnectors: vi.fn(), getOnboardingRequirements: vi.fn(),
}));
vi.mock("../lib/assistant-runtime-settings-api", () => ({
  getAssistantRuntimeSettings: vi.fn().mockResolvedValue({ turnTimeoutMinutes: 15, defaultMinutes: 15, minMinutes: 1, maxMinutes: 60, revision: 0 }),
  saveAssistantRuntimeSettings: vi.fn(),
}));
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
const profiles: DeveloperAgentCLIProfile[] = [
  { cliId: "pi", requiresTokenCapacities: true, displayName: "Pi", supportedProtocols: ["anthropic-messages", "openai-responses", "openai-chat-completions"], enabled: false, revision: 0, status: "disabled" },
  { cliId: "claude", requiresTokenCapacities: false, displayName: "Claude", supportedProtocols: ["anthropic-messages"], enabled: false, revision: 0, status: "disabled" },
  { cliId: "codex", requiresTokenCapacities: false, displayName: "Codex", supportedProtocols: ["openai-responses"], enabled: false, revision: 0, status: "disabled" },
];
const gateway: LLMGateway = {
  id: "platform", name: "LLM Gateway", baseUrl: "https://api.apigo.ai", protocols: ["openai-responses"], revision: 1,
  models: [{ logicalName: "team", modelId: "team", providerId: "openai", protocol: "anthropic-messages", supportedProtocols: ["openai-responses"], pricing: {} }],
};
afterEach(() => { cleanup(); localStorage.removeItem("fusion-language"); });
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(connectorEventsService).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 1 } });
  vi.mocked(connectorEventsServiceSave).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 2 } });
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "admin", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  vi.mocked(api.getLLMGateways).mockResolvedValue([gateway]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "platform", configured: true, revision: 1 }]);
  vi.mocked(api.getPlatformAgentModel).mockResolvedValue(null);
  vi.mocked(api.selectPlatformAgentModel).mockResolvedValue({ gatewayId: "platform", model: "team", revision: 1, updatedBy: "admin", updatedAt: "2026-10-20T00:00:00Z" });
  vi.mocked(api.getDeveloperAgentCLIProfiles).mockResolvedValue(profiles);
  vi.mocked(api.saveLLMGateway).mockImplementation(async ({ gateway: saved }) => ({ ...saved, revision: 2 }));
  vi.mocked(api.listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(api.listGitConnectors).mockResolvedValue([]);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(api.listAllAvailableModels).mockResolvedValue([]);
  vi.mocked(api.getUserLLMCredentials).mockResolvedValue([]);
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([]);
  vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([]);
  vi.mocked(api.listAdminGitConnectors).mockResolvedValue([]);
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([]);
  vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: false, models: [] }, custom: { gatewayId: "embedding" } });
  vi.mocked(onboardingAPI.getHiddenOnboardingConnectors).mockResolvedValue({ ids: [] });
  vi.mocked(onboardingAPI.getOnboardingRequirements).mockResolvedValue({ embeddingRequired: true });
  vi.mocked(onboardingAPI.getOnboardingState).mockResolvedValue({ version: 1, revision: 1, setupCompleted: false, tourCompleted: false, tourDismissed: false });
});
function mount(entry: "settings" | "onboarding" | "standalone", section: "gateway" | "chat-agent" = "gateway", language: ConsoleLanguage = "zh-CN") {
  localStorage.setItem("fusion-language", language);
  const client = createQueryClient({ notify, translate: () => (key, values) => translate(language, key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  render(<QueryClientProvider client={client}><ConsolePreferencesProvider><MemoryRouter initialEntries={[entry === "standalone" ? "/standalone" : entry === "settings" ? `/settings?section=platform-${section === "gateway" ? "ai-gateway" : "chat-agent"}` : `/w/w/onboarding?step=platform-${section === "gateway" ? "llm" : "chat-agent"}`]}><Routes>
    <Route path="/standalone" element={<LLMGatewaySettingsPage section={section} />} />
    <Route path="/settings" element={section === "gateway" ? <LLMGatewaySettingsPage embedded /> : <PlatformSettingsSectionPage section="chat-agent" workspaceId="w" identity={{ userId: "admin", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never} organizations={[]} />} />
    <Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} />
  </Routes></MemoryRouter></ConsolePreferencesProvider></QueryClientProvider>);
  return client;
}
it.each([
  { entry: "settings", language: "zh-CN" }, { entry: "onboarding", language: "zh-CN" },
  { entry: "settings", language: "en" }, { entry: "onboarding", language: "en" },
] as const)("$language $entry 的真实 Chat Agent 组合只保留外层标题、说明和一个保存入口", async ({ entry, language }) => {
  const t = (key: MessageKey) => translate(language, key);
  const user = userEvent.setup(); mount(entry, "chat-agent", language);
  const model = await screen.findByRole("combobox", { name: t("settings.modelSettings.chatAgentDefaultModel") });
  const form = within(model.closest('[data-slot="chat-agent-view"]') as HTMLElement);
  expect(screen.getAllByRole("heading", { name: t(entry === "settings" ? "settings.maas.assistantTitle" : "settings.modelSettings.chatAgentTitle") })).toHaveLength(1);
  expect(screen.getAllByText(t("settings.modelSettings.defaultModel"), { selector: "label" })).toHaveLength(1);
  await waitFor(() => expect(model.textContent).toContain(t("settings.llmGatewaySettingsPage.selectAPlatformModelSupportingAnIntegratedProtocol")));
  expect(screen.getAllByText(t(entry === "onboarding" ? "onboarding.platform-chat-agent.help" : "settings.maas.assistantDescription"))).toHaveLength(1);
  expect(screen.queryByText(t("settings.llmGatewaySettingsPage.chooseAGatewayModelThatExplicitlySupportsAnIntegrated"))).toBeNull();
  if (entry === "settings") expect(form.getAllByRole("status")).toHaveLength(1);
  const save = entry === "onboarding" ? screen.getByRole("button", { name: t("onboarding.gateway.saveAndContinue") }) : form.getByRole("button", { name: t("settings.llmGatewaySettingsPage.saveConfiguration") });
  expect(screen.getAllByRole("button", { name: save.textContent ?? "" })).toHaveLength(1);
  await user.click(model);
  await user.click(screen.getByRole("option", { name: "team · LLM Gateway" }));
  await user.click(save);
  await waitFor(() => expect(api.selectPlatformAgentModel).toHaveBeenCalledExactlyOnceWith({ gatewayId: "platform", model: "team", expectedRevision: 0 }));
  if (entry === "settings") {
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith(t("feedback.settingsSaved")));
    expect(form.getByRole("status").textContent).toBe(t("settings.modelSettings.noChanges"));
  } else expect(notify.success).not.toHaveBeenCalled();
});
it.each(["zh-CN", "en"] as const)("%s 非内嵌 Chat Agent 表单保留自己的标题和说明", async language => {
  const t = (key: MessageKey) => translate(language, key);
  mount("standalone", "chat-agent", language);
  await screen.findByRole("combobox", { name: t("settings.modelSettings.chatAgentDefaultModel") });
  expect(screen.getAllByRole("heading", { name: t("settings.modelSettings.chatAgentTitle") })).toHaveLength(1);
  expect(screen.getAllByText(t("settings.llmGatewaySettingsPage.chooseAGatewayModelThatExplicitlySupportsAnIntegrated"))).toHaveLength(1);
});
it("已停用网关不进入 Assistant Agent 默认模型候选", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ ...gateway, enabled: false }]);
  mount("settings", "chat-agent");
  const model = await screen.findByRole("combobox", { name: "Assistant Agent 默认模型" });
  await waitFor(() => expect(model.hasAttribute("disabled")).toBe(true));
  expect(api.selectPlatformAgentModel).not.toHaveBeenCalled();
});
it("Assistant 已保存的停用模型保留不可用标记，可显式选择另一启用网关", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ ...gateway, enabled: false }, { ...gateway, id: "other", name: "Other Gateway", enabled: true }]);
  vi.mocked(api.getPlatformAgentModel).mockResolvedValue({ gatewayId: "platform", model: "team", revision: 9, updatedBy: "admin", updatedAt: "2026-10-20T00:00:00Z" });
  const user = userEvent.setup(); mount("settings", "chat-agent");
  const model = await screen.findByRole("combobox", { name: "Assistant Agent 默认模型" });
  await waitFor(() => expect(model.textContent).toContain("team · LLM Gateway · 不可用"));
  expect(api.selectPlatformAgentModel).not.toHaveBeenCalled();
  await user.click(model);
  expect(screen.getByRole("option", { name: "team · LLM Gateway · 不可用" }).getAttribute("aria-disabled")).toBe("true");
  await user.click(screen.getByRole("option", { name: "team · Other Gateway" }));
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.selectPlatformAgentModel).toHaveBeenCalledWith({ gatewayId: "other", model: "team", expectedRevision: 9 }));
});
it("Assistant 编辑期间网关被停用，保留草稿标记不可用并禁止提交", async () => {
  const user = userEvent.setup(); const client = mount("settings", "chat-agent");
  const model = await screen.findByRole("combobox", { name: "Assistant Agent 默认模型" });
  await waitFor(() => expect(model.hasAttribute("disabled")).toBe(false));
  await user.click(model); await user.click(screen.getByRole("option", { name: "team · LLM Gateway" }));
  await act(async () => { client.setQueryData(["admin", "llm-gateways"], [{ ...gateway, enabled: false }]); });
  await waitFor(() => expect(model.textContent).toContain("team · LLM Gateway · 不可用"));
  const save = screen.getByRole("button", { name: "保存配置" });
  expect(save.hasAttribute("disabled")).toBe(true);
  await user.click(save);
  expect(api.selectPlatformAgentModel).not.toHaveBeenCalled();
});
it("设置页真实组合按支持集合编辑，动态展示 CLI，空集合禁保存", async () => {
  const user = userEvent.setup(); mount("settings");
  const row = await screen.findByRole("row", { name: "模型 team 配置" });
  await waitFor(() => expect(within(row).getAllByRole("cell")[2].textContent).toBe("Codex"));
  expect(row.textContent).not.toContain("Claude");
  expect(row.textContent).not.toContain("Pi");
  expect(screen.getAllByRole("button", { name: "保存配置" })).toHaveLength(1);
  expect(screen.getByRole("columnheader", { name: "支持协议" })).toBeTruthy();
  expect(screen.getByRole("columnheader", { name: "可用 CLI" })).toBeTruthy();
  expect(screen.queryByRole("columnheader", { name: "状态" })).toBeNull();
  expect(screen.queryByRole("columnheader", { name: "默认协议" })).toBeNull();
  expect(within(row).getAllByRole("checkbox")).toHaveLength(3);
  expect(screen.queryByLabelText("模型 team 上下文容量")).toBeNull();
  expect(screen.queryByText("编辑已启用模型")).toBeNull();
  expect(screen.queryByText("逐项确认协议、容量与价格。")).toBeNull();
  expect(screen.queryByText(/CLI 自动匹配支持协议/)).toBeNull();
  const messages = screen.getByRole("checkbox", { name: "模型 team 支持 Anthropic Messages" });
  const responses = screen.getByRole("checkbox", { name: "模型 team 支持 OpenAI Responses" });
  expect(messages.getAttribute("aria-checked")).toBe("false");
  expect(messages.hasAttribute("disabled")).toBe(false);
  expect(responses.hasAttribute("disabled")).toBe(false);
  expect(screen.queryByRole("combobox", { name: /默认 CLI|模型 team 协议/ })).toBeNull();
  messages.focus();
  await user.keyboard("[Space]");
  expect(document.activeElement).toBe(messages);
  expect(row.textContent).toContain("Claude");
  expect(row.textContent).toContain("Codex");
  expect(row.textContent).not.toContain("Pi");
  await user.click(responses);
  expect(row.textContent).not.toContain("Codex");
  await user.click(messages);
  expect(row.textContent).toContain("暂无可用 CLI");
  expect(screen.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getByText("请至少选择一种支持协议。")).toBeTruthy();
  await user.click(responses);
  await user.click(messages);
  expect(screen.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(true);
  await user.click(screen.getByRole("button", { name: "编辑模型 team" }));
  await user.type(screen.getByRole("spinbutton", { name: "模型 team 上下文容量" }), "128000");
  await user.type(screen.getByRole("spinbutton", { name: "模型 team 最大输出能力" }), "16000");
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(api.saveLLMGateway).toHaveBeenCalledOnce());
  const saved = vi.mocked(api.saveLLMGateway).mock.calls[0][0].gateway.models[0];
  expect(saved.supportedProtocols).toEqual(["openai-responses", "anthropic-messages"]);
  expect(saved).not.toHaveProperty("protocol");
  expect(saved).not.toHaveProperty("defaultRuntimeId");

});
it("Pi 在容量明确时按支持集合展示，其他 CLI 动态匹配", async () => {
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ ...gateway, models: [{ ...gateway.models[0], supportedProtocols: ["openai-responses", "anthropic-messages", "openai-chat-completions"], contextWindowTokens: 128000, maxOutputTokens: 16000 }] }]);
  const user = userEvent.setup(); mount("settings");
  const row = await screen.findByRole("row", { name: "模型 team 配置" });
  await waitFor(() => expect(within(row).getAllByRole("cell")[2].textContent).toBe("Pi、Claude、Codex"));
  const cliHelp = within(row).getByText("Pi、Claude、Codex");
  await user.hover(cliHelp);
  expect((await screen.findByRole("tooltip")).textContent).toContain("Pi 优先 Messages");
  await user.unhover(cliHelp);
  cliHelp.focus();
  expect((await screen.findByRole("tooltip")).textContent).toContain("Codex 用 Responses");
  await user.keyboard("{Escape}");
  await user.click(screen.getByRole("button", { name: "编辑模型 team" }));
  expect(screen.getByLabelText("模型 team 上下文容量")).toBeTruthy();
  expect(screen.getByLabelText("模型 team 最大输出能力")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "高级配置" })).toBeNull();
  expect(within(row).getAllByRole("checkbox")).toHaveLength(3);
  await user.click(screen.getByRole("checkbox", { name: "模型 team 支持 Anthropic Messages" }));
  expect(row.textContent).toContain("Pi");
  expect(row.textContent).not.toContain("Claude");
  await user.click(screen.getByRole("checkbox", { name: "模型 team 支持 OpenAI Responses" }));
  expect(within(row).getAllByRole("cell")[2].textContent).toBe("Pi");
});

it("向导编辑协议后须补齐未知容量才能保存", async () => {
  const user = userEvent.setup(); mount("onboarding");
  await screen.findByRole("checkbox", { name: "选择候选模型 team" });
  const edit = screen.getByRole("button", { name: "编辑模型 team" });
  expect(edit.getAttribute("aria-expanded")).toBe("false");
  await user.click(edit);
  expect(screen.getByText(/容量未知/)).toBeTruthy();
  const messages = screen.getByRole("checkbox", { name: "模型 team 支持 Anthropic Messages" });
  await user.click(messages);
  expect(screen.queryByRole("checkbox", { name: /确认.*容量/ })).toBeNull();
  const save = screen.getByRole("button", { name: "保存并继续" });
  expect(save.hasAttribute("disabled")).toBe(true);
  await user.type(screen.getByRole("spinbutton", { name: "模型 team 上下文容量" }), "128000");
  expect(save.hasAttribute("disabled")).toBe(true);
  await user.type(screen.getByRole("spinbutton", { name: "模型 team 最大输出能力" }), "16000");
  expect(save.hasAttribute("disabled")).toBe(false);
  await user.click(save);
  await waitFor(() => expect(api.saveLLMGateway).toHaveBeenCalledOnce());
  expect(vi.mocked(api.saveLLMGateway).mock.calls[0][0].gateway.models[0].supportedProtocols).toContain("anthropic-messages");
});

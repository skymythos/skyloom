// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { ShellHeaderPreferences } from "../components/shell-header-preferences";
import * as api from "../lib/http-api";
import * as prefApi from "../api/chat-execution-preferences";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { translate } from "../lib/i18n";
import { createQueryClient } from "../lib/query-feedback";
import type { AccountProfile } from "../lib/types";
import { AccountPreferencesPage } from "./account-preferences-page";

vi.mock("../lib/http-api", () => ({ getAccountProfile: vi.fn(), saveAccountProfile: vi.fn() }));
vi.mock("../api/chat-execution-preferences", async (original) => {
  const actual = await original<typeof import("../api/chat-execution-preferences")>();
  return {
    ...actual,
    readChatExecutionPreferenceCatalog: vi.fn(),
    updateChatExecutionPreferences: vi.fn(),
  };
});

const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
const profile: AccountProfile = {
  userId: "user-1",
  displayName: "Alex",
  title: "Engineer",
  department: "Platform",
  employeeId: "42",
  manager: "Lin",
  timezone: "Asia/Shanghai",
  language: "zh-CN",
  theme: "system",
  taskNotifications: true,
  approvalNotifications: false,
  revision: 2,
  userRevision: 3,
  updatedAt: "2026-10-14T07:00:00Z",
};

beforeEach(() => {
  vi.mocked(api.getAccountProfile).mockResolvedValue(profile);
  vi.mocked(api.saveAccountProfile).mockImplementation(async input => ({ ...profile, ...input.profile, revision: 3, userRevision: 4 }));
});
afterEach(() => { cleanup(); vi.resetAllMocks(); window.localStorage.clear(); });

function page() {
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><AccountPreferencesPage /></QueryClientProvider></ConsolePreferencesProvider>);
  return client;
}

function workspacePreferencesPage(workspaceId = "ws-pref", userId = "user-1") {
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  const owner = new ClientDraftScope(userId, workspaceId);
  render(
    <ConsolePreferencesProvider>
      <QueryClientProvider client={client}>
        <ClientDraftScopeContext.Provider value={owner}>
          <AccountPreferencesPage />
        </ClientDraftScopeContext.Provider>
      </QueryClientProvider>
    </ConsolePreferencesProvider>,
  );
  return { client, owner };
}

function setupCatalogMocks(initialPreferences?: prefApi.ChatExecutionPreferences) {
  let state: prefApi.ChatExecutionPreferences = initialPreferences ? { ...initialPreferences } : { revision: 0 };
  const runtimes: prefApi.ChatExecutionPreferenceCatalog["runtimes"] = [
    { runtimeId: "pi", displayName: "Pi", requiresTokenCapacities: true, adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "1", modelProtocols: ["openai-responses"], workModes: [] },
    { runtimeId: "claude", displayName: "Claude", requiresTokenCapacities: false, adapterPackage: "claude-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Claude", agentVersion: "1", modelProtocols: ["anthropic-messages"], workModes: [] },
  ];
  const piModels = {
    models: [
      { modelRef: { gatewayId: "gw", model: "deepseek-chat" }, displayName: "DeepSeek", modelId: "deepseek-chat" },
      { modelRef: { gatewayId: "gw", model: "claude-sonnet" }, displayName: "Claude Sonnet", modelId: "claude-sonnet" },
    ],
    defaultModelRef: { gatewayId: "gw", model: "deepseek-chat" },
  };
  const claudeModels = {
    models: [
      { modelRef: { gatewayId: "gw", model: "claude-sonnet" }, displayName: "Claude Sonnet", modelId: "claude-sonnet" },
      { modelRef: { gatewayId: "gw", model: "claude-opus" }, displayName: "Claude Opus", modelId: "claude-opus" },
    ],
    defaultModelRef: { gatewayId: "gw", model: "claude-sonnet" },
  };
  vi.mocked(prefApi.readChatExecutionPreferenceCatalog).mockImplementation(async (_workspaceId, runtimeId) => ({
    runtimes,
    availableModels: runtimeId === "claude" ? claudeModels : piModels,
    executionPreferences: state,
  }));
  vi.mocked(prefApi.updateChatExecutionPreferences).mockImplementation(async (input) => {
    const runtimeModels = { ...(state.runtimeModels ?? {}) };
    let defaultModelRef = state.defaultModelRef;
    if (input.clearRuntimeModel && input.runtimeId) {
      delete runtimeModels[input.runtimeId];
      if (input.runtimeId !== "project_main") defaultModelRef = undefined;
    } else if (input.modelRef && input.runtimeId) {
      runtimeModels[input.runtimeId] = { gatewayId: input.modelRef.gatewayId, model: input.modelRef.model };
      if (input.runtimeId !== "project_main" || !defaultModelRef) defaultModelRef = runtimeModels[input.runtimeId];
    }
    state = {
      revision: state.revision + 1,
      ...(input.clearDefaultRuntime ? {} : (input.defaultRuntimeId || state.defaultRuntimeId) ? { defaultRuntimeId: input.defaultRuntimeId || state.defaultRuntimeId } : {}),
      ...(defaultModelRef ? { defaultModelRef } : {}),
      ...(Object.keys(runtimeModels).length ? { runtimeModels } : {}),
    };
    return state;
  });
}

it("renders personal preferences sections with a single page-level save button disabled until edited", async () => {
  page();
  expect(await screen.findByRole("heading", { name: "个人偏好", level: 1 })).toBeTruthy();
  expect(await screen.findByRole("heading", { name: "界面与外观" })).toBeTruthy();
  expect(screen.getByRole("heading", { name: "对话与输入" })).toBeTruthy();
  expect(screen.getByRole("heading", { name: "仓库下载" })).toBeTruthy();
  const saveButtons = screen.getAllByRole("button", { name: "保存偏好" });
  expect(saveButtons).toHaveLength(1);
  expect((saveButtons[0] as HTMLButtonElement).disabled).toBe(true);
});

it("does not apply language, theme, chat detail mode, or composer predictions until 保存偏好 is clicked", async () => {
  window.localStorage.clear();
  const user = userEvent.setup();
  page();
  await screen.findByLabelText("Git 克隆超时（分钟）");
  vi.mocked(api.saveAccountProfile).mockClear();

  const verboseRadio = within(screen.getByRole("radiogroup", { name: "对话信息模式" })).getByRole("radio", { name: "详细" });
  expect(verboseRadio.getAttribute("aria-checked")).toBe("true");
  expect(document.documentElement.dataset.chatDetailMode).toBe("verbose");

  await user.click(screen.getByRole("radio", { name: "暗黑" }));
  await user.click(screen.getByRole("radio", { name: "English" }));
  const conciseRadio = within(screen.getByRole("radiogroup", { name: "对话信息模式" })).getByRole("radio", { name: "简洁" });
  await user.click(conciseRadio);
  const predictionSwitch = screen.getByRole("switch", { name: "输入预测" });
  await user.click(predictionSwitch);

  // 点击保存偏好前，既不写后端，也不改浏览器 localStorage 或立即切换生效状态
  expect(api.saveAccountProfile).not.toHaveBeenCalled();
  expect(window.localStorage.getItem("fusion-theme")).toBeNull();
  expect(window.localStorage.getItem("fusion-language")).toBe("zh-CN");
  expect(window.localStorage.getItem("fusion-chat-detail-mode")).toBeNull();
  expect(window.localStorage.getItem("fusion-composer-predictions")).toBeNull();
  expect(document.documentElement.lang).not.toBe("en");
  expect(document.documentElement.dataset.chatDetailMode).toBe("verbose");
  expect((screen.getByRole("button", { name: "保存偏好" }) as HTMLButtonElement).disabled).toBe(false);

  await user.click(screen.getByRole("button", { name: "保存偏好" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenCalledWith(expect.objectContaining({
    profile: expect.objectContaining({ language: "en", chatDetailMode: "default" }),
    expectedRevision: 2,
    expectedUserRevision: 3,
  })));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(window.localStorage.getItem("fusion-theme")).toBe("dark");
  expect(window.localStorage.getItem("fusion-language")).toBe("en");
  expect(window.localStorage.getItem("fusion-chat-detail-mode")).toBe("default");
  expect(window.localStorage.getItem("fusion-composer-predictions")).toBe("false");
  expect(document.documentElement.lang).toBe("en");
  expect(document.documentElement.dataset.chatDetailMode).toBe("default");
});

it("keeps browser-only changes without calling saveAccountProfile when only theme or predictions change", async () => {
  window.localStorage.clear();
  const user = userEvent.setup();
  page();
  await screen.findByLabelText("Git 克隆超时（分钟）");
  vi.mocked(api.saveAccountProfile).mockClear();

  await user.click(screen.getByRole("radio", { name: "暗黑" }));
  await user.click(screen.getByRole("switch", { name: "输入预测" }));
  expect(window.localStorage.getItem("fusion-theme")).toBeNull();
  expect(window.localStorage.getItem("fusion-composer-predictions")).toBeNull();

  await user.click(screen.getByRole("button", { name: "保存偏好" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(api.saveAccountProfile).not.toHaveBeenCalled();
  expect(window.localStorage.getItem("fusion-theme")).toBe("dark");
  expect(window.localStorage.getItem("fusion-composer-predictions")).toBe("false");
});

it("supports discarding unsaved changes across all sections including normalized no-op drafts", async () => {
  vi.mocked(api.getAccountProfile).mockResolvedValue({ ...profile, gitCloneTimeoutMinutes: 45 });
  const user = userEvent.setup();
  page();
  const timeout = await screen.findByLabelText("Git 克隆超时（分钟）") as HTMLInputElement;
  await user.click(screen.getByRole("radio", { name: "暗黑" }));
  fireEvent.change(timeout, { target: { value: "045" } });
  expect(timeout.value).toBe("045");
  expect((screen.getByRole("button", { name: "取消修改" }) as HTMLButtonElement).disabled).toBe(false);

  await user.click(screen.getByRole("button", { name: "取消修改" }));
  expect(timeout.value).toBe("45");
  expect(screen.getByRole("radio", { name: "自动" }).getAttribute("aria-checked")).toBe("true");
  expect((screen.getByRole("button", { name: "保存偏好" }) as HTMLButtonElement).disabled).toBe(true);
});

it.each([undefined, 0])("shows the system default as an empty Git clone timeout for backend value %s", async gitCloneTimeoutMinutes => {
  vi.mocked(api.getAccountProfile).mockResolvedValue({ ...profile, gitCloneTimeoutMinutes });
  page();
  const timeout = await screen.findByLabelText("Git 克隆超时（分钟）") as HTMLInputElement;
  expect(timeout.value).toBe("");
  expect(timeout.placeholder).toBe("系统默认");
  expect((screen.getByRole("button", { name: "保存偏好" }) as HTMLButtonElement).disabled).toBe(true);
});

it("saves a custom Git clone timeout and allows clearing it back to system default", async () => {
  const user = userEvent.setup();
  page();
  const timeout = await screen.findByLabelText("Git 克隆超时（分钟）");
  await user.type(timeout, "45");
  await user.click(screen.getByRole("button", { name: "保存偏好" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenCalledWith({ profile: { ...profile, gitCloneTimeoutMinutes: 45 }, expectedRevision: 2, expectedUserRevision: 3 }));
  expect((await screen.findByLabelText("Git 克隆超时（分钟）") as HTMLInputElement).value).toBe("45");

  await user.clear(timeout);
  await user.click(screen.getByRole("button", { name: "保存偏好" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenLastCalledWith({
    profile: { ...profile, gitCloneTimeoutMinutes: 0, revision: 3, userRevision: 4 },
    expectedRevision: 3,
    expectedUserRevision: 4,
  }));
});

it.each(["0", "-1", "1.5", "1441"])("rejects invalid Git clone timeout %s without a write", async invalid => {
  page();
  const timeout = await screen.findByLabelText("Git 克隆超时（分钟）") as HTMLInputElement;
  fireEvent.change(timeout, { target: { value: invalid } });
  expect(timeout.getAttribute("aria-invalid")).toBe("true");
  expect(timeout.getAttribute("aria-describedby")).toBe("preferences-git-clone-timeout-error");
  expect(screen.getByText("请输入1–1440之间的整数分钟，或留空使用系统默认。")).toBeTruthy();
  expect((screen.getByRole("button", { name: "保存偏好" }) as HTMLButtonElement).disabled).toBe(true);
  expect(api.saveAccountProfile).not.toHaveBeenCalled();
});

it("keeps failed draft values without mutating browser storage and succeeds on retry", async () => {
  window.localStorage.clear();
  vi.mocked(api.saveAccountProfile)
    .mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValueOnce({ ...profile, language: "en", gitCloneTimeoutMinutes: 90, revision: 3, userRevision: 4 });
  const user = userEvent.setup();
  page();
  const timeout = await screen.findByLabelText("Git 克隆超时（分钟）");
  await user.click(screen.getByRole("radio", { name: "English" }));
  await user.type(timeout, "90");
  await user.click(screen.getByRole("button", { name: "保存偏好" }));
  await screen.findByRole("alert");
  expect((timeout as HTMLInputElement).value).toBe("90");
  expect(window.localStorage.getItem("fusion-language")).toBe("zh-CN");
  expect(notify.success).not.toHaveBeenCalled();
  expect(notify.error).not.toHaveBeenCalled();

  await user.click(screen.getByRole("button", { name: "保存偏好" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(window.localStorage.getItem("fusion-language")).toBe("en");
  expect(api.saveAccountProfile).toHaveBeenCalledTimes(2);
});

it("rebases an existing timeout draft after the header saves language", async () => {
  const user = userEvent.setup();
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  client.setQueryData(["account", "profile"], profile);
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><ShellHeaderPreferences /><AccountPreferencesPage /></QueryClientProvider></ConsolePreferencesProvider>);

  const timeout = await screen.findByLabelText("Git 克隆超时（分钟）");
  await user.type(timeout, "45");
  await user.click(screen.getByRole("button", { name: "语言" }));
  await user.click(screen.getByRole("menuitemradio", { name: "English" }));
  await waitFor(() => expect(client.getQueryData<AccountProfile>(["account", "profile"])?.revision).toBe(3));
  await user.click(screen.getByRole("button", { name: "Save preferences" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenLastCalledWith({
    profile: { ...profile, language: "en", gitCloneTimeoutMinutes: 45, revision: 3, userRevision: 4 },
    expectedRevision: 3,
    expectedUserRevision: 4,
  }));
});

it("allows combining CLI/model preferences with timeout changes and only persists after clicking 保存偏好", async () => {
  setupCatalogMocks();
  const user = userEvent.setup();
  workspacePreferencesPage();

  expect(await screen.findByRole("heading", { name: "默认运行器与模型" })).toBeTruthy();

  // 1. 先编辑 CLI、模型及超时，未点保存前均处于草稿态且不互相禁用
  const runtimeSelect = await screen.findByRole("combobox", { name: "Quick Chat 默认 CLI" });
  expect(runtimeSelect.textContent).toContain("系统默认（Pi）");
  await user.click(runtimeSelect);
  await user.click(await screen.findByRole("option", { name: "Claude" }));
  expect(prefApi.updateChatExecutionPreferences).not.toHaveBeenCalled();

  const quickModelSelect = screen.getByRole("combobox", { name: "Quick Chat 默认模型" });
  await waitFor(() => expect((quickModelSelect as HTMLButtonElement).disabled).toBe(false));
  await user.click(quickModelSelect);
  await user.click(await screen.findByRole("option", { name: "Claude Opus" }));

  const mainModelSelect = screen.getByRole("combobox", { name: "Projects 主会话默认模型" });
  await user.click(mainModelSelect);
  await user.click(await screen.findByRole("option", { name: "Claude Sonnet" }));

  await user.type(screen.getByLabelText("Git 克隆超时（分钟）"), "30");
  expect((screen.getByRole("combobox", { name: "Quick Chat 默认 CLI" }) as HTMLButtonElement).disabled).toBe(false);
  expect(prefApi.updateChatExecutionPreferences).not.toHaveBeenCalled();
  expect(api.saveAccountProfile).not.toHaveBeenCalled();

  // 2. 点击底部唯一「保存偏好」按钮后统一提交
  await user.click(screen.getByRole("button", { name: "保存偏好" }));
  await waitFor(() => expect(api.saveAccountProfile).toHaveBeenCalledWith({
    profile: { ...profile, gitCloneTimeoutMinutes: 30 },
    expectedRevision: 2,
    expectedUserRevision: 3,
  }));
  await waitFor(() => expect(prefApi.updateChatExecutionPreferences).toHaveBeenCalledTimes(2));
  expect(prefApi.updateChatExecutionPreferences).toHaveBeenNthCalledWith(1, {
    workspaceId: "ws-pref",
    defaultRuntimeId: "claude",
    runtimeId: "claude",
    modelRef: { gatewayId: "gw", model: "claude-opus" },
  });
  expect(prefApi.updateChatExecutionPreferences).toHaveBeenNthCalledWith(2, {
    workspaceId: "ws-pref",
    runtimeId: "project_main",
    modelRef: { gatewayId: "gw", model: "claude-sonnet" },
  });
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));

  // 3. 清空默认设置同样遵循先改后保存
  await user.click(screen.getByRole("combobox", { name: "Quick Chat 默认 CLI" }));
  await user.click(await screen.findByRole("option", { name: "系统默认（Pi）" }));
  await user.click(screen.getByRole("combobox", { name: "Projects 主会话默认模型" }));
  await user.click(await screen.findByRole("option", { name: "系统默认（DeepSeek）" }));
  expect(prefApi.updateChatExecutionPreferences).toHaveBeenCalledTimes(2);
  await user.click(screen.getByRole("button", { name: "保存偏好" }));
  await waitFor(() => expect(prefApi.updateChatExecutionPreferences).toHaveBeenCalledTimes(3));
  expect(prefApi.updateChatExecutionPreferences).toHaveBeenLastCalledWith({
    workspaceId: "ws-pref",
    clearDefaultRuntime: true,
    runtimeId: "project_main",
    clearRuntimeModel: true,
  });
});

it("preserves draft and shows inline alert when saving execution preferences fails", async () => {
  setupCatalogMocks({ defaultRuntimeId: "pi", revision: 1 });
  const user = userEvent.setup();
  workspacePreferencesPage();

  const runtimeSelect = await screen.findByRole("combobox", { name: "Quick Chat 默认 CLI" });
  await user.click(runtimeSelect);
  await user.click(await screen.findByRole("option", { name: "Claude" }));
  vi.mocked(prefApi.updateChatExecutionPreferences).mockRejectedValueOnce(new Error("offline"));

  await user.click(screen.getByRole("button", { name: "保存偏好" }));
  expect((await screen.findByRole("alert")).textContent).toContain("偏好未保存");
  expect(runtimeSelect.textContent).toBe("Claude");
  expect(notify.error).not.toHaveBeenCalled();

  await user.click(screen.getByRole("button", { name: "保存偏好" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledWith("配置已保存"));
  expect(prefApi.updateChatExecutionPreferences).toHaveBeenCalledTimes(2);
});

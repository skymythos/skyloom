// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
import { translate } from "../lib/i18n";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getChatActionModeSettings, getCurrentIdentity, listAvailableModels, listGitConnectors, listSkillSources, listWorkspaceModelPolicies, saveWorkspaceModelPolicy, updateChatActionMode } from "../lib/http-api";
import { getWorkspaceCredentials, getWorkspaceModelDefault, getWorkspaceSettings, selectWorkspaceModelDefault, setWorkspaceCredential, updateWorkspaceSettings } from "../lib/workspace-settings-api";
import { PageColumn, PageFrame } from "../components/product/page";
import { HTTPClientError } from "../lib/http-error";
import { WorkspaceCredentialSettings } from "./workspace-credential-settings";
import { WorkspaceSettingsPage } from "./workspace-settings-page";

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
vi.mock("../lib/http-api", () => ({ getChatActionModeSettings: vi.fn(), updateChatActionMode: vi.fn(), getCurrentIdentity: vi.fn(), listAvailableModels: vi.fn(), listGitConnectors: vi.fn(), listSkillSources: vi.fn(), listWorkspaceModelPolicies: vi.fn(), saveWorkspaceModelPolicy: vi.fn(), listPlatformUsers: vi.fn().mockResolvedValue([]) }));
vi.mock("../lib/workspace-settings-api", async importOriginal => ({ ...await importOriginal<typeof import("../lib/workspace-settings-api")>(), getWorkspaceSettings: vi.fn(), updateWorkspaceSettings: vi.fn(), getWorkspaceModelDefault: vi.fn(), selectWorkspaceModelDefault: vi.fn(), getWorkspaceCredentials: vi.fn(), setWorkspaceCredential: vi.fn(), deleteWorkspaceCredential: vi.fn() }));

const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
const model = { gatewayId: "approved", gatewayName: "Approved Gateway", logicalName: "coding", providerId: "openai", modelId: "approved-model", protocol: "openai-responses" as const };
const workspace = { id: "a", name: "Team A", description: "Shared work", status: "active", revision: 1 };

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "user", workspaceMemberships: [{ workspaceId: "a", workspaceName: "Team A", role: "workspace_admin" }, { workspaceId: "b", workspaceName: "Team B", role: "workspace_member" }] } as Awaited<ReturnType<typeof getCurrentIdentity>>);
  vi.mocked(getWorkspaceSettings).mockResolvedValue(workspace);
  vi.mocked(listAvailableModels).mockResolvedValue([model]);
  vi.mocked(listGitConnectors).mockResolvedValue([]);
  vi.mocked(listSkillSources).mockResolvedValue([]);
  vi.mocked(getWorkspaceCredentials).mockResolvedValue([{ workspaceId: "a", gatewayId: "approved", configured: true, revision: 1 }]);
  vi.mocked(listWorkspaceModelPolicies).mockResolvedValue([]);
  vi.mocked(getWorkspaceModelDefault).mockResolvedValue({ workspaceId: "a", modelKey: "", revision: 0 });
});
afterEach(() => {
  cleanup();
  delete window.__FUSION_CONFIG__;
});

function RouteSearchProbe() {
  const { search } = useLocation();
  return <output data-testid="route-search">{search}</output>;
}

function renderSettings(section = "basic", workspaceId = "a") {
  const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/w/${workspaceId}/workspace-settings?section=${section}`]}>
        <Routes>
          <Route path="/w/:workspaceId/workspace-settings" element={<><WorkspaceSettingsPage /><RouteSearchProbe /></>} />
          <Route path="/w/:workspaceId/connectors" element={<><PageFrame><PageColumn variant="settings"><WorkspaceCredentialSettings workspaceId={workspaceId} /></PageColumn></PageFrame><RouteSearchProbe /></>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return client;
}

describe("工作区设置", () => {
  it("基本信息等待保存时展示忙碌按钮，完成后只反馈一次", async () => {
    let finish!: (value: typeof workspace) => void;
    vi.mocked(updateWorkspaceSettings).mockReturnValue(new Promise(resolve => { finish = resolve; }));
    const user = userEvent.setup();
    renderSettings();
    const input = await screen.findByLabelText("工作区名称");
    await user.type(input, " updated");
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    const saving = await screen.findByRole("button", { name: "正在保存…" });
    expect(saving.getAttribute("aria-busy")).toBe("true");
    expect(saving).toHaveProperty("disabled", true);
    expect(saving.querySelector("svg")).toBeTruthy();
    expect(notify.success).not.toHaveBeenCalled();
    await act(async () => { finish({ ...workspace, name: "Team A updated", revision: 2 }); });
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
    expect(screen.getByRole("button", { name: "保存设置" }).getAttribute("aria-busy")).toBe("false");
  });

  it("工作策略即时保存失败原位反馈，重试成功统一通知", async () => {
    const policy = { userDefault: { mode: "smart_approval" as const, revision: 0 }, workspaceMaximum: { mode: "automatic" as const, revision: 2 }, requestedMode: "smart_approval" as const, effectiveMode: "smart_approval" as const, limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" };
    vi.mocked(getChatActionModeSettings).mockResolvedValue(policy);
    vi.mocked(updateChatActionMode).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ ...policy, workspaceMaximum: { mode: "confirm_each", revision: 3 } });
    const user = userEvent.setup();
    renderSettings("policy");
    const option = await screen.findByRole("radio", { name: /每次确认/ });
    await user.click(option);
    await screen.findByRole("alert");
    expect(notify.success).not.toHaveBeenCalled();
    expect(notify.error).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "保存设置" })).toBeNull();
    await user.click(option);
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
    expect(updateChatActionMode).toHaveBeenLastCalledWith({ workspaceId: "a", scope: "workspace_maximum", mode: "confirm_each", expectedRevision: 2 });
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.queryByText("设置已保存")).toBeNull();
    expect(option.getAttribute("aria-checked")).toBe("true");
  });

  it("旧通知连接分区按未知分区处理，不再进入连接管理", async () => {
    renderSettings("notifications");
    expect(await screen.findByRole("heading", { name: "基本信息", level: 1 })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Webhooks", level: 1 })).toBeNull();
  });

  it("只按目标成员关系放开管理权限", async () => {
    renderSettings("basic", "b");
    await screen.findByText("需要当前工作区的管理员权限");
    expect(getWorkspaceSettings).not.toHaveBeenCalled();
    expect(screen.queryByLabelText("工作区名称")).toBeNull();
  });

  it("基本信息保存携带工作区和加载时的版本", async () => {
    vi.mocked(updateWorkspaceSettings).mockResolvedValue({ ...workspace, name: "New name", revision: 2 });
    const user = userEvent.setup();
    renderSettings();
    const name = await screen.findByLabelText("工作区名称");
    await user.clear(name);
    await user.type(name, "New name");
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(updateWorkspaceSettings).toHaveBeenCalledWith({ workspaceId: "a", name: "New name", description: "Shared work", expectedRevision: 1 }));
    expect(screen.queryByLabelText(/运行环境|资源申请/)).toBeNull();
  });

  it("改名后失效平台工作区名单缓存并保留无关缓存", async () => {
    vi.mocked(updateWorkspaceSettings).mockResolvedValue({ ...workspace, name: "New name", revision: 2 });
    const user = userEvent.setup();
    const client = renderSettings();
    client.setQueryData(["admin", "workspaces"], [{ id: "a", name: "Team A" }]);
    client.setQueryData(["unrelated", "workspaces"], [{ id: "a", name: "Team A" }]);
    await user.clear(await screen.findByLabelText("工作区名称"));
    await user.type(screen.getByLabelText("工作区名称"), "New name");
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(client.getQueryState(["admin", "workspaces"])?.isInvalidated).toBe(true));
    expect(client.getQueryState(["unrelated", "workspaces"])?.isInvalidated).toBe(false);
  });

  it("共享凭据保留失败草稿，刷新成功后显式使用最新版本", async () => {
    vi.mocked(setWorkspaceCredential).mockRejectedValueOnce(new Error("revision conflict")).mockResolvedValueOnce({ workspaceId: "a", gatewayId: "approved", configured: true, revision: 3 });
    vi.mocked(getWorkspaceCredentials).mockResolvedValueOnce([{ workspaceId: "a", gatewayId: "approved", configured: true, revision: 1 }]).mockResolvedValueOnce([{ workspaceId: "a", gatewayId: "approved", configured: true, revision: 2 }]);
    const user = userEvent.setup();
    const client = renderSettings("credentials");
    client.setQueryData(["user", "user", "llm-credentials", "a"], [{ gatewayId: "approved", configured: false, revision: 0 }]);
    expect(await screen.findByText(/供本工作区尚未分配个人模型凭据的成员兜底使用/)).toBeTruthy();
    await user.click(await screen.findByRole("button", { name: "更新凭据" }));
    const dialog = screen.getByRole("dialog");
    const input = within(dialog).getByLabelText("新密钥或 Token") as HTMLInputElement;
    expect(input.type).toBe("password");
    expect(input.value).toBe("");
    await user.type(input, "test-only-secret");
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await within(dialog).findByRole("alert");
    expect(input.value).toBe("test-only-secret");
    expect((within(dialog).getByRole("button", { name: "保存设置" }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(dialog).getByRole("button", { name: "刷新状态" }));
    await waitFor(() => expect((within(dialog).getByRole("button", { name: "保存设置" }) as HTMLButtonElement).disabled).toBe(false));
    expect(input.value).toBe("test-only-secret");
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(setWorkspaceCredential).toHaveBeenLastCalledWith("llm", "a", "approved", "test-only-secret", 2));
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
    expect(client.getQueryState(["user", "user", "llm-credentials", "a"])?.isInvalidated).toBe(true);
    expect(notify.error).not.toHaveBeenCalled();
    expect(JSON.stringify(client.getQueryData(["workspace-credentials", "a", "llm"]))).not.toContain("test-only-secret");
    expect(JSON.stringify(localStorage)).not.toContain("test-only-secret");
  });

  it("工作区凭据仅保留 LLM 和 Git，键盘切换仍可处理授权失效", async () => {
    vi.mocked(listGitConnectors).mockResolvedValue([{ id: "shared-git", name: "Shared Git", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]);
    vi.mocked(getWorkspaceCredentials).mockImplementation(async kind => [{ workspaceId: "a", ...(kind === "git" ? { connectorId: "shared-git" } : { gatewayId: "approved" }), configured: false, needsReauthorization: true, revision: 2 }]);
    const user = userEvent.setup();
    renderSettings("credentials");
    await screen.findByRole("button", { name: "更新凭据" });
    const llm = screen.getByRole("tab", { name: "LLM" });
    llm.focus();
    await user.keyboard("{ArrowRight}");
    await screen.findByText("Shared Git");
    expect(screen.getByRole("tab", { name: "Git" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByRole("tab", { name: "Embedding" })).toBeNull();
    expect(screen.getAllByRole("tab").map(tab => tab.textContent)).toEqual(["LLM", "Git"]);
    expect(getWorkspaceCredentials).toHaveBeenCalledWith("git", "a");
    expect(screen.getByText("需要重新授权")).toBeTruthy();
  });

  it("共享凭据对齐设置轨道、支持 URL 页签同步、消除重复标题并显示禁用原因", async () => {
    vi.mocked(listGitConnectors).mockResolvedValue([
      { id: "github-com", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 },
      { id: "gitlab-com", name: "gitlab-com", provider: "gitlab", baseUrl: "https://gitlab.com", apiBaseUrl: "https://gitlab.com/api/v4", enabled: false, revision: 1 },
    ]);
    vi.mocked(listSkillSources).mockResolvedValue([]);
    vi.mocked(getWorkspaceCredentials).mockResolvedValue([]);
    const user = userEvent.setup();
    renderSettings("credentials&tab=git");
    await screen.findByText("https://gitlab.com");
    expect(document.querySelector('[data-slot="page-column"]')?.getAttribute("data-variant")).toBe("settings");
    expect(document.querySelector('[data-slot="page-description"]')).toBeNull();
    expect(screen.getByRole("tab", { name: "Git" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByRole("heading", { name: "Git", level: 2 })).toBeNull();
    expect(screen.getAllByText("gitlab-com")).toHaveLength(1);
    expect(screen.getByText("平台未启用")).toBeTruthy();
    const table = screen.getByRole("table", { name: "Git" });
    expect(within(table).getByRole("columnheader", { name: "操作" })).toBeTruthy();
    expect(within(table).queryByRole("columnheader", { name: "共享凭据" })).toBeNull();
    const gitlabRow = within(table).getByText("gitlab-com").closest("tr")!;
    expect(within(gitlabRow).getByRole("button", { name: "配置凭据" })).toHaveProperty("disabled", true);
    const githubRow = within(table).getByText("GitHub").closest("tr")!;
    expect(within(githubRow).getByRole("button", { name: "配置凭据" })).toHaveProperty("disabled", false);
    const emptyState = document.querySelector('[data-slot="page-state"][data-kind="empty"]');
    expect(emptyState?.getAttribute("data-size")).toBe("compact");
    await user.click(screen.getByRole("tab", { name: "LLM" }));
    await screen.findByText("Approved Gateway");
    expect(screen.queryByRole("heading", { name: "LLM", level: 2 })).toBeNull();
    expect(screen.getByTestId("route-search").textContent).toBe("?scope=shared");
    await user.click(screen.getByRole("tab", { name: "Git" }));
    await waitFor(() => expect(screen.getByTestId("route-search").textContent).toBe("?scope=shared&tab=git"));
  });

  it("模型配额弹窗保存完成关闭后提供单次成功反馈", async () => {
    let finish!: () => void;
    vi.mocked(saveWorkspaceModelPolicy).mockReturnValue(new Promise(resolve => { finish = () => resolve({ workspaceId: "a", modelKey: "approved:coding", enabled: true, monthlyTokenLimit: 1200, monthlyCostLimitUsd: 0, revision: 1, updatedAt: "", updatedBy: "user" }); }));
    const user = userEvent.setup();
    renderSettings("models");
    await user.click(await screen.findByRole("button", { name: "配置额度" }));
    const dialog = screen.getByRole("dialog");
    const tokens = within(dialog).getByRole("spinbutton", { name: "每月 Token 上限" });
    await user.clear(tokens);
    await user.type(tokens, "1200");
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    const saving = await within(dialog).findByRole("button", { name: "正在保存…" });
    expect(saving.getAttribute("aria-busy")).toBe("true");
    expect(saving).toHaveProperty("disabled", true);
    expect(notify.success).not.toHaveBeenCalled();
    await act(async () => { finish(); });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(saveWorkspaceModelPolicy).toHaveBeenCalledWith(expect.objectContaining({ monthlyTokenLimit: 1200, expectedRevision: 0 }));
    expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存");
  });

  it.each([true, false])("模型配额字段跟随使用开关禁用，切换保留额度（初始允许=%s）", async enabled => {
    const policy = { workspaceId: "a", modelKey: "approved:coding", enabled, monthlyTokenLimit: 1200, monthlyCostLimitUsd: 10, revision: 2, updatedAt: "", updatedBy: "user" };
    vi.mocked(listWorkspaceModelPolicies).mockResolvedValue([policy]);
    vi.mocked(saveWorkspaceModelPolicy).mockResolvedValue({ ...policy, enabled: false, revision: 3 });
    const user = userEvent.setup();
    renderSettings("models");
    await user.click(await screen.findByRole("button", { name: "配置额度" }));
    const dialog = screen.getByRole("dialog");
    const access = within(dialog).getByRole("combobox", { name: "模型访问权限" });
    const tokens = within(dialog).getByRole("spinbutton", { name: "每月 Token 上限" });
    const cost = within(dialog).getByRole("spinbutton", { name: "每月费用上限（USD）" });
    expect(tokens).toHaveProperty("disabled", !enabled);
    expect(cost).toHaveProperty("disabled", !enabled);
    await user.click(access);
    await user.click(screen.getByRole("option", { name: "禁止使用" }));
    expect(tokens).toHaveProperty("disabled", true);
    expect(cost).toHaveProperty("disabled", true);
    await user.type(tokens, "999"); await user.type(cost, "999");
    expect(tokens).toHaveProperty("value", "1200");
    expect(cost).toHaveProperty("value", "10");
    await user.click(access);
    await user.click(screen.getByRole("option", { name: "允许使用" }));
    expect(tokens).toHaveProperty("disabled", false);
    expect(cost).toHaveProperty("disabled", false);
    expect(tokens).toHaveProperty("value", "1200");
    expect(cost).toHaveProperty("value", "10");
    await user.click(access);
    await user.click(screen.getByRole("option", { name: "禁止使用" }));
    const save = within(dialog).getByRole("button", { name: "保存设置" });
    expect(save).toHaveProperty("disabled", false);
    await user.click(save);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(saveWorkspaceModelPolicy).toHaveBeenCalledWith(expect.objectContaining({ enabled: false, monthlyTokenLimit: 1200, monthlyCostLimitUsd: 10, expectedRevision: 2 }));
  });

  it("模型配额服务异常保留10美元草稿，允许原位重试而不误报冲突", async () => {
    const policy = { workspaceId: "a", modelKey: "approved:coding", enabled: true, monthlyTokenLimit: 0, monthlyCostLimitUsd: 10, revision: 1, updatedAt: "", updatedBy: "user" };
    vi.mocked(saveWorkspaceModelPolicy).mockRejectedValueOnce(new HTTPClientError(500, "experience.failed", "database error")).mockResolvedValueOnce(policy);
    const user = userEvent.setup();
    renderSettings("models");
    await user.click(await screen.findByRole("button", { name: "配置额度" }));
    const dialog = screen.getByRole("dialog");
    const cost = within(dialog).getByRole("spinbutton", { name: "每月费用上限（USD）" });
    await user.clear(cost); await user.type(cost, "10");
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    const error = await within(dialog).findByRole("alert");
    expect(error.textContent).not.toContain("其他人修改");
    expect(cost).toHaveProperty("value", "10");
    expect(within(dialog).getByRole("button", { name: "保存设置" })).toHaveProperty("disabled", false);
    expect(notify.success).not.toHaveBeenCalled();
    expect(notify.error).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(saveWorkspaceModelPolicy).toHaveBeenLastCalledWith(expect.objectContaining({ monthlyCostLimitUsd: 10, expectedRevision: 0 }));
    expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存");
  });

  it("模型配额按错误类别显示请求校验和权限失败", async () => {
    vi.mocked(saveWorkspaceModelPolicy).mockRejectedValueOnce(new HTTPClientError(400, "http.invalid_request", "unknown field")).mockRejectedValueOnce(new HTTPClientError(403, "experience.forbidden", "forbidden"));
    const user = userEvent.setup();
    renderSettings("models");
    await user.click(await screen.findByRole("button", { name: "配置额度" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    expect((await within(dialog).findByRole("alert")).textContent).toBe(translate("zh-CN", "errors.invalidInput"));
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(within(dialog).getByRole("alert").textContent).toBe(translate("zh-CN", "errors.forbidden")));
    expect(within(dialog).queryByRole("button", { name: "刷新状态" })).toBeNull();
  });

  it("模型配额真正冲突阻止重试，刷新失败保留草稿，刷新成功使用新版本", async () => {
    const policy = { workspaceId: "a", modelKey: "approved:coding", enabled: true, monthlyTokenLimit: 0, monthlyCostLimitUsd: 5, revision: 2, updatedAt: "", updatedBy: "user" };
    vi.mocked(listWorkspaceModelPolicies).mockResolvedValueOnce([]).mockRejectedValueOnce(new Error("offline")).mockResolvedValue([policy]);
    vi.mocked(saveWorkspaceModelPolicy).mockRejectedValueOnce(new HTTPClientError(409, "experience.conflict", "conflict")).mockResolvedValueOnce({ ...policy, monthlyCostLimitUsd: 10, revision: 3 });
    const user = userEvent.setup();
    renderSettings("models");
    await user.click(await screen.findByRole("button", { name: "配置额度" }));
    const dialog = screen.getByRole("dialog");
    const cost = within(dialog).getByRole("spinbutton", { name: "每月费用上限（USD）" });
    await user.clear(cost); await user.type(cost, "10");
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await within(dialog).findByText("配置已被其他人修改。请刷新后重新确认修改。");
    expect(within(dialog).getByRole("button", { name: "保存设置" })).toHaveProperty("disabled", true);
    await user.click(within(dialog).getByRole("button", { name: "刷新状态" }));
    await within(dialog).findByText("刷新失败，草稿已保留。请稍后重试。");
    expect(cost).toHaveProperty("value", "10");
    expect(within(dialog).getByRole("button", { name: "保存设置" })).toHaveProperty("disabled", true);
    await user.click(within(dialog).getByRole("button", { name: "刷新状态" }));
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "保存设置" })).toHaveProperty("disabled", false));
    expect(cost).toHaveProperty("value", "10");
    await user.click(within(dialog).getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(saveWorkspaceModelPolicy).toHaveBeenLastCalledWith(expect.objectContaining({ monthlyCostLimitUsd: 10, expectedRevision: 2 }));
  });

  it("模型默认值可恢复继承，并且不获取平台凭据", async () => {
    vi.mocked(selectWorkspaceModelDefault).mockResolvedValue({ workspaceId: "a", modelKey: "approved:coding", revision: 1 });
    const user = userEvent.setup();
    renderSettings("models");
    await user.click(await screen.findByRole("combobox", { name: "新任务默认模型" }));
    await user.click(screen.getByRole("option", { name: "Approved Gateway / coding" }));
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(selectWorkspaceModelDefault).toHaveBeenCalledWith({ workspaceId: "a", modelKey: "approved:coding", expectedRevision: 0 }));
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  });
});


it("基本信息冲突后的刷新失败保留名称草稿", async () => {
  vi.mocked(updateWorkspaceSettings).mockRejectedValue(new HTTPClientError(409, "conflict", "conflict"));
  vi.mocked(getWorkspaceSettings).mockResolvedValueOnce(workspace).mockRejectedValueOnce(new Error("offline"));
  const user = userEvent.setup();
  renderSettings();
  const name = await screen.findByLabelText("工作区名称");
  await user.clear(name);
  await user.type(name, "Unsaved name");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByRole("alert");
  await user.click(screen.getByRole("button", { name: "刷新状态" }));
  await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "刷新状态" }));
  await screen.findByText("刷新失败，草稿已保留。请稍后重试。");
  expect(name).toHaveProperty("value", "Unsaved name");
  expect(updateWorkspaceSettings).toHaveBeenCalledTimes(1);
});

it("500 保存失败保留草稿并允许直接重试", async () => {
  vi.mocked(updateWorkspaceSettings).mockRejectedValueOnce(new HTTPClientError(500, "failed", "failed")).mockResolvedValueOnce({ ...workspace, name: "Draft", revision: 2 });
  const user = userEvent.setup();
  renderSettings();
  const name = await screen.findByLabelText("工作区名称");
  await user.clear(name); await user.type(name, "Draft");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByRole("alert");
  expect(name).toHaveProperty("value", "Draft");
  expect(notify.success).not.toHaveBeenCalled();
  expect(notify.error).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
  expect(updateWorkspaceSettings).toHaveBeenCalledTimes(2);
});

it("409 阻止重试，刷新取消保留草稿，确认后加载最新版本", async () => {
  vi.mocked(updateWorkspaceSettings).mockRejectedValueOnce(new HTTPClientError(409, "conflict", "conflict")).mockResolvedValueOnce({ ...workspace, name: "Final", revision: 3 });
  vi.mocked(getWorkspaceSettings).mockResolvedValueOnce(workspace).mockResolvedValue({ ...workspace, name: "Latest", revision: 2 });
  const user = userEvent.setup(); renderSettings();
  const name = await screen.findByLabelText("工作区名称");
  await user.clear(name); await user.type(name, "Draft");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByRole("alert");
  expect(screen.getByRole("button", { name: "保存设置" })).toHaveProperty("disabled", true);
  await user.click(screen.getByRole("button", { name: "刷新状态" }));
  await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "取消" }));
  expect(name).toHaveProperty("value", "Draft");
  expect(getWorkspaceSettings).toHaveBeenCalledTimes(1);
  await user.click(screen.getByRole("button", { name: "刷新状态" }));
  await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "刷新状态" }));
  await waitFor(() => expect(name).toHaveProperty("value", "Latest"));
  await user.clear(name); await user.type(name, "Final");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(updateWorkspaceSettings).toHaveBeenLastCalledWith({ workspaceId: "a", name: "Final", description: "Shared work", expectedRevision: 2 }));
});

it("未改名的默认工作区在中文下显示「默认」，仅改描述时保留后端 Default 且允许重命名", async () => {
  const defaultWorkspace = { id: "a", name: "Default", description: "初始描述", status: "active", revision: 1, public: true };
  vi.mocked(getWorkspaceSettings).mockResolvedValue(defaultWorkspace);
  vi.mocked(updateWorkspaceSettings)
    .mockResolvedValueOnce({ ...defaultWorkspace, description: "新描述", revision: 2 })
    .mockResolvedValueOnce({ ...defaultWorkspace, name: "研发中心", description: "新描述", revision: 3 });
  const user = userEvent.setup();
  renderSettings();

  const name = await screen.findByLabelText("工作区名称");
  expect(name).toHaveProperty("value", "默认");
  expect(screen.getByRole("heading", { name: "基本信息" }).closest("header")?.textContent).toContain("默认");
  expect(screen.getByRole("button", { name: "保存设置" })).toHaveProperty("disabled", true);

  const description = screen.getByLabelText("工作区描述");
  await user.clear(description);
  await user.type(description, "新描述");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(updateWorkspaceSettings).toHaveBeenNthCalledWith(1, { workspaceId: "a", name: "Default", description: "新描述", expectedRevision: 1 }));
  expect(name).toHaveProperty("value", "默认");

  await user.clear(name);
  await user.type(name, "研发中心");
  await user.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(updateWorkspaceSettings).toHaveBeenNthCalledWith(2, { workspaceId: "a", name: "研发中心", description: "新描述", expectedRevision: 2 }));
  expect(name).toHaveProperty("value", "研发中心");
});

it("仅拥有 workspace.members:read 时不请求 workspace.get 且不阻断成员页", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValueOnce({
    userId: "narrow-user",
    platformRole: "member",
    workspaceMemberships: [{ workspaceId: "a", workspaceName: "Team A", role: "workspace_viewer", permissions: ["workspace.members:read"] }],
  } as Awaited<ReturnType<typeof getCurrentIdentity>>);
  renderSettings("members", "a");
  expect(await screen.findByRole("heading", { name: "成员与权限", level: 1 })).toBeTruthy();
  expect(getWorkspaceSettings).not.toHaveBeenCalled();
  expect(screen.queryByText("保存失败")).toBeNull();
});

it("CE 模式下工作区管理员直连 roles 分区提示社区版不支持自定义角色", async () => {
  window.__FUSION_CONFIG__ = { workMode: "all", edition: "ce" };
  renderSettings("roles", "a");
  expect(await screen.findByText("社区版不支持自定义角色")).toBeTruthy();
  expect(screen.queryByText("需要当前工作区的管理员权限")).toBeNull();
  expect(getWorkspaceSettings).not.toHaveBeenCalled();
});

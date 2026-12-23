// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ComponentProps } from "react";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { listLogicalEnvironments } from "../lib/environment-config-api";
import { ApiClientError } from "../api/errors";
import { createTask, getCurrentIdentity, getCustomConnectorAuthorizations, getGitIssue, getPlatformAgentModel, getUserGitCredentials, getUserLLMCredentials, listAccessibleKnowledgeBases, listAvailableModels, listCapabilities, listFlowDefinitions, listGitRepositories, listGitConnectors, listGitBranches, listRequirementSources, listWorkNodeDefinitions } from "../lib/http-api";
import { listAvailableTrackerConnectors, listTrackerCredentialStatuses, readTrackerIssue } from "../lib/tracker-issue";
import type { RequirementSource, TaskSnapshot } from "../lib/types";
import { CreateTaskPage, createTaskDraftFromSnapshot } from "./create-task-page";
import { CreateTaskDrawer } from "../components/create-task-drawer";
import { skybotPersonalRunnerStatus } from "../api/generated/skybot-personal-runner/skybot-personal-runner";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { AssistantAuthoringProvider } from "../components/assistant-authoring-context";

vi.mock("../lib/environment-config-api", () => ({ listLogicalEnvironments: vi.fn().mockResolvedValue([{ id: "development", name: "Development", revision: 1, createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" }]), listArtifactEnvironmentTemplateReleases: vi.fn().mockResolvedValue([]) }));

vi.mock("../api/generated/skybot-personal-runner/skybot-personal-runner", async original => ({
  ...await original<typeof import("../api/generated/skybot-personal-runner/skybot-personal-runner")>(),
  skybotPersonalRunnerStatus: vi.fn(),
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
  getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "" }),
  createTask: vi.fn(),
  getGitIssue: vi.fn().mockResolvedValue({ connectorId: "github-com", provider: "github", repository: "SkyMythos-ai/fusion-harness", key: "42", title: "自动填写 Issue 标题", webUrl: "https://github.com/SkyMythos-ai/fusion-harness/issues/42", state: "open" }),
	getPlatformAgentModel: vi.fn().mockImplementation(() => Promise.reject(new ApiClientError(403, "auth.forbidden", "Platform operator required", {}))),
  getUserLLMCredentials: vi.fn().mockResolvedValue([{ gatewayId: "gateway-1", configured: true, revision: 1 }]),
	getUserGitCredentials: vi.fn().mockResolvedValue([{ connectorId: "github-com", configured: true, revision: 1 }]),
	listGitConnectors: vi.fn().mockResolvedValue([{ id: "github-com", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]),
	listGitRepositories: vi.fn().mockResolvedValue([{ connectorId: "github-com", provider: "github", fullName: "SkyMythos-ai/fusion-harness", cloneUrl: "https://github.com/SkyMythos-ai/fusion-harness.git", webUrl: "https://github.com/SkyMythos-ai/fusion-harness", defaultBranch: "main", private: true }]),
	listGitBranches: vi.fn().mockResolvedValue([{ name: "main", protected: true }, { name: "develop", protected: false }]),
  listAvailableModels: vi.fn().mockResolvedValue([{ gatewayId: "gateway-1", gatewayName: "Gateway", logicalName: "coding", providerId: "openai", modelId: "gpt-5", protocol: "openai-responses", supportedProtocols: ["openai-responses"] }]),
  listAgentRuntimeCatalog: vi.fn().mockResolvedValue([{ runtimeId: "codex", requiresTokenCapacities: false, displayName: "Codex CLI", modelProtocols: ["openai-responses"] }, { runtimeId: "claude", requiresTokenCapacities: false, displayName: "Claude Code", modelProtocols: ["anthropic-messages"] }, { runtimeId: "pi", requiresTokenCapacities: true, displayName: "Pi", modelProtocols: ["anthropic-messages", "openai-responses", "openai-chat-completions"] }]),
  listAccessibleKnowledgeBases: vi.fn().mockResolvedValue([
    { id: "kb-platform", organizationId: "org-1", ownerWorkspaceId: "platform-engineering", scope: "workspace", name: "平台工程知识库", description: "工程规范与架构决策", status: "active", revision: 1, createdBy: "user-1", createdAt: "2026-08-01T00:00:00Z", updatedAt: "2026-08-01T00:00:00Z" },
    { id: "kb-product", organizationId: "org-1", ownerWorkspaceId: "product", scope: "public", name: "产品需求库", description: "产品需求与用户研究", status: "active", revision: 1, createdBy: "user-2", createdAt: "2026-08-01T00:00:00Z", updatedAt: "2026-08-01T00:00:00Z" },
  ]),
  getCustomConnectorAuthorizations: vi.fn().mockResolvedValue([]),
  resolveCapabilities: vi.fn().mockImplementation(({ references }: { references: { kind: "mcp"; name: string; version: string }[] }) => Promise.resolve({ locks: references.map(reference => ({ ...reference, scope: "public", version: "1.0.0" })) })),
  listFlowDefinitions: vi.fn().mockResolvedValue([]),
  listCapabilities: vi.fn().mockImplementation(({ kind }: { kind: string }) => Promise.resolve(kind === "skill" ? [{ name: "knowledge-recall", tags: { latest: "1.0.0" } }] : [{ kind: "mcp", name: "github", scope: "public", tags: { latest: "1.0.0" }, releases: [{ version: "1.0.0", manifest: { raw: "spec: {type: remote}" } }] }])),
  listRequirementSources: vi.fn().mockResolvedValue([{ id: "markdown", builtIn: true }, { id: "git-issue", builtIn: true }]),
  listWorkNodeDefinitions: vi.fn().mockResolvedValue([]),
}));

// 只替换网络边界的三个请求；站点匹配与错误归类等纯函数用真实实现。
vi.mock("../lib/tracker-issue", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/tracker-issue")>();
  return { ...actual, listAvailableTrackerConnectors: vi.fn(), listTrackerCredentialStatuses: vi.fn(), readTrackerIssue: vi.fn() };
});

const linearConnector = { id: "linear", name: "Linear", provider: "linear", baseUrl: "https://linear.app", apiBaseUrl: "https://api.linear.app/graphql", enabled: true, revision: 1 };
const linearIssue = { connectorId: "linear", provider: "linear", repository: "ENG", key: "ENG-123", title: "支付回调偶发超时", webUrl: "https://linear.app/acme/issue/ENG-123/payment-timeout", state: "In Progress" };
const trackerSource = (id: "linear" | "jira") => ({ id, builtIn: false } as unknown as RequirementSource);

beforeEach(() => {
  window.scrollTo = vi.fn();
  vi.mocked(createTask).mockReset();
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "" } as never);
  vi.mocked(skybotPersonalRunnerStatus).mockResolvedValue({
    code: "ok", info: "", data: { enabled: false, paired: false, online: false, connected: false, pending: false, models: [] },
  });
  vi.mocked(listAvailableTrackerConnectors).mockResolvedValue([]);
  vi.mocked(listTrackerCredentialStatuses).mockResolvedValue([]);
  vi.mocked(readTrackerIssue).mockResolvedValue(linearIssue);
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); sessionStorage.clear(); localStorage.removeItem("fusion-language"); vi.clearAllMocks(); });

function renderCreateTask(props: ComponentProps<typeof CreateTaskPage> = {}) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const page = props.mode === "drawer" ? <CreateTaskDrawer initialDraft={props.initialDraft} onClose={props.onCancel ?? vi.fn()} onCreated={props.onCreated ?? vi.fn()} /> : <CreateTaskPage {...props} />;
  return render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks/new"]}><Routes><Route path="/w/:workspaceId/tasks/new" element={page} /><Route path="/w/:workspaceId/tasks/:taskId" element={<div>Task detail</div>} /></Routes></MemoryRouter></QueryClientProvider>);
}

async function openSources(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "添加资料" }));
  return screen.findByRole("dialog", { name: "添加资料" });
}

async function selectSourceCategory(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(screen.getByRole("button", { name: new RegExp(`^${name}`) }));
}

async function openTrackerCategory(user: ReturnType<typeof userEvent.setup>, name: "Linear" | "Jira") {
  const dialog = await openSources(user);
  await user.click(within(dialog).getByRole("button", { name: new RegExp(`^${name}`) }));
  return dialog;
}

const trackerSourceList = (id: "linear" | "jira"): RequirementSource[] => [{ id: "markdown", builtIn: true }, { id: "git-issue", builtIn: true }, trackerSource(id)];

async function fillRepositoryAndCreate(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByLabelText("仓库"));
  await user.click(await screen.findByRole("option", { name: /SkyMythos-ai\/fusion-harness/ }));
  await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("main"));
  const create = screen.getByRole("button", { name: /创建 Task/ });
  await waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false));
  await user.click(create);
}

describe("CreateTaskPage", () => {
  it("选择官方 API Key 模型后携带网关 ID 创建普通云端 Task", async () => {
    vi.mocked(listAvailableModels).mockResolvedValueOnce([
      { gatewayId: "gateway-1", gatewayName: "Gateway", logicalName: "coding", providerId: "openai", modelId: "gpt-5", protocol: "openai-responses", isDefault: true },
      { gatewayId: "personal-qwen", gatewayName: "Qwen (Singapore)", logicalName: "qwen-plus", providerId: "qwen", modelId: "qwen-plus", protocol: "openai-chat-completions" },
    ]);
    vi.mocked(createTask).mockResolvedValue("task-official");
    const user = userEvent.setup();
    renderCreateTask();
    await waitFor(() => expect(screen.getByLabelText("执行模型").textContent).toContain("coding"));
    await user.click(screen.getByLabelText("执行模型"));
    await user.click(await screen.findByRole("option", { name: /qwen-plus.*API Key/ }));
    await user.type(screen.getByLabelText("任务诉求"), "检查仓库");
    await user.type(screen.getByLabelText("任务名称"), "官方模型任务");
    await fillRepositoryAndCreate(user);
    const submitted = vi.mocked(createTask).mock.lastCall?.[0];
    expect(submitted?.modelRef).toEqual({ gatewayId: "personal-qwen", model: "qwen-plus" });
    expect(submitted?.executionTarget).toEqual({ kind: "sandbox_pool" });
    expect(submitted?.modelSource).toBeUndefined();
  });
  it("抽屉使用兼容 Codex 的个人 API Key 提交仓库和 Flow 到 Sandbox", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "person" } as never);
    vi.mocked(listAvailableModels).mockResolvedValueOnce([
      { gatewayId: "gateway-1", gatewayName: "Gateway", logicalName: "coding", providerId: "openai", modelId: "gpt-5", protocol: "openai-responses", supportedProtocols: ["openai-responses"], isDefault: true },
      { gatewayId: "personal-openai", gatewayName: "OpenAI", logicalName: "gpt-5.4", providerId: "openai", modelId: "gpt-5.4", protocol: "openai-responses", supportedProtocols: ["openai-responses"] },
      { gatewayId: "personal-qwen", gatewayName: "Qwen", logicalName: "qwen-plus", providerId: "qwen", modelId: "qwen-plus", protocol: "openai-chat-completions", supportedProtocols: ["openai-chat-completions"] },
    ]);
    vi.mocked(listFlowDefinitions).mockResolvedValueOnce([{
      scope: "workspace_private", workspaceId: "platform-engineering", name: "codex-flow",
      tags: { latest: "1.0.0" }, tagRevision: 1,
      releases: [{ version: "1.0.0", digest: "a".repeat(64), notes: "", publishedAt: "2026-10-17T00:00:00Z",
        spec: { title: "Codex Flow", worknodes: [{ id: "read", title: "Read", agentRuntime: "codex" }] } }],
    }]);
    vi.mocked(createTask).mockResolvedValueOnce("sandbox-task");
    const onCreated = vi.fn();
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated });

    await waitFor(() => expect(screen.getByLabelText("执行模型").textContent).toContain("coding"));
    await user.click(screen.getByLabelText("执行模型"));
    await user.click(await screen.findByRole("option", { name: /qwen-plus.*API Key/ }));
    await user.click(screen.getByLabelText("任务 Flow"));
    await user.click(await screen.findByRole("option", { name: "Codex Flow · 工作区" }));
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "创建 Task" }).disabled).toBe(true);
    expect(screen.getByLabelText("执行模型").textContent).not.toContain("coding");
    await user.click(screen.getByLabelText("执行模型"));
    expect(screen.queryByRole("option", { name: /qwen-plus.*API Key/ })).toBeNull();
    await user.click(await screen.findByRole("option", { name: /gpt-5.4.*API Key/ }));
    await user.type(screen.getByRole("textbox", { name: "任务诉求" }), "给出测试范围");
    await user.type(screen.getByLabelText("任务名称"), "检查仓库");
    await fillRepositoryAndCreate(user);

    await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sandbox-task"));
    expect(listAvailableModels).toHaveBeenCalledWith("platform-engineering", "personal_task");
    expect(skybotPersonalRunnerStatus).not.toHaveBeenCalled();
    expect(createTask).toHaveBeenCalledWith(expect.objectContaining({
      flowId: "codex-flow", flowVersion: "1.0.0", gitConnectorId: "github-com",
      repository: "https://github.com/SkyMythos-ai/fusion-harness.git", baseBranch: "main",
      modelRef: { gatewayId: "personal-openai", model: "gpt-5.4" }, executionTarget: { kind: "sandbox_pool" },
    }));
    expect(vi.mocked(createTask).mock.lastCall?.[0]).not.toHaveProperty("modelSource");
  });

  it.each(["page", "drawer"] as const)("%s loads user-accessible knowledge without forwarding the query context", async mode => {
    renderCreateTask({ mode });
    await screen.findByRole("textbox", { name: "任务诉求" });
    await waitFor(() => expect(listAccessibleKnowledgeBases).toHaveBeenCalledWith());
  });

  it.each(["page", "drawer"] as const)("%s 禁用存储时仍能输入任务需求", async mode => {
    vi.spyOn(window, "sessionStorage", "get").mockImplementation(() => { throw new DOMException("Denied", "SecurityError"); });
    renderCreateTask({ mode });
    const requirement = await screen.findByRole("textbox", { name: "任务诉求" });
    fireEvent.change(requirement, { target: { value: "保留本次任务输入" } });
    expect((requirement as HTMLTextAreaElement).value).toBe("保留本次任务输入");
    expect(createTask).not.toHaveBeenCalled();
  });

  it("无法解析的原始草稿不被默认表单覆盖，当前会话仍能输入", async () => {
    const key = "fusion:create-task:platform-engineering";
    sessionStorage.setItem(key, "{unfinished draft");
    renderCreateTask();
    const requirement = await screen.findByRole("textbox", { name: "任务诉求" });
    fireEvent.change(requirement, { target: { value: "当前会话输入" } });
    expect((requirement as HTMLTextAreaElement).value).toBe("当前会话输入");
    expect(sessionStorage.getItem(key)).toBe("{unfinished draft");
  });

  it.each(["null", "[]", "42", '"old"'])("合法 JSON 的顶层结构不兼容时保留原始草稿：%s", async raw => {
    const key = "fusion:create-task:platform-engineering";
    sessionStorage.setItem(key, raw);
    renderCreateTask();
    const requirement = await screen.findByRole("textbox", { name: "任务诉求" });
    fireEvent.change(requirement, { target: { value: "当前会话输入" } });
    expect((requirement as HTMLTextAreaElement).value).toBe("当前会话输入");
    expect(sessionStorage.getItem(key)).toBe(raw);
  });

  it("恢复安全字段后不以筛选后的表单覆盖不兼容草稿", async () => {
    const key = "fusion:create-task:platform-engineering";
    const raw = JSON.stringify({ taskName: "保留名称", requirementText: "保留需求", repository: {}, selectedFlow: [], requirementSources: [null], knowledgeBaseIds: [null], flowInputs: { request: {} }, connectorSelections: [null] });
    sessionStorage.setItem(key, raw);
    renderCreateTask();
    expect((await screen.findByLabelText("任务名称") as HTMLInputElement).value).toBe("保留名称");
    const requirement = screen.getByRole("textbox", { name: "任务诉求" }) as HTMLTextAreaElement;
    expect(requirement.value).toBe("保留需求");
    expect(sessionStorage.getItem(key)).toBe(raw);
    fireEvent.change(requirement, { target: { value: "当前会话修改" } });
    expect(requirement.value).toBe("当前会话修改");
    expect(sessionStorage.getItem(key)).toBe(raw);
  });

  it("存储写满及草稿清理失败时仍按创建成功结果导航", async () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("Full", "QuotaExceededError"); });
    vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => { throw new DOMException("Denied", "SecurityError"); });
    vi.mocked(createTask).mockResolvedValueOnce("storage-task");
    renderCreateTask({ initialDraft: { taskName: "存储异常任务", selectedFlow: "intelligent", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", selectedGitConnectorId: "github-com", branch: "main", requirementText: "保留需求", documents: [], workItems: [], flowInputs: {} } });
    const create = await screen.findByRole("button", { name: "创建 Task" });
    await waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false));
    await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("main"));
    await userEvent.setup().click(create);
    expect(await screen.findByText("Task detail")).toBeTruthy();
    expect(createTask).toHaveBeenCalledTimes(1);
  });
  it("restores old drafts without inheriting a personal Feishu selection", async () => {
    sessionStorage.setItem("fusion:create-task:platform-engineering", JSON.stringify({ taskName: "旧任务草稿", selectedFlow: "intelligent", larkConnectionId: "legacy-account" }));
    renderCreateTask();
    await waitFor(() => expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe("旧任务草稿"));
    await waitFor(() => expect(JSON.parse(sessionStorage.getItem("fusion:create-task:platform-engineering")!)).not.toHaveProperty("larkConnectionId"));
    expect(screen.queryByRole("combobox", { name: "Lark / 飞书连接" })).toBeNull();
    const rebuilt = createTaskDraftFromSnapshot({ taskId: "old", title: "重建", flowId: "intelligent", repository: "", baseBranch: "main", larkConnectionId: "legacy-account" } as TaskSnapshot);
    expect(rebuilt).not.toHaveProperty("larkConnectionId");
  });

  it.each([["page", "zh-CN"], ["page", "en"], ["drawer", "zh-CN"], ["drawer", "en"]] as const)("%s %s 真实创建入口仅显示 Flow 字段名称并保留 AI 与 Markdown 上传", async (mode, language) => {
    localStorage.setItem("fusion-language", language);
    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/tasks/new"]}><AssistantAuthoringProvider><Routes><Route path="/w/:workspaceId/tasks/new" element={mode === "page" ? <CreateTaskPage /> : <CreateTaskDrawer onClose={vi.fn()} onCreated={vi.fn()} />} /></Routes></AssistantAuthoringProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
    const flowLabel = language === "en" ? "Task flow" : "任务 Flow";
    expect(screen.getByRole("combobox", { name: flowLabel })).toBeTruthy();
    expect(screen.queryByRole("combobox", { name: "Lark / 飞书连接" })).toBeNull();
    expect(screen.queryByRole("heading", { name: "Flow" })).toBeNull();
    expect(screen.getByRole("button", { name: language === "en" ? "Help me draft: Task requirement" : "帮我起草：任务诉求" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: language === "en" ? "Add source" : "添加资料" }));
    const dialog = await screen.findByRole("dialog", { name: language === "en" ? "Add sources" : "添加资料" });
    await user.click(within(dialog).getByRole("button", { name: "Markdown" }));
    expect(within(dialog).queryByText(language === "en" ? "Multiple files are supported" : "支持一次选择多个文件")).toBeNull();
    expect(within(dialog).getByLabelText(language === "en" ? "Upload Markdown files" : "上传 Markdown 文件")).toBeTruthy();
  });
  it("选定 Flow 保留正式执行快照，MCP 使用默认个人连接", async () => {
    const assetId = "2c4e3cbe-727a-5ffc-8b5f-405d74abaf14";
    vi.mocked(listFlowDefinitions).mockResolvedValueOnce([{ scope: "workspace_private", workspaceId: "platform-engineering", name: "official-flow", tags: { latest: "1.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", digest: "a".repeat(64), notes: "", publishedAt: "2026-10-17T00:00:00Z", spec: { title: "官方任务查询", worknodes: [{ id: "read", title: "Read", mcp: [`${assetId}@1.0.0`, "github"] }] } }] }]);
    vi.mocked(createTask).mockResolvedValueOnce("official-task");
    const user = userEvent.setup();
    renderCreateTask({ initialDraft: { taskName: "官方能力任务", selectedFlow: "official-flow", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", selectedGitConnectorId: "github-com", branch: "main", documents: [{ kind: "prd", title: "需求", source: "Markdown", version: "1", content: "读取任务" }], workItems: [], flowInputs: {} } });
    expect(screen.queryByRole("combobox", { name: "MCP 配置环境" })).toBeNull();
    expect(listLogicalEnvironments).not.toHaveBeenCalled();
    const create = await screen.findByRole("button", { name: "创建 Task" });
    await waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false));
    await user.click(create);
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createTask).mock.calls[0][0]).toMatchObject({ flowId: "official-flow", flowVersion: "1.0.0", artifactConfiguration: { environmentId: "default", artifacts: [{ kind: "mcp", id: assetId, version: "1.0.0", templateVersion: "1.0.0" }] } });
  });

  it.each(["page", "drawer"] as const)("%s ignores legacy MCP environment and uses the default personal connection when rebuilding", async mode => {
    const assetId = "2c4e3cbe-727a-5ffc-8b5f-405d74abaf14";
    vi.mocked(listFlowDefinitions).mockResolvedValueOnce([{ scope: "workspace_private", workspaceId: "platform-engineering", name: "official-flow", tags: { latest: "1.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", digest: "a".repeat(64), notes: "", publishedAt: "2026-10-17T00:00:00Z", spec: { title: "官方任务查询", worknodes: [{ id: "read", title: "Read", mcp: [`${assetId}@1.0.0`] }] } }] }]);
    vi.mocked(createTask).mockResolvedValueOnce("rebuilt-task");
    renderCreateTask({ mode, initialDraft: { mcpEnvironmentId: "development", taskName: "重建", selectedFlow: "official-flow", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", selectedGitConnectorId: "github-com", branch: "main", requirementText: "Read selected MCP", documents: [], workItems: [], flowInputs: {} } });
    expect(screen.queryByRole("combobox", { name: "MCP 配置环境" })).toBeNull();
    const create = screen.getByRole("button", { name: "创建 Task" });
    await waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false));
    await userEvent.setup().click(create);
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createTask).mock.calls[0][0].artifactConfiguration?.environmentId).toBe("default");
  });

  it("旧草稿中的环境字段不再阻塞任务或被继续保存", async () => {
    const assetId = "2c4e3cbe-727a-5ffc-8b5f-405d74abaf14";
    vi.mocked(listFlowDefinitions).mockResolvedValueOnce([{ scope: "workspace_private", workspaceId: "platform-engineering", name: "official-flow", tags: { latest: "1.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", digest: "a".repeat(64), notes: "", publishedAt: "2026-10-17T00:00:00Z", spec: { title: "官方任务查询", worknodes: [{ id: "read", title: "Read", mcp: [`${assetId}@1.0.0`] }] } }] }]);
    sessionStorage.setItem("fusion:create-task:platform-engineering", JSON.stringify({ selectedFlow: "official-flow", mcpEnvironmentId: "removed-env" }));
    renderCreateTask();
    await waitFor(() => expect(screen.getByRole("combobox", { name: "任务 Flow" }).textContent).toContain("官方任务查询"));
    expect(screen.queryByRole("combobox", { name: "MCP 配置环境" })).toBeNull();
    expect(screen.queryByText("原 MCP 配置环境已不可用，请重新选择。")).toBeNull();
    expect(listLogicalEnvironments).not.toHaveBeenCalled();
    await waitFor(() => expect(JSON.parse(sessionStorage.getItem("fusion:create-task:platform-engineering")!).mcpEnvironmentId).toBeUndefined());
  });

  it("环境目录不可用仍可创建含 MCP 的任务，不请求环境目录", async () => {
    const assetId = "2c4e3cbe-727a-5ffc-8b5f-405d74abaf14";
    vi.mocked(listFlowDefinitions).mockResolvedValueOnce([{ scope: "workspace_private", workspaceId: "platform-engineering", name: "official-flow", tags: { latest: "1.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", digest: "a".repeat(64), notes: "", publishedAt: "2026-10-17T00:00:00Z", spec: { title: "官方任务查询", worknodes: [{ id: "read", title: "Read", mcp: [`${assetId}@1.0.0`] }] } }] }]);
    vi.mocked(listLogicalEnvironments).mockRejectedValueOnce(new Error("forbidden"));
    vi.mocked(createTask).mockResolvedValueOnce("personal-mcp-task");
    renderCreateTask({ initialDraft: { mcpEnvironmentId: "development", taskName: "个人连接任务", selectedFlow: "official-flow", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", branch: "main", selectedGitConnectorId: "github-com", requirementText: "Read MCP", documents: [], workItems: [], flowInputs: {} } });
    const create = screen.getByRole("button", { name: "创建 Task" });
    await waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false));
    await userEvent.setup().click(create);
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createTask).mock.calls[0][0].artifactConfiguration?.environmentId).toBe("default");
    expect(listLogicalEnvironments).not.toHaveBeenCalled();
  });

  it("does not read MCP environments when no marketplace MCP is selected", async () => {
    renderCreateTask();
    await screen.findByRole("button", { name: "创建 Task" });
    expect(listLogicalEnvironments).not.toHaveBeenCalled();
    expect(screen.queryByRole("combobox", { name: "MCP 配置环境" })).toBeNull();
  });

  it("Flow 模板依赖读取失败时禁止创建并提供重试", async () => {
    vi.mocked(listFlowDefinitions).mockResolvedValueOnce([{ scope: "workspace_private", workspaceId: "platform-engineering", name: "template-flow", tags: { latest: "1.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", digest: "a".repeat(64), notes: "", publishedAt: "2026-10-17T00:00:00Z", spec: { title: "模板任务", worknodes: [{ id: "read", title: "Read", template: { name: "read" } }] } }] }]);
    vi.mocked(listWorkNodeDefinitions).mockRejectedValueOnce(new Error("forbidden"));
    renderCreateTask({ initialDraft: { taskName: "模板任务", selectedFlow: "template-flow", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", selectedGitConnectorId: "github-com", branch: "main", documents: [{ kind: "prd", title: "需求", source: "Markdown", version: "1", content: "读取任务" }], workItems: [], flowInputs: {} } });
    expect(await screen.findByText("无法读取 Flow 的 MCP 依赖，请检查 Flow 与 Agent 的发布配置后重试。")).toBeTruthy();
    expect((screen.getByRole("button", { name: "创建 Task" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole("button", { name: "重新检查" })).toBeTruthy();
    expect(createTask).not.toHaveBeenCalled();
  });

  it.each(["failure", "pending"] as const)("从合并仓库列表选择自建 GitLab，其他站点 %s 不阻断创建", async (scenario) => {
    let finishCatalog: (value: Awaited<ReturnType<typeof listGitRepositories>>) => void = () => {};
    vi.mocked(listGitConnectors).mockResolvedValueOnce([
      { id: "github-com", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 },
      { id: "company-git", name: "Company Git", provider: "gitlab", baseUrl: "https://git.company.example", apiBaseUrl: "https://git.company.example/api/v4", enabled: true, revision: 1 },
    ]);
    vi.mocked(getUserGitCredentials).mockResolvedValueOnce([{ connectorId: "github-com", configured: true, revision: 1 }, { connectorId: "company-git", configured: true, revision: 2 }]);
    if (scenario === "failure") vi.mocked(listGitRepositories).mockRejectedValueOnce(new Error("GitHub temporarily unavailable"));
    else vi.mocked(listGitRepositories).mockImplementationOnce(() => new Promise((resolve) => { finishCatalog = resolve; }));
    vi.mocked(listGitRepositories).mockResolvedValueOnce([
      { connectorId: "company-git", provider: "gitlab", fullName: "platform/service", cloneUrl: "https://git.company.example/platform/service.git", webUrl: "https://git.company.example/platform/service", defaultBranch: "main", private: true },
    ]);
    vi.mocked(createTask).mockResolvedValueOnce("task-git");
    const user = userEvent.setup();
    renderCreateTask();
    if (scenario === "failure") expect(await screen.findByText(/部分站点的仓库列表读取失败/)).toBeTruthy();
    else await waitFor(() => expect((screen.getByRole("combobox", { name: "仓库" }) as HTMLButtonElement).disabled).toBe(false));
    expect(screen.queryByLabelText("Git 服务")).toBeNull();
    await user.click(screen.getByRole("combobox", { name: "仓库" }));
    await user.click(screen.getByRole("option", { name: /Company Git · platform\/service/ }));
    await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("main"));
    await user.type(screen.getByLabelText("任务诉求"), "验证自动 Git 接入");
    await user.type(screen.getByLabelText("任务名称"), "自建 Git 任务");
    await user.click(screen.getByRole("button", { name: "创建 Task" }));
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createTask).mock.calls[0][0]).toMatchObject({ gitConnectorId: "company-git", repository: "https://git.company.example/platform/service.git", baseBranch: "main" });
    expect(listGitBranches).toHaveBeenCalledWith("company-git", "platform/service");
    finishCatalog([]);
  });

  it("旧本机草稿保留内容，确认云端目标后才允许创建，且不查询机器", async () => {
    vi.mocked(createTask).mockResolvedValue("cloud-task");
    const user = userEvent.setup();
    renderCreateTask({ initialDraft: {
      taskName: "待恢复", selectedFlow: "intelligent", selectedGitConnectorId: "github-com",
      repository: "https://github.com/SkyMythos-ai/fusion-harness.git", branch: "main",
      documents: [{ kind: "prd", title: "需求", source: "Markdown", version: "prd.md", content: "# 需求" }],
      workItems: [], flowInputs: {}, executionTarget: { kind: "local_machine", machineId: "offline" },
    } });
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect((screen.getByRole("button", { name: "创建 Task" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByRole("combobox", { name: "运行位置" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "使用个人云电脑" }));
    await waitFor(() => expect((screen.getByRole("button", { name: "创建 Task" }) as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByRole("button", { name: "创建 Task" }));
    await waitFor(() => expect(createTask).toHaveBeenCalledWith(expect.objectContaining({ title: "待恢复", executionTarget: { kind: "sandbox_pool" } })));
  });
  it("资料齐全但缺少个人模型凭据时说明原因，补齐后可创建且固定默认环境", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([]);
    vi.mocked(getUserLLMCredentials).mockResolvedValueOnce([]);
    vi.mocked(createTask).mockResolvedValueOnce("task-default");
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn(), initialDraft: {
      taskName: "pole-instrument Technical Design", selectedFlow: "intelligent",
      selectedGitConnectorId: "github-com", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", branch: "develop",
      documents: [{ kind: "prd", title: "pole-instrument", source: "Markdown file", version: "design.md", content: "# Technical Design" }],
      workItems: [], knowledgeBaseIds: ["kb-platform"], flowInputs: {},
    } });
    await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("develop"));
    const create = screen.getByRole("button", { name: /创建 Task/ });
    expect(await screen.findByText(/请先配置 Gateway 的个人 API Key/)).toBeTruthy();
    expect((create as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole("link", { name: "配置模型凭据" }).getAttribute("href")).toBe("/w/platform-engineering/connectors?connector=model%3Agateway-1");
    await user.click(screen.getByRole("button", { name: "重新检查" }));
    await waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false));
    await user.click(create);
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createTask).mock.calls[0][0]).not.toHaveProperty("larkConnectionId");
    expect(vi.mocked(createTask).mock.calls[0][0]).toMatchObject({
      modelRef: { gatewayId: "gateway-1", model: "coding" }, artifactConfiguration: { environmentId: "default", artifacts: [] },
      knowledgeBaseIds: ["kb-platform"], documents: [{ content: "# Technical Design" }],
    });
    expect(screen.queryByText("运行环境配置")).toBeNull();
    expect(screen.queryByRole("combobox", { name: "运行逻辑环境" })).toBeNull();
  });

  it("个人未分配但工作区共享凭据可用时允许创建 Task 并传递 workspaceId", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([]);
    vi.mocked(getUserLLMCredentials).mockResolvedValueOnce([{ gatewayId: "gateway-1", source: "workspace", configured: true, revision: 1 }]);
    vi.mocked(createTask).mockResolvedValueOnce("task-shared");
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn(), initialDraft: {
      taskName: "workspace fallback task", selectedFlow: "intelligent",
      selectedGitConnectorId: "github-com", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", branch: "develop",
      documents: [{ kind: "prd", title: "spec", source: "Markdown file", version: "spec.md", content: "# Spec" }],
      workItems: [], knowledgeBaseIds: ["kb-platform"], flowInputs: {},
    } });
    await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("develop"));
    const create = screen.getByRole("button", { name: /创建 Task/ }) as HTMLButtonElement;
    await waitFor(() => expect(create.disabled).toBe(false));
    expect(getUserLLMCredentials).toHaveBeenCalledWith(undefined, "platform-engineering");
    await user.click(create);
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
  });

  it("抽屉添加资料位于父遮罩之上，关闭仅退出资料并恢复草稿与焦点", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([]);
    const user = userEvent.setup();
    const onClose = vi.fn();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks/new"]}><Routes><Route path="/w/:workspaceId/tasks/new" element={<CreateTaskDrawer onClose={onClose} onCreated={vi.fn()} />} /></Routes></MemoryRouter></QueryClientProvider>);
    const requirement = await screen.findByRole("textbox", { name: "任务诉求" });
    await user.type(requirement, "保留正在填写的任务");
    const trigger = screen.getByRole("button", { name: "添加资料" });
    const dialog = await openSources(user);
    expect(document.querySelector('[data-slot="dialog-overlay"]')?.classList.contains("z-[129]")).toBe(true);
    expect(dialog.closest('[data-slot="dialog-positioner"]')?.classList.contains("z-[130]")).toBe(true);
    expect(dialog.contains(document.activeElement)).toBe(true);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "添加资料" })).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    expect(onClose).not.toHaveBeenCalled();
    expect((requirement as HTMLTextAreaElement).value).toBe("保留正在填写的任务");
    const reopened = await openSources(user);
    await user.click(within(reopened).getByRole("checkbox", { name: /平台工程知识库/ }));
    await user.click(within(reopened).getByRole("button", { name: "保存 1 项资料" }));
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    expect(onClose).not.toHaveBeenCalled();
    const saved = await openSources(user);
    expect(within(saved).getByRole("checkbox", { name: /平台工程知识库/ }).getAttribute("aria-checked")).toBe("true");
    await user.click(within(saved).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    expect(onClose).not.toHaveBeenCalled();
  });

  it("创建请求进行时保留 Task 抽屉，阻止 Escape、遮罩、关闭和取消", async () => {
    let resolveCreate!: (taskId: string) => void;
    vi.mocked(createTask).mockImplementationOnce(() => new Promise((resolve) => { resolveCreate = resolve; }));
    const user = userEvent.setup();
    const onClose = vi.fn();
    const onCreated = vi.fn();
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={queryClient}><MemoryRouter initialEntries={["/w/platform-engineering/tasks/new"]}><Routes><Route path="/w/:workspaceId/tasks/new" element={<CreateTaskDrawer onClose={onClose} onCreated={onCreated} initialDraft={{ taskName: "保留创建", selectedFlow: "intelligent", selectedGitConnectorId: "github-com", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", branch: "main", documents: [{ kind: "prd", title: "需求", source: "Markdown", version: "prd.md", content: "# 需求" }], workItems: [], knowledgeBaseIds: [], flowInputs: {} }} />} /></Routes></MemoryRouter></QueryClientProvider>);

    const create = await screen.findByRole("button", { name: "创建 Task" });
    await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("main"));
    await user.click(create);
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
    expect(screen.getByRole("dialog", { name: "创建任务" }).getAttribute("aria-busy")).toBe("true");
    expect((screen.getByRole("button", { name: "关闭创建任务抽屉" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "取消" }) as HTMLButtonElement).disabled).toBe(true);

    await user.keyboard("{Escape}");
    fireEvent.pointerDown(document.querySelector('[data-slot="drawer-overlay"]')!);
    expect(screen.getByRole("dialog", { name: "创建任务" })).toBeTruthy();
    expect(onClose).not.toHaveBeenCalled();

    resolveCreate("task-pending");
    await waitFor(() => expect(onCreated).toHaveBeenCalledWith("task-pending"));
    await waitFor(() => expect(screen.getByRole("dialog", { name: "创建任务" }).getAttribute("aria-busy")).toBeNull());
  });

  it.each([
    ["目录读取失败", () => vi.mocked(listAvailableModels).mockRejectedValueOnce(new Error("unavailable")), "可用模型读取失败，请重新检查。"],
    ["凭据读取失败", () => vi.mocked(getUserLLMCredentials).mockRejectedValueOnce(new Error("unavailable")), "模型凭据状态读取失败，请重新检查。"],
    ["无可用模型", () => vi.mocked(listAvailableModels).mockResolvedValueOnce([]), "当前没有可用模型，请联系管理员发布模型并检查工作区使用权限。"],
  ])("%s 时明确解释禁用原因", async (_name, setup, message) => {
    setup();
    renderCreateTask({ mode: "drawer" });
    expect(await screen.findByText(message)).toBeTruthy();
    const create = screen.getByRole("button", { name: /创建 Task/ });
    expect((create as HTMLButtonElement).disabled).toBe(true);
    expect(create.getAttribute("aria-describedby")).toBe("task-submit-feedback");
    expect(createTask).not.toHaveBeenCalled();
  });

  it("提交时在按钮附近列出缺失字段并聚焦填写位置", async () => {
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer" });
    const create = screen.getByRole("button", { name: /创建 Task/ });
    await waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false));
    await user.click(create);
    expect(screen.getByRole("status").textContent).toBe("请填写任务诉求，或至少添加一项资料。");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "任务诉求" })));
    await user.type(screen.getByRole("textbox", { name: "任务诉求" }), "完成测试");
    await user.click(create);
    expect(screen.getByRole("status").textContent).toBe("请填写任务名称。");
    expect(createTask).not.toHaveBeenCalled();
  });

  it("重建只有文字诉求的任务不生成空 Markdown 必填项", async () => {
    vi.mocked(createTask).mockResolvedValueOnce("task-rebuilt");
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn(), initialDraft: {
      requirementText: "完成测试", taskName: "重建任务", selectedFlow: "intelligent",
      selectedGitConnectorId: "github-com", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", branch: "main",
      documents: [], workItems: [], flowInputs: {},
    } });
    const create = screen.getByRole("button", { name: /创建 Task/ });
    await waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false));
    await user.click(create);
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createTask).mock.calls[0][0].documents).toEqual([expect.objectContaining({ content: "完成测试" })]);
  });

	it.each(["page", "drawer"] as const)("%s uses the authorized catalog default without platform management permission", async mode => {
		vi.mocked(listAvailableModels).mockResolvedValueOnce([
			{ gatewayId: "platform", gatewayName: "Gateway", logicalName: "claude-sonnet-5", providerId: "openai", modelId: "claude-sonnet-5", protocol: "openai-responses", supportedProtocols: ["openai-responses"] },
			{ isDefault: true, gatewayId: "platform", gatewayName: "Gateway", logicalName: "gpt-5.6-luna", providerId: "openai", modelId: "gpt-5.6-luna", protocol: "openai-responses", supportedProtocols: ["openai-responses"] },
		]);
		vi.mocked(getUserLLMCredentials).mockResolvedValueOnce([{ gatewayId: "platform", configured: true, revision: 1 }]);
		vi.mocked(createTask).mockResolvedValueOnce("task-platform-model");
		const user = userEvent.setup();
		renderCreateTask({ mode, onCreated: vi.fn() });

		await user.type(await screen.findByRole("textbox", { name: "任务诉求" }), "验证平台 Agent 模型选择。");
		await user.type(screen.getByLabelText("任务名称"), "平台模型任务");
		await user.click(screen.getByLabelText("仓库"));
		await user.click(await screen.findByRole("option", { name: /SkyMythos-ai\/fusion-harness/ }));
		await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("main · 受保护"));
		await user.click(screen.getByRole("button", { name: /创建 Task/ }));

		await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
		expect(vi.mocked(createTask).mock.calls[0][0].modelRef).toEqual({ gatewayId: "platform", model: "gpt-5.6-luna" });
    expect(listAvailableModels).toHaveBeenCalledWith("platform-engineering", "personal_task");
    expect(getPlatformAgentModel).not.toHaveBeenCalled();
	});

  it.each([false, true])("falls back to a credentialed model when the default is missing or uncredentialed (%s)", async isDefault => {
    vi.mocked(listAvailableModels).mockResolvedValueOnce([
      { isDefault, gatewayId: "uncredentialed", gatewayName: "Other", logicalName: "preferred", providerId: "openai", modelId: "preferred", protocol: "openai-responses", supportedProtocols: ["openai-responses"] },
      { gatewayId: "gateway-1", gatewayName: "Gateway", logicalName: "coding", providerId: "openai", modelId: "coding", protocol: "openai-responses", supportedProtocols: ["openai-responses"] },
    ]);
    vi.mocked(createTask).mockResolvedValueOnce("task-fallback");
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn(), initialDraft: {
      requirementText: "验证模型选择", taskName: "默认模型回退", selectedFlow: "intelligent",
      selectedGitConnectorId: "github-com", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", branch: "main",
      documents: [], workItems: [], flowInputs: {},
    } });
    const create = screen.getByRole("button", { name: "创建 Task" });
    await waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false));
    await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("main"));
    await user.click(create);
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createTask).mock.calls[0][0].modelRef).toEqual({ gatewayId: "gateway-1", model: "coding" });
    expect(getPlatformAgentModel).not.toHaveBeenCalled();
  });

  it("creates a task from a direct requirement without requiring an attached source", async () => {
    vi.mocked(createTask).mockResolvedValueOnce("task-direct-requirement");
    const onCreated = vi.fn();
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated });

    const requirement = await screen.findByRole("textbox", { name: "任务诉求" });
    await user.type(requirement, "审查任务创建流程，并补齐缺失事件的测试覆盖。");
    await user.type(screen.getByLabelText("任务名称"), "补齐任务创建测试");
    await user.click(screen.getByLabelText("仓库"));
    await user.click(await screen.findByRole("option", { name: /SkyMythos-ai\/fusion-harness/ }));
    await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("main · 受保护"));

    await user.click(screen.getByRole("button", { name: /创建 Task/ }));

    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
    expect(onCreated).toHaveBeenCalledWith("task-direct-requirement");
    expect(vi.mocked(createTask).mock.calls[0][0]).toMatchObject({
      title: "补齐任务创建测试",
      gitConnectorId: "github-com",
      documents: [{
        kind: "prd",
        title: "Task requirement",
        source: "Direct input",
        version: "inline-v1",
        content: "审查任务创建流程，并补齐缺失事件的测试覆盖。",
      }],
      workItems: [],
      knowledgeBaseIds: [],
    });
  });

  it("restores a frozen direct requirement when rebuilding a task", () => {
    const task: TaskSnapshot = {
      taskId: "task-original",
      workspaceId: "platform-engineering",
      title: "原任务",
      flowId: "intelligent",
      flowVersion: "auto",
      repository: "https://github.com/SkyMythos-ai/fusion-harness.git",
      baseBranch: "main",
      context: {
        objective: "原任务",
        documents: [
          { kind: "prd", title: "Task requirement", source: "Direct input", version: "inline-v1", content: "保留这段直接诉求" },
          { kind: "prd", title: "Extra context", source: "Markdown file", version: "context.md", content: "# 补充资料" },
        ],
        workItems: [],
        flowInputs: {},
        revision: 1,
        frozenAt: "2026-08-29T06:00:00Z",
      },
      model: { gatewayId: "gateway-1", gatewayRevision: 1, profile: "coding", providerId: "openai", modelId: "gpt-5" },
      status: "running",
      worknodes: [],
    };
    task.artifactConfiguration = { environmentId: "development", artifacts: [] };
    task.connectorSelections = [{ capabilityId: "public/issues", slot: "jira", connectorId: "work" }];
    const draft = createTaskDraftFromSnapshot(task);
    expect(draft.mcpEnvironmentId).toBe("development");
    expect(draft.connectorSelections).toEqual(task.connectorSelections);
    draft.connectorSelections![0].connectorId = "other";
    expect(task.connectorSelections[0].connectorId).toBe("work");

    expect(draft.requirementText).toBe("保留这段直接诉求");
    expect(draft.documents).toEqual([
      { kind: "prd", title: "Extra context", source: "Markdown file", version: "context.md", content: "# 补充资料" },
    ]);
  });

  it("restores the repository and branch for a legacy task that predates persisted Git connector selection", async () => {
    renderCreateTask({ initialDraft: {
      sourceTaskId: "task-planning-failed",
      requirementText: "重新运行智能编排",
      taskName: "智能编排任务",
      selectedFlow: "intelligent",
      selectedGitConnectorId: "",
      repository: "https://github.com/SkyMythos-ai/fusion-harness.git",
      repositoryAuthority: "github.com:443",
      branch: "develop",
      documents: [],
      workItems: [],
      flowInputs: {},
    } });

    expect(screen.queryByLabelText("Git 服务")).toBeNull();
    await waitFor(() => expect(screen.getByLabelText("仓库").textContent).toContain("SkyMythos-ai/fusion-harness"));
    await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("develop"));
  });

  it("uses the first source title, then falls through to the next source or filename", async () => {
    const user = userEvent.setup();
    renderCreateTask();
    const markdown = new File(["Intro\n\n# 实现自动任务标题\n\nDetails"], "feature.md", { type: "text/markdown" });
    Object.defineProperty(markdown, "text", { value: () => Promise.resolve("Intro\n\n# 实现自动任务标题\n\nDetails") });

    await openSources(user);
    await selectSourceCategory(user, "Markdown");
    await user.upload(screen.getByLabelText("上传 Markdown 文件"), markdown);
    await selectSourceCategory(user, "Git Issue");
    await user.type(screen.getByLabelText("Git Issue 链接"), "https://github.com/SkyMythos-ai/fusion-harness/issues/42");
    await user.click(screen.getByRole("button", { name: "添加" }));
    await user.click(screen.getByRole("button", { name: "保存 2 项资料" }));
    expect(await screen.findByDisplayValue("实现自动任务标题")).toBeTruthy();
    await waitFor(() => expect(getGitIssue).toHaveBeenCalled());
    expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe("实现自动任务标题");

    await user.click(screen.getByRole("button", { name: "删除 feature.md" }));
    await waitFor(() => expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe("自动填写 Issue 标题"));
    const fallback = new File(["No heading"], "fallback-name.md", { type: "text/markdown" });
    Object.defineProperty(fallback, "text", { value: () => Promise.resolve("No heading") });
    await openSources(user);
    await selectSourceCategory(user, "Markdown");
    await user.upload(screen.getByLabelText("上传 Markdown 文件"), fallback);
    await user.click(screen.getByRole("button", { name: "保存 2 项资料" }));
    await user.click(screen.getByRole("button", { name: "删除 自动填写 Issue 标题" }));
    expect(await screen.findByDisplayValue("fallback-name")).toBeTruthy();
  });

  it("preserves a rebuilt task name when requirement content changes", async () => {
    const user = userEvent.setup();
    renderCreateTask({ initialDraft: {
      taskName: "已有任务标题",
      selectedFlow: "intelligent",
      selectedGitConnectorId: "github-com",
      repository: "",
      branch: "",
      documents: [{ kind: "prd", title: "original", source: "Markdown file", uri: "", version: "original.md", content: "# 原标题" }],
      workItems: [],
      flowInputs: {},
    } });
    const replacement = new File(["# 新来源标题"], "replacement.md", { type: "text/markdown" });
    Object.defineProperty(replacement, "text", { value: () => Promise.resolve("# 新来源标题") });

    await openSources(user);
    await selectSourceCategory(user, "Markdown");
    await user.click(within(screen.getByRole("dialog", { name: "添加资料" })).getByRole("button", { name: "删除 original.md" }));
    await user.upload(screen.getByLabelText("上传 Markdown 文件"), replacement);
    await user.click(screen.getByRole("button", { name: "保存 1 项资料" }));
    expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe("已有任务标题");
  });

  it("resolves a Git Issue title through the configured connector without overwriting a manual name", async () => {
    const user = userEvent.setup();
    renderCreateTask();
    await openSources(user);
    await selectSourceCategory(user, "Git Issue");
    await user.type(screen.getByLabelText("Git Issue 链接"), "https://github.com/SkyMythos-ai/fusion-harness/issues/42");
    await user.click(screen.getByRole("button", { name: "添加" }));
    await user.click(screen.getByRole("button", { name: "保存 1 项资料" }));

    await waitFor(() => expect(getGitIssue).toHaveBeenCalledWith("github-com", "https://github.com/SkyMythos-ai/fusion-harness/issues/42"));
    expect(await screen.findByDisplayValue("自动填写 Issue 标题")).toBeTruthy();

    const taskName = screen.getByLabelText("任务名称");
    await user.clear(taskName);
    await user.type(taskName, "人工指定标题");
    await user.click(screen.getByRole("button", { name: /删除 自动填写 Issue 标题/ }));
    await openSources(user);
    await selectSourceCategory(user, "Git Issue");
    await user.type(screen.getByLabelText("Git Issue 链接"), "https://github.com/SkyMythos-ai/fusion-harness/issues/43");
    await user.click(screen.getByRole("button", { name: "添加" }));
    await user.click(screen.getByRole("button", { name: "保存 1 项资料" }));
    await waitFor(() => expect(getGitIssue).toHaveBeenCalledWith("github-com", "https://github.com/SkyMythos-ai/fusion-harness/issues/43"));
    expect((taskName as HTMLInputElement).value).toBe("人工指定标题");
  });

  it("keeps the parsed Issue identifier as a non-blocking fallback when metadata fails", async () => {
    vi.mocked(getGitIssue).mockRejectedValueOnce(new Error("remote unavailable"));
    const user = userEvent.setup();
    renderCreateTask();
    await openSources(user);
    await selectSourceCategory(user, "Git Issue");
    await user.type(screen.getByLabelText("Git Issue 链接"), "https://github.com/SkyMythos-ai/fusion-harness/issues/42");
    await user.click(screen.getByRole("button", { name: "添加" }));
    await user.click(screen.getByRole("button", { name: "保存 1 项资料" }));

    expect(await screen.findByDisplayValue("GitHub Issue #42")).toBeTruthy();
    await waitFor(() => expect(getGitIssue).toHaveBeenCalled());
    expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe("GitHub Issue #42");
  });

  it("adds mixed requirement sources as independent rows", async () => {
    vi.mocked(listRequirementSources).mockResolvedValueOnce([{ id: "markdown", builtIn: true }, { id: "git-issue", builtIn: true }, { id: "lark", builtIn: false }]);
    const user = userEvent.setup();
    renderCreateTask();
    await openSources(user);
    await selectSourceCategory(user, "Markdown");
    const markdown = new File(["# PRD"], "prd.md", { type: "text/markdown" });
    Object.defineProperty(markdown, "text", { value: () => Promise.resolve("# PRD") });
    await user.upload(screen.getByLabelText("上传 Markdown 文件"), markdown);
    await selectSourceCategory(user, "Lark 文档");
    const larkInput = screen.getByLabelText("Lark 文档 链接");
    await user.type(larkInput, "https://example.larksuite.com/docx/prd");
    await user.click(screen.getByRole("button", { name: "添加" }));
    await user.click(screen.getByRole("button", { name: "保存 2 项资料" }));
    expect(screen.getByText("prd.md")).toBeTruthy();
    expect(screen.getByText("Lark 文档")).toBeTruthy();
    expect(screen.getByTitle("https://example.larksuite.com/docx/prd")).toBeTruthy();
  });

  it("shows only the requirement source categories listed by the identity", async () => {
    vi.mocked(listRequirementSources).mockResolvedValueOnce({} as never);
    const user = userEvent.setup();
    renderCreateTask();
    await waitFor(() => expect(listRequirementSources).toHaveBeenCalledTimes(1));
    await openSources(user);
    expect(screen.getByRole("button", { name: /^Markdown/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /^Git Issue/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /^Lark 文档/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Slack/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Jira/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Linear/ })).toBeNull();
  });

  it("shows the Linear and Jira categories when the identity lists them", async () => {
    vi.mocked(listRequirementSources).mockResolvedValueOnce([{ id: "markdown", builtIn: true }, { id: "git-issue", builtIn: true }, trackerSource("linear"), trackerSource("jira")]);
    const user = userEvent.setup();
    renderCreateTask();
    const dialog = await openSources(user);
    expect(within(dialog).getByRole("button", { name: /^Linear/ })).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: /^Jira/ })).toBeTruthy();
  });

  it("searches and selects multiple knowledge bases while cancel discards the dialog draft", async () => {
    const user = userEvent.setup();
    renderCreateTask();

    await openSources(user);
    await user.type(screen.getByLabelText("搜索知识库"), "产品");
    expect(screen.queryByRole("checkbox", { name: /平台工程知识库/ })).toBeNull();
    await user.click(screen.getByRole("checkbox", { name: /产品需求库/ }));
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(screen.queryByText("产品需求库")).toBeNull();
    expect((screen.getByLabelText("任务诉求") as HTMLTextAreaElement).value).toBe("");

    await openSources(user);
    await user.click(screen.getByRole("checkbox", { name: /平台工程知识库/ }));
    await user.click(screen.getByRole("checkbox", { name: /产品需求库/ }));
    await user.click(screen.getByRole("button", { name: "保存 2 项资料" }));
    expect(screen.getByText("平台工程知识库")).toBeTruthy();
    expect(screen.getByText("产品需求库")).toBeTruthy();
  });

  it("disables Git selection without a personal token and does not render a warning strip", async () => {
    vi.mocked(getUserGitCredentials).mockResolvedValueOnce([]);
    const { container } = renderCreateTask();
    await waitFor(() => expect(getUserGitCredentials).toHaveBeenCalledTimes(1));
    expect(screen.queryByLabelText("Git 服务")).toBeNull();
    expect(container.querySelector(".git-authorization-preflight")).toBeNull();
    expect(listGitRepositories).not.toHaveBeenCalled();
  });

  it("keeps repository refresh available when the remote query fails without rendering a warning strip", async () => {
    vi.mocked(listGitRepositories).mockRejectedValueOnce(new Error("remote unavailable"));
    const { container } = renderCreateTask();
    await waitFor(() => expect((screen.getByRole("button", { name: "刷新 Repository" }) as HTMLButtonElement).disabled).toBe(false));
    expect(container.querySelector(".git-authorization-preflight")).toBeNull();
  });

  it("keeps the task and Git controls in one aligned grid without styling Select triggers as refresh buttons", async () => {
    const { container } = renderCreateTask();
    await waitFor(() => expect(screen.getByLabelText("仓库")).toBeTruthy());

    const baseline = container.querySelector('[data-slot="task-baseline-fields"]');
    const taskName = screen.getByLabelText("任务名称");
    const repositorySelect = screen.getByLabelText("仓库");
    expect(baseline?.contains(taskName)).toBe(true);
    expect(baseline?.contains(repositorySelect)).toBe(true);
    expect(screen.queryByLabelText("Git 服务")).toBeNull();
    expect(repositorySelect.closest("[data-task-field]")?.parentElement?.children).toHaveLength(2);
    expect(taskName.getAttribute("data-slot")).toBe("input");
    expect(repositorySelect.getAttribute("data-slot")).toBe("combobox-trigger");
    expect(repositorySelect.classList.contains("select-refresh-button")).toBe(false);
    const repositoryRefresh = screen.getByRole("button", { name: "刷新 Repository" });
    const branchRefresh = screen.getByRole("button", { name: "刷新 Branch" });
    for (const button of [repositoryRefresh, branchRefresh]) {
      expect(button.getAttribute("data-slot")).toBe("button");
      expect(button.getAttribute("data-variant")).toBe("outline");
      expect(button.getAttribute("data-size")).toBe("icon");
      expect(button.classList.contains("select-refresh-button")).toBe(false);
    }
  });

  it("restores the task draft after a browser refresh", async () => {
    const user = userEvent.setup();
    const firstRender = renderCreateTask();
    await user.type(screen.getByLabelText("任务诉求"), "刷新后仍保留完整诉求");
    await user.type(screen.getByLabelText("任务名称"), "刷新后继续配置");
    await waitFor(() => expect(sessionStorage.getItem("fusion:create-task:platform-engineering")).toContain("刷新后仍保留完整诉求"));

    firstRender.unmount();
    renderCreateTask();

    await waitFor(() => expect((screen.getByLabelText("任务诉求") as HTMLTextAreaElement).value).toBe("刷新后仍保留完整诉求"));
    await waitFor(() => expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe("刷新后继续配置"));
  });

  it("focuses the direct requirement when neither text nor sources are provided", async () => {
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn() });

    const create = screen.getByRole("button", { name: /创建 Task/ });
    await waitFor(() => expect(create).toHaveProperty("disabled", false));
    await user.click(create);

    await waitFor(() => expect(screen.getByLabelText("任务诉求")).toBe(document.activeElement));
    expect(screen.getByRole("status").textContent).toBe("请填写任务诉求，或至少添加一项资料。");
    expect(createTask).not.toHaveBeenCalled();
  });

  it("migrates the previous single-source draft shape into source rows", async () => {
    sessionStorage.setItem("fusion:create-task:platform-engineering", JSON.stringify({
      requirementSource: "git-issue",
      documents: [{ clientKey: "legacy-document", kind: "prd", title: "legacy", source: "Markdown file", version: "legacy.md", content: "# Legacy" }],
      workItems: [{ clientKey: "legacy-item", provider: "GitHub", key: "8", title: "GitHub Issue #8", uri: "https://github.com/SkyMythos-ai/fusion-harness/issues/8", status: "Open" }],
    }));
    renderCreateTask();

    expect(await screen.findByText("legacy.md")).toBeTruthy();
    expect(screen.getByText("Markdown")).toBeTruthy();
    expect(screen.getByText("Git Issue")).toBeTruthy();
    expect(screen.getByText("GitHub Issue #8")).toBeTruthy();
  });

  it("uses one focused page and reuses one idempotency key when the accepted mutation retries", async () => {
    vi.mocked(createTask).mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce("task-1");
    vi.mocked(getGitIssue).mockRejectedValueOnce(new Error("metadata unavailable"));
    const onCreated = vi.fn();
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated });

    expect(screen.getByRole("heading", { name: "任务诉求" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "任务与仓库" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Flow" })).toBeNull();
    expect(screen.queryByLabelText("创建任务步骤")).toBeNull();
    expect(screen.queryByText("当前来源")).toBeNull();
    expect(screen.getByLabelText("任务 Flow")).toBeTruthy();
    await waitFor(() => expect((screen.getByLabelText("仓库") as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByLabelText("仓库"));
    expect(screen.getByRole("combobox", { name: "搜索仓库" })).toBeTruthy();
    await user.type(screen.getByRole("combobox", { name: "搜索仓库" }), "fusion");
    await user.click(await screen.findByRole("option", { name: /SkyMythos-ai\/fusion-harness/ }));
    await waitFor(() => expect(screen.getByLabelText("基线分支").textContent).toContain("main · 受保护"));
    await user.click(screen.getByLabelText("基线分支"));
    expect(screen.getByRole("combobox", { name: "搜索基线分支" })).toBeTruthy();
    await user.type(screen.getByRole("combobox", { name: "搜索基线分支" }), "main");
    expect(screen.getByRole("option", { name: "main · 受保护" })).toBeTruthy();
    await user.keyboard("{Escape}");
    await user.type(screen.getByLabelText("任务名称"), "实现会话工作台");

    const markdown = new File(["# PRD\n\n必须支持动态参数。"], "feature.md", { type: "text/markdown" });
    Object.defineProperty(markdown, "text", { value: () => Promise.resolve("# PRD\n\n必须支持动态参数。") });
    expect(screen.queryByText("Markdown 正文")).toBeNull();
    await openSources(user);
    await user.click(screen.getByRole("checkbox", { name: /平台工程知识库/ }));
    await selectSourceCategory(user, "Markdown");
    await user.upload(screen.getByLabelText("上传 Markdown 文件"), markdown);
    await selectSourceCategory(user, "Git Issue");
    await user.type(screen.getByLabelText("Git Issue 链接"), "https://github.com/SkyMythos-ai/fusion-harness/issues/42");
    await user.click(screen.getByRole("button", { name: "添加" }));
    await user.click(screen.getByRole("button", { name: "保存 3 项资料" }));
    expect(await screen.findByText("feature.md")).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: /Markdown 正文/ })).toBeNull();

    expect(screen.queryByLabelText("创建摘要")).toBeNull();
    expect(screen.getByLabelText("任务名称")).toBeTruthy();
    const flowSelect = screen.getByLabelText("任务 Flow");
    expect(flowSelect.textContent).toContain("智能编排 · 推荐");
    await user.click(flowSelect);
    expect(screen.queryByRole("option", { name: /Feature Delivery/ })).toBeNull();
    await user.keyboard("{Escape}");
    expect((screen.getByLabelText("任务名称") as HTMLInputElement).value).toBe("实现会话工作台");
    expect(screen.queryByText("无需编辑 Flow")).toBeNull();
    expect(screen.queryByText("Model Profile")).toBeNull();
    expect(screen.queryByText("Project Knowledge")).toBeNull();
    expect(screen.queryByText("Capability preflight")).toBeNull();
    const createButton = screen.getByRole("button", { name: /创建 Task/ });
    await waitFor(() => expect(createButton.hasAttribute("disabled")).toBe(false));
    await user.click(createButton);
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(2), { timeout: 3_000 });
    expect(onCreated).toHaveBeenCalledWith("task-1");
    expect(vi.mocked(createTask).mock.calls[0][0]).toMatchObject({
      title: "实现会话工作台",
      repository: "https://github.com/SkyMythos-ai/fusion-harness.git",
      baseBranch: "main",
      flowId: "intelligent",
      flowVersion: "auto",
      flowInputs: {},
      idempotencyKey: expect.any(String),
      knowledgeBaseIds: ["kb-platform"],
      documents: [{ title: "feature", source: "Markdown file", content: "# PRD\n\n必须支持动态参数。" }],
      workItems: [{ provider: "GitHub", key: "42", title: "GitHub Issue #42", uri: "https://github.com/SkyMythos-ai/fusion-harness/issues/42" }],
    });
    expect(vi.mocked(createTask).mock.calls[1][0].idempotencyKey).toBe(vi.mocked(createTask).mock.calls[0][0].idempotencyKey);
  });

  it("lists only published Registry flows and reads inputs from the same release", async () => {
    vi.mocked(listFlowDefinitions).mockResolvedValueOnce([
      { scope: "workspace_private", workspaceId: "platform-engineering", name: "backend-tdd", releases: [
        { version: "2.0.0", digest: "b".repeat(64), publishedAt: "2026-08-17T01:00:00Z", notes: "preview", spec: { title: "后台 TDD 预览", worknodes: [{ id: "preview", title: "Preview", agentRuntime: "claude" }] } },
        { version: "1.0.0", digest: "a".repeat(64), publishedAt: "2026-08-17T00:00:00Z", notes: "stable", spec: { title: "后台 TDD 开发", inputs: { request: { type: "markdown" }, repository: { type: "git-ref", required: false }, design_approval: { type: "boolean", required: false } }, worknodes: [{ id: "implement", title: "Implement", agentRuntime: "codex" }] } },
      ], tags: { latest: "1.0.0" }, tagRevision: 1 },
      { scope: "workspace_private", workspaceId: "platform-engineering", name: "draft-only", draft: { revision: 1, updatedAt: "2026-08-17T00:00:00Z", spec: { title: "未发布 Flow", worknodes: [] } }, releases: [], tags: {}, tagRevision: 0 },
    ]);
    const user = userEvent.setup();
    renderCreateTask();

    await user.click(await screen.findByLabelText("任务 Flow"));
    expect(await screen.findByRole("option", { name: "后台 TDD 开发 · 工作区" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /Feature Delivery/ })).toBeNull();
    expect(screen.queryByRole("option", { name: /未发布 Flow/ })).toBeNull();
    await user.click(screen.getByRole("option", { name: "后台 TDD 开发 · 工作区" }));

    expect(screen.getByLabelText("Flow 参数 request")).toBeTruthy();
    expect(screen.getByLabelText("Flow 参数 repository")).toBeTruthy();
		expect(screen.getByRole("checkbox", { name: "Flow 参数 design_approval" })).toBeTruthy();
    expect(screen.getByText("来自 Flow")).toBeTruthy();
  });

  it.each([
    ["Linear", "linear", "https://linear.app", "https://linear.app/acme/issue/ENG-123/payment-timeout", linearIssue, "支付回调偶发超时"],
    ["Jira", "jira", "https://acme.atlassian.net", "https://acme.atlassian.net/browse/ENG-9", { connectorId: "jira", provider: "jira", repository: "ENG", key: "ENG-9", title: "结算页 500", webUrl: "https://acme.atlassian.net/browse/ENG-9", state: "To Do" }, "结算页 500"],
  ] as const)("adds a %s issue from its URL and submits the provider metadata", async (label, provider, baseUrl, uri, issue, title) => {
    vi.mocked(listRequirementSources).mockResolvedValueOnce(trackerSourceList(provider));
    vi.mocked(listAvailableTrackerConnectors).mockResolvedValue([{ id: provider, name: label, provider, baseUrl, apiBaseUrl: `${baseUrl}/api`, enabled: true, revision: 1 }]);
    vi.mocked(listTrackerCredentialStatuses).mockResolvedValue([{ connectorId: provider, configured: true, revision: 1 }]);
    vi.mocked(readTrackerIssue).mockResolvedValueOnce(issue);
    vi.mocked(createTask).mockResolvedValueOnce(`task-${provider}`);
    const onCreated = vi.fn();
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated });
    const dialog = await openTrackerCategory(user, label);
    await user.type(await within(dialog).findByLabelText(`${label} 链接`), uri);
    await user.click(within(dialog).getByRole("button", { name: "添加" }));
    await waitFor(() => expect(readTrackerIssue).toHaveBeenCalledWith(provider, uri, "platform-engineering"));
    expect(await within(dialog).findByText(title)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "保存 1 项资料" }));
    expect(await screen.findByDisplayValue(title)).toBeTruthy();
    await fillRepositoryAndCreate(user);
    await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createTask).mock.calls[0][0]).toMatchObject({ workItems: [{ provider: label, key: issue.key, title, uri: issue.webUrl, status: issue.state }] });
    await waitFor(() => expect(onCreated).toHaveBeenCalledWith(`task-${provider}`));
  });

  it.each([
    [412, "个人凭据缺失或已失效，请重新配置 Linear 凭据。", "配置个人凭据"],
    [401, "Linear 拒绝了这个凭据，请重新授权。", "配置个人凭据"],
    [404, "找不到这个 Issue，或 Connector 已不可用。", null],
    [409, "Connector 或凭据刚被修改，请重新打开资料后重试。", null],
    [400, "Issue 链接无效，请检查后重试。", null],
    [502, "Linear 暂时不可用，请稍后重试。", null],
  ] as const)("explains a %s tracker failure and points to credentials when needed", async (status, message, action) => {
    vi.mocked(listRequirementSources).mockResolvedValueOnce(trackerSourceList("linear"));
    vi.mocked(listAvailableTrackerConnectors).mockResolvedValue([linearConnector]);
    vi.mocked(listTrackerCredentialStatuses).mockResolvedValue([{ connectorId: "linear", configured: true, revision: 1 }]);
    vi.mocked(readTrackerIssue).mockRejectedValueOnce(new ApiClientError(status, "tracker_connector.test", "Provider request failed", {}));
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn() });
    const dialog = await openTrackerCategory(user, "Linear");
    await user.type(await within(dialog).findByLabelText("Linear 链接"), "https://linear.app/acme/issue/ENG-123/payment-timeout");
    await user.click(within(dialog).getByRole("button", { name: "添加" }));
    expect((await within(dialog).findByRole("alert")).textContent).toContain(message);
    if (action) expect(within(dialog).getByRole("link", { name: action }).getAttribute("href")).toBe("/w/platform-engineering/connectors");
    else expect(within(dialog).queryByRole("link", { name: "配置个人凭据" })).toBeNull();
    expect(createTask).not.toHaveBeenCalled();
  });

  it("rejects a tracker link that belongs to no configured connector and duplicate links", async () => {
    vi.mocked(listRequirementSources).mockResolvedValueOnce(trackerSourceList("linear"));
    vi.mocked(listAvailableTrackerConnectors).mockResolvedValue([linearConnector]);
    vi.mocked(listTrackerCredentialStatuses).mockResolvedValue([{ connectorId: "linear", configured: true, revision: 1 }]);
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn() });
    const dialog = await openTrackerCategory(user, "Linear");
    const input = await within(dialog).findByLabelText("Linear 链接");
    await user.type(input, "https://example.atlassian.net/browse/ENG-1");
    await user.click(within(dialog).getByRole("button", { name: "添加" }));
    expect((await within(dialog).findByRole("alert")).textContent).toContain("该链接不属于任何已配置的 Linear Connector。");
    expect(readTrackerIssue).not.toHaveBeenCalled();

    await user.clear(input);
    await user.type(input, "https://linear.app/acme/issue/ENG-123/payment-timeout");
    await user.click(within(dialog).getByRole("button", { name: "添加" }));
    expect(await within(dialog).findByText("支付回调偶发超时")).toBeTruthy();
    await user.type(input, "https://linear.app/acme/issue/ENG-123/payment-timeout");
    await user.click(within(dialog).getByRole("button", { name: "添加" }));
    expect((await within(dialog).findByRole("alert")).textContent).toContain("该资料已添加");
    expect(readTrackerIssue).toHaveBeenCalledTimes(1);
  });

  it("lets the user choose between multiple ready tracker connectors", async () => {
    vi.mocked(listRequirementSources).mockResolvedValueOnce(trackerSourceList("linear"));
    vi.mocked(listAvailableTrackerConnectors).mockResolvedValue([linearConnector, { ...linearConnector, id: "linear-eu", name: "Linear EU" }]);
    vi.mocked(listTrackerCredentialStatuses).mockResolvedValue([{ connectorId: "linear", configured: true, revision: 1 }, { connectorId: "linear-eu", configured: true, revision: 1 }]);
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn() });
    const dialog = await openTrackerCategory(user, "Linear");
    const selector = await within(dialog).findByRole("combobox", { name: "Tracker Connector" });
    expect(selector.textContent).toContain("Linear");
    await user.click(selector);
    await user.click(await screen.findByRole("option", { name: "Linear EU" }));
    await user.type(within(dialog).getByLabelText("Linear 链接"), "https://linear.app/acme/issue/ENG-123/payment-timeout");
    await user.click(within(dialog).getByRole("button", { name: "添加" }));
    await waitFor(() => expect(readTrackerIssue).toHaveBeenCalledWith("linear-eu", "https://linear.app/acme/issue/ENG-123/payment-timeout", "platform-engineering"));
  });

  it("rejects a bare issue key and explains a network failure", async () => {
    vi.mocked(listRequirementSources).mockResolvedValueOnce(trackerSourceList("linear"));
    vi.mocked(listAvailableTrackerConnectors).mockResolvedValue([linearConnector]);
    vi.mocked(listTrackerCredentialStatuses).mockResolvedValue([{ connectorId: "linear", configured: true, revision: 1 }]);
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn() });
    const dialog = await openTrackerCategory(user, "Linear");
    const input = await within(dialog).findByLabelText("Linear 链接");
    await user.type(input, "ENG-123");
    await user.click(within(dialog).getByRole("button", { name: "添加" }));
    expect((await within(dialog).findByRole("alert")).textContent).toContain("请输入有效的 Linear Issue 链接。");
    expect(readTrackerIssue).not.toHaveBeenCalled();

    vi.mocked(readTrackerIssue).mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await user.clear(input);
    await user.type(input, "https://linear.app/acme/issue/ENG-123/payment-timeout");
    await user.click(within(dialog).getByRole("button", { name: "添加" }));
    expect((await within(dialog).findByRole("alert")).textContent).toContain("读取 Issue 失败，请重试。");
  });

  it("guides an administrator to configure a tracker connector when none is available", async () => {
    vi.mocked(listRequirementSources).mockResolvedValueOnce(trackerSourceList("linear"));
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn() });
    const dialog = await openTrackerCategory(user, "Linear");
    expect(await within(dialog).findByText("还没有可用的 Linear Connector。请管理员先在 Connectors 中配置并启用。")).toBeTruthy();
    expect(within(dialog).getByRole("link", { name: "去 Connectors 配置" }).getAttribute("href")).toBe("/w/platform-engineering/connectors");
  });

  it("guides a personal credential setup when the tracker connector has no credential", async () => {
    vi.mocked(listRequirementSources).mockResolvedValueOnce(trackerSourceList("linear"));
    vi.mocked(listAvailableTrackerConnectors).mockResolvedValue([linearConnector]);
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn() });
    const dialog = await openTrackerCategory(user, "Linear");
    expect(await within(dialog).findByText("需要先配置个人的 Linear 凭据，才能读取 Issue。")).toBeTruthy();
    expect(within(dialog).getByRole("link", { name: "配置个人凭据" }).getAttribute("href")).toBe("/w/platform-engineering/connectors");
  });

  it("restores Linear and Jira work items from the session draft and from a rebuilt task", async () => {
    sessionStorage.setItem("fusion:create-task:platform-engineering", JSON.stringify({
      requirementSources: [
        { clientKey: "linear-source", type: "linear", workItem: { provider: "Linear", key: "ENG-9", title: "旧 Linear 工作项", uri: "https://linear.app/acme/issue/ENG-9", status: "In Progress" } },
        { clientKey: "jira-source", type: "jira", workItem: { provider: "Jira", key: "ENG-10", title: "旧 Jira 工作项", uri: "https://acme.atlassian.net/browse/ENG-10", status: "To Do" } },
      ],
    }));
    const first = renderCreateTask();
    expect(await screen.findByText("旧 Linear 工作项")).toBeTruthy();
    expect(screen.getByText("旧 Jira 工作项")).toBeTruthy();
    expect(screen.getByText("Linear")).toBeTruthy();
    expect(screen.getByText("Jira")).toBeTruthy();
    first.unmount();
    sessionStorage.clear();

    const rebuilt = createTaskDraftFromSnapshot({
      taskId: "task-tracker", workspaceId: "platform-engineering", title: "重建 Tracker 任务", flowId: "intelligent", flowVersion: "auto",
      repository: "https://github.com/SkyMythos-ai/fusion-harness.git", baseBranch: "main",
      context: {
        objective: "重建 Tracker 任务", flowInputs: {}, revision: 1, frozenAt: "2026-08-29T06:00:00Z", documents: [],
        workItems: [
          { provider: "Linear", key: "ENG-9", title: "旧 Linear 工作项", uri: "https://linear.app/acme/issue/ENG-9", status: "In Progress" },
          { provider: "Jira", key: "ENG-10", title: "旧 Jira 工作项", uri: "https://acme.atlassian.net/browse/ENG-10", status: "To Do" },
        ],
      },
      model: { gatewayId: "gateway-1", gatewayRevision: 1, profile: "coding", providerId: "openai", modelId: "gpt-5" }, status: "running", worknodes: [],
    });
    renderCreateTask({ initialDraft: rebuilt });
    expect(await screen.findByText("旧 Linear 工作项")).toBeTruthy();
    expect(screen.getByText("旧 Jira 工作项")).toBeTruthy();
  });

  it.each([{ runtime: "claude", gateway: "deepseek-anthropic" }, { runtime: "pi", gateway: "deepseek-chat" }])("automatically chooses a model compatible with an explicit $runtime Flow runtime", async ({ runtime, gateway }) => {
    vi.mocked(getUserLLMCredentials).mockResolvedValueOnce([{ gatewayId: "deepseek", configured: true, revision: 1 }, { gatewayId: "deepseek-anthropic", configured: true, revision: 1 }, { gatewayId: "deepseek-chat", configured: true, revision: 1 }]);
    vi.mocked(listAvailableModels).mockResolvedValueOnce([
      { isDefault: true, gatewayId: "deepseek", gatewayName: "DeepSeek", logicalName: "coding", providerId: "deepseek", modelId: "deepseek", protocol: "openai-responses", supportedProtocols: ["openai-responses"] },
      { gatewayId: "deepseek-anthropic", gatewayName: "DeepSeek Anthropic", logicalName: "coding", providerId: "deepseek", modelId: "deepseek", protocol: "anthropic-messages", supportedProtocols: ["anthropic-messages"] },
      { gatewayId: "deepseek-chat", gatewayName: "DeepSeek Chat", logicalName: "coding", providerId: "deepseek", modelId: "deepseek", protocol: "openai-chat-completions", supportedProtocols: ["openai-chat-completions"], contextWindowTokens: 128000, maxOutputTokens: 8192 },
    ]);
    vi.mocked(listFlowDefinitions).mockResolvedValueOnce([{ scope: "workspace_private", workspaceId: "platform-engineering", name: "claude-flow", releases: [{ version: "1.0.0", digest: "a".repeat(64), publishedAt: "2026-08-15T00:00:00Z", notes: "", spec: { title: "Claude Flow", worknodes: [{ id: "conversation", title: "Conversation", agentRuntime: runtime }] } }], tags: { latest: "1.0.0" }, tagRevision: 1 }]);
    const user = userEvent.setup();
    renderCreateTask({ mode: "drawer", onCreated: vi.fn() });

    await user.click(await screen.findByLabelText("任务 Flow"));
    await user.click(await screen.findByRole("option", { name: "Claude Flow · 工作区" }));

    await user.click(screen.getByLabelText("仓库"));
    await user.click(await screen.findByRole("option", { name: /SkyMythos-ai\/fusion-harness/ }));
    await user.type(screen.getByLabelText("任务名称"), "Claude runtime test");
    const markdown = new File(["# Claude"], "claude.md", { type: "text/markdown" });
    Object.defineProperty(markdown, "text", { value: () => Promise.resolve("# Claude") });
    await openSources(user);
    await selectSourceCategory(user, "Markdown");
    await user.upload(screen.getByLabelText("上传 Markdown 文件"), markdown);
    await user.click(screen.getByRole("button", { name: "保存 1 项资料" }));
    await user.click(screen.getByRole("button", { name: /创建 Task/ }));

    await waitFor(() => expect(createTask).toHaveBeenCalled());
    expect(vi.mocked(createTask).mock.calls[0][0].modelRef).toEqual({ gatewayId: gateway, model: "coding" });
  });
});

it("任务连接不默认选择账号，创建时只提交明确选择的 MCP slot", async () => {
  vi.mocked(listFlowDefinitions).mockResolvedValueOnce([{ scope: "workspace_private", workspaceId: "platform-engineering", name: "issues-flow", tags: { latest: "1.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", digest: "a".repeat(64), notes: "", publishedAt: "", spec: { title: "Issues flow", worknodes: [{ id: "read", title: "Read", mcp: ["issues@1.0.0"] }] } }] }]);
  vi.mocked(listCapabilities).mockResolvedValueOnce([{ id: "issues", kind: "mcp", name: "issues", displayName: "Issues", owner: "owner", scope: "public", tags: { latest: "1.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", sha256: "", manifestSha256: "", size: 1, publishedAt: "", manifest: { apiVersion: "v1", kind: "mcp", name: "issues", owner: "owner", version: "1.0.0", raw: "spec: {type: remote, connectorSlots: [jira], credentialHeaders: {Authorization: JIRA_TOKEN}}" } }] }]);
  const connection = { connectorId: "work", workspaceId: "platform-engineering", name: "Work account", environmentName: "JIRA_TOKEN", configured: true, grantedScopes: [], revision: 1 };
  vi.mocked(getCustomConnectorAuthorizations).mockResolvedValueOnce([connection, { ...connection, connectorId: "unrelated", name: "Unrelated account", environmentName: "OTHER_TOKEN" }]);
  vi.mocked(createTask).mockResolvedValueOnce("selected-task");
  const user = userEvent.setup();
  renderCreateTask({ initialDraft: { taskName: "Explicit task", selectedFlow: "issues-flow", repository: "https://github.com/SkyMythos-ai/fusion-harness.git", selectedGitConnectorId: "github-com", branch: "main", requirementText: "Read selected issues", documents: [], workItems: [], flowInputs: {} } });
  const selector = await screen.findByRole("combobox", { name: "Issues · jira" });
  expect(selector.textContent).toContain("选择已授权连接");
  await waitFor(() => expect((screen.getByRole("button", { name: "创建 Task" }) as HTMLButtonElement).disabled).toBe(false));
  await user.click(screen.getByRole("button", { name: "创建 Task" }));
  expect(await screen.findByText("请为 Flow 需要的每项连接选择已授权账号。")).toBeTruthy();
  expect(createTask).not.toHaveBeenCalled();
  await user.click(selector);
  expect(screen.queryByRole("option", { name: "Unrelated account" })).toBeNull();
  await user.click(screen.getByRole("option", { name: "Work account" }));
  await user.click(screen.getByRole("button", { name: "创建 Task" }));
  await waitFor(() => expect(createTask).toHaveBeenCalledTimes(1));
  expect(vi.mocked(createTask).mock.calls[0][0].connectorSelections).toEqual([{ capabilityId: "public/issues", slot: "jira", connectorId: "work" }]);
});

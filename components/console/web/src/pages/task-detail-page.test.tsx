// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { parse, stringify } from "yaml";
import userEvent from "@testing-library/user-event";
import { colleagueApi } from "../lib/colleague-api";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TaskSnapshot } from "../lib/types";
import { ApiClientError } from "../api/errors";
import {
  acquireAgentIDE,
  acquireAgentIDEControl,
  cancelTask,
  createMarketplaceAssetDraft,
  importFlowArtifact,
  listWorkNodeDefinitions,
  saveWorkNodeDraft,
  getGeneratedFlow,
  getTaskSnapshot,
  listStageFiles,
  listTasks,
  pauseTask,
  readTaskDiff,
  sendTaskComposer,
  resumeWorkNode,
  retryTaskCreation,
  subscribeToTask,
} from "../lib/http-api";
import { TaskDetailPage } from "./task-detail-page";
// 预加载真实懒加载组件，使节点交互预算不包含首次模块转换。
import "../components/session-timeline";
import "../components/worknode-inspector";

vi.mock("../lib/sandbox-ide-session", () => ({ connectIDESession: vi.fn(async (url: string) => ({ url, expiresAt: Date.now() + 300_000 })) }));

const taskWorkspaceMocks = vi.hoisted(() => ({
  resolve: vi.fn(),
  request: vi.fn(),
  access: vi.fn(),
  release: vi.fn(),
}));
vi.mock("../lib/task-workspace-api", () => ({
  taskTargetKey: (target: { workspaceId: string; taskId: string; workNodeId: string; attempt: number; executionGeneration: number; runtimeGeneration: number; sessionId: string }) => JSON.stringify([target.workspaceId, target.taskId, target.workNodeId, target.attempt, target.executionGeneration, target.runtimeGeneration, target.sessionId]),
  resolveTaskWorkspace: taskWorkspaceMocks.resolve,
  taskWorkspaceRequest: taskWorkspaceMocks.request,
  taskWorkspaceAccess: taskWorkspaceMocks.access,
}));
vi.mock("../components/session-files-panel", () => ({
  SessionFilesPanel: ({ scope }: { scope: string }) => <div data-testid="task-native-files">native:{scope}</div>,
}));

const completedTask: TaskSnapshot = {
  taskId: "task-completed",
  workspaceId: "platform-engineering",
  title:
    "A very long completed task title that must not cover runtime state or actions",
  flowId: "feature-delivery",
  flowVersion: "1.4.2",
  repository: "skymythos/codex-insights",
  baseBranch: "main",
  context: {
    objective: "",
    revision: 1,
    frozenAt: "2026-08-10T00:00:00Z",
    flowInputs: {},
    documents: [],
    workItems: [],
  },
  model: {
    gatewayId: "gateway",
    gatewayRevision: 1,
    profile: "coding",
    providerId: "openai",
    modelId: "gpt",
  },
  status: "completed",
  creation: {
    runId: "run-completed",
    status: "succeeded",
    phase: "done",
    attempt: 1,
    acceptedAt: "2026-08-15T04:59:00Z",
    updatedAt: "2026-08-15T05:00:00Z",
    completedAt: "2026-08-15T05:00:00Z",
  },
  mergeRequest: {
    provider: "github",
    branch: "fusion/task-completed",
    url: "https://github.com/skymythos/codex-insights/pull/7",
    number: 7,
  },
  worknodes: [
    {
      id: "understand",
      title: "理解需求",
      status: "completed" as const,
      dependsOn: [],
    },
    {
      id: "code",
      title: "实现代码",
      status: "completed" as const,
      dependsOn: ["understand"],
    },
    {
      id: "review",
      title: "独立审查",
      status: "completed" as const,
      dependsOn: ["code"],
    },
    {
      id: "deliver",
      title: "整理交付",
      status: "completed" as const,
      dependsOn: ["review"],
      codeRevision: "c4189e4678d71f48c98dc167934c987a29818d30",
      result:
        "# WorkNode Summary\n\n## 结果 / Outcome\n\nPrepared delivery.\n\n## 文件 / Files\n\n- 无 / None\n\n## 链接 / Links\n\n- 无 / None\n\n## 验证 / Verification\n\n- Passed.\n\n## 风险与后续 / Risks and follow-ups\n\n- 无 / None",
    },
  ],
};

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
  getTaskSnapshot: vi.fn().mockImplementation(async () => completedTask),
  listTaskQuestions: vi.fn().mockResolvedValue([]),
  listRuntimeSnapshots: vi.fn().mockResolvedValue([]),
  respondTaskQuestion: vi.fn(),
  listTasks: vi.fn().mockImplementation(async () => [completedTask]),
  subscribeToTask: vi.fn(
    (_workspace, _task, _after, _onEvent, onConnectionChange) => {
      onConnectionChange(false);
      return () => {};
    },
  ),
  interveneSession: vi.fn(),
  queueSessionMessage: vi.fn(),
  readTaskComposer: vi.fn(async input => input.kind === "queue" ? { ...input, revision: 1, paused: false, items: [] } : {workModes:[{id:"default",name:"默认模式"}],currentWorkMode:"default"}),
  controlTaskQueue: vi.fn(),
  sendTaskComposer: vi.fn(async input => ({...input,revision:2,paused:false,items:[]})),
  listCapabilities: vi.fn(async () => []),
  listMarketplaceAssets: vi.fn(async () => []),
  listChatModels: vi.fn(async () => ({models:[]})),
  getChatActionModeSettings: vi.fn(async () => ({requestedMode:"smart_approval",workspaceMaximum:{mode:"automatic",revision:1},userDefault:{mode:"smart_approval",revision:1}})),
  resumeWorkNode: vi.fn().mockResolvedValue(undefined),
  retryTaskCreation: vi.fn().mockResolvedValue(undefined),
  pauseTask: vi.fn().mockResolvedValue(undefined),
  cancelTask: vi.fn().mockResolvedValue(undefined),
  getGeneratedFlow: vi.fn(),
  getCurrentIdentity: vi.fn(async () => ({ userId: "member", displayName: "工程成员", workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] })),
  getEmployeeWorkNodeDefinition: vi.fn(async () => ({ employeeId: "employee-a", displayName: "工程员工", spec: { title: "检查变更", skills: [], mcp: [] } })),
  listWorkNodeDefinitions: vi.fn(async () => []),
  listAvailableModels: vi.fn(async () => []),
  listAgentRuntimeCatalog: vi.fn(async () => []),
  importFlowArtifact: vi.fn(async (_workspace, yaml, _revision, { scope }) => {
    const { metadata, spec } = parse(yaml);
    return { definition: { workspaceId: "platform-engineering", name: metadata.name, scope, releases: [], tags: {}, tagRevision: 0, draft: { revision: 1, spec } } };
  }),
  saveWorkNodeDraft: vi.fn(async ({ name, scope, spec }) => ({ workspaceId: "platform-engineering", name, scope, releases: [], tags: {}, tagRevision: 0, draft: { revision: 1, spec } })),

  createMarketplaceAssetDraft: vi
    .fn()
    .mockResolvedValue({ id: "asset-generated" }),
  listStageFiles: vi.fn().mockResolvedValue({
    workNodeId: "deliver",
    scope: "code",
    revision: "c4189e4678d71f48c98dc167934c987a29818d30",
    files: [],
  }),
  readStageFile: vi.fn(),
  readTaskDiff: vi.fn().mockResolvedValue({
    workNodeId: "deliver",
    baseRevision: "a".repeat(40),
    revision: "c4189e4678d71f48c98dc167934c987a29818d30",
    offset: 0,
    data: btoa("diff --git a/app.ts b/app.ts\n--- a/app.ts\n+++ b/app.ts\n@@ -0,0 +1 @@\n+review surface\n"),
    nextOffset: 85,
    done: true,
  }),
  acquireAgentIDE: vi.fn().mockResolvedValue({
    launchPath: "/runtime-ide/workspace#token=observe",
    mode: "observe",
    expiresAt: "2026-08-31T01:00:00Z",
  }),
  acquireAgentIDEControl: vi.fn().mockResolvedValue({
    launchPath: "/runtime-ide/workspace#token=control",
    mode: "control",
    expiresAt: "2026-08-31T01:00:00Z",
  }),
  getTaskObservabilityOverview: vi.fn().mockResolvedValue({
    taskId: "task-completed",
    traceId: "trace-task",
    availability: "available",
    status: "completed",
    flowId: "feature-delivery",
    flowVersion: "1.4.2",
    startedAt: "2026-08-15T05:00:00Z",
    endedAt: "2026-08-15T05:01:05.900Z",
    durationMs: 65_900,
    completedStages: 4,
    failedStages: 0,
    attempts: 4,
    agentTurns: 1,
    llmCalls: 1,
    toolCalls: 7,
    toolErrors: 0,
    tokens: {
      input: 139_000,
      output: 695,
      reasoning: 0,
      cacheRead: 0,
      cacheWrite: 0,
    },
    cost: { available: false, calls: 1 },
    warnings: [],
    worknodes: [
      {
        workNodeId: "deliver",
        title: "整理交付",
        status: "completed",
        attempt: 1,
        durationMs: 65_900,
        agentTurns: 1,
        llmCalls: 1,
        toolCalls: 7,
        toolErrors: 0,
        tokens: {
          input: 139_000,
          output: 695,
          reasoning: 0,
          cacheRead: 0,
          cacheWrite: 0,
        },
        cost: { available: false, calls: 1 },
      },
    ],
  }),
  getTaskObservabilityTrace: vi.fn().mockResolvedValue({
    taskId: "task-completed",
    traceId: "cb9a6c1b4fed",
    availability: "available",
    warnings: [],
    spans: [
      {
        id: "attempt",
        name: "stage.attempt",
        status: "ok",
        workNodeId: "deliver",
        attempt: 1,
        startedAt: "2026-08-15T05:00:00Z",
        endedAt: "2026-08-15T05:01:05.900Z",
        durationMs: 65_900,
        attributes: {},
        tokens: {
          input: 139_000,
          output: 695,
          reasoning: 0,
          cacheRead: 0,
          cacheWrite: 0,
        },
        cost: { available: false, source: "unknown" },
      },
    ],
  }),
}));
vi.mock("../lib/colleague-api", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/colleague-api")>(),
  colleagueApi: { list: vi.fn() },
}));
vi.mock("../components/dag-canvas", () => ({
  DAGCanvas: ({
    onSelectStage,
  }: {
    onSelectStage: (workNodeId: string) => void;
  }) => (
    <div data-testid="dag-canvas">
      <button onClick={() => onSelectStage("understand")}>打开理解需求</button>
    </div>
  ),
}));

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([]);
  const target = { workspaceId: "platform-engineering", taskId: "task-completed", workNodeId: "deliver", attempt: 1, executionGeneration: 1, runtimeGeneration: 1, sessionId: "" };
  taskWorkspaceMocks.resolve.mockResolvedValue(target);
  taskWorkspaceMocks.request.mockResolvedValue({ target, area: "code", payload: {} });
  taskWorkspaceMocks.access.mockReturnValue({ commands: { release: taskWorkspaceMocks.release }, list: vi.fn(), read: vi.fn() });
  taskWorkspaceMocks.release.mockResolvedValue(undefined);
  const values = new Map<string, string>();
  Object.defineProperty(window, "localStorage", {
    configurable: true,
    value: {
      getItem: (key: string) => values.get(key) ?? null,
      setItem: (key: string, value: string) => values.set(key, value),
      removeItem: (key: string) => values.delete(key),
      clear: () => values.clear(),
    },
  });
});

function renderTask(path: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route
            path="/w/:workspaceId/tasks/:taskId"
            element={<TaskDetailPage />}
          />
          <Route path="/w/:workspaceId/marketplace/flows/:id" element={<p>Flow 已创建</p>} />
          <Route path="/w/:workspaceId/marketplace/worknodes/:id" element={<p>WorkNode 已创建</p>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}
afterEach(cleanup);

it("显示同一 Task 记录的个人订阅回复，刷新后仍可读取", async () => {
  const personalTask: TaskSnapshot = {
    ...completedTask, title: "订阅文字任务", worknodes: [],
    personalSubscription: { runtimeId: "codex", model: "gpt-test", prompt: "输出文字", result: "个人 Runner 回复" },
  };
  vi.mocked(getTaskSnapshot).mockResolvedValueOnce(personalTask).mockResolvedValueOnce(personalTask);
  const first = renderTask("/w/platform-engineering/tasks/task-completed");
  expect(await screen.findByRole("heading", { name: "订阅文字任务" })).toBeTruthy();
  expect(await screen.findByText("个人 Runner 回复")).toBeTruthy();
  first.unmount();
  renderTask("/w/platform-engineering/tasks/task-completed");
  expect(await screen.findByText("个人 Runner 回复")).toBeTruthy();
  expect(getTaskSnapshot).toHaveBeenCalledWith("platform-engineering", "task-completed");
});


describe("TaskDetailPage", () => {
  it("loads only the requested Task without subscribing to the workspace task list", async () => {
    renderTask("/w/platform-engineering/tasks/task-completed");
    await screen.findByRole("heading", { name: completedTask.title });
    expect(getTaskSnapshot).toHaveBeenCalledWith("platform-engineering", "task-completed");
    expect(subscribeToTask).toHaveBeenCalledWith("platform-engineering", "task-completed", 0, expect.any(Function), expect.any(Function), expect.any(Function), expect.any(Function));
    expect(listTasks).not.toHaveBeenCalled();
  });

  it.each([401, 403, 404])("clears the Task and stops reconnecting when its stream returns %s", async (status) => {
    let rejectStream: (error: unknown) => void = () => {};
    let shouldReconnect = () => true;
    vi.mocked(subscribeToTask).mockImplementationOnce((_workspace, _task, _after, _onEvent, _onConnectionChange, onError, shouldRetry) => {
      rejectStream = onError;
      shouldReconnect = shouldRetry ?? (() => true);
      return () => {};
    });
    renderTask("/w/platform-engineering/tasks/task-completed");
    await screen.findByRole("heading", { name: completedTask.title });
    act(() => rejectStream(new ApiClientError(status, "task.unavailable", "unavailable")));
    await waitFor(() => expect(document.querySelector('[data-slot="task-detail-error"]')).not.toBeNull());
    expect(screen.queryByRole("heading", { name: completedTask.title })).toBeNull();
    expect(shouldReconnect()).toBe(false);
  });

  it("refreshes a creating Task by ID and subscribes once it starts", async () => {
    const creating: TaskSnapshot = { ...completedTask, status: "creating", worknodes: [], runtimeAvailable: false, creation: { phase: "provisioning", attempt: 1, updatedAt: "2026-08-15T05:00:00Z" } };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(creating).mockResolvedValueOnce(completedTask);
    renderTask("/w/platform-engineering/tasks/task-completed");
    expect(await screen.findByText("创建中")).toBeTruthy();
    await waitFor(() => expect(subscribeToTask).toHaveBeenCalled(), { timeout: 2_500 });
    expect(getTaskSnapshot).toHaveBeenCalledTimes(2);
    expect(listTasks).not.toHaveBeenCalled();
  });

  it.each([403, 404])("clears the previous snapshot when refresh returns %s", async (status) => {
    const creating: TaskSnapshot = { ...completedTask, status: "creating", worknodes: [], runtimeAvailable: false, creation: { phase: "provisioning", attempt: 1, updatedAt: "2026-08-15T05:00:00Z" } };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(creating).mockRejectedValueOnce(new ApiClientError(status, "task.unavailable", "unavailable"));
    renderTask("/w/platform-engineering/tasks/task-completed");
    expect(await screen.findByText("创建中")).toBeTruthy();
    await waitFor(() => expect(document.querySelector('[data-slot="task-detail-error"]')).not.toBeNull(), { timeout: 2_500 });
    expect(screen.queryByRole("heading", { name: creating.title })).toBeNull();
    expect(subscribeToTask).not.toHaveBeenCalled();
    expect(listTasks).not.toHaveBeenCalled();
  });

  it("clears a transient creation refresh error after a successful retry", async () => {
    const creating: TaskSnapshot = { ...completedTask, status: "creating", worknodes: [], runtimeAvailable: false, creation: { phase: "provisioning", attempt: 1, updatedAt: "2026-08-15T05:00:00Z" } };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(creating).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(completedTask);
    renderTask("/w/platform-engineering/tasks/task-completed");
    expect(await screen.findByRole("alert", {}, { timeout: 2_500 })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull(), { timeout: 2_500 });
    expect(subscribeToTask).toHaveBeenCalled();
    expect(listTasks).not.toHaveBeenCalled();
  });

  it("uses the approved Session-first Workflow skeleton instead of the legacy Task inspector", async () => {
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");

    await screen.findByRole("heading", { name: completedTask.title });
    expect(document.querySelector('[data-slot="workflow-rail"]')).toBeTruthy();
    expect(
      screen.getByRole("button", { name: "收起 Workflow" }),
    ).toBeTruthy();
    expect(document.querySelector('[data-slot="task-lifecycle-inspector"]')).toBeNull();
    expect(document.querySelector('[data-slot="task-delivery"]')).toBeNull();
    expect(
      screen.queryByRole("separator", {
        name: "调整 Task 工作区与状态面板宽度",
      }),
    ).toBeNull();
  });

  it("selects the actual terminal WorkNode without assuming a deliver id", async () => {
    const terminalTask: TaskSnapshot = {
      ...completedTask,
      mergeRequest: undefined,
      worknodes: [
        ...completedTask.worknodes.slice(0, 3),
        {
          ...completedTask.worknodes[3],
          id: "release",
          title: "发布交付",
          dependsOn: ["review"],
        },
      ],
    };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(terminalTask);
    renderTask("/w/platform-engineering/tasks/task-completed?stage=understand");

    await waitFor(() => expect(document.querySelector('[data-slot="session-node-header"]')).not.toBeNull(), { timeout: 5_000 });

    fireEvent.click(
      await screen.findByRole("button", { name: "检查 发布交付 Node" }),
    );
    await waitFor(() =>
      expect(screen.getByText(/WorkNode · release · 第 1 次执行/)).toBeTruthy(),
    );
  });

  it("sends terminal WorkNode chat to the same session without creating a new Attempt", async () => {
    vi.mocked(subscribeToTask).mockImplementationOnce((_workspace, _task, _after, onEvent, onConnectionChange) => {
      onEvent({ seq: 1, taskId: "task-completed", workNodeId: "deliver", attempt: 1, sessionId: "existing-session", type: "session.started", at: "2026-09-30T05:13:40Z" });
      onConnectionChange(false);
      return () => {};
    });
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");
    const composer = await screen.findByRole("textbox", { name: "发送 Agent Session 消息" }, { timeout: 5_000 });
    fireEvent.change(composer, { target: { value: "解释刚才的验证结论" } });
    fireEvent.keyDown(composer, { key: "Enter" });
    await waitFor(() => expect(sendTaskComposer).toHaveBeenCalledWith(expect.objectContaining({workspaceId:"platform-engineering",taskId:"task-completed",workNodeId:"deliver",sessionId:"existing-session",message:"解释刚才的验证结论",modelRef:{gatewayId:"gateway",model:"coding"}})));
    expect(resumeWorkNode).not.toHaveBeenCalled();
    expect(screen.queryByRole("heading", { name: "SkyMythos Resume" })).toBeNull();
  });

  it("opens Resume only from its explicit action and preserves the chat draft", async () => {
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");

    const composer = await screen.findByRole("textbox", { name: "发送 Agent Session 消息" });
    fireEvent.change(composer, { target: { value: "从需求节点重新核对边界" } });
    fireEvent.click(within(document.querySelector('[data-slot="session-composer-dock"]') as HTMLElement).getByRole("button", { name: "SkyMythos Resume" }));

    expect(await screen.findByRole("heading", { name: "SkyMythos Resume" })).toBeTruthy();
    expect((composer as HTMLTextAreaElement).value).toBe("从需求节点重新核对边界");
    expect(sendTaskComposer).not.toHaveBeenCalled();
    expect((screen.getByLabelText("纠正说明 可选") as HTMLTextAreaElement).value).toBe("从需求节点重新核对边界");
    fireEvent.click(screen.getByRole("combobox", { name: "Resume 起点 WorkNode" }));
    fireEvent.click(await screen.findByRole("option", { name: "理解需求" }));
    fireEvent.click(screen.getByRole("checkbox", { name: /我已确认外部副作用/ }));
    fireEvent.click(screen.getByRole("button", { name: "创建新 Attempt" }));

    await waitFor(() => expect(resumeWorkNode).toHaveBeenCalledWith(expect.objectContaining({
      workspaceId: "platform-engineering",
      taskId: "task-completed",
      workNodeId: "understand",
      text: "从需求节点重新核对边界",
    })));
  });

  it("does not expose PR/MR publication as a post-completion toolbar action", async () => {
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce({
      ...completedTask,
      mergeRequest: undefined,
    });
    renderTask("/w/platform-engineering/tasks/task-completed");

    await screen.findByRole("heading", { name: completedTask.title });
    expect(
      screen.queryByRole("button", { name: "创建 PR/MR" }),
    ).toBeNull();
  });

  it("opens an exact WorkNode output in the Codex-style split review surface", async () => {
    const outputTask: TaskSnapshot = {
      ...completedTask,
      mergeRequest: undefined,
      worknodes: completedTask.worknodes.map((stage) =>
        stage.id === "deliver"
          ? { ...stage, outputs: ["delivery/final.md"] }
          : stage,
      ),
    };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(outputTask);
    vi.mocked(listStageFiles).mockResolvedValueOnce({
      workNodeId: "deliver",
      scope: "artifact",
      files: [],
    });
    renderTask("/w/platform-engineering/tasks/task-completed");

    fireEvent.click(await screen.findByRole("tab", { name: "文件" }));
    fireEvent.click(
      await screen.findByRole("button", {
        name: "打开输出文件 delivery/final.md",
      }),
    );
    expect(
      await screen.findByRole("region", { name: "整理交付 冻结文件" }),
    ).toBeTruthy();
    expect(screen.getAllByText("delivery/final.md").length).toBeGreaterThan(0);
    await waitFor(() =>
      expect(listStageFiles).toHaveBeenCalledWith(
        "platform-engineering",
        "task-completed",
        "deliver",
        "artifact",
      ),
    );
  });

  it.each(["flow", "worknode"] as const)("复用生成的 %s 时须补全员工后才能写入工作区", async (kind) => {
    const user = userEvent.setup();
    const generatedTask = {
      ...completedTask,
      flowId: "generated",
      flowVersion: "r1",
      title: "Release readiness",
    };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(generatedTask);
    vi.mocked(getGeneratedFlow).mockResolvedValue({
      scope: "workspace_private",
      approved: true,
      snapshot: {
        taskId: generatedTask.taskId,
        workspaceId: generatedTask.workspaceId,
        revision: 1,
        sha256: "a".repeat(64),
        explanation: "task-specific",
        confidence: 0.95,
        risk: "low",
        approvalRequired: false,
        worknodes: [
          {
            id: "analyze",
            title: "分析",
            kind: "generated",
            prompt: "Analyze",
            model: "coding",
          },
          {
            id: "deliver",
            title: "交付",
            kind: "generated",
            prompt: "Deliver",
            model: "coding",
            dependsOn: ["analyze"],
          },
        ],
      },
    });
    if (kind === "flow") vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{ name: "review", workspaceId: "platform-engineering", scope: "workspace_private", releases: [{ version: "1.0.0", spec: { title: "发布审查", employee: { id: "employee-a" } } }], tags: { latest: "1.0.0" }, tagRevision: 1 }] as never);
    renderTask("/w/platform-engineering/tasks/task-completed");

    await user.click(await screen.findByRole("button", { name: "保存生成的 Flow 或 WorkNode" }));
    const dialog = screen.getByRole("dialog", { name: "保存生成资产" });
    await user.click(within(dialog).getByRole("link", { name: kind === "flow" ? "新建 Flow 模板" : "新建 WorkNode · 交付" }));
    expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
    expect(importFlowArtifact).not.toHaveBeenCalled();
    expect(saveWorkNodeDraft).not.toHaveBeenCalled();

    if (kind === "flow") {
      const save = await screen.findByRole("button", { name: "创建并编辑" });
      expect(save).toHaveProperty("disabled", true);
      await user.click(screen.getByRole("button", { name: "选择 WorkNode" }));
      const reference = screen.getByRole("dialog", { name: "引用已有 Task Node" });
      await user.click(await within(reference).findByRole("radio", { name: /发布审查/ }));
      await user.click(within(reference).getByRole("button", { name: "引用" }));
      expect(save).toHaveProperty("disabled", true);
      await user.click(screen.getByRole("tab", { name: "源码" }));
      const editor = screen.getByRole("textbox", { name: "编辑 Flow YAML" }) as HTMLTextAreaElement;
      const source = parse(editor.value);
      expect(source).toMatchObject({ metadata: { name: "release-readiness" }, spec: { worknodes: [{ id: "analyze", kind: "template", template: { name: "review" } }, { id: "deliver", dependsOn: ["analyze"] }] } });
      expect(editor.value).not.toMatch(/Analyze|coding|task-specific/);
      source.spec.worknodes[1].employee = { id: "employee-a" };
      fireEvent.change(editor, { target: { value: stringify(source) } });
      await user.click(save);
      await screen.findByText("Flow 已创建");
      expect(importFlowArtifact).toHaveBeenCalledWith("platform-engineering", expect.stringContaining("employee-a"), 0, { scope: "workspace_private" });
    } else {
      vi.mocked(colleagueApi.list).mockResolvedValue({ items: [{ id: "employee-a", ownerUserId: "member", name: "工程员工", kind: "specialist", responsibility: "检查变更", revision: 1, lifecycle: "active", status: "ready", reasons: [], configuration: { responsibility: "检查变更", instructions: "检查变更", capabilities: [] } }], page: 1, size: 20, total: 1 });
      const save = await screen.findByRole("button", { name: "保存" });
      expect(save).toHaveProperty("disabled", true);
      expect(screen.getByRole("textbox", { name: "WorkNode 名称" })).toHaveProperty("value", "release-readiness-deliver");
      await user.click(screen.getByRole("tab", { name: "雇佣员工" }));
      await user.click(screen.getByRole("button", { name: "选择 Agent" }));
      await user.click(await screen.findByRole("radio", { name: "工程员工" }));
      await user.click(screen.getByRole("button", { name: "分配到节点" }));
      await user.click(save);
      await screen.findByText("WorkNode 已创建");
      expect(saveWorkNodeDraft).toHaveBeenCalledWith(expect.objectContaining({
        workspaceId: "platform-engineering", name: "release-readiness-deliver", scope: "workspace_private",
        spec: expect.objectContaining({ employee: { id: "employee-a" }, title: "交付", prompt: "", model: "" }),
      }));
    }
  });

  it("submits real Runner pause and cancel commands", async () => {
    const runningTask: TaskSnapshot = {
      ...completedTask,
      status: "running",
      mergeRequest: undefined,
      worknodes: completedTask.worknodes.map((stage, index) => ({
        ...stage,
        status: index === 3 ? ("running" as const) : stage.status,
      })),
    };
    vi.mocked(getTaskSnapshot)
      .mockResolvedValueOnce(runningTask)
      .mockResolvedValueOnce(runningTask);
    vi.spyOn(window, "confirm").mockReturnValue(true);
    vi.spyOn(window, "prompt").mockReturnValue("operator request");
    renderTask("/w/platform-engineering/tasks/task-completed");

    fireEvent.click(await screen.findByRole("button", { name: "暂停任务" }));
    await waitFor(() =>
      expect(pauseTask).toHaveBeenCalledWith(
        "platform-engineering",
        "task-completed",
      ),
    );
    fireEvent.click(screen.getByRole("button", { name: "取消任务" }));
    await waitFor(() =>
      expect(cancelTask).toHaveBeenCalledWith(
        "platform-engineering",
        "task-completed",
        "operator request",
      ),
    );
  });
  it("renders a frozen pending approval and submits a generation-fenced decision", async () => {
    const pausedTask: TaskSnapshot = {
      ...completedTask,
      taskId: "task-paused",
      status: "paused",
      mergeRequest: undefined,
      executionGeneration: 3,
      pendingApproval: {
        id: "approval-design-1",
        workNodeId: "technical-design",
        attempt: 2,
        executionGeneration: 3,
        artifact: {
          name: "technical-design-json",
          path: "outputs/technical-design.json",
          size: 321,
          sha256: "d".repeat(64),
        },
        requestedAt: "2026-08-20T01:00:00Z",
        expiresAt: "2026-08-21T01:00:00Z",
      },
      worknodes: [
        {
          id: "technical-design",
          title: "技术方案",
          status: "completed",
          attempt: 2,
        },
        { id: "implement", title: "实现", status: "pending" },
      ],
    };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(pausedTask);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={["/w/platform-engineering/tasks/task-paused"]}
        >
          <Routes>
            <Route
              path="/w/:workspaceId/tasks/:taskId"
              element={<TaskDetailPage />}
            />
            <Route
              path="/w/:workspaceId/inbox"
              element={<h1>工作区 Inbox</h1>}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("技术方案等待审批")).toBeTruthy();
    expect(screen.getAllByText("等待审批").length).toBeGreaterThan(0);
    const inboxLink = screen.getByRole("link", { name: "前往 Inbox 查看待处理" });
    expect(inboxLink.getAttribute("href")).toBe("/w/platform-engineering/inbox?view=acceptance&source=task");
    fireEvent.click(inboxLink);
    expect(await screen.findByRole("heading", { name: "工作区 Inbox" })).toBeTruthy();
  });

  it("keeps the ACP Agent Session mounted when only the right inspector mode changes", async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={[
            "/w/platform-engineering/tasks/task-completed?agentView=ide",
          ]}
        >
          <Routes>
            <Route
              path="/w/:workspaceId/tasks/:taskId"
              element={<TaskDetailPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    const session = await screen.findByText("当前未读取到 Session 记录", {}, { timeout: 5_000 });
    expect(screen.queryByRole("tab", { name: "ACP 会话" })).toBeNull();
    expect(screen.queryByRole("tab", { name: "原始 TUI" })).toBeNull();
    fireEvent.click(
      await screen.findByRole("button", { name: "全屏查看执行图" }),
    );
    await screen.findByRole("dialog", { name: "完整执行流程" });

    expect(screen.getByText("当前未读取到 Session 记录")).toBe(session);
    expect(document.querySelector("iframe[title*='Agent IDE']")).toBeNull();
  });

  it("replays the ACP timeline after the task window is reopened", async () => {
    vi.mocked(subscribeToTask).mockImplementation(
      (_workspace, _task, afterSeq, onEvent, onConnectionChange) => {
        expect(afterSeq).toBe(0);
        onConnectionChange(true);
        onEvent({
          seq: 11,
          schemaVersion: 1,
          taskId: "task-completed",
          workNodeId: "understand",
          sessionId: "session-understand",
          type: "session.assistant_message",
          message: "持久化 ACP 历史",
          data: { kind: "message", role: "assistant", contentType: "text" },
          at: "2026-08-15T05:00:00Z",
        });
        return () => {};
      },
    );
    const renderPage = () => {
      const queryClient = new QueryClient({
        defaultOptions: { queries: { retry: false } },
      });
      return render(
        <QueryClientProvider client={queryClient}>
          <MemoryRouter
            initialEntries={[
              "/w/platform-engineering/tasks/task-completed?stage=understand",
            ]}
          >
            <Routes>
              <Route
                path="/w/:workspaceId/tasks/:taskId"
                element={<TaskDetailPage />}
              />
            </Routes>
          </MemoryRouter>
        </QueryClientProvider>,
      );
    };

    const first = renderPage();
    expect(await screen.findByText("持久化 ACP 历史")).toBeTruthy();
    expect(document.querySelector("iframe[title*='Agent IDE']")).toBeNull();
    first.unmount();

    renderPage();
    expect(await screen.findByText("持久化 ACP 历史")).toBeTruthy();
    expect(subscribeToTask).toHaveBeenCalledTimes(2);
  });

  it("keeps Codex sessions in the structured ACP timeline without exposing a native TUI", async () => {
    vi.mocked(subscribeToTask).mockImplementation(
      (_workspace, _task, _afterSeq, onEvent, onConnectionChange) => {
        onConnectionChange(true);
        onEvent({
          seq: 12,
          schemaVersion: 1,
          taskId: "task-completed",
          workNodeId: "understand",
          attempt: 1,
          sessionId: "thread-1",
          type: "session.started",
          runtime: "codex@0.147.0",
          at: "2026-08-15T05:00:00Z",
        });
        return () => {};
      },
    );
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={[
            "/w/platform-engineering/tasks/task-completed?stage=understand",
          ]}
        >
          <Routes>
            <Route
              path="/w/:workspaceId/tasks/:taskId"
              element={<TaskDetailPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(
      await screen.findByRole("heading", {
        name: "A very long completed task title that must not cover runtime state or actions",
      }),
    ).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "ACP 会话" })).toBeNull();
    expect(screen.queryByRole("tab", { name: "原始 TUI" })).toBeNull();
    expect(screen.queryByTitle("Codex 原生终端会话")).toBeNull();
  });

  it("keeps the existing workbench mounted while a snapshot refresh is pending", async () => {
    const creatingTask: TaskSnapshot = {
      ...completedTask,
      taskId: "task-refreshing",
      title: "Refreshing Task",
      status: "creating",
      runtimeAvailable: false,
      worknodes: [],
      creation: {
        phase: "provisioning",
        attempt: 1,
        updatedAt: "2026-08-15T05:00:00Z",
      },
    };
    let finishRefresh: (snapshot: TaskSnapshot) => void = () => {};
    vi.mocked(getTaskSnapshot)
      .mockResolvedValueOnce(creatingTask)
      .mockImplementationOnce(
        () =>
          new Promise<TaskSnapshot>((resolve) => {
            finishRefresh = resolve;
          }),
      );
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={["/w/platform-engineering/tasks/task-refreshing"]}
        >
          <Routes>
            <Route
              path="/w/:workspaceId/tasks/:taskId"
              element={<TaskDetailPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    const title = await screen.findByRole("heading", {
      name: creatingTask.title,
    });
    const page = title.closest('[data-slot="task-detail-page"]');
    const workbench = document.querySelector('[data-slot="task-workbench"]');
    expect(page).toBeTruthy();
    expect(workbench).toBeTruthy();
    await waitFor(() => expect(getTaskSnapshot).toHaveBeenCalledTimes(2), {
      timeout: 2_000,
    });

    expect(title.isConnected).toBe(true);
    expect(page?.isConnected).toBe(true);
    expect(workbench?.isConnected).toBe(true);
    expect(screen.getByRole("heading", { name: creatingTask.title })).toBe(
      title,
    );
    finishRefresh({ ...creatingTask, title: "Refreshed Task" });
    expect(
      await screen.findByRole("heading", { name: "Refreshed Task" }),
    ).toBeTruthy();
  });

  it("keeps the last successful snapshot visible when a background refresh fails", async () => {
    const creatingTask: TaskSnapshot = {
      ...completedTask,
      taskId: "task-refresh-failed",
      title: "Stable Task",
      status: "creating",
      runtimeAvailable: false,
      worknodes: [],
      creation: {
        phase: "waiting_ready",
        attempt: 1,
        updatedAt: "2026-08-15T05:00:00Z",
      },
    };
    vi.mocked(getTaskSnapshot)
      .mockResolvedValueOnce(creatingTask)
      .mockRejectedValueOnce(new Error("snapshot refresh unavailable"));
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={["/w/platform-engineering/tasks/task-refresh-failed"]}
        >
          <Routes>
            <Route
              path="/w/:workspaceId/tasks/:taskId"
              element={<TaskDetailPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    const title = await screen.findByRole("heading", {
      name: creatingTask.title,
    });
    const workbench = document.querySelector('[data-slot="task-workbench"]');
    await waitFor(
      () =>
        expect(screen.getByRole("alert").textContent).toContain(
          "无法读取任务",
        ),
      { timeout: 2_000 },
    );

    expect(title.isConnected).toBe(true);
    expect(workbench?.isConnected).toBe(true);
    expect(screen.getByRole("heading", { name: creatingTask.title })).toBe(
      title,
    );
  });

  it("renders terminal execution state consistently instead of reconnecting or live", async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={["/w/platform-engineering/tasks/task-completed"]}
        >
          <Routes>
            <Route
              path="/w/:workspaceId/tasks/:taskId"
              element={<TaskDetailPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    const title = await screen.findByRole("heading", {
      name: completedTask.title,
    });
    expect(title.getAttribute("title")).toBe(completedTask.title);
    expect(
      screen
        .getAllByText("已完成")
        .some((element) => element.closest('[data-task-slot="task-status-badge"]')),
    ).toBe(true);
    expect(document.querySelector('[data-slot="task-stage-progress"]')?.textContent).toBe(
      "4/4 节点",
    );
    expect(document.querySelector('[data-slot="task-delivery"]')).toBeNull();
    expect(
      screen.getByRole("button", { name: "打开当前 Node Trace" }),
    ).toBeTruthy();
    expect(
      screen.getByRole("button", { name: "打开当前 Node 工作区" }),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "收起 Workflow" }));
    expect(
      screen.getByRole("button", { name: "展开 Workflow 侧栏" }),
    ).toBeTruthy();
    fireEvent.click(
      screen.getByRole("button", { name: "展开 Workflow 侧栏" }),
    );
    expect(
      screen.getByRole("button", {
        name: "打开 Task Context，0 个文档，0 个工作项",
      }),
    ).toBeTruthy();
    expect(screen.queryAllByRole("tooltip")).toHaveLength(0);
    expect(screen.queryByRole("button", { name: "暂停" })).toBeNull();
    expect(screen.queryByRole("button", { name: "取消" })).toBeNull();
    expect(screen.queryByText(/OpenCode renderer profile/i)).toBeNull();
    expect(
      await screen.findByRole("complementary", { name: "Task 执行概览" }),
    ).toBeTruthy();
    expect(document.querySelector('[data-slot="workflow-rail"]')).toBeTruthy();
    expect(screen.getAllByText("执行图")).toHaveLength(1);
    expect(
      screen.getByRole("progressbar", { name: "已完成 4 / 4 个 Node" }),
    ).toBeTruthy();
    expect(
      screen.queryByRole("separator", {
        name: "调整 Task 工作区与状态面板宽度",
      }),
    ).toBeNull();
    expect(screen.getAllByText("Final").length).toBeGreaterThan(0);
    expect(screen.queryByText("Quality Check")).toBeNull();
    expect(screen.queryByText("阻塞检查")).toBeNull();
    expect(screen.queryByTestId("dag-canvas")).toBeNull();

    // SessionTimeline 与右侧概览独立懒加载，先等真实会话内容就绪。
    await waitFor(() => expect(document.querySelector('[data-slot="session-node-header"]')).not.toBeNull());
    const initialSessionHeading = document.querySelector(
      '[data-slot="session-node-header"]',
    )?.textContent;
    fireEvent.click(screen.getByRole("button", { name: "检查 理解需求 Node" }));
    expect(
      screen.getByRole("region", { name: "Flow DAG 进度" }),
    ).toBeTruthy();
    expect(
      screen.getByRole("region", { name: "理解需求 Node 详情" }),
    ).toBeTruthy();
    await waitFor(() => expect(
      document.querySelector('[data-slot="session-node-header"]')?.textContent,
    ).not.toBe(initialSessionHeading));
    expect(
      screen
        .getAllByText("理解需求")
        .some((element) => element.closest('[data-slot="session-node-header"]')),
    ).toBe(true);
    expect(screen.queryByRole("button", { name: "在会话中打开" })).toBeNull();
    expect(screen.queryByRole("button", { name: "完整详情" })).toBeNull();
    expect(screen.queryByRole("button", { name: "执行概览" })).toBeNull();
    expect(
      screen.queryByRole("navigation", { name: "WorkNode 详情视图" }),
    ).toBeNull();
    expect(await screen.findAllByText("执行图")).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "检查 整理交付 Node" }));
    expect(
      screen.getByRole("region", { name: "整理交付 Node 详情" }),
    ).toBeTruthy();
    expect(
      screen.getByRole("tab", { name: "Agent" }).getAttribute("aria-selected"),
    ).toBe("true");

    fireEvent.click(screen.getByRole("button", { name: "全屏查看执行图" }));
    const graphDialog = await screen.findByRole("dialog", {
      name: "完整执行流程",
    });
    expect(graphDialog).toBeTruthy();
    fireEvent.click(
      within(graphDialog).getByRole("button", { name: "检查 理解需求 Node" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "关闭完整执行流程" }));
    expect(
      await screen.findByRole("region", { name: "Flow DAG 进度" }),
    ).toBeTruthy();
    expect(
      screen
        .getByRole("button", { name: "检查 理解需求 Node" })
        .getAttribute("data-state"),
    ).toBe("inspected");
    expect(screen.queryByText("Reconnecting")).toBeNull();
    expect(screen.queryByText("Offline")).toBeNull();
  });

  it("shows the real publication in the header while the Agent summary has no links", async () => {
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");
    await screen.findByRole("heading", { name: completedTask.title });
    const toolbar = document.querySelector('[data-slot="task-action-toolbar"]') as HTMLElement;
    const link = within(toolbar).getByRole("link", { name: "打开 PR #7" });
    expect(link.getAttribute("href")).toBe(completedTask.mergeRequest?.url);
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.textContent).toContain("PR #7");
  });

  it("reads a completed legacy node diff when its snapshot has no Revision metadata", async () => {
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce({
      ...completedTask,
      worknodes: completedTask.worknodes.map((stage) => ({ ...stage, codeRevision: undefined })),
    });
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");
    fireEvent.click(await screen.findByRole("button", { name: "打开当前 Node Changes" }));
    await waitFor(() => expect(readTaskDiff).toHaveBeenCalledWith("platform-engineering", "task-completed", "deliver"));
    const file = await screen.findByRole("button", { name: /app.ts · 修改/ });
    expect(file.getAttribute("aria-expanded")).toBe("false"); fireEvent.click(file);
    await waitFor(() => expect(document.querySelector('[data-slot="task-diff-panel"] [data-diff-kind="addition"]')?.textContent).toContain("+review surface"));
    expect(screen.queryByText("选择带代码 Revision 的 WorkNode 后查看 Changes。")).toBeNull();
  });

  it("shows GitLab delivery as an MR with its real provider URL", async () => {
    const url = "https://gitlab.example/team/repo/-/merge_requests/8";
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce({
      ...completedTask,
      mergeRequest: { provider: "gitlab", branch: "fusion/task-completed", url, number: 8 },
    });
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");
    await screen.findByRole("heading", { name: completedTask.title });
    const toolbar = document.querySelector('[data-slot="task-action-toolbar"]') as HTMLElement;
    expect(within(toolbar).getByRole("link", { name: "打开 MR #8" }).getAttribute("href")).toBe(url);
  });

  it("opens a closable Codex-style Review with Changes, Workspace and Trace", async () => {
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");

    const detailTabs = await screen.findByRole("tablist", {
      name: "Node 详情视图",
    });
    expect(within(detailTabs).queryByRole("tab", { name: "Trace" })).toBeNull();
    expect(
      within(detailTabs).queryByRole("tab", { name: "工作区" }),
    ).toBeNull();
    fireEvent.click(
      screen.getByRole("button", { name: "打开当前 Node Changes" }),
    );
    expect(
      await screen.findByRole("region", { name: "整理交付 Changes" }),
    ).toBeTruthy();
    await waitFor(() =>
      expect(readTaskDiff).toHaveBeenCalledWith(
        "platform-engineering",
        "task-completed",
        "deliver",
      ),
    );
    const file = await screen.findByRole("button", { name: /app.ts · 修改/ });
    expect(file.getAttribute("aria-expanded")).toBe("false"); fireEvent.click(file);
    await waitFor(() =>
      expect(
        document.querySelector('[data-slot="task-diff-panel"] [data-diff-kind="addition"]')
          ?.textContent,
      ).toContain("+review surface"),
    );
    expect(document.querySelector('[data-slot="workflow-rail"]')).toBeNull();
    fireEvent.click(
      screen.getByRole("button", { name: "打开 Workflow 详情" }),
    );
    expect(screen.getByRole("dialog", { name: "工作流" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "检查 理解需求 Node" }));
    expect(
      await screen.findByRole("region", { name: "理解需求 Changes" }),
    ).toBeTruthy();
    fireEvent.click(
      screen.getByRole("button", { name: "打开 Workflow 详情" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "检查 整理交付 Node" }));
    expect(
      await screen.findByRole("region", { name: "整理交付 Changes" }),
    ).toBeTruthy();
    fireEvent.click(
      within(screen.getByRole("tablist", { name: "Review 工作面" })).getByRole(
        "tab",
        { name: "Trace" },
      ),
    );

    expect(
      await screen.findByRole("region", { name: "整理交付 Trace 工作面" }),
    ).toBeTruthy();
    expect(
      await screen.findByRole("region", { name: "Attempt Trace 详情" }),
    ).toBeTruthy();
    expect(screen.getByText("139,695")).toBeTruthy();
    expect(
      screen.getByRole("link", { name: "查看完整 Trace" }).getAttribute("href"),
    ).toContain("stage=deliver&attempt=1");

    const surfaceSwitch = screen.getByRole("tablist", {
      name: "Review 工作面",
    });
    fireEvent.click(
      within(surfaceSwitch).getByRole("tab", { name: "工作区" }),
    );

    expect(
      await screen.findByRole("region", { name: "整理交付 工作区" }),
    ).toBeTruthy();
    expect(document.querySelector('[data-slot="task-workbench"]')?.getAttribute("data-stage-surface")).toBe(
      "open",
    );
    expect(await screen.findByRole("button", { name: "使用 VS Code 打开" })).toBeTruthy();
    expect(screen.getByTestId("task-native-files").textContent).toBe("native:project");
    expect(acquireAgentIDE).not.toHaveBeenCalled();
    expect(acquireAgentIDEControl).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "使用 VS Code 打开" }));
    expect(
      await screen.findByText("只读观察 · 终态 Attempt 不接受写入"),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "全屏显示" })).toBeTruthy();
    expect(screen.getByText("节点 deliver · 尝试 1")).toBeTruthy();
    const ideFrame = await screen.findByTitle("整理交付 Agent IDE 工作区");
    expect(ideFrame.getAttribute("src")).toContain("runtime-ide");
    expect(acquireAgentIDE).toHaveBeenCalledWith({
      workspaceId: "platform-engineering",
      taskId: "task-completed",
      runtimeGeneration: 1,
      workNodeId: "deliver",
      attempt: 1,
    });
    expect(acquireAgentIDEControl).not.toHaveBeenCalled();
    expect(screen.getByText("当前未读取到 Session 记录")).toBeTruthy();

    const workspaceSeparator = screen.getByRole("separator", {
      name: "调整 Task 会话与 WorkNode 工作面宽度",
    });
    expect(workspaceSeparator.getAttribute("aria-valuenow")).toBe("50");
    expect(workspaceSeparator.getAttribute("aria-valuemin")).toBe("35");
    expect(workspaceSeparator.getAttribute("aria-valuemax")).toBe("65");

    fireEvent.click(screen.getByRole("button", { name: "关闭 Review" }));
    expect(
      screen.queryByRole("region", { name: "整理交付 冻结工作区" }),
    ).toBeNull();
    expect(document.querySelector('[data-slot="task-workbench"]')?.getAttribute("data-stage-surface")).toBeNull();
    expect(
      await screen.findByRole("complementary", { name: "工作流" }),
    ).toBeTruthy();
    expect(document.querySelector('[data-slot="task-lifecycle-inspector"]')).toBeNull();
  });

  it("requests control only for a running WorkNode workspace", async () => {
    const runningTask: TaskSnapshot = {
      ...completedTask,
      status: "running",
      mergeRequest: undefined,
      runtimeGeneration: 4,
      worknodes: completedTask.worknodes.map((stage) =>
        stage.id === "deliver"
          ? { ...stage, status: "running" as const, attempt: 2 }
          : stage,
      ),
    };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(runningTask);
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");

    fireEvent.click(
      await screen.findByRole("button", { name: "打开当前 Node 工作区" }),
    );
    expect(await screen.findByRole("button", { name: "使用 VS Code 打开" })).toBeTruthy();
    expect(screen.getByTestId("task-native-files").textContent).toBe("native:project");
    expect(acquireAgentIDE).not.toHaveBeenCalled();
    expect(acquireAgentIDEControl).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "使用 VS Code 打开" }));
    expect(
      await screen.findByText("受控可编辑 · 自动保存到当前 Attempt Worktree"),
    ).toBeTruthy();
    const scope = {
      workspaceId: "platform-engineering",
      taskId: "task-completed",
      runtimeGeneration: 4,
      workNodeId: "deliver",
      attempt: 2,
    };
    expect(acquireAgentIDE).toHaveBeenCalledWith(scope);
    expect(acquireAgentIDEControl).toHaveBeenCalledWith(scope);
    expect(
      screen.getByTitle("整理交付 Agent IDE 工作区").getAttribute("src"),
    ).toContain("token=control");
  });

  it("polls and renders durable creation progress without opening a Runtime subscription", async () => {
    const creatingTask: TaskSnapshot = {
      ...completedTask,
      taskId: "task-creating",
      title: "Accepted Task",
      status: "creating",
      runtimeAvailable: false,
      worknodes: [],
      creation: {
        phase: "provisioning",
        attempt: 2,
        updatedAt: "2026-08-15T05:00:00Z",
      },
    };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(creatingTask);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={["/w/platform-engineering/tasks/task-creating"]}
        >
          <Routes>
            <Route
              path="/w/:workspaceId/tasks/:taskId"
              element={<TaskDetailPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(
      await screen.findByRole("heading", { name: "Accepted Task" }),
    ).toBeTruthy();
    expect(screen.getByText("创建中")).toBeTruthy();
    expect(screen.getByRole("status").textContent).toContain(
      "正在创建 Sandbox",
    );
    expect(screen.getByRole("status").textContent).toContain("第 2 次尝试");
    expect(subscribeToTask).not.toHaveBeenCalled();
    expect(
      screen.getByRole("region", { name: "Task 创建工作区" }),
    ).toBeTruthy();
    expect(
      screen
        .getByRole("tab", { name: "进度" })
        .getAttribute("aria-selected"),
    ).toBe("true");
    expect(screen.getByRole("tab", { name: "上下文" })).toBeTruthy();
    expect(
      screen.getByRole("list", { name: "Task 创建 Pipeline" }),
    ).toBeTruthy();
    expect(screen.getByText("接收任务").closest("li")?.className).toContain(
      "completed",
    );
    expect(screen.getByText("创建 Sandbox").closest("li")?.className).toContain(
      "running",
    );
    expect(
      screen.queryByRole("complementary", { name: "Task 执行概览" }),
    ).toBeNull();
  });

  it("keeps the split workbench and anchors creation failures to their pipeline step", async () => {
    const failedTask: TaskSnapshot = {
      ...completedTask,
      taskId: "task-failed",
      title: "Failed Task",
      status: "failed",
      runtimeAvailable: false,
      worknodes: [],
      creation: {
        phase: "freezing",
        attempt: 1,
        updatedAt: "2026-08-15T05:00:00Z",
        failure: {
          code: "capability_blob_missing",
          message: "Capability Bundle 不存在",
          retryable: false,
        },
      },
    };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(failedTask);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={["/w/platform-engineering/tasks/task-failed"]}
        >
          <Routes>
            <Route
              path="/w/:workspaceId/tasks/:taskId"
              element={<TaskDetailPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(
      await screen.findByRole("heading", { name: "Failed Task" }),
    ).toBeTruthy();
    expect(
      screen.getByRole("region", { name: "Task 创建工作区" }),
    ).toBeTruthy();
    expect(screen.getByRole("alert").textContent).toContain(
      "任务创建失败，请检查配置后重试。",
    );
    expect(screen.getByText("准备执行输入").closest("li")?.className).toContain(
      "failed",
    );
    expect(
      screen.getByText("冻结 Flow、模型与 Git，装配实时知识访问和 Capability"),
    ).toBeTruthy();
    expect(screen.getByText("创建 Sandbox").closest("li")?.className).toContain(
      "pending",
    );
    const preparationBody = document.querySelector('[data-slot="task-preparation-body"]');
    const preparationContent = preparationBody?.firstElementChild;
    expect(preparationBody?.className).toContain("pr-103");
    expect(preparationContent?.className).toContain("mx-auto");
    expect(preparationContent?.className).toContain("w-full");
    expect(preparationContent?.className).not.toContain("ml-auto");
    expect(preparationContent?.className).not.toContain("mr-[380px]");
    fireEvent.click(screen.getByRole("button", { name: "隐藏 Progress" }));
    expect(
      document.querySelector('[data-slot="task-preparation-body"]')?.className,
    ).not.toContain("pr-103");
    fireEvent.click(
      screen.getByRole("button", { name: "重新创建 Sandbox Runtime" }),
    );
    await waitFor(() =>
      expect(retryTaskCreation).toHaveBeenCalledWith(
        "platform-engineering",
        "task-failed",
      ),
    );
  });

  it("点击创建重试后自动移除旧失败并显示新的创建进度", async () => {
    const failed: TaskSnapshot = { ...completedTask, taskId: "task-retry", status: "failed", executionGeneration: 1, worknodes: [], creation: { runId: "creation-retry", status: "failed", phase: "freezing", attempt: 20, updatedAt: "2026-09-27T04:00:00Z", failure: { code: "toolchain_incompatible", message: "版本检查失败", retryable: false } } };
    const queued: TaskSnapshot = { ...failed, status: "creating", creation: { ...failed.creation!, status: "queued", updatedAt: "2026-09-27T04:01:00Z", failure: undefined } };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(failed).mockResolvedValueOnce(queued);
    renderTask("/w/platform-engineering/tasks/task-retry");
    fireEvent.click(await screen.findByRole("button", { name: "重新创建 Sandbox Runtime" }));
    await waitFor(() => expect(getTaskSnapshot).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByRole("button", { name: "重新创建 Sandbox Runtime" })).toBeNull());
    expect(screen.queryByText("版本检查失败")).toBeNull();
    expect(retryTaskCreation).toHaveBeenCalledTimes(1);
  });

  it("opens Task Context while preparation has an unfrozen knowledge selection", async () => {
    const snapshot = {
      ...completedTask,
      taskId: "task-creating",
      status: "creating",
      creation: { status: "running", phase: "freezing", attempt: 8, updatedAt: "2026-09-13T11:00:00Z" },
      knowledge: { projectId: "project-demo", knowledgeBaseIds: ["kb-demo"] },
    } satisfies TaskSnapshot;
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(snapshot);
    renderTask("/w/platform-engineering/tasks/task-creating");
    fireEvent.click(await screen.findByRole("button", { name: "打开 Task Context，0 个文档，0 个工作项" }));
    const dialog = screen.getByRole("dialog", { name: "任务上下文" });
    expect(within(dialog).getByText("未绑定授权策略")).toBeTruthy();
    expect(within(dialog).queryByText("Policy digest")).toBeNull();
  });

  it.each([
    {},
    { snapshotId: "", sha256: "" },
    { snapshotId: "legacy-policy" },
  ])("opens historical Task Context with incomplete knowledge metadata %j", async (knowledge) => {
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce({ ...completedTask, knowledge });
    renderTask("/w/platform-engineering/tasks/task-completed");
    fireEvent.click(await screen.findByRole("button", { name: "打开 Task Context，0 个文档，0 个工作项" }));
    const dialog = screen.getByRole("dialog", { name: "任务上下文" });
    expect(within(dialog).getByText(knowledge.snapshotId || "未绑定授权策略")).toBeTruthy();
    expect(within(dialog).queryByText("Policy digest")).toBeNull();
  });

  it("preserves the frozen Knowledge policy and digest in Task Context", async () => {
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce({
      ...completedTask,
      knowledge: { projectId: "project-demo", snapshotId: "policy-frozen", sha256: "abcdef0123456789" },
    });
    renderTask("/w/platform-engineering/tasks/task-completed");
    fireEvent.click(await screen.findByRole("button", { name: "打开 Task Context，0 个文档，0 个工作项" }));
    const dialog = screen.getByRole("dialog", { name: "任务上下文" });
    expect(within(dialog).getByText("policy-frozen")).toBeTruthy();
    expect(within(dialog).getByText("abcdef012345")).toBeTruthy();
    expect(within(dialog).queryByText("未绑定授权策略")).toBeNull();
  });

  it("keeps the Workflow card beside the session without covering its content", async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter
          initialEntries={["/w/platform-engineering/tasks/task-completed"]}
        >
          <Routes>
            <Route
              path="/w/:workspaceId/tasks/:taskId"
              element={<TaskDetailPage />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    await screen.findByRole("heading", { name: completedTask.title });
    const workspace = document.querySelector(
      '[data-slot="agent-session-workspace"]',
    );
    const layout = document.querySelector(
      '[data-slot="agent-session-layout"]',
    );
    const workflowRail = document.querySelector('[data-slot="workflow-rail"]');
    expect(workspace?.className).toContain("@container/session");
    expect(layout?.className).toContain("flex");
    expect(workflowRail?.className).toContain("h-full");
    expect(workflowRail?.className).toContain("border-l");
    expect(workflowRail?.className).toContain("shrink-0");
    expect(workflowRail?.className).toContain("overflow-hidden");
    expect(workflowRail?.className).not.toContain("absolute");
    expect(workflowRail?.className).not.toContain("shadow-popover");
    expect(document.querySelector('[data-slot="agent-session-panel"]')?.className).not.toContain("pr-[calc(");
    const railBody = workflowRail?.querySelector('[data-slot="workflow-card-body"]');
    expect(railBody?.className).toContain("flex-1");
    expect(railBody?.className).toContain("overflow-y-auto");
    expect(document.querySelector('[data-slot="task-lifecycle-inspector"]')).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "收起 Workflow" }));
    expect(
      document.querySelector('[data-slot="workflow-rail-trigger"]'),
    ).toBeTruthy();
    fireEvent.click(
      screen.getByRole("button", { name: "展开 Workflow 侧栏" }),
    );
    expect(
      document.querySelector('[data-slot="workflow-rail"]'),
    ).toBeTruthy();
    fireEvent.click(
      screen.getByRole("button", {
        name: "打开 Task Context，0 个文档，0 个工作项",
      }),
    );
    expect(screen.getByRole("dialog", { name: "任务上下文" })).toBeTruthy();
    expect(
      screen.getByRole("tablist", { name: "任务上下文章节" }),
    ).toBeTruthy();
    expect(
      screen
        .getByRole("tab", { name: "概览" })
        .getAttribute("aria-selected"),
    ).toBe("true");
    const drawer = document.querySelector('[data-slot="task-context-drawer"]');
    const drawerBody = document.querySelector(
      '[data-slot="task-context-body"]',
    );
    expect(drawer?.className).toContain("w-[min(38rem,92vw)]");
    expect(drawer?.className).toContain("text-foreground");
    expect(drawerBody?.className).toContain("overflow-x-hidden");
    expect(document.querySelector(".context-overview")).toBeNull();
  });

  it("keeps the Task action toolbar locally scrollable without a visible scrollbar", async () => {
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");
    await screen.findByRole("heading", { name: completedTask.title });

    const toolbar = document.querySelector('[data-slot="task-action-toolbar"]');
    expect(toolbar).toBeTruthy();
    expect(toolbar?.className).toContain("overflow-x-auto");
    expect(toolbar?.className).toContain("flex-nowrap");
    expect(toolbar?.className).toContain("[scrollbar-width:none]");
    expect(toolbar?.className).toContain("[&::-webkit-scrollbar]:hidden");
  });

  it("pins the Session Composer to the workbench bottom while only the transcript scrolls", async () => {
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");
    await screen.findByRole("textbox", { name: "发送 Agent Session 消息" }, { timeout: 5_000 });

    const workspace = document.querySelector(
      '[data-slot="agent-session-workspace"]',
    ) as HTMLElement;
    const panel = document.querySelector(
      '[data-slot="agent-session-panel"]',
    ) as HTMLElement;
    const timeline = document.querySelector(
      '[data-slot="session-timeline"]',
    ) as HTMLElement;
    const streamShell = document.querySelector(
      '[data-slot="session-stream-shell"]',
    ) as HTMLElement;
    const stream = document.querySelector('[data-slot="session-stream"]') as HTMLElement;
    const composer = document.querySelector(
      '[data-slot="session-composer-dock"]',
    ) as HTMLElement;

    expect(workspace.className).toContain("h-full");
    expect(panel.className).toContain("h-full");
    expect(panel.className).toContain("overflow-hidden");
    expect(timeline.className).toContain("h-full");
    expect(streamShell.className).toContain("flex-1");
    expect(stream.className).toContain("overflow-y-auto");
    expect(composer.className).toContain("shrink-0");
  });

  it("portals action tooltips outside the scroll container for hover and keyboard focus", async () => {
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");
    await screen.findByRole("heading", { name: completedTask.title });

    const toolbar = document.querySelector('[data-slot="task-action-toolbar"]');
    expect(within(toolbar as HTMLElement).queryByRole("button", { name: "全屏" })).toBeNull();
    const changes = screen.getByRole("button", { name: "打开当前 Node Changes" });
    for (const name of [
      "打开当前 Node Changes",
      "隐藏 Workflow",
      "打开当前 Node Trace",
      "打开当前 Node 工作区",
      "打开 Task Context，0 个文档，0 个工作项",
    ]) {
      expect(
        screen
          .getByRole("button", { name })
          .parentElement?.getAttribute("data-state"),
      ).toBe("closed");
    }
    expect(screen.queryAllByRole("tooltip")).toHaveLength(0);

    fireEvent.pointerMove(changes, { pointerType: "mouse" });
    const hoverTooltip = await screen.findByRole("tooltip");
    expect(hoverTooltip.textContent).toContain("变更");
    expect(hoverTooltip.textContent).toContain("打开当前 WorkNode 的冻结 Changes");
    expect(toolbar?.contains(hoverTooltip)).toBe(false);

    cleanup();
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");
    await screen.findByRole("heading", { name: completedTask.title });
    const focusToolbar = document.querySelector(
      '[data-slot="task-action-toolbar"]',
    );
    fireEvent.focus(screen.getByRole("button", { name: "打开当前 Node Changes" }));
    const focusTooltip = await waitFor(() => {
      const tooltip = document.querySelector<HTMLElement>(
        '[data-slot="tooltip-content"]',
      );
      expect(tooltip).toBeTruthy();
      return tooltip!;
    });
    expect(focusTooltip.textContent).toContain("变更");
    expect(focusToolbar?.contains(focusTooltip)).toBe(false);
  });

  it("renders the creation DAG beside a readable desktop fact grid", async () => {
    const creatingTask: TaskSnapshot = {
      ...completedTask,
      status: "creating",
      runtimeAvailable: false,
      worknodes: [],
      creation: {
        phase: "freezing",
        attempt: 1,
        updatedAt: "2026-08-15T05:00:00Z",
      },
    };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(creatingTask);
    renderTask("/w/platform-engineering/tasks/task-creating");

    await screen.findByRole("heading", { name: completedTask.title });
    const workspace = screen.getByRole("region", { name: "Task 创建工作区" });
    const preparationBody = workspace.querySelector('[data-slot="task-preparation-body"]');
    const preparationContent = workspace.querySelector(
      '[data-slot="task-preparation-body"] > div',
    );
    expect(preparationBody?.className).toContain("pr-103");
    expect(preparationContent?.className).toContain("mx-auto");
    expect(preparationContent?.className).toContain("max-w-260");
    expect(preparationContent?.className).not.toContain("ml-auto");
    expect(preparationContent?.className).not.toContain("mr-[380px]");
    expect(workspace.querySelector("dl")?.className).toContain(
      "grid-cols-2",
    );
    expect(
      within(workspace).getByText(completedTask.repository).className,
    ).toContain("break-all");
    expect(
      within(workspace).getByRole("list", { name: "Task 创建 Pipeline" }),
    ).toBeTruthy();
    expect(workspace.querySelector('[data-state="working"]')).toBeTruthy();
  });

  it("groups task header actions with aligned outline primary actions and toggle active state", async () => {
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce({
      ...completedTask,
      status: "failed",
      runtimeAvailable: false,
    });
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");
    await screen.findByRole("heading", { name: completedTask.title });

    const toolbar = screen.getByRole("toolbar", { name: "任务操作" });
    expect(toolbar.getAttribute("data-slot")).toBe("task-action-toolbar");
    expect(toolbar.className).toContain("items-center");
    expect(within(toolbar).getAllByRole("separator")).toHaveLength(2);

    const primaryGroup = within(toolbar).getByRole("group", { name: "主操作" });
    const viewGroup = within(toolbar).getByRole("group", { name: "视图切换" });
    const controlGroup = within(toolbar).getByRole("group", { name: "上下文与运行控制" });
    expect(primaryGroup.className).toContain("items-center");
    expect(viewGroup.className).toContain("items-center");
    expect(controlGroup.className).toContain("items-center");

    expect(within(primaryGroup).getByRole("link", { name: "打开 PR #7" })).toBeTruthy();
    const restoreButton = within(primaryGroup).getByRole("button", { name: "从快照恢复" });
    expect(restoreButton.getAttribute("data-variant")).toBe("outline");
    expect(restoreButton.getAttribute("data-size")).toBe("default");
    fireEvent.click(restoreButton);
    expect(await screen.findByRole("dialog", { name: "从快照恢复" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "取消" }));

    const viewLabels = within(viewGroup)
      .getAllByRole("button")
      .map((button) => button.getAttribute("aria-label"));
    expect(viewLabels).toEqual([
      "打开当前 Node Changes",
      "打开当前 Node 工作区",
      "打开当前 Node Trace",
      "隐藏 Workflow",
    ]);

    const traceButton = within(viewGroup).getByRole("button", { name: "打开当前 Node Trace" });
    expect(traceButton.getAttribute("aria-pressed")).toBe("false");
    fireEvent.click(traceButton);
    expect(traceButton.getAttribute("aria-pressed")).toBe("true");
    expect(await screen.findByRole("region", { name: "整理交付 Trace 工作面" })).toBeTruthy();

    fireEvent.click(traceButton);
    expect(traceButton.getAttribute("aria-pressed")).toBe("false");
    expect(screen.queryByRole("region", { name: "整理交付 Trace 工作面" })).toBeNull();
  });

  it("已完成任务切换节点后不显示冗余跟随提示栏，运行中任务查看前置节点时提供跟随入口", async () => {
    renderTask("/w/platform-engineering/tasks/task-completed?stage=deliver");
    await waitFor(() => expect(document.querySelector('[data-slot="session-node-header"]')).not.toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "检查 理解需求 Node" }));
    expect(document.querySelector(".session-follow-strip")).toBeNull();
    expect(screen.queryByRole("button", { name: "跟随当前运行" })).toBeNull();
    expect(screen.queryByText(/正在查看 理解需求/)).toBeNull();

    cleanup();
    const runningTask: TaskSnapshot = {
      ...completedTask,
      taskId: "task-running-follow",
      status: "running",
      mergeRequest: undefined,
      worknodes: completedTask.worknodes.map((stage, index) => ({
        ...stage,
        status: index === 3 ? ("running" as const) : stage.status,
      })),
    };
    vi.mocked(getTaskSnapshot).mockResolvedValueOnce(runningTask);
    renderTask("/w/platform-engineering/tasks/task-running-follow");
    await waitFor(() => expect(document.querySelector('[data-slot="session-node-header"]')?.textContent).toContain("整理交付"));
    expect(screen.queryByRole("button", { name: "跟随当前运行" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "检查 理解需求 Node" }));
    await waitFor(() => expect(document.querySelector('[data-slot="session-node-header"]')?.textContent).toContain("理解需求"));
    const followButton = screen.getByRole("button", { name: "跟随当前运行" });
    expect(followButton.closest('[data-slot="session-node-header"]')).toBeTruthy();

    fireEvent.click(followButton);
    await waitFor(() => expect(document.querySelector('[data-slot="session-node-header"]')?.textContent).toContain("整理交付"));
    expect(screen.queryByRole("button", { name: "跟随当前运行" })).toBeNull();
  });

  it("不存在的任务返回 404 时显示错误状态与返回列表入口，不再无限 loading", async () => {
    vi.mocked(getTaskSnapshot).mockRejectedValueOnce(Object.assign(new Error("The Task was not found."), { status: 404 }));
    renderTask("/w/platform-engineering/tasks/nonexistent-e2e-check");
    const alert = await screen.findByRole("alert");
    expect(alert.getAttribute("data-slot")).toBe("task-detail-error");
    expect(alert.textContent).toContain("nonexistent-e2e-check");
    expect(screen.queryByText("正在连接 Task Runtime")).toBeNull();
    expect(screen.getByRole("button", { name: "重试" })).toBeTruthy();
    const backLink = screen.getByRole("link", { name: "返回任务列表" });
    expect(backLink.getAttribute("href")).toBe("/w/platform-engineering/tasks");
  });
});

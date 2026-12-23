// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TaskSnapshot } from "../lib/types";
import {
  getTaskSnapshot,
  listWorkNodeDefinitions,
  subscribeToTask,
} from "../lib/http-api";
import { getTaskConversationArchive } from "../lib/task-conversation-archive";
import { TaskDetailPage } from "./task-detail-page";
import "../components/session-timeline";
import "../components/worknode-inspector";

vi.mock("../lib/sandbox-ide-session", () => ({
  connectIDESession: vi.fn(async (url: string) => ({ url, expiresAt: Date.now() + 300_000 })),
}));
vi.mock("../lib/task-conversation-archive", () => ({
  getTaskConversationArchive: vi.fn().mockResolvedValue({ status: "not_started" }),
  downloadTaskConversationArchive: vi.fn(),
}));
const taskWorkspaceMocks = vi.hoisted(() => ({
  resolve: vi.fn(),
  request: vi.fn(),
  access: vi.fn(),
  release: vi.fn(),
}));
vi.mock("../lib/task-workspace-api", () => ({
  taskTargetKey: (target: {
    workspaceId: string;
    taskId: string;
    workNodeId: string;
    attempt: number;
    executionGeneration: number;
    runtimeGeneration: number;
    sessionId: string;
  }) =>
    JSON.stringify([
      target.workspaceId,
      target.taskId,
      target.workNodeId,
      target.attempt,
      target.executionGeneration,
      target.runtimeGeneration,
      target.sessionId,
    ]),
  resolveTaskWorkspace: taskWorkspaceMocks.resolve,
  taskWorkspaceRequest: taskWorkspaceMocks.request,
  taskWorkspaceAccess: taskWorkspaceMocks.access,
}));
vi.mock("../components/session-files-panel", () => ({
  SessionFilesPanel: ({ scope }: { scope: string }) => (
    <div data-testid="task-native-files">native:{scope}</div>
  ),
}));

const offlineTask: TaskSnapshot = {
  taskId: "task-offline",
  workspaceId: "platform-engineering",
  title: "Offline chat replay after sandbox reclamation",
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
  status: "failed",
  runtimeAvailable: false,
  creation: {
    runId: "run-offline",
    status: "succeeded",
    phase: "done",
    attempt: 1,
    acceptedAt: "2026-08-15T04:59:00Z",
    updatedAt: "2026-08-15T05:00:00Z",
    completedAt: "2026-08-15T05:00:00Z",
  },
  mergeRequest: {
    provider: "github",
    branch: "fusion/task-offline",
    url: "https://github.com/skymythos/codex-insights/pull/7",
    number: 7,
  },
  worknodes: [
    {
      id: "understand",
      title: "理解需求",
      status: "completed",
      attempt: 1,
      dependsOn: [],
    },
    {
      id: "code",
      title: "实现代码",
      status: "failed",
      attempt: 1,
      dependsOn: ["understand"],
      failure: "step-2 failed",
    },
    {
      id: "deliver",
      title: "整理交付",
      status: "pending",
      dependsOn: ["code"],
    },
  ],
};

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn(async () => ({
    userId: "member",
    displayName: "工程成员",
    workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }],
  })));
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
vi.mock("../lib/http-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/http-api")>()),
  getTaskSnapshot: vi.fn(),
  listTaskQuestions: vi.fn().mockResolvedValue([]),
  listRuntimeSnapshots: vi.fn().mockResolvedValue([]),
  respondTaskQuestion: vi.fn(),
  listTasks: vi.fn().mockImplementation(async () => [offlineTask]),
  subscribeToTask: vi.fn(),
  interveneSession: vi.fn(),
  queueSessionMessage: vi.fn(),
  readTaskComposer: vi.fn(async (input) =>
    input.kind === "queue"
      ? { ...input, revision: 1, paused: false, items: [] }
      : { workModes: [{ id: "default", name: "默认模式" }], currentWorkMode: "default" },
  ),
  controlTaskQueue: vi.fn(),
  sendTaskComposer: vi.fn(async (input) => ({ ...input, revision: 2, paused: false, items: [] })),
  listCapabilities: vi.fn(async () => []),
  listMarketplaceAssets: vi.fn(async () => []),
  listChatModels: vi.fn(async () => ({ models: [] })),
  getChatActionModeSettings: vi.fn(async () => ({
    requestedMode: "smart_approval",
    workspaceMaximum: { mode: "automatic", revision: 1 },
    userDefault: { mode: "smart_approval", revision: 1 },
  })),
  resumeWorkNode: vi.fn().mockResolvedValue(undefined),
  retryTaskCreation: vi.fn().mockResolvedValue(undefined),
  pauseTask: vi.fn().mockResolvedValue(undefined),
  cancelTask: vi.fn().mockResolvedValue(undefined),
  getGeneratedFlow: vi.fn(),
  getCurrentIdentity: mockGetCurrentIdentity,
  getEmployeeWorkNodeDefinition: vi.fn(async () => ({
    employeeId: "employee-a",
    displayName: "工程员工",
    spec: { title: "检查变更", skills: [], mcp: [] },
  })),
  listWorkNodeDefinitions: vi.fn(async () => []),
  listAvailableModels: vi.fn(async () => []),
  listAgentRuntimeCatalog: vi.fn(async () => []),
  listStageFiles: vi.fn().mockResolvedValue({ workNodeId: "deliver", scope: "code", revision: "a", files: [] }),
  readStageFile: vi.fn(),
  readTaskDiff: vi.fn(),
  acquireAgentIDE: vi.fn(),
  acquireAgentIDEControl: vi.fn(),
  getTaskObservabilityOverview: vi.fn().mockResolvedValue({
    taskId: "task-offline",
    traceId: "trace-offline",
    availability: "available",
    status: "failed",
    flowId: "feature-delivery",
    flowVersion: "1.4.2",
    startedAt: "2026-08-15T05:00:00Z",
    endedAt: "2026-08-15T05:01:05Z",
    durationMs: 65_000,
    completedStages: 1,
    failedStages: 1,
    attempts: 2,
    agentTurns: 1,
    llmCalls: 1,
    toolCalls: 1,
    toolErrors: 1,
    tokens: { input: 100, output: 50, reasoning: 0, cacheRead: 0, cacheWrite: 0 },
    cost: { available: false, calls: 1 },
    warnings: [],
    worknodes: [],
  }),
  getTaskObservabilityTrace: vi.fn().mockResolvedValue({
    taskId: "task-offline",
    traceId: "trace-offline",
    availability: "available",
    warnings: [],
    spans: [],
  }),
}));

vi.mock("../lib/colleague-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/colleague-api")>()),
  colleagueApi: { list: vi.fn() },
}));
vi.mock("../components/dag-canvas", () => ({
  DAGCanvas: ({ onSelectStage }: { onSelectStage: (workNodeId: string) => void }) => (
    <div data-testid="dag-canvas">
      <button onClick={() => onSelectStage("understand")}>打开理解需求</button>
    </div>
  ),
}));

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([]);
  vi.mocked(getTaskSnapshot).mockResolvedValue(offlineTask);
  vi.mocked(getTaskConversationArchive).mockResolvedValue({ status: "not_started" });
  const target = {
    workspaceId: "platform-engineering",
    taskId: "task-offline",
    workNodeId: "code",
    attempt: 1,
    executionGeneration: 1,
    runtimeGeneration: 1,
    sessionId: "",
  };
  taskWorkspaceMocks.resolve.mockResolvedValue(target);
  taskWorkspaceMocks.request.mockResolvedValue({ target, area: "code", payload: {} });
  taskWorkspaceMocks.access.mockReturnValue({
    commands: { release: taskWorkspaceMocks.release },
    list: vi.fn(),
    read: vi.fn(),
  });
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

afterEach(cleanup);

function renderTask(path: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/w/:workspaceId/tasks/:taskId" element={<TaskDetailPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("TaskDetailPage offline chat log replay", () => {
  it("replays offline worknode chat logs, preserves node switching, disables composer, and opens archive after sandbox reclamation", async () => {
    vi.mocked(getTaskConversationArchive).mockResolvedValue({
      status: "ready",
      snapshotId: "transcript-task-offline-g1",
      document: {
        version: 1,
        taskId: "task-offline",
        workspaceId: "platform-engineering",
        executionGeneration: 1,
        throughSequence: 6,
        complete: true,
        exportedAt: "2026-11-28T12:00:00Z",
        messages: [
          {
            id: "arch-1",
            sequence: 1,
            role: "user",
            workNodeId: "understand",
            executionGeneration: 1,
            text: "请先梳理仓库结构",
            at: "2026-11-28T11:58:00Z",
          },
          {
            id: "arch-2",
            sequence: 2,
            role: "assistant",
            workNodeId: "code",
            executionGeneration: 1,
            text: "实现节点执行日志归档回复",
            at: "2026-11-28T11:59:00Z",
          },
        ],
      },
    });
    vi.mocked(subscribeToTask).mockImplementation(
      (_workspace, _task, _afterSeq, onEvent, onConnectionChange) => {
        onConnectionChange(true);
        onEvent({
          seq: 1,
          schemaVersion: 1,
          taskId: "task-offline",
          workNodeId: "understand",
          attempt: 1,
          sessionId: "s-understand",
          type: "session.user_message",
          message: "请先梳理仓库结构",
          at: "2026-11-28T11:58:00Z",
        });
        onEvent({
          seq: 2,
          schemaVersion: 1,
          taskId: "task-offline",
          workNodeId: "understand",
          attempt: 1,
          sessionId: "s-understand",
          type: "session.assistant_message",
          message: "已完成理解需求输出",
          data: { kind: "message", role: "assistant", contentType: "text" },
          at: "2026-11-28T11:58:10Z",
        });
        onEvent({
          seq: 3,
          schemaVersion: 1,
          taskId: "task-offline",
          workNodeId: "code",
          attempt: 1,
          sessionId: "s-code",
          type: "session.user_message",
          message: "开始修改代码",
          at: "2026-11-28T11:58:20Z",
        });
        onEvent({
          seq: 4,
          schemaVersion: 1,
          taskId: "task-offline",
          workNodeId: "code",
          attempt: 1,
          sessionId: "s-code",
          type: "session.tool.completed",
          toolName: "Bash",
          toolCallId: "tc-offline-1",
          summary: "Bash failed with exit 1",
          at: "2026-11-28T11:58:30Z",
        });
        onEvent({
          seq: 5,
          schemaVersion: 1,
          taskId: "task-offline",
          workNodeId: "code",
          attempt: 1,
          sessionId: "s-code",
          type: "session.assistant_message",
          message: "实现节点离线回放回复",
          data: { kind: "message", role: "assistant", contentType: "text" },
          at: "2026-11-28T11:58:40Z",
        });
        onEvent({
          seq: 6,
          schemaVersion: 1,
          taskId: "task-offline",
          type: "task.failed",
          snapshot: offlineTask,
          at: "2026-11-28T11:59:00Z",
        });
        onConnectionChange(false);
        return () => {};
      },
    );

    renderTask("/w/platform-engineering/tasks/task-offline");

    expect(await screen.findByText("开始修改代码")).toBeTruthy();
    expect(screen.getByText("实现节点离线回放回复")).toBeTruthy();

    const composerInput = screen.getByPlaceholderText(
      "Runtime 不可用；请先 Restore 后再 Resume",
    ) as HTMLTextAreaElement;
    expect(composerInput.disabled).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: "检查 理解需求 Node" }));
    expect(await screen.findByText("请先梳理仓库结构")).toBeTruthy();
    expect(screen.getByText("已完成理解需求输出")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();

    expect(await screen.findByText("对话已归档")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "查看记录" }));
    expect(await screen.findByText("实现节点执行日志归档回复")).toBeTruthy();
  });
});

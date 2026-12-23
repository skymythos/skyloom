// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { activeEdition } from "../edition";
import {
  LegacyTaskObservabilityRedirect,
  ObservabilityRunPage,
  ObservabilityRunsPage,
} from "./observability-runs-page";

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
  listObservabilityRuns: vi.fn(),
  listDevelopmentEnvironments: vi.fn(),
  listServerlessInvocations: vi.fn(),
  getCurrentIdentity: vi.fn(),
  getObservabilityRun: vi.fn(),
  resolveObservabilityRunByTask: vi.fn(),
  purgeObservabilityRun: vi.fn(),
}));
vi.mock("../lib/observability-api", () => ({
  listWorkspaceObservabilityRuns: vi.fn(),
  listObservabilitySessions: vi.fn(),
  getWorkspaceObservability: vi.fn(),
  getObservabilityCollectionStatus: vi.fn(),
  getObservabilitySession: vi.fn(),
}));
const rpc = await import("../lib/http-api");
const observabilityApi = await import("../lib/observability-api");

beforeEach(() => {
  vi.mocked(rpc.listObservabilityRuns).mockResolvedValue([
    {
      runId: "run-1",
      workspaceId: "platform-engineering",
      taskId: "task-deleted",
      title: "Deleted task run",
      workloadKind: "workflow",
      status: "completed",
      availability: "partial",
      startedAt: "2026-08-16T02:00:00Z",
      detailExpiresAt: "2026-08-23T02:00:00Z",
      indexExpiresAt: "2026-11-14T02:00:00Z",
      durationMillis: 1200,
      turns: 2,
      toolCalls: 3,
      inputTokens: 10,
      outputTokens: 20,
      estimatedCostUsd: 0.01,
      deletedAt: "2026-08-16T03:00:00Z",
    },
  ]);
  vi.mocked(rpc.resolveObservabilityRunByTask).mockResolvedValue({
    runId: "run-1",
    workspaceId: "platform-engineering",
    taskId: "task-deleted",
    title: "Deleted task run",
    workloadKind: "workflow",
    status: "completed",
    availability: "partial",
    startedAt: "2026-08-16T02:00:00Z",
    detailExpiresAt: "2026-08-23T02:00:00Z",
    indexExpiresAt: "2026-11-14T02:00:00Z",
    durationMillis: 1200,
    turns: 2,
    toolCalls: 3,
    inputTokens: 10,
    outputTokens: 20,
    estimatedCostUsd: 0.01,
  });
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(rpc.listServerlessInvocations).mockResolvedValue([]);
  vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({
    userId: "admin",
    displayName: "Admin",
    isAdmin: true,
    isSystemAdmin: true,
  });
  vi.mocked(observabilityApi.listWorkspaceObservabilityRuns).mockImplementation(async (filter) => {
    const items = await rpc.listObservabilityRuns(filter.workspaceId);
    return { items, total: items.length, page: filter.page ?? 1, size: filter.size ?? items.length };
  });
});
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

it.each([
  ["range=abc", 7], ["range=Infinity", 7], ["range=-1", 7], ["range=999999999999", 7],
  ["range=1", 1], ["range=7", 7], ["range=30", 30],
  ["range=abc&from=invalid&to=invalid", 7],
  ["range=7&to=-271821-04-20T00%3A00%3A00.000Z", 7],
])("URL %s 使用有效白名单时间范围，页面保持可用", async (search, days) => {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[`/w/platform-engineering/observability?scope=runs&${search}`]}><Routes><Route path="/w/:workspaceId/observability" element={<ObservabilityRunsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  expect(await screen.findByText("Deleted task run")).toBeTruthy();
  const filter = vi.mocked(observabilityApi.listWorkspaceObservabilityRuns).mock.calls.at(-1)![0];
  expect(Number.isFinite(Date.parse(filter.from!))).toBe(true);
  expect(Number.isFinite(Date.parse(filter.to!))).toBe(true);
  expect(Date.parse(filter.to!) - Date.parse(filter.from!)).toBe(Number(days) * 86_400_000);
});

it("does not present an uncollected run as zero token or tool usage", async () => {
  const run = (await rpc.listObservabilityRuns("platform-engineering"))[0];
  vi.mocked(rpc.listObservabilityRuns).mockResolvedValue([{ ...run, title: "Missing telemetry", deletedAt: undefined, status: "failed", availability: "degraded", inputTokens: 0, outputTokens: 0, turns: 0, toolCalls: 0 }]);
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/observability?scope=runs"]}><Routes><Route path="/w/:workspaceId/observability" element={<ObservabilityRunsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  expect(await screen.findByText("Missing telemetry")).toBeTruthy();
  expect(screen.getByText("用量未知")).toBeTruthy();
  expect(screen.getByText("尚未收到统计")).toBeTruthy();
  expect(screen.queryByText("0 Token")).toBeNull();
  expect(screen.getByText("失败")).toBeTruthy();
});

function ScopeSwitcher() {
  const navigate = useNavigate();
  return (
    <>
      <button onClick={() => navigate("?scope=runs")}>查看全部范围</button>
      <ObservabilityRunsPage />
    </>
  );
}

it("lists a Run after its Task was deleted", async () => {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter initialEntries={["/w/platform-engineering/observability"]}>
        <Routes>
          <Route
            path="/w/:workspaceId/observability"
            element={<ObservabilityRunsPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findByText("Deleted task run")).toBeTruthy();
  expect(screen.getByText("Task 已删除")).toBeTruthy();
  if (activeEdition().capabilities.deepObservability) {
    expect(
      screen
        .getByRole("link", { name: "Deleted task run" })
        .getAttribute("href"),
    ).toBe("/w/platform-engineering/observability/run-1");
  } else {
    expect(screen.getByRole("button", { name: "Deleted task run" })).toBeTruthy();
  }
});

it("separates machine, Workflow and Agent Bot observability", async () => {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter initialEntries={["/w/platform-engineering/observability"]}>
        <Routes>
          <Route
            path="/w/:workspaceId/observability"
            element={<ObservabilityRunsPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(
    await screen.findByRole("heading", { name: "可观测总览" }),
  ).toBeTruthy();
  expect(
    screen.getByText(
      "SkyBot 与 Tasks 的执行结果、消耗和采集覆盖。",
    ),
  ).toBeTruthy();
  expect(screen.getByRole("heading", { name: "个人云电脑" })).toBeTruthy();
  expect(screen.getByRole("heading", { name: "工作流" })).toBeTruthy();
  expect(screen.getByRole("heading", { name: "助手" })).toBeTruthy();
  expect(screen.getByRole("heading", { name: "最近执行" })).toBeTruthy();
  expect(
    screen.getByRole("link", { name: /查看全部执行/ }).getAttribute("href"),
  ).toBe("/w/platform-engineering/observability?scope=runs");
  expect(screen.queryByRole("textbox", { name: "搜索执行" })).toBeNull();
  expect(screen.queryByText("节点状态")).toBeNull();
});

it("uses scope-neutral empty copy in the all Runs index", async () => {
  vi.mocked(rpc.listObservabilityRuns).mockResolvedValueOnce([]);
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter
        initialEntries={["/w/platform-engineering/observability?scope=runs"]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/observability"
            element={<ObservabilityRunsPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findByText("没有符合条件的 Run")).toBeTruthy();
  expect(screen.queryByText(/Agent Run/)).toBeNull();
});

it("does not keep the all-Runs refresh button busy after leaving an unfinished machine request", async () => {
  vi.mocked(rpc.listDevelopmentEnvironments).mockReturnValue(
    new Promise(() => {}),
  );
  const user = userEvent.setup();
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter
        initialEntries={[
          "/w/platform-engineering/observability?scope=machines",
        ]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/observability"
            element={<ScopeSwitcher />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findByText("正在读取个人云电脑状态")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "查看全部范围" }));
  expect(
    await screen.findByRole("heading", { name: "执行记录", level: 1 }),
  ).toBeTruthy();
  expect(
    (screen.getByRole("button", { name: "刷新" }) as HTMLButtonElement)
      .disabled,
  ).toBe(false);
});

it("只展示个人开发机状态与 PVC，不聚合 Workspace 资源时序", async () => {
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([
    {
      id: "dev-1",
      ownerId: "member",
      name: "frontend-lab",
      size: "standard",
      imageTemplateId: "ubuntu",
      operatingSystem: "linux",
      cpuMillis: 2000,
      memoryMiB: 4096,
      storageGiB: 50,
      pvcName: "pvc-member",
      storageClassName: "local-path",
      status: "running",
      desiredState: "running",
      ready: true,
      managedServices: [],
      createdAt: "2026-08-16T01:00:00Z",
      updatedAt: "2026-08-16T01:00:00Z",
      generation: 1,
      idleTimeoutMinutes: 60,
      lastActivityAt: "2026-08-16T01:00:00Z",
      backupStatus: "ready",
      legacyMigrationStatus: "not_applicable",
    },
  ]);
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter
        initialEntries={[
          "/w/platform-engineering/observability?scope=machines",
        ]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/observability"
            element={<ObservabilityRunsPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findByText("pvc-member")).toBeTruthy();
  expect(screen.getByText("50 GiB")).toBeTruthy();
  expect(
    screen.getByText(/资源时序不再归入\s*工作区 Observability 聚合/),
  ).toBeTruthy();
  expect(rpc.listDevelopmentEnvironments).toHaveBeenCalledWith();
});

it("在开发机范围展示原生 Turn Run、Token 与失败状态", async () => {
  vi.mocked(rpc.listObservabilityRuns).mockResolvedValueOnce([
    {
      runId: "dev-run-1",
      workspaceId: "platform-engineering",
      taskId: "turn-1",
      title: "本地 Agent 修复",
      workloadKind: "development_machine",
      workloadId: "conversation-dev-1",
      status: "failed",
      availability: "available",
      startedAt: "2026-08-16T02:00:00Z",
      detailExpiresAt: "2026-08-23T02:00:00Z",
      indexExpiresAt: "2026-11-14T02:00:00Z",
      durationMillis: 1200,
      turns: 2,
      toolCalls: 3,
      inputTokens: 10,
      outputTokens: 20,
      estimatedCostUsd: 0.01,
    },
  ]);
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValueOnce([
    {
      id: "dev-1",
      ownerId: "member",
      name: "frontend-lab",
      size: "standard",
      imageTemplateId: "ubuntu",
      operatingSystem: "linux",
      cpuMillis: 2000,
      memoryMiB: 4096,
      storageGiB: 50,
      pvcName: "pvc-member",
      storageClassName: "local-path",
      status: "running",
      desiredState: "running",
      ready: true,
      managedServices: [],
      createdAt: "2026-08-16T01:00:00Z",
      updatedAt: "2026-08-16T01:00:00Z",
      generation: 1,
      idleTimeoutMinutes: 60,
      lastActivityAt: "2026-08-16T01:00:00Z",
      backupStatus: "ready",
      legacyMigrationStatus: "not_applicable",
    },
  ]);
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter
        initialEntries={[
          "/w/platform-engineering/observability?scope=machines",
        ]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/observability"
            element={<ObservabilityRunsPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findByText("本地 Agent 修复")).toBeTruthy();
  expect(screen.getByText("1 个 Run")).toBeTruthy();
  expect(screen.getAllByText("30")[0]).toBeTruthy();
  expect(screen.getByText("失败")).toBeTruthy();
  if (activeEdition().capabilities.deepObservability) {
    expect(
      screen
        .getByRole("link", { name: "本地 Agent 修复" })
        .getAttribute("href"),
    ).toBe("/w/platform-engineering/observability/dev-run-1");
  } else {
    expect(screen.getByRole("button", { name: "本地 Agent 修复" })).toBeTruthy();
  }
});

it("把没有开发机 Run 的执行与 Token 标为暂无统计", async () => {
  vi.mocked(rpc.listObservabilityRuns).mockResolvedValueOnce([]);
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValueOnce([
    {
      id: "dev-1",
      ownerId: "member",
      name: "frontend-lab",
      size: "standard",
      imageTemplateId: "ubuntu",
      operatingSystem: "linux",
      cpuMillis: 2000,
      memoryMiB: 4096,
      storageGiB: 50,
      pvcName: "pvc-member",
      storageClassName: "local-path",
      status: "running",
      desiredState: "running",
      ready: true,
      managedServices: [],
      createdAt: "2026-08-16T01:00:00Z",
      updatedAt: "2026-08-16T01:00:00Z",
      generation: 1,
      idleTimeoutMinutes: 60,
      lastActivityAt: "2026-08-16T01:00:00Z",
      backupStatus: "ready",
      legacyMigrationStatus: "not_applicable",
    },
  ]);
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter
        initialEntries={[
          "/w/platform-engineering/observability?scope=machines",
        ]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/observability"
            element={<ObservabilityRunsPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findAllByText("暂无统计")).toHaveLength(2);
  expect(screen.getByText(/没有可关联的原生 Turn Run/)).toBeTruthy();
});

it("开发机 Run 详情回到已有 Agent 会话而非 Task 路由", async () => {
  vi.mocked(rpc.getObservabilityRun).mockResolvedValueOnce({
    run: {
      runId: "dev-run-1",
      workspaceId: "platform-engineering",
      taskId: "turn-1",
      title: "本地 Agent 修复",
      workloadKind: "development_machine",
      workloadId: "conversation-dev-1",
      status: "completed",
      availability: "available",
      startedAt: "2026-08-16T02:00:00Z",
      detailExpiresAt: "2026-08-23T02:00:00Z",
      indexExpiresAt: "2026-11-14T02:00:00Z",
      durationMillis: 1200,
      turns: 2,
      toolCalls: 3,
      inputTokens: 10,
      outputTokens: 20,
      estimatedCostUsd: 0.01,
    },
    report: {
      overview: {
        taskId: "turn-1",
        traceId: "trace-1",
        availability: "available",
        status: "completed",
        flowId: "development-machine",
        flowVersion: "1",
        startedAt: "2026-08-16T02:00:00Z",
        durationMs: 1200,
        completedStages: 1,
        failedStages: 0,
        attempts: 1,
        agentTurns: 2,
        llmCalls: 1,
        toolCalls: 3,
        toolErrors: 0,
        tokens: {
          input: 10,
          output: 20,
          reasoning: 0,
          cacheRead: 0,
          cacheWrite: 0,
        },
        cost: { available: false, calls: 1 },
        worknodes: [],
        warnings: [],
      },
      trace: {
        taskId: "turn-1",
        traceId: "trace-1",
        availability: "available",
        warnings: [],
        spans: [],
      },
      metrics: {
        taskId: "turn-1",
        traceId: "trace-1",
        availability: "available",
        warnings: [],
        series: [],
      },
      content: {
        taskId: "turn-1",
        traceId: "trace-1",
        availability: "available",
        warnings: [],
        items: [],
      },
    },
  });
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter
        initialEntries={["/w/platform-engineering/observability/dev-run-1"]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/observability/:runId"
            element={<ObservabilityRunPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(
    await screen
      .findByRole("link", { name: /打开云电脑 Agent 会话/ })
      .then((link) => link.getAttribute("href")),
  ).toBe(
    "/w/platform-engineering/chat?mode=agent&conversation=conversation-dev-1",
  );
  expect(screen.queryByRole("link", { name: /查看执行证据/ })).toBeNull();
});

it("redirects the old Task observability deep link to runId", async () => {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter
        initialEntries={[
          "/w/platform-engineering/tasks/task-deleted/observability",
        ]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/tasks/:taskId/observability"
            element={<LegacyTaskObservabilityRedirect />}
          />
          <Route
            path="/w/:workspaceId/observability/:runId"
            element={<div>Run detail route</div>}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findByText("Run detail route")).toBeTruthy();
});

it("does not call a populated Trace uncollected and explains the token total", async () => {
  const user = userEvent.setup();
  vi.mocked(rpc.getObservabilityRun).mockResolvedValue({
    run: {
      runId: "run-1",
      workspaceId: "platform-engineering",
      taskId: "task-1",
      title: "Observed run",
      workloadKind: "workflow",
      status: "completed",
      availability: "partial",
      startedAt: "2026-08-16T02:00:00Z",
      detailExpiresAt: "2026-08-23T02:00:00Z",
      indexExpiresAt: "2026-11-14T02:00:00Z",
      durationMillis: 1200,
      turns: 2,
      toolCalls: 3,
      inputTokens: 120,
      outputTokens: 30,
      estimatedCostUsd: 0.01,
    },
    report: {
      overview: {
        taskId: "task-1",
        traceId: "trace-1",
        availability: "partial",
        status: "completed",
        flowId: "feature-delivery",
        flowVersion: "1.4.2",
        startedAt: "2026-08-16T02:00:00Z",
        endedAt: "2026-08-16T02:00:01Z",
        durationMs: 1200,
        completedStages: 1,
        failedStages: 0,
        attempts: 1,
        agentTurns: 2,
        llmCalls: 1,
        toolCalls: 3,
        toolErrors: 0,
        tokens: {
          input: 120,
          output: 30,
          reasoning: 10,
          cacheRead: 5,
          cacheWrite: 0,
          unclassified: 0,
        },
        cost: {
          available: true,
          currency: "USD",
          estimatedUsd: 0.01,
          calls: 1,
        },
        worknodes: [],
        warnings: ["当前数据来自 Task Runtime"],
      },
      trace: {
        taskId: "task-1",
        traceId: "trace-1",
        availability: "partial",
        warnings: ["当前数据来自 Task Runtime"],
        spans: [
          {
            id: "root",
            name: "task.run",
            status: "ok",
            startedAt: "2026-08-16T02:00:00Z",
            endedAt: "2026-08-16T02:00:01Z",
            durationMs: 1200,
            attributes: {},
            tokens: {
              input: 0,
              output: 0,
              reasoning: 0,
              cacheRead: 0,
              cacheWrite: 0,
            },
            cost: { available: false, source: "unknown" },
          },
        ],
      },
      metrics: {
        taskId: "task-1",
        traceId: "trace-1",
        availability: "partial",
        series: [],
        warnings: [],
      },
      content: {
        taskId: "task-1",
        runId: "run-1",
        traceId: "trace-1",
        availability: "partial",
        items: [],
        warnings: [],
      },
    },
  });
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter
        initialEntries={["/w/platform-engineering/observability/run-1"]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/observability/:runId"
            element={<ObservabilityRunPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(
    await screen.findByText("Trace 已加载，部分数据可能不完整"),
  ).toBeTruthy();
  expect(screen.queryByText("Trace 明细尚未采集")).toBeNull();
  expect(screen.getByText("155")).toBeTruthy();
  expect(screen.queryByText(/Input（未缓存） 120/)).toBeNull();
  await user.click(screen.getByRole("button", { name: "Token 构成" }));
  expect(
    screen.getByText(
      "Input（未缓存） 120 · Output 30（Visible 20 + Reasoning 10，Reasoning 已含在 Output） · Cache read 5 · Cache write 0 · Unclassified 0",
    ),
  ).toBeTruthy();
});

it("does not show a degraded Trace banner for an available populated Run", async () => {
  vi.mocked(rpc.getObservabilityRun).mockResolvedValue({
    run: {
      runId: "run-1",
      workspaceId: "platform-engineering",
      taskId: "task-1",
      title: "Available run",
      workloadKind: "workflow",
      status: "completed",
      availability: "available",
      startedAt: "2026-08-16T02:00:00Z",
      detailExpiresAt: "2026-08-23T02:00:00Z",
      indexExpiresAt: "2026-11-14T02:00:00Z",
      durationMillis: 1200,
      turns: 1,
      toolCalls: 1,
      inputTokens: 10,
      outputTokens: 5,
      estimatedCostUsd: 0,
    },
    report: {
      overview: {
        taskId: "task-1",
        traceId: "trace-1",
        availability: "available",
        status: "completed",
        flowId: "feature-delivery",
        flowVersion: "1.4.2",
        startedAt: "2026-08-16T02:00:00Z",
        endedAt: "2026-08-16T02:00:01Z",
        durationMs: 1200,
        completedStages: 1,
        failedStages: 0,
        attempts: 1,
        agentTurns: 1,
        llmCalls: 1,
        toolCalls: 1,
        toolErrors: 0,
        tokens: {
          input: 10,
          output: 5,
          reasoning: 0,
          cacheRead: 0,
          cacheWrite: 0,
          unclassified: 0,
        },
        cost: { available: false, currency: "USD", estimatedUsd: 0, calls: 1 },
        worknodes: [],
        warnings: ["数据来自 greptimedb 持久化 OpenTelemetry Trace"],
      },
      trace: {
        taskId: "task-1",
        traceId: "trace-1",
        availability: "available",
        warnings: ["数据来自 greptimedb 持久化 OpenTelemetry Trace"],
        spans: [
          {
            id: "root",
            name: "task.run",
            status: "ok",
            startedAt: "2026-08-16T02:00:00Z",
            endedAt: "2026-08-16T02:00:01Z",
            durationMs: 1200,
            attributes: {},
            tokens: {
              input: 0,
              output: 0,
              reasoning: 0,
              cacheRead: 0,
              cacheWrite: 0,
            },
            cost: { available: false, source: "unknown" },
          },
        ],
      },
      metrics: {
        taskId: "task-1",
        traceId: "trace-1",
        availability: "available",
        series: [],
        warnings: [],
      },
      content: {
        taskId: "task-1",
        runId: "run-1",
        traceId: "trace-1",
        availability: "available",
        items: [],
        warnings: [],
      },
    },
  });
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter
        initialEntries={["/w/platform-engineering/observability/run-1"]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/observability/:runId"
            element={<ObservabilityRunPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findByText("Available run")).toBeTruthy();
  expect(
    screen.getByRole("link", { name: "返回 任务" }).getAttribute("href"),
  ).toBe("/w/platform-engineering/observability?scope=workflow");
  expect(
    screen.getByRole("link", { name: /查看执行证据/ }).getAttribute("href"),
  ).toBe(
    "/w/platform-engineering/tasks/task-1/observability?fromRun=run-1&scope=workflow",
  );
  expect(screen.getByText("执行证据完整")).toBeTruthy();
  expect(screen.queryByText("Trace 已加载，部分数据可能不完整")).toBeNull();
  expect(screen.queryByText("Trace 明细尚未采集")).toBeNull();
});

it("requires confirmation before clearing workflow conversation content", async () => {
  const user = userEvent.setup();
  vi.mocked(rpc.getObservabilityRun).mockResolvedValue({
    run: {
      runId: "run-1",
      workspaceId: "platform-engineering",
      taskId: "task-1",
      title: "Purgeable workflow",
      workloadKind: "workflow",
      status: "completed",
      availability: "available",
      startedAt: "2026-08-16T02:00:00Z",
      detailExpiresAt: "2026-08-23T02:00:00Z",
      indexExpiresAt: "2026-11-14T02:00:00Z",
      durationMillis: 1200,
      turns: 1,
      toolCalls: 1,
      inputTokens: 1,
      outputTokens: 1,
      estimatedCostUsd: 0,
    },
    report: {} as never,
  });
  vi.mocked(rpc.purgeObservabilityRun).mockResolvedValue(undefined);
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <MemoryRouter
        initialEntries={["/w/platform-engineering/observability/run-1"]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/observability/:runId"
            element={<ObservabilityRunPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await screen.findByText("Purgeable workflow");
  await user.click(screen.getByRole("button", { name: "清除会话内容" }));
  expect(screen.getByRole("dialog")).toBeTruthy();
  expect(
    screen
      .getByRole("dialog")
      .textContent?.includes("立即清除 Prompt 与 Response 内容"),
  ).toBe(true);
  expect(rpc.purgeObservabilityRun).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "确认清除内容" }));
  expect(rpc.purgeObservabilityRun).toHaveBeenCalledWith(
    "platform-engineering",
    "run-1",
  );
});

it("把时间、范围、模型、状态和分页发送到 Runs 查询", async () => {
  const item = (await rpc.listObservabilityRuns("platform-engineering"))[0];
  vi.mocked(observabilityApi.listWorkspaceObservabilityRuns).mockResolvedValue({ items: [item], total: 101, page: 2, size: 50 });
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/observability?scope=runs&workload=workflow&model=gpt-x&status=failed&page=2"]}><Routes><Route path="/w/:workspaceId/observability" element={<ObservabilityRunsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  expect(await screen.findByText("第 2 / 3 页 · 共 101 条")).toBeTruthy();
  expect(observabilityApi.listWorkspaceObservabilityRuns).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "platform-engineering", scope: "workflow", modelId: "gpt-x", status: "failed", page: 2, size: 50, from: expect.any(String), to: expect.any(String) }));
  await user.click(screen.getByRole("button", { name: "下一页" }));
  await vi.waitFor(() => expect(observabilityApi.listWorkspaceObservabilityRuns).toHaveBeenLastCalledWith(expect.objectContaining({ page: 3 })));
});

// 已退役的助手工作负载留下的历史 Run：服务端仍可能返回原始 workloadKind。
const retiredKindRun = {
  runId: "run-cowork",
  workspaceId: "platform-engineering",
  taskId: "agent-turn-1",
  ownerUserId: "service-user-1",
  title: "群里的问题",
  workloadKind: "agent_cowork",
  workloadId: "chat-1",
  status: "completed",
  availability: "degraded" as const,
  startedAt: "2026-09-13T02:00:00Z",
  detailExpiresAt: "2026-09-20T02:00:00Z",
  indexExpiresAt: "2026-12-12T02:00:00Z",
  durationMillis: 900,
  turns: 1,
  toolCalls: 1,
  usageKnown: true,
  inputTokens: 11,
  outputTokens: 4,
  estimatedCostUsd: 0.004,
};

it("历史 Run 的已退役类型原样显示，不归到任务名下", async () => {
  vi.mocked(rpc.listObservabilityRuns).mockResolvedValue([retiredKindRun]);
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/observability?scope=runs&workload=agent_cowork"]}><Routes><Route path="/w/:workspaceId/observability" element={<ObservabilityRunsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  expect(await screen.findByText("群里的问题")).toBeTruthy();
  expect(screen.getByText("agent_cowork")).toBeTruthy();
  // 旧链接里的已退役类型不再传给 Run 索引，回到全部类型。
  expect(vi.mocked(observabilityApi.listWorkspaceObservabilityRuns).mock.calls[0][0].scope).toBe("all");
});

it("历史 Run 详情可以打开，并且不链接到已删除的助手页面", async () => {
  vi.mocked(rpc.getObservabilityRun).mockResolvedValue({ run: retiredKindRun, report: undefined, error: undefined } as never);
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/observability/run-cowork"]}><Routes><Route path="/w/:workspaceId/observability/:runId" element={<ObservabilityRunPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  expect(await screen.findByText("观测运行 · agent_cowork")).toBeTruthy();
  expect(screen.queryAllByRole("link").some((link) => link.getAttribute("href")?.includes("/cowork/assistants"))).toBe(false);
});

// A Workspace whose Runs have all expired (or that never ran anything) still
// has to render the overview and the cost tab. The model/cost table used to
// map over the report field directly, so a server that answered `models: null`
// blanked the entire observability page.
it("在没有任何 Run 的 Workspace 上仍渲染总览与成本页", async () => {
  vi.mocked(observabilityApi.listWorkspaceObservabilityRuns).mockResolvedValue({ items: [], total: 0, page: 1, size: 5 });
  vi.mocked(observabilityApi.getWorkspaceObservability).mockResolvedValue({
    from: "2026-09-06T00:00:00Z",
    to: "2026-09-13T00:00:00Z",
    timezone: "UTC",
    bucket: "hour",
    summary: { runs: 0, completed: 0, failed: 0, canceled: 0, running: 0, knownUsageRuns: 0, unknownUsageRuns: 0, knownCostRuns: 0, unknownCostRuns: 0, inputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, reasoningTokens: 0, estimatedCostUsd: 0, durationMillis: 0 },
    buckets: [],
    models: null,
    indexEvidence: "postgresql_run_index",
    detailEvidence: "not_queried",
  } as never);
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/observability?scope=cost"]}><Routes><Route path="/w/:workspaceId/observability" element={<ObservabilityRunsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  expect(await screen.findByText("模型与成本")).toBeTruthy();
});

it("执行检索发送到服务端，摘要 Escape 关闭后返回触发按钮", async () => {
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}><MemoryRouter initialEntries={["/w/platform-engineering/observability?scope=runs&search=retry&page=2"]}><Routes><Route path="/w/:workspaceId/observability" element={<ObservabilityRunsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  await screen.findByText("Deleted task run");
  expect(observabilityApi.listWorkspaceObservabilityRuns).toHaveBeenCalledWith(expect.objectContaining({search:"retry",page:2}));
  await user.clear(screen.getByRole("textbox",{name:"搜索执行"}));
  await vi.waitFor(() => expect(observabilityApi.listWorkspaceObservabilityRuns).toHaveBeenLastCalledWith(expect.objectContaining({search:undefined,page:1})));
  const button=await screen.findByRole("button",{name:"摘要"});
  await user.click(button);
  const summary=screen.getByRole("region",{name:"执行摘要"});
  summary.focus(); await user.keyboard("{Escape}");
  expect(screen.queryByRole("region",{name:"执行摘要"})).toBeNull();
  expect(document.activeElement).toBe(button);
});

function FilterLocation() { const location = useLocation(); return <span data-testid="filter-location">{location.search}</span>; }
it("applies simultaneous search and model drafts without overwriting either URL field", async () => {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/platform-engineering/observability?scope=runs&page=2"]}><FilterLocation /><Routes><Route path="/w/:workspaceId/observability" element={<ObservabilityRunsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  await screen.findByText("Deleted task run");
  vi.useFakeTimers();
  try {
    fireEvent.change(screen.getByRole("textbox", { name: "搜索执行" }), { target: { value: "retry" } });
    fireEvent.change(screen.getByRole("textbox", { name: "模型筛选" }), { target: { value: "model-a" } });
    act(() => { vi.advanceTimersByTime(300); });
    const query = new URLSearchParams(screen.getByTestId("filter-location").textContent!);
    expect(query.get("search")).toBe("retry");
    expect(query.get("model")).toBe("model-a");
    expect(query.has("page")).toBe(false);
  } finally {
    vi.useRealTimers();
  }
});

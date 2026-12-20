// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import * as projectAPI from "../api/chat-projects";
import type { ChatProjectThread, ThreadDispatchOperation } from "../api/chat-projects";
import * as workbenchAPI from "../api/project-workbench";
import type { ProjectWorkItem, WorkbenchSnapshot } from "../api/project-workbench";
import * as httpAPI from "../lib/http-api";
import { generativePartLoader } from "./assistant-ui/generative-ui/part-loader";
import { ProjectMainA2uiCard } from "./project-main-a2ui-card";

vi.mock("../api/chat-projects", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/chat-projects")>()),
  listChatProjectDispatches: vi.fn(),
  decideChatProjectDispatch: vi.fn(),
  cancelChatProjectDispatch: vi.fn(),
  captureChatProjectDelivery: vi.fn(),
  getChatProjectThread: vi.fn(),
  reviewChatProjectThread: vi.fn(),
}));

vi.mock("../api/project-workbench", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/project-workbench")>()),
  getProjectWorkbenchSnapshot: vi.fn(),
  getProjectWorkbenchEvents: vi.fn(),
}));

vi.mock("../lib/http-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/http-api")>()),
  listChatQuestions: vi.fn(),
  respondChatQuestion: vi.fn(),
  deliverChatQuestion: vi.fn(),
}));

const project = {
  id: "proj-1",
  userId: "user-1",
  workspaceId: "ws-1",
  name: "fusion-gateway",
  rootPath: "/projects/proj-1",
  instructions: "",
  revision: 1,
  archived: false,
  createdAt: "",
  updatedAt: "",
};

function makeThread(id: string, title: string, extra: Partial<ChatProjectThread> = {}): ChatProjectThread {
  return {
    id,
    workspaceId: "ws-1",
    projectId: "proj-1",
    parentConversationId: "main-1",
    name: id,
    title,
    objective: `${title} 目标`,
    kind: "execution",
    state: "active",
    context: { project, memories: [] },
    repositories: [{ path: "gw", name: "fusion-gateway", worktreePath: "/wt/gw" }],
    revision: 2,
    activeTurnCount: 0,
    createdAt: "2026-10-20T00:00:00Z",
    updatedAt: "2026-10-20T00:00:00Z",
    ...extra,
  };
}

function makeSnapshot(threads: ChatProjectThread[], workItems: ProjectWorkItem[] = []): WorkbenchSnapshot {
  const zero = { milliseconds: 0, openSince: [], unknownIntervals: 0, status: "known" };
  const cost = { currency: "USD", status: "unknown" as const, knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" };
  return {
    schemaVersion: 1,
    scope: { key: "ws-1:proj-1:main-1", workspaceId: "ws-1", projectId: "proj-1", parentConversationId: "main-1", runtimeGeneration: 1 },
    watermark: 0,
    sourceCursor: 0,
    observedAt: "2026-10-20T00:00:00Z",
    stale: false,
    threads,
    workItems,
    capacity: { known: false, limit: 0, live: 0, busy: 0, starting: 0, waiting: 0, available: 0, projectBusy: 0, projectQueued: 0, source: "unknown", observedAt: "2026-10-20T00:00:00Z" },
    analytics: {
      from: null,
      to: null,
      observedAt: "2026-10-20T00:00:00Z",
      cost,
      acceptedCost: cost,
      tokens: { inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, status: "unknown" },
      cycle: { queued: zero, executing: zero, blocked: zero, awaitingReview: zero },
      threads: [],
    },
  };
}

function makeDispatch(threadId = "th-ap"): ThreadDispatchOperation {
  return {
    id: "op-ap",
    workspaceId: "ws-1",
    projectId: "proj-1",
    parentConversationId: "main-1",
    threadId,
    workItemId: "wi-ap",
    operationRevision: 2,
    revision: 5,
    requestSha256: "b".repeat(64),
    phase: "awaiting_approval",
    title: "新增连接池监控",
    objective: "增加指标暴露",
    runtimeId: "codex",
  };
}

function mountCard(lastUserMessageId = "user-msg-1") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const onOpenThread = vi.fn();
  const onOpenOverview = vi.fn();
  const onPlanFollowUp = vi.fn();
  const view = render(
    <QueryClientProvider client={client}>
      <ProjectMainA2uiCard
        workspaceId="ws-1"
        projectId="proj-1"
        mainConversationId="main-1"
        environment={{ kind: "cloud" }}
        lastUserMessageId={lastUserMessageId}
        onOpenThread={onOpenThread}
        onOpenOverview={onOpenOverview}
        onPlanFollowUp={onPlanFollowUp}
      />
    </QueryClientProvider>,
  );
  return { client, onOpenThread, onOpenOverview, onPlanFollowUp, ...view };
}

beforeAll(async () => {
  await Promise.all([generativePartLoader.load(), import("./assistant-ui/a2ui")]);
}, 30_000);

beforeEach(() => {
  vi.mocked(workbenchAPI.getProjectWorkbenchSnapshot).mockResolvedValue(makeSnapshot([]));
  vi.mocked(workbenchAPI.getProjectWorkbenchEvents).mockResolvedValue({
    schemaVersion: 1,
    scope: makeSnapshot([]).scope,
    events: [],
    nextCursor: 0,
    watermark: 0,
    resetRequired: false,
  });
  vi.mocked(projectAPI.listChatProjectDispatches).mockResolvedValue([]);
  vi.mocked(httpAPI.listChatQuestions).mockResolvedValue([]);
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe("ProjectMainA2uiCard", () => {
  it("工作台重置与换代不把旧问题误判为已处理，也不沿用旧派发", async () => {
    const client = new QueryClient();
    const renderCard = (snapshot?: WorkbenchSnapshot, unauthorized = false) => (
      <QueryClientProvider client={client}>
        <ProjectMainA2uiCard workspaceId="ws-1" projectId="proj-1" mainConversationId="main-1" environment={{ kind: "cloud" }}
          workbench={{ snapshot, unauthorized, stale: false, loading: !snapshot, refresh: vi.fn() }}
          onOpenThread={vi.fn()} onOpenOverview={vi.fn()} onPlanFollowUp={vi.fn()} />
      </QueryClientProvider>
    );
    const question = makeThread("th-q", "原问题", { overview: { executionState: "waiting_input", blocker: { owner: "user", reason: "原问题需要确认" } } });
    const first = makeSnapshot([question]);
    const { container, rerender } = render(renderCard(first));
    await screen.findByText("原问题需要确认");
    const empty = () => {
      expect(container.querySelector('[data-slot="project-main-a2ui-card"]')).toBeNull();
      expect(container.querySelector('[data-slot="project-main-a2ui-settled"]')).toBeNull();
    };
    const next = makeSnapshot([]);
    next.scope = { ...first.scope, key: "next-generation", runtimeGeneration: 2 };
    rerender(renderCard(next));
    empty();
    rerender(renderCard(first));
    await screen.findByText("原问题需要确认");
    rerender(renderCard());
    empty();
    rerender(renderCard(first, true));
    empty();
    vi.mocked(projectAPI.listChatProjectDispatches).mockResolvedValueOnce([makeDispatch("")]);
    rerender(renderCard(next));
    await screen.findByText("新增连接池监控");
    rerender(renderCard());
    empty();
    vi.mocked(projectAPI.listChatProjectDispatches).mockImplementationOnce(() => new Promise(() => {}));
    rerender(renderCard(next));
    empty();
  });

  it("无待处理项时不渲染任何主会话 A2UI 卡片", async () => {
    const { container } = mountCard();
    await waitFor(() => expect(workbenchAPI.getProjectWorkbenchSnapshot).toHaveBeenCalled());
    expect(container.querySelector('[data-slot="project-main-a2ui-card"]')).toBeNull();
    expect(container.querySelector('[data-slot="project-main-a2ui-settled"]')).toBeNull();
  });

  it("聚合四类待办为单卡，支持队列点击、步进与同类型表单隔离，并完成审批/提问/验收及收口", async () => {
    const user = userEvent.setup();
    const delivery = {
      id: "del-1",
      digest: "sha-del-1",
      threadId: "th-rev",
      turnId: "turn-1",
      executionStatus: "succeeded" as const,
      executionGeneration: 1,
      requirementsRevision: 1,
      verification: [{ name: "pnpm test", status: "passed" as const }],
      createdAt: "2026-10-20T00:00:00Z",
    };
    const delivery2 = { ...delivery, id: "del-2", digest: "sha-del-2", threadId: "th-rev-2" };
    const threads: ChatProjectThread[] = [
      makeThread("th-fail", "验证 Redis 锁", { overview: { executionState: "failed", blocker: { owner: "user", reason: "连接 Redis 失败", nextAction: "检查测试环境配置" } } }),
      makeThread("th-ap", "新增连接池监控"),
      makeThread("th-q", "网关限流方案"),
      makeThread("th-rev", "流式转换单测", { workItemId: "wi-1", reviewStatus: "pending", overview: { boardColumn: "review", reviewState: "pending", latestDelivery: delivery } }),
      makeThread("th-rev-2", "指标导出单测", { reviewStatus: "pending", overview: { boardColumn: "review", reviewState: "pending", latestDelivery: delivery2 } }),
      makeThread("th-down", "同步客户端类型", { workItemId: "wi-2", overview: { executionState: "queued" } }),
    ];
    // 修改 th-q 为等待输入状态
    threads[2] = makeThread("th-q", "网关限流方案", { overview: { executionState: "waiting_input" } });

    const workItems: ProjectWorkItem[] = [
      { id: "wi-1", operationId: "op-r", operationRevision: 1, requirementsRevision: 1, threadId: "th-rev", title: "upstream", phase: "settled", priority: 10, dependencies: [], createdAt: "", updatedAt: "" },
      { id: "wi-2", operationId: "op-d", operationRevision: 1, requirementsRevision: 1, threadId: "th-down", title: "downstream", phase: "planned", priority: 5, dependencies: [{ workItemId: "wi-1", operationRevision: 1, requirementsRevision: 1, condition: "accepted", downstreamWorkItemId: "wi-2", state: "waiting", threadId: "th-rev" }], createdAt: "", updatedAt: "" },
    ];
    let currentThreads = [...threads];
    let currentDispatches: ThreadDispatchOperation[] = [makeDispatch("th-ap")];

    vi.mocked(workbenchAPI.getProjectWorkbenchSnapshot).mockImplementation(async () => makeSnapshot(currentThreads, workItems));
    vi.mocked(projectAPI.listChatProjectDispatches).mockImplementation(async () => currentDispatches);
    vi.mocked(httpAPI.listChatQuestions).mockResolvedValue([
      {
        id: "q-1",
        workspaceId: "ws-1",
        conversationId: "th-q",
        userId: "user-1",
        turnId: "t-1",
        message: "请选择限流策略",
        schema: { type: "object", required: ["strategy"], properties: { strategy: { type: "string", enum: ["固定窗口", "令牌桶"] } } },
        state: "pending",
        waitState: "waiting",
        deliveryState: "pending",
        revision: 4,
        createdAt: "",
        expiresAt: "",
      },
    ]);
    vi.mocked(httpAPI.respondChatQuestion).mockResolvedValue(undefined);
    vi.mocked(projectAPI.decideChatProjectDispatch).mockResolvedValue({ ...makeDispatch("th-ap"), phase: "accepted" });
    vi.mocked(projectAPI.reviewChatProjectThread).mockImplementation(async (input) => {
      if (input.conversationId === "th-rev") {
        currentDispatches = [{ ...makeDispatch("th-ap"), phase: "accepted" }];
        currentThreads = currentThreads.map((item) => {
          if (item.id === "th-fail" || item.id === "th-ap" || item.id === "th-q") return makeThread(item.id, item.title, { overview: { executionState: "running" } });
          if (item.id === "th-rev") return makeThread("th-rev", "流式转换单测", { workItemId: "wi-1", reviewStatus: "accepted", reviewNote: input.note, overview: { boardColumn: "done", reviewState: "accepted" } });
          return item;
        });
      } else if (input.conversationId === "th-rev-2") {
        currentThreads = currentThreads.map((item) =>
          item.id === "th-rev-2" ? makeThread("th-rev-2", "指标导出单测", { reviewStatus: "accepted", reviewNote: input.note, overview: { boardColumn: "done", reviewState: "accepted" } }) : item,
        );
      }
      return currentThreads.find((item) => item.id === input.conversationId) ?? threads[3];
    });

    const { container, onOpenThread, onOpenOverview, onPlanFollowUp } = mountCard();

    await screen.findByText("待你处理 · 剩余 5 项");
    expect(container.querySelectorAll('[data-slot="project-main-a2ui-card"]')).toHaveLength(1);
    expect(container.querySelectorAll("[data-a2ui-queue-row]")).toHaveLength(5);

    // 默认选中 failed 项，头部显示「待办」徽章且不泄露内部 sourceRef 定位串
    expect(screen.getByText("待办")).toBeTruthy();
    expect(screen.queryByText("A2UI")).toBeNull();
    expect(await screen.findByText("连接 Redis 失败")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "打开排查" }));
    expect(onOpenThread).toHaveBeenCalledWith("th-fail");

    // 步进下一项到 approval（复用 DispatchCard，校验 frozen revision + sha256）
    await user.click(screen.getByRole("button", { name: "下一项待办" }));
    expect(await screen.findByText("bb".repeat(32))).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "批准派发" }));
    await waitFor(() => expect(projectAPI.decideChatProjectDispatch).toHaveBeenCalledWith(expect.objectContaining({
      expectedRevision: 5,
      operationRevision: 2,
      requestSha256: "b".repeat(64),
      decision: "approve",
    }), { kind: "cloud" }));

    // 切换到 question 队列项并提交结构化回答
    await user.click(container.querySelector('[data-a2ui-queue-row="question:th-q"]')!);
    await waitFor(() => expect(container.querySelector('[data-slot="a2ui-question-surface"]')).toBeTruthy());
    await user.click(await screen.findByRole("radio", { name: "令牌桶" }));
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    await waitFor(() => expect(httpAPI.respondChatQuestion).toHaveBeenCalledWith(expect.objectContaining({
      questionId: "q-1",
      expectedRevision: 4,
      action: "accept",
      answers: { strategy: "令牌桶" },
    })));

    // 切换到 review 1：空备注可接受、要求返工需填备注，输入备注后切换到 review 2 确认不串行复用
    await user.click(container.querySelector('[data-a2ui-queue-row="review:th-rev"]')!);
    expect(await screen.findByText("pnpm test")).toBeTruthy();
    expect(screen.getByText(/同步客户端类型/)).toBeTruthy();
    const note1 = screen.getByRole("textbox", { name: "验收备注" }) as HTMLInputElement;
    expect((screen.getByRole("button", { name: "接受此交付" }) as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByRole("button", { name: "要求返工" }) as HTMLButtonElement).disabled).toBe(true);
    await user.type(note1, "单测全绿");
    expect((screen.getByRole("button", { name: "要求返工" }) as HTMLButtonElement).disabled).toBe(false);

    await user.click(container.querySelector('[data-a2ui-queue-row="review:th-rev-2"]')!);
    const note2 = screen.getByRole("textbox", { name: "验收备注" }) as HTMLInputElement;
    expect(note2.value).toBe("");

    await user.click(container.querySelector('[data-a2ui-queue-row="review:th-rev"]')!);
    const reopenedNote1 = screen.getByRole("textbox", { name: "验收备注" }) as HTMLInputElement;
    await user.type(reopenedNote1, "通过验收");
    await user.click(screen.getByRole("button", { name: "查看 Diff" }));
    expect(onOpenOverview).toHaveBeenCalledWith("th-rev", "diff");
    await user.click(screen.getByRole("button", { name: "接受此交付" }));
    await waitFor(() => expect(projectAPI.reviewChatProjectThread).toHaveBeenCalledWith(expect.objectContaining({
      conversationId: "th-rev",
      deliveryId: "del-1",
      deliveryDigest: "sha-del-1",
      status: "accepted",
      note: "通过验收",
    }), { kind: "cloud" }));

    // 自动切入最后一项待办 th-rev-2，填写备注并验收通过后整卡收口为绿色回执卡
    await screen.findByText("待你处理 · 剩余 1 项");
    const finalNote = await screen.findByRole("textbox", { name: "验收备注" });
    await waitFor(() => expect((finalNote as HTMLInputElement).value).toBe(""));
    await user.type(finalNote, "一致通过");
    await user.click(screen.getByRole("button", { name: "接受此交付" }));

    const settled = await screen.findByText("本轮 5 项待办已全部处理");
    expect(settled.closest('[data-slot="project-main-a2ui-settled"]')).toBeTruthy();
    expect(screen.getByText("已自动解锁下游：")).toBeTruthy();
    expect(screen.getByRole("button", { name: "同步客户端类型" })).toBeTruthy();

    await user.click(screen.getByRole("button", { name: /展开处理记录/ }));
    expect(within(container.querySelector('[data-slot="project-main-a2ui-settled"]') as HTMLElement).getByText("网关限流方案")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "基于验收交付继续安排" }));
    expect(onPlanFollowUp).toHaveBeenCalledWith(expect.objectContaining({ id: "th-rev-2", title: "指标导出单测" }));
  });

  it("验收面板支持免填备注一键通过、自动补采缺失快照并按实际仓库变更显隐验证项和 Diff", async () => {
    const user = userEvent.setup();
    const initialDelivery = {
      id: "del-cap-1",
      digest: "sha-before",
      threadId: "th-cap",
      turnId: "turn-1",
      summary: "已完成配置与脚本交付，等待核验。",
      hasRepositoryChanges: true,
      missingEvidence: ["repository_snapshot"],
      executionStatus: "succeeded" as const,
      executionGeneration: 1,
      requirementsRevision: 1,
      verification: [
        { name: "tests", status: "not_run" as const },
        { name: "lint", status: "passed" as const },
      ],
      createdAt: "2026-10-20T00:00:00Z",
    };
    const capturedDelivery = {
      ...initialDelivery,
      id: "del-cap-2",
      digest: "sha-after",
      missingEvidence: [],
    };
    // 无仓库绑定时隐藏 tests: not_run 与查看 Diff，并仍可一键通过（自动补采快照）
    const threadNoRepo = makeThread("th-cap", "补充仓库快照交付", {
      repositories: [],
      revision: 3,
      reviewStatus: "pending",
      overview: {
        boardColumn: "review",
        reviewState: "pending",
        requirementsRevision: 2,
        executionGeneration: 4,
        progress: { summary: "交付已形成，等待核验", sourceRef: "delivery/1", kind: "delivery", occurredAt: "2026-10-20T00:00:00Z" },
        latestDelivery: initialDelivery,
      },
    });
    const refreshedThread = makeThread("th-cap", "补充仓库快照交付", {
      repositories: [],
      revision: 4,
      reviewStatus: "pending",
      overview: {
        boardColumn: "review",
        reviewState: "pending",
        requirementsRevision: 2,
        executionGeneration: 4,
        latestDelivery: capturedDelivery,
      },
    });
    let currentThreads = [threadNoRepo];
    vi.mocked(workbenchAPI.getProjectWorkbenchSnapshot).mockImplementation(async () => makeSnapshot(currentThreads));
    vi.mocked(projectAPI.captureChatProjectDelivery).mockResolvedValue(capturedDelivery);
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(refreshedThread);
    vi.mocked(projectAPI.reviewChatProjectThread).mockImplementation(async (input) => {
      currentThreads = [makeThread("th-cap", "补充仓库快照交付", { reviewStatus: "accepted", reviewNote: input.note, overview: { boardColumn: "done", reviewState: "accepted" } })];
      return currentThreads[0];
    });

    const { onOpenThread } = mountCard();
    expect(await screen.findByText("已完成配置与脚本交付，等待核验。")).toBeTruthy();
    expect(screen.queryByText("交付已形成，等待核验")).toBeNull();
    expect(screen.queryByText("tests")).toBeNull();
    expect(screen.getByText("lint")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "查看 Diff" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "查看 Thread" }));
    expect(onOpenThread).toHaveBeenCalledWith("th-cap");

    expect((screen.getByRole("button", { name: "要求返工" }) as HTMLButtonElement).disabled).toBe(true);
    const acceptButton = screen.getByRole("button", { name: "接受此交付" }) as HTMLButtonElement;
    expect(acceptButton.disabled).toBe(false);
    await user.click(acceptButton);

    await waitFor(() => expect(projectAPI.captureChatProjectDelivery).toHaveBeenCalledWith(
      expect.objectContaining({ workspaceId: "ws-1", projectId: "proj-1", conversationId: "th-cap", deliveryId: "del-cap-1" }),
      { kind: "cloud" },
    ));
    await waitFor(() => expect(projectAPI.getChatProjectThread).toHaveBeenCalledWith("ws-1", "proj-1", "th-cap", { kind: "cloud" }));
    await waitFor(() => expect(projectAPI.reviewChatProjectThread).toHaveBeenCalledWith(
      expect.objectContaining({
        conversationId: "th-cap",
        expectedRevision: 4,
        deliveryId: "del-cap-2",
        deliveryDigest: "sha-after",
        status: "accepted",
        note: "",
      }),
      { kind: "cloud" },
    ));
    await screen.findByText("本轮 1 项待办已全部处理");
  });

  it("question 无结构化提问记录时降级提供查看 Thread 入口", async () => {
    const user = userEvent.setup();
    const threads = [
      makeThread("th-q", "缺少结构化提问的阻塞", {
        overview: { executionState: "waiting_input", blocker: { owner: "user", reason: "等待手动确认" } },
      }),
    ];
    vi.mocked(workbenchAPI.getProjectWorkbenchSnapshot).mockResolvedValue(makeSnapshot(threads));
    vi.mocked(httpAPI.listChatQuestions).mockResolvedValue([]);

    const { onOpenThread, onOpenOverview } = mountCard();
    await screen.findByText("等待手动确认");
    await user.click(screen.getByRole("button", { name: "查看 Thread" }));
    expect(onOpenThread).toHaveBeenCalledWith("th-q");
    await user.click(screen.getByRole("button", { name: "查看详情" }));
    expect(onOpenOverview).toHaveBeenCalledWith("th-q", "overview");
  });

  it("失败面板不向用户外露 progress.sourceRef 内部调试标识", async () => {
    const threads = [
      makeThread("th-fail-ref", "失败诊断展示", {
        overview: {
          executionState: "failed",
          progress: { summary: "等待检查", sourceRef: "turn:agent-turn-caeb746b/event:5", kind: "execution", occurredAt: "2026-10-20T00:00:00Z" },
          blocker: { owner: "user", reason: "执行结果需要核对", nextAction: "检查执行证据并安排后续处理" },
        },
      }),
    ];
    vi.mocked(workbenchAPI.getProjectWorkbenchSnapshot).mockResolvedValue(makeSnapshot(threads));

    mountCard();
    expect(await screen.findByText("执行结果需要核对")).toBeTruthy();
    expect(screen.getByText("检查执行证据并安排后续处理")).toBeTruthy();
    expect(screen.queryByText(/turn:agent-turn-caeb746b/)).toBeNull();
    expect(screen.getByText("SkyBot")).toBeTruthy();
    expect(screen.queryByText("助手")).toBeNull();
  });
});

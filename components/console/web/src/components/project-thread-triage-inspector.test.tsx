// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ChatProject, ChatProjectThread, ThreadDispatchOperation } from "../api/chat-projects";
import * as httpApi from "../lib/http-api";
import { ProjectThreadTriageInspector } from "./project-thread-triage-inspector";

vi.mock("../api/chat-projects", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/chat-projects")>()),
  listChatProjectDispatches: vi.fn(async () => []),
}));

vi.mock("../lib/http-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/http-api")>()),
  getChatConversation: vi.fn(),
}));

afterEach(cleanup);

const project: ChatProject = {
  id: "proj-1",
  userId: "user-1",
  workspaceId: "ws-1",
  name: "fusion-gateway",
  rootPath: "/projects/proj-1",
  archived: false,
  revision: 1,
  createdAt: "2026-10-01T00:00:00Z",
  updatedAt: "2026-10-01T00:00:00Z",
};

function makeThread(kind: "execution" | "discussion" = "execution"): ChatProjectThread {
  return {
    id: kind === "discussion" ? "th-disc" : "th-exec",
    workspaceId: "ws-1",
    projectId: "proj-1",
    parentConversationId: "main-1",
    name: "th-name",
    title: kind === "discussion" ? "架构讨论" : "流式转换单测",
    objective: "完成流式转换",
    acceptanceCriteria: ["支持 text_delta 增量解析"],
    kind,
    source: "agent",
    state: "active",
    context: { project, memories: [] },
    repositories: [{ path: "gw", name: "fusion-gateway", worktreePath: "/wt/gw" }],
    rootPath: "/wt/root",
    revision: 1,
    activeTurnCount: 0,
    createdAt: "2026-10-01T00:00:00Z",
    updatedAt: "2026-10-01T00:00:00Z",
  };
}

describe("ProjectThreadTriageInspector", () => {
  it("渲染三层头部、位置步进与4个B1子标签，讨论 Thread 隐藏变更 Diff", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const onStepPrev = vi.fn();
    const onStepNext = vi.fn();
    const onViewChange = vi.fn();
    const onOpenThread = vi.fn();
    const onClose = vi.fn();
    const execThread = makeThread("execution");
    const user = userEvent.setup();

    const { rerender } = render(
      <QueryClientProvider client={client}>
        <ProjectThreadTriageInspector
          thread={execThread}
          environment={{ kind: "cloud" }}
          view="overview"
          index={0}
          total={3}
          onStepPrev={onStepPrev}
          onStepNext={onStepNext}
          onViewChange={onViewChange}
          onOpenThread={onOpenThread}
          onActionSettled={vi.fn()}
          onClose={onClose}
        />
      </QueryClientProvider>,
    );

    expect(screen.getByText("1 / 3")).toBeTruthy();
    expect(screen.getByText("Agent 派发")).toBeTruthy();
    expect(screen.getByRole("button", { name: "上一条待巡检 Thread" }).hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("button", { name: "下一条待巡检 Thread" }));
    expect(onStepNext).toHaveBeenCalledOnce();

    expect(screen.getAllByRole("tab").map((el) => el.textContent)).toEqual(["概览与验收", "变更 Diff", "环境/Worktree", "对话预览"]);
    await user.click(screen.getByRole("tab", { name: "变更 Diff" }));
    expect(onViewChange).toHaveBeenCalledWith("diff");

    await user.click(screen.getByRole("button", { name: /在标签页打开对话/ }));
    expect(onOpenThread).toHaveBeenCalledWith(execThread, false);
    await user.click(screen.getByRole("button", { name: "全屏 IDE" }));
    expect(onOpenThread).toHaveBeenCalledWith(execThread, true);
    await user.click(screen.getByRole("button", { name: "收起右侧详情" }));
    expect(onClose).toHaveBeenCalledOnce();

    rerender(
      <QueryClientProvider client={client}>
        <ProjectThreadTriageInspector
          thread={makeThread("discussion")}
          environment={{ kind: "cloud" }}
          view="diff"
          index={2}
          total={3}
          onStepPrev={onStepPrev}
          onStepNext={onStepNext}
          onViewChange={onViewChange}
          onOpenThread={onOpenThread}
          onActionSettled={vi.fn()}
          onClose={onClose}
        />
      </QueryClientProvider>,
    );
    expect(screen.getAllByRole("tab").map((el) => el.textContent)).toEqual(["概览与验收", "环境/Worktree", "对话预览"]);
  });

  it("已受理派发不重复渲染标题与目标，待批准派发展示审批卡，对话预览保留 Slack 风格", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const execThread = makeThread("execution");
    const acceptedDispatch: ThreadDispatchOperation = {
      id: "op-accepted",
      workspaceId: "ws-1",
      projectId: "proj-1",
      parentConversationId: "main-1",
      workItemId: "wi-1",
      threadId: execThread.id,
      operationRevision: 1,
      revision: 3,
      requestSha256: "a".repeat(64),
      phase: "accepted",
      title: execThread.title,
      objective: execThread.objective,
      acceptanceCriteria: ["支持 text_delta 增量解析"],
    };

    const { rerender } = render(
      <QueryClientProvider client={client}>
        <ProjectThreadTriageInspector
          thread={execThread}
          dispatch={acceptedDispatch}
          environment={{ kind: "cloud" }}
          view="overview"
          index={0}
          total={1}
          onStepPrev={vi.fn()}
          onStepNext={vi.fn()}
          onViewChange={vi.fn()}
          onOpenThread={vi.fn()}
          onActionSettled={vi.fn()}
          onClose={vi.fn()}
        />
      </QueryClientProvider>,
    );

    expect(screen.getAllByText("完成流式转换")).toHaveLength(1);
    expect(screen.getAllByText("支持 text_delta 增量解析")).toHaveLength(1);
    expect(screen.queryByRole("region", { name: "待批准派发提案" })).toBeNull();

    const awaitingDispatch: ThreadDispatchOperation = { ...acceptedDispatch, phase: "awaiting_approval", context: "跨仓库审批说明" };
    rerender(
      <QueryClientProvider client={client}>
        <ProjectThreadTriageInspector
          thread={execThread}
          dispatch={awaitingDispatch}
          pendingApproval
          environment={{ kind: "cloud" }}
          view="overview"
          index={0}
          total={1}
          onStepPrev={vi.fn()}
          onStepNext={vi.fn()}
          onViewChange={vi.fn()}
          onOpenThread={vi.fn()}
          onActionSettled={vi.fn()}
          onClose={vi.fn()}
        />
      </QueryClientProvider>,
    );
    expect(screen.getByRole("region", { name: "待批准派发提案" })).toBeTruthy();
    expect(screen.getByText("跨仓库审批说明")).toBeTruthy();
    expect(screen.getByRole("button", { name: "批准派发" })).toBeTruthy();

    vi.mocked(httpApi.getChatConversation).mockResolvedValue({
      conversation: {
        id: execThread.id,
        userId: "user-1",
        workspaceId: "ws-1",
        projectId: "proj-1",
        threadId: execThread.id,
        parentConversationId: "main-1",
        type: "agent_session",
        runtimeId: "pi",
        title: execThread.title,
        createdAt: "2026-10-01T00:00:00Z",
        updatedAt: "2026-10-01T00:00:00Z",
      },
      messages: [
        { id: "m-user", conversationId: execThread.id, role: "user", text: "请补齐单测", createdAt: "2026-10-01T00:00:00Z" },
        { id: "m-agent", conversationId: execThread.id, role: "assistant", text: "已完成 24 个流式单测。", createdAt: "2026-10-01T00:01:00Z" },
      ],
      events: [],
    });

    rerender(
      <QueryClientProvider client={client}>
        <ProjectThreadTriageInspector
          thread={execThread}
          environment={{ kind: "cloud" }}
          view="chat"
          index={0}
          total={1}
          onStepPrev={vi.fn()}
          onStepNext={vi.fn()}
          onViewChange={vi.fn()}
          onOpenThread={vi.fn()}
          onActionSettled={vi.fn()}
          onClose={vi.fn()}
        />
      </QueryClientProvider>,
    );

    await screen.findByText("已完成 24 个流式单测。");
    const slackReply = document.querySelector('[data-chat-layout="slack"]');
    expect(slackReply).toBeTruthy();
    expect(slackReply?.querySelector('[data-slot="chat-reply-content"]')).toBeTruthy();
    expect(screen.getByRole("button", { name: "打开标签页继续对话" })).toBeTruthy();
  });
});

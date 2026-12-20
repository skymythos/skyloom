// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { AssistantExecutionReply } from "./assistant-execution-detail";
import { ChatExecutionWorkspace } from "./chat-execution-details";
import { ConsolePreferencesProvider } from "./console-preferences";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";

afterEach(() => { cleanup(); localStorage.clear(); });
const event = (turnId: string, toolName: string, cursor: number): ChatConversationEvent => ({ cursor, sequence: cursor, turnId, type: "tool.activity", occurredAt: "2026-09-13T00:00:00Z", data: { callId: `call-${cursor}`, toolName, status: "completed", arguments: "SECRET_ARGUMENT", exception: "PRIVATE_EXCEPTION" } });

it("仅展示当前回复的安全快照并隔离来源和轮次", () => {
  localStorage.setItem("fusion-chat-detail-mode", "default");
  const events = [event("one", "查询一", 1), event("two", "查询二", 2)];
  render(<ConsolePreferencesProvider><ChatExecutionWorkspace scopeKey="workspace"><AssistantExecutionReply sourceKey="source-a" title="一" events={events} turns={[]} turnId="one" content="第一条正文"><p>主气泡</p></AssistantExecutionReply><AssistantExecutionReply sourceKey="source-b" title="二" events={events} turns={[]} turnId="two" content="第二条正文" /></ChatExecutionWorkspace></ConsolePreferencesProvider>);
  expect(screen.getByText("主气泡")).toBeTruthy();
  fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[0]!);
  let panel = screen.getByRole("complementary", { name: "执行详情" });
  expect(within(panel).getByText("查询一")).toBeTruthy();
  expect(within(panel).queryByText("查询二")).toBeNull();
  fireEvent.click(within(panel).getByRole("button", { name: /查询一/ }));
  expect(panel.textContent).not.toContain("SECRET_ARGUMENT");
  expect(panel.textContent).not.toContain("PRIVATE_EXCEPTION");
  fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[1]!);
  panel = screen.getByRole("complementary", { name: "执行详情" });
  expect(within(panel).getByText("查询二")).toBeTruthy();
  expect(within(panel).queryByText("查询一")).toBeNull();
});

it("默认 verbose 模式直接内联渲染安全工具活动且不显示执行详情入口", () => {
  const events = [event("one", "查询一", 1)];
  render(<ConsolePreferencesProvider><ChatExecutionWorkspace scopeKey="workspace"><AssistantExecutionReply sourceKey="source-a" title="一" events={events} turns={[]} turnId="one" content="第一条正文"><p>主气泡</p></AssistantExecutionReply></ChatExecutionWorkspace></ConsolePreferencesProvider>);
  expect(screen.getByText("主气泡")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "执行详情" })).toBeNull();
  expect(screen.getByRole("button", { name: /查询一/ })).toBeTruthy();
});

it("没有安全工具快照时只显示气泡正文", () => {
  render(<ConsolePreferencesProvider><ChatExecutionWorkspace scopeKey="workspace"><AssistantExecutionReply sourceKey="source" title="标题" events={[]} turns={[]} turnId="one"><p>正文</p></AssistantExecutionReply></ChatExecutionWorkspace></ConsolePreferencesProvider>);
  expect(screen.getByText("正文")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "执行详情" })).toBeNull();
});

it("verbose 模式下工具完成后 Turn 仍在运行则展示思考中状态，有运行中工具、等待交互或终态时不显示", () => {
  const runningTurn = { id: "one", status: "running", workspaceId: "ws-1" } as ChatConversationTurn;
  const completedTool = event("one", "system_skill_read__v1", 1);
  const view = render(
    <ConsolePreferencesProvider>
      <ChatExecutionWorkspace scopeKey="workspace">
        <AssistantExecutionReply sourceKey="source-a" title="一" events={[completedTool]} turns={[runningTurn]} turnId="one" />
      </ChatExecutionWorkspace>
    </ConsolePreferencesProvider>,
  );
  expect(screen.getByRole("status").textContent).toBe("正在思考…");

  // 存在运行中工具时不重复展示思考中
  const runningTool: ChatConversationEvent = {
    cursor: 2,
    sequence: 2,
    turnId: "one",
    type: "tool.activity",
    occurredAt: "2026-09-13T00:00:01Z",
    data: { callId: "call-2", toolName: "prepare_resource_create__v1", status: "running" },
  };
  view.rerender(
    <ConsolePreferencesProvider>
      <ChatExecutionWorkspace scopeKey="workspace">
        <AssistantExecutionReply sourceKey="source-a" title="一" events={[completedTool, runningTool]} turns={[runningTurn]} turnId="one" />
      </ChatExecutionWorkspace>
    </ConsolePreferencesProvider>,
  );
  expect(screen.queryByText("正在思考…")).toBeNull();

  // 等待结构化提问时不显示思考中
  const questionEvent: ChatConversationEvent = {
    cursor: 3,
    sequence: 3,
    turnId: "one",
    type: "question.requested",
    occurredAt: "2026-09-13T00:00:02Z",
    data: { id: "q-1", message: "请确认目标模型" },
  };
  view.rerender(
    <ConsolePreferencesProvider>
      <ChatExecutionWorkspace scopeKey="workspace">
        <AssistantExecutionReply sourceKey="source-a" title="一" events={[completedTool, questionEvent]} turns={[runningTurn]} turnId="one" />
      </ChatExecutionWorkspace>
    </ConsolePreferencesProvider>,
  );
  expect(screen.queryByText("正在思考…")).toBeNull();

  // 等待连接器授权时不显示思考中
  const authEvent: ChatConversationEvent = {
    cursor: 4,
    sequence: 4,
    turnId: "one",
    type: "connector.authorization_required",
    occurredAt: "2026-09-13T00:00:03Z",
    data: { workspaceId: "ws-1", connectorKind: "lark", provider: "feishu", reason: "authorization_required", waitState: "pending" },
  };
  view.rerender(
    <ConsolePreferencesProvider>
      <ChatExecutionWorkspace scopeKey="workspace">
        <AssistantExecutionReply sourceKey="source-a" title="一" events={[completedTool, authEvent]} turns={[runningTurn]} turnId="one" />
      </ChatExecutionWorkspace>
    </ConsolePreferencesProvider>,
  );
  expect(screen.queryByText("正在思考…")).toBeNull();

  // 进入终态（succeeded / failed）后不展示思考中且不渲染空思考过程
  for (const status of ["succeeded", "failed"] as const) {
    view.rerender(
      <ConsolePreferencesProvider>
        <ChatExecutionWorkspace scopeKey="workspace">
          <AssistantExecutionReply sourceKey="source-a" title="一" events={[completedTool]} turns={[{ id: "one", status } as ChatConversationTurn]} turnId="one" />
        </ChatExecutionWorkspace>
      </ConsolePreferencesProvider>,
    );
    expect(screen.queryByText("正在思考…")).toBeNull();
    expect(screen.queryByText("思考过程")).toBeNull();
  }
});

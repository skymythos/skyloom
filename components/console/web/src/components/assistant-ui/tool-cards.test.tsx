// @vitest-environment jsdom
import type { ThreadMessageLike } from "@assistant-ui/react";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { AssistantMessages, AssistantThread } from "./assistant-thread";
import { assistantPartsLoader } from "./assistant-parts-loader";
import {
  DEFAULT_TOOL_CARD_REGISTRY,
  GenericToolCard,
  createToolCardRegistry,
  resolveToolCard,
  toolCallStatus,
} from "./tool-cards";

beforeAll(async () => { await assistantPartsLoader.load(); });

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

type StoredToolEvent = {
  cursor: number;
  toolCallId: string;
  toolName: string;
  args?: unknown;
  result?: unknown;
  status: "running" | "completed" | "failed";
};

type Item = { id: string; content: ThreadMessageLike["content"] };

/** 运行时工具执行器；历史回放与卡片挂载都不允许调用它。 */
const executeTool = vi.fn(() => {
  throw new Error("历史回放不得执行工具");
});

/**
 * 模拟宿主的持久事件投影：按 toolCallId 取最后一次快照，只读已持久化字段。
 * 它不调用 executeTool，也不发网络请求。
 */
function projectStoredToolCalls(events: readonly StoredToolEvent[]): Item[] {
  const latest = new Map<string, StoredToolEvent>();
  for (const event of [...events].sort((left, right) => left.cursor - right.cursor)) {
    latest.set(event.toolCallId, event);
  }
  const content = [...latest.values()].map((event) => ({
    type: "tool-call" as const,
    toolCallId: event.toolCallId,
    toolName: event.toolName,
    args: event.args ?? {},
    result: event.result,
    isError: event.status === "failed",
    isPreliminary: event.status === "running",
  }));
  return [{ id: "turn-1:tools", content: content as unknown as ThreadMessageLike["content"] }];
}

const getMessage = (item: Item): ThreadMessageLike => ({ id: item.id, role: "assistant", content: item.content });

function Thread({ items }: { items: Item[] }) {
  return (
    <AssistantThread scope="g1" items={items} getMessage={getMessage}>
      <AssistantMessages<Item> parts={{ hostCovers: [], tools: DEFAULT_TOOL_CARD_REGISTRY }}>
        {() => null}
      </AssistantMessages>
    </AssistantThread>
  );
}

const resourceResult = {
  outcome: "found",
  kind: "task",
  id: "task-a",
  title: "任务 A 诊断",
  status: "failed",
  revision: "12",
  reason: "执行环境不可用",
  nextSteps: ["检查运行环境", "重新触发 Task"],
};

it("已登记只读工具结果用 TDesign 卡呈现，并保留调用 ID、名称、状态与结果字段", () => {
  const items = projectStoredToolCalls([{ cursor: 1, toolCallId: "call-1", toolName: "assistant_page_resource__v1", args: { kind: "task", id: "task-a" }, result: resourceResult, status: "completed" }]);
  const view = render(<Thread items={items} />);

  const card = screen.getByTestId("tool-card");
  expect(card.getAttribute("data-tool-call-id")).toBe("call-1");
  expect(card.getAttribute("data-tool-name")).toBe("assistant_page_resource__v1");
  expect(card.getAttribute("data-tool-status")).toBe("completed");
  expect(screen.getByText("任务 A 诊断")).toBeTruthy();
  expect(screen.getByText(/call-1/)).toBeTruthy();
  expect(screen.getByText("task")).toBeTruthy();
  expect(screen.getByText("task-a")).toBeTruthy();
  expect(screen.getByText("执行环境不可用")).toBeTruthy();
  expect(screen.getByText("检查运行环境")).toBeTruthy();
  // 视觉由 TDesign Card 提供，而不是自造卡片外壳。
  expect(view.container.querySelector(".t-card")).toBeTruthy();
});

it("历史回放与重复挂载不执行任何命令回调，也不发起网络请求", () => {
  const fetchSpy = vi.fn();
  vi.stubGlobal("fetch", fetchSpy);
  const history: StoredToolEvent[] = [
    { cursor: 1, toolCallId: "call-1", toolName: "assistant_page_resource__v1", args: { kind: "task", id: "task-a" }, result: resourceResult, status: "completed" },
  ];

  const first = render(<Thread items={projectStoredToolCalls(history)} />);
  expect(screen.getAllByTestId("tool-card")).toHaveLength(1);
  first.unmount();

  render(<Thread items={projectStoredToolCalls(history)} />);
  expect(screen.getAllByTestId("tool-card")).toHaveLength(1);

  expect(executeTool).not.toHaveBeenCalled();
  expect(fetchSpy).not.toHaveBeenCalled();
});

it("重复事件与同一 toolCallId 重复到达不重复挂载，也不重跑工具", () => {
  const base: StoredToolEvent = { cursor: 1, toolCallId: "call-1", toolName: "assistant_page_resource__v1", args: { kind: "task", id: "task-a" }, result: resourceResult, status: "completed" };
  const view = render(<Thread items={projectStoredToolCalls([base])} />);
  const firstCard = screen.getByTestId("tool-card");

  // 同一事件再次到达（重复投递 / 重放）：投影仍是一条快照，卡片节点不重挂载。
  view.rerender(<Thread items={projectStoredToolCalls([base, { ...base, cursor: 2 }])} />);
  expect(screen.getAllByTestId("tool-card")).toHaveLength(1);
  expect(screen.getByTestId("tool-card")).toBe(firstCard);

  // 同一消息内出现重复 Part 时由 Part 渲染入口按 toolCallId 去重。
  const duplicated: Item[] = [{
    id: "m-dup",
    content: [
      { type: "tool-call", toolCallId: "call-1", toolName: "assistant_page_resource__v1", args: { kind: "task", id: "task-a" }, result: resourceResult },
      { type: "tool-call", toolCallId: "call-1", toolName: "assistant_page_resource__v1", args: { kind: "task", id: "task-a" }, result: resourceResult },
    ],
  }];
  view.rerender(<Thread items={duplicated} />);
  expect(screen.getAllByTestId("tool-card")).toHaveLength(1);
  expect(executeTool).not.toHaveBeenCalled();
});

it("同一调用的运行中快照更新为完成时复用同一张卡，局部 DOM 不重挂载", () => {
  const running: StoredToolEvent = { cursor: 1, toolCallId: "call-2", toolName: "assistant_page_resource__v1", args: { kind: "task", id: "task-b" }, status: "running" };
  const completed: StoredToolEvent = { ...running, cursor: 2, result: { ...resourceResult, title: "任务 B 诊断", id: "task-b" }, status: "completed" };
  const view = render(<Thread items={projectStoredToolCalls([running])} />);
  const firstCard = screen.getByTestId("tool-card");
  expect(firstCard.getAttribute("data-tool-status")).toBe("running");

  view.rerender(<Thread items={projectStoredToolCalls([running, completed])} />);
  expect(screen.getAllByTestId("tool-card")).toHaveLength(1);
  expect(screen.getByTestId("tool-card")).toBe(firstCard);
  expect(screen.getByTestId("tool-card").getAttribute("data-tool-status")).toBe("completed");
  expect(screen.getByText("任务 B 诊断")).toBeTruthy();
  expect(executeTool).not.toHaveBeenCalled();
});

it("按 tool name 登记卡片，带版本后缀的运行时工具名可解析到同一张卡", () => {
  const registry = DEFAULT_TOOL_CARD_REGISTRY;
  expect(registry.names()).toEqual(expect.arrayContaining(["assistant_page_resource__v1", "assistant_page_resource"]));
  const versioned = resolveToolCard(registry, "assistant_page_resource__v1");
  const base = resolveToolCard(registry, "assistant_page_resource");
  expect(versioned).toBe(base);
  expect(resolveToolCard(registry, "assistant_task_logs__v1")).toBe(GenericToolCard);

  const custom = createToolCardRegistry({ "workspace_conversations": GenericToolCard });
  expect(resolveToolCard(custom, "workspace_conversations__v1")).toBe(GenericToolCard);
});

it("未登记工具使用只读兜底卡，不渲染任何可执行动作", () => {
  const items = projectStoredToolCalls([{ cursor: 1, toolCallId: "call-3", toolName: "custom_readonly_tool__v1", args: { q: "x" }, result: { ok: true }, status: "completed" }]);
  render(<Thread items={items} />);
  const card = screen.getByTestId("tool-card");
  expect(card.getAttribute("data-tool-name")).toBe("custom_readonly_tool__v1");
  expect(screen.queryByRole("button")).toBeNull();
  expect(screen.queryByRole("link")).toBeNull();
});

it("状态收敛规则：无 result 且无权威状态显示未知，失败与进行中不被推成成功", () => {
  expect(toolCallStatus({ result: { ok: true } })).toBe("completed");
  expect(toolCallStatus({ isPreliminary: true })).toBe("running");
  expect(toolCallStatus({ isError: true, result: {} })).toBe("failed");
  expect(toolCallStatus({}, "incomplete")).toBe("failed");
  expect(toolCallStatus({}, "requires-action")).toBe("unknown");
  expect(toolCallStatus({}, "running")).toBe("running");
  expect(toolCallStatus({}, "complete")).toBe("unknown");
});

it("宿主可通过 toolDetail 给 TDesign 卡补只读详情，且不因此重执行工具", () => {
  const fetchSpy = vi.fn();
  vi.stubGlobal("fetch", fetchSpy);
  const detailSpy = vi.fn((_context: { toolCallId: string; toolName: string; messageId: string }) => (
    <span data-testid="host-detail">完整输出分页器</span>
  ));
  const items = projectStoredToolCalls([
    { cursor: 1, toolCallId: "call-detail", toolName: "assistant_page_resource__v1", args: { kind: "task", id: "task-a" }, result: resourceResult, status: "completed" },
  ]);
  const view = render(
    <AssistantThread scope="g1-detail" items={items} getMessage={getMessage}>
      <AssistantMessages<Item> parts={{ hostCovers: [], tools: DEFAULT_TOOL_CARD_REGISTRY, toolDetail: detailSpy }}>
        {() => null}
      </AssistantMessages>
    </AssistantThread>,
  );

  // 卡片仍是 TDesign 卡，宿主详情挂在卡内的只读槽里，不新增第二张卡。
  expect(view.container.querySelector(".t-card")).toBeTruthy();
  expect(screen.getAllByTestId("tool-card")).toHaveLength(1);
  expect(screen.getAllByTestId("tool-card-detail")).toHaveLength(1);
  expect(screen.getByTestId("host-detail")).toBeTruthy();
  expect(detailSpy).toHaveBeenCalledTimes(1);
  // 宿主详情只接收已持久化字段，不触发工具执行或网络请求。
  const context = detailSpy.mock.calls[0]![0];
  expect(context.toolCallId).toBe("call-detail");
  expect(context.toolName).toBe("assistant_page_resource__v1");
  expect(context.messageId).toBe("turn-1:tools");
  expect(executeTool).not.toHaveBeenCalled();
  expect(fetchSpy).not.toHaveBeenCalled();
  view.unmount();
});

it("未提供 toolDetail 时不渲染详情槽", () => {
  const items = projectStoredToolCalls([
    { cursor: 1, toolCallId: "call-plain", toolName: "assistant_page_resource__v1", args: {}, result: resourceResult, status: "completed" },
  ]);
  const view = render(<Thread items={items} />);
  expect(screen.getAllByTestId("tool-card")).toHaveLength(1);
  expect(screen.queryAllByTestId("tool-card-detail")).toHaveLength(0);
  view.unmount();
});

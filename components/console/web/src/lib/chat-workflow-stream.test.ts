import { describe, expect, it } from "vitest";
import type { ChatActionProposal } from "./types";
import { anchorWorkflowTasks, type ChatStreamItem } from "./chat-workflow-stream";

const proposal = (overrides: Partial<ChatActionProposal> = {}): ChatActionProposal => ({
  id: "p1", conversationId: "chat", workspaceId: "ws", userId: "user", turnId: "first",
  kind: "task.create", summary: "实际工作", payload: {}, status: "applied", revision: 2,
  result: { resourceKind: "task", resourceId: "task1" }, createdAt: "2026-09-28T10:00:01Z", updatedAt: "2026-09-28T11:00:00Z", ...overrides,
});
const message = (id: string, time: string): ChatStreamItem => ({ kind: "message", message: { id, conversationId: "chat", role: "user", text: id, createdAt: `2026-09-28T${time}Z` } });
const ids = (items: ReturnType<typeof anchorWorkflowTasks>) => items.map(item => item.kind === "message" ? item.message.id : item.id);

describe("Task 创建上下文投影", () => {
  it("主 Agent 的 ACP 正文替代普通回复时仍锚定原轮次", () => {
    const items: ChatStreamItem[] = [message("first-user", "10:00:00"), { kind: "acp", id: "acp:first", turnId: "first", text: "已启动", navigable: true }, message("later", "10:01:00")];
    expect(ids(anchorWorkflowTasks(items, [proposal()], new Map([["first-user", "first"]])))).toEqual(["first-user", "acp:first", "task:task1", "later"]);
  });
  it("缺失历史轮次时按创建时间定位，任务和提案更新时间不参与排序", () => {
    const items = [message("older", "10:00:00"), message("later", "10:01:00")];
    expect(ids(anchorWorkflowTasks(items, [proposal()], new Map()))).toEqual(["older", "task:task1", "later"]);
  });
  it("乱序和重复回执只展示最早来源，多个 Task 保持创建顺序", () => {
    const items = [message("older", "10:00:00"), message("later", "10:01:00")];
    const duplicate = proposal({ id: "p2", turnId: "later", createdAt: "2026-09-28T10:02:00Z" });
    const second = proposal({ id: "p3", result: { resourceKind: "task", resourceId: "task2" }, createdAt: "2026-09-28T10:00:02Z" });
    expect(ids(anchorWorkflowTasks(items, [duplicate, second, proposal()], new Map([["older", "first"], ["later", "later"]])))).toEqual(["older", "task:task1", "task:task2", "later"]);
  });
  it("历史消息未载入时保留 Task，未应用提案不伪造任务", () => {
    expect(ids(anchorWorkflowTasks([], [proposal(), proposal({ id: "pending", result: undefined, status: "pending" })], new Map()))).toEqual(["task:task1"]);
    expect(ids(anchorWorkflowTasks([message("later", "10:01:00")], [proposal()], new Map()))).toEqual(["task:task1", "later"]);
  });
});

import { describe, expect, it } from "vitest";
import type { ChatUserQuestion } from "../api/generated/models";
import { visibleQuestionHistory } from "./user-question-history";
const question = { id: "first", revision: 1, createdAt: "2026-09-16T00:00:00Z", expiresAt: "0001-01-01T00:00:00Z", userId: "user", workspaceId: "workspace", conversationId: "conversation", turnId: "turn", message: "仓库路径？", schema: { type: "object", properties: { repo: { type: "string", description: "路径" } } }, answers: { repo: "repo-a" }, state: "answered", waitState: "returned", deliveryState: "accepted" } as ChatUserQuestion;
describe("已答问题历史", () => {
  it("同轮同成员且答案相同的重复调用只显示一次，忽略对象字段顺序", () => {
    const repeated = { ...question, id: "second", schema: { properties: { repo: { description: "路径", type: "string" } }, type: "object" } } as ChatUserQuestion;
    expect(visibleQuestionHistory([question, repeated])).toEqual([question]);
  });
  it.each([{ turnId: "other" }, { memberId: "other" }, { workspaceId: "other" }, { answers: { repo: "repo-b" } }, { state: "pending" }, { waitState: "interrupted", deliveryState: "pending" }, { state: "declined" }, { schema: { type: "object", properties: { other: { type: "string" } } } }])("保留独立意图与待处理操作 %j", (change) => {
    const other = { ...question, ...change, id: "other" } as ChatUserQuestion;
    expect(visibleQuestionHistory([question, other])).toHaveLength(2);
  });
});

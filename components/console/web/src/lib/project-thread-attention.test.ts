import { describe, expect, it } from "vitest";
import {
  deduplicateProjectMainMessages,
  isProjectThreadAgentMessage,
  projectThreadAttention,
  resolveCompactMessageThreadIds,
} from "./project-thread-attention";
import type { ChatConversationEvent, ChatConversationMessage, ChatConversationTurn } from "./types";

describe("项目主会话关注投影", () => {
  it("普通主轮次按持久分段的最大原生序号显示尾段，不回填整轮聚合正文", () => {
    const messages = [
      { id: "first", conversationId: "main", turnId: "turn", role: "assistant", action: "main_input_reply", text: "第一段", nativeSequence: 3, createdAt: "" },
      { id: "second", conversationId: "main", turnId: "turn", role: "assistant", action: "main_input_reply", inputId: "input", text: "第二段", nativeSequence: 7, createdAt: "" },
    ] as ChatConversationMessage[];
    const events = [2, 3, 6, 7, 8, 9].map(sequence => ({ cursor: sequence, sequence, turnId: "turn", type: "agent.acp", data: { kind: sequence === 9 ? "completed" : "message", sequence, text: `native-${sequence}` }, occurredAt: "" })) as ChatConversationEvent[];
    events.push({ cursor: 10, sequence: 10, turnId: "other", type: "agent.acp", data: { kind: "message", sequence: 1 }, occurredAt: "" });
    const turns = [{ id: "turn", status: "succeeded", text: "整轮聚合不能盖回" }] as ChatConversationTurn[];
    const original = JSON.stringify({ messages, events, turns });
    const result = projectThreadAttention(messages, turns, events);
    expect(result.events.map(event => event.cursor)).toEqual([8, 9, 10]);
    expect(result.turns[0].text).toBeUndefined();
    expect(result.messages).toEqual(messages);
    expect(JSON.stringify({ messages, events, turns })).toBe(original);
  });
  it("人发给内部协调轮的主会话输入仍显示在主对话", () => {
    const messages = [
      { id: "internal", conversationId: "main", turnId: "loop", role: "system", action: "project_thread_coordination", text: "内部", createdAt: "" },
      { id: "input", conversationId: "main", turnId: "loop", role: "user", action: "main_input", text: "新要求", createdAt: "" },
      { id: "public-reply", conversationId: "main", turnId: "loop", role: "assistant", action: "main_input_reply", text: "面向补充要求的公开回复", createdAt: "" },
      { id: "internal-reply", conversationId: "main", turnId: "loop", role: "assistant", text: "仍须隐藏的内部回复", createdAt: "" },
    ] as ChatConversationMessage[];
    expect(projectThreadAttention(messages, [], []).messages.map(message => message.id)).toEqual(["input", "public-reply"]);
  });
  it("按权威渠道关联整个轮次，保留决策/权限，原始数据与普通成员不变", () => {
    const messages: ChatConversationMessage[] = [
      { id: "internal", conversationId: "main", role: "system", action: "project_thread_coordination", text: "内部回执", createdAt: "" },
      { id: "reply", conversationId: "main", turnId: "loop", role: "assistant", text: "旧无标记最终回复", createdAt: "" },
      { id: "member", conversationId: "main", role: "system", action: "collaboration_receipt", text: "普通成员汇报", createdAt: "" },
      { id: "failure", conversationId: "main", role: "system", action: "project_thread_failed", text: "失败", createdAt: "" },
      { id: "review", conversationId: "main", role: "system", action: "project_thread_reviewed", text: "验收", createdAt: "" },
      { id: "attention", conversationId: "main", role: "system", action: "project_thread_attention", text: "仍在运行，建议人工检查", createdAt: "" },
    ];
    const turns = [{ id: "loop", messageId: "internal" }] as ChatConversationTurn[];
    const frames = ["message", "thought", "tool", "permission", "permission_resolved", "completed", "failed"];
    const events: ChatConversationEvent[] = frames.map((kind, index) => ({ cursor: index + 1, turnId: "loop", sequence: index + 1, type: "agent.acp", data: { kind }, occurredAt: "" }));
    events.push({ cursor: 8, turnId: "loop", sequence: 8, type: "question.updated", data: {}, occurredAt: "" });
    events.push({ cursor: 9, turnId: "user", sequence: 1, type: "agent.acp", data: { kind: "message" }, occurredAt: "" });
    const original = JSON.stringify({ messages, turns, events });
    const result = projectThreadAttention(messages, turns, events);
    expect(result.messages.map(message => message.id)).toEqual(["member", "failure", "review", "attention"]);
    expect(result.events.map(event => event.cursor)).toEqual([4, 5, 8, 9]);
    expect(result.internalTurns.has("loop")).toBe(true);
    expect(JSON.stringify({ messages, turns, events })).toBe(original);
  });

  it("缺少源消息时依据持久回复标记识别轮次，不根据文本猜测", () => {
    const messages: ChatConversationMessage[] = [
      { id: "partial", conversationId: "main", role: "assistant", turnId: "loop", action: "project_thread_coordination", text: "检查正常", createdAt: "" },
      { id: "user", conversationId: "main", role: "user", text: "project_thread_coordination", createdAt: "" },
    ];
    expect(projectThreadAttention(messages, [], []).messages.map(message => message.id)).toEqual(["user"]);
    expect(projectThreadAttention([], [], []).internalTurns.size).toBe(0);
  });

  it("内部协调轮次产出的 project_thread_summary 公开保留，同轮源消息与过程帧继续隐藏", () => {
    const messages: ChatConversationMessage[] = [
      { id: "internal", conversationId: "main", turnId: "loop", role: "system", action: "project_thread_coordination", text: "内部协调触发", createdAt: "" },
      { id: "internal-reply", conversationId: "main", turnId: "loop", role: "assistant", action: "project_thread_coordination", text: "内部过程结论", createdAt: "" },
      { id: "public-summary", conversationId: "main", turnId: "loop", role: "assistant", action: "project_thread_summary", text: "已完成交付总结，请核验。", createdAt: "" },
    ];
    const turns = [{ id: "loop", messageId: "internal" }] as ChatConversationTurn[];
    const events: ChatConversationEvent[] = [
      { cursor: 1, turnId: "loop", sequence: 1, type: "agent.acp", data: { kind: "message", text: "内部协调过程" }, occurredAt: "" },
      { cursor: 2, turnId: "loop", sequence: 2, type: "agent.acp", data: { kind: "tool", toolId: "t1" }, occurredAt: "" },
    ];
    const result = projectThreadAttention(messages, turns, events);
    expect(result.messages.map(message => message.id)).toEqual(["public-summary"]);
    expect(result.turns).toEqual([]);
    expect(result.events).toEqual([]);
  });

  it("仅将三类项目子 Thread 公开状态通知识别为 SkyBot 助手身份消息", () => {
    expect(isProjectThreadAgentMessage({ role: "system", action: "project_thread_reviewed" })).toBe(true);
    expect(isProjectThreadAgentMessage({ role: "system", action: "project_thread_failed" })).toBe(true);
    expect(isProjectThreadAgentMessage({ role: "system", action: "project_thread_attention" })).toBe(true);
    expect(isProjectThreadAgentMessage({ role: "system", action: "collaboration_receipt" })).toBe(false);
    expect(isProjectThreadAgentMessage({ role: "system", action: "project_thread_coordination" })).toBe(false);
    expect(isProjectThreadAgentMessage({ role: "system" })).toBe(false);
    expect(isProjectThreadAgentMessage({ role: "assistant", action: "project_thread_reviewed" })).toBe(false);
  });

  it("按底部待办与后续总结去重冗余单行通知，并将旧派发引用降为紧凑胶囊", () => {
    const projectId = "proj-1";
    const pending = new Set(["th-fail"]);
    const messages: ChatConversationMessage[] = [
      { id: "m1-dispatch-fail", conversationId: "main", role: "assistant", text: "已派发排查", createdAt: "", threadReferences: [{ projectId, conversationId: "th-fail", relation: "dispatch", title: "排查" }] },
      { id: "m2-failed-notice", conversationId: "main", role: "system", action: "project_thread_failed", text: "Thread 执行失败", createdAt: "", threadReferences: [{ projectId, conversationId: "th-fail", relation: "receipt", title: "排查" }] },
      { id: "m3-dispatch-done", conversationId: "main", role: "assistant", text: "已派发检查", createdAt: "", threadReferences: [{ projectId, conversationId: "th-done", relation: "dispatch", title: "检查" }] },
      { id: "m4-reviewed-dup", conversationId: "main", role: "system", action: "project_thread_reviewed", text: "Thread 验收通过。", createdAt: "", threadReferences: [{ projectId, conversationId: "th-done", relation: "receipt", title: "检查" }] },
      { id: "m5-summary-done", conversationId: "main", role: "assistant", action: "project_thread_summary", text: "总结完成", createdAt: "", threadReferences: [{ projectId, conversationId: "th-done", relation: "receipt", title: "检查" }] },
      { id: "m6-dispatch-manual", conversationId: "main", role: "assistant", text: "已派发人工验收", createdAt: "", threadReferences: [{ projectId, conversationId: "th-manual", relation: "dispatch", title: "人工" }] },
      { id: "m7-reviewed-keep", conversationId: "main", role: "system", action: "project_thread_reviewed", text: "Thread 验收通过。", createdAt: "", threadReferences: [{ projectId, conversationId: "th-manual", relation: "receipt", title: "人工" }] },
    ];

    const visible = deduplicateProjectMainMessages(messages, projectId, pending);
    expect(visible.map((m) => m.id)).toEqual([
      "m1-dispatch-fail",
      "m3-dispatch-done",
      "m5-summary-done",
      "m6-dispatch-manual",
      "m7-reviewed-keep",
    ]);

    expect([...resolveCompactMessageThreadIds([messages[0]], messages, visible, projectId, pending)]).toEqual(["th-fail"]);
    expect([...resolveCompactMessageThreadIds([messages[2]], messages, visible, projectId, pending)].sort()).toEqual(["th-done", "th-fail"]);
    expect([...resolveCompactMessageThreadIds([messages[4]], messages, visible, projectId, pending)]).toEqual(["th-fail"]);
    expect([...resolveCompactMessageThreadIds([messages[6]], messages, visible, projectId, pending)]).toEqual(["th-fail"]);
  });

  it("跨角色双挂 dispatch 且缓存页消息乱序时，按真实时间戳分段折叠 project_thread_reviewed", () => {
    const projectId = "proj-1";
    const assistantDispatch: ChatConversationMessage = {
      id: "assistant-dispatch",
      conversationId: "main",
      role: "assistant",
      text: "已派发只读审查",
      createdAt: "2026-11-25T18:35:06Z",
      threadReferences: [{ projectId, conversationId: "th-1", relation: "dispatch", title: "审查" }],
    };
    const summary: ChatConversationMessage = {
      id: "summary",
      conversationId: "main",
      role: "assistant",
      action: "project_thread_summary",
      text: "总结完成",
      createdAt: "2026-11-25T18:38:19Z",
      threadReferences: [{ projectId, conversationId: "th-1", relation: "receipt", title: "审查" }],
    };
    const userDispatch: ChatConversationMessage = {
      id: "user-dispatch",
      conversationId: "main",
      role: "user",
      text: "帮我独立检查",
      createdAt: "2026-11-25T18:34:26Z",
      threadReferences: [{ projectId, conversationId: "th-1", relation: "dispatch", title: "审查" }],
    };
    const reviewed: ChatConversationMessage = {
      id: "reviewed",
      conversationId: "main",
      role: "system",
      action: "project_thread_reviewed",
      text: "Thread 验收通过。",
      createdAt: "2026-11-25T18:38:11Z",
      threadReferences: [{ projectId, conversationId: "th-1", relation: "receipt", title: "审查" }],
    };
    const reordered = [assistantDispatch, summary, userDispatch, reviewed];
    const visible = deduplicateProjectMainMessages(reordered, projectId, new Set());
    expect(visible.map((m) => m.id)).toEqual(["assistant-dispatch", "summary", "user-dispatch"]);
    expect([...resolveCompactMessageThreadIds([assistantDispatch], reordered, visible, projectId, new Set())]).toEqual(["th-1"]);
    expect([...resolveCompactMessageThreadIds([summary], reordered, visible, projectId, new Set())]).toEqual([]);
  });
});

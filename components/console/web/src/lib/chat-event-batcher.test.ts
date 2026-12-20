import { afterEach, describe, expect, it, vi } from "vitest";
import { createChatEventBatcher } from "./chat-event-batcher";
import { appendChatEvent, appendChatEvents } from "./chat-event-projection";
import type { ChatConversationDetail, ChatConversationEvent } from "./types";

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("SSE 事件帧批处理与投影", () => {
  it("同帧 50 条流式事件只触发一次 onFlush 并保持完整顺序", () => {
    const frames = new Map<number, FrameRequestCallback>();
    let nextId = 0;
    vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => {
      const id = ++nextId;
      frames.set(id, cb);
      return id;
    });
    vi.stubGlobal("cancelAnimationFrame", (id: number) => {
      frames.delete(id);
    });

    const batches: number[][] = [];
    const batcher = createChatEventBatcher<{ seq: number }>({
      onFlush: (events) => batches.push(events.map((item) => item.seq)),
      isImmediate: () => false,
    });

    for (let index = 1; index <= 50; index++) batcher.push({ seq: index });
    expect(batches).toEqual([]);
    expect(frames.size).toBe(1);

    const callback = [...frames.values()][0]!;
    frames.clear();
    callback(16);

    expect(batches).toHaveLength(1);
    expect(batches[0]).toEqual(Array.from({ length: 50 }, (_, index) => index + 1));
  });

  it("立即事件连同前置积压事件一起同步有序冲刷，dispose 后取消未执行帧", () => {
    const frames = new Map<number, FrameRequestCallback>();
    let nextId = 0;
    const cancelSpy = vi.fn((id: number) => {
      frames.delete(id);
    });
    vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => {
      const id = ++nextId;
      frames.set(id, cb);
      return id;
    });
    vi.stubGlobal("cancelAnimationFrame", cancelSpy);

    const batches: string[][] = [];
    const batcher = createChatEventBatcher<{ type: string; seq: number }>({
      onFlush: (events) => batches.push(events.map((item) => `${item.type}:${item.seq}`)),
      isImmediate: (event) => event.type === "turn.succeeded",
    });

    batcher.push({ type: "agent.acp", seq: 1 });
    batcher.push({ type: "message.updated", seq: 2 });
    batcher.push({ type: "turn.succeeded", seq: 3 });

    expect(cancelSpy).toHaveBeenCalledTimes(1);
    expect(frames.size).toBe(0);
    expect(batches).toEqual([["agent.acp:1", "message.updated:2", "turn.succeeded:3"]]);

    batcher.push({ type: "agent.acp", seq: 4 });
    expect(frames.size).toBe(1);
    batcher.dispose();
    expect(frames.size).toBe(0);
    expect(batches).toHaveLength(1);
  });

  it("appendChatEvents 批量投影严格等价于逐条 appendChatEvent", () => {
    const base: ChatConversationDetail = {
      conversation: {
        id: "conv-1",
        workspaceId: "ws-1",
        userId: "u-1",
        title: "批处理等价",
        contextStartAt: "2026-11-01T00:00:00Z",
        createdAt: "2026-11-01T00:00:00Z",
        updatedAt: "2026-11-01T00:00:00Z",
      },
      messages: [
        { id: "m-user", conversationId: "conv-1", role: "user", text: "你好", createdAt: "2026-11-01T00:00:01Z" },
      ],
      turns: [{
        id: "turn-1",
        conversationId: "conv-1",
        workspaceId: "ws-1",
        userId: "u-1",
        messageId: "m-user",
        personalMemorySnapshotId: "snap-1",
        personalMemorySnapshotSha256: "a".repeat(64),
        requestSha256: "b".repeat(64),
        nextEventSequence: 1,
        status: "running",
        revision: 1,
        createdAt: "",
        updatedAt: "",
      }],
      events: [
        { cursor: 1, turnId: "turn-1", sequence: 1, type: "turn.accepted", data: {}, occurredAt: "2026-11-01T00:00:01Z" },
      ],
    };

    const incoming: ChatConversationEvent[] = [
      { cursor: 1, turnId: "turn-1", sequence: 1, type: "turn.accepted", data: {}, occurredAt: "2026-11-01T00:00:01Z" },
      { cursor: 2, turnId: "turn-1", sequence: 2, type: "agent.acp", data: { kind: "message", text: "片段1" }, occurredAt: "2026-11-01T00:00:02Z" },
      { cursor: 3, turnId: "turn-1", sequence: 3, type: "message.updated", data: { message: { id: "m-reply", conversationId: "conv-1", role: "assistant", contentRevision: 2, text: "版本2", createdAt: "2026-11-01T00:00:03Z" } }, occurredAt: "2026-11-01T00:00:03Z" },
      { cursor: 4, turnId: "turn-1", sequence: 4, type: "message.updated", data: { message: { id: "m-reply", conversationId: "conv-1", role: "assistant", contentRevision: 1, text: "倒退旧版本", createdAt: "2026-11-01T00:00:03Z" } }, occurredAt: "2026-11-01T00:00:04Z" },
      { cursor: 4, turnId: "turn-1", sequence: 4, type: "agent.acp", data: { kind: "usage", contextUsage: { usedTokens: 999, capacityTokens: 1000 } }, occurredAt: "2026-11-01T00:00:04Z" },
      { cursor: 5, turnId: "turn-1", sequence: 5, type: "turn.succeeded", data: { contextUsage: { usedTokens: 500, capacityTokens: 2000 }, message: { id: "m-reply", conversationId: "conv-1", role: "assistant", contentRevision: 3, text: "最终版本3", createdAt: "2026-11-01T00:00:05Z" } }, occurredAt: "2026-11-01T00:00:05Z" },
    ];

    expect(appendChatEvents(base, incoming)).toEqual(incoming.reduce(appendChatEvent, base));

    const pagedBase: ChatConversationDetail = {
      ...base,
      history: {
        version: 1,
        snapshotCursor: 1,
        liveCursor: 1,
        pageMessageIds: ["m-user"],
        hasOlderMessages: false,
        hasNewerMessages: false,
        eventsComplete: true,
      },
    };
    expect(appendChatEvents(pagedBase, incoming)).toEqual(incoming.reduce(appendChatEvent, pagedBase));
  });
});

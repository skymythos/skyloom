import { expect, it } from "vitest";
import { appendChatEvent, chatEventCursor, mergeChatSnapshot } from "./chat-event-projection";
import { applyHistoryEventBatch, historyTurns, readHistoryEventBatches } from "./chat-event-history";
import type { ChatConversationDetail, ChatConversationEvent, ChatConversationEventHistoryQuery } from "./types";
const event = (cursor: number, turnId = "turn-000"): ChatConversationEvent => ({ cursor, turnId, sequence: cursor, type: "agent.acp", data: { kind: "tool" }, occurredAt: "" });
const detail = (count = 1) => ({ conversation: { id: "chat", workspaceId: "ws" }, messages: [], events: [], turns: Array.from({ length: count }, (_, i) => ({ id: `turn-${String(i).padStart(3, "0")}` })), history: { version: 1, snapshotCursor: 100, pageMessageIds: [], hasOlderMessages: false, hasNewerMessages: false, eventsComplete: false, nextEventCursor: 0 } }) as unknown as ChatConversationDetail;

it("只发布新批次且每批只合并一次，完成不重新发送整个前缀", async () => {
  let current = detail();
  const batches: number[][] = [];
  await readHistoryEventBatches(current, async query => query.afterCursor === 0
    ? { events: [event(10), event(20)], throughCursor: 100, hasMore: true, nextCursor: 20 }
    : { events: [event(30)], throughCursor: 100, hasMore: false }, batch => {
      batches.push(batch.events.map(value => value.cursor));
      current = applyHistoryEventBatch(current, batch);
    });
  expect(batches).toEqual([[10, 20], [30]]);
  expect(current.events?.map(value => value.cursor)).toEqual([10, 20, 30]);
  expect(current.history?.eventsComplete).toBe(true);
  expect(chatEventCursor(current)).toBe(100);
});

it("分组完成与组内cursor独立保存，失败后只续读失败组的下一页", async () => {
  let current = detail(201);
  const queries: ChatConversationEventHistoryQuery[] = [];
  let fail = true;
  const read = async (query: ChatConversationEventHistoryQuery) => {
    queries.push(query);
    if (query.turnIds!.length === 200) return { events: [event(10)], throughCursor: 100, hasMore: false };
    if (!query.afterCursor) return { events: [event(70, "turn-200")], throughCursor: 100, hasMore: true, nextCursor: 70 };
    if (fail) throw new Error("offline");
    return { events: [event(80, "turn-200")], throughCursor: 100, hasMore: false };
  };
  const accept = (batch: Parameters<typeof applyHistoryEventBatch>[1]) => { current = applyHistoryEventBatch(current, batch); };
  await expect(readHistoryEventBatches(current, read, accept)).rejects.toThrow("offline");
  expect(current.history?.eventsComplete).toBe(false);
  fail = false;
  await readHistoryEventBatches(current, read, accept);
  expect(queries.map(query => [query.turnIds!.length, query.afterCursor, query.throughCursor])).toEqual([[200, 0, 100], [1, 0, 100], [1, 70, 100], [1, 70, 100]]);
  expect(current.events?.map(value => value.cursor)).toEqual([10, 70, 80]);
  expect(current.history?.eventsComplete).toBe(true);
});

it("历史补齐保留领先SSE，边界改变拒绝旧批次", async () => {
  let current = appendChatEvent(detail(), event(150));
  await readHistoryEventBatches(current, async () => ({ events: [event(20)], throughCursor: 100, hasMore: false }), batch => {
    const other = { ...current, history: { ...current.history!, snapshotCursor: 200 } };
    expect(applyHistoryEventBatch(other, batch)).toBe(other);
    current = applyHistoryEventBatch(current, batch);
  });
  expect(current.events?.map(value => value.cursor)).toEqual([20, 150]);
  expect(chatEventCursor(current)).toBe(150);
});

it("没有相关Turn时不读全库，空完成批次保留events引用", async () => {
  let current = detail(0);
  const events = current.events;
  expect(historyTurns(current)).toEqual([]);
  await readHistoryEventBatches(current, async () => { throw new Error("must not fetch"); }, batch => { current = applyHistoryEventBatch(current, batch); });
  expect(current.history?.eventsComplete).toBe(true);
  expect(current.events).toBe(events);
});


it("后台快照上界改变时重新建立覆盖，不能复用旧上界的分组完成标记", async () => {
  let current = detail();
  const accept = (batch: Parameters<typeof applyHistoryEventBatch>[1]) => { current = applyHistoryEventBatch(current, batch); };
  await readHistoryEventBatches(current, async () => ({ events: [event(20)], throughCursor: 100, hasMore: false }), accept);
  const refreshed = detail(); refreshed.history!.snapshotCursor = 200;
  current = mergeChatSnapshot(current, refreshed);
  const queries: ChatConversationEventHistoryQuery[] = [];
  await readHistoryEventBatches(current, async query => { queries.push(query); return { events: [event(20), event(180)], throughCursor: 200, hasMore: false }; }, accept);
  expect(queries).toEqual([{ throughCursor: 200, afterCursor: 0, turnIds: ["turn-000"], limit: 200 }]);
  expect(current.history?.eventsComplete).toBe(true);
  expect(chatEventCursor(current)).toBe(100);
});

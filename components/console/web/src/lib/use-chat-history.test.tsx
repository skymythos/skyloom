// @vitest-environment jsdom
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { Activity, type ReactNode } from "react";
import { getChatConversation, getChatEventHistory } from "./http-api";
import { appendChatEvent, mergeChatSnapshot, chatEventCursor } from "./chat-event-projection";
import { useChatHistory } from "./use-chat-history";
import type { ChatConversationDetail, ChatConversationEvent } from "./types";
vi.mock("./http-api", () => ({ getChatConversation: vi.fn(), getChatEventHistory: vi.fn() }));
const environment = { kind: "cloud" as const };
const page = (ids: string[], cursor = 100): ChatConversationDetail => ({ conversation: { id: "chat", workspaceId: "ws", userId: "member", title: "聊天", createdAt: "", updatedAt: "" }, messages: ids.map(id => ({ id, conversationId: "chat", role: "assistant", text: id, createdAt: "" })), turns: [{ id: "turn", messageId: ids[0], status: "running" }], events: [], history: { version: 1, snapshotCursor: cursor, pageMessageIds: ids, hasOlderMessages: true, hasNewerMessages: false, nextBefore: { ordinal: 50, id: ids[0] }, eventsComplete: true } } as unknown as ChatConversationDetail);
const event = (cursor: number): ChatConversationEvent => ({ cursor, sequence: cursor, turnId: "turn", type: "agent.acp", data: { kind: "message", text: "正文" }, occurredAt: "" });
function setup(initial = page(["latest"]), activity?: () => boolean) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["chat"], initial);
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{activity ? <Activity mode={activity() ? "hidden" : "visible"}>{children}</Activity> : children}</QueryClientProvider>;
  const hook = renderHook(({ scope, messageId, turnId }: { scope: string; messageId?: string; turnId?: string }) => {
    const { data } = useQuery({ queryKey: ["chat"], enabled: false, queryFn: async () => initial });
    return useChatHistory({ scope, workspaceId: "ws", conversationId: "chat", environment, client, queryKey: ["chat"], detail: data, enabled: true, messageId, turnId });
  }, { wrapper, initialProps: { scope: "one" } as { scope: string; messageId?: string; turnId?: string } });
  return { ...hook, client };
}
beforeEach(() => vi.clearAllMocks());
afterEach(cleanup);
it("仅补本页 Turn 的固定水位事件，补页不推进实时cursor且失败可重试", async () => {
  const initial = page(["latest"]); initial.history!.eventsComplete = false;
  vi.mocked(getChatEventHistory).mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValueOnce({ events: [event(20)], throughCursor: 100, hasMore: true, nextCursor: 20 })
    .mockResolvedValueOnce({ events: [event(90)], throughCursor: 100, hasMore: false });
  const hook = setup(initial);
  await waitFor(() => expect(hook.result.current.eventsError).toBeInstanceOf(Error));
  expect(hook.result.current.eventsIncomplete).toBe(true);
  act(() => hook.result.current.retryEvents());
  await waitFor(() => expect(hook.result.current.eventsIncomplete).toBe(false));
  expect(getChatEventHistory).toHaveBeenNthCalledWith(2, "ws", "chat", { throughCursor: 100, afterCursor: 0, turnIds: ["turn"], limit: 200 }, environment, expect.any(AbortSignal));
  expect(getChatEventHistory).toHaveBeenNthCalledWith(3, "ws", "chat", { throughCursor: 100, afterCursor: 20, turnIds: ["turn"], limit: 200 }, environment, expect.any(AbortSignal));
  expect(chatEventCursor(hook.result.current.detail)).toBe(100);
});
it("来源页独立呈现，实时更新留在最近页；返回最新保留canonical，旧请求不能污染新窗口", async () => {
  let resolveOld!: (value: ChatConversationDetail) => void;
  vi.mocked(getChatConversation).mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve; }))
    .mockResolvedValueOnce({ ...page(["source"]), history: { ...page(["source"]).history!, hasNewerMessages: true } });
  const hook = setup();
  hook.rerender({ scope: "one", messageId: "stale" });
  await waitFor(() => expect(getChatConversation).toHaveBeenCalledTimes(1));
  const canceled = vi.mocked(getChatConversation).mock.calls[0][4]!;
  hook.rerender({ scope: "one", messageId: "source" });
  await waitFor(() => expect(hook.result.current.detail?.messages[0].id).toBe("source"));
  expect(canceled.aborted).toBe(true);
  expect(getChatConversation).toHaveBeenLastCalledWith("ws", "chat", environment, { limit: 50, messageId: "source" }, expect.any(AbortSignal));
  await act(async () => resolveOld(page(["stale"])));
  expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["source"]);
  act(() => hook.client.setQueryData(["chat"], page(["latest", "live"])));
  await waitFor(() => expect(hook.result.current.hasNewMessages).toBe(true));
  expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["source"]);
  act(() => hook.result.current.returnLatest());
  expect(hook.result.current.viewingPast).toBe(false);
  expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["latest", "live"]);
});
it("旧页带明确预算与连续cursor，前插不替换权威会话；turn-only来源同样可定位", async () => {
  const older = page(["old"]); older.history!.hasOlderMessages = false;
  vi.mocked(getChatConversation).mockResolvedValueOnce(older).mockResolvedValueOnce(page(["source"]));
  const hook = setup();
  await act(async () => hook.result.current.loadOlder());
  expect(getChatConversation).toHaveBeenNthCalledWith(1, "ws", "chat", environment, { limit: 50, before: { ordinal: 50, id: "latest" } }, expect.any(AbortSignal));
  await waitFor(() => expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["old", "latest"]));
  hook.rerender({ scope: "one", turnId: "old-turn" });
  await waitFor(() => expect(hook.result.current.detail?.messages[0].id).toBe("source"));
  expect(getChatConversation).toHaveBeenLastCalledWith("ws", "chat", environment, { limit: 50, turnId: "old-turn" }, expect.any(AbortSignal));
});
it("完整旧接口响应保持原行为，不请求历史事件", () => {
  const initial = page(["legacy"]); delete initial.history;
  const hook = setup(initial);
  hook.rerender({ scope: "one", messageId: "missing" });
  expect(hook.result.current.detail).toEqual(initial);
  expect(getChatConversation).not.toHaveBeenCalled();
  expect(getChatEventHistory).not.toHaveBeenCalled();
});


it("同ordinal的复合cursor按id前进，拒绝相同cursor反复加载", async () => {
  const initial = page(["z"]);
  const older = page(["m"]); older.history!.nextBefore = { ordinal: 50, id: "m" };
  vi.mocked(getChatConversation).mockResolvedValueOnce(older).mockResolvedValueOnce(older);
  const hook = setup(initial);
  await act(async () => hook.result.current.loadOlder());
  await waitFor(() => expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["m", "z"]));
  await act(async () => hook.result.current.loadOlder());
  await waitFor(() => expect(hook.result.current.error).toBeInstanceOf(Error));
  expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["m", "z"]);
});
it("托管零ordinal按不透明ID加载反向ID旧页，拒绝绕回已加载窗口", async () => {
  const initial = page(["a"]); initial.conversation.type = "assistant_chat"; initial.history!.nextBefore = { ordinal: 0, id: "a" };
  initial.messages.push(page(["z"]).messages[0]); // 额外 active 来源已出现，但尚未作为普通历史页加载。
  const older = page(["z"]); older.conversation.type = "assistant_chat"; older.history!.nextBefore = { ordinal: 0, id: "z" };
  const cycle = page(["a"]); cycle.conversation.type = "assistant_chat"; cycle.history!.nextBefore = { ordinal: 0, id: "a" };
  vi.mocked(getChatConversation).mockResolvedValueOnce(older).mockResolvedValueOnce(cycle);
  const hook = setup(initial);
  await act(async () => hook.result.current.loadOlder());
  await waitFor(() => expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["z", "a"]));
  expect(hook.result.current.error).toBeUndefined();
  await act(async () => hook.result.current.loadOlder());
  await waitFor(() => expect(hook.result.current.error).toBeInstanceOf(Error));
  expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["z", "a"]);
});
it("托管时间从极远日期切回可表达日期和极旧日期仍按窗口前进", async () => {
  const initial = page(["future"]); initial.conversation.type = "assistant_chat"; initial.history!.nextBefore = { ordinal: 0, id: "future" };
  const normal = page(["normal"]); normal.conversation.type = "assistant_chat";
  const past = page(["past"]); past.conversation.type = "assistant_chat"; past.history!.nextBefore = { ordinal: 0, id: "past" };
  vi.mocked(getChatConversation).mockResolvedValueOnce(normal).mockResolvedValueOnce(past);
  const hook = setup(initial);
  await act(async () => hook.result.current.loadOlder());
  await waitFor(() => expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["normal", "future"]));
  await act(async () => hook.result.current.loadOlder());
  await waitFor(() => expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["past", "normal", "future"]));
  expect(hook.result.current.error).toBeUndefined();
});
it("托管不透明cursor允许SSE先送达的普通消息与补页部分重叠并正确去重", async () => {
  const initial = page(["future"]); initial.conversation.type = "assistant_chat"; initial.history!.nextBefore = { ordinal: 0, id: "future" };
  const older = page(["older", "known"]); older.conversation.type = "assistant_chat"; older.history!.nextBefore = { ordinal: 50, id: "older" };
  vi.mocked(getChatConversation).mockResolvedValueOnce(older);
  const hook = setup(initial);
  // 模拟实时/HTTP已先把known放入canonical，分页权威边界仍保留原future。
  act(() => hook.client.setQueryData<ChatConversationDetail>(["chat"], current => ({ ...current!, messages: [...current!.messages, page(["known"]).messages[0]], history: { ...current!.history!, pageMessageIds: [...current!.history!.pageMessageIds, "known"] } })));
  await waitFor(() => expect(hook.result.current.detail?.messages).toHaveLength(2));
  await act(async () => hook.result.current.loadOlder());
  await waitFor(() => expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["older", "known", "future"]));
  expect(hook.result.current.error).toBeUndefined();
});
it("native零ordinal不启用托管定位，正ordinal仍拒绝向更新窗口回退", async () => {
  for (const { type, ordinal } of [{ type: "agent_session", ordinal: 0 }, { type: "agent_session", ordinal: 51 }, { type: "assistant_chat", ordinal: 51 }] as const) {
    const initial = page(["a"]); initial.conversation.type = type; initial.history!.nextBefore = { ordinal: ordinal === 0 ? 0 : 50, id: "a" };
    const invalid = page(["z"]); invalid.conversation.type = type; invalid.history!.nextBefore = { ordinal, id: "z" };
    vi.mocked(getChatConversation).mockResolvedValueOnce(invalid);
    const hook = setup(initial);
    await act(async () => hook.result.current.loadOlder());
    await waitFor(() => expect(hook.result.current.error).toBeInstanceOf(Error));
    expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["a"]);
    hook.unmount();
  }
});
it("超过200个上下文Turn分组补事件，重试跳过已完成分组而不遗漏", async () => {
  const initial = page(["latest"]); initial.history!.eventsComplete = false;
  initial.turns = Array.from({ length: 201 }, (_, i) => ({ ...initial.turns![0], id: `turn-${i}` }));
  const first = { ...event(50), turnId: "turn-0" }, last = { ...event(60), turnId: "turn-99" };
  vi.mocked(getChatEventHistory).mockResolvedValueOnce({ events: [first], throughCursor: 100, hasMore: false })
    .mockRejectedValueOnce(new Error("last group offline"))
    .mockResolvedValueOnce({ events: [last], throughCursor: 100, hasMore: false });
  const hook = setup(initial);
  await waitFor(() => expect(hook.result.current.eventsError).toBeInstanceOf(Error));
  expect(hook.result.current.eventsIncomplete).toBe(true);
  act(() => hook.result.current.retryEvents());
  await waitFor(() => expect(hook.result.current.eventsIncomplete).toBe(false));
  expect(vi.mocked(getChatEventHistory).mock.calls.map(call => call[2].turnIds?.length)).toEqual([200, 1, 1]);
  expect(vi.mocked(getChatEventHistory).mock.calls.map(call => call[2].afterCursor)).toEqual([0, 0, 0]);
  expect(hook.result.current.detail?.events?.map(value => value.cursor)).toEqual([50, 60]);
  expect(chatEventCursor(hook.result.current.detail)).toBe(100);
});


it("单组中途失败保留已确认页cursor，重试不从0重读，SSE仍即时更新", async () => {
  const initial = page(["latest"]); initial.history!.eventsComplete = false;
  vi.mocked(getChatEventHistory).mockResolvedValueOnce({ events: [event(20)], throughCursor: 100, hasMore: true, nextCursor: 20 })
    .mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValueOnce({ events: [event(90)], throughCursor: 100, hasMore: false });
  const hook = setup(initial);
  await waitFor(() => expect(hook.result.current.eventsError).toBeInstanceOf(Error));
  expect(hook.result.current.detail?.events?.map(value => value.cursor)).toEqual([20]);
  act(() => hook.client.setQueryData<ChatConversationDetail>(["chat"], current => appendChatEvent(current!, event(150))));
  act(() => hook.result.current.retryEvents());
  await waitFor(() => expect(hook.result.current.eventsIncomplete).toBe(false));
  expect(getChatEventHistory).toHaveBeenLastCalledWith("ws", "chat", { throughCursor: 100, afterCursor: 20, turnIds: ["turn"], limit: 200 }, environment, expect.any(AbortSignal));
  expect(hook.result.current.detail?.events?.map(value => value.cursor)).toEqual([20, 90, 150]);
  expect(chatEventCursor(hook.result.current.detail)).toBe(150);
});

it("更早消息页事件失败及Activity隐藏后保留固定快照与进度，重试不重新取消息页", async () => {
  const older = page(["old"], 150); older.history!.eventsComplete = false; older.history!.hasOlderMessages = false;
  vi.mocked(getChatConversation).mockResolvedValue(older);
  vi.mocked(getChatEventHistory).mockResolvedValueOnce({ events: [event(120)], throughCursor: 150, hasMore: true, nextCursor: 120 })
    .mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValueOnce({ events: [event(130)], throughCursor: 150, hasMore: false });
  let hidden = false;
  const hook = setup(page(["latest"]), () => hidden);
  await act(async () => hook.result.current.loadOlder());
  expect(hook.result.current.error).toBeInstanceOf(Error);
  expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["latest"]);
  hidden = true; hook.rerender({ scope: "one" });
  hidden = false; hook.rerender({ scope: "one" });
  await act(async () => { await hook.result.current.retry(); });
  await waitFor(() => expect(hook.result.current.detail?.messages.map(value => value.id)).toEqual(["old", "latest"]));
  expect(getChatConversation).toHaveBeenCalledTimes(1);
  expect(getChatEventHistory).toHaveBeenLastCalledWith("ws", "chat", { throughCursor: 150, afterCursor: 120, turnIds: ["turn"], limit: 200 }, environment, expect.any(AbortSignal));
  expect(hook.result.current.detail?.events?.map(value => value.cursor)).toEqual([120, 130]);
  expect(chatEventCursor(hook.result.current.detail)).toBe(100);
});

it("scope切换取消旧补页，迟到结果不能覆盖新scope缓存", async () => {
  const initial = page(["latest"]); initial.history!.eventsComplete = false;
  let resolveOld!: (value: Awaited<ReturnType<typeof getChatEventHistory>>) => void;
  vi.mocked(getChatEventHistory).mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve; }))
    .mockResolvedValueOnce({ events: [event(90)], throughCursor: 100, hasMore: false });
  const hook = setup(initial);
  await waitFor(() => expect(getChatEventHistory).toHaveBeenCalledTimes(1));
  const signal = vi.mocked(getChatEventHistory).mock.calls[0][4]!;
  hook.rerender({ scope: "two" });
  await waitFor(() => expect(hook.result.current.eventsIncomplete).toBe(false));
  expect(signal.aborted).toBe(true);
  await act(async () => resolveOld({ events: [event(20)], throughCursor: 100, hasMore: false }));
  expect(hook.result.current.detail?.events?.map(value => value.cursor)).toEqual([90]);
});

it("相同snapshot的HTTP重查保留补页进度，不覆盖实时cursor和已读页", async () => {
  const initial = page(["latest"]); initial.history!.eventsComplete = false;
  vi.mocked(getChatEventHistory).mockResolvedValueOnce({ events: [event(20)], throughCursor: 100, hasMore: true, nextCursor: 20 })
    .mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValueOnce({ events: [event(90)], throughCursor: 100, hasMore: false });
  const hook = setup(initial);
  await waitFor(() => expect(hook.result.current.eventsError).toBeInstanceOf(Error));
  act(() => hook.client.setQueryData<ChatConversationDetail>(["chat"], current => mergeChatSnapshot(appendChatEvent(current!, event(150)), initial)));
  act(() => hook.result.current.retryEvents());
  await waitFor(() => expect(hook.result.current.eventsIncomplete).toBe(false));
  expect(getChatEventHistory).toHaveBeenLastCalledWith("ws", "chat", { throughCursor: 100, afterCursor: 20, turnIds: ["turn"], limit: 200 }, environment, expect.any(AbortSignal));
  expect(hook.result.current.detail?.events?.map(value => value.cursor)).toEqual([20, 90, 150]);
});

// @vitest-environment jsdom

import { afterEach, expect, it, vi } from "vitest";
import { getChatConversation, getChatEventHistory, HTTPClientError } from "./http-api";

function serve(data: unknown = {}) {
  const fetcher = vi.fn(async (_url: string, _init?: RequestInit) => new Response(JSON.stringify({ code: "ok", data }), { headers: { "Content-Type": "application/json" } }));
  vi.stubGlobal("fetch", fetcher);
  return fetcher;
}

afterEach(() => vi.unstubAllGlobals());

it("有界消息读取保留机器域、稳定游标和取消信号，旧调用仍使用完整接口", async () => {
  const fetcher = serve({ history: { version: 1, snapshotCursor: 120 } });
  const controller = new AbortController();
  const environment = { kind: "machine" as const, machineId: "machine-a" };
  await getChatConversation("workspace", "conversation", environment, { limit: 50, before: { ordinal: 9, id: "message/a" } }, controller.signal);
  const [input, init] = fetcher.mock.calls[0];
  const url = new URL(input, "http://console.test");
  expect(url.pathname).toBe("/api/v1/chat/conversation-page");
  expect(Object.fromEntries(url.searchParams)).toEqual({ workspaceId: "workspace", conversationId: "conversation", limit: "50", beforeOrdinal: "9", beforeMessageId: "message/a" });
  expect(init?.headers).toMatchObject({ "X-Fusion-Machine-ID": "machine-a" });
  expect(init?.signal).toBe(controller.signal);
  await getChatConversation("workspace", "conversation", environment);
  expect(fetcher.mock.calls[1][0]).toBe("/api/v1/chat/conversation-get?workspaceId=workspace&conversationId=conversation");
});

it.each([{ messageId: "old message" }, { turnId: "old turn" }])("旧来源定位通过明确的分页字段传输：%j", async locator => {
  const fetcher = serve();
  await getChatConversation("w", "c", undefined, locator);
  const url = new URL(fetcher.mock.calls[0][0], "http://console.test");
  expect(Object.fromEntries(url.searchParams)).toEqual({ workspaceId: "w", conversationId: "c", ...locator });
});

it("历史补读固定快照上界，轮次过滤使用重复参数并透传取消", async () => {
  const page = { events: [], throughCursor: 100, hasMore: false };
  const fetcher = serve(page);
  const controller = new AbortController();
  await expect(getChatEventHistory("w", "c", { afterCursor: 20, throughCursor: 100, limit: 128, turnIds: ["turn a", "turn/b"] }, { kind: "machine", machineId: "machine-b" }, controller.signal)).resolves.toEqual(page);
  const [input, init] = fetcher.mock.calls[0];
  const url = new URL(input, "http://console.test");
  expect(url.pathname).toBe("/api/v1/chat/event-history");
  expect(url.searchParams.getAll("turnIds")).toEqual(["turn a", "turn/b"]);
  expect(url.searchParams.get("afterCursor")).toBe("20");
  expect(url.searchParams.get("throughCursor")).toBe("100");
  expect(init?.headers).toMatchObject({ "X-Fusion-Machine-ID": "machine-b" });
  expect(init?.signal).toBe(controller.signal);
});

it("分页冲突保持原HTTP错误，不能伪装成空历史", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ code: "conflict", info: "snapshot expired", data: null }), { status: 409 })));
  await expect(getChatEventHistory("w", "c", { afterCursor: 0, throughCursor: 100 })).rejects.toBeInstanceOf(HTTPClientError);
});

it("显式空轮次集合在网络边界拒绝，避免序列化后变成读取全部", async () => {
  const fetcher = serve();
  await expect(getChatEventHistory("w", "c", { afterCursor: 0, throughCursor: 100, turnIds: [] })).rejects.toBeInstanceOf(HTTPClientError);
  expect(fetcher).not.toHaveBeenCalled();
});

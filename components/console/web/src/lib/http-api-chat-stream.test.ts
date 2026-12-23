// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TextDecoderStream } from "node:stream/web";
import { subscribeToChat, subscribeToTask } from "./http-api";

let stop: (() => void) | undefined;
beforeEach(() => { vi.spyOn(Math, "random").mockReturnValue(0.5); });
afterEach(() => { stop?.(); stop = undefined; vi.useRealTimers(); vi.unstubAllGlobals(); vi.restoreAllMocks(); });

it("跨块 CRLF、重复事件、续传游标和取消订阅", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("TextDecoderStream", TextDecoderStream);
  let controller!: ReadableStreamDefaultController<Uint8Array>;
  const body = new ReadableStream<Uint8Array>({ start(value) { controller = value; } });
  const fetcher = vi.fn().mockResolvedValue(new Response(body, { headers: { "Content-Type": "text/event-stream" } }));
  vi.stubGlobal("fetch", fetcher);
  const receive = vi.fn();
  const connection = vi.fn();
  stop = subscribeToChat("w", "c", 7, receive, vi.fn(), connection);
  await vi.advanceTimersByTimeAsync(0);
  const record = `data: ${JSON.stringify({ payload: { cursor: 8, type: "agent.acp" } })}\r\n\r\n`;
  const encoder = new TextEncoder();
  controller.enqueue(encoder.encode(record.slice(0, -1)));
  await vi.advanceTimersByTimeAsync(0);
  expect(receive).not.toHaveBeenCalled();
  controller.enqueue(encoder.encode(record.slice(-1) + record));
  await vi.advanceTimersByTimeAsync(0);
  expect(receive).toHaveBeenCalledTimes(1);
  expect(connection).toHaveBeenCalledWith(true);
  controller.close();
  fetcher.mockImplementation(() => new Promise(() => {}));
  await vi.advanceTimersByTimeAsync(1000);
  expect(fetcher).toHaveBeenCalledTimes(2);
  expect(fetcher.mock.calls[1][1].headers["Last-Event-ID"]).toBe("8");
  stop();
  expect(fetcher.mock.calls[1][1].signal.aborted).toBe(true);
});

it("拒绝伪装为成功响应的非事件页面，保持断线状态", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("login", { headers: { "Content-Type": "text/html" } })));
  const onError = vi.fn();
  const connection = vi.fn();
  stop = subscribeToChat("w", "c", 0, vi.fn(), onError, connection);
  await vi.advanceTimersByTimeAsync(0);
  expect(onError).toHaveBeenCalled();
  expect(connection).not.toHaveBeenCalledWith(true);
});


function eventStream(value = "") {
  return new Response(value, { headers: { "Content-Type": "text/event-stream" } });
}
function setupStream() {
  vi.useFakeTimers(); vi.stubGlobal("TextDecoderStream", TextDecoderStream);
  const fetcher = vi.fn(); vi.stubGlobal("fetch", fetcher);
  return fetcher;
}
it("HTTP 200 加立即 EOF 逐级退避并限制到 30 秒，取消清理等待", async () => {
  const fetcher = setupStream().mockImplementation(async () => eventStream());
  stop = subscribeToChat("w", "c", 3, vi.fn(), vi.fn()); await vi.advanceTimersByTimeAsync(0);
  for (const delay of [1_000, 2_000, 4_000, 8_000, 16_000, 30_000, 30_000]) {
    const calls = fetcher.mock.calls.length;
    await vi.advanceTimersByTimeAsync(delay - 1); expect(fetcher).toHaveBeenCalledTimes(calls);
    await vi.advanceTimersByTimeAsync(1); expect(fetcher).toHaveBeenCalledTimes(calls + 1);
  }
  const calls = fetcher.mock.calls.length; stop(); await vi.advanceTimersByTimeAsync(60_000);
  expect(fetcher).toHaveBeenCalledTimes(calls);
});
it("有效新事件重置退避，重复游标不能掩盖 EOF 风暴", async () => {
  const fetcher = setupStream().mockImplementation(async () => eventStream());
  const receive = vi.fn(); stop = subscribeToChat("w", "c", 7, receive, vi.fn());
  await vi.advanceTimersByTimeAsync(3_000); expect(fetcher).toHaveBeenCalledTimes(3);
  const record = `data: ${JSON.stringify({ payload: { cursor: 8, type: "agent.acp" } })}\n\n`;
  fetcher.mockImplementation(async () => eventStream(record));
  await vi.advanceTimersByTimeAsync(4_000); expect(receive).toHaveBeenCalledTimes(1);
  await vi.advanceTimersByTimeAsync(1_000); expect(fetcher).toHaveBeenCalledTimes(5);
  await vi.advanceTimersByTimeAsync(1_999); expect(fetcher).toHaveBeenCalledTimes(5);
  await vi.advanceTimersByTimeAsync(1); expect(fetcher).toHaveBeenCalledTimes(6);
  expect(receive).toHaveBeenCalledTimes(1);
  expect(fetcher.mock.calls[5][1].headers["Last-Event-ID"]).toBe("8");
});
it("稳定已建立的 SSE 连接 30 秒后恢复最短退避", async () => {
  const fetcher = setupStream().mockImplementation(async () => eventStream());
  stop = subscribeToChat("w", "c", 0, vi.fn(), vi.fn()); await vi.advanceTimersByTimeAsync(3_000);
  let controller!: ReadableStreamDefaultController<Uint8Array>;
  fetcher.mockResolvedValueOnce(new Response(new ReadableStream<Uint8Array>({ start(value) { controller = value; } }), { headers: { "Content-Type": "text/event-stream" } }));
  await vi.advanceTimersByTimeAsync(4_000); await vi.advanceTimersByTimeAsync(30_000);
  controller.close(); await vi.advanceTimersByTimeAsync(0);
  const calls = fetcher.mock.calls.length;
  await vi.advanceTimersByTimeAsync(999); expect(fetcher).toHaveBeenCalledTimes(calls);
  await vi.advanceTimersByTimeAsync(1); expect(fetcher).toHaveBeenCalledTimes(calls + 1);
});
it.each([401, 403])("HTTP %i 停止自动重连并保留错误入口", async status => {
  const fetcher = setupStream().mockImplementation(async () => new Response(JSON.stringify({ code: "forbidden", info: "denied" }), { status, headers: { "Content-Type": "application/json" } }));
  const onError = vi.fn(); stop = subscribeToChat("w", "c", 0, vi.fn(), onError);
  await vi.advanceTimersByTimeAsync(120_000);
  expect(fetcher).toHaveBeenCalledTimes(1); expect(onError).toHaveBeenCalledTimes(1);
});
it.each(["12", "120", "Thu, 01 Jan 2026 00:00:12 GMT"])("429 尊重 Retry-After %s", async retryAfter => {
  vi.useFakeTimers(); vi.setSystemTime(new Date("2026-01-01T00:00:00Z"));
  const fetcher = setupStream().mockImplementation(async () => new Response("{}", { status: 429, headers: { "Retry-After": retryAfter } }));
  stop = subscribeToChat("w", "c", 0, vi.fn(), vi.fn());
  await vi.advanceTimersByTimeAsync(retryAfter === "120" ? 119_999 : 11_999); expect(fetcher).toHaveBeenCalledTimes(1);
  await vi.advanceTimersByTimeAsync(1); expect(fetcher).toHaveBeenCalledTimes(2);
});
it("Task 持久游标续传，重连等待期间 shouldReconnect 变更仍可停止", async () => {
  const fetcher = setupStream(); let reconnect = true;
  const record = `data: ${JSON.stringify({ payload: { seq: 4, type: "task.changed" } })}\n\n`;
  fetcher.mockImplementation(async () => eventStream(record));
  const receive = vi.fn(); stop = subscribeToTask("w", "t", 3, receive, vi.fn(), vi.fn(), () => reconnect);
  await vi.advanceTimersByTimeAsync(1_000);
  expect(receive).toHaveBeenCalledTimes(1); expect(fetcher.mock.calls[1][1].headers["Last-Event-ID"]).toBe("4");
  reconnect = false; await vi.advanceTimersByTimeAsync(60_000); expect(fetcher).toHaveBeenCalledTimes(2);
});

it("取消正在等待数据的 reader 会回收流且不会再次重连", async () => {
  const fetcher = setupStream(); const cancel = vi.fn();
  fetcher.mockResolvedValueOnce(new Response(new ReadableStream<Uint8Array>({ cancel }), { headers: { "Content-Type": "text/event-stream" } }));
  const connection = vi.fn(); stop = subscribeToChat("w", "c", 0, vi.fn(), vi.fn(), connection);
  await vi.advanceTimersByTimeAsync(0); stop(); await vi.advanceTimersByTimeAsync(0);
  expect(cancel).toHaveBeenCalledTimes(1); expect(connection).toHaveBeenLastCalledWith(false);
  await vi.advanceTimersByTimeAsync(60_000); expect(fetcher).toHaveBeenCalledTimes(1);
});
it("jitter 在指数阶梯预算内变化", async () => {
  vi.mocked(Math.random).mockReturnValue(0);
  const fetcher = setupStream().mockImplementation(async () => eventStream());
  stop = subscribeToChat("w", "c", 0, vi.fn(), vi.fn()); await vi.advanceTimersByTimeAsync(0);
  await vi.advanceTimersByTimeAsync(799); expect(fetcher).toHaveBeenCalledTimes(1);
  vi.mocked(Math.random).mockReturnValue(1);
  await vi.advanceTimersByTimeAsync(1); expect(fetcher).toHaveBeenCalledTimes(2);
  await vi.advanceTimersByTimeAsync(2_399); expect(fetcher).toHaveBeenCalledTimes(2);
  await vi.advanceTimersByTimeAsync(1); expect(fetcher).toHaveBeenCalledTimes(3);
});

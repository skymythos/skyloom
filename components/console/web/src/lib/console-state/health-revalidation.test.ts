// @vitest-environment jsdom
import { QueryClient, QueryObserver, focusManager, onlineManager } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConsoleStateConnection } from "./connection";
import { InvalidationCoordinator } from "./invalidation-coordinator";
import { personalEnvironmentKey } from "./query-registry";

const encoder = new TextEncoder();
const key = personalEnvironmentKey("u");
let client: QueryClient;
let coordinator: InvalidationCoordinator;
let connection: ConsoleStateConnection;
let streams: ReadableStreamDefaultController<Uint8Array>[];
let read: ReturnType<typeof vi.fn<() => Promise<ReturnType<typeof environment>>>>;
let subscriptions: (() => void)[];
let visibility: DocumentVisibilityState;
let online: boolean;

function environment(checkedAt = new Date().toISOString()) {
  return [{ ready: true, generation: 1, status: "running", desiredState: "running", managedServices: [{ id: "workspace-api", health: { state: "healthy", checkedAt } }] }];
}
function ready(stream: ReadableStreamDefaultController<Uint8Array>) {
  const payload = { modes: { "environment.personal": "notification" }, versions: { "environment.personal": "1" } };
  stream.enqueue(encoder.encode(`id: state-1\nevent: state.ready\ndata: ${JSON.stringify({ eventId: "state-1", type: "state.ready", resourceId: "", revision: "1", payload })}\n\n`));
}
async function tick(ms = 0) { await vi.advanceTimersByTimeAsync(ms); }
function observe() {
  const observer = new QueryObserver(client, { queryKey: key, queryFn: () => coordinator.read(key, () => read()), retry: false, staleTime: Infinity });
  subscriptions.push(observer.subscribe(() => undefined));
}
async function start(count = 1) {
  for (let i = 0; i < count; i++) observe();
  connection.start(); await tick(1_001); read.mockClear();
}
async function keepAliveFor(ms: number) {
  for (let elapsed = 0; elapsed < ms; elapsed += 10_000) {
    streams.at(-1)!.enqueue(encoder.encode(": keep-alive\n\n"));
    await tick(Math.min(10_000, ms - elapsed));
  }
}
beforeEach(() => {
  vi.useFakeTimers(); vi.spyOn(Math, "random").mockReturnValue(0.5);
  visibility = "visible"; online = true; streams = []; subscriptions = [];
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => visibility });
  Object.defineProperty(navigator, "onLine", { configurable: true, get: () => online });
  onlineManager.setOnline(true); focusManager.setFocused(true);
  client = new QueryClient({ defaultOptions: { queries: { gcTime: Infinity, retry: false } } });
  coordinator = new InvalidationCoordinator(client, { userId: "u", workspaceId: "w" });
  connection = new ConsoleStateConnection(coordinator);
  read = vi.fn().mockImplementation(async () => environment());
  vi.stubGlobal("fetch", vi.fn(async () => new Response(new ReadableStream<Uint8Array>({ start(stream) { streams.push(stream); ready(stream); } }), { headers: { "Content-Type": "text/event-stream" } })));
});
afterEach(() => {
  connection.stop(); subscriptions.forEach(unsubscribe => unsubscribe()); client.clear();
  vi.restoreAllMocks(); vi.unstubAllGlobals(); vi.useRealTimers();
});

it("正常通知流只有 keepalive 也在健康 TTL 前刷新，多个 observer 共用一次 GET", async () => {
  await start(2); await keepAliveFor(40_000);
  expect(read).toHaveBeenCalledTimes(1);
  await keepAliveFor(60_000);
  expect(read).toHaveBeenCalledTimes(3);
  const checkedAt = client.getQueryData<ReturnType<typeof environment>>(key)![0].managedServices[0].health.checkedAt;
  expect(Date.now() - Date.parse(checkedAt)).toBeLessThan(45_000);
  expect(streams.length).toBeGreaterThan(1); // 正常轮换不能顺延健康快照的到期时间。
});

it("离线期间暂停，到期后恢复补读；撤权清理后不再读取", async () => {
  await start(); online = false; window.dispatchEvent(new Event("offline"));
  await tick(60_000); expect(read).not.toHaveBeenCalled();
  online = true; window.dispatchEvent(new Event("online")); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
  coordinator.revoke(); read.mockClear(); await tick(60_000);
  expect(read).not.toHaveBeenCalled();
});

it("过期响应或读取失败按 15 秒重试，不形成紧密循环", async () => {
  await start();
  const attempts: number[] = [];
  read.mockImplementation(async () => { attempts.push(Date.now()); throw new Error("temporary unavailable"); });
  await keepAliveFor(40_000); expect(read).toHaveBeenCalledTimes(1);
  await keepAliveFor(30_000);
  expect(attempts).toHaveLength(3);
  for (let index = 1; index < attempts.length; index++) {
    expect(attempts[index] - attempts[index - 1]).toBeGreaterThanOrEqual(15_000);
    expect(attempts[index] - attempts[index - 1]).toBeLessThanOrEqual(16_000);
  }
  read.mockResolvedValue(environment(new Date(Date.now() - 60_000).toISOString()));
  const before = read.mock.calls.length; await keepAliveFor(30_000);
  expect(read.mock.calls.length - before).toBe(2);
});

it("后台和无 active observer 时不刷新，前台恢复补读", async () => {
  await start(); visibility = "hidden"; document.dispatchEvent(new Event("visibilitychange"));
  await tick(60_000); expect(read).not.toHaveBeenCalled();
  visibility = "visible"; document.dispatchEvent(new Event("visibilitychange")); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
  subscriptions.forEach(unsubscribe => unsubscribe()); subscriptions = []; read.mockClear();
  await tick(60_000); expect(read).not.toHaveBeenCalled();
});

it("legacy 模式保留调用方刷新合同，不叠加健康定时读取", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(null, { status: 404 })));
  await start(); await tick(90_000); expect(read).not.toHaveBeenCalled();
});

it("到期和同批通知合并一次读取，在途通知保留尾拉", async () => {
  await start(2); await tick(29_999);
  let resolve: (data: ReturnType<typeof environment>) => void = () => undefined;
  read.mockImplementationOnce(() => new Promise(done => { resolve = done; }));
  coordinator.changed("environment.personal"); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
  coordinator.changed("environment.personal"); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
  resolve(environment()); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(2);
});

it("正常流切回 legacy 或停止后清除健康刷新计时器", async () => {
  await start();
  const payload = { modes: { "environment.personal": "legacy" } };
  streams.at(-1)!.enqueue(encoder.encode(`event: state.mode\ndata: ${JSON.stringify({ eventId: "mode-2", type: "state.mode", resourceId: "", revision: "1", payload })}\n\n`));
  await tick(40_000); expect(read).not.toHaveBeenCalled();
  expect(connection.snapshot.status).toBe("live");
  expect(connection.snapshot.modes["environment.personal"]).toBe("legacy");
  connection.stop(); await tick(40_000); expect(read).not.toHaveBeenCalled();
});

it("销毁活跃 scope 后清除计时器与缓存监听", async () => {
  await start(); connection.stop();
  client.setQueryData(key, environment(new Date(Date.now() - 60_000).toISOString()));
  await tick(90_000); expect(read).not.toHaveBeenCalled();
});

it("真实状态变化提前恢复退避读取，及时检查 unhealthy 或停止状态", async () => {
  await start(); read.mockRejectedValue(new Error("temporary unavailable"));
  await keepAliveFor(40_000); expect(read).toHaveBeenCalledTimes(1);
  online = false; window.dispatchEvent(new Event("offline")); await tick(1_000);
  online = true; window.dispatchEvent(new Event("online")); await tick();
  read.mockClear(); read.mockImplementation(async () => environment());
  coordinator.changed("environment.personal"); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
});

it("仅环境主题缓存变化会刷新健康重检，聊天与任务流式写入不重复重建计时器", async () => {
  await start();
  const refreshSpy = vi.spyOn(coordinator, "refreshHealthRevalidation");
  refreshSpy.mockClear();
  client.setQueryData(["chat", "w", "conversation-1"], { messages: [], events: [] });
  client.setQueryData(["tasks", "w"], []);
  expect(refreshSpy).not.toHaveBeenCalled();

  client.setQueryData(key, environment());
  expect(refreshSpy).toHaveBeenCalled();
});

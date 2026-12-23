// @vitest-environment jsdom
import { MemoryRouter } from "react-router-dom";
import { PersonalSetupNotice } from "./personal-setup-notice";
import { StrictMode } from "react";
import { act, cleanup, render, screen } from "@testing-library/react";
import { focusManager, onlineManager, QueryClient, QueryClientProvider, useQuery as useIdentityQuery } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConsoleStateNotice, ConsoleStateProvider, ConsoleStateVisibility, useConsoleInboxIdentity, useConsoleStateMutation, useConsoleStateQueryClient, useConsoleStateQuery } from "./console-state-provider";
import { AUTH_ME_QUERY_KEY, useCurrentIdentity } from "../lib/auth-api";
import { personalEnvironmentKey } from "../lib/console-state/query-registry";

vi.mock("../lib/http-api", () => ({ listDevelopmentEnvironments: (...args: string[]) => read(...args) }));
vi.mock("../lib/onboarding-readiness", () => ({ loadSetupReadiness: () => Promise.resolve({ "personal-git": true, "personal-llm": true }) }));
const encoder = new TextEncoder();
let streams: ReadableStreamDefaultController<Uint8Array>[];
let client: QueryClient;
type FetchFixture = (url: string, init: RequestInit) => Promise<Response>;
let fetchState: ReturnType<typeof vi.fn<FetchFixture>>;
let fetchIdentity: ReturnType<typeof vi.fn<FetchFixture>>;
let read: ReturnType<typeof vi.fn<(...args: string[]) => Promise<unknown>>>;
let visibility: DocumentVisibilityState;
let online: boolean;
let revision = "1";
const modes = { "environment.personal": "notification", "chat.conversations": "notification" };

function frame(type: string, payload: Record<string, unknown>, index = streams.length - 1, checkpoint = "checkpoint") {
  streams[index].enqueue(encoder.encode(`id: ${checkpoint}\nevent: ${type}\ndata: ${JSON.stringify({ eventId: checkpoint, type, resourceId: "", revision, payload })}\n\n`));
}
function ready(index = streams.length - 1) {
  frame("state.ready", { modes, versions: { "environment.personal": revision, "chat.conversations": revision } }, index);
}
async function tick(ms = 0) {
  await act(async () => { await vi.advanceTimersByTimeAsync(ms); });
}
function Environment({ variant = "old" }: { variant?: string }) {
  const query = useConsoleStateQuery({ queryKey: ["personal-development-environment", variant], queryFn: () => read(), retry: false, refetchInterval: 5_000 });
  return <output>{JSON.stringify(query.data)}</output>;
}
function Chat({ workspaceId }: { workspaceId: string }) {
  const query = useConsoleStateQuery({ queryKey: ["chat", workspaceId, "c"], queryFn: () => read(workspaceId), retry: false, refetchInterval: 5_000 });
  return <output>{JSON.stringify(query.data)}</output>;
}
const inboxKeys = ["coordination-inbox", "inbox-following"] as const;
const inboxKey = (kind: typeof inboxKeys[number], userId = "u", workspaceId = "w") => [kind, userId, workspaceId, "cloud"] as const;
const inboxReady = { modes: { "tasks.summary": "notification", "chat.conversations": "notification" }, versions: { "tasks.summary": "1", "chat.conversations": "1" }, epoch: "e1", topics: [] };
const inboxReads = (userId = "u", workspaceId = "w") => inboxKeys.map(kind => [kind, userId, workspaceId]);
const identity = (userId: string) => ({ userId, displayName: userId, isAdmin: false });
const identityResponse = (userId: string) => Response.json({ code: "ok", data: identity(userId) });

function InboxQueries({ userId = "u", workspaceId = "w", refetchInterval = false }: { userId?: string; workspaceId?: string; refetchInterval?: false | number }) {
  const inboxIdentity = useConsoleInboxIdentity();
  const options = { retry: false, staleTime: Infinity, refetchInterval, refetchOnReconnect: false, refetchOnWindowFocus: false } as const;
  const listKey = inboxKey("coordination-inbox", userId, workspaceId);
  const list = useConsoleStateQuery({ ...options, queryKey: listKey, queryFn: () => read("coordination-inbox", userId, workspaceId) });
  useConsoleStateQuery({ ...options, queryKey: inboxKey("inbox-following", userId, workspaceId), queryFn: () => read("inbox-following", userId, workspaceId) });
  return <output aria-busy={list.isFetching}>{inboxIdentity.canDisplay(listKey) ? `${userId}:${String(list.data ?? "")}` : inboxIdentity.status}</output>;
}
function mount(workspaceId = "w", userId = "u", children = <Environment />) {
  return render(<QueryClientProvider client={client}><ConsoleStateProvider userId={userId} workspaceId={workspaceId}>{children}</ConsoleStateProvider></QueryClientProvider>);
}
beforeEach(() => {
  localStorage.clear();
  vi.useFakeTimers(); vi.spyOn(Math, "random").mockReturnValue(0.5);
  streams = []; visibility = "visible"; online = true; revision = "1";
  onlineManager.setOnline(true); focusManager.setFocused(true);
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => visibility });
  Object.defineProperty(navigator, "onLine", { configurable: true, get: () => online });
  client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  read = vi.fn().mockResolvedValue("snapshot");
  fetchState = vi.fn<FetchFixture>().mockImplementation(() => Promise.resolve(new Response(new ReadableStream<Uint8Array>({ start(controller) { streams.push(controller); } }), { headers: { "Content-Type": "text/event-stream" } })));
  fetchIdentity = vi.fn<FetchFixture>(async () => identityResponse("u"));
  vi.stubGlobal("fetch", ((url, init) => url === "/api/v1/auth/me" ? fetchIdentity(url, init) : fetchState(url, init)) satisfies FetchFixture);
});
afterEach(() => { cleanup(); client.clear(); vi.restoreAllMocks(); vi.unstubAllGlobals(); vi.useRealTimers(); });

it("共享环境 key；ready 后空闲和正常轮换不发业务 GET", async () => {
  mount("w", "u", <><Environment /><Environment variant="user" /></>);
  await tick(); ready(); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(2); // 首次快照与 ready 对账允许一次补拉。
  read.mockClear();
  for (let i = 0; i < 3; i++) { streams.at(-1)!.enqueue(encoder.encode(": keep-alive\n\n")); await tick(15_000); }
  streams.at(-1)!.enqueue(encoder.encode(": keep-alive\n\n")); await tick(5_000);
  expect(fetchState).toHaveBeenCalledTimes(2);
  expect(new Headers(fetchState.mock.calls[1][1].headers).get("Last-Event-ID")).toBe("checkpoint");
  ready(); await tick(1_001);
  expect(read).not.toHaveBeenCalled();
  expect(client.getQueryCache().findAll({ queryKey: ["personal-development-environment"] })).toHaveLength(1);
});
it("100 条同 key 通知合并，GET 期间再通知必尾拉", async () => {
  mount(); await tick(); ready(); await tick(1_001); read.mockClear();
  let resolve: (value: string) => void = () => undefined;
  read.mockImplementationOnce(() => new Promise<string>(done => { resolve = done; }));
  for (let i = 0; i < 100; i++) frame("state.changed", { topic: "environment.personal" });
  await tick(1_001); expect(read).toHaveBeenCalledTimes(1);
  frame("state.changed", { topic: "environment.personal" }); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
  await act(async () => { resolve("old"); }); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(2);
});
it("初次 GET 未结束时 ready 不丢失尾部刷新", async () => {
  let resolve: (value: string) => void = () => undefined;
  read.mockImplementationOnce(() => new Promise<string>(done => { resolve = done; }));
  mount(); await tick(); ready(); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
  await act(async () => resolve("before-ready")); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(2);
});
it("切 Workspace 拒绝旧 GET，旧缓存不能在取消后复活", async () => {
  let resolve: (value: string) => void = () => undefined;
  read.mockImplementationOnce(() => new Promise<string>(done => { resolve = done; }));
  const view = mount("a", "u", <Chat workspaceId="a" />); await tick();
  view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId="u" workspaceId="b"><Chat workspaceId="b" /></ConsoleStateProvider></QueryClientProvider>);
  await tick(); await act(async () => resolve("old-a")); await tick();
  expect(client.getQueryData(["chat", "a", "c"])).toBeUndefined();
  expect(client.getQueryData(["chat", "b", "c"])).toBe("snapshot");
});
it.each(["退出", "撤权"])("重开浏览器后未打开聊天页，%s仍清除已保存的模型选择", async action => {
  const key = 'fusion:chat-model:["u","w"]:unopened';
  const other = 'fusion:chat-model:["other","w"]:unopened';
  const model = JSON.stringify({ gatewayId: "gateway", model: "deepseek" });
  localStorage.setItem(key, model); localStorage.setItem(other, model);
  const view = mount("w", "u", <span>其他页面</span>);
  await tick(); ready(); await tick(1_001);
  expect(localStorage.getItem(key)).toBe(model);
  if (action === "撤权") { frame("state.access-revoked", { scope: "user" }); await tick(); }
  else view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId="" workspaceId="w"><span>已退出</span></ConsoleStateProvider></QueryClientProvider>);
  expect(localStorage.getItem(key)).toBeNull();
  expect(localStorage.getItem(other)).toBe(model);
});

it("撤权立即清缓存并拒绝在途响应", async () => {
  mount(); await tick(); ready(); await tick(1_001);
  let resolve: (value: string) => void = () => undefined;
  read.mockImplementationOnce(() => new Promise<string>(done => { resolve = done; }));
  frame("state.changed", { topic: "environment.personal" }); await tick(1_001);
  frame("state.access-revoked", { scope: "user" }); await tick();
  await act(async () => resolve("old")); await tick(10_000);
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBeUndefined();
  expect(fetchState).toHaveBeenCalledTimes(1);
});
it("断线重连按变化 topic 恢复且停止固定轮询", async () => {
  mount(); await tick(); ready(); await tick(1_001); read.mockClear();
  streams[0].error(new Error("lost")); await tick(1_001); expect(fetchState).toHaveBeenCalledTimes(2);
  revision = "2"; ready(); await tick(1_001); expect(read).toHaveBeenCalledTimes(1);
  read.mockClear(); await tick(10_000); expect(read).not.toHaveBeenCalled();
  expect(fetchIdentity).not.toHaveBeenCalled();
});
it("混合收件箱合并来源通知与重同步，并且按 User 与 Workspace 隔离", async () => {
  const otherKeys = inboxKeys.flatMap(kind => [inboxKey(kind, "u", "other"), inboxKey(kind, "other", "w")]);
  for (const key of otherKeys) client.setQueryData(key, "other-scope");
  mount("w", "u", <><InboxQueries /><InboxQueries workspaceId="other" /><InboxQueries userId="other" /></>);
  await tick(); frame("state.ready", inboxReady); await tick(1_001);
  expect(read.mock.calls).toEqual(inboxReads());
  read.mockClear();
  frame("state.resync", { topics: ["environment.personal"], epoch: "e1" }); await tick(1_001);
  expect(read).not.toHaveBeenCalled();
  frame("state.changed", { topic: "chat.conversations" }); await tick(1_001);
  expect(read.mock.calls).toEqual(inboxReads());
  read.mockClear();
  frame("state.changed", { topic: "tasks.summary" });
  frame("state.resync", { topics: ["tasks.summary", "chat.conversations"], epoch: "e1" });
  await tick(1_001);
  expect(read.mock.calls).toEqual(inboxReads());
  for (const key of otherKeys) {
    expect(client.getQueryData(key)).toBe("other-scope");
    expect(client.getQueryState(key)?.isInvalidated).toBe(false);
  }
  read.mockClear();
  frame("state.resync", { topics: ["environment.personal"], epoch: "e2" }); await tick(1_001);
  expect(read.mock.calls).toEqual(inboxReads());
});
it.each([["u", "other"], ["other", "w"]])("收件箱切至 User %s / Workspace %s 后拒绝旧身份响应", async (userId, workspaceId) => {
  const complete: Array<(value: string) => void> = [];
  read.mockImplementation((_kind, user, workspace) => user === "u" && workspace === "w" ? new Promise(resolve => { complete.push(resolve); }) : Promise.resolve("current"));
  const view = mount("w", "u", <InboxQueries />); await tick();
  expect(read.mock.calls).toEqual(inboxReads());
  view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId={userId} workspaceId={workspaceId}><InboxQueries userId={userId} workspaceId={workspaceId} /></ConsoleStateProvider></QueryClientProvider>);
  await tick();
  await act(async () => { for (const resolve of complete) resolve("old-scope"); });
  frame("state.ready", inboxReady); await tick(1_001);
  expect(read.mock.calls).toEqual([...inboxReads(), ...inboxReads(userId, workspaceId)]);
  for (const kind of inboxKeys) {
    expect(client.getQueryData(inboxKey(kind))).toBeUndefined();
    expect(client.getQueryData(inboxKey(kind, userId, workspaceId))).toBe("current");
  }
});
it("收件箱断线后确认身份，空 topics 的首个 ready 补查并丢弃断线前请求", async () => {
  let resolve: (value: string) => void = () => undefined;
  read.mockImplementationOnce(() => new Promise<string>(done => { resolve = done; }));
  mount("w", "u", <InboxQueries />); await tick(); frame("state.ready", inboxReady); await tick(1_001);
  expect(read.mock.calls).toEqual(inboxReads());
  read.mockClear(); streams[0].error(new Error("lost")); await tick(1_001);
  expect(fetchState).toHaveBeenCalledTimes(2);
  frame("state.ready", inboxReady); await tick(1_001);
  expect(read.mock.calls).toEqual(inboxReads());
  expect(fetchIdentity).toHaveBeenCalledTimes(1);
  expect(fetchIdentity.mock.calls[0]?.[1].cache).toBe("no-store");
  await act(async () => resolve("old-window")); await tick(1_001);
  expect(read.mock.calls).toEqual(inboxReads());
  expect(client.getQueryData(inboxKey("coordination-inbox"))).toBe("snapshot");
  read.mockClear(); frame("state.ready", inboxReady); await tick(1_001);
  expect(read).not.toHaveBeenCalled();
  expect(fetchIdentity).toHaveBeenCalledTimes(1);
});
it("收件箱同工作区换 Cookie 后，复验前隐藏 A 数据并拒绝旧请求，复验成功后切至 B", async () => {
  let resolveIdentity: (value: Response) => void = () => undefined;
  let resolveOld: (value: string) => void = () => undefined;
  fetchIdentity.mockImplementationOnce(() => new Promise<Response>(done => { resolveIdentity = done; }));
  client.setQueryData(AUTH_ME_QUERY_KEY, identity("A"));
  function IdentityBoundary() {
    const current = useCurrentIdentity();
    const userId = current.data?.userId ?? "";
    return <ConsoleStateProvider userId={userId} workspaceId="w">{userId && <InboxQueries userId={userId} refetchInterval={5_000} />}</ConsoleStateProvider>;
  }
  render(<QueryClientProvider client={client}><IdentityBoundary /></QueryClientProvider>);
  await tick(); frame("state.ready", inboxReady); await tick(1_001);
  expect(screen.getByText("A:snapshot")).toBeDefined();
  expect(fetchIdentity).not.toHaveBeenCalled();
  read.mockImplementationOnce(() => new Promise<string>(done => { resolveOld = done; }));
  frame("state.changed", { topic: "tasks.summary" }); await tick(1_001);
  read.mockClear(); streams[0].error(new Error("lost")); await tick(1_001);
  expect(screen.queryByText("A:snapshot")).toBeNull();
  expect(screen.getByText("checking")).toBeDefined();
  frame("state.ready", inboxReady); await tick();
  void client.getQueryCache().find({ queryKey: inboxKey("coordination-inbox", "A"), exact: true })?.fetch().catch(() => undefined);
  frame("state.changed", { topic: "chat.conversations" }); await tick(10_000);
  expect(fetchIdentity).toHaveBeenCalledTimes(1);
  expect(read).not.toHaveBeenCalled();
  await act(async () => resolveIdentity(identityResponse("B"))); await tick(1_001);
  await tick(1);
  expect(client.getQueryData(AUTH_ME_QUERY_KEY)).toEqual(identity("B"));
  expect(screen.getByText("B:snapshot")).toBeDefined();
  expect(read.mock.calls).toEqual(inboxReads("B"));
  await act(async () => resolveOld("late-A")); await tick();
  for (const kind of inboxKeys) expect(client.getQueryData(inboxKey(kind, "A"))).toBeUndefined();
});
it("收件箱身份复验暂时失败时，其他主题保持读取，复验恢复后再补查", async () => {
  const payload = { ...inboxReady, modes: { ...inboxReady.modes, "environment.personal": "notification" } };
  mount("w", "u", <><InboxQueries /><Environment /></>); await tick(); frame("state.ready", payload); await tick(1_001);
  fetchIdentity.mockResolvedValueOnce(Response.json({ code: "unavailable" }, { status: 503 }));
  read.mockClear(); streams[0].error(new Error("lost")); await tick(1_001);
  frame("state.ready", payload); await tick();
  expect(screen.getByText("unavailable")).toBeDefined();
  expect(screen.queryByText("u:snapshot")).toBeNull();
  frame("state.changed", { topic: "environment.personal" }); await tick(1_001);
  expect(read.mock.calls).toEqual([[]]);
  await tick(5_001);
  expect(fetchIdentity).toHaveBeenCalledTimes(2);
  expect(screen.getByText("u:snapshot")).toBeDefined();
  expect(read.mock.calls).toEqual([[], ...inboxReads()]);
});
it("切工作区时取消旧收件箱身份复验，忽略迟到的身份结果", async () => {
  let resolveIdentity: (value: Response) => void = () => undefined;
  fetchIdentity.mockImplementationOnce(() => new Promise<Response>(done => { resolveIdentity = done; }));
  client.setQueryData(AUTH_ME_QUERY_KEY, identity("u"));
  const view = mount("w", "u", <InboxQueries />); await tick(); frame("state.ready", inboxReady); await tick(1_001);
  streams[0].error(new Error("lost")); await tick(1_001);
  frame("state.ready", inboxReady); await tick();
  const signal = fetchIdentity.mock.calls[0]?.[1].signal as AbortSignal;
  expect(signal.aborted).toBe(false);
  view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId="u" workspaceId="other"><InboxQueries workspaceId="other" /></ConsoleStateProvider></QueryClientProvider>);
  await tick(1_001);
  expect(signal.aborted).toBe(true);
  await act(async () => resolveIdentity(identityResponse("B"))); await tick();
  expect(client.getQueryData(AUTH_ME_QUERY_KEY)).toEqual(identity("u"));
  for (const kind of inboxKeys) {
    expect(client.getQueryData(inboxKey(kind))).toBeUndefined();
    expect(client.getQueryData(inboxKey(kind, "u", "other"))).toBe("snapshot");
  }
});
it("收件箱派生查询的定期连接轮换不额外读取", async () => {
  mount("w", "u", <InboxQueries />); await tick(); frame("state.ready", inboxReady); await tick(1_001);
  expect(read.mock.calls).toEqual(inboxReads());
  read.mockClear();
  for (let i = 0; i < 5; i++) {
    streams.at(-1)!.enqueue(encoder.encode(": keep-alive\n\n"));
    await tick(10_000);
  }
  expect(fetchState).toHaveBeenCalledTimes(2);
  frame("state.ready", inboxReady); await tick(1_001);
  expect(read).not.toHaveBeenCalled();
  expect(fetchIdentity).not.toHaveBeenCalled();
});
it.each(["offline", "suspended"])("收件箱在 %s 暂停轮询，恢复握手补查", async status => {
  mount("w", "u", <InboxQueries refetchInterval={45_000} />); await tick(); frame("state.ready", inboxReady); await tick(1_001);
  read.mockClear();
  if (status === "offline") { online = false; window.dispatchEvent(new Event("offline")); }
  else { visibility = "hidden"; document.dispatchEvent(new Event("visibilitychange")); }
  await tick(60_000);
  expect(read).not.toHaveBeenCalled();
  expect(fetchState).toHaveBeenCalledTimes(1);
  if (status === "offline") { online = true; window.dispatchEvent(new Event("online")); }
  else { visibility = "visible"; document.dispatchEvent(new Event("visibilitychange")); }
  await tick(); expect(fetchState).toHaveBeenCalledTimes(2);
  frame("state.ready", inboxReady); await tick(1_001);
  expect(read.mock.calls).toEqual(inboxReads());
  expect(fetchIdentity).toHaveBeenCalledTimes(1);
});
it.each(["notification", "legacy"])("收件箱混合来源在 %s 模式保留轮询并尊重观察者可见性", async mode => {
  if (mode === "legacy") fetchState.mockResolvedValueOnce(new Response(null, { status: 404 }));
  const contents = (visible: boolean) => <ConsoleStateVisibility visible={visible}><InboxQueries refetchInterval={5_000} /></ConsoleStateVisibility>;
  const view = mount("w", "u", contents(true)); await tick();
  if (mode === "notification") frame("state.ready", inboxReady);
  await tick(5_001);
  expect(read.mock.calls).toEqual([...inboxReads(), ...inboxReads()]);
  read.mockClear();
  view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId="u" workspaceId="w">{contents(false)}</ConsoleStateProvider></QueryClientProvider>);
  if (mode === "notification") frame("state.changed", { topic: "chat.conversations" });
  await tick(10_000); expect(read).not.toHaveBeenCalled();
});
it.each(["legacy", "incompatible"])("%s 状态流的收件箱离线后恢复轮询", async mode => {
  fetchState.mockResolvedValueOnce(mode === "legacy" ? new Response(null, { status: 404 }) : new Response("unsupported"));
  mount("w", "u", <InboxQueries refetchInterval={5_000} />); await tick(5_001);
  expect(read.mock.calls).toEqual([...inboxReads(), ...inboxReads()]);
  read.mockClear();
  online = false; window.dispatchEvent(new Event("offline")); await tick(60_000);
  expect(read).not.toHaveBeenCalled();
  visibility = "hidden"; document.dispatchEvent(new Event("visibilitychange"));
  online = true; window.dispatchEvent(new Event("online")); await tick(5_001);
  expect(read).not.toHaveBeenCalled();
  visibility = "visible"; document.dispatchEvent(new Event("visibilitychange")); await tick(1_001);
  expect(read.mock.calls).toEqual(inboxReads());
  expect(fetchIdentity).toHaveBeenCalledTimes(1);
  await tick(5_001);
  expect(read.mock.calls).toEqual([...inboxReads(), ...inboxReads()]);
  expect(fetchIdentity).toHaveBeenCalledTimes(1);
  expect(fetchState).toHaveBeenCalledTimes(1);
});
it.each(["workspace", "stream-403", "query-403"])("收件箱在 %s 撤权清缓存，迟到的来源响应不能复活", async reason => {
  mount("w", "u", <InboxQueries refetchInterval={5_000} />); await tick(); frame("state.ready", inboxReady); await tick(1_001);
  const otherKeys = inboxKeys.flatMap(kind => [inboxKey(kind, "u", "other"), inboxKey(kind, "other", "w")]);
  for (const key of otherKeys) client.setQueryData(key, "other-scope");
  let resolve: (value: string) => void = () => undefined;
  let reject: (error: unknown) => void = () => undefined;
  read.mockImplementationOnce(() => new Promise<string>(done => { resolve = done; }));
  read.mockImplementationOnce(() => new Promise<string>((_done, fail) => { reject = fail; }));
  frame("state.changed", { topic: "tasks.summary" }); await tick(1_001);
  if (reason === "workspace") frame("state.access-revoked", { scope: "workspace" });
  else if (reason === "stream-403") {
    fetchState.mockResolvedValueOnce(new Response(null, { status: 403 }));
    streams[0].error(new Error("lost")); await tick(1_001);
  } else await act(async () => reject(Object.assign(new Error("forbidden"), { status: 403 })));
  await tick(); await act(async () => resolve("late-source"));
  read.mockClear(); await tick(12_000);
  for (const kind of inboxKeys) expect(client.getQueryData(inboxKey(kind))).toBeUndefined();
  if (reason === "workspace") for (const key of otherKeys) expect(client.getQueryData(key)).toBe("other-scope");
  expect(read).not.toHaveBeenCalled();
});
it("隐藏 30 秒后暂停，恢复重新握手；CSS hidden observer 不读取", async () => {
  const view = mount("w", "u", <ConsoleStateVisibility visible={false}><Environment /></ConsoleStateVisibility>);
  await tick(); ready(); await tick(1_001); expect(read).not.toHaveBeenCalled();
  view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId="u" workspaceId="w"><ConsoleStateVisibility visible><Environment /></ConsoleStateVisibility></ConsoleStateProvider></QueryClientProvider>);
  await tick(1_001); expect(read).toHaveBeenCalled();
  visibility = "hidden"; document.dispatchEvent(new Event("visibilitychange"));
  await tick(30_001); const calls = fetchState.mock.calls.length;
  await tick(40_000); expect(fetchState).toHaveBeenCalledTimes(calls);
  visibility = "visible"; document.dispatchEvent(new Event("visibilitychange")); await tick();
  expect(fetchState).toHaveBeenCalledTimes(calls + 1);
});
it("失联 30 秒后只由一个 30 秒降级调度器读取动态查询，离线暂停", async () => {
  mount(); await tick(); ready(); await tick(1_001);
  fetchState.mockRejectedValue(new Error("unavailable")); streams[0].error(new Error("lost"));
  await tick(30_001); read.mockClear(); await tick(29_000); expect(read).not.toHaveBeenCalled();
  await tick(1_201); expect(read).toHaveBeenCalledTimes(1);
  online = false; window.dispatchEvent(new Event("offline")); await tick(); read.mockClear();
  await tick(60_000); expect(read).not.toHaveBeenCalled();
});
it("404 恢复 legacy；401 停止并清除查询", async () => {
  fetchState.mockResolvedValueOnce(new Response(null, { status: 404 })); mount(); await tick(5_001);
  expect(read).toHaveBeenCalledTimes(2); expect(fetchState).toHaveBeenCalledTimes(1);
  cleanup(); client.clear(); read.mockClear();
  fetchState.mockResolvedValueOnce(new Response(null, { status: 401 })); mount(); await tick(20_000);
  expect(fetchState).toHaveBeenCalledTimes(2); expect(client.getQueryData(personalEnvironmentKey("u"))).toBeUndefined();
});
it("旧 scope mutation 成功不执行写缓存回调", async () => {
  let resolve: (value: string) => void = () => undefined;
  const commit = vi.fn(); let invoke: () => void = () => undefined;
  function Mutation() {
    const mutation = useConsoleStateMutation({ mutationFn: () => new Promise<string>(done => { resolve = done; }), onSuccess: commit });
    invoke = () => mutation.mutate(undefined); return null;
  }
  const view = mount("a", "u", <Mutation />); await tick(); act(invoke); await tick();
  view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId="u" workspaceId="b"><Mutation /></ConsoleStateProvider></QueryClientProvider>);
  await act(async () => resolve("old")); await tick(); expect(commit).not.toHaveBeenCalled();
});
it("延迟 mode 帧不能越过本连接轮换恢复通知租期", async () => {
  mount(); await tick(); ready(); await tick(1_001); read.mockClear();
  await tick(14_000); streams[0].enqueue(encoder.encode(": keep-alive\n\n"));
  await tick(15_000); streams[0].enqueue(encoder.encode(": keep-alive\n\n"));
  await tick(10_000); frame("state.mode", { modes }); await tick();
  fetchState.mockImplementationOnce(() => new Promise(() => undefined));
  await tick(10_000); expect(fetchState).toHaveBeenCalledTimes(2);
  // 新连接尚未握手，旧 mode 不能续租；集中恢复仍阻止短周期轮询。
  await tick(5_001); expect(read).not.toHaveBeenCalled();
});
it("批量 topic 失效与本地 Command 共用合并窗", async () => {
  let invalidate: () => void = () => undefined;
  function LocalCommand() {
    const client = useConsoleStateQueryClient();
    invalidate = () => { void client.invalidateQueries({ queryKey: ["personal-development-environment"] }); };
    return <Environment />;
  }
  mount("w", "u", <LocalCommand />); await tick(); ready(); await tick(1_001); read.mockClear();
  act(invalidate); frame("state.resync", { topics: ["environment.personal", "chat.conversations"], versions: { "environment.personal": "2", "chat.conversations": "1" } });
  await tick(1_001); expect(read).toHaveBeenCalledTimes(1);
});
it("StrictMode 的 effect 重建仍可收到通知和读取", async () => {
  render(<StrictMode><QueryClientProvider client={client}><ConsoleStateProvider userId="u" workspaceId="w"><Environment /></ConsoleStateProvider></QueryClientProvider></StrictMode>);
  await tick(); ready(); await tick(1_001); read.mockClear();
  frame("state.changed", { topic: "environment.personal" }); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
});

it("真实配置提示与 Shell 环境观察者共享同一通知和 GET", async () => {
  read.mockResolvedValue([]);
  mount("w", "u", <MemoryRouter><PersonalSetupNotice userId="u" workspaceId="w" /><Environment /></MemoryRouter>);
  await tick(); ready(); await tick(1_001); expect(read).toHaveBeenCalledTimes(2);
  read.mockClear(); frame("state.changed", { topic: "environment.personal" }); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
});
it("mode 升级补拉；已退役配置 epoch 的延迟帧不能重新启用通知", async () => {
  mount(); await tick(); frame("state.ready", { configEpoch: "old", modes: { "environment.personal": "legacy" }, versions: {} }); await tick(); read.mockClear();
  frame("state.mode", { configEpoch: "new", modes: { "environment.personal": "notification" } }); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1); read.mockClear();
  frame("state.mode", { configEpoch: "newer", modes: { "environment.personal": "legacy" } }); await tick();
  frame("state.mode", { configEpoch: "new", modes: { "environment.personal": "notification" } }); await tick(5_001);
  expect(read).toHaveBeenCalledTimes(1);
});

it("ready 使用服务端 topics；epoch 变化即使版本相同仍补快照", async () => {
  mount(); await tick();
  const payload = { epoch: "e1", configEpoch: "config", modes, versions: { "environment.personal": "1", "chat.conversations": "1" }, topics: ["environment.personal"] };
  frame("state.ready", payload); await tick(1_001); read.mockClear();
  frame("state.ready", payload); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1); read.mockClear();
  frame("state.ready", { ...payload, epoch: "e2", topics: [] }); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
});
it.each(["state.changed", "state.resync"])("%s 的完整能力快照立即撤销通知模式", async type => {
  mount(); await tick(); ready(); await tick(1_001); read.mockClear();
  frame(type, { topics: ["environment.personal"], versions: { "environment.personal": "2" }, configEpoch: "rollback", modes: { "environment.personal": "legacy", "chat.conversations": "notification" } });
  await tick(1_001); expect(read).toHaveBeenCalledTimes(1);
  read.mockClear(); await tick(5_001); expect(read).toHaveBeenCalledTimes(1);
});
it("已覆盖 topic 的重连等待不重启 5 秒轮询，30 秒后统一降级", async () => {
  mount(); await tick(); ready(); await tick(1_001); read.mockClear();
  fetchState.mockRejectedValue(new Error("unavailable")); streams[0].error(new Error("lost"));
  await tick(29_000); expect(read).not.toHaveBeenCalled();
  await tick(30_000); expect(read).not.toHaveBeenCalled();
  await tick(1_201); expect(read).toHaveBeenCalledTimes(1);
});
it("已覆盖 topic 重连收到 404 才恢复原轮询", async () => {
  mount(); await tick(); ready(); await tick(1_001); read.mockClear();
  fetchState.mockResolvedValueOnce(new Response(null, { status: 404 })); streams[0].error(new Error("lost"));
  await tick(1_001); expect(read).not.toHaveBeenCalled();
  await tick(5_001); expect(read).toHaveBeenCalledTimes(1);
});

it("异步 auth/me 从空身份进入真实用户不会清除新 scope 查询", async () => {
  let resolveIdentity: (value: { userId: string }) => void = () => undefined;
  function IdentityBoundary() {
    const identity = useIdentityQuery({ queryKey: ["auth", "me"], queryFn: () => new Promise<{ userId: string }>(resolve => { resolveIdentity = resolve; }), retry: false, staleTime: Infinity });
    return <ConsoleStateProvider userId={identity.data?.userId ?? ""} workspaceId="w">{identity.data && <Environment />}</ConsoleStateProvider>;
  }
  render(<QueryClientProvider client={client}><IdentityBoundary /></QueryClientProvider>);
  await tick(); expect(fetchState).not.toHaveBeenCalled();
  await act(async () => resolveIdentity({ userId: "u" })); await tick();
  expect(client.getQueryCache().find({ queryKey: personalEnvironmentKey("u"), exact: true })).toBeDefined();
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBe("snapshot");
  ready(); await tick(1_001); read.mockClear();
  frame("state.changed", { topic: "environment.personal" }); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1);
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBe("snapshot");
});
it("租约不被重连延长；到期配置只补拉一次并明确显示降级", async () => {
  function Configuration() {
    useConsoleStateQuery({ queryKey: ["chat-projects", "w"], queryFn: () => read("configuration"), refetchInterval: 5_000, retry: false });
    return null;
  }
  mount("w", "u", <><Environment /><Configuration /><ConsoleStateNotice /></>); await tick();
  frame("state.ready", { modes: { ...modes, "chat.projects": "notification" }, versions: { "environment.personal": "1", "chat.projects": "1" } });
  await tick(1_001); read.mockClear();
  await tick(14_000); streams[0].enqueue(encoder.encode(": keep-alive\n\n"));
  await tick(15_000); streams[0].enqueue(encoder.encode(": keep-alive\n\n"));
  await tick(15_000); streams[0].enqueue(encoder.encode(": keep-alive\n\n"));
  fetchState.mockImplementationOnce(() => new Promise(() => undefined));
  await tick(10_000); expect(read).not.toHaveBeenCalled();
  await tick(5_201);
  expect(read.mock.calls.filter(args => args[0] === "configuration")).toHaveLength(1);
  expect(screen.getByText("同步暂不可用，数据可能延迟。").getAttribute("role")).toBe("status");
  await tick(30_000);
  expect(read.mock.calls.filter(args => args[0] === "configuration")).toHaveLength(1);
});
it("同工作区真实账号 A 切 B 不显示 A 数据，新查询保留在缓存并接受通知", async () => {
  const seen: Array<{ userId: string; chat: unknown; environment: unknown }> = [];
  const pending: Array<{ kind: string; resolve: (value: unknown) => void }> = [];
  read.mockImplementation((userId, kind = "chat") => userId === "A" ? Promise.resolve(`A:${kind}`) : new Promise(resolve => { pending.push({ kind, resolve }); }));
  function ScopedQueries({ userId }: { userId: string }) {
    const chat = useConsoleStateQuery({ queryKey: ["chat", "w", "same"], queryFn: () => read(userId), staleTime: Infinity, retry: false });
    const environment = useConsoleStateQuery({ queryKey: ["personal-development-environment"], queryFn: () => read(userId, "environment"), staleTime: Infinity, retry: false });
    seen.push({ userId, chat: chat.data, environment: environment.data });
    return <output>{JSON.stringify([chat.data, environment.data])}</output>;
  }
  function IdentityBoundary() {
    const identity = useIdentityQuery({ queryKey: ["auth", "me"], queryFn: async () => ({ userId: "A" }), staleTime: Infinity });
    return <ConsoleStateProvider userId={identity.data?.userId ?? ""} workspaceId="w">{identity.data && <ScopedQueries userId={identity.data.userId} />}</ConsoleStateProvider>;
  }
  client.setQueryData(["auth", "me"], { userId: "A" });
  render(<QueryClientProvider client={client}><IdentityBoundary /></QueryClientProvider>); await tick();
  ready(); await tick(1_001);
  expect(client.getQueryData(["chat", "w", "same"])).toBe("A:chat");
  const removedNewUserQueries: unknown[] = [];
  const unsubscribe = client.getQueryCache().subscribe(event => {
    if (event.type === "removed" && event.query.queryKey[0] === "personal-development-environment" && event.query.queryKey[1] === "B") removedNewUserQueries.push(event.query.queryKey);
  });
  act(() => { client.setQueryData(["auth", "me"], { userId: "B" }); }); await tick();
  unsubscribe();
  expect(removedNewUserQueries).toEqual([]);
  expect(seen.filter(value => value.userId === "B").every(value => value.chat !== "A:chat" && value.environment !== "A:environment")).toBe(true);
  expect(client.getQueryCache().find({ queryKey: ["chat", "w", "same"], exact: true })).toBeDefined();
  expect(client.getQueryCache().find({ queryKey: personalEnvironmentKey("B"), exact: true })).toBeDefined();
  await act(async () => { for (const request of pending) request.resolve(`B:${request.kind}`); }); await tick();
  expect(client.getQueryData(["chat", "w", "same"])).toBe("B:chat");
  expect(client.getQueryData(personalEnvironmentKey("B"))).toBe("B:environment");
  expect(client.getQueryData(personalEnvironmentKey("A"))).toBeUndefined();
  read.mockImplementation(async (_userId, kind = "chat") => `B:${kind}`); ready(); await tick(1_001); read.mockClear();
  frame("state.changed", { topic: "chat.conversations" }); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1); expect(read).toHaveBeenCalledWith("B");
  expect(client.getQueryData(["chat", "w", "same"])).toBe("B:chat");
});
it.each([false, true])("同 User 切 Workspace 取消旧环境在途读取并恢复新读取，已有快照=%s", async cached => {
  let resolveOld: (value: unknown) => void = () => undefined;
  let resolveNew: (value: unknown) => void = () => undefined;
  if (cached) client.setQueryData(personalEnvironmentKey("u"), "last-success");
  read.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve; }))
    .mockImplementationOnce(() => new Promise(resolve => { resolveNew = resolve; }))
    .mockResolvedValue("updated");
  const view = mount("a"); await tick(); expect(read).toHaveBeenCalledTimes(1);
  const removals: unknown[] = [];
  const unsubscribe = client.getQueryCache().subscribe(event => { if (event.type === "removed" && event.query.queryKey[0] === "personal-development-environment") removals.push(event.query.queryKey); });
  view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId="u" workspaceId="b"><Environment /></ConsoleStateProvider></QueryClientProvider>); await tick();
  // 尚未接收 ready，新 observer 也必须能发起读取，不能一直复用旧 Promise。
  expect(read).toHaveBeenCalledTimes(2);
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBe(cached ? "last-success" : undefined);
  await act(async () => resolveOld("old-workspace-response")); await tick();
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBe(cached ? "last-success" : undefined);
  await act(async () => resolveNew("current")); await tick();
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBe("current");
  expect(client.getQueryState(personalEnvironmentKey("u"))?.fetchStatus).toBe("idle");
  ready(); await tick(1_001); read.mockClear(); frame("state.changed", { topic: "environment.personal" }); await tick(1_001);
  expect(read).toHaveBeenCalledTimes(1); expect(client.getQueryData(personalEnvironmentKey("u"))).toBe("updated");
  expect(client.getQueryState(personalEnvironmentKey("u"))?.fetchStatus).toBe("idle");
  unsubscribe(); expect(removals).toEqual([]);
});
it("旧 A 不支持 Abort 的 GET 晚返回 401 不撤销 B 当前缓存", async () => {
  let rejectOld: (error: unknown) => void = () => undefined;
  read.mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectOld = reject; })).mockResolvedValue("B-data");
  const view = mount("w", "A", <Chat workspaceId="w" />); await tick();
  view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId="B" workspaceId="w"><Chat workspaceId="w" /></ConsoleStateProvider></QueryClientProvider>); await tick();
  const query = client.getQueryCache().find({ queryKey: ["chat", "w", "c"], exact: true });
  expect(query?.state.data).toBe("B-data");
  await act(async () => rejectOld(Object.assign(new Error("old credentials expired"), { status: 401 }))); await tick();
  expect(client.getQueryCache().find({ queryKey: ["chat", "w", "c"], exact: true })).toBe(query);
  expect(client.getQueryData(["chat", "w", "c"])).toBe("B-data");
});
it("当前 scope 的 GET 401 仍会撤权并停止读取", async () => {
  mount(); await tick(); ready(); await tick(1_001);
  read.mockClear(); read.mockRejectedValueOnce(Object.assign(new Error("credentials expired"), { status: 401 }));
  frame("state.changed", { topic: "environment.personal" }); await tick(1_001);
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBeUndefined();
  await tick(10_000); expect(read).toHaveBeenCalledTimes(1); expect(fetchState).toHaveBeenCalledTimes(1);
});
it("同 User 切 Workspace 保留已成功且新鲜的环境缓存", async () => {
  function FreshEnvironment() {
    const query = useConsoleStateQuery({ queryKey: ["personal-development-environment"], queryFn: () => read(), staleTime: Infinity, retry: false });
    return <output>{JSON.stringify(query.data)}</output>;
  }
  client.setQueryData(personalEnvironmentKey("u"), "known-good");
  const view = mount("a", "u", <FreshEnvironment />); await tick(); expect(read).not.toHaveBeenCalled();
  view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId="u" workspaceId="b"><FreshEnvironment /></ConsoleStateProvider></QueryClientProvider>); await tick();
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBe("known-good"); expect(read).not.toHaveBeenCalled();
  ready(); await tick(1_001); expect(read).toHaveBeenCalledTimes(1);
});

it("已认证无 Workspace 时环境保持 legacy 读取，不建立状态流", async () => {
  mount("", "u", <Environment />); await tick();
  expect(read).toHaveBeenCalledTimes(1); expect(fetchState).not.toHaveBeenCalled();
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBe("snapshot");
  read.mockClear(); await tick(5_001); expect(read).toHaveBeenCalledTimes(1); expect(fetchState).not.toHaveBeenCalled();
});
it("空身份即使存在 Workspace 也不激活用户查询", async () => {
  mount("w", "", <Environment />); await tick(10_000);
  expect(read).not.toHaveBeenCalled(); expect(fetchState).not.toHaveBeenCalled();
});
it.each([["", "w"], ["w", ""]])("Workspace %s 切至 %s 时用户环境在途读取正常交接", async (from, to) => {
  let resolveOld: (value: unknown) => void = () => undefined;
  let resolveNew: (value: unknown) => void = () => undefined;
  client.setQueryData(personalEnvironmentKey("u"), "last-success");
  read.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve; }))
    .mockImplementationOnce(() => new Promise(resolve => { resolveNew = resolve; })).mockResolvedValue("fresh");
  const view = mount(from); await tick(); expect(read).toHaveBeenCalledTimes(1);
  view.rerender(<QueryClientProvider client={client}><ConsoleStateProvider userId="u" workspaceId={to}><Environment /></ConsoleStateProvider></QueryClientProvider>); await tick();
  expect(read).toHaveBeenCalledTimes(2); expect(client.getQueryData(personalEnvironmentKey("u"))).toBe("last-success");
  await act(async () => resolveOld("late-old")); await tick();
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBe("last-success");
  await act(async () => resolveNew("current")); await tick();
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBe("current");
  expect(client.getQueryState(personalEnvironmentKey("u"))?.fetchStatus).toBe("idle");
  if (to) {
    expect(fetchState).toHaveBeenCalledTimes(1); ready(); await tick(1_001); read.mockClear();
    frame("state.changed", { topic: "environment.personal" }); await tick(1_001); expect(read).toHaveBeenCalledTimes(1);
  } else {
    expect(fetchState).toHaveBeenCalledTimes(1); read.mockClear(); await tick(5_001); expect(read).toHaveBeenCalledTimes(1);
    expect(fetchState).toHaveBeenCalledTimes(1);
  }
  expect(client.getQueryData(personalEnvironmentKey("u"))).toBe("fresh");
});
it("state.resync 携带 auth.permissions 时仅失效当前身份缓存", async () => {
  client.setQueryData(AUTH_ME_QUERY_KEY, identity("u"));
  const invalidateSpy = vi.spyOn(client, "invalidateQueries");
  mount(); await tick(); ready(); await tick(1_001);
  read.mockClear(); invalidateSpy.mockClear();
  frame("state.resync", { topics: ["auth.permissions"] }); await tick(1_001);
  expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: AUTH_ME_QUERY_KEY, exact: true });
  expect(read).not.toHaveBeenCalled();
});

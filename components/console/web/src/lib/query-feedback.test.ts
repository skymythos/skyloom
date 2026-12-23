// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from "vitest";
import { translate, type Translator } from "./i18n";
import { HTTPClientError } from "./http-api";
import { LocalizedError } from "./i18n-errors";
import { adaptivePollInterval, createQueryClient, currentTranslator, describeError, resolveQueryState, shouldRetry, traceIdOf, type ErrorToast, type Notifier } from "./query-feedback";

const zh: Translator = (key, values) => translate("zh-CN", key, values);
const en: Translator = (key, values) => translate("en", key, values);

function http(status: number, code = `http.${status}`, data?: unknown) {
  return new HTTPClientError(status, code, "upstream detail", data);
}

afterEach(() => {
  vi.restoreAllMocks();
  document.documentElement.lang = "";
});

describe("describeError", () => {
  it.each([
    [http(401), "unauthorized", false],
    [http(403), "forbidden", false],
    [http(404), "notFound", false],
    [http(409), "conflict", false],
    [http(400), "invalid", false],
    [http(422), "invalid", false],
    [http(429), "rateLimited", true],
    [http(500), "server", true],
    [http(503), "unavailable", true],
    [http(418), "unknown", false],
    [new TypeError("Failed to fetch"), "offline", true],
    [new TypeError("Load failed"), "offline", true],
    [new TypeError("Cannot read properties of undefined"), "unknown", false],
    [new TypeError("NetworkError when attempting to fetch resource."), "offline", true],
    [new TypeError("network error"), "offline", true],
    [new TypeError("Cannot read properties of undefined (reading 'fetch')"), "unknown", false],
    [new TypeError("connection.close is not a function"), "unknown", false],
    [new Error("Failed to fetch"), "offline", true],
    [new LocalizedError("errors.requestFailed", {}, { cause: http(500) }), "server", true],
    [new LocalizedError("errors.requestFailed", {}, { cause: http(503) }), "unavailable", true],
    [new LocalizedError("errors.requestFailed", {}, { cause: new LocalizedError("errors.notFound", {}, { cause: http(404) }) }), "notFound", false],
    [new LocalizedError("errors.requestFailed", {}, { cause: new TypeError("Failed to fetch") }), "offline", true],
    [Object.assign(new Error("slow"), { name: "TimeoutError" }), "unavailable", true],
    [new LocalizedError("errors.forbidden"), "unknown", false],
    [new Error("boom"), "unknown", false],
    ["not an error", "unknown", false],
  ] as const)("把 %o 归为 %s（可重试 %s）", (error, kind, retryable) => {
    const described = describeError(error, { t: zh });
    expect(described.kind).toBe(kind);
    expect(described.retryable).toBe(retryable);
    expect(described.canceled).toBe(false);
  });

  it("复用现有错误翻译，不透出上游 info", () => {
    expect(describeError(http(403), { t: zh }).message).toBe("当前账号没有执行此操作的权限。");
    expect(describeError(http(403), { t: en }).message).toBe("You do not have permission to perform this action.");
    expect(describeError(http(409, "flow.revision_conflict"), { t: zh }).message).toBe("资源已更新，请刷新后重试。");
    expect(describeError(new LocalizedError("errors.notFound"), { t: zh }).message).toBe("资源不存在，请刷新后核对。");
    expect(describeError(new TypeError("Failed to fetch"), { t: en }).message).toContain("offline");
    expect(describeError(new Error("boom"), { t: zh, fallbackKey: "errors.conflict" }).message).toBe("操作与当前状态冲突，请刷新后核对。");
    expect(describeError(http(500), { t: zh }).message).not.toContain("upstream detail");
  });

  it("AbortError 标为取消且不重试", () => {
    const abort = Object.assign(new Error("aborted"), { name: "AbortError" });
    expect(describeError(abort, { t: zh })).toMatchObject({ canceled: true, retryable: false, kind: "unknown", message: "请求已取消。" });
  });

  it("浏览器离线时，非 HTTP 的错误归为 offline，普通 TypeError 仍是代码缺陷", () => {
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    expect(describeError(new Error("socket closed"), { t: zh }).kind).toBe("offline");
    expect(describeError(http(404), { t: zh }).kind).toBe("notFound");
    expect(describeError(new LocalizedError("errors.requestFailed", {}, { cause: http(404) }), { t: zh }).kind).toBe("notFound");
    expect(describeError(new TypeError("x is not a function"), { t: zh }).kind).toBe("unknown");
  });

  it("沿 cause 链识别取消和错误编号，循环引用不会卡住", () => {
    const abort = Object.assign(new Error("aborted"), { name: "AbortError" });
    expect(describeError(new LocalizedError("errors.requestFailed", {}, { cause: abort }), { t: zh })).toMatchObject({ canceled: true, retryable: false });
    expect(describeError(new LocalizedError("errors.requestFailed", {}, { cause: http(500, "x", { traceId: "trace-inner" }) }), { t: zh }).traceId).toBe("trace-inner");
    const outer = new Error("outer") as Error & { cause?: unknown };
    const inner = new Error("inner", { cause: outer });
    outer.cause = inner;
    expect(describeError(outer, { t: zh })).toMatchObject({ kind: "unknown", retryable: false });
    expect(traceIdOf(outer)).toBeUndefined();
    expect(shouldRetry(0, new LocalizedError("errors.requestFailed", {}, { cause: http(503) }))).toBe(true);
  });

  it("读取错误编号：data.traceId 优先，其次是响应头带来的 traceId", () => {
    expect(traceIdOf(http(500, "x.failed", { traceId: "trace-body" }))).toBe("trace-body");
    const fromHeader = http(500);
    fromHeader.traceId = "trace-header";
    expect(traceIdOf(fromHeader)).toBe("trace-header");
    expect(traceIdOf(Object.assign(http(500, "x", { traceId: "body" }), { traceId: "header" }))).toBe("body");
    expect(describeError(http(500, "x.failed", { traceId: "t-1" }), { t: zh }).traceId).toBe("t-1");
    expect(traceIdOf(http(500, "x", { traceId: "" }))).toBeUndefined();
    expect(traceIdOf(new Error("plain"))).toBeUndefined();
    expect(traceIdOf(undefined)).toBeUndefined();
  });

  it("默认按界面语言翻译", () => {
    expect(describeError(http(404)).message).toBe("资源不存在，请刷新后核对。");
    document.documentElement.lang = "en";
    expect(describeError(http(404)).message).toBe("The resource was not found. Refresh and check again.");
    expect(currentTranslator()("common.retry")).toBe("Retry");
  });
});

describe("shouldRetry", () => {
  it("只重试断网、不可用、服务端错误和限流，最多两次", () => {
    for (const error of [new TypeError("Failed to fetch"), http(503), http(500), http(429)]) {
      expect(shouldRetry(0, error)).toBe(true);
      expect(shouldRetry(1, error)).toBe(true);
      expect(shouldRetry(2, error)).toBe(false);
    }
  });

  it("4xx、本地错误和取消不重试", () => {
    for (const error of [http(400), http(401), http(403), http(404), http(409), http(422), new LocalizedError("errors.forbidden"), new Error("x"), Object.assign(new Error("a"), { name: "AbortError" })]) {
      expect(shouldRetry(0, error)).toBe(false);
    }
  });
});

function fakeNotifier() {
  const calls = { success: [] as string[], error: [] as ErrorToast[], warning: [] as ErrorToast[] };
  const notify: Notifier = {
    success: (message) => { calls.success.push(message); },
    error: (input) => { calls.error.push(input); },
    warning: (input) => { calls.warning.push(input); },
  };
  return { calls, client: createQueryClient({ notify, translate: () => zh }) };
}

function runMutation<T>(client: ReturnType<typeof createQueryClient>, fn: () => Promise<T>, meta?: unknown, mutationKey?: readonly unknown[]) {
  const mutation = client.getMutationCache().build(client, { mutationFn: fn, meta: meta as never, mutationKey });
  return mutation.execute(undefined);
}

describe("createQueryClient", () => {
  it("全局查询默认复用 shouldRetry、20s 缓存窗口且关闭窗口失焦重拉", () => {
    const { client } = fakeNotifier();
    expect(client.getDefaultOptions().queries?.retry).toBe(shouldRetry);
    expect(client.getDefaultOptions().queries?.staleTime).toBe(20_000);
    expect(client.getDefaultOptions().queries?.refetchOnWindowFocus).toBe(false);
  });

  it("没有 meta 的 mutation 保持静默", async () => {
    const { client, calls } = fakeNotifier();
    await runMutation(client, async () => "ok");
    await expect(runMutation(client, async () => { throw http(500); })).rejects.toBeInstanceOf(HTTPClientError);
    expect(calls).toEqual({ success: [], error: [], warning: [] });
  });

  it("mutation 成功提示：文案键或由返回值生成", async () => {
    const { client, calls } = fakeNotifier();
    await runMutation(client, async () => "ok", { feedback: { success: "common.save" } });
    await runMutation(client, async () => ({ name: "每日巡检" }), { feedback: { success: (data: { name: string }) => `已发布 ${data.name}` } });
    expect(calls.success).toEqual(["保存设置", "已发布 每日巡检"]);
  });

  it("error: 'toast' 统一弹出，带翻译后的原因和可复制的错误编号", async () => {
    const { client, calls } = fakeNotifier();
    const clipboard = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: clipboard } });
    await expect(runMutation(client, async () => { throw http(403, "actor_not_authorized", { traceId: "trace-9" }); }, { feedback: { error: "toast" } })).rejects.toThrow();
    expect(calls.error).toHaveLength(1);
    expect(calls.error[0]).toMatchObject({ title: "操作失败", description: "当前账号没有执行此操作的权限。\n错误编号：trace-9" });
    expect(calls.error[0].action?.label).toBe("复制错误编号");
    calls.error[0].action?.onClick();
    await vi.waitFor(() => expect(calls.success).toEqual(["已复制错误编号"]));
    expect(clipboard).toHaveBeenCalledWith("trace-9");
  });

  it("errorTitle 作为标题；文案键作为没有专用译文时的兜底", async () => {
    const { client, calls } = fakeNotifier();
    await expect(runMutation(client, async () => { throw new Error("boom"); }, { feedback: { error: "errors.conflict", errorTitle: "common.save" } })).rejects.toThrow();
    expect(calls.error[0]).toMatchObject({ title: "保存设置", description: "操作与当前状态冲突，请刷新后核对。" });
    expect(calls.error[0].action).toBeUndefined();
  });

  it("成功提示出错时，mutation 仍然成功", async () => {
    const { client, calls } = fakeNotifier();
    const failing = { feedback: { success: () => { throw new Error("format failed"); } } };
    await expect(runMutation(client, async () => "ok", failing)).resolves.toBe("ok");
    const broken: Notifier = { success: () => { throw new Error("toast failed"); }, error: vi.fn(), warning: vi.fn() };
    const brokenClient = createQueryClient({ notify: broken, translate: () => zh });
    await expect(runMutation(brokenClient, async () => 42, { feedback: { success: "common.save" } })).resolves.toBe(42);
    expect(calls.success).toEqual([]);
  });

  it("同一操作连续失败只保留一个错误 toast：有 mutationKey 按键合并，否则按标题与原因合并", async () => {
    const { client, calls } = fakeNotifier();
    const meta = { feedback: { error: "toast" } };
    await expect(runMutation(client, async () => { throw http(503, "x", { traceId: "t-1" }); }, meta, ["flow", "publish"])).rejects.toThrow();
    await expect(runMutation(client, async () => { throw http(403); }, meta, ["flow", "publish"])).rejects.toThrow();
    await expect(runMutation(client, async () => { throw http(503); }, meta, ["flow", "delete"])).rejects.toThrow();
    const [first, second, other] = calls.error.map((item) => item.id);
    expect(first).toBe(second);
    expect(first).toContain("mutation:");
    expect(other).not.toBe(first);

    await expect(runMutation(client, async () => { throw http(500, "x", { traceId: "t-2" }); }, meta)).rejects.toThrow();
    await expect(runMutation(client, async () => { throw http(500, "x", { traceId: "t-3" }); }, meta)).rejects.toThrow();
    await expect(runMutation(client, async () => { throw http(404); }, meta)).rejects.toThrow();
    const [, , , unkeyedA, unkeyedB, unkeyedOther] = calls.error.map((item) => item.id);
    expect(unkeyedA).toBe(unkeyedB);
    expect(unkeyedOther).not.toBe(unkeyedA);
    expect(calls.error[4].description).toContain("t-3");
  });

  it("error: 'inline' 和取消不弹 toast", async () => {
    const { client, calls } = fakeNotifier();
    await expect(runMutation(client, async () => { throw http(500); }, { feedback: { error: "inline" } })).rejects.toThrow();
    await expect(runMutation(client, async () => { throw Object.assign(new Error("a"), { name: "AbortError" }); }, { feedback: { error: "toast" } })).rejects.toThrow();
    expect(calls.error).toEqual([]);
  });

  it("后台刷新失败：只有已有缓存数据且声明 toast 才提示，同一查询键不重复弹", async () => {
    const { client, calls } = fakeNotifier();
    const meta = { feedback: { background: "toast" as const } };
    let fail = false;
    const queryFn = async () => { if (fail) throw http(503, "x.unavailable", { traceId: "t-bg" }); return ["row"]; };
    const fetch = (key: string, options: { meta?: typeof meta } = {}) => client.fetchQuery({ queryKey: [key], queryFn, retry: false, staleTime: 0, ...options });

    fail = true;
    await expect(fetch("first-load", { meta })).rejects.toThrow();
    expect(calls.warning).toEqual([]);

    fail = false;
    await fetch("list", { meta });
    await fetch("silent");
    fail = true;
    await expect(fetch("silent")).rejects.toThrow();
    expect(calls.warning).toEqual([]);

    await expect(fetch("list", { meta })).rejects.toThrow();
    await expect(fetch("list", { meta })).rejects.toThrow();
    expect(calls.warning).toHaveLength(1);
    expect(calls.warning[0]).toMatchObject({ title: "后台刷新失败", id: expect.stringContaining("query:"), description: "服务暂不可用，请稍后重试。\n错误编号：t-bg" });

    fail = false;
    await fetch("list", { meta });
    fail = true;
    await expect(fetch("list", { meta })).rejects.toThrow();
    expect(calls.warning).toHaveLength(2);
  });

  it("默认设置 gcTime 为 120_000，且超过 150 条时驱逐最旧的非活跃缓存", () => {
    const { client } = fakeNotifier();
    expect(client.getDefaultOptions().queries?.gcTime).toBe(120_000);

    // 创建一个带活跃观察者的最旧查询，确保不会被驱逐
    client.setQueryData(["active-pinned"], { ok: true }, { updatedAt: 1 });
    const pinnedQuery = client.getQueryCache().find({ queryKey: ["active-pinned"] })!;
    Object.defineProperty(pinnedQuery, "getObserversCount", { value: () => 1 });

    for (let i = 1; i <= 165; i += 1) {
      client.setQueryData(["item", i], { idx: i }, { updatedAt: 100 + i });
    }

    const cached = client.getQueryCache().getAll();
    expect(cached.length).toBeLessThanOrEqual(150);
    expect(client.getQueryData(["active-pinned"])).toEqual({ ok: true });
    expect(client.getQueryData(["item", 1])).toBeUndefined();
    expect(client.getQueryData(["item", 165])).toEqual({ idx: 165 });
  });
});

const abortError = Object.assign(new Error("aborted"), { name: "AbortError" });

describe("resolveQueryState", () => {
  it.each([
    [{ status: "pending", data: undefined, isEmpty: false }, { view: "loading", refreshFailed: false }],
    [{ status: "error", data: undefined, isEmpty: false }, { view: "error", refreshFailed: false }],
    [{ status: "success", data: [], isEmpty: true }, { view: "empty", refreshFailed: false }],
    [{ status: "success", data: [], isEmpty: true, filtered: true }, { view: "filteredEmpty", refreshFailed: false }],
    [{ status: "success", data: [1], isEmpty: false, filtered: true }, { view: "content", refreshFailed: false }],
    [{ status: "error", data: [1], isEmpty: false }, { view: "content", refreshFailed: true }],
    [{ status: "error", data: [], isEmpty: true }, { view: "empty", refreshFailed: true }],
    [{ status: "error", data: [], isEmpty: true, filtered: true }, { view: "filteredEmpty", refreshFailed: true }],
    [{ status: "pending", data: undefined, isEmpty: false, fetchStatus: "idle" }, { view: "idle", refreshFailed: false }],
    [{ status: "pending", data: undefined, isEmpty: false, fetchStatus: "fetching" }, { view: "loading", refreshFailed: false }],
    [{ status: "pending", data: undefined, isEmpty: false, fetchStatus: "paused" }, { view: "offline", refreshFailed: false }],
    [{ status: "error", data: undefined, isEmpty: false, fetchStatus: "paused", error: abortError }, { view: "offline", refreshFailed: false }],
    [{ status: "error", data: undefined, isEmpty: false, fetchStatus: "paused", error: new Error("x") }, { view: "error", refreshFailed: false }],
    [{ status: "success", data: [1], isEmpty: false, fetchStatus: "paused" }, { view: "content", refreshFailed: false }],
    [{ status: "error", data: undefined, isEmpty: false, fetchStatus: "idle", error: abortError }, { view: "idle", refreshFailed: false }],
    [{ status: "error", data: undefined, isEmpty: false, fetchStatus: "fetching", error: abortError }, { view: "loading", refreshFailed: false }],
    [{ status: "error", data: undefined, isEmpty: false, fetchStatus: "idle", error: new Error("x") }, { view: "error", refreshFailed: false }],
    [{ status: "error", data: [1], isEmpty: false, fetchStatus: "idle", error: abortError }, { view: "content", refreshFailed: false }],
  ] as const)("%o → %o", (input, expected) => {
    expect(resolveQueryState({ ...input })).toEqual(expected);
  });
});

describe("adaptivePollInterval", () => {
  it("正常状态使用 baseMs，空闲回退 idleMs，失败指数退避，隐藏标签页暂停", () => {
    const interval = adaptivePollInterval<number>({ baseMs: 2_000, idleMs: 15_000, maxMs: 30_000, when: (q) => (q.state.data ?? 0) > 0 });
    const query = (overrides: { status: "pending" | "success" | "error"; data?: number; fetchFailureCount?: number }) =>
      ({ state: { status: overrides.status, data: overrides.data, fetchFailureCount: overrides.fetchFailureCount ?? 0 } }) as Parameters<typeof interval>[0];

    expect(interval(query({ status: "success", data: 1 }))).toBe(2_000);
    expect(interval(query({ status: "success", data: 0 }))).toBe(15_000);
    expect(interval(query({ status: "error", data: 1, fetchFailureCount: 2 }))).toBe(8_000);
    expect(interval(query({ status: "error", data: 1, fetchFailureCount: 8 }))).toBe(30_000);

    vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    expect(interval(query({ status: "success", data: 1 }))).toBe(false);
  });
});

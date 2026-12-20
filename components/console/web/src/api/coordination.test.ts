// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { loadInbox, loadInboxSummaryCount } from "./coordination";
afterEach(() => { delete window.__FUSION_CONFIG__; vi.unstubAllGlobals(); });
const stamp = "2026-10-27T00:00:00Z";
const native = (id: string, extra: Record<string, unknown> = {}) => ({ id, source: "skybot", kind: "question", state: "pending", title: id, summary: "确认范围", sourceStatus: "running", createdAt: stamp, sourceRef: { resourceId: id, conversationId: "c", turnId: "t" }, followup: { turnId: "t", status: "running", revision: 1 }, ...extra });
const response = (data: unknown) => ({ ok: true, json: async () => ({ code: "ok", data }) });
describe("coordination source adapter", () => {
  it("routes product and kind filters into the source before reading its page", async () => {
    const fetch = vi.fn(async (_input: string) => response({ items: [native("one")], coverage: "partial", sources: [{ source: "skybot", status: "ready" }], missingItemIds: [] }));
    vi.stubGlobal("fetch", fetch);
    const result = await loadInbox("ws", "owner", { source: "skybot", kind: "questions" }, {});
    expect(fetch).toHaveBeenCalledTimes(1);
    const url = new URL(String(fetch.mock.calls[0][0]), "http://fixture");
    expect(Object.fromEntries(url.searchParams)).toMatchObject({ workspaceId: "ws", source: "skybot", kind: "question" });
    expect(result[0].items[0]).toMatchObject({ source: "skybot", kind: "questions" });
    expect(result[0].partial).toBe(true);
  });
  it("reloads all collected cursor pages on refresh so settled items can disappear", async () => {
    const fetch = vi.fn(async (input: string) => {
      const next = new URL(input, "http://fixture").searchParams.has("cursor");
      return response({ items: [native(next ? "second" : "first")], coverage: "partial", sources: [{ source: "skybot", status: "ready" }], ...(next ? {} : { nextCursor: "cursor-two" }) });
    });
    vi.stubGlobal("fetch", fetch);
    const result = await loadInbox("ws", "owner", { source: "skybot", kind: "questions" }, { native: 2 });
    expect(result[0].items.map(item => item.resourceId)).toEqual(["first", "second"]);
    expect(result[0].hasMore).toBe(false);
    expect(fetch.mock.calls[1][0]).toContain("cursor=cursor-two");
  });
  it("ignores legacy assistant, exception and expired acceptance items, and only flags skybot outage", async () => {
    const expired = { itemId: "expired-approval", workspaceId: "ws", sourceKind: "task_completion_approval", sourceRef: { resourceId: "t1", requestId: "r1", workNodeId: "n1", executionGeneration: 1, artifactDigest: "d" }, requestVersion: "v1", viewRevision: "v1", title: "过期验收", state: "pending", requestedAt: stamp, expiresAt: "2020-01-01T00:00:00Z", observedAt: stamp, freshness: "fresh", actions: [], evidence: { name: "doc", path: "doc.md", digest: "d" } };
    vi.stubGlobal("fetch", vi.fn(async (input: string) => {
      if (input.includes("chat/inbox-list")) return response({ items: [native("ok"), native("old-assistant", { source: "assistant" }), native("old-ex", { kind: "exception" })], coverage: "partial", sources: [{ source: "skybot", status: "ready" }, { source: "assistant", status: "unavailable" }] });
      if (input.includes("interactions/item-list")) return response({ items: [expired], coverage: "partial", count: null, knownCount: 1, asOf: stamp });
      if (input.includes("skybot/schedules/triage")) return response({ items: [], unreadCount: 0 });
      if (input.includes("task/queue-list")) return { ok: true, json: async () => ({ code: "ok", data: [], total: 0 }) };
      return response([]);
    }));
    const result = await loadInbox("ws", "owner", { source: "all", kind: "all" }, {});
    const nativeFeed = result.find(value => value.feed === "native");
    const acceptanceFeed = result.find(value => value.feed === "acceptance");
    expect(nativeFeed?.unavailable).toBe(false);
    expect(nativeFeed?.items.map(item => item.resourceId)).toEqual(["ok"]);
    expect(acceptanceFeed?.items).toEqual([]);
  });
  it("hides Task feeds in cowork mode", async () => {
    window.__FUSION_CONFIG__ = { workMode: "cowork" };
    const fetch = vi.fn(async (input: string) => {
      if (input.includes("chat/inbox-list")) return response({ items: [], coverage: "partial", sources: [{ source: "skybot", status: "ready" }] });
      if (input.includes("skybot/schedules/triage")) return response({ items: [], unreadCount: 0 });
      return response([]);
    });
    vi.stubGlobal("fetch", fetch);
    const result = await loadInbox("ws", "owner", { source: "all", kind: "all" }, {});
    expect(result.map(feed => feed.feed)).toEqual(["native", "triage", "authorization"]);
    expect(fetch.mock.calls.some(([url]) => String(url).includes("task/queue-list") || String(url).includes("interactions/item-list"))).toBe(false);
  });
  it("stops cancelled source work instead of converting cancellation into empty success", async () => {
    const controller = new AbortController(); controller.abort();
    vi.stubGlobal("fetch", vi.fn(async () => { throw new DOMException("aborted", "AbortError"); }));
    await expect(loadInbox("ws", "owner", { source: "skybot", kind: "questions" }, {}, controller.signal)).rejects.toThrow();
  });
  it.each(["sandbox_stopped", "sandbox_starting"] as const)("preserves %s reason when skybot source is paused by sandbox lifecycle", async reason => {
    const fetch = vi.fn(async (input: string) => {
      if (input.includes("skybot/schedules/triage")) return response({ items: [], unreadCount: 0 });
      return response({ items: [], coverage: "partial", sources: [{ source: "skybot", status: "unavailable", reason, hasMore: false }], missingItemIds: [] });
    });
    vi.stubGlobal("fetch", fetch);
    const [feed] = await loadInbox("ws", "owner", { source: "skybot", kind: "all" }, {});
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(feed).toMatchObject({ feed: "native", unavailable: true, unavailableReason: reason, items: [] });
  });
  it("maps unread SkyBot schedule triage findings and includes unread triage count in shell summary", async () => {
    const triageRun = {
      id: "run-1", scheduleId: "sched-1", userId: "owner", workspaceId: "ws", generation: 1, idempotencyKey: "k1",
      scheduledFor: stamp, collapsedCount: 0, status: "completed", conversationId: "conv-1", turnId: "turn-1",
      outcome: "finding", triageState: "pending_review", inboxTitle: "发现 2 个阻塞 PR", inboxSummary: "需要优先处理",
      startedAt: stamp, finishedAt: stamp,
    };
    vi.stubGlobal("fetch", vi.fn(async (input: string) => {
      if (input.includes("skybot/schedules/triage")) return response({ items: [{ run: triageRun, scheduleName: "每日晨报", sessionMode: "fresh" }], unreadCount: 3 });
      if (input.includes("chat/inbox-list")) return response({ items: [native("q1")], coverage: "partial", sources: [{ source: "skybot", status: "ready" }], missingItemIds: [] });
      if (input.includes("interactions/item-list")) return response({ items: [], coverage: "partial", count: null, knownCount: 0, asOf: stamp });
      return response([]);
    }));
    const [triageFeed] = await loadInbox("ws", "owner", { source: "all", kind: "triage" }, {});
    expect(triageFeed.items).toHaveLength(1);
    expect(triageFeed.items[0]).toMatchObject({
      id: "triage:run-1", source: "skybot", kind: "triage", title: "发现 2 个阻塞 PR",
      resourceId: "sched-1", href: "/w/ws/chat?mode=agent&conversation=conv-1&turn=turn-1",
    });
    expect(await loadInboxSummaryCount("ws")).toBe(4);
  });
});

const taskQuestion = (id: string) => ({
  id, title: id, source: "task", status: "paused", createdAt: stamp,
  task: { taskId: id, title: id, status: "paused", questions: [{ id: "q", workspaceId: "ws", userId: "owner", state: "pending", message: "补充信息" }] },
});
const acceptance = (itemId: string) => ({
  itemId, title: itemId, state: "pending", requestedAt: stamp, sourceRef: { resourceId: itemId }, evidence: { name: "报告" },
});

function inboxFixture(candidates: number, revokedIds = new Set<string>()) {
  return vi.fn(async (input: string) => {
    const url = new URL(input, "http://fixture");
    const size = Number(url.searchParams.get("limit") || url.searchParams.get("size"));
    const first = url.searchParams.has("size")
      ? (Number(url.searchParams.get("page")) - 1) * size
      : Number(url.searchParams.get("cursor") ?? "0");
    const last = Math.min(first + size, candidates);
    const ids = Array.from({ length: last - first }, (_, index) => `candidate-${first + index}`);
    const nextCursor = last < candidates ? String(last) : undefined;
    if (url.pathname.endsWith("/chat/inbox-list")) {
      return response({ items: ids.map(id => native(id)), nextCursor, coverage: "partial", sources: [{ source: "skybot", status: "ready" }] });
    }
    if (url.pathname.endsWith("/interactions/item-list")) {
      return response({ items: ids.filter(id => !revokedIds.has(id)).map(acceptance), nextCursor, coverage: "partial" });
    }
    if (url.pathname.endsWith("/task/queue-list")) {
      return { ok: true, json: async () => ({ code: "ok", data: ids.map(taskQuestion), total: candidates }) };
    }
    if (url.pathname.endsWith("/cowork/wait-list")) return response([]);
    if (url.pathname.endsWith("/skybot/schedules/triage")) return response({ items: [], unreadCount: 0 });
    throw new Error(url.pathname);
  });
}

describe("coordination refresh request budget", () => {
  it.each([
    { pages: 1, requests: 5 },
    { pages: 10, requests: 8 },
    { pages: 100, requests: 62 },
  ])("refreshes all $pages collected pages with $requests requests", async ({ pages, requests }) => {
    window.__FUSION_CONFIG__ = { workMode: "all" };
    const fetch = inboxFixture(pages * 20);
    vi.stubGlobal("fetch", fetch);

    const result = await loadInbox("ws", "owner", { source: "all", kind: "all" }, { native: pages, acceptance: pages, questions: pages });
    expect(fetch).toHaveBeenCalledTimes(requests);
    expect(result.map(feed => [feed.feed, feed.unavailable, feed.items.length, feed.hasMore])).toEqual([
      ["native", false, pages * 20, false],
      ["triage", false, 0, false],
      ["acceptance", false, pages * 20, false],
      ["questions", false, pages * 20, false],
      ["authorization", false, 0, false],
    ]);
  });

  it("refreshes a revoked acceptance in a deep page even with unchanged first-page items", async () => {
    const revoked = new Set<string>();
    const fetch = inboxFixture(140, revoked);
    vi.stubGlobal("fetch", fetch);
    const filters = { source: "task", kind: "acceptance" } as const;

    const [before] = await loadInbox("ws", "owner", filters, { acceptance: 6 });
    expect(before.items).toHaveLength(120);
    revoked.add("candidate-110");
    fetch.mockClear();

    const [refreshed] = await loadInbox("ws", "owner", filters, { acceptance: 6 });
    expect(refreshed.items).toHaveLength(119);
    expect(refreshed.items.slice(0, 20)).toEqual(before.items.slice(0, 20));
    expect(refreshed.items.some(item => item.resourceId === "candidate-110")).toBe(false);
    expect(refreshed.items.at(-1)?.resourceId).toBe("candidate-119");
    expect(refreshed.hasMore).toBe(true);
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(String(fetch.mock.calls[1][0])).toContain("cursor=100");
  });

  it("keeps exact Task offsets at the end of a partial group of collected pages", async () => {
    const fetch = inboxFixture(180);
    vi.stubGlobal("fetch", fetch);

    const [result] = await loadInbox("ws", "owner", { source: "task", kind: "questions" }, { questions: 8 });
    expect(result.items.map(item => item.resourceId)).toEqual(Array.from({ length: 160 }, (_, index) => `candidate-${index}`));
    expect(result.hasMore).toBe(true);
    expect(fetch.mock.calls.map(([input]) => {
      const params = new URL(input, "http://fixture").searchParams;
      return [params.get("page"), params.get("size")];
    })).toEqual([["1", "100"], ["6", "20"], ["7", "20"], ["8", "20"]]);
  });
});

describe("versioned inbox windows", () => {
  const everything = { source: "all", kind: "all" } as const;
  const depths = { native: 100, acceptance: 100, questions: 100 };
  const reviews = { source: "task", kind: "acceptance" } as const;

  it.each([
    { feed: "native", filters: { source: "skybot", kind: "questions" } },
    { feed: "acceptance", filters: reviews },
  ] as const)("extends the $feed window with the retained cursor and expires cached acceptances", async ({ feed, filters }) => {
    const legacy = inboxFixture(160);
    const expiresAt = new Date(Date.now() + 60_000).toISOString();
    const fetch = vi.fn(async (url: string) => {
      const body = await (await legacy(url)).json();
      const data = body.data as { items: Array<{ itemId?: string; expiresAt?: string }> };
      if (data.items[0]?.itemId === "candidate-0") data.items[0].expiresAt = expiresAt;
      return { ...response(data), headers: new Headers({ "X-Fusion-Inbox-Revision": "global-revision" }) };
    });
    vi.stubGlobal("fetch", fetch);
    const first = await loadInbox("ws", "owner", filters, { [feed]: 2 });
    expect(first[0].items).toHaveLength(40);
    const clock = vi.spyOn(Date, "now").mockReturnValue(Date.parse(expiresAt));
    try {
      fetch.mockClear();
      const [extended] = await loadInbox("ws", "owner", filters, { [feed]: 3 }, undefined, first);
      expect(fetch).toHaveBeenCalledTimes(1);
      expect(new URL(fetch.mock.calls[0][0], "http://fixture").searchParams.get("cursor")).toBe("40");
      expect(extended.items.map(item => item.resourceId)).toEqual(Array.from({ length: 60 }, (_, index) => `candidate-${index}`).slice(feed === "acceptance" ? 1 : 0));
      expect(extended).toMatchObject({ partial: true, hasMore: true });
      expect(first[0].items).toHaveLength(40);
    } finally { clock.mockRestore(); }
  });

  it("keeps the Task offset aligned during an append and revalidates with the original first-page ETag", async () => {
    const filters = { source: "task", kind: "questions" } as const;
    const legacy = inboxFixture(360);
    const fetch = vi.fn(async (url: string, init: RequestInit) => {
      const search = new URL(url, "http://fixture").searchParams;
      const etag = `W/"fixed-${search.get("size")}"`;
      const headers = new Headers({ "X-Fusion-Inbox-Revision": "fixed" });
      if (search.get("page") === "1") headers.set("ETag", etag);
      if (new Headers(init.headers).get("If-None-Match") === etag && headers.has("ETag")) return { status: 304, headers };
      return { ...await legacy(url), headers };
    });
    vi.stubGlobal("fetch", fetch);
    const original = await loadInbox("ws", "owner", filters, { questions: 6 });
    const smaller = await loadInbox("ws", "owner", filters, { questions: 4 }, undefined, original);
    expect(smaller[0].items).toHaveLength(80);
    const previous = await loadInbox("ws", "owner", filters, { questions: 6 }, undefined, smaller);
    expect(previous[0].items).toHaveLength(120);
    fetch.mockClear();
    const extended = await loadInbox("ws", "owner", filters, { questions: 16 }, undefined, previous);
    expect(extended[0].items.map(item => item.resourceId)).toEqual(Array.from({ length: 320 }, (_, index) => `candidate-${index}`));
    expect(fetch.mock.calls.map(([url, init]) => {
      const params = new URL(url, "http://fixture").searchParams;
      expect(new Headers(init.headers).get("If-None-Match")).toBeNull();
      return [params.get("page"), params.get("size")];
    })).toEqual([["7", "20"], ["8", "20"], ["9", "20"], ["10", "20"], ["3", "100"], ["16", "20"]]);
    fetch.mockClear();
    expect((await loadInbox("ws", "owner", filters, { questions: 16 }, undefined, extended))[0]).toBe(extended[0]);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(new Headers(fetch.mock.calls[0][1].headers).get("If-None-Match")).toBe('W/"fixed-20"');
  });

  it.each(["changed", "unversioned", "another conflict"])("rebuilds the whole source after an append reports %s", async scenario => {
    const revoked = new Set<string>();
    const legacy = inboxFixture(100, revoked);
    let changed = false;
    const fetch = vi.fn(async (url: string) => {
      const cursor = new URL(url, "http://fixture").searchParams.get("cursor");
      const headers = new Headers();
      if (!changed) headers.set("X-Fusion-Inbox-Revision", "old");
      else if (scenario !== "unversioned") headers.set("X-Fusion-Inbox-Revision", scenario === "another conflict" && cursor ? "different" : "new");
      return { ...await legacy(url), headers };
    });
    vi.stubGlobal("fetch", fetch);
    const previous = await loadInbox("ws", "owner", reviews, { acceptance: 2 });
    changed = true;
    revoked.add("candidate-9");
    fetch.mockClear();
    const [result] = await loadInbox("ws", "owner", reviews, { acceptance: 3 }, undefined, previous);
    const cursors = fetch.mock.calls.map(([url]) => new URL(url, "http://fixture").searchParams.get("cursor"));
    if (scenario === "another conflict") {
      expect(cursors).toEqual(["40", null, "20"]);
      expect(result).toMatchObject({ unavailable: true, items: [] });
    } else {
      expect(cursors).toEqual(["40", null, "20", "40"]);
      expect(result.items).toHaveLength(59);
      expect(result.items.some(item => item.resourceId === "candidate-9")).toBe(false);
      expect(result.items.at(-1)?.resourceId).toBe("candidate-59");
    }
  });

  it("extends a legacy source by reading the complete new window from the start", async () => {
    const fetch = inboxFixture(100);
    vi.stubGlobal("fetch", fetch);
    const previous = await loadInbox("ws", "owner", reviews, {});
    fetch.mockClear();
    const [extended] = await loadInbox("ws", "owner", reviews, { acceptance: 2 }, undefined, previous);
    expect(fetch.mock.calls.map(([url]) => new URL(url, "http://fixture").searchParams.get("cursor"))).toEqual([null, "20"]);
    expect(extended.items).toHaveLength(40);
    expect(extended.window).toBeUndefined();
  });

  it.each([400, 403, 503])("handles an append HTTP %s without returning its old snapshot on failure", async status => {
    const legacy = inboxFixture(100);
    const fetch = vi.fn(async (url: string) => ({ ...await legacy(url), headers: new Headers({ "X-Fusion-Inbox-Revision": "one" }) }));
    vi.stubGlobal("fetch", fetch);
    const previous = await loadInbox("ws", "owner", reviews, {});
    let failed = false;
    const failing = vi.fn(async (url: string) => {
      if (failed) return fetch(url);
      failed = true;
      return Response.json({ code: "failed", data: null }, { status });
    });
    vi.stubGlobal("fetch", failing);
    const [result] = await loadInbox("ws", "owner", reviews, { acceptance: 2 }, undefined, previous);
    expect(failing).toHaveBeenCalledTimes(status === 400 ? 3 : 1);
    if (status === 400) expect(result.items).toHaveLength(40);
    else expect(result).toMatchObject({ unavailable: true, items: [] });
  });

  it("cancels an in-flight append without requesting the first page again", async () => {
    const legacy = inboxFixture(100);
    vi.stubGlobal("fetch", vi.fn(async (url: string) => ({ ...await legacy(url), headers: new Headers({ "X-Fusion-Inbox-Revision": "stable" }) })));
    const previous = await loadInbox("ws", "owner", reviews, {});
    const continuation = vi.fn(async (_url: string, init: RequestInit) => new Promise<Response>((_resolve, reject) => {
      init.signal?.addEventListener("abort", () => reject(init.signal?.reason), { once: true });
    }));
    vi.stubGlobal("fetch", continuation);
    const controller = new AbortController();
    const pending = loadInbox("ws", "owner", reviews, { acceptance: 2 }, controller.signal, previous);
    controller.abort();
    await expect(pending).rejects.toThrow();
    expect(continuation).toHaveBeenCalledTimes(1);
    expect(continuation.mock.calls[0][0]).toContain("cursor=20");
  });

  it("revalidates 6000 rows with three reads, then reloads only a changed source and drops a revoked deep row", async () => {
    window.__FUSION_CONFIG__ = { workMode: "all" };
    const revoked = new Set<string>();
    const legacy = inboxFixture(2000, revoked);
    const fetch = vi.fn(async (url: string, init: RequestInit) => {
      const headers = new Headers();
      if (url.includes("/wait-list")) headers.set("X-Fusion-Inbox-Retired", "1");
      else headers.set("X-Fusion-Inbox-Revision", url.includes("/item-list") ? "reviews-" + revoked.size : "one");
      if (url.includes("/queue-list")) {
        headers.set("ETag", 'W/"one-100"');
        if (new Headers(init.headers).get("If-None-Match") === headers.get("ETag")) return { status: 304, headers };
      }
      return { ...await legacy(url), headers };
    });
    vi.stubGlobal("fetch", fetch);
    const initial = await loadInbox("ws", "owner", everything, depths);
    expect(fetch).toHaveBeenCalledTimes(62);
    expect(initial.map(f => f.items.length)).toEqual([2000, 0, 2000, 2000, 0]);
    fetch.mockClear();
    const warm = await loadInbox("ws", "owner", everything, depths, undefined, initial);
    expect(fetch).toHaveBeenCalledTimes(4);
    expect(warm.filter((_, i) => i !== 1).every((value, i) => value === initial.filter((_, j) => j !== 1)[i])).toBe(true);
    expect(legacy).toHaveBeenCalledTimes(65);
    revoked.add("candidate-1924");
    fetch.mockClear();
    const changed = await loadInbox("ws", "owner", everything, depths, undefined, warm);
    expect(fetch).toHaveBeenCalledTimes(23);
    expect(changed[2].items).toHaveLength(1999);
    expect(changed[2].items.some(item => item.resourceId === "candidate-1924")).toBe(false);
    expect(changed[3]).toBe(warm[3]);
  });

  it("cannot reuse a window for a different identity, workspace, filter, environment or a shallower depth", async () => {
    const legacy = inboxFixture(120);
    const fetch = vi.fn(async (url: string) => ({ ...await legacy(url), headers: new Headers({ "X-Fusion-Inbox-Revision": "same" }) }));
    vi.stubGlobal("fetch", fetch);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 6 });
    fetch.mockClear();
    await loadInbox("ws", "other", reviews, { acceptance: 6 }, undefined, initial);
    await loadInbox("other", "owner", reviews, { acceptance: 6 }, undefined, initial);
    await loadInbox("ws", "owner", reviews, { acceptance: 2 }, undefined, initial);
    await loadInbox("ws", "owner", { source: "all", kind: "acceptance" }, { acceptance: 6 }, undefined, initial);
    window.history.replaceState({}, "", "?environment=machine:second");
    try { await loadInbox("ws", "owner", reviews, { acceptance: 6 }, undefined, initial); }
    finally { window.history.replaceState({}, "", "/"); }
    expect(fetch).toHaveBeenCalledTimes(10);
  });

  it("retries inconsistent pages from the start once and never serves a mixed or denied view", async () => {
    const legacy = inboxFixture(120);
    let attempt = 0;
    const fetch = vi.fn(async (url: string) => ({ ...await legacy(url), headers: new Headers({ "X-Fusion-Inbox-Revision": String(++attempt) }) }));
    vi.stubGlobal("fetch", fetch);
    const [mixed] = await loadInbox("ws", "owner", reviews, { acceptance: 6 });
    expect(fetch).toHaveBeenCalledTimes(4);
    expect(mixed).toMatchObject({ unavailable: true, items: [] });
    expect(mixed.window).toBeUndefined();
    const first = await loadInbox("ws", "owner", reviews, {});
    vi.stubGlobal("fetch", async () => new Response(JSON.stringify({ code: "interaction.forbidden", data: null }), { status: 403 }));
    const [denied] = await loadInbox("ws", "owner", reviews, {}, undefined, first);
    expect(denied).toMatchObject({ unavailable: true, items: [] });
  });

  it("rechecks acceptance expiry on a stable revision and probes unmarked empty waits again", async () => {
    window.__FUSION_CONFIG__ = { workMode: "all" };
    let now = Date.now();
    const clock = vi.spyOn(Date, "now").mockImplementation(() => now);
    try {
      const expiresAt = new Date(now + 1000).toISOString();
      const fetch = vi.fn(async (url: string) => url.includes("wait-list") ? response([]) : {
        ...response({ items: [{ ...acceptance("expiring"), expiresAt }], coverage: "partial" }),
        headers: new Headers({ "X-Fusion-Inbox-Revision": "fixed" }),
      });
      vi.stubGlobal("fetch", fetch);
      const initial = await loadInbox("ws", "owner", reviews, {});
      expect(initial[0].items).toHaveLength(1);
      now += 2000;
      const expired = await loadInbox("ws", "owner", reviews, {}, undefined, initial);
      expect(expired[0].items).toHaveLength(0);
      const waits = { source: "automation", kind: "authorization" } as const;
      const previous = await loadInbox("ws", "owner", waits, {});
      await loadInbox("ws", "owner", waits, {}, undefined, previous);
      expect(fetch).toHaveBeenCalledTimes(4);
    } finally { clock.mockRestore(); }
  });
});

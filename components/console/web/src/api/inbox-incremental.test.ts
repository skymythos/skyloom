// @vitest-environment jsdom
import { createHash } from "node:crypto";
import { afterEach, describe, expect, it, vi } from "vitest";
import { loadInbox, type InboxFeed } from "./coordination";

afterEach(() => { delete window.__FUSION_CONFIG__; vi.unstubAllGlobals(); });

const stamp = "2026-10-27T00:00:00Z";
const native = (id: string, extra: Record<string, unknown> = {}) => ({ id, source: "skybot", kind: "question", state: "pending", title: id, summary: "确认范围", sourceStatus: "running", createdAt: stamp, sourceRef: { resourceId: id, conversationId: "c", turnId: "t" }, followup: { turnId: "t", status: "running", revision: 1 }, ...extra });
const taskQuestion = (id: string) => ({
  id, title: id, source: "task", status: "paused", createdAt: stamp,
  task: { taskId: id, title: id, status: "paused", questions: [{ id: "q", workspaceId: "ws", userId: "owner", state: "pending", message: "补充信息" }] },
});
const acceptance = (itemId: string) => ({
  itemId, title: itemId, state: "pending", requestedAt: stamp, sourceRef: { resourceId: itemId }, evidence: { name: "报告" },
});

type TaggedFeed = Exclude<InboxFeed, "authorization" | "triage">;
type TaggedRow = { id: string; title: string; expiresAt?: string; visible?: boolean };
type InboxRequest = { feed: InboxFeed; cursor: string | null; page: number; size: number; condition: string | null; window: string | null; status: number };
const hash = (value: unknown) => createHash("sha256").update(JSON.stringify(value)).digest("hex");

function taggedInboxFixture(count: number) {
  const candidates = () => Array.from({ length: count }, (_, index): TaggedRow => ({ id: `row-${index}`, title: `row-${index}` }));
  const rows = { native: candidates(), acceptance: candidates(), questions: candidates() };
  const revision = { native: hash("native"), acceptance: hash("acceptance"), questions: hash("questions") };
  const requests: InboxRequest[] = [];
  const errors = new Map<string, number>();
  const options = { withRevision: true, withTag: true, window: (proof: string): string | undefined => proof };

  function taggedPage(feed: TaggedFeed, offset: number, page: number, size: number, cursor: string | null) {
    const candidates = rows[feed].slice(offset, offset + size);
    const nextCursor = offset + size < rows[feed].length ? candidates.at(-1)?.id : undefined;
    const visible = candidates.filter(row => row.visible !== false);
    let data: unknown;
    if (feed === "native") {
      data = { items: visible.map(row => native(row.id, { title: row.title })), nextCursor, sources: [{ source: "skybot", status: "ready" }] };
    } else if (feed === "acceptance") {
      data = { items: visible.map(row => ({ ...acceptance(row.id), title: row.title, expiresAt: row.expiresAt })), nextCursor, coverage: "partial" };
    } else {
      data = visible.map(row => ({ ...taskQuestion(row.id), title: row.title }));
    }
    const total = feed === "questions" ? rows.questions.length : undefined;
    return { data, total, nextCursor, digest: hash({ feed, page, size, cursor, data, total }) };
  }

  const fetch = vi.fn(async (input: string, init: RequestInit) => {
    const url = new URL(input, "http://fixture");
    const headers = new Headers(init.headers);
    const feed: InboxFeed = url.pathname.endsWith("/inbox-list") ? "native"
      : url.pathname.endsWith("/schedules/triage") ? "triage"
      : url.pathname.endsWith("/item-list") ? "acceptance"
      : url.pathname.endsWith("/queue-list") ? "questions" : "authorization";
    const request: InboxRequest = {
      feed, cursor: url.searchParams.get("cursor"), page: Number(url.searchParams.get("page") ?? 1),
      size: Number(url.searchParams.get("size") ?? url.searchParams.get("limit")),
      condition: headers.get("If-None-Match"), window: headers.get("X-Fusion-Inbox-Window"), status: 200,
    };
    requests.push(request);
    if (feed === "triage") return Response.json({ code: "ok", data: { items: [], unreadCount: 0 } });
    if (feed === "authorization") return Response.json({ code: "ok", data: [] }, { headers: { "X-Fusion-Inbox-Retired": "1" } });
    const { cursor, page, size } = request;
    const offset = feed === "questions" ? (page - 1) * size : cursor ? rows[feed].findIndex(row => row.id === cursor) + 1 : 0;
    const error = errors.get(`${feed}:${offset}`) ?? (cursor && offset === 0 ? 400 : undefined);
    if (error) {
      request.status = error;
      return Response.json({ code: "failed", data: null }, { status: error });
    }
    const value = taggedPage(feed, offset, page, size, cursor);
    const tag = feed === "questions" && page === 1 ? `W/"${revision[feed]}-${size}"` : `W/"inbox-v1-${value.digest}"`;
    const reply = new Headers();
    if (options.withRevision) reply.set("X-Fusion-Inbox-Revision", revision[feed]);
    if (options.withTag) reply.set("ETag", tag);
    if (feed === "acceptance" && !cursor && request.window) {
      const [version, large, countOrRevision, previousRevision] = request.window.split(".");
      const small = version === "v2" ? Number(countOrRevision) : 0;
      const priorRevision = version === "v2" ? previousRevision : countOrRevision;
      const digestLength = version === "v2" ? 32 : 64;
      const sizes = [...Array<number>(Number(large)).fill(100), ...Array<number>(small).fill(20)];
      if (value.nextCursor && size === sizes[0] && priorRevision !== revision.acceptance) {
        const digests = [value.digest.slice(0, digestLength)];
        let next: string | undefined = value.nextCursor;
        let offset = size;
        for (const groupSize of sizes.slice(1)) {
          if (!next) break;
          const groupPage = taggedPage(feed, offset, 1, groupSize, next);
          digests.push(groupPage.digest.slice(0, digestLength));
          next = groupPage.nextCursor;
          offset += groupSize;
        }
        const proof = options.window(`${version}.${digests.join(".")}`);
        if (proof) reply.set("X-Fusion-Inbox-Window", proof);
      }
    }
    if (options.withRevision && options.withTag && request.condition === tag) {
      request.status = 304;
      return new Response(null, { status: 304, headers: reply });
    }
    return Response.json({ code: "ok", data: value.data, total: value.total }, { headers: reply });
  });
  vi.stubGlobal("fetch", fetch);
  return { rows, revision, requests, fetch, options, errors };
}

describe("page validators for the coordination inbox", () => {
  const reviews = { source: "task", kind: "acceptance" } as const;

  it.each([
    { feed: "native", filters: { source: "skybot", kind: "questions" }, depth: 3, updated: 52, sizes: [[1, 20], [1, 20], [1, 20]], statuses: [304, 304, 200] },
    { feed: "acceptance", filters: reviews, depth: 3, updated: 52, sizes: [[1, 20], [1, 20], [1, 20]], statuses: [304, 304, 200] },
    { feed: "questions", filters: { source: "task", kind: "questions" }, depth: 8, updated: 152, sizes: [[1, 100], [6, 20], [7, 20], [8, 20]], statuses: [200, 304, 304, 200] },
  ] as const)("validates each $feed page when the source revision changes", async ({ feed, filters, depth, updated, sizes, statuses }) => {
    const { rows, revision, requests, options } = taggedInboxFixture(depth * 20);
    options.window = () => undefined;
    const previous = await loadInbox("ws", "owner", filters, { [feed]: depth });
    rows[feed][updated].title = "updated";
    revision[feed] = hash("updated");
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", filters, { [feed]: depth }, undefined, previous);
    expect(requests.map(({ page, size }) => [page, size])).toEqual(sizes);
    expect(requests.map(({ status }) => status)).toEqual(statuses);
    expect(new Set(requests.map(({ condition }) => condition)).size).toBe(requests.length);
    expect(requests.every(({ condition }) => condition)).toBe(true);
    expect(requests.filter(({ window }) => window)).toHaveLength(feed === "acceptance" ? 1 : 0);
    expect(refreshed.items.map(item => item.resourceId)).toEqual(rows[feed].map(row => row.id));
    expect(refreshed.items[updated].title).toBe("updated");
    expect(refreshed.hasMore).toBe(false);
  });

  it("refreshes 100 pages per source with three reads, then validates only the changed final acceptance group", async () => {
    window.__FUSION_CONFIG__ = { workMode: "all" };
    const { rows, revision, requests } = taggedInboxFixture(2000);
    const filters = { source: "all", kind: "all" } as const;
    const depth = { native: 100, acceptance: 100, questions: 100 };
    const initial = await loadInbox("ws", "owner", filters, depth);
    expect(requests).toHaveLength(62);
    expect(initial.map(feed => feed.items.length)).toEqual([2000, 0, 2000, 2000, 0]);
    const oldRevision = revision.acceptance;
    requests.length = 0;

    const warm = await loadInbox("ws", "owner", filters, depth, undefined, initial);
    expect(requests.filter(request => request.feed !== "triage").map(({ status }) => status)).toEqual([304, 304, 304]);
    expect(warm.filter(feed => feed.feed !== "triage").every((feed, index) => feed === initial.filter(entry => entry.feed !== "triage")[index])).toBe(true);
    rows.acceptance[1999].visible = false;
    revision.acceptance = hash("final row revoked");
    requests.length = 0;

    const changed = await loadInbox("ws", "owner", filters, depth, undefined, warm);
    expect(requests).toHaveLength(5);
    expect(requests.filter(request => request.feed === "acceptance")).toEqual([
      expect.objectContaining({ cursor: null, size: 100, window: `v1.20.${oldRevision}`, status: 304 }),
      expect.objectContaining({ cursor: "row-1899", size: 100, window: null, status: 200 }),
    ]);
    expect(changed.map(feed => feed.items.length)).toEqual([2000, 0, 1999, 2000, 0]);
    expect(changed[2].items.at(-1)?.resourceId).toBe("row-1998");
    requests.length = 0;
    await loadInbox("ws", "owner", filters, depth, undefined, changed);
    expect(requests.find(request => request.feed === "acceptance")?.window).toBe(`v1.20.${revision.acceptance}`);
    expect(requests).toHaveLength(4);
  });

  it.each(["insert", "delete"])("checks the input cursor at every group boundary after an %s", async change => {
    const { rows, revision, requests, options } = taggedInboxFixture(350);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 15 });
    const oldDigests = initial[0].window?.pages?.slice(1).map(page => page.tag?.slice(12, -1));
    if (change === "insert") rows.acceptance.unshift({ id: "inserted", title: "inserted" });
    else rows.acceptance.splice(99, 1);
    revision.acceptance = hash(change);
    options.window = proof => [...proof.split(".").slice(0, 2), ...(oldDigests ?? [])].join(".");
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 15 }, undefined, initial);
    expect(requests.map(({ condition }) => condition)).toEqual([expect.any(String), null, null]);
    expect(requests.map(({ cursor }) => cursor)).toEqual([null, rows.acceptance[99].id, rows.acceptance[199].id]);
    expect(refreshed.items.map(item => item.resourceId)).toEqual(rows.acceptance.slice(0, 300).map(row => row.id));
  });

  it("uses an authorized window on a changed 200 head", async () => {
    const { rows, revision, requests } = taggedInboxFixture(300);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 15 });
    rows.acceptance[20].title = "updated";
    revision.acceptance = hash("head update");
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 15 }, undefined, initial);
    expect(requests).toEqual([expect.objectContaining({ cursor: null, size: 100, status: 200 })]);
    expect(refreshed.items).toHaveLength(300);
    expect(refreshed.items[20].title).toBe("updated");
    expect(refreshed.items.at(-1)?.resourceId).toBe("row-299");
  });

  it("stops at a short window when the source no longer has deep pages", async () => {
    const { rows, revision, requests } = taggedInboxFixture(350);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 20 });
    rows.acceptance.length = 150;
    revision.acceptance = hash("shorter");
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 20 }, undefined, initial);
    expect(requests.map(({ cursor, status }) => [cursor, status])).toEqual([[null, 304], ["row-99", 200]]);
    expect(refreshed.items.map(item => item.resourceId)).toEqual(rows.acceptance.map(row => row.id));
    expect(refreshed.hasMore).toBe(false);
  });

  it.each([
    { name: "missing", window: () => undefined, cursors: [null, "row-99", "row-199"] },
    { name: "short", window: (proof: string) => proof.split(".").slice(0, 3).join("."), cursors: [null, "row-199"] },
    { name: "malformed", window: (proof: string) => `${proof.slice(0, -1)}Z`, cursors: [null, "row-99", "row-199"] },
    { name: "wrong head", window: (proof: string) => proof.replace(/^v1\.\w+/, `v1.${hash("wrong")}`), cursors: [null, "row-99", "row-199"] },
    { name: "too many groups", window: (proof: string) => `${proof}.${hash("extra")}`, cursors: [null, "row-99", "row-199"] },
  ])("validates the uncovered pages with a $name window", async ({ window, cursors }) => {
    const { rows, revision, requests, options } = taggedInboxFixture(300);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 15 });
    rows.acceptance[299].title = "updated";
    revision.acceptance = hash("updated");
    options.window = window;
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 15 }, undefined, initial);
    expect(requests.map(({ cursor }) => cursor)).toEqual(cursors);
    expect(refreshed.items.at(-1)?.title).toBe("updated");
  });

  it("ignores a window from a response without a source revision", async () => {
    const { rows, revision, requests, options } = taggedInboxFixture(300);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 15 });
    rows.acceptance[220].visible = false;
    revision.acceptance = hash("updated");
    options.withRevision = false;
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 15 }, undefined, initial);
    expect(requests.map(({ condition, status }) => [condition, status])).toEqual([[expect.any(String), 200], [null, 200], [null, 200]]);
    expect(refreshed.window).toBeUndefined();
    expect(refreshed.items.map(item => item.resourceId)).not.toContain("row-220");
    expect(refreshed.items).toHaveLength(299);
  });

  it("does not request a window from a snapshot without page tags", async () => {
    const { rows, revision, requests, options } = taggedInboxFixture(300);
    options.withTag = false;
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 15 });
    rows.acceptance[220].visible = false;
    revision.acceptance = hash("updated");
    options.withTag = true;
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 15 }, undefined, initial);
    expect(requests.map(({ condition, window }) => [condition, window])).toEqual([[null, null], [null, null], [null, null]]);
    expect(refreshed.items.map(item => item.resourceId)).not.toContain("row-220");
    expect(refreshed.items).toHaveLength(299);
  });

  it.each([401, 403, 404])("clears the entire feed when page authorization fails with %i", async status => {
    const { rows, revision, requests, errors } = taggedInboxFixture(300);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 15 });
    rows.acceptance[220].visible = false;
    revision.acceptance = hash("revoked");
    errors.set("acceptance:200", status);
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 15 }, undefined, initial);
    expect(requests.map(({ cursor, status }) => [cursor, status])).toEqual([[null, 304], ["row-199", status]]);
    expect(refreshed).toEqual({ feed: "acceptance", items: [], hasMore: false, partial: true, unavailable: true });
  });

  it.each(["wrong tag", "missing revision", "revision drift", "invalid cursor"])("restarts once without conditions after a deep %s", async error => {
    const { rows, revision, requests, fetch, options } = taggedInboxFixture(60);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 3 });
    rows.acceptance[52].visible = false;
    revision.acceptance = hash("revoked");
    requests.length = 0;
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      const response = await fetch(url, init);
      if (requests.length !== 2) return response;
      if (error === "invalid cursor") return Response.json({ code: "invalid", data: null }, { status: 400 });
      expect(response.status).toBe(304);
      if (error === "wrong tag") response.headers.set("ETag", `W/"inbox-v1-${hash("wrong")}"`);
      if (error === "missing revision") response.headers.delete("X-Fusion-Inbox-Revision");
      if (error === "revision drift") response.headers.set("X-Fusion-Inbox-Revision", hash("drift"));
      return response;
    });
    options.window = () => undefined;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 3 }, undefined, initial);
    expect(requests.map(({ cursor }) => cursor)).toEqual([null, "row-19", null, "row-19", "row-39"]);
    expect(requests.slice(2).every(({ condition, window }) => !condition && !window)).toBe(true);
    expect(refreshed.items).toHaveLength(59);
    expect(refreshed.items.map(item => item.resourceId)).not.toContain("row-52");
  });

  it("clears the feed when an unconditional retry also receives a 304", async () => {
    const { fetch, requests } = taggedInboxFixture(250);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 10 });
    requests.length = 0;
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      await fetch(url, init);
      return new Response(null, { status: 304, headers: { ETag: `W/"inbox-v1-${hash("wrong")}"`, "X-Fusion-Inbox-Revision": hash("unexpected") } });
    });

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 10 }, undefined, initial);
    expect(requests.map(({ cursor, condition, window }) => [cursor, condition, window])).toEqual([[null, expect.any(String), expect.any(String)], [null, null, null]]);
    expect(refreshed).toEqual({ feed: "acceptance", items: [], hasMore: false, partial: true, unavailable: true });
  });

  it("retries a Task head that returns its old whole-source tag with a different revision", async () => {
    const { fetch, revision, rows, requests } = taggedInboxFixture(40);
    const filters = { source: "task", kind: "questions" } as const;
    const initial = await loadInbox("ws", "owner", filters, { questions: 2 });
    const oldRevision = revision.questions;
    rows.questions[31].visible = false;
    revision.questions = hash("question revoked");
    requests.length = 0;
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      const response = await fetch(url, init);
      if (requests.length !== 1) return response;
      return new Response(null, { status: 304, headers: { ETag: `W/"${oldRevision}-20"`, "X-Fusion-Inbox-Revision": revision.questions } });
    });

    const [refreshed] = await loadInbox("ws", "owner", filters, { questions: 2 }, undefined, initial);
    expect(requests.map(({ page, condition }) => [page, condition])).toEqual([[1, `W/"${oldRevision}-20"`], [1, null], [2, null]]);
    expect(refreshed.items).toHaveLength(39);
    expect(refreshed.items.map(item => item.resourceId)).not.toContain("row-31");
  });

  it("holds the page validators inside the request identity, workspace, filter and environment", async () => {
    const { requests } = taggedInboxFixture(220);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 10 });
    requests.length = 0;
    await loadInbox("ws", "different-user", reviews, { acceptance: 10 }, undefined, initial);
    await loadInbox("different-workspace", "owner", reviews, { acceptance: 10 }, undefined, initial);
    await loadInbox("ws", "owner", { source: "all", kind: "acceptance" }, { acceptance: 10 }, undefined, initial);
    window.history.replaceState({}, "", "?environment=machine:secondary");
    try {
      await loadInbox("ws", "owner", reviews, { acceptance: 10 }, undefined, initial);
    } finally {
      window.history.replaceState({}, "", "/");
    }
    expect(requests).toHaveLength(8);
    expect(requests.every(({ condition, window }) => !condition && !window)).toBe(true);
  });

  it("rechecks expiry when a deep page is verified by its window digest", async () => {
    const { rows, revision, requests } = taggedInboxFixture(300);
    const before = Date.now();
    rows.acceptance[150].expiresAt = new Date(before + 1000).toISOString();
    const clock = vi.spyOn(Date, "now").mockReturnValue(before);
    try {
      const initial = await loadInbox("ws", "owner", reviews, { acceptance: 15 });
      expect(initial[0].items.some(item => item.resourceId === "row-150")).toBe(true);
      rows.acceptance[220].title = "updated";
      revision.acceptance = hash("updated");
      clock.mockReturnValue(before + 1000);
      requests.length = 0;

      const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 15 }, undefined, initial);
      expect(requests.map(({ cursor }) => cursor)).toEqual([null, "row-199"]);
      expect(refreshed.items.some(item => item.resourceId === "row-150")).toBe(false);
      expect(refreshed.items).toHaveLength(299);
    } finally {
      clock.mockRestore();
    }
  });

  it("refreshes the mixed shape at 99 pages and preserves the exact tail after appending to 100", async () => {
    const { rows, revision, requests } = taggedInboxFixture(2120);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 99 });
    expect(requests).toHaveLength(23);
    const initialRevision = revision.acceptance;
    rows.acceptance[1979].title = "updated at 99";
    revision.acceptance = hash("updated at 99");
    requests.length = 0;

    const previous = await loadInbox("ws", "owner", reviews, { acceptance: 99 }, undefined, initial);
    expect(requests).toEqual([
      expect.objectContaining({ cursor: null, size: 100, window: `v2.19.4.${initialRevision}`, status: 304 }),
      expect.objectContaining({ cursor: "row-1959", size: 20, condition: expect.any(String), window: null, status: 200 }),
    ]);
    expect(previous[0].items.at(-1)?.title).toBe("updated at 99");
    requests.length = 0;

    const extended = await loadInbox("ws", "owner", reviews, { acceptance: 100 }, undefined, previous);
    expect(requests).toEqual([expect.objectContaining({ cursor: "row-1979", size: 20, condition: null, window: null })]);
    expect(extended[0].items.map(item => item.resourceId)).toEqual(rows.acceptance.slice(0, 2000).map(row => row.id));
    const extendedRevision = revision.acceptance;
    rows.acceptance[1999].title = "updated at 100";
    revision.acceptance = hash("updated at 100");
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 100 }, undefined, extended);
    expect(requests).toEqual([
      expect.objectContaining({ cursor: null, size: 100, window: `v2.19.5.${extendedRevision}`, status: 304 }),
      expect.objectContaining({ cursor: "row-1979", size: 20, condition: expect.any(String), window: null, status: 200 }),
    ]);
    expect(refreshed.items.at(-1)?.title).toBe("updated at 100");
    expect(refreshed.hasMore).toBe(true);
  });

  it("refreshes 100 sequential 20-row extensions with two reads and regroups beyond the proof limit", async () => {
    const { rows, revision, requests } = taggedInboxFixture(2200);
    let previous = await loadInbox("ws", "owner", reviews, { acceptance: 1 });
    for (let depth = 2; depth <= 100; depth++) {
      previous = await loadInbox("ws", "owner", reviews, { acceptance: depth }, undefined, previous);
    }
    expect(previous[0].window?.pages).toHaveLength(100);
    expect(requests).toHaveLength(100);
    expect(requests.every(({ size, window }) => size === 20 && !window)).toBe(true);
    const previousRevision = revision.acceptance;
    rows.acceptance[1999].visible = false;
    revision.acceptance = hash("last row revoked");
    requests.length = 0;

    previous = await loadInbox("ws", "owner", reviews, { acceptance: 100 }, undefined, previous);
    expect(requests).toEqual([
      expect.objectContaining({ cursor: null, size: 20, window: `v2.0.100.${previousRevision}`, status: 304 }),
      expect.objectContaining({ cursor: "row-1979", size: 20, condition: expect.any(String), window: null, status: 200 }),
    ]);
    expect(previous[0].items.at(-1)?.resourceId).toBe("row-1998");
    expect(previous[0].items).toHaveLength(1999);

    previous = await loadInbox("ws", "owner", reviews, { acceptance: 101 }, undefined, previous);
    expect(previous[0].window?.pages).toHaveLength(100);
    rows.acceptance[2000].title = "updated";
    revision.acceptance = hash("updated");
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 101 }, undefined, previous);
    expect(requests[0]).toMatchObject({ cursor: null, size: 20, condition: expect.any(String), window: null, status: 304 });
    expect(requests.slice(1).map(({ size }) => size)).toEqual([...Array<number>(20).fill(100), 20]);
    expect(refreshed.items.find(item => item.resourceId === "row-2000")?.title).toBe("updated");
    expect(refreshed.items).toHaveLength(2019);
  });

  it.each([0, 15, 20])("uses a complete first response after the window shrinks to %i items", async count => {
    const { rows, revision, requests } = taggedInboxFixture(2000);
    let previous = await loadInbox("ws", "owner", reviews, { acceptance: 1 });
    for (let depth = 2; depth <= 100; depth++) {
      previous = await loadInbox("ws", "owner", reviews, { acceptance: depth }, undefined, previous);
    }
    rows.acceptance.length = count;
    revision.acceptance = hash(["shrink", count]);
    requests.length = 0;
    const [result] = await loadInbox("ws", "owner", reviews, { acceptance: 100 }, undefined, previous);
    expect(requests).toEqual([expect.objectContaining({ size: 20, status: 200 })]);
    expect(result).toMatchObject({ hasMore: false, unavailable: false });
    expect(result.items.map(item => item.resourceId)).toEqual(rows.acceptance.map(item => item.id));
  });

  it("regroups a sequential 20-row window when a head deletion shifts all later cursors", async () => {
    const { rows, revision, requests } = taggedInboxFixture(2100);
    let previous = await loadInbox("ws", "owner", reviews, { acceptance: 1 });
    for (let depth = 2; depth <= 100; depth++) {
      previous = await loadInbox("ws", "owner", reviews, { acceptance: depth }, undefined, previous);
    }
    const oldRevision = revision.acceptance;
    rows.acceptance.shift();
    revision.acceptance = hash("shifted all boundaries");
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 100 }, undefined, previous);
    expect(requests[0]).toMatchObject({ cursor: null, size: 20, window: `v2.0.100.${oldRevision}`, status: 200 });
    expect(requests).toHaveLength(21);
    expect(requests.slice(1).every(({ size, condition, window }) => size === 100 && !condition && !window)).toBe(true);
    expect(requests.slice(2).map(({ cursor }) => cursor)).toEqual(Array.from({ length: 19 }, (_, index) => `row-${(index + 1) * 100}`));
    expect(refreshed.items.map(item => item.resourceId)).toEqual(rows.acceptance.slice(0, 2000).map(row => row.id));
  });

  it("regroups only the shifted small tail of a mixed window", async () => {
    const { rows, revision, requests } = taggedInboxFixture(2120);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 99 });
    const previous = await loadInbox("ws", "owner", reviews, { acceptance: 100 }, undefined, initial);
    const oldRevision = revision.acceptance;
    rows.acceptance.splice(1900, 1);
    revision.acceptance = hash("shifted small tail");
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 100 }, undefined, previous);
    expect(requests).toEqual([
      expect.objectContaining({ cursor: null, size: 100, window: `v2.19.5.${oldRevision}`, status: 304 }),
      expect.objectContaining({ cursor: "row-1899", size: 100, condition: null, window: null, status: 200 }),
    ]);
    expect(refreshed.items.map(item => item.resourceId)).toEqual(rows.acceptance.slice(0, 2000).map(row => row.id));
  });

  it.each(["insert", "delete"])("checks the small-group input cursor after a tail %s", async change => {
    const { rows, revision, requests, options } = taggedInboxFixture(200);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 9 });
    const oldDigests = initial[0].window?.pages?.slice(2).map(page => page.tag?.slice(12, 44)) ?? [];
    const oldRevision = revision.acceptance;
    if (change === "insert") rows.acceptance.splice(105, 0, { id: "inserted", title: "inserted" });
    else rows.acceptance.splice(119, 1);
    revision.acceptance = hash(change);
    options.window = proof => [...proof.split(".").slice(0, 3), ...oldDigests].join(".");
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 9 }, undefined, initial);
    expect(requests[0]).toMatchObject({ cursor: null, size: 100, window: `v2.1.4.${oldRevision}`, status: 304 });
    expect(requests.slice(1).map(({ size, cursor, condition }) => [size, cursor, condition])).toEqual([
      [20, "row-99", expect.any(String)], [20, rows.acceptance[119].id, null], [20, rows.acceptance[139].id, null], [20, rows.acceptance[159].id, null],
    ]);
    expect(refreshed.items.map(item => item.resourceId)).toEqual(rows.acceptance.slice(0, 180).map(row => row.id));
  });

  it("revalidates the rest of a mixed window when the digest list has only a prefix", async () => {
    const { rows, revision, requests, options } = taggedInboxFixture(180);
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 9 });
    rows.acceptance[176].title = "updated";
    revision.acceptance = hash("updated");
    options.window = proof => proof.split(".").slice(0, 3).join(".");
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 9 }, undefined, initial);
    expect(requests.map(({ cursor, size, status }) => [cursor, size, status])).toEqual([[null, 100, 304], ["row-119", 20, 304], ["row-139", 20, 304], ["row-159", 20, 200]]);
    expect(refreshed.items[176].title).toBe("updated");
  });

  it.each([110, 175])("completes a mixed window when the list changes from 135 to %i rows", async count => {
    const { rows, revision, requests } = taggedInboxFixture(175);
    const full = rows.acceptance.slice();
    rows.acceptance.length = 135;
    const initial = await loadInbox("ws", "owner", reviews, { acceptance: 9 });
    const oldRevision = revision.acceptance;
    rows.acceptance = full.slice(0, count);
    revision.acceptance = hash(count);
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 9 }, undefined, initial);
    expect(requests[0]).toMatchObject({ cursor: null, size: 100, window: `v2.1.2.${oldRevision}`, status: 304 });
    expect(requests.slice(1).map(({ cursor, size, status }) => [cursor, size, status])).toEqual(count === 110
      ? [["row-99", 20, 200]] : [["row-119", 20, 200], ["row-139", 20, 200], ["row-159", 20, 200]]);
    expect(refreshed.items.map(item => item.resourceId)).toEqual(rows.acceptance.map(row => row.id));
    expect(refreshed.hasMore).toBe(false);
  });

  it.each([
    { name: "missing", rewrite: () => undefined },
    { name: "wrong version", rewrite: (proof: string) => proof.replace(/^v2/, "v1") },
    { name: "wrong length", rewrite: (proof: string) => `${proof}0` },
  ])("regroups a sequential window with a $name v2 response", async ({ rewrite }) => {
    const { rows, revision, requests, options } = taggedInboxFixture(120);
    let previous = await loadInbox("ws", "owner", reviews, { acceptance: 1 });
    for (let depth = 2; depth <= 6; depth++) {
      previous = await loadInbox("ws", "owner", reviews, { acceptance: depth }, undefined, previous);
    }
    const oldRevision = revision.acceptance;
    rows.acceptance[110].visible = false;
    revision.acceptance = hash("revoked");
    options.window = rewrite;
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 6 }, undefined, previous);
    expect(requests.map(({ size, window }) => [size, window])).toEqual([[20, `v2.0.6.${oldRevision}`], [100, null], [20, null]]);
    expect(refreshed.items).toHaveLength(119);
    expect(refreshed.items.some(item => item.resourceId === "row-110")).toBe(false);
  });

  it.each([400, 403])("clears a mixed v2 window when the reopened tail returns %i", async status => {
    const { rows, revision, requests, errors } = taggedInboxFixture(180);
    const previous = await loadInbox("ws", "owner", reviews, { acceptance: 9 });
    rows.acceptance[161].visible = false;
    revision.acceptance = hash("revoked");
    errors.set("acceptance:160", status);
    requests.length = 0;

    const [refreshed] = await loadInbox("ws", "owner", reviews, { acceptance: 9 }, undefined, previous);
    expect(requests.slice(0, 2).map(({ cursor, status }) => [cursor, status])).toEqual([[null, 304], ["row-159", status]]);
    const retry = requests.slice(2);
    expect(retry.map(({ cursor }) => cursor)).toEqual(status === 400 ? [null, "row-99", "row-119", "row-139", "row-159"] : []);
    expect(retry.every(({ condition, window }) => !condition && !window)).toBe(true);
    expect(refreshed).toEqual({ feed: "acceptance", items: [], hasMore: false, partial: true, unavailable: true });
  });
});

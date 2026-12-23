import { afterEach, expect, it, vi } from "vitest";
import { loadFollowupStatuses, type InboxFollowup } from "../inbox-followup";

const item = (id: number): InboxFollowup => ({
  id: `item-${id}`, title: "任务", resourceId: `t${id}`, questionId: `q${id}`, source: "task", kind: "questions", href: `/w/ws/tasks/t${id}`,
});
const ok = (items: unknown[], workspaceId = "ws", userId = "owner") => ({
  ok: true, json: async () => ({ code: "ok", data: { workspaceId, userId, items } }),
});
const row = { taskId: "t1", questionId: "q1", state: "known", status: "running", questionState: "answered", questionSummary: "范围" };
afterEach(() => vi.unstubAllGlobals());

it("loads 50 independent Task questions in a single scoped read", async () => {
  const refs = Array.from({ length: 50 }, (_, i) => item(i));
  const fetch = vi.fn(async (_url: string, init?: RequestInit) => {
    const body = JSON.parse(String(init?.body));
    expect(body).toEqual({ workspaceId: "ws", items: refs.map(ref => ({ taskId: ref.resourceId, questionId: ref.questionId })) });
    expect(new Headers(init?.headers).has("Idempotency-Key")).toBe(false);
    return ok(refs.map(ref => ({ ...row, taskId: ref.resourceId, questionId: ref.questionId })));
  });
  vi.stubGlobal("fetch", fetch);
  const statuses = await loadFollowupStatuses("ws", refs, undefined, "owner");
  expect(fetch).toHaveBeenCalledExactlyOnceWith("/api/v1/task/followup-list", expect.objectContaining({ method: "POST", cache: "no-store" }));
  expect(statuses).toEqual(refs.map(ref => ({ id: ref.id, state: "known", status: "running", decision: "resolved", questionSummary: "范围" })));
});

it("keeps multiple questions, task progress and missing rows separate", async () => {
  const refs = [item(1), { ...item(2), resourceId: "t1" }, { ...item(3), questionId: undefined }, item(4)];
  vi.stubGlobal("fetch", vi.fn(async () => ok([row, { taskId: "t1", questionId: "q2", state: "missing" },
    { taskId: "t3", status: "completed", state: "known" }, { taskId: "t4", questionId: "q4", state: "unavailable" }])));
  expect(await loadFollowupStatuses("ws", refs, undefined, "owner")).toEqual([
    { id: "item-1", state: "known", status: "running", decision: "resolved", questionSummary: "范围" },
    { id: "item-2", state: "missing" }, { id: "item-3", state: "known", status: "completed" }, { id: "item-4", state: "unavailable" },
  ]);
});

it.each([
  ok([row], "other"), ok([row], "ws", "stranger"), ok([]), ok([{ ...row, questionId: "wrong", state: "missing" }]),
  ok([{ ...row, taskId: "wrong" }]), ok([{ ...row, questionState: undefined }]), ok([{ ...row, questionState: "unexpected" }]),
  ...[401, 403, 404, 503].map(status => ({ ok: false, status, json: async () => ({ code: "task.error", data: null }) })),
])("hides the follow-up without deleting it or retrying individual reads on an unverified batch %#", async reply => {
  const fetch = vi.fn(async () => reply);
  vi.stubGlobal("fetch", fetch);
  expect(await loadFollowupStatuses("ws", [item(1)], undefined, "owner")).toEqual([{ id: "item-1", state: "unavailable" }]);
  expect(fetch).toHaveBeenCalledTimes(1);
});

it("does not publish an aborted batch even when the transport completes", async () => {
  const controller = new AbortController();
  vi.stubGlobal("fetch", vi.fn(async () => { controller.abort(); return ok([row]); }));
  await expect(loadFollowupStatuses("ws", [item(1)], controller.signal, "owner")).rejects.toMatchObject({ name: "AbortError" });
});

it.each([{ resourceId: "" }, { resourceId: " invalid" }, { questionId: "超".repeat(257) }, { questionId: "q\0bad" }])("isolates a malformed saved reference from 49 valid entries %#", async invalid => {
  const refs = Array.from({ length: 50 }, (_, index) => item(index));
  refs[20] = { ...refs[20], ...invalid };
  const fetch = vi.fn(async (_url: string, init?: RequestInit) => {
    const { items } = JSON.parse(String(init?.body)) as { items: { taskId: string; questionId: string }[] };
    expect(items).toHaveLength(49);
    return ok(items.map(ref => ({ ...row, ...ref })));
  });
  vi.stubGlobal("fetch", fetch);
  const result = await loadFollowupStatuses("ws", refs, undefined, "owner");
  expect(result.filter(entry => entry.state === "known")).toHaveLength(49);
  expect(result[20]).toEqual({ id: refs[20].id, state: "unavailable" });
  expect(fetch).toHaveBeenCalledTimes(1);
});

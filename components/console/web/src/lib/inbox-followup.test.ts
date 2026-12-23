// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { loadFollowupStatuses, readInboxFollowing, saveInboxFollowing, type InboxFollowup } from "./inbox-followup";

const ref: InboxFollowup = { id: "native:skybot-question:q", source: "skybot", kind: "questions", title: "需要补充范围", href: "/w/ws/chat?conversation=c", resourceId: "q", nativeId: "skybot-question:q", conversationId: "c" };
afterEach(() => { localStorage.clear(); vi.unstubAllGlobals(); });
describe("inbox source follow-up", () => {
  it("isolates stored references by user and workspace and rejects foreign links", () => {
    saveInboxFollowing("owner", "ws", [ref]);
    expect(readInboxFollowing("owner", "ws")).toEqual([ref]);
    expect(readInboxFollowing("other", "ws")).toEqual([]);
    expect(readInboxFollowing("owner", "other")).toEqual([]);
    localStorage.setItem("fusion.inbox-following:owner:ws", JSON.stringify([{ ...ref, href: "https://untrusted.example" }]));
    expect(readInboxFollowing("owner", "ws")).toEqual([]);
  });
  it("separates machine references while preserving the cloud key", () => {
    saveInboxFollowing("owner", "ws", [ref]);
    saveInboxFollowing("owner", "ws", [{ ...ref, title: "机器事项" }], "machine:one");
    expect(readInboxFollowing("owner", "ws")).toEqual([ref]);
    expect(readInboxFollowing("owner", "ws", "machine:one")[0].title).toBe("机器事项");
    expect(readInboxFollowing("owner", "ws", "machine:two")).toEqual([]);
  });
  it.each([401, 403, 404, 503])("classifies native HTTP %s", async status => {
    vi.stubGlobal("fetch", vi.fn(async () => ({ ok: false, status, json: async () => ({ code: "error" }) })));
    expect(await loadFollowupStatuses("ws", [ref])).toEqual([{ id: ref.id, state: status === 503 ? "unavailable" : "missing" }]);
  });
  it.each([{ source: "other" }, { conversationId: "other" }, { resourceId: "other" }])("does not bind a native reference to another source identity", async mismatch => {
    const value = { id: ref.nativeId, source: mismatch.source ?? "skybot", sourceRef: { conversationId: mismatch.conversationId ?? "c", resourceId: mismatch.resourceId ?? "q" }, followup: { status: "running" } };
    vi.stubGlobal("fetch", vi.fn(async () => ({ ok: true, json: async () => ({ code: "ok", data: { items: [value] } }) })));
    expect(await loadFollowupStatuses("ws", [ref])).toEqual([{ id: ref.id, state: "unavailable" }]);
  });
  it("propagates cancellation instead of recording unavailability", async () => {
    const controller = new AbortController();
    controller.abort();
    vi.stubGlobal("fetch", vi.fn(async () => { throw new DOMException("aborted", "AbortError"); }));
    await expect(loadFollowupStatuses("ws", [ref], controller.signal)).rejects.toMatchObject({ name: "AbortError" });
  });
  it("keeps resolved decision and current execution progress as separate facts", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => ({ ok: true, json: async () => ({ code: "ok", data: { items: [{ id: ref.nativeId, source: "skybot", sourceRef: { conversationId: "c", resourceId: "q" }, state: "resolved", followup: { status: "running" } }] } }) })));
    expect(await loadFollowupStatuses("ws", [ref])).toEqual([{ id: ref.id, state: "known", status: "running", decision: "resolved" }]);
  });
  it("drops legacy assistant and exception followups on read", () => {
    const legacyAssistant = { ...ref, id: "native:a", source: "assistant" };
    const legacyException = { ...ref, id: "native:e", kind: "exceptions" };
    localStorage.setItem("fusion.inbox-following:owner:ws", JSON.stringify([ref, legacyAssistant, legacyException]));
    expect(readInboxFollowing("owner", "ws")).toEqual([ref]);
  });
  it("distinguishes deleted sources as missing from transient unavailability", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => ({ ok: true, json: async () => ({ code: "ok", data: { items: [], missingItemIds: [ref.nativeId] } }) })));
    expect(await loadFollowupStatuses("ws", [ref])).toEqual([{ id: ref.id, state: "missing" }]);
    const taskRef: InboxFollowup = { id: "acceptance:a1", source: "task", kind: "acceptance", title: "已删除任务", href: "/w/ws/tasks/t1", resourceId: "t1" };
    vi.stubGlobal("fetch", vi.fn(async () => ({ ok: false, status: 404, json: async () => ({ code: "task.not_found", info: "not found" }) })));
    expect(await loadFollowupStatuses("ws", [taskRef])).toEqual([{ id: taskRef.id, state: "missing" }]);
    vi.stubGlobal("fetch", vi.fn(async () => { throw new Error("unavailable"); }));
    expect(await loadFollowupStatuses("ws", [ref, taskRef])).toEqual([{ id: taskRef.id, state: "unavailable" }, { id: ref.id, state: "unavailable" }]);
  });
  it("keeps question decisions separate on the same Task and drops an inaccessible question", async () => {
    const common = { source: "task" as const, kind: "questions" as const, title: "共享任务", href: "/w/ws/tasks/t1", resourceId: "t1" };
    const fetch = vi.fn(async (input: string) => {
      if (input.endsWith("/task/followup-list")) return { ok: false, status: 404, json: async () => ({ code: "request.not_found" }) };
      const questions = [
        { id: "one", workspaceId: "ws", userId: "owner", state: "answered", message: "第一个问题" },
        { id: "two", workspaceId: "ws", userId: "another-user", state: "pending", message: "已撤权的问题" },
      ];
      return { ok: true, json: async () => ({ code: "ok", data: input.includes("question-list") ? questions : { taskId: "t1", status: "paused" } }) };
    });
    vi.stubGlobal("fetch", fetch);
    expect(await loadFollowupStatuses("ws", [
      { ...common, id: "new-one", questionId: "one" },
      { ...common, id: "new-two", questionId: "two" },
      { ...common, id: "legacy-task" },
    ], undefined, "owner")).toEqual([
      { id: "new-one", state: "known", status: "paused", decision: "resolved", questionSummary: "第一个问题" },
      { id: "new-two", state: "missing" },
      { id: "legacy-task", state: "known", status: "paused" },
    ]);
    expect(fetch.mock.calls.filter(([url]) => url.includes("question-list"))).toHaveLength(1);
    expect(fetch.mock.calls.filter(([url]) => url.includes("get-snapshot"))).toHaveLength(1);
  });
  it.each([["active", "running"], ["cancelled", "canceled"], ["completed", "completed"]])("reads a legacy chat follow-up in state %s from its original Work", async (state, status) => {
    const chat: InboxFollowup = { ...ref, id: "old-chat-work", resourceId: "work-1", nativeId: undefined };
    const fetch = vi.fn(async (_input: RequestInfo | URL) => ({ ok: true, json: async () => ({ code: "ok", data: [{ id: "work-1", conversationId: "c", state }] }) }));
    vi.stubGlobal("fetch", fetch);
    expect(await loadFollowupStatuses("ws", [chat])).toEqual([{ id: chat.id, state: "known", status }]);
    const url = new URL(String(fetch.mock.calls[0][0]), "http://test");
    expect(url.pathname).toBe("/api/v1/work/list");
    expect(url.searchParams.get("query")).toBe("work-1");
    expect(chat.href).toBe("/w/ws/chat?conversation=c");
  });
  it("does not rebind a legacy chat follow-up to another conversation", async () => {
    const chat = { ...ref, resourceId: "work-1", nativeId: undefined };
    vi.stubGlobal("fetch", vi.fn(async () => ({ ok: true, json: async () => ({ code: "ok", data: [{ id: "work-1", conversationId: "other", state: "completed" }] }) })));
    expect(await loadFollowupStatuses("ws", [chat])).toEqual([{ id: chat.id, state: "unavailable" }]);
  });
});

// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ChatProjectThread } from "./chat-projects";
import { listProjectPullRequests } from "./project-pull-requests";

const fetcher = vi.fn();
const thread = (id: string, extra = {}): ChatProjectThread => ({ id, workspaceId: "w", projectId: "p", parentConversationId: "main", ...extra } as ChatProjectThread);
const request = (threads = [thread("t")]) => ({ workspaceId: "w", projectId: "p", threads, environment: { kind: "cloud" as const } });
const detail = (id: string, extra = {}) => ({
  conversation: { id, workspaceId: "w", projectId: "p", threadId: id, parentConversationId: "main", ...extra },
  messages: [{ id: "m", conversationId: id, role: "assistant", text: "https://github.com/org/repo/pull/42", createdAt: "now" }],
});
const response = (data: unknown, status = 200) => new Response(JSON.stringify({ code: status === 200 ? "ok" : "failure", info: "failed", data }), { status, headers: { "Content-Type": "application/json" } });
beforeEach(() => { vi.stubGlobal("fetch", fetcher); fetcher.mockReset(); });
afterEach(() => { vi.unstubAllGlobals(); window.history.replaceState({}, "", "/"); });

it("最终正文没有链接时仍读取受管 PR 发布回执", async () => {
  fetcher.mockResolvedValue(response({ ...detail("t"), messages: [], events: [{ type: "thread.publication", data: { threadId: "t", provider: "github", number: 42, title: "真实交付", url: "https://github.com/org/repo/pull/42", branch: "skybot/t", baseBranch: "develop" } }] }));
  const result = await listProjectPullRequests(request());
  expect(result.items).toMatchObject([{ title: "真实交付", url: "https://github.com/org/repo/pull/42", sourceBranch: "skybot/t", targetBranch: "develop", sourceThreadIds: ["t"] }]);
});

it("读取真实持久会话并聚合归档来源，显式固定请求环境", async () => {
  window.history.replaceState({}, "", "/w/w/chat?environment=machine%3Aother");
  fetcher.mockImplementation(async (url: string) => response(detail(new URL(url, "http://local").searchParams.get("conversationId")!)));
  const result = await listProjectPullRequests(request([thread("t"), thread("old", { archived: true })]));
  expect(result.items[0].sourceThreadIds).toEqual(["t", "old"]);
  expect(result.failedThreadIds).toEqual([]);
  expect(new Headers(fetcher.mock.calls[0][1].headers).has("X-Fusion-Machine-ID")).toBe(false);
  expect(fetcher.mock.calls.every(([, init]) => init.method === "GET")).toBe(true);
});
it("读失败与空数据区分，部分可读结果保持来源", async () => {
  fetcher.mockResolvedValueOnce(response(detail("t"))).mockResolvedValueOnce(response(null, 500));
  const result = await listProjectPullRequests(request([thread("t"), thread("failed")]));
  expect(result.items).toHaveLength(1);
  expect(result.failedThreadIds).toEqual(["failed"]);
});
it.each([401, 403, 404])("权限或资源消失 %s 不返回旧内容", async status => {
  fetcher.mockResolvedValue(response(null, status));
  await expect(listProjectPullRequests(request())).rejects.toMatchObject({ status });
});
it("拒绝输入与响应跨项目污染", async () => {
  await expect(listProjectPullRequests(request([thread("t", { projectId: "foreign" })]))).rejects.toMatchObject({ code: "chat.thread_scope_mismatch" });
  expect(fetcher).not.toHaveBeenCalled();
  fetcher.mockResolvedValue(response(detail("t", { projectId: "foreign" })));
  await expect(listProjectPullRequests(request())).rejects.toMatchObject({ code: "chat.thread_scope_mismatch" });
});
it("讨论不要求execution threadId，禁止把主会话混入子讨论", async () => {
  fetcher.mockResolvedValueOnce(response(detail("t", { threadId: undefined, projectRole: "discussion" })));
  expect((await listProjectPullRequests(request([thread("t", { kind: "discussion" })]))).items).toHaveLength(1);
  fetcher.mockResolvedValueOnce(response(detail("t", { threadId: undefined, projectRole: "main" })));
  await expect(listProjectPullRequests(request([thread("t", { kind: "discussion" })]))).rejects.toMatchObject({ code: "chat.thread_scope_mismatch" });
});

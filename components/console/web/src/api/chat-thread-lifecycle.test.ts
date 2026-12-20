import { beforeEach, expect, it, vi } from "vitest";
import { archiveChatProjectThread } from "./chat-thread-lifecycle";
import { chatProjectThreadArchive } from "./generated/chat/chat";
vi.mock("./generated/chat/chat", () => ({ chatProjectThreadArchive: vi.fn() }));
const input = { workspaceId: "w", projectId: "p", conversationId: "c", archived: true, expectedRevision: 2, idempotencyKey: "stable" };
beforeEach(() => vi.clearAllMocks());
it("仅归档，保留revision与幂等键并隔离环境", async () => {
  vi.mocked(chatProjectThreadArchive).mockResolvedValue({ data: { id: "c", workspaceId: "w", projectId: "p", archived: true } } as never);
  await archiveChatProjectThread(input, { kind: "cloud" });
  expect(chatProjectThreadArchive).toHaveBeenCalledWith({ workspaceId: "w", projectId: "p", conversationId: "c", archived: true, expectedRevision: 2 }, { headers: { "Idempotency-Key": "stable", "X-Fusion-Machine-ID": "" } });
});
it("拒绝其他workspace或项目的响应", async () => {
  vi.mocked(chatProjectThreadArchive).mockResolvedValue({ data: { id: "c", workspaceId: "other", projectId: "p" } } as never);
  await expect(archiveChatProjectThread(input, { kind: "cloud" })).rejects.toMatchObject({ code: "chat.thread_scope_mismatch" });
});

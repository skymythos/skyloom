/** @vitest-environment jsdom */
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  archiveQuickChatConversation,
  archivedQuickChatsQueryKey,
  listArchivedQuickChats,
} from "./chat-conversation-archive";

vi.mock("./generated/chat/chat", () => ({
  chatConversationArchive: vi.fn(),
  chatConversationList: vi.fn(),
}));

vi.mock("../lib/seamless-sandbox-send", () => ({
  runWithCloudSandboxWake: vi.fn((fn: () => Promise<unknown>) => fn()),
}));

import { chatConversationArchive, chatConversationList } from "./generated/chat/chat";
import { runWithCloudSandboxWake } from "../lib/seamless-sandbox-send";

describe("chat-conversation-archive API", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("archives and restores quick chats via cloud sandbox wake", async () => {
    const updated = {
      id: "qc-1",
      userId: "u-1",
      workspaceId: "w-1",
      type: "agent_session",
      title: "Quick Chat",
      archived: true,
      lastMessagePreview: "上次回答",
      createdAt: "2026-12-01T00:00:00Z",
      updatedAt: "2026-12-02T00:00:00Z",
    };
    vi.mocked(chatConversationArchive).mockResolvedValue({
      code: "ok",
      info: "ok",
      data: updated as never,
    });

    const result = await archiveQuickChatConversation({
      workspaceId: "w-1",
      conversationId: "qc-1",
      archived: true,
    });

    expect(runWithCloudSandboxWake).toHaveBeenCalledWith(expect.any(Function), { workspaceId: "w-1" });
    expect(chatConversationArchive).toHaveBeenCalledWith({
      workspaceId: "w-1",
      conversationId: "qc-1",
      archived: true,
    });
    expect(result.archived).toBe(true);
    expect(archivedQuickChatsQueryKey("w-1", "u-1")).toEqual([
      "chat-archived-conversations",
      "w-1",
      "cloud",
      "u-1",
    ]);
  });

  it("fetches paginated archived quick chats across pages up to total", async () => {
    const firstBatch = Array.from({ length: 100 }, (_, i) => ({
      id: `qc-${i}`,
      title: `会话 ${i}`,
      archived: true,
    }));
    const secondBatch = [{ id: "qc-100", title: "会话 100", archived: true }];
    vi.mocked(chatConversationList)
      .mockResolvedValueOnce({ code: "ok", info: "ok", data: firstBatch as never, total: 101 })
      .mockResolvedValueOnce({ code: "ok", info: "ok", data: secondBatch as never, total: 101 });

    const page = await listArchivedQuickChats("w-1");

    expect(chatConversationList).toHaveBeenNthCalledWith(1, {
      workspaceId: "w-1",
      conversationType: "agent_session",
      archived: true,
      page: 1,
      size: 100,
    });
    expect(chatConversationList).toHaveBeenNthCalledWith(2, {
      workspaceId: "w-1",
      conversationType: "agent_session",
      archived: true,
      page: 2,
      size: 100,
    });
    expect(page.total).toBe(101);
    expect(page.items).toHaveLength(101);
  });
});

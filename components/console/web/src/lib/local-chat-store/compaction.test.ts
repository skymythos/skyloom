import { describe, expect, it } from "vitest";
import type { ChatConversationDetail, ChatConversationMessage, ChatConversationTurn } from "../types";
import { compactSnapshotForStorage } from "./compaction";
import { MAX_WINDOW_MESSAGES } from "./protocol";

function makeMessage(index: number, patch: Partial<ChatConversationMessage> = {}): ChatConversationMessage {
  return {
    id: `m-${index}`,
    ordinal: index + 1,
    conversationId: "conv-1",
    role: index % 2 === 0 ? "user" : "assistant",
    text: `message-${index}`,
    createdAt: "2026-12-01T00:00:00Z",
    ...patch,
  };
}

describe("compactSnapshotForStorage", () => {
  it("keeps paired prompt message ids in history.pageMessageIds when sliced window omits prompt", () => {
    const total = MAX_WINDOW_MESSAGES + 4;
    const promptIndex = 0;
    const latestTurn: ChatConversationTurn = {
      id: "turn-latest",
      conversationId: "conv-1",
      workspaceId: "ws-1",
      userId: "u-1",
      messageId: `m-${promptIndex}`,
      personalMemorySnapshotId: "snap-1",
      personalMemorySnapshotSha256: "sha-1",
      requestSha256: "req-1",
      status: "running",
      revision: 1,
      nextEventSequence: 1,
      createdAt: "2026-12-01T00:10:00Z",
      updatedAt: "2026-12-01T00:10:00Z",
    };
    const messages = Array.from({ length: total }, (_, index) =>
      makeMessage(index, index === total - 1 ? { role: "assistant", turnId: latestTurn.id } : {}),
    );
    const detail: ChatConversationDetail = {
      conversation: {
        id: "conv-1",
        userId: "u-1",
        workspaceId: "ws-1",
        type: "agent_session",
        title: "Long conversation",
        createdAt: "2026-12-01T00:00:00Z",
        updatedAt: "2026-12-01T00:10:00Z",
      },
      messages,
      turns: [latestTurn],
      history: {
        version: 1,
        snapshotCursor: 10,
        pageMessageIds: messages.map((msg) => msg.id),
        hasOlderMessages: false,
        hasNewerMessages: false,
        eventsComplete: true,
      },
    };

    const compacted = compactSnapshotForStorage(detail);

    expect(compacted.detail.messages.some((msg) => msg.id === `m-${promptIndex}`)).toBe(true);
    expect(compacted.detail.history?.pageMessageIds).toContain(`m-${promptIndex}`);
    expect(compacted.detail.history?.pageMessageIds).toEqual(compacted.detail.messages.map((msg) => msg.id));
    expect(compacted.detail.history?.hasOlderMessages).toBe(true);
  });
});

import { describe, expect, it } from "vitest";
import { mergePageMessageIds, stabilizePageMessageIds } from "./chat-timeline-order";
import type { ChatConversationMessage, ChatConversationTurn } from "./types";

const msg = (
  id: string,
  role: ChatConversationMessage["role"],
  createdAt: string,
  extra?: Partial<ChatConversationMessage>,
): ChatConversationMessage => ({
  id,
  conversationId: "chat-1",
  role,
  text: id,
  createdAt,
  ...extra,
});

describe("chat-timeline-order", () => {
  it("keeps authoritative primary window order while merging trimmed prefix and live SSE tail", () => {
    const messages = new Map<string, ChatConversationMessage>([
      ["u1", msg("u1", "user", "2026-12-03T11:11:00Z", { ordinal: 2, turnId: "t1" })],
      ["a1", msg("a1", "assistant", "2026-12-03T11:11:10Z", { ordinal: 3, turnId: "t1" })],
      ["u2", msg("u2", "user", "2026-12-03T11:58:00Z", { ordinal: 4, turnId: "t2" })],
      ["a2", msg("a2", "assistant", "2026-12-03T11:58:15Z", { ordinal: 5, turnId: "t2" })],
    ]);

    // 模拟 512KB 裁剪后的本地缓存只剩最后两条 [u2, a2]，与服务端完整窗口 [u1, a1, u2, a2] 合并。
    const merged = mergePageMessageIds(["u2", "a2"], ["u1", "a1", "u2", "a2"], {
      preferIncoming: true,
      messagesById: messages,
    });
    expect(merged).toEqual(["u1", "a1", "u2", "a2"]);

    // 模拟 SSE 在 user 消息还未写入前先推来 a2，使本地页变成 [u1, a1, a2]，再合并服务端 [u1, a1, u2, a2]。
    const sseFirstMerged = mergePageMessageIds(["u1", "a1", "a2"], ["u1", "a1", "u2", "a2"], {
      preferIncoming: true,
      messagesById: messages,
    });
    expect(sseFirstMerged).toEqual(["u1", "a1", "u2", "a2"]);
  });

  it("heals assistant-before-user inversion via ordinal and causal turn/main_input constraints", () => {
    const turns: ChatConversationTurn[] = [
      {
        id: "t1",
        conversationId: "chat-1",
        workspaceId: "ws-1",
        userId: "u",
        messageId: "u1",
        personalMemorySnapshotId: "",
        personalMemorySnapshotSha256: "",
        requestSha256: "sha1",
        status: "succeeded",
        revision: 2,
        nextEventSequence: 4,
        createdAt: "2026-12-03T11:11:00Z",
        updatedAt: "2026-12-03T11:11:10Z",
      },
      {
        id: "t2",
        conversationId: "chat-1",
        workspaceId: "ws-1",
        userId: "u",
        messageId: "u2",
        personalMemorySnapshotId: "",
        personalMemorySnapshotSha256: "",
        requestSha256: "sha2",
        status: "running",
        revision: 2,
        nextEventSequence: 4,
        createdAt: "2026-12-03T11:58:00Z",
        updatedAt: "2026-12-03T11:58:15Z",
      },
    ];

    // 场景 A：带 ordinal 的先答后问
    const withOrdinal = new Map<string, ChatConversationMessage>([
      ["u1", msg("u1", "user", "2026-12-03T11:11:00Z", { ordinal: 2, turnId: "t1" })],
      ["a1", msg("a1", "assistant", "2026-12-03T11:11:10Z", { ordinal: 3, turnId: "t1" })],
      ["a2", msg("a2", "assistant", "2026-12-03T11:58:15Z", { ordinal: 5, turnId: "t2" })],
      ["u2", msg("u2", "user", "2026-12-03T11:58:00Z", { ordinal: 4, turnId: "t2" })],
      ["in3", msg("in3", "user", "2026-12-03T11:59:00Z", { ordinal: 6, turnId: "t2", action: "main_input", mainInput: { id: "in3", messageId: "in3", turnId: "t2", state: "delivered", createdAt: "2026-12-03T11:59:00Z", updatedAt: "2026-12-03T11:59:02Z" } })],
      ["r3", msg("r3", "assistant", "2026-12-03T11:59:10Z", { ordinal: 7, turnId: "t2", action: "main_input_reply", inputId: "in3" })],
    ]);
    expect(stabilizePageMessageIds(["u1", "a1", "a2", "u2", "r3", "in3"], withOrdinal, turns)).toEqual([
      "u1",
      "a1",
      "u2",
      "a2",
      "in3",
      "r3",
    ]);

    // 场景 B：无 ordinal 旧快照下同 Turn / main_input 因果修复
    const legacyNoOrdinal = new Map<string, ChatConversationMessage>([
      ["u1", msg("u1", "user", "2026-12-03T11:11:00Z", { turnId: "t1" })],
      ["a1", msg("a1", "assistant", "2026-12-03T11:11:10Z", { turnId: "t1" })],
      ["a2", msg("a2", "assistant", "2026-12-03T11:58:15Z", { turnId: "t2" })],
      ["u2", msg("u2", "user", "2026-12-03T11:58:00Z", { turnId: "t2" })],
    ]);
    expect(stabilizePageMessageIds(["u1", "a1", "a2", "u2"], legacyNoOrdinal, turns, { healTimestamps: true })).toEqual([
      "u1",
      "a1",
      "u2",
      "a2",
    ]);
  });

  it("places disjoint windows in chronological order when secondary precedes or follows primary", () => {
    const messages = new Map<string, ChatConversationMessage>([
      ["u1", msg("u1", "user", "2026-12-03T11:10:00Z", { ordinal: 1 })],
      ["a1", msg("a1", "assistant", "2026-12-03T11:10:10Z", { ordinal: 2 })],
      ["u2", msg("u2", "user", "2026-12-03T11:20:00Z", { ordinal: 3 })],
      ["a2", msg("a2", "assistant", "2026-12-03T11:20:10Z", { ordinal: 4 })],
    ]);

    expect(
      mergePageMessageIds(["u1", "a1"], ["u2", "a2"], {
        preferIncoming: true,
        messagesById: messages,
      }),
    ).toEqual(["u1", "a1", "u2", "a2"]);

    expect(
      mergePageMessageIds(["u2", "a2"], ["u1", "a1"], {
        preferIncoming: true,
        messagesById: messages,
      }),
    ).toEqual(["u1", "a1", "u2", "a2"]);
  });

  it("estimates mixed ordinal and createdAt positions including orphan messages without turnId", () => {
    const messages = new Map<string, ChatConversationMessage>([
      ["u1", msg("u1", "user", "2026-12-03T11:10:00Z", { ordinal: 10, turnId: "t1" })],
      ["orphan-mid", msg("orphan-mid", "assistant", "2026-12-03T11:15:00Z")],
      ["u2", msg("u2", "user", "2026-12-03T11:20:00Z", { ordinal: 20, turnId: "t2" })],
      ["orphan-early", msg("orphan-early", "system", "2026-12-03T11:05:00Z")],
    ]);

    expect(stabilizePageMessageIds(["u2", "orphan-mid", "u1", "orphan-early"], messages, undefined)).toEqual([
      "orphan-early",
      "u1",
      "orphan-mid",
      "u2",
    ]);
  });

  it("avoids IEEE-754 precision collision on adjacent microsecond ordinals and resolves causalTurnMessageById", () => {
    const t1Ord = 1_796_299_564_633_000;
    const t2Ord = 1_796_299_564_633_001;
    const messages = new Map<string, ChatConversationMessage>([
      ["u1", msg("u1", "user", "2026-12-03T11:10:00.000Z", { ordinal: t1Ord, turnId: "t1" })],
      ["a1-unord", msg("a1-unord", "assistant", "2026-12-03T11:10:00.000Z", { turnId: "t1" })],
      ["sys-t2", msg("sys-t2", "system", "2026-12-03T11:10:00.001Z", { turnId: "t2" })],
      ["a2", msg("a2", "assistant", "2026-12-03T11:10:00.001Z", { ordinal: t2Ord, turnId: "t2" })],
    ]);

    expect(
      stabilizePageMessageIds(["a2", "a1-unord", "sys-t2", "u1"], messages, undefined, {
        causalTurnMessageById: new Map([["t2", "sys-t2"]]),
      }),
    ).toEqual(["u1", "a1-unord", "sys-t2", "a2"]);
  });

  it("preserves opaque reverse-ID cursor ordering when no ordinal or timestamp violation exists", () => {
    const messages = new Map<string, ChatConversationMessage>([
      ["z", msg("z", "assistant", "")],
      ["a", msg("a", "assistant", "")],
    ]);
    expect(stabilizePageMessageIds(["z", "a"], messages, undefined)).toEqual(["z", "a"]);
  });

  it("detects violation when an ordinal===0 message precedes an earlier turn via groupOrdinalAnchor", () => {
    const messages = new Map<string, ChatConversationMessage>([
      ["u2", msg("u2", "user", "2026-12-03T11:20:00Z", { turnId: "t2" })],
      ["u1", msg("u1", "user", "2026-12-03T11:10:00Z", { ordinal: 10, turnId: "t1" })],
      ["a1", msg("a1", "assistant", "2026-12-03T11:10:10Z", { ordinal: 11, turnId: "t1" })],
      ["a2", msg("a2", "assistant", "2026-12-03T11:20:10Z", { ordinal: 20, turnId: "t2" })],
    ]);
    expect(stabilizePageMessageIds(["u2", "u1", "a1", "a2"], messages, undefined)).toEqual([
      "u1",
      "a1",
      "u2",
      "a2",
    ]);
  });
});

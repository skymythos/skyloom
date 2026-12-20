import { describe, expect, it } from "vitest";
import type { ACPProjection } from "../components/agent-acp-frames";
import { buildConversationStreamItems, filterDeliveredTimelineMessages } from "./chat-stream-items";
import type { ChatConversationEvent, ChatConversationMessage, ChatConversationTurn } from "./types";

const makeTurn = (id: string, messageId: string, status: ChatConversationTurn["status"], retrySourceTurnId?: string): ChatConversationTurn => ({
  id,
  conversationId: "conv-1",
  workspaceId: "ws-1",
  userId: "user-1",
  messageId,
  retrySourceTurnId,
  status,
  revision: 1,
  nextEventSequence: 1,
  personalMemorySnapshotId: "",
  personalMemorySnapshotSha256: "",
  requestSha256: "sha",
  createdAt: "2026-12-03T10:00:00Z",
  updatedAt: "2026-12-03T10:00:00Z",
});

const emptyAcp = (turnId: string, message = ""): ACPProjection => ({
  turnId,
  items: message ? [{ type: "message", key: `${turnId}:msg`, text: message }] : [],
  tools: [],
  thoughts: "",
  message,
  permissions: [],
  completed: false,
  authorizationRequired: false,
});

describe("chat-stream-items", () => {
  it("suppresses queued turn.accepted user message before turn.running and reveals immediately on turn.running", () => {
    const m1: ChatConversationMessage = {
      id: "m1",
      conversationId: "conv-1",
      turnId: "t1",
      role: "user",
      text: "运行中问题",
      createdAt: "2026-12-03T10:00:00Z",
      deliveredAt: "2026-12-03T10:00:00Z",
    };
    const m2Queued: ChatConversationMessage = {
      id: "m2",
      conversationId: "conv-1",
      turnId: "t2",
      role: "user",
      text: "排队中问题",
      createdAt: "2026-12-03T10:00:01Z",
    };
    const acceptedEvent: ChatConversationEvent = {
      cursor: 2,
      turnId: "t2",
      sequence: 1,
      type: "turn.accepted",
      occurredAt: "2026-12-03T10:00:01Z",
      data: { status: "queued", messageId: "m2" },
    };

    const hiddenBeforeStart = filterDeliveredTimelineMessages({
      projectMainSelected: false,
      messages: [m1, m2Queued],
      turns: [makeTurn("t1", "m1", "running")],
      events: [acceptedEvent],
    });
    expect(hiddenBeforeStart.map((m) => m.id)).toEqual(["m1"]);

    const revealedOnRunning = filterDeliveredTimelineMessages({
      projectMainSelected: false,
      messages: [m1, m2Queued],
      turns: [makeTurn("t1", "m1", "succeeded"), makeTurn("t2", "m2", "queued")],
      events: [
        acceptedEvent,
        { cursor: 3, turnId: "t2", sequence: 2, type: "turn.running", occurredAt: "2026-12-03T10:00:05Z", data: { status: "running", messageId: "m2" } },
      ],
    });
    expect(revealedOnRunning.map((m) => m.id)).toEqual(["m1", "m2"]);
  });

  it("places live ACP anchor after persisted turn segments on retried turns without duplicating anchors", () => {
    const u1: ChatConversationMessage = {
      id: "u1",
      conversationId: "conv-1",
      turnId: "t1",
      role: "user",
      text: "原始问题",
      createdAt: "2026-12-03T10:00:00Z",
      deliveredAt: "2026-12-03T10:00:00Z",
    };
    const retryReply: ChatConversationMessage = {
      id: "retry-reply",
      conversationId: "conv-1",
      turnId: "t-retry",
      role: "assistant",
      text: "重试分段",
      nativeSequence: 5,
      createdAt: "2026-12-03T10:01:00Z",
    };
    const items = buildConversationStreamItems({
      isAgentSession: true,
      displayMessages: [u1, retryReply],
      turnForMessage: new Map([["u1", "t-retry"]]),
      persistedNativeSequences: new Map([["t-retry", 5]]),
      internalTurns: new Set(),
      acpProjectionByTurn: new Map([["t-retry", emptyAcp("t-retry", "重试实时尾段")]]),
      acpTurnById: new Map([
        ["t1", makeTurn("t1", "u1", "failed")],
        ["t-retry", makeTurn("t-retry", "u1", "running", "t1")],
      ]),
      memberNameByTurn: new Map(),
      assistantToolTurnIds: new Set(),
      questionAnchors: [],
      questionTurnIds: new Set(),
      events: [],
      proposals: [],
      labels: {
        agentExecutionFailed: "执行失败",
        agentHasCompleted: "已完成",
        agentIsProcessing: "处理中",
        agentAskedAQuestion: "发起提问",
      },
    });
    expect(items.map((item) => (item.kind === "message" ? item.message.id : item.id))).toEqual([
      "u1",
      "retry-reply",
      "acp:t-retry",
    ]);
  });
});

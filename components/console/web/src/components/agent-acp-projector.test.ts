import { describe, expect, it } from "vitest";
import type { Translator } from "../lib/i18n";
import type { ChatConversationEvent } from "../lib/types";
import { createACPTimelineProjector, projectACPTimeline } from "./agent-acp-projector";
import { acpStreamedTurnIds } from "./agent-acp-timeline";
import { orderedACPQuestions } from "./agent-acp-question-anchors";
import type { ACPQuestionAnchor } from "./agent-acp-frames";
import { filterDeliveredTimelineMessages } from "../lib/chat-stream-items";
import { projectThreadAttention } from "../lib/project-thread-attention";
import {
  buildQuestionAnchors,
  collectRawExecutionDetailTurnIds,
  createTimelineEventIndexer,
  filterDeliveredMessagesWithIndex,
} from "../features/workspace-chat/workspace-chat-timeline-projections";
import type { ChatConversationMessage, ChatConversationTurn } from "../lib/types";

function event(cursor: number, kind: string, extra: Record<string, unknown> = {}, turnId = "turn-1"): ChatConversationEvent {
  return { cursor, sequence: cursor, turnId, type: "agent.acp", occurredAt: "2026-01-01T00:00:00Z", data: { kind, ...extra } };
}

function freeze(value: unknown) {
  if (!value || typeof value !== "object" || Object.isFrozen(value)) return;
  Object.freeze(value);
  for (const nested of Object.values(value)) freeze(nested);
}

describe("会话拥有的 ACP 增量投影", () => {
  it("追加只解析新帧，复用未变Turn，并保持完整投影等价", () => {
    let reads = 0;
    const measured = (cursor: number, turnId: string) => {
      const frame = { text: "delta", get kind() { reads++; return "message"; } };
      return { ...event(cursor, "message", {}, turnId), data: frame };
    };
    const events = Array.from({ length: 2_000 }, (_, index) => measured(index + 1, `turn-${index % 20}`));
    const project = createACPTimelineProjector({ immutableEvents: true });
    const initial = project(events);
    reads = 0;
    const next = project([...events, measured(2_001, "turn-0")]);
    const incrementalReads = reads;
    reads = 0;
    projectACPTimeline([measured(2_001, "turn-0")]);
    expect(incrementalReads).toBe(reads);
    expect(next.find(turn => turn.turnId === "turn-1")).toBe(initial.find(turn => turn.turnId === "turn-1"));
    expect(next).toEqual(projectACPTimeline([...events, event(2_001, "message", { text: "delta" }, "turn-0")]));
  });

  it("工具/消息/权限后续更新不修改已发布快照，完成Turn仍接收后续信息", () => {
    const project = createACPTimelineProjector({ immutableEvents: true });
    const events = [event(1, "message", { text: "start" }), event(2, "tool", { toolId: "read", title: "Read", data: { input: "old", content: "partial", truncated: true } }), event(3, "permission", { permission: { id: "permission", title: "Run", options: [] } }), event(4, "completed")];
    const before = project(events);
    const saved = JSON.stringify(before);
    freeze(before);
    const appended = [...events, event(5, "tool", { toolId: "read", status: "completed", data: { input: "", content: "done", truncated: false } }), event(6, "permission_resolved", { requestId: "permission" }), event(7, "message", { text: "end" }), event(8, "thought", { text: "reason" })];
    expect(project(appended)).toEqual(projectACPTimeline(appended));
    expect(JSON.stringify(before)).toBe(saved);
    expect(before[0].tools[0].content).toBe("partial");
    expect(before[0].permissions).toHaveLength(1);
  });

  it("同cursor对象替换、历史前插、乱序与重复cursor都按完整语义回算", () => {
    const project = createACPTimelineProjector({ immutableEvents: true });
    const initial = [event(2, "message", { text: "B" }), event(4, "tool", { toolId: "read", title: "old" })];
    project(initial);
    const replaced = [initial[0], event(4, "tool", { toolId: "read", title: "new", data: { content: "authoritative metadata" } })];
    expect(project(replaced)).toEqual(projectACPTimeline(replaced));
    const loaded = [replaced[1], event(1, "message", { text: "A" }), replaced[0], event(2, "message", { text: "duplicate" })];
    const snapshot = loaded.slice();
    expect(project(loaded)).toEqual(projectACPTimeline(loaded));
    expect(loaded).toEqual(snapshot);
    expect(project(loaded)[0].message).toBe("ABduplicate");
  });

  it("新增/更新问题和后到创建事件重新定位，语言变化刷新工具标题与失败说明", () => {
    const project = createACPTimelineProjector({ immutableEvents: true });
    const zh: Translator = key => `zh:${key}`;
    const en: Translator = key => `en:${key}`;
    const events = [event(1, "message", { text: "start" }), { ...event(2, "tool", { toolId: "read" }), occurredAt: "2026-01-01T00:00:04Z" }, event(3, "failed", { errorCode: "timeout" })];
    project(events, [], zh);
    const questions: ACPQuestionAnchor[] = [{ id: "question", turnId: "turn-1", createdAt: "2026-01-01T00:00:02Z" }];
    expect(project(events, questions, zh)).toEqual(projectACPTimeline(events, questions, zh));
    const created = [...events, { ...event(4, "ignored", { id: "question", revision: 1, state: "pending" }), type: "question.updated" as ChatConversationEvent["type"] }];
    const before = project(created, questions, zh);
    expect(before).toEqual(projectACPTimeline(created, questions, zh));
    questions[0].createdAt = "invalid-time";
    expect(project(created, questions, en)).toEqual(projectACPTimeline(created, questions, en));
    expect(project(created, questions, en)[0].failed).toBe("en:chat.agentAcpTimeline.thisTurnTimedOutTryAgain");
    expect(before[0].failed).toBe("zh:chat.agentAcpTimeline.thisTurnTimedOutTryAgain");
  });

  it("全局顺序取首次实际创建投影的位置，纯问题Turn仍排在事件投影之后", () => {
    const events = [event(1, "private", {}, "later"), event(2, "message", { text: "first" }, "first"), event(3, "message", { text: "later" }, "later")];
    const project = createACPTimelineProjector({ immutableEvents: true });
    expect(project(events).map(turn => turn.turnId)).toEqual(["first", "later"]);
    const questions = [{ id: "missing", turnId: "only-question", createdAt: "invalid-time" }, { id: "early", turnId: "later", createdAt: "2026-01-01T01:00:00Z" }];
    expect(project(events, questions).map(turn => turn.turnId)).toEqual(["later", "first", "only-question"]);
    expect(project(events, questions)).toEqual(projectACPTimeline(events, questions));
  });

  it("窗口移除Turn会剔除缓存，reset后即使输入引用不变也重新派生", () => {
    const project = createACPTimelineProjector({ immutableEvents: true });
    const events = [event(1, "message", { text: "A" }, "a"), event(2, "message", { text: "B" }, "b")];
    const first = project(events);
    project(events.slice(0, 1));
    const restored = project(events);
    expect(restored[0]).toBe(first[0]);
    expect(restored[1]).not.toBe(first[1]);
    project.reset();
    expect(project(events)[0]).not.toBe(restored[0]);
    expect(project([])).toEqual([]);
  });

  it("未声明不可变来源的factory和legacy入口逐次读取可变payload", () => {
    const project = createACPTimelineProjector();
    const input = event(1, "message", { text: "before" });
    expect(project([input])[0].message).toBe("before");
    (input.data as { text: string }).text = "after";
    expect(project([input])[0].message).toBe("after");
    expect(projectACPTimeline([input])[0].message).toBe("after");
  });
});

it("问题索引与原find首匹配等价，支持非单调/非法时间和重复创建", () => {
  const events = [
    { ...event(1, "message"), occurredAt: "2026-01-01T00:00:09Z" },
    { ...event(2, "message"), occurredAt: "invalid-time" },
    { ...event(3, "message"), occurredAt: "2026-01-01T00:00:01Z" },
    { ...event(4, "ignored", { id: "created", revision: 1, state: "pending" }), type: "question.updated" as ChatConversationEvent["type"] },
    { ...event(5, "ignored", { id: "created" }), type: "question.requested" as ChatConversationEvent["type"] },
  ];
  const questions = [
    { id: "fallback", turnId: "turn-1", createdAt: "2026-01-01T00:00:05Z" },
    { id: "invalid", turnId: "turn-1", createdAt: "invalid-time" },
    { id: "created", turnId: "turn-1", createdAt: "2026-01-01T00:00:00Z" },
    { id: "created", turnId: "turn-1", createdAt: "2026-01-01T02:00:00Z" },
  ];
  expect(orderedACPQuestions(events, questions).map(({ id, order }) => ({ id, order }))).toEqual([
    { id: "fallback", order: 0.5 }, { id: "created", order: 4.5 }, { id: "invalid", order: Infinity },
  ]);
});

it("增量与完整投影一致保留连接器授权请求且不修改历史快照", () => {
  const project = createACPTimelineProjector({ immutableEvents: true });
  const initial: ChatConversationEvent[] = [
    event(1, "message", { text: "准备执行" }),
    { cursor: 2, sequence: 2, turnId: "turn-1", type: "connector.authorization_required", occurredAt: "2026-01-01T00:00:00Z", data: { workspaceId: "ws-1", provider: "feishu", reason: "authorization_required" } },
  ];
  const first = project(initial);
  freeze(first);
  const appended: ChatConversationEvent[] = [
    ...initial,
    { cursor: 3, sequence: 3, turnId: "turn-1", type: "connector.authorization_required", occurredAt: "2026-01-01T00:00:01Z", data: { workspaceId: "ws-1", provider: "feishu", reason: "missing_scope" } },
    { cursor: 4, sequence: 4, turnId: "turn-1", type: "connector.authorization_required", occurredAt: "2026-01-01T00:00:02Z", data: { workspaceId: "ws-1", provider: "lark", reason: "connection_unavailable" } },
  ];
  const next = project(appended);
  expect(first[0]!.authorizationRequests).toEqual([{ workspaceId: "ws-1", provider: "feishu", reason: "authorization_required" }]);
  expect(next).toEqual(projectACPTimeline(appended));
  expect(next[0]!.authorizationRequests).toEqual([
    { workspaceId: "ws-1", provider: "feishu", reason: "missing_scope" },
    { workspaceId: "ws-1", provider: "lark", reason: "connection_unavailable" },
  ]);
  const resolved = project([
    ...appended,
    { cursor: 5, sequence: 5, turnId: "turn-1", type: "connector.authorization_required", occurredAt: "2026-01-01T00:00:03Z", data: { workspaceId: "ws-1", connectorKind: "lark", connectorId: "conn-2", waitId: "wait-1", waitState: "authorized", provider: "feishu", reason: "missing_scope" } },
  ]);
  expect(resolved[0]!.authorizationRequests).toEqual([
    { workspaceId: "ws-1", connectorKind: "lark", connectorId: "conn-2", waitId: "wait-1", waitState: "authorized", provider: "feishu", reason: "missing_scope" },
    { workspaceId: "ws-1", provider: "lark", reason: "connection_unavailable" },
  ]);
});

it("回合收到 turn.canceled 或 turn.failed 后将未完结运行中工具收敛为对应终态且全量与增量等价", () => {
  const project = createACPTimelineProjector({ immutableEvents: true });
  const runningTool: ChatConversationEvent[] = [
    event(1, "tool", { toolId: "tool-1", title: "bash", status: "running", data: { input: "sleep 15" } }),
    event(2, "permission", { permission: { id: "perm-1", title: "Allow", options: [] } }),
  ];
  const initial = project(runningTool);
  expect(initial[0]!.tools[0]!.status).toBe("running");
  expect(initial[0]!.permissions).toHaveLength(1);
  freeze(initial);

  const canceledEvents: ChatConversationEvent[] = [
    ...runningTool,
    { cursor: 3, sequence: 3, turnId: "turn-1", type: "turn.canceled", occurredAt: "2026-01-01T00:00:05Z", data: {} },
  ];
  const afterCancel = project(canceledEvents);
  expect(afterCancel).toEqual(projectACPTimeline(canceledEvents));
  expect(afterCancel[0]!.tools[0]!.status).toBe("canceled");
  expect(afterCancel[0]!.permissions).toHaveLength(0);
  const canceledToolItem = afterCancel[0]!.items.find((item) => item.type === "tool");
  expect(canceledToolItem?.type === "tool" && canceledToolItem.tool.status).toBe("canceled");
  expect(initial[0]!.tools[0]!.status).toBe("running");

  const failedProject = createACPTimelineProjector({ immutableEvents: true });
  const failedEvents: ChatConversationEvent[] = [
    event(1, "tool", { toolId: "tool-done", title: "read", status: "completed" }),
    event(2, "tool", { toolId: "tool-run", title: "bash", status: "running" }),
    { cursor: 3, sequence: 3, turnId: "turn-1", type: "turn.failed", occurredAt: "2026-01-01T00:00:05Z", data: {} },
  ];
  const afterFail = failedProject(failedEvents);
  expect(afterFail).toEqual(projectACPTimeline(failedEvents));
  expect(afterFail[0]!.tools.map((t) => [t.id, t.status])).toEqual([
    ["tool-done", "completed"],
    ["tool-run", "failed"],
  ]);
});

describe("时间线事件增量索引器", () => {
  it("流式追加仅扫描新增尾部事件，且与全量投影完全等价并在压缩替换后自动重建", () => {
    const messages: ChatConversationMessage[] = [
      { id: "m-1", conversationId: "c-1", role: "user", text: "q1", turnId: "turn-1", createdAt: "2026-01-01T00:00:00Z", deliveredAt: "2026-01-01T00:00:00Z" },
      { id: "m-1-reply", conversationId: "c-1", role: "assistant", text: "a1", turnId: "turn-1", nativeSequence: 100, createdAt: "2026-01-01T00:00:01Z" },
      { id: "m-coord", conversationId: "c-1", role: "system", action: "project_thread_coordination", text: "internal", turnId: "turn-internal", createdAt: "2026-01-01T00:00:02Z" },
      { id: "m-live", conversationId: "c-1", role: "user", text: "q2", turnId: "turn-live", createdAt: "2026-01-01T00:00:03Z" },
      { id: "m-queued", conversationId: "c-1", role: "user", text: "q3", turnId: "turn-queued", createdAt: "2026-01-01T00:00:04Z" },
    ];
    const turns: ChatConversationTurn[] = [
      { id: "turn-1", conversationId: "c-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-1", personalMemorySnapshotId: "s", personalMemorySnapshotSha256: "h", requestSha256: "r", status: "succeeded", revision: 2, nextEventSequence: 101, createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:01Z" },
      { id: "turn-internal", conversationId: "c-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-coord", personalMemorySnapshotId: "s", personalMemorySnapshotSha256: "h", requestSha256: "r", status: "succeeded", revision: 2, nextEventSequence: 3, createdAt: "2026-01-01T00:00:02Z", updatedAt: "2026-01-01T00:00:02Z" },
      { id: "turn-live", conversationId: "c-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-live", personalMemorySnapshotId: "s", personalMemorySnapshotSha256: "h", requestSha256: "r", status: "running", revision: 2, nextEventSequence: 2, createdAt: "2026-01-01T00:00:03Z", updatedAt: "2026-01-01T00:00:03Z" },
      { id: "turn-queued", conversationId: "c-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-queued", personalMemorySnapshotId: "s", personalMemorySnapshotSha256: "h", requestSha256: "r", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-01-01T00:00:04Z", updatedAt: "2026-01-01T00:00:04Z" },
    ];
    let historicalTypeReads = 0;
    const historical: ChatConversationEvent[] = Array.from({ length: 500 }, (_, idx) => {
      const raw: ChatConversationEvent = {
        cursor: idx + 1,
        sequence: idx + 1,
        turnId: idx % 10 === 0 ? "turn-internal" : "turn-1",
        type: "agent.acp",
        occurredAt: "2026-01-01T00:00:00Z",
        data: { kind: idx % 5 === 0 ? "thought" : "message", sequence: idx + 1, text: "hist" },
      };
      return {
        ...raw,
        get type() {
          historicalTypeReads++;
          return "agent.acp" as const;
        },
      };
    });

    const indexer = createTimelineEventIndexer();
    const first = indexer(messages, turns, historical);
    expect(historicalTypeReads).toBeGreaterThan(0);

    historicalTypeReads = 0;
    const liveEvents: ChatConversationEvent[] = [
      ...historical,
      { cursor: 501, sequence: 1, turnId: "turn-live", type: "agent.acp", occurredAt: "2026-01-01T00:00:03Z", data: { kind: "thought", sequence: 1, text: "thinking" } },
      { cursor: 502, sequence: 2, turnId: "turn-live", type: "agent.acp", occurredAt: "2026-01-01T00:00:03Z", data: { kind: "message", sequence: 2, text: "hello" } },
      { cursor: 503, sequence: 3, turnId: "turn-live", type: "question.updated", occurredAt: "2026-01-01T00:00:03Z", data: { id: "q-1" } },
    ];
    const next = indexer(messages, turns, liveEvents);
    expect(historicalTypeReads).toBe(0);
    expect(next.attentionMessages).toBe(first.attentionMessages);

    const expectedAttention = projectThreadAttention(messages, turns, liveEvents);
    expect(next.attentionEvents).toEqual(expectedAttention.events);
    expect(next.publicRawEvents).toEqual(liveEvents.filter(e => !expectedAttention.internalTurns.has(e.turnId)));
    expect(next.rawExecutionDetailTurnIds).toEqual(collectRawExecutionDetailTurnIds(next.publicRawEvents));
    expect(next.streamedTurnIds).toEqual(acpStreamedTurnIds(liveEvents));
    expect(
      filterDeliveredMessagesWithIndex(false, next.attentionMessages, turns, next.startedTurnIds, next.queuedAcceptedMessages),
    ).toEqual(
      filterDeliveredTimelineMessages({ projectMainSelected: false, messages: expectedAttention.messages, turns, events: liveEvents }),
    );
    const questions = [{ id: "q-1", turnId: "fallback", createdAt: "2026-01-01T00:00:03Z", state: "pending" }] as never[];
    expect(buildQuestionAnchors(questions, undefined, [], next.questionParentTurns)).toEqual(buildQuestionAnchors(questions, liveEvents, []));

    const compacted = [liveEvents[500]!, liveEvents[501]!];
    const rebuilt = indexer(messages, turns, compacted);
    expect(rebuilt.attentionEvents).toEqual(projectThreadAttention(messages, turns, compacted).events);
    expect(rebuilt.streamedTurnIds).toEqual(acpStreamedTurnIds(compacted));
  });
});

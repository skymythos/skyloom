import { describe, expect, it } from "vitest";
import { appendChatEvent, chatEventCursor, compactTerminalTurnEvents, healCachedConversationDetail, healUnpagedConversationDetail, mergeChatHistoryPage, chatEventNeedsSnapshot, chatSnapshotNeedsRecovery, mergeChatSnapshot } from "./chat-event-projection";
import { projectACPTimeline } from "../components/agent-acp-timeline";
import type { ClientChatHistory } from "./chat-event-history";
import type { ChatConversationDetail, ChatConversationEvent } from "./types";

const event = (cursor: number, type: ChatConversationEvent["type"] = "agent.acp"): ChatConversationEvent => ({ cursor, sequence: cursor, turnId: "turn", type, data: { kind: "message", text: "增量" }, occurredAt: "2026-09-14T00:00:00Z" });
const detail = { conversation: { id: "chat" }, messages: [], turns: [{ id: "turn", status: "running", revision: 4 }], events: [event(7)] } as unknown as ChatConversationDetail;

describe("会话事件投影", () => {
  it("原生输入回执更新时刷新消息权威状态", () => {
    expect(chatEventNeedsSnapshot(detail, { ...event(8), data: { kind: "input", inputId: "input", inputState: "delivered" } })).toBe(true);
  });
  it("输入事件领先快照时继续恢复，更新的回执不被旧事件降级", () => {
    const inputEvent = { ...event(8), occurredAt: "2026-11-02T00:00:02Z", data: { kind: "input", inputId: "input", inputState: "delivered" } };
    const snapshot = { ...detail, messages: [{ id: "message", conversationId: "chat", role: "user", text: "补充", createdAt: "", mainInput: { id: "input", messageId: "message", turnId: "turn", state: "accepted", createdAt: "", updatedAt: "2026-11-02T00:00:01Z" } }], events: [inputEvent] } as ChatConversationDetail;
    expect(chatSnapshotNeedsRecovery(snapshot)).toBe(true);
    expect(chatSnapshotNeedsRecovery({ ...snapshot, messages: [] })).toBe(true);
    const receipt = snapshot.messages[0].mainInput!;
    expect(chatSnapshotNeedsRecovery({ ...snapshot, messages: [{ ...snapshot.messages[0], mainInput: { ...receipt, state: "delivered", updatedAt: inputEvent.occurredAt } }] })).toBe(false);
    expect(chatSnapshotNeedsRecovery({ ...snapshot, messages: [{ ...snapshot.messages[0], mainInput: { ...receipt, state: "unknown", updatedAt: "2026-11-02T00:00:03Z" } }] })).toBe(false);
  });
  it("追加事件且拒绝重复和倒序，不伪造修订号", () => {
    const next = appendChatEvent(detail, event(9));
    expect(next.events?.map((value) => value.cursor)).toEqual([7, 9]);
    expect(appendChatEvent(next, event(9))).toBe(next);
    expect(appendChatEvent(next, event(8))).toBe(next);
    expect(next.turns).toBe(detail.turns);
  });
  it("快照返回时保留在途事件，后续快照覆盖已包含事件", () => {
    const current = appendChatEvent(detail, event(9));
    const snapshot = { ...detail, events: [event(7), event(8)] };
    expect(mergeChatSnapshot(current, snapshot).events?.map((value) => value.cursor)).toEqual([7, 8, 9]);
    expect(mergeChatSnapshot(current, { ...snapshot, events: [event(7), event(8), event(9)] }).events).toHaveLength(3);
    expect(mergeChatSnapshot(current, { ...snapshot, conversation: { ...snapshot.conversation, id: "other" } }).events).toHaveLength(2);
  });
  it.each([[0, 0], [undefined, 0], [0, undefined], [undefined, undefined]])("未版本化消息 %s → %s 接受 HTTP 的已编辑正文", (oldRevision, nextRevision) => {
    const before = { id: "queued", conversationId: "chat", role: "user" as const, createdAt: "", text: "编辑前", contentRevision: oldRevision, content: [{ type: "text" as const, text: "编辑前" }] };
    const after = { ...before, text: "编辑后", contentRevision: nextRevision, content: [{ type: "text" as const, text: "编辑后" }] };
    const oldEvent = { ...event(7, "message.updated"), data: { message: before } };
    const current = { ...detail, messages: [before], events: [oldEvent] };
    const snapshot = { ...detail, messages: [after], events: [oldEvent] };
    expect(mergeChatSnapshot(current, snapshot).messages[0]).toMatchObject({ id: "queued", text: "编辑后", content: [{ type: "text", text: "编辑后" }] });
  });
  it("未版本化事件按游标更新消息，快照之后的新事件仍可覆盖旧快照", () => {
    const before = { id: "queued", conversationId: "chat", role: "user" as const, createdAt: "", text: "旧文本", contentRevision: 0, content: [{ type: "text" as const, text: "旧文本" }] };
    const after = { ...before, text: "事件新文本", content: [{ type: "text" as const, text: "事件新文本" }] };
    const current = { ...detail, messages: [before] };
    const updated = { ...event(9, "message.updated"), data: { message: after } };
    const next = appendChatEvent(current, updated);
    expect(next.messages[0].text).toBe("事件新文本");
    expect(mergeChatSnapshot(next, { ...current, events: [event(7), event(8)] }).messages[0].text).toBe("事件新文本");
    expect(appendChatEvent(next, updated)).toBe(next);
  });
  it("旧版或无版本快照不能覆盖已有正版本内容", () => {
    const message = { id: "answer", conversationId: "chat", role: "assistant" as const, createdAt: "", text: "正版本", contentRevision: 3, content: [{ type: "text" as const, text: "正版本" }] };
    const old = { ...message, contentRevision: 0, text: "旧内容", content: [{ type: "text" as const, text: "旧内容" }] };
    expect(mergeChatSnapshot({ ...detail, messages: [message] }, { ...detail, messages: [old] }).messages[0].text).toBe("正版本");
    const update = { ...event(9, "message.updated"), data: { message: old } };
    expect(appendChatEvent({ ...detail, messages: [message] }, update).messages[0].text).toBe("正版本");
  });
  it("正式消息 SSE 幂等 upsert 并拒绝旧版本，迟到快照保留更新", () => {
    const message = { id: "answer", conversationId: "chat", role: "assistant" as const, createdAt: "", contentRevision: 2, content: [{ type: "text" as const, text: "实时文本" }, { type: "ui" as const, id: "card", format: "fusion.ui/1", candidate: {} }] };
    const updated = { ...event(9, "message.updated"), data: { message } };
    const current = appendChatEvent(detail, updated);
    expect(current.messages).toHaveLength(1);
    expect(current.messages[0]).toMatchObject({ id: "answer", text: "实时文本", contentRevision: 2 });
    expect(appendChatEvent(current, updated)).toBe(current);
    const older = appendChatEvent(current, { ...updated, cursor: 10, data: { message: { ...message, contentRevision: 1, content: [{ type: "text", text: "旧版" }] } } });
    expect(older.messages[0].text).toBe("实时文本");
    const snapshot = { ...detail, messages: [{ ...message, text: "旧版", contentRevision: 1, content: [{ type: "text" as const, text: "旧版" }] }], events: [event(7), event(8)] };
    const merged = mergeChatSnapshot(older, snapshot);
    expect(merged.messages).toHaveLength(1);
    expect(merged.messages[0]).toMatchObject({ text: "实时文本", contentRevision: 2 });
    expect(merged.events?.map(item => item.cursor)).toEqual([7, 8, 9, 10]);
    expect(chatEventNeedsSnapshot(detail, detail.events![0]!)).toBe(false);
    expect(chatEventNeedsSnapshot(detail, updated)).toBe(false);
    const summaryUpdated = { ...event(11, "message.updated"), data: { message: { ...message, action: "project_thread_summary", contentRevision: 3 } } };
    expect(chatEventNeedsSnapshot(detail, summaryUpdated)).toBe(true);
  });
  it("拒绝跨会话或不完整的消息事件并请求快照", () => {
    const invalid = { ...event(8, "message.updated"), data: { message: { id: "other", conversationId: "different", role: "assistant", createdAt: "", content: [] } } };
    expect(appendChatEvent(detail, invalid).messages).toEqual([]);
    expect(chatEventNeedsSnapshot(detail, invalid)).toBe(true);
  });
  it("助手成功事件里的正式消息立即进入正文，同时仍刷新 Turn 状态", () => {
    const message = { id: "answer", conversationId: "chat", role: "assistant", createdAt: "", contentRevision: 3, content: [{ type: "ui", id: "card", format: "fusion.ui/1", candidate: {} }] };
    const succeeded = { ...event(8, "turn.succeeded"), data: { message } };
    expect(appendChatEvent(detail, succeeded).messages[0]).toMatchObject({ id: "answer", text: "", contentRevision: 3, content: message.content });
    expect(chatEventNeedsSnapshot(detail, succeeded)).toBe(true);
  });
  it("快照事件已越过写入但消息查询落后时，从同一快照内的正式事件补全", () => {
    const message = { id: "answer", conversationId: "chat", role: "assistant", createdAt: "", contentRevision: 1, content: [{ type: "text", text: "已提交正文" }] };
    const updated = { ...event(9, "message.updated"), data: { message } };
    const current = appendChatEvent(detail, updated);
    const snapshot = { ...detail, messages: [], events: [event(7), updated] };
    expect(mergeChatSnapshot(current, snapshot).messages[0]).toMatchObject({ id: "answer", text: "已提交正文" });
  });
  it("高频活动不拉快照，终态、提案及未知 Turn 补全权威字段", () => {
    for (const type of ["agent.acp", "tool.activity", "plan.updated", "question.requested"] as const) expect(chatEventNeedsSnapshot(detail, event(8, type))).toBe(false);
    for (const type of ["turn.accepted", "turn.running", "turn.succeeded", "turn.failed", "turn.canceled", "proposal.created", "collaboration.completed"] as const) expect(chatEventNeedsSnapshot(detail, event(8, type))).toBe(true);
    expect(chatEventNeedsSnapshot(detail, { ...event(8), turnId: "new" })).toBe(true);
  });
  it("实时更新用量并在清空上下文后拒绝旧用量", () => {
    const usageEvent = { ...event(8), data: { kind: "usage", contextUsage: { usedTokens: 42, capacityTokens: 100, estimated: false } } };
    expect(appendChatEvent(detail, usageEvent).contextUsage?.usedTokens).toBe(42);
    const reset = { ...detail, conversation: { ...detail.conversation, contextStartAt: "2026-09-15T00:00:00Z" } };
    expect(appendChatEvent(reset, usageEvent).contextUsage).toBeUndefined();
  });
  it("终态日志与快照不一致时继续恢复", () => {
    expect(chatSnapshotNeedsRecovery(appendChatEvent(detail, event(8, "turn.succeeded")))).toBe(true);
    expect(chatSnapshotNeedsRecovery(detail)).toBe(false);
  });

});


describe("分页历史与实时游标隔离", () => {
  const message = (id: string) => ({ id, conversationId: "chat", role: "assistant" as const, text: id, createdAt: "" });
  const page = (ids: string[], cursor = 100): ChatConversationDetail => ({ ...detail, messages: ids.map(message), events: [], history: { version: 1, snapshotCursor: cursor, pageMessageIds: ids, hasOlderMessages: true, hasNewerMessages: false, nextBefore: { ordinal: 50, id: ids[0] }, eventsComplete: false } });
  it("过滤历史的高游标不能推进订阅，SSE仍可插入较低游标并仅由实时回执推进", () => {
    const current = { ...page(["new"]), events: [event(800)] };
    expect(chatEventCursor(current)).toBe(100);
    const next = appendChatEvent(current, event(101));
    expect(chatEventCursor(next)).toBe(101);
    expect(next.events?.map(value => value.cursor)).toEqual([101, 800]);
    expect(chatSnapshotNeedsRecovery({ ...current, events: [event(800, "turn.succeeded")] })).toBe(false);
  });
  it("前插连续旧页及后台快照保留已加载历史、初始基点和真实在途正文", () => {
    const latest = { ...page(["new"]), history: { ...page(["new"]).history!, eventsComplete: true } };
    const older = { ...page(["old"]), history: { ...page(["old"]).history!, eventsComplete: true, nextBefore: { ordinal: 1, id: "old" } } };
    const loaded = mergeChatHistoryPage(latest, older);
    const live = appendChatEvent(loaded, { ...event(120, "message.updated"), data: { message: message("live") } });
    const withFiltered = { ...live, events: [...live.events!, { ...event(900, "message.updated"), data: { message: message("filtered-only") } }] };
    const refreshed = mergeChatSnapshot(withFiltered, page(["new"], 110));
    expect(refreshed.messages.map(value => value.id)).toEqual(["old", "new", "live"]);
    expect(refreshed.history).toMatchObject({ snapshotCursor: 100, liveCursor: 120, nextBefore: { ordinal: 1, id: "old" } });
    expect(chatEventCursor(refreshed)).toBe(120);
    expect(mergeChatHistoryPage(refreshed, { ...older, conversation: { ...older.conversation, id: "other" } })).toBe(refreshed);
  });
});


it("分页刷新接受相同正文版本的引用元数据，前插旧页不反向覆盖当前引用", () => {
  const before = { id: "answer", conversationId: "chat", role: "assistant" as const, text: "正文", contentRevision: 2, createdAt: "", threadReferences: [] };
  const history = { version: 1 as const, snapshotCursor: 100, pageMessageIds: ["answer"], hasOlderMessages: false, hasNewerMessages: false, eventsComplete: true };
  const current = { ...detail, messages: [before], history };
  const references = [{ projectId: "project", conversationId: "child", relation: "receipt", title: "更新后的子线程标题" }] as ChatConversationDetail["messages"][number]["threadReferences"];
  const incoming = { ...current, messages: [{ ...before, text: "相同版本不覆盖正文", threadReferences: references }] };
  const merged = mergeChatSnapshot(current, incoming);
  expect(merged.messages[0].text).toBe("正文");
  expect(merged.messages[0].threadReferences).toEqual(references);
  expect(mergeChatHistoryPage(merged, current).messages[0].threadReferences).toEqual(references);
});

describe("冷态无分页暂存快照合并", () => {
  it("已分页历史合并冷态合成无 history 快照时保留历史助手消息、标题、用量与高游标", () => {
    const current: ChatConversationDetail = {
      conversation: {
        id: "chat-cold",
        userId: "user-1",
        workspaceId: "ws-1",
        projectId: "proj-1",
        projectRole: "main",
        type: "agent_session",
        runtimeId: "pi",
        title: "分析项目架构",
        createdAt: "2026-11-28T10:00:00Z",
        updatedAt: "2026-11-28T11:00:00Z",
      },
      messages: [
        { id: "m-1", conversationId: "chat-cold", role: "user", text: "你分析下这个项目主要是做什么", createdAt: "2026-11-28T10:00:00Z" },
        { id: "m-2", conversationId: "chat-cold", role: "assistant", text: "这个项目 LoopForge 是一个 AI 软件交付工作台。", turnId: "t-1", contentRevision: 2, createdAt: "2026-11-28T10:00:10Z" },
      ],
      turns: [
        { id: "t-1", conversationId: "chat-cold", workspaceId: "ws-1", userId: "user-1", messageId: "m-1", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha1", status: "succeeded", revision: 3, nextEventSequence: 5, createdAt: "2026-11-28T10:00:00Z", updatedAt: "2026-11-28T10:00:10Z" },
      ],
      events: [
        { cursor: 50, sequence: 5, turnId: "t-1", type: "turn.succeeded", data: { status: "succeeded" }, occurredAt: "2026-11-28T10:00:10Z" },
      ],
      contextUsage: { usedTokens: 4100, capacityTokens: 128000, estimated: false },
      history: {
        version: 1,
        snapshotCursor: 50,
        liveCursor: 50,
        hasOlderMessages: true,
        hasNewerMessages: false,
        nextBefore: { ordinal: 100, id: "m-1" },
        pageMessageIds: ["m-1", "m-2"],
        eventsComplete: true,
        sourceEpoch: "epoch-a",
      },
    };

    // 模拟后端 buildWakeConversationDetail 返回的冷态合成详情：无 history、仅有刚发出的消息、空 title、合成 cursor=1。
    const coldSynthetic: ChatConversationDetail = {
      conversation: {
        id: "chat-cold",
        userId: "user-1",
        workspaceId: "ws-1",
        type: "agent_session",
        runtimeId: "pi",
        title: "",
        createdAt: "2026-11-28T11:40:00Z",
        updatedAt: "2026-11-28T11:40:00Z",
      },
      messages: [
        { id: "m-3", conversationId: "chat-cold", role: "user", text: "他有什么特别好的点吗？", turnId: "t-2", createdAt: "2026-11-28T11:40:00Z", deliveredAt: "2026-11-28T11:40:00Z" },
      ],
      turns: [
        { id: "t-2", conversationId: "chat-cold", workspaceId: "ws-1", userId: "user-1", messageId: "m-3", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha2", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-28T11:40:00Z", updatedAt: "2026-11-28T11:40:00Z" },
      ],
      events: [
        { cursor: 1, sequence: 1, turnId: "t-2", type: "turn.accepted", data: { status: "queued" }, occurredAt: "2026-11-28T11:40:00Z" },
      ],
    };

    const merged = mergeChatSnapshot(current, coldSynthetic);
    expect(merged.messages.map((m) => m.id)).toEqual(["m-1", "m-2", "m-3"]);
    expect(merged.messages[1]?.text).toBe("这个项目 LoopForge 是一个 AI 软件交付工作台。");
    expect(merged.turns?.map((t) => t.id)).toEqual(["t-1", "t-2"]);
    expect(merged.conversation.title).toBe("分析项目架构");
    expect(merged.conversation.projectId).toBe("proj-1");
    expect(merged.conversation.projectRole).toBe("main");
    expect(merged.contextUsage?.usedTokens).toBe(4100);
    expect(merged.history).toMatchObject({
      version: 1,
      snapshotCursor: 50,
      liveCursor: 50,
      hasOlderMessages: true,
      pageMessageIds: ["m-1", "m-2", "m-3"],
      sourceEpoch: "epoch-a",
    });
    expect(merged.events?.map((e) => e.cursor)).toEqual([50]);

    // 沙箱唤醒后收到 Runner 分页快照，应平滑合并而不丢历史。
    const runnerPaged: ChatConversationDetail = {
      ...current,
      messages: [
        ...current.messages,
        { id: "m-3", conversationId: "chat-cold", role: "user", text: "他有什么特别好的点吗？", turnId: "t-2", createdAt: "2026-11-28T11:40:00Z", deliveredAt: "2026-11-28T11:40:00Z" },
        { id: "m-4", conversationId: "chat-cold", role: "assistant", text: "它的核心优势是 SOP 编排和隔离执行。", turnId: "t-2", contentRevision: 1, createdAt: "2026-11-28T11:40:08Z" },
      ],
      turns: [
        ...current.turns!,
        { id: "t-2", conversationId: "chat-cold", workspaceId: "ws-1", userId: "user-1", messageId: "m-3", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha2", status: "succeeded", revision: 3, nextEventSequence: 3, createdAt: "2026-11-28T11:40:00Z", updatedAt: "2026-11-28T11:40:08Z" },
      ],
      events: [],
      history: {
        version: 1,
        snapshotCursor: 55,
        hasOlderMessages: true,
        hasNewerMessages: false,
        nextBefore: { ordinal: 100, id: "m-1" },
        pageMessageIds: ["m-1", "m-2", "m-3", "m-4"],
        eventsComplete: false,
        sourceEpoch: "epoch-a",
      },
    };
    const afterWake = mergeChatSnapshot(merged, runnerPaged);
    expect(afterWake.messages.map((m) => m.id)).toEqual(["m-1", "m-2", "m-3", "m-4"]);
    expect(afterWake.turns?.find((t) => t.id === "t-2")?.status).toBe("succeeded");

    // 跨 sourceEpoch 重建时允许刷新为新纪元快照。
    const newEpochSnapshot: ChatConversationDetail = {
      ...runnerPaged,
      messages: [runnerPaged.messages[3]!],
      history: { ...runnerPaged.history!, pageMessageIds: ["m-4"], sourceEpoch: "epoch-b" },
    };
    expect(mergeChatSnapshot(afterWake, newEpochSnapshot).messages.map((m) => m.id)).toEqual(["m-4"]);
  });

  it("自愈无分页错序消息时间线与已有回复却仍标 queued 的 Turn，并在合并冷态快照时保留 deliveredAt/mainInput", () => {
    const outOfOrder: ChatConversationDetail = {
      conversation: {
        id: "chat-heal",
        userId: "user-1",
        workspaceId: "ws-1",
        projectId: "proj-1",
        projectRole: "main",
        type: "agent_session",
        title: "项目主会话",
        createdAt: "2026-11-28T06:11:00Z",
        updatedAt: "2026-11-28T19:48:10Z",
      },
      messages: [
        { id: "m-u1", conversationId: "chat-heal", role: "user", text: "你分析下这个项目主要是做什么", turnId: "t-1", createdAt: "2026-11-28T18:43:05Z" },
        { id: "m-u2", conversationId: "chat-heal", role: "user", text: "他有什么特别好的点吗？", turnId: "t-2", createdAt: "2026-11-28T19:48:09Z" },
        { id: "m-a0", conversationId: "chat-heal", role: "assistant", text: "当前项目目录结构如下", turnId: "t-0", createdAt: "2026-11-28T06:11:00Z" },
        { id: "m-a1", conversationId: "chat-heal", role: "assistant", text: "这个项目 LoopForge 是一个 AI 软件交付工作台。", turnId: "t-1", createdAt: "2026-11-28T18:43:20Z" },
      ],
      turns: [
        { id: "t-1", conversationId: "chat-heal", workspaceId: "ws-1", userId: "user-1", messageId: "m-u1", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha1", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-28T18:43:05Z", updatedAt: "2026-11-28T18:43:20Z" },
        { id: "t-2", conversationId: "chat-heal", workspaceId: "ws-1", userId: "user-1", messageId: "m-u2", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha2", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-28T19:48:09Z", updatedAt: "2026-11-28T19:48:09Z" },
      ],
      events: [],
    };
    const healed = healUnpagedConversationDetail(outOfOrder);
    expect(healed.messages.map((m) => m.id)).toEqual(["m-a0", "m-u1", "m-a1", "m-u2"]);
    expect(healed.turns?.find((t) => t.id === "t-1")?.status).toBe("succeeded");
    expect(healed.turns?.find((t) => t.id === "t-2")?.status).toBe("queued");

    const ordinalOutOfOrder: ChatConversationDetail = {
      ...outOfOrder,
      messages: [
        { id: "m-2", conversationId: "chat-heal", role: "assistant", text: "第二条", ordinal: 2, createdAt: "2026-11-28T18:00:00Z" },
        { id: "m-1", conversationId: "chat-heal", role: "user", text: "第一条", ordinal: 1, createdAt: "2026-11-28T18:05:00Z" },
      ],
      turns: [],
    };
    expect(healUnpagedConversationDetail(ordinalOutOfOrder).messages.map((m) => m.id)).toEqual(["m-1", "m-2"]);

    const deliveredBase: ChatConversationDetail = {
      conversation: {
        id: "chat-main",
        userId: "user-1",
        workspaceId: "ws-1",
        projectId: "proj-1",
        projectRole: "main",
        type: "agent_session",
        title: "主会话",
        createdAt: "2026-11-28T10:00:00Z",
        updatedAt: "2026-11-28T10:01:00Z",
      },
      messages: [
        {
          id: "m-delivered",
          conversationId: "chat-main",
          role: "user",
          text: "问题一",
          turnId: "t-delivered",
          action: "main_input",
          deliveredAt: "2026-11-28T10:00:02Z",
          mainInput: { id: "in-1", messageId: "m-delivered", turnId: "t-delivered", state: "delivered", createdAt: "2026-11-28T10:00:00Z", updatedAt: "2026-11-28T10:00:02Z" },
          createdAt: "2026-11-28T10:00:00Z",
        },
        { id: "m-reply", conversationId: "chat-main", role: "assistant", text: "回答一", turnId: "t-delivered", createdAt: "2026-11-28T10:00:05Z" },
      ],
      turns: [
        { id: "t-delivered", conversationId: "chat-main", workspaceId: "ws-1", userId: "user-1", messageId: "m-delivered", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha1", status: "succeeded", revision: 3, nextEventSequence: 4, createdAt: "2026-11-28T10:00:00Z", updatedAt: "2026-11-28T10:00:05Z" },
      ],
      history: { version: 1, snapshotCursor: 10, hasOlderMessages: false, hasNewerMessages: false, pageMessageIds: ["m-delivered", "m-reply"], eventsComplete: true },
    };
    const overlappingUnpaged: ChatConversationDetail = {
      conversation: deliveredBase.conversation,
      messages: [
        { id: "m-delivered", conversationId: "chat-main", role: "user", text: "问题一", turnId: "t-delivered", createdAt: "2026-11-28T10:00:00Z" },
        { id: "m-next", conversationId: "chat-main", role: "user", text: "追问二", turnId: "t-next", deliveredAt: "2026-11-28T10:01:00Z", createdAt: "2026-11-28T10:01:00Z" },
      ],
      turns: [
        { id: "t-delivered", conversationId: "chat-main", workspaceId: "ws-1", userId: "user-1", messageId: "m-delivered", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha1", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-28T10:00:00Z", updatedAt: "2026-11-28T10:00:00Z" },
        { id: "t-next", conversationId: "chat-main", workspaceId: "ws-1", userId: "user-1", messageId: "m-next", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha2", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-28T10:01:00Z", updatedAt: "2026-11-28T10:01:00Z" },
      ],
    };
    const merged = mergeChatSnapshot(deliveredBase, overlappingUnpaged);
    expect(merged.messages[0]?.deliveredAt).toBe("2026-11-28T10:00:02Z");
    expect(merged.messages[0]?.mainInput?.state).toBe("delivered");
    expect(merged.turns?.find((t) => t.id === "t-delivered")?.status).toBe("succeeded");
  });

  it("前插旧历史页与合并乱序旧快照时，turns.at(-1) 保持最新失败重试 Turn 且不回退水位", () => {
    const current: ChatConversationDetail = {
      conversation: {
        id: "chat-retry",
        userId: "user-1",
        workspaceId: "ws-1",
        type: "agent_session",
        actionMode: "automatic",
        actionModeRevision: 3,
        title: "重试稳定性",
        createdAt: "2026-11-28T10:00:00Z",
        updatedAt: "2026-11-28T12:00:00Z",
      },
      queue: { revision: 4, paused: false },
      messages: [
        { id: "m-u5", conversationId: "chat-retry", role: "user", text: "最新输入", turnId: "t-4", createdAt: "2026-11-28T11:50:00Z" },
      ],
      turns: [
        { id: "t-4", conversationId: "chat-retry", workspaceId: "ws-1", userId: "user-1", messageId: "m-u5", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha4", status: "failed", revision: 2, nextEventSequence: 2, createdAt: "2026-11-28T11:50:00Z", updatedAt: "2026-11-28T11:50:10Z" },
        { id: "t-5", conversationId: "chat-retry", workspaceId: "ws-1", userId: "user-1", messageId: "m-u5", retrySourceTurnId: "t-4", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha5", status: "failed", revision: 2, nextEventSequence: 2, createdAt: "2026-11-28T11:55:00Z", updatedAt: "2026-11-28T12:00:00Z" },
      ],
      history: {
        version: 1,
        snapshotCursor: 60,
        liveCursor: 60,
        hasOlderMessages: true,
        hasNewerMessages: false,
        nextBefore: { ordinal: 5, id: "m-u5" },
        pageMessageIds: ["m-u5"],
        eventsComplete: true,
        eventHistoryProgress: { throughCursor: 60, groups: {} },
        sourceEpoch: "epoch-a",
      } as ClientChatHistory,
    };

    const olderPage: ChatConversationDetail = {
      ...current,
      messages: [
        { id: "m-u1", conversationId: "chat-retry", role: "user", text: "第一轮", turnId: "t-1", createdAt: "2026-11-28T10:00:00Z" },
        { id: "m-a1", conversationId: "chat-retry", role: "assistant", text: "回复一", turnId: "t-1", createdAt: "2026-11-28T10:00:10Z" },
      ],
      turns: [
        { id: "t-1", conversationId: "chat-retry", workspaceId: "ws-1", userId: "user-1", messageId: "m-u1", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha1", status: "succeeded", revision: 2, nextEventSequence: 4, createdAt: "2026-11-28T10:00:00Z", updatedAt: "2026-11-28T10:00:10Z" },
      ],
      history: {
        version: 1,
        snapshotCursor: 60,
        hasOlderMessages: false,
        hasNewerMessages: true,
        pageMessageIds: ["m-u1", "m-a1"],
        eventsComplete: true,
        sourceEpoch: "epoch-a",
      },
    };
    const withOlder = mergeChatHistoryPage(current, olderPage);
    expect(withOlder.turns?.map((t) => t.id)).toEqual(["t-1", "t-4", "t-5"]);
    expect(withOlder.turns?.at(-1)?.id).toBe("t-5");

    const staleSnapshot: ChatConversationDetail = {
      ...olderPage,
      conversation: { ...current.conversation, actionMode: "smart_approval", actionModeRevision: 1, updatedAt: "2026-11-28T10:05:00Z" },
      queue: { revision: 2, paused: true },
      history: {
        version: 1,
        snapshotCursor: 30,
        hasOlderMessages: false,
        hasNewerMessages: false,
        pageMessageIds: ["m-u1", "m-a1"],
        eventsComplete: false,
        sourceEpoch: "epoch-a",
      },
    };
    const afterStale = mergeChatSnapshot(withOlder, staleSnapshot);
    expect(afterStale.turns?.map((t) => t.id)).toEqual(["t-1", "t-4", "t-5"]);
    expect(afterStale.conversation.actionMode).toBe("automatic");
    expect(afterStale.conversation.actionModeRevision).toBe(3);
    expect(afterStale.queue).toEqual({ revision: 4, paused: false });
    expect((afterStale.history as { eventSnapshotCursor?: number; eventTurnIds?: string[]; eventHistoryProgress?: unknown }).eventSnapshotCursor).toBe(60);
    expect((afterStale.history as { eventSnapshotCursor?: number; eventTurnIds?: string[] }).eventTurnIds).toEqual(["t-1", "t-4", "t-5"]);
    expect(afterStale.history?.eventsComplete).toBe(true);
  });
});

describe("时间线合并交换律与本地缓存自愈", () => {
  const baseConversation = {
    id: "chat-order",
    userId: "user-1",
    workspaceId: "ws-1",
    projectId: "proj-1",
    projectRole: "main" as const,
    type: "agent_session" as const,
    runtimeId: "pi",
    title: "排序稳定性",
    createdAt: "2026-12-03T11:11:00Z",
    updatedAt: "2026-12-03T11:58:20Z",
  };
  const m1 = { id: "m-1", ordinal: 2, conversationId: "chat-order", role: "user" as const, text: "11:11 提问", turnId: "t-1", createdAt: "2026-12-03T11:11:00Z" };
  const m2 = { id: "m-2", ordinal: 3, conversationId: "chat-order", role: "assistant" as const, text: "11:11 回复", turnId: "t-1", contentRevision: 2, createdAt: "2026-12-03T11:11:10Z" };
  const m3 = { id: "m-3", ordinal: 4, conversationId: "chat-order", role: "user" as const, text: "11:58 提问", turnId: "t-2", action: "main_input" as const, createdAt: "2026-12-03T11:58:00Z" };
  const m4 = { id: "m-4", ordinal: 5, conversationId: "chat-order", role: "assistant" as const, text: "11:58 回复", turnId: "t-2", inputId: "m-3", action: "main_input_reply" as const, contentRevision: 2, createdAt: "2026-12-03T11:58:20Z" };

  it("复现截图先答后问场景：SSE 先推 11:58 助手回复，后续合并服务端快照或接收事件仍恢复正确问答序", () => {
    const initialPaged: ChatConversationDetail = {
      conversation: baseConversation,
      messages: [m1, m2],
      turns: [
        { id: "t-1", conversationId: "chat-order", workspaceId: "ws-1", userId: "user-1", messageId: "m-1", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "s1", status: "succeeded", revision: 2, nextEventSequence: 3, createdAt: m1.createdAt, updatedAt: m2.createdAt },
        { id: "t-2", conversationId: "chat-order", workspaceId: "ws-1", userId: "user-1", messageId: "m-3", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "s2", status: "running", revision: 2, nextEventSequence: 3, createdAt: m3.createdAt, updatedAt: m4.createdAt },
      ],
      events: [],
      history: {
        version: 1,
        snapshotCursor: 20,
        liveCursor: 20,
        hasOlderMessages: false,
        hasNewerMessages: false,
        pageMessageIds: ["m-1", "m-2"],
        eventsComplete: true,
        sourceEpoch: "epoch-order-1",
      },
    };

    // 路径 A：SSE 先收到 m-4 (message.updated)，然后才合并完整分页快照 [m1, m2, m3, m4]。
    const sseFirst = appendChatEvent(initialPaged, {
      cursor: 25,
      sequence: 4,
      turnId: "t-2",
      type: "message.updated",
      data: { message: m4 },
      occurredAt: m4.createdAt,
    });
    expect(sseFirst.messages.map(m => m.id)).toEqual(["m-1", "m-2", "m-4"]);

    const afterSnapshot = mergeChatSnapshot(sseFirst, {
      ...initialPaged,
      messages: [m1, m2, m3, m4],
      history: { ...initialPaged.history!, snapshotCursor: 26, pageMessageIds: ["m-1", "m-2", "m-3", "m-4"] },
    });
    expect(afterSnapshot.messages.map(m => m.id)).toEqual(["m-1", "m-2", "m-3", "m-4"]);
    expect(afterSnapshot.history?.pageMessageIds).toEqual(["m-1", "m-2", "m-3", "m-4"]);

    // 路径 B：SSE 先收到 m-4，再收到 main.input.received(m-3)，即使没有重拉快照也立即按 ordinal/因果归位。
    const withReceived = appendChatEvent(sseFirst, {
      cursor: 26,
      sequence: 5,
      turnId: "t-2",
      type: "main.input.received",
      data: { id: "m-3", messageId: "m-3", turnId: "t-2", state: "received", message: m3 },
      occurredAt: m3.createdAt,
    });
    expect(withReceived.messages.map(m => m.id)).toEqual(["m-1", "m-2", "m-3", "m-4"]);
  });

  it("512KB 裁剪后的尾部缓存与完整服务端分页合并时保持正序且采纳服务端 nextBefore", () => {
    const fullServer: ChatConversationDetail = {
      conversation: baseConversation,
      messages: [m1, m2, m3, m4],
      turns: [],
      events: [],
      history: {
        version: 1,
        snapshotCursor: 50,
        hasOlderMessages: true,
        hasNewerMessages: false,
        nextBefore: { ordinal: 2, id: "m-1" },
        pageMessageIds: ["m-1", "m-2", "m-3", "m-4"],
        eventsComplete: true,
        sourceEpoch: "epoch-order-1",
      },
    };
    const compactedCache: ChatConversationDetail = {
      ...fullServer,
      messages: [m3, m4],
      history: {
        ...fullServer.history!,
        snapshotCursor: 50,
        liveCursor: 50,
        nextBefore: { ordinal: 4, id: "m-3" },
        pageMessageIds: ["m-3", "m-4"],
      },
    };

    const merged = mergeChatSnapshot(compactedCache, fullServer);
    expect(merged.messages.map(m => m.id)).toEqual(["m-1", "m-2", "m-3", "m-4"]);
    expect(merged.history?.nextBefore).toEqual({ ordinal: 2, id: "m-1" });
  });

  it("发送接口误返回无分页全量快照时，不把当前窗口之前的古老消息追加到队尾", () => {
    const olderMsg = { id: "m-0", ordinal: 1, conversationId: "chat-order", role: "user" as const, text: "更早消息", turnId: "t-0", createdAt: "2026-12-03T10:00:00Z" };
    const pagedCurrent: ChatConversationDetail = {
      conversation: baseConversation,
      messages: [m1, m2],
      turns: [],
      events: [],
      history: {
        version: 1,
        snapshotCursor: 30,
        liveCursor: 30,
        hasOlderMessages: true,
        hasNewerMessages: false,
        nextBefore: { ordinal: 2, id: "m-1" },
        pageMessageIds: ["m-1", "m-2"],
        eventsComplete: true,
      },
    };
    const unpagedFull: ChatConversationDetail = {
      conversation: baseConversation,
      messages: [olderMsg, m1, m2, m3],
      turns: [],
      events: [],
    };
    const merged = mergeChatSnapshot(pagedCurrent, unpagedFull);
    expect(merged.messages.map(m => m.id)).toEqual(["m-1", "m-2", "m-3"]);
  });

  it("自愈浏览器 IndexedDB 中已固化的带 history 错序缓存", () => {
    const poisoned: ChatConversationDetail = {
      conversation: baseConversation,
      messages: [m1, m2, m4, m3],
      turns: [
        { id: "t-2", conversationId: "chat-order", workspaceId: "ws-1", userId: "user-1", messageId: "m-3", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "s2", status: "queued", revision: 1, nextEventSequence: 1, createdAt: m3.createdAt, updatedAt: m4.createdAt },
      ],
      events: [],
      history: {
        version: 1,
        snapshotCursor: 40,
        hasOlderMessages: false,
        hasNewerMessages: false,
        pageMessageIds: ["m-1", "m-2", "m-4", "m-3"],
        eventsComplete: true,
      },
    };
    const healed = healCachedConversationDetail(poisoned);
    expect(healed.messages.map(m => m.id)).toEqual(["m-1", "m-2", "m-3", "m-4"]);
    expect(healed.history?.pageMessageIds).toEqual(["m-1", "m-2", "m-3", "m-4"]);
    expect(healed.turns?.[0]?.status).toBe("succeeded");
  });

  it("projects turn.running user message with microsecond ordinal before turn.succeeded while keeping snapshot recovery active", () => {
    const base: ChatConversationDetail = {
      conversation: {
        id: "chat-pg-live",
        userId: "u",
        workspaceId: "ws",
        type: "assistant_chat",
        title: "Assistant",
        createdAt: "2026-12-03T10:00:00Z",
        updatedAt: "2026-12-03T10:00:00Z",
      },
      messages: [],
      turns: [],
      events: [],
      history: {
        version: 1,
        snapshotCursor: 10,
        hasOlderMessages: false,
        hasNewerMessages: false,
        pageMessageIds: [],
        eventsComplete: true,
      },
    };
    const userOrd = 1_796_299_564_633_000;
    const asstOrd = 1_796_299_564_633_001;
    const afterRunning = appendChatEvent(base, {
      cursor: 11,
      turnId: "t-pg-1",
      sequence: 2,
      type: "turn.running",
      occurredAt: "2026-12-03T10:00:01Z",
      data: {
        status: "running",
        messageId: "m-pg-u1",
        revision: 2,
        message: {
          id: "m-pg-u1",
          conversationId: "chat-pg-live",
          turnId: "t-pg-1",
          role: "user",
          text: "问题",
          ordinal: userOrd,
          createdAt: "2026-12-03T10:00:00Z",
          deliveredAt: "2026-12-03T10:00:01Z",
        },
      },
    });
    expect(afterRunning.history?.pageMessageIds).toEqual(["m-pg-u1"]);
    expect(afterRunning.messages[0]?.ordinal).toBe(userOrd);
    expect(chatSnapshotNeedsRecovery(afterRunning)).toBe(true);

    const afterSucceeded = appendChatEvent(afterRunning, {
      cursor: 12,
      turnId: "t-pg-1",
      sequence: 3,
      type: "turn.succeeded",
      occurredAt: "2026-12-03T10:00:02Z",
      data: {
        status: "succeeded",
        revision: 3,
        message: {
          id: "m-pg-a1",
          conversationId: "chat-pg-live",
          turnId: "t-pg-1",
          role: "assistant",
          text: "回答",
          ordinal: asstOrd,
          createdAt: "2026-12-03T10:00:02Z",
          deliveredAt: "2026-12-03T10:00:02Z",
        },
      },
    });
    expect(afterSucceeded.history?.pageMessageIds).toEqual(["m-pg-u1", "m-pg-a1"]);
    expect(afterSucceeded.messages.map((m) => m.id)).toEqual(["m-pg-u1", "m-pg-a1"]);
  });

  it("终态 turn 折叠连续 agent.acp delta 前后渲染 projection 结果 100% 一致，且非终态 turn 保留原始事件流", () => {
    const rawEvents: ChatConversationEvent[] = [
      { cursor: 1, sequence: 1, turnId: "t-done", type: "agent.acp", occurredAt: "2026-12-03T10:00:00Z", data: { kind: "thought", text: "思考一" } },
      { cursor: 2, sequence: 2, turnId: "t-done", type: "agent.acp", occurredAt: "2026-12-03T10:00:01Z", data: { kind: "thought", text: "思考二" } },
      { cursor: 3, sequence: 3, turnId: "t-done", type: "agent.acp", occurredAt: "2026-12-03T10:00:02Z", data: { kind: "message", text: "第一段" } },
      { cursor: 4, sequence: 4, turnId: "t-done", type: "agent.acp", occurredAt: "2026-12-03T10:00:03Z", data: { kind: "message", text: "第二段" } },
      { cursor: 5, sequence: 5, turnId: "t-done", type: "agent.acp", occurredAt: "2026-12-03T10:00:04Z", data: { kind: "tool", toolId: "tool-1", title: "读取文件", status: "running" } },
      { cursor: 6, sequence: 6, turnId: "t-done", type: "agent.acp", occurredAt: "2026-12-03T10:00:05Z", data: { kind: "permission", permission: { id: "perm-1", toolCallId: "tool-1", title: "确认写入", options: [{ id: "allow", name: "允许", kind: "allow_once" }] } } },
      { cursor: 7, sequence: 7, turnId: "t-done", type: "agent.acp", occurredAt: "2026-12-03T10:00:06Z", data: { kind: "permission_resolved", requestId: "perm-1" } },
      { cursor: 8, sequence: 8, turnId: "t-done", type: "agent.acp", occurredAt: "2026-12-03T10:00:07Z", data: { kind: "tool", toolId: "tool-1", title: "读取文件", status: "completed" } },
      { cursor: 9, sequence: 9, turnId: "t-done", type: "question.requested", occurredAt: "2026-12-03T10:00:08Z", data: { id: "q-1" } },
      { cursor: 10, sequence: 10, turnId: "t-done", type: "agent.acp", occurredAt: "2026-12-03T10:00:09Z", data: { kind: "message", text: "后续" } },
      { cursor: 11, sequence: 11, turnId: "t-done", type: "agent.acp", occurredAt: "2026-12-03T10:00:10Z", data: { kind: "message", text: "回答" } },
      { cursor: 12, sequence: 12, turnId: "t-done", type: "turn.succeeded", occurredAt: "2026-12-03T10:00:11Z", data: { status: "succeeded" } },
      { cursor: 13, sequence: 13, turnId: "t-live", type: "agent.acp", occurredAt: "2026-12-03T10:00:12Z", data: { kind: "message", text: "流式A" } },
      { cursor: 14, sequence: 14, turnId: "t-live", type: "agent.acp", occurredAt: "2026-12-03T10:00:13Z", data: { kind: "message", text: "流式B" } },
    ];
    const turns = [
      { id: "t-done", status: "succeeded" as const, revision: 1 },
      { id: "t-live", status: "running" as const, revision: 1 },
    ] as ChatConversationDetail["turns"];
    const questions = [{ id: "q-1", turnId: "t-done", createdAt: "2026-12-03T10:00:08Z" }];

    const compacted = compactTerminalTurnEvents(rawEvents, turns);
    // t-done 的 2 个 thought 合并为 1 个，两段各 2 个 message 分别合并为 1 个，共减少 3 条事件；t-live 保持未折叠
    expect(compacted).toHaveLength(rawEvents.length - 3);
    expect(compacted.filter((e) => e.turnId === "t-live")).toHaveLength(2);
    // 幂等性
    expect(compactTerminalTurnEvents(compacted, turns)).toBe(compacted);
    // 差分测试：折叠前后 ACP projection 100% 一致
    expect(projectACPTimeline(compacted, questions)).toEqual(projectACPTimeline(rawEvents, questions));
  });
});

import { chatContentText, readChatContent } from "./chat-message-content";
import { markChatEventsOrdered, mergeOrderedChatEvents, orderedChatEvents } from "./chat-event-merge";
import { healUnpagedMessages, mergePageMessageIds, stabilizePageMessageIds } from "./chat-timeline-order";
import type { ClientChatHistory } from "./chat-event-history";
import type { ChatConversation, ChatConversationDetail, ChatConversationEvent, ChatConversationMessage, ChatConversationTurn } from "./types";

const TERMINAL_TURN_STATUSES = new Set(["succeeded", "failed", "canceled"]);
const TERMINAL_EVENT_TYPES = new Set(["turn.succeeded", "turn.failed", "turn.canceled"]);

function foldableACPDeltaKind(event: ChatConversationEvent): "message" | "thought" | null {
  if (event.type !== "agent.acp" || !event.data || typeof event.data !== "object" || Array.isArray(event.data)) {
    return null;
  }
  const data = event.data as Record<string, unknown>;
  const kind = data.kind;
  if ((kind !== "message" && kind !== "thought") || typeof data.text !== "string" || !data.text) {
    return null;
  }
  for (const key of Object.keys(data)) {
    if (key !== "kind" && key !== "text") return null;
  }
  return kind;
}

const terminalFreeEvents = new WeakSet<ChatConversationEvent[]>();

function containsTerminalEvent(events: readonly ChatConversationEvent[]): boolean {
  for (const event of events) {
    if (TERMINAL_EVENT_TYPES.has(event.type)) return true;
  }
  return false;
}

/** 对已经到达终态的 turnId，折叠同轮连续的中间态 agent.acp 文本/思维链 delta 为合并快照。 */
export function compactTerminalTurnEvents(
  events: ChatConversationEvent[],
  turns?: readonly ChatConversationTurn[],
): ChatConversationEvent[] {
  if (events.length < 2) return events;
  const terminalTurns = new Set<string>();
  for (const turn of turns ?? []) {
    if (TERMINAL_TURN_STATUSES.has(turn.status)) terminalTurns.add(turn.id);
  }
  if (!terminalFreeEvents.has(events)) {
    let foundTerminal = false;
    for (const event of events) {
      if (TERMINAL_EVENT_TYPES.has(event.type)) {
        terminalTurns.add(event.turnId);
        foundTerminal = true;
      }
    }
    if (!foundTerminal) terminalFreeEvents.add(events);
  }
  if (!terminalTurns.size) return events;
  let maxCursor = -Infinity;
  let prevCursor = -Infinity;
  let strictlyOrdered = true;
  for (const event of events) {
    if (event.cursor > maxCursor) maxCursor = event.cursor;
    if (event.cursor <= prevCursor) strictlyOrdered = false;
    prevCursor = event.cursor;
  }

  const compacted: ChatConversationEvent[] = [];
  let changed = false;
  let activeRunKind: "message" | "thought" | null = null;
  let activeRunTurnId = "";
  let activeBuffer: string[] = [];

  const flushActiveBuffer = () => {
    if (activeBuffer.length > 1) {
      const head = compacted[compacted.length - 1]!;
      compacted[compacted.length - 1] = {
        ...head,
        data: { kind: activeRunKind!, text: activeBuffer.join("") },
      };
      changed = true;
    }
    activeRunKind = null;
    activeRunTurnId = "";
    activeBuffer = [];
  };

  for (const event of events) {
    const kind = terminalTurns.has(event.turnId) && event.cursor < maxCursor
      ? foldableACPDeltaKind(event)
      : null;
    if (kind && activeRunKind === kind && activeRunTurnId === event.turnId) {
      activeBuffer.push((event.data as { text: string }).text);
      continue;
    }
    flushActiveBuffer();
    compacted.push(event);
    if (kind) {
      activeRunKind = kind;
      activeRunTurnId = event.turnId;
      activeBuffer = [(event.data as { text: string }).text];
    }
  }
  flushActiveBuffer();

  if (!changed) return events;
  return strictlyOrdered ? markChatEventsOrdered(compacted) : compacted;
}
const MESSAGE_PAYLOAD_EVENT_TYPES = new Set([
  "message.updated",
  "turn.succeeded",
  "turn.accepted",
  "turn.running",
  "main.input.received",
  "project.thread.failed",
  "project.thread.reviewed",
  "project.thread.attention",
]);

function deriveCausalTurnMessages(
  turns: readonly ChatConversationTurn[] | undefined,
  events: readonly ChatConversationEvent[] | undefined,
): ReadonlyMap<string, string> | undefined {
  if (!events?.length) return undefined;
  const turnMessageById = new Map<string, string>();
  for (const turn of turns ?? []) {
    if (turn.messageId) turnMessageById.set(turn.id, turn.messageId);
  }
  let hasDerived = false;
  for (const event of events) {
    if (event.type !== "turn.accepted" && event.type !== "turn.running") continue;
    const data = event.data as { messageId?: unknown; retrySourceTurnId?: unknown; message?: { id?: unknown } } | null;
    if (!data || typeof data !== "object") continue;
    const retryId = typeof data.retrySourceTurnId === "string" ? data.retrySourceTurnId : "";
    const directId = typeof data.messageId === "string" ? data.messageId : typeof data.message?.id === "string" ? data.message.id : "";
    const sourceId = (retryId ? turnMessageById.get(retryId) : undefined) || directId;
    if (sourceId && !turnMessageById.has(event.turnId)) {
      turnMessageById.set(event.turnId, sourceId);
      hasDerived = true;
    }
  }
  return hasDerived ? turnMessageById : undefined;
}

function positiveOrdinalOf(message?: ChatConversationMessage): number | undefined {
  const value = message?.ordinal;
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0 ? value : undefined;
}

function normalizeMessage(message: ChatConversationMessage): ChatConversationMessage {
  const content = message.content === undefined ? undefined : readChatContent(message.content);
  const ordinal = positiveOrdinalOf(message);
  return {
    ...message,
    ...(ordinal !== undefined ? { ordinal } : {}),
    ...(content === undefined ? {} : { content }),
    text: chatContentText(content, message.text),
  };
}

function eventMessage(detail: ChatConversationDetail, event: ChatConversationEvent): ChatConversationMessage | undefined {
  if (!MESSAGE_PAYLOAD_EVENT_TYPES.has(event.type) || !event.data || typeof event.data !== "object") return undefined;
  const message = (event.data as { message?: unknown }).message;
  if (!message || typeof message !== "object" || Array.isArray(message)) return undefined;
  const value = message as Partial<ChatConversationMessage>;
  if (!value.id || value.conversationId !== detail.conversation.id || !["user", "assistant", "system"].includes(value.role ?? "") || typeof value.createdAt !== "string") return undefined;
  return normalizeMessage(value as ChatConversationMessage);
}

function withPreservedOrdinal(previous: ChatConversationMessage, incoming: ChatConversationMessage): ChatConversationMessage {
  if (positiveOrdinalOf(incoming) !== undefined) return incoming;
  const previousOrdinal = positiveOrdinalOf(previous);
  return previousOrdinal !== undefined ? { ...incoming, ordinal: previousOrdinal } : incoming;
}

function versionOf(message: ChatConversationMessage): number {
  const revision = message.contentRevision;
  return typeof revision === "number" && Number.isSafeInteger(revision) && revision > 0 ? revision : 0;
}

// 只有正版本具备内容顺序；旧消息的 0 / 缺省版本不能阻止权威快照更新。
function keepPreviousContent(previous: ChatConversationMessage, incoming: ChatConversationMessage): boolean {
  const previousVersion = versionOf(previous);
  return previousVersion > 0 && versionOf(incoming) <= previousVersion;
}

function upsertMessage(messages: ChatConversationMessage[], incoming: ChatConversationMessage): ChatConversationMessage[] {
  const index = messages.findIndex(message => message.id === incoming.id);
  if (index < 0) return [...messages, incoming];
  const previous = messages[index]!;
  if (keepPreviousContent(previous, incoming)) {
    const nextOrdinal = positiveOrdinalOf(incoming);
    if (nextOrdinal !== undefined && positiveOrdinalOf(previous) === undefined) {
      return messages.map((message, position) => position === index ? { ...previous, ordinal: nextOrdinal } : message);
    }
    return messages;
  }
  const merged = withPreservedOrdinal(previous, incoming);
  return messages.map((message, position) => position === index ? merged : message);
}

function stabilizePagedMessages(
  messages: ChatConversationMessage[],
  rawPageIds: readonly string[],
  turns: readonly ChatConversationTurn[] | undefined,
  healTimestamps = false,
  events?: readonly ChatConversationEvent[],
): { pageMessageIds: string[]; messages: ChatConversationMessage[] } {
  const byId = new Map(messages.map(message => [message.id, message]));
  const pageMessageIds = stabilizePageMessageIds(rawPageIds, byId, turns, {
    healTimestamps,
    causalTurnMessageById: deriveCausalTurnMessages(turns, events),
  });
  return { pageMessageIds, messages: orderedPageMessages(messages, pageMessageIds) };
}

export function chatEventCursor(detail?: ChatConversationDetail): number {
  const history = detail?.history;
  // 历史可按 Turn 过滤并返回更大的 cursor；只有未过滤 SSE 能推进实时订阅位置。
  if (history?.version === 1) return Math.max(history.snapshotCursor, history.liveCursor ?? 0);
  return (detail?.events ?? []).reduce((cursor, event) => Math.max(cursor, event.cursor), 0);
}

function isContextUsageEvent(detail: ChatConversationDetail, event: ChatConversationEvent): ChatConversationDetail["contextUsage"] | undefined {
  const data = event.data as { kind?: string; contextUsage?: ChatConversationDetail["contextUsage"] } | null;
  const usage = data?.contextUsage;
  if ((event.type === "turn.succeeded" || event.type === "agent.acp" && data?.kind === "usage")
    && (!detail.conversation.contextStartAt || Date.parse(event.occurredAt) >= Date.parse(detail.conversation.contextStartAt))
    && usage && Number.isFinite(usage.usedTokens) && Number.isFinite(usage.capacityTokens)) {
    return usage;
  }
  return undefined;
}

// 游标属于会话事件流，不能当作 Turn 的乐观锁 revision。
export function appendChatEvent(detail: ChatConversationDetail, event: ChatConversationEvent): ChatConversationDetail {
  if (event.cursor <= chatEventCursor(detail)) return detail;
  const rawEvents = detail.history ? insertChatEvent(detail.events ?? [], event) : [...(detail.events ?? []), event];
  const events = TERMINAL_EVENT_TYPES.has(event.type)
    ? compactTerminalTurnEvents(rawEvents, detail.turns)
    : rawEvents;
  const next = { ...detail, events,
    ...(detail.history ? { history: { ...detail.history, liveCursor: event.cursor } } : {}),
  };
  return projectChatPayload(next, event);
}

function mergeBatchMessages(
  detail: ChatConversationDetail,
  accepted: readonly ChatConversationEvent[],
  nextEvents?: readonly ChatConversationEvent[],
): { messages: ChatConversationMessage[]; pageMessageIds?: string[]; contextUsage?: ChatConversationDetail["contextUsage"] } {
  let nextMessages = detail.messages;
  let cloned = false;
  const indexById = new Map(detail.messages.map((item, index) => [item.id, index]));
  let addedIds: string[] | undefined;
  let nextContextUsage = detail.contextUsage;

  const ensureCloned = () => {
    if (!cloned) { nextMessages = [...detail.messages]; cloned = true; }
  };

  for (const event of accepted) {
    const message = eventMessage(detail, event);
    if (message) {
      const existingIndex = indexById.get(message.id);
      if (existingIndex === undefined) {
        ensureCloned();
        indexById.set(message.id, nextMessages.length);
        nextMessages.push(message);
        if (detail.history) (addedIds ??= []).push(message.id);
      } else {
        const merged = upsertMessage([nextMessages[existingIndex]!], message)[0]!;
        if (merged !== nextMessages[existingIndex]) { ensureCloned(); nextMessages[existingIndex] = merged; }
      }
    }
    const usage = isContextUsageEvent(detail, event);
    if (usage) nextContextUsage = usage;
  }

  if (detail.history && (addedIds || cloned)) {
    const rawIds = addedIds ? [...detail.history.pageMessageIds, ...addedIds] : detail.history.pageMessageIds;
    const stabilized = stabilizePagedMessages(nextMessages, rawIds, detail.turns, false, nextEvents);
    return { messages: stabilized.messages, pageMessageIds: stabilized.pageMessageIds, contextUsage: nextContextUsage };
  }
  return { messages: nextMessages, pageMessageIds: detail.history?.pageMessageIds, contextUsage: nextContextUsage };
}

/** 同帧合批投影多个有序实时事件，语义等价于按序调用 appendChatEvent，避免逐条拷贝数组。 */
export function appendChatEvents(detail: ChatConversationDetail, events: readonly ChatConversationEvent[]): ChatConversationDetail {
  if (!events.length) return detail;
  if (events.length === 1) return appendChatEvent(detail, events[0]!);
  let cursor = chatEventCursor(detail);
  const accepted: ChatConversationEvent[] = [];
  for (const event of events) {
    if (event.cursor <= cursor) continue;
    cursor = event.cursor;
    accepted.push(event);
  }
  if (!accepted.length) return detail;
  if (accepted.length === 1) return appendChatEvent(detail, accepted[0]!);

  const rawNextEvents = detail.history
    ? mergeBatchOrderedEvents(detail.events ?? [], accepted)
    : [...(detail.events ?? []), ...accepted];
  const hasTerminalBatchEvent = accepted.some((item) => TERMINAL_EVENT_TYPES.has(item.type));
  const nextEvents = hasTerminalBatchEvent
    ? compactTerminalTurnEvents(rawNextEvents, detail.turns)
    : rawNextEvents;
  const { messages, pageMessageIds, contextUsage } = mergeBatchMessages(detail, accepted, nextEvents);
  const history = detail.history
    ? { ...detail.history, liveCursor: accepted[accepted.length - 1]!.cursor, pageMessageIds: pageMessageIds ?? detail.history.pageMessageIds }
    : undefined;

  return {
    ...detail,
    events: nextEvents,
    messages,
    ...(history ? { history } : {}),
    ...(contextUsage !== detail.contextUsage ? { contextUsage } : {}),
  };
}

function mergeBatchOrderedEvents(currentEvents: ChatConversationEvent[], accepted: readonly ChatConversationEvent[]): ChatConversationEvent[] {
  const ordered = orderedChatEvents(currentEvents);
  if (!ordered.length || ordered[ordered.length - 1]!.cursor < accepted[0]!.cursor) {
    return markChatEventsOrdered([...ordered, ...accepted]);
  }
  let nextEvents = ordered;
  for (const event of accepted) nextEvents = insertChatEvent(nextEvents, event);
  return nextEvents;
}

function projectChatPayload(detail: ChatConversationDetail, event: ChatConversationEvent): ChatConversationDetail {
  const next = { ...detail };
  const message = eventMessage(detail, event);
  if (message) {
    const upserted = upsertMessage(detail.messages, message);
    if (next.history) {
      const rawIds = next.history.pageMessageIds.includes(message.id)
        ? next.history.pageMessageIds
        : [...next.history.pageMessageIds, message.id];
      const stabilized = stabilizePagedMessages(upserted, rawIds, next.turns, false, next.events);
      next.messages = stabilized.messages;
      next.history = { ...next.history, pageMessageIds: stabilized.pageMessageIds };
    } else {
      next.messages = upserted;
    }
  }
  const usage = isContextUsageEvent(detail, event);
  if (usage) next.contextUsage = usage;
  return next;
}

// HTTP 返回期间仍可能收到 SSE；保留快照游标之后的事件，避免正文闪退或丢失。
export function mergeChatSnapshot(current: ChatConversationDetail | undefined, snapshot: ChatConversationDetail): ChatConversationDetail {
  const messages = snapshot.messages.map(normalizeMessage);
  let normalized: ChatConversationDetail = { ...snapshot, messages };
  if (snapshot.history) {
    const stabilized = stabilizePagedMessages(messages, snapshot.history.pageMessageIds, snapshot.turns, false, snapshot.events);
    normalized = { ...snapshot, messages: stabilized.messages, history: { ...snapshot.history, pageMessageIds: stabilized.pageMessageIds } };
  }
  if (!current || current.conversation.id !== snapshot.conversation.id || current.conversation.workspaceId !== snapshot.conversation.workspaceId) return normalized;
  if (current.history?.sourceEpoch && snapshot.history?.sourceEpoch && current.history.sourceEpoch !== snapshot.history.sourceEpoch) return normalized;
  if (current.history?.version === 1 && snapshot.history?.version === 1) return mergePagedSnapshot(current, normalized);
  if (!snapshot.history && shouldMergeUnpagedSnapshot(current, normalized)) {
    return mergeUnpagedIntoCachedSnapshot(current, normalized);
  }
  normalized.messages = normalized.messages.map(message => {
    const previous = current.messages.find(item => item.id === message.id);
    if (!previous || !keepPreviousContent(previous, message)) return withPreservedOrdinal(previous ?? message, message);
    return { ...withPreservedOrdinal(message, previous), ...message, content: previous.content, contentRevision: previous.contentRevision, text: previous.text };
  });
  // 快照的消息查询可能先于事件查询；事件已可见但消息尚未列出时仍按版本补全。
  for (const event of normalized.events ?? []) {
    const message = eventMessage(normalized, event);
    // 快照中的未版本化事件可能早于同一消息的编辑；已有正文由 HTTP 快照负责。
    if (message && (versionOf(message) > 0 || !normalized.messages.some(item => item.id === message.id))) normalized.messages = upsertMessage(normalized.messages, message);
  }
  const cursor = chatEventCursor(snapshot);
  const pending = (current.events ?? []).filter((event) => event.cursor > cursor);
  return pending.reduce(appendChatEvent, normalized);
}

export function chatEventNeedsSnapshot(detail: ChatConversationDetail, event: ChatConversationEvent): boolean {
  // ACP、工具、计划和提问的完整载荷由展示组件直接投影。
  // 生命周期及提案事件不包含完整消息、revision、failureMessage 等权威字段。
  const message = event.type === "message.updated" ? eventMessage(detail, event) : undefined;
  return !(detail.turns ?? []).some((turn) => turn.id === event.turnId)
    || event.type === "message.updated" && (!message || message.action === "project_thread_summary")
    || event.type === "agent.acp" && (event.data as { kind?: string } | null)?.kind === "input"
    || !["message.updated", "agent.acp", "tool.activity", "plan.updated", "question.requested", "turn.warning"].includes(event.type);
}

// 服务端快照的多个查询可能跨过终态提交；不让一次不一致快照永久卡住 UI。
export function chatSnapshotNeedsRecovery(detail?: ChatConversationDetail): boolean {
  if (!detail || detail.history && !detail.history.eventsComplete) return false;
  const latest = new Map<string, ChatConversationEvent>();
  for (const event of detail.events ?? []) {
    const frame = event.data as { kind?: string; inputId?: string; inputState?: string } | null;
    if (event.type === "agent.acp" && frame?.kind === "input" && frame.inputId && frame.inputState) {
      const receipt = detail.messages.find(message => message.mainInput?.id === frame.inputId)?.mainInput;
      // SSE 可先于快照提交，也可能在发送 HTTP 返回前到达；继续回读而不猜测投递结果。
      if (!receipt || receipt.state !== frame.inputState && Date.parse(receipt.updatedAt) < Date.parse(event.occurredAt)) return true;
    }
    if (["turn.accepted", "turn.running", "turn.succeeded", "turn.failed", "turn.canceled"].includes(event.type)) latest.set(event.turnId, event);
  }
  for (const [id, event] of latest) {
    const turn = detail.turns?.find((value) => value.id === id);
    if (!turn) return true;
    if (["turn.succeeded", "turn.failed", "turn.canceled"].includes(event.type) && turn.status !== event.type.slice(5)) return true;
    if (event.type === "turn.running" && turn.status === "queued") return true;
  }
  return false;
}


type ClientHistory = ClientChatHistory;

export function chatHistoryEventBoundary(detail: ChatConversationDetail): number {
  const history = detail.history as ClientHistory | undefined;
  return history?.eventSnapshotCursor ?? history?.snapshotCursor ?? chatEventCursor(detail);
}

export function mergeChatEvents(current: ChatConversationEvent[], incoming: ChatConversationEvent[], turns?: readonly ChatConversationTurn[]) {
  const beforeNoTerminal = terminalFreeEvents.has(current) || !containsTerminalEvent(current);
  const incomingNoTerminal = !containsTerminalEvent(incoming);
  const turnsHasTerminal = turns?.some((turn) => TERMINAL_TURN_STATUSES.has(turn.status)) ?? false;
  const merged = mergeOrderedChatEvents(current, incoming);
  if (beforeNoTerminal && incomingNoTerminal) {
    terminalFreeEvents.add(merged);
    if (!turnsHasTerminal) return merged;
  }
  return compactTerminalTurnEvents(merged, turns);
}

function mergeMessages(
  current: ChatConversationMessage[],
  incoming: ChatConversationMessage[],
  preserveCurrentMetadata = false,
  preserveDeliveryMetadata = false,
) {
  const byId = new Map(current.map(message => [message.id, message]));
  for (const message of incoming) {
    const previous = byId.get(message.id);
    if (previous && preserveCurrentMetadata) continue;
    const normalized = normalizeMessage(message);
    let next = previous && keepPreviousContent(previous, message)
      ? { ...normalized, content: previous.content, contentRevision: previous.contentRevision, text: previous.text }
      : normalized;
    if (previous && preserveDeliveryMetadata) {
      next = {
        ...next,
        ...(next.deliveredAt === undefined && previous.deliveredAt !== undefined ? { deliveredAt: previous.deliveredAt } : {}),
        ...(next.mainInput === undefined && previous.mainInput !== undefined ? { mainInput: previous.mainInput } : {}),
      };
    }
    byId.set(message.id, next);
  }
  return [...byId.values()];
}

export function mergeMonotonicTurns(
  previous: ChatConversationTurn[] | undefined,
  incoming: ChatConversationTurn[] | undefined,
): ChatConversationTurn[] | undefined {
  if (!previous?.length) return incoming;
  if (!incoming?.length) return previous;
  const byId = new Map(previous.map(turn => [turn.id, turn]));
  for (const next of incoming) {
    const prev = byId.get(next.id);
    if (!prev) {
      byId.set(next.id, next);
      continue;
    }
    if (TERMINAL_TURN_STATUSES.has(prev.status) && !TERMINAL_TURN_STATUSES.has(next.status)) continue;
    if ((prev.revision ?? 0) <= (next.revision ?? 0)) byId.set(next.id, next);
  }
  return [...byId.values()];
}

function prependHistoryTurns(
  current: ChatConversationTurn[] | undefined,
  older: ChatConversationTurn[] | undefined,
): ChatConversationTurn[] | undefined {
  if (!older?.length) return current;
  if (!current?.length) return older;
  const currentIds = new Set(current.map(turn => turn.id));
  const olderOnly = older.filter(turn => !currentIds.has(turn.id));
  return mergeMonotonicTurns([...olderOnly, ...current], older);
}

function mergeRecords<T extends { id: string; revision?: number }>(current: T[] | undefined, incoming: T[] | undefined) {
  const byId = new Map(current?.map(item => [item.id, item]));
  for (const item of incoming ?? []) {
    const previous = byId.get(item.id);
    if (!previous || (previous.revision ?? 0) <= (item.revision ?? 0)) byId.set(item.id, item);
  }
  return [...byId.values()];
}

function hasPersistedHistory(detail: ChatConversationDetail): boolean {
  if (detail.history?.version === 1) return true;
  if (detail.messages.some(item => item.role === "assistant" || item.role === "system")) return true;
  return Boolean(detail.turns?.some(turn => TERMINAL_TURN_STATUSES.has(turn.status)));
}

function healUnpagedTurns(
  turns: ChatConversationTurn[] | undefined,
  messages: readonly ChatConversationMessage[],
  events: readonly ChatConversationEvent[] | undefined,
): ChatConversationTurn[] | undefined {
  if (!turns?.length) return turns;
  const succeededTurnIds = new Set(
    (events ?? []).filter(event => event.type === "turn.succeeded").map(event => event.turnId),
  );
  const repliedTurnIds = new Set(
    messages
      .filter(message => message.role === "assistant" && message.turnId && (Boolean(message.text) || Boolean(message.content?.length)))
      .map(message => message.turnId!),
  );
  let changed = false;
  const next = turns.map(turn => {
    if ((turn.status === "queued" || turn.status === "running") && (succeededTurnIds.has(turn.id) || repliedTurnIds.has(turn.id))) {
      changed = true;
      return { ...turn, status: "succeeded" as const };
    }
    return turn;
  });
  return changed ? next : turns;
}

function filterIncomingMessagesForPagedWindow(
  current: ChatConversationDetail,
  incoming: readonly ChatConversationMessage[],
): ChatConversationMessage[] {
  const history = current.history;
  if (!history?.hasOlderMessages || !history.pageMessageIds.length) return [...incoming];
  const existingIds = new Set(current.messages.map(item => item.id));
  const firstWindowMsg = current.messages.find(item => item.id === history.pageMessageIds[0]);
  if (!firstWindowMsg) return [...incoming];
  const firstOrd = positiveOrdinalOf(firstWindowMsg);
  const firstTime = Date.parse(firstWindowMsg.createdAt);
  return incoming.filter(message => {
    if (existingIds.has(message.id)) return true;
    const msgOrd = positiveOrdinalOf(message);
    if (firstOrd !== undefined && msgOrd !== undefined) return msgOrd >= firstOrd;
    const msgTime = Date.parse(message.createdAt);
    if (Number.isFinite(firstTime) && Number.isFinite(msgTime)) return msgTime >= firstTime;
    return true;
  });
}

/** 自愈无分页冷态快照中错序的消息时间线与已完结但仍标 queued/running 的历史 Turn。 */
export function healUnpagedConversationDetail(detail: ChatConversationDetail): ChatConversationDetail {
  if (detail.history) return detail;
  const messages = healUnpagedMessages(detail.messages);
  const turns = healUnpagedTurns(detail.turns, messages, detail.events);
  if (messages === detail.messages && turns === detail.turns) return detail;
  return { ...detail, messages, ...(turns !== undefined ? { turns } : {}) };
}

/** 自愈本地缓存快照（含分页与无分页），修复持久化后遗留的乱序与孤儿活跃状态。 */
export function healCachedConversationDetail(detail: ChatConversationDetail): ChatConversationDetail {
  if (!detail.history) return healUnpagedConversationDetail(detail);
  const stabilized = stabilizePagedMessages(detail.messages, detail.history.pageMessageIds, detail.turns, true, detail.events);
  const turns = healUnpagedTurns(detail.turns, stabilized.messages, detail.events);
  const idsChanged = stabilized.pageMessageIds.length !== detail.history.pageMessageIds.length
    || stabilized.pageMessageIds.some((id, index) => id !== detail.history!.pageMessageIds[index]);
  if (!idsChanged && turns === detail.turns) return detail;
  return {
    ...detail,
    messages: stabilized.messages,
    ...(turns !== undefined ? { turns } : {}),
    history: { ...detail.history, pageMessageIds: stabilized.pageMessageIds },
  };
}

function shouldMergeUnpagedSnapshot(current: ChatConversationDetail, snapshot: ChatConversationDetail): boolean {
  if (!hasPersistedHistory(current)) return false;
  if (current.history?.version === 1) return true;
  const snapshotIds = new Set(snapshot.messages.map(item => item.id));
  return current.messages.some(item => !item.id.startsWith("local-msg:") && !snapshotIds.has(item.id));
}

function mergeColdConversationMetadata(current: ChatConversation, incoming: ChatConversation): ChatConversation {
  const currentUpdated = Date.parse(current.updatedAt);
  const incomingUpdated = Date.parse(incoming.updatedAt);
  const currentCreated = Date.parse(current.createdAt);
  const incomingCreated = Date.parse(incoming.createdAt);
  const useCurrentUpdated = Number.isFinite(currentUpdated) && (!Number.isFinite(incomingUpdated) || currentUpdated > incomingUpdated);
  const useCurrentCreated = Number.isFinite(currentCreated) && (!Number.isFinite(incomingCreated) || currentCreated < incomingCreated);
  const currentActionRev = current.actionModeRevision ?? 0;
  const incomingActionRev = incoming.actionModeRevision ?? 0;
  const useIncomingAction = Boolean(incoming.actionMode) && (!current.actionMode || incomingActionRev >= currentActionRev);
  return {
    ...current,
    ...incoming,
    title: incoming.title || current.title,
    runtimeId: incoming.runtimeId || current.runtimeId,
    contextStartAt: incoming.contextStartAt ?? current.contextStartAt,
    projectId: incoming.projectId ?? current.projectId,
    projectRole: incoming.projectRole ?? current.projectRole,
    threadId: incoming.threadId ?? current.threadId,
    parentConversationId: incoming.parentConversationId ?? current.parentConversationId,
    actionMode: useIncomingAction ? incoming.actionMode : current.actionMode,
    actionModeRevision: useIncomingAction ? (incoming.actionModeRevision ?? current.actionModeRevision) : current.actionModeRevision,
    createdAt: useCurrentCreated ? current.createdAt : incoming.createdAt,
    updatedAt: useCurrentUpdated ? current.updatedAt : incoming.updatedAt,
  };
}

/** 保留冷态已缓存历史与分页水位，将无分页暂存/增量快照安全并入当前会话。 */
function mergeUnpagedIntoCachedSnapshot(current: ChatConversationDetail, snapshot: ChatConversationDetail): ChatConversationDetail {
  const conversation = mergeColdConversationMetadata(current.conversation, snapshot.conversation);
  const filteredIncoming = filterIncomingMessagesForPagedWindow(current, snapshot.messages);
  const mergedMessages = mergeMessages(current.messages, filteredIncoming, false, true);
  const mergedTurns = mergeMonotonicTurns(current.turns, snapshot.turns);
  const baseCursor = chatEventCursor(current);
  const incomingEvents = (snapshot.events ?? []).filter(event => event.cursor > baseCursor);
  const events = incomingEvents.length ? mergeChatEvents(current.events ?? [], incomingEvents) : current.events;
  const maxIncomingCursor = incomingEvents.reduce((max, event) => Math.max(max, event.cursor), baseCursor);
  let messages = mergedMessages;
  let history: ClientHistory | undefined = current.history ? { ...current.history } : undefined;
  if (history) {
    const existingIds = new Set(history.pageMessageIds);
    const appendedIds = mergedMessages.filter(message => !existingIds.has(message.id)).map(message => message.id);
    const rawPageIds = appendedIds.length ? [...history.pageMessageIds, ...appendedIds] : history.pageMessageIds;
    const stabilized = stabilizePagedMessages(mergedMessages, rawPageIds, mergedTurns, true, events);
    history = { ...history, pageMessageIds: stabilized.pageMessageIds };
    messages = stabilized.messages;
  }
  if (history && baseCursor > 0 && maxIncomingCursor > baseCursor) {
    history = { ...history, liveCursor: maxIncomingCursor };
  }
  const currentQueueRev = current.queue?.revision ?? 0;
  const incomingQueueRev = snapshot.queue?.revision ?? 0;
  const queue = incomingQueueRev > 0 && incomingQueueRev >= currentQueueRev ? snapshot.queue : (current.queue ?? snapshot.queue);
  const contextStartChanged = Boolean(snapshot.conversation.contextStartAt && snapshot.conversation.contextStartAt !== current.conversation.contextStartAt);
  let result: ChatConversationDetail = {
    ...current,
    conversation,
    messages,
    turns: mergedTurns,
    proposals: mergeRecords(current.proposals, snapshot.proposals),
    events,
    ...(history ? { history } : {}),
    ...(queue ? { queue } : {}),
    contextUsage: contextStartChanged ? snapshot.contextUsage : (snapshot.contextUsage ?? current.contextUsage),
    runtimeUsage: snapshot.runtimeUsage ?? current.runtimeUsage,
    builtinEmployees: snapshot.builtinEmployees?.length ? snapshot.builtinEmployees : current.builtinEmployees,
  };
  for (const event of incomingEvents) {
    result = projectChatPayload(result, event);
  }
  return result.history ? result : healUnpagedConversationDetail(result);
}

/** 按权威页 ID 序列排列页内消息，并将非页内活跃上下文保持在末尾兼容既有契约。 */
export function orderedPageMessages(messages: ChatConversationMessage[], pageMessageIds: readonly string[]) {
  const byId = new Map(messages.map(message => [message.id, message]));
  const ordinary = pageMessageIds.flatMap(id => byId.has(id) ? [byId.get(id)!] : []);
  const ids = new Set(pageMessageIds);
  // 连续历史页与为当前执行额外携带的上下文分开呈现，不能把后者伪装成页内相邻消息。
  return [...ordinary, ...messages.filter(message => !ids.has(message.id))];
}

function mergePagedSnapshot(current: ChatConversationDetail, snapshot: ChatConversationDetail): ChatConversationDetail {
  const before = current.history! as ClientHistory;
  const incoming = snapshot.history!;
  const prevEventCursor = before.eventSnapshotCursor ?? before.snapshotCursor;
  const staleEventSnapshot = incoming.snapshotCursor < prevEventCursor;
  const staleSnapshot = incoming.snapshotCursor < before.snapshotCursor;
  const mergedTurns = staleSnapshot
    ? prependHistoryTurns(current.turns, snapshot.turns)
    : mergeMonotonicTurns(current.turns, snapshot.turns);
  const mergedMessages = mergeMessages(current.messages, snapshot.messages);
  const mergedEvents = mergeChatEvents(current.events ?? [], snapshot.events ?? [], mergedTurns);
  const messagesById = new Map(mergedMessages.map(message => [message.id, message]));
  const rawPageIds = mergePageMessageIds(before.pageMessageIds, incoming.pageMessageIds, {
    preferIncoming: !staleSnapshot,
    messagesById,
  });
  const stabilized = stabilizePagedMessages(mergedMessages, rawPageIds, mergedTurns, false, mergedEvents);
  const incomingSet = new Set(incoming.pageMessageIds);
  const loadedOlder = Boolean(stabilized.pageMessageIds.length && !incomingSet.has(stabilized.pageMessageIds[0]!) && before.pageMessageIds.includes(stabilized.pageMessageIds[0]!));
  const currentQueueRev = current.queue?.revision ?? 0;
  const incomingQueueRev = snapshot.queue?.revision ?? 0;
  const queue = incomingQueueRev >= currentQueueRev ? (snapshot.queue ?? current.queue) : current.queue;
  const eventTurnIds = staleEventSnapshot
    ? [...new Set([...(mergedTurns ?? []).map(turn => turn.id), ...(before.eventTurnIds ?? [])])]
    : (snapshot.turns ?? []).map(turn => turn.id);
  const metadata: ClientHistory = {
    ...incoming, snapshotCursor: before.snapshotCursor, liveCursor: before.liveCursor,
    eventSnapshotCursor: staleEventSnapshot ? prevEventCursor : incoming.snapshotCursor,
    eventTurnIds,
    pageMessageIds: stabilized.pageMessageIds,
    ...(staleEventSnapshot
      ? (before.eventHistoryProgress ? { eventHistoryProgress: before.eventHistoryProgress } : {})
      : (before.eventHistoryProgress?.throughCursor === incoming.snapshotCursor ? { eventHistoryProgress: before.eventHistoryProgress } : {})),
    ...(loadedOlder ? { nextBefore: before.nextBefore, hasOlderMessages: before.hasOlderMessages } : {}),
    eventsComplete: staleEventSnapshot
      ? before.eventsComplete
      : (incoming.eventsComplete || before.eventsComplete && chatEventCursor(current) >= incoming.snapshotCursor),
  };
  const merged: ChatConversationDetail = {
    ...snapshot,
    conversation: staleSnapshot ? mergeColdConversationMetadata(current.conversation, snapshot.conversation) : snapshot.conversation,
    ...(queue ? { queue } : {}),
    history: metadata,
    messages: stabilized.messages,
    turns: mergedTurns,
    proposals: mergeRecords(current.proposals, snapshot.proposals),
    events: mergedEvents,
  };
  // 此处只重放真正已消费的实时事件；不能将后取历史的高 cursor 冒充为实时推进。
  const pending = (current.events ?? []).filter(event => event.cursor > incoming.snapshotCursor && event.cursor <= (before.liveCursor ?? before.snapshotCursor));
  return pending.reduce(projectChatPayload, merged);
}

/** 前插一页连续旧消息，不覆盖当前权威的会话与实时订阅基点。 */
export function mergeChatHistoryPage(current: ChatConversationDetail, page: ChatConversationDetail): ChatConversationDetail {
  if (current.conversation.id !== page.conversation.id || current.conversation.workspaceId !== page.conversation.workspaceId) return current;
  if (!current.history || !page.history) return current;
  const mergedMessages = mergeMessages(current.messages, page.messages, true);
  const mergedTurns = prependHistoryTurns(current.turns, page.turns);
  const mergedEvents = mergeChatEvents(current.events ?? [], page.events ?? [], mergedTurns);
  const rawIds = [...new Set([...page.history.pageMessageIds, ...current.history.pageMessageIds])];
  const stabilized = stabilizePagedMessages(mergedMessages, rawIds, mergedTurns, false, mergedEvents);
  const history: ClientHistory = { ...current.history, eventTurnIds: (current.history as ClientHistory).eventTurnIds ?? (current.turns ?? []).map(turn => turn.id), nextBefore: page.history.nextBefore, hasOlderMessages: page.history.hasOlderMessages,
    pageMessageIds: stabilized.pageMessageIds, eventsComplete: current.history.eventsComplete && page.history.eventsComplete,
  };
  return { ...current, history,
    messages: stabilized.messages,
    turns: mergedTurns, proposals: mergeRecords(current.proposals, page.proposals),
    events: mergedEvents,
  };
}


function insertChatEvent(events: ChatConversationEvent[], event: ChatConversationEvent) {
  events = orderedChatEvents(events);
  if (!events.length || events[events.length - 1].cursor < event.cursor) return markChatEventsOrdered([...events, event]);
  let low = 0, high = events.length;
  while (low < high) {
    const middle = (low + high) >>> 1;
    if (events[middle].cursor < event.cursor) low = middle + 1; else high = middle;
  }
  return events[low]?.cursor === event.cursor ? events : markChatEventsOrdered([...events.slice(0, low), event, ...events.slice(low)]);
}

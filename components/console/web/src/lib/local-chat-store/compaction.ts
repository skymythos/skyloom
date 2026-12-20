import { chatEventCursor } from "../chat-event-projection";
import type { ChatConversationDetail, ChatConversationEvent, ChatConversationMessage, ChatConversationTurn } from "../types";
import {
  type DirectoryKind,
  MAX_COMPACT_MESSAGES_FALLBACK,
  MAX_SNAPSHOT_BYTES,
  MAX_WINDOW_MESSAGES,
} from "./protocol";

const TERMINAL_TURN_STATUSES = new Set(["succeeded", "failed", "canceled"]);

export interface CompactedSnapshot {
  detail: ChatConversationDetail;
  watermarkCursor: number;
  approxBytes: number;
}

function estimateBytes(value: unknown): number {
  const encoded = JSON.stringify(value);
  return encoded ? encoded.length * 2 : 0;
}

function shouldKeepEvent(event: ChatConversationEvent, settledTurns: Set<string>, keptTurnIds: Set<string>): boolean {
  if (!keptTurnIds.has(event.turnId)) return false;
  if (!settledTurns.has(event.turnId)) return true;
  if (event.type !== "agent.acp") return true;
  const kind = (event.data as { kind?: string } | null)?.kind;
  return kind === "input" || kind === "usage" || kind === "permission" || kind === "permission_resolved";
}

function shouldKeepMinimalEvent(event: ChatConversationEvent, latestTurnId?: string): boolean {
  if (!latestTurnId || event.turnId !== latestTurnId) return false;
  if (event.type !== "agent.acp") {
    return event.type === "turn.accepted" || event.type === "turn.running" || event.type === "turn.succeeded" || event.type === "turn.failed" || event.type === "turn.canceled";
  }
  const kind = (event.data as { kind?: string } | null)?.kind;
  return kind === "input" || kind === "permission" || kind === "permission_resolved";
}

function pairMessagesWithPrompt(
  sourceMessages: ChatConversationMessage[],
  windowMessages: ChatConversationMessage[],
  turns: ChatConversationTurn[],
): ChatConversationMessage[] {
  if (!windowMessages.length) return windowMessages;
  const indexById = new Map(sourceMessages.map((msg, idx) => [msg.id, idx]));
  const turnById = new Map(turns.map((turn) => [turn.id, turn]));
  const includedIds = new Set(windowMessages.map((msg) => msg.id));
  const extraPrompts: ChatConversationMessage[] = [];
  const lastMsg = windowMessages[windowMessages.length - 1];
  const latestTurn = turns.at(-1);
  // 确保休眠只读缓存态下最新一轮即使已 succeeded，也不会只剩回复而丢失对应的用户提问。
  const candidateTurnIds = new Set<string>();
  if (lastMsg?.role === "assistant" && lastMsg.turnId) candidateTurnIds.add(lastMsg.turnId);
  if (latestTurn?.messageId && (latestTurn.status === "failed" || latestTurn.status === "running" || latestTurn.status === "queued")) {
    candidateTurnIds.add(latestTurn.id);
  }
  for (const turnId of candidateTurnIds) {
    const turn = turnById.get(turnId);
    if (!turn?.messageId || includedIds.has(turn.messageId)) continue;
    const promptMsg = sourceMessages.find((item) => item.id === turn.messageId);
    if (promptMsg) {
      includedIds.add(promptMsg.id);
      extraPrompts.push(promptMsg);
    }
  }
  if (!extraPrompts.length) return windowMessages;
  return [...extraPrompts, ...windowMessages].sort((a, b) => (indexById.get(a.id) ?? 0) - (indexById.get(b.id) ?? 0));
}

function sliceDetailWindow(detail: ChatConversationDetail, limit: number, minimalEvents = false): ChatConversationDetail {
  const sourceMessages = detail.messages ?? [];
  const sourceTurns = detail.turns ?? [];
  const sliced = sourceMessages.length > limit;
  const rawWindow = sliced ? sourceMessages.slice(-limit) : sourceMessages;
  const latestTurn = sourceTurns.at(-1);
  const messages = sliced ? pairMessagesWithPrompt(sourceMessages, rawWindow, sourceTurns) : [...rawWindow];
  const keptMessageIds = new Set(messages.map((item) => item.id));
  const messageTurnIds = new Set(messages.map((item) => item.turnId).filter((id): id is string => Boolean(id)));
  const turns = sourceTurns.filter(
    (turn) =>
      turn.id === latestTurn?.id ||
      messageTurnIds.has(turn.id) ||
      keptMessageIds.has(turn.messageId) ||
      turn.status === "running" ||
      turn.status === "queued",
  );
  const keptTurnIds = new Set(turns.map((turn) => turn.id));
  const settledTurns = settledTurnIdsWithReplies(turns, messages);
  const events = (detail.events ?? []).filter((event) =>
    minimalEvents ? shouldKeepMinimalEvent(event, latestTurn?.id) : shouldKeepEvent(event, settledTurns, keptTurnIds),
  );
  const history = compactHistoryMetadata(detail, messages, sliced);
  return {
    ...detail,
    messages,
    turns,
    events,
    ...(history ? { history } : {}),
  };
}

function settledTurnIdsWithReplies(turns: ChatConversationTurn[], messages: ChatConversationMessage[]): Set<string> {
  const assistantTurnIds = new Set(
    messages.filter((msg) => msg.role === "assistant" && msg.turnId).map((msg) => msg.turnId!),
  );
  const settled = new Set<string>();
  for (const turn of turns) {
    if (TERMINAL_TURN_STATUSES.has(turn.status) && (turn.status !== "succeeded" || assistantTurnIds.has(turn.id))) {
      settled.add(turn.id);
    }
  }
  return settled;
}

function compactHistoryMetadata(
  detail: ChatConversationDetail,
  windowMessages: ChatConversationMessage[],
  sliced: boolean,
): ChatConversationDetail["history"] {
  const history = detail.history;
  if (!history) return undefined;
  const keptIds = new Set(windowMessages.map((item) => item.id));
  const pageMessageIds = history.pageMessageIds.filter((id) => keptIds.has(id));
  if (!sliced) {
    return { ...history, pageMessageIds };
  }
  const firstId = pageMessageIds[0];
  const firstMsg = firstId ? windowMessages.find((item) => item.id === firstId) : undefined;
  const nextBefore =
    firstMsg && typeof firstMsg.ordinal === "number" && Number.isSafeInteger(firstMsg.ordinal) && firstMsg.ordinal > 0
      ? { ordinal: firstMsg.ordinal, id: firstMsg.id }
      : undefined;
  return {
    ...history,
    pageMessageIds,
    hasOlderMessages: true,
    nextBefore,
  };
}

export function compactSnapshotForStorage(detail: ChatConversationDetail): CompactedSnapshot {
  const watermarkCursor = chatEventCursor(detail);
  let compacted = sliceDetailWindow(detail, MAX_WINDOW_MESSAGES);
  let approxBytes = estimateBytes(compacted);
  if (approxBytes > MAX_SNAPSHOT_BYTES && compacted.messages.length > MAX_COMPACT_MESSAGES_FALLBACK) {
    compacted = sliceDetailWindow(detail, MAX_COMPACT_MESSAGES_FALLBACK);
    approxBytes = estimateBytes(compacted);
  }
  if (approxBytes > MAX_SNAPSHOT_BYTES) {
    compacted = sliceDetailWindow(detail, Math.min(compacted.messages.length, MAX_COMPACT_MESSAGES_FALLBACK), true);
    approxBytes = estimateBytes(compacted);
  }
  if (approxBytes > MAX_SNAPSHOT_BYTES && compacted.messages.length > 1) {
    compacted = sliceDetailWindow(detail, 1, true);
    approxBytes = estimateBytes(compacted);
  }
  return { detail: compacted, watermarkCursor, approxBytes };
}

export function isValidConversationDetail(
  value: unknown,
  expectedWorkspaceId: string,
  expectedConversationId: string,
): value is ChatConversationDetail {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const candidate = value as Partial<ChatConversationDetail>;
  if (!candidate.conversation || typeof candidate.conversation !== "object") return false;
  if (candidate.conversation.id !== expectedConversationId || candidate.conversation.workspaceId !== expectedWorkspaceId) {
    return false;
  }
  if (!Array.isArray(candidate.messages)) return false;
  if (candidate.turns !== undefined && !Array.isArray(candidate.turns)) return false;
  if (candidate.events !== undefined && !Array.isArray(candidate.events)) return false;
  return true;
}

export function isValidDirectoryPayload(kind: DirectoryKind, value: unknown): boolean {
  if (kind === "conversations") return Array.isArray(value);
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const candidate = value as { items?: unknown; total?: unknown };
  return Array.isArray(candidate.items) && typeof candidate.total === "number";
}

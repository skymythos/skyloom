import type { ChatConversationMessage, ChatConversationTurn } from "./types";

export interface MergePageIdsOptions {
  preferIncoming: boolean;
  messagesById: ReadonlyMap<string, ChatConversationMessage>;
}

export interface StabilizePageIdsOptions {
  healTimestamps?: boolean;
  causalTurnMessageById?: ReadonlyMap<string, string>;
}

interface OrderNode {
  id: string;
  originalIndex: number;
  message: ChatConversationMessage;
  groupKey: string;
  causalTier: number;
  ordinal: number;
  timeMs: number;
}

interface SortKey {
  anchorOrdinal: number;
  anchorSlot: -2 | -1 | 0 | 1 | 2;
  groupOrder: number;
  tier: number;
  timeMs: number;
  originalIndex: number;
}

function positiveOrdinal(message?: ChatConversationMessage): number {
  const value = message?.ordinal;
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0 ? value : 0;
}

function validTimeMs(message?: ChatConversationMessage): number {
  if (!message?.createdAt) return Number.NaN;
  const parsed = Date.parse(message.createdAt);
  return Number.isFinite(parsed) ? parsed : Number.NaN;
}

function compareMessagesPosition(a?: ChatConversationMessage, b?: ChatConversationMessage): number | undefined {
  const ordA = positiveOrdinal(a);
  const ordB = positiveOrdinal(b);
  if (ordA > 0 && ordB > 0 && ordA !== ordB) return ordA - ordB;
  const timeA = validTimeMs(a);
  const timeB = validTimeMs(b);
  if (Number.isFinite(timeA) && Number.isFinite(timeB) && timeA !== timeB) return timeA - timeB;
  return undefined;
}

function uniqueIds(ids: readonly string[]): string[] {
  return [...new Set(ids)];
}

function mergeDisjointPageIds(
  primary: readonly string[],
  secondary: readonly string[],
  messagesById: ReadonlyMap<string, ChatConversationMessage>,
): string[] {
  const firstPrimary = messagesById.get(primary[0]!);
  const lastSecondary = messagesById.get(secondary[secondary.length - 1]!);
  const cmp = compareMessagesPosition(lastSecondary, firstPrimary);
  if (cmp !== undefined) {
    return uniqueIds(cmp < 0 ? [...secondary, ...primary] : [...primary, ...secondary]);
  }
  return uniqueIds([...secondary, ...primary]);
}

/**
 * 合并两个有序消息 ID 页，保持权威页（primary）内部相对顺序不被破坏，
 * 并在不打乱骨架的前提下把更早历史前缀与在途实时尾部挂接到正确位置。
 */
export function mergePageMessageIds(
  beforeIds: readonly string[],
  incomingIds: readonly string[],
  options: MergePageIdsOptions,
): string[] {
  const { preferIncoming, messagesById } = options;
  const primary = preferIncoming ? incomingIds : beforeIds;
  const secondary = preferIncoming ? beforeIds : incomingIds;
  if (!primary.length) return uniqueIds(secondary);
  if (!secondary.length) return uniqueIds(primary);

  const primarySet = new Set(primary);
  const firstAnchor = secondary.findIndex((id) => primarySet.has(id));
  if (firstAnchor < 0) {
    return mergeDisjointPageIds(primary, secondary, messagesById);
  }

  const primaryAnchorMsg = messagesById.get(primary[0]!);
  const olderPrefix: string[] = [];
  const newerSuffix: string[] = [];

  for (let index = 0; index < secondary.length; index++) {
    const id = secondary[index]!;
    if (primarySet.has(id)) continue;
    if (index < firstAnchor) {
      const cmp = preferIncoming ? compareMessagesPosition(messagesById.get(id), primaryAnchorMsg) : undefined;
      if (cmp !== undefined && cmp > 0) newerSuffix.push(id);
      else olderPrefix.push(id);
      continue;
    }
    if (preferIncoming) newerSuffix.push(id);
  }
  return uniqueIds([...olderPrefix, ...primary, ...newerSuffix]);
}

function causalGroupAndTier(
  message: ChatConversationMessage,
  turnById: ReadonlyMap<string, ChatConversationTurn>,
  causalTurnMessageById?: ReadonlyMap<string, string>,
): { groupKey: string; causalTier: number } {
  const turn = message.turnId ? turnById.get(message.turnId) : undefined;
  const sourceMessageId = turn?.messageId ?? (message.turnId ? causalTurnMessageById?.get(message.turnId) : undefined);
  const isTurnSource =
    Boolean(message.turnId) &&
    (sourceMessageId === message.id || (message.role === "user" && message.action !== "main_input"));
  if (isTurnSource) {
    return { groupKey: `turn:${message.turnId}`, causalTier: 0 };
  }
  if (message.action === "main_input") {
    const inputId = message.mainInput?.id || message.id;
    return { groupKey: `input:${inputId}`, causalTier: 0 };
  }
  if (message.inputId || message.action === "main_input_reply") {
    return { groupKey: `input:${message.inputId || message.id}`, causalTier: 1 };
  }
  if (message.turnId && message.role === "assistant") {
    return { groupKey: `turn:${message.turnId}`, causalTier: 1 };
  }
  if (message.turnId) {
    return { groupKey: `turn:${message.turnId}`, causalTier: 2 };
  }
  return { groupKey: `msg:${message.id}`, causalTier: 1 };
}

function computeGroupOrdinalAnchors(nodes: readonly OrderNode[]): Map<string, { min: number; max: number }> {
  const groupOrdinalAnchor = new Map<string, { min: number; max: number }>();
  for (const node of nodes) {
    if (node.ordinal > 0) {
      const existing = groupOrdinalAnchor.get(node.groupKey);
      groupOrdinalAnchor.set(node.groupKey, {
        min: existing ? Math.min(existing.min, node.ordinal) : node.ordinal,
        max: existing ? Math.max(existing.max, node.ordinal) : node.ordinal,
      });
    }
  }
  return groupOrdinalAnchor;
}

function hasOrderingViolation(
  nodes: readonly OrderNode[],
  healTimestamps: boolean,
  groupOrdinalAnchor: ReadonlyMap<string, { min: number; max: number }>,
): boolean {
  let maxOrdinal = 0;
  let maxTime = Number.NEGATIVE_INFINITY;
  const seenGroupMaxTier = new Map<string, number>();

  for (const node of nodes) {
    const groupAnchor = groupOrdinalAnchor.get(node.groupKey);
    const effectiveOrdinal = node.ordinal > 0
      ? node.ordinal
      : groupAnchor
        ? (node.causalTier === 0 ? groupAnchor.min : groupAnchor.max)
        : 0;
    if (effectiveOrdinal > 0) {
      if (effectiveOrdinal < maxOrdinal) return true;
      maxOrdinal = effectiveOrdinal;
    }
    const prevTier = seenGroupMaxTier.get(node.groupKey);
    if (prevTier !== undefined && node.causalTier < prevTier) return true;
    seenGroupMaxTier.set(node.groupKey, Math.max(prevTier ?? -1, node.causalTier));
    if (healTimestamps && Number.isFinite(node.timeMs)) {
      if (node.timeMs < maxTime) return true;
      maxTime = node.timeMs;
    }
  }
  return false;
}

function estimateAnchorForNode(
  node: OrderNode,
  nodes: readonly OrderNode[],
  groupOrdinalAnchor: ReadonlyMap<string, { min: number; max: number }>,
): { anchorOrdinal: number; anchorSlot: SortKey["anchorSlot"] } {
  if (node.ordinal > 0) return { anchorOrdinal: node.ordinal, anchorSlot: 0 };
  const groupAnchor = groupOrdinalAnchor.get(node.groupKey);
  if (groupAnchor) {
    return node.causalTier === 0
      ? { anchorOrdinal: groupAnchor.min, anchorSlot: -1 }
      : { anchorOrdinal: groupAnchor.max, anchorSlot: 1 };
  }
  if (Number.isFinite(node.timeMs)) {
    let lastEarlierOrdinal = 0;
    let firstOrdinal = Number.POSITIVE_INFINITY;
    for (const candidate of nodes) {
      if (candidate.ordinal <= 0) continue;
      if (candidate.ordinal < firstOrdinal) firstOrdinal = candidate.ordinal;
      if (Number.isFinite(candidate.timeMs) && candidate.timeMs <= node.timeMs && candidate.ordinal > lastEarlierOrdinal) {
        lastEarlierOrdinal = candidate.ordinal;
      }
    }
    if (lastEarlierOrdinal > 0) return { anchorOrdinal: lastEarlierOrdinal, anchorSlot: 2 };
    if (Number.isFinite(firstOrdinal)) return { anchorOrdinal: firstOrdinal, anchorSlot: -2 };
  }
  return { anchorOrdinal: Number.MAX_SAFE_INTEGER, anchorSlot: 0 };
}

function buildSortKeys(
  nodes: readonly OrderNode[],
  useOrdinals: boolean,
  groupOrdinalAnchor: ReadonlyMap<string, { min: number; max: number }>,
): Map<string, SortKey> {
  const groupTimeMin = new Map<string, number>();

  for (const node of nodes) {
    if (Number.isFinite(node.timeMs)) {
      const prev = groupTimeMin.get(node.groupKey);
      groupTimeMin.set(node.groupKey, prev !== undefined ? Math.min(prev, node.timeMs) : node.timeMs);
    }
  }

  let fallbackTime = 0;
  const keys = new Map<string, SortKey>();
  for (const node of nodes) {
    const timeKey = Number.isFinite(node.timeMs) ? node.timeMs : fallbackTime;
    if (Number.isFinite(node.timeMs)) fallbackTime = node.timeMs;
    const groupOrder = groupTimeMin.get(node.groupKey) ?? timeKey;
    const anchor = useOrdinals
      ? estimateAnchorForNode(node, nodes, groupOrdinalAnchor)
      : { anchorOrdinal: groupOrder, anchorSlot: 0 as const };
    keys.set(node.id, {
      anchorOrdinal: anchor.anchorOrdinal,
      anchorSlot: anchor.anchorSlot,
      groupOrder,
      tier: node.causalTier,
      timeMs: timeKey,
      originalIndex: node.originalIndex,
    });
  }
  return keys;
}

/**
 * 校验并修复页内消息 ID 顺序：
 * - 若存在 `ordinal > 0` 逆序或同 Turn / main_input 因果倒置（先答后问），按纯整数六元组全序修复；
 * - 无上述违例（包含全无 ordinal 且无有效时间戳的抽象测试数据）时原样返回输入顺序。
 */
export function stabilizePageMessageIds(
  pageIds: readonly string[],
  messagesById: ReadonlyMap<string, ChatConversationMessage>,
  turns: readonly ChatConversationTurn[] | undefined,
  options?: StabilizePageIdsOptions,
): string[] {
  const deduped = uniqueIds(pageIds);
  if (deduped.length <= 1) return deduped;

  const turnById = new Map((turns ?? []).map((turn) => [turn.id, turn]));
  const causalTurnMessageById = options?.causalTurnMessageById;
  const nodes: OrderNode[] = [];
  const unknownPositions: Array<{ index: number; id: string }> = [];

  deduped.forEach((id, index) => {
    const message = messagesById.get(id);
    if (!message) {
      unknownPositions.push({ index, id });
      return;
    }
    const { groupKey, causalTier } = causalGroupAndTier(message, turnById, causalTurnMessageById);
    nodes.push({
      id,
      originalIndex: index,
      message,
      groupKey,
      causalTier,
      ordinal: positiveOrdinal(message),
      timeMs: validTimeMs(message),
    });
  });

  if (nodes.length <= 1) return deduped;
  const healTimestamps = Boolean(options?.healTimestamps);
  const groupOrdinalAnchor = computeGroupOrdinalAnchors(nodes);
  if (!hasOrderingViolation(nodes, healTimestamps, groupOrdinalAnchor)) return deduped;

  const hasAnyOrdinal = groupOrdinalAnchor.size > 0;
  const sortKeys = buildSortKeys(nodes, hasAnyOrdinal, groupOrdinalAnchor);
  const sortedNodes = [...nodes].sort((a, b) => {
    const keyA = sortKeys.get(a.id)!;
    const keyB = sortKeys.get(b.id)!;
    return (
      keyA.anchorOrdinal - keyB.anchorOrdinal ||
      keyA.anchorSlot - keyB.anchorSlot ||
      keyA.groupOrder - keyB.groupOrder ||
      keyA.tier - keyB.tier ||
      keyA.timeMs - keyB.timeMs ||
      keyA.originalIndex - keyB.originalIndex
    );
  });

  if (!unknownPositions.length) return sortedNodes.map((node) => node.id);
  const result = sortedNodes.map((node) => node.id);
  for (const item of unknownPositions) {
    result.splice(Math.min(item.index, result.length), 0, item.id);
  }
  return result;
}

export function healUnpagedMessages(messages: ChatConversationMessage[]): ChatConversationMessage[] {
  if (messages.length <= 1) return messages;
  const entries = messages.map((message, index) => ({
    message,
    ordinal: positiveOrdinal(message) > 0 ? positiveOrdinal(message) : undefined,
    time: Date.parse(message.createdAt),
    index,
  }));
  let maxOrdinal = 0;
  let hasAnyOrdinal = false;
  let hasOrdinalViolation = false;
  for (const entry of entries) {
    if (entry.ordinal !== undefined) {
      hasAnyOrdinal = true;
      if (entry.ordinal < maxOrdinal) hasOrdinalViolation = true;
      else maxOrdinal = entry.ordinal;
    }
  }
  const allTimesFinite = entries.every((entry) => Number.isFinite(entry.time));
  const hasTimestampViolation = !hasAnyOrdinal && allTimesFinite
    && entries.some((entry, index) => index > 0 && entry.time < entries[index - 1]!.time);
  const hasMixedTimestampViolation = hasAnyOrdinal && allTimesFinite && entries.some((entry, index) => {
    if (index === 0) return false;
    const prev = entries[index - 1]!;
    if (entry.ordinal !== undefined && prev.ordinal !== undefined) return false;
    return entry.time < prev.time;
  });
  if (!hasOrdinalViolation && !hasTimestampViolation && !hasMixedTimestampViolation) return messages;
  const roleRank = (role: ChatConversationMessage["role"]) => (role === "user" ? 0 : role === "assistant" ? 1 : 2);
  return [...entries]
    .sort((a, b) => {
      if (a.ordinal !== undefined && b.ordinal !== undefined && a.ordinal !== b.ordinal) {
        return a.ordinal - b.ordinal;
      }
      if (Number.isFinite(a.time) && Number.isFinite(b.time) && a.time !== b.time) {
        return a.time - b.time;
      }
      return roleRank(a.message.role) - roleRank(b.message.role) || a.index - b.index;
    })
    .map((entry) => entry.message);
}

import type { ChatConversationEvent, ChatConversationMessage, ChatConversationTurn } from "./types";

export function isProjectThreadAgentMessage(message: Pick<ChatConversationMessage, "role" | "action">): boolean {
  return message.role === "system" && (
    message.action === "project_thread_reviewed"
    || message.action === "project_thread_failed"
    || message.action === "project_thread_attention"
  );
}

function projectRefsOf(message: Pick<ChatConversationMessage, "threadReferences">, projectId: string) {
  return (message.threadReferences ?? []).filter(
    (ref) => ref.projectId === projectId && Boolean(ref.conversationId) && (ref.relation === "dispatch" || ref.relation === "receipt"),
  );
}

function chronologicalRanks(messages: readonly ChatConversationMessage[]): Map<string, number> {
  const entries = messages.map((message, index) => ({
    id: message.id,
    index,
    time: Date.parse(message.createdAt),
  }));
  if (entries.every((entry) => Number.isFinite(entry.time))) {
    entries.sort((left, right) => left.time - right.time || left.index - right.index);
  }
  return new Map(entries.map((entry, rank) => [entry.id, rank]));
}

function collectSummarySegments(
  messages: readonly ChatConversationMessage[],
  projectId: string,
  ranks: ReadonlyMap<string, number>,
): {
  summaryKeys: Set<string>;
  messageSegments: Map<string, Map<string, number>>;
} {
  const ordered = [...messages].sort((left, right) => (ranks.get(left.id) ?? 0) - (ranks.get(right.id) ?? 0));
  const threadCycle = new Map<string, number>();
  const summaryKeys = new Set<string>();
  const messageSegments = new Map<string, Map<string, number>>();
  for (const message of ordered) {
    const refs = projectRefsOf(message, projectId);
    if (!refs.length) continue;
    const segments = new Map<string, number>();
    for (const ref of refs) {
      const next = (threadCycle.get(ref.conversationId) ?? 0) + (message.role === "assistant" && ref.relation === "dispatch" ? 1 : 0);
      threadCycle.set(ref.conversationId, next);
      segments.set(ref.conversationId, next);
      if (message.action === "project_thread_summary") summaryKeys.add(`${ref.conversationId}:${next}`);
    }
    messageSegments.set(message.id, segments);
  }
  return { summaryKeys, messageSegments };
}

/**
 * 过滤已在底部待办卡片承接的冗余失败/提醒单行通知，以及同派发周期内已有完整总结覆盖的单独验收回执。
 */
export function deduplicateProjectMainMessages<T extends ChatConversationMessage>(
  messages: readonly T[],
  projectId: string,
  pendingA2uiThreadIds: ReadonlySet<string>,
): T[] {
  const ranks = chronologicalRanks(messages);
  const { summaryKeys, messageSegments } = collectSummarySegments(messages, projectId, ranks);
  return messages.filter((message) => {
    const refs = projectRefsOf(message, projectId);
    if (!refs.length) return true;
    if (message.action === "project_thread_failed" || message.action === "project_thread_attention") {
      return !refs.every((ref) => pendingA2uiThreadIds.has(ref.conversationId));
    }
    if (message.action === "project_thread_reviewed") {
      const segments = messageSegments.get(message.id);
      return !refs.every((ref) => pendingA2uiThreadIds.has(ref.conversationId) || summaryKeys.has(`${ref.conversationId}:${segments?.get(ref.conversationId) ?? 0}`));
    }
    return true;
  });
}

/**
 * 计算当前消息关联卡片应降噪为轻量跳转胶囊的 Thread ID：
 * 1) 当前正由底部待办卡片承接的 Thread；
 * 2) 作为历史派发关联、且时间更晚的可见消息已存在同 Thread 引用（新回执或总结交付卡）的 Thread。
 */
export function resolveCompactMessageThreadIds(
  targetMessages: readonly ChatConversationMessage[],
  orderedMessages: readonly ChatConversationMessage[],
  visibleMessages: readonly ChatConversationMessage[],
  projectId: string,
  pendingA2uiThreadIds: ReadonlySet<string>,
): Set<string> {
  const compactIds = new Set<string>(pendingA2uiThreadIds);
  const rankById = chronologicalRanks(orderedMessages);
  let maxTargetRank = -1;
  const dispatchThreadIds = new Set<string>();
  for (const message of targetMessages) {
    const rank = rankById.get(message.id) ?? -1;
    if (rank > maxTargetRank) maxTargetRank = rank;
    for (const ref of projectRefsOf(message, projectId)) {
      if (ref.relation === "dispatch") dispatchThreadIds.add(ref.conversationId);
    }
  }
  if (!dispatchThreadIds.size || maxTargetRank < 0) return compactIds;
  for (const message of visibleMessages) {
    const rank = rankById.get(message.id) ?? -1;
    if (rank <= maxTargetRank) continue;
    for (const ref of projectRefsOf(message, projectId)) {
      if (dispatchThreadIds.has(ref.conversationId)) compactIds.add(ref.conversationId);
    }
  }
  return compactIds;
}

// 内部渠道由服务端的权威回执决定；不按正文、标题或耗时猜测。
// 保留原数据供执行详情读取，只给主聊天、搜索与导航提供面向人的投影。
export function projectThreadAttention(messages: ChatConversationMessage[], turns: ChatConversationTurn[], events: ChatConversationEvent[]) {
  const internalMessages = new Set(messages.filter(message => message.action === "project_thread_coordination").map(message => message.id));
  const internalTurns = new Set(turns.filter(turn => internalMessages.has(turn.messageId ?? "")).map(turn => turn.id));
  const persistedNativeSequences = new Map<string, number>();
  for (const message of messages) {
    if (message.action === "project_thread_coordination" && message.turnId) internalTurns.add(message.turnId);
    if (message.role === "assistant" && message.turnId && Number.isSafeInteger(message.nativeSequence) && message.nativeSequence! >= 0) {
      persistedNativeSequences.set(message.turnId, Math.max(persistedNativeSequences.get(message.turnId) ?? 0, message.nativeSequence!));
    }
  }
  return {
    messages: messages.filter(message => message.role === "user" && message.action === "main_input" || message.role === "assistant" && (message.action === "main_input_reply" || message.action === "project_thread_summary") || !internalMessages.has(message.id) && (!message.turnId || !internalTurns.has(message.turnId))),
    events: events.filter(event => {
      const frame = event.data as { kind?: unknown; sequence?: number } | undefined;
      if (!internalTurns.has(event.turnId)) {
        const persisted = persistedNativeSequences.get(event.turnId);
        return event.type !== "agent.acp" || persisted === undefined || typeof frame?.sequence === "number" && frame.sequence > persisted;
      }
      if (event.type === "question.requested" || event.type === "question.updated") return true;
      return event.type === "agent.acp" && (frame?.kind === "permission" || frame?.kind === "permission_resolved");
    }),
    turns: turns.filter(turn => !internalTurns.has(turn.id)).map(turn => persistedNativeSequences.has(turn.id) ? { ...turn, text: undefined } : turn),
    internalTurns,
    persistedNativeSequences,
  };
}

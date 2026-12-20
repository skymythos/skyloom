import { chatHistoryEventBoundary, mergeChatEvents } from "./chat-event-projection";
import type { ChatConversationDetail, ChatConversationEvent, ChatConversationEventHistoryPage, ChatConversationEventHistoryQuery } from "./types";

type GroupProgress = { afterCursor: number; complete: boolean };
type ChatEventHistoryProgress = { throughCursor: number; groups: Record<string, GroupProgress> };
export type ClientChatHistory = NonNullable<ChatConversationDetail["history"]> & {
  eventSnapshotCursor?: number; eventTurnIds?: string[]; eventHistoryProgress?: ChatEventHistoryProgress;
};
export type ChatEventHistoryBatch = { events: ChatConversationEvent[]; progress: ChatEventHistoryProgress; complete: boolean };
type Reader = (query: ChatConversationEventHistoryQuery) => Promise<ChatConversationEventHistoryPage>;

export function historyTurns(detail: ChatConversationDetail) {
  const history = detail.history as ClientChatHistory | undefined;
  return [...new Set(history?.eventTurnIds ?? (detail.turns ?? []).map(turn => turn.id))].sort();
}

function groupsFor(ids: string[]) {
  const groups: string[][] = [];
  for (let offset = 0; offset < ids.length; offset += 200) groups.push(ids.slice(offset, offset + 200));
  return groups;
}

/** 每次只发布新批次；进度属于固定上界和具体Turn分组，绝不推进实时SSE水位。 */
export async function readHistoryEventBatches(detail: ChatConversationDetail, read: Reader, accept: (batch: ChatEventHistoryBatch) => void) {
  if (!detail.history || detail.history.eventsComplete) return;
  const throughCursor = chatHistoryEventBoundary(detail), groups = groupsFor(historyTurns(detail));
  const saved = (detail.history as ClientChatHistory).eventHistoryProgress;
  let progress: ChatEventHistoryProgress = saved?.throughCursor === throughCursor ? saved : { throughCursor, groups: {} };
  const keys = groups.map(group => JSON.stringify(group));
  if (!groups.length || keys.every(key => progress.groups[key]?.complete)) {
    accept({ events: [], progress, complete: true }); return;
  }
  for (let index = 0; index < groups.length; index++) {
    const group = groups[index], key = keys[index], scope = new Set(group);
    if (progress.groups[key]?.complete) continue;
    let afterCursor = progress.groups[key]?.afterCursor ?? detail.history.nextEventCursor ?? 0;
    while (true) {
      const page = await read({ throughCursor, afterCursor, turnIds: group, limit: 200 });
      if (page.throughCursor !== throughCursor || page.events.some(event => event.cursor <= afterCursor || event.cursor > throughCursor || !scope.has(event.turnId))) throw new Error("History event outside requested scope");
      if (page.hasMore && (page.nextCursor === undefined || page.nextCursor <= afterCursor || page.nextCursor > throughCursor)) throw new Error("History cursor did not advance");
      const next = page.nextCursor ?? page.events.at(-1)?.cursor ?? afterCursor;
      progress = { throughCursor, groups: { ...progress.groups, [key]: { afterCursor: next, complete: !page.hasMore } } };
      accept({ events: page.events, progress, complete: keys.every(value => progress.groups[value]?.complete) });
      if (!page.hasMore) break;
      afterCursor = next;
    }
  }
}

export function applyHistoryEventBatch(current: ChatConversationDetail, batch: ChatEventHistoryBatch): ChatConversationDetail {
  if (!current.history || chatHistoryEventBoundary(current) !== batch.progress.throughCursor) return current;
  const history: ClientChatHistory = { ...current.history, eventHistoryProgress: batch.progress,
    eventsComplete: batch.complete, ...(batch.complete ? { nextEventCursor: undefined } : {}),
  };
  return { ...current, events: batch.events.length ? mergeChatEvents(current.events ?? [], batch.events) : current.events, history };
}

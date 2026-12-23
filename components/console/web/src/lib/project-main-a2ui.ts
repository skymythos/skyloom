import type { ChatProjectThread, ThreadDispatchOperation } from "../api/chat-projects";
import type { ProjectWorkItem } from "../api/project-workbench";
import { threadBoardColumn, threadOverview } from "./project-thread-overview";

export type A2uiItemKind = "failed" | "approval" | "question" | "review";
type A2uiOutcome = "retried" | "approved" | "rejected" | "decided" | "accepted" | "rework";

export type A2uiLiveItem = {
  key: string;
  kind: A2uiItemKind;
  threadId: string;
  operationId?: string;
  title: string;
};

export type A2uiBatchEntry = A2uiLiveItem & {
  pending: boolean;
  outcome?: A2uiOutcome;
  note?: string;
  unlocked?: Array<{ id: string; title: string }>;
};

export type A2uiBatchRound = {
  id: string;
  anchorMessageId?: string;
  items: A2uiBatchEntry[];
  activeKey?: string;
  historyOpen: boolean;
};

const kindRank: Record<A2uiItemKind, number> = { failed: 0, approval: 1, question: 2, review: 3 };

function isFailedThread(thread: ChatProjectThread): boolean {
  const exec = threadOverview(thread)?.executionState;
  if (exec === "waiting_input") return false;
  return exec === "failed" || thread.state === "failed" || thread.lastTurnStatus === "failed";
}

function isReviewThread(thread: ChatProjectThread): boolean {
  const overview = threadOverview(thread);
  if (overview?.latestDelivery?.hasRepositoryChanges === false) return false;
  return overview?.reviewState === "pending" || threadBoardColumn(thread) === "review";
}

export function findUnlockedDownstream(threadId: string, workItems: ProjectWorkItem[], threads: ChatProjectThread[]): Array<{ id: string; title: string }> {
  const source = threads.find((item) => item.id === threadId);
  const sourceWorkItemId = source?.workItemId ?? workItems.find((item) => item.threadId === threadId)?.id;
  const result = new Map<string, string>();
  for (const workItem of workItems) {
    const depends = workItem.dependencies.some(
      (dep) => dep.threadId === threadId || Boolean(sourceWorkItemId && dep.workItemId === sourceWorkItemId),
    );
    if (!depends) continue;
    const target = threads.find((item) => item.id === workItem.threadId || item.workItemId === workItem.id);
    if (target && !target.archived && target.id !== threadId) result.set(target.id, target.title);
  }
  return [...result.entries()].map(([id, title]) => ({ id, title }));
}

export function buildProjectA2uiItems(threads: ChatProjectThread[], dispatches: ThreadDispatchOperation[]): A2uiLiveItem[] {
  const activeThreads = threads.filter((item) => !item.archived && item.kind !== "discussion");
  const approvalThreadIds = new Set<string>();
  const items: A2uiLiveItem[] = [];

  for (const op of dispatches) {
    if (op.phase !== "awaiting_approval") continue;
    const thread = op.threadId ? activeThreads.find((t) => t.id === op.threadId) : undefined;
    if (op.threadId && !thread) continue;
    if (thread) approvalThreadIds.add(thread.id);
    items.push({
      key: op.threadId ? `approval:${op.threadId}` : `approval:op:${op.id}`,
      kind: "approval",
      threadId: thread?.id ?? op.id,
      operationId: op.id,
      title: thread?.title || op.title || op.workItemId,
    });
  }

  for (const thread of activeThreads) {
    const exec = threadOverview(thread)?.executionState;
    if (exec === "waiting_input") {
      items.push({ key: `question:${thread.id}`, kind: "question", threadId: thread.id, title: thread.title });
    } else if (isFailedThread(thread)) {
      items.push({ key: `failed:${thread.id}`, kind: "failed", threadId: thread.id, title: thread.title });
    } else if (!approvalThreadIds.has(thread.id) && isReviewThread(thread)) {
      items.push({ key: `review:${thread.id}`, kind: "review", threadId: thread.id, title: thread.title });
    }
  }

  return items.sort((left, right) => kindRank[left.kind] - kindRank[right.kind] || left.key.localeCompare(right.key));
}

/**
 * 收集当前底部待办队列实际承载的真实项目子 Thread ID，供主会话消息流降噪与去重使用。
 */
export function collectProjectA2uiThreadIds(threads: ChatProjectThread[], dispatches: ThreadDispatchOperation[]): Set<string> {
  const activeThreadIds = new Set(threads.filter((item) => !item.archived && item.kind !== "discussion").map((item) => item.id));
  const pendingIds = new Set<string>();
  for (const item of buildProjectA2uiItems(threads, dispatches)) {
    if (activeThreadIds.has(item.threadId)) pendingIds.add(item.threadId);
  }
  return pendingIds;
}

function resolveSettledMeta(
  entry: A2uiBatchEntry,
  threadsById: Map<string, ChatProjectThread>,
  dispatchesById: Map<string, ThreadDispatchOperation>,
  workItems: ProjectWorkItem[],
  threads: ChatProjectThread[],
): Pick<A2uiBatchEntry, "outcome" | "note" | "unlocked" | "title"> {
  const thread = threadsById.get(entry.threadId);
  const title = thread?.title ?? entry.title;
  if (entry.kind === "failed") return { title, outcome: "retried" };
  if (entry.kind === "question") return { title, outcome: "decided" };
  if (entry.kind === "approval") {
    const op = entry.operationId ? dispatchesById.get(entry.operationId) : undefined;
    const approved = op?.phase === "accepted" || op?.phase === "settled" || (thread ? threadOverview(thread)?.executionState === "running" : false);
    return { title, outcome: approved ? "approved" : "rejected" };
  }
  const overview = thread ? threadOverview(thread) : undefined;
  const accepted = overview?.reviewState === "accepted" || overview?.boardColumn === "done" || thread?.reviewStatus === "accepted";
  return {
    title,
    outcome: accepted ? "accepted" : "rework",
    note: thread?.reviewNote,
    unlocked: accepted ? findUnlockedDownstream(entry.threadId, workItems, threads) : undefined,
  };
}

function findNextPendingA2uiKey(items: readonly A2uiBatchEntry[], fromKey?: string): string | undefined {
  if (!items.length) return undefined;
  const start = fromKey ? Math.max(0, items.findIndex((item) => item.key === fromKey)) : 0;
  for (let step = 1; step <= items.length; step++) {
    const candidate = items[(start + step) % items.length];
    if (candidate?.pending) return candidate.key;
  }
  return undefined;
}

function sameUnlocked(a?: Array<{ id: string; title: string }>, b?: Array<{ id: string; title: string }>): boolean {
  if (a === b) return true;
  if (!a || !b || a.length !== b.length) return false;
  return a.every((item, i) => item.id === b[i]?.id && item.title === b[i]?.title);
}

function sameEntry(a: A2uiBatchEntry, b: A2uiBatchEntry): boolean {
  return a.key === b.key && a.kind === b.kind && a.threadId === b.threadId && a.operationId === b.operationId
    && a.title === b.title && a.pending === b.pending && a.outcome === b.outcome && a.note === b.note
    && sameUnlocked(a.unlocked, b.unlocked);
}

function sameRound(a: A2uiBatchRound, b: A2uiBatchRound): boolean {
  return a.id === b.id && a.anchorMessageId === b.anchorMessageId && a.activeKey === b.activeKey
    && a.historyOpen === b.historyOpen && a.items.length === b.items.length
    && a.items.every((entry, i) => sameEntry(entry, b.items[i]));
}

export function reconcileA2uiRound(
  previous: A2uiBatchRound | undefined,
  liveItems: A2uiLiveItem[],
  anchorMessageId: string | undefined,
  threads: ChatProjectThread[],
  dispatches: ThreadDispatchOperation[],
  workItems: ProjectWorkItem[],
): A2uiBatchRound | undefined {
  const toPending = (item: A2uiLiveItem): A2uiBatchEntry => ({ ...item, pending: true });
  const prevPending = previous ? previous.items.some((item) => item.pending) : false;
  if (previous && !prevPending && previous.anchorMessageId !== anchorMessageId) {
    return liveItems.length ? { id: `round-${anchorMessageId ?? Date.now()}`, anchorMessageId, items: liveItems.map(toPending), activeKey: liveItems[0].key, historyOpen: false } : undefined;
  }
  if (!previous) {
    return liveItems.length ? { id: `round-${anchorMessageId ?? "init"}`, anchorMessageId, items: liveItems.map(toPending), activeKey: liveItems[0].key, historyOpen: false } : undefined;
  }
  const liveByKey = new Map(liveItems.map((item) => [item.key, item]));
  const threadsById = new Map(threads.map((item) => [item.id, item]));
  const dispatchesById = new Map(dispatches.map((item) => [item.id, item]));
  let activeJustSettled = false;
  const nextItems: A2uiBatchEntry[] = previous.items.map((entry) => {
    const live = liveByKey.get(entry.key);
    if (live) return { ...live, pending: true };
    if (entry.pending && entry.key === previous.activeKey) activeJustSettled = true;
    const settled = entry.outcome ? { outcome: entry.outcome, note: entry.note, unlocked: entry.unlocked, title: threadsById.get(entry.threadId)?.title ?? entry.title } : resolveSettledMeta(entry, threadsById, dispatchesById, workItems, threads);
    return { ...entry, ...settled, pending: false };
  });
  const existingKeys = new Set(nextItems.map((item) => item.key));
  const added = liveItems.filter((item) => !existingKeys.has(item.key)).map(toPending);
  const merged = [...nextItems, ...added];
  const anyPending = merged.some((item) => item.pending);
  let nextActive = previous.activeKey;
  if (!anyPending) nextActive = undefined;
  else if (added.length > 0) nextActive = added[0].key;
  else if (!nextActive || activeJustSettled || !merged.some((item) => item.key === nextActive)) nextActive = findNextPendingA2uiKey(merged, previous.activeKey) ?? merged.find((item) => item.pending)?.key;
  const candidate: A2uiBatchRound = { ...previous, items: merged, activeKey: nextActive, historyOpen: anyPending ? false : previous.historyOpen };
  return sameRound(previous, candidate) ? previous : candidate;
}

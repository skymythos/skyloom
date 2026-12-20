import type { ChatProjectThread } from "../api/chat-projects";
import type { ProjectWorkItem } from "../api/project-workbench";
import { findUnlockedDownstream } from "./project-main-a2ui";
import { threadBoardColumn, threadOverview } from "./project-thread-overview";

export type TriageFilterChip = "all" | "action" | "running" | "review" | "blocked" | "discussion" | "archived";
export type TriageLayout = "list" | "kanban" | "pr";
export type TriageGroup = "attention" | "review" | "working" | "discussion" | "resolved" | "cancelled" | "archived";

export type TriageCounts = {
  all: number;
  action: number;
  running: number;
  review: number;
  blocked: number;
  discussion: number;
  archived: number;
};

export type TriageUpstreamDep = {
  id: string;
  thread?: ChatProjectThread;
  title: string;
  satisfied: boolean;
};

export function isWaitingInputThread(thread: ChatProjectThread): boolean {
  return threadOverview(thread)?.executionState === "waiting_input";
}

export function isFailedTriageThread(thread: ChatProjectThread): boolean {
  if (isWaitingInputThread(thread)) return false;
  const exec = threadOverview(thread)?.executionState;
  return exec === "failed" || thread.state === "failed" || thread.lastTurnStatus === "failed";
}

export function isRunningOrQueuedThread(thread: ChatProjectThread): boolean {
  const exec = threadOverview(thread)?.executionState;
  if (exec === "running" || exec === "queued" || exec === "cancel_requested") return true;
  return thread.activeTurnCount > 0 || thread.lastTurnStatus === "running" || thread.lastTurnStatus === "queued";
}

function isBlockedTriageThread(thread: ChatProjectThread, pendingApprovalIds: ReadonlySet<string>): boolean {
  if (thread.archived || thread.kind === "discussion") return false;
  if (pendingApprovalIds.has(thread.id) || isWaitingInputThread(thread) || isFailedTriageThread(thread)) return true;
  return threadBoardColumn(thread) === "blocked";
}

function isReviewTriageThread(thread: ChatProjectThread): boolean {
  if (thread.archived || thread.kind === "discussion") return false;
  return threadBoardColumn(thread) === "review";
}

export function triageGroupOf(thread: ChatProjectThread, pendingApprovalIds: ReadonlySet<string>): TriageGroup {
  if (thread.archived) return "archived";
  if (thread.kind === "discussion") return "discussion";
  if (isBlockedTriageThread(thread, pendingApprovalIds)) return "attention";
  const column = threadBoardColumn(thread);
  if (column === "review") return "review";
  if (column === "done") return "resolved";
  if (column === "cancelled") return "cancelled";
  return "working";
}

export function computeTriageCounts(
  threads: readonly ChatProjectThread[],
  pendingApprovalIds: ReadonlySet<string>,
  orphanApprovalCount = 0,
): TriageCounts {
  const counts: TriageCounts = {
    all: 0,
    action: orphanApprovalCount,
    running: 0,
    review: 0,
    blocked: orphanApprovalCount,
    discussion: 0,
    archived: 0,
  };
  for (const thread of threads) {
    if (thread.archived) {
      counts.archived += 1;
      continue;
    }
    counts.all += 1;
    if (thread.kind === "discussion") {
      counts.discussion += 1;
      continue;
    }
    const blocked = isBlockedTriageThread(thread, pendingApprovalIds);
    const review = isReviewTriageThread(thread);
    if (blocked) counts.blocked += 1;
    if (review) counts.review += 1;
    if (blocked || review) counts.action += 1;
    if (isRunningOrQueuedThread(thread)) counts.running += 1;
  }
  return counts;
}

function matchesChip(thread: ChatProjectThread, chip: TriageFilterChip, pendingApprovalIds: ReadonlySet<string>): boolean {
  if (chip === "archived") return Boolean(thread.archived);
  if (thread.archived) return false;
  if (chip === "all") return true;
  if (chip === "discussion") return thread.kind === "discussion";
  if (chip === "running") return thread.kind !== "discussion" && isRunningOrQueuedThread(thread);
  if (chip === "review") return isReviewTriageThread(thread);
  if (chip === "blocked") return isBlockedTriageThread(thread, pendingApprovalIds);
  return isBlockedTriageThread(thread, pendingApprovalIds) || isReviewTriageThread(thread);
}

function matchesSearch(thread: ChatProjectThread, search: string): boolean {
  const query = search.trim().toLocaleLowerCase();
  if (!query) return true;
  const overview = threadOverview(thread);
  const haystack = [
    thread.title,
    thread.objective,
    overview?.progress?.summary,
    overview?.blocker?.reason,
    ...thread.repositories.map((repo) => repo.name),
  ]
    .filter(Boolean)
    .join("\n")
    .toLocaleLowerCase();
  return haystack.includes(query);
}

export function matchesTriageFilters(
  thread: ChatProjectThread,
  filters: { chip: TriageFilterChip; search: string; repository: string },
  pendingApprovalIds: ReadonlySet<string>,
): boolean {
  if (!matchesChip(thread, filters.chip, pendingApprovalIds)) return false;
  if (filters.repository !== "all" && !thread.repositories.some((repo) => repo.path === filters.repository)) {
    return false;
  }
  return matchesSearch(thread, filters.search);
}

export function resolveThreadDependencies(
  threadId: string,
  workItems: readonly ProjectWorkItem[],
  threads: readonly ChatProjectThread[],
): { upstream: TriageUpstreamDep[]; downstream: Array<{ id: string; title: string }> } {
  const current = threads.find((item) => item.id === threadId);
  const currentWorkItem = workItems.find(
    (item) => item.threadId === threadId || Boolean(current?.workItemId && item.id === current.workItemId),
  );
  const upstream: TriageUpstreamDep[] = (currentWorkItem?.dependencies ?? []).map((dep) => {
    const depThread = threads.find(
      (item) => (dep.threadId && item.id === dep.threadId) || item.workItemId === dep.workItemId,
    );
    const satisfied = Boolean(
      dep.state === "satisfied" ||
      (depThread && (threadBoardColumn(depThread) === "done" || threadOverview(depThread)?.reviewState === "accepted")),
    );
    return {
      id: depThread?.id ?? dep.threadId ?? dep.workItemId,
      thread: depThread,
      title: depThread?.title ?? dep.workItemId,
      satisfied,
    };
  });
  const downstream = findUnlockedDownstream(threadId, [...workItems], [...threads]);
  return { upstream, downstream };
}

type RelativeTimeDescriptor =
  | { kind: "empty" }
  | { kind: "justNow" }
  | { kind: "minutes"; count: number }
  | { kind: "hours"; count: number }
  | { kind: "days"; count: number }
  | { kind: "date"; iso: string };

function describeRelativeThreadTime(iso: string | undefined, now = Date.now()): RelativeTimeDescriptor {
  if (!iso) return { kind: "empty" };
  const parsed = Date.parse(iso);
  if (!Number.isFinite(parsed)) return { kind: "empty" };
  const diffMs = Math.max(0, now - parsed);
  const minutes = Math.floor(diffMs / 60_000);
  if (minutes < 1) return { kind: "justNow" };
  if (minutes < 60) return { kind: "minutes", count: minutes };
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return { kind: "hours", count: hours };
  const days = Math.floor(hours / 24);
  if (days < 7) return { kind: "days", count: days };
  return { kind: "date", iso };
}

export function formatRelativeThreadTime(
  iso: string | undefined,
  t: (key: "chat.threadHub.triage.timeJustNow" | "chat.threadHub.triage.timeMinutes" | "chat.threadHub.triage.timeHours" | "chat.threadHub.triage.timeDays", values?: { count?: number }) => string,
  formatDateTime: (value: string | number | Date, options?: Intl.DateTimeFormatOptions) => string,
  now = Date.now(),
): string {
  const desc = describeRelativeThreadTime(iso, now);
  if (desc.kind === "empty") return "—";
  if (desc.kind === "justNow") return t("chat.threadHub.triage.timeJustNow");
  if (desc.kind === "minutes") return t("chat.threadHub.triage.timeMinutes", { count: desc.count });
  if (desc.kind === "hours") return t("chat.threadHub.triage.timeHours", { count: desc.count });
  if (desc.kind === "days") return t("chat.threadHub.triage.timeDays", { count: desc.count });
  return formatDateTime(desc.iso, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

export function shortenDigest(digest: string | undefined): string {
  if (!digest) return "—";
  if (digest.length <= 24) return digest;
  const colonIdx = digest.indexOf(":");
  if (colonIdx > 0 && colonIdx < 16) {
    const prefix = digest.slice(0, colonIdx + 1);
    const rest = digest.slice(colonIdx + 1);
    if (rest.length <= 16) return digest;
    return `${prefix}${rest.slice(0, 8)}…${rest.slice(-4)}`;
  }
  return `${digest.slice(0, 12)}…${digest.slice(-4)}`;
}

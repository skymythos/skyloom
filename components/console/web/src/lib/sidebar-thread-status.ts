import type { ChatProjectThread } from "../api/chat-projects";
import type { ChatConversation } from "./types";

export type SidebarThread = ChatProjectThread & { kind?: "discussion" | "execution"; source?: "user" | "agent" };
export type SidebarThreadStatus =
  | "waiting_input"
  | "awaiting_approval"
  | "stopped"
  | "failed"
  | "unknown"
  | "blocked"
  | "running"
  | "queued"
  | "review"
  | "preparing"
  | "user"
  | "agent";

const attentionStates = { waiting_input: "waiting_input", cancelled: "stopped", cancel_requested: "stopped", failed: "failed", unknown: "unknown" } as const;

const sidebarAttentionPriority: Record<SidebarThreadStatus, number> = {
  waiting_input: 0,
  awaiting_approval: 1,
  failed: 2,
  blocked: 3,
  review: 4,
  running: 5,
  preparing: 6,
  queued: 7,
  stopped: 8,
  unknown: 8,
  user: 9,
  agent: 9,
};

function executionStatus(thread: SidebarThread, pendingApprovalThreadIds?: ReadonlySet<string>): SidebarThreadStatus | undefined {
  const state = thread.overview?.executionState ?? thread.lastTurnStatus;
  if (state === "waiting_input" || state === "failed") return state;
  if (pendingApprovalThreadIds?.has(thread.id)) return "awaiting_approval";
  if (state && state in attentionStates) return attentionStates[state as keyof typeof attentionStates];
  if (state === "canceled") return "stopped";
  if (thread.overview?.blocker) return "blocked";
  if (thread.activeTurnCount > 0 || state === "running") return "running";
  if (state === "queued") return "queued";
  return undefined;
}

export function sidebarThreadStatus(thread: SidebarThread, pendingApprovalThreadIds?: ReadonlySet<string>): SidebarThreadStatus {
  const execution = executionStatus(thread, pendingApprovalThreadIds);
  if (execution) return execution;
  if (thread.overview?.reviewState === "pending" || thread.overview?.boardColumn === "review") return "review";
  if (thread.state === "preparing") return "preparing";
  return thread.source === "user" ? "user" : "agent";
}

export function sidebarConversationStatus(
  conversation: Pick<ChatConversation, "executionState" | "lastTurnStatus" | "runningTurnCount">,
): SidebarThreadStatus {
  const state = conversation.executionState;
  const last = conversation.lastTurnStatus;
  if (state === "waiting_input" || state === "waiting_question" || state === "waiting") return "waiting_input";
  if (state === "awaiting_approval" || state === "waiting_permission") return "awaiting_approval";
  if (state === "failed" || last === "failed") return "failed";
  if (state === "blocked") return "blocked";
  if (state === "running") return "running";
  if (state === "queued") return "queued";
  if (
    state === "canceled" || state === "cancelled" || state === "cancel_requested" ||
    last === "canceled" || last === "cancelled" || last === "cancel_requested"
  ) {
    return "stopped";
  }
  if (last === "queued") return "queued";
  if ((conversation.runningTurnCount ?? 0) > 0 || last === "running") return "running";
  return "user";
}

export function sortSidebarConversations<T extends ChatConversation>(items: readonly T[]): T[] {
  return items
    .map((conversation, index) => ({
      conversation,
      index,
      priority: sidebarAttentionPriority[sidebarConversationStatus(conversation)],
      updatedAtMs: Date.parse(conversation.updatedAt),
    }))
    .sort((left, right) => {
      if (left.priority !== right.priority) return left.priority - right.priority;
      const leftTime = Number.isFinite(left.updatedAtMs) ? left.updatedAtMs : -Infinity;
      const rightTime = Number.isFinite(right.updatedAtMs) ? right.updatedAtMs : -Infinity;
      if (leftTime !== rightTime) return rightTime - leftTime;
      return left.index - right.index;
    })
    .map((entry) => entry.conversation);
}

export type SidebarStatusCounts = {
  failedCount: number;
  approvalCount: number;
  waitingCount: number;
  reviewCount: number;
  runningCount: number;
};

export function countSidebarStatuses(statuses: readonly SidebarThreadStatus[]): SidebarStatusCounts {
  let failedCount = 0;
  let approvalCount = 0;
  let waitingCount = 0;
  let reviewCount = 0;
  let runningCount = 0;
  for (const status of statuses) {
    if (status === "failed" || status === "blocked") failedCount++;
    else if (status === "awaiting_approval") approvalCount++;
    else if (status === "waiting_input") waitingCount++;
    else if (status === "review") reviewCount++;
    else if (status === "running" || status === "preparing" || status === "queued") runningCount++;
  }
  return { failedCount, approvalCount, waitingCount, reviewCount, runningCount };
}

export function selectSidebarThreads(items: SidebarThread[], pendingApprovalThreadIds?: ReadonlySet<string>, maxSlots = 5) {
  const active = items.filter((item) => !item.archived);
  const ranked = active.map((thread, index) => ({
    thread,
    index,
    priority: sidebarAttentionPriority[sidebarThreadStatus(thread, pendingApprovalThreadIds)],
  }));
  ranked.sort((left, right) => left.priority - right.priority || left.index - right.index);
  const visible = ranked.slice(0, Math.max(0, maxSlots)).map((entry) => entry.thread);
  return { visible, total: active.length, overflow: Math.max(0, active.length - visible.length) };
}

export function sidebarThreadURL(workspaceId: string, projectId: string, mainConversationId: string, threadId: string) {
  const params = new URLSearchParams({ mode: "agent", project: projectId, conversation: mainConversationId, panel: "threads", thread: threadId });
  return `/w/${workspaceId}/chat?${params}`;
}

export function sidebarOverviewURL(workspaceId: string, projectId: string, mainConversationId?: string) {
  const params = new URLSearchParams({ mode: "agent", project: projectId });
  if (mainConversationId) params.set("conversation", mainConversationId);
  params.set("manage", "threads");
  return `/w/${workspaceId}/chat?${params}`;
}

export function sidebarAccessDenied(error: unknown) {
  return Boolean(error && typeof error === "object" && "status" in error && (error.status === 401 || error.status === 403));
}

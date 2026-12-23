import type { ChatProjectThread } from "../api/chat-projects";
import type { ProjectWorkItem } from "../api/project-workbench";
import { threadBoardColumn } from "./project-thread-overview";

/** 用户问题先于异常，业务进展只取持久证据；updatedAt 包含心跳，不能参与排序。 */
export function threadAttentionRank(thread: ChatProjectThread) {
  const overview = thread.overview;
  if (overview?.executionState === "waiting_input" || overview?.blocker?.owner === "user") return 0;
  if (overview?.executionState === "unknown" || overview?.executionState === "failed" || thread.state === "failed" || threadBoardColumn(thread) === "blocked") return 1;
  if (threadBoardColumn(thread) === "review") return 2;
  if (overview?.executionState === "queued" || overview?.executionState === "running" || threadBoardColumn(thread) === "todo" || threadBoardColumn(thread) === "progress") return 3;
  return 4;
}
export function compareThreadAttention(left: ChatProjectThread, right: ChatProjectThread, workItems: ProjectWorkItem[]) {
  const priorities = new Map(workItems.map(item => [item.id, item.priority]));
  const rank = threadAttentionRank(left) - threadAttentionRank(right);
  if (rank) return rank;
  const priority = (priorities.get(right.workItemId ?? "") ?? 0) - (priorities.get(left.workItemId ?? "") ?? 0);
  if (priority) return priority;
  const progress = Date.parse(right.overview?.lastProgressAt ?? "") - Date.parse(left.overview?.lastProgressAt ?? "");
  if (Number.isFinite(progress) && progress) return progress;
  if (left.overview?.lastProgressAt && !right.overview?.lastProgressAt) return -1;
  if (right.overview?.lastProgressAt && !left.overview?.lastProgressAt) return 1;
  return left.id.localeCompare(right.id);
}

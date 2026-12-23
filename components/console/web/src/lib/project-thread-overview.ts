import type { ChatProjectThread } from "../api/chat-projects";

export type ThreadBoardColumn = "discussion" | "todo" | "progress" | "blocked" | "review" | "done" | "cancelled";
export function threadOverview(thread: ChatProjectThread) {
  return thread.kind === "discussion" ? undefined : thread.overview;
}
const columns = new Set<string>(["todo", "progress", "blocked", "review", "done", "cancelled"]);
/** 新服务只接受服务端投影；旧服务缺少版本证据时绝不推断验收完成。 */
export function threadBoardColumn(thread: ChatProjectThread): ThreadBoardColumn {
  if (thread.kind === "discussion") return "discussion";
  const overview = threadOverview(thread);
  if (overview) return columns.has(overview.boardColumn ?? "") ? overview.boardColumn as ThreadBoardColumn : "blocked";
  if (thread.state === "failed" || thread.lastTurnStatus === "failed" || thread.reviewStatus === "rejected") return "blocked";
  if (thread.lastTurnStatus === "running") return "progress";
  if (thread.lastTurnStatus === "queued" || thread.state === "preparing") return "todo";
  if (thread.activeTurnCount > 0) return "blocked";
  if (thread.lastTurnStatus === "canceled") return "blocked";
  if (thread.lastTurnStatus === "succeeded") return "review";
  return "todo";
}

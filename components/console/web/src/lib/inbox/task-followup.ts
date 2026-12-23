import { taskFollowupList } from "../../api/generated/task-runtime/task-runtime";
import type { TaskFollowupStatus } from "../../api/generated/models";
import { ApiClientError } from "../../api/errors";
import { taskQuestionStatus } from "../../api/coordination";
import type { FollowupStatus, InboxFollowup } from "../inbox-followup";

const decisions = new Set(["pending", "answered", "declined", "cancelled", "timed_out"]);

function taskFollowup(item: InboxFollowup, row: TaskFollowupStatus): FollowupStatus {
  const { id } = item;
  if (row.state === "missing") return { id, state: "missing" };
  if (row.state !== "known" || typeof row.status !== "string" || !row.status) return { id, state: "unavailable" };
  if (!item.questionId) return { id, state: "known", status: row.status };
  if (!row.questionState || !decisions.has(row.questionState) || (row.questionSummary !== undefined && typeof row.questionSummary !== "string")) {
    return { id, state: "unavailable" };
  }
  return { id, state: "known", status: row.status, decision: taskQuestionStatus(row.questionState), questionSummary: row.questionSummary };
}

function unsupported(error: unknown) {
  return error instanceof ApiClientError && (
    (error.status === 404 && ["request.not_found", "http.404"].includes(error.code)) ||
    (error.status === 405 && ["request.method_not_allowed", "http.405"].includes(error.code))
  );
}

function validId(id: string) {
  return id.length > 0 && id.trim() === id && !id.includes("\0") && Array.from(id).length <= 256;
}

export function validTaskRef(item: InboxFollowup) {
  return validId(item.resourceId) && (item.questionId === undefined || validId(item.questionId));
}

export async function loadTaskFollowups(workspaceId: string, userId: string, refs: InboxFollowup[], signal?: AbortSignal) {
  if (!refs.length || !userId) return;
  const unavailable = () => new Map(refs.map(item => [item, { id: item.id, state: "unavailable" } satisfies FollowupStatus]));
  signal?.throwIfAborted();
  if (refs.length > 50) return unavailable();
  try {
    const items = refs.map(({ resourceId, questionId }) => ({ taskId: resourceId, questionId }));
    const { data } = await taskFollowupList({ workspaceId, items }, { signal, cache: "no-store" });
    signal?.throwIfAborted();
    if (data?.workspaceId !== workspaceId || data.userId !== userId || !Array.isArray(data.items) || data.items.length !== refs.length) return unavailable();
    const results = new Map<InboxFollowup, FollowupStatus>();
    for (const [index, item] of refs.entries()) {
      const row = data.items[index];
      if (row?.taskId !== item.resourceId || row.questionId !== item.questionId) return unavailable();
      results.set(item, taskFollowup(item, row));
    }
    return results;
  } catch (error) {
    if (signal?.aborted) throw error;
    if (unsupported(error)) return;
    return unavailable();
  }
}

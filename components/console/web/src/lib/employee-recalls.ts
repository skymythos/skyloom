import { employeeRecallList } from "../api/generated/employee-learning/employee-learning";
import type { EmployeeRecallEvent, EmployeeRecallPage, EmployeeRecallSelection } from "../api/generated/models";
import { LocalizedError } from "./i18n-errors";

export type { EmployeeRecallEvent, EmployeeRecallSelection, RecallExperienceSelection, RecallEvidence } from "../api/generated/models";
export type RecallListInput = { workspaceId: string; employeeId: string; cursor?: string; size?: number };

/** 用户/工作区查询分别缓存；拒绝跨范围响应和不前进的游标，不把协议错误当成空页。 */
export async function listEmployeeRecalls(input: RecallListInput, signal?: AbortSignal): Promise<EmployeeRecallPage> {
  const result = await employeeRecallList({ ...input, size: input.size ?? 10 }, { signal });
  const page = result.data;
  if (!page || !Array.isArray(page.items) || typeof page.hasMore !== "boolean" ||
    page.items.length > (input.size ?? 10) ||
    page.hasMore && (typeof page.nextCursor !== "string" || !page.nextCursor || page.nextCursor === input.cursor) ||
    !page.items.every(event => validEvent(event, input))) throw new LocalizedError("employeeRecall.invalidResponse");
  return page;
}

function validEvent(event: EmployeeRecallEvent, input: RecallListInput) {
  return Boolean(event && event.employeeId === input.employeeId && event.workspaceId === input.workspaceId &&
    nonEmpty(event.id) && typeof event.query === "string" && validTime(event.createdAt) &&
    nonEmpty(event.conversationId) && nonEmpty(event.turnId) &&
    ["recorded", "paused", "not_recorded"].includes(event.memoryStatus) &&
    ["recorded", "not_recorded", "unavailable"].includes(event.experienceStatus) &&
    Array.isArray(event.selected) && event.selected.every(validSelection));
}

function validSelection(entry: EmployeeRecallSelection) {
  if (!entry || !["memory", "experience"].includes(entry.kind) || !nonEmpty(entry.id) ||
    !Number.isSafeInteger(entry.revision) || entry.revision < 0 || typeof entry.title !== "string" ||
    entry.content !== undefined && typeof entry.content !== "string") return false;
  if (entry.kind === "memory") return true;
  return ["available", "not_recorded", "unavailable"].includes(entry.sourceState) &&
    Boolean(entry.verification && ["validated", "pending", "instruction", "not_recorded"].includes(entry.verification.state)) &&
    Array.isArray(entry.sources) && entry.sources.every(source => source && nonEmpty(source.id) &&
      ["source", "validation"].includes(source.role) && nonEmpty(source.source?.workspaceId) &&
      (source.testsExecuted === undefined || typeof source.testsExecuted === "boolean") &&
      (source.capturedAt === undefined || validTime(source.capturedAt)));
}

function nonEmpty(value: unknown): value is string { return typeof value === "string" && value.length > 0; }
function validTime(value: unknown) { return nonEmpty(value) && Number.isFinite(Date.parse(value)); }

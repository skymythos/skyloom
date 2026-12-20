import { workMergeRequests } from "../../api/generated/work/work";
import { employeeWorkSummary } from "../../api/generated/employee/employee";
import { ApiClientError } from "../../api/errors";
import type { ObservabilityWorkspaceReport, ObservabilitySummary } from "../../lib/observability-api";
export type DashboardWindow = { workspaceId: string; from: string; to: string; projectId?: string };
const count = (value: unknown): value is number => typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
const invalid = () => { throw new ApiClientError(502, "response.invalid", "Invalid dashboard response", null); };
function validDurationSummary(s: ObservabilitySummary) {
  if (s.durationKnownRuns === undefined && s.durationUnknownRuns === undefined) return s.durationP50Millis == null && s.durationP90Millis == null;
  return count(s.durationKnownRuns) && count(s.durationUnknownRuns) && s.durationKnownRuns + s.durationUnknownRuns === s.runs && (s.durationKnownRuns === 0 ? s.durationP50Millis == null && s.durationP90Millis == null : s.durationP50Millis != null && s.durationP90Millis != null && s.durationP50Millis <= s.durationP90Millis);
}
export function validateRunReport(value: ObservabilityWorkspaceReport) {
  const valid = (s: ObservabilitySummary) => s && [s.runs, s.completed, s.failed, s.canceled, s.running, s.knownCostRuns, s.unknownCostRuns].every(count) && s.completed + s.failed + s.canceled + s.running === s.runs && s.knownCostRuns + s.unknownCostRuns === s.runs && validDurationSummary(s) && Number.isFinite(s.estimatedCostUsd) && s.estimatedCostUsd >= 0 && [s.durationP50Millis, s.durationP90Millis].every(v => v == null || Number.isFinite(v) && v >= 0);
  if (!value || !valid(value.summary) || !Array.isArray(value.buckets) || !Array.isArray(value.models) || value.buckets.some(row => !Number.isFinite(Date.parse(row.start)) || !valid(row.summary)) || value.models.some(row => !valid(row.summary))) invalid();
  return value;
}
export async function getDashboardMergeRequests(input: DashboardWindow & { page: number; size: number }, signal?: AbortSignal) {
  const result = await workMergeRequests(input, { signal });
  const data = result.data;
  if (!data || data.coverage !== "readable_task_publications" || ![data.total, data.known, data.stale, data.unknown].every(count) || data.known + data.stale + data.unknown !== data.total || !Array.isArray(data.items) || data.items.some(row => !row.id || !Array.isArray(row.sourceTaskIds) || !["draft", "open", "closed", "merged", "unknown"].includes(row.state))) invalid();
  return data;
}
export async function getDashboardEmployees(input: DashboardWindow, signal?: AbortSignal) {
  const result = await employeeWorkSummary(input, { signal });
  const data = result.data;
  if (!data || data.coverage !== "authorized_employee_evidence" || !Array.isArray(data.items) || !count(data.employeeTotal) || data.items.some(row => !row.employeeId || !Array.isArray(row.sourceTaskIds) || [row.records, row.succeeded, row.failed, row.cancelled, row.unknown].some(value => value !== null && !count(value)))) invalid();
  return data;
}
export function delta(current: number | null | undefined, prior: number | null | undefined) {
  return current == null || prior == null || prior <= 0 ? null : (current / prior - 1) * 100;
}
export function rate(summary?: ObservabilitySummary) {
  const terminal = summary ? summary.completed + summary.failed : 0;
  return summary && terminal ? summary.completed / terminal * 100 : null;
}
export function completeCost(summary?: ObservabilitySummary) { return !!summary && summary.unknownCostRuns === 0; }
export function safeProviderHref(raw: string) {
  try { const url = new URL(raw); return ["https:", "http:"].includes(url.protocol) && !url.username && !url.password ? url.href : undefined; } catch { return undefined; }
}

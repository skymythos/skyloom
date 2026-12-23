import type { EnvironmentVariableDraft } from "./environment-config-api";
import { newEnvironmentVariable } from "./environment-variable-draft";

type BatchIssue = "keyRequired" | "keyInvalid" | "existing" | "duplicate" | "valueRequired";
export type BatchErrors = Record<string, { key?: BatchIssue; value?: BatchIssue }>;

export function newBatchRows(): EnvironmentVariableDraft[] {
  return Array.from({ length: 3 }, () => newEnvironmentVariable());
}

export function batchValue(row: EnvironmentVariableDraft): string {
  return row.binding.kind === "literal" ? row.binding.value ?? "" : "";
}

export function validateBatch(rows: EnvironmentVariableDraft[], existingKeys: string[]): { errors: BatchErrors; drafts: EnvironmentVariableDraft[] } {
  const existing = new Set(existingKeys.map((key) => key.trim().toUpperCase()));
  const drafts = rows.filter((row) => row.key.trim() || batchValue(row).trim()).map((row) => ({ ...row, key: row.key.trim().toUpperCase() }));
  const counts = new Map<string, number>();
  drafts.forEach((row) => counts.set(row.key, (counts.get(row.key) ?? 0) + 1));
  const errors: BatchErrors = {};
  for (const row of drafts) {
    const issue: BatchErrors[string] = {};
    if (!row.key) issue.key = "keyRequired";
    else if (!/^[A-Z_][A-Z0-9_]{0,127}$/.test(row.key)) issue.key = "keyInvalid";
    else if (existing.has(row.key)) issue.key = "existing";
    else if ((counts.get(row.key) ?? 0) > 1) issue.key = "duplicate";
    if (!batchValue(row).trim()) issue.value = "valueRequired";
    if (issue.key || issue.value) errors[row.rowId] = issue;
  }
  return { errors, drafts };
}

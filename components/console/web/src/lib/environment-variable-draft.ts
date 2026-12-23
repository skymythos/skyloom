import { createRequestId } from "./request-id";
import type { EnvironmentVariable, EnvironmentVariableBinding, EnvironmentVariableDraft } from "./environment-config-api";
import type { MessageKey, MessageValues } from "./i18n";

export function newEnvironmentVariable(key = ""): EnvironmentVariableDraft {
  return { rowId: createRequestId(), key, binding: { kind: "literal", value: "" }, secret: true, allowedHostsText: "", revision: 0 };
}
export function environmentVariableDrafts(variables: EnvironmentVariable[]): EnvironmentVariableDraft[] {
  return variables.map((variable) => ({
    ...newEnvironmentVariable(variable.key),
    binding: { ...variable.binding },
    secret: variable.secret,
    allowedHostsText: (variable.allowedHosts ?? []).join(", "),
    revision: variable.revision,
    updatedAt: variable.updatedAt,
    savedValueAvailable: variable.resolution.status === "resolved",
  }));
}
export function parseAllowedHostsInput(raw?: string): string[] {
  if (!raw?.trim()) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[\n,]+/)) {
    const host = part.trim().toLowerCase().replace(/\.$/, "");
    if (!host || seen.has(host)) continue;
    seen.add(host);
    out.push(host);
  }
  return out.sort();
}
export function sameAllowedHosts(left?: string[], right?: string[]): boolean {
  const a = [...(left ?? [])].map((h) => h.trim().toLowerCase()).filter(Boolean).sort();
  const b = [...(right ?? [])].map((h) => h.trim().toLowerCase()).filter(Boolean).sort();
  return a.length === b.length && a.every((item, idx) => item === b[idx]);
}
function invalidAllowedHost(host: string): boolean {
  return !host || host === "*" || host.includes("/") || host.includes("://") || /\s/.test(host);
}
export type VariableDraftIssue = { key: MessageKey; values?: MessageValues };
export function variableDraftIssues(variables: EnvironmentVariableDraft[], current: EnvironmentVariable[] = []): VariableDraftIssue[] {
  const seen = new Set<string>();
  const issues: VariableDraftIssue[] = [];
  for (const variable of variables) {
    if (!/^[A-Z_][A-Z0-9_]{0,127}$/.test(variable.key)) issues.push({ key: "environment.bindings.keyInvalid" });
    else if (seen.has(variable.key)) issues.push({ key: "environment.bindings.duplicate", values: { key: variable.key } });
    seen.add(variable.key);
    if (variable.binding.kind === "envRef") {
      const previous = current.find((item) => item.key === variable.key);
      if (!previous || previous.secret !== variable.secret || !sameVariableBinding(previous.binding, variable.binding))
        issues.push({ key: "environment.bindings.actualValueRequired", values: { key: variable.key } });
    }
    if (variable.secret && parseAllowedHostsInput(variable.allowedHostsText).some(invalidAllowedHost))
      issues.push({ key: "environment.bindings.allowedHostsInvalid", values: { key: variable.key } });
    const resolution = resolveVariableDraft(variable.key, variables);
    if (resolution.cycle) issues.push({ key: "environment.bindings.cycle", values: { keys: resolution.cycle.join(" → ") } });
  }
  return issues;
}
export function resolveVariableDraft(
  key: string,
  variables: EnvironmentVariableDraft[],
): { missing: string[]; cycle?: string[]; secret: boolean } {
  const path: string[] = [];
  let next = key,
    secret = false;
  while (true) {
    if (path.includes(next)) return { missing: [], cycle: [...path, next], secret };
    path.push(next);
    const variable = variables.find((item) => item.key === next);
    if (!variable) return { missing: [next], secret };
    secret ||= variable.secret;
    if (variable.binding.kind === "envRef") {
      next = variable.binding.key;
      continue;
    }
    secret ||= !!variable.binding.secret;
    const retained = variable.revision > 0 && variable.binding.value === undefined && variable.savedValueAvailable !== false;
    return { missing: retained || !!variable.binding.value?.trim() ? [] : [next], secret };
  }
}
export function sameVariableBinding(left: EnvironmentVariableBinding, right: EnvironmentVariableBinding): boolean {
  return (
    left.kind === right.kind &&
    (left.kind === "envRef" && right.kind === "envRef"
      ? left.key === right.key
      : left.kind === "literal" && right.kind === "literal" && left.value === right.value && left.secret === right.secret)
  );
}

export function environmentVariableReference(key: string): string {
  return `env.${key}`;
}

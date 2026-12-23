import { parseDocument, stringify } from "yaml";
import type { PlatformResourceKind } from "./platform-resource-draft";

const WORKNODE_KEYS = new Set([
  "employee", "title", "description", "model", "skills", "mcp", "allowSubagents",
  "subagents", "unitGate", "timeout", "prompt", "agentRuntime", "hooks",
  "attemptBudget", "interaction", "environment", "caches", "extractionSource",
]);
const FLOW_SPEC_KEYS = new Set(["title", "description", "inputs", "worknodes", "policy"]);
const FLOW_NODE_KEYS = new Set([
  "employeeId", "id", "title", "kind", "employee", "template", "prompt", "model",
  "dependsOn", "inputs", "outputs", "outputContracts", "completionApproval",
  "promoteChanges", "skills", "mcp", "agentRuntime", "hooks", "subagents",
  "attemptBudget", "interaction", "environment", "caches",
]);
const KEBAB_NAME = /^[a-z][a-z0-9-]{0,62}$/;
const INPUT_NAME = /^[a-z][a-z0-9_-]{0,62}$/;
const SEMVER = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;

const isRecord = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);
const hasText = (v: unknown): v is string => typeof v === "string" && v.trim().length > 0;
const pickKeys = (src: Record<string, unknown>, allowed: Set<string>): Record<string, unknown> => {
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(src)) if (allowed.has(k) && v !== undefined) out[k] = v;
  return out;
};

function sanitizeSlug(raw: unknown, allowUnderscore: boolean, fallback: string): string {
  const value = typeof raw === "string" ? raw.trim() : "";
  const pattern = allowUnderscore ? INPUT_NAME : KEBAB_NAME;
  if (pattern.test(value)) return value;
  const sep = allowUnderscore ? "_" : "-";
  const normalized = value
    .replace(/([a-z0-9])([A-Z])/g, `$1${sep}$2`)
    .toLowerCase()
    .replace(allowUnderscore ? /[^a-z0-9_-]+/g : /[^a-z0-9-]+/g, sep)
    .replace(/^[^a-z]+/, "")
    .slice(0, 63)
    .replace(/[-_]+$/, "");
  return pattern.test(normalized) ? normalized : fallback;
}

function normalizeSkillRefs(raw: unknown): unknown {
  if (!Array.isArray(raw)) return raw;
  return raw.map((item) => {
    if (typeof item !== "string") return item;
    const trimmed = item.trim();
    return trimmed && !trimmed.includes("@") ? `${trimmed}@latest` : trimmed;
  });
}

function hasEmployeeRef(spec: Record<string, unknown>): boolean {
  return isRecord(spec.employee) && hasText(spec.employee.id);
}

function normalizeISODuration(raw: unknown, fallback?: string): string | undefined {
  if (!hasText(raw)) return fallback;
  const trimmed = raw.trim().toUpperCase();
  if (/^PT(?:\d+H)?(?:\d+M)?(?:\d+S)$/.test(trimmed) && trimmed.length > 2) return trimmed;
  const dayISO = /^P(\d+)D$/.exec(trimmed);
  if (dayISO) {
    const hours = Number(dayISO[1]) * 24;
    return hours > 0 ? `PT${hours}H` : fallback;
  }
  const simple = /^(?:(\d+)D)?(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?$/.exec(trimmed);
  if (simple && (simple[1] || simple[2] || simple[3] || simple[4])) {
    const hours = Number(simple[1] ?? 0) * 24 + Number(simple[2] ?? 0);
    const mins = Number(simple[3] ?? 0);
    const secs = Number(simple[4] ?? 0);
    const out = `PT${hours > 0 ? `${hours}H` : ""}${mins > 0 ? `${mins}M` : ""}${secs > 0 ? `${secs}S` : ""}`;
    if (out.length > 2) return out;
  }
  return fallback;
}

function normalizeAttemptBudget(rawBudget: unknown, rawTopTimeout?: unknown): Record<string, unknown> | undefined {
  const budget = isRecord(rawBudget) ? { ...rawBudget } : {};
  const timeout = normalizeISODuration(budget.timeout ?? rawTopTimeout);
  if (timeout) budget.timeout = timeout;
  else delete budget.timeout;
  return Object.keys(budget).length > 0 ? budget : undefined;
}

function normalizeInteraction(rawInteraction: unknown): Record<string, unknown> | undefined {
  if (!isRecord(rawInteraction)) return undefined;
  const out = { ...rawInteraction };
  if (out.timeout !== undefined) {
    const timeout = normalizeISODuration(out.timeout, "PT1H");
    if (timeout) out.timeout = timeout;
  }
  return out;
}

function normalizeCompletionApproval(rawApproval: unknown, outputs: string[]): Record<string, unknown> | undefined {
  if (!isRecord(rawApproval)) return undefined;
  const artifact = hasText(rawApproval.artifact) && outputs.includes(rawApproval.artifact.trim())
    ? rawApproval.artifact.trim()
    : outputs[0] ?? "result";
  const out: Record<string, unknown> = {
    artifact,
    timeout: normalizeISODuration(rawApproval.timeout, "PT24H") ?? "PT24H",
    onTimeout: "fail-task",
  };
  if (hasText(rawApproval.enabledWhenInput)) out.enabledWhenInput = rawApproval.enabledWhenInput.trim();
  return out;
}

function normalizeWorkNodeSpec(spec: Record<string, unknown>, fallbackTitle: string): Record<string, unknown> {
  const out = pickKeys(spec, WORKNODE_KEYS);
  if (!hasText(out.unitGate)) out.unitGate = "manual";
  if (hasEmployeeRef(out)) {
    delete out.model;
    delete out.prompt;
  } else {
    if (!hasText(out.title)) out.title = fallbackTitle;
    if (!hasText(out.model)) out.model = "task-default";
  }
  const hasSubagents = Array.isArray(out.subagents) && out.subagents.length > 0;
  if (out.allowSubagents !== undefined || hasSubagents) out.allowSubagents = hasSubagents;
  if (out.attemptBudget !== undefined) {
    const budget = normalizeAttemptBudget(out.attemptBudget);
    if (budget) out.attemptBudget = budget;
    else delete out.attemptBudget;
  }
  if (out.interaction !== undefined) out.interaction = normalizeInteraction(out.interaction);
  if (out.skills !== undefined) out.skills = normalizeSkillRefs(out.skills);
  return out;
}

function normalizeFlowInputs(rawInputs: unknown): { inputs?: Record<string, unknown>; renames: Map<string, string> } {
  const renames = new Map<string, string>();
  const entries: Array<[string, unknown]> = [];
  if (Array.isArray(rawInputs)) {
    for (const item of rawInputs) if (isRecord(item) && hasText(item.name)) entries.push([item.name, item]);
  } else if (isRecord(rawInputs)) {
    entries.push(...Object.entries(rawInputs));
  } else {
    return { renames };
  }
  const inputs: Record<string, unknown> = {};
  for (const [rawKey, rawDef] of entries) {
    const key = sanitizeSlug(rawKey, true, "input");
    if (key !== rawKey.trim()) renames.set(rawKey.trim(), key);
    const entry: Record<string, unknown> = {
      type: isRecord(rawDef) && hasText(rawDef.type) ? rawDef.type.trim() : hasText(rawDef) ? rawDef.trim() : "string",
    };
    if (isRecord(rawDef) && typeof rawDef.required === "boolean") entry.required = rawDef.required;
    inputs[key] = entry;
  }
  return { inputs, renames };
}

function rewriteInputRefs(text: string, renames: Map<string, string>): string {
  let result = text;
  for (const [oldKey, newKey] of renames) {
    result = result.replaceAll(`input.${oldKey}`, `input.${newKey}`);
  }
  return result;
}

function normalizeFlowNode(rawNode: Record<string, unknown>, idMap: Map<string, string>, inputRenames: Map<string, string>): Record<string, unknown> {
  const node = pickKeys(rawNode, FLOW_NODE_KEYS);
  node.id = idMap.get(String(rawNode.id ?? "").trim()) ?? sanitizeSlug(rawNode.id, false, "step");
  if (!hasText(node.title)) node.title = String(node.id);
  const hasTemplate = isRecord(node.template) && hasText(node.template.name);
  if (!hasText(node.kind) || node.kind === "inline") node.kind = hasTemplate ? "template" : "generated";
  if (Array.isArray(node.dependsOn)) {
    node.dependsOn = node.dependsOn.map((d) => idMap.get(String(d).trim()) ?? sanitizeSlug(d, false, "")).filter((d) => d && d !== node.id);
  }
  const outputs = Array.isArray(node.outputs) ? node.outputs.filter(hasText).map((item) => item.trim()) : [];
  node.outputs = outputs.length > 0 ? outputs : ["result"];
  if (node.completionApproval !== undefined) {
    node.completionApproval = normalizeCompletionApproval(node.completionApproval, node.outputs as string[]);
  }
  if (hasText(node.prompt)) node.prompt = rewriteInputRefs(node.prompt, inputRenames);
  if (node.kind === "generated") {
    if (hasEmployeeRef(node)) {
      delete node.model;
      delete node.prompt;
      delete node.agentRuntime;
      delete node.attemptBudget;
      delete node.interaction;
      delete node.skills;
      delete node.mcp;
    } else {
      if (!hasText(node.model)) node.model = "task-default";
      const budget = normalizeAttemptBudget(node.attemptBudget, rawNode.timeout);
      if (budget) node.attemptBudget = budget;
      else delete node.attemptBudget;
      if (node.interaction !== undefined) node.interaction = normalizeInteraction(node.interaction);
    }
  }
  if (node.skills !== undefined) node.skills = normalizeSkillRefs(node.skills);
  return node;
}

function normalizeFlowSpec(spec: Record<string, unknown>, fallbackTitle: string): Record<string, unknown> {
  const out = pickKeys(spec, FLOW_SPEC_KEYS);
  if (!hasText(out.title)) out.title = fallbackTitle;
  const { inputs, renames } = normalizeFlowInputs(out.inputs);
  if (inputs) out.inputs = inputs;
  else delete out.inputs;
  if (Array.isArray(out.worknodes)) {
    const idMap = new Map<string, string>();
    const rawNodes = out.worknodes.filter(isRecord);
    rawNodes.forEach((n, idx) => {
      const rawId = typeof n.id === "string" ? n.id.trim() : "";
      idMap.set(rawId, sanitizeSlug(rawId, false, `step-${idx + 1}`));
    });
    out.worknodes = rawNodes.map((n) => normalizeFlowNode(n, idMap, renames));
  }
  return out;
}

/** 助手候选在进入草稿宿主与创建表单前，剥离过时字段并补齐严格后端契约所需的默认字段。 */
export function normalizeCreationCandidateSource(kind: PlatformResourceKind, source: string): string {
  if (kind !== "worknode" && kind !== "flow") return source;
  try {
    const doc = parseDocument(source);
    if (doc.errors.length) return source;
    const raw = doc.toJS({ maxAliasCount: 0 });
    const expectedKind = kind === "flow" ? "Flow" : "WorkNode";
    if (!isRecord(raw) || raw.apiVersion !== "fusion.io/v1alpha1" || raw.kind !== expectedKind || !isRecord(raw.metadata) || !isRecord(raw.spec)) {
      return source;
    }
    const name = sanitizeSlug(raw.metadata.name, false, kind === "flow" ? "new-flow" : "new-worknode");
    const metadata: Record<string, unknown> = { name };
    if (hasText(raw.metadata.version) && SEMVER.test(raw.metadata.version.trim())) {
      metadata.version = raw.metadata.version.trim();
    }
    const spec = kind === "flow" ? normalizeFlowSpec(raw.spec, name) : normalizeWorkNodeSpec(raw.spec, name);
    return stringify({ apiVersion: "fusion.io/v1alpha1", kind: expectedKind, metadata, spec }, { lineWidth: 0 });
  } catch {
    return source;
  }
}

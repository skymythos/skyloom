import type { StepStatus } from "./flow-canvas";
import type { FlowDefinition, FlowStep, RunStepSummary } from "../../lib/fusion-agents/contract";
import { STEP_RESULT, promptReferences } from "../../lib/fusion-agents/flow-rules";
import type { MessageKey } from "../../lib/i18n";
import type { RunInputDraft } from "../../pages/fusion-agents/run-input-fields";

export interface StepTrialCacheEntry {
  output: string;
  taskSnapshot: string;
  bindingSnapshot?: string;
  runId?: string;
}

type UpstreamBindingStatus = "root" | "missing" | "fresh" | "stale" | "mock";

export interface ResolvedUpstreamItem {
  upstreamStep: FlowStep;
  kind: Exclude<UpstreamBindingStatus, "root">;
  text: string;
  hasCache: boolean;
}

export interface ResolvedUpstreamState {
  status: UpstreamBindingStatus;
  items: ResolvedUpstreamItem[];
  primary: ResolvedUpstreamItem | null;
}

export type PromptSegment =
  | { kind: "text"; text: string }
  | { kind: "task"; label: string; text: string; missing: boolean }
  | { kind: "upstream"; label: string; text: string; missing: boolean };

export interface NewFlowTrialHandoff {
  flowId: string;
  activeRunId: string;
  scopeMode: "full" | "step";
  targetStepId: string;
  inputsConfirmedOnce: boolean;
  draft: RunInputDraft;
  stepTrialCache: Record<string, StepTrialCacheEntry>;
  upstreamMocks: Record<string, Record<string, string>>;
  lastValidatedTasks: Record<string, string>;
}

let pendingNewFlowHandoff: NewFlowTrialHandoff | null = null;

/** 保存新建流程首次试运行创建出的服务端草稿接力状态，跨路由复用工作台。 */
export function stashNewFlowTrialHandoff(handoff: NewFlowTrialHandoff) {
  pendingNewFlowHandoff = handoff;
}

/** 在新建流程重定向到 /flows/:flowId 时一次性消费并清空接力状态。 */
export function consumeNewFlowTrialHandoff(flowId: string): NewFlowTrialHandoff | null {
  if (!pendingNewFlowHandoff || pendingNewFlowHandoff.flowId !== flowId) return null;
  const handoff = pendingNewFlowHandoff;
  pendingNewFlowHandoff = null;
  return handoff;
}

/** 找出依赖当前步骤的直接下游步骤，供单步调试接力使用。 */
export function downstreamStepsOf(steps: FlowStep[], stepId: string): FlowStep[] {
  return steps.filter((step) => step.dependsOn.includes(stepId));
}

/** 收集当前步骤声明或连线引用的所有上游步骤，计算其调试缓存 / Mock 状态。 */
export function resolveUpstreamBindings(
  steps: FlowStep[],
  targetStep: FlowStep,
  stepTrialCache: Record<string, StepTrialCacheEntry>,
  upstreamMocks: Record<string, Record<string, string>>,
): ResolvedUpstreamState {
  const referencedIds = new Set<string>(targetStep.dependsOn);
  for (const ref of promptReferences(targetStep.task, steps.map((s) => s.name), steps)) {
    if (ref.kind === "step") {
      const source = steps.find((s) => s.name === ref.step);
      if (source) referencedIds.add(source.id);
    }
  }
  const items: ResolvedUpstreamItem[] = [];
  for (const step of steps) {
    if (!referencedIds.has(step.id)) continue;
    const cache = stepTrialCache[step.id];
    const mock = upstreamMocks[targetStep.id]?.[step.id];
    if (mock !== undefined) {
      items.push({ upstreamStep: step, kind: "mock", text: mock, hasCache: Boolean(cache) });
    } else if (!cache) {
      items.push({ upstreamStep: step, kind: "missing", text: "", hasCache: false });
    } else if (cache.taskSnapshot !== step.task || cache.bindingSnapshot !== bindingSnapshot(step)) {
      items.push({ upstreamStep: step, kind: "stale", text: cache.output, hasCache: true });
    } else {
      items.push({ upstreamStep: step, kind: "fresh", text: cache.output, hasCache: true });
    }
  }
  if (!items.length) return { status: "root", items: [], primary: null };
  const missingItem = items.find((item) => item.kind === "missing");
  if (missingItem) return { status: "missing", items, primary: missingItem };
  const staleItem = items.find((item) => item.kind === "stale");
  if (staleItem) return { status: "stale", items, primary: staleItem };
  const mockItem = items.find((item) => item.kind === "mock");
  if (mockItem) return { status: "mock", items, primary: mockItem };
  return { status: "fresh", items, primary: items[0] };
}

/** 构造用于后端单步隔离试运行的上游输出映射。 */
export function bindingSnapshot(step: FlowStep) {
  return step.managedAgentRef ? JSON.stringify([step.managedAgentRef, step.outputs]) : undefined;
}

export function buildTypedUpstreamValues(resolved: ResolvedUpstreamState): Record<string, Record<string, unknown>> | undefined {
  const values = resolved.items.flatMap(({ upstreamStep, kind, text }) => {
    if (!upstreamStep.outputs?.length || kind === "missing") return [];
    const value: unknown = JSON.parse(text);
    if (!value || typeof value !== "object" || Array.isArray(value)) throw new TypeError("Expected a JSON object");
    return [[upstreamStep.id, value as Record<string, unknown>] as const];
  });
  return values.length ? Object.fromEntries(values) : undefined;
}

export function buildUpstreamOutputsPayload(
  resolved: ResolvedUpstreamState,
  versioned = false,
): Record<string, string> | undefined {
  const entries = resolved.items
    .filter((item) => item.kind !== "missing" && (!versioned || !item.upstreamStep.outputs?.length))
    .map((item) => [item.upstreamStep.id, item.text] as const);
  return entries.length ? Object.fromEntries(entries) : undefined;
}

/** 把步骤指令拆分为普通文本、测试入参替换块与上游结果替换块，用于“实际发送指令”预览。 */
export function renderPromptPreviewSegments(
  task: string,
  steps: FlowStep[],
  inputs: Record<string, unknown>,
  upstreamValues: Record<string, string>,
): PromptSegment[] {
  if (!task) return [];
  const pattern = /\{\{\{\s*input\.([^{}\s]+)\s*\}\}\}|\{\{\s*([^{}\s]+)\s*\}\}/g;
  const segments: PromptSegment[] = [];
  let cursor = 0;

  for (const match of task.matchAll(pattern)) {
    const start = match.index ?? 0;
    if (start > cursor) {
      segments.push({ kind: "text", text: task.slice(cursor, start) });
    }
    const triple = match[1];
    const mustache = match[2];
    const resolved = resolveToken(triple, mustache, steps, inputs, upstreamValues);
    segments.push(resolved);
    cursor = start + match[0].length;
  }
  if (cursor < task.length) {
    segments.push({ kind: "text", text: task.slice(cursor) });
  }
  return segments;
}

function resolveToken(
  triple: string | undefined,
  mustache: string | undefined,
  steps: FlowStep[],
  inputs: Record<string, unknown>,
  upstreamValues: Record<string, string>,
): PromptSegment {
  if (triple) {
    const base = triple.endsWith(`_${STEP_RESULT}`)
      ? triple.slice(0, -(STEP_RESULT.length + 1))
      : triple;
    const upStep = steps.find((step) => step.id === base || step.name === base);
    if (upStep) {
      const value = upstreamValues[upStep.id];
      return {
        kind: "upstream",
        label: upStep.name,
        text: value ?? "",
        missing: value === undefined,
      };
    }
    const rawVal = inputs[triple];
    return formatInputSegment(triple, rawVal);
  }
  const name = mustache ?? "";
  const upStep = steps.find((step) => step.name === name);
  if (upStep) {
    const value = upstreamValues[upStep.id];
    return {
      kind: "upstream",
      label: upStep.name,
      text: value ?? "",
      missing: value === undefined,
    };
  }
  return formatInputSegment(name, inputs[name]);
}

function formatInputSegment(name: string, rawVal: unknown): PromptSegment {
  if (rawVal === undefined || rawVal === "") {
    return { kind: "task", label: name, text: "", missing: true };
  }
  const text = typeof rawVal === "string" ? rawVal : JSON.stringify(rawVal);
  return { kind: "task", label: name, text, missing: false };
}

/** 汇总运行实况与本地调试缓存，用于在 FlowCanvas 节点上投影绿色/黄色/运行中状态。 */
export function canvasTrialStatuses(
  flow: FlowDefinition,
  stepTrialCache: Record<string, StepTrialCacheEntry>,
  activeSteps: RunStepSummary[] | undefined,
  isRunning: boolean,
): Record<string, StepStatus> | undefined {
  const map: Record<string, StepStatus> = {};
  for (const step of flow.steps) {
    const live = activeSteps?.find((item) => item.id === step.id);
    if (isRunning && live) {
      map[step.id] = {
        status: live.status === "pending" ? "running" : live.status,
        label: live.label as MessageKey,
      };
      continue;
    }
    if (live?.status === "failed") {
      map[step.id] = { status: "failed", label: live.label as MessageKey };
      continue;
    }
    const cache = stepTrialCache[step.id];
    if (!cache) continue;
    if (cache.taskSnapshot === step.task && cache.bindingSnapshot === bindingSnapshot(step)) {
      map[step.id] = { status: "succeeded", label: "automation.trial.canvasCachedSub" };
    } else {
      map[step.id] = { status: "waiting", label: "automation.trial.canvasStaleSub" };
    }
  }
  return Object.keys(map).length > 0 ? map : undefined;
}

export function extractStepResultText(step: RunStepSummary): string {
  const raw = step.output?.result;
  if (typeof raw === "string") return raw;
  if (raw === undefined || raw === null) return "";
  return JSON.stringify(raw, null, 2);
}

/** 生成上游步骤示例 Mock 数据，便于在未连带前置步骤时快速单步调试。 */
export function sampleUpstreamMock(upstreamStep: FlowStep, sampleSummary: string): string {
  if (upstreamStep.managedAgentRef && upstreamStep.outputs?.length) {
    const example = { string: sampleSummary, "string[]": [sampleSummary], number: 0, boolean: false, object: {}, "file[]": [] };
    return JSON.stringify(Object.fromEntries(upstreamStep.outputs.map(({ name, type }) => [name, example[type]])), null, 2);
  }
  return JSON.stringify(
    {
      sourceStep: upstreamStep.name,
      summary: sampleSummary,
      items: [{ id: "sample-1", status: "ok" }],
    },
    null,
    2,
  );
}

export function summarizeTrialInputs(
  fields: FlowDefinition["steps"][number]["inputs"],
  values: Record<string, unknown>,
  emptyText: string,
): string {
  if (!fields.length) return emptyText;
  const parts = fields.slice(0, 2).map((field) => {
    const val = values[field.name];
    if (val === undefined || val === "") return `${field.name}: —`;
    const str = typeof val === "string" ? val : JSON.stringify(val);
    return str.length > 18 ? `${str.slice(0, 18)}…` : str;
  });
  return fields.length > 2 ? `${parts.join(" · ")} +${fields.length - 2}` : parts.join(" · ");
}

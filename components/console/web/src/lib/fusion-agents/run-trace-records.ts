import type { RunDetail, RunToolCall } from "./contract";
import { stepStatusLabel } from "./run-projection";
import type { MessageKey, Translator } from "../i18n";

type TraceRun = Pick<RunDetail, "inputs" | "steps" | "flowSteps" | "createdAtIso">;

export type TraceSelection = { stepId: string; kind: "step" | "attempt" | "context"; attempt?: number };
export interface RunTraceRecord {
  id: string;
  kind: "input" | "tool" | TraceSelection["kind"];
  tool?: RunToolCall;
  selection: TraceSelection | null;
  at?: string;
  text: string;
  label: string;
  error?: boolean;
}

/** 列表使用单行摘要；原始内容留在检查器，保留 0、false 和空对象。 */
export function tracePreview(value: unknown): string {
  return (typeof value === "string" ? value : JSON.stringify(value) ?? "").replace(/\s+/g, " ");
}

function stepRecords(run: TraceRun, step: RunDetail["steps"][number], t: Translator): RunTraceRecord[] {
  const node = run.flowSteps.find((item) => item.id === step.id);
  const records: RunTraceRecord[] = [];
  if (node) records.push({ id: `context:${step.id}`, kind: "context", selection: { stepId: step.id, kind: "context" }, at: step.startedAt, text: node.task, label: t("automation.traces.taskFor", { name: step.name }) });
  for (const attempt of step.attempts ?? []) records.push({
    id: `attempt:${step.id}:${attempt.number}`, kind: "attempt", selection: { stepId: step.id, kind: "attempt", attempt: attempt.number }, at: attempt.atIso,
    text: `#${attempt.number} · ${t(stepStatusLabel(attempt.status))}${attempt.error ? ` · ${attempt.error}` : ""}`,
    label: t("automation.traces.inspectAttempt", { name: step.name, number: attempt.number }), error: attempt.status === "failed",
  });
  const output = step.output as { result?: unknown; text?: unknown } | undefined;
  const summary = output?.result ?? output?.text;
  records.push({
    id: `step:${step.id}`, kind: "step", selection: { stepId: step.id, kind: "step" }, at: step.finishedAt ?? step.startedAt,
    text: summary !== undefined ? tracePreview(summary) : `${t(step.label as MessageKey)}${step.error ? ` · ${step.error}` : ""}`,
    label: t("automation.traces.inspect", { name: step.name }), error: step.status === "failed",
  });
  return records;
}

function recordedTime(at: string | undefined): number {
  const value = Date.parse(at ?? "");
  return Number.isFinite(value) ? value : Infinity;
}

/** 并行节点按已记录时间交错；未知时间稳定放在已知记录之后，不推测执行顺序。 */
export function runTraceRecords(run: TraceRun, t: Translator, calls: RunToolCall[] = []): RunTraceRecord[] {
  const input: RunTraceRecord = { id: "input", kind: "input", selection: null, at: run.createdAtIso, text: tracePreview(run.inputs), label: t("automation.traces.runInputs") };
  const records = run.steps.flatMap((step) => stepRecords(run, step, t));
  records.push(...calls.map((call): RunTraceRecord => ({ id: `tool:${call.id}`, kind: "tool", tool: call, selection: { stepId: call.nodeId, kind: "context" }, at: call.startedAt ?? call.observedAt, text: `${call.name} ${call.kind} #${call.attempt} ${call.status}`, label: t("automation.tools.inspect", { name: call.name, number: call.attempt }), error: call.status === "failed" })));
  records.sort((left, right) => recordedTime(left.at) - recordedTime(right.at));
  return [input, ...records];
}

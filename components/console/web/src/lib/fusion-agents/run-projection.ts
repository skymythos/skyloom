// 内核 Run 投影为运行详情。只有纯函数；结论规则与合同 Run.Conclusion() 一致。
import { classifySessionError, isCleanLocalizedError } from "../autopilot/session-error";
import { displayTime } from "./time";
import type { MessageKey, MessageValues, Translator } from "../i18n";
import type { CoworkDeliverTarget, CoworkExecutionAttempt, CoworkNodeResult, CoworkRun, CoworkUsage } from "../../api/generated/models";
import type { ArtifactRef, ManagedAgentReference, RunArtifact, RunDetail, RunEnvironmentSnapshot, RunEvent, RunModelSnapshot, RunStatus, RunSummary, RunTriggerSource, RunTriggerSourceKind } from "./contract";
import type { KernelDefinition, KernelNode } from "./kernel-mapping";

/** 内核 deliverTo 转为页面目标；流程配置和运行详情使用同一投影。 */
export function deliverTargetValue(target: CoworkDeliverTarget | null | undefined): string | null {
  if (!target) return null;
  if (target.platformBotId) return target.externalUserId && !target.externalChatId ? `platform:${target.platformBotId}:${target.externalUserId}` : null;
  if (target.externalUserId && !target.externalChatId) return `user:${target.externalUserId}`;
  return target.externalChatId ?? null;
}

/** 定义已删除或无法读取时，用运行自己的字段生成只有名称的定义。名称优先使用运行冻结的名称。 */
export function runDefinitionFallback(run: CoworkRun): KernelDefinition {
  return {
    id: run.definitionId,
    workspaceId: run.workspaceId,
    name: run.definitionName || run.definitionId,
    description: "",
    revision: run.revision,
    executionClass: "job",
    activation: "manual",
    workGraph: {
      workNodes: run.nodes.map((node) => ({
        id: node.id,
        name: node.id,
        task: "",
        inputs: [],
        outputs: [],
        timeout: "",
        retries: "",
        managedAgentRef: node.managedAgentRef,
        executionDigest: node.executionDigest,
      })),
      edges: [],
    },
  };
}

interface StepProjection {
  id: string;
  name: string;
  /** 内核节点状态：pending、running、waiting、succeeded、failed、blocked、canceled。 */
  status: string;
  label: MessageKey;
  error?: string;
  usage?: CoworkUsage;
  model?: string;
  attempt: number;
  startedAt?: string;
  finishedAt?: string;
  durationMillis?: number;
  output?: CoworkNodeResult["output"];
  configuredModel?: string;
  managedAgentRef?: ManagedAgentReference;
  executionDigest?: string;
  attempts?: { id?: string; generation?: number; number: number; status: string; model?: string; error?: string; at?: string; atIso?: string }[];
}

export type RunProjection = Omit<RunDetail, "steps" | "usage" | "flowSteps"> & { steps: StepProjection[]; usage: CoworkUsage | null };

const STEP_LABEL: Record<string, MessageKey> = {
  pending: "agents.runs.step.pending", running: "agents.runs.step.running", waiting: "agents.runs.step.waiting", succeeded: "agents.runs.step.succeeded",
  failed: "agents.runs.step.failed", blocked: "agents.runs.step.blocked", canceled: "agents.runs.step.canceled", unknown: "agents.runs.step.unknown",
};

/** 内核节点或尝试记录的状态 → 与步骤表状态列相同的 i18n 键。 */
export function stepStatusLabel(status: string): MessageKey {
  return STEP_LABEL[status] ?? "agents.runs.step.unknown";
}
const STEP_EVENT: Record<string, MessageKey> = {
  succeeded: "agents.runs.event.stepSucceeded", failed: "agents.runs.event.stepFailed", waiting: "agents.runs.event.stepWaiting",
  blocked: "agents.runs.event.stepSkipped", canceled: "agents.runs.event.stepCanceled",
};
const FAILURE_TEXT: Record<string, MessageKey> = {
  budget_exceeded: "agents.runs.failure.budgetExceeded", run_timeout: "agents.runs.failure.timeout",
  approval_rejected: "agents.runs.failure.approvalRejected", definition_paused: "agents.runs.failure.flowPaused",
  sandbox_lost: "agents.runs.failure.sandboxLost", sandbox_start_timeout: "agents.runs.failure.sandboxStartTimeout",
  sandbox_deadline_exceeded: "agents.runs.failure.sandboxDeadline",
};
const NODE_FAILED = /^node_failed:(.+)$/;
const KNOWN_PAGE_STATUS = new Set<RunStatus>(["queued", "running", "waiting", "succeeded", "failed", "canceled"]);

/**
 * 运行详情的合同字段是字符串，投影时还不知道页面语言。
 * 系统生成的文字先记成“待翻译文字”：标记字符加 [key, values] 的 JSON；页面用 runText 翻译。
 * 结果、证据等用户内容不带标记，原样显示。
 */
const DEFERRED = "\u0000";

export function deferredText(key: MessageKey, values: MessageValues = {}): string {
  return DEFERRED + JSON.stringify([key, values]);
}

/** 翻译待翻译文字；其他文字原样返回。 */
export function runText(t: Translator, text: string): string {
  if (!text.startsWith(DEFERRED)) return text;
  try {
    const [key, values] = JSON.parse(text.slice(DEFERRED.length)) as [MessageKey, MessageValues];
    const resolved = Object.fromEntries(Object.entries(values).map(([k, v]) => [k, typeof v === "string" && v.startsWith(DEFERRED) ? runText(t, v) : v]));
    return t(key, resolved);
  } catch {
    return text.slice(DEFERRED.length);
  }
}

/** 内核 canceling 在页面上仍显示为执行中。queued 单独显示为排队，不并入执行中。 */
export function runStatus(status: string): RunStatus {
  return KNOWN_PAGE_STATUS.has(status as RunStatus) ? (status as RunStatus) : "running";
}

function resultText(node: CoworkNodeResult): string | null {
  const value = node.output?.result ?? node.output?.text;
  return node.status === "succeeded" && typeof value === "string" ? value : null;
}

/** Go 的 omitempty 不省略零值时间，"0001-" 开头的时间按未设置处理。 */
function setTime(value: string | undefined): string | null {
  return value && !value.startsWith("0001-") ? value : null;
}

function finishedAt(node: CoworkNodeResult): number {
  const at = setTime(node.finishedAt);
  return at ? Date.parse(at) : 0;
}

/** 结论：FinishedAt 最晚的成功节点的 result；时间相同时取 id 较大的节点。 */
export function conclusionText(nodes: CoworkNodeResult[]): string | null {
  let best: CoworkNodeResult | null = null;
  for (const node of nodes) {
    if (resultText(node) === null) continue;
    if (!best || finishedAt(node) > finishedAt(best) || (finishedAt(node) === finishedAt(best) && node.id > best.id)) best = node;
  }
  return best && resultText(best);
}

/** 失败或取消时给人看的说明；node_failed 用步骤名与错误，机器码作次要信息。 */
function runFailureHeadline(run: CoworkRun, steps: readonly StepProjection[]): string | null {
  const status = runStatus(run.status);
  if (status !== "failed" && status !== "canceled") return null;
  if (run.failure && FAILURE_TEXT[run.failure]) return stoppedText(run.failure, status);
  const nodeFailed = run.failure?.match(NODE_FAILED);
  if (nodeFailed && status === "failed") {
    const step = steps.find((s) => s.id === nodeFailed[1]);
    if (step) {
      if (isCleanLocalizedError(step.error)) {
        return deferredText("agents.runs.failure.stepFailed", { name: step.name, detail: step.error!.trim() });
      }
      const classified = classifySessionError(step.error);
      return classified
        ? deferredText("agents.runs.failure.stepFailed", { name: step.name, detail: deferredText(classified.headlineKey) })
        : deferredText("agents.runs.failure.stepFailedNoDetail", { name: step.name });
    }
  }
  return statusConclusion(run);
}

/** 已知失败码用说明，不把机器码写进标题。页面另显示一次原因码。未知原因仍带上内核给的原因码。 */
function stoppedText(failure: string | undefined, status: "failed" | "canceled"): string {
  const known = failure ? FAILURE_TEXT[failure] : undefined;
  if (known) return deferredText(known);
  if (status === "canceled") return failure ? deferredText("agents.runs.conclusion.canceledWithReason", { reason: failure }) : deferredText("agents.runs.conclusion.canceled");
  if (!failure) return deferredText("agents.runs.conclusion.failedUnknown");
  return deferredText("agents.runs.conclusion.failedWithReason", { reason: failure });
}

/** 页面显示的结论（待翻译文字或结果原文）。失败或取消时不展示较早成功节点的 result。 */
export function runConclusion(run: CoworkRun): string {
  const status = runStatus(run.status);
  if (status === "failed" || status === "canceled") return statusConclusion(run);
  const fromNodes = conclusionText(run.nodes);
  if (status === "succeeded") return fromNodes ?? deferredText("agents.runs.conclusion.succeeded");
  return fromNodes ?? statusConclusion(run);
}

/** 只显示记录的执行时长，不用排队和人工等待时间估算。 */
export function runActiveMillis(run: CoworkRun): number | null {
  if (run.status === "queued") return null;
  return run.activeMillis ?? null;
}

function stepDurationMillis(startedAt?: string, finishedAt?: string): number | null {
  const start = setTime(startedAt);
  const end = setTime(finishedAt);
  if (!start || !end) return null;
  return Math.max(0, Date.parse(end) - Date.parse(start));
}

/** 页面进度的已完成数等于成功步骤数。失败、取消、阻塞和未执行的步骤不算完成。 */
export function countCompletedSteps(steps: readonly { status: string }[]): number {
  return steps.filter((step) => step.status === "succeeded").length;
}

/** 没有结论文字时，按运行状态说明。 */
function statusConclusion(run: CoworkRun): string {
  const status = runStatus(run.status);
  switch (status) {
    case "queued": return deferredText("agents.runs.conclusion.queued");
    case "waiting": return deferredText("agents.runs.conclusion.waiting");
    case "failed": case "canceled": return stoppedText(run.failure, status);
    case "succeeded": return deferredText("agents.runs.conclusion.succeeded");
    default: return deferredText("agents.runs.conclusion.running");
  }
}

function hasWaitingAncestor(def: KernelDefinition, status: Map<string, string>, id: string): boolean {
  const pending = def.workGraph.edges.filter((e) => e.target === id).map((e) => e.source);
  const seen = new Set<string>();
  while (pending.length) {
    const current = pending.pop()!;
    if (status.get(current) === "waiting") return true;
    if (seen.has(current)) continue;
    seen.add(current);
    pending.push(...def.workGraph.edges.filter((e) => e.target === current).map((e) => e.source));
  }
  return false;
}

/** 按工作图拓扑顺序排列节点；并列时保持定义中的先后顺序。 */
export function orderWorkNodes(def: KernelDefinition): KernelNode[] {
  const nodes = def.workGraph.workNodes;
  const index = new Map(nodes.map((n, i) => [n.id, i]));
  const indeg = new Map(nodes.map((n) => [n.id, 0]));
  const next = new Map<string, string[]>();
  for (const { source, target } of def.workGraph.edges) {
    indeg.set(target, (indeg.get(target) ?? 0) + 1);
    (next.get(source) ?? next.set(source, []).get(source)!).push(target);
  }
  const placed = new Set<string>();
  const ordered: KernelNode[] = [];
  while (ordered.length < nodes.length) {
    const ready = nodes
      .filter((n) => !placed.has(n.id) && (indeg.get(n.id) ?? 0) === 0)
      .sort((a, b) => index.get(a.id)! - index.get(b.id)!);
    if (!ready.length) return nodes;
    const node = ready[0]!;
    placed.add(node.id);
    ordered.push(node);
    for (const target of next.get(node.id) ?? []) indeg.set(target, indeg.get(target)! - 1);
  }
  return ordered;
}

/** 每一步的状态。有 waiting 祖先的 blocked 节点显示为“等前面的审批”。 */
function projectSteps(run: CoworkRun, def: KernelDefinition): StepProjection[] {
  const results = new Map(run.nodes.map((n) => [n.id, n]));
  const status = new Map(def.workGraph.workNodes.map((n) => [n.id, results.get(n.id)?.status ?? "pending"]));
  return orderWorkNodes(def).map((node) => {
    const result = results.get(node.id);
    const value = status.get(node.id)!;
    const upstream = value === "blocked" && hasWaitingAncestor(def, status, node.id);
    const step: StepProjection = {
      id: node.id, name: node.name, status: value, attempt: result?.attempt ?? 0,
      label: upstream ? "agents.runs.step.waitingUpstream" : STEP_LABEL[value] ?? "agents.runs.step.unknown",
    };
    const managedAgentRef = result?.managedAgentRef ?? node.managedAgentRef;
    const executionDigest = result?.executionDigest ?? node.executionDigest;
    if (managedAgentRef) step.managedAgentRef = managedAgentRef;
    if (executionDigest) step.executionDigest = executionDigest;
    if (node.model) step.configuredModel = node.model;
    if (result?.error) step.error = result.error;
    if (result?.usage) step.usage = result.usage;
    if (result?.model) step.model = result.model;
    const mapped = mapStepAttempts(result?.attempts);
    if (mapped?.length) step.attempts = mapped;
    const started = setTime(result?.startedAt);
    const finished = setTime(result?.finishedAt);
    if (started) step.startedAt = started;
    if (finished) step.finishedAt = finished;
    const duration = stepDurationMillis(result?.startedAt, result?.finishedAt);
    if (duration != null) step.durationMillis = duration;
    if (result?.output) step.output = result.output;
    return step;
  });
}

function isArtifact(value: unknown): value is ArtifactRef {
  return typeof value === "object" && value !== null && typeof (value as ArtifactRef).uri === "string" && typeof (value as ArtifactRef).name === "string";
}

/** 产物取各节点输出的 files。 */
function runArtifacts(run: CoworkRun, def: KernelDefinition): RunArtifact[] {
  return run.nodes.flatMap((node) => {
    const files = node.output?.files;
    const name = def.workGraph.workNodes.find((n) => n.id === node.id)?.name ?? node.id;
    return Array.isArray(files) ? files.filter(isArtifact).map((file) => ({ stepId: node.id, stepName: name, file })) : [];
  });
}

/** 运行来源（待翻译文字）。定时和 Webhook 都是 event，按事件来源区分。 */
export function runSource(run: CoworkRun): string {
  return deferredText(runSourceKey(run));
}

function runSourceKey(run: CoworkRun): MessageKey {
  return triggerSourceLabelKey(projectRunTrigger(run));
}

const TRIGGER_LABEL: Record<RunTriggerSourceKind, MessageKey> = {
  trial: "agents.runs.source.trial",
  manual: "agents.runs.source.manual",
  schedule: "agents.runs.source.schedule",
  webhook: "agents.runs.source.webhook",
  event: "agents.runs.source.event",
  api: "agents.runs.source.api",
};

export function triggerSourceLabelKey(source: RunTriggerSource): MessageKey {
  return TRIGGER_LABEL[source.kind];
}

/** 从 api:<tokenId> 解析令牌 ID。 */
export function apiTokenIdFromSource(source: string): string | undefined {
  const prefix = "api:";
  if (!source.startsWith(prefix)) return undefined;
  const id = source.slice(prefix.length).trim();
  return id || undefined;
}

/** 运行详情触发来源卡片。 */
export function projectRunTrigger(run: CoworkRun): RunTriggerSource {
  const trigger = run.trigger;
  if (run.trial || trigger?.kind === "trial") return { kind: "trial" };
  const kind = trigger?.kind as string | undefined;
  if (kind === "api" || trigger?.source?.startsWith("api:")) {
    return { kind: "api", tokenId: apiTokenIdFromSource(trigger?.source ?? ""), eventId: trigger?.eventId || undefined };
  }
  if (kind === "manual" || (kind !== "event" && kind !== "api")) {
    return { kind: "manual", eventId: trigger?.eventId || undefined };
  }
  const source = trigger?.source ?? "";
  if (source.startsWith("flow-schedule:")) return { kind: "schedule", eventId: trigger?.eventId || undefined };
  if (source.startsWith("webhook:")) return { kind: "webhook", eventId: trigger?.eventId || undefined };
  return { kind: "event", eventId: trigger?.eventId || undefined };
}

function attemptMoment(attempt: CoworkExecutionAttempt): string | null {
  return setTime(attempt.finishedAt) ?? setTime(attempt.startedAt);
}

function mapStepAttempts(attempts: CoworkExecutionAttempt[] | undefined) {
  if (!attempts?.length) return undefined;
  return [...attempts].sort((a, b) => a.number - b.number).map((attempt) => {
    const at = attemptMoment(attempt);
    return {
      id: attempt.id, generation: attempt.generation,
      number: attempt.number,
      status: attempt.status,
      model: attempt.model,
      error: attempt.error,
      ...(at ? { at: clock(at), atIso: at } : {}),
    };
  });
}

function clock(iso: string): string {
  const d = new Date(iso);
  return [d.getHours(), d.getMinutes(), d.getSeconds()].map((n) => String(n).padStart(2, "0")).join(":");
}

const STEP_TONE: Record<string, RunEvent["tone"]> = { succeeded: "ok", failed: "error", waiting: "warn" };
const ATTEMPT_EVENT: Record<string, MessageKey> = {
  failed: "agents.runs.event.attemptFailed",
  succeeded: "agents.runs.event.attemptSucceeded",
};

type TimedEvent = { time: number; event: RunEvent };

function pushTimed(timed: TimedEvent[], iso: string, event: RunEvent) {
  timed.push({ time: Date.parse(iso), event: { ...event, at: clock(iso) } });
}

function attemptEvent(step: StepProjection, attempt: CoworkExecutionAttempt, at: string): RunEvent {
  const named = ATTEMPT_EVENT[attempt.status];
  const text = named
    ? deferredText(named, { name: step.name, number: attempt.number })
    : deferredText(STEP_EVENT[attempt.status] ?? "agents.runs.event.stepEnded", { name: step.name });
  return { at: clock(at), text, tone: STEP_TONE[attempt.status] };
}

/** 有结束或开始时间的尝试各记一条。返回是否已经记下，用来跳过被折叠的节点终态。 */
function pushAttemptEvents(timed: TimedEvent[], step: StepProjection, attempts: CoworkExecutionAttempt[] | undefined): boolean {
  const ordered = [...(attempts ?? [])].sort((a, b) => a.number - b.number);
  let count = 0;
  for (const attempt of ordered) {
    const at = attemptMoment(attempt);
    if (!at) continue;
    pushTimed(timed, at, attemptEvent(step, attempt, at));
    count += 1;
  }
  return count > 0;
}

function appendNodeEvents(timed: TimedEvent[], node: CoworkNodeResult, step: StepProjection) {
  if (pushAttemptEvents(timed, step, node.attempts)) return;
  const started = setTime(node.startedAt);
  if (started) pushTimed(timed, started, { at: clock(started), text: deferredText("agents.runs.event.stepStarted", { name: step.name }) });
  const finished = setTime(node.finishedAt);
  if (!finished) return;
  pushTimed(timed, finished, {
    at: clock(finished),
    text: deferredText(STEP_EVENT[node.status] ?? "agents.runs.event.stepEnded", { name: step.name }),
    tone: STEP_TONE[node.status],
  });
}

/** 由节点的开始、结束和每次尝试生成运行过程（待翻译文字），按时间排序。 */
function runEvents(run: CoworkRun, steps: StepProjection[]): RunEvent[] {
  const timed: TimedEvent[] = [{ time: Date.parse(run.createdAt), event: { at: clock(run.createdAt), text: deferredText("agents.runs.event.runStarted") } }];
  for (const node of run.nodes) {
    const step = steps.find((s) => s.id === node.id);
    if (!step) continue;
    appendNodeEvents(timed, node, step);
  }
  return timed.sort((a, b) => a.time - b.time).map((item) => item.event);
}

/** 冻结的环境快照。多环境 Run 取 environments；只有默认环境的存量 Run 取 environment。 */
export function runEnvironments(run: CoworkRun): RunEnvironmentSnapshot[] {
  const frozen = Object.values(run.environments ?? {});
  return (frozen.length ? frozen : run.environment ? [run.environment] : []).map((e) => ({
    environmentId: e.environmentId, revision: e.revision,
    capabilities: e.capabilities.map(({ kind, name, ref, digest }) => ({ kind, name, ref, digest })),
  }));
}

export function runModels(run: CoworkRun): RunModelSnapshot[] {
  return (run.models ?? []).map(({ ref, model, protocol, gatewayRevision, credentialRevision, credentialSource }) => ({ ref, model, protocol, gatewayRevision, credentialRevision, credentialSource }));
}

/** 内核 Run 投影为运行详情。def 是这次运行的冻结定义。 */
export function projectRun(run: CoworkRun, def: KernelDefinition): RunProjection {
  const steps = projectSteps(run, def);
  const status = runStatus(run.status);
  const conclusion = (status === "failed" || status === "canceled") ? (runFailureHeadline(run, steps) ?? runConclusion(run)) : runConclusion(run);
  return {
    notifications: run.notifications ?? [],
    memory: run.memory,
    id: run.id, flowId: run.definitionId, flowName: def.name, revision: run.revision,
    environmentId: run.environment?.environmentId ?? def.environmentId ?? "",
    source: runSource(run), trial: !!run.trial, status, conclusion,
    deliverTo: deliverTargetValue(run.deliverTo), inputs: structuredClone(run.inputs ?? {}), ...(run.state && { state: { fromRunId: run.state.fromRunId, status: run.state.status } }), effects: [],
    artifacts: runArtifacts(run, def), events: runEvents(run, steps), createdAt: displayTime(run.createdAt), createdAtIso: run.createdAt,
    steps, usage: run.usage ?? null, activeMillis: runActiveMillis(run),
    environments: runEnvironments(run), models: runModels(run), failure: run.failure, budgetUsd: def.policy?.budgetUsd ?? 0,
    delivery: run.delivery
      ? { status: run.delivery.status, attempts: run.delivery.attempts, lastError: run.delivery.lastError, updatedAt: run.delivery.updatedAt }
      : null,
    triggerSource: projectRunTrigger(run),
  };
}

/**
 * run-list 的一项投影为运行列表的一行。列表项没有节点：结论优先取服务端按 conclusionText 规则算出的 conclusion，
 * 没有时按状态说明，与 runConclusion 一致。流程名称优先使用运行冻结的名称。
 */
export function runSummary(run: CoworkRun): RunSummary {
  return {
    id: run.id, flowId: run.definitionId, flowName: run.definitionName || run.definitionId, revision: run.revision,
    source: runSource(run), trial: !!run.trial, status: runStatus(run.status), conclusion: run.conclusion ?? statusConclusion(run), createdAt: displayTime(run.createdAt),
    usage: run.usage ?? null, activeMillis: runActiveMillis(run),
  };
}

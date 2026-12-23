// FlowDefinition 与内核 Definition 的双向映射。只有纯函数，HTTP 实现调用它们。
// 类型取自生成的 cowork 类型；OpenAPI 还没有的合同字段（环境、策略、审批、file[]）在这里补充。
import { displayTime } from "./time";
import type { CoworkDefinition, CoworkEdge, CoworkField, CoworkFlowOverview, CoworkNode, CoworkTrigger } from "../../api/generated/models";
import type { EventTrigger, FieldSpec, FlowDefinition, FlowPolicy, FlowStep, FlowSummary, ManagedAgentReference, Trigger } from "./contract";
import { bindStep, parseStateSource, promptReferences, STEP_RESULT, validFlowPolicy } from "./flow-rules";
import { cronToSchedule, scheduleToCron } from "./schedule";
import { deliverTargetValue, runStatus } from "./run-projection";

/** 节点隐式的文件输出。对应合同中 worknode:<步骤 id>:files。 */
const STEP_FILES = "files";

type KernelField = Omit<CoworkField, "type"> & { type: CoworkField["type"] | "file[]" };
interface KernelApproval { when: "start"; approvers?: string[] }
export type KernelNode = Omit<CoworkNode, "inputs" | "outputs"> & { inputs: KernelField[]; outputs: KernelField[]; environmentId?: string; approval?: KernelApproval; managedAgentRef?: ManagedAgentReference; executionDigest?: string };
interface KernelPolicy { maxWaitMinutes?: number; maxConcurrentRuns?: number; timeoutMinutes?: number; budgetUsd?: number; whenBusy?: "queue" | "skip" }
export type KernelDefinition = Omit<CoworkDefinition, "workGraph"> & {
  workGraph: { workNodes: KernelNode[]; edges: CoworkEdge[] };
  environmentId?: string;
  authoringVersion?: 2;
  createdBy?: string;
  policy?: KernelPolicy;
};

/** 定义之外的事实：已发布的版本号。null 表示从未发布。 */
export interface DefinitionRow { publishedRevision: number | null }

const KERNEL_REFERENCE = /\{\{\{\s*input\.([^{}\s]+)\s*\}\}\}/g;
/** 内核单个节点的时限上限。 */
const MAX_NODE_MINUTES = 60;

/** {{text}} 改为 {{{input.text}}}；{{分诊}} 改为 {{{input.<步骤 id>_result}}}；保留或规范化已有 {{{input.*}}}。 */
function kernelPrompt(task: string, steps: FlowStep[], declared?: FieldSpec[]): string {
  const normalized = task.replace(KERNEL_REFERENCE, (raw, name: string) => {
    if (declared?.some((field) => field.name === name) || !name.endsWith(`_${STEP_RESULT}`)) return raw;
    const base = name.slice(0, -(STEP_RESULT.length + 1));
    const step = steps.find((s) => s.id === base || s.name === base);
    return step ? `{{{input.${step.id}_${STEP_RESULT}}}}` : raw;
  });
  return normalized.replace(/(?<!\{)\{\{\s*([^{}\s]+)\s*\}\}(?!\})/g, (_, name: string) => {
    const step = declared?.some((field) => field.name === name) ? undefined : steps.find((s) => s.name === name);
    return `{{{input.${step ? `${step.id}_${STEP_RESULT}` : name}}}}`;
  });
}

function consolePrompt(task: string, nodes: KernelNode[], inputs?: KernelField[]): string {
  return task.replace(KERNEL_REFERENCE, (_, name: string) => {
    const node = inputs?.some((field) => field.name === name) ? undefined : nodes.find((n) => name === `${n.id}_${STEP_RESULT}`);
    return `{{${node ? node.name : name}}}`;
  });
}

/** 状态目标参数在内核中的类型：与状态来源输出相同，并且可选。 */
function stateInputField(flow: FlowDefinition): KernelField | null {
  const binding = flow.stateBinding;
  const source = binding && parseStateSource(binding.from);
  if (!binding || !source) return null;
  const output = flow.steps.find((s) => s.id === source.stepId)?.outputs?.find((o) => o.name === source.output);
  return { name: binding.input, type: output?.type ?? "object", required: false, source: `task:${binding.input}` };
}

/** 每个 {{步骤}} 引用生成结果和文件两个输入；状态目标参数按状态来源输出的类型生成。 */
function kernelInputs(step: FlowStep, steps: FlowStep[], state: KernelField | null, versioned: boolean): KernelField[] {
  return promptReferences(step.task, steps.map((s) => s.name), steps).flatMap((ref): KernelField[] => {
    if (ref.kind === "task" && ref.name === state?.name) return [state];
    if (ref.kind === "task") {
      return [{ name: ref.name, type: "string", required: false, source: `task:${ref.name}` }];
    }
    const id = steps.find((s) => s.name === ref.step)!.id;
    return [
      { name: `${id}_${STEP_RESULT}`, type: "string", required: true, source: `worknode:${id}:${STEP_RESULT}` },
      ...(versioned ? [] : [{ name: `${id}_${STEP_FILES}`, type: "file[]" as const, required: false, source: `worknode:${id}:${STEP_FILES}` }]),
    ];
  });
}

/** 来源步骤总是声明状态目标参数，即使指令没有引用它；否则内核会因状态绑定缺少任务参数而拒绝保存。 */
function withStateInput(inputs: KernelField[], step: FlowStep, flow: FlowDefinition, state: KernelField | null): KernelField[] {
  const sourceId = flow.stateBinding && parseStateSource(flow.stateBinding.from)?.stepId;
  if (!state || step.id !== sourceId || inputs.some((i) => i.name === state.name)) return inputs;
  return [...inputs, state];
}

function nodeTimeout(policy: FlowPolicy): string {
  const minutes = policy.timeoutMinutes > 0 ? Math.min(policy.timeoutMinutes, MAX_NODE_MINUTES) : MAX_NODE_MINUTES;
  return `${minutes}m`;
}

function cloneAllowedToolsMap(allowed: Record<string, string[]> | undefined, validKeys?: Iterable<string>): Record<string, string[]> | undefined {
  if (!allowed) return undefined;
  const allowSet = validKeys ? new Set(validKeys) : null;
  const out: Record<string, string[]> = {};
  for (const [k, tools] of Object.entries(allowed)) {
    if (allowSet && !allowSet.has(k)) continue;
    if (Array.isArray(tools)) out[k] = [...tools];
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

function toNode(flow: FlowDefinition, step: FlowStep, state: KernelField | null): KernelNode {
  const mcpAllowedTools = cloneAllowedToolsMap(step.mcpAllowedTools, step.capabilities);
  const versioned = flow.authoringVersion === 2;
  const executionFields = versioned
    ? (step.managedAgentRef ? { managedAgentRef: { ...step.managedAgentRef } } : {})
    : legacyExecutionFields(step, mcpAllowedTools);
  const generatedInputs = kernelInputs(step, flow.steps, state, versioned);
  const inputFields = new Map(generatedInputs.map((input) => [input.name, input]));
  if (versioned) {
    for (const input of step.declaredInputs ?? []) inputFields.set(input.name, { ...input, required: input.required ?? false });
  }
  const node: KernelNode = {
    id: step.id,
    name: step.name,
    ...executionFields,
    task: kernelPrompt(step.task, flow.steps, versioned ? step.declaredInputs : undefined),
    inputs: withStateInput([...inputFields.values()], step, flow, state),
    outputs: (step.outputs ?? []).map((o) => ({ name: o.name, type: o.type, required: o.required ?? false })),
    timeout: step.timeout ?? nodeTimeout(flow.policy),
    retries: step.retries ?? "0",
    environment: step.environment.map((v) => ({ ...v })),
    ...(step.larkConnectionId ? { larkConnectionId: step.larkConnectionId } : {}),
  };
  if (step.environmentId && (versioned || flow.mode === "multi")) node.environmentId = step.environmentId;
  return node;
}

function legacyExecutionFields(step: FlowStep, mcpAllowedTools: Record<string, string[]> | undefined) {
  const directFields = step.agentRef
    ? { agentRef: { ...step.agentRef } }
    : {
        ...(step.model.trim() ? { model: step.model.trim() } : {}),
        ...(step.capabilities.length > 0 ? { capabilities: [...step.capabilities] } : {}),
        ...(mcpAllowedTools ? { mcpAllowedTools } : {}),
      };
  return { ...(step.runtimeOverride ? { runtimeOverride: step.runtimeOverride } : {}), ...directFields };
}

/** 事件触发写回内核：只写已选择的字段，去掉空值和重复的事件类型。 */
function eventTriggerInput(trigger: EventTrigger): NonNullable<CoworkDefinition["trigger"]> {
  const event: NonNullable<CoworkDefinition["trigger"]> = {
    kind: "event", connectorId: trigger.connectorId.trim(),
    eventTypes: [...new Set(trigger.eventTypes.map((type) => type.trim()).filter(Boolean))],
  };
  const subject = trigger.subject?.trim();
  if (subject) event.subject = subject;
  const branch = trigger.filters?.branch?.trim();
  const label = trigger.filters?.label?.trim();
  if (branch || label) event.filters = { ...(branch && { branch }), ...(label && { label }) };
  const mapping = Object.fromEntries(Object.entries(trigger.mapping ?? {}).filter(([parameter, field]) => parameter && field));
  if (Object.keys(mapping).length > 0) event.mapping = mapping;
  return event;
}

function toTrigger(trigger: Trigger): NonNullable<CoworkDefinition["trigger"]> {
  switch (trigger.kind) {
    case "schedule": return { kind: "schedule", cron: scheduleToCron(trigger), timezone: trigger.timezone };
    case "event": return eventTriggerInput(trigger);
    // 未知触发方式原样写回：回退成 manual 会在保存时把服务端的触发配置覆盖掉。
    case "unsupported": return { ...trigger.raw } as unknown as NonNullable<CoworkDefinition["trigger"]>;
    default: return { kind: trigger.kind };
  }
}

/**
 * FlowDefinition 转换为内核 Definition。revision 取草稿版本号，作为保存时的期望版本。
 * 已有描述与节点执行限制原样保留。
 */
export function toDefinition(flow: FlowDefinition): KernelDefinition {
  if (!validFlowPolicy(flow.policy)) throw new Error("Invalid run limits");
  const state = stateInputField(flow);
  const def: KernelDefinition = {
    id: flow.id, workspaceId: flow.workspaceId, name: flow.name, description: flow.description ?? "", repositories: flow.repositories,
    revision: flow.draftRevision, executionClass: "job",
    ...(flow.authoringVersion !== undefined ? { authoringVersion: flow.authoringVersion } : {}),
    activation: flow.trigger.kind === "manual" ? "manual" : "event",
    workGraph: {
      workNodes: flow.steps.map((s) => toNode(flow, s, state)),
      edges: flow.steps.flatMap((s) => s.dependsOn.map((source) => ({ source, target: s.id }))),
    },
    policy: { ...(flow.policy.maxWaitMinutes !== undefined ? { maxWaitMinutes: flow.policy.maxWaitMinutes } : {}), ...(flow.policy.maxConcurrentRuns !== undefined ? { maxConcurrentRuns: flow.policy.maxConcurrentRuns } : {}), budgetUsd: flow.policy.budgetUsd, timeoutMinutes: flow.policy.timeoutMinutes, whenBusy: flow.policy.whenBusy },
    trigger: toTrigger(flow.trigger),
    notifications: structuredClone(flow.notifications),
  };
  if (flow.environmentId) def.environmentId = flow.environmentId;
  if (flow.notifyOnProgressOnly) def.notifyOnProgressOnly = true;
  const deliverTo = deliverTargetInput(flow.deliverTo);
  if (deliverTo) def.deliverTo = deliverTo;
  if (flow.stateBinding) def.state = { ...flow.stateBinding };
  return def;
}

const USER_TARGET_PREFIX = "user:";

/** 页面去向转换为内核目标；平台私聊固定 Bot 来源和接收成员。 */
function deliverTargetInput(value: string | null): KernelDefinition["deliverTo"] {
  if (!value) return undefined;
  if (value.startsWith("platform:")) {
    const separator = value.indexOf(":", 9);
    if (separator <= 9 || separator === value.length - 1) return undefined;
    return { platformBotId: value.slice(9, separator), externalUserId: value.slice(separator + 1) };
  }
  if (value.startsWith(USER_TARGET_PREFIX)) {
    const externalUserId = value.slice(USER_TARGET_PREFIX.length);
    return externalUserId ? { externalUserId } : undefined;
  }
  return { externalChatId: value };
}

/** 内核的 event 触发器转换为页面上的事件触发。空字段保留为未设置，保存时再由页面写回。 */
function eventTriggerFromKernel(trigger: CoworkTrigger): EventTrigger {
  const event: EventTrigger = { kind: "event", connectorId: trigger.connectorId ?? "", eventTypes: [...new Set(trigger.eventTypes ?? [])] };
  if (trigger.subject) event.subject = trigger.subject;
  if (trigger.filters) event.filters = { ...trigger.filters };
  if (trigger.mapping && Object.keys(trigger.mapping).length > 0) event.mapping = { ...trigger.mapping };
  return event;
}

/** 内核触发方式转换为页面的触发方式。没有触发方式时为手动。定义和流程摘要共用。 */
function fromTrigger(trigger: CoworkDefinition["trigger"] | null): Trigger {
  const kernel: CoworkTrigger | null = trigger ?? null;
  switch ((kernel as { kind?: string } | null)?.kind) {
    case "schedule":
      // 界面不能表示的 Cron 是自定义 Cron，保留原文；时区取保存的时区，为空时是 UTC。
      return cronToSchedule(kernel!.cron ?? "", kernel!.timezone ?? "");
    case "webhook": return { kind: "webhook" };
    case "event": return eventTriggerFromKernel(kernel!);
    case "manual":
    case undefined: return { kind: "manual" };
    // 未知 kind 保留服务端的原始触发对象，保存时原样写回；不能回退成手动触发。
    default: return { kind: "unsupported", raw: { ...(kernel as unknown as Record<string, unknown>) } };
  }
}

function fromNode(def: KernelDefinition, node: KernelNode): Omit<FlowStep, "inputs"> {
  const mcpAllowedTools = !node.agentRef ? cloneAllowedToolsMap(node.mcpAllowedTools) : undefined;
  const step: Omit<FlowStep, "inputs"> = {
    id: node.id, name: node.name, ...(node.agentRef ? { agentRef: { ...node.agentRef } } : {}),
    ...(node.managedAgentRef ? { managedAgentRef: { ...node.managedAgentRef } } : {}),
    ...(node.executionDigest ? { executionDigest: node.executionDigest } : {}),
    declaredInputs: (node.inputs ?? []).map((input) => ({ ...input })),
    ...(node.larkConnectionId ? { larkConnectionId: node.larkConnectionId } : {}),
    task: consolePrompt(node.task ?? node.prompt ?? "", def.workGraph.workNodes, def.authoringVersion === 2 ? node.inputs : undefined), model: node.model ?? "", runtime: node.agentRuntime, runtimeOverride: node.runtimeOverride,
    timeout: node.timeout, retries: node.retries,
    capabilities: [...(node.capabilities ?? [])],
    ...(mcpAllowedTools ? { mcpAllowedTools } : {}),
    environment: (node.environment ?? []).map((v) => ({ ...v })),
    dependsOn: def.workGraph.edges.filter((e) => e.target === node.id).map((e) => e.source),
  };
  if (node.environmentId) step.environmentId = node.environmentId;
  if (node.outputs?.length > 0) step.outputs = node.outputs.map((o) => ({ name: o.name, type: o.type, required: o.required }));
  return step;
}

function fromPolicy(policy: KernelPolicy | undefined): FlowPolicy {
  return { ...(policy?.maxWaitMinutes !== undefined ? { maxWaitMinutes: policy.maxWaitMinutes } : {}), ...(policy?.maxConcurrentRuns !== undefined ? { maxConcurrentRuns: policy.maxConcurrentRuns } : {}), budgetUsd: policy?.budgetUsd ?? 0, timeoutMinutes: policy?.timeoutMinutes ?? 0, whenBusy: policy?.whenBusy === "skip" ? "skip" : "queue" };
}

/**
 * 内核 Definition 转换为 FlowDefinition。state 取自 paused 列和发布状态；changed 比较草稿和已发布版本号。
 * 已发布版本号默认取定义自己的 publishedRevision。
 */
export function fromDefinition(def: KernelDefinition, row: DefinitionRow = { publishedRevision: def.publishedRevision ?? null }): FlowDefinition {
  const nodes = def.workGraph.workNodes;
  const partial = nodes.map((n) => fromNode(def, n));
  const steps = partial.map((step) => ({ ...step, inputs: [] as FieldSpec[] }));
  for (const step of steps) {
    step.inputs = bindStep(step, steps, def.authoringVersion === 2);
  }
  const published = row.publishedRevision;
  return {
    ...(def.authoringVersion !== undefined ? { authoringVersion: def.authoringVersion } : {}),
    id: def.id, workspaceId: def.workspaceId, name: def.name, description: def.description, repositories: def.repositories,
    mode: nodes.length > 1 || nodes.some((n) => n.environmentId) ? "multi" : "single",
    environmentId: def.environmentId ?? "", steps, trigger: fromTrigger(def.trigger),
    notifications: structuredClone(def.notifications ?? []), deliverTo: deliverTargetValue(def.deliverTo), policy: fromPolicy(def.policy),
    ...(def.notifyOnProgressOnly && { notifyOnProgressOnly: true }),
    ...(def.state && { stateBinding: { from: def.state.from, input: def.state.input } }),
    state: published === null ? "draft" : def.paused ? "paused" : "active",
    changed: published !== null && def.revision !== published,
    draftRevision: def.revision, publishedRevision: published, createdBy: def.createdBy || undefined, updatedAt: displayTime(def.updatedAt),
  };
}

/** 流程摘要转换为列表的一行。状态和触发方式的规则与 fromDefinition 相同。 */
export function fromOverview(overview: CoworkFlowOverview & { createdBy?: string }): FlowSummary {
  const published = overview.publishedRevision;
  return {
    id: overview.id, name: overview.name, trigger: fromTrigger(overview.trigger), publishedRevision: published,
    state: published === null ? "draft" : overview.paused ? "paused" : "active",
    changed: published !== null && overview.draftRevision !== published,
    createdBy: overview.createdBy || undefined,
    updatedAt: displayTime(overview.updatedAt),
    lastRun: overview.lastRun ? { id: overview.lastRun.id, status: runStatus(overview.lastRun.status) } : null,
    statistics: overview.statistics,
  };
}

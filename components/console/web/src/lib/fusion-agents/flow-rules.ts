import { translate, type MessageKey, type Translator } from "../i18n";
import { cronIssue, scheduleToCron } from "./schedule";
import { githubRepositoryName } from "./event-rules";
import type { Capability, EventTrigger, FieldSpec, FlowDefinition, FlowIssue, FlowStep, RunEnvironment, ScheduleFrequency, ScheduleTrigger, Trigger } from "./contract";

const IDENTIFIER = /^[A-Za-z_][A-Za-z0-9_-]{0,99}$/;
/** 每一步固定的结果输出。对应合同中 worknode:<步骤 id>:result。 */
export const STEP_RESULT = "result";
/** event 触发器的上限，与 contracts/automation/v1 的 ValidateTrigger 一致。 */
export const MAX_EVENT_TYPES = 64;
export const MAX_EVENT_SUBJECT_LENGTH = 200;

export type CapabilityState = "ready" | "unconfigured";

/** 流程只能运行于所属工作区的环境；平台目录的可读权限不代表运行权限。 */
export function flowEnvironments(environments: RunEnvironment[], workspaceId: string): RunEnvironment[] {
  return environments.filter((environment) => !!workspaceId && environment.workspaceId === workspaceId && environment.scope !== "platform");
}

/** 没有传入翻译函数时按中文显示。页面应传入 useI18n 的 t，随语言切换。 */
const chinese: Translator = (key, values) => translate("zh-CN", key, values);

/** 资产模板在这个环境中缺少的变量：环境变量（platform）与资产配置（artifact）。 */
export function templateGaps(capability: Capability | undefined, env: Pick<RunEnvironment, "values" | "assetValues">) {
  const template = capability?.template;
  if (!capability || !template) return { platform: [], own: [] };
  return {
    platform: template.platformKeys.filter((k) => !env.values.some((v) => v.key === k)),
    own: template.ownKeys.filter((k) => !env.assetValues.some((v) => v.capabilityId === capability.id && v.key === k)),
  };
}

/** 老环境未维护清单时保留兼容；显式空清单不允许任何额外能力。 */
export function capabilityAvailable(env: RunEnvironment, ref: string, _catalog: Capability[] = []): boolean {
  const kind = ref.split("/")[0];
  if (kind !== "mcp" && kind !== "skill") return true;
  if (!env.capabilitiesConfigured && !env.availableCapabilities?.length) return true;
  return !!env.availableCapabilities?.some((capability) => capability.ref === ref);
}

/** 应用市场资产需要环境提供模板变量；CLI 随运行镜像提供，不依赖环境。 */
export function capabilityState(env: RunEnvironment, capabilityId: string, catalog: Capability[]): CapabilityState {
  if (!capabilityAvailable(env, capabilityId, catalog)) return "unconfigured";
  const gaps = templateGaps(catalog.find((c) => c.id === capabilityId), env);
  return gaps.platform.length || gaps.own.length ? "unconfigured" : "ready";
}

function capabilityAssetPrefix(ref: string): string {
  const at = ref.indexOf("@");
  return at > 0 ? ref.slice(0, at + 1) : "";
}

/** 能力在环境中不可用时，区分「尚未加入」与「已绑定同资产的旧版本（待同步）」。 */
export function capabilityGapMessage(env: RunEnvironment, ref: string, name: string, t: Translator): string {
  const prefix = capabilityAssetPrefix(ref);
  const hasOlderVersion = prefix !== "" && Boolean(env.availableCapabilities?.some((cap) => cap.ref !== ref && cap.ref.startsWith(prefix)));
  return t(hasOlderVersion ? "environment.bindings.capabilityVersionOutdated" : "environment.bindings.capabilityMissing", { environment: env.name, name });
}

/** 环境缺少的环境变量与资产配置。 */
export function environmentGaps(step: FlowStep, env: RunEnvironment, catalog: Capability[], t: Translator): string[] {
  const assets = step.capabilities.flatMap((id) => {
    const capability = catalog.find((c) => c.id === id);
    const gaps = templateGaps(capability, env);
    return [
      ...gaps.platform.map((key) => t("agents.flows.gapPlatform", { environment: env.name, key, tool: capability!.name })),
      ...gaps.own.map((key) => t("agents.flows.gapOwn", { environment: env.name, key, tool: capability!.name })),
    ];
  });
  const values = step.environment.flatMap(({ valueFromEnvironment }) => valueFromEnvironment && !env.values.some((value) => value.key === valueFromEnvironment)
    ? [t("agents.flows.gapValue", { environment: env.name, key: valueFromEnvironment })]
    : []);
  const unavailable = step.capabilities
    .filter((ref) => !capabilityAvailable(env, ref, catalog))
    .map((ref) => capabilityGapMessage(env, ref, catalog.find((capability) => capability.id === ref)?.name ?? ref, t));
  return [...unavailable, ...assets, ...values];
}

/** 环境对一组步骤缺少的项，去重。用于在选择环境前提示。 */
export function environmentMissing(steps: FlowStep[], env: RunEnvironment, catalog: Capability[]): string[] {
  const items = steps.flatMap((s) => [
    ...s.capabilities.flatMap((id) => {
      const capability = catalog.find((c) => c.id === id);
      const gaps = templateGaps(capability, env);
      return [...gaps.platform, ...gaps.own.map((k) => `${capability!.name}.${k}`)];
    }),
    ...s.environment.flatMap(({ valueFromEnvironment }) => valueFromEnvironment && !env.values.some((value) => value.key === valueFromEnvironment) ? [valueFromEnvironment] : []),
  ]);
  const unavailable = steps.flatMap((step) =>
    step.capabilities
      .filter((ref) => !capabilityAvailable(env, ref, catalog))
      .map((ref) => catalog.find((capability) => capability.id === ref)?.name ?? ref),
  );
  return [...new Set([...items, ...unavailable])];
}

/** 环境下拉的选项：名称是主文字，缺少的项写在下面一行。 */
export function environmentOption(id: string, name: string, missing: string[], t: Translator): { value: string; label: string; description?: string } {
  if (!missing.length) return { value: id, label: name };
  const items = missing.slice(0, 2).join(t("agents.flows.listSeparator"));
  const description = missing.length <= 2
    ? t("agents.flows.environmentMissing", { items })
    : t("agents.flows.environmentMissingMore", { items, total: missing.length });
  return { value: id, label: name, description };
}

export type PromptReference = { kind: "task"; name: string } | { kind: "step"; step: string };

/** {{text}} 是运行时输入；{{分诊}} 或 {{{input.<id>_result}}} 是步骤的结果。名称与步骤相同时按步骤处理。 */
export function promptReferences(task: string, stepNames: string[], steps?: Pick<FlowStep, "id" | "name">[]): PromptReference[] {
  const seen = new Set<string>();
  const refs: PromptReference[] = [];
  const pattern = /\{\{\{\s*input\.([^{}\s]+)\s*\}\}\}|\{\{\s*([^{}\s]+)\s*\}\}/g;
  for (const match of task.matchAll(pattern)) {
    const triple = match[1];
    const raw = match[2];
    let resolved: PromptReference;
    if (triple) {
      const base = triple.endsWith(`_${STEP_RESULT}`) ? triple.slice(0, -(STEP_RESULT.length + 1)) : triple;
      const matched = steps?.find((s) => s.id === base || s.name === base);
      if (matched) resolved = { kind: "step", step: matched.name };
      else if (stepNames.includes(base)) resolved = { kind: "step", step: base };
      else resolved = { kind: "task", name: triple.endsWith(`_${STEP_RESULT}`) ? base : triple };
    } else {
      const name = raw!;
      resolved = stepNames.includes(name) ? { kind: "step", step: name } : { kind: "task", name };
    }
    const key = resolved.kind === "step" ? `step:${resolved.step}` : `task:${resolved.name}`;
    if (seen.has(key)) continue;
    seen.add(key);
    refs.push(resolved);
  }
  return refs;
}

/** 按指令生成输入字段与来源。引用步骤时取它的结果。 */
export function bindStep(step: FlowStep, steps: FlowStep[], preserveDeclared = true): FieldSpec[] {
  const inputs: FieldSpec[] = [];
  for (const ref of promptReferences(step.task, steps.map((s) => s.name), steps)) {
    if (ref.kind === "task") {
      inputs.push({ name: ref.name, type: "string", required: false, source: `task:${ref.name}` });
      continue;
    }
    const source = steps.find((s) => s.name === ref.step)!;
    inputs.push({ name: source.id, type: "string", required: true, source: `worknode:${source.id}:${STEP_RESULT}` });
  }
  if (!preserveDeclared || !step.declaredInputs?.length) return inputs;
  const byName = new Map(inputs.map((input) => [input.name, input]));
  for (const input of step.declaredInputs) byName.set(input.name, input);
  return [...byName.values()];
}

export function bindSteps(steps: FlowStep[], preserveDeclared = true): FlowStep[] {
  return steps.map((step) => ({ ...step, inputs: bindStep(step, steps, preserveDeclared) }));
}

/** 改名时同步改写其他步骤指令中的引用。 */
export function renameStep(steps: FlowStep[], id: string, name: string): FlowStep[] {
  const old = steps.find((s) => s.id === id)?.name;
  if (!old || old === name) return steps;
  const pattern = new RegExp(`\\{\\{(\\s*)${old.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}(\\s*)\\}\\}`, "g");
  return steps.map((s) => (s.id === id ? { ...s, name } : { ...s, task: name.trim() ? s.task.replace(pattern, `{{$1${name}$2}}`) : s.task }));
}

/** from 是否在 to 的上游（直接或间接）。 */
export function isUpstream(steps: FlowStep[], from: string, to: string): boolean {
  const pending = [...(steps.find((s) => s.id === to)?.dependsOn ?? [])];
  const seen = new Set<string>();
  while (pending.length) {
    const id = pending.pop()!;
    if (id === from) return true;
    if (seen.has(id)) continue;
    seen.add(id);
    pending.push(...(steps.find((s) => s.id === id)?.dependsOn ?? []));
  }
  return false;
}

/** 可以被 stepId 引用的步骤：不是自己，也不是自己的下游（否则成环）。 */
export function referenceCandidates(steps: FlowStep[], stepId: string): FlowStep[] {
  return steps.filter((s) => s.id !== stepId && !isUpstream(steps, stepId, s.id));
}

function referenceIssue(ref: PromptReference, step: FlowStep, steps: FlowStep[], t: Translator): string | null {
  if (ref.kind === "task") return IDENTIFIER.test(ref.name) ? null : t("agents.flows.issueBadReference", { name: ref.name });
  const source = steps.find((s) => s.name === ref.step)!;
  return isUpstream(steps, source.id, step.id) ? null : t("agents.flows.issueNotUpstream", { step: ref.step });
}

/** 步骤运行的环境：多 Agent 中步骤可以指定，其余情况使用编排的默认环境。 */
export function stepEnvironmentId(flow: Pick<FlowDefinition, "environmentId" | "mode">, step: FlowStep): string {
  return (flow.mode === "multi" && step.environmentId) || flow.environmentId;
}

/** 输入来自其他环境的上游步骤。数据会跨过环境边界，需要让用户看见。 */
export function crossEnvironmentSources(flow: FlowDefinition, step: FlowStep): FlowStep[] {
  const own = stepEnvironmentId(flow, step);
  return step.dependsOn
    .map((id) => flow.steps.find((s) => s.id === id))
    .filter((s): s is FlowStep => !!s && stepEnvironmentId(flow, s) !== own);
}

function stepIssues(flow: FlowDefinition, step: FlowStep, envs: RunEnvironment[], catalog: Capability[], t: Translator): FlowIssue[] {
  const named = (message: string) => (flow.mode === "multi" ? t("agents.flows.issueInStep", { step: step.name, message }) : message);
  const env = envs.find((e) => e.id === stepEnvironmentId(flow, step));
  const messages = [
    ...(step.task.trim() ? [] : [t("agents.flows.issuePrompt")]),
    ...(flow.authoringVersion === 2 && !step.managedAgentRef ? [t("automation.managedAgent.required")] : []),
    ...promptReferences(step.task, flow.steps.map((s) => s.name), flow.steps).map((ref) => referenceIssue(ref, step, flow.steps, t)).filter((m): m is string => !!m),
    ...(env ? environmentGaps(step, env, catalog, t) : stepEnvironmentId(flow, step) || flow.authoringVersion !== 2 ? [t("agents.flows.issueEnvironmentDeleted")] : []),
  ];
  return messages.map((message) => ({ stepId: step.id, message: named(message) }));
}

/** 状态来源 worknode:<步骤 id>:<输出> 拆成步骤 id 和输出名；格式不对时返回 null。 */
export function parseStateSource(from: string): { stepId: string; output: string } | null {
  const [kind, stepId, output, ...rest] = from.split(":");
  return kind === "worknode" && stepId && output && rest.length === 0 ? { stepId, output } : null;
}

/** 状态绑定在保存时会被服务端拒绝的情形：来源步骤或输出不存在，或没有步骤引用目标参数。 */
function stateIssue(flow: FlowDefinition, t: Translator): FlowIssue | null {
  const binding = flow.stateBinding;
  if (!binding) return null;
  const source = parseStateSource(binding.from);
  const output = source && flow.steps.find((s) => s.id === source.stepId)?.outputs?.some((o) => o.name === source.output);
  const referenced = flow.steps.some((s) => bindStep(s, flow.steps).some((input) => input.source === `task:${binding.input}`));
  return output && referenced ? null : { message: t("agents.flows.issueState", { from: binding.from, input: binding.input }) };
}

/**
 * event 触发器的完整配置检查：Connector 必填、事件类型非空且不重复、不超过上限，
 * subject 不超长，映射的键都属于流程参数。
 */
function eventTriggerIssues(trigger: EventTrigger, flow: FlowDefinition, t: Translator): FlowIssue[] {
  const issues: FlowIssue[] = [];
  if (!trigger.connectorId.trim()) issues.push({ message: t("agents.flows.issueEventConnector") });
  const eventTypes = trigger.eventTypes.map((type) => type.trim()).filter(Boolean);
  if (eventTypes.length === 0) issues.push({ message: t("agents.flows.issueEventTypes") });
  if (new Set(eventTypes).size !== eventTypes.length) issues.push({ message: t("agents.flows.issueEventTypesDuplicate") });
  if (eventTypes.length > MAX_EVENT_TYPES) issues.push({ message: t("agents.flows.issueEventTypesMax", { max: MAX_EVENT_TYPES }) });
  if ((trigger.subject ?? "").trim().length > MAX_EVENT_SUBJECT_LENGTH) issues.push({ message: t("agents.flows.issueEventSubject", { max: MAX_EVENT_SUBJECT_LENGTH }) });
  if (eventTypes.some(type => type.startsWith("github.")) && (!trigger.subject?.trim() || !(flow.repositories ?? []).some(repository => repository.connectorId === trigger.connectorId && githubRepositoryName(repository.url)?.toLowerCase() === trigger.subject?.trim().toLowerCase()))) issues.push({ message: t("agents.flows.eventRepositoryUnbound") });
  const parameters = new Set(flowInputs(flow).map((field) => field.name));
  const invalid = Object.keys(trigger.mapping ?? {}).filter((name) => !parameters.has(name));
  if (invalid.length > 0) issues.push({ message: t("agents.flows.issueEventMapping", { names: invalid.join(t("agents.flows.listSeparator")) }) });
  return issues;
}

/** 保存前的完整配置检查。只返回问题，没有问题返回空数组。 */
export function flowIssues(flow: FlowDefinition, envs: RunEnvironment[], catalog: Capability[], t: Translator = chinese): FlowIssue[] {
  const issues: FlowIssue[] = [];
  if (!validFlowPolicy(flow.policy)) issues.push({ message: t("agents.flows.invalidLimits") });
  if (!flow.name.trim()) issues.push({ message: t("agents.flows.issueName") });
  const names = flow.steps.map((s) => s.name.trim());
  for (const name of new Set(names.filter((n, i) => names.indexOf(n) !== i))) issues.push({ message: t("agents.flows.issueDuplicateStep", { name }) });
  for (const step of flow.steps) issues.push(...stepIssues(flow, step, envs, catalog, t));
  if (flow.trigger.kind === "schedule" && cronIssue(scheduleToCron(flow.trigger))) issues.push({ message: t("agents.flows.issueCron") });
  if (flow.trigger.kind === "event") issues.push(...eventTriggerIssues(flow.trigger, flow, t));
  const state = stateIssue(flow, t);
  if (state) issues.push(state);
  return issues;
}

/** 编排的运行时输入 = 所有步骤中来源为 task: 的字段，按名称去重。与合同 ParameterFields 一致，但不含跨运行状态的目标参数：它由平台填入，调用方传入会被拒绝。 */
export function flowInputs(flow: FlowDefinition): FieldSpec[] {
  const fields = new Map<string, FieldSpec>();
  for (const step of flow.steps) {
    for (const field of bindStep(step, flow.steps, flow.authoringVersion === 2)) {
      const name = field.source === undefined ? field.name : field.source.startsWith("task:") ? field.source.slice(5) : "";
      if (!name || name === flow.stateBinding?.input) continue;
      fields.set(name, { ...field, name, source: `task:${name}` });
    }
  }
  return [...fields.values()];
}

export function formatBytes(size: number): string {
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  return `${(size / 1024 / 1024).toFixed(1)} MB`;
}

/** 定时频率的翻译键。编辑页的频率选项使用它。 */
export const FREQUENCY_LABEL_KEY: Record<ScheduleFrequency, MessageKey> = {
  minute: "agents.flows.frequencyMinute", hourly: "agents.flows.frequencyHourly", daily: "agents.flows.frequencyDaily",
  weekdays: "agents.flows.frequencyWeekdays", weekly: "agents.flows.frequencyWeekly", custom: "agents.flows.frequencyCustom",
};

/** 星期的短名称，0 是星期日。 */
export const WEEKDAY_LABEL_KEY: readonly MessageKey[] = [
  "agents.flows.weekday0", "agents.flows.weekday1", "agents.flows.weekday2", "agents.flows.weekday3",
  "agents.flows.weekday4", "agents.flows.weekday5", "agents.flows.weekday6",
];

/** 星期按周一到周日的顺序排列。 */
export const WEEK_ORDER = [1, 2, 3, 4, 5, 6, 0];

function scheduleText(trigger: ScheduleTrigger, t: Translator): string {
  switch (trigger.frequency) {
    case "minute": return t(FREQUENCY_LABEL_KEY.minute);
    case "hourly": return trigger.minute === 0 ? t(FREQUENCY_LABEL_KEY.hourly) : t("agents.flows.summaryHourly", { minute: String(trigger.minute).padStart(2, "0") });
    case "daily": return t("agents.flows.summaryDaily", { time: trigger.time });
    case "weekdays": return t("agents.flows.summaryWeekdays", { time: trigger.time });
    case "weekly": {
      const days = WEEK_ORDER.filter((d) => trigger.days.includes(d)).map((d) => t(WEEKDAY_LABEL_KEY[d])).join(t("agents.flows.listSeparator"));
      return t("agents.flows.summaryWeekly", { days, time: trigger.time });
    }
    default: return t("agents.flows.summaryCustom", { cron: trigger.cron.trim() || "—" });
  }
}

/** 定时的文字。时区只影响按时刻触发的频率，每分钟和每小时不写时区。 */
function scheduleLabel(trigger: ScheduleTrigger, t: Translator = chinese): string {
  const text = scheduleText(trigger, t);
  if (trigger.frequency === "minute" || trigger.frequency === "hourly") return text;
  return t("agents.flows.summaryInZone", { schedule: text, timezone: trigger.timezone });
}

/** 列表中启动方式的文字。 */
export function triggerLabel(trigger: Trigger, t: Translator = chinese): string {
  switch (trigger.kind) {
    case "schedule": return scheduleLabel(trigger, t);
    case "webhook": return t("agents.term.webhook");
    case "event": return t("agents.flows.triggerEvent");
    // 当前版本不认识服务端的触发方式时显示原始 kind，提示用户升级 Console。
    case "unsupported": return t("agents.flows.triggerUnsupported", { kind: typeof trigger.raw.kind === "string" ? trigger.raw.kind : "" });
    default: return t("agents.term.manual");
  }
}

/** 连线规则：不能连自己、不能重复、不能成环。返回错误文案的翻译键，合法时返回 null。 */
export function dependencyError(steps: FlowStep[], source: string, target: string): MessageKey | null {
  if (source === target) return "agents.flows.linkSelf";
  const step = steps.find((s) => s.id === target);
  if (step?.dependsOn.includes(source)) return "agents.flows.linkExists";
  const pending = [source];
  const visited = new Set<string>();
  while (pending.length) {
    const current = pending.pop()!;
    if (current === target) return "agents.flows.linkCycle";
    if (visited.has(current)) continue;
    visited.add(current);
    pending.push(...(steps.find((s) => s.id === current)?.dependsOn ?? []));
  }
  return null;
}

const RUN_CREATE_PATH = "/api/v1/agent-flows/run-create";

/** API 调用示例：不带 revision，运行使用最新保存的有效配置。令牌在 $SKYMYTHOS_FLOW_TOKEN 中。 */
export function apiRunCommand(flow: FlowDefinition, inputs: Record<string, unknown>): string {
  const body = JSON.stringify({ workspaceId: flow.workspaceId, definitionId: flow.id, inputs });
  return [
    `curl -X POST "$SKYMYTHOS_URL${RUN_CREATE_PATH}" \\`,
    `  -H "Authorization: Bearer $SKYMYTHOS_FLOW_TOKEN" \\`,
    `  -H "Idempotency-Key: $(uuidgen)" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d '${body}'`,
  ].join("\n");
}

/** 新节点可先保留未完成输入。 */
export function newStep(id: string, name: string, patch: Partial<FlowStep> = {}): FlowStep {
  return { id, name, task: "", model: "", inputs: [], capabilities: [], environment: [], dependsOn: [], ...patch };
}

export function asVersionedDraft(flow: FlowDefinition): FlowDefinition {
  if (flow.authoringVersion === 2) return flow;
  return {
    ...flow,
    authoringVersion: 2,
    steps: flow.steps.map((step) => newStep(step.id, step.name, {
      task: step.task,
      dependsOn: step.dependsOn,
      declaredInputs: step.declaredInputs,
      inputs: step.inputs,
      outputs: step.outputs,
      environment: step.environment,
      environmentId: step.environmentId,
      larkConnectionId: step.larkConnectionId,
      timeout: step.timeout,
      retries: step.retries,
      position: step.position,
    })),
  };
}

const DELIVER_TARGET_MESSAGES: Record<string, MessageKey> = {
  deliver_target_invalid: "agents.flows.deliverInvalid",
  deliver_target_unavailable: "agents.flows.deliverUnavailable",
};

/** 服务端检查的结果去向问题。文本中有 deliver_target_* 代码时返回这一行的问题，否则返回 null。 */
export function deliverTargetIssue(text: string, t: Translator = chinese): FlowIssue | null {
  const code = /deliver_target_(invalid|unavailable)/.exec(text)?.[0];
  return code ? { field: "deliverTo", message: t(DELIVER_TARGET_MESSAGES[code]) } : null;
}

/**
 * Webhook 调用示例。url 是服务端返回的地址；部署没有公网地址时它是路径，前面加 $SKYMYTHOS_URL。
 * 还不知道地址时（未发布）用 $SKYMYTHOS_WEBHOOK_URL 占位。
 */
export function webhookCommand(flow: FlowDefinition, url?: string): string {
  const data = Object.fromEntries(flowInputs(flow).map((f) => [f.name, ""]));
  const target = !url ? "$SKYMYTHOS_WEBHOOK_URL" : url.startsWith("/") ? `$SKYMYTHOS_URL${url}` : url;
  const body = JSON.stringify({ id: "evt-1001", occurredAt: "2026-10-06T09:00:00Z", data });
  return [
    `BODY='${body}'`,
    "TS=$(date +%s)",
    `SIG=$(printf '%s.%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$SKYMYTHOS_HOOK_SECRET" -hex | sed 's/^.* //')`,
    `curl -X POST "${target}" \\`,
    `  -H "X-Cowork-Timestamp: $TS" \\`,
    `  -H "X-Cowork-Signature: $SIG" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d "$BODY"`,
  ].join("\n");
}

/** 空输入和非有限数不能在 JSON 编码时变成不限额。 */
export function validFlowPolicy(policy: FlowDefinition["policy"]): boolean {
  return Number.isFinite(policy.budgetUsd) && policy.budgetUsd >= 0 && policy.budgetUsd <= 10000
    && Number.isInteger(policy.timeoutMinutes) && policy.timeoutMinutes >= 0 && policy.timeoutMinutes <= 1440
    && Number.isInteger(policy.maxConcurrentRuns ?? 0) && (policy.maxConcurrentRuns ?? 0) >= 0 && (policy.maxConcurrentRuns ?? 0) <= 1000;
}

import {mockEnvironmentVariables,mockTypedEnvironmentValues} from "./mock-environment-variables";
import { HUB_AGENT } from "./hub-fixture";
import type { NotificationConnectionOption, CoworkEventDelivery } from "../../../api/generated/models";
// 内存实现：用示例数据驱动预览和页面测试。只在设置 VITE_FUSION_AGENTS_MOCK=1 时进入构建。
import { translate } from "../../i18n";
import type { AgentReference, ManagedAgentReference, HubAgent, DeliveryTarget, EnvironmentInput, FlowCommand, FlowDefinition, FlowIssue, FlowStep, FlowSummary, FlowTriggerInfo, FusionAgentsApi, RunDetail, RunEnvironment, RunEvent, RunStepSummary, RunSummary, TrialScope, WaitDecision, WaitItem } from "../contract";
import { environmentIssues } from "../environment-rules";
import { FusionApiError } from "../http-api";
import { AgentsError } from "../http-environments";
import { CANCEL_KEYS, ENVIRONMENT_KEYS, FLOW_KEYS, FLOW_STALE_KEYS, PUBLISH_KEYS, RUN_KEYS, RUN_STALE_KEYS, WAIT_KEYS, type DataChange } from "../query-keys";
import { asVersionedDraft, deliverTargetIssue, flowIssues, newStep, stepEnvironmentId } from "../flow-rules";
import { allowedCommands, COMMAND_LABEL, nextState } from "../flow-state";
import { mockScheduleRuns } from "./mock-schedule";
import { SEED_CAPABILITIES, SEED_CONNECTOR_EVENT_CATALOG, SEED_ENVIRONMENTS, SEED_EVENT_CONNECTORS, SEED_IM_GROUPS, SEED_FLOWS, SEED_MARKET_ONLY, SEED_MEMBERS, SEED_RUNS, SEED_WAITS } from "./mock-seed";

const clone = <T,>(value: T): T => structuredClone(value);
/** 示例运行自己推进时，像轮询一样刷新运行、待办和编排的最近运行。 */
const PROGRESS: DataChange = { keys: ["runs", "run", "waits", "flows"] };

function clock() {
  const d = new Date();
  return [d.getHours(), d.getMinutes(), d.getSeconds()].map((n) => String(n).padStart(2, "0")).join(":");
}

/** 找不到数据时与服务端一样带 404，页面据此显示“不存在”。 */
export class MockNotFoundError extends Error {
  readonly status = 404;
  constructor(message: string) {
    super(message);
    this.name = "MockNotFoundError";
  }
}

export interface MockOptions {
  /** 运行推进的间隔，测试中设为 0。 */
  stepMs?: number;
  /** 为 true 时模拟步骤执行明细（供原位试运行调试使用）。 */
  populateSteps?: boolean;
}

export class MockFusionAgentsApi implements FusionAgentsApi {
  readonly sample = true;
  private flows = clone(SEED_FLOWS);
  private published = new Map<string, FlowDefinition>(this.flows.flatMap((flow) => flow.publishedRevision === null ? [] : [[`${flow.id}:${flow.publishedRevision}`, { ...clone(flow), draftRevision: flow.publishedRevision, changed: false }] as const]));
  private envs = clone(SEED_ENVIRONMENTS).map(mockEnvironmentVariables);
  private runs = clone(SEED_RUNS);
  private waits = clone(SEED_WAITS);
  private listeners = new Set<(change?: DataChange) => void>();
  private idempotency = new Map<string, string>();
  private scopedRuns = new Set<string>();
  private seq = 1;
  private readonly stepMs: number;
  private readonly populateSteps: boolean;

  constructor(options: MockOptions = {}) {
    this.stepMs = options.stepMs ?? 1500;
    this.populateSteps = options.populateSteps ?? false;
  }

  async listEnvironments(): Promise<RunEnvironment[]> {
    return this.envs.map((e) => ({
      ...clone(e),
      usedBy: this.flows.flatMap((f) => {
        const steps = f.steps.filter((s) => stepEnvironmentId(f, s) === e.id);
        if (!steps.length && f.environmentId !== e.id) return [];
        return [{
          flowId: f.id,
          flowName: f.name || "未命名编排",
          valueKeys: [...new Set(steps.flatMap((s) => s.environment.flatMap((v) => v.valueFromEnvironment ? [v.valueFromEnvironment] : [])))],
          capabilities: [...new Set(steps.flatMap((s) => s.capabilities))],
        }];
      }),
    }));
  }
  async listCapabilities(refs: string[]) {
    return clone([...SEED_CAPABILITIES, ...SEED_MARKET_ONLY].filter((c) => refs.includes(c.id)));
  }
  async listGroups() { return clone(SEED_IM_GROUPS); }
  async listDeliveryTargets(): Promise<DeliveryTarget[]> {
    return [
      ...SEED_IM_GROUPS.map((group) => ({ kind: "group" as const, label: group.name, value: group.chatId })),
      { kind: "direct" as const, label: "我和机器人的私聊", value: "oc_me" },
      { kind: "user" as const, label: "林舟", value: "user:ou_lin" },
    ];
  }
  /** 示例成员用名称作为 id。 */
  async listMembers() { return SEED_MEMBERS.map((name) => ({ id: name, name })); }
  /** 示例里已有两个启用的 GitHub Connector。 */
  async listEventConnectors() { return clone(SEED_EVENT_CONNECTORS); }
  /** 静态目录：示例只保留每个 family 的少量事件类型。 */
  async getConnectorEventCatalog() { return clone(SEED_CONNECTOR_EVENT_CATALOG); }

  /** 值只写入，不保存在示例数据中，也不返回。 */
  async createEnvironment(input: EnvironmentInput) {
    this.checkEnvironment(input, null);
    const env: RunEnvironment = { id: `env-${Date.now().toString(36)}${this.seq++}`, workspaceId: "core-platform", scope: "workspace", name: input.name.trim(), description: input.description.trim(), revision: 1, ...mockTypedEnvironmentValues(input),values: input.values.map((v) => ({ key: v.key, updatedAt: "刚刚" })), assetValues: input.assetValues.map((v) => ({ capabilityId: v.capabilityId, key: v.key, updatedAt: "刚刚" })), usedBy: [] };
    Object.assign(env,mockTypedEnvironmentValues(input));
    this.envs.push(env);
    this.emit({ keys: ENVIRONMENT_KEYS });
    return clone(env);
  }

  async saveEnvironment(id: string, input: EnvironmentInput) {
    const current = this.env(id);
    this.checkEnvironment(input, current);
    const values = input.values.map((v) => ({ key: v.key, updatedAt: v.value ? "刚刚" : current.values.find((x) => x.key === v.key)?.updatedAt ?? "刚刚" }));
    const assetValues = input.assetValues.map((v) => ({ capabilityId: v.capabilityId, key: v.key, updatedAt: v.value ? "刚刚" : current.assetValues.find((x) => x.capabilityId === v.capabilityId && x.key === v.key)?.updatedAt ?? "刚刚" }));
    Object.assign(current, { name: input.name.trim(), description: input.description.trim(), values, assetValues,...mockTypedEnvironmentValues(input,current), revision: current.revision + 1 });
    this.emit({ keys: ENVIRONMENT_KEYS });
    return clone(current);
  }

  async deleteEnvironment(id: string) {
    this.env(id);
    const users = this.flows.filter((f) => f.environmentId === id || f.steps.some((s) => stepEnvironmentId(f, s) === id));
    if (users.length) throw new Error(`${users.length} 个编排在用这个环境`);
    this.envs = this.envs.filter((e) => e.id !== id);
    this.emit({ keys: ENVIRONMENT_KEYS });
  }

  /** 与服务端的流程摘要一致：没有定义正文，只带触发方式；最近一次运行不算试运行。 */
  async listFlows(): Promise<FlowSummary[]> {
    return this.flows.map((f) => {
      const runs = this.runs.filter((r) => r.flowId === f.id && !r.trial);
      const last = runs[0];
      const statistics = { totalRuns: runs.length, completedRuns: runs.filter((r) => ["succeeded", "failed", "canceled"].includes(r.status)).length, succeededRuns: runs.filter((r) => r.status === "succeeded").length, costMicros: runs.reduce((sum, r) => sum + (r.usage?.costMicros ?? 0), 0), costKnown: runs.every((r) => r.usage?.costKnown) };
      return { id: f.id, name: f.name, trigger: f.trigger, publishedRevision: f.publishedRevision, state: f.state, changed: f.changed, updatedAt: f.updatedAt, lastRun: last ? { id: last.id, status: last.status } : null, statistics };
    });
  }

  async getFlow(id: string, revision?: number) {
    return revision === undefined ? clone(this.flow(id)) : this.publishedFlow(id, revision);
  }

  async getConversionPreview(id: string, sourceRevision?: number) {
    const current = this.flow(id);
    const source = sourceRevision ? this.publishedFlow(id, sourceRevision) : clone(current);
    const sourceDigest = `preview:${id}:${source.draftRevision}`;
    return {
      sourceRevision: source.draftRevision,
      sourceDigest,
      source,
      candidate: { ...asVersionedDraft(source), conversionSourceDigest: sourceDigest },
      activationBlockedReason: source.trigger.kind === "manual" ? undefined : "cowork.managed_agent_conversion_requires_route_cutover",
    };
  }

  async restoreFlowRevision(id: string, revision: number, expectedRevision: number, _idempotencyKey: string) {
    const current = this.flow(id);
    if (current.draftRevision !== expectedRevision) throw new MockNotFoundError("revision");
    return this.saveFlow({ ...this.publishedFlow(id, revision), draftRevision: expectedRevision });
  }

  async restoreFlowDraft(flow: FlowDefinition, revision: number, _idempotencyKey: string) {
    return this.saveFlow({ ...this.publishedFlow(flow.id, revision), draftRevision: flow.draftRevision }, { draftOnly: true });
  }

  private publishedFlow(id: string, revision: number) {
    const flow = this.published.get(`${id}:${revision}`);
    if (!flow) throw new MockNotFoundError("revision");
    return clone(flow);
  }

  async listNotificationOptions(): Promise<NotificationConnectionOption[]> { return []; }
  async listNotificationDeliveries(): Promise<CoworkEventDelivery[]> { return []; }
  async retryNotificationDelivery(_id: string) { return { accepted: true }; }
  async getHubAgent(ref: AgentReference) {
    const step = this.flows.flatMap(flow => flow.steps).find(step => step.agentRef?.assetId === ref.assetId);
    return step ? { agentRef: ref, name: step.agentName ?? "工程师", description: "处理工程任务", instructions: "验证并报告结果。", runtime: step.runtime ?? "claude", model: step.model, capabilities: step.capabilities } : null;
  }
  async listHubAgents(): Promise<HubAgent[]> { return [HUB_AGENT]; }
  async assignAgent(id: string, stepId: string, managedAgentRef: ManagedAgentReference) {
    const flow = this.flow(id);
    return this.saveFlow({ ...flow, steps: flow.steps.map(step => step.id === stepId ? { ...step, managedAgentRef } : step) }, { draftOnly: true });
  }
  async getConcurrencySettings() { return { workspaceId: "core-platform", workspaceLimit: 4, automationLimit: 4, revision: 0 }; }
  async createFlow() {
    const flow: FlowDefinition = {
      id: `flow-${Date.now().toString(36)}`, workspaceId: "core-platform", authoringVersion: 2, name: "未命名流程", mode: "single", environmentId: "dev",
      steps: [newStep("s1", "第 1 步")], trigger: { kind: "manual" }, deliverTo: null, notifications: [],
      policy: { budgetUsd: 0, timeoutMinutes: 20, whenBusy: "skip" },
      state: "draft", changed: false, draftRevision: 1, publishedRevision: null, updatedAt: "刚刚",
    };
    this.flows.unshift(flow);
    this.emit({ keys: FLOW_KEYS, flow: clone(flow), lazy: true, stale: FLOW_STALE_KEYS });
    return clone(flow);
  }

  /** 中间态不替换运行快照，最终保存校验完整定义并保留暂停状态。expectedRevision 为 0 时支持首次直接保存。 */
  async saveFlow(next: FlowDefinition, options: { draftOnly?: boolean } = {}) {
    const existing = this.flows.find((f) => f.id === next.id);
    if (!existing && next.draftRevision !== 0) throw new MockNotFoundError(`编排 ${next.id} 不存在`);
    if (existing && next.draftRevision === 0) throw Object.assign(new Error("conflict"), { status: 409 });
    const current = existing ?? { ...clone(next), state: "draft" as const, publishedRevision: null, draftRevision: 0 };
    const revision = current.draftRevision + 1;
    const bound = !next.deliverTo || next.deliverTo.startsWith("user:") || next.deliverTo === "oc_me" || SEED_IM_GROUPS.some(group => group.chatId === next.deliverTo);
    const issues = flowIssues(next, this.envs, SEED_CAPABILITIES);
    if (!options.draftOnly) this.refuseInvalid(bound ? issues : [...issues, deliverTargetIssue("deliver_target_invalid")!]);
    const ready = !options.draftOnly;
    const publishedRevision = ready ? revision : current.publishedRevision;
    const saved: FlowDefinition = { ...clone(next), state: ready ? current.state === "paused" ? "paused" : "active" : current.state, publishedRevision, changed: !ready, draftRevision: revision, updatedAt: "刚刚" };
    if (ready) this.published.set(`${next.id}:${revision}`, { ...clone(saved), changed: false });
    if (existing) this.flows = this.flows.map((f) => (f.id === next.id ? saved : f));
    else this.flows.unshift(saved);
    this.emit({ keys: FLOW_KEYS, flow: clone(saved), ...(existing ? {} : { lazy: true }), stale: FLOW_STALE_KEYS });
    return clone(saved);
  }

  async duplicateFlow(id: string) {
    const source = asVersionedDraft(this.flow(id));
    const copy: FlowDefinition = { ...clone(source), id: `flow-${Date.now().toString(36)}${this.seq++}`, name: `${source.name}副本`, trigger: { kind: "manual" }, state: "draft", changed: false, draftRevision: 1, publishedRevision: null, updatedAt: "刚刚" };
    this.flows.unshift(copy);
    this.emit({ keys: FLOW_KEYS, flow: clone(copy), lazy: true, stale: FLOW_STALE_KEYS });
    return clone(copy);
  }

  async deleteFlow(id: string) {
    this.flow(id);
    this.flows = this.flows.filter((f) => f.id !== id);
    this.emit({ keys: FLOW_KEYS, removedFlowId: id, stale: FLOW_STALE_KEYS });
  }

  /** 与服务端发布前的检查一致。 */
  private publishIssues(id: string) {
    const flow = this.flow(id);
    const issues = flowIssues(flow, this.envs, SEED_CAPABILITIES);
    const bound = !flow.deliverTo || flow.deliverTo.startsWith("user:") || flow.deliverTo === "oc_me" || SEED_IM_GROUPS.some((g) => g.chatId === flow.deliverTo);
    return bound ? issues : [...issues, deliverTargetIssue("deliver_target_invalid")!];
  }

  async transitionFlow(id: string, command: FlowCommand) {
    const flow = this.flow(id);
    if (command !== "publish" && !allowedCommands(flow).includes(command)) throw new Error(`当前状态不能${translate("zh-CN", COMMAND_LABEL[command])}`);
    if (command === "publish") this.refuseInvalid(this.publishIssues(id));
    if (command === "publish") this.applyPublish(flow);
    else flow.state = nextState(flow.state, command);
    if (command === "publish") this.published.set(`${id}:${flow.publishedRevision}`, clone(flow));
    this.emit({ keys: command === "publish" ? PUBLISH_KEYS : FLOW_KEYS, flow: clone(flow), stale: FLOW_STALE_KEYS });
    return clone(flow);
  }

  /** 与服务端一致：只读取已发布的版本，从未发布时返回“不存在”。 */
  async previewSchedule(cron: string, timezone: string) { return mockScheduleRuns(cron, timezone, new Date()); }

  async getFlowTrigger(id: string): Promise<FlowTriggerInfo> {
    const flow = this.flow(id);
    if (flow.publishedRevision === null) throw new MockNotFoundError(`编排 ${id} 还没有发布`);
    if (flow.trigger.kind === "webhook") return { kind: "webhook", webhookUrl: `https://fusion.example/hooks/cowork/flows/${flow.workspaceId}/${id}`, secret: "示例密钥" };
    if (flow.trigger.kind === "event") {
      return {
        kind: "event", webhookUrl: `https://fusion.example/hooks/connectors/${flow.workspaceId}/${flow.trigger.connectorId}`, secret: "示例密钥",
        connectorId: flow.trigger.connectorId, eventTypes: clone(flow.trigger.eventTypes),
      };
    }
    return flow.trigger.kind === "schedule" ? { kind: "schedule" } : { kind: "manual" };
  }

  async requestRun(input: { flowId: string; inputs: Record<string, unknown>; trial: boolean; idempotencyKey: string; revision?: number; scope?: TrialScope }) {
    const existing = this.idempotency.get(input.idempotencyKey);
    if (existing) return { runId: existing };
    const draft = this.flow(input.flowId);
    const sourceFlow = input.trial ? clone(draft) : this.publishedFlow(input.flowId, input.revision ?? draft.publishedRevision ?? 0);
    const flow = input.trial && input.scope ? scopeMockFlow(sourceFlow, input.scope) : sourceFlow;
    const pinnedInputs = input.trial && input.scope?.upstreamOutputs
      ? Object.fromEntries(Object.entries(input.scope.upstreamOutputs).map(([stepId, value]) => [`${stepId}_result`, value]))
      : {};
    const mergedInputs = { ...clone(input.inputs), ...pinnedInputs };
    const includeDetails = this.populateSteps || (input.trial && Boolean(input.scope));
    const runId = `r-${Date.now().toString(36)}${this.seq++}`;
    if (input.trial && input.scope) this.scopedRuns.add(runId);
    const run: RunDetail = {
      id: runId, flowId: flow.id, flowName: flow.name || "未命名编排",
      revision: input.trial ? flow.draftRevision : flow.publishedRevision ?? flow.draftRevision,
      environmentId: flow.environmentId, source: input.trial ? "试运行" : "手动", trial: input.trial,
      status: "running", conclusion: "正在执行",
      deliverTo: flow.deliverTo, inputs: mergedInputs, effects: [], artifacts: [], createdAt: "刚刚", events: [this.event("运行开始")],
      steps: [], flowSteps: includeDetails ? clone(flow.steps) : [], environments: [], models: [], usage: null, activeMillis: 0, budgetUsd: flow.policy.budgetUsd ?? 0, delivery: null,
      triggerSource: { kind: input.trial ? "trial" : "manual" },
    };
    this.runs.unshift(run);
    this.idempotency.set(input.idempotencyKey, run.id);
    this.emit({ keys: RUN_KEYS, stale: RUN_STALE_KEYS });
    setTimeout(() => this.advance(run.id, flow), this.stepMs);
    return { runId: run.id };
  }

  /** 与服务端的运行列表一致：只有列表字段，没有输入和步骤结果。 */
  async listRuns(): Promise<RunSummary[]> {
    return this.runs.map(({ id, flowId, flowName, revision, source, trial, status, conclusion, createdAt, usage, activeMillis }) => ({ id, flowId, flowName, revision, source, trial, status, conclusion, createdAt, usage, activeMillis }));
  }

  async cancelRun(id: string) {
    const run = this.run(id);
    if (run.status !== "running" && run.status !== "waiting") return;
    Object.assign(run, { status: "canceled", conclusion: "运行已取消" });
    run.events.push(this.event("运行已取消", "info"));
    this.waits = this.waits.filter((w) => w.runId !== id);
    this.emit({ keys: CANCEL_KEYS, stale: RUN_STALE_KEYS });
  }
  async getRun(id: string) { return clone(this.run(id)); }
  async listToolCalls() { return { items: [], availability: "unavailable" as const, contentAllowed: false }; }
  async getToolCallContent(): Promise<import("../contract").RunToolCall> { throw new Error("工具正文未采集"); }

  /** 示例实现返回 data URL；HTTP 实现返回 S3 预签名 URL。 */
  async artifactDownloadUrl(runId: string, uri: string) {
    const artifact = this.run(runId).artifacts.find((a) => a.file.uri === uri);
    if (!artifact) throw new Error("产物不存在");
    const body = `# ${artifact.stepName}\n\n示例产物。真实文件保存在 ${uri}。\n`;
    return `data:${artifact.file.mediaType};charset=utf-8,${encodeURIComponent(body)}`;
  }
  async listWaits() { return clone(this.waits); }

  async resolveWait(id: string, decision: WaitDecision) {
    if (decision.kind !== "answer") return;
    const wait = this.waits.find((w) => w.id === id);
    if (!wait) return;
    this.waits = this.waits.filter((w) => w.id !== id);
    const run = this.run(wait.runId);
    Object.assign(run, { status: "running", conclusion: "正在执行" });
    run.events.push(this.event(`已回答：${decision.text}`, "info"));
    const flow = this.flows.find((f) => f.id === run.flowId);
    if (flow) setTimeout(() => this.finish(run.id, flow), this.stepMs);
    this.emit({ keys: WAIT_KEYS });
  }

  subscribe(listener: (change?: DataChange) => void) {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  }

  private advance(runId: string, flow: FlowDefinition) {
    this.finish(runId, flow);
  }

  private finish(runId: string, flow: FlowDefinition) {
    const run = this.run(runId);
    if (run.status !== "running") return;
    run.status = "succeeded";
    if (this.populateSteps || this.scopedRuns.has(runId)) {
      run.steps = buildMockStepSummaries(flow, run);
      const lastOutput = run.steps.at(-1)?.output?.result;
      run.conclusion = run.trial && typeof lastOutput === "string" && lastOutput
        ? lastOutput
        : `${run.trial ? "试运行完成：" : ""}${flow.name || "编排"}已完成，没有发现异常`;
      run.activeMillis = run.steps.reduce((sum, step) => sum + (step.durationMillis ?? 0), 0) || 480;
      run.usage = run.steps.reduce(
        (acc, step) => ({
          inputTokens: acc.inputTokens + (step.usage?.inputTokens ?? 0),
          outputTokens: acc.outputTokens + (step.usage?.outputTokens ?? 0),
          costMicros: acc.costMicros + (step.usage?.costMicros ?? 0),
          costKnown: true,
        }),
        { inputTokens: 0, outputTokens: 0, costMicros: 0, costKnown: true },
      );
    } else {
      run.conclusion = `${run.trial ? "试运行完成：" : ""}${flow.name || "编排"}已完成，没有发现异常`;
    }
    run.artifacts = this.artifacts(flow, run);
    const attachments = run.artifacts.map((a) => a.file.name);
    if (!run.trial && flow.deliverTo) run.effects = [{ operation: "发送消息", target: flow.deliverTo, status: "delivered", receipt: `om_${run.id.slice(-4)}`, ...(attachments.length ? { attachments } : {}) }];
    run.events.push(this.event(run.trial ? "试运行结束，不发送结果" : "运行结束", "ok"));
    this.emit(PROGRESS);
  }

  /** 运行器把步骤写到 outputs/ 的文件上传到 S3，这里只生成指针。示例中最后一步写出一份报告。 */
  private artifacts(flow: FlowDefinition, run: RunDetail) {
    const last = flow.steps.filter((step) => !flow.steps.some((s) => s.dependsOn.includes(step.id)));
    return last.map((step) => {
      const name = `report-${run.id.slice(-4)}.md`;
      return { stepId: step.id, stepName: step.name, file: { uri: `s3://fusion-artifacts/${flow.workspaceId}/runs/${run.id}/${step.id}/${name}`, name, mediaType: "text/markdown", sizeBytes: 2048 + name.length * 64, sha256: "0".repeat(64) } };
    });
  }

  /** 与服务端一致：发布时先检查，不通过时按 cowork.invalid 拒绝。 */
  private refuseInvalid(issues: FlowIssue[]) {
    if (!issues.length) return;
    const reason = issues[0].field === "deliverTo" ? "Cowork run admission refused: deliver_target_invalid" : issues[0].message;
    throw new FusionApiError("cowork.invalid", "agents.ui.error.rejected", { reason }, { reason });
  }

  private applyPublish(flow: FlowDefinition) {
    flow.publishedRevision = flow.draftRevision;
    flow.state = nextState(flow.state, "publish");
    flow.changed = false;
  }

  private checkEnvironment(input: EnvironmentInput, existing: RunEnvironment | null) {
    const issues = environmentIssues(input, existing, this.envs.filter((e) => e.id !== existing?.id), SEED_CAPABILITIES);
    if (issues.length) throw new AgentsError(issues[0].key, issues[0].values);
  }

  private event(text: string, tone?: RunEvent["tone"]): RunEvent { return { at: clock(), text, tone }; }
  private flow(id: string) { const f = this.flows.find((x) => x.id === id); if (!f) throw new MockNotFoundError(`编排 ${id} 不存在`); return f; }
  private run(id: string) { const r = this.runs.find((x) => x.id === id); if (!r) throw new MockNotFoundError(`运行 ${id} 不存在`); return r; }
  private env(id: string) { const e = this.envs.find((x) => x.id === id); if (!e) throw new MockNotFoundError(`环境 ${id} 不存在`); return e; }
  private emit(change: DataChange) { for (const l of this.listeners) l(change); }
}

function scopeMockFlow(flow: FlowDefinition, scope: TrialScope): FlowDefinition {
  const keep = new Set<string>([scope.targetNodeId]);
  if (scope.includeUpstream) {
    const stack = [scope.targetNodeId];
    while (stack.length) {
      const id = stack.pop()!;
      const step = flow.steps.find((item) => item.id === id);
      for (const dep of step?.dependsOn ?? []) {
        if (!keep.has(dep)) { keep.add(dep); stack.push(dep); }
      }
    }
  }
  const steps: FlowStep[] = flow.steps
    .filter((step) => keep.has(step.id))
    .map((step) => ({
      ...step,
      dependsOn: step.dependsOn.filter((dep) => keep.has(dep)),
    }));
  return { ...flow, steps: steps.length ? steps : flow.steps.slice(0, 1) };
}

function buildMockStepSummaries(flow: FlowDefinition, run: RunDetail): RunStepSummary[] {
  const outputs: Record<string, string> = {};
  return flow.steps.map((step, index) => {
    const upText = step.dependsOn
      .map((dep) => outputs[dep] ?? (typeof run.inputs[`${dep}_result`] === "string" ? String(run.inputs[`${dep}_result`]) : ""))
      .filter(Boolean)
      .join("\n");
    const result = `${run.trial ? "试运行完成：" : ""}${step.name || flow.name || "编排"}已完成，没有发现异常${upText ? `（已参考上游输出：${upText.slice(0, 80)}）` : ""}`;
    outputs[step.id] = result;
    return {
      id: step.id,
      name: step.name,
      status: "succeeded",
      label: "agents.runs.step.succeeded",
      configuredModel: step.model || undefined,
      model: step.model || "mock/default",
      attempt: 1,
      durationMillis: 360 + index * 120,
      usage: { inputTokens: 240 + index * 60, outputTokens: 120 + index * 30, costMicros: 2000, costKnown: true },
      output: { result },
    };
  });
}

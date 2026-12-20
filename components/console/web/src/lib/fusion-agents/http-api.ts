import { usableNotificationConnections } from "../notification-connections";
// FusionAgentsApi 的 HTTP 实现。传输层只用 requestHTTP；接口别名和类型来自生成的 OpenAPI 合同。
// 编排与运行的字段转换由 kernel-mapping 和 run-projection 完成，这里只组合请求。
import { displayTime } from "./time";
import type { OperationAlias } from "../../api/operation-map";
import { connectorEventsCatalog, connectorEventsConnectors } from "../../api/generated/connector-events/connector-events";
import { coworkFlowMemoryList, coworkFlowMemoryReview, coworkFlowMemorySettings } from "../../api/generated/cowork/cowork";
import { createRequestId } from "../request-id";
import type { AutomationToolCall, AutomationToolCallPage, ConnectorEventCatalog, CoworkArtifactLink, CoworkFlowOverview, CoworkFlowTrigger, CoworkRevision, CoworkRun, CoworkSchedulePreview, DeliveryTargetOption } from "../../api/generated/models";
import { listCoworkDeliveries, retryCoworkDelivery } from "../../api/cowork";
import { HTTPClientError, listLarkChatBindings, requestHTTP } from "../http-api";
import { listWorkspaceMemberDirectory } from "../workspace-access";
import type { AgentReference, ManagedAgentReference, Capability, DeliveryTarget, EnvironmentInput, EventConnector, FlowCommand, FlowConversionPreview, FlowDefinition, FlowIssue, FlowSummary, FlowTriggerInfo, FusionAgentsApi, ImGroup, Member, RunDetail, RunEnvironment, RunSummary, TrialScope, WaitDecision, WaitItem } from "./contract";
import { eventConnectors } from "./event-rules";
import { translate, type MessageKey, type MessageValues, type Translator } from "../i18n";
import { isCapabilityCode } from "./capability-errors";
import { deliverTargetIssue, newStep } from "./flow-rules";
import { nextState } from "./flow-state";
import { AgentsError, contentLocale, HttpEnvironments } from "./http-environments";
import { getHubAgent } from "./hub-agents";
import { getEmployeeAgent, listEmployeeAgents } from "./employee-agents";
import type { MarketplaceAssetScope } from "../types";
import { resolveCapabilities, resolveCapabilitiesSettled, type SettledCapabilities } from "./http-marketplace";
import { fromDefinition, fromOverview, toDefinition, type KernelDefinition } from "./kernel-mapping";
import { CANCEL_KEYS, DIRECT_READ, ENVIRONMENT_KEYS, FLOW_KEYS, FLOW_STALE_KEYS, isRunFinished, PUBLISH_KEYS, RUN_KEYS, RUN_STALE_KEYS, STALE_MS, WAIT_KEYS, type DataChange, type ReadCache } from "./query-keys";
import { runDefinitionFallback, projectRun, runStatus, runSummary } from "./run-projection";

/**
 * 服务端拒绝的原因。code 是服务端的错误码，messageKey 是给用户看的说明；
 * reason 是服务端的原始说明（cowork.invalid 用它定位问题），nodeId 与 detail 来自能力错误。
 */
export class FusionApiError extends AgentsError {
  readonly nodeId?: string;
  readonly detail?: string;
  readonly reason: string;

  constructor(readonly code: string, messageKey: MessageKey, values: MessageValues = {}, origin: { nodeId?: string; detail?: string; reason?: string; cause?: unknown } = {}) {
    super(messageKey, values, { cause: origin.cause });
    this.name = "FusionApiError";
    this.nodeId = origin.nodeId;
    this.detail = origin.detail;
    this.reason = origin.reason ?? "";
  }
}

const MESSAGES: Record<string, MessageKey> = {
  "cowork.forbidden": "agents.ui.error.forbidden",
  "cowork.not_found": "agents.ui.error.notFound",
  "cowork.conflict": "agents.ui.error.conflict",
  "cowork.unavailable": "agents.ui.error.unavailable",
  "cowork.flow_memory_unavailable": "agents.ui.error.flowMemoryUnavailable",
  "cowork.flow_active": "agents.ui.error.flowActive",
  // flow_in_use 只剩一个原因：还有没结束的运行。
  "cowork.flow_in_use": "agents.ui.error.flowActive",
};

const CAPABILITY_MESSAGES: Record<string, MessageKey> = {
  "capability.unresolved": "agents.steps.errorUnresolved",
  "capability.platform_mismatch": "agents.steps.errorPlatform",
  "capability.legacy_reference": "agents.steps.errorLegacy",
};

/** 能力错误：指出步骤；服务端给出引用时一起显示。文案与 capabilityMessage 相同，步骤名和引用按当前语言写入。 */
export function capabilityError(code: string, step: string, origin: { nodeId?: string; detail?: string; reason?: string; cause?: unknown } = {}): FusionApiError {
  const locale = contentLocale();
  const values = {
    step: step ? translate(locale, "agents.steps.errorStepNamed", { name: step }) : translate(locale, "agents.steps.errorStepUnnamed"),
    detail: origin.detail ? translate(locale, "agents.steps.errorDetail", { detail: origin.detail }) : "",
  };
  return new FusionApiError(code, CAPABILITY_MESSAGES[code] ?? CAPABILITY_MESSAGES["capability.legacy_reference"], values, origin);
}

/** 服务端错误转换为带翻译键的说明。cowork.invalid 等未知错误保留服务端的具体原因。 */
export function fusionError(error: unknown): unknown {
  if (!(error instanceof HTTPClientError)) return error;
  const origin = { reason: error.message, cause: error };
  if (isCapabilityCode(error.code)) {
    const { nodeId, detail } = (error.data ?? {}) as { nodeId?: string; detail?: string };
    return capabilityError(error.code, nodeId ?? "", { ...origin, nodeId, detail: detail || undefined });
  }
  const key = MESSAGES[error.code];
  return key ? new FusionApiError(error.code, key, {}, origin) : new FusionApiError(error.code, "agents.ui.error.rejected", { reason: error.message }, origin);
}

/** 能力错误只带步骤 id；用步骤名称重写说明。其他错误原样返回。 */
function nameCapabilityStep(error: unknown, steps: { id: string; name: string }[]): unknown {
  if (!(error instanceof FusionApiError) || !isCapabilityCode(error.code)) return error;
  const name = steps.find((s) => s.id === error.nodeId)?.name ?? error.nodeId ?? "";
  return capabilityError(error.code, name, { nodeId: error.nodeId, detail: error.detail, reason: error.reason, cause: error.cause });
}

/**
 * 发布被服务端拒绝时的问题列表：能力错误标记在步骤上，结果去向的问题标记在 deliverTo 行，其他参数问题显示服务端的原因。
 * 其他错误返回 null，由调用方按错误显示。
 */
export function refusalIssues(error: unknown, t: Translator): FlowIssue[] | null {
  if (!(error instanceof FusionApiError)) return null;
  if (isCapabilityCode(error.code)) return [{ stepId: error.nodeId, message: t(error.messageKey, error.values) }];
  if (error.code === "cowork.invalid") return [deliverTargetIssue(error.reason, t) ?? { message: error.reason }];
  return null;
}

const LIFECYCLE: Record<Exclude<FlowCommand, "publish">, OperationAlias> = { pause: "cowork.definition.pause", resume: "cowork.definition.resume" };
const DEFAULT_POLICY: FlowDefinition["policy"] = { budgetUsd: 0, timeoutMinutes: 20, whenBusy: "skip" };

function deliveryTargetFromOption(row: DeliveryTargetOption): DeliveryTarget | null {
  if (row.kind === "platformDirect") {
    if (!row.platformBotId || !row.externalUserId) return null;
    return { kind: row.kind, label: row.label, value: `platform:${row.platformBotId}:${row.externalUserId}` };
  }
  if (row.kind === "user") {
    const id = row.externalUserId?.trim() ?? "";
    const label = row.label.trim();
    if (!id || !label || label === id) return null;
    return { kind: "user", label, value: `user:${id}` };
  }
  const id = row.externalChatId?.trim() ?? "";
  if (!id || (row.kind !== "group" && row.kind !== "direct")) return null;
  return { kind: row.kind, label: row.label.trim() || id, value: id };
}

export class HttpFusionAgentsApi implements FusionAgentsApi {
  readonly flowMemory: NonNullable<FusionAgentsApi["flowMemory"]> = {
    list: async (definitionId, cursor, signal) => (await coworkFlowMemoryList({ workspaceId: this.workspaceId, definitionId, cursor: cursor || undefined }, { signal })).data,
    settings: async (definitionId, enabled) => {
      await coworkFlowMemorySettings({ workspaceId: this.workspaceId, definitionId, enabled }, { headers: { "Idempotency-Key": createRequestId() } });
    },
    review: async (definitionId, memoryId, expectedRevision, decision) => {
      await coworkFlowMemoryReview({ workspaceId: this.workspaceId, definitionId, memoryId, expectedRevision, decision }, { headers: { "Idempotency-Key": createRequestId() } });
    },
  };
  private readonly listeners = new Set<(change?: DataChange) => void>();
  /** 本客户端最近一次保存得到的草稿版本号。连续自动保存时用它作为期望版本。 */
  private readonly saved = new Map<string, number>();
  /** 保存按顺序执行，避免两次保存使用同一个期望版本。 */
  private saving: Promise<unknown> = Promise.resolve();

  private readonly environments: HttpEnvironments;
  /** 编排、冻结版本、环境和模型从这里读取，与页面查询共用缓存。 */
  private readonly cache: ReadCache;

  constructor(private readonly workspaceId: string, options: { cache?: ReadCache } = {}) {
    this.environments = new HttpEnvironments(workspaceId);
    this.cache = options.cache ?? DIRECT_READ;
  }

  listEnvironments(capabilities: Capability[] = []): Promise<RunEnvironment[]> { return this.environments.list(capabilities); }
  createEnvironment(input: EnvironmentInput): Promise<RunEnvironment> { return this.write(this.environments.create(input)); }
  saveEnvironment(id: string, input: EnvironmentInput): Promise<RunEnvironment> { return this.write(this.environments.update(id, input)); }
  deleteEnvironment(id: string): Promise<void> { return this.write(this.environments.remove(id)); }
  listCapabilities(refs: string[]): Promise<Capability[]> { return resolveCapabilities(this.workspaceId, refs); }
  listCapabilitiesSettled(refs: string[]): Promise<SettledCapabilities> { return resolveCapabilitiesSettled(this.workspaceId, refs); }

  /** 绑定不保存群名称，所以名称使用 chatId。 */
  async listGroups(): Promise<ImGroup[]> {
    const bindings = await listLarkChatBindings(this.workspaceId);
    return (bindings ?? []).filter((b) => b.enabled && b.chatType === "group").map((b) => ({ chatId: b.externalChatId, name: b.externalChatId }));
  }

  /** 服务端已经去掉没有名字的成员。这里再丢掉标签等于 open_id 的选项。 */
  async listDeliveryTargets(): Promise<DeliveryTarget[]> {
    const rows = await this.call<DeliveryTargetOption[] | null>("lark.deliveryTarget.list");
    return (rows ?? []).flatMap((row) => {
      const option = deliveryTargetFromOption(row);
      return option ? [option] : [];
    });
  }

  /** 只列出启用的人类成员。助手的服务身份不能审批。名录对工作区任一成员开放。 */
  async listMembers(): Promise<Member[]> {
    const directory = (await listWorkspaceMemberDirectory(this.workspaceId)) ?? [];
    return directory.filter((m) => m.kind !== "service" && m.status === "active").map((m) => ({ id: m.userId, name: m.displayName || m.userId }));
  }

  /** 成员只读取当前工作区的安全就绪元数据，界面保留未就绪来源并说明原因。 */
  async listEventConnectors(): Promise<EventConnector[]> {
    return eventConnectors((await connectorEventsConnectors({ workspaceId: this.workspaceId })).data.connectors);
  }

  /** 事件目录是静态只读数据；生成的 client 返回响应信封，目录在 data 里。 */
  async getConnectorEventCatalog(): Promise<ConnectorEventCatalog> {
    return (await connectorEventsCatalog()).data;
  }

  /** 一个请求：服务端的流程摘要带发布版本和最近一次正式运行。 */
  async listFlows(): Promise<FlowSummary[]> {
    return ((await this.call<CoworkFlowOverview[] | null>("cowork.flow.summary.list")) ?? []).map(fromOverview);
  }

  /** 定义带暂停状态和最新发布的版本号。 */
  async getFlow(id: string, revision?: number): Promise<FlowDefinition> {
    if (revision !== undefined) {
      const frozen = await this.cache.read(["revision", id, String(revision)], () => this.call<CoworkRevision>("cowork.revision.get", { definitionId: id, revision }), STALE_MS.revision);
      return fromDefinition(frozen.definition as KernelDefinition, { publishedRevision: revision });
    }
    return fromDefinition(await this.definition(id));
  }

  async getConversionPreview(id: string, sourceRevision?: number): Promise<FlowConversionPreview> {
    const source = await this.call<KernelDefinition>("cowork.definition.get", {
      definitionId: id, conversionPreview: true, ...(sourceRevision ? { sourceRevision } : {}),
    });
    const preview = source.conversionPreview;
    if (!preview) throw new AgentsError("automation.managedAgent.conversionUnavailable");
    return {
      sourceRevision: preview.sourceRevision,
      sourceDigest: preview.sourceDigest,
      source: fromDefinition(source),
      candidate: { ...fromDefinition(preview.candidate as KernelDefinition, { publishedRevision: source.publishedRevision ?? null }), conversionSourceDigest: preview.sourceDigest },
      activationBlockedReason: preview.activationBlockedReason,
      reviewNodes: preview.reviewNodes,
    };
  }

  async restoreFlowRevision(id: string, revision: number, expectedRevision: number, idempotencyKey: string): Promise<FlowDefinition> {
    const next = this.saving.then(async () => {
      const restored = await this.call<CoworkRevision>("cowork.definition.publish", { definitionId: id, expectedRevision, restoreRevision: revision, idempotencyKey });
      this.saved.set(id, restored.definition.revision);
      const flow = fromDefinition(restored.definition as KernelDefinition, { publishedRevision: restored.definition.revision });
      this.emit({ keys: FLOW_KEYS, stale: FLOW_STALE_KEYS, flow });
      return flow;
    });
    this.saving = next.catch(() => undefined);
    return next;
  }

  async restoreFlowDraft(flow: FlowDefinition, revision: number, idempotencyKey: string): Promise<FlowDefinition> {
    const next = this.saving.then(async () => {
      const restored = await this.call<KernelDefinition>("cowork.definition.save", {
        definition: toDefinition(flow),
        expectedRevision: flow.draftRevision,
        restoreDraftRevision: revision,
        draftOnly: true,
        idempotencyKey,
      });
      this.saved.set(flow.id, restored.revision);
      const draft = fromDefinition(restored);
      this.emit({ keys: FLOW_KEYS, stale: FLOW_STALE_KEYS, flow: draft });
      return draft;
    });
    this.saving = next.catch(() => undefined);
    return next;
  }

  listNotificationOptions() { return usableNotificationConnections(this.workspaceId); }
  listNotificationDeliveries() { return listCoworkDeliveries(this.workspaceId); }
  retryNotificationDelivery(id: string) { return retryCoworkDelivery(this.workspaceId, id); }

  getHubAgent(ref: AgentReference) { return ref.employeeId ? getEmployeeAgent(this.workspaceId, ref) : getHubAgent(ref); }

  listHubAgents(_scope: MarketplaceAssetScope) { return listEmployeeAgents(this.workspaceId); }

  /** 先创建草稿，执行者与任务在编辑页配置。 */
  async createFlow(): Promise<FlowDefinition> {
    const locale = contentLocale();
    return this.create({
      id: `flow-${Date.now().toString(36)}`, authoringVersion: 2, workspaceId: this.workspaceId, name: translate(locale, "agents.ui.default.flowName"), mode: "single",
      environmentId: "", steps: [newStep("s1", translate(locale, "agents.ui.default.stepName", { index: 1 }))],
      trigger: { kind: "manual" }, deliverTo: null, notifications: [], policy: DEFAULT_POLICY,
      state: "draft", changed: false, draftRevision: 0, publishedRevision: null, updatedAt: "",
    });
  }

  /** 分配与草稿保存共用写队列，回执成为后续保存的期望版本。 */
  async assignAgent(flowId: string, stepId: string, managedAgentRef: ManagedAgentReference, expectedRevision: number, idempotencyKey: string): Promise<FlowDefinition> {
    const next = this.saving.then(async () => {
      const definition = await this.call<KernelDefinition>("cowork.nodeAssign", { definitionId: flowId, nodeId: stepId, managedAgentRef, expectedRevision, idempotencyKey });
      this.saved.set(flowId, definition.revision);
      const flow = fromDefinition(definition);
      this.emit({ keys: FLOW_KEYS, flow, stale: FLOW_STALE_KEYS });
      return flow;
    });
    this.saving = next.catch(() => undefined);
    return next;
  }

  async saveFlow(flow: FlowDefinition, options: { draftOnly?: boolean } = {}): Promise<FlowDefinition> {
    const saved = await this.queueSave(flow, options.draftOnly ?? false);
    this.emit({ keys: FLOW_KEYS, flow: saved, stale: FLOW_STALE_KEYS });
    return saved;
  }

  async duplicateFlow(id: string): Promise<FlowDefinition> {
    const flow = await this.getFlow(id);
    const source = flow.authoringVersion === 2 ? flow : (await this.getConversionPreview(id)).candidate;
    return this.create({ ...source, conversionSourceDigest: undefined, id: `flow-${Date.now().toString(36)}`, name: translate(contentLocale(), "agents.ui.default.copyName", { name: source.name }), trigger: { kind: "manual" }, state: "draft", changed: false, draftRevision: 0, publishedRevision: null });
  }

  async deleteFlow(id: string): Promise<void> {
    await this.call("cowork.definition.delete", { definitionId: id });
    this.emit({ keys: FLOW_KEYS, removedFlowId: id, stale: FLOW_STALE_KEYS });
  }

  /** 发布只发一个请求：服务端发布时先检查草稿。暂停和恢复运行不读取编排：没有调用方的编排时使用服务端返回的定义。 */
  async transitionFlow(id: string, command: FlowCommand, current?: FlowDefinition): Promise<FlowDefinition | null> {
    if (command === "publish") return this.publish(id, current);
    const def = await this.call<KernelDefinition | undefined>(LIFECYCLE[command], { definitionId: id });
    const next = current ? { ...current, state: nextState(current.state, command) } : def?.workGraph && fromDefinition(def);
    this.emit({ keys: FLOW_KEYS, flow: next || undefined, stale: FLOW_STALE_KEYS });
    return next || null;
  }

  async getFlowTrigger(id: string): Promise<FlowTriggerInfo> {
    return this.call<CoworkFlowTrigger>("cowork.flow.trigger.get", { definitionId: id });
  }

  async getConcurrencySettings() {
    return this.call<import("../../api/generated/models").AutomationConcurrencySettings>("cowork.concurrency.get");
  }

  async previewSchedule(cron: string, timezone: string): Promise<string[]> {
    return (await this.call<CoworkSchedulePreview>("cowork.schedule.preview", { cron, timezone, count: 5 })).nextRuns;
  }

  /** 正式运行使用调用方给出的发布版本，没有时使用最新发布的版本；试运行使用当前草稿。两者都立即返回 runId。 */
  async requestRun(input: { flowId: string; inputs: Record<string, unknown>; trial: boolean; idempotencyKey: string; revision?: number; scope?: TrialScope }): Promise<{ runId: string }> {
    const { flowId, inputs, idempotencyKey } = input;
    const start = async () => input.trial
      ? this.call<CoworkRun>("cowork.run.trial", { definitionId: flowId, inputs, ...(input.scope ? { scope: input.scope } : {}), idempotencyKey })
      : this.call<CoworkRun>("cowork.run.create", { definitionId: flowId, revision: input.revision ?? await this.publishedRevision(flowId), inputs, idempotencyKey });
    const run = await start().catch(async (error: unknown) => {
      if (!(error instanceof FusionApiError) || !isCapabilityCode(error.code)) throw error;
      throw nameCapabilityStep(error, (await this.definition(flowId)).workGraph.workNodes);
    });
    this.emit({ keys: RUN_KEYS, stale: RUN_STALE_KEYS });
    return { runId: run.id };
  }

  /** 一个请求：最近 200 个运行，新的在前。列表项带运行冻结的流程名称，不读取定义。 */
  async listRuns(): Promise<RunSummary[]> {
    return ((await this.call<CoworkRun[] | null>("cowork.run.list")) ?? []).map(runSummary);
  }

  async cancelRun(id: string): Promise<void> {
    await this.call("cowork.run.cancel", { runId: id });
    this.emit({ keys: CANCEL_KEYS, stale: RUN_STALE_KEYS });
  }

  async getRun(id: string): Promise<RunDetail> {
    const run = await this.call<CoworkRun>("cowork.run.get", { runId: id });
    const rawDef = await this.frozenDefinition(run);
    const executedIds = run.trial && isRunFinished(runStatus(run.status)) && run.nodes.length > 0 && run.nodes.length < rawDef.workGraph.workNodes.length
      ? new Set(run.nodes.map((node) => node.id))
      : null;
    const def = executedIds
      ? {
          ...rawDef,
          workGraph: {
            workNodes: rawDef.workGraph.workNodes.filter((node) => executedIds.has(node.id)),
            edges: rawDef.workGraph.edges.filter((edge) => executedIds.has(edge.source) && executedIds.has(edge.target)),
          },
        }
      : rawDef;
    // 历史轨迹保留冻结的原始映射，不能从当前作者 Prompt 反推后丢掉上游来源。
    const inputs = new Map(def.workGraph.workNodes.map((node) => [node.id, node.inputs]));
    const results = new Map(run.nodes.map((node) => [node.id, node]));
    const flowSteps = fromDefinition(def).steps.map((step) => ({
      ...step,
      inputs: structuredClone(inputs.get(step.id) ?? []),
      managedAgentRef: results.get(step.id)?.managedAgentRef ?? step.managedAgentRef,
      executionDigest: results.get(step.id)?.executionDigest ?? step.executionDigest,
    }));
    return { ...projectRun(run, def), flowSteps };
  }

  async listToolCalls(id: string, nodeId: string, attemptId: string, after: string): Promise<AutomationToolCallPage> {
    return this.call("cowork.run.tools", { runId: id, nodeId, attemptId, after });
  }

  async getToolCallContent(id: string, callId: string): Promise<AutomationToolCall> {
    return this.call("cowork.run.toolContent", { runId: id, callId, reveal: true });
  }

  async artifactDownloadUrl(runId: string, uri: string): Promise<string> {
    return (await this.call<CoworkArtifactLink>("cowork.artifact.download", { runId, uri })).url;
  }

  async listWaits(): Promise<WaitItem[]> { return []; }

  async resolveWait(_id: string, _decision: WaitDecision): Promise<void> {
    throw new AgentsError("agents.ui.error.answerUnsupported");
  }

  subscribe(listener: (change?: DataChange) => void) {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  }

  private async call<T = unknown>(alias: OperationAlias, params: Record<string, unknown> = {}): Promise<T> {
    try {
      return await requestHTTP<T>(alias, { workspaceId: this.workspaceId, ...params });
    } catch (error) {
      throw fusionError(error);
    }
  }

  private definition(id: string): Promise<KernelDefinition> {
    return this.call<KernelDefinition>("cowork.definition.get", { definitionId: id });
  }

  /** 编排最新发布的版本号，取自编排的缓存；缓存过期时读取定义。 */
  private async publishedRevision(id: string): Promise<number> {
    const flow = await this.cache.read(["flow", id], () => this.getFlow(id), STALE_MS.flow);
    if (flow.publishedRevision === null) throw new AgentsError("agents.ui.error.notPublished");
    return flow.publishedRevision;
  }

  /**
   * 正式运行读取冻结的发布版本，版本不会变化，一直缓存。试运行读取当前草稿，按运行的草稿版本缓存，
   * 轮询时不再读取；编排写入后缓存失效。读取失败时只显示名称。
   */
  private async frozenDefinition(run: CoworkRun): Promise<KernelDefinition> {
    try {
      if (run.trial) {
        const author = await this.cache.read(["definition", run.definitionId, String(run.revision)], () => this.definition(run.definitionId), STALE_MS.definition);
        return author.revision === run.revision ? author : runDefinitionFallback(run);
      }
      const key = ["revision", run.definitionId, String(run.revision)] as const;
      const revision = await this.cache.read(key, () => this.call<CoworkRevision>("cowork.revision.get", { definitionId: run.definitionId, revision: run.revision }), STALE_MS.revision);
      return revision.definition as KernelDefinition;
    } catch {
      return runDefinitionFallback(run);
    }
  }

  /**
   * 发布草稿。期望版本取调用方的编排和本客户端最近一次保存中较新的一个；没有调用方的编排时读取定义。
   * 成功后用返回的版本号推出发布后的编排，不再读取。
   */
  private async publish(id: string, current?: FlowDefinition): Promise<FlowDefinition | null> {
    const expectedRevision = current ? Math.max(current.draftRevision, this.saved.get(id) ?? 0) : (await this.definition(id)).revision;
    const revision = await this.call<CoworkRevision | undefined>("cowork.definition.publish", { definitionId: id, expectedRevision }).catch(async (error: unknown) => {
      throw nameCapabilityStep(error, current?.steps ?? await this.definition(id).then((d) => d.workGraph.workNodes, () => []));
    });
    const next = current && { ...current, draftRevision: expectedRevision, publishedRevision: revision?.definition?.revision ?? expectedRevision, state: nextState(current.state, "publish"), changed: false };
    this.emit({ keys: PUBLISH_KEYS, flow: next, stale: FLOW_STALE_KEYS });
    return next ?? null;
  }

  /** 保存按顺序执行。 */
  private queueSave(flow: FlowDefinition, draftOnly: boolean): Promise<FlowDefinition> {
    const next = this.saving.then(() => this.save(flow, draftOnly));
    this.saving = next.catch(() => undefined);
    return next;
  }

  /** 中间态仅更新定义；最终保存生成运行快照。CAS 在队列执行时取本客户端最新回执。 */
  private async save(flow: FlowDefinition, draftOnly: boolean): Promise<FlowDefinition> {
    const expectedRevision = Math.max(flow.draftRevision, this.saved.get(flow.id) ?? 0);
    const definition = { ...toDefinition(flow), revision: expectedRevision };
    const saved = await this.call<KernelDefinition>("cowork.definition.save", {
      definition,
      expectedRevision,
      draftOnly,
      ...(flow.conversionSourceDigest ? { conversionSourceDigest: flow.conversionSourceDigest } : {}),
    });
    this.saved.set(flow.id, saved.revision);
    const publishedRevision = saved.publishedRevision === undefined ? flow.publishedRevision : saved.publishedRevision;
    return fromDefinition({ ...saved, paused: saved.paused ?? flow.state === "paused" }, { publishedRevision });
  }

  /** 新编排保存后调用方马上打开它，所以只标记列表失效，不重新读取要离开的列表。 */
  private async create(flow: FlowDefinition): Promise<FlowDefinition> {
    const saved = await this.queueSave(flow, true);
    this.emit({ keys: FLOW_KEYS, flow: saved, lazy: true, stale: FLOW_STALE_KEYS });
    return saved;
  }

  /** 环境写入成功后通知页面刷新。 */
  private async write<T>(work: Promise<T>): Promise<T> {
    try {
      const result = await work;
      this.emit({ keys: ENVIRONMENT_KEYS });
      return result;
    } catch (error) {
      // 写入被拒绝时，数据可能已被其他人修改；刷新页面上的列表。
      this.emit({ keys: ENVIRONMENT_KEYS });
      throw error;
    }
  }

  private emit(change: DataChange) { for (const listener of this.listeners) listener(change); }
}

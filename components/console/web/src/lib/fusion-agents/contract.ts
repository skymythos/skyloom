import type { EnvironmentCapabilityInput, EnvironmentCapability, EnvironmentVariable, EnvironmentVariableDraft } from "../environment-config-api";
export type { AutomationToolCall as RunToolCall } from "../../api/generated/models";
import type { AutomationToolCall, AutomationToolCallPage } from "../../api/generated/models";
// Fusion Agents 第一阶段前端合同。
// 字段沿用 contracts/automation/v1（Definition、Revision、Run、Node）的命名；
// 新增字段对应统一 Workflow 内核：运行环境、触发、结果去向、等待项、结论与对外影响。
// 页面只依赖 FusionAgentsApi。http-api 是正式实现；mock-api 只用于预览和测试。
import type { AutomationAgentReference, CoworkNotification, NotificationConnectionOption, CoworkEventDelivery, CoworkNotificationSnapshot, CoworkFlowOverviewStatistics, CoworkRunDeliveryStatus, AutomationRepository } from "../../api/generated/models";
import type { MarketplaceAssetScope } from "../types";
import type { ConnectorEventCatalog } from "../../api/generated/models";
import type { RunStepSummary, RunTriggerSource, RunUsageSummary } from "./run-step-contract";
export type { RunStepSummary, RunTriggerSource, RunTriggerSourceKind } from "./run-step-contract";
import type { DataChange } from "./query-keys";

export type CapabilityKind = "skill" | "mcp" | "cli";

/**
 * Agent 使用的一项能力，全部来自应用市场。id 就是能力引用 "<kind>/<assetId>@<semver>"，
 * 步骤的 capabilities 直接保存它。应用市场资产可以声明环境模板：模板中的 {{platform.KEY}} 取环境变量，
 * {{artifact.KEY}} 取这个资产在每个环境中单独配置的值。运行时由服务端渲染。
 */
export interface Capability {
  id: string;
  kind: CapabilityKind;
  name: string;
  version: string;
  /** 能力引用，与 id 相同。 */
  ref: string;
  /** 仅 CLI：any 或 GOOS/GOARCH，由服务端解析。 */
  platform?: string;
  /** 解析这项能力时所在的工作区；保存环境时原样带回。 */
  workspaceId?: string;
  template?: { platformKeys: string[]; ownKeys: string[] };
  plaintextCredential?: boolean;
}

/**
 * 运行环境：一组参数。步骤决定用什么能力，环境提供这些能力需要的值。
 * 对应 control-plane 的逻辑环境：环境变量（platform values）+ 资产配置（artifact values）。
 */
export interface RunEnvironment {
  id: string;
  scope?: "workspace" | "platform" | "personal";
  workspaceId?: string;
  ownerUserId?: string;
  name: string;
  description: string;
  runtimeImageId?: string;
  revision: number;
  availableCapabilities?: EnvironmentCapability[];
  capabilitiesConfigured?: boolean;
  variables?: EnvironmentVariable[];
  /** 环境变量。只返回键和状态，不返回值。 */
  values: EnvironmentValue[];
  /** 应用市场资产在这个环境中的配置，对应资产模板的 {{artifact.KEY}}。只返回状态。 */
  assetValues: AssetValue[];
  /** 有步骤在这个环境运行的编排，以及这些步骤需要的环境变量和能力。由服务端计算。 */
  usedBy: { flowId: string; flowName: string; valueKeys: string[]; capabilities: string[] }[];
}

interface EnvironmentValue {
  /** 大写字母、数字和下划线，例如 GITHUB_TOKEN。 */
  key: string;
  updatedAt: string;
}

interface AssetValue {
  capabilityId: string;
  key: string;
  updatedAt: string;
}

/** 保存环境。带 value 表示写入新值；已有变量不带 value 时保留。 */
export interface EnvironmentInput {
  name: string;
  description: string;
  runtimeImageId?: string;
  capabilities?: EnvironmentCapabilityInput[];
  variables?: EnvironmentVariableDraft[];
  values: { key: string; value?: string }[];
  assetValues: { capabilityId: string; key: string; value?: string }[];
}

export interface FieldSpec {
  name: string;
  type: "string" | "string[]" | "number" | "boolean" | "object" | "file[]";
  required?: boolean;
  /** task:<字段> 表示运行时输入；worknode:<步骤 id>:<输出> 表示上游步骤的输出。 */
  source?: string;
}

/** 步骤声明的输出。Console 不编辑它，加载后保存时原样带回；没有声明时步骤只有隐式的 result 和 files。 */
interface OutputSpec {
  name: string;
  type: FieldSpec["type"] | "file[]";
  required?: boolean;
}

/** 步骤运行时的环境变量，对应合同中的 EnvironmentVariable。 */
interface StepEnvironmentVariable {
  name: string;
  /** 环境值的键。运行时由环境填入。 */
  valueFromEnvironment?: string;
  valueFromSystemEnv?: string;
  value?: string;
}

export type AgentReference = AutomationAgentReference;

export interface ManagedAgentReference {
  agentId: string;
  version: number;
}

/** 固定 Hub 发布的只读摘要；不写入流程作者合同。 */
export interface HubAgent {
  agentRef: AgentReference;
  name: string;
  description: string;
  instructions: string;
  model: string;
  capabilities: string[];
}

export interface FlowStep {
  id: string;
  name: string;
  /** 草稿可以先配置任务，发布前必须选择 Agent。 */
  agentRef?: AgentReference;
  managedAgentRef?: ManagedAgentReference;
  executionDigest?: string;
  declaredInputs?: FieldSpec[];
  larkConnectionId?: string;
  task: string;
  timeout?: string;
  retries?: string;
  agentName?: string;
  runtime?: string;
  /** 仅覆盖当前步骤；缺省按 Hub 模型自动匹配。 */
  runtimeOverride?: string;
  model: string;
  /**
   * 输入由指令中的 {{字段}} 自动推导为文本；未传参数保留其占位符。
   * 步骤不声明输出：每一步固定产出结果文本（result）；写到 outputs/ 的文件由运行器上传 S3，记为产物。
   */
  inputs: FieldSpec[];
  /** 内核中声明的输出，例如跨运行状态使用的 state。 */
  outputs?: OutputSpec[];
  /** 来自所选 Agent 发布版本的能力引用。 */
  capabilities: string[];
  mcpAllowedTools?: Record<string, string[]>;
  /** 步骤需要的环境值，取自这一步运行的环境。 */
  environment: StepEnvironmentVariable[];
  /** 只在多 Agent 中使用。为空表示使用编排的默认环境；设置后这一步在指定环境运行。 */
  environmentId?: string | null;
  dependsOn: string[];
  position?: { x: number; y: number };
}

/** 定时的频率。custom 保存 Cron 原文，界面不改写它。 */
export type ScheduleFrequency = "minute" | "hourly" | "daily" | "weekdays" | "weekly" | "custom";

/**
 * 定时触发。每种频率只使用自己的字段；其他字段保留，所以切换频率时不丢失已选的时间。
 * 保存时由 frequency 和它的字段生成 Cron，custom 直接保存 cron。
 */
export interface ScheduleTrigger {
  kind: "schedule";
  frequency: ScheduleFrequency;
  /** hourly：每小时的第几分钟，0 到 59。 */
  minute: number;
  /** daily、weekdays 和 weekly：24 小时制的 HH:MM。 */
  time: string;
  /** weekly：星期，0 是星期日，至少一天，按数字排序。 */
  days: number[];
  /** custom：5 段 Cron 原文。其他频率中是最近一次生成的 Cron。 */
  cron: string;
  /** IANA 时区。新的定时使用浏览器时区；已保存的定时使用保存的时区。 */
  timezone: string;
}

/**
 * Connector 事件触发：部署级 Connector 收到所选事件时运行。
 * 字段对应 contracts/automation/v1 的 Trigger（kind=event）。
 */
export interface EventTrigger {
  kind: "event";
  /** 部署级 Connector ID，例如 github-com。 */
  connectorId: string;
  /** 精确事件类型，例如 github.pull_request.opened。 */
  eventTypes: string[];
  /** 精确主题过滤，例如 owner/repo；空表示不过滤。 */
  subject?: string;
  filters?: { branch?: string; label?: string };
  /** 流程参数名 → 事件 data 中的字段名。 */
  mapping?: Record<string, string>;
}

/**
 * 服务端返回了当前 Console 还不认识的触发方式。raw 是服务端返回的原始触发对象：
 * 保存时原样写回，不能回退成手动触发，否则会静默丢掉触发配置并覆盖服务端的值。
 */
export interface UnsupportedTrigger {
  kind: "unsupported";
  raw: Record<string, unknown>;
}

export type Trigger =
  | { kind: "manual" }
  | ScheduleTrigger
  | EventTrigger
  | { kind: "webhook" }
  | UnsupportedTrigger;

export interface FlowPolicy {
  maxWaitMinutes?: number;
  maxConcurrentRuns?: number;
  budgetUsd: number;
  timeoutMinutes: number;
  whenBusy: "skip" | "queue";
}

/**
 * 跨运行状态：每次运行开始时，把上一次成功运行的步骤输出填入一个任务参数。
 * from 是 worknode:<步骤 id>:<输出>，input 是目标参数名。页面只读显示，保存时原样带回。
 */
interface FlowStateBinding {
  from: string;
  input: string;
}

export interface FlowDefinition {
  authoringVersion?: 2;
  conversionSourceDigest?: string;
  notifyOnProgressOnly?: boolean;
  repositories?: AutomationRepository[];
  id: string;
  workspaceId: string;
  name: string;
  description?: string;
  mode: "single" | "multi";
  environmentId: string;
  steps: FlowStep[];
  trigger: Trigger;
  /** 结果去向：已绑定的 IM 群；空表示只保存在运行记录。 */
  deliverTo: string | null;
  notifications: CoworkNotification[];
  policy: FlowPolicy;
  /** 跨运行状态绑定；没有时各次运行相互独立。 */
  stateBinding?: FlowStateBinding;
  /** 生命周期状态，转换规则见 flow-state.ts。 */
  state: FlowState;
  /** 草稿与已发布版本不同。 */
  changed: boolean;
  draftRevision: number; publishedRevision: number | null; createdBy?: string;
  updatedAt: string;
}

export interface FlowConversionPreview {
  sourceRevision: number;
  sourceDigest: string;
  source: FlowDefinition;
  candidate: FlowDefinition;
  activationBlockedReason?: string;
  reviewNodes?: readonly string[];
}

/**
 * 编排状态机：draft → active ⇄ paused。
 * draft：从未发布，只能试运行。
 * active：已发布版本按触发条件运行。
 * paused：已发布版本只接受控制台手动运行。
 */
export type FlowState = "draft" | "active" | "paused";
/** publish 直接生效。 */
export type FlowCommand = "publish" | "pause" | "resume";

/** 流程列表的一行，来自流程摘要：没有步骤和环境等定义正文，只带草稿的触发方式。lastRun 是最近一次正式运行，试运行不算。 */
export interface FlowSummary {
  id: string;
  name: string;
  trigger: Trigger;
  publishedRevision: number | null;
  state: FlowState;
  changed: boolean; createdBy?: string;
  updatedAt: string;
  lastRun: { id: string; status: RunStatus } | null;
  statistics?: CoworkFlowOverviewStatistics;
}

export interface FlowIssue {
  stepId?: string;
  /** 问题属于编排的某个字段时，页面在该字段的行中显示。 */
  field?: "deliverTo";
  message: string;
}

export type RunStatus = "queued" | "running" | "waiting" | "succeeded" | "failed" | "canceled";

export interface RunEvent {
  at: string;
  text: string;
  tone?: "ok" | "warn" | "error" | "info";
}

interface RunEffect {
  operation: string;
  target: string;
  /** 随结果一起发送的产物名称。 */
  attachments?: string[];
  status: "pending" | "delivered" | "unknown" | "failed";
  receipt?: string;
}

/**
 * 产物指针。文件由运行器上传到 S3，内核只记录指针，不保存内容。
 * 下游步骤引用时，运行器按指针下载到它的工作目录；页面下载时换取临时链接。
 */
export interface ArtifactRef {
  /** s3://<bucket>/<workspace>/runs/<run>/<step>/<name> */
  uri: string;
  name: string;
  mediaType: string;
  sizeBytes: number;
  sha256: string;
}

export interface RunArtifact {
  stepId: string;
  stepName: string;
  file: ArtifactRef;
}

/** run-get 返回的 IM 投递投影（终态且冻结了 deliverTo 时才有）。 */
interface RunImDelivery {
  status: CoworkRunDeliveryStatus;
  attempts: number;
  lastError?: string;
  updatedAt: string;
}

/** 准入时冻结的环境能力：Run 之后不随环境变化。 */
interface RunCapabilitySnapshot {
  kind: string;
  name: string;
  ref: string;
  digest: string;
}

export interface RunEnvironmentSnapshot {
  environmentId: string;
  revision: number;
  capabilities: RunCapabilitySnapshot[];
}

/** 准入时冻结的模型绑定，不含地址和密钥。 */
export interface RunModelSnapshot {
  ref: string;
  model: string;
  protocol: string;
  gatewayRevision: number;
  credentialRevision: number;
  credentialSource: string;
}

/** 一次运行开始时加载跨运行状态的结果。fromRunId 是状态来源的运行。 */
export interface RunStateLoad {
  fromRunId?: string;
  status: "loaded" | "empty" | "dropped_type" | "dropped_too_large";
}

export interface RunDetail {
  memory?: import("../../api/generated/models").CoworkRunMemory;
  notifications?: CoworkNotificationSnapshot[];
  id: string;
  flowId: string;
  flowName: string;
  revision: number;
  environmentId: string;
  source: string;
  trial: boolean;
  status: RunStatus;
  conclusion: string;
  /** 这次运行冻结的结果去向：IM 群的 chatId。空表示不发送。 */
  deliverTo: string | null;
  inputs: Record<string, unknown>;
  /** 流程配置了跨运行状态时，本次运行加载状态的结果。 */
  state?: RunStateLoad;
  effects: RunEffect[];
  /** 步骤输出的文件，只含指针。 */
  artifacts: RunArtifact[];
  events: RunEvent[];
  createdAt: string;
  /** 时间概览使用的原始创建时间，避免从展示文字反推。 */
  createdAtIso?: string;
  /** 逐步列表与汇总；HTTP 实现由 projectRun 填充，示例数据可能为空。 */
  steps: RunStepSummary[];
  usage: RunUsageSummary | null;
  /** 执行耗时。排队尚未开始时为空，页面不显示 0ms。 */
  activeMillis: number | null;
  /** 冻结定义的步骤与依赖，用于 DAG；示例数据可能为空。 */
  flowSteps: FlowStep[];
  environments: RunEnvironmentSnapshot[];
  models: RunModelSnapshot[];
  failure?: string;
  /** 冻结流程的每次预算（美元），0 表示不限。 */
  budgetUsd: number;
  /** IM 投递状态；非终态 Run 上通常为 null。 */
  delivery: RunImDelivery | null;
  /** 触发来源详情；HTTP 实现由 projectRun 填充。 */
  triggerSource: RunTriggerSource;
}

/** 运行列表的一行。列表不带步骤结果和输入：结论取服务端算好的结论，没有时按状态说明；重新运行时读取运行详情取得输入。 */
export type RunSummary = Pick<RunDetail, "id" | "flowId" | "flowName" | "revision" | "source" | "trial" | "status" | "conclusion" | "createdAt" | "usage" | "activeMillis">;

/** 运行中的问题；approval 仅用于过滤旧缓存。 */
export interface WaitItem {
  id: string;
  kind: "approval" | "question";
  flowId: string;
  runId: string;
  flowName: string;
  stepName: string;
  title: string;
  /** 可以处理这一项的人。 */
  approvers: string[];
  operation?: string;
  createdAt: string;
}

/** 工作区在平台 LLM 网关上可以使用的模型。key 写入步骤的 model。 */
export interface ModelChoice {
  key: string;
  label: string;
}

/** 已绑定的 IM 群。chatId 写入编排的 deliverTo。 */
export interface ImGroup {
  chatId: string;
  name: string;
}

/** 流程结果可以发往的去向。value 写入 deliverTo：会话是 chat id，成员是 user: 前缀加 open_id。 */
export interface DeliveryTarget {
  kind: "group" | "direct" | "user" | "platformDirect";
  label: string;
  value: string;
}

/** 工作区成员，用于展示执行主体等个人信息。 */
export interface Member {
  id: string;
  name: string;
}

/**
 * 编排的触发入口。secret 只返回给工作区管理员。
 * kind=event 时 webhookUrl 是 Connector 事件入口地址，connectorId 和 eventTypes 是已发布版本的订阅。
 */
export interface FlowTriggerInfo {
  kind: "manual" | "schedule" | "webhook" | "event";
  webhookUrl?: string;
  secret?: string;
  connectorId?: string;
  eventTypes?: string[];
}

/** 可以作为流程事件来源的 Connector：GitHub git connector 或 Linear/Jira tracker connector。 */
export interface EventConnector {
  /** 部署级 Connector ID，写入 Trigger.connectorId。 */
  id: string;
  name: string;
  /** 事件目录的 provider：github、linear 或 jira。 */
  provider: string;
  /** 服务端确认当前工作区的事件接入已就绪；不包含入口密钥。 */
  ready: boolean;
  reason?: string;
}

/** 触发流程运行的令牌。scope 为 flow 时只能触发所属流程，为 workspace 时可触发工作区内任意流程。 */
export type WaitDecision = { kind: "approve" } | { kind: "reject" } | { kind: "answer"; text: string };

/** 单步或子图试运行作用域：targetNodeId 指定目标步骤，可选包含上游或注入上游缓存/Mock 输出。 */
export interface TrialScope {
  targetNodeId: string;
  includeUpstream?: boolean;
  upstreamOutputs?: Record<string, string>;
  upstreamValues?: Record<string, Record<string, unknown>>;
}

export interface FusionAgentsApi {
  flowMemory?: {
    list(id: string, cursor: string, signal?: AbortSignal): Promise<import("../../api/generated/models").CoworkFlowMemoryPage>;
    settings(id: string, enabled: boolean): Promise<void>;
    review(id: string, memoryId: string, expectedRevision: number, decision: "approved" | "rejected"): Promise<void>;
  };
  getConcurrencySettings(): Promise<import("../../api/generated/models").AutomationConcurrencySettings>;
  /** 为 true 时数据是示例数据，页面显示“示例数据”标记。 */
  readonly sample?: boolean;
  listEnvironments(capabilities?: Capability[]): Promise<RunEnvironment[]>;
  createEnvironment(input: EnvironmentInput): Promise<RunEnvironment>;
  saveEnvironment(id: string, input: EnvironmentInput): Promise<RunEnvironment>;
  /** 有编排在用时拒绝删除。 */
  deleteEnvironment(id: string): Promise<void>;
  /** 读取所选 Agent 使用的能力版本及其配置要求。 */
  listCapabilities(refs: string[]): Promise<Capability[]>;
  /** 读取能力并区分单个失效引用与服务异常。 */
  listCapabilitiesSettled?(refs: string[]): Promise<{ capabilities: Capability[]; unavailableRefs: string[] }>;
  /** 已启用的 IM 群绑定，作为结果去向的选项。成员也可以读取。 */
  listGroups(): Promise<ImGroup[]>;
  /** 当前成员可以选择的结果去向：已知群、自己的私聊、有名字的已知成员。 */
  listDeliveryTargets(): Promise<DeliveryTarget[]>;
  listMembers(): Promise<Member[]>;
  /** 可以作为流程事件来源的 Connector：启用且 provider 为 github/linear/jira 的条目。 */
  listEventConnectors(): Promise<EventConnector[]>;
  /** Connector 事件目录：provider、精确事件类型和可映射的扁平字段。目录是静态的，不依赖工作区。 */
  getConnectorEventCatalog(): Promise<ConnectorEventCatalog>;
  listFlows(): Promise<FlowSummary[]>;
  getFlow(id: string, revision?: number): Promise<FlowDefinition>;
  getConversionPreview(id: string, sourceRevision?: number): Promise<FlowConversionPreview>;
  restoreFlowRevision(id: string, revision: number, expectedRevision: number, idempotencyKey: string): Promise<FlowDefinition>;
  restoreFlowDraft(flow: FlowDefinition, revision: number, idempotencyKey: string): Promise<FlowDefinition>;
  listNotificationOptions(): Promise<NotificationConnectionOption[]>;
  listNotificationDeliveries(): Promise<CoworkEventDelivery[]>;
  retryNotificationDelivery(id: string): Promise<unknown>;
  getHubAgent(ref: AgentReference): Promise<HubAgent | null>;
  listHubAgents(scope: MarketplaceAssetScope): Promise<HubAgent[]>;
  assignAgent(flowId: string, stepId: string, managedAgentRef: ManagedAgentReference, expectedRevision: number, idempotencyKey: string): Promise<FlowDefinition>;
  createFlow(): Promise<FlowDefinition>;
  /** draftOnly 只保存编辑中间态；默认完整保存并生成运行快照。版本号由服务端递增。 */
  saveFlow(flow: FlowDefinition, options?: { draftOnly?: boolean }): Promise<FlowDefinition>;
  /** 复制为新的草稿，名称加“副本”。 */
  duplicateFlow(id: string): Promise<FlowDefinition>;
  /** 删除编排：停止自动运行；历史运行保留。 */
  deleteFlow(id: string): Promise<void>;
  /**
   * 执行状态转换。不允许的转换会被拒绝。发布时服务端先检查草稿。
   * current 是调用方已有的编排：带上时直接用它推出转换后的编排，不再读取；不带时可以返回 null，由订阅方重新读取。
   */
  transitionFlow(id: string, command: FlowCommand, current?: FlowDefinition): Promise<FlowDefinition | null>;
  getFlowTrigger(id: string): Promise<FlowTriggerInfo>;
  /** 定时接下来的触发时间（RFC 3339），由服务端按 CronJob 的规则在时区中计算。Cron 无效时拒绝。 */
  previewSchedule(cron: string, timezone: string): Promise<string[]>;
  /**
   * 手动运行或试运行，立即返回 runId。同一个 idempotencyKey 只创建一次运行。
   * revision 是调用方已知的发布版本号，只用于正式运行；不带时使用编排的最新发布版本。
   */
  requestRun(input: { flowId: string; inputs: Record<string, unknown>; trial: boolean; idempotencyKey: string; revision?: number; scope?: TrialScope }): Promise<{ runId: string }>;
  /** 最近的运行，新的在前。流程名称取运行冻结时的名称。 */
  listRuns(): Promise<RunSummary[]>;
  /** 取消执行中或等待中的运行；相关等待项一起关闭。 */
  cancelRun(id: string): Promise<void>;
  getRun(id: string): Promise<RunDetail>;
  listToolCalls(id: string, nodeId: string, attemptId: string, after: string): Promise<AutomationToolCallPage>;
  getToolCallContent(id: string, callId: string): Promise<AutomationToolCall>;
  /** 换取产物的临时下载链接（S3 预签名 URL）。链接会过期，不要保存。 */
  artifactDownloadUrl(runId: string, uri: string): Promise<string>;
  listWaits(): Promise<WaitItem[]>;
  resolveWait(id: string, decision: WaitDecision): Promise<void>;
  /**
   * 本客户端写入数据后通知页面刷新。change 说明受影响的数据；没有 change 时刷新全部数据。
   * 运行进度由查询在运行页和待办页轮询。
   */
  subscribe(listener: (change?: DataChange) => void): () => void;
}

import type { ArtifactRuntimeSelection, DocumentSummarySourceKind, MarketplaceCreateRequestScope } from "../api/generated/models";
export type { ChatAvailableModels, RequirementSource } from "../api/generated/models";
export type TaskStatus = "creating" | "running" | "paused" | "completed" | "failed" | "canceled";
type TaskCreationPhase = "accepted" | "freezing" | "provisioning" | "waiting_ready" | "starting" | "done";
type TaskCreationStatus = "queued" | "running" | "retrying" | "succeeded" | "failed";

interface TaskCreationFailure {
  code: string;
  message: string;
  retryable: boolean;
}

interface TaskCreationProgress {
  runId?: string;
  status?: TaskCreationStatus;
  phase: TaskCreationPhase;
  attempt: number;
  acceptedAt?: string;
  updatedAt: string;
  retryAt?: string;
  completedAt?: string;
  failure?: TaskCreationFailure;
}
export type StageStatus = "pending" | "running" | "completed" | "failed" | "superseded";

export interface Artifact {
  name: string;
  path: string;
  size: number;
  sha256: string;
}

interface GitSelection {
  connectorId: string;
  connectorRevision: number;
  credentialRevision: number;
  provider: string;
  repositoryAuthority: string;
}

export interface StageAttemptSnapshot {
  attempt: number;
  generation?: number;
  status: StageStatus;
  superseded?: boolean;
  git?: GitSelection;
  resumeDirective?: ResumeDirective;
  artifacts?: Artifact[];
  result?: string;
  failure?: string;
  codeRevision?: string;
}

interface StageAgentSnapshot {
  model: {
    providerId: string;
    modelId: string;
    profile?: string;
    protocol?: string;
  };
  runtime: {
    driver: string;
    id: string;
    displayName: string;
    version: string;
    adapter: string;
    adapterVersion: string;
    protocolVersion: number;
  };
  prompt?: string;
  subagents?: Array<{
    name: string;
    description?: string;
    prompt?: string;
    modelInheritFrom?: string;
    runtimeInheritFrom?: string;
    skills?: Array<{ name: string; version: string }>;
    mcp?: string[];
  }>;
  skills: Array<{ name: string; version: string }>;
  mcp: Array<{ name: string; version: string }>;
}

export interface StageSnapshot {
  id: string;
  title: string;
  dependsOn?: string[];
  status: StageStatus;
  attempt?: number;
  generation?: number;
  git?: GitSelection;
  resumeDirective?: ResumeDirective;
  attempts?: StageAttemptSnapshot[];
  artifacts?: Artifact[];
  result?: string;
  failure?: string;
  codeRevision?: string;
  inputs?: string[];
  outputs?: string[];
  agent?: StageAgentSnapshot;
}

interface ResumeDirective {
  id: string;
  targetWorkNodeId: string;
  text?: string;
  textSize?: number;
  textSha256?: string;
  markdown?: string;
  filename?: string;
  markdownSize?: number;
  markdownSha256?: string;
  createdBy: string;
  createdAt: string;
}

export interface TaskDocument {
  kind: "prd" | "td" | "attachment";
  title: string;
  source: string;
  uri?: string;
  version: string;
  content?: string;
}

export interface WorkItem {
  provider: string;
  key: string;
  title: string;
  uri: string;
  status: string;
}

export interface TaskContext {
  objective: string;
  flowInputs: Record<string, string>;
  revision: number;
  frozenAt: string;
  documents: TaskDocument[];
  workItems: WorkItem[];
  personalMemory?: PersonalMemorySnapshot;
}

export type TaskConnectorSelection = import("../api/generated/models").TaskConnectorSelection;

export interface TaskSnapshot {
  personalSubscription?: { runtimeId: "pi" | "codex" | "claude" | "qwen" | "deepseek"; model: string; prompt: string; result?: string; error?: string };
  artifactConfiguration?: ArtifactRuntimeSelection;
  larkConnectionId?: string;
  connectorSelections?: TaskConnectorSelection[];
  taskId: string;
  workspaceId: string;
  executionTarget?: { kind: "sandbox_pool" } | { kind: "local_machine"; machineId: string };
  projectId?: string;
  knowledge?: {
    projectId?: string;
    knowledgeBaseIds?: string[];
    // 后端在授权策略绑定前也可返回空选择。
    snapshotId?: string;
    sha256?: string;
  };
  personalMemory?: PersonalMemorySnapshot;
  memoryContribution?: {
    status: "pending" | "processing" | "captured" | "failed";
    attempts: number;
    error?: string;
    updatedAt: string;
  };
  title: string;
  flowId: string;
  flowVersion: string;
  repository: string;
  baseBranch: string;
  context: TaskContext;
  model: {
    gatewayId: string;
    gatewayRevision: number;
    profile: string;
    providerId: string;
    modelId: string;
    protocol?: ModelProtocol;
  };
  runtime?: SandboxRuntimeProfile;
  git?: GitSelection;
  mergeRequest?: {
    provider: string;
    branch: string;
    url: string;
    number: number;
  };
  status: TaskStatus;
  creation?: TaskCreationProgress;
  runtimeAvailable?: boolean;
  runtimeGeneration?: number;
  executionGeneration?: number;
  pendingApproval?: {
    id: string;
    workNodeId: string;
    attempt: number;
    executionGeneration: number;
    artifact: Artifact;
    requestedAt: string;
    expiresAt: string;
  };
  worknodes: StageSnapshot[];
  questions?: TaskUserQuestion[];
}

/** Task 问题与 Chat 提问共用 questionId；taskScope 固定对应发起提问的 WorkNode attempt。 */
export type TaskUserQuestion = import("../api/generated/models").TaskUserQuestion;

export interface RuntimeSnapshotRecord {
  id: string;
  manifestSha256: string;
  status: "ready";
  createdAt: string;
  updatedAt: string;
  manifest: {
    version: number;
    taskId: string;
    runtimeGeneration: number;
    executionGeneration: number;
    createdAt: string;
    entries: Array<{ path: string; sha256: string; size: number; mode: number }>;
  };
}

export interface AgentIDELease {
	launchPath: string;
	mode: "observe" | "control";
	controlUserId?: string;
	expiresAt: string;
}

export type PersonalMemoryCategory = "" | "preference" | "expertise" | "identity_goal";
type PersonalMemoryLayer = "working" | "semantic";

interface PersonalMemorySource {
  workspaceId?: string;
  kind: string;
  label: string;
  uri?: string;
}

export interface PersonalMemory {
  id: string;
  category: PersonalMemoryCategory;
  layer?: PersonalMemoryLayer;
  title: string;
  content: string;
  source: PersonalMemorySource;
  revision: number;
  enabled: boolean;
  expirationDate?: string;
  createdAt: string;
  updatedAt: string;
}

interface PersonalMemorySnapshot {
  snapshotId?: string;
  sha256?: string;
  recallEventId?: string;
  paused: boolean;
  workflowLearningPaused: boolean;
  summary?: string;
  profile?: {
    profileId: string;
    revision: number;
    name: string;
    role: string;
    behaviorInstructions: string;
    longTermGoals: string[];
  };
  entries: Array<{
    memoryId: string;
    revision: number;
    layer?: PersonalMemoryLayer;
    category?: PersonalMemoryCategory;
    title: string;
    content: string;
    sourceKind: string;
    sourceLabel: string;
    sourceUri?: string;
    reason?: string;
  }>;
}

export interface PersonalMemoryRecallEvent {
  id: string;
  query: string;
  scope?: "conversation" | "task";
  scopeId?: string;
  retrievalBackend?: string;
  selected: Array<{
    id: string;
    revision: number;
    layer: PersonalMemoryLayer;
    title: string;
    reason: string;
    content?: string;
  }>;
  createdAt: string;
}

interface SandboxRuntimeProfile {
  revision: number;
  runnerImage: string;
  cpuRequestMillis: number;
  memoryRequestMiB: number;
  cpuLimitMillis: number;
  memoryLimitMiB: number;
  maxRetentionSeconds: number;
  providerInstanceId?: string;
  updatedBy?: string;
  updatedAt: string;
}

export interface SandboxResourceTemplate {
  id: string; name: string; tier?: "companion" | "workstation"; cpuRequestMillis: number; memoryRequestMiB: number;
  cpuLimitMillis: number; memoryLimitMiB: number; diskGiB?: number;
}
type SandboxRuntimeImageUse = "development" | "workflow" | "agents";
export interface SandboxRuntimeImage { id: string; name: string; image: string; enabled: boolean; uses: SandboxRuntimeImageUse[]; }
export interface SandboxDiskTemplate { id: string; name: string; capacityGiB: number; }
export interface SandboxImageTemplate { id: string; name: string; operatingSystem: string; image: string; }
export interface SandboxClusterBinding { clusterIds?: string[]; clusterId?: string; }
interface SandboxFixedRuntimeTemplate extends SandboxClusterBinding {
  imageId?: string; image: string; resources: SandboxResourceTemplate; maxRetentionSeconds: number;
}
export interface SandboxRuntimeCatalog {
  revision: number;
  images?: SandboxRuntimeImage[];
  development: SandboxClusterBinding & { images: SandboxImageTemplate[]; sizes: SandboxResourceTemplate[]; defaultImageId: string; defaultSizeId: string; disks?: SandboxDiskTemplate[]; defaultDiskId?: string };
  workflow: SandboxFixedRuntimeTemplate;
  serverless: { image: string; sizes: SandboxResourceTemplate[]; defaultSizeId: string; maxRetentionSeconds: number };
  agents?: SandboxFixedRuntimeTemplate;
  workspaceId?: string; overridden?: boolean; overrideRevision?: number;
  updatedBy?: string; updatedAt: string;
}

interface SandboxCatalogFeature { name: string; version: number; }
export interface SandboxProviderDefinition {
  id: string; name: string; protocolVersions: string[]; features: SandboxCatalogFeature[];
  artifactKinds: Array<"oci-image" | "rootfs" | "vm-image" | "provider-template">; platforms: string[];
  revision: number; updatedBy?: string; updatedAt?: string;
}
export interface SandboxE2BClusterConfig {
  sandboxDomain?: string;
  dataProxyAddr?: string;
  dataScheme?: "http" | "https" | "";
  defaultTemplate?: string;
  supportsPauseResume?: boolean;
  supportsTemplateBuildV2?: boolean;
  supportsEgressHeaderInjection?: boolean;
  isolationRuntime?: string;
}
export interface SandboxProviderInstance {
  id: string; name?: string; providerId: string; endpoint: string; region?: string; credentialRef?: string;
  protocolVersions: string[]; features: SandboxCatalogFeature[]; artifactKinds: SandboxProviderDefinition["artifactKinds"];
  platforms: string[]; runnerAccessModes: Array<"direct" | "provider-relay">;
  state: "enabled" | "draining" | "disabled"; capacity: "available" | "constrained" | "exhausted" | "unknown";
  retryAfterSeconds?: number; revision: number; updatedBy?: string; updatedAt?: string;
  cpuBudgetMillis?: number; memoryBudgetMiB?: number;
  connectionTokenConfigured?: boolean;
  connectionStatus?: "mounted" | "registered" | "unknown";
  supportsPersistentWorkspace?: boolean;
  allocationStatus?: "recorded" | "unknown";
  allocatedCpuMillis?: number; allocatedMemoryMiB?: number;
  e2bConfig?: SandboxE2BClusterConfig;
}

export type AgentRuntimeState = "running" | "retained" | "provisioning" | "archived" | "failed" | "lost" | "orphan" | "unavailable" | "unknown";

export interface AgentRuntimeInstance {
  runtimeId: string;
  taskId: string;
  workspaceId: string;
  taskTitle: string;
  state: AgentRuntimeState;
  taskStatus?: TaskStatus;
  providerPhase?: "unknown" | "pending" | "running" | "succeeded" | "failed";
  ready: boolean;
  reasonCode?: string;
  providerId?: string;
  providerInstanceId?: string;
  sandboxType?: string;
  sandboxTypeVersion?: string;
  ownerUserId?: string;
  specDigest?: string;
  runtimeGeneration: number;
  executionGeneration: number;
  currentStage?: { id: string; title: string; status: StageStatus; attempt: number };
  runtime: SandboxRuntimeProfile;
  createdAt: string;
  terminalAt?: string;
  retainUntil?: string;
}

export type { AssignedRoleSummary } from "./permissions";

export interface AuthIdentity {
  userId: string; displayName: string; email?: string; status?: "active" | "suspended" | "deactivated";
  isSystemAdmin?: boolean; isAdmin: boolean;
	platformRole?: "admin" | "operations" | "member"; platformRoles?: import("./permissions").AssignedRoleSummary[];
	platformPermissions?: string[]; globalWorkspacePermissions?: string[];
	workspaceMemberships?: Array<{
		workspaceId: string; workspaceName?: string; workspacePublic?: boolean; organizationId?: string;
    role: "workspace_admin" | "workspace_member" | "workspace_viewer";
    roles?: import("./permissions").AssignedRoleSummary[]; permissions?: string[];
	}>;
	organizations?: Organization[];
	organizationMemberships?: Array<{ organizationId: string; userId: string; role: "organization_admin" | "organization_member" }>;
}

export type PlatformUser = Omit<import("../api/generated/models").PlatformUser, "kind" | "workspaceMemberships"> & {
	kind?: "human" | "service";
	workspaceMemberships: Array<{ workspaceId: string; workspaceName?: string; workspacePublic?: boolean; role: "workspace_admin" | "workspace_member" | "workspace_viewer" }>;
};

type KnowledgeDataPlaneModelType = "chat" | "embedding" | "rerank" | "vllm";

interface KnowledgeDataPlaneModelParameters {
	baseUrl?: string;
	interfaceType?: string;
	provider?: string;
	embeddingDimension?: number;
	supportsDimensionOverride?: boolean;
	supportsVision?: boolean;
	maxConcurrency?: number;
	appId?: string;
}

export type ChatDetailMode = "default" | "verbose";

export type AccountProfile = import("../api/generated/models").AccountProfile;

export interface WorkspaceResourceState {
	userId: string; workspaceId: string; kind: string; resourceId: string; favorite: boolean; installed: boolean;
	lastOpenedAt?: string; revision: number; updatedAt: string;
}
export interface WorkspaceModelPolicy {
	workspaceId: string; modelKey: string; enabled: boolean; monthlyTokenLimit: number; monthlyCostLimitUsd: number;
	revision: number; updatedBy: string; updatedAt: string;
}
export interface WorkspaceConnectorDefinition {
	id: string; workspaceId: string; name: string; category: string; description: string; environmentName?: string;
	authorizationUrl?: string; custom: boolean; exposed: boolean; revision: number; updatedBy: string; updatedAt: string;
}

export interface CustomConnector {
	notificationOrigins?: string[];
	id: string;
	workspaceId: string;
	name: string;
	description: string;
	environmentName: string;
	authorizationUrl: string;
	tokenUrl: string;
	clientId: string;
	scopes: string[];
	exposed: boolean;
	secretConfigured: boolean;
	callbackUrl: string;
	revision: number;
	updatedBy: string;
	updatedAt: string;
}

export interface CustomConnectorAuthorizationStatus {
	connectorId: string;
	workspaceId: string;
	name: string;
	environmentName: string;
	configured: boolean;
	grantedScopes: string[];
	expiresAt?: string;
	revision: number;
	updatedAt?: string;
}

export type Organization = import("../api/generated/models").Organization & {
	memberCount?: number;
	enterpriseProviders?: EnterpriseProviderStatus[];
};

export interface ManagedWorkspace {
	id: string;
	organizationId: string;
	name: string;
	region: string;
	status: "active" | "archived";
	revision: number;
	public: boolean;
	createdAt: string;
	updatedAt: string;
	archivedAt?: string;
}



export type EnterpriseProvider = "lark" | "feishu" | "slack" | "wecom" | "dingtalk";
export interface EnterpriseProviderCapabilities {
  accountLogin: boolean;
  documents: boolean;
  imChatBot: boolean;
  organizationIM: boolean;
  autoProvision: boolean;
}

export interface EnterpriseProviderStatus {
	organizationId?: string;
	id: EnterpriseProvider;
  capabilities?: EnterpriseProviderCapabilities;
  name: string;
  enabled: boolean;
  loginEnabled?: boolean;
	contentGrantEnabled?: boolean;
	messageEnabled?: boolean;
	active?: boolean;
}

export interface EnterpriseProviderConfiguration {
	organizationId: string;
	id: EnterpriseProvider;
  capabilities?: EnterpriseProviderCapabilities;
  name: string;
	region: "feishu" | "lark" | "global" | "china";
	appId: string;
	externalTenantId: string;
  secretConfigured: boolean;
  publicBaseUrl: string;
  loginEnabled: boolean;
  contentEnabled: boolean;
  larkCLIEnabled?: boolean;
  messageEnabled?: boolean;
  autoProvision: boolean;
  botId?: string; botTokenConfigured?: boolean; appTokenConfigured?: boolean; signingSecretConfigured?: boolean; botSecretConfigured?: boolean;
  loginCallbackUrl?: string;
  revision: number; updatedAt?: string; updatedBy?: string; active?: boolean; policyRevision?: number;
}

export type EnterpriseVerifiedTenant = import("../api/generated/models").EnterpriseVerifiedTenant;

export type EnterpriseMessageChannelState = "disabled" | "connecting" | "connected" | "reconnecting" | "disconnected" | "connection_failed" | "configuration_unavailable";

export type EnterpriseMessageChannelStatus = import("../api/generated/models").EnterpriseMessageChannelStatus;

export interface EnterpriseContentConnection {
  id: string;
	organizationId: string;
	provider: "lark" | "feishu" | "slack";
  workspaceId: string;
  ownerUserId: string;
  externalTenantId?: string;
  grantedScopes: string[];
  status: "active" | "expired" | "revoked";
  expiresAt?: string;
  createdAt: string;
  updatedAt: string;
	revision: number;
}

interface DevelopmentEnvironmentEndpoint {
  host: string;
  port: number;
  scope: "cluster" | "node";
}

type ManagedServiceHealthState = "healthy" | "unhealthy" | "checking" | "unknown";

interface ManagedServiceHealth {
  state: ManagedServiceHealthState;
  checkedAt?: string;
  code?: "probe_failed" | "connection_refused" | "health_endpoint_unavailable" | "protocol_mismatch" | "timeout" | "stale";
}

export type ManagedDevelopmentService = import("../api/generated/models").ManagedDevelopmentServiceDef;

export type DevelopmentEnvironment = Omit<import("../api/generated/models").DevelopmentEnvironmentDef, "agentCliProvisioning" | "agentClis"> & {
	tier?: "companion" | "workstation";
	agentCliProvisioning?: "configured" | "legacy";
	agentClis?: Array<{ cliId: string; state: "available" | "unavailable"; code?: string; generation?: string }>;
};

/** 当前个人开发机与平台受管目标镜像的升级计划。 */
export type DevelopmentEnvironmentUpgradePlan = import("../api/generated/models").DevelopmentEnvironmentUpgradePlanDef;

/** 当前资源规格与服务端筛选的可升配规格；进行中只包含已冻结的目标。 */
export type DevelopmentEnvironmentResourceUpgradePlan = import("../api/generated/models").DevelopmentEnvironmentResourceUpgradePlanDef;

export interface ModelProfile extends Pick<GatewayModel, "supportedProtocols" | "contextWindowTokens" | "maxOutputTokens" | "inputModalities"> {
  /** 当前工作区可用目录内的默认偏好；省略时按兼容性与个人凭据选择。 */
  isDefault?: boolean;
  gatewayId: string;
  gatewayName: string;
  /** 凭据所属网关的地址；旧版本目录未返回时按自定义服务提供指引。 */
  gatewayBaseUrl?: string;
  logicalName: string;
  providerId: string;
  modelId: string;
  protocol: ModelProtocol;
}

export type ModelProtocol = "openai-responses" | "anthropic-messages" | "openai-chat-completions";

export interface AgentRuntimeDescriptor {
  requiresTokenCapacities: boolean;
  runtimeId: string;
  displayName: string;
  adapterPackage: string;
  adapterVersion: string;
  acpProtocolVersion: number;
  agentName: string;
  agentVersion: string;
  modelProtocols: ModelProtocol[];
  // 由运行时目录广告；Console 不按 provider 名称推断原生规划能力。
  workModes?: Array<{ id: AgentWorkMode; name: string }>;
}

export type AgentWorkMode = "default" | "plan";

export interface SessionMessageModel {
 modelRef: ModelRef;
 sessionId: string;
}

export interface ModelRef {
  gatewayId: string;
  model: string;
}

export interface GitConnector {
  id: string;
  name: string;
  provider: "github" | "gitlab";
  baseUrl: string;
  apiBaseUrl: string;
  enabled: boolean;
  revision: number;
}

export interface UserGitCredentialStatus {
  authorizationType?: "oauth" | "token";
  expiresAt?: string;
  needsReauthorization?: boolean;
  connectorId: string;
  configured: boolean;
  revision: number;
  updatedAt?: string;
}

export type GitOAuthConfigStatus = import("../api/generated/models").GitOAuthConfig;

export type GitRemoteRepository = import("../api/generated/models").GitRemoteRepository;

export type ChatRepositoryBinding = import("../api/generated/models").ChatRepositoryBinding;
export type ChatLocalDirectoryBinding = import("../api/generated/models").ChatLocalDirectoryBinding;

export interface GitRemoteBranch {
  name: string;
  protected: boolean;
}

export interface GitRemoteIssue {
  connectorId: string;
  provider: "github" | "gitlab";
  repository: string;
  key: string;
  title: string;
  webUrl: string;
  state: string;
}

export interface SkillDraftFileView {
  path: string;
  kind: "text" | "binary" | "directory";
  content?: string;
  size?: number;
  executable?: boolean;
}

export interface SkillValidationView {
  valid: boolean; version?: string; requiredSecrets?: string[];
  errors: string[];
  warnings: string[];
  bundleSha256?: string;
  size?: number;
}

export interface SkillDraftView {
  createdAt?: string;
  updatedAt?: string;
  updatedBy?: string; updatedByDisplayName?: string; owner?: string; ownerDisplayName?: string;
  ownerUserId?: string;
  workspaceId?: string;
  capabilityId: string;
  name: string;
  displayName: string;
  scope: CapabilityScope;
  revision: number;
  files: SkillDraftFileView[];
  validation?: SkillValidationView;
  source?: { type: "git" | "zip" | "platform"; readonly?: boolean };
}

export interface SkillDraftSummaryView {
  createdAt?: string;
  updatedBy?: string; updatedByDisplayName?: string;
  ownerUserId?: string; ownerDisplayName?: string;
	capabilityId: string;
	name: string;
	displayName: string;
	owner: string;
	scope: CapabilityScope;
	workspaceId?: string;
	revision: number;
	updatedAt: string;
  version?: string; requiredSecrets?: string[];
  unpublished?: boolean;
	source: { type: "zip" | "platform" };
}

export interface SkillSourceView {
  id: string;
  gitServiceId?: string;
  workspaceId?: string;
  scope?: CapabilityScope;
  owner?: string;
  ownerUserId?: string;
  credentialSource?: "anonymous" | "user" | "workspace";
  credentialOwnerUserId?: string;
  includePaths?: string[];
  excludePatterns?: string[];
  pollInterval?: number;
  paused?: boolean;
  revision?: number;
  capabilityId?: string;
  type: "git";
  repository: string;
  ref: string;
  discoveryRoot: string;
  status: string;
  statusLabel?: string;
  lastSyncedAt?: string;
  lastRun?: { published?: number; unchanged?: number; failed?: number };
}

interface SkillReleaseBundleFile {
  path: string;
  kind: "file" | "directory";
  size: number;
  mode: number;
  text: boolean;
  content?: string;
}

export interface SkillReleaseBundle {
  capabilityId: string;
  scope: "public" | "workspace_private";
  workspaceId?: string;
  name: string;
  displayName: string;
  release: CapabilityRelease;
  summary: {
    entryCount: number;
    fileCount: number;
    totalBytes: number;
    sha256: string;
    metadata: {
      name: string;
      description: string;
      version?: string;
    };
  };
  files: SkillReleaseBundleFile[];
}

export interface Project {
  id: string;
  workspaceId: string;
  name: string;
  description?: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
}

export interface PlatformKnowledgeModel {
  id: string;
  gatewayId: string;
  gatewayModel: string;
  displayName: string;
  type: KnowledgeDataPlaneModelType;
  description?: string;
  default: boolean;
  parameters: KnowledgeDataPlaneModelParameters;
  revision: number;
  updatedBy: string;
  updatedAt: string;
}

export type ManagedKnowledgeBase = import("../api/generated/models").PlatformKnowledgeBaseMetadata;

// Document workspace is deliberately document-centric. A Knowledge Base is a
// namespace and authorization boundary; Draft, publish and history live on an
// individual document instead of on the base.
type KnowledgeDocumentKind = "document" | "attachment";
type KnowledgeDocumentSourceKind = DocumentSummarySourceKind;

export type KnowledgeDocumentIndexing = import("../api/generated/models").DocumentIndexing;

export interface KnowledgeDocumentSummary {
  createdBy?: string;
  createdAt?: string;
  id: string;
  knowledgeBaseId: string;
  /** Public directory projection. The HTTP API deliberately omits the persistence path. */
  folderPath?: string;
  /** Legacy JSON-RPC compatibility only; new HTTP responses do not expose this field. */
  path?: string;
  title: string;
  kind: KnowledgeDocumentKind;
  /** Older API fixtures and pre-migration records may omit this field. */
  sourceKind?: KnowledgeDocumentSourceKind;
  contentType?: string;
  revision: number;
  currentRevisionId?: string;
  draftRevision?: number;
  publishedRevisionId?: string;
  draftDirty?: boolean;
  canDownloadRawFile?: boolean;
  indexStatus: string;
  /** Live evidence from the data plane; legacy indexStatus is not proof of synchronization. */
  indexing?: KnowledgeDocumentIndexing;
  updatedBy?: string;
  updatedAt: string;
}

export interface KnowledgeDocumentDetail extends KnowledgeDocumentSummary {
  content: string;
  canManage: boolean;
  canDelete?: boolean;
}

export interface KnowledgeFolder {
  id: string;
  knowledgeBaseId: string;
  path: string;
  revision: number;
  createdBy?: string;
  createdAt: string;
  updatedBy?: string;
  updatedAt: string;
}

export interface KnowledgeDocumentRevision {
  id: string;
  documentId: string;
  revisionNumber: number;
  title: string;
  path?: string;
  content?: string;
  contentType?: string;
  status: "queued" | "parsing" | "embedding" | "indexing" | "ready" | "failed" | "cancelled" | "deleted";
  createdBy?: string;
  createdAt: string;
  publishedBy?: string;
  readyAt?: string;
}

export interface KnowledgeGrant {
  id: string;
  knowledgeBaseId: string;
  granteeType: "workspace";
  workspaceId?: string;
  rawFileDownload: boolean;
  grantedBy: string;
  grantedAt: string;
  revokedBy?: string;
  revokedAt?: string;
}

export type KnowledgeIndexProgress = import("../api/generated/models").KnowledgeIndexProgress;

export interface ManagedKnowledgeBaseDetail {
  knowledgeBase: ManagedKnowledgeBase;
  grants: KnowledgeGrant[];
  canManage: boolean;
  indexProgress?: KnowledgeIndexProgress;
  canDelete?: boolean;
}

export interface KnowledgeSearchHit {
  knowledgeBaseId: string;
  documentRevisionId: string;
  documentId: string;
  chunkId?: string;
  title: string;
  content: string;
  score: number;
  metadata?: Record<string, unknown>;
}

export type ModelIconBrand = import("../api/generated/models").ModelIconBrand;

export type ModelInputModality = "text" | "image";

export interface GatewayModel {
  iconBrand?: ModelIconBrand;
  metadata?: Record<string, unknown>;
  /** 模型偏好的执行 CLI；须与协议和容量兼容。省略时按协议默认选择。 */
  preferredRuntimeId?: string;
  /** 旧记录兼容字段；执行 CLI 由任务或会话选择。 */
  defaultRuntimeId?: string;
  contextWindowTokens?: number;
  maxOutputTokens?: number;
  inputModalities?: ModelInputModality[];
  logicalName: string;
  providerId: string;
  modelId: string;
  /** 旧记录兼容协议；支持能力以 supportedProtocols 为准。 */
  protocol?: ModelProtocol;
  supportedProtocols?: ModelProtocol[];
  baseUrl?: string;
  embeddingDimension?: number;
  pricing: LLMTokenPrices;
}

export interface LLMGatewayDiscoveredModel {
  modelId: string;
  pricing?: LLMTokenPrices;
  contextWindowTokens?: number;
  maxOutputTokens?: number;
  inputModalities?: ModelInputModality[];
  supportedProtocols?: ModelProtocol[];
  supportsEmbeddings?: boolean;
}

export interface LLMTokenPrices { inputUsdPerMillion?: number; outputUsdPerMillion?: number; reasoningUsdPerMillion?: number; cacheReadUsdPerMillion?: number; cacheWriteUsdPerMillion?: number; longContext?: LLMLongContextPrices; }

/** 一次调用的总输入超过 thresholdTokens 时使用的单价；未列出的项沿用基础价。 */
export interface LLMLongContextPrices { thresholdTokens: number; inputUsdPerMillion?: number; outputUsdPerMillion?: number; reasoningUsdPerMillion?: number; cacheReadUsdPerMillion?: number; cacheWriteUsdPerMillion?: number; }

export type GatewayCatalogType = import("../api/generated/models").GatewayCatalogType;

export interface LLMGateway {
  id: string;
  name: string;
  baseUrl: string;
  catalogType?: GatewayCatalogType;
  enabled?: boolean;
  protocols: ModelProtocol[];
  models: GatewayModel[];
  revision: number;
  updatedAt?: string;
}

interface EmbeddingGatewayModel {
  providerId: string;
  modelId: string;
  baseUrl?: string;
  embeddingDimension: number;
}

export interface EmbeddingGateway {
  id: string;
  source?: "builtin" | "custom";
  sourceGatewayId?: string;
  name: string;
  baseUrl: string;
  models: EmbeddingGatewayModel[];
  revision: number;
  updatedAt?: string;
}

export type EmbeddingGatewayOptions = import("../api/generated/models").EmbeddingGatewayOptions;

export interface PlatformEmbeddingCredentialStatus extends PlatformLLMCredentialStatus {
  authMode?: "bearer" | "header";
  headerKey?: string;
}

export interface UserLLMCredentialStatus {
  needsReauthorization?: boolean;
  gatewayId: string;
  source?: "user" | "workspace";
  configured: boolean;
  revision: number;
  updatedAt?: string;
}

export interface PlatformLLMCredentialStatus {
  needsReauthorization?: boolean;
  gatewayId: string;
  configured: boolean;
  revision: number;
  updatedAt?: string;
}

export interface WorkspaceLLMCredentialStatus {
  needsReauthorization?: boolean;
  workspaceId: string;
  gatewayId: string;
  configured: boolean;
  source: "workspace" | "unknown";
  revision: number;
  updatedAt?: string;
}

export interface PlatformAgentModelSelection {
  gatewayId: string;
  model: string;
  revision: number;
  updatedBy: string;
  updatedAt: string;
}

type DeveloperAgentCLIProfileStatus = "available" | "unavailable" | "disabled";

// Platform-owned configuration for a native CLI materialized into a newly
// created Development Environment. It intentionally contains no credential
// material; Workspace is only relevant when the control plane resolves the
// effective Gateway credential at creation time.
export interface DeveloperAgentCLIProfile {
  requiresTokenCapacities: boolean;
  cliId: string;
  displayName: string;
  supportedProtocols: ModelProtocol[];
  enabled: boolean;
  gatewayId?: string;
  model?: string;
  revision: number;
  status: DeveloperAgentCLIProfileStatus;
  statusCode?: string;
}

export type CapabilityKind = "skill" | "mcp";
export type CapabilityScope = "public" | "workspace_private";

export interface CapabilityManifest {
  apiVersion: string;
  kind: CapabilityKind;
  name: string;
  owner: string;
  version: string;
  raw: string;
}

export interface CapabilityRelease {
  version: string;
  sha256: string;
  manifest: CapabilityManifest;
  manifestSha256: string;
  size: number;
  publishedAt: string;
  deprecatedAt?: string;
  yankedAt?: string;
}

interface CapabilityDraftRecord {
  updatedBy?: string;
  blob?: { sha256: string; size: number };
  displayName: string;
  manifest: CapabilityManifest;
  revision: number;
  updatedAt: string;
}

export interface Capability {
  createdAt?: string;
  updatedAt?: string;
  updatedBy?: string; updatedByDisplayName?: string;
  ownerUserId?: string; ownerDisplayName?: string;
  id: string;
  scope: CapabilityScope;
  workspaceId?: string;
  kind: CapabilityKind;
  name: string;
  displayName: string;
  owner: string;
  draft?: CapabilityDraftRecord;
  releases: CapabilityRelease[];
  tags: Record<string, string>;
  tagRevision: number;
}

export type MarketplaceAssetKind = "flow" | "worknode" | "skill" | "mcp" | "agent";
export type MarketplaceVisibility = MarketplaceCreateRequestScope;
export type MarketplaceAssetScope = MarketplaceVisibility;

interface MarketplaceAssetDraft {
  content: unknown;
  revision: number;
  updatedBy: string;
  updatedAt: string;
}

interface MarketplaceAssetRelease {
  id: string;
  assetId: string;
  version: string;
  scope: MarketplaceAssetScope;
  workspaceId?: string;
  content: unknown;
  digest: string;
  notes: string;
  publishedBy: string;
  publishedByDisplayName?: string;
  publishedAt: string;
}

export interface MarketplaceAsset {
  updatedBy?: string; updatedByDisplayName?: string;
  id: string;
  kind: MarketplaceAssetKind;
  name: string;
  displayName: string;
  scope: MarketplaceAssetScope;
  status: "active" | "unpublished";
  /** 服务端派生的只读标识；用户创建的资产省略或为 false。 */
  builtin?: boolean;
  /** 旧 Registry Skill 的只读目录投影，详情使用 Registry 的资源身份。 */
  registryCapabilityId?: string;
  authorUserId: string;
  authorDisplayName?: string;
  originWorkspaceId?: string;
  maintenanceWorkspaceId?: string;
  maintainerUserIds: string[];
  draft?: MarketplaceAssetDraft;
  releases: MarketplaceAssetRelease[];
  latestVersion?: string;
  /** 当前定义与可用快照之间存在尚未完成的变更。 */
  hasDraftChanges?: boolean;
  tagRevision: number;
  revision: number;
  createdAt: string;
  updatedAt: string;
}

export interface TaskEvent {
  seq: number;
  schemaVersion?: number;
  taskId: string;
  type: string;
  workNodeId?: string;
  sessionId?: string;
  message?: string;
  content?: EventContentRef;
  summary?: string;
  toolName?: string;
  toolCallId?: string;
  attempt?: number;
  durationMs?: number;
  inputTokens?: number;
  outputTokens?: number;
  reasoningTokens?: number;
  cacheReadTokens?: number;
  cacheWriteTokens?: number;
  runtime?: string;
  agentName?: string;
  data?: Record<string, unknown>;
  snapshot?: TaskSnapshot;
  at: string;
}

type ObservabilityAvailability = "available" | "partial" | "degraded" | "expired";

export interface ObservabilityTokenUsage { input: number; output: number; unclassified?: number; reasoning: number; cacheRead: number; cacheWrite: number; }
interface ObservabilityCostSummary { available: boolean; status?: "complete" | "partial" | "unknown"; currency?: string; estimatedUsd?: number; calls: number; unknownCalls?: number; }
interface ObservabilityCostBreakdown { available: boolean; status?: "complete" | "partial" | "unknown"; reason?: string; missingPrices?: string[]; source: "catalog_inferred" | "provider_reported" | "unknown"; currency?: string; releaseId?: string; inputUsd?: number; outputUsd?: number; reasoningUsd?: number; cacheReadUsd?: number; cacheWriteUsd?: number; totalUsd?: number; }
export interface ObservabilityStageRollup { workNodeId: string; title: string; status: string; attempt: number; durationMs: number; agentTurns: number; llmCalls: number; toolCalls: number; toolErrors: number; tokens: ObservabilityTokenUsage; cost: ObservabilityCostSummary; failure?: string; }
export interface TaskObservabilityOverview { taskId: string; traceId: string; availability: ObservabilityAvailability; status: string; flowId: string; flowVersion: string; startedAt: string; endedAt?: string; durationMs: number; completedStages: number; failedStages: number; attempts: number; agentTurns: number; llmCalls: number; toolCalls: number; toolErrors: number; tokens: ObservabilityTokenUsage; cost: ObservabilityCostSummary; worknodes: ObservabilityStageRollup[]; warnings: string[]; }
interface ObservabilitySpanEvent { name: string; timestamp?: string; attributes?: Record<string, string>; }
interface ObservabilitySpanLink { traceId: string; spanId: string; attributes?: Record<string, string>; }
export interface ObservabilitySpan { traceId?: string; identitySource?: "otel" | "runtime_projection"; modelCallId?: string; timingStatus?: "complete" | "unknown" | "running" | "invalid"; agentId?: string; agentExecutionId?: string; parentAgentExecutionId?: string; events?: ObservabilitySpanEvent[]; links?: ObservabilitySpanLink[]; id: string; parentId?: string; name: string; status: string; workNodeId?: string; attempt?: number; sessionId?: string; toolCallId?: string; startedAt: string; endedAt?: string; durationMs: number; summary?: string; attributes: Record<string, string>; tokens: ObservabilityTokenUsage; providerId?: string; modelId?: string; cost: ObservabilityCostBreakdown; startSeq?: number; endSeq?: number; }
export interface TaskObservabilityTrace { traceIds?: string[]; taskId: string; traceId: string; availability: ObservabilityAvailability; spans: ObservabilitySpan[]; warnings: string[]; }
interface ObservabilityPoint { attempt?: number; label: string; value: number; workNodeId?: string; }
interface ObservabilitySeries { name: string; unit: string; points: ObservabilityPoint[]; }
interface TaskObservabilityMetrics { taskId: string; traceId: string; availability: ObservabilityAvailability; series: ObservabilitySeries[]; warnings: string[]; }
export interface ObservabilityContentRecord {
  id: string; runId?: string; traceId?: string; spanId?: string; modelCallId?: string; role: "system" | "prompt" | "response" | "tool_request" | "tool_result" | string; source: "platform_system" | "user_prompt" | "assistant_history" | "tool_request" | "tool_result" | "session_transcript" | string;
  messageId?: string; contentType?: string; workNodeId?: string; sessionId?: string; attempt?: number;
  sequence: number; body: string; sizeBytes: number; sha256?: string; truncated: boolean; capturedAt: string;
  workloadKind?: "development_machine" | "workflow" | "serverless_agent_bot" | string; workloadId?: string;
}
export interface TaskObservabilityContent { taskId: string; runId?: string; traceId: string; availability: ObservabilityAvailability; items: ObservabilityContentRecord[]; warnings: string[]; }

type ObservabilityRunAvailability = "available" | "degraded" | "partial" | "expired" | "purged";
export interface ObservabilityRun {
  runId: string; workspaceId: string; taskId: string; projectId?: string; ownerUserId?: string; title: string; repository?: string; flowId?: string; flowVersion?: string;
  workloadKind?: "development_machine" | "workflow" | "serverless_agent_bot" | string; workloadId?: string;
  runtimeId?: string; chatProvider?: string; externalChatId?: string; environmentId?: string; environmentRevision?: number;
  providerId?: string; modelId?: string; status: string; availability: ObservabilityRunAvailability; traceId?: string;
  startedAt: string; endedAt?: string; deletedAt?: string; detailExpiresAt: string; indexExpiresAt: string;
  durationMillis: number; turns: number; toolCalls: number; usageKnown?: boolean; costKnown?: boolean; inputTokens: number; outputTokens: number; unclassifiedTokens?: number; reasoningTokens?: number; cacheReadTokens?: number; cacheWriteTokens?: number; estimatedCostUsd: number;
  purgedAt?: string; purgedByUserId?: string;
}
export interface ObservabilityRunDetail {
  run: ObservabilityRun;
  report: { overview: TaskObservabilityOverview; trace: TaskObservabilityTrace; metrics: TaskObservabilityMetrics; content: TaskObservabilityContent };
  error?: string;
}

export interface EventContentRef {
  id: string;
  size: number;
  sha256: string;
  previewBytes: number;
}

export interface EventContentChunk {
  id: string;
  offset: number;
  data: string;
  nextOffset: number;
  size: number;
  done: boolean;
}

export type StageFileScope = "code" | "artifact";

export interface StageFile {
  path: string;
  name: string;
  size: number;
  digest: string;
  digestAlgorithm: "git-object" | "sha256";
  mediaType: string;
  text: boolean;
}

export interface StageFileList {
  workNodeId: string;
  scope: StageFileScope;
  revision?: string;
  files: StageFile[];
}

export interface StageFileChunk extends StageFile {
  workNodeId: string;
  scope: StageFileScope;
  revision?: string;
  offset: number;
  nextOffset: number;
  dataBase64: string;
  done: boolean;
}

export interface TaskDiffChunk {
  workNodeId: string;
  baseRevision: string;
  revision: string;
  offset: number;
  data: string;
  nextOffset: number;
  done: boolean;
}

export interface WorkNodeDefinitionSpec {
  employee?: { id: string };
  title: string;
  model: string;
  agentRuntime: string;
  skills: string[];
  mcp: string[]; mcpAllowedTools?: Record<string, string[]>;
  allowSubagents: boolean;
  subagents: WorkNodeSubagentSpec[];
  unitGate: string;
  timeout: string;
  prompt: string;
}

export interface WorkNodeSubagentSpec {
  name: string;
  model: string;
  prompt: string;
}

interface WorkNodeDefinitionDraft {
  spec: WorkNodeDefinitionSpec;
  revision: number;
  baseVersion?: string;
  suggestedVersion?: string;
  updatedAt: string;
}

interface WorkNodeDefinitionRelease {
  spec: WorkNodeDefinitionSpec;
  version: string;
  digest: string;
  publishedAt: string;
  notes: string;
}

export interface WorkNodeDefinition {
  createdBy?: string;
  updatedBy?: string;
  createdAt?: string;
  updatedAt?: string;
  scope?: "workspace_private" | "public";
  workspaceId?: string;
  name: string;
  draft?: WorkNodeDefinitionDraft;
  releases: WorkNodeDefinitionRelease[];
  tags: Record<string, string>;
  tagRevision: number;
}

export interface ServerlessFunction {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  flowId: string;
  flowVersion: string;
  repository: string;
  baseBranch: string;
  gatewayId: string;
  model: string;
	runtimeSize?: string;
  enabled: boolean;
  createdBy: string;
  revision: number;
  createdAt: string;
  updatedAt: string;
}

export interface ServerlessTrigger {
  id: string;
  workspaceId: string;
  functionId: string;
  name: string;
  type: "manual" | "http";
  path?: string;
  enabled: boolean;
  createdBy: string;
  revision: number;
  createdAt: string;
  updatedAt: string;
}

export interface ServerlessInvocation {
  id: string;
  workspaceId: string;
  functionId: string;
  triggerId?: string;
  taskId?: string;
  status: string;
  inputs: Record<string, string>;
  failure?: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
}



export * from "./types/chat";

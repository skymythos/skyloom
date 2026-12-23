import type {
  AccountProfile, AgentActionMode, AgentActionModeScope, AgentActionModeSettings, AgentIDELease,
  AgentRuntimeDescriptor, AgentRuntimeInstance, AgentWorkMode, AssistantFeature, AuthIdentity, Capability,
  CapabilityKind, CapabilityScope, ChatActionProposal, ChatAvailableModels, ChatConversation,
  ChatConversationDetail, ChatConversationEvent, ChatConversationTurn, ChatConversationType,
  ChatLocalDirectoryBinding, ChatRepositoryBinding, ChatRoleAgentDispatchResult, ConversationFileChunk,
  ConversationFileList, ConversationFileScope, CustomConnector, CustomConnectorAuthorizationStatus,
  DeveloperAgentCLIProfile, DevelopmentEnvironment, DevelopmentEnvironmentResourceUpgradePlan,
  DevelopmentEnvironmentUpgradePlan, EmbeddingGateway, EmbeddingGatewayOptions, EnterpriseContentConnection,
  EnterpriseMessageChannelStatus, EnterpriseProvider, EnterpriseProviderConfiguration,
  EnterpriseProviderStatus, EventContentChunk, GitConnector, GitOAuthConfigStatus, GitRemoteBranch,
  GitRemoteIssue, GitRemoteRepository, KnowledgeDocumentDetail, KnowledgeDocumentRevision,
  KnowledgeDocumentSummary, KnowledgeFolder, KnowledgeGrant, KnowledgeGraph, KnowledgeSearchHit,
  LLMGateway, LLMGatewayDiscoveredModel, ManagedKnowledgeBase, ManagedKnowledgeBaseDetail,
  ManagedWorkspace, MarketplaceAsset, MarketplaceAssetKind, MarketplaceAssetScope, MarketplaceVisibility,
  MemoryPage, MemoryPageQuery, ModelProfile, ModelRef, ObservabilityRun, ObservabilityRunDetail, Organization,
  PersonalMemory, PersonalMemoryCategory, PersonalMemoryHistoryEntry, PersonalMemoryRecallEvent,
  PlatformAgentModelSelection, PlatformEmbeddingCredentialStatus, PlatformKnowledgeModel,
  PlatformLLMCredentialStatus, PlatformUser, RequirementSource, RoleAgentConversationState,
  RoleAgentExecutionBinding, RoleAgentRecommendation, RoleAgentSession, RuntimeSnapshotRecord,
  ServerlessFunction, ServerlessInvocation, SessionMessageModel, SkillDraftSummaryView, SkillDraftView,
  SkillReleaseBundle, SkillSourceView, StageFile, StageFileChunk, StageFileList, StageFileScope,
  TaskDocument, TaskEvent, TaskObservabilityContent, TaskObservabilityOverview, TaskObservabilityTrace,
  TaskSnapshot, TaskUserQuestion, UserGitCredentialStatus, UserLLMCredentialStatus, WorkItem,
  WorkNodeDefinition, WorkNodeDefinitionSpec, WorkspaceConnectorDefinition, WorkspaceLLMCredentialStatus,
  WorkspaceModelPolicy, WorkspaceResourceState,
} from "./types";
import type {
  ArtifactRuntimeSelection, BrowserFeatureCommand, BrowserFeatureStatus, ChatQuestionDeliverRequest,
  ChatQuestionRespondRequest, ChatSessionFileEditControl, ChatSessionFileEditControlGetParams,
  ChatSessionFileEditReconcileRequest, ChatSessionFileEditRequest, ChatSessionFileEditResult,
  ChatSessionFileEditStatusParams, ChatUserQuestion, DevelopmentEnvironmentMetrics,
  FlowDesignOperation as GeneratedFlowDesignOperation,
  WorkNodeDesignOperation as GeneratedWorkNodeDesignOperation,
} from "../api/generated/models";
import type { ChatConfiguration, ComposerSelection, NativeConfiguration, QueueControl, ThinkingSelection } from "./composer-types";
import type { ContextReport } from "./context-observability";
import type { ContextUsage } from "./context-usage";
import { createRequestId } from "./request-id";
import { currentExecutionEnvironment, type ExecutionEnvironment } from "./execution-environment";
import { withCloudSandboxAutoWakeCore } from "./cloud-sandbox-wake";
import type { OperationAlias } from "../api/operation-map";
import { requestHTTP, requestHTTPEnvelope, subscribeSSE, type HTTPEnvelope } from "./api/http-core";
export { requestHTTP, requestHTTPEnvelope };
import {
  chatActionModeGet, chatConversationList, chatModelListAvailable, chatQuestionDeliver, chatQuestionList,
  chatQuestionRespond, chatRoleAgentDecide, chatRoleAgentLeave, chatRoleAgentState, chatSessionFileEdit,
  chatSessionFileEditControlGet, chatSessionFileEditReconcile, chatSessionFileEditStatus, chatSessionFileRead,
  chatSessionPermission, chatSessionRepositoryChanges, chatSessionRepositoryCloneList,
  chatSessionRepositoryCloneStart, chatSessionRepositoryDiff, chatSidecarSend, sessionComposer,
} from "../api/generated/chat/chat";
import {
  capabilityDelete, capabilityList, capabilityResolve, capabilitySkillDraftDelete,
  capabilitySkillDraftDeleteFile, capabilitySkillDraftGet, capabilitySkillDraftList,
  capabilitySkillDraftSave, capabilitySkillDraftSaveFile, capabilitySkillReleaseGetBundle, capabilitySkillSourceList,
  capabilitySkillSourceSave, capabilitySkillSourceSync,
} from "../api/generated/capability/capability";
import { mapSkillDraft, type RawSkillDraft, type RawSkillDraftSummary } from "./api/skill-draft-api";
export { publishSkillDraft } from "./api/skill-draft-api";
import {
  accountProfileGet, accountProfileSave, adminTeamDeleteUser, adminTeamSetPlatformRole, adminTeamSetUserStatus,
  adminWorkspaceArchive, adminWorkspaceCreate, adminWorkspaceList, adminWorkspaceRestore, organizationCreate,
  organizationList, requirementSourceListAvailable,
} from "../api/generated/identity/identity";
import {
  knowledgeBaseArchive, knowledgeBaseCreate, knowledgeBaseGet, knowledgeBaseGraph, knowledgeBaseSearch,
  knowledgeDocumentArchive, knowledgeDocumentGet, knowledgeDocumentGetRevision, knowledgeDocumentMove,
  knowledgeDocumentRestore, knowledgeDocumentSave, knowledgeFolderArchive, knowledgeFolderCreate,
  knowledgeFolderMove, knowledgeGrantRevoke, knowledgeGrantSave,
} from "../api/generated/knowledge/knowledge";
import { larkChatBindingList } from "../api/generated/lark-integration/lark-integration";
import { marketplaceAssetGet, marketplaceAssetList } from "../api/generated/marketplace/marketplace";
import {
  observabilityRunsGet, observabilityRunsPurge, observabilityRunsResolveTask, observabilityTaskContent,
  observabilityTaskContext, observabilityTaskOverview, observabilityTaskTrace,
} from "../api/generated/observability/observability";
import {
  personalMemoryDelete, personalMemoryGet, personalMemoryHistory, personalMemoryList,
  personalMemoryRecallsList, personalMemoryRestore, personalMemorySave, personalMemorySetState,
} from "../api/generated/personal-memory/personal-memory";
import {
  customConnectorList, customConnectorStatus, developerAgentCLIProfilesConfigure,
  developerAgentCLIProfilesList, embeddingCredentialStatus, embeddingGatewayDiscoverModels,
  embeddingGatewayGet, embeddingGatewayOptions, embeddingGatewayProbe, embeddingGatewaySaveConnection,
  enterpriseConnectionList, enterpriseConnectorActivate, enterpriseConnectorGet,
  enterpriseConnectorMessageStatus, enterpriseConnectorSave, enterpriseConnectorVerifyCredentials,
  experienceResourceList, experienceResourceSave, gitConnectorAdminList, gitConnectorGetIssue,
  gitConnectorResolveRepository, gitConnectorSave, gitOAuthBegin, gitOAuthConfig, gitOAuthConfigSave,
  governanceConnectorList, governanceConnectorSave, governanceModelPolicyList,
  llmAgentModelGet, llmAgentModelSelect, llmGatewayDelete, llmGatewayDiscoverModels, llmGatewayGet,
  llmGatewaySave, platformKnowledgeModelList, platformKnowledgeModelSave, platformLLMCredentialSet,
  platformLLMCredentialStatus, sandboxProviderInstanceSave, sandboxRuntimeGet, sandboxRuntimeOptions,
  sandboxRuntimeSave, userGitCredentialDelete, workspaceLLMCredentialDelete, workspaceLLMCredentialSet,
  workspaceLLMCredentialStatus,
} from "../api/generated/platform-config/platform-config";
import { roleIMIdentityStatus } from "../api/generated/role-im/role-im";
import {
  agentRuntimeCatalog, agentRuntimeGet, agentRuntimeList, developmentEnvironmentArtifactInstall,
  developmentEnvironmentArtifactInstallations, developmentEnvironmentBrowserFeature,
  developmentEnvironmentBrowserFeatureControl, developmentEnvironmentCreate, developmentEnvironmentDelete,
  developmentEnvironmentIdlePolicy, developmentEnvironmentList, developmentEnvironmentMetrics,
  developmentEnvironmentPurge, developmentEnvironmentResourceUpgrade, developmentEnvironmentResourceUpgradePlan,
  developmentEnvironmentRestore, developmentEnvironmentServiceHealthRecheck, developmentEnvironmentStart,
  developmentEnvironmentStop, developmentEnvironmentUpgrade, developmentEnvironmentUpgradePlan,
  serverlessFunctionList, serverlessInvocationList,
} from "../api/generated/runtime-admin/runtime-admin";
import {
  taskCancel, taskDelete, taskDiffRead, taskGetEventContent, taskGetSnapshot, taskPause, taskQuestionList,
  taskQuestionRespond, taskRuntimeSnapshotsList, worknodeFileRead,
} from "../api/generated/task-runtime/task-runtime";
import {
  flowDelete, flowGeneratedGet, flowGet, worknodeDelete, worknodeImportDraft, worknodeSaveDraft,
} from "../api/generated/workflow/workflow";
import { getCurrentIdentity, listEnterpriseProviders } from "./auth-api";
export { getCurrentIdentity, listEnterpriseProviders };
import { LocalizedError } from "./i18n-errors";
import { HTTPClientError, withTraceId } from "./http-error";
export { HTTPClientError };
import type { MessageKey } from "./i18n";

export type ArtifactConfiguration = ArtifactRuntimeSelection;

interface CreateMaaSTaskInput {
  modelSource?: "maas";
  larkConnectionId?: string;
  connectorSelections?: import("./types").TaskConnectorSelection[];
  idempotencyKey: string;
  workspaceId: string;
  projectId?: string;
  title: string;
  flowId: string;
  flowVersion: string;
  gitConnectorId: string;
  repository: string;
  baseBranch: string;
  flowInputs: Record<string, string>;
  documents: TaskDocument[];
  workItems: WorkItem[];
  knowledgeBaseIds?: string[];
  modelRef: ModelRef;
  artifactConfiguration?: ArtifactConfiguration;
  executionTarget?: { kind: "sandbox_pool" } | { kind: "local_machine"; machineId: string };
}

interface CreateSubscriptionTaskFields {
  idempotencyKey: string;
  workspaceId: string;
  title: string;
  modelSource: "subscription";
  modelRef: { model: string };
  runtimeId: "pi" | "codex" | "claude" | "qwen" | "deepseek";
  requirementText: string;
}

type CreateSubscriptionTaskInput = CreateSubscriptionTaskFields & {
  [Field in Exclude<keyof CreateMaaSTaskInput, keyof CreateSubscriptionTaskFields>]?: never;
};

export type CreateTaskInput = CreateMaaSTaskInput | CreateSubscriptionTaskInput;

export async function createTask(input: CreateTaskInput): Promise<string> {
  const result = await requestHTTP<{ taskId: string }>("task.create", { ...input });
  return result.taskId;
}

export interface GeneratedFlowSnapshotView {
  scope: "workspace_private";
  approved: boolean;
  snapshot: { taskId: string; workspaceId: string; revision: number; sha256: string; explanation: string; confidence: number; risk: string; approvalRequired: boolean; worknodes: FlowWorkNodeDefinition[] };
}

export interface FlowDefinitionView {
  createdBy?: string;
  updatedBy?: string;
  createdAt?: string;
  updatedAt?: string;
  scope: "workspace_private" | "public";
  workspaceId: string;
  name: string;
  draft?: { revision: number; baseVersion?: string; suggestedVersion?: string; updatedAt: string; spec: FlowDefinitionSpec };
  releases: Array<{ version: string; digest: string; publishedAt: string; notes: string; spec: FlowDefinitionSpec }>;
  tags: Record<string, string>;
  tagRevision: number;
}

export interface FlowDefinitionSpec {
  title: string;
  description?: string;
  inputs?: Record<string, { type?: string; required?: boolean }>;
  worknodes: FlowWorkNodeDefinition[];
  policy?: Record<string, unknown>;
}

export interface FlowWorkNodeDefinition extends Partial<Pick<WorkNodeDefinitionSpec, "skills" | "mcp" | "mcpAllowedTools">> {
  employee?: { id: string };
  id: string;
  title: string;
  kind?: "template" | "generated";
  template?: { name: string; workspaceId?: string; version?: string; digest?: string };
  prompt?: string;
  model?: string;
  agentRuntime?: string;
  dependsOn?: string[];
  inputs?: string[];
  outputs?: string[];
  promoteChanges?: boolean;
  hooks?: unknown[];
  subagents?: unknown[];
  attemptBudget?: Record<string, unknown>;
  interaction?: Record<string, unknown>;
  environment?: unknown[];
  caches?: unknown[];
}

export interface EmployeeWorkNodeDefinition {
  employeeId: string;
  displayName: string;
  spec: WorkNodeDefinitionSpec;
}

export function getEmployeeWorkNodeDefinition(workspaceId: string, employeeId: string): Promise<EmployeeWorkNodeDefinition> {
  return requestHTTP<EmployeeWorkNodeDefinition>("employeeWorkNodeDefinition", { workspaceId, employeeId });
}

type FlowDesignSource = "human" | "agent_bot";

export type FlowDesignOperation = GeneratedFlowDesignOperation;
export type WorkNodeDesignOperation = GeneratedWorkNodeDesignOperation;

export interface FlowDesignChangeSet {
  changeSetId: string;
  workspaceId: string;
  flowName: string;
  previousRevision: number;
  revision: number;
  source: FlowDesignSource;
  actorId: string;
  risk: "low" | "high";
  appliedOperations: number;
  auditSummary: string;
  definition: FlowDefinitionView;
  replayed: boolean;
}

export interface FlowWorkNodeExtraction {
  extractionId: string;
  workspaceId: string;
  worknodeName: string;
  source: "human";
  actorId: string;
  provenance: { flowName: string; flowRevision: number; nodeId: string; digest: string };
  definition: import("./types").WorkNodeDefinition;
  auditSummary: string;
  replayed: boolean;
}

export async function getGeneratedFlow(workspaceId: string, taskId: string, revision = 1): Promise<GeneratedFlowSnapshotView> { return (await flowGeneratedGet({ workspaceId, taskId, revision })).data as unknown as GeneratedFlowSnapshotView; }
export function listFlowDefinitions(workspaceId: string): Promise<FlowDefinitionView[]> { return listAllPages<FlowDefinitionView>("flow.list", { workspaceId }); }
export async function getFlowDefinition(workspaceId: string, name: string): Promise<FlowDefinitionView> { return (await flowGet({ workspaceId, name })).data as unknown as FlowDefinitionView; }

export async function deleteFlowDefinition(input: { workspaceId: string; name: string; expectedDraftRevision: number; expectedTagRevision: number }): Promise<void> { await flowDelete(input); }

export interface ArtifactDraftImportResult<T> {
  definition: T;
  suggestedVersion: string;
  missingDependencies: string[];
}

export function importFlowArtifact(workspaceId: string, yaml: string, expectedRevision = 0, options?: { expectedName?: string; baseVersion?: string; scope?: "workspace_private" | "public" }): Promise<ArtifactDraftImportResult<FlowDefinitionView>> {
  return requestHTTP<ArtifactDraftImportResult<FlowDefinitionView>>("flow.importDraft", { workspaceId, yaml, expectedRevision, ...options });
}

export function applyFlowDesignChanges(input: {
  workspaceId: string;
  name: string;
  baseRevision: number;
  idempotencyKey: string;
  confirmHighRisk?: boolean;
  operations: FlowDesignOperation[];
}): Promise<FlowDesignChangeSet> {
  // Browser-originated design mutations are always attributed by the server to
  // the authenticated human. The strict request DTO must not carry an actor source.
  return requestHTTP<FlowDesignChangeSet>("flow.design.applyChanges", input);
}

export function applyWorkNodeDesignChanges(input: {
  workspaceId: string;
  name: string;
  baseRevision: number;
  idempotencyKey: string;
  confirmHighRisk?: boolean;
  operations: WorkNodeDesignOperation[];
}): Promise<{ changeSetId: string; revision: number; auditSummary: string; definition: WorkNodeDefinition }> {
  return requestHTTP("worknode.design.applyChanges", input);
}

export function extractFlowWorkNode(input: {
  workspaceId: string;
  flowName: string;
  baseRevision: number;
  nodeId: string;
  worknodeName: string;
  idempotencyKey: string;
}): Promise<FlowWorkNodeExtraction> {
  return requestHTTP<FlowWorkNodeExtraction>("flow.worknode.extract", input);
}

export async function retryTaskCreation(workspaceId: string, taskId: string): Promise<void> { await requestHTTP<{ retried: boolean }>("task.creation.retry", { workspaceId, taskId }); }
export async function deleteTask(workspaceId: string, taskId: string): Promise<void> { await taskDelete({ workspaceId, taskId }); }
export async function pauseTask(workspaceId: string, taskId: string): Promise<void> { await taskPause({ workspaceId, taskId }); }
export async function cancelTask(workspaceId: string, taskId: string, reason: string): Promise<void> { await taskCancel({ workspaceId, taskId, reason }); }

export async function listTasks(workspaceId: string): Promise<TaskSnapshot[]> {
  const snapshots = await listAllPages<TaskSnapshot>("task.list", { workspaceId });
  return snapshots.map(normalizeTaskSnapshot);
}

export async function listAgentRuntimes(workspaceId: string): Promise<AgentRuntimeInstance[]> { return (await agentRuntimeList({ workspaceId })).data as unknown as AgentRuntimeInstance[]; }
export async function getAgentRuntime(workspaceId: string, taskId: string): Promise<AgentRuntimeInstance> { return (await agentRuntimeGet({ workspaceId, taskId })).data as unknown as AgentRuntimeInstance; }

export async function createSandboxAccess(workspaceId: string, taskId: string, app: "agent" | "terminal" | "session-terminal", target?: { workNodeId: string; attempt: number }): Promise<{ url: string; expiresAt: string }> {
  return requestHTTP("sandboxAccess.issue", {
    workspaceId,
    taskId,
    app,
    ...(target ? { workNodeId: target.workNodeId, attempt: String(target.attempt) } : {}),
  });
}

export async function listDevelopmentEnvironments(): Promise<DevelopmentEnvironment[]> { return (await developmentEnvironmentList()).data as unknown as DevelopmentEnvironment[]; }
export async function createDevelopmentEnvironment(input: { actionId?: string; name: string; size: string; tier?: "companion" | "workstation"; imageTemplateId: string; idleTimeoutMinutes: number | null; artifactConfiguration?: ArtifactConfiguration; configurationWorkspaceId?: string }): Promise<DevelopmentEnvironment> { return (await developmentEnvironmentCreate(input as Parameters<typeof developmentEnvironmentCreate>[0])).data as unknown as DevelopmentEnvironment; }
export async function deleteDevelopmentEnvironment(id: string): Promise<DevelopmentEnvironment> { return (await developmentEnvironmentDelete({ id })).data as unknown as DevelopmentEnvironment; }
export async function startDevelopmentEnvironment(id: string): Promise<DevelopmentEnvironment> { return (await developmentEnvironmentStart({ id })).data as unknown as DevelopmentEnvironment; }
export async function stopDevelopmentEnvironment(id: string): Promise<DevelopmentEnvironment> { return (await developmentEnvironmentStop({ id })).data as unknown as DevelopmentEnvironment; }
export async function getDevelopmentEnvironmentUpgradePlan(): Promise<DevelopmentEnvironmentUpgradePlan> { return (await developmentEnvironmentUpgradePlan()).data as unknown as DevelopmentEnvironmentUpgradePlan; }
export async function upgradeDevelopmentEnvironment(id: string, targetImage: string, targetRevision: string): Promise<DevelopmentEnvironment> { return (await developmentEnvironmentUpgrade({ id, targetImage, targetRevision })).data as unknown as DevelopmentEnvironment; }
export async function getDevelopmentEnvironmentResourceUpgradePlan(): Promise<DevelopmentEnvironmentResourceUpgradePlan> { return (await developmentEnvironmentResourceUpgradePlan()).data as unknown as DevelopmentEnvironmentResourceUpgradePlan; }
export async function upgradeDevelopmentEnvironmentResources(id: string, size: string, expectedRevision: number): Promise<DevelopmentEnvironment> { return (await developmentEnvironmentResourceUpgrade({ id, size, expectedRevision })).data as unknown as DevelopmentEnvironment; }
export async function restoreDevelopmentEnvironment(id: string): Promise<DevelopmentEnvironment> { return (await developmentEnvironmentRestore({ id })).data as unknown as DevelopmentEnvironment; }
export async function purgeDevelopmentEnvironment(id: string, confirmation: string): Promise<void> { await developmentEnvironmentPurge({ id, confirmation }); }
export async function setDevelopmentEnvironmentIdlePolicy(id: string, idleTimeoutMinutes: number | null): Promise<DevelopmentEnvironment> { return (await developmentEnvironmentIdlePolicy({ id, idleTimeoutMinutes })).data as unknown as DevelopmentEnvironment; }
export async function recheckDevelopmentEnvironmentServices(id: string): Promise<DevelopmentEnvironment> { return (await developmentEnvironmentServiceHealthRecheck({ id })).data as unknown as DevelopmentEnvironment; }

export async function listServerlessFunctions(workspaceId: string): Promise<ServerlessFunction[]> { return (await serverlessFunctionList({ workspaceId })).data as unknown as ServerlessFunction[]; }
export async function listServerlessInvocations(workspaceId: string): Promise<ServerlessInvocation[]> { return (await serverlessInvocationList({ workspaceId })).data as unknown as ServerlessInvocation[]; }
export async function listChatConversations(workspaceId: string, conversationType?: ChatConversationType): Promise<ChatConversation[]> { return (await chatConversationList({ workspaceId, conversationType })).data as unknown as ChatConversation[]; }

export async function getChatConversation(workspaceId: string, conversationId: string, environment?: ExecutionEnvironment, history?: import("./types").ChatConversationHistoryQuery, signal?: AbortSignal): Promise<ChatConversationDetail> {
  const params = history ? { workspaceId, conversationId, limit: history.limit, beforeOrdinal: history.before?.ordinal, beforeMessageId: history.before?.id, messageId: history.messageId, turnId: history.turnId } : { workspaceId, conversationId };
  return (await requestHTTPEnvelope<ChatConversationDetail>(history ? "chat.conversation.page" : "chat.conversation.get", params, signal, environment)).data;
}

/** 固定throughCursor补读历史；返回的nextCursor不能用作实时SSE的after。 */
export async function getChatEventHistory(workspaceId: string, conversationId: string, query: import("./types").ChatConversationEventHistoryQuery, environment?: ExecutionEnvironment, signal?: AbortSignal): Promise<import("./types").ChatConversationEventHistoryPage> {
  if (query.turnIds && query.turnIds.length === 0) throw new HTTPClientError(0, "request.contract_mismatch", "Event history turnIds must be omitted or contain at least one turn");
  return (await requestHTTPEnvelope<import("./types").ChatConversationEventHistoryPage>("chat.conversation.eventHistory", { workspaceId, conversationId, ...query }, signal, environment)).data;
}

export type AgentUserQuestionRecord = ChatUserQuestion;
export async function listChatQuestions(workspaceId: string, conversationId: string): Promise<AgentUserQuestionRecord[]> { return (await chatQuestionList({ workspaceId, conversationId })).data; }
export async function respondChatQuestion(input: ChatQuestionRespondRequest & { idempotencyKey: string }): Promise<void> { const { idempotencyKey, ...body } = input; await chatQuestionRespond(body, { headers: { "Idempotency-Key": idempotencyKey } }); }
export async function deliverChatQuestion(input: ChatQuestionDeliverRequest & { idempotencyKey: string }): Promise<void> { const { idempotencyKey, ...body } = input; await chatQuestionDeliver(body, { headers: { "Idempotency-Key": idempotencyKey } }); }

export function prepareChatConversation(workspaceId: string, idempotencyKey: string, runtimeId?: string, projectId?: string, environment?: ExecutionEnvironment, repositories?: ChatRepositoryBinding[], projectRole?: "main" | "discussion", localDirectories?: ChatLocalDirectoryBinding[], actionMode?: AgentActionMode): Promise<ChatConversationDetail> {
  return requestHTTP<ChatConversationDetail>("chat.conversation.prepare", { workspaceId, runtimeId, projectId, idempotencyKey, repositories, localDirectories, projectRole, ...(actionMode ? { actionMode } : {}) }, environment);
}

export async function getRoleIMIdentityStatus(workspaceId: string): Promise<{ bound: boolean }> {
  return (await roleIMIdentityStatus({ workspaceId })).data;
}

function withCloudSandboxWake<T>(run: () => Promise<T>, options?: { environment?: ExecutionEnvironment; workspaceId?: string }): Promise<T> {
  return withCloudSandboxAutoWakeCore(run, {
    listDevelopmentEnvironments,
    createDevelopmentEnvironment,
    startDevelopmentEnvironment,
    getSandboxRuntimeOptions,
  }, options);
}

export function renameChatConversation(workspaceId: string, conversationId: string, title: string, environment?: ExecutionEnvironment): Promise<ChatConversation> {
	return withCloudSandboxWake(() => requestHTTP<ChatConversation>("chat.conversation.rename", { workspaceId, conversationId, title }, environment), { environment, workspaceId });
}

export function deleteChatConversation(workspaceId: string, conversationId: string, environment?: ExecutionEnvironment): Promise<{ deleted: boolean }> {
	return withCloudSandboxWake(() => requestHTTP<{ deleted: boolean }>("chat.conversation.delete", { workspaceId, conversationId }, environment), { environment, workspaceId });
}

export async function listManagedRoleModels(workspaceId: string): Promise<ChatAvailableModels> {
  return (await chatModelListAvailable({ workspaceId, conversationType: "assistant_chat", purpose: "managed_role" })).data as unknown as ChatAvailableModels;
}

export async function listChatModels(workspaceId: string, conversationType: ChatConversationType, runtimeId?: string): Promise<ChatAvailableModels> {
  return (await chatModelListAvailable({ workspaceId, conversationType, ...(runtimeId !== undefined ? { runtimeId } : {}) })).data as unknown as ChatAvailableModels;
}

export function sendChatMessage(workspaceId: string, text: string, conversationId: string | undefined, idempotencyKey: string, designSession?: { assetKind: "flow" | "worknode"; assetName: string; baseRevision: number }, actionMode?: AgentActionMode, conversationType: ChatConversationType = "agent_session", skillReferences?: Array<{ capabilityId: string; releaseVersion: string }>, questionResponse?: { turnId: string; questionId: string; action: "accept" | "decline" | "cancel"; answer?: string }, modelRef?: ModelRef, retryTurnId?: string, runtimeId?: string, workMode?: AgentWorkMode, assistantFeature?: AssistantFeature, projectId?: string, environment?: ExecutionEnvironment, employeeId?: string, thinking?: ThinkingSelection, mcpSelection?: ComposerSelection["mcpSelection"], projectRole?: "main" | "discussion", referencedMessageId?: string, modelSource?: "maas" | "subscription"): Promise<ChatConversationDetail> {
	// 已有员工协作由服务端沿用绑定角色，页面的 main 标记不能覆盖原会话角色。
	return requestHTTP<ChatConversationDetail>(Boolean(conversationId) && projectRole === "main" && !employeeId && !retryTurnId && !questionResponse ? "chat.mainInput.send" : "chat.send", { workspaceId, conversationId, text, idempotencyKey, designSession, actionMode, conversationType, skillReferences, questionResponse, modelRef: modelSource === "subscription" && modelRef ? { model: modelRef.model } : modelRef, modelSource, retryTurnId, runtimeId, workMode, assistantFeature, projectId, employeeId, thinking, mcpSelection, projectRole: employeeId && conversationId ? undefined : projectRole, referencedMessageId }, environment);
}

export async function dispatchRoleAgent(input: {
  workspaceId: string;
  conversationId: string;
  employeeId?: string;
  agentAssetId?: string;
  releaseVersion?: string;
  instruction: string;
  actionMode?: AgentActionMode;
  sessionId?: string;
  workIntent?: "discussion" | "assignment" | "change";
  expectedRequirementRevision?: number;
  idempotencyKey: string;
}): Promise<ChatRoleAgentDispatchResult> {
  return requestHTTP<ChatRoleAgentDispatchResult>("chat.roleAgent.dispatch", input);
}

export function resolveChatSessionPermission(input: { workspaceId: string; conversationId: string; turnId: string; requestId: string; optionId: string }): Promise<void> {
  return chatSessionPermission(input).then(() => undefined);
}

export type SidecarChatMessage = { content?: import("./chat-message-content").ChatContentPart[]; contentRevision?: number; role: "user" | "assistant"; text: string };
export type SidecarChatRequest = {
  workspaceId: string;
  parentConversationId: string;
  parentMessageId: string;
  messages: SidecarChatMessage[];
  text: string;
  modelRef?: ModelRef;
};
export type SidecarChatResponse = {
  content?: import("./chat-message-content").ChatContentPart[];
  contentRevision?: number;
  text?: string;
  contextUsage?: ContextUsage;
};
export async function sendSidecarChat(request: SidecarChatRequest, signal: AbortSignal): Promise<SidecarChatResponse> {
  return (await chatSidecarSend(request as Parameters<typeof chatSidecarSend>[0], { signal })).data as unknown as SidecarChatResponse;
}

export function cleanChatContext(workspaceId: string, conversationId: string, idempotencyKey?: string, environment?: ExecutionEnvironment): Promise<ChatConversationDetail> {
	const key = idempotencyKey ?? createRequestId();
	return withCloudSandboxWake(() => requestHTTP<ChatConversationDetail>("chat.context.clean" as OperationAlias, { workspaceId, conversationId, idempotencyKey: key }, environment), { environment, workspaceId });
}

export function forkChatConversation(workspaceId: string, conversationId: string, messageId: string, idempotencyKey: string, options?: { excludeTarget?: boolean }): Promise<ChatConversationDetail> {
	return withCloudSandboxWake(() => requestHTTP<ChatConversationDetail>("chat.conversation.fork" as OperationAlias, { workspaceId, conversationId, messageId, idempotencyKey, ...(options?.excludeTarget ? { excludeTarget: true } : {}) }), { workspaceId });
}

export function updateQueuedChatMessage(workspaceId: string, conversationId: string, turnId: string, text: string, expectedRevision: number, environment?: ExecutionEnvironment): Promise<ChatConversationTurn> {
	return requestHTTP<ChatConversationTurn>("chat.queue.message" as OperationAlias, { workspaceId, conversationId, turnId, text, expectedRevision }, environment);
}

export async function getChatActionModeSettings(workspaceId: string, conversationId?: string): Promise<AgentActionModeSettings> { return (await chatActionModeGet({ workspaceId, conversationId })).data as unknown as AgentActionModeSettings; }

export function updateChatActionMode(input: { workspaceId: string; conversationId?: string; scope: AgentActionModeScope; mode: AgentActionMode; expectedRevision: number }): Promise<AgentActionModeSettings> {
	return requestHTTP<AgentActionModeSettings>("chat.actionMode.update", input);
}

export function decideChatProposal(workspaceId: string, proposalId: string, decision: "approve" | "reject", expectedRevision: number, idempotencyKey: string, environment?: ExecutionEnvironment): Promise<ChatActionProposal> {
	return requestHTTP<ChatActionProposal>("chat.proposal.decide", { workspaceId, proposalId, decision, expectedRevision, idempotencyKey }, environment);
}

export function completeChatActionForm(workspaceId: string, proposalId: string, expectedRevision: number, idempotencyKey: string, result: import("./platform-resource-draft").PlatformResourceResult | { resourceKind: "development_environment" | "employee_definition" | "skybot_schedule"; resourceId: string; link: string } | { resourceKind: "employee_draft"; resourceId: string; link?: never }, environment?: ExecutionEnvironment): Promise<ChatActionProposal> {
	return requestHTTP<ChatActionProposal>("chat.actionForm.complete", { workspaceId, proposalId, expectedRevision, idempotencyKey, result }, environment);
}

export function stopProjectMainInput(workspaceId: string, conversationId: string, turnId: string, expectedRevision: number, environment?: ExecutionEnvironment): Promise<ChatConversationDetail> {
  return requestHTTP<ChatConversationDetail>("chat.mainInput.stop", { workspaceId, conversationId, turnId, expectedRevision }, environment);
}

export function cancelChatTurn(workspaceId: string, conversationId: string, turnId: string, expectedRevision: number, environment?: ExecutionEnvironment, collaboration?: { rootId: string; revision: number }): Promise<{ turn: ChatConversationTurn; event: ChatConversationEvent }> {
	return requestHTTP<{ turn: ChatConversationTurn; event: ChatConversationEvent }>("chat.turn.cancel", { workspaceId, conversationId, turnId, expectedRevision, collaborationRootId: collaboration?.rootId, collaborationRevision: collaboration?.revision }, environment);
}

export function listChatSessionFiles(workspaceId: string, conversationId: string, scope: ConversationFileScope, environment?: ExecutionEnvironment): Promise<ConversationFileList> {
	return requestHTTP<ConversationFileList>("chat.sessionFiles.list", { workspaceId, conversationId, scope }, environment);
}

export async function getSessionFileEditControl(params: ChatSessionFileEditControlGetParams): Promise<ChatSessionFileEditControl> {
  return (await chatSessionFileEditControlGet(params)).data;
}

export async function editChatSessionFile(value: ChatSessionFileEditRequest): Promise<ChatSessionFileEditResult> {
  return (await chatSessionFileEdit(value, { headers: { "Idempotency-Key": value.requestId } })).data;
}

export async function getSessionFileEditStatus(params: ChatSessionFileEditStatusParams): Promise<ChatSessionFileEditResult> {
  return (await chatSessionFileEditStatus(params)).data;
}

export async function reconcileSessionFileEdit(value: ChatSessionFileEditReconcileRequest): Promise<ChatSessionFileEditResult> {
  return (await chatSessionFileEditReconcile(value, { headers: { "Idempotency-Key": value.requestId } })).data;
}

export async function readChatSessionFile(workspaceId: string, conversationId: string, scope: ConversationFileScope, path: string, offset = 0, limit = 256 << 10): Promise<ConversationFileChunk> {
  return (await chatSessionFileRead({ workspaceId, conversationId, scope, path, offset, limit })).data as unknown as ConversationFileChunk;
}
export async function getRoleAgentState(workspaceId: string, conversationId: string): Promise<RoleAgentConversationState> { return (await chatRoleAgentState({ workspaceId, conversationId })).data as unknown as RoleAgentConversationState; }

export function recommendRoleAgent(workspaceId: string, conversationId: string, assetId: string, releaseVersion: string | undefined, reason: string, idempotencyKey: string): Promise<RoleAgentRecommendation> {
	return requestHTTP<RoleAgentRecommendation>("chat.roleAgent.recommend", { workspaceId, conversationId, assetId, releaseVersion, reason, idempotencyKey });
}

export async function decideRoleAgent(workspaceId: string, conversationId: string, recommendationId: string, decision: "confirmed" | "dismissed", expectedRevision: number, artifactConfiguration?: ArtifactConfiguration, executionBinding?: RoleAgentExecutionBinding): Promise<{ recommendation: RoleAgentRecommendation; session?: RoleAgentSession }> {
  return (await chatRoleAgentDecide({ workspaceId, conversationId, recommendationId, decision, expectedRevision, ...(artifactConfiguration ? { artifactConfiguration } : {}), ...(executionBinding ? { executionBinding } : {}) } as Parameters<typeof chatRoleAgentDecide>[0])).data as unknown as { recommendation: RoleAgentRecommendation; session?: RoleAgentSession };
}

export async function leaveRoleAgent(workspaceId: string, conversationId: string, sessionId: string, expectedRevision: number): Promise<RoleAgentSession> {
  return (await chatRoleAgentLeave({ workspaceId, conversationId, sessionId, expectedRevision })).data as unknown as RoleAgentSession;
}

export function subscribeToChat(
  workspaceId: string,
  conversationId: string,
  afterCursor: number,
  onEvent: (event: ChatConversationEvent) => void,
  onError: (error: unknown) => void,
  onConnectionChange?: (connected: boolean) => void,
  environment?: ExecutionEnvironment,
): () => void {
  return subscribeSSE({
    path: "/api/v1/chat/events",
    query: { workspaceId, conversationId, ...(environment?.kind === "machine" ? { machineId: environment.machineId } : {}) },
    initialCursor: afterCursor,
    cursorOf: (event: ChatConversationEvent) => event.cursor,
    onEvent,
    onError,
    onConnectionChange,
  });
}

export async function listWorkspaceModelPolicies(workspaceId: string): Promise<WorkspaceModelPolicy[]> { return (await governanceModelPolicyList({ workspaceId })).data as unknown as WorkspaceModelPolicy[]; }
export function saveWorkspaceModelPolicy(input: { workspaceId: string; modelKey: string; enabled: boolean; monthlyTokenLimit: number; monthlyCostLimitUsd: number; expectedRevision: number }): Promise<WorkspaceModelPolicy> {
  const { workspaceId, modelKey, enabled, monthlyTokenLimit, monthlyCostLimitUsd, expectedRevision } = input;
  return requestHTTP("governance.modelPolicy.save", { workspaceId, modelKey, enabled, monthlyTokenLimit, monthlyCostLimitUsd, expectedRevision });
}
export async function listWorkspaceConnectorDefinitions(workspaceId: string): Promise<WorkspaceConnectorDefinition[]> { return (await governanceConnectorList({ workspaceId })).data as unknown as WorkspaceConnectorDefinition[]; }
export async function saveWorkspaceConnectorDefinition(input: { connector: Omit<WorkspaceConnectorDefinition, "revision" | "updatedBy" | "updatedAt">; expectedRevision: number }): Promise<WorkspaceConnectorDefinition> {
  return (await governanceConnectorSave(input as unknown as Parameters<typeof governanceConnectorSave>[0])).data as unknown as WorkspaceConnectorDefinition;
}
export async function listCustomConnectors(workspaceId: string): Promise<CustomConnector[]> { return (await customConnectorList({ workspaceId })).data as unknown as CustomConnector[]; }
export function beginCustomConnectorAuthorization(input: { workspaceId: string; connectorId: string; returnTo: string }): Promise<{ url: string; expiresAt: string }> {
	return requestHTTP("user.customConnector.begin", input);
}
export async function getCustomConnectorAuthorizations(workspaceId: string): Promise<CustomConnectorAuthorizationStatus[]> { return (await customConnectorStatus({ workspaceId })).data as unknown as CustomConnectorAuthorizationStatus[]; }
export function revokeCustomConnectorAuthorization(workspaceId: string, connectorId: string, expectedRevision: number): Promise<CustomConnectorAuthorizationStatus> {
	return requestHTTP("user.customConnector.revoke", { workspaceId, connectorId, expectedRevision });
}

export function developmentEnvironmentTerminalURL(workspaceId: string, id: string): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/development-environments/${encodeURIComponent(id)}/terminal/`;
}

export async function getTaskObservabilityOverview(workspaceId: string, taskId: string): Promise<TaskObservabilityOverview> { return (await observabilityTaskOverview({ workspaceId, taskId })).data as unknown as TaskObservabilityOverview; }
export async function getTaskObservabilityTrace(workspaceId: string, taskId: string): Promise<TaskObservabilityTrace> { return (await observabilityTaskTrace({ workspaceId, taskId })).data as unknown as TaskObservabilityTrace; }
export async function getTaskObservabilityContent(workspaceId: string, taskId: string): Promise<TaskObservabilityContent> { return (await observabilityTaskContent({ workspaceId, taskId, reveal: true })).data as unknown as TaskObservabilityContent; }
export async function getTaskObservabilityContext(workspaceId: string, taskId: string, options: { workNodeId?: string; attempt?: number; limit?: number; offset?: number } = {}): Promise<ContextReport> {
  const report = (await observabilityTaskContext({
    workspaceId, taskId,
    ...(options.workNodeId ? { workNodeId: options.workNodeId } : {}), ...(options.attempt ? { attempt: options.attempt } : {}),
    ...(options.limit ? { limit: options.limit } : {}), ...(options.offset ? { offset: options.offset } : {}),
  })).data as unknown as ContextReport;
  return { ...report, requests: (report.requests ?? []).map((request) => ({ ...request, breakdown: request.breakdown ?? [] })) };
}

export function listObservabilityRuns(workspaceId: string): Promise<ObservabilityRun[]> { return requestHTTP<ObservabilityRun[]>("observability.runs.list", { workspaceId }); }
export async function getObservabilityRun(workspaceId: string, runId: string): Promise<ObservabilityRunDetail> { return (await observabilityRunsGet({ workspaceId, runId })).data as unknown as ObservabilityRunDetail; }
export async function resolveObservabilityRunByTask(workspaceId: string, taskId: string): Promise<ObservabilityRun> { return (await observabilityRunsResolveTask({ workspaceId, taskId })).data as unknown as ObservabilityRun; }
export async function purgeObservabilityRun(workspaceId: string, runId: string): Promise<void> { await observabilityRunsPurge({ workspaceId, runId }); }
export async function getAccountProfile(): Promise<AccountProfile> { return (await accountProfileGet()).data as unknown as AccountProfile; }
type AccountProfileInput = Pick<AccountProfile, "displayName" | "title" | "department" | "employeeId" | "manager" | "timezone" | "gitCloneTimeoutMinutes" | "language" | "theme" | "chatDetailMode" | "taskNotifications" | "approvalNotifications">;
export async function saveAccountProfile(input: { profile: AccountProfileInput; expectedRevision: number; expectedUserRevision: number }): Promise<AccountProfile> {
  const { profile: p } = input;
  return (await accountProfileSave({
    profile: {
      displayName: p.displayName, title: p.title, department: p.department, employeeId: p.employeeId, manager: p.manager, timezone: p.timezone,
      ...(p.gitCloneTimeoutMinutes !== undefined ? { gitCloneTimeoutMinutes: p.gitCloneTimeoutMinutes } : {}),
      language: p.language, theme: p.theme,
      ...(p.chatDetailMode !== undefined ? { chatDetailMode: p.chatDetailMode } : {}),
      taskNotifications: p.taskNotifications, approvalNotifications: p.approvalNotifications,
    },
    expectedRevision: input.expectedRevision,
    expectedUserRevision: input.expectedUserRevision,
  })).data as unknown as AccountProfile;
}
export async function listWorkspaceResourceStates(workspaceId: string, kind: string): Promise<WorkspaceResourceState[]> { return (await experienceResourceList({ workspaceId, kind })).data as unknown as WorkspaceResourceState[]; }
export async function saveWorkspaceResourceState(input: { workspaceId: string; kind: string; resourceId: string; favorite: boolean; installed: boolean; markOpened: boolean; expectedRevision: number }): Promise<WorkspaceResourceState> { return (await experienceResourceSave(input as Parameters<typeof experienceResourceSave>[0])).data as unknown as WorkspaceResourceState; }
export async function listOrganizations(): Promise<Organization[]> { return (await organizationList()).data as unknown as Organization[]; }
export async function createOrganization(input: { slug: string; name: string; firstAdminId?: string }): Promise<Organization> { return (await organizationCreate(input)).data as unknown as Organization; }
export async function listManagedWorkspaces(): Promise<ManagedWorkspace[]> { return (await adminWorkspaceList()).data as unknown as ManagedWorkspace[]; }
export async function createManagedWorkspace(input: { organizationId: string; name: string; region: string }): Promise<ManagedWorkspace> { return (await adminWorkspaceCreate(input)).data as unknown as ManagedWorkspace; }
export async function archiveManagedWorkspace(workspaceId: string, expectedRevision: number): Promise<ManagedWorkspace> { return (await adminWorkspaceArchive({ workspaceId, expectedRevision })).data as unknown as ManagedWorkspace; }
export async function restoreManagedWorkspace(workspaceId: string, expectedRevision: number): Promise<ManagedWorkspace> { return (await adminWorkspaceRestore({ workspaceId, expectedRevision })).data as unknown as ManagedWorkspace; }
export function listPlatformUsers(): Promise<PlatformUser[]> { return listAllPages<PlatformUser>("admin.team.list", {}); }
export async function setPlatformUserRole(userId: string, platformRole: PlatformUser["platformRole"]): Promise<void> { await adminTeamSetPlatformRole({ userId, platformRole }); }
/** 删除平台账户并撤销全部成员关系；历史业务记录保留，不能通过启用恢复。 */
export async function deletePlatformUser(userId: string): Promise<void> { await adminTeamDeleteUser({ userId }); }
export async function setPlatformUserStatus(userId: string, status: PlatformUser["status"]): Promise<void> { await adminTeamSetUserStatus({ userId, status }); }
export async function listPlatformKnowledgeModels(): Promise<PlatformKnowledgeModel[]> { return (await platformKnowledgeModelList()).data as unknown as PlatformKnowledgeModel[]; }
export async function savePlatformKnowledgeModel(input: { id?: string; gatewayId: string; gatewayModel: string; displayName: string; type: PlatformKnowledgeModel["type"]; description?: string; default?: boolean; parameters: PlatformKnowledgeModel["parameters"]; expectedRevision: number }): Promise<PlatformKnowledgeModel> {
  return (await platformKnowledgeModelSave(input as unknown as Parameters<typeof platformKnowledgeModelSave>[0])).data as unknown as PlatformKnowledgeModel;
}
export async function getEnterpriseProviderConfiguration(provider: EnterpriseProvider = "lark", organizationId = ""): Promise<EnterpriseProviderConfiguration> { return (await enterpriseConnectorGet({ provider, organizationId })).data as unknown as EnterpriseProviderConfiguration; }
export async function saveEnterpriseProviderConfiguration(input: {
  provider: EnterpriseProvider; organizationId: string; region: "feishu" | "lark" | "global" | "china"; appId: string; externalTenantId: string;
  appSecret?: string; publicBaseUrl: string; loginEnabled: boolean; contentEnabled: boolean; larkCLIEnabled?: boolean; messageEnabled?: boolean;
  autoProvision: boolean; expectedRevision: number;
}): Promise<EnterpriseProviderConfiguration> {
  return (await enterpriseConnectorSave(input)).data as unknown as EnterpriseProviderConfiguration;
}
export async function getEnterpriseMessageChannelStatus(organizationId: string, provider: "lark" | "feishu" | "slack"): Promise<EnterpriseMessageChannelStatus> { return (await enterpriseConnectorMessageStatus({ organizationId, provider })).data as unknown as EnterpriseMessageChannelStatus; }
export async function activateEnterpriseProvider(organizationId: string, provider: EnterpriseProvider, expectedRevision: number): Promise<{ organizationId: string; activeProvider: string; revision: number }> {
  return (await enterpriseConnectorActivate({ organizationId, provider, expectedRevision })).data as unknown as { organizationId: string; activeProvider: string; revision: number };
}
export async function verifyEnterpriseProviderCredentials(input: { organizationId: string; provider: "lark" | "feishu"; region: "feishu" | "lark"; appId: string; appSecret?: string; expectedRevision: number }): Promise<{ tenantKey: string; tenantName: string }> {
  return (await enterpriseConnectorVerifyCredentials(input)).data;
}

export function beginEnterpriseContentGrant(input: { organizationId?: string; provider: "lark" | "feishu" | "slack"; workspaceId: string; returnTo: string }): Promise<{ url: string; expiresAt: string }> {
  return requestHTTP("enterpriseConnector.contentGrant.begin", input);
}

export async function listEnterpriseConnections(workspaceId: string): Promise<EnterpriseContentConnection[]> { return (await enterpriseConnectionList({ workspaceId })).data as unknown as EnterpriseContentConnection[]; }
export function revokeEnterpriseConnection(connectionId: string): Promise<{ revoked: boolean }> {
  return requestHTTP("enterpriseConnector.connection.revoke", { connectionId });
}
export async function listPersonalMemoryRecalls(limit = 100): Promise<PersonalMemoryRecallEvent[]> { return (await personalMemoryRecallsList({ page: 1, size: limit })).data as unknown as PersonalMemoryRecallEvent[]; }

export async function savePersonalMemory(input: {
  id?: string;
  category: PersonalMemoryCategory;
  title: string;
  content: string;
  expirationDate?: string;
  expectedRevision: number;
}): Promise<PersonalMemory> {
  return (await personalMemorySave(input as Parameters<typeof personalMemorySave>[0])).data as unknown as PersonalMemory;
}

export async function changePersonalMemoryState(memory: PersonalMemory): Promise<PersonalMemory> {
  return (await personalMemorySetState({ id: memory.id, enabled: !memory.enabled, expectedRevision: memory.revision })).data as unknown as PersonalMemory;
}

export async function removePersonalMemory(memory: PersonalMemory): Promise<void> {
  await personalMemoryDelete({ id: memory.id, expectedRevision: memory.revision });
}

export function listPersonalMemoryHistory(memoryId: string, cursor = "", signal?: AbortSignal): Promise<MemoryPage<PersonalMemoryHistoryEntry>> {
  return personalMemoryHistory({ memoryId, cursor, size: 20 }, { signal }).then((response) => response.data);
}

export function restorePersonalMemory(input: { id: string; revision: number; expectedRevision: number }): Promise<PersonalMemory> {
  return personalMemoryRestore(input).then((response) => response.data as unknown as PersonalMemory);
}

export async function listRequirementSources(workspaceId: string): Promise<RequirementSource[]> {
  return (await requirementSourceListAvailable({ workspaceId })).data as unknown as RequirementSource[];
}

export function listAvailableModels(workspaceId: string, purpose?: "personal_task"): Promise<ModelProfile[]> {
  if (purpose) return listAllPages<ModelProfile>("model.listAvailable", { workspaceId, purpose });
  return requestHTTP<ModelProfile[]>("model.listAvailable", { workspaceId });
}

export function listAllAvailableModels(workspaceId: string): Promise<ModelProfile[]> {
  return listAllPages<ModelProfile>("model.listAvailable", { workspaceId });
}

export async function listAgentRuntimeCatalog(workspaceId: string): Promise<AgentRuntimeDescriptor[]> { return (await agentRuntimeCatalog({ workspaceId })).data as unknown as AgentRuntimeDescriptor[]; }
export async function getLLMGateways(): Promise<LLMGateway[]> { return (await llmGatewayGet()).data as unknown as LLMGateway[]; }
export async function saveLLMGateway(input: { gateway: Omit<LLMGateway, "revision" | "updatedAt">; expectedRevision: number }): Promise<LLMGateway> { return (await llmGatewaySave(input as unknown as Parameters<typeof llmGatewaySave>[0])).data as unknown as LLMGateway; }
export async function deleteLLMGateway(input: { gatewayId: string; expectedRevision: number }): Promise<void> { await llmGatewayDelete(input); }
export async function discoverLLMGatewayModels(input: { gatewayId?: string; baseUrl: string; apiKey?: string; catalogType?: import("./types").GatewayCatalogType }): Promise<LLMGatewayDiscoveredModel[]> {
  const models = (await llmGatewayDiscoverModels({ ...input, includeMetadata: true })).data as unknown as Array<string | LLMGatewayDiscoveredModel>;
  return models.map((model) => typeof model === "string" ? { modelId: model } : model);
}
export async function getEmbeddingGateways(): Promise<EmbeddingGateway[]> { return (await embeddingGatewayGet()).data as unknown as EmbeddingGateway[]; }
export async function getEmbeddingGatewayOptions(): Promise<EmbeddingGatewayOptions> { return (await embeddingGatewayOptions()).data as unknown as EmbeddingGatewayOptions; }
export async function saveEmbeddingConnection(input: { gateway: Omit<EmbeddingGateway, "revision" | "updatedAt">; sourceGatewayId?: string; expectedRevision: number; credential?: { headerKey?: string; headerValue?: string; expectedRevision: number } }): Promise<{ gateway: EmbeddingGateway; credential: PlatformEmbeddingCredentialStatus }> {
  return (await embeddingGatewaySaveConnection(input as Parameters<typeof embeddingGatewaySaveConnection>[0])).data as unknown as { gateway: EmbeddingGateway; credential: PlatformEmbeddingCredentialStatus };
}
export async function discoverEmbeddingGatewayModels(input: { gatewayId?: string; sourceGatewayId?: string; baseUrl: string; apiKey?: string; headerKey?: string; headerValue?: string }): Promise<string[]> { return (await embeddingGatewayDiscoverModels(input)).data as unknown as string[]; }
export async function probeEmbeddingGateway(input: { gatewayId?: string; sourceGatewayId?: string; baseUrl: string; apiKey?: string; headerKey?: string; headerValue?: string; modelId: string }): Promise<{ modelId: string; dimension: number }> { return (await embeddingGatewayProbe(input)).data as unknown as { modelId: string; dimension: number }; }
export async function getPlatformEmbeddingCredentials(gatewayId?: string): Promise<PlatformEmbeddingCredentialStatus[]> { return (await embeddingCredentialStatus(gatewayId ? { gatewayId } : {})).data as unknown as PlatformEmbeddingCredentialStatus[]; }
export async function getPlatformLLMCredentials(gatewayId?: string): Promise<PlatformLLMCredentialStatus[]> { return (await platformLLMCredentialStatus(gatewayId ? { gatewayId } : {})).data as unknown as PlatformLLMCredentialStatus[]; }
export async function setPlatformLLMCredential(input: { gatewayId: string; apiKey: string; expectedRevision: number }): Promise<PlatformLLMCredentialStatus> { return (await platformLLMCredentialSet(input)).data as unknown as PlatformLLMCredentialStatus; }
export async function getWorkspaceLLMCredentials(workspaceId: string, gatewayId?: string): Promise<WorkspaceLLMCredentialStatus[]> { return (await workspaceLLMCredentialStatus({ workspaceId, ...(gatewayId ? { gatewayId } : {}) })).data as unknown as WorkspaceLLMCredentialStatus[]; }
export async function setWorkspaceLLMCredential(input: { workspaceId: string; gatewayId: string; apiKey: string; expectedRevision: number }): Promise<WorkspaceLLMCredentialStatus> { return (await workspaceLLMCredentialSet(input)).data as unknown as WorkspaceLLMCredentialStatus; }
export async function deleteWorkspaceLLMCredential(input: { workspaceId: string; gatewayId: string; expectedRevision: number }): Promise<WorkspaceLLMCredentialStatus> { return (await workspaceLLMCredentialDelete(input)).data as unknown as WorkspaceLLMCredentialStatus; }
export function getPlatformAgentModel(): Promise<PlatformAgentModelSelection | null> {
  return llmAgentModelGet().then((res) => res.data as unknown as PlatformAgentModelSelection).catch((error) => {
    if (error instanceof HTTPClientError && error.code === "gateway.not_found") return null;
    throw error;
  });
}
export async function selectPlatformAgentModel(input: { gatewayId: string; model: string; expectedRevision: number }): Promise<PlatformAgentModelSelection> { return (await llmAgentModelSelect(input)).data as unknown as PlatformAgentModelSelection; }
export async function getDeveloperAgentCLIProfiles(): Promise<DeveloperAgentCLIProfile[]> { return (await developerAgentCLIProfilesList()).data as unknown as DeveloperAgentCLIProfile[]; }
export async function configureDeveloperAgentCLIProfile(input: { cliId: string; enabled: boolean; gatewayId?: string; model?: string; expectedRevision: number }): Promise<DeveloperAgentCLIProfile> { return (await developerAgentCLIProfilesConfigure(input)).data as unknown as DeveloperAgentCLIProfile; }
export async function getSandboxRuntime(workspaceId?: string): Promise<import("./types").SandboxRuntimeCatalog> { return (await sandboxRuntimeGet(workspaceId ? { workspaceId } : undefined)).data as unknown as import("./types").SandboxRuntimeCatalog; }
export async function getSandboxRuntimeOptions(workspaceId?: string): Promise<import("./types").SandboxRuntimeCatalog> { return (await sandboxRuntimeOptions(workspaceId ? { workspaceId } : undefined)).data as unknown as import("./types").SandboxRuntimeCatalog; }
export async function saveSandboxRuntime(input: { catalog?: Omit<import("./types").SandboxRuntimeCatalog, "revision" | "workspaceId" | "overridden" | "overrideRevision" | "updatedBy" | "updatedAt">; expectedRevision: number; workspaceId?: string; resetOverride?: boolean }): Promise<import("./types").SandboxRuntimeCatalog> {
  const catalog = input.catalog && { images: input.catalog.images, development: input.catalog.development, workflow: input.catalog.workflow, serverless: input.catalog.serverless, agents: input.catalog.agents };
  return (await sandboxRuntimeSave({ catalog, expectedRevision: input.expectedRevision, workspaceId: input.workspaceId, resetOverride: input.resetOverride } as Parameters<typeof sandboxRuntimeSave>[0])).data as unknown as import("./types").SandboxRuntimeCatalog;
}
export function listSandboxProviderDefinitions() { return listAllPages<import("./types").SandboxProviderDefinition>("admin.sandboxProviderDefinition.list", {}); }
export function listSandboxProviderInstances() { return listAllPages<import("./types").SandboxProviderInstance>("admin.sandboxProviderInstance.list", {}); }
export async function saveSandboxProviderInstance(input: { instance: Omit<import("./types").SandboxProviderInstance, "revision" | "updatedBy" | "updatedAt">; expectedRevision: number; connectionToken?: string }) { return (await sandboxProviderInstanceSave(input as unknown as Parameters<typeof sandboxProviderInstanceSave>[0])).data as unknown as import("./types").SandboxProviderInstance; }

export function getUserLLMCredentials(gatewayId?: string, workspaceId?: string): Promise<UserLLMCredentialStatus[]> {
  const params: Record<string, string> = {};
  if (gatewayId) params.gatewayId = gatewayId;
  if (workspaceId) params.workspaceId = workspaceId;
  return listAllPages<UserLLMCredentialStatus>("user.llmCredential.status", params);
}

const catalogPageSize = 100;

async function listAllPages<T>(alias: OperationAlias, params: Record<string, unknown>): Promise<T[]> {
  const results: T[] = [];
  let maxPages: number | undefined;
  for (let page = 1; ; page += 1) {
    const response = await requestHTTPEnvelope<T[]>(alias, { ...params, page, size: catalogPageSize });
    const total = response.total;
    if (typeof total !== "number" || !Number.isSafeInteger(total) || total < 0) {
      throw new HTTPClientError(0, "response.pagination_incomplete", `${alias} returned an invalid pagination total`);
    }
    if (maxPages === undefined) maxPages = Math.max(1, Math.ceil(total / catalogPageSize));
    results.push(...response.data);
    if (results.length >= total) return results;
    if (response.data.length === 0 || page >= maxPages) {
      throw new HTTPClientError(0, "response.pagination_incomplete", `${alias} pagination ended before the reported total`);
    }
  }
}

export function listGitConnectors(): Promise<GitConnector[]> {
  return listAllPages<GitConnector>("gitConnector.listAvailable", {});
}

export function listGitRepositories(connectorId: string): Promise<GitRemoteRepository[]> {
  return listAllPages<GitRemoteRepository>("gitConnector.listRepositories", { connectorId });
}

export function listGitBranches(connectorId: string, repository: string): Promise<GitRemoteBranch[]> {
  return listAllPages<GitRemoteBranch>("gitConnector.listBranches", { connectorId, repository });
}

export async function getGitIssue(connectorId: string, uri: string): Promise<GitRemoteIssue> { return (await gitConnectorGetIssue({ connectorId, uri })).data as unknown as GitRemoteIssue; }
export async function listAdminGitConnectors(): Promise<GitConnector[]> { return (await gitConnectorAdminList()).data as unknown as GitConnector[]; }

export async function saveGitConnector(input: { connector: Omit<GitConnector, "revision">; expectedRevision: number }): Promise<GitConnector> { return (await gitConnectorSave(input as unknown as Parameters<typeof gitConnectorSave>[0])).data as unknown as GitConnector; }
export function getUserGitCredentials(connectorId?: string): Promise<UserGitCredentialStatus[]> { return listAllPages<UserGitCredentialStatus>("user.gitCredential.status", connectorId ? { connectorId } : {}); }
export async function getGitOAuthConfig(connectorId: string): Promise<GitOAuthConfigStatus> { return (await gitOAuthConfig({ connectorId })).data as unknown as GitOAuthConfigStatus; }
export async function saveGitOAuthConfig(input: { connectorId: string; clientId: string; clientSecret?: string; expectedRevision: number }): Promise<GitOAuthConfigStatus> { return (await gitOAuthConfigSave(input)).data as unknown as GitOAuthConfigStatus; }
export async function beginGitAuthorization(input: { connectorId: string; returnTo: string }): Promise<{ authorizationUrl: string; expiresAt: string }> { return (await gitOAuthBegin(input)).data; }
export async function deleteUserGitCredential(input: { connectorId: string; expectedRevision: number }): Promise<UserGitCredentialStatus> { return (await userGitCredentialDelete(input)).data as unknown as UserGitCredentialStatus; }
export async function listSkillSources(input: { workspaceId: string }): Promise<SkillSourceView[]> { return (await capabilitySkillSourceList(input)).data as unknown as SkillSourceView[]; }
export async function saveSkillSource(input: { credentialSource: "anonymous" | "user" | "workspace"; id?: string; expectedRevision?: number; paused?: boolean; workspaceId: string; scope: CapabilityScope; serviceId: string; repository: string; ref: string; discoveryRoot: string; includePaths: string[]; excludePatterns: string[]; scheduleMinutes: number; owner: string }): Promise<{ id: string }> { return (await capabilitySkillSourceSave({ paused: false, expectedRevision: 0, ...input })).data as unknown as { id: string }; }
export async function syncSkillSources(input: { workspaceId: string; sourceIds?: string[] }): Promise<unknown> { return (await capabilitySkillSourceSync(input)).data; }

export async function createPlatformSkillDraft(input: { workspaceId: string; scope: CapabilityScope; name: string; displayName: string; owner: string; idempotencyKey?: string }): Promise<SkillDraftView> {
  const value = await requestHTTP<RawSkillDraft>("capability.skillDraft.create", { ...input }); return mapSkillDraft(value);
}

export async function restoreSkillDraft(input: { workspaceId: string; scope: CapabilityScope; name: string }): Promise<SkillDraftView> {
  return mapSkillDraft(await requestHTTP<RawSkillDraft>("capability.skillDraft.restore", { ...input }));
}

export async function uploadSkillDraftArchive(input: {
  workspaceId: string;
  scope: CapabilityScope;
  name: string;
  displayName: string;
  owner: string;
  filename: string;
  archiveBase64: string;
  idempotencyKey?: string;
}): Promise<SkillDraftView> {
  return mapSkillDraft(await requestHTTP<RawSkillDraft>("capability.skillDraft.uploadZip", { ...input }));
}

export async function uploadSkillZip(input: { workspaceId: string; scope: CapabilityScope; file: File; name?: string; displayName?: string; owner?: string }): Promise<SkillDraftView> {
  const sanitized = input.file.name.replace(/\.zip$/i, "").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
  const name = input.name || sanitized;
  const archiveBase64 = await fileToBase64(input.file);
  try {
    return await uploadSkillDraftArchive({
      workspaceId: input.workspaceId,
      scope: input.scope,
      name,
      displayName: input.displayName || name || input.file.name.replace(/\.zip$/i, ""),
      owner: input.owner || "Platform",
      filename: input.file.name,
      archiveBase64,
    });
  } catch (error) {
    if (!(error instanceof HTTPClientError)) throw error;
    if (error.status === 400 || error.status === 422) {
      const detail = formatSkillBundleFailureDetail(error);
      if (detail) {
        if (detail.more > 0) {
          throw new LocalizedError("errors.skillInvalidBundleDetails", { detail: detail.summary, more: detail.more }, { cause: error });
        }
        throw new LocalizedError("errors.skillInvalidBundleDetail", { detail: detail.summary }, { cause: error });
      }
    }
    const keys: Readonly<Record<number, MessageKey>> = { 403: "errors.skillForbidden", 409: "errors.skillRevisionConflict", 413: "errors.skillTooLarge", 400: "errors.skillInvalidBundle", 422: "errors.skillInvalidBundle" };
    throw new LocalizedError(keys[error.status] ?? "errors.skillUploadFailed", {}, { cause: error });
  }
}

function formatSkillBundleFailureDetail(error: HTTPClientError): { summary: string; more: number } | null {
  const data = error.data as { issues?: Array<{ path?: string; message?: string }> } | undefined;
  const issues = Array.isArray(data?.issues) ? data.issues : [];
  const formatted = issues
    .map(issue => {
      const msg = issue.message?.trim() ?? "";
      const path = issue.path?.trim() ?? "";
      if (!msg) return "";
      return path ? `${path}: ${msg}` : msg;
    })
    .filter(Boolean);
  if (formatted.length > 0) {
    return { summary: formatted.slice(0, 3).join("; "), more: Math.max(0, formatted.length - 3) };
  }
  const message = error.message?.trim() ?? "";
  if (message && message !== "Invalid request." && !message.startsWith("HTTP ")) {
    return { summary: message, more: 0 };
  }
  return null;
}

async function fileToBase64(file: File): Promise<string> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(offset, offset + 0x8000));
  }
  return btoa(binary);
}

export async function getSkillDraft(input: { workspaceId: string; capabilityId: string }): Promise<SkillDraftView> { return mapSkillDraft((await capabilitySkillDraftGet(input)).data as unknown as RawSkillDraft); }
export async function listSkillDrafts(input: { workspaceId: string }): Promise<SkillDraftSummaryView[]> { const values = (await capabilitySkillDraftList(input)).data as unknown as RawSkillDraftSummary[]; return values.map((value) => ({ capabilityId: value.id, name: value.name, displayName: value.displayName, owner: value.owner, ownerDisplayName: value.ownerDisplayName, scope: value.scope, workspaceId: value.workspaceId, ownerUserId: value.ownerUserId, revision: value.revision, createdAt: value.createdAt, updatedBy: value.updatedBy, updatedByDisplayName: value.updatedByDisplayName, updatedAt: value.updatedAt, unpublished: value.unpublished, version: value.validation?.version, source: { type: value.sourceKind } })); }
export async function deleteSkillDraft(input: { workspaceId: string; capabilityId: string; expectedRevision: number }): Promise<{ deleted: boolean }> { return (await capabilitySkillDraftDelete(input)).data as unknown as { deleted: boolean }; }
export async function saveSkillDraft(input: { workspaceId: string; capabilityId: string; expectedRevision: number; scope: "workspace_private" | "public"; displayName?: string }): Promise<SkillDraftView> { return mapSkillDraft((await capabilitySkillDraftSave(input)).data as unknown as RawSkillDraft); }
export async function saveSkillDraftFile(input: { workspaceId: string; capabilityId: string; path: string; dataBase64: string; expectedRevision: number }): Promise<SkillDraftView> { return mapSkillDraft((await capabilitySkillDraftSaveFile(input)).data as unknown as RawSkillDraft); }
export async function deleteSkillDraftFile(input: { workspaceId: string; capabilityId: string; path: string; expectedRevision: number }): Promise<SkillDraftView> { return mapSkillDraft((await capabilitySkillDraftDeleteFile(input)).data as unknown as RawSkillDraft); }
export async function getSkillReleaseBundle(input: { workspaceId: string; capabilityId: string; version: string }): Promise<SkillReleaseBundle> { return (await capabilitySkillReleaseGetBundle(input)).data as unknown as SkillReleaseBundle; }


export function listWorkspaceKnowledgeBases(workspaceId: string): Promise<ManagedKnowledgeBase[]> { return listAllPages<ManagedKnowledgeBase>("knowledgeBase.listWorkspace", { workspaceId }); }
export function listAccessibleKnowledgeBases(workspaceId?: string): Promise<ManagedKnowledgeBase[]> { return listAllPages<ManagedKnowledgeBase>("knowledgeBase.listAccessible", workspaceId === undefined ? {} : { workspaceId }); }
export async function getManagedKnowledgeBase(knowledgeBaseId: string): Promise<ManagedKnowledgeBaseDetail> { return (await knowledgeBaseGet({ knowledgeBaseId })).data as unknown as ManagedKnowledgeBaseDetail; }
export async function getKnowledgeBaseMetadata(knowledgeBaseId: string): Promise<ManagedKnowledgeBaseDetail> { return (await knowledgeBaseGet({ knowledgeBaseId, includeIndexProgress: false })).data as unknown as ManagedKnowledgeBaseDetail; }
export async function createManagedKnowledgeBase(input: { ownerWorkspaceId: string; scope: "workspace" | "public"; projectId?: string; name: string; description?: string }): Promise<ManagedKnowledgeBase> { return (await knowledgeBaseCreate(input)).data as unknown as ManagedKnowledgeBase; }
export function listKnowledgeDocuments(knowledgeBaseId: string): Promise<KnowledgeDocumentSummary[]> { return listAllPages<KnowledgeDocumentSummary>("knowledgeDocument.list", { knowledgeBaseId }); }
export async function getKnowledgeDocument(knowledgeBaseId: string, documentId: string): Promise<KnowledgeDocumentDetail> { return (await knowledgeDocumentGet({ knowledgeBaseId, documentId })).data as unknown as KnowledgeDocumentDetail; }
export function listKnowledgeDocumentHistory(knowledgeBaseId: string, documentId: string): Promise<KnowledgeDocumentRevision[]> { return listAllPages<KnowledgeDocumentRevision>("knowledgeDocument.history", { knowledgeBaseId, documentId }); }
export async function getKnowledgeDocumentRevision(knowledgeBaseId: string, documentId: string, revisionId: string): Promise<KnowledgeDocumentRevision> { return (await knowledgeDocumentGetRevision({ knowledgeBaseId, documentId, revisionId })).data as unknown as KnowledgeDocumentRevision; }
export async function saveKnowledgeDocument(input: { knowledgeBaseId: string; documentId?: string; destinationFolderId?: string; title: string; content: string; contentType?: string; expectedRevision: number }): Promise<KnowledgeDocumentDetail> { return (await knowledgeDocumentSave(input as Parameters<typeof knowledgeDocumentSave>[0])).data as unknown as KnowledgeDocumentDetail; }

/**
 * 索引恢复保留显式幂等键以匹配既有 HTTP 合同。
 */
export async function retryKnowledgeDocumentIndex(input: { knowledgeBaseId: string; documentId: string; expectedRevisionId: string }): Promise<KnowledgeDocumentRevision> {
  const response = await fetch("/api/v1/knowledge-document/retry-index", {
    method: "POST",
    headers: { Accept: "application/json", "Content-Type": "application/json", "Idempotency-Key": createRequestId() },
    body: JSON.stringify(input),
  });
  let envelope: HTTPEnvelope<KnowledgeDocumentRevision>;
  try {
    envelope = await response.json() as HTTPEnvelope<KnowledgeDocumentRevision>;
  } catch {
    throw withTraceId(new HTTPClientError(response.status, `http.${response.status}`, `HTTP request failed with status ${response.status}`), response);
  }
  if (!response.ok || envelope.code !== "ok") throw withTraceId(new HTTPClientError(response.status, envelope.code || `http.${response.status}`, envelope.info || `HTTP request failed with status ${response.status}`, envelope.data), response);
  return envelope.data;
}

export async function restoreKnowledgeDocumentRevision(input: { knowledgeBaseId: string; documentId: string; revisionId: string; expectedRevision: number }): Promise<KnowledgeDocumentDetail> { return (await knowledgeDocumentRestore(input)).data as unknown as KnowledgeDocumentDetail; }
export function listKnowledgeFolders(knowledgeBaseId: string): Promise<KnowledgeFolder[]> { return listAllPages<KnowledgeFolder>("knowledgeFolder.list", { knowledgeBaseId }); }
export async function createKnowledgeFolder(input: { knowledgeBaseId: string; path: string }): Promise<KnowledgeFolder> { return (await knowledgeFolderCreate(input)).data as unknown as KnowledgeFolder; }
export async function moveKnowledgeFolder(input: { knowledgeBaseId: string; folderId: string; path: string; expectedRevision: number }): Promise<KnowledgeFolder> { return (await knowledgeFolderMove(input)).data as unknown as KnowledgeFolder; }
export async function archiveKnowledgeFolder(input: { knowledgeBaseId: string; folderId: string; expectedRevision: number }): Promise<{ archived: boolean }> { return (await knowledgeFolderArchive(input)).data as unknown as { archived: boolean }; }
export async function moveKnowledgeDocument(input: { knowledgeBaseId: string; documentId: string; destinationFolderId?: string; title?: string; expectedRevision: number }): Promise<KnowledgeDocumentSummary> { return (await knowledgeDocumentMove(input)).data as unknown as KnowledgeDocumentSummary; }
export async function archiveKnowledgeDocument(input: { knowledgeBaseId: string; documentId: string; expectedRevision: number }): Promise<{ archived: boolean }> { return (await knowledgeDocumentArchive(input)).data as unknown as { archived: boolean }; }

export async function uploadKnowledgeDocument(input: { knowledgeBaseId: string; file: File; path?: string }): Promise<KnowledgeDocumentSummary> {
  const form = new FormData();
  form.set("knowledgeBaseId", input.knowledgeBaseId);
  form.set("file", input.file);
  if (input.path) form.set("path", input.path);
  const response = await fetch("/api/v1/knowledge-document/upload", {
    method: "POST",
    headers: { Accept: "application/json", "Idempotency-Key": createRequestId() },
    body: form,
  });
  const envelope = await response.json() as HTTPEnvelope<KnowledgeDocumentSummary>;
  if (!response.ok || envelope.code !== "ok") {
    throw new HTTPClientError(response.status, envelope.code || `http.${response.status}`, envelope.info || "Knowledge document upload failed", envelope.data);
  }
  return envelope.data;
}

export async function saveKnowledgeGrant(input: { knowledgeBaseId: string; granteeType: "workspace"; workspaceId: string; rawFileDownload: boolean }): Promise<KnowledgeGrant> { return (await knowledgeGrantSave(input)).data as unknown as KnowledgeGrant; }
export async function revokeKnowledgeGrant(knowledgeBaseId: string, grantId: string): Promise<{ revoked: boolean }> { return (await knowledgeGrantRevoke({ knowledgeBaseId, grantId })).data as unknown as { revoked: boolean }; }
export async function archiveManagedKnowledgeBase(knowledgeBaseId: string): Promise<ManagedKnowledgeBase> { return (await knowledgeBaseArchive({ knowledgeBaseId })).data as unknown as ManagedKnowledgeBase; }
export async function searchKnowledgeBases(query: string, limit = 20): Promise<KnowledgeSearchHit[]> { return (await knowledgeBaseSearch({ query, page: 1, size: limit })).data as unknown as KnowledgeSearchHit[]; }
export async function searchKnowledgeBase(knowledgeBaseId: string, query: string, limit = 20): Promise<KnowledgeSearchHit[]> { return (await knowledgeBaseSearch({ knowledgeBaseId, query, page: 1, size: limit })).data as unknown as KnowledgeSearchHit[]; }

export async function listCapabilities(input: { workspaceId: string; kind: CapabilityKind; includeDeprecated?: boolean }): Promise<Capability[]> { return (await capabilityList(input)).data as unknown as Capability[]; }

export type ResolvedCapabilityReference = Pick<Capability, "kind" | "name" | "scope" | "workspaceId"> & { version: string };
export async function resolveCapabilities(input: import("../api/generated/models").CapabilityResolveRequest): Promise<{ locks: ResolvedCapabilityReference[] }> { return (await capabilityResolve(input)).data as unknown as { locks: ResolvedCapabilityReference[] }; }

export async function deleteCapability(input: { scope: CapabilityScope; workspaceId?: string; kind: CapabilityKind; name: string; expectedDraftRevision: number; expectedTagRevision: number }): Promise<{ deleted: boolean }> { return (await capabilityDelete(input)).data as unknown as { deleted: boolean }; }

/** 在来源工作区创建资源，保存后即可按工作区或公开范围使用。 */
export function createMarketplaceAssetDraft(input: { kind: MarketplaceAssetKind; name: string; displayName: string; content: unknown; scope: MarketplaceVisibility; workspaceId: string; idempotencyKey?: string }): Promise<MarketplaceAsset> {
  return requestHTTP("marketplace.asset.create", input);
}

export async function getMarketplaceAsset(assetId: string): Promise<MarketplaceAsset> {
  return (await marketplaceAssetGet({ assetId })).data as unknown as MarketplaceAsset;
}

export async function listMarketplaceAssets(input: { scope: MarketplaceAssetScope; workspaceId?: string; kind?: MarketplaceAssetKind }): Promise<MarketplaceAsset[]> {
  return (await marketplaceAssetList(input)).data as unknown as MarketplaceAsset[];
}

export function saveMarketplaceAssetDraft(input: { assetId: string; scope: MarketplaceAssetScope; targetScope?: MarketplaceVisibility; workspaceId?: string; displayName?: string; content: unknown; expectedRevision: number }): Promise<MarketplaceAsset> {
  return requestHTTP("marketplace.asset.saveDraft", input);
}

export interface MarketplaceAssetLifecycleInput {
  assetId: string;
  scope: MarketplaceAssetScope;
  expectedRevision: number;
}

export async function deleteMarketplaceAsset(input: MarketplaceAssetLifecycleInput): Promise<void> {
  await requestHTTP<{ deleted: boolean }>("marketplace.asset.deleteDraft", { ...input });
}

export async function deleteMarketplaceAssetDraft(input: MarketplaceAssetLifecycleInput): Promise<void> {
  await requestHTTP<{ deleted: boolean }>("marketplace.asset.deleteDraft", { ...input });
}

export async function getTaskSnapshot(workspaceId: string, taskId: string): Promise<TaskSnapshot> {
  return normalizeTaskSnapshot((await taskGetSnapshot({ workspaceId, taskId })).data as unknown as TaskSnapshot);
}

/** 输入 Workspace/Task ID 只读取该 Task 的提问；空集合表示服务端确认无问题，读取失败直接抛出。 */
export async function listTaskQuestions(workspaceId: string, taskId: string): Promise<TaskUserQuestion[]> {
  return (await taskQuestionList({ workspaceId, taskId })).data as unknown as TaskUserQuestion[];
}

/** 按问题 revision 与原 WorkNode attempt 提交回答；成功只表示答案保存，不表示原执行已恢复。 */
export async function respondTaskQuestion(input: {
  workspaceId: string; taskId: string; questionId: string; action: "accept" | "decline" | "cancel";
  answers?: Record<string, unknown>; expectedRevision: number; workNodeId: string; attempt: number;
  expectedExecutionGeneration: number; idempotencyKey: string;
}): Promise<TaskUserQuestion> {
  const { idempotencyKey, ...body } = input;
  return (await taskQuestionRespond(body as Parameters<typeof taskQuestionRespond>[0], { headers: { "Idempotency-Key": idempotencyKey } })).data as unknown as TaskUserQuestion;
}

export async function listRuntimeSnapshots(workspaceId: string, taskId: string): Promise<RuntimeSnapshotRecord[]> { return (await taskRuntimeSnapshotsList({ workspaceId, taskId })).data as unknown as RuntimeSnapshotRecord[]; }

export function restoreTaskRuntime(workspaceId: string, taskId: string, snapshotId: string, idempotencyKey: string): Promise<TaskSnapshot> {
  return requestHTTP<TaskSnapshot>("task.restore", { workspaceId, taskId, snapshotId, idempotencyKey }).then(normalizeTaskSnapshot);
}

export interface ResumeWorkNodeInput {
  expectedExecutionGeneration?: number;
  expectedAttempt?: number;
  expectedRuntimeGeneration?: number;
  expectedSessionId?: string;
  workspaceId: string;
  taskId: string;
  workNodeId: string;
  text?: string;
  markdown?: string;
  filename?: string;
  confirmSideEffects?: boolean;
}

export async function resumeWorkNode(input: ResumeWorkNodeInput): Promise<void> {
  const { resumeTaskWorkspace } = await import("./task-workspace-resume");
  await resumeTaskWorkspace(input);
}

export async function getTaskEventContent(workspaceId: string, taskId: string, contentId: string, offset: number, limit = 64 << 10): Promise<EventContentChunk> { return (await taskGetEventContent({ workspaceId, taskId, contentId, offset, limit })).data as unknown as EventContentChunk; }
export async function listStageFiles(workspaceId: string, taskId: string, workNodeId: string, scope: StageFileScope): Promise<StageFileList> {
  const files = await listAllPages<StageFile>("worknode.files.list", { workspaceId, taskId, workNodeId, scope });
  return { workNodeId, scope, files };
}
export async function readStageFile(workspaceId: string, taskId: string, workNodeId: string, scope: StageFileScope, path: string, offset: number, limit = 64 << 10): Promise<StageFileChunk> { return (await worknodeFileRead({ workspaceId, taskId, workNodeId, scope, path, offset, limit })).data as unknown as StageFileChunk; }
export async function readTaskDiff(workspaceId: string, taskId: string, workNodeId: string, offset = 0, limit = 64 << 10): Promise<import("./types").TaskDiffChunk> { return (await taskDiffRead({ workspaceId, taskId, workNodeId, offset, limit })).data as unknown as import("./types").TaskDiffChunk; }

export function listWorkNodeDefinitions(workspaceId: string): Promise<WorkNodeDefinition[]> { return listAllPages<WorkNodeDefinition>("worknode.list", { workspaceId }); }
export async function saveWorkNodeDraft(input: { scope?: "workspace_private" | "public"; workspaceId: string; name: string; expectedRevision: number; baseVersion?: string; spec: WorkNodeDefinitionSpec }): Promise<WorkNodeDefinition> { return (await worknodeSaveDraft(input as unknown as Parameters<typeof worknodeSaveDraft>[0])).data as unknown as WorkNodeDefinition; }
export async function importWorkNodeArtifact(workspaceId: string, yaml: string, expectedRevision = 0, options?: { scope?: "workspace_private" | "public" }): Promise<ArtifactDraftImportResult<WorkNodeDefinition>> { return (await worknodeImportDraft({ workspaceId, yaml, expectedRevision, ...options })).data as unknown as ArtifactDraftImportResult<WorkNodeDefinition>; }
export async function deleteWorkNode(input: { workspaceId: string; name: string; expectedDraftRevision: number; expectedTagRevision: number }): Promise<void> { await worknodeDelete(input); }

export async function interveneSession(
  workspaceId: string,
  taskId: string,
  workNodeId: string,
  message: string,
  selection?: SessionMessageModel,
): Promise<void> {
  await requestHTTP<{ accepted: boolean }>("session.intervene", {
    workspaceId,
    taskId,
    workNodeId,
    message,
    ...selection,
  });
}

export async function queueSessionMessage(
  workspaceId: string,
  taskId: string,
  workNodeId: string,
  message: string,
  selection?: SessionMessageModel,
): Promise<void> {
  await requestHTTP<{ accepted: boolean }>("session.send", {
    workspaceId,
    taskId,
    workNodeId,
    message,
    ...selection,
  });
}

export interface AgentIDERequest {
	workspaceId: string;
	taskId: string;
	runtimeGeneration: number;
	workNodeId: string;
	attempt: number;
}

export function acquireAgentIDE(input: AgentIDERequest): Promise<AgentIDELease> {
	return requestHTTP<AgentIDELease>("agentIDE.acquire", { ...input });
}

export function acquireAgentIDEControl(input: AgentIDERequest, takeover = false): Promise<AgentIDELease> {
	return requestHTTP<AgentIDELease>("agentIDE.acquireControl", { ...input, takeover });
}

export function subscribeToTask(
  workspaceId: string,
  taskId: string,
  afterSeq: number,
  onEvent: (event: TaskEvent) => void,
  onConnectionChange: (connected: boolean) => void,
  onError: (error: unknown) => void,
  shouldReconnect: () => boolean = () => true,
): () => void {
  return subscribeSSE({
    path: "/api/v1/task/events",
    query: { workspaceId, taskId },
    initialCursor: afterSeq,
    cursorOf: (event: TaskEvent) => event.seq,
    onEvent: (event) => onEvent(event.snapshot
      ? { ...event, snapshot: normalizeTaskSnapshot(event.snapshot) }
      : event),
    onConnectionChange,
    onError,
    shouldReconnect,
  });
}

export function normalizeTaskSnapshot(snapshot: TaskSnapshot): TaskSnapshot {
  const personalMemory = snapshot.personalMemory ?? snapshot.context?.personalMemory ?? { paused: false, workflowLearningPaused: false, entries: [] };
  return {
    ...snapshot,
    personalMemory,
    worknodes: Array.isArray(snapshot.worknodes) ? snapshot.worknodes.map((worknode) => ({
      ...worknode,
      attempt: (worknode.attempt ?? 0) > 0 ? worknode.attempt : 1,
      attempts: Array.isArray(worknode.attempts) ? worknode.attempts : [],
      agent: worknode.agent ? {
        ...worknode.agent,
        skills: Array.isArray(worknode.agent.skills) ? worknode.agent.skills : [],
        mcp: Array.isArray(worknode.agent.mcp) ? worknode.agent.mcp : [],
      } : undefined,
    })) : [],
    context: snapshot.context ? {
      ...snapshot.context,
      flowInputs: snapshot.context.flowInputs && typeof snapshot.context.flowInputs === "object" ? snapshot.context.flowInputs : {},
      documents: Array.isArray(snapshot.context.documents) ? snapshot.context.documents : [],
      workItems: Array.isArray(snapshot.context.workItems) ? snapshot.context.workItems : [],
      personalMemory,
    } : snapshot.context,
  };
}

export type RepositoryCloneJob = import("../api/generated/models").ChatSessionRepositoryCloneJob;

export async function startChatSessionRepositoryClone(input: { workspaceId: string; conversationId: string; url: string; branch?: string; directory?: string; connectorId?: string; requestId: string }): Promise<RepositoryCloneJob> {
  return (await chatSessionRepositoryCloneStart(input)).data;
}

export async function listChatSessionRepositoryClones(workspaceId: string, conversationId: string): Promise<{ jobs: RepositoryCloneJob[] }> {
  return (await chatSessionRepositoryCloneList({ workspaceId, conversationId })).data;
}

export async function getKnowledgeGraph(input: { knowledgeBaseId: string; query?: string; maxDepth?: number; maxNodes?: number }): Promise<KnowledgeGraph> {
  return (await knowledgeBaseGraph(input)).data as unknown as KnowledgeGraph;
}

import type { SessionRepository, RepositoryChanges, RepositoryDiff } from "./session-repository-api";

export function listSessionRepositories(workspaceId: string, conversationId: string, environment?: ExecutionEnvironment) {
  return requestHTTP<{ repositories: SessionRepository[]; truncated: boolean }>("chat.sessionRepositories.list", { workspaceId, conversationId }, environment);
}
export async function getSessionRepositoryChanges(workspaceId: string, conversationId: string, repository: string): Promise<RepositoryChanges> {
  return (await chatSessionRepositoryChanges({ workspaceId, conversationId, repository })).data as unknown as RepositoryChanges;
}
export async function getSessionRepositoryDiff(workspaceId: string, conversationId: string, repository: string, path: string): Promise<RepositoryDiff> {
  return (await chatSessionRepositoryDiff({ workspaceId, conversationId, repository, path })).data as unknown as RepositoryDiff;
}

import type { LarkChatBinding } from "./types";
export async function listLarkChatBindings(workspaceId: string): Promise<LarkChatBinding[]> {
  return (await larkChatBindingList({ workspaceId })).data as unknown as LarkChatBinding[];
}
export function readNativeConfiguration(input: { workspaceId: string; conversationId?: string; projectId?: string; runtimeId?: string; modelRef?: ModelRef; snapshot?: boolean; refresh?: boolean; purpose?: "personal_skybot" }, environment?: ExecutionEnvironment): Promise<ChatConfiguration> {
  return requestHTTP("chat.configuration", input, environment);
}
export function controlChatQueue(input: { workspaceId: string; conversationId: string } & QueueControl, environment?: ExecutionEnvironment): Promise<ChatConversationDetail> {
  return requestHTTP("chat.queue.control", { ...input }, environment);
}

export async function readTaskComposer(input: { workspaceId: string; taskId: string; workNodeId: string; sessionId?: string; kind: "queue" | "configuration"; gatewayId?: string; model?: string }): Promise<import("./composer-types").SessionQueue | NativeConfiguration> { return (await sessionComposer(input)).data as unknown as import("./composer-types").SessionQueue | NativeConfiguration; }
export function sendTaskComposer(input: { expectedAttempt?: number; expectedExecutionGeneration?: number; expectedRuntimeGeneration?: number; workspaceId: string; taskId: string; workNodeId: string; sessionId: string; messageId: string; message: string; modelRef?: ModelRef; composer?: import("./composer-types").ComposerSelection; force?: boolean }): Promise<import("./composer-types").SessionQueue> {
  return requestHTTP("session.composer.send", input);
}
export function controlTaskQueue(input: { workspaceId: string; taskId: string; workNodeId: string; expectedSessionId: string; expectedCurrentSessionId: string; expectedAttempt: number; action: QueueControl["action"] | "edit" | "remove"; turnId?: string; text?: string; expectedRevision?: number; expectedQueueRevision: number }): Promise<import("./composer-types").SessionQueue> {
  return requestHTTP("session.queue.control", input);
}

export async function getBrowserFeature(id: string, signal?: AbortSignal): Promise<BrowserFeatureStatus> {
  return (await developmentEnvironmentBrowserFeature({ id }, signal ? { signal } : undefined)).data;
}

export async function controlBrowserFeature(input: BrowserFeatureCommand): Promise<BrowserFeatureStatus> {
  return (await developmentEnvironmentBrowserFeatureControl(input, { headers: { "Idempotency-Key": input.operationId } })).data;
}

export async function getDevelopmentEnvironmentMetrics(
  id: string,
  window: "15m" | "1h" = "15m",
  signal?: AbortSignal,
): Promise<DevelopmentEnvironmentMetrics> {
  return (await developmentEnvironmentMetrics({ id, window }, signal ? { signal } : undefined)).data;
}

export async function listPersonalMemories(query: MemoryPageQuery & { category?: string }, signal?: AbortSignal): Promise<MemoryPage<PersonalMemory>> {
  return (await personalMemoryList(query as Parameters<typeof personalMemoryList>[0], signal ? { signal } : undefined)).data as unknown as MemoryPage<PersonalMemory>;
}
export async function getPersonalMemory(memoryId: string): Promise<PersonalMemory> {
  return (await personalMemoryGet({ memoryId })).data as unknown as PersonalMemory;
}

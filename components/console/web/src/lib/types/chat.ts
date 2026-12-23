import type { InstructionSnapshot } from "../../api/generated/models";
import type { ChatConversation } from "../chat-conversation-types";
import type { ContextUsage } from "../context-usage";
import type { AgentWorkMode, ModelProtocol, ModelRef } from "../types";

export type { ChatConversation };

export type ChatConversationType = "assistant_chat" | "agent_session";
export type AssistantFeature = "agentbot" | "workflow" | "cowork" | "knowledge" | "marketplace" | "workspace" | "settings";

export type AgentActionMode = "confirm_each" | "smart_approval" | "automatic";
export type AgentActionModeScope = "user_default" | "conversation" | "workspace_maximum";

interface VersionedAgentActionMode {
  mode: AgentActionMode;
  revision: number;
}

export interface AgentActionModeSettings {
  userDefault: VersionedAgentActionMode;
  conversation?: VersionedAgentActionMode;
  workspaceMaximum: VersionedAgentActionMode;
  requestedMode: AgentActionMode;
  effectiveMode: AgentActionMode;
  limitedByWorkspace: boolean;
  policyRevision: string;
}

export interface ChatMessageThreadReference {
  projectId: string;
  conversationId: string;
  relation: "dispatch" | "receipt";
  title?: string;
}

export type ChatMainInputReceipt = import("../../api/generated/models").ChatMainInputReceipt;

export type ChatMessageReference = Omit<import("../../api/generated/models").ChatMessageReference, "role"> & { role: "user" | "assistant" | "system" };

export interface ChatConversationMessage {
  content?: import("../chat-message-content").ChatContentPart[];
  contentRevision?: number;
  messageReference?: ChatMessageReference;
  inputId?: string;
  nativeSequence?: number;
  mainInput?: ChatMainInputReceipt;
  /** 服务端依据已保存派发或回执身份投影；不从正文推断。 */
  threadReferences?: ChatMessageThreadReference[];
  id: string;
  ordinal?: number;
  conversationId: string;
  role: "user" | "assistant" | "system";
  text: string;
  action?: "machine" | "task" | "knowledge" | "serverless" | "collaboration_receipt" | "role_agent_result" | "project_thread_coordination" | "project_thread_summary" | "project_thread_failed" | "project_thread_reviewed" | "project_thread_attention" | "main_input" | "main_input_reply";
	/**
	 * 成员结果的结构化归属。名称只用于显示；后续派发始终使用
	 * agentAssetId 与 sessionId，不能从正文中的 @ 文本推断授权。
	 */
	sender?: ChatRoleAgentSender;
	recipient?: ChatRoleAgentSender;
	turnId?: string;
	skillReferences?: Array<{ capabilityId: string; releaseVersion: string; name?: string }>;
  createdAt: string;
  deliveredAt?: string;
}

export type ChatRoleAgentSender = import("../../api/generated/models").ChatMessageAgentRef;

interface ChatRoleAgentDispatch {
  invocationId: string;
  sessionId: string;
  status: string;
  text?: string;
  executionId?: string;
}

export interface ChatRoleAgentDispatchResult {
  session: RoleAgentSession;
  invocation: ChatRoleAgentDispatch;
  acceptance: {
    message: ChatConversationMessage;
    turn: ChatConversationTurn;
    events: ChatConversationEvent[];
  };
}

export type ChatMessageHistoryCursor = import("../../api/generated/models").ChatMessageHistoryCursor;

export interface ChatConversationHistoryQuery {
  limit?: number;
  before?: ChatMessageHistoryCursor;
  messageId?: string;
  turnId?: string;
}

export type ChatConversationHistoryMetadata = import("../../api/generated/models").ChatConversationHistoryMetadata & {
  /** 仅客户端使用；只由实时SSE推进，历史补页不能更新这个水位。 */
  liveCursor?: number;
};

export interface ChatConversationEventHistoryQuery {
  afterCursor: number;
  throughCursor: number;
  limit?: number;
  turnIds?: string[];
}

export interface ChatConversationEventHistoryPage {
  events: ChatConversationEvent[];
  throughCursor: number;
  hasMore: boolean;
  nextCursor?: number;
}

export interface ChatBuiltinEmployeeParticipation {
  employeeId: string;
  turnId: string;
  status: ChatConversationTurn["status"];
  createdAt: string;
  updatedAt: string;
}

export interface ChatConversationDetail {
 builtinEmployees?: ChatBuiltinEmployeeParticipation[];
 history?: ChatConversationHistoryMetadata;
 queue?: import("../composer-types").MessageQueueState;
	runtimeUsage?: import("../chat-runtime-usage").ChatRuntimeUsage;
	conversation: ChatConversation;
	messages: ChatConversationMessage[];
	contextUsage?: ContextUsage;
	turns?: ChatConversationTurn[];
	events?: ChatConversationEvent[];
	proposals?: ChatActionProposal[];
}

interface RoleAgentLock {
 managedRole?: { defaultModel?: ModelRef; avatarPreset?: string };
 identitySource?: "temporary" | "employee";
	executionKind?: "external_a2a" | "fusion_managed_role";
	workspaceId: string;
	assetId: string;
	assetName: string;
	displayName: string;
	releaseId: string;
	releaseVersion: string;
	releaseDigest: string;
	interfaceUrl: string;
	protocolBinding: string;
	protocolVersion: string;
	tenant?: string;
	streaming: boolean;
	securitySchemes: string[];
	securityDefinitions?: Record<string, unknown>;
	artifactConfiguration?: RoleAgentArtifactConfiguration;
}

export interface RoleAgentArtifactConfiguration {
	environmentId: string;
	artifacts: Array<{ kind: "agent" | "mcp" | "skill"; id: string; version: string; templateVersion: string }>;
}

export interface RoleAgentRecommendation {
	id: string;
	conversationId: string;
	workspaceId: string;
	userId: string;
	turnId?: string;
	source: "user" | "main_agent";
	reason: string;
	agent: RoleAgentLock;
	status: "pending" | "confirmed" | "dismissed";
	revision: number;
	createdAt: string;
	updatedAt: string;
	decidedAt?: string;
}

export interface RoleAgentExecutionBinding { runtimeId: string; gatewayId: string; model: string; }

export interface RoleAgentSession {
 executionBinding?: RoleAgentExecutionBinding;
	id: string;
	recommendationId: string;
	conversationId: string;
	workspaceId: string;
	userId: string;
	agent: RoleAgentLock;
	status: "ready" | "working" | "input_required" | "failed" | "left";
	revision: number;
	remoteContextId?: string;
	remoteTaskId?: string;
	executionId?: string;
	lastOutput?: string;
	lastInstruction?: string;
	lastInvocationId?: string;
	lastFailureCode?: string;
	createdAt: string;
	updatedAt: string;
	leftAt?: string;
}

interface RoleAgentEvent {
	id: string;
	conversationId: string;
	recommendationId?: string;
	sessionId?: string;
	turnId?: string;
	type: string;
	actorUserId: string;
	data: Record<string, unknown>;
	occurredAt: string;
}

export interface RoleAgentConversationState {
	recommendations: RoleAgentRecommendation[];
	sessions: RoleAgentSession[];
	events: RoleAgentEvent[];
}

export type ConversationFileScope = "inputs" | "repositories" | "artifacts" | "project";

export interface ConversationFile {
 revision?: string;
	path: string;
	name: string;
	kind: "directory" | "file";
	size: number;
	modifiedAt: string;
	mediaType?: string;
	text: boolean;
}

export interface ConversationFileList {
	files: ConversationFile[];
}

export interface ConversationFileChunk {
 revision?: string;
	file: ConversationFile;
	contentBase64: string;
	nextOffset: number;
	eof: boolean;
}

export interface ChatActionProposal {
	id: string;
	conversationId: string;
	turnId: string;
	workspaceId: string;
	userId: string;
	kind: "task.create" | "development_environment.create" | "employee.create" | "resource.create" | "asset.publish" | "skybot_schedule.upsert";
	summary: string;
	payload: Record<string, unknown>;
	status: "pending" | "approved" | "rejected" | "applied";
	revision: number;
	decision?: "approve" | "reject";
	result?: { resourceKind: string; resourceId: string; link?: string; receipt?: Record<string, unknown> };
	createdAt: string;
	updatedAt: string;
}

export interface ChatConversationTurn {
 queuePriority?: number;
 thinking?: import("../composer-types").ThinkingSelection;
 mcpSelection?: import("../composer-types").ComposerSelection["mcpSelection"];
  instructions?: InstructionSnapshot;
  retrySourceTurnId?: string;
  model?: { source?: "maas" | "subscription"; gatewayId: string; logicalModel: string; modelId?: string; protocol?: ModelProtocol; contextWindowTokens?: number };
  id: string;
  conversationId: string;
  workspaceId: string;
  userId: string;
  messageId: string;
  personalMemorySnapshotId: string;
  personalMemorySnapshotSha256: string;
  requestSha256: string;
  status: "queued" | "running" | "succeeded" | "failed" | "canceled";
  revision: number;
  nextEventSequence: number;
  createdAt: string;
  updatedAt: string;
	completedAt?: string;
	text?: string;
  failureCode?: string;
  failureMessage?: string;
	workMode?: AgentWorkMode;
	designSession?: ChatDesignSession;
}

export interface ChatDesignSession {
	id?: string;
	assetKind: "flow" | "worknode";
	assetName: string;
	baseRevision: number;
}

export interface ChatConversationEvent {
  cursor: number;
  turnId: string;
  sequence: number;
	type: "connector.authorization_required" | "message.updated" | "turn.accepted" | "turn.running" | "turn.warning" | "turn.succeeded" | "turn.failed" | "turn.canceled" | "collaboration.completed" | "plan.updated" | "question.requested" | "question.updated" | "proposal.created" | "proposal.approved" | "proposal.rejected" | "proposal.applied" | "design.change.applied" | "design.change.pending" | "design.change.conflict" | "tool.activity" | "agent.acp" | "project.thread.failed" | "project.thread.reviewed" | "project.thread.attention" | "main.input.received" | "main.input.updated" | "thread.publication" | "skybot.schedule.updated";
  data: unknown;
  occurredAt: string;
}

export interface KnowledgeGraphSource {
 documentId: string; versionId: string; documentRevisionId: string;
 chunkId: string; title: string; content: string;
}
export interface KnowledgeGraphNode {
 id: string; label: string; entityType: string; description: string; sources: KnowledgeGraphSource[];
}
export interface KnowledgeGraphEdge {
 id: string; source: string; target: string; label: string; description: string; weight: number; sources: KnowledgeGraphSource[];
}
export type KnowledgeGraph = import("../../api/generated/models").KnowledgeGraph;

// Lark chat binding: a direct chat linked to one user, or a group chat routed
// to one platform Agent. Mirrors api/openapi/schemas/lark-integration.yaml#/ChatBinding.
type LarkChatType = "direct" | "group";
export interface LarkChatBinding {
 provider: string; tenantId: string; externalChatId: string; chatType: LarkChatType; userId: string; workspaceId: string; agentBotId: string; enabled: boolean; revision: number; updatedBy?: string; createdAt: string; updatedAt: string;
}
export interface LarkChatBindingSaveInput {
 externalChatId: string; chatType?: LarkChatType; agentBotId?: string;
 // Optimistic concurrency guard: 0 or absent creates, a positive value replaces
 // exactly that revision (409 otherwise).
 revision?: number;
}

export interface MemoryPage<T> { items: T[]; nextCursor: string; unavailableSources?: string[]; }
export interface MemoryPageQuery { cursor?: string; size?: number; query?: string; state?: "all" | "enabled" | "disabled"; id?: string; }
export type PersonalMemoryHistoryEntry = import("../../api/generated/models").PersonalMemoryHistoryEntry;

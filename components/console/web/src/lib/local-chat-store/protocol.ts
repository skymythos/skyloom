import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import type { ExecutionEnvironment } from "../execution-environment";
import type {
  AgentActionMode,
  AgentWorkMode,
  AssistantFeature,
  ChatConversation,
  ChatConversationDetail,
  ChatConversationMessage,
  ChatConversationTurn,
  ChatConversationType,
  ModelRef,
} from "../types";
import type { ComposerSelection, ThinkingSelection } from "../composer-types";

export const PROJECTION_SCHEMA_VERSION = 1;
export const MAX_CACHED_CONVERSATIONS = 100;
export const MAX_WINDOW_MESSAGES = 50;
export const MAX_COMPACT_MESSAGES_FALLBACK = 10;
export const MAX_SNAPSHOT_BYTES = 512 * 1024;
export const HYDRATE_TIMEOUT_MS = 5_000;
export const STREAM_CHECKPOINT_INTERVAL_MS = 3_000;

export const LOCAL_STORE_DB_PREFIX = "fusion-skybot-v1:";
export const STORE_SYNC_SCOPES = "sync_scopes";
export const STORE_DIRECTORIES = "directories";
export const STORE_CONVERSATION_SNAPSHOTS = "conversation_snapshots";
export const STORE_OUTBOX = "outbox";

export type DirectoryKind = "conversations" | "projects" | "project_threads";

export interface StoredSyncScope {
  scopeKey: string;
  workspaceId: string;
  environmentKey: string;
  projectionSchemaVersion: number;
  environmentId?: string;
  sourceEpoch?: string;
  updatedAt: number;
}

export interface StoredDirectory {
  directoryKey: string;
  scopeKey: string;
  kind: DirectoryKind;
  projectId?: string;
  projectionSchemaVersion: number;
  payload: unknown;
  updatedAt: number;
}

export interface StoredConversationSnapshot {
  snapshotKey: string;
  scopeKey: string;
  workspaceId: string;
  environmentKey: string;
  conversationId: string;
  projectionSchemaVersion: number;
  sourceEpoch?: string;
  environmentId?: string;
  watermarkCursor: number;
  detail: ChatConversationDetail;
  approxBytes: number;
  lastAccessedAt: number;
  updatedAt: number;
}

type OutboxStatus = "local_pending" | "submitting" | "server_waking" | "retry_scheduled" | "failed";

export interface SerializedSendRequest {
  workspaceId: string;
  conversationId?: string;
  text: string;
  idempotencyKey: string;
  actionMode?: AgentActionMode;
  conversationType: ChatConversationType;
  skillReferences?: Array<{ capabilityId: string; releaseVersion: string }>;
  modelRef?: ModelRef;
  retryTurnId?: string;
  runtimeId?: string;
  workMode?: AgentWorkMode;
  assistantFeature?: AssistantFeature;
  projectId?: string;
  environment: ExecutionEnvironment;
  employeeId?: string;
  thinking?: ThinkingSelection;
  mcpSelection?: ComposerSelection["mcpSelection"];
  projectRole?: "main" | "discussion";
  referencedMessageId?: string;
  modelSource?: "maas" | "subscription";
}

export interface StoredOutboxMutation {
  idempotencyKey: string;
  clientRenderKey: string;
  scopeKey: string;
  userId: string;
  workspaceId: string;
  environmentKey: string;
  conversationId: string;
  projectId?: string;
  kind: "turn" | "main_input";
  expectedTurnId: string;
  acceptedMessageId?: string;
  request: SerializedSendRequest;
  optimisticMessage: ChatConversationMessage;
  optimisticTurn: ChatConversationTurn;
  status: OutboxStatus;
  attemptCount: number;
  nextRetryAt: number;
  failureCode?: string;
  failureMessage?: string;
  createdAt: number;
  updatedAt: number;
}

export type StoreWorkerOp =
  | { type: "hydrateConversation"; userId: string; scopeKey: string; workspaceId: string; conversationId: string }
  | { type: "saveConversationSnapshot"; userId: string; scopeKey: string; detail: ChatConversationDetail; environmentId?: string }
  | { type: "hydrateDirectory"; userId: string; scopeKey: string; kind: DirectoryKind; projectId?: string }
  | { type: "saveDirectory"; userId: string; scopeKey: string; kind: DirectoryKind; payload: unknown; projectId?: string }
  | { type: "listOutbox"; userId: string; scopeKey: string; conversationId?: string }
  | { type: "putOutbox"; userId: string; item: StoredOutboxMutation }
  | { type: "ackOutbox"; userId: string; keys: string[] }
  | { type: "removeOutbox"; userId: string; idempotencyKey: string }
  | { type: "failWakingOutbox"; userId: string; scopeKey: string; code: string; message: string }
  | { type: "destroyUser"; userId: string };

export interface StoreWorkerRequest {
  id: number;
  op: StoreWorkerOp;
}

export interface StoreWorkerResponse {
  id: number;
  ok: boolean;
  data?: unknown;
  error?: string;
}

export interface StoreBroadcastNotice {
  kind: "snapshot" | "directory" | "outbox" | "purged";
  scopeKey: string;
  conversationId?: string;
  directoryKind?: DirectoryKind;
  projectId?: string;
  senderId: string;
}

export function buildScopeKey(workspaceId: string, environmentKey: string): string {
  return `${workspaceId}\0${environmentKey}`;
}

export function buildSnapshotKey(scopeKey: string, conversationId: string): string {
  return `${scopeKey}\0${conversationId}`;
}

export function buildDirectoryKey(scopeKey: string, kind: DirectoryKind, projectId?: string): string {
  return projectId ? `${scopeKey}\0${kind}:${projectId}` : `${scopeKey}\0${kind}`;
}

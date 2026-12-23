import type {
  AgentActionMode,
  AssistantFeature,
  ChatConversationType,
  ChatLocalDirectoryBinding,
  ChatRepositoryBinding,
  ChatRoleAgentSender,
} from "./types";

export interface ChatConversation {
  repositories?: ChatRepositoryBinding[];
  localDirectories?: ChatLocalDirectoryBinding[];
  id: string;
  userId: string;
  workspaceId: string;
  type?: ChatConversationType;
  runtimeId?: string;
  // Immutable native-machine bindings; absent for cloud conversations.
  machineId?: string;
  projectGrantId?: string;
  cliProfileId?: string;
  assistantFeatures?: AssistantFeature[];
  title: string;
  actionMode?: AgentActionMode;
  actionModeRevision?: number;
  parentConversationId?: string;
  parentMessageId?: string;
  contextStartAt?: string;
  projectId?: string;
  projectRole?: "main" | "discussion";
  threadId?: string;
  // A list projection derived by the server; active (running/queued) turns count.
  runningTurnCount?: number;
  lastTurnStatus?: string;
  executionState?: string;
  archived?: boolean;
  lastMessagePreview?: string;
  createdAt: string;
  updatedAt: string;
  originChannel?: "im";
  stickyRecipient?: ChatRoleAgentSender;
}

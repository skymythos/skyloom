import { useRef, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { useConsoleStateQuery as useQuery, useConsoleStateQueryClient as useQueryClient } from "../../components/console-state-provider";
import { getChatProjectThread, type ChatProject } from "../../api/chat-projects";
import { ApiClientError, isResourceAccessError } from "../../api/errors";
import { isChatAgentServerUnavailable, isChatConversationNotFound, isChatSandboxWaking } from "../../lib/agent-conversation-availability";
import { chatSnapshotNeedsRecovery, mergeChatSnapshot } from "../../lib/chat-event-projection";
import { chatQueryKey, type ExecutionEnvironment } from "../../lib/execution-environment";
import { getChatConversation } from "../../lib/http-api";
import type { StoredOutboxMutation } from "../../lib/local-chat-store/protocol";
import { useLocalChatSync } from "../../lib/local-chat-store/use-local-chat-sync";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { sessionRepositoryBindings } from "../../lib/session-repository-bindings";
import type { ChatConversationDetail, ChatConversationType, DevelopmentEnvironment } from "../../lib/types";
import { useChatHistory } from "../../lib/use-chat-history";
import { deriveColdConversationGate } from "../workspace-chat/workspace-chat-state-machine";
import { dispatchOutboxSendRequest, matchesThreadConversation, type EmbeddedAssistant } from "../workspace-chat/workspace-chat-helpers";
import type { ThreadChatContext } from "../workspace-chat/workspace-chat-thread-shell";

interface WorkspaceChatConversationInput {
  assistant?: EmbeddedAssistant;
  threadChat?: ThreadChatContext;
  workspaceId: string;
  userId?: string;
  identityPending: boolean;
  conversationId: string;
  projectId: string;
  project?: ChatProject;
  newDiscussion: boolean;
  requestedConversationType: ChatConversationType;
  environmentConversationType: ChatConversationType;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  cloudChatAccessible: boolean;
  cloudEnvironmentReady: boolean;
  cloudState: ReturnType<typeof import("../../lib/agent-environment-readiness").agentEnvironmentState>;
  activeMachine?: DevelopmentEnvironment;
  chatStream?: { scope: string; connected: boolean };
  chatStreamScope: string;
  referenceFocus?: { scope: string; messageId: string };
  setReferenceFocus: Dispatch<SetStateAction<{ scope: string; messageId: string } | undefined>>;
  conversationScopeRef: MutableRefObject<string>;
  searchParams: URLSearchParams;
  setSearchParams: (next: URLSearchParams | ((current: URLSearchParams) => URLSearchParams), options?: { replace?: boolean }) => void;
  verifyThreadConversation: (detail: ChatConversationDetail) => ChatConversationDetail;
}

/**
 * Coordinates conversation polling, history playback, local outbox sync, and active project thread resolution.
 */
export function useWorkspaceChatConversation(input: WorkspaceChatConversationInput) {
  const {
    assistant,
    threadChat,
    workspaceId,
    userId,
    identityPending,
    conversationId,
    projectId,
    project,
    newDiscussion,
    requestedConversationType,
    environmentConversationType,
    executionEnvironment,
    executionEnvironmentScope,
    cloudChatAccessible,
    cloudEnvironmentReady,
    cloudState,
    activeMachine,
    chatStream,
    chatStreamScope,
    referenceFocus,
    setReferenceFocus,
    conversationScopeRef,
    searchParams,
    setSearchParams,
    verifyThreadConversation,
  } = input;

  const queryClient = useQueryClient();

  const conversationQuery = useQuery({
    queryKey: chatQueryKey(workspaceId, conversationId, executionEnvironmentScope),
    queryFn: async ({ signal }) => {
      const detail = await getChatConversation(workspaceId, conversationId, executionEnvironment, { limit: 50 }, signal);
      if (threadChat && !matchesThreadConversation(detail, threadChat.thread)) {
        throw new ApiClientError(403, "chat.thread_scope_mismatch", "Conversation scope mismatch", null);
      }
      return mergeChatSnapshot(queryClient.getQueryData<ChatConversationDetail>(chatQueryKey(workspaceId, conversationId, executionEnvironmentScope)), detail);
    },
    enabled: Boolean(workspaceId && conversationId && cloudChatAccessible),
    retry: false,
    staleTime: 0,
    // HTTP 合并只在 queryFn 执行；本地 SSE/history setQueryData 不得再次当作服务器快照。
    structuralSharing: false,
    refetchInterval: (query) => {
      const isError = query.state.status === "error";
      const hasActiveTurn = Boolean(query.state.data?.turns?.some((t) => t.status === "queued" || t.status === "running"));
      const fastPoll =
        isChatSandboxWaking(query.state.error) ||
        (!assistant && environmentConversationType === "agent_session" && executionEnvironment.kind === "cloud" && cloudState === "starting" && isError) ||
        (!cloudEnvironmentReady && !(cloudState === "stopped" && isChatAgentServerUnavailable(query.state.error)) && hasActiveTurn);
      return adaptivePollInterval<ChatConversationDetail>({
        baseMs: isError ? 2_500 : (fastPoll ? 1_500 : 5_000),
        maxMs: isError || fastPoll ? 15_000 : 30_000,
        when: () => {
          if (fastPoll || isError) return true;
          const stopPoll =
            (!cloudEnvironmentReady && cloudState === "stopped") ||
            isChatConversationNotFound(query.state.error) ||
            (chatStream?.scope === chatStreamScope && chatStream.connected && !chatSnapshotNeedsRecovery(query.state.data));
          return !stopPoll;
        },
      })(query);
    },
  });

  const sourceTargetConversation = searchParams.get("thread") || conversationId;
  const requestedHistoryMessage =
    referenceFocus?.scope === conversationScopeRef.current
      ? referenceFocus.messageId
      : threadChat
        ? threadChat.sourceAnchor?.conversationId === conversationId
          ? threadChat.sourceAnchor.message
          : undefined
        : sourceTargetConversation === conversationId
          ? searchParams.get("message") ?? undefined
          : undefined;
  const requestedHistoryTurn = requestedHistoryMessage
    ? undefined
    : threadChat
      ? threadChat.sourceAnchor?.turn
      : sourceTargetConversation === conversationId
        ? searchParams.get("turn") ?? undefined
        : undefined;

  const history = useChatHistory({
    scope: `${userId ?? ""}:${conversationScopeRef.current}`,
    workspaceId,
    conversationId,
    environment: executionEnvironment,
    client: queryClient,
    queryKey: chatQueryKey(workspaceId, conversationId, executionEnvironmentScope),
    detail: conversationQuery.data,
    enabled: Boolean(cloudEnvironmentReady && cloudChatAccessible && conversationId && conversationQuery.data && !isResourceAccessError(conversationQuery.error)),
    messageId: requestedHistoryMessage,
    turnId: requestedHistoryTurn,
    validate: verifyThreadConversation,
    onLatest: () => {
      setReferenceFocus(undefined);
      setSearchParams(
        (current) => {
          const next = new URLSearchParams(current);
          next.delete("message");
          next.delete("turn");
          return next;
        },
        { replace: true },
      );
    },
  });

  const historyBlocksSend = history.viewingPast || (cloudEnvironmentReady && history.eventsIncomplete);
  const conversationNotFound = isChatConversationNotFound(conversationQuery.error);
  const coldRecoverableError = isChatAgentServerUnavailable(conversationQuery.error) || isChatSandboxWaking(conversationQuery.error);
  const localSyncEnabled = Boolean(!assistant && requestedConversationType === "agent_session" && executionEnvironment.kind === "cloud" && userId);
  const onOutboxAcceptedRef = useRef<(item: StoredOutboxMutation, detail: ChatConversationDetail) => void>(() => {});
  const localSync = useLocalChatSync({
    enabled: localSyncEnabled,
    userId,
    workspaceId,
    environmentKey: executionEnvironmentScope,
    environmentId: activeMachine?.id,
    conversationId,
    cloudStopped: !cloudEnvironmentReady && cloudState === "stopped",
    queryClient,
    serverDetail:
      (conversationQuery.isError && coldRecoverableError) || isResourceAccessError(conversationQuery.error) || history.viewingPast
        ? undefined
        : history.detail,
    dispatchOutbox: async (req) => {
      const detail = await dispatchOutboxSendRequest(req);
      return threadChat && detail.conversation.id === threadChat.thread.id ? verifyThreadConversation(detail) : detail;
    },
    onServerAccepted: (item, detail) => onOutboxAcceptedRef.current(item, detail),
  });

  const invalidThreadConversation = Boolean(threadChat && conversationQuery.data && !matchesThreadConversation(conversationQuery.data, threadChat.thread));
  const effectiveDetail =
    isResourceAccessError(conversationQuery.error) || conversationNotFound || invalidThreadConversation
      ? undefined
      : history.viewingPast
        ? history.detail
        : (localSync.detail ?? history.detail);

  const { isPending: conversationGatePending, isError: conversationGateError } = deriveColdConversationGate({
    assistant: Boolean(assistant),
    threadChat: Boolean(threadChat),
    requestedConversationType,
    executionEnvironmentKind: executionEnvironment.kind,
    conversationId,
    hasEffectiveDetail: Boolean(effectiveDetail),
    viewingPast: history.viewingPast,
    identityPending,
    localSyncHydrating: localSync.hydrating,
    queryPending: conversationQuery.isPending,
    queryError: conversationQuery.isError,
    coldRecoverableError,
    resourceAccessError: isResourceAccessError(conversationQuery.error),
    conversationNotFound,
    invalidThreadConversation,
  });
  const conversation = {
    ...conversationQuery,
    data: threadChat && conversationQuery.isError && !(effectiveDetail && coldRecoverableError) ? undefined : effectiveDetail,
    isPending: conversationGatePending,
    isError: conversationGateError,
  };
  const conversationConfirmed = Boolean(conversation.data);
  const hasRunningOrQueuedTurn = Boolean(conversation.data?.turns?.some((turn) => turn.status === "running" || turn.status === "queued"));
  const threadId =
    conversation.data?.conversation.threadId ||
    (threadChat?.thread.kind === "discussion" ||
    conversation.data?.conversation.projectRole === "discussion" ||
    (project?.mainConversationId && conversationId && project.mainConversationId !== conversationId)
      ? conversationId
      : undefined);

  const threadQuery = useQuery({
    queryKey: ["chat-project-thread", workspaceId, executionEnvironmentScope, projectId, threadId],
    queryFn: async () => {
      const value = await getChatProjectThread(workspaceId, projectId, threadId!, executionEnvironment);
      if (threadChat && (value.id !== threadChat.thread.id || value.workspaceId !== workspaceId || value.projectId !== projectId || value.parentConversationId !== threadChat.thread.parentConversationId)) {
        throw new ApiClientError(403, "chat.thread_scope_mismatch", "Thread scope mismatch", null);
      }
      return value;
    },
    enabled: Boolean(!assistant && projectId && threadId),
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 3_000, idleMs: 15_000, maxMs: 45_000, when: (query) => !query.state.data?.archived && hasRunningOrQueuedTurn }),
  });

  const threadColdError = isChatAgentServerUnavailable(threadQuery.error) || isChatSandboxWaking(threadQuery.error);
  const thread = threadQuery.data ?? (!isResourceAccessError(threadQuery.error) && (!cloudEnvironmentReady || threadColdError) ? threadChat?.thread : undefined);
  const threadColdCachedFallback = Boolean(
    threadId && !assistant && !cloudEnvironmentReady && threadColdError && conversationConfirmed && (!thread || (!thread.archived && thread.state === "active")),
  );
  const isExecutionThread = Boolean(
    conversation.data?.conversation.threadId || (threadChat && threadChat.thread.kind !== "discussion") || (thread && thread.kind !== "discussion"),
  );
  const repositoryBindings = sessionRepositoryBindings(conversation.data?.conversation, project, thread);
  const threadReadOnly = Boolean(threadId && !threadColdCachedFallback && (!thread || thread.archived || thread.state !== "active" || threadQuery.isError));
  const threadWorkspaceOpen = Boolean(thread && searchParams.get("workspace") === "1");
  const normalizeThreadRoute = Boolean(
    !assistant && !threadChat && !newDiscussion && project && conversationId && thread && !threadQuery.isError && project.mainConversationId !== conversationId && thread.id === conversationId && thread.workspaceId === workspaceId && thread.projectId === project.id,
  );
  const setThreadWorkspace = (open: boolean) => {
    if (threadChat?.onWorkspaceViewChange) {
      threadChat.onWorkspaceViewChange(open);
      return;
    }
    if (threadChat && open) {
      threadChat.onOpenWorkspace();
      return;
    }
    setSearchParams((current) => {
      const next = new URLSearchParams(current);
      if (open) next.set("workspace", "1");
      else next.delete("workspace");
      return next;
    });
  };
  const openThreadMain = () => {
    if (!thread) return;
    setSearchParams((current) => {
      const next = new URLSearchParams(current);
      if (thread.parentConversationId) next.set("conversation", thread.parentConversationId);
      else next.delete("conversation");
      next.delete("projectRole");
      next.delete("workspace");
      next.delete("files");
      return next;
    });
  };

  return {
    conversationQuery,
    history,
    historyBlocksSend,
    conversationNotFound,
    localSyncEnabled,
    onOutboxAcceptedRef,
    localSync,
    invalidThreadConversation,
    conversation,
    conversationConfirmed,
    hasRunningOrQueuedTurn,
    threadId,
    threadQuery,
    thread,
    isExecutionThread,
    repositoryBindings,
    threadReadOnly,
    threadWorkspaceOpen,
    normalizeThreadRoute,
    setThreadWorkspace,
    openThreadMain,
  };
}

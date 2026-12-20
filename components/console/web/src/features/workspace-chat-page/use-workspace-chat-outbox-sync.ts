import { useCallback, useMemo, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { useConsoleStateQueryClient as useQueryClient } from "../../components/console-state-provider";
import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import type { AgentAvatarState } from "../../components/agent-avatar";
import { acpWorkModeConfiguration } from "../../components/agent-acp-timeline";
import { useComposerFiles } from "../../components/composer-files";
import { useI18n } from "../../components/use-i18n";
import { chatQueryKey, type ExecutionEnvironment } from "../../lib/execution-environment";
import type { AgentEnvironmentState } from "../../lib/agent-environment-readiness";
import { sessionMembers } from "../../lib/chat-runtime-usage";
import type { StoredOutboxMutation } from "../../lib/local-chat-store/protocol";
import { platformAssistantMemberUsage } from "../../lib/platform-assistant-employee";
import { ensureCloudSandboxReadyForPreparation } from "../../lib/seamless-sandbox-send";
import type { AgentWorkMode, ChatConversationDetail, ChatConversationMessage, ChatConversationTurn, DevelopmentEnvironment, RoleAgentSession, TaskSnapshot } from "../../lib/types";
import { useWorkspaceChatStream } from "../workspace-chat/use-workspace-chat-stream";
import type { EmbeddedAssistant } from "../workspace-chat/workspace-chat-helpers";
import type { ThreadChatContext } from "../workspace-chat/workspace-chat-thread-shell";

interface WorkspaceChatOutboxSyncInput {
  assistant?: EmbeddedAssistant;
  threadChat?: ThreadChatContext;
  workspaceId: string;
  conversationId: string;
  projectId: string;
  project?: ChatProject;
  thread?: ChatProjectThread;
  newDiscussion: boolean;
  newDraftScope?: string;
  runtimeId?: string;
  isAgentSession: boolean;
  isExecutionThread: boolean;
  isCompanionEnvironment: boolean;
  cloudEnvironmentReady: boolean;
  cloudState: AgentEnvironmentState;
  cloudChatAccessible: boolean;
  threadReadOnly: boolean;
  employeeBlocked: boolean;
  typing: boolean;
  sendMessagePending: boolean;
  dispatchMentionPending: boolean;
  activeTurn?: ChatConversationTurn;
  hasRunningOrQueuedTurn: boolean;
  hasDormantRunningTurn: boolean;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  chatStreamScope: string;
  rawAssistantRuntimeScope: string;
  machinesData?: DevelopmentEnvironment[];
  conversationData?: ChatConversationDetail;
  conversationNotFound: boolean;
  conversationQueryError: boolean;
  refetchConversation: () => Promise<unknown>;
  conversationConfirmed: boolean;
  invalidThreadConversation: boolean;
  preparationReadyForDisplay: boolean;
  tasksData?: TaskSnapshot[];
  workflowTaskIds: string[];
  messages: ChatConversationMessage[];
  roleSessions?: RoleAgentSession[];
  searchParams: URLSearchParams;
  setSearchParams: (next: URLSearchParams | ((current: URLSearchParams) => URLSearchParams), options?: { replace?: boolean }) => void;
  setPendingUploadSend: Dispatch<SetStateAction<{ scope: string; fallbackScope?: string } | undefined>>;
  setProjectSettingsTab: Dispatch<SetStateAction<"general" | "agents" | "repositories" | undefined>>;
  setWorkMode: Dispatch<SetStateAction<AgentWorkMode>>;
  setPendingPrompt: Dispatch<SetStateAction<string>>;
  setChatStream: Dispatch<SetStateAction<{ scope: string; connected: boolean } | undefined>>;
  setLiveScheduleProposalIds: Dispatch<SetStateAction<ReadonlySet<string>>>;
  prepareConversation: (key: string) => Promise<ChatConversationDetail>;
  verifyThreadConversation: (detail: ChatConversationDetail) => ChatConversationDetail;
  moveDraft: (id: string) => void;
  onOutboxAcceptedRef: MutableRefObject<(item: StoredOutboxMutation, detail: ChatConversationDetail) => void>;
  cloudEnvironmentAvailableRef: MutableRefObject<boolean>;
  conversationScopeRef: MutableRefObject<string>;
  resolvedProjectMainRef: MutableRefObject<{ projectId: string; conversationId: string } | undefined>;
  promotedConversationRef: MutableRefObject<{ sourceId: string; targetId: string; runtimeScope: string } | undefined>;
  justPreparedConversationRef: MutableRefObject<string>;
  preparedContextTransition: MutableRefObject<string>;
  workModeValueRef: MutableRefObject<AgentWorkMode>;
  workModeDirtyRef: MutableRefObject<boolean>;
  moveComposerFilesContextRef: MutableRefObject<((id: string) => void) | undefined>;
}

/**
 * Coordinates composer file uploads, outbox acceptance redirects, SSE streaming, and live usage metrics.
 */
export function useWorkspaceChatOutboxSync(input: WorkspaceChatOutboxSyncInput) {
  const {
    assistant,
    threadChat,
    workspaceId,
    conversationId,
    projectId,
    project,
    thread,
    newDiscussion,
    newDraftScope,
    runtimeId,
    isAgentSession,
    isExecutionThread,
    isCompanionEnvironment,
    cloudEnvironmentReady,
    cloudState,
    cloudChatAccessible,
    threadReadOnly,
    employeeBlocked,
    typing,
    sendMessagePending,
    dispatchMentionPending,
    activeTurn,
    hasRunningOrQueuedTurn,
    hasDormantRunningTurn,
    executionEnvironment,
    executionEnvironmentScope,
    chatStreamScope,
    rawAssistantRuntimeScope,
    machinesData,
    conversationData,
    conversationNotFound,
    conversationQueryError,
    refetchConversation,
    conversationConfirmed,
    invalidThreadConversation,
    preparationReadyForDisplay,
    tasksData,
    workflowTaskIds,
    messages,
    roleSessions,
    searchParams,
    setSearchParams,
    setPendingUploadSend,
    setProjectSettingsTab,
    setWorkMode,
    setPendingPrompt,
    setChatStream,
    setLiveScheduleProposalIds,
    prepareConversation,
    verifyThreadConversation,
    moveDraft,
    onOutboxAcceptedRef,
    cloudEnvironmentAvailableRef,
    conversationScopeRef,
    resolvedProjectMainRef,
    promotedConversationRef,
    justPreparedConversationRef,
    preparedContextTransition,
    workModeValueRef,
    workModeDirtyRef,
    moveComposerFilesContextRef,
  } = input;

  const { t } = useI18n();
  const queryClient = useQueryClient();

  const canUploadFilesInComposer = Boolean(
    isAgentSession &&
      !threadReadOnly &&
      cloudChatAccessible &&
      (!conversationId || conversationConfirmed || (!cloudEnvironmentReady && !conversationNotFound && !invalidThreadConversation)),
  );
  const ensureUploadEnvironmentReady = useCallback(async () => {
    const readyEnv = await ensureCloudSandboxReadyForPreparation(
      machinesData?.[0],
      () => queryClient.invalidateQueries({ queryKey: ["personal-development-environment"] }),
      undefined,
      workspaceId,
    );
    cloudEnvironmentAvailableRef.current = true;
    if (readyEnv) {
      queryClient.setQueryData(["personal-development-environment"], [readyEnv]);
    }
    if (conversationId && conversationQueryError && !conversationNotFound) {
      void refetchConversation();
    }
  }, [machinesData, queryClient, workspaceId, conversationId, conversationQueryError, conversationNotFound, refetchConversation, cloudEnvironmentAvailableRef]);

  const composerFiles = useComposerFiles({
    workspaceId,
    conversationId,
    runtimeId,
    projectId: projectId || undefined,
    environment: executionEnvironment,
    draftScope: newDraftScope,
    enabled: canUploadFilesInComposer,
    disabled: typing || threadReadOnly || employeeBlocked,
    repositoryScope: isExecutionThread ? "conversation" : "project",
    allowClone: !projectId && !isCompanionEnvironment,
    disableRepositories: isCompanionEnvironment,
    ready: preparationReadyForDisplay,
    environmentReady: cloudEnvironmentReady,
    ensureEnvironmentReady: isAgentSession && executionEnvironment.kind === "cloud" ? ensureUploadEnvironmentReady : undefined,
    onManageRepositories: !assistant && project && !project.archived && !threadReadOnly && cloudEnvironmentReady ? () => setProjectSettingsTab("repositories") : undefined,
    prepareConversation: (key) => prepareConversation(key),
    onPrepared: (detail) => {
      verifyThreadConversation(detail);
      const previousScope = conversationScopeRef.current;
      const preparedScope = `${workspaceId}\u0000${executionEnvironmentScope}\u0000${detail.conversation.id}`;
      setPendingUploadSend((current) =>
        current?.scope === previousScope || current?.fallbackScope === previousScope ? { scope: preparedScope, fallbackScope: previousScope } : current,
      );
      if (project && !newDiscussion) resolvedProjectMainRef.current = { projectId: project.id, conversationId: detail.conversation.id };
      if (!conversationId) {
        promotedConversationRef.current = { sourceId: conversationId, targetId: detail.conversation.id, runtimeScope: rawAssistantRuntimeScope };
        justPreparedConversationRef.current = detail.conversation.id;
      }
      preparedContextTransition.current = `${workspaceId}\u0000${detail.conversation.id}`;
      moveDraft(detail.conversation.id);
      queryClient.setQueryData(chatQueryKey(workspaceId, detail.conversation.id, executionEnvironmentScope), detail);
      void queryClient.invalidateQueries({ queryKey: ["chat-conversations", workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["chat-projects", workspaceId] });
      const next = new URLSearchParams(searchParams);
      next.set("conversation", detail.conversation.id);
      next.set("mode", "agent");
      next.delete("new");
      next.delete("projectRole");
      next.delete("focus");
      next.delete("seed");
      setSearchParams(next, { replace: true });
    },
  });
  moveComposerFilesContextRef.current = composerFiles.moveContext;

  onOutboxAcceptedRef.current = (item, detail) => {
    void queryClient.invalidateQueries({ queryKey: ["chat-action-mode", workspaceId, detail.conversation.id], refetchType: "all" });
    const sameScope =
      (!conversationId && !item.request.conversationId && item.projectId === (projectId || undefined)) ||
      (Boolean(conversationId) && conversationId === item.request.conversationId);
    if (!sameScope) {
      void queryClient.invalidateQueries({ queryKey: ["chat-conversations", workspaceId] });
      return;
    }
    composerFiles.moveContext(detail.conversation.id);
    const submittedWorkMode = item.request.workMode ?? "default";
    if (isAgentSession && workModeValueRef.current === submittedWorkMode) {
      workModeDirtyRef.current = false;
      const acceptedTurn = detail.turns?.at(-1);
      const accepted = acpWorkModeConfiguration(detail.events, acceptedTurn?.id)?.currentWorkMode ?? acceptedTurn?.workMode ?? submittedWorkMode;
      workModeValueRef.current = accepted;
      setWorkMode(accepted);
    }
    void queryClient.invalidateQueries({ queryKey: ["chat-projects", workspaceId] });
    void queryClient.invalidateQueries({ queryKey: ["chat-conversations", workspaceId] });
    if (!cloudEnvironmentReady) {
      void queryClient.invalidateQueries({ queryKey: ["personal-development-environment"] });
    }
    setPendingPrompt("");
    if (!conversationId) moveDraft(detail.conversation.id);
    const next = new URLSearchParams(searchParams);
    next.set("mode", detail.conversation.type === "assistant_chat" ? "assistant" : "agent");
    next.set("conversation", detail.conversation.id);
    next.delete("new");
    next.delete("projectRole");
    if (!threadChat && (newDiscussion || detail.conversation.projectRole === "discussion" || thread?.kind === "discussion")) {
      const mainId = project?.mainConversationId || thread?.parentConversationId;
      if (mainId) next.set("conversation", mainId);
      else next.delete("conversation");
      next.set("panel", "threads");
      next.set("thread", detail.conversation.id);
      next.set("threadView", "chat");
      void queryClient.invalidateQueries({ queryKey: ["chat-project-threads", workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["chat-project-workbench", workspaceId] });
    }
    next.delete("focus");
    next.delete("seed");
    setSearchParams(next, { replace: true });
  };

  const typingState: AgentAvatarState = sendMessagePending || dispatchMentionPending ? "listening" : activeTurn?.status === "running" ? "working" : "thinking";
  const typingLabel =
    typingState === "working"
      ? t("chat.workspaceChatPage.fusionHarnessAtWork")
      : typingState === "listening"
        ? t("chat.workspaceChatPage.fusionHarnessIsReceivingRequests")
        : t("chat.workspaceChatPage.fusionHarnessIsThinking");
  const runningMachines = (machinesData ?? []).filter((item) => item.ready);
  const conversationTasks = (tasksData ?? []).filter((task) => task.workspaceId === workspaceId && workflowTaskIds.includes(task.taskId));
  const activeTasks = (threadChat ? conversationTasks : tasksData ?? []).filter((item) => item.status === "running" || item.status === "creating" || item.status === "paused");
  const runningCount = activeTasks.length;
  const liveMembers = useMemo(() => {
    const members = sessionMembers(messages, roleSessions ?? [], t);
    const platform = platformAssistantMemberUsage(conversationData?.turns ?? [], t, conversationData?.builtinEmployees);
    return platform ? [...members, platform] : members;
  }, [messages, roleSessions, conversationData?.turns, conversationData?.builtinEmployees, t]);
  const runtimeUsage = conversationData?.runtimeUsage;
  const liveCount = activeTasks.length + liveMembers.length + (runtimeUsage?.skills.length ?? 0) + (runtimeUsage?.mcp.length ?? 0) + (runtimeUsage?.processes.length ?? 0);
  const liveRunning =
    activeTasks.length > 0 ||
    (conversationData?.turns ?? []).some((turn) => turn.status === "running" || turn.status === "queued") ||
    liveMembers.some((member) => member.state === "working") ||
    Boolean(runtimeUsage?.mcp.some((server) => server.activeCalls > 0) || runtimeUsage?.processes.some((process) => process.state === "running"));

  useWorkspaceChatStream({
    workspaceId,
    conversationId,
    executionEnvironmentScope,
    chatStreamScope,
    cloudEnvironmentReady,
    cloudState,
    cloudChatAccessible,
    hasRunningOrQueuedTurn,
    hasDormantRunningTurn,
    conversationLoadedId: conversationData?.conversation.id,
    setChatStream,
    setLiveScheduleProposalIds,
  });

  return {
    canUploadFilesInComposer,
    composerFiles,
    typingState,
    typingLabel,
    runningMachines,
    conversationTasks,
    activeTasks,
    runningCount,
    liveMembers,
    runtimeUsage,
    liveCount,
    liveRunning,
  };
}

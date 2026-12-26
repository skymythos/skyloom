import { readChatLocation } from "../lib/chat-location";
import {
  type WorkspaceChatMentionRetry,
  type WorkspaceChatRetryRequest,
  useWorkspaceChatDraftBridge,
} from "../features/workspace-chat-page/use-workspace-chat-draft-bridge";
import { useWorkspaceChatProjects } from "../features/workspace-chat-page/use-workspace-chat-projects";
import { useWorkspaceChatConversation } from "../features/workspace-chat-page/use-workspace-chat-conversation";
import { useWorkspaceChatModelRuntime } from "../features/workspace-chat-page/use-workspace-chat-model-runtime";
import { useWorkspaceChatOutboxSync } from "../features/workspace-chat-page/use-workspace-chat-outbox-sync";
import { useWorkspaceChatComposerPanel } from "../features/workspace-chat-page/use-workspace-chat-composer-panel";
import { useWorkspaceChatCatalogs } from "../features/workspace-chat-page/use-workspace-chat-catalogs";
import { type EditingHistoryMessageState } from "../features/workspace-chat-page/use-workspace-chat-history-edit";
import { useWorkspaceChatInteractions } from "../features/workspace-chat-page/use-workspace-chat-interactions";
import { buildWorkspaceChatContextDivider } from "../features/workspace-chat-page/workspace-chat-conversation-pane";
import { renderWorkspaceChatView } from "../features/workspace-chat-page/workspace-chat-page-view";
import {
  renderWorkspaceChatMessageThreads,
  renderWorkspaceChatStructuredQuestion,
  useWorkspaceChatLiveSetup,
} from "../features/workspace-chat-page/workspace-chat-live-setup";
import { navigateForChatAction } from "../features/workspace-chat-page/workspace-chat-preparation";
import { SkybotArchivePage } from "./skybot-archive-page";
import { adaptivePollInterval } from "../lib/query-feedback";
import { usePlatformResourceDrafts } from "../components/use-platform-resource-drafts";
import { resourceKindNames } from "../components/platform-resource-workspace";
import type { PlatformResourceDraft, PlatformResourceKind } from "../lib/platform-resource-draft";
import { platformAssistantMention, isPlatformAssistantMention } from "../lib/platform-assistant-employee";
import { LocalizedError } from "../lib/i18n-errors";
import { agentEnvironmentState } from "../lib/agent-environment-readiness";
import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "../components/console-state-provider";
import type { ChatPromptInputHandle, ChatAgentMention } from "../components/chat-prompt-input";
import { chatDraftKey } from "../lib/chat-draft-transfer";
import type { ThreadChatHeader, ThreadChatInfo } from "../components/project-thread-detail";
import { ThreadChatPaneShell, type ChatFileEntry, type ThreadChatContext } from "../features/workspace-chat/workspace-chat-thread-shell";
import { colleagueApi } from "../lib/colleague-api";
import { colleagueQueryKey } from "../store/colleague-store";
import { ApiClientError, isResourceAccessError } from "../api/errors";
import { useComposerCapabilities } from "../components/composer-capabilities";
import { PageFrame, PageHeader, PageState } from "../components/product/page";
import type { ChatFeedback } from "../lib/i18n/chat-feedback";
import { useI18n } from "../components/use-i18n";
import { isChatAgentServerUnavailable } from "../lib/agent-conversation-availability";
import { visibleAssistantMessage } from "../lib/assistant-message-context";
import { useCallback, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { type FileReference } from "../components/session-editor-state";
import { Button } from "../components/ui/button";
import { useSkybotScheduleProposalController } from "../components/skybot-schedule-proposal-card";
import { ChatExecutionWorkspace } from "../components/chat-execution-details";
import { acpWorkModeConfiguration } from "../components/agent-acp-timeline";
import { stripScheduledPromptEnvelope } from "../lib/skybot-schedule-cadence";
import { useConsolePreferences } from "../components/console-preferences";
import type { ChatTeamSelection } from "../components/chat-team-picker";
import { useChatDraftMetadata, useWorkspaceChatNonTextDraftStore, useWorkspaceChatTextDraftChannel } from "../components/workspace-chat-draft-provider";
import type { ChatProjectThread } from "../api/chat-projects";
import { listCollaborationRuns } from "../api/collaboration-runs";
import type { RoleWorkIntent } from "../components/role-work-intent";
import { chatQueryKey, executionEnvironmentKey, parseExecutionEnvironment } from "../lib/execution-environment";
import { listDevelopmentEnvironments, deliverChatQuestion, getSandboxRuntimeOptions, respondChatQuestion, sendChatMessage as sendChatMessageRequest } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type { AgentActionMode, AgentWorkMode, ChatActionProposal, ChatConversationDetail, ChatConversationType } from "../lib/types";
import { useQuickChatDraft } from "../components/use-quick-chat-draft";
import { useConversationPreparation } from "../components/session-preparation";
import { type SessionInspectorTab } from "../features/workspace-chat/agent-session-inspector";
import { useRoleAgentCollaboration } from "../features/workspace-chat/use-role-agent-collaboration";
import { useWorkspaceChatMutations } from "../features/workspace-chat/use-workspace-chat-mutations";
import { type ChatSourceAnchor, useWorkspaceChatTimeline } from "../features/workspace-chat/use-workspace-chat-timeline";
import { mainChatAnchorId } from "../features/workspace-chat/workspace-chat-message-stream";
import { useWorkspaceChatUrlSync } from "../features/workspace-chat/use-workspace-chat-url-sync";
import { useWorkspaceChatLifecycle } from "../features/workspace-chat/use-workspace-chat-lifecycle";
import { useWorkspaceChatQueueActions } from "../features/workspace-chat/use-workspace-chat-queue-actions";
import { latestTurn, matchesThreadConversation, sameRoleAgentArtifactConfiguration, type AssistantCreationStageOneConfig, type AssistantDraftStore, type EmbeddedAssistant } from "../features/workspace-chat/workspace-chat-helpers";
import type { ChatTeamStartState } from "../lib/chat-team-templates";

export { sameRoleAgentArtifactConfiguration };
export type { AssistantCreationStageOneConfig, AssistantDraftStore, EmbeddedAssistant };

export function WorkspaceChatPage({ assistant }: { assistant?: EmbeddedAssistant } = {}) {
  const { t } = useI18n();
  const { chatDetailMode } = useConsolePreferences();
  const [params] = useSearchParams();
  const { workspaceId = "" } = useParams();
  if (!assistant && parseExecutionEnvironment(params.get("environment")).kind === "machine") {
    return <PageFrame><PageHeader title="Agent Sandbox" /><PageState kind="error" title={t("environment.cloudOnly.disabled")} description={t("environment.cloudOnly.description")} action={<Button asChild><Link to={`/w/${workspaceId}/chat`}>{t("environment.cloudOnly.useCloudSandbox")}</Link></Button>} /></PageFrame>;
  }
  if (!assistant && readChatLocation(params).view === "archived") {
    return <SkybotArchivePage />;
  }
  return <ChatExecutionWorkspace suppressed={chatDetailMode === "verbose"} scopeKey={`${assistant ? "assistant" : "chat"}:${assistant?.workspaceId ?? workspaceId}:${assistant?.draftScope ?? ""}`}><WorkspaceChatContent assistant={assistant} /></ChatExecutionWorkspace>;
}

/** 每个标签复用完整聊天能力；内部文件视图状态不能把全局路由切换成另一个会话。 */
function ThreadChatPane(props: { thread: ChatProjectThread; header: ThreadChatHeader; info: ThreadChatInfo; onOpenWorkspace: () => void; workspaceView?: boolean; onWorkspaceViewChange?: (open: boolean) => void; sourceAnchor?: ChatSourceAnchor; fileEntry?: ChatFileEntry }) {
  return <ThreadChatPaneShell {...props} renderContent={(threadChat) => <WorkspaceChatContent threadChat={threadChat} />} />;
}

function WorkspaceChatContent({ assistant, threadChat }: { assistant?: EmbeddedAssistant; threadChat?: ThreadChatContext }) {
  const { t, formatDateTime } = useI18n();
  const { chatDetailMode } = useConsolePreferences();
  const [messageSearchRequest, setMessageSearchRequest] = useState(0);
  const { workspaceId: routeWorkspaceId = "" } = useParams();
  const workspaceId = threadChat?.thread.workspaceId ?? assistant?.workspaceId ?? routeWorkspaceId;
  const workspaceDraftStore = useWorkspaceChatNonTextDraftStore();
  const workspaceTextDraftChannel = useWorkspaceChatTextDraftChannel();
  // 保留草稿不等于允许继续执行；异步准备后的写入口也读取最新的 Thread 可写状态。
  const threadReadOnlyRef = useRef(false);
  const cloudEnvironmentAvailableRef = useRef(false);
  const cloudChatAccessibleRef = useRef(false);
  const assertThreadWritable = useCallback(() => {
    if (threadReadOnlyRef.current) throw new LocalizedError("chat.threadWorkspace.readOnly");
    if (!cloudChatAccessibleRef.current) throw new LocalizedError("chat.preparation.waiting");
  }, []);
  const navigate = useNavigate();
  const [routeParams, setRouteParams] = useSearchParams();
  const [threadParams, setThreadParams] = useState(() => new URLSearchParams(threadChat ? {
    mode: "agent", project: threadChat.thread.projectId, conversation: threadChat.thread.id,
  } : {}));
  const requestedThreadWorkspace = threadChat?.workspaceView;
  const searchParams = threadChat ? threadParams : assistant?.params ?? routeParams;
  const searchKey = searchParams.toString();
  const pendingParams = useRef({ source: searchKey, current: searchParams });
  if (pendingParams.current.source !== searchKey) pendingParams.current = { source: searchKey, current: searchParams };
  const paneRef = useRef<HTMLDivElement>(null);
  const sessionToolsTriggerRef = useRef<HTMLButtonElement>(null);
  const collaborationTriggerRef = useRef<HTMLButtonElement>(null);
  const workspacePanelId = useId();
  const liveTriggerRef = useRef<HTMLButtonElement>(null);
  const chatHeaderToolsRef = useRef<HTMLDivElement>(null);
  const sessionToolReturnRef = useRef<HTMLElement | null>(null);
  const workspaceReturnRef = useRef<HTMLElement | null>(null);
  const pendingSessionToolRef = useRef<(() => void) | undefined>(undefined);
  const verifyThreadConversation = (detail: ChatConversationDetail) => {
    if (threadChat && !matchesThreadConversation(detail, threadChat.thread)) throw new ApiClientError(403, "chat.thread_scope_mismatch", "Conversation scope mismatch", null);
    return detail;
  };
  const setSearchParams = (next: URLSearchParams | ((current: URLSearchParams) => URLSearchParams), options?: { replace?: boolean }) => {
    // 同一轮子 Thread 回执与父入口清理按最新参数合并，避免后一个 Effect 写回旧快照。
    const current = pendingParams.current.current;
    const resolved = typeof next === "function" ? next(new URLSearchParams(current)) : next;
    if (resolved.toString() === current.toString()) return;
    pendingParams.current.current = resolved;
    if (threadChat) setThreadParams(resolved);
    else if (assistant) assistant.onParamsChange(resolved);
    else setRouteParams(resolved, options);
  };
  const conversationId = searchParams.get("conversation") ?? "";
  const executionEnvironment = useMemo(() => parseExecutionEnvironment(assistant ? null : searchParams.get("environment")), [Boolean(assistant), searchParams.get("environment")]);
  const executionEnvironmentScope = executionEnvironmentKey(executionEnvironment);
  const projectId = searchParams.get("project") ?? "";
  const newDiscussion = !conversationId && Boolean(projectId) && searchParams.get("projectRole") === "discussion";
  const requestedConversationType: ChatConversationType = searchParams.get("mode") === "assistant" ? "assistant_chat" : "agent_session";
  const queryClient = useQueryClient();
  const inputRef = useRef<ChatPromptInputHandle>(null);
  const pendingEntryFocus = useRef(false);
  const composerContainerRef = useRef<HTMLDivElement>(null);
  const attachmentInputRef = useRef<HTMLInputElement>(null);
  const [localPreview, setLocalPreview] = useState<FileReference>();
  const [editingHistoryMessage, setEditingHistoryMessage] = useState<EditingHistoryMessageState | null>(null);
  const forkTriggerRef = useRef<HTMLButtonElement | null>(null);
  const activeCancelPromiseRef = useRef<Promise<unknown> | null>(null);
  const cleanRetryKeyRef = useRef("");
  const questionResponseRetryRef = useRef<{ signature: string; idempotencyKey: string } | null>(null);
  const [assistantQuestionDrafts, setAssistantQuestionDrafts] = useState<Record<string, Record<string, unknown>>>({});
  const handleAssistantQuestionDraftChange = useCallback((scopedKey: string, next: Record<string, unknown>) => {
    setAssistantQuestionDrafts((current) => ({ ...current, [scopedKey]: next }));
  }, []);
  const structuredQuestionRetryRef = useRef(new Map<string, string>());
  const retryRequestRef = useRef<WorkspaceChatRetryRequest | null>(null);
  const mentionRetryRef = useRef<WorkspaceChatMentionRetry | null>(null);
  const [teamSelection, setTeamSelection] = useState<ChatTeamSelection>();
  const [mentionWorkIntent, setMentionWorkIntent] = useState<RoleWorkIntent>("discussion");
  const preparedTeamRef = useRef<{ conversationId: string; state: ChatTeamStartState } | undefined>(undefined);
  const preparedMentionRef = useRef<{ idempotencyKey: string; conversationId: string } | undefined>(undefined);
  const [editingTurnId, setEditingTurnId] = useState("");
  const [editingTurnText, setEditingTurnText] = useState("");
  const [fileReferences, setFileReferences] = useState<FileReference[]>([]);
  const [referenceError, setReferenceError] = useState<ChatFeedback>("");
  const [pendingPrompt, setPendingPrompt] = useState("");
  const [pendingQueued, setPendingQueued] = useState(false);
  const [skillPickerRequest, setSkillPickerRequest] = useState(0);
  const [predictionCatalogOpen, setPredictionCatalogOpen] = useState(false);
  const [catalogDemandWorkspace, setCatalogDemandWorkspace] = useState("");
  const [contextOpen, setContextOpen] = useState(false);
  const [liveOpen, setLiveOpen] = useState(false);
  const [tasksOpen, setTasksOpen] = useState(true);
  const [actionMode, setActionMode] =
    useState<AgentActionMode>("smart_approval");
  // 输入区重建时保留未发送的授权选择，仅在切换会话时重新初始化。
  const actionModeInitializedScopeRef = useRef("");
  const [workMode, setWorkMode] = useState<AgentWorkMode>("default");
  const workModeScopeRef = useRef("");
  const workModeDirtyRef = useRef(false);
  const workModeValueRef = useRef<AgentWorkMode>("default");
  const conversationScopeRef = useRef("");
  const mountedRef = useRef(true);
  const preparationAbortRef = useRef<AbortController | undefined>(undefined);
  const justPreparedConversationRef = useRef("");
  const [pendingFirstPreparation, setPendingFirstPreparation] = useState<{ scope: string; conversationId: string; kind: "send" | "mention" }>();
  const [pendingUploadSend, setPendingUploadSend] = useState<{ scope: string; fallbackScope?: string }>();
  const firstResumeRef = useRef(false);
  const fileTriggerRef = useRef<HTMLButtonElement>(null);
  const [workspaceLayout, setWorkspaceLayout] = useState<"columns" | "stacked">("columns");
  const [proposalDecisionErrorId, setProposalDecisionErrorId] = useState<string>();
  const [selectedWorkflowTaskId, setSelectedWorkflowTaskId] = useState<string>();
  const identity = useCurrentIdentity();
  const quickChatDraft = useQuickChatDraft(identity.data?.userId ?? "", workspaceId, executionEnvironmentScope, !assistant && requestedConversationType === "agent_session" && !projectId && !conversationId ? searchParams.get("draft") : null);
  const newDraftScope = newDiscussion ? "discussion" : requestedConversationType === "agent_session" && !conversationId && !projectId && !assistant && quickChatDraft.draftId ? `quick:${quickChatDraft.draftId}` : undefined;
  const metadataKey = chatDraftKey(workspaceId, executionEnvironmentScope, projectId, conversationId || (newDraftScope ? `new:${newDraftScope}` : ""), requestedConversationType);
  const workspaceScope = `${identity.data?.userId ?? ""}\0${metadataKey}`;
  const draftMetadata = useChatDraftMetadata(metadataKey, assistant ? undefined : workspaceDraftStore);
  const selectedMention = draftMetadata.metadata.mention;
  const setSelectedMention = useCallback((mention?: ChatAgentMention) => draftMetadata.update(current => ({ ...current, mention })), [draftMetadata.update]);
  const selectedEmployeeId = assistant ? undefined : draftMetadata.metadata.employeeId ?? searchParams.get("employeeId") ?? undefined;
  const bridge = useWorkspaceChatDraftBridge({
    assistant,
    hasThreadChat: Boolean(threadChat),
    workspaceId,
    userId: identity.data?.userId,
    conversationId,
    projectId,
    requestedConversationType,
    executionEnvironmentScope,
    newDraftScope,
    selectedEmployeeId,
    metadataKey,
    workspaceScope,
    draftMetadata,
    workspaceDraftStore,
    workspaceTextDraftChannel,
    searchParams,
    inputRef,
    forkTriggerRef,
    fileTriggerRef,
    workspaceReturnRef,
    justPreparedConversationRef,
  });
  const {
    inspectorOpen, inspectorTab, setInspector, setInspectorOpen, setInspectorTab,
    revealReference, revealChanges, setRevealReference, setRevealChanges,
    setWorkspacePanel, workspaceOpen, workspaceMounted, filesExpanded, openWorkspace, closeWorkspace,
    sidecarSource, setSidecarSource, sidecarTransferRef, sidecarTransferPending, setSidecarTransferPending,
    activeSidecar, sidecarScope, closeSidecar, newRuntimeScope, runtimeChoices, setRuntimeChoices,
    moveModelSelectionRef, inputDraftKey, draftChannel, externalInput, hasInputText, getInput, setInput,
    inputDraft, skillReferences, mcpSelection, setSkillReferences, setMCPSelection,
    restoreCapabilityReferences, moveDraft, messageDraft, referenceFocus, setReferenceFocus,
    agentCandidateId, agentCandidateVersion, agentCandidateName, clearAgentCandidate,
    fileScope, setFileScopeChoice, setFileScope, fileEntry, setFileEntry, handledFileEntry, chatStream, setChatStream,
    chatStreamScope, rawAssistantRuntimeScope, promotedConversationRef, assistantRuntimeScope,
    executionDetailSource, executionDetails, conversationPaneRef, locateConversationMessageImplRef,
    locateConversationMessage,
  } = bridge;
  const employeeScope = { workspaceId, ownerId: identity.data?.userId ?? "" };
  const employee = useQuery({
    queryKey: colleagueQueryKey(employeeScope, "employee", selectedEmployeeId),
    queryFn: ({ signal }) => colleagueApi.get({ ...employeeScope, employeeId: selectedEmployeeId! }, signal),
    enabled: Boolean(selectedEmployeeId && identity.isSuccess && !identity.isError),
    retry: false,
  });
  const employeeBlocked = Boolean(selectedEmployeeId && (!identity.isSuccess || identity.isError || !employee.isSuccess || employee.isError || employee.data?.id !== selectedEmployeeId));
  // Embedded assistants always target platform chat even if their host page has a machine query.
  const mutationEnvironment = assistant ? executionEnvironment : undefined;
  const sendChatMessage = (...args: Parameters<typeof sendChatMessageRequest>) => {
    assertThreadWritable();
    if (employeeBlocked) throw new LocalizedError("chat.workspaceChatPage.employeeUnavailable");

      if (args.length === 16) args.pop();
      while (args.length > 4 && args.at(-1) === undefined) args.pop();

    if (selectedEmployeeId && !args[16]) {
      while (args.length < 16) args.push(undefined);
      args[16] = selectedEmployeeId;
    }
    return sendChatMessageRequest(...args).then(verifyThreadConversation);
  };
  const environmentConversationType = queryClient.getQueryData<ChatConversationDetail>(chatQueryKey(workspaceId, conversationId, executionEnvironmentScope))?.conversation.type ?? requestedConversationType;
  const machines = useQuery({
    queryKey: ["personal-development-environment"],
    queryFn: () => listDevelopmentEnvironments(),
    enabled: !assistant && environmentConversationType === "agent_session" && executionEnvironment.kind !== "machine",
    retry: false,
    staleTime: 15_000,
    refetchInterval: adaptivePollInterval({
      baseMs: 5_000,
      idleMs: 60_000,
      maxMs: 60_000,
      when: (query) => query.state.status === "error" || agentEnvironmentState(query.state.data?.[0], false, false) !== "ready",
    }),
  });
  const runtimeIdRef = useRef<string | undefined>(undefined);
  const {
    cloudState,
    activeMachine,
    isCompanionEnvironment,
    companionFilesAccess,
    companionRepositoryAccess,
    cloudEnvironmentReady,
    cloudChatAccessible,
    environmentRechecking,
    onRepositoryValidityChange,
    quickRepositoriesValid,
    resolvedProjectMainRef,
    projects,
    project,
    projectMainSelected,
    mainWorkbench,
    threadsPanelOpen,
    updateThreadPanel,
    overviewFocus,
    closeThreadPanel,
    openThreadsPanel,
    openOverviewFromA2ui,
    targetMainProject,
    mainConversation,
    moveComposerFilesContextRef,
    preparedContextTransition,
    prepareConversation,
    waitForPreparedConversation,
  } = useWorkspaceChatProjects({
    assistant, threadChat, workspaceId, userId: identity.data?.userId, identitySuccess: identity.isSuccess,
    conversationId, projectId, newDiscussion, environmentConversationType, executionEnvironment, executionEnvironmentScope,
    machinesData: machines.data, machinesPending: machines.isPending, machinesError: machines.isError,
    searchParams, setSearchParams, quickChatDraft, employeeBlocked, runtimeIdRef, mountedRef,
    conversationScopeRef, preparationAbortRef, firstResumeRef, justPreparedConversationRef,
    setPendingFirstPreparation, setInspectorOpen, cloudEnvironmentAvailableRef, cloudChatAccessibleRef,
    assertThreadWritable, newDraftScope,
  });
  const {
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
  } = useWorkspaceChatConversation({
    assistant, threadChat, workspaceId, userId: identity.data?.userId, identityPending: identity.isPending,
    conversationId, projectId, project, newDiscussion, requestedConversationType, environmentConversationType,
    executionEnvironment, executionEnvironmentScope, cloudChatAccessible, cloudEnvironmentReady, cloudState,
    activeMachine, chatStream, chatStreamScope, referenceFocus, setReferenceFocus, conversationScopeRef,
    searchParams, setSearchParams, verifyThreadConversation,
  });
  threadReadOnlyRef.current = threadReadOnly;
  const [projectSettingsTab, setProjectSettingsTab] = useState<"general" | "agents" | "repositories" | undefined>();
  const pendingRepositoryReturnFocusRef = useRef(false);
  const requestedProjectSettings = searchParams.get("projectSettings");
  useWorkspaceChatUrlSync({
    assistant,
    hasThreadChat: Boolean(threadChat),
    requestedThreadWorkspace,
    setThreadParams,
    threadInfoView: threadChat?.info.view,
    onThreadInfoHandled: threadChat?.info.onHandled,
    threadFileEntry: threadChat?.fileEntry,
    handledFileEntryRef: handledFileEntry,
    identitySuccess: identity.isSuccess,
    workspaceId,
    projectId,
    conversationId,
    metadataKey,
    workspaceScope,
    executionEnvironmentScope,
    newDiscussion,
    requestedConversationType,
    cloudEnvironmentReady,
    project,
    projectLoaded: Boolean(project),
    boundProjectId: conversation.data?.conversation.projectId,
    machineId: conversation.data?.conversation.machineId,
    conversationLoaded: Boolean(conversation.data),
    conversationNotFound,
    threadReadOnly,
    requestedProjectSettings,
    normalizeThreadRoute,
    threadId: thread?.id,
    threadMainConversationId: project?.mainConversationId,
    searchParams,
    setSearchParams,
    pendingEntryFocusRef: pendingEntryFocus,
    pendingRepositoryReturnFocusRef,
    fileEntry,
    setFileEntry,
    setFileScopeChoice,
    setWorkspacePanel,
    setLiveOpen,
    setRevealChanges,
    setProjectSettingsTab,
    setPendingPrompt,
    setInput,
    updateDraftMetadata: draftMetadata.update,
    moveDraft,
    openWorkspace,
    mainConversationId: mainConversation.data ?? undefined,
    targetMainProjectId: targetMainProject?.id,
    resolvedProjectMainRef,
    preparedContextTransitionRef: preparedContextTransition,
    moveComposerFilesContextRef,
  });
  const capabilitySelection = !assistant && (conversation.data?.conversation.type ?? requestedConversationType) === "agent_session";
  const catalogDemandActive = catalogDemandWorkspace === workspaceId;
  const hasAgentMessages = Boolean(conversation.data?.messages?.some((message) => Boolean(message.sender?.agentAssetId || message.recipient?.agentAssetId)));
  const hasSkillMessages = Boolean(conversation.data?.messages?.some((message) => Boolean(message.skillReferences?.length)));
  const {
    publishedSkills,
    marketplaceSkills,
    skillOptions,
    composerSkillOptions, enabledSkybotMCPIds, skybotCapabilitiesLoading,
    publishedAgents,
    employeeCandidates,
    mentionAgents,
  } = useWorkspaceChatCatalogs({
    workspaceId,
    userId: identity.data?.userId,
    identitySuccess: identity.isSuccess,
    identityError: identity.isError,
    capabilitySelection,
    catalogDemandActive,
    skillReferences,
    hasSkillMessages,
    selectedMention,
    hasAgentMessages,
    employeeScope,
  });
  function selectMention(mention: ChatAgentMention) {
    setReferenceError("");
    draftMetadata.update(current => ({ ...current, employeeId: undefined, agentCandidate: undefined }));
    setSelectedMention(mention);
  }
  const conversationType =
    (assistant ? "assistant_chat" : conversation.data?.conversation.type) ?? requestedConversationType;
  const isAgentSession = conversationType === "agent_session";
  const actionModeScope = `${conversationScopeRef.current}:${conversationType}`;
  const mainInputBusy = !localSync.hasDormantRunningTurn && projectMainSelected && Boolean(conversation.data?.turns?.some(turn => turn.status === "running" || turn.status === "queued"));
  const composerCapabilities = useComposerCapabilities({ workspaceId, ownerId: identity.data?.userId, enabled: isAgentSession, includeMCP: true, allowedMCPIds: enabledSkybotMCPIds, mcpCatalogLoading: skybotCapabilitiesLoading, readOnly: mainInputBusy, agents: mentionAgents, selectedAgent: selectedMention, mcp: mcpSelection, onMCPChange: setMCPSelection, onAgent: selectMention });
  const onComposerCatalogOpenChange = useCallback((open: boolean) => {
    composerCapabilities.onOpenChange(open);
    setPredictionCatalogOpen(open);
    if (open && workspaceId) setCatalogDemandWorkspace(workspaceId);
  }, [composerCapabilities.onOpenChange, workspaceId]);
  // 软复查继续读取资源状态并保留已核实的显示周期；实际准备与发送仍由严格环境检查保护。
  const preparation = useConversationPreparation({ userId: identity.data?.userId ?? "", workspaceId, conversationId, environmentKey: executionEnvironmentScope, enabled: conversationConfirmed && isAgentSession && !assistant && (cloudState === "ready" || environmentRechecking) });
  const hasScheduledUserMessage = Boolean(
    conversation.data?.messages?.some((item) => item.role === "user" && stripScheduledPromptEnvelope(item.text).isScheduled),
  );
  const mentionWork = useQuery({
    queryKey: ["chat-work", workspaceId, conversationId],
    queryFn: () => listCollaborationRuns(workspaceId, conversationId),
    enabled: conversationConfirmed && Boolean(selectedMention && !isPlatformAssistantMention(selectedMention) && conversationId && isAgentSession),
    refetchInterval: adaptivePollInterval({ baseMs: 3_000, idleMs: 15_000, maxMs: 45_000, when: (query) => Boolean(hasRunningOrQueuedTurn || query.state.data?.some((run: { state: string }) => run.state === "active")) }),
    retry: false,
  });
  const activeMentionWork = mentionWork.data?.filter((run) => run.state === "active" && run.contractVersion === 2);
  const mentionRequirement = activeMentionWork?.length === 1 ? activeMentionWork[0]?.requirementRevision : undefined;
  const hasActiveCollaboration = Boolean(mentionWork.data?.some((run) => run.state === "active"));
  const proposals = useMemo(
    () => (history.viewingPast ? [] : conversation.data?.proposals ?? []).filter((proposal) => proposal.conversationId === conversationId),
    [conversation.data?.proposals, conversationId, history.viewingPast],
  );
  const [liveScheduleProposalIds, setLiveScheduleProposalIds] = useState<ReadonlySet<string>>(() => new Set());
  const scheduleProposals = useMemo(
    () => proposals.filter((proposal) => proposal.kind === "skybot_schedule.upsert"),
    [proposals],
  );
  const scheduleProposalsByTurn = useMemo(() => {
    const byTurn = new Map<string, ChatActionProposal[]>();
    for (const proposal of scheduleProposals) {
      const list = byTurn.get(proposal.turnId);
      if (list) list.push(proposal);
      else byTurn.set(proposal.turnId, [proposal]);
    }
    return byTurn;
  }, [scheduleProposals]);
  const scheduleProposalController = useSkybotScheduleProposalController({
    workspaceId,
    conversationId,
    proposals,
    conversationLoaded: Boolean(conversation.data && conversation.data.conversation.id === conversationId),
    liveProposalIds: liveScheduleProposalIds,
    viewingPast: history.viewingPast,
    executionEnvironment: mutationEnvironment,
    onCompleted: (applied) => {
      const key = chatQueryKey(workspaceId, conversationId, executionEnvironmentScope);
      if (applied) {
        queryClient.setQueryData<ChatConversationDetail>(key, (prev) => {
          if (!prev?.proposals) return prev;
          return {
            ...prev,
            proposals: prev.proposals.map((item) => (item.id === applied.id ? applied : item)),
          };
        });
      }
      void queryClient.invalidateQueries({ queryKey: key });
    },
  });
  const platformResources = usePlatformResourceDrafts({
    userId: identity.data?.userId ?? "", workspaceId, conversationId,
    enabled: !assistant && isAgentSession && !history.viewingPast && !threadReadOnly && conversationConfirmed && !conversation.isError && identity.isSuccess,
    proposals, environment: mutationEnvironment,
    onCompleted: () => { void queryClient.invalidateQueries({ queryKey: chatQueryKey(workspaceId, conversationId, executionEnvironmentScope) }); },
  });
  const resourcePanelOpen = Boolean(platformResources.active);
  const prepareResourceFollowup = () => {
    selectMention(platformAssistantMention(t));
    setInput(t("chat.resource.continuePrompt"));
    requestAnimationFrame(() => inputRef.current?.focus());
  };
  const prepareResourceDependency = (draft: PlatformResourceDraft, kind: PlatformResourceKind) => {
    platformResources.store.open(draft.draftId);
    selectMention(platformAssistantMention(t));
    setInput(t("chat.resource.dependencyPrompt", { parent: resourceKindNames[draft.resourceKind], kind: resourceKindNames[kind] }));
    requestAnimationFrame(() => inputRef.current?.focus());
  };
  const workflowTaskIds = useMemo(() => proposals.flatMap((proposal) =>
    proposal.kind === "task.create" && proposal.result?.resourceKind === "task" ? [proposal.result.resourceId] : []), [proposals]);
  const workflowTaskKey = workflowTaskIds.join("\u0000");
  const workflowPanelOpen = inspectorOpen && inspectorTab === "workflow";
  const {
    creationStageOne,
    isPageAssistant,
    ConversationAvatar,
    isPromptEntry,
    isCenteredAgentEmpty,
    isCenteredCreationEmpty,
    isCenteredEmpty,
    latestConversationTurn,
    retiredTargetReason,
    isProjectMainComposer,
    runtimeFrozen,
    newRuntimeId,
    setNewRuntimeId,
    runtimeId,
    modelChoice,
    nativeProvider,
    closeNativeTerminal,
    runtimeUnavailable,
    requestedModel,
    nativeThinking,
    recoveredWorkMode,
    workModeScope,
    planningModeSupported,
    chooseWorkMode,
    promptSetupPending,
    tasks,
    serverless,
  } = useWorkspaceChatModelRuntime({
    assistant, threadChat, workspaceId, userId: identity.data?.userId, identityPending: identity.isPending,
    conversationId, projectId, project, projectMainSelected, projectsPending: projects.isPending, newDiscussion,
    isAgentSession, conversationType, conversationData: conversation.data, conversationQueryPending: conversationQuery.isPending,
    thread, executionEnvironment, executionEnvironmentScope, cloudChatAccessible, environmentRechecking,
    selectedEmployeeId, selectedMention, employeeBlocked, searchParams, setSearchParams,
    newDraftScope, newRuntimeScope, runtimeChoices, setRuntimeChoices, moveModelSelectionRef,
    workModeDirtyRef, workModeValueRef, setWorkMode, workflowPanelOpen, workflowTaskIds,
  });
  runtimeIdRef.current = runtimeId;
  void newRuntimeId;
  void ConversationAvatar;
  const {
    roleBindings,
    setRoleBindings,
    roleConfigurations,
    setRoleConfigurations,
    collaborationStart,
    setCollaborationStart,
    roleAgents,
    decideAgent,
    continueCollaboration,
    confirmRoleAgents,
    leaveAgent,
    pendingRoleAgents,
    currentCollaborationStart,
    roleAgentCount,
  } = useRoleAgentCollaboration({
    workspaceId,
    conversationId,
    conversationConfirmed,
    cloudEnvironmentReady,
    isAgentSession,
    hasRunningOrQueuedTurn,
    executionEnvironment,
    executionEnvironmentScope,
    projectMainSelected,
    runtimeId,
    actionMode,
    workMode,
    requestedModel,
    agentCandidateId,
    agentCandidateVersion,
    agentCandidateName,
    assertThreadWritable,
    conversationScopeRef,
    sendChatMessage,
    clearAgentCandidate,
    onOpenCollaborationInspector: () => {
      setInspectorTab("collaboration");
      setInspectorOpen(true);
    },
  });
  const { sendMessage, dispatchMention, decideProposal } = useWorkspaceChatMutations({
    workspaceId,
    conversationId,
    userId: identity.data?.userId ?? "",
    projectId,
    project,
    thread,
    threadChat,
    newDiscussion,
    conversationData: conversation.data,
    isAgentSession,
    executionEnvironment,
    executionEnvironmentScope,
    mutationEnvironment,
    conversationType,
    runtimeId: runtimeId ?? "",
    cloudEnvironmentReady,
    preparationVerifiedReady: preparation.verifiedReady,
    projectMainSelected,
    activeMachine: machines.data?.[0],
    rawAssistantRuntimeScope,
    searchParams,
    setSearchParams,
    conversationScopeRef,
    mountedRef,
    cloudEnvironmentAvailableRef,
    preparedTeamRef,
    preparedMentionRef,
    activeCancelPromiseRef,
    retryRequestRef,
    mentionRetryRef,
    workModeValueRef,
    workModeDirtyRef,
    promotedConversationRef,
    conversationPaneRef,
    inputRef,
    messageDraft,
    inputDraft,
    fileReferences,
    skillReferences,
    composerFilesRef: () => composerFiles,
    assertThreadWritable,
    verifyThreadConversation,
    prepareConversation,
    waitForPreparedConversation,
    sendChatMessage,
    moveDraft,
    setPendingFirstPreparation,
    setTeamSelection,
    setWorkMode,
    setPendingPrompt,
    setInput,
    setFileReferences,
    setSkillReferences,
    setMCPSelection,
    setSelectedMention,
    setLiveOpen,
    proposalDecisionErrorId,
    setProposalDecisionErrorId,
  });
  const timeline = useWorkspaceChatTimeline({
    workspaceId,
    conversationId,
    conversationData: conversation.data,
    conversationConfirmed,
    executionEnvironment,
    executionEnvironmentScope,
    executionDetailSource,
    isAgentSession,
    isCompanionEnvironment,
    projectMainSelected,
    project,
    mainWorkbenchThreads: mainWorkbench.snapshot?.threads,
    proposals,
    mentionAgents,
    roleAgentSessions: roleAgents.data?.sessions,
    assistantPageContext: assistant?.context?.page,
    hasThreadChat: Boolean(threadChat),
    threadSourceAnchor: threadChat?.sourceAnchor,
    searchParams,
    activeReferenceFocusId: referenceFocus?.scope === conversationScopeRef.current ? referenceFocus.messageId : undefined,
    historyViewingPast: history.viewingPast,
    historyWindowKey: history.windowKey,
    historyDismissedSource: history.dismissedSource,
    hasDormantRunningTurn: localSync.hasDormantRunningTurn,
    hasExecutionDetailSelection: Boolean(executionDetails?.selection),
    chatDetailMode,
    setQuestionDrafts: workspaceDraftStore?.setQuestionDrafts,
  });
  const {
    contextStartAt,
    allMessages,
    pendingA2uiThreadIds,
    attention,
    messages,
    turnForMessage,
    displayMessages,
    sourceTargetId,
    sourceAnchor,
    questions,
    questionByID,
    supersededTurnIds,
    memberByTurn,
    acpProjectionByTurn,
    acpTurnByID,
    streamItems,
  } = timeline;
  locateConversationMessageImplRef.current = (id: string) => {
    if (!streamItems.some(item => mainChatAnchorId(item) === id)) { history.openMessage(id); setReferenceFocus({ scope: conversationScopeRef.current, messageId: id }); return; }
    const stream = conversationPaneRef.current?.querySelector('[data-slot="chat-message-scroll"]');
    if (stream) { stream.dispatchEvent(new CustomEvent("chat-locate-message", { detail: id })); return; }
    const target = [...conversationPaneRef.current?.querySelectorAll<HTMLElement>("[data-chat-message-id]") ?? []].find(element => element.dataset.chatMessageId === id);
    if (!target) return;
    target.tabIndex = -1;
    target.scrollIntoView({ block: "center" });
    target.focus({ preventScroll: true });
  };
  const defaultAgentSpeakerName = isAgentSession ? t("product.skybot") : t("chat.workspaceChatPage.assistant");
  const contextBoundaryMessageId = contextStartAt
    ? displayMessages.find((message) => Date.parse(message.createdAt) >= Date.parse(contextStartAt))?.id
    : undefined;
  const contextDivider = buildWorkspaceChatContextDivider(contextStartAt, t);
  const runtimeOptions = useQuery({
    queryKey: ["sandbox-runtime-options"],
    queryFn: () => getSandboxRuntimeOptions(),
    enabled: proposals.some(
      (proposal) =>
        proposal.kind === "development_environment.create" &&
        proposal.status === "pending",
    ),
    staleTime: 60_000,
  });
  const currentTurn = latestTurn(conversation.data?.turns);
  const activeTurn = localSync.hasDormantRunningTurn
    ? undefined
    : (conversation.data?.turns ?? []).find((turn) => turn.status === "running") ?? (!conversation.data?.queue?.paused ? (conversation.data?.turns ?? []).find((turn) => turn.status === "queued") : undefined);
  const activeMember = activeTurn ? memberByTurn.get(activeTurn.id) : undefined;
  const activeMemberName = activeMember?.displayName;
  const activeSpeakerName = activeMemberName ?? defaultAgentSpeakerName;
  const activeACPMessage = Boolean(activeTurn && acpProjectionByTurn.get(activeTurn.id) && (acpProjectionByTurn.get(activeTurn.id)!.thoughts || acpProjectionByTurn.get(activeTurn.id)!.items.length));
  const activeWorkModeConfiguration = useMemo(() => acpWorkModeConfiguration(conversation.data?.events, activeTurn?.id), [conversation.data?.events, activeTurn?.id]);
  const respondStructuredQuestion = useMutation({ mutationFn: (input: { value: { questionId: string; expectedRevision: number; action: "accept" | "decline" | "cancel"; answers?: Record<string, unknown> }; idempotencyKey: string }) => { if (input.value.action === "accept") assertThreadWritable(); return respondChatQuestion({ workspaceId, conversationId, ...input.value, idempotencyKey: input.idempotencyKey }); }, onSuccess: () => void questions.refetch() });
  const deliverStructuredQuestion = useMutation({ mutationFn: (input: { value: { questionId: string; expectedRevision: number }; idempotencyKey: string }) => { assertThreadWritable(); return deliverChatQuestion({ workspaceId, conversationId, ...input.value, idempotencyKey: input.idempotencyKey }); }, onSuccess: () => void questions.refetch() });
  const displayedWorkMode = activeTurn ? activeWorkModeConfiguration?.currentWorkMode ?? activeTurn.workMode ?? workMode : workMode;
  const queueState = conversation.data?.queue ?? { revision: 1, paused: false };
  const {
    queueCommand,
    changeQueue,
    mainHistoryPaused,
    recoverMainHistory,
    cancelTurn,
    queueControls: chatControls,
  } = useWorkspaceChatQueueActions({
    workspaceId, conversationId, executionEnvironmentScope, mutationEnvironment, projectMainSelected, cloudEnvironmentReady,
    isAgentSession, threadReadOnly, conversationType, runtimeId, queueState, turns: conversation.data?.turns,
    attentionTurns: attention.turns, attentionMessages: attention.messages, allMessages, editingTurnId, setEditingTurnId,
    editingTurnText, setEditingTurnText, pendingQueued, pendingPrompt, activeSidecar, sidecarTransferPending,
    setSidecarTransferPending, setSidecarSource, sidecarTransferRef, forkTriggerRef, activeCancelPromiseRef,
    conversationScopeRef, mountedRef, inputRef, assertThreadWritable, verifyThreadConversation, setReferenceError,
  });
  const failedTurn = currentTurn?.status === "failed" ? currentTurn : undefined;
  const failedMember = failedTurn ? memberByTurn.get(failedTurn.id) : undefined;
  const typing = sendMessage.isPending || dispatchMention.isPending || Boolean(activeTurn && !attention.internalTurns.has(activeTurn.id));
  const {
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
  } = useWorkspaceChatOutboxSync({
    assistant, threadChat, workspaceId, conversationId, projectId, project, thread, newDiscussion, newDraftScope,
    runtimeId, isAgentSession, isExecutionThread, isCompanionEnvironment, cloudEnvironmentReady, cloudState,
    cloudChatAccessible, threadReadOnly, employeeBlocked, typing, sendMessagePending: sendMessage.isPending,
    dispatchMentionPending: dispatchMention.isPending, activeTurn, hasRunningOrQueuedTurn,
    hasDormantRunningTurn: localSync.hasDormantRunningTurn, executionEnvironment, executionEnvironmentScope,
    chatStreamScope, rawAssistantRuntimeScope, machinesData: machines.data, conversationData: conversation.data,
    conversationNotFound, conversationQueryError: conversationQuery.isError, refetchConversation: conversationQuery.refetch,
    conversationConfirmed, invalidThreadConversation, preparationReadyForDisplay: preparation.readyForDisplay,
    tasksData: tasks.data, workflowTaskIds, messages, roleSessions: roleAgents.data?.sessions, searchParams,
    setSearchParams, setPendingUploadSend, setProjectSettingsTab, setWorkMode, setPendingPrompt, setChatStream,
    setLiveScheduleProposalIds, prepareConversation: (key) => prepareConversation(key), verifyThreadConversation,
    moveDraft, onOutboxAcceptedRef, cloudEnvironmentAvailableRef, conversationScopeRef, resolvedProjectMainRef,
    promotedConversationRef, justPreparedConversationRef, preparedContextTransition, workModeValueRef,
    workModeDirtyRef, moveComposerFilesContextRef,
  });

  const filesPanelOpen = !executionDetails?.selection && isAgentSession && Boolean(conversationId) && workspaceOpen;
  const attachmentScope = useRef("");
  const teamInstruction = isAgentSession && teamSelection?.members.length
    ? `\n\n请与已确认的协作团队共同完成任务：${teamSelection.members.map((member) => `${member.displayName}（${member.role.label}）`).join("、")}。按职责安排任务并汇总可验证结果。`
    : "";
  const {
    attachReference, revealFileReference, renderUserMessageText, openReplyFile, chatImagePreviewValue, attachLocalFile,
    respondToQuestion, handleQuestionResponse, resolvePermission, resolvedPermissionIds, scopedPermissionError,
    pendingPermissionId, handlePermission, cleanContext, wakeHistoryConversation, restoreFailedMessage, retryFailedMessage,
    messageReferenceAnchor, quoteMessage, locateMessageReference, referenceAuthorLabel, renderMessageReference,
    submitEditedHistoryMessage, editingHistoryViewportProps,
    returnSessionToolFocus, finishSessionToolHandoff, openToolFromLive, send, recoverableMessage, hasDraft,
    referenceActions, recoveryPending, sendError, openAction, openContext, changeFileScope, openInspector,
    submittingMessage, continueAuthorization, hasAnyUserMessage, stopCurrentTurn, retryAvailableAgents,
  } = useWorkspaceChatInteractions({
    t, navigate, workspaceId, conversationId, projectId, userId: identity.data?.userId, assistant, threadChat,
    project, thread, projectMainSelected, isAgentSession, isCompanionEnvironment, cloudEnvironmentReady,
    cloudChatAccessibleRef, executionEnvironment, executionEnvironmentScope, mutationEnvironment, conversationType,
    runtimeId, conversationData: conversation.data, quickRepositoriesValid, quickChatDraft,
    preparationVerifiedReady: preparation.verifiedReady, history, historyBlocksSend, employeeBlocked, threadReadOnly,
    allMessages, streamItems, messages, attentionEvents: attention.events, turnForMessage, acpTurnByID,
    activeTurn, currentTurn, contextStartAt, displayMessages, roleAgentSessions: roleAgents.data?.sessions ?? [],
    teamInstruction, teamSelection, setTeamSelection, mainInputBusy, actionMode, workMode, requestedModel, modelChoice,
    nativeThinking, runtimeUnavailable, mentionWorkIntent, mentionRequirement,
    mentionWorkError: mentionWork.isError, mentionWorkFetching: mentionWork.isFetching, selectedMention,
    setSelectedMention, selectedEmployeeId, newDiscussion, hasInputText, getInput, setInput, inputDraft,
    messageDraft, fileReferences, setFileReferences, skillReferences, setSkillReferences, mcpSelection,
    setMCPSelection, composerFiles, platformResources, activeSidecar, setSidecarSource, queueState,
    mainHistoryPaused, localSyncEnabled, localSync, employeeCandidates, publishedAgents, sendMessage, dispatchMention,
    cancelTurn, companionReadFile: companionFilesAccess?.read, conversationScopeRef, paneRef, inputRef,
    questionResponseRetryRef, cleanRetryKeyRef, retryRequestRef, mentionRetryRef, workspaceReturnRef,
    sessionToolReturnRef, collaborationTriggerRef, sessionToolsTriggerRef, fileTriggerRef, liveTriggerRef,
    pendingSessionToolRef, threadWorkspaceOpen, setThreadWorkspace, threadsPanelOpen, closeThreadPanel,
    openWorkspace, workspaceOpen, inspectorTab, setInspectorTab, setInspectorOpen, setContextOpen, setLiveOpen,
    setFileScope, setReferenceError, setLocalPreview, setRevealReference, setRevealChanges, setReferenceFocus, editingHistoryMessage,
    setEditingHistoryMessage, setPendingUploadSend, setPendingQueued, setPendingPrompt, searchParams, setSearchParams,
    locateConversationMessage, verifyThreadConversation, assertThreadWritable, sendChatMessage,
    closeExecutionDetails: executionDetails?.close,
  });
  void recoveryPending;
  const waitingUploadSend = pendingUploadSend?.scope === conversationScopeRef.current || pendingUploadSend?.fallbackScope === conversationScopeRef.current;
  const { sendButtonLabel, composer, composerActionRefs } = useWorkspaceChatComposerPanel({
    workspaceId, userId: identity.data?.userId ?? "", identityIsError: identity.isError, conversationId, projectId,
    searchParams, setSearchParams, assistant, isPageAssistant, isAgentSession, isCompanionEnvironment, isCenteredEmpty,
    isProjectMainComposer, projectMainSelected, isPromptEntry, conversationConfirmed, conversationQueryIsError: conversationQuery.isError,
    conversationData: conversation.data, cloudChatAccessible, cloudEnvironmentReady, preparationVerifiedReady: preparation.verifiedReady,
    preparationReadyForDisplay: preparation.readyForDisplay, preparationIsFetching: preparation.isFetching,
    historyViewingPast: history.viewingPast, historyEventsIncomplete: history.eventsIncomplete, historyBlocksSend,
    employeeBlocked, retiredTargetReason, typing, activeTurn, activeSpeakerName, mainInputBusy, queueState,
    hasRunningNonDormantTurn: hasRunningOrQueuedTurn && !localSync.hasDormantRunningTurn,
    hasThreadChat: Boolean(threadChat), newDiscussion, submittingMessage, sendMessagePending: sendMessage.isPending,
    dispatchMentionPending: dispatchMention.isPending, cleanContextPending: cleanContext.isPending,
    submitEditedHistoryPending: submitEditedHistoryMessage.isPending, recoverMainHistoryPending: recoverMainHistory.isPending,
    queueCommandPending: queueCommand.isPending, wakeHistoryPending: wakeHistoryConversation.isPending,
    cancelTurnPending: cancelTurn.isPending, respondToQuestionPending: respondToQuestion.isPending,
    cloudState, activeMachine,
    threadStatus: {
      thread, readOnly: threadReadOnly, error: threadQuery.error, isError: threadQuery.isError, isPending: threadQuery.isPending,
      keepDraft: Boolean(thread?.state === "active" && !thread.archived && !isResourceAccessError(threadQuery.error)),
      hasThreadChat: Boolean(threadChat), onRetry: () => void threadQuery.refetch(),
    },
    projectsStatus: { data: projects.data, isPending: projects.isPending, isError: projects.isError, error: projects.error, onRetry: () => void projects.refetch() },
    employeeStatus: { blocked: employeeBlocked, data: employee.data, isError: employee.isError, identityIsError: identity.isError, onRetryEmployee: () => void employee.refetch(), onRetryIdentity: () => void identity.refetch() },
    quickRepositoriesValid, quickChatDraft, onRepositoryValidityChange, composerFiles, composerCapabilities, modelChoice,
    requestedModel, runtimeUnavailable, runtimeId, runtimeFrozen, preparedTeamActive: Boolean(preparedTeamRef.current),
    nativeThinking, latestConversationTurn, platformResources, localPreview, onCloseLocalPreview: () => setLocalPreview(undefined),
    draftMetadata, waitingUploadSend, mainHistoryPaused, hasAnyUserMessage, pendingPrompt, draftChannel, inputDraftKey,
    externalInput, setInput, assistantRuntimeScope, chatControls, skillReferences, setSkillReferences, mcpSelection, setMCPSelection,
    skillOptions, composerSkillOptions, publishedSkillsLoading: publishedSkills.isLoading, marketplaceSkillsLoading: marketplaceSkills.isLoading,
    publishedSkillsError: publishedSkills.isError, marketplaceSkillsError: marketplaceSkills.isError, mentionAgents,
    employeeCandidatesLoading: employeeCandidates.isLoading, publishedAgentsLoading: publishedAgents.isLoading,
    employeeCandidatesError: employeeCandidates.isError, publishedAgentsError: publishedAgents.isError,
    selectedMention, setSelectedMention, mentionWorkIntent, setMentionWorkIntent, mentionRequirement,
    fileReferences, setFileReferences, messageReference: messageDraft.reference, referenceAuthorLabel,
    messageReferenceAnchor, locateMessageReference, clearMessageReference: () => { messageDraft.setReference(undefined); requestAnimationFrame(() => inputRef.current?.focus()); },
    referenceError, setReferenceError, skillPickerRequest, setSkillPickerRequest, predictionCatalogOpen, actionMode,
    actionModeScope, actionModeInitializedScopeRef, setActionMode, displayedWorkMode, planningModeSupported, onChooseWorkMode: chooseWorkMode,
    executionEnvironment, executionEnvironmentScope, canUploadFilesInComposer, restoreCapabilityReferences, onComposerCatalogOpenChange,
    composerContainerRef, attachmentInputRef, inputRef, onAttachLocalFile: (file) => void attachLocalFile(file),
    send, getInput, stopTurn: stopCurrentTurn, retryAgents: retryAvailableAgents, selectMention,
    onWakeMachine: () => { if (activeMachine) wakeHistoryConversation.mutate(activeMachine.id); },
    onCancelPendingUpload: () => setPendingUploadSend(undefined),
    onRecoverMainHistory: () => recoverMainHistory.mutate(conversationScopeRef.current),
    onResumeQueue: () => void changeQueue({ action: "resume", expectedQueueRevision: queueState.revision }).catch(() => {}),
    onRevealFileReference: revealFileReference, onSetNewRuntimeId: setNewRuntimeId, acpProjectionByTurn, attentionTurns: attention.turns, supersededTurnIds, pendingPermissionId, resolvedPermissionIds, onPermission: handlePermission,
  });
  const openResource = (path: string) => {
    setLiveOpen(false);
    navigate(`/w/${workspaceId}/${path}`);
  };

  const messageTimeLabel = (at?: string) => at && Number.isFinite(Date.parse(at)) ? formatDateTime(at, { hour: "2-digit", minute: "2-digit" }) : undefined;
  const renderMessageThreads = (messageId?: string, turnId?: string) =>
    renderWorkspaceChatMessageThreads({
      projectMainSelected, project, messageId, turnId, acpTurnByID, allMessages, displayMessages, turnForMessage,
      pendingA2uiThreadIds, threads: mainWorkbench.snapshot?.threads, setInspectorOpen, updateThreadPanel,
    });
  const renderStructuredQuestion = (id: string, readOnly = false) =>
    renderWorkspaceChatStructuredQuestion({
      id, readOnly, questionByID, historyViewingPast: history.viewingPast, historyEventsIncomplete: history.eventsIncomplete,
      supersededTurnIds, executionDetailSource, isAgentSession, workspaceDraftStore,
      respondPending: respondStructuredQuestion.isPending, deliverPending: deliverStructuredQuestion.isPending,
      respondError: respondStructuredQuestion.isError, deliverError: deliverStructuredQuestion.isError,
      structuredQuestionRetryRef, onRespond: (input) => respondStructuredQuestion.mutate(input), onDeliver: (input) => deliverStructuredQuestion.mutate(input),
      t,
    });
  const {
    environmentOnboarding,
    conversationLive,
    conversationSetup,
    conversationLoadError,
    conversationColdEmptyFallback,
    displayedConversationScope,
    keepPreparationDraft,
  } = useWorkspaceChatLiveSetup({
    userId: identity.data?.userId ?? "", identityIsError: identity.isError, onRetryIdentity: () => void identity.refetch(),
    workspaceId, assistantRuntimeScope, assistant, isPageAssistant, isAgentSession, projectMainSelected, projectId,
    project, threadChat, conversationId, conversationData: conversation.data, conversationPending: conversation.isPending,
    conversationIsError: conversation.isError, conversationError: conversation.error, conversationNotFound,
    conversationConfirmed, newDiscussion, onRefetchConversation: () => void conversation.refetch(),
    mainConversationFetching: mainConversation.isFetching, mainConversationHasData: Boolean(mainConversation.data),
    mainConversationError: mainConversation.isError, onRetryMainConversation: () => void mainConversation.refetch(),
    executionEnvironment, executionEnvironmentScope, cloudChatAccessible, cloudEnvironmentReady, cloudState,
    activeMachine: machines.data?.[0], runtimeId: runtimeId ?? "", runtimes: modelChoice.runtimeCatalog.data,
    onRuntimeChange: projectMainSelected ? undefined : setNewRuntimeId,
    onRetryModels: () => Promise.all([modelChoice.catalog.refetch(), modelChoice.runtimeCatalog.refetch()]),
    wakeHistoryPending: wakeHistoryConversation.isPending, onWakeMachine: (machineId) => wakeHistoryConversation.mutate(machineId),
    preparationData: preparation.data, preparationReadyForDisplay: preparation.readyForDisplay,
    preparationIsError: preparation.isError, preparationIsFetchedAfterMount: preparation.isFetchedAfterMount,
    preparationIsPending: preparation.isPending, preparationIsFetching: preparation.isFetching,
    preparationRechecking: preparation.rechecking, pendingFirstPreparation, setPendingFirstPreparation,
    justPreparedConversationRef, conversationScopeRef, sendMessageIsError: sendMessage.isError,
    dispatchMentionIsError: dispatchMention.isError, retryRequestRef, mentionRetryRef, firstResumeRef,
    onRetrySend: sendMessage.mutate as (req: never) => void, onRetryMention: dispatchMention.mutate as (req: never) => void,
    conversationTasks, sessions: roleAgents.data?.sessions ?? [], messages, companionRepositoryAccess,
    isCompanionEnvironment, liveOpen, setLiveOpen, liveTriggerRef, chatHeaderToolsRef, conversationPaneRef,
    attachmentInputRef, sessionToolReturnRef, workspaceReturnRef, runningCount, liveCount, liveRunning, activeTasks,
    liveMembers, runtimeUsage, tasksOpen, setTasksOpen, onFinishSessionToolHandoff: finishSessionToolHandoff,
    onOpenToolFromLive: openToolFromLive, onRevealFileReference: revealFileReference,
    onOpenChanges: () => { setRevealChanges((current) => (current ?? 0) + 1); openInspector("files"); },
    onOpenInspector: openInspector as (tab: Exclude<SessionInspectorTab, "files">) => void,
    onNavigate: (path) => navigate(`/w/${workspaceId}/${path}`),
  });
  const environmentBlocked = !assistant && isAgentSession && executionEnvironment.kind === "cloud" && !cloudChatAccessible;
  const setExecutionBlocked = executionDetails?.setBlocked;
  useWorkspaceChatLifecycle({
    userId: identity.data?.userId, workspaceId, executionEnvironmentScope, projectId, conversationId, newDraftScope: newDraftScope ?? null, assistant,
    hasThreadChat: Boolean(threadChat), isAgentSession, cloudEnvironmentKind: executionEnvironment.kind,
    cloudEnvironmentReady, cloudChatAccessible, environmentBlocked, environmentRechecking, conversationConfirmed,
    conversationQueryError: conversationQuery.isError, conversationNotFound, refetchConversation: conversationQuery.refetch,
    hasRunningOrQueuedTurn, hasActiveCollaboration, hasScheduledUserMessage,
    messagesLength: conversation.data?.messages?.length ?? 0, messages: conversation.data?.messages, stickyRecipient: conversation.data?.conversation?.stickyRecipient, workflowTaskKey, selectedMention, setSelectedMention, roleAgentSessions: roleAgents.data?.sessions, setMentionWorkIntent,
    mountedRef, preparationAbortRef, justPreparedConversationRef, preparationVerifiedReady: preparation.verifiedReady,
    sidecarScopeRef: sidecarScope, setSidecarSource, attachmentScopeRef: attachmentScope,
    preparedContextTransitionRef: preparedContextTransition, conversationScopeRef, setFileReferences, setTeamSelection,
    preparedTeamRef, setLocalPreview, setRevealReference, workMode, recoveredWorkMode, workModeScope,
    planningModeSupported, workModeScopeRef, workModeDirtyRef, workModeValueRef, setWorkMode, promptSetupPending,
    isPromptEntry, inputRef, pendingEntryFocusRef: pendingEntryFocus, pendingRepositoryReturnFocusRef,
    projectSettingsTab, conversationSetupActive: Boolean(conversationSetup),
    repositoryFocusRef: composerFiles.repositoryFocusRef, setLiveScheduleProposalIds, questionResponseRetryRef,
    structuredQuestionRetryRef, retryRequestRef, resetSendMessage: sendMessage.reset, setExecutionBlocked, setInput,
    composerActionRefs, pendingUploadSend, setPendingUploadSend, pendingUploadCount: composerFiles.pendingUploadCount,
    blockedUploadCount: composerFiles.blockedUploadCount, setReferenceError,
  });
  const overlayTools = Boolean(!resourcePanelOpen && (filesExpanded || (threadChat && !filesPanelOpen) || (executionDetails?.selection && executionDetails.selection.sourceKey !== executionDetailSource)));
  return renderWorkspaceChatView({
    conversationPane: {
      active: displayedConversationScope.current === assistantRuntimeScope, conversationPaneRef,
      onInternalLinkClick: assistant?.onInternalLinkClick, conversationSetup, keepPreparationDraft,
      planDockKey: assistantRuntimeScope, showPlanDock: isAgentSession, planEvents: attention.events, planTurns: attention.turns,
      headerProps: {
        conversationId, projectId, project, projectMainSelected, projectsIsError: projects.isError, assistant,
        isPageAssistant, isAgentSession, cloudEnvironmentReady, conversationSetupActive: Boolean(conversationSetup),
        threadChat, thread, threadWorkspaceOpen, inspectorOpen, inspectorTab, resourcePanelOpen, threadsPanelOpen,
        filesPanelOpen, workspacePanelId, roleAgentCount, pendingRoleAgents,
        conversationTitle: conversation.data?.conversation.title ?? "",
        chatHeaderToolsRef, collaborationTriggerRef, sessionToolsTriggerRef, fileTriggerRef,
        onOpenMessageSearch: () => setMessageSearchRequest((value) => value + 1),
        onOpenThreadMain: openThreadMain, onOpenThreadWorkspace: () => setThreadWorkspace(true),
        onOpenInspector: (tab, trigger) => { if (trigger !== undefined) sessionToolReturnRef.current = trigger; openInspector(tab); },
        onCloseInspectorTab: (tab) => setInspector((current) => (current.tab === tab ? { ...current, open: false } : current)),
        onCloseWorkspace: () => { workspaceReturnRef.current = fileTriggerRef.current; closeWorkspace(); },
        onSetProjectSettingsAgents: () => setProjectSettingsTab("agents"),
        onOpenProjectMemory: () => navigate(`/w/${encodeURIComponent(workspaceId)}/my-ai?section=skybot&tab=memory&memorySource=project&project=${encodeURIComponent(project!.id)}&fromChat=1`),
        onReturnSessionToolFocus: returnSessionToolFocus, onFinishSessionToolHandoff: finishSessionToolHandoff,
        onPrepareSessionTool: (tab) => { sessionToolReturnRef.current = sessionToolsTriggerRef.current; pendingSessionToolRef.current = () => openInspector(tab); },
        conversationLive,
      },
      viewportProps: {
        workspaceId, conversationId, conversationData: conversation.data, conversationPending: conversation.isPending,
        conversationIsError: conversation.isError, conversationQueryIsError: conversationQuery.isError,
        conversationIsSuccess: conversation.isSuccess, conversationColdEmptyFallback, conversationLoadError,
        conversationSetupActive: Boolean(conversationSetup), assistant, creationStageOne, isAgentSession,
        isPageAssistant, isCenteredEmpty, isCenteredAgentEmpty, isCenteredCreationEmpty, isPromptEntry,
        agentCandidateId, agentCandidateName, displayName: identity.data?.displayName, submittingMessage,
        threadReadOnly, cloudState, composer, sendError, environmentOnboarding,
        machinesUnavailable: machines.isLoading || machines.isError, runningMachineCount: runningMachines.length,
        tasksUnavailable: tasks.isLoading || tasks.isError, activeTaskCount: activeTasks.length,
        serverlessUnavailable: serverless.isLoading || serverless.isError,
        enabledServerlessCount: serverless.data?.filter((item) => item.enabled).length ?? 0,
        onOpenResource: openResource, selectMention, setSelectedMention, inputRef,
        send: (val) => { void send(val); }, setInput, proposals, mutationEnvironment, runtimeData: runtimeOptions.data,
        decideProposalPending: decideProposal.isPending, proposalDecisionErrorId,
        onDecideProposal: (proposal, decision) => decideProposal.mutate({ proposal, decision }),
        onRefreshConversation: () => { void queryClient.invalidateQueries({ queryKey: chatQueryKey(workspaceId, conversationId, executionEnvironmentScope) }); },
        onDevelopmentEnvironmentCompleted: () => {
          void queryClient.invalidateQueries({ queryKey: chatQueryKey(workspaceId, conversationId, executionEnvironmentScope) });
          void queryClient.invalidateQueries({ queryKey: ["personal-development-environment"] });
        },
        threadChat, projectMainSelected, defaultAgentSpeakerName, assistantRuntimeScope, executionDetailSource,
        executionSelectionSourceKey: executionDetails?.selection?.sourceKey, executionSelectionTurnId: executionDetails?.selection?.turnId,
        history, cloudEnvironmentReady, cloudChatAccessible, messageSearchRequest, tasksData: tasks.data,
        roleAgentSessions: roleAgents.data?.sessions, timeline, contextBoundaryMessageId, contextDivider, activeTurn,
        pendingPermissionId, resolvedPermissionIds, scopedPermissionError, onPermission: handlePermission,
        continueAuthorization, renderStructuredQuestion, locateConversationMessage, messageTimeLabel, referenceActions,
        renderMessageReference, renderUserMessageText, renderMessageThreads, scheduleProposals, scheduleProposalsByTurn,
        scheduleProposalController, onRejectScheduleProposal: (target) => decideProposal.mutate({ proposal: target, decision: "reject" }),
        respondToQuestionPending: respondToQuestion.isPending, respondToQuestionIsError: respondToQuestion.isError,
        assistantQuestionDrafts, onAssistantQuestionDraftChange: handleAssistantQuestionDraftChange, onQuestionResponse: handleQuestionResponse,
        ...editingHistoryViewportProps,
        localSync, recoveryPending, hasDraft, recoverableMessageId: recoverableMessage?.id,
        onCancelOutbox: (outboxItem) => { if (!inputRef.current?.value.trim()) setInput(outboxItem.request.text); void localSync.removeOutbox(outboxItem); },
        onRestoreFailedMessage: restoreFailedMessage, onRetryFailedMessage: retryFailedMessage, dispatchMentionPending: dispatchMention.isPending,
        onOpenAction: openAction, onSelectWorkflowTask: (taskId) => { setSelectedWorkflowTaskId(taskId); openInspector("workflow"); },
        onOpenTask: (taskId) => navigate(`/w/${workspaceId}/tasks/${taskId}`),
        onOpenTaskWorkNode: (taskId, workNodeId) => navigate(`/w/${workspaceId}/tasks/${taskId}?stage=${encodeURIComponent(workNodeId)}`),
        platformResources, onPrepareResourceDependency: prepareResourceDependency, project, executionEnvironment, mainWorkbench,
        onOpenA2uiThread: (id) => { setInspectorOpen(false); updateThreadPanel({ panel: undefined, manage: undefined, thread: id, threadView: "chat" }); },
        onOpenOverviewFromA2ui: openOverviewFromA2ui, activeACPMessage, activeMember, activeSpeakerName, typing, typingState,
        typingLabel, failedTurn, failedMember, pendingPrompt,
      },
    },
    boundary: { threadChat, environmentBlocked: Boolean(environmentBlocked), environmentRechecking, waitingLabel: t("chat.preparation.waiting"), environmentOnboarding },
    earlyReturn: {
      normalizeThreadRoute, assistant, openReplyFile, chatImagePreviewValue, onRetryProjects: () => void projects.refetch(), t,
      loadingProjectMain: Boolean((!assistant && !threadChat && projectId && threadId && projects.isPending && !projects.data) || (!assistant && cloudChatAccessible && projectId && !conversationId && projects.isPending && !projects.data)),
      projectMainFailed: Boolean(!assistant && cloudChatAccessible && projectId && !conversationId && ((projects.isError && !(projects.data && isChatAgentServerUnavailable(projects.error))) || !project)),
      assistantSessionMismatch: Boolean(assistant && conversationId && conversation.data && conversation.data.conversation.type !== "assistant_chat"),
    },
    threadRender: {
      workspaceId, executionEnvironmentScope, fileEntry, sourceTargetId, sourceAnchor,
      renderPane: (props) => <ThreadChatPane key={`${workspaceId}:${executionEnvironmentScope}:${props.thread.id}`} {...props} />,
    },
    shell: {
      assistant, thread, searchParams, setSearchParams, isAgentSession, conversationId, activeMachineTier: activeMachine?.tier,
      workspaceId, activeTurn, threadReadOnly, revealReference, revealChanges, attachReference, openReplyFile,
      chatImagePreviewValue, resourcePanelOpen, workspaceLayout, setWorkspaceLayout, platformResources, prepareResourceFollowup,
      setThreadWorkspace, paneRef, threadChat, executionEnvironmentScope, executionEnvironment, userId: identity.data?.userId,
      identitySuccess: identity.isSuccess, projectId, project, projectMainSelected, threadsPanelOpen, overviewFocus,
      updateThreadPanel, openThreadsPanel, closeThreadPanel, navigate, filesPanelOpen, workspacePanelId, isCompanionEnvironment,
      repositoryBindings, workspaceMounted, closeWorkspace, filesExpanded, metadataKey, setWorkspacePanel,
      activeMachine: machines.data?.[0], fileScope, cloudEnvironmentReady, preparationVerifiedReady: preparation.verifiedReady,
      inspectorOpen, setInspectorOpen, threadWorkspaceOpen, inspectorTab, conversationData: conversation.data,
      conversationPending: conversation.isPending, conversationIsError: conversation.isError, proposals, tasksData: tasks.data,
      tasksLoading: tasks.isLoading, tasksFailed: tasks.isError, decideProposalPending: decideProposal.isPending,
      proposalDecisionErrorId, onDecideProposal: (proposal, decision) => decideProposal.mutate({ proposal, decision }),
      onRetryConversation: () => void conversation.refetch(), onRetryTasks: () => void tasks.refetch(), selectedWorkflowTaskId,
      onSelectWorkflowTaskId: setSelectedWorkflowTaskId, runtimeId: runtimeId ?? "", onSetInput: setInput, modelChoice, roleBindings,
      onChangeRoleBindings: (id, value) => setRoleBindings((current) => ({ ...current, [id]: value })),
      roleActionError: decideAgent.isError || (confirmRoleAgents.isError && !collaborationStart) ? t("chat.workspaceChatPage.memberJoiningFailedPleaseCheckTheSelected") : undefined,
      roleAgentsData: roleAgents.data, roleAgentsPending: roleAgents.isPending, roleAgentsError: roleAgents.isError,
      roleDeciding: decideAgent.isPending || confirmRoleAgents.isPending || Boolean(currentCollaborationStart && continueCollaboration.isPending),
      roleLeaving: leaveAgent.isPending, onRetryRoles: () => void roleAgents.refetch(), roleConfigurations,
      onChangeRoleConfiguration: (recommendationId, value) => setRoleConfigurations((current) => ({ ...current, [recommendationId]: value })),
      onDecideAgent: (recommendation, decision, artifactConfiguration, executionBinding) => decideAgent.mutate({ recommendation, decision, artifactConfiguration, executionBinding }),
      onConfirmAllAgents: (confirmations) => confirmRoleAgents.mutate(confirmations), currentCollaborationStart,
      continueCollaborationError: continueCollaboration.isError,
      onRetryCollaborationStart: () => {
        if (!currentCollaborationStart) return;
        continueCollaboration.mutate(currentCollaborationStart, {
          onSuccess: () => {
            if (conversationScopeRef.current === `${currentCollaborationStart.workspaceId}\u0000${executionEnvironmentScope}\u0000${currentCollaborationStart.conversationId}`) setCollaborationStart(undefined);
          },
        });
      },
      onLeaveAgent: (session) => leaveAgent.mutate(session), activeSidecar, cloudChatAccessible, closeSidecar, projectSettingsTab,
      setProjectSettingsTab, repositoryFocusRef: composerFiles.repositoryFocusRef, pendingRepositoryReturnFocusRef,
      onReloadProjects: () => projects.refetch().then((res) => res.data), scheduleProposalController, nativeProvider,
      cloudState, onCloseNativeTerminal: closeNativeTerminal, overlayTools,
    },
  });
}

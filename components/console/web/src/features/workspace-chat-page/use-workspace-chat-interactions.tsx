import { useMemo, type Dispatch, type MutableRefObject, type ReactNode, type SetStateAction } from "react";
import type { NavigateFunction } from "react-router-dom";
import type { ChatProject } from "../../api/chat-projects";
import type { ChatFeedback } from "../../lib/i18n/chat-feedback";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import type { AgentActionMode, AgentWorkMode, ChatConversationDetail, ChatConversationMessage, ChatConversationTurn, ChatConversationType, ConversationFileScope, ModelRef } from "../../lib/types";
import type { ChatAgentMention, ChatPromptInputHandle } from "../../components/chat-prompt-input";
import { ChatMessageReferenceActions } from "../../components/chat-message-reference-actions";
import type { FileReference } from "../../components/session-editor-state";
import type { ChatTeamSelection } from "../../components/chat-team-picker";
import type { RoleWorkIntent } from "../../components/role-work-intent";
import { visibleAssistantMessage } from "../../lib/assistant-message-context";
import type { ThreadChatContext } from "../workspace-chat/workspace-chat-thread-shell";
import { type SessionInspectorTab } from "../workspace-chat/agent-session-inspector";
import { useWorkspaceChatAttachments } from "./use-workspace-chat-attachments";
import { useWorkspaceChatRecoveryActions } from "../workspace-chat/use-workspace-chat-recovery-actions";
import { useWorkspaceChatHistoryEdit } from "./use-workspace-chat-history-edit";
import { createWorkspaceInspectorControls, navigateForChatAction, openWorkspaceSessionInspector } from "./workspace-chat-preparation";
import { buildWorkspaceChatSendError } from "./workspace-chat-conversation-pane";
import { findMemberMentionForMessage, resolveFailedTurnRecoverableMessage } from "../workspace-chat/workspace-chat-recovery";
import { executeWorkspaceChatSend } from "../workspace-chat/workspace-chat-send-helper";
import type { EmbeddedAssistant } from "../workspace-chat/workspace-chat-helpers";

type AttachmentHookInput = Parameters<typeof useWorkspaceChatAttachments>[0];
type HistoryEditInput = Parameters<typeof useWorkspaceChatHistoryEdit>[0];
type RecoveryInput = Parameters<typeof useWorkspaceChatRecoveryActions>[0];
type SendHelperInput = Parameters<typeof executeWorkspaceChatSend>[0];
type ComponentEventList = NonNullable<ChatConversationDetail["events"]>;

export interface WorkspaceChatInteractionsInput {
  t: RecoveryInput["t"];
  navigate: NavigateFunction;
  workspaceId: string;
  conversationId: string;
  projectId: string;
  userId?: string;
  assistant?: EmbeddedAssistant;
  threadChat?: ThreadChatContext;
  project?: ChatProject;
  thread?: { rootPath?: string };
  projectMainSelected: boolean;
  isAgentSession: boolean;
  isCompanionEnvironment: boolean;
  cloudEnvironmentReady: boolean;
  cloudChatAccessibleRef: MutableRefObject<boolean>;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  mutationEnvironment?: ExecutionEnvironment;
  conversationType: ChatConversationType;
  runtimeId?: string;
  conversationData?: ChatConversationDetail;
  quickRepositoriesValid: boolean;
  quickChatDraft: SendHelperInput["quickChatDraft"];
  preparationVerifiedReady: boolean;
  history: { viewingPast: boolean; eventsIncomplete: boolean };
  historyBlocksSend: boolean;
  employeeBlocked: boolean;
  threadReadOnly: boolean;
  allMessages: ChatConversationMessage[];
  streamItems: HistoryEditInput["streamItems"];
  messages: ChatConversationMessage[];
  attentionEvents: ComponentEventList;
  turnForMessage: Map<string, string>;
  acpTurnByID: HistoryEditInput["acpTurnByID"];
  activeTurn?: ChatConversationTurn;
  currentTurn?: ChatConversationTurn;
  contextStartAt?: string;
  displayMessages: ChatConversationMessage[];
  roleAgentSessions: NonNullable<Parameters<typeof findMemberMentionForMessage>[3]>;
  teamInstruction: string;
  teamSelection?: ChatTeamSelection;
  setTeamSelection: Dispatch<SetStateAction<ChatTeamSelection | undefined>>;
  mainInputBusy: boolean;
  actionMode: AgentActionMode;
  workMode: AgentWorkMode;
  requestedModel: ModelRef | undefined;
  modelChoice: SendHelperInput["modelChoice"] & { unavailable: boolean; catalog: { isError: boolean } };
  nativeThinking: SendHelperInput["nativeThinking"];
  runtimeUnavailable: boolean;
  mentionWorkIntent: RoleWorkIntent;
  mentionRequirement: number | undefined;
  mentionWorkError: boolean;
  mentionWorkFetching: boolean;
  selectedMention?: ChatAgentMention;
  setSelectedMention: (mention?: ChatAgentMention) => void;
  selectedEmployeeId?: string;
  newDiscussion: boolean;
  hasInputText: boolean;
  getInput: () => string;
  setInput: (value: string | ((current: string) => string)) => void;
  inputDraft: { key: string };
  messageDraft: {
    reference: SendHelperInput["messageReference"];
    scope: SendHelperInput["messageDraftScope"];
    setReference: HistoryEditInput["quoteSetReference"];
    clearSubmitted: SendHelperInput["clearSubmittedMessageDraft"];
  };
  fileReferences: FileReference[];
  setFileReferences: Dispatch<SetStateAction<FileReference[]>>;
  skillReferences: SendHelperInput["skillReferences"];
  setSkillReferences: Dispatch<SetStateAction<SendHelperInput["skillReferences"]>>;
  mcpSelection: SendHelperInput["mcpSelection"];
  setMCPSelection: Dispatch<SetStateAction<SendHelperInput["mcpSelection"]>>;
  composerFiles: SendHelperInput["composerFiles"] & { restoreContext: RecoveryInput["restoreFileContext"] };
  platformResources: SendHelperInput["platformResources"];
  activeSidecar: SendHelperInput["activeSidecar"];
  setSidecarSource: SendHelperInput["setSidecarSource"];
  queueState: { revision: number; paused?: boolean };
  mainHistoryPaused: boolean;
  localSyncEnabled: boolean;
  localSync: { enqueueOutbox: SendHelperInput["enqueueOutbox"] };
  employeeCandidates: { isError: boolean; refetch: () => Promise<unknown> };
  publishedAgents: { isError: boolean; refetch: () => Promise<unknown> };
  sendMessage: {
    isPending: boolean;
    error: unknown;
    variables?: { retryTurnId?: string };
    mutate: SendHelperInput["sendMessageMutate"];
  };
  dispatchMention: {
    isPending: boolean;
    error: unknown;
    mutate: SendHelperInput["dispatchMentionMutate"];
  };
  cancelTurn: {
    isPending: boolean;
    mutate: (input: {
      turn: ChatConversationTurn; workspaceId: string; conversationId: string; queueRevision: number;
      wasQueuePaused: boolean; environment?: ExecutionEnvironment; scope: string; requestScope: string;
    }) => void;
  };
  companionReadFile?: AttachmentHookInput["companionReadFile"];
  conversationScopeRef: MutableRefObject<string>;
  paneRef: MutableRefObject<HTMLDivElement | null>;
  inputRef: MutableRefObject<ChatPromptInputHandle | null>;
  questionResponseRetryRef: RecoveryInput["questionResponseRetryRef"];
  cleanRetryKeyRef: MutableRefObject<string>;
  retryRequestRef: RecoveryInput["retryRequestRef"];
  mentionRetryRef: MutableRefObject<any>;
  workspaceReturnRef: MutableRefObject<HTMLElement | null>;
  sessionToolReturnRef: MutableRefObject<HTMLElement | null>;
  collaborationTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  sessionToolsTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  fileTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  liveTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  pendingSessionToolRef: MutableRefObject<(() => void) | undefined>;
  threadWorkspaceOpen: boolean;
  setThreadWorkspace: (open: boolean) => void;
  threadsPanelOpen: boolean;
  closeThreadPanel: () => void;
  openWorkspace: () => void;
  workspaceOpen: boolean;
  inspectorTab: Exclude<SessionInspectorTab, "files">;
  setInspectorTab: (tab: Exclude<SessionInspectorTab, "files">) => void;
  setInspectorOpen: (open: boolean) => void;
  setContextOpen: (open: boolean) => void;
  setLiveOpen: (open: boolean) => void;
  setFileScope: (scope: ConversationFileScope) => void;
  setReferenceError: Dispatch<SetStateAction<ChatFeedback>>;
  setLocalPreview: Dispatch<SetStateAction<FileReference | undefined>>;
  setRevealReference: AttachmentHookInput["setRevealReference"];
  setRevealChanges: AttachmentHookInput["setRevealChanges"];
  setReferenceFocus: HistoryEditInput["setReferenceFocus"];
  editingHistoryMessage?: HistoryEditInput["editingHistoryMessage"];
  setEditingHistoryMessage: HistoryEditInput["setEditingHistoryMessage"];
  setPendingUploadSend: SendHelperInput["setPendingUploadSend"];
  setPendingQueued: Dispatch<SetStateAction<boolean>>;
  setPendingPrompt: Dispatch<SetStateAction<string>>;
  searchParams: HistoryEditInput["searchParams"];
  setSearchParams: HistoryEditInput["setSearchParams"];
  locateConversationMessage: HistoryEditInput["locateConversationMessage"];
  verifyThreadConversation: HistoryEditInput["verifyThreadConversation"];
  assertThreadWritable: RecoveryInput["assertThreadWritable"];
  sendChatMessage: HistoryEditInput["sendChatMessage"];
  closeExecutionDetails?: () => void;
}

export function useWorkspaceChatInteractions(input: WorkspaceChatInteractionsInput) {
  const { t, navigate, workspaceId, conversationId, projectId, assistant, threadChat, project, isAgentSession } = input;
  const attachmentControls = useWorkspaceChatAttachments({
    workspaceId, conversationId, projectId, userId: input.userId ?? "", executionEnvironment: input.executionEnvironment,
    conversationScopeRef: input.conversationScopeRef, rootPath: threadChat?.thread.rootPath ?? input.thread?.rootPath ?? project?.rootPath,
    isAgentSession, cloudEnvironmentReady: input.cloudEnvironmentReady, isCompanionEnvironment: input.isCompanionEnvironment,
    companionReadFile: input.companionReadFile, fileReferences: input.fileReferences, setFileReferences: input.setFileReferences,
    setReferenceError: input.setReferenceError, setLocalPreview: input.setLocalPreview, setRevealReference: input.setRevealReference,
    setRevealChanges: input.setRevealChanges, setFileScope: input.setFileScope, openWorkspace: input.openWorkspace,
    platformResourcesBusy: input.platformResources.busy, platformResourcesActiveId: input.platformResources.activeId ?? undefined,
    closePlatformStore: () => input.platformResources.store.close(), threadWorkspaceOpen: input.threadWorkspaceOpen,
    setThreadWorkspace: input.setThreadWorkspace, threadsPanelOpen: input.threadsPanelOpen, closeThreadPanel: input.closeThreadPanel,
    workspaceReturnRef: input.workspaceReturnRef, closeExecutionDetails: input.closeExecutionDetails, inputRef: input.inputRef,
  });
  const recoverableMessage = resolveFailedTurnRecoverableMessage(input.activeTurn, input.currentTurn, input.messages, input.contextStartAt);
  const memberMentionForMessage = (message: ChatConversationMessage): ChatAgentMention | undefined =>
    findMemberMentionForMessage(message, input.conversationData?.turns, input.turnForMessage, input.roleAgentSessions, t);
  const hasDraft = Boolean(input.hasInputText || input.messageDraft.reference || input.fileReferences.length || input.composerFiles.uploadedPaths.length || input.skillReferences.length);
  const recovery = useWorkspaceChatRecoveryActions({
    t, workspaceId, conversationId, executionEnvironmentScope: input.executionEnvironmentScope,
    executionEnvironment: input.executionEnvironment, mutationEnvironment: input.mutationEnvironment, projectId,
    conversationType: input.conversationType, runtimeId: input.runtimeId, isAgentSession, assistant, actionMode: input.actionMode,
    requestedModel: input.requestedModel, modelChoiceUnavailable: input.modelChoice.unavailable,
    modelChoiceCatalogError: input.modelChoice.catalog.isError, currentTurn: input.currentTurn, recoverableMessage,
    sendMessagePending: input.sendMessage.isPending, dispatchMentionPending: input.dispatchMention.isPending, hasDraft,
    conversationScopeRef: input.conversationScopeRef, questionResponseRetryRef: input.questionResponseRetryRef,
    cleanRetryKeyRef: input.cleanRetryKeyRef, retryRequestRef: input.retryRequestRef, inputRef: input.inputRef,
    assertThreadWritable: input.assertThreadWritable, verifyThreadConversation: input.verifyThreadConversation,
    memberMentionForMessage, setInput: input.setInput, setMessageReference: input.messageDraft.setReference,
    restoreFileContext: input.composerFiles.restoreContext, setFileReferences: input.setFileReferences,
    setSkillReferences: input.setSkillReferences, setSelectedMention: input.setSelectedMention,
    setPendingQueued: input.setPendingQueued, setPendingPrompt: input.setPendingPrompt,
    setReferenceError: input.setReferenceError, sendMessageMutate: input.sendMessage.mutate,
    dispatchMentionMutate: input.dispatchMention.mutate,
  });
  const historyEdit = useWorkspaceChatHistoryEdit({
    workspaceId, conversationId, executionEnvironment: input.executionEnvironment,
    executionEnvironmentScope: input.executionEnvironmentScope, isAgentSession, projectMainSelected: input.projectMainSelected,
    isThreadChat: Boolean(threadChat),
    threadReadOnly: input.threadReadOnly, submittingMessage: input.sendMessage.isPending || input.dispatchMention.isPending,
    activeTurn: input.activeTurn, cancelTurnPending: input.cancelTurn.isPending, cleanContextPending: recovery.cleanContext.isPending,
    historyViewingPast: input.history.viewingPast, historyEventsIncomplete: input.history.eventsIncomplete,
    recoverableMessageId: recoverableMessage?.id, allMessages: input.allMessages, streamItems: input.streamItems,
    turnForMessage: input.turnForMessage, acpTurnByID: input.acpTurnByID, conversationScopeRef: input.conversationScopeRef,
    searchParams: input.searchParams, setSearchParams: input.setSearchParams, actionMode: input.actionMode,
    workMode: input.workMode, runtimeId: input.runtimeId, requestedModel: input.requestedModel,
    nativeSelectedThinking: input.nativeThinking.selected, assistantContext: assistant?.context, inputRef: input.inputRef,
    quoteSetReference: input.messageDraft.setReference, setReferenceFocus: input.setReferenceFocus,
    setReferenceError: input.setReferenceError, editingHistoryMessage: input.editingHistoryMessage, setEditingHistoryMessage: input.setEditingHistoryMessage,
    locateConversationMessage: input.locateConversationMessage, verifyThreadConversation: input.verifyThreadConversation,
    roleAgentSessions: input.roleAgentSessions, selectedEmployeeId: input.selectedEmployeeId, sendChatMessage: input.sendChatMessage,
  });
  const send = (value = input.getInput()) => executeWorkspaceChatSend({
    rawValue: value, historyBlocksSend: input.historyBlocksSend, employeeBlocked: input.employeeBlocked,
    cloudChatAccessible: input.cloudChatAccessibleRef.current, isAgentSession, composerFiles: input.composerFiles,
    conversationId, projectId, project, quickRepositoriesValid: input.quickRepositoriesValid,
    isCompanionEnvironment: input.isCompanionEnvironment, quickChatDraft: input.quickChatDraft,
    cloudEnvironmentReady: input.cloudEnvironmentReady, preparationVerifiedReady: input.preparationVerifiedReady,
    setReferenceError: input.setReferenceError, messageReference: input.messageDraft.reference,
    messageDraftScope: input.messageDraft.scope, clearSubmittedMessageDraft: input.messageDraft.clearSubmitted,
    messageReferenceAnchor: historyEdit.messageReferenceAnchor, selectedMention: input.selectedMention,
    platformResources: input.platformResources, t, skillReferences: input.skillReferences, mcpSelection: input.mcpSelection,
    assistant, projectMainSelected: input.projectMainSelected, displayMessages: input.displayMessages,
    activeSidecar: input.activeSidecar, setSidecarSource: input.setSidecarSource, conversationType: input.conversationType,
    runtimeId: input.runtimeId ?? "", setInput: input.setInput, paneRef: input.paneRef, fileReferences: input.fileReferences,
    workspaceId, teamInstruction: input.teamInstruction, teamSelection: input.teamSelection,
    sendMessagePending: input.sendMessage.isPending, dispatchMentionPending: input.dispatchMention.isPending,
    cleanContextPending: recovery.cleanContext.isPending, submitEditedHistoryPending: historyEdit.submitEditedHistoryMessage.isPending,
    activeTurn: input.activeTurn, setPendingUploadSend: input.setPendingUploadSend, conversationScopeRef: input.conversationScopeRef,
    cleanRetryKeyRef: input.cleanRetryKeyRef, cleanContextMutate: (key, opts) => recovery.cleanContext.mutate(key, opts),
    workMode: input.workMode, mainInputBusy: input.mainInputBusy, modelChoice: input.modelChoice,
    runtimeUnavailable: input.runtimeUnavailable, mentionWorkIntent: input.mentionWorkIntent,
    mentionRetryRef: input.mentionRetryRef, mentionRequirement: input.mentionRequirement,
    mentionWorkError: input.mentionWorkError, mentionWorkFetching: input.mentionWorkFetching, actionMode: input.actionMode,
    setPendingQueued: input.setPendingQueued, setPendingPrompt: input.setPendingPrompt, setFileReferences: input.setFileReferences,
    dispatchMentionMutate: (req) => input.dispatchMention.mutate(req), setSelectedMention: input.setSelectedMention,
    requestedModel: input.requestedModel, nativeThinking: input.nativeThinking, retryRequestRef: input.retryRequestRef,
    localSyncEnabled: input.localSyncEnabled, userId: input.userId, enqueueOutbox: input.localSync.enqueueOutbox,
    executionEnvironmentScope: input.executionEnvironmentScope, executionEnvironment: input.executionEnvironment,
    selectedEmployeeId: input.selectedEmployeeId, newDiscussion: input.newDiscussion, conversationData: input.conversationData,
    setSkillReferences: input.setSkillReferences, setMCPSelection: input.setMCPSelection,
    sendMessageMutate: (req) => input.sendMessage.mutate(req), draftInputKey: input.inputDraft.key,
  });
  const referenceActions = (message: ChatConversationMessage): ReactNode => (
    <ChatMessageReferenceActions
      text={visibleAssistantMessage(message.text)}
      onQuote={() => historyEdit.quoteMessage(message)}
      onEdit={historyEdit.canEditHistoryMessage(message) ? () => historyEdit.startEditHistoryMessage(message) : undefined}
      messageRole={message.role === "user" ? "user" : "assistant"}
      events={input.attentionEvents}
      turnId={input.turnForMessage.get(message.id) ?? message.turnId}
    />
  );
  const recoveryPending = input.sendMessage.isPending || input.dispatchMention.isPending || recovery.cleanContext.isPending;
  const sendError = buildWorkspaceChatSendError({
    sendError: input.sendMessage.error, dispatchError: input.dispatchMention.error,
    sendRetryTurnId: input.sendMessage.variables?.retryTurnId, mainHistoryPaused: input.mainHistoryPaused,
    hasTeamSelection: Boolean(input.teamSelection), disabled: input.threadReadOnly,
    sendPending: input.sendMessage.isPending, dispatchPending: input.dispatchMention.isPending,
    mentionRetryRef: input.mentionRetryRef, retryRequestRef: input.retryRequestRef, setInput: input.setInput,
    setPendingPrompt: input.setPendingPrompt, onDispatchMention: input.dispatchMention.mutate,
    onSendMessage: input.sendMessage.mutate, t,
  });
  const openAction = (action: NonNullable<ChatConversationMessage["action"]>, prompt: string) =>
    navigateForChatAction(navigate, workspaceId, action, prompt);
  const openContext = (path: string) => { input.setContextOpen(false); navigate(`/w/${workspaceId}/${path}`); };
  const changeFileScope = (scope: ConversationFileScope) => input.setFileScope(scope);
  const openInspector = (tab: SessionInspectorTab) => openWorkspaceSessionInspector({
    tab, platformResourcesBusy: input.platformResources.busy, platformResourcesActiveId: input.platformResources.activeId ?? undefined,
    closePlatformStore: () => input.platformResources.store.close(), threadWorkspaceOpen: input.threadWorkspaceOpen,
    setThreadWorkspace: input.setThreadWorkspace, threadsPanelOpen: input.threadsPanelOpen, closeThreadPanel: input.closeThreadPanel,
    workspaceReturnRef: input.workspaceReturnRef, sessionToolReturnRef: input.sessionToolReturnRef,
    fileTriggerRef: input.fileTriggerRef, openWorkspace: input.openWorkspace,
    setInspectorTab: input.setInspectorTab, setInspectorOpen: input.setInspectorOpen,
  });
  const inspectorControls = createWorkspaceInspectorControls({
    inspectorTab: input.inspectorTab, sessionToolReturnRef: input.sessionToolReturnRef,
    collaborationTriggerRef: input.collaborationTriggerRef, sessionToolsTriggerRef: input.sessionToolsTriggerRef,
    fileTriggerRef: input.fileTriggerRef, liveTriggerRef: input.liveTriggerRef,
    pendingSessionToolRef: input.pendingSessionToolRef, setLiveOpen: input.setLiveOpen,
  });
  const submittingMessage = input.sendMessage.isPending || input.dispatchMention.isPending;
  const continueAuthorization = !input.history.viewingPast && !input.history.eventsIncomplete && !submittingMessage
    ? () => { void send(t("chat.authorization.manualContinuePrompt")); }
    : undefined;
  const hasAnyUserMessage = useMemo(() => input.allMessages.some((message) => message.role === "user"), [input.allMessages]);
  const stopCurrentTurn = () => {
    if (input.activeTurn) {
      input.cancelTurn.mutate({
        turn: input.activeTurn, workspaceId, conversationId, queueRevision: input.queueState.revision,
        wasQueuePaused: Boolean(input.queueState.paused), environment: input.mutationEnvironment,
        scope: input.executionEnvironmentScope, requestScope: input.conversationScopeRef.current,
      });
    }
  };
  const retryAvailableAgents = () => {
    if (input.employeeCandidates.isError) void input.employeeCandidates.refetch();
    if (input.publishedAgents.isError) void input.publishedAgents.refetch();
  };
  return {
    ...attachmentControls, ...recovery, ...historyEdit, ...inspectorControls,
    send, recoverableMessage, hasDraft, referenceActions, recoveryPending, sendError,
    openAction, openContext, changeFileScope, openInspector, submittingMessage,
    continueAuthorization, hasAnyUserMessage, stopCurrentTurn, retryAvailableAgents,
  };
}

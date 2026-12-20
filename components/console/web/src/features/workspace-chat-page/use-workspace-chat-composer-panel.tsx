import { useCallback, useEffect, useMemo, useRef, type Dispatch, type MutableRefObject, type RefObject, type SetStateAction } from "react";
import { useConsoleStateQueryClient } from "../../components/console-state-provider";
import type { ChatAgentMention, ChatPromptInputHandle, ChatSkillReference } from "../../components/chat-prompt-input";
import { WorkspaceChatComposerPanel } from "../../features/workspace-chat/workspace-chat-composer-panel";
import type { ACPProjection } from "../../components/agent-acp-frames";
import { collectPendingApprovals } from "../workspace-chat/chat-pending-approval-banner";
import { useI18n } from "../../components/use-i18n";
import { composerPredictionContext, composerPredictionTurn } from "../../lib/composer-prediction-target";
import { promptReferenceKey } from "../../lib/prompt-capability-reference";
import { useComposerCapabilities } from "../../components/composer-capabilities";
import { useComposerFiles } from "../../components/composer-files";
import type { FileReference } from "../../components/session-editor-state";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import type { ChatFeedback } from "../../lib/i18n/chat-feedback";
import { isPlatformAssistantMention, platformAssistantMention } from "../../lib/platform-assistant-employee";
import type { ComposerSelection } from "../../lib/composer-types";
import type { useQuickChatDraft } from "../../components/use-quick-chat-draft";
import type {
  AgentActionMode,
  AgentWorkMode,
  Capability,
  ChatConversation,
  ChatConversationDetail,
  ChatConversationTurn,
  ChatMessageReference,
  ModelRef,
} from "../../lib/types";

type MCPSelection = NonNullable<ComposerSelection["mcpSelection"]>;
type QuickChatDraft = ReturnType<typeof useQuickChatDraft>;
type ChatQueueState = { revision?: number; paused?: boolean; editingTurnId?: string };

const emptySkills: Capability[] = [];
const emptySkillReferences: ChatSkillReference[] = [];
const emptyAgents: ChatAgentMention[] = [];
const emptyPermissionIds: ReadonlySet<string> = new Set();

export function useWorkspaceChatComposerPanel(props: {
  workspaceId: string;
  userId: string;
  identityIsError: boolean;
  conversationId: string;
  projectId: string;
  searchParams: URLSearchParams;
  setSearchParams: (next: URLSearchParams | ((current: URLSearchParams) => URLSearchParams), options?: { replace?: boolean }) => void;
  assistant?: Parameters<typeof WorkspaceChatComposerPanel>[0]["assistant"];
  isPageAssistant: boolean;
  isAgentSession: boolean;
  isCompanionEnvironment: boolean;
  isCenteredEmpty: boolean;
  isProjectMainComposer: boolean;
  projectMainSelected: boolean;
  isPromptEntry: boolean;
  conversationConfirmed: boolean;
  conversationQueryIsError: boolean;
  conversationData?: ChatConversationDetail;
  cloudChatAccessible: boolean;
  cloudEnvironmentReady: boolean;
  preparationVerifiedReady: boolean;
  preparationReadyForDisplay: boolean;
  preparationIsFetching: boolean;
  historyViewingPast: boolean;
  historyEventsIncomplete: boolean;
  historyBlocksSend: boolean;
  employeeBlocked: boolean;
  retiredTargetReason?: string;
  typing: boolean;
  activeTurn?: ChatConversationTurn;
  activeSpeakerName: string;
  mainInputBusy: boolean;
  queueState: ChatQueueState;
  hasRunningNonDormantTurn: boolean;
  hasThreadChat: boolean;
  newDiscussion: boolean;
  submittingMessage: boolean;
  sendMessagePending: boolean;
  dispatchMentionPending: boolean;
  cleanContextPending: boolean;
  submitEditedHistoryPending: boolean;
  recoverMainHistoryPending: boolean;
  queueCommandPending: boolean;
  wakeHistoryPending: boolean;
  cancelTurnPending: boolean;
  respondToQuestionPending: boolean;
  cloudState: Parameters<typeof WorkspaceChatComposerPanel>[0]["cloudState"];
  activeMachine: Parameters<typeof WorkspaceChatComposerPanel>[0]["activeMachine"];
  threadStatus: Parameters<typeof WorkspaceChatComposerPanel>[0]["threadStatus"];
  projectsStatus: Parameters<typeof WorkspaceChatComposerPanel>[0]["projectsStatus"];
  employeeStatus: Parameters<typeof WorkspaceChatComposerPanel>[0]["employeeStatus"];
  quickRepositoriesValid: boolean;
  quickChatDraft: QuickChatDraft;
  onRepositoryValidityChange: (valid: boolean) => void;
  composerFiles: ReturnType<typeof useComposerFiles>;
  composerCapabilities: ReturnType<typeof useComposerCapabilities>;
  modelChoice: Parameters<typeof WorkspaceChatComposerPanel>[0]["modelChoice"];
  requestedModel?: ModelRef;
  runtimeUnavailable: boolean;
  runtimeId?: string;
  runtimeFrozen: boolean;
  preparedTeamActive: boolean;
  nativeThinking: Parameters<typeof WorkspaceChatComposerPanel>[0]["nativeThinking"];
  latestConversationTurn?: ChatConversationTurn;
  platformResources: Parameters<typeof WorkspaceChatComposerPanel>[0]["platformResources"];
  localPreview: Parameters<typeof WorkspaceChatComposerPanel>[0]["localPreview"];
  onCloseLocalPreview: () => void;
  draftMetadata: Parameters<typeof WorkspaceChatComposerPanel>[0]["draftMetadata"];
  waitingUploadSend: boolean;
  mainHistoryPaused: boolean;
  hasAnyUserMessage: boolean;
  pendingPrompt?: string;
  draftChannel: Parameters<typeof WorkspaceChatComposerPanel>[0]["draftComposerBaseProps"]["draftChannel"];
  inputDraftKey: string;
  externalInput: Parameters<typeof WorkspaceChatComposerPanel>[0]["draftComposerBaseProps"]["externalInput"];
  setInput: (value: string) => void;
  assistantRuntimeScope: string;
  chatControls: Parameters<typeof WorkspaceChatComposerPanel>[0]["draftComposerBaseProps"]["queue"];
  skillReferences: ChatSkillReference[];
  setSkillReferences: Dispatch<SetStateAction<ChatSkillReference[]>>;
  mcpSelection?: MCPSelection;
  setMCPSelection: Dispatch<SetStateAction<MCPSelection | undefined>>;
  skillOptions: Capability[];
  composerSkillOptions: Capability[];
  publishedSkillsLoading: boolean;
  marketplaceSkillsLoading: boolean;
  publishedSkillsError: boolean;
  marketplaceSkillsError: boolean;
  mentionAgents: ChatAgentMention[];
  employeeCandidatesLoading: boolean;
  publishedAgentsLoading: boolean;
  employeeCandidatesError: boolean;
  publishedAgentsError: boolean;
  selectedMention?: ChatAgentMention;
  setSelectedMention: (mention?: ChatAgentMention) => void;
  mentionWorkIntent: Parameters<typeof WorkspaceChatComposerPanel>[0]["mentionWorkIntent"];
  setMentionWorkIntent: Parameters<typeof WorkspaceChatComposerPanel>[0]["onChangeMentionWorkIntent"];
  mentionRequirement?: number;
  fileReferences: FileReference[];
  setFileReferences: Dispatch<SetStateAction<FileReference[]>>;
  messageReference?: ChatMessageReference;
  referenceAuthorLabel: (reference: ChatMessageReference) => string | undefined;
  messageReferenceAnchor: (reference: ChatMessageReference) => string | undefined;
  locateMessageReference: (reference: ChatMessageReference) => void;
  clearMessageReference: () => void;
  referenceError: Parameters<typeof WorkspaceChatComposerPanel>[0]["referenceError"];
  setReferenceError: Dispatch<SetStateAction<ChatFeedback>>;
  skillPickerRequest: number;
  setSkillPickerRequest: Dispatch<SetStateAction<number>>;
  predictionCatalogOpen: boolean;
  actionMode: AgentActionMode;
  actionModeScope: string;
  actionModeInitializedScopeRef: MutableRefObject<string>;
  setActionMode: (mode: AgentActionMode) => void;
  displayedWorkMode: AgentWorkMode;
  planningModeSupported: boolean;
  onChooseWorkMode: (mode: AgentWorkMode) => void;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  canUploadFilesInComposer: boolean;
  restoreCapabilityReferences: Parameters<typeof WorkspaceChatComposerPanel>[0]["draftComposerBaseProps"]["promptProps"]["onRestoreInlineReferences"];
  onComposerCatalogOpenChange: (open: boolean) => void;
  composerContainerRef: RefObject<HTMLDivElement | null>;
  attachmentInputRef: RefObject<HTMLInputElement | null>;
  inputRef: RefObject<ChatPromptInputHandle | null>;
  onAttachLocalFile: (file?: File) => void;
  send: (value?: string) => boolean | undefined;
  getInput: () => string;
  stopTurn: () => void;
  retryAgents: () => void;
  selectMention: (mention: ChatAgentMention) => void;
  onWakeMachine: () => void;
  onCancelPendingUpload: () => void;
  onRecoverMainHistory: () => void;
  onResumeQueue: () => void;
  onRevealFileReference: (reference: FileReference) => void;
  onSetNewRuntimeId: (runtimeId: string) => void;
  acpProjectionByTurn?: ReadonlyMap<string, ACPProjection>;
  attentionTurns?: readonly ChatConversationTurn[];
  supersededTurnIds?: ReadonlySet<string>;
  pendingPermissionId?: string;
  resolvedPermissionIds?: ReadonlySet<string>;
  onPermission?: (input: { turnId: string; requestId: string; optionId: string }) => void;
}) {
  const { t } = useI18n();
  const {
    workspaceId, userId, identityIsError, conversationId, projectId, searchParams, setSearchParams,
    assistant, isPageAssistant, isAgentSession, isCompanionEnvironment, isCenteredEmpty, isProjectMainComposer,
    projectMainSelected, isPromptEntry, conversationConfirmed, conversationQueryIsError, conversationData,
    cloudChatAccessible, cloudEnvironmentReady, preparationVerifiedReady, preparationReadyForDisplay, preparationIsFetching,
    historyViewingPast, historyEventsIncomplete, historyBlocksSend, employeeBlocked, retiredTargetReason, typing,
    activeTurn, activeSpeakerName, mainInputBusy, queueState, hasRunningNonDormantTurn, hasThreadChat, newDiscussion, submittingMessage, sendMessagePending, dispatchMentionPending,
    cleanContextPending, submitEditedHistoryPending, recoverMainHistoryPending, queueCommandPending, wakeHistoryPending,
    cancelTurnPending, respondToQuestionPending, cloudState, activeMachine, threadStatus, projectsStatus, employeeStatus,
    quickRepositoriesValid, quickChatDraft, onRepositoryValidityChange, composerFiles, composerCapabilities, modelChoice,
    requestedModel, runtimeUnavailable, runtimeId, runtimeFrozen, preparedTeamActive, nativeThinking, latestConversationTurn,
    platformResources, localPreview, onCloseLocalPreview, draftMetadata, waitingUploadSend, mainHistoryPaused,
    hasAnyUserMessage, pendingPrompt, draftChannel, inputDraftKey, externalInput, setInput, assistantRuntimeScope,
    chatControls, skillReferences, setSkillReferences, mcpSelection, setMCPSelection, skillOptions, composerSkillOptions,
    publishedSkillsLoading, marketplaceSkillsLoading, publishedSkillsError, marketplaceSkillsError, mentionAgents,
    employeeCandidatesLoading, publishedAgentsLoading, employeeCandidatesError, publishedAgentsError, selectedMention,
    setSelectedMention, mentionWorkIntent, setMentionWorkIntent, mentionRequirement, fileReferences, setFileReferences,
    messageReference, referenceAuthorLabel, messageReferenceAnchor, locateMessageReference, clearMessageReference,
    referenceError, setReferenceError, skillPickerRequest, setSkillPickerRequest, predictionCatalogOpen, actionMode,
    actionModeScope, actionModeInitializedScopeRef, setActionMode, displayedWorkMode, planningModeSupported, onChooseWorkMode,
    executionEnvironment, canUploadFilesInComposer, restoreCapabilityReferences, onComposerCatalogOpenChange,
    composerContainerRef, attachmentInputRef, inputRef, onAttachLocalFile, send, getInput, stopTurn, retryAgents,
    selectMention, onWakeMachine, onCancelPendingUpload, onRecoverMainHistory, onResumeQueue, onRevealFileReference,
    onSetNewRuntimeId,
  } = props;

  const composerLabel = isAgentSession
    ? t("chat.workspaceChatPage.describeTheWorkToBeDone")
    : t("chat.workspaceChatPage.askThePlatformIntelligentAssistant");
  const composerRecipient = selectedMention ?? (platformResources.contextDraft ? platformAssistantMention(t) : undefined);
  const sendButtonLabel = composerRecipient
    ? t("chat.workspaceChatPage.sendTo", { value1: composerRecipient.displayName })
    : activeTurn && !projectMainSelected
      ? t("chat.workspaceChatPage.addToQueue")
      : isAgentSession
        ? t("chat.workspaceChatPage.sendToAssistant")
        : t("chat.workspaceChatPage.sendToPlatformIntelligentAssistant");
  const predictionScope = JSON.stringify([userId, inputDraftKey, composerPredictionContext(conversationData)]);
  const predictionEnabled = Boolean(
    isAgentSession && !modelChoice.needsSandboxModel && !assistant && userId && !identityIsError
    && conversationConfirmed && !conversationQueryIsError && !historyViewingPast && !historyEventsIncomplete
    && cloudEnvironmentReady && preparationVerifiedReady && !threadStatus.readOnly && !retiredTargetReason
    && !employeeBlocked && !typing && !submittingMessage && !pendingPrompt && !cleanContextPending
    && !recoverMainHistoryPending && !predictionCatalogOpen && !selectedMention && !platformResources.contextDraft
    && !messageReference && !fileReferences.length && !skillReferences.length && !mcpSelection?.artifacts.length
    && !composerFiles.busy && !composerFiles.hasContext,
  );
  const baseCanSendPrompt = !historyBlocksSend && cloudChatAccessible && (!isAgentSession || Boolean(conversationId || projectId) || quickRepositoriesValid)
    && !composerFiles.busy && !waitingUploadSend && !recoverMainHistoryPending && !threadStatus.readOnly
    && (!isAgentSession || !conversationId || !cloudEnvironmentReady || preparationVerifiedReady)
    && !employeeBlocked && !retiredTargetReason && !cleanContextPending && !submitEditedHistoryPending;
  const modelOrRuntimeBlocked = executionEnvironment.kind !== "machine" && isAgentSession && !mainInputBusy
    && (!selectedMention || isPlatformAssistantMention(selectedMention))
    && (modelChoice.unavailable || runtimeUnavailable || modelChoice.catalog.isError || modelChoice.catalog.isPending || modelChoice.runtimeCatalog.isError || modelChoice.runtimeCatalog.isPending);
  const stopButtonLabel = cancelTurnPending ? t("chat.workspaceChatPage.stopping") : t("chat.workspaceChatPage.stop");

  const composerActionRefs = useRef({ send, getInput, stop: stopTurn, restoreInlineReferences: restoreCapabilityReferences, retryAgents, selectMention });
  composerActionRefs.current = { send, getInput, stop: stopTurn, restoreInlineReferences: restoreCapabilityReferences, retryAgents, selectMention };

  const handleSendText = useCallback((text: string) => { void composerActionRefs.current.send(text); }, []);
  const handleStopTurn = useCallback(() => { composerActionRefs.current.stop(); }, []);
  const handleSubmitComposer = useCallback(() => {
    composerContainerRef.current?.querySelector<HTMLFormElement>('form[data-slot="conversation-composer"]')?.requestSubmit();
  }, [composerContainerRef]);
  const handleRestoreInlineReferences = useCallback((references: Parameters<NonNullable<typeof restoreCapabilityReferences>>[0]) => {
    composerActionRefs.current.restoreInlineReferences?.(references);
  }, []);
  const handleRemoveInlineReferences = useCallback((keys: string[]) => {
    const removed = new Set(keys);
    setSkillReferences(items => items.filter(item => !removed.has(promptReferenceKey({ kind: "skill", id: item.capabilityId, version: item.releaseVersion }))));
    setMCPSelection((previous: MCPSelection | undefined) => previous && { ...previous, artifacts: previous.artifacts.filter((item) => !removed.has(promptReferenceKey({ kind: "mcp", id: item.id, version: item.version }))) });
  }, [setSkillReferences, setMCPSelection]);
  const handleAddSkill = useCallback((reference: ChatSkillReference) => {
    setReferenceError("");
    setSkillReferences((items) => [...items.filter((item) => item.capabilityId !== reference.capabilityId), reference]);
  }, [setReferenceError, setSkillReferences]);
  const handleRetryAgents = useCallback(() => { composerActionRefs.current.retryAgents(); }, []);
  const handleSelectMention = useCallback((mention: ChatAgentMention) => { composerActionRefs.current.selectMention(mention); }, []);
  const handleRemoveMention = useCallback(() => { setSelectedMention(undefined); }, [setSelectedMention]);

  const rawPredictionTurn = composerPredictionTurn(conversationData);
  const predictionTurn = useMemo(
    () => rawPredictionTurn,
    // eslint-disable-next-line react-hooks/exhaustive-deps -- 仅在身份或修订变更时刷新预测上下文
    [rawPredictionTurn?.id, rawPredictionTurn?.revision, rawPredictionTurn?.status],
  );
  const composerPrediction = useMemo(() => ({ scope: predictionScope, workspaceId, conversationId, turn: predictionTurn, enabled: predictionEnabled }), [predictionScope, workspaceId, conversationId, predictionTurn, predictionEnabled]);
  const composerSendRule = useMemo(() => ({ baseCanSend: baseCanSendPrompt, modelOrRuntimeBlocked, allowSideCommand: !projectMainSelected }), [baseCanSendPrompt, modelOrRuntimeBlocked, projectMainSelected]);
  const stopTurnStatus = activeTurn?.status;
  const shortcutHint = t(!projectMainSelected && (activeTurn || queueState.paused) ? "chat.composer.enterQueue" : "chat.composer.enterSend");
  const composerSendControlsProps = useMemo(() => ({
    running: Boolean(stopTurnStatus) || cancelTurnPending,
    sending: submittingMessage,
    stopping: cancelTurnPending,
    sendLabel: submittingMessage ? t("chat.workspaceChatPage.submittingMessage") : isPromptEntry && !selectedMention ? t("chat.workspaceChatPage.startExecution") : sendButtonLabel,
    sendTitle: assistant ? shortcutHint : undefined,
    stopLabel: stopButtonLabel,
    stopTitle: cancelTurnPending ? t("chat.workspaceChatPage.stoppingCurrentRequest") : t("chat.workspaceChatPage.clickStop", { value1: activeSpeakerName, value2: stopTurnStatus === "queued" ? t("chat.workspaceChatPage.waitingForExecution") : t("chat.workspaceChatPage.executing") }),
    onStop: handleStopTurn,
  }), [stopTurnStatus, cancelTurnPending, submittingMessage, t, isPromptEntry, selectedMention, sendButtonLabel, assistant, shortcutHint, stopButtonLabel, activeSpeakerName, handleStopTurn]);
  const composerInlineReferences = useMemo(() => (
    isAgentSession ? [
      ...skillReferences.map(ref => ({ kind: "skill" as const, id: ref.capabilityId, version: ref.releaseVersion, label: skillOptions.find(skill => skill.id === ref.capabilityId)?.displayName || skillOptions.find(skill => skill.id === ref.capabilityId)?.name || "Skill" })),
      ...(mcpSelection?.artifacts ?? []).map(ref => ({ kind: "mcp" as const, id: ref.id, version: ref.version, label: composerCapabilities.candidates.find(candidate => candidate.reference?.id === ref.id)?.label || "MCP" })),
    ] : undefined
  ), [isAgentSession, skillReferences, skillOptions, mcpSelection?.artifacts, composerCapabilities.candidates]);
  const composerCatalogFooter = useMemo(() => (isAgentSession ? <div className="grid gap-0.5">{composerFiles.attachActions}</div> : undefined), [isAgentSession, composerFiles.attachActions]);
  const promptPlaceholder = isAgentSession ? t("chat.composer.promptPlaceholder") : t("chat.workspaceChatPage.askAboutPlatformCapabilitiesCurrentPageOr");
  const canCleanPrompt = isAgentSession && Boolean(conversationId) && !stopTurnStatus && !cleanContextPending;
  const skillsLoading = publishedSkillsLoading || marketplaceSkillsLoading;
  const skillsFailed = publishedSkillsError || marketplaceSkillsError;
  const employeeLoading = employeeCandidatesLoading || publishedAgentsLoading;
  const employeeFailed = employeeCandidatesError || publishedAgentsError;
  const composerPromptProps = useMemo(() => ({
    catalogSelection: isAgentSession,
    openSkillPicker: isAgentSession ? skillPickerRequest : undefined,
    capabilityCandidates: isAgentSession ? composerCapabilities.candidates : undefined,
    inlineReferences: composerInlineReferences,
    onRestoreInlineReferences: handleRestoreInlineReferences,
    onRemoveInlineReferences: handleRemoveInlineReferences,
    catalogHeader: isAgentSession ? composerCapabilities.header : undefined,
    onCatalogOpenChange: isAgentSession ? onComposerCatalogOpenChange : undefined,
    catalogFooter: composerCatalogFooter,
    onSubmit: handleSubmitComposer,
    skills: isAgentSession ? composerSkillOptions : emptySkills,
    skillsDisabled: mainInputBusy,
    loading: skillsLoading,
    failed: skillsFailed,
    skillReferences: isAgentSession ? skillReferences : emptySkillReferences,
    onAddSkill: handleAddSkill,
    agents: isAgentSession ? mentionAgents : emptyAgents,
    agentsLoading: employeeLoading,
    agentsFailed: employeeFailed,
    onRetryAgents: handleRetryAgents,
    mention: dispatchMentionPending ? undefined : selectedMention,
    onSelectMention: handleSelectMention,
    onRemoveMention: isAgentSession && !assistant && selectedMention?.employeeId && !isPlatformAssistantMention(selectedMention) ? undefined : handleRemoveMention,
    ariaLabel: composerLabel,
    inputRef,
    placeholder: promptPlaceholder,
    canClean: canCleanPrompt,
    disabled: cleanContextPending,
    onUploadFiles: canUploadFilesInComposer && !employeeBlocked ? composerFiles.uploadFiles : undefined,
  }), [
    isAgentSession, skillPickerRequest, composerCapabilities.candidates, composerInlineReferences, handleRestoreInlineReferences,
    handleRemoveInlineReferences, composerCapabilities.header, onComposerCatalogOpenChange, composerCatalogFooter, handleSubmitComposer,
    composerSkillOptions, mainInputBusy, skillsLoading, skillsFailed, skillReferences, handleAddSkill, mentionAgents, employeeLoading,
    employeeFailed, handleRetryAgents, dispatchMentionPending, selectedMention, handleSelectMention, handleRemoveMention, composerLabel,
    inputRef, promptPlaceholder, canCleanPrompt, cleanContextPending, canUploadFilesInComposer, employeeBlocked, composerFiles.uploadFiles,
  ]);
  const showProjectScope = Boolean(isAgentSession && !assistant && !hasThreadChat && !newDiscussion && !conversationId);
  const showQuickRepositories = Boolean(showProjectScope && !projectId && !isCompanionEnvironment);
  const showSessionRepositories = Boolean(isAgentSession && (projectId || conversationId) && composerFiles.repositoryControl && !isCompanionEnvironment);
  const wakingFromSubmission = Boolean(!assistant && isAgentSession && executionEnvironment.kind === "cloud" && !cloudEnvironmentReady && (submittingMessage || composerFiles.wakingForUpload || hasRunningNonDormantTurn));
  const showEnvironmentFooter = Boolean(isAgentSession && !assistant && executionEnvironment.kind === "cloud" && (activeMachine || wakingFromSubmission));
  const pendingApprovals = useMemo(
    () => collectPendingApprovals(props.acpProjectionByTurn, props.attentionTurns, props.resolvedPermissionIds ?? emptyPermissionIds, props.supersededTurnIds),
    [props.acpProjectionByTurn, props.attentionTurns, props.resolvedPermissionIds, props.supersededTurnIds],
  );
  usePendingApprovalSidebarSync({
    workspaceId,
    conversationId,
    isAgentSession,
    activeTurn: Boolean(activeTurn),
    pendingPermissionIds: pendingApprovals.map((item) => item.permission.id),
  });
  const locatePermissionCard = useCallback((_turnId: string, requestId: string) => {
    const escaped = typeof CSS !== "undefined" && typeof CSS.escape === "function" ? CSS.escape(requestId) : requestId;
    const node = document.querySelector(`[data-slot="permission-card"][data-permission-id="${escaped}"]`);
    if (node instanceof HTMLElement) {
      node.scrollIntoView({ block: "center", behavior: "smooth" });
      return;
    }
    const fallback = document.querySelector(`[aria-label="${t("chat.agentAcpTimeline.agentPermissionRequest")}"]`);
    if (fallback instanceof HTMLElement) {
      fallback.scrollIntoView({ block: "center", behavior: "smooth" });
    }
  }, [t]);

  const composer = (
    <WorkspaceChatComposerPanel
      workspaceId={workspaceId} userId={userId} conversationId={conversationId} projectId={projectId}
      searchParams={searchParams} onSetSearchParams={setSearchParams} assistant={assistant} isPageAssistant={isPageAssistant}
      isAgentSession={isAgentSession} isCompanionEnvironment={isCompanionEnvironment} isCenteredEmpty={isCenteredEmpty}
      isProjectMainComposer={isProjectMainComposer} projectMainSelected={projectMainSelected} threadStatus={threadStatus}
      projectsStatus={projectsStatus} employeeStatus={employeeStatus} localPreview={localPreview} onCloseLocalPreview={onCloseLocalPreview}
      composerContainerRef={composerContainerRef} attachmentInputRef={attachmentInputRef} inputRef={inputRef}
      onAttachLocalFile={onAttachLocalFile} showProjectScope={showProjectScope} showQuickRepositories={showQuickRepositories}
      showSessionRepositories={showSessionRepositories} sendMessagePending={sendMessagePending} dispatchMentionPending={dispatchMentionPending}
      quickChatDraft={quickChatDraft} onRepositoryValidityChange={onRepositoryValidityChange} conversationData={conversationData}
      composerFiles={composerFiles}
      draftComposerBaseProps={{
        draftChannel, draftKey: inputDraftKey, externalInput, onInputChange: setInput, assistantScope: assistantRuntimeScope,
        composerDisabled: cleanContextPending || threadStatus.readOnly || employeeBlocked, submittingMessage, onSendText: handleSendText,
        queue: projectMainSelected ? undefined : chatControls, defaultShortcuts: assistant && !isPageAssistant ? undefined : shortcutHint,
        prediction: composerPrediction, sendRule: composerSendRule,
        promptKey: isAgentSession ? `${userId}\0${assistantRuntimeScope}` : undefined,
        promptProps: composerPromptProps, sendControlsProps: composerSendControlsProps,
      }}
      showEnvironmentFooter={showEnvironmentFooter} activeMachine={activeMachine} cloudState={cloudState}
      wakeHistoryPending={wakeHistoryPending} wakingFromSubmission={wakingFromSubmission} onWakeMachine={onWakeMachine}
      draftMetadata={draftMetadata} waitingUploadSend={waitingUploadSend} onCancelPendingUpload={onCancelPendingUpload}
      mainHistoryPaused={mainHistoryPaused} recoverMainHistoryPending={recoverMainHistoryPending}
      queueCommandPending={queueCommandPending} onRecoverMainHistory={onRecoverMainHistory}
      queuePaused={Boolean(queueState.paused)} queueEditingTurnId={queueState.editingTurnId} onResumeQueue={onResumeQueue}
      selectedMention={selectedMention} onRemoveMention={handleRemoveMention} mentionWorkIntent={mentionWorkIntent} onChangeMentionWorkIntent={setMentionWorkIntent}
      mentionRequirement={mentionRequirement} fileReferences={fileReferences} onRevealFileReference={onRevealFileReference}
      onRemoveFileReference={(index: number) => setFileReferences((items) => items.filter((_, itemIndex) => itemIndex !== index))}
      messageReference={messageReference} referenceAuthorLabel={referenceAuthorLabel}
      messageReferenceAnchor={messageReferenceAnchor} onLocateMessageReference={locateMessageReference}
      onClearMessageReference={clearMessageReference} referenceError={referenceError}
      onOpenSkillPicker={() => setSkillPickerRequest((value) => value + 1)} actionMode={actionMode}
      actionModeScope={actionModeScope} onActionModeChange={(scope: string, value: AgentActionMode) => { actionModeInitializedScopeRef.current = scope; setActionMode(value); }}
      actionModeInitializedScope={actionModeInitializedScopeRef.current} typing={typing} mainInputBusy={mainInputBusy}
      displayedWorkMode={displayedWorkMode} planningModeSupported={planningModeSupported} onChooseWorkMode={onChooseWorkMode}
      executionEnvironment={executionEnvironment} modelChoice={modelChoice} latestConversationTurn={latestConversationTurn}
      nativeThinking={nativeThinking} respondToQuestionPending={respondToQuestionPending} requestedModelGatewayId={requestedModel?.gatewayId}
      runtimeUnavailable={runtimeUnavailable} runtimeId={runtimeId ?? ""} runtimeFrozen={runtimeFrozen}
      preparedTeamActive={preparedTeamActive} onSetNewRuntimeId={onSetNewRuntimeId} hasAnyUserMessage={hasAnyUserMessage}
      pendingPromptActive={Boolean(pendingPrompt)} retiredTargetReason={retiredTargetReason}
      preparationReadyForDisplay={preparationReadyForDisplay} preparationIsFetching={preparationIsFetching}
      platformResources={platformResources}
      pendingApprovals={pendingApprovals}
      pendingPermissionId={props.pendingPermissionId}
      onPermission={props.onPermission}
      onLocatePermission={locatePermissionCard}
    />
  );

  return { sendButtonLabel, composer, composerActionRefs };
}

/** 活跃会话的待审批权限变化时立即同步侧栏会话列表缓存并刷新服务端状态。 */
export function usePendingApprovalSidebarSync({
  workspaceId,
  conversationId,
  isAgentSession,
  activeTurn,
  pendingPermissionIds,
}: {
  workspaceId: string;
  conversationId: string;
  isAgentSession: boolean;
  activeTurn: boolean;
  pendingPermissionIds: readonly string[];
}) {
  const queryClient = useConsoleStateQueryClient();
  const pendingApprovalKey = pendingPermissionIds.join(",");
  const hasPendingApproval = pendingPermissionIds.length > 0;
  const lastSyncedRef = useRef<{ conversationId: string; key: string } | null>(null);
  useEffect(() => {
    if (!isAgentSession || !conversationId) {
      lastSyncedRef.current = null;
      return;
    }
    const previous = lastSyncedRef.current;
    if (previous?.conversationId === conversationId && previous.key === pendingApprovalKey) return;
    const shouldSync = pendingApprovalKey !== "" || (previous?.conversationId === conversationId && previous.key !== "");
    lastSyncedRef.current = { conversationId, key: pendingApprovalKey };
    if (!shouldSync) return;
    queryClient.setQueriesData<ChatConversation[]>(
      { queryKey: ["chat-conversations", workspaceId] },
      (items) => {
        if (!Array.isArray(items)) return items;
        let changed = false;
        const next = items.map((item) => {
          if (item.id !== conversationId) return item;
          const executionState = hasPendingApproval
            ? "awaiting_approval"
            : item.executionState === "awaiting_approval"
              ? (activeTurn ? "running" : "")
              : item.executionState;
          if (executionState === item.executionState) return item;
          changed = true;
          return { ...item, executionState };
        });
        return changed ? next : items;
      },
    );
    void queryClient.invalidateQueries({ queryKey: ["chat-conversations", workspaceId] });
  }, [activeTurn, conversationId, hasPendingApproval, isAgentSession, pendingApprovalKey, queryClient, workspaceId]);
}

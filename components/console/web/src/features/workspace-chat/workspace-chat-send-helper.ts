import type { MutableRefObject, RefObject } from "react";
import type { ChatProject } from "../../api/chat-projects";
import { chatModelKey, isSandboxSubscriptionGateway, type useChatModelChoice } from "../../components/chat-model-picker";
import type { ChatAgentMention, ChatSkillReference } from "../../components/chat-prompt-input";
import type { ComposerSelection } from "../../lib/composer-types";
import type { useNativeThinking } from "../../components/native-model-picker";
import type { useComposerFiles } from "../../components/composer-files";
import { quickChatRepositoryBindings } from "../../components/quick-chat-repositories";
import { promptWithReferences, type FileReference } from "../../components/session-editor-state";
import type { SidecarChatSource } from "../../components/sidecar-chat";
import { useI18n } from "../../components/use-i18n";
import type { usePlatformResourceDrafts } from "../../components/use-platform-resource-drafts";
import type { useQuickChatDraft } from "../../components/use-quick-chat-draft";
import { withAssistantMessageContext, visibleAssistantMessage } from "../../lib/assistant-message-context";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import { formatTranslatedError, LocalizedError } from "../../lib/i18n-errors";
import type { ChatFeedback } from "../../lib/i18n/chat-feedback";
import { createOutboxMutation } from "../../lib/local-chat-store/outbox-projection";
import type { StoredOutboxMutation } from "../../lib/local-chat-store/protocol";
import { messageByteLength, messageByteLimit } from "../../lib/message-budget";
import { isPlatformAssistantMention, platformAssistantMention } from "../../lib/platform-assistant-employee";
import { platformResourceContext } from "../../lib/platform-resource-context";
import { promptSelections } from "../../lib/prompt-capability-reference";
import type {
  AgentActionMode,
  AgentWorkMode,
  ChatConversationDetail,
  ChatConversationMessage,
  ChatConversationType,
  ChatMessageReference,
  ModelRef,
} from "../../lib/types";
import type { RoleWorkIntent } from "../../components/role-work-intent";
import { newChatIdempotencyKey, type EmbeddedAssistant } from "./workspace-chat-helpers";
import type { ChatTeamSelection } from "../../components/chat-team-picker";

export async function attachLocalUTF8File({
  file, conversationScopeRef, workspaceId, conversationId, attachReference, setReferenceError,
}: {
  file?: File; conversationScopeRef: MutableRefObject<string>; workspaceId: string; conversationId: string; attachReference: (ref: FileReference) => void; setReferenceError: (error: ChatFeedback) => void;
}) {
  if (!file) return;
  const scope = conversationScopeRef.current;
  try {
    if (file.size > 24 << 10) throw new LocalizedError("chat.workspaceChatPage.theMaximumAttachmentSizeIs24KB");
    const bytes = await new Promise<ArrayBuffer>((resolve, reject) => {
      const reader = new FileReader();
      reader.onerror = () => reject(new LocalizedError("chat.workspaceChatPage.unableToReadAttachmentPleaseTryAgain"));
      reader.onload = () => resolve(reader.result as ArrayBuffer);
      reader.readAsArrayBuffer(file);
    });
    const content = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
    if (content.includes("\0")) throw new LocalizedError("chat.workspaceChatPage.pleaseAddAUTF8TextFile");
    if (scope !== conversationScopeRef.current) return;
    attachReference({ workspaceId, conversationId, scope: "inputs", path: file.name, content, unsaved: true, local: true });
  } catch (error) {
    if (scope === conversationScopeRef.current) {
      setReferenceError({ render: (currentT) => error instanceof TypeError ? currentT("chat.workspaceChatPage.pleaseAddAUTF8TextFile_57f090") : formatTranslatedError(currentT, error, "chat.workspaceChatPage.failedToReadAttachment") });
    }
  }
}

export type WorkspaceChatSendParams = {
  rawValue: string;
  historyBlocksSend: boolean;
  employeeBlocked: boolean;
  cloudChatAccessible: boolean;
  isAgentSession: boolean;
  composerFiles: ReturnType<typeof useComposerFiles>;
  conversationId?: string;
  projectId?: string;
  project?: ChatProject;
  quickRepositoriesValid: boolean;
  isCompanionEnvironment: boolean;
  quickChatDraft: ReturnType<typeof useQuickChatDraft>;
  cloudEnvironmentReady: boolean;
  preparationVerifiedReady: boolean;
  setReferenceError: (error: ChatFeedback) => void;
  messageReference?: ChatMessageReference;
  messageDraftScope: string;
  clearSubmittedMessageDraft: (scope: string, ref?: ChatMessageReference) => void;
  messageReferenceAnchor: (ref: ChatMessageReference) => unknown;
  selectedMention?: ChatAgentMention;
  platformResources: ReturnType<typeof usePlatformResourceDrafts>;
  t: ReturnType<typeof useI18n>["t"];
  skillReferences: ChatSkillReference[];
  mcpSelection?: ComposerSelection["mcpSelection"];
  assistant?: EmbeddedAssistant;
  projectMainSelected: boolean;
  displayMessages: ChatConversationMessage[];
  activeSidecar?: SidecarChatSource;
  setSidecarSource: (source: SidecarChatSource) => void;
  conversationType: ChatConversationType;
  runtimeId: string;
  setInput: (text: string) => void;
  paneRef: RefObject<HTMLDivElement | null>;
  fileReferences: FileReference[];
  workspaceId: string;
  teamInstruction: string;
  teamSelection?: ChatTeamSelection;
  sendMessagePending: boolean;
  dispatchMentionPending: boolean;
  cleanContextPending: boolean;
  submitEditedHistoryPending: boolean;
  activeTurn?: { id: string; status: string };
  setPendingUploadSend: (val: { scope: string } | undefined) => void;
  conversationScopeRef: MutableRefObject<string>;
  cleanRetryKeyRef: MutableRefObject<string>;
  cleanContextMutate: (key: string, opts: { onError: () => void }) => void;
  workMode: AgentWorkMode;
  mainInputBusy: boolean;
  modelChoice: ReturnType<typeof useChatModelChoice>;
  runtimeUnavailable: boolean;
  mentionWorkIntent: RoleWorkIntent;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  mentionRetryRef: MutableRefObject<any>;
  mentionRequirement?: number;
  mentionWorkError: boolean;
  mentionWorkFetching: boolean;
  actionMode: AgentActionMode;
  setPendingQueued: (val: boolean) => void;
  setPendingPrompt: (text: string) => void;
  setFileReferences: (refs: FileReference[]) => void;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  dispatchMentionMutate: (req: any) => void;
  setSelectedMention: (mention?: ChatAgentMention) => void;
  requestedModel?: ModelRef;
  nativeThinking: ReturnType<typeof useNativeThinking>;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  retryRequestRef: MutableRefObject<any>;
  localSyncEnabled: boolean;
  userId?: string;
  enqueueOutbox: (item: StoredOutboxMutation) => Promise<void>;
  executionEnvironmentScope: string;
  executionEnvironment: ExecutionEnvironment;
  selectedEmployeeId?: string;
  newDiscussion: boolean;
  conversationData?: ChatConversationDetail;
  setSkillReferences: (refs: ChatSkillReference[]) => void;
  setMCPSelection: (sel: ComposerSelection["mcpSelection"] | undefined) => void;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  sendMessageMutate: (req: any) => void;
  draftInputKey: string;
};

export function executeWorkspaceChatSend(params: WorkspaceChatSendParams): boolean | undefined {
  const {
    rawValue,
    historyBlocksSend,
    employeeBlocked,
    cloudChatAccessible,
    isAgentSession,
    composerFiles,
    conversationId = "",
    projectId = "",
    project,
    quickRepositoriesValid,
    isCompanionEnvironment,
    quickChatDraft,
    cloudEnvironmentReady,
    preparationVerifiedReady,
    setReferenceError,
    messageReference,
    messageDraftScope,
    clearSubmittedMessageDraft,
    messageReferenceAnchor,
    selectedMention,
    platformResources,
    t,
    skillReferences,
    mcpSelection,
    assistant,
    projectMainSelected,
    displayMessages,
    activeSidecar,
    setSidecarSource,
    conversationType,
    runtimeId,
    setInput,
    paneRef,
    fileReferences,
    workspaceId,
    teamInstruction,
    teamSelection,
    sendMessagePending,
    dispatchMentionPending,
    cleanContextPending,
    submitEditedHistoryPending,
    activeTurn,
    setPendingUploadSend,
    conversationScopeRef,
    cleanRetryKeyRef,
    cleanContextMutate,
    workMode,
    mainInputBusy,
    modelChoice,
    runtimeUnavailable,
    mentionWorkIntent,
    mentionRetryRef,
    mentionRequirement,
    mentionWorkError,
    mentionWorkFetching,
    actionMode,
    setPendingQueued,
    setPendingPrompt,
    setFileReferences,
    dispatchMentionMutate,
    setSelectedMention,
    requestedModel,
    nativeThinking,
    retryRequestRef,
    localSyncEnabled,
    userId,
    enqueueOutbox,
    executionEnvironmentScope,
    executionEnvironment,
    selectedEmployeeId,
    newDiscussion,
    conversationData,
    setSkillReferences,
    setMCPSelection,
    sendMessageMutate,
    draftInputKey,
  } = params;

  if (historyBlocksSend) return false;
  if (employeeBlocked || !cloudChatAccessible || (isAgentSession && (composerFiles.busy || (!conversationId && !projectId && !quickRepositoriesValid)))) return;
  const requestedRepositories = isAgentSession && !conversationId && !projectId && !isCompanionEnvironment ? quickChatRepositoryBindings(quickChatDraft.repositories) : undefined;
  const requestedLocalDirectories = isAgentSession && !conversationId && !projectId && !isCompanionEnvironment ? quickChatDraft.localDirectories : undefined;
  if (isAgentSession && conversationId && cloudEnvironmentReady && !preparationVerifiedReady) {
    setReferenceError({ render: (currentT) => currentT("chat.preparation.waiting") });
    return false;
  }
  const rawText = rawValue.trim();
  const recipient = selectedMention ?? (platformResources.contextDraft ? platformAssistantMention(t) : undefined);
  if (messageReference && !messageReferenceAnchor(messageReference)) {
    setReferenceError({ render: (currentT) => currentT("chat.reference.sendUnavailable") });
    return false;
  }
  if (messageReference && recipient) {
    setReferenceError({ render: (currentT) => currentT("chat.reference.namedDispatchUnsupported") });
    return false;
  }
  const inlineSelection = promptSelections(rawText, skillReferences, mcpSelection);
  const resourceContext = !assistant && isPlatformAssistantMention(recipient) ? platformResourceContext(platformResources.contextDraft, t) : undefined;
  const messageContext = assistant?.context ?? resourceContext;
  const requestedSkills = inlineSelection.skills;
  const requestedMCP = inlineSelection.mcp;
  const sideCommand = isAgentSession && !projectMainSelected ? /^\/side(?:\s+([\s\S]*))?$/.exec(rawText) : null;
  if (sideCommand) {
    if (!conversationId) {
      setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.sendAMessageInTheMainConversation") });
      return false;
    }
    const source = [...displayMessages].reverse().find((message) => (message.role === "user" || message.role === "assistant") && message.text.trim());
    if (!source) {
      setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.thereAreNoMessagesToQuoteFrom") });
      return false;
    }
    if (activeSidecar) {
      if (sideCommand[1]?.trim()) setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.theSideChatIsOpenPleaseContinue") });
      else {
        setInput("");
        setReferenceError("");
      }
      requestAnimationFrame(() => paneRef.current?.querySelector<HTMLTextAreaElement>("[data-sidecar-chat-input]")?.focus());
      return false;
    }
    setSidecarSource({
      workspaceId,
      conversationId,
      messageId: source.id,
      text: visibleAssistantMessage(source.text),
      conversationType,
      runtimeId,
      initialText: sideCommand[1]?.trim() ?? "",
      nonce: newChatIdempotencyKey(),
    });
    setInput("");
    setReferenceError("");
    return false;
  }
  const references = fileReferences.filter((ref) => isAgentSession && ref.workspaceId === workspaceId && ref.conversationId === conversationId);
  let prompt = promptWithReferences(rawText + teamInstruction, references);
  const uploadedPaths = isAgentSession && rawText !== "/clean" ? [...composerFiles.uploadedPaths] : [];
  if (isAgentSession && rawText !== "/clean") {
    try {
      prompt = composerFiles.prompt(prompt);
    } catch (error) {
      setReferenceError({ render: (currentT) => formatTranslatedError(currentT, error, "chat.workspaceChatPage.unableToReadTaskRepository") });
      return false;
    }
  }
  if (assistant || messageContext) prompt = withAssistantMessageContext(prompt, messageContext);
  if (sendMessagePending || dispatchMentionPending || cleanContextPending || submitEditedHistoryPending) return;
  if (!rawText) return false;
  if (isAgentSession && rawText !== "/clean") {
    if (composerFiles.blockedUploadCount > 0) {
      setReferenceError({ render: (currentT) => currentT("chat.composerFiles.resolveUploadIssuesBeforeSend") });
      return false;
    }
    if (composerFiles.pendingUploadCount > 0) {
      setPendingUploadSend({ scope: conversationScopeRef.current });
      setReferenceError("");
      return true;
    }
  }

  if (isAgentSession && rawText === "/clean") {
    if (!conversationId || activeTurn) {
      setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.thereAreRunningOrQueuedRequestsAnd") });
      return false;
    }
    cleanRetryKeyRef.current ||= `chat-clean:${conversationId}:${Date.now()}`;
    cleanContextMutate(cleanRetryKeyRef.current, {
      onError: () => setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.cleaningContextFailedDraftRetained") }),
    });
    return false;
  }
  if (isAgentSession && recipient && !isPlatformAssistantMention(recipient) && workMode === "plan") {
    setReferenceError({ render: (currentT) => currentT("chat.reference.namedDispatchPlanUnsupported") });
    return false;
  }
  if (isAgentSession && recipient && !isPlatformAssistantMention(recipient) && requestedSkills.length > 0) {
    setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.theRollCallTaskUsesTheConfigured") });
    return false;
  }
  if (isAgentSession && !mainInputBusy && (!recipient || isPlatformAssistantMention(recipient)) && (modelChoice.unavailable || runtimeUnavailable || modelChoice.catalog.isPending || modelChoice.catalog.isError || modelChoice.runtimeCatalog.isPending || modelChoice.runtimeCatalog.isError)) {
    setReferenceError({ render: (currentT) => currentT(modelChoice.needsSandboxModel ? "connectors.skybot.selectSandboxModel" : "chat.workspaceChatPage.pleaseSelectACurrentlyAvailableSessionModel") });
    return false;
  }
  const authoring = Boolean(assistant?.context?.authoring);
  const maximumPromptBytes = recipient && !isPlatformAssistantMention(recipient) ? 16_000 : messageByteLimit(authoring);
  if (messageByteLength(prompt) > maximumPromptBytes) {
    setReferenceError({
      render: (currentT) =>
        resourceContext
          ? currentT("chat.resource.contextTooLarge")
          : recipient && !isPlatformAssistantMention(recipient)
            ? currentT("chat.workspaceChatPage.theTotalRollCallTaskAndCitation")
            : authoring
              ? currentT("chat.workspaceChatPage.theAuthoringDraftAndContextExceed4Mib")
              : currentT("chat.workspaceChatPage.theQuestionAndCitationCombinedExceed32"),
    });
    return false;
  }
  setReferenceError("");
  if (isAgentSession && recipient && !isPlatformAssistantMention(recipient)) {
    const workIntent = recipient.employeeId || mentionWorkIntent === "discussion" ? undefined : mentionWorkIntent;
    const retry =
      mentionRetryRef.current?.instruction === prompt &&
      mentionRetryRef.current.mention.employeeId === recipient.employeeId &&
      mentionRetryRef.current.mention.agentAssetId === recipient.agentAssetId &&
      mentionRetryRef.current.mention.releaseVersion === recipient.releaseVersion &&
      mentionRetryRef.current.mention.sessionId === recipient.sessionId &&
      mentionRetryRef.current.actionMode === actionMode &&
      mentionRetryRef.current.workIntent === workIntent &&
      JSON.stringify(mentionRetryRef.current.repositories) === JSON.stringify(requestedRepositories) &&
      JSON.stringify(mentionRetryRef.current.localDirectories) === JSON.stringify(requestedLocalDirectories)
        ? mentionRetryRef.current
        : undefined;
    if (!retry && workIntent && (!mentionRequirement || mentionWorkError || mentionWorkFetching)) {
      setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.theCurrentWorkingVersionHasNotBeen") });
      return false;
    }
    const expectedRequirementRevision = workIntent === "change" ? mentionRequirement : undefined;
    setInput("");
    setPendingQueued(false);
    setPendingPrompt(rawText);
    setFileReferences([]);
    if (uploadedPaths.length) composerFiles.clearPaths(uploadedPaths);
    dispatchMentionMutate(
      retry ?? {
        instruction: prompt,
        rawText,
        uploadedPaths,
        mention: recipient,
        idempotencyKey: newChatIdempotencyKey(),
        scope: conversationScopeRef.current,
        actionMode,
        workIntent,
        expectedRequirementRevision,
        repositories: requestedRepositories,
        localDirectories: requestedLocalDirectories,
      },
    );
    return true;
  }
  setInput("");
  if (isPlatformAssistantMention(recipient)) setSelectedMention(undefined);
  setPendingQueued(!projectMainSelected && Boolean(activeTurn));
  setPendingPrompt(rawText);
  setFileReferences([]);
  if (uploadedPaths.length) composerFiles.clearPaths(uploadedPaths);
  const requestedWorkMode = isAgentSession && !mainInputBusy && workMode === "plan" ? workMode : undefined;
  const inputModel = mainInputBusy ? undefined : requestedModel;
  const inputThinking = isAgentSession && !mainInputBusy ? nativeThinking.selected : undefined;
  const retry =
    !retryRequestRef.current?.retryTurnId &&
    isPlatformAssistantMention(retryRequestRef.current?.mention) === isPlatformAssistantMention(recipient) &&
    JSON.stringify(retryRequestRef.current?.repositories) === JSON.stringify(requestedRepositories) &&
    JSON.stringify(retryRequestRef.current?.localDirectories) === JSON.stringify(requestedLocalDirectories) &&
    retryRequestRef.current?.messageReference?.messageId === messageReference?.messageId &&
    JSON.stringify(retryRequestRef.current?.assistantContext) === JSON.stringify(messageContext) &&
    retryRequestRef.current?.text === prompt &&
    JSON.stringify(retryRequestRef.current.thinking) === JSON.stringify(inputThinking) &&
    JSON.stringify(retryRequestRef.current.mcpSelection) === JSON.stringify(requestedMCP) &&
    retryRequestRef.current.actionMode === actionMode &&
    retryRequestRef.current.workMode === requestedWorkMode &&
    chatModelKey(retryRequestRef.current.modelRef) === chatModelKey(inputModel) &&
    JSON.stringify(retryRequestRef.current.skills ?? []) === JSON.stringify(requestedSkills) &&
    JSON.stringify(retryRequestRef.current.team) === JSON.stringify(teamSelection)
      ? retryRequestRef.current
      : undefined;
  const requiresLivePreparation = Boolean(
    isAgentSession &&
      ((!conversationId && (Boolean(project && !newDiscussion) || Boolean(requestedRepositories?.length) || Boolean(requestedLocalDirectories?.length))) ||
        Boolean(teamSelection?.members.length) ||
        isSandboxSubscriptionGateway(inputModel?.gatewayId)),
  );
  if (localSyncEnabled && !cloudEnvironmentReady && !requiresLivePreparation && !retry?.retryTurnId && userId) {
    clearSubmittedMessageDraft(messageDraftScope, messageReference);
    setPendingPrompt("");
    void enqueueOutbox(
      createOutboxMutation({
        userId,
        workspaceId,
        environmentKey: executionEnvironmentScope,
        conversationId,
        projectId: projectId || undefined,
        kind: projectMainSelected ? "main_input" : "turn",
        displayText: prompt,
        request: {
          workspaceId,
          conversationId: conversationId || undefined,
          text: prompt,
          idempotencyKey: newChatIdempotencyKey(),
          actionMode,
          conversationType,
          skillReferences: requestedSkills.length ? requestedSkills : undefined,
          modelRef: inputModel,
          runtimeId,
          workMode: requestedWorkMode,
          projectId: projectId || undefined,
          environment: executionEnvironment,
          employeeId: recipient && isPlatformAssistantMention(recipient) ? recipient.employeeId : selectedEmployeeId,
          thinking: inputThinking,
          mcpSelection: requestedMCP,
          projectRole: projectMainSelected ? "main" : newDiscussion || conversationData?.conversation.projectRole === "discussion" ? "discussion" : undefined,
          referencedMessageId: messageReference?.messageId,
        },
      }),
    );
    setSkillReferences([]);
    setMCPSelection(undefined);
    return true;
  }
  sendMessageMutate({
    ...(retry ?? {
      text: prompt,
      mention: isPlatformAssistantMention(recipient) ? recipient : undefined,
      modelRef: inputModel,
      repositories: requestedRepositories,
      localDirectories: requestedLocalDirectories,
      thinking: inputThinking,
      mcpSelection: isAgentSession ? requestedMCP : undefined,
      rawText,
      fileReferences: references,
      uploadedPaths,
      skills: isAgentSession ? requestedSkills : undefined,
      team: isAgentSession ? teamSelection : undefined,
      scope: conversationScopeRef.current,
      assistantContext: messageContext,
      idempotencyKey: newChatIdempotencyKey(),
      actionMode,
      workMode: requestedWorkMode,
    }),
    messageReference,
    messageReferenceScope: messageDraftScope,
    draftKey: draftInputKey,
  });
  setSkillReferences([]);
  setMCPSelection(undefined);
  return true;
}

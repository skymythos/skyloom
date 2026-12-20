import { useCallback, useRef, useState, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import {
  useConsoleStateMutation as useMutation,
  useConsoleStateQueryClient as useQueryClient,
} from "../../components/console-state-provider";
import { parseChatFileMessage } from "../../components/chat-file-message";
import type { ChatQuestionResponse } from "../../components/chat-native-interactions";
import { chatModelKey } from "../../components/chat-model-picker";
import type { ChatAgentMention, ChatPromptInputHandle, ChatSkillReference } from "../../components/chat-prompt-input";
import type { FileReference } from "../../components/session-editor-state";
import type { useComposerFiles } from "../../components/composer-files";
import type { useI18n } from "../../components/use-i18n";
import { visibleAssistantMessage, readAssistantMessageContext, withAssistantMessageContext } from "../../lib/assistant-message-context";
import { mergeChatSnapshot } from "../../lib/chat-event-projection";
import { chatQueryKey, type ExecutionEnvironment } from "../../lib/execution-environment";
import { cleanChatContext, resolveChatSessionPermission, sendChatMessage, startDevelopmentEnvironment } from "../../lib/http-api";
import type { ChatFeedback } from "../../lib/i18n/chat-feedback";
import { isPersonalProviderGateway } from "../../lib/personal-provider-model";
import type {
  AgentActionMode,
  AgentWorkMode,
  ChatConversationDetail,
  ChatConversationMessage,
  ChatConversationTurn,
  ChatConversationType,
  ChatMessageReference,
  DevelopmentEnvironment,
  ModelRef,
} from "../../lib/types";
import { newChatIdempotencyKey, questionResponseText, type EmbeddedAssistant } from "./workspace-chat-helpers";
import { buildMissingMemberFeedback, extractRestoreFailedMessageData } from "./workspace-chat-recovery";

const emptyPermissionIdSet = new Set<string>();

export type UseWorkspaceChatRecoveryActionsOptions = {
  t: ReturnType<typeof useI18n>["t"];
  workspaceId: string;
  conversationId: string;
  executionEnvironmentScope: string;
  executionEnvironment: ExecutionEnvironment;
  mutationEnvironment?: ExecutionEnvironment;
  projectId: string;
  conversationType: ChatConversationType;
  runtimeId?: string;
  isAgentSession: boolean;
  assistant?: EmbeddedAssistant;
  actionMode: AgentActionMode;
  requestedModel?: ModelRef;
  modelChoiceUnavailable: boolean;
  modelChoiceCatalogError: boolean;
  currentTurn?: ChatConversationTurn;
  recoverableMessage?: ChatConversationMessage;
  sendMessagePending: boolean;
  dispatchMentionPending: boolean;
  hasDraft: boolean;
  conversationScopeRef: MutableRefObject<string>;
  questionResponseRetryRef: MutableRefObject<{ signature: string; idempotencyKey: string } | null>;
  cleanRetryKeyRef: MutableRefObject<string>;
  retryRequestRef: MutableRefObject<{
    text: string;
    retryTurnId?: string;
    idempotencyKey: string;
    actionMode: AgentActionMode;
    workMode?: AgentWorkMode;
    modelRef?: ModelRef;
    skills?: Array<{ capabilityId: string; releaseVersion: string }>;
  } | null>;
  inputRef: MutableRefObject<ChatPromptInputHandle | null>;
  assertThreadWritable: () => void;
  verifyThreadConversation: (detail: ChatConversationDetail) => ChatConversationDetail;
  memberMentionForMessage: (message: ChatConversationMessage) => ChatAgentMention | undefined;
  setInput: Dispatch<SetStateAction<string>>;
  setMessageReference: (ref?: ChatMessageReference) => void;
  restoreFileContext: ReturnType<typeof useComposerFiles>["restoreContext"];
  setFileReferences: Dispatch<SetStateAction<FileReference[]>>;
  setSkillReferences: Dispatch<SetStateAction<ChatSkillReference[]>>;
  setSelectedMention: (mention?: ChatAgentMention) => void;
  setPendingQueued: Dispatch<SetStateAction<boolean>>;
  setPendingPrompt: Dispatch<SetStateAction<string>>;
  setReferenceError: Dispatch<SetStateAction<ChatFeedback>>;
  sendMessageMutate: (input: any) => void;
  dispatchMentionMutate: (input: any) => void;
};

/**
 * Consolidates question response retries, permission resolution, context cleaning,
 * cold sandbox waking, and failed message restore/retry actions.
 */
export function useWorkspaceChatRecoveryActions(opts: UseWorkspaceChatRecoveryActionsOptions) {
  const {
    t,
    workspaceId,
    conversationId,
    executionEnvironmentScope,
    executionEnvironment,
    mutationEnvironment,
    projectId,
    conversationType,
    runtimeId,
    isAgentSession,
    assistant,
    actionMode,
    requestedModel,
    modelChoiceUnavailable,
    modelChoiceCatalogError,
    currentTurn,
    recoverableMessage,
    sendMessagePending,
    dispatchMentionPending,
    hasDraft,
    conversationScopeRef,
    questionResponseRetryRef,
    cleanRetryKeyRef,
    retryRequestRef,
    inputRef,
    assertThreadWritable,
    verifyThreadConversation,
    memberMentionForMessage,
    setInput,
    setMessageReference,
    restoreFileContext,
    setFileReferences,
    setSkillReferences,
    setSelectedMention,
    setPendingQueued,
    setPendingPrompt,
    setReferenceError,
    sendMessageMutate,
    dispatchMentionMutate,
  } = opts;

  const queryClient = useQueryClient();

  const respondToQuestion = useMutation({
    mutationFn: ({ response, idempotencyKey, modelRef }: { response: ChatQuestionResponse; idempotencyKey: string; modelRef?: ModelRef }) => {
      const baseText = questionResponseText(response, t);
      const replyText = assistant?.context ? withAssistantMessageContext(baseText, assistant.context) : baseText;
      return sendChatMessage(
        workspaceId,
        replyText,
        conversationId || undefined,
        idempotencyKey,
        undefined,
        actionMode,
        conversationType,
        undefined,
        response,
        modelRef,
        undefined,
        runtimeId,
        undefined,
        undefined,
        projectId || undefined,
        executionEnvironment,
      );
    },
    onSuccess: (detail) => {
      verifyThreadConversation(detail);
      questionResponseRetryRef.current = null;
      window.requestAnimationFrame(() => inputRef.current?.focus());
      queryClient.setQueryData<ChatConversationDetail>(
        chatQueryKey(workspaceId, detail.conversation.id, executionEnvironmentScope),
        (current) => mergeChatSnapshot(current, detail),
      );
      void queryClient.invalidateQueries({ queryKey: ["chat-conversations", workspaceId] });
    },
  });

  const respondToQuestionMutate = respondToQuestion.mutate;
  const handleQuestionResponse = useCallback(
    (response: ChatQuestionResponse) => {
      const signature = JSON.stringify({ response, modelRef: requestedModel });
      const retry = questionResponseRetryRef.current;
      const idempotencyKey = retry?.signature === signature ? retry.idempotencyKey : newChatIdempotencyKey();
      questionResponseRetryRef.current = { signature, idempotencyKey };
      respondToQuestionMutate({ response, idempotencyKey, modelRef: requestedModel });
    },
    [requestedModel, respondToQuestionMutate, questionResponseRetryRef],
  );

  const [permissionUiState, setPermissionUiState] = useState<{ scope: string; resolvedIds: ReadonlySet<string>; error?: { requestId: string; message: string } }>(
    () => ({ scope: "", resolvedIds: emptyPermissionIdSet }),
  );
  const resolvedPermissionIds = permissionUiState.scope === conversationScopeRef.current ? permissionUiState.resolvedIds : emptyPermissionIdSet;
  const scopedPermissionError = permissionUiState.scope === conversationScopeRef.current ? permissionUiState.error : undefined;

  const resolvePermission = useMutation({
    mutationFn: (input: { turnId: string; requestId: string; optionId: string; requestScope: string }) => {
      assertThreadWritable();
      return resolveChatSessionPermission({ workspaceId, conversationId, turnId: input.turnId, requestId: input.requestId, optionId: input.optionId });
    },
    onMutate: (input) => {
      setPermissionUiState((current) => {
        if (current.scope !== input.requestScope) return { scope: input.requestScope, resolvedIds: emptyPermissionIdSet };
        if (!current.error || current.error.requestId !== input.requestId) return current;
        return { ...current, error: undefined };
      });
    },
    onSuccess: (_data, input) => {
      setPermissionUiState((current) => {
        const baseResolved = current.scope === input.requestScope ? current.resolvedIds : emptyPermissionIdSet;
        const nextResolved = new Set(baseResolved);
        nextResolved.add(input.requestId);
        return {
          scope: input.requestScope,
          resolvedIds: nextResolved,
          error: current.scope === input.requestScope && current.error?.requestId !== input.requestId ? current.error : undefined,
        };
      });
      void queryClient.invalidateQueries({ queryKey: chatQueryKey(workspaceId, conversationId, executionEnvironmentScope) });
      void queryClient.invalidateQueries({ queryKey: ["chat-conversations", workspaceId] });
    },
    onError: (_error, input) => {
      setPermissionUiState((current) => ({
        scope: input.requestScope,
        resolvedIds: current.scope === input.requestScope ? current.resolvedIds : emptyPermissionIdSet,
        error: { requestId: input.requestId, message: t("chat.workspaceChatPage.failedToSubmitPermissionSelectionPleaseTry") },
      }));
    },
  });

  const pendingPermissionId =
    resolvePermission.isPending && resolvePermission.variables?.requestScope === conversationScopeRef.current
      ? resolvePermission.variables.requestId
      : undefined;
  const resolvePermissionMutateRef = useRef(resolvePermission.mutate);
  resolvePermissionMutateRef.current = resolvePermission.mutate;
  const handlePermission = useCallback(
    (permission: { turnId: string; requestId: string; optionId: string }) => {
      resolvePermissionMutateRef.current({ ...permission, requestScope: conversationScopeRef.current });
    },
    [conversationScopeRef],
  );

  const cleanContext = useMutation({
    mutationFn: (idempotencyKey: string) => {
      assertThreadWritable();
      return mutationEnvironment ? cleanChatContext(workspaceId, conversationId, idempotencyKey, mutationEnvironment) : cleanChatContext(workspaceId, conversationId, idempotencyKey);
    },
    onSuccess: (detail) => {
      verifyThreadConversation(detail);
      cleanRetryKeyRef.current = "";
      queryClient.setQueryData<ChatConversationDetail>(
        chatQueryKey(workspaceId, detail.conversation.id, executionEnvironmentScope),
        (current) => mergeChatSnapshot(current, detail),
      );
      setReferenceError("");
      setInput((current) => (current.trim() === "/clean" ? "" : current));
    },
  });

  const wakeHistoryConversation = useMutation({
    mutationFn: (id: string) => startDevelopmentEnvironment(id),
    onSuccess: (started) => {
      queryClient.setQueryData<DevelopmentEnvironment[] | undefined>(["personal-development-environment"], (current) =>
        current?.[0]?.id === started.id ? [started] : current,
      );
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["personal-development-environment"] }),
  });

  const restoreFailedMessage = (message: ChatConversationMessage) => {
    if (sendMessagePending || dispatchMentionPending || cleanContext.isPending || hasDraft) return;
    const directMention = memberMentionForMessage(message);
    if (message.recipient?.kind === "role_agent" && !directMention) {
      setReferenceError(buildMissingMemberFeedback("chat.workspaceChatPage.theMemberHasLeftTheCurrentSession"));
      return;
    }
    const restored = extractRestoreFailedMessageData(message, workspaceId, conversationId, directMention);
    setInput(restored.body);
    setMessageReference(message.messageReference);
    restoreFileContext(restored.fileContext);
    setFileReferences(restored.references);
    setSkillReferences(restored.skills);
    setSelectedMention(directMention);
    setReferenceError("");
    inputRef.current?.focus();
  };

  const retryFailedMessage = (message: ChatConversationMessage) => {
    if (sendMessagePending || dispatchMentionPending || cleanContext.isPending || !currentTurn || message.id !== recoverableMessage?.id) return;
    const directMention = memberMentionForMessage(message);
    if (message.recipient?.kind === "role_agent") {
      if (!directMention) {
        setReferenceError(buildMissingMemberFeedback("chat.workspaceChatPage.theMemberHasLeftTheCurrentSession_d85a42"));
        return;
      }
      setReferenceError("");
      setSelectedMention(directMention);
      setPendingQueued(false);
      setPendingPrompt(parseChatFileMessage(message.text, workspaceId, conversationId).body);
      dispatchMentionMutate({
        instruction: message.text,
        mention: directMention,
        actionMode: isAgentSession ? actionMode : undefined,
        idempotencyKey: newChatIdempotencyKey(),
        scope: conversationScopeRef.current,
      });
      return;
    }
    if (currentTurn.model?.source === "subscription") {
      setReferenceError({ render: (currentT) => currentT("connectors.skybot.retryLegacySubscription") });
      return;
    }
    const frozenOfficial = currentTurn.model && isPersonalProviderGateway(currentTurn.model.gatewayId) ? currentTurn.model : undefined;
    const retryModel = frozenOfficial ? { gatewayId: frozenOfficial.gatewayId, model: frozenOfficial.logicalModel } : requestedModel;
    if (isAgentSession && !frozenOfficial && (modelChoiceUnavailable || modelChoiceCatalogError)) {
      setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.pleaseSelectACurrentlyAvailableSessionModel") });
      return;
    }
    const parsed = parseChatFileMessage(visibleAssistantMessage(message.text), workspaceId, conversationId);
    const skills = message.skillReferences?.map(({ capabilityId, releaseVersion }) => ({ capabilityId, releaseVersion }));
    const retry = retryRequestRef.current;
    const retryWorkMode = currentTurn.workMode === "plan" ? "plan" : undefined;
    const frozenPage = readAssistantMessageContext(message.text)?.context;
    const frozenDesign = currentTurn.designSession;
    setReferenceError("");
    setPendingPrompt("");
    sendMessageMutate(
      retry?.retryTurnId === currentTurn.id &&
        retry.text === message.text &&
        retry.actionMode === actionMode &&
        chatModelKey(retry.modelRef) === chatModelKey(retryModel) &&
        retry.workMode === retryWorkMode &&
        JSON.stringify(retry.skills ?? []) === JSON.stringify(skills ?? [])
        ? retry
        : {
            text: message.text,
            retryTurnId: currentTurn.id,
            messageReference: message.messageReference,
            assistantContext: isAgentSession
              ? undefined
              : {
                  title: frozenPage?.title ?? t("chat.workspaceChatPage.originalQuestionPage"),
                  feature: frozenPage?.feature ?? "workspace",
                  page: frozenPage?.page,
                  designSession: frozenDesign ? { assetKind: frozenDesign.assetKind, assetName: frozenDesign.assetName, baseRevision: frozenDesign.baseRevision } : undefined,
                },
            rawText: parsed.body,
            mention: directMention?.employeeId ? directMention : undefined,
            fileReferences: parsed.references,
            skills,
            modelRef: retryModel,
            actionMode,
            workMode: retryWorkMode,
            idempotencyKey: newChatIdempotencyKey(),
          },
    );
  };

  return {
    respondToQuestion,
    handleQuestionResponse,
    resolvePermission,
    resolvedPermissionIds,
    scopedPermissionError,
    pendingPermissionId,
    handlePermission,
    cleanContext,
    wakeHistoryConversation,
    restoreFailedMessage,
    retryFailedMessage,
  };
}

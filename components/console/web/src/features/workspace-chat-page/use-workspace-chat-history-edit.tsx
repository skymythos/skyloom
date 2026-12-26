import type { Dispatch, MutableRefObject, SetStateAction } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ChatMessageReferenceCard } from "../../components/chat-message-reference";
import { dispatchRoleAgent, forkChatConversation } from "../../lib/http-api";
import { stripScheduledPromptEnvelope } from "../../lib/skybot-schedule-cadence";
import { parseChatFileMessage } from "../../components/chat-file-message";
import { promptWithWorkspaceFiles } from "../../components/composer-files";
import { promptWithReferences, type FileReference } from "../../components/session-editor-state";
import { platformAssistantTurnMember } from "../../lib/platform-assistant-employee";
import { chatQueryKey, type ExecutionEnvironment } from "../../lib/execution-environment";
import { mergeChatSnapshot } from "../../lib/chat-event-projection";
import { newChatIdempotencyKey } from "../../features/workspace-chat/workspace-chat-helpers";
import { useI18n } from "../../components/use-i18n";
import type { ChatPromptInputHandle } from "../../components/chat-prompt-input";
import type { ChatStreamItem } from "../../lib/chat-workflow-stream";
import type { ComposerSelection } from "../../lib/composer-types";
import { readAssistantMessageContext, visibleAssistantMessage, withAssistantMessageContext, type AssistantMessageContext } from "../../lib/assistant-message-context";
import type {
  AgentActionMode,
  AgentWorkMode,
  ChatConversationDetail,
  ChatConversationMessage,
  ChatConversationTurn,
  ChatMessageReference,
  ChatRoleAgentSender,
  ModelRef,
  RoleAgentConversationState,
} from "../../lib/types";

export type EditingHistoryMessageState = {
  id: string;
  text: string;
  scope: string;
  recipient?: ChatRoleAgentSender;
  references?: FileReference[];
  fileContext?: { repository?: string; paths: string[] };
  skillReferences?: Array<{ capabilityId: string; releaseVersion: string; name?: string }>;
  mcpSelection?: ComposerSelection["mcpSelection"];
  error?: string;
};
type HistoryEditStreamItem = ChatStreamItem | { kind: "task"; id: string; taskId: string };

export function useWorkspaceChatHistoryEdit({
  workspaceId,
  conversationId,
  executionEnvironment,
  executionEnvironmentScope,
  isAgentSession,
  projectMainSelected,
  isThreadChat = false,
  threadReadOnly,
  submittingMessage,
  activeTurn,
  cancelTurnPending,
  cleanContextPending,
  historyViewingPast,
  historyEventsIncomplete,
  recoverableMessageId,
  allMessages,
  streamItems,
  turnForMessage,
  acpTurnByID,
  conversationScopeRef,
  searchParams,
  setSearchParams,
  actionMode,
  workMode,
  runtimeId,
  requestedModel,
  nativeSelectedThinking,
  assistantContext,
  inputRef,
  quoteSetReference,
  setReferenceFocus,
  setReferenceError,
  editingHistoryMessage,
  setEditingHistoryMessage,
  locateConversationMessage,
  verifyThreadConversation,
  roleAgentSessions,
  selectedEmployeeId,
  sendChatMessage,
}: {
  workspaceId: string;
  conversationId: string;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  isAgentSession: boolean;
  projectMainSelected: boolean;
  isThreadChat?: boolean;
  threadReadOnly: boolean;
  submittingMessage: boolean;
  activeTurn?: ChatConversationTurn;
  cancelTurnPending: boolean;
  cleanContextPending: boolean;
  historyViewingPast: boolean;
  historyEventsIncomplete: boolean;
  recoverableMessageId?: string;
  allMessages: ChatConversationMessage[];
  streamItems: HistoryEditStreamItem[];
  turnForMessage: Map<string, string>;
  acpTurnByID: Map<string, ChatConversationTurn>;
  conversationScopeRef: MutableRefObject<string>;
  searchParams: URLSearchParams;
  setSearchParams: (next: URLSearchParams | ((current: URLSearchParams) => URLSearchParams), options?: { replace?: boolean }) => void;
  actionMode: AgentActionMode;
  workMode: AgentWorkMode;
  runtimeId?: string;
  requestedModel?: ModelRef;
  nativeSelectedThinking?: Parameters<typeof sendChatMessage>[17];
  assistantContext?: AssistantMessageContext;
  inputRef: MutableRefObject<ChatPromptInputHandle | null>;
  quoteSetReference: (reference: ChatMessageReference | undefined) => void;
  setReferenceFocus: Dispatch<SetStateAction<{ scope: string; messageId: string } | undefined>>;
  setReferenceError: Dispatch<SetStateAction<string | { render: (t: ReturnType<typeof useI18n>["t"]) => string }>>;
  editingHistoryMessage?: EditingHistoryMessageState | null;
  setEditingHistoryMessage: Dispatch<SetStateAction<EditingHistoryMessageState | null>>;
  locateConversationMessage: (id: string) => void;
  verifyThreadConversation: (detail: ChatConversationDetail) => ChatConversationDetail;
  roleAgentSessions?: RoleAgentConversationState["sessions"];
  selectedEmployeeId?: string;
  sendChatMessage: (...args: any[]) => Promise<ChatConversationDetail>;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();

  const messageReferenceAnchor = (reference: ChatMessageReference) => {
    if (reference.conversationId !== conversationId) return undefined;
    const source = allMessages.find(message => message.id === reference.messageId);
    if (!source) return undefined;
    if (streamItems.some(item => item.kind === "message" && item.message.id === source.id)) return source.id;
    const associatedTurnId = turnForMessage.get(source.id) ?? source.turnId;
    const anchor = streamItems.find(item => item.kind === "acp" && (item.turnId === associatedTurnId || item.turnId === source.turnId));
    return anchor?.kind === "acp" ? anchor.id : undefined;
  };

  const quoteMessage = (message: ChatConversationMessage) => {
    if (message.role === "system" || message.conversationId !== conversationId) return;
    quoteSetReference({ conversationId, messageId: message.id, role: message.role, text: visibleAssistantMessage(message.text), createdAt: message.createdAt, truncated: false });
    setReferenceError("");
    requestAnimationFrame(() => inputRef.current?.focus());
  };

  const locateMessageReference = (reference: ChatMessageReference) => {
    const id = messageReferenceAnchor(reference);
    if (!id) {
      setReferenceError({ render: currentT => currentT("chat.reference.unavailable") });
      return;
    }
    setReferenceFocus({ scope: conversationScopeRef.current, messageId: id });
    locateConversationMessage(id);
  };

  const defaultAgentSpeakerName = isAgentSession ? t("product.skybot") : t("chat.workspaceChatPage.assistant");

  const referenceAuthorLabel = (reference: ChatMessageReference) => {
    if (reference.role !== "assistant") return undefined;
    const source = reference.conversationId === conversationId ? allMessages.find(message => message.id === reference.messageId) : undefined;
    if (source?.action === "role_agent_result" && source.sender?.displayName) return source.sender.displayName;
    const associatedTurnId = source ? (source.turnId ?? turnForMessage.get(source.id)) : undefined;
    const platformMember = associatedTurnId ? platformAssistantTurnMember(acpTurnByID.get(associatedTurnId), t) : undefined;
    return platformMember?.displayName ?? (isAgentSession ? t("product.skybot") : t("chat.reference.assistant"));
  };

  const renderMessageReference = (reference?: ChatMessageReference) => reference && (
    <ChatMessageReferenceCard reference={reference} assistantLabel={referenceAuthorLabel(reference)} unavailable={!messageReferenceAnchor(reference)} onLocate={() => locateMessageReference(reference)} />
  );

  const canEditHistoryMessage = (message: ChatConversationMessage) => {
    if (message.role !== "user" || !conversationId || threadReadOnly || isThreadChat) return false;
    if (submittingMessage || activeTurn || cancelTurnPending || cleanContextPending) return false;
    if (historyViewingPast || historyEventsIncomplete) return false;
    if (message.id.startsWith("local-outbox:") || stripScheduledPromptEnvelope(message.text).isScheduled) return false;
    if (recoverableMessageId === message.id) return false;
    if (message.mainInput && (message.mainInput.state === "received" || message.mainInput.state === "accepted")) return false;
    const messageTurnId = turnForMessage.get(message.id) ?? message.turnId;
    const turn = messageTurnId ? acpTurnByID.get(messageTurnId) : undefined;
    return !(turn && (turn.status === "running" || turn.status === "queued"));
  };

  const startEditHistoryMessage = (message: ChatConversationMessage) => {
    const parsed = parseChatFileMessage(visibleAssistantMessage(message.text), workspaceId, conversationId);
    const messageTurnId = turnForMessage.get(message.id) ?? message.turnId;
    const messageTurn = messageTurnId ? acpTurnByID.get(messageTurnId) : undefined;
    setEditingHistoryMessage({
      id: message.id,
      text: parsed.body,
      scope: conversationScopeRef.current,
      ...(message.recipient ? { recipient: message.recipient } : {}),
      ...(parsed.references.length ? { references: parsed.references } : {}),
      ...(parsed.fileContext ? { fileContext: { ...(parsed.fileContext.repository ? { repository: parsed.fileContext.repository } : {}), paths: [...parsed.fileContext.paths] } } : {}),
      ...(message.skillReferences?.length ? { skillReferences: [...message.skillReferences] } : {}),
      ...(messageTurn?.mcpSelection ? { mcpSelection: messageTurn.mcpSelection } : {}),
    });
    setReferenceError("");
  };

  const submitEditedHistoryMessage = useMutation({
    mutationFn: async ({
      message,
      editedText,
      recipient,
      references,
      fileContext,
      skillReferences,
      mcpSelection,
      scope,
    }: {
      message: ChatConversationMessage;
      editedText: string;
      recipient?: ChatRoleAgentSender;
      references?: FileReference[];
      fileContext?: { repository?: string; paths: string[] };
      skillReferences?: Array<{ capabilityId: string; releaseVersion: string; name?: string }>;
      mcpSelection?: ComposerSelection["mcpSelection"];
      scope: string;
    }) => {
      const trimmed = editedText.trim();
      if (!trimmed || !conversationId || isThreadChat) return null;
      const forked = verifyThreadConversation(await forkChatConversation(workspaceId, conversationId, message.id, newChatIdempotencyKey(), { excludeTarget: true }));
      queryClient.setQueryData<ChatConversationDetail>(chatQueryKey(workspaceId, forked.conversation.id, executionEnvironmentScope), (current) => mergeChatSnapshot(current, forked));
      void queryClient.invalidateQueries({ queryKey: ["chat-conversations", workspaceId] });
      const next = new URLSearchParams(searchParams);
      next.set("mode", forked.conversation.type === "assistant_chat" ? "assistant" : "agent");
      next.set("conversation", forked.conversation.id);
      next.delete("new");
      next.delete("projectRole");
      next.delete("focus");
      next.delete("seed");
      if (scope === conversationScopeRef.current) setSearchParams(next, { replace: true });
      const { finalPrompt, effectiveAssistantContext } = buildEditedForkPrompt(trimmed, message.text, references, fileContext, isAgentSession, assistantContext);
      const activeRecipient = recipient ?? message.recipient;
      const messageTurnId = turnForMessage.get(message.id) ?? message.turnId;
      const messageTurn = messageTurnId ? acpTurnByID.get(messageTurnId) : undefined;
      if (isAgentSession && activeRecipient?.kind === "role_agent") {
        const sent = await dispatchRoleAgentTurn({
          workspaceId, forked, recipient: activeRecipient, prompt: finalPrompt, actionMode, roleAgentSessions, queryClient,
        });
        return { forked, sent };
      }
      const platformMember = platformAssistantTurnMember(messageTurn, t);
      const targetEmployeeId = isAgentSession ? (platformMember?.agentAssetId ?? selectedEmployeeId) : undefined;
      const preservedSkills = skillReferences?.length
        ? skillReferences.map(({ capabilityId, releaseVersion }) => ({ capabilityId, releaseVersion }))
        : undefined;
      const preservedMcp = isAgentSession ? mcpSelection : undefined;
      const forkedProjectRole = forked.conversation.projectRole === "discussion" ? "discussion" : undefined;
      const preservedReferencedMessageId = resolveForkedReferencedMessageId(message.messageReference, conversationId, allMessages, forked.messages);
      const sent = await sendChatMessage(
        workspaceId, finalPrompt, forked.conversation.id, newChatIdempotencyKey(),
        !isAgentSession ? assistantContext?.designSession : undefined, actionMode, forked.conversation.type,
        preservedSkills, undefined, isAgentSession ? requestedModel : undefined, undefined, isAgentSession ? runtimeId : undefined,
        isAgentSession && workMode === "plan" ? workMode : undefined, !isAgentSession ? effectiveAssistantContext?.feature : undefined,
        forked.conversation.projectId || undefined, executionEnvironment, targetEmployeeId, isAgentSession ? nativeSelectedThinking : undefined,
        preservedMcp, forkedProjectRole, preservedReferencedMessageId,
      );
      return { forked, sent };
    },
    onSuccess: (result) => {
      if (!result) return;
      verifyThreadConversation(result.sent);
      queryClient.setQueryData<ChatConversationDetail>(chatQueryKey(workspaceId, result.sent.conversation.id, executionEnvironmentScope), (current) => mergeChatSnapshot(current, result.sent));
      void queryClient.invalidateQueries({ queryKey: ["chat-conversations", workspaceId] });
      setEditingHistoryMessage(null);
    },
    onError: () => {
      setEditingHistoryMessage((current) => current ? { ...current, error: t("chat.reference.editFailed") } : current);
    },
  });

  const editingHistoryViewportProps = {
    editingHistoryMessage: editingHistoryMessage ?? null,
    currentConversationScope: conversationScopeRef.current,
    submitEditedHistoryPending: submitEditedHistoryMessage.isPending,
    onChangeEditingHistoryText: (nextText: string) => setEditingHistoryMessage((current) => current ? { ...current, text: nextText, error: undefined } : current),
    onUpdateEditingHistory: (updater: (current: EditingHistoryMessageState) => EditingHistoryMessageState) => setEditingHistoryMessage((current) => current ? updater({ ...current, error: undefined }) : current),
    onCancelEditingHistory: () => setEditingHistoryMessage(null),
    onSubmitEditedHistory: (message: ChatConversationMessage, editedText: string) => submitEditedHistoryMessage.mutate({
      message,
      editedText,
      recipient: editingHistoryMessage?.recipient ?? message.recipient,
      references: editingHistoryMessage?.references,
      fileContext: editingHistoryMessage?.fileContext,
      skillReferences: editingHistoryMessage?.skillReferences,
      mcpSelection: editingHistoryMessage?.mcpSelection,
      scope: conversationScopeRef.current,
    }),
  };

  return {
    defaultAgentSpeakerName,
    messageReferenceAnchor,
    quoteMessage,
    locateMessageReference,
    referenceAuthorLabel,
    renderMessageReference,
    canEditHistoryMessage,
    startEditHistoryMessage,
    submitEditedHistoryMessage,
    editingHistoryViewportProps,
  };
}

function resolveForkedReferencedMessageId(
  reference: ChatMessageReference | undefined,
  sourceConversationId: string,
  sourceMessages: readonly ChatConversationMessage[],
  forkedMessages: readonly ChatConversationMessage[],
): string | undefined {
  if (!reference?.messageId || reference.conversationId !== sourceConversationId) return undefined;
  const direct = forkedMessages.find((item) => item.id === reference.messageId);
  if (direct) return direct.id;
  const sourceIndex = sourceMessages.findIndex((item) => item.id === reference.messageId);
  if (sourceIndex >= 0) {
    const sourceMessage = sourceMessages[sourceIndex]!;
    let occurrence = 0;
    for (let index = 0; index < sourceIndex; index++) {
      const candidate = sourceMessages[index]!;
      if (candidate.role === sourceMessage.role && candidate.text === sourceMessage.text) occurrence += 1;
    }
    let matchedCount = 0;
    for (const candidate of forkedMessages) {
      if (candidate.role === sourceMessage.role && candidate.text === sourceMessage.text) {
        if (matchedCount === occurrence) return candidate.id;
        matchedCount += 1;
      }
    }
  }
  const fallback = forkedMessages.find(
    (item) => item.role === reference.role && visibleAssistantMessage(item.text) === reference.text,
  );
  return fallback?.id;
}

function buildEditedForkPrompt(
  trimmed: string,
  originalMessageText: string,
  references: FileReference[] | undefined,
  fileContext: { repository?: string; paths: string[] } | undefined,
  isAgentSession: boolean,
  assistantContext: AssistantMessageContext | undefined,
) {
  let composedPrompt = promptWithReferences(trimmed, references ?? []);
  if (fileContext && (fileContext.repository || fileContext.paths.length > 0)) {
    composedPrompt = promptWithWorkspaceFiles(composedPrompt, fileContext.repository, fileContext.paths);
  }
  const effectiveAssistantContext = assistantContext ?? (() => {
    const frozenPage = readAssistantMessageContext(originalMessageText)?.context;
    return frozenPage ? { title: frozenPage.title ?? "", feature: frozenPage.feature ?? "workspace", page: frozenPage.page } : undefined;
  })();
  const finalPrompt = effectiveAssistantContext ? withAssistantMessageContext(composedPrompt, effectiveAssistantContext) : composedPrompt;
  return { finalPrompt, effectiveAssistantContext };
}

async function dispatchRoleAgentTurn(input: {
  workspaceId: string;
  forked: ChatConversationDetail;
  recipient: ChatRoleAgentSender;
  prompt: string;
  actionMode: AgentActionMode;
  roleAgentSessions?: RoleAgentConversationState["sessions"];
  queryClient: ReturnType<typeof useQueryClient>;
}): Promise<ChatConversationDetail> {
  const matchedSession =
    input.roleAgentSessions?.find(
      (candidate) => candidate.id === input.recipient.sessionId && candidate.agent.assetId === input.recipient.agentAssetId,
    ) ?? input.roleAgentSessions?.find((candidate) => candidate.agent.assetId === input.recipient.agentAssetId);
  const dispatched = await dispatchRoleAgent({
    workspaceId: input.workspaceId,
    conversationId: input.forked.conversation.id,
    agentAssetId: input.recipient.agentAssetId,
    ...(matchedSession?.agent.releaseVersion ? { releaseVersion: matchedSession.agent.releaseVersion } : {}),
    instruction: input.prompt,
    actionMode: input.actionMode,
    idempotencyKey: newChatIdempotencyKey(),
  });
  const memberKey = ["chat-role-agents", input.workspaceId, dispatched.acceptance.message.conversationId];
  input.queryClient.setQueryData<RoleAgentConversationState>(memberKey, (previous) => ({
    recommendations: previous?.recommendations ?? [],
    events: previous?.events ?? [],
    sessions: [...(previous?.sessions ?? []).filter((session) => session.id !== dispatched.session.id), dispatched.session],
  }));
  void input.queryClient.invalidateQueries({ queryKey: memberKey });
  return {
    ...input.forked,
    messages: [...input.forked.messages, dispatched.acceptance.message],
    turns: [...(input.forked.turns ?? []), dispatched.acceptance.turn],
    events: [...(input.forked.events ?? []), ...dispatched.acceptance.events],
  };
}

import type { ChatAgentMention } from "../../components/chat-prompt-input";
import type { ChatFeedback } from "../../lib/i18n/chat-feedback";
import { platformAssistantMention, platformAssistantTurnMember } from "../../lib/platform-assistant-employee";
import { visibleAssistantMessage } from "../../lib/assistant-message-context";
import { parseChatFileMessage } from "../../components/chat-file-message";
import { formatTranslatedError } from "../../lib/i18n-errors";
import { HTTPClientError } from "../../lib/http-error";
import { agentConversationAvailability } from "../../lib/agent-conversation-availability";
import { chatModelErrorMessage, roleAgentDispatchErrorMessage } from "./workspace-chat-helpers";
import { classifyMainInputErrorCode } from "./workspace-chat-state-machine";
import type {
  ChatConversationMessage,
  ChatConversationTurn,
  RoleAgentConversationState,
} from "../../lib/types";
import type { MessageKey } from "../../lib/i18n";

type Translate = (key: MessageKey, params?: Record<string, string | number>) => string;

export function resolveFailedTurnRecoverableMessage(
  activeTurn: ChatConversationTurn | undefined,
  currentTurn: ChatConversationTurn | undefined,
  messages: ChatConversationMessage[],
  contextStartAt: string | undefined,
): ChatConversationMessage | undefined {
  const failedMessage = !activeTurn && currentTurn?.status === "failed"
    ? [...messages].reverse().find((message) => message.role === "user")
    : undefined;
  return failedMessage &&
    failedMessage.id === currentTurn?.messageId &&
    (!contextStartAt || Date.parse(failedMessage.createdAt) >= Date.parse(contextStartAt))
    ? failedMessage
    : undefined;
}

export function findMemberMentionForMessage(
  message: ChatConversationMessage,
  turns: ChatConversationTurn[] | undefined,
  turnForMessage: Map<string, string>,
  sessions: RoleAgentConversationState["sessions"] | undefined,
  t: Translate,
): ChatAgentMention | undefined {
  const turnId = message.turnId ?? turnForMessage.get(message.id);
  if (platformAssistantTurnMember(turns?.find((turn) => turn.id === turnId), t)) {
    return platformAssistantMention(t);
  }
  const recipient = message.recipient;
  if (recipient?.kind !== "role_agent") return undefined;
  const session = sessions?.find(
    (candidate) =>
      candidate.id === recipient.sessionId &&
      candidate.agent.assetId === recipient.agentAssetId &&
      candidate.status !== "left",
  );
  if (!session) return undefined;
  return {
    agentAssetId: session.agent.assetId,
    releaseVersion: session.agent.releaseVersion,
    displayName: recipient.displayName || session.agent.displayName,
    description: "",
    scope: t("chat.workspaceChatPage.currentSessionMembers"),
    sessionId: session.id,
  };
}

export function extractRestoreFailedMessageData(
  message: ChatConversationMessage,
  workspaceId: string,
  conversationId: string,
  directMention: ChatAgentMention | undefined,
) {
  const parsed = parseChatFileMessage(visibleAssistantMessage(message.text), workspaceId, conversationId);
  return {
    body: parsed.body,
    fileContext: parsed.fileContext,
    references: parsed.references,
    skills: directMention
      ? []
      : (message.skillReferences ?? []).map(({ capabilityId, releaseVersion }) => ({ capabilityId, releaseVersion })),
  };
}

export function deriveSendErrorPresentation(input: {
  sendError: unknown;
  dispatchError: unknown;
  sendRetryTurnId?: string;
  mainHistoryPaused: boolean;
  hasTeamSelection: boolean;
  t: Translate;
}): { canResendError: boolean; message: string; primaryError: unknown } {
  const { sendError, dispatchError, sendRetryTurnId, mainHistoryPaused, hasTeamSelection, t } = input;
  const sendAvailability = agentConversationAvailability(sendError, undefined, t);
  const httpCode = sendError instanceof HTTPClientError ? sendError.code : undefined;
  const mainInputError = classifyMainInputErrorCode(httpCode, mainHistoryPaused);
  const referenceSendError = httpCode === "chat.message_reference_invalid";
  const conflictSendError = httpCode === "chat.conflict" || httpCode === "chat.idempotency_conflict";
  const canResendError =
    httpCode !== "chat.sandbox_subscription_changed" && !(conflictSendError && Boolean(sendRetryTurnId));

  let message: string;
  if (referenceSendError) {
    message = formatTranslatedError(t, sendError);
  } else if (mainInputError) {
    message = t(mainInputError as MessageKey);
  } else if (conflictSendError) {
    message = formatTranslatedError(t, sendError);
  } else {
    const modelErr = chatModelErrorMessage(sendError, t);
    if (modelErr) {
      message = modelErr;
    } else if (sendAvailability) {
      message = t("chat.workspaceChatPage.sendingFailed", {
        value1: sendAvailability.title,
        value2: sendAvailability.description,
      });
    } else if (dispatchError) {
      message = t("chat.workspaceChatPage.rollCallDistributionFailedDraftAndTarget", {
        value1: roleAgentDispatchErrorMessage(dispatchError, t),
      });
    } else if (hasTeamSelection) {
      message = formatTranslatedError(t, sendError, "chat.workspaceChatPage.teamPreparationOrTaskDeliveryFailedAnd");
    } else {
      message = formatTranslatedError(t, sendError, "chat.workspaceChatPage.sendingFailedPleaseTryAgainLater");
    }
  }
  return { canResendError, message, primaryError: sendError ?? dispatchError };
}

export function buildMissingMemberFeedback(key: "chat.workspaceChatPage.theMemberHasLeftTheCurrentSession" | "chat.workspaceChatPage.theMemberHasLeftTheCurrentSession_d85a42"): ChatFeedback {
  return { render: (currentT) => currentT(key) };
}

import { acpStreamedTurnIds, type ACPProjection, type ACPQuestionAnchor } from "../../components/agent-acp-timeline";
import { projectAssistantToolActivities } from "../../components/assistant-tool-activity";
import { turnPresentation } from "../../components/chat-message-presentation";
import { isQuestionResponseEchoText } from "../../components/assistant-creation-questions";
import { authoringDraftText } from "../../lib/assistant-authoring";
import type { MainChatItem } from "../../lib/assistant-chat-messages";
import { projectAutomationCreationMessage } from "../../lib/assistant-creation-message";
import {
  assistantTurnContext,
  type AssistantMessageContext,
} from "../../lib/assistant-message-context";
import { continuesChatMessage } from "../../lib/chat-message-grouping";
import type { Translator } from "../../lib/i18n";
import type { platformAssistantTurnMember } from "../../lib/platform-assistant-employee";
import { deduplicateProjectMainMessages } from "../../lib/project-thread-attention";
import type {
  ChatConversationDetail,
  ChatConversationEvent,
  ChatConversationMessage,
  ChatConversationTurn,
  ChatRoleAgentSender,
} from "../../lib/types";
import type { ChatUserQuestion } from "../../api/generated/models";
import type { ChatProject } from "../../api/chat-projects";

export type TimelineTurnMember =
  | ChatRoleAgentSender
  | NonNullable<ReturnType<typeof platformAssistantTurnMember>>;

export function buildDisplayMessages({
  conversationData,
  messages,
  isAgentSession,
  questionTurnIds,
  settledQuestionResponseTurnIds,
  turnForMessage,
  assistantPageContext,
  t,
  projectMainSelected,
  project,
  pendingA2uiThreadIds,
}: {
  conversationData?: ChatConversationDetail;
  messages: ChatConversationMessage[];
  isAgentSession: boolean;
  questionTurnIds: ReadonlySet<string>;
  settledQuestionResponseTurnIds: ReadonlySet<string>;
  turnForMessage: ReadonlyMap<string, string>;
  assistantPageContext?: AssistantMessageContext["page"];
  t: Translator;
  projectMainSelected: boolean;
  project?: ChatProject;
  pendingA2uiThreadIds: ReadonlySet<string>;
}): ChatConversationMessage[] {
  let streamedTurnIds: ReadonlySet<string> | undefined;
  const filtered = messages.filter((message) => {
    if (!isAgentSession && message.role === "user") {
      const messageTurnId = message.turnId ?? turnForMessage.get(message.id);
      if (messageTurnId && settledQuestionResponseTurnIds.has(messageTurnId) && isQuestionResponseEchoText(message.text)) return false;
    }
    if (!isAgentSession && message.role === "assistant") {
      const messageTurnId = message.turnId ?? turnForMessage.get(message.id);
      if (messageTurnId && questionTurnIds.has(messageTurnId)) return false;
    }
    if (
      message.role !== "assistant"
      || message.content !== undefined
      || message.nativeSequence !== undefined
      || message.action === "role_agent_result"
      || message.action === "main_input_reply"
      || message.action === "project_thread_summary"
      || !message.turnId
    ) return true;
    streamedTurnIds ??= acpStreamedTurnIds(conversationData?.events);
    return !streamedTurnIds.has(message.turnId);
  }).map((message) => {
    if (isAgentSession || message.role !== "assistant") return message;
    const frozenPage = message.turnId ? assistantTurnContext(conversationData, message.turnId)?.page : undefined;
    const projected = projectAutomationCreationMessage(message, frozenPage ?? assistantPageContext, t("taskCreation.review"));
    if (projected !== message) return projected;
    const candidate = authoringDraftText(message.text);
    if (candidate === undefined) return message;
    const text = assistantPageContext?.view.operation === "create" ? t("marketCreate.replyReady") : candidate;
    return {
      ...message,
      text,
      content: message.content?.map((part) => (part.type === "text" && authoringDraftText(part.text) !== undefined ? { ...part, text } : part)),
    };
  });
  return projectMainSelected && project
    ? deduplicateProjectMainMessages(filtered, project.id, pendingA2uiThreadIds)
    : filtered;
}

export function collectAssistantToolTurnIds(
  events: ChatConversationEvent[] | undefined,
  turns: ChatConversationTurn[] | undefined,
  questionTurnIds: ReadonlySet<string>,
): Set<string> {
  const eventsByTurn = new Map<string, ChatConversationEvent[]>();
  for (const event of events ?? []) {
    const list = eventsByTurn.get(event.turnId);
    if (list) list.push(event);
    else eventsByTurn.set(event.turnId, [event]);
  }
  const result = new Set<string>();
  for (const turn of turns ?? []) {
    const turnEvents = eventsByTurn.get(turn.id);
    if (!turnEvents?.length) continue;
    const presentation = turnPresentation(turnEvents, turn.id);
    if (
      turnEvents.some((event) => event.type === "connector.authorization_required")
      || projectAssistantToolActivities(turnEvents, turn.id).length > 0
      || Boolean(presentation.toolArgumentFailure || presentation.reasoning)
    ) {
      result.add(turn.id);
    }
  }
  for (const turnId of questionTurnIds) {
    result.add(turnId);
  }
  return result;
}

export function collectSupersededTurnIds(
  turns: ChatConversationTurn[] | undefined,
  emptySet: Set<string>,
): Set<string> {
  const list = turns ?? [];
  let latestExecutedIndex = -1;
  for (let index = list.length - 1; index >= 0; index--) {
    const status = list[index]?.status;
    if (status === "running" || status === "succeeded" || status === "failed" || status === "canceled") {
      latestExecutedIndex = index;
      break;
    }
  }
  if (latestExecutedIndex <= 0) return emptySet;
  const ids = new Set<string>();
  for (let index = 0; index < latestExecutedIndex; index++) {
    const id = list[index]?.id;
    if (id) ids.add(id);
  }
  return ids;
}

export function collectRawExecutionDetailTurnIds(publicRawEvents: ChatConversationEvent[]): Set<string> {
  const ids = new Set<string>();
  for (const event of publicRawEvents) {
    if (ids.has(event.turnId)) continue;
    if (event.type === "connector.authorization_required") {
      ids.add(event.turnId);
      continue;
    }
    if (event.type === "agent.acp" && event.data && typeof event.data === "object") {
      const kind = (event.data as { kind?: unknown }).kind;
      if (kind === "thought" || kind === "tool" || kind === "permission") {
        ids.add(event.turnId);
      }
    }
  }
  return ids;
}

export function collectRenderedACPTurnIds({
  streamItems,
  internalTurns,
  memberByTurn,
  formalReplyTurnIds,
  acpProjectionByTurn,
  acpTurnByID,
  questionAnchors,
  questionByID,
  memberResultTurnIds,
}: {
  streamItems: MainChatItem[];
  internalTurns: ReadonlySet<string>;
  memberByTurn: ReadonlyMap<string, TimelineTurnMember>;
  formalReplyTurnIds: ReadonlySet<string>;
  acpProjectionByTurn: ReadonlyMap<string, ACPProjection>;
  acpTurnByID: ReadonlyMap<string, ChatConversationTurn>;
  questionAnchors: ACPQuestionAnchor[];
  questionByID: ReadonlyMap<string, ChatUserQuestion>;
  memberResultTurnIds: ReadonlySet<string>;
}): Set<string> {
  const ids = new Set<string>();
  for (const item of streamItems) {
    if (item.kind !== "acp" || internalTurns.has(item.turnId)) continue;
    const member = memberByTurn.get(item.turnId);
    const hasFormalReply = formalReplyTurnIds.has(item.turnId);
    const projection = acpProjectionByTurn.get(item.turnId);
    const turn = acpTurnByID.get(item.turnId);
    const needsAttention = Boolean((turn?.status === "running" || turn?.status === "queued") && (
      projection?.permissions.length || questionAnchors.some((anchor) => anchor.turnId === item.turnId && questionByID.get(anchor.id)?.state === "pending")
    ));
    const memberResult = Boolean(member && memberResultTurnIds.has(item.turnId));
    const processDetails = Boolean(projection?.thoughts || projection?.tools.length || projection?.permissions.length || needsAttention);
    if ((memberResult || hasFormalReply) && !processDetails) continue;
    ids.add(item.turnId);
  }
  return ids;
}

export function buildTurnReplyOwner({
  streamItems,
  turnForMessage,
  renderedACPTurnIds,
  internalTurns,
  memberNameByTurn,
  assistantToolBlockTurnIds,
}: {
  streamItems: MainChatItem[];
  turnForMessage: ReadonlyMap<string, string>;
  renderedACPTurnIds: ReadonlySet<string>;
  internalTurns: ReadonlySet<string>;
  memberNameByTurn: ReadonlyMap<string, string>;
  assistantToolBlockTurnIds: ReadonlySet<string>;
}): Map<string, string> {
  const replies = new Map<string, string>();
  for (const item of streamItems) {
    if (item.kind !== "message" || item.message.role !== "assistant") continue;
    const turnId = item.message.turnId ?? turnForMessage.get(item.message.id);
    if (turnId) replies.set(turnId, item.message.id);
  }
  for (const item of streamItems) {
    if (
      (item.kind === "acp" && renderedACPTurnIds.has(item.turnId) && !internalTurns.has(item.turnId) && !memberNameByTurn.has(item.turnId))
      || (item.kind === "assistant-tool" && assistantToolBlockTurnIds.has(item.turnId))
    ) {
      replies.set(item.turnId, item.id);
    }
  }
  return replies;
}

export function collectContinuedMessageIds(
  streamItems: MainChatItem[],
  memberByTurn: ReadonlyMap<string, TimelineTurnMember>,
  turnForMessage: ReadonlyMap<string, string>,
): Set<string> {
  return new Set(streamItems.flatMap((item, index) => {
    const previous = streamItems[index - 1];
    if (item.kind !== "message" || previous?.kind !== "message" || !continuesChatMessage(item.message, previous.message)) return [];
    const member = memberByTurn.get(item.message.turnId ?? turnForMessage.get(item.message.id) ?? "");
    const previousMember = memberByTurn.get(previous.message.turnId ?? turnForMessage.get(previous.message.id) ?? "");
    return item.message.role === "assistant" && member?.sessionId !== previousMember?.sessionId ? [] : [item.message.id];
  }));
}

export function buildQuestionAnchors(
  structuredQuestions: ChatUserQuestion[],
  events: ChatConversationEvent[] | undefined,
  emptyAnchors: ACPQuestionAnchor[],
): ACPQuestionAnchor[] {
  if (!structuredQuestions.length) return emptyAnchors;
  const parentTurns = new Map<string, string>();
  for (const event of events ?? []) {
    if (event.type !== "question.updated" || !event.data || typeof event.data !== "object") continue;
    const id = (event.data as { id?: unknown }).id;
    if (typeof id === "string" && !parentTurns.has(id)) parentTurns.set(id, event.turnId);
  }
  return structuredQuestions.map((question) => ({
    id: question.id,
    turnId: parentTurns.get(question.id) ?? question.turnId,
    createdAt: question.createdAt,
    pending: question.state === "pending",
  }));
}

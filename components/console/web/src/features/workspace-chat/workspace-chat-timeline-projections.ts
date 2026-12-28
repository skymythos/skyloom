import { acpStreamedTurnIds, type ACPProjection, type ACPQuestionAnchor } from "../../components/agent-acp-timeline";
import { readFrame } from "../../components/agent-acp-frames";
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
  precomputedStreamedTurnIds,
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
  precomputedStreamedTurnIds?: ReadonlySet<string>;
  turnForMessage: ReadonlyMap<string, string>;
  assistantPageContext?: AssistantMessageContext["page"];
  t: Translator;
  projectMainSelected: boolean;
  project?: ChatProject;
  pendingA2uiThreadIds: ReadonlySet<string>;
}): ChatConversationMessage[] {
  let streamedTurnIds: ReadonlySet<string> | undefined = precomputedStreamedTurnIds;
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
    if (!ids.has(event.turnId) && isRawDetailEvent(event)) ids.add(event.turnId);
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
  precomputedParentTurns?: ReadonlyMap<string, string>,
): ACPQuestionAnchor[] {
  if (!structuredQuestions.length) return emptyAnchors;
  let parentTurns: ReadonlyMap<string, string>;
  if (precomputedParentTurns) {
    parentTurns = precomputedParentTurns;
  } else {
    const computed = new Map<string, string>();
    for (const event of events ?? []) {
      if (event.type !== "question.updated" || !event.data || typeof event.data !== "object") continue;
      const id = (event.data as { id?: unknown }).id;
      if (typeof id === "string" && !computed.has(id)) computed.set(id, event.turnId);
    }
    parentTurns = computed;
  }
  return structuredQuestions.map((question) => ({
    id: question.id,
    turnId: parentTurns.get(question.id) ?? question.turnId,
    createdAt: question.createdAt,
    pending: question.state === "pending",
  }));
}

export type TimelineEventIndexSnapshot = {
  attentionMessages: ChatConversationMessage[]; attentionEvents: ChatConversationEvent[]; attentionTurns: ChatConversationTurn[];
  internalTurns: Set<string>; persistedNativeSequences: Map<string, number>; publicRawEvents: ChatConversationEvent[];
  rawExecutionDetailTurnIds: Set<string>; streamedTurnIds: ReadonlySet<string>; startedTurnIds: ReadonlySet<string>;
  queuedAcceptedMessages: ReadonlyArray<{ turnId: string; messageId: string }>; questionParentTurns: ReadonlyMap<string, string>;
};

function sameSetValues(left: ReadonlySet<string>, right: ReadonlySet<string>): boolean {
  if (left.size !== right.size) return false;
  for (const item of left) if (!right.has(item)) return false;
  return true;
}

function sameNumberMap(left: ReadonlyMap<string, number>, right: ReadonlyMap<string, number>): boolean {
  if (left.size !== right.size) return false;
  for (const [key, value] of left) if (right.get(key) !== value) return false;
  return true;
}

function passesAttentionEventFilter(event: ChatConversationEvent, internalTurns: ReadonlySet<string>, persistedNativeSequences: ReadonlyMap<string, number>): boolean {
  const frame = event.data as { kind?: unknown; sequence?: number } | undefined;
  if (!internalTurns.has(event.turnId)) {
    const persisted = persistedNativeSequences.get(event.turnId);
    return event.type !== "agent.acp" || persisted === undefined || (typeof frame?.sequence === "number" && frame.sequence > persisted);
  }
  if (event.type === "question.requested" || event.type === "question.updated") return true;
  return event.type === "agent.acp" && (frame?.kind === "permission" || frame?.kind === "permission_resolved");
}

function isRawDetailEvent(event: ChatConversationEvent): boolean {
  if (event.type === "connector.authorization_required") return true;
  if (event.type === "agent.acp" && event.data && typeof event.data === "object") {
    const kind = (event.data as { kind?: unknown }).kind;
    return kind === "thought" || kind === "tool" || kind === "permission";
  }
  return false;
}

function isStreamedMessageEvent(event: ChatConversationEvent): boolean {
  if (event.type !== "agent.acp" || !event.turnId) return false;
  const frame = readFrame(event.data);
  return frame?.kind === "message" && Boolean(frame.text?.trim());
}

export function filterDeliveredMessagesWithIndex(
  projectMainSelected: boolean,
  messages: readonly ChatConversationMessage[],
  turns: readonly ChatConversationTurn[] | undefined,
  startedTurnIds: ReadonlySet<string>,
  queuedAcceptedMessages: ReadonlyArray<{ turnId: string; messageId: string }>,
): ChatConversationMessage[] {
  if (projectMainSelected) return [...messages];
  const knownTurnIds = new Set<string>();
  const undeliveredMessageIds = new Set<string>();
  for (const turn of turns ?? []) {
    knownTurnIds.add(turn.id);
    if (!turn.retrySourceTurnId && !startedTurnIds.has(turn.id) && (turn.status === "queued" || turn.status === "canceled")) {
      undeliveredMessageIds.add(turn.messageId);
    }
  }
  for (const entry of queuedAcceptedMessages) {
    if (!knownTurnIds.has(entry.turnId) && !startedTurnIds.has(entry.turnId)) {
      undeliveredMessageIds.add(entry.messageId);
    }
  }
  return messages.filter((message) => message.role !== "user" || Boolean(message.deliveredAt) || !undeliveredMessageIds.has(message.id));
}

export function createTimelineEventIndexer() {
  let prevRawEvents: ChatConversationEvent[] = [];
  let prevMessagesRef: ChatConversationMessage[] | undefined;
  let prevTurnsRef: ChatConversationTurn[] | undefined;
  let attentionMessages: ChatConversationMessage[] = [];
  let attentionTurns: ChatConversationTurn[] = [];
  let internalTurns = new Set<string>();
  let persistedNativeSequences = new Map<string, number>();
  let attentionEvents: ChatConversationEvent[] = [];
  let publicRawEvents: ChatConversationEvent[] = [];
  let rawExecutionDetailTurnIds = new Set<string>();
  let streamedTurnIds = new Set<string>();
  let startedTurnIds = new Set<string>();
  let queuedAcceptedMessages: Array<{ turnId: string; messageId: string }> = [];
  let questionParentTurns = new Map<string, string>();

  const indexRawEvent = (event: ChatConversationEvent) => {
    if (event.type === "turn.running" || event.type === "turn.succeeded" || event.type === "agent.acp") {
      if (!startedTurnIds.has(event.turnId)) {
        startedTurnIds = new Set(startedTurnIds);
        startedTurnIds.add(event.turnId);
      }
    }
    if (event.type === "turn.accepted") {
      const data = event.data as { status?: unknown; retrySourceTurnId?: unknown; messageId?: unknown; message?: { id?: unknown } } | null;
      if (data && typeof data === "object" && data.status === "queued" && !data.retrySourceTurnId) {
        const msgId = typeof data.messageId === "string" ? data.messageId : typeof data.message?.id === "string" ? data.message.id : "";
        if (msgId) queuedAcceptedMessages = [...queuedAcceptedMessages, { turnId: event.turnId, messageId: msgId }];
      }
    }
    if (!streamedTurnIds.has(event.turnId) && isStreamedMessageEvent(event)) {
      streamedTurnIds = new Set(streamedTurnIds);
      streamedTurnIds.add(event.turnId);
    }
    if (event.type === "question.updated" && event.data && typeof event.data === "object") {
      const id = (event.data as { id?: unknown }).id;
      if (typeof id === "string" && !questionParentTurns.has(id)) {
        questionParentTurns = new Map(questionParentTurns);
        questionParentTurns.set(id, event.turnId);
      }
    }
  };

  return (
    messages: ChatConversationMessage[],
    turns: ChatConversationTurn[],
    events: ChatConversationEvent[],
  ): TimelineEventIndexSnapshot => {
    let filterChanged = false;
    if (messages !== prevMessagesRef || turns !== prevTurnsRef) {
      const internalMessages = new Set(messages.filter(m => m.action === "project_thread_coordination").map(m => m.id));
      const nextInternalTurns = new Set(turns.filter(turn => internalMessages.has(turn.messageId ?? "")).map(turn => turn.id));
      const nextPersisted = new Map<string, number>();
      for (const message of messages) {
        if (message.action === "project_thread_coordination" && message.turnId) nextInternalTurns.add(message.turnId);
        if (message.role === "assistant" && message.turnId && Number.isSafeInteger(message.nativeSequence) && message.nativeSequence! >= 0) {
          nextPersisted.set(message.turnId, Math.max(nextPersisted.get(message.turnId) ?? 0, message.nativeSequence!));
        }
      }
      filterChanged = !sameSetValues(internalTurns, nextInternalTurns) || !sameNumberMap(persistedNativeSequences, nextPersisted);
      internalTurns = nextInternalTurns;
      persistedNativeSequences = nextPersisted;
      attentionMessages = messages.filter(
        message => (message.role === "user" && message.action === "main_input")
          || (message.role === "assistant" && (message.action === "main_input_reply" || message.action === "project_thread_summary"))
          || (!internalMessages.has(message.id) && (!message.turnId || !internalTurns.has(message.turnId))),
      );
      attentionTurns = turns.filter(turn => !internalTurns.has(turn.id)).map(turn => (persistedNativeSequences.has(turn.id) ? { ...turn, text: undefined } : turn));
      prevMessagesRef = messages;
      prevTurnsRef = turns;
    }

    let isAppend = events.length >= prevRawEvents.length;
    if (isAppend) {
      for (let index = 0; index < prevRawEvents.length; index++) {
        if (events[index] !== prevRawEvents[index]) {
          isAppend = false;
          break;
        }
      }
    }

    if (!isAppend) {
      startedTurnIds = new Set();
      queuedAcceptedMessages = [];
      streamedTurnIds = new Set();
      questionParentTurns = new Map();
      for (const event of events) indexRawEvent(event);
    } else if (events.length > prevRawEvents.length) {
      for (let index = prevRawEvents.length; index < events.length; index++) {
        indexRawEvent(events[index]!);
      }
    }

    if (!isAppend || filterChanged) {
      attentionEvents = events.filter(event => passesAttentionEventFilter(event, internalTurns, persistedNativeSequences));
      publicRawEvents = events.filter(event => !internalTurns.has(event.turnId));
      const detailIds = new Set<string>();
      for (const event of publicRawEvents) {
        if (!detailIds.has(event.turnId) && isRawDetailEvent(event)) detailIds.add(event.turnId);
      }
      rawExecutionDetailTurnIds = detailIds;
    } else if (events.length > prevRawEvents.length) {
      let nextAttention: ChatConversationEvent[] | undefined;
      let nextPublic: ChatConversationEvent[] | undefined;
      let nextDetailIds: Set<string> | undefined;
      for (let index = prevRawEvents.length; index < events.length; index++) {
        const event = events[index]!;
        if (passesAttentionEventFilter(event, internalTurns, persistedNativeSequences)) {
          nextAttention ??= attentionEvents.slice();
          nextAttention.push(event);
        }
        if (!internalTurns.has(event.turnId)) {
          nextPublic ??= publicRawEvents.slice();
          nextPublic.push(event);
          if (!rawExecutionDetailTurnIds.has(event.turnId) && !(nextDetailIds?.has(event.turnId)) && isRawDetailEvent(event)) {
            nextDetailIds ??= new Set(rawExecutionDetailTurnIds);
            nextDetailIds.add(event.turnId);
          }
        }
      }
      if (nextAttention) attentionEvents = nextAttention;
      if (nextPublic) publicRawEvents = nextPublic;
      if (nextDetailIds) rawExecutionDetailTurnIds = nextDetailIds;
    }

    prevRawEvents = events;
    return {
      attentionMessages,
      attentionEvents,
      attentionTurns,
      internalTurns,
      persistedNativeSequences,
      publicRawEvents,
      rawExecutionDetailTurnIds,
      streamedTurnIds,
      startedTurnIds,
      queuedAcceptedMessages,
      questionParentTurns,
    };
  };
}

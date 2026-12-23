import { orderedPageMessages } from "../chat-event-projection";
import type { ChatConversation, ChatConversationDetail, ChatConversationMessage, ChatConversationTurn } from "../types";
import type { SerializedSendRequest, StoredOutboxMutation } from "./protocol";

export interface OutboxOverlayResult {
  detail: ChatConversationDetail | undefined;
  ackedKeys: string[];
  renderKeyByMessageId: ReadonlyMap<string, string>;
  outboxByMessageId: ReadonlyMap<string, StoredOutboxMutation>;
  hasDormantRunningTurn: boolean;
}

export interface CreateOutboxMutationInput {
  userId: string;
  workspaceId: string;
  environmentKey: string;
  conversationId: string;
  projectId?: string;
  kind: "turn" | "main_input";
  request: SerializedSendRequest;
  displayText: string;
  now?: number;
}

export function createOutboxMutation(input: CreateOutboxMutationInput): StoredOutboxMutation {
  const now = input.now ?? Date.now();
  const createdAt = new Date(now).toISOString();
  const key = input.request.idempotencyKey;
  const messageId = `local-msg:${key}`;
  const turnId = `local-turn:${key}`;
  const conversationId = input.conversationId || `draft-conv:${key}`;
  const optimisticMessage: ChatConversationMessage = {
    id: messageId,
    conversationId,
    role: "user",
    text: input.displayText,
    turnId,
    skillReferences: input.request.skillReferences,
    createdAt,
    // 仅在本地 Outbox 视图期携带临时 deliveredAt，确保在消息流立即可见且不误入服务端排队编辑条；
    // 一旦服务端返回权威记录即被原位替换并删除此乐观项。
    deliveredAt: createdAt,
    ...(input.kind === "main_input"
      ? {
          mainInput: {
            id: `local-input:${key}`,
            messageId,
            turnId,
            state: "received",
            createdAt,
            updatedAt: createdAt,
          },
        }
      : {}),
  };
  const optimisticTurn: ChatConversationTurn = {
    id: turnId,
    conversationId,
    workspaceId: input.workspaceId,
    userId: input.userId,
    messageId,
    text: input.displayText,
    status: "queued",
    revision: 0,
    nextEventSequence: 0,
    personalMemorySnapshotId: "",
    personalMemorySnapshotSha256: "",
    requestSha256: "",
    workMode: input.request.workMode,
    createdAt,
    updatedAt: createdAt,
  };
  return {
    idempotencyKey: key,
    clientRenderKey: `render:${key}`,
    scopeKey: `${input.workspaceId}\0${input.environmentKey}`,
    userId: input.userId,
    workspaceId: input.workspaceId,
    environmentKey: input.environmentKey,
    conversationId,
    projectId: input.projectId,
    kind: input.kind,
    expectedTurnId: turnId,
    request: input.request,
    optimisticMessage,
    optimisticTurn,
    status: "local_pending",
    attemptCount: 0,
    nextRetryAt: now,
    createdAt: now,
    updatedAt: now,
  };
}

function findMatchedServerMessage(
  base: ChatConversationDetail,
  item: StoredOutboxMutation,
): ChatConversationMessage | undefined {
  if (item.acceptedMessageId) {
    const byAccepted = base.messages.find((msg) => msg.id === item.acceptedMessageId);
    if (byAccepted) return byAccepted;
  }
  const byTurn = base.turns?.find((turn) => turn.id === item.expectedTurnId);
  if (byTurn) {
    return base.messages.find((msg) => msg.id === byTurn.messageId || msg.turnId === byTurn.id);
  }
  return base.messages.find((msg) => msg.turnId === item.expectedTurnId);
}

function matchesBaseTurn(base: ChatConversationDetail, item: StoredOutboxMutation): boolean {
  if (base.turns?.some((turn) => turn.id === item.expectedTurnId)) return true;
  if (item.acceptedMessageId && base.messages.some((msg) => msg.id === item.acceptedMessageId)) return true;
  return Boolean(findMatchedServerMessage(base, item));
}

export function overlayOutboxOnSnapshot(
  base: ChatConversationDetail | undefined,
  outbox: readonly StoredOutboxMutation[],
  options: {
    cloudStopped: boolean;
    fallbackConversation?: ChatConversation;
  },
): OutboxOverlayResult {
  const renderKeyByMessageId = new Map<string, string>();
  const outboxByMessageId = new Map<string, StoredOutboxMutation>();
  const ackedKeys: string[] = [];

  if (!base && !outbox.length) {
    return {
      detail: undefined,
      ackedKeys,
      renderKeyByMessageId,
      outboxByMessageId,
      hasDormantRunningTurn: false,
    };
  }

  const effectiveBase: ChatConversationDetail = base ?? {
    conversation: options.fallbackConversation ?? {
      id: outbox[0]!.conversationId,
      userId: outbox[0]!.userId,
      workspaceId: outbox[0]!.workspaceId,
      projectId: outbox[0]!.projectId,
      type: outbox[0]!.request.conversationType,
      title: outbox[0]!.optimisticMessage.text.slice(0, 48),
      createdAt: outbox[0]!.optimisticMessage.createdAt,
      updatedAt: outbox[0]!.optimisticMessage.createdAt,
    },
    messages: [],
    turns: [],
    events: [],
  };

  const addedMessages: ChatConversationMessage[] = [];
  const addedTurns: ChatConversationTurn[] = [];
  let hasActiveOutbox = false;

  for (const item of outbox) {
    if (base && matchesBaseTurn(base, item)) {
      ackedKeys.push(item.idempotencyKey);
      const serverMsg = findMatchedServerMessage(base, item);
      if (serverMsg) renderKeyByMessageId.set(serverMsg.id, item.clientRenderKey);
      continue;
    }
    if (item.status !== "failed") hasActiveOutbox = true;
    const message: ChatConversationMessage = {
      ...item.optimisticMessage,
      conversationId: effectiveBase.conversation.id,
    };
    const turn: ChatConversationTurn = {
      ...item.optimisticTurn,
      conversationId: effectiveBase.conversation.id,
      status: item.status === "failed" ? "failed" : "queued",
      failureCode: item.failureCode,
      failureMessage: item.failureMessage,
    };
    addedMessages.push(message);
    addedTurns.push(turn);
    renderKeyByMessageId.set(message.id, item.clientRenderKey);
    outboxByMessageId.set(message.id, item);
  }

  const hasDormantRunningTurn = Boolean(
    options.cloudStopped &&
      !hasActiveOutbox &&
      effectiveBase.turns?.some((turn) => turn.status === "running" || turn.status === "queued"),
  );

  if (!addedMessages.length) {
    return {
      detail: effectiveBase,
      ackedKeys,
      renderKeyByMessageId,
      outboxByMessageId,
      hasDormantRunningTurn,
    };
  }

  const nextMessages = [...effectiveBase.messages, ...addedMessages];
  const nextTurns = [...(effectiveBase.turns ?? []), ...addedTurns];
  const nextHistory = effectiveBase.history
    ? {
        ...effectiveBase.history,
        pageMessageIds: [...effectiveBase.history.pageMessageIds, ...addedMessages.map((msg) => msg.id)],
      }
    : undefined;
  const orderedMessages = nextHistory ? orderedPageMessages(nextMessages, nextHistory.pageMessageIds) : nextMessages;

  return {
    detail: {
      ...effectiveBase,
      messages: orderedMessages,
      turns: nextTurns,
      ...(nextHistory ? { history: nextHistory } : {}),
    },
    ackedKeys,
    renderKeyByMessageId,
    outboxByMessageId,
    hasDormantRunningTurn,
  };
}

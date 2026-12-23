import type { ACPProjection } from "../components/agent-acp-frames";
import { assistantQuestionAnchorTime } from "../components/assistant-creation-questions";
import { anchorWorkflowTasks, type ChatStreamItem } from "./chat-workflow-stream";
import type {
  ChatActionProposal,
  ChatConversationEvent,
  ChatConversationMessage,
  ChatConversationTurn,
} from "./types";

export interface FilterDeliveredTimelineMessagesParams {
  projectMainSelected: boolean;
  messages: readonly ChatConversationMessage[];
  turns?: readonly ChatConversationTurn[];
  events?: readonly ChatConversationEvent[];
}

/**
 * 过滤尚未实际投递的排队/撤回用户消息：
 * - 队列中的消息只在队列区展示，待 `turn.running` / `turn.succeeded` / `agent.acp` 到达或拥有 `deliveredAt` 后再进入正文流；
 * - 对尚未写入 `turns` 的 `turn.accepted`（queued）SSE 事件同样提前抑制闪现。
 */
export function filterDeliveredTimelineMessages({
  projectMainSelected,
  messages,
  turns,
  events,
}: FilterDeliveredTimelineMessagesParams): ChatConversationMessage[] {
  if (projectMainSelected) return [...messages];

  const startedTurnIds = new Set<string>();
  for (const event of events ?? []) {
    if (event.type === "turn.running" || event.type === "turn.succeeded" || event.type === "agent.acp") {
      startedTurnIds.add(event.turnId);
    }
  }

  const knownTurnIds = new Set<string>();
  const undeliveredMessageIds = new Set<string>();
  for (const turn of turns ?? []) {
    knownTurnIds.add(turn.id);
    if (!turn.retrySourceTurnId && !startedTurnIds.has(turn.id) && (turn.status === "queued" || turn.status === "canceled")) {
      undeliveredMessageIds.add(turn.messageId);
    }
  }

  for (const event of events ?? []) {
    if (event.type !== "turn.accepted" || knownTurnIds.has(event.turnId) || startedTurnIds.has(event.turnId)) continue;
    const data = event.data as { status?: unknown; retrySourceTurnId?: unknown; messageId?: unknown; message?: { id?: unknown } } | null;
    if (!data || typeof data !== "object" || data.status !== "queued" || data.retrySourceTurnId) continue;
    const msgId = typeof data.messageId === "string" ? data.messageId : typeof data.message?.id === "string" ? data.message.id : "";
    if (msgId) undeliveredMessageIds.add(msgId);
  }

  return messages.filter((message) => message.role !== "user" || Boolean(message.deliveredAt) || !undeliveredMessageIds.has(message.id));
}

export interface BuildConversationStreamItemsParams {
  isAgentSession: boolean;
  displayMessages: readonly ChatConversationMessage[];
  turnForMessage: ReadonlyMap<string, string>;
  persistedNativeSequences: ReadonlyMap<string, number>;
  internalTurns: ReadonlySet<string>;
  acpProjectionByTurn: ReadonlyMap<string, ACPProjection>;
  acpTurnById: ReadonlyMap<string, ChatConversationTurn>;
  memberNameByTurn: ReadonlyMap<string, string>;
  assistantToolTurnIds: ReadonlySet<string>;
  questionAnchors: ReadonlyArray<{ id: string; turnId: string; createdAt: string }>;
  questionTurnIds: ReadonlySet<string>;
  events?: ChatConversationEvent[];
  proposals: ChatActionProposal[];
  labels: {
    agentExecutionFailed: string;
    agentHasCompleted: string;
    agentIsProcessing: string;
    agentAskedAQuestion: string;
  };
}

function collectLiveAcpAnchors(
  displayMessages: readonly ChatConversationMessage[],
  turnForMessage: ReadonlyMap<string, string>,
  persistedNativeSequences: ReadonlyMap<string, number>,
): Map<string, string> {
  const liveAnchors = new Map<string, string>();
  for (const message of displayMessages) {
    // 重试复用原输入；两遍投影都按当前 Turn 的 messageId 关联选择 ACP 锚点。
    const turnId = turnForMessage.get(message.id) ?? message.turnId;
    if (!turnId || !persistedNativeSequences.has(turnId)) continue;
    if (message.role === "assistant" ? message.nativeSequence === undefined : message.role !== "user" || message.mainInput && message.mainInput.state !== "delivered") {
      continue;
    }
    liveAnchors.set(turnId, message.id);
  }
  return liveAnchors;
}

function resolveAcpText(
  projection: ACPProjection,
  turnStatus: ChatConversationTurn["status"] | undefined,
  labels: BuildConversationStreamItemsParams["labels"],
): string {
  const trimmed = projection.message.trim();
  if (trimmed) return trimmed;
  if (projection.failed) return labels.agentExecutionFailed;
  if (projection.completed || turnStatus === "succeeded") return labels.agentHasCompleted;
  return labels.agentIsProcessing;
}

function messageAnchorMs(message: ChatConversationMessage): number {
  const delivered = message.deliveredAt ? Date.parse(message.deliveredAt) : Number.NaN;
  return Number.isFinite(delivered) ? delivered : Date.parse(message.createdAt);
}

function appendMissingAnchors(
  items: ChatStreamItem[],
  params: BuildConversationStreamItemsParams,
): void {
  const represented = new Set(items.flatMap((item) => (item.kind === "acp" ? [item.turnId] : [])));
  for (const anchor of params.questionAnchors) {
    if (represented.has(anchor.turnId)) continue;
    represented.add(anchor.turnId);
    const anchorMs = Date.parse(anchor.createdAt);
    const index = items.findIndex((item) => item.kind === "message" && messageAnchorMs(item.message) > anchorMs);
    items.splice(index < 0 ? items.length : index, 0, {
      kind: "acp",
      id: `acp:${anchor.turnId}`,
      turnId: anchor.turnId,
      text: params.labels.agentAskedAQuestion,
      navigable: false,
    });
  }
  for (const projection of params.acpProjectionByTurn.values()) {
    if (!params.internalTurns.has(projection.turnId) || represented.has(projection.turnId) || !projection.permissions.length) continue;
    represented.add(projection.turnId);
    items.push({ kind: "acp", id: `acp:${projection.turnId}`, turnId: projection.turnId, text: params.labels.agentAskedAQuestion, navigable: false });
  }
  if (!params.isAgentSession && params.questionTurnIds.size > 0) {
    const representedTools = new Set(items.flatMap((item) => (item.kind === "assistant-tool" ? [item.turnId] : [])));
    for (const turnId of params.questionTurnIds) {
      if (representedTools.has(turnId)) continue;
      representedTools.add(turnId);
      const anchorTime = assistantQuestionAnchorTime(params.events, turnId, params.acpTurnById.get(turnId)?.createdAt);
      const index = items.findIndex((item) => item.kind === "message" && messageAnchorMs(item.message) > anchorTime);
      items.splice(index < 0 ? items.length : index, 0, { kind: "assistant-tool", id: `assistant-tool:${turnId}`, turnId });
    }
  }
}

/** 将已过滤的持久消息、ACP 实时过程锚点、助手工具活动与提案任务卡统一归并成有序流。 */
export function buildConversationStreamItems(params: BuildConversationStreamItemsParams) {
  const liveAnchors = collectLiveAcpAnchors(params.displayMessages, params.turnForMessage, params.persistedNativeSequences);
  const items: ChatStreamItem[] = params.displayMessages.flatMap((message) => {
    const associatedTurnId = params.turnForMessage.get(message.id);
    const messageTurnId = associatedTurnId ?? message.turnId;
    const turnId = !params.isAgentSession
      ? undefined
      : messageTurnId && liveAnchors.has(messageTurnId)
        ? liveAnchors.get(messageTurnId) === message.id
          ? messageTurnId
          : undefined
        : associatedTurnId;
    const entry: ChatStreamItem[] = [{ kind: "message", message }];
    const projection = turnId ? params.acpProjectionByTurn.get(turnId) : undefined;
    if (turnId && projection && (projection.thoughts || projection.items.length || projection.completed || projection.failed || projection.authorizationRequired)) {
      entry.push({
        kind: "acp",
        id: `acp:${turnId}`,
        turnId,
        text: resolveAcpText(projection, params.acpTurnById.get(turnId)?.status, params.labels),
        navigable: !params.memberNameByTurn.has(turnId) && Boolean(projection.message.trim()),
      });
    }
    if (!params.isAgentSession && message.role === "user") {
      for (const turn of params.acpTurnById.values()) {
        if (turn.messageId === message.id && params.assistantToolTurnIds.has(turn.id)) {
          entry.push({ kind: "assistant-tool", id: `assistant-tool:${turn.id}`, turnId: turn.id });
        }
      }
    }
    return entry;
  });

  appendMissingAnchors(items, params);
  return params.isAgentSession ? anchorWorkflowTasks(items, params.proposals, params.turnForMessage) : items;
}

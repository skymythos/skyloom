import type { ChatConversationMessage, ChatConversationTurn } from "./types";

/** 显式消息优先；轮次只在同会话内解析，优先其交付消息，缺失时不猜测邻近消息。 */
export function sourceMessageId(conversationId: string, messages: ChatConversationMessage[], turns: ChatConversationTurn[], query: URLSearchParams, presentation?: { messageIds: string[]; turnAnchors: Array<{ id: string; turnId: string }> }): string | undefined {
  const visible = new Set(presentation?.messageIds ?? messages.map(item => item.id));
  const turnAnchor = (turnId?: string) => presentation?.turnAnchors.find(item => item.turnId === turnId)?.id;
  const message = query.get("message");
  if (message) {
    const source = messages.find(item => item.id === message && item.conversationId === conversationId);
    if (!source) return undefined;
    if (visible.has(source.id)) return source.id;
    const latestForMessage = turns.filter(item => item.conversationId === conversationId && item.messageId === source.id).at(-1)?.id;
    // ACP 已将原始回复折叠进同一轮次的消息轴；只定位其实际呈现锚点。
    return turnAnchor(latestForMessage) ?? turnAnchor(source.turnId);
  }
  const turnId = query.get("turn");
  if (!turnId) return undefined;
  const turn = turns.find(item => item.id === turnId && item.conversationId === conversationId);
  if (!turn) return undefined;
  const delivered = messages.filter(item => item.conversationId === conversationId && item.turnId === turnId && item.role !== "user" && visible.has(item.id)).at(-1);
  return delivered?.id ?? turnAnchor(turnId) ?? messages.find(item => item.id === turn.messageId && item.conversationId === conversationId && visible.has(item.id))?.id;
}

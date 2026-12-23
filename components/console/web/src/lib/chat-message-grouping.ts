import type { ChatConversationMessage } from "./types";

/** 仅合并相邻、同发送身份且两分钟内的普通消息；执行卡与上下文分界由宿主断开。 */
export function continuesChatMessage(message: ChatConversationMessage, previous?: ChatConversationMessage) {
  if (!previous || message.role === "system" || message.role !== previous.role || message.action !== previous.action) return false;
  if (message.sender?.agentAssetId !== previous.sender?.agentAssetId || message.sender?.sessionId !== previous.sender?.sessionId) return false;
  const elapsed = Date.parse(message.createdAt) - Date.parse(previous.createdAt);
  return Number.isFinite(elapsed) && elapsed >= 0 && elapsed <= 120_000;
}

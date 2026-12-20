import type { ChatConversationDetail } from "./types";

/** 最新成功轮次且所有输入已确认时才预测；暂停队列里的旧请求仍是待处理工作。 */
export function composerPredictionTurn(detail?: ChatConversationDetail) {
  const turn = detail?.turns?.at(-1);
  if (!detail || !turn || turn.status !== "succeeded" || !turn.revision || detail.conversation.type !== "agent_session") return;
  if (detail.conversation.runningTurnCount || detail.queue?.paused || detail.queue?.editingTurnId) return;
  if (detail.turns?.some(item => item.status === "running" || item.status === "queued")) return;
  if (detail.messages.some(message => message.mainInput && ["received", "accepted", "unknown"].includes(message.mainInput.state))) return;
  return turn;
}

/** 内容版本与清理边界变化立即使前端旧预测失效，不把正文保存在请求键中。 */
export function composerPredictionContext(detail?: ChatConversationDetail) {
  return JSON.stringify([
    detail?.conversation.contextStartAt,
    detail?.turns?.length,
    detail?.messages.length,
    detail?.messages.slice(-8).map(message => [message.id, message.contentRevision ?? 0, message.text.length, message.mainInput?.state]),
  ]);
}

import type { ChatConversationType } from "./types";

export function chatDraftKey(workspaceId: string, environmentScope: string, projectId: string, conversationId: string, conversationType: ChatConversationType): string {
  return `${workspaceId}\u0000environment:${environmentScope}\u0000project:${projectId || "none"}\u0000${conversationId ? `conversation:${conversationId}` : `new:${conversationType}`}`;
}

/** 切换协作目标时合并两端草稿；员工上下文不拥有正文，不能覆盖目标会话已有输入。 */
export function transferChatDraft(drafts: Record<string, string>, source: string, target: string): Record<string, string> {
  if (source === target || !drafts[source]) return drafts;
  const incoming = drafts[source];
  const existing = drafts[target];
  const next = { ...drafts, [target]: !existing || existing === incoming ? incoming : `${existing}\n\n${incoming}` };
  delete next[source];
  return next;
}

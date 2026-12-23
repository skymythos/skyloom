import type { ChatActionProposal, ChatConversationMessage } from "./types";

export type ChatStreamItem =
  | { kind: "message"; message: ChatConversationMessage }
  | { kind: "acp"; id: string; turnId: string; text: string; navigable: boolean }
  | { kind: "assistant-tool"; id: string; turnId: string };

type WorkflowStreamItem = ChatStreamItem | { kind: "task"; id: string; taskId: string };

// Task 的状态可刷新，但位置属于创建提案的轮次。例：turn A 创建的任务
// 始终位于 A 的正文/ACP 后、后续 turn B 前；缺失原轮次时按 createdAt 插入，
// 绝不使用 updatedAt 将旧任务推到末尾。同一 Task 的重复回执只保留最早来源。
export function anchorWorkflowTasks(
  items: ChatStreamItem[],
  proposals: ChatActionProposal[],
  turnForMessage: ReadonlyMap<string, string>,
): WorkflowStreamItem[] {
  const slots = new Map<number, WorkflowStreamItem[]>();
  const seen = new Set<string>();
  const lastItemByTurn = new Map<string, number>();
  items.forEach((item, index) => {
    const turnId = item.kind === "message" ? item.message.turnId || turnForMessage.get(item.message.id) : item.turnId;
    if (turnId) lastItemByTurn.set(turnId, index);
  });
  for (const proposal of [...proposals].sort((a, b) => Date.parse(a.createdAt) - Date.parse(b.createdAt) || a.id.localeCompare(b.id))) {
    if (proposal.kind !== "task.create" || proposal.result?.resourceKind !== "task") continue;
    const taskId = proposal.result.resourceId;
    if (!taskId || seen.has(taskId)) continue;
    seen.add(taskId);
    const lastInTurn = lastItemByTurn.get(proposal.turnId) ?? -1;
    const nextMessage = lastInTurn < 0 ? items.findIndex((item) => item.kind === "message" && Date.parse(item.message.createdAt) > Date.parse(proposal.createdAt)) : -1;
    const slot = lastInTurn >= 0 ? lastInTurn + 1 : nextMessage >= 0 ? nextMessage : items.length;
    const bucket = slots.get(slot) ?? [];
    bucket.push({ kind: "task", id: `task:${taskId}`, taskId });
    slots.set(slot, bucket);
  }
  return items.flatMap<WorkflowStreamItem>((item, index) => [...(slots.get(index) ?? []), item]).concat(slots.get(items.length) ?? []);
}

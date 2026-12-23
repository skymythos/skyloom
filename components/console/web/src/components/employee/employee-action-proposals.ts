import type { ChatActionProposal } from "../../lib/types";

/** 同一草稿只呈现最新建议；独立创建入口按轮次保留，已创建资源与拒绝记录不合并。 */
export function visibleEmployeeActionProposals(proposals: ChatActionProposal[], sourceDraftId: (turnId: string) => string | undefined) {
  const latest = new Map<string, ChatActionProposal>();
  const group = (proposal: ChatActionProposal) => proposal.kind === "employee.create"
    ? JSON.stringify([proposal.conversationId, sourceDraftId(proposal.turnId) || proposal.turnId]) : undefined;
  for (const proposal of proposals) {
    const key = group(proposal);
    if (key === undefined) continue;
    const previous = latest.get(key);
    const createdAt = Date.parse(proposal.createdAt) || 0;
    const previousCreatedAt = Date.parse(previous?.createdAt ?? "") || 0;
    if (!previous || createdAt >= previousCreatedAt) latest.set(key, proposal);
  }
  return proposals.filter(proposal => {
    const key = group(proposal);
    const recorded = proposal.status === "rejected" || proposal.status === "applied" && proposal.result?.resourceKind !== "employee_draft";
    return recorded || key === undefined || latest.get(key) === proposal;
  });
}

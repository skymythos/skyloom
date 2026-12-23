import { getRoleRuns } from "./role-runs";

export interface CollaborationRunSummary {
  id: string;
  state: string;
  revision: number;
  contractVersion?: number;
  requirementRevision?: number;
}

export function activeCollaborationRun(runs: CollaborationRunSummary[]) {
  return runs.find((run) => run.state === "active" || run.state === "cancelling");
}

export async function listCollaborationRuns(workspaceId: string, conversationId: string): Promise<CollaborationRunSummary[]> {
  const data = await getRoleRuns({ workspaceId, conversationId });
  return Array.isArray(data) ? data : [];
}

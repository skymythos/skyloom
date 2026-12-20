export interface ArchivedConversation {
  version: 1;
  taskId: string;
  workspaceId: string;
  executionGeneration: number;
  exportedAt: string;
  throughSequence: number;
  complete: boolean;
  messages: Array<{
    id: string;
    sequence: number;
    role: string;
    workNodeId?: string;
    sessionId?: string;
    attempt?: number;
    executionGeneration: number;
    text?: string;
    content?: import("./chat-message-content").ChatContentPart[];
    contentRevision?: number;
    at: string;
  }>;
}

export interface TaskConversationArchive {
  status: "not_started" | "pending" | "failed" | "unavailable" | "ready";
  snapshotId?: string;
  sha256?: string;
  document?: ArchivedConversation;
}

/** 只读取当前 Workspace 授权的 Task 对话归档，不从正在运行的事件流推断归档完成。 */
export async function getTaskConversationArchive(workspaceId: string, taskId: string, metadataOnly = false): Promise<TaskConversationArchive> {
  const response = await taskConversationArchive({ workspaceId, taskId, ...(metadataOnly ? { metadataOnly: true } : {}) });
  return response.data as TaskConversationArchive;
}

export function downloadTaskConversationArchive(document: ArchivedConversation) {
  const blob = new Blob([JSON.stringify(document, null, 2)], { type: "application/json" });
  const url = URL.createObjectURL(blob);
  const anchor = window.document.createElement("a");
  anchor.href = url;
  anchor.download = `${document.taskId}-conversation.json`;
  window.document.body.append(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 0);
}
import { taskConversationArchive } from "../api/generated/task-runtime/task-runtime";

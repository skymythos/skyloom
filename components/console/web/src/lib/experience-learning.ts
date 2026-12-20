export interface LearningTarget { workspaceId: string; scope: "task"; scopeId: string; }

/** 仅重试 Task 已失败的经验贡献；命令身份由调用方固定到一次点击。 */
export async function retryTaskLearningCapture(workspaceId: string, taskId: string, idempotencyKey: string): Promise<unknown> {
  const response = await taskLearningRetry({ workspaceId, taskId }, { headers: { "Idempotency-Key": idempotencyKey } });
  return response.data;
}
import { taskLearningRetry } from "../api/generated/task-runtime/task-runtime";

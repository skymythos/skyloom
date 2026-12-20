import type { QueryClient } from "@tanstack/react-query";
import { listTaskQuestions } from "./http-api";
import type { TaskUserQuestion } from "./types";

export const taskQuestionsKey = (workspaceId: string, taskId: string) => ["task-questions", workspaceId, taskId] as const;

export function mergeQuestions(current: TaskUserQuestion[] | undefined, incoming: TaskUserQuestion[]): TaskUserQuestion[] {
  const byId = new Map((current ?? []).map((question) => [question.id, question]));
  for (const question of incoming) {
    const old = byId.get(question.id);
    if (!old || question.revision >= old.revision) byId.set(question.id, question);
  }
  return [...byId.values()];
}

/** 多个入口共用同一 Query 时始终保留真实读取函数；完成读取后再与最新缓存按 revision 合并。 */
export async function loadTaskQuestions(queryClient: QueryClient, workspaceId: string, taskId: string): Promise<TaskUserQuestion[]> {
  const latest = await listTaskQuestions(workspaceId, taskId);
  return mergeQuestions(queryClient.getQueryData(taskQuestionsKey(workspaceId, taskId)), latest);
}

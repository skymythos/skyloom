import type { ChatProjectThread } from "./chat-projects";
import { ApiClientError, isResourceAccessError } from "./errors";
import { getChatConversation } from "../lib/http-api";
import { HTTPClientError } from "../lib/http-error";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import { collectPublishedThreadPullRequests, collectThreadPullRequests, mergeProjectPullRequests, type ProjectPullRequest } from "../lib/project-pull-requests";

interface ProjectPullRequestInput {
  workspaceId: string;
  projectId: string;
  threads: ChatProjectThread[];
  environment: ExecutionEnvironment;
}

async function readThreadPullRequests(input: ProjectPullRequestInput, thread: ChatProjectThread) {
  const { conversation, messages, events = [] } = await getChatConversation(input.workspaceId, thread.id, input.environment).catch(error => {
    if (error instanceof HTTPClientError) throw new ApiClientError(error.status, error.code, error.message, error.data, { cause: error });
    throw error;
  });
  const identityMatches = thread.kind === "discussion"
    ? !conversation.threadId && conversation.projectRole !== "main"
    : conversation.threadId === thread.id && conversation.parentConversationId === thread.parentConversationId;
  if (conversation.id !== thread.id || conversation.workspaceId !== input.workspaceId
    || conversation.projectId !== input.projectId || !identityMatches) {
    throw new ApiClientError(502, "chat.thread_scope_mismatch", "Thread conversation identity mismatch", null);
  }
  return mergeProjectPullRequests([
    collectPublishedThreadPullRequests(thread.id, events),
    collectThreadPullRequests(thread.id, messages.filter(message => message.conversationId === thread.id)),
  ]);
}

/** 复用鉴权后的持久会话读取；并发上限为 4，归档 Thread 同样保留来源。权限失效不能伪装成空列表。 */
export async function listProjectPullRequests(input: ProjectPullRequestInput): Promise<{
  items: ProjectPullRequest[]; failedThreadIds: string[];
}> {
  const threads = [...new Map(input.threads.map(thread => [thread.id, thread])).values()];
  if (threads.some(thread => thread.workspaceId !== input.workspaceId || thread.projectId !== input.projectId)) {
    throw new ApiClientError(502, "chat.thread_scope_mismatch", "Thread does not belong to project", null);
  }
  const groups: ProjectPullRequest[][] = [];
  const failedThreadIds: string[] = [];
  for (let offset = 0; offset < threads.length; offset += 4) {
    const batch = threads.slice(offset, offset + 4);
    const results = await Promise.allSettled(batch.map(thread => readThreadPullRequests(input, thread)));
    results.forEach((result, index) => {
      if (result.status === "fulfilled") groups.push(result.value);
      else if (isResourceAccessError(result.reason)) throw result.reason;
      else failedThreadIds.push(batch[index].id);
    });
  }
  return { items: mergeProjectPullRequests(groups), failedThreadIds };
}

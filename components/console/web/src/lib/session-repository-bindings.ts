import type { ChatProject, ChatProjectThread } from "../api/chat-projects";
import type { ChatConversation, ChatRepositoryBinding } from "./types";

/** 会话摘要遵循真实归属；Thread 只展示自己继承且尚未解除关联的仓库。 */
export function sessionRepositoryBindings(conversation?: ChatConversation, project?: ChatProject, thread?: ChatProjectThread): ChatRepositoryBinding[] {
  if (!conversation) return [];
  if (!conversation.projectId) return conversation.repositories ?? [];
  if (!project || project.id !== conversation.projectId || conversation.threadId && !thread) return [];
  return (project.repositories ?? []).filter(binding => Boolean(binding.directory)
    && !project.detachedRepositories?.includes(binding.directory!)
    && (!thread || thread.repositories.some(repository => repository.path === binding.directory)));
}

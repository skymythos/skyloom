import { useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "./console-state-provider";
import { bindChatProjectMain, listChatProjects, type ChatProject } from "../api/chat-projects";
import { getChatConversation, listChatConversations, prepareChatConversation } from "../lib/http-api";
import { ApiClientError } from "../api/errors";
import { LocalizedError } from "../lib/i18n-errors";
import { chatQueryKey, executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";

export function hasConfiguredProjectRepositories(project?: ChatProject): boolean {
  if (!project?.repositories?.length) return false;
  const detached = project.detachedRepositories ?? [];
  return project.repositories.some(binding => !binding.directory || !detached.includes(binding.directory));
}

type ScopeGuard = () => void;
const keepScope: ScopeGuard = () => {};

async function bindMain(workspaceId: string, projectId: string, conversationId: string, environment: ExecutionEnvironment, guard: ScopeGuard) {
  guard();
  try {
    const project = await bindChatProjectMain({ workspaceId, projectId, conversationId, idempotencyKey: `project-main:${projectId}:${conversationId}` });
    guard();
    return project.mainConversationId!;
  } catch (error) {
    guard();
    if (!(error instanceof ApiClientError) || error.status !== 409) throw error;
    const current = (await listChatProjects(workspaceId, environment)).items.find(project => project.id === projectId);
    guard();
    if (!current?.mainConversationId) throw error;
    return current.mainConversationId;
  }
}

export async function readProjectMainId(workspaceId: string, project: ChatProject, environment: ExecutionEnvironment, guard: ScopeGuard = keepScope) {
  guard();
  if (project.mainConversationId) return project.mainConversationId;
  const conversations = await listChatConversations(workspaceId, "agent_session");
  guard();
  const existing = conversations.filter(conversation => conversation.projectId === project.id && !conversation.threadId && !conversation.parentConversationId && conversation.projectRole !== "discussion")
    .sort((left, right) => left.createdAt.localeCompare(right.createdAt) || left.id.localeCompare(right.id))[0];
  return existing ? bindMain(workspaceId, project.id, existing.id, environment, guard) : null;
}

export async function prepareProjectMainConversation(workspaceId: string, projectId: string, environment: ExecutionEnvironment, guard: ScopeGuard = keepScope, actionMode?: import("../lib/types").AgentActionMode) {
  guard();
  const project = (await listChatProjects(workspaceId, environment)).items.find(item => item.id === projectId);
  guard();
  if (!project || project.archived) throw new LocalizedError("chat.threadWorkspace.mainFailed");
  const existing = await readProjectMainId(workspaceId, project, environment, guard);
  guard();
  if (existing) { const detail = await getChatConversation(workspaceId, existing, environment); guard(); return detail; }
  const prepared = actionMode
    ? await prepareChatConversation(workspaceId, `project-main:${projectId}`, "pi", projectId, environment, undefined, "main", undefined, actionMode)
    : await prepareChatConversation(workspaceId, `project-main:${projectId}`, "pi", projectId, environment, undefined, "main");
  guard();
  const id = await bindMain(workspaceId, projectId, prepared.conversation.id, environment, guard);
  guard();
  const detail = id === prepared.conversation.id ? prepared : await getChatConversation(workspaceId, id, environment);
  guard();
  return detail;
}

export function useProjectMainConversation(workspaceId: string, project: ChatProject | undefined, conversationId: string, environment: ExecutionEnvironment, hasAssociatedRepositories = false) {
  const client = useQueryClient();
  const environmentKey = executionEnvironmentKey(environment);
  const shouldPrepare = hasConfiguredProjectRepositories(project) || hasAssociatedRepositories;
  return useQuery({
    queryKey: ["chat-project-main", workspaceId, environmentKey, project?.id, project?.mainConversationId, project?.revision, ...(shouldPrepare ? [true] : [])],
    queryFn: async ({ signal }) => {
      const guard = () => signal.throwIfAborted();
      let id = await readProjectMainId(workspaceId, project!, environment, guard);
      // 已关联资源的项目必须进入主会话准备；空项目仍保留未创建会话的入口。
      if (!id && shouldPrepare) {
        const detail = await prepareProjectMainConversation(workspaceId, project!.id, environment, guard);
        client.setQueryData(chatQueryKey(workspaceId, detail.conversation.id, environmentKey), detail);
        id = detail.conversation.id;
      }
      if (id && !project?.mainConversationId) void client.invalidateQueries({ queryKey: ["chat-projects", workspaceId] });
      return id;
    },
    enabled: Boolean(project && !project.archived && !conversationId),
    retry: false,
    staleTime: 15_000,
  });
}

import { listGroupChats } from "../lib/groupchat-api";
import { LocalizedError } from "../lib/i18n-errors";
import type { GroupChat } from "../store/groupchat-store";
import { createChatProject, type ChatProject } from "../api/chat-projects";
import { prepareChatConversation, renameChatConversation } from "../lib/http-api";
import { runWithCloudSandboxWake } from "../lib/seamless-sandbox-send";
import type { ChatConversationDetail, ChatLocalDirectoryBinding } from "../lib/types";
import type { GitRepositoryDraft } from "./git-repositories-editor";
import { repositoryDirectory, repositoryDirectoryIssue } from "./repository-directory";

export type CreationScene = "project" | "repositories" | "single" | "group";
export type CreationDraft = { targetId: string; name: string; title: string; repositories: GitRepositoryDraft[]; localDirectories?: ChatLocalDirectoryBinding[] };
export type CreationTarget = { href: string; project?: ChatProject; conversation?: ChatConversationDetail };
export type CreationCommand = {
  workspaceId: string; scene: Exclude<CreationScene, "group">; draft: CreationDraft; project?: ChatProject;
  commandKey: (operation: string, payload: unknown) => string; created: Map<string, ChatProject>; guard: () => void;
};
const environment = { kind: "cloud" } as const;

/** 项目创建只落独立资源；会话场景准备失败后重试，复用已成功的资源与命令身份。 */
export async function createSessionTarget(input: CreationCommand): Promise<CreationTarget> {
  input.guard();
  const repositories = bindings(input.draft.repositories);
  const project = input.scene === "single" ? undefined : await creationProject(input);
  input.guard();
  if (input.scene === "project") {
    const params = new URLSearchParams({ mode: "agent", project: project!.id });
    if (project!.mainConversationId) params.set("conversation", project!.mainConversationId);
    return { project, href: `/w/${encodeURIComponent(input.workspaceId)}/chat?${params}` };
  }
  const title = input.draft.title.trim();
  const localDirectories = input.scene === "single" && input.draft.localDirectories?.length ? input.draft.localDirectories : undefined;
  const payload = { workspaceId: input.workspaceId, projectId: project?.id, repositories, ...(localDirectories ? { localDirectories } : {}) };
  const conversation = await runWithCloudSandboxWake(
    () => (localDirectories
      ? prepareChatConversation(input.workspaceId, input.commandKey("conversation", payload), undefined, project?.id, environment, payload.repositories, undefined, localDirectories)
      : prepareChatConversation(input.workspaceId, input.commandKey("conversation", payload), undefined, project?.id, environment, input.scene === "single" ? payload.repositories : undefined)),
    { environment, workspaceId: input.workspaceId },
  );
  input.guard();
  if (title) {
    conversation.conversation = await renameChatConversation(input.workspaceId, conversation.conversation.id, title, environment);
    input.guard();
  }
  const params = new URLSearchParams({ mode: "agent", conversation: conversation.conversation.id });
  if (project) params.set("project", project.id);
  return { project, conversation, href: `/w/${encodeURIComponent(input.workspaceId)}/chat?${params}` };
}

async function creationProject(input: CreationCommand) {
  if (input.project) return input.project;
  const localDirectories = input.draft.localDirectories?.length ? input.draft.localDirectories : undefined;
  const payload = { workspaceId: input.workspaceId, kind: input.scene === "project" ? "project" as const : "repository" as const, name: input.draft.name.trim(), repositories: bindings(input.draft.repositories), ...(localDirectories ? { localDirectories } : {}) };
  const key = input.commandKey("project", payload);
  const previous = input.created.get(key);
  if (previous) return previous;
  input.guard();
  const project = await createChatProject({ ...payload, idempotencyKey: key });
  input.created.set(key, project);
  return project;
}

function bindings(repositories: GitRepositoryDraft[]) {
  return repositories.map(row => {
    const issue = repositoryDirectoryIssue(row.directoryName ?? repositoryDirectory(row.repository.trim()));
    if (issue) throw new LocalizedError(issue);
    return { connectorId: row.connectorId, repositoryUrl: row.repository.trim(), ...(row.directoryName !== undefined ? { directoryName: row.directoryName } : {}) };
  });
}

/** 群选择读取完整分页；不把第一页当作全部可关联群。 */
export async function loadCreationGroups(signal: AbortSignal) {
  const items: GroupChat[] = [];
  let maxPages = 1;
  for (let page = 1; ; page += 1) {
    const next = await listGroupChats({ page, size: 100 }, signal);
    if (page === 1) maxPages = Math.max(1, Math.ceil(next.total / 100));
    items.push(...next.items);
    if (items.length >= next.total) return { items, total: items.length };
    if (!next.items.length || page >= maxPages) throw new LocalizedError("chat.creation.groupsFailed");
  }
}

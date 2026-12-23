import type { QueryKey } from "@tanstack/react-query";

export const stateTopics = ["environment.personal", "chat.projects", "chat.conversations", "chat.threads", "chat.roles", "tasks.summary", "serverless.functions"] as const;
export type StateTopic = typeof stateTopics[number];
export type StateMode = "notification" | "legacy";
export type StateScope = { userId: string; workspaceId: string };

/** 个人环境归 User 所有；Workspace 切换仍复用同一份权威快照。 */
export const personalEnvironmentKey = (userId: string) => ["personal-development-environment", userId] as const;

const prefixes: Record<string, StateTopic> = {
  "personal-development-environment": "environment.personal",
  "chat-projects": "chat.projects",
  "chat-conversations": "chat.conversations",
  chat: "chat.conversations",
  "chat-project-main": "chat.projects",
  "chat-project-workbench": "chat.threads",
  "chat-project-dispatches": "chat.threads",
  "chat-project-threads": "chat.threads",
  "chat-project-thread": "chat.threads",
  "chat-role-agents": "chat.roles",
  "chat-work": "chat.roles",
  tasks: "tasks.summary",
  task: "tasks.summary",
};
export function queryTopic(key: QueryKey): StateTopic | undefined {
  if (key[0] === "runtime-inventory" && key[1] === "cloud") return "environment.personal";
  if (key[0] === "serverless" && key[2] === "functions") return "serverless.functions";
  return prefixes[String(key[0])];
}
export function userScopedTopic(topic: StateTopic) {
  return topic === "environment.personal";
}
export function isInboxQuery(key: QueryKey) {
  return key[0] === "coordination-inbox" || key[0] === "inbox-following";
}
/** 列表始终按 topic 失效，避免创建/删除使尚未包含该 ID 的筛选页漏刷新。 */
export function matchesScope(key: QueryKey, scope: StateScope) {
  if (isInboxQuery(key)) return key[1] === scope.userId && key[2] === scope.workspaceId;
  const topic = queryTopic(key);
  if (!topic) return false;
  if (topic === "environment.personal") return key[1] === scope.userId;
  return key[1] === scope.workspaceId;
}

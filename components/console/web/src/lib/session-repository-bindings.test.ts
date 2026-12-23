import { describe, expect, it } from "vitest";
import type { ChatProject, ChatProjectThread } from "../api/chat-projects";
import type { ChatConversation } from "./types";
import { sessionRepositoryBindings } from "./session-repository-bindings";

const repository = { connectorId: "git", repositoryUrl: "https://github.com/team/app.git", directory: "repo-app" };
const conversation = { id: "single", repositories: [repository] } as ChatConversation;
const project = { id: "project", repositories: [repository, { ...repository, directory: "repo-other" }] } as ChatProject;

describe("会话仓库摘要归属", () => {
  it("Single 保留自己的关联，无会话时不显示其他资源", () => {
    expect(sessionRepositoryBindings(conversation, project)).toEqual([repository]);
    expect(sessionRepositoryBindings(undefined, project)).toEqual([]);
  });
  it("项目与 Repositories 会话继承当前资源，解除关联后不再展示", () => {
    const target = { ...conversation, projectId: project.id, repositories: undefined };
    expect(sessionRepositoryBindings(target, project)).toEqual(project.repositories);
    expect(sessionRepositoryBindings(target, { ...project, detachedRepositories: [repository.directory] })).toEqual([project.repositories![1]]);
  });
  it("线程只显示实际继承目录，加载未知和错项目均不推测关联", () => {
    const target = { ...conversation, projectId: project.id, threadId: "thread" };
    const thread = { id: "thread", repositories: [{ path: repository.directory, name: "app" }] } as ChatProjectThread;
    expect(sessionRepositoryBindings(target, project, thread)).toEqual([repository]);
    expect(sessionRepositoryBindings(target, project)).toEqual([]);
    expect(sessionRepositoryBindings(target, { ...project, id: "other" }, thread)).toEqual([]);
    expect(sessionRepositoryBindings(target)).toEqual([]);
  });
});

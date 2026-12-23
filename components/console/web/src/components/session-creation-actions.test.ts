import { beforeEach, expect, it, vi } from "vitest";
import { createSessionTarget, type CreationCommand } from "./session-creation-actions";
import { createChatProject } from "../api/chat-projects";
import { prepareChatConversation } from "../lib/http-api";

vi.mock("../api/chat-projects", () => ({ createChatProject: vi.fn() }));
vi.mock("../lib/http-api", () => ({ prepareChatConversation: vi.fn(), renameChatConversation: vi.fn() }));
vi.mock("../lib/groupchat-api", () => ({ listGroupChats: vi.fn() }));
beforeEach(() => vi.clearAllMocks());

it.each(["single", "project"] as const)("%s 命令边界再次拒绝非法目录，不能先写入项目", async scene => {
  const command: CreationCommand = { workspaceId: "workspace", scene, draft: { targetId: "__new__", name: "项目", title: "", repositories: [{ id: "repo", connectorId: "github", repository: "https://github.com/Owner/Repo.git", directoryName: "../escape" }] }, commandKey: () => "stable-key", created: new Map(), guard: vi.fn() };
  await expect(createSessionTarget(command)).rejects.toHaveProperty("messageKey", "gitRepositories.directory.error.path");
  expect(createChatProject).not.toHaveBeenCalled(); expect(prepareChatConversation).not.toHaveBeenCalled();
});

it("独立项目返回主入口且不准备或绑定会话，重试复用已创建项目", async () => {
  const project = { id: "project-id", name: "项目" } as Awaited<ReturnType<typeof createChatProject>>;
  vi.mocked(createChatProject).mockResolvedValue(project);
  const command: CreationCommand = { workspaceId: "workspace", scene: "project", draft: { targetId: "__new__", name: "项目", title: "不应命名会话", repositories: [] }, commandKey: () => "stable-key", created: new Map(), guard: vi.fn() };
  const target = await createSessionTarget(command);
  expect(target).toEqual({ project, href: "/w/workspace/chat?mode=agent&project=project-id" });
  expect(await createSessionTarget(command)).toEqual(target);
  expect(createChatProject).toHaveBeenCalledOnce();
  expect(prepareChatConversation).not.toHaveBeenCalled();
});

it("创建项目和独立会话时透传本机授权目录 localDirectories", async () => {
  const localDirectories = [{ id: "ws-loop", path: "/Users/alice/Github/LoopForge", label: "LoopForge", branch: "main" }];
  const project = { id: "proj-local", name: "本地项目", localDirectories } as Awaited<ReturnType<typeof createChatProject>>;
  vi.mocked(createChatProject).mockResolvedValue(project);
  await createSessionTarget({
    workspaceId: "workspace",
    scene: "project",
    draft: { targetId: "__new__", name: "本地项目", title: "", repositories: [], localDirectories },
    commandKey: () => "proj-local-key",
    created: new Map(),
    guard: vi.fn(),
  });
  expect(createChatProject).toHaveBeenCalledWith(expect.objectContaining({ localDirectories }));

  vi.mocked(prepareChatConversation).mockResolvedValue({ conversation: { id: "conv-local" } } as never);
  await createSessionTarget({
    workspaceId: "workspace",
    scene: "single",
    draft: { targetId: "__new__", name: "", title: "", repositories: [], localDirectories },
    commandKey: () => "single-local-key",
    created: new Map(),
    guard: vi.fn(),
  });
  expect(prepareChatConversation).toHaveBeenCalledWith(
    "workspace",
    "single-local-key",
    undefined,
    undefined,
    { kind: "cloud" },
    [],
    undefined,
    localDirectories,
  );
});

import { afterEach, expect, it, vi } from "vitest";
import { importChatConversation } from "../api/chat-import";
import { createChatProject, updateChatProject } from "../api/chat-projects";
import { createMarketplaceAssetDraft, saveMarketplaceAssetDraft, uploadSkillDraftArchive } from "./http-api";
import { importLocalAsset, importLocalSession, mergeLocalInstructions, saveProjectInstructions, type AssetImportProgress } from "./skybot-import";
import type { LocalImportItem } from "./skybot-import-package";
import type { ChatConversationDetail, MarketplaceAsset, SkillDraftView } from "./types";

vi.mock("../api/chat-import", () => ({
  importChatConversation: vi.fn(),
}));
vi.mock("./http-api", () => ({
  createMarketplaceAssetDraft: vi.fn(),
  saveMarketplaceAssetDraft: vi.fn(),
  uploadSkillDraftArchive: vi.fn(),
}));
vi.mock("../api/chat-projects", () => ({
  createChatProject: vi.fn(),
  updateChatProject: vi.fn(),
}));
afterEach(() => vi.resetAllMocks());

const asset = { id: "asset", revision: 1 } as MarketplaceAsset;
const skillDraft = { capabilityId: "workspace_private:workspace-a:skill:review", name: "review", displayName: "review", scope: "workspace_private", revision: 1, source: { type: "zip" }, files: [] } as SkillDraftView;
const skill = { kind: "skill", source: "codex", id: "source", name: "review", archiveBase64: "c2tpbGw=" } as const;
const mcp = { kind: "mcp", source: "claude", id: "source", name: "notes", mcp: { transport: "http", url: "https://example.test/mcp" } } as const satisfies LocalImportItem;
const current = () => undefined;

it("Skill 导入走工作区 Skill ZIP 接口并在明确 5xx 后换新幂等键重试", async () => {
  const progress: AssetImportProgress = {};
  const failure = { status: 503, code: "capability.skill_draft.unavailable" };
  vi.mocked(uploadSkillDraftArchive).mockRejectedValueOnce(failure).mockResolvedValueOnce(skillDraft);
  await expect(importLocalAsset(skill, "workspace-a", progress, current, undefined, "Alice")).rejects.toBe(failure);
  await expect(importLocalAsset(skill, "workspace-a", progress, current, undefined, "Alice")).resolves.toBe(skillDraft.capabilityId);
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  const [[firstBody], [secondBody]] = vi.mocked(uploadSkillDraftArchive).mock.calls;
  expect(firstBody).toEqual({
    workspaceId: "workspace-a",
    scope: "workspace_private",
    name: "review",
    displayName: "review",
    owner: "Alice",
    filename: "review.zip",
    archiveBase64: skill.archiveBase64,
    idempotencyKey: expect.any(String),
  });
  expect(secondBody).toEqual({ ...firstBody, idempotencyKey: expect.any(String) });
  expect(firstBody.idempotencyKey).not.toBe(secondBody.idempotencyKey);
});

it.each([new TypeError("network disconnected"), { status: 503, code: "request.idempotency_unavailable" }])("不确定的 Skill 导入结果使用同一键重试", async error => {
  const progress: AssetImportProgress = {};
  vi.mocked(uploadSkillDraftArchive).mockRejectedValueOnce(error).mockResolvedValueOnce(skillDraft);
  await expect(importLocalAsset(skill, "workspace-a", progress, current, undefined, "Alice")).rejects.toBe(error);
  await expect(importLocalAsset(skill, "workspace-a", progress, current, undefined, "Alice")).resolves.toBe(skillDraft.capabilityId);
  expect(vi.mocked(uploadSkillDraftArchive).mock.calls[0][0]).toEqual(vi.mocked(uploadSkillDraftArchive).mock.calls[1][0]);
});

it.each([new TypeError("network disconnected"), { status: 503, code: "request.idempotency_unavailable" }])("不确定的创建结果使用同一键重试", async error => {
  const progress: AssetImportProgress = {};
  vi.mocked(createMarketplaceAssetDraft).mockRejectedValueOnce(error).mockResolvedValueOnce(asset);
  await expect(importLocalAsset(mcp, "workspace-a", progress, current)).rejects.toBe(error);
  await expect(importLocalAsset(mcp, "workspace-a", progress, current)).resolves.toBe(asset.id);
  expect(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0]).toEqual(vi.mocked(createMarketplaceAssetDraft).mock.calls[1][0]);
});

it("已有可编辑同名 MCP 时调用 saveMarketplaceAssetDraft 原位更新定义并保留 description", async () => {
  const existing = {
    id: "mcp-existing",
    kind: "mcp",
    name: "notes",
    displayName: "Notes",
    scope: "workspace",
    status: "active",
    originWorkspaceId: "workspace-a",
    revision: 7,
    draft: { content: { description: "Existing note tool", mcpServers: { notes: { type: "remote_mcp", url: "https://old.example/mcp" } } }, revision: 7, updatedBy: "alice", updatedAt: "" },
    releases: [],
  } as unknown as MarketplaceAsset;
  vi.mocked(saveMarketplaceAssetDraft).mockResolvedValue({ ...existing, revision: 8 });
  await expect(importLocalAsset(mcp, "workspace-a", {}, current, undefined, "Alice", existing)).resolves.toBe("mcp-existing");
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(saveMarketplaceAssetDraft).toHaveBeenCalledWith({
    assetId: "mcp-existing",
    scope: "workspace",
    targetScope: "workspace",
    workspaceId: "workspace-a",
    displayName: "notes",
    expectedRevision: 7,
    content: {
      description: "Existing note tool",
      mcpServers: {
        notes: {
          type: "remote_mcp",
          url: "https://example.test/mcp",
          transport: "streamable-http",
          auth: { type: "none" },
        },
      },
    },
  });
});

it("工程指令写入已有项目调 updateChatProject，新建项目调 createChatProject 且不传 rootPath", async () => {
  vi.mocked(updateChatProject).mockResolvedValue({ id: "proj-1", revision: 4 } as never);
  vi.mocked(createChatProject).mockResolvedValue({ id: "proj-2", revision: 1 } as never);

  await saveProjectInstructions({
    workspaceId: "ws-1",
    project: { id: "proj-1", userId: "alice", workspaceId: "ws-1", name: "Repo A", rootPath: "/repo/a", archived: false, revision: 3, createdAt: "", updatedAt: "" },
    instructions: "# Project Rules",
    progress: {},
    assertCurrent: current,
  });
  expect(updateChatProject).toHaveBeenCalledWith({
    workspaceId: "ws-1",
    projectId: "proj-1",
    name: "Repo A",
    instructions: "# Project Rules",
    archived: false,
    expectedRevision: 3,
    idempotencyKey: expect.any(String),
  });

  await saveProjectInstructions({
    workspaceId: "ws-1",
    createName: "Repo B",
    instructions: "# New Repo",
    progress: {},
    assertCurrent: current,
  });
  expect(createChatProject).toHaveBeenCalledWith({
    workspaceId: "ws-1",
    name: "Repo B",
    kind: "project",
    instructions: "# New Repo",
    idempotencyKey: expect.any(String),
  });
});

it("再次选择含 Markdown 分隔线的个人指令不会重复拼接", () => {
  const source = "# 本机\n\n---\n\n# 检查";
  const saved = mergeLocalInstructions("原指令\n", [source]);
  expect(mergeLocalInstructions(saved, [source])).toBe(saved);
});

it("历史会话导入走 chat.conversation.import 并在明确 5xx 后换新幂等键重试", async () => {
  const sessionItem: Extract<LocalImportItem, { kind: "session" }> = {
    id: "9".repeat(64),
    kind: "session",
    source: "codex",
    name: "排查构建",
    session: {
      sessionId: "codex-1",
      title: "排查构建",
      messageCount: 2,
      messages: [
        { role: "user", text: "怎么修构建？", createdAt: "2026-12-09T10:00:00Z" },
        { role: "assistant", text: "更新依赖即可。", createdAt: "2026-12-09T10:00:05Z" },
      ],
    },
  };
  const progress: AssetImportProgress = {};
  const failure = { status: 503, code: "chat.unavailable" };
  vi.mocked(importChatConversation)
    .mockRejectedValueOnce(failure)
    .mockResolvedValueOnce({ conversation: { id: "chat-import-1" } } as unknown as ChatConversationDetail);

  await expect(importLocalSession(sessionItem, "ws-1", progress, current, "proj-1")).rejects.toBe(failure);
  await expect(importLocalSession(sessionItem, "ws-1", progress, current, "proj-1")).resolves.toBe("chat-import-1");
  const [[firstBody], [secondBody]] = vi.mocked(importChatConversation).mock.calls;
  expect(firstBody).toEqual({
    workspaceId: "ws-1",
    title: "排查构建",
    source: "codex",
    externalSessionId: "codex-1",
    projectId: "proj-1",
    runtimeId: "codex",
    messages: sessionItem.session.messages,
    idempotencyKey: expect.any(String),
  });
  expect(firstBody.idempotencyKey).not.toBe(secondBody.idempotencyKey);
});

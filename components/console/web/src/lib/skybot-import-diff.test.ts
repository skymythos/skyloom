import { crc32 } from "node:zlib";
import { describe, expect, it } from "vitest";
import type { ChatProject } from "../api/chat-projects";
import {
  canMaintainExistingMCPAsset,
  canMaintainExistingSkillDraft,
  compareLocalSkillWithDraft,
  computeImportDiffs,
  isMCPConnectionEqual,
  itemImportCategory,
  matchChatProject,
} from "./skybot-import-diff";
import { importItemScope, parseLocalImportManifest, type LocalImportItem } from "./skybot-import-package";
import type { AuthIdentity, MarketplaceAsset, SkillDraftSummaryView, SkillDraftView } from "./types";

function storedZip(files: Record<string, string>) {
  let size = 0;
  const entries = Object.entries(files).map(([path, source]) => {
    const name = Buffer.from(path);
    const body = Buffer.from(source);
    const checksum = crc32(body);
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt32LE(checksum, 14);
    local.writeUInt32LE(body.length, 18);
    local.writeUInt32LE(body.length, 22);
    local.writeUInt16LE(name.length, 26);
    const entry = Buffer.alloc(46);
    entry.writeUInt32LE(0x02014b50, 0);
    entry.writeUInt16LE(20, 4);
    entry.writeUInt16LE(20, 6);
    entry.writeUInt32LE(checksum, 16);
    entry.writeUInt32LE(body.length, 20);
    entry.writeUInt32LE(body.length, 24);
    entry.writeUInt16LE(name.length, 28);
    entry.writeUInt32LE(size, 42);
    size += local.length + name.length + body.length;
    return { local: Buffer.concat([local, name, body]), central: Buffer.concat([entry, name]) };
  });
  const central = Buffer.concat(entries.map(e => e.central));
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(entries.length, 8);
  end.writeUInt16LE(entries.length, 10);
  end.writeUInt32LE(central.length, 12);
  end.writeUInt32LE(size, 16);
  return Buffer.concat([...entries.map(e => e.local), central, end]).toString("base64");
}

describe("parseLocalImportManifest & 范围解析", () => {
  it("支持可选 scope/projectName/projectPath 并默认归入 global", () => {
    const parsed = parseLocalImportManifest({
      schemaVersion: 1,
      items: [
        { id: "a".repeat(64), kind: "instructions", source: "codex", name: "AGENTS.md", text: "全局" },
        {
          id: "b".repeat(64),
          kind: "instructions",
          source: "claude",
          name: "CLAUDE.md",
          scope: "project",
          projectName: "fusion-harness",
          projectPath: "/Users/me/fusion-harness",
          text: "工程规范",
        },
      ],
    });
    expect(importItemScope(parsed.items[0])).toBe("global");
    expect(itemImportCategory(parsed.items[0])).toBe("instructions");
    expect(importItemScope(parsed.items[1])).toBe("project");
    expect(itemImportCategory(parsed.items[1])).toBe("project-instructions");
    expect(parsed.items[1].projectName).toBe("fusion-harness");
    expect(parsed.items[1].projectPath).toBe("/Users/me/fusion-harness");
  });

  it("拒绝非法 scope", () => {
    expect(() =>
      parseLocalImportManifest({
        schemaVersion: 1,
        items: [{ id: "a".repeat(64), kind: "instructions", source: "codex", name: "AGENTS.md", scope: "invalid", text: "x" }],
      }),
    ).toThrow();
  });
});

describe("matchChatProject 与线上资产对比", () => {
  const projects: ChatProject[] = [
    { id: "p1", userId: "alice", workspaceId: "ws", name: "other", rootPath: "/Users/me/repo-a/", archived: false, revision: 1, createdAt: "", updatedAt: "" },
    { id: "p2", userId: "alice", workspaceId: "ws", name: "Repo B", rootPath: "", archived: false, revision: 1, createdAt: "", updatedAt: "" },
    { id: "p3", userId: "alice", workspaceId: "ws", name: "Archived", rootPath: "/Users/me/archived", archived: true, revision: 1, createdAt: "", updatedAt: "" },
  ];

  it("优先按规范化 rootPath 匹配，其次按名称匹配，忽略已归档项目", () => {
    expect(matchChatProject({ name: "AGENTS.md", projectName: "repo-a", projectPath: "/Users/me/repo-a" }, projects)?.id).toBe("p1");
    expect(matchChatProject({ name: "AGENTS.md", projectName: "repo b", projectPath: "/unknown" }, projects)?.id).toBe("p2");
    expect(matchChatProject({ name: "AGENTS.md", projectName: "Archived", projectPath: "/Users/me/archived" }, projects)).toBeUndefined();
  });

  it("对比 Skill 文件差异并识别新增/修改/移除/无变化", async () => {
    const archiveBase64 = storedZip({ "SKILL.md": "# v2", "references/new.md": "added" });
    const remoteSame: SkillDraftView = {
      capabilityId: "c1",
      name: "review",
      displayName: "review",
      scope: "workspace_private",
      revision: 1,
      files: [
        { path: "SKILL.md", kind: "text", content: "# v2" },
        { path: "references/new.md", kind: "text", content: "added" },
      ],
    };
    expect((await compareLocalSkillWithDraft(archiveBase64, remoteSame)).changed).toBe(false);

    const remoteDiff: SkillDraftView = {
      ...remoteSame,
      files: [
        { path: "SKILL.md", kind: "text", content: "# v1" },
        { path: "references/old.md", kind: "text", content: "old" },
      ],
    };
    const cmp = await compareLocalSkillWithDraft(archiveBase64, remoteDiff);
    expect(cmp.changed).toBe(true);
    expect(cmp.fileStatuses).toEqual({
      "SKILL.md": "modified",
      "references/new.md": "added",
      "references/old.md": "removed",
    });
  });

  it("判断 Skill 与 MCP 覆盖权限及连接等价性", () => {
    const member: AuthIdentity = { userId: "alice", displayName: "Alice", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] };
    const viewer: AuthIdentity = { userId: "alice", displayName: "Alice", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_viewer" }] };
    const draft: SkillDraftSummaryView = {
      capabilityId: "c1",
      name: "review",
      displayName: "review",
      owner: "Alice",
      scope: "workspace_private",
      workspaceId: "ws",
      revision: 1,
      updatedAt: "",
      source: { type: "zip" },
    };
    expect(canMaintainExistingSkillDraft(draft, member, "ws")).toBe(true);
    expect(canMaintainExistingSkillDraft({ ...draft, scope: "public" }, member, "ws")).toBe(false);
    expect(canMaintainExistingSkillDraft(draft, viewer, "ws")).toBe(false);

    const mcpAsset = {
      id: "m1",
      kind: "mcp",
      name: "notes",
      scope: "workspace",
      status: "active",
      originWorkspaceId: "ws",
      authorUserId: "bob",
      revision: 2,
      releases: [],
    } as unknown as MarketplaceAsset;
    expect(canMaintainExistingMCPAsset(mcpAsset, member)).toBe(true);
    expect(canMaintainExistingMCPAsset({ ...mcpAsset, builtin: true }, member)).toBe(false);
    expect(canMaintainExistingMCPAsset(mcpAsset, viewer)).toBe(false);

    expect(
      isMCPConnectionEqual(
        { type: "remote_mcp", url: "https://notes.example/mcp", transport: "streamable-http", auth: { type: "none" } },
        { type: "remote_mcp", url: "https://notes.example/mcp", transport: "streamable-http", auth: { type: "none" } },
      ),
    ).toBe(true);
    expect(
      isMCPConnectionEqual(
        { type: "remote_mcp", url: "https://new.example/mcp", transport: "streamable-http", auth: { type: "none" } },
        { type: "remote_mcp", url: "https://notes.example/mcp", transport: "streamable-http", auth: { type: "none" } },
      ),
    ).toBe(false);
  });

  it("保留 LocalImportItem 类型兼容性并识别会话关联项目", () => {
    const item: LocalImportItem = { id: "a".repeat(64), kind: "instructions", source: "codex", name: "AGENTS.md", text: "hi" };
    expect(item.scope).toBeUndefined();

    const sessionItem: LocalImportItem = {
      id: "b".repeat(64),
      kind: "session",
      source: "claude",
      name: "重构状态机",
      projectName: "repo-a",
      projectPath: "/Users/me/repo-a",
      session: {
        sessionId: "c1",
        title: "重构状态机",
        cwd: "/Users/me/repo-a",
        messageCount: 1,
        messages: [{ role: "user", text: "开始重构" }],
      },
    };
    const diffs = computeImportDiffs({
      items: [sessionItem],
      workspaceId: "ws",
      identity: { data: undefined, isPending: false, isError: false },
      instructions: { data: undefined, isPending: false, isError: false },
      chatProjects: { data: { items: projects }, isPending: false, isError: false },
      skillDrafts: { data: undefined, isPending: false, isError: false },
      skillDetailMap: new Map(),
      skillComparisonMap: new Map(),
      mcpAssets: { data: undefined, isPending: false, isError: false },
      projectTargets: {},
      options: {},
    });
    expect(diffs.get(sessionItem.id)?.status).toBe("new");
    expect(diffs.get(sessionItem.id)?.matchedProject?.id).toBe("p1");
  });
});

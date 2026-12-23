// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { CapabilityReferencingAgentsPanel } from "../components/capability-referencing-agents-panel";
import { SkillFileTree } from "../components/skill-file-tree";
import { matchReferencingAgents } from "./capability-agent-references";
import { readMarketplaceCatalogScope } from "./resource-scope";
import { colleagueApi } from "./colleague-api";
import type { MarketplaceAsset } from "./types";

vi.mock("./colleague-api", () => ({
  colleagueApi: { list: vi.fn().mockResolvedValue({ items: [], page: 1, size: 50, total: 0 }) },
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

const baseAgent: MarketplaceAsset = {
  id: "agent-1",
  kind: "agent",
  name: "reviewer",
  displayName: "代码审查官",
  scope: "public",
  status: "active",
  authorUserId: "user-1",
  maintainerUserIds: [],
  latestVersion: "1.0.0",
  revision: 1,
  tagRevision: 0,
  createdAt: "2026-09-01T00:00:00Z",
  updatedAt: "2026-09-01T00:00:00Z",
  releases: [{
    id: "rel-1",
    assetId: "agent-1",
    version: "1.0.0",
    scope: "public",
    digest: `sha256:${"a".repeat(64)}`,
    notes: "",
    publishedBy: "Owner",
    publishedAt: "2026-09-01T00:00:00Z",
    content: {
      agentKind: "fusion_managed_role",
      schemaVersion: "v1",
      name: "reviewer",
      description: "自动审查变更与风险。",
      version: "1.0.0",
      instructions: "Review",
      roles: ["reviewer"],
      capabilityRefs: [
        { kind: "mcp", assetId: "mcp-1", name: "github", version: "1.0.0", digest: `sha256:${"b".repeat(64)}` },
        { kind: "skill", name: "verify", version: "1.0.0", digest: `sha256:${"c".repeat(64)}` },
      ],
    },
  }],
};

it("readMarketplaceCatalogScope 缺省返回 all，显式合法范围保留，其余拒绝", () => {
  expect(readMarketplaceCatalogScope(new URLSearchParams())).toBe("all");
  expect(readMarketplaceCatalogScope(new URLSearchParams("scope=all"))).toBe("all");
  expect(readMarketplaceCatalogScope(new URLSearchParams("scope=workspace"))).toBe("workspace");
  expect(readMarketplaceCatalogScope(new URLSearchParams("scope=public"))).toBe("public");
  expect(readMarketplaceCatalogScope(new URLSearchParams("scope=self"))).toBeNull();
  expect(readMarketplaceCatalogScope(new URLSearchParams("scope=workspace&scope=public"))).toBeNull();
});

it("matchReferencingAgents 支持按 assetId 或 name 精准匹配并去重且过滤非活跃资产", () => {
  const inactive: MarketplaceAsset = { ...baseAgent, id: "agent-inactive", status: "unpublished" };
  const duplicate: MarketplaceAsset = { ...baseAgent };
  const mcpMatches = matchReferencingAgents([baseAgent, duplicate, inactive], { kind: "mcp", ids: ["mcp-1"], names: [] });
  expect(mcpMatches.map((item) => item.id)).toEqual(["agent-1"]);
  expect(matchReferencingAgents([baseAgent], { kind: "skill", ids: [], names: ["verify"] })).toHaveLength(1);
  expect(matchReferencingAgents([baseAgent], { kind: "mcp", ids: [], names: ["verify"] })).toHaveLength(0);
});

it("CapabilityReferencingAgentsPanel 支持空态与卡片展示（含已雇佣徽标）", async () => {
  vi.mocked(colleagueApi.list).mockResolvedValue({
    items: [{ id: "emp-1", name: "审查官", kind: "specialist", lifecycle: "active", templateId: "agent-1" } as never],
    page: 1,
    size: 50,
    total: 1,
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const { rerender } = render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <CapabilityReferencingAgentsPanel agents={[]} workspaceId="ws-1" />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(screen.getByText("暂无关联的数字员工")).toBeTruthy();

  rerender(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <CapabilityReferencingAgentsPanel agents={[baseAgent]} workspaceId="ws-1" identity={{ userId: "u-1", displayName: "U", isAdmin: false, workspaceMemberships: [] }} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  expect(await screen.findByRole("article", { name: "代码审查官" })).toBeTruthy();
  expect(await screen.findByText("已雇佣")).toBeTruthy();
  expect(screen.getByRole("link", { name: "查看员工" }).getAttribute("href")).toBe("/w/ws-1/my-ai/agents/agent-1?from=market");
});

it("SkillFileTree 将 SKILL.md 置顶、统计目录文件数并支持关键词过滤", async () => {
  const files = [
    { path: "scripts/lint.sh", kind: "file", content: "echo lint" },
    { path: "references/spec.md", kind: "file", content: "# Spec" },
    { path: "SKILL.md", kind: "file", content: "# Root" },
    { path: "README.md", kind: "file", content: "# Readme" },
  ];
  const onSelect = vi.fn();
  const user = userEvent.setup();
  const { rerender } = render(<SkillFileTree files={files} selected="SKILL.md" onSelect={onSelect} />);
  const nav = screen.getByRole("navigation", { name: "Skill 文件目录" });
  const rootButtons = within(nav).getAllByRole("button").map((button) => button.getAttribute("title") || button.textContent);
  expect(rootButtons[0]).toBe("SKILL.md");

  await user.click(within(nav).getByRole("button", { name: "lint.sh" }));
  expect(onSelect).toHaveBeenCalledWith("scripts/lint.sh");

  rerender(<SkillFileTree files={files} selected="SKILL.md" onSelect={onSelect} filterQuery="spec" />);
  expect(screen.getByRole("button", { name: "spec.md" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "lint.sh" })).toBeNull();

  rerender(<SkillFileTree files={files} selected="SKILL.md" onSelect={onSelect} filterQuery="missing-xyz" />);
  expect(screen.getByText("没有匹配的文件")).toBeTruthy();
});

// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { listCapabilities, listMarketplaceAssets, listSkillDrafts } from "./http-api";

afterEach(() => vi.unstubAllGlobals());

it("工作区与公开 Marketplace 资源列表读取超过默认20条的全部分页", async () => {
  const items = Array.from({ length: 125 }, (_, i) => ({
    id: `asset-${i}`,
    kind: "skill",
    scope: "workspace",
    name: `skill-${String(i).padStart(3, "0")}`,
    displayName: `Skill ${i}`,
    status: "active",
    releases: [{ version: "1.0.0" }],
  }));
  const fetch = vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    expect(url.pathname).toBe("/api/v1/marketplace/asset-list");
    expect(url.searchParams.get("scope")).toBe("workspace");
    expect(url.searchParams.get("workspaceId")).toBe("workspace-a");
    expect(url.searchParams.get("kind")).toBe("skill");
    const size = Number(url.searchParams.get("size") || 20);
    const page = Number(url.searchParams.get("page") || 1);
    return {
      ok: true,
      json: async () => ({
        code: "ok",
        info: "",
        data: items.slice((page - 1) * size, page * size),
        total: items.length,
      }),
    };
  });
  vi.stubGlobal("fetch", fetch);
  await expect(listMarketplaceAssets({ scope: "workspace", workspaceId: "workspace-a", kind: "skill" })).resolves.toEqual(items);
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("工作区能力与技能草稿目录读取全部分页，后页失败时不返回截断列表", async () => {
  const capabilities = Array.from({ length: 125 }, (_, i) => ({ id: `cap-${i}`, name: `skill-${i}`, kind: "skill" }));
  const drafts = Array.from({ length: 125 }, (_, i) => ({
    id: `draft-${i}`,
    name: `skill-${i}`,
    displayName: `Skill ${i}`,
    owner: "workspace",
    scope: "workspace_private",
    workspaceId: "workspace-a",
    revision: 1,
    createdAt: "2026-12-28T00:00:00Z",
    updatedBy: "u-1",
    updatedAt: "2026-12-28T00:00:00Z",
    unpublished: false,
    sourceKind: "manual",
    validation: { version: "1.0.0" },
  }));

  const fetch = vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    const size = Number(url.searchParams.get("size") || 20);
    const page = Number(url.searchParams.get("page") || 1);
    if (url.pathname === "/api/v1/capability/list") {
      return {
        ok: true,
        json: async () => ({
          code: "ok",
          info: "",
          data: capabilities.slice((page - 1) * size, page * size),
          total: capabilities.length,
        }),
      };
    }
    expect(url.pathname).toBe("/api/v1/capability/skill-draft-list");
    if (page === 2) {
      return { ok: false, status: 503, json: async () => ({ code: "capability.unavailable", info: "Unavailable", data: {} }) };
    }
    return {
      ok: true,
      json: async () => ({
        code: "ok",
        info: "",
        data: drafts.slice((page - 1) * size, page * size),
        total: drafts.length,
      }),
    };
  });
  vi.stubGlobal("fetch", fetch);

  await expect(listCapabilities({ workspaceId: "workspace-a", kind: "skill" })).resolves.toEqual(capabilities);
  await expect(listSkillDrafts({ workspaceId: "workspace-a" })).rejects.toMatchObject({ status: 503 });
});

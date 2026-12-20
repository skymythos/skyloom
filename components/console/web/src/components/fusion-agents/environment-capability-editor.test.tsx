// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { EnvironmentCapabilityEditor } from "./environment-capability-editor";
import type { MarketplaceAsset } from "../../lib/types";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const remotePresetAsset: MarketplaceAsset = {
  id: "3a9a5850-45e6-52f8-b2b0-b4fd837f0aa2",
  kind: "mcp",
  name: "context7",
  displayName: "Context7",
  scope: "public",
  status: "active",
  builtin: true,
  authorUserId: "system",
  maintainerUserIds: [],
  latestVersion: "1.0.0",
  releases: [{
    id: "r2",
    assetId: "3a9a5850-45e6-52f8-b2b0-b4fd837f0aa2",
    version: "1.0.0",
    scope: "public",
    digest: "a".repeat(64),
    notes: "",
    publishedBy: "system",
    publishedAt: "2026-10-01T00:00:00Z",
    content: {
      description: "Docs",
      mcpServers: { context7: { type: "remote_mcp", url: "https://mcp.context7.com/mcp", auth: { type: "none" }, allowedTools: ["query-docs"] } },
    },
  }],
  tagRevision: 1,
  revision: 1,
  createdAt: "2026-10-01T00:00:00Z",
  updatedAt: "2026-10-01T00:00:00Z",
};

const customSkillAsset: MarketplaceAsset = {
  ...remotePresetAsset,
  id: "44444444-4444-4444-8444-444444444444",
  kind: "skill",
  name: "review-skill",
  displayName: "代码评审",
  scope: "workspace",
  builtin: false,
  maintenanceWorkspaceId: "ws-1",
  releases: [{
    ...remotePresetAsset.releases[0],
    id: "r3",
    assetId: "44444444-4444-4444-8444-444444444444",
    scope: "workspace",
    content: { digest: "b".repeat(64), platform: "any" },
  }],
};

it("lists official remote presets, workspace skills, and readable fallback labels in the picker", async () => {
  vi.stubGlobal("fetch", vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    const kind = url.searchParams.get("kind");
    const scope = url.searchParams.get("scope");
    let data: MarketplaceAsset[] = [];
    if (kind === "mcp" && scope === "public") data = [remotePresetAsset];
    if (kind === "skill" && scope === "workspace") data = [customSkillAsset];
    return new Response(JSON.stringify({ code: "ok", info: "", data, total: data.length }), {
      headers: { "Content-Type": "application/json" },
    });
  }));

  const legacyRef = "mcp/99999999-9999-4999-8999-999999999999@1.0.0";
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <EnvironmentCapabilityEditor
        workspaceId="ws-1"
        userId="alice"
        selected={[{ kind: "mcp", ref: legacyRef, workspaceId: "ws-1" }]}
        catalog={[{ id: legacyRef, ref: legacyRef, kind: "mcp", version: "1.0.0", name: "已下架工具" }]}
        variables={[]}
        onChange={vi.fn()}
      />
    </QueryClientProvider>,
  );

  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "选择 MCP / Skill" }));
  await user.click(await screen.findByRole("button", { name: "选择 MCP / Skill" }));

  expect(await screen.findByRole("checkbox", { name: /Context7/ })).toBeTruthy();
  expect(screen.getByRole("checkbox", { name: /代码评审/ })).toBeTruthy();
  expect(screen.getByRole("checkbox", { name: "已下架工具" })).toBeTruthy();
  expect(screen.queryByRole("checkbox", { name: legacyRef })).toBeNull();
});

it("displays readable names without @0.0.0-save suffixes and lets users remove unavailable capabilities", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ code: "ok", info: "", data: [], total: 0 }), {
    headers: { "Content-Type": "application/json" },
  })));
  const unavailableRef = "mcp/11111111-1111-4111-8111-111111111111@0.0.0-save.2";
  const onChange = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <EnvironmentCapabilityEditor
        workspaceId="ws-1"
        userId="alice"
        selected={[{ kind: "mcp", ref: unavailableRef, workspaceId: "ws-1" }]}
        catalog={[]}
        knownNames={{ [unavailableRef]: "已删 MCP" }}
        unavailableRefs={[unavailableRef]}
        variables={[]}
        onChange={onChange}
      />
    </QueryClientProvider>,
  );

  expect(screen.getByText("已删 MCP")).toBeTruthy();
  expect(screen.queryByText(/0\.0\.0-save/)).toBeNull();
  expect(screen.getByText("部分已保存的能力已下架或删除，请移除后再保存。")).toBeTruthy();

  await userEvent.setup().click(screen.getByRole("button", { name: "移除失效能力 已删 MCP" }));
  expect(onChange).toHaveBeenCalledWith([]);
});

it("hides raw 0.0.0-save.x version tag in the capability update button label", async () => {
  const assetId = "11111111-1111-4111-8111-111111111111";
  const oldRef = `mcp/${assetId}@0.0.0-save.1`;
  const latestAsset: MarketplaceAsset = {
    ...remotePresetAsset,
    id: assetId,
    name: "custom-save-mcp",
    displayName: "自定义 Draft MCP",
    scope: "workspace",
    builtin: false,
    latestVersion: "0.0.0-save.2",
    releases: [{
      ...remotePresetAsset.releases[0],
      id: "r-save-2",
      assetId,
      version: "0.0.0-save.2",
      scope: "workspace",
    }],
  };
  vi.stubGlobal("fetch", vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    const kind = url.searchParams.get("kind");
    const scope = url.searchParams.get("scope");
    const data = kind === "mcp" && scope === "workspace" ? [latestAsset] : [];
    return new Response(JSON.stringify({ code: "ok", info: "", data, total: data.length }), {
      headers: { "Content-Type": "application/json" },
    });
  }));
  const onChange = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <EnvironmentCapabilityEditor
        workspaceId="ws-1"
        userId="alice"
        selected={[{ kind: "mcp", ref: oldRef, workspaceId: "ws-1" }]}
        catalog={[{ id: oldRef, ref: oldRef, kind: "mcp", version: "0.0.0-save.1", name: "自定义 Draft MCP" }]}
        variables={[]}
        onChange={onChange}
      />
    </QueryClientProvider>,
  );

  const updateButton = await screen.findByRole("button", { name: "更新到最新保存内容" });
  expect(updateButton).toBeTruthy();
  expect(screen.queryByText(/0\.0\.0-save/)).toBeNull();
  await userEvent.setup().click(updateButton);
  expect(onChange).toHaveBeenCalledWith([{ kind: "mcp", ref: `mcp/${assetId}@0.0.0-save.2`, workspaceId: "ws-1" }]);
});

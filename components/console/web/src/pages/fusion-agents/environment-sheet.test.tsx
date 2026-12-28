// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { activeEdition } from "../../edition";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import { HttpFusionAgentsApi } from "../../lib/fusion-agents/http-api";
import type { EnvironmentVariable } from "../../lib/environment-config-api";
import { EnvironmentDialog } from "./environment-sheet";
import { EnvironmentsPage } from "./environments-page";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

async function mount(scope: "full" | "values") {
  let environment = { id: "workspace-env", workspaceId: "team", scope: "workspace", name: "开发", revision: 1, createdAt: "", updatedAt: "" };
  let variables: EnvironmentVariable[] = [{ key: "TOKEN", binding: { kind: "literal" }, secret: true, configured: true, revision: 3,
    resolution: { status: "resolved", secret: true, missingKeys: [] } }];
  const writes: { path: string; input: Record<string, unknown> }[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, "http://console.test");
    const path = url.pathname;
    let data: unknown;
    if (path === "/api/v1/auth/me") data = { userId: "alice", isAdmin: true, workspaceMemberships: [{ workspaceId: "team", role: "workspace_admin" }] };
    else if (path.endsWith("/environments")) data = [environment];
    else if (path.endsWith("/environments/details")) data = [{ environmentId: environment.id, variables, values: [], users: [] }];
    else if (path.endsWith("/variables")) data = variables;
    else if (path === "/api/v1/sandbox-runtime/options") {
      data = {
        images: [{ id: "img-py", name: "Python Data", image: "registry.example/py@sha256:" + "a".repeat(64), enabled: true, uses: ["agents"] }],
        development: { image: "" },
        workflow: { image: "" },
        serverless: { image: "" },
        agents: { image: "" },
      };
    }
    else if (init.method === "POST") {
      const body = JSON.parse(String(init.body));
      writes.push({ path, input: body });
      if (path.endsWith("/environments/save")) data = environment = { ...environment, ...body.environment, revision: environment.revision + 1 };
      else if (path.endsWith("/variables/save")) {
        const saved: EnvironmentVariable = { key: body.key, binding: { kind: "literal" }, secret: body.secret, configured: true, revision: body.expectedRevision + 1,
          resolution: { status: "resolved", secret: body.secret, missingKeys: [] } };
        variables = [...variables.filter((variable) => variable.key !== saved.key), saved];
        data = saved;
      } else throw new Error(`意外写请求 ${path}`);
    } else throw new Error(`意外读请求 ${path}`);
    return new Response(JSON.stringify({ code: "ok", info: "", data }), { headers: { "Content-Type": "application/json" } });
  }));
  const api = new HttpFusionAgentsApi("team");
  const [env] = await api.listEnvironments();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><FusionAgentsApiProvider api={api} scope="team"><MemoryRouter initialEntries={["/w/team/agents/environments"]}>
    <Routes><Route path="/w/:workspaceId/agents/environments" element={scope === "full" ? <EnvironmentsPage /> : <EnvironmentDialog env={env} scope="values" onClose={vi.fn()} />} /></Routes>
  </MemoryRouter></FusionAgentsApiProvider></QueryClientProvider>);
  if (scope === "full") await userEvent.setup().click(await screen.findByRole("button", { name: "编辑 开发" }));
  await screen.findByDisplayValue("TOKEN");
  return writes;
}

it.each(["full", "values"] as const)("Automation %s 入口从实际表单到 HTTP 只保存变量实际值", async (scope) => {
  const user = userEvent.setup();
  const writes = await mount(scope);
  expect(screen.queryByText("取值类型")).toBeNull();
  expect(screen.queryByText("引用变量名")).toBeNull();
  expect(screen.queryByLabelText("TOKEN的值")).toBeNull();
  expect(screen.getAllByRole("button", { name: "保存" })).toHaveLength(1);
  await user.click(screen.getByRole("button", { name: "添加变量" }));
  fireEvent.change(screen.getAllByLabelText("变量名").at(-1)!, { target: { value: "EXAMPLE" } });
  fireEvent.change(screen.getByLabelText("EXAMPLE的值"), { target: { value: "env.TOKEN" } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(writes.filter((write) => write.path.endsWith("/variables/save"))).toEqual([{
    path: "/api/v1/environment-config/variables/save",
    input: { environmentId: "workspace-env", key: "EXAMPLE", binding: { kind: "literal", value: "env.TOKEN" }, secret: true, expectedRevision: 0 },
  }]));
});

it.runIf(activeEdition().capabilities.zeroPlaintextGateway)("saves normalized allowedHosts for sensitive environment variables and rejects invalid hosts", async () => {
  const user = userEvent.setup();
  const writes = await mount("values");
  await user.click(screen.getByRole("button", { name: "添加变量" }));
  fireEvent.change(screen.getAllByLabelText("变量名").at(-1)!, { target: { value: "PARTNER_KEY" } });
  fireEvent.change(screen.getByLabelText("PARTNER_KEY的值"), { target: { value: "sk_live_123" } });
  fireEvent.change(screen.getByLabelText("PARTNER_KEY的允许出网域名"), { target: { value: "https://bad.example.com/path" } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByText(/允许域名格式无效/)).toBeTruthy();
  expect(writes.filter((write) => write.path.endsWith("/variables/save"))).toHaveLength(0);

  fireEvent.change(screen.getByLabelText("PARTNER_KEY的允许出网域名"), { target: { value: "Partner-API.E2E.Local, *.partner.local" } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(writes.filter((write) => write.path.endsWith("/variables/save"))).toEqual([{
    path: "/api/v1/environment-config/variables/save",
    input: {
      environmentId: "workspace-env",
      key: "PARTNER_KEY",
      binding: { kind: "literal", value: "sk_live_123" },
      secret: true,
      allowedHosts: ["*.partner.local", "partner-api.e2e.local"],
      expectedRevision: 0,
    },
  }]));
});

it("handles deleted capabilities cleanly without showing 名称或说明太长 or loadFailed", async () => {
  const missingRef = "mcp/11111111-1111-4111-8111-111111111111@0.0.0-save.2";
  const environment = {
    id: "workspace-env",
    workspaceId: "team",
    scope: "workspace" as const,
    name: "开发",
    revision: 1,
    createdAt: "",
    updatedAt: "",
    capabilities: [{ kind: "mcp" as const, name: "失效 MCP", ref: missingRef, digest: "sha256:abc", workspaceId: "team" }],
  };
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const path = new URL(input, "http://console.test").pathname;
    if (path === "/api/v1/auth/me") {
      return new Response(JSON.stringify({ code: "ok", info: "", data: { userId: "alice", isAdmin: true } }), { headers: { "Content-Type": "application/json" } });
    }
    if (path.endsWith("/environments")) {
      return new Response(JSON.stringify({ code: "ok", info: "", data: [environment] }), { headers: { "Content-Type": "application/json" } });
    }
    if (path.endsWith("/environments/details")) {
      return new Response(JSON.stringify({ code: "ok", info: "", data: [{ environmentId: environment.id, variables: [], values: [], users: [] }] }), { headers: { "Content-Type": "application/json" } });
    }
    if (path === "/api/v1/marketplace/asset-get") {
      return new Response(JSON.stringify({ code: "marketplace.not_found", info: "not found" }), { status: 404, headers: { "Content-Type": "application/json" } });
    }
    if (path === "/api/v1/marketplace/assets") {
      return new Response(JSON.stringify({ code: "ok", info: "", data: [], total: 0 }), { headers: { "Content-Type": "application/json" } });
    }
    if (init.method === "POST" && path.endsWith("/environments/save")) {
      return new Response(JSON.stringify({ code: "environment_config.capability_not_found", info: "capability missing" }), { status: 422, headers: { "Content-Type": "application/json" } });
    }
    return new Response(JSON.stringify({ code: "ok", info: "", data: [], total: 0 }), { headers: { "Content-Type": "application/json" } });
  }));
  const api = new HttpFusionAgentsApi("team");
  const [env] = await api.listEnvironments();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <FusionAgentsApiProvider api={api} scope="team">
        <MemoryRouter initialEntries={["/w/team/agents/environments"]}>
          <Routes>
            <Route path="/w/:workspaceId/agents/environments" element={<EnvironmentDialog env={env} onClose={vi.fn()} />} />
          </Routes>
        </MemoryRouter>
      </FusionAgentsApiProvider>
    </QueryClientProvider>,
  );

  expect(await screen.findByText("部分已保存的能力已下架或删除，请移除后再保存。")).toBeTruthy();
  expect(screen.getByText("失效 MCP")).toBeTruthy();
  expect(screen.queryByText("无法读取环境配置")).toBeNull();
  expect(screen.queryByText(/0\.0\.0-save/)).toBeNull();

  await userEvent.setup().click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByText("部分已选 MCP 或 Skill 已删除或无权限访问，请先在下方移除失效项后再保存")).toBeTruthy();
  expect(screen.queryByText("名称或说明太长，改短一些")).toBeNull();
});

it("pre-syncs addCapabilities by replacing older asset versions in-place and saving the updated ref", async () => {
  const assetId = "22222222-2222-4222-8222-222222222222";
  const oldRef = `mcp/${assetId}@0.0.0-save.1`;
  const newRef = `mcp/${assetId}@0.0.0-save.2`;
  const environment = {
    id: "workspace-env",
    workspaceId: "team",
    scope: "workspace" as const,
    name: "开发",
    revision: 1,
    createdAt: "",
    updatedAt: "",
    capabilitiesConfigured: true,
    capabilities: [{ kind: "mcp" as const, name: "Custom Sync MCP", ref: oldRef, digest: "sha256:old", workspaceId: "team" }],
  };
  let savedPayload: Record<string, unknown> | undefined;
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const path = new URL(input, "http://console.test").pathname;
    if (path === "/api/v1/auth/me") {
      return new Response(JSON.stringify({ code: "ok", info: "", data: { userId: "alice", isAdmin: true } }), { headers: { "Content-Type": "application/json" } });
    }
    if (path.endsWith("/environments")) {
      return new Response(JSON.stringify({ code: "ok", info: "", data: [environment] }), { headers: { "Content-Type": "application/json" } });
    }
    if (path.endsWith("/environments/details")) {
      return new Response(JSON.stringify({ code: "ok", info: "", data: [{ environmentId: environment.id, variables: [], values: [], users: [] }] }), { headers: { "Content-Type": "application/json" } });
    }
    if (path === "/api/v1/marketplace/asset-get") {
      return new Response(JSON.stringify({
        code: "ok",
        info: "",
        data: {
          id: assetId,
          kind: "mcp",
          name: "custom-sync-mcp",
          displayName: "Custom Sync MCP",
          scope: "workspace",
          status: "active",
          builtin: false,
          authorUserId: "alice",
          maintainerUserIds: [],
          latestVersion: "0.0.0-save.2",
          releases: [{ id: "r2", assetId, version: "0.0.0-save.2", scope: "workspace", digest: "b".repeat(64), notes: "", publishedBy: "alice", publishedAt: "2026-10-01T00:00:00Z", content: { mcpServers: { custom: { type: "remote_mcp", url: "https://mcp.example.com" } } } }],
          tagRevision: 1,
          revision: 1,
          createdAt: "2026-10-01T00:00:00Z",
          updatedAt: "2026-10-01T00:00:00Z",
        },
      }), { headers: { "Content-Type": "application/json" } });
    }
    if (init.method === "POST" && path.endsWith("/environments/save")) {
      savedPayload = JSON.parse(String(init.body));
      return new Response(JSON.stringify({ code: "ok", info: "", data: { ...environment, revision: 2 } }), { headers: { "Content-Type": "application/json" } });
    }
    return new Response(JSON.stringify({ code: "ok", info: "", data: [], total: 0 }), { headers: { "Content-Type": "application/json" } });
  }));
  const api = new HttpFusionAgentsApi("team");
  const [env] = await api.listEnvironments();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <FusionAgentsApiProvider api={api} scope="team">
        <MemoryRouter initialEntries={["/w/team/agents/environments"]}>
          <Routes>
            <Route path="/w/:workspaceId/agents/environments" element={<EnvironmentDialog env={env} scope="values" addCapabilities={[newRef]} include={[newRef]} onClose={vi.fn()} />} />
          </Routes>
        </MemoryRouter>
      </FusionAgentsApiProvider>
    </QueryClientProvider>,
  );

  expect(await screen.findByText("Custom Sync MCP")).toBeTruthy();
  const saveButton = screen.getByRole("button", { name: "保存" });
  await waitFor(() => expect((saveButton as HTMLButtonElement).disabled).toBe(false));
  await userEvent.setup().click(saveButton);
  await waitFor(() => expect(savedPayload).toBeTruthy());
  expect((savedPayload as { environment: { capabilities: Array<{ ref: string }> } }).environment.capabilities).toEqual([{ kind: "mcp", ref: newRef, workspaceId: "team" }]);
});

it("selects an agents runtime image, shows digest preview, and saves runtimeImageId", async () => {
  const user = userEvent.setup();
  const writes = await mount("full");
  await user.click(screen.getByRole("combobox", { name: "运行时镜像（沙箱模板）" }));
  await user.click(await screen.findByRole("option", { name: "Python Data (img-py)" }));
  expect(screen.getByText(/registry\.example\/py@sha256:/)).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() =>
    expect(
      writes.find((w) => w.path.endsWith("/environments/save"))?.input,
    ).toMatchObject({
      environment: expect.objectContaining({ runtimeImageId: "img-py" }),
    }),
  );
});

it("hides 0.0.0-saved snapshot versions on capability badges and selector options inside EnvironmentDialog", async () => {
  const assetId = "33333333-3333-4333-8333-333333333333";
  const savedRef = `skill/${assetId}@0.0.0-saved.4ac6870b899a`;
  const environment = {
    id: "workspace-env",
    workspaceId: "team",
    scope: "workspace" as const,
    name: "开发",
    revision: 1,
    createdAt: "",
    updatedAt: "",
    capabilitiesConfigured: true,
    capabilities: [{ kind: "skill" as const, name: "", ref: savedRef, digest: "sha256:saved", workspaceId: "team" }],
  };
  vi.stubGlobal("fetch", vi.fn(async (input: string) => {
    const path = new URL(input, "http://console.test").pathname;
    if (path === "/api/v1/auth/me") {
      return new Response(JSON.stringify({ code: "ok", info: "", data: { userId: "alice", isAdmin: true } }), { headers: { "Content-Type": "application/json" } });
    }
    if (path.endsWith("/environments")) {
      return new Response(JSON.stringify({ code: "ok", info: "", data: [environment] }), { headers: { "Content-Type": "application/json" } });
    }
    if (path.endsWith("/environments/details")) {
      return new Response(JSON.stringify({ code: "ok", info: "", data: [{ environmentId: environment.id, variables: [], values: [], users: [] }] }), { headers: { "Content-Type": "application/json" } });
    }
    if (path === "/api/v1/marketplace/asset-get" || path === "/api/v1/marketplace/asset-list") {
      const url = new URL(input, "http://console.test");
      if (path === "/api/v1/marketplace/asset-list") {
        expect(url.searchParams.get("workspaceId")).toBe("team");
      }
      const asset = {
        id: assetId, kind: "skill", name: "draft-skill", displayName: "Draft Skill", scope: "public",
        status: "active", builtin: false, authorUserId: "alice", maintainerUserIds: [],
        latestVersion: "0.0.0-saved.4ac6870b899a",
        releases: [{ id: "r1", assetId, version: "0.0.0-saved.4ac6870b899a", scope: "public", digest: "b".repeat(64), notes: "", publishedBy: "alice", publishedAt: "2026-10-01T00:00:00Z", content: {} }],
        tagRevision: 1, revision: 1, createdAt: "2026-10-01T00:00:00Z", updatedAt: "2026-10-01T00:00:00Z",
      };
      const items = path === "/api/v1/marketplace/asset-list" && url.searchParams.get("scope") !== "public" ? [] : [asset];
      return new Response(JSON.stringify({ code: "ok", info: "", data: path === "/api/v1/marketplace/asset-get" ? asset : items, ...(path === "/api/v1/marketplace/asset-list" ? { total: items.length } : {}) }), { headers: { "Content-Type": "application/json" } });
    }
    return new Response(JSON.stringify({ code: "ok", info: "", data: [], total: 0 }), { headers: { "Content-Type": "application/json" } });
  }));
  const api = new HttpFusionAgentsApi("team");
  const [env] = await api.listEnvironments();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <FusionAgentsApiProvider api={api} scope="team">
        <MemoryRouter initialEntries={["/w/team/agents/environments"]}>
          <Routes>
            <Route path="/w/:workspaceId/agents/environments" element={<EnvironmentDialog env={env} scope="full" onClose={vi.fn()} />} />
          </Routes>
        </MemoryRouter>
      </FusionAgentsApiProvider>
    </QueryClientProvider>,
  );
  await waitFor(() => expect(screen.getByText(/Draft Skill|draft-skill/)).toBeTruthy());
  expect(screen.queryByText(/0\.0\.0-saved/)).toBeNull();
  await userEvent.setup().click(screen.getByRole("button", { name: "选择 MCP / Skill" }));
  const pickerDialog = await screen.findByRole("dialog", { name: "选择 MCP / Skill" });
  expect(await within(pickerDialog).findByText(/Draft Skill/)).toBeTruthy();
  expect(screen.queryByText(/0\.0\.0-saved/)).toBeNull();
});

// @vitest-environment jsdom
// 编辑页的“API 调用”分区：4 个开放端点目录、curl 示例与关联 OpenAPI 密钥汇总。

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import * as httpApi from "../../lib/http-api";
import * as keysApi from "../../lib/openapi-keys-api";
import type { AuthIdentity } from "../../lib/types";
import { FusionAgentsRoutes } from "./routes";

vi.mock("../../lib/openapi-keys-api", async (original) => ({
  ...(await original<typeof import("../../lib/openapi-keys-api")>()),
  listOpenApiKeys: vi.fn(),
}));

const admin: AuthIdentity = { userId: "u1", displayName: "管理员", isAdmin: false, workspaceMemberships: [{ workspaceId: "w1", role: "workspace_admin" }] };
const member: AuthIdentity = { userId: "u2", displayName: "成员", isAdmin: false, workspaceMemberships: [{ workspaceId: "w1", role: "workspace_member" }] };
const viewer: AuthIdentity = { userId: "u3", displayName: "只读", isAdmin: false, workspaceMemberships: [{ workspaceId: "w1", role: "workspace_viewer" }] };

const flowKey: keysApi.OpenApiKey = {
  id: "key-flow-1",
  workspaceId: "w1",
  name: "CI 发布调用",
  displayPrefix: "fok_keyflow1_...",
  hashScheme: "fok_v1",
  revision: 1,
  createdBy: "u1",
  ownerActive: true,
  status: "active",
  createdAt: "2026-11-01T00:00:00Z",
  expiresAt: "2027-02-01T00:00:00Z",
  grants: [{ scope: "automation:runs:create", resourceType: "automation_flow", resourceIds: ["daily-release"] }],
};

async function renderEditor(path: string, identity: AuthIdentity, api = new MockFusionAgentsApi({ stepMs: 0 })) {
  const getFlow = api.getFlow.bind(api);
  api.getFlow = async (id, revision) => ({ ...await getFlow(id, revision), workspaceId: "w1" });
  const listEnvironments = api.listEnvironments.bind(api);
  api.listEnvironments = async () => (await listEnvironments()).map((environment) => ({ ...environment, workspaceId: "w1" }));
  vi.spyOn(httpApi, "getCurrentIdentity").mockResolvedValue(identity);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["auth", "me"], identity);
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/w/w1/agents/${path}`]}>
        <Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  await userEvent.setup().click(await screen.findByRole("button", { name: "API 调用与令牌" }));
  return api;
}

beforeAll(() => import("./flow-editor-page"), 30_000);

beforeEach(() => {
  vi.mocked(keysApi.listOpenApiKeys).mockResolvedValue([]);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("Flow API section", () => {
  it("lists all 4 exposed Automation endpoints and shows the live curl example", async () => {
    await renderEditor("flows/daily-release", admin);
    const example = await screen.findByLabelText("API 调用示例");
    expect(example.textContent).toContain("/api/v1/agent-flows/run-create");
    for (const endpoint of [
      "/api/v1/agent-flows/run-create",
      "/api/v1/agent-flows/run-receipt",
      "/api/v1/cowork/run-get",
      "/api/v1/cowork/run-list",
    ]) {
      expect(screen.getByText(endpoint)).toBeTruthy();
    }
    const createLink = await screen.findByRole("link", { name: "创建并授权密钥" });
    expect(createLink.getAttribute("href")).toBe("/w/w1/openapi-keys/new?scope=automation%3Aruns%3Acreate&resourceType=automation_flow&resourceId=daily-release");
  });

  it("hides API access on unpublished flows in the editor", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const getFlow = api.getFlow.bind(api);
    api.getFlow = async (id, revision) => ({ ...await getFlow(id, revision), workspaceId: "w1" });
    const listEnvironments = api.listEnvironments.bind(api);
    api.listEnvironments = async () => (await listEnvironments()).map((environment) => ({ ...environment, workspaceId: "w1" }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(["auth", "me"], admin);
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/w/w1/agents/flows/weekly"]}>
          <Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByLabelText("名称")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "API 调用与令牌" })).toBeNull();
  });

  it.each([["member", member], ["viewer", viewer]] as const)("shows authorized OpenAPI keys in read-only mode to %s", async (_role, identity) => {
    vi.mocked(keysApi.listOpenApiKeys).mockResolvedValue([flowKey]);
    await renderEditor("flows/daily-release", identity);
    expect(await screen.findByText("CI 发布调用")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "创建并授权密钥" })).toBeNull();
    expect(screen.getByText(/由工作区管理员/)).toBeTruthy();
  });
});

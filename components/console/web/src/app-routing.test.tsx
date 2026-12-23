// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter, Outlet, useLocation, useParams } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./app";
import { getKnowledgeBaseMetadata, getMarketplaceAsset, listMarketplaceAssets } from "./lib/http-api";
import { colleagueApi } from "./lib/colleague-api";
vi.mock("./lib/colleague-api", () => ({ colleagueApi: {
  get: vi.fn().mockResolvedValue({ id: "worker", name: "还原验收员工", kind: "specialist", responsibility: "核对发布", revision: 1, lifecycle: "active", status: "ready", reasons: [] }),
  records: vi.fn().mockResolvedValue({ items: [], total: 0, page: 1, size: 3 }),
  experience: vi.fn().mockResolvedValue({ items: [], nextCursor: "" }),
} }));

vi.mock("./components/product-shell", () => ({ ProductShell: () => <><span data-testid="workspace-id">{useParams().workspaceId}</span><span data-testid="shell-location">{useLocation().pathname}{useLocation().search}</span><Outlet /></> }));
vi.mock("./lib/auth-api", async (importOriginal) => {
  const { useQuery } = await import("@tanstack/react-query");
  const getCurrentIdentity = vi.fn().mockResolvedValue({ userId: "admin", displayName: "Admin", isAdmin: true, workspaceMemberships: [{ workspaceId: "4aa4dc25-9660-4de7-bb0c-0f91f832eae9", workspaceName: "Public", role: "workspace_admin" }] });
  return {
    ...await importOriginal<typeof import("./lib/auth-api")>(),
    getCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: getCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
    getOnboardingState: vi.fn().mockResolvedValue({ setupCompleted: true, tourCompleted: true, revision: 1, version: 1 }),
    onboardingKey: (id: string) => ["account", "onboarding", id],
  };
});
vi.mock("./lib/http-api", async (importOriginal) => ({
  ...await importOriginal<typeof import("./lib/http-api")>(),
  getKnowledgeBaseMetadata: vi.fn(),
  getMarketplaceAsset: vi.fn(),
  listMarketplaceAssets: vi.fn().mockResolvedValue([]),
}));
vi.mock("./pages/account-profile-page", () => ({ AccountProfilePage: () => <><h1>Account profile route</h1><span data-testid="profile-location">{useLocation().pathname}{useLocation().hash}</span></> }));
vi.mock("./pages/marketplace-agent-detail-page", () => ({ MarketplaceAgentDetailPage: () => <><h1>Hub release {useParams().assetId}</h1><output data-testid="agent-definition-location">{useLocation().pathname}{useLocation().search}</output></> }));
vi.mock("./pages/connectors-page", () => ({ ConnectorsPage: () => <div>Connector catalog route</div> }));
vi.mock("./pages/marketplace-page", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./pages/marketplace-page")>();
  return { ...actual, MarketplacePage: () => {
    const location = useLocation();
    return new URLSearchParams(location.search).get("type") === "environment"
      ? <actual.MarketplacePage />
      : <span data-testid="marketplace-location">{location.pathname}{location.search}</span>;
  } };
});
vi.mock("./pages/settings-page", () => ({ SettingsPage: () => <div>Platform settings route</div> }));
vi.mock("./pages/development-environments-page", () => ({ DevelopmentEnvironmentsPage: () => <><div>Development environments route</div><span data-testid="sandbox-location">{useLocation().pathname}{useLocation().search}</span></> }));
vi.mock("./pages/task-detail-page", () => ({ TaskDetailPage: () => <div>ACP task session route</div> }));
vi.mock("./pages/workspace-chat-page", () => ({ WorkspaceChatPage: () => <h1>Workspace Chat route</h1> }));
vi.mock("./pages/flows-page", () => ({
  FlowsPage: ({ context }: { context?: "workflow" | "marketplace" }) => <><h1>{context === "marketplace" ? "Marketplace Flow route" : "Workflow Flow route"}</h1><span data-testid="flow-location">{useLocation().pathname}{useLocation().search}</span></>,
  FlowDetailPage: ({ context }: { context?: "workflow" | "marketplace" }) => <><h1>{context === "marketplace" ? "Marketplace Flow detail route" : "Workflow Flow detail route"} {useParams().flowId}</h1><span data-testid="flow-detail-location">{useLocation().pathname}{useLocation().search}</span></>,
}));
vi.mock("./pages/worknodes-page", () => ({
  WorkNodesPage: ({ context }: { context?: "workflow" | "marketplace" }) => <><h1>{context === "marketplace" ? "Marketplace WorkNode route" : "Workflow WorkNode route"}</h1><span data-testid="worknode-location">{useLocation().pathname}{useLocation().search}</span></>,
  WorkNodesDetailPage: ({ context }: { context?: "workflow" | "marketplace" }) => <><h1>{context === "marketplace" ? "Marketplace WorkNode detail route" : "Workflow WorkNode detail route"} {useParams().worknodeName}</h1><span data-testid="worknode-detail-location">{useLocation().pathname}{useLocation().search}</span></>,
}));

vi.mock("./pages/knowledge-page", () => ({
  KnowledgeHomePage: () => <><h1>Knowledge home route</h1><span data-testid="knowledge-location">{useLocation().pathname}{useLocation().search}</span></>,
  KnowledgeBasePage: () => <h1>Knowledge base route</h1>,
  KnowledgeProjectPage: () => <h1>Knowledge project route</h1>,
  KnowledgeDecisionsPage: () => <h1>Knowledge decisions route</h1>,
}));

afterEach(cleanup);

function renderApp(path: string) {
  return render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[path]}><App /></MemoryRouter></QueryClientProvider>);
}

describe("legacy settings routes", () => {
  it("removes the old notification connection route without redirecting to Automations", async () => {
    renderApp("/w/platform-engineering/settings/notification-connections");
    expect(await screen.findByRole("heading", { name: "Workspace Chat route" })).toBeTruthy();
  });

  it("MCP新建路由进入独立接入页，new不会被当作资源ID", async () => {
    renderApp("/w/platform-engineering/marketplace/mcps/new");
    expect(await screen.findByRole("heading", { name: "添加 MCP 服务" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "本地 MCP" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it.each([
    ["/account", "/account/profile"],
    ["/account/profile", "/account/profile"],
    ["/account/login-methods", "/account/profile#login-methods"],
  ])("opens the account profile from %s", async (path, expected) => {
    renderApp(path);
    expect((await screen.findByTestId("profile-location")).textContent).toBe(expected);
    expect(screen.getByRole("heading", { name: "Account profile route" })).toBeTruthy();
  });

  it.each(["", "public", "workspace"])("旧连接器入口进入 MCP 市场，保留有效范围 %s", async scope => {
    renderApp(`/w/platform-engineering/cowork/connectors${scope ? `?scope=${scope}` : ""}`);
    expect((await screen.findByTestId("marketplace-location")).textContent).toBe(`/w/platform-engineering/marketplace?type=mcp${scope ? `&scope=${scope}` : ""}`);
  });

  it("makes Chat the default platform and workspace entry", async () => {
    const first = renderApp("/");
    expect(await screen.findByRole("heading", { name: "Workspace Chat route" })).toBeTruthy();
    expect(screen.getByTestId("workspace-id").textContent).toBe("4aa4dc25-9660-4de7-bb0c-0f91f832eae9");
    first.unmount();
    renderApp("/w/platform-engineering");
    expect(await screen.findByRole("heading", { name: "Workspace Chat route" })).toBeTruthy();
  });

  it("retired role prototype URL returns to the authenticated Chat route", async () => {
    renderApp("/demo/role-console");
    expect(await screen.findByRole("heading", { name: "Workspace Chat route" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "早上好，Alex。" })).toBeNull();
    expect(screen.getByTestId("workspace-id").textContent).toBe("4aa4dc25-9660-4de7-bb0c-0f91f832eae9");
  });

  it("redirects model credentials to Connectors", async () => {
    renderApp("/w/platform-engineering/settings/model-credentials");
    expect(await screen.findByText("Connector catalog route")).toBeTruthy();
  });

  it("redirects deployment configuration to the single Settings page", async () => {
    renderApp("/w/platform-engineering/settings/git-services");
    expect(await screen.findByText("Platform settings route")).toBeTruthy();
  });

  it("routes the development environment", async () => {
    renderApp("/w/platform-engineering/development-environments");
    expect(await screen.findByText("Development environments route")).toBeTruthy();
  });

  it("redirects the legacy local-machine URL to the cloud Agent Sandbox", async () => {
    renderApp("/w/platform-engineering/local-machine");
    expect(await screen.findByText("Development environments route")).toBeTruthy();
    expect(screen.getByTestId("workspace-id").textContent).toBe("platform-engineering");
    expect(screen.getByTestId("sandbox-location").textContent).toBe("/w/platform-engineering/development-environments");
  });







  it("redirects the retired Runtime Agent IDE route to the ACP Task session", async () => {
    renderApp("/w/platform-engineering/runtimes/task-1/agent");
    expect(await screen.findByText("ACP task session route")).toBeTruthy();
  });

  it("uses Knowledge as the canonical route and redirects Marketplace legacy URLs", async () => {
    const canonical = renderApp("/w/platform-engineering/knowledge");
    expect(await screen.findByRole("heading", { name: "Knowledge home route" })).toBeTruthy();
    canonical.unmount();

    const detail = renderApp("/w/platform-engineering/knowledge/bases/base-a");
    expect(await screen.findByRole("heading", { name: "Knowledge base route" })).toBeTruthy();
    detail.unmount();

    const legacyHome = renderApp("/w/platform-engineering/marketplace?type=knowledge&scope=public");
    expect(await screen.findByRole("heading", { name: "Knowledge home route" })).toBeTruthy();
    expect(screen.getByTestId("knowledge-location").textContent).toBe("/w/platform-engineering/knowledge?view=public");
    legacyHome.unmount();

    renderApp("/w/platform-engineering/marketplace/knowledge/base-a");
    expect(await screen.findByRole("heading", { name: "Knowledge base route" })).toBeTruthy();
  });

  it("keeps Flow and WorkNode assets on their dedicated routes without changing Cowork flows", async () => {
    const flowList = renderApp("/w/platform-engineering/flows?scope=workspace&filter=mine");
    expect(await screen.findByRole("heading", { name: "Workflow Flow route" })).toBeTruthy();
    expect(screen.getByTestId("flow-location").textContent).toBe("/w/platform-engineering/flows?scope=workspace&filter=mine");
    flowList.unmount();

    const flowDetail = renderApp("/w/platform-engineering/flows/release-notes?mode=edit&revision=4");
    expect(await screen.findByRole("heading", { name: "Workflow Flow detail route release-notes" })).toBeTruthy();
    expect(screen.getByTestId("flow-detail-location").textContent).toBe("/w/platform-engineering/flows/release-notes?mode=edit&revision=4");
    flowDetail.unmount();

    const workNodeList = renderApp("/w/platform-engineering/worknodes?scope=invalid");
    expect(await screen.findByRole("heading", { name: "Workflow WorkNode route" })).toBeTruthy();
    expect(screen.getByTestId("worknode-location").textContent).toBe("/w/platform-engineering/worknodes?scope=invalid");
    workNodeList.unmount();

    const workNodeDetail = renderApp("/w/platform-engineering/worknodes/review-code?mode=edit&tab=source");
    expect(await screen.findByRole("heading", { name: "Workflow WorkNode detail route review-code" })).toBeTruthy();
    expect(screen.getByTestId("worknode-detail-location").textContent).toBe("/w/platform-engineering/worknodes/review-code?mode=edit&tab=source");
    workNodeDetail.unmount();
  });
});

it("restores the same Employee definition route and preserves its pinned version and employee context", async () => {
  renderApp("/w/platform-engineering/marketplace/agents/published-agent?version=1.0.0&employee=worker");
  expect(await screen.findByRole("heading", { name: "Hub release published-agent" })).toBeTruthy();
  expect(screen.getByTestId("agent-definition-location").textContent).toBe("/w/platform-engineering/my-ai/agents/published-agent?version=1.0.0&employee=worker");
});
it("mounts the real Employee workspace through its production route", async () => {
  renderApp("/w/platform-engineering/my-ai?section=employees&employee=worker&tab=overview");
  expect(await screen.findByRole("heading", { name: /还原验收员工/ })).toBeTruthy();
  expect(await screen.findByRole("tab", { name: /教它做事/ })).toBeTruthy();
  expect(colleagueApi.get).toHaveBeenCalledWith({ ownerId: "admin", workspaceId: "platform-engineering", employeeId: "worker" }, expect.any(AbortSignal));
});

it.each([
  "marketplace?type=knowledge&scope=self",
  "marketplace/templates/template-a?scope=self",
  "marketplace/flows/flow-a?scope=",
  "marketplace/worknodes/node-a?scope=unknown",
  "marketplace/agents/agent-a?scope=self",
  "marketplace/skills/skill-a?scope=public&scope=workspace",
  "marketplace/mcps/new?scope=workspace&scope=workspace",
  "marketplace/mcps/mcp-a?scope=self",
  "cowork/connectors?scope=self",
  "my-ai?section=market&scope=self",
  "my-ai?section=creations&scope=self",
  "my-ai/agents/new?scope=self",
  "my-ai/agents/agent-a?scope=self",
])("拒绝 Marketplace 路由 %s 的无效范围", async suffix => {
  const path = `/w/platform-engineering/${suffix}`;
  vi.clearAllMocks();
  renderApp(path);
  expect((await screen.findByRole("alert")).textContent).toContain("能力市场范围无效");
  expect(screen.getByTestId("shell-location").textContent).toBe(path);
  expect(listMarketplaceAssets).not.toHaveBeenCalled();
  expect(getMarketplaceAsset).not.toHaveBeenCalled();
});

it.each([
  "knowledge?scope=self",
  "knowledge?create=1&scope=",
  "knowledge/bases/base-a?scope=all",
  "knowledge/bases/base-a/documents/doc-a?scope=workspace&scope=public",
  "knowledge/projects/project-a?scope=unknown",
  "knowledge/projects/project-a/pages/overview?scope=self",
  "knowledge/projects/project-a/decisions?scope=self",
])("拒绝 Knowledge 路由 %s 的无效范围", async suffix => {
  const path = `/w/platform-engineering/${suffix}`;
  vi.clearAllMocks();
  renderApp(path);
  expect((await screen.findByRole("alert")).textContent).toContain("Knowledge 范围无效");
  expect(screen.getByTestId("shell-location").textContent).toBe(path);
  expect(screen.getByRole("link", { name: "打开目录" }).getAttribute("href")).toBe("/w/platform-engineering/knowledge");
  expect(getKnowledgeBaseMetadata).not.toHaveBeenCalled();
});

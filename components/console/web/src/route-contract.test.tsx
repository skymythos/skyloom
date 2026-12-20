// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Outlet, useLocation, useParams } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./app";
vi.mock("./lib/colleague-api", () => ({ colleagueApi: {
  get: vi.fn().mockResolvedValue({ id: "worker", name: "还原验收员工", kind: "specialist", responsibility: "核对发布", revision: 1, lifecycle: "active", status: "ready", reasons: [] }),
  records: vi.fn().mockResolvedValue({ items: [], total: 0, page: 1, size: 3 }),
  experience: vi.fn().mockResolvedValue({ items: [], nextCursor: "" }),
} }));

vi.mock("./components/product-shell", () => ({ ProductShell: () => <><span data-testid="workspace-id">{useParams().workspaceId}</span><Outlet /></> }));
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
  return render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[path]}><App /><LocationProbe /></MemoryRouter></QueryClientProvider>);
}

function LocationProbe(){const l=useLocation();return <output data-testid="contract-location">{l.pathname}{l.search}{l.hash}</output>}
// 真实 App 路由契约；目标页为探针替身，不计目标业务动作验收。
describe("canonical route scope contracts",()=>{
 it.each([
 ["/account","/account/profile"],
 ["/w/workspace-b","/w/workspace-b/chat"],
 ["/w/workspace-b/local-machine","/w/workspace-b/development-environments"],
 ["/w/workspace-b/cowork/connectors","/w/workspace-b/marketplace?type=mcp"],
 ["/w/workspace-b/runtimes/task-b/agent","/w/workspace-b/tasks/task-b"],
 ["/w/workspace-b/marketplace/knowledge/base-b","/w/workspace-b/knowledge/bases/base-b"],
 ["/w/workspace-b/settings/llm-gateways","/w/workspace-b/settings?section=gateways"],
 ["/w/workspace-b/settings/model-credentials","/w/workspace-b/connectors"],
 ["/w/workspace-b/settings/git-services","/w/workspace-b/settings?section=git"],
 ["/w/workspace-b/settings/sandbox-runtime","/w/workspace-b/settings?section=sandbox"],
 ])("preserves workspace-b route parameters at %s",async(path,target)=>{
  renderApp(path);await waitFor(()=>expect(screen.getByTestId('contract-location').textContent).toBe(target));
  if(path.startsWith('/w/'))expect((await screen.findByTestId('workspace-id')).textContent).toBe('workspace-b');
 },15000);
});
vi.mock("./pages/my-ai/my-ai-page", () => ({ MyAiPage: ({ownerId,workspaceId,onStartCollaboration}:{ownerId:string;workspaceId:string;onStartCollaboration:(employee:{id:string})=>void}) => <><output data-testid="my-ai-owner">{ownerId}:{workspaceId}</output><button onClick={()=>onStartCollaboration({id:'employee-b'})}>contract collaborate</button></> }));
vi.mock("./pages/login-page", () => ({ LoginPage: () => <h1>contract login</h1> }));
import { fireEvent } from "@testing-library/react";
import { getCurrentIdentity } from "./lib/auth-api";
it("MyAiRoute passes authenticated owner and route workspace then starts collaboration with the chosen employee",async()=>{
 renderApp('/w/workspace-b/my-ai');expect((await screen.findByTestId('my-ai-owner')).textContent).toBe('admin:workspace-b');
 fireEvent.click(screen.getByRole('button',{name:'contract collaborate'}));
 await waitFor(()=>expect(screen.getByTestId('contract-location').textContent).toBe('/w/workspace-b/chat?mode=agent&employeeId=employee-b'));
});
it.each(['/','/w/workspace-b/my-ai'])('identity failure blocks personal owner scope at %s',async(path)=>{
 vi.mocked(getCurrentIdentity).mockRejectedValueOnce(new Error('unauthorized'));
 renderApp(path);if(path==='/'){await screen.findByRole('heading',{name:'contract login'});expect(screen.getByTestId('contract-location').textContent).toBe('/login')}else{expect(await screen.findByRole('alert')).toBeTruthy();expect(screen.getByTestId('contract-location').textContent).toBe(path)}
 expect(screen.queryByTestId('my-ai-owner')).toBeNull();if(path==='/')expect(screen.queryByTestId('workspace-id')).toBeNull();
});

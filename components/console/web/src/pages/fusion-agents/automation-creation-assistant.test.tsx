// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AgentPageContextProvider } from "../../components/agent-page-context";
import { ConsolePreferencesProvider } from "../../components/console-preferences";
import { TaskCreationProvider, useTaskCreationBinding, type TaskCreationBinding } from "../../components/task-creation-context";
import { autopilotPublishedAgentsList } from "../../api/generated/autopilot/autopilot";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import * as http from "../../lib/http-api";
import { FusionAgentsRoutes } from "./routes";
import { newSchedule } from "../../lib/fusion-agents/schedule";

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn());
vi.mock("../../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../../lib/http-api", async original => ({
  ...await original<typeof import("../../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity, listCapabilities: vi.fn(), listWorkNodeDefinitions: vi.fn(),
  listManagedRoleModels: vi.fn(), listMarketplaceAssets: vi.fn(), listSkillDrafts: vi.fn(),
  listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(),
}));
vi.mock("../../api/generated/autopilot/autopilot", async original => ({
  ...await original<typeof import("../../api/generated/autopilot/autopilot")>(),
  autopilotPublishedAgentsList: vi.fn(),
}));
const published = { agentId: "ma-review", version: 3, name: "审查员", compatibility: "available", executionDigest: "digest-review" } as const;
const pageOfVersions = { code: "ok", info: "", data: [published] };
let binding: TaskCreationBinding | undefined;
beforeEach(() => {
  vi.resetAllMocks();
  binding = undefined;
  vi.mocked(http.getCurrentIdentity).mockResolvedValue({ userId: "owner", displayName: "Owner", isAdmin: true, workspaceMemberships: [] });
  vi.mocked(http.listCapabilities).mockResolvedValue([]);
  vi.mocked(http.listWorkNodeDefinitions).mockResolvedValue([]);
  vi.mocked(http.listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(http.listSkillDrafts).mockResolvedValue([]);
  vi.mocked(http.listGitConnectors).mockResolvedValue([]);
  vi.mocked(http.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(autopilotPublishedAgentsList).mockResolvedValue(pageOfVersions);
});
afterEach(() => { cleanup(); localStorage.clear(); });

function Probe() {
  binding = useTaskCreationBinding("core-platform");
  const location = useLocation();
  const navigate = useNavigate();
  return <><output data-testid="location">{location.pathname + location.search}</output><button onClick={() => navigate("/w/core-platform/agents/flows/issue-triage?create=1")}>切换自动化</button></>;
}
async function mount(path = "/w/core-platform/agents/flows/weekly?create=1") {
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><AgentPageContextProvider><TaskCreationProvider>
    <Probe /><Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes>
  </TaskCreationProvider></AgentPageContextProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return { api, client, user: userEvent.setup() };
}
async function ready(enterForm = false) {
  await waitFor(() => expect(binding?.read().inventory).toEqual(expect.objectContaining({ status: "ready" })));
  if (enterForm) {
    const tab = screen.queryByRole("tab", { name: "表单自己创建" });
    if (tab) await userEvent.click(tab);
  }
  await screen.findByLabelText("名称");
}
const step = {
  id: "check",
  name: "检查",
  task: "检查 {{text}}",
  managedAgentRef: { agentId: published.agentId, version: published.version },
  dependsOn: [] as string[],
};
const suggestion = (steps: unknown[] = [step], settings = {}) => ({
  stage: "automation",
  source: JSON.stringify({ authoringVersion: 2, name: "助手配置的自动化", mode: steps.length === 1 ? "single" : "multi", steps, ...settings }),
});
async function receive(value: unknown, id: string) {
  await act(async () => { await binding!.receive(JSON.stringify(value), binding!.read().revision, id); });
}

it("发布目录已就绪后，助手候选填入精确版本和任务，草稿不提前保存", async () => {
  const { api } = await mount("/w/core-platform/agents/flows/new?method=form");
  await ready();
  await waitFor(() => expect(binding?.read().configurationInventory).toMatchObject({
    publishedAgents: { status: "success", items: [{ agentId: "ma-review", version: 3 }] },
  }));
  const save = vi.spyOn(api, "saveFlow");
  await receive(suggestion(), "managed-v3");
  expect(await screen.findByDisplayValue("助手配置的自动化")).toBeTruthy();
  expect(screen.getByDisplayValue("检查 {{text}}")).toBeTruthy();
  expect(screen.getByText("审查员 · v3")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
});

it("目录为空时保留未绑定步骤，并可应用明确指定的定时和投递目标", async () => {
  vi.mocked(autopilotPublishedAgentsList).mockResolvedValue({ ...pageOfVersions, data: [] });
  const { user, api } = await mount("/w/core-platform/agents/flows/new?method=form");
  await ready();
  await receive(suggestion([{ ...step, managedAgentRef: undefined }], {
    trigger: { ...newSchedule("Asia/Shanghai"), frequency: "daily", time: "09:00" },
    environmentId: "dev",
    deliverTo: "oc_me",
  }), "no-available-version");
  expect(await screen.findByDisplayValue("助手配置的自动化")).toBeTruthy();
  expect(screen.getByRole("button", { name: "选择发布版本" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => {
    const flow = (await api.listFlows()).find((value) => value.name === "助手配置的自动化");
    expect(flow?.trigger).toMatchObject({ kind: "schedule", time: "09:00" });
    const detail = await api.getFlow(flow!.id);
    expect(detail.steps[0].managedAgentRef).toBeUndefined();
    expect(detail.deliverTo).toBe("oc_me");
  });
});

it("旧 Employee 格式与目录未授权版本不会覆盖手工草稿", async () => {
  await mount("/w/core-platform/agents/flows/new?method=form");
  await ready();
  const name = screen.getByLabelText("名称");
  fireEvent.change(name, { target: { value: "保留手工草稿" } });
  await receive(suggestion([{ ...step, managedAgentRef: undefined, agentRef: { employeeId: "owner", employeeRevision: 1 } }]), "legacy");
  await receive(suggestion([{ ...step, managedAgentRef: { agentId: published.agentId, version: 4 } }]), "unauthorized-version");
  expect(screen.getByDisplayValue("保留手工草稿")).toBeTruthy();
});

it("候选的目录查询期间用户修改草稿时拒绝迟到回填", async () => {
  await mount("/w/core-platform/agents/flows/new?method=form");
  await ready();
  await waitFor(() => expect(binding?.read().configurationInventory).toMatchObject({ publishedAgents: { status: "success" } }));
  let release: (value: typeof pageOfVersions) => void = () => undefined;
  vi.mocked(autopilotPublishedAgentsList).mockImplementationOnce(() => new Promise((resolve) => { release = resolve; }));
  await act(async () => { void binding!.receive(JSON.stringify(suggestion()), binding!.read().revision, "late"); });
  fireEvent.change(screen.getByLabelText("名称"), { target: { value: "后写的草稿" } });
  await act(async () => { release(pageOfVersions); });
  expect(screen.getByDisplayValue("后写的草稿")).toBeTruthy();
});

it("普通编辑不注册创建会话", async () => {
  await mount("/w/core-platform/agents/flows/weekly");
  await screen.findByDisplayValue("周报汇总");
  expect(binding).toBeUndefined();
});

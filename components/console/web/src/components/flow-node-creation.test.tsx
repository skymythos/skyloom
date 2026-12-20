// @vitest-environment jsdom
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { parse } from "yaml";
import { FlowDesignWorkbench } from "./flow-design-workbench";
import { AgentPageContextProvider } from "./agent-page-context";
import { AssistantAuthoringProvider } from "./assistant-authoring-context";
import { ConsolePreferencesProvider, type ConsoleLanguage } from "./console-preferences";
import { flowDraftYAML } from "../lib/flow-registry-definition";
import { listWorkNodeDefinitions, getEmployeeWorkNodeDefinition, type FlowDefinitionView } from "../lib/http-api";
import { colleagueApi } from "../lib/colleague-api";
import type { WorkNodeDefinition, WorkNodeDefinitionSpec } from "../lib/types";

vi.mock("../lib/http-api", () => ({
  listWorkNodeDefinitions: vi.fn(), getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "reviewer", displayName: "Reviewer", workspaceMemberships: [] }),
  listAvailableModels: vi.fn().mockResolvedValue([]), listAgentRuntimeCatalog: vi.fn().mockResolvedValue([]), listCapabilities: vi.fn().mockResolvedValue([]), listMarketplaceAssets: vi.fn().mockResolvedValue([]),
  applyFlowDesignChanges: vi.fn(), extractFlowWorkNode: vi.fn(), getEmployeeWorkNodeDefinition:vi.fn(),
}));
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/colleague-api",()=>({colleagueApi:{list:vi.fn()}}));
const spec: WorkNodeDefinitionSpec = { title: "发布检查", model: "task-default", agentRuntime: "codex", prompt: "Check release configuration.", skills: ["tdd@latest"], mcp: ["github"], unitGate: "contract-check", timeout: "30 min", allowSubagents: true, subagents: [{ name: "reviewer", model: "task-default", prompt: "Review independently." }] };
const catalog: WorkNodeDefinition[] = [
  { name: "review-node", tags: { latest: "2.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", digest: "a".repeat(64), publishedAt: "2026-11-01T00:00:00Z", notes: "First", spec }, { version: "2.0.0", digest: "b".repeat(64), publishedAt: "2026-11-01T00:00:00Z", notes: "Latest", spec: { ...spec, prompt: "Latest release instructions." } }] },
  { name: "delivery-node", tags: { latest: "1.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", digest: "c".repeat(64), publishedAt: "2026-11-01T00:00:00Z", notes: "Delivery", spec: { ...spec, title: "整理交付", employee:{id:"employee-delivery"}, prompt:"",model:"",agentRuntime:"",skills:[],mcp:[],allowSubagents:false,subagents:[] } }] },
];
const definition: FlowDefinitionView = { scope: "workspace_private", workspaceId: "ws", name: "release-flow", tags: {}, tagRevision: 0, releases: [], draft: { revision: 1, updatedAt: "2026-11-01T00:00:00Z", spec: { title: "发布流程", worknodes: [
  { id: "review", title: "上线前检查", kind: "template", template: { name: "review-node", version: "1.0.0", digest: "a".repeat(64) }, inputs: ["plan"], outputs: ["report"] },
  { id: "deliver", title: "交付", kind: "generated", prompt: "Deliver.", model: "task-default", dependsOn: ["review"], outputs: ["result"] },
] } } };
function Harness({ editable, flow = definition }: { editable: boolean; flow?: FlowDefinitionView }) {
  const [yaml, setYAML] = useState(() => flowDraftYAML(flow));
  return <><FlowDesignWorkbench workspaceId="ws" definition={flow} editable={editable} yaml={yaml} onYAMLChange={setYAML} onSave={async () => false} saving={false} onReload={async () => {}} /><output aria-label="草稿 YAML">{yaml}</output></>;
}
function mount(editable = true, language: ConsoleLanguage = "zh-CN", flow = definition) {
  localStorage.setItem("fusion-language", language);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter><AgentPageContextProvider><AssistantAuthoringProvider><Harness editable={editable} flow={flow} /></AssistantAuthoringProvider></AgentPageContextProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
}
const currentSpec = () => parse(screen.getByLabelText("草稿 YAML").textContent ?? "").spec;
beforeEach(() => {
 vi.mocked(listWorkNodeDefinitions).mockResolvedValue(catalog);
 vi.mocked(getEmployeeWorkNodeDefinition).mockImplementation(async (_ws,id)=>({employeeId:id,displayName:id==="employee-a"?"来源 A 员工":"交付员工",spec}));
 vi.mocked(colleagueApi.list).mockResolvedValue({items:[{id:"employee-delivery",ownerUserId:"reviewer",name:"交付员工",kind:"specialist",lifecycle:"active",revision:1,responsibility:"交付",status:"ready",reasons:[],configuration:{responsibility:"交付",instructions:"Deliver.",capabilities:[]}}],page:1,size:20,total:1});
});
afterEach(() => { cleanup(); vi.clearAllMocks(); localStorage.clear(); });

it.each(["zh-CN", "en"] as const)("%s 添加节点统一入口区分直接创建和引用，引用显示完整只读执行定义", async language => {
  mount(true, language);
  const english = language === "en";
  const user = userEvent.setup();
  await screen.findByText("Latest release instructions.");
  expect(screen.queryByRole("textbox",{name:"Prompt"})).toBeNull();
  expect(screen.getAllByText("review-node").length).toBeGreaterThan(0);
  const region = screen.getByRole("region", { name: english ? "Referenced node execution definition" : "引用节点的执行定义" });
  for (const value of ["tdd@latest", "github", "Review independently.", "contract-check", "30 min"]) expect(region.textContent).toContain(value);
  expect(screen.queryByRole("button", { name: english ? "Reference WorkNode" : "引用 WorkNode" })).toBeNull();
  await user.click(screen.getByRole("button", { name: english ? "Add node" : "添加节点" }));
  expect(screen.getByRole("menuitem", { name: english ? /Create directly/ : /直接创建/ })).toBeTruthy();
  expect(screen.getByRole("menuitem", { name: english ? /Reference an existing Task Node/ : /引用已有 Task Node/ })).toBeTruthy();
});

it("直接创建默认进入直配配置，也可切换到雇佣员工模式从 Employee 选择 Agent", async () => {
  mount(); const user = userEvent.setup();
  await screen.findByText("Latest release instructions.");
  await user.click(screen.getByRole("button", { name: "添加节点" }));
  await user.click(screen.getByRole("menuitem", { name: /直接创建/ }));
  const inspector = screen.getByRole("complementary");
  expect(within(inspector).queryByRole("radio", { name: "内嵌 Agent" })).toBeNull();
  expect(within(inspector).getByRole("tab", { name: "直接配置" }).getAttribute("aria-selected")).toBe("true");
  expect(within(inspector).getByRole("textbox", { name: "Prompt" })).toBeTruthy();
  await user.click(within(inspector).getByRole("tab", { name: "雇佣员工" }));
  expect(within(inspector).queryByRole("textbox", { name: "Prompt" })).toBeNull();
  expect(within(inspector).getByRole("button", { name: "新建 Agent" })).toBeTruthy();
  await user.click(within(inspector).getByRole("button",{name:"选择 Agent"}));
  await user.click(await screen.findByRole("radio",{name:"交付员工"}));
  await user.click(screen.getByRole("button",{name:"分配到节点"}));
  const nodes = currentSpec().worknodes;
  expect(nodes).toHaveLength(3);
  expect(nodes[2]).toMatchObject({ kind: "generated", employee: { id: "employee-delivery" } });
  expect(nodes[2].model).toBeUndefined();
  expect(nodes[2].prompt).toBeUndefined();
  expect(nodes[2].allowSubagents).toBeUndefined();
  expect(nodes[2].template).toBeUndefined();
});

it("更换引用保留节点 ID、名称、输入输出和连边，不修改库定义", async () => {
  mount(); const user = userEvent.setup();
  await screen.findByText("Latest release instructions.");
  await user.click(screen.getByRole("button", { name: "更换引用" }));
  await user.click(screen.getByRole("radio", { name: /整理交付/ }));
  await user.click(screen.getByRole("button", { name: "引用" }));
  expect(currentSpec().worknodes).toEqual([
    expect.objectContaining({ id: "review", title: "上线前检查", template: { name: "delivery-node" }, inputs: ["plan"], outputs: ["report"] }),
    expect.objectContaining({ id: "deliver", dependsOn: ["review"] }),
  ]);
  expect(await within(screen.getByRole("complementary")).findByText("交付员工")).toBeTruthy();
  expect(catalog[0].name).toBe("review-node");
});

it("重新选择同一引用不把固定版本和 digest 偷换成 latest，改名只影响 Flow 内 title", async () => {
  mount(true, "zh-CN", { ...definition, draft: { ...definition.draft!, spec: { ...definition.draft!.spec, worknodes: definition.draft!.spec.worknodes.map(node => node.id === "review" ? { ...node, model: "pinned-model", agentRuntime: "pinned-runtime" } : node) } } }); const user = userEvent.setup();
  await screen.findByText("Latest release instructions.");
  const original = currentSpec().worknodes[0];
  const name = screen.getByRole("textbox", { name: "节点名称" });
  await user.clear(name); await user.type(name, "人工复核");
  await user.click(screen.getByRole("button", { name: "更换引用" }));
  await user.click(screen.getByRole("button", { name: "引用" }));
  expect(currentSpec().worknodes[0]).toEqual({ ...original, title: "人工复核" });
});

it("显式来源区分同名公开节点，重选保留内部 digest，切换来源写入 workspaceId", async () => {
  const publicNodes: WorkNodeDefinition[] = ["a", "b"].map(source => ({ ...catalog[0], workspaceId: `source-${source}`, scope: "public", releases: catalog[0].releases.map(release => ({ ...release, spec: source==="a" ? {...catalog[1].releases[0].spec,title:"来源 A",employee:{id:"employee-a"}} : { ...release.spec, title: `来源 ${source.toUpperCase()}`, prompt: `Instructions from ${source}.` } })) }));
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([catalog[0], ...publicNodes]);
  const template = { name: "review-node", workspaceId: "source-b", digest: "a".repeat(64) };
  const flow: FlowDefinitionView = { ...definition, draft: { ...definition.draft!, spec: { ...definition.draft!.spec, worknodes: [{ ...definition.draft!.spec.worknodes[0], template }] } } };
  mount(true, "zh-CN", flow);
  const user = userEvent.setup();
  expect(await screen.findByText("Instructions from b.")).toBeTruthy();
  expect(screen.getByRole("link", { name: "查看 Task Node 定义" }).getAttribute("href")).toContain("sourceWorkspaceId=source-b");
  await user.click(screen.getByRole("button", { name: "更换引用" }));
  await user.click(screen.getByRole("button", { name: "引用" }));
  expect(currentSpec().worknodes[0].template).toEqual(template);
  await user.click(screen.getByRole("button", { name: "更换引用" }));
  await user.click(screen.getByRole("radio", { name: /来源 A/ }));
  await user.click(screen.getByRole("button", { name: "引用" }));
  expect(currentSpec().worknodes[0].template).toEqual({ name: "review-node", workspaceId: "source-a" });
  for (const key of ["employee","model","prompt","agentRuntime","skills","mcp"]) expect(currentSpec().worknodes[0]).not.toHaveProperty(key);
  expect(await within(screen.getByRole("complementary")).findByText("来源 A 员工")).toBeTruthy();
});

it("新引用直接使用最新保存内容，无需发布或指定版本", async () => {
  mount(); const user = userEvent.setup();
  await screen.findByText("Latest release instructions.");
  await user.click(screen.getByRole("button", { name: "添加节点" }));
  await user.click(screen.getByRole("menuitem", { name: /引用已有 Task Node/ }));
  await user.click(screen.getByRole("button", { name: "引用" }));
  const node = currentSpec().worknodes.at(-1);
  expect(node.template).toEqual({ name: "delivery-node" });
  for (const key of ["employee","model","prompt","agentRuntime","skills","mcp"]) expect(node).not.toHaveProperty(key);
  expect(await within(screen.getByRole("complementary")).findByText("交付员工")).toBeTruthy();
});

it("目录失败可重试，不能伪装为空目录或开放引用提交", async () => {
  vi.mocked(listWorkNodeDefinitions).mockRejectedValueOnce(new Error("Catalog unavailable"));
  mount(); const user = userEvent.setup();
  await screen.findByRole("button", { name: "重试" });
  await user.click(screen.getByRole("button", { name: "添加节点" }));
  await user.click(screen.getByRole("menuitem", { name: /引用已有 Task Node/ }));
  const dialog = screen.getByRole("dialog");
  expect((within(dialog).getByRole("button", { name: "引用" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(within(dialog).getByRole("button", { name: "重试" }));
  expect(await within(dialog).findByRole("radio", { name: /整理交付/ })).toBeTruthy();
});

it("仅有保存内容的 Task Node 可以引用，并优先读取最新保存定义", async () => {
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{ name: "review-node", releases: [], tags: {}, tagRevision: 0, draft: { revision: 3, updatedAt: "2026-11-01T00:00:00Z", spec: { ...spec, prompt: "Latest saved instructions." } } }]);
  mount();
  await screen.findByText("Latest saved instructions.");
  expect(screen.queryByRole("textbox",{name:"Prompt"})).toBeNull();
  expect(screen.queryByText(/review-node@/)).toBeNull();
});

it("引用不存在时显示错误而非其他资源的定义", async () => {
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([]);
  mount();
  expect(await screen.findByText("无法读取引用节点，请检查名称与访问权限。")).toBeTruthy();
  expect(screen.queryByRole("textbox", { name: "Prompt" })).toBeNull();
});

it("只读 Flow 可以查看完整引用定义，但不能添加、更换或移除节点", async () => {
  mount(false);
  await screen.findByText("Latest release instructions.");
  expect(screen.queryByRole("textbox",{name:"Prompt"})).toBeNull();
  for (const name of ["添加节点", "更换引用", "移除节点"]) expect(screen.queryByRole("button", { name })).toBeNull();
  expect((screen.getByRole("textbox", { name: "节点名称" }) as HTMLInputElement).disabled).toBe(true);
});

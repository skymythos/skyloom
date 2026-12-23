// @vitest-environment jsdom
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FlowDesignWorkbench } from "./flow-design-workbench";
import { FlowNodeInspector } from "./flow-node-inspector";
import { AgentPageContextProvider, useAgentDesignBinding, type AgentDesignBinding } from "./agent-page-context";
import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";
import { MemoryRouter } from "react-router-dom";
import { applyFlowDesignChanges, getCurrentIdentity, listAgentRuntimeCatalog, listAvailableModels, listCapabilities, listMarketplaceAssets, listWorkNodeDefinitions, type FlowDefinitionView } from "../lib/http-api";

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
vi.mock("../lib/http-api", () => ({ applyFlowDesignChanges: vi.fn(), extractFlowWorkNode: vi.fn(), getCurrentIdentity: vi.fn(), getEmployeeWorkNodeDefinition: vi.fn(), listAgentRuntimeCatalog: vi.fn(), listAvailableModels: vi.fn(), listCapabilities: vi.fn(), listMarketplaceAssets: vi.fn(), listWorkNodeDefinitions: vi.fn() }));
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn().mockResolvedValue({ items: [{ id: "employee-a", ownerUserId: "tester", name: "林序", kind: "specialist", responsibility: "审查", revision: 1, lifecycle: "active", status: "ready", reasons: [], configuration: { responsibility: "审查", instructions: "检查", capabilities: [] } }], total: 1 }) } }));
vi.mock("./flow-definition-canvas", () => ({ FlowDefinitionCanvas: () => <div data-testid="canvas" /> }));
const source = "spec:\n  title: User draft\n  worknodes: []\n";
const definition: FlowDefinitionView = { scope: "workspace_private", workspaceId: "ws", name: "draft", draft: { revision: 12000, updatedAt: "2026-10-08T00:00:00Z", spec: { title: "User draft", worknodes: [] } }, releases: [], tags: {}, tagRevision: 1 };
let binding: AgentDesignBinding | undefined;
let switchLanguage = () => {};
function Controls() {
  binding = useAgentDesignBinding();
  const { setLanguage } = useConsolePreferences();
  switchLanguage = () => setLanguage("en");
  return null;
}
function Harness() {
  const [yaml, setYAML] = useState(source);
  return <FlowDesignWorkbench workspaceId="ws" definition={definition} editable yaml={yaml} onYAMLChange={setYAML} onSave={async () => false} saving={false} onReload={async () => {}} />;
}
function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter><AgentPageContextProvider><Harness /><Controls /></AgentPageContextProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
}
beforeEach(() => { localStorage.removeItem("fusion-language"); vi.mocked(listWorkNodeDefinitions).mockResolvedValue([]); vi.mocked(listCapabilities).mockResolvedValue([]); vi.mocked(listMarketplaceAssets).mockResolvedValue([]); vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "tester", displayName: "Tester", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [] }); vi.mocked(listAvailableModels).mockResolvedValue([]); vi.mocked(listAgentRuntimeCatalog).mockResolvedValue([]); });
afterEach(() => { cleanup(); vi.clearAllMocks(); localStorage.removeItem("fusion-language"); });

it.each(["zh-CN", "en"] as const)("%s Flow 节点默认支持直接配置（Prompt + Skills/MCP），也可切换雇佣员工入口", async (language) => {
  const user = userEvent.setup();
  localStorage.setItem("fusion-language", language);
  const selected = { id: "step", title: "Step", prompt: "Legacy instructions", mcp: ["existing"] };
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter><FlowNodeInspector workspaceId="ws" editable selected={selected} worknodes={[selected]} onPatch={vi.fn()} onDependencies={vi.fn()} onDelete={vi.fn()} onExtract={vi.fn()} /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  const inspector = screen.getByRole("complementary");
  expect(within(inspector).getAllByRole("heading", { name: language === "en" ? "Assigned employee" : "执行员工" })).toHaveLength(1);
  expect(within(inspector).getByRole("textbox", { name: "Prompt" })).toBeTruthy();
  expect(within(inspector).getByRole("button", { name: language === "en" ? "Capabilities" : "扩展能力" })).toBeTruthy();
  await user.click(within(inspector).getByRole("tab", { name: language === "en" ? "Hire employee" : "雇佣员工" }));
  expect(within(inspector).getByRole("button", { name: language === "en" ? "Create Agent" : "新建 Agent" })).toBeTruthy();
  expect(within(inspector).getByRole("button", { name: language === "en" ? "Choose Agent" : "选择 Agent" })).toBeTruthy();
  expect(within(inspector).queryByRole("textbox", { name: "Prompt" })).toBeNull();
  expect(within(inspector).queryByRole("button", { name: "MCP 服务引用" })).toBeNull();
});

it("Flow 直接节点确认能力时保留历史 MCP 白名单", async () => {
  const user = userEvent.setup();
  const selected = { id: "step", title: "Step", prompt: "Check", mcp: ["old@1"], mcpAllowedTools: { "old@1": [] } };
  const onPatch = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter><FlowNodeInspector workspaceId="ws" editable selected={selected} worknodes={[selected]} onPatch={onPatch} onDependencies={vi.fn()} onDelete={vi.fn()} /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  await user.click(screen.getByRole("button", { name: "扩展能力" }));
  await user.click(screen.getByRole("tab", { name: /MCP/ }));
  expect(screen.getByText(/已禁用全部/)).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "完成" }));
  expect(onPatch).toHaveBeenLastCalledWith(expect.objectContaining({ mcp: ["old@1"], mcpAllowedTools: { "old@1": [] } }));
});

async function rejectPendingChange(code: string) {
  vi.mocked(applyFlowDesignChanges).mockRejectedValue(Object.assign(new Error("raw revision diagnostic"), { code }));
  await waitFor(() => expect(binding).toBeTruthy());
  act(() => binding?.onPending?.({ status: "confirmation_required", assetKind: "flow", assetName: "draft", risk: "low", baseRevision: 12000, operations: [{ type: "set_metadata", title: "Pending change" }] }));
  await userEvent.click(screen.getByRole("button", { name: "确认应用" }));
  await screen.findByRole("alert");
}

describe("Flow YAML 输入边界", () => {
  it.each([
    "spec: invalid",
    "spec: [invalid]",
    "spec: { worknodes: [{ id: test, title: { invalid: value } }] }",
    "spec: { worknodes: [{ id: test, outputs: invalid }] }",
    "spec: { worknodes: [{ id: test, dependsOn: [123] }] }",
    "spec: { worknodes: [{ id: test, employee: invalid }] }",
    "spec: { worknodes: [{ id: test, template: invalid }] }",
    "spec: { worknodes: [{ id: test, skills: { invalid: value } }] }",
    `data: &a [x]\nspec: { worknodes: [${Array.from({ length: 110 }, () => "*a").join(",")}] }`,
  ])("保留无效源码并继续显示上次合法画布：%s", async (invalid) => {
    const user = userEvent.setup(); mount();
    await user.click(screen.getByRole("tab", { name: "源码" }));
    fireEvent.change(screen.getByRole("textbox", { name: "编辑 Flow YAML" }), { target: { value: invalid } });
    expect(screen.getByRole("alert").textContent).toContain("源码已保留");
    await user.click(screen.getByRole("tab", { name: "可视化" }));
    expect(screen.getByTestId("canvas")).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "源码" }));
    expect((screen.getByRole("textbox", { name: "编辑 Flow YAML" }) as HTMLTextAreaElement).value).toBe(invalid);
  });
});

describe("Flow 编辑器动态错误合同", () => {
  it.each(["flow.revision_conflict", "flow.version_conflict"])("%s 按代码识别冲突，换语保留编辑器和草稿", async (code) => {
    mount();
    await userEvent.click(screen.getByRole("tab", { name: "源码" }));
    const editor = screen.getByRole("textbox", { name: "编辑 Flow YAML" });
    await rejectPendingChange(code);
    expect(screen.getByText("存在冲突")).toBeTruthy();
    expect(screen.getByRole("alert").textContent).toBe("资源已更新，请刷新后重试。");
    act(switchLanguage);
    expect(screen.getByText("Conflicts detected")).toBeTruthy();
    expect(screen.getByRole("alert").textContent).toBe("The resource has changed. Refresh and try again.");
    expect(screen.getByRole("textbox", { name: "Edit Flow YAML" })).toBe(editor);
    expect((editor as HTMLTextAreaElement).value).toBe(source);
    expect(applyFlowDesignChanges).toHaveBeenCalledTimes(1);
    expect(applyFlowDesignChanges).toHaveBeenCalledWith(expect.objectContaining({ baseRevision: 12000 }));
  });
  it("未知错误正文含 revision 也不冒充版本冲突", async () => {
    mount();
    await rejectPendingChange("upstream.unknown");
    expect(screen.queryByText("存在冲突")).toBeNull();
    expect(screen.getByRole("alert").textContent).toBe("Flow Change Set 应用失败");
    act(switchLanguage);
    expect(screen.getByRole("alert").textContent).toBe("Unable to apply Flow change set");
  });
});

describe("混合 DAG 表单 YAML 序列化清理", () => {
  it("新建直接节点含默认 model，分配雇佣员工时不输出 allowSubagents 或空直配字段", async () => {
    const user = userEvent.setup();
    const { parseDocument } = await import("yaml");
    let latestYAML = source;
    function HybridHarness() {
      const [yaml, setYAML] = useState(source);
      latestYAML = yaml;
      return <FlowDesignWorkbench workspaceId="ws" definition={{ ...definition, draft: undefined, name: "new-flow" }} editable autoSave={false} yaml={yaml} onYAMLChange={setYAML} onSave={async () => false} saving={false} onReload={async () => {}} />;
    }
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter><AgentPageContextProvider><HybridHarness /></AgentPageContextProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
    await user.click(screen.getByRole("button", { name: "添加节点" }));
    await user.click(await screen.findByRole("menuitem", { name: /直接创建/ }));
    const parsedAdded = parseDocument(latestYAML).toJS();
    expect(parsedAdded.spec.worknodes[0]).toMatchObject({ kind: "generated", model: "task-default", prompt: "" });

    const inspector = screen.getByRole("complementary", { name: "WorkNode 检查器" });
    await user.click(within(inspector).getByRole("tab", { name: "雇佣员工" }));
    await user.click(within(inspector).getByRole("button", { name: "选择 Agent" }));
    await user.click(await screen.findByRole("radio", { name: "林序" }));
    await user.click(screen.getByRole("button", { name: "分配到节点" }));

    await waitFor(() => {
      const node = parseDocument(latestYAML).toJS().spec.worknodes[0];
      expect(node.employee).toEqual({ id: "employee-a" });
      expect("allowSubagents" in node).toBe(false);
      expect("prompt" in node).toBe(false);
      expect("model" in node).toBe(false);
      expect("agentRuntime" in node).toBe(false);
      expect("skills" in node).toBe(false);
      expect("mcp" in node).toBe(false);
      expect("subagents" in node).toBe(false);
      expect("environment" in node).toBe(false);
      expect("caches" in node).toBe(false);
    });
  });
});

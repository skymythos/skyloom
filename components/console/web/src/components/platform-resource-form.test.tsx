// @vitest-environment jsdom
import { useState } from "react";
import { webcrypto } from "node:crypto";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { colleagueApi } from "../lib/colleague-api";
import { getFlowDefinition, listWorkNodeDefinitions, requestHTTP } from "../lib/http-api";
import type { PlatformResourceKind } from "../lib/platform-resource-draft";
import { PlatformResourceForm } from "./platform-resource-form";

const mockGetCurrentIdentity = vi.hoisted(() =>
  vi.fn().mockResolvedValue({ userId: "owner", workspaceMemberships: [{ workspaceId: "ws", role: "workspace_admin" }] }),
);
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/http-api")>();
  return { ...actual, getCurrentIdentity: mockGetCurrentIdentity, listWorkNodeDefinitions: vi.fn().mockResolvedValue([]), getFlowDefinition: vi.fn(), listAvailableModels: vi.fn().mockResolvedValue([]), listAgentRuntimeCatalog: vi.fn().mockResolvedValue([]), listCapabilities: vi.fn().mockResolvedValue([]), listManagedRoleModels: vi.fn().mockResolvedValue({ models: [{ modelRef: { gatewayId: "gateway", model: "model" }, displayName: "Model" }], defaultModelRef: { gatewayId: "gateway", model: "model" } }), listMarketplaceAssets: vi.fn().mockResolvedValue([]), listSkillDrafts: vi.fn().mockResolvedValue([]), getEmployeeWorkNodeDefinition: vi.fn().mockResolvedValue({ employeeId: "e1", displayName: "Worker", spec: { title: "Worker", skills: [], mcp: [], model: "task-default", agentRuntime: "codex", prompt: "", subagents: [], allowSubagents: false, unitGate: "", timeout: "" } }), requestHTTP: vi.fn(async (alias: string) => alias === "flow.importDraft" ? { definition: { name: "example", releases: [], tags: {}, tagRevision: 0 }, missingDependencies: [] } : { name: "example", releases: [], tags: {}, tagRevision: 0 }) };
});
vi.mock("../lib/colleague-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/colleague-api")>();
  return { ...actual, colleagueApi: { ...actual.colleagueApi, save: vi.fn().mockResolvedValue({ id: "employee-real", revision: 1 }), list: vi.fn().mockResolvedValue({ items: [], total: 0 }) } };
});
Object.defineProperty(globalThis.crypto, "subtle", { value: webcrypto.subtle, configurable: true });
afterEach(() => { cleanup(); sessionStorage.clear(); });
const ownerScope = new ClientDraftScope("owner", "ws");
function Host({ kind, initial }: { kind: PlatformResourceKind; initial: string }) {
  const [source, setSource] = useState(initial);
  return <PlatformResourceForm workspaceId="ws" draftId={`draft-${kind}`} kind={kind} source={source} scope="workspace" revision={0} onChange={setSource} onCreated={() => {}} onBusyChange={() => {}} onCancel={() => {}} />;
}
function mount(kind: PlatformResourceKind, source: string) {
  return render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><Host kind={kind} initial={source} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>);
}
it.each(["employee", "skill", "flow", "worknode"] as const)("%s 原文无效时保留并允许编辑", async kind => {
  mount(kind, "invalid: [");
  const input = await screen.findByDisplayValue("invalid: [");
  expect((input as HTMLTextAreaElement).value).toBe("invalid: [");
  fireEvent.change(input, { target: { value: "still invalid: [" } });
  expect((input as HTMLTextAreaElement).value).toBe("still invalid: [");
});

it.each([
  ["flow", "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: example\nspec:\n  title: Example\n  worknodes: []\n", "创建并编辑"],
  ["worknode", "apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: example\nspec:\n  title: Example\n  employee:\n    id: e1\n", "保存"],
] as const)("%s 通过正式请求保存并返回定义名称", async (kind, source, label) => {
  const created = vi.fn();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><PlatformResourceForm workspaceId="ws" draftId={`create-${kind}`} kind={kind} source={source} scope="workspace" revision={3} onChange={() => {}} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>);
  fireEvent.click(await screen.findByRole("button", { name: label }));
  await waitFor(() => expect(created).toHaveBeenCalledWith(expect.objectContaining({ resourceKind: kind, resourceId: "example" })));
});

it("员工三步流程保存真实实例并回传 ID", async () => {
  const created = vi.fn();
  const source = JSON.stringify({ agentKind: "fusion_managed_role", schemaVersion: "v1", name: "worker", displayName: "Worker", description: "Review", instructions: "Review changes", version: "1.0.0", defaultModel: { gatewayId: "gateway", model: "model" }, capabilityRefs: [] });
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><PlatformResourceForm workspaceId="ws" draftId="employee-draft" kind="employee" source={source} scope="workspace" revision={1} onChange={() => {}} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>);
  fireEvent.click(await screen.findByRole("button", { name: "下一步，选择 MCP" }));
  fireEvent.click(await screen.findByRole("button", { name: "下一步，试做验收" }));
  await waitFor(() => expect((screen.getByRole("button", { name: "完成创建" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(created).toHaveBeenCalledWith(expect.objectContaining({ resourceKind: "employee", resourceId: "employee-real" })));
});
it("员工外部版本更新与手工编辑双向同步，禁用时锁定输入", async () => {
  const base = { agentKind: "fusion_managed_role", schemaVersion: "v1", name: "worker", displayName: "Original", description: "Review", instructions: "Initial", version: "1.0.0", defaultModel: { gatewayId: "gateway", model: "model" }, capabilityRefs: [] };
  const changed = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const tree = (source: string, revision: number, disabled = false) => <QueryClientProvider client={client}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><PlatformResourceForm workspaceId="ws" draftId="sync-employee" kind="employee" source={source} scope="workspace" revision={revision} disabled={disabled} onChange={changed} onCreated={() => {}} onBusyChange={() => {}} onCancel={() => {}} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>;
  const view = render(tree(JSON.stringify(base), 1));
  const field = await screen.findByLabelText("员工名称") as HTMLInputElement;
  fireEvent.change(field, { target: { value: "Manual" } });
  await waitFor(() => expect(changed).toHaveBeenCalledWith(expect.stringContaining("Manual")));
  view.rerender(tree(JSON.stringify({ ...base, displayName: "External" }), 2));
  await waitFor(() => expect(field.value).toBe("External"));
  view.rerender(tree(JSON.stringify({ ...base, displayName: "External" }), 2, true));
  expect(field.disabled).toBe(true);
});

it("Flow 双向编辑并在保存期间阻止重复写入", async () => {
  let resolve!: (value: unknown) => void;
  vi.mocked(requestHTTP).mockReturnValueOnce(new Promise(done => { resolve = done; }));
  const source = "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: example\nspec:\n  title: Example\n  worknodes: []\n";
  const created = vi.fn();
  function FlowHost() {
    const [yaml, setYAML] = useState(source);
    return <PlatformResourceForm workspaceId="ws" draftId="busy-flow" kind="flow" source={yaml} scope="workspace" revision={1} onChange={setYAML} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} />;
  }
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><FlowHost /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>);
  const title = await screen.findByLabelText("Flow 名称") as HTMLInputElement;
  fireEvent.change(title, { target: { value: "Changed" } });
  expect(title.value).toBe("Changed");
  fireEvent.click(screen.getByRole("button", { name: "创建并编辑" }));
  expect(title.disabled).toBe(true);
  expect((screen.getByRole("button", { name: "正在创建…" }) as HTMLButtonElement).disabled).toBe(true);
  resolve({ definition: { name: "example", releases: [], tags: {}, tagRevision: 0 }, missingDependencies: [] });
  await waitFor(() => expect(created).toHaveBeenCalledWith(expect.objectContaining({ resourceId: "example" })));
});
it.each([
  ["title: 42", "number title"],
  ["title: Valid\n  employee:\n    id: 42", "invalid employee"],
])("WorkNode %s 保留原文以修复（%s）", async spec => {
  const source = `apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: example\nspec:\n  ${spec}\n`;
  mount("worknode", source);
  expect((await screen.findByRole("textbox", { name: /定义结构有误/ }) as HTMLTextAreaElement).value).toBe(source);
});
it("WorkNode 缺少 title 时允许继续填写，不崩溃", async () => {
  const source = "apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: example\nspec:\n  employee:\n    id: e1\n";
  mount("worknode", source);
  expect(await screen.findByDisplayValue("example")).toBeTruthy();
  expect(screen.getByRole("button", { name: "保存" })).toHaveProperty("disabled", true);
});

const reconcileFlow = "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: example\nspec:\n  title: Example\n  worknodes: []\n";
const reconcileNode = "apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: example\nspec:\n  title: Example\n  employee:\n    id: e1\n";
const nodeSpec = { employee: { id: "e1" }, title: "Example", model: "", agentRuntime: "", skills: [], mcp: [], allowSubagents: false, subagents: [], unitGate: "contract-check", timeout: "45 min", prompt: "" };
it.each(["flow", "worknode"] as const)("%s 响应丢失时仅对完全匹配的正式定义对账", async kind => {
  const created = vi.fn();
  const spec = kind === "flow" ? { title: "Example", worknodes: [] } : nodeSpec;
  const saved = { name: "example", workspaceId: "ws", createdBy: "owner", scope: "workspace_private", draft: { revision: 1, spec }, releases: [], tags: {}, tagRevision: 0 };
  vi.mocked(requestHTTP).mockRejectedValueOnce(new Error("response lost"));
  vi.mocked(getFlowDefinition).mockResolvedValueOnce(saved as never);
  vi.mocked(listWorkNodeDefinitions).mockResolvedValueOnce([]).mockResolvedValueOnce([saved] as never);
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><PlatformResourceForm workspaceId="ws" draftId={`reconcile-${kind}`} kind={kind} source={kind === "flow" ? reconcileFlow : reconcileNode} scope="workspace" revision={4} onChange={() => {}} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>);
  fireEvent.click(await screen.findByRole("button", { name: kind === "flow" ? "创建并编辑" : "保存" }));
  await waitFor(() => expect(created).toHaveBeenCalledWith(expect.objectContaining({ resourceId: "example", receipt: expect.objectContaining({ reconciled: true }) })));
});
it.each(["different owner", "different content"] as const)("Flow 响应丢失后拒绝认领 %s", async condition => {
  const created = vi.fn();
  vi.mocked(requestHTTP).mockRejectedValueOnce(new Error("response lost"));
  vi.mocked(getFlowDefinition).mockResolvedValueOnce({ name: "example", workspaceId: "ws", createdBy: condition === "different owner" ? "someone-else" : "owner", scope: "workspace_private", draft: { revision: 1, spec: { title: condition === "different content" ? "Different" : "Example", worknodes: [] } }, releases: [], tags: {}, tagRevision: 0 } as never);
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><PlatformResourceForm workspaceId="ws" draftId={`reject-${condition}`} kind="flow" source={reconcileFlow} scope="workspace" revision={1} onChange={() => {}} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>);
  fireEvent.click(await screen.findByRole("button", { name: "创建并编辑" }));
  await screen.findByRole("alert");
  expect(created).not.toHaveBeenCalled();
});
it("WorkNode 响应丢失后重开，即使目录已有同名也对账而不重复创建", async () => {
  const created = vi.fn();
  const saved = { name: "example", workspaceId: "ws", createdBy: "owner", scope: "workspace_private", draft: { revision: 1, spec: nodeSpec }, releases: [], tags: {}, tagRevision: 0 };
  vi.mocked(requestHTTP).mockClear().mockRejectedValueOnce(new Error("response lost"));
  vi.mocked(listWorkNodeDefinitions).mockReset().mockResolvedValueOnce([]).mockResolvedValueOnce([]).mockResolvedValue([saved] as never);
  const tree = () => <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><PlatformResourceForm workspaceId="ws" draftId="node-reopen" kind="worknode" source={reconcileNode} scope="workspace" revision={7} onChange={() => {}} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>;
  const view = render(tree());
  fireEvent.click(await screen.findByRole("button", { name: "保存" }));
  await screen.findByRole("alert");
  view.unmount();
  render(tree());
  const retry = await screen.findByRole("button", { name: "保存" });
  expect((retry as HTMLButtonElement).disabled).toBe(false);
  fireEvent.click(retry);
  await waitFor(() => expect(created).toHaveBeenCalledWith(expect.objectContaining({ resourceId: "example", receipt: expect.objectContaining({ reconciled: true }) })));
  expect(requestHTTP).toHaveBeenCalledTimes(1);
});
it.each(["different owner", "different content"] as const)("WorkNode 重开时拒绝认领 %s", async condition => {
  const created = vi.fn();
  const conflict = { name: "example", workspaceId: "ws", createdBy: condition === "different owner" ? "someone-else" : "owner", scope: "workspace_private", draft: { revision: 1, spec: { ...nodeSpec, title: condition === "different content" ? "Different" : "Example" } }, releases: [], tags: {}, tagRevision: 0 };
  vi.mocked(requestHTTP).mockClear().mockRejectedValueOnce(new Error("response lost"));
  vi.mocked(listWorkNodeDefinitions).mockReset().mockResolvedValueOnce([]).mockResolvedValueOnce([]).mockResolvedValue([conflict] as never);
  const tree = () => <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><PlatformResourceForm workspaceId="ws" draftId={`node-reject-${condition}`} kind="worknode" source={reconcileNode} scope="workspace" revision={8} onChange={() => {}} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>;
  const view = render(tree());
  fireEvent.click(await screen.findByRole("button", { name: "保存" }));
  await screen.findByRole("alert");
  view.unmount();
  render(tree());
  fireEvent.click(await screen.findByRole("button", { name: "保存" }));
  await screen.findByRole("alert");
  expect(created).not.toHaveBeenCalled();
  expect(requestHTTP).toHaveBeenCalledTimes(1);
});

const employeeSource = JSON.stringify({ agentKind: "fusion_managed_role", schemaVersion: "v1", name: "worker", displayName: "Worker", description: "Review", instructions: "Review changes", version: "1.0.0", defaultModel: { gatewayId: "gateway", model: "model" }, capabilityRefs: [] });
it.each(["resolve", "reject", "scope-cleared"] as const)("员工保存中卸载后结算 %s", async outcome => {
  const scope = new ClientDraftScope("owner", "ws");
  const created = vi.fn(); const busy = vi.fn();
  let resolve!: (value: unknown) => void; let reject!: (reason: Error) => void;
  vi.mocked(colleagueApi.save).mockClear().mockReturnValueOnce(new Promise((yes, no) => { resolve = yes; reject = no; }) as never);
  const view = render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={scope}><MemoryRouter><PlatformResourceForm workspaceId="ws" draftId={`employee-${outcome}`} kind="employee" source={employeeSource} scope="workspace" revision={1} onChange={() => {}} onCreated={created} onBusyChange={busy} onCancel={() => {}} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>);
  fireEvent.click(await screen.findByRole("button", { name: "下一步，选择 MCP" }));
  fireEvent.click(await screen.findByRole("button", { name: "下一步，试做验收" }));
  await waitFor(() => expect((screen.getByRole("button", { name: "完成创建" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(busy).toHaveBeenCalledWith(true));
  view.unmount();
  if (outcome === "scope-cleared") scope.clear();
  await act(async () => { if (outcome === "reject") reject(new Error("offline")); else resolve({ id: "employee-real", revision: 1 }); });
  if (outcome === "resolve") expect(created).toHaveBeenCalledWith(expect.objectContaining({ resourceId: "employee-real" }));
  else expect(created).not.toHaveBeenCalled();
  if (outcome === "scope-cleared") expect(busy).not.toHaveBeenCalledWith(false); else expect(busy).toHaveBeenCalledWith(false);
  expect(colleagueApi.save).toHaveBeenCalledTimes(1);
});
it("Flow 别名不可安全解析时保留源码修复入口且不进入 busy", async () => {
  const source = "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: example\nnode: &node {id: one, title: One, outputs: [result]}\nspec:\n  title: Example\n  worknodes: [*node]\n";
  mount("flow", source);
  const input = await screen.findByRole("textbox", { name: /定义结构有误/ }) as HTMLTextAreaElement;
  expect(input.value).toBe(source);
  expect((screen.getByRole("button", { name: "创建并编辑" }) as HTMLButtonElement).disabled).toBe(true);
});
it("Flow sessionStorage 不可写时仍可使用内存快照提交", async () => {
  const storage = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("storage denied"); });
  const created = vi.fn();
  try {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><PlatformResourceForm workspaceId="ws" draftId="storage-denied" kind="flow" source={reconcileFlow} scope="workspace" revision={1} onChange={() => {}} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>);
    fireEvent.click(await screen.findByRole("button", { name: "创建并编辑" }));
    await waitFor(() => expect(created).toHaveBeenCalledWith(expect.objectContaining({ resourceId: "example" })));
  } finally { storage.mockRestore(); }
});
it("Flow 存储不可写且响应丢失时仍按内存快照对账", async () => {
  const storage = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("storage denied"); });
  const created = vi.fn();
  vi.mocked(requestHTTP).mockClear().mockRejectedValueOnce(new Error("response lost"));
  vi.mocked(getFlowDefinition).mockReset().mockResolvedValueOnce({ name: "example", workspaceId: "ws", createdBy: "owner", scope: "workspace_private", draft: { revision: 1, spec: { title: "Example", worknodes: [] } }, releases: [], tags: {}, tagRevision: 0 } as never);
  try {
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ClientDraftScopeContext.Provider value={ownerScope}><MemoryRouter><PlatformResourceForm workspaceId="ws" draftId="memory-reconcile" kind="flow" source={reconcileFlow} scope="workspace" revision={2} onChange={() => {}} onCreated={created} onBusyChange={() => {}} onCancel={() => {}} /></MemoryRouter></ClientDraftScopeContext.Provider></QueryClientProvider>);
    fireEvent.click(await screen.findByRole("button", { name: "创建并编辑" }));
    await waitFor(() => expect(created).toHaveBeenCalledWith(expect.objectContaining({ receipt: expect.objectContaining({ reconciled: true }) })));
    expect(requestHTTP).toHaveBeenCalledTimes(1);
  } finally { storage.mockRestore(); }
});

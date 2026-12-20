// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, renderHook, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { listMarketplaceAssets } from "../lib/http-api";
import { getPersonalLogicalEnvironment, listLogicalEnvironments, previewArtifactEnvironment } from "../lib/environment-config-api";
import type { ArtifactEnvironmentPreview } from "../lib/environment-config-api";
import type { MarketplaceAsset, MarketplaceAssetScope } from "../lib/types";
import userEvent from "@testing-library/user-event";
import { ComposerCapabilities, useComposerCapabilities } from "./composer-capabilities";

vi.mock("../lib/http-api", () => ({ listMarketplaceAssets: vi.fn() }));
vi.mock("../lib/environment-config-api", () => ({
  listLogicalEnvironments: vi.fn(),
  getPersonalLogicalEnvironment: vi.fn(),
  previewArtifactEnvironment: vi.fn(),
}));

type Props = Parameters<typeof useComposerCapabilities>[0];
type Catalog = ReturnType<typeof useComposerCapabilities>;
const clients: QueryClient[] = [];
const ready: ArtifactEnvironmentPreview = { ready: true, missingKeys: [], renderedContent: {} };

it("工作区 MCP 的 envRef 预检读取本人环境，提交仍按默认运行环境解析", async () => {
  const mcp = asset("server-a");
  mcp.releases = [{ version: mcp.latestVersion!, content: { mcpServers: { "server-a": { url: "https://example.test/mcp", parameterBindings: {
    headers: { Authorization: { kind: "envRef", key: "SERVER_A_TOKEN" } },
  } } } } }] as typeof mcp.releases;
  vi.mocked(listMarketplaceAssets).mockImplementation(async input => input.scope === "workspace" ? [mcp] : []);
  vi.mocked(getPersonalLogicalEnvironment).mockResolvedValue({ id: "personal-owner" } as never);
  const { props, result } = setup({ ownerId: "owner" });
  await open(result);
  await act(async () => { expect(await candidate(result).onSelect()).toBe(true); });
  expect(previewArtifactEnvironment).toHaveBeenCalledWith({ workspaceId: "workspace-a", environmentId: "personal-owner", artifactKind: "mcp", artifactId: mcp.id, artifactVersion: "current" });
  expect(props.onMCPChange).toHaveBeenCalledWith(expect.objectContaining({ environmentId: "default" }));
});

function asset(id: string, scope: MarketplaceAssetScope = "workspace"): MarketplaceAsset {
  return {
    id, kind: "mcp", name: id, displayName: `MCP ${id}`, scope, status: "active",
    authorUserId: "member", maintainerUserIds: [], releases: [], latestVersion: "2.1.0",
    tagRevision: 1, revision: 1, createdAt: "", updatedAt: "",
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

function setup(overrides: Partial<Props> = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  clients.push(client);
  const props: Props = {
    workspaceId: "workspace-a", enabled: true, agents: [],
    mcp: { environmentId: "env-a", artifacts: [] },
    onMCPChange: vi.fn(), onAgent: vi.fn(), ...overrides,
  };
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  const hook = renderHook(next => useComposerCapabilities(next), { initialProps: props, wrapper });
  return { ...hook, props };
}

async function open(result: { current: Catalog }) {
  act(() => result.current.onOpenChange(true));
  await waitFor(() => expect(result.current.candidates.some(item => item.id === "mcp:server-a")).toBe(true));
}

function candidate(result: { current: Catalog }) {
  const item = result.current.candidates.find(row => row.id === "mcp:server-a");
  if (!item) throw new Error("MCP candidate missing");
  return item;
}

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => scope === "workspace" ? [asset("server-a")] : []);
  vi.mocked(listLogicalEnvironments).mockResolvedValue([{ id: "env-a", name: "开发环境", revision: 1, createdAt: "", updatedAt: "" }]);
  vi.mocked(previewArtifactEnvironment).mockResolvedValue(ready);
});

afterEach(async () => {
  cleanup();
  await new Promise(resolve => setTimeout(resolve, 0));
  clients.splice(0).forEach(client => client.clear());
});

describe("useComposerCapabilities", () => {
  it("无市场定义的员工使用独立身份，选择回传真实员工而不混同空模板", () => {
    const agents = ["employee-one", "employee-two"].map(employeeId => ({ employeeId, agentAssetId: "", releaseVersion: "", displayName: employeeId, description: "", scope: "已雇佣" }));
    const { result, props } = setup({ agents, selectedAgent: agents[1] });
    expect(result.current.candidates.map(item => item.id)).toEqual(["employee:employee-one", "employee:employee-two"]);
    expect(result.current.candidates.map(item => item.selected)).toEqual([false, true]);
    act(() => { result.current.candidates[1].onSelect(); });
    expect(props.onAgent).toHaveBeenCalledExactlyOnceWith(agents[1]);
  });

  it("打开后读取工作区和公开范围，去重并保留可见范围标识", async () => {
    vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => [
      asset(`${scope}-server`, scope), asset("server-a"),
      { ...asset(`${scope}-unpublished`, scope), status: "unpublished" },
      { ...asset(`${scope}-unreleased`, scope), latestVersion: undefined },
      { ...asset(`${scope}-incomplete`, scope), latestVersion: undefined, draft: { content: {}, revision: 1, updatedBy: "member", updatedAt: "" } },
    ]);
    const { result } = setup();
    expect(listMarketplaceAssets).not.toHaveBeenCalled();
    expect(listLogicalEnvironments).not.toHaveBeenCalled();
    await open(result);
    expect(listMarketplaceAssets).toHaveBeenCalledTimes(2);
    for (const scope of ["workspace", "public"]) {
      expect(listMarketplaceAssets).toHaveBeenCalledWith({ workspaceId: "workspace-a", kind: "mcp", scope });
    }
    expect(result.current.candidates).toHaveLength(3);
    expect(result.current.candidates.filter(item => item.id === "mcp:server-a")).toHaveLength(1);
    const scopes = ["workspace-server", "public-server"].map(id => result.current.candidates.find(item => item.id === `mcp:${id}`)?.scope);
    expect(scopes.every(Boolean)).toBe(true);
    expect(new Set(scopes).size).toBe(2);
  });

  it("没有 MCP 草稿时仍可使用默认个人连接，无需先选择环境", async () => {
    const { result, props } = setup({ mcp: undefined });
    await open(result);
    expect(candidate(result).disabled).toBeFalsy();
    await act(async () => expect(await candidate(result).onSelect()).toBe(true));
    expect(previewArtifactEnvironment).toHaveBeenCalledWith({ workspaceId: "workspace-a", environmentId: "default", artifactKind: "mcp", artifactId: "server-a", artifactVersion: "current" });
    expect(props.onMCPChange).toHaveBeenCalledWith({ environmentId: "default", artifacts: [{ kind: "mcp", id: "server-a", version: "current", templateVersion: "current" }] });
    expect(listLogicalEnvironments).not.toHaveBeenCalled();
  });

  it("配置冻结时禁止新增MCP，进行中的预检也不能晚到写入", async () => {
    const waiting = deferred<ArtifactEnvironmentPreview>();
    vi.mocked(previewArtifactEnvironment).mockReturnValue(waiting.promise);
    const { result, props, rerender } = setup();
    await open(result);
    let selection!: Promise<boolean> | boolean;
    act(() => { selection = candidate(result).onSelect(); });
    rerender({ ...props, readOnly: true });
    await act(async () => { waiting.resolve(ready); expect(await selection).toBe(false); });
    expect(candidate(result).disabled).toBe(true);
    await act(async () => expect(await candidate(result).onSelect()).toBe(false));
    expect(props.onMCPChange).not.toHaveBeenCalled();
    expect(previewArtifactEnvironment).toHaveBeenCalledTimes(1);
  });

  it.each(["not-ready", "request-error"])("预检 %s 保留草稿、不选中并显示配置错误", async failure => {
    if (failure === "not-ready") vi.mocked(previewArtifactEnvironment).mockResolvedValue({ ...ready, ready: false, missingKeys: ["TOKEN"] });
    else vi.mocked(previewArtifactEnvironment).mockRejectedValue(new Error("network failed"));
    const { result, props } = setup();
    await open(result);
    expect(result.current.header).toBeNull();
    await act(async () => expect(await candidate(result).onSelect()).toBe(false));
    expect(props.onMCPChange).not.toHaveBeenCalled();
    expect(props.mcp).toEqual({ environmentId: "env-a", artifacts: [] });
    expect(candidate(result).selected).toBe(false);
    expect(candidate(result).disabled).toBe(false);
    const view = render(result.current.header);
    expect(view.getByRole("alert").textContent).toContain("MCP 配置未就绪");
    expect(view.container.textContent).not.toContain("凭据属于当前账号");
  });

  it("成功预检当前个人连接，保留已有 MCP，重复选择不再预检", async () => {
    const existing = { kind: "mcp" as const, id: "existing", version: "1.0.0", templateVersion: "1.0.0" };
    const { result, props, rerender } = setup({ mcp: { environmentId: "env-a", artifacts: [existing] } });
    await open(result);
    await act(async () => expect(await candidate(result).onSelect()).toBe(true));
    expect(previewArtifactEnvironment).toHaveBeenCalledWith({ workspaceId: "workspace-a", environmentId: "default", artifactKind: "mcp", artifactId: "server-a", artifactVersion: "current" });
    const selected = { environmentId: "default", artifacts: [existing, { kind: "mcp" as const, id: "server-a", version: "current", templateVersion: "current" }] };
    expect(props.onMCPChange).toHaveBeenCalledExactlyOnceWith(selected);
    rerender({ ...props, mcp: selected });
    expect(candidate(result).selected).toBe(true);
    await act(async () => expect(await candidate(result).onSelect()).toBe(true));
    expect(previewArtifactEnvironment).toHaveBeenCalledTimes(1);
    expect(props.onMCPChange).toHaveBeenCalledTimes(1);
  });

  it("同一事件批次重复选择只预检一次，等待期间禁用 MCP 候选", async () => {
    const response = deferred<ArtifactEnvironmentPreview>();
    vi.mocked(previewArtifactEnvironment).mockReturnValue(response.promise);
    const { result, props } = setup();
    await open(result);
    const choose = candidate(result).onSelect;
    let first!: ReturnType<typeof choose>;
    let repeated!: ReturnType<typeof choose>;
    act(() => { first = choose(); repeated = choose(); });
    expect(previewArtifactEnvironment).toHaveBeenCalledTimes(1);
    expect(candidate(result).disabled).toBe(true);
    await expect(repeated).resolves.toBe(false);
    await act(async () => { response.resolve(ready); expect(await first).toBe(true); });
    expect(props.onMCPChange).toHaveBeenCalledTimes(1);
    expect(candidate(result).disabled).toBe(false);
  });

  it.each(["selection", "environment", "workspace"] as const)("%s 改变后忽略旧预检成功响应", async change => {
    const response = deferred<ArtifactEnvironmentPreview>();
    vi.mocked(previewArtifactEnvironment).mockReturnValue(response.promise);
    const { result, props, rerender } = setup();
    await open(result);
    let pending!: ReturnType<Catalog["candidates"][number]["onSelect"]>;
    act(() => { pending = candidate(result).onSelect(); });
    rerender(change === "workspace" ? { ...props, workspaceId: "workspace-b" }
      : { ...props, mcp: { environmentId: change === "environment" ? "env-b" : "env-a", artifacts: [] } });
    await act(async () => { response.resolve(ready); expect(await pending).toBe(false); });
    expect(props.onMCPChange).not.toHaveBeenCalled();
    expect(render(result.current.header).queryByRole("alert")).toBeNull();
  });

  it.each(["selection", "environment", "workspace"] as const)("%s 改变后忽略旧预检失败响应", async change => {
    const response = deferred<ArtifactEnvironmentPreview>();
    vi.mocked(previewArtifactEnvironment).mockReturnValue(response.promise);
    const { result, props, rerender } = setup();
    await open(result);
    let pending!: ReturnType<Catalog["candidates"][number]["onSelect"]>;
    act(() => { pending = candidate(result).onSelect(); });
    rerender(change === "workspace" ? { ...props, workspaceId: "workspace-b" }
      : { ...props, mcp: { environmentId: change === "environment" ? "env-b" : "env-a", artifacts: [] } });
    await act(async () => { response.reject(new Error("late failure")); expect(await pending).toBe(false); });
    expect(props.onMCPChange).not.toHaveBeenCalled();
    expect(render(result.current.header).queryByRole("alert")).toBeNull();
  });

  it.each(["success", "failure"])("卸载后忽略预检 %s 响应", async outcome => {
    const response = deferred<ArtifactEnvironmentPreview>();
    vi.mocked(previewArtifactEnvironment).mockReturnValue(response.promise);
    const { result, props, unmount } = setup();
    await open(result);
    let pending!: ReturnType<Catalog["candidates"][number]["onSelect"]>;
    act(() => { pending = candidate(result).onSelect(); });
    unmount();
    await act(async () => {
      if (outcome === "success") response.resolve(ready);
      else response.reject(new Error("late failure"));
      expect(await pending).toBe(false);
    });
    expect(props.onMCPChange).not.toHaveBeenCalled();
  });
  it("真实聊天菜单直接选择已保存 MCP，不请求或选择环境", async () => {
    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } }); clients.push(client);
    vi.mocked(listLogicalEnvironments).mockRejectedValue(new Error("environment catalog unavailable"));
    vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => scope === "workspace" ? [{
      ...asset("server-a"), latestVersion: "0.0.0-saved.current",
      draft: { content: { mcpServers: { demo: { url: "https://example.test/mcp" } } }, revision: 3, updatedBy: "member", updatedAt: "" },
    }] : []);
    const onMCPChange = vi.fn();
    render(<QueryClientProvider client={client}><ComposerCapabilities workspaceId="workspace-a" skills={[]} selectedSkills={[]} agents={[]} onMCPChange={onMCPChange} onAgent={vi.fn()} onSkill={vi.fn()} onClearAgent={vi.fn()} attach={null} /></QueryClientProvider>);
    await user.click(screen.getByRole("button", { name: "添加上下文" }));
    const checkbox = await screen.findByRole("checkbox", { name: /MCP server-a/ });
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(listLogicalEnvironments).not.toHaveBeenCalled();
    await user.click(checkbox);
    await waitFor(() => expect(onMCPChange).toHaveBeenCalledWith({ environmentId: "default", artifacts: [{ kind: "mcp", id: "server-a", version: "current", templateVersion: "current" }] }));
    expect(previewArtifactEnvironment).toHaveBeenCalledWith({ workspaceId: "workspace-a", environmentId: "default", artifactKind: "mcp", artifactId: "server-a", artifactVersion: "current" });
  });

  it("真实能力菜单添加已保存的 Skill，内部快照不出现在可见标签中", async () => {
    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } }); clients.push(client);
    const onSkill = vi.fn();
    const skill = { id: "saved-skill", kind: "skill" as const, name: "saved", displayName: "旧名称", owner: "team", scope: "workspace_private" as const, tags: { latest: "0.0.4" }, tagRevision: 1, releases: [], draft: { revision: 4, updatedAt: "", displayName: "已保存审查", manifest: { apiVersion: "v1", kind: "skill" as const, name: "saved", owner: "team", version: "0.0.4", raw: "" } } };
    const saved = { ...skill, releases: [{ version: "0.0.4", sha256: "sha256:saved", manifest: skill.draft.manifest, manifestSha256: "sha256:manifest", size: 1, publishedAt: "" }] };
    const incomplete = { ...skill, id: "incomplete", tags: {}, draft: { ...skill.draft, displayName: "未完成草稿" } };
    render(<QueryClientProvider client={client}><ComposerCapabilities workspaceId="workspace-a" skills={[saved, incomplete]} selectedSkills={[]} agents={[]} onMCPChange={vi.fn()} onAgent={vi.fn()} onSkill={onSkill} onClearAgent={vi.fn()} attach={null} /></QueryClientProvider>);
    await user.click(screen.getByRole("button", { name: "添加上下文" }));
    const choice = await screen.findByRole("checkbox", { name: /已保存审查/ });
    expect(screen.queryByRole("checkbox", { name: /未完成草稿/ })).toBeNull();
    expect(choice.closest("label")?.textContent).not.toContain("0.0.4");
    await user.click(choice);
    expect(onSkill).toHaveBeenCalledExactlyOnceWith({ capabilityId: "saved-skill", releaseVersion: "0.0.4" });
  });

  it("Task 复用菜单中的 Agent 支持取消勾选", async () => {
    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } }); clients.push(client);
    const agent = { agentAssetId: "agent-a", releaseVersion: "1.0.0", displayName: "审查成员", description: "代码审查", scope: "个人" };
    const onClearAgent = vi.fn();
    render(<QueryClientProvider client={client}><ComposerCapabilities workspaceId="workspace-a" skills={[]} selectedSkills={[]} agents={[agent]} selectedAgent={agent} onMCPChange={vi.fn()} onAgent={vi.fn()} onSkill={vi.fn()} onClearAgent={onClearAgent} attach={null} /></QueryClientProvider>);
    await user.click(screen.getByRole("button", { name: "添加上下文" }));
    const checkbox = await screen.findByRole("checkbox", { name: /审查成员/ });
    expect(checkbox.getAttribute("aria-checked")).toBe("true");
    await user.click(checkbox);
    expect(onClearAgent).toHaveBeenCalledTimes(1);
  });

  it("includeMCP=false 时不再查询或暴露未安装的 Marketplace MCP 候选项", async () => {
    vi.mocked(listMarketplaceAssets).mockResolvedValue([asset("server-a")]);
    const { result } = setup({ includeMCP: false });
    act(() => result.current.onOpenChange(true));
    await act(async () => { await new Promise(resolve => setTimeout(resolve, 20)); });
    expect(listMarketplaceAssets).not.toHaveBeenCalled();
    expect(result.current.candidates.some(item => item.kind === "mcp")).toBe(false);
  });

  it("allowedMCPIds 仅展示 SkyBot 已启用 MCP，空集合时不查询市场列表", async () => {
    vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) =>
      scope === "public" ? [asset("mcp-installed", "public"), asset("mcp-uninstalled", "public")] : [],
    );
    const { result: emptyResult } = setup({ includeMCP: true, allowedMCPIds: new Set() });
    act(() => emptyResult.current.onOpenChange(true));
    await act(async () => { await new Promise(resolve => setTimeout(resolve, 20)); });
    expect(listMarketplaceAssets).not.toHaveBeenCalled();
    expect(emptyResult.current.candidates.some(item => item.kind === "mcp")).toBe(false);

    const { result: filtered } = setup({ includeMCP: true, allowedMCPIds: new Set(["mcp-installed"]) });
    act(() => filtered.current.onOpenChange(true));
    await waitFor(() => expect(filtered.current.candidates.some(item => item.id === "mcp:mcp-installed")).toBe(true));
    expect(filtered.current.candidates.filter(item => item.kind === "mcp").map(item => item.id)).toEqual(["mcp:mcp-installed"]);
  });

});

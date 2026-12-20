import { currentTemplateDefinition } from "../lib/template-definition";
import { LocalizedError } from "../lib/i18n-errors";
// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { parse } from "yaml";
import { readMarketplaceDefinitionURL } from "../lib/marketplace-definition-source";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { marketplaceAssetPublish } from "../api/generated/marketplace/marketplace";
import { deleteMarketplaceAsset, createMarketplaceAssetDraft, getCurrentIdentity, getMarketplaceAsset, importFlowArtifact, importWorkNodeArtifact, listMarketplaceAssets, saveMarketplaceAssetDraft } from "../lib/http-api";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { MarketplaceCreationProvider, useMarketplaceCreation } from "../components/marketplace-creation-context";
import { MarketplaceTemplateDetail } from "./marketplace-template-catalog";
import { MarketplacePage } from "./marketplace-page";

vi.mock("../lib/marketplace-definition-source", async original => ({ ...(await original<typeof import("../lib/marketplace-definition-source")>()), readMarketplaceDefinitionURL: vi.fn() }));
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
vi.mock("../lib/http-api", () => ({
  createMarketplaceAssetDraft: vi.fn(), deleteMarketplaceAsset: vi.fn(), deleteMarketplaceAssetDraft: vi.fn(),
  getCurrentIdentity: vi.fn(), getMarketplaceAsset: vi.fn(), importFlowArtifact: vi.fn(), importWorkNodeArtifact: vi.fn(),
  listMarketplaceAssets: vi.fn(), saveMarketplaceAssetDraft: vi.fn(),
}));
vi.mock("../api/generated/marketplace/marketplace", () => ({ marketplaceAssetPublish: vi.fn() }));
vi.mock("../components/monaco-file-viewer", () => ({ MonacoFileViewer: ({ value, onChange }: { value: string; onChange?: (value: string) => void }) => <textarea aria-label="模板 YAML" value={value} readOnly={!onChange} onChange={event => onChange?.(event.target.value)} /> }));
vi.mock("../components/flow-definition-canvas", () => ({ FlowDefinitionCanvas: () => <div aria-label="Flow DAG 画布" /> }));

const owner: AuthIdentity = { userId: "owner", displayName: "Owner", isAdmin: false, isSystemAdmin: true, workspaceMemberships: [{ workspaceId: "ws", workspaceName: "团队空间", role: "workspace_admin" }] };
const definition = { apiVersion: "fusion.io/v1alpha1", kind: "WorkNode", metadata: { name: "review", version: "1.0.0" }, spec: { title: "代码审查", model: "model-a", agentRuntime: "claude", prompt: "检查变更", skills: [], mcp: [], timeout: "10m" } };
const initialAsset: MarketplaceAsset = {
  id: "template-1", kind: "worknode", name: "review", displayName: "代码审查", scope: "workspace", status: "active",
  authorUserId: "owner", maintenanceWorkspaceId: "ws", maintainerUserIds: [],
  draft: { content: definition, revision: 4, updatedBy: "owner", updatedAt: "2026-09-12T00:00:00Z" },
  releases: [], revision: 4, tagRevision: 0, createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:00Z",
};
let asset: MarketplaceAsset;

beforeEach(() => {
  vi.resetAllMocks();
  asset = structuredClone(initialAsset);
  vi.mocked(getCurrentIdentity).mockResolvedValue(owner);
  vi.mocked(getMarketplaceAsset).mockImplementation(async () => structuredClone(asset));
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(createMarketplaceAssetDraft).mockImplementation(async input => ({ ...structuredClone(asset), name: input.name, displayName: input.displayName, scope: input.scope, draft: { ...asset.draft!, content: input.content } }));
  vi.mocked(saveMarketplaceAssetDraft).mockImplementation(async input => {
    asset = { ...asset, revision: asset.revision + 1, draft: { content: input.content, revision: asset.revision + 1, updatedBy: "owner", updatedAt: "2026-09-12T01:00:00Z" } };
    return structuredClone(asset);
  });
});
afterEach(() => cleanup());

function LocationProbe() { const location = useLocation(); return <output data-testid="location">{location.pathname}{location.search}</output>; }
function CreationProbe() { const creation = useMarketplaceCreation(); return <output data-testid="creation-task">{JSON.stringify(creation?.task)}</output>; }
function setup(path = "/w/ws/marketplace?type=worknode&scope=workspace", userId = "owner") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><MarketplaceCreationProvider userId={userId} workspaceId="ws"><CreationProbe /><LocationProbe /><Routes>
    <Route path="/w/:workspaceId/marketplace" element={<MarketplacePage />} />
    <Route path="/w/:workspaceId/marketplace/templates/:assetId" element={<MarketplaceTemplateDetail />} />
  </Routes></MarketplaceCreationProvider></MemoryRouter></QueryClientProvider>);
  return userEvent.setup();
}

it("模板发布者可使用当前用户名称，支持卡片默认展示与列表视图切换", async () => {
  vi.mocked(listMarketplaceAssets).mockResolvedValue([asset]);
  const user = setup();
  const card = await screen.findByRole("article", { name: "代码审查" });
  expect(within(card).getByText(/Owner/)).toBeTruthy();
  expect(within(card).queryByText("owner")).toBeNull();
  await user.click(screen.getByRole("radio", { name: "列表" }));
  const table = await screen.findByRole("table", { name: "Task Node 目录" });
  await waitFor(() => expect(within(table).getByRole("cell", { name: "Owner" })).toBeTruthy());
  expect(within(table).queryByRole("cell", { name: "owner" })).toBeNull();
});

it("默认全部范围并支持工作区与公开分别查询，只有有权范围显示新建入口", async () => {
  const user = setup();
  await waitFor(() => expect(listMarketplaceAssets).toHaveBeenCalledWith({ scope: "workspace", kind: "worknode", workspaceId: "ws" }));
  expect(await screen.findByRole("button", { name: "新建 Task Node" })).toBeTruthy();
  expect(screen.queryByRole("tab", { name: "个人" })).toBeNull();
  expect(screen.queryByRole("tab", { name: "Task Node" })).toBeNull();
  await user.click(screen.getByRole("combobox", { name: "能力市场范围" }));
  await user.click(screen.getByRole("option", { name: "公开" }));
  await waitFor(() => expect(listMarketplaceAssets).toHaveBeenCalledWith({ scope: "public", kind: "worknode" }));
  cleanup();
  vi.mocked(getCurrentIdentity).mockResolvedValue({ ...owner, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] });
  setup("/w/ws/marketplace?type=worknode&scope=public");
  await screen.findByRole("combobox", { name: "能力市场范围" });
  await waitFor(() => expect(getCurrentIdentity).toHaveBeenCalled());
  expect(await screen.findByRole("button", { name: "新建 Task Node" })).toBeTruthy();
});

it("YAML 导入按明确归属仅创建草稿，创建本身不发布", async () => {
  const user = setup("/w/ws/marketplace?type=worknode&scope=workspace");
  await user.click(await screen.findByRole("button", { name: "导入已有定义" }));
  const dialog = screen.getByRole("dialog", { name: "导入已有定义" });
  const file = new File(["yaml"], "review.yaml", { type: "text/yaml" });
  Object.defineProperty(file, "text", { value: async () => `apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: review\n  version: 1.0.0\nspec:\n  title: 代码审查\n  prompt: 检查变更\n` });
  await user.click(within(dialog).getByRole("button", { name: "或从本地文件导入" }));
  await user.upload(within(dialog).getByLabelText("模板文件"), file);
  await within(dialog).findByText(/已读取 review.yaml/);
  await user.click(within(dialog).getByRole("button", { name: "导入" }));
  await waitFor(() => expect(createMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ kind: "worknode", scope: "workspace", workspaceId: "ws", name: "review", displayName: "代码审查", content: expect.objectContaining({ kind: "WorkNode" }) })));
  expect(marketplaceAssetPublish).not.toHaveBeenCalled();
  expect(screen.getByTestId("location").textContent).toContain("/marketplace/templates/template-1?edit=1");
});

it.each(["workspace", "public"] as const)("普通成员在 %s 范围从 Stage 1 切到表单自己创建模板，请求携带工作区授权上下文", async scope => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ ...owner, userId: "member", isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] });
  const user = setup(`/w/ws/marketplace?type=worknode&scope=${scope}`, "member");
  await user.click(await screen.findByRole("button", { name: "新建 Task Node" }));
  expect(screen.getByRole("tablist", { name: "创建方式" })).toBeTruthy();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
  expect(screen.getByRole("combobox", { name: "能力市场范围" }).textContent).toContain(scope === "workspace" ? "工作区" : "公开");
  const nameInput = screen.getByLabelText("资源标识") as HTMLInputElement;
  await user.clear(nameInput);
  await user.type(nameInput, "review");
  await user.click(screen.getByRole("button", { name: "确认创建 Task Node" }));
  await waitFor(() => expect(createMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ kind: "worknode", scope, workspaceId: "ws", name: "review", content: expect.objectContaining({ kind: "WorkNode" }) })));
  expect(marketplaceAssetPublish).not.toHaveBeenCalled();
});

it("Flow Template 从 Stage 1 切入表单可建立 Flow 草稿", async () => {
  const user = setup("/w/ws/marketplace?type=flow&scope=workspace");
  await user.click(await screen.findByRole("button", { name: "新建 Task Flow" }));
  await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
  const nameInput = screen.getByLabelText("资源标识") as HTMLInputElement;
  await user.clear(nameInput);
  await user.type(nameInput, "review-flow");
  await user.click(screen.getByRole("button", { name: "确认创建 Task Flow" }));
  await waitFor(() => expect(createMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ kind: "flow", scope: "workspace", workspaceId: "ws", name: "review-flow", content: expect.objectContaining({ kind: "Flow", spec: expect.objectContaining({ worknodes: expect.arrayContaining([expect.objectContaining({ id: "step", kind: "generated" })]) }) }) })));
  expect(marketplaceAssetPublish).not.toHaveBeenCalled();
});

it("普通成员保存自己创建的模板，CAS 失败保留内容供重试", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ ...owner, userId: "owner", isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] });
  vi.mocked(saveMarketplaceAssetDraft).mockRejectedValueOnce(Object.assign(new Error("private diagnostic"), { code: "asset.revision_conflict" }));
  const user = setup("/w/ws/marketplace/templates/template-1?edit=1");
  const editor = await screen.findByRole("textbox", { name: "模板 YAML" });
  const changed = (editor as HTMLTextAreaElement).value.replace("检查变更", "检查提交和测试");
  fireEvent.change(editor, { target: { value: changed } });
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect((await screen.findByRole("alert")).textContent).toContain("资源已更新");
  expect((editor as HTMLTextAreaElement).value).toBe(changed);
  expect(screen.getByTestId("location").textContent).toContain("?edit=1");
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledTimes(2));
  expect(vi.mocked(saveMarketplaceAssetDraft).mock.calls.map(([input]) => input.expectedRevision)).toEqual([4, 4]);
  expect(vi.mocked(saveMarketplaceAssetDraft).mock.calls[1][0]).toEqual({ assetId: "template-1", scope: "workspace", targetScope: "workspace", workspaceId: "ws", expectedRevision: 4, content: expect.objectContaining({ spec: expect.objectContaining({ prompt: "检查提交和测试" }) }) });
});

it("加入执行库复制当前定义，名称冲突保留对话框并以新标识重试，不传覆盖 revision", async () => {
  asset = { ...asset, draft: undefined, latestVersion: "1.0.0", releases: [{ id: "release-1", assetId: asset.id, version: "1.0.0", scope: "workspace", content: definition, digest: "a".repeat(64), notes: "首版", publishedBy: "owner", publishedAt: "2026-09-12T00:00:00Z" }] };
  vi.mocked(importWorkNodeArtifact).mockRejectedValueOnce(new Error("already_exists")).mockResolvedValueOnce({ definition: { name: "review-copy" } } as Awaited<ReturnType<typeof importWorkNodeArtifact>>);
  const user = setup("/w/ws/marketplace/templates/template-1");
  await user.click(await screen.findByRole("button", { name: "加入执行库" }));
  const dialog = screen.getByRole("dialog", { name: "加入工作区执行库" });
  expect(within(dialog).getByText(/使用当前保存的内容创建独立副本/)).toBeTruthy();
  expect(within(dialog).queryByRole("combobox")).toBeNull();
  await user.click(within(dialog).getByRole("button", { name: "创建" }));
  expect((await within(dialog).findByRole("alert")).textContent).toContain("已有执行库草稿不会被覆盖");
  await user.clear(within(dialog).getByLabelText("执行库标识"));
  await user.type(within(dialog).getByLabelText("执行库标识"), "review-copy");
  await user.click(within(dialog).getByRole("button", { name: "创建" }));
  await waitFor(() => expect(importWorkNodeArtifact).toHaveBeenCalledTimes(2));
  expect(vi.mocked(importWorkNodeArtifact).mock.calls[1]).toHaveLength(2);
  expect(vi.mocked(importWorkNodeArtifact).mock.calls[1][0]).toBe("ws");
  expect(parse(vi.mocked(importWorkNodeArtifact).mock.calls[1][1]).metadata).toEqual({ name: "review-copy", version: "1.0.0" });
  expect(asset.releases[0].content).toEqual(definition);
  expect(screen.getByTestId("location").textContent).toContain("/w/ws/worknodes/review-copy?mode=edit");
});


it("地址读取不创建资源，确认导入保留节点绑定与版本", async () => {
  const imported = { apiVersion: "fusion.io/v1alpha1", kind: "Flow", metadata: { name: "remote-flow", version: "2.1.0" }, spec: { title: "远端流程", description: "验证交付", worknodes: [{ id: "review", template: { name: "review", workspaceId: "source-workspace", version: "1.0.0", digest: "a".repeat(64) }, inputs: { task: "input.task" } }] } };
  vi.mocked(readMarketplaceDefinitionURL).mockResolvedValue(JSON.stringify(imported));
  const user = setup("/w/ws/marketplace?type=flow&scope=workspace");
  await user.click(await screen.findByRole("button", { name: "导入已有定义" }));
  await user.type(screen.getByLabelText("导入来源地址"), "https://example.invalid/flow.yaml");
  await user.click(screen.getByRole("button", { name: "读取定义" }));
  await screen.findByText(/已读取.*remote-flow/);
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "导入" }));
  await waitFor(() => expect(createMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ kind: "flow", name: "remote-flow", content: currentTemplateDefinition(imported) })));
});

it("更换地址并读取失败后不能提交之前的定义", async () => {
  vi.mocked(readMarketplaceDefinitionURL).mockResolvedValueOnce(JSON.stringify(definition)).mockRejectedValueOnce(new LocalizedError("catalog.marketplaceDefinitionSource.unableToLoadTheDefinitionUrlCheckCrossOrigin"));
  const user = setup("/w/ws/marketplace?type=worknode&scope=workspace");
  await user.click(await screen.findByRole("button", { name: "导入已有定义" }));
  await user.type(screen.getByLabelText("导入来源地址"), "https://example.invalid/good.yaml");
  await user.click(screen.getByRole("button", { name: "读取定义" }));
  await screen.findByText(/已读取.*review/);
  await user.clear(screen.getByLabelText("导入来源地址"));
  await user.type(screen.getByLabelText("导入来源地址"), "https://example.invalid/bad.yaml");
  await user.click(screen.getByRole("button", { name: "读取定义" }));
  await screen.findByText(/无法读取定义地址/);
  await user.click(screen.getByRole("button", { name: "导入" }));
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(screen.getByRole("alert").textContent).toContain("请先读取");
});


it.each(["workspace", "public"] as const)("%s 资源保存时可双向改变范围并保留来源工作区", async initialScope => {
  asset.scope = initialScope;
  vi.mocked(getCurrentIdentity).mockResolvedValue({ ...owner, isSystemAdmin: false });
  const user = setup("/w/ws/marketplace/templates/template-1?edit=1");
  await screen.findByRole("textbox", { name: "模板 YAML" });
  await user.click(screen.getByRole("combobox", { name: "可见范围" }));
  await user.click(screen.getByRole("option", { name: initialScope === "workspace" ? "公开" : "工作区" }));
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ assetId: asset.id, scope: initialScope, targetScope: initialScope === "workspace" ? "public" : "workspace", workspaceId: "ws", expectedRevision: 4 })));
});

it("详情优先展示最新保存内容，旧发布内容不遮蔽修改", async () => {
  asset.releases = [{ id: "old", assetId: asset.id, scope: "workspace", version: "1.0.0", content: { ...definition, spec: { ...definition.spec, prompt: "旧执行指令" } }, digest: "a".repeat(64), notes: "old", publishedBy: "owner", publishedAt: "2026-09-11T00:00:00Z" }];
  setup("/w/ws/marketplace/templates/template-1");
  expect(await screen.findByText("检查变更")).toBeTruthy();
  expect(screen.queryByText("旧执行指令")).toBeNull();
});

it("有历史发布记录的模板仍删除完整资源", async () => {
  asset.releases = [{ id: "old", assetId: asset.id, scope: "workspace", version: "1.0.0", content: definition, digest: "a".repeat(64), notes: "old", publishedBy: "owner", publishedAt: "2026-09-11T00:00:00Z" }];
  const user = setup("/w/ws/marketplace/templates/template-1");
  await user.click(await screen.findByRole("button", { name: "代码审查 更多操作" }));
  await user.click(screen.getByRole("menuitem", { name: "删除" }));
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(deleteMarketplaceAsset).toHaveBeenCalledWith({ assetId: "template-1", scope: "workspace", expectedRevision: 4 }));
});


it.each(["flow", "worknode"] as const)("%s 默认直接进入居中 Stage 1 胶囊页，不提前写入资源，切换表单后仍保留切回对话创建的胶囊", async kind => {
  const user = setup(`/w/ws/marketplace?type=${kind}&scope=public`);
  await user.click(await screen.findByRole("button", { name: /^新建 / }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("tablist", { name: "创建方式" })).toBeTruthy();
  expect(screen.getByRole("tab", { name: "Assistant 对话创建" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("tab", { name: "表单自己创建" })).toBeTruthy();
  expect(JSON.parse(screen.getByTestId("creation-task").textContent!)).toEqual(expect.objectContaining({ kind, scope: "public", workspaceId: "ws", source: "" }));
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();

  await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
  expect(screen.getByRole("tab", { name: "表单自己创建" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("tab", { name: "Assistant 对话创建" })).toBeTruthy();
  expect(screen.getByLabelText("资源标识")).toBeTruthy();

  await user.click(screen.getByRole("tab", { name: "Assistant 对话创建" }));
  await waitFor(() => expect(screen.queryByLabelText("资源标识")).toBeNull());
});


it.each([["flow", "workspace"], ["worknode", "workspace"], ["flow", "public"], ["worknode", "public"]] as const)("%s %s 从当前无版本草稿对应的精确快照复制到执行库，保留版本和依赖", async (kind, scope) => {
  const frozen = { apiVersion: "fusion.io/v1alpha1", kind: kind === "flow" ? "Flow" : "WorkNode", metadata: { name: "review", version: "0.0.0-save.4" }, spec: kind === "flow" ? { title: "代码审查", worknodes: [{ id: "review", template: { name: "pinned-node", workspaceId: "source-ws", version: "1.2.3", digest: "a".repeat(64) }, inputs: { task: "input.task" } }] } : { title: "代码审查", prompt: "检查变更", skills: ["pinned-skill"], mcp: ["existing-mcp"], timeout: "10m" } };
  const release = { id: "current", assetId: asset.id, scope, version: "0.0.0-save.4", content: frozen, digest: "a".repeat(64), notes: "Saved", publishedBy: "owner", publishedAt: "2026-11-08T00:00:00Z" };
  asset = { ...asset, kind, scope, authorUserId: scope === "public" ? "other-owner" : asset.authorUserId, maintenanceWorkspaceId: scope === "public" ? "source-ws" : "ws", hasDraftChanges: false, latestVersion: release.version, draft: { ...asset.draft!, content: currentTemplateDefinition(frozen) }, releases: [{ ...release, id: "old", version: "0.0.0-save.3", content: { ...frozen, metadata: { name: "review", version: "0.0.0-save.3" } } }, release] };
  const unchanged = structuredClone(asset);
  if (scope === "public") vi.mocked(getCurrentIdentity).mockResolvedValue({ ...owner, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] });
  vi.mocked(getMarketplaceAsset).mockResolvedValue(asset);
  vi.mocked(importFlowArtifact).mockResolvedValue({ definition: { name: "review-copy" } } as Awaited<ReturnType<typeof importFlowArtifact>>);
  vi.mocked(importWorkNodeArtifact).mockResolvedValue({ definition: { name: "review-copy" } } as Awaited<ReturnType<typeof importWorkNodeArtifact>>);
  const user = setup("/w/ws/marketplace/templates/template-1");
  await user.click(await screen.findByRole("button", { name: "加入执行库" }));
  const dialog = screen.getByRole("dialog", { name: "加入工作区执行库" });
  await user.clear(within(dialog).getByLabelText("执行库标识"));
  await user.type(within(dialog).getByLabelText("执行库标识"), "review-copy");
  await user.click(within(dialog).getByRole("button", { name: "创建" }));
  const importer = kind === "flow" ? importFlowArtifact : importWorkNodeArtifact;
  await waitFor(() => expect(importer).toHaveBeenCalledTimes(1));
  expect(parse(vi.mocked(importer).mock.calls[0][1])).toEqual({ ...frozen, metadata: { name: "review-copy", version: "0.0.0-save.4" } });
  expect(asset).toEqual(unchanged);
});

it.each(["no-current", "missing-current", "changed-draft"] as const)("%s 不使用旧快照冒充当前可用定义", async state => {
  const release = { id: "old", assetId: asset.id, scope: "workspace" as const, version: "1.0.0", content: definition, digest: "a".repeat(64), notes: "old", publishedBy: "owner", publishedAt: "2026-09-12T00:00:00Z" };
  asset = { ...asset, hasDraftChanges: state === "changed-draft", latestVersion: state === "no-current" ? undefined : state === "missing-current" ? "2.0.0" : release.version, releases: [release] };
  const user = setup("/w/ws/marketplace/templates/template-1");
  const copy = await screen.findByRole("button", { name: "加入执行库" });
  expect(copy.hasAttribute("disabled")).toBe(true);
  expect(await screen.findByText("当前定义尚未形成可用快照。请完善并保存定义后重试，或联系资源维护者。")).toBeTruthy();
  await user.click(copy);
  expect(screen.queryByRole("dialog", { name: "加入工作区执行库" })).toBeNull();
  expect(importFlowArtifact).not.toHaveBeenCalled();
  expect(importWorkNodeArtifact).not.toHaveBeenCalled();
});

it("详情面包屑使用单斜杠且定义源码页签使用显式高度弹性布局", async () => {
  const user = userEvent.setup();
  setup("/w/ws/marketplace/templates/template-1");
  await screen.findByText("检查变更");
  expect(document.body.textContent).not.toContain("Marketplace / /");
  await user.click(screen.getByRole("tab", { name: "定义源码" }));
  const sourcePanel = screen.getByRole("tabpanel");
  expect(sourcePanel.className).toContain("flex-col");
  expect(sourcePanel.className).toContain("min-h-128");
});

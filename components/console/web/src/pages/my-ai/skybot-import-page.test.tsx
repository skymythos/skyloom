// @vitest-environment jsdom
import { webcrypto } from "node:crypto";
import { crc32 } from "node:zlib";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { importChatConversation } from "../../api/chat-import";
import { createChatProject, listChatProjects, updateChatProject, type ChatProject } from "../../api/chat-projects";
import { skybotLocalConnectorClearImportStaging, skybotLocalConnectorGetImportStaging, skybotLocalConnectorStatus } from "../../api/generated/skybot-local-connector/skybot-local-connector";
import { createMarketplaceAssetDraft, getCurrentIdentity, getMarketplaceAsset, getSkillDraft, getSkillReleaseBundle, listCapabilities, listMarketplaceAssets, listSkillDrafts, listSkillSources, saveMarketplaceAssetDraft, uploadSkillDraftArchive } from "../../lib/http-api";
import { getPersonalLogicalEnvironment, listEnvironmentVariables } from "../../lib/environment-config-api";
import { currentClientDraftScope } from "../../lib/client-draft-scope";
import { getPersonalInstructions, savePersonalInstructions } from "../../lib/personal-instructions";
import { readLocalImportFile, type LocalImportItem, type LocalMCP } from "../../lib/skybot-import-package";
import type { AuthIdentity, Capability, MarketplaceAsset, SkillDraftView } from "../../lib/types";
import type { ColleagueApi } from "../../store/colleague-store";
import { MarketplaceSkillDetailPage } from "../marketplace-skill-detail-page";
import { SkyBotSettings } from "./skybot-settings-page";

vi.mock("../../api/chat-import", () => ({
  importChatConversation: vi.fn(),
}));
vi.mock("../../api/chat-projects", async importOriginal => ({
  ...(await importOriginal<typeof import("../../api/chat-projects")>()),
  listChatProjects: vi.fn(),
  createChatProject: vi.fn(),
  updateChatProject: vi.fn(),
}));
vi.mock("../../api/generated/skybot-local-connector/skybot-local-connector", () => ({
  skybotLocalConnectorStatus: vi.fn(),
  skybotLocalConnectorGetImportStaging: vi.fn(),
  skybotLocalConnectorClearImportStaging: vi.fn(),
}));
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
vi.mock("../../lib/http-api", async importOriginal => ({
  ...(await importOriginal<typeof import("../../lib/http-api")>()),
  createMarketplaceAssetDraft: vi.fn(),
  saveMarketplaceAssetDraft: vi.fn(),
  uploadSkillDraftArchive: vi.fn(),
  getCurrentIdentity: mockGetCurrentIdentity,
  getMarketplaceAsset: vi.fn(),
  listCapabilities: vi.fn(),
  listSkillDrafts: vi.fn(),
  getSkillDraft: vi.fn(),
  listSkillSources: vi.fn(),
  getSkillReleaseBundle: vi.fn(),
  listMarketplaceAssets: vi.fn(),
}));
vi.mock("../../lib/environment-config-api", async original => ({ ...(await original<typeof import("../../lib/environment-config-api")>()), getPersonalLogicalEnvironment: vi.fn(), listEnvironmentVariables: vi.fn() }));
vi.mock("../../lib/personal-instructions", () => ({ getPersonalInstructions: vi.fn(), savePersonalInstructions: vi.fn() }));

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.resetAllMocks(); });

function zipEntry(path: string, source: string, offset: number) {
  const name = Buffer.from(path);
  const body = Buffer.from(source);
  const checksum = crc32(body);
  const local = Buffer.alloc(30);
  local.writeUInt32LE(0x04034b50, 0);
  local.writeUInt16LE(20, 4);
  local.writeUInt32LE(checksum, 14);
  local.writeUInt32LE(body.length, 18);
  local.writeUInt32LE(body.length, 22);
  local.writeUInt16LE(name.length, 26);
  const entry = Buffer.alloc(46);
  entry.writeUInt32LE(0x02014b50, 0);
  entry.writeUInt16LE(20, 4);
  entry.writeUInt16LE(20, 6);
  entry.writeUInt32LE(checksum, 16);
  entry.writeUInt32LE(body.length, 20);
  entry.writeUInt32LE(body.length, 24);
  entry.writeUInt16LE(name.length, 28);
  entry.writeUInt32LE(offset, 42);
  return { local: Buffer.concat([local, name, body]), central: Buffer.concat([entry, name]) };
}

function storedZip(files: Record<string, string>) {
  let size = 0;
  const entries = Object.entries(files).map(([path, source]) => {
    const entry = zipEntry(path, source, size);
    size += entry.local.length;
    return entry;
  });
  const central = Buffer.concat(entries.map(entry => entry.central));
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(entries.length, 8);
  end.writeUInt16LE(entries.length, 10);
  end.writeUInt32LE(central.length, 12);
  end.writeUInt32LE(size, 16);
  return Buffer.concat([...entries.map(entry => entry.local), central, end]);
}

function storedPackage(items: unknown[]) {
  const bytes = Uint8Array.from(storedZip({ "manifest.json": JSON.stringify({ schemaVersion: 1, items }) }));
  const file = new File([bytes], "skymythos-connector-sync.zip", { type: "application/zip" });
  Object.defineProperty(file, "arrayBuffer", { value: async () => bytes.buffer });
  return file;
}

const instructions: LocalImportItem = { id: "a".repeat(64), kind: "instructions", source: "codex", name: "AGENTS.md", text: "本地指令" };
const projectInstructions: LocalImportItem = {
  id: "f".repeat(64),
  kind: "instructions",
  source: "claude",
  scope: "project",
  projectName: "fusion-app",
  projectPath: "/Users/alice/fusion-app",
  name: "CLAUDE.md",
  text: "工程规范",
};

function notes(overrides: Partial<LocalMCP> = {}): LocalImportItem {
  return { id: "c".repeat(64), kind: "mcp", source: "claude", name: "Notes", mcp: { transport: "http", url: "https://notes.example/mcp", ...overrides } };
}

function skill(id = "b", source: LocalImportItem["source"] = "codex", markdown = "# Review skill", files: Record<string, string> = {}): LocalImportItem {
  const contents = { "SKILL.md": `---\nname: review\ndescription: Review code\n---\n${markdown}`, ...files };
  return { id: id.repeat(64), kind: "skill", source, name: "review", archiveBase64: storedZip(contents).toString("base64"), files: Object.keys(contents) };
}

const route = "/w/ws/my-ai?section=skybot&tab=import";

function ImportRouteProbe() {
  const location = useLocation();
  const navigate = useNavigate();
  return <><output aria-label="路由参数">{location.search}</output><button onClick={() => navigate(-1)}>浏览器后退</button></>;
}

function renderImport(search = "", role: NonNullable<AuthIdentity["workspaceMemberships"]>[number]["role"] = "workspace_member") {
  vi.stubGlobal("crypto", webcrypto);
  const scope = currentClientDraftScope("ws"); scope.clear(); scope.activate();
  vi.mocked(skybotLocalConnectorStatus).mockResolvedValue({ code: "ok", info: "", data: { state: "online", environmentTier: "companion", paired: true, online: true, deviceName: "MacBook Pro", revision: 1, dispatchedDirectories: [] } });
  vi.mocked(skybotLocalConnectorGetImportStaging).mockResolvedValue({ code: "ok", info: "", data: { available: false } });
  vi.mocked(skybotLocalConnectorClearImportStaging).mockResolvedValue({ code: "ok", info: "", data: { cleared: true } });
  vi.mocked(getPersonalInstructions).mockResolvedValue({ userId: "alice", text: "原指令", revision: 4, enabled: true, updatedAt: "" });
  vi.mocked(listChatProjects).mockResolvedValue({ items: [], total: 0 });
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "alice", displayName: "Alice", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", workspaceName: "产品工作区", role }] });
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(listSkillSources).mockResolvedValue([]);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const api = { list: vi.fn() } as unknown as ColleagueApi;
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`${route}${search}`]}>
        <Routes>
          <Route path="/w/:workspaceId/my-ai" element={<><SkyBotSettings ownerId="alice" workspaceId="ws" api={api} /><ImportRouteProbe /></>} />
          <Route path="/w/:workspaceId/marketplace/skills/:capabilityId" element={<MarketplaceSkillDetailPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { user: userEvent.setup(), api, scope };
}

type User = ReturnType<typeof userEvent.setup>;

async function upload(user: User, ...items: LocalImportItem[]) {
  await user.upload(await screen.findByLabelText("选择迁移包"), storedPackage(items));
  return screen.findByRole("tablist", { name: "配置分类" });
}

async function openCategory(user: User, name: string) {
  const tabs = await screen.findByRole("tablist", { name: "配置分类" });
  await user.click(within(tabs).getByRole("tab", { name }));
}

async function choose(user: User, label: string, value: string) {
  await user.click(screen.getByRole("combobox", { name: label }));
  await user.click(screen.getByRole("option", { name: value }));
}

async function confirmImport(user: User) {
  await user.click(screen.getByRole("button", { name: "导入所选" }));
  await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "确认导入" }));
}

function mockMCPResult(id: string, servers: unknown = {}) {
  vi.mocked(createMarketplaceAssetDraft).mockResolvedValue({ id, revision: 1 } as MarketplaceAsset);
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ id, kind: "mcp", status: "active", releases: [], draft: { content: { mcpServers: servers } } } as unknown as MarketplaceAsset);
}

it("兼容旧迁移包，合并后的迁移包保留全部来源", async () => {
  const legacy = await readLocalImportFile(storedPackage([instructions]));
  expect(legacy.items[0].source).toBe("codex");
  expect(legacy.items[0].sources).toBeUndefined();
  const merged = await readLocalImportFile(storedPackage([{ ...instructions, sources: ["codex", "claude"] }]));
  expect(merged.items[0].sources).toEqual(["codex", "claude"]);
  expect(merged.items[0].id).toBe(legacy.items[0].id);
});

it.each([[], ["codex", "codex"], ["foreign"], ["claude"], ["claude", "codex"], ["codex", "claude", "codex"], "codex", null])("拒绝来源元数据不一致的迁移包：%j", async sources => {
  await expect(readLocalImportFile(storedPackage([{ ...instructions, sources }]))).rejects.toThrow();
});

it("默认展示 Connector 一键推送与开源 SkyBot 客户端获取折叠区，无内置安装包下载", async () => {
  const { user } = renderImport();
  expect(await screen.findByText(/MacBook Pro · 连接器已在线/)).toBeTruthy();
  const launch = screen.getByRole("link", { name: "唤起 SkyBot 客户端扫描同步" });
  expect(launch.getAttribute("href")).toBe(`skymythos-connector://pack-config?server=${encodeURIComponent(window.location.origin)}&workspace=ws`);
  expect(screen.queryByText(/import scan --out/)).toBeNull();
  expect(screen.queryByRole("link", { name: "下载 skymythos" })).toBeNull();

  await user.click(screen.getByRole("button", { name: /尚未安装客户端？前往开源 SkyBot 获取/ }));
  const download = await screen.findByRole("link", { name: "前往开源 SkyBot 获取客户端" });
  expect(download.getAttribute("href")).toBe("https://github.com/SkyMythos-ai/skybot");
  expect(download.getAttribute("target")).toBe("_blank");
  expect(screen.queryByRole("combobox")).toBeNull();
});

it("?staged=latest 自动拉取暂存清单并清理 URL 参数，上传新包调用清理接口", async () => {
  vi.stubGlobal("crypto", webcrypto);
  const scope = currentClientDraftScope("ws"); scope.clear(); scope.activate();
  vi.mocked(skybotLocalConnectorStatus).mockResolvedValue({ code: "ok", info: "", data: { state: "online", environmentTier: "companion", paired: true, online: true, deviceName: "Studio", revision: 1, dispatchedDirectories: [] } });
  vi.mocked(skybotLocalConnectorGetImportStaging).mockResolvedValue({
    code: "ok",
    info: "",
    data: {
      available: true,
      stagingId: "stg-1",
      deviceName: "Studio",
      itemCount: 1,
      manifest: { schemaVersion: 1, items: [instructions] } as never,
    },
  });
  vi.mocked(skybotLocalConnectorClearImportStaging).mockResolvedValue({ code: "ok", info: "", data: { cleared: true } });
  vi.mocked(getPersonalInstructions).mockResolvedValue({ userId: "alice", text: "", revision: 0, enabled: false, updatedAt: "" });
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "alice", displayName: "Alice", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", workspaceName: "产品工作区", role: "workspace_member" }] });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const api = { list: vi.fn() } as unknown as ColleagueApi;
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`${route}&staged=latest`]}>
        <Routes>
          <Route path="/w/:workspaceId/my-ai" element={<><SkyBotSettings ownerId="alice" workspaceId="ws" api={api} /><ImportRouteProbe /></>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );

  expect(await screen.findByRole("tablist", { name: "配置分类" })).toBeTruthy();
  expect(screen.getByText(/Studio · SkyBot/)).toBeTruthy();
  expect(screen.getByLabelText("路由参数").textContent).not.toContain("staged=");

  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "上传新包" }));
  await waitFor(() => expect(skybotLocalConnectorClearImportStaging).toHaveBeenCalledWith({}));
  expect(await screen.findByRole("link", { name: "唤起 SkyBot 客户端扫描同步" })).toBeTruthy();
});

it("唤起连接器后进入等待推送态，支持立即检查空槽提示与收到推送后自动展开工作台", async () => {
  const { user } = renderImport();
  const launch = await screen.findByRole("link", { name: "唤起 SkyBot 客户端扫描同步" });
  launch.addEventListener("click", event => event.preventDefault());
  await user.click(launch);

  expect(await screen.findByText("正在等待 SkyBot 客户端推送配置…")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "立即检查" }));
  expect(await screen.findByText(/未发现待审配置包/)).toBeTruthy();

  await user.click(launch);
  expect(await screen.findByText("正在等待 SkyBot 客户端推送配置…")).toBeTruthy();
  vi.mocked(skybotLocalConnectorGetImportStaging).mockResolvedValueOnce({
    code: "ok",
    info: "",
    data: {
      available: true,
      stagingId: "stg-2",
      deviceName: "Workstation",
      itemCount: 1,
      manifest: { schemaVersion: 1, items: [instructions] } as never,
    },
  });
  await user.click(screen.getByRole("button", { name: "立即检查" }));
  expect(await screen.findByRole("tablist", { name: "配置分类" })).toBeTruthy();
  expect(screen.getByText(/Workstation · SkyBot/)).toBeTruthy();
});

it("四分类工作台分栏展示、空类省略且预览不改变勾选状态", async () => {
  const { user, api } = renderImport();
  const tabs = await upload(user, instructions, projectInstructions, skill(), notes());
  expect(within(tabs).getAllByRole("tab").map(tab => tab.getAttribute("aria-label"))).toEqual(["个人指令", "工程指令", "Skills", "MCP"]);
  expect(within(tabs).getByRole("tab", { name: "个人指令" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getAllByRole("tabpanel", { name: /个人指令|工程指令|Skills|MCP/ })).toHaveLength(1);
  expect(screen.queryByRole("checkbox", { name: "review" })).toBeNull();

  const checkbox = screen.getByRole("checkbox", { name: "AGENTS.md" });
  await waitFor(() => expect(checkbox.getAttribute("aria-checked")).toBe("true"));
  await user.click(checkbox);
  expect(checkbox.getAttribute("aria-checked")).toBe("false");

  const preview = screen.getByRole("button", { name: "预览内容：AGENTS.md", description: "Codex" });
  preview.focus();
  await user.keyboard("{Enter}");
  expect(preview.getAttribute("aria-current")).toBeTruthy();
  expect(within(screen.getByRole("region", { name: "内容预览" })).getByText("本地指令")).toBeTruthy();
  expect(checkbox.getAttribute("aria-checked")).toBe("false");

  await openCategory(user, "工程指令");
  expect(await screen.findByRole("combobox", { name: "目标项目" })).toBeTruthy();
  await openCategory(user, "Skills");
  const skillPreview = within(screen.getByRole("region", { name: "内容预览" }));
  expect(await skillPreview.findByText("Review code")).toBeTruthy();
  await user.click(skillPreview.getByRole("button", { name: "文件元数据" }));
  expect(skillPreview.getByLabelText("源码", { selector: "pre" }).textContent).toContain("name: review");
  expect(api.list).not.toHaveBeenCalled();
});

it("空类省略，同名不同来源可单选，分类全选与全局全选范围独立", async () => {
  const { user } = renderImport();
  const tabs = await upload(user, skill(), skill("d", "claude", "# Independent review"), notes());
  expect(within(tabs).queryByRole("tab", { name: "个人指令" })).toBeNull();
  const codex = screen.getByRole("checkbox", { name: "review", description: "Codex" });
  const claude = screen.getByRole("checkbox", { name: "review", description: "Claude Code" });
  const category = screen.getByRole("checkbox", { name: "选择Skills" });
  const all = screen.getByRole("checkbox", { name: "全选" });
  await waitFor(() => expect(all.getAttribute("aria-checked")).toBe("true"));

  await user.click(codex);
  expect(codex.getAttribute("aria-checked")).toBe("false");
  expect(claude.getAttribute("aria-checked")).toBe("true");
  expect(category.getAttribute("aria-checked")).toBe("mixed");
  await user.click(category);
  expect(codex.getAttribute("aria-checked")).toBe("true");
  expect(claude.getAttribute("aria-checked")).toBe("true");

  await user.click(all);
  expect(all.getAttribute("aria-checked")).toBe("false");
  await openCategory(user, "MCP");
  expect(screen.getByRole("checkbox", { name: "Notes" }).getAttribute("aria-checked")).toBe("false");
  await user.click(all);
  expect(screen.getByRole("checkbox", { name: "Notes" }).getAttribute("aria-checked")).toBe("true");
});

it("精确对比线上配置：新增/可更新默认勾选，无变化默认不勾选，同名冲突禁选并可跳转市场", async () => {
  const { user } = renderImport("", "workspace_viewer");
  vi.mocked(getPersonalInstructions).mockResolvedValue({ userId: "alice", text: "本地指令", revision: 4, enabled: true, updatedAt: "" });
  vi.mocked(listMarketplaceAssets).mockResolvedValue([
    { id: "mcp-ro", kind: "mcp", name: "notes", displayName: "Notes", scope: "workspace", status: "active", builtin: true, authorUserId: "admin", revision: 2, releases: [] } as unknown as MarketplaceAsset,
  ]);
  await upload(user, instructions, notes());

  await waitFor(() => expect(within(screen.getByRole("list", { name: "个人指令" })).getByText("无变化")).toBeTruthy());
  expect(screen.getByRole("checkbox", { name: "AGENTS.md" }).getAttribute("aria-checked")).toBe("false");

  await openCategory(user, "MCP");
  expect(await within(screen.getByRole("list", { name: "MCP" })).findByText("同名冲突")).toBeTruthy();
  const mcpBox = screen.getByRole("checkbox", { name: "Notes" });
  expect(mcpBox).toHaveProperty("disabled", true);
  expect(mcpBox.getAttribute("aria-checked")).toBe("false");
  expect(screen.getAllByRole("link", { name: "在能力市场查看" })[0].getAttribute("href")).toBe("/w/ws/marketplace/mcps/mcp-ro");
});

it("工程指令自动匹配已有项目或新建同名项目并写入指令", async () => {
  const { user } = renderImport();
  const existing: ChatProject = {
    id: "proj-1",
    userId: "alice",
    workspaceId: "ws",
    name: "fusion-app",
    rootPath: "/Users/alice/fusion-app",
    instructions: "旧项目指令",
    revision: 5,
    archived: false,
    createdAt: "",
    updatedAt: "",
  };
  const newProjectItem: LocalImportItem = {
    id: "e".repeat(64),
    kind: "instructions",
    source: "codex",
    scope: "project",
    projectName: "fresh-repo",
    projectPath: "/Users/alice/fresh-repo",
    name: "AGENTS.md",
    text: "新仓库规范",
  };
  vi.mocked(listChatProjects).mockResolvedValue({ items: [existing], total: 1 });
  vi.mocked(updateChatProject).mockResolvedValue({ ...existing, revision: 6 });
  vi.mocked(createChatProject).mockResolvedValue({ ...existing, id: "proj-2", name: "fresh-repo", revision: 1 });

  await upload(user, projectInstructions, newProjectItem);
  const list = screen.getByRole("list", { name: "工程指令" });
  expect(await within(list).findByText("可更新")).toBeTruthy();
  expect(within(list).getByText("新增")).toBeTruthy();

  await confirmImport(user);
  await waitFor(() => expect(updateChatProject).toHaveBeenCalledWith(expect.objectContaining({
    workspaceId: "ws",
    projectId: "proj-1",
    instructions: "旧项目指令\n\n---\n\n工程规范",
    expectedRevision: 5,
  })));
  await waitFor(() => expect(createChatProject).toHaveBeenCalledWith(expect.objectContaining({
    workspaceId: "ws",
    name: "fresh-repo",
    kind: "project",
    instructions: "新仓库规范",
  })));
  await waitFor(() => expect(skybotLocalConnectorClearImportStaging).toHaveBeenCalled());
});

it("可更新 Skill 支持双栏对比并原位更新，可更新 MCP 调 saveMarketplaceAssetDraft 保留凭据", async () => {
  const { user } = renderImport();
  const capabilityId = "workspace_private:ws:skill:review";
  vi.mocked(listSkillDrafts).mockResolvedValue([
    { capabilityId, name: "review", displayName: "review", owner: "Alice", scope: "workspace_private", workspaceId: "ws", revision: 2, updatedAt: "2026-11-27", source: { type: "zip" } },
  ]);
  vi.mocked(getSkillDraft).mockResolvedValue({
    capabilityId,
    name: "review",
    displayName: "review",
    scope: "workspace_private",
    workspaceId: "ws",
    revision: 2,
    files: [{ path: "SKILL.md", kind: "text", content: "---\nname: review\n---\n# Old review" }],
  });
  vi.mocked(uploadSkillDraftArchive).mockResolvedValue({ capabilityId, name: "review", displayName: "review", scope: "workspace_private", revision: 3, files: [] } as SkillDraftView);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([
    {
      id: "mcp-notes",
      kind: "mcp",
      name: "notes",
      displayName: "Notes",
      scope: "workspace",
      status: "active",
      originWorkspaceId: "ws",
      authorUserId: "alice",
      revision: 9,
      draft: { content: { mcpServers: { notes: { type: "remote_mcp", url: "https://old.example/mcp", transport: "streamable-http", auth: { type: "none" } } } }, revision: 9, updatedBy: "alice", updatedAt: "" },
      releases: [],
    } as unknown as MarketplaceAsset,
  ]);
  vi.mocked(saveMarketplaceAssetDraft).mockResolvedValue({ id: "mcp-notes", revision: 10 } as MarketplaceAsset);
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ id: "mcp-notes", kind: "mcp", status: "active", releases: [], draft: { content: { mcpServers: {} } } } as unknown as MarketplaceAsset);

  await upload(user, skill("b", "codex", "# New review"), notes());
  expect(await within(screen.getByRole("list", { name: "Skills" })).findByText("可更新")).toBeTruthy();
  const inspector = screen.getByRole("region", { name: "内容预览" });
  expect(await within(inspector).findByText("线上当前版本")).toBeTruthy();
  expect(within(inspector).getByText("本机待同步版本")).toBeTruthy();

  await openCategory(user, "MCP");
  expect(await within(screen.getByRole("list", { name: "MCP" })).findByText("可更新")).toBeTruthy();
  await confirmImport(user);

  await waitFor(() => expect(uploadSkillDraftArchive).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({
    assetId: "mcp-notes",
    expectedRevision: 9,
  })));
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it("Skill ZIP 文件预览读取真实正文，切换源码且不发起对包内 URL 的请求", async () => {
  const { user } = renderImport();
  const request = vi.fn().mockRejectedValue(new Error("unexpected fetch"));
  vi.stubGlobal("fetch", request);
  const markdown = "# Review skill\n\n![remote](https://preview.invalid/pixel.png)\n\n![relative](./image.png)\n\n<iframe src=\"https://preview.invalid/frame\"></iframe>\n\n[外部链接](https://preview.invalid/reference)\n\n<script>globalThis.zipRan = true</script>";
  await upload(user, skill("b", "codex", markdown, { "scripts/review.sh": "echo preview-safe", "references/checklist.md": "# Checklist\n\nReview changes" }));
  await user.click(screen.getByRole("button", { name: "预览内容：review" }));
  const inspector = screen.getByRole("region", { name: "内容预览" });
  expect(await within(inspector).findByRole("heading", { name: "Review skill" })).toBeTruthy();
  expect(inspector.querySelector("img[src], iframe, script, a[href]")).toBeNull();
  expect(request).not.toHaveBeenCalled();
  expect(Reflect.has(globalThis, "zipRan")).toBe(false);
  await choose(user, "预览文件", "references/checklist.md");
  expect(await within(inspector).findByRole("heading", { name: "Checklist" })).toBeTruthy();
  await user.click(within(inspector).getByRole("tab", { name: "源码" }));
  expect(await within(inspector).findByText(/# Checklist/)).toBeTruthy();
  await choose(user, "预览文件", "scripts/review.sh");
  expect(await within(inspector).findByText(/echo preview-safe/)).toBeTruthy();
});

it("坏 Skill ZIP 在 Inspector 就地报错，仍可查看同类其他条目", async () => {
  const { user } = renderImport();
  await upload(user, { ...skill(), name: "broken", archiveBase64: "eA==" } as LocalImportItem, skill("d"));
  await user.click(screen.getByRole("button", { name: "预览内容：broken" }));
  expect(await within(screen.getByRole("region", { name: "内容预览" })).findByRole("alert")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "预览内容：review" }));
  expect(await within(screen.getByRole("region", { name: "内容预览" })).findByRole("heading", { name: "Review skill" })).toBeTruthy();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it("指令合并草稿跨分类保留，全选只增加 MCP 时不清掉编辑，确认按现有版本保存", async () => {
  const { user } = renderImport();
  mockMCPResult("notes-id");
  vi.mocked(savePersonalInstructions).mockResolvedValue({ userId: "alice", text: "确认指令", revision: 5, enabled: true, updatedAt: "" });
  await upload(user, instructions, notes());
  await waitFor(() => expect(screen.getByRole("checkbox", { name: "AGENTS.md" }).getAttribute("aria-checked")).toBe("true"));
  await user.click(screen.getByRole("button", { name: "预览内容：AGENTS.md" }));
  await user.click(screen.getByRole("tab", { name: "保存后的 AGENTS.md" }));
  const editor = await screen.findByRole<HTMLTextAreaElement>("textbox", { name: "保存后的 AGENTS.md" });
  expect(editor.value).toBe("原指令\n\n---\n\n本地指令");
  fireEvent.change(editor, { target: { value: "确认指令" } });
  await openCategory(user, "MCP");
  await waitFor(() => expect(screen.getByRole("checkbox", { name: "Notes" }).getAttribute("aria-checked")).toBe("true"));
  await openCategory(user, "个人指令");
  await user.click(screen.getByRole("button", { name: "预览内容：AGENTS.md" }));
  await user.click(screen.getByRole("tab", { name: "保存后的 AGENTS.md" }));
  expect((await screen.findByRole<HTMLTextAreaElement>("textbox", { name: "保存后的 AGENTS.md" })).value).toBe("确认指令");
  await confirmImport(user);
  await waitFor(() => expect(savePersonalInstructions).toHaveBeenCalledWith("alice", { text: "确认指令", enabled: true, expectedRevision: 4 }));
});

it("URL 分类与筛选可回退，离开导入再返回保留 MCP 草稿", async () => {
  const { user } = renderImport("&importKind=mcp&importStatus=all");
  await upload(user, instructions, notes(), { ...notes(), id: "e".repeat(64), name: "Calendar" });
  expect(screen.getByRole("tab", { name: "MCP" }).getAttribute("aria-selected")).toBe("true");
  const preview = screen.getByRole("button", { name: "预览内容：Notes" });
  await user.click(preview);
  const field = await screen.findByRole("textbox", { name: "服务地址" });
  fireEvent.change(field, { target: { value: "https://changed.example/mcp" } });
  expect(preview.getAttribute("aria-current")).toBeTruthy();
  expect((field as HTMLInputElement).value).toBe("https://changed.example/mcp");
  await openCategory(user, "个人指令");
  await choose(user, "显示项目", "已导入");
  expect(screen.getByLabelText("路由参数").textContent).toContain("importKind=instructions");
  expect(screen.getByLabelText("路由参数").textContent).toContain("importStatus=imported");
  await user.click(screen.getByRole("button", { name: "浏览器后退" }));
  expect(screen.getByRole("button", { name: "预览内容：AGENTS.md" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "关于我" }));
  await user.click(await screen.findByRole("button", { name: "浏览器后退" }));
  await openCategory(user, "MCP");
  await user.click(screen.getByRole("button", { name: "预览内容：Notes" }));
  expect((await screen.findByRole<HTMLInputElement>("textbox", { name: "服务地址" })).value).toBe("https://changed.example/mcp");
});

it("不完整的 MCP 在提交前定位核对项，确认取消不写入，成功保留配置凭据链接", async () => {
  const { user } = renderImport();
  const servers = { notes: { type: "remote_mcp", url: "https://notes.example/mcp", transport: "streamable-http", auth: { type: "header" }, parameterBindings: { headers: { Authorization: { kind: "envRef", key: "NOTES_HEADERS_1_AUTHORIZATION", secret: true } } } } };
  mockMCPResult("mcp-1", servers);
  vi.mocked(getPersonalLogicalEnvironment).mockResolvedValue({ id: "env" } as never);
  vi.mocked(listEnvironmentVariables).mockResolvedValue([]);
  await upload(user, instructions, { ...notes({ headerNames: ["Authorization"], queryNames: ["token"] }), sources: ["claude", "codex"] });
  await waitFor(() => expect(screen.getByRole("checkbox", { name: "AGENTS.md" }).getAttribute("aria-checked")).toBe("true"));
  await user.click(screen.getByRole("checkbox", { name: "AGENTS.md" }));
  await user.click(screen.getByRole("button", { name: "导入所选" }));
  expect(await screen.findByText(/请选择要迁移的认证方式/)).toBeTruthy();
  expect(screen.getByRole("tab", { name: "MCP" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  await choose(user, "认证方式", "Header");
  await user.click(screen.getByRole("button", { name: "导入所选" }));
  const confirmation = within(await screen.findByRole("alertdialog"));
  expect(confirmation.getByText(/产品工作区.*工作区成员可查看和使用/)).toBeTruthy();
  await user.click(confirmation.getByRole("button", { name: "取消" }));
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(savePersonalInstructions).not.toHaveBeenCalled();
  await confirmImport(user);
  expect((await screen.findByRole("link", { name: "配置凭据" })).getAttribute("href")).toBe("/w/ws/connectors?connector=mcp%3Amcp-1&from=skybot-import");
  expect(createMarketplaceAssetDraft).toHaveBeenCalledTimes(1);
  expect(createMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ scope: "workspace", workspaceId: "ws", kind: "mcp", name: "notes", content: { mcpServers: servers } }));
  expect(savePersonalInstructions).not.toHaveBeenCalled();
});

it("只读工作区阻止导入共享定义，取消选择后仍可导入账户指令", async () => {
  const { user } = renderImport("", "workspace_viewer");
  await upload(user, instructions, notes());
  expect(await screen.findByText(/当前工作区不可写/)).toBeTruthy();
  expect(screen.getByRole("button", { name: "导入所选" })).toHaveProperty("disabled", true);
  await openCategory(user, "MCP");
  await user.click(screen.getByRole("checkbox", { name: "Notes" }));
  await confirmImport(user);
  await waitFor(() => expect(savePersonalInstructions).toHaveBeenCalledTimes(1));
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it("部分成功后仅重试失败 MCP，已导入指令可在历史筛选预览且无复选框", async () => {
  const { user } = renderImport();
  vi.mocked(savePersonalInstructions).mockResolvedValue({ userId: "alice", text: "本地指令", revision: 5, enabled: true, updatedAt: "" });
  mockMCPResult("mcp-retried");
  vi.mocked(createMarketplaceAssetDraft).mockRejectedValueOnce(new Error("offline"));
  await upload(user, instructions, notes());
  await waitFor(() => expect(screen.getByText("已选 2 项")).toBeTruthy());
  await confirmImport(user);
  await waitFor(() => expect(screen.getByText("已选 1 项")).toBeTruthy());
  await openCategory(user, "个人指令");
  await choose(user, "显示项目", "已导入");
  const preview = screen.getByRole("button", { name: "预览内容：AGENTS.md" });
  expect(screen.queryByRole("checkbox", { name: "AGENTS.md" })).toBeNull();
  await user.click(preview);
  expect(within(screen.getByRole("region", { name: "内容预览" })).getByText("本地指令")).toBeTruthy();
  await openCategory(user, "MCP");
  await choose(user, "显示项目", "待处理");
  expect(screen.getByRole("checkbox", { name: "Notes" }).getAttribute("aria-checked")).toBe("true");
  await user.click(screen.getByRole("button", { name: "预览内容：Notes" }));
  expect(await within(screen.getByRole("region", { name: "内容预览" })).findByRole("alert")).toBeTruthy();
  await confirmImport(user);
  expect(await screen.findByRole("link", { name: "在能力市场查看" })).toBeTruthy();
  expect(savePersonalInstructions).toHaveBeenCalledTimes(1);
  expect(createMarketplaceAssetDraft).toHaveBeenCalledTimes(2);
  const [first, retry] = vi.mocked(createMarketplaceAssetDraft).mock.calls;
  expect(first[0].idempotencyKey).toEqual(expect.any(String));
  expect(retry[0].idempotencyKey).toBe(first[0].idempotencyKey);
  expect(screen.getByRole("checkbox", { name: "全选" })).toHaveProperty("disabled", true);
});

it("作用域失效后迟到的导入响应不能恢复旧结果", async () => {
  const { user, scope } = renderImport();
  let resolve!: (value: MarketplaceAsset) => void;
  vi.mocked(createMarketplaceAssetDraft).mockReturnValue(new Promise(done => { resolve = done; }));
  await upload(user, notes());
  await waitFor(() => expect(screen.getByRole("checkbox", { name: "Notes" }).getAttribute("aria-checked")).toBe("true"));
  await confirmImport(user);
  await waitFor(() => expect(createMarketplaceAssetDraft).toHaveBeenCalledTimes(1));
  act(() => scope.clear());
  await act(async () => { resolve({ id: "late", revision: 1 } as MarketplaceAsset); });
  expect(screen.queryByRole("checkbox", { name: "Notes" })).toBeNull();
  expect(screen.queryByRole("link", { name: "在能力市场查看" })).toBeNull();
});

it("保存后的 AGENTS.md 去重标签、支持源码/预览切换保留草稿，且底栏按视图显隐核对合并结果", async () => {
  const { user } = renderImport();
  await upload(user, instructions, notes());
  await waitFor(() => expect(screen.getByRole("checkbox", { name: "AGENTS.md" }).getAttribute("aria-checked")).toBe("true"));

  expect(screen.getByRole("button", { name: "核对合并结果" })).toBeTruthy();
  await openCategory(user, "MCP");
  expect(screen.getByRole("button", { name: "核对合并结果" })).toBeTruthy();

  await user.click(screen.getByRole("button", { name: "核对合并结果" }));
  expect(screen.getByRole("tab", { name: "个人指令" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("tab", { name: "保存后的 AGENTS.md" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.queryByRole("button", { name: "核对合并结果" })).toBeNull();

  const inspector = screen.getByRole("region", { name: "内容预览" });
  expect(within(inspector).getAllByText("保存后的 AGENTS.md")).toHaveLength(1);

  const editor = await within(inspector).findByRole<HTMLTextAreaElement>("textbox", { name: "保存后的 AGENTS.md" });
  const draft = "# 合并后标题\n\n[外链](https://preview.invalid)";
  fireEvent.change(editor, { target: { value: draft } });
  expect(within(inspector).getByText(`${Array.from(draft).length} / 6,000 字符`)).toBeTruthy();

  await user.click(within(inspector).getByRole("tab", { name: "预览" }));
  expect(await within(inspector).findByRole("heading", { name: "合并后标题" })).toBeTruthy();
  expect(inspector.querySelector("a[href]")).toBeNull();
  expect(within(inspector).getByText(`${Array.from(draft).length} / 6,000 字符`)).toBeTruthy();

  await user.click(within(inspector).getByRole("tab", { name: "源码" }));
  expect((await within(inspector).findByRole<HTMLTextAreaElement>("textbox", { name: "保存后的 AGENTS.md" })).value).toBe(draft);

  await user.click(within(inspector).getByRole("tab", { name: "迁入内容" }));
  expect(screen.getByRole("button", { name: "核对合并结果" })).toBeTruthy();
});

it("导入本机 Skill 走工作区标准接口并进入文件与指令工作台详情页", async () => {
  const { user } = renderImport();
  const capabilityId = "workspace_private:ws:skill:review";
  const files: SkillDraftView["files"] = [
    { path: "SKILL.md", kind: "text", content: "---\nname: review\ndescription: Review code\n---\n# Review skill", size: 60 },
    { path: "references/checklist.md", kind: "text", content: "# Checklist\n\nReview changes", size: 28 },
  ];
  const draft: SkillDraftView = {
    capabilityId, name: "review", displayName: "review", scope: "workspace_private", workspaceId: "ws", ownerUserId: "alice",
    revision: 1, source: { type: "zip" }, files, createdAt: "2026-11-24T00:00:00Z", updatedAt: "2026-11-24T00:00:00Z", updatedBy: "alice",
  };
  const savedVersion = `0.0.0-saved.${"a".repeat(64)}`;
  const capability: Capability = {
    id: capabilityId, scope: "workspace_private", workspaceId: "ws", ownerUserId: "alice", kind: "skill", name: "review", displayName: "review", owner: "Alice",
    releases: [{ version: savedVersion, sha256: "a".repeat(64), manifestSha256: "b".repeat(64), size: 128, publishedAt: "2026-11-24T00:00:00Z", manifest: { apiVersion: "fusion.io/v1alpha1", kind: "skill", name: "review", owner: "Alice", version: savedVersion, raw: "" } }],
    tags: { latest: savedVersion }, tagRevision: 1, createdAt: "2026-11-24T00:00:00Z", updatedAt: "2026-11-24T00:00:00Z", updatedBy: "alice",
  };
  vi.mocked(uploadSkillDraftArchive).mockResolvedValue(draft);
  vi.mocked(listCapabilities).mockResolvedValue([capability]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(getSkillDraft).mockResolvedValue(draft);
  vi.mocked(getSkillReleaseBundle).mockResolvedValue({
    capabilityId, scope: "workspace_private", workspaceId: "ws", name: "review", displayName: "review",
    release: capability.releases[0],
    summary: { entryCount: 2, fileCount: 2, totalBytes: 88, sha256: "a".repeat(64), metadata: { name: "review", description: "Review code", version: savedVersion } },
    files: files.map(file => ({ path: file.path, size: file.size ?? 0, kind: "file" as const, mode: 0o644, text: true, content: file.content })),
  });

  await upload(user, skill("b", "codex", "# Review skill", { "references/checklist.md": "# Checklist\n\nReview changes" }));
  await waitFor(() => expect(screen.getByRole("checkbox", { name: "review" }).getAttribute("aria-checked")).toBe("true"));
  await confirmImport(user);

  const link = await screen.findByRole("link", { name: "在能力市场查看" });
  expect(link.getAttribute("href")).toBe(`/w/ws/marketplace/skills/${encodeURIComponent(capabilityId)}`);
  expect(uploadSkillDraftArchive).toHaveBeenCalledWith(expect.objectContaining({
    workspaceId: "ws", scope: "workspace_private", name: "review", displayName: "review", owner: "Alice", filename: "review.zip",
  }));
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();

  await user.click(link);
  expect(await screen.findByRole("heading", { name: "review" })).toBeTruthy();
  expect(screen.getByRole("tab", { name: "文件与指令" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("button", { name: "编辑" })).toBeTruthy();
  const tree = await screen.findByRole("navigation", { name: "Skill 文件目录" });
  expect(within(tree).getByRole("button", { name: "SKILL.md" })).toBeTruthy();
  expect(within(tree).getByRole("button", { name: "checklist.md" })).toBeTruthy();
});

it("确认导入弹窗按分类聚合展示且仅在含 MCP 时提示凭据保留，不再每行重复分类后缀", async () => {
  const { user } = renderImport();
  const secondSkill: LocalImportItem = { ...skill("d", "claude", "# Find skills"), name: "find-skills" };
  await upload(user, instructions, skill(), secondSkill);
  await waitFor(() => expect(screen.getByText("已选 3 项")).toBeTruthy());

  await user.click(screen.getByRole("button", { name: "导入所选" }));
  const dialog = await screen.findByRole("alertdialog", { name: "确认导入" });
  const modal = within(dialog);
  const description = document.getElementById(dialog.getAttribute("aria-describedby") ?? "")?.textContent ?? "";
  expect(description).toContain("所选 Skill 文件将保存至「产品工作区」");
  expect(description).not.toContain("MCP 定义");
  expect(description).not.toContain("个人环境已填凭据");

  expect(modal.getByText("已选 3 项")).toBeTruthy();
  expect(modal.getByText("合并到你的 AGENTS.md")).toBeTruthy();
  expect(modal.getByText("保存至「产品工作区」")).toBeTruthy();
  expect(within(modal.getByRole("list", { name: "个人指令" })).getByText("AGENTS.md")).toBeTruthy();
  const skillsList = within(modal.getByRole("list", { name: "Skills" }));
  expect(skillsList.getByText("review")).toBeTruthy();
  expect(skillsList.getByText("find-skills")).toBeTruthy();
  expect(modal.queryByText(/· Skills/)).toBeNull();
});

it("本机路径 stdio MCP 默认不自动勾选且禁选，预览使用礼貌提示且不阻塞其余项直接导入", async () => {
  const { user } = renderImport();
  const unsupportedStdio: LocalImportItem = {
    id: "7".repeat(64),
    kind: "mcp",
    source: "claude",
    name: "local-node-mcp",
    mcp: { transport: "stdio", command: "node", args: ["/Users/alice/mcp.js"] },
  };
  const validStdio: LocalImportItem = {
    id: "8".repeat(64),
    kind: "mcp",
    source: "codex",
    name: "browser-mcp",
    mcp: { transport: "stdio", command: "npx", args: ["-y", "@scope/browser-mcp"] },
  };
  mockMCPResult("mcp-browser");
  vi.mocked(savePersonalInstructions).mockResolvedValue({ userId: "alice", text: "确认指令", revision: 5, enabled: true, updatedAt: "" });

  await upload(user, instructions, unsupportedStdio, validStdio);
  await waitFor(() => expect(screen.getByText("已选 2 项")).toBeTruthy());

  await openCategory(user, "MCP");
  const unsupportedCheckbox = screen.getByRole("checkbox", { name: "local-node-mcp" });
  const validCheckbox = screen.getByRole("checkbox", { name: "browser-mcp" });
  expect(unsupportedCheckbox.getAttribute("aria-checked")).toBe("false");
  expect(unsupportedCheckbox).toHaveProperty("disabled", true);
  expect(validCheckbox.getAttribute("aria-checked")).toBe("true");
  expect(within(screen.getByRole("list", { name: "MCP" })).getByText("需手动配置")).toBeTruthy();

  await user.click(screen.getByRole("button", { name: "预览内容：local-node-mcp" }));
  const inspector = within(screen.getByRole("region", { name: "内容预览" }));
  expect(inspector.getByText("需手动配置")).toBeTruthy();
  expect(inspector.getByRole("status").textContent).toContain("本机启动命令依赖本机路径或参数");
  expect(inspector.queryByRole("alert")).toBeNull();
  expect(inspector.queryByText(/请核对服务地址或启动命令/)).toBeNull();

  await confirmImport(user);
  await waitFor(() => expect(savePersonalInstructions).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(createMarketplaceAssetDraft).toHaveBeenCalledTimes(1));
  expect(createMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ name: "browser-mcp" }));
});

it("支持预览与导入 Codex/Claude Code 历史会话，默认限预选前 5 条，只读成员也可导入并跳转 SkyBot 对话", async () => {
  const { user } = renderImport("", "workspace_viewer");
  vi.mocked(listChatProjects).mockResolvedValue({
    items: [{ id: "proj-repo", userId: "alice", workspaceId: "ws", name: "my-repo", rootPath: "/Users/alice/my-repo", archived: false, revision: 1, createdAt: "", updatedAt: "" }],
    total: 1,
  });
  vi.mocked(importChatConversation).mockResolvedValue({
    conversation: { id: "chat-import-xyz", userId: "alice", workspaceId: "ws", title: "会话 1", createdAt: "", updatedAt: "" },
    messages: [],
  } as never);

  const sessions: LocalImportItem[] = Array.from({ length: 6 }, (_, index) => ({
    id: String(index + 1).repeat(64),
    kind: "session",
    source: index % 2 === 0 ? "codex" : "claude",
    name: `会话 ${index + 1}`,
    projectName: index === 0 ? "my-repo" : undefined,
    projectPath: index === 0 ? "/Users/alice/my-repo" : undefined,
    session: {
      sessionId: `sess-${index + 1}`,
      title: `会话 ${index + 1}`,
      cwd: index === 0 ? "/Users/alice/my-repo" : undefined,
      updatedAt: "2026-12-09T10:00:00Z",
      messageCount: 2,
      truncated: index === 0,
      messages: [
        { role: "user", text: `问题 ${index + 1}`, createdAt: "2026-12-09T09:59:00Z" },
        { role: "assistant", text: `回答 ${index + 1}`, createdAt: "2026-12-09T10:00:00Z" },
      ],
    },
  }));

  await upload(user, ...sessions);
  await waitFor(() => expect(screen.getByText("已选 5 项")).toBeTruthy());
  expect(screen.queryByText(/当前工作区不可写/)).toBeNull();
  expect(screen.getByRole("checkbox", { name: "会话 1" }).getAttribute("aria-checked")).toBe("true");
  expect(screen.getByRole("checkbox", { name: "会话 6" }).getAttribute("aria-checked")).toBe("false");

  const inspector = within(screen.getByRole("region", { name: "内容预览" }));
  expect(inspector.getByText("2 条消息")).toBeTruthy();
  expect(inspector.getByText(/已自动保留最近 2 条核心消息/)).toBeTruthy();
  expect(inspector.getByText("问题 1")).toBeTruthy();
  expect(inspector.getByText("回答 1")).toBeTruthy();
  expect(inspector.getByRole("combobox", { name: "会话归属" }).textContent).toContain("关联项目：my-repo");

  // 取消 2~5，只导入第 1 条
  for (let i = 2; i <= 5; i++) {
    await user.click(screen.getByRole("checkbox", { name: `会话 ${i}` }));
  }
  await confirmImport(user);

  await waitFor(() => expect(importChatConversation).toHaveBeenCalledTimes(1));
  expect(importChatConversation).toHaveBeenCalledWith(expect.objectContaining({
    workspaceId: "ws",
    title: "会话 1",
    source: "codex",
    externalSessionId: "sess-1",
    projectId: "proj-repo",
  }));

  await openCategory(user, "历史会话");
  await user.click(screen.getByRole("combobox", { name: "显示项目" }));
  await user.click(screen.getByRole("option", { name: "已导入" }));
  const openLink = await screen.findByRole("link", { name: "在 SkyBot 中打开" });
  expect(openLink.getAttribute("href")).toBe("/w/ws/chat?conversation=chat-import-xyz");
});

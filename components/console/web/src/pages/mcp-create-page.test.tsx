// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MCPCreatePage } from "./mcp-create-page";
import { createMarketplaceAssetDraft } from "../lib/http-api";
import { beginMCPOAuth, MCPAssetError, previewMCPTools, publishMCPAsset } from "../lib/mcp-assets-api";
import { listArtifactEnvironmentValues, saveArtifactEnvironmentValue } from "../lib/environment-config-api";
import { initialLocalMCP, prepareMCPDefinition } from "./mcp-create-definition";
import { completeMCPCreation, type MCPCreationProgress, type MCPCreationSubmission } from "./mcp-create-progress";
import { HTTPClientError } from "../lib/http-error";
import type { MarketplaceAsset } from "../lib/types";
vi.mock("../lib/http-api", () => ({ createMarketplaceAssetDraft: vi.fn() }));
vi.mock("../lib/mcp-assets-api", async original => ({ ...(await original<typeof import("../lib/mcp-assets-api")>()), previewMCPTools: vi.fn(), publishMCPAsset: vi.fn(), beginMCPOAuth: vi.fn() }));
vi.mock("../lib/environment-config-api", () => ({ listArtifactEnvironmentValues: vi.fn(), saveArtifactEnvironmentValue: vi.fn() }));
const asset: MarketplaceAsset = { id: "asset-new", name: "tools", displayName: "Tools", kind: "mcp", scope: "workspace", status: "active", authorUserId: "alice", maintainerUserIds: [], releases: [], tagRevision: 0, revision: 1, createdAt: "now", updatedAt: "now" };
const tools = [{ name: "list_customers", description: "customers", inputSchema: { type: "object" }, execution: { type: "http", method: "GET", path: "/customers", baseURL: "https://api.example.test" } }, { name: "get_order", inputSchema: { type: "object" } }];
beforeEach(() => { vi.mocked(createMarketplaceAssetDraft).mockResolvedValue(asset); vi.mocked(publishMCPAsset).mockResolvedValue({ ...asset, revision: 2 }); vi.mocked(previewMCPTools).mockResolvedValue({ tools }); vi.mocked(listArtifactEnvironmentValues).mockResolvedValue([]); vi.mocked(saveArtifactEnvironmentValue).mockResolvedValue({ key: "KEY", configured: true, revision: 1 }); });
afterEach(() => { cleanup(); vi.resetAllMocks(); });
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
function setup() { render(<QueryClientProvider client={createQueryClient({ notify })}><MemoryRouter initialEntries={["/w/workspace/marketplace/mcps/new"]}><Routes><Route path="/w/:workspaceId/marketplace/mcps/new" element={<MCPCreatePage />} /><Route path="/w/:workspaceId/marketplace/mcps/:assetId" element={<p>created-detail</p>} /></Routes></MemoryRouter></QueryClientProvider>); return userEvent.setup(); }
const field = (name: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(name, { selector: "input" }), { target: { value } });
async function choose(user: ReturnType<typeof userEvent.setup>, option: string) { await user.click(screen.getByRole("combobox", { name: "认证方式" })); await user.click(screen.getByRole("option", { name: option })); }
async function remote(user: ReturnType<typeof userEvent.setup>) { await user.click(screen.getByRole("tab", { name: "远程 MCP" })); field("服务地址", "https://mcp.example.test/mcp"); }

async function openAPI(user: ReturnType<typeof userEvent.setup>, mode: "upload" | "url" = "upload") {
  field("MCP 名称", "weather");
  await user.click(screen.getByRole("tab", { name: "OpenAPI 转换" }));
  field("API 基础地址", "https://api.example.test");
  if (mode === "url") {
    await user.click(screen.getByRole("tab", { name: "从地址读取" }));
    field("OpenAPI 文档地址", "https://api.example.test/spec.yaml");
  } else {
    await user.upload(screen.getByLabelText("上传 OpenAPI 文件", { selector: "input" }), new File(["openapi: 3.1.0\npaths: {}"], "weather.yaml"));
    await screen.findByLabelText("已上传的 OpenAPI 文档");
  }
}

it.each(["upload", "url"] as const)("OpenAPI %s 无需先解析，保存自动解析并冻结文档、默认启用全部工具", async mode => {
  const user = setup(); await openAPI(user, mode);
  vi.mocked(previewMCPTools).mockResolvedValueOnce({ tools, source: { type: "openapi", url: "https://api.example.test", document: "openapi: 3.1.0\npaths: {}" } });
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false);
  await user.click(screen.getByRole("button", { name: "保存" })); await screen.findByText("created-detail");
  expect(previewMCPTools).toHaveBeenCalledTimes(1); expect(createMarketplaceAssetDraft).toHaveBeenCalledTimes(1);
  const content = vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content as import("../lib/mcp-assets-api").MCPAssetContent;
  expect(Object.values(content.mcpServers)[0]).toMatchObject({ document: "openapi: 3.1.0\npaths: {}", allowedTools: tools.map(tool => tool.name) });
  expect(JSON.stringify(content)).not.toContain("spec.yaml");
  expect(notify.success).toHaveBeenCalledTimes(1); expect(notify.error).not.toHaveBeenCalled();
});
it("OpenAPI 自动解析失败保留草稿，可直接保存重试；解析期间锁定表单并防重复提交", async () => {
  const user = setup(); await openAPI(user);
  let reject!: (error: Error) => void;
  vi.mocked(previewMCPTools).mockReturnValueOnce(new Promise((_resolve, fail) => { reject = fail; }));
  const save = screen.getByRole("button", { name: "保存" }); const form = save.closest("form")!;
  fireEvent.submit(form); fireEvent.submit(form);
  const pending = await screen.findByRole("button", { name: "正在保存…" });
  expect(pending.getAttribute("aria-busy")).toBe("true"); expect((pending as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByLabelText("API 基础地址") as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "解析文档" }) as HTMLButtonElement).disabled).toBe(true);
  expect(previewMCPTools).toHaveBeenCalledTimes(1); expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  await act(async () => reject(new Error("parse unavailable"))); await screen.findByRole("alert");
  expect((screen.getByLabelText("API 基础地址") as HTMLInputElement).value).toBe("https://api.example.test");
  expect(screen.getByLabelText("已上传的 OpenAPI 文档").textContent).toContain("openapi: 3.1.0");
  expect(notify.success).not.toHaveBeenCalled(); expect(notify.error).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存" })); await screen.findByText("created-detail");
  expect(previewMCPTools).toHaveBeenCalledTimes(2); expect(createMarketplaceAssetDraft).toHaveBeenCalledTimes(1);
});
it("OpenAPI 解析无工具时明确提示且不创建服务", async () => {
  const user = setup(); await openAPI(user); vi.mocked(previewMCPTools).mockResolvedValueOnce({ tools: [] });
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect((await screen.findByRole("alert")).textContent).toContain("文档中未发现可用工具");
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled(); expect(notify.success).not.toHaveBeenCalled();
});
it("OpenAPI 手动选择工具后保存复用解析结果，取消全选时不保存", async () => {
  const user = setup(); await openAPI(user);
  await user.click(screen.getByRole("button", { name: "解析文档" })); await screen.findByRole("checkbox", { name: "启用 get_order" });
  await user.click(screen.getByRole("checkbox", { name: "选择全部工具" }));
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(screen.getByRole("checkbox", { name: "启用 get_order" }));
  await user.click(screen.getByRole("button", { name: "保存" })); await screen.findByText("created-detail");
  expect(previewMCPTools).toHaveBeenCalledTimes(1);
  const content = vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content as import("../lib/mcp-assets-api").MCPAssetContent;
  expect(Object.values(content.mcpServers)[0].allowedTools).toEqual(["get_order"]);
});
it("OpenAPI 自动解析未完成离开页面后，不创建服务", async () => {
  const user = setup(); await openAPI(user);
  let resolve!: (value: { tools: typeof tools }) => void;
  vi.mocked(previewMCPTools).mockReturnValueOnce(new Promise(done => { resolve = done; }));
  await user.click(screen.getByRole("button", { name: "保存" })); cleanup();
  await act(async () => resolve({ tools })); expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it("本地默认先名称命令参数，直接保存workspace且不预览工具、不请求个人参数", async () => {
  const user = setup(); field("MCP 名称", "local-docs");
  expect(screen.getByRole("tab", { name: "本地 MCP" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.queryByRole("button", { name: "连接并发现工具" })).toBeNull();
  expect((screen.getByRole("textbox", { name: "启动参数（每行一个）" }) as HTMLTextAreaElement).value).toBe("");
  await user.type(screen.getByRole("textbox", { name: "启动参数（每行一个）" }), "-y\npackage@1.0.0\n/workspace/docs\nextra");
  expect((screen.getByRole("textbox", { name: "启动参数（每行一个）" }) as HTMLTextAreaElement).value).toContain("\nextra");
  await user.click(screen.getByRole("button", { name: "保存" })); await screen.findByText("created-detail");
  const input = vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0]; expect(input.scope).toBe("workspace"); expect(input.name).toBe("local-docs"); expect(input.displayName).toBe("local-docs");
  expect(Object.values((input.content as { mcpServers: Record<string, unknown> }).mcpServers)[0]).toMatchObject({ type: "local_mcp", command: "npx", args: ["-y", "package@1.0.0", "/workspace/docs", "extra"], env: {} });
  expect(publishMCPAsset).not.toHaveBeenCalled(); expect(input.workspaceId).toBe("workspace"); expect(previewMCPTools).not.toHaveBeenCalled(); expect(listArtifactEnvironmentValues).not.toHaveBeenCalled();
});
it("远程真实预览、工具执行映射与选择范围，源变更使预览失效", async () => {
  const user = setup(); field("MCP 名称", "remote-tools"); await remote(user);
  await user.click(screen.getByRole("button", { name: "连接并发现工具" })); await screen.findByRole("checkbox", { name: "启用 get_order" });
  expect(previewMCPTools).toHaveBeenCalledWith(expect.anything(), { workspaceId: "workspace", source: expect.objectContaining({ type: "remote_mcp", url: "https://mcp.example.test/mcp" }) }, expect.any(String));
  await user.click(screen.getByRole("button", { name: "查看 list_customers 定义" })); await user.click(screen.getByRole("tab", { name: "执行映射" })); expect(screen.getByRole("dialog").textContent).toContain("/customers"); await user.click(screen.getByRole("button", { name: "返回表单" }));
  field("服务地址", "https://mcp.example.test/new"); expect(screen.queryByRole("checkbox", { name: "启用 get_order" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "连接并发现工具" })); await screen.findByRole("checkbox", { name: "启用 get_order" });
  await user.click(screen.getByRole("checkbox", { name: "启用 get_order" })); await user.click(screen.getByRole("button", { name: "保存" })); await screen.findByText("created-detail");
  expect(Object.values((vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content as {mcpServers:Record<string,unknown>}).mcpServers)[0]).toMatchObject({ allowedTools: ["list_customers"] });
});
it("Header指定value保存为公共固定定义，不隐式写入个人参数", async () => {
  const user = setup(); field("MCP 名称", "fixed-tools"); await remote(user); await choose(user, "请求头参数");
  await user.click(screen.getByRole("button", { name: "添加Headers（请求头）" }));
  field("Headers（请求头） 1 Key", "Authorization"); field("Headers（请求头） 1 Value", "Bearer demo-fixed-token");
  await user.click(screen.getByRole("button", { name: "连接并发现工具" })); await screen.findByRole("checkbox", { name: "启用 get_order" });
  await user.click(screen.getByRole("button", { name: "保存" })); await screen.findByText("created-detail");
  const source = Object.values((vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content as import("../lib/mcp-assets-api").MCPAssetContent).mcpServers)[0];
  expect(source.headers).toBeUndefined();
  expect(source.parameterBindings?.headers).toEqual({ Authorization: { kind: "literal", value: "Bearer demo-fixed-token" } });
  expect(saveArtifactEnvironmentValue).not.toHaveBeenCalled(); expect(listArtifactEnvironmentValues).not.toHaveBeenCalled();
});
it("OAuth客户端配置保留在定义，个人授权失败仍可恢复且不写个人参数", async () => {
  const user = setup(); field("MCP 名称", "oauth-tools"); await remote(user); await choose(user, "个人 OAuth 授权"); field(/OAuth Client ID/, "client"); field(/OAuth Client Secret/, "secret-value");
  expect(screen.queryByRole("button", { name: "连接并发现工具" })).toBeNull();
  vi.mocked(beginMCPOAuth).mockRejectedValue(new Error("authorization unavailable")); await user.click(screen.getByRole("button", { name: "保存并授权" })); await screen.findByRole("alert");
  expect(previewMCPTools).not.toHaveBeenCalled();
  expect(JSON.stringify(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content)).toContain("secret-value");
  expect((screen.getByLabelText(/OAuth Client Secret/) as HTMLInputElement).value).toBe("secret-value");
  expect(saveArtifactEnvironmentValue).not.toHaveBeenCalled();
  expect(beginMCPOAuth).toHaveBeenCalledWith(expect.anything(), expect.objectContaining({ returnTo: `/w/workspace/connectors/mcp/${asset.id}` }), expect.any(String));
});
it("来源/认证切换清raw但保留Header Key，过期预览不会回填", async () => {
  const user = setup(); await remote(user); await choose(user,"请求头参数"); await user.click(screen.getByRole("button",{name:"添加Headers（请求头）"})); field("Headers（请求头） 1 Key","Tenant"); field("Headers（请求头） 1 Value","secret");
  await choose(user,"无需认证"); await choose(user,"请求头参数"); expect((screen.getByLabelText("Headers（请求头） 1 Key") as HTMLInputElement).value).toBe("Tenant"); expect((screen.getByLabelText("Headers（请求头） 1 Value") as HTMLInputElement).value).toBe("");
  field("Headers（请求头） 1 Value","value"); let resolve: (value: { tools: typeof tools })=>void = ()=>{}; vi.mocked(previewMCPTools).mockReturnValueOnce(new Promise(done=>{resolve=done;})); await user.click(screen.getByRole("button",{name:"连接并发现工具"})); await user.click(screen.getByRole("tab",{name:"本地 MCP"})); await act(async()=>resolve({tools})); expect(screen.queryByRole("checkbox",{name:"启用 get_order"})).toBeNull();
});
it("OpenAPI显式基础地址，URL从Gateway冻结源保存，不在浏览器造工具", async () => {
  const user=setup(); field("MCP 名称","api-tools"); await user.click(screen.getByRole("tab",{name:"OpenAPI 转换"})); expect(screen.queryByRole("textbox",{name:"OpenAPI 文档内容"})).toBeNull(); await user.click(screen.getByRole("tab",{name:"从地址读取"})); field("OpenAPI 文档地址","https://api.example.test/spec.yaml"); await user.click(screen.getByRole("button",{name:"解析文档"})); expect(await screen.findByRole("alert")).toBeTruthy(); expect(previewMCPTools).not.toHaveBeenCalled();
  field("API 基础地址","https://api.example.test"); await choose(user,"请求头参数"); await user.click(screen.getByRole("button",{name:"添加Headers（请求头）"})); field("Headers（请求头） 1 Key","X-Tenant"); field("Headers（请求头） 1 Value","personal-tenant"); vi.mocked(previewMCPTools).mockResolvedValueOnce({ tools, source:{type:"openapi",url:"https://api.example.test",document:"openapi: 3.1.0\npaths: {}"} }); await user.click(screen.getByRole("button",{name:"解析文档"})); await screen.findByRole("checkbox",{name:"启用 get_order"}); await user.click(screen.getByRole("button",{name:"保存"})); await screen.findByText("created-detail"); expect(JSON.stringify(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content)).toContain("openapi: 3.1.0"); expect(JSON.stringify(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content)).not.toContain("spec.yaml");
  const savedSource=Object.values((vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content as {mcpServers:Record<string,import("../lib/mcp-assets-api").MCPConnection>}).mcpServers)[0]; expect(savedSource.auth?.type).toBe("header"); expect(savedSource.parameterBindings?.headers?.["X-Tenant"]).toEqual({kind:"literal",value:"personal-tenant"}); expect(saveArtifactEnvironmentValue).not.toHaveBeenCalled();
});
it("定义序列化稳定引用且不改变原raw，显式refs和local env原样保留", () => {
  const rows=[{id:"stable-id",name:"Authorization",value:"private"},{id:"existing",name:"Tenant",value:"{{artifact.TENANT}}"}]; const source={type:"remote_mcp" as const,url:"https://example.test",auth:{type:"header" as const}};
  const result=prepareMCPDefinition(source,rows,[],"","tools",["get_order"]); expect(result.personalValues).toEqual({MCP_HEADER_STABLEID:"private"}); expect(result.content.mcpServers.tools.headers).toEqual({Authorization:"{{artifact.MCP_HEADER_STABLEID}}",Tenant:"{{artifact.TENANT}}"}); expect(rows[0].value).toBe("private");
  expect(prepareMCPDefinition(initialLocalMCP(),[],[{id:"e",name:"TOKEN",value:"{{artifact.TOKEN}}"}],"","tools").personalValues).toEqual({});
});
it("阶段重试仅写未完成个人参数且OAuth重试复用已保存记录", async () => {
  const {translate}=await import("../lib/i18n"); const t=translate.bind(null,"zh-CN");
  const submission: MCPCreationSubmission={name:"tools",displayName:"Tools",content:{mcpServers:{tools:{url:"https://example.test"}}},personalValues:{A:"first",B:"second"},requestId:"stable",oauth:true}; const progress:MCPCreationProgress={savedKeys:new Set()}; const clear=vi.fn(); vi.mocked(saveArtifactEnvironmentValue).mockResolvedValueOnce({key:"A",configured:true,revision:1}).mockRejectedValueOnce(new Error("B failed"));
  await expect(completeMCPCreation(t,"workspace",submission,progress,vi.fn(),clear)).rejects.toThrow("B failed"); expect(submission.personalValues).toEqual({B:"second"}); expect(clear).toHaveBeenCalledWith("A");
  vi.mocked(beginMCPOAuth).mockResolvedValue({url:"https://auth.example.test/authorize"}); await expect(completeMCPCreation(t,"workspace",submission,progress,vi.fn(),clear)).resolves.toContain("auth.example.test"); expect(createMarketplaceAssetDraft).toHaveBeenCalledTimes(1); expect(publishMCPAsset).not.toHaveBeenCalled(); expect(vi.mocked(saveArtifactEnvironmentValue).mock.calls.map(call=>call[0].key)).toEqual(["A","B","B"]); expect(submission.personalValues).toEqual({});
});

it("create响应丢失时冻结原输入并复用同一幂等键，确认业务拒绝后才允许修改", async () => {
  const user=setup(); field("MCP 名称","lost-response"); fireEvent.change(screen.getByRole("textbox",{name:"启动参数（每行一个）"}),{target:{value:"package"}});
  vi.mocked(createMarketplaceAssetDraft).mockRejectedValueOnce(new HTTPClientError(0,"http.network","response lost")); await user.click(screen.getByRole("button",{name:"保存"})); await screen.findByRole("alert");
  expect((screen.getByLabelText("MCP 名称") as HTMLInputElement).disabled).toBe(true); expect(screen.getByText("创建结果尚未确认")).toBeTruthy();
  await user.click(screen.getByRole("button",{name:"继续完成保存"})); await screen.findByText("created-detail");
  expect(createMarketplaceAssetDraft).toHaveBeenCalledTimes(2); expect(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0]).toEqual(vi.mocked(createMarketplaceAssetDraft).mock.calls[1][0]);
});
it("明确create校验失败可改字段并换新key，避免缓存失败响应", async () => {
  const user=setup(); field("MCP 名称","rejected"); fireEvent.change(screen.getByRole("textbox",{name:"启动参数（每行一个）"}),{target:{value:"package"}});
  vi.mocked(createMarketplaceAssetDraft).mockRejectedValueOnce(new HTTPClientError(400,"marketplace.asset.invalid","invalid")); await user.click(screen.getByRole("button",{name:"保存"})); await screen.findByRole("alert"); expect((screen.getByLabelText("MCP 名称") as HTMLInputElement).disabled).toBe(false);
  field("MCP 名称","corrected"); await user.click(screen.getByRole("button",{name:"保存"})); await screen.findByText("created-detail"); expect(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].idempotencyKey).not.toBe(vi.mocked(createMarketplaceAssetDraft).mock.calls[1][0].idempotencyKey);
});
it("OAuth重试使用新请求但不重复创建定义", async () => {
  const { translate } = await import("../lib/i18n"); const t = translate.bind(null, "zh-CN");
  const submission: MCPCreationSubmission = { name: "tools", displayName: "Tools", content: { mcpServers: { tools: { url: "https://example.test" } } }, personalValues: {}, requestId: "stable", oauth: true };
  const progress: MCPCreationProgress = { savedKeys: new Set() };
  vi.mocked(beginMCPOAuth).mockRejectedValueOnce(new MCPAssetError("upstream_unavailable", "failed"));
  await expect(completeMCPCreation(t, "ws", submission, progress, vi.fn(), vi.fn())).rejects.toThrow("failed");
  vi.mocked(beginMCPOAuth).mockResolvedValue({ url: "https://auth.example.test/new" });
  await expect(completeMCPCreation(t, "ws", submission, progress, vi.fn(), vi.fn())).resolves.toContain("auth.example.test");
  expect(createMarketplaceAssetDraft).toHaveBeenCalledTimes(1); expect(publishMCPAsset).not.toHaveBeenCalled();
  expect(vi.mocked(beginMCPOAuth).mock.calls[0][2]).not.toBe(vi.mocked(beginMCPOAuth).mock.calls[1][2]);
});
it.each(["request.idempotency_in_progress", "request.idempotency_unavailable", "request.idempotency_conflict"])("%s保留创建key与冻结payload", async code => {
  const { translate } = await import("../lib/i18n"); const t = translate.bind(null, "zh-CN");
  const submission: MCPCreationSubmission = { name: "tools", displayName: "Tools", content: { mcpServers: { tools: { url: "https://example.test" } } }, personalValues: {}, requestId: "same-key", oauth: false };
  const progress: MCPCreationProgress = { savedKeys: new Set() };
  vi.mocked(createMarketplaceAssetDraft).mockRejectedValueOnce(new HTTPClientError(code.endsWith("unavailable") ? 503 : 409, code, "operation outcome unknown"));
  await expect(completeMCPCreation(t, "ws", submission, progress, vi.fn(), vi.fn())).rejects.toThrow();
  await expect(completeMCPCreation(t, "ws", submission, progress, vi.fn(), vi.fn())).resolves.toContain("asset-new");
  expect(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0]).toEqual(vi.mocked(createMarketplaceAssetDraft).mock.calls[1][0]);
});
it.each(["OpenAPI 转换", "远程 MCP"])("%s 的Query固定值贯通预览与定义保存", async kind => {
  const user = setup(); field("MCP 名称", "weather");
  await user.click(screen.getByRole("tab", { name: kind }));
  field(kind === "远程 MCP" ? "服务地址" : "API 基础地址", "https://api.example.test");
  if (kind === "OpenAPI 转换") {
    await user.upload(screen.getByLabelText("上传 OpenAPI 文件", { selector: "input" }), new File(["openapi: 3.1.0\npaths: {}"], "weather.yaml"));
    await screen.findByLabelText("已上传的 OpenAPI 文档");
  }
  await choose(user, "URL Query 参数"); await user.click(screen.getByRole("button", { name: "添加Query（URL 参数）" }));
  field("Query（URL 参数） 1 Key", "access_key"); field("Query（URL 参数） 1 Value", "fixed+value&=中文");
  const discover = screen.getByRole("button", { name: kind === "远程 MCP" ? "连接并发现工具" : "解析文档" });
  await user.click(discover); await screen.findByRole("checkbox", { name: "启用 get_order" });
  expect(previewMCPTools).toHaveBeenLastCalledWith(expect.anything(), expect.objectContaining({ source: expect.objectContaining({ auth: { type: "query" }, parameterBindings: { query: { access_key: { kind: "literal", value: "fixed+value&=中文" } } } }) }), expect.any(String));
  field("Query（URL 参数） 1 Value", "changed-fixed-value");
  expect(screen.queryByRole("checkbox", { name: "启用 get_order" })).toBeNull();
  if (kind === "远程 MCP") { await user.click(discover); await screen.findByRole("checkbox", { name: "启用 get_order" }); }
  await user.click(screen.getByRole("button", { name: /^保存$/ })); await screen.findByText("created-detail");
  const content = vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content as import("../lib/mcp-assets-api").MCPAssetContent;
  const source = Object.values(content.mcpServers)[0];
  expect(source.parameterBindings?.query?.access_key).toEqual({ kind: "literal", value: "changed-fixed-value" });
  expect(source.query).toBeUndefined(); expect(source.headers).toBeUndefined(); expect(source.auth).toEqual({ type: "query" });
  expect(saveArtifactEnvironmentValue).not.toHaveBeenCalled();
});

it("环境引用自动命名空间，只保存定义且不把未解析引用发给上游", async () => {
  const user = setup(); field("MCP 名称", "weather-mcp"); await remote(user); await choose(user, "URL Query 参数");
  await user.click(screen.getByRole("button", { name: "添加Query（URL 参数）" })); field("Query（URL 参数） 1 Key", "api_key");
  expect((screen.getByLabelText("Query（URL 参数） 1 Value") as HTMLInputElement).placeholder).toBe("所有人共用这一个值，请勿填个人专属 Key");
  await user.click(screen.getByRole("combobox", { name: "Query（URL 参数） 1 取值方式" }));
  await user.click(screen.getByRole("option", { name: "按环境各自配置" }));
  expect(screen.getByText("env.WEATHER_MCP_")).toBeTruthy();
  expect((screen.getByLabelText("Query（URL 参数） 1 变量名") as HTMLInputElement).placeholder).toBe("如 API_KEY（实际值在各环境中填写）");
  field("Query（URL 参数） 1 变量名", "api_key");
  expect((screen.getByLabelText("Query（URL 参数） 1 变量名") as HTMLInputElement).value).toBe("API_KEY");
  expect(screen.queryByRole("button", { name: "连接并发现工具" })).toBeNull();
  expect(screen.queryByRole("checkbox")).toBeNull();
  await user.click(screen.getByRole("button", { name: "保存" })); await screen.findByText("created-detail");
  const content = vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content as import("../lib/mcp-assets-api").MCPAssetContent;
  expect(content.mcpServers["weather-mcp"].parameterBindings?.query).toEqual({ api_key: { kind: "envRef", key: "WEATHER_MCP_API_KEY" } });
  expect(previewMCPTools).not.toHaveBeenCalled(); expect(saveArtifactEnvironmentValue).not.toHaveBeenCalled();
});

it("切换 Query 认证或来源时清空凭据，保留参数名", async () => {
  const user = setup(); await remote(user); await choose(user, "URL Query 参数");
  await user.click(screen.getByRole("button", { name: "添加Query（URL 参数）" }));
  field("Query（URL 参数） 1 Key", "access_key"); field("Query（URL 参数） 1 Value", "secret");
  await choose(user, "请求头参数"); await choose(user, "URL Query 参数");
  expect((screen.getByLabelText("Query（URL 参数） 1 Key") as HTMLInputElement).value).toBe("access_key");
  expect((screen.getByLabelText("Query（URL 参数） 1 Value") as HTMLInputElement).value).toBe("");
  field("Query（URL 参数） 1 Value", "secret-again"); await user.click(screen.getByRole("tab", { name: "OpenAPI 转换" }));
  expect((screen.getByLabelText("Query（URL 参数） 1 Value") as HTMLInputElement).value).toBe("");
});
it("创建可直接选择公开，不产生发布请求", async () => {
  const user = setup(); field("MCP 名称", "public-tools");
  await user.click(screen.getByRole("combobox", { name: "可见范围" })); await user.click(screen.getByRole("option", { name: "公开" }));
  fireEvent.change(screen.getByRole("textbox", { name: "启动参数（每行一个）" }), { target: { value: "package" } });
  await user.click(screen.getByRole("button", { name: "保存" })); await screen.findByText("created-detail");
  expect(createMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ scope: "public", workspaceId: "workspace" }));
  expect(publishMCPAsset).not.toHaveBeenCalled();
});


it("先填写变量后缀再改MCP名称时，只同步本来源namespace且保留用户后缀", async () => {
  const user = setup(); field("MCP 名称", "weather"); await remote(user); await choose(user, "URL Query 参数");
  await user.click(screen.getByRole("button", { name: "添加Query（URL 参数）" })); field("Query（URL 参数） 1 Key", "token");
  await user.click(screen.getByRole("combobox", { name: "Query（URL 参数） 1 取值方式" }));
  await user.click(screen.getByRole("option", { name: "按环境各自配置" })); field("Query（URL 参数） 1 变量名", "token");
  field("MCP 名称", "weather-v2");
  expect(screen.getByText("env.WEATHER_V2_")).toBeTruthy();
  expect((screen.getByLabelText("Query（URL 参数） 1 变量名") as HTMLInputElement).value).toBe("TOKEN");
  await user.click(screen.getByRole("button", { name: "保存" })); await screen.findByText("created-detail");
  const content = vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content as import("../lib/mcp-assets-api").MCPAssetContent;
  expect(content.mcpServers["weather-v2"].parameterBindings?.query?.token).toEqual({ kind: "envRef", key: "WEATHER_V2_TOKEN" });
});

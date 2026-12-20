import { afterEach, expect, it, vi } from "vitest";
import { translate } from "./i18n";
import { formatConsoleError } from "./i18n-errors";
import { discoverMCPTools, MCPAssetError, mcpAssetErrorMessage, mcpAssetVariables, publishMCPAsset, readMCPAssetContent } from "./mcp-assets-api";
const zh = translate.bind(null, "zh-CN");
it("协议拒绝同时保留 HTTP 状态和原始协议错误码", () => {
  for (const language of ["zh-CN", "en"] as const) {
    const message = mcpAssetErrorMessage(translate.bind(null, language), "marketplace.mcp.upstream_protocol_error", { upstreamStatus: 403, rpcCode: -32042 });
    expect(message).toContain("HTTP 403");
    expect(message).toContain("-32042");
  }
});
it("协议错误码按协议标识展示，不做数字分组", () => {
  for (const language of ["zh-CN", "en"] as const) {
    const message = mcpAssetErrorMessage(translate.bind(null, language), "marketplace.mcp.upstream_protocol_error", { rpcCode: -32601 });
    expect(message).toContain("-32601");
    expect(message).not.toContain("-32,601");
  }
});
const content = { mcpServers: { docs: { url: "https://docs.example.test/mcp", headers: { Authorization: "Bearer {{artifact.API_KEY}}", "X-Tenant": "{{artifact.TENANT}} {{artifact.API_KEY}}" } } } };
afterEach(() => vi.unstubAllGlobals());
it("发布、发现携带隔离的输入和幂等键，返回业务结果而不改变定义", async () => {
  const result = { id: "mcp-docs", revision: 7 };
  const fetchSpy = vi.fn(async (_url: string, _request: RequestInit) => new Response(JSON.stringify({ code: "ok", data: result })));
  vi.stubGlobal("fetch", fetchSpy);
  const publish = { assetId: "mcp-docs", scope: "workspace" as const, version: "1.0.0", notes: "Initial release", expectedRevision: 7 };
  await expect(publishMCPAsset(zh, publish, "publish-command")).resolves.toEqual(result);
  const discover = { assetId: "mcp-docs", version: "1.0.0", workspaceId: "ws", environmentId: "default" };
  await expect(discoverMCPTools(zh, discover, "discover-command")).resolves.toEqual(result);
  expect(fetchSpy.mock.calls.map(([url]) => url)).toEqual(["/api/v1/marketplace/asset-publish", "/api/v1/marketplace/mcp-discover"]);
  const requests = (fetchSpy.mock.calls as unknown as [string, RequestInit][]).map(([, request]) => request);
  expect(requests.map(request => (request.headers as Record<string, string>)["Idempotency-Key"])).toEqual(["publish-command", "discover-command"]);
  expect(requests.map(request => JSON.parse(String(request.body)))).toEqual([publish, discover]);
  expect(requests.every(request => request.method === "POST")).toBe(true);
});
it("HTTP拒绝和错误envelope保留稳定code、不展示供应商诊断，解析失败可重新请求", async () => {
  const fetchSpy = vi.fn().mockResolvedValueOnce(new Response(JSON.stringify({ code: "marketplace.mcp.missing_parameters", info: "provider-secret", data: null }), { status: 422 })).mockResolvedValueOnce(new Response("not JSON", { status: 502 })).mockResolvedValueOnce(new Response(JSON.stringify({ code: "marketplace.mcp.discovery_failed", data: null }))).mockResolvedValueOnce(new Response(JSON.stringify({ code: "ok", data: { tools: [], version: "1.0.0" } })));
  vi.stubGlobal("fetch", fetchSpy);
  const input = { assetId: "mcp-docs", version: "1.0.0", workspaceId: "ws", environmentId: "default" };
  await expect(discoverMCPTools(zh, input, "command")).rejects.toMatchObject({ code: "marketplace.mcp.missing_parameters", message: mcpAssetErrorMessage(zh, "marketplace.mcp.missing_parameters") });
  await expect(discoverMCPTools(zh, input, "command")).rejects.toMatchObject({ code: "http.502", message: "请求返回 HTTP 502，请检查服务状态后重试。" });
  await expect(discoverMCPTools(zh, input, "command")).rejects.toBeInstanceOf(MCPAssetError);
  await expect(discoverMCPTools(zh, input, "command")).resolves.toEqual({ tools: [], version: "1.0.0" });
});
it.each([
  ["marketplace.mcp.variable_key_conflict", "mcp.binding.variableKeyConflict"],
  ["marketplace.mcp.missing_parameters", "mcp.mcpAssetsApi.configureThisVersionSPersonalParametersInConnectionsAnd"],
  ["marketplace.mcp.endpoint_rejected", "mcp.mcpAssetsApi.endpointRejected"],
  ["marketplace.mcp.discovery_failed", "mcp.mcpAssetsApi.discoveryFailed"],
  ["asset.forbidden", "mcp.mcpAssetsApi.youDoNotHavePermissionToMaintainThisMcp"],
  ["asset.name_exists", "mcp.mcpAssetsApi.thisMcpNameAlreadyExistsUseADifferentName"],
  ["asset.revision_conflict", "mcp.mcpAssetsApi.theMcpVersionOrDraftChangedRefreshAndTry"],
  ["asset.invalid", "mcp.mcpAssetsApi.invalidDefinition"],
  ["asset.unknown_failure", "mcp.mcpAssetsApi.mcpOperationFailedTryAgain"],
] as const)("稳定错误 %s 在两种语言中保留恢复动作", (code, key) => {
  expect(mcpAssetErrorMessage(zh, code)).toBe(translate("zh-CN", key));
  expect(mcpAssetErrorMessage(translate.bind(null, "en"), code)).toBe(translate("en", key));
});
it("声明只接受单个HTTP服务和字符串Headers，变量去重且保留原始定义", () => {
  expect(readMCPAssetContent(content)).toBe(content);
  expect(mcpAssetVariables(content)).toEqual(["API_KEY", "TENANT"]);
  expect(mcpAssetVariables({ mcpServers: { docs: { url: "https://docs.example.test/mcp" } } })).toEqual([]);
  for (const invalid of [null, {}, { mcpServers: {} }, { mcpServers: [] }, { description: 7, mcpServers: content.mcpServers }, { mcpServers: { a: {}, b: {} } }, { mcpServers: { a: { url: 7 } } }, { mcpServers: { a: { url: "https://example.test", headers: [] } } }, { mcpServers: { a: { url: "https://example.test", headers: { Authorization: 7 } } } }]) expect(readMCPAssetContent(invalid)).toBeUndefined();
});
it("Query 认证定义可读且提取个人参数，拒绝无效 query 类型", async () => {
  const content: import("./mcp-assets-api").MCPAssetContent = { mcpServers: { weather: { type: "openapi", url: "https://weather.example.test", auth: { type: "query" }, query: { access_key: "{{artifact.WEATHER_KEY}}" } } } };
  expect(readMCPAssetContent(content)).toBe(content);
  expect(mcpAssetVariables(content)).toEqual(["WEATHER_KEY"]);
  const { mcpPersonalParameterLabels } = await import("../pages/mcp-personal-parameter-labels");
  expect(mcpPersonalParameterLabels(content)).toEqual({ WEATHER_KEY: "access_key" });
  for (const query of [null, [], "key", { access_key: 7 }]) expect(readMCPAssetContent({ mcpServers: { weather: { ...content.mcpServers.weather, query } } })).toBeUndefined();
});
it("拒绝已移除的 builtin_mcp 类型定义", () => {
  const removed = { description: "Platform tools", mcpServers: { platform: { type: "builtin_mcp", url: "", auth: { type: "none" }, allowedTools: ["search", "get"] } } };
  expect(readMCPAssetContent(removed)).toBeUndefined();
});
it("官方 Lark MCP 的 enterprise_connector 认证定义可读，拒绝非法 source 或 oauth 组合", () => {
  const lark = {
    description: "通过平台内置 Lark/Feishu MCP 按需访问当前工作区已授权的企业 Lark/Feishu 个人连接、云文档、表格、多维表格、日历、任务与消息工具。",
    mcpServers: {
      lark: {
        type: "remote_mcp",
        url: "https://open.larksuite.com/mcp",
        transport: "streamable-http",
        auth: { type: "enterprise_connector" },
      },
    },
  };
  expect(readMCPAssetContent(lark)).toBe(lark);
  for (const invalid of [
    { ...lark, mcpServers: { lark: { ...lark.mcpServers.lark, type: "openapi" } } },
    { ...lark, mcpServers: { lark: { ...lark.mcpServers.lark, type: "local_mcp" } } },
    { ...lark, mcpServers: { lark: { ...lark.mcpServers.lark, auth: { type: "enterprise_connector", oauth: {} } } } },
  ]) {
    expect(readMCPAssetContent(invalid)).toBeUndefined();
  }
});
it("平台拒绝的地址提示改用 HTTPS 公网地址", () => {
  expect(mcpAssetErrorMessage(zh, "marketplace.mcp.endpoint_rejected")).toContain("HTTPS 公网地址");
  expect(mcpAssetErrorMessage(zh, "http.invalid_request")).toContain("HTTPS 公网地址");
});
it("错误详情仅接受受限白名单并本地化，不透出 info 或未知字段", async () => {
  const fetchSpy = vi.fn(async () => new Response(JSON.stringify({ code: "marketplace.mcp.upstream_http_error", info: "secret-url and token", data: { upstreamStatus: 401, rpcCode: 7, missingKeys: ["API_KEY"], raw: "must-not-leak" } }), { status: 502 }));
  vi.stubGlobal("fetch", fetchSpy);
  const result = await discoverMCPTools(zh, { assetId: "a", version: "1", workspaceId: "w", environmentId: "default" }, "id").catch(value => value);
  expect(result).toBeInstanceOf(MCPAssetError);
  const error = result as MCPAssetError;
  expect(error).toMatchObject({ details: { upstreamStatus: 401, rpcCode: 7, missingKeys: ["API_KEY"] }, message: "上游服务拒绝了凭据（HTTP 401）。请检查连接凭据。" });
  expect(error.details).not.toHaveProperty("raw");
  expect(error.message).not.toContain("secret-url");
  expect(error.message).not.toContain("must-not-leak");
  expect(mcpAssetErrorMessage(zh, "marketplace.mcp.upstream_protocol_error", { rpcCode: 7 })).toContain("7");
  expect(mcpAssetErrorMessage(zh, "marketplace.mcp.upstream_protocol_error", { rpcCode: 1.5 })).toBe(mcpAssetErrorMessage(zh, "marketplace.mcp.upstream_protocol_error"));
  expect(mcpAssetErrorMessage(zh, "marketplace.mcp.missing_parameters", { missingKeys: ["API_KEY"] })).toContain("API_KEY");
  expect(mcpAssetErrorMessage(zh, "environment_config.missing_keys", { missingKeys: ["API_KEY"] })).toContain("API_KEY");
  expect(mcpAssetErrorMessage(zh, "marketplace.mcp.missing_parameters", { missingKeys: ["bad key"] })).not.toContain("bad key");
  expect(mcpAssetErrorMessage(zh, "marketplace.mcp.upstream_http_error", { upstreamStatus: 999 })).toBe(mcpAssetErrorMessage(zh, "marketplace.mcp.upstream_http_error"));
});
it.each([
  ["marketplace.mcp.upstream_http_error", { upstreamStatus: 403 }, "上游服务拒绝了访问权限（HTTP 403）。请检查账号权限。", "The upstream service denied access (HTTP 403). Check the account permissions."],
  ["marketplace.mcp.upstream_timeout", undefined, "连接上游服务超时。请检查服务响应时间后重试。", "The upstream service timed out. Check its response time and try again."],
  ["marketplace.mcp.upstream_dns_error", undefined, "无法解析上游服务域名。请检查域名配置后重试。", "The upstream service hostname could not be resolved. Check the hostname and try again."],
  ["marketplace.mcp.upstream_tls_error", undefined, "与上游服务建立 TLS 安全连接失败。请检查证书配置。", "A secure TLS connection to the upstream service failed. Check its certificate."],
  ["marketplace.mcp.upstream_connection_failed", undefined, "无法连接上游服务。请检查服务地址与网络连通性。", "Could not connect to the upstream service. Check its address and network connectivity."],
  ["marketplace.mcp.upstream_protocol_error", { rpcCode: -32001 }, "上游服务返回协议错误（代码 -32001）。请检查 MCP 服务协议。", "The upstream service returned a protocol error (code -32001). Check its MCP protocol implementation."],
  ["marketplace.mcp.upstream_invalid_response", undefined, "上游服务响应格式无效。请检查服务响应后重试。", "The upstream service returned an invalid response. Check it and try again."],
  ["marketplace.mcp.upstream_limit_exceeded", undefined, "上游工具声明超出发现限制，请检查工具数量、响应大小或分页。", "The upstream tool declarations exceeded discovery limits. Check the tool count, response size, or pagination."],
] as const)("远端故障 %s 在中英文均使用安全文案", (code, details, zhMessage, enMessage) => {
  expect(mcpAssetErrorMessage(zh, code, details)).toBe(zhMessage);
  expect(mcpAssetErrorMessage(translate.bind(null, "en"), code, details)).toBe(enMessage);
});
it("OpenAPI/OAuth解析提取secret参数，三种个人操作沿用版本与环境边界", async () => {
  const { getMCPConnectionStatus, beginMCPOAuth, revokeMCPOAuth } = await import("./mcp-assets-api");
  const source = { mcpServers: { api: { type: "openapi" as const, url: "", document: "openapi: 3.1.0", auth: { type: "oauth" as const, oauth: { clientId: "{{artifact.CLIENT_ID}}", clientSecret: "{{artifact.CLIENT_SECRET}}" } }, allowedTools: [] } } };
  expect(readMCPAssetContent(source)).toBe(source);
  expect(mcpAssetVariables(source)).toEqual(["CLIENT_ID", "CLIENT_SECRET"]);
  const fetchSpy = vi.fn(async (_url: string) => new Response(JSON.stringify({ code: "ok", data: { connectionId: "conn", authStatus: "authorized" } })));
  vi.stubGlobal("fetch", fetchSpy);
  const input = { assetId: "asset", version: "1", workspaceId: "workspace", environmentId: "dev" };
  await getMCPConnectionStatus(zh, input, "status");
  await beginMCPOAuth(zh, { ...input, returnTo: "/w/workspace/connectors" }, "begin");
  await revokeMCPOAuth(zh, input, "revoke");
  expect(fetchSpy.mock.calls.map(call => call[0])).toEqual(["/api/v1/marketplace/mcp-connection-status", "/api/v1/marketplace/mcp-oauth-begin", "/api/v1/marketplace/mcp-oauth-revoke"]);
});
it.each(["auto", "streamable-http", "sse"] as const)("读取定义保留显式 transport=%s", transport => {
  const definition = { mcpServers: { tools: { url: "https://tools.example.test", transport } } };
  expect(readMCPAssetContent(definition)).toEqual(definition);
});
it("local定义可读取和提取env引用，拒绝字段类型错误", () => {
  const content={mcpServers:{docs:{type:"local_mcp",command:"npx",args:["-y","docs"],env:{TOKEN:"{{artifact.DOCS_TOKEN}}"}}}}; expect(readMCPAssetContent(content)).toBe(content); expect(mcpAssetVariables(content as unknown as import("./mcp-assets-api").MCPAssetContent)).toEqual(["DOCS_TOKEN"]);
  for(const patch of [{command:7},{args:"docs"},{args:[7]},{env:null},{env:[]},{env:{TOKEN:7}}]) expect(readMCPAssetContent({mcpServers:{docs:{...content.mcpServers.docs,...patch}}})).toBeUndefined();
});
it("预览和个人工具目录/范围请求使用真实端点与绑定，保留Gateway执行映射", async () => {
  const {previewMCPTools,getMCPToolCatalog,saveMCPToolPolicy}=await import("./mcp-assets-api"); const tool={name:"read",inputSchema:{type:"object"},execution:{type:"http",method:"GET",path:"/items",baseURL:"https://api.example.test"}};
  const fetchSpy=vi.fn(async(_url:string,_request:RequestInit)=>new Response(JSON.stringify({code:"ok",data:{tools:[tool],connectionId:"conn",authStatus:"authorized",allowedTools:["read"]}}))); vi.stubGlobal("fetch",fetchSpy);
  const binding={assetId:"asset",version:"1.0.0",workspaceId:"workspace",environmentId:"default"}; const preview={workspaceId:"workspace",source:{url:"https://api.example.test"}};
  expect((await previewMCPTools(zh,preview,"preview")).tools[0].execution).toEqual(tool.execution); await getMCPToolCatalog(zh,binding,"catalog"); await saveMCPToolPolicy(zh,{...binding,allowedTools:["read"]},"policy");
  expect(fetchSpy.mock.calls.map(call=>call[0])).toEqual(["/api/v1/marketplace/mcp-preview","/api/v1/marketplace/mcp-tool-catalog","/api/v1/marketplace/mcp-tool-policy-save"]); expect(fetchSpy.mock.calls.map(call=>JSON.parse(String(call[1].body)))).toEqual([preview,binding,{...binding,allowedTools:["read"]}]);
});

it.each([["marketplace.mcp.upstream_unavailable","mcp.mcpAssetsApi.discoveryFailed"],["marketplace.mcp.configuration_unavailable","mcp.gateway.statusFailed"],["marketplace.mcp.local_discovery_unsupported","mcp.onboarding.localHelp"]] as const)("%s安全映射为可恢复提示",(code,key)=>{expect(mcpAssetErrorMessage(zh,code)).toBe(translate("zh-CN",key));expect(mcpAssetErrorMessage(translate.bind(null,"en"),code)).toBe(translate("en",key));});
it("新动态文案使用实际label/name/count而非模板占位符",()=>{expect(translate("zh-CN","mcp.onboarding.addRow",{label:"环境变量"})).toBe("添加环境变量");expect(translate("en","mcp.onboarding.deleteRow",{label:"Header",index:2})).toBe("Delete Header 2");expect(translate("zh-CN","mcp.onboarding.selectTool",{name:"get_order"})).toBe("启用 get_order");expect(translate("zh-CN","mcp.onboarding.toolsSelected",{count:2})).toBe("已选择 2 个工具");});

it("创建与编辑的HTTP错误也精确提示变量后缀冲突，避免误报版本并隐藏诊断", () => {
  const error = { status: 400, code: "marketplace.mcp.variable_key_conflict", message: "diagnostic asset IDs" };
  expect(formatConsoleError("zh-CN", error)).toBe("变量名已被其他 MCP 使用，请修改变量后缀后重试。");
  expect(formatConsoleError("en", error)).toBe(translate("en", "mcp.binding.variableKeyConflict"));
});

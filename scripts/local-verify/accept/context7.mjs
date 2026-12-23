// 由 TestContext7ChromeEndToEnd 供给隔离账号和实际物化的短期 Gateway 凭据；不拦截网络。
import assert from "node:assert/strict";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { pathToFileURL } from "node:url";

const { chromium } = await import(pathToFileURL(process.env.FUSION_PLAYWRIGHT_MODULE).href);
const config = JSON.parse(await readFile(process.argv[2], "utf8"));
const output = process.env.FUSION_CONTEXT7_EVIDENCE_DIR;
assert(output, "FUSION_CONTEXT7_EVIDENCE_DIR is required");
await mkdir(output, { recursive: true });
const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME, headless: true });
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, recordVideo: { dir: `${output}/videos`, size: { width: 1440, height: 1000 } } });
context.setDefaultTimeout(30_000);
context.setDefaultNavigationTimeout(30_000);
await context.addInitScript(() => localStorage.setItem("fusion-language", "zh-CN"));
const page = await context.newPage();
const errors = [], requests = [], checks = [];
page.on("pageerror", error => errors.push(error.message));
page.on("response", async response => {
  if (!response.url().includes("/api/v1/marketplace/")) return;
  const entry = { path: new URL(response.url()).pathname, status: response.status() };
  requests.push(entry);
  if (response.status() >= 400) entry.failure = await response.json().catch(() => null);
  if (entry.path.endsWith("mcp-tool-catalog")) {
    const raw = await response.text().catch(error => error.message);
    try { const envelope = JSON.parse(raw); entry.catalog = { code: envelope.code, keys: Object.keys(envelope.data ?? {}), tools: envelope.data?.tools?.map(tool => tool.name), allowedTools: envelope.data?.allowedTools }; }
    catch { entry.invalidResponse = raw.slice(0, 2000); }
  }
});
const binding = { assetId: config.assetId, workspaceId: config.workspaceId, version: "1.0.0", environmentId: "default" };
const runtime = config.runtime.mcpServers.context7;
assert(!runtime.url.includes("context7.com"), "runtime must use Gateway");
const gateway = await context.newPage();
let rpcID = 0;

async function api(path, body) {
  return page.evaluate(async ({ path, body }) => {
    const response = await fetch(`/api/v1/${path}`, { method: "POST", headers: { "Content-Type": "application/json", "Idempotency-Key": crypto.randomUUID() }, body: JSON.stringify(body) });
    return { status: response.status, body: await response.json() };
  }, { path, body });
}

async function rpc(method, params, headers = runtime.headers) {
  return gateway.evaluate(async ({ url, method, params, headers, id }) => {
    const response = await fetch(url, { method: "POST", headers: { ...headers, "Content-Type": "application/json", Accept: "application/json, text/event-stream", "MCP-Protocol-Version": "2025-03-26" }, body: JSON.stringify({ jsonrpc: "2.0", id, method, params }) });
    const text = await response.text();
    let body;
    try { body = JSON.parse(text); } catch { body = text; }
    return { status: response.status, body };
  }, { url: runtime.url, method, params, headers, id: ++rpcID });
}

function result(response) {
  assert.equal(response.status, 200, JSON.stringify(response));
  assert(!response.body.error, JSON.stringify(response.body));
  assert(!response.body.result?.isError, JSON.stringify(response.body.result));
  return response.body.result;
}

async function openConnection() {
  await page.goto(`${config.baseURL}/w/${config.workspaceId}/connectors?connector=mcp%3A${config.assetId}&version=1.0.0&environment=default`);
  await page.getByRole("dialog", { name: "Context7", exact: true }).waitFor();
  await page.getByRole("checkbox", { name: "启用 query-docs", exact: true }).waitFor();
}

async function saveTools() {
  const saved = page.waitForResponse(response => response.url().includes("mcp-tool-policy-save") && response.request().method() === "POST");
  await page.getByRole("button", { name: "保存工具策略", exact: true }).click();
  assert.equal((await saved).status(), 200);
  await page.getByText("工具策略已保存", { exact: true }).waitFor();
}

try {
  await page.goto(`${config.baseURL}/login?next=${encodeURIComponent(`/w/${config.workspaceId}/marketplace?type=mcp&scope=public`)}`);
  await page.getByLabel("邮箱", { exact: true }).fill(config.email);
  await page.getByLabel("密码", { exact: true }).fill(config.password);
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await page.waitForURL(`**/w/${config.workspaceId}/marketplace**`);
  await page.getByText("Context7", { exact: true }).first().waitFor();
  checks.push("Chrome 真实账号登录并从公共市场发现 Context7");
  await page.getByText("Context7", { exact: true }).first().click();
  await page.getByRole("heading", { name: "Context7", exact: true }).waitFor();
  assert.equal(await page.getByRole("button", { name: "编辑", exact: true }).count(), 0);
  await page.getByRole("button", { name: "发现 Tools", exact: true }).click();
  await page.getByRole("button", { name: "query-docs", exact: true }).waitFor();
  await page.screenshot({ path: `${output}/marketplace.png`, fullPage: true });
  checks.push("市场详情经真实 Gateway 发现官方两个工具，预配置不可编辑");
  await page.getByRole("link", { name: "配置连接", exact: true }).first().click();
  await page.getByRole("dialog", { name: "Context7", exact: true }).waitFor();
  await page.getByRole("checkbox", { name: "启用 query-docs", exact: true }).waitFor();
  assert.equal(await page.locator('input[type="password"]').count(), 0);
  assert.equal(await page.getByRole("button", { name: "前往授权", exact: true }).count(), 0);
  for (const width of [1024, 1440, 1920]) {
    await page.setViewportSize({ width, height: 1000 });
    const geometry = await page.getByRole("dialog", { name: "Context7", exact: true }).evaluate(element => {
      const rect = element.getBoundingClientRect();
      return { left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom, viewport: innerWidth, overflow: document.documentElement.scrollWidth > innerWidth, fontSize: getComputedStyle(element).fontSize };
    });
    assert(!geometry.overflow && geometry.left >= 0 && geometry.right <= width && geometry.top >= 0 && geometry.bottom <= 1000, JSON.stringify(geometry));
    await page.screenshot({ path: `${output}/connection-${width}.png`, fullPage: true });
    checks.push({ width, geometry });
  }
  await gateway.goto(new URL("/healthz", runtime.url).href);
  result(await rpc("initialize", { protocolVersion: "2025-03-26", capabilities: {}, clientInfo: { name: "fusion-context7-chrome", version: "1.0.0" } }));
  const tools = result(await rpc("tools/list", {})).tools;
  assert.deepEqual(tools.map(tool => tool.name).sort(), ["query-docs", "resolve-library-id"]);
  const resolved = result(await rpc("tools/call", { name: "resolve-library-id", arguments: { libraryName: "React", query: "React useEffect cleanup function" } }));
  const resolvedText = JSON.stringify(resolved.content);
  assert.match(resolvedText, /react/i);
  assert.match(resolvedText, /Library ID|Context7-compatible library ID/);
  await writeFile(`${output}/resolve-library.json`, JSON.stringify(resolved, null, 2));
  const docs = result(await rpc("tools/call", { name: "query-docs", arguments: { libraryId: "/websites/react_dev", query: "React useEffect cleanup function example", language: "TypeScript" } }));
  const docsText = JSON.stringify(docs.content);
  assert.match(docsText, /useEffect/);
  assert.match(docsText, /cleanup|return|清理/i);
  assert(!/rate limit|quota exceeded|Invalid API key/i.test(docsText), docsText);
  await writeFile(`${output}/documentation.json`, JSON.stringify(docs, null, 2));
  checks.push("Chrome 使用实际运行时凭据调用两个官方工具，取得 React 文档");
  await page.getByRole("checkbox", { name: "启用 resolve-library-id", exact: true }).click();
  await saveTools();
  await openConnection();
  assert.equal(await page.getByRole("checkbox", { name: "启用 resolve-library-id", exact: true }).getAttribute("aria-checked"), "false");
  assert.deepEqual(result(await rpc("tools/list", {})).tools.map(tool => tool.name), ["query-docs"]);
  const denied = await rpc("tools/call", { name: "resolve-library-id", arguments: { libraryName: "React", query: "cleanup" } });
  assert(denied.status >= 400 || denied.body.error || denied.body.result?.isError, JSON.stringify(denied));
  checks.push("工具策略持久化后刷新仍有效，现有运行时凭据无法调用已关闭工具");
  const expanded = await api("marketplace/mcp-tool-policy-save", { ...binding, allowedTools: ["query-docs", "unpublished-tool"] });
  assert(expanded.status >= 400, JSON.stringify(expanded));
  assert.equal((await rpc("tools/list", {}, {})).status, 403);
  checks.push("未发布工具不能被加入个人范围，匿名运行时访问被拒绝");
  await page.getByRole("checkbox", { name: "启用 resolve-library-id", exact: true }).click();
  await saveTools();
  assert.deepEqual(result(await rpc("tools/list", {})).tools.map(tool => tool.name).sort(), ["query-docs", "resolve-library-id"]);
  await page.keyboard.press("Escape");
  await page.getByRole("dialog", { name: "Context7", exact: true }).waitFor({ state: "hidden" });
  await page.waitForFunction(() => document.activeElement?.matches('[tabindex="-1"]') && document.activeElement.closest('[data-slot="connectors-page"]'));
  const trigger = page.getByRole("button", { name: "管理 Context7", exact: true });
  await trigger.click();
  await page.getByRole("checkbox", { name: "启用 query-docs", exact: true }).waitFor();
  await page.keyboard.press("Escape");
  await page.getByRole("dialog", { name: "Context7", exact: true }).waitFor({ state: "hidden" });
  assert(await trigger.evaluate(element => element === document.activeElement));
  checks.push("深链打开关闭后回到列表；从目录按钮打开后 Escape 回到原按钮");
  assert.deepEqual(errors, []);
  await writeFile(`${output}/evidence.json`, JSON.stringify({ chrome: browser.version(), mockedProductRequests: false, upstream: "https://mcp.context7.com/mcp", checks, requests, errors }, null, 2));
  console.log(`PASS Context7 Chrome journey: ${output}/evidence.json`);
} catch (error) {
  await page.screenshot({ path: `${output}/failure.png`, fullPage: true });
  await writeFile(`${output}/failure.txt`, `${error.stack}\n\n${await page.locator("body").innerText()}`);
  await writeFile(`${output}/failure.json`, JSON.stringify({ checks, requests, errors }, null, 2));
  throw error;
} finally {
  try {
    await context.close();
    await page.video().saveAs(`${output}/context7-full-flow.webm`);
  } finally {
    await browser.close();
  }
}

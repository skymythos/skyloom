import assert from "node:assert/strict";
import { createServer } from "node:http";
import { readFile, readdir, writeFile } from "node:fs/promises";
import { chromium } from "/opt/fusion/browser/node_modules/playwright/index.mjs";

const base = "http://127.0.0.1:8081";
const prefix = "/internal/v1/browser-preview";
const workspaceId = "preview-smoke-workspace";
const conversationId = "preview-smoke-conversation";
const headers = { "X-Forwarded-User": "preview-smoke-user", "X-Fusion-Runtime-Generation": "1", "Content-Type": "application/json" };
const evidence = "/evidence";
const facts = [];
const record = fact => { facts.push(fact); console.log(fact); };
const unique = () => crypto.randomUUID();
async function request(path, body) {
  const response = await fetch(base + path, { headers, method: body === undefined ? "GET" : "POST", body: body === undefined ? undefined : JSON.stringify(body) });
  const value = await response.json().catch(() => undefined);
  assert.equal(response.status, 200, JSON.stringify({ path, status: response.status, value }));
  return value;
}
async function until(callback, message, timeout = 45000) {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    const result = await callback();
    if (result) return result;
    await new Promise(resolve => setTimeout(resolve, 100));
  }
  throw new Error(message);
}
async function control(action, fields = {}) {
  const status = await request(prefix + "/status");
  return request(prefix + "/control", { action, operationId: unique(), expectedRevision: status.revision, sessionId: status.sessionId, ...fields });
}
async function upload(path, content) {
  const clientId = "preview-smoke-editor";
  const query = new URLSearchParams({ workspaceId, conversationId, clientId });
  const current = await request("/internal/v1/session-workspaces/edit-control?" + query);
  const result = await request("/internal/v1/session-workspaces/file-edit", { workspaceId, conversationId, clientId, scope: "artifacts", action: "upload", path, revision: "", contentBase64: Buffer.from(content).toString("base64"), requestId: unique(), generation: current.generation, sourceFence: current.sourceFence });
  assert.equal(result.phase, "completed", JSON.stringify(result));
}
let hits = 0;
const app = createServer((r, w) => {
  if (r.url === "/api/click") { hits++; w.writeHead(200, { "Content-Type": "application/json" }).end('{"ok":true}'); return; }
  if (r.url === "/download") { w.writeHead(200, { "Content-Type": "text/plain", "Content-Disposition": 'attachment; filename="preview-download.txt"' }).end("browser download fixture"); return; }
  w.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
  w.end('<!doctype html><meta charset="utf-8"><title>独立人工预览</title><body style="margin:0;background:#f0fff4"><button id="action" style="position:absolute;left:80px;top:50px;width:180px;height:44px" onclick="fetch(\'/api/click\')">真实noVNC鼠标</button><textarea id="unicode" style="position:absolute;left:80px;top:120px;width:500px;height:48px"></textarea><input id="singleline" style="position:absolute;left:80px;top:180px;width:500px"><p style="position:absolute;left:80px;top:240px">Sandbox 内真实 Chrome</p></body>');
});
await new Promise(resolve => app.listen(0, "127.0.0.1", resolve));
const appURL = `http://127.0.0.1:${app.address().port}`;
let agentBrowser, previewBrowser, viewer;
try {
  const initial = await request(prefix + "/status");
  assert.equal(initial.state, "stopped");
  const preparation = await request("/internal/v1/session-workspaces/prepare", { workspaceId, conversationId });
  assert.ok(preparation.path);
  await upload("preview.html", '<!doctype html><meta charset="utf-8"><title>静态HTML</title><link rel="stylesheet" href="style.css"><input id="unicode"><script type="module" src="module.js"></script><h1>相对资源</h1>');
  await upload("style.css", "h1{color:rgb(12,34,56)}");
  await upload("module.js", "document.documentElement.dataset.module='loaded';");
  const agent = await request("/internal/v1/runtime-features/browser");
  await request("/internal/v1/runtime-features/browser", { action: "enable", mode: "headless", operationId: unique(), expectedRevision: agent.revision });
  await until(async () => (await request("/internal/v1/runtime-features/browser")).state === "running", "Agent browser did not start");
  const agentEndpoint = JSON.parse(await readFile(process.env.FUSION_RUNTIME_FEATURE_ROOT + "/connection.json", "utf8")).wsEndpoint;
  agentBrowser = await chromium.connectOverCDP(agentEndpoint, { noDefaults: true });
  const preserved = await agentBrowser.newPage();
  await preserved.goto(appURL);
  await preserved.evaluate(() => { window.agentPreserved = "original-agent-page"; });
  await control("start", { workspaceId, conversationId });
  const running = await until(async () => { const s = await request(prefix + "/status"); if (s.state === "failed") throw new Error(JSON.stringify(s)); return s.state === "running" && s; }, "Human preview did not start");
  assert.notEqual(running.sessionId, "");
  assert.equal(running.resizeSupported, true);
  const sessions = await readdir("/home/fusion/.fusion/browser-preview");
  const session = sessions.find(name => name.startsWith("session-"));
  const previewEndpoint = JSON.parse(await readFile(`/home/fusion/.fusion/browser-preview/${session}/connection.json`, "utf8")).wsEndpoint;
  assert.notEqual(previewEndpoint, agentEndpoint);
  previewBrowser = await chromium.connectOverCDP(previewEndpoint, { noDefaults: true });
  const page = previewBrowser.contexts()[0].pages()[0];
  await control("navigate", { url: appURL });
  await page.locator("#unicode").waitFor();
  viewer = await agentBrowser.newPage({ viewport: { width: 1440, height: 1000 }, extraHTTPHeaders: headers });
  const viewPath = `${prefix}/view/${running.sessionId}/`;
  await viewer.goto(base + viewPath + "vnc.html?autoconnect=true&resize=remote&path=" + encodeURIComponent((viewPath + "websockify").slice(1)));
  await viewer.waitForFunction(() => document.documentElement.classList.contains("noVNC_connected"), null, { timeout: 20000 });
  await viewer.setViewportSize({ width: 540, height: 860 });
  const canvas = viewer.locator("#noVNC_container canvas");
  await until(async () => {
    const dim = await canvas.evaluate(element => ({ width: element.width, height: element.height })).catch(() => null);
    const chromeWin = await page.evaluate(() => ({ w: window.outerWidth, h: window.outerHeight })).catch(() => null);
    return dim && chromeWin && Math.abs(dim.width - 540) <= 4 && Math.abs(dim.height - 860) <= 4 && Math.abs(chromeWin.w - 540) <= 4 && Math.abs(chromeWin.h - 860) <= 4;
  }, "noVNC remote resize did not adapt virtual display and Chrome window to 540x860", 15000);
  record("noVNC resize=remote 随竖屏容器自适应分辨率与Chrome窗口同步通过");
  await viewer.setViewportSize({ width: 1440, height: 1000 });
  await until(async () => {
    const dim = await canvas.evaluate(element => ({ width: element.width, height: element.height })).catch(() => null);
    return dim && Math.abs(dim.width - 1440) <= 4 && Math.abs(dim.height - 1000) <= 4;
  }, "noVNC remote resize did not restore 1440x1000", 15000);
  await viewer.screenshot({ path: evidence + "/noVNC.png" });
  const box = await canvas.boundingBox();
  assert.ok(box);
  const size = await canvas.evaluate(element => ({ width: element.width, height: element.height }));
  const clickRemote = async selector => {
    const geometry = await page.locator(selector).evaluate(element => {
      const rect = element.getBoundingClientRect();
      return { x: window.screenX + rect.x + rect.width / 2 + (window.outerWidth - window.innerWidth) / 2,
        y: window.screenY + rect.y + rect.height / 2 + window.outerHeight - window.innerHeight };
    });
    await viewer.mouse.click(box.x + geometry.x * box.width / size.width, box.y + geometry.y * box.height / size.height);
  };
  await clickRemote("#action");
  await until(() => hits === 1, "noVNC mouse did not reach the HTTP API", 10000);
  record("noVNC真实画面及鼠标触发API通过");
  await clickRemote("#unicode");
  await page.waitForFunction(() => document.hasFocus() && document.activeElement?.id === "unicode");
  const unicode = "中文🙂\n真实文本";
  await control("text", { text: unicode });
  assert.equal(await page.locator("#unicode").inputValue(), unicode);
  await clickRemote("#singleline");
  await page.waitForFunction(() => document.hasFocus() && document.activeElement?.id === "singleline");
  const singleline = "中文🙂 单行文本";
  await control("text", { text: singleline });
  assert.equal(await page.locator("#singleline").inputValue(), singleline);
  await viewer.screenshot({ path: evidence + "/noVNC.png" });
  record("真实headed Chrome导航与UTF-8文本输入通过");
  await control("file", { workspaceId, conversationId, scope: "artifacts", path: "preview.html" });
  await page.locator("h1").waitFor();
  await page.waitForFunction(() => document.documentElement.dataset.module === "loaded");
  assert.equal(await page.locator("h1").evaluate(element => getComputedStyle(element).color), "rgb(12, 34, 56)");
  await page.screenshot({ path: evidence + "/html.png" });
  record("HTML相对CSS与ESModule通过");
  await page.goto(appURL + "/download").catch(error => assert.match(error.message, /ERR_ABORTED|Download is starting/));
  const fileQuery = new URLSearchParams({ workspaceId, conversationId, scope: "artifacts" });
  const imported = await until(async () => { const value = await request("/internal/v1/session-workspaces/files?" + fileQuery); return value.files?.find(file => file.path.endsWith("-preview-download.txt")); }, "download was not imported through the session file API");
  const readQuery = new URLSearchParams({ workspaceId, conversationId, scope: "artifacts", path: imported.path, offset: "0", limit: "4096" });
  const download = await request("/internal/v1/session-workspaces/file?" + readQuery);
  assert.equal(Buffer.from(download.contentBase64, "base64").toString(), "browser download fixture");
  record("真实Chrome下载经权威文件写API导入artifacts通过");
  await control("stop");
  await until(async () => (await request(prefix + "/status")).state === "stopped", "preview did not stop");
  await until(() => !previewBrowser.isConnected(), "preview Chrome did not exit");
  const revoked = await fetch(base + viewPath + "vnc.html", { headers });
  assert.equal(revoked.status, 409);
  assert.equal(await preserved.evaluate(() => window.agentPreserved), "original-agent-page");
  assert.equal((await request("/internal/v1/runtime-features/browser")).state, "running");
  assert.equal(await (await fetch(appURL)).text().then(text => text.includes("独立人工预览")), true);
  record("关闭撤销画面并回收独占Chrome，Agent/headless页面与HTTP服务保持通过");
  await control("start", { workspaceId, conversationId });
  const reopened = await until(async () => { const s = await request(prefix + "/status"); return s.state === "running" && s; }, "preview did not reopen");
  assert.notEqual(reopened.sessionId, running.sessionId);
  await control("stop");
  await until(async () => (await request(prefix + "/status")).state === "stopped", "reopened preview did not stop");
  record("停止后重开独立session通过");
  await writeFile(evidence + "/result.json", JSON.stringify({ result: "passed", facts }, null, 2));
} finally {
  await viewer?.close().catch(() => {});
  await previewBrowser?.close().catch(() => {});
  await agentBrowser?.close().catch(() => {});
  await new Promise(resolve => app.close(resolve));
}

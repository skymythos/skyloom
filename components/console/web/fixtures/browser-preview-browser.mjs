// 构建后运行：PREVIEW_URL=http://127.0.0.1:4357 node fixtures/browser-preview-browser.mjs。
// 正式 production App 配隔离 HTTP 夹具；仅模拟显式浏览器命令，其他写请求均拒绝。
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "../../../..");
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || resolve(root, "../../.fusion/local-verify/tools/node_modules/playwright-core"));
const out = resolve(root, ".fusion/local-verify/browser-preview/ui-browser", process.env.RUN_LABEL || "after");
const base = process.env.PREVIEW_URL || "http://127.0.0.1:4357";
assert(["127.0.0.1", "localhost"].includes(new URL(base).hostname), "验收服务必须位于本地");
const stamp = "2026-11-12T00:00:00Z";
const project = { id: "fixture-project", userId: "fixture-user", workspaceId: "fixture-workspace", name: "文件查看验收", kind: "project", mainConversationId: "fixture-main", rootPath: "/workspace/projects/fixture", revision: 1, archived: false, createdAt: stamp, updatedAt: stamp };
const conversation = { id: project.mainConversationId, userId: project.userId, workspaceId: project.workspaceId, projectId: project.id, type: "agent_session", runtimeId: "pi", title: "文件链接验收", createdAt: stamp, updatedAt: stamp };
const repository = { path: "app", name: "app", branch: "main", head: "abc123" };
const thread = { id: "fixture-thread", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: conversation.id, title: "Thread 文件隔离验收", name: "fixture-thread", objective: "只查看当前 Thread 的文件", state: "active", reviewStatus: "pending", revision: 1, activeTurnCount: 0, rootPath: "/workspace/threads/fixture", repositories: [{ ...repository, worktreePath: "/workspace/threads/fixture/repositories/app" }], context: { project, memories: [] }, createdAt: stamp, updatedAt: stamp };
const reply = "报告已写入 `artifacts/skills-optimization-analysis-r2.md`。\n\n已修改 [入口文件](src/main.ts:2)。\n\n会话产物：[结果报告](artifacts/result.md)。\n\n普通正文文件：src/main.ts。";
const detail = id => ({ conversation: id === thread.id ? { ...conversation, id, threadId: id, parentConversationId: conversation.id, title: thread.title } : conversation, messages: [{ id: `${id}-user`, conversationId: id, role: "user", text: "请分析并生成报告", createdAt: stamp }, { id: `${id}-assistant`, conversationId: id, role: "assistant", text: reply, createdAt: stamp }], turns: [], events: [] });
const reportPath = "app/artifacts/skills-optimization-analysis-r2.md";
const contents = id => ({ repositories: { [reportPath]: `# ${id === thread.id ? "Thread" : "主会话"}审查报告\n\n本报告来自仓库内 artifacts 目录。`, "app/src/main.ts": `// ${id === thread.id ? "thread-only" : "main-only"}\nexport const answer = 42;\n` }, artifacts: { "preview.html": "<!doctype html><html><body><h1>Saved HTML preview</h1></body></html>", "result.md": `# ${id === thread.id ? "Thread" : "主会话"}结果报告\n\n新生成的会话产物。` }, inputs: {} });
const file = (path, content) => ({ path, name: path.split("/").at(-1), kind: "file", text: true, size: Buffer.byteLength(content), modifiedAt: stamp });
const ready = { state: "ready", resources: [{ id: "environment", kind: "environment", name: "Environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "Workspace", state: "ready" }] };
const workbenchScope = { key: `${project.workspaceId}:${project.id}:${conversation.id}`, workspaceId: project.workspaceId, projectId: project.id, parentConversationId: conversation.id, runtimeGeneration: 1 };
const workbench = { schemaVersion: 1, scope: workbenchScope, watermark: 0, sourceCursor: 0, observedAt: stamp, stale: false, threads: [thread], workItems: [], capacity: { known: false, limit: 0, live: 0, busy: 0, starting: 0, waiting: 0, available: 0, projectBusy: 0, projectQueued: 0, source: "unknown", observedAt: stamp }, analytics: { from: null, to: null, observedAt: stamp, cost: { currency: "USD", status: "unknown", knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" }, acceptedCost: { currency: "USD", status: "unknown", knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" }, tokens: { inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, status: "unknown" }, cycle: Object.fromEntries(["queued", "executing", "blocked", "awaitingReview"].map(key => [key, { milliseconds: 0, openSince: [], unknownIntervals: 0, status: "known" }])), threads: [] } };
const report = { base, evidenceBoundary: "正式 production App + 隔离 HTTP 夹具；不代表真实 Runner/Chrome 后端端到端验收", checks: [], layouts: [], commands: [], mockedViewLoads: [], reads: [], mockedReadPosts: [], blockedWrites: [], blockedExternal: [], pageErrors: [], failures: [] };

let browserState;
let activeGeneration = 1;
let startAt = 0;
let failText = true;
const stopped = (revision = 1) => ({ state: "stopped", generation: activeGeneration, revision, installed: true, downloadedBytes: 0, totalBytes: 0, updatedAt: stamp });
const running = revision => {
 const prefix = `/api/v1/browser-preview/fixture-dev/view/${activeGeneration}/fixture-browser/`;
 return { ...stopped(revision), state: "running", agentSupported: true, sessionId: "fixture-browser", viewUrl: prefix + "vnc.html?autoconnect=true&path=" + encodeURIComponent(prefix.slice(1) + "websockify") };
};
function fixture(url) {
  const path = url.pathname;
  if (path === "/api/v1/browser-preview/fixture-dev/status") {
    if (browserState.state === "downloading" && Date.now() - startAt > 700) browserState = running(browserState.revision);
    return browserState;
  }
  const id = url.searchParams.get("conversationId") || conversation.id;
  if (path === "/api/v1/auth/me") return { userId: project.userId, displayName: "Fixture User", isAdmin: false, platformRole: "member", workspaceMemberships: [{ workspaceId: project.workspaceId, workspaceName: "Fixture Workspace", role: "workspace_member" }], organizations: [], organizationMemberships: [] };
  if (path === "/api/v1/account/profile-get") return { userId: project.userId, displayName: "Fixture User", timezone: "Asia/Shanghai", language: "zh-CN", theme: "light", revision: 1, userRevision: 1, updatedAt: stamp };
  if (path === "/api/v1/account/onboarding-get") return { version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: false };
  if (path === "/api/v1/account/onboarding-hidden-connectors") return { ids: [] };
  if (path === "/api/v1/git-connector/list-available") return [{ id: "fixture-git", name: "Fixture Git", enabled: true, provider: "github", baseUrl: "https://git.fixture.test" }];
  if (path === "/api/v1/user-git-credential/status") return [{ connectorId: "fixture-git", configured: true, needsReauthorization: false, revision: 1 }];
  if (path === "/api/v1/model/list-available") return [{ gatewayId: "fixture-gateway", model: "fixture-model", enabled: true }];
  if (path === "/api/v1/user-llm-credential/status") return [{ gatewayId: "fixture-gateway", configured: true, needsReauthorization: false, revision: 1 }];
  if (path === "/api/v1/development-environment/list") return [{ id: "fixture-dev", ownerId: project.userId, name: "Fixture Environment", size: "standard", status: "running", desiredState: "running", ready: true, generation: activeGeneration, managedServices: [{ id: "workspace-api", displayName: "会话服务", port: 8080, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }], createdAt: stamp, updatedAt: stamp }];
  if (path === "/api/v1/chat/projects") return [project];
  if (path === "/api/v1/chat/conversation-get") return detail(id);
  if (path === "/api/v1/chat/conversation-list") return [conversation];
  if (path === "/api/v1/chat/conversation-preparation") return ready;
  if (path === "/api/v1/chat/project-thread") return thread;
  if (path === "/api/v1/chat/project-threads") return [thread];
  if (path === "/api/v1/chat/project-workbench-snapshot") return workbench;
  if (path === "/api/v1/chat/project-workbench-events") return { schemaVersion: 1, scope: workbenchScope, events: [], nextCursor: 0, watermark: 0, resetRequired: false };
  if (path === "/api/v1/chat/session-repository-clone-list") return { jobs: [] };
  if (path === "/api/v1/chat/project-repositories" || path === "/api/v1/chat/session-repositories-list") return { repositories: [repository], truncated: false };
  if (path === "/api/v1/chat/session-files-list") {
    const scope = url.searchParams.get("scope");
    const data = contents(id);
    return { files: scope === "project" ? Object.entries(data).flatMap(([key, entries]) => Object.entries(entries).map(([path, text]) => file(`${key}/${path}`, text))) : Object.entries(data[scope] || {}).map(([path, text]) => file(path, text)) };
  }
  if (path === "/api/v1/chat/session-file-read") {
    const scope = url.searchParams.get("scope");
    const target = url.searchParams.get("path");
    const text = contents(id)[scope]?.[target];
    assert.notEqual(text, undefined, `未知文件读取 ${id} ${scope}/${target}`);
    report.reads.push({ conversationId: id, scope, path: target });
    return { file: file(target, text), contentBase64: Buffer.from(text).toString("base64"), revision: "fixture-r1", eof: true, nextOffset: Buffer.byteLength(text) };
  }
  if (path.includes("/project-ide/")) return { running: true, rootPath: id === thread.id ? thread.rootPath : project.rootPath, generation: 1, previewAvailable: false };
  if (path === "/api/v1/chat/model-list-available") return { models: [{ modelRef: { gatewayId: "fixture-gateway", model: "fixture-model" }, displayName: "Fixture Model" }], defaultModelRef: { gatewayId: "fixture-gateway", model: "fixture-model" } };
  if (path === "/api/v1/agent-runtime/catalog") return [{ runtimeId: "pi", displayName: "Pi", adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "1", modelProtocols: ["openai-responses"], workModes: [{ id: "default", name: "默认" }] }];
  if (path === "/api/v1/chat/action-mode-get") return { userDefault: { mode: "smart_approval", revision: 1 }, workspaceMaximum: { mode: "automatic", revision: 1 }, requestedMode: "smart_approval", effectiveMode: "smart_approval", limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" };
  if (path === "/api/v1/chat/native-configuration") return { workModes: [{ id: "default", name: "默认" }], currentWorkMode: "default" };
  if (path.endsWith("/list") || path.endsWith("-list") || path.endsWith("/questions") || path.endsWith("-dispatches")) return [];
  return {};
}

await mkdir(out, { recursive: true });
const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true });
const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, colorScheme: "light", reducedMotion: "reduce" });
page.on("pageerror", error => report.pageErrors.push(error.message));
await page.route("**/*", async route => {
 const request = route.request(); const url = new URL(request.url());
 if (url.origin !== new URL(base).origin) { report.blockedExternal.push(url.origin); return route.abort(); }
 const json = (data, status = 200, code = "ok") => route.fulfill({ status, contentType: "application/json", body: JSON.stringify({ code, info: "", data, ...(Array.isArray(data) ? { total: data.length } : {}) }) });
 if (url.pathname.includes("/browser-preview/") && url.pathname.endsWith("/control") && request.method() === "POST") {
  const input = request.postDataJSON(); report.commands.push(input);
  assert.equal(input.generation, activeGeneration); assert.equal(input.expectedRevision, browserState.revision);
  if (input.action === "start") { assert.equal(input.workspaceId, project.workspaceId); assert.equal(input.conversationId, conversation.id); startAt = Date.now(); browserState = { ...stopped(browserState.revision + 1), state: "downloading", downloadedBytes: 1048576, totalBytes: 2097152 }; }
  if (input.action === "stop") browserState = stopped(browserState.revision + 1);
  if (input.action === "agent-enable") {
   assert.equal(input.workspaceId, project.workspaceId); assert.equal(input.conversationId, conversation.id);
   browserState = { ...running(browserState.revision + 1), agentControl: true, agentWorkspaceId: input.workspaceId, agentConversationId: input.conversationId, viewUrl: running(browserState.revision + 1).viewUrl + "&view_only=true" };
  }
  if (input.action === "agent-disable") {
   assert.equal(input.workspaceId, undefined); assert.equal(input.conversationId, undefined);
   browserState = running(browserState.revision + 1);
  }
  if (input.action === "file") assert.equal(input.path, "preview.html");
  if (input.action === "text" && failText) { failText = false; return json(null, 502, "unavailable"); }
  return json(browserState);
 }
 if (request.method() === "POST" && url.pathname === "/api/v1/chat/configuration") {
  report.mockedReadPosts.push(url.pathname); const runtimes = fixture(new URL(`${base}/api/v1/agent-runtime/catalog`)); const availableModels = fixture(new URL(`${base}/api/v1/chat/model-list-available`));
  return json({ runtimes, availableModels, runtimeConfigurations: runtimes.map(runtime => ({ runtimeId: runtime.runtimeId, availableModels, configurations: availableModels.models.map(model => ({ modelRef: model.modelRef, configuration: { workModes: runtime.workModes, currentWorkMode: "default" } })) })) });
 }
 if (request.method() !== "GET") { report.blockedWrites.push(`${request.method()} ${url.pathname}`); return json(null, 405, "fixture.read_only"); }
 if (url.pathname.includes("/browser-preview/") && url.pathname.includes("/view/")) {
  report.mockedViewLoads.push(url.pathname);
  return route.fulfill({ status: 200, contentType: "text/html", body: '<!doctype html><meta charset="utf-8"><title>远程画面边界夹具</title><body><h1>浏览器画面 HTTP 夹具</h1><p>本页验证 Console 展示边界，实际 Chrome/VNC 由独立容器测试验证。</p></body>' });
 }
 if (!url.pathname.startsWith("/api/")) return route.continue();
 if (url.pathname === "/api/v1/console/state-events") return route.fulfill({ status: 200, contentType: "text/event-stream", body: `event: state.ready\ndata: ${JSON.stringify({ eventId: "fixture-ready", resourceId: project.workspaceId, revision: "1", type: "state.ready", payload: { workspaceId: project.workspaceId, epoch: "fixture-epoch", configEpoch: "fixture-config", versions: {}, modes: {} } })}\n\n` });
 if (url.pathname === "/api/v1/chat/events") return route.fulfill({ status: 200, contentType: "text/event-stream", body: ": fixture\n\n" });
 try { return await json(fixture(url)); } catch (error) { report.failures.push(String(error)); return json(null, 404, "fixture.missing"); }
});
async function capture(label) {
 await page.waitForFunction(() => !document.querySelector('section[aria-label="浏览器"] > p[role="status"]'));
 const geometry = await page.evaluate(() => {
  const describe = el => { if (!el) return null; const r = el.getBoundingClientRect(), s = getComputedStyle(el); return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height, fontSize: s.fontSize, lineHeight: s.lineHeight, overflow: s.overflow, display: s.display }; };
  const region = document.querySelector('section[aria-label="浏览器"]');
  const toolbar = region?.querySelector('[role="toolbar"]');
  return { viewport: { width: innerWidth, height: innerHeight }, nativeFocusgroup: "focusGroup" in HTMLElement.prototype, horizontalOverflow: document.documentElement.scrollWidth > innerWidth + 1, browser: describe(region), toolbar: describe(toolbar), status: describe(toolbar?.querySelector('[role="status"]')), frame: describe(region?.querySelector("iframe")), buttons: [...(toolbar?.querySelectorAll("button") ?? [])].filter(button => button.getClientRects().length).map(button => ({ name: button.getAttribute("aria-label") || button.textContent, ...describe(button) })) };
 });
 assert.equal(geometry.horizontalOverflow, false, label + "整页横溢");
 assert(geometry.browser && geometry.browser.width > 100, label + "浏览器工作区可见");
 assert(geometry.toolbar && geometry.toolbar.height <= 56, label + "控制栏保持紧凑单行");
 assert(geometry.status && geometry.status.width >= 48, label + "状态保留可读宽度");
 for (const box of geometry.buttons) assert(box.left >= geometry.browser.left && box.right <= geometry.browser.right + 1 && box.top >= geometry.toolbar.top && box.bottom <= geometry.toolbar.bottom + 1 && box.height >= 24, label + "操作按钮在分栏内可达");
 if (geometry.buttons.length > 1) assert(Math.max(...geometry.buttons.map(button => button.height)) - Math.min(...geometry.buttons.map(button => button.height)) <= 1, label + "控制栏按钮高度一致");
 if (geometry.frame) {
  assert(geometry.frame.height > 100 && geometry.frame.bottom <= geometry.viewport.height + 1, label + "画面填满可用高度");
  assert(Math.abs(geometry.frame.left - geometry.browser.left) <= 1 && Math.abs(geometry.frame.right - geometry.browser.right) <= 1 && Math.abs(geometry.frame.top - geometry.toolbar.bottom) <= 1, label + "画面与工具栏边界连续，无额外卡片留白");
 }
 report.layouts.push({ label, ...geometry });
 await page.screenshot({ path: resolve(out, `${label}.png`), fullPage: true });
}
async function openFiles(target) {
 await target.getByRole("button", { name: "会话更多操作" }).click();
 await page.getByRole("menuitem", { name: "文件", exact: true }).click();
 await target.getByRole("tab", { name: "浏览器", exact: true }).waitFor();
}
async function closeBrowser(target) {
 await target.getByRole("button", { name: "更多浏览器操作", exact: true }).click();
 await page.getByRole("menuitem", { name: "关闭浏览器", exact: true }).click();
 await target.getByText("浏览器已关闭", { exact: true }).waitFor();
 await page.waitForFunction(() => document.activeElement?.getAttribute("aria-disabled") !== "true" && document.activeElement?.textContent.includes("打开浏览器"));
}
async function journey(width, height) {
 browserState = stopped(); failText = true; const begin = report.commands.length;
 await page.setViewportSize({ width, height });
 await page.goto(`${base}/w/${project.workspaceId}/chat?mode=agent&project=${project.id}&conversation=${conversation.id}`, { waitUntil: "domcontentloaded" });
 const target = page.getByRole("tabpanel", { name: "主会话", exact: true });
 const chat = target.getByRole("textbox", { name: "描述要完成的工作", includeHidden: true });
 await chat.waitFor({ timeout: 20000 }); await chat.fill(`保留聊天草稿-${width}`);
 await openFiles(target);
 await target.getByRole("tab", { name: "浏览器", exact: true }).click();
 await target.getByText("浏览器已关闭", { exact: true }).waitFor();
 assert.equal(report.commands.length, begin, "默认不发送任何浏览器写命令");
 const label = `${width}x${height}`;
 await capture(label + "-stopped");
 await target.getByRole("button", { name: "打开浏览器", exact: true }).click();
 await target.getByText("正在下载浏览器", { exact: true }).waitFor(); await capture(label + "-downloading");
 const frame = target.getByTitle("Sandbox 浏览器画面"); await frame.waitFor({ timeout: 10000 }); await capture(label + "-running");
 await target.getByRole("button", { name: "允许 Skybot 操作" }).click();
 await target.getByText("Skybot 控制已开启").waitFor();
 assert((await frame.getAttribute("src")).includes("view_only=true"));
 assert(await target.getByRole("button", { name: "输入文字" }).isDisabled());
 await capture(label + "-agent-enabled");
 await target.getByRole("button", { name: "接管浏览器" }).click();
 await target.getByText("浏览器运行中").waitFor();
 assert(!(await frame.getAttribute("src")).includes("view_only=true"));
 const toolbar = target.getByRole("toolbar", { name: "浏览器工具栏" });
 const reconnect = toolbar.getByRole("button", { name: "重新连接画面", exact: true });
 await reconnect.focus(); await page.keyboard.press("ArrowRight");
 assert.equal(await page.evaluate(() => document.activeElement?.getAttribute("aria-label")), "输入文字", "方向键进入文字输入操作");
 await page.keyboard.press("End");
 assert.equal(await page.evaluate(() => document.activeElement?.getAttribute("aria-label")), "更多浏览器操作", "End 到达末尾更多操作");
 await page.keyboard.press("Enter"); await page.getByRole("menuitem", { name: "关闭浏览器", exact: true }).waitFor();
 await page.keyboard.press("Escape");
 await page.waitForFunction(() => document.activeElement?.getAttribute("aria-label") === "更多浏览器操作");
 if (width === 1440 && height === 900) {
  const currentFrame = await frame.elementHandle();
  await target.getByRole("button", { name: "全宽展开文件工作区", exact: true }).click();
  await capture(label + "-expanded");
  await target.getByRole("button", { name: "恢复左右布局", exact: true }).click();
  assert(await currentFrame.evaluate(node => node.isConnected), "全宽与分栏切换保留浏览器画面实例");
  await capture(label + "-restored");
 }
 await target.getByRole("button", { name: "重新连接画面" }).click();
 assert.equal(report.commands.slice(begin).filter(x => x.action === "start").length, 1, "重连不重启");
 await target.getByRole("button", { name: "输入文字", exact: true }).click();
 const text = page.getByLabel("要输入的文字");
 if (width === 1440 && height === 900) {
  const beforeText = report.commands.length; const oversized = "中".repeat(5462);
  await text.fill(oversized);
  await page.getByText("文字超出 16 KiB（UTF-8）上限，请缩短后发送。", { exact: true }).waitFor();
  assert.equal(await page.getByRole("button", { name: "发送到浏览器" }).isDisabled(), true);
  assert.equal(await text.inputValue(), oversized); assert.equal(await text.getAttribute("aria-invalid"), "true");
  assert.equal(report.commands.length, beforeText, "超限文本不能发送命令");
  await page.screenshot({ path: resolve(out, label + "-text-byte-limit.png"), fullPage: true });
  report.checks.push({ scenario: "中文超16KiB UTF-8保留全文、提示且禁止发送，缩短后恢复", viewport: label, passed: true });
 }
 await text.fill("中文预览🙂\n多行输入");
 assert.equal(await text.getAttribute("aria-invalid"), null);
 await page.getByRole("button", { name: "发送到浏览器" }).click();
 await page.getByRole("dialog").getByText("浏览器暂不可用，请检查个人环境后重试。").waitFor(); assert.equal(await text.inputValue(), "中文预览🙂\n多行输入");
 await page.getByRole("button", { name: "发送到浏览器" }).click(); await text.waitFor(); await page.waitForFunction(() => document.querySelector('textarea[id]')?.value === "");
 await page.keyboard.press("Escape");
 await page.waitForFunction(() => document.activeElement?.getAttribute("aria-label") === "输入文字");
 await closeBrowser(target);

 if (width === 1440 && height === 900) {
  await target.getByRole("tab", { name: "产物", exact: true }).click();
  await target.getByRole("button", { name: "打开文件 preview.html" }).click();
  const editor = target.locator(".monaco-editor:visible").first(); await editor.waitFor();
  await editor.click({ position: { x: 120, y: 50 } });
  await page.keyboard.press("ControlOrMeta+End"); await page.keyboard.type("<!-- 未保存的文件草稿 -->");
  await target.getByRole("tab", { name: /preview.html.*●/ }).waitFor();
  await target.getByRole("button", { name: "预览 HTML", exact: true }).click();
  await frame.waitFor({ timeout: 10000 });
  await page.waitForFunction(() => document.querySelector('iframe[title="Sandbox 浏览器画面"]'));
  assert(report.commands.slice(begin).some(x => x.action === "file" && x.path === "preview.html"), "HTML进入真实浏览器命令链");
  await capture(label + "-html-browser");
  await target.getByRole("tab", { name: "产物", exact: true }).click();
  await target.getByRole("tab", { name: /preview.html.*●/ }).waitFor();
  assert((await editor.innerText()).includes("未保存的文件草稿"), "HTML预览保留未保存的文件草稿");
  await page.screenshot({ path: resolve(out, label + "-html-draft-preserved.png"), fullPage: true });
  report.checks.push({ scenario: "HTML预览后文件草稿保留", viewport: label, passed: true });
  // 使用真实关闭确认清理夹具草稿，避免依赖 Monaco 的平台快捷键与撤销分组。
  await target.getByRole("button", { name: "关闭文件 preview.html", exact: true }).click();
  await page.getByRole("dialog", { name: "文件尚未保存" }).waitFor();
  await page.getByRole("button", { name: "继续编辑", exact: true }).click();
  await target.getByRole("tab", { name: /preview.html.*●/ }).waitFor();
  await target.getByRole("button", { name: "关闭文件 preview.html", exact: true }).click();
  await page.getByRole("button", { name: "放弃修改并关闭", exact: true }).click();
  await target.getByRole("tab", { name: "浏览器", exact: true }).click();
  await closeBrowser(target);
 }
 const startsBeforeClose = report.commands.slice(begin).filter(x => x.action === "start").length;
 await target.getByRole("button", { name: "关闭会话详情", exact: true }).click();
 await openFiles(target); await target.getByRole("tab", { name: "浏览器", exact: true }).click();
 await target.getByText("浏览器已关闭", { exact: true }).waitFor();
 assert.equal(report.commands.slice(begin).filter(x => x.action === "start").length, startsBeforeClose, "收起重开不会自动启动");
 assert((await chat.innerText()).includes(`保留聊天草稿-${width}`), "浏览器操作保留聊天草稿");
 report.checks.push({ scenario: "显式启停、重连不启动、中文失败重试、收起重开不启动、聊天草稿保留", viewport: label, passed: true });
 await capture(label + "-reopened");
}
async function rebuiltEnvironment() {
 const before = report.commands.length;
 activeGeneration = 2; browserState = stopped();
 const target = page.locator('[data-slot="workspace-chat-pane"]').first();
 await page.waitForTimeout(2500);
 assert.equal(report.commands.length, before, "环境重建不能自动启动浏览器");
 await target.getByRole("button", { name: "打开浏览器", exact: true }).click();
 await target.getByTitle("Sandbox 浏览器画面").waitFor({ timeout: 10000 });
 const src = await target.getByTitle("Sandbox 浏览器画面").getAttribute("src");
 assert(src.includes("/view/2/"), "新环境代际画面必须使用新路径");
 assert.equal(report.commands[before].generation, 2);
 report.checks.push({ scenario: "环境重建后无自动命令，显式启动使用新代际路径与CAS", generation: 2, passed: true });
 await capture("1440x600-generation-2");
 await closeBrowser(target);
}
try {
 for (const [width, height] of [[1024, 900], [1440, 900], [1920, 900], [2300, 900], [1440, 600]]) await journey(width, height);
 await rebuiltEnvironment();
} catch (error) { report.failures.push(String(error)); await page.screenshot({ path: resolve(out, "failure.png"), fullPage: true }).catch(() => {}); }
finally { await writeFile(resolve(out, "report.json"), JSON.stringify(report, null, 2)); await browser.close(); }
assert.equal(report.blockedWrites.length, 0, report.blockedWrites.join(";"));
assert.equal(report.pageErrors.length, 0, report.pageErrors.join(";"));
assert.equal(report.blockedExternal.length, 0, report.blockedExternal.join(";"));
assert.equal(report.failures.length, 0, report.failures.join(";"));
console.log(`浏览器预览production UI夹具验收通过：${resolve(out, "report.json")}`);

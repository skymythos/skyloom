// 正式production组件验收；只替换HTTP边界，不代表真实后端/provider E2E。
import { spawn, spawnSync } from "node:child_process";
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright-core");
const here = dirname(fileURLToPath(import.meta.url));
const label = "formal";
assert.match(label, /^[a-z0-9-]+$/);
const out = resolve(here, "../../../../output/verification/conversation-first-formal");
const base = process.env.PREVIEW_URL || "http://127.0.0.1:5198";
const chrome = process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const stressRunning = process.env.STRESS_RUNNING === "1";
const panelThreads = process.env.PANEL_THREADS === "1";
const threadInput = true;
const stressPreparation = process.env.STRESS_PREPARATION === "1";
const sendProbe = process.env.SEND_PROBE === "1";
let preparationReads = 0;
const stamp = "2026-10-26T00:00:00Z";
let usageRevision = 0;
let eventCursor = 0;
const nextUsage = () => ({ ...detail.contextUsage, usedTokens: 60000 + ++usageRevision });
const project = { id: "fixture-project", userId: "fixture-user", workspaceId: "fixture-workspace", name: "Fixture Project", kind: "project", mainConversationId: "fixture-main", rootPath: "/workspace/projects/fixture", revision: 1, archived: false, createdAt: stamp, updatedAt: stamp };
const conversation = { id: "fixture-main", userId: "fixture-user", workspaceId: "fixture-workspace", projectId: project.id, type: "agent_session", runtimeId: "pi", title: "持续输入验收", createdAt: stamp, updatedAt: stamp };
const detail = { conversation, messages: [
  { id: "fixture-user-message", conversationId: conversation.id, role: "user", text: "已有项目会话", createdAt: stamp },
  { id: "fixture-assistant-message", conversationId: conversation.id, role: "assistant", text: "请继续输入。", threadReferences: [{ projectId: project.id, conversationId: "fixture-thread", relation: "dispatch", title: "Thread 输入验收" }], createdAt: stamp },
], turns: [], events: [], contextUsage: { usedTokens: 60000, capacityTokens: 258000, estimated: false, observedAt: stamp, breakdownStatus: "available", breakdownObservedAt: stamp, breakdownUsedTokens: 60000, breakdownEstimated: true, breakdown: [{ category: "system_prompt", tokens: 10000 }, { category: "messages", tokens: 50000 }] } };
const thread = { id: "fixture-thread", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: conversation.id, title: "Thread 输入验收", name: "fixture-thread", objective: "连续输入并保持独立草稿", state: "active", kind: "discussion", source: "user", reviewStatus: "pending", revision: 1, activeTurnCount: 0, rootPath: "/workspace/threads/fixture", repositories: [], context: { project, memories: [] }, createdAt: stamp, updatedAt: stamp };
const threadDetail = { ...detail, conversation: { ...conversation, id: thread.id, projectRole: "discussion", parentConversationId: conversation.id, title: thread.title }, messages: detail.messages.map(message => ({ ...message, id: `thread-${message.id}`, conversationId: thread.id })) };
const ready = { state: "ready", resources: [{ id: "environment", kind: "environment", name: "Environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "Workspace", state: "ready" }] };
const fixtureTurn = { id: "fixture-turn", conversationId: conversation.id, workspaceId: conversation.workspaceId, userId: conversation.userId, messageId: "fixture-user-message", personalMemorySnapshotId: "fixture-memory", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "running", revision: 1, nextEventSequence: 2, createdAt: stamp, updatedAt: stamp };
const workbenchScope = { key: `${project.workspaceId}:${project.id}:${conversation.id}`, workspaceId: project.workspaceId, projectId: project.id, parentConversationId: conversation.id, runtimeGeneration: 1 };
const workbenchSnapshot = { schemaVersion: 1, scope: workbenchScope, watermark: 0, sourceCursor: 0, observedAt: stamp, stale: false, threads: [], workItems: [], capacity: { known: false, limit: 0, live: 0, busy: 0, starting: 0, waiting: 0, available: 0, projectBusy: 0, projectQueued: 0, source: "unknown", observedAt: stamp }, analytics: { from: null, to: null, observedAt: stamp, cost: { currency: "USD", status: "unknown", knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" }, acceptedCost: { currency: "USD", status: "unknown", knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" }, tokens: { inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, status: "unknown" }, cycle: Object.fromEntries(["queued", "executing", "blocked", "awaitingReview"].map(key => [key, { milliseconds: 0, openSince: [], unknownIntervals: 0, status: "known" }])), threads: [] } };

function baseFixture(path, url) {
  if (threadInput && path === "/api/v1/chat/project-thread") return thread;
  if (threadInput && path === "/api/v1/chat/conversation-get" && url.searchParams.get("conversationId") === thread.id) return threadDetail;
  if (threadInput && path === "/api/v1/chat/project-workbench-snapshot") return { ...workbenchSnapshot, threads: [thread] };
  if (path === "/api/v1/auth/me") return { userId: "fixture-user", displayName: "Fixture User", isAdmin: false, platformRole: "member", workspaceMemberships: [{ workspaceId: "fixture-workspace", workspaceName: "Fixture Workspace", role: "workspace_member" }], organizations: [], organizationMemberships: [] };
  if (path === "/api/v1/account/profile-get") return { userId: "fixture-user", displayName: "Fixture User", timezone: "Asia/Shanghai", language: "zh-CN", theme: "light", revision: 1, userRevision: 1, updatedAt: stamp };
  if (path === "/api/v1/account/onboarding-get") return { version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: false };
  if (path === "/api/v1/account/onboarding-hidden-connectors") return { ids: [] };
  if (path === "/api/v1/development-environment/list") return [{ id: "fixture-dev", ownerId: "fixture-user", name: "Fixture Environment", size: "standard", status: "running", desiredState: "running", ready: true, generation: 1, managedServices: [{ id: "workspace-api", displayName: "会话服务", port: 8080, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }], createdAt: stamp, updatedAt: stamp }];
  if (path === "/api/v1/chat/projects") return [project];
  if (path === "/api/v1/chat/conversation-get") {
    const usage = nextUsage();
    const status = Math.floor(usageRevision / 4) % 2 === 0 ? "succeeded" : "running";
    return { ...detail, contextUsage: usage, ...(stressRunning ? { conversation: { ...conversation, runningTurnCount: status === "running" ? 1 : 0 }, turns: [{ ...fixtureTurn, status, revision: usageRevision }] } : {}) };
  }
  if (path === "/api/v1/chat/conversation-preparation") return ready;
  if (path === "/api/v1/chat/conversation-list") return [conversation];
  if (path === "/api/v1/chat/session-repository-clone-list") return { jobs: [] };
  if (path === "/api/v1/chat/project-repositories") return { repositories: [], truncated: false };
  if (path === "/api/v1/chat/project-workbench-snapshot") return workbenchSnapshot;
  if (path === "/api/v1/chat/project-workbench-events") return { schemaVersion: 1, scope: workbenchScope, events: [], nextCursor: 0, watermark: 0, resetRequired: false };
  if (path === "/api/v1/chat/project-thread-dispatches") return [];
  if (path === "/api/v1/chat/model-list-available") return { models: [{ modelRef: { gatewayId: "fixture-gateway", model: "fixture-model" }, displayName: "Fixture Model" }], defaultModelRef: { gatewayId: "fixture-gateway", model: "fixture-model" } };
  if (path === "/api/v1/agent-runtime/catalog") return [{ runtimeId: "pi", displayName: "Pi", adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "1", modelProtocols: ["openai-responses"], workModes: [{ id: "default", name: "默认" }] }];
  if (path === "/api/v1/chat/action-mode-get") return { userDefault: { mode: "smart_approval", revision: 1 }, workspaceMaximum: { mode: "automatic", revision: 1 }, requestedMode: "smart_approval", effectiveMode: "smart_approval", limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" };
  if (path === "/api/v1/chat/native-configuration") return { workModes: [{ id: "default", name: "默认" }], currentWorkMode: "default" };
  if (path.endsWith("/list") || path.endsWith("-list") || path.endsWith("/questions")) return [];
  return {};
}

let archived = false;
const execution = { ...thread, id: "fixture-execution", title: "等待输入执行", kind: "execution", source: "agent", activeTurnCount: 1, overview: { executionState: "waiting_input", boardColumn: "progress" } };
function fixture(path, url) {
  if (path === "/api/v1/chat/conversation-list") return [{ ...conversation, projectRole: "main" }, threadDetail.conversation];
  if (path === "/api/v1/chat/project-threads") return [{ ...thread, archived }, execution];
  if (path === "/api/v1/chat/project-thread") return url.searchParams.get("conversationId") === execution.id ? execution : { ...thread, archived };
  if (path === "/api/v1/chat/project-workbench-snapshot") return { ...workbenchSnapshot, threads: [{ ...thread, archived }, execution] };
  if (path === "/api/v1/chat/conversation-get" && url.searchParams.get("conversationId") === thread.id) return threadDetail;
  return baseFixture(path, url);
}
await mkdir(out, { recursive: true });
const report = { skippedBuild: process.env.FORMAL_SKIP_BUILD === "1", evidence: "production ProductShell + WorkspaceChatPage; HTTP fixture only; no real backend or provider E2E", assertions: [], layouts: [], pageErrors: [], requests: [], rejectedWrites: [] };
const build = process.env.FORMAL_SKIP_BUILD === "1" ? { status: 0, stdout: "Using existing production dist for fixture debugging", stderr: "" } : spawnSync("pnpm", ["build"], { cwd: resolve(here, ".."), encoding: "utf8" });
await writeFile(resolve(out, "build.log"), `${build.stdout}\n${build.stderr}`);
assert.equal(build.status, 0, "production build must pass");
const preview = spawn("pnpm", ["exec", "vite", "preview", "--host", "127.0.0.1", "--port", "5198", "--strictPort"], { cwd: resolve(here, ".."), stdio: "ignore", detached: true });
let browser;
let page;
try {
  let ready = false;
  for (let i = 0; i < 80 && !ready; i++) {
    try { ready = (await fetch(base)).ok; } catch { /* Preview 尚未就绪。 */ }
    if (!ready) await new Promise(resolve => setTimeout(resolve, 250));
  }
  assert(ready, "preview must start on 5198");
  browser = await chromium.launch({ executablePath: chrome, headless: true });
  page = await browser.newPage({ viewport: { width: 1440, height: 900 }, colorScheme: "light", reducedMotion: "reduce" });
  page.on("pageerror", error => report.pageErrors.push(error.message));
  await page.route("**/api/v1/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    report.requests.push(`${request.method()} ${url.pathname}`);
    if (request.method() === "POST" && url.pathname === "/api/v1/chat/project-thread-archive") {
      archived = request.postDataJSON().archived;
      return route.fulfill({ json: { code: "ok", info: "", data: { ...thread, archived, revision: archived ? 2 : 3 } } });
    }
    if (request.method() !== "GET") {
      report.rejectedWrites.push(`${request.method()} ${url.pathname}`);
      return route.fulfill({ status: 405, json: { code: "fixture.read_only", info: "Writes are blocked", data: null } });
    }
    if (url.pathname === "/api/v1/console/state-events") return route.fulfill({ status: 404, json: { code: "fixture.legacy", info: "State stream disabled in fixture", data: null } });
    if (url.pathname.includes("/events") || url.pathname.includes("state-stream")) return route.fulfill({ status: 200, contentType: "text/event-stream", body: "" });
    return route.fulfill({ json: { code: "ok", info: "", data: fixture(url.pathname, url) } });
  });
  const url = `${base}/w/${project.workspaceId}/chat?mode=agent&project=${project.id}&conversation=${conversation.id}`;
  await page.goto(url, { waitUntil: "domcontentloaded" });
  const projectLink = page.locator(`a[title="${project.name}"]`);
  await projectLink.waitFor();
  console.log("Project loaded");
  assert.equal(new URL(await projectLink.getAttribute("href"), base).searchParams.get("conversation"), conversation.id);
  const sidebarThread = page.getByRole("link", { name: thread.title, exact: true });
  await sidebarThread.waitFor();
  assert.equal(await sidebarThread.locator("svg").count(), 1);
  const collapse = page.getByRole("button", { name: `收起${project.name}`, exact: true });
  await collapse.click();
  assert.equal(await sidebarThread.count(), 0);
  assert(await page.getByLabel("1 个 Thread 等待你输入").count());
  await page.getByRole("button", { name: `展开${project.name}`, exact: true }).click();
  report.assertions.push("main entry, independent disclosure, collapsed waiting count, single thread icon");
  const mainInput = page.getByRole("textbox", { name: "描述要完成的工作" }).first();
  await mainInput.fill("主会话未发送草稿");
  await sidebarThread.click();
  await page.getByRole("region", { name: `${project.name} 的 Threads` }).waitFor();
  assert.equal(new URL(page.url()).searchParams.get("conversation"), conversation.id);
  assert.equal(new URL(page.url()).searchParams.get("thread"), thread.id);
  assert((await mainInput.textContent()).includes("主会话未发送草稿"));
  report.assertions.push("thread opens right panel preserving main conversation and draft");
  await page.goBack();
  await page.getByRole("region", { name: `${project.name} 的 Threads` }).waitFor({ state: "detached" });
  const writesBeforeReference = report.requests.filter(request => request.startsWith("POST "));
  await page.getByRole("button", { name: `查看 Thread：${thread.title}`, exact: true }).click();
  await page.getByRole("region", { name: `${project.name} 的 Threads` }).waitFor();
  assert.equal(new URL(page.url()).searchParams.get("conversation"), conversation.id);
  assert.equal(new URL(page.url()).searchParams.get("thread"), thread.id);
  assert((await mainInput.textContent()).includes("主会话未发送草稿"));
  assert.equal(archived, false);
  assert.deepEqual(report.requests.filter(request => request.startsWith("POST ")), writesBeforeReference, "message reference must not mutate lifecycle");
  await page.screenshot({ path: resolve(out, "message-thread-reference.png"), fullPage: true });
  report.assertions.push("original message reference opens matching thread while preserving main draft without archive/reopen");
  const panel = page.getByRole("region", { name: `${project.name} 的 Threads` });
  assert.equal(await panel.getByText("待验收", { exact: true }).count(), 0);
  assert.equal(await panel.getByText("主会话", { exact: true }).count(), 0, "discussion pane must not show main-conversation badge");
  report.assertions.push("discussion does not display execution review");
  for (const [width, height] of [[1024,900], [1440,900], [1920,900], [2300,900], [1440,600], [1440,400]]) {
    await page.setViewportSize({ width, height });
    await sidebarThread.waitFor();
    await mainInput.waitFor();
    await page.screenshot({ path: resolve(out, `formal-${width}x${height}.png`), fullPage: true });
    const layout = await page.evaluate(() => ({ horizontalOverflow: document.documentElement.scrollWidth > innerWidth, inputs: [...document.querySelectorAll('[role="textbox"],textarea,[contenteditable="true"]')].map(el => { const rect = el.getBoundingClientRect(); const style = getComputedStyle(el); return { x: rect.x, y: rect.y, width: rect.width, height: rect.height, fontSize: style.fontSize, lineHeight: style.lineHeight }; }) }));
    report.layouts.push({ width, height, ...layout });
    assert(!layout.horizontalOverflow, `no page overflow at ${width}x${height}`);
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("button", { name: `关闭讨论: ${thread.title}`, exact: true }).click();
  await sidebarThread.waitFor({ state: "detached" });
  report.assertions.push("closing archives and removes sidebar entry without stop/delete");
  await page.screenshot({ path: resolve(out, "closed-discussion.png"), fullPage: true });
  await page.goto(`${url}&panel=threads`, { waitUntil: "domcontentloaded" });
  const management = page.getByRole("region", { name: `${project.name} 的 Threads` });
  await management.getByRole("button", { name: "筛选", exact: true }).click();
  await management.getByRole("combobox", { name: "归档范围", exact: true }).click();
  await page.getByRole("option", { name: "已归档", exact: true }).click();
  const archivedCard = management.getByRole("article", { name: thread.title, exact: true });
  await archivedCard.waitFor();
  await archivedCard.getByRole("button", { name: `更多操作：${thread.title}`, exact: true }).click();
  await page.getByRole("menuitem", { name: "重新打开", exact: true }).click();
  await sidebarThread.waitFor();
  report.assertions.push("archived discussion remains visible in management and can reopen into sidebar");
  await page.screenshot({ path: resolve(out, "reopened-discussion.png"), fullPage: true });
  await page.goto(url, { waitUntil: "domcontentloaded" });
  await projectLink.waitFor();
  const quick = page.locator('[data-slot="chat-navigation-quick-chats"]');
  await quick.getByRole("button", { name: "新建会话", exact: true }).click();
  assert.equal(new URL(page.url()).searchParams.get("new"), "1");
  assert.equal(await page.getByRole("dialog").count(), 0);
  await page.locator('[data-slot="chat-navigation-projects"]').getByRole("button", { name: "新建项目", exact: true }).click();
  await page.getByRole("dialog", { name: "新建项目", exact: true }).waitFor();
  report.assertions.push("Quick Chat plus navigates directly; Projects plus opens standalone project creation");
  await page.screenshot({ path: resolve(out, "project-create.png"), fullPage: true });
  assert.equal(report.pageErrors.length, 0, "no browser exceptions");
} catch (error) {
  report.failure = error.stack;
  if (page) { await page.screenshot({ path: resolve(out, "failure.png"), fullPage: true }); await writeFile(resolve(out, "failure.txt"), await page.locator("body").innerText()); }
  throw error;
} finally {
  await writeFile(resolve(out, "report.json"), JSON.stringify(report, null, 2));
  await browser?.close();
  try { process.kill(-preview.pid, "SIGTERM"); } catch { /* Preview 已停止。 */ }
}

// Sandbox gate 的 production ProductShell HTTP fixture 验收；不连接真实后端或 provider。
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { spawn } from "node:child_process";

const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "/tmp/pw-core/node_modules/playwright-core");
const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "../../../../");
const web = resolve(here, "..");
const out = resolve(root, "output/verification/skybot-environment-gate");
const phase = process.argv.find(value => value.startsWith("--phase="))?.split("=")[1] ?? process.argv[process.argv.indexOf("--phase") + 1];
assert.equal(phase, "after", "当前dist已更新；本脚本只验收 --phase after，不能用当前dist伪造旧版before截图");
const port = Number(process.env.PREVIEW_PORT || 5199);
const base = `http://127.0.0.1:${port}`;
const chrome = process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const projectId = "fixture-project", workspaceId = "fixture-workspace", mainId = "fixture-main", threadId = "fixture-thread";
const stamp = "2026-10-27T00:00:00Z";
const stressRunning = false;
let environmentState = "healthy";
const report = { phase, evidence: "production dist + isolated HTTP fixture; no real backend/provider E2E", beforeEvidence: "未采集：当前dist已覆盖旧版本", assertions: [], layouts: [], environmentStates: [], apiRequests: [], apiWrites: [], pageErrors: [], screenshots: [] };

// 固定本用例所需的 HTTP 数据，独立于其他验收脚本和未提交 fixture。
const { fixture, project, conversation, detail, thread, threadDetail } = (() => {
const threadInput = true;
const stressRunning = false;
const stamp = "2026-10-26T00:00:00Z";
let usageRevision = 0;
let eventCursor = 0;
const nextUsage = () => ({ ...detail.contextUsage, usedTokens: 60000 + ++usageRevision });
const project = { id: "fixture-project", userId: "fixture-user", workspaceId: "fixture-workspace", name: "Fixture Project", kind: "project", mainConversationId: "fixture-main", rootPath: "/workspace/projects/fixture", revision: 1, archived: false, createdAt: stamp, updatedAt: stamp };
const conversation = { id: "fixture-main", userId: "fixture-user", workspaceId: "fixture-workspace", projectId: project.id, type: "agent_session", runtimeId: "pi", title: "持续输入验收", createdAt: stamp, updatedAt: stamp };
const detail = { conversation, messages: [
  { id: "fixture-user-message", conversationId: conversation.id, role: "user", text: "已有项目会话", createdAt: stamp },
  { id: "fixture-assistant-message", conversationId: conversation.id, role: "assistant", text: "请继续输入。", createdAt: stamp },
], turns: [], events: [], contextUsage: { usedTokens: 60000, capacityTokens: 258000, estimated: false, observedAt: stamp, breakdownStatus: "available", breakdownObservedAt: stamp, breakdownUsedTokens: 60000, breakdownEstimated: true, breakdown: [{ category: "system_prompt", tokens: 10000 }, { category: "messages", tokens: 50000 }] } };
const thread = { id: "fixture-thread", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: conversation.id, title: "Thread 输入验收", name: "fixture-thread", objective: "连续输入并保持独立草稿", state: "active", reviewStatus: "pending", revision: 1, activeTurnCount: 0, rootPath: "/workspace/threads/fixture", repositories: [], context: { project, memories: [] }, createdAt: stamp, updatedAt: stamp };
const threadDetail = { ...detail, conversation: { ...conversation, id: thread.id, threadId: thread.id, parentConversationId: conversation.id, title: thread.title }, messages: detail.messages.map(message => ({ ...message, id: `thread-${message.id}`, conversationId: thread.id })) };
const ready = { state: "ready", resources: [{ id: "environment", kind: "environment", name: "Environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "Workspace", state: "ready" }] };
const fixtureTurn = { id: "fixture-turn", conversationId: conversation.id, workspaceId: conversation.workspaceId, userId: conversation.userId, messageId: "fixture-user-message", personalMemorySnapshotId: "fixture-memory", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "running", revision: 1, nextEventSequence: 2, createdAt: stamp, updatedAt: stamp };
const workbenchScope = { key: `${project.workspaceId}:${project.id}:${conversation.id}`, workspaceId: project.workspaceId, projectId: project.id, parentConversationId: conversation.id, runtimeGeneration: 1 };
const workbenchSnapshot = { schemaVersion: 1, scope: workbenchScope, watermark: 0, sourceCursor: 0, observedAt: stamp, stale: false, threads: [], workItems: [], capacity: { known: false, limit: 0, live: 0, busy: 0, starting: 0, waiting: 0, available: 0, projectBusy: 0, projectQueued: 0, source: "unknown", observedAt: stamp }, analytics: { from: null, to: null, observedAt: stamp, cost: { currency: "USD", status: "unknown", knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" }, acceptedCost: { currency: "USD", status: "unknown", knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" }, tokens: { inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, status: "unknown" }, cycle: Object.fromEntries(["queued", "executing", "blocked", "awaitingReview"].map(key => [key, { milliseconds: 0, openSince: [], unknownIntervals: 0, status: "known" }])), threads: [] } };

function fixture(path, url) {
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


return { fixture, project, conversation, detail, thread, threadDetail };
})();
assert.equal(project.id, projectId);

await mkdir(out, { recursive: true });
const preview = spawn("pnpm", ["exec", "vite", "preview", "--host", "127.0.0.1", "--port", String(port), "--strictPort"], { cwd: web, stdio: "ignore", detached: true });
let browser, page;
try {
  let ready = false;
  for (let i = 0; i < 80 && !ready; i++) { try { ready = (await fetch(base)).ok; } catch {} if (!ready) await new Promise(r => setTimeout(r, 250)); }
  assert(ready, `preview did not start on ${port}; choose another PREVIEW_PORT`);
  browser = await chromium.launch({ executablePath: chrome, headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: "light", reducedMotion: "reduce" });
  page = await context.newPage();
  page.on("pageerror", error => report.pageErrors.push(error.message));
  await page.route("**/api/v1/**", async route => {
    const req = route.request(), url = new URL(req.url());
    report.apiRequests.push(`${req.method()} ${url.pathname}`);
    if (req.method() !== "GET") { report.apiWrites.push(`${req.method()} ${url.pathname}`); return route.fulfill({ status: 405, json: { code: "fixture.read_only", info: "Writes blocked", data: null } }); }
    if (url.pathname === "/api/v1/development-environment/list") {
      if (environmentState === "error") return route.fulfill({ status: 500, json: { code: "fixture.environment_unavailable", info: "Fixture environment query failed", data: null } });
      const status = ({ healthy: "running", checking: "running", stopped: "stopped", starting: "starting", unhealthy: "running" })[environmentState];
      const ready = environmentState === "healthy" || environmentState === "checking" || environmentState === "unhealthy";
      const health = ({ healthy: "healthy", checking: "unknown", stopped: "unknown", starting: "unknown", unhealthy: "unhealthy" })[environmentState];
      return route.fulfill({ json: { code: "ok", info: "", data: [{ id: "fixture-dev", ownerId: "fixture-user", name: "Fixture Environment", size: "standard", cpuMillis: 2000, memoryMiB: 4096, storageGiB: 20, status, desiredState: status === "stopped" ? "stopped" : "running", ready, generation: 1, managedServices: [{ id: "workspace-api", displayName: "会话服务", port: 8080, protocol: "http", exposure: "internal", userVisible: true, health: { state: health, checkedAt: new Date().toISOString() } }], createdAt: stamp, updatedAt: stamp }] } });
    }
    if (url.pathname === "/api/v1/console/state-events") return route.fulfill({ status: 404, json: { code: "fixture.legacy", info: "State stream disabled in fixture", data: null } });
    if (url.pathname.endsWith("/events") || url.pathname.endsWith("/state-stream")) return route.fulfill({ status: 200, contentType: "text/event-stream", body: "" });
    return route.fulfill({ json: { code: "ok", info: "", data: fixture(url.pathname, url) } });
  });

  const targetUrl = `${base}/w/${workspaceId}/chat?mode=agent&project=${projectId}&conversation=${mainId}&panel=threads&thread=${threadId}&threadView=chat`;
  await page.goto(targetUrl, { waitUntil: "domcontentloaded" });
  await page.getByRole("region", { name: `${project.name} 的 Threads` }).waitFor({ timeout: 30000 });
  const drafts = page.getByRole("textbox", { name: "描述要完成的工作" });
  await drafts.first().fill("主会话保留的草稿");
  await drafts.nth(1).fill("Thread保留的草稿");
  report.assertions.push("真实Thread入口加载，主会话和Thread均已填写未发送草稿");

  // The environment-list query refreshes periodically; retain this document and its drafts.
  for (const state of ["checking", "stopped", "starting", "unhealthy", "error"]) {
    environmentState = state;
    await page.waitForTimeout(5200);
    const gate = page.locator('[data-slot="agent-environment-onboarding"]:visible');
    await gate.waitFor({ state: "visible", timeout: 7000 });
    assert.equal(await gate.count(), 1, `${state}: exactly one visible onboarding`);
    if (state === "checking") await gate.getByRole("heading", { name: "正在检查会话服务", exact: true }).waitFor();
    if (state === "stopped") await gate.getByRole("heading", { name: "继续你的工作", exact: true }).waitFor();
    assert.equal(await drafts.count(), 0, `${state}: no reachable composers`);
    assert(await page.evaluate(() => [...document.querySelectorAll("button,a,[role='tab']")].some(el => el.textContent?.trim() === "对话" && !el.hasAttribute("disabled"))), `${state}: sidebar navigation remains available`);
    const geometry = await page.evaluate(() => {
      const gate = document.querySelector('[data-slot="agent-environment-onboarding"]');
      const main = document.querySelector("main");
      const heading = gate?.querySelector("h1,h2,h3");
      const rect = element => { const r = element?.getBoundingClientRect(); return r && { x: r.x, width: r.width, right: r.right }; };
      return { gate: rect(gate), main: rect(main), fontSize: heading ? getComputedStyle(heading).fontSize : null, text: gate?.innerText };
    });
    assert(geometry.gate && geometry.main && Math.abs(geometry.gate.width - geometry.main.width) < 2, `${state}: gate spans main usable width`);
    report.environmentStates.push({ state, ...geometry });
    report.assertions.push(`${state}: one full-width gate, composers inaccessible`);
  }
  environmentState = "checking";
  await page.waitForTimeout(5200);
  await page.locator('[data-slot="agent-environment-onboarding"]:visible').getByRole("heading", { name: "正在检查会话服务", exact: true }).waitFor();
  for (const width of [1024, 1440, 1920, 2300]) {
      await page.setViewportSize({ width, height: 900 });
      await page.evaluate(async () => { await document.fonts.ready; await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))); await new Promise(resolve => setTimeout(resolve, 100)); });
      const layout = await page.evaluate(() => ({ viewport: innerWidth, document: document.documentElement.scrollWidth, scrollHeight: document.documentElement.scrollHeight, body: (() => { const r = document.body.getBoundingClientRect(); return { x: r.x, y: r.y, width: r.width, height: r.height, bottom: r.bottom }; })(), root: (() => { const r = document.documentElement.getBoundingClientRect(); return { x: r.x, y: r.y, width: r.width, height: r.height, bottom: r.bottom }; })(), horizontalOverflow: document.documentElement.scrollWidth > innerWidth, main: (() => { const r = document.querySelector("main")?.getBoundingClientRect(); return r && { x: r.x, width: r.width }; })(), gate: (() => { const el = document.querySelector('[data-slot="agent-environment-onboarding"]'); const r = el?.getBoundingClientRect(); const heading = el?.querySelector("h1,h2,h3"); const description = el?.querySelector("p"); return r && { x: r.x, width: r.width, headingFont: heading ? getComputedStyle(heading).fontSize : null, descriptionFont: description ? getComputedStyle(description).fontSize : null }; })() }));
      report.layouts.push({ width, ...layout });
      assert(!layout.horizontalOverflow, `no horizontal overflow at ${width}`);
      assert(layout.gate && layout.main && Math.abs(layout.gate.width - layout.main.width) < 2, `gate matches main width at ${width}`);
      await page.screenshot({ path: resolve(out, `after-${width}x900.png`), fullPage: false });
      report.screenshots.push(`after-${width}x900.png`);
    }
    environmentState = "healthy";
    await page.waitForTimeout(5200);
    await page.getByRole("region", { name: `${project.name} 的 Threads` }).waitFor({ timeout: 30000 });
    assert.equal(new URL(page.url()).search, new URL(targetUrl).search, "restore exact original URL");
    assert.equal(await drafts.count(), 2);
    assert((await drafts.nth(0).textContent()).includes("主会话保留的草稿"));
    assert((await drafts.nth(1).textContent()).includes("Thread保留的草稿"));
    report.assertions.push("恢复healthy后原始Thread URL与两侧草稿保留");
    const info = page.getByRole("button", { name: "Thread 信息", exact: true });
    await info.waitFor({ timeout: 5000 });
    await info.click();
    const infoPopover = page.getByRole("dialog", { name: "Thread 信息", exact: true });
    await infoPopover.waitFor({ state: "visible", timeout: 5000 });
    environmentState = "checking";
    await page.waitForTimeout(5200);
    await page.locator('[data-slot="agent-environment-onboarding"]:visible').waitFor({ state: "visible", timeout: 7000 });
    await infoPopover.waitFor({ state: "hidden", timeout: 5000 });
    report.assertions.push("checking期间Thread信息Popover随统一gate隐藏");
    environmentState = "healthy";
    const workspaceThreadUrl = `${base}/w/${workspaceId}/chat?mode=agent&project=${projectId}&conversation=${threadId}&workspace=1`;
    await page.goto(workspaceThreadUrl, { waitUntil: "domcontentloaded" });
    await page.getByRole("heading", { name: thread.title, exact: true }).waitFor({ timeout: 15000 });
    report.assertions.push("workspace=1直接Thread入口healthy时显示真实Thread页头");
    environmentState = "checking";
    await page.waitForTimeout(5200);
    const directGate = page.locator('[data-slot="agent-environment-onboarding"]:visible');
    await directGate.waitFor({ state: "visible", timeout: 7000 });
    assert.equal(await page.getByRole("heading", { name: thread.title, exact: true }).count(), 0);
    report.assertions.push("workspace=1直接Thread入口由统一gate覆盖且页头不可达");
  assert.equal(report.apiWrites.length, 0, "no POST, including chat send");
  assert.equal(report.pageErrors.length, 0, "no browser exceptions");
} catch (error) {
  report.failure = error.stack;
  if (page) { try { await page.screenshot({ path: resolve(out, `${phase}-failure.png`), fullPage: true }); report.screenshots.push(`${phase}-failure.png`); } catch {} }
  throw error;
} finally {
  await writeFile(resolve(out, `${phase}-report.json`), JSON.stringify(report, null, 2));
  await browser?.close();
  try { process.kill(-preview.pid, "SIGTERM"); } catch {}
}

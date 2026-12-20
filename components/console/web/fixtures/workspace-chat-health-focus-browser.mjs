// 正式 WorkspaceChatPage/Thread 的后台健康重验输入焦点回归，全部 API 使用隔离夹具。
// 默认以 visibilitychange 加速触发原查询链；HEALTH_RECHECK_MODE=poll 使用真实5秒轮询。
// 单次focus后键盘输入，不借逐键locator隐式refocus掩盖失焦；严禁真实API写入。
// 构建后通过 `pnpm exec vite preview --host 127.0.0.1 --port 4328` 提供 dist。
// 用 PLAYWRIGHT_MODULE=<playwright-core 绝对路径> STRESS_PREPARATION=1 RUN_LABEL=after-final 运行本脚本。
// NOTIFICATION_IDLE_MS=90000 验证稳定通知跨健康有效期和连接轮换。
// EMPTY_PREPARED=1 PREPARE_TRANSITION=1 验证空主会话 ready→preparing→ready；VIEWPORT_WIDTH 指定桌面宽度。
// 写请求仅在本地记录并使验收失败，不会向真实后端发送聊天消息。
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "node:http";

const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright-core");
const here = dirname(fileURLToPath(import.meta.url));
const label = process.env.RUN_LABEL || "before";
assert.match(label, /^[a-z0-9-]+$/);
const out = resolve(here, `../../../../output/playwright/workspace-chat/${label}`);
const base = process.env.PREVIEW_URL || "http://127.0.0.1:4328";
const chrome = process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const stressRunning = process.env.STRESS_RUNNING === "1";
const panelThreads = process.env.PANEL_THREADS === "1";
const threadInput = process.env.THREAD_INPUT === "1";
const stressPreparation = process.env.STRESS_PREPARATION === "1";
const emptyPrepared = process.env.EMPTY_PREPARED === "1";
const prepareTransition = process.env.PREPARE_TRANSITION === "1";
const viewportWidth = Number(process.env.VIEWPORT_WIDTH || 1440);
assert([1024, 1440, 1920, 2300].includes(viewportWidth));
let preparationReads = 0;
let preparationPhase = "ready";
let staleHealth = false;
let environmentReads = 0;
const notificationIdleMs = Number(process.env.NOTIFICATION_IDLE_MS || 0);
let stateConnections = 0;
let stateHeartbeats = 0;
let healthRevision = 1;
const stateStreams = new Set();
const notificationServer = createServer((request, response) => {
  if (request.url === "/chat-events") {
    response.writeHead(200, { "Content-Type": "text/event-stream", "Access-Control-Allow-Origin": new URL(base).origin, "Access-Control-Allow-Credentials": "true" });
    const publishUsage = () => {
      const usage = nextUsage();
      const event = { id: `fixture-event-${++eventCursor}`, cursor: eventCursor, turnId: "fixture-turn", type: "agent.acp", occurredAt: new Date().toISOString(), data: { kind: "usage", contextUsage: usage } };
      report.usageSamples.push({ source: "sse", tokens: usage.usedTokens, cursor: eventCursor });
      response.write(`data: ${JSON.stringify({ payload: event })}\n\n`);
    };
    publishUsage();
    // 真实订阅持续在线；立即 EOF 会反复重连，让多标签夹具产生虚假的刷新风暴。
    const heartbeat = setInterval(publishUsage, 5000);
    response.on("close", () => clearInterval(heartbeat));
    return;
  }
  stateConnections++;
  stateStreams.add(response);
  response.writeHead(200, { "Content-Type": "text/event-stream", "Access-Control-Allow-Origin": new URL(base).origin, "Access-Control-Allow-Credentials": "true" });
  const frame = { eventId: "health-checkpoint", type: "state.ready", resourceId: "", revision: "1", payload: { modes: { "environment.personal": "notification" }, versions: { "environment.personal": "1" } } };
  response.write(`id: health-checkpoint\nevent: state.ready\ndata: ${JSON.stringify(frame)}\n\n`);
  const heartbeat = setInterval(() => { stateHeartbeats++; response.write(": keep-alive\n\n"); }, 10_000);
  response.on("close", () => { clearInterval(heartbeat); stateStreams.delete(response); });
});
await new Promise(resolve => notificationServer.listen(0, "127.0.0.1", resolve));
const stamp = "2026-10-26T00:00:00Z";
let usageRevision = 0;
let eventCursor = 0;
const nextUsage = () => ({ ...detail.contextUsage, usedTokens: 60000 + ++usageRevision });
const mainIdentity = emptyPrepared ? "chat-prepared-fixture" : "fixture-main";
const project = { id: "fixture-project", userId: "fixture-user", workspaceId: "fixture-workspace", name: "Fixture Project", kind: "project", mainConversationId: mainIdentity, rootPath: "/workspace/projects/fixture", revision: 1, archived: false, createdAt: stamp, updatedAt: stamp };
const conversation = { id: mainIdentity, userId: "fixture-user", workspaceId: "fixture-workspace", projectId: project.id, type: "agent_session", runtimeId: "pi", title: "持续输入验收", createdAt: stamp, updatedAt: stamp };
const detail = { conversation, messages: [
  { id: "fixture-user-message", conversationId: conversation.id, role: "user", text: "已有项目会话", createdAt: stamp },
  { id: "fixture-assistant-message", conversationId: conversation.id, role: "assistant", text: "请继续输入。", createdAt: stamp },
], turns: [], events: [], contextUsage: { usedTokens: 60000, capacityTokens: 258000, estimated: false, observedAt: stamp, breakdownStatus: "available", breakdownObservedAt: stamp, breakdownUsedTokens: 60000, breakdownEstimated: true, breakdown: [{ category: "system_prompt", tokens: 10000 }, { category: "messages", tokens: 50000 }] } };
if (emptyPrepared) detail.messages = [];
const thread = { id: "fixture-thread", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: conversation.id, title: "Thread 输入验收", name: "fixture-thread", objective: "连续输入并保持独立草稿", state: "active", reviewStatus: "pending", revision: 1, activeTurnCount: 0, rootPath: "/workspace/threads/fixture", repositories: [], context: { project, memories: [] }, createdAt: stamp, updatedAt: stamp };
const threadDetail = { ...detail, conversation: { ...conversation, id: thread.id, threadId: thread.id, parentConversationId: conversation.id, title: thread.title }, messages: detail.messages.map(message => ({ ...message, id: `thread-${message.id}`, conversationId: thread.id })) };
const ready = { state: "ready", resources: [{ id: "environment", kind: "environment", name: "Environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "Workspace", state: "ready" }] };
const fixtureTurn = { id: "fixture-turn", conversationId: conversation.id, workspaceId: conversation.workspaceId, userId: conversation.userId, messageId: "fixture-user-message", personalMemorySnapshotId: "fixture-memory", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "running", revision: 1, nextEventSequence: 2, createdAt: stamp, updatedAt: stamp };
const workbenchScope = { key: `${project.workspaceId}:${project.id}:${conversation.id}`, workspaceId: project.workspaceId, projectId: project.id, parentConversationId: conversation.id, runtimeGeneration: 1 };
const workbenchSnapshot = { schemaVersion: 1, scope: workbenchScope, watermark: 0, sourceCursor: 0, observedAt: stamp, stale: false, threads: [], workItems: [], capacity: { known: false, limit: 0, live: 0, busy: 0, starting: 0, waiting: 0, available: 0, projectBusy: 0, projectQueued: 0, source: "unknown", observedAt: stamp }, analytics: { from: null, to: null, observedAt: stamp, cost: { currency: "USD", status: "unknown", knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" }, acceptedCost: { currency: "USD", status: "unknown", knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" }, tokens: { inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, status: "unknown" }, cycle: Object.fromEntries(["queued", "executing", "blocked", "awaitingReview"].map(key => [key, { milliseconds: 0, openSince: [], unknownIntervals: 0, status: "known" }])), threads: [] } };

function fixture(path, url) {
  if (path === "/api/v1/chat/project-threads" || path === "/api/v1/git-connector/list-available" || path === "/api/v1/user-git-credential/status" || path === "/api/v1/user-llm-credential/status") return [];
  if (threadInput && path === "/api/v1/chat/project-thread") return thread;
  if (threadInput && path === "/api/v1/chat/conversation-get" && url.searchParams.get("conversationId") === thread.id) return threadDetail;
  if (threadInput && path === "/api/v1/chat/project-workbench-snapshot") return { ...workbenchSnapshot, threads: [thread] };
  if (path === "/api/v1/auth/me") return { userId: "fixture-user", displayName: "Fixture User", isAdmin: false, platformRole: "member", workspaceMemberships: [{ workspaceId: "fixture-workspace", workspaceName: "Fixture Workspace", role: "workspace_member" }], organizations: [], organizationMemberships: [] };
  if (path === "/api/v1/account/profile-get") return { userId: "fixture-user", displayName: "Fixture User", timezone: "Asia/Shanghai", language: "zh-CN", theme: "light", revision: 1, userRevision: 1, updatedAt: stamp };
  if (path === "/api/v1/account/onboarding-get") return { version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: false };
  if (path === "/api/v1/account/onboarding-hidden-connectors") return { ids: [] };
  if (path === "/api/v1/development-environment/list") { environmentReads++; return [{ id: "fixture-dev", ownerId: "fixture-user", name: "Fixture Environment", size: "standard", status: "running", desiredState: "running", ready: true, generation: 1, managedServices: [{ id: "workspace-api", displayName: "会话服务", port: 8080, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date(Date.now() - (staleHealth ? 60000 : 0)).toISOString() } }], createdAt: stamp, updatedAt: stamp }]; }
  if (path === "/api/v1/chat/projects") return [project];
  if (path === "/api/v1/chat/conversation-get") {
    const usage = nextUsage();
    const status = Math.floor(usageRevision / 4) % 2 === 0 ? "succeeded" : "running";
    return { ...detail, contextUsage: usage, ...(stressRunning ? { conversation: { ...conversation, runningTurnCount: status === "running" ? 1 : 0 }, turns: [{ ...fixtureTurn, status, revision: usageRevision }] } : {}) };
  }
  if (path === "/api/v1/chat/conversation-preparation") return preparationPhase === "preparing" ? { state: "preparing", resources: [ready.resources[0], { ...ready.resources[1], state: "running" }] } : ready;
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

const browser = await chromium.launch({ executablePath: chrome, headless: true });
const page = await browser.newPage({ viewport: { width: viewportWidth, height: 900 }, colorScheme: "light", reducedMotion: "reduce" });
const report = { url: `${base}/w/${project.workspaceId}/chat?mode=agent&project=${project.id}&conversation=${conversation.id}${threadInput ? "&panel=threads&thread=fixture-thread&threadView=chat" : panelThreads ? "&panel=threads" : ""}`, stressRunning, panelThreads, threadInput, stressPreparation, emptyPrepared, prepareTransition, viewportWidth, requests: [], usageSamples: [], mockedSends: [], rejectedWrites: [], pageErrors: [], input: [], sendStates: [], ime: [], layouts: [], context: {}, failures: [] };
await mkdir(out, { recursive: true });
page.on("pageerror", error => report.pageErrors.push(error.message));
await page.route("**/*", async route => {
  if (route.request().method() === "GET") return route.continue();
  report.rejectedWrites.push(`${route.request().method()} ${new URL(route.request().url()).pathname}`);
  return route.abort();
});
await page.route("**/api/v1/**", async route => {
  const request = route.request();
  const url = new URL(request.url());
  report.requests.push(`${request.method()} ${url.pathname}`);
  if (url.pathname === "/api/v1/console/state-events") return route.continue({ url: `http://127.0.0.1:${notificationServer.address().port}/state-events` });
  if (request.method() === "GET" && url.pathname === "/api/v1/chat/events") {
    return route.continue({ url: `http://127.0.0.1:${notificationServer.address().port}/chat-events` });
  }
  if (request.method() === "POST" && url.pathname === "/api/v1/chat/send") {
    const body = request.postDataJSON();
    report.mockedSends.push(body);
    return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ code: "ok", info: "", data: { ...detail, messages: [...detail.messages, { id: "fixture-new-message", conversationId: conversation.id, role: "user", text: body.text, createdAt: new Date().toISOString() }] } }) });
  }
  if (request.method() !== "GET") {
    report.rejectedWrites.push(`${request.method()} ${url.pathname}`);
    return route.fulfill({ status: 405, contentType: "application/json", body: JSON.stringify({ code: "fixture.read_only", info: "Writes are blocked", data: null }) });
  }
  if (url.pathname === "/api/v1/chat/conversation-preparation" && ++preparationReads > 1 && stressPreparation) await new Promise(resolve => setTimeout(resolve, 650));
  const data = fixture(url.pathname, url);
  if (url.pathname === "/api/v1/chat/conversation-get") report.usageSamples.push({ source: "snapshot", tokens: data.contextUsage.usedTokens });
  return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ code: "ok", info: "", data, ...(Array.isArray(data) ? { total: data.length } : {}) }) });
});

if (panelThreads && !threadInput) {
  await page.getByRole("dialog", { name: `${project.name} 的 Threads` }).waitFor();
  await page.keyboard.press("Escape");
}
const target = page.getByRole("tabpanel", { name: threadInput ? thread.title : "主会话", exact: true });
const input = target.getByRole("textbox", { name: "描述要完成的工作", includeHidden: true });
async function inputState(label) {
  if (!await input.count()) {
    const value = await page.evaluate(() => ({ exists: false, focused: false, activeTag: document.activeElement?.tagName, activeLabel: document.activeElement?.getAttribute("aria-label"), text: "", caret: null, selectionAnchor: window.getSelection()?.anchorNode?.nodeName, selectionInside: false, rangeCount: window.getSelection()?.rangeCount }));
    report.input.push({ label, ...value });
    return value;
  }
  const value = await input.evaluate(element => {
    const selected = window.getSelection();
    const active = document.activeElement;
    if (!element.dataset.fixtureIdentity) element.dataset.fixtureIdentity = crypto.randomUUID();
    return { exists: true, identity: element.dataset.fixtureIdentity, focused: active === element || element.contains(active), activeTag: active?.tagName, activeLabel: active?.getAttribute("aria-label"), text: element.textContent ?? "", caret: selected && element.contains(selected.anchorNode) ? selected.anchorOffset : null, selectionAnchor: selected?.anchorNode?.nodeName, selectionInside: Boolean(selected && element.contains(selected.anchorNode)), rangeCount: selected?.rangeCount, tag: element.tagName, editable: element.getAttribute("contenteditable"), html: element.outerHTML.slice(0, 400) };
  });
  report.input.push({ label, ...value });
  return value;
}
async function sendState(label) {
  const button = target.getByRole("button", { name: /^(发送给助手|开始执行)$/, includeHidden: true });
  const exists = Boolean(await button.count());
  const value = { label, exists, disabled: exists ? await button.isDisabled() : null };
  report.sendStates.push(value);
  return value;
}
async function capture(name) { await page.screenshot({ path: resolve(out, `${name}.png`), fullPage: true }); }
async function recheckHealth() {
  const before = environmentReads;
  if (process.env.HEALTH_RECHECK_MODE === "poll") await page.waitForTimeout(5600);
  else {
    const frame = { eventId: `health-change-${++healthRevision}`, type: "state.changed", resourceId: "fixture-dev", revision: String(healthRevision), payload: { topic: "environment.personal", workspaceId: project.workspaceId } };
    for (const stream of stateStreams) stream.write(`id: ${frame.eventId}\nevent: state.changed\ndata: ${JSON.stringify(frame)}\n\n`);
  }
  for (let attempt = 0; attempt < 40 && environmentReads <= before; attempt++) await page.waitForTimeout(50);
  assert(environmentReads > before, "Controlled health recheck was not observed");
  await page.waitForTimeout(150);
}
async function recheckPreparation(phase) {
  const before = preparationReads;
  preparationPhase = phase;
  await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
  for (let attempt = 0; attempt < 40 && preparationReads <= before; attempt++) await page.waitForTimeout(50);
  assert(preparationReads > before, "Controlled preparation recheck was not observed");
  await page.waitForTimeout(150);
}
try {
  await page.goto(report.url, { waitUntil: "domcontentloaded" });
  await input.waitFor({timeout: 20000});
  await input.click();
  await page.keyboard.insertText("abc");
  const initial = await inputState("initial");
  assert(initial.focused && initial.selectionInside && initial.editable === "true" && initial.text === "abc", "Initial editor must accept text and retain selection");
  const initiallySendable = await sendState("initial-ready");
  assert(initiallySendable.exists && !initiallySendable.disabled, "Initial ready composer must be able to send");
  assert.equal(await input.evaluate(element => Boolean(element.closest("[inert], [hidden]"))), false);
  if (prepareTransition) {
    await recheckPreparation("preparing");
    const preparing = await inputState("preparation-preparing");
    assert(preparing.focused && preparing.identity === initial.identity && preparing.selectionInside, "Preparing lost the existing draft focus or selection");
    const blockedSend = await sendState("preparing");
    assert(blockedSend.exists && blockedSend.disabled, "Preparing admitted send");
    report.executionBlocked = await target.getByRole("button", { name: /^(发送给助手|开始执行)$/, includeHidden: true }).evaluate(element => Boolean(element.closest("[inert]")));
    assert(report.executionBlocked, "Preparing exposed execution controls");
    await page.keyboard.type(" AFTER_PREPARING");
    const continued = await inputState("preparing-continued");
    assert(continued.focused && continued.text === "abc AFTER_PREPARING", "Preparing prevented continuous input");
    await page.keyboard.press("Enter");
    await capture("preparation-draft-only");
    await recheckPreparation("ready");
    const restored = await inputState("preparation-ready");
    assert(restored.focused && restored.identity === initial.identity && restored.text === continued.text && restored.caret === continued.caret, "Preparation recovery changed the draft or focus");
    const recoveredSend = await sendState("recovered");
    assert(recoveredSend.exists && !recoveredSend.disabled, "Preparation recovery did not restore explicit send");
    await capture("preparation-recovered");
  } else if (notificationIdleMs) {
    for (let elapsed = 0; elapsed < notificationIdleMs; elapsed += 10_000) {
      await page.waitForTimeout(10_000);
      await page.keyboard.type("x");
      const state = await inputState(`notification-idle-${elapsed + 10_000}`);
      const send = await sendState(`notification-idle-${elapsed + 10_000}`);
      if (!state.focused || state.identity !== initial.identity || !send.exists || send.disabled) report.failures.push(`Healthy notification idle lost readiness at ${elapsed + 10_000}ms`);
    }
    report.environmentReads = environmentReads;
    report.stateConnections = stateConnections;
    report.stateHeartbeats = stateHeartbeats;
    if (stateConnections < 2 || stateHeartbeats < Math.floor(notificationIdleMs / 15_000)) report.failures.push("Stable stream/normal rotation was not observed");
    if (environmentReads > 10 || environmentReads < 3) report.failures.push(`Health freshness reads were not bounded: ${environmentReads}`);
    await capture("notification-idle");
  } else {
  // A fresh timestamp under the identical query-refetch event is the control.
  await recheckHealth();
  const control = await inputState("fresh-health-control");
  assert(control.focused && control.identity === initial.identity, "Fresh control already lost focus");
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Input.imeSetComposition", { text: "中文", selectionStart: 2, selectionEnd: 2 });
  const composing = await inputState("composition-before-stale");
  staleHealth = true;
  await recheckHealth();
  const stale = await inputState("healthy-but-stale-refetch");
  report.environmentReads = environmentReads;
  report.boundary = await page.locator(`[data-fixture-identity="${initial.identity}"]`).evaluate(element => ({isConnected: element.isConnected, hidden: Boolean(element.closest("[hidden]")), inert: Boolean(element.closest("[inert]")), active: document.activeElement?.outerHTML.slice(0,300)}));
  if (!stale.exists || stale.identity !== initial.identity || !stale.focused) report.failures.push(`Healthy stale timestamp interrupted typing: ${JSON.stringify(stale)}`);
  if (stale.text !== composing.text || stale.caret !== composing.caret) report.failures.push("Health recheck changed the composing text or selection");
  await cdp.send("Input.insertText", { text: "中文" });
  report.ime.push(composing, await inputState("composition-committed"));
  await page.keyboard.insertText(" AFTER_STALE");
  const after = await inputState("after-stale-keyboard");
  if (!after.text.includes("AFTER_STALE")) report.failures.push("The next keystrokes were lost after a healthy-but-stale response");
  await page.keyboard.press("Enter");
  if (report.mockedSends.length) report.failures.push("Rechecking admitted a send");
  await capture("healthy-stale-interruption");
  staleHealth = false;
  await recheckHealth();
  const recovered = await inputState("health-recovered");
  if (recovered.identity !== initial.identity || !recovered.focused) report.failures.push(`Existing input did not retain focus on recovery: ${JSON.stringify(recovered)}`);
  if (recovered.text !== after.text || recovered.caret !== after.caret) report.failures.push("Recovery changed the draft or caret");
  if (report.mockedSends.length) report.failures.push("Recovery automatically sent the draft");
  for (const width of [1024, 1440, 1920, 2300]) {
    await page.setViewportSize({ width, height: 900 });
    report.layouts.push(await page.evaluate(() => ({ width: innerWidth, overflow: document.documentElement.scrollWidth > innerWidth })));
  }
  if (report.layouts.some(value => value.overflow)) report.failures.push("Desktop layout overflow");
  }
  report.layouts.push(await page.evaluate(() => ({ width: innerWidth, overflow: document.documentElement.scrollWidth > innerWidth })));
  assert(report.layouts.every(value => !value.overflow), "Desktop layout overflow");
} catch (error) {
  report.failures.push(String(error));
  await capture("failure").catch(() => {});
} finally {
  await writeFile(resolve(out, "report.json"), JSON.stringify(report, null, 2));
  await browser.close();
  notificationServer.closeAllConnections();
  if (notificationServer.listening) await new Promise(resolve => notificationServer.close(resolve));
}
assert(report.rejectedWrites.every(value => stressRunning && /^POST \/api\/v1\/observability\/task-(context|content)$/.test(value)), `Unexpected writes: ${report.rejectedWrites.join(", ")}`);
assert.equal(report.pageErrors.length, 0, `Page errors: ${report.pageErrors.join("; ")}`);
assert.equal(report.mockedSends.length, 0, "No draft may be sent during this regression");
assert.equal(report.failures.length, 0, `Browser regression failures: ${report.failures.join("; ")}`);
console.log(`WorkspaceChatPage browser regression passed: ${resolve(out, "report.json")}`);

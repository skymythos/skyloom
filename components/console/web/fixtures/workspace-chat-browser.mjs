// 正式 WorkspaceChatPage 的 production build 浏览器回归，全部 API 使用隔离夹具。
// 构建后通过 `pnpm exec vite preview --host 127.0.0.1 --port 4328` 提供 dist。
// 用 PLAYWRIGHT_MODULE=<playwright-core 绝对路径> STRESS_PREPARATION=1 RUN_LABEL=after-final 运行本脚本。
// SEND_PROBE=1 只用于单独诊断发送后续写，默认不执行发送。
// 所有 API 写请求都会被拒绝，不会向真实后端发送聊天消息。
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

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

const browser = await chromium.launch({ executablePath: chrome, headless: true });
const page = await browser.newPage({ viewport: { width: 1440, height: 900 }, colorScheme: "light", reducedMotion: "reduce" });
const report = { url: `${base}/w/${project.workspaceId}/chat?mode=agent&project=${project.id}&conversation=${conversation.id}${threadInput ? "&panel=threads&thread=fixture-thread&threadView=chat" : panelThreads ? "&panel=threads" : "&thread=fixture-thread"}`, stressRunning, panelThreads, threadInput, stressPreparation, sendProbe, requests: [], usageSamples: [], mockedSends: [], rejectedWrites: [], pageErrors: [], input: [], sendStates: [], ime: [], layouts: [], context: {}, failures: [] };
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
  if (request.method() === "GET" && url.pathname === "/api/v1/chat/events") {
    const usage = nextUsage();
    const event = { id: `fixture-event-${++eventCursor}`, cursor: eventCursor, turnId: "fixture-turn", type: "agent.acp", occurredAt: new Date().toISOString(), data: { kind: "usage", contextUsage: usage } };
    report.usageSamples.push({ source: "sse", tokens: usage.usedTokens, cursor: eventCursor });
    return route.fulfill({ status: 200, contentType: "text/event-stream", body: `data: ${JSON.stringify({ payload: event })}\n\n` });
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
  return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ code: "ok", info: "", data }) });
});

const target = threadInput ? page.getByRole("region", { name: `${project.name} 的 Threads` }) : page;
const input = target.getByRole("textbox", { name: "描述要完成的工作" });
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
  const button = target.getByRole("button", { name: /^(发送给助手|开始执行)$/ });
  const exists = Boolean(await button.count());
  const value = { label, exists, disabled: exists ? await button.isDisabled() : null };
  report.sendStates.push(value);
  return value;
}
async function capture(name) { await page.screenshot({ path: resolve(out, `${name}.png`), fullPage: true }); }
try {
  await page.goto(report.url, { waitUntil: "domcontentloaded" });
  await input.waitFor({ timeout: 20000 });
  if (threadInput) {
    const inputs = page.getByRole("textbox", { name: "描述要完成的工作" });
    assert.equal(await inputs.count(), 2);
    await inputs.nth(0).click();
    await page.keyboard.type("main draft");
  }
  await input.click();
  const initial = await inputState("initial");
  const draft = "continuous typing";
  for (const [index, char] of [...draft].entries()) {
    await page.keyboard.insertText(char);
    const state = await inputState(`char:${char}`);
    if (state.identity !== initial.identity || !state.focused) report.failures.push(`Input identity/focus changed at ${char}: ${JSON.stringify(state)}`);
    if (index === 2 && stressPreparation) {
      const beforeCheck = await sendState("before-preparation-refetch");
      if (!beforeCheck.exists || beforeCheck.disabled) report.failures.push(`Send unavailable before preparation refetch: ${JSON.stringify(beforeCheck)}`);
      await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
      await page.getByText("准备中", { exact: true }).waitFor({ timeout: 500 });
      const refetching = await inputState("preparation-refetching");
      if (refetching.identity !== initial.identity || !refetching.focused) report.failures.push(`Preparation refetch interrupted input: ${JSON.stringify(refetching)}`);
      const duringCheck = await sendState("during-preparation-refetch");
      if (!duringCheck.exists || !duringCheck.disabled) report.failures.push(`Send remained available during preparation refetch: ${JSON.stringify(duringCheck)}`);
      await page.getByText("准备中", { exact: true }).waitFor({ state: "hidden", timeout: 1500 });
      const rechecked = await inputState("preparation-ready-again");
      if (rechecked.identity !== initial.identity || !rechecked.focused) report.failures.push(`Preparation recovery did not retain input: ${JSON.stringify(rechecked)}`);
      const afterCheck = await sendState("after-preparation-refetch");
      if (!afterCheck.exists || afterCheck.disabled) report.failures.push(`Send unavailable after preparation recovery: ${JSON.stringify(afterCheck)}`);
    }
    await page.waitForTimeout(450);
  }
  const typed = await inputState("typed");
  if (!typed.text.includes(draft)) report.failures.push(`Draft interrupted: ${JSON.stringify(typed)}`);
  await page.keyboard.type(" fast keyboard sequence", { delay: 0 });
  const fastTyped = await inputState("fast-keyboard-type");
  if (fastTyped.identity !== initial.identity || !fastTyped.focused || !fastTyped.text.includes("fast keyboard sequence")) report.failures.push(`Fast keyboard typing interrupted: ${JSON.stringify(fastTyped)}`);
  await page.waitForTimeout(5600);
  const afterPoll = await inputState("after-5s-poll");
  if (afterPoll.identity !== initial.identity || !afterPoll.focused || !afterPoll.text.includes(draft)) report.failures.push(`Polling interrupted draft: ${JSON.stringify(afterPoll)}`);
  const cdp = await page.context().newCDPSession(page);
  try {
    await cdp.send("Input.imeSetComposition", { text: "中文", selectionStart: 2, selectionEnd: 2 });
    report.ime.push(await inputState("composing"));
    await page.waitForTimeout(5600);
    const composingAfterPoll = await inputState("composing-after-5s-poll");
    report.ime.push(composingAfterPoll);
    if (composingAfterPoll.identity !== initial.identity || !composingAfterPoll.focused) report.failures.push(`Polling interrupted composition: ${JSON.stringify(composingAfterPoll)}`);
    await cdp.send("Input.insertText", { text: "中文" });
    await cdp.send("Input.imeSetComposition", { text: "", selectionStart: 0, selectionEnd: 0 });
    const composed = await inputState("composed");
    report.ime.push(composed);
    if (composed.identity !== initial.identity || !composed.focused || !composed.text.includes("中文")) report.failures.push(`IME interrupted: ${JSON.stringify(composed)}`);
  } catch (error) { report.failures.push(`IME CDP failed: ${String(error)}`); }
  const trigger = target.getByRole("button", { name: "上下文使用详情" });
  let hasContext = false;
  try {
    await trigger.waitFor({ timeout: 3000 });
    hasContext = true;
    report.context.percent = await trigger.innerText();
    if (!report.context.percent.includes("23%")) report.failures.push(`Context percent: ${report.context.percent}`);
    await trigger.click();
    const dialog = page.getByRole("dialog", { name: "上下文窗口" });
    await dialog.waitFor();
    report.context.details = await dialog.innerText();
    if (!/60,\d+ \/ 258,000/.test(report.context.details)) report.failures.push(`Context details: ${report.context.details}`);
    await page.keyboard.press("Escape");
  } catch (error) { report.failures.push(`Context: ${String(error)}`); }
  // 发送后的续写只供单独诊断；本回归默认只检查输入中的焦点与 Context。
  if (sendProbe && !stressRunning && !stressPreparation) {
    await capture("before-send");
    const send = page.getByRole("button", { name: /^(发送给助手|开始执行)$/ });
    await send.click();
    await page.waitForTimeout(250);
    const afterSend = await inputState("after-send");
    await page.keyboard.type("follow up", { delay: 0 });
    const continued = await inputState("after-send-keyboard-type");
    if (!report.mockedSends.length) report.failures.push("Send was not called through the mocked API");
    if (!continued.text.includes("follow up")) report.failures.push(`Typing after send was lost: ${JSON.stringify({ afterSend, continued })}`);
    await capture("after-send");
  }
  for (const [width, height] of [[1024, 900], [1440, 900], [1920, 900], [2300, 900], [1440, 600], [1440, 400]]) {
    await page.setViewportSize({ width, height });
    const geometry = await input.evaluate(element => {
      const rect = element.getBoundingClientRect();
      const form = element.closest('form[data-slot="conversation-composer"]');
      const formRect = form?.getBoundingClientRect();
      const style = getComputedStyle(element);
      return { viewport: { width: innerWidth, height: innerHeight }, document: { width: document.documentElement.scrollWidth, height: document.documentElement.scrollHeight }, input: { left: rect.left, top: rect.top, right: rect.right, bottom: rect.bottom, width: rect.width, height: rect.height }, form: formRect && { left: formRect.left, top: formRect.top, right: formRect.right, bottom: formRect.bottom }, style: { overflowX: style.overflowX, overflowY: style.overflowY, fontSize: style.fontSize, lineHeight: style.lineHeight } };
    });
    report.layouts.push(geometry);
    if (geometry.document.width > width + 1 || geometry.input.left < 0 || geometry.input.right > width || geometry.input.bottom > height || geometry.form?.bottom > height) report.failures.push(`Layout ${width}x${height}: ${JSON.stringify(geometry)}`);
    await capture(`project-main-${width}x${height}`);
    if (hasContext) {
      await trigger.click();
      const contextGeometry = await page.getByRole("dialog", { name: "上下文窗口" }).evaluate(element => {
        const rect = element.getBoundingClientRect();
        const style = getComputedStyle(element);
        return { left: rect.left, top: rect.top, right: rect.right, bottom: rect.bottom, width: rect.width, height: rect.height, overflowY: style.overflowY, position: style.position };
      });
      geometry.context = contextGeometry;
      if (contextGeometry.left < 0 || contextGeometry.top < 0 || contextGeometry.right > width || contextGeometry.bottom > height) report.failures.push(`Context layout ${width}x${height}: ${JSON.stringify(contextGeometry)}`);
      await capture(`project-main-context-${width}x${height}`);
      await page.keyboard.press("Escape");
    }
  }
} catch (error) {
  report.failures.push(String(error));
  await capture("failure").catch(() => {});
} finally {
  await writeFile(resolve(out, "report.json"), JSON.stringify(report, null, 2));
  await browser.close();
}
assert(report.rejectedWrites.every(value => stressRunning && /^POST \/api\/v1\/observability\/task-(context|content)$/.test(value)), `Unexpected writes: ${report.rejectedWrites.join(", ")}`);
assert.equal(report.pageErrors.length, 0, `Page errors: ${report.pageErrors.join("; ")}`);
assert.equal(report.failures.length, 0, `Browser regression failures: ${report.failures.join("; ")}`);
console.log(`WorkspaceChatPage browser regression passed: ${resolve(out, "report.json")}`);

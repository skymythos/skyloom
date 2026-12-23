// 正式 WorkspaceChatPage 的 production build 浏览器回归，全部 API 使用隔离夹具。
// 构建后通过 `pnpm exec vite preview --host 127.0.0.1 --port 4328` 提供 dist。
// 用 PLAYWRIGHT_MODULE=<playwright-core 绝对路径> STRESS_PREPARATION=1 RUN_LABEL=after-final 运行本脚本。
// SEND_PROBE=1 只用于单独诊断发送后续写，默认不执行发送。
// 所有 API 写请求都会被拒绝，不会向真实后端发送聊天消息。
import assert from "node:assert/strict";
import { mkdir, writeFile, readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { createHash } from "node:crypto";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright-core");
const here = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const label = process.env.RUN_LABEL || "before";
assert.match(label, /^[a-z0-9-]+$/);
const isLong = process.env.CASE === "long";
const marker = "SYNTHETIC-LONG-TAIL-79";
const out = resolve(here, `../../../../output/verification/tdesign-non-task/routes${isLong ? "-long" : ""}/${process.env.THREAD_INPUT === "1" ? "thread" : "workspace"}`);
const base = process.env.PREVIEW_URL || "http://127.0.0.1:4328";
const chrome = process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const stressRunning = process.env.STRESS_RUNNING === "1";
const panelThreads = process.env.PANEL_THREADS === "1";
const threadInput = process.env.THREAD_INPUT === "1";
const stressPreparation = process.env.STRESS_PREPARATION === "1";
const sendProbe = process.env.SEND_PROBE === "1";
let preparationReads = 0;
const raw = await readFile(process.env.MODEL_UI_FILE, "utf8");
const uiCandidate = JSON.parse(raw);
if (isLong) uiCandidate.spec.root.find(item => item.component === "Summary").props.text = "x".repeat(6000) + marker;
const candidateJson = JSON.stringify(uiCandidate);
if (isLong) { assert.ok(Buffer.byteLength(candidateJson) > 4096); assert.ok(!candidateJson.slice(0, 4096).includes(marker)); }
const stamp = "2026-10-26T00:00:00Z";
let usageRevision = 0;
let eventCursor = 0;
const nextUsage = () => ({ ...detail.contextUsage, usedTokens: 60000 + ++usageRevision });
const project = { id: "fixture-project", userId: "fixture-user", workspaceId: "fixture-workspace", name: "Fixture Project", kind: "project", mainConversationId: "fixture-main", rootPath: "/workspace/projects/fixture", revision: 1, archived: false, createdAt: stamp, updatedAt: stamp };
const conversation = { id: "fixture-main", userId: "fixture-user", workspaceId: "fixture-workspace", projectId: project.id, type: "agent_session", runtimeId: "pi", title: "持续输入验收", createdAt: stamp, updatedAt: stamp };
const detail = { conversation, messages: [
  { id: "fixture-user-message", conversationId: conversation.id, role: "user", text: "已有项目会话", createdAt: stamp },
  { id: "fixture-assistant-message", conversationId: conversation.id, role: "assistant", turnId: "ui-turn", text: "请继续输入。", createdAt: stamp },
], turns: [{ id: "ui-turn", messageId: "fixture-user-message", status: "succeeded" }], events: [{ cursor: 1, sequence: 1, turnId: "ui-turn", type: "agent.acp", occurredAt: stamp, data: { kind: "tool", toolId: "ui-call", title: "模型完整工具结果", status: "completed", data: { content: isLong ? candidateJson.slice(0, 4096) : "预览".repeat(2500), truncated: true, uiArtifact: uiCandidate } } }], contextUsage: { usedTokens: 60000, capacityTokens: 258000, estimated: false, observedAt: stamp, breakdownStatus: "available", breakdownObservedAt: stamp, breakdownUsedTokens: 60000, breakdownEstimated: true, breakdown: [{ category: "system_prompt", tokens: 10000 }, { category: "messages", tokens: 50000 }] } };
if (isLong) detail.events.push(detail.events[0]);
const thread = { id: "fixture-thread", workspaceId: project.workspaceId, projectId: project.id, parentConversationId: conversation.id, title: "Thread 输入验收", name: "fixture-thread", objective: "连续输入并保持独立草稿", state: "active", reviewStatus: "pending", revision: 1, activeTurnCount: 0, rootPath: "/workspace/threads/fixture", repositories: [], context: { project, memories: [] }, createdAt: stamp, updatedAt: stamp };
const threadDetail = { ...detail, conversation: { ...conversation, id: thread.id, threadId: thread.id, parentConversationId: conversation.id, title: thread.title }, messages: detail.messages.map(message => ({ ...message, conversationId: thread.id })) };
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

const width = Number(process.env.VIEWPORT_WIDTH || 1440);
assert.ok([1024, 1440, 1920].includes(width));
const browser = await chromium.launch({ executablePath: chrome, headless: true });
const page = await browser.newPage({ viewport: { width, height: 900 }, colorScheme: "light", reducedMotion: "reduce" });
const report = { case: isLong ? "synthetic-long" : "model-output", sourceSha256: createHash("sha256").update(raw).digest("hex"), candidateSha256: createHash("sha256").update(candidateJson).digest("hex"), candidateBytes: Buffer.byteLength(candidateJson), url: `${base}/w/${project.workspaceId}/chat?mode=agent&project=${project.id}&conversation=${conversation.id}${threadInput ? "&panel=threads&thread=fixture-thread&threadView=chat" : panelThreads ? "&panel=threads" : "&thread=fixture-thread"}`, stressRunning, panelThreads, threadInput, stressPreparation, sendProbe, requests: [], usageSamples: [], mockedSends: [], rejectedWrites: [], pageErrors: [], input: [], sendStates: [], ime: [], layouts: [], context: {}, failures: [] };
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
  for (let reload = 0; reload < 2; reload++) {
    await page.goto(report.url, { waitUntil: "domcontentloaded" });
    const tool = target.getByRole("button", { name: /模型完整工具结果/ });
    await tool.click({ timeout: 20000 });
    await target.getByTestId("generative-ui-artifact").waitFor();
    assert.equal(await target.getByTestId("generative-ui-artifact").count(), 1);
    assert.ok((await (threadInput ? target : page.locator("body")).innerText()).includes("79"));
    if (isLong) assert.ok((await target.getByTestId("generative-ui-artifact").innerText()).includes(marker));
    report.layouts.push({ reload, rendered: true, fixture: true, realBusinessE2E: false });
  }
  await capture(`model-ui-history-${width}`);
} catch (error) {
  report.failures.push(String(error));
  await capture("failure").catch(() => {});
} finally {
  await writeFile(resolve(out, `report-${width}.json`), JSON.stringify(report, null, 2));
  await browser.close();
}
assert(report.rejectedWrites.every(value => /^POST \/api\/v1\/observability\/task-(context|content)$/.test(value)), `Unexpected writes: ${report.rejectedWrites.join(", ")}`);
assert.equal(report.pageErrors.length, 0, `Page errors: ${report.pageErrors.join("; ")}`);
assert.equal(report.failures.length, 0, `Browser regression failures: ${report.failures.join("; ")}`);
console.log(`WorkspaceChatPage browser regression passed: ${resolve(out, `report-${width}.json`)}`);

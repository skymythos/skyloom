// 正式 production 页面与受控 HTTP 边界；不连接真实模型或写入业务环境。
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { spawn } from "node:child_process";

const { chromium } = createRequire(import.meta.url)(process.env.FUSION_PLAYWRIGHT_MODULE || "playwright-core");
const web = resolve(process.env.FUSION_VERIFY_WEB || process.cwd());
const evidence = resolve(process.env.FUSION_VERIFY_OUT || "../../../../../output/chat-message-reference");
const baseline = process.env.FUSION_REFERENCE_BASELINE === "1";
const port = Number(process.env.FUSION_VERIFY_PORT || 5239), base = `http://127.0.0.1:${port}`;
await mkdir(evidence, { recursive: true });
const stamp = "2026-11-03T02:00:00Z";
const project = { id: "project", userId: "fixture", workspaceId: "workspace", name: "引用验收项目", rootPath: "/workspace/projects/fixture", mainConversationId: "main", revision: 1, archived: false, createdAt: stamp, updatedAt: stamp };
const conversation = { id: "main", userId: "fixture", workspaceId: "workspace", projectId: project.id, projectRole: "main", type: "agent_session", runtimeId: "pi", title: "消息引用验收", createdAt: stamp, updatedAt: stamp };
const thread = { id: "thread", workspaceId: "workspace", projectId: project.id, parentConversationId: "main", title: "独立 Thread", name: "thread", objective: "独立引用与草稿", state: "active", reviewStatus: "pending", revision: 1, activeTurnCount: 0, rootPath: "/workspace/threads/fixture", repositories: [], context: { project, memories: [] }, createdAt: stamp, updatedAt: stamp };
const details = new Map(["main", "thread"].map(id => [id, {
  conversation: { ...conversation, id, ...(id === "thread" ? { threadId: id, parentConversationId: "main", projectRole: "discussion" } : {}) },
  messages: [
    { id: `${id}-user`, conversationId: id, role: "user", text: "请调整聊天字号，保留原有消息样式。", createdAt: stamp },
    { id: `${id}-assistant`, conversationId: id, role: "assistant", text: "默认使用 **13px**，提供标准和大字号。\n\n1. 阅读时先确认上下文边界与引用来源。\n2. 长回复需要在正文结束后提供可直达的操作按钮。\n\n| 选项 | 字号 |\n| --- | --- |\n| 小 | 13px |\n| 标准 | 14px |\n\n```ts\nconst size = 'small';\n```", createdAt: stamp },
  ], turns: [], events: [], contextUsage: { usedTokens: 1000, capacityTokens: 32000, estimated: true },
}]));
const longPolishPrompt = [
  "可以直接使用下面这版润色后的提示词：",
  "",
  "### 目标",
  "统计指定 Git 仓库在前一天（北京时间 UTC+8）范围内的所有代码提交，按作者汇总并输出结构化摘要。",
  "",
  "### 输入参数",
  "1. 仓库路径与目标分支名称",
  "2. 统计时间窗口（前一天 00:00:00 至 23:59:59 UTC+8）",
  "3. 可选的作者过滤列表",
  "",
  "### 输出要求",
  "1. 先列出总提交数与参与作者数量。",
  "2. 按作者分组列出每条提交：",
  "   - 提交哈希（前 8 位）",
  "   - 作者",
  "   - 提交时间",
  "   - 阅读代码变更后总结的「做了什么、尝试解决什么问题」，控制在 150 字以内",
  "3. 总结以代码实际变更（改动的文件与逻辑）为依据，而不是仅复述 commit message。",
  "",
  "### 约束",
  "- 只统计前一天（北京时间，UTC+8）范围内的提交，不包含范围之外的提交。",
  "- 时间边界判断与展示均以北京时间为准。",
  "- 不臆造提交内容或意图；若从变更中无法判断动机，如实说明「变更中未体现明确意图」。",
  "- 不额外提出改进建议、不执行任何代码修改或仓库写操作。",
].join("\n");
const flowEnvironment = { id: "env-1", workspaceId: "workspace", name: "默认环境", revision: 1, capabilities: [], createdAt: stamp, updatedAt: stamp };
const flowEmployee = {
  employeeId: "emp-1", ownerUserId: "fixture", kind: "professional", lifecycle: "active",
  displayName: "代码统计助手", responsibility: "统计仓库提交并生成日报", revision: 1,
  readiness: { state: "ready", reasons: [] },
  configuration: { responsibility: "统计仓库提交", instructions: "只读分析提交记录", capabilities: [], defaultModel: { gatewayId: "fixture", model: "fixture" }, roles: [] },
};
const flowDefinition = {
  id: "flow-1", workspaceId: "workspace", name: "每日提交统计", description: "", revision: 1, publishedRevision: null,
  executionClass: "job", activation: "manual", environmentId: flowEnvironment.id,
  trigger: { kind: "manual" }, notifications: [], policy: { budgetUsd: 0, timeoutMinutes: 20, whenBusy: "skip" },
  workGraph: { workNodes: [{ id: "s1", name: "总结提交", task: "统计昨天仓库的提交情况", inputs: [], outputs: [], environment: [], agentRef: { employeeId: "emp-1", employeeRevision: 1 } }], edges: [] },
  updatedAt: stamp,
};
const ready = { state: "ready", resources: [{ id: "environment", kind: "environment", name: "Environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "Workspace", state: "ready" }] };
const scope = { key: "workspace:project:main", workspaceId: "workspace", projectId: "project", parentConversationId: "main", runtimeGeneration: 1 };
const zero = { milliseconds: 0, openSince: [], unknownIntervals: 0, status: "known" };
const cost = { currency: "USD", status: "unknown", knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" };
const workbench = { schemaVersion: 1, scope, watermark: 0, sourceCursor: 0, observedAt: stamp, stale: false, threads: [thread], workItems: [], capacity: { known: false, limit: 0, live: 0, busy: 0, starting: 0, waiting: 0, available: 0, projectBusy: 0, projectQueued: 0, source: "unknown", observedAt: stamp }, analytics: { from: null, to: null, observedAt: stamp, cost, acceptedCost: cost, tokens: { inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, status: "unknown" }, cycle: { queued: zero, executing: zero, blocked: zero, awaitingReview: zero }, threads: [] } };
let themePreference = "light";
function fixture(path, url) {
  if (path === "/api/v1/auth/me") return { userId: "fixture", displayName: "Fixture", isAdmin: false, platformRole: "member", workspaceMemberships: [{ workspaceId: "workspace", workspaceName: "Fixture", role: "workspace_member" }], organizations: [], organizationMemberships: [] };
  if (path === "/api/v1/account/profile-get") return { userId: "fixture", displayName: "Fixture", timezone: "Asia/Shanghai", language: "zh-CN", theme: themePreference, revision: 1, userRevision: 1, updatedAt: stamp };
  if (path === "/api/v1/account/onboarding-get") return { version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: false };
  if (path === "/api/v1/account/onboarding-hidden-connectors") return { ids: [] };
  if (path === "/api/v1/development-environment/list") return [{ id: "dev", ownerId: "fixture", name: "Fixture", status: "running", desiredState: "running", ready: true, generation: 1, managedServices: [{ id: "workspace-api", displayName: "会话服务", port: 8080, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }], createdAt: stamp, updatedAt: stamp }];
  if (path === "/api/v1/chat/projects") return [project];
  if (path === "/api/v1/chat/project-threads") return [thread];
  if (path === "/api/v1/chat/conversation-list") return url.searchParams.get("type") === "assistant_chat" ? [] : [conversation];
  if (path === "/api/v1/chat/conversation-get" || path === "/api/v1/chat/conversation-page") return details.get(url.searchParams.get("conversationId")) || details.get("main");
  if (path === "/api/v1/cowork/definition-get") return flowDefinition;
  if (path === "/api/v1/employees/get") return flowEmployee;
  if (path === "/api/v1/environment-config/environments") return [flowEnvironment];
  if (path === "/api/v1/environment-config/environments/details") return [{ environmentId: flowEnvironment.id, variables: [], values: [], users: [] }];
  if (path === "/api/v1/environment-config/template-releases") return [{ version: "1.0.0", platformKeys: [], ownKeys: [], digest: "c".repeat(64), publishedAt: stamp }];
  if (path === "/api/v1/cowork/concurrency-get") return { maxConcurrentRuns: 0, effectiveMaxConcurrentRuns: 5 };
  if (path === "/api/v1/notification-connections/usable" || path === "/api/v1/user-git-credential/status") return [];
  if (path === "/api/v1/chat/project-thread") return thread;
  if (path === "/api/v1/chat/conversation-preparation") return ready;
  if (path === "/api/v1/chat/project-workbench-snapshot") return workbench;
  if (path === "/api/v1/chat/project-workbench-events") return { schemaVersion: 1, scope, events: [], nextCursor: 0, watermark: 0, resetRequired: false };
  if (path === "/api/v1/chat/project-thread-dispatches") return [];
  if (path === "/api/v1/chat/model-list-available") return { models: [{ modelRef: { gatewayId: "fixture", model: "fixture" }, displayName: "Fixture Model" }], defaultModelRef: { gatewayId: "fixture", model: "fixture" } };
  if (path === "/api/v1/agent-runtime/catalog") return [{ runtimeId: "pi", displayName: "Pi", adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "1", modelProtocols: ["openai-responses"], workModes: [{ id: "default", name: "默认" }] }];
  if (path === "/api/v1/chat/action-mode-get") return { userDefault: { mode: "smart_approval", revision: 1 }, workspaceMaximum: { mode: "automatic", revision: 1 }, requestedMode: "smart_approval", effectiveMode: "smart_approval", limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" };
  if (path === "/api/v1/chat/native-configuration" || path === "/api/v1/chat/configuration") {
    const models = { models: [{ modelRef: { gatewayId: "fixture", model: "fixture" }, displayName: "Fixture Model" }], defaultModelRef: { gatewayId: "fixture", model: "fixture" } };
    const config = { workModes: [{ id: "default", name: "默认" }], currentWorkMode: "default" };
    const runtimes = [{ runtimeId: "pi", requiresTokenCapacities: false, displayName: "Pi", adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "1", modelProtocols: ["openai-responses"], workModes: [{ id: "default", name: "默认" }] }];
    return {
      ...config,
      runtimes,
      availableModels: models,
      runtimeConfigurations: [{ runtimeId: "pi", availableModels: models, configurations: [{ modelRef: { gatewayId: "fixture", model: "fixture" }, configuration: config }] }],
    };
  }
  if (path === "/api/v1/chat/session-repository-clone-list") return { jobs: [] };
  if (path === "/api/v1/chat/project-repositories") return { repositories: [], truncated: false };
  if (path.endsWith("/list") || path.endsWith("-list") || path.endsWith("/questions")) return [];
  return {};
}
const report = { evidence: "production 页面和受控HTTP边界，真实服务端模型输入由Go测试独立验证", checks: [], layouts: [], errors: [], writes: [] };
let rejectNext = false;
const preview = spawn(process.env.FUSION_PNPM || "pnpm", ["exec", "vite", "preview", "--host", "127.0.0.1", "--port", String(port), "--strictPort"], { cwd: web, stdio: "ignore" });
let browser, page;
try {
  for (let attempt = 0; attempt < 60; attempt++) { try { if ((await fetch(base)).ok) break; } catch {} await new Promise(resolve => setTimeout(resolve, 250)); }
  browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true });
  page = await browser.newPage({ viewport: { width: 1440, height: 1000 }, reducedMotion: "reduce" });
  page.on("pageerror", error => report.errors.push(error.message));
  await page.addInitScript(() => Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async text => { window.__copiedText = text; } } }));
  await page.route("**/api/v1/**", async route => {
    const request = route.request(), url = new URL(request.url()), path = url.pathname;
    if (["/api/v1/chat/send", "/api/v1/chat/main-input-send"].includes(path)) {
      const body = request.postDataJSON(); report.writes.push({ path, body, key: request.headers()["idempotency-key"] });
      if (rejectNext) { rejectNext = false; return route.fulfill({ status: 400, json: { code: "chat.message_reference_invalid", info: "source unavailable", data: null } }); }
      if (body.conversationType === "assistant_chat" && (!body.conversationId || !details.has(body.conversationId))) {
        const polishDetail = {
          conversation: { id: "polish-chat", userId: "fixture", workspaceId: "workspace", type: "assistant_chat", runtimeId: "pi", title: "润色 Prompt", createdAt: stamp, updatedAt: stamp },
          messages: [
            { id: "polish-user", conversationId: "polish-chat", role: "user", text: body.text, createdAt: stamp },
            { id: "polish-assistant", conversationId: "polish-chat", turnId: "polish-turn", role: "assistant", text: longPolishPrompt, createdAt: stamp },
          ],
          turns: [{ id: "polish-turn", conversationId: "polish-chat", workspaceId: "workspace", userId: "fixture", messageId: "polish-user", status: "succeeded", revision: 1, createdAt: stamp, updatedAt: stamp }],
          events: [],
          contextUsage: { usedTokens: 1200, capacityTokens: 32000, estimated: true },
        };
        details.set("polish-chat", polishDetail);
        return route.fulfill({ json: { code: "ok", info: "", data: polishDetail } });
      }
      const detail = details.get(body.conversationId), source = detail.messages.find(message => message.id === body.referencedMessageId);
      const reference = source && { conversationId: source.conversationId, messageId: source.id, role: source.role, text: source.text, createdAt: source.createdAt, truncated: false };
      detail.messages.push({ id: `sent-${report.writes.length}`, conversationId: body.conversationId, role: "user", text: body.text, createdAt: stamp, ...(reference ? { messageReference: reference } : {}) });
      return route.fulfill({ json: { code: "ok", info: "", data: detail } });
    }
    if (request.method() !== "GET" && path !== "/api/v1/chat/configuration") throw new Error(`unexpected write ${path}`);
    if (path === "/api/v1/console/state-events") return route.fulfill({ status: 404, json: { code: "fixture.legacy", data: null } });
    if (path.endsWith("/events") || path.endsWith("/state-stream")) return route.fulfill({ contentType: "text/event-stream", body: "" });
    const data = fixture(path, url);
    return route.fulfill({ json: { code: "ok", info: "", data, ...(Array.isArray(data) ? { total: data.length } : {}) } });
  });
  const target = `${base}/w/workspace/chat?mode=agent&project=project&conversation=main`;
  await page.goto(`${target}&panel=threads&thread=thread`);
  await page.locator('[data-slot="thread-chat-pane"]').waitFor();
  await page.getByRole("tab", { name: "主会话", exact: true }).click();
  const input = page.getByRole("textbox", { name: "描述要完成的工作", exact: true });
  await input.waitFor();
  const row = id => page.locator(`[data-chat-message-id="${id}"]`);
  const pending = page.locator('[data-slot="pending-message-reference"]:visible');
  const settle = () => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  async function selectTab(name) {
    const tab = page.getByRole("tab", { name, exact: true });
    await tab.click();
    await page.waitForFunction(label => [...document.querySelectorAll('[role="tab"]')].some(node => node.textContent === label && node.getAttribute("aria-selected") === "true"), name);
    await settle();
  }
  async function quote(id) { await row(id).scrollIntoViewIfNeeded(); await row(id).locator('[data-slot="message-surface"]').hover(); await row(id).getByRole("button", { name: "引用消息", exact: true }).click(); await pending.waitFor(); await page.waitForFunction(() => document.activeElement?.getAttribute("role") === "textbox" || document.activeElement?.tagName === "TEXTAREA"); }
  async function geometry(label) {
    await settle();
    const value = await page.evaluate(() => ({ width: innerWidth, height: innerHeight, overflow: document.documentElement.scrollWidth > innerWidth, actions: [...document.querySelectorAll('[data-slot="message-actions"]')].filter(node => node.getBoundingClientRect().width).map(node => {
      const body = node.closest('[data-slot="message-body-with-actions"]'), surface = body.querySelector('[data-slot="message-surface"]'), message = node.closest('[data-chat-message-id]');
      const a = node.getBoundingClientRect(), b = surface.getBoundingClientRect(), bodyRect = body.getBoundingClientRect(), r = message.getBoundingClientRect();
      const isUser = message.dataset.chatMessageId.endsWith("user") || message.dataset.chatMessageId.startsWith("sent-");
      if (isUser) {
        return { role: "user", bottomAligned: Math.abs(a.bottom - b.bottom) <= 2, outside: a.right <= b.left, fits: a.left >= r.left - 1 && a.right <= r.right + 1 };
      }
      return {
        role: "assistant",
        below: a.top >= b.bottom - 1 && a.top - b.bottom <= 12,
        leftAligned: Math.abs(a.left - b.left) <= 2,
        fullWidth: Math.abs(b.width - bodyRect.width) <= 1,
        fits: a.left >= r.left - 1 && a.right <= r.right + 1,
      };
    }) }));
    assert.equal(value.overflow, false, label);
    for (const action of value.actions) {
      const ok = action.role === "user"
        ? action.bottomAligned && action.outside && action.fits
        : action.below && action.leftAligned && action.fullWidth && action.fits;
      assert(ok, `${label}: ${JSON.stringify(action)}`);
    }
    report.layouts.push({ label, ...value });
  }
  if (!baseline) {
    await input.focus(); await page.mouse.move(10, 10); await settle();
    assert.equal(await row("main-assistant").getByRole("button", { name: "引用消息", exact: true, includeHidden: true }).isVisible(), false);
    for (const id of ["main-assistant", "main-user", "main-assistant"]) {
      await row(id).locator('[data-slot="message-surface"]').hover();
      await page.waitForFunction(expected => { const actions = [...document.querySelectorAll('[data-slot="message-actions"]')].filter(node => getComputedStyle(node).visibility === "visible"); return actions.length === 1 && actions[0].closest('[data-chat-message-id]').dataset.chatMessageId === expected; }, id);
    }
    const source = row("main-assistant"), quoteButton = source.getByRole("button", { name: "引用消息", exact: true });
    const bounds = await quoteButton.boundingBox(); await page.mouse.move(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2, { steps: 16 }); assert(await quoteButton.isVisible());
    await page.mouse.move(10, 10); await quoteButton.waitFor({ state: "hidden" });
    await page.keyboard.press("Tab"); await source.focus(); await quoteButton.waitFor({ state: "visible" });
    for (let step = 0; step < 12 && !await quoteButton.evaluate(node => node === document.activeElement); step++) await page.keyboard.press("Tab");
    assert.equal(await quoteButton.evaluate(node => node === document.activeElement), true);
    await page.keyboard.press("Tab"); await page.keyboard.press("Enter");
    await page.getByRole("menuitem", { name: "复制 Markdown", exact: true }).waitFor();
    await page.keyboard.press("Escape");
    await page.waitForFunction(() => document.activeElement?.getAttribute("aria-label") === "更多消息操作");
    assert.equal(await source.getByRole("button", { name: "更多消息操作", exact: true }).evaluate(node => node === document.activeElement), true);
    await input.click(); await page.mouse.move(10, 10); await quoteButton.waitFor({ state: "hidden" });
    await source.locator('[data-slot="message-surface"]').hover(); await source.getByRole("button", { name: "更多消息操作", exact: true }).click();
    await page.mouse.move(10, 10); assert(await source.getByRole("button", { name: "更多消息操作", exact: true }).isVisible());
    await page.getByRole("menuitem", { name: "复制 Markdown", exact: true }).click();
    assert.equal(await page.evaluate(() => window.__copiedText), details.get("main").messages[1].text);
    await input.fill("保留的补充说明"); await quote("main-assistant"); assert.equal(await input.innerText(), "保留的补充说明");
    await pending.getByRole("button", { name: "取消引用", exact: true }).click(); assert.equal(await input.innerText(), "保留的补充说明");
    await quote("main-user"); await quote("main-assistant"); assert.equal(await pending.count(), 1);
    await pending.getByRole("button", { name: "定位来源消息", exact: true }).click();
    assert.equal(await row("main-assistant").getAttribute("aria-current"), "location");
    rejectNext = true; await input.press("Enter"); await page.waitForFunction(() => document.querySelector('[data-slot="pending-message-reference"]') && document.querySelector('[role="textbox"]')?.textContent === "保留的补充说明");
    await page.getByRole("alert").filter({ hasText: "引用消息不可用，请取消引用后重新选择" }).waitFor();
    await input.press("Enter"); await pending.waitFor({ state: "hidden" });
    await page.locator('[data-slot="sent-message-reference"]').waitFor();
    assert.equal(report.writes[0].body.referencedMessageId, "main-assistant"); assert.equal(report.writes[0].key, report.writes[1].key);
    report.checks.push("逐条悬浮唯一显示、移开隐藏、连续移入按钮、菜单保持和复制Markdown通过；引用替换取消定位、失败保留与幂等重试、发送快照通过");
    await quote("main-user"); await input.fill("主会话独立草稿");
    await selectTab("独立 Thread");
    assert.equal(await pending.count(), 0); await quote("thread-assistant"); await input.fill("Thread独立草稿");
    await selectTab("主会话"); assert.equal(await input.innerText(), "主会话独立草稿"); assert((await pending.innerText()).includes("请调整聊天字号"));
    await selectTab("独立 Thread"); assert.equal(await input.innerText(), "Thread独立草稿");
    report.checks.push("主会话和Thread正文与引用分别保留");
  }
  if (baseline) await selectTab("独立 Thread");
  for (const theme of ["light", "dark"]) {
    themePreference = theme;
    await page.evaluate(value => { localStorage.setItem("fusion-theme", value); }, theme); await page.reload(); await input.waitFor();
    await page.waitForFunction(value => document.documentElement.dataset.theme === value, theme);
    for (const width of [1024, 1440, 1920, 2300]) {
      await page.setViewportSize({ width, height: 1000 });
      if (!baseline) {
        await row("thread-assistant").locator('[data-slot="message-surface"]').hover();
        await geometry(`${theme}-${width}`);
        const sizes = await row("thread-assistant").locator('[data-slot="chat-markdown"], table, pre').evaluateAll(nodes => nodes.map(node => getComputedStyle(node).fontSize));
        assert(sizes.length >= 3 && sizes.every(size => size === "13px"), JSON.stringify(sizes));
      } else assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
      await page.screenshot({ path: resolve(evidence, `${baseline ? "before" : "after"}-${theme}-${width}.png`) });
    }
  }
  assert.deepEqual(report.errors, []);
  if (!baseline) {
    await page.evaluate(() => { localStorage.setItem("fusion-theme", "dark"); });
    await page.goto(`${base}/w/workspace/agents/flows/flow-1`);
    const polishButton = page.getByRole("button", { name: "AI 润色：Prompt", exact: true });
    await polishButton.waitFor();
    await polishButton.click();
    const assistantPanel = page.locator('[data-slot="global-assistant"]');
    await assistantPanel.waitFor();
    const polishReply = assistantPanel.locator('[data-chat-message-id="polish-assistant"]');
    await polishReply.getByText("不额外提出改进建议、不执行任何代码修改或仓库写操作。").waitFor();
    for (const width of [1024, 1440, 1920, 2300]) {
      await page.setViewportSize({ width, height: 800 });
      await settle();
      await polishReply.evaluate(node => {
        const scroll = node.closest('[data-slot="chat-message-scroll"]');
        if (scroll) scroll.scrollTop = scroll.scrollHeight;
      });
      await settle();
      const lastLine = polishReply.getByText("不额外提出改进建议、不执行任何代码修改或仓库写操作。");
      await lastLine.hover();
      const moreButton = polishReply.getByRole("button", { name: "更多消息操作", exact: true });
      await moreButton.waitFor({ state: "visible" });
      const metrics = await polishReply.evaluate(node => {
        const panel = node.closest('[data-slot="global-assistant"]');
        const body = node.querySelector('[data-slot="message-body-with-actions"]');
        const surfaceNode = node.querySelector('[data-slot="message-surface"]');
        const actionsNode = node.querySelector('[data-slot="message-actions"]');
        const p = panel.getBoundingClientRect(), b = body.getBoundingClientRect(), s = surfaceNode.getBoundingClientRect(), a = actionsNode.getBoundingClientRect();
        return {
          overflow: document.documentElement.scrollWidth > innerWidth,
          below: a.top >= s.bottom - 1 && a.top - s.bottom <= 12,
          leftAligned: Math.abs(a.left - s.left) <= 2,
          fullWidth: Math.abs(s.width - b.width) <= 1,
          inPanel: a.top >= p.top && a.bottom <= p.bottom && a.left >= p.left - 1 && a.right <= p.right + 1,
          tallMessage: s.height > 300,
        };
      });
      assert(metrics.overflow === false && metrics.below && metrics.leftAligned && metrics.fullWidth && metrics.inPanel && metrics.tallMessage, `flow-polish-${width}: ${JSON.stringify(metrics)}`);
      await moreButton.click();
      const copyItem = page.getByRole("menuitem", { name: "复制 Markdown", exact: true });
      await copyItem.waitFor();
      const menuRect = await page.locator('[data-slot="dropdown-menu-content"]').evaluate(node => {
        const m = node.getBoundingClientRect();
        const p = document.querySelector('[data-slot="global-assistant"]').getBoundingClientRect();
        return { insidePanel: m.left >= p.left - 1 && m.right <= p.right + 1, insideViewport: m.left >= 0 && m.right <= innerWidth };
      });
      assert(menuRect.insidePanel && menuRect.insideViewport, `flow-polish-menu-${width}: ${JSON.stringify(menuRect)}`);
      await page.screenshot({ path: resolve(evidence, `after-flow-polish-${width}.png`) });
      await copyItem.click();
      assert.equal(await page.evaluate(() => window.__copiedText), longPolishPrompt);
      report.layouts.push({ label: `flow-polish-${width}`, ...metrics, ...menuRect });
    }
    report.checks.push("Flow AI 润色右侧全局助手长提示词末尾操作位置、四档视口底部直达、菜单不溢出与完整复制通过");
  }
  assert.deepEqual(report.errors, []);
  report.checks.push("明暗主题、四档桌面和实际Thread页面通过，无页面异常");
  console.log(JSON.stringify(report, null, 2));
} catch (error) {
  if (page) { await page.screenshot({ path: resolve(evidence, `${baseline ? "before" : "after"}-failure.png`) }); console.log(await page.locator("body").innerText()); }
  throw error;
} finally {
  await writeFile(resolve(evidence, `${baseline ? "before" : "after"}-report.json`), JSON.stringify(report, null, 2));
  if (browser) await browser.close(); preview.kill("SIGTERM");
}

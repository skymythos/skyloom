// 正式聊天页面的准备状态回归；production preview + 隔离 API，所有未声明写操作均被阻止。
// PLAYWRIGHT_MODULE=<playwright-core 路径> RUN_LABEL=before|after node fixtures/session-preparation-browser.mjs
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { resolve } from "node:path";

const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright-core");
const label = process.env.RUN_LABEL || "after";
assert.match(label, /^[a-z0-9-]+$/);
const out = resolve(import.meta.dirname, `../../../../output/playwright/session-preparation/${label}`);
const stamp = "2026-11-03T00:00:00Z";
const project = { id: "fixture-project", userId: "fixture-user", workspaceId: "fixture-workspace", name: "MaaS–SSO", kind: "project", mainConversationId: "fixture-main", rootPath: "/workspace/projects/fixture", revision: 1, archived: false, createdAt: stamp, updatedAt: stamp };
const conversation = { id: "fixture-main", userId: project.userId, workspaceId: project.workspaceId, projectId: project.id, type: "agent_session", runtimeId: "pi", title: "准备会话资源", createdAt: stamp, updatedAt: stamp };
const baseResources = [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }];
let scenario = "pending";
let theme = "light";
let clonePercent = 42;
let cloneStage = "receiving";
let cloneLines = null;
let cloneJobId = "clone-1";
let checking = false;
const writes = [];
const errors = [];
const sampleSevenStageLines = () => [
  { stage: "connecting", text: "Cloning into 'ai-gateway'...", done: true, updatedAt: "2026-11-15T14:22:01Z" },
  { stage: "enumerating", text: "remote: Enumerating objects: 2031, done.", done: true, updatedAt: "2026-11-15T14:22:02Z" },
  { stage: "counting", text: "remote: Counting objects: 100% (2031/2031), done.", done: true, updatedAt: "2026-11-15T14:22:03Z" },
  { stage: "compressing", text: "remote: Compressing objects: 100% (1402/1402), done.", done: true, updatedAt: "2026-11-15T14:22:04Z" },
  { stage: "receiving", text: "Receiving objects: 100% (2031/2031), 39.12 MiB | 15.30 MiB/s, done.", percent: 100, done: true, updatedAt: "2026-11-15T14:22:05Z" },
  { stage: "resolving", text: "Resolving deltas: 100% (980/980), done.", percent: 100, done: true, updatedAt: "2026-11-15T14:22:06Z" },
  { stage: "checkout", text: "Updating files:  45% (90/200)", percent: 45, done: false, updatedAt: "2026-11-15T14:22:07Z" },
];
function preparation() {
  const state = scenario === "failed" ? "failed" : scenario === "ready" ? "ready" : "preparing";
  const repository = { id: "repositories/ai-gateway", kind: "repository", name: scenario === "long" ? `https://github.com/apigo-labs/${"enterprise-repository-".repeat(12)}.git` : "https://github.com/apigo-labs/ai-gateway.git", state: scenario === "long" ? "running" : scenario };
  const jobState = repository.state === "pending" ? "queued" : repository.state === "ready" ? "succeeded" : repository.state;
  repository.job = { id: cloneJobId, path: repository.id, state: jobState, retryInput: { url: repository.name, directory: "ai-gateway", branch: "main" }, createdAt: stamp, updatedAt: stamp };
  if (scenario === "running" || scenario === "long") repository.progress = { id: cloneJobId, path: repository.id, stage: cloneStage, percent: clonePercent, ...(cloneLines ? { lines: cloneLines } : {}) };
  if (scenario === "failed") repository.errorCode = "chat.repository_clone_network";
  return { state, resources: [...baseResources, repository] };
}
function fixture(path) {
  if (path === "/api/v1/auth/me") return { userId: project.userId, displayName: "Fixture User", isAdmin: false, platformRole: "member", workspaceMemberships: [{ workspaceId: project.workspaceId, workspaceName: "Public", role: "workspace_member" }], organizations: [], organizationMemberships: [] };
  if (path === "/api/v1/account/profile-get") return { userId: project.userId, displayName: "Fixture User", timezone: "Asia/Shanghai", language: "zh-CN", theme, revision: 1, userRevision: 1, updatedAt: stamp };
  if (path === "/api/v1/account/onboarding-get") return { version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: false };
  if (path === "/api/v1/account/onboarding-hidden-connectors") return { ids: [] };
  if (path === "/api/v1/development-environment/list") return [{ id: "fixture-dev", ownerId: project.userId, name: "Fixture Environment", size: "standard", status: "running", desiredState: "running", ready: true, generation: 1, managedServices: [{ id: "workspace-api", displayName: "会话服务", port: 8080, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }], createdAt: stamp, updatedAt: stamp }];
  if (path === "/api/v1/chat/projects") return [project];
  if (path === "/api/v1/chat/conversation-get" || path === "/api/v1/chat/conversation-page") return { conversation, messages: [], turns: [], events: [] };
  if (path === "/api/v1/chat/conversation-list") return [conversation];
  if (path === "/api/v1/chat/project-threads") return [];
  if (path === "/api/v1/chat/conversation-preparation") return preparation();
  if (path === "/api/v1/chat/session-repository-clone-list") return { jobs: [] };
  if (path === "/api/v1/chat/project-repositories") return { repositories: [], truncated: false };
  if (path === "/api/v1/chat/model-list-available" || path === "/api/v1/model/list-available") return { models: [{ modelRef: { gatewayId: "fixture-gateway", model: "fixture-model" }, displayName: "Fixture Model" }], defaultModelRef: { gatewayId: "fixture-gateway", model: "fixture-model" } };
  if (path === "/api/v1/agent-runtime/catalog") return [{ runtimeId: "pi", displayName: "Pi", workModes: [{ id: "default", name: "默认" }] }];
  if (path === "/api/v1/chat/configuration") return {
    availableModels: { models: [{ modelRef: { gatewayId: "fixture-gateway", model: "fixture-model" }, displayName: "Fixture Model" }], defaultModelRef: { gatewayId: "fixture-gateway", model: "fixture-model" } },
    runtimes: [{ runtimeId: "pi", displayName: "Pi", workModes: [{ id: "default", name: "默认" }] }],
  };
  if (path === "/api/v1/chat/action-mode-get") return { userDefault: { mode: "smart_approval", revision: 1 }, workspaceMaximum: { mode: "automatic", revision: 1 }, requestedMode: "smart_approval", effectiveMode: "smart_approval", limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" };
  if (path.endsWith("/list") || path.endsWith("-list") || path.endsWith("/questions")) return [];
  return {};
}
await mkdir(out, { recursive: true });
const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true });
const page = await browser.newPage({ reducedMotion: "reduce", colorScheme: "light" });
page.on("pageerror", error => errors.push(error.message));
await page.route("**/api/v1/**", async route => {
  const request = route.request();
  const path = new URL(request.url()).pathname;
  if (request.method() === "POST" && path === "/api/v1/chat/configuration") {
    return route.fulfill({ json: { code: "ok", info: "", data: fixture(path) } });
  }
  if (request.method() !== "GET") {
    writes.push(path);
    if (path === "/api/v1/chat/project-repository-clone-start") {
      scenario = "running";
      cloneJobId = "clone-2";
      return route.fulfill({ json: { code: "ok", info: "", data: { id: cloneJobId, state: "running" } } });
    }
    return route.fulfill({ status: 405, json: { code: "fixture.read_only", info: "Writes are blocked", data: null } });
  }
  if (path === "/api/v1/chat/events" || path === "/api/v1/console/state-events") return route.fulfill({ contentType: "text/event-stream", body: "" });
  if (path === "/api/v1/chat/conversation-preparation" && checking) return route.fulfill({ status: 503, json: { code: "fixture.unavailable", info: "Unavailable", data: null } });
  if (path === "/api/v1/chat/project-threads") return route.fulfill({ json: { code: "ok", info: "", data: [], total: 0 } });
  return route.fulfill({ json: { code: "ok", info: "", data: fixture(path) } });
});
const url = `${process.env.PREVIEW_URL || "http://127.0.0.1:4328"}/w/${project.workspaceId}/chat?mode=agent&project=${project.id}&conversation=${conversation.id}`;
const report = { label, url, layouts: [], writes, errors };
try {
  for (const width of [1024, 1440, 1920, 2300]) {
    for (const state of ["pending", "running", "long", "failed"]) {
      scenario = state;
      await page.setViewportSize({ width, height: 900 });
      await page.goto(url);
      const section = page.getByRole("region", { name: "准备会话资源", exact: true });
      await section.getByRole("list").waitFor();
      if (state === "running") await section.getByText(/42%/).waitFor();
      if (state === "failed") await section.getByRole("button", { name: "重试此仓库" }).waitFor();
      const geometry = await section.evaluate(element => {
        const rect = element.getBoundingClientRect();
        const heading = element.querySelector("h2");
        const row = element.querySelector("li");
        const canvas = document.createElement("canvas");
        canvas.width = canvas.height = 1;
        const context = canvas.getContext("2d", { willReadFrequently: true });
        const luminance = (color, background = "white") => {
          context.clearRect(0, 0, 1, 1);
          context.fillStyle = background;
          context.fillRect(0, 0, 1, 1);
          context.fillStyle = color;
          context.fillRect(0, 0, 1, 1);
          const channels = [...context.getImageData(0, 0, 1, 1).data].slice(0, 3).map(channel => { const value = channel / 255; return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4; });
          return channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722;
        };
        const contrasts = [...element.querySelectorAll("p")].map(text => {
          let ancestor = text;
          while (ancestor && getComputedStyle(ancestor).backgroundColor === "rgba(0, 0, 0, 0)") ancestor = ancestor.parentElement;
          const backgroundColor = ancestor ? getComputedStyle(ancestor).backgroundColor : "white";
          const foreground = luminance(getComputedStyle(text).color, backgroundColor);
          const background = luminance(backgroundColor);
          return (Math.max(foreground, background) + 0.05) / (Math.min(foreground, background) + 0.05);
        });
        return { minTextContrast: Math.min(...contrasts), x: rect.x, y: rect.y, width: rect.width, height: rect.height, headingSize: getComputedStyle(heading).fontSize, rowFontSize: getComputedStyle(row).fontSize, horizontalOverflow: document.documentElement.scrollWidth > innerWidth, sectionOverflow: element.scrollWidth > element.clientWidth, spinners: element.querySelectorAll(".animate-spin").length, animations: [...element.querySelectorAll(".animate-spin")].map(icon => getComputedStyle(icon).animationName), liveLists: element.querySelectorAll("ol[aria-live], ul[aria-live]").length };
      });
      report.layouts.push({ viewportWidth: width, state, ...geometry });
      assert.equal(geometry.horizontalOverflow, false);
      assert.equal(geometry.sectionOverflow, false);
      if (label !== "before") {
        assert.ok(geometry.minTextContrast >= 4.5, `Text contrast ${geometry.minTextContrast}`);
        assert.equal(geometry.spinners, state === "running" || state === "long" ? 1 : 0);
        assert.equal(geometry.liveLists, 0);
        assert.ok(geometry.animations.every(name => name === "none"));
      }
      await page.screenshot({ path: resolve(out, `${state}-${width}.png`) });
      await section.screenshot({ path: resolve(out, `${state}-${width}-detail.png`) });
      if (label !== "before") {
        const details = section.getByRole("button", { name: /执行详情/ });
        await details.click();
        assert.equal(await details.getAttribute("aria-expanded"), "true");
        const log = section.getByRole("list", { name: "进度记录" });
        await log.waitFor();
        assert.equal(await log.getByRole("listitem").count(), 1);
        assert.equal(await section.evaluate(element => element.scrollWidth > element.clientWidth), false);
        const logMetrics = await log.evaluate(element => {
          const canvas = document.createElement("canvas");
          canvas.width = canvas.height = 1;
          const context = canvas.getContext("2d", { willReadFrequently: true });
          const luminance = (color, background = "white") => {
            context.clearRect(0, 0, 1, 1);
            context.fillStyle = background;
            context.fillRect(0, 0, 1, 1);
            context.fillStyle = color;
            context.fillRect(0, 0, 1, 1);
            const channels = [...context.getImageData(0, 0, 1, 1).data].slice(0, 3).map(channel => { const value = channel / 255; return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4; });
            return channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722;
          };
          const nodes = [...element.querySelectorAll("time, span")];
          const contrasts = nodes.map(node => {
            let ancestor = node;
            while (ancestor && getComputedStyle(ancestor).backgroundColor === "rgba(0, 0, 0, 0)") ancestor = ancestor.parentElement;
            const backgroundColor = ancestor ? getComputedStyle(ancestor).backgroundColor : "white";
            const foreground = luminance(getComputedStyle(node).color, backgroundColor);
            const background = luminance(backgroundColor);
            return (Math.max(foreground, background) + 0.05) / (Math.min(foreground, background) + 0.05);
          });
          return {
            fontFamily: getComputedStyle(element).fontFamily,
            minContrast: Math.min(...contrasts),
            liveLists: document.querySelectorAll("ol[aria-live], ul[aria-live]").length,
          };
        });
        assert.match(logMetrics.fontFamily, /mono/i);
        assert.ok(logMetrics.minContrast >= 4.5, `Log contrast ${logMetrics.minContrast}`);
        assert.equal(logMetrics.liveLists, 0);
        await section.screenshot({ path: resolve(out, `${state}-${width}-expanded.png`) });
      }
    }
  }
  if (label !== "before") {
    cloneLines = null;
    cloneStage = "receiving";
    clonePercent = 42;
    scenario = "running";
    await page.reload();
    const details = page.getByRole("button", { name: /执行详情/ });
    await details.focus();
    await page.keyboard.press("Enter");
    const log = page.getByRole("list", { name: "进度记录" });
    await log.getByText(/Receiving objects:\s+42%/).waitFor();
    assert.equal(await log.getByRole("listitem").count(), 1);
    clonePercent = 65;
    await log.getByText(/Receiving objects:\s+65%/).waitFor();
    assert.equal(await log.getByRole("listitem").count(), 1);
    cloneStage = "checkout";
    clonePercent = 10;
    await log.getByText(/Updating files:\s+10%/).waitFor();
    assert.equal(await log.getByRole("listitem").count(), 2);
    report.inPlaceUpdate = { entries: await log.getByRole("listitem").allTextContents(), keyboardExpanded: await details.getAttribute("aria-expanded") };

    cloneLines = sampleSevenStageLines();
    await log.getByText(/Updating files:\s+45% \(90\/200\)/).waitFor();
    assert.equal(await log.getByRole("listitem").count(), 7);
    await page.waitForFunction(() => {
      const el = document.querySelector('ol[aria-label="进度记录"]');
      return el && el.scrollTop > 0 && el.scrollHeight - el.clientHeight - el.scrollTop <= 12;
    });
    await page.getByRole("region", { name: "准备会话资源", exact: true }).screenshot({ path: resolve(out, "live-log.png") });

    const logBox = await log.boundingBox();
    await page.mouse.move(logBox.x + logBox.width / 2, logBox.y + logBox.height / 2);
    await page.mouse.wheel(0, -800);
    await page.waitForFunction(() => document.querySelector('ol[aria-label="进度记录"]').scrollTop === 0);
    cloneLines = cloneLines.map((line, index) => index === 6 ? { ...line, text: "Updating files:  88% (176/200)", percent: 88, updatedAt: "2026-11-15T14:22:08Z" } : line);
    await log.getByText(/Updating files:\s+88% \(176\/200\)/).waitFor();
    const pausedScrollTop = await log.evaluate(element => element.scrollTop);
    assert.equal(pausedScrollTop, 0);

    await page.mouse.wheel(0, 800);
    await page.waitForFunction(() => {
      const el = document.querySelector('ol[aria-label="进度记录"]');
      return el && el.scrollHeight - el.clientHeight - el.scrollTop <= 12;
    });
    cloneLines = cloneLines.map((line, index) => index === 6 ? { ...line, text: "Updating files: 100% (200/200), done.", percent: 100, done: true, updatedAt: "2026-11-15T14:22:09Z" } : line);
    await log.getByText(/Updating files:\s+100% \(200\/200\), done\./).waitFor();
    await page.waitForFunction(() => {
      const el = document.querySelector('ol[aria-label="进度记录"]');
      return el && el.scrollTop > 0 && el.scrollHeight - el.clientHeight - el.scrollTop <= 12;
    });
    report.logScroll = await log.evaluate(element => ({ entries: element.children.length, scrollTop: element.scrollTop, height: element.clientHeight, contentHeight: element.scrollHeight }));
    await page.getByRole("region", { name: "准备会话资源", exact: true }).screenshot({ path: resolve(out, "scroll-log.png") });

    cloneLines = null;
    cloneStage = "receiving";
    clonePercent = 42;
    theme = "dark";
    scenario = "running";
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.evaluate(() => localStorage.setItem("fusion-theme", "dark"));
    await page.reload();
    const dark = page.getByRole("region", { name: "准备会话资源", exact: true });
    await dark.getByText(/42%/).waitFor();
    await page.waitForFunction(() => document.documentElement.dataset.theme === "dark");
    report.dark = await dark.evaluate(element => ({ theme: document.documentElement.dataset.theme, color: getComputedStyle(element.querySelector("h2")).color, secondaryColor: getComputedStyle(element.querySelector('[role="status"]')).color }));
    await dark.screenshot({ path: resolve(out, "dark-detail.png") });
    await dark.getByRole("button", { name: /执行详情/ }).click();
    const darkLog = dark.getByRole("list", { name: "进度记录" });
    await darkLog.waitFor();
    const darkLogContrast = await darkLog.evaluate(element => {
      const canvas = document.createElement("canvas");
      canvas.width = canvas.height = 1;
      const context = canvas.getContext("2d", { willReadFrequently: true });
      const luminance = (color, background = "black") => {
        context.clearRect(0, 0, 1, 1);
        context.fillStyle = background;
        context.fillRect(0, 0, 1, 1);
        context.fillStyle = color;
        context.fillRect(0, 0, 1, 1);
        const channels = [...context.getImageData(0, 0, 1, 1).data].slice(0, 3).map(channel => { const value = channel / 255; return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4; });
        return channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722;
      };
      return Math.min(...[...element.querySelectorAll("time, span")].map(node => {
        let ancestor = node;
        while (ancestor && getComputedStyle(ancestor).backgroundColor === "rgba(0, 0, 0, 0)") ancestor = ancestor.parentElement;
        const backgroundColor = ancestor ? getComputedStyle(ancestor).backgroundColor : "rgb(36, 36, 36)";
        const foreground = luminance(getComputedStyle(node).color, backgroundColor);
        const background = luminance(backgroundColor);
        return (Math.max(foreground, background) + 0.05) / (Math.min(foreground, background) + 0.05);
      }));
    });
    assert.ok(darkLogContrast >= 4.5, `Dark log contrast ${darkLogContrast}`);
    await dark.screenshot({ path: resolve(out, "dark-expanded.png") });
    theme = "light";
    scenario = "failed";
    await page.evaluate(() => localStorage.setItem("fusion-theme", "light"));
    await page.setViewportSize({ width: 1024, height: 400 });
    await page.reload();
    const retry = page.getByRole("button", { name: "重试此仓库" });
    await retry.waitFor();
    await retry.scrollIntoViewIfNeeded();
    await retry.focus();
    assert.equal(await retry.evaluate(element => element === document.activeElement), true);
    const box = await retry.boundingBox();
    assert.ok(box.y >= 0 && box.y + box.height <= 400);
    await page.screenshot({ path: resolve(out, "short-window.png") });
    await page.getByRole("button", { name: /执行详情/ }).click();
    await page.getByRole("list", { name: "进度记录" }).waitFor();
    await retry.focus();
    await page.keyboard.press("Enter");
    await page.getByText("克隆中", { exact: true }).waitFor();
    const newDetails = page.getByRole("button", { name: /执行详情/ });
    assert.equal(await newDetails.getAttribute("aria-expanded"), "false");
    await newDetails.click();
    const retryLog = page.getByRole("list", { name: "进度记录" });
    await retryLog.getByText(/Receiving objects:\s+42%/).waitFor();
    assert.equal(await retryLog.getByRole("listitem").count(), 1);
    report.retryLog = { jobId: cloneJobId, entries: await retryLog.getByRole("listitem").allTextContents() };
    assert.equal(writes.length, 1);
    scenario = "failed";
    await page.reload();
    await page.getByRole("button", { name: "重新检查", exact: true }).waitFor();
    checking = true;
    await page.getByRole("button", { name: "重新检查", exact: true }).click();
    await page.getByRole("alert").filter({ hasText: "无法读取资源准备状态" }).waitFor();
    await page.screenshot({ path: resolve(out, "read-error.png") });
    checking = false;
    scenario = "ready";
    await page.getByRole("button", { name: "重新检查", exact: true }).click();
    await page.getByRole("textbox", { name: "描述要完成的工作" }).waitFor();
  }
  assert.deepEqual(errors, []);
} finally {
  await writeFile(resolve(out, "report.json"), JSON.stringify(report, null, 2));
  await browser.close();
}
console.log(JSON.stringify(report, null, 2));

// 正式 Projects / Quick Chat 入口组合验收。所有 API 均在浏览器边界隔离，不写真实业务数据。
// PLAYWRIGHT_MODULE=<playwright-core> PREVIEW_URL=http://127.0.0.1:4330 node fixtures/resource-preparation-browser.mjs
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { execFileSync } from "node:child_process";
import { resolve } from "node:path";
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright-core");
const out = resolve(process.env.RESOURCE_PREPARATION_OUT || resolve(import.meta.dirname, "../../../../.fusion/local-verify/resource-preparation"));
const stamp = "2026-11-03T00:00:00Z";
const ws = "fixture-workspace";
const owner = "fixture-user";
const connector = { id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 };
const base = [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }];
const report = { scenarios: [], pageErrors: [] };
await mkdir(out, { recursive: true });
const executablePath = execFileSync("bash", ["-c", 'source "$1"; resolve_chrome', "resource-preparation", resolve(import.meta.dirname, "../../../../scripts/local-verify/browser.sh")], { encoding: "utf8" }).trim();
const browser = await chromium.launch({ executablePath, headless: true });
try {
  for (const width of [1024, 1440, 1920]) {
    for (const scenario of ["project-create", "project-empty", "quick-clone", "quick-upload", "project-upload"]) {
      const project = { id: "fixture-project", userId: owner, workspaceId: ws, name: "MaaS-SSO", kind: "project", rootPath: "/workspace/projects/fixture", revision: 1, archived: false, createdAt: stamp, updatedAt: stamp };
      let projectExists = scenario === "project-upload";
      let conversationExists = false;
      let phase = scenario.endsWith("upload") ? "preparing" : "ready";
      let uploadWrites = 0;
      let finishUpload;
      let firstUpload;
      const uploadStarted = new Promise(resolve => { firstUpload = resolve; });
      const writes = [];
      const conversation = { id: "fixture-main", userId: owner, workspaceId: ws, ...(scenario.startsWith("project") ? { projectId: project.id } : {}), type: "agent_session", runtimeId: "pi", title: "准备验收", createdAt: stamp, updatedAt: stamp };
      const detail = { conversation, messages: [], turns: [], events: [] };
      const context = await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "no-preference" });
      const page = await context.newPage();
      page.on("pageerror", error => report.pageErrors.push(error.message));
      const envelope = (route, data) => route.fulfill({ json: { code: "ok", info: "", data, ...(Array.isArray(data) ? { total: data.length } : {}) } });
      await page.route("**/api/v1/**", async route => {
        const request = route.request();
        const path = new URL(request.url()).pathname;
        if (request.method() !== "GET") {
          writes.push(path);
          const body = request.postDataJSON();
          if (path === "/api/v1/chat/projects/create") { projectExists = true; project.repositories = body.repositories; phase = "preparing"; return envelope(route, project); }
          if (path === "/api/v1/chat/conversation-prepare") { conversationExists = true; return envelope(route, detail); }
          if (path === "/api/v1/chat/project-main-bind") { project.mainConversationId = conversation.id; project.revision++; return envelope(route, project); }
          if (path === "/api/v1/chat/session-repository-clone-start") { phase = "preparing"; return envelope(route, { id: "clone", path: "repositories/MaaS-SSO", state: "running", createdAt: stamp, updatedAt: stamp }); }
          if (path === "/api/v1/chat/session-file-edit") {
            uploadWrites++;
            if (uploadWrites === 1) await new Promise(resolve => { finishUpload = resolve; firstUpload(); });
            return envelope(route, { resourceId: "fixture-resource", requestId: body.requestId, phase: "completed", path: body.path, revision: "v1", updatedAt: stamp });
          }
          return route.fulfill({ status: 405, json: { code: "fixture.write_blocked", info: "Unexpected write blocked", data: null } });
        }
        if (path === "/api/v1/console/state-events") {
          const frame = { type: "state.ready", eventId: "fixture-ready", resourceId: ws, revision: "1", payload: { versions: {}, modes: {}, topics: [] } };
          return route.fulfill({ contentType: "text/event-stream", body: `event: state.ready\ndata: ${JSON.stringify(frame)}\n\n` });
        }
        if (path === "/api/v1/chat/events") return route.fulfill({ contentType: "text/event-stream", body: "" });
        let data = {};
        if (path === "/api/v1/auth/me") data = { userId: owner, displayName: "Fixture", isAdmin: false, platformRole: "member", workspaceMemberships: [{ workspaceId: ws, workspaceName: "Public", role: "workspace_member" }], organizations: [], organizationMemberships: [] };
        else if (path === "/api/v1/account/profile-get") data = { userId: owner, displayName: "Fixture", timezone: "Asia/Shanghai", language: "zh-CN", theme: "light", revision: 1, userRevision: 1, updatedAt: stamp };
        else if (path === "/api/v1/account/onboarding-get") data = { version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: false };
        else if (path === "/api/v1/account/onboarding-hidden-connectors") data = { ids: [] };
        else if (path === "/api/v1/development-environment/list") data = [{ id: "fixture-dev", ownerId: owner, name: "Fixture", size: "standard", status: "running", desiredState: "running", ready: true, generation: 1, managedServices: [{ id: "workspace-api", displayName: "会话服务", port: 8080, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }], createdAt: stamp, updatedAt: stamp }];
        else if (path === "/api/v1/chat/projects") data = projectExists ? [project] : [];
        else if (path === "/api/v1/chat/conversation-list") data = conversationExists ? [conversation] : [];
        else if (path === "/api/v1/chat/conversation-get") data = detail;
        else if (path === "/api/v1/chat/conversation-preparation") data = { state: phase, resources: phase === "ready" ? base : [...base, { id: "repository:fixture", kind: "repository", name: "MaaS-SSO", state: "running", progress: { id: "clone", path: "repositories/MaaS-SSO", stage: "receiving", percent: 42 } }] };
        else if (path.endsWith("repository-clone-list")) data = { jobs: [] };
        else if (path.endsWith("repositories") && path.includes("chat/")) data = { repositories: [], truncated: false };
        else if (path === "/api/v1/chat/session-files-list") data = { files: [] };
        else if (path === "/api/v1/chat/session-file-edit-control") data = { resourceId: "fixture-resource", sourceFence: "source", generation: 1, fence: 0, state: "ready" };
        else if (path === "/api/v1/chat/model-list-available") data = { models: [{ modelRef: { gatewayId: "fixture-gateway", model: "fixture-model" }, displayName: "Fixture Model" }], defaultModelRef: { gatewayId: "fixture-gateway", model: "fixture-model" } };
        else if (path === "/api/v1/agent-runtime/catalog") data = [{ runtimeId: "pi", displayName: "Pi", modelProtocols: ["openai-responses"], workModes: [{ id: "default", name: "默认" }] }];
        else if (path === "/api/v1/chat/action-mode-get") data = { userDefault: { mode: "smart_approval", revision: 1 }, workspaceMaximum: { mode: "automatic", revision: 1 }, requestedMode: "smart_approval", effectiveMode: "smart_approval", limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" };
        else if (path === "/api/v1/git-connector/list-available") data = [connector];
        else if (path === "/api/v1/git-connector/list-repositories") data = [];
        else if (path.includes("user-git-credential")) data = [{ connectorId: "github", configured: true, revision: 1 }];
        else if (path.endsWith("/list") || path.endsWith("-list") || path.endsWith("/questions") || path.includes("git-repositor")) data = [];
        return envelope(route, data);
      });
      try {
        const url = `${process.env.PREVIEW_URL || "http://127.0.0.1:4330"}/w/${ws}/chat?mode=agent${scenario === "project-upload" ? `&project=${project.id}` : "&new=1"}`;
        await page.goto(url);
        const composer = page.getByRole("textbox", { name: "描述要完成的工作" });
        await composer.waitFor();
        if (scenario === "project-create" || scenario === "project-empty") {
          await composer.fill("保留创建前的 Quick Chat 草稿");
          await page.getByRole("button", { name: "新建项目", exact: true }).click();
          await page.getByRole("textbox", { name: "项目名称", exact: true }).fill(project.name);
          if (scenario === "project-create") {
            await page.getByRole("button", { name: "添加仓库", exact: true }).click();
            await page.getByRole("combobox", { name: "仓库 1", exact: true }).fill("https://github.com/org/MaaS-SSO.git");
          }
          await page.getByRole("button", { name: "创建项目", exact: true }).click();
          await page.waitForURL(url => url.searchParams.get("project") === project.id);
          if (scenario === "project-empty") {
            await page.getByRole("dialog").waitFor({ state: "hidden" });
            await composer.waitFor();
            assert.equal(await composer.locator('[data-lexical-text="true"]').allTextContents().then(parts => parts.join("")), "");
            assert.equal(new URL(page.url()).searchParams.get("conversation"), null);
            assert.deepEqual(writes, ["/api/v1/chat/projects/create"]);
            assert.equal(await page.getByRole("region", { name: "准备会话资源", exact: true }).count(), 0);
            await page.screenshot({ path: resolve(out, `${scenario}-${width}-ready.png`) });
            await page.getByRole("button", { name: "新建会话", exact: true }).click();
            await page.waitForURL(url => url.searchParams.get("new") === "1" && !url.searchParams.has("project"));
            await composer.getByText("保留创建前的 Quick Chat 草稿", { exact: true }).waitFor();
            assert.equal(await composer.innerText(), "保留创建前的 Quick Chat 草稿");
            report.scenarios.push({ scenario, width, writes, returnedDraftPreserved: true });
            continue;
          }
        } else {
          await composer.fill("保留资源准备前的草稿");
          if (scenario === "quick-clone") {
            await page.getByRole("button", { name: "关联代码仓库", exact: true }).click();
            await page.getByRole("tab", { name: "输入 URL", exact: true }).click();
            await page.getByRole("textbox", { name: "Git URL", exact: true }).fill("https://github.com/org/MaaS-SSO.git");
            await page.getByRole("button", { name: "开始克隆", exact: true }).click();
          } else {
            await page.getByLabel("选择上传文件", { exact: true }).setInputFiles([{ name: "brief.md", mimeType: "text/markdown", buffer: Buffer.from("brief") }, { name: "second.txt", mimeType: "text/plain", buffer: Buffer.from("second") }]);
          }
        }
        const preparation = page.getByRole("region", { name: "准备会话资源", exact: true });
        await preparation.getByRole("progressbar", { name: "MaaS-SSO", exact: true }).waitFor();
        assert.equal(new URL(page.url()).searchParams.get("conversation"), conversation.id);
        assert.equal(new URL(page.url()).searchParams.get("new"), null);
        if (scenario === "quick-clone") {
          assert.equal(await page.getByRole("button", { name: "发送给助手", exact: true, includeHidden: true }).isDisabled(), true);
          await composer.press("Enter");
        }
        assert.equal(uploadWrites, 0);
        assert.equal(writes.some(path => /\/chat\/send$|message-send|main-input|agent-dispatch/.test(path)), false);
        const geometry = await preparation.evaluate(element => ({ panelWidth: element.getBoundingClientRect().width, headingSize: getComputedStyle(element.querySelector("h2")).fontSize, runningAnimations: [...element.querySelectorAll(".animate-spin")].map(icon => getComputedStyle(icon).animationName), horizontalOverflow: document.documentElement.scrollWidth > innerWidth, sectionOverflow: element.scrollWidth > element.clientWidth }));
        assert.equal(geometry.horizontalOverflow, false);
        assert.equal(geometry.sectionOverflow, false);
        assert.ok(geometry.runningAnimations.some(name => name !== "none"));
        await page.screenshot({ path: resolve(out, `${scenario}-${width}-preparing.png`) });
        phase = "ready";
        if (scenario.endsWith("upload")) {
          const dialog = page.getByRole("dialog", { name: "上传资料", exact: true });
          await dialog.waitFor();
          await page.waitForFunction(() => document.querySelector('[role="dialog"] progress')?.getAttribute("value") === "0");
          await assert.rejects(() => dialog.getByRole("button", { name: "完成", exact: true }).click({ timeout: 300 }));
          await uploadStarted;
          assert.equal(uploadWrites, 1);
          assert.equal(await dialog.locator(".animate-spin").count(), 1);
          await page.screenshot({ path: resolve(out, `${scenario}-${width}-uploading.png`) });
          finishUpload();
          await page.waitForFunction(() => document.querySelector('[role="dialog"] progress')?.getAttribute("value") === "2");
          await dialog.getByRole("button", { name: "完成", exact: true }).click();
        }
        await preparation.waitFor({ state: "hidden" });
        await composer.waitFor();
        if (scenario !== "project-create") assert.equal(await composer.innerText(), "保留资源准备前的草稿");
        if (scenario.endsWith("upload")) await page.getByLabel("已上传的任务资料", { exact: true }).getByText("brief.md", { exact: true }).waitFor();
        assert.equal(writes.some(path => /\/chat\/send$|message-send|main-input|agent-dispatch/.test(path)), false);
        assert.ok(writes.every(path => ["/api/v1/chat/projects/create", "/api/v1/chat/conversation-prepare", "/api/v1/chat/project-main-bind", "/api/v1/chat/session-repository-clone-start", "/api/v1/chat/session-file-edit"].includes(path)), `Unexpected writes: ${writes.join(", ")}`);
        assert.equal(writes.filter(path => path.endsWith("conversation-prepare")).length, 1);
        await page.screenshot({ path: resolve(out, `${scenario}-${width}-ready.png`) });
        report.scenarios.push({ scenario, width, writes, uploadWrites, ...geometry });
      } catch (error) {
        await page.screenshot({ path: resolve(out, `${scenario}-${width}-failure.png`) });
        await writeFile(resolve(out, `${scenario}-${width}-failure.txt`), await page.locator("body").innerText());
        throw error;
      } finally { finishUpload?.(); await context.close(); }
    }
  }
  assert.deepEqual(report.pageErrors, []);
} finally {
  await writeFile(resolve(out, "report.json"), JSON.stringify(report, null, 2));
  await browser.close();
}
console.log(JSON.stringify({ verified: report.scenarios.length, pageErrors: report.pageErrors.length, report: resolve(out, "report.json") }));

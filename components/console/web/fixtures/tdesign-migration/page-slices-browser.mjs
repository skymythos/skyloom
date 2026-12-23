// P1 TDesign 迁移的真实页面切片浏览器验收：production 构建 + 真实路由 + 隔离 API 夹具。
//
// 覆盖两个代表页面：
//   1) 能力市场列表 /w/fixture-workspace/marketplace        —— PageFrame + PageHeader + 搜索 + SelectControl + Table + 分页
//   2) 工作区设置   /w/fixture-workspace/workspace-settings —— PageFrame + PageSection + PageFormField + 唯一保存按钮
//
// 用法（在 components/console/web 下，vite preview 已在 PREVIEW_URL 提供 dist）：
//   PLAYWRIGHT_MODULE="$PWD/../../../.fusion/local-verify/tools/node_modules/playwright-core" \
//   FUSION_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
//   PREVIEW_URL=http://127.0.0.1:4328 RUN_LABEL=tdesign-p1 \
//   node fixtures/tdesign-migration/page-slices-browser.mjs
//
// 注意：playwright-core 在 <repo>/.fusion/local-verify/tools/node_modules（从 components/console/web 上溯三级），
// 不是 components/.fusion；任务书里的 "$PWD/../../.fusion" 路径不存在，已在实测中修正。
//
// 边界：全部 /api/v1 响应使用隔离夹具；所有写请求都被拒绝并记入 report.json；不启动控制面。
// 夹具形状依据 src/lib/types.ts、src/lib/http-api.ts、src/lib/workspace-settings-api.ts 与 src/api/operation-map.ts。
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
// fixtures/tdesign-migration -> web -> console -> components -> <repo>，与 workspace-chat-browser.mjs 同一输出根。
const out = resolve(here, `../../../../../output/playwright/tdesign-page-slices/${label}`);
const base = process.env.PREVIEW_URL || "http://127.0.0.1:4328";
const chrome = process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const workspaceId = "fixture-workspace";
const stamp = "2026-10-26T00:00:00Z";

// ---------------------------------------------------------------- 夹具（真实类型形状）

const identity = {
  userId: "fixture-user",
  displayName: "Fixture User",
  email: "fixture@example.com",
  status: "active",
  isAdmin: false,
  isSystemAdmin: false,
  platformRole: "member",
  // workspace_admin：让工作区设置页走 allowed=true 分支，并让列表页出现真实页头动作按钮。
  workspaceMemberships: [{ workspaceId, workspaceName: "Fixture Workspace", workspacePublic: false, role: "workspace_admin" }],
  organizations: [],
  organizationMemberships: [],
};

const accountProfile = {
  userId: identity.userId,
  displayName: identity.displayName,
  title: "",
  department: "",
  employeeId: "",
  manager: "",
  timezone: "Asia/Shanghai",
  language: "zh-CN",
  theme: "light",
  taskNotifications: true,
  approvalNotifications: true,
  revision: 1,
  userRevision: 1,
  updatedAt: stamp,
};

const onboardingState = { version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: false };

const workspaceMetadata = { id: workspaceId, name: "Fixture Workspace", description: "验收用工作区描述", revision: 7, status: "active" };

function capabilityRelease(name, version, publishedAt) {
  const manifest = { apiVersion: "fusion.io/v1alpha1", kind: "skill", name, owner: "Fixture User", version, raw: "" };
  return { version, sha256: `sha256:${name}-${version}`, manifest, manifestSha256: `sha256:manifest-${name}-${version}`, size: 2048, publishedAt };
}

function publishedSkill({ id, name, displayName, owner, description, categories, publishedAt }) {
  return {
    ownerUserId: identity.userId,
    id,
    scope: "public",
    kind: "skill",
    name,
    displayName,
    owner,
    releases: [capabilityRelease(name, "1.0.0", publishedAt)],
    tags: { description, categories },
    tagRevision: 1,
  };
}

// Capability（src/lib/types.ts:1278）—— 列表页 skill 视图的真实行来源。
const capabilities = [
  publishedSkill({ id: "fixture-skill-review", name: "code-review", displayName: "代码审查", owner: "Fixture User", description: "按团队规范审查变更并给出分级问题清单。", categories: "代码生成,质量保障", publishedAt: "2026-10-20T02:00:00Z" }),
  publishedSkill({ id: "fixture-skill-report", name: "weekly-report", displayName: "周报生成", owner: "Platform Team", description: "汇总任务与产物，生成可交付的周报草稿。", categories: "数据分析", publishedAt: "2026-10-21T02:00:00Z" }),
  publishedSkill({ id: "fixture-skill-onboard", name: "onboarding-guide", displayName: "入职引导", owner: "Platform Team", description: "为新成员提供工作区入口与常见问题指引。", categories: "知识整理", publishedAt: "2026-10-22T02:00:00Z" }),
];

// SkillDraftSummaryView 的原始 wire 形状（src/lib/http-api.ts:1572 / 1622）。
const skillDraftSummaries = [
  { id: "fixture-skill-draft", name: "fixture-skill-draft", displayName: "草稿 · 发布检查清单", owner: "Fixture User", scope: "public", revision: 3, sourceKind: "platform", updatedAt: "2026-10-23T02:00:00Z", validation: { version: "0.1.0" } },
];

// MarketplaceAsset（src/lib/types.ts:1357）—— 列表页 public 范围内的真实资产行来源。
const publicSkillAsset = {
  id: "fixture-asset-skill",
  kind: "skill",
  name: "fixture-asset-skill",
  displayName: "资产 · 会议纪要整理",
  scope: "public",
  status: "active",
  authorUserId: identity.userId,
  authorDisplayName: identity.displayName,
  maintainerUserIds: [identity.userId],
  releases: [
    {
      id: "fixture-asset-release",
      assetId: "fixture-asset-skill",
      version: "1.0.0",
      scope: "public",
      content: { description: "从会议录音整理结构化纪要并归档。", tags: ["自动化", "会议"] },
      digest: "sha256:fixture-asset-release",
      notes: "",
      publishedBy: identity.userId,
      publishedByDisplayName: identity.displayName,
      publishedAt: "2026-10-24T02:00:00Z",
    },
  ],
  latestVersion: "1.0.0",
  tagRevision: 1,
  revision: 1,
  createdAt: "2026-10-19T02:00:00Z",
  updatedAt: "2026-10-24T02:00:00Z",
};

/** 只读接口夹具。返回 { matched, data }；matched=false 的 GET 会记入 report.unhandledRequests。 */
function apiFixture(pathname, search) {
  const kind = search.get("kind");
  if (pathname === "/api/v1/auth/me") return { matched: true, data: identity };
  if (pathname === "/api/v1/account/profile-get") return { matched: true, data: accountProfile };
  if (pathname === "/api/v1/account/onboarding-get") return { matched: true, data: onboardingState };
  if (pathname === "/api/v1/account/onboarding-hidden-connectors") return { matched: true, data: { ids: [] } };
  if (pathname === "/api/v1/development-environment/list") return { matched: true, data: [] };
  if (pathname === "/api/v1/notification/list") return { matched: true, data: [] };
  if (pathname === "/api/v1/role-im/identity/status") return { matched: true, data: { bound: false } };
  if (pathname === "/api/v1/chat/conversation-list") return { matched: true, data: [] };
  // 工作区设置页：getWorkspaceSettings -> workspace.get。
  if (pathname === "/api/v1/workspace/get") return { matched: true, data: workspaceMetadata };
  // 能力市场列表页：listCapabilities / listSkillDrafts / listMarketplaceAssets。
  if (pathname === "/api/v1/capability/list") return { matched: true, data: kind === "skill" ? capabilities : [] };
  if (pathname === "/api/v1/capability/skill-draft-list") return { matched: true, data: skillDraftSummaries };
  if (pathname === "/api/v1/marketplace/asset-list") {
    const scope = search.get("scope");
    const data = scope === "public" && kind === "skill" ? [publicSkillAsset] : [];
    return { matched: true, data };
  }
  // listGitConnectors 走 listAllPages，需要 envelope.total 是安全整数；本页仅在创建对话框里读取，初始渲染不会请求。
  if (pathname === "/api/v1/git-connector/list-available") return { matched: true, data: [], total: 0 };
  return { matched: false, data: [] };
}

// ---------------------------------------------------------------- 采集与断言

const PAGES = [
  { name: "marketplace", path: `/w/${workspaceId}/marketplace?type=skill&scope=public`, h1: "Marketplace", pageToolbarInSource: false },
  { name: "workspace-settings", path: `/w/${workspaceId}/workspace-settings`, h1: "基本信息", pageToolbarInSource: false },
];
const COMBOS = [
  { theme: "light", density: "compact" },
  { theme: "dark", density: "compact" },
  { theme: "light", density: "comfortable" },
  { theme: "dark", density: "comfortable" },
];
const VIEWPORTS = [
  { name: "1024x900", width: 1024, height: 900 },
  { name: "1440x900", width: 1440, height: 900 },
  { name: "1920x1080", width: 1920, height: 1080 },
  { name: "2300x900", width: 2300, height: 900 },
  { name: "1440x600", width: 1440, height: 600 },
];
// 两页共用的外壳依赖（OnboardingGate / ProductShell / ConsoleStateConnection）。
const SHARED_ENDPOINTS = [
  "GET /api/v1/auth/me（AuthIdentity，workspaceMemberships 含 fixture-workspace 且角色 workspace_admin）",
  "GET /api/v1/account/onboarding-get（OnboardingState，setupCompleted=true，避免跳 onboarding）",
  "GET /api/v1/account/onboarding-hidden-connectors（{ ids: [] }）",
  "GET /api/v1/account/profile-get（AccountProfile）",
  "GET /api/v1/notification/list（WorkspaceNotification[]，空）",
  "GET /api/v1/role-im/identity/status（{ bound: false }）",
  "GET /api/v1/development-environment/list（DevelopmentEnvironment[]，空）",
  "GET /api/v1/chat/conversation-list（ChatConversation[]，空）",
  "GET /api/v1/console/state-events（404：ConsoleStateConnection 直接落 legacy，不重试）",
];
const ENDPOINT_DOCS = {
  marketplace: [
    ...SHARED_ENDPOINTS,
    "GET /api/v1/capability/list?kind=skill（Capability[]：3 条 public skill，含 releases/tags）",
    "GET /api/v1/capability/skill-draft-list（RawSkillDraftSummary[]：1 条 public 草稿，用于 mergeSkillCatalog）",
    "GET /api/v1/marketplace/asset-list?scope=public&kind=skill（MarketplaceAsset[]：1 条 public skill 资产；self/workspace 返回空数组）",
    "GET /api/v1/git-connector/list-available（envelope data: [] + total: 0；列表首屏不请求，兼容 listAllPages）",
  ],
  "workspace-settings": [
    ...SHARED_ENDPOINTS,
    "GET /api/v1/workspace/get（WorkspaceMetadata：id/name/description/revision/status）",
  ],
};

// TDesign 控件高度取自真实渲染的 --td-comp-size-m，圆角取自 Fusion 升级后的 --td-radius-default (6px)。
const expectedControlRadius = 6;

const report = {
  generatedAt: new Date().toISOString(),
  previewUrl: base,
  label,
  category: "tdesign-migration-page-slices",
  endpoints: ENDPOINT_DOCS,
  requests: [],
  pageErrors: [],
  rejectedWrites: [],
  unhandledRequests: [],
  runs: [],
  assertions: {},
  failures: [],
};

const browser = await chromium.launch({ executablePath: chrome, headless: true });
await mkdir(out, { recursive: true });
const requestedPaths = new Set();
let currentRunLabel = "startup";

function fail(message) {
  report.failures.push(`${currentRunLabel}: ${message}`);
}

function recordRequest(request) {
  const url = new URL(request.url());
  const entry = `${request.method()} ${url.pathname}${url.search}`;
  if (!requestedPaths.has(entry)) {
    requestedPaths.add(entry);
    report.requests.push(entry);
  }
  return url;
}

async function installRoutes(context) {
  // 先注册兜底拦截，再注册 /api/v1：Playwright 后注册的 handler 优先匹配。
  await context.route("**/*", async route => {
    if (route.request().method() === "GET") return route.continue();
    const url = new URL(route.request().url());
    report.rejectedWrites.push(`${route.request().method()} ${url.pathname}`);
    return route.abort();
  });
  await context.route("**/api/v1/**", async route => {
    const request = route.request();
    const url = recordRequest(request);
    // ConsoleStateConnection 读 /api/v1/console/state-events；404 会直接落到 legacy 模式，不重试。
    // 避免返回 JSON 200 触发 StateProtocolError / 轮询，影响页面稳定与截图。
    if (url.pathname === "/api/v1/console/state-events") return route.fulfill({ status: 404, body: "" });
    if (request.method() !== "GET") {
      report.rejectedWrites.push(`${request.method()} ${url.pathname}`);
      return route.fulfill({ status: 405, contentType: "application/json", body: JSON.stringify({ code: "fixture.read_only", info: "Writes are blocked by fixture", data: null }) });
    }
    const { matched, data, total } = apiFixture(url.pathname, url.searchParams);
    if (!matched && !report.unhandledRequests.includes(url.pathname)) report.unhandledRequests.push(url.pathname);
    return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ code: "ok", info: "", data, ...(typeof total === "number" ? { total } : {}) }) });
  });
}

async function capture(page, name) {
  const file = `tdesign-slices-${name}.png`;
  await page.screenshot({ path: resolve(out, file), fullPage: true });
  return file;
}

async function waitForPage(page, pageName) {
  await page.locator("main h1").first().waitFor({ timeout: 30000 });
  if (pageName === "marketplace") {
    await page.waitForFunction(() => {
      const table = document.querySelector("main table");
      return Boolean(table && table.querySelectorAll("tbody tr").length > 0);
    }, undefined, { timeout: 30000 });
  } else {
    await page.getByRole("textbox", { name: "工作区名称", exact: true }).waitFor({ timeout: 30000 });
  }
}

async function measure(page) {
  return page.evaluate(() => {
    const clean = element => (element ? (element.textContent ?? "").replace(/\s+/g, " ").trim() : null);
    const root = document.documentElement;
    const main = document.querySelector("main");
    const inputs = [...document.querySelectorAll("main input.t-input")];
    const firstInput = inputs[0] ?? null;
    const inputStyle = firstInput ? getComputedStyle(firstInput) : null;
    const buttons = [...document.querySelectorAll("main button.t-button")];
    const firstButton = buttons[0] ?? null;
    const buttonStyle = firstButton ? getComputedStyle(firstButton) : null;
    const triggers = [...document.querySelectorAll('[data-slot="select-trigger"]')];
    const table = document.querySelector("main table");
    const pagination = document.querySelector('nav[aria-label="资源分页"]');
    return {
      url: `${location.pathname}${location.search}`,
      theme: root.dataset.theme,
      themePreference: root.dataset.themePreference,
      themeMode: root.getAttribute("theme-mode"),
      density: root.dataset.density,
      lang: root.lang,
      h1: [...document.querySelectorAll("h1")].map(clean),
      h1Count: document.querySelectorAll("h1").length,
      mainCount: document.querySelectorAll("main").length,
      mainContent: Boolean(document.getElementById("main-content")),
      pageFrame: (() => {
        // PageFrame 组件把 data-slot 放在最前，页面传入的 data-slot（如 workspace-settings-page）会覆盖它；
        // 这里按“PageFrame 的 data-variant=catalog + 页面框架槽位类名”识别真实渲染，而不是放宽为任意 div。
        const nodes = [...document.querySelectorAll('[data-slot="page-frame"], [data-slot="workspace-settings-page"]')];
        return {
          count: nodes.length,
          details: nodes.map(node => ({ slot: node.getAttribute("data-slot"), variant: node.getAttribute("data-variant"), className: String(node.className) })),
          variantOk: nodes.some(node => node.getAttribute("data-variant") === "catalog" && /(?:^|\s)px-7(?:\s|$)/.test(node.className) && /(?:^|\s)py-6(?:\s|$)/.test(node.className)),
        };
      })(),
      pageHeader: document.querySelectorAll('[data-slot="page-header"]').length,
      pageToolbar: document.querySelectorAll('[data-slot="page-toolbar"]').length,
      pageColumn: document.querySelectorAll('[data-slot="page-column"]').length,
      pageSection: document.querySelectorAll('[data-slot="page-section"]').length,
      pageFormField: document.querySelectorAll('[data-slot="page-form-field"]').length,
      searchInput: (() => {
        const input = document.querySelector('main input.t-input[aria-label*="搜索"]');
        return input ? { ariaLabel: input.getAttribute("aria-label"), className: input.className, value: input.value } : null;
      })(),
      tdesignInputCount: inputs.length,
      inputStyle: inputStyle && {
        height: inputStyle.height,
        fontFamily: inputStyle.fontFamily,
        fontSize: inputStyle.fontSize,
        lineHeight: inputStyle.lineHeight,
        backgroundColor: inputStyle.backgroundColor,
        color: inputStyle.color,
        borderRadius: inputStyle.borderTopLeftRadius,
        borderTopWidth: inputStyle.borderTopWidth,
        borderTopColor: inputStyle.borderTopColor,
        borderTopStyle: inputStyle.borderTopStyle,
        boxSizing: inputStyle.boxSizing,
      },
      // TDesign token 桥接证据：--td-comp-size-m / --td-radius-default 是否解析到 Fusion 刻度。
      tdesignTokens: (() => {
        const rootStyle = getComputedStyle(document.documentElement);
        const probe = document.createElement("div");
        probe.style.cssText = "position:absolute;left:-9999px;top:0;height:var(--td-comp-size-m);width:1px";
        document.body.append(probe);
        const compSizeMPx = Number.parseFloat(getComputedStyle(probe).height);
        probe.remove();
        return {
          spacing: rootStyle.getPropertyValue("--spacing").trim(),
          compSizeM: rootStyle.getPropertyValue("--td-comp-size-m").trim(),
          compSizeMPx: Number.isFinite(compSizeMPx) ? compSizeMPx : null,
          radiusDefault: rootStyle.getPropertyValue("--td-radius-default").trim(),
          radiusLg: rootStyle.getPropertyValue("--radius-lg").trim(),
          brandColor: rootStyle.getPropertyValue("--td-brand-color").trim(),
          fontFamilyToken: rootStyle.getPropertyValue("--td-font-family").trim().slice(0, 120),
          primaryFontFamily: rootStyle.getPropertyValue("--font-ui").split(",")[0].trim().replace(/^"|"$/g, ""),
          borderLevel2: rootStyle.getPropertyValue("--td-border-level-2-color").trim(),
        };
      })(),
      selectTriggerCount: triggers.length,
      selectTriggerLabels: triggers.map(trigger => trigger.getAttribute("aria-label")),
      tableCount: document.querySelectorAll("main table").length,
      tableAriaLabel: table ? table.getAttribute("aria-label") : null,
      tableRows: table ? table.querySelectorAll("tbody tr").length : 0,
      pagination: pagination && {
        text: clean(pagination),
        ariaLabel: pagination.getAttribute("aria-label"),
        currentPage: clean(pagination.querySelector('[aria-current="page"]')) ?? null,
        buttonCount: pagination.querySelectorAll("button").length,
      },
      pageButtonCount: buttons.length,
      tButtonClasses: buttons.map(button => ({ text: clean(button), className: String(button.className), disabled: button.disabled })),
      firstButtonStyle: buttonStyle && {
        height: buttonStyle.height,
        backgroundColor: buttonStyle.backgroundColor,
        color: buttonStyle.color,
        fontFamily: buttonStyle.fontFamily,
        borderRadius: buttonStyle.borderTopLeftRadius,
      },
      textareaCount: document.querySelectorAll("main textarea.t-textarea__inner").length,
      textareaStyle: (() => {
        const textarea = document.querySelector("main textarea.t-textarea__inner");
        if (!textarea) return null;
        const style = getComputedStyle(textarea);
        return {
          className: String(textarea.className),
          height: style.height,
          minHeight: style.minHeight,
          fontFamily: style.fontFamily,
          fontSize: style.fontSize,
          backgroundColor: style.backgroundColor,
          borderRadius: style.borderTopLeftRadius,
          borderTopWidth: style.borderTopWidth,
          borderTopColor: style.borderTopColor,
        };
      })(),
      formCount: document.querySelectorAll("main form").length,
      formControls: document.querySelectorAll("main form input, main form textarea").length,
      workspaceNameValue: document.querySelector("main form input.t-input")?.value ?? null,
      workspaceDescriptionValue: document.querySelector("main form textarea.t-textarea__inner")?.value ?? null,
      document: { scrollWidth: root.scrollWidth, clientWidth: root.clientWidth, scrollHeight: root.scrollHeight, innerWidth, innerHeight },
      horizontalOverflow: root.scrollWidth - root.clientWidth,
      mainExists: Boolean(main),
    };
  });
}

for (const combo of COMBOS) {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    colorScheme: combo.theme === "dark" ? "dark" : "light",
    reducedMotion: "reduce",
    deviceScaleFactor: 1,
  });
  await context.addInitScript(({ theme, density }) => {
    window.localStorage.setItem("fusion-theme", theme);
    window.localStorage.setItem("fusion-density", density);
    window.localStorage.setItem("fusion-language", "zh-CN");
  }, combo);
  await installRoutes(context);

  for (const pageSpec of PAGES) {
    for (const viewport of VIEWPORTS) {
      currentRunLabel = `${pageSpec.name}/${combo.theme}/${combo.density}/${viewport.name}`;
      const page = await context.newPage();
      const run = { page: pageSpec.name, theme: combo.theme, density: combo.density, viewport, url: `${base}${pageSpec.path}`, screenshot: null, checks: {}, styles: {}, ok: true };
      page.on("pageerror", error => {
        report.pageErrors.push(`${currentRunLabel}: ${error.message}`);
        run.ok = false;
      });
      try {
        await page.setViewportSize({ width: viewport.width, height: viewport.height });
        await page.goto(run.url, { waitUntil: "domcontentloaded" });
        await waitForPage(page, pageSpec.name);
        const measured = await measure(page);
        const saveButtonCount = pageSpec.name === "workspace-settings"
          ? await page.getByRole("button", { name: "保存设置", exact: true }).count()
          : null;
        const headingText = await page.getByRole("heading", { level: 1 }).allInnerTexts().then(values => values.map(value => value.replace(/\s+/g, " ").trim()));

        run.checks = {
          ready: pageSpec.name === "marketplace" ? measured.tableRows > 0 : measured.formControls > 0,
          h1Count: await page.getByRole("heading", { level: 1 }).count(),
          headingText,
          mainExists: measured.mainExists,
          mainContent: measured.mainContent,
          horizontalOverflow: measured.horizontalOverflow,
          document: measured.document,
          pageFrame: measured.pageFrame,
          pageHeader: measured.pageHeader,
          pageToolbar: measured.pageToolbar,
          pageColumn: measured.pageColumn,
          pageSection: measured.pageSection,
          pageFormField: measured.pageFormField,
          tdesignInputCount: measured.tdesignInputCount,
          textareaCount: measured.textareaCount,
          searchInput: measured.searchInput,
          selectTriggerCount: measured.selectTriggerCount,
          selectTriggerLabels: measured.selectTriggerLabels,
          tableCount: measured.tableCount,
          tableAriaLabel: measured.tableAriaLabel,
          tableRows: measured.tableRows,
          pagination: measured.pagination,
          formControls: measured.formControls,
          saveButtonCount,
          workspaceNameValue: measured.workspaceNameValue,
          workspaceDescriptionValue: measured.workspaceDescriptionValue,
          tButtonCount: measured.pageButtonCount,
          theme: { dataset: measured.theme, preference: measured.themePreference, themeMode: measured.themeMode, density: measured.density, lang: measured.lang },
        };
        run.styles = { input: measured.inputStyle, textarea: measured.textareaStyle, firstButton: measured.firstButtonStyle, tButtonClasses: measured.tButtonClasses, tdesignTokens: measured.tdesignTokens };
        run.screenshot = `tdesign-slices-${pageSpec.name}-${combo.theme}-${combo.density}-${viewport.name}.png`;
        await page.screenshot({ path: resolve(out, run.screenshot), fullPage: true });

        // ---- 断言 2：h1 恰好 1 个且文本非空，main 存在
        if (run.checks.h1Count !== 1) fail(`h1 count = ${run.checks.h1Count}`);
        if (!headingText.length || !headingText[0]) fail(`h1 text empty: ${JSON.stringify(headingText)}`);
        else if (headingText[0] !== pageSpec.h1) fail(`h1 text = ${JSON.stringify(headingText[0])}, expected ${JSON.stringify(pageSpec.h1)}`);
        if (!measured.mainExists) fail("main element missing");
        if (!measured.mainContent) fail("#main-content missing");
        // ---- 断言 5：无横向溢出
        if (measured.horizontalOverflow !== 0) fail(`horizontal overflow = ${measured.horizontalOverflow}px (${JSON.stringify(measured.document)})`);
        // ---- 主题与密度确实生效（TDesign 读 theme-mode）
        if (measured.theme !== combo.theme) fail(`data-theme = ${measured.theme}, expected ${combo.theme}`);
        if (measured.themeMode !== combo.theme) fail(`theme-mode = ${measured.themeMode}, expected ${combo.theme}`);
        if (measured.density !== combo.density) fail(`data-density = ${measured.density}, expected ${combo.density}`);
        // ---- 真实页面框架（PageFrame 组件；workspace-settings 用 data-slot 覆盖做页面标记）
        if (measured.pageFrame.count !== 1) fail(`page-frame count = ${measured.pageFrame.count} (${JSON.stringify(measured.pageFrame.details)})`);
        else if (!measured.pageFrame.variantOk) fail(`page-frame variant/classes mismatch: ${JSON.stringify(measured.pageFrame.details)}`);
        if (measured.pageHeader !== 1) fail(`page-header count = ${measured.pageHeader}`);
        // ---- 断言 6：computed style
        const inputStyle = measured.inputStyle;
        const expectedHeight = measured.tdesignTokens.compSizeMPx;
        const primaryFont = measured.tdesignTokens.primaryFontFamily;
        if (!inputStyle) fail("input.t-input missing inside main");
        else {
          if (expectedHeight === null || Math.abs(Number.parseFloat(inputStyle.height) - expectedHeight) > 0.8) fail(`input height = ${inputStyle.height}, expected ≈${expectedHeight}px (${combo.density})`);
          if (!primaryFont || !inputStyle.fontFamily.includes(primaryFont)) fail(`input font-family = ${inputStyle.fontFamily}, expected ${primaryFont}`);
          if (Math.abs(Number.parseFloat(inputStyle.borderRadius) - expectedControlRadius) > 0.6) fail(`input border-radius = ${inputStyle.borderRadius}, expected ≈${expectedControlRadius}px`);
        }
        if (measured.firstButtonStyle) {
          if (Math.abs(Number.parseFloat(measured.firstButtonStyle.borderRadius) - expectedControlRadius) > 0.6) {
            fail(`button border-radius = ${measured.firstButtonStyle.borderRadius}, expected ≈${expectedControlRadius}px`);
          }
        }
        if (!measured.pageButtonCount) fail("no main button.t-button rendered");
        else {
          for (const button of measured.tButtonClasses) {
            if (!button.className.includes("t-button")) fail(`main button className lacks t-button: ${button.className}`);
          }
        }

        if (pageSpec.name === "marketplace") {
          // ---- 断言 3：搜索框 / SelectControl / Table 行 / 分页
          if (!measured.searchInput) fail("search input.t-input missing");
          else if (!String(measured.searchInput.ariaLabel).includes("搜索")) fail(`search aria-label = ${measured.searchInput.ariaLabel}`);
          if (measured.selectTriggerCount < 5) fail(`select trigger count = ${measured.selectTriggerCount}, expected >= 5 (分类/作者/筛选/排序/每页条数)`);
          for (const expected of ["资源分类", "作者", "筛选", "排序", "每页条数"]) {
            if (!measured.selectTriggerLabels.includes(expected)) fail(`select trigger aria-label missing: ${expected} (actual ${JSON.stringify(measured.selectTriggerLabels)})`);
          }
          if (measured.tableCount !== 1) fail(`table count = ${measured.tableCount}`);
          if (measured.tableAriaLabel !== "能力目录") fail(`table aria-label = ${measured.tableAriaLabel}`);
          if (measured.tableRows <= 0) fail(`table rows = ${measured.tableRows}`);
          else if (measured.tableRows < 4) fail(`table rows = ${measured.tableRows}, expected >= 4（3 published + 1 草稿 + 1 资产）`);
          if (!measured.pagination) fail("pagination nav missing");
          else if (measured.pagination.buttonCount < 3) fail(`pagination button count = ${measured.pagination.buttonCount}`);
          // 页面源码的工具栏是 <section> 内的 flex div，没有 PageToolbar 组件；见 assertions.pageToolbarNote。
          run.checks.pageToolbarGap = measured.pageToolbar === 0;
        } else {
          // ---- 断言 4：PageSection + PageFormField 表单与唯一保存按钮
          if (measured.pageSection < 1) fail(`page-section count = ${measured.pageSection}`);
          if (measured.pageFormField < 2) fail(`page-form-field count = ${measured.pageFormField}, expected 2（名称/描述）`);
          if (measured.pageColumn !== 1) fail(`page-column count = ${measured.pageColumn}`);
          if (measured.formControls <= 0) fail(`form controls = ${measured.formControls}`);
          if (measured.textareaCount !== 1) fail(`textarea.t-textarea__inner count = ${measured.textareaCount}`);
          if (saveButtonCount !== 1) fail(`save button (可访问名称 保存设置) count = ${saveButtonCount}`);
          if (measured.workspaceNameValue !== workspaceMetadata.name) fail(`workspace name input value = ${measured.workspaceNameValue}`);
          if (measured.workspaceDescriptionValue !== workspaceMetadata.description) fail(`workspace description value = ${measured.workspaceDescriptionValue}`);
          // 真实交互：编辑名称后保存按钮变为可用，且仍然只有 1 个；只改前端草稿，不提交、不产生写请求。
          const nameInput = page.getByRole("textbox", { name: "工作区名称", exact: true });
          await nameInput.fill(`${workspaceMetadata.name} 2`);
          const saveButton = page.getByRole("button", { name: "保存设置", exact: true });
          run.checks.saveButtonAfterEdit = { count: await saveButton.count(), enabled: await saveButton.isEnabled(), disabled: await saveButton.isDisabled() };
          if (run.checks.saveButtonAfterEdit.count !== 1) fail(`save button after edit count = ${run.checks.saveButtonAfterEdit.count}`);
          if (!run.checks.saveButtonAfterEdit.enabled) fail("save button stayed disabled after editing workspace name");
          // 主按钮（可用态）的 TDesign 视觉证据：背景/边框/圆角/高度。
          run.styles.saveButtonAfterEdit = await saveButton.evaluate(element => {
            const style = getComputedStyle(element);
            return {
              className: String(element.className),
              disabled: element.disabled,
              height: style.height,
              backgroundColor: style.backgroundColor,
              color: style.color,
              borderTopWidth: style.borderTopWidth,
              borderTopColor: style.borderTopColor,
              borderRadius: style.borderTopLeftRadius,
              fontFamily: style.fontFamily,
            };
          });
          await capture(page, `${pageSpec.name}-${combo.theme}-${combo.density}-${viewport.name}-edited`);
        }
      } catch (error) {
        run.ok = false;
        run.error = String(error);
        fail(`run failed: ${String(error)}`);
        await page.screenshot({ path: resolve(out, `failure-${pageSpec.name}-${combo.theme}-${combo.density}-${viewport.name}.png`), fullPage: true }).catch(() => undefined);
      } finally {
        report.runs.push(run);
        await page.close();
      }
    }
  }
  await context.close();
}

// ---- 观测：TDesign 组件视觉是否被 Tailwind preflight（base 层）覆盖。
// 必须断言项只要求 height / font-family / t-button 类名，这些通过；但 Input/Textarea/主按钮的
// border / background-color / border-radius / font 在实测中被 preflight 覆盖，作为迁移缺口如实上报。
const pickRun = (page, theme, density, viewport) =>
  report.runs.find(run => run.page === page && run.theme === theme && run.density === density && run.viewport.name === viewport);
const chromeSample = pickRun("workspace-settings", "light", "compact", "1440x900");
const chromeInput = chromeSample?.styles.input ?? null;
const chromeTextarea = chromeSample?.styles.textarea ?? null;
const chromePrimaryButton = chromeSample?.styles.saveButtonAfterEdit ?? null;
const chromeTokens = chromeSample?.styles.tdesignTokens ?? null;
const isZero = value => value !== null && value !== undefined && Number.parseFloat(value) === 0;
const isTransparent = value => value === "rgba(0, 0, 0, 0)" || value === "transparent";
const chromeOverridden = Boolean(
  chromeInput && chromeTextarea && chromePrimaryButton && chromeTokens &&
  isZero(chromeInput.borderTopWidth) && isTransparent(chromeInput.backgroundColor) && isZero(chromeInput.borderRadius) &&
  isZero(chromeTextarea.borderTopWidth) && isTransparent(chromeTextarea.backgroundColor) && isZero(chromeTextarea.borderRadius) &&
  isZero(chromePrimaryButton.borderTopWidth) && isTransparent(chromePrimaryButton.backgroundColor) && isZero(chromePrimaryButton.borderRadius),
);
report.observations = {
  tdesignChromeOverridden: chromeOverridden,
  severity: chromeOverridden ? "visual-gap" : "none",
  summary: chromeOverridden
    ? "Tailwind preflight 压掉了 TDesign 视觉：border/background/border-radius/font 仍为 preflight 的元素级重置值。请检查 src/layers.css 的层序声明是否先于 styles.css 加载（tdesign 必须排在 base 之后、utilities 之前）。"
    : "TDesign 视觉已生效：preflight 的 border:0 solid / background-color:transparent / border-radius:0 / font:inherit 都被 tdesign 层覆盖；控件边框、底色、圆角、字号来自 TDesign token。层序由 src/layers.css 显式声明。",
  evidence: {
    sample: "workspace-settings/light/compact/1440x900",
    tokens: chromeTokens,
    input: chromeInput && {
      height: chromeInput.height,
      borderTopWidth: chromeInput.borderTopWidth,
      borderTopColor: chromeInput.borderTopColor,
      backgroundColor: chromeInput.backgroundColor,
      borderRadius: chromeInput.borderRadius,
      fontSize: chromeInput.fontSize,
    },
    textarea: chromeTextarea && {
      height: chromeTextarea.height,
      borderTopWidth: chromeTextarea.borderTopWidth,
      backgroundColor: chromeTextarea.backgroundColor,
      borderRadius: chromeTextarea.borderRadius,
    },
    primaryButtonEnabled: chromePrimaryButton && {
      className: chromePrimaryButton.className,
      disabled: chromePrimaryButton.disabled,
      height: chromePrimaryButton.height,
      backgroundColor: chromePrimaryButton.backgroundColor,
      borderTopWidth: chromePrimaryButton.borderTopWidth,
      borderRadius: chromePrimaryButton.borderRadius,
      color: chromePrimaryButton.color,
    },
  },
  impact:
    "输入框与文本域在 light/dark 下都呈无边框、无底色的裸文本外观；设置页主按钮“保存设置”（可用态）也没有填充背景和边框，" +
    "视觉上退化为纯文本；设置页输入框字号实测 16px（继承 body），未拿到 TDesign 的 --td-font-body-medium 字号。",
  notAFailure:
    "本次必须断言项（h1/main/PageFrame/PageHeader/搜索框/SelectControl/Table 行/分页/表单/唯一保存按钮/无横向溢出/" +
    "输入框高度 32.4px 与 36px/font-family system-ui/按钮 t-button 类名）全部通过；该观测作为视觉迁移缺口上报，不改源文件。",
  decisionNeeded:
    "需要 owner 决定：在 styles.css 中提高 TDesign 视觉层（例如把组件视觉规则放到 base 之上，或为 t-input/t-button 补回 border/background/radius/font 的 recipe），" +
    "本次任务只允许改 fixtures 文件，未修改 src/。",
};

// 观测说明跟随本次production样式，避免把P0历史缺口写成当前事实。
if (!chromeOverridden) {
  report.observations.impact = "本次样本的输入、文本域与可用主按钮保留TDesign边框、底色和圆角。";
  report.observations.notAFailure = "页面合同与TDesign样式检查均以本次production computed style为准。";
  report.observations.decisionNeeded = "无当前preflight覆盖缺口。";
}

// 可访问名称/标题的文案来源（src/lib/i18n 与 src/lib/i18n/*.ts 的 key → zh-CN 值），用于说明断言为何用这些名字。
report.i18nAnchors = {
  "product.marketplace": "Marketplace",
  "marketplace.skill": "Skill",
  "marketplace.search": "搜索 {{resource}}（resource=Skill，实测 aria-label=搜索 Skill）",
  "marketplace.directory": "能力目录（table aria-label）",
  "catalog.marketplacePage.searchByNameOrPurpose": "搜索 Skill名称或用途（placeholder）",
  "catalog.marketplacePage.resourceCategory": "资源分类",
  "catalog.marketplacePage.publisher": "作者",
  "catalog.marketplacePage.publicationStatusFilter": "筛选",
  "catalog.marketplacePage.sort": "排序",
  "catalog.catalogPagination.resourcePagination": "资源分页（nav aria-label）",
  "catalog.catalogPagination.itemsPerPage": "每页条数",
  "workspaceSettings.basic": "基本信息（h1 与 PageSection 标题）",
  "workspaceSettings.basicDescription": "让成员识别这个工作区。",
  "workspaceSettings.name": "工作区名称",
  "workspaceSettings.description": "工作区描述",
  "common.save": "保存设置（唯一保存按钮的可访问名称）",
};

report.assertions = {
  pageErrors: report.pageErrors.length,
  rejectedWrites: report.rejectedWrites.length,
  runs: report.runs.length,
  runsWithFailures: report.runs.filter(run => !run.ok).length,
  unhandledRequests: report.unhandledRequests,
  screenshots: report.runs.filter(run => run.screenshot).length,
  editedScreenshots: report.runs.filter(run => run.checks.saveButtonAfterEdit).length,
  gaps: [
    {
      page: "marketplace",
      item: "PageToolbar",
      status: "deviation",
      detail:
        "marketplace-page.tsx 的筛选工具栏是 <section aria-label=能力目录> 内的 flex div（搜索 Input + 4 个 SelectControl + 排序），" +
        "源码没有使用 components/product/page 的 PageToolbar 组件，因此实测 data-slot=page-toolbar 为 0。" +
        "验收按源码真实结构断言“搜索框 + SelectControl + Table + 分页”，未伪造 PageToolbar。",
    },
    {
      page: "workspace-settings",
      item: "PageFrame data-slot",
      status: "note",
      detail:
        "workspace-settings-page.tsx 给 PageFrame 传了 data-slot=\"workspace-settings-page\"，覆盖了组件默认的 data-slot=\"page-frame\"；" +
        "本脚本用 data-variant=catalog + 页面框架间距类（px-7/py-6）识别该元素，断言 PageFrame 真实渲染。",
    },
    {
      page: "marketplace",
      item: "/api/v1/git-connector/list-available",
      status: "note",
      detail: "listGitConnectors 只在创建 Skill/MCP 对话框中使用，列表首屏不会请求；夹具仍按 envelope + total 形状提供以便 listAllPages 兼容。",
    },
    {
      page: "both",
      item: "TDesign 组件视觉被 preflight 覆盖",
      status: chromeOverridden ? "visual-gap" : "resolved",
      detail: chromeOverridden ?
        "见 report.observations：input.t-input / textarea.t-textarea__inner / 主按钮的 border-width、background-color、border-radius 实测为 0/透明，" +
        "TDesign 组件 CSS 被 Tailwind preflight（base 层）压掉；必须断言项仍全部通过，此项需 owner 决定是否在 styles.css 调整层级或补 recipe。" : report.observations.summary,
    },
  ],
};
const reportPath = resolve(out, "report.json");
await writeFile(reportPath, JSON.stringify(report, null, 2));
await browser.close();

assert.ok(chromeInput && chromeTextarea && chromePrimaryButton, "Missing production style samples");
assert.equal(chromeOverridden, false, "Tailwind preflight overrides TDesign control styles");
assert.equal(report.pageErrors.length, 0, `Page errors: ${report.pageErrors.join("; ")}`);
assert.equal(report.rejectedWrites.length, 0, `Unexpected writes: ${report.rejectedWrites.join(", ")}`);
assert.equal(report.failures.length, 0, `Page slice failures: ${report.failures.join("; ")}`);
console.log(`TDesign page slices browser regression passed: ${reportPath}`);

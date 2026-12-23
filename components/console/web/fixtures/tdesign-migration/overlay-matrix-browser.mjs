// 浮层与选择器交互矩阵的浏览器验收（TD-OVERLAY-01 / TD-THEME-01 的浮层部分）。
//
// 验证对象是**真实共享控件**（components/ui 的 Dialog / Drawer / SelectControl），
// 渲染在 production 构建产物上并注入 production CSS，因此层序、token、z-index 与真实页面一致。
//
// 前置：
//   cd components/console/web
//   pnpm build
//   node fixtures/tdesign-migration/build-probes.mjs
// 用法：
//   PLAYWRIGHT_MODULE=<repo>/.fusion/local-verify/tools/node_modules/playwright-core \
//   FUSION_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
//   node fixtures/tdesign-migration/overlay-matrix-browser.mjs --out /tmp/overlay-matrix
//
// 覆盖（console-frontend.md「回归验收与证据」）：
//   宿主与组合：普通页面 / Dialog / Drawer / Drawer 内嵌 Dialog
//   桌面几何：1024/1440/1920/2300 宽 + 1440×600、1440×400 短窗口
//   真实滚动：mouse.wheel 上下，记录候选列表 scrollTop 前后变化；背景不随之滚动；模态保留滚动锁
//   键盘与关闭：方向键 + Enter 选择、Escape 逐层关闭、选择完成与键盘关闭后的回焦
//   受控状态：closeDisabled 时 Escape 与遮罩点击都被拒绝
//   层级：嵌套浮层的 z-index 与命中层一致
import { createServer } from "node:http";
import { mkdir, readdir, readFile, stat, writeFile } from "node:fs/promises";
import { existsSync } from "node:fs";
import { extname, join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

const here = resolve(".");
const repo = resolve(here, "../../..");
const args = process.argv.slice(2);
const argValue = (name, fallback) => {
  const index = args.indexOf(name);
  return index >= 0 && args[index + 1] ? args[index + 1] : fallback;
};
const outDir = resolve(argValue("--out", "/tmp/overlay-matrix"));
const siteRoot = resolve(here, "../../../.fusion/local-verify/probes");
const entry = join(siteRoot, "fixtures/tdesign-migration/overlay-matrix-probe.html");
if (!existsSync(entry)) {
  console.error(`缺少探针产物（${entry}），请先 pnpm build && node fixtures/tdesign-migration/build-probes.mjs`);
  process.exit(2);
}

const coreDir = process.env.PLAYWRIGHT_MODULE || join(repo, ".fusion/local-verify/tools/node_modules/playwright-core");
const { chromium } = await import(pathToFileURL(join(coreDir, "index.mjs")).href);
const executablePath = [process.env.FUSION_CHROME, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"]
  .filter(Boolean)
  .find((candidate) => existsSync(candidate));
if (!executablePath) {
  console.error("找不到 Chrome，请设置 FUSION_CHROME");
  process.exit(2);
}

const MIME = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" };
const server = createServer(async (request, response) => {
  const url = new URL(request.url, "http://127.0.0.1");
  const file = join(siteRoot, decodeURIComponent(url.pathname));
  if (!file.startsWith(siteRoot)) return response.writeHead(403).end();
  try {
    const body = await readFile(file);
    response.writeHead(200, { "content-type": MIME[extname(file)] ?? "application/octet-stream" });
    response.end(body);
  } catch {
    response.writeHead(404);
    response.end();
  }
});
await new Promise((done) => server.listen(0, "127.0.0.1", done));
const base = `http://127.0.0.1:${server.address().port}/fixtures/tdesign-migration/overlay-matrix-probe.html`;

// 注入 production CSS，并等 token 与 TDesign 的 0.2s 过渡结束再测量。
async function injectProductionCss(page) {
  const assetsDir = join(here, "dist/assets");
  const candidates = (await readdir(assetsDir)).filter((name) => name.startsWith("index-") && name.endsWith(".css"));
  if (candidates.length === 0) throw new Error(`未找到 production CSS，请先 pnpm build（${assetsDir}）`);
  const withSize = await Promise.all(candidates.map(async (name) => ({ name, size: (await stat(join(assetsDir, name))).size })));
  withSize.sort((a, b) => b.size - a.size);
  await page.addStyleTag({ content: await readFile(join(assetsDir, withSize[0].name), "utf8") });
  await page.waitForFunction(() => {
    const style = getComputedStyle(document.documentElement);
    return style.getPropertyValue("--td-comp-size-m").trim().length > 0 && style.getPropertyValue("--radius-lg").trim().length > 0;
  }, null, { timeout: 15000 });
  await page.waitForTimeout(450);
  return withSize[0].name;
}

const VIEWPORTS = [
  { name: "1024x900", width: 1024, height: 900 },
  { name: "1440x900", width: 1440, height: 900 },
  { name: "1920x1080", width: 1920, height: 1080 },
  { name: "2300x900", width: 2300, height: 900 },
  { name: "1440x600", width: 1440, height: 600 },
  { name: "1440x400", width: 1440, height: 400 },
];
const STATES = [
  { theme: "light", density: "compact" },
  { theme: "dark", density: "compact" },
  { theme: "light", density: "comfortable" },
  { theme: "dark", density: "comfortable" },
];

const failures = [];
const records = [];
function check(name, condition, detail) {
  if (!condition) failures.push({ name, detail });
  return Boolean(condition);
}

async function scrollState(page) {
  return page.evaluate(() => {
    const content = document.querySelector('[data-slot="select-content"]');
    const viewport = document.querySelector('[data-slot="select-viewport"]');
    const dialogBody = document.querySelector('[data-slot="dialog-body"]');
    const scroller = [content, viewport].find((node) => node && node.scrollHeight > node.clientHeight) ?? viewport ?? content;
    return {
      contentScrollTop: content ? content.scrollTop : null,
      contentScrollHeight: content ? content.scrollHeight : null,
      contentClientHeight: content ? content.clientHeight : null,
      viewportScrollTop: viewport ? viewport.scrollTop : null,
      viewportScrollHeight: viewport ? viewport.scrollHeight : null,
      viewportClientHeight: viewport ? viewport.clientHeight : null,
      scrollable: scroller ? scroller.scrollHeight > scroller.clientHeight : false,
      scrollerScrollTop: scroller ? scroller.scrollTop : null,
      dialogBodyScrollTop: dialogBody ? dialogBody.scrollTop : null,
      windowScrollY: window.scrollY,
      bodyOverflow: getComputedStyle(document.body).overflow,
    };
  });
}

async function zIndexOf(page, selector) {
  return page.$eval(selector, (node) => Number(getComputedStyle(node).zIndex) || 0).catch(() => null);
}

async function geometry(page, selector) {
  return page.$eval(selector, (node) => {
    const rect = node.getBoundingClientRect();
    return {
      left: Math.round(rect.left), top: Math.round(rect.top), right: Math.round(rect.right), bottom: Math.round(rect.bottom),
      width: Math.round(rect.width), height: Math.round(rect.height),
      viewportWidth: window.innerWidth, viewportHeight: window.innerHeight,
      documentOverflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
    };
  }).catch(() => null);
}

async function activeElementInfo(page) {
  return page.evaluate(() => {
    const active = document.activeElement;
    if (!active) return null;
    return {
      id: active.id || null,
      tag: active.tagName.toLowerCase(),
      insideDialog: Boolean(active.closest('[data-slot="dialog-content"]')),
      insideDrawer: Boolean(active.closest('[data-slot="drawer-content"]')),
      role: active.getAttribute("role"),
      label: active.getAttribute("aria-label"),
    };
  });
}

const browser = await chromium.launch({ executablePath, headless: true });
await mkdir(outDir, { recursive: true });

// ---------- 场景 A：页面内选择器（无模态）----------
async function scenarioPageSelect(page, state, viewport, record) {
  const trigger = page.getByRole("combobox", { name: "页面内候选" });
  await trigger.click();
  await page.waitForSelector('[data-slot="select-content"]', { state: "visible" });
  // popper 定位与入场动画结束后再取 boundingBox，否则鼠标会落到旧坐标上（实测会读不到滚动）。
  await page.waitForTimeout(220);
  const content = page.locator('[data-slot="select-content"]');

  const box = await content.boundingBox();
  const geometryResult = await geometry(page, '[data-slot="select-content"]');
  record.geometry = geometryResult;
  check("page-select 面板在视口内", geometryResult !== null
    && geometryResult.left >= 0 && geometryResult.top >= 0
    && geometryResult.right <= geometryResult.viewportWidth && geometryResult.bottom <= geometryResult.viewportHeight,
  geometryResult);
  check("page-select 无横向溢出", geometryResult !== null && geometryResult.documentOverflow === 0, geometryResult);

  // 真实滚轮：候选列表要真的滚动，背景不能跟着滚。
  const before = await scrollState(page);
  await page.mouse.move(box.x + Math.min(40, box.width / 2), box.y + 40);
  await page.mouse.wheel(0, 300);
  await page.waitForTimeout(200);
  const afterDown = await scrollState(page);
  await page.mouse.wheel(0, -300);
  await page.waitForTimeout(200);
  const afterUp = await scrollState(page);
  // P2 视觉基线：选择器触发器必须与已迁移到 t-input 的输入框在圆角与高度上一致。
  record.controlConsistency = await page.evaluate(() => {
    const read = (selector) => {
      const node = document.querySelector(selector);
      if (!node) return null;
      const style = getComputedStyle(node);
      return { borderRadius: style.borderRadius, height: style.height, fontFamily: style.fontFamily.split(",")[0].trim(), borderWidth: style.borderTopWidth };
    };
    return { selectTrigger: read('[data-slot="select-trigger"]'), input: read("input.t-input") };
  });
  check("选择器触发器与输入框圆角一致",
    record.controlConsistency.selectTrigger?.borderRadius === record.controlConsistency.input?.borderRadius,
    record.controlConsistency);
  check("选择器触发器与输入框高度一致",
    record.controlConsistency.selectTrigger?.height === record.controlConsistency.input?.height,
    record.controlConsistency);

  record.scroll = { before, afterDown, afterUp };
  check("page-select 候选可溢出", before.scrollable === true, before);
  check("page-select 滚轮向下推进 scrollTop", (afterDown.scrollerScrollTop ?? 0) > (before.scrollerScrollTop ?? 0), { before, afterDown: afterDown.scrollerScrollTop });
  check("page-select 滚轮向上回退 scrollTop", (afterUp.scrollerScrollTop ?? 0) < (afterDown.scrollerScrollTop ?? 0), { afterDown: afterDown.scrollerScrollTop, afterUp: afterUp.scrollerScrollTop });
  check("page-select 列表滚动不带动背景", afterDown.windowScrollY === before.windowScrollY, { before: before.windowScrollY, after: afterDown.windowScrollY });

  // 键盘：方向键 + Enter 选择，随后回焦触发器。
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await page.waitForTimeout(200);
  const closedAfterEnter = (await page.locator('[data-slot="select-content"]').count()) === 0
    || !(await page.locator('[data-slot="select-content"]').isVisible().catch(() => false));
  const activeAfterEnter = await activeElementInfo(page);
  record.keyboard = { closedAfterEnter, activeAfterEnter };
  check("page-select Enter 选择后关闭", closedAfterEnter, record.keyboard);
  check("page-select 选择后焦点回到触发器", activeAfterEnter?.role === "combobox", activeAfterEnter);

  // Escape 关闭并回焦。
  await trigger.click();
  await page.waitForSelector('[data-slot="select-content"]', { state: "visible" });
  // popper 定位与入场动画结束后再取 boundingBox，否则鼠标会落到旧坐标上（实测会读不到滚动）。
  await page.waitForTimeout(220);
  await page.keyboard.press("Escape");
  await page.waitForTimeout(200);
  const escapeClosed = !(await page.locator('[data-slot="select-content"]').isVisible().catch(() => false));
  const activeAfterEscape = await activeElementInfo(page);
  record.escape = { escapeClosed, activeAfterEscape };
  check("page-select Escape 关闭", escapeClosed, record.escape);
  check("page-select Escape 后回焦", activeAfterEscape?.role === "combobox", activeAfterEscape);
}

// ---------- 场景 B：Dialog 内选择器 ----------
async function scenarioDialogSelect(page, state, viewport, record) {
  const bodyOverflowBefore = await page.evaluate(() => getComputedStyle(document.body).overflow);
  await page.click("#open-dialog");
  await page.waitForSelector('[data-slot="dialog-content"]', { state: "visible" });
  const focusOnOpen = await activeElementInfo(page);
  const panelGeometry = await geometry(page, '[data-slot="dialog-content"]');
  record.dialog = { focusOnOpen, panelGeometry, bodyOverflowBefore };

  check("dialog 打开后焦点进入面板", focusOnOpen?.insideDialog === true, focusOnOpen);
  // 面板正文以选择器开头时，初始焦点应落在选择器触发器上（而不是关闭按钮）。
  check("dialog 初始焦点落在选择器触发器", focusOnOpen?.role === "combobox", focusOnOpen);
  check("dialog 面板在视口内", panelGeometry !== null
    && panelGeometry.left >= 0 && panelGeometry.top >= 0
    && panelGeometry.right <= panelGeometry.viewportWidth && panelGeometry.bottom <= panelGeometry.viewportHeight, panelGeometry);

  // Dialog 的层级在 positioner 包装层上（content 自身 z-index 为 auto/0）。
  const dialogZ = await zIndexOf(page, '[data-slot="dialog-positioner"]');
  await page.getByRole("combobox", { name: "Dialog 内候选" }).click();
  await page.waitForSelector('[data-slot="select-content"]', { state: "visible" });
  // popper 定位与入场动画结束后再取 boundingBox，否则鼠标会落到旧坐标上（实测会读不到滚动）。
  await page.waitForTimeout(220);
  const selectZ = await zIndexOf(page, '[data-slot="select-content"]');
  record.zIndex = { dialogZ, selectZ };
  check("dialog 内选择器层级高于面板", selectZ !== null && dialogZ !== null && selectZ > dialogZ, record.zIndex);

  const box = await page.locator('[data-slot="select-content"]').boundingBox();
  const before = await scrollState(page);
  await page.mouse.move(box.x + 30, box.y + 40);
  await page.mouse.wheel(0, 320);
  await page.waitForTimeout(200);
  const afterDown = await scrollState(page);
  record.dialogScroll = { before, afterDown };
  check("dialog 内候选滚轮生效", (afterDown.scrollerScrollTop ?? 0) > (before.scrollerScrollTop ?? 0),
    { before: before.scrollerScrollTop, afterDown: afterDown.scrollerScrollTop, scrollable: before.scrollable, bodyOverflow: afterDown.bodyOverflow });
  check("dialog 打开期间滚动被锁定", afterDown.bodyOverflow !== "visible", afterDown.bodyOverflow);
  check("dialog 内候选滚动不带动 dialog body", afterDown.dialogBodyScrollTop === before.dialogBodyScrollTop,
    { before: before.dialogBodyScrollTop, after: afterDown.dialogBodyScrollTop });

  // Escape 逐层：先关候选，再关 Dialog。
  await page.keyboard.press("Escape");
  await page.waitForTimeout(200);
  const selectClosed = !(await page.locator('[data-slot="select-content"]').isVisible().catch(() => false));
  const dialogStillOpen = await page.locator('[data-slot="dialog-content"]').isVisible().catch(() => false);
  record.escapeFirst = { selectClosed, dialogStillOpen };
  check("Escape 第一层只关候选", selectClosed && dialogStillOpen, record.escapeFirst);

  await page.keyboard.press("Escape");
  await page.waitForTimeout(250);
  const dialogClosed = !(await page.locator('[data-slot="dialog-content"]').isVisible().catch(() => false));
  const focusAfterClose = await activeElementInfo(page);
  const bodyOverflowAfter = await page.evaluate(() => getComputedStyle(document.body).overflow);
  record.escapeSecond = { dialogClosed, focusAfterClose, bodyOverflowAfter };
  check("Escape 第二层关闭 Dialog", dialogClosed, record.escapeSecond);
  check("Dialog 关闭后回焦触发按钮", focusAfterClose?.id === "open-dialog", focusAfterClose);
  check("Dialog 关闭后释放滚动锁", bodyOverflowAfter === bodyOverflowBefore, { bodyOverflowBefore, bodyOverflowAfter });
}

// ---------- 场景 C：Drawer → Dialog 内嵌 ----------
async function scenarioDrawerNestedDialog(page, state, viewport, record) {
  const bodyOverflowBefore = await page.evaluate(() => getComputedStyle(document.body).overflow);
  await page.click("#open-drawer");
  await page.waitForSelector('[data-slot="drawer-content"]', { state: "visible" });
  const drawerZ = await zIndexOf(page, '[data-slot="drawer-content"]');
  await page.click("#open-inner-dialog");
  await page.waitForSelector('[data-slot="dialog-content"]', { state: "visible" });
  const nestedDialogZ = await zIndexOf(page, '[data-slot="dialog-positioner"]');
  const nestedDialogGeometry = await geometry(page, '[data-slot="dialog-content"]');

  await page.getByRole("combobox", { name: "内层候选" }).click();
  await page.waitForSelector('[data-slot="select-content"]', { state: "visible" });
  // popper 定位与入场动画结束后再取 boundingBox，否则鼠标会落到旧坐标上（实测会读不到滚动）。
  await page.waitForTimeout(220);
  const selectZ = await zIndexOf(page, '[data-slot="select-content"]');
  record.nested = { drawerZ, nestedDialogZ, selectZ, nestedDialogGeometry, bodyOverflowBefore };
  check("嵌套 Dialog 层级高于 Drawer", nestedDialogZ !== null && drawerZ !== null && nestedDialogZ > drawerZ, record.nested);
  check("嵌套 Dialog 内选择器层级最高", selectZ !== null && nestedDialogZ !== null && selectZ > nestedDialogZ, record.nested);
  check("嵌套 Dialog 面板在视口内", nestedDialogGeometry !== null
    && nestedDialogGeometry.left >= 0 && nestedDialogGeometry.right <= nestedDialogGeometry.viewportWidth, nestedDialogGeometry);

  // 逐层 Escape：候选 → 嵌套 Dialog → Drawer。
  await page.keyboard.press("Escape");
  await page.waitForTimeout(200);
  const afterFirst = {
    selectVisible: await page.locator('[data-slot="select-content"]').isVisible().catch(() => false),
    dialogVisible: await page.locator('[data-slot="dialog-content"]').isVisible().catch(() => false),
    drawerVisible: await page.locator('[data-slot="drawer-content"]').isVisible().catch(() => false),
  };
  check("嵌套 Escape 第一层只关候选", !afterFirst.selectVisible && afterFirst.dialogVisible && afterFirst.drawerVisible, afterFirst);

  await page.keyboard.press("Escape");
  await page.waitForTimeout(250);
  const afterSecond = {
    dialogVisible: await page.locator('[data-slot="dialog-content"]').isVisible().catch(() => false),
    drawerVisible: await page.locator('[data-slot="drawer-content"]').isVisible().catch(() => false),
    active: await activeElementInfo(page),
  };
  check("嵌套 Escape 第二层关 Dialog 保留 Drawer", !afterSecond.dialogVisible && afterSecond.drawerVisible, afterSecond);
  check("嵌套 Dialog 关闭后回焦其触发按钮", afterSecond.active?.id === "open-inner-dialog", afterSecond.active);

  await page.keyboard.press("Escape");
  await page.waitForTimeout(300);
  const afterThird = {
    drawerVisible: await page.locator('[data-slot="drawer-content"]').isVisible().catch(() => false),
    active: await activeElementInfo(page),
    bodyOverflow: await page.evaluate(() => getComputedStyle(document.body).overflow),
  };
  record.nestedEscape = { afterFirst, afterSecond, afterThird };
  check("嵌套 Escape 第三层关 Drawer", !afterThird.drawerVisible, afterThird);
  check("Drawer 关闭后回焦其触发按钮", afterThird.active?.id === "open-drawer", afterThird.active);
  check("全部关闭后释放滚动锁", afterThird.bodyOverflow === bodyOverflowBefore, { bodyOverflowBefore, after: afterThird.bodyOverflow });
}

// ---------- 场景 D：受控拒绝关闭 ----------
async function scenarioCloseRejected(page, record) {
  await page.click("#open-locked-dialog");
  await page.waitForSelector('[data-slot="dialog-content"]', { state: "visible" });
  await page.keyboard.press("Escape");
  await page.waitForTimeout(200);
  const afterEscape = await page.locator('[data-slot="dialog-content"]').isVisible().catch(() => false);
  // 点遮罩四角（避开面板）
  const overlay = await page.locator('[data-slot="dialog-overlay"]').boundingBox();
  await page.mouse.click(overlay.x + 8, overlay.y + 8);
  await page.waitForTimeout(250);
  const afterOverlay = await page.locator('[data-slot="dialog-content"]').isVisible().catch(() => false);
  const closeButtonDisabled = await page.evaluate(() => {
    const content = document.querySelector('[data-slot="dialog-content"]');
    const button = content?.querySelector("header button");
    return button ? button.hasAttribute("disabled") : null;
  });
  record.rejected = { afterEscape, afterOverlay, closeButtonDisabled };
  check("closeDisabled 时 Escape 不关闭", afterEscape, record.rejected);
  check("closeDisabled 时遮罩点击不关闭", afterOverlay, record.rejected);
  check("closeDisabled 时关闭按钮禁用", closeButtonDisabled === true, record.rejected);
}

for (const viewport of VIEWPORTS) {
  for (const state of STATES) {
    const context = await browser.newContext({ viewport: { width: viewport.width, height: viewport.height }, deviceScaleFactor: 1 });
    await context.addInitScript(({ theme, density }) => {
      window.localStorage.setItem("fusion-theme", theme);
      window.localStorage.setItem("fusion-density", density);
    }, state);
    const page = await context.newPage();
    const pageErrors = [];
    page.on("pageerror", (error) => pageErrors.push(String(error)));
    const record = { viewport, state, pageErrors };
    await page.goto(`${base}?theme=${state.theme}&density=${state.density}`, { waitUntil: "networkidle" });
    record.injectedCss = await injectProductionCss(page);
    try {
      await scenarioPageSelect(page, state, viewport, record);
      await page.goto(`${base}?theme=${state.theme}&density=${state.density}`, { waitUntil: "networkidle" });
      await injectProductionCss(page);
      await scenarioDialogSelect(page, state, viewport, record);
      await page.goto(`${base}?theme=${state.theme}&density=${state.density}`, { waitUntil: "networkidle" });
      await injectProductionCss(page);
      await scenarioDrawerNestedDialog(page, state, viewport, record);
      await page.goto(`${base}?theme=${state.theme}&density=${state.density}`, { waitUntil: "networkidle" });
      await injectProductionCss(page);
      await scenarioCloseRejected(page, record);
    } catch (error) {
      record.error = String(error).split("\n")[0];
      failures.push({ name: `${viewport.name}/${state.theme}/${state.density} 场景异常`, detail: record.error });
    }
    check(`${viewport.name}/${state.theme}/${state.density} 无 pageerror`, pageErrors.length === 0, pageErrors);
    await page.screenshot({ path: join(outDir, `overlay-${state.theme}-${state.density}-${viewport.name}.png`) });
    records.push(record);
    await context.close();
  }
}

// ---------- 场景 E：窄容器（窄 Sidecar，360px 内容列）----------
// Sidecar 是桌面布局里的窄分栏；选择器与 Dialog 在其中仍须完整可用、不产生页面横向溢出。
const narrowRecords = [];
for (const state of [{ theme: "light", density: "compact" }, { theme: "dark", density: "comfortable" }]) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1 });
  await context.addInitScript(({ theme, density }) => {
    window.localStorage.setItem("fusion-theme", theme);
    window.localStorage.setItem("fusion-density", density);
  }, state);
  const page = await context.newPage();
  const pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(String(error)));
  const record = { scenario: "narrow-sidecar", state, pageErrors };
  await page.goto(`${base}?theme=${state.theme}&density=${state.density}&narrow=1`, { waitUntil: "networkidle" });
  record.injectedCss = await injectProductionCss(page);
  try {
    const column = await geometry(page, '[data-probe="column"]');
    record.column = column;
    check("窄容器宽度为 360px", column !== null && Math.abs(column.width - 360) <= 2, column);

    // 窄容器内选择器：面板不超出视口、可真实滚动、Escape 可关闭并回焦。
    await page.getByRole("combobox", { name: "页面内候选" }).click();
    await page.waitForSelector('[data-slot="select-content"]', { state: "visible" });
    await page.waitForTimeout(220);
    const contentBox = await page.locator('[data-slot="select-content"]').boundingBox();
    const contentGeometry = await geometry(page, '[data-slot="select-content"]');
    record.narrowSelect = { contentBox, contentGeometry };
    check("窄容器选择器面板在视口内", contentGeometry !== null
      && contentGeometry.left >= 0 && contentGeometry.top >= 0
      && contentGeometry.right <= contentGeometry.viewportWidth && contentGeometry.bottom <= contentGeometry.viewportHeight, contentGeometry);
    check("窄容器无横向溢出", contentGeometry !== null && contentGeometry.documentOverflow === 0, contentGeometry);
    const before = await scrollState(page);
    await page.mouse.move(contentBox.x + Math.min(30, contentBox.width / 2), contentBox.y + 40);
    await page.mouse.wheel(0, 300);
    await page.waitForTimeout(200);
    const afterDown = await scrollState(page);
    record.narrowScroll = { before: before.scrollerScrollTop, afterDown: afterDown.scrollerScrollTop, scrollable: before.scrollable };
    check("窄容器候选可滚动", before.scrollable === true && (afterDown.scrollerScrollTop ?? 0) > (before.scrollerScrollTop ?? 0), record.narrowScroll);
    await page.keyboard.press("Escape");
    await page.waitForTimeout(200);
    record.narrowEscape = { closed: !(await page.locator('[data-slot="select-content"]').isVisible().catch(() => false)), active: await activeElementInfo(page) };
    check("窄容器 Escape 关闭并回焦", record.narrowEscape.closed && record.narrowEscape.active?.role === "combobox", record.narrowEscape);

    // 窄容器内 Dialog：面板不超出视口，Escape 关闭后回焦。
    await page.click("#open-dialog");
    await page.waitForSelector('[data-slot="dialog-content"]', { state: "visible" });
    await page.waitForTimeout(220);
    const dialogGeometry = await geometry(page, '[data-slot="dialog-content"]');
    record.narrowDialog = { dialogGeometry };
    check("窄容器 Dialog 面板在视口内", dialogGeometry !== null
      && dialogGeometry.left >= 0 && dialogGeometry.top >= 0
      && dialogGeometry.right <= dialogGeometry.viewportWidth && dialogGeometry.bottom <= dialogGeometry.viewportHeight, dialogGeometry);
    await page.keyboard.press("Escape");
    await page.waitForTimeout(250);
    record.narrowDialogClose = { stillOpen: await page.locator('[data-slot="dialog-content"]').isVisible().catch(() => false), active: await activeElementInfo(page) };
    check("窄容器 Dialog Escape 关闭并回焦", !record.narrowDialogClose.stillOpen && record.narrowDialogClose.active?.id === "open-dialog", record.narrowDialogClose);
  } catch (error) {
    record.error = String(error).split("\n")[0];
    failures.push({ name: `narrow-sidecar/${state.theme}/${state.density} 场景异常`, detail: record.error });
  }
  check(`narrow-sidecar/${state.theme}/${state.density} 无 pageerror`, pageErrors.length === 0, pageErrors);
  await page.screenshot({ path: join(outDir, `narrow-${state.theme}-${state.density}.png`) });
  narrowRecords.push(record);
  await context.close();
}

await writeFile(join(outDir, "overlay-matrix-report.json"), JSON.stringify({ generatedAt: new Date().toISOString(), base, viewports: VIEWPORTS, states: STATES, narrowScenario: true, failures, records, narrowRecords }, null, 2));
await browser.close();
server.close();

if (failures.length > 0) {
  console.error(`浮层交互矩阵失败 ${failures.length} 项：`);
  for (const failure of failures.slice(0, 25)) console.error(" -", failure.name, JSON.stringify(failure.detail ?? null));
  process.exit(1);
}
console.log(`浮层交互矩阵通过：${records.length} 组视口×主题×密度 + ${narrowRecords.length} 组窄容器，report=${join(outDir, "overlay-matrix-report.json")}`);

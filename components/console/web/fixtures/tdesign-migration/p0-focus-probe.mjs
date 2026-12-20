// P0 焦点与滚动锁专项：TDesign 1.18.5 的 Dialog/Drawer 是否自带 focus trap、关闭后是否回焦、
// 最后一个模态关闭后 body 滚动锁是否释放。这是 P0 的退出条件之一（方案第 7 节“统一浮层”）。
// 用法（在 components/console/web 下，先构建探针）：
//   node fixtures/tdesign-migration/p0-focus-probe.mjs --out /tmp/tds-p0-focus
import { createServer } from "node:http";
import { mkdir, readdir, readFile, stat, writeFile } from "node:fs/promises";
import { existsSync } from "node:fs";
import { extname, join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

const here = resolve(".");
const repo = resolve(here, "../../..");
const outDir = resolve(process.argv.includes("--out") ? process.argv[process.argv.indexOf("--out") + 1] : "/tmp/tds-p0-focus");
const siteRoot = resolve(here, "../../../.fusion/local-verify/probes");
const entry = join(siteRoot, "fixtures/tdesign-migration/p0-probe.html");
if (!existsSync(entry)) {
  console.error("缺少探针产物，请先运行 node fixtures/tdesign-migration/build-probes.mjs");
  process.exit(2);
}

const coreDir = process.env.PLAYWRIGHT_CORE_DIR || join(repo, ".fusion/local-verify/tools/node_modules/playwright-core");
const { chromium } = await import(pathToFileURL(join(coreDir, "index.mjs")).href);
const executablePath = [process.env.FUSION_CHROME, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"].filter(Boolean).find((candidate) => existsSync(candidate));
if (!executablePath) {
  console.error("找不到 Chrome，请设置 FUSION_CHROME");
  process.exit(2);
}

const MIME = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" };
// 注入 production 构建的真实 CSS（含 @layer 顺序与 token 桥接），避免探针自带样式
// 因独立构建入口产生不同的层 emit 结果。要求先 `pnpm build`。
async function injectProductionCss(page) {
  const assetsDir = resolve(here, "dist/assets");
  const candidates = (await readdir(assetsDir)).filter((name) => name.startsWith("index-") && name.endsWith(".css"));
  if (candidates.length === 0) throw new Error(`未找到 production CSS，请先 pnpm build（${assetsDir}）`);
  const withSize = await Promise.all(candidates.map(async (name) => ({ name, size: (await stat(join(assetsDir, name))).size })));
  withSize.sort((a, b) => b.size - a.size);
  const css = await readFile(join(assetsDir, withSize[0].name), "utf8");
  await page.addStyleTag({ content: css });
  // 注入后必须等样式真正生效再测量：只等 selector 出现会读到过渡中的 computed style
  // （曾测得 border-radius 0.58px / font-size 13.3px 这类半生效值）。
  await page.waitForFunction(() => {
    const style = getComputedStyle(document.documentElement);
    return style.getPropertyValue("--td-comp-size-m").trim().length > 0
      && style.getPropertyValue("--radius-lg").trim().length > 0
      && document.styleSheets.length > 0;
  }, null, { timeout: 15000 });
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(null)))));
  // TDesign 组件带 `transition: all .2s linear`；注入 CSS 后 computed style 会先经过过渡值
  // （曾读到 border-radius 1.16px、font-size 13.28px 这类中间态），必须等过渡结束再测量。
  await page.waitForTimeout(450);
  return withSize[0].name;
}

const server = createServer(async (request, response) => {
  const url = new URL(request.url, "http://127.0.0.1");
  const file = join(siteRoot, decodeURIComponent(url.pathname));
  if (!file.startsWith(siteRoot)) return response.writeHead(403).end();
  try {
    response.writeHead(200, { "content-type": MIME[extname(file)] ?? "application/octet-stream" }).end(await readFile(file));
  } catch {
    response.writeHead(404).end();
  }
});
await new Promise((done) => server.listen(0, "127.0.0.1", done));
const base = `http://127.0.0.1:${server.address().port}/fixtures/tdesign-migration/p0-probe.html`;

const browser = await chromium.launch({ executablePath, headless: true });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const page = await context.newPage();
const describeActive = () => page.evaluate(() => {
  const active = document.activeElement;
  if (!active) return null;
  const insideDialog = Boolean(active.closest(".t-dialog"));
  const insideDrawer = Boolean(active.closest(".t-drawer"));
  return {
    tag: active.tagName.toLowerCase(),
    id: active.id || null,
    ariaLabel: active.getAttribute("aria-label"),
    classes: (active.className || "").toString().split(" ").filter(Boolean).slice(0, 4),
    insideDialog,
    insideDrawer,
  };
});

await page.goto(`${base}?theme=light&density=compact`, { waitUntil: "networkidle" });
await injectProductionCss(page);
await page.waitForSelector("#probe-button-primary");
const bodyOverflowBefore = await page.evaluate(() => getComputedStyle(document.body).overflow);

const evidence = { base, bodyOverflowBefore, dialog: {}, drawer: {}, notes: [] };
await mkdir(outDir, { recursive: true });

// 1) Dialog：打开后 Tab 循环是否被限制在 Dialog 内。
await page.locator("#probe-dialog-trigger").click();
await page.waitForSelector(".t-dialog", { state: "visible", timeout: 5000 });
evidence.dialog.activeOnOpen = await describeActive();
const tabTrail = [];
for (let index = 0; index < 14; index += 1) {
  await page.keyboard.press("Tab");
  tabTrail.push(await describeActive());
}
evidence.dialog.tabTrail = tabTrail;
evidence.dialog.focusEscaped = tabTrail.some((step) => step !== null && !step.insideDialog);
evidence.dialog.bodyOverflowWhileOpen = await page.evaluate(() => getComputedStyle(document.body).overflow);

// 2) Dialog：点击内部“取消”关闭后焦点归属。
await page.locator("#probe-dialog-cancel").click();
await page.waitForTimeout(250);
evidence.dialog.visibleAfterClose = await page.isVisible(".t-dialog");
evidence.dialog.activeAfterClose = await describeActive();
evidence.dialog.bodyOverflowAfterClose = await page.evaluate(() => getComputedStyle(document.body).overflow);
evidence.dialog.scrollLockReleased = evidence.dialog.bodyOverflowAfterClose === bodyOverflowBefore;
await page.screenshot({ path: join(outDir, "dialog-after-close.png") });

// 3) Drawer：打开后 Tab 是否被限制、Escape 是否关闭、关闭后回焦与锁释放。
await page.locator("#probe-drawer-trigger").click();
await page.waitForSelector(".t-drawer", { state: "visible", timeout: 5000 });
await page.waitForTimeout(200);
evidence.drawer.activeOnOpen = await describeActive();
const drawerTabTrail = [];
for (let index = 0; index < 10; index += 1) {
  await page.keyboard.press("Tab");
  drawerTabTrail.push(await describeActive());
}
evidence.drawer.tabTrail = drawerTabTrail;
evidence.drawer.focusEscaped = drawerTabTrail.some((step) => step !== null && !step.insideDrawer);
evidence.drawer.bodyOverflowWhileOpen = await page.evaluate(() => getComputedStyle(document.body).overflow);

// 焦点回到 Drawer 内部后再按 Escape（关闭按钮在抽屉里）。
await page.locator(".t-drawer .t-drawer__close-btn").first().click().catch(async () => {
  await page.keyboard.press("Escape");
});
await page.waitForTimeout(300);
evidence.drawer.visibleAfterClose = await page.isVisible(".t-drawer");
evidence.drawer.activeAfterClose = await describeActive();
evidence.drawer.bodyOverflowAfterClose = await page.evaluate(() => getComputedStyle(document.body).overflow);
evidence.drawer.scrollLockReleased = evidence.drawer.bodyOverflowAfterClose === bodyOverflowBefore;
await page.screenshot({ path: join(outDir, "drawer-after-close.png") });

// 4) Escape 关闭 Drawer（打开后把焦点移入抽屉再按 Escape）。
await page.locator("#probe-drawer-trigger").click();
await page.waitForSelector(".t-drawer", { state: "visible", timeout: 5000 });
await page.waitForTimeout(200);
await page.locator(".t-drawer").first().click({ position: { x: 40, y: 300 } }).catch(() => {});
await page.keyboard.press("Escape");
await page.waitForTimeout(300);
evidence.drawer.visibleAfterEscape = await page.isVisible(".t-drawer");
evidence.drawer.activeAfterEscape = await describeActive();
evidence.drawer.bodyOverflowAfterEscape = await page.evaluate(() => getComputedStyle(document.body).overflow);

await writeFile(join(outDir, "p0-focus-evidence.json"), JSON.stringify({ generatedAt: new Date().toISOString(), ...evidence }, null, 2));
await browser.close();
server.close();

console.log(JSON.stringify({
  dialog: {
    focusEscaped: evidence.dialog.focusEscaped,
    activeOnOpen: evidence.dialog.activeOnOpen,
    activeAfterClose: evidence.dialog.activeAfterClose,
    scrollLockReleased: evidence.dialog.scrollLockReleased,
    bodyOverflowAfterClose: evidence.dialog.bodyOverflowAfterClose,
  },
  drawer: {
    focusEscaped: evidence.drawer.focusEscaped,
    activeOnOpen: evidence.drawer.activeOnOpen,
    activeAfterClose: evidence.drawer.activeAfterClose,
    visibleAfterEscape: evidence.drawer.visibleAfterEscape,
    scrollLockReleased: evidence.drawer.scrollLockReleased,
    bodyOverflowAfterClose: evidence.drawer.bodyOverflowAfterClose,
  },
  bodyOverflowBefore,
  outDir,
}, null, 2));

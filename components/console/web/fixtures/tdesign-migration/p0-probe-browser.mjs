// P0 组合验证的浏览器证据脚本（production 构建产物，不是 dev 态）。
// 前置：node fixtures/tdesign-migration/build-probes.mjs
// 用法（在 components/console/web 下）：
//   node fixtures/tdesign-migration/p0-probe-browser.mjs --out /tmp/tds-p0
// 依赖 playwright-core：优先仓库状态目录 .fusion/local-verify/tools，其次环境变量 PLAYWRIGHT_CORE_DIR。
// 只读产物、只写 --out 目录；不访问真实后台，不冒充真实业务 E2E。
import { createServer } from "node:http";
import { mkdir, readdir, readFile, stat, writeFile } from "node:fs/promises";
import { existsSync } from "node:fs";
import { extname, join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

const here = resolve(".");
const repo = resolve(here, "../../..");
const outDir = resolve(process.argv.includes("--out") ? process.argv[process.argv.indexOf("--out") + 1] : "/tmp/tds-p0");
const siteRoot = resolve(here, "../../../.fusion/local-verify/probes");
const entry = join(siteRoot, "fixtures/tdesign-migration/p0-probe.html");

if (!existsSync(entry)) {
  console.error(`缺少探针产物，请先运行 node fixtures/tdesign-migration/build-probes.mjs（期望 ${entry}）`);
  process.exit(2);
}

const coreDir = process.env.PLAYWRIGHT_CORE_DIR || join(repo, ".fusion/local-verify/tools/node_modules/playwright-core");
const { chromium } = await import(pathToFileURL(join(coreDir, "index.mjs")).href);

const CHROME_CANDIDATES = [
  process.env.FUSION_CHROME,
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
].filter(Boolean);
const executablePath = CHROME_CANDIDATES.find((candidate) => existsSync(candidate));
if (!executablePath) {
  console.error("找不到 Chrome，请设置 FUSION_CHROME");
  process.exit(2);
}

const MIME = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png", ".json": "application/json" };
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
  if (!file.startsWith(siteRoot)) {
    response.writeHead(403).end();
    return;
  }
  try {
    const body = await readFile(file);
    response.writeHead(200, { "content-type": MIME[extname(file)] ?? "application/octet-stream" }).end(body);
  } catch {
    response.writeHead(404).end();
  }
});
await new Promise((done) => server.listen(0, "127.0.0.1", done));
const port = server.address().port;
const base = `http://127.0.0.1:${port}/fixtures/tdesign-migration/p0-probe.html`;

const browser = await chromium.launch({ executablePath, headless: true });
const results = [];
await mkdir(outDir, { recursive: true });

// 读取 computed style；元素缺失时返回 null 而不是让整轮证据失败。
async function readStyles(page, selector, properties) {
  try {
    return await page.$eval(selector, (node, props) => {
      const style = getComputedStyle(node);
      const out = {};
      for (const prop of props) out[prop] = style.getPropertyValue(prop);
      return out;
    }, properties);
  } catch {
    return null;
  }
}

const VIEWPORTS = [
  { name: "1024", width: 1024, height: 800 },
  { name: "1440", width: 1440, height: 900 },
  { name: "1920", width: 1920, height: 1080 },
  { name: "2300", width: 2300, height: 1200 },
];
const STATES = [
  { theme: "light", density: "compact" },
  { theme: "dark", density: "compact" },
  { theme: "light", density: "comfortable" },
  { theme: "dark", density: "comfortable" },
];
const PROPS = ["background-color", "color", "border-color", "font-size", "height", "border-radius", "font-family"];

for (const viewport of VIEWPORTS) {
  for (const state of STATES) {
    const context = await browser.newContext({ viewport: { width: viewport.width, height: viewport.height }, deviceScaleFactor: 1 });
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", (error) => errors.push(String(error)));
    await page.goto(`${base}?theme=${state.theme}&density=${state.density}`, { waitUntil: "networkidle" });
    const injectedCss = await injectProductionCss(page);
    await page.waitForSelector("#probe-button-primary");

    const tokens = {
      rootTheme: await page.evaluate(() => document.documentElement.dataset.theme),
      rootThemeMode: await page.evaluate(() => document.documentElement.getAttribute("theme-mode")),
      rootDensity: await page.evaluate(() => document.documentElement.dataset.density),
      primaryButton: await readStyles(page, "#probe-button-primary", PROPS),
      defaultButton: await readStyles(page, "#probe-button-default", PROPS),
      input: await readStyles(page, ".t-input", PROPS),
      bodyText: await readStyles(page, "#probe-body-text", ["font-size", "color"]),
      firstTag: await readStyles(page, ".t-tag", ["background-color", "color", "border-color"]),
      horizontalOverflow: await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth),
    };

    // G0/G1：真实 AssistantThread 下原生 tool-call Part 渲染 TDesign 卡；
    // 生成式 UI 目录 V1 合法 spec 挂载、非法 spec 降级。
    const chatChecks = {
      toolCardCount: await page.locator('[data-testid="tool-card"]').count(),
      toolCardText: await page.locator('[data-testid="tool-card"]').first().textContent().catch(() => null),
      generativeArtifacts: await page.locator('[data-testid="generative-ui-artifact"]').count(),
      generativeTexts: await page.locator('[data-testid="generative-ui-artifact"]').first().textContent().catch(() => null),
      fallbackCount: await page.locator('[data-testid="generative-ui-fallback"]').count(),
      fallbackCode: await page.locator('[data-testid="generative-ui-diagnostic-code"]').first().textContent().catch(() => null),
    };

    // 浮层链：Drawer → Dialog → Select，逐层 Escape 关闭并检查父层与滚动锁。
    // 任何一步失败都记录到 overlayChain.error，不中断其余视口/主题的证据采集。
    const overlayChain = { beforeOpenOverflow: await page.evaluate(() => getComputedStyle(document.body).overflow), drawerOpen: false, dialogOpen: false, bothOpen: false, selectOptions: 0, dropdownUsable: false, afterFirstEscape: null, afterSecondEscape: null, afterThirdEscape: null, error: null };
    try {
      await page.click("#probe-drawer-trigger");
      await page.waitForSelector(".t-drawer", { state: "visible", timeout: 5000 });
      overlayChain.drawerOpen = await page.isVisible(".t-drawer");
      await page.click("#probe-dialog-in-drawer");
      await page.waitForSelector(".t-dialog", { state: "visible", timeout: 5000 });
      overlayChain.dialogOpen = await page.isVisible(".t-dialog");
      overlayChain.bothOpen = (await page.isVisible(".t-drawer")) && (await page.isVisible(".t-dialog"));

      await page.locator(".t-dialog .t-select").first().click();
      await page.waitForSelector(".t-select__dropdown", { state: "visible", timeout: 5000 });
      overlayChain.selectOptions = await page.$$eval(".t-select-option", (nodes) => nodes.length);
      overlayChain.dropdownUsable = overlayChain.selectOptions > 0;

      await page.keyboard.press("Escape");
      await page.waitForTimeout(200);
      // 第一层 Escape 只应关闭最顶层的选择面板，父 Dialog 与 Drawer 必须保留。
      overlayChain.afterFirstEscape = {
        dropdownVisible: await page.isVisible(".t-select__dropdown"),
        dialogVisible: await page.isVisible(".t-dialog"),
        drawerVisible: await page.isVisible(".t-drawer"),
        bodyOverflow: await page.evaluate(() => getComputedStyle(document.body).overflow),
      };
      await page.keyboard.press("Escape");
      await page.waitForTimeout(250);
      overlayChain.afterSecondEscape = {
        dialogVisible: await page.isVisible(".t-dialog"),
        drawerVisible: await page.isVisible(".t-drawer"),
        bodyOverflow: await page.evaluate(() => getComputedStyle(document.body).overflow),
      };
      // 第三层 Escape 关闭最外层 Drawer；此后滚动锁必须释放、焦点必须有合法归属。
      await page.keyboard.press("Escape");
      await page.waitForTimeout(250);
      overlayChain.afterThirdEscape = {
        dialogVisible: await page.isVisible(".t-dialog"),
        drawerVisible: await page.isVisible(".t-drawer"),
        bodyOverflow: await page.evaluate(() => getComputedStyle(document.body).overflow),
        scrollLockReleased: (await page.evaluate(() => getComputedStyle(document.body).overflow)) === overlayChain.beforeOpenOverflow,
        activeElement: await page.evaluate(() => {
          const active = document.activeElement;
          return active ? `${active.tagName.toLowerCase()}${active.id ? `#${active.id}` : ""}` : "none";
        }),
      };
    } catch (error) {
      overlayChain.error = String(error).split("\n")[0];
    }


    await page.screenshot({ path: join(outDir, `${state.theme}-${state.density}-${viewport.name}.png`), fullPage: false });
    results.push({
      viewport,
      state,
      tokens,
      overlayChain,
      chatChecks,
      pageErrors: errors,
    });
    await context.close();
  }
}

// 主题切换必须同一次更新写入 data-theme 与 theme-mode。
const toggleContext = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const togglePage = await toggleContext.newPage();
await togglePage.goto(`${base}?theme=light&density=compact`, { waitUntil: "networkidle" });
await injectProductionCss(togglePage);
const beforeToggle = await togglePage.evaluate(() => [document.documentElement.dataset.theme, document.documentElement.getAttribute("theme-mode")]);
await togglePage.click("#probe-toggle-theme");
await togglePage.waitForTimeout(120);
const afterToggle = await togglePage.evaluate(() => [document.documentElement.dataset.theme, document.documentElement.getAttribute("theme-mode")]);
await toggleContext.close();

await writeFile(join(outDir, "p0-probe-evidence.json"), JSON.stringify({ generatedAt: new Date().toISOString(), base, viewports: VIEWPORTS, states: STATES, themeToggle: { beforeToggle, afterToggle }, results }, null, 2));
await browser.close();
server.close();
const chatSummary = {
  toolCards: [...new Set(results.map((item) => item.chatChecks.toolCardCount))],
  generativeArtifacts: [...new Set(results.map((item) => item.chatChecks.generativeArtifacts))],
  fallbacks: [...new Set(results.map((item) => item.chatChecks.fallbackCount))],
  fallbackCodes: [...new Set(results.map((item) => item.chatChecks.fallbackCode))],
  sampleToolCardText: results[0]?.chatChecks.toolCardText?.replace(/\s+/g, " ").slice(0, 160),
  sampleGenerativeText: results[0]?.chatChecks.generativeTexts?.replace(/\s+/g, " ").slice(0, 200),
};
console.log(`证据目录：${outDir}（${results.length} 组 viewport×主题×密度）`);
console.log("G0/G1 汇总:", JSON.stringify(chatSummary, null, 2));

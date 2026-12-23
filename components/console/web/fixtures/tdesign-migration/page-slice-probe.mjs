// 真实页面切片的浏览器证据脚本：production 构建 + 真实页面路由（不是探针页）。
// 覆盖 `#` 之外的真实路由（BrowserRouter），SPA fallback 到 index.html。
// 用法（在 components/console/web 下，先 pnpm build）：
//   node fixtures/tdesign-migration/page-slice-probe.mjs --out /tmp/tds-pages --paths /login
// 边界：不启动控制面、不伪造登录；页面会因拿不到 /rpc 落到真实错误/未登录状态，
// 只用于验证共享控件在真实页面结构与真实 production CSS 下的视觉与几何。
import { createServer } from "node:http";
import { readFile, mkdir, writeFile } from "node:fs/promises";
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
const outDir = resolve(argValue("--out", "/tmp/tds-pages"));
const paths = argValue("--paths", "/login").split(",").map((item) => item.trim()).filter(Boolean);
const siteRoot = resolve(here, "dist");

if (!existsSync(join(siteRoot, "index.html"))) {
  console.error("缺少 production 产物，请先运行 pnpm build");
  process.exit(2);
}

const coreDir = process.env.PLAYWRIGHT_CORE_DIR || join(repo, ".fusion/local-verify/tools/node_modules/playwright-core");
const { chromium } = await import(pathToFileURL(join(coreDir, "index.mjs")).href);
const executablePath = [process.env.FUSION_CHROME, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"]
  .filter(Boolean)
  .find((candidate) => existsSync(candidate));
if (!executablePath) {
  console.error("找不到 Chrome，请设置 FUSION_CHROME");
  process.exit(2);
}

const MIME = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript",
  ".mjs": "text/javascript",
  ".css": "text/css",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".woff2": "font/woff2",
  ".json": "application/json",
};
const server = createServer(async (request, response) => {
  const url = new URL(request.url, "http://127.0.0.1");
  const requested = join(siteRoot, decodeURIComponent(url.pathname));
  const candidates = [requested, join(siteRoot, "index.html")];
  for (const candidate of candidates) {
    if (!candidate.startsWith(siteRoot)) continue;
    try {
      const body = await readFile(candidate);
      response.writeHead(200, { "content-type": MIME[extname(candidate)] ?? "application/octet-stream" }).end(body);
      return;
    } catch {
      // 落到下一个候选（SPA fallback）
    }
  }
  response.writeHead(404).end();
});
await new Promise((done) => server.listen(0, "127.0.0.1", done));
const origin = `http://127.0.0.1:${server.address().port}`;

const browser = await chromium.launch({ executablePath, headless: true });
await mkdir(outDir, { recursive: true });
const VIEWPORTS = [
  { name: "1024", width: 1024, height: 800 },
  { name: "1440", width: 1440, height: 900 },
  { name: "1920", width: 1920, height: 1080 },
];
const STATES = [
  { theme: "light", density: "compact" },
  { theme: "dark", density: "compact" },
  { theme: "light", density: "comfortable" },
  { theme: "dark", density: "comfortable" },
];
const report = [];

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

for (const path of paths) {
  for (const viewport of VIEWPORTS) {
    for (const state of STATES) {
      const context = await browser.newContext({ viewport: { width: viewport.width, height: viewport.height }, deviceScaleFactor: 1 });
      await context.addInitScript(({ theme, density }) => {
        window.localStorage.setItem("fusion-theme", theme);
        window.localStorage.setItem("fusion-density", density);
      }, state);
      const page = await context.newPage();
      const consoleErrors = [];
      page.on("pageerror", (error) => consoleErrors.push(String(error)));
      await page.goto(`${origin}${path}`, { waitUntil: "networkidle" });
      await page.waitForTimeout(600);

      const tokens = {
        rootTheme: await page.evaluate(() => document.documentElement.dataset.theme),
        rootThemeMode: await page.evaluate(() => document.documentElement.getAttribute("theme-mode")),
        rootDensity: await page.evaluate(() => document.documentElement.dataset.density),
        horizontalOverflow: await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth),
        h1Count: await page.locator("h1").count(),
        headingText: await page.locator("h1").first().textContent().catch(() => null),
        buttonCount: await page.locator("button.t-button, a.t-button").count(),
        tdesignInputCount: await page.locator("input.t-input, textarea.t-textarea__inner").count(),
        leftoverShadcnButtonClasses: await page.evaluate(() =>
          Array.from(document.querySelectorAll('button[class*="rounded-full"]')).filter((node) => !node.className.includes("t-button")).length,
        ),
        primaryButton: await readStyles(page, "button.t-button--theme-primary", ["background-color", "color", "height", "border-radius", "font-size", "font-family"]),
        outlineButton: await readStyles(page, "button.t-button--variant-outline", ["background-color", "color", "height", "border-color"]),
        input: await readStyles(page, "input.t-input", ["background-color", "color", "height", "border-color", "font-size", "font-family", "border-radius"]),
        bodyText: await readStyles(page, "body", ["font-family", "font-size", "color", "background-color"]),
      };

      // 键盘可达性：Tab 能到达第一个可交互按钮，说明迁移没有破坏焦点顺序。
      await page.keyboard.press("Tab");
      const firstFocusable = await page.evaluate(() => {
        const active = document.activeElement;
        return active ? { tag: active.tagName.toLowerCase(), classes: (active.className || "").toString().split(" ").filter(Boolean).slice(0, 3) } : null;
      });

      await page.screenshot({ path: join(outDir, `${path.replace(/\W+/g, "_")}-${state.theme}-${state.density}-${viewport.name}.png`) });
      report.push({ path, viewport, state, tokens, firstFocusable, consoleErrors });
      await context.close();
    }
  }
}

await writeFile(join(outDir, "page-slice-evidence.json"), JSON.stringify({ generatedAt: new Date().toISOString(), origin, paths, results: report }, null, 2));
await browser.close();
server.close();

console.log(JSON.stringify(report.map((item) => ({
  path: item.path,
  viewport: item.viewport.name,
  state: `${item.state.theme}/${item.state.density}`,
  overflow: item.tokens.horizontalOverflow,
  h1: item.tokens.headingText,
  buttons: item.tokens.buttonCount,
  inputs: item.tokens.tdesignInputCount,
  leftover: item.tokens.leftoverShadcnButtonClasses,
  errors: item.consoleErrors.length,
})), null, 2));
console.log(`证据目录：${outDir}`);

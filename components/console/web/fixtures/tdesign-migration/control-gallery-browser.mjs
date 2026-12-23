// 共享控件 token 收敛验收：把 components/ui 的交互控件放在同一页，断言它们的圆角/高度/字体族
// 落在由 styles.css 桥接出的 TDesign token 刻度上，防止迁移过程中出现「有的控件 7px、有的 10px」的漂移。
//
// 语义分层（与 context-kg/technical/standards/console-frontend.md 对齐）：
//   小芯片/分段子页签（标签芯片/分段页签按钮） → --td-radius-small（4px，= --radius-sm）
//   控件（按钮/输入/选择器/多选容器/分段轨道）  → --td-radius-default（6px，= --radius-md）
//   卡片与提示条（提示条 Alert）                 → --td-radius-medium（9px，= --radius-lg）
//   中面板（折叠分区/菜单/上传区）               → --td-radius-large（12px，= --radius-xl）
//   大容器（对话框/抽屉/选择面板）               → --td-radius-extraLarge（16px，= --radius-2xl）
//   胶囊与圆点（徽标/开关/单选点/滑杆）          → --td-radius-round（rounded-full）
//
// 前置：pnpm build && node fixtures/tdesign-migration/build-probes.mjs
// 用法：PLAYWRIGHT_MODULE=<repo>/.fusion/local-verify/tools/node_modules/playwright-core \
//       FUSION_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
//       node fixtures/tdesign-migration/control-gallery-browser.mjs --out /tmp/control-gallery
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
const outDir = resolve(argValue("--out", "/tmp/control-gallery"));
const siteRoot = resolve(here, "../../../.fusion/local-verify/probes");
const entry = join(siteRoot, "fixtures/tdesign-migration/control-gallery-probe.html");
if (!existsSync(entry)) {
  console.error(`缺少画廊探针（${entry}），请先 pnpm build && node fixtures/tdesign-migration/build-probes.mjs`);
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
const base = `http://127.0.0.1:${server.address().port}/fixtures/tdesign-migration/control-gallery-probe.html`;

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

/** 期望的圆角语义：control=控件、panel=中面板、large=大容器、round=胶囊。 */
const EXPECTATIONS = [
  { name: "按钮", selector: '[data-gallery="button"] button', radius: "control", expectControlHeight: true },
  { name: "链接按钮", selector: '[data-gallery="button"] a[data-slot="button"]', radius: "control", expectControlHeight: true },
  { name: "输入框", selector: '[data-gallery="input"] input.t-input', radius: "control", expectControlHeight: true },
  { name: "文本域", selector: '[data-gallery="input"] textarea.t-textarea__inner', radius: "control" },
  { name: "单选选择器触发器", selector: '[data-slot="select-trigger"]', radius: "control", expectControlHeight: true },
  { name: "搜索单选触发器", selector: '[data-slot="combobox-trigger"]', radius: "control", expectControlHeight: true },
  { name: "多选标签容器", selector: '[data-slot="multi-select-control"]', radius: "control" },
  { name: "多选标签芯片", selector: '[data-slot="multi-select-control"] > span', radius: "small" },
  { name: "分段页签轨道", selector: '[data-slot="tabs-list"][data-variant="segmented"]', radius: "control" },
  { name: "分段页签", selector: '[data-slot="tabs-trigger"][data-variant="segmented"]', radius: "small" },
  { name: "下划线页签", selector: '[data-slot="tabs-trigger"][data-variant="underline"]', radius: "none" },
  { name: "开关", selector: '[data-slot="switch"]', radius: "round" },
  { name: "勾选框", selector: '[data-slot="checkbox"]', radius: "checkbox" },
  { name: "单选圆点", selector: '[data-slot="radio-item"]', radius: "round" },
  { name: "单选选择项", selector: '[data-slot="radio-choice"]', radius: "control" },
  { name: "滑杆拇指", selector: '[data-slot="slider-thumb"]', radius: "round" },
  { name: "徽标", selector: '[data-slot="badge"]', radius: "round" },
  { name: "提示框", selector: '[data-slot="tooltip-content"]', radius: "control" },
  { name: "折叠分区", selector: '[data-slot="disclosure"]', radius: "panel" },
  { name: "提示条", selector: '[data-slot="alert"]', radius: "medium" },
  // 上传区是容器级交互面，按「中面板」档位取 --td-radius-large。
  { name: "上传区", selector: '[data-slot="file-upload"]', radius: "panel" },
  // 空状态是可复用的页面状态块，自身不画容器边框，因此不需要圆角。
  { name: "空状态", selector: '[data-slot="empty"]', radius: "none" },
  // 表格是数据网格：与 TDesign Table 一致采用直角，避免圆角裁切固定列与横向滚动内容。
  { name: "表格容器", selector: '[data-slot="table-container"]', radius: "none" },
];

const STATES = [
  { theme: "light", density: "compact" },
  { theme: "dark", density: "compact" },
  { theme: "light", density: "comfortable" },
  { theme: "dark", density: "comfortable" },
];

const failures = [];
const report = { generatedAt: new Date().toISOString(), base, states: STATES, runs: [], failures };
const browser = await chromium.launch({ executablePath, headless: true });
await mkdir(outDir, { recursive: true });

for (const state of STATES) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 1200 }, deviceScaleFactor: 1 });
  await context.addInitScript(({ theme, density }) => {
    window.localStorage.setItem("fusion-theme", theme);
    window.localStorage.setItem("fusion-density", density);
  }, state);
  const page = await context.newPage();
  const pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(String(error)));
  await page.goto(`${base}?theme=${state.theme}&density=${state.density}`, { waitUntil: "networkidle" });
  const injectedCss = await injectProductionCss(page);

  const measured = await page.evaluate((expectations) => {
    const rootStyle = getComputedStyle(document.documentElement);
    const rootFontSize = Number.parseFloat(rootStyle.fontSize) || 16;
    const toPx = (value) => {
      if (!value) return null;
      const trimmed = value.trim();
      if (trimmed.endsWith("rem")) return Number.parseFloat(trimmed) * rootFontSize;
      if (trimmed.endsWith("px")) return Number.parseFloat(trimmed);
      return null;
    };
    const tokens = {
      small: toPx(rootStyle.getPropertyValue("--radius-sm")),
      control: toPx(rootStyle.getPropertyValue("--radius-md")),
      medium: toPx(rootStyle.getPropertyValue("--radius-lg")),
      panel: toPx(rootStyle.getPropertyValue("--radius-xl")),
      extra: toPx(rootStyle.getPropertyValue("--radius-2xl")),
      // --td-comp-size-m 是 calc(...)，用探针元素解析成 px 再比较。
      controlHeight: (() => {
        const probe = document.createElement("div");
        probe.style.cssText = "position:absolute;left:-9999px;top:0;height:var(--td-comp-size-m);width:1px";
        document.body.append(probe);
        const height = Number.parseFloat(getComputedStyle(probe).height);
        probe.remove();
        return Number.isFinite(height) ? height : null;
      })(),
      fontFamily: rootStyle.getPropertyValue("--font-ui").split(",")[0].trim().replace(/^"|"$/g, ""),
    };
    const results = expectations.map((expectation) => {
      const node = document.querySelector(expectation.selector);
      if (!node) return { ...expectation, found: false };
      const style = getComputedStyle(node);
      return {
        ...expectation,
        found: true,
        borderRadius: style.borderTopLeftRadius,
        radiusPx: Number.parseFloat(style.borderTopLeftRadius),
        height: style.height,
        heightPx: Number.parseFloat(style.height),
        fontFamily: style.fontFamily.split(",")[0].trim().replace(/^"|"$/g, ""),
        borderTopWidth: style.borderTopWidth,
        backgroundColor: style.backgroundColor,
      };
    });
    return { tokens, results };
  }, EXPECTATIONS);

  const run = { ...state, injectedCss, tokens: measured.tokens, controls: measured.results, pageErrors };
  const { tokens } = measured;
  const close = (a, b) => a !== null && b !== null && Math.abs(a - b) <= 0.6;
  const expectedTokenScale = { small: 4, control: 6, medium: 9, panel: 12, extra: 16 };
  for (const [key, expectedPx] of Object.entries(expectedTokenScale)) {
    if (!close(tokens[key], expectedPx)) {
      failures.push({ state, name: `token:${key}`, detail: `token ${tokens[key]}px, expected ≈${expectedPx}px` });
    }
  }
  for (const control of measured.results) {
    if (!control.found) {
      failures.push({ state, name: control.name, detail: "selector not found" });
      continue;
    }
    const expectedRadius =
      control.radius === "small" ? tokens.small
        : control.radius === "control" ? tokens.control
          : control.radius === "medium" ? tokens.medium
            : control.radius === "panel" ? tokens.panel
              : control.radius === "large" ? tokens.extra
                : control.radius === "checkbox" ? 4
                  : control.radius === "none" ? 0
                    : control.radius === "round" ? null : null;
    if (control.radius === "round") {
      // 胶囊：圆角至少是高度的一半（且远大于控件圆角）。
      const minPill = control.heightPx / 2 - 0.6;
      if (!(control.radiusPx >= minPill)) failures.push({ state, name: control.name, detail: `pill radius ${control.borderRadius} < half height ${control.height}` });
      if (control.radiusPx <= (tokens.control ?? 0)) failures.push({ state, name: control.name, detail: `pill radius ${control.borderRadius} not larger than control radius` });
    } else if (expectedRadius !== null) {
      if (!close(control.radiusPx, expectedRadius)) {
        failures.push({ state, name: control.name, detail: `radius ${control.borderRadius}, expected ≈${expectedRadius}px (${control.radius})` });
      }
    }
    if (control.expectControlHeight === true) {
      if (!close(control.heightPx, tokens.controlHeight)) {
        failures.push({ state, name: control.name, detail: `height ${control.height}, expected ≈${tokens.controlHeight}px` });
      }
    }
    if (
      control.radius !== "none" &&
      !(tokens.fontFamily && String(control.fontFamily).includes(tokens.fontFamily)) &&
      !String(control.fontFamily).includes("system-ui") &&
      !String(control.fontFamily).includes("JetBrains")
    ) {
      failures.push({ state, name: control.name, detail: `font-family ${control.fontFamily}` });
    }
  }
  if (pageErrors.length > 0) failures.push({ state, name: "pageerror", detail: pageErrors });
  await page.screenshot({ path: join(outDir, `gallery-${state.theme}-${state.density}.png`), fullPage: true });
  report.runs.push(run);
  await context.close();
}

await writeFile(join(outDir, "control-gallery-report.json"), JSON.stringify(report, null, 2));
await browser.close();
server.close();

if (failures.length > 0) {
  console.error(`控件 token 收敛失败 ${failures.length} 项：`);
  for (const failure of failures.slice(0, 30)) console.error(" -", failure.name, `${failure.state.theme}/${failure.state.density}`, failure.detail);
  process.exit(1);
}
console.log(`控件 token 收敛通过：${report.runs.length} 组主题×密度，report=${join(outDir, "control-gallery-report.json")}`);

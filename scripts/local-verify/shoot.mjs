#!/usr/bin/env node
// 用真实 Chrome 按桌面视口打开 Console 路由，截图、读取 computed style 并执行 DOM 几何不变量检查。
// 用法：shoot.mjs --name <页面名> [--out <目录>] [--viewports 1024,1440,1920]
//                 [--style "<css 选择器>=<属性,属性>"]... [--wait <选择器>] [--click <选择器>]...
//                 [--assert-layout] [--no-layout-check] <路由或完整 URL>
// 每个视口输出 <out>/<name>-<宽>.png 与 <name>-<宽>.json（computed style、横向溢出、控制台错误、layoutInvariants）。
// 登录 cookie 取自 api.sh login 写入的 session.cookies；缺失时先运行 `api.sh login`。
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { evaluatePageLayout, resolvePlaywrightCore } from "./layout-invariants.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const state = process.env.FUSION_LOCAL_VERIFY_DIR ?? path.join(here, "../../.fusion/local-verify");
const baseUrl = `http://127.0.0.1:${process.env.FUSION_LOCAL_VERIFY_PORT ?? "8080"}`;
const chrome = process.env.FUSION_CHROME;
if (!chrome) throw new Error("缺少 FUSION_CHROME。请用 shoot.sh 启动，或把变量设为 Chrome 可执行文件。");
const { chromium } = resolvePlaywrightCore(path.join(state, "tools/node_modules/playwright-core"));

function parseArgs(argv) {
  const args = {
    out: ".",
    viewports: "1024,1440,1920",
    styles: [],
    clicks: [],
    target: undefined,
    assertLayout: false,
    layoutCheck: true,
  };
  for (let i = 0; i < argv.length; i++) {
    const flag = argv[i];
    if (!flag.startsWith("--")) args.target = flag;
    else if (flag === "--assert-layout") args.assertLayout = true;
    else if (flag === "--no-layout-check") args.layoutCheck = false;
    else if (flag === "--style") args.styles.push(argv[++i]);
    else if (flag === "--click") args.clicks.push(argv[++i]);
    else args[flag.slice(2)] = argv[++i];
  }
  if (!args.target || !args.name) throw new Error("需要 --name 与路由");
  return args;
}

function loadCookies() {
  const cookiePath = path.join(state, "session.cookies");
  if (!existsSync(cookiePath)) return [];
  const lines = readFileSync(cookiePath, "utf8").split("\n");
  return lines.filter((l) => l && (!l.startsWith("#") || l.startsWith("#HttpOnly_"))).map((line) => {
    const [domain, , pathValue, secure, expires, name, value] = line.replace("#HttpOnly_", "").split("\t");
    return { domain, path: pathValue, secure: secure === "TRUE", expires: Number(expires), name, value, httpOnly: true };
  });
}

function readStyles(specs) {
  return specs.map((spec) => {
    const [selector, props] = spec.split("=");
    const element = document.querySelector(selector);
    if (!element) return { selector, found: false };
    const computed = getComputedStyle(element);
    return { selector, found: true, styles: Object.fromEntries(props.split(",").map((p) => [p, computed.getPropertyValue(p)])) };
  });
}

async function shootViewport(browser, args, width) {
  const context = await browser.newContext({ viewport: { width: Number(width), height: 900 } });
  const cookies = loadCookies();
  if (cookies.length > 0) await context.addCookies(cookies);
  const page = await context.newPage();
  const consoleErrors = [];
  page.on("console", (m) => m.type() === "error" && consoleErrors.push(m.text()));
  page.on("pageerror", (e) => consoleErrors.push(String(e)));
  const url = args.target.startsWith("http") ? args.target : baseUrl + args.target;
  await page.goto(url, { waitUntil: args["wait-until"] ?? "networkidle" });
  if (args.wait) await page.waitForSelector(args.wait);
  for (const selector of args.clicks) await page.click(selector);
  const base = path.join(args.out, `${args.name}-${width}`);
  await page.screenshot({ path: `${base}.png`, fullPage: true });
  const report = {
    url: page.url(),
    viewport: Number(width),
    horizontalOverflow: await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth),
    styles: await page.evaluate(readStyles, args.styles),
    consoleErrors,
  };
  if (args.layoutCheck) report.layoutInvariants = await evaluatePageLayout(page);
  writeFileSync(`${base}.json`, JSON.stringify(report, null, 2));
  await context.close();
  console.log(`${base}.png`);
  return report;
}

function summarizeFailures(reports, args) {
  const failures = [];
  for (const report of reports) {
    if (report.consoleErrors.length > 0) {
      failures.push(`viewport ${report.viewport}: ${report.consoleErrors.length} console/page errors`);
    }
    const count = args.layoutCheck ? (report.layoutInvariants?.violationCount ?? 0) : 0;
    if (count > 0) {
      failures.push(`viewport ${report.viewport}: ${count} layout invariant violations`);
    }
  }
  return failures;
}

const args = parseArgs(process.argv.slice(2));
mkdirSync(args.out, { recursive: true });
const browser = await chromium.launch({ executablePath: chrome, args: ["--no-sandbox"] });
const reports = [];
try {
  for (const width of args.viewports.split(",")) {
    reports.push(await shootViewport(browser, args, width));
  }
} finally {
  await browser.close();
}

if (args.assertLayout) {
  const failures = summarizeFailures(reports, args);
  if (failures.length > 0) {
    console.error(`shoot --assert-layout failed:\n - ${failures.join("\n - ")}`);
    process.exit(1);
  }
}

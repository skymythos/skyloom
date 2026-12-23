#!/usr/bin/env node
import { chromium, devices } from "./index.mjs";

const argv = process.argv.slice(2);
if (argv[0] === "--version" || argv[0] === "-V") {
  console.log("Version 1.63.0 (Fusion managed browser)");
} else if (!argv.length || argv.includes("--help")) {
  console.log("Usage: playwright screenshot [--viewport-size width,height] [--full-page] [--wait-for-selector selector] [--timeout ms] URL file\n       playwright pdf [--timeout ms] URL file\nEnable browser: Sandbox → 附加功能; task scripts: fusion-harness browser serve");
} else {
  await render(argv).catch((error) => { console.error(error.message); process.exitCode = 1; });
}

async function render(args) {
  const action = args.shift();
  if (action !== "screenshot" && action !== "pdf") throw new Error("支持 screenshot 和 pdf；完整浏览器操作请使用 FUSION_PLAYWRIGHT_MODULE。");
  const options = { timeout: 30_000, fullPage: false };
  const values = [];
  const names = new Set(["--channel", "--viewport-size", "--timeout", "--wait-for-selector", "--wait-for-timeout", "--device"]);
  while (args.length) {
    const value = args.shift();
    if (value === "--full-page") { options.fullPage = true; continue; }
    if (!value.startsWith("--")) { values.push(value); continue; }
    if (!names.has(value) || !args.length) throw new Error(`无效参数：${value}`);
    options[value.slice(2)] = args.shift();
  }
  const timeout = Number(options.timeout);
  if (!Number.isFinite(timeout) || timeout <= 0 || timeout > 300_000 || values.length !== 2) throw new Error("需要 URL、输出文件和有效超时。");
  if (options.channel && options.channel !== "chromium") throw new Error("仅支持 Chromium。");
  const contextOptions = options.device ? devices[options.device] : { viewport: viewport(options["viewport-size"] ?? "1440,900") };
  if (!contextOptions) throw new Error("未知设备。");
  const browser = await chromium.launch({ timeout });
  try {
    const page = await browser.newPage(contextOptions);
    page.setDefaultTimeout(timeout);
    const response = await page.goto(values[0], { waitUntil: "domcontentloaded", timeout });
    if (response && !response.ok()) throw new Error(`页面 HTTP 状态异常: ${response.status()}`);
    if (options["wait-for-selector"]) await page.locator(options["wait-for-selector"]).waitFor();
    const delay = Number(options["wait-for-timeout"] ?? 0);
    if (!Number.isFinite(delay) || delay < 0 || delay > 60_000) throw new Error("等待时间超出范围。");
    if (delay) await page.waitForTimeout(delay);
    if (action === "pdf") await page.pdf({ path: values[1] });
    else await page.screenshot({ path: values[1], fullPage: options.fullPage });
  } finally {
    await browser.close();
  }
}

function viewport(value) {
  const [width, height, extra] = value.split(",").map(Number);
  if (!Number.isInteger(width) || !Number.isInteger(height) || extra !== undefined || width < 1 || height < 1 || width > 10000 || height > 10000) throw new Error("视口尺寸无效。");
  return { width, height };
}

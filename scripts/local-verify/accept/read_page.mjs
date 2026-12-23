#!/usr/bin/env node
// 打开一条 Console 路由，读出可见文案。缺少 FUSION_CHROME 时失败。
import { createRequire } from "node:module";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const state = process.env.FUSION_LOCAL_VERIFY_DIR ?? path.join(here, "../../../.fusion/local-verify");
const chrome = process.env.FUSION_CHROME;
if (!chrome) {
  console.error("缺少 FUSION_CHROME");
  process.exit(1);
}

function arg(name, fallback) {
  const index = process.argv.indexOf(name);
  return index >= 0 ? process.argv[index + 1] : fallback;
}

const target = arg("--url");
const runId = arg("--run", "");
const waitText = arg("--wait", "");
const viewport = Number(arg("--viewport", "1440"));
if (!target) {
  console.error("需要 --url");
  process.exit(1);
}

function loadCookies() {
  const file = process.env.FUSION_ACCEPT_COOKIE ?? path.join(state, "session.cookies");
  const lines = readFileSync(file, "utf8").split("\n");
  return lines.filter((line) => line && (!line.startsWith("#") || line.startsWith("#HttpOnly_"))).map((line) => {
    const [rawDomain, , cookiePath, secure, expires, name, value] = line.replace("#HttpOnly_", "").split("\t");
    const domain = rawDomain === "localhost.local" ? "localhost" : rawDomain;
    return { domain, path: cookiePath, secure: secure === "TRUE", expires: Number(expires), name, value, httpOnly: true };
  });
}

const { chromium } = createRequire(path.join(state, "tools", "x.js"))("playwright-core");
const browser = await chromium.launch({ executablePath: chrome, headless: true });
const page = await browser.newPage({ viewport: { width: viewport, height: 900 } });
await page.context().addCookies(loadCookies());
await page.addInitScript(() => localStorage.setItem("fusion-language", "zh-CN"));
await page.goto(target, { waitUntil: "domcontentloaded" });
const needle = waitText || runId;
if (needle) await page.getByText(needle, { exact: false }).first().waitFor({ timeout: 20000 });
for (const name of ["运行过程"]) {
  const button = page.getByRole("button", { name });
  if (await button.count()) await button.first().click();
}
const details = page.getByRole("button", { name: /步骤详情/ });
const count = await details.count();
for (let i = 0; i < count; i += 1) await details.nth(i).click();
await page.waitForTimeout(300);

let rowText = "";
let resultText = "";
let resultDisplay = "";
if (runId) {
  const row = page.locator("tr", { hasText: runId }).first();
  if (await row.count()) {
    rowText = await row.innerText();
    const cell = row.locator("td").nth(2);
    if (await cell.count()) {
      resultText = await cell.innerText();
      resultDisplay = await cell.evaluate((el) => getComputedStyle(el).display);
    }
  }
}
const activity = page.locator("ol").filter({ hasText: "运行开始" }).first();
const activityText = (await activity.count()) ? await activity.innerText() : "";
const attempts = page.getByText("尝试记录", { exact: false }).locator("xpath=..");
const attemptText = (await attempts.count()) ? await attempts.first().innerText() : "";
const bodyText = await page.locator("body").innerText();
await browser.close();
process.stdout.write(JSON.stringify({ url: page.url(), viewport, bodyText, rowText, resultText, resultDisplay, activityText, attemptText }));

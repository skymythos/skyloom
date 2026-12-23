import assert from "node:assert/strict";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../../../..");
export const state = resolve(process.env.FUSION_MAAS_REVIEW_STATE || resolve(root, ".fusion/local-verify/maas-integrated-pages"));
export const output = resolve(root, "output/maas-integrated-pages");
const config = JSON.parse(await readFile(resolve(state, "integration.json"), "utf8"));
export const urls = Object.fromEntries(["fusion", "maas", "gateway"].map(name => [name, `http://127.0.0.1:${config[name + "_port"]}`]));
const require = createRequire(import.meta.url);
const { chromium } = require(resolve(root, ".fusion/local-verify/tools/node_modules/playwright-core"));
export const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true });
export const report = { startedAt: new Date().toISOString(), status: "running", checks: [], screenshots: [], requests: [], errors: [], boundaries: ["本地隔离数据库和本地假供应商；不证明真实上游模型推理", "使用真实产品会话及HTTP接口，未拦截业务请求或注入假token"] };
await mkdir(resolve(output, "screenshots"), { recursive: true });

export async function context() {
  const value = await browser.newContext({ viewport: { width: 1440, height: 1100 } });
  await value.addInitScript(() => {
    if (location.protocol === "http:" || location.protocol === "https:") localStorage.setItem("tidemind.locale", "zh");
  });
  value.on("page", track);
  return value;
}
const maasAccess = new WeakMap();

export async function nativeMaaSAuthorization(page) {
  const token = await eventually(() => maasAccess.get(page.context()), Boolean, "等待原生 MaaS 页面建立会话");
  return { Authorization: "Bearer " + token };
}

function track(page) {
  page.on("pageerror", error => report.errors.push(error.message));
  page.on("response", response => {
    const url = new URL(response.url());
    if (url.origin === urls.maas && url.pathname === "/api/v1/auth/refresh" && response.status() === 200) {
      response.json().then(value => {
        if (value.data?.access_token) maasAccess.set(page.context(), value.data.access_token);
      }).catch(() => report.errors.push("原生 MaaS 会话响应不可解析"));
    }
    if (!url.pathname.startsWith("/api/") && !url.pathname.startsWith("/oidc/")) return;
    report.requests.push({ origin: url.origin, path: url.pathname, method: response.request().method(), status: response.status() });
  });
}
export async function capture(page, name) {
  const tour = page.getByRole("dialog", { name: "助手与任务协作", exact: true });
  if (await tour.count()) {
    await tour.getByRole("button", { name: "跳过", exact: true }).click();
    await tour.waitFor({ state: "hidden" });
  }
  for (const width of [1024, 1440, 1920]) {
    await page.setViewportSize({ width, height: 1100 });
    await page.evaluate(() => document.fonts.ready);
    const layout = await page.evaluate(() => ({ horizontalOverflow: document.documentElement.scrollWidth > innerWidth, headingFont: document.querySelector("h1,h2") ? getComputedStyle(document.querySelector("h1,h2")).fontSize : null }));
    assert(!layout.horizontalOverflow, `${name}-${width}: 页面横向溢出`);
    await page.screenshot({ path: resolve(output, `screenshots/${name}-${width}.png`), fullPage: true });
    report.screenshots.push({ name, width, ...layout });
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
}
export async function loginFusion(page, email, password) {
  await page.goto(urls.fusion + "/login");
  await page.locator('input[type="email"]').fill(email);
  await page.locator('input[type="password"]').fill(password);
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await page.waitForURL(url => !url.pathname.startsWith("/login"));
}
export async function identity(page) {
  const response = await page.request.get(urls.fusion + "/api/v1/auth/me");
  assert.equal(response.status(), 200);
  return (await response.json()).data;
}
export async function eventually(read, accept, title, timeout = 60_000) {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    const value = await read();
    if (accept(value)) return value;
    await new Promise(resolve => setTimeout(resolve, 500));
  }
  throw new Error(`${title}: 等待超时`);
}
export async function finish(error) {
  report.status = error ? "failed" : "passed";
  report.finishedAt = new Date().toISOString();
  // 不序列化异常对象；底层请求异常可能含请求头或不透明授权参数。
  if (error) report.errors.push("验收失败；详见本地执行日志，未发布请求凭据");
  await writeFile(resolve(output, "browser-report.json"), JSON.stringify(report, null, 2));
  await browser.close();
}

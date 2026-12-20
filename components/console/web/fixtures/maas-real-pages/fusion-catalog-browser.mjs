import assert from "node:assert/strict";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../../../..");
const state = resolve(root, ".fusion/local-verify/maas-real-pages");
const output = resolve(root, "output/maas-real-pages");
const { url } = JSON.parse(await readFile(resolve(state, "fusion/state.json"), "utf8"));
const { workspace } = JSON.parse(await readFile(resolve(state, "fusion/browser-identity.json"), "utf8"));
const access = JSON.parse(await readFile(resolve(state, "maas-catalog-access.json"), "utf8"));
const endpoint = new URL(access.baseUrl);
endpoint.hostname = "host.docker.internal";
const require = createRequire(import.meta.url);
const { chromium } = require(resolve(root, ".fusion/local-verify/tools/node_modules/playwright-core"));
const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true });
const page = await browser.newPage({ viewport: { width: 1440, height: 1100 } });
const report = { checks: [], layouts: [], errors: [], failed: [], source: "正式两侧应用和真实Gateway目录；未替换业务接口；管理员自己的本地测试Key，仅保存到当前管理员后台凭据" };
page.on("pageerror", error => report.errors.push(error.message));
page.on("response", response => { if (response.status() >= 500) report.failed.push({ url: response.url(), status: response.status() }); });
const button = name => page.getByRole("button", { name, exact: true });
async function capture(name) {
  await mkdir(resolve(output, "screenshots"), { recursive: true });
  for (const width of [1024, 1440, 1920]) {
    await page.setViewportSize({ width, height: 1100 });
    await page.evaluate(() => document.fonts.ready);
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth > innerWidth);
    assert(!overflow, `${name}-${width}: 横向溢出`);
    await page.screenshot({ path: resolve(output, `screenshots/fusion-${name}-${width}.png`), fullPage: true });
    report.layouts.push({ screen: name, width, horizontalOverflow: overflow });
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
}
try {
  await page.goto(url + "/login");
  await page.locator('input[type="email"]').fill("admin@example.test");
  await page.locator('input[type="password"]').fill("LocalDemoAdmin123!");
  await button("登录").click();
  await page.waitForURL(/\/w\//);
  await page.goto(`${url}/w/${workspace}/settings?section=platform-ai-gateway`);
  await page.getByRole("main").waitFor();
  const tour = page.getByRole("dialog", { name: "助手与任务协作", exact: true });
  if (await tour.count()) await tour.getByRole("button", { name: "跳过", exact: true }).click();
  await page.getByRole("tab", { name: "LLM", exact: true }).waitFor();
  const addGateway = button("添加网关");
  if (await addGateway.count()) {
    await addGateway.click();
    await page.locator("#gateway-name").fill("组织内置 MaaS");
    await page.getByRole("radio", { name: "自定义", exact: true }).click();
    await page.locator("#gateway-url").fill(endpoint.toString());
    await page.locator("#gateway-key").fill(access.apiKey);
    await capture("09-real-gateway-connection");
    await page.locator('form:has(#gateway-name) button[type="submit"]').click();
    await page.locator("#gateway-name").waitFor({ state: "hidden" });
    report.checks.push("管理员通过正式表单保存其本人MaaS测试Key和Gateway连接");
  }
  await button("添加模型").waitFor();
  await page.getByText(endpoint.toString(), { exact: true }).waitFor();
  const persisted = page.getByRole("row", { name: "模型 local-demo-model 配置", exact: true });
  if (!(await persisted.count())) {
    await button("添加模型").click();
    const candidate = page.getByRole("checkbox", { name: "选择候选模型 local-demo-model", exact: true });
    await candidate.waitFor({ timeout: 30000 });
    await capture("10-real-maas-catalog");
    await candidate.check();
    await button("添加已选 1 个模型").click();
    const protocol = page.getByRole("checkbox", { name: "模型 local-demo-model 支持 OpenAI Chat Completions", exact: true });
    await protocol.check();
    const contextCapacity = page.getByRole("spinbutton", { name: "模型 local-demo-model 上下文容量", exact: true });
    if (!(await contextCapacity.isVisible())) await button("编辑模型 local-demo-model").click();
    await contextCapacity.fill("32768");
    await page.getByRole("spinbutton", { name: "模型 local-demo-model 最大输出能力", exact: true }).fill("4096");
    await capture("11-real-model-configuration");
    const save = page.locator('[data-slot="gateway-save-footer"]').getByRole("button", { name: "保存配置", exact: true });
    await save.click();
    await save.waitFor({ state: "visible" });
    await page.waitForFunction(() => document.querySelector('[data-slot="gateway-save-footer"] button[aria-label="保存配置"]')?.disabled === true);
    report.checks.push("正式发现接口从Rust Gateway读取local-demo-model目录，原生表单配置并保存模型");
  }
  await page.reload();
  await page.getByRole("row", { name: "模型 local-demo-model 配置", exact: true }).waitFor();
  assert(await page.getByRole("checkbox", { name: "模型 local-demo-model 支持 OpenAI Chat Completions", exact: true }).isChecked());
  await button("编辑模型 local-demo-model").click();
  assert.equal(await page.getByRole("spinbutton", { name: "模型 local-demo-model 上下文容量", exact: true }).inputValue(), "32768");
  assert.equal(await page.getByRole("spinbutton", { name: "模型 local-demo-model 最大输出能力", exact: true }).inputValue(), "4096");
  await capture("12-real-model-saved");
  report.checks.push("刷新后已保存的真实Gateway模型仍存在；OpenAI Chat Completions协议、上下文32768、最大输出4096保持一致", "未验证真实模型推理，未把管理员凭据下发给其他成员");
  assert.deepEqual(report.errors, []);
  assert.deepEqual(report.failed, []);
  console.log(JSON.stringify({ checks: report.checks, screenshots: report.layouts.length }, null, 2));
} catch (error) {
  await page.screenshot({ path: resolve(output, "fusion-catalog-failure.png"), fullPage: true });
  throw error;
} finally {
  await writeFile(resolve(output, "fusion-catalog-report.json"), JSON.stringify(report, null, 2));
  await browser.close();
}

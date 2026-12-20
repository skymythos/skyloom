import assert from "node:assert/strict";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../../../..");
const state = resolve(root, ".fusion/local-verify/maas-real-pages");
const output = resolve(root, "output/maas-real-pages");
const { url } = JSON.parse(await readFile(resolve(state, "fusion/state.json"), "utf8"));
const require = createRequire(import.meta.url);
const { chromium } = require(resolve(root, ".fusion/local-verify/tools/node_modules/playwright-core"));
const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true });
await mkdir(resolve(output, "screenshots"), { recursive: true });
const page = await browser.newPage({ viewport: { width: 1440, height: 1100 } });
const report = { source: "正式 Console production build + 真实控制面/PostgreSQL；未替换浏览器网络请求", checks: [], layouts: [], errors: [], failed: [] };
page.on("pageerror", error => report.errors.push(error.message));
page.on("response", response => { if (response.status() >= 500) report.failed.push({ url: response.url(), status: response.status() }); });
const button = name => page.getByRole("button", { name, exact: true });
async function capture(name) {
  const tour = page.getByRole("dialog", { name: "助手与任务协作", exact: true });
  if (await tour.count()) {
    await tour.getByRole("button", { name: "跳过", exact: true }).click();
    await tour.waitFor({ state: "hidden" });
  }
  for (const width of [1024, 1440, 1920]) {
    await page.setViewportSize({ width, height: 1100 });
    await page.evaluate(() => document.fonts.ready);
    const layout = await page.evaluate(() => ({
      width: innerWidth, horizontalOverflow: document.documentElement.scrollWidth > innerWidth,
      heading: [...document.querySelectorAll("h1,h2")].slice(0, 5).map(element => ({ text: element.textContent, font: getComputedStyle(element).fontSize })),
    }));
    assert(!layout.horizontalOverflow, `${name}-${width}: 横向溢出`);
    report.layouts.push({ screen: name, ...layout });
    await page.screenshot({ path: resolve(output, `screenshots/fusion-${name}-${width}.png`), fullPage: true });
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
}
try {
  await page.goto(url + "/login");
  await page.locator("#login-title").waitFor();
  const setup = await page.getByText("初始化私有部署", { exact: true }).count();
  if (setup) {
    await capture("01-setup");
    const fields = page.locator("form input");
    const values = ["maas-real-pages-local-setup", "MaaS 联调工作区", "maas-review", "平台管理员", "admin@example.test", "LocalDemoAdmin123!"];
    assert.equal(await fields.count(), values.length);
    for (let index = 0; index < values.length; index++) await fields.nth(index).fill(values[index]);
    await button("创建管理员并登录").click();
    await page.waitForURL(/\/w\//);
    report.checks.push("真实浏览器提交管理员初始化，控制面写入新测试库并建立会话");
  } else {
    const passwordTab = page.getByRole("tab", { name: "邮箱密码", exact: true });
    if (await passwordTab.count()) await passwordTab.click();
    await page.locator('input[type="email"]').fill("admin@example.test");
    await page.locator('input[type="password"]').fill("LocalDemoAdmin123!");
    await button("登录").click();
    await page.waitForURL(/\/w\//);
  }
  const identityResponse = await page.request.get(url + "/api/v1/auth/me");
  assert.equal(identityResponse.status(), 200);
  const identity = (await identityResponse.json()).data;
  const workspace = identity.workspaceMemberships[0].workspaceId;
  await writeFile(resolve(state, "fusion/browser-identity.json"), JSON.stringify({ workspace, email: identity.email }, null, 2));
  const onboarding = await page.request.get(url + "/api/v1/account/onboarding-get");
  const onboardingState = (await onboarding.json()).data;
  if (!onboardingState.setupCompleted) {
    await page.goto(`${url}/w/${workspace}/onboarding`);
    await page.getByText("连接 LLM Gateway", { exact: true }).waitFor();
    await capture("02-onboarding-gateway");
    const seed = await page.evaluate(async revision => {
      const response = await fetch("/api/v1/account/onboarding-save", { method: "POST", headers: { "Content-Type": "application/json", "Idempotency-Key": crypto.randomUUID() }, body: JSON.stringify({ action: "complete-setup", expectedRevision: revision }) });
      return response.status;
    }, onboardingState.revision);
    assert.equal(seed, 200);
    report.checks.push("正常页面验收账户通过正式onboarding API预置完成状态；未验证Embedding/Sandbox的完整首次配置，不将预置状态当作完成证据");
  }
  await page.goto(`${url}/w/${workspace}/settings?section=platform-ai-gateway`);
  await page.getByRole("tab", { name: "LLM", exact: true }).waitFor();
  await capture("02-model-service");
  if (await button("添加网关").count()) {
    await button("添加网关").click();
    await page.locator("#gateway-name").waitFor();
    await page.locator("#gateway-name").fill("组织内置 MaaS");
    await page.getByRole("radio", { name: "自定义", exact: true }).click();
    await page.locator("#gateway-url").fill("http://127.0.0.1:18880/v1");
    await capture("03-gateway-form");
    await page.keyboard.press("Escape");
    const discard = page.getByRole("button", { name: /放弃更改并离开|放弃.*离开/ });
    if (await discard.count()) await discard.click();
  }
  await page.goto(`${url}/w/${workspace}/settings?section=platform-members`);
  await button("创建账号").waitFor();
  await capture("04-members");
  const memberRow = page.getByText("member@example.test", { exact: true });
  if (!(await memberRow.count())) {
    await button("创建账号").click();
    const dialog = page.getByRole("dialog", { name: "创建平台账号", exact: true });
    await dialog.getByRole("textbox", { name: "姓名", exact: true }).fill("林悦");
    await dialog.getByRole("textbox", { name: "账号邮箱", exact: true }).fill("member@example.test");
    await capture("05-create-member");
    await dialog.getByRole("button", { name: "创建账号", exact: true }).click();
    await dialog.getByRole("button", { name: "完成", exact: true }).waitFor();
    await dialog.getByRole("button", { name: "完成", exact: true }).click();
  }
  await memberRow.waitFor();
  await page.reload();
  await memberRow.waitFor();
  await capture("06-member-saved");
  report.checks.push("真实平台成员表单创建成功，刷新后成员仍存在；未伪造MaaS自动开户");
  await page.goto(`${url}/w/${workspace}/chat`);
  await page.getByRole("main").waitFor();
  await capture("07-chat");
  report.checks.push("正式SkyBot聊天页面可打开；未发起无真实模型与Sandbox支持的假推理");
  await page.goto(url + "/account/profile");
  await page.getByText("admin@example.test", { exact: false }).first().waitFor();
  await capture("08-account");
  assert.deepEqual(report.errors, []);
  assert.deepEqual(report.failed, []);
  report.workspace = workspace;
  report.url = url;
  console.log(JSON.stringify({ checks: report.checks, screenshots: report.layouts.length, url }, null, 2));
} finally {
  await writeFile(resolve(output, "fusion-browser-report.json"), JSON.stringify(report, null, 2));
  await browser.close();
}

import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { capture, context, eventually, finish, identity, loginFusion, report, state, urls } from "./integrated-browser-support.mjs";
import { configureNativeCatalog, personalKey } from "./integrated-maas-catalog.mjs";
import { verifyMembers } from "./integrated-members.mjs";

const account = { email: "admin@example.test", password: "LocalDemoAdmin123!" };
const session = await context();
const page = await session.newPage();
let failure;

async function getData(path) {
  const response = await page.request.get(urls.fusion + path);
  assert.equal(response.status(), 200, path);
  return (await response.json()).data;
}

async function initializeAdministrator() {
  await page.goto(urls.fusion + "/login");
  await page.locator("#login-title").waitFor();
  if (await page.getByText("初始化私有部署", { exact: true }).count()) {
    await capture(page, "fusion-01-initialize");
    const fields = page.locator("form input");
    const values = ["maas-real-pages-local-setup", "MaaS 真实集成", "native-integration", "平台管理员", account.email, account.password];
    assert.equal(await fields.count(), values.length);
    for (let index = 0; index < values.length; index++) await fields.nth(index).fill(values[index]);
    await page.getByRole("button", { name: "创建管理员并登录", exact: true }).click();
    await page.waitForURL(/\/w\//);
    report.checks.push("正式初始化表单建立管理员和会话，未预置完成首次配置");
  } else {
    await loginFusion(page, account.email, account.password);
  }
  const current = await identity(page);
  assert.equal(current.email, account.email);
  assert.equal(current.platformRole, "admin");
  const workspace = current.workspaceMemberships[0]?.workspaceId;
  assert(workspace, "初始化未建立工作区");
  report.workspace = workspace;
  await writeFile(resolve(state, "browser-admin.json"), JSON.stringify({ ...account, workspace }), { mode: 0o600 });
  await page.goto(`${urls.fusion}/w/${workspace}/onboarding?step=platform-llm`);
  return workspace;
}

async function selectBuiltin() {
  await page.getByRole("heading", { name: "连接 LLM Gateway", exact: true }).waitFor();
  await eventually(() => getData("/api/v1/platform/maas-get"), value => value.deploymentAvailable, "内置部署允许接入");
  await capture(page, "fusion-02-builtin-choice");
  const status = await getData("/api/v1/platform/maas-get");
  if (!status.selected) await page.getByRole("button", { name: "使用内置 MaaS", exact: true }).click();
  const ready = await eventually(() => getData("/api/v1/platform/maas-get"), value => value.selected && value.ready, "平台专属项目凭据准备");
  assert(ready.gatewayId);
  assert.equal(ready.consoleUrl, urls.maas);
  await capture(page, "fusion-03-builtin-ready");
  report.checks.push(status.selected
    ? "已选择的内置 MaaS 在保留数据库后仍就绪，平台专属项目凭据可继续使用"
    : "真实首次配置明确选择内置 MaaS，平台专属项目凭据完成持久准备");
}

async function nativeAdministrator() {
  const popup = session.waitForEvent("page");
  await page.getByRole("link", { name: "打开 MaaS 控制台", exact: true }).click();
  const maas = await popup;
  await maas.waitForLoadState("domcontentloaded");
  if (!new URL(maas.url()).pathname.startsWith("/workspace/")) {
    await maas.getByRole("button", { name: "使用平台账号登录", exact: true }).click();
  }
  await maas.waitForURL(url => url.origin === urls.maas && url.pathname.startsWith("/workspace/"), { timeout: 30_000 });
  await configureNativeCatalog(maas);
  const key = await personalKey(maas);
  assert(key.id);
  await maas.goto(urls.maas + "/workspace/api-keys");
  await maas.getByRole("heading", { name: "API 密钥", exact: true }).waitFor();
  await capture(maas, "maas-04-admin-personal-key");
  report.checks.push("MaaS 通过标准 OIDC 复用 Skymythos 管理员会话，未建立本地密码登录");
  return key;
}

async function enableCatalog(workspace) {
  await page.goto(`${urls.fusion}/w/${workspace}/onboarding?step=platform-llm`);
  await page.getByRole("button", { name: "读取模型", exact: true }).click();
  const model = "local-integration-model";
  const candidate = page.getByRole("checkbox", { name: `选择候选模型 ${model}`, exact: true });
  await candidate.waitFor();
  await capture(page, "fusion-04-native-model-catalog");
  if (!(await candidate.isChecked())) await candidate.check();
  const capacity = page.getByRole("spinbutton", { name: `模型 ${model} 上下文容量`, exact: true });
  if (!(await capacity.isVisible())) await page.getByRole("button", { name: `编辑模型 ${model}`, exact: true }).click();
  await page.getByRole("checkbox", { name: `模型 ${model} 支持 OpenAI Chat Completions`, exact: true }).check();
  await capacity.fill("32768");
  await page.getByRole("spinbutton", { name: `模型 ${model} 最大输出能力`, exact: true }).fill("4096");
  await capture(page, "fusion-05-enable-model");
  await page.getByRole("button", { name: "保存并继续", exact: true }).click();
  await eventually(() => getData("/api/v1/llm-gateway/get"), value => value.some(gateway => gateway.models.some(item => item.modelId === model)), "模型持久保存");
  report.checks.push("Skymythos 从真实 Rust Gateway 发现目录，并通过首次配置表单明确启用测试模型");
  report.boundaries.push("本次只确认 MaaS 接入与 LLM 首步；Embedding、Sandbox 和真实模型推理按各自前置条件另行验收");
}

try {
  const workspace = await initializeAdministrator();
  await selectBuiltin();
  const administratorKey = await nativeAdministrator();
  await eventually(() => getData("/api/v1/account/maas-get"), value => value.state === "ready", "管理员个人凭据准备");
  report.checks.push("管理员个人凭据已自动写入 Skymythos 加密存储");
  await enableCatalog(workspace);
  await verifyMembers(page, administratorKey);
  assert.deepEqual(report.errors, []);
  console.log(JSON.stringify({ checks: report.checks, screenshots: report.screenshots.length, urls }, null, 2));
} catch (error) {
  failure = error;
  throw error;
} finally {
  await finish(failure);
}

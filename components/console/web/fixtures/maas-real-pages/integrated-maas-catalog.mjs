import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { capture, nativeMaaSAuthorization, report, state, urls } from "./integrated-browser-support.mjs";

// 供应商与模型通过 MaaS 原生表单持久化；测试供应商只提供目录，不证明真实推理。
export async function configureNativeCatalog(page) {
  const config = JSON.parse(await readFile(resolve(state, "maas-state.json"), "utf8"));
  const button = (name, scope = page) => scope.getByRole("button", { name, exact: true });
  await page.goto(urls.maas + "/workspace/providers");
  await button("新建供应商").first().waitFor();
  await capture(page, "maas-01-providers");
  if (!(await page.getByText("本地集成测试供应商", { exact: true }).count())) {
    await button("新建供应商").first().click();
    await page.getByRole("dialog").waitFor();
    await page.getByRole("button", { name: /自定义.*手动填写/ }).click();
    const dialog = page.getByRole("dialog").last();
    await dialog.getByLabel("名称", { exact: false }).fill("本地集成测试供应商");
    await dialog.getByRole("button", { name: "添加 OpenAI Base URL", exact: true }).click();
    await dialog.getByLabel("OpenAI Base URL", { exact: true }).fill(config.upstream + "/v1");
    await dialog.getByLabel("ApiKey", { exact: false }).fill("sk-local-integration-not-a-real-provider-key");
    await button("创建", dialog).click();
    await page.getByText("本地集成测试供应商", { exact: true }).first().waitFor();
  }
  const receipt = resolve(state, "integration-test-credit.json");
  if (!existsSync(receipt)) {
    await button("充值").first().click();
    const credit = page.getByRole("dialog", { name: "充值", exact: true });
    await credit.getByLabel("供应商", { exact: false }).click();
    await page.getByRole("option", { name: "本地集成测试供应商", exact: true }).click();
    await credit.locator('input[inputmode="decimal"]').fill("100");
    await button("充值", credit).click();
    await credit.waitFor({ state: "hidden" });
    await writeFile(receipt, JSON.stringify({ amount: "100", simulatedLedgerOnly: true }), { mode: 0o600 });
  }
  report.boundaries.push("测试供应商通过原生充值表单增加本地账本余额，不涉及真实资金");
  await capture(page, "maas-02-provider-saved");
  await page.goto(urls.maas + "/workspace/supply-models");
  await page.getByRole("heading", { name: "模型管理", exact: true }).waitFor();
  if (!(await page.getByText("local-integration-model", { exact: true }).count())) {
    await button("新建模型").click();
    const dialog = page.getByRole("dialog", { name: "添加模型", exact: true });
    await dialog.waitFor();
    await dialog.getByPlaceholder("搜索已有模型，或输入新名称").fill("local-integration-model");
    await page.keyboard.press("Tab");
    await dialog.getByLabel("供应商", { exact: false }).click();
    await page.getByRole("option", { name: "本地集成测试供应商", exact: true }).click();
    await dialog.getByLabel("上游模型名", { exact: false }).fill("demo-local-model");
    await button("保存", dialog).click();
    await dialog.waitFor({ state: "hidden" });
  }
  await page.reload();
  await page.getByText("local-integration-model", { exact: true }).first().waitFor();
  await capture(page, "maas-03-model-saved");
  report.checks.push("管理员通过统一登录进入 MaaS 原生供应商与模型表单，保存后刷新仍存在");
}

export async function maasSession(page) {
  return nativeMaaSAuthorization(page);
}

// 仅在内存中比较默认个人 Key；报告及截图始终使用原生页面的掩码。
export async function personalKey(page) {
  const headers = await maasSession(page);
  const response = await page.request.get(urls.maas + "/api/v1/apikey/personal", { headers });
  assert.equal(response.status(), 200);
  const key = (await response.json()).data.key;
  assert(key?.id, "缺少默认个人 Key");
  const revealed = await page.request.post(urls.maas + "/api/v1/apikey/reveal", {
    headers, data: { key_id: key.id },
  });
  assert.equal(revealed.status(), 200);
  const secret = (await revealed.json()).data.full_secret;
  assert(secret, "个人 Key 不可恢复交付");
  return { id: String(key.id), secret };
}

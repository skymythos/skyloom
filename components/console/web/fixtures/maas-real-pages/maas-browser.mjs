import assert from 'node:assert/strict';
import { readFile, mkdir, writeFile } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../../../../..');
const state = resolve(root, '.fusion/local-verify/maas-real-pages');
const config = JSON.parse(await readFile(resolve(state, 'maas-state.json'), 'utf8'));
const require = createRequire(import.meta.url);
const { chromium } = require(resolve(root, '.fusion/local-verify/tools/node_modules/playwright-core'));
const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', headless: true });
const adminStorage = resolve(state, 'maas-admin-session.json');
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, ...(existsSync(adminStorage) ? { storageState: adminStorage } : {}) });
await context.addInitScript(() => localStorage.setItem('tidemind.locale', 'zh'));
const page = await context.newPage();
const calls = [];
const errors = [];
const shots = [];
function track(target) {
  target.on('pageerror', error => errors.push(error.message));
  target.on('response', response => { if (new URL(response.url()).pathname.startsWith('/api/')) calls.push({ method: response.request().method(), path: new URL(response.url()).pathname, status: response.status() }); });
  target.on('request', request => { if (/^https?:/.test(request.url()) && !request.url().startsWith(config.url)) errors.push('Unexpected browser request: ' + new URL(request.url()).origin); });
}
track(page);
await mkdir(resolve(state, 'screenshots'), { recursive: true });
const button = (name, scope = page) => scope.getByRole('button', { name, exact: true });
async function capture(name) {
  for (const width of [1024, 1440, 1920]) {
    await page.setViewportSize({ width, height: 1000 });
    await page.screenshot({ path: resolve(state, `screenshots/maas-${name}-${width}.png`), fullPage: true });
    const geometry = await page.evaluate(() => ({ horizontalOverflow: document.documentElement.scrollWidth > innerWidth, heading: document.querySelector('h1') ? getComputedStyle(document.querySelector('h1')).fontSize : null }));
    assert(!geometry.horizontalOverflow, `${name} ${width}: page overflow`);
    shots.push({ name, width, ...geometry });
  }
  await page.setViewportSize({ width: 1440, height: 1000 });
}
async function login(email, password) {
  await page.goto(config.url + '/login');
  await page.getByLabel('邮箱', { exact: true }).fill(email);
  await page.getByLabel('密码', { exact: true }).fill(password);
  await button('登录').click();
  await page.waitForURL('**/workspace/**');
}
const credentials = { admin: { email: 'admin@example.test', password: 'LocalDemoAdmin123!' }, member: { email: 'member@example.test', password: 'LocalDemoMember123!' } };
try {
  await page.goto(config.url + '/login');
  const status = await (await context.request.get(config.url + '/api/v1/auth/bootstrap/status')).json();
  if (status.data.required) {
    await page.getByRole('heading', { name: '初始化账号密码' }).waitFor();
    await capture('01-initialize');
    await page.getByLabel('管理员姓名', { exact: true }).fill('演示管理员');
    await page.getByLabel('邮箱', { exact: true }).fill(credentials.admin.email);
    await page.getByLabel('密码', { exact: true }).fill(credentials.admin.password);
    await page.getByLabel('确认密码', { exact: true }).fill(credentials.admin.password);
    await button('创建管理员账户').click();
    await page.getByRole('heading', { name: '登录', exact: true }).waitFor();
  }
  await page.waitForFunction(() => document.querySelector('h1')?.textContent === '登录' || location.pathname.startsWith('/workspace/'));
  if (new URL(page.url()).pathname === '/login') {
    await capture('02-login');
    await login(credentials.admin.email, credentials.admin.password);
  }
  await context.storageState({ path: adminStorage });
  await page.goto(config.url + '/workspace/providers');
  await button('新建供应商').first().waitFor();
  await capture('03-providers');
  if (await page.getByText('本地演示供应商', { exact: true }).count() === 0) {
    await button('新建供应商').first().click();
    await page.getByRole('dialog').waitFor();
    await capture('04-provider-templates');
    await page.getByRole('button', { name: /自定义.*手动填写/ }).click();
    await capture('05-provider-create');
    const providerDialog = page.getByRole('dialog').last();
    await providerDialog.getByLabel('名称', { exact: false }).fill('本地演示供应商');
    await providerDialog.getByRole('button', { name: '添加 OpenAI Base URL', exact: true }).click();
    await providerDialog.getByLabel('OpenAI Base URL', { exact: true }).fill(config.upstream + '/v1');
    await providerDialog.getByLabel('ApiKey', { exact: false }).fill('sk-local-demo-not-a-real-provider-key');
    await capture('06-provider-filled');
    await button('创建', providerDialog).click();
    await page.getByText('本地演示供应商', { exact: true }).first().waitFor();
  }
  await capture('07-provider-saved');
  if (!existsSync(resolve(state, 'maas-credit-applied.json'))) {
    await button('充值').first().click();
    const credit = page.getByRole('dialog', { name: '充值', exact: true });
    await credit.getByLabel('供应商', { exact: false }).click();
    await page.getByRole('option', { name: '本地演示供应商', exact: true }).click();
    await credit.locator('input[inputmode="decimal"]').fill('100');
    await capture('07b-provider-balance');
    await button('充值', credit).click();
    await credit.waitFor({ state: 'hidden' });
    await writeFile(resolve(state, 'maas-credit-applied.json'), JSON.stringify({ amount: '100', simulatedLedgerOnly: true }));
  }
  await page.goto(config.url + '/workspace/supply-models');
  await page.getByRole('heading', { name: '模型管理', exact: true }).waitFor();
  await capture('08-models');
  if (await page.getByText('local-demo-model', { exact: true }).count() === 0) {
    await button('新建模型').click();
    const modelDialog = page.getByRole('dialog', { name: '添加模型', exact: true });
    await modelDialog.waitFor();
    await capture('09-model-create');
    await modelDialog.getByPlaceholder('搜索已有模型，或输入新名称').fill('local-demo-model');
    await page.keyboard.press('Tab');
    await modelDialog.getByLabel('供应商', { exact: false }).click();
    await page.getByRole('option', { name: '本地演示供应商', exact: true }).click();
    await modelDialog.getByLabel('上游模型名', { exact: false }).fill('demo-local-model');
    await capture('10-model-filled');
    await button('保存', modelDialog).click();
    await modelDialog.waitFor({ state: 'hidden' });
  }
  await capture('11-model-saved');
  await page.goto(config.url + '/workspace/members');
  await button('创建账户').waitFor();
  await capture('12-members');
  if (await page.getByText(credentials.member.email, { exact: true }).count() === 0) {
    await button('创建账户').click();
    const memberDialog = page.getByRole('dialog', { name: '创建账户', exact: true });
    await memberDialog.waitFor();
    await capture('13-member-create');
    await memberDialog.getByLabel('姓名', { exact: false }).fill('演示成员');
    await memberDialog.getByLabel('邮箱（登录账户）', { exact: false }).fill(credentials.member.email);
    await memberDialog.locator('input[autocomplete="new-password"]').nth(0).fill(credentials.member.password);
    await memberDialog.locator('input[autocomplete="new-password"]').nth(1).fill(credentials.member.password);
    await capture('14-member-filled');
    await button('创建账户', memberDialog).click();
    await memberDialog.waitFor({ state: 'hidden' });
    await page.getByText(credentials.member.email, { exact: true }).waitFor();
    await capture('15-member-created');
  }
  const row = page.getByRole('row').filter({ hasText: credentials.member.email });
  await button('编辑', row).click();
  const editDialog = page.getByRole('dialog').last();
  await editDialog.getByLabel('姓名', { exact: false }).fill('演示成员（已编辑）');
  await capture('16-member-edit');
  await button('保存更改', editDialog).click();
  await editDialog.waitFor({ state: 'hidden' });
  await page.getByText('演示成员（已编辑）', { exact: true }).waitFor();
  await capture('17-members-saved');
  await page.goto(config.url + '/workspace/api-keys');
  await page.getByRole('heading', { name: 'API 密钥', exact: true }).waitFor();
  await capture('18-admin-keys');
  const authResponse = await context.request.post(config.url + '/api/v1/auth/refresh', { headers: { 'X-Auth-Transport': 'cookie' }, data: {} });
  const auth = (await authResponse.json()).data;
  assert(auth.access_token);
  const headers = { Authorization: 'Bearer ' + auth.access_token };
  const personal = (await (await context.request.get(config.url + '/api/v1/apikey/personal', { headers })).json()).data.key;
  const revealed = (await (await context.request.post(config.url + '/api/v1/apikey/reveal', { headers, data: { key_id: personal.id } })).json()).data;
  assert(revealed.full_secret);
  await writeFile(resolve(state, 'maas-catalog-access.json'), JSON.stringify({ baseUrl: config.gateway_url + '/v1', apiKey: revealed.full_secret, scope: 'local demo administrator only; do not use as shared platform identity' }, null, 2), { mode: 0o600 });
  if (config.gateway_url) {
    const modelsResponse = await context.request.get(config.gateway_url + '/v1/models', { headers: { Authorization: 'Bearer ' + revealed.full_secret } });
    const models = await modelsResponse.json();
    assert.equal(modelsResponse.status(), 200);
    await writeFile(resolve(state, 'maas-gateway-models.json'), JSON.stringify(models, null, 2));
    await writeFile(resolve(state, 'maas-supply-models.json'), JSON.stringify(await (await context.request.get(config.url + '/api/v1/supply/models', { headers })).json(), null, 2));
    assert(models.data.some(model => model.id === 'local-demo-model'));
  }
  await writeFile(resolve(state, 'maas-catalog-access.json'), JSON.stringify({ baseUrl: config.gateway_url + '/v1', apiKey: revealed.full_secret, scope: 'local demo administrator only; do not use as shared platform identity' }, null, 2), { mode: 0o600 });
  await context.storageState({ path: adminStorage });
  const memberStorage = resolve(state, 'maas-member-session.json');
  const memberContext = await browser.newContext({ viewport: { width: 1440, height: 1000 }, ...(existsSync(memberStorage) ? { storageState: memberStorage } : {}) });
  await memberContext.addInitScript(() => localStorage.setItem('tidemind.locale', 'zh'));
  const memberPage = await memberContext.newPage();
  track(memberPage);
  await memberPage.goto(config.url + '/login');
  await memberPage.waitForFunction(() => document.querySelector('h1')?.textContent === '登录' || location.pathname.startsWith('/workspace/'));
  if (new URL(memberPage.url()).pathname === '/login') {
    await memberPage.getByLabel('邮箱', { exact: true }).fill(credentials.member.email);
    await memberPage.getByLabel('密码', { exact: true }).fill(credentials.member.password);
    await memberPage.getByRole('button', { name: '登录', exact: true }).click();
  }
  await memberPage.waitForURL('**/workspace/**');
  await memberPage.getByRole('button', { name: '查看明文', exact: true }).waitFor();
  for (const width of [1024, 1440, 1920]) {
    await memberPage.setViewportSize({ width, height: 1000 });
    await memberPage.screenshot({ path: resolve(state, `screenshots/maas-19-member-personal-key-${width}.png`), fullPage: true });
    assert(!await memberPage.evaluate(() => document.documentElement.scrollWidth > innerWidth));
    shots.push({ name: '19-member-personal-key', width, horizontalOverflow: false });
  }
  await memberPage.getByRole('button', { name: '查看明文', exact: true }).click();
  await memberPage.getByRole('button', { name: '隐藏明文', exact: true }).waitFor();
  await memberPage.getByRole('button', { name: '隐藏明文', exact: true }).click();
  await memberPage.goto(config.url + '/workspace/models');
  await memberPage.getByText('local-demo-model', { exact: true }).first().waitFor();
  for (const width of [1024, 1440, 1920]) {
    await memberPage.setViewportSize({ width, height: 1000 });
    await memberPage.screenshot({ path: resolve(state, `screenshots/maas-20-member-models-${width}.png`), fullPage: true });
    shots.push({ name: '20-member-models', width });
  }
  await memberContext.storageState({ path: resolve(state, 'maas-member-session.json') });
  await memberContext.close();
  assert.deepEqual(errors, []);
  console.log('PASS: real MaaS initialization, provider/model/member forms, admin keys, member password login and personal key; three desktop viewports; no intercepted API success.');
  await writeFile(resolve(state, 'maas-credentials.json'), JSON.stringify(credentials, null, 2), { mode: 0o600 });
  await writeFile(resolve(state, 'maas-browser-report.json'), JSON.stringify({ calls, errors, shots }, null, 2));
} catch (error) {
  await page.screenshot({ path: resolve(state, 'maas-browser-failure.png'), fullPage: true });
  await writeFile(resolve(state, 'maas-current-body.txt'), await page.locator('body').innerText());
  await writeFile(resolve(state, 'maas-inputs.json'), JSON.stringify(await page.locator('input,button[role=combobox],label').evaluateAll(elements => elements.map(el => ({ tag:el.tagName, id:el.id, label:el.textContent, for:el.getAttribute('for'), role:el.getAttribute('role'), ariaLabel:el.getAttribute('aria-label'), placeholder:el.getAttribute('placeholder') }))), null, 2));
  throw error;
} finally {
  await context.storageState({ path: adminStorage });
  await browser.close();
}

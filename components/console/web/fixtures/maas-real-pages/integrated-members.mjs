import assert from "node:assert/strict";
import { randomBytes, randomUUID } from "node:crypto";
import { readFile, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { capture, context, eventually, identity, report, state, urls } from "./integrated-browser-support.mjs";
import { personalKey } from "./integrated-maas-catalog.mjs";

async function command(page, path, data) {
  const response = await page.request.post(urls.fusion + path, {
    headers: { "Idempotency-Key": randomUUID(), Origin: urls.fusion }, data,
  });
  assert(response.ok(), `${path}: HTTP ${response.status()}`);
  return (await response.json()).data;
}

async function memberAccount(admin) {
  const file = resolve(state, "browser-member.json");
  try { return JSON.parse(await readFile(file, "utf8")); } catch (error) { if (error.code !== "ENOENT") throw error; }
  const account = { email: "member@example.test", password: randomBytes(32).toString("base64url") };
  const value = await command(admin, "/api/v1/team/create-account", {
    email: account.email, displayName: "集成测试成员", platformRole: "member", initialPassword: account.password,
  });
  assert(value.user.userId);
  assert.equal(value.user.workspaceMemberships.length, 0, "创建平台账号不应隐式授权 Workspace");
  account.userId = value.user.userId;
  await writeFile(file, JSON.stringify(account), { mode: 0o600 });
  report.checks.push("通过真实管理 API 创建平台成员，未给账号隐式添加工作区；成员管理页面不作为本步骤的浏览器验收");
  return account;
}

async function signIn(page, account) {
  await page.goto(urls.maas + "/login");
  await page.getByRole("button", { name: "使用平台账号登录", exact: true }).click();
  await page.waitForURL(url => url.origin === urls.fusion && url.pathname === "/login");
  await capture(page, "fusion-06-member-oidc-login");
  await page.locator('input[type="email"]').fill(account.email);
  await page.locator('input[type="password"]').fill(account.password);
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await page.waitForURL(url => url.origin === urls.maas && url.pathname.startsWith("/workspace/"), { timeout: 30_000 });
}

async function accountStatus(page) {
  const response = await page.request.get(urls.fusion + "/api/v1/account/maas-get");
  assert.equal(response.status(), 200);
  return (await response.json()).data;
}

async function modelsStatus(page, secret) {
  const response = await page.request.get(urls.gateway + "/v1/models", { headers: { Authorization: "Bearer " + secret } });
  return response.status();
}

// 新浏览器无两侧 Cookie：从 MaaS 发起再经 Fusion 真密码登录，覆盖服务端授权事务恢复。
export async function verifyMembers(admin, administratorKey) {
  const account = await memberAccount(admin);
  const session = await context();
  const member = await session.newPage();
  await signIn(member, account);
  const current = await identity(member);
  assert.equal(current.userId, account.userId);
  assert.equal(current.platformRole, "member");
  await eventually(() => accountStatus(member), value => value.state === "ready", "普通成员个人凭据准备");
  const first = await personalKey(member);
  assert(first.id !== administratorKey.id && first.secret !== administratorKey.secret, "成员必须持有独立个人 Key");
  await member.goto(urls.maas + "/workspace/api-keys");
  await member.getByRole("button", { name: "查看明文", exact: true }).waitFor();
  await capture(member, "maas-05-member-personal-key");
  const retry = await member.request.post(urls.fusion + "/api/v1/account/maas-retry", { headers: { "Idempotency-Key": randomUUID(), Origin: urls.fusion } });
  assert.equal(retry.status(), 200);
  await eventually(() => accountStatus(member), value => value.state === "ready", "个人凭据重试");
  const repeated = await personalKey(member);
  assert(first.id === repeated.id && first.secret === repeated.secret, "幂等重试不能轮换个人 Key");
  assert.equal(await modelsStatus(member, first.secret), 200);
  await member.goto(urls.maas + "/workspace/models");
  await member.getByText("local-integration-model", { exact: true }).first().waitFor();
  await capture(member, "maas-06-member-models");
  report.checks.push("新成员通过 Skymythos 登录恢复进入同一 MaaS 成员，默认个人 Key 独立，重复准备不轮换且可读取真实模型目录");
  await command(admin, "/api/v1/team/set-user-status", { userId: account.userId, status: "suspended" });
  await eventually(() => modelsStatus(member, first.secret), status => status === 401 || status === 403, "成员停用传播到模型 Gateway", 90_000);
  const disabled = await member.request.get(urls.fusion + "/api/v1/auth/me");
  assert(disabled.status() === 401 || disabled.status() === 403, "停用账户仍能使用原 Fusion 会话");
  await command(admin, "/api/v1/team/set-user-status", { userId: account.userId, status: "active" });
  await eventually(() => modelsStatus(member, first.secret), status => status === 200, "成员恢复传播到 Gateway", 90_000);
  report.checks.push("平台账号停用撤销 Fusion 会话访问与个人模型 Key，恢复后原 Key 重新可用；未使用 Workspace 变动替代账号生命周期");
  await session.close();
}

// Production UI regression: real control geometry, isolated read-only API boundary.
// PREVIEW_URL=http://127.0.0.1:5198 PLAYWRIGHT_MODULE=<playwright path> node <this file>
// EXPECT_MISALIGNMENT=1 verifies that a pre-fix build reproduces the defect.
import { dashboardFixture } from "./data.ts";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { mkdir, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright-core");
const base = process.env.PREVIEW_URL || "http://127.0.0.1:5198";
const out = resolve(process.env.OUTPUT_DIR || "output/verification/team-overview-live");
const stamp = "2026-10-28T00:00:00Z";
const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true });
let scenario = "normal";
const report = { layouts: [], errors: [], writes: [], expectMisalignment: process.env.EXPECT_MISALIGNMENT === "1" };
await mkdir(out, { recursive: true });
try {
  const page = await browser.newPage();
  page.on("pageerror", error => report.errors.push(error.message));
  await page.route("**/api/v1/**", async route => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (request.method() !== "GET") { report.writes.push(path); return route.abort(); }
    if (path === "/api/v1/console/state-events") return route.fulfill({ status: 404, body: "" });
    let data = [];
    if (path.endsWith("/auth/me")) data = { userId: "fixture-user", displayName: "Layout fixture", platformRole: "admin", workspaceMemberships: [{ workspaceId: "fixture-workspace", workspaceName: "Layout fixture", role: "workspace_admin" }], organizations: [], organizationMemberships: [] };
    if (path.endsWith("/account/profile-get")) data = { userId: "fixture-user", displayName: "Layout fixture", timezone: "Asia/Shanghai", language: "zh-CN", theme: "light", revision: 1, userRevision: 1, updatedAt: stamp };
    if (path.endsWith("/account/onboarding-get")) data = { version: 1, revision: 1, setupCompleted: true, tourCompleted: true };
    if (path.endsWith("/account/onboarding-hidden-connectors")) data = { ids: [] };
    if (path.endsWith("/chat/projects")) data = [];
    const fixture = dashboardFixture(new URL(request.url()), scenario);
    if (scenario === "error" && path.endsWith("/work/merge-requests")) return route.fulfill({ status: 503, json: { code: "unavailable", info: "verification failure" } });
    if (fixture !== undefined) data = fixture;
    return route.fulfill({ json: { code: "ok", data } });
  });
  for (const width of [1024, 1440, 1920]) {
    await page.setViewportSize({ width, height: 1000 });
    for (const state of ["normal", "empty", "error"]) {
      scenario = state;
      await page.goto(`${base}/w/fixture-workspace/settings?section=team-overview`);
      await page.getByRole("heading", { name: "Workspace 工作成效", exact: true }).waitFor();
      if (state !== "empty") await page.getByText("Verification engineer", { exact: true }).waitFor();
      else await page.getByText("完整成本记录 0 / 0", { exact: true }).waitFor();
      if (state === "error") await page.getByText("数据暂不可用", { exact: true }).waitFor();
      assert.equal(await page.getByText("交互原型 · 全部为示例数据", { exact: true }).count(), 0);
      assert.equal(await page.getByRole("heading", { level: 1 }).count(), 1);
      await page.evaluate(() => document.fonts.ready);
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth > innerWidth);
      assert.equal(overflow, false);
      const style = await page.locator("h1").evaluate(el => ({ size: getComputedStyle(el).fontSize, color: getComputedStyle(el).color }));
      report.layouts.push({ width, state, horizontalOverflow: overflow, style });
      await page.screenshot({ path: resolve(out, `${width}-${state}.png`) });
    }
    scenario = "normal";
    await page.goto(`${base}/w/fixture-workspace/settings?section=team-overview`);
    await page.getByText("Verification engineer", { exact: true }).waitFor();
    await page.getByRole("combobox", { name: "项目范围", exact: true }).click();
    await page.getByRole("option", { name: "Verification project", exact: true }).click();
    await page.getByRole("combobox", { name: "统计周期", exact: true }).click();
    await page.getByRole("option", { name: "最近 30 天", exact: true }).click();
    assert.ok(page.url().includes("section=team-overview") && page.url().includes("projectId=verification-project") && page.url().includes("days=30"));
    for (const [label, file] of [["工作创建批次与当前执行结果", "trends"], ["数字员工已记录贡献", "employees"], ["MR 交付与采纳", "mr"], ["质量、效率与待补事实", "missing"]]) {
      await page.getByRole("heading", { name: label, exact: true }).evaluate(el => el.scrollIntoView({ block: "start" }));
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
      if (width === 1440) await page.screenshot({ path: resolve(out, `1440-${file}.png`) });
    }
    const workButton = page.getByLabel("工作成效指标", { exact: true }).getByRole("button", { name: "12", exact: true });
    await workButton.click();
    await page.getByRole("dialog").getByRole("link", { name: "Verification source work", exact: true }).waitFor();
    await page.screenshot({ path: resolve(out, `${width}-drawer.png`) });
    await page.keyboard.press("Escape");
    await page.getByRole("dialog").waitFor({ state: "hidden" });
    await page.waitForFunction(el => el === document.activeElement, await workButton.elementHandle(), { timeout: 2000 });
    assert.equal(await workButton.evaluate(el => el === document.activeElement), true);
    await page.getByRole("tab", { name: "数据口径与接入状态", exact: true }).click();
    await page.getByText("缺少统一首次验收、拒绝与返工事件。", { exact: true }).waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    await page.screenshot({ path: resolve(out, `${width}-definitions.png`) });
  }
  assert.deepEqual(report.errors, []);
  assert.deepEqual(report.writes, []);
} finally {
  await writeFile(resolve(out, "report.json"), JSON.stringify(report, null, 2));
  await browser.close();
}

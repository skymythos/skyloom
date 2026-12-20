import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { join, resolve } from "node:path";

const args = JSON.parse(readFileSync(0, "utf8"));
const { chromium } = createRequire(resolve(args.tools, "package.json"))("playwright-core");
const cookie = readFileSync(args.cookieFile, "utf8").split("\n").find((line) =>
  line.split("\t")[5] === "fusion_session",
);
assert.ok(cookie, "缺少 Console 会话 cookie");
const browser = await chromium.launch({ executablePath: args.chrome, headless: true });

async function capture(page, errors, section, name) {
  const viewports = [];
  for (const width of [1024, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await section.scrollIntoViewIfNeeded();
    const dimensions = await section.evaluate((element) => ({
      width: element.clientWidth,
      scrollWidth: element.scrollWidth,
      fontSize: getComputedStyle(element.querySelector("h2, h3, h4") ?? element).fontSize,
    }));
    assert.ok(dimensions.scrollWidth <= dimensions.width + 1, JSON.stringify(dimensions));
    await section.screenshot({ path: join(args.output, `${name}-${width}.png`) });
    viewports.push({ width, ...dimensions });
  }
  assert.deepEqual(errors, []);
  await writeFile(join(args.output, `${name}-desktop.json`), JSON.stringify(viewports, null, 2));
}

function expectMutation(page, path) {
  return page.waitForResponse((response) =>
    new URL(response.url()).pathname === `/api/v1/${path}` && response.request().method() === "POST",
  );
}

function section(page, name) {
  return page.getByRole("heading", { name }).locator("xpath=ancestor::section[1]");
}

function entry(page, id) {
  return page.locator(`[data-memory-id=${JSON.stringify(id)}]`);
}

async function enable(page) {
  const toggle = page.getByRole("switch", { name: /启用流程记忆|Enable flow memory/ });
  await toggle.waitFor();
  if (await toggle.getAttribute("aria-checked") === "false") {
    const pending = expectMutation(page, "cowork/flow-memory-settings");
    await toggle.click();
    assert.equal((await pending).status(), 200);
  }
  await page.getByRole("switch", { name: /启用流程记忆|Enable flow memory/, checked: true }).waitFor();
}

async function approve(page, errors) {
  const candidate = args.candidate;
  const row = page.getByRole("listitem").filter({ hasText: candidate.content });
  await row.getByText(/待审阅|Needs review/).waitFor();
  await capture(page, errors, section(page, /^(流程记忆|Flow memory)$/), "review");
  const pending = expectMutation(page, "cowork/flow-memory-review");
  await row.getByRole("button", { name: /^(通过|Approve)$/ }).press("Enter");
  const response = await pending;
  assert.equal(response.status(), 200);
  const { data: approved } = await response.json();
  assert.equal(approved.id, candidate.id);
  assert.equal(approved.sourceRunId, candidate.sourceRunId);
  assert.equal(approved.status, "approved");
  assert.ok(approved.revision > candidate.revision);
  await row.getByText(/已通过|Approved/).waitFor();
  await writeFile(join(args.output, "approved.json"), JSON.stringify(approved, null, 2));
}

async function confirmProject(page, errors) {
  const { question, stage } = args;
  const card = page.getByRole("heading", { level: 2 }).and(page.locator(`[id=${JSON.stringify(`question-${question.id}`)}]`))
    .locator("xpath=ancestor::section[1]");
  await card.getByText(question.message, { exact: true }).waitFor();
  await capture(page, errors, card, `${stage}-confirmation`);
  await card.getByRole("radio", { name: "confirm", exact: true }).click();
  const pending = expectMutation(page, "chat/question-respond");
  await card.getByRole("button", { name: /^(提交回答|Submit answer)$/ }).click();
  const response = await pending;
  assert.equal(response.status(), 200);
  assert.equal(response.request().postDataJSON().questionId, question.id);
}

async function reviewEmployee(page, errors) {
  const row = entry(page, args.candidate.id);
  await row.getByText(args.candidate.content, { exact: true }).waitFor();
  await row.getByRole("button", { name: /^(修改|Edit)( |$)/ }).click();
  const dialog = page.getByRole("dialog", { name: /^(修改记忆|Edit memory)$/ });
  const content = dialog.getByRole("textbox", { name: /^(记忆内容|Memory content)$/ });
  assert.equal(await content.inputValue(), args.candidate.content);
  await content.fill(args.content);
  await capture(page, errors, dialog, "employee-review");
  const pending = expectMutation(page, "employees/correct-experience");
  await dialog.getByRole("button", { name: /^(保存记忆|Save memory)$/i }).press("Enter");
  const response = await pending;
  assert.equal(response.status(), 200);
  const { data } = await response.json();
  await row.getByText(args.marker, { exact: false }).waitFor();
  await capture(page, errors, row, "employee-active");
  await writeFile(join(args.output, "reviewed.json"), JSON.stringify(data, null, 2));
}

try {
  const page = await browser.newPage({ locale: "zh-CN", viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(25000);
  await page.context().addCookies([{
    name: "fusion_session", value: cookie.split("\t")[6], url: new URL(args.url).origin, httpOnly: true,
  }]);
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.goto(args.url, { waitUntil: "domcontentloaded" });
  if (args.action === "enable") {
    await enable(page);
  } else if (args.action === "approve") {
    await approve(page, errors);
  } else if (args.action === "adoption") {
    await page.getByRole("tab", { name: /运行信息|Run details/ }).click();
    await page.getByText(args.reviewed.content, { exact: true }).waitFor();
    await capture(page, errors, section(page, /^(本次运行记忆|Memory for this run)$/), "run");
  } else if (args.action === "project-confirm") {
    await confirmProject(page, errors);
  } else if (args.action === "project-visible") {
    const row = page.getByRole("article").filter({
      has: page.getByRole("heading", { name: args.record.title, exact: true }),
    });
    await row.getByText(args.record.content, { exact: true }).waitFor();
    await capture(page, errors, row, "project-memory");
  } else {
    assert.equal(args.action, "employee-review");
    await reviewEmployee(page, errors);
  }
  assert.deepEqual(errors, []);
} finally {
  await browser.close();
}

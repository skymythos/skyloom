// 生产 Console + 控制面 + PostgreSQL + Gateway；不拦截产品请求，不提交第三方 OAuth。
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { pathToFileURL } from "node:url";

const { chromium } = await import(pathToFileURL(process.env.FUSION_PLAYWRIGHT_MODULE).href);
const config = JSON.parse(await readFile(process.argv[2], "utf8"));
const output = process.env.FUSION_CONNECTOR_ICONS_EVIDENCE_DIR;
assert(output, "FUSION_CONNECTOR_ICONS_EVIDENCE_DIR is required");
await mkdir(output, { recursive: true });
const baseline = process.env.FUSION_CONNECTOR_ICONS_BASELINE === "1";
const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME, headless: true });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, recordVideo: { dir: `${output}/videos`, size: { width: 1440, height: 900 } } });
context.setDefaultTimeout(30_000);
await context.addInitScript(() => localStorage.setItem("fusion-language", "zh-CN"));
const page = await context.newPage();
const errors = [], serverErrors = [], checks = [];
page.on("pageerror", error => errors.push(error.message));
page.on("response", async response => {
  if (response.status() < 500 || !response.url().startsWith(config.baseURL)) return;
  const body = await response.json().catch(() => ({}));
  const request = response.request().postDataJSON();
  serverErrors.push({ path: new URL(response.url()).pathname, status: response.status(), assetId: request?.assetId, code: body.code, info: body.info });
});
const root = new URL("../../../components/console/web/src/assets/connectors/", import.meta.url);
const files = { Context7: "context7.png", GitHub: "github.svg", Linear: "linear.svg", Jira: "jira.svg", Lark: "lark.png", Slack: "slack.svg" };
const catalogURL = `${config.baseURL}/w/${config.workspaceId}/connectors?type=mcp`;

async function iconCheck(container, file) {
  const image = container.locator("img").first();
  await image.waitFor({ state: "visible" });
  const source = await readFile(new URL(file, root));
  const expected = { svg: file.endsWith(".svg"), text: source.toString("utf8"), sha256: createHash("sha256").update(source).digest("hex") };
  const metadata = await image.evaluate(async (img, expected) => {
    await img.decode();
    const bytes = await (await fetch(img.currentSrc)).arrayBuffer();
    const digest = await crypto.subtle.digest("SHA-256", bytes);
    const sha256 = Array.from(new Uint8Array(digest), x => x.toString(16).padStart(2, "0")).join("");
    // Vite 压缩内联 SVG 的空白与引号；比较完整元素/属性树，PNG 仍逐字节比较。
    function shape(node) {
      if (node.nodeType === Node.TEXT_NODE) return node.textContent.trim().replace(/\s+/g, " ") || null;
      if (node.nodeType !== Node.ELEMENT_NODE) return null;
      return { name: node.localName, attributes: Array.from(node.attributes, attribute => [attribute.name, attribute.value.trim().replace(/\s+/g, " ")]).sort(), children: Array.from(node.childNodes, shape).filter(Boolean) };
    }
    const actualSVG = expected.svg && new DOMParser().parseFromString(new TextDecoder().decode(bytes), "image/svg+xml").documentElement;
    const expectedSVG = expected.svg && new DOMParser().parseFromString(expected.text, "image/svg+xml").documentElement;
    const matchesSource = expected.svg ? actualSVG.localName === "svg" && expectedSVG.localName === "svg" && JSON.stringify(shape(actualSVG)) === JSON.stringify(shape(expectedSVG)) : sha256 === expected.sha256;
    const style = getComputedStyle(img);
    return { loaded: img.naturalWidth > 0, sha256, sourceSha256: expected.sha256, matchesSource, width: parseFloat(style.width), height: parseFloat(style.height), alt: img.alt };
  }, expected);
  assert(metadata.loaded && metadata.width > 0 && metadata.width <= 40 && metadata.alt === "", JSON.stringify(metadata));
  assert(metadata.matchesSource, `${file}: ${JSON.stringify(metadata)}`);
  return metadata;
}

async function geometry(target = page.locator("main").first()) {
  return target.evaluate(element => {
    const rect = element.getBoundingClientRect();
    return { left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom, width: innerWidth, height: innerHeight, horizontalOverflow: document.documentElement.scrollWidth > innerWidth, fontSize: getComputedStyle(element).fontSize };
  });
}

async function openMCP(name) {
  const row = page.getByRole("region", { name: "MCP", exact: true }).locator("li").filter({ has: page.getByRole("heading", { level: 3, name, exact: true }) });
  await row.getByRole("button", { name: /^(管理|配置) / }).click();
  const dialog = page.getByRole("dialog", { name, exact: true });
  await dialog.waitFor();
  return { row, dialog };
}

try {
  await page.goto(catalogURL);
  await page.waitForURL("**/login?**");
  await page.getByLabel("邮箱", { exact: true }).fill(config.email);
  await page.getByLabel("密码", { exact: true }).fill(config.password);
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await page.getByRole("heading", { level: 1, name: "连接与授权", exact: true }).waitFor();
  checks.push("无 Cookie 正式路由进入登录，登录后返回 Connector 目录");
  for (const theme of baseline ? ["light"] : ["light", "dark"]) {
    await page.evaluate(value => localStorage.setItem("fusion-theme", value), theme);
    await page.reload();
    for (const width of [1024, 1440, 1920]) {
      await page.setViewportSize({ width, height: 900 });
      const icons = {};
      for (const [name, file] of Object.entries(files).slice(0, 4)) {
        const row = page.getByRole("region", { name: "MCP", exact: true }).locator("li").filter({ has: page.getByRole("heading", { level: 3, name, exact: true }) });
        await row.getByRole("heading").waitFor();
        await row.scrollIntoViewIfNeeded();
        if (baseline) assert.equal(await row.locator("img").count(), 0, `${name} baseline should reproduce the generic icon`);
        else icons[name] = await iconCheck(row, name === "GitHub" && theme === "dark" ? "github-dark.svg" : file);
      }
      const layout = await geometry();
      assert(!layout.horizontalOverflow, JSON.stringify(layout));
      if (!baseline) {
        const github = page.getByRole("region", { name: "MCP", exact: true }).locator("li").filter({ has: page.getByRole("heading", { level: 3, name: "GitHub", exact: true }) });
        await github.getByText("未授权", { exact: true }).waitFor();
        assert.equal(await page.getByRole("alert").count(), 0, "missing OAuth parameters must not report a loading failure");
      }
      await page.screenshot({ path: `${output}/catalog-${theme}-${width}.png`, fullPage: true });
      checks.push({ theme, width, icons, layout, baselineGenericIcons: baseline });
    }
  }
  if (baseline) {
    await page.goto(`${config.baseURL}/w/${config.workspaceId}/settings?section=connectors`);
    const row = page.getByRole("listitem").filter({ has: page.getByRole("heading", { level: 3, name: "Lark", exact: true }) });
    await row.waitFor();
    assert.equal(await row.locator("img").count(), 0);
    await page.screenshot({ path: `${output}/enterprise-catalog.png`, fullPage: true });
    checks.push("修改前企业配置目录复现 Lark 通用图标");
  }
  if (!baseline) {
    await page.setViewportSize({ width: 1440, height: 900 });
    for (const name of ["Context7", "GitHub", "Linear", "Jira"]) {
      const { row, dialog } = await openMCP(name);
      await iconCheck(dialog, name === "GitHub" ? "github-dark.svg" : files[name]);
      await dialog.getByRole("combobox", { name: "版本", exact: true }).waitFor();
      await dialog.getByRole("combobox", { name: "环境", exact: true }).waitFor();
      if (name === "GitHub") {
        const clientID = dialog.getByLabel("OAuth Client ID", { exact: true });
        await clientID.waitFor();
        await clientID.fill("local-ui-draft"); await clientID.fill("");
        assert.equal(await dialog.getByLabel("OAuth Client Secret", { exact: true }).getAttribute("type"), "password");
        assert.equal(await dialog.getByRole("alert").count(), 0);
      }
      if (name === "Context7") assert.equal(await dialog.locator('input[type="password"]').count(), 0);
      else await dialog.getByRole("button", { name: "授权", exact: true }).waitFor();
      await page.screenshot({ path: `${output}/configure-${name.toLowerCase()}.png`, fullPage: true });
      await page.keyboard.press("Escape");
      await dialog.waitFor({ state: "hidden" });
      assert(await row.getByRole("button").evaluate(element => element === document.activeElement), `${name} close focus`);
      checks.push(`${name} 真实配置入口、版本/环境、凭据或授权控件及 Escape 回焦`);
    }
    await page.setViewportSize({ width: 1024, height: 400 });
    const { dialog } = await openMCP("GitHub");
    const short = await geometry(dialog);
    assert(!short.horizontalOverflow && short.top >= 0 && short.bottom <= short.height, JSON.stringify(short));
    await page.screenshot({ path: `${output}/configure-short-1024.png`, fullPage: true });
    checks.push({ shortWindow: short });
    await page.keyboard.press("Escape");
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`${config.baseURL}/w/${config.workspaceId}/connectors`);
    await page.getByRole("region", { name: "MCP", exact: true }).waitFor();
    assert.equal(await page.getByRole("heading", { level: 3, name: "Lark", exact: true }).count(), 0);
    checks.push("未配置 Lark 内容授权的空环境保持个人目录隐藏规则");
    await page.goto(`${config.baseURL}/w/${config.workspaceId}/settings?section=connectors`);
    const lark = page.getByRole("listitem").filter({ has: page.getByRole("heading", { level: 3, name: "Lark", exact: true }) });
    await lark.waitFor(); await iconCheck(lark, files.Lark);
    await iconCheck(page.getByRole("listitem").filter({ has: page.getByRole("heading", { level: 3, name: "Slack", exact: true }) }), files.Slack);
    await page.screenshot({ path: `${output}/enterprise-catalog.png`, fullPage: true });
    await lark.getByRole("button", { name: "配置 Lark", exact: true }).click();
    await page.getByLabel("Lark App ID", { exact: true }).waitFor();
    assert.equal(await page.getByLabel("Lark App Secret", { exact: true }).getAttribute("type"), "password");
    await page.screenshot({ path: `${output}/configure-lark.png`, fullPage: true });
    checks.push("管理员 Lark/Slack 品牌卡片与 Lark 应用配置表单可达，未提交外部授权");
  }
  assert.deepEqual(errors, []);
  assert.deepEqual(serverErrors, []);
  await writeFile(`${output}/results.json`, JSON.stringify({ browser: await browser.version(), baseline, productionBuild: true, realPostgreSQL: true, networkInterception: false, externalOAuthSubmitted: false, checks, errors, serverErrors }, null, 2));
  console.log(`VERIFIED Connector Chrome: ${checks.length} checks; ${output}`);
} catch (error) {
  await page.screenshot({ path: `${output}/failure.png`, fullPage: true }).catch(() => {});
  await writeFile(`${output}/failure.json`, JSON.stringify({ message: error.message, url: page.url(), errors, serverErrors }, null, 2));
  throw error;
} finally {
  await context.close(); await browser.close();
}

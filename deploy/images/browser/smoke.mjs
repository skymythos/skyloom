// 真实 loopback 页面验证：离线执行 JS/点击、中文字体、DOM/CSS、截图和 CLI，失败即非零。
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { createServer } from "node:http";
import { mkdir, readFile, writeFile, mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { once } from "node:events";
import { pathToFileURL } from "node:url";

const { chromium } = await import(process.env.FUSION_PLAYWRIGHT_MODULE);

assert.equal(process.getuid(), 10001, "必须以实际运行用户验证");
assert.match(
  execFileSync("fc-match", ["-f", "%{family}", ":lang=zh-cn"]).toString(),
  /Noto.*CJK/,
);
const output =
  process.env.FUSION_BROWSER_SMOKE_OUTPUT ||
  (await mkdtemp(join(tmpdir(), "fusion-browser-")));
await mkdir(output, { recursive: true });
const server = createServer((request, response) => {
  if (request.url === "/download-probe") {
    response.writeHead(200, {"Content-Type":"application/octet-stream", "Content-Disposition":"attachment; filename=browser-download-probe.txt"}).end("shared browser download");
    return;
  }
  if (request.url === "/missing") {
    response.writeHead(503).end("unavailable");
    return;
  }
  response.setHeader("Content-Type", "text/html; charset=utf-8");
  response.end(`<!doctype html><meta charset="utf-8"><title>Fusion 浏览器验收</title>
    <style>body{margin:32px;font-family:"Noto Sans CJK SC",sans-serif}h1{color:rgb(12,34,56)}</style>
    <h1>Fusion 前端预览</h1><button onclick="this.textContent='已点击'">检查交互</button>
    <script>document.documentElement.dataset.ready='true';console.error('fixture-console-error');
    setTimeout(()=>{throw new Error('fixture-page-error')},0);</script>`);
});
server.listen(0, "127.0.0.1");
await once(server, "listening");
const url = `http://127.0.0.1:${server.address().port}`;
let browser;
// 总预算覆盖页面故障/卡死，超时以非零终止；正常与断言失败都关闭浏览器和服务。
const deadline = setTimeout(() => {
  console.error("browser smoke exceeded 60s");
  process.exit(1);
}, 60_000);
try {
  browser = await chromium.launch({
    channel: "chromium",
    headless: true,
    timeout: 15_000,
  });
  const page = await browser.newPage();
  page.setDefaultTimeout(5_000);
  const privateFile = join(output, "runtime-private.txt");
  // 浏览器与任务共享 Sandbox 文件系统，临时文件和下载路径应可正常访问。
  await writeFile(privateFile, "shared browser fixture");
  await page.goto(pathToFileURL(privateFile).href);
  assert.equal(await page.locator("body").innerText(), "shared browser fixture");
  const outsideDownload = join(output, "downloads");
  await mkdir(outsideDownload);
  const cdp = await browser.newBrowserCDPSession();
  const pageCDP = await page.context().newCDPSession(page);
  const { targetInfo } = await pageCDP.send("Target.getTargetInfo");
  await cdp.send("Browser.setDownloadBehavior", {browserContextId:targetInfo.browserContextId, behavior:"allow", downloadPath:outsideDownload, eventsEnabled:true});
  const downloaded = new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("browser download timed out")), 5000);
    cdp.on("Browser.downloadProgress", event => {
      if (event.state === "completed") { clearTimeout(timer); resolve(); }
      if (event.state === "canceled") { clearTimeout(timer); reject(new Error("browser download failed")); }
    });
  });
  await page.goto(`${url}/download-probe`).catch(error => { assert.match(error.message, /ERR_ABORTED|Download is starting/); });
  await downloaded;
  assert.equal(await readFile(join(outsideDownload,"browser-download-probe.txt"), "utf8"), "shared browser download");
  await cdp.detach();
  await pageCDP.detach();
  const consoleErrors = [];
  const pageErrors = [];
  page.on("console", (message) => {
    if (message.type() === "error") consoleErrors.push(message.text());
  });
  page.on("pageerror", (error) => pageErrors.push(error.message));
  for (const width of [1024, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    assert.equal((await page.goto(url)).status(), 200);
    await page.waitForFunction(
      () => document.documentElement.dataset.ready === "true",
    );
    assert.equal(await page.title(), "Fusion 浏览器验收");
    await page.getByRole("button", { name: "检查交互" }).click();
    assert.equal(await page.getByRole("button").innerText(), "已点击");
    assert.equal(
      await page.locator("h1").evaluate((el) => getComputedStyle(el).color),
      "rgb(12, 34, 56)",
    );
    await page.screenshot({ path: join(output, `preview-${width}.png`) });
    const png = await readFile(join(output, `preview-${width}.png`));
    assert.equal(png.subarray(0, 8).toString("hex"), "89504e470d0a1a0a");
    assert.equal(png.readUInt32BE(16), width);
    assert.equal(png.readUInt32BE(20), 900);
  }
  assert.ok(consoleErrors.includes("fixture-console-error"));
  assert.ok(pageErrors.includes("fixture-page-error"));
  assert.equal((await page.goto(`${url}/missing`)).status(), 503);
  await assert.rejects(page.goto("http://127.0.0.1:1", { timeout: 2_000 }));
  await browser.close();
  browser = undefined;

  // Agent 使用隔离 HOME 时，CLI 仍必须找到镜像内的固定浏览器，不能偷偷联网下载。
  const isolatedHome = join(output, "agent-home");
  await mkdir(isolatedHome);
  const cli = spawn(
    "playwright",
    [
      "screenshot",
      "--channel",
      "chromium",
      "--viewport-size",
      "1440,900",
      "--timeout",
      "10000",
      "--wait-for-selector",
      "h1",
      url,
      join(output, "cli.png"),
    ],
    {
      env: { ...process.env, HOME: isolatedHome },
      stdio: "inherit",
    },
  );
  const [exitCode] = await once(cli, "exit");
  assert.equal(exitCode, 0, "Playwright CLI 截图失败");
  assert.ok((await readFile(join(output, "cli.png"))).length > 1000);
  console.log(
    JSON.stringify({
      result: "passed",
      playwright: execFileSync("playwright", ["--version"]).toString().trim(),
      viewports: [1024, 1440, 1920],
      output,
    }),
  );
} finally {
  if (browser) await browser.close();
  server.closeAllConnections();
  await new Promise((resolve) => server.close(resolve));
  clearTimeout(deadline);
  if (!process.env.FUSION_BROWSER_SMOKE_OUTPUT)
    await rm(output, { recursive: true, force: true });
}

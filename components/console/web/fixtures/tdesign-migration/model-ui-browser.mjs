// 使用真实供应商输出的JSON，经过正式目录校验/渲染器，验证三档production浏览器呈现。
// 在web目录：MODEL_UI_FILE=<明确路径> PLAYWRIGHT_MODULE=<已安装playwright-core路径> node fixtures/tdesign-migration/model-ui-browser.mjs
import assert from "node:assert/strict";
import { build } from "vite";
import { readFile, readdir, writeFile, mkdir, stat } from "node:fs/promises";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { resolve, join, extname } from "node:path";
import { createHash } from "node:crypto";
const artifactPath = process.env.MODEL_UI_FILE;
assert.ok(artifactPath, "MODEL_UI_FILE must identify an actual provider output");
const raw = await readFile(artifactPath, "utf8");
const candidate = JSON.parse(raw);
const out = resolve("../../../output/verification/tdesign-real-model/browser");
const site = join(out, "dist");
const entry = "fixtures/tdesign-migration/model-ui-probe.html";
await mkdir(out, { recursive: true });
await build({ define: { __MODEL_UI__: JSON.stringify(candidate) }, build: { outDir: site, emptyOutDir: true, rolldownOptions: { input: entry } } });
// 独立入口的副作用CSS可能未分层；只注入正式production主入口样式。
const assets = resolve("dist/assets");
const styles = await Promise.all((await readdir(assets)).filter(n => n.startsWith("index-") && n.endsWith(".css")).map(async n => ({ n, size: (await stat(join(assets, n))).size })));
styles.sort((a, b) => b.size - a.size);
assert.ok(styles[0], "build the production Console first");
const css = await readFile(join(assets, styles[0].n), "utf8");
const htmlPath = join(site, entry);
await writeFile(htmlPath, (await readFile(htmlPath, "utf8")).replace(/<link\b[^>]*\.css[^>]*>/g, ""));
const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml" };
const server = createServer(async (req, res) => {
  try { const path = join(site, new URL(req.url, "http://localhost").pathname); const body = await readFile(path); res.writeHead(200, { "content-type": types[extname(path)] || "application/octet-stream" }).end(body); }
  catch { res.writeHead(404).end(); }
});
await new Promise(done => server.listen(0, "127.0.0.1", done));
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright-core");
const browser = await chromium.launch({ executablePath: process.env.FUSION_CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", headless: true });
const results = [];
try {
  for (const width of [1024, 1440, 1920]) {
    const page = await browser.newPage({ viewport: { width, height: 900 } });
    const errors = []; page.on("pageerror", error => errors.push(error.message));
    await page.goto(`http://127.0.0.1:${server.address().port}/${entry}`);
    await page.addStyleTag({ content: css });
    await page.getByTestId("generative-ui-artifact").waitFor();
    assert.equal(await page.getByTestId("generative-ui-artifact").count(), 1);
    assert.equal(await page.getByTestId("generative-ui-fallback").count(), 0);
    assert.ok((await page.locator("main").innerText()).includes("79"));
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    assert.deepEqual(errors, []);
    await page.screenshot({ path: join(out, `${width}.png`), fullPage: true });
    results.push({ width, artifactSha256: createHash("sha256").update(raw).digest("hex"), errors, rendered: true });
    await page.close();
  }
  await writeFile(join(out, "report.json"), JSON.stringify(results, null, 2));
} finally { await browser.close(); server.close(); }

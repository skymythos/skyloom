import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../../../..");
const state = resolve(process.env.FUSION_MAAS_REVIEW_STATE || resolve(root, ".fusion/local-verify/maas-integrated-pages"));
const output = resolve(root, "output/maas-integrated-pages");
const config = JSON.parse(await readFile(resolve(state, "integration.json"), "utf8"));
const report = JSON.parse(await readFile(resolve(output, "browser-report.json"), "utf8"));
assert.equal(report.status, "passed", "只有通过的本次验收可以导出为完整交互证据");
const escape = value => String(value).replace(/[&<>"']/g, character => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[character]);
const urls = Object.fromEntries(["fusion", "maas", "gateway"].map(name => [name, `http://127.0.0.1:${config[name + "_port"]}`]));
const checks = report.checks.map(value => `<li>${escape(value)}</li>`).join("\n");
const boundaries = report.boundaries.map(value => `<li>${escape(value)}</li>`).join("\n");
const pictures = report.screenshots.filter(value => value.width === 1440).map(value => {
  assert(/^[a-z0-9-]+$/.test(value.name));
  const file = `screenshots/${value.name}-1440.png`;
  return `<figure><a href="${file}"><img src="${file}" alt="${escape(value.name)}" loading="lazy" width="960"></a><figcaption>${escape(value.name)} · 1440 px</figcaption></figure>`;
}).join("\n");
const html = `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>内置 MaaS 原生集成验收</title><body>
<h1>内置 MaaS 原生集成验收</h1>
<p>以下入口打开两边正式应用。截图来自本次通过的真实浏览器流程，不包含自绘控制台。</p>
<ul><li><a href="${urls.fusion}">Skymythos</a></li><li><a href="${urls.maas}">MaaS 原生控制台</a></li><li><a href="browser-report.json">本次浏览器报告</a></li></ul>
<h2>已验证</h2><ul>${checks}</ul><h2>验收边界</h2><ul>${boundaries}</ul><h2>原生页面截图</h2>${pictures}</body></html>`;
const text = `# 内置 MaaS 原生集成验收\n\nSkymythos：${urls.fusion}\n\nMaaS：${urls.maas}\n\nGateway：${urls.gateway}\n\n本次报告时间：${report.finishedAt}\n\n${report.checks.map(value => "- " + value).join("\n")}\n\n未验证项与依赖边界：\n\n${report.boundaries.map(value => "- " + value).join("\n")}\n\n截图共 ${report.screenshots.length} 张，包含 1024、1440、1920 三档。完整请求结果与样式证据见 browser-report.json。私有凭据和会话均未包含在导出目录。\n`;
const links = JSON.stringify(urls, null, 2);
const publication = [html, text, links, JSON.stringify(report)].join("\n");
const secrets = [config.client_secret, config.integration_token];
for (const file of ["browser-admin.json", "browser-member.json"]) {
  const value = JSON.parse(await readFile(resolve(state, file), "utf8"));
  secrets.push(value.password);
}
for (const secret of secrets.filter(Boolean)) assert(!publication.includes(secret), "公开产物含私有凭据");
await writeFile(resolve(output, "index.html"), html);
await writeFile(resolve(output, "README.md"), text);
await writeFile(resolve(output, "links.json"), links);
console.log(JSON.stringify({ status: "exported", screenshots: report.screenshots.length, output }, null, 2));

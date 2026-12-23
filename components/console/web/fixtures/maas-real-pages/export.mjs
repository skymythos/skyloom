import { readFile, readdir, writeFile, mkdir, cp } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../../../..");
const state = resolve(root, ".fusion/local-verify/maas-real-pages");
const output = resolve(root, "output/maas-real-pages");
const fusion = JSON.parse(await readFile(resolve(state, "fusion/state.json"), "utf8"));
const identity = JSON.parse(await readFile(resolve(state, "fusion/browser-identity.json"), "utf8"));
const maas = JSON.parse(await readFile(resolve(state, "maas-state.json"), "utf8"));
const escape = value => String(value).replaceAll("&", "&amp;").replaceAll('"', "&quot;").replaceAll("<", "&lt;");
const links = [
  ["Skymythos 登录", fusion.url + "/login"],
  ["Skymythos 模型网关", `${fusion.url}/w/${identity.workspace}/settings?section=platform-ai-gateway`],
  ["Skymythos 全局成员", `${fusion.url}/w/${identity.workspace}/settings?section=platform-members`],
  ["Skymythos SkyBot", `${fusion.url}/w/${identity.workspace}/chat`],
  ["MaaS 登录", maas.url + "/login"],
  ["MaaS 供应商", maas.url + "/workspace/providers"],
  ["MaaS 模型供给", maas.url + "/workspace/supply-models"],
  ["MaaS 成员", maas.url + "/workspace/members"],
  ["MaaS API Key", maas.url + "/workspace/api-keys"],
  ["MaaS 模型目录", maas.url + "/workspace/models"],
];
await mkdir(output, { recursive: true });
await cp(resolve(root, "components/console/web/fixtures/maas-real-pages/README.md"), resolve(output, "README.md"));
await cp(resolve(root, "components/console/web/fixtures/maas-real-pages/maas-README.md"), resolve(output, "maas-README.md"));
await cp(resolve(state, "maas-browser-report.json"), resolve(output, "maas-browser-report.json"));
await mkdir(resolve(output, "screenshots"), { recursive: true });
for (const name of await readdir(resolve(state, "screenshots"))) {
  if (/^maas-.*-(1024|1440|1920)\.png$/.test(name)) await cp(resolve(state, "screenshots", name), resolve(output, "screenshots", name));
}
const screenshots = (await readdir(resolve(output, "screenshots"))).filter(name => name.endsWith("-1440.png")).sort();
const html = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Skymythos × ai-gateway 真实页面入口</title></head><body><h1>Skymythos × ai-gateway 真实页面入口</h1><p>以下链接直接打开两个项目的正式应用。表单操作使用真实管理后台与隔离测试库。</p><p>仅本地测试管理员：admin@example.test，密码 LocalDemoAdmin123!。两边目前分别登录。</p><ol>${links.map(([label, url]) => `<li><a href="${escape(url)}" target="_blank" rel="noopener">${escape(label)}</a></li>`).join("")}</ol><h2>当前集成边界</h2><p>原生页面、登录、供应商与模型保存、成员与 Key 管理已在本地运行。Skymythos 的内置 MaaS 选择、跨站 OIDC 和成员自动凭据托管尚未实现，不将它们展示为已打通。Sandbox/存储依赖仅作本地替身，未验证真实模型推理和飞书认证。</p><p>这份文件只是页面入口与证据索引，不替代任何一侧的控制台。</p><h2>真实页面截图</h2><ul>${screenshots.map(name => `<li><a href="screenshots/${escape(name)}">${escape(name)}</a></li>`).join("")}</ul><p>详细复现方式：<a href="README.md">README.md</a></p></body></html>`;
await writeFile(resolve(output, "index.html"), html);
await writeFile(resolve(output, "links.json"), JSON.stringify(links.map(([label, url]) => ({ label, url })), null, 2));
console.log(`真实页面入口：${resolve(output, "index.html")}；${screenshots.length} 张 1440px 截图`);

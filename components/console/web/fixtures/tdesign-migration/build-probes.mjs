// 构建验收探针（P0 组合验证 + 浮层交互矩阵）。在 components/console/web 下执行：
//   pnpm build                    # 先产出被注入的 production CSS
//   node fixtures/tdesign-migration/build-probes.mjs
// 产物：<repo>/.fusion/local-verify/probes/（不进 dist，避免被 pnpm build 清空；该目录已被 .gitignore 忽略）
//
// 为什么探针不自带样式：`tdesign-react` 的部分组件模块（如 es/guide、es/tabs、es/tree）
// 以副作用方式 import 自己的 style/css.js，探针作为独立入口会把它们 emit 成**未分层** CSS；
// 未分层规则优先级高于所有 @layer，会掩盖真实页面的层序问题（曾导致 P0 结论假阳性）。
// 因此探针只渲染组件，样式由验收脚本注入 production CSS。
import { readdir, readFile, rm, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { build } from "vite";

const outDir = resolve("../../../.fusion/local-verify/probes");
const ENTRIES = [
  "fixtures/tdesign-migration/p0-probe.html",
  "fixtures/tdesign-migration/overlay-matrix-probe.html",
  "fixtures/tdesign-migration/control-gallery-probe.html",
];

await build({
  base: "./",
  build: {
    outDir,
    emptyOutDir: true,
    assetsInlineLimit: 0,
    rolldownOptions: { input: Object.fromEntries(ENTRIES.map((entry) => [entry, entry])) },
  },
});

// 删掉探针自带的样式产物：它们来自 tdesign-react 的副作用 CSS import，是未分层的。
const assetsDir = join(outDir, "assets");
const assets = await readdir(assetsDir);
const strayCss = assets.filter((name) => name.endsWith(".css"));
for (const name of strayCss) await rm(join(assetsDir, name));

for (const entry of ENTRIES) {
  const htmlPath = join(outDir, entry);
  const html = await readFile(htmlPath, "utf8");
  await writeFile(htmlPath, html.replace(/<link\b[^>]*\.css[^>]*>/g, ""));
}

console.log(`探针产物：${outDir}（已移除 ${strayCss.length} 个自带样式产物；样式由验收脚本注入 production CSS）`);

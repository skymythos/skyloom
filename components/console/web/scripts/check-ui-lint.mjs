import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { scanFilesWithCache } from "./ast-lint-cache.mjs";

const ALLOWED_CSS_FILES = new Set(["fonts.css", "layers.css", "styles.css"]);
const REQUIRED_LAYER_ORDER_RE =
  /@layer\s+properties\s*,\s*theme\s*,\s*base\s*,\s*tdesign\s*,\s*components\s*,\s*utilities\s*;/;

/**
 * 校验 CSS 架构约束：禁止新增非白名单 .css 文件、layers.css 必须先于 styles.css 导入且声明标准层序、
 * TDesign CSS 仅经 styles.css 以 layer(tdesign) 导入且不使用 dist/reset.css。
 * 保持零第三方依赖，避免全缓存命中时加载 TypeScript / Tailwind 引擎。
 */
export function checkCssArchitecture(targetWebRoot) {
  const issues = [];
  const srcRoot = path.join(targetWebRoot, "src");

  function walkCss(dir) {
    if (!fs.existsSync(dir)) return;
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        if (entry.name === "generated" || entry.name === "assets") continue;
        walkCss(full);
      } else if (entry.name.endsWith(".css")) {
        const rel = path.relative(srcRoot, full).split(path.sep).join("/");
        if (!ALLOWED_CSS_FILES.has(rel)) {
          issues.push({
            file: rel,
            line: 1,
            rule: "no-extra-css-file",
            detail: rel,
            message: `禁止在 src/ 下新增手写 CSS 文件 (${rel})，业务样式必须使用 Tailwind CSS v4 utility`,
          });
        }
      }
    }
  }
  walkCss(srcRoot);

  const layersPath = path.join(srcRoot, "layers.css");
  if (fs.existsSync(layersPath)) {
    const layersCss = fs.readFileSync(layersPath, "utf8");
    if (!REQUIRED_LAYER_ORDER_RE.test(layersCss)) {
      issues.push({
        file: "layers.css",
        line: 1,
        rule: "css-layer-order",
        detail: "@layer order",
        message: "layers.css 必须声明标准层序：@layer properties, theme, base, tdesign, components, utilities;",
      });
    }
  }

  const mainPath = path.join(srcRoot, "main.tsx");
  if (fs.existsSync(mainPath)) {
    const mainSrc = fs.readFileSync(mainPath, "utf8");
    const layersIdx = mainSrc.indexOf('"./layers.css"');
    const stylesIdx = mainSrc.indexOf('"./styles.css"');
    if (layersIdx === -1 || stylesIdx === -1 || layersIdx > stylesIdx) {
      issues.push({
        file: "main.tsx",
        line: 1,
        rule: "css-layer-order",
        detail: "layers.css before styles.css",
        message: "main.tsx 必须在 ./styles.css 之前导入 ./layers.css 以固定 Tailwind/TDesign 级联层序",
      });
    }
  }

  const stylesPath = path.join(srcRoot, "styles.css");
  if (fs.existsSync(stylesPath)) {
    const lines = fs.readFileSync(stylesPath, "utf8").split("\n");
    lines.forEach((line, idx) => {
      if (line.includes("tdesign-react") && line.trimStart().startsWith("@import")) {
        if (line.includes("dist/reset.css")) {
          issues.push({
            file: "styles.css",
            line: idx + 1,
            rule: "tdesign-css-layer",
            detail: "dist/reset.css",
            message: "禁止导入 tdesign-react/dist/reset.css",
          });
        }
        if (!line.includes("layer(tdesign)")) {
          issues.push({
            file: "styles.css",
            line: idx + 1,
            rule: "tdesign-css-layer",
            detail: line.trim(),
            message: "styles.css 中的 TDesign CSS @import 必须显式指定 layer(tdesign)",
          });
        }
      }
      if (/^\s*@layer\s+[^;{]+;/.test(line)) {
        issues.push({
          file: "styles.css",
          line: idx + 1,
          rule: "css-layer-order",
          detail: line.trim(),
          message: "禁止在 styles.css 中声明 @layer 排序语句，请统一维护在 src/layers.css",
        });
      }
    });
  }

  return issues;
}

const webRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const sourceRoot = path.join(webRoot, "src");
const baselinePath = path.join(webRoot, "scripts/ui-lint-baseline.json");
const EXCLUDED_DIRS = new Set(["generated", "assets", "test"]);

/**
 * 递归收集 src/ 下的非测试 .ts/.tsx 文件。
 */
export function sourceFiles(directory) {
  return fs.readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(directory, entry.name);
    if (entry.isDirectory()) {
      return EXCLUDED_DIRS.has(entry.name) ? [] : sourceFiles(full);
    }
    return /\.(ts|tsx)$/.test(entry.name) && !/\.(test|spec)\./.test(entry.name) ? [full] : [];
  });
}

function issueKey(item) {
  return `${item.file}\0${item.rule}\0${item.detail}`;
}

function groupByKey(items) {
  const map = new Map();
  for (const item of items) {
    const key = issueKey(item);
    const list = map.get(key);
    if (list) list.push(item);
    else map.set(key, [item]);
  }
  return map;
}

function baselineCounts(entries) {
  const counts = new Map();
  for (const entry of entries) {
    const key = issueKey(entry);
    const prev = counts.get(key);
    const count = entry.count ?? 1;
    if (prev) prev.expected += count;
    else counts.set(key, { entry, expected: count });
  }
  return counts;
}

/**
 * 按 file + rule + detail 精确对账只减不增基线，返回新增违例与失效基线条目。
 */
export function reconcileBaseline(issues, baselineEntries) {
  const groupedIssues = groupByKey(issues);
  const expectedMap = baselineCounts(baselineEntries);
  const violations = [];
  const staleEntries = [];

  for (const [key, list] of groupedIssues.entries()) {
    const expected = expectedMap.get(key)?.expected ?? 0;
    if (list.length > expected) {
      violations.push(...list.slice(expected));
    }
  }

  for (const [key, { entry, expected }] of expectedMap.entries()) {
    const actual = groupedIssues.get(key)?.length ?? 0;
    if (actual < expected) {
      staleEntries.push({
        file: entry.file,
        line: 1,
        rule: entry.rule,
        detail: entry.detail,
        expected,
        actual,
        message: `基线条目已修复或减少（期望 ${expected}，实际 ${actual}），请从 ui-lint-baseline.json 移除或更新`,
      });
    }
  }

  return { violations, staleEntries };
}

/**
 * 生成确定性排序的只减不增基线清单。
 */
export function buildBaseline(issues) {
  const grouped = groupByKey(issues);
  const entries = [];
  for (const list of grouped.values()) {
    const first = list[0];
    const entry = { file: first.file, rule: first.rule, detail: first.detail };
    if (list.length > 1) entry.count = list.length;
    entries.push(entry);
  }
  return entries.sort((a, b) =>
    a.file.localeCompare(b.file) || a.rule.localeCompare(b.rule) || a.detail.localeCompare(b.detail),
  );
}

function readBaseline(filePath) {
  if (!fs.existsSync(filePath)) return [];
  return JSON.parse(fs.readFileSync(filePath, "utf8"));
}

async function scanProject() {
  const files = sourceFiles(sourceRoot);
  const perFileIssues = await scanFilesWithCache({
    webRoot,
    sourceRoot,
    cacheName: "ui-lint",
    toolFiles: [
      "scripts/ast-lint-cache.mjs",
      "scripts/check-ui-lint.mjs",
      "scripts/ui-lint-rules.mjs",
      "src/styles.css",
      "tsconfig.app.json",
      "package.json",
    ],
    files,
    inspectMisses: async (misses) => {
      // 仅在存在未命中文件时按需加载 TypeScript 编译器与 Tailwind 设计系统，保持全命中毫秒级返回。
      const [{ API }, { inspectSource, loadDesignSystem }] = await Promise.all([
        import("typescript/unstable/sync"),
        import("./ui-lint-rules.mjs"),
      ]);
      const designSystem = await loadDesignSystem(webRoot);
      const api = new API({ cwd: webRoot });
      const tokenCache = new Map();
      let snapshot;
      try {
        const config = path.join(webRoot, "tsconfig.app.json");
        snapshot = api.updateSnapshot({ openProjects: [config] });
        const program = snapshot.getProject(config).program;
        const computed = new Map();
        for (const miss of misses) {
          const source = program.getSourceFile(miss.full);
          if (!source) throw new Error(`源码未纳入 TypeScript 项目：${miss.full}`);
          computed.set(miss.rel, inspectSource(source, miss.rel, designSystem, tokenCache));
        }
        return computed;
      } finally {
        snapshot?.dispose();
        api.close();
      }
    },
  });
  return { files, issues: [...perFileIssues.flat(), ...checkCssArchitecture(webRoot)] };
}

function reportErrors(violations, staleEntries) {
  for (const issue of violations.slice(0, 60)) {
    console.error(`${issue.file}:${issue.line}: [${issue.rule}] ${issue.message} (${issue.detail})`);
  }
  for (const stale of staleEntries.slice(0, 60)) {
    console.error(`${stale.file}:1: [stale-baseline] ${stale.message} (${stale.rule}: ${stale.detail})`);
  }
  console.error(
    `UI lint 检查失败：新增违例 ${violations.length} 项，失效基线 ${staleEntries.length} 项。`,
  );
}

async function run() {
  const writeBaseline = process.argv.includes("--write-baseline");
  const asJson = process.argv.includes("--json");
  const { files, issues } = await scanProject();

  if (writeBaseline) {
    const baseline = buildBaseline(issues);
    fs.writeFileSync(baselinePath, `${JSON.stringify(baseline, null, 2)}\n`);
    console.log(
      `已写入 UI lint 基线：${files.length} 个文件，${baseline.length} 条基线（共 ${issues.length} 项存量违例）。`,
    );
    return;
  }

  const baseline = readBaseline(baselinePath).filter((entry) =>
    fs.existsSync(path.join(sourceRoot, entry.file)),
  );
  const { violations, staleEntries } = reconcileBaseline(issues, baseline);
  if (asJson) {
    console.log(JSON.stringify({ files: files.length, baseline: baseline.length, issues, violations, staleEntries }, null, 2));
  } else if (violations.length || staleEntries.length) {
    reportErrors(violations, staleEntries);
  } else {
    console.log(`UI lint 检查通过：${files.length} 个文件，${baseline.length} 条基线。`);
  }
  if (violations.length || staleEntries.length) process.exitCode = 1;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  await run();
}

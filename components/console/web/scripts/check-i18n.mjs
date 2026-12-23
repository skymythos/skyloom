import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as ts from "typescript/unstable/ast";
import { scanFilesWithCache } from "./ast-lint-cache.mjs";

const webRoot = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "..",
);
const sourceRoot = path.join(webRoot, "src");
const han = /\p{Script=Han}/u;
const uiAttributes = new Set([
  "aria-label",
  "ariaLabel",
  "alt",
  "title",
  "label",
  "placeholder",
  "description",
  "emptyLabel",
  "loadingLabel",
  "helpText",
  "tooltip",
]);
const technicalTerms = new Set(
  "Agent Skill Skills MCP API APIs CLI UI UX ID IDs URL URLs URI HTTP HTTPS JSON YAML XML SQL HTML CSS JS TS JSX TSX Go Rust Python Java Node.js React Git GitHub GitLab OAuth OIDC SSO RBAC JWT SSH TLS SSL SDK SSE WebSocket Webhook LLM LLMs AI RAG LightRAG Token Tokens Trace Span PR MR CPU GPU RAM GiB MiB KiB GB MB KB ms s UTC GMT Sandbox Flow WorkNode DAG IDE ACP AGENTS.md CLAUDE.md SKILL.md README.md Fusion OpenAI Anthropic Google AWS Azure Codex Claude Gemini GPT Kubernetes Docker Linux macOS Windows Mermaid Markdown Regex Web Workers".split(
    " ",
  ),
);
const exemptionsPath = path.join(
  webRoot,
  "scripts/i18n-content-exemptions.json",
);
const exemptions = JSON.parse(fs.readFileSync(exemptionsPath, "utf8"));
const sharedDuplicateBaselinePath = path.join(
  webRoot,
  "scripts/i18n-shared-duplicate-baseline.json",
);
const sharedDuplicateBaseline = JSON.parse(
  fs.readFileSync(sharedDuplicateBaselinePath, "utf8"),
);
const CANONICAL_SHARED_FEEDBACK_KEYS = new Set([
  "feedback.filteredEmpty.clear",
  "feedback.filteredEmpty.title",
  "feedback.filteredEmpty.description",
  "feedback.loading",
  "feedback.actionFailed",
  "feedback.settingsSaved",
]);
const I18N_ENTRY_RE = /"([^"]+)"\s*:\s*\{\s*"zh-CN"\s*:\s*"([^"]+)"\s*,\s*(?:"en"|en)\s*:\s*"([^"]+)"\s*\}/g;
const usedExemptions = new Set();

function sourceFiles(directory) {
  return fs.readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(directory, entry.name);
    if (entry.isDirectory())
      return ["generated", "assets", "test"].includes(entry.name)
        ? []
        : sourceFiles(full);
    return /\.(ts|tsx)$/.test(entry.name) && !/\.(test|spec)\./.test(entry.name)
      ? [full]
      : [];
  });
}

function invariantText(text) {
  if (!/[A-Za-z\p{Script=Han}]/u.test(text)) return true;
  if (
    !han.test(text) &&
    !/\s/.test(text) &&
    /(?:[\/_*]|^[a-z][\w]*[-.][\w.-]+$)/.test(text)
  )
    return true;
  const words = text
    .replace(/[·:/()\[\]{}<>+*=,|–—\d]/g, " ")
    .trim()
    .split(/\s+/);
  return words.every((word) => !word || technicalTerms.has(word));
}

function contentExemption(file, text, usedSet = usedExemptions) {
  const index = exemptions.findIndex(
    (entry) =>
      entry.file === file && entry.text === text && entry.reason?.trim(),
  );
  if (index < 0) return false;
  usedSet.add(index);
  return true;
}

function uiLiteral(node, source) {
  if (ts.isJsxText(node)) return true;
  let current = node.parent;
  while (current && !ts.isSourceFile(current)) {
    const decision = literalContext(current, node, source);
    if (decision !== undefined) return decision;
    current = current.parent;
  }
  return false;
}

function literalContext(current, node, source) {
  if (ts.isPropertyAssignment(current)) return uiAttributes.has(current.name.getText(source).replace(/^['"]|['"]$/g, ""));
  if (ts.isJsxAttribute(current)) return uiAttributes.has(current.name.getText(source));
  if (ts.isConditionalExpression(current) && current.condition.pos <= node.pos && node.end <= current.condition.end) return false;
  if (ts.isBinaryExpression(current) && /^(?:===?|!==?|[<>]=?)$/.test(current.operatorToken.getText(source))) return false;
  if (ts.isJsxExpression(current)) return ts.isJsxAttribute(current.parent) ? uiAttributes.has(current.parent.name.getText(source)) : true;
  if (ts.isCallExpression(current) && !directlyRenderedArrayMap(current)) return false;
  if (ts.isArrayLiteralExpression(current)) return arrayLiteralContext(current, node, source);
  if (ts.isElementAccessExpression(current)) return false;
  if (ts.isPropertyAccessExpression(current) && !directlyRenderedArrayMap(current)) return false;
  return undefined;
}

function arrayLiteralContext(array, node, source) {
  if (ts.isArrayLiteralExpression(array.parent) && array.elements[0]?.pos <= node.pos && node.end <= array.elements[0]?.end) return false;
  return tupleLabel(array, node, source) ? true : undefined;
}

function directlyRenderedArrayMap(node) {
  const call = ts.isCallExpression(node) ? node : node.parent;
  return ts.isCallExpression(call) && ts.isPropertyAccessExpression(call.expression) && call.expression.name.text === "map" && ts.isArrayLiteralExpression(call.expression.expression) && arrayMapRendersLabel(call);
}

function arrayMapRendersLabel(call) {
  const callback = call.arguments[0];
  if (!callback || !(ts.isArrowFunction(callback) || ts.isFunctionExpression(callback))) return false;
  const binding = callback.parameters[0]?.name;
  if (!binding || !ts.isIdentifier(binding)) return false;
  let visible = false;
  function visit(child) {
    if (ts.isJsxExpression(child) && !ts.isJsxAttribute(child.parent) && ts.isIdentifier(child.expression) && child.expression.text === binding.text) visible = true;
    child.forEachChild(visit);
  }
  visit(callback.body);
  return visible;
}

function tupleLabel(array, node, source) {
  if (!ts.isArrayLiteralExpression(array.parent)) return false;
  const index = array.elements.findIndex(element => element.pos <= node.pos && node.end <= element.end);
  if (index !== 1) return false;
  let owner = array.parent.parent;
  while (owner && (ts.isAsExpression(owner) || ts.isSatisfiesExpression(owner))) owner = owner.parent;
  return ts.isVariableDeclaration(owner) && /(?:headers|columns|tabs|fields|labels)$/i.test(owner.name.getText(source));
}

function formatterLocale(node, source) {
  if (!ts.isCallExpression(node) && !ts.isNewExpression(node)) return undefined;
  const name = node.expression.getText(source);
  if (
    !/\.toLocale(?:String|DateString|TimeString)$/.test(name) &&
    !/^Intl\.(?:DateTimeFormat|NumberFormat|RelativeTimeFormat)$/.test(name)
  )
    return undefined;
  const locale = node.arguments?.[0];
  return locale &&
    ts.isStringLiteral(locale) &&
    /^(?:en|zh)(?:-|$)/.test(locale.text)
    ? locale.text
    : undefined;
}

function missingTranslationDependencies(node, source) {
  if (
    !ts.isCallExpression(node) ||
    !/^(?:useMemo|useCallback)$/.test(node.expression.getText(source))
  )
    return [];
  const callback = node.arguments[0];
  const dependencies = node.arguments[1];
  if (!callback || !dependencies || !ts.isArrayLiteralExpression(dependencies))
    return [];
  const captured = new Set();
  function visit(child) {
    const propertyName =
      (ts.isPropertyAssignment(child.parent) ||
        ts.isPropertyAccessExpression(child.parent)) &&
      child.parent.name === child;
    if (
      ts.isIdentifier(child) &&
      !propertyName &&
      ["t", "formatError"].includes(child.text)
    )
      captured.add(child.text);
    child.forEachChild(visit);
  }
  visit(callback);
  const declared = new Set(
    dependencies.elements.map((element) => element.getText(source)),
  );
  return [...captured].filter((name) => !declared.has(name));
}

function rawErrorMessage(node, source) {
  if (!ts.isPropertyAccessExpression(node) || node.name.text !== "message") return false;
  if (!/(?:^|\.)(?:error|reason|failure)$/.test(node.expression.getText(source))) return false;
  if (uiLiteral(node, source)) return true;
  let parent = node.parent;
  while (parent && !ts.isCallExpression(parent) && !ts.isSourceFile(parent)) parent = parent.parent;
  return ts.isCallExpression(parent) && /^set(?:\w*Error|Error)$/.test(parent.expression.getText(source));
}

export function inspectSource(source, file, usedSet = usedExemptions) {
  const issues = [];
  function report(node, text, reason) {
    if (contentExemption(file, text, usedSet)) return;
    const { line } = source.getLineAndCharacterOfPosition(
      node.getStart(source),
    );
    issues.push({ file, line: line + 1, text, reason });
  }
  function visit(node) {
    if (
      ts.isStringLiteralLikeNode(node) ||
      ts.isTemplateLiteralLikeNode(node) ||
      ts.isJsxText(node)
    ) {
      const text = node.text?.trim();
      if (text && han.test(text)) report(node, text, "中文文案未进入消息目录");
      else if (text && uiLiteral(node, source) && !invariantText(text))
        report(node, text, "界面英文文案未进入消息目录");
    }
    const locale = formatterLocale(node, source);
    if (locale) report(node, locale, "日期或数量格式硬编码 locale");
    const missing = missingTranslationDependencies(node, source);
    if (missing.length)
      report(node, missing.join(", "), "翻译闭包缺少语言切换依赖");
    if (rawErrorMessage(node, source)) report(node, node.getText(source), "系统错误应保留结构化对象并按当前语言显示");
    node.forEachChild(visit);
  }
  visit(source);
  return issues;
}

export function checkDuplicateSharedFeedbackKeys(
  rootDir = webRoot,
  baseline = sharedDuplicateBaseline,
) {
  const i18nDir = path.join(rootDir, "src/lib/i18n");
  const feedbackPath = path.join(i18nDir, "feedback.ts");
  if (!fs.existsSync(feedbackPath)) return [];

  const canonicalByPair = new Map();
  const feedbackText = fs.readFileSync(feedbackPath, "utf8");
  for (const match of feedbackText.matchAll(I18N_ENTRY_RE)) {
    const [, key, zh, en] = match;
    if (CANONICAL_SHARED_FEEDBACK_KEYS.has(key)) {
      canonicalByPair.set(`${zh}\0${en}`, key);
    }
  }

  const baselineMap = new Map(
    baseline.map((entry) => [`${entry.file}\0${entry.key}`, entry]),
  );
  const usedBaseline = new Set();
  const issues = [];

  for (const entry of fs.readdirSync(i18nDir, { withFileTypes: true })) {
    if (!entry.isFile() || !entry.name.endsWith(".ts") || entry.name === "feedback.ts") continue;
    const rel = `src/lib/i18n/${entry.name}`;
    const text = fs.readFileSync(path.join(i18nDir, entry.name), "utf8");
    for (const match of text.matchAll(I18N_ENTRY_RE)) {
      const [, key, zh, en] = match;
      const canonical = canonicalByPair.get(`${zh}\0${en}`);
      if (!canonical) continue;
      const id = `${rel}\0${key}`;
      if (baselineMap.has(id)) {
        usedBaseline.add(id);
        continue;
      }
      const line = text.slice(0, match.index).split("\n").length;
      issues.push({
        file: rel,
        line,
        text: key,
        reason: `重复定义通用反馈文案，请直接复用 "${canonical}"`,
      });
    }
  }

  for (const entry of baseline) {
    const id = `${entry.file}\0${entry.key}`;
    if (!usedBaseline.has(id)) {
      issues.push({
        file: entry.file,
        line: 1,
        text: entry.key,
        reason: "i18n-shared-duplicate-baseline.json 条目已清理，请移除失效基线",
      });
    }
  }
  return issues;
}

async function run() {
  const files = sourceFiles(sourceRoot).filter(
    (file) => !/\/lib\/i18n(?:\.ts|\/)/.test(file),
  );
  const perFile = await scanFilesWithCache({
    webRoot,
    sourceRoot,
    cacheName: "i18n",
    toolFiles: [
      "scripts/ast-lint-cache.mjs",
      "scripts/check-i18n.mjs",
      "scripts/i18n-content-exemptions.json",
      "scripts/i18n-shared-duplicate-baseline.json",
      "tsconfig.app.json",
      "package.json",
    ],
    files,
    inspectMisses: async (misses) => {
      // 仅在存在未命中文件时按需加载 TypeScript 编译器，保持全命中毫秒级返回。
      const { API } = await import("typescript/unstable/sync");
      const api = new API({ cwd: webRoot });
      let snapshot;
      try {
        const config = path.join(webRoot, "tsconfig.app.json");
        snapshot = api.updateSnapshot({ openProjects: [config] });
        const program = snapshot.getProject(config).program;
        const computed = new Map();
        for (const miss of misses) {
          const source = program.getSourceFile(miss.full);
          if (!source) throw new Error(`源码未纳入 TypeScript 项目：${miss.full}`);
          const fileUsed = new Set();
          const fileIssues = inspectSource(source, miss.rel, fileUsed);
          computed.set(miss.rel, { issues: fileIssues, usedExemptions: [...fileUsed] });
        }
        return computed;
      } finally {
        snapshot?.dispose();
        api.close();
      }
    },
  });

  const issues = [];
  usedExemptions.clear();
  for (const item of perFile) {
    for (const issue of item.issues) issues.push(issue);
    for (const idx of item.usedExemptions) usedExemptions.add(idx);
  }
  exemptions.forEach((entry, index) => {
    if (!fs.existsSync(path.join(sourceRoot, entry.file))) return;
    if (!usedExemptions.has(index))
      issues.push({
        file: entry.file,
        line: 1,
        text: entry.text,
        reason: "内容例外已失效，请移除",
      });
  });
  for (const dupIssue of checkDuplicateSharedFeedbackKeys()) issues.push(dupIssue);
  if (process.argv.includes("--json"))
    console.log(JSON.stringify({ files: files.length, issues }, null, 2));
  else if (issues.length) {
    for (const issue of issues.slice(0, 60))
      console.error(
        `${issue.file}:${issue.line}: ${issue.reason}：${JSON.stringify(issue.text.slice(0, 100))}`,
      );
    console.error(
      `i18n 检查发现 ${issues.length} 项问题。界面文案请使用 typed key；用户内容或协议常量需填写精确内容例外及原因。`,
    );
  } else
    console.log(
      `i18n 源码检查通过：${files.length} 个文件，${exemptions.length} 项内容例外。`,
    );
  if (issues.length) process.exitCode = 1;
}

if (
  process.argv[1] &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)
)
  await run();

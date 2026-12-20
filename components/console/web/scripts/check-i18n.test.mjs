import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { test } from "node:test";
import assert from "node:assert/strict";
import { API } from "typescript/unstable/sync";
import { inspectSource, checkDuplicateSharedFeedbackKeys } from "./check-i18n.mjs";

function inspect(content) {
  const directory = fs.mkdtempSync(
    path.join(os.tmpdir(), "fusion-i18n-check-"),
  );
  const config = path.join(directory, "tsconfig.json");
  const filename = path.join(directory, "fixture.tsx");
  fs.writeFileSync(
    config,
    JSON.stringify({
      compilerOptions: { jsx: "preserve" },
      files: ["fixture.tsx"],
    }),
  );
  fs.writeFileSync(filename, content);
  const api = new API({ cwd: directory });
  let snapshot;
  try {
    snapshot = api.updateSnapshot({ openProjects: [config] });
    return inspectSource(
      snapshot.getProject(config).program.getSourceFile(filename),
      "fixture.tsx",
    );
  } finally {
    snapshot?.dispose();
    api.close();
    fs.rmSync(directory, { recursive: true, force: true });
  }
}

test("检查中文、英文可见文本以及字面和动态 JSX 无障碍标签", () => {
  const issues = inspect(
    `export const view = <main><input aria-label="Search sessions" placeholder={"搜索"} /><span>{"Ready"}</span><p>Loading sessions</p></main>;`,
  );
  assert.deepEqual(
    issues.map((issue) => issue.text),
    ["Search sessions", "搜索", "Ready", "Loading sessions"],
  );
});

test("忽略协议状态比较和视觉属性，保留通用技术术语", () => {
  const issues = inspect(
    `declare const state: string; export const view = <main data-kind="paused" className={state === "pending" ? "active" : "hidden"}><span>Agent</span>{state === "pending" ? <b>{"Retry"}</b> : null}</main>;`,
  );
  assert.deepEqual(
    issues.map((issue) => issue.text),
    ["Retry"],
  );
});

test("不将翻译键和业务内容识别为界面文案，并捕获硬编码日期 locale", () => {
  const issues = inspect(
    `declare const t: (key: string) => string; const content = "User-authored content"; export const view = <span>{t("common.retry")}</span>; new Intl.DateTimeFormat("zh-CN"); new Intl.NumberFormat(language);`,
  );
  assert.deepEqual(
    issues.map((issue) => issue.text),
    ["zh-CN"],
  );
});

test("检查 memo 和 callback 捕获的翻译函数，避免切换语言后保留旧文案", () => {
  const issues = inspect(
    `useMemo(() => helper(t), [events]); useCallback(() => t("common.retry"), [t]);`,
  );
  assert.deepEqual(
    issues.map((issue) => [issue.text, issue.reason]),
    [["t", "翻译闭包缺少语言切换依赖"]],
  );
});

test("检查静态配置表中的英文 label，保留协议标识和通用技术名", () => {
  const issues = inspect(`const fields = [{ label: "Display name", title: "Model settings", id: "name", description: "Configure your models" }, { label: "MCP" }];`);
  assert.deepEqual(issues.map(issue => issue.text), ["Display name", "Model settings", "Configure your models"]);
});

test("检查 JSX 中的直接数组 map 和静态页签 tuple，保留 tuple 的协议值", () => {
  const issues = inspect(`const tabs = [["running", "Running sessions"], ["paused", "Paused sessions"]] as const; export const view = <div>{["Input", "Output"].map(label => <b>{label}</b>)}{["motion-safe:[animation-duration:14s]"].map(animation => <b className={animation} />)}</div>;`);
  assert.deepEqual(issues.map(issue => issue.text), ["Running sessions", "Paused sessions", "Input", "Output"]);
});

test("阻断直接显示或缓存系统错误 message，允许结构化渲染和技术诊断", () => {
  const issues = inspect(`setError(reason instanceof Error ? reason.message : reason); export const view = <div title={error.message}>{mutation.error.message}{formatError(error)}</div>; console.debug(error.message);`);
  assert.deepEqual(issues.map(issue => issue.text), ["reason.message", "error.message", "mutation.error.message"]);
});

test("阻断新增重复通用反馈文案 key，并对历史基线做只减不增校验", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-i18n-dup-"));
  try {
    const i18nDir = path.join(dir, "src/lib/i18n");
    fs.mkdirSync(i18nDir, { recursive: true });
    fs.writeFileSync(
      path.join(i18nDir, "feedback.ts"),
      `export const feedbackMessages = {\n  "feedback.filteredEmpty.clear": { "zh-CN": "清除筛选", en: "Clear filters" },\n};\n`,
    );
    fs.writeFileSync(
      path.join(i18nDir, "demo.ts"),
      `export const demoMessages = {\n  "demo.legacyClear": { "zh-CN": "清除筛选", en: "Clear filters" },\n  "demo.newClear": { "zh-CN": "清除筛选", en: "Clear filters" },\n};\n`,
    );
    const baseline = [
      { file: "src/lib/i18n/demo.ts", key: "demo.legacyClear", canonical: "feedback.filteredEmpty.clear" },
      { file: "src/lib/i18n/demo.ts", key: "demo.removedKey", canonical: "feedback.filteredEmpty.clear" },
    ];
    const issues = checkDuplicateSharedFeedbackKeys(dir, baseline);
    assert.deepEqual(
      issues.map((i) => [i.text, i.reason]),
      [
        ["demo.newClear", '重复定义通用反馈文案，请直接复用 "feedback.filteredEmpty.clear"'],
        ["demo.removedKey", "i18n-shared-duplicate-baseline.json 条目已清理，请移除失效基线"],
      ],
    );
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

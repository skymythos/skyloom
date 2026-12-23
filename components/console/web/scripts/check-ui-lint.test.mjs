import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { API } from "typescript/unstable/sync";
import { fileURLToPath } from "node:url";
import { inspectSource, loadDesignSystem } from "./ui-lint-rules.mjs";
import { buildBaseline, checkCssArchitecture, reconcileBaseline } from "./check-ui-lint.mjs";

const webRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
let designSystem;

before(async () => {
  designSystem = await loadDesignSystem(webRoot);
});

const tempDirs = [];
after(() => {
  for (const dir of tempDirs) fs.rmSync(dir, { recursive: true, force: true });
});

function inspect(content, file = "pages/sample-page.tsx") {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-ui-lint-"));
  tempDirs.push(dir);
  const config = path.join(dir, "tsconfig.json");
  const filename = path.join(dir, "fixture.tsx");
  fs.writeFileSync(
    config,
    JSON.stringify({ compilerOptions: { jsx: "preserve" }, files: ["fixture.tsx"] }),
  );
  fs.writeFileSync(filename, content);
  const api = new API({ cwd: dir });
  let snapshot;
  try {
    snapshot = api.updateSnapshot({ openProjects: [config] });
    const source = snapshot.getProject(config).program.getSourceFile(filename);
    return inspectSource(source, file, designSystem);
  } finally {
    snapshot?.dispose();
    api.close();
  }
}

test("no-raw-interactive-elements: 拦截业务代码原生交互控件，放行 components/ui 与共享原语", () => {
  const issues = inspect(
    `export const View = () => (
      <div>
        <button type="button">A</button>
        <input />
        <select />
        <textarea />
        <table />
        <Button>OK</Button>
      </div>
    );`,
    "pages/example-page.tsx",
  );
  assert.deepEqual(
    issues.filter((i) => i.rule === "no-raw-interactive-elements").map((i) => i.detail),
    ["<button>", "<input>", "<select>", "<textarea>", "<table>"],
  );

  const uiIssues = inspect(
    `export const Primitive = () => <button type="button"><input /><select /><textarea /><table /></button>;`,
    "components/ui/button.tsx",
  );
  assert.equal(uiIssues.filter((i) => i.rule === "no-raw-interactive-elements").length, 0);
});

test("no-arbitrary-layout-values: 拦截任意 px/rem 布局值与未批准变量，放行主题刻度与批准运行时变量", () => {
  const issues = inspect(
    `export const View = () => (
      <div className={cn(
        "p-[18px] px-[24px] m-[10px] gap-[7px] w-[340px] h-[42px] min-w-[20rem] -mt-[10px] lg:w-[340px]",
        "w-[var(--unapproved-width)]",
        "p-4 gap-2 w-64",
        "w-[var(--radix-popper-anchor-width)] max-h-[var(--radix-popover-content-available-height)]",
        "w-[var(--shell-sidebar-width)] w-[var(--assistant-panel-width)] w-[var(--split-left)]",
        "w-[var(--workspace-main)] h-[var(--td-comp-size-m)] p-[calc(var(--spacing)*4)]",
      )} />
    );`,
  );
  assert.deepEqual(
    issues.filter((i) => i.rule === "no-arbitrary-layout-values").map((i) => i.detail),
    [
      "p-[18px]",
      "px-[24px]",
      "m-[10px]",
      "gap-[7px]",
      "w-[340px]",
      "h-[42px]",
      "min-w-[20rem]",
      "-mt-[10px]",
      "lg:w-[340px]",
      "w-[var(--unapproved-width)]",
    ],
  );
});

test("no-mobile-viewport-breakpoints: 拦截手机平板视口断点，放行容器查询与桌面断点", () => {
  const issues = inspect(
    `export const View = () => (
      <div className="sm:hidden md:grid-cols-2 max-sm:px-2 max-md:flex-col sm:hover:opacity-80 @sm:grid-cols-2 @md:flex @lg:px-4 @xl:gap-4 lg:grid-cols-3 xl:px-10 2xl:gap-8" />
    );`,
  );
  assert.deepEqual(
    issues.filter((i) => i.rule === "no-mobile-viewport-breakpoints").map((i) => i.detail),
    ["sm:hidden", "md:grid-cols-2", "max-sm:px-2", "max-md:flex-col", "sm:hover:opacity-80"],
  );
});

test("no-page-track-override: 拦截 PageFrame 类名上的页面轨道覆盖，放行常规容器类", () => {
  const bad = inspect(
    `export const View = () => (
      <>
        <PageFrame className="px-4 overflow-auto" />
        <MarketplacePageFrame className="mx-auto" />
        <MyAiPageFrame className={cn("max-w-5xl", "xl:px-0", "gap-4")} />
        <div className="mx-auto max-w-4xl px-4" />
      </>
    );`,
  );
  assert.deepEqual(
    bad.filter((i) => i.rule === "no-page-track-override").map((i) => i.detail),
    ["px-4", "mx-auto", "max-w-5xl", "xl:px-0"],
  );
});

test("flex-scroll-shrink-chain: 校验 flex-1 + overflow-auto/y-auto/x-auto 的 min-h-0 / min-w-0 收缩链", () => {
  const issues = inspect(
    `export const View = () => (
      <>
        <div className="flex-1 overflow-auto" />
        <div className="flex-1 overflow-y-auto" />
        <div className="flex-1 overflow-x-auto" />
        <div className="min-h-0 flex-1 overflow-auto" />
        <div className="min-h-0 flex-1 overflow-y-auto" />
        <div className="min-w-0 flex-1 overflow-x-auto" />
      </>
    );`,
  );
  assert.deepEqual(
    issues.filter((i) => i.rule === "flex-scroll-shrink-chain").map((i) => i.detail),
    ["missing min-h-0", "missing min-h-0", "missing min-w-0"],
  );
});

test("tailwind-v4-valid-class: 校验 styles.css 设计系统类名有效性，放行结构标记与第三方前缀，正确提取 cva/clsx/cn", () => {
  const issues = inspect(
    `const recipe = cva("flex p-4 bogus-base", {
      variants: { size: { sm: "text-2xs bogus-variant", md: "text-sm" } },
      compoundVariants: [{ size: "sm", class: "bg-console-canvas bogus-compound" }],
      defaultVariants: { size: "sm" },
    });
    const extra = clsx("chat-history-deferred-row", { "text-console-action bogus-obj": true });
    export const View = ({ width }: { width: number }) => (
      <div className={\`group peer group/row peer/item @container @container/inbox dark contents t-button react-flow__node nodrag nopan nowheel xterm-viewport monaco-editor aui-thread lucide-search w-[\${width}px] text-danger bogus-jsx\`} />
    );`,
  );
  assert.deepEqual(
    issues.filter((i) => i.rule === "tailwind-v4-valid-class").map((i) => i.detail),
    ["bogus-base", "bogus-variant", "bogus-compound", "bogus-obj", "text-danger", "bogus-jsx"],
  );
});

test("只减不增基线: 精确匹配通过，新增违例或失效基线条目均报告失败", () => {
  const sampleIssues = inspect(
    `export const View = () => <div className="p-[18px] sm:hidden" />;`,
    "pages/demo.tsx",
  );
  const baseline = buildBaseline(sampleIssues);
  assert.deepEqual(baseline, [
    { file: "pages/demo.tsx", rule: "no-arbitrary-layout-values", detail: "p-[18px]" },
    { file: "pages/demo.tsx", rule: "no-mobile-viewport-breakpoints", detail: "sm:hidden" },
  ]);

  const matched = reconcileBaseline(sampleIssues, baseline);
  assert.equal(matched.violations.length, 0);
  assert.equal(matched.staleEntries.length, 0);

  const extraIssues = inspect(
    `export const View = () => <div className="p-[18px] p-[18px] sm:hidden w-[100px]" />;`,
    "pages/demo.tsx",
  );
  const added = reconcileBaseline(extraIssues, baseline);
  assert.deepEqual(
    added.violations.map((v) => v.detail),
    ["p-[18px]", "w-[100px]"],
  );
  assert.equal(added.staleEntries.length, 0);

  const fixedIssues = inspect(
    `export const View = () => <div className="p-4 sm:hidden" />;`,
    "pages/demo.tsx",
  );
  const stale = reconcileBaseline(fixedIssues, baseline);
  assert.equal(stale.violations.length, 0);
  assert.deepEqual(
    stale.staleEntries.map((s) => `${s.rule}:${s.detail}`),
    ["no-arbitrary-layout-values:p-[18px]"],
  );
});

test("no-narrow-select-width: 拦截窄固定宽度的 SelectControl/SelectTrigger，放行自适应宽度与 components/ui 内部原语", () => {
  const bad = inspect(
    `export const View = () => (
      <div>
        <div className="mr-3 w-28"><SelectControl value="10" options={[]} onChange={() => {}} /></div>
        <SelectControl triggerClassName="w-32" value="all" options={[]} onChange={() => {}} />
        <SelectTrigger className="h-8 w-35" />
        <SelectControl width="auto" value="10" options={[]} onChange={() => {}} />
        <SelectControl width="auto" triggerClassName="min-w-32 max-w-56" value="all" options={[]} onChange={() => {}} />
        <SelectControl triggerClassName="w-full" value="all" options={[]} onChange={() => {}} />
      </div>
    );`,
    "pages/example-page.tsx",
  );
  assert.deepEqual(
    bad.filter((i) => i.rule === "no-narrow-select-width").map((i) => i.detail),
    ["w-28", "w-32", "w-35"],
  );

  const uiPrimitive = inspect(
    `export const TimeField = () => <SelectControl triggerClassName="w-18" value="10" options={[]} onChange={() => {}} />;`,
    "components/ui/time-field.tsx",
  );
  assert.equal(uiPrimitive.filter((i) => i.rule === "no-narrow-select-width").length, 0);
});

test("no-envvar-password-input: 拦截环境变量组件中的原生 password 输入，放行普通登录页与非密码输入", () => {
  const bad = inspect(
    `export const EnvForm = ({ show }: { show: boolean }) => (
      <div>
        <Input type="password" />
        <Input type={show ? "text" : "password"} />
        <Input type="text" />
      </div>
    );`,
    "components/environment-variable-editor.tsx",
  );
  assert.deepEqual(
    bad.filter((i) => i.rule === "no-envvar-password-input").map((i) => i.detail),
    ['<Input type="password">', '<Input type="password">'],
  );

  const loginOk = inspect(
    `export const LoginForm = () => <Input type="password" />;`,
    "pages/login-page.tsx",
  );
  assert.equal(loginOk.filter((i) => i.rule === "no-envvar-password-input").length, 0);
});

test("no-legacy-cowork-environments-route: 拦截 app.tsx 之外的 /cowork/environments 路由引用", () => {
  const bad = inspect(
    `export const Nav = ({ ws }: { ws: string }) => <a href={\`/w/\${ws}/cowork/environments\`}>Env</a>;`,
    "components/product-shell.tsx",
  );
  assert.deepEqual(
    bad.filter((i) => i.rule === "no-legacy-cowork-environments-route").map((i) => i.detail),
    ["/cowork/environments"],
  );

  const appRedirectOk = inspect(
    `export const R = () => <Route path="cowork/environments" element={<div />} />;`,
    "app.tsx",
  );
  assert.equal(appRedirectOk.filter((i) => i.rule === "no-legacy-cowork-environments-route").length, 0);
});

test("no-memory-usestate: 拦截记忆界面中的 useState，放行 useReducer 与非记忆页面", () => {
  const bad = inspect(
    `import React, { useReducer, useState } from "react";
    export const MemoryPanel = () => {
      const [a] = useState(0);
      const [b] = React.useState("");
      const [s] = useReducer((x: number) => x, 0);
      return <div>{a}{b}{s}</div>;
    };`,
    "pages/my-ai/root-memory-panel.tsx",
  );
  assert.deepEqual(
    bad.filter((i) => i.rule === "no-memory-usestate").map((i) => i.detail),
    ["useState", "useState"],
  );

  const nonMemoryOk = inspect(
    `import { useState } from "react"; export const Other = () => { const [x] = useState(0); return <div>{x}</div>; };`,
    "pages/other-page.tsx",
  );
  assert.equal(nonMemoryOk.filter((i) => i.rule === "no-memory-usestate").length, 0);
});

test("no-arbitrary-font-size / border-radius / css-var-color: 拦截任意字号、圆角和 CSS 变量色", () => {
  const issues = inspect(
    `export const View = () => (
      <div className="text-[13px] text-[0.875rem] rounded-[6px] rounded-t-[10px] bg-[var(--td-bg-color-container)] text-[var(--brand)] text-sm rounded-md bg-background text-foreground" />
    );`,
  );
  assert.deepEqual(
    issues.filter((i) => i.rule === "no-arbitrary-font-size").map((i) => i.detail),
    ["text-[13px]", "text-[0.875rem]"],
  );
  assert.deepEqual(
    issues.filter((i) => i.rule === "no-arbitrary-border-radius").map((i) => i.detail),
    ["rounded-[6px]", "rounded-t-[10px]"],
  );
  assert.deepEqual(
    issues.filter((i) => i.rule === "no-arbitrary-css-var-color").map((i) => i.detail),
    ["bg-[var(--td-bg-color-container)]", "text-[var(--brand)]"],
  );
});

test("no-direct-ui-library-import / no-generated-model-deep-import: 强制第三方 UI 共享边界与生成模型 barrel 导入", () => {
  const bad = inspect(
    `import * as Dialog from "@radix-ui/react-dialog";
    import { Button as TButton } from "tdesign-react";
    import type { FlowSummary } from "../api/generated/models/flowSummary";
    export const Page = () => <div />;`,
    "pages/example-page.tsx",
  );
  assert.deepEqual(
    bad.filter((i) => i.rule === "no-direct-ui-library-import").map((i) => i.detail),
    ["@radix-ui/react-dialog", "tdesign-react"],
  );
  assert.deepEqual(
    bad.filter((i) => i.rule === "no-generated-model-deep-import").map((i) => i.detail),
    ["../api/generated/models/flowSummary"],
  );

  const okUi = inspect(
    `import * as Dialog from "@radix-ui/react-dialog";
    import { Button as TButton } from "tdesign-react";
    import type { FlowSummary } from "../../api/generated/models";
    export const Shared = () => <div />;`,
    "components/ui/dialog.tsx",
  );
  assert.equal(okUi.filter((i) => i.rule === "no-direct-ui-library-import").length, 0);
  assert.equal(okUi.filter((i) => i.rule === "no-generated-model-deep-import").length, 0);

  const okAssistantUi = inspect(
    `import { Tag } from "tdesign-react"; export const Card = () => <Tag />;`,
    "components/assistant-ui/card.tsx",
  );
  assert.equal(okAssistantUi.filter((i) => i.rule === "no-direct-ui-library-import").length, 0);
});

test("no-ts-suppression / no-static-inline-style: 拦截 TS 绕过注释、zoom 与静态视觉内联样式，放行动态坐标与 CSS 变量", () => {
  const bad = inspect(
    `// @ts-ignore
    /* @ts-expect-error */
    export const View = ({ left, pct }: { left: number; pct: number }) => (
      <div>
        <span style={{ fontSize: 13 }} />
        <span style={{ zoom: 0.9 }} />
        <span style={{ width: "240px" }} />
        <span style={{ "--split-left": \`\${pct}%\` } as React.CSSProperties} />
        <span style={{ left, top: 0 }} />
      </div>
    );`,
  );
  assert.deepEqual(
    bad.filter((i) => i.rule === "no-ts-suppression").map((i) => i.detail),
    ["@ts-ignore", "@ts-expect-error"],
  );
  assert.deepEqual(
    bad.filter((i) => i.rule === "no-static-inline-style").map((i) => i.detail),
    ["style.fontSize", "style.zoom", "style={{...}}"],
  );
});

test("checkCssArchitecture: 拦截新增业务 CSS 文件、层序倒挂和未分层 TDesign 导入", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fusion-css-arch-"));
  tempDirs.push(dir);
  fs.mkdirSync(path.join(dir, "src/pages"), { recursive: true });
  fs.writeFileSync(path.join(dir, "src/layers.css"), "@layer utilities, base;\n");
  fs.writeFileSync(path.join(dir, "src/main.tsx"), 'import "./styles.css";\nimport "./layers.css";\n');
  fs.writeFileSync(
    path.join(dir, "src/styles.css"),
    '@import "tdesign-react/dist/reset.css";\n@layer tdesign;\n',
  );
  fs.writeFileSync(path.join(dir, "src/pages/custom.css"), ".x { color: red; }\n");

  const issues = checkCssArchitecture(dir);
  const rules = issues.map((i) => i.rule);
  assert.ok(rules.includes("no-extra-css-file"));
  assert.ok(rules.includes("css-layer-order"));
  assert.ok(rules.includes("tdesign-css-layer"));

  assert.deepEqual(checkCssArchitecture(webRoot), []);
});

test("no-unconditional-searchparams-ref-write: 拦截渲染体无条件 *.current = searchParams，放行条件保护与 useEffect 同步", () => {
  const bad = inspect(
    `export function DemoPage() {
      const [searchParams] = useSearchParams();
      const latestParams = useRef(searchParams);
      const prevParams = useRef(searchParams);
      latestParams.current = searchParams;
      latestParams.current = new URLSearchParams(searchParams);
      if (prevParams.current !== searchParams) {
        prevParams.current = searchParams;
        latestParams.current = searchParams;
      }
      useEffect(() => {
        latestParams.current = searchParams;
      }, [searchParams]);
      return <div />;
    }`,
    "pages/demo-page.tsx",
  );
  assert.deepEqual(
    bad.filter((i) => i.rule === "no-unconditional-searchparams-ref-write").map((i) => i.detail),
    ["latestParams.current = searchParams", "latestParams.current = new URLSearchParams(searchParams)"],
  );
});

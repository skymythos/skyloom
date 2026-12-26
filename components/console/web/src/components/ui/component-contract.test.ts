// @vitest-environment node
/// <reference types="node" />

import { createHash } from "node:crypto";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { basename, join, relative } from "node:path";
import { describe, expect, it } from "vitest";
import { sidebarItemVariants } from "./sidebar-item";

const sourceRoot = join(process.cwd(), "src");
const webRoot = process.cwd();
const styles = readFileSync(join(sourceRoot, "styles.css"), "utf8");
const fonts = readFileSync(join(sourceRoot, "fonts.css"), "utf8");
const mainSource = readFileSync(join(sourceRoot, "main.tsx"), "utf8");
const htmlSource = readFileSync(join(webRoot, "index.html"), "utf8");
const fontAssetRoot = join(sourceRoot, "assets", "fonts");

function files(directory: string, suffixes: string[]): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) return files(path, suffixes);
    return suffixes.some((suffix) => entry.name.endsWith(suffix)) ? [path] : [];
  });
}

function source(file: string) {
  return readFileSync(join(sourceRoot, file), "utf8");
}

function sha256(file: string) {
  return createHash("sha256").update(readFileSync(file)).digest("hex");
}

describe("Tailwind CSS v4 Console contract", () => {
  it("supports selected ledger rows inside a disclosure", () => {
    expect(source("components/ui/table.tsx")).toContain("aria-selected:bg-muted");
    expect(source("components/ui/table.tsx")).toContain("[&_tr>:last-child]:sticky");
    expect(source("components/ui/badge.tsx")).toContain("bg-context-assistant/10 text-context-assistant");
    expect(source("components/ui/badge.tsx")).toContain("bg-destructive-soft text-destructive");
    expect(source("components/ui/badge.tsx")).toContain("bg-approval-soft text-approval");
    expect(source("components/ui/badge.tsx")).toContain("bg-review-soft text-review");
    expect(styles).toContain("--color-approval: var(--approval)");
    expect(styles).toContain("--color-review: var(--review)");
    expect(styles).toContain("--surface-card:");
    expect(styles).toContain("--surface-overlay:");
    expect(styles).toContain("--surface-overlay: #2c2c2c;");
    expect(styles).toContain("--surface-input: #1f1f1f;");
    expect(styles).not.toContain("#30333a");
    expect(styles).toContain("--border-card:");
    expect(styles).toContain("--border-overlay:");
    expect(styles).toContain("--color-surface-card: var(--surface-card)");
    expect(styles).toContain("--color-surface-overlay: var(--surface-overlay)");
    expect(styles).toContain("--color-surface-input: var(--surface-input)");
    expect(styles).toContain("--color-border-card: var(--border-card)");
    expect(styles).toContain("--color-border-overlay: var(--border-overlay)");
    expect(source("components/ui/input.tsx")).toContain("bg-surface-input");
    expect(source("components/ui/textarea.tsx")).toContain("bg-surface-input");
    expect(source("components/ui/select.tsx")).toContain("bg-surface-input");
    expect(source("components/ui/combobox.tsx")).toContain("bg-surface-input");
  });
  it("uses TDesign as the visual token authority", () => {
    expect(styles).toContain("--accent: var(--td-brand-color)");
    expect(styles).toContain("--focus: var(--td-brand-color)");
    expect(styles).toContain("--text-sm: var(--td-font-size-body-medium)");
    expect(styles).toContain("--td-radius-small: 4px;");
    expect(styles).toContain("--td-radius-default: 6px;");
    expect(styles).toContain("--td-radius-medium: 9px;");
    expect(styles).toContain("--td-radius-large: 12px;");
    expect(styles).toContain("--td-radius-extraLarge: 16px;");
    expect(styles).toContain("--radius-sm: var(--td-radius-small)");
    expect(styles).toContain("--radius-md: var(--td-radius-default)");
    expect(styles).not.toMatch(/--td-(?!radius-(?:small|default|medium|large|extraLarge)\b)[\w-]+\s*:/);
    expect(source("components/ui/button.tsx")).toContain("t-button--theme-primary");
    expect(source("components/ui/button.tsx")).toContain("aria-pressed:bg-surface-selected");
    expect(source("components/ui/button.tsx")).toContain("aria-pressed:text-console-action");
    expect(source("components/ui/select.tsx")).toContain("max-w-[min(var(--radix-select-content-available-width),max(36rem,var(--radix-select-trigger-width)))]");
    expect(source("components/ui/select.tsx")).toContain("[overflow-wrap:anywhere]");
    expect(source("components/ui/tabs.tsx")).not.toContain("segmented: \"h-9 rounded-full");
    expect(source("components/ui/sidebar-item.ts")).toContain("aria-[current=page]:text-console-action");
  });
  it("adopts TDesign 1.18.5 class recipes on native elements for button, input and textarea", () => {
    // P1 适配决策：渲染原生 <button>/<input>/<textarea> 并套 TDesign 类名配方，不渲染 tdesign-react 的
    // React 包装组件（其 disabled 按钮渲染成 div、Input 的 aria/id 落在 wrapper、Textarea 的 ref 非 DOM）。
    expect(source("components/ui/button.tsx")).toContain("t-button ");
    expect(source("components/ui/button.tsx")).toContain("t-button--variant-");
    expect(source("components/ui/button.tsx")).toContain("t-size-");
    expect(source("components/ui/button.tsx")).toContain('props["aria-disabled"] === true');
    expect(source("components/ui/input.tsx")).toContain("t-input");
    expect(source("components/ui/textarea.tsx")).toContain("t-textarea__inner");
    expect(source("components/ui/textarea.tsx")).toContain("h-auto min-h-22");
    for (const file of ["components/ui/button.tsx", "components/ui/input.tsx", "components/ui/textarea.tsx"]) {
      expect(source(file), `${file} 必须保持原生元素语义`).not.toMatch(/from\s+["']tdesign-react["']/);
    }
  });
  it("initializes the resolved theme before the React bundle paints", () => {
    const themeBootstrap = htmlSource.indexOf("fusion-theme");
    const appBundle = htmlSource.indexOf('/src/main.tsx');
    expect(themeBootstrap).toBeGreaterThan(0);
    expect(themeBootstrap).toBeLessThan(appBundle);
    expect(htmlSource).toContain("dataset.theme");
    expect(htmlSource).toContain("style.colorScheme");
    expect(htmlSource).toContain('matchMedia("(prefers-color-scheme: dark)")');
    expect(htmlSource).not.toContain("fusion-density");
    expect(styles).not.toContain("data-density");
  });

  it("keeps Tailwind CSS v4 as the only local business styling system", () => {
    expect(styles).toContain('@import "tailwindcss"');
    expect(styles).toContain("@theme {");
    expect(styles).toContain("@theme inline {");
    expect(styles).toContain("--color-foreground: var(--fg)");
    expect(styles).toContain("--color-muted: var(--surface-muted)");
    expect(styles).toContain("--warning-soft: var(--td-warning-color-light)");
    expect(styles).toContain("--color-warning-soft: var(--warning-soft)");
    expect(styles).toContain("@custom-variant dark");
    expect(styles).not.toMatch(/^\s*[.#][\w:[\]-]+/m);

    const localCss = files(sourceRoot, [".css"])
      .map((file) => relative(sourceRoot, file))
      .sort();
    // layers.css 只声明级联层顺序，不含业务样式；业务样式仍只允许 styles.css。
    expect(localCss).toEqual(["fonts.css", "layers.css", "styles.css"]);
    // 层序必须显式声明且先于 styles.css 加载，否则 Tailwind preflight 会抹掉 TDesign 组件视觉。
    expect(source("layers.css")).toMatch(/^\s*@layer\s+properties,\s*theme,\s*base,\s*tdesign,\s*components,\s*utilities\s*;/m);
    expect(source("layers.css").replace(/\/\*[\s\S]*?\*\//g, "")).not.toMatch(/[{]|[.#][\w-]+\s*\{/);
    expect(mainSource.match(/import\s+["'][^"']+\.css["'];/g)).toEqual([
      'import "./fonts.css";',
      'import "./layers.css";',
      'import "./styles.css";',
    ]);
    for (const xyflowComponent of [
      "components/stage-node.tsx",
      "components/fusion-agents/flow-canvas.tsx",
      "components/flow-definition-canvas.tsx",
      "components/dag-canvas.tsx",
      "components/knowledge-graph-canvas.tsx",
      "components/employee/recall-graph.tsx",
    ]) {
      if (!existsSync(join(sourceRoot, xyflowComponent))) continue;
      expect(source(xyflowComponent)).toContain('import "@xyflow/react/dist/style.css";');
    }
    const layersIndex = mainSource.indexOf('import "./layers.css";');
    const stylesIndex = mainSource.indexOf('import "./styles.css";');
    expect(layersIndex).toBeGreaterThan(-1);
    expect(layersIndex).toBeLessThan(stylesIndex);

    const localCssImports = files(sourceRoot, [".ts", ".tsx"])
      .filter((file) => relative(sourceRoot, file) !== "main.tsx" && file !== __filename)
      .flatMap((file) => [...readFileSync(file, "utf8").matchAll(/import\s+["'](\.{1,2}\/[^"']+\.css)["']/g)]
        .map((match) => `${relative(sourceRoot, file)}:${match[1]}`));
    expect(localCssImports).toEqual([]);
  });

  it("rejects CSS Modules and CSS-in-JS packages", () => {
    const violations = files(sourceRoot, [".ts", ".tsx"])
      .filter((file) => file !== __filename)
      .filter((file) => /\.module\.(?:css|scss|less)|styled-components|@emotion\/|\bstyled\(|\bcss`/.test(readFileSync(file, "utf8")))
      .map((file) => relative(sourceRoot, file));
    expect(violations).toEqual([]);
  });

  it("allows inline style only in audited runtime-geometry components", () => {
    const allowed = new Set([
      "components/ui/assistant-panel.tsx",
      "components/resizable-split-pane.tsx",
      "components/product-shell.tsx",
      "components/chat-workspace-layout.tsx",
      "components/session-timeline.tsx",
      "components/worknode-inspector.tsx",
      "components/worknode/worknode-execution-dag.tsx",
    ]);
    const inlineStyleFiles = files(sourceRoot, [".tsx"])
      .filter((file) => /\bstyle=\{/.test(readFileSync(file, "utf8")))
      .map((file) => relative(sourceRoot, file))
      .sort();
    expect(inlineStyleFiles).toEqual([...allowed].sort());
  });

  it("uses platform UI fonts and self-hosts only the approved code font", () => {
    expect(fonts.match(/@font-face/g)).toHaveLength(2);
    expect(fonts).not.toContain("Source Han Sans");
    expect(fonts).toContain('font-family: "JetBrains Mono"');
    expect(styles).toContain("--font-ui: var(--td-font-family)");
    expect(styles).toContain('--font-mono: "JetBrains Mono"');
    expect(htmlSource).toContain("font-ui");
    expect(source("components/product-shell.tsx")).toContain("font-ui");
    expect(source("components/product-shell.tsx")).not.toContain("font-[var(--font-ui)]");
    expect(files(fontAssetRoot, [".woff", ".woff2", ".ttf", ".otf"]).map((file) => basename(file)).sort()).toEqual([
      "JetBrainsMono-Regular.woff2",
      "JetBrainsMono-SemiBold.woff2",
    ]);
    expect(sha256(join(fontAssetRoot, "JetBrainsMono-Regular.woff2"))).toBe("a9cb1cd82332b23a47e3a1239d25d13c86d16c4220695e34b243effa999f45f2");
    expect(sha256(join(fontAssetRoot, "JetBrainsMono-SemiBold.woff2"))).toBe("918edad542a1da608fd2ba8daebaff9ac802309103fe760eed465b8b4e47faf1");
  });

  it("lets the operating system choose text antialiasing", () => {
    const forcedSmoothing = [join(webRoot, "index.html"), ...files(sourceRoot, [".ts", ".tsx"]).filter((file) => file !== __filename)]
      .filter((file) => /\b(?:subpixel-)?antialiased\b/.test(readFileSync(file, "utf8")))
      .map((file) => relative(webRoot, file));

    expect(forcedSmoothing).toEqual([]);
  });

  it("keeps shared controls inside the Tailwind-owned component layer", () => {
    const contracts: Array<[string, string]> = [
      ["components/ui/button.tsx", 'data-slot="button"'],
      ["components/ui/checkbox.tsx", 'data-slot="checkbox"'],
      ["components/ui/file-upload.tsx", 'data-slot="file-upload"'],
      ["components/ui/input.tsx", 'data-slot="input"'],
      ["components/ui/textarea.tsx", 'data-slot="textarea"'],
      ["components/ui/badge.tsx", 'data-slot="badge"'],
      ["components/ui/dialog.tsx", 'data-slot="dialog-content"'],
      ["components/ui/drawer.tsx", 'data-slot="drawer-content"'],
      ["components/ui/disclosure.tsx", 'data-slot="disclosure"'],
      ["components/ui/switch.tsx", 'data-slot="switch"'],
      ["components/ui/select.tsx", 'data-slot="select-trigger"'],
      ["components/ui/combobox.tsx", 'data-slot="combobox-trigger"'],
      ["components/ui/popover.tsx", 'data-slot="popover-content"'],
      ["components/ui/toggle-group.tsx", 'data-slot="toggle-group"'],
      ["components/ui/time-field.tsx", 'data-slot="time-field"'],
      ["components/ui/assistant-panel.tsx", 'data-slot="global-assistant"'],
      ["components/resource-actions.tsx", 'data-slot="resource-actions"'],
      ["components/resource-filter-tabs.tsx", 'data-slot="resource-filter-tabs"'],
    ];
    for (const [file, marker] of contracts) {
      if (!existsSync(join(sourceRoot, file))) continue;
      expect(source(file), `${file} is missing ${marker}`).toContain(marker);
    }
  });

  it("Sandbox 页面使用共享控件原语，不手写原生表单控件或私有控件变体", () => {
    for (const file of [
      "pages/development-environments-page.tsx",
      "components/personal-environment-overview.tsx",
      "components/personal-environment-telemetry-band.tsx",
      "components/skybot-installed-capabilities-panel.tsx",
      "components/skybot-install-capabilities-dialog.tsx",
    ]) {
      const page = source(file);
      expect(page).not.toMatch(/<(?:table|thead|tbody|tr|th|td|button|select|input)\b/);
      expect(page).not.toMatch(/shape=|buttonVariants|className=\{.*data-\[state=active\]/);
    }
  });

  it("uses Radix for the shared Dialog behavior contract", () => {
    const dialog = source("components/ui/dialog.tsx");
    expect(dialog).toContain('from "@radix-ui/react-dialog"');
    expect(dialog).toContain("DialogPrimitive.Root");
    expect(dialog).toContain("DialogPrimitive.Overlay");
    expect(dialog).toContain("DialogPrimitive.Content");
    expect(dialog).not.toContain("createPortal");
    expect(dialog).not.toContain('document.addEventListener("keydown"');
    expect(dialog).not.toContain("document.body.style.overflow");
    expect(dialog).not.toContain("border-b border-border");
    expect(dialog).not.toContain("border-t border-border");
    const alertDialog = source("components/ui/alert-dialog.tsx");
    expect(alertDialog).not.toContain("border-b border-border");
    expect(alertDialog).not.toContain("border-t border-border");
  });

  it("shares the 4-row subgrid ResourceCatalogCard with single-line non-wrapping titles across resource cards", () => {
    const sharedCard = source("components/resource-catalog-card.tsx");
    expect(sharedCard).toContain("grid-rows-subgrid");
    expect(sharedCard).toContain("truncate");
    expect(sharedCard).toContain("bg-surface-card");
    for (const file of [
      "components/marketplace-capability-card.tsx",
      "components/marketplace-template-card.tsx",
      "components/flow-catalog-card.tsx",
      "components/worknode-catalog-card.tsx",
    ]) {
      const content = source(file);
      expect(content, `${file} must compose ResourceCatalogCard`).toContain("<ResourceCatalogCard");
      expect(content, `${file} must compose ResourceCardTitleRow`).toContain("<ResourceCardTitleRow");
    }
  });

  it("keeps the global assistant panel on the shared non-modal Dialog primitive", () => {
    const panel = source("components/ui/assistant-panel.tsx");
    expect(panel).toContain('from "@radix-ui/react-dialog"');
    expect(panel).toContain("DialogPrimitive.Root");
    expect(panel).toContain("modal={false}");
    expect(panel).toContain('data-slot="global-assistant"');
    expect(panel).toContain('data-layout="docked"');
    expect(panel).not.toContain('data-layout="floating"');
    expect(panel).toContain("onCloseAutoFocus");
    expect(panel).toContain("triggerRef.current?.focus()");
  });

  it("keeps production theme styling on semantic tokens without page-level dark patches", () => {
    const darkVariant = /(?:^|[\s"'`])dark:\S/;
    expect(darkVariant.test('className="dark:bg-background"')).toBe(true);
    expect(darkVariant.test('github: { light: github, dark: githubDark },')).toBe(false);
    const fixedPalette = /(?:^|[\s"'`])(?:bg|text|border|ring|outline|fill|stroke|divide|from|via|to)-(?:white|black|slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)(?:-\d{2,3})?(?:\/\d+)?(?=$|[\s"'`])/;
    const arbitraryColor = /(?:bg|text|border|ring|outline|fill|stroke|divide|shadow)-\[[^\]]*(?:#|rgba?\()/;
    const allowedFixedSurfaceFiles = new Set(["components/sandbox-terminal.tsx"]);
    const violations = files(sourceRoot, [".tsx"])
      .filter((file) => !file.endsWith(".test.tsx") && file !== __filename)
      .flatMap((file) => {
        const relativeFile = relative(sourceRoot, file);
        if (allowedFixedSurfaceFiles.has(relativeFile)) return [];
        return readFileSync(file, "utf8").split("\n").flatMap((line, index) => {
          // shadcn 官方 Switch 的三个语义暗色状态仅允许在共享组件内出现。
          const themeLine = relativeFile === "components/ui/switch.tsx"
            ? line.replace(/dark:data-\[state=unchecked\]:bg-input\/80|dark:data-\[state=checked\]:bg-primary-foreground|dark:data-\[state=unchecked\]:bg-foreground/g, "")
            : line;
          const reasons = [
            fixedPalette.test(line) ? "fixed-palette" : "",
            arbitraryColor.test(line) ? "arbitrary-color" : "",
            darkVariant.test(themeLine) ? "page-dark-variant" : "",
          ].filter(Boolean);
          return reasons.map((reason) => `${relativeFile}:${index + 1}:${reason}`);
        });
      });
    expect(violations).toEqual([]);
  });

  it("builds every production tab set from the shared Radix Tabs primitive", () => {
    const violations = files(sourceRoot, [".tsx"])
      .filter((file) => !file.endsWith(".test.tsx") && !file.includes(join("components", "ui")))
      .flatMap((file) => readFileSync(file, "utf8").split("\n")
        .flatMap((line, index) => /role=["']tab(?:list)?["']/.test(line) ? [`${relative(sourceRoot, file)}:${index + 1}`] : []));
    expect(violations).toEqual([]);
  });

  it("uses Radix for shared checkbox, disclosure, switch, and toggle group behavior", () => {
    expect(source("components/ui/checkbox.tsx")).toContain('from "@radix-ui/react-checkbox"');
    expect(source("components/ui/disclosure.tsx")).toContain('from "@radix-ui/react-collapsible"');
    expect(source("components/ui/switch.tsx")).toContain('from "@radix-ui/react-switch"');
    expect(source("components/ui/toggle-group.tsx")).toContain('from "@radix-ui/react-toggle-group"');

    const nativeCheckboxes = files(sourceRoot, [".tsx"])
      .filter((file) => !file.endsWith(".test.tsx"))
      .flatMap((file) => readFileSync(file, "utf8").split("\n")
        .flatMap((line, index) => /type=["']checkbox["']/.test(line) ? [`${relative(sourceRoot, file)}:${index + 1}`] : []));
    expect(nativeCheckboxes).toEqual([]);
  });

  it("keeps native form fields and direct Radix imports inside shared controls", () => {
    const violations = files(sourceRoot, [".tsx"])
      .filter((file) => !file.endsWith(".test.tsx") && !file.includes(join("components", "ui")))
      .flatMap((file) => {
        const value = readFileSync(file, "utf8");
        const matches = [...value.matchAll(/<input\b[\s\S]*?\/>|<textarea\b|from\s+["']@radix-ui\//g)];
        return matches.filter((match) => !/^<input\b/.test(match[0]) || !/\btype=["']file["']/.test(match[0]))
          .map((match) => `${relative(sourceRoot, file)}:${value.slice(0, match.index).split("\n").length}`);
      });
    expect(violations).toEqual([]);
  });

  it("does not recreate modal or selection primitives with native JSX roles", () => {
    const violations = files(sourceRoot, [".tsx"])
      .filter((file) => !file.endsWith(".test.tsx") && !file.includes(join("components", "ui")))
      .flatMap((file) => {
        const value = readFileSync(file, "utf8");
        return [...value.matchAll(/<(?:button|div|section|aside)\b[^>]*\brole=["'](?:switch|listbox|option|dialog|menu|menuitem|menuitemradio)["']|<(?:PopoverContent|Button)\b[^>]*\brole=["'](?:menu|menuitem|menuitemradio)["']/g)]
          .map((match) => `${relative(sourceRoot, file)}:${value.slice(0, match.index).split("\n").length}`);
      });
    expect(violations).toEqual([]);
  });

  it("enforces desktop-only navigation and bounded content scrolling", () => {
    const shell = source("components/product-shell.tsx");
    const navigationHelpers = source("components/shell/navigation-helpers.ts");
    expect(navigationHelpers).toContain("grid-cols-[3.5rem_clamp(var(--shell-sidebar-min-width),var(--shell-sidebar-width),32vw)_minmax(0,1fr)]");
    expect(shell).not.toContain("mobileNav");
    expect(shell).not.toContain("<Drawer");
    const layout = source("components/chat-workspace-layout.tsx");
    expect(layout).not.toMatch(/mobilePane|useDesktopViewport|<Tabs/);
    expect(source("components/ui/assistant-panel.tsx")).toContain("modal={false}");

    const violations = files(sourceRoot, [".ts", ".tsx"])
      .filter((file) => !/\.test\.|[/\\]api[/\\]|[/\\]vendor[/\\]/.test(file))
      .flatMap((file) => {
        const value = readFileSync(file, "utf8");
        return [...value.matchAll(/(?:[\s"'`])(?:sm|md|lg|max-sm|max-md|max-lg):(?=\S)|\b(?:mobileNavOpen|mobilePane|mobileInspectorOpen|useDesktopViewport)\b/g)]
          .map((match) => `${relative(sourceRoot, file)}:${value.slice(0, match.index).split("\n").length}`);
      });
    expect(violations, "Console 仅支持桌面端，不得重新引入手机断点或专用导航状态").toEqual([]);
    expect(source("pages/runtime-instances-page.tsx")).toContain("overflow-x-auto");
    expect(source("components/ui/table.tsx")).toContain("overflow-x-auto");
    expect(source("pages/task-list-page.tsx")).toContain("<Table stickyActions");
    for (const file of ["pages/task-list-page.tsx", "pages/runtime-instances-page.tsx"]) {
      expect(source(file)).toContain("min-w-0");
    }
  });

  it("does not reintroduce native selects, radios, or Fluent UI", () => {
    const tsx = files(sourceRoot, [".tsx"]);
    const nativeControlViolations = tsx
      .filter((file) => !file.includes(join("components", "ui")))
      .flatMap((file) => {
        const value = readFileSync(file, "utf8");
        return [...value.matchAll(/<select\b|type=["']radio["']/g)]
          .map((match) => `${relative(sourceRoot, file)}:${value.slice(0, match.index).split("\n").length}`);
      });
    expect(nativeControlViolations).toEqual([]);
    expect(tsx.filter((file) => /@fluentui|FluentProvider|FluentSelect/.test(readFileSync(file, "utf8"))).map((file) => basename(file))).toEqual([]);
  });

  it("keeps the create task source picker on semantic tokens and shared controls", () => {
    const createTask = source("pages/create-task-page.tsx");
    expect(createTask).not.toMatch(/(?:zinc|slate|gray|neutral|blue|red|green|amber)-\d{2,3}|bg-white|text-white/);
    expect(createTask).not.toMatch(/className="[^"]*(?:^|\s)![a-z\[]/);
    expect(createTask).not.toMatch(/<input\b[^>]*type=["']checkbox["']/);
    expect(createTask).toContain("<Checkbox");
    expect(createTask).toContain("<FileUpload");
  });

  it("keeps shared resource actions and filters free of fixed light-theme colors", () => {
    const fixedThemeColor = /(?:^|[\s"'])(?:bg-white|text-white|bg-neutral-\d+|hover:bg-neutral-\d+|border-red-\d+|bg-red-\d+|hover:bg-red-\d+)(?=[\s"'])/;
    for (const file of ["components/resource-actions.tsx", "components/resource-filter-tabs.tsx"]) {
      expect(source(file), `${file} must consume semantic theme tokens`).not.toMatch(fixedThemeColor);
    }
    expect(source("components/ui/table.tsx")).toContain('data-slot="table-actions"');
    expect(source("components/resource-actions.tsx")).not.toContain("[&_svg]:hidden");
  });

  it("builds shell sidebar items from one shared variant", () => {
    for (const file of ["components/product-shell.tsx", "components/my-ai-navigation.tsx"]) {
      const value = source(file);
      expect(value, `${file} must use sidebarItemVariants`).toMatch(/sidebarItemVariants\((?:\)|\{\s*layout:\s*"multiline"\s*\}\))/);
      expect(value, `${file} must not invert the active sidebar item`).not.toContain("active bg-[var(--fg)]");
    }
    expect(sidebarItemVariants().split(" ")).toContain("h-9");
    const multiline = sidebarItemVariants({ layout: "multiline" }).split(" ");
    expect(multiline).toEqual(expect.arrayContaining(["h-auto", "min-h-12", "py-2", "shrink-0"]));
    expect(multiline).not.toContain("h-9");
  });

  it("keeps font sizes on the theme type scale", () => {
    const fixedSizes = files(sourceRoot, [".ts", ".tsx"])
      .filter((file) => !/\.test\./.test(file))
      .flatMap((file) => {
        const value = readFileSync(file, "utf8");
        return [...value.matchAll(/text-\[\d+(?:\.\d+)?(?:px|rem)\]/g)]
          .map((match) => `${relative(sourceRoot, file)}:${value.slice(0, match.index).split("\n").length} ${match[0]}`);
      });
    expect(fixedSizes, "字号使用 text-3xs…text-4xl 主题刻度，不写死像素").toEqual([]);
    expect(styles).toContain("--text-2xs: 0.6875rem;");
    expect(styles).toContain("--text-3xs: 0.625rem;");
    expect(source("lib/utils.ts")).toContain('theme: { text: ["2xs", "3xs"] }');
  });

  it("keeps Product Shell page roots fluid instead of centered on fixed-width tracks", () => {
    const pageRootContracts: Array<[string, RegExp]> = [
      ["pages/task-list-page.tsx", /data-slot="task-list" className="([^"]+)"/],
      ["pages/platform-settings-pages.tsx", /data-slot="platform-settings-page"[^>]*className="([^"]+)"/],
      ["pages/runtime-instances-page.tsx", /className="([^"]+)" data-slot="(?:provider-clusters|runtime-instances-page|runtime-detail-page)"/g],
      ["pages/settings-page.tsx", /className="([^"]+)" data-slot="(?:settings-page|organization-directory)"/g],
      ["pages/connectors-page.tsx", /data-slot="connectors-page" className="([^"]+)"/g],
      ["pages/knowledge-page.tsx", /className="([^"]*knowledge-home-page[^"]*)"/g],
      ["pages/create-task-page.tsx", /className=\{cn\("([^"]*create-task-page[^"]*)"/],
      ["pages/flows-page.tsx", /className="([^"]*(?:flow-index-page|flow-detail-page)[^"]*)"/g],
      ["pages/worknodes-page.tsx", /className="([^"]*worknodes-(?:index|detail)-page[^"]*)"/g],
    ];

    // PageFrame 本身是流式根节点；使用它的页面由页面框架合同检查。
    const frame = source("components/product/page.tsx");
    expect(frame).toContain('cva("w-full min-w-0 px-7 xl:px-10"');
    // 只检查根布局的定义，避免跨越到后续允许居中的表单列与其它 cva。
    const frameVariants = frame.slice(frame.indexOf("const pageFrameVariants"), frame.indexOf("export function PageFrame"));
    expect(frameVariants).not.toMatch(/(?:mx-auto|max-w-)/);

    for (const [file, pattern] of pageRootContracts) {
      const value = source(file);
      if (value.includes("<PageFrame")) continue;
      const flags = pattern.flags.includes("g") ? pattern.flags : `${pattern.flags}g`;
      const matches = [...value.matchAll(new RegExp(pattern.source, flags))];
      expect(matches.length, `${file} must expose an audited Product Shell page root`).toBeGreaterThan(0);
      for (const match of matches) {
        const classes = match[1];
        expect(classes, `${file} page roots must fill the available width`).toContain("w-full");
        expect(classes, `${file} page roots must preserve min-width containment`).toContain("min-w-0");
        expect(classes, `${file} page roots must not center a fixed-width track`).not.toMatch(/(?:^|\s)mx-auto(?:\s|$)/);
        expect(classes, `${file} page roots must not cap the Product Shell canvas`).not.toMatch(/(?:^|\s)max-w-(?:\[[^\]]+\]|\S+)(?:\s|$)/);
      }
    }

    const deprecatedPageTracks = files(join(sourceRoot, "pages"), [".tsx"])
      .flatMap((file) => {
        const value = readFileSync(file, "utf8");
        return [...value.matchAll(/\bmax-w-(?:6xl|360|\[90rem\])/g)]
          .map((match) => `${relative(sourceRoot, file)}:${value.slice(0, match.index).split("\n").length}`);
      });
    expect(deprecatedPageTracks, "legacy 72rem/90rem/1440px page tracks are forbidden").toEqual([]);
  });

  it("keeps persistent resource directories within the surface hierarchy budget", () => {
    const embeddedDirectoryPages = files(join(sourceRoot, "pages"), [".tsx"])
      .filter((file) => !file.endsWith(".test.tsx"))
      .filter((file) => /<MarketplaceCatalog[^>]*\bembedded\b/.test(readFileSync(file, "utf8")))
      .map((file) => relative(sourceRoot, file));
    expect(embeddedDirectoryPages, "executable Flow and WorkNode directories must not render generic Marketplace assets").toEqual([]);

    const marketplace = source("pages/marketplace-page.tsx");
    expect(marketplace).toContain('<Table aria-label={t("marketplace.directory")}');
    expect(marketplace).not.toContain('<MarketplaceCard');

    const pagination = source("components/catalog-pagination.tsx");
    expect(pagination).toContain('data-slot="catalog-pagination"');
    expect(pagination).toContain("mt-4");
    expect(pagination).toContain("[[data-slot=table-container]+&]:mt-0");
    expect(pagination).toContain('width="auto"');
    expect(pagination).not.toContain("w-28");
  });

  it("builds resource filters from the shared Radix Tabs primitive", () => {
    const filterTabs = source("components/resource-filter-tabs.tsx");
    expect(filterTabs).toContain('import { Tabs, TabsList, TabsTrigger } from "./ui/tabs"');
    expect(filterTabs).toContain("<TabsList");
    expect(filterTabs).toContain("<TabsTrigger");
    expect(filterTabs).not.toContain("<button");
    expect(source("components/ui/tabs.tsx")).toContain("data-[state=active]:bg-foreground");
    expect(source("components/ui/tabs.tsx")).toContain("data-[state=active]:font-semibold");
    expect(source("components/ui/tabs.tsx")).toContain("data-[state=active]:shadow-sm");
  });
});

// Chat 与 WorkNode 共享输入框外观，协议和受控状态留在各自入口。
it("Chat 与 Task 复用同一 Composer、思考和工具分组组件", () => {
  expect(readFileSync(join(sourceRoot, "components/session-timeline.tsx"), "utf8")).toContain("<TaskChatComposer");
  expect(readFileSync(join(sourceRoot, "pages/workspace-chat-page.tsx"), "utf8")).toContain("useWorkspaceChatComposerPanel");
  expect(readFileSync(join(sourceRoot, "features/workspace-chat-page/use-workspace-chat-composer-panel.tsx"), "utf8")).toContain("WorkspaceChatComposerPanel");
  expect(readFileSync(join(sourceRoot, "features/workspace-chat/workspace-chat-composer-panel.tsx"), "utf8")).toContain("<WorkspaceChatDraftComposer");
  for (const path of ["components/workspace-chat-draft-composer.tsx", "components/task-chat-composer.tsx"]) {
    expect(readFileSync(join(sourceRoot, path), "utf8")).toContain("<ConversationComposer");
  }
  for (const path of ["components/chat-message-presentation.tsx", "components/agent-acp-timeline.tsx", "components/session-timeline.tsx"]) {
    expect(readFileSync(join(sourceRoot, path), "utf8")).toContain("<AgentReasoning");
  }
  for (const path of ["components/agent-acp-timeline.tsx", "components/session-timeline.tsx"]) {
    expect(readFileSync(join(sourceRoot, path), "utf8")).toContain("<AgentToolGroup");
  }
});

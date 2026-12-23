// @vitest-environment node
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { expect, it } from "vitest";

const root = join(process.cwd(), "src");
const owners: Record<string, string[]> = {
  "@radix-ui/react-select": ["components/ui/select.tsx"],
  "@radix-ui/react-popover": ["components/ui/popover.tsx"],
  "@radix-ui/react-dropdown-menu": ["components/ui/dropdown-menu.tsx"],
  // 输入中的命令、引用与 IME 补全需要保留原位光标，不是普通表单单选。
  cmdk: [
    "components/ui/combobox.tsx",
    "components/ui/editable-combobox.tsx",
    "components/chat-prompt-input.tsx",
    "features/chat-prompt-input/inline-command-popover.tsx",
    "features/chat-prompt-input/capability-picker-popover.tsx",
  ],
};

function files(directory: string): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap(entry => {
    const path = join(directory, entry.name);
    return entry.isDirectory() ? files(path) : /\.tsx?$/.test(path) && !/\.test\./.test(path) ? [path] : [];
  });
}

function violations(path: string, source: string) {
  const directImports = [...source.matchAll(/\bfrom\s*["'](cmdk|@radix-ui\/react-(?:select|popover|dropdown-menu))["']/g)]
    .filter(match => !owners[match[1]].includes(path))
    .map(match => `${path}: direct ${match[1]}`);
  const privateRoles = !path.startsWith("components/ui/") && path !== "components/chat-prompt-input.tsx" && !path.startsWith("features/chat-prompt-input/")
    ? [...source.matchAll(/\brole\s*=\s*["'](?:combobox|listbox|option|menuitemradio|menuitemcheckbox)["']/g)].map(() => `${path}: private selection role`)
    : [];
  return [...directImports, ...privateRoles];
}

it("选择器通过共享原语接入滚动锁、焦点和层级，不另建页面选择状态机", () => {
  const found = files(root).flatMap(path => violations(relative(root, path), readFileSync(path, "utf8")));
  expect(found).toEqual([]);
});

it("架构检查能识别绕过共享控件的新增选择器", () => {
  expect(violations("pages/custom-picker.tsx", 'import * as Popover from "@radix-ui/react-popover"; <div role="listbox" />')).toHaveLength(2);
  expect(violations("components/ui/private-combobox.tsx", 'import * as Popover from "@radix-ui/react-popover";')).toHaveLength(1);
  expect(violations("components/chat-prompt-input.tsx", 'import { Command } from "cmdk";')).toEqual([]);
});

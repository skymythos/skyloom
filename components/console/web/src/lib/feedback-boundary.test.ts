// @vitest-environment node
/// <reference types="node" />

import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { describe, expect, it } from "vitest";

/**
 * 架构约束：页面不直接弹 toast。操作提示只经由 meta.feedback（src/lib/query-feedback.ts）统一发出，
 * 这样错误归类、去重、错误编号和语言切换只有一处实现。
 */
const sourceRoot = join(process.cwd(), "src");
const restrictedRoots = ["pages", "components/fusion-agents"];
/** 只有共享 Toaster 原语可以直接使用 sonner 包；其他模块（含查询反馈层）一律从它重新导出的 toast 取用。 */
const sonnerPackageOwners = ["components/ui/sonner.tsx"];
/** 只有应用根部挂载 Toaster。 */
const toasterOwners = ["app.tsx"];
const sharedSonner = "components/ui/sonner";

function sourceFiles(directory: string): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) return sourceFiles(path);
    const isSource = /\.(ts|tsx)$/.test(entry.name) && !/\.test\.(ts|tsx)$/.test(entry.name);
    return isSource ? [path] : [];
  });
}

interface ImportRecord { specifier: string; names: string }

const importPattern = /(?:import|export)\s+(?:type\s+)?([^;]*?)\s*from\s*["']([^"']+)["']|import\s*\(\s*["']([^"']+)["']\s*\)/g;

function importsOf(code: string): ImportRecord[] {
  return [...code.matchAll(importPattern)].map((match) => ({ names: match[1] ?? "*", specifier: match[2] ?? match[3] }));
}

/** 把相对路径解析成 src 下的模块路径（不带扩展名）；包名原样返回。 */
function moduleOf(file: string, specifier: string): string {
  if (!specifier.startsWith(".")) return specifier;
  return relative(sourceRoot, resolve(dirname(file), specifier)).replace(/\.(ts|tsx)$/, "");
}

function relativePath(file: string): string {
  return relative(sourceRoot, file);
}

function violations(predicate: (path: string, module: string, record: ImportRecord) => boolean): string[] {
  return sourceFiles(sourceRoot).flatMap((file) => {
    const path = relativePath(file);
    return importsOf(readFileSync(file, "utf8"))
      .filter((record) => predicate(path, moduleOf(file, record.specifier), record))
      .map((record) => `${path} → ${record.specifier}`);
  });
}

function inRestrictedRoot(path: string): boolean {
  return restrictedRoots.some((root) => path === root || path.startsWith(`${root}/`));
}

describe("提示统一出口", () => {
  it("扫描器能识别静态、类型、重新导出和动态 import", () => {
    const records = importsOf([
      'import { toast } from "sonner";',
      'import type { ToasterProps } from "../ui/sonner";',
      'export { toast } from "./components/ui/sonner";',
      'const lazy = import("sonner");',
    ].join("\n"));
    expect(records.map((record) => record.specifier)).toEqual(["sonner", "../ui/sonner", "./components/ui/sonner", "sonner"]);
    expect(records[0].names).toContain("toast");
  });

  it("src/pages 与 src/components/fusion-agents 不直接导入 sonner 或共享 sonner 原语", () => {
    expect(violations((path, module) => inRestrictedRoot(path) && (module === "sonner" || module === sharedSonner))).toEqual([]);
  });

  it("sonner 包只在共享 Toaster 原语中使用", () => {
    expect(violations((path, module) => module === "sonner" && !sonnerPackageOwners.includes(path))).toEqual([]);
  });

  it("Toaster 只挂载在应用根部", () => {
    expect(violations((path, module, record) => module === sharedSonner && /\bToaster\b/.test(record.names) && !toasterOwners.includes(path))).toEqual([]);
  });
});

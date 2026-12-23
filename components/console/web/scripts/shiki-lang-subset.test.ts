import { readFileSync, realpathSync } from "node:fs";
import { join, resolve } from "node:path";
import { expect, it } from "vitest";
import { pruneShikiRegistry, SHIKI_LANGUAGE_IDS, SHIKI_THEME_IDS } from "./shiki-lang-subset";

function shikiDistDir() {
  const codePkg = realpathSync(resolve("node_modules/@streamdown/code"));
  return join(realpathSync(join(codePkg, "../..", "shiki")), "dist");
}

function loadExportedModule<T>(source: string): T {
  const transformed = source.replace(/export\s*\{([^}]+)\};?/, "return {$1};");
  return new Function(transformed)() as T;
}

it("构建期裁剪 shiki 语言清单：保留常用语言及别名，剔除冷门语言", () => {
  const source = readFileSync(join(shikiDistDir(), "langs.mjs"), "utf8");
  const pruned = pruneShikiRegistry(source, "bundledLanguagesInfo", SHIKI_LANGUAGE_IDS);
  expect(pruned).toBeTruthy();

  const runtime = loadExportedModule<{
    bundledLanguagesInfo: Array<{ id: string }>;
    bundledLanguages: Record<string, unknown>;
  }>(pruned!);

  expect(runtime.bundledLanguagesInfo).toHaveLength(SHIKI_LANGUAGE_IDS.size);
  for (const id of SHIKI_LANGUAGE_IDS) expect(runtime.bundledLanguages[id]).toBeTypeOf("function");
  for (const alias of ["js", "ts", "sh", "bash", "py", "yml", "dockerfile", "protobuf", "tf"]) {
    expect(runtime.bundledLanguages[alias]).toBeTypeOf("function");
  }
  expect(runtime.bundledLanguages.abap).toBeUndefined();
  expect(runtime.bundledLanguages.cobol).toBeUndefined();
});

it("构建期裁剪 shiki 主题清单：仅保留 KnowledgeRichMarkdown 使用的双主题", () => {
  const source = readFileSync(join(shikiDistDir(), "themes.mjs"), "utf8");
  const pruned = pruneShikiRegistry(source, "bundledThemesInfo", SHIKI_THEME_IDS);
  expect(pruned).toBeTruthy();

  const runtime = loadExportedModule<{
    bundledThemesInfo: Array<{ id: string }>;
    bundledThemes: Record<string, unknown>;
  }>(pruned!);

  expect(runtime.bundledThemesInfo.map((item) => item.id).sort()).toEqual(["github-dark", "github-light"]);
  expect(runtime.bundledThemes["github-light"]).toBeTypeOf("function");
  expect(runtime.bundledThemes["github-dark"]).toBeTypeOf("function");
  expect(runtime.bundledThemes["andromeeda"]).toBeUndefined();
});

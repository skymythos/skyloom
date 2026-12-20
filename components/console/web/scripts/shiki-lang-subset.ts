import { parse } from "@babel/parser";
import type { Plugin } from "vite";

/**
 * 构建期保留的常用工程/运维/前端/AI 代码高亮语言 ID；
 * 各语言声明的别名（如 js、ts、sh、bash、py、yml、dockerfile、protobuf）会随 bundledLanguagesInfo 自动保留。
 */
export const SHIKI_LANGUAGE_IDS: ReadonlySet<string> = new Set([
  "apache",
  "astro",
  "awk",
  "bat",
  "c",
  "cmake",
  "cpp",
  "csharp",
  "css",
  "csv",
  "dart",
  "diff",
  "docker",
  "dotenv",
  "elixir",
  "git-commit",
  "git-rebase",
  "go",
  "graphql",
  "groovy",
  "haskell",
  "hcl",
  "html",
  "http",
  "ini",
  "java",
  "javascript",
  "json",
  "json5",
  "jsonc",
  "jsonl",
  "jsx",
  "kotlin",
  "latex",
  "less",
  "log",
  "lua",
  "make",
  "markdown",
  "mdx",
  "mermaid",
  "nginx",
  "nix",
  "objective-c",
  "perl",
  "php",
  "plsql",
  "powershell",
  "prisma",
  "proto",
  "python",
  "r",
  "regexp",
  "ruby",
  "rust",
  "sass",
  "scala",
  "scss",
  "shellscript",
  "shellsession",
  "solidity",
  "sql",
  "ssh-config",
  "svelte",
  "swift",
  "systemd",
  "terraform",
  "toml",
  "tsv",
  "tsx",
  "typescript",
  "vue",
  "wasm",
  "xml",
  "yaml",
  "zig",
]);

/** KnowledgeRichMarkdown 默认使用 @streamdown/code 双主题；聊天代码块使用内存主题。 */
export const SHIKI_THEME_IDS: ReadonlySet<string> = new Set([
  "github-light",
  "github-dark",
]);

/** 通过 AST 过滤 shiki 导出的语言/主题注册表，保留原别名派生与导出结构。 */
export function pruneShikiRegistry(
  code: string,
  arrayName: "bundledLanguagesInfo" | "bundledThemesInfo",
  allowedIds: ReadonlySet<string>,
): string | null {
  const ast = parse(code, { sourceType: "module" });
  for (const statement of ast.program.body) {
    const declaration = statement.type === "ExportNamedDeclaration" ? statement.declaration : statement;
    if (declaration?.type !== "VariableDeclaration") continue;
    for (const declarator of declaration.declarations) {
      if (declarator.id.type !== "Identifier" || declarator.id.name !== arrayName) continue;
      const init = declarator.init;
      if (init?.type !== "ArrayExpression" || init.start == null || init.end == null) continue;
      const kept: string[] = [];
      for (const element of init.elements) {
        if (!element || element.type !== "ObjectExpression" || element.start == null || element.end == null) continue;
        const idProp = element.properties.find((prop) => {
          if (prop.type !== "ObjectProperty" || prop.computed) return false;
          const keyName = prop.key.type === "Identifier"
            ? prop.key.name
            : prop.key.type === "StringLiteral"
              ? prop.key.value
              : undefined;
          return keyName === "id";
        });
        if (!idProp || idProp.type !== "ObjectProperty" || idProp.value.type !== "StringLiteral") continue;
        if (allowedIds.has(idProp.value.value)) kept.push(code.slice(element.start, element.end));
      }
      return `${code.slice(0, init.start)}[${kept.join(", ")}]${code.slice(init.end)}`;
    }
  }
  return null;
}

/** 仅在生产构建期裁剪 shiki 全量语言与主题动态导入清单，消除 235 语言 × 多别名/65 主题的多余 chunk。 */
export function shikiLangSubset(): Plugin {
  return {
    name: "fusion-shiki-lang-subset",
    apply: "build",
    enforce: "pre",
    transform(code, id) {
      const normalized = id.split("?", 1)[0].replaceAll("\\", "/");
      if (/\/shiki\/dist\/langs\.mjs$/.test(normalized)) {
        const next = pruneShikiRegistry(code, "bundledLanguagesInfo", SHIKI_LANGUAGE_IDS);
        return next ? { code: next, map: null } : null;
      }
      if (/\/shiki\/dist\/themes\.mjs$/.test(normalized)) {
        const next = pruneShikiRegistry(code, "bundledThemesInfo", SHIKI_THEME_IDS);
        return next ? { code: next, map: null } : null;
      }
      return null;
    },
  };
}

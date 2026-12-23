const MONACO_LANGUAGE_LOADERS: Record<string, () => Promise<unknown>> = {
  cpp: () => import("monaco-editor/esm/vs/basic-languages/cpp/cpp.contribution"),
  csharp: () => import("monaco-editor/esm/vs/basic-languages/csharp/csharp.contribution"),
  css: () => import("monaco-editor/esm/vs/basic-languages/css/css.contribution"),
  dockerfile: () => import("monaco-editor/esm/vs/basic-languages/dockerfile/dockerfile.contribution"),
  go: () => import("monaco-editor/esm/vs/basic-languages/go/go.contribution"),
  html: () => import("monaco-editor/esm/vs/basic-languages/html/html.contribution"),
  ini: () => import("monaco-editor/esm/vs/basic-languages/ini/ini.contribution"),
  toml: () => import("monaco-editor/esm/vs/basic-languages/ini/ini.contribution"),
  java: () => import("monaco-editor/esm/vs/basic-languages/java/java.contribution"),
  javascript: () => import("monaco-editor/esm/vs/basic-languages/javascript/javascript.contribution"),
  json: () => import("monaco-editor/esm/vs/language/json/monaco.contribution"),
  less: () => import("monaco-editor/esm/vs/basic-languages/less/less.contribution"),
  markdown: () => import("monaco-editor/esm/vs/basic-languages/markdown/markdown.contribution"),
  php: () => import("monaco-editor/esm/vs/basic-languages/php/php.contribution"),
  python: () => import("monaco-editor/esm/vs/basic-languages/python/python.contribution"),
  ruby: () => import("monaco-editor/esm/vs/basic-languages/ruby/ruby.contribution"),
  rust: () => import("monaco-editor/esm/vs/basic-languages/rust/rust.contribution"),
  scss: () => import("monaco-editor/esm/vs/basic-languages/scss/scss.contribution"),
  shell: () => import("monaco-editor/esm/vs/basic-languages/shell/shell.contribution"),
  bash: () => import("monaco-editor/esm/vs/basic-languages/shell/shell.contribution"),
  sql: () => import("monaco-editor/esm/vs/basic-languages/sql/sql.contribution"),
  typescript: () => import("monaco-editor/esm/vs/basic-languages/typescript/typescript.contribution"),
  xml: () => import("monaco-editor/esm/vs/basic-languages/xml/xml.contribution"),
  yaml: () => import("monaco-editor/esm/vs/basic-languages/yaml/yaml.contribution"),
};

const loadedMonacoLanguages = new Set<string>();

/** 按文件语言按需加载 Monaco 语法高亮贡献模块，避免初始化静态打包全部 21 种语言。 */
export function ensureMonacoLanguage(language: string): void {
  const key = language.trim().toLowerCase();
  if (!key || loadedMonacoLanguages.has(key)) return;
  const load = MONACO_LANGUAGE_LOADERS[key];
  if (!load) return;
  loadedMonacoLanguages.add(key);
  void load().catch(() => {
    loadedMonacoLanguages.delete(key);
  });
}

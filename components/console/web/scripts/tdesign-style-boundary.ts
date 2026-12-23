const emptyStyleModule = "\0fusion-tdesign-component-styles";

/** 组件自带的 css.js 会再次导入未分层 CSS；视觉统一由 styles.css 的 tdesign 层提供。 */
export function tdesignStyleBoundary() {
  return {
    name: "fusion-tdesign-style-boundary",
    enforce: "pre" as const,
    resolveId(source: string, importer?: string) {
      if (importer?.replaceAll("\\", "/").includes("/tdesign-react/") && /\/style\/css\.js$/.test(source)) return emptyStyleModule;
      return null;
    },
    load(id: string) {
      return id === emptyStyleModule ? "export {};" : null;
    },
  };
}

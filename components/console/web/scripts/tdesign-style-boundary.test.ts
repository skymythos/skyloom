import { expect, it } from "vitest";
import { tdesignStyleBoundary } from "./tdesign-style-boundary";

it("拦截组件自动加载的未分层样式，保留唯一官方分层入口", () => {
  const plugin = tdesignStyleBoundary();
  const id = plugin.resolveId("../loading/style/css.js", "/node_modules/tdesign-react/es/button/Button.js");
  expect(id).toBeTruthy();
  expect(plugin.load(id!)).toBe("export {};");
  expect(plugin.resolveId("./style/css.js", "/node_modules/tdesign-react/es/tabs/index.js")).toBe(id);
  expect(plugin.resolveId("tdesign-react/dist/tdesign.css", "/src/styles.css")).toBeNull();
  expect(plugin.resolveId("./style/css.js", "/src/another-library/index.js")).toBeNull();
  expect(plugin.resolveId("../button/Button.js", "/node_modules/tdesign-react/es/index.js")).toBeNull();
});

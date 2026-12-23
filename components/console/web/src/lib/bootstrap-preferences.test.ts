// @vitest-environment node
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { runInNewContext } from "node:vm";
import { describe, expect, it } from "vitest";

const html = readFileSync(join(process.cwd(), "index.html"), "utf8");
const script = html.match(/<script>\s*([\s\S]*?)<\/script>/)?.[1];
if (!script) throw new Error("Missing preference bootstrap script");
function initialize(environment: Record<string, unknown>) {
  // 保留属性 getter：浏览器可能在取得 Storage 对象时就拒绝访问。
  const attributes: Record<string, string> = {};
  const root = { lang: "", dataset: {} as Record<string, string>, style: { colorScheme: "" }, setAttribute: (key: string, value: string) => { attributes[key] = value; } };
  const context = Object.create(null, Object.getOwnPropertyDescriptors(environment)) as Record<string, unknown>;
  context.document = { documentElement: root };
  runInNewContext(script!, context);
  return { root, attributes };
}

describe("React 启动前的偏好初始化", () => {
  it("存储 getter 抛错仍完整设置默认语言和主题", () => {
    const { root, attributes } = initialize({ get localStorage() { throw new Error("SecurityError"); } });
    expect(root.lang).toBe("zh-CN");
    expect(root.dataset).toEqual({ theme: "light", themePreference: "system" });
    expect(root.style.colorScheme).toBe("light");
    expect(attributes["theme-mode"]).toBe("light");
  });

  it.each([undefined, () => { throw new Error("Media query unavailable"); }])("matchMedia 缺失或抛错时保留用户明确保存的主题", matchMedia => {
    const preferences: Record<string, string> = { "fusion-language": "en", "fusion-theme": "dark" };
    const { root, attributes } = initialize({ localStorage: { getItem: (key: string) => preferences[key] }, matchMedia });
    expect(root.lang).toBe("en");
    expect(root.dataset).toEqual({ theme: "dark", themePreference: "dark" });
    expect(root.style.colorScheme).toBe("dark");
    expect(attributes["theme-mode"]).toBe("dark");
  });

  it("单个偏好读取失败时继续读取其它偏好并解析系统暗色", () => {
    const { root, attributes } = initialize({ localStorage: { getItem: (key: string) => {
      if (key === "fusion-theme") throw new Error("SecurityError");
      return key === "fusion-language" ? "en" : null;
    } }, matchMedia: () => ({ matches: true }) });
    expect(root.lang).toBe("en");
    expect(root.dataset).toEqual({ theme: "dark", themePreference: "system" });
    expect(attributes["theme-mode"]).toBe("dark");
  });
});

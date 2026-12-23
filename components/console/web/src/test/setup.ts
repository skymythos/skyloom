import { vi } from "vitest";

// 常规单元用例显式跨语言调用纯函数，在目录网络边界供给同一权威文案。
// i18n-loading.test.ts 会取消此替身并重置模块，独立验证生产 fetch 的冷启动与失败语义。
vi.mock("virtual:console-i18n", async original => {
  const [runtime, { testCatalogs }] = await Promise.all([
    original<typeof import("virtual:console-i18n")>(),
    import("virtual:console-test-locales"),
  ]);
  return { ...runtime, loadLocaleCatalog: async (locale: "zh-CN" | "en") => testCatalogs[locale] };
});

if (typeof window !== "undefined") {
  const { configure } = await import("@testing-library/react");
  configure({ asyncUtilTimeout: 4000 });
}

if (typeof HTMLElement !== "undefined" && !HTMLElement.prototype.hasPointerCapture) {
  HTMLElement.prototype.hasPointerCapture = () => false;
}

if (typeof HTMLElement !== "undefined" && !HTMLElement.prototype.setPointerCapture) {
  HTMLElement.prototype.setPointerCapture = () => undefined;
}

if (typeof HTMLElement !== "undefined" && !HTMLElement.prototype.releasePointerCapture) {
  HTMLElement.prototype.releasePointerCapture = () => undefined;
}

if (typeof HTMLElement !== "undefined" && !HTMLElement.prototype.scrollIntoView) {
  HTMLElement.prototype.scrollIntoView = () => undefined;
}

if (typeof window !== "undefined" && typeof ResizeObserver === "undefined") {
  globalThis.ResizeObserver = class ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
}

if (typeof window !== "undefined" && typeof window.matchMedia !== "function") {
  window.matchMedia = (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => undefined,
    removeListener: () => undefined,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    dispatchEvent: () => false,
  });
}

if (typeof window !== "undefined") {
  class MemoryStorage implements Storage {
    private readonly values = new Map<string, string>();

    get length() {
      return this.values.size;
    }

    clear() {
      this.values.clear();
    }

    getItem(key: string) {
      return this.values.get(key) ?? null;
    }

    key(index: number) {
      return [...this.values.keys()][index] ?? null;
    }

    removeItem(key: string) {
      this.values.delete(key);
    }

    setItem(key: string, value: string) {
      this.values.set(key, value);
    }
  }

  const localStorage = new MemoryStorage();
  Object.defineProperty(window, "localStorage", { configurable: true, value: localStorage });
  Object.defineProperty(globalThis, "localStorage", { configurable: true, value: localStorage });
}

// jsdom 未实现编辑宿主继承与 Range 几何；Slate 使用浏览器的这些标准接口。
if (typeof HTMLElement !== "undefined" && !("isContentEditable" in HTMLElement.prototype)) {
  Object.defineProperty(HTMLElement.prototype, "isContentEditable", { configurable: true, get() { return this.closest('[contenteditable]')?.getAttribute("contenteditable") === "true"; } });
}
if (typeof Range !== "undefined" && !Range.prototype.getBoundingClientRect) {
  Range.prototype.getBoundingClientRect = () => new DOMRect();
  Range.prototype.getClientRects = () => Object.assign([], { item: () => null });
}
if (typeof InputEvent !== "undefined" && !InputEvent.prototype.getTargetRanges) {
  InputEvent.prototype.getTargetRanges = () => [];
}
if (typeof HTMLCanvasElement !== "undefined") {
  HTMLCanvasElement.prototype.getContext = (() => ({
    setTransform: () => undefined,
    clearRect: () => undefined,
    beginPath: () => undefined,
    arc: () => undefined,
    fill: () => undefined,
    fillStyle: "",
  })) as unknown as HTMLCanvasElement["getContext"];
}
// 单元测试覆盖显式跨语言的纯函数；真实入口只由 i18n 预载当前语言。
const { prepareLocale } = await import("../lib/i18n");
await Promise.all([prepareLocale("zh-CN"), prepareLocale("en")]);

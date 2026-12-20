// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { readBrowserStorage, writeBrowserStorage } from "./browser-storage";

afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); localStorage.clear(); sessionStorage.clear(); });

describe.each(["localStorage", "sessionStorage"] as const)("%s 防御访问", storage => {
  it("读取、保存与删除使用原存储，并返回持久化结果", () => {
    expect(writeBrowserStorage(storage, "draft", "keep")).toBe(true);
    expect(readBrowserStorage(storage, "draft")).toBe("keep");
    expect(writeBrowserStorage(storage, "draft", null)).toBe(true);
    expect(readBrowserStorage(storage, "draft")).toBeNull();
  });

  it("Storage 属性 getter 拒绝访问时仍可降级", () => {
    vi.spyOn(window, storage, "get").mockImplementation(() => { throw new DOMException("Denied", "SecurityError"); });
    expect(readBrowserStorage(storage, "draft")).toBeNull();
    expect(writeBrowserStorage(storage, "draft", "keep")).toBe(false);
    expect(writeBrowserStorage(storage, "draft", null)).toBe(false);
  });

  it("getItem、setItem、removeItem 分别失败时不向调用方抛错", () => {
    vi.spyOn(Object.getPrototypeOf(window[storage]), "getItem").mockImplementation(() => { throw new DOMException("Denied", "SecurityError"); });
    vi.spyOn(Object.getPrototypeOf(window[storage]), "setItem").mockImplementation(() => { throw new DOMException("Full", "QuotaExceededError"); });
    vi.spyOn(Object.getPrototypeOf(window[storage]), "removeItem").mockImplementation(() => { throw new DOMException("Denied", "SecurityError"); });
    expect(readBrowserStorage(storage, "draft")).toBeNull();
    expect(writeBrowserStorage(storage, "draft", "keep")).toBe(false);
    expect(writeBrowserStorage(storage, "draft", null)).toBe(false);
  });
});

it("没有浏览器环境时返回不可持久化而非抛错", () => {
  vi.stubGlobal("window", undefined);
  expect(readBrowserStorage("localStorage", "draft")).toBeNull();
  expect(writeBrowserStorage("sessionStorage", "draft", "keep")).toBe(false);
});

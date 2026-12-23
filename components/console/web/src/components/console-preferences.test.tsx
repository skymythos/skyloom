// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";

function Probe() {
  const preferences = useConsolePreferences();
  return <>
    <output aria-label="language">{preferences.language}</output>
    <button type="button" onClick={() => preferences.setLanguage("en")}>English</button>
    <button type="button" onClick={() => preferences.toggleLanguage()}>Toggle language</button>
    <button type="button" onClick={() => preferences.toggleTheme()}>Toggle theme</button>
    <output aria-label="theme">{preferences.theme}</output>
    <output aria-label="resolved theme">{preferences.resolvedTheme}</output>
    <button type="button" onClick={() => preferences.setTheme("system")}>Auto</button>
    <button type="button" onClick={() => preferences.setTheme("dark")}>Dark</button>
    <output aria-label="composer predictions">{String(preferences.composerPredictionsEnabled)}</output>
    <button type="button" onClick={() => preferences.setComposerPredictionsEnabled(false)}>Disable predictions</button>
    <button type="button" onClick={() => preferences.setComposerPredictionsEnabled(true)}>Enable predictions</button>
  </>;
}

describe("ConsolePreferencesProvider", () => {
  let dark = false;
  let notifySystemTheme: (() => void) | undefined;

  beforeEach(() => {
    window.localStorage.clear();
    dark = false;
    notifySystemTheme = undefined;
    vi.stubGlobal("matchMedia", vi.fn().mockImplementation(() => ({
      get matches() { return dark; },
      addEventListener: (_name: string, listener: () => void) => { notifySystemTheme = listener; },
      removeEventListener: vi.fn(),
    })));
  });

  afterEach(() => { cleanup(); vi.unstubAllGlobals(); delete document.documentElement.dataset.theme; delete document.documentElement.dataset.themePreference; });

  it("禁用存储对象访问时仍正常挂载，全部偏好操作保留在内存", () => {
    const original = Object.getOwnPropertyDescriptor(window, "localStorage")!;
    Object.defineProperty(window, "localStorage", { configurable: true, get: () => { throw new DOMException("Storage blocked", "SecurityError"); } });
    try {
      render(<ConsolePreferencesProvider><Probe /></ConsolePreferencesProvider>);
      expect(screen.getByLabelText("language").textContent).toBe("zh-CN");
      fireEvent.click(screen.getByRole("button", { name: "English" }));
      expect(document.documentElement.lang).toBe("en");
      fireEvent.click(screen.getByRole("button", { name: "Toggle language" }));
      expect(document.documentElement.lang).toBe("zh-CN");
      fireEvent.click(screen.getByRole("button", { name: "Dark" }));
      expect(document.documentElement.dataset.theme).toBe("dark");
      fireEvent.click(screen.getByRole("button", { name: "Toggle theme" }));
      expect(document.documentElement.dataset.themePreference).toBe("system");
      fireEvent.click(screen.getByRole("button", { name: "Disable predictions" }));
      expect(screen.getByLabelText("composer predictions").textContent).toBe("false");
    } finally { Object.defineProperty(window, "localStorage", original); }
  });

  it("存储已满不阻止主题更新，读取异常或系统外观不可用回退默认值", () => {
    const read = vi.spyOn(window.localStorage, "getItem").mockImplementation(() => { throw new DOMException("blocked", "SecurityError"); });
    const write = vi.spyOn(window.localStorage, "setItem").mockImplementation(() => { throw new DOMException("full", "QuotaExceededError"); });
    vi.stubGlobal("matchMedia", () => { throw new Error("unavailable"); });
    try {
      render(<ConsolePreferencesProvider><Probe /></ConsolePreferencesProvider>);
      expect(screen.getByLabelText("resolved theme").textContent).toBe("light");
      fireEvent.click(screen.getByRole("button", { name: "Dark" }));
      expect(document.documentElement.dataset.theme).toBe("dark");
    } finally { read.mockRestore(); write.mockRestore(); }
  });

  it("stores auto as an explicit preference and follows later system changes", () => {
    render(<ConsolePreferencesProvider><Probe /></ConsolePreferencesProvider>);
    expect(screen.getByLabelText("theme").textContent).toBe("system");
    expect(screen.getByLabelText("resolved theme").textContent).toBe("light");
    expect(document.documentElement.dataset.themePreference).toBe("system");
    expect(document.documentElement.dataset.theme).toBe("light");

    act(() => { dark = true; notifySystemTheme?.(); });
    expect(screen.getByLabelText("resolved theme").textContent).toBe("dark");
    expect(document.documentElement.dataset.theme).toBe("dark");
  });

  it("persists explicit and auto choices without conflating them with the resolved theme", () => {
    dark = true;
    render(<ConsolePreferencesProvider><Probe /></ConsolePreferencesProvider>);
    fireEvent.click(screen.getByRole("button", { name: "Dark" }));
    expect(window.localStorage.getItem("fusion-theme")).toBe("dark");
    fireEvent.click(screen.getByRole("button", { name: "Auto" }));
    expect(window.localStorage.getItem("fusion-theme")).toBe("system");
    expect(screen.getByLabelText("theme").textContent).toBe("system");
    expect(screen.getByLabelText("resolved theme").textContent).toBe("dark");
  });

  it("defaults predictions on and preserves a disabled choice after remounting", () => {
    const first = render(<ConsolePreferencesProvider><Probe /></ConsolePreferencesProvider>);
    expect(screen.getByLabelText("composer predictions").textContent).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: "Disable predictions" }));
    expect(window.localStorage.getItem("fusion-composer-predictions")).toBe("false");
    first.unmount();
    render(<ConsolePreferencesProvider><Probe /></ConsolePreferencesProvider>);
    expect(screen.getByLabelText("composer predictions").textContent).toBe("false");
    fireEvent.click(screen.getByRole("button", { name: "Enable predictions" }));
    expect(window.localStorage.getItem("fusion-composer-predictions")).toBe("true");
  });

  it.each(["true", "false", "invalid"])("restores prediction preference %s with an enabled default", stored => {
    window.localStorage.setItem("fusion-composer-predictions", stored);
    render(<ConsolePreferencesProvider><Probe /></ConsolePreferencesProvider>);
    expect(screen.getByLabelText("composer predictions").textContent).toBe(String(stored !== "false"));
  });

  it("syncs prediction changes from other tabs and resets to the default after storage is cleared", () => {
    render(<ConsolePreferencesProvider><Probe /></ConsolePreferencesProvider>);
    window.localStorage.setItem("fusion-composer-predictions", "false");
    act(() => window.dispatchEvent(new StorageEvent("storage", { key: "unrelated" })));
    expect(screen.getByLabelText("composer predictions").textContent).toBe("true");
    act(() => window.dispatchEvent(new StorageEvent("storage", { key: "fusion-composer-predictions", newValue: "false" })));
    expect(screen.getByLabelText("composer predictions").textContent).toBe("false");
    window.localStorage.clear();
    act(() => window.dispatchEvent(new StorageEvent("storage", { key: null })));
    expect(screen.getByLabelText("composer predictions").textContent).toBe("true");
  });
});

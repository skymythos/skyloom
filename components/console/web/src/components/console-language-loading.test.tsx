// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";
import { useI18n } from "./use-i18n";

const loading = vi.hoisted(() => ({ ready: new Set(["zh-CN"]), resolve: () => {}, reject: (_error: Error) => {} }));
vi.mock("../lib/i18n", async original => ({
  ...await original<typeof import("../lib/i18n")>(),
  isLocaleReady: (locale: string) => loading.ready.has(locale),
  prepareLocale: (locale: string) => new Promise<void>((resolve, reject) => {
    loading.resolve = () => { loading.ready.add(locale); resolve(); }; loading.reject = reject;
  }),
}));

function Probe() {
  const { language, setLanguage } = useConsolePreferences();
  const { t } = useI18n();
  return <><input aria-label="draft" defaultValue="unsaved" /><output aria-label="language">{language}</output><p>{t("common.save")}</p><button onClick={() => setLanguage("en")}>English</button><button onClick={() => setLanguage("zh-CN")}>Chinese</button></>;
}
beforeEach(() => { localStorage.clear(); loading.ready = new Set(["zh-CN"]); document.documentElement.lang = "zh-CN"; });
afterEach(cleanup);
const mount = () => render(<ConsolePreferencesProvider><Probe /></ConsolePreferencesProvider>);

it("目标目录就绪前保留整页原语言、草稿节点与焦点，再一次切换", async () => {
  mount();
  const input = screen.getByRole("textbox"); input.focus();
  fireEvent.click(screen.getByText("English"));
  expect(screen.getByLabelText("language").textContent).toBe("zh-CN");
  expect(screen.getByText("保存设置")).toBeTruthy();
  expect(document.activeElement).toBe(input);
  await act(async () => { loading.resolve(); });
  expect(screen.getByLabelText("language").textContent).toBe("en");
  expect(screen.getByText("Save settings")).toBeTruthy();
  expect(screen.getByRole("textbox")).toBe(input);
  expect(document.activeElement).toBe(input);
  expect(localStorage.getItem("fusion-language")).toBe("en");
});

it("失败不更改语言，原位置重试；晚到的旧请求不覆盖较新的选择", async () => {
  mount();
  fireEvent.click(screen.getByText("English"));
  await act(async () => { loading.reject(new Error("offline")); });
  expect(screen.getByRole("alert")).toBeTruthy();
  expect(document.documentElement.lang).toBe("zh-CN");
  fireEvent.click(screen.getByRole("button", { name: "重试" }));
  fireEvent.click(screen.getByText("Chinese"));
  await act(async () => { loading.resolve(); });
  expect(screen.getByLabelText("language").textContent).toBe("zh-CN");
  expect(screen.queryByRole("alert")).toBeNull();
});

it("跨标签的语言偏好同样等待目录，且不清空输入", async () => {
  mount();
  const input = screen.getByRole("textbox"); input.focus();
  act(() => { window.dispatchEvent(new StorageEvent("storage", { key: "fusion-language", newValue: "en" })); });
  expect(screen.getByLabelText("language").textContent).toBe("zh-CN");
  await act(async () => { loading.resolve(); });
  expect(screen.getByLabelText("language").textContent).toBe("en");
  expect(screen.getByRole("textbox")).toBe(input);
  expect(document.activeElement).toBe(input);
});

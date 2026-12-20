// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import { ConsolePreferencesProvider, useConsolePreferences } from "../components/console-preferences";
import { CatalogPagination } from "../components/catalog-pagination";
import { translate } from "../lib/i18n";
import { LoginPage } from "./login-page";
let setLanguage: ReturnType<typeof useConsolePreferences>["setLanguage"];
function LanguageProbe() { setLanguage = useConsolePreferences().setLanguage; return null; }
afterEach(() => { cleanup(); vi.unstubAllGlobals(); localStorage.clear(); });
it("登录失败后切换语言会重译错误，并保留凭据草稿和输入焦点", async () => {
  localStorage.setItem("fusion-language", "zh-CN");
  vi.stubGlobal("fetch", vi.fn(async (_url: string, init?: RequestInit) => init?.method === "POST" ? { ok: false, status: 401 } : { ok: true, json: async () => ({ available: false }) }));
  render(<ConsolePreferencesProvider><LanguageProbe /><QueryClientProvider client={new QueryClient()}><MemoryRouter><LoginPage /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  const email = await screen.findByLabelText("邮箱"); const password = screen.getByLabelText("密码");
  fireEvent.change(email, { target: { value: "member@example.com" } }); fireEvent.change(password, { target: { value: "draft-secret" } });
  fireEvent.submit(email.closest("form")!);
  expect(await screen.findByText("邮箱或密码错误，或者账户当前不可用。")).toBeTruthy();
  password.focus(); act(() => setLanguage("en"));
  expect(screen.getByText("The email or password is incorrect, or the account is unavailable.")).toBeTruthy();
  expect((email as HTMLInputElement).value).toBe("member@example.com"); expect((password as HTMLInputElement).value).toBe("draft-secret"); expect(document.activeElement).toBe(password);
  act(() => setLanguage("zh-CN")); expect(screen.getByText("邮箱或密码错误，或者账户当前不可用。")).toBeTruthy();
});
it("英文分页使用单复数并保持当前页和下一页交互", () => {
  localStorage.setItem("fusion-language", "en"); const changePage = vi.fn();
  render(<ConsolePreferencesProvider><CatalogPagination total={1} page={1} pageSize={5} onPageChange={changePage} onPageSizeChange={() => undefined} /></ConsolePreferencesProvider>);
  expect(screen.getByText("1 item · 1–1")).toBeTruthy(); expect(screen.getByRole("button", { name: "Next page" }).hasAttribute("disabled")).toBe(true);
  expect(translate("en", "settings.embedding.detectedDimensions", { count: 2 })).toBe("Detected the vector dimensions for 2 models");
  expect(translate("zh-CN", "catalog.pagination.summary", { count: 2048, start: 1, end: 5 })).toBe("共 2,048 条 · 1–5 条");
});

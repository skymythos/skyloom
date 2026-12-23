// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { prepareLocale } from "../lib/i18n";
import { ConsolePreferencesProvider } from "./console-preferences";
import { ShellRailAccountMenu } from "./shell-rail-account-menu";
import { TooltipProvider } from "./ui/tooltip";

function renderMenu() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <ConsolePreferencesProvider>
          <TooltipProvider>
            <ShellRailAccountMenu
              expanded
              activeTab="chat"
              identity={{ userId: "user-1", displayName: "Tester", email: "tester@example.com", isAdmin: false, platformRole: "member", workspaceMemberships: [] }}
              initials="T"
              displayRole="Member"
              logoutPending={false}
              logoutError={false}
              onLogout={() => {}}
              notices={[]}
            />
          </TooltipProvider>
        </ConsolePreferencesProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("ShellRailAccountMenu documentation link", () => {
  beforeAll(async () => {
    await prepareLocale("zh-CN");
    await prepareLocale("en");
  });

  beforeEach(() => {
    window.localStorage.clear();
  });

  afterEach(() => {
    cleanup();
  });

  it("links to Chinese official docs by default (zh-CN)", async () => {
    window.localStorage.setItem("fusion-language", "zh-CN");
    const user = userEvent.setup();
    renderMenu();
    await user.click(screen.getByRole("button", { name: /Tester/i }));
    const link = await screen.findByRole("menuitem", { name: "官方文档" });
    expect(link.getAttribute("href")).toBe("https://skymythos.ai/zh/docs/");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
  });

  it("links to English official docs when language is en", async () => {
    window.localStorage.setItem("fusion-language", "en");
    const user = userEvent.setup();
    renderMenu();
    await user.click(screen.getByRole("button", { name: /Tester/i }));
    const link = await screen.findByRole("menuitem", { name: "Documentation" });
    expect(link.getAttribute("href")).toBe("https://skymythos.ai/docs/");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
  });
});

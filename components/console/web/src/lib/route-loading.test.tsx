// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { Suspense } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { lazyRoute, routeLoadingStore } from "./route-loading";

const loadedModules = vi.hoisted(() => new Set<string>());

vi.mock("../components/product-shell", () => {
  loadedModules.add("product-shell");
  return { ProductShell: () => null };
});
vi.mock("../components/account-shell", () => {
  loadedModules.add("account-shell");
  return { AccountShell: () => null };
});
vi.mock("../pages/account-profile-page", () => {
  loadedModules.add("account-profile-page");
  return { AccountProfilePage: () => null };
});
vi.mock("../pages/account-preferences-page", () => {
  loadedModules.add("account-preferences-page");
  return { AccountPreferencesPage: () => null };
});
vi.mock("../pages/onboarding-page", () => {
  loadedModules.add("onboarding-page");
  return { OnboardingPage: () => null };
});
vi.mock("../pages/workspace-chat-page", () => {
  loadedModules.add("workspace-chat-page");
  return { WorkspaceChatPage: () => null };
});
vi.mock("../pages/mcp-create-page", () => {
  loadedModules.add("mcp-create-page");
  return { MCPCreatePage: () => null };
});

import { preloadMatchedRouteModules } from "../app";

afterEach(() => {
  cleanup();
});

describe("lazyRoute", () => {
  it("deduplicates concurrent preload calls without tracking route loading state", async () => {
    let resolveLoader!: (value: { default: () => null }) => void;
    const loader = vi.fn(() => new Promise<{ default: () => null }>((resolve) => {
      resolveLoader = resolve;
    }));
    const Route = lazyRoute(loader);

    const first = Route.preload();
    const second = Route.preload();
    expect(loader).toHaveBeenCalledTimes(1);
    expect(routeLoadingStore.snapshot()).toBe(0);

    resolveLoader({ default: () => null });
    await Promise.all([first, second]);

    render(
      <Suspense fallback={<span>loading</span>}>
        <Route />
      </Suspense>,
    );
    await Promise.resolve();
    expect(loader).toHaveBeenCalledTimes(1);
  });

  it("clears failed preload cache so a subsequent load retries cleanly", async () => {
    const Recovered = () => <span>recovered</span>;
    const loader = vi.fn<() => Promise<{ default: typeof Recovered }>>()
      .mockRejectedValueOnce(new Error("chunk network error"))
      .mockResolvedValueOnce({ default: Recovered });
    const Route = lazyRoute(loader);

    await expect(Route.preload()).resolves.toBeUndefined();
    expect(loader).toHaveBeenCalledTimes(1);
    expect(routeLoadingStore.snapshot()).toBe(0);

    render(
      <Suspense fallback={<span>loading</span>}>
        <Route />
      </Suspense>,
    );
    expect(await screen.findByText("recovered")).toBeTruthy();
    expect(loader).toHaveBeenCalledTimes(2);
  });
});

describe("preloadMatchedRouteModules", () => {
  it("preloads workspace chat route modules", async () => {
    expect(preloadMatchedRouteModules("/w/ws/chat", "")).toBe(2);
    await vi.waitFor(() => {
      expect(loadedModules.has("product-shell")).toBe(true);
      expect(loadedModules.has("workspace-chat-page")).toBe(true);
    });
  });

  it("matches key entry, account, onboarding, marketplace, and unknown routes", async () => {
    expect(preloadMatchedRouteModules("/")).toBe(2);
    expect(preloadMatchedRouteModules("/account/profile")).toBe(2);
    expect(preloadMatchedRouteModules("/account/preferences")).toBe(2);
    expect(preloadMatchedRouteModules("/w/ws/onboarding")).toBe(1);
    expect(preloadMatchedRouteModules("/w/ws/marketplace/mcps/new")).toBe(2);
    expect(preloadMatchedRouteModules("/unknown/not-a-route")).toBe(0);

    await vi.waitFor(() => {
      expect(loadedModules.has("account-shell")).toBe(true);
      expect(loadedModules.has("account-profile-page")).toBe(true);
      expect(loadedModules.has("account-preferences-page")).toBe(true);
      expect(loadedModules.has("onboarding-page")).toBe(true);
      expect(loadedModules.has("mcp-create-page")).toBe(true);
    });
  });
});

import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";
import { createBrowserRouter, RouterProvider } from "react-router-dom";
import { App, preloadMatchedRouteModules } from "./app";
import { ConsoleErrorBoundary, ConsoleErrorFallback } from "./components/console-error-boundary";
import { SettingsDraftNavigationProvider } from "./components/settings-draft-navigation";
import { AUTH_ME_QUERY_KEY, getCurrentIdentity, getOnboardingState, onboardingKey } from "./lib/auth-api";
import { startConsoleVersionGuard } from "./lib/console-version";
import { createQueryClient } from "./lib/query-feedback";

const AUTH_BOOT_SKIP_PATH = /^(?:\/login(?:\/|$)|\/auth\/|\/oauth\/|\/o\/[^/]+\/login(?:\/|$)|\/invite\/)/;

const queryClient = createQueryClient();
if (typeof window !== "undefined") {
  preloadMatchedRouteModules(window.location.pathname, window.location.search);
  if (!AUTH_BOOT_SKIP_PATH.test(window.location.pathname)) {
    void queryClient.prefetchQuery({
      queryKey: AUTH_ME_QUERY_KEY,
      queryFn: getCurrentIdentity,
      retry: false,
      staleTime: 60_000,
    }).then(() => {
      const identity = queryClient.getQueryData<{ userId?: string }>(AUTH_ME_QUERY_KEY);
      if (identity?.userId) {
        void queryClient.prefetchQuery({
          queryKey: onboardingKey(identity.userId),
          queryFn: getOnboardingState,
          retry: false,
          staleTime: 60_000,
        });
      }
    }).catch(() => undefined);
  }
}
const router = createBrowserRouter([{ path: "*", element: <SettingsDraftNavigationProvider><App /></SettingsDraftNavigationProvider>, errorElement: <ConsoleErrorFallback level="application" /> }]);

startConsoleVersionGuard();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ConsoleErrorBoundary level="application"><QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider></ConsoleErrorBoundary>
  </StrictMode>,
);

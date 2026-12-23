import { bootMessages } from "virtual:console-boot-catalog";
import "./fonts.css";
// 层序必须最先声明：base(preflight) < tdesign < utilities，见 layers.css 注释。
import "./layers.css";
import "./styles.css";

const AUTH_BOOT_SKIP_PATH = /^(?:\/login(?:\/|$)|\/auth\/|\/oauth\/|\/o\/[^/]+\/login(?:\/|$)|\/invite\/)/;
if (!AUTH_BOOT_SKIP_PATH.test(window.location.pathname)) {
  const store = (globalThis as { __FUSION_BOOT_FETCH__?: Record<string, Promise<Response>> });
  (store.__FUSION_BOOT_FETCH__ ??= {})["auth.me"] ??= fetch("/api/v1/auth/me", {
    method: "GET",
    headers: { Accept: "application/json" },
  });
}

const root = document.getElementById("root")!;
const language = document.documentElement.lang === "en" ? "en" : "zh-CN";
const copy = bootMessages[language];
const state = document.createElement("div");
state.className = "grid min-h-dvh place-content-center justify-items-center gap-4 bg-background p-6 text-sm text-muted-foreground";
state.setAttribute("role", "status");
state.textContent = copy.loading;
root.append(state);
void import("./bootstrap").catch(() => {
  state.setAttribute("role", "alert");
  state.textContent = copy.failed;
  const retry = document.createElement("button");
  retry.type = "button";
  retry.className = "t-button t-button--theme-primary t-button--variant-base rounded-lg px-4 py-2 focus-visible:ring-2 focus-visible:ring-ring";
  retry.textContent = copy.retry;
  retry.addEventListener("click", () => window.location.reload());
  state.append(retry);
});

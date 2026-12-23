import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { readBrowserStorage, writeBrowserStorage } from "../lib/browser-storage";
import { initialLanguage, isLocaleReady, prepareLocale, readInitialLanguage, translate } from "../lib/i18n";
import type { ChatDetailMode } from "../lib/types";
import { Button } from "./ui/button";

export type ConsoleLanguage = "zh-CN" | "en";
export type ConsoleTheme = "light" | "dark" | "system";
export type ResolvedConsoleTheme = Exclude<ConsoleTheme, "system">;
export type { ChatDetailMode };
const composerPredictionPreferenceKey = "fusion-composer-predictions";
const chatDetailModePreferenceKey = "fusion-chat-detail-mode";

type ConsolePreferences = {
  language: ConsoleLanguage;
  theme: ConsoleTheme;
  resolvedTheme: ResolvedConsoleTheme;
  chatDetailMode: ChatDetailMode;
  composerPredictionsEnabled: boolean;
  setComposerPredictionsEnabled: (enabled: boolean) => void;
  setChatDetailMode: (mode: ChatDetailMode) => void;
  setLanguage: (language: ConsoleLanguage) => void;
  toggleLanguage: () => void;
  setTheme: (theme: ConsoleTheme) => void;
  toggleTheme: () => void;
};

const fallbackPreferences: ConsolePreferences = {
  language: "zh-CN",
  theme: "light",
  resolvedTheme: "light",
  chatDetailMode: "verbose",
  composerPredictionsEnabled: true,
  setComposerPredictionsEnabled: () => undefined,
  setChatDetailMode: () => undefined,
  setLanguage: () => undefined,
  toggleLanguage: () => undefined,
  setTheme: () => undefined,
  toggleTheme: () => undefined,
};

const ConsolePreferencesContext = createContext<ConsolePreferences>(fallbackPreferences);

export function ConsolePreferencesProvider({ children }: { children: ReactNode }) {
  const [language, setLanguageState] = useState<ConsoleLanguage>(() => readLanguage());
  const languageGeneration = useRef(0);
  const [languageRequest, setLanguageRequest] = useState<{ language: ConsoleLanguage; failed: boolean }>();
  const setLanguage = useCallback((next: ConsoleLanguage) => {
    const generation = ++languageGeneration.current;
    const commit = () => {
      if (generation !== languageGeneration.current) return;
      setLanguageState(next);
      writeBrowserStorage("localStorage", "fusion-language", next);
      setLanguageRequest(undefined);
    };
    if (isLocaleReady(next)) { commit(); return; }
    setLanguageRequest({ language: next, failed: false });
    void prepareLocale(next).then(commit).catch(() => {
      if (generation === languageGeneration.current) setLanguageRequest({ language: next, failed: true });
    });
  }, []);
  useEffect(() => {
    setLanguage(readInitialLanguage());
    const update = (event: StorageEvent) => {
      if (event.key === "fusion-language") setLanguage(event.newValue === "en" ? "en" : "zh-CN");
    };
    window.addEventListener("storage", update);
    return () => { languageGeneration.current++; window.removeEventListener("storage", update); };
  }, [setLanguage]);
  const [theme, setThemeState] = useState<ConsoleTheme>(() => readTheme());
  const [systemTheme, setSystemTheme] = useState<ResolvedConsoleTheme>(() => readSystemTheme());
  const [chatDetailMode, setChatDetailModeState] = useState<ChatDetailMode>(() => readChatDetailMode());
  const [composerPredictionsEnabled, setComposerPredictionsEnabledState] = useState(() => readBrowserStorage("localStorage", composerPredictionPreferenceKey) !== "false");
  const resolvedTheme = theme === "system" ? systemTheme : theme;

  useEffect(() => {
    // 原生 storage 事件只发给其他页面；读取同一浏览器偏好，让已打开的聊天同步取消预测与信息模式。
    const update = (event: StorageEvent) => {
      if (event.key === composerPredictionPreferenceKey || event.key === null) {
        setComposerPredictionsEnabledState(readBrowserStorage("localStorage", composerPredictionPreferenceKey) !== "false");
      }
      if (event.key === chatDetailModePreferenceKey || event.key === null) {
        setChatDetailModeState(readChatDetailMode());
      }
    };
    window.addEventListener("storage", update);
    return () => window.removeEventListener("storage", update);
  }, []);

  useEffect(() => {
    document.documentElement.dataset.theme = resolvedTheme;
    document.documentElement.dataset.themePreference = theme;
    // TDesign 只认根节点上的 theme-mode 属性（:root[theme-mode="dark"]）。与 data-theme 在同一次
    // 主题更新里写入，避免两个偏好源独立变化；写在 document 根上，body 下的 TDesign Portal 才能继承。
    document.documentElement.setAttribute("theme-mode", resolvedTheme);
    document.documentElement.style.colorScheme = resolvedTheme;
  }, [resolvedTheme, theme]);

  useEffect(() => {
    document.documentElement.lang = language;
  }, [language]);

  useEffect(() => {
    document.documentElement.dataset.chatDetailMode = chatDetailMode;
  }, [chatDetailMode]);

  useEffect(() => {
    if (theme !== "system") return undefined;
    const media = systemThemeMedia();
    if (!media) return undefined;
    const update = () => setSystemTheme(media.matches ? "dark" : "light");
    media.addEventListener?.("change", update);
    return () => media.removeEventListener?.("change", update);
  }, [theme]);

  const setChatDetailMode = useCallback((next: ChatDetailMode) => {
    setChatDetailModeState(next);
    writeBrowserStorage("localStorage", chatDetailModePreferenceKey, next);
  }, []);

  const value = useMemo<ConsolePreferences>(() => ({
    language,
    theme,
    resolvedTheme,
    chatDetailMode,
    composerPredictionsEnabled,
    setComposerPredictionsEnabled: (enabled) => {
      setComposerPredictionsEnabledState(enabled);
      writeBrowserStorage("localStorage", composerPredictionPreferenceKey, String(enabled));
    },
    setChatDetailMode,
    setLanguage,
    toggleLanguage: () => {
      const next = language === "zh-CN" ? "en" : "zh-CN";
      setLanguage(next);
    },
    setTheme: (next) => {
      setThemeState(next);
      writeBrowserStorage("localStorage", "fusion-theme", next);
    },
    toggleTheme: () => {
      const next: ConsoleTheme = theme === "light" ? "dark" : theme === "dark" ? "system" : "light";
      setThemeState(next);
      writeBrowserStorage("localStorage", "fusion-theme", next);
    },
  }), [chatDetailMode, composerPredictionsEnabled, language, resolvedTheme, setChatDetailMode, setLanguage, theme]);

  return <ConsolePreferencesContext.Provider value={value}>{children}{languageRequest && <div className="fixed right-4 bottom-4 z-150 flex items-center gap-3 rounded-xl border border-border bg-background px-4 py-3 text-sm shadow-popover" role={languageRequest.failed ? "alert" : "status"}>
    {translate(language, languageRequest.failed ? "language.loadFailed" : "language.loading")}
    {languageRequest.failed && <Button type="button" variant="outline" size="sm" onClick={() => setLanguage(languageRequest.language)}>{translate(language, "common.retry")}</Button>}
  </div>}</ConsolePreferencesContext.Provider>;
}

export function useConsolePreferences() {
  return useContext(ConsolePreferencesContext);
}

function readLanguage(): ConsoleLanguage {
  const preferred = readInitialLanguage();
  return isLocaleReady(preferred) ? preferred : initialLanguage;
}

function readTheme(): ConsoleTheme {
  if (typeof window === "undefined") return "system";
  const stored = readBrowserStorage("localStorage", "fusion-theme");
  return stored === "light" || stored === "dark" || stored === "system" ? stored : "system";
}

function readChatDetailMode(): ChatDetailMode {
  if (typeof window === "undefined") return "verbose";
  const stored = readBrowserStorage("localStorage", chatDetailModePreferenceKey);
  return stored === "default" ? "default" : "verbose";
}

function readSystemTheme(): ResolvedConsoleTheme {
  return systemThemeMedia()?.matches ? "dark" : "light";
}

function systemThemeMedia(): MediaQueryList | undefined {
  try {
    return typeof window !== "undefined" && typeof window.matchMedia === "function" ? window.matchMedia("(prefers-color-scheme: dark)") : undefined;
  } catch { return undefined; }
}

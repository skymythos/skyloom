import type { ReactNode } from "react";
import { Languages, Monitor, Moon, Sun } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { cn } from "../lib/utils";
import type { AccountProfile } from "../lib/types";
import { useConsolePreferences, type ConsoleLanguage, type ConsoleTheme } from "./console-preferences";
import { useSaveAccountLanguage } from "./use-save-account-language";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";

function RailHint({ enabled, label, children }: { enabled: boolean; label: string; children: ReactNode }) {
  if (!enabled) return <>{children}</>;
  return <TooltipProvider delayDuration={250}><Tooltip><TooltipTrigger asChild>{children}</TooltipTrigger><TooltipContent side="right" sideOffset={8}>{label}</TooltipContent></Tooltip></TooltipProvider>;
}

/** 控制台语言与外观主题切换入口，支持顶栏图标组和左侧主导航栏两种排版。 */
export function ShellHeaderPreferences({ layout = "header", expanded = false }: { layout?: "header" | "rail"; expanded?: boolean } = {}) {
  const { t } = useI18n();
  const { language, theme, setTheme } = useConsolePreferences();
  const saveLanguage = useSaveAccountLanguage();
  const client = useQueryClient();
  const profile = client.getQueryData<AccountProfile>(["account", "profile"]);
  const ThemeIcon = theme === "light" ? Sun : theme === "dark" ? Moon : Monitor;
  const isRail = layout === "rail";
  const side = isRail ? "right" : "bottom";
  const align = "end";
  const languageTitle = `${t("language.label")} · ${t(language === "en" ? "language.en" : "language.zhCN")}`;
  const themeTitle = `${t("theme.label")} · ${t(`theme.${theme}`)}`;
  const railItemClass = expanded ? "h-9 w-full justify-start gap-2.5 px-2.5 text-sm font-medium text-console-secondary hover:bg-surface-hover hover:text-foreground" : "mx-auto size-9 min-h-9 text-console-secondary hover:bg-surface-hover hover:text-foreground";
  return <>
    <DropdownMenu modal={false}>
      <RailHint enabled={isRail && !expanded} label={languageTitle}>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size={!isRail || !expanded ? "icon" : "default"} className={cn(isRail && railItemClass)} aria-label={t("language.label")} title={isRail ? undefined : languageTitle}>
            <Languages aria-hidden="true" />
            {isRail && expanded && <span className="min-w-0 flex-1 truncate text-left">{t(language === "en" ? "language.en" : "language.zhCN")}</span>}
          </Button>
        </DropdownMenuTrigger>
      </RailHint>
      <DropdownMenuContent side={side} align={align} sideOffset={8} aria-label={t("language.label")}>
        <DropdownMenuLabel>{t("language.label")}</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={language} onValueChange={value => { if (value !== language) saveLanguage.mutate(value as ConsoleLanguage); }}>
          {(["zh-CN", "en"] as const).map(value => <DropdownMenuRadioItem key={value} value={value} disabled={!profile || saveLanguage.isPending}>{t(value === "en" ? "language.en" : "language.zhCN")}</DropdownMenuRadioItem>)}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
    <DropdownMenu modal={false}>
      <RailHint enabled={isRail && !expanded} label={themeTitle}>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size={!isRail || !expanded ? "icon" : "default"} className={cn(isRail && railItemClass)} aria-label={t("theme.label")} title={isRail ? undefined : themeTitle}>
            <ThemeIcon aria-hidden="true" />
            {isRail && expanded && <span className="min-w-0 flex-1 truncate text-left">{t(`theme.${theme}`)}</span>}
          </Button>
        </DropdownMenuTrigger>
      </RailHint>
      <DropdownMenuContent side={side} align={align} sideOffset={8} aria-label={t("theme.label")}>
        <DropdownMenuLabel>{t("theme.label")}</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={theme} onValueChange={value => setTheme(value as ConsoleTheme)}>
          {(["light", "dark", "system"] as const).map(value => <DropdownMenuRadioItem key={value} value={value}>{value === "light" ? <Sun size={13} aria-hidden="true" /> : value === "dark" ? <Moon size={13} aria-hidden="true" /> : <Monitor size={13} aria-hidden="true" />}{t(`theme.${value}`)}</DropdownMenuRadioItem>)}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  </>;
}

/** 收纳于账号菜单中的语言与外观主题子菜单项。 */
export function ShellPreferenceMenuItems() {
  const { t } = useI18n();
  const { language, theme, setTheme } = useConsolePreferences();
  const saveLanguage = useSaveAccountLanguage();
  const client = useQueryClient();
  const profile = client.getQueryData<AccountProfile>(["account", "profile"]);
  const ThemeIcon = theme === "light" ? Sun : theme === "dark" ? Moon : Monitor;
  const currentLanguageLabel = t(language === "en" ? "language.en" : "language.zhCN");
  const currentThemeLabel = t(`theme.${theme}`);

  return (
    <>
      <DropdownMenuSub>
        <DropdownMenuSubTrigger aria-label={t("language.label")}>
          <Languages size={15} className="shrink-0 text-muted-foreground" aria-hidden="true" />
          <span className="min-w-0 flex-1 truncate">{t("language.label")}</span>
          <span className="shrink-0 text-2xs text-muted-foreground">{currentLanguageLabel}</span>
        </DropdownMenuSubTrigger>
        <DropdownMenuSubContent aria-label={t("language.label")}>
          <DropdownMenuRadioGroup value={language} onValueChange={value => { if (value !== language) saveLanguage.mutate(value as ConsoleLanguage); }}>
            {(["zh-CN", "en"] as const).map(value => (
              <DropdownMenuRadioItem key={value} value={value} disabled={!profile || saveLanguage.isPending}>
                {t(value === "en" ? "language.en" : "language.zhCN")}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
        </DropdownMenuSubContent>
      </DropdownMenuSub>
      <DropdownMenuSub>
        <DropdownMenuSubTrigger aria-label={t("theme.label")}>
          <ThemeIcon size={15} className="shrink-0 text-muted-foreground" aria-hidden="true" />
          <span className="min-w-0 flex-1 truncate">{t("theme.label")}</span>
          <span className="shrink-0 text-2xs text-muted-foreground">{currentThemeLabel}</span>
        </DropdownMenuSubTrigger>
        <DropdownMenuSubContent aria-label={t("theme.label")}>
          <DropdownMenuRadioGroup value={theme} onValueChange={value => setTheme(value as ConsoleTheme)}>
            {(["light", "dark", "system"] as const).map(value => (
              <DropdownMenuRadioItem key={value} value={value}>
                {value === "light" ? <Sun size={13} aria-hidden="true" /> : value === "dark" ? <Moon size={13} aria-hidden="true" /> : <Monitor size={13} aria-hidden="true" />}
                {t(`theme.${value}`)}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
        </DropdownMenuSubContent>
      </DropdownMenuSub>
    </>
  );
}

import { useId, type ReactNode } from "react";
import { Moon, Sun } from "lucide-react";
import { BrandLogo } from "./brand-logo";
import { useConsolePreferences } from "./console-preferences";
import { LoginShowcase } from "./login-showcase";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

/** 登录与授权结果共用品牌外壳；短结果页关闭展示栏与装饰，优先突出当前状态。 */
export function AuthPageShell({ children, artwork = true }: { children: ReactNode; artwork?: boolean }) {
  const { t } = useI18n();
  const { resolvedTheme, setTheme } = useConsolePreferences();
  const uid = useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const patternId = `auth-grid-${uid}`;
  const gradientId = `auth-grid-fade-${uid}`;
  const maskId = `auth-grid-mask-${uid}`;

  if (!artwork) {
    return (
      <main className="relative isolate flex min-h-dvh flex-col overflow-clip bg-background text-foreground">
        <header className="flex items-center justify-between gap-4 px-10 py-6 xl:px-16">
          <BrandLogo className="h-8 w-40 max-w-full" />
          <span className="block text-xs tracking-wide text-muted-foreground">{t("auth.loginPage.yourAiEngineeringWorkspace")}</span>
        </header>
        {children}
        <footer className="flex flex-wrap items-center justify-between gap-3 px-10 py-6 text-xs text-muted-foreground xl:px-16">
          <span>{t("auth.loginPage.skymythosFromIdeaToDelivery")}</span>
          <span>{t("auth.loginPage.builtForTeams")}</span>
        </footer>
      </main>
    );
  }

  const nextTheme = resolvedTheme === "dark" ? "light" : "dark";

  return (
    <div className="grid min-h-dvh w-full grid-cols-2 overflow-x-clip bg-background text-foreground xl:grid-cols-[minmax(0,1.15fr)_minmax(0,0.85fr)] 2xl:grid-cols-[minmax(0,1.2fr)_minmax(0,0.8fr)]">
      <LoginShowcase />

      <main className="relative isolate flex min-h-dvh min-w-0 flex-col justify-between bg-canvas px-8 py-6 xl:px-12 xl:py-8 2xl:px-16">
        <svg aria-hidden="true" className="pointer-events-none absolute inset-0 -z-10 size-full text-border/50">
          <defs>
            <pattern id={patternId} width="28" height="28" patternUnits="userSpaceOnUse">
              <path d="M 28 0 L 0 0 0 28" fill="none" stroke="currentColor" strokeWidth="1" />
            </pattern>
            <radialGradient id={gradientId} cx="50%" cy="46%" r="55%">
              <stop offset="35%" stopColor="white" stopOpacity="1" />
              <stop offset="100%" stopColor="white" stopOpacity="0" />
            </radialGradient>
            <mask id={maskId}>
              <rect width="100%" height="100%" fill={`url(#${gradientId})`} />
            </mask>
          </defs>
          <rect width="100%" height="100%" fill={`url(#${patternId})`} mask={`url(#${maskId})`} />
        </svg>

        <div className="flex min-h-9 items-center justify-between gap-3">
          <div className="inline-flex h-8 items-center gap-2 rounded-full border border-border bg-surface-raised/85 px-3 text-xs font-medium text-console-secondary">
            <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-success ring-3 ring-success-soft" />
            <span>{t("auth.loginPage.secureWorkspaceAuth")}</span>
            <span className="border-l border-border pl-2 font-mono text-3xs text-muted-foreground">
              {t("auth.loginPage.securityProtocolBadge")}
            </span>
          </div>

          <Button
            type="button"
            variant="outline"
            size="sm"
            className="h-8 gap-1.5 rounded-lg px-2.5 text-console-secondary hover:text-foreground"
            onClick={() => setTheme(nextTheme)}
          >
            {resolvedTheme === "dark"
              ? <Sun size={14} aria-hidden="true" />
              : <Moon size={14} aria-hidden="true" />}
            <span>{t(resolvedTheme === "dark" ? "auth.loginPage.switchToLightTheme" : "auth.loginPage.switchToDarkTheme")}</span>
          </Button>
        </div>

        <div className="flex flex-1 items-center justify-center py-4 xl:py-6">
          <div className="motion-safe:animate-login-reveal w-full max-w-md rounded-2xl border border-border bg-surface-raised p-6 shadow-console-card xl:p-8">
            {children}
          </div>
        </div>

        <footer className="flex flex-wrap items-center justify-between gap-3 border-t border-border-soft pt-4 text-xs text-muted-foreground">
          <span>{t("auth.loginPage.skymythosFromIdeaToDelivery")}</span>
          <span>{t("auth.loginPage.builtForTeams")}</span>
        </footer>
      </main>
    </div>
  );
}

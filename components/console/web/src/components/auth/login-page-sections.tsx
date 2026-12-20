import { flushSync } from "react-dom";
import { Building2, KeyRound, UserRound } from "lucide-react";
import { useI18n } from "../use-i18n";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { isOIDCResumeDestination } from "../../lib/oidc-login";

export function commitAuthViewTransition(update: () => void) {
  const reduced = typeof window !== "undefined"
    && typeof window.matchMedia === "function"
    && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  const start = typeof document !== "undefined" ? document.startViewTransition : undefined;
  if (!start || reduced) {
    update();
    return;
  }
  try {
    start.call(document, () => flushSync(update));
  } catch {
    update();
  }
}

export function newBrowserNonce() {
  const bytes = crypto.getRandomValues(new Uint8Array(32));
  return Array.from(bytes, (value) => value.toString(16).padStart(2, "0")).join("");
}

function isSafeInternalDestination(value: string | null): value is string {
  if (!value || !value.startsWith("/") || value.startsWith("//") || /\\|%2e|%2f|%5c/i.test(value)) return false;
  try {
    const parsed = new URL(value, "https://fusion.invalid");
    if (parsed.origin !== "https://fusion.invalid") return false;
    return parsed.pathname === "/account" || parsed.pathname.startsWith("/account/") || parsed.pathname.startsWith("/w/");
  } catch {
    return false;
  }
}

export function loginDestination(value: string | null): string {
  if (value !== null && isOIDCResumeDestination(value)) return value;
  return isSafeInternalDestination(value) ? value : "/";
}

export function LoginSetupFields({
  setupToken,
  onSetupTokenChange,
  organizationName,
  onOrganizationNameChange,
  organizationSlug,
  onOrganizationSlugChange,
  invalidOrganizationSlug,
  suggestedSlug,
  displayName,
  onDisplayNameChange,
}: {
  setupToken: string;
  onSetupTokenChange: (value: string) => void;
  organizationName: string;
  onOrganizationNameChange: (value: string) => void;
  organizationSlug: string;
  onOrganizationSlugChange: (value: string) => void;
  invalidOrganizationSlug: boolean;
  suggestedSlug: string;
  displayName: string;
  onDisplayNameChange: (value: string) => void;
}) {
  const { t } = useI18n();
  return (
    <>
      <div className="flex min-w-0 flex-col gap-1.5">
        <label htmlFor="login-setup-token" className="inline-flex items-center gap-2 text-xs font-medium text-console-secondary">
          <KeyRound size={14} aria-hidden="true" />
          <span>{t("auth.loginPage.setupToken")}</span>
        </label>
        <Input
          id="login-setup-token"
          name="setupToken"
          className="h-9"
          type="password"
          autoComplete="one-time-code"
          autoFocus
          required
          value={setupToken}
          onChange={(event) => onSetupTokenChange(event.target.value)}
          placeholder={t("auth.loginPage.enterDeploymentSetupToken")}
        />
      </div>

      <div className="flex min-w-0 flex-col gap-1.5">
        <label htmlFor="login-organization-name" className="inline-flex items-center gap-2 text-xs font-medium text-console-secondary">
          <Building2 size={14} aria-hidden="true" />
          <span>{t("auth.loginPage.organizationName")}</span>
        </label>
        <Input
          id="login-organization-name"
          name="organizationName"
          className="h-9"
          autoComplete="organization"
          required
          value={organizationName}
          onChange={(event) => onOrganizationNameChange(event.target.value)}
          placeholder={t("auth.loginPage.forExampleAcmeEngineering")}
          maxLength={128}
          aria-describedby="organization-name-hint"
        />
        <small id="organization-name-hint" className="text-2xs leading-5 text-muted-foreground">
          {t("auth.loginPage.organizationNameHint")}
        </small>
      </div>

      <div className="flex min-w-0 flex-col gap-1.5">
        <label id="organization-slug-label" htmlFor="login-organization-slug" className="inline-flex items-center gap-2 text-xs font-medium text-console-secondary">
          <Building2 size={14} aria-hidden="true" />
          <span>{t("auth.loginPage.organizationSlug")}</span>
        </label>
        <Input
          id="login-organization-slug"
          name="organizationSlug"
          className="h-9"
          value={organizationSlug}
          onChange={(event) => onOrganizationSlugChange(event.target.value.toLowerCase())}
          placeholder={t("auth.loginPage.forExampleApigoAi")}
          pattern={"[a-z0-9][a-z0-9.\\-]{1,62}[a-z0-9]"}
          maxLength={64}
          autoCapitalize="none"
          spellCheck={false}
          required
          aria-invalid={invalidOrganizationSlug}
          aria-describedby={invalidOrganizationSlug ? "organization-slug-error organization-slug-hint" : "organization-slug-hint"}
        />
        {invalidOrganizationSlug && (
          <small id="organization-slug-error" className="text-2xs leading-5 text-destructive">
            {t("auth.loginPage.use364LowercaseLettersDigitsHyphensOrDots")}
          </small>
        )}
        <small id="organization-slug-hint" className="text-2xs leading-5 text-muted-foreground">
          {t("auth.loginPage.organizationSlugHint")}
        </small>
        {suggestedSlug && (
          <div className="flex flex-wrap items-center gap-1.5 text-2xs text-muted-foreground">
            <span>{t("auth.loginPage.suggestedSlugLabel")}</span>
            <Button type="button" variant="outline" size="xs" onClick={() => onOrganizationSlugChange(suggestedSlug)}>
              {suggestedSlug}
            </Button>
          </div>
        )}
      </div>

      <div className="flex min-w-0 flex-col gap-1.5">
        <label htmlFor="login-display-name" className="inline-flex items-center gap-2 text-xs font-medium text-console-secondary">
          <UserRound size={14} aria-hidden="true" />
          <span>{t("auth.loginPage.displayName")}</span>
        </label>
        <Input
          id="login-display-name"
          name="displayName"
          className="h-9"
          autoComplete="name"
          required
          value={displayName}
          onChange={(event) => onDisplayNameChange(event.target.value)}
          placeholder={t("auth.loginPage.platformAdministratorName")}
        />
      </div>
    </>
  );
}

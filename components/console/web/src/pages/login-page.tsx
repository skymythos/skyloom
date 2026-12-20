import { useCallback, useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, CircleAlert, Eye, EyeOff, LockKeyhole, Mail, ShieldCheck } from "lucide-react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { AuthPageShell } from "../components/auth-page-shell";
import { LoginSetupFields, commitAuthViewTransition, loginDestination, newBrowserNonce } from "../components/auth/login-page-sections";
import { LoginMethods, isEnterpriseLoginProvider, type ActiveQRLogin } from "../components/login-methods";
import { useI18n } from "../components/use-i18n";
import { Alert, AlertDescription, AlertTitle } from "../components/ui/alert";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import type { MessageKey } from "../lib/i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { isOIDCResumeDestination, navigateLoginDestination } from "../lib/oidc-login";
import { cancelLarkLoginChallenge, completeLarkLoginChallenge, createLarkLoginChallenge, getCurrentIdentity, getLarkLoginChallenge, listEnterpriseProviders, listLoginOrganizations } from "../lib/auth-api";
import type { AuthIdentity, EnterpriseProviderStatus } from "../lib/types";

type SetupStatus = "loading" | "available" | "closed";
type QRChallengeState = ActiveQRLogin & { nonce: string };

const enterpriseLoginErrors = new Map<string, MessageKey>([
  ["login_expired", "auth.loginPage.loginExpired"],
  ["authorization_denied", "auth.loginPage.authorizationDenied"],
  ["profile_incomplete", "auth.loginPage.profileIncomplete"],
  ["identity_link_required", "auth.loginPage.identityLinkRequired"],
  ["identity_not_bound", "auth.loginPage.identityNotBound"],
  ["provider_unavailable", "auth.loginPage.providerUnavailable"],
  ["login_failed", "auth.loginPage.enterpriseLoginFailed"],
]);

const organizationSlugPattern = /^[a-z0-9][a-z0-9.-]{1,62}[a-z0-9]$/;
const publicEmailDomains = new Set([
  "gmail", "googlemail", "qq", "163", "126", "yeah", "foxmail", "sina", "sohu",
  "outlook", "hotmail", "live", "msn", "icloud", "me", "yahoo", "proton", "protonmail",
  "example", "localhost",
]);

/** 根据组织名称或企业邮箱域名推荐合法的组织标识（不自动覆盖用户输入）。 */
export function suggestOrganizationSlug(organizationName: string, email: string): string {
  const fromName = organizationName.trim().toLowerCase().replace(/[^a-z0-9.]+/g, "-").replace(/^[.-]+|[.-]+$/g, "");
  if (organizationSlugPattern.test(fromName)) return fromName;
  const domain = email.trim().toLowerCase().split("@")[1] ?? "";
  const label = domain.split(".")[0]?.replace(/[^a-z0-9-]+/g, "") ?? "";
  if (!publicEmailDomains.has(label) && organizationSlugPattern.test(label)) return label;
  return "";
}

export function LoginPage() {
  const { t, formatError } = useI18n();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [searchParams] = useSearchParams();
  const [setupStatus, setSetupStatus] = useState<SetupStatus>("loading");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [displayName, setDisplayName] = useState("");
  const [setupToken, setSetupToken] = useState("");
  const [enterpriseProvider, setEnterpriseProvider] = useState<EnterpriseProviderStatus | null>(null);
  const [organizationId, setOrganizationId] = useState("");
  const [organizationName, setOrganizationName] = useState("");
  const [organizationSlug, setOrganizationSlug] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>("");
  const [selectedMethod, setSelectedMethod] = useState<"enterprise" | "password" | null>(null);
  const [qrLogin, setQrLogin] = useState<QRChallengeState | null>(null);
  const [qrError, setQrError] = useState<unknown>("");
  const [qrPending, setQrPending] = useState(false);
  const qrGeneration = useRef(0);

  useEffect(() => () => { qrGeneration.current += 1; }, []);

  // 登录可在同一标签页切换账号；先清除前一身份的文档、草稿及权限快照，再写入新身份。
  const establishSession = useCallback((identity: AuthIdentity) => {
    queryClient.clear();
    queryClient.setQueryData(["auth", "me"], identity);
  }, [queryClient]);

  useEffect(() => {
    const controller = new AbortController();
    void fetch("/auth/setup", { method: "GET", credentials: "same-origin", signal: controller.signal })
      .then(async (response) => response.ok ? (response.json() as Promise<{ available?: boolean }>) : { available: false })
      .then((status) => setSetupStatus(status.available === true ? "available" : "closed"))
      .catch(() => setSetupStatus("closed"));
    return () => controller.abort();
  }, []);

  useEffect(() => {
    if (setupStatus !== "closed") return;
    void listLoginOrganizations()
      .then((values) => setOrganizationId(values[0]?.id ?? ""))
      .catch(() => setOrganizationId(""));
  }, [setupStatus]);

  useEffect(() => {
    if (!organizationId) {
      setEnterpriseProvider(null);
      return;
    }
    void listEnterpriseProviders(organizationId)
      .then((providers) => setEnterpriseProvider(providers.find(isEnterpriseLoginProvider) ?? null))
      .catch(() => setEnterpriseProvider(null));
  }, [organizationId]);

  const login = async () => {
    const response = await fetch("/auth/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      credentials: "same-origin",
      body: JSON.stringify({ email: email.trim(), password }),
    });
    if (!response.ok) throw new Error("unauthorized");
    try {
      const identity = await getCurrentIdentity();
      establishSession(identity);
    } catch {
      throw new Error("identity-unavailable");
    }
  };

  const isSetup = setupStatus === "available";
  const returnTo = loginDestination(searchParams.get("next"));
  const loginError = searchParams.get("error");
  const loginErrorMessage = loginError ? enterpriseLoginErrors.get(loginError) ?? "auth.loginPage.enterpriseLoginFailed" : null;

  const startQRLogin = async () => {
    if (!enterpriseProvider || qrPending) return;
    if (qrLogin && !qrLogin.expired) {
      void cancelLarkLoginChallenge(qrLogin.id, qrLogin.nonce).catch(() => undefined);
    }
    const generation = ++qrGeneration.current;
    setQrPending(true);
    setQrError("");
    const nonce = newBrowserNonce();
    try {
      const challenge = await createLarkLoginChallenge({ browserNonce: nonce, organizationId, provider: enterpriseProvider.id, returnTo });
      const cancelStaleChallenge = () => {
        void cancelLarkLoginChallenge(challenge.id, nonce).catch(() => undefined);
      };
      if (generation !== qrGeneration.current) {
        cancelStaleChallenge();
        return;
      }
      if (!challenge.authorizationUrl) throw new Error("missing-authorization-url");
      commitAuthViewTransition(() => {
        if (generation !== qrGeneration.current) {
          cancelStaleChallenge();
          return;
        }
        setQrLogin({ id: challenge.id, authorizationUrl: challenge.authorizationUrl!, nonce, expiresAt: challenge.expiresAt, expired: false });
      });
    } catch {
      if (generation === qrGeneration.current) setQrError(new LocalizedError("auth.loginPage.unableToCreateAQrLoginRightNowUse"));
    } finally {
      if (generation === qrGeneration.current) setQrPending(false);
    }
  };

  useEffect(() => {
    if (!qrLogin || qrLogin.expired) return;
    let active = true;
    const timer = window.setInterval(() => {
      void getLarkLoginChallenge(qrLogin.id, qrLogin.nonce).then(async (status) => {
        if (!active) return;
        if (status.state === "authorized") {
          window.clearInterval(timer);
          const completed = await completeLarkLoginChallenge(qrLogin.id, qrLogin.nonce);
          const identity = await getCurrentIdentity();
          establishSession(identity);
          navigateLoginDestination(loginDestination(completed.returnTo), navigate);
        } else if (status.state === "expired") {
          window.clearInterval(timer);
          setQrError("");
          setQrLogin((current) => (current && current.id === qrLogin.id ? { ...current, expired: true } : current));
        } else if (status.state === "canceled") {
          window.clearInterval(timer);
          setQrLogin(null);
          setQrError(new LocalizedError("auth.loginPage.qrLoginCanceled"));
        }
      }).catch(() => {
        if (active) setQrError(new LocalizedError("auth.loginPage.qrStatusIsTemporarilyUnavailableRetrying"));
      });
    }, 1500);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [establishSession, navigate, qrLogin]);

  const closeQRLogin = () => {
    const generation = ++qrGeneration.current;
    setQrPending(false);
    if (qrLogin && !qrLogin.expired) {
      void cancelLarkLoginChallenge(qrLogin.id, qrLogin.nonce).catch(() => undefined);
    }
    commitAuthViewTransition(() => {
      if (generation !== qrGeneration.current) return;
      setQrLogin(null);
      setQrError("");
    });
  };

  const handleMethodChange = (method: "enterprise" | "password") => {
    setSelectedMethod(method);
    setError("");
    setQrError("");
  };

  const submit = async () => {
    setPending(true);
    setError("");
    try {
      if (isSetup) {
        const response = await fetch("/auth/setup", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          credentials: "same-origin",
          body: JSON.stringify({
            token: setupToken,
            email: email.trim(),
            displayName: displayName.trim(),
            password,
            organizationName: organizationName.trim(),
            organizationSlug: organizationSlug.trim().toLowerCase(),
          }),
        });
        if (!response.ok) throw new Error(response.status === 409 ? "already-configured" : "setup-failed");
      }
      await login();
      // 首次管理员创建也保留已有服务端 OIDC 事务，普通入口仍解析新工作区。
      const requested = searchParams.get("next");
      const next = isSetup && !isOIDCResumeDestination(requested) ? null : requested;
      navigateLoginDestination(loginDestination(next), navigate);
    } catch (reason) {
      const message = reason instanceof Error ? reason.message : "failed";
      if (message === "already-configured") setSetupStatus("closed");
      setError(message === "already-configured"
        ? new LocalizedError("auth.loginPage.setupIsAlreadyCompleteSignIn")
        : message === "identity-unavailable"
          ? new LocalizedError("auth.loginPage.loginSucceededButAccountRolesCouldNotBeLoaded")
          : isSetup
            ? new LocalizedError("auth.loginPage.setupFailedCheckTheSetupTokenOrganizationEmailAnd")
            : new LocalizedError("auth.loginPage.theEmailOrPasswordIsIncorrectOrTheAccount"));
    } finally {
      setPending(false);
    }
  };

  const normalizedOrganizationSlug = organizationSlug.trim().toLowerCase();
  const validOrganizationSlug = organizationSlugPattern.test(normalizedOrganizationSlug);
  const invalidOrganizationSlug = isSetup && normalizedOrganizationSlug.length > 0 && !validOrganizationSlug;
  const suggestedSlug = isSetup && !normalizedOrganizationSlug ? suggestOrganizationSlug(organizationName, email) : "";
  const valid = Boolean(email.trim() && password.length >= 12 && (!isSetup || displayName.trim() && setupToken.trim() && organizationName.trim() && validOrganizationSlug));

  if (setupStatus === "loading") {
    return (
      <AuthPageShell>
        <section role="status" className="space-y-3 py-8">
          <h1 className="text-balance text-2xl font-semibold tracking-tight text-foreground">{t("auth.loginPage.preparingYourWorkspace")}</h1>
          <p className="text-sm text-muted-foreground">{t("auth.loginPage.checkingDeploymentStatus")}</p>
        </section>
      </AuthPageShell>
    );
  }

  const activeMethod = enterpriseProvider ? (selectedMethod === "password" ? "password" : "enterprise") : "password";

  const passwordForm = (
    <form
      className="flex flex-col gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        if (valid && !pending) void submit();
      }}
    >
      {isSetup && (
        <LoginSetupFields
          setupToken={setupToken}
          onSetupTokenChange={setSetupToken}
          organizationName={organizationName}
          onOrganizationNameChange={setOrganizationName}
          organizationSlug={organizationSlug}
          onOrganizationSlugChange={setOrganizationSlug}
          invalidOrganizationSlug={invalidOrganizationSlug}
          suggestedSlug={suggestedSlug}
          displayName={displayName}
          onDisplayNameChange={setDisplayName}
        />
      )}

      <div className="flex min-w-0 flex-col gap-1.5">
        <label htmlFor="login-email" className="inline-flex items-center gap-2 text-xs font-medium text-console-secondary">
          <Mail size={14} aria-hidden="true" />
          <span>{t("auth.loginPage.email")}</span>
        </label>
        <Input
          id="login-email"
          name="email"
          className="h-9"
          type="email"
          autoComplete={isSetup ? "email" : "username"}
          spellCheck={false}
          autoCapitalize="none"
          enterKeyHint="next"
          required
          value={email}
          onChange={(event) => setEmail(event.target.value)}
          placeholder="name@company.com"
        />
      </div>

      <div className="flex min-w-0 flex-col gap-1.5">
        <label htmlFor="login-password" className="inline-flex items-center gap-2 text-xs font-medium text-console-secondary">
          <LockKeyhole size={14} aria-hidden="true" />
          <span>{t("auth.loginPage.password")}</span>
        </label>
        <div className="flex h-9 items-center gap-1 rounded-md border border-input bg-surface-input pr-1 focus-within:border-ring focus-within:ring-2 focus-within:ring-focus-soft">
          <Input
            id="login-password"
            name="password"
            className="h-full min-w-0 flex-1 border-0 bg-transparent shadow-none focus-visible:ring-0"
            type={showPassword ? "text" : "password"}
            autoComplete={isSetup ? "new-password" : "current-password"}
            minLength={12}
            enterKeyHint="done"
            required
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            placeholder={t("auth.loginPage.atLeast12Characters")}
          />
          <Button
            type="button"
            variant="ghost"
            size="xs"
            aria-label={t(showPassword ? "auth.loginPage.hidePassword" : "auth.loginPage.showPassword")}
            onClick={() => setShowPassword((prev) => !prev)}
            className="size-7 min-h-7 shrink-0 rounded-md p-0 text-muted-foreground hover:text-foreground"
          >
            {showPassword ? <EyeOff size={15} aria-hidden="true" /> : <Eye size={15} aria-hidden="true" />}
          </Button>
        </div>
      </div>

      {Boolean(error) && (
        <div role="alert" className="flex items-center gap-2 text-xs text-destructive">
          <LockKeyhole size={14} aria-hidden="true" className="shrink-0" />
          <span>{formatError(error)}</span>
        </div>
      )}

      <Button type="submit" className="mt-1 h-9 w-full" disabled={!valid || pending}>
        <span>{pending ? t("auth.loginPage.processing") : isSetup ? t("auth.loginPage.createAdministratorAndSignIn") : t("auth.loginPage.signIn")}</span>
        {!pending && <ArrowUpRight size={16} aria-hidden="true" />}
      </Button>
    </form>
  );

  return (
    <AuthPageShell>
      <section aria-labelledby="login-title" className="w-full min-w-0">
        <div className="mb-5 space-y-2">
          <p className="inline-flex items-center gap-1.5 text-xs font-medium tracking-widest text-muted-foreground uppercase">
            <ShieldCheck size={14} aria-hidden="true" className="text-agent" />
            <span>{isSetup ? t("auth.loginPage.getStartedWithFusion") : t("auth.loginPage.welcomeBack")}</span>
          </p>
          <h1 id="login-title" className="text-balance text-2xl font-semibold tracking-tight text-foreground">
            {isSetup ? t("auth.loginPage.initializePrivateDeployment") : t("auth.loginPage.signInToYourEngineeringWorkspace")}
          </h1>
          <p className="text-pretty text-sm leading-6 text-console-secondary">
            {isSetup
              ? t("auth.loginPage.createAnOrganizationAndTheFirstAdministratorToStart")
              : t("auth.loginPage.continueYourIdeasAndWorkHere")}
          </p>
        </div>

        {!isSetup && loginErrorMessage && (
          <Alert variant="destructive" className="mb-5">
            <CircleAlert aria-hidden="true" />
            <AlertTitle>{t("auth.loginPage.enterpriseLoginFailedTitle")}</AlertTitle>
            <AlertDescription>{t(loginErrorMessage)}</AlertDescription>
          </Alert>
        )}

        {isSetup ? (
          passwordForm
        ) : (
          <LoginMethods
            passwordForm={passwordForm}
            enterpriseProvider={enterpriseProvider}
            organizationId={organizationId}
            returnTo={returnTo}
            qrLogin={qrLogin}
            qrPending={qrPending}
            qrError={qrError}
            onQRLogin={() => void startQRLogin()}
            onCancelQRLogin={closeQRLogin}
            onMethodChange={handleMethodChange}
          />
        )}

        <p className="mt-5 text-xs leading-5 text-muted-foreground">
          {isSetup
            ? t("auth.loginPage.useTheSetupTokenSuppliedDuringDeploymentToComplete")
            : enterpriseProvider && activeMethod === "enterprise"
              ? t("auth.loginPage.signInWithYourEnterpriseAccountToConnectWith")
              : t("auth.loginPage.needAccessContactYourOrganizationAdministrator")}
        </p>
      </section>
    </AuthPageShell>
  );
}

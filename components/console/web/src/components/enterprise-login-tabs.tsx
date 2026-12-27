import { useEffect, useRef, useState, type ReactNode } from "react";
import { ArrowUpRight, ChevronLeft, QrCode, RefreshCw } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { EnterpriseLoginBrandIcon } from "../assets/connectors/login-brands";
import type { EnterpriseProviderStatus } from "../lib/types";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import type { ActiveQRLogin } from "./login-methods";

export type EnterpriseLoginTabsProps = {
  passwordForm: ReactNode;
  provider: EnterpriseProviderStatus;
  organizationId: string;
  returnTo: string;
  qrLogin?: ActiveQRLogin | null;
  qrPending: boolean;
  qrError: unknown;
  onQRLogin: () => void;
  onCancelQRLogin?: () => void;
  onMethodChange?: (method: "enterprise" | "password") => void;
};

export function EnterpriseLoginTabs(props: EnterpriseLoginTabsProps) {
  const { t } = useI18n();
  const [method, setMethod] = useState<string | null>(null);
  const { provider } = props;
  const activeMethod = method === "password" ? method : "enterprise";

  const handleMethodChange = (nextMethod: string) => {
    setMethod(nextMethod);
    if (nextMethod !== "enterprise") {
      props.onCancelQRLogin?.();
    }
    props.onMethodChange?.(nextMethod === "password" ? "password" : "enterprise");
  };

  return (
    <Tabs value={activeMethod} onValueChange={handleMethodChange}>
      <TabsList variant="underline" aria-label={t("account.loginMethods")} className="mb-5 flex w-full overflow-x-auto">
        <TabsTrigger value="enterprise" variant="underline">{provider.name}</TabsTrigger>
        <TabsTrigger value="password" variant="underline">{t("auth.loginPage.passwordMethod")}</TabsTrigger>
      </TabsList>
      <TabsContent value="enterprise">
        <div className="min-h-52 pt-1">
          <EnterpriseLoginPanel {...props} />
        </div>
      </TabsContent>
      <TabsContent value="password">
        <div className="min-h-52 pt-1">
          {props.passwordForm}
        </div>
      </TabsContent>
    </Tabs>
  );
}

function EnterpriseLoginPanel({
  provider,
  organizationId,
  returnTo,
  qrLogin,
  onQRLogin,
  onCancelQRLogin,
  qrPending,
  qrError,
}: EnterpriseLoginTabsProps) {
  const { t, formatError, formatDateTime } = useI18n();
  const href = `/auth/enterprise/${provider.id}?${new URLSearchParams({ organizationId, returnTo })}`;
  const supportsQR = ["lark", "feishu", "dingtalk", "wecom"].includes(provider.id);
  const showQRPanel = supportsQR && Boolean(qrLogin);

  const qrHeadingRef = useRef<HTMLHeadingElement>(null);
  const enterQrButtonRef = useRef<HTMLButtonElement>(null);
  const wasQrVisibleRef = useRef(false);
  const returningFromQrRef = useRef(false);

  useEffect(() => {
    if (showQRPanel && !wasQrVisibleRef.current) {
      qrHeadingRef.current?.focus({ preventScroll: true });
    } else if (!showQRPanel && returningFromQrRef.current) {
      returningFromQrRef.current = false;
      enterQrButtonRef.current?.focus({ preventScroll: true });
    }
    wasQrVisibleRef.current = showQRPanel;
  }, [showQRPanel]);

  const handleBackToQuickLogin = () => {
    returningFromQrRef.current = true;
    onCancelQRLogin?.();
  };

  if (showQRPanel && qrLogin) {
    return (
      <div className="flex flex-col items-center rounded-xl border border-border bg-surface-subtle/60 px-4 py-4 text-center">
        <h3
          ref={qrHeadingRef}
          tabIndex={-1}
          className="text-balance text-sm font-semibold text-foreground outline-none"
        >
          {t("auth.loginPage.scanWithProvider", { provider: provider.name })}
        </h3>
        <p className="mt-1.5 mb-3 max-w-xs text-pretty text-xs leading-5 text-console-secondary">
          {t("auth.loginPage.scanWithProviderDescription", { provider: provider.name })}
        </p>

        <div
          className="relative grid size-40 place-items-center overflow-hidden rounded-xl border border-border bg-surface-raised p-2 shadow-xs"
        >
          <QRCodeSVG role="img" aria-label={t("auth.loginPage.providerQrCodeAria", { provider: provider.name })} value={qrLogin.authorizationUrl} size={140} level="M" marginSize={2} />

          {qrLogin.expired && (
            <div className="absolute inset-0 flex flex-col items-center justify-center gap-2.5 rounded-xl bg-surface-raised/95 p-3 backdrop-blur-xs">
              <p role="status" className="text-xs font-semibold text-foreground">
                {t("auth.loginPage.qrCodeExpiredShort")}
              </p>
              <Button type="button" size="sm" disabled={qrPending} onClick={onQRLogin}>
                <RefreshCw size={13} aria-hidden="true" />
                <span>{t(qrPending ? "auth.loginPage.processing" : "auth.loginPage.regenerateQrCode")}</span>
              </Button>
            </div>
          )}
        </div>

        {!qrLogin.expired && (
          <p className="mt-3 text-2xs text-muted-foreground">
            {t("catalog.sentences.login_page.qr44", {
              value0: formatDateTime(qrLogin.expiresAt, {
                hour: "2-digit",
                minute: "2-digit",
                second: "2-digit",
              }),
            })}
          </p>
        )}

        {Boolean(qrError) && (
          <p role="alert" className="mt-2 text-xs text-destructive">
            {formatError(qrError)}
          </p>
        )}

        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="mt-2 text-console-secondary hover:text-foreground"
          onClick={handleBackToQuickLogin}
        >
          <ChevronLeft size={14} aria-hidden="true" />
          <span>{t("auth.loginPage.backToQuickLogin", { provider: provider.name })}</span>
        </Button>
      </div>
    );
  }

  return (
    <div className="grid gap-3.5">
      <p className="text-pretty text-sm leading-6 text-console-secondary">
        {t("auth.loginPage.enterpriseDescription", { provider: provider.name })}
      </p>

      <Button asChild className="h-11 w-full justify-between px-4">
        <a href={href}>
          <span className="inline-flex items-center gap-2.5">
            <span className="inline-grid size-6 shrink-0 place-items-center rounded-md bg-accent-foreground/95">
              <EnterpriseLoginBrandIcon provider={provider.id} fallback={null} className="size-4 shrink-0" />
            </span>
            <span>{t("auth.loginPage.enterpriseQuickLogin", { provider: provider.name })}</span>
          </span>
          <ArrowUpRight size={16} aria-hidden="true" className="opacity-75" />
        </a>
      </Button>

      {supportsQR && (
        <>
          <div className="flex items-center gap-3 text-xs text-muted-foreground select-none">
            <span aria-hidden="true" className="h-px flex-1 bg-border" />
            <span>{t("auth.loginPage.or")}</span>
            <span aria-hidden="true" className="h-px flex-1 bg-border" />
          </div>

          <Button
            ref={enterQrButtonRef}
            type="button"
            variant="outline"
            className="h-11 w-full"
            disabled={qrPending}
            onClick={onQRLogin}
          >
            <QrCode size={16} aria-hidden="true" />
            <span>{t(qrPending ? "auth.loginPage.processing" : "auth.loginPage.qrCodeLogin")}</span>
          </Button>
        </>
      )}

      {Boolean(qrError) && (
        <p role="alert" className="text-xs text-destructive">
          {formatError(qrError)}
        </p>
      )}

      <div
        role="group"
        aria-label={t("auth.loginPage.trustFeaturesAria")}
        className="mt-1 flex flex-wrap items-center justify-between gap-2 border-t border-border-soft pt-3 text-2xs text-muted-foreground"
      >
        <span>{t("auth.loginPage.trustSingleSignOn")}</span>
        <span aria-hidden="true" className="size-1 rounded-full bg-border-strong" />
        <span>{t("auth.loginPage.trustIsolatedSandbox")}</span>
        <span aria-hidden="true" className="size-1 rounded-full bg-border-strong" />
        <span>{t("auth.loginPage.trustAuditTrail")}</span>
      </div>
    </div>
  );
}

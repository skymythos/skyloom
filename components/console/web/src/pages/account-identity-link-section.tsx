import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleAlert } from "lucide-react";
import { useInRouterContext, useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { PageState } from "../components/product/page";
import { Alert, AlertDescription } from "../components/ui/alert";
import { AlertDialog } from "../components/ui/alert-dialog";
import { Button } from "../components/ui/button";
import { useI18n } from "../components/use-i18n";
import {
  AccountIdentityLinkError,
  accountIdentityLinkNavigation,
  beginAccountIdentityLink,
  getAccountIdentityLink,
  unbindAccountIdentityLink,
} from "../lib/account-identity-link";
import type { MessageKey } from "../lib/i18n";
import { useSettingsMutation } from "../lib/settings-mutation";

const callbackErrorKeys = new Map<string, MessageKey>([
  ["identity_already_linked", "account.identityLinkErrorConflict"],
  ["authorization_denied", "account.identityLinkErrorDenied"],
  ["link_expired", "account.identityLinkErrorExpired"],
  ["provider_unavailable", "account.identityLinkErrorUnavailable"],
]);

const callbackErrorQueryKey = ["account", "identity-link", "callback-error"] as const;

function callbackErrorMessageKey(code: string): MessageKey {
  return callbackErrorKeys.get(code) ?? "account.identityLinkErrorFailed";
}

export function AccountIdentityLinkSection({ blocked = false }: { blocked?: boolean }) {
  return useInRouterContext()
    ? <RouterAccountIdentityLinkSection blocked={blocked} />
    : <StandaloneAccountIdentityLinkSection blocked={blocked} />;
}

function RouterAccountIdentityLinkSection({ blocked }: { blocked: boolean }) {
  const [params] = useSearchParams();
  const location = useLocation();
  const navigate = useNavigate();
  const linkedResult = params.get("identityLink");
  const errorResult = params.get("identityLinkError");
  const clearResult = () => {
    const next = new URLSearchParams(params);
    next.delete("identityLink");
    next.delete("identityLinkError");
    const search = next.toString();
    void navigate({ pathname: location.pathname, search: search ? `?${search}` : "", hash: location.hash }, { replace: true });
  };
  return <AccountIdentityLinkContent blocked={blocked} linkedResult={linkedResult} errorResult={errorResult} onConsumeResult={clearResult} />;
}

function StandaloneAccountIdentityLinkSection({ blocked }: { blocked: boolean }) {
  const initial = typeof window !== "undefined" ? new URLSearchParams(window.location.search) : new URLSearchParams();
  const [linkedResult, setLinkedResult] = useState<string | null>(() => initial.get("identityLink"));
  const [errorResult, setErrorResult] = useState<string | null>(() => initial.get("identityLinkError"));
  const clearResult = () => {
    setLinkedResult(null);
    setErrorResult(null);
    if (typeof window === "undefined") return;
    const url = new URL(window.location.href);
    url.searchParams.delete("identityLink");
    url.searchParams.delete("identityLinkError");
    window.history.replaceState(window.history.state, "", `${url.pathname}${url.search}${url.hash}`);
  };
  return <AccountIdentityLinkContent blocked={blocked} linkedResult={linkedResult} errorResult={errorResult} onConsumeResult={clearResult} />;
}

function AccountIdentityLinkContent({
  blocked,
  linkedResult,
  errorResult,
  onConsumeResult,
}: {
  blocked: boolean;
  linkedResult: string | null;
  errorResult: string | null;
  onConsumeResult: () => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const containerRef = useRef<HTMLDivElement>(null);
  const status = useQuery({ queryKey: ["account", "identity-link"], queryFn: getAccountIdentityLink, retry: false });
  const callbackErrorQuery = useQuery<string | null>({
    queryKey: callbackErrorQueryKey,
    queryFn: () => null,
    enabled: false,
    initialData: null,
  });
  const [starting, setStarting] = useState(false);
  const [confirmUnbindOpen, setConfirmUnbindOpen] = useState(false);
  const [beginError, setBeginError] = useState<MessageKey | "">("");
  const consumedLinkedRef = useRef(false);
  const callbackError = callbackErrorQuery.data ?? errorResult;
  const { mutate: notifyLinkSuccess } = useMutation({
    meta: { feedback: { success: "account.identityLinkBoundSuccess", error: "inline" } },
    mutationFn: async () => {
      await client.invalidateQueries({ queryKey: ["account", "identity-link"] });
    },
  });

  useEffect(() => {
    if (linkedResult !== "linked") {
      consumedLinkedRef.current = false;
    }
    if (linkedResult === "linked" && !consumedLinkedRef.current) {
      consumedLinkedRef.current = true;
      client.setQueryData(callbackErrorQueryKey, null);
      setBeginError("");
      notifyLinkSuccess();
      onConsumeResult();
    } else if (errorResult) {
      client.setQueryData(callbackErrorQueryKey, errorResult);
      onConsumeResult();
    }
  }, [client, errorResult, linkedResult, notifyLinkSuccess, onConsumeResult]);

  const unbind = useSettingsMutation({
    meta: { feedback: { success: "account.identityLinkUnbound", error: "inline" } },
    mutationFn: () => unbindAccountIdentityLink(),
    onSuccess: () => {
      setConfirmUnbindOpen(false);
      client.setQueryData(callbackErrorQueryKey, null);
      setBeginError("");
      void client.invalidateQueries({ queryKey: ["account", "identity-link"] });
    },
  });

  const startLink = async (providerId: string) => {
    if (starting || blocked || unbind.isPending) return;
    setStarting(true);
    setBeginError("");
    client.setQueryData(callbackErrorQueryKey, null);
    unbind.reset();
    try {
      const { url } = await beginAccountIdentityLink(providerId);
      accountIdentityLinkNavigation.assign(url);
    } catch {
      setBeginError("account.identityLinkBeginFailed");
      setStarting(false);
    }
  };

  if (status.isError) {
    return (
      <div className="py-3">
        <PageState
          kind="error"
          title={t("account.identityLinkLoadFailed")}
          action={<Button variant="outline" onClick={() => void status.refetch()}>{t("common.retry")}</Button>}
        />
      </div>
    );
  }

  if (!status.data) return null;
  const { activeProvider, linked, canUnbind } = status.data;
  if (!activeProvider && !linked && !callbackError) return null;

  const actionDisabled = blocked || starting || unbind.isPending;
  const unbindErrorCode = unbind.error instanceof AccountIdentityLinkError ? unbind.error.code : "unavailable";
  const unbindDescribedBy = blocked
    ? "account-identity-link-blocked"
    : !canUnbind
      ? "account-identity-link-password-required"
      : undefined;
  const inlineErrorKey: MessageKey | null = callbackError
    ? callbackErrorMessageKey(callbackError)
    : beginError || (unbind.isError
      ? (unbindErrorCode === "password_required" ? "account.identityLinkPasswordRequired" : "account.identityLinkUnbindFailed")
      : null);

  return (
    <div ref={containerRef} tabIndex={-1} className="grid gap-3 py-3 first:pt-0 last:pb-0 focus:outline-none">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div className="grid min-w-0 gap-1">
          <p className="text-sm font-medium text-foreground">{t("account.identityLinkLabel")}</p>
          <p className="text-sm text-muted-foreground">
            {linked
              ? t("account.identityLinkBound", { value1: linked.providerName })
              : activeProvider
                ? t("account.identityLinkNotBound", { value1: activeProvider.name })
                : t(callbackErrorMessageKey(callbackError ?? ""))}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {linked ? (
            <>
              {activeProvider && (
                <Button
                  type="button"
                  variant="outline"
                  disabled={actionDisabled}
                  aria-describedby={blocked ? "account-identity-link-blocked" : undefined}
                  onClick={() => void startLink(activeProvider.id)}
                >
                  {starting ? t("account.processing") : t("account.identityLinkRebind")}
                </Button>
              )}
              <Button
                type="button"
                variant="outline"
                disabled={actionDisabled || !canUnbind}
                aria-describedby={unbindDescribedBy}
                onClick={() => { unbind.reset(); setBeginError(""); setConfirmUnbindOpen(true); }}
              >
                {t("account.identityLinkUnbind")}
              </Button>
            </>
          ) : (
            activeProvider && (
              <Button
                type="button"
                variant="outline"
                disabled={actionDisabled}
                aria-describedby={blocked ? "account-identity-link-blocked" : undefined}
                onClick={() => void startLink(activeProvider.id)}
              >
                {starting ? t("account.processing") : t("account.identityLinkBind", { value1: activeProvider.name })}
              </Button>
            )
          )}
        </div>
      </div>

      {linked && !canUnbind && !blocked && (
        <p id="account-identity-link-password-required" className="text-xs text-muted-foreground">
          {t("account.identityLinkPasswordRequired")}
        </p>
      )}
      {blocked && (
        <p id="account-identity-link-blocked" className="text-xs text-muted-foreground">
          {t("account.identityLinkProfileDraft")}
        </p>
      )}
      {inlineErrorKey && (
        <Alert variant="destructive">
          <CircleAlert aria-hidden="true" />
          <AlertDescription>{t(inlineErrorKey)}</AlertDescription>
        </Alert>
      )}

      <AlertDialog
        open={confirmUnbindOpen}
        title={t("account.identityLinkUnbindTitle")}
        description={t("account.identityLinkUnbindDescription", { value1: linked?.providerName ?? "" })}
        cancelLabel={t("common.cancel")}
        actionLabel={t("account.identityLinkUnbindConfirm")}
        busy={unbind.isPending}
        fallbackFocusRef={containerRef}
        onCancel={() => { if (!unbind.isPending) setConfirmUnbindOpen(false); }}
        onAction={() => { if (!unbind.isPending) unbind.mutate(); }}
      >
        {unbind.isError && (
          <p role="alert" className="text-xs text-destructive">
            {t(unbindErrorCode === "password_required" ? "account.identityLinkPasswordRequired" : "account.identityLinkUnbindFailed")}
          </p>
        )}
      </AlertDialog>
    </div>
  );
}

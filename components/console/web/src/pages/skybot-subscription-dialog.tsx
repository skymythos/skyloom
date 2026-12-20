import { useIsMutating } from "@tanstack/react-query";
import { Bot, Check, Copy, ExternalLink } from "lucide-react";
import { copyTextOrThrow } from "../lib/clipboard";
import { useEffect, useId, useRef, useState, type ReactNode, type RefObject } from "react";
import { ApiClientError } from "../api/errors";
import { ModelIcon } from "../components/model-icon";
import { PageFormField } from "../components/product/page";
import { useI18n } from "../components/use-i18n";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { SaveButton } from "../components/ui/save-button";
import { deepSeekPersonalModel, personalModelWriteKey, useSkybotPersonalModelKeys } from "../lib/skybot-personal-models";
import {
  subscriptionProviders, useSkybotSubscriptions, validSubscriptionCallbackURL,
  type CallbackSubscriptionProvider, type SubscriptionProvider,
} from "../lib/skybot-subscriptions";
import { ConnectorCategoryBadge } from "./connectors/connector-dialog-chrome";
import { SkybotProviderKeySection } from "./skybot-provider-key-section";
import { useSkybotAuthorization, type AuthorizationState } from "./use-skybot-authorization";

type Authorization = ReturnType<typeof useSkybotAuthorization>;
type Subscription = ReturnType<typeof useSkybotSubscriptions>[number];
const providerNames = { openai: "OpenAI", claude: "Claude", qwen: "Qwen", agy: "Antigravity" } as const;
const nativeOpenLabels = {
  openai: "connectors.skybot.codexOpen",
  claude: "connectors.skybot.claudeOpen",
  qwen: "connectors.skybot.qwenOpen",
  agy: "connectors.skybot.agyOpen",
} as const;
const deepSeek = deepSeekPersonalModel;

export function SkybotSubscriptionDialog({ userId, workspaceId, onClose, onOpenClaude, onOpenCodex, onOpenQwen, onOpenAgy, fallbackFocusRef }: {
  userId: string; workspaceId: string; onClose: () => void; onOpenClaude?: () => void; onOpenCodex?: () => void; onOpenQwen?: () => void; onOpenAgy?: () => void; fallbackFocusRef: RefObject<HTMLElement | null>;
}) {
  const { t } = useI18n();
  const keys = useSkybotPersonalModelKeys(userId);
  const subscriptions = useSkybotSubscriptions(workspaceId, userId);
  const authorization = useSkybotAuthorization(workspaceId, userId);
  const active = authorization.state;
  const writingKey = useIsMutating({ mutationKey: personalModelWriteKey(userId) }) > 0;
  const busy = writingKey || authorization.disconnect.isPending || active?.phase === "canceling" || active?.phase === "submitting";
  const locked = busy || Boolean(active);
  const [keyOpen, setKeyOpen] = useState(false);
  const keyContentId = useId();
  const keyExpanded = keyOpen && !active;
  const nativeOpenHandlers = { openai: onOpenCodex, claude: onOpenClaude, qwen: onOpenQwen, agy: onOpenAgy };

  return <Dialog open title={t("connectors.skybot.name")} onClose={onClose} busy={busy} closeDisabled={locked}
    fallbackFocusRef={fallbackFocusRef} className="w-full max-w-4xl" bodyClassName="text-sm leading-5 @container"
    headerLeading={<span className="grid size-10 shrink-0 place-items-center rounded-xl border border-border-card bg-surface-subtle text-muted-foreground"><Bot className="size-5" aria-hidden="true" /></span>}
    titleAside={<ConnectorCategoryBadge>{t("connectors.model")}</ConnectorCategoryBadge>}
    description={t("connectors.skybot.description")}
    footer={<Button variant="outline" disabled={locked} onClick={onClose}>{t("common.close")}</Button>}>
    <div className="grid gap-3 @lg:grid-cols-2" role="group" aria-label={t("connectors.skybot.providers")}>
      {subscriptionProviders.map((provider, index) => <SubscriptionCard key={provider} provider={provider} query={subscriptions[index]}
        authorization={authorization} locked={locked || !workspaceId || !userId}
        onOpenNative={nativeOpenHandlers[provider]}
        onAuthorize={() => { void authorization.run(provider); }} />)}
      <DeepSeekCard expanded={keyExpanded} contentId={keyContentId} onToggle={() => setKeyOpen(open => !open)} locked={locked} keys={keys} />
    </div>
    {active && <AuthorizationView key={`${active.provider}-${active.authorizationUrl ?? ""}`} state={active} name={providerNames[active.provider]}
      callbackError={authorization.callbackError} onSubmitCallback={authorization.submitCallback}
      onClearCallbackError={authorization.clearCallbackError} />}
    <div id={keyContentId} hidden={!keyExpanded} className="mt-4">
      {keyOpen && <SkybotProviderKeySection userId={userId} query={keys} />}
    </div>
  </Dialog>;
}

function SubscriptionCard({ provider, query, authorization, locked, onOpenNative, onAuthorize }: {
  provider: SubscriptionProvider; query: Subscription; authorization: Authorization; locked: boolean;
  onOpenNative?: () => void; onAuthorize: () => void;
}) {
  const { t, formatError } = useI18n();
  const name = providerNames[provider];
  const active = authorization.state?.provider === provider ? authorization.state : undefined;
  const error = authorization.failure?.provider === provider ? authorization.failure.error :
    authorization.disconnect.variables === provider ? authorization.disconnect.error : undefined;
  const disconnectError = authorization.disconnect.variables === provider && authorization.disconnect.isError;
  const connected = query.data === "connected" && !query.isError;
  const state = query.isPending ? t("common.loading") : query.isError || !query.data ? t("connectors.unknown") :
    t(`connectors.skybot.accountState.${query.data}`);
  const action = active ? "cancel" : connected ? "disconnect" : error || query.data === "failed" ? "retry" : query.data === "pending" ? "continue" : "authorize";
  const actionLabel = t(`connectors.skybot.accountAction.${action}`);
  const onAction = active ? authorization.cancel : connected ? () => authorization.disconnect.mutate(provider) : onAuthorize;
  const inUse = error instanceof ApiClientError && error.code === "skybot.subscription.in_use";

  const errorMessage = Boolean(error) && !active
    ? inUse ? t("connectors.skybot.authorizationInUse") : formatError(error, disconnectError ? "connectors.skybot.disconnectFailed" : "connectors.skybot.authorizationFailed")
    : undefined;

  const iconBrand = provider === "agy" ? "gemini" : provider;
  return <ProviderCard brand={iconBrand} name={name} state={state} ready={connected} error={errorMessage}>
    {connected && onOpenNative && !active && <Button type="button" size="sm" variant="ghost" disabled={locked} onClick={onOpenNative}>
      {t(nativeOpenLabels[provider])}
    </Button>}
    <Button type="button" size="sm" variant="outline" disabled={active ? active.phase === "canceling" : locked}
      aria-label={t("connectors.skybot.accountActionNamed", { name, action: actionLabel })}
      onClick={onAction}>{actionLabel}</Button>
  </ProviderCard>;
}

function ProviderCard({ brand, name, state, ready, error, children }: {
  brand: Exclude<SubscriptionProvider, "agy"> | "gemini" | "deepseek"; name: string; state: string; ready: boolean; error?: string; children: ReactNode;
}) {
  return <div className="min-w-0 rounded-xl border border-border-card bg-surface-subtle p-4" role="group" aria-label={name}>
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex min-w-0 items-center gap-3">
        <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-background">
          <ModelIcon iconBrand={brand} className="size-5" />
        </span>
        <div className="grid gap-0.5">
          <span className="font-semibold">{name}</span>
          <span aria-live="polite" className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
            {ready && <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-success" />}
            {state}
          </span>
        </div>
      </div>
      <div className="ms-auto flex flex-wrap items-center justify-end gap-2">{children}</div>
    </div>
    {error && <p className="mt-2 text-xs text-destructive" role="alert">{error}</p>}
  </div>;
}

function AuthorizationView({ state, name, callbackError, onSubmitCallback, onClearCallbackError }: {
  state: AuthorizationState;
  name: string;
  callbackError: unknown;
  onSubmitCallback: (callbackUrl: string) => Promise<boolean>;
  onClearCallbackError: () => void;
}) {
  const { t, formatError } = useI18n();
  const callbackId = useId();
  const callbackHelpId = `${callbackId}-help`;
  const callbackErrorId = `${callbackId}-error`;
  const inputRef = useRef<HTMLInputElement>(null);
  const [callbackUrl, setCallbackUrl] = useState("");
  const [localError, setLocalError] = useState<string>();
  const submitting = state.phase === "submitting";
  const canceling = state.phase === "canceling";
  const errorMessage = localError ?? (callbackError ? formatError(callbackError, "connectors.skybot.callbackInvalid") : undefined);

  function submitUrl(value: string) {
    setLocalError(undefined);
    void onSubmitCallback(value);
  }

  async function handlePasteAndComplete() {
    if (canceling || submitting) return;
    setLocalError(undefined);
    onClearCallbackError();
    try {
      const text = (await navigator.clipboard?.readText())?.trim() ?? "";
      if (!text) throw new Error("empty");
      setCallbackUrl(text);
      void onSubmitCallback(text);
    } catch {
      setLocalError(t("connectors.skybot.clipboardDenied"));
      inputRef.current?.focus();
    }
  }

  return <div className="mt-4 grid gap-3 rounded-xl bg-surface-subtle p-4 text-xs">
    <p role="status" className="text-muted-foreground">{t(`connectors.skybot.authorizationPhase.${state.phase}`, { name })}</p>
    {state.authorizationUrl && <div className="flex flex-wrap items-center gap-2">
      <Button asChild size="sm" variant="outline">
        <a href={state.authorizationUrl} target="_blank" rel="noopener noreferrer">
          {t("connectors.skybot.openAuthorizationPage", { name })}
          <ExternalLink aria-hidden="true" className="size-3.5" />
        </a>
      </Button>
      <CopyValueButton value={state.authorizationUrl} label={t("connectors.skybot.copyAuthorizationLink")}
        copiedLabel={t("connectors.skybot.copied")} failedLabel={t("connectors.skybot.copyFailed")} />
    </div>}
    {state.userCode && <div className="flex flex-wrap items-center gap-2">
      <span>{t("connectors.skybot.qwenCode")}</span>
      <code className="rounded bg-background px-2 py-0.5 font-mono font-medium">{state.userCode}</code>
      <CopyValueButton value={state.userCode} label={t("connectors.skybot.copyCode")}
        copiedLabel={t("connectors.skybot.copied")} failedLabel={t("connectors.skybot.copyFailed")} />
    </div>}
    {state.authorizationUrl && state.provider === "qwen" && (
      <p className="text-muted-foreground">{t("connectors.skybot.qwenExternalHelp")}</p>
    )}
    {state.authorizationUrl && state.provider !== "qwen" && (
      <form method="post" action={`/api/v1/skybot/subscriptions/${state.provider}/callback`} noValidate className="grid gap-3"
        onSubmit={event => {
          event.preventDefault();
          if (!canceling && !submitting) submitUrl(callbackUrl);
        }}>
        <PageFormField label={t("connectors.skybot.callbackUrl")} htmlFor={callbackId}>
          <Input id={callbackId} ref={inputRef} name="callbackUrl" type="url" autoComplete="off" autoCorrect="off"
            autoCapitalize="none" spellCheck={false} aria-required="true" maxLength={4096}
            placeholder={t(`connectors.skybot.callbackPlaceholder.${state.provider}`)}
            value={callbackUrl} aria-invalid={Boolean(errorMessage)}
            aria-describedby={errorMessage ? `${callbackHelpId} ${callbackErrorId}` : callbackHelpId}
            disabled={canceling || submitting}
            onChange={event => {
              setCallbackUrl(event.target.value);
              if (localError) setLocalError(undefined);
              if (callbackError) onClearCallbackError();
            }}
            onBlur={() => {
              if (callbackUrl.trim() && !validSubscriptionCallbackURL(state.provider as CallbackSubscriptionProvider, callbackUrl)) {
                setLocalError(t("connectors.skybot.callbackInvalid"));
              }
            }}
            onPaste={event => {
              const pasted = event.clipboardData?.getData("text") ?? "";
              if (!validSubscriptionCallbackURL(state.provider as CallbackSubscriptionProvider, pasted)) return;
              event.preventDefault();
              setCallbackUrl(pasted);
              onClearCallbackError();
              submitUrl(pasted);
            }} />
        </PageFormField>
        <p id={callbackHelpId} className="text-muted-foreground">{t("connectors.skybot.callbackHelp")}</p>
        {errorMessage && <p id={callbackErrorId} role="alert" className="text-xs text-destructive">{errorMessage}</p>}
        <div className="flex flex-wrap items-center gap-2">
          <SaveButton size="sm" pending={submitting} disabled={canceling || submitting}>
            {t("connectors.skybot.completeAuthorization")}
          </SaveButton>
          <Button type="button" size="sm" variant="outline" disabled={canceling || submitting}
            onClick={() => void handlePasteAndComplete()}>
            {t("connectors.skybot.pasteAndComplete")}
          </Button>
        </div>
      </form>
    )}
  </div>;
}

function CopyValueButton({ value, label, copiedLabel, failedLabel }: {
  value: string; label: string; copiedLabel: string; failedLabel: string;
}) {
  const [feedback, setFeedback] = useState<"copied" | "failed">();
  const [announcement, setAnnouncement] = useState("");
  const timer = useRef<number>(undefined);

  useEffect(() => () => window.clearTimeout(timer.current), []);

  function announce(message: string) {
    setAnnouncement(previous => (previous === message ? `${message}\u00A0` : message));
  }

  async function handleCopy() {
    window.clearTimeout(timer.current);
    try {
      await copyTextOrThrow(value);
      setFeedback("copied");
      announce(copiedLabel);
      timer.current = window.setTimeout(() => { setFeedback(undefined); }, 2_000);
    } catch {
      setFeedback("failed");
      announce(failedLabel);
    }
  }

  return <>
    <Button type="button" size="sm" variant="outline" onClick={() => void handleCopy()}>
      {feedback === "copied" ? <Check aria-hidden="true" className="size-3.5" /> : <Copy aria-hidden="true" className="size-3.5" />}
      {feedback === "copied" ? copiedLabel : label}
    </Button>
    {feedback === "failed" && <span className="text-destructive">{failedLabel}</span>}
    <span role="status" aria-live="polite" className="sr-only">{announcement}</span>
  </>;
}

function DeepSeekCard({ expanded, contentId, onToggle, locked, keys }: {
  expanded: boolean; contentId: string; onToggle: () => void; locked: boolean; keys: ReturnType<typeof useSkybotPersonalModelKeys>;
}) {
  const { t } = useI18n();
  const credential = keys.data?.find(key => key.gatewayId === deepSeek.keys[0]);
  const saved = keys.isSuccess && !!credential?.configured && !credential.needsReauthorization;
  const label = keys.isPending ? "common.loading" : keys.isError ? "connectors.unknown" :
    credential?.needsReauthorization ? "connectors.personal.reauthorize" : saved ? "connectors.skybot.configured" : "connectors.skybot.notAuthorized";
  return <ProviderCard brand="deepseek" name={deepSeek.name} state={t(label)} ready={saved}>
    <Button type="button" variant="outline" size="sm" aria-expanded={expanded} aria-controls={contentId} disabled={locked}
      aria-label={t(expanded ? "connectors.skybot.collapseProvider" : "connectors.configureNamed", { name: deepSeek.name })}
      onClick={onToggle}>{t(expanded ? "connectors.skybot.collapse" : "connectors.configure")}</Button>
  </ProviderCard>;
}

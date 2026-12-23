import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { ExternalLink, KeyRound } from "lucide-react";
import { ChatCopyButton } from "./chat-message-presentation";
import { PageDisclosureSection, PageField, PageSection } from "./product/page";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";
import { formatTranslatedError } from "../lib/i18n-errors";
import {
  createLocalConnectorPairing,
  getSkyBotOpenSourceUrl,
  type LocalConnectorPairingCode,
} from "../lib/local-connector-api";

function useLocalConnectorSetupState(serverUrl?: string) {
  const [pairing, setPairing] = useState<LocalConnectorPairingCode | null>(null);

  const pairMutation = useMutation({
    mutationFn: () => createLocalConnectorPairing(),
    onSuccess: (data) => setPairing(data),
  });

  const resolvedOrigin = serverUrl ?? (typeof window !== "undefined" ? window.location.origin : "https://fusion.local");
  const deepLinkUrl = pairing
    ? `skymythos-connector://pair?server=${encodeURIComponent(resolvedOrigin)}&code=${encodeURIComponent(pairing.code)}`
    : null;

  return {
    pairing,
    pairMutation,
    openSourceUrl: getSkyBotOpenSourceUrl(),
    resolvedOrigin,
    deepLinkUrl,
  };
}

type SetupState = ReturnType<typeof useLocalConnectorSetupState>;

function GeneratePairingCodeButton({ setup }: { setup: SetupState }) {
  const { t } = useI18n();
  const labelKey = setup.pairMutation.isPending
    ? "skybot.localConnector.generatingCode"
    : setup.pairing
      ? "skybot.localConnector.regenerateCode"
      : "skybot.localConnector.generateCode";
  return (
    <Button
      type="button"
      variant="secondary"
      size="sm"
      disabled={setup.pairMutation.isPending}
      onClick={() => setup.pairMutation.mutate()}
    >
      <KeyRound size={14} aria-hidden="true" />
      {t(labelKey)}
    </Button>
  );
}

function DownloadActionRow({ setup, showPairButton }: { setup: SetupState; showPairButton: boolean }) {
  const { t } = useI18n();
  return (
    <div className="grid gap-3">
      <div className="flex flex-wrap items-center gap-3">
        <Button asChild variant="outline" size="sm">
          <a href={setup.openSourceUrl} target="_blank" rel="noopener noreferrer">
            <ExternalLink size={14} aria-hidden="true" />
            {t("skybot.localConnector.downloadDesktop")}
          </a>
        </Button>
        {showPairButton && <GeneratePairingCodeButton setup={setup} />}
      </div>

      <p className="m-0 text-xs leading-5 text-muted-foreground">
        {t("skybot.localConnector.desktopAvailableHint")}
      </p>
    </div>
  );
}

function PairingDetailsBlock({ setup }: { setup: SetupState }) {
  const { t } = useI18n();
  return (
    <div className="grid gap-4">
      {setup.pairing && setup.deepLinkUrl && (
        <div className="grid gap-3">
          <div className="flex flex-wrap items-center gap-3">
            <Button asChild size="sm">
              <a href={setup.deepLinkUrl}>
                <ExternalLink size={14} aria-hidden="true" />
                {t("skybot.localConnector.openDesktopPair")}
              </a>
            </Button>
          </div>
          <div className="border-y border-border">
            <PageField label={t("skybot.localConnector.serverUrlLabel")}>
              <div className="flex min-w-0 items-center justify-between gap-2">
                <code className="min-w-0 truncate font-mono text-xs select-all">{setup.resolvedOrigin}</code>
                <ChatCopyButton text={setup.resolvedOrigin} label={t("skybot.localConnector.copyServerUrl")} />
              </div>
            </PageField>
            <PageField label={t("skybot.localConnector.pairingCodeLabel")}>
              <div className="flex min-w-0 items-center justify-between gap-2">
                <code className="min-w-0 truncate font-mono text-xs font-semibold select-all">{setup.pairing.code}</code>
                <ChatCopyButton text={setup.pairing.code} label={t("skybot.localConnector.copyPairingCode")} />
              </div>
            </PageField>
          </div>
          <p className="m-0 text-xs leading-5 text-muted-foreground">
            {t("skybot.localConnector.manualAppPairHint")}
          </p>
        </div>
      )}

      {setup.pairMutation.isError && (
        <p role="alert" className="m-0 text-sm text-destructive">
          {formatTranslatedError(t, setup.pairMutation.error, "skybot.localConnector.pairGenerateFailed")}
        </p>
      )}
    </div>
  );
}

/** 已配对离线弹窗内的紧凑客户端下载条。 */
export function LocalConnectorDownloadBar({ serverUrl }: { serverUrl?: string }) {
  const setup = useLocalConnectorSetupState(serverUrl);
  return <DownloadActionRow setup={setup} showPairButton={false} />;
}

/** 已配对状态下的客户端下载与换机重绑分区：离线双栏常驻，在线默认折叠。 */
export function LocalConnectorPairedDownloadSection({
  online,
  serverUrl,
  unpairPending = false,
  onUnpair,
}: {
  online: boolean;
  serverUrl?: string;
  unpairPending?: boolean;
  onUnpair?: () => void;
}) {
  const { t } = useI18n();
  const setup = useLocalConnectorSetupState(serverUrl);

  if (online) {
    return (
      <PageDisclosureSection
        title={t("skybot.localConnector.clientUpdateDisclosureTitle")}
        summary={t("skybot.localConnector.clientUpdateDisclosureSummary")}
      >
        <div className="grid gap-4 @3xl:grid-cols-12">
          <div className="grid gap-3 @3xl:col-span-7">
            <p className="m-0 text-xs text-muted-foreground">{t("skybot.localConnector.clientUpdateDisclosureDesc")}</p>
            <DownloadActionRow setup={setup} showPairButton={false} />
          </div>
          <div className="grid content-start gap-3 @3xl:col-span-5 @3xl:border-l @3xl:border-border-soft @3xl:pl-8">
            <h3 className="m-0 text-sm font-semibold text-foreground">{t("skybot.localConnector.rebindSectionTitle")}</h3>
            <p className="m-0 text-xs leading-5 text-muted-foreground">{t("skybot.localConnector.rebindReplaceHint")}</p>
            <div className="flex flex-wrap items-center gap-3">
              <GeneratePairingCodeButton setup={setup} />
              {onUnpair && (
                <Button type="button" size="xs" variant="ghost" className="text-destructive" disabled={unpairPending} onClick={onUnpair}>
                  {t("skybot.localConnector.unpairDevice")}
                </Button>
              )}
            </div>
            <PairingDetailsBlock setup={setup} />
          </div>
        </div>
      </PageDisclosureSection>
    );
  }

  return (
    <section className="grid min-w-0 grid-cols-1 gap-8 border-t border-border pt-5 @3xl:grid-cols-12">
      <div className="min-w-0 space-y-3 @3xl:col-span-7">
        <h2 className="m-0 text-sm font-semibold text-foreground">{t("skybot.localConnector.desktopDownloadSectionTitle")}</h2>
        <p className="m-0 text-xs leading-5 text-muted-foreground">{t("skybot.localConnector.desktopDownloadSectionDesc")}</p>
        <DownloadActionRow setup={setup} showPairButton={false} />
      </div>
      <div className="min-w-0 space-y-3 @3xl:col-span-5 @3xl:border-l @3xl:border-border-soft @3xl:pl-8">
        <div className="flex flex-wrap items-baseline gap-2">
          <h2 className="m-0 text-sm font-semibold text-foreground">{t("skybot.localConnector.rebindSectionTitle")}</h2>
          <span className="text-xs text-muted-foreground">{t("skybot.localConnector.rebindDisclosureSummary")}</span>
        </div>
        <p className="m-0 text-xs leading-5 text-muted-foreground">{t("skybot.localConnector.rebindReplaceHint")}</p>
        <div className="flex flex-wrap items-center gap-3">
          <GeneratePairingCodeButton setup={setup} />
          {onUnpair && (
            <Button type="button" size="xs" variant="ghost" className="text-destructive" disabled={unpairPending} onClick={onUnpair}>
              {t("skybot.localConnector.unpairDevice")}
            </Button>
          )}
        </div>
        <PairingDetailsBlock setup={setup} />
      </div>
    </section>
  );
}

export function LocalConnectorSetupGuide({
  title,
  description,
  serverUrl,
}: {
  title?: string;
  description?: string;
  serverUrl?: string;
}) {
  const { t } = useI18n();
  const setup = useLocalConnectorSetupState(serverUrl);

  return (
    <PageSection title={title ?? t("skybot.localConnector.setupTitle")} description={description ?? t("skybot.localConnector.setupDesc")}>
      <div className="grid gap-4">
        <DownloadActionRow setup={setup} showPairButton />
        <PairingDetailsBlock setup={setup} />
        <p className="m-0 text-sm leading-6 text-muted-foreground">
          {t("skybot.localConnector.afterPairHint")}
        </p>
      </div>
    </PageSection>
  );
}

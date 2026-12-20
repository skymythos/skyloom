import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Cloud, Folder, FolderOpen, Laptop, Wifi, WifiOff } from "lucide-react";
import { Link } from "react-router-dom";
import {
  getLocalConnectorStatus,
  localConnectorQueryKey,
  saveLocalConnectorWorkspaces,
  unpairLocalConnector,
} from "../lib/local-connector-api";
import { formatTranslatedError } from "../lib/i18n-errors";
import { adaptivePollInterval } from "../lib/query-feedback";
import type { DevelopmentEnvironment } from "../lib/types";
import { LocalConnectorPairDialog } from "./local-connector-pair-dialog";
import { LocalConnectorPairedDownloadSection, LocalConnectorSetupGuide } from "./local-connector-setup-guide";
import { PageSection } from "./product/page";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

export function PersonalEnvironmentConnectorPanel({
  environment,
  workspaceId,
}: {
  environment: DevelopmentEnvironment;
  workspaceId?: string;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [pairOpen, setPairOpen] = useState(false);
  const isWorkstation = environment.tier !== "companion";

  const statusQuery = useQuery({
    queryKey: localConnectorQueryKey,
    queryFn: getLocalConnectorStatus,
    enabled: !isWorkstation,
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: () => !isWorkstation }),
  });

  const removeDirMutation = useMutation({
    mutationFn: ({ revision, nextDirs }: { revision: number; nextDirs: NonNullable<typeof statusQuery.data>["dispatchedDirectories"] }) =>
      saveLocalConnectorWorkspaces(revision, nextDirs),
    onSuccess: (next) => client.setQueryData(localConnectorQueryKey, next),
  });

  const unpairMutation = useMutation({
    mutationFn: unpairLocalConnector,
    onSuccess: () => client.invalidateQueries({ queryKey: localConnectorQueryKey }),
  });

  if (isWorkstation) {
    return (
      <div className="max-w-3xl space-y-5">
        <div className="flex items-start gap-3">
          <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground">
            <Cloud size={18} aria-hidden="true" />
          </span>
          <div className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="m-0 text-sm font-semibold text-foreground">{t("skybot.localConnector.panelDisabledTitle")}</h2>
              <Badge tone="info">{t("skybot.localConnector.cloudOnlyBadge")}</Badge>
            </div>
            <p className="m-0 text-xs leading-5 text-muted-foreground">{t("skybot.localConnector.panelDisabledDesc")}</p>
          </div>
        </div>
        <div className="border-t border-border pt-4 text-xs leading-6 text-muted-foreground">
          {t("skybot.localConnector.panelDisabledHint")}
        </div>
      </div>
    );
  }

  const status = statusQuery.data;
  const paired = Boolean(status?.paired);
  const online = Boolean(status?.online);
  const dirs = status?.dispatchedDirectories ?? [];
  const actionError = removeDirMutation.error ?? unpairMutation.error;

  if (!paired) {
    return (
      <div className="grid min-w-0 gap-6">
        <div className="flex items-start gap-3.5">
          <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-info-soft text-info">
            <Laptop size={18} aria-hidden="true" />
          </span>
          <div className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="m-0 text-sm font-semibold text-foreground">{t("skybot.localConnector.notPairedYet")}</h2>
              <Badge tone="muted">{t("skybot.localConnector.unpairedBadge")}</Badge>
            </div>
            <p className="m-0 max-w-3xl text-xs leading-5 text-muted-foreground">{t("skybot.localConnector.panelDesc")}</p>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-5 @2xl:grid-cols-3">
          <div className="border-t-2 border-info pt-2.5">
            <span className="block text-2xs font-semibold tracking-wide text-info">{t("skybot.localConnector.step1Label")}</span>
            <p className="mt-1 mb-0.5 text-sm font-semibold text-foreground">{t("skybot.localConnector.step1Title")}</p>
            <p className="m-0 text-xs leading-5 text-muted-foreground">{t("skybot.localConnector.step1Desc")}</p>
          </div>
          <div className="border-t-2 border-border pt-2.5">
            <span className="block text-2xs font-semibold tracking-wide text-muted-foreground">{t("skybot.localConnector.step2Label")}</span>
            <p className="mt-1 mb-0.5 text-sm font-semibold text-foreground">{t("skybot.localConnector.step2Title")}</p>
            <p className="m-0 text-xs leading-5 text-muted-foreground">{t("skybot.localConnector.step2Desc")}</p>
          </div>
          <div className="border-t-2 border-border pt-2.5">
            <span className="block text-2xs font-semibold tracking-wide text-muted-foreground">{t("skybot.localConnector.step3Label")}</span>
            <p className="mt-1 mb-0.5 text-sm font-semibold text-foreground">{t("skybot.localConnector.step3Title")}</p>
            <p className="m-0 text-xs leading-5 text-muted-foreground">{t("skybot.localConnector.step3Desc")}</p>
          </div>
        </div>

        {!statusQuery.isLoading && <LocalConnectorSetupGuide />}
      </div>
    );
  }

  return (
    <div className="grid min-w-0 gap-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="flex min-w-0 flex-1 items-start gap-3.5">
          <span className={`grid size-9 shrink-0 place-items-center rounded-lg ${online ? "bg-success-soft text-success" : "bg-warning-soft text-warning"}`}>
            <Laptop size={18} aria-hidden="true" />
          </span>
          <div className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-sm font-semibold text-foreground">
                {status?.deviceName || status?.deviceId || t("skybot.localConnector.notPairedYet")}
              </span>
              {status?.deviceId && status.deviceName && (
                <code className="font-mono text-xs text-muted-foreground">{status.deviceId}</code>
              )}
              <Badge tone={online ? "success" : "warning"}>
                {online ? <Wifi size={12} aria-hidden="true" /> : <WifiOff size={12} aria-hidden="true" />}
                {t(online ? "skybot.localConnector.onlineBadge" : "skybot.localConnector.offlineBadge")}
              </Badge>
            </div>
            <p className="m-0 text-xs leading-5 text-muted-foreground">
              {online
                ? t("skybot.localConnector.onlineSummary", { count: dirs.length })
                : t("skybot.localConnector.offlineSummary")}
            </p>
          </div>
        </div>

        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {workspaceId && (
            <Button asChild variant="outline" size="sm">
              <Link to={`/w/${encodeURIComponent(workspaceId)}/my-ai?section=skybot&tab=import`}>
                {t("skybot.localConnector.syncLocalConfigAction")}
              </Link>
            </Button>
          )}
          <Button type="button" size="sm" variant={online ? "default" : "outline"} onClick={() => setPairOpen(true)}>
            <FolderOpen size={14} aria-hidden="true" />
            {t(online ? "skybot.localConnector.manageAction" : "skybot.localConnector.inspectAction")}
          </Button>
        </div>
      </div>

      <PageSection
        title={t("skybot.localConnector.dispatchedDirsCountTitle", { count: dirs.length })}
        description={t("skybot.localConnector.dispatchedDirsIsolationDesc")}
        actions={
          online ? (
            <Button type="button" size="xs" variant="outline" onClick={() => setPairOpen(true)}>
              {t("skybot.localConnector.addLocalDirAction")}
            </Button>
          ) : undefined
        }
      >
        {dirs.length === 0 ? (
          <p className="m-0 border-y border-border-soft py-5 text-center text-xs text-muted-foreground">
            {t("skybot.localConnector.noDispatchedDirs")}
          </p>
        ) : (
          <ul className="m-0 list-none divide-y divide-border-soft border-y border-border-soft p-0">
            {dirs.map((dir) => (
              <li key={dir.id || dir.path} className="flex items-center justify-between gap-3 py-3">
                <div className="flex min-w-0 flex-1 items-center gap-3">
                  <span className="grid size-8 shrink-0 place-items-center rounded-md bg-muted text-muted-foreground">
                    <Folder size={14} aria-hidden="true" />
                  </span>
                  <div className="min-w-0 flex-1">
                    <code className="block truncate font-mono text-xs font-medium text-foreground">{dir.path}</code>
                    <span className="mt-0.5 block text-xs text-muted-foreground">
                      {t(online ? "skybot.localConnector.dirOnlineHint" : "skybot.localConnector.dirOfflineHint")}
                    </span>
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <Badge tone={online ? "success" : "muted"}>
                    {t(online ? "skybot.localConnector.dirMountedBadge" : "skybot.localConnector.dirRetainedBadge")}
                  </Badge>
                  {online && status && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      className="text-destructive"
                      disabled={removeDirMutation.isPending}
                      aria-label={t("skybot.localConnector.removeDirAria", { path: dir.path })}
                      onClick={() =>
                        removeDirMutation.mutate({
                          revision: status.revision,
                          nextDirs: dirs.filter((item) => item.path !== dir.path),
                        })
                      }
                    >
                      {t("skybot.localConnector.remove")}
                    </Button>
                  )}
                </div>
              </li>
            ))}
          </ul>
        )}
      </PageSection>

      {actionError && (
        <p role="alert" className="m-0 text-xs text-destructive">
          {formatTranslatedError(t, actionError, "skybot.localConnector.operationFailed")}
        </p>
      )}

      {!statusQuery.isLoading && (
        <LocalConnectorPairedDownloadSection
          online={online}
          unpairPending={unpairMutation.isPending}
          onUnpair={() => unpairMutation.mutate()}
        />
      )}
      {pairOpen && <LocalConnectorPairDialog open={pairOpen} onClose={() => setPairOpen(false)} />}
    </div>
  );
}

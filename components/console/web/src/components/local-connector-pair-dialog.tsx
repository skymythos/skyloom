import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Folder, FolderOpen, Laptop, ShieldAlert, Trash2, Unplug, Wifi, WifiOff } from "lucide-react";
import { Dialog } from "./ui/dialog";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";
import { adaptivePollInterval } from "../lib/query-feedback";
import { formatTranslatedError } from "../lib/i18n-errors";
import type { Translator } from "../lib/i18n";
import { LocalConnectorDownloadBar, LocalConnectorSetupGuide } from "./local-connector-setup-guide";
import {
  browseLocalConnectorDirectories,
  getLocalConnectorStatus,
  localConnectorQueryKey,
  pickLocalConnectorDirectory,
  saveLocalConnectorWorkspaces,
  unpairLocalConnector,
  type LocalConnectorBrowseResult,
  type LocalConnectorDirectory,
  type LocalConnectorStatus,
} from "../lib/local-connector-api";

export function LocalConnectorPairDialog({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const statusQuery = useQuery({
    queryKey: localConnectorQueryKey,
    queryFn: getLocalConnectorStatus,
    enabled: open,
    refetchInterval: adaptivePollInterval({ baseMs: 4_000, maxMs: 30_000, when: () => open }),
  });

  const [headlessPath, setHeadlessPath] = useState<string | null>(null);
  const browseQuery = useQuery({
    queryKey: ["skybot-local-connector", "browse", headlessPath],
    queryFn: () => browseLocalConnectorDirectories(headlessPath ?? undefined),
    enabled: open && headlessPath !== null,
  });

  const refreshStatus = async (next?: LocalConnectorStatus) => {
    if (next) {
      client.setQueryData(localConnectorQueryKey, next);
    } else {
      await client.invalidateQueries({ queryKey: localConnectorQueryKey });
    }
  };

  const saveWorkspaces = useMutation({
    mutationFn: ({ revision, dirs }: { revision: number; dirs: LocalConnectorDirectory[] }) =>
      saveLocalConnectorWorkspaces(revision, dirs),
    onSuccess: (next) => refreshStatus(next),
  });

  const pickMutation = useMutation({
    mutationFn: () => pickLocalConnectorDirectory(t("skybot.localConnector.pickPrompt")),
    onSuccess: (picked) => {
      if (picked.headlessFallbackRequired) {
        setHeadlessPath("");
        return;
      }
      if (picked.cancelled || !picked.path || !statusQuery.data) return;
      const current = statusQuery.data;
      if (current.dispatchedDirectories.some((d) => d.path === picked.path)) return;
      const nextDirs: LocalConnectorDirectory[] = [
        ...current.dispatchedDirectories,
        { id: "", path: picked.path, label: picked.label || picked.path, branch: picked.branch },
      ];
      saveWorkspaces.mutate({ revision: current.revision, dirs: nextDirs });
    },
  });

  const unpairMutation = useMutation({
    mutationFn: unpairLocalConnector,
    onSuccess: () => {
      setHeadlessPath(null);
      void refreshStatus();
    },
  });

  const status = statusQuery.data;
  const busy = saveWorkspaces.isPending || pickMutation.isPending || unpairMutation.isPending;
  const actionError = pickMutation.error ?? saveWorkspaces.error ?? unpairMutation.error;

  return (
    <Dialog
      open={open}
      title={dialogTitleForState(t, status?.state)}
      eyebrow={t("skybot.localConnector.dialogEyebrow")}
      onClose={onClose}
      closeDisabled={busy}
      footer={<Button type="button" variant="outline" onClick={onClose}>{t("skybot.localConnector.close")}</Button>}
    >
      <div className="grid gap-5 text-sm leading-6">
        {statusQuery.isLoading ? (
          <p role="status" className="text-muted-foreground">{t("skybot.localConnector.loadingStatus")}</p>
        ) : statusQuery.isError || !status ? (
          <div role="alert" className="grid gap-3">
            <p className="text-destructive">{t("skybot.localConnector.loadFailed")}</p>
            <Button type="button" variant="outline" size="sm" onClick={() => void statusQuery.refetch()}>
              {t("skybot.localConnector.recheck")}
            </Button>
          </div>
        ) : status.state === "disabled_workstation" ? (
          <div className="border-l-2 border-warning bg-warning-soft px-4 py-3 text-sm leading-6">
            <strong className="block font-semibold">{t("skybot.localConnector.workstationActiveTitle")}</strong>
            <p className="mt-1 mb-0 text-muted-foreground">{t("skybot.localConnector.workstationActiveDesc")}</p>
          </div>
        ) : status.state === "unpaired" ? (
          <>
            <SecurityRedlineBanner />
            <LocalConnectorSetupGuide />
          </>
        ) : status.state === "offline" ? (
          <OfflinePanel status={status} busy={busy} onUnpair={() => unpairMutation.mutate()} />
        ) : (
          <OnlinePanel
            status={status}
            busy={busy}
            headless={headlessPath !== null}
            browseResult={browseQuery.data}
            browseLoading={browseQuery.isFetching}
            onPickNative={() => { setHeadlessPath(null); pickMutation.mutate(); }}
            onBrowsePath={(path) => setHeadlessPath(path)}
            onAuthorizePath={(path, label, branch) => {
              const nextDirs: LocalConnectorDirectory[] = [
                ...status.dispatchedDirectories,
                { id: "", path, label, branch },
              ];
              setHeadlessPath(null);
              saveWorkspaces.mutate({ revision: status.revision, dirs: nextDirs });
            }}
            onRemoveDir={(path) => {
              const nextDirs = status.dispatchedDirectories.filter((d) => d.path !== path);
              saveWorkspaces.mutate({ revision: status.revision, dirs: nextDirs });
            }}
            onUnpair={() => unpairMutation.mutate()}
          />
        )}

        {actionError && (
          <p role="alert" className="m-0 text-sm text-destructive">
            {formatTranslatedError(t, actionError, "skybot.localConnector.operationFailed")}
          </p>
        )}
      </div>
    </Dialog>
  );
}

function dialogTitleForState(t: Translator, state?: LocalConnectorStatus["state"]) {
  switch (state) {
    case "online":
      return t("skybot.localConnector.titleOnline");
    case "offline":
      return t("skybot.localConnector.titleOffline");
    case "disabled_workstation":
      return t("skybot.localConnector.titleWorkstation");
    default:
      return t("skybot.localConnector.titleUnpaired");
  }
}

function SecurityRedlineBanner() {
  const { t } = useI18n();
  return (
    <div className="border-l-2 border-border bg-muted px-4 py-3 text-sm leading-6">
      <strong className="flex items-center gap-2 font-semibold">
        <ShieldAlert size={15} aria-hidden="true" />
        {t("skybot.localConnector.redlineTitle")}
      </strong>
      <p className="mt-1 mb-0 text-muted-foreground">{t("skybot.localConnector.redlineDesc")}</p>
    </div>
  );
}

function OfflinePanel({ status, busy, onUnpair }: { status: LocalConnectorStatus; busy: boolean; onUnpair: () => void }) {
  const { t } = useI18n();
  const device = status.deviceName || t("skybot.localConnector.pairedDeviceFallback");
  return (
    <div className="grid gap-4">
      <div className="flex items-start justify-between gap-3 border-y border-border py-4">
        <div className="flex items-start gap-3">
          <WifiOff size={18} className="mt-1 shrink-0 text-warning" aria-hidden="true" />
          <div>
            <p className="m-0 font-semibold">{t("skybot.localConnector.offlineStatusSuffix", { device })}</p>
            <p className="mt-1 mb-0 text-muted-foreground">{t("skybot.localConnector.offlineReconnectHint")}</p>
          </div>
        </div>
        <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={onUnpair}>
          <Unplug size={14} aria-hidden="true" />
          {t("skybot.localConnector.unpairDevice")}
        </Button>
      </div>
      <AuthorizedDirectoryList directories={status.dispatchedDirectories} readonly />
      <div className="grid gap-2.5 border-t border-border pt-4">
        <h3 className="m-0 text-xs font-semibold">{t("skybot.localConnector.dialogOfflineDownloadTitle")}</h3>
        <p className="m-0 text-xs text-muted-foreground">{t("skybot.localConnector.dialogOfflineDownloadDesc")}</p>
        <LocalConnectorDownloadBar />
      </div>
    </div>
  );
}

function OnlinePanel({
  status,
  busy,
  headless,
  browseResult,
  browseLoading,
  onPickNative,
  onBrowsePath,
  onAuthorizePath,
  onRemoveDir,
  onUnpair,
}: {
  status: LocalConnectorStatus;
  busy: boolean;
  headless: boolean;
  browseResult?: LocalConnectorBrowseResult;
  browseLoading: boolean;
  onPickNative: () => void;
  onBrowsePath: (path: string) => void;
  onAuthorizePath: (path: string, label: string, branch?: string) => void;
  onRemoveDir: (path: string) => void;
  onUnpair: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="grid gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3 border-y border-border py-4">
        <div className="flex items-center gap-2.5">
          <Laptop size={16} aria-hidden="true" />
          <span className="font-semibold">{status.deviceName || status.deviceId}</span>
          <span className="inline-flex items-center gap-1 rounded-full bg-success-soft px-2 py-0.5 text-xs font-medium text-success">
            <Wifi size={12} aria-hidden="true" />
            {t("skybot.localConnector.onlineBadge")}
          </span>
        </div>
        <div className="flex items-center gap-2">
          <Button type="button" size="sm" disabled={busy} onClick={onPickNative}>
            <FolderOpen size={14} aria-hidden="true" />
            {t("skybot.localConnector.pickFolderButton")}
          </Button>
          <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={onUnpair}>
            <Unplug size={14} aria-hidden="true" />
            {t("skybot.localConnector.unpairDevice")}
          </Button>
        </div>
      </div>

      {headless && (
        <div className="grid gap-3 rounded-lg border border-border p-3">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-semibold text-muted-foreground">
              {t("skybot.localConnector.headlessHeader", { path: browseResult?.currentPath ?? "~" })}
            </span>
            {browseResult?.parentPath && browseResult.parentPath !== browseResult.currentPath && (
              <Button type="button" variant="ghost" size="sm" disabled={browseLoading} onClick={() => onBrowsePath(browseResult.parentPath)}>
                {t("skybot.localConnector.parentDir")}
              </Button>
            )}
          </div>
          {browseLoading ? (
            <p className="m-0 text-xs text-muted-foreground">{t("skybot.localConnector.loadingDirs")}</p>
          ) : (
            <ul className="m-0 grid max-h-52 list-none gap-1 overflow-auto p-0">
              {(browseResult?.entries ?? []).map((entry) => (
                <li key={entry.path} className="flex items-center justify-between gap-2 rounded-md px-2 py-1.5 hover:bg-muted">
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    disabled={browseLoading || busy}
                    className="h-auto min-w-0 flex-1 justify-start gap-2 px-1.5 py-1 text-left font-normal"
                    onClick={() => onBrowsePath(entry.path)}
                  >
                    <Folder size={14} className="shrink-0 text-muted-foreground" aria-hidden="true" />
                    <span className="truncate font-mono text-xs">{entry.name}</span>
                    {entry.branch && <span className="text-xs text-muted-foreground">({entry.branch})</span>}
                  </Button>
                  <Button type="button" variant="outline" size="sm" disabled={busy} onClick={() => onAuthorizePath(entry.path, entry.name, entry.branch)}>
                    {t("skybot.localConnector.authorizeAndDispatch")}
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      <AuthorizedDirectoryList directories={status.dispatchedDirectories} busy={busy} onRemove={onRemoveDir} />
    </div>
  );
}

function AuthorizedDirectoryList({
  directories,
  readonly = false,
  busy = false,
  onRemove,
}: {
  directories: LocalConnectorDirectory[];
  readonly?: boolean;
  busy?: boolean;
  onRemove?: (path: string) => void;
}) {
  const { t } = useI18n();
  if (directories.length === 0) {
    return <p className="m-0 text-sm text-muted-foreground">{t("skybot.localConnector.noDispatchedDirs")}</p>;
  }
  return (
    <div className="grid gap-2">
      <h3 className="m-0 text-sm font-semibold">{t("skybot.localConnector.dispatchedDirsTitle")}</h3>
      <ul className="m-0 list-none divide-y divide-border border-y border-border p-0">
        {directories.map((dir) => (
          <li key={dir.path} className="flex items-center justify-between gap-3 py-2.5">
            <div className="min-w-0 flex items-center gap-2">
              <Folder size={14} className="shrink-0 text-muted-foreground" aria-hidden="true" />
              <span className="truncate font-mono text-xs">{dir.path}</span>
              {dir.branch && <span className="text-xs text-muted-foreground">{dir.branch}</span>}
            </div>
            {!readonly && onRemove && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                disabled={busy}
                aria-label={t("skybot.localConnector.removeDirAria", { path: dir.path })}
                onClick={() => onRemove(dir.path)}
              >
                <Trash2 size={14} aria-hidden="true" />
                {t("skybot.localConnector.remove")}
              </Button>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

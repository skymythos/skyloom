import { lazy, Suspense, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { adaptivePollInterval } from "../lib/query-feedback";
import { Check, ChevronDown, Cloud, Laptop } from "lucide-react";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Popover, PopoverContent, PopoverTrigger, SelectionPopover, SelectionPopoverContent } from "./ui/popover";
import { useI18n } from "./use-i18n";
const LazyLocalConnectorPairDialog = lazy(() =>
  import("./local-connector-pair-dialog").then((module) => ({
    default: module.LocalConnectorPairDialog,
  })),
);
import { getLocalConnectorStatus, localConnectorQueryKey, saveLocalConnectorWorkspaces } from "../lib/local-connector-api";
import { startDevelopmentEnvironment, stopDevelopmentEnvironment } from "../lib/http-api";
import { cn } from "../lib/utils";
import type { AgentEnvironmentState } from "../lib/agent-environment-readiness";
import type { DevelopmentEnvironment } from "../lib/types";

const LazyResourceUpgradeDialog = lazy(() =>
  import("./development-environment-resource-upgrade-dialog").then((module) => ({
    default: module.DevelopmentEnvironmentResourceUpgradeDialog,
  })),
);

export interface LocalConnectorTargetBarProps {
  enabled: boolean;
  environment?: DevelopmentEnvironment;
  environmentState?: AgentEnvironmentState;
  wakingEnvironment?: boolean;
  onWakeEnvironment?: () => void;
}

function formatEnvironmentSpec(environment: DevelopmentEnvironment): string {
  const cpu = environment.cpuLimitMillis ?? environment.cpuMillis;
  const memory = environment.memoryLimitMiB ?? environment.memoryMiB;
  const cpuText = cpu % 1000 === 0 ? `${cpu / 1000}C` : `${cpu}m`;
  const memText = memory % 1024 === 0 ? `${memory / 1024}G` : `${memory}M`;
  return `${cpuText}${memText}`;
}

function EnvironmentStatusPill({
  environment,
  environmentState,
  wakingEnvironment,
  onWakeEnvironment,
}: {
  environment: DevelopmentEnvironment;
  environmentState?: AgentEnvironmentState;
  wakingEnvironment?: boolean;
  onWakeEnvironment?: () => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [open, setOpen] = useState(false);
  const [upgradeOpen, setUpgradeOpen] = useState(false);
  const tier = environment.tier === "companion" ? "companion" : "workstation";
  const stopped = environmentState === "stopped";
  const waking = Boolean(wakingEnvironment || environmentState === "starting");
  const spec = formatEnvironmentSpec(environment);
  const labelKey = tier === "companion"
    ? (waking ? "skybot.localConnector.envCompanionWaking" : stopped ? "skybot.localConnector.envCompanionStopped" : "skybot.localConnector.envCompanionCompact")
    : (waking ? "skybot.localConnector.envWorkstationWaking" : stopped ? "skybot.localConnector.envWorkstationStopped" : "skybot.localConnector.envWorkstationCompact");
  const showDot = tier === "workstation" || stopped || waking;
  const dotClass = waking ? "bg-warning" : stopped ? "bg-muted-foreground" : "bg-success";

  return (
    <>
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <Button
            type="button"
            variant="ghost"
            size="xs"
            className={cn(
              "max-w-48 font-normal",
              (stopped || waking) ? "bg-warning-soft text-warning hover:bg-warning-soft" : "text-muted-foreground hover:text-foreground",
            )}
          >
            {showDot && <span className={cn("size-2 shrink-0 rounded-full", dotClass)} aria-hidden="true" />}
            {tier === "companion" ? <Laptop size={12} aria-hidden="true" /> : <Cloud size={12} aria-hidden="true" />}
            <span className="min-w-0 truncate">{t(labelKey, { spec })}</span>
            <ChevronDown size={12} aria-hidden="true" />
          </Button>
        </PopoverTrigger>
        <PopoverContent side="top" align="start" className="w-80 p-3.5 text-xs">
          <div className="flex items-center justify-between gap-2">
            <span className="font-semibold text-foreground">
              {t(tier === "companion" ? "skybot.localConnector.envCompanionTitle" : "skybot.localConnector.envWorkstationTitle")}
            </span>
            <Badge tone="muted">{t("skybot.localConnector.envSpecSummary", { spec, storage: environment.storageGiB })}</Badge>
          </div>
          <p className="mt-2 mb-0 leading-5 text-muted-foreground">
            {t(tier === "companion" ? "skybot.localConnector.envCompanionPopupDesc" : "skybot.localConnector.envWorkstationPopupDesc")}
          </p>
          {(waking || stopped) && (
            <p className="mt-2 mb-0 rounded-md bg-warning-soft px-2.5 py-1.5 leading-5 text-warning">
              {t(waking ? "skybot.localConnector.envWakingHint" : "skybot.localConnector.envStoppedHint")}
            </p>
          )}
          <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-border pt-2.5">
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className="text-accent hover:text-accent"
              onClick={() => { setOpen(false); setUpgradeOpen(true); }}
            >
              {t(tier === "companion" ? "skybot.localConnector.upgradeToWorkstationAction" : "skybot.localConnector.adjustResourcesAction")}
            </Button>
            {waking ? (
              <Button type="button" size="xs" disabled>
                {t("skybot.localConnector.wakingNow")}
              </Button>
            ) : stopped && onWakeEnvironment ? (
              <Button
                type="button"
                size="xs"
                onClick={() => { setOpen(false); onWakeEnvironment(); }}
              >
                {t("skybot.localConnector.wakeNowAction")}
              </Button>
            ) : null}
          </div>
        </PopoverContent>
      </Popover>

      {upgradeOpen && (
        <Suspense fallback={null}>
          <LazyResourceUpgradeDialog
            environment={environment}
            lifecyclePending={false}
            onClose={() => setUpgradeOpen(false)}
            onStop={() => stopDevelopmentEnvironment(environment.id)}
            onStart={() => startDevelopmentEnvironment(environment.id)}
            onLifecycleRefresh={() => client.invalidateQueries({ queryKey: ["personal-development-environment"] })}
          />
        </Suspense>
      )}
    </>
  );
}

function directoryDisplayName(dir: { label?: string; path: string }): string {
  const label = dir.label?.trim();
  if (label) return label;
  const parts = dir.path.replaceAll("\\", "/").replace(/\/+$/, "").split("/").filter(Boolean);
  return parts.at(-1) || dir.path;
}

function abbreviateHomePath(rawPath: string): string {
  return rawPath.replace(/^\/(?:Users|home)\/[^/]+/, "~");
}

function CompanionLocalTarget() {
  const { t } = useI18n();
  const client = useQueryClient();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [dirMenuOpen, setDirMenuOpen] = useState(false);
  const [cloudOnlyDiscussion, setCloudOnlyDiscussion] = useState(false);
  const statusQuery = useQuery({
    queryKey: localConnectorQueryKey,
    queryFn: getLocalConnectorStatus,
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000 }),
  });
  const saveWorkspaces = useMutation({
    mutationFn: ({ revision, dirs }: { revision: number; dirs: NonNullable<typeof statusQuery.data>["dispatchedDirectories"] }) =>
      saveLocalConnectorWorkspaces(revision, dirs),
    onSuccess: (next) => {
      client.setQueryData(localConnectorQueryKey, next);
      setDirMenuOpen(false);
    },
  });

  const status = statusQuery.data;
  const state = status?.state ?? "unpaired";
  if (state === "disabled_workstation") return null;

  const activeDirs = status?.dispatchedDirectories ?? [];
  const primaryDir = activeDirs[0];
  const online = state === "online";
  const offline = state === "offline";
  const effectiveCloudFallback = offline && cloudOnlyDiscussion;
  const deviceLabel = status?.deviceName || t("skybot.localConnector.localDefaultName");
  const primaryDirName = primaryDir ? directoryDisplayName(primaryDir) : "";

  return (
    <>
      {effectiveCloudFallback ? (
        <>
          <Badge tone="muted" className="gap-1.5 font-medium text-foreground">
            <Cloud size={12} aria-hidden="true" />
            {t("skybot.localConnector.cloudOnlyBanner")}
          </Badge>
          <Button type="button" variant="ghost" size="xs" onClick={() => setCloudOnlyDiscussion(false)}>
            {t("skybot.localConnector.restoreLocalTarget")}
          </Button>
        </>
      ) : online && primaryDir ? (
        <SelectionPopover open={dirMenuOpen} onOpenChange={setDirMenuOpen}>
          <PopoverTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              data-allow-truncate=""
              className="max-w-72 text-foreground"
              title={t("skybot.localConnector.localDirPathTooltip", { device: deviceLabel, path: abbreviateHomePath(primaryDir.path) })}
            >
              <span className="size-2 shrink-0 rounded-full bg-success" aria-hidden="true" />
              <span className="min-w-0 truncate font-medium">{primaryDirName}</span>
              {primaryDir.branch && <span className="shrink-0 font-mono text-muted-foreground">· {primaryDir.branch}</span>}
              {activeDirs.length > 1 && (
                <Badge tone="muted" className="px-1.5 font-normal">
                  {t("skybot.localConnector.extraDirsCount", { count: activeDirs.length - 1 })}
                </Badge>
              )}
              <ChevronDown size={12} aria-hidden="true" />
            </Button>
          </PopoverTrigger>
          <SelectionPopoverContent side="top" align="start" className="w-80 p-2.5 text-xs">
            <div className="mb-1.5 flex items-center justify-between px-2 py-1 text-muted-foreground">
              <span className="truncate">{deviceLabel}</span>
              <span className="shrink-0 font-medium text-success">{t("skybot.localConnector.onlineBadge")}</span>
            </div>
            <div className="grid gap-1">
              {activeDirs.map((dir, index) => (
                <Button
                  key={dir.path}
                  type="button"
                  variant="ghost"
                  size="sm"
                  disabled={saveWorkspaces.isPending || !status}
                  title={dir.path}
                  className={cn("h-auto min-h-8 w-full flex-col items-stretch gap-0.5 px-2.5 py-1.5 text-left font-normal", index === 0 && "bg-surface-subtle font-medium")}
                  onClick={() => {
                    if (index === 0 || !status) { setDirMenuOpen(false); return; }
                    const reordered = [dir, ...activeDirs.filter((item) => item.path !== dir.path)];
                    saveWorkspaces.mutate({ revision: status.revision, dirs: reordered });
                  }}
                >
                  <span className="flex w-full min-w-0 items-center justify-between gap-2">
                    <span className="flex min-w-0 items-center gap-1.5">
                      {index === 0 && <Check size={12} className="shrink-0 text-accent" aria-hidden="true" />}
                      <span className="truncate">{directoryDisplayName(dir)}</span>
                    </span>
                    {dir.branch && <span className="shrink-0 font-mono text-muted-foreground">{dir.branch}</span>}
                  </span>
                  <span className="truncate font-mono text-2xs text-muted-foreground">{abbreviateHomePath(dir.path)}</span>
                </Button>
              ))}
            </div>
            <div className="mt-2 border-t border-border pt-2">
              <Button
                type="button"
                variant="ghost"
                size="xs"
                className="w-full justify-start text-accent hover:text-accent"
                onClick={() => { setDirMenuOpen(false); setDialogOpen(true); }}
              >
                {t("skybot.localConnector.switchOrManageDirAction")}
              </Button>
            </div>
          </SelectionPopoverContent>
        </SelectionPopover>
      ) : online ? (
        <Button type="button" variant="outline" size="xs" data-allow-truncate="" title={deviceLabel} className="max-w-64 rounded-full" onClick={() => setDialogOpen(true)}>
          <span className="size-2 shrink-0 rounded-full bg-success" aria-hidden="true" />
          <span className="min-w-0 truncate">{t("skybot.localConnector.onlinePickDirCompact", { device: deviceLabel })}</span>
          <ChevronDown size={12} aria-hidden="true" />
        </Button>
      ) : offline ? (
        <>
          <Button
            type="button"
            variant="outline"
            size="xs"
            data-allow-truncate=""
            title={deviceLabel}
            className="max-w-64 rounded-full border-transparent bg-warning-soft text-warning hover:bg-warning-soft"
            onClick={() => setDialogOpen(true)}
          >
            <span className="size-2 shrink-0 rounded-full bg-warning" aria-hidden="true" />
            <span className="min-w-0 truncate">{t("skybot.localConnector.offlineReconnectCompact", { device: deviceLabel })}</span>
          </Button>
          <Button type="button" variant="ghost" size="xs" onClick={() => setCloudOnlyDiscussion(true)}>
            <Cloud size={12} aria-hidden="true" />
            {t("skybot.localConnector.useCloudBrain")}
          </Button>
        </>
      ) : (
        <Button type="button" variant="outline" size="xs" className="rounded-full" onClick={() => setDialogOpen(true)}>
          <Laptop size={12} aria-hidden="true" />
          {t("skybot.localConnector.pairLocalDirAction")}
        </Button>
      )}

      {dialogOpen && (
        <Suspense fallback={null}>
          <LazyLocalConnectorPairDialog open={dialogOpen} onClose={() => setDialogOpen(false)} />
        </Suspense>
      )}
    </>
  );
}

/** 在输入框外左下角展示当前个人云电脑形态与本机 local-connector 目录底座。 */
export function LocalConnectorTargetBar({
  enabled,
  environment,
  environmentState,
  wakingEnvironment,
  onWakeEnvironment,
}: LocalConnectorTargetBarProps) {
  const { t } = useI18n();
  if (!enabled) return null;
  const isCompanion = Boolean(environment ? environment.tier === "companion" : !wakingEnvironment);
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-xs">
      {environment ? (
        <EnvironmentStatusPill
          environment={environment}
          environmentState={environmentState}
          wakingEnvironment={wakingEnvironment}
          onWakeEnvironment={onWakeEnvironment}
        />
      ) : wakingEnvironment ? (
        <Badge tone="warning" className="gap-1.5 font-normal">
          <span className="size-2 shrink-0 rounded-full bg-warning" aria-hidden="true" />
          <Cloud size={12} aria-hidden="true" />
          {t("skybot.localConnector.envProvisioningWaking")}
        </Badge>
      ) : null}
      {environment && isCompanion && (
        <span className="select-none text-border" aria-hidden="true">/</span>
      )}
      {isCompanion && <CompanionLocalTarget />}
    </div>
  );
}

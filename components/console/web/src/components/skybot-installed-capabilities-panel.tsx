import { useMemo, useState } from "react";
import { CircleAlert, ExternalLink, KeyRound, LoaderCircle, PackagePlus, RefreshCw, Search, Trash2 } from "lucide-react";
import { Link } from "react-router-dom";
import {
  useSkybotCapabilities,
  useSkybotCapabilityMutations,
  type SkybotInstalledCapability,
} from "../lib/skybot-capabilities-api";
import { cn } from "../lib/utils";
import { PageState } from "./product/page";
import { BatchInstallCapabilitiesDialog, CapabilityIconTile } from "./skybot-install-capabilities-dialog";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { Switch } from "./ui/switch";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";

type KindFilter = "all" | "skill" | "mcp";

function syncDotClass(status?: string) {
  switch (status) {
    case "synced":
      return "text-success";
    case "sync_failed":
      return "text-destructive";
    default:
      return "text-muted-foreground";
  }
}

function syncStatusKey(status?: string) {
  switch (status) {
    case "synced":
      return "skybot.capabilities.syncSynced" as const;
    case "sync_failed":
      return "skybot.capabilities.syncFailed" as const;
    case "pending_sandbox":
      return "skybot.capabilities.syncPending" as const;
    default:
      return "skybot.capabilities.syncNoSandbox" as const;
  }
}

function itemStatusDot(enabled: boolean, status: string) {
  if (!enabled) return { cls: "text-muted-foreground", key: "skybot.capabilities.statusDisabled" as const };
  switch (status) {
    case "ready":
      return { cls: "text-success", key: "skybot.capabilities.statusReady" as const };
    case "auth_required":
    case "degraded":
      return { cls: "text-warning", key: status === "auth_required" ? ("skybot.capabilities.statusAuthRequired" as const) : ("skybot.capabilities.statusDegraded" as const) };
    default:
      return { cls: "text-destructive", key: "skybot.capabilities.statusUnavailable" as const };
  }
}

function connectorHref(workspaceId: string, item: SkybotInstalledCapability): string {
  const prefix = item.sourceType === "capability" ? "registry:" : "mcp:";
  return `/w/${encodeURIComponent(workspaceId)}/connectors?connector=${encodeURIComponent(prefix + item.id)}`;
}

function CapabilityDirectoryRow({
  item,
  workspaceId,
  busy,
  onToggle,
  onUninstall,
}: {
  item: SkybotInstalledCapability;
  workspaceId: string;
  busy: boolean;
  onToggle: (checked: boolean) => void;
  onUninstall: () => void;
}) {
  const { t } = useI18n();
  const statusDisplay = itemStatusDot(item.enabled, item.status);
  const needsAuth = item.kind === "mcp" && item.status === "auth_required";
  const showSlug = item.name && item.name !== item.displayName;

  return (
    <li className="grid min-w-0 grid-cols-1 gap-4 py-4 transition-colors hover:bg-surface-hover/50 @2xl:grid-cols-[minmax(0,1fr)_auto] @2xl:items-center">
      <div className="flex min-w-0 items-start gap-3.5">
        <CapabilityIconTile kind={item.kind} name={item.name} id={item.id} muted={!item.enabled} />
        <div className={cn("min-w-0 flex-1 space-y-1", !item.enabled && "opacity-65")}>
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <h3 className="m-0 truncate text-sm font-semibold text-foreground">{item.displayName}</h3>
            <Badge tone={item.kind === "mcp" ? "info" : "muted"}>
              {item.kind === "mcp" ? "MCP" : "Skill"}
            </Badge>
            {showSlug && <code className="truncate font-mono text-2xs text-muted-foreground">{item.name}</code>}
            <span className="truncate text-2xs text-muted-foreground">
              · {t(item.scope === "public" ? "skybot.capabilities.scopePublic" : "skybot.capabilities.scopeWorkspace")}
            </span>
          </div>
          {item.description && (
            <p className="m-0 line-clamp-1 text-xs leading-5 text-console-secondary">{item.description}</p>
          )}
          {item.statusReason && (
            <p className={cn("m-0 flex items-center gap-1.5 pt-0.5 text-xs", item.status === "auth_required" || item.status === "degraded" ? "text-warning" : "text-muted-foreground")}>
              {needsAuth && <KeyRound size={12} className="shrink-0" aria-hidden="true" />}
              <span>{item.statusReason}</span>
            </p>
          )}
        </div>
      </div>

      <div className="flex shrink-0 items-center justify-end gap-4">
        {needsAuth && (
          <Button asChild size="xs" variant="outline">
            <Link
              to={connectorHref(workspaceId, item)}
              aria-label={t("skybot.capabilities.authorizeNamed", { name: item.displayName })}
            >
              <KeyRound size={12} aria-hidden="true" />
              <span>{t("skybot.capabilities.authorizeAction")}</span>
            </Link>
          </Button>
        )}
        <span className={cn("inline-flex min-w-14 items-center justify-end gap-1.5 text-xs whitespace-nowrap", statusDisplay.cls)}>
          <span className="size-1.5 rounded-full bg-current" aria-hidden="true" />
          <span>{t(statusDisplay.key)}</span>
        </span>
        <Switch
          checked={item.enabled}
          disabled={busy}
          aria-label={t("skybot.capabilities.toggleNamed", { name: item.displayName })}
          onCheckedChange={(checked) => onToggle(Boolean(checked))}
        />
        <Button
          type="button"
          size="icon"
          variant="ghost"
          className="size-7 text-muted-foreground hover:text-destructive"
          disabled={busy}
          aria-label={t("skybot.capabilities.uninstallNamed", { name: item.displayName })}
          onClick={onUninstall}
        >
          <Trash2 size={14} aria-hidden="true" />
        </Button>
      </div>
    </li>
  );
}

export function SkybotInstalledCapabilitiesPanel({ workspaceId }: { workspaceId: string }) {
  const { t, formatError } = useI18n();
  const [filter, setFilter] = useState<KindFilter>("all");
  const [query, setQuery] = useState("");
  const [dialogOpen, setDialogOpen] = useState(false);

  const snapshot = useSkybotCapabilities(workspaceId);
  const { install, toggle, uninstall, sync } = useSkybotCapabilityMutations(workspaceId);

  const items = snapshot.data?.items ?? [];
  const counts = useMemo(() => ({
    all: items.length,
    skill: items.filter((item) => item.kind === "skill").length,
    mcp: items.filter((item) => item.kind === "mcp").length,
  }), [items]);
  const enabledCount = useMemo(() => items.filter((item) => item.enabled).length, [items]);
  const filtered = useMemo(() => {
    const needle = query.trim().toLocaleLowerCase();
    return items.filter((item) => {
      if (filter !== "all" && item.kind !== filter) return false;
      if (!needle) return true;
      return `${item.displayName} ${item.name} ${item.description} ${item.id}`.toLocaleLowerCase().includes(needle);
    });
  }, [items, filter, query]);

  const syncStatus = snapshot.data?.syncStatus;
  const actionError = sync.error || toggle.error || uninstall.error;
  const canInlineSync = syncStatus === "synced" || syncStatus === "pending_sandbox";
  const showFailedBanner = Boolean(snapshot.data?.syncError) || syncStatus === "sync_failed";

  return (
    <section className="@container min-w-0 space-y-4" aria-labelledby="skybot-installed-capabilities-heading">
      <h2 id="skybot-installed-capabilities-heading" className="sr-only">
        {t("skybot.capabilities.panelTitle")}
      </h2>

      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border pb-3.5">
        <div className="flex flex-wrap items-center gap-3">
          <Tabs value={filter} onValueChange={(next) => setFilter(next as KindFilter)}>
            <TabsList>
              <TabsTrigger value="all">{t("skybot.capabilities.filterAll", { count: counts.all })}</TabsTrigger>
              <TabsTrigger value="skill">{t("skybot.capabilities.filterSkill", { count: counts.skill })}</TabsTrigger>
              <TabsTrigger value="mcp">{t("skybot.capabilities.filterMcp", { count: counts.mcp })}</TabsTrigger>
            </TabsList>
          </Tabs>
          <div className="relative w-64 min-w-0">
            <Search size={14} className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
            <Input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              aria-label={t("skybot.capabilities.searchInstalledLabel")}
              placeholder={t("skybot.capabilities.searchInstalled")}
              className="pl-8 text-xs"
            />
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2.5">
          {snapshot.data && (
            <span className={cn("inline-flex items-center gap-1.5 text-xs", syncDotClass(syncStatus))} data-testid="skybot-sync-status-badge">
              <span className="size-1.5 rounded-full bg-current" aria-hidden="true" />
              <span>{t(syncStatusKey(syncStatus))}</span>
            </span>
          )}
          {canInlineSync && (
            <Button type="button" size="xs" variant="ghost" disabled={sync.isPending} onClick={() => sync.mutate()}>
              <RefreshCw size={13} className={sync.isPending ? "animate-spin" : ""} aria-hidden="true" />
              <span>{t(sync.isPending ? "skybot.capabilities.syncing" : "skybot.capabilities.retrySync")}</span>
            </Button>
          )}
          <Button asChild size="sm" variant="outline">
            <Link to={`/w/${encodeURIComponent(workspaceId)}/marketplace`}>
              <ExternalLink size={13} aria-hidden="true" />
              <span>{t("skybot.capabilities.browseMarketplace")}</span>
            </Link>
          </Button>
          <Button type="button" size="sm" variant="default" onClick={() => setDialogOpen(true)}>
            <PackagePlus size={14} aria-hidden="true" />
            <span>{t("skybot.capabilities.addAction")}</span>
          </Button>
        </div>
      </div>

      {showFailedBanner && (
        <div role="status" className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-warning/40 bg-warning-soft px-3.5 py-2.5 text-xs">
          <div className="flex min-w-0 items-center gap-2 text-foreground">
            <CircleAlert size={14} className="shrink-0 text-warning" aria-hidden="true" />
            <span className="min-w-0 break-words">{snapshot.data?.syncError || t("skybot.capabilities.panelDesc")}</span>
          </div>
          <Button type="button" size="xs" variant="outline" disabled={sync.isPending} onClick={() => sync.mutate()}>
            <RefreshCw size={12} className={sync.isPending ? "animate-spin" : ""} aria-hidden="true" />
            <span>{t(sync.isPending ? "skybot.capabilities.syncing" : "skybot.capabilities.retrySync")}</span>
          </Button>
        </div>
      )}
      {actionError && (
        <p role="alert" className="rounded-md border border-destructive bg-destructive-soft px-3 py-2 text-xs text-destructive">
          {formatError(actionError, "skybot.capabilities.operationFailed")}
        </p>
      )}

      {snapshot.isPending ? (
        <div className="flex items-center justify-center gap-2 py-12 text-xs text-muted-foreground" role="status">
          <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />
          <span>{t("common.loading")}</span>
        </div>
      ) : snapshot.isError ? (
        <PageState
          kind="error"
          size="compact"
          title={formatError(snapshot.error, "skybot.capabilities.loadError")}
          action={
            <Button type="button" size="sm" variant="outline" onClick={() => void snapshot.refetch()}>
              {t("common.retry")}
            </Button>
          }
        />
      ) : items.length === 0 ? (
        <PageState
          kind="empty"
          size="compact"
          title={t("skybot.capabilities.emptyTitle")}
          description={t("skybot.capabilities.emptyDesc")}
          action={
            <Button type="button" size="sm" onClick={() => setDialogOpen(true)}>
              <PackagePlus size={14} aria-hidden="true" />
              <span>{t("skybot.capabilities.addAction")}</span>
            </Button>
          }
        />
      ) : filtered.length === 0 ? (
        <PageState
          kind="empty"
          size="compact"
          title={t("skybot.capabilities.emptyFiltered")}
          action={
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => {
                setFilter("all");
                setQuery("");
              }}
            >
              {t("skybot.capabilities.clearFilters")}
            </Button>
          }
        />
      ) : (
        <>
          <ul
            aria-label={t("skybot.capabilities.tableAria")}
            className="m-0 list-none divide-y divide-border border-b border-border p-0"
          >
            {filtered.map((item) => {
              const rowBusy =
                (toggle.isPending && toggle.variables?.id === item.id && toggle.variables?.kind === item.kind) ||
                (uninstall.isPending && uninstall.variables?.id === item.id && uninstall.variables?.kind === item.kind);
              return (
                <CapabilityDirectoryRow
                  key={`${item.kind}:${item.id}`}
                  item={item}
                  workspaceId={workspaceId}
                  busy={rowBusy}
                  onToggle={(checked) => toggle.mutate({ kind: item.kind, id: item.id, enabled: checked })}
                  onUninstall={() => uninstall.mutate({ kind: item.kind, id: item.id })}
                />
              );
            })}
          </ul>
          <p className="m-0 text-2xs text-muted-foreground">
            {t("skybot.capabilities.enabledSummary", { enabled: enabledCount, total: items.length })}
          </p>
        </>
      )}

      {dialogOpen && (
        <BatchInstallCapabilitiesDialog
          workspaceId={workspaceId}
          installed={items}
          pending={install.isPending}
          onClose={() => setDialogOpen(false)}
          onInstall={async (picked) => {
            for (const entry of picked) {
              await install.mutateAsync({ kind: entry.kind, id: entry.id });
            }
            setDialogOpen(false);
          }}
        />
      )}
    </section>
  );
}

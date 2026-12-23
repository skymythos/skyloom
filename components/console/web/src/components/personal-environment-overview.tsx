import { useQuery } from "@tanstack/react-query";
import { CircleAlert, CircleCheck, CircleHelp, Laptop, LoaderCircle, RefreshCw, ShieldCheck } from "lucide-react";
import { translate, type MessageKey, type Translator } from "../lib/i18n";
import { adaptivePollInterval } from "../lib/query-feedback";
import { getLocalConnectorStatus, localConnectorQueryKey } from "../lib/local-connector-api";
import type { DevelopmentEnvironment } from "../lib/types";
import { ChatCopyButton } from "./chat-message-presentation";
import { PersonalEnvironmentTelemetryBand } from "./personal-environment-telemetry-band";
import { PageSection } from "./product/page";
import { RuntimeFeaturesPanel } from "./runtime-features-panel";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

type ManagedService = DevelopmentEnvironment["managedServices"][number];

function formatCPU(value: number) {
  return value % 1000 === 0 ? `${value / 1000} vCPU` : `${value}m CPU`;
}

function formatMemory(value: number) {
  return value % 1024 === 0 ? `${value / 1024} GiB` : `${value} MiB`;
}

function formatIdleShort(minutes: number | null, t: Translator) {
  if (minutes === null) return t("environment.personalEnvironmentConfig.neverStop");
  if (minutes >= 60 && minutes % 60 === 0) {
    return t("environment.developmentEnvironmentsPage.idleShortHours", { value1: minutes / 60 });
  }
  return t("environment.developmentEnvironmentsPage.idleShortMinutes", { value1: minutes });
}

function idlePolicyLabel(value: number | null, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  return value === null
    ? t("environment.personalEnvironmentConfig.neverStop")
    : t("environment.developmentEnvironmentsPage.stopAfterValueMinutesWithoutTasksOr", { value1: value, count: Number(value) });
}

function backupStatusLabel(value: string, t: Translator) {
  if (value === "ready") return t("environment.developmentEnvironmentsPage.objectStorageBackupAvailable");
  if (value === "failed") return t("environment.developmentEnvironmentsPage.objectStorageBackupFailed");
  return t("environment.developmentEnvironmentsPage.objectStorageBackupDisabled");
}

function legacyMigrationStatusLabel(value: string, t: Translator) {
  if (value === "legacy_unrecoverable") return t("environment.developmentEnvironmentsPage.legacyEnvironmentCannotBeRecovered");
  if (value === "migrated") return t("environment.developmentEnvironmentsPage.legacyDataMigrationComplete");
  if (value === "failed") return t("environment.developmentEnvironmentsPage.legacyDataMigrationFailed");
  return t("environment.developmentEnvironmentsPage.noLegacyMigrationNeeded");
}

const failureLabelKeys: Record<string, MessageKey> = {
  connection_refused: "environment.developmentEnvironmentsPage.unhealthyConnectionRefused",
  health_endpoint_unavailable: "environment.developmentEnvironmentsPage.unhealthyHealthEndpointUnavailable",
  protocol_mismatch: "environment.developmentEnvironmentsPage.unhealthyProtocolHandshakeFailed",
  timeout: "environment.developmentEnvironmentsPage.unhealthyCheckTimedOut",
  probe_failed: "environment.developmentEnvironmentsPage.unhealthyHealthCheckFailed",
  stale: "environment.developmentEnvironmentsPage.unknownCheckResultExpired",
};

function ServiceHealthStatus({ health }: { health: ManagedService["health"] }) {
  const { t, locale } = useI18n();
  const checkedAt = health.checkedAt
    ? t("environment.developmentEnvironmentsPage.checkedAtValue", {
        value1: new Date(health.checkedAt).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" }),
      })
    : t("environment.developmentEnvironmentsPage.waitingForFirstCheck");

  const status = health.state === "healthy"
    ? { icon: <CircleCheck size={14} aria-hidden="true" />, label: t("environment.developmentEnvironmentsPage.healthy"), cls: "text-success" }
    : health.state === "unhealthy"
      ? { icon: <CircleAlert size={14} aria-hidden="true" />, label: t(failureLabelKeys[health.code ?? "probe_failed"] ?? "environment.developmentEnvironmentsPage.unhealthyHealthCheckFailed"), cls: "text-destructive" }
      : health.state === "checking"
        ? { icon: <LoaderCircle size={14} className="animate-spin" aria-hidden="true" />, label: t("environment.developmentEnvironmentsPage.checking"), cls: "text-warning" }
        : { icon: <CircleHelp size={14} aria-hidden="true" />, label: t("observe.analytics.unknown"), cls: "text-muted-foreground" };

  return (
    <div className="min-w-0 text-right">
      <span className={`inline-flex items-center gap-1.5 text-xs font-medium ${status.cls}`}>
        {status.icon}
        {status.label}
      </span>
      <span className="mt-0.5 block text-2xs text-muted-foreground">{checkedAt}</span>
    </div>
  );
}

function PersonalEnvironmentMetricsStrip({
  environment,
  services,
  running,
  deleted,
  busy,
  refreshing,
  onResourceUpgrade,
  onEditIdle,
  onRecheckServices,
}: {
  environment: DevelopmentEnvironment;
  services: ManagedService[];
  running: boolean;
  deleted: boolean;
  busy: boolean;
  refreshing: boolean;
  onResourceUpgrade: () => void;
  onEditIdle: () => void;
  onRecheckServices: () => void;
}) {
  const { t } = useI18n();
  const unhealthyCount = services.filter((s) => s.health.state === "unhealthy").length;
  const healthyCount = services.length - unhealthyCount;
  const cpu = environment.cpuLimitMillis ?? environment.cpuMillis;
  const memory = environment.memoryLimitMiB ?? environment.memoryMiB;
  const serviceSummary = !services.length
    ? "—"
    : running
      ? unhealthyCount > 0
        ? t("environment.developmentEnvironmentsPage.servicesUnhealthySummary", { unhealthy: unhealthyCount })
        : t("environment.developmentEnvironmentsPage.servicesHealthySummary", { healthy: healthyCount, total: services.length })
      : t("environment.developmentEnvironmentsPage.servicesNotRunning");

  return (
    <div
      role="region"
      aria-label={t("environment.developmentEnvironmentsPage.metricsRegionAria")}
      className="grid min-w-0 grid-cols-2 gap-y-5 py-2 @2xl:grid-cols-4"
    >
      <div className="min-w-0 pr-4">
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs text-muted-foreground">{t("environment.personalEnvironmentConfig.resourceSize")}</span>
          {!deleted && (
            <Button type="button" size="inline" variant="link" disabled={busy} onClick={onResourceUpgrade}>
              {t("environment.developmentEnvironmentsPage.adjustResourceSize")}
            </Button>
          )}
        </div>
        <p className="mt-1.5 mb-0 text-lg font-semibold tracking-tight tabular-nums text-foreground">
          {formatCPU(cpu)} / {formatMemory(memory)}
        </p>
        <p className="mt-1 mb-0 truncate text-xs text-muted-foreground">
          {environment.operatingSystem || "—"}
        </p>
      </div>

      <div className="min-w-0 border-l border-border-soft pl-6 pr-4">
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs text-muted-foreground">{t("environment.developmentEnvironmentsPage.persistentDisk")}</span>
          <span className={`text-xs font-medium ${running ? "text-success" : "text-muted-foreground"}`}>
            {t(running ? "environment.developmentEnvironmentsPage.diskMounted" : "environment.developmentEnvironmentsPage.diskRetained")}
          </span>
        </div>
        <p className="mt-1.5 mb-0 text-lg font-semibold tracking-tight tabular-nums text-foreground">
          {t("environment.developmentEnvironmentsPage.valueGibPersistentVolume", { value1: environment.storageGiB })}
        </p>
        <p className="mt-1 mb-0 truncate text-xs text-muted-foreground">
          {environment.storageClassName || "—"} · <code className="font-mono">/workspace</code>
        </p>
      </div>

      <div className="min-w-0 pr-4 @2xl:border-l @2xl:border-border-soft @2xl:pl-6">
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs text-muted-foreground">{t("environment.developmentEnvironmentsPage.idlePolicy")}</span>
          {!deleted && (
            <Button type="button" size="inline" variant="link" disabled={busy} onClick={onEditIdle}>
              {t("environment.developmentEnvironmentsPage.editIdleShort")}
            </Button>
          )}
        </div>
        <p className="mt-1.5 mb-0 text-lg font-semibold tracking-tight tabular-nums text-foreground">
          {formatIdleShort(environment.idleTimeoutMinutes, t)}
        </p>
        <p className="mt-1 mb-0 truncate text-xs text-muted-foreground" title={idlePolicyLabel(environment.idleTimeoutMinutes, t)}>
          {idlePolicyLabel(environment.idleTimeoutMinutes, t)}
        </p>
      </div>

      <div className="min-w-0 border-l border-border-soft pl-6">
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs text-muted-foreground">{t("environment.developmentEnvironmentsPage.serviceHealthMetric")}</span>
          {services.length > 0 && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              disabled={!running || refreshing}
              aria-label={t("environment.developmentEnvironmentsPage.recheckServicesAria")}
              onClick={onRecheckServices}
            >
              <RefreshCw size={12} className={refreshing ? "animate-spin" : ""} aria-hidden="true" />
            </Button>
          )}
        </div>
        <p className={`mt-1.5 mb-0 text-lg font-semibold tracking-tight tabular-nums ${unhealthyCount > 0 ? "text-destructive" : "text-foreground"}`}>
          {serviceSummary}
        </p>
        <p className="mt-1 mb-0 truncate text-xs text-muted-foreground">
          {services.map((s) => `${s.displayName} :${s.port}`).join(" · ") || t("environment.developmentEnvironmentsPage.stoppingPreservesYourData")}
        </p>
      </div>
    </div>
  );
}

function ManagedServicesSection({
  environment,
  services,
  refreshing,
  onRefresh,
}: {
  environment: DevelopmentEnvironment;
  services: ManagedService[];
  refreshing: boolean;
  onRefresh: () => void;
}) {
  const { t } = useI18n();
  if (services.length === 0) return null;
  const healthyCount = services.filter((service) => service.health.state === "healthy").length;

  return (
    <div role="region" aria-labelledby={`managed-services-${environment.id}`}>
      <PageSection
        variant="plain"
        title={
          <span id={`managed-services-${environment.id}`}>
            {t("environment.developmentEnvironmentsPage.platformManagedServices")}
          </span>
        }
        titleAside={
          <span className="text-xs text-muted-foreground">
            {healthyCount} / {services.length} {t("environment.developmentEnvironmentsPage.healthy")}
          </span>
        }
        actions={
          <Button variant="ghost" size="xs" disabled={refreshing} onClick={onRefresh}>
            <RefreshCw className={refreshing ? "animate-spin" : ""} size={13} aria-hidden="true" />
            {refreshing ? t("environment.developmentEnvironmentsPage.refreshing") : t("environment.developmentEnvironmentsPage.refreshStatus")}
          </Button>
        }
      >
        <div className="divide-y divide-border-soft">
          {services.map((service) => (
            <div key={service.id} className="flex items-start justify-between gap-3 py-2.5 first:pt-0 last:pb-0">
              <div className="min-w-0 space-y-0.5">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-sm font-medium text-foreground">{service.displayName}</span>
                  <code className="font-mono text-xs text-muted-foreground">
                    {service.port} · {service.protocol === "http" ? "HTTP" : "WebSocket"}
                  </code>
                </div>
                <p className="m-0 text-xs text-muted-foreground">
                  {service.exposure === "node"
                    ? t("environment.developmentEnvironmentsPage.controlledExternalAccess")
                    : t("environment.developmentEnvironmentsPage.internalMachineAccess")}
                </p>
                {service.health.state === "unhealthy" && service.health.code === "health_endpoint_unavailable" && (
                  <p className="m-0 max-w-xs pt-0.5 text-xs text-muted-foreground">
                    {t("environment.developmentEnvironmentsPage.theRuntimeImageSHealthEndpointIs")}
                  </p>
                )}
              </div>
              <ServiceHealthStatus health={service.health} />
            </div>
          ))}
        </div>
        <p className="mt-3 mb-0 flex items-start gap-2 text-xs leading-5 text-muted-foreground">
          <ShieldCheck size={13} className="mt-0.5 shrink-0" aria-hidden="true" />
          <span>{t("environment.developmentEnvironmentsPage.webterminalAccessUsesCurrentWorkspaceAuthorizationThe")}</span>
        </p>
      </PageSection>
    </div>
  );
}

function StorageRecoverySection({
  environment,
  hasServices,
}: {
  environment: DevelopmentEnvironment;
  hasServices: boolean;
}) {
  const { t, locale } = useI18n();
  const recoveryWindow = environment.purgeAfter
    ? new Date(environment.purgeAfter).toLocaleString(locale)
    : t("environment.developmentEnvironmentsPage.7DaysAfterDeletion");

  return (
    <PageSection variant={hasServices ? "separated" : "plain"} title={t("environment.developmentEnvironmentsPage.persistentStorage")}>
      <dl className="m-0 grid gap-2.5 text-xs">
        <div className="flex items-center justify-between gap-3">
          <dt className="text-muted-foreground">{t("environment.developmentEnvironmentsPage.persistentVolume")}</dt>
          <dd className="m-0 flex min-w-0 items-center gap-1.5">
            <code className="truncate font-mono text-foreground">{environment.pvcName || "—"}</code>
            {environment.pvcName && (
              <ChatCopyButton text={environment.pvcName} label={t("environment.developmentEnvironmentsPage.copyPvcName")} />
            )}
          </dd>
        </div>
        <div className="flex items-center justify-between gap-3">
          <dt className="text-muted-foreground">{t("environment.developmentEnvironmentsPage.storageType")}</dt>
          <dd className="m-0 font-mono text-foreground">{environment.storageClassName || "—"}</dd>
        </div>
        <div className="flex items-center justify-between gap-3">
          <dt className="text-muted-foreground">{t("environment.developmentEnvironmentsPage.dataPaths")}</dt>
          <dd className="m-0 flex items-center gap-1.5 font-mono text-foreground">
            <code>/workspace</code>
            <span className="text-border">·</span>
            <code>/home/fusion</code>
          </dd>
        </div>
        <div className="flex items-center justify-between gap-3">
          <dt className="text-muted-foreground">{t("environment.developmentEnvironmentsPage.objectStorageBackup")}</dt>
          <dd className="m-0 text-right text-foreground">{backupStatusLabel(environment.backupStatus, t)}</dd>
        </div>
        <div className="flex items-center justify-between gap-3">
          <dt className="text-muted-foreground">{t("environment.developmentEnvironmentsPage.recoveryWindow")}</dt>
          <dd className="m-0 text-right text-foreground">{recoveryWindow}</dd>
        </div>
        <div className="flex items-center justify-between gap-3">
          <dt className="text-muted-foreground">{t("environment.developmentEnvironmentsPage.legacyMigration")}</dt>
          <dd className="m-0 text-right text-foreground">{legacyMigrationStatusLabel(environment.legacyMigrationStatus, t)}</dd>
        </div>
        <div className="flex items-center justify-between gap-3">
          <dt className="text-muted-foreground">{t("environment.developmentEnvironmentsPage.ownership")}</dt>
          <dd className="m-0 text-right text-foreground">{t("environment.developmentEnvironmentsPage.personalCurrentUser")}</dd>
        </div>
      </dl>
      <p className="mt-3 mb-0 text-xs leading-5 text-muted-foreground">
        {t("environment.developmentEnvironmentsPage.workspaceAndHomeFusionShareTheSame")}
      </p>
    </PageSection>
  );
}

function LocalConnectorOverviewRow({
  environment,
  onOpenConnector,
}: {
  environment: DevelopmentEnvironment;
  onOpenConnector: () => void;
}) {
  const { t } = useI18n();
  const isCompanion = environment.tier === "companion";
  const statusQuery = useQuery({
    queryKey: localConnectorQueryKey,
    queryFn: getLocalConnectorStatus,
    enabled: isCompanion,
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: () => isCompanion }),
  });

  if (!isCompanion) return null;

  const status = statusQuery.data;
  const paired = Boolean(status?.paired);
  const dirs = status?.dispatchedDirectories ?? [];
  const summary = paired
    ? t("environment.developmentEnvironmentsPage.localDirectorySyncPaired", {
        device: status?.deviceName || status?.deviceId || t("skybot.localConnector.localDefaultName"),
        status: t(
          status?.online
            ? "environment.developmentEnvironmentsPage.connectorTabOnline"
            : "environment.developmentEnvironmentsPage.connectorTabOffline",
        ),
        count: dirs.length,
      })
    : t("environment.developmentEnvironmentsPage.localDirectorySyncUnpaired");

  return (
    <PageSection variant="separated">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-1 items-center gap-2.5">
          <span className="grid size-8 shrink-0 place-items-center rounded-md bg-muted text-muted-foreground">
            <Laptop size={15} aria-hidden="true" />
          </span>
          <div className="min-w-0">
            <div className="text-xs font-semibold text-foreground">
              {t("environment.developmentEnvironmentsPage.localDirectorySyncTitle")}
            </div>
            <p className="m-0 truncate text-xs text-muted-foreground">{summary}</p>
          </div>
        </div>
        <Button type="button" size="xs" variant="outline" onClick={onOpenConnector}>
          {t("environment.developmentEnvironmentsPage.goToConnectorTab")}
        </Button>
      </div>
    </PageSection>
  );
}

export function PersonalEnvironmentOverview({
  environment,
  services,
  running,
  deleted,
  busy,
  refreshing,
  active,
  onResourceUpgrade,
  onEditIdle,
  onRecheckServices,
  onOpenConnector,
}: {
  environment: DevelopmentEnvironment;
  workspaceId?: string;
  services: ManagedService[];
  running: boolean;
  deleted: boolean;
  busy: boolean;
  refreshing: boolean;
  active: boolean;
  onResourceUpgrade: () => void;
  onEditIdle: () => void;
  onRecheckServices: () => void;
  onOpenConnector?: () => void;
}) {
  return (
    <PageSection variant="plain" className="space-y-6">
      <PersonalEnvironmentMetricsStrip
        environment={environment}
        services={services}
        running={running}
        deleted={deleted}
        busy={busy}
        refreshing={refreshing}
        onResourceUpgrade={onResourceUpgrade}
        onEditIdle={onEditIdle}
        onRecheckServices={onRecheckServices}
      />
      <PersonalEnvironmentTelemetryBand
        environment={environment}
        running={running}
        deleted={deleted}
        active={active}
      />
      <div className="grid min-w-0 grid-cols-1 gap-8 border-t border-border pt-6 @3xl:grid-cols-12">
        <div className="min-w-0 space-y-6 @3xl:col-span-7">
          <RuntimeFeaturesPanel key={environment.id} environmentId={environment.id} ready={running && !busy} active={active} />
          {onOpenConnector && (
            <LocalConnectorOverviewRow environment={environment} onOpenConnector={onOpenConnector} />
          )}
        </div>
        <aside className="min-w-0 space-y-6 @3xl:col-span-5 @3xl:border-l @3xl:border-border-soft @3xl:pl-8">
          <ManagedServicesSection
            environment={environment}
            services={services}
            refreshing={refreshing}
            onRefresh={onRecheckServices}
          />
          <StorageRecoverySection environment={environment} hasServices={services.length > 0} />
        </aside>
      </div>
    </PageSection>
  );
}

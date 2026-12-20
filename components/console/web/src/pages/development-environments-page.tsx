import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { ArrowDownToLine, ArrowUpRight, ChevronDown, CircleAlert, Clock3, LoaderCircle, Play, RefreshCw, RotateCcw, Server, Square, TerminalSquare, Trash2, X } from "lucide-react";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { ChatCopyButton } from "../components/chat-message-presentation";
import {
  useConsoleStateMutation as useMutation,
  useConsoleStateQuery as useQuery,
  useConsoleStateQueryClient as useQueryClient,
  usePersonalEnvironmentKey,
} from "../components/console-state-provider";
import { DevelopmentEnvironmentResourceUpgradeDialog } from "../components/development-environment-resource-upgrade-dialog";
import { DevelopmentEnvironmentUpgradeDialog } from "../components/development-environment-upgrade-dialog";
import {
  PersonalEnvironmentConfigDialog,
  defaultPersonalDiskCapacityGiB,
  defaultPersonalEnvironmentConfig,
  type PersonalEnvironmentConfigValue,
} from "../components/personal-environment-config";
import { PersonalEnvironmentOverview } from "../components/personal-environment-overview";
import { PersonalEnvironmentConnectorPanel } from "../components/personal-environment-connector-panel";
import { getLocalConnectorStatus, localConnectorQueryKey } from "../lib/local-connector-api";
import {
  PersonalEnvironmentTierSelector,
  applyPersonalEnvironmentTier,
  personalEnvironmentTierChoices,
  selectedPersonalEnvironmentDiskGiB,
  type PersonalEnvironmentTier,
} from "../components/personal-environment-tier-selector";
import { MyAiPageFrame as PageFrame, PageHeader, PageState } from "../components/product/page";
import { SkybotInstalledCapabilitiesPanel } from "../components/skybot-installed-capabilities-panel";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "../components/ui/alert";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Drawer, DrawerClose, DrawerContent, DrawerTitle } from "../components/ui/drawer";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { Input } from "../components/ui/input";
import { SaveButton } from "../components/ui/save-button";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import {
  createDevelopmentEnvironment,
  deleteDevelopmentEnvironment,
  developmentEnvironmentTerminalURL,
  getDevelopmentEnvironmentResourceUpgradePlan,
  getDevelopmentEnvironmentUpgradePlan,
  getSandboxRuntimeOptions,
  listDevelopmentEnvironments,
  purgeDevelopmentEnvironment,
  recheckDevelopmentEnvironmentServices,
  restoreDevelopmentEnvironment,
  setDevelopmentEnvironmentIdlePolicy,
  startDevelopmentEnvironment,
  stopDevelopmentEnvironment,
} from "../lib/http-api";
import { translate, type MessageKey, type Translator } from "../lib/i18n";
import { formatTranslatedError } from "../lib/i18n-errors";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useSettingsMutation } from "../lib/settings-mutation";
import type { DevelopmentEnvironment } from "../lib/types";

function idleOptions(t: Translator = (key, values) => translate("zh-CN", key, values)) {
  return [
    { value: "15", label: t("environment.personalEnvironmentConfig.15Minutes") },
    { value: "30", label: t("environment.personalEnvironmentConfig.30Minutes") },
    { value: "60", label: t("environment.personalEnvironmentConfig.1HourDefault") },
    { value: "240", label: t("environment.personalEnvironmentConfig.4Hours") },
    { value: "720", label: t("environment.personalEnvironmentConfig.12Hours") },
    { value: "1440", label: t("environment.personalEnvironmentConfig.24Hours") },
    { value: "never", label: t("environment.personalEnvironmentConfig.neverStop") },
  ];
}

export function DevelopmentEnvironmentsPage() {
  return (
    <PageFrame data-slot="agent-sandbox-page">
      <RemoteSandboxManager />
    </PageFrame>
  );
}

const TRANSITIONAL_ENV_STATUSES = new Set(["pending", "creating", "starting", "stopping", "restoring", "upgrading", "resizing", "deleting"]);
const LazySandboxTerminal = lazy(() => import("../components/sandbox-terminal").then((m) => ({ default: m.SandboxTerminal })));

function RemoteSandboxManager() {
  const environmentKey = usePersonalEnvironmentKey();
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const location = useLocation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const environment = useQuery({
    queryKey: ["personal-development-environment"],
    queryFn: () => listDevelopmentEnvironments(),
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, idleMs: 15_000, maxMs: 60_000, when: (query) => Boolean(query.state.data?.[0] && TRANSITIONAL_ENV_STATUSES.has(query.state.data[0].status)) }),
  });
  const [createTier, setCreateTier] = useState<PersonalEnvironmentTier | "default" | null>(null);
  const [idleEditor, setIdleEditor] = useState<DevelopmentEnvironment | null>(null);
  const [softDelete, setSoftDelete] = useState<DevelopmentEnvironment | null>(null);
  const [permanentDelete, setPermanentDelete] = useState<DevelopmentEnvironment | null>(null);
  const [terminal, setTerminal] = useState<DevelopmentEnvironment | null>(null);
  const [upgradeEnvironment, setUpgradeEnvironment] = useState<DevelopmentEnvironment | null>(null);
  const [resourceUpgradeEnvironment, setResourceUpgradeEnvironment] = useState<DevelopmentEnvironment | null>(null);
  const value = environment.data?.[0];
  const upgradePlan = useQuery({
    queryKey: ["development-environment-upgrade-plan", value?.id],
    queryFn: getDevelopmentEnvironmentUpgradePlan,
    enabled: Boolean(value && !value.deletedAt && !["recovery_failed", "legacy_unrecoverable", "resizing"].includes(value.status)),
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: value?.status === "upgrading" || value?.status === "resizing" ? 15_000 : 60_000, maxMs: 5 * 60_000 }),
  });
  // 用户区通知以一次性查询参数进入；读取后立即从地址栏清理，不重复打开弹窗。
  const upgradeIntentHandled = useRef(false);
  useEffect(() => {
    if (upgradeIntentHandled.current || !value || upgradePlan.isLoading) return;
    if (new URLSearchParams(location.search).get("upgrade") !== "1") return;
    upgradeIntentHandled.current = true;
    if (upgradePlan.data?.upgradeAvailable && upgradePlan.data.currentImage !== upgradePlan.data.targetImage) setUpgradeEnvironment(value);
    const params = new URLSearchParams(location.search);
    params.delete("upgrade");
    navigate({ pathname: location.pathname, search: params.size ? `?${params}` : "" }, { replace: true });
  }, [location.pathname, location.search, navigate, upgradePlan.data, upgradePlan.isLoading, value]);
  const resourcePlan = useQuery({
    queryKey: ["development-environment-resource-upgrade-plan", value?.id],
    queryFn: getDevelopmentEnvironmentResourceUpgradePlan,
    enabled: Boolean(value && !value.deletedAt && !["recovery_failed", "legacy_unrecoverable"].includes(value.status)),
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: value?.status === "upgrading" || value?.status === "resizing" ? 15_000 : 60_000, maxMs: 5 * 60_000 }),
  });
  const refresh = () => queryClient.invalidateQueries({ queryKey: ["personal-development-environment"] });
  const acceptLifecycle = (result: DevelopmentEnvironment) => {
    queryClient.setQueryData<DevelopmentEnvironment[]>(environmentKey, (current) => (current?.[0]?.id === result.id ? [result] : current));
  };
  const lifecycleSettled = () => {
    void refresh();
  };
  const start = useMutation({ mutationFn: (id: string) => startDevelopmentEnvironment(id), onSuccess: acceptLifecycle, onSettled: lifecycleSettled });
  const stop = useMutation({ mutationFn: (id: string) => stopDevelopmentEnvironment(id), onMutate: () => queryClient.cancelQueries({ queryKey: ["personal-development-environment"] }), onSuccess: acceptLifecycle, onSettled: lifecycleSettled });
  const restore = useMutation({ mutationFn: (id: string) => restoreDevelopmentEnvironment(id), onSuccess: acceptLifecycle, onSettled: lifecycleSettled });
  const remove = useMutation({ mutationFn: (id: string) => deleteDevelopmentEnvironment(id), onSuccess: async () => { setSoftDelete(null); await refresh(); } });
  const purge = useMutation({ mutationFn: ({ id, confirmation }: { id: string; confirmation: string }) => purgeDevelopmentEnvironment(id, confirmation), onSuccess: async () => { setPermanentDelete(null); await refresh(); } });
  const recheckServices = useMutation({ mutationFn: (id: string) => recheckDevelopmentEnvironmentServices(id), onSuccess: refresh });
  const lifecycleAction = stop.isPending && stop.variables === value?.id ? "stop" : start.isPending && start.variables === value?.id ? "start" : restore.isPending && restore.variables === value?.id ? "restore" : undefined;
  const requestedTab = new URLSearchParams(location.search).get("tab");
  const detailTab = requestedTab === "extensions" ? "extensions" : requestedTab === "connector" ? "connector" : "overview";
  const emptyTab = requestedTab === "extensions" ? "extensions" : "overview";
  const selectDetailTab = (nextTab: string) => {
    const params = new URLSearchParams(location.search);
    if (nextTab === "overview") params.delete("tab");
    else params.set("tab", nextTab);
    navigate({ pathname: location.pathname, search: params.size ? `?${params}` : "" }, { replace: true });
  };

  return (
    <section className="min-w-0">
      {stop.isError && stop.variables === value?.id && value?.status !== "stopped" && (
        <Alert variant="destructive" className="mb-4">
          <CircleAlert aria-hidden="true" />
          <AlertTitle>{t("environment.developmentEnvironmentsPage.shutdownIncomplete")}</AlertTitle>
          <AlertDescription>{formatTranslatedError(t, stop.error)} {t("environment.developmentEnvironmentsPage.checkShutdownStatus")}</AlertDescription>
          <AlertAction>
            <Button variant="outline" size="sm" disabled={environment.isFetching} onClick={() => void refresh()}>
              {t("environment.developmentEnvironmentsPage.refreshStatus")}
            </Button>
          </AlertAction>
        </Alert>
      )}
      {environment.isError ? (
        <>
          <PageHeader title={t("shell.navigation.mySandboxes")} description={t("environment.developmentEnvironmentsPage.cloudSandbox")} />
          <div className="border-l-2 border-destructive bg-destructive-soft px-4 py-3 text-sm text-destructive" role="alert">
            {t("environment.developmentEnvironmentsPage.unableToLoadPersonalDevelopmentMachineTry")}
          </div>
        </>
      ) : environment.isLoading ? (
        <>
          <PageHeader title={t("shell.navigation.mySandboxes")} description={t("environment.developmentEnvironmentsPage.cloudSandbox")} />
          <div className="grid min-h-60 place-items-center text-sm text-muted-foreground">
            {t("environment.developmentEnvironmentsPage.loadingPersonalDevelopmentMachine")}
          </div>
        </>
      ) : value ? (
        <PersonalEnvironmentDetails
          environment={value}
          workspaceId={workspaceId}
          detailTab={detailTab}
          onTabChange={selectDetailTab}
          busy={start.isPending || stop.isPending || restore.isPending || remove.isPending}
          lifecycleAction={lifecycleAction}
          refreshing={recheckServices.isPending}
          upgradeState={upgradePlan.data?.upgradeInProgress ? "in-progress" : upgradePlan.data?.upgradeAvailable && upgradePlan.data.currentImage !== upgradePlan.data.targetImage ? "available" : undefined}
          resourceUpgrading={value.status === "resizing" || Boolean(resourcePlan.data?.environmentId === value.id && resourcePlan.data.upgradeInProgress)}
          onRefresh={() => recheckServices.mutate(value.id)}
          onStart={() => start.mutate(value.id)}
          onStop={() => stop.mutate(value.id)}
          onRestore={() => restore.mutate(value.id)}
          onOpenTerminal={() => setTerminal(value)}
          onEditIdle={() => setIdleEditor(value)}
          onUpgrade={() => setUpgradeEnvironment(value)}
          onResourceUpgrade={() => setResourceUpgradeEnvironment(value)}
          onSoftDelete={() => setSoftDelete(value)}
          onPermanentDelete={() => setPermanentDelete(value)}
        />
      ) : (
        <>
          <PageHeader title={t("shell.navigation.mySandboxes")} description={t("environment.developmentEnvironmentsPage.cloudSandbox")} />
          <Tabs value={emptyTab} onValueChange={selectDetailTab}>
            <TabsList variant="underline" className="flex w-full gap-6" aria-label={t("environment.developmentEnvironmentsPage.cloudInstanceDetails")}>
              <TabsTrigger variant="underline" value="overview">{t("environment.developmentEnvironmentsPage.instanceOverview")}</TabsTrigger>
              <TabsTrigger variant="underline" value="extensions">Skill / MCP</TabsTrigger>
            </TabsList>
            <TabsContent value="overview" className="pt-5">
              <EmptyPersonalEnvironment onCreate={(tier) => setCreateTier(tier ?? "default")} />
            </TabsContent>
            <TabsContent value="extensions" className="pt-5">
              <SkybotInstalledCapabilitiesPanel workspaceId={workspaceId} />
            </TabsContent>
          </Tabs>
        </>
      )}

      {createTier && (
        <CreatePersonalEnvironmentDialog
          initialTier={createTier === "default" ? undefined : createTier}
          onClose={() => setCreateTier(null)}
          onCreated={async () => {
            setCreateTier(null);
            await refresh();
          }}
        />
      )}
      {idleEditor && (
        <IdlePolicyDialog
          environment={idleEditor}
          onClose={() => setIdleEditor(null)}
          onSaved={async () => {
            setIdleEditor(null);
            await refresh();
          }}
        />
      )}
      {softDelete && (
        <Dialog
          open
          title={t("environment.developmentEnvironmentsPage.deleteDevelopmentMachine")}
          eyebrow={t("workflow.interface.personalDevelopmentEnvironment")}
          onClose={() => setSoftDelete(null)}
          footer={
            <>
              <Button variant="ghost" onClick={() => setSoftDelete(null)}>{t("environment.environmentDetail.cancel")}</Button>
              <Button variant="destructive" disabled={remove.isPending} onClick={() => remove.mutate(softDelete.id)}>
                {remove.isPending ? t("environment.environmentDetail.deleting") : t("environment.developmentEnvironmentsPage.deleteAndKeepData")}
              </Button>
            </>
          }
        >
          <p className="m-0 text-sm leading-relaxed text-muted-foreground">{t("environment.developmentEnvironmentsPage.theMachineStopsAndEntersA7")}</p>
        </Dialog>
      )}
      {permanentDelete && (
        <PermanentDeleteDialog
          environment={permanentDelete}
          pending={purge.isPending}
          error={purge.error}
          onClose={() => setPermanentDelete(null)}
          onConfirm={(confirmation) => purge.mutate({ id: permanentDelete.id, confirmation })}
        />
      )}
      {terminal && <TerminalDialog environment={terminal} workspaceId={workspaceId} onClose={() => setTerminal(null)} />}
      {upgradeEnvironment && value?.id === upgradeEnvironment.id && (
        <DevelopmentEnvironmentUpgradeDialog
          key={value.id}
          environment={value}
          open
          lifecyclePending={start.isPending || stop.isPending || restore.isPending || remove.isPending}
          onClose={() => setUpgradeEnvironment(null)}
          onLifecycleRefresh={refresh}
        />
      )}
      {resourceUpgradeEnvironment && value?.id === resourceUpgradeEnvironment.id && (
        <DevelopmentEnvironmentResourceUpgradeDialog
          key={value.id}
          environment={value}
          lifecyclePending={start.isPending || stop.isPending || restore.isPending || remove.isPending}
          onClose={() => setResourceUpgradeEnvironment(null)}
          onStop={() => stop.mutateAsync(value.id)}
          onStart={() => start.mutateAsync(value.id)}
          onLifecycleRefresh={refresh}
        />
      )}
    </section>
  );
}

function EmptyPersonalEnvironment({ onCreate }: { onCreate: (tier?: PersonalEnvironmentTier) => void }) {
  const { t } = useI18n();
  const catalog = useQuery({ queryKey: ["sandbox-runtime-options"], queryFn: () => getSandboxRuntimeOptions(), retry: false, staleTime: 30_000 });
  const [selectedTier, setSelectedTier] = useState<PersonalEnvironmentTier>("companion");
  const { hasTierChoice } = personalEnvironmentTierChoices(catalog.data);
  const diskGiB = hasTierChoice ? selectedPersonalEnvironmentDiskGiB(undefined, catalog.data, selectedTier) : defaultPersonalDiskCapacityGiB(catalog.data);
  const volumeHelp = diskGiB !== undefined
    ? t("environment.developmentEnvironmentsPage.creationAllocatesAValueGibPersistentVolume", { value1: diskGiB })
    : t("environment.developmentEnvironmentsPage.creationAllocatesAPersistentVolume");

  if (!hasTierChoice) {
    return (
      <section className="grid min-h-72 place-items-center px-6 py-10 text-center">
        <div className="grid max-w-md justify-items-center gap-3">
          <span className="grid size-11 place-items-center rounded-xl bg-muted text-muted-foreground"><Server size={21} aria-hidden="true" /></span>
          <h2 className="m-0 text-base font-semibold">{t("environment.developmentEnvironmentsPage.noPersonalDevelopmentMachineYet")}</h2>
          <p className="m-0 text-sm leading-relaxed text-muted-foreground">{volumeHelp}</p>
          <Button variant="default" onClick={() => onCreate()}>{t("environment.developmentEnvironmentsPage.newDevelopmentMachine")}</Button>
        </div>
      </section>
    );
  }

  return (
    <section className="grid gap-5 py-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="flex min-w-0 items-start gap-3">
          <span className="grid size-11 shrink-0 place-items-center rounded-xl bg-muted text-muted-foreground"><Server size={21} aria-hidden="true" /></span>
          <div className="grid min-w-0 gap-1">
            <h2 className="m-0 text-base font-semibold">{t("environment.developmentEnvironmentsPage.noPersonalDevelopmentMachineYet")}</h2>
            <p className="m-0 text-sm leading-relaxed text-muted-foreground">{volumeHelp}</p>
          </div>
        </div>
        <Button variant="default" onClick={() => onCreate(selectedTier)}>{t("environment.developmentEnvironmentsPage.newDevelopmentMachine")}</Button>
      </div>
      <div className="border-y border-border py-5">
        <PersonalEnvironmentTierSelector value={selectedTier} onChange={setSelectedTier} />
      </div>
    </section>
  );
}

function ConnectorTabLabel({ environment }: { environment: DevelopmentEnvironment }) {
  const { t } = useI18n();
  const isCompanion = environment.tier === "companion";
  const statusQuery = useQuery({
    queryKey: localConnectorQueryKey,
    queryFn: getLocalConnectorStatus,
    enabled: isCompanion,
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: () => isCompanion }),
  });

  if (!isCompanion) {
    return (
      <>
        <span>{t("environment.developmentEnvironmentsPage.localConnectorTab")}</span>
        <Badge tone="info">{t("skybot.localConnector.cloudOnlyBadge")}</Badge>
      </>
    );
  }

  const status = statusQuery.data;
  const paired = Boolean(status?.paired);
  const dirs = status?.dispatchedDirectories ?? [];
  return (
    <>
      <span>{t("environment.developmentEnvironmentsPage.localConnectorTab")}</span>
      {paired ? (
        <Badge tone={status?.online ? "success" : "warning"}>
          <span className="size-1.5 rounded-full bg-current" aria-hidden="true" />
          {status?.online && dirs.length > 0
            ? `${t("environment.developmentEnvironmentsPage.connectorTabOnline")} · ${dirs.length}`
            : t(
                status?.online
                  ? "environment.developmentEnvironmentsPage.connectorTabOnline"
                  : "environment.developmentEnvironmentsPage.connectorTabOffline",
              )}
        </Badge>
      ) : (
        !statusQuery.isLoading && <Badge tone="muted">{t("skybot.localConnector.unpairedBadge")}</Badge>
      )}
    </>
  );
}

function PersonalEnvironmentDetails({
  environment,
  workspaceId,
  detailTab,
  onTabChange,
  busy: requestPending,
  lifecycleAction,
  refreshing,
  upgradeState,
  resourceUpgrading,
  onRefresh,
  onStart,
  onStop,
  onRestore,
  onOpenTerminal,
  onEditIdle,
  onUpgrade,
  onResourceUpgrade,
  onSoftDelete,
  onPermanentDelete,
}: {
  environment: DevelopmentEnvironment;
  workspaceId: string;
  detailTab: "overview" | "connector" | "extensions";
  onTabChange: (tab: string) => void;
  busy: boolean;
  lifecycleAction?: "start" | "stop" | "restore";
  refreshing: boolean;
  upgradeState?: "available" | "in-progress";
  resourceUpgrading: boolean;
  onRefresh: () => void;
  onStart: () => void;
  onStop: () => void;
  onRestore: () => void;
  onOpenTerminal: () => void;
  onEditIdle: () => void;
  onUpgrade: () => void;
  onResourceUpgrade: () => void;
  onSoftDelete: () => void;
  onPermanentDelete: () => void;
}) {
  const { t } = useI18n();
  const deleted = Boolean(environment.deletedAt);
  const stopped = environment.desiredState === "stopped" && environment.status === "stopped";
  const upgrading = environment.status === "upgrading" || upgradeState === "in-progress";
  const running = environment.ready && !stopped && !deleted && !upgrading && !resourceUpgrading;
  const managedServices = (environment.managedServices ?? []).filter((service) => service.userVisible);
  const unhealthyCount = managedServices.filter((service) => service.health.state === "unhealthy").length;
  const terminalService = managedServices.find((service) => service.id === "terminal");
  const terminalAvailable = !terminalService || terminalService.health.state === "healthy";
  const transitioning = Boolean(lifecycleAction) || ["stopping", "starting", "creating", "pending"].includes(environment.status);
  const busy = requestPending || transitioning;
  const requestStatus = lifecycleAction === "stop" ? "stopping" : lifecycleAction === "start" ? "starting" : lifecycleAction === "restore" ? "restoring" : environment.status;
  const lifecycleLabel = transitioning
    ? personalEnvironmentStatusLabel(requestStatus, t)
    : deleted
      ? t("environment.developmentEnvironmentsPage.recoveryPeriod")
      : running
        ? unhealthyCount > 0
          ? t("environment.developmentEnvironmentsPage.runningValueUnhealthyServices", { value1: unhealthyCount })
          : t("task.taskListPage.running")
        : stopped
          ? t("workflow.worknodeInspector.stopped")
          : personalEnvironmentStatusLabel(environment.status, t);

  const statusTone = transitioning || environment.status === "upgrading"
    ? "muted"
    : deleted || unhealthyCount > 0
      ? "warning"
      : running
        ? "success"
        : "muted";

  return (
    <article className="min-w-0" data-slot="personal-environment">
      <PageHeader
        layout="description-below"
        breadcrumb={
          <>
            <span>{t("shell.navigation.mySandboxes")}</span>
            <span className="mx-1.5 text-border">·</span>
            <span>{t("environment.developmentEnvironmentsPage.cloudSandbox")}</span>
          </>
        }
        title={
          <>
            <Server size={20} className="shrink-0 text-muted-foreground" aria-hidden="true" />
            <span className="wrap-break-word">{environment.name}</span>
            <Badge tone={environment.tier === "companion" ? "info" : "review"}>
              {t(environment.tier === "companion" ? "skybot.localConnector.tierCompanionBadge" : "skybot.localConnector.tierWorkstationBadge")}
            </Badge>
            <Badge tone={statusTone} role="status" aria-label={t("environment.developmentEnvironmentsPage.lifecycleStatus")} aria-live="polite" aria-atomic="true">
              {transitioning || environment.status === "upgrading" ? (
                <LoaderCircle aria-hidden="true" size={12} className="animate-spin motion-reduce:animate-none" />
              ) : (
                <span className="size-1.5 rounded-full bg-current" aria-hidden="true" />
              )}
              {lifecycleLabel}
            </Badge>
          </>
        }
        meta={
          <>
            <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
              <span>{t("environment.developmentEnvironmentsPage.personalDevelopmentMachine")}</span>
              <span className="text-border">/</span>
              <code className="font-mono text-foreground">{environment.id}</code>
              <ChatCopyButton text={environment.id} label={t("environment.developmentEnvironmentsPage.copyInstanceId")} />
            </span>
            <span className="text-border">|</span>
            <span className="whitespace-nowrap">{environment.operatingSystem || "—"}</span>
            <span className="text-border">|</span>
            <span className="whitespace-nowrap">{t("environment.developmentEnvironmentsPage.stoppingPreservesYourData")}</span>
          </>
        }
        actions={
          <div className="flex flex-wrap items-center gap-2" role="group" aria-label={t("environment.developmentEnvironmentsPage.lifecycleActions")} aria-busy={busy}>
            {deleted ? (
              <>
                <Button size="sm" variant="default" disabled={busy} aria-label={t("environment.developmentEnvironmentsPage.recoverValue", { value1: environment.name })} onClick={onRestore}>
                  <RotateCcw size={14} aria-hidden="true" />
                  {t("environment.developmentEnvironmentsPage.recover")}
                </Button>
                <Button size="sm" variant="destructive" disabled={busy} aria-label={t("environment.developmentEnvironmentsPage.permanentlyDeleteValue", { value1: environment.name })} onClick={onPermanentDelete}>
                  <Trash2 size={14} aria-hidden="true" />
                  {t("environment.developmentEnvironmentsPage.permanentlyDelete")}
                </Button>
              </>
            ) : (
              <>
                {running ? (
                  <>
                    <Button asChild size="sm">
                      <Link reloadDocument to={`/w/${encodeURIComponent(workspaceId)}/chat`}>
                        {t("environment.developmentEnvironmentsPage.startASessionInThisEnvironment")}
                      </Link>
                    </Button>
                    <Button size="sm" variant="outline" disabled={busy || !terminalAvailable} aria-label={t("environment.developmentEnvironmentsPage.openValueWebterminal", { value1: environment.name })} onClick={onOpenTerminal}>
                      <TerminalSquare size={14} aria-hidden="true" />
                      WebTerminal
                    </Button>
                    <Button size="sm" variant="outline" disabled={busy} aria-label={t("environment.developmentEnvironmentsPage.stopValue", { value1: environment.name })} onClick={onStop}>
                      <Square size={14} aria-hidden="true" />
                      {t("environment.developmentEnvironmentsPage.stop")}
                    </Button>
                  </>
                ) : (
                  <Button size="sm" variant="default" disabled={busy || upgrading || resourceUpgrading} aria-label={t("environment.developmentEnvironmentsPage.startValue", { value1: environment.name })} onClick={onStart}>
                    <Play size={14} aria-hidden="true" />
                    {t("environment.developmentEnvironmentsPage.start")}
                  </Button>
                )}
                <EnvironmentMoreActions
                  name={environment.name}
                  busy={busy}
                  upgrading={upgrading}
                  resourceUpgrading={resourceUpgrading}
                  resourceBlocked={["recovery_failed", "legacy_unrecoverable"].includes(environment.status)}
                  upgradeState={upgradeState}
                  onEditIdle={onEditIdle}
                  onUpgrade={onUpgrade}
                  onResourceUpgrade={onResourceUpgrade}
                  onSoftDelete={onSoftDelete}
                />
              </>
            )}
          </div>
        }
      />

      {!deleted && upgradeState === "available" && (
        <div role="status" className="mb-4 flex flex-wrap items-center gap-3 rounded-lg border border-warning bg-warning-soft px-3 py-2 text-sm">
          <ArrowDownToLine size={14} className="shrink-0 text-warning" aria-hidden="true" />
          <span className="min-w-0 flex-1">{t("environment.developmentEnvironmentsPage.newImageVersionAvailable")}</span>
          <Button size="sm" variant="default" disabled={busy || upgrading} onClick={onUpgrade}>
            {t("environment.developmentEnvironmentsPage.updateNow")}
          </Button>
        </div>
      )}

      {(deleted || environment.status === "recovery_failed") && (
        <p role="status" className="mb-4 border-l-2 border-warning bg-warning-soft px-3 py-2 text-sm">
          {environment.status === "recovery_failed"
            ? t("environment.developmentEnvironmentsPage.recoveryIncompletePvcDataIsPreservedTry")
            : t("environment.developmentEnvironmentsPage.restoreTheOriginalPvcAndWorkingDirectory")}
        </p>
      )}

      <Tabs value={detailTab} onValueChange={onTabChange}>
        <TabsList variant="underline" className="flex w-full gap-6" aria-label={t("environment.developmentEnvironmentsPage.cloudInstanceDetails")}>
          <TabsTrigger variant="underline" value="overview">{t("environment.developmentEnvironmentsPage.instanceOverview")}</TabsTrigger>
          <TabsTrigger variant="underline" value="connector" className="gap-2">
            <ConnectorTabLabel environment={environment} />
          </TabsTrigger>
          <TabsTrigger variant="underline" value="extensions">Skill / MCP</TabsTrigger>
        </TabsList>
        <TabsContent value="overview" className="pt-5">
          <PersonalEnvironmentOverview
            environment={environment}
            workspaceId={workspaceId}
            services={managedServices}
            running={running}
            deleted={deleted}
            busy={busy}
            refreshing={refreshing}
            active={detailTab === "overview"}
            onResourceUpgrade={onResourceUpgrade}
            onEditIdle={onEditIdle}
            onRecheckServices={onRefresh}
            onOpenConnector={() => onTabChange("connector")}
          />
        </TabsContent>
        <TabsContent value="connector" className="pt-5">
          <PersonalEnvironmentConnectorPanel environment={environment} workspaceId={workspaceId} />
        </TabsContent>
        <TabsContent value="extensions" className="pt-5">
          <SkybotInstalledCapabilitiesPanel workspaceId={workspaceId} />
        </TabsContent>
      </Tabs>
    </article>
  );
}

function EnvironmentMoreActions({
  name,
  busy,
  upgrading,
  resourceUpgrading,
  resourceBlocked,
  upgradeState,
  onEditIdle,
  onUpgrade,
  onResourceUpgrade,
  onSoftDelete,
}: {
  name: string;
  busy: boolean;
  upgrading: boolean;
  resourceUpgrading: boolean;
  resourceBlocked: boolean;
  upgradeState?: "available" | "in-progress";
  onEditIdle: () => void;
  onUpgrade: () => void;
  onResourceUpgrade: () => void;
  onSoftDelete: () => void;
}) {
  const { t } = useI18n();
  const trigger = useRef<HTMLButtonElement>(null);
  const selectedAction = useRef<(() => void) | null>(null);

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button ref={trigger} size="sm" variant="outline" aria-label={t("environment.developmentEnvironmentsPage.moreActionsForValue", { value1: name })}>
          {t("environment.developmentEnvironmentsPage.more")}
          {upgradeState === "in-progress" ? t("environment.developmentEnvironmentsPage.upgrading") : ""}
          <ChevronDown size={13} aria-hidden="true" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        onCloseAutoFocus={(event) => {
          // 菜单卸载后先回到稳定触发器，再打开 Dialog，使关闭弹窗能够正确回焦。
          if (!selectedAction.current) return;
          event.preventDefault();
          trigger.current?.focus();
          const action = selectedAction.current;
          selectedAction.current = null;
          action();
        }}
      >
        <DropdownMenuItem disabled={busy} aria-label={t("environment.developmentEnvironmentsPage.setIdlePolicyForValue", { value1: name })} onSelect={() => { selectedAction.current = onEditIdle; }}>
          <Clock3 size={14} aria-hidden="true" />
          {t("environment.developmentEnvironmentsPage.idlePolicy")}
        </DropdownMenuItem>
        {upgradeState !== "available" && (
          <DropdownMenuItem disabled={busy || resourceUpgrading} aria-label={t("environment.developmentEnvironmentsPage.checkImageUpdatesForValue", { value1: name })} onSelect={() => { selectedAction.current = onUpgrade; }}>
            <RefreshCw size={14} aria-hidden="true" />
            {upgradeState === "in-progress" ? t("environment.developmentEnvironmentUpgradeDialog.resumeUpgrade") : t("environment.developmentEnvironmentsPage.checkForUpdates")}
          </DropdownMenuItem>
        )}
        <DropdownMenuItem disabled={busy || upgrading || resourceBlocked} onSelect={() => { selectedAction.current = onResourceUpgrade; }}>
          <ArrowUpRight size={14} aria-hidden="true" />
          {t(resourceUpgrading ? "resourceUpgrade.resume" : "resourceUpgrade.menu")}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive" disabled={busy || upgrading || resourceUpgrading} aria-label={t("environment.environmentDetail.deleteValue", { value1: name })} onSelect={() => { selectedAction.current = onSoftDelete; }}>
          <Trash2 size={14} aria-hidden="true" />
          {t("task.taskListPage.delete")}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function IdlePolicyDialog({ environment, onClose, onSaved }: { environment: DevelopmentEnvironment; onClose: () => void; onSaved: () => void | Promise<void> }) {
  const { t } = useI18n();
  const [choice, setChoice] = useState(environment.idleTimeoutMinutes === null ? "never" : String(environment.idleTimeoutMinutes));
  const save = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: () => setDevelopmentEnvironmentIdlePolicy(environment.id, choice === "never" ? null : Number(choice)), onSuccess: onSaved });
  return (
    <Dialog open title={t("environment.personalEnvironmentConfig.automaticIdleShutdown")} eyebrow={t("workflow.interface.personalDevelopmentEnvironment")} onClose={onClose}
      footer={<><Button variant="ghost" onClick={onClose}>{t("environment.environmentDetail.cancel")}</Button><SaveButton type="button" pending={save.isPending} onClick={() => save.mutate()}>{t("environment.developmentEnvironmentsPage.saveIdlePolicy")}</SaveButton></>}>
      <p className="m-0 text-sm leading-relaxed text-muted-foreground">{t("environment.developmentEnvironmentsPage.agentExecutionRepositoryCloningInstallationAndConnected")}</p>
      <label className="mt-5 grid gap-2">
        <span className="text-sm font-semibold">{t("environment.personalEnvironmentConfig.automaticIdleShutdown")}</span>
        <SelectControl ariaLabel={t("environment.personalEnvironmentConfig.automaticIdleShutdown")} value={choice} placeholder={t("environment.personalEnvironmentConfig.selectIdlePolicy")} options={idleOptions(t)} onChange={setChoice} />
      </label>
      {save.isError && <p className="mt-4 mb-0 text-sm text-destructive">{t("environment.developmentEnvironmentsPage.unableToSaveTryAgainLater")}</p>}
    </Dialog>
  );
}

// 与后端显示名合同一致：长度按 Unicode 码点计算，不用按 UTF-16 计数的 input.maxLength。
function CreatePersonalEnvironmentDialog({ initialTier, onClose, onCreated }: { initialTier?: PersonalEnvironmentTier; onClose: () => void; onCreated: () => void | Promise<void> }) {
  const { t } = useI18n();
  const catalog = useQuery({ queryKey: ["sandbox-runtime-options"], queryFn: () => getSandboxRuntimeOptions(), retry: false, staleTime: 30_000 });
  const { hasTierChoice } = personalEnvironmentTierChoices(catalog.data);
  const diskGiB = defaultPersonalDiskCapacityGiB(catalog.data);
  const initialValue: PersonalEnvironmentConfigValue = initialTier
    ? applyPersonalEnvironmentTier({ ...defaultPersonalEnvironmentConfig(t), name: "" }, initialTier, catalog.data)
    : { ...defaultPersonalEnvironmentConfig(t), name: "" };
  const create = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: (configuration: PersonalEnvironmentConfigValue) => createDevelopmentEnvironment(configuration),
    onSuccess: onCreated,
  });
  return (
    <PersonalEnvironmentConfigDialog
      value={initialValue}
      title={t("environment.developmentEnvironmentsPage.newDevelopmentMachine")}
      applyLabel={t("environment.developmentEnvironmentsPage.createDevelopmentMachine")}
      description={!hasTierChoice && diskGiB !== undefined ? t("environment.developmentEnvironmentsPage.createsAPersonalSandboxAndAValueGib", { value1: diskGiB }) : t("environment.developmentEnvironmentsPage.createsAPersonalSandboxAndAPersistentVolume")}
      pending={create.isPending}
      error={create.isError ? t("environment.developmentEnvironmentsPage.unableToCreateTryAgainLater") : undefined}
      onClose={onClose}
      onApply={(configuration) => create.mutate(configuration)}
    />
  );
}

function PermanentDeleteDialog({ environment, pending, error, onClose, onConfirm }: { environment: DevelopmentEnvironment; pending: boolean; error: unknown; onClose: () => void; onConfirm: (confirmation: string) => void }) {
  const { t } = useI18n();
  const [confirmation, setConfirmation] = useState("");
  return (
    <Dialog open title={t("environment.developmentEnvironmentsPage.permanentlyDeleteDevelopmentMachine")} eyebrow={t("workflow.interface.irreversible")} onClose={onClose}
      footer={<><Button variant="ghost" onClick={onClose}>{t("environment.environmentDetail.cancel")}</Button><Button variant="destructive" disabled={confirmation !== environment.name || pending} onClick={() => onConfirm(confirmation)}>{pending ? t("environment.developmentEnvironmentsPage.permanentlyDeleting") : t("environment.developmentEnvironmentsPage.permanentlyDelete")}</Button></>}>
      <p className="m-0 text-sm leading-relaxed text-muted-foreground">{t("environment.developmentEnvironmentsPage.thisPermanentlyDeletesThePvcAndWorkspace")}</p>
      <label className="mt-4 grid gap-2">
        <span className="text-sm font-semibold">{t("environment.developmentEnvironmentsPage.confirmName")}</span>
        <Input aria-label={t("environment.developmentEnvironmentsPage.confirmName")} value={confirmation} onChange={(event) => setConfirmation(event.target.value)} />
      </label>
      {Boolean(error) && <p className="mt-4 mb-0 text-sm text-destructive">{t("environment.developmentEnvironmentsPage.permanentDeletionFailedTryAgainLater")}</p>}
    </Dialog>
  );
}

function TerminalDialog({ environment, workspaceId, onClose }: { environment: DevelopmentEnvironment; workspaceId: string; onClose: () => void }) {
  const { t } = useI18n();
  return (
    <Drawer open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DrawerContent className="flex w-[min(80vw,calc(100vw-3rem))] flex-col border-l border-border bg-foreground text-background" aria-label={`${environment.name} WebTerminal`}>
        <header className="flex items-center justify-between border-b border-border px-4 py-3">
          <div className="flex items-center gap-2"><TerminalSquare size={17} aria-hidden="true" /><DrawerTitle>{environment.name} WebTerminal</DrawerTitle></div>
          <DrawerClose asChild><Button variant="outline" size="icon" aria-label={t("environment.developmentEnvironmentsPage.closeWebterminal")}><X size={16} /></Button></DrawerClose>
        </header>
        <div className="min-h-0 flex-1 overflow-auto p-3">
          <Suspense fallback={<PageState kind="loading" title={t("common.loading")} />}>
            <LazySandboxTerminal ariaLabel={t("environment.developmentEnvironmentsPage.valueTerminalSession", { value1: environment.name })} directWebSocketURL={`${developmentEnvironmentTerminalURL(workspaceId, environment.id)}ws`} />
          </Suspense>
        </div>
        <footer className="border-t border-border px-4 py-3 text-xs text-muted-foreground">{t("environment.developmentEnvironmentsPage.workingDirectory")} <code className="font-mono text-background">/workspace</code></footer>
      </DrawerContent>
    </Drawer>
  );
}

function personalEnvironmentStatusLabel(value: string, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  const labels: Record<string, MessageKey> = {
    recovery_failed: "environment.developmentEnvironmentsPage.recoveryFailed",
    legacy_unrecoverable: "environment.developmentEnvironmentsPage.legacyEnvironmentCannotBeRecovered",
    failed: "environment.developmentEnvironmentsPage.runFailed",
    pending: "environment.developmentEnvironmentsPage.creating",
    creating: "environment.developmentEnvironmentsPage.creating",
    stopping: "environment.developmentEnvironmentsPage.stopping",
    starting: "environment.developmentEnvironmentsPage.starting",
    restoring: "environment.developmentEnvironmentsPage.restoring",
    upgrading: "environment.developmentEnvironmentsPage.upgradingStatus",
    resizing: "resourceUpgrade.pending",
  };
  return labels[value] ? t(labels[value]) : value;
}

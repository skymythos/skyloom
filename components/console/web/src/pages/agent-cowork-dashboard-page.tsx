import { useMemo } from "react";
import { useI18n } from "../components/use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, RefreshCw } from "lucide-react";
import { Link, useLocation, useParams, useSearchParams } from "react-router-dom";
import { ModelCostTable } from "../components/observability/analytics";
import { PageColumn, PageFrame, PageHeader } from "../components/product/page";
import { Button } from "../components/ui/button";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useAutopilotAgents, useAutopilotSessions } from "../lib/autopilot/queries";
import { getCoworkDashboard } from "../api/cowork";
import { adaptivePollInterval } from "../lib/query-feedback";
import {
  CoworkMetric,
  CoworkRunList,
  CoworkTrend,
  coworkStatusNames,
  coworkTextLink,
  formatCoworkTime,
} from "../components/fusion-agents/cowork-dashboard-sections";
import { getWorkspaceObservability } from "../lib/observability-api";
import {
  AgentFocusBanner,
  ManagedAgentsLeaderboard,
  ManagedSessionsUsageTable,
  UnifiedUsageKpiStrip,
} from "./autopilot-usage-panels";

type UsageWorkload = "all" | "managed_agent" | "automation";

function periods(t: Translator = (key, values) => translate("zh-CN", key, values)) { return [
  { value: "24h", label: t("cowork.agentCoworkDashboardPage.last24Hours") },
  { value: "7d", label: t("cowork.agentCoworkDashboardPage.last7Days") },
  { value: "30d", label: t("cowork.agentCoworkDashboardPage.last30Days") },
]; }
export function durationLabel(ms: number | null, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  if (ms === null) return "—";
  if (ms < 1000) return t("cowork.agentCoworkDashboardPage.valueMs", { value1: Math.round(ms) });
  if (ms < 60000) return t("cowork.agentCoworkDashboardPage.valueSeconds", { value1: (ms / 1000).toFixed(1) , count: Number((ms / 1000).toFixed(1))});
  if (ms < 3600000) return t("cowork.agentCoworkDashboardPage.valueMinutes", { value1: (ms / 60000).toFixed(1) , count: Number((ms / 60000).toFixed(1))});
  return t("cowork.agentCoworkDashboardPage.valueHours", { value1: (ms / 3600000).toFixed(1) , count: Number((ms / 3600000).toFixed(1))});
}

export function AgentCoworkDashboardPage() {
  const { t, locale } = useI18n();
  const { workspaceId = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const period = periods(t).some((p) => p.value === params.get("period"))
    ? params.get("period")!
    : "7d";
  const rawWorkload = params.get("workload");
  const workload: UsageWorkload = rawWorkload === "managed_agent" || rawWorkload === "automation" ? rawWorkload : "all";
  const targetId = params.get("targetId") ?? "";
  const modelFilter = params.get("model") ?? "";

  const updateQuery = (patch: Record<string, string | undefined>) => {
    setParams((previous) => {
      const next = new URLSearchParams(previous);
      for (const [key, value] of Object.entries(patch)) {
        if (!value || value === "all") next.delete(key);
        else next.set(key, value);
      }
      return next;
    }, { replace: true });
  };

  const rangeWindow = useMemo(() => {
    const end = new Date();
    const hours = period === "24h" ? 24 : period === "30d" ? 24 * 30 : 24 * 7;
    const start = new Date(end.getTime() - hours * 3600_000);
    return { from: start.toISOString(), to: end.toISOString() };
  }, [period]);

  const query = useQuery({
    queryKey: ["cowork", workspaceId, "dashboard", period],
    queryFn: () => getCoworkDashboard(workspaceId, period),
    enabled: Boolean(workspaceId),
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 15_000, maxMs: 90_000 }),
  });
  const agentsQuery = useAutopilotAgents(workspaceId);
  const sessionsQuery = useAutopilotSessions(workspaceId, targetId || undefined);
  const observabilityScope = workload === "managed_agent" ? "managed_agent" : workload === "automation" ? "workflow" : "all";
  const observabilityQuery = useQuery({
    queryKey: ["autopilot", "usage-observability", workspaceId, period, observabilityScope, targetId, modelFilter],
    enabled: Boolean(workspaceId),
    retry: false,
    queryFn: () =>
      getWorkspaceObservability({
        workspaceId,
        from: rangeWindow.from,
        to: rangeWindow.to,
        scope: observabilityScope,
        workloadId: targetId || undefined,
        modelId: modelFilter || undefined,
      }),
  });

  const data = query.data;
  const agents = agentsQuery.data ?? [];
  const allSessions = sessionsQuery.data ?? [];
  const filteredSessions = useMemo(() => {
    const startMs = Date.parse(rangeWindow.from);
    return allSessions.filter((s) => {
      if (modelFilter && s.model && s.model !== modelFilter) return false;
      const updatedMs = Date.parse(s.updatedAt);
      if (Number.isFinite(updatedMs) && updatedMs < startMs) return false;
      return true;
    });
  }, [allSessions, rangeWindow.from, modelFilter]);

  const focusedAgent = targetId ? agents.find((a) => a.id === targetId) : undefined;
  const base = `/w/${workspaceId}/agents`;
  const isFetchingAny = query.isFetching || sessionsQuery.isFetching || observabilityQuery.isFetching;
  const handleRefresh = () => {
    void query.refetch();
    void agentsQuery.refetch();
    void sessionsQuery.refetch();
    void observabilityQuery.refetch();
  };

  const showAutomation = workload === "all" || workload === "automation";
  const showManaged = workload === "all" || workload === "managed_agent";
  const blockingAutomationError = showAutomation && query.isError;
  const blockingAutomationLoading = showAutomation && !query.isError && !data;

  return (
    <PageFrame data-slot="cowork-dashboard">
      <PageColumn variant="settings" className="@container gap-6">
      <PageHeader
        breadcrumb="Autopilot"
        title={t("autopilot.usage.title")}
        description={t("autopilot.usage.subtitle")}
        actions={
          <div className="flex flex-wrap items-center gap-3">
            <Link to={`${base}/managed`} className={coworkTextLink}>
              {t("autopilot.nav.managedAgents")}{" "}<ArrowRight size={14} />
            </Link>
            <Link to={`${base}/flows`} className={coworkTextLink}>
              {t("cowork.agentCoworkDashboardPage.newWorkflow")}{" "}<ArrowRight size={14} />
            </Link>
          </div>
        }
      />

      <div className="flex min-w-0 flex-wrap items-center justify-between gap-3">
        <Tabs value={workload} onValueChange={(next) => updateQuery({ workload: next === "all" ? undefined : next, targetId: next === "automation" ? undefined : targetId || undefined })}>
          <TabsList variant="segmented">
            <TabsTrigger value="all">{t("autopilot.usage.tabAll")}</TabsTrigger>
            <TabsTrigger value="managed_agent">{t("autopilot.usage.tabManaged")}</TabsTrigger>
            <TabsTrigger value="automation">{t("autopilot.usage.tabAutomation")}</TabsTrigger>
          </TabsList>
        </Tabs>

        <div className="flex min-w-0 flex-wrap items-center gap-2">
          {showManaged && agents.length > 0 && (
            <SelectControl
              ariaLabel={t("autopilot.usage.filterTargetAgent")}
              value={targetId || "all"}
              placeholder={t("autopilot.usage.filterTargetAll")}
              options={[
                { value: "all", label: t("autopilot.usage.filterTargetAll") },
                ...agents.map((a) => ({ value: a.id, label: a.name })),
              ]}
              triggerClassName="w-44"
              onChange={(value) => updateQuery({
                workload: value === "all" ? (workload === "all" ? undefined : workload) : "managed_agent",
                targetId: value === "all" ? undefined : value,
              })}
            />
          )}
          <SelectControl
            ariaLabel={t("cowork.agentCoworkDashboardPage.statisticsTimeRange")}
            value={period}
            placeholder={t("cowork.agentCoworkDashboardPage.selectTimeRange")}
            options={periods(t)}
            triggerClassName="w-40"
            onChange={(value) => updateQuery({ period: value })}
          />
          <Button
            variant="outline"
            size="sm"
            disabled={isFetchingAny}
            onClick={handleRefresh}
          >
            <RefreshCw size={14} />
            {t("cowork.agentCoworkDashboardPage.refresh")}</Button>
          <p className="min-w-0 text-xs text-muted-foreground" role="status">
            {isFetchingAny
              ? t("cowork.agentCoworkDashboardPage.updating")
              : data
                ? t("cowork.agentCoworkDashboardPage.updatedValueRefreshesEvery15Seconds", { value1: formatCoworkTime(data.generatedAt, locale) })
                : t("cowork.agentCoworkDashboardPage.waitingForStatistics")}
          </p>
        </div>
      </div>

      {targetId && (
        <AgentFocusBanner
          workspaceId={workspaceId}
          agentId={targetId}
          agentName={focusedAgent?.name ?? targetId}
          onClear={() => updateQuery({ targetId: undefined })}
        />
      )}

      {blockingAutomationError ? (
        <section role="alert" className="py-10 text-sm text-destructive">
          {t("cowork.agentCoworkDashboardPage.unableToLoadTheCoworkDashboardRefresh")}</section>
      ) : blockingAutomationLoading ? (
        <p className="py-10 text-sm text-muted-foreground">{t("cowork.agentCoworkDashboardPage.loadingDashboard")}</p>
      ) : (
        <>
          {(workload === "managed_agent" || agents.length > 0 || filteredSessions.length > 0 || Boolean(observabilityQuery.data?.summary?.knownUsageRuns)) && (
            <UnifiedUsageKpiStrip
              sessions={filteredSessions}
              coworkData={data}
              observability={observabilityQuery.data}
              workload={workload}
            />
          )}

          {showManaged && (workload === "managed_agent" || agents.length > 0 || filteredSessions.length > 0) && (
            <>
              <ManagedSessionsUsageTable
                workspaceId={workspaceId}
                sessions={filteredSessions}
                agents={agents}
                returnSearch={location.search}
              />
              {!targetId && (
                <ManagedAgentsLeaderboard
                  workspaceId={workspaceId}
                  agents={agents}
                  sessions={filteredSessions}
                  onFocusAgent={(agentId) => updateQuery({ workload: "managed_agent", targetId: agentId })}
                />
              )}
            </>
          )}

          {Boolean(observabilityQuery.data?.models?.length) && (
            <ModelCostTable models={observabilityQuery.data?.models ?? []} />
          )}

          {showAutomation && data && (
        <>
          <dl
            aria-label={t("cowork.agentCoworkDashboardPage.coworkKeyMetrics")}
            className="grid min-w-0 gap-x-5 gap-y-6 border-y border-border-soft py-5 @xl:grid-cols-5"
          >
            <CoworkMetric
              title={t("cowork.agentCoworkDashboardPage.taskDefinitions")}
              value={String(data.definitions)}
              detail={t("cowork.agentCoworkDashboardPage.valueHavePublishedVersionsAllTime", { value1: data.publishedDefinitions })}
            />
            <CoworkMetric
              title={t("cowork.agentCoworkDashboardPage.currentlyPending")}
              value={String(data.activeRuns)}
              detail={t("cowork.agentCoworkDashboardPage.queuedRunningAndCancelingAllTime")}
            />
            <CoworkMetric
              title={t("cowork.agentCoworkDashboardPage.runsInRange")}
              value={String(data.total)}
              detail={t("cowork.agentCoworkDashboardPage.countedByRunCreationTime")}
            />
            <CoworkMetric
              title={t("observe.analytics.successRate")}
              value={
                data.succeeded + data.failed
                  ? `${((100 * data.succeeded) / (data.succeeded + data.failed)).toFixed(1)}%`
                  : "—"
              }
              detail={t("cowork.agentCoworkDashboardPage.succeededSucceededFailedExcludesCanceledRuns")}
            />
            <CoworkMetric
              title={t("cowork.agentCoworkDashboardPage.averageCompletionTime")}
              value={durationLabel(data.averageDurationMs, t)}
              detail={t("cowork.agentCoworkDashboardPage.succeededAndFailedRunsFromCreationTo")}
            />
          </dl>
          <p className="text-xs leading-5 text-muted-foreground">
            {t("cowork.agentCoworkDashboardPage.statisticsRange")}{formatCoworkTime(data.since, locale)} — {formatCoworkTime(data.generatedAt, locale)}
            {t("cowork.agentCoworkDashboardPage.localTimeTrendsAndStatusCoverAll")}</p>
          {data.total === 0 && (
            <div className="flex min-w-0 flex-wrap items-center justify-between gap-3 py-3">
              <div>
                <h2 className="text-base font-semibold">
                  {t("cowork.agentCoworkDashboardPage.noRunsInThisTimeRangeYet")}</h2>
                <p className="mt-1 text-sm text-muted-foreground">
                  {t("cowork.agentCoworkDashboardPage.publishAndRunATaskToSee")}</p>
              </div>
              <Link to={`${base}/flows`} className={coworkTextLink}>
                {t("cowork.agentCoworkDashboardPage.viewCoworkWorkflows")}{" "}<ArrowRight size={14} />
              </Link>
            </div>
          )}
          <div className="grid min-w-0 gap-8 @3xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
            <section className="min-w-0" aria-labelledby="cowork-trend-heading">
              <h2 id="cowork-trend-heading" className="text-base font-semibold">
                {t("cowork.agentCoworkDashboardPage.runTrend")}</h2>
              <p className="mt-1 text-xs text-muted-foreground">
                {t("cowork.agentCoworkDashboardPage.groupedByCreationTimeColorsShowThe")}</p>
              <CoworkTrend data={data} />
            </section>
            <section
              className="min-w-0"
              aria-labelledby="cowork-status-heading"
            >
              <h2
                id="cowork-status-heading"
                className="text-base font-semibold"
              >
                {t("cowork.agentCoworkDashboardPage.statusDistributionInRange")}</h2>
              <dl className="mt-3 divide-y divide-console-separator-soft">
                {(
                  [
                    "succeeded",
                    "failed",
                    "running",
                    "queued",
                    "canceling",
                    "canceled",
                  ] as const
                ).map((status) => (
                  <div
                    key={status}
                    className="flex items-center justify-between gap-3 py-2.5 text-sm"
                  >
                    <dt>{coworkStatusNames(t)[status]}</dt>
                    <dd className="font-mono tabular-nums">{data[status]}</dd>
                  </div>
                ))}
              </dl>
            </section>
          </div>
          <section
            className="min-w-0 border-t border-border-soft pt-5"
            aria-labelledby="cowork-failures-heading"
          >
            <h2
              id="cowork-failures-heading"
              className="text-base font-semibold"
            >
              {t("cowork.agentCoworkDashboardPage.recentFailures")}{" "}
              <span className="ml-2 text-sm font-normal text-muted-foreground">
                {t("cowork.agentCoworkDashboardPage.totalInRange")}{" "}{data.failed} {t("cowork.agentCoworkDashboardPage.runs")}</span>
            </h2>
            <CoworkRunList
              runs={data.recentFailures}
              base={base}
              empty={t("cowork.agentCoworkDashboardPage.noFailedRunsInThisTimeRange")}
              showFailure
            />
          </section>
          <section
            className="min-w-0 border-t border-border-soft pt-5"
            aria-labelledby="cowork-recent-heading"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2
                id="cowork-recent-heading"
                className="text-base font-semibold"
              >
                {t("cowork.agentCoworkDashboardPage.recentRuns")}</h2>
              <Link className={coworkTextLink} to={`${base}/runs`}>
                {t("cowork.agentCoworkDashboardPage.viewRunList")}{" "}<ArrowRight size={14} />
              </Link>
            </div>
            <CoworkRunList
              runs={data.recentRuns}
              base={base}
              empty={t("cowork.agentCoworkDashboardPage.noRunRecordsInThisTimeRange")}
            />
          </section>
        </>
          )}
        </>
      )}
      </PageColumn>
    </PageFrame>
  );
}

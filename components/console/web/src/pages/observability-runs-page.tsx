import { useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "../components/console-state-provider";
import { ChevronRight, RefreshCw } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { Link, Navigate, useParams, useSearchParams } from "react-router-dom";
import { PageFrame, PageHeader } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Table, TableBody, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { activeEdition } from "../edition";
import {
  ActivityCalendar, LatencyDistribution, ModelCostTable, RunCallHeatmap,
  SummaryStrip, TimeHeatmap, UnknownUsageNotice, compact, money, type HeatMetric,
} from "../components/observability/analytics";
import { formatDuration as formatDurationValue } from "../lib/format";
import { listDevelopmentEnvironments, listServerlessInvocations, resolveObservabilityRunByTask } from "../lib/http-api";
import { adaptivePollInterval } from "../lib/query-feedback";
import { observationListKeys } from "../lib/list-navigation";
import { getObservabilityCollectionStatus, getWorkspaceObservability, listObservabilitySessions, listWorkspaceObservabilityRuns, type ObservabilityScope } from "../lib/observability-api";
import { formatIndexedRunTokenBreakdown, totalIndexedRunTokens } from "../lib/observability-tokens";
import type { ObservabilityRun } from "../lib/types";
import { useSearchDraft } from "../lib/use-search-draft";
import { cn } from "../lib/utils";
import { availabilityDot, availabilityLabel, emptyRunTitle, formatDate, hasReportedUsage, indexedTokens, observabilityScope, percentile, runStatusLabel, workloadLabel } from "../features/observability/observability-runs-formatters";
import { CollectionScope, ExecutionRow, Filter, MachineScope, ObservationOverview, Pagination, RunState, ServerlessSummary, SessionsScope, WorkloadSummary } from "../features/observability/observability-runs-sections";

export { ObservabilityRunPage, ObservabilitySessionPage, SessionHeatRow, type SessionHeatField } from "../features/observability/observability-run-detail-view";

export const panelClass =
  "min-w-0 overflow-hidden border border-border bg-surface-raised";

export function ObservabilityRunsPage() {
  const [params] = useSearchParams();
  const scope = params.get("scope");
  const deepObservability = activeEdition().capabilities.deepObservability;
  if (scope === "sessions" || scope === "activity" || (!deepObservability && scope === "collection")) {
    const next = new URLSearchParams(params);
    next.set("scope", scope === "sessions" ? "runs" : "overview");
    return <Navigate replace to={`?${next}`} />;
  }
  return <ObservabilityRunsContent />;
}

function ObservabilityRunsContent() {
  const { t , locale } = useI18n();
  const { workspaceId = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const latestParams = useRef(params);
  latestParams.current = params;
  const scope = params.get("scope") ?? "overview";
  const queryClient = useQueryClient();
  const query = params.get("search") ?? "";
  const [summaryId, setSummaryId] = useState<string | null>(null);
  const summaryTrigger = useRef<HTMLButtonElement | null>(null);
  const [availability, setAvailability] = useState("all");
  const requestedRange = params.get("range");
  const range = requestedRange && ["1", "7", "30"].includes(requestedRange) ? requestedRange : "7";
  const workloadScope = observabilityScope(params.get("workload"));
  const modelId = params.get("model") ?? "";
  const status = params.get("status") ?? "";
  const page = Math.max(1, Number(params.get("page") ?? 1) || 1);
  const metric = (params.get("metric") ?? "runs") as HeatMetric;
  const timezone = Intl.DateTimeFormat(locale).resolvedOptions().timeZone || "UTC";
  const explicitFrom = params.get("from") ?? "";
  const explicitTo = params.get("to") ?? "";
  const { from, to } = useMemo(() => {
    const candidateEnd = explicitTo ? new Date(explicitTo) : new Date();
    const windowMillis = Number(range) * 86_400_000;
    const end = Number.isFinite(candidateEnd.getTime()) && Number.isFinite(new Date(candidateEnd.getTime() - windowMillis).getTime()) ? candidateEnd : new Date();
    const fallbackStart = new Date(end.getTime() - windowMillis);
    const requested = explicitFrom ? new Date(explicitFrom) : fallbackStart;
    return { from: Number.isFinite(requested.getTime()) ? requested : fallbackStart, to: end };
  }, [explicitFrom, explicitTo, range]);
  const isLiveWindow = !explicitTo || to.getTime() >= Date.now() - 60_000;
  const filter = { workspaceId, search: query || undefined, from: from.toISOString(), to: to.toISOString(), timezone, bucket: "hour" as const, scope: workloadScope, modelId: modelId || undefined, status: status || undefined };
  const deepObservability = activeEdition().capabilities.deepObservability;
  const workspace = useQuery({ queryKey: ["observability-workspace", filter], queryFn: () => getWorkspaceObservability(filter), enabled: ["overview", "activity", "cost"].includes(scope), refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000, when: () => isLiveWindow }) });
  const sessions = useQuery({ queryKey: ["observability-sessions", filter, page], queryFn: () => listObservabilitySessions({ ...filter, page, size: 20 }), enabled: deepObservability && scope === "sessions", refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000, when: () => isLiveWindow }) });
  const collection = useQuery({ queryKey: ["observability-status", workspaceId], queryFn: () => getObservabilityCollectionStatus(workspaceId), enabled: deepObservability && scope === "collection", refetchInterval: adaptivePollInterval({ baseMs: 15_000, maxMs: 60_000, when: () => isLiveWindow }) });
  const runs = useQuery({
    queryKey: ["observability-runs", filter, page, scope],
    queryFn: () => listWorkspaceObservabilityRuns({ ...filter, page, size: scope === "overview" ? 5 : 50 }),
    enabled: !["collection", "cost"].includes(scope),
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: () => isLiveWindow }),
  });
  const machines = useQuery({
    queryKey: ["personal-development-environment"],
    queryFn: () => listDevelopmentEnvironments(),
    enabled: scope === "overview" || scope === "machines",
    refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000, when: () => isLiveWindow }),
  });
  const invocations = useQuery({
    queryKey: ["serverless-invocations", workspaceId],
    queryFn: () => listServerlessInvocations(workspaceId),
    enabled: scope === "overview" || scope === "serverless",
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: () => isLiveWindow }),
  });
  const scopedRuns = useMemo(
    () =>
      (runs.data?.items ?? []).filter((run) => {
        const legacyScope = scope === "workflow"
          ? run.workloadKind === "workflow" || !run.workloadKind
          : scope === "serverless"
            ? run.workloadKind === "serverless_agent_bot"
            : scope === "machines"
              ? run.workloadKind === "development_machine"
              : true;
        const selectedScope = workloadScope === "all" || run.workloadKind === workloadScope || (workloadScope === "workflow" && !run.workloadKind);
        return legacyScope && selectedScope && (!modelId || run.modelId === modelId) && (!status || run.status === status);
      }),
    [modelId, runs.data?.items, scope, status, workloadScope],
  );
  const visible = useMemo(() => scopedRuns.filter((run) => availability === "all" || run.availability === availability), [availability, scopedRuns]);
  const busy =
    runs.isFetching ||
    ((scope === "overview" || scope === "machines") && machines.isFetching) ||
    ((scope === "overview" || scope === "serverless") &&
      invocations.isFetching) || workspace.isFetching || sessions.isFetching || collection.isFetching;
  const [title, description] =
    scope === "activity"
      ? [t("observe.observabilityRunsPage.executionActivity"), t("observe.observabilityRunsPage.locateAnomalousExecutionsUsingTimeAndLatency")]
      : scope === "sessions"
        ? [t("observe.observabilityRunsPage.conversationExecutionRecords"), t("observe.observabilityRunsPage.aggregateDevelopmentMachineAndAssistantUserTurns")]
        : scope === "cost"
          ? [t("observe.observabilityExecutionPage.usageAndCost"), t("observe.observabilityRunsPage.checkTokensCacheReasoningAndPricingCoverage")]
          : scope === "collection"
            ? [t("observe.observabilityRunsPage.collectionStatus"), t("observe.observabilityRunsPage.inspectActualHealthSeparatelyForTheRun")]
            : scope === "machines"
      ? [t("environment.developmentEnvironmentsPage.personalDevelopmentMachine"), t("observe.observabilityRunsPage.instanceStatusAndNativeAgentExecutionRecords")]
      : scope === "workflow"
        ? [t("workflow.interface.workflow"), t("observe.observabilityRunsPage.executionResultsWorknodesAndModelUsageData")]
        : scope === "serverless"
          ? [t("common.assistant"), t("observe.observabilityRunsPage.acceptedCallsAndExecutionsPresentInThe")]
          : scope === "runs"
            ? [t("observe.observabilityExecutionPage.executionRecord"), t("observe.observabilityRunsPage.searchByBusinessTitleExecutionIdOr")]
            : [
                t("observe.observabilityRunsPage.observabilityOverview"),
                t("observe.observabilityRunsPage.fusionBotAndTaskResultsUsageAnd"),
              ];
  const scopeMeta =
    scope === "machines"
      ? t("observe.observabilityRunsPage.developmentMachineStatus")
      : t("observe.observabilityRunsPage.valueValueRuns", { value1: runs.data?.total ?? 0, value2: scope === "overview" ? t("workflow.detail.acrossScopes") : t("workflow.detail.currentScope") });
  // 同批输入到期时 Router 不会合并多次 setParams；先同步快照，让后续字段在最新结果上修改。
  const updateFilter = (key: string, value: string, replace = false) => { const copy = new URLSearchParams(latestParams.current); value ? copy.set(key, value) : copy.delete(key); if (key === "range") { copy.delete("from"); copy.delete("to"); } copy.delete("page"); latestParams.current = copy; setParams(copy, { replace }); };
  const [searchDraft, setSearchDraft] = useSearchDraft(query, value => updateFilter("search", value, true), `${workspaceId}:${scope}`);
  const [modelDraft, setModelDraft] = useSearchDraft(modelId, value => updateFilter("model", value, true), `${workspaceId}:${scope}`);
  const goPage = (next: number) => { const copy = new URLSearchParams(params); next > 1 ? copy.set("page", String(next)) : copy.delete("page"); setParams(copy); };
  const drillBucket = (start: string, end?: string) => { const copy = new URLSearchParams(params); copy.set("from", start); if (end) copy.set("to", end); copy.delete("page"); copy.set("scope", "runs"); setParams(copy); };
  return (
    <PageFrame data-slot="observability-runs" className="@container bg-canvas">
      <PageHeader
        breadcrumb={t("workflow.interface.workspaceObserve")}
        title={title}
        description={
          scope === "overview"
            ? t("observe.observabilityRunsPage.fusionBotAndTaskResultsUsageAnd")
            : description
        }
        actions={
          <>
            <span className="text-xs tabular-nums text-muted-foreground">
              {scopeMeta}
            </span>
            <Button
              variant="outline"
              disabled={busy}
              onClick={() =>
                queryClient.invalidateQueries({
                  predicate: (item) =>
                    String(item.queryKey[0]).startsWith("observability") ||
                    ["personal-development-environment", "serverless-invocations"].includes(
                      String(item.queryKey[0]),
                    ),
                })
              }
            >
              <RefreshCw
                className={busy ? "animate-spin motion-reduce:animate-none" : ""}
                size={14}
              />
              {busy
                ? t("observe.observabilityRunsPage.refreshing")
                : t("cowork.agentCoworkDashboardPage.refresh")}
            </Button>
          </>
        }
      />
      {scope !== "collection" && <section className={cn("grid gap-3 border-b border-border py-4 @sm:grid-cols-2", scope === "overview" ? "@2xl:grid-cols-5" : "@2xl:grid-cols-4")} aria-label={t("observe.observabilityRunsPage.observabilityFilters")}>
        <Filter label={t("observe.observabilityRunsPage.executionScope")}><SelectControl ariaLabel={t("observe.observabilityRunsPage.executionScope")} placeholder={t("observe.observabilityRunsPage.selectScope")} value={workloadScope} onChange={(value) => updateFilter("workload", value)} options={[{ value: "all", label: t("observe.observabilityRunsPage.allTypes") }, { value: "workflow", label: t("workflow.interface.tasks") }, { value: "development_machine", label: t("product.skybotAgentSandbox") }, { value: "serverless_agent_bot", label: t("observe.observabilityRunsPage.fusionBotManagedExecution") }]} /></Filter>
        <Filter label={t("observe.observabilityRunsPage.timeRange")}><SelectControl ariaLabel={t("observe.observabilityRunsPage.timeRange")} placeholder={t("cowork.agentCoworkDashboardPage.selectTimeRange")} value={range} onChange={(value) => updateFilter("range", value)} options={[{ value: "1", label: t("cowork.agentCoworkDashboardPage.last24Hours") }, { value: "7", label: t("cowork.agentCoworkDashboardPage.last7Days") }, { value: "30", label: t("cowork.agentCoworkDashboardPage.last30Days") }]} /></Filter>
        <Filter label={t("observe.analytics.model")}><Input aria-label={t("observe.observabilityRunsPage.modelFilter")} value={modelDraft} onChange={(event) => setModelDraft(event.target.value)} placeholder={t("observe.observabilityRunsPage.allModels")} /></Filter>
        <Filter label={t("workflow.worknodeInspector.status")}><SelectControl ariaLabel={t("observe.observabilityRunsPage.executionStatus")} placeholder={t("observe.observabilityRunsPage.selectStatus")} value={status || "all"} onChange={(value) => updateFilter("status", value === "all" ? "" : value)} options={[{ value: "all", label: t("cowork.agentCoworkRunsPage.allStatuses") }, { value: "completed", label: t("observe.observabilityRunsPage.completed") }, { value: "failed", label: t("task.taskListPage.failed") }, { value: "running", label: t("task.taskListPage.running") }, { value: "canceled", label: t("task.taskListPage.canceled") }]} /></Filter>
        {scope === "overview" && <Filter label={t("observe.observabilityRunsPage.heatmapMetric")}><SelectControl ariaLabel={t("observe.observabilityRunsPage.heatmapMetric")} placeholder={t("observe.analytics.selectMetric")} value={metric} onChange={(value) => updateFilter("metric", value)} options={[{ value: "runs", label: t("observe.analytics.executions") }, { value: "tokens", label: "Token" }, { value: "cache", label: t("observe.analytics.cacheRead") }, { value: "cost", label: t("observe.analytics.cost") }, { value: "duration", label: t("observe.analytics.duration") }, { value: "errors", label: t("task.taskListPage.failed") }]} /></Filter>}
      </section>}
      <div className="pt-5">
        {workspace.data && ["overview", "activity", "cost"].includes(scope) && <>
          <UnknownUsageNotice summary={workspace.data.summary} />
          <SummaryStrip summary={workspace.data.summary} />
          {scope !== "cost" && <><ActivityCalendar report={workspace.data} metric={metric} onBucket={drillBucket} /><TimeHeatmap report={workspace.data} metric={metric} onBucket={drillBucket} /><LatencyDistribution runs={scopedRuns} runHref={(run) => `/w/${workspaceId}/observability/${run.runId}`} /></>}
          {(scope === "overview" || scope === "cost") && <ModelCostTable models={workspace.data.models} />}
        </>}
        {scope === "sessions" && <SessionsScope workspaceId={workspaceId} items={sessions.data?.items ?? []} total={sessions.data?.total ?? 0} page={page} onPage={goPage} loading={sessions.isLoading} error={sessions.isError} />}
        {scope === "collection" && <CollectionScope value={collection.data} loading={collection.isLoading} error={collection.isError} />}
        {scope === "overview" && !workspace.data && (
          <ObservationOverview
            runs={runs.data?.items ?? []}
            machines={machines.data ?? []}
            invocations={invocations.data ?? []}
          />
        )}
        {scope === "machines" && (
          <MachineScope
            machines={machines.data ?? []}
            runs={scopedRuns}
            loading={machines.isLoading}
            error={machines.isError}
          />
        )}
        {scope === "workflow" && <WorkloadSummary runs={scopedRuns} />}
        {scope === "serverless" && (
          <ServerlessSummary
            runs={scopedRuns}
            invocations={invocations.data ?? []}
          />
        )}
      </div>
      {!['activity', 'cost', 'sessions', 'collection'].includes(scope) && <section
        className="mt-6 min-w-0"
        aria-labelledby="observation-runs-heading"
      >
        <header className="flex gap-3 border-b border-border pb-3 flex-row items-end justify-between">
          <div>
            <p className="text-xs font-semibold text-muted-foreground">
              {scope === "overview" ? t("workflow.detail.recentActivity") : t("workflow.detail.runIndex")}
            </p>
            <h2
              id="observation-runs-heading"
              className="mt-1 text-base font-semibold"
            >
              {scope === "overview"
                ? t("observe.observabilityRunsPage.recentExecutions")
                : scope === "runs"
                  ? t("observe.observabilityExecutionPage.executionRecord")
                  : title}
            </h2>
            <p className="mt-1 text-xs leading-5 text-muted-foreground">
              {scope === "overview"
                ? t("observe.observabilityRunsPage.openAnExecutionAndFollowItsTrace")
                : scope === "machines"
                  ? t("observe.observabilityRunsPage.nativeAgentTurnEvidenceFromDevelopmentMachines")
                  : t("observe.observabilityRunsPage.searchCoversTheSelectedTimeRangeCompleteness")}
            </p>
          </div>
          {scope === "overview" ? (
            <Link
              className="inline-flex items-center gap-1 text-xs font-semibold hover:underline"
              to={`/w/${workspaceId}/observability?scope=runs`}
            >
              {t("observe.observabilityRunsPage.viewAllExecutions")}{" "}<ChevronRight size={14} />
            </Link>
          ) : (
            <span className="text-xs text-muted-foreground">
              {runs.data?.total ?? 0} {t("observe.observabilityRunsPage.results")}</span>
          )}
        </header>
        {scope !== "overview" && (
          <div className="flex gap-3 border-b border-border py-3 flex-row items-center justify-between">
            <Input
              aria-label={t("observe.observabilityRunsPage.searchExecutions")}
              className="max-w-md"
              value={searchDraft}
              onChange={(event) => setSearchDraft(event.target.value)}
              placeholder={t("observe.observabilityRunsPage.businessTitleExecutionIdIndexedTraceId")}
            />
            <Tabs value={availability} onValueChange={setAvailability}>
              <TabsList
                variant="pills"
                className="w-full overflow-x-auto"
                aria-label={t("observe.observabilityRunsPage.dataCompletenessFilterForThisPage")}
              >
                {[
                  ["all", t("observe.observabilityRunsPage.all")],
                  ["available", t("observe.observabilityRunsPage.complete")],
                  ["degraded", t("observe.observabilityRunsPage.degraded")],
                  ["partial", t("observe.observabilityRunsPage.partial")],
                  ["expired", t("cowork.agentCoworkEventsPage.expired")],
                  ["purged", t("observe.observabilityRunsPage.cleared")],
                ].map(([value, label]) => (
                  <TabsTrigger variant="segmented" value={value} key={value}>
                    {label}
                  </TabsTrigger>
                ))}
              </TabsList>
            </Tabs>
          </div>
        )}
        {runs.isLoading ? (
          <RunState title={t("observe.observabilityRunsPage.loadingRunIndex")} />
        ) : runs.isError ? (
          <RunState title={t("observe.observabilityRunsPage.runIndexTemporarilyUnavailable")} error />
        ) : visible.length === 0 ? (
          <RunState title={emptyRunTitle(scope, t)} />
        ) : (
          <Table stickyActions className="w-full min-w-4xl text-xs" aria-label={t("observe.observabilityExecutionPage.executionRecord")}>
            <TableHeader><TableRow>{[t("observe.analytics.executions"), t("observe.observabilityRunsPage.sourceModel"), t("observe.observabilityExecutionPage.result"), t("observe.observabilityRunsPage.startedDuration"), "Token", t("observe.observabilityRunsPage.knownCost"), t("cowork.agentCoworkPage.actions")].map((heading, index, all) => <TableHead key={heading} className={index === all.length - 1 ? "text-right" : undefined}>{heading}</TableHead>)}</TableRow></TableHeader>
            <TableBody>{visible.slice(0, scope === "overview" ? 5 : undefined).map((run) => <ExecutionRow key={run.runId} run={run} workspaceId={workspaceId} returnSearch={params.toString()} selected={summaryId === run.runId} onSummary={(button) => { summaryTrigger.current = button; setSummaryId(run.runId); }} />)}</TableBody>
          </Table>
        )}
        {visible.find((run) => run.runId === summaryId) && <section tabIndex={-1} aria-label={t("observe.observabilityRunsPage.executionSummary")} className="mt-4 border border-border p-4" onKeyDown={(event) => { if (event.key === "Escape") { setSummaryId(null); summaryTrigger.current?.focus(); } }}>
          {(() => { const run = visible.find((item) => item.runId === summaryId)!; return <><div className="flex items-center justify-between gap-3"><h3 className="text-sm font-semibold">{run.title || run.runId}</h3><Button variant="ghost" size="sm" onClick={() => { setSummaryId(null); summaryTrigger.current?.focus(); }}>{t("observe.observabilityRunsPage.closeSummary")}</Button></div><p className="mt-2 text-xs text-muted-foreground">{runStatusLabel(run.status, t)} · {workloadLabel(run.workloadKind, t)} · {availabilityLabel(run.availability, t)}</p><p className="mt-2 break-all font-mono text-xs">{t("observe.observabilityRunsPage.executionId")}{run.runId}<br />{t("workflow.interface.traceId")}{run.traceId || t("observe.executionMetrics.notCollected")}</p><Button asChild variant="outline" size="sm" className="mt-3"><Link to={`/w/${workspaceId}/observability/${encodeURIComponent(run.runId)}?view=trace&return=${encodeURIComponent(params.toString())}`}>{t("observe.observabilityRunsPage.viewTraceCallChain")}</Link></Button></>; })()}
        </section>}
        {scope !== "overview" && runs.data && <Pagination page={page} size={50} total={runs.data.total} onPage={goPage} />}
      </section>}
    </PageFrame>
  );
}

export function LegacyTaskObservabilityRedirect() {
  const { t } = useI18n();
  const [params] = useSearchParams();
  const next = new URLSearchParams();
  const tab = params.get("tab");
  if (tab) next.set("view", tab === "trace" ? "trace" : tab === "metrics" ? "cost" : "overview");
  for (const [legacy, current] of [["stage", "workNodeId"], ["attempt", "attempt"], ["span", "spanId"]]) { const value = params.get(legacy); if (value) next.set(current, value); }
  const suffix = next.size ? `?${next}` : "";
  const { workspaceId = "", taskId = "" } = useParams();
  const run = useQuery({
    queryKey: ["observability-run-by-task", workspaceId, taskId],
    queryFn: () => resolveObservabilityRunByTask(workspaceId, taskId),
  });
  if (run.data)
    return (
      <Navigate
        replace
        to={`/w/${workspaceId}/observability/${run.data.runId}${suffix}`}
      />
    );
  return (
    <PageFrame className="bg-canvas">
      <RunState
        title={run.isError ? t("observe.observabilityRunsPage.thisTaskHasNoAccessibleRun") : t("observe.observabilityRunsPage.locatingRun")}
        error={run.isError}
      />
    </PageFrame>
  );
}

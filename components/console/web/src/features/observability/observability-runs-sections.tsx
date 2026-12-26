import type { ReactNode } from "react";
import { Activity, AlertTriangle, Bot, CheckCircle2, ChevronRight, Clock3, Copy, Eye, GitBranch, Laptop, Workflow, Zap } from "lucide-react";
import { Link } from "react-router-dom";
import { useI18n } from "../../components/use-i18n";
import { compact, money } from "../../components/observability/analytics";
import { Button } from "../../components/ui/button";
import { toast } from "../../components/ui/sonner";
import { TableActionButton, TableActions, TableCell, TableRow } from "../../components/ui/table";
import { activeEdition } from "../../edition";
import { copyTextToClipboard } from "../../lib/clipboard";
import { formatDuration as formatDurationValue } from "../../lib/format";
import { listDevelopmentEnvironments, listServerlessInvocations } from "../../lib/http-api";
import { listNavigationState, observationListKeys } from "../../lib/list-navigation";
import { getObservabilityCollectionStatus, listObservabilitySessions } from "../../lib/observability-api";
import { formatIndexedRunTokenBreakdown, totalIndexedRunTokens } from "../../lib/observability-tokens";
import type { ObservabilityRun } from "../../lib/types";
import { cn } from "../../lib/utils";
import {
  availabilityLabel, formatDate, formatNumber, formatSuccess, hasReportedUsage,
  indexedTokens, observedTokenTotal, percentile, runStatusLabel, workloadLabel,
} from "./observability-runs-formatters";

export function Filter({ label, children }: { label: string; children: ReactNode }) { return <label className="grid min-w-0 gap-1.5 text-xs font-medium text-muted-foreground"><span>{label}</span>{children}</label>; }

export function SessionsScope({ workspaceId, items, total, page, onPage, loading, error }: { workspaceId: string; items: Awaited<ReturnType<typeof listObservabilitySessions>>["items"]; total: number; page: number; onPage: (page: number) => void; loading: boolean; error: boolean }) {
  const { t , locale } = useI18n();
  if (loading) return <RunState title={t("observe.observabilityRunsPage.loadingAgentSessions")} />;
  if (error) return <RunState title={t("observe.observabilityRunsPage.agentSessionsTemporarilyUnavailable")} error />;
  if (!items.length) return <RunState title={t("observe.observabilityRunsPage.noAgentSessionsInThisScope")} />;
  return <section><header className="border-b border-border pb-3"><h2 className="text-base font-semibold">{t("observe.observabilityRunsPage.conversationExecutionRecords")}</h2><p className="mt-1 text-xs text-muted-foreground">{t("observe.observabilityRunsPage.aggregatesUserTurnsByActualSessionBoundaries")}</p></header><div className="divide-y divide-border">{items.map((item) => <article key={item.sessionId} className="flex gap-3 py-4 flex-row items-center justify-between"><div className="min-w-0"><strong className="block truncate text-sm">{item.conversation.title || t("observe.observabilityRunsPage.untitledSession")}</strong><code className="mt-1 block truncate text-2xs text-muted-foreground">{item.sessionId}</code></div><div className="flex flex-wrap items-center gap-4 text-xs"><span>{item.runCount} {t("observe.observabilityRunsPage.userTurns")}</span><span className="font-mono">{item.summary.knownUsageRuns ? `${compact(item.summary.inputTokens + item.summary.outputTokens, locale)} Token` : t("observe.observabilityRunsPage.usageUnknown")}</span><span className="font-mono">{item.summary.knownCostRuns ? money(item.summary.estimatedCostUsd, locale) : t("observe.observabilityRunsPage.costUnknown")}</span><Link className="inline-flex min-h-8 items-center gap-1.5 rounded-full border border-border px-2.5 text-xs font-semibold hover:bg-surface-hover focus-visible:ring-3 focus-visible:ring-focus-soft" to={`/w/${workspaceId}/observability/session/${encodeURIComponent(item.sessionId)}`}>{t("observe.observabilityRunsPage.viewSessionHeatmap")}{" "}<ChevronRight size={14} /></Link></div></article>)}</div><Pagination page={page} size={20} total={total} onPage={onPage} /></section>;
}

export function Pagination({ page, size, total, onPage }: { page: number; size: number; total: number; onPage: (page: number) => void }) {
  const { t } = useI18n();
  const pages = Math.max(1, Math.ceil(total / size));
  if (pages <= 1) return null;
  return <nav className="flex items-center justify-between border-t border-border py-4" aria-label={t("observe.observabilityRunsPage.pagination")}><span className="text-xs text-muted-foreground">{t("observe.observabilityRunsPage.page")}{" "}{page} / {pages} {t("observe.observabilityRunsPage.of")}{" "}{total} {t("observe.observabilityRunsPage.records")}</span><div className="flex gap-2"><Button variant="outline" size="sm" disabled={page <= 1} onClick={() => onPage(page - 1)}>{t("workflow.flowsPage.previous")}</Button><Button variant="outline" size="sm" disabled={page >= pages} onClick={() => onPage(page + 1)}>{t("workflow.flowsPage.next")}</Button></div></nav>;
}

export function CollectionScope({ value, loading, error }: { value?: Awaited<ReturnType<typeof getObservabilityCollectionStatus>>; loading: boolean; error: boolean }) {
  const { t , locale } = useI18n();
  if (loading) return <RunState title={t("observe.observabilityRunsPage.checkingCollectionPipeline")} />;
  if (error || !value) return <RunState title={t("observe.observabilityRunsPage.collectionStatusTemporarilyUnavailable")} error />;
  const stages = [{ label: t("observe.observabilityRunsPage.runIndex"), detail: value.runIndex.evidence, available: value.runIndex.available }, { label: value.traceDetail.name || t("observe.observabilityRunsPage.traceDetails"), detail: value.traceDetail.detail || (value.traceDetail.checkedAt ? t("environment.developmentEnvironmentsPage.checkedAtValue", { value1: formatDate(value.traceDetail.checkedAt, locale) }) : value.traceDetail.evidence), available: value.traceDetail.available }];
  return <section><header className="border-b border-border pb-3"><h2 className="text-base font-semibold">{t("observe.observabilityRunsPage.collectionStatus")}</h2><p className="mt-1 text-xs text-muted-foreground">{t("observe.observabilityRunsPage.executionResultsAndTelemetryCollectionAreAssessed")}</p></header><div className="grid grid-cols-1 gap-5 border-b border-border py-6 @xl:grid-cols-2">{stages.map((stage, index) => <article key={stage.label} className="min-w-0"><span className="font-mono text-xs text-accent">0{index + 1}</span><h3 className="mt-2 break-words text-sm font-semibold">{stage.label}</h3><p className="mt-1 break-words text-xs text-muted-foreground">{stage.detail}</p><span className={cn("mt-3 inline-flex items-center gap-1.5 text-xs", stage.available ? "text-success" : "text-warning")}><i className={cn("size-2 shrink-0 rounded-full", stage.available ? "bg-success" : "bg-warning")} />{stage.available ? t("observe.observabilityRunsPage.available") : t("runtime.runtimeInstancesPage.unavailable")}</span></article>)}</div><p className="py-4 text-xs leading-5 text-muted-foreground">{t("observe.observabilityRunsPage.thePlatformHasNoApiForSaving")}</p></section>;
}

export function ObservationOverview({
  runs,
  machines,
  invocations,
}: {
  runs: ObservabilityRun[];
  machines: Awaited<ReturnType<typeof listDevelopmentEnvironments>>;
  invocations: Awaited<ReturnType<typeof listServerlessInvocations>>;
}) {
  const { t , locale } = useI18n();
  const workflows = runs.filter(
    (run) => run.workloadKind === "workflow" || !run.workloadKind,
  );
  const developmentRuns = runs.filter(
    (run) => run.workloadKind === "development_machine",
  );
  const agents = runs.filter(
    (run) => run.workloadKind === "serverless_agent_bot",
  );
  return (
    <section
      className="grid min-w-0 gap-0 border-y border-border grid-cols-3"
      aria-label={t("observe.observabilityRunsPage.observabilityForThreeApplicationTypes")}
    >
      <ScopeCard
        icon={<Laptop size={18} />}
        title={t("environment.developmentEnvironmentsPage.personalDevelopmentMachine")}
        value={
          machines.length
            ? machines[0].ready
              ? t("task.taskListPage.running")
              : machines[0].status
            : t("observe.observabilityRunsPage.notCreatedYet")
        }
        detail={
          machines.length
            ? t("observe.observabilityRunsPage.valueValue", { value1: developmentRuns.length ? t("workflow.detail.value1AgentRuns", { value1: developmentRuns.length , count: Number(developmentRuns.length)}) : t("workflow.detail.noAgentRunsYet"), value2: machines[0].pvcName })
            : t("observe.observabilityRunsPage.onePerUserInstanceStatusDiffersFrom")
        }
        href="?scope=machines"
      />
      <ScopeCard
        icon={<Workflow size={18} />}
        title={t("workflow.interface.workflow")}
        value={formatSuccess(workflows)}
        detail={t("observe.observabilityRunsPage.valueRunsP95Value", { value1: workflows.length, value2: formatDurationValue(percentile(workflows.map((item) => item.durationMillis).filter(Boolean), 0.95), { zeroAsDash: true }) , count: Number(workflows.length)})}
        href="?scope=workflow"
      />
      <ScopeCard
        icon={<Bot size={18} />}
        title={t("workflow.interface.agentBot")}
        value={invocations.length ? t("observe.observabilityRunsPage.valueCalls", { value1: invocations.length , count: Number(invocations.length)}) : t("observe.observabilityRunsPage.noStatisticsYet")}
        detail={t("observe.observabilityRunsPage.valueRunsValueTokens", { value1: agents.length, value2: observedTokenTotal(agents, t, locale) , count: Number(agents.length)})}
        href="?scope=serverless"
      />
    </section>
  );
}
export function ScopeCard({
  icon,
  title,
  value,
  detail,
  href,
}: {
  icon: ReactNode;
  title: string;
  value: string;
  detail: string;
  href: string;
}) {
  return (
    <Link
      className="group grid min-h-28 gap-1 border-border p-3 transition-colors hover:bg-surface-subtle border-b-0 border-r even:border-l-0 last:border-r-0"
      to={href}
    >
      <span className="flex items-center justify-between text-muted-foreground">
        {icon}
        <ChevronRight
          className="transition-transform group-hover:translate-x-0.5"
          size={16}
        />
      </span>
      <div>
        <h2 className="text-sm font-semibold">{title}</h2>
        <strong className="mt-1 block text-base font-semibold tabular-nums">
          {value}
        </strong>
        <p className="mt-1 line-clamp-2 text-2xs leading-4 text-muted-foreground">
          {detail}
        </p>
      </div>
    </Link>
  );
}
export function MachineScope({
  machines,
  runs,
  loading,
  error,
}: {
  machines: Awaited<ReturnType<typeof listDevelopmentEnvironments>>;
  runs: ObservabilityRun[];
  loading: boolean;
  error: boolean;
}) {
  const { t , locale } = useI18n();
  if (loading) return <RunState title={t("observe.observabilityRunsPage.loadingPersonalDevelopmentMachineStatus")} />;
  if (error) return <RunState title={t("observe.observabilityRunsPage.personalDevelopmentMachineStatusTemporarilyUnavailable")} error />;
  const machine = machines[0];
  if (!machine) return <RunState title={t("observe.observabilityRunsPage.noPersonalDevelopmentMachineCreatedYet")} />;
  const reported = runs.filter(hasReportedUsage);
  return (
    <section className="@container grid gap-4">
      <div className="grid grid-cols-2 gap-0 border-y border-border @3xl:grid-cols-4">
        <Metric
          icon={<Laptop size={16} />}
          label={t("workflow.worknodeInspector.status")}
          value={machine.ready ? t("task.taskListPage.running") : machine.status}
          detail={
            machine.desiredState === "stopped"
              ? t("observe.observabilityRunsPage.stoppedCanBeRestarted")
              : t("observe.observabilityRunsPage.personalInstance")
          }
        />
        <Metric
          icon={<Laptop size={16} />}
          label={t("environment.developmentEnvironmentsPage.persistentVolume")}
          value={`${machine.storageGiB} GiB`}
          detail={machine.pvcName}
        />
        <Metric
          icon={<Activity size={16} />}
          label={t("observe.observabilityRunsPage.agentExecutions")}
          value={
            runs.length === 0
              ? t("observe.observabilityRunsPage.noStatisticsYet")
              : reported.length
                ? t("observe.observabilityRunsPage.valueRuns", { value1: runs.length , count: Number(runs.length)})
                : t("observe.analytics.unknown")
          }
          detail={
            reported.length
              ? t("observe.observabilityRunsPage.valueFailedValueTurns", { value1: runs.filter((run) => run.status === "failed").length, value2: runs.reduce((sum, run) => sum + run.turns, 0) })
              : runs.length ? t("observe.observabilityRunsPage.runRecordedUsageNotReceivedYet") : t("observe.observabilityRunsPage.nativeAgentExecutionRecordsNotReceivedYet")
          }
        />
        <Metric
          icon={<Zap size={16} />}
          label={t("observe.observabilityRunsPage.totalTokens")}
          value={observedTokenTotal(runs, t, locale)}
          detail={
            reported.length
              ? formatIndexedRunTokenBreakdown(indexedTokens(reported), t, locale)
              : t("observe.observabilityRunsPage.appearsInTheRunIndexBelowWhen")
          }
        />
      </div>
      {runs.length === 0 && (
        <DataGap>
          {t("observe.observabilityRunsPage.healthyMachineStatusAndPvcsDoNot")}</DataGap>
      )}
    </section>
  );
}
export function WorkloadSummary({ runs }: { runs: ObservabilityRun[] }) {
  const { t , locale } = useI18n();
  return (
    <section className="grid grid-cols-2 gap-0 border-y border-border @3xl:grid-cols-4">
      <Metric
        icon={<CheckCircle2 size={16} />}
        label={t("observe.analytics.successRate")}
        value={formatSuccess(runs)}
        detail={t("observe.observabilityRunsPage.valueFailures", { value1: runs.filter((item) => item.status === "failed").length })}
      />
      <Metric
        icon={<Clock3 size={16} />}
        label={t("observe.observabilityRunsPage.p95Duration")}
        value={formatDurationValue(
          percentile(
            runs.map((item) => item.durationMillis).filter(Boolean),
            0.95,
          ),
          { zeroAsDash: true },
        )}
        detail={t("observe.observabilityRunsPage.endToEndWorkflowRuns")}
      />
      <Metric
        icon={<Activity size={16} />}
        label={t("observe.observabilityRunsPage.executionVolume")}
        value={runs.length ? String(runs.length) : t("observe.observabilityRunsPage.noStatisticsYet")}
        detail={
          runs.length
            ? runs.some(hasReportedUsage) ? t("observe.observabilityRunsPage.valueAgentTurns", { value1: runs.reduce((sum, item) => sum + item.turns, 0) , count: Number(runs.reduce((sum, item) => sum + item.turns, 0))}) : t("observe.observabilityRunsPage.agentTurnsNotReceivedYet")
            : t("observe.observabilityRunsPage.noAttributableRuns")
        }
      />
      <Metric
        icon={<Zap size={16} />}
        label={t("observe.observabilityRunsPage.totalTokens")}
        value={observedTokenTotal(runs, t, locale)}
        detail={
          runs.some(hasReportedUsage)
            ? formatIndexedRunTokenBreakdown(
                indexedTokens(runs.filter(hasReportedUsage)), t, locale)
            : t("observe.observabilityRunsPage.traceOrReportableUsageMissing")
        }
      />
    </section>
  );
}
export function ServerlessSummary({
  runs,
  invocations,
}: {
  runs: ObservabilityRun[];
  invocations: Awaited<ReturnType<typeof listServerlessInvocations>>;
}) {
  const { t , locale } = useI18n();
  const linked = invocations.filter((item) => item.taskId);
  return (
    <section className="@container grid gap-4">
      <div className="grid grid-cols-2 gap-0 border-y border-border @3xl:grid-cols-4">
        <Metric
          icon={<Bot size={16} />}
          label={t("observe.observabilityRunsPage.callVolume")}
          value={invocations.length ? String(invocations.length) : t("observe.observabilityRunsPage.noStatisticsYet")}
          detail={t("observe.observabilityRunsPage.valueLinkedTasks", { value1: linked.length })}
        />
        <Metric
          icon={<CheckCircle2 size={16} />}
          label={t("observe.observabilityRunsPage.runSuccessRate")}
          value={formatSuccess(runs)}
          detail={t("observe.observabilityRunsPage.usesOnlyTerminalStatesPresentInThe")}
        />
        <Metric
          icon={<Clock3 size={16} />}
          label={t("observe.observabilityRunsPage.p95AcceptanceLatency")}
          value={
            invocations.length
              ? formatDurationValue(
                  percentile(
                    invocations.map((item) =>
                      Math.max(
                        0,
                        Date.parse(item.updatedAt) - Date.parse(item.createdAt),
                      ),
                    ),
                    0.95,
                  ),
                  { zeroAsDash: true },
                )
              : t("observe.analytics.unknown")
          }
          detail={t("observe.observabilityRunsPage.creationToAcceptanceNotTtft")}
        />
        <Metric
          icon={<Zap size={16} />}
          label={t("observe.observabilityRunsPage.totalTokens")}
          value={observedTokenTotal(runs, t, locale)}
          detail={
            runs.some(hasReportedUsage)
              ? formatIndexedRunTokenBreakdown(
                  indexedTokens(runs.filter(hasReportedUsage)), t, locale)
              : t("observe.observabilityRunsPage.traceOrReportableUsageMissing")
          }
        />
      </div>
      {invocations.some((item) => item.status === "accepted") && (
        <DataGap>
          {t("observe.observabilityRunsPage.invocationsCurrentlySynchronizeOnlyToAcceptedAcceptance")}</DataGap>
      )}
    </section>
  );
}
export function Metric({
  icon,
  label,
  value,
  detail,
}: {
  icon: ReactNode;
  label: string;
  value: string;
  detail: string;
}) {
  return (
    <article className="grid min-h-24 gap-1 border-border px-4 py-3 last:border-b-0 border-b-0 border-r last:border-r-0">
      <span className="inline-flex items-center gap-2 text-xs font-medium text-muted-foreground">
        {icon}
        {label}
      </span>
      <strong className="text-lg font-semibold tabular-nums">{value}</strong>
      <small className="text-xs leading-5 text-muted-foreground">
        {detail}
      </small>
    </article>
  );
}
export function DataGap({ children }: { children: ReactNode }) {
  return (
    <div className="flex items-start gap-3 border-l-2 border-warning bg-warning-soft px-3 py-3 text-xs leading-5 text-warning">
      <AlertTriangle className="mt-0.5 shrink-0" size={16} />
      <span>{children}</span>
    </div>
  );
}
export function ExecutionRow({ run, workspaceId, returnSearch, selected, onSummary }: { run: ObservabilityRun; workspaceId: string; returnSearch: string; selected: boolean; onSummary: (button: HTMLButtonElement) => void }) {
  const { t , locale } = useI18n();
  const deepObservability = activeEdition().capabilities.deepObservability;
  const href = `/w/${workspaceId}/observability/${encodeURIComponent(run.runId)}`;
  const context = listNavigationState(`/w/${encodeURIComponent(workspaceId)}/observability`, returnSearch, observationListKeys);
  const statusColor = run.status === "failed" ? "text-destructive" : ["completed", "succeeded"].includes(run.status) ? "text-success" : "text-muted-foreground";
  const hasCost = run.costKnown || run.estimatedCostUsd > 0;
  const titleText = run.title || t("observe.observabilityRunsPage.untitledExecution");
  const copyTraceId = () => {
    if (!run.traceId) return;
    void copyTextToClipboard(run.traceId).then((ok) => {
      if (ok) toast.success(t("feedback.traceIdCopied"));
    });
  };
  return <TableRow data-state={selected ? "selected" : undefined}>
    <TableCell className="max-w-80">{deepObservability ? <Link className="block truncate font-medium hover:underline" to={href} state={context}>{titleText}</Link> : <Button type="button" variant="link" size="inline" className="max-w-full justify-start truncate font-medium text-foreground" onClick={(event) => onSummary(event.currentTarget)}>{titleText}</Button>}<code className="mt-1 block truncate text-2xs text-muted-foreground">{run.runId}</code></TableCell>
    <TableCell className="max-w-56"><span>{workloadLabel(run.workloadKind, t)}</span>{run.externalChatId && <small className="block text-muted-foreground">{t("observe.observabilityRunsPage.group")}{" "}{run.externalChatId}</small>}<small className="block truncate text-muted-foreground" title={run.modelId}>{run.modelId || t("observe.observabilityRunsPage.modelNotReported")}</small></TableCell>
    <TableCell><span className={cn("inline-flex items-center gap-1 text-xs", statusColor)}>{run.status === "failed" ? <AlertTriangle size={13} /> : <CheckCircle2 size={13} />}{runStatusLabel(run.status, t)}</span><small className="block text-muted-foreground">{availabilityLabel(run.availability, t)}{run.deletedAt && <span> · <span>{t("observe.observabilityRunsPage.taskDeleted")}</span></span>}</small></TableCell>
    <TableCell className="text-xs tabular-nums">{formatDate(run.startedAt, locale)}<small className="block text-muted-foreground">{run.durationMillis > 0 ? formatDurationValue(run.durationMillis, { zeroAsDash: true }) : t("observe.observabilityRunsPage.durationNotReported")}</small></TableCell>
    <TableCell className="font-mono text-xs">{hasReportedUsage(run) ? formatNumber(totalIndexedRunTokens(run), locale) : t("observe.observabilityRunsPage.usageUnknown")}<small className="block font-sans text-muted-foreground">{hasReportedUsage(run) ? t("observe.observabilityRunsPage.valueToolCalls", { value1: run.toolCalls }) : t("observe.observabilityRunsPage.statisticsNotReceivedYet")}</small></TableCell>
    <TableCell className="font-mono text-xs">{hasCost ? money(run.estimatedCostUsd, locale) : t("observe.analytics.unknown")}<small className="block font-sans text-muted-foreground">{run.costKnown ? t("observe.observabilityRunsPage.priced") : hasCost ? t("observe.observabilityRunsPage.partiallyPriced") : t("observe.observabilityRunsPage.noPricingEvidenceYet")}</small></TableCell>
    <TableCell className="text-right"><TableActions><TableActionButton aria-expanded={selected} onClick={(event) => onSummary(event.currentTarget)}><Eye aria-hidden="true" />{t("observe.observabilityRunsPage.summary")}</TableActionButton>{deepObservability ? <TableActionButton asChild><Link to={`${href}?view=trace`} state={context} aria-label={t("observe.observabilityRunsPage.viewValueTrace", { value1: run.title || t("workflow.detail.execution") })}><GitBranch aria-hidden="true" />Trace</Link></TableActionButton> : run.traceId ? <TableActionButton title={t("feedback.traceId", { id: run.traceId })} aria-label={t("feedback.copyTraceId")} onClick={copyTraceId}><Copy aria-hidden="true" />{t("feedback.copyTraceId")}</TableActionButton> : null}</TableActions></TableCell>
  </TableRow>;
}

export function RunState({ title, error }: { title: string; error?: boolean }) {
  return (
    <div className="grid min-h-48 place-content-center gap-3 px-6 py-10 text-center">
      <span
        className={cn(
          "mx-auto grid size-10 place-items-center rounded-xl",
          error
            ? "bg-destructive-soft text-destructive"
            : "bg-surface-subtle text-muted-foreground",
        )}
      >
        {error ? (
          <AlertTriangle size={20} />
        ) : (
          <Activity className="animate-pulse" size={20} />
        )}
      </span>
      <strong className="text-sm">{title}</strong>
    </div>
  );
}

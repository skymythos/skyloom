import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "../../components/console-state-provider";
import { AlertTriangle, CheckCircle2, ChevronRight, Eye, Trash2 } from "lucide-react";
import { useState } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { ResourceActionLink } from "../../components/resource-actions";
import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../../components/ui/disclosure";
import { Tabs, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { PageFrame, PageHeader } from "../../components/product/page";
import { useI18n } from "../../components/use-i18n";
import { compact, money, RunCallHeatmap, SummaryStrip, UnknownUsageNotice } from "../../components/observability/analytics";
import { useCurrentIdentity } from "../../lib/auth-api";
import { formatDuration as formatDurationValue } from "../../lib/format";
import { getObservabilityRun, purgeObservabilityRun } from "../../lib/http-api";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { isObservabilityRunActive } from "../../lib/observability-execution";
import { getObservabilitySession } from "../../lib/observability-api";
import { formatIndexedRunTokenBreakdown, formatTokenBreakdown, totalIndexedRunTokens, totalTokens } from "../../lib/observability-tokens";
import type { ObservabilityRun } from "../../lib/types";
import { cn } from "../../lib/utils";
import { availabilityDot, availabilityLabel, formatNumber, formatUSD, hasReportedUsage, runStatusLabel, workloadLabel, workloadScope } from "./observability-runs-formatters";
import { panelClass } from "../../pages/observability-runs-page";
import { Pagination, RunState } from "./observability-runs-sections";

export function ObservabilityRunPage() {
  const { t , locale } = useI18n();
  const { workspaceId = "", runId = "" } = useParams();
  const [detailParams] = useSearchParams();
  const fromSession = detailParams.get("fromSession") ?? "";
  const [purgeOpen, setPurgeOpen] = useState(false);
  const [selectedSpanId, setSelectedSpanId] = useState("");
  const queryClient = useQueryClient();
  const detail = useQuery({
    queryKey: ["observability-run", workspaceId, runId],
    queryFn: () => getObservabilityRun(workspaceId, runId),
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: (current) => isObservabilityRunActive(current.state.data) }),
  });
  const identity = useCurrentIdentity();
  const purge = useMutation({
    mutationFn: () => purgeObservabilityRun(workspaceId, runId),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: ["observability-run", workspaceId, runId],
      }),
  });
  if (detail.isLoading)
    return (
      <PageFrame className="bg-canvas">
        <RunState title={t("observe.observabilityRunsPage.loadingAgentRun")} />
      </PageFrame>
    );
  if (!detail.data || detail.isError)
    return (
      <PageFrame className="bg-canvas">
        <RunState title={t("observe.observabilityRunsPage.agentRunNotFoundOrInaccessible")} error />
      </PageFrame>
    );
  const { run, report, error } = detail.data;
  const overview = report?.overview;
  const usageKnown = hasReportedUsage(run) || (overview?.llmCalls ?? 0) > 0;
  const spans = report?.trace?.spans ?? [];
  const selectedSpan = spans.find((span) => span.id === selectedSpanId) ?? spans[0];
  const warning = report?.trace?.warnings?.[0] ?? overview?.warnings?.[0];
  const scope = workloadScope(run.workloadKind, t);
  const evidenceHref =
    run.workloadKind === "development_machine" && run.workloadId
      ? `/w/${workspaceId}/chat?mode=agent&conversation=${encodeURIComponent(run.workloadId)}`
      : `/w/${workspaceId}/tasks/${run.taskId}/observability?fromRun=${encodeURIComponent(run.runId)}&scope=${scope.value}`;
  const evidenceLabel =
    run.workloadKind === "development_machine"
      ? t("observe.observabilityRunsPage.openDevelopmentMachineAgentSession")
      : t("observe.observabilityRunsPage.viewExecutionEvidence");
  const canPurgeContent =
    run.workloadKind !== "development_machine" &&
    Boolean(
      identity.data?.isAdmin ||
      identity.data?.workspaceMemberships?.some(
        (item) =>
          item.workspaceId === workspaceId && item.role === "workspace_admin",
      ),
    );
  const tokens = overview
    ? totalTokens(overview.tokens)
    : totalIndexedRunTokens(run);
  return (
    <PageFrame data-slot="observability-run-detail" className="bg-canvas">
      <PageHeader
        back={{
          label: `${t("observe.observabilityRunsPage.back")} ${fromSession ? t("workflow.interface.agentSession") : scope.label}`,
          to: fromSession
            ? `/w/${workspaceId}/observability/session/${encodeURIComponent(fromSession)}`
            : `/w/${workspaceId}/observability?scope=${scope.value}`,
        }}
        meta={`${t("workflow.interface.observabilityRun")} ${scope.label}`}
        title={run.title || t("workflow.interface.agentRun")}
        description={
          <span className="flex gap-2 overflow-hidden text-xs text-muted-foreground">
            <code className="truncate">{run.runId}</code>
            <span>·</span>
            <code className="truncate">{run.taskId}</code>
          </span>
        }
        actions={
          <>
            <span className="inline-flex items-center gap-1.5 rounded-full bg-surface-subtle px-3 py-2 text-xs">
              <i
                className={cn(
                  "size-2 rounded-full",
                  availabilityDot(run.availability),
                )}
              />
              {availabilityLabel(run.availability, t)}
            </span>
            <Button asChild size="sm">
              <Link to={evidenceHref}>
                {evidenceLabel} <ChevronRight size={15} />
              </Link>
            </Button>
          </>
        }
      />
      {run.availability === "available" && !error ? (
        <EvidenceBanner
          healthy
          title={t("observe.observabilityRunsPage.completeExecutionEvidence")}
          detail={t("observe.observabilityRunsPage.collectedValueSpansInspectTheExecutionPath", { value1: spans.length , count: Number(spans.length)})}
        />
      ) : (
        <EvidenceBanner
          title={
            run.availability === "expired"
              ? t("observe.observabilityRunsPage.traceDetailsExpired")
              : run.availability === "purged"
                ? t("observe.observabilityRunsPage.dataClearedByAdministrator")
                : error
                  ? t("observe.observabilityRunsPage.telemetryBackendTemporarilyUnavailable")
                  : spans.length
                    ? t("observe.observabilityRunsPage.traceLoadedSomeDataMayBeIncomplete")
                    : t("observe.observabilityRunsPage.traceDetailsNotCollectedYet")
          }
          detail={error || warning || t("observe.observabilityRunsPage.theRunIndexAndAuditRecordsRemain")}
        />
      )}
      <section className="mt-5 grid overflow-hidden border-y border-border bg-surface-raised grid-cols-2 @3xl:grid-cols-5">
        {[
          [
            t("observe.observabilityRunsPage.totalDuration"),
            formatDurationValue(overview?.durationMs ?? run.durationMillis, { zeroAsDash: true }),
          ],
          [t("workflow.worknodeInspector.agentTurns"), usageKnown ? String(overview?.agentTurns ?? run.turns) : t("observe.analytics.unknown")],
          [t("observe.observabilityRunsPage.totalTokens"), usageKnown ? formatNumber(tokens, locale) : t("observe.analytics.unknown")],
          [t("observe.executionMetrics.toolCalls"), usageKnown ? String(overview?.toolCalls ?? run.toolCalls) : t("observe.analytics.unknown")],
          [
            t("observe.observabilityRunsPage.estimatedCost"),
            overview?.cost.available || run.costKnown === true
              ? formatUSD(overview?.cost.estimatedUsd ?? run.estimatedCostUsd, locale)
              : t("observe.analytics.unknown"),
          ],
        ].map(([label, value]) => (
          <article
            className="border-b border-border p-3 last:border-b-0 even:border-l @3xl:border-b-0 @3xl:border-r @3xl:even:border-l-0 @3xl:last:border-r-0"
            key={label}
          >
            <span className="text-xs text-muted-foreground">{label}</span>
            <strong className="mt-1 block font-mono text-base tabular-nums">
              {value}
            </strong>
            {label === t("workflow.detail.totalTokens") && usageKnown && (
              <DisclosureRoot>
                <DisclosureTrigger className="mt-2 inline-flex min-h-8 items-center gap-1 text-2xs font-medium text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
                  {t("observe.executionMetrics.tokenBreakdown")}{" "}<ChevronRight className="size-3" />
                </DisclosureTrigger>
                <DisclosureContent className="text-2xs leading-5 text-muted-foreground data-[state=closed]:hidden">
                  {overview
                    ? formatTokenBreakdown(overview.tokens, t, locale)
                    : formatIndexedRunTokenBreakdown(run, t, locale)}
                </DisclosureContent>
              </DisclosureRoot>
            )}
          </article>
        ))}
      </section>
      <section className={`${panelClass} mt-5`}>
        <header className="flex items-center justify-between border-b border-border px-4 py-4">
          <div>
            <p className="text-xs font-semibold text-muted-foreground">
              {t("workflow.interface.tracePreview")}</p>
            <h2 className="mt-1 text-base font-semibold">{t("observe.observabilityRunsPage.executionPathPreview")}</h2>
          </div>
          <span className="text-xs tabular-nums text-muted-foreground">
            {t("workflow.interface.countedSpans", { count: spans.length })}</span>
        </header>
        {spans.length ? (
          <div className="grid min-w-0 @4xl:grid-cols-[minmax(0,1.5fr)_minmax(18rem,0.65fr)]">
            <div className="min-w-0 overflow-x-auto"><div className="min-w-152 divide-y divide-border">{spans.map((span) => {
              const runStart = Math.min(...spans.map((item) => Date.parse(item.startedAt)));
              const total = Math.max(overview?.durationMs ?? run.durationMillis, 1);
              const start = Math.max(0, Date.parse(span.startedAt) - runStart);
              return <Button key={span.id} variant="file" aria-pressed={selectedSpan?.id === span.id} onClick={() => setSelectedSpanId(span.id)} className="grid h-auto min-h-11 w-full grid-cols-[minmax(13rem,1fr)_minmax(12rem,1fr)_5rem] gap-3 rounded-none px-4 py-2 text-left text-xs"><span className="min-w-0"><strong className="block truncate">{span.name}</strong><small className="mt-1 block truncate text-muted-foreground">{span.workNodeId || span.parentId || t("workflow.detail.root")}</small></span><svg viewBox="0 0 200 20" className="h-5 w-full" preserveAspectRatio="none" aria-label={t("observe.observabilityRunsPage.valueTimeline", { value1: span.name })} role="img"><path d="M0 0V20 M50 0V20 M100 0V20 M150 0V20 M200 0V20" className="stroke-border"/><rect x={start / total * 200} y="5" width={Math.max(span.durationMs / total * 200, 2)} height="10" rx="2" className={span.status === "failed" ? "fill-destructive" : span.modelId ? "fill-accent" : span.toolCallId ? "fill-success" : "fill-muted-foreground/45"}/></svg><code className="text-right">{formatDurationValue(span.durationMs, { zeroAsDash: true })}</code></Button>;
            })}</div></div>
            {selectedSpan && <aside className="min-w-0 border-t border-border p-4 @4xl:border-l @4xl:border-t-0"><p className="text-2xs font-semibold tracking-wider text-muted-foreground">{t("workflow.interface.spanInspector")}</p><h3 className="mt-2 break-words text-sm font-semibold">{selectedSpan.name}</h3><code className="mt-1 block break-all text-2xs text-muted-foreground">{selectedSpan.id}</code><dl className="mt-4 divide-y divide-border text-xs">{[[t("workflow.worknodeInspector.status"), runStatusLabel(selectedSpan.status, t)], [t("observe.analytics.duration"), formatDurationValue(selectedSpan.durationMs, { zeroAsDash: true })], [t("observe.observabilityRunsPage.parentSpan"), selectedSpan.parentId || t("observe.observabilityRunsPage.rootNode")], [t("observe.analytics.model"), selectedSpan.modelId || "—"], [t("observe.executionMetrics.toolCalls"), selectedSpan.toolCallId || "—"]].map(([label, value]) => <div key={label} className="flex justify-between gap-3 py-3"><dt className="text-muted-foreground">{label}</dt><dd className="break-all text-right font-mono">{value}</dd></div>)}</dl>{selectedSpan.modelId && <div className="mt-4 border-t border-border pt-3 text-xs leading-6"><p>{t("workflow.interface.input")}{" "}{formatNumber(selectedSpan.tokens.input, locale)} {t("workflow.interface.output2")}{" "}{formatNumber(selectedSpan.tokens.output, locale)}</p><p className="text-muted-foreground">{t("workflow.interface.cacheRead")}{" "}{formatNumber(selectedSpan.tokens.cacheRead, locale)} {t("workflow.interface.write")}{" "}{formatNumber(selectedSpan.tokens.cacheWrite, locale)}</p><p className="text-muted-foreground">{t("workflow.interface.reasoning")}{" "}{formatNumber(selectedSpan.tokens.reasoning, locale)}{t("observe.observabilityRunsPage.includedInOutput")}</p><p className="mt-1 font-mono">{t("observe.analytics.cost")}{" "}{selectedSpan.cost.available ? formatUSD(selectedSpan.cost.totalUsd ?? 0, locale) : t("observe.analytics.unknown")}</p></div>}<DisclosureRoot className="mt-4"><DisclosureTrigger className="flex min-h-8 w-full items-center justify-between text-xs font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring">{t("observe.observabilityRunsPage.spanAttributes")}{" "}<ChevronRight size={13}/></DisclosureTrigger><DisclosureContent className="data-[state=closed]:hidden"><pre className="mt-2 max-h-56 overflow-auto bg-surface-subtle p-3 text-2xs leading-5">{JSON.stringify(selectedSpan.attributes, null, 2)}</pre></DisclosureContent></DisclosureRoot></aside>}
          </div>
        ) : (
          <RunState title={t("observe.observabilityRunsPage.noSpanDetailsAvailable")} />
        )}
        {spans.length > 0 && <RunCallHeatmap spans={spans} durationMillis={overview?.durationMs ?? run.durationMillis} onSpan={(span) => setSelectedSpanId(span.id)} />}
        {spans.length > 0 && (
          <footer className="flex gap-2 border-t border-border px-4 py-3 text-xs text-muted-foreground flex-row items-center justify-between">
            <span>
              {spans.length > 8
                ? t("observe.observabilityRunsPage.previewingTheFirst8OfValueSpans", { value1: spans.length , count: Number(spans.length)})
                : t("observe.observabilityRunsPage.openTheFullViewForTimelinesAttributes")}
            </span>
            <Link
              className="inline-flex items-center gap-1 font-semibold hover:underline"
              to={
                run.workloadKind === "development_machine"
                  ? evidenceHref
                  : `${evidenceHref}&tab=trace`
              }
            >
              {run.workloadKind === "development_machine"
                ? t("observe.observabilityRunsPage.viewInAgentSession")
                : t("observe.observabilityRunsPage.openFullExecutionPath")}{" "}
              <ChevronRight size={14} />
            </Link>
          </footer>
        )}
      </section>
      {canPurgeContent && (
        <section className="mt-5 flex gap-3 border-l-2 border-destructive bg-destructive-soft p-4 flex-row items-center justify-between">
          <div>
            <strong className="text-sm text-destructive">{t("observe.observabilityRunsPage.administratorActions")}</strong>
            <p className="mt-1 text-xs text-destructive">
              {t("observe.observabilityRunsPage.immediatelyClearsPromptAndResponseContentTrace")}</p>
          </div>
          <Button
            variant="destructive"
            size="sm"
            disabled={purge.isPending || run.availability === "purged"}
            onClick={() => setPurgeOpen(true)}
          >
            <Trash2 size={14} />
            {purge.isPending ? t("observe.observabilityExecutionPage.clearing") : t("observe.observabilityRunsPage.clearSessionContent")}
          </Button>
        </section>
      )}
      <Dialog
        open={purgeOpen}
        title={t("observe.observabilityRunsPage.clearSessionContent")}
        eyebrow={t("observe.observabilityRunsPage.irreversibleAction")}
        busy={purge.isPending}
        closeDisabled={purge.isPending}
        onClose={() => setPurgeOpen(false)}
        footer={
          <>
            <Button
              variant="outline"
              disabled={purge.isPending}
              onClick={() => setPurgeOpen(false)}
            >
              {t("environment.environmentDetail.cancel")}</Button>
            <Button
              variant="destructive"
              disabled={purge.isPending}
              onClick={() =>
                purge.mutate(undefined, {
                  onSuccess: () => setPurgeOpen(false),
                })
              }
            >
              <Trash2 size={14} />
              {purge.isPending ? t("observe.observabilityExecutionPage.clearing") : t("observe.observabilityExecutionPage.confirmClearContent")}
            </Button>
          </>
        }
      >
        <p className="text-sm leading-6 text-muted-foreground">
          {t("observe.observabilityRunsPage.immediatelyClearsPromptAndResponseContentTrace2")}</p>
        {purge.isError && (
          <p className="mt-3 text-xs text-destructive" role="alert">
            {t("observe.observabilityRunsPage.unableToClearContentRefreshRunStatus")}</p>
        )}
      </Dialog>
    </PageFrame>
  );
}

export function ObservabilitySessionPage() {
  const { t, locale } = useI18n();
  const { workspaceId = "", sessionId = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const page = Math.max(1, Number(params.get("page") ?? 1) || 1);
  const session = useQuery({
    queryKey: ["observability-session", workspaceId, sessionId, page],
    queryFn: () => getObservabilitySession(workspaceId, sessionId, { page, size: 50 }),
    refetchInterval: adaptivePollInterval({
      baseMs: 10_000,
      maxMs: 60_000,
      when: (query) => Boolean(query.state.data?.runs?.some((run: { status: string }) => run.status === "running" || run.status === "queued" || run.status === "pending")),
    }),
  });
  if (session.isLoading)
    return (
      <PageFrame className="bg-canvas">
        <RunState title={t("observe.observabilityRunsPage.loadingAgentSession")} />
      </PageFrame>
    );
  if (session.isError || !session.data)
    return (
      <PageFrame className="bg-canvas">
        <RunState title={t("observe.observabilityRunsPage.agentSessionNotFoundOrInaccessible")} error />
      </PageFrame>
    );
  const data = session.data;
  const fields: SessionHeatField[] = [
    { label: t("workflow.interface.input"), value: (run) => run.inputTokens, known: hasReportedUsage, format: (value) => compact(value, locale), tab: "cost" },
    { label: t("workflow.interface.cacheRead"), value: (run) => run.cacheReadTokens ?? 0, known: hasReportedUsage, format: (value) => compact(value, locale), tab: "cost" },
    { label: t("workflow.interface.output"), value: (run) => run.outputTokens, known: hasReportedUsage, format: (value) => compact(value, locale), tab: "cost" },
    { label: t("workflow.interface.reasoning"), value: (run) => run.reasoningTokens ?? 0, known: hasReportedUsage, format: (value) => compact(value, locale), tab: "cost" },
    { label: t("observe.analytics.cost"), value: (run) => run.estimatedCostUsd, known: hasReportedCost, format: (value) => money(value, locale), tab: "cost" },
    { label: t("workflow.detail.tool"), value: (run) => run.toolCalls, known: () => true, format: (value) => compact(value, locale), tab: "trace" },
    { label: t("workflow.interface.duration"), value: (run) => run.durationMillis, known: () => true, format: (value) => compact(value, locale), tab: "trace" },
    { label: t("workflow.interface.errors"), value: (run) => run.status === "failed" ? 1 : 0, known: () => true, format: String, tab: "trace" },
  ];
  const maxes = fields.map((field) => Math.max(...data.runs.filter(field.known).map(field.value), 0) || 1);
  const setPage = (next: number) => { const copy = new URLSearchParams(params); next > 1 ? copy.set("page", String(next)) : copy.delete("page"); setParams(copy); };
  return (
    <PageFrame data-slot="observability-session" className="bg-canvas">
      <PageHeader
        back={{
          label: t("observe.observabilityRunsPage.backToExecutionRecords"),
          to: `/w/${workspaceId}/observability?scope=sessions`,
        }}
        meta={t("observe.observabilityRunsPage.conversationExecutionRecords")}
        title={data.conversation.conversation.title || t("observe.observabilityRunsPage.untitledSession")}
        description={<code className="block truncate text-xs text-muted-foreground">{data.sessionId}</code>}
      />
      <UnknownUsageNotice summary={data.summary} />
      <SummaryStrip summary={data.summary} />
      <section className="py-6">
        <h2 className="text-base font-semibold">{t("observe.observabilityRunsPage.sessionTurnHeatmap")}</h2>
        <p className="mt-1 text-xs text-muted-foreground">{t("observe.observabilityRunsPage.eachRowRepresentsAnActuallyLinkedRun")}</p>
        <div className="mt-4 overflow-x-auto">
          <div className="grid min-w-216 grid-cols-[minmax(12rem,1fr)_repeat(8,minmax(5rem,0.55fr))] text-xs">
            <span className="border-b border-border px-3 py-3 font-medium text-muted-foreground">{t("observe.observabilityRunsPage.userTurnRun")}</span>
            {fields.map((field) => <span key={field.label} className="border-b border-border px-2 py-3 text-center font-medium text-muted-foreground">{field.label}</span>)}
            {data.runs.map((run, row) => <SessionHeatRow key={run.runId} workspaceId={workspaceId} run={run} row={row} fields={fields} maxes={maxes} />)}
          </div>
        </div>
        <Pagination page={page} size={50} total={data.runTotal} onPage={setPage} />
      </section>
    </PageFrame>
  );
}

export type SessionHeatField = { label: string; value: (run: ObservabilityRun) => number; known: (run: ObservabilityRun) => boolean; format: (value: number) => string; tab: "cost" | "trace" };

export function SessionHeatRow({ workspaceId, run, row, fields, maxes }: { workspaceId: string; run: ObservabilityRun; row: number; fields: SessionHeatField[]; maxes: number[] }) {
  const { t } = useI18n();
  return <><Link className="min-w-0 border-b border-border px-3 py-3 hover:bg-surface-subtle" to={`/w/${workspaceId}/observability/${run.runId}?fromSession=${encodeURIComponent(run.workloadId || "")}`}><strong className="block truncate">{t("observe.observabilityRunsPage.page")}{" "}{row + 1} {t("observe.observabilityRunsPage.turns")}{" "}{run.title || t("workflow.interface.agentRun")}</strong><code className="mt-1 block truncate text-3xs text-muted-foreground">{run.runId}</code></Link>{fields.map((field, index) => { const value = field.value(run); const unknown = !field.known(run); const level = unknown ? 0 : Math.max(1, Math.ceil(value / maxes[index] * 4)); const display = unknown ? t("observe.analytics.unknown") : field.format(value); return <Link key={field.label} data-slot="session-heat-cell" data-level={level} aria-label={t("observe.observabilityRunsPage.turnValueValueValueViewRun", { value1: row + 1, value2: field.label, value3: display })} title={display} to={`/w/${workspaceId}/observability/${run.runId}?fromSession=${encodeURIComponent(run.workloadId || "")}&tab=${field.tab}`} className={cn("m-1 flex min-h-10 items-center justify-center rounded-sm border border-border font-mono outline-none focus-visible:ring-3 focus-visible:ring-focus-soft", unknown && "bg-surface-subtle text-muted-foreground", level === 1 && "bg-success/20 text-foreground", level === 2 && "bg-success/40 text-foreground", level === 3 && "bg-success/65 text-success-foreground", level === 4 && "bg-success text-success-foreground")}>{display}</Link>; })}</>;
}

function hasReportedCost(run: ObservabilityRun) {
  if (run.costKnown !== undefined) return run.costKnown;
  return run.estimatedCostUsd > 0;
}
function EvidenceBanner({
  healthy,
  title,
  detail,
}: {
  healthy?: boolean;
  title: string;
  detail: string;
}) {
  return (
    <section
      className={cn(
        "mt-5 flex items-start gap-3 border-l-2 px-3 py-3 text-xs leading-5",
        healthy
          ? "border-success bg-success-soft text-success"
          : "border-warning bg-warning-soft text-warning",
      )}
    >
      <span className="mt-0.5">
        {healthy ? <CheckCircle2 size={16} /> : <AlertTriangle size={16} />}
      </span>
      <div>
        <strong className="block text-sm">{title}</strong>
        <span className="mt-1 block">{detail}</span>
      </div>
    </section>
  );
}

import { RunNotifications } from "../../components/fusion-agents/run-notifications";
import { useEffect, useRef, useState } from "react";
import { Download, FileText, MoreHorizontal, RotateCcw } from "lucide-react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { RunDagSection } from "../../components/fusion-agents/run-dag";
import { RunSnapshotSection } from "../../components/fusion-agents/run-snapshot";
import { DegradedHint, isDegraded } from "../../components/fusion-agents/degraded-hint";
import { RunDeliverDestination } from "../../components/fusion-agents/run-im-delivery-status";
import { RunStatusText, SampleDataNotice, useAgentsHref } from "../../components/fusion-agents/primitives";
import { PageColumn, PageField, PageFrame, PageHeader, PageSection } from "../../components/product/page";
import { QueryState } from "../../components/query-state";
import { TraceIdButton } from "../../components/trace-id-button";
import { FilterSelect, IdCell, ResourceTable, RowActions, usePagination } from "../../components/fusion-agents/resource-table";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../components/ui/dropdown-menu";
import { Button } from "../../components/ui/button";
import { cn } from "../../lib/utils";
import { Disclosure } from "../../components/ui/disclosure";
import { Empty, EmptyAvatar, EmptyContent, EmptyHeader, EmptyTitle } from "../../components/ui/empty";
import { Input } from "../../components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { ReadableDocument } from "./run-output-view";
import { RunResultSource } from "./run-result-source";
import { RunTraceSection } from "./run-trace-section";
import { RunTriggerSourceCard } from "./run-trigger-source-card";
import { useEnvironments, useImGroups, useRun, useRuns, useWaits } from "../../lib/fusion-agents/api-context";
import { useArtifactLink, useCancelRun, useRerun, useResolveWait } from "../../lib/fusion-agents/mutations";
import { describeError } from "../../lib/query-feedback";
import { createRequestId } from "../../lib/request-id";
import type { ImGroup, RunArtifact, RunDetail, RunEvent, RunStatus, RunSummary, WaitItem } from "../../lib/fusion-agents/contract";
import { formatBytes } from "../../lib/fusion-agents/flow-rules";
import { formatDurationMillis, formatRunCost, formatRunCostWithBudget } from "../../lib/fusion-agents/run-format";
import { resolveImDeliveryView } from "../../lib/fusion-agents/run-im-delivery";
import { countCompletedSteps, runText } from "../../lib/fusion-agents/run-projection";
import { useI18n } from "../../components/use-i18n";
import { RunStateSource } from "./run-state-source";
import { RunMemorySection } from "./flow-memory-section";
import type { MessageKey } from "../../lib/i18n";

const TONE: Record<NonNullable<RunEvent["tone"]>, string> = { ok: "text-success", warn: "text-warning", error: "text-destructive", info: "text-info" };

type StatusFilter = "all" | RunStatus;
const STATUS_OPTIONS: { value: StatusFilter; label: MessageKey }[] = [
  { value: "all", label: "agents.runs.list.statusAll" }, { value: "queued", label: "agents.runs.list.statusQueued" },
  { value: "running", label: "agents.runs.list.statusRunning" }, { value: "waiting", label: "agents.runs.list.statusWaiting" },
  { value: "succeeded", label: "agents.runs.list.statusSucceeded" }, { value: "failed", label: "agents.runs.list.statusFailed" },
  { value: "canceled", label: "agents.runs.list.statusCanceled" },
];

function canCancel(status: RunStatus): boolean {
  return status === "queued" || status === "running" || status === "waiting";
}

export function RunsPage() {
  const { t, locale } = useI18n();
  const runs = useRuns();
  const navigate = useNavigate();
  const href = useAgentsHref();
  const [search, setSearch] = useSearchParams();
  const query = search.get("q") ?? "";
  const status = STATUS_OPTIONS.find((option) => option.value === search.get("status"))?.value ?? "all";
  const flow = search.get("flow") ?? "all";
  const updateFilter = (key: string, value: string) => setSearch((previous) => { const next = new URLSearchParams(previous); if (!value || (key !== "q" && value === "all")) next.delete(key); else next.set(key, value); return next; }, { replace: true });
  const q = query.trim().toLowerCase();
  const shown = (runs.data ?? []).filter((r) => (status === "all" || r.status === status) && (flow === "all" || r.flowId === flow) && (!q || r.flowName.toLowerCase().includes(q) || r.id.toLowerCase().includes(q)));
  const pager = usePagination(shown, `${q}|${status}|${flow}`);
  const filtered = (Boolean(q) || status !== "all" || flow !== "all") && Boolean(runs.data?.length);
  const clearFilters = () => setSearch({});
  const goToFlows = <Button asChild variant="outline" size="sm"><Link to={href("flows")}>{t("agents.runs.list.goToFlows")}</Link></Button>;
  const statusOptions = STATUS_OPTIONS.map((o) => ({ value: o.value, label: t(o.label) }));
  const flowOptions = [{ value: "all", label: t("automation.traces.allFlows") }, ...Array.from(new Map((runs.data ?? []).map((run) => [run.flowId, { value: run.flowId, label: run.flowName }])).values())];
  return (
    <PageFrame>
      <PageColumn variant="settings" className="@container">
        <PageHeader title={t("agents.term.runs")} description={t("automation.traces.scope")} meta={<SampleDataNotice />} />
        <ResourceTable label={t("agents.term.runs")} search={query} onSearch={(value) => updateFilter("q", value)} searchPlaceholder={t("agents.runs.list.searchPlaceholder")} pager={pager}
          filter={<><FilterSelect label={t("agents.runs.list.status")} value={status} options={statusOptions} onChange={(value) => updateFilter("status", value)} /><FilterSelect label={t("automation.traces.flow")} value={flow} options={flowOptions} onChange={(value) => updateFilter("flow", value)} /></>}>
          <QueryState query={runs} isEmpty={shown.length === 0} empty={{ title: t("agents.runs.list.empty"), action: goToFlows }} filteredEmpty={filtered ? { title: t("agents.runs.list.noMatch"), onClear: clearFilters } : undefined}>
          <Table stickyActions className="text-xs">
            <TableHeader><TableRow><TableHead>ID</TableHead><TableHead>{t("automation.traces.flow")}</TableHead><TableHead>{t("agents.runs.list.result")}</TableHead><TableHead className="hidden @2xl:table-cell">{t("agents.runs.list.source")}</TableHead><TableHead>{t("automation.traces.executionDuration")}</TableHead><TableHead>{t("automation.traces.actualCost")}</TableHead><TableHead>{t("agents.runs.list.time")}</TableHead><TableHead className="w-36"><span className="sr-only">{t("agents.runs.list.actions")}</span></TableHead></TableRow></TableHeader>
            <TableBody>
              {pager.rows.map((r) => (
                <TableRow key={r.id} className="cursor-pointer" onClick={() => navigate(href(`runs/${r.id}`))}>
                  <TableCell className="max-w-36 overflow-hidden"><Link to={href(`runs/${r.id}`)} className="rounded-sm hover:underline focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft" onClick={(event) => event.stopPropagation()}><IdCell id={r.id} /></Link></TableCell>
                  <TableCell className="font-semibold">{r.flowName}{r.trial && <span className="ml-2 text-xs font-normal text-muted-foreground">{t("agents.action.testRun")}</span>}</TableCell>
                  <TableCell><span className="flex min-w-0 max-w-64 items-center gap-2"><RunStatusText status={r.status} /><span className="hidden min-w-0 truncate text-xs @3xl:inline">{runText(t, r.conclusion)}</span></span></TableCell>
                  <TableCell className="hidden @2xl:table-cell">{runText(t, r.source)}</TableCell>
                  <TableCell className="whitespace-nowrap tabular-nums">{r.activeMillis == null ? "—" : formatDurationMillis(r.activeMillis)}</TableCell>
                  <TableCell className="whitespace-nowrap tabular-nums">{formatRunCost(r.usage, locale)}</TableCell>
                  <TableCell className="whitespace-nowrap text-muted-foreground">{r.createdAt}</TableCell>
                  <TableCell onClick={(e) => e.stopPropagation()}><RowActions primary={<RunPrimaryAction run={r} />} menu={<RunMenu run={r} />} /></TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          </QueryState>
        </ResourceTable>
      </PageColumn>
    </PageFrame>
  );
}

/** 等待中：去处理；失败或取消：用原来的输入重新运行；执行中和成功：点击行查看即可。 */
function RunPrimaryAction({ run }: { run: RunSummary }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const href = useAgentsHref();
  const rerun = useRerun(run.trial);
  if (run.status === "waiting") return <Button size="sm" aria-label={t("agents.runs.action.handleRun", { id: run.id })} onClick={() => navigate(href(`runs/${run.id}`))}>{t("agents.runs.action.handle")}</Button>;
  if (run.status !== "failed" && run.status !== "canceled") return null;
  const start = () => rerun.mutate({ runId: run.id, flowId: run.flowId, idempotencyKey: createRequestId() }, { onSuccess: ({ runId }) => navigate(href(`runs/${runId}`)) });
  return <Button variant="outline" size="sm" disabled={rerun.isPending} aria-label={t("agents.runs.action.rerunRun", { id: run.id })} onClick={start}><RotateCcw className="size-3.5" aria-hidden="true" />{t("agents.runs.action.rerun")}</Button>;
}

function RunMenu({ run }: { run: RunSummary }) {
  const { t } = useI18n();
  const cancelRun = useCancelRun();
  const active = canCancel(run.status);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild><Button variant="ghost" size="icon" aria-label={t("agents.runs.action.more", { id: run.id })}><MoreHorizontal className="size-4" aria-hidden="true" /></Button></DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem disabled={!active || cancelRun.isPending} onSelect={() => cancelRun.mutate(run.id)}>{t("agents.runs.action.cancelRun")}</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** 回答一项待办。onResolved 在提交成功后调用，例如关闭回答弹窗；回答框同时清空，防止重复提交。 */
export function WaitActions({ wait, onResolved }: { wait: WaitItem; onResolved?: () => void }) {
  const { t } = useI18n();
  const resolve = useResolveWait();
  const [answer, setAnswer] = useState("");
  const submitAnswer = () => {
    const text = answer.trim();
    if (!text || resolve.isPending) return;
    resolve.mutate({ id: wait.id, decision: { kind: "answer", text } }, { onSuccess: () => { setAnswer(""); onResolved?.(); } });
  };
  if (wait.kind !== "question") return null;
  return (
    <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); submitAnswer(); }}>
      <Input aria-label={t("agents.runs.answer.label")} placeholder={t("agents.runs.answer.placeholder")} value={answer} onChange={(e) => setAnswer(e.target.value)} />
      <Button size="sm" type="submit" disabled={!answer.trim() || resolve.isPending}>{t("agents.runs.answer.send")}</Button>
    </form>
  );
}

/** 正式运行设置了结果去向时，返回群名称；试运行不发送结果。 */
function deliverName(run: RunDetail, groups: ImGroup[], platformDirectLabel: string): string | undefined {
  if (run.trial || !run.deliverTo) return undefined;
  if (run.deliverTo.startsWith("platform:")) return platformDirectLabel;
  return groups.find((g) => g.chatId === run.deliverTo)?.name ?? run.deliverTo;
}

function RunSummarySection({ run }: { run: RunDetail }) {
  const { t, locale } = useI18n();
  const href = useAgentsHref();
  const done = countCompletedSteps(run.steps);
  const showFailure = run.status === "failed" || run.status === "canceled";
  const failureText = showFailure ? runText(t, run.conclusion) : null;
  const failureCode = showFailure && run.failure && !run.failure.startsWith("\u0000") ? run.failure : null;
  const isTimeoutFailure = showFailure && (run.failure === "run_timeout" || run.failure === "sandbox_deadline_exceeded" || run.failure === "sandbox_start_timeout");
  return (
    <PageSection title={t("agents.runs.detail.summary")}>
      <div className="grid gap-0 divide-y divide-border @lg:grid-cols-2">
        <PageField label={t("agents.runs.list.status")}><RunStatusText status={run.status} /></PageField>
        <PageField label={t("agents.runs.detail.duration")}><span className="text-sm tabular-nums">{run.activeMillis == null ? t(run.status === "queued" ? "agents.runs.detail.durationNotStarted" : "automation.traces.notRecorded") : formatDurationMillis(run.activeMillis)}</span></PageField>
        <PageField label={t("agents.runs.detail.cost")}><span className="text-sm tabular-nums">{formatRunCostWithBudget(run.usage, run.budgetUsd, locale)}</span></PageField>
        <PageField label={t("agents.runs.detail.stepsProgress")}><span className="text-sm tabular-nums">{t("agents.runs.detail.stepsProgressValue", { done: done, total: run.steps.length })}</span></PageField>
        <PageField label={t("agents.runs.detail.revision")}><span className="text-sm tabular-nums">{run.revision}</span></PageField>
        {failureText && (
          <PageField label={t("agents.runs.detail.failure")}>
            <span className="text-sm text-destructive">{failureText}</span>
            {failureCode && <span className="mt-0.5 block text-xs text-muted-foreground">{t("agents.runs.failure.codeHint", { code: failureCode })}</span>}
            {isTimeoutFailure && run.flowId && (
              <Link to={href(`flows/${encodeURIComponent(run.flowId)}#flow-policy`)} className="mt-1 inline-flex items-center gap-1 text-xs font-medium text-primary underline-offset-4 hover:underline">
                {t("agents.runs.failure.adjustTimeLimit")}
              </Link>
            )}
          </PageField>
        )}
      </div>
    </PageSection>
  );
}

function RunBody({ run, wait, deliverName, artifactUri }: { run: RunDetail; wait?: WaitItem; deliverName?: string; artifactUri: string | null }) {
  const { t, locale } = useI18n();
  const [view, setView] = useState(artifactUri || !run.steps.length ? "info" : "trace");
  return <div className="flex min-h-0 flex-1 flex-col">
    {wait && <div className="mb-3 flex shrink-0 flex-wrap items-center justify-between gap-3 rounded-md border border-warning bg-warning-soft p-3"><div className="min-w-0 text-xs"><strong>{wait.title}</strong>{wait.operation && <code className="ml-2 text-muted-foreground">{wait.operation}</code>}</div><WaitActions wait={wait} /></div>}
    <Tabs value={view} onValueChange={setView} className="flex min-h-0 flex-1 flex-col">
      <div className="flex shrink-0 items-center justify-between gap-4 border-b border-border px-7 xl:px-10">
        <TabsList variant="underline" aria-label={t("automation.traces.views")} className="border-b-0"><TabsTrigger variant="underline" value="trace" disabled={!run.steps.length}>{t("agents.term.runs")}</TabsTrigger><TabsTrigger variant="underline" value="info">{t("automation.traces.info")}</TabsTrigger></TabsList>
        {view === "trace" && <div className="flex flex-wrap items-center gap-4 text-xs text-muted-foreground"><span title={t("agents.runs.detail.duration")} className="font-mono">{run.activeMillis == null ? "—" : formatDurationMillis(run.activeMillis)}</span><span title={t("agents.runs.detail.stepsProgress")} className="font-mono">{t("agents.runs.detail.stepsProgressValue", { done: countCompletedSteps(run.steps), total: run.steps.length })}</span><span title={t("agents.runs.detail.cost")} className="font-mono">{formatRunCostWithBudget(run.usage, run.budgetUsd, locale)}</span></div>}
      </div>
      <TabsContent value="trace" className="min-h-0 flex-1 overflow-hidden"><RunTraceSection run={run} /></TabsContent>
      <TabsContent value="info" className="min-h-0 flex-1 overflow-auto px-7 py-5 xl:px-10"><RunInformation run={run} deliverName={deliverName} artifactUri={artifactUri} /></TabsContent>
    </Tabs>
  </div>;
}

function RunInformation({ run, deliverName, artifactUri }: { run: RunDetail; deliverName?: string; artifactUri: string | null }) {
  const { t } = useI18n();
  const deliveryView = deliverName ? resolveImDeliveryView(run) : null;
  const showSteps = run.steps.length > 0;
  return (
    <div className="grid min-w-0 gap-6 @4xl:grid-cols-[minmax(0,1fr)_minmax(0,24rem)] @4xl:items-start">
    <div className="grid min-w-0 gap-6">
      {showSteps && <RunSummarySection run={run} />}
      {(!showSteps || run.status === "succeeded") && <RunResultSource runId={run.id} text={runText(t, run.conclusion)} />}
      <RunDagSection run={run} />
      {deliverName && deliveryView && <RunDeliverDestination groupName={deliverName} view={deliveryView} />}
      <RunSnapshotSection run={run} />
    </div>
    <div className="grid min-w-0 gap-6">
      <RunTriggerSourceCard source={run.triggerSource} />
      {Object.keys(run.inputs).length > 0 && <PageSection title={t("agents.runs.detail.inputs")}><ReadableDocument value={run.inputs} /></PageSection>}
      {run.notifications?.some(rule => rule.events.includes(run.status as "succeeded" | "failed" | "canceled")) && <RunNotifications runId={run.id} expected={run.notifications.filter(rule => rule.events.includes(run.status as "succeeded" | "failed" | "canceled")).map(rule => rule.connectionId)} />}
      {run.state && <RunStateSource state={run.state} />}
      <RunMemorySection run={run} />
      {run.artifacts.length > 0 && <PageSection title={t("agents.term.files")}><div className="divide-y divide-border">{run.artifacts.map((a) => <ArtifactRow key={a.file.uri} runId={run.id} artifact={a} located={a.file.uri === artifactUri} />)}</div></PageSection>}
      <Disclosure title={t("agents.runs.detail.activity")}>
        <ol className="grid gap-2 text-xs">{run.events.map((e, i) => <li key={i} className="grid grid-cols-[72px_minmax(0,1fr)] gap-3"><span className="font-mono text-xs text-muted-foreground">{e.at}</span><span className={e.tone ? TONE[e.tone] : undefined}>{runText(t, e.text)}</span></li>)}</ol>
      </Disclosure>
    </div>
    </div>
  );
}

/**
 * 产物只记录 S3 指针。下载时换取临时链接，不在页面中保存链接。
 * IM 消息中的产物链接带 artifact 参数。located 为 true 时，这一行滚动到可见位置并高亮，焦点放在下载按钮上。
 */
export function ArtifactRow({ runId, artifact, located }: { runId: string; artifact: RunArtifact; located: boolean }) {
  const { t } = useI18n();
  const link = useArtifactLink();
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!located) return;
    button.current?.scrollIntoView?.({ block: "center" });
    button.current?.focus();
  }, [located]);
  const download = () => link.mutate({ runId, uri: artifact.file.uri }, {
    onSuccess: (href) => {
      const anchor = document.createElement("a");
      anchor.href = href;
      anchor.download = artifact.file.name;
      anchor.click();
    },
  });
  return (
    <div data-located={located || undefined} className={cn("grid gap-1 py-3", located && "-mx-2 rounded-lg bg-info-soft px-2")}>
      <div className="flex items-center gap-3">
        <FileText className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span className="grid min-w-0 flex-1 gap-0.5">
          <span className="truncate text-sm font-semibold">{artifact.file.name}</span>
          <span className="text-xs text-muted-foreground">{artifact.stepName} · {formatBytes(artifact.file.sizeBytes)}</span>
        </span>
        <Button ref={button} variant="ghost" size="icon" aria-label={t("agents.runs.action.download", { name: artifact.file.name })} disabled={link.isPending} onClick={download}><Download className="size-4" aria-hidden="true" /></Button>
      </div>
      <code className="truncate font-mono text-xs text-muted-foreground" title={artifact.file.uri}>{artifact.file.uri}</code>
      {link.isError && <p role="alert" className="text-xs text-destructive">{t("agents.runs.detail.downloadFailed")}<TraceIdButton error={link.error} inline /></p>}
    </div>
  );
}

/** 运行不存在（已删除或链接有误）：不给重试，只给回到运行记录的入口。 */
function RunNotFound() {
  const { t } = useI18n();
  const href = useAgentsHref();
  return (
    <Empty data-view="notFound">
      <EmptyHeader><EmptyAvatar state="idle" /><EmptyTitle>{t("agents.runs.detail.notFound")}</EmptyTitle></EmptyHeader>
      <EmptyContent><Button asChild variant="outline" size="sm"><Link to={href("runs")}>{t("agents.runs.detail.backToRuns")}</Link></Button></EmptyContent>
    </Empty>
  );
}

/** 页面标题行的说明：环境名称读取失败时显示环境 ID 和提示。 */
function RunMeta({ run, envs }: { run: RunDetail; envs: ReturnType<typeof useEnvironments> }) {
  const { t } = useI18n();
  const degraded = isDegraded(envs);
  const envName = envs.data?.find((e) => e.id === run.environmentId)?.name ?? (degraded ? run.environmentId : "");
  return <>{`${envName} · ${runText(t, run.source)} · ${run.createdAt}`}{degraded && " "}<DegradedHint active={degraded} message={t("agents.degraded.environments")} onRetry={() => void envs.refetch()} /></>;
}

/** 运行详情。运行不存在时显示“不存在”；其他读取失败显示可以重试的错误；刷新失败时保留已读到的内容。 */
export function RunPage() {
  const { t } = useI18n();
  const { runId = "" } = useParams();
  const href = useAgentsHref();
  const run = useRun(runId);
  // 只显示当前运行尚未处理的问题；过滤旧客户端缓存的审批项。
  const waits = useWaits(run.data?.status === "waiting").data ?? [];
  const envs = useEnvironments();
  const groups = useImGroups().data ?? [];
  const [search] = useSearchParams();
  const cancelRun = useCancelRun();
  const notFound = run.status === "error" && run.data === undefined && describeError(run.error, { t }).kind === "notFound";
  const r = run.data;
  // 标题行一直显示，首次读取失败时也保留返回链接；只替换下面的内容。
  return (
    <PageFrame variant="workbench-bleed">
      <PageColumn variant="settings" className="flex min-h-0 flex-1 flex-col">
        <div className="shrink-0 px-7 pt-4 xl:px-10"><PageHeader title={r?.flowName ?? ""} actions={<><Button asChild variant="file" size="xs"><Link data-focus-fallback="" to={href("runs")}>{t("agents.term.runs")}</Link></Button>{r && <><RunStatusText status={r.status} />{canCancel(r.status) && <Button variant="outline" size="sm" disabled={cancelRun.isPending} onClick={() => cancelRun.mutate(r.id)}>{t("agents.runs.action.cancelRun")}</Button>}</>}</>}
          meta={r && <RunMeta run={r} envs={envs} />} /></div>
        {notFound ? <RunNotFound /> : (
          <QueryState query={run} isEmpty={false} empty={{ title: t("agents.runs.detail.notFound") }}>
            {r && <RunBody key={`${r.id}|${search.get("artifact") ?? ""}`} run={r} wait={r.status === "waiting" ? waits.find((w) => w.runId === r.id && w.kind === "question") : undefined} deliverName={deliverName(r, groups, t("agents.flows.platformDirectDestination"))} artifactUri={search.get("artifact")} />}
          </QueryState>
        )}
      </PageColumn>
    </PageFrame>
  );
}

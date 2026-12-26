import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { Archive, ArrowUpRight, Bookmark, CalendarClock, CheckCheck, CircleHelp, ClipboardCheck, Inbox, Laptop, LoaderCircle, RefreshCw, ShieldCheck, TriangleAlert } from "lucide-react";
import { useConsoleInboxIdentity, useConsoleStateMutation as useMutation, useConsoleStateQuery as useQuery, useConsoleStateQueryClient as useQueryClient, useConsoleStateTopicMode } from "../components/console-state-provider";
import { loadInbox, visibleInboxKinds, visibleInboxSources, type InboxFeed, type InboxFeedResult, type InboxFilters, type InboxItem, type InboxKind, type InboxSource, type NativeInboxSourceReason } from "../api/coordination";
import { skybotScheduleTriageBatch } from "../api/generated/skybot-schedules/skybot-schedules";
import { PageFrame, PageHeader, PageSearch, PageState, PageToolbar } from "../components/product/page";
import { Button } from "../components/ui/button";
import { SelectControl } from "../components/ui/select";
import { sonnerNotifier } from "../lib/query-feedback";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { Popover, PopoverContent, PopoverTrigger } from "../components/ui/popover";
import { InboxDetail, InboxStatus } from "../components/coordination-inbox-detail";
import { expiryTime, useExpiryRefresh } from "../components/assistant-interaction/use-expiry-refresh";
import { useI18n } from "../components/use-i18n";
import { useCurrentIdentity } from "../lib/auth-api";
import { currentExecutionEnvironment, executionEnvironmentKey } from "../lib/execution-environment";
import { adaptivePollInterval } from "../lib/query-feedback";
import { followupReference, loadFollowupStatuses, readInboxFollowing, saveInboxFollowing, type InboxFollowup, type FollowupStatus } from "../lib/inbox-followup";
import { cn } from "../lib/utils";

const kindIcons = { questions: CircleHelp, authorization: ShieldCheck, acceptance: ClipboardCheck, triage: CalendarClock };
type InboxPages = Partial<Record<InboxFeed, number>>;

export function CoordinationInboxPage() {
  const { workspaceId = "" } = useParams();
  const identity = useCurrentIdentity();
  const access = useConsoleStateTopicMode("tasks.summary");
  const { t } = useI18n();
  if (access.status === "unauthorized") return <PageFrame><PageHeader title={t("workOverview.inbox")} /><PageState kind="error" title={t("coordination.loadFailed")} action={<Button onClick={() => void access.recheckAccess?.()}>{t("common.retry")}</Button>} /></PageFrame>;
  if (identity.isError || !identity.data) return <PageFrame><PageHeader title={t("workOverview.inbox")} /><PageState kind={identity.isError ? "error" : "loading"} title={t(identity.isError ? "coordination.loadFailed" : "workOverview.loading")} action={identity.isError ? <Button onClick={() => void identity.refetch()}>{t("common.retry")}</Button> : undefined} /></PageFrame>;
  return <InboxWorkspace key={JSON.stringify([workspaceId, identity.data.userId, executionEnvironmentKey(currentExecutionEnvironment())])} workspaceId={workspaceId} userId={identity.data.userId} />;
}

/** 跟进只存用户选择的来源引用，执行状态每次从原对象读取。 */
function InboxWorkspace({ workspaceId, userId }: { workspaceId: string; userId: string }) {
  const { t, formatDateTime, formatError } = useI18n();
  const queryClient = useQueryClient();
  const inboxIdentity = useConsoleInboxIdentity();
  const [params, setParams] = useSearchParams();
  const availableSources = visibleInboxSources();
  const availableKinds = visibleInboxKinds();
  const view = params.get("view") ?? "all";
  const followingView = view === "following";
  const filters: InboxFilters = { source: availableSources.includes(params.get("source") as InboxSource) ? params.get("source") as InboxSource : "all", kind: availableKinds.includes(view as InboxKind) ? view as InboxKind : "all" };
  const [search, setSearch] = useState("");
  const searchRef = useRef<HTMLInputElement>(null);
  const selectionTrigger = useRef<HTMLButtonElement | null>(null);
  const [sort, setSort] = useState("newest");
  const paginationScope = JSON.stringify([filters.source, filters.kind, followingView]);
  const [pagination, setPagination] = useState<{ scope: string; pages: InboxPages; previous?: InboxPages }>(() => ({ scope: paginationScope, pages: {} }));
  const pages = pagination.scope === paginationScope ? pagination.pages : {};
  const previousPages = pagination.scope === paginationScope ? pagination.previous : undefined;
  const [selected, setSelected] = useState<InboxItem | null>(null);
  const [selectedFollowup, setSelectedFollowup] = useState<InboxFollowup | null>(null);
  const environment = executionEnvironmentKey(currentExecutionEnvironment());
  const { following, storageError, save, follow } = useInboxFollowing(userId, workspaceId, environment);
  const [drafts, setDrafts] = useState<Record<string, Record<string, unknown>>>({});
  const inboxPrefix = ["coordination-inbox", userId, workspaceId, filters] as const;
  const inboxKey = [...inboxPrefix, pages, environment] as const;
  const followingKey = ["inbox-following", userId, workspaceId, following, environment] as const;
  const result = useQuery({ queryKey: inboxKey, queryFn: ({ signal, client, queryKey }) => {
    const previous = client.getQueryData<InboxFeedResult[]>(queryKey) ?? (previousPages && client.getQueryData<InboxFeedResult[]>([...inboxPrefix, previousPages, environment]));
    return loadInbox(workspaceId, userId, filters, pages, signal, previous);
  }, retry: false, refetchOnMount: "always", staleTime: 0, refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000 }), enabled: !followingView });
  const progress = useQuery({ queryKey: followingKey, queryFn: ({ signal }) => loadFollowupStatuses(workspaceId, following, signal, userId), enabled: following.length > 0, retry: false, refetchOnMount: "always", staleTime: 0, refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000 }) });
  const canDisplayInbox = inboxIdentity.canDisplay(inboxKey);
  const canDisplayFollowing = inboxIdentity.canDisplay(followingKey);
  const verifiedStatuses = canDisplayFollowing && progress.isFetchedAfterMount ? progress.data : undefined;
  useEffect(() => {
    const missing = new Set((verifiedStatuses ?? []).filter(value => value.state === "missing").map(value => value.id));
    if (missing.size === 0) return;
    save(following.filter(item => !missing.has(item.id)));
    if (selectedFollowup && missing.has(selectedFollowup.id)) setSelectedFollowup(null);
  }, [verifiedStatuses, following, save, selectedFollowup]);
  useEffect(() => { setPagination({ scope: paginationScope, pages: {} }); setSelected(null); setSelectedFollowup(null); setSearch(""); }, [paginationScope]);
  const handled = useCallback((item: InboxItem) => { follow(item); void result.refetch(); void progress.refetch(); }, [follow, result.refetch, progress.refetch]);
  const dismissed = useCallback(() => { void result.refetch(); }, [result.refetch]);
  const batchTriage = useMutation({
    mutationFn: (action: "mark_read" | "archive") => skybotScheduleTriageBatch(encodeURIComponent(workspaceId), { action }),
    onSuccess: (res, action) => {
      const updated = res.data?.updated ?? 0;
      if (updated > 0) sonnerNotifier.success(t(action === "mark_read" ? "skybot.schedules.markAllReadToast" : "skybot.schedules.archiveAllToast", { count: updated }));
      void queryClient.invalidateQueries({ queryKey: ["skybot-schedule-triage", workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["skybot-schedules", workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["shell-inbox-summary", workspaceId] });
      void result.refetch();
    },
    onError: err => sonnerNotifier.error({ title: formatError(err, "skybot.schedules.operationFailed") }),
  });
  const data = canDisplayInbox && result.isFetchedAfterMount ? result.data : undefined;
  const feeds = data ?? [];
  const loaded = useMemo(() => [...new Map((data ?? []).flatMap(feed => feed.items).map(item => [item.id, item])).values()], [data]);
  let nextExpiry = Infinity;
  const now = Date.now();
  const items = loaded.filter(item => {
    if (item.payload.type !== "acceptance") return true;
    const deadline = expiryTime(item.payload.value.expiresAt);
    if (deadline <= now) return false;
    nextExpiry = Math.min(nextExpiry, deadline);
    return true;
  });
  useExpiryRefresh(nextExpiry);
  useAcceptanceSettled(userId, workspaceId, items, follow, result.refetch);
  const matches = (title: string, extra: string) => `${title} ${extra}`.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase());
  const matching = items.filter(item => matches(item.title, `${item.summary} ${item.resourceId}`)).sort((a, b) => (sort === "oldest" ? 1 : -1) * (Date.parse(a.createdAt) - Date.parse(b.createdAt)) || a.id.localeCompare(b.id));
  const followed = (canDisplayFollowing ? following : []).filter(item => {
    const status = verifiedStatuses?.find(value => value.id === item.id);
    return status?.state !== "missing" && (filters.source === "all" || filters.source === item.source) &&
      (status?.state === "known" ? matches(item.title, `${item.resourceId} ${status.questionSummary ?? ""}`) : true);
  });
  const active = selected ? items.find(item => item.id === selected.id) : null;
  useEffect(() => {
    if (!data || !selected || active) return;
    setSelected(null);
    setDrafts(previous => {
      const next = { ...previous };
      delete next[selected.id];
      return next;
    });
  }, [data, selected, active]);
  const unavailableFeeds = feeds.filter(feed => feed.unavailable);
  const hardFailedFeeds = unavailableFeeds.filter(feed => !feed.unavailableReason);
  const failed = followingView ? progress.isError : result.isError || hardFailedFeeds.length > 0;
  const sandboxReason = !followingView && !failed && unavailableFeeds.length === 1 && unavailableFeeds[0].feed === "native"
    ? unavailableFeeds[0].unavailableReason
    : undefined;
  const loading = followingView ? following.length > 0 && !canDisplayFollowing && !progress.isError : !result.isError && (!canDisplayInbox || result.isPending || (!data && result.isFetching));
  const hasMore = feeds.some(feed => feed.hasMore);
  const hasLoadedItems = !followingView && items.length > 0;
  const failedSourceNames = hardFailedFeeds.map(feed => t(`coordination.feed.${feed.feed}`)).join(t("coordination.listSeparator"));
  const cloudPCHref = `/w/${encodeURIComponent(workspaceId)}/development-environments`;
  const refresh = () => { if (!followingView) void result.refetch(); if (following.length) void progress.refetch(); };
  const triageItems = items.filter(item => item.payload.type === "triage");
  const archivableTriageCount = triageItems.filter(item => item.payload.type === "triage" && item.payload.value.run.status !== "failed" && item.payload.value.run.outcome !== "failed").length;
  const triageView = !followingView && filters.kind === "triage";
  const busy = result.isFetching || progress.isFetching || batchTriage.isPending;
  const selectedStatus = verifiedStatuses?.find(value => value.id === selectedFollowup?.id);
  useEffect(() => { if (selectedStatus && selectedStatus.state !== "known") setSelectedFollowup(null); }, [selectedStatus]);
  const visibleFollowup = selectedStatus?.state === "known" ? selectedFollowup : null;
  const detailOpen = !!(active || visibleFollowup);
  const closeDetail = () => { setSelected(null); setSelectedFollowup(null); window.requestAnimationFrame(() => (selectionTrigger.current?.isConnected ? selectionTrigger.current : searchRef.current)?.focus()); };
  const updateSource = (source: string) => { const next = new URLSearchParams(params); source === "all" ? next.delete("source") : next.set("source", source); setParams(next, { replace: true }); };
  if (inboxIdentity.status !== "verified") return <PageFrame><PageHeader title={t("workOverview.inbox")} /><PageState kind={inboxIdentity.status === "unavailable" ? "error" : "loading"} title={t(inboxIdentity.status === "unavailable" ? "coordination.loadFailed" : "workOverview.loading")} action={inboxIdentity.status === "unavailable" ? <Button onClick={inboxIdentity.retry}>{t("common.retry")}</Button> : undefined} /></PageFrame>;
  return <PageFrame variant="workbench" className="@container/inbox pb-4">
    <PageHeader title={t("workOverview.inbox")} description={t("coordination.description")} actions={<Button variant="outline" disabled={busy} onClick={refresh}><RefreshCw aria-hidden="true" className={cn("size-4", busy && "animate-spin motion-reduce:animate-none")} />{t("workOverview.refresh")}</Button>} />
    <PageToolbar className="shrink-0 border-y border-border">
      <PageSearch ref={searchRef} label={t("coordination.searchLoaded")} placeholder={t("coordination.searchLoaded")} value={search} onChange={event => setSearch(event.target.value)} />
      {!triageView && <SelectControl width="auto" ariaLabel={t("coordination.source")} placeholder={t("coordination.allSources")} value={filters.source} options={[{ value: "all", label: t("coordination.allSources") }, ...availableSources.map(source => ({ value: source, label: t(`coordination.source.${source}`) }))]} onChange={updateSource} />}
      {!followingView && <SelectControl width="auto" ariaLabel={t("coordination.sort")} placeholder={t("coordination.newest")} value={sort} options={[{ value: "newest", label: t("coordination.newest") }, { value: "oldest", label: t("coordination.oldest") }]} onChange={setSort} />}
      {triageView && triageItems.length > 0 && (
        <div className="flex items-center gap-1.5">
          <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => batchTriage.mutate("mark_read")}><CheckCheck aria-hidden="true" className="size-3.5" />{t("skybot.schedules.markAllRead")}</Button>
          {archivableTriageCount > 0 && <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => batchTriage.mutate("archive")}><Archive aria-hidden="true" className="size-3.5" />{t("skybot.schedules.archiveAllAction")}</Button>}
        </div>
      )}
      <div className="ml-auto flex items-center gap-2 text-xs text-muted-foreground"><span aria-live="polite">{t("coordination.loaded", { count: followingView ? followed.length : matching.length })}</span>{!followingView && <SourceCoverage feeds={feeds} />}</div>
    </PageToolbar>
    {storageError && <p role="alert" className="py-2 text-xs text-destructive">{t("coordination.saveFailed")}</p>}
    {hasLoadedItems && failed && <div role="alert" className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border py-2 text-xs text-destructive"><TriangleAlert aria-hidden="true" className="size-3.5 shrink-0" /><span>{hardFailedFeeds.length > 0 ? t("coordination.failuresWithSources", { sources: failedSourceNames }) : t("coordination.failures")}</span><Button variant="ghost" size="sm" className="ml-auto" disabled={busy} onClick={refresh}>{t("common.retry")}</Button></div>}
    {hasLoadedItems && sandboxReason && <div role="status" className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border py-2 text-xs text-muted-foreground">{sandboxReason === "sandbox_starting" ? <LoaderCircle aria-hidden="true" className="size-3.5 shrink-0 animate-spin text-warning motion-reduce:animate-none" /> : <Laptop aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" />}<span>{t(sandboxReason === "sandbox_starting" ? "coordination.sandboxStartingNotice" : "coordination.sandboxStoppedNotice")}</span><div className="ml-auto flex items-center gap-1"><Button asChild variant="ghost" size="sm"><Link to={cloudPCHref}>{t("coordination.openCloudPC")}</Link></Button><Button variant="ghost" size="sm" disabled={busy} onClick={refresh}>{t("common.retry")}</Button></div></div>}
    <div className={cn("grid min-h-0 flex-1", detailOpen ? "grid-cols-[minmax(0,5fr)_minmax(0,6fr)]" : "grid-cols-1")} data-slot="inbox-workbench">
      <div className="flex min-h-0 min-w-0 flex-col">
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain" data-slot="inbox-list">
          {loading ? <PageState kind="loading" title={t("workOverview.loading")} /> : (followingView ? followed.length : matching.length) > 0 ?
            <InboxTable following={followingView} items={followingView ? followed : matching} statuses={followingView ? verifiedStatuses : undefined} compact={detailOpen} selectedId={active?.id ?? visibleFollowup?.id} onSelect={(item, trigger) => { selectionTrigger.current = trigger; if ("payload" in item) { setSelected(item); setSelectedFollowup(null); } else { setSelected(null); setSelectedFollowup(item); } }} /> :
            <InboxEmptyState search={search} failed={failed} followingView={followingView} hasMore={hasMore} feedCount={feeds.length} failedSourceNames={failedSourceNames} sandboxReason={sandboxReason} cloudPCHref={cloudPCHref} busy={busy} onResetSearch={() => setSearch("")} onRetry={refresh} />}
        </div>
        {!followingView && feeds.some(feed => feed.hasMore) && <div className="flex shrink-0 flex-wrap gap-2 border-t border-border py-3">{feeds.filter(feed => feed.hasMore).map(feed => <Button key={feed.feed} size="sm" variant="ghost" disabled={busy} onClick={() => setPagination({ scope: paginationScope, previous: pages, pages: { ...pages, [feed.feed]: (pages[feed.feed] ?? 1) + 1 } })}>{t("coordination.loadMore", { source: t(`coordination.feed.${feed.feed}`) })}</Button>)}</div>}
      </div>
      {detailOpen && <div className="flex min-h-0 min-w-0 flex-col border-l border-border">{active ?
        <InboxDetail key={active.id} workspaceId={workspaceId} userId={userId} item={active} following={following.some(value => value.id === active.id)} followDisabled={following.length >= 50} onFollow={() => following.some(value => value.id === active.id) ? save(following.filter(value => value.id !== active.id)) : follow(active)} onHandled={() => handled(active)} onDismissed={dismissed} onClose={closeDetail} draft={drafts[active.id] ?? {}} onDraft={draft => setDrafts(previous => ({ ...previous, [active.id]: draft }))} /> : visibleFollowup &&
        <FollowupDetail item={visibleFollowup} status={selectedStatus} onUnfollow={() => { save(following.filter(value => value.id !== visibleFollowup.id)); setSelectedFollowup(null); }} onClose={closeDetail} />}</div>}
    </div>
    <div className="flex shrink-0 items-center gap-2 border-t border-border py-2 text-2xs text-muted-foreground"><span className="size-1.5 rounded-full bg-muted-foreground" aria-hidden="true" />{t("coordination.updated", { time: formatDateTime(new Date((followingView ? progress.dataUpdatedAt : result.dataUpdatedAt) || Date.now())) })}</div>
  </PageFrame>;
}

function useInboxFollowing(userId: string, workspaceId: string, environment: string) {
  const [following, setFollowing] = useState(() => readInboxFollowing(userId, workspaceId, environment));
  const [storageError, setStorageError] = useState(false);
  useEffect(() => { setStorageError(!saveInboxFollowing(userId, workspaceId, following, environment)); }, [userId, workspaceId, following, environment]);
  const save = useCallback((next: InboxFollowup[]) => setFollowing(next), []);
  const follow = useCallback((item: InboxItem) => setFollowing(previous => previous.some(value => value.id === item.id) || previous.length >= 50 ? previous : [followupReference(item), ...previous]), []);
  return { following, storageError, save, follow };
}

/** 按确切 item 关联回执，切换详情后返回的审批不能误跟进当前选中项。 */
function useAcceptanceSettled(userId: string, workspaceId: string, items: InboxItem[], follow: (item: InboxItem) => void, refetch: () => unknown) {
  const current = useRef(items);
  const submitted = useRef<InboxItem | undefined>(undefined);
  useEffect(() => { current.current = items; }, [items]);
  useEffect(() => {
    const receive = (event: Event) => {
      const detail = (event as CustomEvent<{ workspaceId: string; userId: string; itemId?: string }>).detail;
      if (detail?.workspaceId !== workspaceId || detail.userId !== userId || !detail.itemId) return;
      const id = `acceptance:${detail.itemId}`;
      const item = current.current.find(value => value.id === id);
      if (event.type === "fusion:interaction-submitted") {
        submitted.current = item;
        return;
      }
      const original = submitted.current?.id === id ? submitted.current : undefined;
      if (original) submitted.current = undefined;
      const settled = item ?? original;
      if (settled) follow(settled);
      void refetch();
    };
    window.addEventListener("fusion:interaction-submitted", receive);
    window.addEventListener("fusion:interaction-settled", receive);
    return () => {
      window.removeEventListener("fusion:interaction-submitted", receive);
      window.removeEventListener("fusion:interaction-settled", receive);
    };
  }, [userId, workspaceId, follow, refetch]);
}

function InboxEmptyState({ search, failed, followingView, hasMore, feedCount, failedSourceNames, sandboxReason, cloudPCHref, busy, onResetSearch, onRetry }: {
  search: string;
  failed: boolean;
  followingView: boolean;
  hasMore: boolean;
  feedCount: number;
  failedSourceNames: string;
  sandboxReason?: NativeInboxSourceReason;
  cloudPCHref: string;
  busy: boolean;
  onResetSearch: () => void;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  if (search) {
    return (
      <div className="grid justify-items-center pt-12 text-center">
        <CheckCheck aria-hidden="true" className="size-7 text-muted-foreground" strokeWidth={1.5} />
        <PageState size="compact" kind="empty" title={t("coordination.noMatch")} description={t(followingView ? "coordination.followupsHint" : "coordination.emptyHint")} action={<Button variant="outline" size="sm" onClick={onResetSearch}>{t("workOverview.reset")}</Button>} />
      </div>
    );
  }
  if (failed) {
    return (
      <div className="grid justify-items-center pt-12 text-center">
        <TriangleAlert aria-hidden="true" className="size-7 text-destructive" strokeWidth={1.5} />
        <PageState size="compact" kind="error" title={t("coordination.loadFailed")} description={!followingView && failedSourceNames ? t("coordination.unavailableSourcesHint", { sources: failedSourceNames }) : t(followingView ? "coordination.followupsHint" : "coordination.emptyHint")} action={<Button variant="outline" size="sm" disabled={busy} onClick={onRetry}>{t("common.retry")}</Button>} />
      </div>
    );
  }
  if (sandboxReason === "sandbox_stopped" || sandboxReason === "sandbox_starting") {
    const starting = sandboxReason === "sandbox_starting";
    return (
      <div className="grid justify-items-center pt-12 text-center">
        {starting
          ? <LoaderCircle aria-hidden="true" className="size-7 animate-spin text-muted-foreground motion-reduce:animate-none" strokeWidth={1.5} />
          : <Laptop aria-hidden="true" className="size-7 text-muted-foreground" strokeWidth={1.5} />}
        <PageState
          size="compact"
          kind="empty"
          title={t(starting ? "coordination.sandboxStartingTitle" : "coordination.sandboxStoppedTitle")}
          description={t(starting
            ? (feedCount > 1 ? "coordination.sandboxStartingOtherEmptyHint" : "coordination.sandboxStartingHint")
            : (feedCount > 1 ? "coordination.sandboxStoppedOtherEmptyHint" : "coordination.sandboxStoppedHint"))}
          action={<div className="flex flex-wrap items-center justify-center gap-2"><Button asChild variant="outline" size="sm"><Link to={cloudPCHref}>{t("coordination.openCloudPC")}</Link></Button><Button variant="ghost" size="sm" disabled={busy} onClick={onRetry}>{t("common.retry")}</Button></div>}
        />
      </div>
    );
  }
  return (
    <div className="grid justify-items-center pt-12 text-center">
      <CheckCheck aria-hidden="true" className="size-7 text-muted-foreground" strokeWidth={1.5} />
      <PageState size="compact" kind="empty" title={t(followingView ? "coordination.noFollowups" : hasMore ? "coordination.moreEmpty" : "coordination.empty")} description={t(followingView ? "coordination.followupsHint" : hasMore ? "coordination.moreEmptyHint" : "coordination.emptyHint")} />
    </div>
  );
}

function feedCoveragePresentation(feed: InboxFeedResult) {
  if (!feed.unavailable) {
    return {
      tone: "text-muted-foreground",
      labelKey: feed.hasMore ? "coordination.morePending" as const : feed.partial ? "coordination.partial" as const : "coordination.available" as const,
    };
  }
  if (feed.unavailableReason === "sandbox_stopped") return { tone: "text-muted-foreground", labelKey: "coordination.feedSandboxStopped" as const };
  if (feed.unavailableReason === "sandbox_starting") return { tone: "text-warning", labelKey: "coordination.feedSandboxStarting" as const };
  return { tone: "text-destructive", labelKey: "coordination.unavailable" as const };
}

function followupUnavailableKey(reason?: NativeInboxSourceReason) {
  if (reason === "sandbox_stopped") return "coordination.progressSandboxStopped" as const;
  if (reason === "sandbox_starting") return "coordination.progressSandboxStarting" as const;
  return "coordination.progressUnavailable" as const;
}

function SourceCoverage({ feeds }: { feeds: InboxFeedResult[] }) {
  const { t } = useI18n();
  return <Popover><PopoverTrigger asChild><Button variant="ghost" size="icon" className="size-7" aria-label={t("coordination.coverageTitle")}><Inbox aria-hidden="true" className="size-3.5" /></Button></PopoverTrigger><PopoverContent align="end" className="w-80"><h2 className="mb-2 text-sm font-medium">{t("coordination.coverageTitle")}</h2><p className="mb-3 text-xs leading-5 text-muted-foreground">{t("coordination.coverageHint")}</p><ul className="grid gap-2 text-xs">{feeds.map(feed => {
    const coverage = feedCoveragePresentation(feed);
    return <li key={feed.feed} className="flex justify-between gap-3"><span>{t(`coordination.feed.${feed.feed}`)}</span><span className={coverage.tone}>{t(coverage.labelKey)}</span></li>;
  })}</ul></PopoverContent></Popover>;
}

function InboxTable({ following, items, statuses, compact, selectedId, onSelect }: { following: boolean; items: Array<InboxItem | InboxFollowup>; statuses?: FollowupStatus[]; compact: boolean; selectedId?: string; onSelect: (item: InboxItem | InboxFollowup, trigger: HTMLButtonElement) => void }) {
  const { t, formatDateTime } = useI18n();
  return <Table stickyColumns="none" className="table-fixed text-xs" aria-label={t(following ? "coordination.following" : "coordination.all")}><TableHeader><TableRow><TableHead>{t("coordination.item")}</TableHead><TableHead className={compact ? "w-24" : "w-28"}>{t(following ? "coordination.progress" : "coordination.type")}</TableHead>{!compact && <TableHead className="w-44">{t(following ? "coordination.openSource" : "coordination.time")}</TableHead>}</TableRow></TableHeader><TableBody>{items.map(item => {
    const sourceItem = "payload" in item ? item : undefined;
    const Icon = sourceItem ? kindIcons[item.kind] : Bookmark;
    const status = statuses?.find(value => value.id === item.id);
    const known = !!sourceItem || status?.state === "known";
    const summary = sourceItem?.summary || (known ? status?.questionSummary : undefined);
    return <TableRow key={item.id} data-state={selectedId === item.id ? "selected" : undefined}><TableCell className="p-0 whitespace-normal"><Button variant="ghost" className="h-auto min-h-16 w-full justify-start gap-3 rounded-none px-3 py-3 text-left font-normal" aria-pressed={selectedId === item.id} disabled={!known} onClick={event => onSelect(item, event.currentTarget)}><Icon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" /><span className="grid min-w-0 gap-1"><span className="truncate text-xs font-medium">{known ? item.title : t(followupUnavailableKey(status?.unavailableReason))}</span><span className="truncate text-2xs text-muted-foreground">{t(`coordination.source.${item.source}`)}{summary ? ` · ${summary}` : ""}</span></span></Button></TableCell><TableCell className="whitespace-normal pr-3 text-2xs text-muted-foreground">{sourceItem ? t(`coordination.${item.kind}`) : <InboxStatus status={status?.state === "known" ? status.decision === "pending" ? "pending" : status.status ?? "unknown" : "unknown"} />}</TableCell>{!compact && <TableCell className="text-2xs text-muted-foreground">{sourceItem ? <time dateTime={sourceItem.createdAt}>{formatDateTime(sourceItem.createdAt)}</time> : known ? <Button asChild size="sm" variant="ghost"><Link to={item.href}>{t("coordination.openSource")}<ArrowUpRight aria-hidden="true" className="size-3.5" /></Link></Button> : null}</TableCell>}</TableRow>;
  })}</TableBody></Table>;
}

function FollowupDetail({ item, status, onUnfollow, onClose }: { item: InboxFollowup; status?: FollowupStatus; onUnfollow: () => void; onClose: () => void }) {
  const { t } = useI18n();
  return <section className="grid min-w-0 content-start gap-5 overflow-y-auto p-5" aria-label={t("coordination.preview")}><div className="flex justify-between gap-2 text-xs text-muted-foreground"><span>{t(`coordination.source.${item.source}`)}</span><Button size="sm" variant="ghost" onClick={onClose}>{t("common.close")}</Button></div><h2 className="break-words text-base font-semibold">{item.title}</h2><div className="grid gap-2 border-y border-border py-4"><h3 className="text-xs font-medium">{t(item.nativeId ? "coordination.latestTurn" : "coordination.progress")}</h3>{(item.nativeId || item.questionId) && status?.state === "known" && <p className="text-xs">{t("coordination.itemDecision")} · <InboxStatus status={status.decision ?? "unknown"} /></p>}{status?.state === "known" ? <InboxStatus status={status.status ?? "unknown"} /> : <p className="text-xs text-muted-foreground">{t(followupUnavailableKey(status?.unavailableReason))}</p>}<p className="text-xs leading-5 text-muted-foreground">{t("coordination.progressHint")}</p></div><div className="flex flex-wrap gap-2"><Button asChild size="sm"><Link to={item.href}>{t("coordination.openSource")}<ArrowUpRight aria-hidden="true" className="size-3.5" /></Link></Button><Button size="sm" variant="ghost" onClick={onUnfollow}>{t("coordination.unfollow")}</Button></div></section>;
}

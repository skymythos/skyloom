import { useEffect, useMemo, useRef, useState } from "react";
import { useIsFetching, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import { ChevronLeft, ChevronRight, History, RefreshCw } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../../components/ui/disclosure";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { ResourceActionLink } from "../../components/resource-actions";
import { RecallGraph } from "../../components/employee/recall-graph";
import { useI18n } from "../../components/use-i18n";
import { listEmployeeRecalls, type EmployeeRecallEvent } from "../../lib/employee-recalls";
import { cn } from "../../lib/utils";
import type { ColleagueScope } from "../../store/colleague-store";
import { QueryError } from "./query-error";
import { isAgentServerUnavailable } from "./personal-sandbox-banner";
import { PersonalRecallPanel } from "./personal-recall-panel";
import { RecallInspector } from "./recall-inspector";
import { recallGraphEvent, recallQueryMeta, recallSelectionKey } from "./recall-presentation";

type RecallPanelProps = { scope: ColleagueScope; employeeId: string; showPersonalHistory?: boolean; sandboxOffline?: boolean; onSandboxUnavailable?: () => void };

/** 缓存与组件状态同时按用户、工作区和员工隔离。 */
export function EmployeeRecallPanel(props: RecallPanelProps) {
  return <ScopedRecallPanel key={JSON.stringify([props.scope.ownerId, props.scope.workspaceId, props.employeeId])} {...props} />;
}

function useRecallPage({ scope, employeeId }: RecallPanelProps, enabled: boolean) {
  const [params, setParams] = useSearchParams();
  const cursor = params.get("recallCursor") || undefined;
  const [previous, setPrevious] = useState<Array<string | undefined>>([]);
  const queryClient = useQueryClient();
  const prefix = useMemo(() => ["employee-recalls", scope.ownerId, scope.workspaceId, employeeId], [scope.ownerId, scope.workspaceId, employeeId]);
  const query = useQuery({ queryKey: [...prefix, cursor ?? ""], queryFn: ({ signal }) => listEmployeeRecalls({ workspaceId: scope.workspaceId, employeeId, cursor, size: 10 }, signal), enabled, retry: false, gcTime: 0 });
  useEffect(() => () => {
    void queryClient.cancelQueries({ queryKey: prefix });
    queryClient.removeQueries({ queryKey: prefix });
  }, [queryClient, prefix]);
  const events = enabled && query.isSuccess ? query.data.items : [];
  const recallIdParam = params.get("recallId");
  const lastRecallIdParam = useRef<string | null>(recallIdParam);
  const [closedByUser, setClosedByUser] = useState(false);
  useEffect(() => {
    const previousParam = lastRecallIdParam.current;
    lastRecallIdParam.current = recallIdParam;
    // 外部路由带入新的非空 recallId（如前进/后退或深链）时恢复展开态。
    if (recallIdParam && recallIdParam !== previousParam) {
      setClosedByUser(false);
    }
  }, [recallIdParam]);
  const matched = recallIdParam ? events.find(item => item.id === recallIdParam) : undefined;
  const selected = closedByUser ? undefined : (matched ?? events[0]);
  useEffect(() => {
    if (!enabled || closedByUser || !selected || recallIdParam === selected.id) return;
    setParams(current => { const next = new URLSearchParams(current); next.set("recallId", selected.id); return next; }, { replace: true });
  }, [enabled, closedByUser, selected, recallIdParam, setParams]);
  function toggle(id: string) {
    if (selected?.id === id) {
      setClosedByUser(true);
      setParams(current => {
        if (!current.has("recallId")) return current;
        const next = new URLSearchParams(current);
        next.delete("recallId");
        return next;
      }, { replace: true });
      return;
    }
    setClosedByUser(false);
    setParams(current => { const next = new URLSearchParams(current); next.set("recallId", id); return next; }, { replace: true });
  }
  function navigate(direction: "previous" | "next") {
    const target = direction === "next" ? query.data?.nextCursor : previous.at(-1);
    if (direction === "next") setPrevious([...previous, cursor]);
    else setPrevious(previous.slice(0, -1));
    setClosedByUser(false);
    setParams(current => {
      const next = new URLSearchParams(current);
      next.delete("recallId");
      if (target) next.set("recallCursor", target); else next.delete("recallCursor");
      return next;
    });
  }
  return { query, events, selected, toggle, navigate, cursor, page: cursor && !previous.length ? "—" : previous.length + 1 };
}

function ScopedRecallPanel(props: RecallPanelProps) {
  const { t, formatDateTime } = useI18n();
  const [params, setParams] = useSearchParams();
  const queryClient = useQueryClient();
  const recallView = props.showPersonalHistory !== false && params.get("recallView") === "personal" ? "personal" : "workspace";
  const { query, events, selected, toggle, navigate, cursor, page } = useRecallPage(props, recallView === "workspace" && !props.sandboxOffline);
  const errorUnavailable = query.isError && isAgentServerUnavailable(query.error);
  const onUnavailableRef = useRef(props.onSandboxUnavailable);
  onUnavailableRef.current = props.onSandboxUnavailable;
  useEffect(() => {
    if (errorUnavailable) onUnavailableRef.current?.();
  }, [errorUnavailable]);
  const recallSandboxOffline = Boolean(props.sandboxOffline) || errorUnavailable;
  const personalQueryPrefix = useMemo(() => ["root-personal-memory", props.scope.ownerId, props.scope.workspaceId, "recalls"] as const, [props.scope.ownerId, props.scope.workspaceId]);
  const personalFetching = useIsFetching({ queryKey: personalQueryPrefix }) > 0;
  function selectRecallView(nextView: string) {
    if (nextView === recallView) return;
    setParams(current => {
      const next = new URLSearchParams(current);
      if (nextView === "personal") next.set("recallView", "personal");
      else next.delete("recallView");
      return next;
    });
  }
  function refreshCurrentView() {
    if (recallView === "personal") {
      void queryClient.invalidateQueries({ queryKey: personalQueryPrefix });
      return;
    }
    void query.refetch();
  }
  const workspaceContent = recallSandboxOffline ? (
    <p role="status" className="text-sm text-muted-foreground">{t("employee.overview.recallsSandboxOffline")}</p>
  ) : <>
    {query.isPending && <p role="status" className="text-sm text-muted-foreground">{t("employeeRecall.loading")}</p>}
    {query.isError && <QueryError error={query.error} retry={() => void query.refetch()} />}
    {query.isSuccess && !query.data.items.length && <div className="flex min-h-52 flex-col items-center justify-center gap-3 rounded-2xl border border-dashed border-border bg-muted/15 p-6 text-center">
      <History aria-hidden="true" className="size-7 text-muted-foreground" /><h3 className="text-sm font-semibold">{t("employeeRecall.empty")}</h3><p className="text-sm text-muted-foreground">{t(query.data.hasMore ? "employeeRecall.filteredPage" : "employeeRecall.emptyDescription")}</p>
    </div>}
    {events.length > 0 && (
      <div role="group" aria-label={t("employeeRecall.listLabel")} className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-surface-card">
        {events.map(item => {
          const isExpanded = selected?.id === item.id;
          const queryMeta = recallQueryMeta(item.query, t);
          const displayPrompt = queryMeta.promptText !== undefined ? queryMeta.promptText : queryMeta.text;
          const hasDegradedStatus = item.memoryStatus !== "recorded" || item.experienceStatus !== "recorded";
          const memory = item.selected.filter(entry => entry.kind === "memory").length;
          const experience = item.selected.length - memory;
          return (
            <DisclosureRoot key={item.id} open={isExpanded} onOpenChange={() => toggle(item.id)}>
              <DisclosureTrigger
                data-multiline="true"
                className={cn(
                  "group flex w-full cursor-pointer items-start gap-3 px-4 py-3.5 text-left outline-none transition-colors focus-visible:ring-3 focus-visible:ring-focus-soft",
                  isExpanded ? "bg-surface-selected/50" : "hover:bg-surface-hover",
                )}
              >
                <ChevronRight
                  aria-hidden="true"
                  className="mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform duration-150 motion-reduce:transition-none group-data-[state=open]:rotate-90 group-data-[state=open]:text-console-action"
                />
                <span className="min-w-0 flex-1">
                  <span className="line-clamp-2 break-words text-sm font-medium leading-5 text-foreground [overflow-wrap:anywhere]">
                    {queryMeta.capabilities?.map(cap => (
                      <Badge key={`${cap.kind}:${cap.label}`} tone="info" className="mr-1.5 align-baseline">
                        {t(cap.kind === "mcp" ? "employeeRecall.capabilityMcp" : "employeeRecall.capabilitySkill", { label: cap.label })}
                      </Badge>
                    ))}
                    {displayPrompt}
                  </span>
                </span>
                <span className="flex shrink-0 flex-wrap items-center justify-end gap-2">
                  {queryMeta.hasPageContext && (
                    <Badge tone="info">
                      {queryMeta.pageTitle ? t("employeeRecall.pageContextBadge", { page: queryMeta.pageTitle }) : t("employeeRecall.pageContextAttached")}
                    </Badge>
                  )}
                  {hasDegradedStatus && <Badge tone="warning">{t("employeeRecall.degraded")}</Badge>}
                  {item.selected.length > 0 && <Badge tone="muted">{t("recallGraph.counts", { memory, experience })}</Badge>}
                  {item.selected.length === 0 && !hasDegradedStatus && <Badge tone="muted">{t("employeeRecall.emptySummary")}</Badge>}
                  <time dateTime={item.createdAt} className="text-xs tabular-nums text-muted-foreground">{formatDateTime(item.createdAt)}</time>
                </span>
              </DisclosureTrigger>
              <DisclosureContent className="border-t border-border bg-background p-4">
                {isExpanded && <RecallEvent key={item.id} event={item} />}
              </DisclosureContent>
            </DisclosureRoot>
          );
        })}
      </div>
    )}
    <div className="flex flex-wrap items-center justify-between gap-2">
      <span className="text-xs text-muted-foreground">{query.isSuccess && t("employeeRecall.page", { page, count: query.data.items.length })}</span>
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="outline" size="sm" disabled={!cursor || query.isFetching} onClick={() => navigate("previous")}><ChevronLeft aria-hidden="true" className="size-3.5" />{t("employeeRecall.previous")}</Button>
        <Button type="button" variant="outline" size="sm" disabled={!query.data?.hasMore || query.isFetching} onClick={() => navigate("next")}>{t("employeeRecall.next")}<ChevronRight aria-hidden="true" className="size-3.5" /></Button>
      </div>
    </div>
  </>;
  const refreshing = recallView === "personal" ? personalFetching : query.isFetching;
  return <section aria-label={t("employeeRecall.region")} className="min-w-0 space-y-4 pt-3">
    <header className="flex flex-wrap items-start justify-between gap-3">
      <div className="min-w-0"><h2 className="text-sm font-semibold">{t("employeeRecall.title")}</h2><p className="mt-1 text-xs leading-5 text-muted-foreground">{t("employeeRecall.description")}</p></div>
      <Button type="button" variant="ghost" size="sm" disabled={refreshing} onClick={refreshCurrentView}><RefreshCw aria-hidden="true" className="size-3.5" />{t("employeeRecall.refresh")}</Button>
    </header>
    {props.showPersonalHistory !== false ? <Tabs value={recallView} activationMode="manual" onValueChange={selectRecallView} className="space-y-4">
      <TabsList className="max-w-full overflow-x-auto whitespace-nowrap" aria-label={t("employeeRecall.tabs.ariaLabel")}>
        <TabsTrigger value="workspace">{t("employeeRecall.tabs.workspace")}</TabsTrigger>
        <TabsTrigger value="personal">{t("employeeRecall.tabs.personal")}</TabsTrigger>
      </TabsList>
      <TabsContent value="workspace" className="space-y-4">{workspaceContent}</TabsContent>
      <TabsContent value="personal" className="space-y-3">
        {recallView === "personal" && <>
          <p role="note" className="text-xs leading-5 text-muted-foreground">{t("employeeRecall.legacyNotice")}</p>
          <PersonalRecallPanel scope={props.scope} />
        </>}
      </TabsContent>
    </Tabs> : workspaceContent}
  </section>;
}

function RecallEvent({ event }: { event: EmployeeRecallEvent }) {
  const { t } = useI18n();
  const queryMeta = recallQueryMeta(event.query, t);
  const displayPrompt = queryMeta.promptText !== undefined ? queryMeta.promptText : queryMeta.text;
  const isLongPrompt = displayPrompt.length > 120 || displayPrompt.includes("\n");
  const [promptExpanded, setPromptExpanded] = useState(false);
  const [selectionKey, setSelectionKey] = useState<string | null>(null);
  const selection = selectionKey === "all" ? "all" : event.selected.find((item, index) => recallSelectionKey(item, index) === selectionKey);
  function inspect(key: string) {
    const entry = event.selected.find((item, index) => recallSelectionKey(item, index) === key);
    if (entry) setSelectionKey(key);
  }
  return (
    <div className="space-y-3">
      {isLongPrompt && (
        <div className="space-y-1.5 rounded-lg border border-border bg-surface-subtle px-3.5 py-2.5 text-xs">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="font-semibold text-muted-foreground">{t("memory.recallClean.snapshotDialogQuestion")}</span>
            <Button
              type="button"
              variant="link"
              size="inline"
              className="text-xs"
              onClick={() => setPromptExpanded(current => !current)}
            >
              {t(promptExpanded ? "employeeRecall.collapseFullQuestion" : "employeeRecall.expandFullQuestion")}
            </Button>
          </div>
          <p className={cn("whitespace-pre-wrap break-words leading-5 text-foreground [overflow-wrap:anywhere]", !promptExpanded && "line-clamp-3")}>
            {queryMeta.capabilities?.map(cap => (
              <Badge key={`${cap.kind}:${cap.label}`} tone="info" className="mr-1.5 align-baseline">
                {t(cap.kind === "mcp" ? "employeeRecall.capabilityMcp" : "employeeRecall.capabilitySkill", { label: cap.label })}
              </Badge>
            ))}
            {displayPrompt}
          </p>
        </div>
      )}
      <RecallStatusNotes event={event} />
      <RecallGraph
        event={recallGraphEvent(event, t)}
        stage={2}
        replaying={false}
        onInspect={inspect}
      />
      <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
        <p className="min-w-0 flex-1 text-xs leading-5 text-muted-foreground">
          {t("memory.integration.referenceNotice")}
        </p>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => setSelectionKey("all")}
          >
            {t("employeeRecall.details")}
          </Button>
          <ResourceActionLink to={`/w/${encodeURIComponent(event.workspaceId)}/chat?conversation=${encodeURIComponent(event.conversationId)}`}>
            {t("employeeRecall.querySource")}
          </ResourceActionLink>
        </div>
      </div>
      {selection && (
        <RecallInspector
          event={event}
          selected={selection}
          onClose={() => setSelectionKey(null)}
        />
      )}
    </div>
  );
}

function RecallStatusNotes({ event }: { event: EmployeeRecallEvent }) {
  const { t } = useI18n();
  const notes: string[] = [];
  if (event.memoryStatus === "paused") notes.push(t("employeeRecall.memoryPaused"));
  if (event.memoryStatus === "not_recorded") notes.push(t("employeeRecall.memoryMissing"));
  if (event.experienceStatus === "not_recorded") notes.push(t("employeeRecall.experienceMissing"));
  if (event.experienceStatus === "unavailable") notes.push(t("employeeRecall.experienceUnavailable"));
  return <>{notes.map((note, index) => <p role="note" key={index} className="rounded-xl bg-warning-soft px-3 py-2 text-xs leading-5 text-warning">{note}</p>)}</>;
}

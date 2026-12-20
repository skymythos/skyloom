import { useEffect, useMemo, useState } from "react";
import { AlertTriangle, ArrowUpRight, CheckCircle, ChevronDown, ChevronUp, CirclePause, ClipboardCheck, GitBranch, MessageCircleQuestion, ShieldAlert } from "lucide-react";
import { listChatProjectDispatches, type ThreadDispatchOperation } from "../api/chat-projects";
import type { WorkbenchSnapshot } from "../api/project-workbench";
import { executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import type { MessageKey } from "../lib/i18n";
import { buildProjectA2uiItems, findUnlockedDownstream, reconcileA2uiRound, type A2uiBatchEntry, type A2uiBatchRound, type A2uiItemKind } from "../lib/project-main-a2ui";
import { useProjectWorkbench } from "../lib/use-project-workbench";
import { adaptivePollInterval } from "../lib/query-feedback";
import { cn } from "../lib/utils";
import { AgentAvatar } from "./agent-avatar";
import { ChatReply } from "./chat-message-presentation";
import { useConsoleStateQuery as useQuery, useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { ProjectMainA2uiPanel } from "./project-main-a2ui-panel";
import type { ThreadDetailView } from "./project-thread-detail";
import { useI18n } from "./use-i18n";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";

type Props = {
  workspaceId: string;
  projectId: string;
  mainConversationId: string;
  environment: ExecutionEnvironment;
  workbench?: ReturnType<typeof useProjectWorkbench>;
  lastUserMessageId?: string;
  onOpenThread: (threadId: string) => void;
  onOpenOverview: (threadId?: string, view?: ThreadDetailView) => void;
  onPlanFollowUp: (thread: { id: string; title: string }) => void;
};

const rowMeta: Record<A2uiItemKind, { icon: typeof AlertTriangle; tone: string; border: string; tagKey: MessageKey; tagClass: string }> = {
  failed: { icon: AlertTriangle, tone: "text-destructive", border: "border-l-destructive", tagKey: "chat.sidebar.tag.failed", tagClass: "bg-destructive-soft text-destructive" },
  approval: { icon: ShieldAlert, tone: "text-approval", border: "border-l-approval", tagKey: "chat.sidebar.tag.awaiting_approval", tagClass: "bg-approval-soft text-approval" },
  question: { icon: MessageCircleQuestion, tone: "text-warning", border: "border-l-warning", tagKey: "chat.sidebar.tag.waiting_input", tagClass: "bg-warning-soft text-warning" },
  review: { icon: ClipboardCheck, tone: "text-review", border: "border-l-review", tagKey: "chat.sidebar.tag.review", tagClass: "bg-review-soft text-review" },
};

const settledOutcomeKeys: Record<NonNullable<A2uiBatchEntry["outcome"]>, MessageKey> = {
  retried: "chat.projectA2ui.outcomeRetried",
  approved: "chat.projectA2ui.outcomeApproved",
  rejected: "chat.projectA2ui.outcomeRejected",
  decided: "chat.projectA2ui.outcomeDecided",
  accepted: "chat.projectA2ui.outcomeAccepted",
  rework: "chat.projectA2ui.outcomeRework",
};

const EMPTY_DISPATCHES: ThreadDispatchOperation[] = [];

function A2uiQueueRows({ items, activeKey, onSelect, onOverview }: {
  items: A2uiBatchEntry[];
  activeKey?: string;
  onSelect: (key: string) => void;
  onOverview: () => void;
}) {
  const { t } = useI18n();
  const visible = useMemo(() => {
    if (items.length <= 5) return items;
    const picked = new Set<string>(activeKey ? [activeKey] : []);
    for (const item of items) if (picked.size < 5 && item.pending) picked.add(item.key);
    for (const item of items) if (picked.size < 5) picked.add(item.key);
    return items.filter((item) => picked.has(item.key));
  }, [items, activeKey]);

  return (
    <div className="flex flex-col bg-surface" role="group" aria-label={t("chat.projectA2ui.queueLabel")}>
      {visible.map((item) => {
        const active = item.key === activeKey;
        const meta = rowMeta[item.kind];
        const Icon = item.pending ? meta.icon : item.outcome === "rework" ? AlertTriangle : item.outcome === "rejected" ? CirclePause : CheckCircle;
        const iconTone = item.pending ? meta.tone : item.outcome === "rework" ? "text-warning" : item.outcome === "rejected" ? "text-muted-foreground" : "text-success";
        const tagClass = item.pending ? meta.tagClass : item.outcome === "rework" ? "bg-warning-soft text-warning" : item.outcome === "rejected" ? "bg-muted text-muted-foreground" : "bg-success-soft text-success";
        const tagKey = item.pending ? meta.tagKey : item.outcome === "rework" ? "chat.projectA2ui.settledReworkTag" : item.outcome === "rejected" ? "chat.projectA2ui.settledRejectedTag" : "chat.projectA2ui.settledDoneTag";
        return (
          <Button
            key={item.key}
            type="button"
            variant="ghost"
            data-a2ui-queue-row={item.key}
            aria-pressed={active}
            onClick={() => onSelect(item.key)}
            className={cn(
              "flex h-8 w-full items-center justify-between gap-2.5 rounded-none border-b border-border-soft border-l-2 border-l-transparent px-3 text-left text-xs font-normal text-console-secondary transition-colors hover:bg-surface-hover",
              !item.pending && "opacity-75",
              active && cn("bg-surface-selected font-semibold text-foreground opacity-100 hover:bg-surface-selected", meta.border),
            )}
          >
            <span className="flex min-w-0 flex-1 items-center gap-2">
              <Icon className={cn("size-3.5 shrink-0", iconTone)} aria-hidden="true" />
              <span className="min-w-0 truncate">{item.title}</span>
            </span>
            <span className="flex shrink-0 items-center gap-1.5">
              {active && item.pending && <span className="text-3xs font-semibold text-console-action">{t("chat.projectA2ui.activeMarker")}</span>}
              <span className={cn("rounded px-1.5 py-0.5 text-3xs font-semibold leading-none", tagClass)}>{t(tagKey)}</span>
            </span>
          </Button>
        );
      })}
      {items.length > visible.length && (
        <Button type="button" variant="ghost" onClick={onOverview} className="flex h-7 w-full items-center justify-between rounded-none border-b border-border-soft bg-surface-subtle px-3 text-left text-2xs font-medium text-console-action hover:bg-surface-hover hover:text-console-action">
          <span>{t("chat.projectA2ui.moreInOverview", { count: items.length - visible.length })}</span>
          <ArrowUpRight className="size-3 shrink-0" aria-hidden="true" />
        </Button>
      )}
    </div>
  );
}

const summaryOrder: Array<[NonNullable<A2uiBatchEntry["outcome"]>, MessageKey]> = [
  ["retried", "chat.projectA2ui.summaryFailed"],
  ["approved", "chat.projectA2ui.summaryApproved"],
  ["rejected", "chat.projectA2ui.summaryRejected"],
  ["decided", "chat.projectA2ui.summaryDecided"],
  ["accepted", "chat.projectA2ui.summaryAccepted"],
  ["rework", "chat.projectA2ui.summaryRework"],
];

function summarizeSettledRound(round: A2uiBatchRound, t: ReturnType<typeof useI18n>["t"]) {
  const counts: Record<NonNullable<A2uiBatchEntry["outcome"]>, number> = { retried: 0, approved: 0, rejected: 0, decided: 0, accepted: 0, rework: 0 };
  const unlockedMap = new Map<string, string>();
  let lastAccepted: { id: string; title: string } | undefined;
  let lastNote = "";
  for (const item of round.items) {
    if (item.outcome) counts[item.outcome] += 1;
    if (item.note) lastNote = item.note;
    if (item.outcome === "accepted") lastAccepted = { id: item.threadId, title: item.title };
    for (const u of item.unlocked ?? []) unlockedMap.set(u.id, u.title);
  }
  const summaryParts = summaryOrder.filter(([kind]) => counts[kind] > 0).map(([kind, key]) => t(key, { count: counts[kind] }));
  const unlocked = [...unlockedMap.entries()].map(([id, title]) => ({ id, title }));
  return { summaryParts, unlocked, lastAccepted, lastNote };
}

function A2uiSettledCard({ round, onToggleHistory, onOpenThread, onOverview, onPlanFollowUp }: {
  round: A2uiBatchRound;
  onToggleHistory: () => void;
  onOpenThread: (threadId: string) => void;
  onOverview: () => void;
  onPlanFollowUp: (thread: { id: string; title: string }) => void;
}) {
  const { t } = useI18n();
  const { summaryParts, unlocked, lastAccepted, lastNote } = summarizeSettledRound(round, t);

  return (
    <div className="flex w-full max-w-2xl flex-col gap-2 rounded-xl border border-border-soft bg-surface-subtle p-3 text-xs" data-slot="project-main-a2ui-settled">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="inline-flex items-center gap-1.5 font-semibold text-success"><CheckCircle className="size-3.5 shrink-0" aria-hidden="true" /><span>{t("chat.projectA2ui.allSettledHeader", { count: round.items.length })}</span></span>
        <div className="flex items-center gap-1.5">
          <Button type="button" size="xs" variant="ghost" aria-expanded={round.historyOpen} onClick={onToggleHistory}>
            <span>{t(round.historyOpen ? "chat.projectA2ui.collapseHistory" : "chat.projectA2ui.expandHistory", { count: round.items.length })}</span>
            {round.historyOpen ? <ChevronUp className="size-3" aria-hidden="true" /> : <ChevronDown className="size-3" aria-hidden="true" />}
          </Button>
          <Button type="button" size="xs" variant="ghost" className="text-console-action" onClick={onOverview}>{t("chat.projectA2ui.openOverview")}<ArrowUpRight className="size-3" aria-hidden="true" /></Button>
        </div>
      </div>
      <p className="text-console-secondary">{summaryParts.join(" · ")}{lastNote ? ` (${t("chat.projectA2ui.summaryNote", { note: lastNote })})` : ""}</p>
      {unlocked.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5 text-2xs text-info">
          <span>{t("chat.projectA2ui.unlockedDownstream")}</span>
          {unlocked.map((u) => <Button key={u.id} type="button" size="xs" variant="outline" className="h-6 text-2xs" onClick={() => onOpenThread(u.id)}><GitBranch className="size-3" aria-hidden="true" /><span>{u.title}</span><ArrowUpRight className="size-3" aria-hidden="true" /></Button>)}
        </div>
      )}
      {round.historyOpen && (
        <ul className="space-y-1.5 border-t border-dashed border-border pt-2">
          {round.items.map((item) => (
            <li key={item.key} className="flex items-start justify-between gap-2 rounded-lg border border-border-soft bg-surface p-2 text-2xs">
              <div className="min-w-0 flex-1">
                <p className="truncate font-semibold text-foreground">{item.title}</p>
                <p className="text-console-secondary">{t(settledOutcomeKeys[item.outcome ?? "retried"])}{item.note ? ` — ${t("chat.projectA2ui.summaryNote", { note: item.note })}` : ""}</p>
              </div>
              <Button type="button" size="xs" variant="ghost" className="shrink-0" onClick={() => onOpenThread(item.threadId)}>{t("chat.projectA2ui.openThread")}<ArrowUpRight className="size-3" aria-hidden="true" /></Button>
            </li>
          ))}
        </ul>
      )}
      {lastAccepted && (
        <div className="flex flex-wrap items-center gap-2 pt-0.5">
          <Button type="button" size="xs" variant="outline" onClick={() => onOpenThread(lastAccepted.id)}>{t("chat.projectA2ui.viewDelivery")}</Button>
          <Button type="button" size="xs" onClick={() => onPlanFollowUp(lastAccepted)}>{t("chat.projectA2ui.planFollowUp")}<ArrowUpRight className="size-3" aria-hidden="true" /></Button>
        </div>
      )}
    </div>
  );
}

export function ProjectMainA2uiCard(props: Props) {
  const { workspaceId, projectId, mainConversationId, environment } = props;
  const local = useProjectWorkbench({ workspaceId, projectId, parentConversationId: mainConversationId, environment, enabled: !props.workbench });
  const workbench = props.workbench ?? local;
  if (!workbench.snapshot || workbench.unauthorized) return null;
  return <ProjectMainRound key={workbench.snapshot.scope.key} {...props} snapshot={workbench.snapshot} refresh={workbench.refresh} />;
}

function ProjectMainRound({ workspaceId, projectId, mainConversationId, environment, snapshot, refresh, lastUserMessageId, onOpenThread, onOpenOverview, onPlanFollowUp }: Props & { snapshot: WorkbenchSnapshot; refresh: () => void }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const envKey = executionEnvironmentKey(environment);
  const dispatchQueryKey = ["chat-project-dispatches", workspaceId, envKey, projectId, mainConversationId];
  const dispatches = useQuery({ queryKey: dispatchQueryKey, queryFn: () => listChatProjectDispatches(workspaceId, projectId, mainConversationId, environment), retry: false, refetchOnMount: "always", refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000 }) });
  const { threads, workItems } = snapshot;
  const dispatchList = dispatches.isFetchedAfterMount && dispatches.isSuccess ? dispatches.data : EMPTY_DISPATCHES;
  const liveItems = useMemo(() => buildProjectA2uiItems(threads, dispatchList), [threads, dispatchList]);
  const [round, setRound] = useState<A2uiBatchRound | undefined>();

  useEffect(() => {
    if (!dispatches.isFetchedAfterMount) return;
    setRound((current) => reconcileA2uiRound(dispatches.isError ? undefined : current, liveItems, lastUserMessageId, threads, dispatchList, workItems));
  }, [liveItems, lastUserMessageId, threads, dispatchList, workItems, dispatches.isError, dispatches.isFetchedAfterMount]);

  if (!round || !round.items.length) return null;
  const pendingItems = round.items.filter((item) => item.pending);
  const settledCount = round.items.length - pendingItems.length;
  const activeIndex = Math.max(0, round.items.findIndex((item) => item.key === round.activeKey));
  const activeEntry = round.items[activeIndex] ?? round.items[0];
  const activeThread = threads.find((item) => item.id === activeEntry.threadId);
  const activeDispatch = activeEntry.operationId ? dispatchList.find((op) => op.id === activeEntry.operationId) : undefined;
  const refreshAll = () => { refresh(); void client.invalidateQueries({ queryKey: dispatchQueryKey }); };

  return (
    <ChatReply layout="slack" className="mb-5" heading={<><span>{t("product.skybot")}</span><Badge tone="default">{t("chat.projectA2ui.badge")}</Badge></>} avatar={<AgentAvatar state="idle" size={28} label={t("product.skybot")} />}>
      {!pendingItems.length ? (
        <A2uiSettledCard round={round} onToggleHistory={() => setRound((c) => c ? { ...c, historyOpen: !c.historyOpen } : c)} onOpenThread={onOpenThread} onOverview={() => onOpenOverview()} onPlanFollowUp={onPlanFollowUp} />
      ) : (
        <section className="flex w-full max-w-2xl flex-col overflow-hidden rounded-xl border border-border bg-surface-raised shadow-xs" data-slot="project-main-a2ui-card" aria-label={t("chat.projectA2ui.queueLabel")}>
          <header className="flex flex-wrap items-center justify-between gap-2 border-b border-border-soft bg-surface px-3 py-2">
            <div className="flex items-center gap-2">
              <span className="text-xs font-semibold text-foreground">{t("chat.projectA2ui.pendingHeader", { count: pendingItems.length })}</span>
              {settledCount > 0 && <Badge tone="success" className="min-h-4 px-1.5 text-3xs">{t("chat.projectA2ui.donePill", { count: settledCount })}</Badge>}
            </div>
            <div className="flex flex-wrap items-center gap-2 text-2xs text-console-secondary">
              {(["failed", "approval", "question", "review"] as const).map((kind) => {
                const count = pendingItems.filter((item) => item.kind === kind).length;
                if (!count) return null;
                const dotClass = kind === "failed" ? "bg-destructive" : kind === "approval" ? "bg-approval" : kind === "question" ? "bg-warning" : "bg-review";
                const key: MessageKey = kind === "failed" ? "chat.projectA2ui.countFailed" : kind === "approval" ? "chat.projectA2ui.countApproval" : kind === "question" ? "chat.projectA2ui.countQuestion" : "chat.projectA2ui.countReview";
                return <span key={kind} className="inline-flex items-center gap-1"><i className={cn("size-1.5 rounded-full", dotClass)} aria-hidden="true" />{t(key, { count })}</span>;
              })}
              <Button type="button" size="xs" variant="ghost" className="h-6 px-1.5 text-2xs text-console-action" onClick={() => onOpenOverview()}>{t("chat.projectA2ui.openOverview")}<ArrowUpRight className="size-3" aria-hidden="true" /></Button>
            </div>
          </header>
          {round.items.length > 1 && <A2uiQueueRows items={round.items} activeKey={activeEntry.key} onSelect={(key) => setRound((c) => c ? { ...c, activeKey: key } : c)} onOverview={() => onOpenOverview()} />}
          <ProjectMainA2uiPanel workspaceId={workspaceId} environment={environment} entry={activeEntry} thread={activeThread} dispatch={activeDispatch} unlockedDownstream={findUnlockedDownstream(activeEntry.threadId, workItems, threads)} activeIndex={activeIndex} totalItems={round.items.length} onStepPrev={() => setRound((c) => c && activeIndex > 0 ? { ...c, activeKey: c.items[activeIndex - 1].key } : c)} onStepNext={() => setRound((c) => c && activeIndex < c.items.length - 1 ? { ...c, activeKey: c.items[activeIndex + 1].key } : c)} onOpenThread={onOpenThread} onOpenOverview={(id, view) => onOpenOverview(id, view)} onSettled={refreshAll} />
        </section>
      )}
    </ChatReply>
  );
}

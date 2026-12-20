import { useMemo, useRef, useState } from "react";
import { ArrowUpRight, ChevronDown, ChevronRight, MoreHorizontal } from "lucide-react";
import type { ChatProjectThread, ThreadDispatchOperation } from "../api/chat-projects";
import type { ProjectWorkItem } from "../api/project-workbench";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import type { MessageKey } from "../lib/i18n";
import type { ProjectPullRequest } from "../lib/project-pull-requests";
import { threadOverview } from "../lib/project-thread-overview";
import {
  formatRelativeThreadTime,
  isFailedTriageThread,
  isRunningOrQueuedThread,
  resolveThreadDependencies,
  triageGroupOf,
  type TriageGroup,
} from "../lib/project-thread-triage";
import { cn } from "../lib/utils";
import { ChatThreadRenameDialog } from "./chat-thread-rename-dialog";
import { ProjectThreadDispatches } from "./project-thread-dispatches";
import { ThreadActions, threadStatus } from "./project-thread-list";
import { ProjectThreadsTriageKanban, resolveTriageRowVisual } from "./project-threads-triage-kanban";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { useI18n } from "./use-i18n";

const GROUP_ORDER: readonly TriageGroup[] = [
  "attention",
  "review",
  "working",
  "discussion",
  "resolved",
  "cancelled",
  "archived",
];

const GROUP_LABEL_KEYS: Record<TriageGroup, MessageKey> = {
  attention: "chat.threadHub.triage.groupAttention",
  review: "chat.threadHub.review",
  working: "chat.threadHub.triage.groupWorking",
  discussion: "chat.threadHub.triage.groupDiscussion",
  resolved: "chat.threadHub.resolved",
  cancelled: "chat.threadHub.triage.groupCancelled",
  archived: "chat.threadHub.triage.groupArchived",
};

type ListProps = {
  workspaceId: string;
  projectId: string;
  conversationId: string;
  environment: ExecutionEnvironment;
  items: ChatProjectThread[];
  allThreads: ChatProjectThread[];
  workItems: ProjectWorkItem[];
  dispatches: ThreadDispatchOperation[];
  pendingApprovalIds: ReadonlySet<string>;
  prByThreadId: ReadonlyMap<string, ProjectPullRequest>;
  runtimeLabels: ReadonlyMap<string, string>;
  selectedId?: string;
  layout: "list" | "kanban";
  batchMode: boolean;
  selectedBatchIds: ReadonlySet<string>;
  busyThreadId?: string;
  onToggleBatch: (threadId: string, checked: boolean) => void;
  onInspect: (thread: ChatProjectThread) => void;
  onOpen: (thread: ChatProjectThread, workspace: boolean) => void;
  onApproveDispatch: (threadId: string, operation: ThreadDispatchOperation) => void;
  onStopThread: (thread: ChatProjectThread, operation?: ThreadDispatchOperation) => void;
  onRetryThread: (thread: ChatProjectThread) => void;
  onCleanup: (thread: ChatProjectThread, origin?: HTMLElement | null) => void;
  onLifecycleChanged: () => void;
};

export function ProjectThreadsTriageList(props: ListProps) {
  const { t } = useI18n();
  const [renamingThread, setRenamingThread] = useState<{ thread: ChatProjectThread; trigger: HTMLButtonElement | null }>();
  const dispatchByThreadId = useMemo(() => {
    const map = new Map<string, ThreadDispatchOperation>();
    for (const op of props.dispatches) {
      if (op.threadId && !["settled", "cancelled", "rejected"].includes(op.phase)) map.set(op.threadId, op);
    }
    return map;
  }, [props.dispatches]);

  if (props.layout === "kanban") {
    return (
      <ProjectThreadsTriageKanban
        items={props.items}
        pendingApprovalIds={props.pendingApprovalIds}
        selectedId={props.selectedId}
        onInspect={props.onInspect}
      />
    );
  }

  return (
    <div className="space-y-3 px-5 py-3" data-slot="triage-grouped-list">
      {props.conversationId && (
        <ProjectThreadDispatches
          workspaceId={props.workspaceId}
          projectId={props.projectId}
          parentConversationId={props.conversationId}
          environment={props.environment}
          threadIds={props.allThreads.map((item) => item.id)}
          presentation="compact"
          onDecided={props.onLifecycleChanged}
        />
      )}
      {!props.items.length ? (
        <div className="py-12 text-center text-xs text-muted-foreground">{t("chat.threads.filter.empty")}</div>
      ) : (
        GROUP_ORDER.filter((group) => props.items.some((item) => triageGroupOf(item, props.pendingApprovalIds) === group)).map((group) => {
          const groupItems = props.items.filter((item) => triageGroupOf(item, props.pendingApprovalIds) === group);
          return (
            <TriageGroupSection
              key={group}
              group={group}
              items={groupItems}
              allThreads={props.allThreads}
              workItems={props.workItems}
              dispatchByThreadId={dispatchByThreadId}
              pendingApprovalIds={props.pendingApprovalIds}
              prByThreadId={props.prByThreadId}
              runtimeLabels={props.runtimeLabels}
              selectedId={props.selectedId}
              batchMode={props.batchMode}
              selectedBatchIds={props.selectedBatchIds}
              busyThreadId={props.busyThreadId}
              onToggleBatch={props.onToggleBatch}
              onInspect={props.onInspect}
              onOpen={props.onOpen}
              onApproveDispatch={props.onApproveDispatch}
              onStopThread={props.onStopThread}
              onRetryThread={props.onRetryThread}
              onCleanup={props.onCleanup}
              onRename={(thread, trigger) => setRenamingThread({ thread, trigger })}
              onLifecycleChanged={props.onLifecycleChanged}
            />
          );
        })
      )}
      {renamingThread && (
        <ChatThreadRenameDialog
          thread={renamingThread.thread}
          trigger={{ current: renamingThread.trigger }}
          onClose={() => setRenamingThread(undefined)}
        />
      )}
    </div>
  );
}

function TriageGroupSection({
  group,
  items,
  allThreads,
  workItems,
  dispatchByThreadId,
  pendingApprovalIds,
  prByThreadId,
  runtimeLabels,
  selectedId,
  batchMode,
  selectedBatchIds,
  busyThreadId,
  onToggleBatch,
  onInspect,
  onOpen,
  onApproveDispatch,
  onStopThread,
  onRetryThread,
  onCleanup,
  onRename,
  onLifecycleChanged,
}: {
  group: TriageGroup;
  items: ChatProjectThread[];
  allThreads: ChatProjectThread[];
  workItems: ProjectWorkItem[];
  dispatchByThreadId: ReadonlyMap<string, ThreadDispatchOperation>;
  pendingApprovalIds: ReadonlySet<string>;
  prByThreadId: ReadonlyMap<string, ProjectPullRequest>;
  runtimeLabels: ReadonlyMap<string, string>;
  selectedId?: string;
  batchMode: boolean;
  selectedBatchIds: ReadonlySet<string>;
  busyThreadId?: string;
  onToggleBatch: (threadId: string, checked: boolean) => void;
  onInspect: (thread: ChatProjectThread) => void;
  onOpen: (thread: ChatProjectThread, workspace: boolean) => void;
  onApproveDispatch: (threadId: string, operation: ThreadDispatchOperation) => void;
  onStopThread: (thread: ChatProjectThread, operation?: ThreadDispatchOperation) => void;
  onRetryThread: (thread: ChatProjectThread) => void;
  onCleanup: (thread: ChatProjectThread, origin?: HTMLElement | null) => void;
  onRename: (thread: ChatProjectThread, trigger: HTMLButtonElement | null) => void;
  onLifecycleChanged: () => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(true);
  const title = t(GROUP_LABEL_KEYS[group]);

  return (
    <section aria-label={title} className="min-w-0">
      <Button
        type="button"
        variant="ghost"
        size="xs"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
        className="mb-0.5 h-7 w-full justify-start gap-2 rounded-md bg-surface-subtle px-2.5 text-xs font-semibold text-foreground hover:bg-surface-hover"
      >
        {open ? <ChevronDown className="size-3 text-muted-foreground" aria-hidden="true" /> : <ChevronRight className="size-3 text-muted-foreground" aria-hidden="true" />}
        <span>{title}</span>
        <span className="font-normal tabular-nums text-muted-foreground">{items.length}</span>
      </Button>
      {open && (
        <div className="divide-y divide-border-soft">
          {items.map((thread) => (
            <TriageFlatRow
              key={thread.id}
              thread={thread}
              allThreads={allThreads}
              workItems={workItems}
              dispatch={dispatchByThreadId.get(thread.id)}
              pendingApproval={pendingApprovalIds.has(thread.id)}
              pr={prByThreadId.get(thread.id)}
              runtimeLabel={thread.runtimeId ? runtimeLabels.get(thread.runtimeId) ?? thread.runtimeId : undefined}
              selected={selectedId === thread.id}
              batchMode={batchMode}
              batchChecked={selectedBatchIds.has(thread.id)}
              busy={busyThreadId === thread.id}
              onToggleBatch={(checked) => onToggleBatch(thread.id, checked)}
              onInspect={() => onInspect(thread)}
              onOpen={(workspace) => onOpen(thread, workspace)}
              onApproveDispatch={onApproveDispatch}
              onStopThread={onStopThread}
              onRetryThread={onRetryThread}
              onCleanup={onCleanup}
              onRename={onRename}
              onLifecycleChanged={onLifecycleChanged}
            />
          ))}
        </div>
      )}
    </section>
  );
}

function TriageFlatRow({
  thread,
  allThreads,
  workItems,
  dispatch,
  pendingApproval,
  pr,
  runtimeLabel,
  selected,
  batchMode,
  batchChecked,
  busy,
  onToggleBatch,
  onInspect,
  onOpen,
  onApproveDispatch,
  onStopThread,
  onRetryThread,
  onCleanup,
  onRename,
  onLifecycleChanged,
}: {
  thread: ChatProjectThread;
  allThreads: ChatProjectThread[];
  workItems: ProjectWorkItem[];
  dispatch?: ThreadDispatchOperation;
  pendingApproval: boolean;
  pr?: ProjectPullRequest;
  runtimeLabel?: string;
  selected: boolean;
  batchMode: boolean;
  batchChecked: boolean;
  busy: boolean;
  onToggleBatch: (checked: boolean) => void;
  onInspect: () => void;
  onOpen: (workspace: boolean) => void;
  onApproveDispatch: (threadId: string, operation: ThreadDispatchOperation) => void;
  onStopThread: (thread: ChatProjectThread, operation?: ThreadDispatchOperation) => void;
  onRetryThread: (thread: ChatProjectThread) => void;
  onCleanup: (thread: ChatProjectThread, origin?: HTMLElement | null) => void;
  onRename: (thread: ChatProjectThread, trigger: HTMLButtonElement | null) => void;
  onLifecycleChanged: () => void;
}) {
  const { t, formatDateTime } = useI18n();
  const menuTriggerRef = useRef<HTMLButtonElement>(null);
  const overview = threadOverview(thread);
  const visual = resolveTriageRowVisual(thread, pendingApproval);
  const Icon = visual.Icon;
  const time = overview?.lastProgressAt || thread.updatedAt;
  const relativeTime = formatRelativeThreadTime(time, t, formatDateTime);
  const statusKey = pendingApproval && !thread.archived ? "chat.sidebar.awaiting_approval" : threadStatus(thread);
  const summary = overview?.blocker?.reason || overview?.progress?.summary || thread.objective;
  const pendingUpstream = useMemo(
    () => resolveThreadDependencies(thread.id, workItems, allThreads).upstream.filter((dep) => !dep.satisfied),
    [thread.id, workItems, allThreads],
  );
  const modelName = thread.modelRef?.model;
  const metaText = [t(statusKey), runtimeLabel, modelName].filter(Boolean).join(" · ");
  const canApprove = !thread.archived && dispatch?.phase === "awaiting_approval";
  const canStop = !thread.archived && isRunningOrQueuedThread(thread);
  const canRetry = !thread.archived && isFailedTriageThread(thread);

  return (
    <article
      aria-label={thread.title}
      data-selected={selected || undefined}
      className={cn(
        "group min-w-0 space-y-1 rounded-sm border-l-2 border-l-transparent px-3 py-2.5 transition-colors hover:bg-surface-hover",
        selected && "border-l-console-action bg-surface-selected hover:bg-surface-selected",
      )}
    >
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <div className="flex min-w-36 flex-1 items-center gap-2">
          {batchMode && (
            <Checkbox
              checked={batchChecked}
              aria-label={t("chat.threadHub.triage.selectThread", { name: thread.title })}
              onCheckedChange={(checked) => onToggleBatch(checked === true)}
            />
          )}
          <Icon aria-hidden="true" className={cn("size-3.5 shrink-0", visual.tone, visual.spin && "animate-spin")} />
          <Button
            type="button"
            variant="ghost"
            onClick={onInspect}
            className={cn(
              "h-auto min-w-0 flex-1 justify-start truncate rounded-sm px-0 py-0 text-left text-sm font-medium text-foreground outline-none hover:bg-transparent hover:text-console-action focus-visible:ring-3 focus-visible:ring-focus-soft",
              selected && "font-semibold text-console-action",
            )}
          >
            {thread.title}
          </Button>
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          {visual.tagKey && (
            <span className={cn("shrink-0 rounded-sm px-1.5 py-0.5 text-3xs font-semibold leading-none", visual.tagClass)}>
              {t(visual.tagKey)}
            </span>
          )}
          {pendingUpstream[0] && (
            <Badge tone="muted" className="min-h-4 shrink-0 px-1.5 text-3xs font-normal" title={t("chat.threadHub.triage.waitUpstreamHint")}>
              {t("chat.threadHub.triage.waitUpstream", { name: pendingUpstream[0].title })}
            </Badge>
          )}
          {thread.repositories.map((repo) => (
            <Badge key={repo.path} tone="default" className="min-h-4 shrink-0 px-1.5 font-mono text-3xs font-normal">
              {repo.name}
            </Badge>
          ))}
          {pr && (
            <Badge tone="info" className="min-h-4 shrink-0 px-1.5 text-3xs font-semibold">
              {t("chat.threadHub.triage.prNumber", { number: pr.number })}
            </Badge>
          )}
          {time && (
            <time dateTime={time} className="shrink-0 text-2xs tabular-nums text-muted-foreground">
              {relativeTime}
            </time>
          )}
        </div>
      </div>

      {summary && (
        <p className="truncate pl-5.5 text-xs text-console-secondary">{summary}</p>
      )}

      <div className="flex flex-wrap items-center justify-between gap-2 pl-5.5 text-2xs text-muted-foreground">
        <span className="min-w-0 truncate">{metaText}</span>
        <div className="flex shrink-0 items-center gap-1">
          {canApprove && dispatch && (
            <Button type="button" size="xs" variant="default" disabled={busy} onClick={() => onApproveDispatch(thread.id, dispatch)}>
              {t("chat.threadHub.triage.inlineApprove")}
            </Button>
          )}
          {!canApprove && canStop && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={busy}
              className="border-destructive/40 text-destructive hover:bg-destructive-soft hover:text-destructive"
              onClick={() => onStopThread(thread, dispatch)}
            >
              {t("chat.threadHub.triage.inlineStop")}
            </Button>
          )}
          {!canApprove && !canStop && canRetry && (
            <Button type="button" size="xs" variant="default" disabled={busy} onClick={() => onRetryThread(thread)}>
              {t("chat.threadHub.triage.inlineRetry")}
            </Button>
          )}
          <Button type="button" size="xs" variant="ghost" onClick={() => onOpen(false)}>
            <span>{t("chat.threadHub.triage.inlineChat")}</span>
            <ArrowUpRight className="size-3" aria-hidden="true" />
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button
                ref={menuTriggerRef}
                type="button"
                size="icon"
                variant="ghost"
                className="size-6 min-h-6 opacity-0 focus-visible:opacity-100 group-hover:opacity-100 data-[state=open]:opacity-100"
                aria-label={t("chat.threads.moreActions", { name: thread.title })}
              >
                <MoreHorizontal className="size-3.5" aria-hidden="true" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <ThreadActions
                thread={thread}
                onOpen={(_, workspace) => onOpen(workspace)}
                onCleanup={(target) => onCleanup(target, menuTriggerRef.current)}
                onLifecycleChanged={onLifecycleChanged}
                onRename={() => onRename(thread, menuTriggerRef.current)}
              />
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>
    </article>
  );
}

import { lazy, Suspense } from "react";
import { ArrowDown, ArrowRight, ArrowUp, ArrowUpRight, ExternalLink, MessageSquare, X } from "lucide-react";
import type { ChatProjectThread, ThreadDispatchOperation } from "../api/chat-projects";
import type { ProjectWorkItem } from "../api/project-workbench";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import type { ProjectPullRequest } from "../lib/project-pull-requests";
import { threadBoardColumn } from "../lib/project-thread-overview";
import { isFailedTriageThread } from "../lib/project-thread-triage";
import { ThreadChatHistory, type ThreadDetailView } from "./project-thread-detail";
import { threadStatus } from "./project-thread-list";
import { ProjectThreadTriageOverview } from "./project-thread-triage-overview";
import { useCompanionRepositoryAccess } from "./use-companion-repository-access";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";

const SessionRepositoryChanges = lazy(() =>
  import("./session-repository-changes").then((module) => ({ default: module.SessionRepositoryChanges })),
);

const allInspectorViews = ["overview", "diff", "workspace", "chat"] as const;
const discussionViews = ["overview", "workspace", "chat"] as const;

type InspectorView = (typeof allInspectorViews)[number];

const VIEW_LABEL_KEYS: Record<InspectorView, "chat.threadHub.triage.tabOverview" | "chat.threadHub.triage.tabDiff" | "chat.threadHub.triage.tabWorkspace" | "chat.threadHub.triage.tabChat"> = {
  overview: "chat.threadHub.triage.tabOverview",
  diff: "chat.threadHub.triage.tabDiff",
  workspace: "chat.threadHub.triage.tabWorkspace",
  chat: "chat.threadHub.triage.tabChat",
};

function resolveView(view: ThreadDetailView, isDiscussion: boolean): InspectorView {
  const allowed: readonly string[] = isDiscussion ? discussionViews : allInspectorViews;
  return allowed.includes(view) ? (view as InspectorView) : "overview";
}

function headerBadgeTone(thread: ChatProjectThread, pendingApproval: boolean) {
  if (pendingApproval) return "approval" as const;
  if (isFailedTriageThread(thread)) return "destructive" as const;
  const col = threadBoardColumn(thread);
  if (col === "blocked") return "warning" as const;
  if (col === "review") return "review" as const;
  if (col === "progress") return "info" as const;
  if (col === "done") return "success" as const;
  return "muted" as const;
}

type Props = {
  thread: ChatProjectThread;
  allThreads?: ChatProjectThread[];
  workItems?: ProjectWorkItem[];
  dispatch?: ThreadDispatchOperation;
  pendingApproval?: boolean;
  pr?: ProjectPullRequest;
  runtimeLabel?: string;
  environment: ExecutionEnvironment;
  view: ThreadDetailView;
  index: number;
  total: number;
  busy?: boolean;
  onStepPrev: () => void;
  onStepNext: () => void;
  onSelectThreadById?: (threadId: string) => void;
  onViewChange: (view: ThreadDetailView) => void;
  onOpenThread: (thread: ChatProjectThread, workspace: boolean) => void;
  onApproveDispatch?: (threadId: string, operation: ThreadDispatchOperation) => void;
  onRejectDispatch?: (threadId: string, operation: ThreadDispatchOperation) => void;
  onStopThread?: (thread: ChatProjectThread, operation?: ThreadDispatchOperation) => void;
  onRetryThread?: (thread: ChatProjectThread) => void;
  onToggleArchive?: (thread: ChatProjectThread) => void;
  onRequestCleanup?: (thread: ChatProjectThread, origin?: HTMLElement | null) => void;
  onActionSettled: () => void;
  onClose: () => void;
};

function TriageInspectorHeader({
  thread,
  pendingApproval,
  index,
  total,
  onStepPrev,
  onStepNext,
  onOpenThread,
  onClose,
}: {
  thread: ChatProjectThread;
  pendingApproval: boolean;
  index: number;
  total: number;
  onStepPrev: () => void;
  onStepNext: () => void;
  onOpenThread: (thread: ChatProjectThread, workspace: boolean) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const statusKey = pendingApproval && !thread.archived ? "chat.sidebar.awaiting_approval" : threadStatus(thread);
  const sourceKey = thread.source === "user" ? "chat.threadHub.triage.sourceUser" : "chat.threadHub.triage.sourceAgent";

  return (
    <header className="shrink-0 border-b border-border">
      <div className="space-y-1.5 px-4 py-3">
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <Badge tone={headerBadgeTone(thread, pendingApproval)} className="min-h-5 px-2 text-2xs">
              {t(statusKey)}
            </Badge>
            <span className="text-2xs text-muted-foreground">{t(sourceKey)}</span>
          </div>
          <div className="flex shrink-0 items-center gap-0.5 text-2xs tabular-nums text-muted-foreground" data-slot="triage-stepper">
            {total > 0 && <span className="px-1">{t("chat.threadHub.triage.position", { current: index + 1, total })}</span>}
            <Button type="button" variant="ghost" size="icon" className="size-6 min-h-6" aria-label={t("chat.threadHub.triage.prev")} disabled={index <= 0} onClick={onStepPrev}>
              <ArrowUp className="size-3.5" aria-hidden="true" />
            </Button>
            <Button type="button" variant="ghost" size="icon" className="size-6 min-h-6" aria-label={t("chat.threadHub.triage.next")} disabled={index < 0 || index >= total - 1} onClick={onStepNext}>
              <ArrowDown className="size-3.5" aria-hidden="true" />
            </Button>
            <Button type="button" variant="ghost" size="icon" className="size-6 min-h-6" aria-label={t("chat.threadHub.triage.close")} onClick={onClose}>
              <X className="size-3.5" aria-hidden="true" />
            </Button>
          </div>
        </div>
        <h2 className="break-words text-sm font-semibold leading-snug text-foreground" title={thread.title}>
          {thread.title}
        </h2>
      </div>
      <div className="flex flex-wrap items-center gap-2 border-t border-border-soft px-4 py-2">
        <Button type="button" variant="default" size="sm" onClick={() => onOpenThread(thread, false)}>
          <MessageSquare className="size-3.5" aria-hidden="true" />
          <span>{t("chat.threadHub.triage.openChat")}</span>
          <ArrowUpRight className="size-3" aria-hidden="true" />
        </Button>
        {thread.kind !== "discussion" && (
          <Button type="button" variant="outline" size="sm" onClick={() => onOpenThread(thread, true)}>
            <ExternalLink className="size-3.5" aria-hidden="true" />
            <span>{t("chat.threadHub.triage.openWorkspace")}</span>
          </Button>
        )}
      </div>
    </header>
  );
}

function TriageWorkspaceDetails({ thread }: { thread: ChatProjectThread }) {
  const { t } = useI18n();
  return (
    <div className="space-y-4 p-4 text-xs leading-5" data-slot="triage-inspector-workspace">
      <div className="border-b border-border-soft pb-1.5 text-xs font-semibold text-foreground">
        {t("chat.threadHub.triage.tabWorkspace")}
      </div>
      <div className="divide-y divide-border-soft">
        <div className="flex items-baseline justify-between gap-3 py-2">
          <span className="shrink-0 text-muted-foreground">{t("chat.threadHub.triage.threadId")}</span>
          <span className="min-w-0 break-all text-right font-mono text-2xs text-foreground">{thread.id}</span>
        </div>
        {thread.rootPath && (
          <div className="flex items-baseline justify-between gap-3 py-2">
            <span className="shrink-0 text-muted-foreground">{t("chat.threads.detail.rootPath")}</span>
            <span className="min-w-0 break-all text-right font-mono text-2xs text-foreground">{thread.rootPath}</span>
          </div>
        )}
        <div className="py-2">
          <p className="mb-1 text-muted-foreground">{t("chat.threads.detail.worktrees")}</p>
          {thread.repositories.length ? (
            <ul className="space-y-1.5">
              {thread.repositories.map((repo) => (
                <li key={repo.path} className="rounded-sm bg-surface-subtle px-2.5 py-1.5">
                  <p className="font-medium text-foreground">{repo.name}</p>
                  <p className="break-all font-mono text-2xs text-muted-foreground">{repo.worktreePath}</p>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-foreground">{t("chat.threads.detail.noRepositories")}</p>
          )}
        </div>
        <div className="py-2">
          <p className="mb-1 text-muted-foreground">{t("chat.threads.detail.frozenInstructions")}</p>
          <p className="whitespace-pre-wrap break-words text-foreground">
            {thread.context.project.instructions || t("chat.threads.detail.noInstructions")}
          </p>
        </div>
      </div>
    </div>
  );
}

export function ProjectThreadTriageInspector({
  thread,
  allThreads = [],
  workItems = [],
  dispatch,
  pendingApproval = false,
  pr,
  runtimeLabel,
  environment,
  view,
  index,
  total,
  busy = false,
  onStepPrev,
  onStepNext,
  onSelectThreadById,
  onViewChange,
  onOpenThread,
  onApproveDispatch,
  onRejectDispatch,
  onStopThread,
  onRetryThread,
  onToggleArchive,
  onRequestCleanup,
  onActionSettled,
  onClose,
}: Props) {
  const { t } = useI18n();
  const isDiscussion = thread.kind === "discussion";
  const visibleViews = isDiscussion ? discussionViews : allInspectorViews;
  const activeView = resolveView(view, isDiscussion);
  const companionRepo = useCompanionRepositoryAccess(
    thread.workspaceId,
    thread.id,
    environment,
    !isDiscussion && activeView === "diff",
  );

  return (
    <aside
      aria-label={t("chat.threads.detail.info")}
      data-slot="project-thread-triage-inspector"
      className="flex min-h-0 w-96 shrink-0 flex-col overflow-hidden border-l border-border bg-surface xl:w-108"
    >
      <TriageInspectorHeader
        thread={thread}
        pendingApproval={pendingApproval}
        index={index}
        total={total}
        onStepPrev={onStepPrev}
        onStepNext={onStepNext}
        onOpenThread={onOpenThread}
        onClose={onClose}
      />
      <div className="shrink-0 overflow-x-auto border-b border-border px-4">
        <Tabs value={activeView} onValueChange={(next) => onViewChange(next as ThreadDetailView)}>
          <TabsList variant="underline" aria-label={t("chat.threads.detail.views")} className="min-h-9 gap-4 border-b-0">
            {visibleViews.map((value) => (
              <TabsTrigger key={value} variant="underline" value={value} className="h-9 text-xs">
                {t(VIEW_LABEL_KEYS[value])}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        {activeView === "overview" && (
          <ProjectThreadTriageOverview
            thread={thread}
            allThreads={allThreads}
            workItems={workItems}
            dispatch={dispatch}
            pr={pr}
            runtimeLabel={runtimeLabel}
            environment={environment}
            busy={busy}
            onSelectThreadById={(id) => onSelectThreadById?.(id)}
            onOpenThread={onOpenThread}
            onApproveDispatch={(id, op) => onApproveDispatch?.(id, op)}
            onRejectDispatch={(id, op) => onRejectDispatch?.(id, op)}
            onStopThread={(target, op) => onStopThread?.(target, op)}
            onRetryThread={(target) => onRetryThread?.(target)}
            onToggleArchive={(target) => onToggleArchive?.(target)}
            onRequestCleanup={(target, origin) => onRequestCleanup?.(target, origin)}
            onActionSettled={onActionSettled}
          />
        )}
        {!isDiscussion && activeView === "diff" && (
          <Suspense fallback={<p role="status" className="p-4 text-xs text-muted-foreground">{t("common.loading")}</p>}>
            <SessionRepositoryChanges
              key={thread.id}
              workspaceId={thread.workspaceId}
              conversationId={thread.id}
              access={companionRepo.repositoryAccess}
              pollInterval={companionRepo.pollInterval}
            />
          </Suspense>
        )}
        {activeView === "workspace" && <TriageWorkspaceDetails thread={thread} />}
        {activeView === "chat" && (
          <div className="flex min-h-full flex-col" data-slot="triage-inspector-chat-preview">
            <div className="flex-1">
              <ThreadChatHistory workspaceId={thread.workspaceId} thread={thread} environment={environment} />
            </div>
            <div className="shrink-0 border-t border-border-soft px-4 py-3">
              <Button type="button" size="sm" variant="default" onClick={() => onOpenThread(thread, false)}>
                <span>{t("chat.threadHub.triage.openTabContinue")}</span>
                <ArrowRight className="size-3.5" aria-hidden="true" />
              </Button>
            </div>
          </div>
        )}
      </div>
    </aside>
  );
}

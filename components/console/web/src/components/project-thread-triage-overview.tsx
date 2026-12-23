import { useRef, useState, type ReactNode } from "react";
import { Archive, ArrowUpRight, Pencil, Trash2 } from "lucide-react";
import type { ChatProjectThread, ThreadDispatchOperation } from "../api/chat-projects";
import type { ProjectWorkItem } from "../api/project-workbench";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import type { ProjectPullRequest } from "../lib/project-pull-requests";
import { threadBoardColumn, threadOverview } from "../lib/project-thread-overview";
import {
  formatRelativeThreadTime,
  isFailedTriageThread,
  isRunningOrQueuedThread,
  isWaitingInputThread,
  resolveThreadDependencies,
  shortenDigest,
} from "../lib/project-thread-triage";
import { cn } from "../lib/utils";
import { ChatThreadRenameDialog } from "./chat-thread-rename-dialog";
import { DeliveryReview } from "./project-thread-detail";
import { isExecuting, threadStatus } from "./project-thread-list";
import {
  TriageApprovalCallout,
  TriageBlockerCallout,
  TriageKeyValueRow,
  TriageQuestionCallout,
} from "./project-thread-triage-callouts";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

type Props = {
  thread: ChatProjectThread;
  allThreads: ChatProjectThread[];
  workItems: ProjectWorkItem[];
  dispatch?: ThreadDispatchOperation;
  pr?: ProjectPullRequest;
  runtimeLabel?: string;
  environment: ExecutionEnvironment;
  busy?: boolean;
  onSelectThreadById: (threadId: string) => void;
  onOpenThread: (thread: ChatProjectThread, workspace: boolean) => void;
  onApproveDispatch: (threadId: string, operation: ThreadDispatchOperation) => void;
  onRejectDispatch: (threadId: string, operation: ThreadDispatchOperation) => void;
  onStopThread: (thread: ChatProjectThread, operation?: ThreadDispatchOperation) => void;
  onRetryThread: (thread: ChatProjectThread) => void;
  onToggleArchive: (thread: ChatProjectThread) => void;
  onRequestCleanup: (thread: ChatProjectThread, origin?: HTMLElement | null) => void;
  onActionSettled: () => void;
};

function SectionHead({ title, aside }: { title: string; aside?: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-2 border-b border-border-soft pb-1.5">
      <h3 className="text-xs font-semibold text-foreground">{title}</h3>
      {aside && <div className="shrink-0 text-2xs text-muted-foreground">{aside}</div>}
    </div>
  );
}

function statusBadgeTone(thread: ChatProjectThread, pendingApproval: boolean) {
  if (pendingApproval) return "approval" as const;
  if (isFailedTriageThread(thread)) return "destructive" as const;
  const col = threadBoardColumn(thread);
  if (col === "blocked") return "warning" as const;
  if (col === "review") return "review" as const;
  if (col === "progress") return "info" as const;
  if (col === "done") return "success" as const;
  return "muted" as const;
}

export function ProjectThreadTriageOverview(props: Props) {
  const { t, formatDateTime } = useI18n();
  const { thread, allThreads, workItems, dispatch, pr, runtimeLabel, environment, busy } = props;
  const overview = threadOverview(thread);
  const isDiscussion = thread.kind === "discussion";
  const pendingApproval = !thread.archived && dispatch?.phase === "awaiting_approval";
  const waitingInput = !thread.archived && isWaitingInputThread(thread);
  const deps = resolveThreadDependencies(thread.id, workItems, allThreads);
  const objective = thread.objective || dispatch?.objective || "";
  const criteria = thread.acceptanceCriteria?.length ? thread.acceptanceCriteria : dispatch?.acceptanceCriteria ?? [];
  const executionMeta = [runtimeLabel, thread.modelRef?.model].filter(Boolean).join(" · ");
  const delivery = overview?.latestDelivery;
  const currentDelivery = Boolean(
    delivery &&
      delivery.threadId === thread.id &&
      delivery.requirementsRevision === overview?.requirementsRevision &&
      delivery.executionGeneration === overview?.executionGeneration,
  );
  const progressTime = overview?.lastProgressAt || overview?.progress?.occurredAt;
  const renameTriggerRef = useRef<HTMLButtonElement>(null);
  const cleanupTriggerRef = useRef<HTMLButtonElement>(null);
  const [renaming, setRenaming] = useState(false);
  const cleanBlocked = isExecuting(thread) || thread.state === "preparing";

  return (
    <div className="space-y-4 p-4 text-xs leading-5" data-slot="triage-inspector-overview">
      <section className="space-y-2">
        <SectionHead title={t("chat.threadHub.triage.sectionObjective")} aside={executionMeta || undefined} />
        {objective && <p className="whitespace-pre-wrap break-words text-xs leading-relaxed text-foreground">{objective}</p>}
        {criteria.length > 0 && (
          <ul className="list-disc space-y-0.5 pl-4 text-xs text-console-secondary">
            {criteria.map((item, idx) => (
              <li key={idx}>{item}</li>
            ))}
          </ul>
        )}
        {(thread.repositories.length > 0 || pr) && (
          <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
            {thread.repositories.map((repo) => (
              <Badge key={repo.path} tone="default" className="min-h-5 px-2 font-mono text-2xs font-normal">
                {repo.name}
              </Badge>
            ))}
            {pr && (
              <Badge tone="info" className="min-h-5 px-2 text-2xs font-semibold">
                {t("chat.threadHub.triage.prStatusTag", { number: pr.number, status: t(`chat.threadHub.prStatus.${pr.status}`) })}
              </Badge>
            )}
          </div>
        )}
        <DependencyLinks
          upstream={deps.upstream}
          downstream={deps.downstream}
          onSelectThreadById={props.onSelectThreadById}
        />
      </section>

      {pendingApproval && dispatch && (
        <TriageApprovalCallout
          dispatch={dispatch}
          busy={busy}
          onApprove={() => props.onApproveDispatch(thread.id, dispatch)}
          onReject={() => props.onRejectDispatch(thread.id, dispatch)}
        />
      )}

      {waitingInput && (
        <TriageQuestionCallout
          thread={thread}
          environment={environment}
          onOpenThread={() => props.onOpenThread(thread, false)}
          onSettled={props.onActionSettled}
        />
      )}

      {overview?.blocker && !waitingInput && !pendingApproval && (
        <TriageBlockerCallout
          thread={thread}
          busy={busy}
          onRetry={() => props.onRetryThread(thread)}
        />
      )}

      {!isDiscussion && (
        <section className="space-y-2">
          <SectionHead
            title={t("chat.threadHub.triage.sectionProgress")}
            aside={<Badge tone={statusBadgeTone(thread, pendingApproval)} className="min-h-5 px-2 text-2xs">{t(pendingApproval ? "chat.sidebar.awaiting_approval" : threadStatus(thread))}</Badge>}
          />
          <p className="break-words text-xs text-foreground">
            {overview?.progress?.summary || t("chat.threadHub.triage.noProgressYet")}
          </p>
          <div>
            {progressTime && (
              <TriageKeyValueRow
                label={t("chat.threadHub.triage.lastProgress")}
                value={<time dateTime={progressTime}>{formatRelativeThreadTime(progressTime, t, formatDateTime)}</time>}
              />
            )}
            {overview?.progress?.sourceRef && (
              <TriageKeyValueRow label={t("chat.threads.progressSource")} value={overview.progress.sourceRef} mono />
            )}
            <TriageKeyValueRow
              label={t("chat.threadHub.triage.generationReq")}
              value={`Gen ${overview?.executionGeneration ?? thread.executionGeneration ?? 0} / Req v${overview?.requirementsRevision ?? thread.requirementsRevision ?? 0}`}
            />
          </div>
          {!thread.archived && isRunningOrQueuedThread(thread) && (
            <div>
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={busy}
                className="border-destructive/40 text-destructive hover:bg-destructive-soft hover:text-destructive"
                onClick={() => props.onStopThread(thread, dispatch)}
              >
                {t("chat.threadHub.triage.stopExecution")}
              </Button>
            </div>
          )}
        </section>
      )}

      {!isDiscussion && currentDelivery && delivery && (
        <DeliverySection
          thread={thread}
          environment={environment}
          busy={busy}
          onToggleArchive={() => props.onToggleArchive(thread)}
          onReviewed={props.onActionSettled}
        />
      )}

      <section className="space-y-2">
        <SectionHead title={t("chat.threadHub.triage.sectionLifecycle")} aside={t("chat.threadHub.triage.threadRevision", { rev: thread.revision })} />
        <div className="flex flex-wrap items-center gap-1.5">
          <Button ref={renameTriggerRef} type="button" size="xs" variant="outline" onClick={() => setRenaming(true)}>
            <Pencil className="size-3" aria-hidden="true" />
            <span>{t("chat.threadHub.triage.rename")}</span>
          </Button>
          <Button type="button" size="xs" variant="outline" disabled={busy} onClick={() => props.onToggleArchive(thread)}>
            <Archive className="size-3" aria-hidden="true" />
            <span>{t(thread.archived ? "chat.threadHub.triage.restoreActive" : "chat.threadHub.triage.archive")}</span>
          </Button>
          {!isDiscussion && !thread.archived && thread.state !== "cleaned" && (
            <Button
              ref={cleanupTriggerRef}
              type="button"
              size="xs"
              variant="outline"
              disabled={cleanBlocked || busy}
              title={cleanBlocked ? t("chat.threads.runningProtection") : undefined}
              onClick={() => props.onRequestCleanup(thread, cleanupTriggerRef.current)}
            >
              <Trash2 className="size-3" aria-hidden="true" />
              <span>{t("chat.threadHub.triage.cleanWorktree")}</span>
            </Button>
          )}
        </div>
      </section>

      {renaming && (
        <ChatThreadRenameDialog thread={thread} trigger={renameTriggerRef} onClose={() => setRenaming(false)} />
      )}
    </div>
  );
}

function DependencyLinks({
  upstream,
  downstream,
  onSelectThreadById,
}: {
  upstream: Array<{ id: string; thread?: ChatProjectThread; title: string; satisfied: boolean }>;
  downstream: Array<{ id: string; title: string }>;
  onSelectThreadById: (threadId: string) => void;
}) {
  const { t } = useI18n();
  if (!upstream.length && !downstream.length) return null;
  return (
    <div className="space-y-1.5 pt-1">
      {upstream.map((dep) => (
        <Button
          key={dep.id}
          type="button"
          variant="outline"
          disabled={!dep.thread}
          onClick={() => dep.thread && onSelectThreadById(dep.thread.id)}
          className={cn(
            "flex h-auto w-full items-center justify-between gap-2 rounded-md border px-2.5 py-1.5 text-left text-2xs font-normal whitespace-normal transition-colors hover:bg-surface-hover disabled:cursor-default disabled:opacity-70",
            dep.satisfied ? "border-success/50 text-success hover:text-success" : "border-warning/60 text-warning hover:text-warning",
          )}
        >
          <span className="min-w-0 flex-1 font-medium">
            {t(dep.satisfied ? "chat.threadHub.triage.depSatisfied" : "chat.threadHub.triage.depBlocked", { title: dep.title })}
          </span>
          {dep.thread && (
            <span className="inline-flex shrink-0 items-center gap-0.5 text-console-action">
              {t("chat.threadHub.triage.viewThread")}
              <ArrowUpRight className="size-3" aria-hidden="true" />
            </span>
          )}
        </Button>
      ))}
      {downstream.map((item) => (
        <Button
          key={item.id}
          type="button"
          variant="outline"
          onClick={() => onSelectThreadById(item.id)}
          className="flex h-auto w-full items-center justify-between gap-2 rounded-md border border-info/50 px-2.5 py-1.5 text-left text-2xs font-normal whitespace-normal text-info transition-colors hover:bg-surface-hover hover:text-info"
        >
          <span className="min-w-0 flex-1 font-medium">
            {t("chat.threadHub.triage.depDownstream", { title: item.title })}
          </span>
          <span className="inline-flex shrink-0 items-center gap-0.5 text-console-action">
            {t("chat.threadHub.triage.viewThread")}
            <ArrowUpRight className="size-3" aria-hidden="true" />
          </span>
        </Button>
      ))}
    </div>
  );
}

function DeliverySection({
  thread,
  environment,
  busy = false,
  onToggleArchive,
  onReviewed,
}: {
  thread: ChatProjectThread;
  environment: ExecutionEnvironment;
  busy?: boolean;
  onToggleArchive: () => void;
  onReviewed: () => void;
}) {
  const { t, formatDateTime } = useI18n();
  const overview = threadOverview(thread);
  const delivery = overview?.latestDelivery;
  if (!delivery) return null;
  const accepted = overview?.reviewState === "accepted" || overview?.boardColumn === "done";
  const pendingReview = overview?.boardColumn === "review" || overview?.reviewState === "pending";

  return (
    <section
      className={cn(
        "space-y-2 rounded-lg border bg-surface-raised p-3",
        pendingReview ? "border-review/60" : "border-border",
      )}
      aria-label={t("chat.threadHub.triage.sectionDelivery")}
    >
      <div className="flex items-center justify-between gap-2 border-b border-border-soft pb-1.5">
        <h3 className="text-xs font-semibold text-foreground">{t("chat.threadHub.triage.sectionDelivery")}</h3>
        <Badge tone={accepted ? "success" : "review"} className="min-h-5 px-2 text-2xs">
          {t(accepted ? "chat.threadHub.triage.deliveryAcceptedBadge" : "chat.threads.review")}
        </Badge>
      </div>
      <div>
        <TriageKeyValueRow label={t("chat.threads.detail.deliveryId")} value={delivery.id} mono />
        <TriageKeyValueRow label={t("chat.threads.detail.digest")} value={shortenDigest(delivery.digest)} mono />
        <TriageKeyValueRow
          label={t("chat.threadHub.triage.capturedAt")}
          value={formatRelativeThreadTime(delivery.createdAt, t, formatDateTime)}
        />
      </div>
      {delivery.verification.length > 0 && (
        <ul className="space-y-1">
          {delivery.verification.map((item, idx) => (
            <li key={`${item.name}:${idx}`} className="flex items-center justify-between gap-2 rounded-sm bg-surface-subtle px-2 py-1 text-2xs">
              <span className="min-w-0 truncate font-mono text-foreground">{item.name}</span>
              <span className={cn("shrink-0 font-semibold", item.status === "passed" ? "text-success" : "text-destructive")}>
                {t(`chat.threads.verification.${item.status}`)}
              </span>
            </li>
          ))}
        </ul>
      )}
      {thread.archived && thread.state !== "cleaned" && (
        <div role="status" className="space-y-2 rounded-md border border-border bg-surface-subtle px-2.5 py-2 text-2xs text-muted-foreground">
          <p>{t("chat.threads.detail.archivedReviewHint")}</p>
          <Button type="button" size="xs" variant="outline" disabled={busy} onClick={onToggleArchive}>
            {t("chat.threads.detail.reopenToReview")}
          </Button>
        </div>
      )}
      {!thread.archived && thread.state !== "cleaned" && (
        <DeliveryReview
          key={`${delivery.id}:${delivery.digest}`}
          compact
          thread={thread}
          environment={environment}
          onReviewed={onReviewed}
        />
      )}
    </section>
  );
}

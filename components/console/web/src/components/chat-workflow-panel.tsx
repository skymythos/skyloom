import { formatTranslatedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { ArrowRight, CheckCircle2, CircleDot, Clock3, LoaderCircle, Workflow, XCircle } from "lucide-react";
import { lazy, Suspense, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { Button } from "./ui/button";
import type { ChatActionProposal, TaskSnapshot, TaskStatus, TaskUserQuestion } from "../lib/types";
import { cn } from "../lib/utils";
import { stageDisplayOrder } from "../lib/stage-dag";
import { WorkNodeProgressDAG } from "./worknode-progress-dag";
import { loadTaskQuestions, taskQuestionsKey } from "../lib/task-questions";

const ChatMarkdown = lazy(() => import("./chat-markdown").then((module) => ({ default: module.ChatMarkdown })));

type WorkflowProposal = ChatActionProposal & { kind: "task.create" };

const statusLabels = (t: Translator = fallbackTranslator): Record<TaskStatus, string> => ({
  creating: t("chat.chatWorkflowPanel.creating"),
  running: t("chat.chatWorkflowPanel.running"),
  paused: t("chat.chatWorkflowPanel.suspended"),
  completed: t("chat.chatWorkflowPanel.completed"),
  failed: t("chat.chatWorkflowPanel.failed"),
  canceled: t("chat.chatWorkflowPanel.canceled"),
});

/**
 * 只从当前会话的 task.create proposal 建立任务视图。
 * result.resourceId 是服务端确认的 Task 身份；不能按 Workspace 中的活跃任务猜测关联关系。
 */
export function ChatWorkflowPanel({
  proposals,
  tasks,
  conversationLoading,
  conversationFailed,
  loading,
  failed,
  deciding,
  decisionErrorProposalId,
  onApprove,
  onReject,
  onRetryConversation,
  onRetryTasks,
  onOpenTask,
  selectedTaskId,
  onSelectTask,
  workspaceId,
  onFocusQuestion,
}: {
  workspaceId: string;
  proposals: ChatActionProposal[];
  tasks?: TaskSnapshot[];
  conversationLoading: boolean;
  conversationFailed: boolean;
  loading: boolean;
  failed: boolean;
  deciding: boolean;
  decisionErrorProposalId?: string;
  onApprove: (proposal: WorkflowProposal) => void;
  onReject: (proposal: WorkflowProposal) => void;
  onRetryConversation: () => void;
  onRetryTasks: () => void;
  onOpenTask: (taskId: string) => void;
  selectedTaskId?: string;
  onSelectTask: (taskId: string) => void;
  onFocusQuestion: (taskId: string) => void;
}) {
  const { t } = useI18n();
  const workflowProposals = proposals.filter((proposal): proposal is WorkflowProposal => proposal.kind === "task.create");
  const taskById = new Map((tasks ?? []).filter((task) => task.workspaceId === workspaceId).map((task) => [task.taskId, task]));

  return <section className="min-h-0 min-w-0 flex-1 overflow-y-auto p-4" aria-label={t("chat.chatWorkflowPanel.tasks")}>
    <div className="mb-4"><h2 className="text-sm font-semibold">{t("chat.chatWorkflowPanel.currentSessionTasks")}</h2><p className="mt-1 text-xs text-muted-foreground">{t("chat.chatWorkflowPanel.showOnlyTasksAssociatedWithTheCurrent")}</p></div>
      {conversationLoading ? <LoadingWorkflow /> : conversationFailed ? <FailedWorkflow onRetry={onRetryConversation} /> : workflowProposals.length === 0 ? <EmptyWorkflow /> : <div className="grid gap-3">
        {workflowProposals.map((proposal) => <WorkflowProposalCard
          key={proposal.id}
          proposal={proposal}
          task={proposal.result?.resourceKind === "task" ? taskById.get(proposal.result.resourceId) : undefined}
          loading={loading}
          tasksFailed={failed}
          deciding={deciding}
          decisionFailed={decisionErrorProposalId === proposal.id}
          onApprove={() => onApprove(proposal)}
          onReject={() => onReject(proposal)}
          onRetryTasks={onRetryTasks}
          onOpenTask={() => proposal.result?.resourceKind === "task" && onOpenTask(proposal.result.resourceId)}
          selected={proposal.result?.resourceKind === "task" && proposal.result.resourceId === selectedTaskId}
          onSelectTask={() => proposal.result?.resourceKind === "task" && onSelectTask(proposal.result.resourceId)}
          onFocusQuestion={() => proposal.result?.resourceKind === "task" && onFocusQuestion(proposal.result.resourceId)}
        />)}
      </div>}
  </section>;
}

function EmptyWorkflow() {
  const { t } = useI18n();
  return <div className="grid min-h-48 place-items-center border border-dashed border-border px-5 text-center">
    <div className="grid gap-2"><Workflow className="mx-auto text-muted-foreground" size={22} /><strong className="text-sm">{t("chat.chatWorkflowPanel.noTasksPlannedForThisSession")}</strong><p className="text-xs leading-5 text-muted-foreground">{t("chat.chatWorkflowPanel.afterTheAgentGeneratesATaskPlan")}</p></div>
  </div>;
}

function LoadingWorkflow() {
  const { t } = useI18n();
  return <div className="grid min-h-48 place-items-center border border-dashed border-border px-5 text-center"><p className="inline-flex items-center gap-2 text-xs text-muted-foreground"><LoaderCircle className="animate-spin" size={15} />{t("chat.chatWorkflowPanel.loadingTasksForThisSession")}</p></div>;
}

function FailedWorkflow({ onRetry }: { onRetry: () => void }) {
  const { t } = useI18n();
  return <div className="grid min-h-48 place-items-center border border-destructive/30 bg-destructive/5 px-5 text-center" role="alert"><div className="grid gap-3"><p className="text-xs leading-5 text-destructive">{t("chat.chatWorkflowPanel.theCurrentSessionReadFailedAndThe")}</p><Button type="button" size="sm" variant="outline" className="justify-self-center" onClick={onRetry}>{t("chat.chatWorkflowPanel.reloadSession")}</Button></div></div>;
}

function WorkflowProposalCard({ proposal, task, loading, tasksFailed, deciding, decisionFailed, onApprove, onReject, onRetryTasks, onOpenTask, selected, onSelectTask, onFocusQuestion }: {
  proposal: WorkflowProposal;
  task?: TaskSnapshot;
  loading: boolean;
  tasksFailed: boolean;
  deciding: boolean;
  decisionFailed: boolean;
  onApprove: () => void;
  onReject: () => void;
  onRetryTasks: () => void;
  onOpenTask: () => void;
  selected: boolean;
  onSelectTask: () => void;
  onFocusQuestion: () => void;
}) {
  const { t } = useI18n();
  const plan = workflowPlan(proposal, t);
  const planDocuments = workflowPlanDocuments(proposal, t);
  const linked = proposal.result?.resourceKind === "task";
  const [planOpen, setPlanOpen] = useState(false);
  return <section className={cn("grid min-w-0 gap-3", !linked && "border border-border bg-background p-3")} aria-label={t("chat.chatWorkflowPanel.tasksPlan", { value1: proposal.summary })}>
    {!linked && <div className="grid min-w-0 gap-1"><strong className="break-words text-sm leading-5">{proposalTitle(proposal)}</strong><p className="break-words text-xs leading-5 text-muted-foreground">{proposal.summary}</p></div>}
    {linked && <LinkedTask task={task} loading={loading} failed={tasksFailed} onRetry={onRetryTasks} onOpen={onOpenTask} onSelect={onSelectTask} />}
    <DisclosureRoot open={planOpen} onOpenChange={setPlanOpen}>
      <DisclosureTrigger className={cn("flex w-full items-center justify-between text-left text-xs font-medium", linked ? "text-muted-foreground" : "text-foreground")}>{linked ? planOpen ? t("chat.chatWorkflowPanel.hideCreationPlan") : t("chat.chatWorkflowPanel.viewCreationPlan") : planOpen ? t("chat.chatWorkflowPanel.collapsePlan") : t("chat.chatWorkflowPanel.expandPlan")}<ArrowRight className={cn("transition-transform", planOpen && "rotate-90")} size={14} /></DisclosureTrigger>
      <DisclosureContent className="grid gap-3 pt-2"><ul className="grid gap-1 border-l border-border pl-3 text-xs leading-5 text-muted-foreground">{plan.map((item, index) => <li key={`${item}-${index}`}>{item}</li>)}</ul>{planDocuments.map((document, index) => <div className="border-t border-border pt-3" key={`${document.title}-${index}`}><p className="mb-2 text-xs font-medium">{document.title}</p><Suspense fallback={<p className="text-xs text-muted-foreground">{t("chat.chatWorkflowPanel.loadingPlanPreview")}</p>}><ChatMarkdown content={document.content} /></Suspense></div>)}</DisclosureContent>
    </DisclosureRoot>
    {proposal.status === "pending" && <ProposalStart deciding={deciding} failed={decisionFailed} onApprove={onApprove} onReject={onReject} />}
    {proposal.status === "approved" && <ProposalApproved deciding={deciding} failed={decisionFailed} onApprove={onApprove} />}
    {selected && task && <TaskExecutionOverview task={task} onFocusQuestion={onFocusQuestion} />}
    {proposal.status === "rejected" && <p className="text-xs text-muted-foreground">{t("chat.chatWorkflowPanel.thePlanHasBeenRejected")}</p>}
  </section>;
}

function ProposalStart({ deciding, failed, onApprove, onReject }: { deciding: boolean; failed: boolean; onApprove: () => void; onReject: () => void }) {
  const { t } = useI18n();
  return <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3"><span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"><Clock3 size={14} />{t("chat.chatWorkflowPanel.planAwaitingLaunch")}</span><div className="flex flex-wrap gap-2"><Button type="button" size="sm" variant="outline" disabled={deciding} onClick={onReject}>{t("chat.chatWorkflowPanel.cancelPlan")}</Button><Button type="button" size="sm" disabled={deciding} onClick={onApprove}>{deciding ? t("chat.chatWorkflowPanel.starting") : failed ? t("chat.chatWorkflowPanel.retryExecution") : t("chat.chatWorkflowPanel.startExecution")}</Button></div></div>;
}

function ProposalApproved({ deciding, failed, onApprove }: { deciding: boolean; failed: boolean; onApprove: () => void }) {
  const { t } = useI18n();
  return <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3"><span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"><LoaderCircle className={cn("animate-spin", failed && "text-destructive")} size={14} />{failed ? t("chat.chatWorkflowPanel.theStartupRequestFailedYouCanTry") : t("chat.chatWorkflowPanel.startingRetryAvailable")}</span><Button type="button" size="sm" variant="outline" disabled={deciding} onClick={onApprove}>{deciding ? t("chat.chatWorkflowPanel.retrying") : t("chat.chatWorkflowPanel.retryStartup")}</Button></div>;
}

function LinkedTask({ task, loading, failed, onRetry, onOpen, onSelect }: { task?: TaskSnapshot; loading: boolean; failed: boolean; onRetry: () => void; onOpen: () => void; onSelect: () => void }) {
  const { t } = useI18n();
  if (loading) return <p className="inline-flex items-center gap-1.5 border-t border-border pt-3 text-xs text-muted-foreground"><LoaderCircle className="animate-spin" size={14} />{t("chat.chatWorkflowPanel.loadingAssociatedTasks")}</p>;
  if (failed) return <div className="flex items-center justify-between gap-2 border-t border-border pt-3 text-xs text-destructive" role="alert"><span>{t("chat.chatWorkflowPanel.failedToReadAssociatedTasks")}</span><Button type="button" variant="outline" size="sm" onClick={onRetry}>{t("chat.chatWorkflowPanel.retry")}</Button></div>;
  if (!task) return <p className="inline-flex items-center gap-1.5 border-t border-border pt-3 text-xs text-muted-foreground"><Clock3 size={14} />{t("chat.chatWorkflowPanel.theTaskHasBeenCreatedWaitingFor")}</p>;
  return <WorkflowTaskCard task={task} onSelect={onSelect} onOpenTask={onOpen} />;
}

/** 输入已确认的 Task 快照，输出会话中的紧凑卡片；点击概览不改变 Chat 路由。 */
export function WorkflowTaskCard({ task, onSelect, onOpenTask }: { task: TaskSnapshot; onSelect: () => void; onOpenTask: () => void }) {
  const { t } = useI18n();
  const questions = useTaskQuestions(task);
  const orderedNodes = stageDisplayOrder(task.worknodes);
  const waiting = waitingWorkNodeIds(task, questions);
  const awaiting = awaitingAnswerDelivery(task, questions, t);
  const completed = orderedNodes.filter((worknode) => worknode.status === "completed").length;
  const running = orderedNodes.filter((worknode) => worknode.status === "running" && !waiting.has(worknode.id) && !awaiting.has(worknode.id));
  const failedNode = orderedNodes.find((worknode) => worknode.status === "failed");
  const StatusIcon = waiting.size || awaiting.size ? Clock3 : task.status === "completed" ? CheckCircle2 : task.status === "failed" || task.status === "canceled" ? XCircle : CircleDot;
  const label = waiting.size ? t("chat.chatWorkflowPanel.awaitingAnswer") : awaiting.size ? [...awaiting.values()][0] : statusLabels(t)[task.status];
  return <article className="grid h-23.5 w-full max-w-144 min-w-0 grid-rows-[32px_20px_4px] gap-1.5 rounded-xl border border-border bg-background px-3 py-2" aria-label={t("chat.interface.namedTask", { name: task.title })}>
    <div className="flex min-w-0 items-center gap-2"><Button type="button" variant="ghost" size="sm" className="h-8 min-w-0 flex-1 justify-start px-1" onClick={onSelect}><Workflow size={15} className="shrink-0" /><span className="truncate font-medium">{task.title}</span></Button><span className="shrink-0 text-2xs text-muted-foreground"><StatusIcon className="mr-1 inline-block size-3" />{label}</span><Button type="button" variant="ghost" size="sm" className="h-7 shrink-0 px-1.5 text-2xs" onClick={onOpenTask}>{t("chat.chatWorkflowPanel.tasks")}<ArrowRight size={12} /></Button></div>
    <p className="min-w-0 truncate px-1 text-2xs leading-5 text-muted-foreground">{failedNode ? t("chat.chatWorkflowPanel.failed_223e10", { value1: failedNode.title }) : waiting.size ? t("chat.chatWorkflowPanel.awaitingAnswers", { value1: waiting.size, value2: running.length ? t("chat.chatWorkflowPanel.continuesToRun", { value1: running.length }) : "" }) : awaiting.size ? t("chat.chatWorkflowPanel.answersSaved", { value1: awaiting.size, value2: running.length ? t("chat.chatWorkflowPanel.continuesToRun", { value1: running.length }) : "" , count: awaiting.size }) : running.length ? t("chat.chatWorkflowPanel.currentExecution", { value1: running.map((node) => node.title).join("、") }) : task.creation?.failure ? formatTranslatedError(t, task.creation.failure, "chat.interface.taskPreparationFailed") : `WorkNode ${completed}/${task.worknodes.length}`}<span className="float-right ml-2 tabular-nums">{completed}/{task.worknodes.length}</span></p>
    <div className="flex gap-1 px-1" role="img" aria-label={t("chat.chatWorkflowPanel.worknodesCompletedOutOfTotal", { value1: completed, value2: task.worknodes.length , count: completed })}>{orderedNodes.map((node) => <span key={node.id} title={node.title} className={cn("h-1 min-w-0 flex-1 rounded-full", node.status === "completed" ? "bg-success" : node.status === "failed" ? "bg-destructive" : waiting.has(node.id) || awaiting.has(node.id) ? "bg-warning" : node.status === "running" ? "bg-foreground" : "bg-muted")} />)}</div>
  </article>;
}

function TaskExecutionOverview({ task, onFocusQuestion }: { task: TaskSnapshot; onFocusQuestion: () => void }) {
  const { t } = useI18n();
  const questions = useTaskQuestions(task);
  const orderedNodes = stageDisplayOrder(task.worknodes);
  const waiting = waitingWorkNodeIds(task, questions);
  const awaiting = awaitingAnswerDelivery(task, questions, t);
  const pending = questions.filter((question) => question.state === "pending" && waiting.has(question.taskScope.workNodeId));
  const running = orderedNodes.filter((node) => node.status === "running" && !waiting.has(node.id) && !awaiting.has(node.id));
  const completed = orderedNodes.filter((node) => node.status === "completed").length;
  return <div className="grid min-w-0 gap-4 border-t border-border pt-3" aria-label={t("chat.chatWorkflowPanel.executionOverview", { value1: task.title })}>
    {task.pendingApproval && <p className="rounded-lg border border-warning bg-warning-soft p-2 text-xs">{t("chat.chatWorkflowPanel.toBeConfirmed", { value1: task.worknodes.find((node) => node.id === task.pendingApproval?.workNodeId)?.title ?? task.pendingApproval.workNodeId })}</p>}
    {pending.length > 0 && <section className="grid gap-2 rounded-lg border border-warning bg-warning-soft p-3" aria-label={t("chat.chatWorkflowPanel.needAnswer_688e00")}><h3 className="text-xs font-semibold">{t("chat.chatWorkflowPanel.needAnswer", { value1: pending.length })}</h3><p className="truncate text-xs">{pending[0]?.message}</p><Button type="button" size="sm" className="justify-self-start" onClick={onFocusQuestion}>{t("chat.chatWorkflowPanel.answerInConversation")}<ArrowRight size={12} /></Button></section>}
    {awaiting.size > 0 && <p className="text-xs text-muted-foreground">{t("chat.chatWorkflowPanel.theAnswerHasBeenSavedAndIs")}</p>}
    <section aria-label={t("chat.chatWorkflowPanel.currentExecution_2a0f2f")}><h3 className="mb-2 text-xs font-medium">{t("chat.chatWorkflowPanel.currentExecution_2a0f2f")}</h3>{running.length ? <ul className="grid gap-1 text-xs">{running.map((node) => <li key={node.id} className="break-words">{node.title}</li>)}</ul> : <p className="text-xs text-muted-foreground">{t("chat.chatWorkflowPanel.thereAreCurrentlyNoRunningWorkNodes")}</p>}</section>
    <section aria-label={t("chat.chatWorkflowPanel.overallProgress")} className="min-w-0"><div className="mb-2 flex justify-between text-xs"><h3 className="font-medium">{t("chat.chatWorkflowPanel.overallProgress")}</h3><span className="text-muted-foreground">{completed}/{task.worknodes.length}</span></div><WorkNodeProgressDAG worknodes={task.worknodes} waiting={waiting} awaiting={awaiting} /></section>
  </div>;
}

function useTaskQuestions(task: TaskSnapshot): TaskUserQuestion[] {
  const queryClient = useQueryClient();
  return useQuery({ queryKey: taskQuestionsKey(task.workspaceId, task.taskId), queryFn: () => loadTaskQuestions(queryClient, task.workspaceId, task.taskId), enabled: false, initialData: task.questions ?? [] }).data ?? [];
}

function waitingWorkNodeIds(task: TaskSnapshot, questions: TaskUserQuestion[]): Set<string> {
  return new Set(questions.flatMap((question) => {
    const scope = question.taskScope;
    const node = task.worknodes.find((item) => item.id === scope?.workNodeId);
    return question.workspaceId === task.workspaceId && scope?.taskId === task.taskId && task.executionGeneration === scope.executionGeneration && node && scope.attempt === (node.attempt ?? 1) && question.state === "pending" && question.waitState === "waiting" ? [scope.workNodeId] : [];
  }));
}

function awaitingAnswerDelivery(task: TaskSnapshot, questions: TaskUserQuestion[], t: Translator = fallbackTranslator): Map<string, string> {
  const result = new Map<string, string>();
  for (const question of questions) {
    const scope = question.taskScope;
    const node = task.worknodes.find((item) => item.id === scope?.workNodeId);
    if (question.workspaceId !== task.workspaceId || scope?.taskId !== task.taskId || scope.executionGeneration !== task.executionGeneration || !node || scope.attempt !== (node.attempt ?? 1) || question.state !== "answered" || question.waitState !== "waiting") continue;
    if (question.deliveryState !== "accepted") result.set(scope.workNodeId, t("chat.chatWorkflowPanel.toBeReceived"));
  }
  return result;
}

function proposalTitle(proposal: WorkflowProposal) {
  const payload = proposal.payload as Record<string, unknown>;
  return typeof payload.title === "string" && payload.title.trim() ? payload.title : proposal.summary;
}

function workflowPlan(proposal: WorkflowProposal, t: Translator = fallbackTranslator): string[] {
  const payload = proposal.payload as Record<string, unknown>;
  const entries = planEntries(payload.planPreview ?? payload.plan ?? payload.steps ?? payload.workItems);
  if (entries.length) return entries;
  const details = [
    typeof payload.repository === "string" && payload.repository ? t("chat.chatWorkflowPanel.repository", { value1: payload.repository }) : "",
    typeof payload.baseBranch === "string" && payload.baseBranch ? t("chat.chatWorkflowPanel.baseBranch", { value1: payload.baseBranch }) : "",
    workflowDocuments(payload).length ? t("chat.chatWorkflowPanel.associatedDocuments", { value1: workflowDocuments(payload).length }) : "",
  ].filter(Boolean);
  return details.length ? details : [proposal.summary];
}

function workflowPlanDocuments(proposal: WorkflowProposal, t: Translator = fallbackTranslator): Array<{ title: string; content: string }> {
  return workflowDocuments(proposal.payload as Record<string, unknown>)
    .flatMap((document) => {
      const title = typeof document.title === "string" ? document.title : t("chat.chatWorkflowPanel.planPreview");
      return typeof document.content === "string" && document.content.trim() ? [{ title, content: document.content }] : [];
    });
}

function workflowDocuments(payload: Record<string, unknown>): Array<Record<string, unknown>> {
  const documents = payload.Documents ?? payload.documents;
  return Array.isArray(documents) ? documents.filter((document): document is Record<string, unknown> => Boolean(document) && typeof document === "object") : [];
}

function planEntries(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((entry) => {
    if (typeof entry === "string" && entry.trim()) return [entry];
    if (entry && typeof entry === "object") {
      const record = entry as Record<string, unknown>;
      for (const key of ["title", "summary", "content", "description", "name"]) {
        if (typeof record[key] === "string" && record[key].trim()) return [record[key]];
      }
    }
    return [];
  });
}

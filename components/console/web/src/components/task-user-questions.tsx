import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "./console-state-provider";
import { formatTranslatedError, LocalizedError } from "../lib/i18n-errors";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useI18n } from "./use-i18n";
import { useEffect, useRef } from "react";
import { AlertTriangle } from "lucide-react";
import { AgentUserQuestionCard, type AgentUserQuestion } from "./agent-user-question-card";
import { Button } from "./ui/button";
import { HTTPClientError, respondTaskQuestion } from "../lib/http-api";
import { createRequestId } from "../lib/request-id";
import { loadTaskQuestions, mergeQuestions, taskQuestionsKey } from "../lib/task-questions";
import type { TaskSnapshot, TaskUserQuestion } from "../lib/types";

export { loadTaskQuestions, taskQuestionsKey };
const taskQuestionDraftKey = (workspaceId: string, taskId: string, questionId: string) => [...taskQuestionsKey(workspaceId, taskId), questionId, "draft"] as const;

/** 同一 Task 的 Chat 与 Tasks 共用查询键；问题身份由服务端 taskScope 确认，提交失败保留草稿。 */
export function TaskUserQuestions({ workspaceId, taskId, snapshotQuestions, worknodes, active = true, onOpenWorkNode, onResponded }: {
  workspaceId: string;
  taskId: string;
  snapshotQuestions?: TaskUserQuestion[];
  worknodes?: TaskSnapshot["worknodes"];
  active?: boolean;
  onOpenWorkNode: (workNodeId: string) => void;
  onResponded?: () => void;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  useEffect(() => {
    if (!snapshotQuestions?.length) return;
    queryClient.setQueryData<TaskUserQuestion[]>(taskQuestionsKey(workspaceId, taskId), (current) => {
      const byId = new Map((current ?? []).map((question) => [question.id, question]));
      for (const question of snapshotQuestions) {
        const old = byId.get(question.id);
        if (!old || question.revision > old.revision) byId.set(question.id, question);
      }
      return [...byId.values()];
    });
  }, [queryClient, workspaceId, taskId, snapshotQuestions]);
  const questions = useQuery({
    queryKey: taskQuestionsKey(workspaceId, taskId),
    queryFn: () => loadTaskQuestions(queryClient, workspaceId, taskId),
    initialData: snapshotQuestions,
    staleTime: active ? 2_000 : 30_000,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: () => active }),
    retry: false,
  });
  if (questions.isPending) return <p className="px-3 py-2 text-xs text-muted-foreground">{t("task.taskUserQuestions.loadingPendingQuestions")}</p>;
  if (questions.isError && !questions.data) return <div role="alert" className="flex items-center gap-2 px-3 py-2 text-xs text-destructive"><AlertTriangle size={14} />{t("task.taskUserQuestions.unableToLoadPendingQuestions")}<Button type="button" size="sm" variant="ghost" onClick={() => void questions.refetch()}>{t("task.taskUserQuestions.retry")}</Button></div>;
  const records = questions.data ?? [];
  if (!records.length && !questions.isError) return null;
  return <section className="grid min-w-0 gap-2" aria-label={t("task.taskUserQuestions.pendingTaskQuestions")}>
    {questions.isError && <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground" role="status">{t("task.taskUserQuestions.unableToRefreshQuestionsShowingThePrevious")}<Button type="button" size="sm" variant="ghost" onClick={() => void questions.refetch()}>{t("task.taskUserQuestions.retry")}</Button></div>}
    {records.map((record) => <TaskQuestionEntry key={record.id} workspaceId={workspaceId} taskId={taskId} record={record} workNodeTitle={worknodes?.find((node) => node.id === record.taskScope?.workNodeId)?.title ?? record.taskScope?.workNodeId ?? "WorkNode"} onOpenWorkNode={onOpenWorkNode} onResponded={onResponded} />)}
  </section>;
}

function TaskQuestionEntry({ workspaceId, taskId, record, workNodeTitle, onOpenWorkNode, onResponded }: { workspaceId: string; taskId: string; record: TaskUserQuestion; workNodeTitle: string; onOpenWorkNode: (workNodeId: string) => void; onResponded?: () => void }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const retryKeys = useRef(new Map<string, string>());
  const draftKey = taskQuestionDraftKey(workspaceId, taskId, record.id);
  const draft = useQuery({ queryKey: draftKey, queryFn: async () => record.answers ?? {}, initialData: record.answers ?? {}, enabled: false });
  const owned = record.workspaceId === workspaceId && record.taskScope?.taskId === taskId && Boolean(record.taskScope.workNodeId) && record.taskScope.attempt > 0 && record.taskScope.executionGeneration > 0;
  const response = useMutation({
    mutationFn: ({ input, idempotencyKey }: { input: { questionId: string; expectedRevision: number; action: "accept" | "decline" | "cancel"; answers?: Record<string, unknown> }; idempotencyKey: string }) => {
      if (!owned) throw new LocalizedError("task.taskUserQuestions.thisQuestionHasNoWorknodeAssociatedWith");
      return respondTaskQuestion({ workspaceId, taskId, ...input, workNodeId: record.taskScope.workNodeId, attempt: record.taskScope.attempt, expectedExecutionGeneration: record.taskScope.executionGeneration, idempotencyKey });
    },
    onSuccess: (updated) => {
      queryClient.setQueryData<TaskUserQuestion[]>(taskQuestionsKey(workspaceId, taskId), (current) => mergeQuestions(current, [updated]));
      retryKeys.current.clear();
      void queryClient.invalidateQueries({ queryKey: taskQuestionsKey(workspaceId, taskId), exact: true });
      void queryClient.invalidateQueries({ queryKey: ["tasks", workspaceId] });
      onResponded?.();
    },
    onError: () => void queryClient.invalidateQueries({ queryKey: taskQuestionsKey(workspaceId, taskId), exact: true }),
  });
  const question: AgentUserQuestion = { id: record.id, revision: record.revision, message: record.message, schema: record.schema as AgentUserQuestion["schema"], status: record.state, answers: record.answers, source: { memberId: record.memberId, workNodeTitle }, wait: { status: record.waitState, reason: record.waitReason }, delivery: { status: record.deliveryState } };
  const error = !owned ? t("task.taskUserQuestions.thisQuestionHasNoWorknodeAssociatedWith2") : response.isError ? response.error instanceof HTTPClientError && response.error.status === 409 ? t("task.taskUserQuestions.theQuestionStatusChangedReviewTheLatest") : formatTranslatedError(t, response.error, "task.taskUserQuestions.submissionFailedYourDraftIsPreservedTry") : undefined;
  return <div className="min-w-0"><AgentUserQuestionCard question={question} draft={draft.data} onDraftChange={(answers) => queryClient.setQueryData(draftKey, answers)} pending={response.isPending || !owned} error={error} onRespond={(input) => {
    const signature = JSON.stringify({ taskId, questionId: record.id, revision: record.revision, input });
    const idempotencyKey = retryKeys.current.get(signature) ?? createRequestId();
    retryKeys.current.set(signature, idempotencyKey);
    response.mutate({ input, idempotencyKey });
  }} onOpenWorkNode={owned ? () => onOpenWorkNode(record.taskScope.workNodeId) : undefined} /></div>;
}

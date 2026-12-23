import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { useEffect, useMemo, useRef, useState } from "react";
import { Check, ChevronUp, CircleDot, ListChecks, X } from "lucide-react";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { Textarea } from "./ui/textarea";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";
import { cn } from "../lib/utils";

type PlanEntry = {
  content: string;
  priority: "high" | "medium" | "low";
  status: "pending" | "in_progress" | "completed";
};

type RequestedQuestion = {
  id: string;
  message: string;
  options?: string[];
};

export type ChatQuestionResponse = {
  turnId: string;
  questionId: string;
  action: "accept" | "decline" | "cancel";
  answer?: string;
};

export function ChatNativeInteractions({
  events,
  turns,
  running,
  pending,
  error,
  onRespond,
}: {
  events: ChatConversationEvent[];
  turns: ChatConversationTurn[];
  running: boolean;
  pending: boolean;
  error?: string;
  onRespond: (response: ChatQuestionResponse) => void;
}) {
  const { t } = useI18n();
  const projection = useMemo(() => projectNativeInteractions(events, turns), [events, turns]);
  const [draft, setDraft] = useState("");

  useEffect(() => {
    setDraft("");
  }, [projection.question?.turnId, projection.question?.value.id]);

  if (!projection.question) return null;
  const question = projection.question;
  const questionTurn = question ? turns.find((turn) => turn.id === question.turnId) : undefined;
  const responseAvailable = Boolean(question && questionTurn?.status === "succeeded" && !running && !pending);

  return (
    <section className="mb-5 grid gap-3" aria-label={t("chat.chatNativeInteractions.assistantNativeInteractions")}>
      {question && (
        <section className="rounded-xl border border-border bg-surface-subtle p-3.5" aria-labelledby="agent-question-title">
          <header className="flex items-center gap-2">
            <CircleDot className="text-console-secondary" size={16} aria-hidden="true" />
            <h2 className="text-sm font-semibold" id="agent-question-title">{t("chat.chatNativeInteractions.agentNeedsYouToProvideAdditionalInformation")}</h2>
          </header>
          <p className="mt-2 whitespace-pre-wrap break-words [overflow-wrap:anywhere] text-sm leading-6 text-console-secondary">{question.value.message}</p>
          <p className="mt-1.5 text-xs leading-5 text-muted-foreground">{t("chat.chatNativeInteractions.pleaseChooseASuggestedAnswerOrEnter")}</p>
          {question.value.options?.length ? (
            <div className="mt-3 flex flex-wrap gap-2" aria-label={t("chat.chatNativeInteractions.suggestedAnswer")}>
              {question.value.options.map((option) => (
                <Button className="h-auto min-h-8 max-w-full whitespace-normal break-words py-1.5 text-left [overflow-wrap:anywhere]" key={option} type="button" variant="outline" size="sm" disabled={!responseAvailable} onClick={() => setDraft(option)}>
                  {option}
                </Button>
              ))}
            </div>
          ) : null}
          <label className="mt-3 block text-xs font-medium text-console-secondary" htmlFor={`agent-question-${question.value.id}`}>{t("chat.chatNativeInteractions.yourAnswer")}</label>
          <Textarea
            id={`agent-question-${question.value.id}`}
            className="mt-1.5 min-h-20 w-full resize-y"
            value={draft}
            disabled={!responseAvailable}
            onChange={(event) => setDraft(event.target.value)}
            placeholder={t("chat.chatNativeInteractions.enterEditableAnswer")}
          />
          {!responseAvailable && <p className="mt-2 text-xs text-muted-foreground">{pending ? t("chat.chatNativeInteractions.submittingYourResponse") : running ? t("chat.chatNativeInteractions.waitForTheAgentToCompleteThis") : t("chat.chatNativeInteractions.thisQuestionHasExpiredOrCannotBe")}</p>}
          {error && <p className="mt-2 text-xs text-destructive" role="alert">{error}</p>}
          <div className="mt-3 flex flex-wrap justify-end gap-2">
            <Button type="button" variant="ghost" size="sm" disabled={!responseAvailable} onClick={() => onRespond({ turnId: question.turnId, questionId: question.value.id, action: "cancel" })}><X size={14} />{t("chat.chatNativeInteractions.cancel")}</Button>
            <Button type="button" variant="outline" size="sm" disabled={!responseAvailable} onClick={() => onRespond({ turnId: question.turnId, questionId: question.value.id, action: "decline" })}>{t("chat.chatNativeInteractions.reject")}</Button>
            <Button type="button" size="sm" disabled={!responseAvailable || !draft.trim()} onClick={() => onRespond({ turnId: question.turnId, questionId: question.value.id, action: "accept", answer: draft.trim() })}><Check size={14} />{t("chat.chatNativeInteractions.submitAnswer")}</Button>
          </div>
        </section>
      )}
    </section>
  );
}

// 计划属于输入区；提问仍在消息流中，避免改变回应草稿的生命周期。
export function ChatPlanDock({ events, turns }: {
  events: ChatConversationEvent[];
  turns: ChatConversationTurn[];
}) {
  const { plan, planTurnId } = useMemo(() => projectNativeInteractions(events, turns), [events, turns]);
  return plan ? <NativePlan key={planTurnId} entries={plan} /> : null;
}

function NativePlan({ entries }: { entries: PlanEntry[] }) {
  const { t } = useI18n();
  const completed = entries.filter((entry) => entry.status === "completed").length;
  const complete = completed === entries.length;
  const current = entries.find((entry) => entry.status === "in_progress") ?? entries.find((entry) => entry.status === "pending");
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const stepsRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (complete) {
      // 自动收起时，把列表内的键盘焦点交还给仍然可见的入口。
      if (stepsRef.current?.contains(document.activeElement)) triggerRef.current?.focus();
      setOpen(false);
    }
  }, [complete]);

  return (
    <DisclosureRoot open={open} onOpenChange={setOpen} className="mb-2 min-w-0 overflow-hidden rounded-xl border border-console-separator-soft bg-surface-raised" data-slot="chat-plan-dock">
      <section aria-label={t("chat.chatNativeInteractions.currentExecutionPlan")}>
        <DisclosureContent>
          <div ref={stepsRef} className="max-h-[min(16rem,30dvh)] min-w-0 overflow-y-auto overscroll-contain border-b border-console-separator-soft p-2 outline-none focus-visible:ring-3 focus-visible:ring-inset focus-visible:ring-ring/30" role="region" aria-label={t("chat.chatNativeInteractions.planSteps")} tabIndex={0}>
            <NativePlanSteps entries={entries} />
          </div>
        </DisclosureContent>
        <DisclosureTrigger asChild>
          <Button ref={triggerRef} type="button" variant="ghost" className="h-11 w-full justify-start gap-2 rounded-none px-3 text-xs ring-inset" aria-label={t("chat.chatNativeInteractions.executionPlanCompleted", { value1: open ? t("chat.chatNativeInteractions.collapse") : t("chat.chatNativeInteractions.expand"), value2: completed, value3: entries.length })}>
            {complete ? <Check className="shrink-0" size={15} aria-hidden="true" /> : <ListChecks className="shrink-0" size={15} aria-hidden="true" />}
            <span className="shrink-0 font-medium">{complete ? t("chat.chatNativeInteractions.completed") : t("chat.chatNativeInteractions.executionPlan")}</span>
            <span className="shrink-0 font-normal tabular-nums text-muted-foreground">{completed} / {entries.length}</span>
            {current && <span className="min-w-0 flex-1 truncate text-left font-normal text-muted-foreground" title={current.content}>{planStatusLabel(current.status, t)} · {current.content}</span>}
            <ChevronUp className={cn("ml-auto size-4 shrink-0 text-muted-foreground transition-transform motion-reduce:transition-none", open && "rotate-180")} aria-hidden="true" />
          </Button>
        </DisclosureTrigger>
        <div className="sr-only" role="progressbar" aria-label={t("chat.chatNativeInteractions.planCompletionProgress")} aria-valuemin={0} aria-valuemax={entries.length} aria-valuenow={completed} />
      </section>
    </DisclosureRoot>
  );
}

export function NativePlanSteps({ entries }: { entries: PlanEntry[] }) {
  const { t } = useI18n();
  return <ol className="grid min-w-0 gap-1">
    {entries.map((entry, index) => <li aria-current={entry.status === "in_progress" ? "step" : undefined} className={cn("grid min-w-0 grid-cols-[1.25rem_minmax(0,1fr)] items-start gap-x-2.5 rounded-lg px-2 py-2", entry.status === "in_progress" && "bg-surface-subtle")} key={`${index}-${entry.content}`}>
      <span aria-hidden="true" className={cn("mt-0.5 grid size-5 place-items-center rounded-full border border-border text-xs tabular-nums text-muted-foreground", entry.status === "in_progress" && "border-foreground bg-foreground text-background", entry.status === "completed" && "border-transparent")}>
        {entry.status === "completed" ? <Check size={15} /> : index + 1}
      </span>
      <span className="min-w-0">
        <span className={cn("block text-xs leading-5 text-foreground wrap-anywhere", entry.status === "in_progress" && "font-medium", entry.status === "completed" && "text-muted-foreground")}>{entry.content}</span>
        <small className="mt-0.5 block text-xs leading-4 text-muted-foreground">{planStatusLabel(entry.status, t)} · {priorityLabel(entry.priority, t)}</small>
      </span>
    </li>)}
  </ol>;
}

export function projectNativeInteractions(events: ChatConversationEvent[], turns: ChatConversationTurn[]) {
  const sorted = [...events].sort((left, right) => left.cursor - right.cursor);
  // 排队的后续输入不应遮住仍在运行的 ACP 计划；运行结束后才以最新 Turn 恢复常规选择。
  const planTurnId = turns.find((turn) => turn.status === "running")?.id ?? turns.at(-1)?.id;
  const planEvent = planTurnId ? [...sorted].reverse().find((event) => event.turnId === planTurnId && (event.type === "plan.updated" && isPlanEntries(event.data) || event.type === "agent.acp" && isACPPlanEvent(event.data))) : undefined;
  const requested = [...sorted].reverse().find((event) => event.type === "question.requested" && isRequestedQuestion(event.data));
  const question = requested && !questionExpired(requested, sorted, turns) ? { turnId: requested.turnId, value: requested.data as RequestedQuestion } : undefined;
  const plan = planEvent ? planEntries(planEvent.data) : undefined;
  return { plan: plan?.length ? plan : undefined, planTurnId, question };
}

function planEntries(value: unknown): PlanEntry[] | undefined {
  if (isPlanEntries(value)) return value.entries;
  return isACPPlanEvent(value) ? value.data.entries : undefined;
}

function isACPPlanEvent(value: unknown): value is { kind: "plan"; data: { entries: PlanEntry[] } } {
  if (!value || typeof value !== "object") return false;
  const event = value as { kind?: unknown; data?: unknown };
  return event.kind === "plan" && isPlanEntries(event.data);
}

function questionExpired(question: ChatConversationEvent, events: ChatConversationEvent[], turns: ChatConversationTurn[]) {
  const questionTurnIndex = turns.findIndex((turn) => turn.id === question.turnId);
  if (questionTurnIndex >= 0 && turns.slice(questionTurnIndex + 1).length > 0) return true;
  return events.some((event) => event.cursor > question.cursor && event.type === "turn.accepted" && (event.turnId !== question.turnId || isRecordedResponse(event.data, question.turnId, (question.data as RequestedQuestion).id)));
}

function isRecordedResponse(value: unknown, turnId: string, questionId: string) {
  if (!value || typeof value !== "object") return false;
  const response = (value as { questionResponse?: unknown }).questionResponse;
  return Boolean(response && typeof response === "object" && (response as { turnId?: unknown; questionId?: unknown }).turnId === turnId && (response as { questionId?: unknown }).questionId === questionId);
}

function isPlanEntries(value: unknown): value is { entries: PlanEntry[] } {
  if (!value || typeof value !== "object" || !Array.isArray((value as { entries?: unknown }).entries)) return false;
  return (value as { entries: unknown[] }).entries.every((entry) =>
    Boolean(entry && typeof entry === "object" && typeof (entry as PlanEntry).content === "string" && ["high", "medium", "low"].includes((entry as PlanEntry).priority) && ["pending", "in_progress", "completed"].includes((entry as PlanEntry).status)),
  );
}

function isRequestedQuestion(value: unknown): value is RequestedQuestion {
  if (!value || typeof value !== "object") return false;
  const question = value as RequestedQuestion;
  return typeof question.id === "string" && typeof question.message === "string" && (question.options === undefined || (Array.isArray(question.options) && question.options.every((option) => typeof option === "string")));
}

function priorityLabel(priority: PlanEntry["priority"], t: Translator = fallbackTranslator) { return priority === "high" ? t("chat.chatNativeInteractions.highPriority") : priority === "medium" ? t("chat.chatNativeInteractions.mediumPriority") : t("chat.chatNativeInteractions.lowPriority"); }
function planStatusLabel(status: PlanEntry["status"], t: Translator = fallbackTranslator) { return status === "completed" ? t("chat.chatNativeInteractions.completed") : status === "in_progress" ? t("chat.chatNativeInteractions.inProgress") : t("chat.chatNativeInteractions.pending"); }

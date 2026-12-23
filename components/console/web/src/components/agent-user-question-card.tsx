import type { MessageKey } from "../lib/i18n";
import { useI18n } from "./use-i18n";
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { ArrowUpRight, ChevronDown, CircleHelp, Send } from "lucide-react";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import type { QuestionFieldDefinition as Field } from "./agent-user-question-field";
import { GenerativeUiErrorBoundary } from "./assistant-ui/generative-ui/fallback";
import { QuestionInputFields } from "./question-input-fields";

const A2uiQuestionSurface = lazy(() => import("./assistant-ui/a2ui").then(module => ({ default: module.A2uiQuestionSurface })));

type Schema = { type?: string; properties?: Record<string, Field>; required?: string[] };
export type AgentUserQuestion = { id: string; revision: number; message: string; schema: Schema; status: "pending" | "answered" | "declined" | "cancelled" | "timed_out"; answers?: Record<string, unknown>; source: { turnId?: string; memberId?: string; agentId?: string; toolName?: string; workNodeTitle?: string }; wait?: { status: "waiting" | "returned" | "interrupted"; reason?: string }; delivery?: { status: "pending" | "accepted" | "uncertain"; reason?: string } };

export function AgentUserQuestionCard({ question, pending, error, draft, declineLabel, summaryPreview, onDraftChange, onRespond, onDeliver, onOpenWorkNode, a2uiScopeKey }: { a2uiScopeKey?: string; question: AgentUserQuestion; pending?: boolean; error?: string; draft?: Record<string, unknown>; declineLabel?: string; summaryPreview?: string; onDraftChange?: (answers: Record<string, unknown>) => void; onRespond: (input: { questionId: string; expectedRevision: number; action: "accept" | "decline" | "cancel"; answers?: Record<string, unknown> }) => void; onDeliver?: (input: { questionId: string; expectedRevision: number }) => void; onOpenWorkNode?: () => void }) {
  const { t } = useI18n();
  const fields = useMemo(() => Object.entries(question.schema.properties ?? {}), [question.schema.properties]);
  const [localAnswers, setLocalAnswers] = useState<Record<string, unknown>>(question.answers ?? {});
  const answers = question.status === "pending" ? draft ?? localAnswers : question.answers ?? localAnswers;
  const questionRoot = useRef<HTMLElement>(null);
  const updateAnswer = (name: string, value: unknown) => {
    const next = { ...answers, [name]: value };
    if (onDraftChange) onDraftChange(next);
    else setLocalAnswers(next);
    setErrors(current => {
      if (!current[name] && !current._form) return current;
      const nextErrors = { ...current };
      delete nextErrors[name];
      delete nextErrors._form;
      return nextErrors;
    });
  };
  const [errors, setErrors] = useState<Record<string, MessageKey>>({});
  const [expanded, setExpanded] = useState(false);
  const [validationTarget, setValidationTarget] = useState<{ name: string }>();
  useEffect(() => {
    const name = validationTarget?.name;
    if (!name) return;
    const field = [...(questionRoot.current?.querySelectorAll<HTMLElement>("[data-question-field]") ?? [])].find(node => node.dataset.questionField === name);
    field?.querySelector<HTMLElement>('input, textarea, [role="radio"], [role="checkbox"]')?.focus();
  }, [validationTarget]);
  const previous = useRef({ id: question.id, status: question.status });
  // 服务端轮询会产生新 answers 对象；待回答时只在切换问题时重置用户草稿。
  useEffect(() => {
    if (previous.current.id !== question.id || previous.current.status !== question.status) {
      setLocalAnswers(question.answers ?? {});
      setErrors({});
      previous.current = { id: question.id, status: question.status };
    }
  }, [question.id, question.status, question.answers]);
  useEffect(() => { setExpanded(false); }, [question.id, question.status]);
  const editable = question.status === "pending" && !pending;
  const source = question.source.workNodeTitle || question.source.memberId || question.source.agentId;
  const hasChoices = fields.some(([, field]) => Boolean(field.enum?.length || field.oneOf?.length || field.items?.enum?.length || field.items?.anyOf?.length));
  const isSupplement = ([name, field]: [string, Field]) => hasChoices && field.type === "string" && !field.enum?.length && !field.oneOf?.length && !question.schema.required?.includes(name);
  const primaryFields = fields.filter((entry) => !isSupplement(entry));
  const supplementFields = fields.filter(isSupplement);
  const compactChoice = primaryFields.length === 1 && (Boolean(primaryFields[0]?.[1].enum?.length || primaryFields[0]?.[1].oneOf?.length) || primaryFields[0]?.[1].type === "boolean");
  const submit = (submittedAnswers = answers) => {
    const answers = submittedAnswers;
    const invalid: Record<string, MessageKey> = {};
    for (const [name, field] of fields) {
      const value = answers[name];
      if (!["string", "number", "integer", "boolean", "array", undefined].includes(field.type)) { invalid[name] = "chat.agentUserQuestionCard.thisFieldTypeIsNotSupportedYet"; continue; }
      if (question.schema.required?.includes(name) && (value === undefined || value === "" || (Array.isArray(value) && !value.length))) invalid[name] = "chat.agentUserQuestionCard.thisItemIsRequired";
      if (typeof value === "number" && (!Number.isFinite(value) || (field.type === "integer" && !Number.isInteger(value)) || (field.minimum !== undefined && value < field.minimum) || (field.maximum !== undefined && value > field.maximum))) invalid[name] = "chat.agentUserQuestionCard.valueIsNotWithinTheAllowedRange";
      if (typeof value === "string") { const length = Array.from(value).length; let patternMatches = true; try { patternMatches = !field.pattern || new RegExp(field.pattern, "u").test(value); } catch { patternMatches = false; } if ((field.minLength !== undefined && length < field.minLength) || (field.maxLength !== undefined && length > field.maxLength) || !patternMatches) invalid[name] = "chat.agentUserQuestionCard.textDoesNotComplyWithFieldConstraints"; }
      if (Array.isArray(value) && ((field.minItems !== undefined && value.length < field.minItems) || (field.maxItems !== undefined && value.length > field.maxItems))) invalid[name] = "chat.agentUserQuestionCard.theNumberOfSelectionsDoesNotMeet";
    }
    if (new TextEncoder().encode(JSON.stringify(answers)).length > 16 * 1024) invalid._form = "chat.agentUserQuestionCard.theTotalLengthOfTheAnswerExceeds";
    setErrors(invalid);
    const firstInvalid = Object.keys(invalid)[0];
    if (firstInvalid) { setValidationTarget({ name: firstInvalid }); return; }
    onRespond({ questionId: question.id, expectedRevision: question.revision, action: "accept", answers });
  };
  if (question.status !== "pending") return <section className="mb-5 grid min-w-0 gap-2" aria-label={t("chat.agentUserQuestionCard.structuredAgentQuestion")}>
    <QuestionSummary question={question} answers={answers} expanded={expanded} summaryPreview={summaryPreview} onExpandedChange={setExpanded} onOpenWorkNode={onOpenWorkNode} />
    {question.wait?.status === "interrupted" ? <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground"><span>{t("chat.agentUserQuestionCard.theOriginalExecutionHasBeenInterruptedAnd")}</span>{onDeliver && question.delivery?.status !== "accepted" && <Button type="button" size="sm" disabled={pending} onClick={() => onDeliver({ questionId: question.id, expectedRevision: question.revision })}><Send size={14} />{t("chat.agentUserQuestionCard.deliveryResults")}</Button>}</div> : null}
    {question.wait?.status !== "interrupted" && question.delivery?.status === "pending" && <p className="text-xs text-muted-foreground">{t("chat.agentUserQuestionCard.savedAwaitingDelivery")}</p>}
    {question.wait?.status !== "interrupted" && question.delivery?.status === "uncertain" && <p className="text-xs text-muted-foreground">{t("chat.agentUserQuestionCard.savedDeliveryUnconfirmed")}</p>}
    {errors._form && <p role="alert" className="text-xs text-destructive">{errors._form && t(errors._form)}</p>}
    {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
  </section>;
  const fieldErrors = Object.fromEntries(Object.entries(errors).map(([name, key]) => [name, t(key)]));
  const respond = (action: "accept" | "decline" | "cancel", currentAnswers = answers) => {
    if (!editable) return;
    if (action === "accept") submit(currentAnswers);
    else onRespond({ questionId: question.id, expectedRevision: question.revision, action });
  };
  const legacyFields = <QuestionInputFields questionId={question.id} primary={primaryFields} supplement={supplementFields}
    answers={answers} disabled={!editable} compact={compactChoice} errors={fieldErrors} declineLabel={declineLabel} onChange={updateAnswer} onAction={respond} />;
  const surfaceFields = [...primaryFields.map(([name, field]) => ({ name, field, compact: compactChoice && !field.description })), ...supplementFields.map(([name, field]) => ({ name, field, supplement: true }))];
  const surfaceKey = JSON.stringify([a2uiScopeKey, question.id, question.schema]);
  return <section ref={questionRoot} className="mb-3 grid min-w-0" aria-label={t("chat.agentUserQuestionCard.structuredAgentQuestion")}>
    <section className="grid min-w-0 gap-2 rounded-xl border border-border bg-surface-subtle p-3" aria-labelledby={`question-${question.id}`}>
      <header className="flex min-w-0 items-center gap-2"><CircleHelp className="shrink-0 text-muted-foreground" size={15} aria-hidden="true" /><h2 id={`question-${question.id}`} className="min-w-0 truncate text-xs font-semibold">{source ? t("chat.agentUserQuestionCard.awaitingAnswer", { value1: source }) : t("chat.agentUserQuestionCard.agentQuestionAwaitingAnswer")}</h2>{onOpenWorkNode && <Button type="button" variant="ghost" size="sm" className="ml-auto h-6 shrink-0 px-1 text-xs" onClick={onOpenWorkNode}>WorkNode<ArrowUpRight size={12} /></Button>}</header>
      <p className="whitespace-pre-wrap break-words text-sm leading-5 text-foreground">{question.message}</p>
      {errors._form && <p role="alert" className="text-xs text-destructive">{t(errors._form)}</p>}
      {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
      {a2uiScopeKey ? <GenerativeUiErrorBoundary resetKey={surfaceKey} fallback={() => legacyFields}>
        <Suspense fallback={legacyFields}>
          <A2uiQuestionSurface scopeKey={a2uiScopeKey} questionId={question.id} fields={surfaceFields} answers={answers} disabled={!editable}
            errors={fieldErrors}
            labels={{ accept: t("chat.agentUserQuestionCard.submitAnswer"), decline: declineLabel ?? t("chat.agentUserQuestionCard.reject"), cancel: t("chat.agentUserQuestionCard.cancel") }}
            onChange={updateAnswer} onAction={respond} />
        </Suspense>
      </GenerativeUiErrorBoundary> : legacyFields}
    </section>
  </section>;
}

function QuestionSummary({ question, answers, expanded, summaryPreview, onExpandedChange, onOpenWorkNode }: { question: AgentUserQuestion; answers: Record<string, unknown>; expanded: boolean; summaryPreview?: string; onExpandedChange: (open: boolean) => void; onOpenWorkNode?: () => void }) {
  const { t } = useI18n();
  const status = question.status === "answered" ? t("chat.agentUserQuestionCard.answered") : question.status === "declined" ? t("chat.agentUserQuestionCard.rejected") : question.status === "timed_out" ? t("chat.agentUserQuestionCard.timedOut") : t("chat.agentUserQuestionCard.canceled");
  const hasPreview = Boolean(summaryPreview);
  return <DisclosureRoot open={expanded} onOpenChange={onExpandedChange} className="min-w-0">
    <DisclosureTrigger className={`flex h-8 max-w-full items-center gap-2 border border-border bg-surface-subtle px-3 text-left text-xs outline-none focus-visible:ring-3 focus-visible:ring-focus-soft ${hasPreview ? "w-full rounded-lg" : "w-fit rounded-full"}`}>
      <CircleHelp className="shrink-0 text-muted-foreground" size={14} aria-hidden="true" /><span className="shrink-0 font-medium text-foreground">{t("chat.agentUserQuestionCard.question", { value1: status })}</span>{hasPreview && !expanded && <span className="min-w-0 flex-1 truncate text-muted-foreground">{summaryPreview}</span>}<ChevronDown className={`ml-auto shrink-0 text-muted-foreground transition-transform ${expanded ? "rotate-180" : ""}`} size={14} aria-hidden="true" />
    </DisclosureTrigger>
    <DisclosureContent className="grid gap-2 border-t border-border px-3 py-2 text-sm text-muted-foreground">
      <p className="whitespace-pre-wrap break-words">{question.message}</p>
      {Object.keys(answers).length > 0 && <dl className="grid gap-1 text-xs">{Object.entries(answers).map(([name, value]) => <div className="flex min-w-0 gap-2" key={name}><dt className="shrink-0">{question.schema.properties?.[name]?.title ?? name}</dt><dd className="min-w-0 break-words">{displayAnswer(question.schema.properties?.[name], value)}</dd></div>)}</dl>}
      {onOpenWorkNode && <Button type="button" variant="ghost" size="sm" className="justify-self-start" onClick={onOpenWorkNode}>{t("chat.agentUserQuestionCard.viewWorkNode")}<ArrowUpRight size={13} /></Button>}
    </DisclosureContent>
  </DisclosureRoot>;
}

function displayAnswer(field: Field | undefined, value: unknown): string {
  const choiceLabel = (item: unknown) => field?.oneOf?.find((choice) => choice.const === item)?.title ?? field?.items?.anyOf?.find((choice) => choice.const === item)?.title ?? String(item);
  return Array.isArray(value) ? value.map(choiceLabel).join("、") : choiceLabel(value);
}

import { useMemo, useState } from "react";
import { AgentUserQuestionCard, type AgentUserQuestion } from "./agent-user-question-card";
import type { ChatQuestionResponse } from "./chat-native-interactions";
import { useI18n } from "./use-i18n";
import { visibleAssistantMessage } from "../lib/assistant-message-context";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";

type RequestedQuestion = {
  id: string;
  message: string;
  options?: string[];
};

type RecordedQuestionResponse = {
  turnId: string;
  questionId: string;
  action: "accept" | "decline" | "cancel";
  answer?: string;
};

export type ProjectedAssistantQuestion = {
  key: string;
  turnId: string;
  question: RequestedQuestion;
  status: "pending" | "answered" | "declined" | "cancelled";
  answer?: string;
};

function isRequestedQuestion(value: unknown): value is RequestedQuestion {
  if (!value || typeof value !== "object") return false;
  const question = value as RequestedQuestion;
  return typeof question.id === "string"
    && question.id.length > 0
    && typeof question.message === "string"
    && question.message.trim().length > 0
    && (question.options === undefined || (Array.isArray(question.options) && question.options.every((option) => typeof option === "string")));
}

function recordedResponseFor(value: unknown, turnId: string, questionId: string): RecordedQuestionResponse | undefined {
  if (!value || typeof value !== "object") return undefined;
  const response = (value as { questionResponse?: unknown }).questionResponse;
  if (!response || typeof response !== "object") return undefined;
  const candidate = response as Partial<RecordedQuestionResponse>;
  if (candidate.turnId !== turnId || candidate.questionId !== questionId) return undefined;
  if (candidate.action !== "accept" && candidate.action !== "decline" && candidate.action !== "cancel") return undefined;
  return {
    turnId,
    questionId,
    action: candidate.action,
    answer: typeof candidate.answer === "string" ? candidate.answer : undefined,
  };
}

export function assistantQuestionTurnIds(events: ChatConversationEvent[] | undefined): ReadonlySet<string> {
  if (!events?.length) return new Set();
  const ids = new Set<string>();
  for (const event of events) {
    if (event.type === "question.requested" && isRequestedQuestion(event.data)) {
      ids.add(event.turnId);
    }
  }
  return ids;
}

const QUESTION_ECHO_RE = /^(?:针对问题[“"][\s\S]*?[”"]，用户(?:回答：[\s\S]*|拒绝回答。|取消了本次提问。)|(?:回答：|Answer:\s*)[\s\S]*|我拒绝回答此问题。|I refuse to answer this question\.|我取消了此问题。|I canceled this question\.)$/;

/** 仅收敛由结构化提问卡片或服务端自动生成的复述回执，保留真实用户文本与任意测试占位输入。 */
export function isQuestionResponseEchoText(text: string): boolean {
  return QUESTION_ECHO_RE.test(visibleAssistantMessage(text).trim());
}

/**
 * 仅在原提问事件与对应 questionResponse 均在当前已加载事件窗口内时隐藏重复回执气泡，
 * 避免历史缺页时丢失用户作答上下文。
 */
export function assistantSettledQuestionResponseTurnIds(events: ChatConversationEvent[] | undefined): ReadonlySet<string> {
  if (!events?.length) return new Set();
  const sorted = [...events].sort((left, right) => left.cursor - right.cursor);
  const requested = sorted.filter((event) => event.type === "question.requested" && isRequestedQuestion(event.data));
  const ids = new Set<string>();
  for (const event of requested) {
    const data = event.data as RequestedQuestion;
    const responseEvent = sorted.find(
      (candidate) => candidate.cursor > event.cursor
        && candidate.type === "turn.accepted"
        && recordedResponseFor(candidate.data, event.turnId, data.id) !== undefined,
    );
    if (responseEvent) ids.add(responseEvent.turnId);
  }
  return ids;
}

export function assistantQuestionAnchorTime(
  events: ChatConversationEvent[] | undefined,
  turnId: string,
  turnCreatedAt?: string,
): number {
  let earliest: ChatConversationEvent | undefined;
  for (const event of events ?? []) {
    if (event.turnId !== turnId || event.type !== "question.requested" || !isRequestedQuestion(event.data)) continue;
    if (!earliest || event.cursor < earliest.cursor) earliest = event;
  }
  const eventTime = earliest ? Date.parse(earliest.occurredAt) : Number.NaN;
  if (Number.isFinite(eventTime)) return eventTime;
  return Date.parse(turnCreatedAt ?? "");
}

export function projectAssistantQuestions(
  events: ChatConversationEvent[],
  turns: ChatConversationTurn[],
): ProjectedAssistantQuestion[] {
  const sorted = [...events].sort((left, right) => left.cursor - right.cursor);
  const requested = sorted.filter((event) => event.type === "question.requested" && isRequestedQuestion(event.data));
  return requested.map((event, index) => {
    const data = event.data as RequestedQuestion;
    const responseEvent = sorted.find(
      (candidate) => candidate.cursor > event.cursor
        && candidate.type === "turn.accepted"
        && recordedResponseFor(candidate.data, event.turnId, data.id) !== undefined,
    );
    const recorded = responseEvent ? recordedResponseFor(responseEvent.data, event.turnId, data.id) : undefined;
    if (recorded) {
      return {
        key: `${event.turnId}:${data.id}:${event.cursor}`,
        turnId: event.turnId,
        question: data,
        status: recorded.action === "accept" ? "answered" : recorded.action === "decline" ? "declined" : "cancelled",
        answer: recorded.answer,
      };
    }
    const turnIndex = turns.findIndex((turn) => turn.id === event.turnId);
    const bypassed = index < requested.length - 1
      || (turnIndex >= 0 && turns.slice(turnIndex + 1).length > 0)
      || sorted.some((candidate) => candidate.cursor > event.cursor && candidate.type === "turn.accepted" && candidate.turnId !== event.turnId);
    return {
      key: `${event.turnId}:${data.id}:${event.cursor}`,
      turnId: event.turnId,
      question: data,
      status: bypassed ? "cancelled" : "pending",
    };
  });
}

type Translate = ReturnType<typeof useI18n>["t"];

function buildAssistantQuestion(item: ProjectedAssistantQuestion, t: Translate): AgentUserQuestion {
  const options = item.question.options ?? [];
  const settledSchema: AgentUserQuestion["schema"] = item.answer
    ? { type: "object", properties: { answer: { type: "string", title: t("chat.chatNativeInteractions.yourAnswer") } } }
    : { type: "object" };
  const pendingSchema: AgentUserQuestion["schema"] = options.length > 0
    ? {
        type: "object",
        properties: {
          selected: { type: "array", title: t("resourceCreation.selectApplicable"), items: { type: "string", enum: options } },
          custom: { type: "string", title: t("resourceCreation.customSupplement"), maxLength: 2000 },
        },
      }
    : {
        type: "object",
        required: ["answer"],
        properties: { answer: { type: "string", title: t("chat.chatNativeInteractions.yourAnswer"), minLength: 1, maxLength: 2000 } },
      };

  return {
    id: item.question.id,
    revision: 1,
    message: item.question.message,
    schema: item.status === "pending" ? pendingSchema : settledSchema,
    status: item.status,
    answers: item.status !== "pending" && item.answer ? { answer: item.answer } : undefined,
    source: { turnId: item.turnId },
  };
}

function resolveQuestionAnswer(
  item: ProjectedAssistantQuestion,
  answers: Record<string, unknown> | undefined,
  t: Translate,
): string | undefined {
  if ((item.question.options?.length ?? 0) > 0) {
    const selected = Array.isArray(answers?.selected)
      ? answers.selected.filter((entry): entry is string => typeof entry === "string" && entry.trim().length > 0)
      : [];
    const custom = typeof answers?.custom === "string" ? answers.custom.trim() : "";
    if (!selected.length && !custom) return undefined;
    return [
      selected.join(t("resourceCreation.answerSeparator")),
      custom ? `${t("resourceCreation.answerSupplementPrefix")}${custom}` : "",
    ].filter(Boolean).join(t("resourceCreation.answerSeparator"));
  }
  const answer = typeof answers?.answer === "string" ? answers.answer.trim() : "";
  return answer || undefined;
}

function AssistantQuestionCardItem({
  item,
  editable,
  pending,
  inlinePreview = false,
  draft,
  error,
  onDraftChange,
  onClearError,
  onValidationError,
  onRespond,
}: {
  item: ProjectedAssistantQuestion;
  editable: boolean;
  pending: boolean;
  inlinePreview?: boolean;
  draft?: Record<string, unknown>;
  error?: string;
  onDraftChange: (next: Record<string, unknown>) => void;
  onClearError: () => void;
  onValidationError: (message: string) => void;
  onRespond: (response: ChatQuestionResponse) => void;
}) {
  const { t } = useI18n();
  const question = useMemo(() => buildAssistantQuestion(item, t), [item, t]);
  const summaryPreview = inlinePreview && item.status !== "pending"
    ? (item.status === "answered" ? (item.answer || item.question.message) : item.question.message)
    : undefined;

  return (
    <AgentUserQuestionCard
      question={question}
      draft={item.status === "pending" ? draft : undefined}
      declineLabel={t("resourceCreation.skipAndDraft")}
      summaryPreview={summaryPreview}
      pending={pending || (item.status === "pending" && !editable)}
      error={item.status === "pending" ? error : undefined}
      onDraftChange={item.status === "pending" ? (next) => {
        onClearError();
        onDraftChange(next);
      } : undefined}
      onRespond={(input) => {
        if (!editable) return;
        if (input.action !== "accept") {
          onClearError();
          onRespond({ turnId: item.turnId, questionId: item.question.id, action: input.action });
          return;
        }
        const answer = resolveQuestionAnswer(item, input.answers, t);
        if (!answer) {
          onValidationError(t("resourceCreation.answerRequired"));
          return;
        }
        onClearError();
        onRespond({ turnId: item.turnId, questionId: item.question.id, action: "accept", answer });
      }}
    />
  );
}

export function AssistantCreationQuestions({
  events,
  turns,
  turnId,
  running,
  pending,
  readOnly = false,
  draftScope,
  drafts: externalDrafts,
  onDraftChange,
  error,
  onRespond,
}: {
  events: ChatConversationEvent[];
  turns: ChatConversationTurn[];
  turnId?: string;
  running: boolean;
  pending: boolean;
  readOnly?: boolean;
  draftScope?: string;
  drafts?: Record<string, Record<string, unknown>>;
  onDraftChange?: (scopedKey: string, next: Record<string, unknown>) => void;
  error?: string;
  onRespond: (response: ChatQuestionResponse) => void;
}) {
  const { t } = useI18n();
  const items = useMemo(() => {
    const projected = projectAssistantQuestions(events, turns);
    return turnId ? projected.filter((item) => item.turnId === turnId) : projected;
  }, [events, turns, turnId]);
  const [localDrafts, setLocalDrafts] = useState<Record<string, Record<string, unknown>>>({});
  const [validationError, setValidationError] = useState<{ key: string; message: string }>();

  if (!items.length) return null;

  const activeDrafts = onDraftChange ? (externalDrafts ?? {}) : localDrafts;
  const sectionClassName = turnId
    ? "grid w-full max-w-192 min-w-0 gap-2 [&>section]:mb-0"
    : "mx-auto mb-4 grid w-full max-w-192 gap-2";

  return (
    <section className={sectionClassName} aria-label={t("chat.chatNativeInteractions.assistantNativeInteractions")}>
      {items.map((item) => {
        const scopedKey = `${draftScope ?? ""}:${item.key}`;
        const turn = turns.find((candidate) => candidate.id === item.turnId);
        const editable = item.status === "pending" && !readOnly && turn?.status === "succeeded" && !running && !pending;
        const cardError = validationError?.key === item.key ? validationError.message : error;

        return (
          <AssistantQuestionCardItem
            key={item.key}
            item={item}
            editable={editable}
            pending={pending}
            inlinePreview={Boolean(turnId)}
            draft={activeDrafts[scopedKey]}
            error={cardError}
            onDraftChange={(next) => {
              if (onDraftChange) onDraftChange(scopedKey, next);
              else setLocalDrafts((current) => ({ ...current, [scopedKey]: next }));
            }}
            onClearError={() => setValidationError((current) => (current?.key === item.key ? undefined : current))}
            onValidationError={(message) => setValidationError({ key: item.key, message })}
            onRespond={onRespond}
          />
        );
      })}
    </section>
  );
}

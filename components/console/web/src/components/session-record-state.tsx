import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import type {
  StageAttemptSnapshot,
  StageSnapshot,
  StageStatus,
} from "../lib/types";
import { Disclosure } from "./ui/disclosure";
import { AgentThinkingStatus } from "./agent-thinking-status";

const attemptStatusLabels = (t: Translator = fallbackTranslator): Record<StageStatus, string> => ({
  pending: t("chat.sessionRecordState.toBeExecuted"),
  running: t("chat.sessionRecordState.running"),
  completed: t("chat.sessionRecordState.completed"),
  failed: t("chat.sessionRecordState.failed"),
  superseded: t("chat.sessionRecordState.replaced"),
});

/** 失败诊断来自 WorkNode 快照，Session 尚未启动或事件未读到时也能查看。 */
export function SessionRecordState({
  stage,
  hasTranscript,
}: {
  stage?: StageSnapshot;
  hasTranscript: boolean;
}) {
  if (stage?.status === "failed") {
    return <FailedSessionRecord stage={stage} hasTranscript={hasTranscript} />;
  }
  if (hasTranscript) return null;
  return <EmptySessionRecord stage={stage} />;
}

function FailedSessionRecord({
  stage,
  hasTranscript,
}: {
  stage: StageSnapshot;
  hasTranscript: boolean;
}) {
  const { t } = useI18n();
  const attempt = stage.attempt ?? 1;
  const history = (stage.attempts ?? [])
    .filter((item) => item.attempt !== attempt)
    .sort((a, b) => a.attempt - b.attempt);
  return (
    <section
      aria-label={t("chat.sessionRecordState.worknodeFailureRecord")}
      className="mx-auto mb-5 grid w-full max-w-192 gap-3 rounded-xl border border-border bg-surface-subtle p-4 text-sm"
    >
      <strong>{t("chat.sessionRecordState.worknodeFailedAttempt", { value1: String(attempt) })}</strong>
      <p
        role="alert"
        className="whitespace-pre-wrap break-words text-xs leading-6"
      >
        {stage.failure || t("chat.sessionRecordState.executionFailedNoSpecificReasonProvided")}
      </p>
      {!hasTranscript && (
        <p className="text-xs leading-6 text-muted-foreground">
          {t("chat.sessionRecordState.theSessionRecordForThisAttemptIs")}</p>
      )}
      {history.length > 0 && <SessionAttemptHistory history={history} />}
    </section>
  );
}

function SessionAttemptHistory({
  history,
}: {
  history: StageAttemptSnapshot[];
}) {
  const { t } = useI18n();
  return (
    <Disclosure title={t("chat.sessionRecordState.historicalAttemptRecord")} meta={t("chat.sessionRecordState.times", { value1: history.length , count: history.length })}>
      <ol className="grid gap-3 text-xs">
        {history.map((item) => (
          <li
            key={`${item.generation ?? 1}:${item.attempt}`}
            className="grid gap-1"
          >
            <strong>
              {t("chat.sessionRecordState.attempt", { value1: String(item.attempt), value2: attemptStatusLabels(t)[item.status] })}</strong>
            {item.failure && (
              <p className="whitespace-pre-wrap break-words leading-5">
                {item.failure}
              </p>
            )}
          </li>
        ))}
      </ol>
    </Disclosure>
  );
}

function EmptySessionRecord({ stage }: { stage?: StageSnapshot }) {
  const { t } = useI18n();
  const title = !stage
    ? t("chat.sessionRecordState.selectAWorkNodeToViewTheSession")
    : stage.status === "pending"
      ? t("chat.sessionRecordState.worknodeHasNotBeenExecutedYet")
      : stage.status === "running"
        ? t("chat.sessionRecordState.agentSessionIsPreparing")
        : t("chat.sessionRecordState.noSessionRecordsAreCurrentlyRead");
  return (
    <div className="mx-auto grid min-h-56 w-full max-w-xl place-content-center gap-2 rounded-xl border border-dashed border-border p-6 text-center">
      {stage?.status === "running" ? (
        <AgentThinkingStatus label={title} className="justify-center text-sm font-medium text-foreground" />
      ) : (
        <strong className="text-sm">{title}</strong>
      )}
      <p className="text-xs leading-6 text-muted-foreground">
        {stage?.status === "pending"
          ? t("chat.sessionRecordState.afterTheNodeIsExecutedAgentReplies")
          : t("chat.sessionRecordState.existingRecordsWillBeDisplayedAfterThe")}
      </p>
    </div>
  );
}

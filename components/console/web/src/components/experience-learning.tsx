import { formatTranslatedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { ArrowLeft, ChevronRight, LoaderCircle, RotateCcw, Sparkles } from "lucide-react";
import { Button } from "./ui/button";
import { Link } from "react-router-dom";
import {
  type LearningTarget,
} from "../lib/experience-learning";

type Capture = {
  status: "pending" | "processing" | "captured" | "failed";
  disabled?: boolean;
  error?: string;
  results?: Array<{ id: string; title: string; revision: number; state: string; scope: "personal" | "project"; projectId?: string }>;
};

const memoryStateLabel = (t: Translator): Record<string,string> => ({active:t("chat.experienceLearning.saved"),disabled:t("chat.experienceLearning.deactivated")});

function readableMemoryState(state: string, t: Translator = fallbackTranslator) {
  return memoryStateLabel(t)[state] ?? t("chat.experienceLearning.statusToBeUpdated");
}

export function learningSummary(capture?: Capture, t: Translator = fallbackTranslator) {
  if (capture?.disabled) return { title: t("chat.experienceLearning.projectExperienceCaptureIsDisabled"), detail: t("chat.experienceLearning.theCurrentTaskWillNotGenerateProject"), busy: false };
  if (capture?.status === "captured") return { title: t("chat.experienceLearning.executionExperienceCaptured"), detail: capture.results?.length ? t("chat.experienceLearning.memoriesSavedPersonalOrganizationIsDoneSeparately", { value1: capture.results.length , count: capture.results.length }) : t("chat.experienceLearning.personalExperienceDistillationStatusHasNotYet"), busy: false };
  if (capture?.status === "processing") return { title: t("chat.experienceLearning.capturingProjectExperience"), detail: t("chat.experienceLearning.personalExperienceDistillationStatusHasNotYet"), busy: true };
  if (capture?.status === "failed") return { title: t("chat.experienceLearning.projectExperienceCaptureFailed"), detail: t("chat.experienceLearning.personalExperienceDistillationStatusHasNotYet"), busy: false };
  if (capture?.status === "pending") return { title: t("chat.experienceLearning.waitingToCaptureExperience"), detail: t("chat.experienceLearning.startCapturingAfterTheTaskIsOver"), busy: false };
  return { title: t("chat.experienceLearning.noDistilledExperienceYet"), detail: t("chat.experienceLearning.viewCurrentProcessingStatus"), busy: false };
}

export function ExperienceLearningSummary({ capture, onOpen }: { capture?: Capture; onOpen: () => void }) {
  const { t } = useI18n();
  const summary = learningSummary(capture,t);
  return (
    <section className="border-t border-border" aria-label={t("chat.experienceLearning.summaryOfExperience")}>
      <div className="flex items-center justify-between px-4 pt-3 text-xs"><strong>{t("chat.experienceLearning.experienceDistillation")}</strong><Sparkles size={14} aria-hidden="true" /></div>
      <Button variant="ghost" className="my-1 h-auto min-h-16 w-full justify-start rounded-none px-4 py-3" aria-label={t("chat.experienceLearning.viewExperienceDistillationProgress")} onClick={onOpen}>
        {summary.busy ? <LoaderCircle className="size-4 shrink-0 motion-safe:animate-spin" /> : <Sparkles className="size-4 shrink-0" />}
        <span className="grid min-w-0 flex-1 gap-1 text-left"><span className="text-xs">{summary.title}</span><span className="text-xs font-normal text-muted-foreground">{summary.detail}</span></span>
        <ChevronRight size={14} aria-hidden="true" />
      </Button>
    </section>
  );
}

export function ExperienceLearningDetails({ target, capture, onRetryCapture, captureRetrying, captureRetryError, onBack }: {
  target: LearningTarget;
  capture?: Capture;
  onRetryCapture?: () => void;
  captureRetrying?: boolean;
  captureRetryError?: string;
  onBack: () => void;
}) {
  const { locale, t } = useI18n();
  return (
    <section className="flex min-h-0 flex-col" aria-label={t("chat.experienceLearning.experienceAccumulationProgressAndResults")}>
      <header className="flex min-h-12 items-center gap-2 border-b border-border px-3">
        <Button variant="ghost" size="icon" className="size-7 min-h-7" aria-label={t("chat.experienceLearning.returnToFloatingCardOverview")} onClick={onBack}><ArrowLeft size={15} /></Button>
        <strong className="flex-1 text-sm">{t("chat.experienceLearning.currentDistillation")}</strong>
        <span className="text-xs text-muted-foreground">{target.scope === "task" ? t("chat.experienceLearning.currentTask") : t("chat.experienceLearning.currentSession")}</span>
      </header>
      <div className="max-h-[min(580px,calc(100dvh-12rem))] overflow-y-auto overscroll-contain p-4 text-xs">
        {capture && <p className="mb-3 rounded-lg bg-surface-subtle p-3 text-muted-foreground">{t("chat.experienceLearning.executeExperienceCapture", { value1: capture.disabled ? t("chat.experienceLearning.disabled") : capture.status === "captured" ? t("chat.experienceLearning.capturedPersonalArrangementIsDoneSeparately") : capture.status === "processing" ? t("chat.experienceLearning.inProgress") : capture.status === "failed" ? t("chat.experienceLearning.failed") : t("chat.experienceLearning.waiting"), value2: capture.error ? ` · ${capture.error}` : "" })}</p>}
        {capture?.status === "failed" && !capture.disabled && onRetryCapture && <Button variant="outline" size="sm" className="mb-3" disabled={captureRetrying} onClick={onRetryCapture}><RotateCcw size={13} />{captureRetrying ? t("chat.experienceLearning.retrying") : t("chat.experienceLearning.retryExperienceCapture")}</Button>}
        {captureRetryError && <p role="alert" className="mb-3 text-destructive">{t("chat.experienceLearning.retryCaptureFailed", { value1: captureRetryError })}</p>}
        {capture?.results && capture.results.length > 0 && <section className="mb-4" aria-label={t("chat.experienceLearning.savedMemory")}><strong>{t("chat.experienceLearning.savedMemory")}</strong><ul className="mt-2 grid gap-2">{capture.results.map((result) => <li key={`${result.id}:${result.revision}`} className="rounded-lg border border-border p-3"><strong className="block break-words">{result.title}</strong><span className="text-2xs text-muted-foreground">{result.scope === "project" ? t("chat.experienceLearning.currentProject") : t("chat.experienceLearning.personal")} · {readableMemoryState(result.state, t)}</span>{(result.scope === "personal" || result.projectId) && <Link className="mt-2 block text-primary underline-offset-2 hover:underline" to={result.scope === "project" ? `/w/${target.workspaceId}/chat?mode=agent&project=${encodeURIComponent(result.projectId ?? "")}&memoryId=${encodeURIComponent(result.id)}` : `/w/${target.workspaceId}/my-memory?memoryId=${encodeURIComponent(result.id)}`}>{t("chat.experienceLearning.viewMemory")}</Link>}</li>)}</ul></section>}

      </div>
    </section>
  );
}

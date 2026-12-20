import { useI18n } from "./use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { FileText, LoaderCircle, RotateCcw } from "lucide-react";
import type { StageSnapshot } from "../lib/types";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { Checkbox } from "./ui/checkbox";
import { Dialog } from "./ui/dialog";
import { SelectControl } from "./ui/select";
import { AssistantTextarea } from "./assistant-textarea";

const MAX_TEXT_BYTES = 64 << 10;
const MAX_MARKDOWN_BYTES = 1 << 20;

export interface ResumeSubmission {
  workNodeId: string;
  text: string;
  markdown: string;
  filename: string;
  confirmSideEffects: boolean;
}

export function StageResumeDialog({ open, stage, worknodes, executionGeneration, hasSideEffects, submitting, initialText = "", onClose, onSubmit }: {
  open: boolean;
  stage?: StageSnapshot;
  worknodes: StageSnapshot[];
  executionGeneration: number;
  hasSideEffects: boolean;
  submitting: boolean;
  initialText?: string;
  onClose: () => void;
  onSubmit: (submission: ResumeSubmission) => Promise<unknown>;
}) { const { t, formatError } = useI18n();
  const helpId = useId();
  const textRef = useRef<HTMLTextAreaElement>(null);
  const [text, setText] = useState("");
  const [markdown, setMarkdown] = useState("");
  const [filename, setFilename] = useState("");
  const [confirmed, setConfirmed] = useState(false);
  const [error, setError] = useState<unknown>("");
  const [selectedWorkNodeId, setSelectedWorkNodeId] = useState(stage?.id ?? "");
  const selectedStage = worknodes.find((item) => item.id === selectedWorkNodeId);
  const resumableStages = useMemo(() => worknodes.filter((item) => item.status === "running" || item.status === "completed" || item.status === "failed"), [worknodes]);

  const downstream = useMemo(() => selectedStage ? downstreamStages(worknodes, selectedStage.id) : [], [selectedStage, worknodes]);
  const textBytes = byteLength(text);

  useEffect(() => {
    if (!open) return;
    setText(initialText);
    setSelectedWorkNodeId(stage?.id ?? "");
    setMarkdown("");
    setFilename("");
    setConfirmed(false);
    setError("");
    queueMicrotask(() => textRef.current?.focus());
  }, [initialText, open, stage?.id]);

  if (!open || !stage || !selectedStage) return null;

  async function selectMarkdown(file?: File) {
    setError("");
    if (!file) return;
    if (!file.name.toLowerCase().endsWith(".md")) {
      setMarkdown("");
      setFilename("");
      setError(new LocalizedError("catalog.stageResumeDialog.onlyMarkdownMdFilesAreSupported"));
      return;
    }
    if (file.size > MAX_MARKDOWN_BYTES) {
      setMarkdown("");
      setFilename("");
      setError(new LocalizedError("catalog.stageResumeDialog.markdownFilesMustNotExceed1Mib"));
      return;
    }
    try {
      const content = await file.text();
      if (byteLength(content) > MAX_MARKDOWN_BYTES) throw new LocalizedError("catalog.stageResumeDialog.markdownFilesMustNotExceed1Mib");
      setMarkdown(content);
      setFilename(file.name);
    } catch (reason) {
      setMarkdown("");
      setFilename("");
      setError(reason);
    }
  }

  async function submit() {
    if (!selectedStage) return;
    if (textBytes > MAX_TEXT_BYTES) {
      setError(new LocalizedError("catalog.stageResumeDialog.correctionNotesMustNotExceed64Kib"));
      return;
    }
    if (hasSideEffects && !confirmed) {
      setError(new LocalizedError("catalog.stageResumeDialog.confirmExternalSideEffectsBeforeContinuing"));
      return;
    }
    setError("");
    try {
      await onSubmit({ workNodeId: selectedStage.id, text, markdown, filename, confirmSideEffects: confirmed });
    } catch (reason) {
      setError(reason);
    }
  }

  const title = t("chat.sessionTimeline.fusionResume");
  const footer = <>
    <Button type="button" variant="ghost" disabled={submitting} onClick={onClose}>{t("catalog.stageResumeDialog.cancel")}</Button>
    <Button type="button" disabled={submitting || textBytes > MAX_TEXT_BYTES || (hasSideEffects && !confirmed)} onClick={() => void submit()}>{submitting ? <><LoaderCircle className="animate-spin" size={15} />{t("catalog.stageResumeDialog.creatingCheckpoint")}</> : <><RotateCcw size={15} />{t("catalog.stageResumeDialog.createNewAttempt")}</>}</Button>
  </>;

  return <Dialog open title={title} eyebrow={`Execution Generation ${executionGeneration + 1}`} className="font-ui w-[min(38rem,calc(100vw-3rem))]" bodyClassName="space-y-5 p-5" footer={footer} footerClassName="flex-row items-center" initialFocusSelector="#resume-correction-text" busy={submitting} closeDisabled={submitting} onClose={onClose}>
    <section className="grid overflow-hidden rounded-xl border border-border-soft bg-surface-subtle grid-cols-2" aria-label={t("catalog.stageResumeDialog.rerunScope")}>
      <div className="grid min-w-0 gap-1.5 p-3.5 border-r border-border-soft"><span className="text-3xs font-semibold tracking-[0.06em] text-muted-foreground uppercase">{t("catalog.stageResumeDialog.startingPoint")}</span><SelectControl ariaLabel={t("catalog.stageResumeDialog.resumeStartingWorknode")} value={selectedStage.id} placeholder={t("catalog.stageResumeDialog.selectAStartedWorknode")} options={resumableStages.map((item) => ({ value: item.id, label: item.title }))} disabled={submitting} onChange={setSelectedWorkNodeId} /></div>
      <div className="grid min-w-0 gap-1 border-border-soft p-3.5 border-t-0"><span className="text-3xs font-semibold tracking-[0.06em] text-muted-foreground uppercase">{t("catalog.stageResumeDialog.downstream")}</span><strong className="truncate text-sm font-semibold text-foreground">{downstream.length ? downstream.map((item) => item.title).join("、") : t("catalog.stageResumeDialog.noAffectedDownstreamNodes")}</strong><small className="text-2xs leading-4 text-muted-foreground">{downstream.length ? t("catalog.stageResumeDialog.worknodesThatDependOnThePreviousOutputWillReceive") : t("catalog.stageResumeDialog.noBranchesDependOnThisWorknodeSOutput")}</small></div>
      <p className="col-span-full m-0 border-t border-border-soft px-3.5 py-3 text-xs leading-5 text-console-secondary">{t("catalog.stageResumeDialog.completedIndependentBranchesReuseTheirResultsPreviousAttemptsArtifacts")}</p>
    </section>

    <div className="grid gap-2">
      <label className="text-sm font-semibold text-foreground" htmlFor="resume-correction-text">{t("catalog.stageResumeDialog.correctionNotes")}<em className="text-2xs font-normal not-italic text-muted-foreground">{t("catalog.stageResumeDialog.optional")}</em></label>
      <AssistantTextarea ref={textRef} className="min-h-28 bg-background text-sm leading-6" aria-label={t("catalog.correction.optional")} id="resume-correction-text" value={text} onValueChange={(value) => { setText(value); setError(""); }} assistanceLabel={t("catalog.stageResumeDialog.correctionNotes")} purpose="requirements" placeholder={t("catalog.stageResumeDialog.forExampleAddRaceTestsAndPreserveExistingApi")} rows={4} aria-describedby={helpId} />
      <small className="flex flex-wrap justify-between gap-x-3 text-2xs leading-4 text-muted-foreground" id={helpId}><span>{t("catalog.stageResumeDialog.theFullNotesArePassedOnlyToTheTarget")}</span><span className="font-mono tabular-nums">{formatBytes(textBytes)} / 64 KiB</span></small>
    </div>

    <label className="grid cursor-pointer grid-cols-[auto_minmax(0,1fr)] items-start gap-3 rounded-xl border border-border bg-surface-raised p-3.5 outline-none transition-colors hover:bg-surface-hover focus-within:border-ring focus-within:ring-3 focus-within:ring-focus-soft" htmlFor="resume-markdown"><FileText className="mt-0.5 text-muted-foreground" size={17} /><span className="grid min-w-0 gap-1"><strong className="text-sm font-semibold text-foreground">{t("catalog.stageResumeDialog.additionalMarkdown")}<em className="text-2xs font-normal not-italic text-muted-foreground">{t("catalog.stageResumeDialog.optional")}</em></strong><small className="text-2xs leading-4 text-muted-foreground">{filename ? `${filename} · ${formatBytes(byteLength(markdown))}` : t("catalog.stageResumeDialog.selectAMdFileUpTo1Mib")}</small><Input className="mt-1 block h-auto min-w-0 max-w-full border-0 bg-transparent p-0 text-xs text-muted-foreground shadow-none file:mr-3 file:rounded-full file:border file:border-border file:bg-surface-subtle file:px-3 file:py-1.5 file:text-xs file:font-semibold file:text-console-secondary" id="resume-markdown" type="file" accept=".md,text/markdown" disabled={submitting} onChange={(event) => void selectMarkdown(event.currentTarget.files?.[0])} /></span></label>

    {hasSideEffects && <label className="grid cursor-pointer grid-cols-[auto_minmax(0,1fr)] items-start gap-3 rounded-xl border border-border bg-warning-soft p-3.5"><Checkbox className="mt-0.5" checked={confirmed} disabled={submitting} onCheckedChange={(checked) => { setConfirmed(checked === true); setError(""); }} /><span className="grid gap-1"><strong className="text-sm font-semibold text-foreground">{t("catalog.stageResumeDialog.iHaveConfirmedExternalSideEffects")}</strong><small className="text-2xs leading-4 text-console-secondary">{t("catalog.stageResumeDialog.thisTaskAlreadyHasAPrMrEarlierPushes")}</small></span></label>}
    {Boolean(error) && <p className="m-0 rounded-xl border border-destructive bg-destructive-soft p-3 text-xs leading-5 text-destructive" role="alert">{formatError(error)}</p>}
  </Dialog>;
}

function downstreamStages(worknodes: StageSnapshot[], workNodeId: string): StageSnapshot[] {
  const downstreamByDependency = new Map<string, StageSnapshot[]>();
  for (const item of worknodes) for (const dependency of item.dependsOn ?? []) downstreamByDependency.set(dependency, [...(downstreamByDependency.get(dependency) ?? []), item]);
  const seen = new Set<string>();
  const pending = [...(downstreamByDependency.get(workNodeId) ?? [])];
  const result: StageSnapshot[] = [];
  while (pending.length) {
    const item = pending.shift()!;
    if (seen.has(item.id)) continue;
    seen.add(item.id);
    result.push(item);
    pending.push(...(downstreamByDependency.get(item.id) ?? []));
  }
  return result;
}

function byteLength(value: string) { return new TextEncoder().encode(value).length; }
function formatBytes(bytes: number) { return bytes < 1024 ? `${bytes} B` : `${(bytes / 1024).toFixed(1)} KiB`; }

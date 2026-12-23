import { useRef, useState, type RefObject } from "react";
import { ArrowRight, ExternalLink, LoaderCircle, Play, Square, X } from "lucide-react";
import { Link } from "react-router-dom";
import type { FlowDefinition, FlowStep } from "../../lib/fusion-agents/contract";
import { runText } from "../../lib/fusion-agents/run-projection";
import { isRunFinished } from "../../lib/fusion-agents/query-keys";
import { cn } from "../../lib/utils";
import { RunInputFields } from "../../pages/fusion-agents/run-input-fields";
import { ArtifactRow, WaitActions } from "../../pages/fusion-agents/run-pages";
import { RunResultText } from "../../pages/fusion-agents/run-output-view";
import { RunStepsSection } from "../../pages/fusion-agents/run-steps-section";
import { useWaits } from "../../lib/fusion-agents/api-context";
import { useI18n } from "../use-i18n";
import { Alert, AlertTitle } from "../ui/alert";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../ui/tabs";
import { useAgentsHref, RunStatusText } from "./primitives";
import { TrialAiTuneBar } from "./trial-ai-tune-bar";
import { TrialUpstreamPanel } from "./trial-upstream-panel";
import {
  downstreamStepsOf,
  renderPromptPreviewSegments,
  summarizeTrialInputs,
} from "./trial-workbench-state";
import type { EditorTrialController } from "./use-editor-trial";

/** 收起原位试运行工作台后在入口旁展示的小胶囊，保留最近结果状态与一键重开。 */
export function TrialReopenBadge({
  controller,
}: {
  controller: EditorTrialController;
}) {
  const { t } = useI18n();
  if (controller.phase !== "closed" || (!controller.activeRunId && !controller.running)) {
    return null;
  }
  const status = controller.runQuery.data?.status;
  const isActive = controller.running || Boolean(status && !isRunFinished(status));
  const isFailed = status === "failed" || status === "canceled";
  const label = isActive
    ? t("automation.trial.reopenActive")
    : isFailed
      ? t("automation.trial.reopenFailed")
      : t("automation.trial.reopenPassed");

  return (
    <Button
      type="button"
      variant="outline"
      size="xs"
      className={cn(
        "rounded-full",
        isFailed ? "border-destructive/40 bg-destructive-soft text-destructive" : "border-success/40 bg-success-soft text-success",
      )}
      onClick={controller.reopenWorkbench}
    >
      {label}
    </Button>
  );
}

interface WorkbenchProps {
  flow: FlowDefinition;
  step: FlowStep;
  controller: EditorTrialController;
  returnFocusRef?: RefObject<HTMLButtonElement | null>;
  onUpdateStepTask: (stepId: string, nextTask: string) => void;
}

/** 按需生成的原位试运行工作台（紧贴指令或画布下方，零初始占地）。 */
export function InlineTrialWorkbench({
  flow,
  step,
  controller,
  returnFocusRef,
  onUpdateStepTask,
}: WorkbenchProps) {
  const { t, formatError } = useI18n();
  const href = useAgentsHref();
  const rootRef = useRef<HTMLDivElement>(null);
  const [aiExpanded, setAiExpanded] = useState(false);

  const run = controller.runQuery.data;
  const waits = useWaits(run?.status === "waiting");

  if (controller.phase === "closed") return null;

  const isSetup = controller.phase === "setup";
  const scopeLabel =
    flow.mode === "single"
      ? t("automation.trial.scopeSingle")
      : controller.scopeMode === "full"
        ? t("automation.trial.scopeFull", { count: flow.steps.length })
        : t("automation.trial.scopeStep", { name: step.name });

  const inputSummary = summarizeTrialInputs(
    controller.fields,
    controller.validation.values,
    t("automation.trial.noInputsSummary"),
  );

  const closeAndReturnFocus = () => {
    returnFocusRef?.current?.focus();
    controller.closeWorkbench();
  };

  const handleKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if (!event.nativeEvent.isComposing && event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      event.stopPropagation();
      void controller.startTrial();
      return;
    }
    if (event.key === "Escape") {
      if (aiExpanded) {
        event.stopPropagation();
        setAiExpanded(false);
        return;
      }
      if (!controller.running) {
        event.stopPropagation();
        closeAndReturnFocus();
      }
    }
  };

  const upstreamPreviewValues: Record<string, string> = {};
  for (const item of controller.upstreamState.items) {
    if (item.kind !== "missing") upstreamPreviewValues[item.upstreamStep.id] = item.text;
  }
  const previewSegments = renderPromptPreviewSegments(
    step.task,
    flow.steps,
    controller.validation.values,
    upstreamPreviewValues,
  );

  const downstream = downstreamStepsOf(flow.steps, step.id);
  const finishedSucceeded = run?.status === "succeeded";
  const showRelay =
    flow.mode === "multi" &&
    controller.scopeMode === "step" &&
    finishedSucceeded &&
    Boolean(controller.stepTrialCache[step.id]) &&
    downstream.length > 0;
  const showAiTune =
    finishedSucceeded &&
    (flow.mode === "single" || controller.scopeMode === "step");
  const resultText = run ? runText(t, run.conclusion) : "";
  const errorObj = controller.requestError ?? controller.cancelError ?? controller.runQuery.error;

  return (
    <section
      ref={rootRef}
      aria-label={t("automation.trial.regionLabel")}
      data-slot="inline-trial-workbench"
      className="grid min-w-0 overflow-hidden rounded-xl border border-border bg-surface-raised"
      onKeyDown={handleKeyDown}
    >
      {isSetup ? (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-subtle px-3.5 py-2.5">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <Badge tone="info">{t("automation.trial.firstSetupBadge")}</Badge>
            <span className="text-xs font-semibold text-foreground">{t("automation.trial.firstSetupTitle")}</span>
            <span className="text-xs text-muted-foreground">({t("automation.trial.firstSetupHint")})</span>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <Button
              type="button"
              size="sm"
              disabled={controller.running}
              aria-keyshortcuts="Control+Enter Meta+Enter"
              onClick={() => void controller.startTrial()}
            >
              {controller.running ? <LoaderCircle className="size-3.5 animate-spin" aria-hidden="true" /> : <Play className="size-3.5" aria-hidden="true" />}
              {t("automation.trial.startRun")}
            </Button>
            <Button type="button" variant="ghost" size="sm" disabled={controller.running} onClick={closeAndReturnFocus}>
              <X className="size-3.5" aria-hidden="true" />
              {t("agents.action.cancel")}
            </Button>
          </div>
        </div>
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-subtle px-3.5 py-2.5">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <Badge tone="default">{scopeLabel}</Badge>
            <Button
              type="button"
              variant="outline"
              size="xs"
              aria-expanded={controller.inputsExpanded}
              onClick={controller.toggleInputsExpanded}
            >
              <span>{t("automation.trial.inputsChip", { summary: inputSummary })}</span>
              <span className="text-primary">
                {t(controller.inputsExpanded ? "automation.trial.hideInputs" : "automation.trial.editInputs")}
              </span>
            </Button>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2">
            {controller.promptChanged && (
              <Badge tone="warning">{t("automation.trial.promptChangedBadge")}</Badge>
            )}
            {controller.uncertain && (
              <Button type="button" variant="outline" size="xs" disabled={controller.running} onClick={controller.abandonRecovery}>
                {t("automation.run.startNew")}
              </Button>
            )}
            {controller.activeRunId && run && !isRunFinished(run.status) && (
              <Button type="button" variant="outline" size="xs" disabled={controller.cancelPending} onClick={controller.cancelTrial}>
                <Square className="size-3" aria-hidden="true" />
                {t("agents.action.cancel")}
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              disabled={controller.running}
              aria-keyshortcuts="Control+Enter Meta+Enter"
              onClick={() => void controller.startTrial()}
            >
              {controller.running ? <LoaderCircle className="size-3.5 animate-spin" aria-hidden="true" /> : <Play className="size-3.5" aria-hidden="true" />}
              {t(controller.uncertain ? "automation.run.retry" : "agents.action.testRun")}
            </Button>
            <Button type="button" variant="ghost" size="xs" disabled={controller.running} onClick={closeAndReturnFocus}>
              <X className="size-3.5" aria-hidden="true" />
              {t("automation.trial.collapse")}
            </Button>
          </div>
        </div>
      )}

      {(isSetup || controller.inputsExpanded) && (
        <div className="border-b border-border bg-surface px-3.5 py-3">
          <RunInputFields
            fields={controller.fields}
            draft={controller.draft}
            validation={controller.validation}
            reveal={controller.revealInputs || controller.draft.mode === "json"}
            disabled={controller.running || controller.uncertain}
            onChange={controller.setDraft}
          />
        </div>
      )}

      {errorObj ? (
        <Alert variant="destructive" className="rounded-none border-x-0 border-t-0 py-2">
          <AlertTitle className="text-xs font-normal">
            {formatError(errorObj)}
            {controller.uncertain ? ` ${t("automation.run.uncertain")}` : ""}
          </AlertTitle>
        </Alert>
      ) : null}

      {flow.mode === "multi" && controller.scopeMode === "step" && (
        <TrialUpstreamPanel
          targetStepId={step.id}
          upstreamState={controller.upstreamState}
          disabled={controller.running}
          onRunWithUpstream={() => void controller.startTrial({ includeUpstream: true })}
          onFillSampleMock={(upId) => controller.fillSampleUpstreamMock(step.id, upId)}
          onSetMock={(upId, val) => controller.setUpstreamMock(step.id, upId, val)}
          onClearMock={(upId) => controller.clearUpstreamMock(step.id, upId)}
        />
      )}

      {!isSetup && (
        <Tabs defaultValue="result" className="min-w-0">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border px-3.5">
            <TabsList variant="underline" aria-label={t("automation.run.details")} className="border-b-0">
              <TabsTrigger variant="underline" value="result">{t("automation.run.result")}</TabsTrigger>
              <TabsTrigger variant="underline" value="nodes">{t("automation.run.nodes")}</TabsTrigger>
              <TabsTrigger variant="underline" value="rendered">{t("automation.trial.tabRendered")}</TabsTrigger>
            </TabsList>
            <div className="flex items-center gap-3 text-xs">
              {run && <RunStatusText status={run.status} />}
              {controller.activeRunId && (
                <Link
                  to={href(`runs/${controller.activeRunId}`)}
                  className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground hover:underline"
                >
                  <span>{t("automation.trial.viewRunDetail")}</span>
                  <ExternalLink className="size-3" aria-hidden="true" />
                </Link>
              )}
            </div>
          </div>

          <TabsContent value="result">
            <div className="grid gap-3 p-3.5">
              {run ? (
                <>
                  <div
                    role={run.status === "failed" ? "alert" : undefined}
                    className="rounded-md border border-border bg-surface p-3"
                  >
                    <RunResultText text={resultText} />
                  </div>
                  {run.status === "waiting" &&
                    (waits.data ?? [])
                      .filter((wait) => wait.runId === run.id)
                      .map((wait) => (
                        <div key={wait.id} className="grid gap-2">
                          <p className="text-sm">{wait.title}</p>
                          <WaitActions wait={wait} />
                        </div>
                      ))}
                  {run.artifacts.map((artifact) => (
                    <ArtifactRow key={artifact.file.uri} runId={run.id} artifact={artifact} located={false} />
                  ))}
                </>
              ) : (
                <p className="py-4 text-xs text-muted-foreground">
                  {controller.running ? t("agents.state.loading") : t("automation.run.idle")}
                </p>
              )}

              {showRelay && (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-success bg-success-soft px-3 py-2">
                  <span className="text-xs font-medium text-success">{t("automation.trial.cachedBadge")}</span>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {downstream.map((nextStep) => (
                      <Button
                        key={nextStep.id}
                        type="button"
                        size="xs"
                        disabled={controller.running}
                        onClick={() => controller.relayToNextStep(nextStep.id)}
                      >
                        <span>{t("automation.trial.relayNext", { name: nextStep.name })}</span>
                        <ArrowRight className="size-3" aria-hidden="true" />
                      </Button>
                    ))}
                  </div>
                </div>
              )}

              {showAiTune && (
                <TrialAiTuneBar
                  taskLabel={flow.mode === "single" ? t("automation.hub.task") : step.name}
                  currentTask={step.task}
                  inputs={controller.validation.values}
                  output={resultText}
                  runStatus={run.status}
                  expanded={aiExpanded}
                  onExpandedChange={setAiExpanded}
                  disabled={controller.running}
                  containerRef={rootRef}
                  onApplyTask={(nextTask) => onUpdateStepTask(step.id, nextTask)}
                />
              )}
            </div>
          </TabsContent>

          <TabsContent value="nodes">
            <div className="p-3.5">
              {run && run.steps.length > 0 ? (
                <RunStepsSection steps={run.steps} embedded />
              ) : (
                <p className="py-4 text-xs text-muted-foreground">{t("automation.run.idle")}</p>
              )}
            </div>
          </TabsContent>

          <TabsContent value="rendered">
            <div className="grid gap-2.5 p-3.5">
              <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                <span className="font-medium text-foreground">{step.name}</span>
                <div className="flex items-center gap-2">
                  <Badge tone="info">{t("automation.trial.tokenTaskInput")}</Badge>
                  <Badge tone="success">{t("automation.trial.tokenStepOutput")}</Badge>
                </div>
              </div>
              {previewSegments.length > 0 ? (
                <div className="rounded-md border border-border bg-surface-subtle p-3 text-xs leading-6 whitespace-pre-wrap text-foreground">
                  {previewSegments.map((seg, index) => {
                    if (seg.kind === "text") return <span key={index}>{seg.text}</span>;
                    if (seg.kind === "task") {
                      return (
                        <code
                          key={index}
                          className="rounded-sm bg-info-soft px-1.5 py-0.5 font-mono text-info"
                        >
                          {seg.missing ? `{{${seg.label}: ${t("automation.trial.tokenMissing")}}}` : seg.text}
                        </code>
                      );
                    }
                    return (
                      <code
                        key={index}
                        className="rounded-sm bg-success-soft px-1.5 py-0.5 font-mono text-success"
                      >
                        {seg.missing ? `{{${seg.label}: ${t("automation.trial.tokenMissing")}}}` : seg.text}
                      </code>
                    );
                  })}
                </div>
              ) : (
                <p className="text-xs text-muted-foreground">{t("automation.trial.renderedEmpty")}</p>
              )}
            </div>
          </TabsContent>
        </Tabs>
      )}
    </section>
  );
}

import { Activity, BookOpenText, ChevronRight, FileCode2, FileText, RotateCcw, TriangleAlert } from "lucide-react";
import { translate, type Translator } from "../../lib/i18n";
import type { ObservabilitySpan, StageSnapshot } from "../../lib/types";
import { StageQueueStatus } from "../execution-dag-presentation";
import { Button } from "../ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../ui/tabs";
import { useI18n } from "../use-i18n";
import {
  Agent,
  AgentConfigurationUnavailable,
  canResume,
  formatStageDuration,
  formatStageStart,
  recordedAgent,
  stageStatusLabels,
  type StageFileTarget,
} from "./worknode-stage-trace";

export type NodeDetailView = "Agent" | "Capabilities" | "Files";

function nodeDetailTabs(t: Translator = (key, values) => translate("zh-CN", key, values)): Array<{ id: NodeDetailView; label: string }> {
  return [
    { id: "Agent", label: "Agent" },
    { id: "Capabilities", label: t("workflow.interface.capabilities") },
    { id: "Files", label: t("workflow.interface.files") },
  ];
}

function latestStageSpan(spans: ObservabilitySpan[], stage: StageSnapshot) {
  return spans
    .filter((span) => span.workNodeId === stage.id && span.attempt === (stage.attempt ?? 1))
    .sort((left, right) => right.startedAt.localeCompare(left.startedAt))[0];
}

export function InspectedNodeCard({
  stage,
  worknodes,
  span,
  spans,
  current,
  view,
  onChangeView,
  onCollapse,
  onOpenReview,
  onOpenStageFile,
  onOpenTaskContext,
  onResume,
}: {
  stage: StageSnapshot;
  worknodes: StageSnapshot[];
  span?: ObservabilitySpan;
  spans: ObservabilitySpan[];
  current: boolean;
  view: NodeDetailView;
  onChangeView: (view: NodeDetailView) => void;
  onCollapse: () => void;
  onOpenReview?: (view: "changes" | "workspace" | "trace") => void;
  onOpenStageFile?: (target: StageFileTarget) => void;
  onOpenTaskContext: () => void;
  onResume?: () => void;
}) {
  const { t, locale } = useI18n();
  const latest = latestStageSpan(spans, stage);
  const latestLabel = latest
    ? `${formatStageStart(latest.startedAt, locale)} · ${latest.name}`
    : stage.failure
      ? stage.failure
      : stage.result
        ? t("workflow.worknodeInspector.worknodeResultsFrozen")
        : stage.artifacts?.length
          ? t("workflow.worknodeInspector.valueArtifactsFrozen", { value1: stage.artifacts.length, count: Number(stage.artifacts.length) })
          : t("workflow.worknodeInspector.noStructuredExecutionEventsYet");
  return (
    <section
      className="mx-3 mt-2.5 min-w-0 w-[calc(100%-1.5rem)] shrink-0 overflow-hidden rounded-xl border border-border bg-surface-raised"
      data-slot="inspected-node-card"
      data-state={stage.status}
      aria-label={t("workflow.worknodeInspector.valueNodeDetails", { value1: stage.title })}
    >
      <header className="grid min-h-13.5 grid-cols-[17px_minmax(0,1fr)_auto_24px] items-center gap-2 border-b border-border-soft px-2.5 py-2">
        <StageQueueStatus status={stage.status} />
        <span className="grid min-w-0 gap-0.5">
          <small className="font-mono text-3xs leading-[1.2] uppercase text-muted-foreground">
            {t("workflow.interface.node")}{" "}{current && stage.status === "running" ? t("workflow.detail.live") : ""}
          </small>
          <strong className="truncate text-xs text-foreground">{stage.title}</strong>
        </span>
        <time className="font-mono text-3xs text-muted-foreground">{formatStageDuration(span?.durationMs, stage.status)}</time>
        <Button
          className="size-6 min-h-6 border-0 bg-transparent p-0 text-muted-foreground hover:bg-transparent hover:text-foreground"
          variant="ghost"
          size="icon"
          type="button"
          aria-label={t("workflow.worknodeInspector.collapseNodeDetails")}
          onClick={onCollapse}
        >
          ⌃
        </Button>
      </header>
      <Tabs value={view} onValueChange={(value) => onChangeView(value as NodeDetailView)}>
        <TabsList className="mx-2 mt-2 flex h-auto rounded-full bg-muted p-1" aria-label={t("workflow.worknodeInspector.nodeDetailView")}>
          {nodeDetailTabs(t).map((tab) => (
            <TabsTrigger key={tab.id} value={tab.id} className="min-h-8 grow rounded-full px-2 text-xs" onClick={() => onChangeView(tab.id)}>
              {tab.label}
            </TabsTrigger>
          ))}
        </TabsList>
        <TabsContent value="Agent" className="max-h-[min(52dvh,520px)] min-w-0 w-full overflow-y-auto overflow-x-hidden p-2.5" data-slot="node-detail-panel">
          {recordedAgent(stage.agent) ? <Agent metadata={stage.agent} section="agent" /> : <AgentConfigurationUnavailable />}
        </TabsContent>
        <TabsContent value="Capabilities" className="max-h-[min(52dvh,520px)] min-w-0 w-full overflow-y-auto overflow-x-hidden p-2.5" data-slot="node-detail-panel">
          {recordedAgent(stage.agent) ? <Agent metadata={stage.agent} section="capabilities" /> : <AgentConfigurationUnavailable />}
        </TabsContent>
        <TabsContent value="Files" className="max-h-[min(52dvh,520px)] min-w-0 w-full overflow-y-auto overflow-x-hidden p-2.5" data-slot="node-detail-panel">
          <NodeOverview
            stage={stage}
            worknodes={worknodes}
            latestLabel={latestLabel}
            onOpenTaskContext={onOpenTaskContext}
            onOpenStageFile={onOpenStageFile}
          />
        </TabsContent>
      </Tabs>
      {onOpenReview && (
        <nav className="grid grid-cols-3 gap-1.5 border-t border-border-soft px-2.5 py-2" aria-label={t("workflow.worknodeInspector.worknodeReview")}>
          <Button type="button" size="sm" className="h-auto min-h-7.5 rounded-md bg-foreground px-2 text-3xs font-normal text-surface-raised hover:bg-foreground/90" onClick={() => onOpenReview("changes")}>
            <FileText size={11} />
            {t("workflow.interface.changes")}</Button>
          <Button type="button" variant="secondary" size="sm" className="h-auto min-h-7.5 rounded-md bg-border-soft px-2 text-3xs font-normal text-console-secondary hover:bg-border" onClick={() => onOpenReview("workspace")}>
            <FileCode2 size={11} />
            {t("workflow.interface.workspace")}</Button>
          <Button type="button" variant="secondary" size="sm" className="h-auto min-h-7.5 rounded-md bg-border-soft px-2 text-3xs font-normal text-console-secondary hover:bg-border" onClick={() => onOpenReview("trace")}>
            <Activity size={11} />
            Trace
          </Button>
        </nav>
      )}
      {stage.status !== "pending" && canResume(stage.status) && onResume && (
        <footer className="flex flex-wrap gap-1.5 border-t border-border-soft px-2.5 py-2">
          <Button type="button" variant="secondary" size="sm" className="h-auto min-h-7.5 rounded-md bg-border-soft px-2.5 text-3xs font-normal text-console-secondary hover:bg-border" onClick={onResume}>
            <RotateCcw size={11} />
            {t("chat.sessionTimeline.fusionResume")}
          </Button>
        </footer>
      )}
    </section>
  );
}

function NodeOverview({
  stage,
  worknodes,
  latestLabel,
  onOpenTaskContext,
  onOpenStageFile,
}: {
  stage: StageSnapshot;
  worknodes: StageSnapshot[];
  latestLabel: string;
  onOpenTaskContext: () => void;
  onOpenStageFile?: (target: StageFileTarget) => void;
}) {
  const { t } = useI18n();
  const inputs = stage.inputs?.length
    ? stage.inputs
    : [stage.dependsOn?.length ? t("workflow.worknodeInspector.upstreamWorknodeArtifacts") : "task.input"];
  const outputs = stage.outputs?.length
    ? stage.outputs
    : (stage.artifacts?.map((artifact) => artifact.path) ?? []);
  return (
    <div className="grid min-w-0 w-full gap-3">
      <dl className="grid min-w-0 grid-cols-[repeat(2,minmax(0,1fr))] gap-2">
        <div className="grid min-w-0 gap-1 rounded-lg bg-surface-subtle px-2.5 py-2">
          <dt className="text-2xs text-muted-foreground">{t("workflow.worknodeInspector.status")}</dt>
          <dd className="m-0 truncate text-xs font-medium text-foreground">{stageStatusLabels(t)[stage.status]}</dd>
        </div>
        <div className="grid min-w-0 gap-1 rounded-lg bg-surface-subtle px-2.5 py-2">
          <dt className="text-2xs text-muted-foreground">{t("workflow.interface.attempt")}</dt>
          <dd className="m-0 truncate text-xs font-medium text-foreground">{stage.attempt ?? 1}</dd>
        </div>
      </dl>
      {stage.failure && (
        <div className="flex items-start gap-2 rounded-lg bg-destructive-soft p-2.5 text-destructive">
          <TriangleAlert size={15} />
          <span className="grid min-w-0 gap-1">
            <strong className="text-xs">{t("workflow.worknodeInspector.failureReason")}</strong>
            <small className="break-words text-2xs leading-[1.45]">{stage.failure}</small>
          </span>
        </div>
      )}
      <section className="grid gap-2">
        <span className="text-2xs text-muted-foreground">{t("workflow.flowDesignWorkbench.upstreamDependencies")}</span>
        {stage.dependsOn?.length ? (
          <div className="flex flex-wrap gap-1.5">
            {stage.dependsOn.map((dependency) => (
              <code className="rounded-md bg-border-soft px-1.5 py-1 font-mono text-2xs leading-[1.35] text-console-secondary" key={dependency}>
                {dependency}
              </code>
            ))}
          </div>
        ) : (
          <small className="text-xs text-muted-foreground">{t("workflow.worknodeInspector.noUpstreamDependencies")}</small>
        )}
      </section>
      <section className="grid min-w-0 gap-2">
        <span className="text-2xs text-muted-foreground">{t("workflow.interface.input")}</span>
        <div className="grid gap-0.5">
          {inputs.slice(0, 3).map((input) => {
            const target = inputStageFileTarget(input, worknodes);
            return (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                aria-label={target ? t("workflow.worknodeInspector.openInputFileValue", { value1: target.path }) : t("workflow.worknodeInspector.openTaskInputValue", { value1: input })}
                className="grid h-auto min-h-8.5 w-full min-w-0 grid-cols-[18px_minmax(0,1fr)_14px] items-center justify-start gap-1.5 rounded-none border-b border-border-soft px-0 text-left font-normal text-muted-foreground hover:bg-transparent hover:text-foreground"
                key={input}
                onClick={() => (target && onOpenStageFile ? onOpenStageFile(target) : onOpenTaskContext())}
              >
                <BookOpenText size={14} />
                <code className="min-w-0 break-all font-mono text-2xs leading-[1.4] text-console-secondary">{input}</code>
                <ChevronRight size={13} />
              </Button>
            );
          })}
        </div>
      </section>
      <section className="grid min-w-0 gap-2">
        <span className="text-2xs text-muted-foreground">{t("workflow.interface.output")}</span>
        {outputs.length ? (
          <div className="grid min-w-0 gap-0.5">
            {outputs.slice(0, 3).map((output) => (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                aria-label={t("workflow.worknodeInspector.openOutputFileValue", { value1: output })}
                className="grid h-auto min-h-8.5 w-full min-w-0 grid-cols-[18px_minmax(0,1fr)_14px] items-center justify-start gap-1.5 rounded-none border-b border-border-soft px-0 text-left font-normal text-muted-foreground hover:bg-transparent hover:text-foreground"
                key={output}
                onClick={() => onOpenStageFile?.({ kind: "output", workNodeId: stage.id, path: output })}
              >
                <FileText size={14} />
                <code className="min-w-0 break-all font-mono text-2xs leading-[1.4] text-console-secondary">{output}</code>
                <ChevronRight size={13} />
              </Button>
            ))}
            {outputs.length > 3 && (
              <small className="pt-1 text-2xs text-muted-foreground">
                {t("workflow.worknodeInspector.and")}{" "}{outputs.length - 3} {t("workflow.worknodeInspector.moreOutputs")}</small>
            )}
          </div>
        ) : (
          <small className="text-xs text-muted-foreground">{t("workflow.worknodeInspector.noDeclaredOutputsForThisAttemptYet")}</small>
        )}
      </section>
      <section className="grid min-w-0 gap-2">
        <span className="text-2xs text-muted-foreground">{t("workflow.worknodeInspector.latestEvents")}</span>
        <code className="min-w-0 break-all whitespace-normal rounded-lg bg-foreground p-2.5 font-mono text-2xs leading-[1.55] text-border">
          {latestLabel}
        </code>
      </section>
    </div>
  );
}

function inputStageFileTarget(input: string, worknodes: StageSnapshot[]): StageFileTarget | undefined {
  if (input.startsWith("task.")) return undefined;
  const separator = input.indexOf(".");
  if (separator <= 0 || separator === input.length - 1) return undefined;
  const workNodeId = input.slice(0, separator);
  if (!worknodes.some((stage) => stage.id === workNodeId)) return undefined;
  return { kind: "input", workNodeId, path: input.slice(separator + 1) };
}

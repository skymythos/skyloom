import { Fragment, type ReactNode } from "react";
import { PageSection } from "../../components/product/page";
import { Disclosure } from "../../components/ui/disclosure";
import { classifySessionError, isCleanLocalizedError } from "../../lib/autopilot/session-error";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { useI18n } from "../../components/use-i18n";
import type { RunStepSummary } from "../../lib/fusion-agents/contract";
import { formatDurationMillis, formatRunCostWithBudget, formatStepModelLabel, formatTokenCount } from "../../lib/fusion-agents/run-format";
import type { MessageKey } from "../../lib/i18n";
import { RunStepAttempts } from "./run-step-attempts";
import { jsonDocument, ReadableDocument } from "./run-output-view";

function hasStepOutput(step: RunStepSummary): boolean {
  const output = step.output;
  if (!output) return false;
  if (Object.keys(output).some((key) => key !== "result" && key !== "files")) return true;
  if (jsonDocument(output.result)) return true;
  if (typeof output.result === "string" && output.result) return true;
  if ((output.files?.length ?? 0) > 0) return true;
  return output.result !== undefined && output.result !== null && output.result !== "";
}

function stepHasExpandableDetails(step: RunStepSummary): boolean {
  return Boolean(step.error || step.executionDigest || hasStepOutput(step) || (step.attempts?.length ?? 0) > 0);
}

function StepUsageCell({ step }: { step: RunStepSummary }) {
  const { locale } = useI18n();
  if (!step.usage) return <span className="text-muted-foreground">—</span>;
  return <span className="tabular-nums">{formatTokenCount(step.usage)} · {formatRunCostWithBudget(step.usage, 0, locale)}</span>;
}

function outputBody(output: NonNullable<RunStepSummary["output"]>): ReactNode {
  const document = jsonDocument(output.result);
  if (document) return <ReadableDocument value={document} />;
  if (typeof output.result === "string" && output.result) {
    return <pre className="overflow-x-auto whitespace-pre-wrap font-mono text-xs text-foreground">{output.result}</pre>;
  }
  const files = output.files ?? [];
  if (files.length > 0) return <OutputFiles files={files} />;
  if (output.result === undefined || output.result === null || output.result === "") return null;
  return <span className="text-sm text-foreground">{String(output.result)}</span>;
}

function StepOutput({ output }: { output: NonNullable<RunStepSummary["output"]> }) {
  const { t } = useI18n();
  const body = outputBody(output);
  const named = Object.fromEntries(Object.entries(output).filter(([key]) => key !== "result" && key !== "files"));
  if (!body && !Object.keys(named).length) return null;
  return (
    <div className="grid gap-1">
      <span className="text-xs font-semibold text-foreground">{t("agents.runs.detail.stepOutput")}</span>
      {body}
      {Object.keys(named).length > 0 && <ReadableDocument value={named} />}
    </div>
  );
}

function fileLabel(file: unknown, index: number): string {
  if (typeof file === "string" && file) return file;
  if (file && typeof file === "object") {
    const record = file as Record<string, unknown>;
    for (const key of ["name", "uri", "path"]) {
      const value = record[key];
      if (typeof value === "string" && value) return value;
    }
  }
  return String(index + 1);
}

function OutputFiles({ files }: { files: unknown[] }) {
  return (
    <ul className="grid gap-1 text-sm text-foreground">
      {files.map((file, index) => <li key={index}>{fileLabel(file, index)}</li>)}
    </ul>
  );
}

function StepDetailsDisclosure({ step }: { step: RunStepSummary }) {
  const { t } = useI18n();
  if (!stepHasExpandableDetails(step)) return null;
  return (
    <Disclosure title={`${t("agents.runs.detail.stepDetails")} · ${step.name}`} defaultOpen={step.status === "failed"} className="border-0 bg-transparent">
      <div className="grid gap-3">
        {step.error && (() => {
          const summary = isCleanLocalizedError(step.error) ? null : classifySessionError(step.error);
          return (
            <div className="grid gap-1">
              <span className="text-xs font-semibold text-destructive">{t("agents.runs.detail.stepError")}</span>
              <p className="text-xs text-destructive">{summary ? t(summary.headlineKey) : step.error}</p>
              {summary && (
                <Disclosure title={t("autopilot.sessionDetail.errorTechnicalDetails")} className="border-0 bg-transparent">
                  <pre className="overflow-x-auto whitespace-pre-wrap font-mono text-xs text-muted-foreground">{summary.technical}</pre>
                </Disclosure>
              )}
            </div>
          );
        })()}
        {step.executionDigest && <div className="grid gap-1">
          <span className="text-xs font-semibold text-foreground">{t("automation.managedAgent.executionDigest")}</span>
          <code className="break-all text-xs text-muted-foreground">{step.executionDigest}</code>
        </div>}
        {step.output && <StepOutput output={step.output} />}
        <RunStepAttempts step={step} />
      </div>
    </Disclosure>
  );
}

export function RunStepsSection({ steps, embedded = false }: { steps: RunStepSummary[]; embedded?: boolean }) {
  const { t } = useI18n();
  return (
    <PageSection title={embedded ? undefined : t("agents.runs.detail.steps")} variant={embedded ? "plain" : "separated"}>
      <Table className="text-xs">
        <TableHeader>
          <TableRow>
            <TableHead>{t("agents.runs.list.status")}</TableHead>
            <TableHead>{t("agents.term.step")}</TableHead>
            <TableHead>{t("agents.runs.detail.stepModel")}</TableHead>
            <TableHead>{t("agents.runs.detail.stepAttempt")}</TableHead>
            <TableHead>{t("agents.runs.detail.stepDuration")}</TableHead>
            <TableHead className="hidden @2xl:table-cell">{t("agents.runs.detail.stepUsage")}</TableHead>
            <TableHead className="hidden @3xl:table-cell">{t("agents.runs.detail.stepError")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {steps.map((step) => (
            <Fragment key={step.id}>
              <TableRow>
                <TableCell><span className="text-muted-foreground">{t(step.label as MessageKey)}</span></TableCell>
                <TableCell className="font-semibold">
                  {step.name}
                  {step.managedAgentRef && <span className="block max-w-48 truncate text-xs font-normal text-muted-foreground" title={step.executionDigest}>
                    {t("automation.managedAgent.versionLabel", { name: step.managedAgentRef.agentId, version: step.managedAgentRef.version })}
                  </span>}
                </TableCell>
                <TableCell className="max-w-40 truncate text-muted-foreground" title={formatStepModelLabel(step.configuredModel, step.model, t)}>
                  {formatStepModelLabel(step.configuredModel, step.model, t)}
                </TableCell>
                <TableCell className="tabular-nums">{step.attempt > 0 ? step.attempt : "—"}</TableCell>
                <TableCell className="tabular-nums">{step.durationMillis != null ? formatDurationMillis(step.durationMillis) : "—"}</TableCell>
                <TableCell className="hidden @2xl:table-cell"><StepUsageCell step={step} /></TableCell>
                <TableCell className="hidden @3xl:table-cell max-w-48 truncate text-destructive" title={step.error}>
                  {(() => { const s = classifySessionError(step.error); return s ? t(s.headlineKey) : "—"; })()}
                </TableCell>
              </TableRow>
              {stepHasExpandableDetails(step) && (
                <TableRow key={`${step.id}-details`} className="hover:bg-transparent">
                  <TableCell colSpan={7} className="bg-muted/20 py-2">
                    <StepDetailsDisclosure step={step} />
                  </TableCell>
                </TableRow>
              )}
            </Fragment>
          ))}
        </TableBody>
      </Table>
    </PageSection>
  );
}

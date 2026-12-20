import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Activity, ArrowRight, Maximize2 } from "lucide-react";
import { Link } from "react-router-dom";
import { getTaskObservabilityOverview, getTaskObservabilityTrace } from "../../lib/http-api";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { translate, type Translator } from "../../lib/i18n";
import type { ObservabilitySpan, StageSnapshot, StageStatus } from "../../lib/types";
import { cn } from "../../lib/utils";
import { PageSection, PageState } from "../product/page";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { Disclosure } from "../ui/disclosure";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../ui/table";
import { useI18n } from "../use-i18n";

export type StageFileTarget = { kind: "input" | "output"; workNodeId: string; path: string };

export function stageStatusLabels(t: Translator = (key, values) => translate("zh-CN", key, values)) {
  return {
    pending: t("workflow.worknodeInspector.waiting"),
    running: t("workflow.executionDagPresentation.running"),
    completed: t("environment.agentEnvironmentOnboarding.completed"),
    failed: t("task.taskListPage.failed"),
    superseded: t("workflow.stageNode.supersededByANewExecution"),
  };
}

export function canResume(status: StageStatus) {
  return status === "running" || status === "completed" || status === "failed";
}

export function formatStageStart(value?: string, locale: string = "zh-CN") {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime()) || date.getTime() === 0) return "—";
  return new Intl.DateTimeFormat(locale, {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  }).format(date);
}

export function formatStageDuration(value?: number, status?: StageStatus) {
  if (value === undefined || value < 0 || (value === 0 && status === "pending")) return "—";
  if (value < 1000) return `${value}ms`;
  const seconds = value / 1000;
  return seconds < 60 ? `${seconds.toFixed(1)}s` : `${Math.floor(seconds / 60)}m ${Math.round(seconds % 60)}s`;
}

export function StageTrace({ workspaceId, taskId, stage }: { workspaceId: string; taskId: string; stage: StageSnapshot }) {
  const { t, locale } = useI18n();
  const overviewQuery = useQuery({
    queryKey: ["task-observability-overview", workspaceId, taskId],
    queryFn: () => getTaskObservabilityOverview(workspaceId, taskId),
    refetchInterval: adaptivePollInterval({ baseMs: 2_500, maxMs: 20_000, when: () => stage.status === "running" }),
  });
  const traceQuery = useQuery({
    queryKey: ["task-observability-trace", workspaceId, taskId],
    queryFn: () => getTaskObservabilityTrace(workspaceId, taskId),
    refetchInterval: adaptivePollInterval({ baseMs: 2_500, maxMs: 20_000, when: () => stage.status === "running" }),
  });
  const attempt = stage.attempt ?? 1;
  const rollup = overviewQuery.data?.worknodes.find((item) => item.workNodeId === stage.id);
  const spans = (traceQuery.data?.spans ?? []).filter(
    (span) => span.workNodeId === stage.id && span.attempt === attempt,
  );
  if (overviewQuery.isLoading || traceQuery.isLoading)
    return <PageState kind="loading" title={t("workflow.worknodeInspector.loadingActualAttemptTrace")} />;
  if (!rollup || !spans.length)
    return (
      <PageState
        kind="empty"
        title={t("workflow.worknodeInspector.traceTemporarilyUnavailable")}
        description={t("workflow.worknodeInspector.thisAttemptHasNoStructuredAgentTelemetry")}
      />
    );
  const tokens =
    rollup.tokens.input + rollup.tokens.output + rollup.tokens.reasoning + rollup.tokens.cacheRead + rollup.tokens.cacheWrite;
  return (
    <section className="min-w-0 text-foreground" aria-label={t("workflow.worknodeInspector.attemptTraceDetails")} data-slot="trace-panel">
      <header className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 py-3">
        <span className="inline-flex shrink-0 items-center gap-2 text-xs font-medium">
          <Activity size={14} />
          {t("workflow.interface.attempt")}{" "}{attempt} · Trace ID
        </span>
        <code className="min-w-0 flex-1 truncate font-mono text-2xs text-muted-foreground" title={traceQuery.data?.traceId}>
          {traceQuery.data?.traceId}
        </code>
      </header>
      <dl className="grid grid-cols-4 gap-x-4 border-y border-border py-3 [&>div]:min-w-0" data-slot="trace-summary">
        <div>
          <dt className="text-2xs text-muted-foreground">{t("observe.analytics.duration")}</dt>
          <dd className="mt-1 text-sm font-semibold tabular-nums">{formatTraceDuration(rollup.durationMs)}</dd>
        </div>
        <div>
          <dt className="text-2xs text-muted-foreground">{t("workflow.worknodeInspector.agentTurns")}</dt>
          <dd className="mt-1 text-sm font-semibold tabular-nums">{formatTraceCount(rollup.agentTurns, locale)}</dd>
        </div>
        <div>
          <dt className="text-2xs text-muted-foreground">{t("observe.executionMetrics.toolCalls")}</dt>
          <dd className="mt-1 text-sm font-semibold tabular-nums">{formatTraceCount(rollup.toolCalls, locale)}</dd>
        </div>
        <div>
          <dt className="text-2xs text-muted-foreground">Token</dt>
          <dd className="mt-1 text-sm font-semibold tabular-nums">{formatTraceCount(tokens, locale)}</dd>
        </div>
      </dl>
      <PageSection
        className="border-t-0 pt-3"
        title={t("workflow.worknodeInspector.agentCalls")}
        actions={<span className="text-2xs text-muted-foreground">{spans.length} {t("workflow.interface.spans")}</span>}
      >
        <Table className="table-fixed text-xs" aria-label={t("workflow.worknodeInspector.attemptValueAgentCallTrace", { value1: attempt })} tabIndex={0}>
          <TableHeader>
            <TableRow>
              <TableHead scope="col" className="w-1/2">{t("observe.traceExplorer.callHierarchy")}</TableHead>
              <TableHead scope="col">{t("observe.analytics.model")} / {t("workflow.detail.tool")}</TableHead>
              <TableHead scope="col" className="w-24 text-right">{t("observe.analytics.duration")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {spans.map((span) => (
              <TableRow key={span.id} data-state={span.status}>
                <TableCell>
                  <span className={cn("flex min-w-0 items-start gap-2", attemptSpanIndent[Math.min(attemptSpanDepth(span, spans), attemptSpanIndent.length - 1)])}>
                    <i className="mt-1.5 size-1.5 shrink-0 rounded-full bg-muted-foreground" aria-hidden="true" />
                    <span className="min-w-0">
                      <strong className="block truncate font-medium" title={span.name}>{span.name}</strong>
                      <small className="block truncate text-2xs text-muted-foreground" title={span.sessionId || span.toolCallId}>
                        {span.sessionId || span.toolCallId || span.attributes["gen_ai.tool.name"] || t("workflow.detail.agentRuntime")}
                      </small>
                    </span>
                  </span>
                </TableCell>
                <TableCell className="truncate font-mono text-2xs text-muted-foreground" title={span.modelId || span.attributes["gen_ai.tool.name"]}>
                  {span.modelId || span.attributes["gen_ai.tool.name"] || "—"}
                </TableCell>
                <TableCell className="text-right font-mono text-2xs text-muted-foreground tabular-nums">
                  {formatTraceDuration(span.durationMs)}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </PageSection>
      <footer className="flex flex-wrap gap-4 border-t border-border py-3 text-xs">
        <Link className="rounded-sm text-info outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring" to={`/w/${workspaceId}/tasks/${taskId}/observability?tab=metrics`}>
          {t("workflow.worknodeInspector.viewMetrics")}</Link>
        <Link
          className="inline-flex items-center gap-1 rounded-sm text-info outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
          to={`/w/${workspaceId}/tasks/${taskId}/observability?tab=trace&stage=${encodeURIComponent(stage.id)}&attempt=${attempt}`}
        >
          {t("workflow.worknodeInspector.viewFullTrace")}{" "}<ArrowRight size={13} />
        </Link>
      </footer>
    </section>
  );
}

// 固定 Tailwind 类名让生产构建生成缩进；限制深层缩进，保留窄工作面中的调用名称。
const attemptSpanIndent = ["pl-0", "pl-4", "pl-8", "pl-12", "pl-16", "pl-20", "pl-24", "pl-28", "pl-32"];

function attemptSpanDepth(span: ObservabilitySpan, spans: ObservabilitySpan[]) {
  let depth = 0;
  let parent = span.parentId;
  const seen = new Set<string>();
  while (parent && !seen.has(parent)) {
    seen.add(parent);
    const value = spans.find((item) => item.id === parent);
    if (!value) break;
    depth++;
    parent = value.parentId;
  }
  return depth;
}

function formatTraceDuration(value: number) {
  return value < 1000 ? `${value}ms` : `${(value / 1000).toFixed(1)}s`;
}

function formatTraceCount(value: number, locale: string = "zh-CN") {
  return new Intl.NumberFormat(locale).format(value);
}

function privateSystemPromptNotice(t: Translator = (key, values) => translate("zh-CN", key, values)) {
  return t("workflow.worknodeInspector.platformRuntimeInstructionsBelongToThePrivate");
}

function PromptPreview({ kind, title, content, subdued = false }: { kind: "user" | "system"; title: string; content: string; subdued?: boolean }) {
  const { t } = useI18n();
  const [dialogOpen, setDialogOpen] = useState(false);
  return (
    <>
      <div className="grid min-w-0 gap-2">
        <pre
          className={cn(
            "line-clamp-[10] min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]",
            subdued ? "font-ui text-xs leading-5 text-console-secondary" : "font-mono text-2xs leading-5 text-foreground",
          )}
          data-prompt-kind={kind}
          data-slot="prompt-preview"
        >{content}</pre>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="h-7 min-h-7 justify-self-start rounded-lg px-2 text-2xs"
          aria-label={t("workflow.worknodeInspector.expandFullValueText", { value1: title })}
          onClick={() => setDialogOpen(true)}
        >
          <Maximize2 size={13} />
          {t("workflow.worknodeInspector.expandFullText")}</Button>
      </div>
      <Dialog
        open={dialogOpen}
        title={t("workflow.worknodeInspector.fullValueText", { value1: title })}
        eyebrow={t("workflow.interface.worknodeAgent")}
        className="w-[min(56rem,calc(100vw-2rem))]"
        bodyClassName="bg-surface-subtle p-5"
        onClose={() => setDialogOpen(false)}
      >
        <pre
          className={cn(
            "min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere]",
            subdued ? "font-ui text-xs leading-6 text-console-secondary" : "font-mono text-xs leading-6 text-foreground",
          )}
          data-prompt-kind={kind}
          data-slot="prompt-full-text"
        >{content}</pre>
      </Dialog>
    </>
  );
}

export function Agent({ metadata, section = "all" }: { metadata: NonNullable<StageSnapshot["agent"]>; section?: "all" | "agent" | "capabilities" }) {
  const { t } = useI18n();
  const capabilityCount = metadata.skills.length + metadata.mcp.length + (metadata.subagents?.length ?? 0);
  const modelIdentity = [metadata.model.providerId, metadata.model.modelId].filter(Boolean).join("/");
  return (
    <article className="grid gap-4 text-foreground" aria-labelledby="agent-definition-title" data-slot="agent-definition">
      <header className="flex items-start justify-between gap-3 px-1 py-0.5">
        <div>
          <span className="text-2xs font-medium text-muted-foreground">{t("observe.executionMetrics.primaryAgent")}</span>
          <h2 id="agent-definition-title" className="mt-1 text-sm font-semibold text-foreground">
            {metadata.model.modelId || t("workflow.worknodeInspector.modelNotRecorded")}
          </h2>
          {modelIdentity && <code className="mt-1 block font-mono text-2xs text-muted-foreground">{modelIdentity}</code>}
        </div>
        <small className="pt-0.5 text-2xs text-muted-foreground">{capabilityCount} {t("workflow.worknodeInspector.capabilities")}</small>
      </header>
      {section !== "capabilities" && (
        <>
          <section className="grid gap-2" data-slot="agent-prompts">
            <Disclosure title={t("workflow.interface.userPrompt")} className="border-0 bg-surface-subtle [&>div]:border-0">
              <PromptPreview kind="user" title={t("workflow.interface.userPrompt")} content={metadata.prompt || t("workflow.worknodeInspector.noWorknodeUserPromptWasRecordedFor")} />
            </Disclosure>
            <Disclosure title={t("workflow.interface.systemPrompt")} className="border-0 bg-surface-subtle [&>div]:border-0">
              <PromptPreview kind="system" title={t("workflow.interface.systemPrompt")} content={privateSystemPromptNotice(t)} subdued />
            </Disclosure>
          </section>
          <section className="grid gap-2 px-1 pt-1" aria-labelledby="agent-subagents-title" data-slot="agent-subagents">
            <div className="flex items-center justify-between gap-3">
              <h3 id="agent-subagents-title" className="text-xs font-medium text-muted-foreground">{t("workflow.interface.subagents")}</h3>
              {metadata.subagents?.length ? <small className="text-3xs text-muted-foreground">{metadata.subagents.length} {t("observe.traceExplorer.items")}</small> : null}
            </div>
            {metadata.subagents?.length ? (
              <div className="grid gap-2">
                {metadata.subagents.map((item) => (
                  <div className="rounded-xl bg-surface-subtle px-3 py-2.5" key={item.name}>
                    <div className="flex items-start justify-between gap-2">
                      <strong className="text-xs text-foreground">{item.name}</strong>
                      <code className="text-3xs text-muted-foreground">
                        {item.modelInheritFrom ? t("workflow.detail.modelValue1", { value1: item.modelInheritFrom }) : t("workflow.worknodeInspector.dedicatedModel")}
                      </code>
                    </div>
                    {item.description && <p className="mt-1 text-2xs leading-5 text-console-secondary">{item.description}</p>}
                    {item.prompt && (
                      <pre className="mt-2 max-h-24 overflow-auto whitespace-pre-wrap border-l border-border pl-2 font-mono text-3xs leading-4 text-console-secondary">
                        {item.prompt}
                      </pre>
                    )}
                  </div>
                ))}
              </div>
            ) : (
              <p className="text-xs text-muted-foreground">{t("workflow.worknodeInspector.thisWorknodeDeclaresNoSubagents")}</p>
            )}
          </section>
        </>
      )}
      {section !== "agent" && (
        <section className={cn("grid gap-4 px-1", section === "all" && "border-t border-border-soft pt-4")} aria-labelledby="agent-capabilities-title" data-slot="agent-capabilities">
          <h3 id="agent-capabilities-title" className="text-sm font-semibold text-foreground">{t("workflow.worknodeInspector.executionCapabilities")}</h3>
          <div>
            <span className="text-2xs font-medium text-muted-foreground">{t("workflow.interface.skills")}</span>
            {metadata.skills.length ? (
              <div className="mt-2 flex flex-wrap gap-2">
                {metadata.skills.map((item) => (
                  <code className="rounded-lg bg-muted px-2 py-1 font-mono text-2xs text-console-secondary" key={`skill-${item.name}-${item.version}`}>
                    {capabilityIdentity(item)}
                  </code>
                ))}
              </div>
            ) : (
              <p className="mt-2 text-xs text-muted-foreground">{t("workflow.worknodeInspector.noSkillBound")}</p>
            )}
          </div>
          <div>
            <span className="text-2xs font-medium text-muted-foreground">MCP</span>
            {metadata.mcp.length ? (
              <div className="mt-2 flex flex-wrap gap-2">
                {metadata.mcp.map((item) => (
                  <code className="rounded-lg bg-muted px-2 py-1 font-mono text-2xs text-console-secondary" key={`mcp-${item.name}-${item.version}`}>
                    {capabilityIdentity(item)}
                  </code>
                ))}
              </div>
            ) : (
              <p className="mt-2 text-xs text-muted-foreground">{t("workflow.worknodeInspector.noMcpBound")}</p>
            )}
          </div>
        </section>
      )}
    </article>
  );
}

export function recordedAgent(metadata?: StageSnapshot["agent"]): metadata is NonNullable<StageSnapshot["agent"]> {
  return Boolean(metadata?.model?.modelId || metadata?.runtime?.id);
}

function capabilityIdentity(capability: { name: string; version: string }) {
  return capability.version ? `${capability.name}@${capability.version}` : capability.name;
}

export function AgentConfigurationUnavailable() {
  const { t } = useI18n();
  return (
    <article className="rounded-2xl border border-border bg-surface-raised p-4 text-foreground" aria-labelledby="agent-definition-title" data-slot="agent-definition" data-state="unavailable">
      <header className="flex items-start justify-between gap-3">
        <div>
          <span className="text-2xs font-semibold tracking-[0.12em] text-muted-foreground">{t("workflow.worknodeInspector.agentConfiguration")}</span>
          <h2 id="agent-definition-title" className="mt-1 text-sm font-semibold text-foreground">{t("workflow.worknodeInspector.executionConfigurationNotRecorded")}</h2>
        </div>
        <small className="text-xs text-muted-foreground">{t("workflow.worknodeInspector.historicalData")}</small>
      </header>
      <p className="mt-3 text-xs leading-5 text-console-secondary">{t("workflow.worknodeInspector.thisWorknodeSnapshotHasNoFrozenModel")}</p>
    </article>
  );
}

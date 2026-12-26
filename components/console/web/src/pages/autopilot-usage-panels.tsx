import { ArrowRight, BarChart3, Eye, GitBranch, MessageSquare, X } from "lucide-react";
import { Link } from "react-router-dom";
import type { AutopilotManagedAgent, AutopilotSession } from "../api/generated/models";
import { SessionChannelLabel } from "../components/fusion-agents/session-channel-label";
import { compact, money } from "../components/observability/analytics";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { useI18n } from "../components/use-i18n";
import type { CoworkDashboard } from "../api/cowork";
import type { ObservabilityWorkspaceReport } from "../lib/observability-api";

export interface AgentUsageRow {
  agentId: string;
  agentName: string;
  sessionsCount: number;
  activeCount: number;
  pendingCount: number;
  turnCount: number;
  inputTokens: number;
  outputTokens: number;
  totalTokens: number;
}

function sessionStatusTone(status: string): "info" | "success" | "warning" | "approval" | "destructive" | "muted" | "default" {
  switch (status) {
    case "running":
    case "idle_warm":
      return "info";
    case "waiting_approval":
      return "approval";
    case "queued":
    case "waiting":
      return "warning";
    case "succeeded":
      return "success";
    case "failed":
      return "destructive";
    case "idle_cold":
    case "canceled":
      return "muted";
    default:
      return "default";
  }
}

export function AgentFocusBanner({
  workspaceId,
  agentId,
  agentName,
  onClear,
}: {
  workspaceId: string;
  agentId: string;
  agentName: string;
  onClear: () => void;
}) {
  const { t } = useI18n();
  const sessionsHref = `/w/${encodeURIComponent(workspaceId)}/agents/sessions?agentId=${encodeURIComponent(agentId)}`;
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-surface-subtle px-4 py-2.5 text-xs">
      <div className="flex flex-wrap items-center gap-2">
        <BarChart3 className="size-4 text-muted-foreground" aria-hidden="true" />
        <span className="font-semibold text-foreground">{t("autopilot.usage.agentFocusBanner", { name: agentName })}</span>
        <code className="font-mono text-muted-foreground">{agentId}</code>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button asChild variant="outline" size="sm">
          <Link to={sessionsHref}>
            {t("autopilot.usage.agentFocusSessions")}
            <ArrowRight className="size-3.5" aria-hidden="true" />
          </Link>
        </Button>
        <Button type="button" variant="ghost" size="sm" onClick={onClear}>
          <X className="size-3.5" aria-hidden="true" />
          {t("autopilot.usage.agentFocusClear")}
        </Button>
      </div>
    </div>
  );
}

export function UnifiedUsageKpiStrip({
  sessions,
  coworkData,
  observability,
  workload,
}: {
  sessions: AutopilotSession[];
  coworkData?: CoworkDashboard;
  observability?: ObservabilityWorkspaceReport;
  workload: "all" | "managed_agent" | "automation";
}) {
  const { t, locale } = useI18n();
  const obsSummary = observability?.summary;
  const sessionInput = sessions.reduce((acc, s) => acc + (s.inputTokens ?? 0), 0);
  const sessionOutput = sessions.reduce((acc, s) => acc + (s.outputTokens ?? 0), 0);

  const useObsTokens = Boolean(obsSummary && obsSummary.knownUsageRuns > 0);
  const inputTokens = useObsTokens ? obsSummary!.inputTokens : sessionInput;
  const outputTokens = useObsTokens ? obsSummary!.outputTokens : sessionOutput;
  const totalTokens = inputTokens + outputTokens;

  const pendingApprovals = sessions.filter((s) => s.status === "waiting_approval").length;
  const activeSessions = sessions.filter((s) => s.status === "running" || s.status === "queued").length;

  const automationTotal = coworkData?.total ?? 0;
  const automationRate = coworkData && (coworkData.succeeded + coworkData.failed) > 0
    ? ((100 * coworkData.succeeded) / (coworkData.succeeded + coworkData.failed)).toFixed(1)
    : null;

  return (
    <dl className="grid min-w-0 gap-x-5 gap-y-5 border-y border-border-soft py-5 grid-cols-2 @2xl:grid-cols-4">
      <div className="min-w-0">
        <dt className="text-sm text-muted-foreground">{t("autopilot.usage.kpiTotalTokens")}</dt>
        <dd className="mt-1.5 text-2xl font-semibold tabular-nums tracking-tight">
          {compact(totalTokens, locale)}
        </dd>
        <dd className="mt-1 text-xs text-muted-foreground tabular-nums">
          {t("autopilot.usage.kpiTokensHint", { input: compact(inputTokens, locale), output: compact(outputTokens, locale) })}
        </dd>
      </div>
      <div className="min-w-0">
        <dt className="text-sm text-muted-foreground">{t("autopilot.usage.kpiEstimatedCost")}</dt>
        <dd className="mt-1.5 text-2xl font-semibold tabular-nums tracking-tight">
          {obsSummary && (obsSummary.knownCostRuns > 0 || obsSummary.estimatedCostUsd > 0)
            ? money(obsSummary.estimatedCostUsd, locale)
            : t("observe.analytics.unknown")}
        </dd>
        <dd className="mt-1 text-xs text-muted-foreground">{t("autopilot.usage.kpiCostHint")}</dd>
      </div>
      {workload !== "automation" && (
        <div className="min-w-0">
          <dt className="text-sm text-muted-foreground">{t("autopilot.usage.kpiSessions")}</dt>
          <dd className="mt-1.5 text-2xl font-semibold tabular-nums tracking-tight">{sessions.length}</dd>
          <dd className="mt-1 text-xs text-muted-foreground">
            {t("autopilot.usage.kpiPendingHint", { pending: pendingApprovals, active: activeSessions })}
          </dd>
        </div>
      )}
      {workload !== "managed_agent" && (
        <div className="min-w-0">
          <dt className="text-sm text-muted-foreground">{t("autopilot.usage.kpiAutomations")}</dt>
          <dd className="mt-1.5 text-2xl font-semibold tabular-nums tracking-tight">
            {coworkData ? automationTotal : 0}
          </dd>
          <dd className="mt-1 text-xs text-muted-foreground">
            {automationRate ? t("autopilot.usage.kpiSuccessHint", { rate: automationRate }) : t("observe.analytics.unknown")}
          </dd>
        </div>
      )}
    </dl>
  );
}

export function ManagedAgentsLeaderboard({
  workspaceId,
  agents,
  sessions,
  onFocusAgent,
}: {
  workspaceId: string;
  agents: AutopilotManagedAgent[];
  sessions: AutopilotSession[];
  onFocusAgent: (agentId: string) => void;
}) {
  const { t, locale } = useI18n();
  const rows: AgentUsageRow[] = (() => {
    const map = new Map<string, AgentUsageRow>();
    for (const agent of agents) {
      map.set(agent.id, {
        agentId: agent.id,
        agentName: agent.name,
        sessionsCount: 0,
        activeCount: 0,
        pendingCount: 0,
        turnCount: 0,
        inputTokens: 0,
        outputTokens: 0,
        totalTokens: 0,
      });
    }
    for (const s of sessions) {
      const existing = map.get(s.agentId) ?? {
        agentId: s.agentId,
        agentName: s.agentName || s.agentSlug || s.agentId,
        sessionsCount: 0,
        activeCount: 0,
        pendingCount: 0,
        turnCount: 0,
        inputTokens: 0,
        outputTokens: 0,
        totalTokens: 0,
      };
      if (s.agentName && existing.agentName === existing.agentId) {
        existing.agentName = s.agentName;
      }
      const inTok = s.inputTokens ?? 0;
      const outTok = s.outputTokens ?? 0;
      existing.sessionsCount += 1;
      if (s.status === "running" || s.status === "queued") existing.activeCount += 1;
      if (s.status === "waiting_approval") existing.pendingCount += 1;
      existing.turnCount += s.turnCount;
      existing.inputTokens += inTok;
      existing.outputTokens += outTok;
      existing.totalTokens += inTok + outTok;
      map.set(s.agentId, existing);
    }
    return [...map.values()].sort((a, b) => b.totalTokens - a.totalTokens || b.sessionsCount - a.sessionsCount);
  })();

  return (
    <section className="min-w-0 border-t border-border-soft pt-5" aria-labelledby="managed-agent-leaderboard-heading">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h2 id="managed-agent-leaderboard-heading" className="text-base font-semibold">
          {t("autopilot.usage.leaderboardTitle")}
        </h2>
        <Link
          to={`/w/${encodeURIComponent(workspaceId)}/agents/managed`}
          className="inline-flex items-center gap-1 text-xs font-medium text-muted-foreground hover:underline"
        >
          {t("autopilot.nav.managedAgents")}
          <ArrowRight className="size-3.5" aria-hidden="true" />
        </Link>
      </div>
      {rows.length === 0 ? (
        <p className="py-4 text-xs text-muted-foreground">{t("autopilot.usage.leaderboardEmpty")}</p>
      ) : (
        <Table className="text-xs">
          <TableHeader>
            <TableRow>
              <TableHead>{t("autopilot.sessions.colAgent")}</TableHead>
              <TableHead className="text-right">{t("autopilot.agents.columnSessions")}</TableHead>
              <TableHead className="text-right">{t("autopilot.sessions.colTurns")}</TableHead>
              <TableHead className="text-right">{t("autopilot.agents.columnUsage")}</TableHead>
              <TableHead className="text-right">{t("autopilot.agents.columnActions")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((row) => (
              <TableRow key={row.agentId}>
                <TableCell>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="h-auto px-0 py-0 text-left font-semibold hover:bg-transparent hover:underline"
                    onClick={() => onFocusAgent(row.agentId)}
                  >
                    {row.agentName}
                  </Button>
                  <code className="block font-mono text-xs text-muted-foreground">{row.agentId}</code>
                </TableCell>
                <TableCell className="text-right tabular-nums">
                  <span>{row.sessionsCount}</span>
                  {row.pendingCount > 0 && (
                    <Badge tone="approval" className="ml-2">{t("autopilot.agents.sessionsPendingHint", { count: row.pendingCount })}</Badge>
                  )}
                </TableCell>
                <TableCell className="text-right tabular-nums">{row.turnCount}</TableCell>
                <TableCell className="text-right font-mono tabular-nums">
                  {compact(row.totalTokens, locale)}
                </TableCell>
                <TableCell className="text-right">
                  <TableActions>
                    <TableActionButton onClick={() => onFocusAgent(row.agentId)}>
                      <BarChart3 aria-hidden="true" />
                      {t("autopilot.agents.viewUsage")}
                    </TableActionButton>
                    <TableActionButton asChild>
                      <Link to={`/w/${encodeURIComponent(workspaceId)}/agents/sessions?agentId=${encodeURIComponent(row.agentId)}`}>
                        <MessageSquare aria-hidden="true" />
                        {t("autopilot.agents.viewSessions")}
                      </Link>
                    </TableActionButton>
                  </TableActions>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </section>
  );
}

export function ManagedSessionsUsageTable({
  workspaceId,
  sessions,
  agents,
  returnSearch,
}: {
  workspaceId: string;
  sessions: AutopilotSession[];
  agents: AutopilotManagedAgent[];
  returnSearch: string;
}) {
  const { t, locale } = useI18n();
  const agentMap = new Map(agents.map((a) => [a.id, a]));
  const sorted = [...sessions].sort((a, b) => {
    const aPending = a.status === "waiting_approval" ? 1 : 0;
    const bPending = b.status === "waiting_approval" ? 1 : 0;
    if (aPending !== bPending) return bPending - aPending;
    const aTok = (a.inputTokens ?? 0) + (a.outputTokens ?? 0);
    const bTok = (b.inputTokens ?? 0) + (b.outputTokens ?? 0);
    if (aTok !== bTok) return bTok - aTok;
    return Date.parse(b.updatedAt) - Date.parse(a.updatedAt);
  }).slice(0, 20);

  return (
    <section className="min-w-0 border-t border-border-soft pt-5" aria-labelledby="managed-sessions-usage-heading">
      <div className="mb-3">
        <h2 id="managed-sessions-usage-heading" className="text-base font-semibold">
          {t("autopilot.usage.sessionsTitle")}
        </h2>
        <p className="mt-1 text-xs text-muted-foreground">{t("autopilot.usage.sessionsHint")}</p>
      </div>
      {sorted.length === 0 ? (
        <p className="py-4 text-xs text-muted-foreground">{t("autopilot.usage.sessionsEmpty")}</p>
      ) : (
        <Table className="text-xs">
          <TableHeader>
            <TableRow>
              <TableHead>{t("autopilot.sessions.colSession")}</TableHead>
              <TableHead>{t("autopilot.sessions.colAgent")}</TableHead>
              <TableHead>{t("autopilot.sessions.colChannel")}</TableHead>
              <TableHead className="text-right">{t("autopilot.sessions.colTurns")}</TableHead>
              <TableHead className="text-right">{t("autopilot.agents.columnUsage")}</TableHead>
              <TableHead>{t("autopilot.sessions.colStatus")}</TableHead>
              <TableHead className="text-right">{t("autopilot.sessions.colActions")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {sorted.map((s) => {
              const agentName = s.agentName || agentMap.get(s.agentId)?.name || s.agentSlug;
              const totalTok = (s.inputTokens ?? 0) + (s.outputTokens ?? 0);
              const detailHref = `/w/${encodeURIComponent(workspaceId)}/agents/sessions/${encodeURIComponent(s.id)}?from=usage`;
              const traceHref = `/w/${encodeURIComponent(workspaceId)}/agents/sessions/${encodeURIComponent(s.id)}?from=usage&tab=trace`;
              return (
                <TableRow key={s.id}>
                  <TableCell className="min-w-44 whitespace-normal">
                    <Link
                      to={detailHref}
                      state={{ returnSearch }}
                      className="block font-medium hover:underline focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft"
                    >
                      {s.summary?.trim() || t("autopilot.sessions.noSummary")}
                    </Link>
                    <code className="font-mono text-xs text-muted-foreground">{s.id}</code>
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    <span className="font-semibold">{agentName}</span>{" "}
                    <span className="text-muted-foreground">{t("autopilot.common.versionTag", { version: s.agentVersion })}</span>
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    <SessionChannelLabel channel={s.channel} />
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{s.turnCount}</TableCell>
                  <TableCell className="text-right font-mono tabular-nums">
                    {compact(totalTok, locale)}
                  </TableCell>
                  <TableCell>
                    <Badge tone={sessionStatusTone(s.status)}>{s.status}</Badge>
                  </TableCell>
                  <TableCell className="text-right">
                    <TableActions>
                      <TableActionButton asChild>
                        <Link to={detailHref} state={{ returnSearch }}>
                          <Eye aria-hidden="true" />
                          {t("autopilot.usage.actionDetail")}
                        </Link>
                      </TableActionButton>
                      <TableActionButton asChild>
                        <Link to={traceHref} state={{ returnSearch }}>
                          <GitBranch aria-hidden="true" />
                          {t("autopilot.usage.actionTrace")}
                        </Link>
                      </TableActionButton>
                    </TableActions>
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
    </section>
  );
}

import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { BarChart3, MessageSquare, MoreHorizontal, Pencil, Play, Plus, Rocket, Trash2 } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router-dom";
import type { AutopilotManagedAgent } from "../../api/generated/models";
import { ManagedAgentDeleteDialog } from "../../components/fusion-agents/managed-agent-delete-dialog";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { FilterSelect, ResourceTable, RowActions, usePagination } from "../../components/fusion-agents/resource-table";
import { compact } from "../../components/observability/analytics";
import { PageFrame, PageHeader } from "../../components/product/page";
import { QueryState } from "../../components/query-state";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../components/ui/dropdown-menu";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { useI18n } from "../../components/use-i18n";
import { useAutopilotAgents, useAutopilotSessions } from "../../lib/autopilot/queries";
import { useCurrentIdentity } from "../../lib/auth-api";
import { canDeleteByOwnership } from "../../lib/permissions";
import { colleagueApi } from "../../lib/colleague-api";
import { useEnvironments } from "../../lib/fusion-agents/api-context";
import { formatDateTime } from "../../lib/i18n";

type PublishFilter = "all" | "published" | "draft";

interface AgentSessionMetrics {
  total: number;
  active: number;
  pending: number;
  inputTokens: number;
  outputTokens: number;
  totalTokens: number;
}

export function ManagedAgentsPage() {
  const { t, language } = useI18n();
  const { workspaceId = "" } = useParams();
  const navigate = useNavigate();
  const href = useAgentsHref();
  const agentsQuery = useAutopilotAgents(workspaceId);
  const sessionsQuery = useAutopilotSessions(workspaceId);
  const envsQuery = useEnvironments();
  const identity = useCurrentIdentity();
  const hasEmployeeAgents = (agentsQuery.data ?? []).some((agent) => Boolean(agent.employeeSource || (agent.sourceMode === "employee" && agent.employeeRefId)));
  const employeeNamesQuery = useQuery({
    queryKey: ["managed-agents-employee-names", workspaceId, identity.data?.userId],
    queryFn: ({ signal }) => colleagueApi.list({ ownerId: identity.data?.userId ?? "", workspaceId, page: 1, size: 100, kind: "professional" }, signal),
    enabled: Boolean(workspaceId && identity.data?.userId && hasEmployeeAgents),
    staleTime: 60_000,
    retry: false,
  });
  const employeeNameMap = useMemo(
    () => new Map((employeeNamesQuery.data?.items ?? []).map((item) => [item.id, item.name])),
    [employeeNamesQuery.data],
  );

  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<PublishFilter>("all");
  const [removing, setRemoving] = useState<AutopilotManagedAgent | null>(null);

  const dashboardHref = (query = "") => `/w/${encodeURIComponent(workspaceId)}/cowork/dashboard${query ? `?${query}` : ""}`;
  const envMap = new Map((envsQuery.data ?? []).map((env) => [env.id, env.name]));
  const metricsByAgent = useMemo(() => {
    const map = new Map<string, AgentSessionMetrics>();
    for (const s of sessionsQuery.data ?? []) {
      const current = map.get(s.agentId) ?? { total: 0, active: 0, pending: 0, inputTokens: 0, outputTokens: 0, totalTokens: 0 };
      const inputTokens = s.inputTokens ?? 0;
      const outputTokens = s.outputTokens ?? 0;
      current.total += 1;
      if (s.status === "running" || s.status === "queued") current.active += 1;
      if (s.status === "waiting_approval") current.pending += 1;
      current.inputTokens += inputTokens;
      current.outputTokens += outputTokens;
      current.totalTokens += inputTokens + outputTokens;
      map.set(s.agentId, current);
    }
    return map;
  }, [sessionsQuery.data]);

  const needle = search.trim().toLowerCase();
  const rows = (agentsQuery.data ?? []).filter((agent) => {
    const published = (agent.publishedVersion ?? 0) > 0;
    if (filter === "published" && !published) return false;
    if (filter === "draft" && published) return false;
    if (!needle) return true;
    return agent.name.toLowerCase().includes(needle) || agent.slug.toLowerCase().includes(needle) || agent.id.toLowerCase().includes(needle);
  });
  const pager = usePagination(rows, `${needle}|${filter}`);
  const filtered = (Boolean(needle) || filter !== "all") && Boolean(agentsQuery.data?.length);
  const headerActions = (
    <div className="flex flex-wrap items-center gap-2">
      <Button asChild variant="outline">
        <Link to={dashboardHref("workload=managed_agent")}>
          <BarChart3 className="size-4" aria-hidden="true" />
          {t("autopilot.agents.viewOverallUsage")}
        </Link>
      </Button>
      <Button onClick={() => navigate(href("managed/new"))}>
        <Plus className="size-4" aria-hidden="true" />
        {t("autopilot.agents.create")}
      </Button>
    </div>
  );

  return (
    <PageFrame className="grid grid-cols-1 content-start">
        <PageHeader title={t("autopilot.agents.title")} description={t("autopilot.agents.description")} actions={headerActions} />
        <ResourceTable
          label={t("autopilot.agents.title")}
          search={search}
          onSearch={setSearch}
          searchPlaceholder={t("autopilot.agents.searchPlaceholder")}
          pager={pager}
          filter={
            <FilterSelect
              label={t("autopilot.agents.filterStatus")}
              value={filter}
              options={[
                { value: "all", label: t("autopilot.agents.filterAll") },
                { value: "published", label: t("autopilot.agents.filterPublished") },
                { value: "draft", label: t("autopilot.agents.filterDraft") },
              ]}
              onChange={setFilter}
            />
          }
        >
          <QueryState
            query={agentsQuery}
            isEmpty={rows.length === 0}
            empty={{ title: t("autopilot.agents.empty"), hideAvatar: true }}
            filteredEmpty={filtered ? { title: t("autopilot.agents.emptyNoMatch"), onClear: () => { setSearch(""); setFilter("all"); } } : undefined}
          >
            <Table className="min-w-240 text-xs">
              <TableHeader>
                <TableRow>
                  <TableHead>{t("autopilot.agents.columnName")}</TableHead>
                  <TableHead>{t("autopilot.agents.columnSource")}</TableHead>
                  <TableHead>{t("autopilot.agents.columnVersion")}</TableHead>
                  <TableHead>{t("autopilot.agents.columnEnvironment")}</TableHead>
                  <TableHead>{t("autopilot.agents.columnChannels")}</TableHead>
                  <TableHead>{t("autopilot.agents.columnSessions")}</TableHead>
                  <TableHead>{t("autopilot.agents.columnUsage")}</TableHead>
                  <TableHead>{t("autopilot.agents.columnUpdated")}</TableHead>
                  <TableHead className="w-38 text-right">{t("autopilot.agents.columnActions")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {pager.rows.map((agent) => {
                  const metrics = metricsByAgent.get(agent.id);
                  const sessionsTo = href(`sessions?agentId=${encodeURIComponent(agent.id)}`);
                  const usageTo = dashboardHref(`workload=managed_agent&targetId=${encodeURIComponent(agent.id)}`);
                  const sourceLabel = agent.employeeSource || (agent.sourceMode === "employee" && agent.employeeRefId)
                    ? t("autopilot.agents.sourceEmployee", {
                        id: employeeNameMap.get(agent.employeeSource?.employeeId ?? agent.employeeRefId ?? "") ?? (agent.employeeSource?.employeeId ?? agent.employeeRefId ?? "").slice(0, 8),
                      })
                    : t("autopilot.agents.sourceDirect");
                  return (
                  <TableRow key={agent.id}>
                    <TableCell className="min-w-36 max-w-52 whitespace-normal">
                      <Link to={href(`managed/${agent.id}`)} className="font-semibold hover:underline focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft">
                        {agent.name}
                      </Link>
                      <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 font-mono text-xs text-muted-foreground">
                        <code>{agent.id}</code>
                        {agent.slug && agent.slug !== agent.id && (
                          <span>{t("autopilot.agents.slugLabel", { slug: agent.slug })}</span>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="max-w-40">
                      <span className="block truncate" title={sourceLabel}>{sourceLabel}</span>
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap items-center gap-1.5">
                        {agent.publishedVersion
                          ? <Badge tone="success">{t("autopilot.agents.versionPublished", { version: agent.publishedVersion })}</Badge>
                          : <Badge tone="muted">{t("autopilot.agents.versionDraftOnly")}</Badge>}
                        {agent.publishedVersion && agent.hasDraftChanges && (
                          <Badge tone="warning">{t("autopilot.agents.versionDraftChanges")}</Badge>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="max-w-40">
                      {agent.environmentId ? (
                        <span className="block truncate" title={envMap.get(agent.environmentId) ?? agent.environmentId}>
                          {envMap.get(agent.environmentId) ?? agent.environmentId}
                        </span>
                      ) : "—"}
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap items-center gap-1.5">
                        {agent.channels.openApiEnabled && <Badge tone="info">{t("autopilot.agents.channelOpenAPI")}</Badge>}
                        {(agent.channels.imBindings ?? []).filter((b) => b.enabled).map((b) => (
                          <Badge key={b.provider} tone="default">{t("autopilot.agents.channelIM", { provider: b.provider })}</Badge>
                        ))}
                        {!agent.channels.openApiEnabled && agent.channels.imEnabled && !(agent.channels.imBindings?.length) && (
                          <Badge tone="default">{t("autopilot.agents.channelIM", { provider: agent.channels.imProvider || "IM" })}</Badge>
                        )}
                        {!agent.channels.openApiEnabled && !agent.channels.imEnabled && !(agent.channels.imBindings?.some((b) => b.enabled)) && (
                          <span className="text-muted-foreground">{t("autopilot.agents.channelNone")}</span>
                        )}
                      </div>
                    </TableCell>
                    <TableCell>
                      <Link to={sessionsTo} className="inline-flex flex-col gap-0.5 hover:underline focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft">
                        <span className="font-medium tabular-nums">
                          {metrics ? t("autopilot.agents.sessionsCount", { count: metrics.total }) : t("autopilot.agents.sessionsEmpty")}
                        </span>
                        {metrics && metrics.pending > 0 ? (
                          <span className="text-approval">{t("autopilot.agents.sessionsPendingHint", { count: metrics.pending })}</span>
                        ) : metrics && metrics.active > 0 ? (
                          <span className="text-info">{t("autopilot.agents.sessionsActiveHint", { count: metrics.active })}</span>
                        ) : null}
                      </Link>
                    </TableCell>
                    <TableCell>
                      <Link to={usageTo} className="inline-flex flex-col gap-0.5 hover:underline focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft">
                        <span className="font-medium tabular-nums">
                          {metrics && metrics.totalTokens > 0 ? t("autopilot.sessions.tokensShort", { total: compact(metrics.totalTokens) }) : "—"}
                        </span>
                        {metrics && metrics.totalTokens > 0 && (
                          <span className="text-muted-foreground tabular-nums">
                            {t("autopilot.agents.tokensInOut", { input: compact(metrics.inputTokens), output: compact(metrics.outputTokens) })}
                          </span>
                        )}
                      </Link>
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-muted-foreground">
                      {formatDateTime(language, agent.updatedAt)}
                    </TableCell>
                    <TableCell>
                      <RowActions
                        variant="icon-group"
                        primary={
                          <div className="flex items-center justify-end gap-0.5">
                            <Button asChild variant="ghost" size="icon" title={t("autopilot.agents.viewSessions")}>
                              <Link to={sessionsTo} aria-label={`${t("autopilot.agents.viewSessions")} ${agent.name}`}>
                                <MessageSquare className="size-4" aria-hidden="true" />
                              </Link>
                            </Button>
                            <Button asChild variant="ghost" size="icon" title={t("autopilot.agents.viewUsage")}>
                              <Link to={usageTo} aria-label={`${t("autopilot.agents.viewUsage")} ${agent.name}`}>
                                <BarChart3 className="size-4" aria-hidden="true" />
                              </Link>
                            </Button>
                            <Button variant="ghost" size="icon" title={t("autopilot.agents.actionEdit")} aria-label={`${t("autopilot.agents.actionEdit")} ${agent.name}`} onClick={() => navigate(href(`managed/${agent.id}?tab=config`))}>
                              <Pencil className="size-4" aria-hidden="true" />
                            </Button>
                          </div>
                        }
                        menu={
                          <DropdownMenu>
                            <DropdownMenuTrigger asChild>
                              <Button variant="ghost" size="icon" aria-label={`${t("autopilot.agents.columnActions")} ${agent.name}`}>
                                <MoreHorizontal className="size-4" aria-hidden="true" />
                              </Button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end">
                              <DropdownMenuItem onSelect={() => navigate(href(`managed/${agent.id}?tab=config`))}>
                                <Rocket className="size-4" aria-hidden="true" />
                                {t("autopilot.agents.actionPublish")}
                              </DropdownMenuItem>
                              <DropdownMenuItem disabled={!agent.publishedVersion} onSelect={() => navigate(href(`sessions?agentId=${encodeURIComponent(agent.id)}`))}>
                                <Play className="size-4" aria-hidden="true" />
                                {t("autopilot.agents.actionStartSession")}
                              </DropdownMenuItem>
                              <DropdownMenuItem
                                variant="destructive"
                                disabled={!canDeleteByOwnership(identity.data, workspaceId, "agent.managed:delete_any", "agent.managed:delete_own", agent.createdBy).allowed}
                                onSelect={() => setRemoving(agent)}
                              >
                                <Trash2 className="size-4" aria-hidden="true" />
                                {t("autopilot.agents.actionDelete")}
                              </DropdownMenuItem>
                            </DropdownMenuContent>
                          </DropdownMenu>
                        }
                      />
                    </TableCell>
                  </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </QueryState>
        </ResourceTable>

        <ManagedAgentDeleteDialog
          workspaceId={workspaceId}
          agent={removing}
          onClose={() => setRemoving(null)}
          onDeleted={() => setRemoving(null)}
        />
    </PageFrame>
  );
}

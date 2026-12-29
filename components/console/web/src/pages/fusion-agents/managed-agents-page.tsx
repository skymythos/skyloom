import { useMemo, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { BarChart3, Clock, MessageSquare, Play, Plus, Settings2, Sparkles, Terminal, Trash2, Zap } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router-dom";
import type { AutopilotAgentTrigger, AutopilotManagedAgent } from "../../api/generated/models";
import { ConnectorBrandIcon } from "../../assets/connectors";
import { IM_PLATFORMS } from "../../components/fusion-agents/deploy/im-platforms";
import { emptyManagedAgentDraft } from "../../components/fusion-agents/editor/managed-agent-create-form";
import { ManagedAgentDeleteDialog } from "../../components/fusion-agents/managed-agent-delete-dialog";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { FilterSelect, ResourceTable, RowActions, usePagination } from "../../components/fusion-agents/resource-table";
import { PageFrame, PageHeader } from "../../components/product/page";
import { QueryState } from "../../components/query-state";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../components/ui/dropdown-menu";
import { Table, TableActionButton, TableBody, TableCell, TableHead, TableHeader, TableMoreButton, TableRow } from "../../components/ui/table";
import { useI18n } from "../../components/use-i18n";
import { useAutopilotAgents, useAutopilotSessions, useSaveManagedAgent } from "../../lib/autopilot/queries";
import { useCurrentIdentity } from "../../lib/auth-api";
import { colleagueApi } from "../../lib/colleague-api";
import { canDeleteByOwnership } from "../../lib/permissions";
import { createRequestId } from "../../lib/request-id";

type StatusFilter = "all" | "active" | "setup";

interface AgentSessionMetrics {
  total: number;
  active: number;
  pending: number;
}

function isManagedAgentReady(agent: AutopilotManagedAgent): boolean {
  return (agent.publishedVersion ?? 0) > 0 || Boolean(agent.employeeSource || (agent.sourceMode === "employee" && agent.employeeRefId));
}

export function ManagedAgentsPage() {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const navigate = useNavigate();
  const href = useAgentsHref();
  const agentsQuery = useAutopilotAgents(workspaceId);
  const sessionsQuery = useAutopilotSessions(workspaceId);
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
  const [filter, setFilter] = useState<StatusFilter>("all");
  const [removing, setRemoving] = useState<AutopilotManagedAgent | null>(null);
  const [starterOverride, setStarterOverride] = useState<boolean | null>(null);
  const saveManagedAgent = useSaveManagedAgent(workspaceId);

  const starterOpen = starterOverride ?? Boolean(agentsQuery.isSuccess && (agentsQuery.data?.length ?? 0) === 0);

  const starterKits = useMemo(() => [
    {
      id: "feishu-billing",
      tag: t("autopilot.starter.feishuTag"),
      title: t("autopilot.starter.feishuTitle"),
      description: t("autopilot.starter.feishuDesc"),
      employeeName: t("autopilot.starter.feishuEmpName"),
      agentName: t("autopilot.starter.feishuAgentName"),
      responsibility: t("autopilot.starter.feishuResp"),
      instructions: t("autopilot.starter.feishuInst"),
      triggers: [] as AutopilotAgentTrigger[],
    },
    {
      id: "daily-briefing",
      tag: t("autopilot.starter.scheduleTag"),
      title: t("autopilot.starter.scheduleTitle"),
      description: t("autopilot.starter.scheduleDesc"),
      employeeName: t("autopilot.starter.scheduleEmpName"),
      agentName: t("autopilot.starter.scheduleAgentName"),
      responsibility: t("autopilot.starter.scheduleResp"),
      instructions: t("autopilot.starter.scheduleInst"),
      triggers: [
        {
          id: "trg_daily_brief",
          name: t("autopilot.starter.scheduleTrgName"),
          kind: "schedule" as const,
          enabled: true,
          cronExpr: "0 9 * * *",
          timezone: "Asia/Shanghai",
          prompt: t("autopilot.starter.scheduleTrgPrompt"),
        },
      ],
    },
    {
      id: "event-reconcile",
      tag: t("autopilot.starter.webhookTag"),
      title: t("autopilot.starter.webhookTitle"),
      description: t("autopilot.starter.webhookDesc"),
      employeeName: t("autopilot.starter.webhookEmpName"),
      agentName: t("autopilot.starter.webhookAgentName"),
      responsibility: t("autopilot.starter.webhookResp"),
      instructions: t("autopilot.starter.webhookInst"),
      triggers: [
        {
          id: "trg_erp_payment",
          name: t("autopilot.starter.webhookTrgName"),
          kind: "webhook" as const,
          enabled: true,
          eventTopic: "erp.payment.received",
          prompt: t("autopilot.starter.webhookTrgPrompt"),
        },
      ],
    },
  ], [t]);

  const applyStarterKit = useMutation({
    mutationFn: async (kitId: string) => {
      const kit = starterKits.find((item) => item.id === kitId);
      if (!kit) throw new Error("starter kit not found");
      let createdEmployeeId = "";
      if (identity.data?.userId && typeof colleagueApi.save === "function") {
        const emp = await colleagueApi.save({
          ownerId: identity.data.userId,
          workspaceId,
          expectedRevision: 0,
          displayName: kit.employeeName,
          configuration: {
            responsibility: kit.responsibility,
            instructions: kit.instructions,
            capabilities: [],
            roles: [],
          },
          idempotencyKey: createRequestId(),
        });
        createdEmployeeId = emp.id;
      }
      const draft: AutopilotManagedAgent = {
        ...emptyManagedAgentDraft(workspaceId, createdEmployeeId || null),
        name: kit.agentName,
        responsibility: kit.responsibility,
        ...(createdEmployeeId ? { sourceMode: "employee", employeeRefId: createdEmployeeId } : { sourceMode: "direct", instructions: kit.instructions }),
        triggers: kit.triggers,
        channels: { openApiEnabled: true, imEnabled: false, imVersionMode: "follow_latest", imBindings: [] },
      };
      return saveManagedAgent.mutateAsync({ agent: draft, expectedRevision: 0 });
    },
    onSuccess: (saved) => {
      navigate(href(`managed/${saved.id}`));
    },
  });

  const dashboardHref = (query = "") => `/w/${encodeURIComponent(workspaceId)}/cowork/dashboard${query ? `?${query}` : ""}`;
  const metricsByAgent = useMemo(() => {
    const map = new Map<string, AgentSessionMetrics>();
    for (const s of sessionsQuery.data ?? []) {
      const current = map.get(s.agentId) ?? { total: 0, active: 0, pending: 0 };
      current.total += 1;
      if (s.status === "running" || s.status === "queued") current.active += 1;
      if (s.status === "waiting_approval") current.pending += 1;
      map.set(s.agentId, current);
    }
    return map;
  }, [sessionsQuery.data]);

  const resolveEmployeeId = (agent: AutopilotManagedAgent) =>
    agent.employeeSource?.employeeId ?? (agent.sourceMode === "employee" ? agent.employeeRefId : "") ?? "";

  const resolveEmployeeDisplay = (agent: AutopilotManagedAgent) => {
    const empId = resolveEmployeeId(agent);
    if (!empId) return t("autopilot.agents.sourceDirect");
    return `@${employeeNameMap.get(empId) ?? empId.slice(0, 8)}`;
  };

  const needle = search.trim().toLowerCase();
  const rows = (agentsQuery.data ?? []).filter((agent) => {
    const ready = isManagedAgentReady(agent);
    if (filter === "active" && !ready) return false;
    if (filter === "setup" && ready) return false;
    if (!needle) return true;
    const empLabel = resolveEmployeeDisplay(agent).toLowerCase();
    return (
      agent.name.toLowerCase().includes(needle)
      || agent.slug.toLowerCase().includes(needle)
      || agent.id.toLowerCase().includes(needle)
      || empLabel.includes(needle)
    );
  });
  const pager = usePagination(rows, `${needle}|${filter}`);
  const filtered = (Boolean(needle) || filter !== "all") && Boolean(agentsQuery.data?.length);
  const headerActions = (
    <div className="flex flex-wrap items-center gap-2">
      <Button
        type="button"
        variant="outline"
        aria-pressed={starterOpen}
        onClick={() => setStarterOverride(!starterOpen)}
      >
        <Sparkles className="size-4" aria-hidden="true" />
        {t("autopilot.starter.toggle")}
      </Button>
      <Button asChild variant="outline">
        <Link to={dashboardHref("workload=managed_agent")}>
          <BarChart3 className="size-4" aria-hidden="true" />
          {t("autopilot.agents.viewOverallUsage")}
        </Link>
      </Button>
      <Button data-tour="managed-agents-create" onClick={() => navigate(href("managed/new"))}>
        <Plus className="size-4" aria-hidden="true" />
        {t("autopilot.agents.createService")}
      </Button>
    </div>
  );

  return (
    <PageFrame className="grid grid-cols-1 content-start gap-5">
      <PageHeader title={t("autopilot.agents.simplifiedTitle")} description={t("autopilot.agents.simplifiedDesc")} actions={headerActions} />
      {starterOpen && (
        <section
          aria-label={t("autopilot.starter.title")}
          data-slot="managed-starter-kits"
          className="@container grid gap-3 rounded-xl border border-border bg-surface-subtle p-4"
        >
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-semibold text-foreground">{t("autopilot.starter.title")}</span>
            <Button type="button" variant="ghost" size="xs" onClick={() => setStarterOverride(false)}>
              {t("autopilot.starter.collapse")}
            </Button>
          </div>
          <div className="grid gap-3 @2xl:grid-cols-3">
            {starterKits.map((kit) => {
              const creatingThis = applyStarterKit.isPending && applyStarterKit.variables === kit.id;
              return (
                <div
                  key={kit.id}
                  className="flex flex-col justify-between gap-3 rounded-lg border border-border bg-background p-3.5"
                >
                  <div className="grid gap-1.5">
                    <div>
                      <Badge tone="muted">{kit.tag}</Badge>
                    </div>
                    <h2 className="m-0 text-sm font-semibold text-foreground">{kit.title}</h2>
                    <p className="m-0 text-xs leading-5 text-muted-foreground">{kit.description}</p>
                  </div>
                  <div className="flex justify-end">
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      disabled={applyStarterKit.isPending}
                      aria-label={`${t("autopilot.starter.apply")} ${kit.title}`}
                      onClick={() => applyStarterKit.mutate(kit.id)}
                    >
                      {creatingThis ? t("autopilot.starter.creating") : t("autopilot.starter.apply")}
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        </section>
      )}
      <ResourceTable
        label={t("autopilot.agents.simplifiedTitle")}
        search={search}
        onSearch={setSearch}
        searchPlaceholder={t("autopilot.agents.searchSimplified")}
        pager={pager}
        filter={
          <FilterSelect
            label={t("autopilot.agents.filterStatusSimplified")}
            value={filter}
            options={[
              { value: "all", label: t("autopilot.agents.filterAll") },
              { value: "active", label: t("autopilot.agents.filterRunning") },
              { value: "setup", label: t("autopilot.agents.filterSetup") },
            ]}
            onChange={setFilter}
          />
        }
      >
        <QueryState
          query={agentsQuery}
          isEmpty={rows.length === 0}
          empty={{ title: t("autopilot.agents.emptySimplified"), hideAvatar: true }}
          filteredEmpty={filtered ? { title: t("autopilot.agents.emptyNoMatch"), onClear: () => { setSearch(""); setFilter("all"); } } : undefined}
        >
          <Table data-tour="managed-agents-table" className="min-w-200 text-xs">
            <TableHeader>
              <TableRow>
                <TableHead>{t("autopilot.agents.columnServiceName")}</TableHead>
                <TableHead>{t("autopilot.agents.columnCarrierEmployee")}</TableHead>
                <TableHead>{t("autopilot.agents.columnEnabledTriggers")}</TableHead>
                <TableHead>{t("autopilot.agents.columnSessions")}</TableHead>
                <TableHead>{t("autopilot.agents.columnServiceStatus")}</TableHead>
                <TableHead className="w-48 text-right">{t("autopilot.agents.columnActions")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {pager.rows.map((agent) => {
                const metrics = metricsByAgent.get(agent.id);
                const sessionsTo = href(`sessions?agentId=${encodeURIComponent(agent.id)}`);
                const usageTo = dashboardHref(`workload=managed_agent&targetId=${encodeURIComponent(agent.id)}`);
                const empId = resolveEmployeeId(agent);
                const empDisplay = resolveEmployeeDisplay(agent);
                const ready = isManagedAgentReady(agent);
                const enabledIm = (agent.channels.imBindings ?? []).filter((b) => b.enabled);
                const enabledTriggers = (agent.triggers ?? []).filter((tr) => tr.enabled);
                const hasAnyTrigger = enabledIm.length > 0 || enabledTriggers.length > 0 || Boolean(agent.channels.openApiEnabled);

                return (
                  <TableRow key={agent.id}>
                    <TableCell className="min-w-40 max-w-60 whitespace-normal">
                      <Link
                        to={href(`managed/${agent.id}`)}
                        className="font-semibold text-foreground hover:underline focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft"
                      >
                        {agent.name}
                      </Link>
                      {agent.responsibility && (
                        <p className="mt-0.5 line-clamp-1 text-muted-foreground">{agent.responsibility}</p>
                      )}
                    </TableCell>
                    <TableCell className="max-w-44 whitespace-nowrap">
                      {empId ? (
                        <Link
                          to={`/w/${encodeURIComponent(workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(empId)}`}
                          className="inline-flex items-center rounded-full border border-border bg-surface-subtle px-2.5 py-0.5 font-medium text-foreground hover:bg-surface-hover"
                        >
                          {empDisplay}
                        </Link>
                      ) : (
                        <span className="text-muted-foreground">{empDisplay}</span>
                      )}
                    </TableCell>
                    <TableCell className="min-w-52">
                      {!hasAnyTrigger ? (
                        <span className="text-muted-foreground">{t("autopilot.agents.noTriggers")}</span>
                      ) : (
                        <div className="flex flex-wrap items-center gap-1.5">
                          {enabledIm.map((b) => {
                            const platform = IM_PLATFORMS.find((p) => p.id === b.provider);
                            const label = b.botName?.trim() || (platform ? t(platform.labelKey) : b.provider);
                            return (
                              <span
                                key={`im:${b.provider}`}
                                className="inline-flex items-center gap-1.5 rounded-full border border-border bg-background px-2.5 py-0.5 text-foreground"
                              >
                                <ConnectorBrandIcon
                                  provider={b.provider}
                                  className="size-3.5 shrink-0"
                                  fallback={<MessageSquare className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />}
                                />
                                <span>{label}</span>
                              </span>
                            );
                          })}
                          {enabledTriggers.map((tr) => (
                            <span
                              key={`trg:${tr.id}`}
                              className="inline-flex items-center gap-1.5 rounded-full border border-border bg-background px-2.5 py-0.5 text-foreground"
                            >
                              {tr.kind === "schedule" ? (
                                <Clock className="size-3.5 shrink-0 text-info" aria-hidden="true" />
                              ) : (
                                <Zap className="size-3.5 shrink-0 text-warning" aria-hidden="true" />
                              )}
                              <span>{tr.name}</span>
                            </span>
                          ))}
                          {agent.channels.openApiEnabled && enabledIm.length === 0 && enabledTriggers.length === 0 && (
                            <span className="inline-flex items-center gap-1.5 rounded-full border border-border bg-background px-2.5 py-0.5 text-muted-foreground">
                              <Terminal className="size-3.5 shrink-0" aria-hidden="true" />
                              <span>{t("autopilot.agents.channelOpenAPI")}</span>
                            </span>
                          )}
                        </div>
                      )}
                    </TableCell>
                    <TableCell>
                      <Link
                        to={sessionsTo}
                        className="inline-flex flex-col gap-0.5 hover:underline focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft"
                      >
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
                      <Badge tone={ready ? "success" : "muted"}>
                        {ready ? t("autopilot.agents.statusRunning") : t("autopilot.agents.statusSetup")}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-right">
                      <RowActions
                        primary={
                          <>
                            <TableActionButton
                              aria-label={`${t("autopilot.agents.actionManage")} ${agent.name}`}
                              onClick={() => navigate(href(`managed/${agent.id}`))}
                            >
                              <Settings2 aria-hidden="true" />
                              {t("autopilot.agents.actionManage")}
                            </TableActionButton>
                            <TableActionButton asChild>
                              <Link to={sessionsTo} aria-label={`${t("autopilot.agents.viewSessions")} ${agent.name}`}>
                                <MessageSquare aria-hidden="true" />
                                {t("autopilot.agents.viewSessions")}
                              </Link>
                            </TableActionButton>
                          </>
                        }
                        menu={
                          <DropdownMenu>
                            <DropdownMenuTrigger asChild>
                              <TableMoreButton aria-label={`${t("autopilot.agents.columnActions")} ${agent.name}`} />
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end">
                              <DropdownMenuItem asChild>
                                <Link to={usageTo} aria-label={`${t("autopilot.agents.viewUsage")} ${agent.name}`}>
                                  <BarChart3 className="size-4" aria-hidden="true" />
                                  {t("autopilot.agents.viewUsage")}
                                </Link>
                              </DropdownMenuItem>
                              <DropdownMenuItem disabled={!ready} onSelect={() => navigate(sessionsTo)}>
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

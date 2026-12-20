import { useMemo, useState, type FormEvent } from "react";
import { BarChart3, GitBranch, Plus, X } from "lucide-react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import type { AutopilotSession } from "../../api/generated/models";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { FilterSelect, IdCell, ResourceTable, usePagination } from "../../components/fusion-agents/resource-table";
import { SessionChannelLabel } from "../../components/fusion-agents/session-channel-label";
import { compact } from "../../components/observability/analytics";
import { PageColumn, PageFormField, PageFrame, PageHeader } from "../../components/product/page";
import { QueryState } from "../../components/query-state";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import { SaveButton } from "../../components/ui/save-button";
import { SelectControl } from "../../components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { Textarea } from "../../components/ui/textarea";
import { useI18n } from "../../components/use-i18n";
import { useAutopilotAgents, useAutopilotSessions, useCreateAutopilotSession } from "../../lib/autopilot/queries";
import { useEnvironments } from "../../lib/fusion-agents/api-context";
import { formatDateTime, type MessageKey } from "../../lib/i18n";
import { describeError } from "../../lib/query-feedback";

const QUICK_STATUSES = ["all", "running", "waiting_approval", "idle_warm", "failed", "succeeded"] as const;

function sessionTokens(session: AutopilotSession): number {
  return (session.inputTokens ?? 0) + (session.outputTokens ?? 0);
}

const STATUS_BADGE: Record<string, { label: MessageKey; tone: "info" | "success" | "warning" | "approval" | "destructive" | "muted" }> = {
  queued: { label: "autopilot.sessions.statusQueued", tone: "warning" },
  running: { label: "autopilot.sessions.statusRunning", tone: "info" },
  idle_warm: { label: "autopilot.sessions.statusIdleWarm", tone: "info" },
  idle_cold: { label: "autopilot.sessions.statusIdleCold", tone: "muted" },
  waiting_approval: { label: "autopilot.sessions.statusWaitingApproval", tone: "approval" },
  waiting: { label: "autopilot.sessions.statusWaiting", tone: "warning" },
  succeeded: { label: "autopilot.sessions.statusSucceeded", tone: "success" },
  failed: { label: "autopilot.sessions.statusFailed", tone: "destructive" },
  canceled: { label: "autopilot.sessions.statusCanceled", tone: "muted" },
};

export function ManagedSessionsPage() {
  const { t, language } = useI18n();
  const { workspaceId = "" } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();
  const navigate = useNavigate();
  const href = useAgentsHref();

  const agentFilter = searchParams.get("agentId") ?? "all";
  const statusFilter = searchParams.get("status") ?? "all";
  const sessionsQuery = useAutopilotSessions(workspaceId, agentFilter === "all" ? undefined : agentFilter);
  const agentsQuery = useAutopilotAgents(workspaceId);
  const envsQuery = useEnvironments();
  const createMutation = useCreateAutopilotSession(workspaceId);

  const [query, setQuery] = useState("");
  const [startOpen, setStartOpen] = useState(false);
  const [selectedSlug, setSelectedSlug] = useState("");
  const [initialMessage, setInitialMessage] = useState("");

  const updateParams = (updates: { agentId?: string; status?: string }) => {
    const next = new URLSearchParams(searchParams);
    if (updates.agentId !== undefined) {
      if (updates.agentId === "all" || !updates.agentId) next.delete("agentId");
      else next.set("agentId", updates.agentId);
    }
    if (updates.status !== undefined) {
      if (updates.status === "all" || !updates.status) next.delete("status");
      else next.set("status", updates.status);
    }
    setSearchParams(next, { replace: true });
  };

  const publishedAgents = (agentsQuery.data ?? []).filter((a) => (a.publishedVersion ?? 0) > 0);
  const agentMap = useMemo(() => new Map((agentsQuery.data ?? []).map((a) => [a.id, a])), [agentsQuery.data]);
  const envMap = useMemo(() => new Map((envsQuery.data ?? []).map((env) => [env.id, env.name])), [envsQuery.data]);
  const resolveAgentName = (s: AutopilotSession) => s.agentName || agentMap.get(s.agentId)?.name || s.agentSlug;
  const activeFilterAgent = agentFilter !== "all" ? agentMap.get(agentFilter) : undefined;
  const statusCounts = useMemo(() => {
    const counts = new Map<string, number>();
    for (const s of sessionsQuery.data ?? []) {
      counts.set(s.status, (counts.get(s.status) ?? 0) + 1);
    }
    return counts;
  }, [sessionsQuery.data]);

  const needle = query.trim().toLowerCase();
  const rows = (sessionsQuery.data ?? []).filter((s) => {
    if (statusFilter !== "all" && s.status !== statusFilter) return false;
    if (!needle) return true;
    const agentName = resolveAgentName(s).toLowerCase();
    return (
      s.id.toLowerCase().includes(needle)
      || (s.summary ?? "").toLowerCase().includes(needle)
      || agentName.includes(needle)
      || s.agentSlug.toLowerCase().includes(needle)
      || (s.callerId ?? "").toLowerCase().includes(needle)
    );
  });
  const pager = usePagination(rows, `${needle}|${statusFilter}|${agentFilter}`);
  const filtered = (Boolean(needle) || statusFilter !== "all" || agentFilter !== "all") && Boolean(sessionsQuery.data?.length);
  const usageHref = (agentId?: string) => `/w/${encodeURIComponent(workspaceId)}/cowork/dashboard?workload=managed_agent${agentId ? `&targetId=${encodeURIComponent(agentId)}` : ""}`;

  const openStartDialog = () => {
    setSelectedSlug((prev) => prev || publishedAgents[0]?.slug || "");
    setStartOpen(true);
  };
  const startButton = (
    <Button onClick={openStartDialog}>
      <Plus className="size-4" aria-hidden="true" />
      {t("autopilot.sessions.start")}
    </Button>
  );

  const handleCreate = (event: FormEvent) => {
    event.preventDefault();
    if (!selectedSlug || !initialMessage.trim()) return;
    createMutation.mutate(
      { slug: selectedSlug, initialMessage: initialMessage.trim() },
      {
        onSuccess: (sess) => {
          setStartOpen(false);
          setInitialMessage("");
          navigate(href(`sessions/${sess.id}`));
        },
      },
    );
  };

  return (
    <PageFrame className="@container">
      <PageColumn variant="settings">
        <PageHeader title={t("autopilot.sessions.title")} description={t("autopilot.sessions.description")} actions={startButton} />
        <ResourceTable
          label={t("autopilot.sessions.title")}
          search={query}
          onSearch={setQuery}
          searchPlaceholder={t("autopilot.sessions.searchPlaceholder")}
          pager={pager}
          filter={
            <>
              <FilterSelect
                label={t("autopilot.sessions.filterStatus")}
                value={statusFilter}
                options={[
                  { value: "all", label: t("autopilot.sessions.statusAll") },
                  ...Object.entries(STATUS_BADGE).map(([val, meta]) => ({ value: val, label: t(meta.label) })),
                ]}
                onChange={(value) => updateParams({ status: value })}
              />
              <FilterSelect
                label={t("autopilot.sessions.filterAgent")}
                value={agentFilter}
                options={[
                  { value: "all", label: t("autopilot.sessions.allAgents") },
                  ...(agentsQuery.data ?? []).map((a) => ({ value: a.id, label: a.name })),
                ]}
                onChange={(value) => updateParams({ agentId: value })}
              />
            </>
          }
        >
          {agentFilter !== "all" && (
            <div className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-surface-subtle px-3 py-2 text-xs">
              <span className="font-medium text-foreground">
                {t("autopilot.sessions.filterBanner", {
                  agent: activeFilterAgent?.name ?? agentFilter,
                  count: (sessionsQuery.data ?? []).length,
                })}
              </span>
              <div className="flex flex-wrap items-center gap-2">
                <Button asChild variant="outline" size="sm">
                  <Link to={usageHref(agentFilter)}>
                    <BarChart3 className="size-3.5" aria-hidden="true" />
                    {t("autopilot.sessions.viewAgentUsage")}
                  </Link>
                </Button>
                <Button type="button" variant="ghost" size="sm" onClick={() => updateParams({ agentId: "all" })}>
                  <X className="size-3.5" aria-hidden="true" />
                  {t("autopilot.sessions.clearFilter")}
                </Button>
              </div>
            </div>
          )}

          <div className="mb-3 flex flex-wrap items-center gap-1.5" role="group" aria-label={t("autopilot.sessions.filterStatus")}>
            {QUICK_STATUSES.map((key) => {
              const active = statusFilter === key;
              const label = key === "all" ? t("autopilot.sessions.statusAll") : t(STATUS_BADGE[key].label);
              const count = key === "all" ? (sessionsQuery.data ?? []).length : (statusCounts.get(key) ?? 0);
              return (
                <Button
                  key={key}
                  type="button"
                  size="sm"
                  variant={active ? "secondary" : "ghost"}
                  aria-pressed={active}
                  onClick={() => updateParams({ status: key })}
                >
                  <span>{label}</span>
                  <span className="text-muted-foreground tabular-nums">{count}</span>
                </Button>
              );
            })}
          </div>

          <QueryState
            query={sessionsQuery}
            isEmpty={rows.length === 0}
            empty={{ title: t("autopilot.sessions.empty"), action: startButton }}
            filteredEmpty={filtered ? { title: t("autopilot.sessions.emptyNoMatch"), onClear: () => { setQuery(""); setSearchParams({}, { replace: true }); } } : undefined}
          >
            <Table className="text-xs">
              <TableHeader>
                <TableRow>
                  <TableHead>{t("autopilot.sessions.colSession")}</TableHead>
                  <TableHead>{t("autopilot.sessions.colAgent")}</TableHead>
                  <TableHead>{t("autopilot.sessions.colChannel")}</TableHead>
                  <TableHead className="hidden @2xl:table-cell">{t("autopilot.sessions.colEnvironment")}</TableHead>
                  <TableHead>{t("autopilot.sessions.colStatus")}</TableHead>
                  <TableHead className="text-right">{t("autopilot.sessions.colUsage")}</TableHead>
                  <TableHead className="hidden @2xl:table-cell">{t("autopilot.sessions.colUpdated")}</TableHead>
                  <TableHead className="w-24"><span className="sr-only">{t("autopilot.sessions.colActions")}</span></TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {pager.rows.map((s) => {
                  const badge = STATUS_BADGE[s.status];
                  const agentLabel = resolveAgentName(s);
                  const totalTok = sessionTokens(s);
                  const envLabel = s.environmentId
                    ? (envMap.get(s.environmentId) ?? s.environmentId)
                    : (s.imageDigest ? s.imageDigest.slice(0, 18) : t("autopilot.sessions.envDefault"));
                  return (
                    <TableRow key={s.id} className="cursor-pointer" onClick={() => navigate(href(`sessions/${s.id}`))}>
                      <TableCell className="min-w-48 whitespace-normal">
                        <Link
                          to={href(`sessions/${s.id}`)}
                          className="block font-medium hover:underline focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft"
                          onClick={(e) => e.stopPropagation()}
                        >
                          {s.summary?.trim() || t("autopilot.sessions.noSummary")}
                        </Link>
                        <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-muted-foreground">
                          <IdCell id={s.id} />
                          {s.callerId && <span>{t("autopilot.sessions.callerLabel", { caller: s.callerId })}</span>}
                        </div>
                      </TableCell>
                      <TableCell className="whitespace-nowrap">
                        <span className="font-semibold">{agentLabel}</span>{" "}
                        <span className="font-normal text-muted-foreground">{t("autopilot.common.versionTag", { version: s.agentVersion })}</span>
                      </TableCell>
                      <TableCell className="whitespace-nowrap">
                        <SessionChannelLabel channel={s.channel} />
                      </TableCell>
                      <TableCell className="hidden @2xl:table-cell text-xs text-muted-foreground">
                        {envLabel}
                      </TableCell>
                      <TableCell>
                        <Badge tone={badge?.tone ?? "default"}>{badge ? t(badge.label) : s.status}</Badge>
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        <div>{t("autopilot.sessions.turnsShort", { count: s.turnCount })}</div>
                        {totalTok > 0 && (
                          <div className="text-muted-foreground">{t("autopilot.sessions.tokensShort", { total: compact(totalTok) })}</div>
                        )}
                      </TableCell>
                      <TableCell className="hidden whitespace-nowrap text-muted-foreground @2xl:table-cell">
                        {formatDateTime(language, s.updatedAt)}
                      </TableCell>
                      <TableCell>
                        <Button asChild variant="ghost" size="sm" onClick={(e) => e.stopPropagation()}>
                          <Link to={href(`sessions/${s.id}?tab=trace`)}>
                            <GitBranch className="size-3.5" aria-hidden="true" />
                            {t("autopilot.sessions.viewTrace")}
                          </Link>
                        </Button>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </QueryState>
        </ResourceTable>

        <Dialog
          open={startOpen}
          title={t("autopilot.sessions.dialogTitle")}
          busy={createMutation.isPending}
          closeDisabled={createMutation.isPending}
          onClose={() => setStartOpen(false)}
          footer={
            <>
              <Button type="button" variant="ghost" disabled={createMutation.isPending} onClick={() => setStartOpen(false)}>
                {t("autopilot.sessions.dialogCancel")}
              </Button>
              <SaveButton form="create-autopilot-session-form" pending={createMutation.isPending} disabled={!selectedSlug || !initialMessage.trim()}>
                {t("autopilot.sessions.dialogSubmit")}
              </SaveButton>
            </>
          }
        >
          <p className="mb-4 text-xs text-muted-foreground">{t("autopilot.sessions.dialogDesc")}</p>
          {publishedAgents.length === 0 ? (
            <p className="text-xs text-muted-foreground">{t("autopilot.sessions.dialogNoPublished")}</p>
          ) : (
            <form id="create-autopilot-session-form" onSubmit={handleCreate} className="grid gap-4">
              <PageFormField label={t("autopilot.sessions.dialogAgent")}>
                <SelectControl
                  ariaLabel={t("autopilot.sessions.dialogAgent")}
                  value={selectedSlug}
                  placeholder={t("autopilot.sessions.dialogAgentPlaceholder")}
                  options={publishedAgents.map((a) => ({ value: a.slug, label: t("autopilot.sessions.agentOption", { name: a.name, slug: a.slug, version: a.publishedVersion ?? 0 }) }))}
                  onChange={setSelectedSlug}
                />
              </PageFormField>
              <PageFormField label={t("autopilot.sessions.dialogMessage")} htmlFor="new-session-msg">
                <Textarea
                  id="new-session-msg"
                  rows={3}
                  placeholder={t("autopilot.sessions.dialogMessagePlaceholder")}
                  value={initialMessage}
                  onChange={(e) => setInitialMessage(e.target.value)}
                />
              </PageFormField>
              {createMutation.isError && <p role="alert" className="text-xs text-destructive">{describeError(createMutation.error, { t }).message}</p>}
            </form>
          )}
        </Dialog>
      </PageColumn>
    </PageFrame>
  );
}

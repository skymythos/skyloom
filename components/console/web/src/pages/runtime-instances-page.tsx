import { useI18n } from "../components/use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  AlertTriangle,
  Box,
  CalendarClock,
  Cpu,
  ExternalLink,
  Eye,
  Layers3,
  MemoryStick,
  RefreshCw,
  Server,
  SquareTerminal,
  UserRound,
} from "lucide-react";
import { Link, Navigate, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { PageColumn, PageFrame, PageHeader, PageSection } from "../components/product/page";
import { RuntimeCategoryInventory } from "./runtime-category-inventory";
import {
  ResourceActionLink,
  ResourceActions,
} from "../components/resource-actions";
import { ResourceFilterTabs } from "../components/resource-filter-tabs";
import { Button } from "../components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "../components/ui/table";
import { getAgentRuntime, listAgentRuntimes } from "../lib/http-api";
import type { AgentRuntimeInstance, AgentRuntimeState } from "../lib/types";
function stateLabels(t: Translator = (key, values) => translate("zh-CN", key, values)) { return {
  running: t("task.taskListPage.running"),
  retained: t("runtime.runtimeInstancesPage.retained"),
  provisioning: t("runtime.runtimeInstancesPage.preparing"),
  archived: t("runtime.runtimeInstancesPage.archived"),
  failed: t("runtime.runtimeInstancesPage.unhealthy"),
  lost: t("runtime.runtimeInstancesPage.lost"),
  orphan: t("runtime.runtimeInstancesPage.unassigned"),
  unavailable: t("runtime.runtimeInstancesPage.unavailable"),
  unknown: t("runtime.runtimeInstancesPage.statusUnknown"),
}; }

export function RuntimeInstancesPage() {
  const { workspaceId = "", taskId } = useParams();
  const [searchParams] = useSearchParams();
  return taskId ? (
    <RuntimeInstanceDetail workspaceId={workspaceId} taskId={taskId} />
  ) : searchParams.get("view") === "providers" ? (
    <Navigate
      replace
      to={`/w/${workspaceId}/settings?section=platform-sandbox&runtimeTab=clusters`}
    />
  ) : (
    <PageFrame><PageColumn variant="settings">
      <RuntimeCategoryInventory workspaceId={workspaceId} />
    </PageColumn></PageFrame>
  );
}

function RuntimeInstanceList({ workspaceId }: { workspaceId: string }) {
  const { t, locale, formatNumber } = useI18n();
  const [filter, setFilter] = useState<
    "all" | "active" | "retained" | "issues"
  >("all");
  const runtimes = useQuery({
    queryKey: ["agent-runtimes", workspaceId],
    queryFn: () => listAgentRuntimes(workspaceId),
    refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000 }),
  });
  const rows = useMemo(
    () =>
      (runtimes.data ?? []).filter(
        (runtime) =>
          filter === "all" ||
          (filter === "active" &&
            ["running", "provisioning"].includes(runtime.state)) ||
          (filter === "retained" && runtime.state === "retained") ||
          (filter === "issues" &&
            ["failed", "lost", "orphan", "unavailable", "unknown"].includes(
              runtime.state,
            )),
      ),
    [filter, runtimes.data],
  );
  return (
    <PageFrame data-slot="runtime-instances-page">
      <PageColumn variant="settings" className="gap-5">
      <PageHeader
        breadcrumb={t("workflow.interface.platform")}
        title={t("runtime.runtimeInstancesPage.sandboxInstances")}
        description={t("runtime.runtimeInstancesPage.viewActualTaskExecutionEnvironmentsResourceStatus")}
      />
      <section
        className="min-w-0 border-t border-border"
        aria-label={t("runtime.runtimeInstancesPage.agentRuntimeInstances")}
      >
        <div
          className="flex flex-row items-center justify-between gap-3 border-b border-border py-3"
          data-slot="runtime-toolbar"
        >
          <ResourceFilterTabs
            ariaLabel={t("runtime.runtimeInstancesPage.runtimeStatusFilter")}
            value={filter}
            options={[
              { value: "all", label: t("observe.observabilityRunsPage.all") },
              { value: "active", label: t("runtime.runtimeInstancesPage.active") },
              { value: "retained", label: t("runtime.runtimeInstancesPage.retained2") },
              { value: "issues", label: t("runtime.runtimeInstancesPage.unhealthy") },
            ]}
            onChange={setFilter}
          />
          <div className="flex items-center gap-3 text-xs text-muted-foreground">
            <span>
              {formatNumber(rows.length)} / {formatNumber(runtimes.data?.length ?? 0)}
            </span>
            <Button
              variant="outline"
              size="sm"
              onClick={() => runtimes.refetch()}
              disabled={runtimes.isFetching}
            >
              <RefreshCw size={14} />
              {runtimes.isFetching ? t("observe.observabilityRunsPage.refreshing") : t("cowork.agentCoworkDashboardPage.refresh")}
            </Button>
          </div>
        </div>
        {runtimes.isLoading ? (
          <RuntimeEmpty title={t("runtime.runtimeInstancesPage.loadingInstances")} />
        ) : runtimes.isError ? (
          <RuntimeEmpty
            title={t("runtime.runtimeInstancesPage.unableToLoadAgentRuntimes")}
            detail={t("runtime.runtimeInstancesPage.providerStatusIsTemporarilyUnavailableRefreshTo")}
            issue
          />
        ) : rows.length === 0 ? (
          <RuntimeEmpty
            title={t("runtime.runtimeInstancesPage.noMatchingInstances")}
            detail={t("runtime.runtimeInstancesPage.runtimesAreGeneratedAutomaticallyWhenTasksAre")}
          />
        ) : (
          <div className="overflow-x-auto" data-slot="runtime-table-scroll">
            <Table
              className="min-w-272 text-left text-sm"
              data-slot="runtime-table"
            >
              <colgroup>
                <col className="w-48" data-column="runtime" />
                <col data-column="sandbox-type" />
                <col data-column="state" />
                <col data-column="owner" />
                <col data-column="provider" />
                <col data-column="resources" />
                <col className="w-24" data-column="actions" />
              </colgroup>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("workflow.interface.runtime")}</TableHead>
                  <TableHead>{t("runtime.runtimeInstancesPage.sandboxType")}</TableHead>
                  <TableHead>{t("workflow.worknodeInspector.status")}</TableHead>
                  <TableHead>{t("workflow.interface.owner")}</TableHead>
                  <TableHead>Provider</TableHead>
                  <TableHead>{t("runtime.runtimeInstancesPage.resourcesReclamation")}</TableHead>
                  <TableHead>{t("cowork.agentCoworkPage.actions")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((runtime) => (
                  <TableRow key={runtime.runtimeId || runtime.taskId}>
                    <TableCell className="whitespace-normal">
                      <div className="flex items-center gap-2">
                        <span className="text-muted-foreground">
                          <Server size={15} />
                        </span>
                        <div className="min-w-0">
                          <strong className="block truncate text-sm">
                            {shortID(runtime.runtimeId)}
                          </strong>
                          <small className="block text-xs text-muted-foreground">
                            {t("workflow.interface.generation")}{" "}{runtime.runtimeGeneration || 0}
                          </small>
                        </div>
                      </div>
                    </TableCell>
                    <TableCell className="whitespace-normal">
                      <span className="block">
                        <strong className="block">
                          {runtime.sandboxType ||
                            runtime.providerId ||
                            t("runtime.runtimeInstancesPage.notDeclared")}
                        </strong>
                        <small className="block text-xs text-muted-foreground">
                          {runtime.sandboxTypeVersion
                            ? `v${runtime.sandboxTypeVersion}`
                            : "—"}
                        </small>
                      </span>
                    </TableCell>
                    <TableCell>
                      <RuntimeState
                        state={runtime.state}
                        ready={runtime.ready}
                      />
                    </TableCell>
                    <TableCell className="whitespace-normal">
                      <span className="block">
                        <strong className="block">
                          {runtime.ownerUserId || t("workflow.worknodeInspector.notRecorded")}
                        </strong>
                        <small className="block text-xs text-muted-foreground">
                          {runtime.workspaceId}
                        </small>
                      </span>
                    </TableCell>
                    <TableCell className="whitespace-normal">
                      <span className="block">
                        <strong className="block">
                          {runtime.providerId || t("workflow.detail.default")}
                        </strong>
                        <small className="block text-xs text-muted-foreground">
                          {runtime.providerInstanceId ||
                            runtime.providerPhase ||
                            "—"}
                        </small>
                      </span>
                    </TableCell>
                    <TableCell className="whitespace-normal">
                      <span className="block">
                        <strong className="block">
                          {runtime.runtime?.cpuLimitMillis
                            ? `${runtime.runtime.cpuLimitMillis}m`
                            : "—"}{" "}
                          /{" "}
                          {runtime.runtime?.memoryLimitMiB
                            ? `${runtime.runtime.memoryLimitMiB} MiB`
                            : "—"}
                        </strong>
                        <small className="block text-xs text-muted-foreground">
                          {retention(runtime, t, locale).label}
                        </small>
                      </span>
                    </TableCell>
                    <TableCell>
                      <span>
                        {runtime.taskId ? (
                          <ResourceActions>
                            <ResourceActionLink
                              aria-label={t("runtime.runtimeInstancesPage.viewValueRuntimeDetails", { value1: runtime.taskTitle || runtime.taskId })}
                              to={runtime.taskId}
                            >
                              <Eye size={14} />
                              {t("task.taskListPage.view")}</ResourceActionLink>
                          </ResourceActions>
                        ) : (
                          <span className="text-muted-foreground">—</span>
                        )}
                      </span>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </section>
      </PageColumn>
    </PageFrame>
  );
}

function RuntimeInstanceDetail({
  workspaceId,
  taskId,
}: {
  workspaceId: string;
  taskId: string;
}) {
  const { t, locale, formatNumber } = useI18n();
  const navigate = useNavigate();
  const runtime = useQuery({
    queryKey: ["agent-runtime", workspaceId, taskId],
    queryFn: () => getAgentRuntime(workspaceId, taskId),
    refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000 }),
  });
  const value = runtime.data;
  if (runtime.isLoading)
    return (
      <PageFrame data-slot="runtime-detail-page">
        <PageColumn variant="settings">
          <RuntimeEmpty title={t("runtime.runtimeInstancesPage.loadingInstances")} />
        </PageColumn>
      </PageFrame>
    );
  if (!value)
    return (
      <PageFrame data-slot="runtime-detail-page">
        <PageColumn variant="settings">
          <RuntimeEmpty title={t("runtime.runtimeInstancesPage.agentRuntimeNotFound")} issue />
        </PageColumn>
      </PageFrame>
    );
  const recycle = retention(value, t, locale);
  return (
    <PageFrame data-slot="runtime-detail-page">
      <PageColumn variant="settings" className="@container gap-5">
      <PageHeader
        back={{
          label: t("runtime.runtimeInstancesPage.backToAgentRuntimes"),
          to: `/w/${encodeURIComponent(workspaceId)}/runtimes`,
        }}
        title={shortID(value.runtimeId)}
        meta={<RuntimeState state={value.state} ready={value.ready} />}
        actions={
          <>
            {value.ready && (
              <Button variant="default" onClick={() => navigate("terminal")}>
                <SquareTerminal size={14} />
                {t("runtime.runtimeInstancesPage.openTerminal")}</Button>
            )}
            {value.taskId && (
              <Button
                variant="outline"
                onClick={() =>
                  navigate(
                    `/w/${encodeURIComponent(workspaceId)}/tasks/${encodeURIComponent(value.taskId)}`,
                  )
                }
              >
                {t("runtime.runtimeInstancesPage.openTask")}{" "}<ExternalLink size={13} />
              </Button>
            )}
          </>
        }
      />
      <div className="grid min-w-0 gap-6 @3xl:grid-cols-[minmax(0,1fr)_18rem]">
        <div className="grid min-w-0 gap-6">
          <PageSection
            title={t("runtime.runtimeInstancesPage.sandboxInstances")}
            actions={
              <span className="text-xs text-muted-foreground">
                {t("workflow.interface.runtimeGeneration")}{" "}{value.runtimeGeneration || 0}
              </span>
            }
          >
            <dl className="grid gap-3 @xl:grid-cols-3" data-slot="runtime-facts">
              <RuntimeFact
                icon={Layers3}
                label={t("runtime.runtimeInstancesPage.sandboxType")}
                value={value.sandboxType || value.providerId || t("runtime.runtimeInstancesPage.notDeclared")}
                note={
                  value.sandboxTypeVersion
                    ? `v${value.sandboxTypeVersion}`
                    : undefined
                }
              />
              <RuntimeFact
                icon={Server}
                label="Provider"
                value={value.providerId || t("runtime.runtimeInstancesPage.notDeclared")}
                note={value.providerInstanceId}
              />
              <RuntimeFact
                icon={UserRound}
                label={t("workflow.interface.owner")}
                value={value.ownerUserId || t("workflow.worknodeInspector.notRecorded")}
                note={value.workspaceId}
              />
            </dl>
          </PageSection>
          <PageSection
            title={t("runtime.runtimeInstancesPage.machineMetrics")}
            actions={
              <span className="text-xs text-muted-foreground">
                {t("runtime.runtimeInstancesPage.frozenResourceConfigurationRevision")}{" "}{value.runtime?.revision || 0}
              </span>
            }
          >
            <dl
              className="grid gap-3 @xl:grid-cols-3"
              data-slot="runtime-machine-facts"
            >
              <RuntimeFact
                icon={Cpu}
                label={t("workflow.interface.cpuRequestLimit")}
                value={`${value.runtime?.cpuRequestMillis || 0}m / ${value.runtime?.cpuLimitMillis || 0}m`}
                note={t("runtime.runtimeInstancesPage.providerCreationQuota")}
              />
              <RuntimeFact
                icon={MemoryStick}
                label={t("workflow.interface.memoryRequestLimit")}
                value={`${value.runtime?.memoryRequestMiB || 0} MiB / ${value.runtime?.memoryLimitMiB || 0} MiB`}
                note={t("runtime.runtimeInstancesPage.providerCreationQuota")}
              />
              <RuntimeFact
                icon={CalendarClock}
                label={t("runtime.runtimeInstancesPage.timeUntilReclamation")}
                value={recycle.label}
                note={recycle.at}
              />
            </dl>
            <p className="mt-4 text-xs leading-5 text-muted-foreground">
              {t("runtime.runtimeInstancesPage.liveUsageMustBeReportedByThe")}</p>
          </PageSection>
          <PageSection
            title={t("runtime.runtimeInstancesPage.runtimeConfiguration")}
            actions={
              <span className="text-xs text-muted-foreground">
                {value.providerPhase || t("workflow.detail.unknown")}
              </span>
            }
          >
            <dl
              className="grid gap-3 @xl:grid-cols-2"
              data-slot="runtime-definition"
            >
              <div>
                <dt>{t("workflow.interface.runnerImage")}</dt>
                <dd>{value.runtime?.runnerImage || "—"}</dd>
              </div>
              <div>
                <dt>{t("cowork.agentCoworkRunsPage.created")}</dt>
                <dd>{formatDate(value.createdAt, locale)}</dd>
              </div>
              <div>
                <dt>{t("runtime.runtimeInstancesPage.providerStatus")}</dt>
                <dd>
                  {value.providerPhase || t("workflow.detail.unknown")}
                  {value.reasonCode ? ` · ${value.reasonCode}` : ""}
                </dd>
              </div>
              <div>
                <dt>{t("workflow.interface.specDigest")}</dt>
                <dd className="font-mono text-xs">{value.specDigest || "—"}</dd>
              </div>
            </dl>
          </PageSection>
        </div>
        <aside
          className="h-fit min-w-0 border-l border-border pl-5"
          data-slot="runtime-context"
        >
          <h2 className="text-sm font-semibold">{t("runtime.runtimeInstancesPage.instanceDetails")}</h2>
          <dl className="mt-4 grid gap-3 text-sm">
            <div>
              <dt>Runtime ID</dt>
              <dd>{value.runtimeId}</dd>
            </div>
            <div>
              <dt>{t("runtime.runtimeInstancesPage.providerInstance")}</dt>
              <dd>{value.providerInstanceId || "—"}</dd>
            </div>
            <div>
              <dt>{t("workflow.interface.workspace")}</dt>
              <dd>{value.workspaceId}</dd>
            </div>
            <div>
              <dt>{t("workflow.interface.owner")}</dt>
              <dd>{value.ownerUserId || t("workflow.worknodeInspector.notRecorded")}</dd>
            </div>
            {value.taskId && (
              <div>
                <dt>{t("runtime.runtimeCategoryInventory.linkedTask")}</dt>
                <dd>{value.taskId}</dd>
              </div>
            )}
            <div>
              <dt>{t("runtime.runtimeInstancesPage.scheduledReclamation")}</dt>
              <dd>{recycle.at || t("runtime.runtimeInstancesPage.notSet")}</dd>
            </div>
          </dl>
        </aside>
      </div>
      </PageColumn>
    </PageFrame>
  );
}

function RuntimeState({
  state,
  ready,
}: {
  state: AgentRuntimeState;
  ready: boolean;
}) {
  const { t } = useI18n();
  return (
    <span
      className="block p-3 text-xs text-muted-foreground"
      data-slot="runtime-status"
      data-state={state}
    >
      <span className="inline-flex items-center gap-1.5 font-medium">
        <i className="size-1.5 rounded-full bg-surface-selected" />
        {stateLabels(t)[state]}
      </span>
      {ready && state !== "archived" ? <small>{t("workflow.interface.providerReady")}</small> : null}
    </span>
  );
}
function RuntimeFact({
  icon: Icon,
  label,
  value,
  note,
}: {
  icon: typeof Server;
  label: string;
  value: string;
  note?: string;
}) {
  return (
    <div className="rounded-xl bg-surface-subtle p-3">
      <span className="mb-2 block text-muted-foreground">
        <Icon size={16} />
      </span>
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="mt-1 text-sm font-medium text-foreground">{value}</dd>
      {note && (
        <small className="mt-1 block text-xs text-muted-foreground">
          {note}
        </small>
      )}
    </div>
  );
}
function RuntimeEmpty({
  title,
  detail,
  issue,
}: {
  title: string;
  detail?: string;
  issue?: boolean;
}) {
  return (
    <div
      className="grid justify-items-center gap-2 p-8 text-center text-muted-foreground"
      data-slot="runtime-empty"
      data-state={issue ? "issue" : "empty"}
    >
      {issue ? (
        <AlertTriangle className="text-warning" size={22} />
      ) : (
        <Box size={22} />
      )}
      <strong className="text-sm text-foreground">{title}</strong>
      {detail && <span className="text-xs">{detail}</span>}
    </div>
  );
}
function shortID(value: string) {
  return value
    ? value.length > 24
      ? `${value.slice(0, 12)}…${value.slice(-6)}`
      : value
    : "—";
}
function formatDate(value?: string, locale: string = "zh-CN") {
  return value
    ? new Intl.DateTimeFormat(locale, {
        dateStyle: "medium",
        timeStyle: "short",
      }).format(new Date(value))
    : "—";
}
function retention(value: AgentRuntimeInstance, t: Translator = (key, values) => translate("zh-CN", key, values), locale: string = "zh-CN") {
  if (value.state === "archived")
    return {
      label: t("runtime.runtimeInstancesPage.released"),
      at: value.retainUntil ? formatDate(value.retainUntil, locale) : undefined,
    };
  if (!value.retainUntil)
    return {
      label: value.state === "running" ? t("runtime.runtimeInstancesPage.runningTimerInactive") : t("runtime.runtimeInstancesPage.notSet"),
      at: undefined,
    };
  const seconds = Math.round(
    (new Date(value.retainUntil).getTime() - Date.now()) / 1000,
  );
  if (seconds <= 0)
    return { label: t("runtime.runtimeInstancesPage.awaitingReclamation"), at: formatDate(value.retainUntil, locale) };
  const minutes = Math.ceil(seconds / 60);
  const label =
    minutes >= 1440
      ? t("runtime.runtimeInstancesPage.valueDaysValueHoursRemaining", { value1: Math.floor(minutes / 1440), value2: Math.ceil((minutes % 1440) / 60) , count: Number(Math.floor(minutes / 1440))})
      : minutes > 60
        ? t("runtime.runtimeInstancesPage.valueHoursRemaining", { value1: Math.ceil(minutes / 60) , count: Number(Math.ceil(minutes / 60))})
        : t("runtime.runtimeInstancesPage.valueMinutesRemaining", { value1: minutes , count: Number(minutes)});
  return { label, at: formatDate(value.retainUntil, locale) };
}

import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useLocation, useSearchParams } from "react-router-dom";
import { ChevronRight, PanelRightClose } from "lucide-react";
import { useI18n } from "../use-i18n";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { SelectControl } from "../ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../ui/tabs";
import { ContextBreakdownBar, contextBreakdownItems, type ContextBreakdownItem } from "../context-breakdown";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../ui/disclosure";
import { getTaskObservabilityContext, getTaskObservabilityContent } from "../../lib/http-api";
import { buildContextReport, deriveAgentUsage, deriveFileActivity, mergeContextContent, type ContextItem, type ContextFileActivity, type ContextRequest } from "../../lib/context-observability";
import { cn } from "../../lib/utils";
import type { MessageKey } from "../../lib/i18n";
import type { TaskObservabilityContent, TaskObservabilityOverview, TaskObservabilityTrace } from "../../lib/types";

const CATEGORY_KEYS: Record<string, MessageKey> = {
  system_prompt: "contextObservation.category.systemPrompt",
  rules: "contextObservation.category.rules",
  skills: "contextObservation.category.skills",
  agents: "contextObservation.category.agents",
  tools: "contextObservation.category.tools",
  mcp_tools: "contextObservation.category.mcpTools",
  messages: "contextObservation.category.messages",
  user_messages: "contextObservation.category.userMessages",
  assistant_messages: "contextObservation.category.assistantMessages",
  tool_results: "contextObservation.category.toolResults",
  summaries: "contextObservation.category.summaries",
  extension_messages: "contextObservation.category.extensionMessages",
  other: "contextObservation.category.other",
};

const STATUS_KEYS: Record<string, MessageKey> = {
  completed: "contextObservation.status.completed",
  success: "contextObservation.status.completed",
  failed: "contextObservation.status.failed",
  error: "contextObservation.status.failed",
  running: "contextObservation.status.running",
  canceled: "contextObservation.status.canceled",
  cancelled: "contextObservation.status.canceled",
};

const CATEGORY_TONE: Record<string, string> = {
  system_prompt: "bg-context-system",
  rules: "bg-context-rules",
  skills: "bg-context-skills",
  agents: "bg-context-agents",
  tools: "bg-context-tools",
  mcp_tools: "bg-context-mcp",
  messages: "bg-context-user",
  user_messages: "bg-context-user",
  assistant_messages: "bg-context-assistant",
  tool_results: "bg-context-tool-results",
  summaries: "bg-context-summaries",
  extension_messages: "bg-context-extension",
  other: "bg-muted-foreground",
};

const CATEGORY_FILL: Record<string, string> = {
  system_prompt: "fill-context-system",
  rules: "fill-context-rules",
  skills: "fill-context-skills",
  agents: "fill-context-agents",
  tools: "fill-context-tools",
  mcp_tools: "fill-context-mcp",
  messages: "fill-context-user",
  user_messages: "fill-context-user",
  assistant_messages: "fill-context-assistant",
  tool_results: "fill-context-tool-results",
  summaries: "fill-context-summaries",
  extension_messages: "fill-context-extension",
  other: "fill-muted-foreground",
};

function contextTone(percent: number) {
  return percent >= 88 ? "text-destructive" : percent >= 65 ? "text-warning" : "text-success";
}

function usagePercent(request: ContextRequest) {
  return request.usedTokens !== undefined && request.capacityTokens
    ? Math.min(100, request.usedTokens / request.capacityTokens * 100)
    : undefined;
}

function formatNumber(value: number, locale: string) {
  return new Intl.NumberFormat(locale).format(Math.round(value));
}

function TrendChart({
  requests,
  selectedId,
  onSelect,
  ariaLabel,
  thousandLabel,
}: {
  requests: ContextRequest[];
  selectedId?: string;
  onSelect: (request: ContextRequest) => void;
  ariaLabel: string;
  thousandLabel: string;
}) {
  if (requests.length === 0) return null;
  const width = 1000;
  const height = 224;
  const margin = { left: 52, right: 16, top: 10, bottom: 20 };
  const plotW = width - margin.left - margin.right;
  const plotH = height - margin.top - margin.bottom;
  const step = plotW / requests.length;
  const barW = Math.min(48, Math.max(4, step - 8));
  const maxCapacity = Math.max(1, ...requests.map((request) => request.capacityTokens ?? 0));
  const y = (value: number) => margin.top + plotH - Math.min(value, maxCapacity) / maxCapacity * plotH;
  const labelEvery = Math.max(1, Math.ceil(requests.length / 10));
  return (
    <svg viewBox={`0 0 ${width} ${height}`} className="h-auto w-full" role="img" aria-label={ariaLabel}>
      {[0, 0.25, 0.5, 0.75, 1].map((fraction) => (
        <g key={fraction}>
          <line x1={margin.left} y1={y(maxCapacity * fraction)} x2={width - margin.right} y2={y(maxCapacity * fraction)} strokeWidth={1} className="stroke-border" />
          <text x={margin.left - 8} y={y(maxCapacity * fraction) + 3} textAnchor="end" fontSize={9} className="fill-muted-foreground">
            {fraction === 0 ? "0" : `${Math.round(maxCapacity * fraction / 1000)}${thousandLabel}`}
          </text>
        </g>
      ))}
      {requests.map((request, index) => {
        const x = margin.left + index * step + (step - barW) / 2;
        const total = request.breakdown.reduce((sum, segment) => sum + segment.tokens, 0);
        let acc = 0;
        const selected = request.requestId === selectedId;
        const used = request.usedTokens ?? 0;
        return (
          <g key={request.requestId} onClick={() => onSelect(request)} className="cursor-pointer" role="button" tabIndex={0}>
            <title>{`#${request.index} · ${request.startedAt} · ${used.toLocaleString()}`}</title>
            {request.breakdown.length > 0 && total > 0
              ? request.breakdown.map((segment) => {
                  const h = segment.tokens / total * Math.min(used, maxCapacity) / maxCapacity * plotH;
                  const top = margin.top + plotH - acc - h;
                  acc += h;
                  return <rect key={segment.category} x={x} y={top} width={barW} height={Math.max(0.5, h)} rx={1} className={CATEGORY_FILL[segment.category] ?? "fill-muted-foreground"} />;
                })
              : <rect x={x} y={y(used)} width={barW} height={Math.max(1, margin.top + plotH - y(used))} rx={1} className="fill-muted-foreground/60" />}
            {selected && <rect x={x - 1} y={y(used) - 1} width={barW + 2} height={margin.top + plotH - y(used) + 2} fill="none" strokeWidth={1.5} className="stroke-foreground" rx={2} />}
            <rect x={margin.left + index * step} y={margin.top} width={step} height={plotH} fill="transparent" />
          </g>
        );
      })}
      {requests.map((request, index) =>
        index % labelEvery === 0 || index === requests.length - 1 ? (
          <text key={`label-${request.requestId}`} x={margin.left + index * step + step / 2} y={height - 8} textAnchor="middle" fontSize={9} className="fill-muted-foreground">
            #{request.index}
          </text>
        ) : null,
      )}
    </svg>
  );
}

function UsageBar({ percent }: { percent: number }) {
  return (
    <svg viewBox="0 0 56 6" className="h-1.5 w-14 shrink-0" aria-hidden="true">
      <rect x={0} y={0} width={56} height={6} rx={3} className="fill-muted" />
      <rect x={0} y={0} width={Math.min(56, 56 * percent / 100)} height={6} rx={3} className={cn("fill-current", contextTone(percent))} />
    </svg>
  );
}

function ItemRow({ item, statusLabel, open, onToggle, emptyText, reconstructedText }: { item: ContextItem; statusLabel?: string; open: boolean; onToggle: () => void; emptyText: string; reconstructedText: string }) {
  const reconstructedLabel = item.provenance === "reconstructed" ? reconstructedText : "";
  const tone = item.category ? CATEGORY_TONE[item.category] ?? "bg-muted-foreground" : "bg-muted-foreground";
  const hasBody = Boolean(item.body);
  return (
    <DisclosureRoot open={open} onOpenChange={onToggle}>
      <DisclosureTrigger asChild>
        <Button type="button" variant="ghost" className="flex h-auto w-full items-center justify-start gap-2.5 rounded-none px-3 py-2 text-left text-xs font-normal text-foreground hover:bg-surface-hover">
          <span className={cn("size-2 shrink-0 rounded-sm", tone)} />
          <span className="min-w-0 flex-1">
            <span className="flex min-w-0 items-center gap-2">
              <span className="shrink-0 font-medium">{item.name}</span>
              {item.meta ? <span className="min-w-0 truncate text-2xs text-muted-foreground">{item.meta}</span> : null}
              {item.status ? <Badge tone={item.status === "error" || item.status === "failed" ? "warning" : "success"} className="shrink-0 whitespace-nowrap">{statusLabel ?? item.status}</Badge> : null}
              {reconstructedLabel ? <Badge tone="warning" className="shrink-0 whitespace-nowrap">{reconstructedLabel}</Badge> : null}
            </span>
          </span>
          <span className="shrink-0 tabular-nums text-2xs text-muted-foreground">{item.tokens.toLocaleString()}</span>
          <ChevronRight className={cn("size-3.5 shrink-0 text-muted-foreground transition-transform", open && "rotate-90")} aria-hidden="true" />
        </Button>
      </DisclosureTrigger>
      <DisclosureContent className="border-t border-border bg-surface-subtle px-3 py-3">
        {hasBody ? (
          <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-words font-mono text-2xs text-muted-foreground">{item.body}</pre>
        ) : (
          <p className="text-xs text-muted-foreground">{emptyText}</p>
        )}
      </DisclosureContent>
    </DisclosureRoot>
  );
}


export function ContextObservationView({
  workspaceId,
  runId,
  taskId,
  trace,
  overview,
  content,
  workNodeId,
  attempt,
  compact = false,
}: {
  workspaceId: string;
  runId: string;
  taskId?: string;
  trace?: TaskObservabilityTrace;
  overview?: TaskObservabilityOverview;
  content?: TaskObservabilityContent;
  workNodeId?: string;
  attempt?: number;
  compact?: boolean;
}) {
  const { t, locale } = useI18n();
  const categoryLabel = (category?: string) => t(CATEGORY_KEYS[category ?? "other"] ?? "contextObservation.category.other");
  const [searchParams, setSearchParams] = useSearchParams();
  const location = useLocation();
  const initialTab = searchParams.get("tab") === "items" ? "items" : "comp";
  const [contentRequested, setContentRequested] = useState(initialTab === "items");
  useEffect(() => {
    if (compact) setContentRequested(true);
  }, [compact]);
  const contextQuery = useQuery({
    queryKey: ["observability-task-context", workspaceId, taskId, workNodeId, attempt],
    queryFn: () => getTaskObservabilityContext(workspaceId, taskId!, { workNodeId, attempt, limit: 200 }),
    enabled: Boolean(workspaceId && taskId),
    retry: false,
  });
  const contentQuery = useQuery({
    queryKey: ["observability-context-content", workspaceId, taskId, workNodeId, attempt],
    queryFn: () => getTaskObservabilityContent(workspaceId, taskId!),
    enabled: contentRequested && Boolean(workspaceId && taskId),
    retry: false,
  });
  const report = useMemo(
    () => contextQuery.data && Array.isArray(contextQuery.data.requests)
      ? mergeContextContent(contextQuery.data, contentQuery.data)
      : buildContextReport({ trace, overview, content: contentQuery.data ?? content, workNodeId, attempt }),
    [contextQuery.data, trace, overview, contentQuery.data, content, workNodeId, attempt],
  );
  const [range, setRange] = useState("20");
  const [selectedId, setSelectedId] = useState<string | undefined>(searchParams.get("request") ?? undefined);
  const [panelOpen, setPanelOpen] = useState(searchParams.get("panel") !== "0");
  const [panelTab, setPanelTab] = useState(initialTab);
  const [filter, setFilter] = useState<string>("all");
  const [expanded, setExpanded] = useState<Set<string>>(new Set());

  const filteredRequests = useMemo(
    () => (range === "all" ? report.requests : report.requests.slice(-Number(range))),
    [report.requests, range],
  );

  useEffect(() => {
    const fromUrl = searchParams.get("request");
    if (fromUrl && fromUrl !== selectedId && filteredRequests.some((request) => request.requestId === fromUrl)) {
      setSelectedId(fromUrl);
      return;
    }
    if (!filteredRequests.length) {
      setSelectedId(undefined);
      return;
    }
    if (!selectedId || !filteredRequests.some((request) => request.requestId === selectedId)) {
      setSelectedId(filteredRequests[filteredRequests.length - 1].requestId);
    }
  }, [filteredRequests, searchParams, selectedId]);

  const selectedRequest = filteredRequests.find((request) => request.requestId === selectedId) ?? filteredRequests[filteredRequests.length - 1];
  const items = selectedRequest ? report.items.filter((item) => item.requestId === selectedRequest.requestId) : [];

  useEffect(() => {
    if (!selectedRequest) return;
    if (filter !== "all" && !items.some((item) => item.category === filter)) setFilter("all");
  }, [filter, items, selectedRequest]);

  if (!filteredRequests.length) {
    return <p className="py-12 text-center text-sm text-muted-foreground">{t("contextObservation.noRequests")}</p>;
  }

  const latest = filteredRequests[filteredRequests.length - 1];
  const traceHref = selectedRequest
    ? `/w/${encodeURIComponent(workspaceId)}/observability/${encodeURIComponent(runId)}?${new URLSearchParams({ view: "trace", spanId: selectedRequest.requestId, ...(workNodeId ? { workNodeId } : {}), ...(attempt ? { attempt: String(attempt) } : {}) })}`
    : `/w/${encodeURIComponent(workspaceId)}/observability/${encodeURIComponent(runId)}`;
  const breakdownItems: ContextBreakdownItem[] = selectedRequest
    ? contextBreakdownItems(selectedRequest.breakdown.map((segment) => ({ category: segment.category, tokens: segment.tokens })), selectedRequest.usedTokens)
    : [];
  const categories = [...new Set(items.map((item) => item.category).filter((value): value is string => Boolean(value)))];
  const shownItems = (filter === "all" ? items : items.filter((item) => item.category === filter)).map((item) => ({
    ...item,
    name: item.kind === "tool" ? item.name : categoryLabel(item.category),
    meta: item.meta ?? (item.body ? t("contextObservation.containedContent") : t("contextObservation.estimatedOnly")),
    statusLabel: item.status ? (STATUS_KEYS[item.status] ? t(STATUS_KEYS[item.status]) : item.status) : undefined,
  }));
  const breakdownMissing = report.warnings.includes("context_breakdown_missing");
  const contentErrorText = t("contextObservation.contentUnavailable");
  const fileActivity = deriveFileActivity(trace, contentQuery.data ?? content, report.requests);
  const agentUsage = deriveAgentUsage(trace, report.requests);
  const fileOperationLabel = (operation: ContextFileActivity["operation"]) => t(
    operation === "read" ? "contextObservation.fileOpRead" : operation === "write" ? "contextObservation.fileOpWrite" : operation === "edit" ? "contextObservation.fileOpEdit" : "contextObservation.fileOpSearch",
  );

  if (compact) {
    return (
      <div data-slot="context-observation-compact" className="flex h-full min-h-0 flex-col">
        <div className="shrink-0 border-b border-border px-3 py-2 text-xs text-muted-foreground">
          {t("contextObservation.snapshotCoverage", { observed: report.coverage.withContext, total: report.coverage.totalLLMCalls })}
          {latest?.capacityTokens ? ` · ${t("contextObservation.window")} ${formatNumber(latest.capacityTokens, locale)}` : ""}
          {agentUsage.length ? ` · ${t("contextObservation.agentUsage")} ${agentUsage.length}` : ""}
        </div>
        <div className="min-h-0 flex-1 overflow-auto">
          <div className="divide-y divide-border border-b border-border">
            {[...filteredRequests].reverse().map((request) => {
              const percent = usagePercent(request);
              const selected = request.requestId === selectedRequest?.requestId;
              return (
                <Button
                  key={request.requestId}
                  type="button"
                  variant="ghost"
                  onClick={() => selectRequest(request)}
                  aria-pressed={selected}
                  className={cn("flex h-auto w-full items-center justify-start gap-2 rounded-none px-3 py-2 text-left text-xs font-normal", selected ? "bg-surface-selected hover:bg-surface-selected" : "hover:bg-surface-hover")}
                >
                  <span className="w-9 shrink-0 font-mono text-muted-foreground">#{request.index}</span>
                  <span className="w-10 shrink-0 font-mono text-muted-foreground">{new Date(request.startedAt).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" })}</span>
                  <span className="min-w-0 flex-1 tabular-nums">
                    {request.usedTokens !== undefined ? formatNumber(request.usedTokens, locale) : "—"}
                    {request.capacityTokens ? ` / ${formatNumber(request.capacityTokens, locale)}` : ""}
                  </span>
                  {percent !== undefined ? <UsageBar percent={percent} /> : null}
                </Button>
              );
            })}
          </div>
          {selectedRequest ? (
            <div className="space-y-3 p-3">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <p className="text-xs font-semibold">{t("contextObservation.requestOption", {
                    index: selectedRequest.index,
                    time: new Date(selectedRequest.startedAt).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" }),
                  })}</p>
                  <p className="mt-0.5 text-2xs text-muted-foreground">
                    {selectedRequest.model ?? "—"} · {selectedRequest.source === "turn" ? t("contextObservation.turnSnapshot") : t("contextObservation.modelCall")}
                  </p>
                </div>
                <Button asChild variant="ghost" size="icon" aria-label={t("contextObservation.openTrace")}>
                  <Link to={traceHref} state={location.state}><ChevronRight className="size-4" /></Link>
                </Button>
              </div>
              {breakdownItems.length ? (
                <>
                  <div className="flex items-center justify-between text-xs">
                    <span className="font-semibold">{t("contextObservation.compositionTab")}</span>
                    <span className="text-muted-foreground">{formatNumber(selectedRequest.usedTokens ?? 0, locale)}</span>
                  </div>
                  <ContextBreakdownBar items={breakdownItems} scale={selectedRequest.usedTokens ?? 0} />
                  <div className="grid gap-y-0.5">
                    {selectedRequest.breakdown.map((segment) => (
                      <div key={segment.category} className="flex items-center gap-2 px-1 py-1 text-xs">
                        <span className={cn("size-2 shrink-0 rounded-sm", CATEGORY_TONE[segment.category] ?? "bg-muted-foreground")} />
                        <span className="min-w-0 flex-1 truncate text-muted-foreground">{categoryLabel(segment.category)}</span>
                        <span className="tabular-nums text-muted-foreground">{formatNumber(segment.tokens, locale)}</span>
                      </div>
                    ))}
                  </div>
                </>
              ) : <p className="text-xs text-muted-foreground">{t("contextObservation.noBreakdown")}</p>}
              <div className="border-t border-border pt-2">
                <p className="mb-2 text-xs font-semibold">{t("contextObservation.itemsTab")}</p>
                {shownItems.length ? (
                  <div className="divide-y divide-border border-y border-border">
                    {shownItems.map((item) => (
                      <ItemRow
                        key={item.id}
                        item={item}
                        statusLabel={item.statusLabel}
                        emptyText={contentQuery.isError ? contentErrorText : t("contextObservation.contentNotCaptured")}
                        reconstructedText={t("contextObservation.reconstructed")}
                        open={expanded.has(item.id)}
                        onToggle={() => setExpanded((current) => {
                          const next = new Set(current);
                          if (next.has(item.id)) next.delete(item.id);
                          else next.add(item.id);
                          return next;
                        })}
                      />
                    ))}
                  </div>
                ) : (
                  <p className="py-3 text-xs text-muted-foreground">{contentQuery.isFetching ? t("contextObservation.loading") : contentQuery.isError ? contentErrorText : t("contextObservation.contentNotCaptured")}</p>
                )}
              </div>
            </div>
          ) : null}
        </div>
      </div>
    );
  }

  const updateParam = (key: string, value: string | undefined) => {
    const next = new URLSearchParams(searchParams);
    if (value === undefined) next.delete(key);
    else next.set(key, value);
    setSearchParams(next, { replace: true, state: location.state });
  };

  function selectRequest(request: ContextRequest) {
    setSelectedId(request.requestId);
    setPanelOpen(true);
    setFilter("all");
    setExpanded(new Set());
    const next = new URLSearchParams(searchParams);
    next.set("request", request.requestId);
    next.delete("panel");
    setSearchParams(next, { replace: true, state: location.state });
  };

  return (
    <div data-slot="context-observation-view" className="mt-2">
      <div className="flex flex-wrap items-center gap-3">
        <div className="flex items-center gap-2">
          <span className="shrink-0 whitespace-nowrap text-xs text-muted-foreground">{t("contextObservation.range")}</span>
          <SelectControl
            ariaLabel={t("contextObservation.range")}
            value={range}
            placeholder={t("contextObservation.range")}
            onChange={setRange}
            options={[
              { value: "20", label: t("contextObservation.rangeRecent", { count: 20 }) },
              { value: "50", label: t("contextObservation.rangeRecent", { count: 50 }) },
              { value: "all", label: t("contextObservation.rangeAll") },
            ]}
          />
        </div>
        <div className="flex items-center gap-2">
          <span className="shrink-0 whitespace-nowrap text-xs text-muted-foreground">{t("contextObservation.request")}</span>
          <SelectControl
            ariaLabel={t("contextObservation.request")}
            value={selectedRequest?.requestId ?? ""}
            placeholder={t("contextObservation.request")}
            onChange={(value) => {
              const request = filteredRequests.find((candidate) => candidate.requestId === value);
              if (request) selectRequest(request);
            }}
            options={[...filteredRequests].reverse().map((request) => ({
              value: request.requestId,
              label: t("contextObservation.requestOption", {
                index: request.index,
                time: new Date(request.startedAt).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" }),
              }),
            }))}
          />
        </div>
        <span className="ml-auto text-xs text-muted-foreground">
          {latest?.model ?? "—"}
          {latest?.capacityTokens ? ` · ${t("contextObservation.window")} ${formatNumber(latest.capacityTokens, locale)}` : ""}
        </span>
      </div>

      {breakdownMissing ? (
        <p className="mt-2 text-xs text-warning">{t("contextObservation.warningBreakdownMissing")}</p>
      ) : null}

      <section className="mt-5">
        <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
          <h2 className="text-sm font-semibold">
            {t("contextObservation.trendTitle")}{" "}
            <span className="text-xs font-normal text-muted-foreground">{t("contextObservation.trendHint")}</span>
          </h2>
        </div>
        <div className="mt-2">
          <TrendChart
            requests={filteredRequests}
            selectedId={selectedRequest?.requestId}
            onSelect={selectRequest}
            ariaLabel={t("contextObservation.trendAria")}
            thousandLabel={t("contextObservation.thousandShort")}
          />
        </div>
        <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-2xs text-muted-foreground">
          {[...new Set(filteredRequests.flatMap((request) => request.breakdown.map((segment) => segment.category)))].map((category) => (
            <span key={category} className="inline-flex items-center gap-1.5">
              <span className={cn("size-2 rounded-sm", CATEGORY_TONE[category] ?? "bg-muted-foreground")} />
              {categoryLabel(category)}
            </span>
          ))}
          {filteredRequests.some((request) => request.breakdown.length === 0) ? (
            <span className="inline-flex items-center gap-1.5">
              <span className="size-2 rounded-sm bg-muted-foreground/40" />
              {t("contextObservation.totalOnly")}
            </span>
          ) : null}
        </div>
      </section>

      {report.events.length ? (
        <section className="mt-4 border-y border-border py-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs text-muted-foreground">{t("contextObservation.eventsTitle")}</span>
            {report.events.map((event) => (
              <Badge key={`${event.requestId}-${event.at}`} tone="warning" className="whitespace-nowrap">
                {t("contextObservation.eventCompact")} · {event.source === "event" ? t("contextObservation.eventMeasured") : t("contextObservation.eventInferred")} · {t("contextObservation.eventDelta", { value: `${event.deltaTokens}` })} ·{" "}
                {new Date(event.at).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" })}
              </Badge>
            ))}
          </div>
        </section>
      ) : null}

      {agentUsage.length || fileActivity.length ? (
        <section className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 border-y border-border py-2 text-xs">
          {agentUsage.length ? (
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-muted-foreground">{t("contextObservation.agentUsage")}</span>
              {agentUsage.map((agent) => (
                <Badge key={agent.agentId} tone="muted" className="font-mono">
                  {agent.agentId} · {agent.requests} · {formatNumber(agent.usedTokens, locale)}
                </Badge>
              ))}
            </div>
          ) : null}
          {fileActivity.length ? (
            <DisclosureRoot>
              <DisclosureTrigger asChild>
                <Button variant="ghost" size="xs">
                  {t("contextObservation.fileActivity")} <span className="tabular-nums text-muted-foreground">{fileActivity.length}</span>
                  <ChevronRight className="size-3.5" />
                </Button>
              </DisclosureTrigger>
              <DisclosureContent className="w-full border-t border-border pt-2">
                <div className="grid max-h-40 gap-1 overflow-auto">
                  {fileActivity.map((file) => (
                    <div key={`${file.operation}:${file.path}`} className="flex items-center gap-2 px-1 text-xs">
                      <Badge tone="muted" className="shrink-0">{fileOperationLabel(file.operation)}</Badge>
                      <span className="min-w-0 flex-1 truncate font-mono text-muted-foreground">{file.path}</span>
                      {file.count > 1 ? <span className="text-2xs text-muted-foreground">×{file.count}</span> : null}
                    </div>
                  ))}
                </div>
              </DisclosureContent>
            </DisclosureRoot>
          ) : null}
        </section>
      ) : null}

      <div className={cn("mt-5 grid items-stretch gap-0", panelOpen ? "grid-cols-1 @4xl:grid-cols-[minmax(0,1fr)_400px]" : "grid-cols-1")}>
        <section
          data-slot="context-request-table"
          className={cn("flex min-h-0 flex-col", panelOpen && "@4xl:border-r @4xl:border-border @4xl:pr-5")}
        >
          <div className="flex items-center justify-between gap-3 border-b border-border py-3">
            <h2 className="text-sm font-semibold">
              {t("contextObservation.requestsTitle")}{" "}
              <span className="text-xs font-normal text-muted-foreground">{t("contextObservation.requestsRecent", { count: filteredRequests.length })}</span>
            </h2>
            <Button variant="ghost" size="sm" onClick={() => {
              const next = !panelOpen;
              setPanelOpen(next);
              updateParam("panel", next ? undefined : "0");
            }}>
              {panelOpen ? t("contextObservation.collapse") : t("contextObservation.expand")}
            </Button>
          </div>
          <div className="min-h-0 flex-1 overflow-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-14">{t("contextObservation.tableIndex")}</TableHead>
                  <TableHead className="w-20">{t("contextObservation.tableTime")}</TableHead>
                  <TableHead>{t("contextObservation.tableModel")}</TableHead>
                  <TableHead className="text-right">{t("contextObservation.tableUsage")}</TableHead>
                  <TableHead className="w-24">{t("contextObservation.tableSource")}</TableHead>
                  <TableHead className="text-right">{t("contextObservation.tableInput")}</TableHead>
                  <TableHead className="text-right">{t("contextObservation.tableOutput")}</TableHead>
                  <TableHead className="text-right">{t("contextObservation.tableCacheRead")}</TableHead>
                  <TableHead className="text-right">{t("contextObservation.tableCost")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {[...filteredRequests].reverse().map((request) => {
                  const percent = usagePercent(request);
                  const selected = request.requestId === selectedRequest?.requestId;
                  return (
                    <TableRow
                      key={request.requestId}
                      data-state={selected ? "selected" : undefined}
                      className="cursor-pointer"
                      onClick={() => {
                        selectRequest(request);
                        setPanelTab("comp");
                      }}
                    >
                      <TableCell className="font-mono">#{request.index}</TableCell>
                      <TableCell className="font-mono text-muted-foreground">{new Date(request.startedAt).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" })}</TableCell>
                      <TableCell className="text-muted-foreground">{request.model ?? "—"}</TableCell>
                      <TableCell className="text-right">
                        <span className="inline-flex items-center gap-2">
                          {percent !== undefined ? <UsageBar percent={percent} /> : null}
                          <span className="tabular-nums">
                            {request.usedTokens !== undefined ? formatNumber(request.usedTokens, locale) : "—"}
                            {request.capacityTokens ? ` / ${formatNumber(request.capacityTokens, locale)}` : ""}
                          </span>
                        </span>
                      </TableCell>
                      <TableCell>
                        <Badge tone={request.source === "turn" ? "info" : "default"}>
                          {request.source === "turn" ? t("contextObservation.turnSnapshot") : t("contextObservation.modelCall")}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-right tabular-nums">{request.inputTokens !== undefined ? formatNumber(request.inputTokens, locale) : "—"}</TableCell>
                      <TableCell className="text-right tabular-nums">{request.outputTokens !== undefined ? formatNumber(request.outputTokens, locale) : "—"}</TableCell>
                      <TableCell className="text-right tabular-nums">{request.cacheReadTokens ? formatNumber(request.cacheReadTokens, locale) : "—"}</TableCell>
                      <TableCell className="text-right tabular-nums">{request.costUsd !== undefined ? `$${request.costUsd.toFixed(4)}` : "—"}</TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </div>
          <div className="mt-auto flex flex-wrap items-center justify-between gap-2 border-t border-border pt-2 text-xs text-muted-foreground">
            <span>{t("contextObservation.snapshotCoverage", { observed: report.coverage.withContext, total: report.coverage.totalLLMCalls })}</span>
            <span>{contentQuery.isError ? contentErrorText : contentQuery.data ? t("contextObservation.containedContent") : t("contextObservation.contentOnDemand")}</span>
          </div>
        </section>

        {panelOpen && selectedRequest ? (
          <aside data-slot="context-detail-panel" className={cn("flex min-h-0 flex-col", "@4xl:pl-5")}>
            <div className="flex items-start justify-between gap-3 border-b border-border py-3">
              <div className="min-w-0">
                <p className="text-xs text-muted-foreground">{t("contextObservation.request")}</p>
                <h2 className="mt-0.5 text-sm font-semibold">
                  {t("contextObservation.requestOption", {
                    index: selectedRequest.index,
                    time: new Date(selectedRequest.startedAt).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" }),
                  })}
                </h2>
                <p className="mt-0.5 text-2xs text-muted-foreground">
                  {selectedRequest.model ?? "—"} · {selectedRequest.source === "turn" ? t("contextObservation.turnSnapshot") : t("contextObservation.modelCall")}
                </p>
                {selectedRequest.modelCallId ? (
                  <p className="mt-0.5 truncate font-mono text-2xs text-muted-foreground">{t("contextObservation.modelCallIdLabel")} {selectedRequest.modelCallId}</p>
                ) : null}
              </div>
              <div className="flex items-center gap-1">
                <Button asChild variant="ghost" size="icon" aria-label={t("contextObservation.openTrace")}>
                  <Link to={traceHref} state={location.state}><ChevronRight className="size-4" /></Link>
                </Button>
                <Button variant="ghost" size="icon" aria-label={t("contextObservation.collapse")} onClick={() => setPanelOpen(false)}>
                  <PanelRightClose className="size-4" />
                </Button>
              </div>
            </div>
            <Tabs
              value={panelTab}
              onValueChange={(value) => {
                setPanelTab(value);
                if (value === "items") setContentRequested(true);
                updateParam("tab", value === "items" ? "items" : undefined);
              }}
              className="flex min-h-0 flex-1 flex-col"
            >
              <TabsList variant="underline" className="w-full justify-start">
                <TabsTrigger variant="underline" value="comp">{t("contextObservation.compositionTab")}</TabsTrigger>
                <TabsTrigger variant="underline" value="items">{t("contextObservation.itemsTab")}</TabsTrigger>
              </TabsList>
              <TabsContent value="comp" className="min-h-0 flex-1 overflow-auto pb-4">
                <div className="flex items-center gap-4 border-b border-border pb-3">
                  <div className="relative size-24 shrink-0" role="img" aria-label={t("contextObservation.tableUsage")}>
                    <svg viewBox="0 0 96 96" className="size-24">
                      <circle cx="48" cy="48" r="40" fill="none" strokeWidth="7" className="stroke-muted" />
                      <circle
                        cx="48" cy="48" r="40" fill="none" strokeWidth="7" strokeLinecap="round"
                        pathLength={100}
                        strokeDasharray={`${(usagePercent(selectedRequest) ?? 0).toFixed(2)} 100`}
                        transform="rotate(-90 48 48)"
                        className={cn("stroke-current", contextTone(usagePercent(selectedRequest) ?? 0))}
                      />
                    </svg>
                    <span className="absolute inset-0 flex items-center justify-center text-base font-semibold">
                      {usagePercent(selectedRequest) !== undefined ? `${(usagePercent(selectedRequest) ?? 0).toFixed(1)}%` : "—"}
                    </span>
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-baseline justify-between gap-3 border-b border-border/70 py-1 text-xs">
                      <span className="text-muted-foreground">{t("contextObservation.usedOfCapacity")}</span>
                      <span className="tabular-nums">
                        <b className="font-semibold">{selectedRequest.usedTokens !== undefined ? formatNumber(selectedRequest.usedTokens, locale) : "—"}</b>
                        {selectedRequest.capacityTokens ? ` / ${formatNumber(selectedRequest.capacityTokens, locale)}` : ""}
                      </span>
                    </div>
                    <div className="flex items-baseline justify-between gap-3 border-b border-border/70 py-1 text-xs">
                      <span className="text-muted-foreground">{t("contextObservation.remaining")}</span>
                      <span className="tabular-nums">
                        {selectedRequest.usedTokens !== undefined && selectedRequest.capacityTokens
                          ? `${formatNumber(Math.max(0, selectedRequest.capacityTokens - selectedRequest.usedTokens), locale)} ${t("contextObservation.tokensUnit")}`
                          : "—"}
                      </span>
                    </div>
                    <div className="flex flex-wrap gap-1.5 pt-2">
                      <Badge tone="success">{t("contextObservation.measured")}</Badge>
                      <Badge tone="warning">{t("contextObservation.estimated")}</Badge>
                    </div>
                  </div>
                </div>
                {breakdownItems.length ? (
                  <div className="pt-3">
                    <div className="mb-2 flex items-center justify-between text-xs">
                      <span className="font-semibold">{t("contextObservation.compositionTab")}</span>
                      <span className="text-muted-foreground">{t("contextObservation.total")} {formatNumber(selectedRequest.usedTokens ?? 0, locale)}</span>
                    </div>
                    <ContextBreakdownBar items={breakdownItems} scale={selectedRequest.usedTokens ?? 0} />
                    <div className="mt-3 grid gap-x-6 gap-y-0.5">
                      {selectedRequest.breakdown.map((segment) => (
                        <div key={segment.category} className="flex items-center gap-2 px-1.5 py-1 text-xs">
                          <span className={cn("size-2 shrink-0 rounded-sm", CATEGORY_TONE[segment.category] ?? "bg-muted-foreground")} />
                          <span className="min-w-0 flex-1 truncate text-muted-foreground">{categoryLabel(segment.category)}</span>
                          <span className="tabular-nums text-muted-foreground">{formatNumber(segment.tokens, locale)}</span>
                          <span className="w-12 text-right tabular-nums text-muted-foreground">
                            {selectedRequest.usedTokens ? `${(segment.tokens / selectedRequest.usedTokens * 100).toFixed(1)}%` : "—"}
                          </span>
                        </div>
                      ))}
                    </div>
                  </div>
                ) : (
                  <p className="pt-3 text-xs text-muted-foreground">{t("contextObservation.noBreakdown")}</p>
                )}
              </TabsContent>
              <TabsContent value="items" className="min-h-0 flex-1 overflow-auto pb-4">
                <div className="mb-2 flex flex-wrap items-center gap-1.5 pt-3">
                  <Button size="xs" variant={filter === "all" ? "secondary" : "outline"} onClick={() => setFilter("all")}>
                    {t("contextObservation.allCategories")} <span className="tabular-nums">{items.length}</span>
                  </Button>
                  {categories.map((category) => (
                    <Button key={category} size="xs" variant={filter === category ? "secondary" : "outline"} onClick={() => setFilter(filter === category ? "all" : category)}>
                      <span className={cn("size-2 rounded-sm", CATEGORY_TONE[category] ?? "bg-muted-foreground")} />
                      {categoryLabel(category)}
                      <span className="tabular-nums">{items.filter((item) => item.category === category).length}</span>
                    </Button>
                  ))}
                </div>
                {shownItems.length ? (
                  <div className="divide-y divide-border border-y border-border">
                    {shownItems.map((item) => (
                      <ItemRow
                        key={item.id}
                        item={item}
                        statusLabel={item.statusLabel}
                        emptyText={contentQuery.isError ? contentErrorText : t("contextObservation.contentNotCaptured")}
                        reconstructedText={t("contextObservation.reconstructed")}
                        open={expanded.has(item.id)}
                        onToggle={() => {
                          setExpanded((current) => {
                            const next = new Set(current);
                            if (next.has(item.id)) next.delete(item.id);
                            else next.add(item.id);
                            return next;
                          });
                        }}
                      />
                    ))}
                  </div>
                ) : (
                  <p className="py-6 text-center text-xs text-muted-foreground">
                    {contentQuery.isFetching ? t("contextObservation.loading") : contentQuery.isError ? contentErrorText : t("contextObservation.contentNotCaptured")}
                  </p>
                )}
              </TabsContent>
            </Tabs>
          </aside>
        ) : null}
      </div>
    </div>
  );
}

import { useEffect, useMemo, useState, type FormEvent } from "react";
import { BarChart3, OctagonX, ShieldCheck, ShieldX } from "lucide-react";
import { Link, useLocation, useParams, useSearchParams } from "react-router-dom";
import type { AutopilotSession } from "../../api/generated/models";
import {
  formatElapsed,
  projectSessionEvents,
  SessionEventList,
  TERMINAL_STATUSES,
  type ProjectedSessionEvent,
} from "../../components/fusion-agents/managed-session-detail-events";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { SessionChannelLabel } from "../../components/fusion-agents/session-channel-label";
import { SessionSelfHealingCard } from "../../components/fusion-agents/session-self-healing-card";
import { compact } from "../../components/observability/analytics";
import { PageColumn, PageField, PageFormField, PageFrame, PageHeader, PageSection, PageState } from "../../components/product/page";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { SaveButton } from "../../components/ui/save-button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { Textarea } from "../../components/ui/textarea";
import { useI18n } from "../../components/use-i18n";
import { classifySessionError, diagnoseSessionSelfHealing } from "../../lib/autopilot/session-error";
import { MANAGED_SESSION_STATUS_BADGE } from "../../lib/autopilot/session-status";
import { AgentThinkingStatus } from "../../components/agent-thinking-status";
import {
  subscribeAutopilotSession,
  useAutopilotAgents,
  useAutopilotSessionDetail,
  usePostAutopilotSessionEvent,
  type SessionStreamEvent,
} from "../../lib/autopilot/queries";
import { describeError } from "../../lib/query-feedback";
import { ManagedSessionTrace } from "./managed-session-trace";

export function ManagedSessionDetailPage() {
  const { t, language } = useI18n();
  const { workspaceId = "", sessionId = "" } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();
  const location = useLocation();
  const href = useAgentsHref();
  const detailQuery = useAutopilotSessionDetail(workspaceId, sessionId);
  const agentsQuery = useAutopilotAgents(workspaceId);
  const postEvent = usePostAutopilotSessionEvent(workspaceId, sessionId);

  const fromUsage = searchParams.get("from") === "usage";
  const returnSearch = (location.state as { returnSearch?: string } | null)?.returnSearch;
  const backTarget = fromUsage
    ? {
        label: t("autopilot.sessionDetail.backToUsage"),
        to: `/w/${encodeURIComponent(workspaceId)}/cowork/dashboard${returnSearch ?? ""}`,
      }
    : { label: t("autopilot.sessionDetail.back"), to: href("sessions") };
  const rawTab = searchParams.get("tab");
  const activeTab = rawTab === "trace" || rawTab === "raw" ? rawTab : "conversation";
  const handleTabChange = (nextTab: string) => {
    const next = new URLSearchParams(searchParams);
    if (nextTab === "conversation") next.delete("tab");
    else next.set("tab", nextTab);
    setSearchParams(next, { replace: true });
  };

  const [liveSession, setLiveSession] = useState<AutopilotSession | null>(null);
  const [liveEvents, setLiveEvents] = useState<SessionStreamEvent[]>([]);
  const [liveEnded, setLiveEnded] = useState(false);
  const [turnText, setTurnText] = useState("");
  const [approvalReason, setApprovalReason] = useState("");
  const refetch = detailQuery.refetch;

  const fetchedSession = detailQuery.data?.session;
  const fetchedStatus = fetchedSession?.status;
  const shouldStream = Boolean(fetchedStatus && !TERMINAL_STATUSES.has(fetchedStatus) && !liveEnded);

  useEffect(() => {
    if (!fetchedSession) return;
    setLiveSession((prev) => {
      if (!prev) return null;
      if (
        fetchedSession.status !== prev.status ||
        (fetchedSession.turnCount ?? 0) > (prev.turnCount ?? 0) ||
        fetchedSession.updatedAt > prev.updatedAt
      ) {
        return null;
      }
      return prev;
    });
  }, [fetchedSession]);
  const persistedEvents = detailQuery.data?.events ?? [];
  const projectedEvents = useMemo(
    () => projectSessionEvents(persistedEvents, liveEvents),
    [persistedEvents, liveEvents],
  );
  const rawEvents = useMemo<ProjectedSessionEvent[]>(
    () => [
      ...persistedEvents.map((ev) => ({
        key: ev.id,
        seq: ev.seq,
        kind: ev.kind,
        createdAt: ev.createdAt,
        preview: null,
        payload: ev.payload,
        isLive: false,
      })),
      ...liveEvents.map((ev, idx) => ({
        key: `raw-live-${idx}`,
        kind: ev.kind,
        preview: null,
        payload: ev.data,
        isLive: true,
      })),
    ],
    [persistedEvents, liveEvents],
  );

  useEffect(() => {
    setLiveSession(null);
    setLiveEvents([]);
    setLiveEnded(false);
  }, [workspaceId, sessionId]);

  useEffect(() => {
    if (!shouldStream) return;
    let closeStream: (() => void) | undefined;
    const connect = () => {
      if (closeStream) return;
      if (typeof document !== "undefined" && document.visibilityState === "hidden") return;
      closeStream = subscribeAutopilotSession(workspaceId, sessionId, {
        onSnapshot: (snap) => setLiveSession(snap),
        onEvent: (ev) => setLiveEvents((prev) => [...prev, ev]),
        onTerminal: () => {
          setLiveEnded(true);
          void refetch();
        },
      });
    };
    const disconnect = () => {
      closeStream?.();
      closeStream = undefined;
    };
    const onVisibility = () => {
      if (document.visibilityState === "hidden") disconnect();
      else {
        void refetch();
        connect();
      }
    };
    connect();
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      disconnect();
    };
  }, [workspaceId, sessionId, shouldStream, refetch]);

  if (detailQuery.isPending) {
    return <PageFrame><PageColumn variant="settings"><PageHeader back={backTarget} title={t("autopilot.sessionDetail.title")} /><PageState kind="loading" title={t("common.loading")} /></PageColumn></PageFrame>;
  }
  if (detailQuery.isError || !detailQuery.data) {
    return (
      <PageFrame><PageColumn variant="settings">
        <PageHeader back={backTarget} title={t("autopilot.sessionDetail.title")} />
        <PageState kind="error" title={describeError(detailQuery.error, { t }).message} />
      </PageColumn></PageFrame>
    );
  }

  const session = liveSession ?? detailQuery.data.session;
  const agentMatch = (agentsQuery.data ?? []).find((a) => a.id === session.agentId);
  const resolvedAgentName = session.agentName || agentMatch?.name || session.agentSlug;
  const totalTokens = (session.inputTokens ?? 0) + (session.outputTokens ?? 0);
  const terminal = TERMINAL_STATUSES.has(session.status);
  const pending = session.pendingApproval as { approvalId?: string; toolName?: string; argsSummary?: string } | undefined;
  const isThinking = !terminal && !pending?.approvalId && (session.status === "running" || session.status === "queued" || postEvent.isPending);

  const handleTerminate = () => {
    postEvent.mutate({ type: "session.terminate" });
  };

  const handleApproval = (approved: boolean) => {
    if (!pending?.approvalId) return;
    postEvent.mutate(
      {
        type: "tool.approval",
        approvalId: pending.approvalId,
        expectedWaitRevision: session.waitRevision ?? 0,
        approved,
        reason: approvalReason.trim() || undefined,
      },
      {
        onSuccess: () => {
          setApprovalReason("");
        },
      },
    );
  };

  const handleSendTurn = (event: FormEvent) => {
    event.preventDefault();
    if (!turnText.trim()) return;
    postEvent.mutate(
      { type: "user.message", text: turnText.trim() },
      {
        onSuccess: () => {
          setTurnText("");
        },
      },
    );
  };

  const usageHref = `/w/${encodeURIComponent(workspaceId)}/cowork/dashboard?workload=managed_agent&targetId=${encodeURIComponent(session.agentId)}`;
  const selfHealing = diagnoseSessionSelfHealing(session.errorMessage);
  const resolvedEmployeeId =
    selfHealing?.employeeId
    || agentMatch?.employeeSource?.employeeId
    || (agentMatch?.sourceMode === "employee" ? agentMatch.employeeRefId : "")
    || "";
  const currentSessionHref = href(`sessions/${session.id}`);
  let lastUserPrompt = session.summary?.trim() || "";
  for (let i = projectedEvents.length - 1; i >= 0; i -= 1) {
    const item = projectedEvents[i];
    if (item?.kind === "user.message" && item.preview?.trim()) {
      lastUserPrompt = item.preview.trim();
      break;
    }
  }

  return (
    <PageFrame className="@container">
      <PageColumn variant="settings">
        <PageHeader
          back={backTarget}
          title={
            <>
              <span>{session.summary?.trim() || t("autopilot.sessionDetail.title")}</span>
              <Badge tone={MANAGED_SESSION_STATUS_BADGE[session.status]?.tone ?? (terminal ? "muted" : "info")}>
                {MANAGED_SESSION_STATUS_BADGE[session.status] ? t(MANAGED_SESSION_STATUS_BADGE[session.status].label) : session.status}
              </Badge>
            </>
          }
          description={t("autopilot.sessionDetail.agentValue", { slug: resolvedAgentName, version: session.agentVersion })}
          actions={
            <div className="flex flex-wrap items-center gap-2">
              <Button asChild variant="outline">
                <Link to={usageHref}>
                  <BarChart3 className="size-4" aria-hidden="true" />
                  {t("autopilot.sessionDetail.viewAgentUsage")}
                </Link>
              </Button>
              {!terminal && (
                <Button type="button" variant="outline" disabled={postEvent.isPending} onClick={handleTerminate}>
                  <OctagonX className="size-4" aria-hidden="true" />
                  {t("autopilot.sessionDetail.terminate")}
                </Button>
              )}
            </div>
          }
        />

        <div className="grid gap-6">
          <div className="grid gap-3 grid-cols-2 @2xl:grid-cols-4">
            <div className="rounded-lg border border-border bg-surface-subtle px-4 py-3">
              <div className="text-xs text-muted-foreground">{t("autopilot.sessionDetail.metricTokens")}</div>
              <div className="mt-1 text-lg font-semibold tabular-nums">{totalTokens > 0 ? compact(totalTokens) : "—"}</div>
              {totalTokens > 0 && (
                <div className="mt-0.5 text-xs text-muted-foreground tabular-nums">
                  {t("autopilot.agents.tokensInOut", { input: compact(session.inputTokens ?? 0), output: compact(session.outputTokens ?? 0) })}
                </div>
              )}
            </div>
            <div className="rounded-lg border border-border bg-surface-subtle px-4 py-3">
              <div className="text-xs text-muted-foreground">{t("autopilot.sessionDetail.metricTurns")}</div>
              <div className="mt-1 text-lg font-semibold tabular-nums">{session.turnCount}</div>
            </div>
            <div className="rounded-lg border border-border bg-surface-subtle px-4 py-3">
              <div className="text-xs text-muted-foreground">{t("autopilot.sessionDetail.metricDuration")}</div>
              <div className="mt-1 text-lg font-semibold tabular-nums">{formatElapsed(session.activeElapsedMs)}</div>
            </div>
            <div className="rounded-lg border border-border bg-surface-subtle px-4 py-3">
              <div className="text-xs text-muted-foreground">{t("autopilot.sessionDetail.metricModel")}</div>
              <div className="mt-1 truncate font-mono text-sm font-semibold">{session.model || "—"}</div>
            </div>
          </div>

          {selfHealing && (
            <SessionSelfHealingCard
              workspaceId={workspaceId}
              diagnosis={selfHealing}
              resolvedEmployeeId={resolvedEmployeeId}
              currentSessionHref={currentSessionHref}
              canRetry={Boolean(!terminal && lastUserPrompt)}
              retryPending={postEvent.isPending}
              onRetry={() => postEvent.mutate({ type: "user.message", text: lastUserPrompt })}
            />
          )}

          <PageSection title={t("autopilot.sessionDetail.metaTitle")}>
            <PageField label={t("autopilot.sessionDetail.fieldId")}><code className="font-mono text-xs">{session.id}</code></PageField>
            <PageField label={t("autopilot.sessionDetail.fieldAgent")}>{t("autopilot.sessionDetail.agentValue", { slug: resolvedAgentName, version: session.agentVersion })}</PageField>
            <PageField label={t("autopilot.sessionDetail.fieldChannel")}>
              <SessionChannelLabel channel={session.channel} />
            </PageField>
            {session.callerId && (
              <PageField label={t("autopilot.sessionDetail.fieldCaller")}><code className="font-mono text-xs">{session.callerId}</code></PageField>
            )}
            {(session.environmentId || session.imageDigest) && (
              <PageField label={t("autopilot.sessionDetail.fieldEnvironment")}>
                <code className="font-mono text-xs break-all">
                  {[session.environmentId, session.imageDigest].filter(Boolean).join(" · ")}
                </code>
              </PageField>
            )}
            <PageField label={t("autopilot.sessionDetail.fieldRunId")}><code className="font-mono text-xs">{session.managedRunId}</code></PageField>
            {session.traceId && (
              <PageField label={t("autopilot.sessionDetail.fieldTraceId")}><code className="font-mono text-xs break-all">{session.traceId}</code></PageField>
            )}
            <PageField label={t("autopilot.sessionDetail.fieldTurns")}>{session.turnCount}</PageField>
            <PageField label={t("autopilot.sessionDetail.fieldWaitRev")}>{session.waitRevision ?? 0}</PageField>
            {(() => {
              const errSummary = classifySessionError(session.errorMessage);
              if (!errSummary) return null;
              return (
                <PageField label={t("autopilot.sessionDetail.fieldError")}>
                  <div className="grid gap-1.5">
                    <span className="text-destructive">{t(errSummary.headlineKey)}</span>
                    <details className="text-xs text-muted-foreground">
                      <summary className="cursor-pointer select-none hover:text-foreground">
                        {t("autopilot.sessionDetail.errorTechnicalDetails")}
                      </summary>
                      <pre className="mt-1 whitespace-pre-wrap break-all rounded border border-border bg-muted/40 p-2 font-mono text-xs text-muted-foreground">
                        {errSummary.technical}
                      </pre>
                    </details>
                  </div>
                </PageField>
              );
            })()}
          </PageSection>

          {pending?.approvalId && (
            <PageSection title={t("autopilot.sessionDetail.approvalTitle")} description={t("autopilot.sessionDetail.approvalDesc")}>
              <PageField label={t("autopilot.sessionDetail.approvalTool")}>{pending.toolName ?? "—"}</PageField>
              <PageField label={t("autopilot.sessionDetail.approvalId")}><code className="font-mono text-xs">{pending.approvalId}</code></PageField>
              {pending.argsSummary && <PageField label={t("autopilot.sessionDetail.approvalArgs")}><code className="font-mono text-xs break-all">{pending.argsSummary}</code></PageField>}
              <div className="mt-4 grid gap-3">
                <PageFormField label={t("autopilot.sessionDetail.approvalReason")} htmlFor="approval-reason">
                  <Input id="approval-reason" placeholder={t("autopilot.sessionDetail.approvalReasonPlaceholder")} value={approvalReason} onChange={(e) => setApprovalReason(e.target.value)} />
                </PageFormField>
                <div className="flex flex-wrap gap-2">
                  <Button type="button" disabled={postEvent.isPending} onClick={() => handleApproval(true)}>
                    <ShieldCheck className="size-4" aria-hidden="true" />
                    {t("autopilot.sessionDetail.approve")}
                  </Button>
                  <Button type="button" variant="destructive" disabled={postEvent.isPending} onClick={() => handleApproval(false)}>
                    <ShieldX className="size-4" aria-hidden="true" />
                    {t("autopilot.sessionDetail.deny")}
                  </Button>
                </div>
              </div>
            </PageSection>
          )}

          <PageSection
            title={t("autopilot.sessionDetail.timelineTitle")}
            titleAside={<Badge tone={liveEnded ? "muted" : "success"}>{t(liveEnded ? "autopilot.sessionDetail.liveClosed" : "autopilot.sessionDetail.liveConnected")}</Badge>}
          >
            <Tabs value={activeTab} onValueChange={handleTabChange}>
              <TabsList variant="underline" className="mb-4">
                <TabsTrigger variant="underline" value="conversation">{t("autopilot.sessionDetail.tabConversation")}</TabsTrigger>
                <TabsTrigger variant="underline" value="trace">{t("autopilot.sessionDetail.tabTrace")}</TabsTrigger>
                <TabsTrigger variant="underline" value="raw">{t("autopilot.sessionDetail.tabRawJson")}</TabsTrigger>
              </TabsList>

              <TabsContent value="conversation">
                {projectedEvents.length === 0 ? (
                  isThinking ? (
                    <AgentThinkingStatus phase={session.status === "queued" ? "queued" : "thinking"} />
                  ) : (
                    <p className="text-xs text-muted-foreground">{t("autopilot.sessionDetail.noEvents")}</p>
                  )
                ) : (
                  <>
                    <SessionEventList items={projectedEvents} mode="conversation" language={language} t={t} />
                    {isThinking && <AgentThinkingStatus phase={session.status === "queued" ? "queued" : "thinking"} className="mt-3" />}
                  </>
                )}

                {!terminal && (
                  <form onSubmit={handleSendTurn} className="mt-5 grid gap-3 border-t border-border pt-4">
                    <PageFormField label={t("autopilot.sessionDetail.turnLabel")} htmlFor="next-turn-msg">
                      <Textarea
                        id="next-turn-msg"
                        rows={3}
                        placeholder={t("autopilot.sessionDetail.turnPlaceholder")}
                        value={turnText}
                        onChange={(e) => setTurnText(e.target.value)}
                      />
                    </PageFormField>
                    {postEvent.isError && <p role="alert" className="text-xs text-destructive">{describeError(postEvent.error, { t }).message}</p>}
                    <div className="flex justify-end">
                      <SaveButton pending={postEvent.isPending} pendingLabel={t("autopilot.sessionDetail.sendingTurn")} disabled={!turnText.trim()}>
                        {t("autopilot.sessionDetail.sendTurn")}
                      </SaveButton>
                    </div>
                  </form>
                )}
              </TabsContent>

              <TabsContent value="trace">
                <ManagedSessionTrace workspaceId={workspaceId} session={session} />
              </TabsContent>

              <TabsContent value="raw">
                {rawEvents.length === 0 ? (
                  <p className="text-xs text-muted-foreground">{t("autopilot.sessionDetail.noEvents")}</p>
                ) : (
                  <SessionEventList items={rawEvents} mode="raw" language={language} t={t} />
                )}
              </TabsContent>
            </Tabs>
          </PageSection>
        </div>
      </PageColumn>
    </PageFrame>
  );
}

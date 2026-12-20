import { Suspense, useEffect, useMemo, useState } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { Navigate, Route, Routes, useLocation, useParams } from "react-router-dom";
import { PageState } from "../../components/product/page";
import { useI18n } from "../../components/use-i18n";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import type { FusionAgentsApi } from "../../lib/fusion-agents/contract";
import { HttpFusionAgentsApi } from "../../lib/fusion-agents/http-api";
import { agentsReadCache } from "../../lib/fusion-agents/queries";
import { lazyRoute } from "../../lib/route-loading";

const FlowEditorPage = lazyRoute(() => import("./flow-editor-page").then((m) => ({ default: m.FlowEditorPage })));
const FlowRunPage = lazyRoute(() => import("./flow-run-page").then((m) => ({ default: m.FlowRunPage })));
const FlowsPage = lazyRoute(() => import("./flows-page").then((m) => ({ default: m.FlowsPage })));
const EnvironmentsPage = lazyRoute(() => import("./environments-page").then((m) => ({ default: m.EnvironmentsPage })));
const NotificationConnectionsPage = lazyRoute(() => import("../notification-connections-page").then((m) => ({ default: m.NotificationConnectionsPage })));
const RunPage = lazyRoute(() => import("./run-pages").then((m) => ({ default: m.RunPage })));
const RunsPage = lazyRoute(() => import("./run-pages").then((m) => ({ default: m.RunsPage })));
const ManagedAgentsPage = lazyRoute(() => import("./managed-agents-page").then((m) => ({ default: m.ManagedAgentsPage })));
const ManagedAgentEditorPage = lazyRoute(() => import("./managed-agent-editor-page").then((m) => ({ default: m.ManagedAgentEditorPage })));
const ManagedSessionsPage = lazyRoute(() => import("./managed-sessions-page").then((m) => ({ default: m.ManagedSessionsPage })));
const ManagedSessionDetailPage = lazyRoute(() => import("./managed-session-detail-page").then((m) => ({ default: m.ManagedSessionDetailPage })));

/** 运行页需要轮询运行进度。 */
const LIVE_PATH = /\/agents\/(?:runs(?:\/|$)|flows\/[^/]+\/run(?:\/|$))/;

function useFusionAgentsApi(workspaceId: string, client: QueryClient, override?: FusionAgentsApi): FusionAgentsApi | undefined {
  const isMockMode = import.meta.env.VITE_FUSION_AGENTS_MOCK === "1";
  const [mockApi, setMockApi] = useState<FusionAgentsApi>();
  useEffect(() => {
    if (override || !isMockMode) return;
    let active = true;
    void import("../../lib/fusion-agents/test/mock-api").then((m) => {
      if (active) setMockApi(new m.MockFusionAgentsApi());
    });
    return () => { active = false; };
  }, [override, isMockMode]);
  return useMemo(
    () => override ?? (isMockMode ? mockApi : new HttpFusionAgentsApi(workspaceId, { cache: agentsReadCache(client, workspaceId) })),
    [override, isMockMode, mockApi, workspaceId, client],
  );
}

/** 挂在 /w/:workspaceId/agents/* 下。测试可以传入 api。 */
export function FusionAgentsRoutes({ api }: { api?: FusionAgentsApi }) {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const live = LIVE_PATH.test(useLocation().pathname);
  const client = useQueryClient();
  const value = useFusionAgentsApi(workspaceId, client, api);
  if (!value) return <PageState kind="loading" title={t("common.loading")} />;
  return (
    <FusionAgentsApiProvider key={workspaceId} api={value} scope={workspaceId} live={live}>
      <Suspense fallback={<PageState kind="loading" title={t("common.loading")} />}>
        <Routes>
          <Route index element={<Navigate replace to="managed" />} />
          <Route path="managed" element={<ManagedAgentsPage />} />
          <Route path="managed-agents" element={<Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/agents/managed`} />} />
          <Route path="managed-agents/*" element={<Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/agents/managed`} />} />
          <Route path="managed/new" element={<ManagedAgentEditorPage />} />
          <Route path="managed/:agentId" element={<ManagedAgentEditorPage />} />
          <Route path="sessions" element={<ManagedSessionsPage />} />
          <Route path="sessions/:sessionId" element={<ManagedSessionDetailPage />} />
          <Route path="flows" element={<FlowsPage />} />
          <Route path="flows/new" element={<FlowEditorPage isNew />} />
          <Route path="flows/:flowId" element={<FlowEditorPage />} />
          <Route path="flows/:flowId/run" element={<FlowRunPage />} />
          <Route path="runs" element={<RunsPage />} />
          <Route path="runs/:runId" element={<RunPage />} />
          <Route path="inbox" element={<Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/inbox`} />} />
          <Route path="environments" element={<EnvironmentsPage />} />
          <Route path="connections" element={<NotificationConnectionsPage />} />
        </Routes>
      </Suspense>
    </FusionAgentsApiProvider>
  );
}

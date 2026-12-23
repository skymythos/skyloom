import { QueryClient, QueryClientContext, type QueryKey } from "@tanstack/react-query";
import { useConsoleStateQuery, useConsoleStateTopicMode } from "../components/console-state-provider";
import { useContext, useEffect, useRef, useState } from "react";
import { ApiClientError } from "../api/errors";
import { getProjectWorkbenchEvents, getProjectWorkbenchSnapshot, validWorkbenchScope, validWorkbenchSnapshot, type WorkbenchEvents, type WorkbenchScopeInput, type WorkbenchSnapshot } from "../api/project-workbench";
import { executionEnvironmentKey } from "./execution-environment";

export class WorkbenchResetRequired extends Error {}

function workbenchAccessLost(error: unknown) {
  return error instanceof ApiClientError && [401, 403, 404].includes(error.status);
}

function workbenchMustReset(error: unknown) {
  return error instanceof WorkbenchResetRequired || error instanceof ApiClientError && (
    workbenchAccessLost(error) || error.status === 409 ||
    ["chat.workbench_invalid_scope", "chat.workbench_invalid_threads", "response.invalid"].includes(error.code)
  );
}

async function readWorkbenchSnapshot(input: WorkbenchScopeInput, signal: AbortSignal, recovering: boolean) {
  const snapshot = await getProjectWorkbenchSnapshot(input, signal);
  if (!validWorkbenchSnapshot(snapshot, input) || !Number.isSafeInteger(snapshot.watermark) || snapshot.watermark < 0 || recovering && snapshot.stale) throw new WorkbenchResetRequired();
  return snapshot;
}

function discardWorkbenchSnapshot(client: QueryClient, queryKey: QueryKey) {
  if (!client.getQueryState(queryKey) || client.getQueryData(queryKey) === null) return;
  client.setQueryData<WorkbenchSnapshot | null>(queryKey, null);
  void client.invalidateQueries({ queryKey, exact: true, refetchType: "none" });
}

/** 游标只在批次连续且作用域一致时前进；所有业务变化以服务端快照替换。 */
export function applyWorkbenchEvents(current: WorkbenchSnapshot, cursor: number, batch: WorkbenchEvents, input: WorkbenchScopeInput) {
  if (batch.schemaVersion !== 1 || batch.resetRequired || !validWorkbenchScope(batch.scope, input) || batch.scope.key !== current.scope.key ||
    !Array.isArray(batch.events) || !Number.isSafeInteger(batch.nextCursor) || !Number.isSafeInteger(batch.watermark)) throw new WorkbenchResetRequired();
  let next = current;
  let position = cursor;
  for (const event of batch.events) {
    if (event.schemaVersion !== 1 || event.scopeKey !== current.scope.key || !Number.isSafeInteger(event.projectSequence)) throw new WorkbenchResetRequired();
    if (event.projectSequence <= position) continue;
    if (event.projectSequence !== position + 1) throw new WorkbenchResetRequired();
    if (event.snapshot) {
      const snapshot = event.snapshot;
      if (!validWorkbenchSnapshot(snapshot, input) || snapshot.scope.key !== current.scope.key || snapshot.watermark !== event.projectSequence) throw new WorkbenchResetRequired();
      next = snapshot;
    }
    position = event.projectSequence;
  }
  if (batch.nextCursor !== position || batch.watermark < position || position === cursor && batch.watermark > position) throw new WorkbenchResetRequired();
  const telemetry = batch.snapshot;
  if (telemetry) {
    if (batch.watermark !== position || !validWorkbenchSnapshot(telemetry, input) || telemetry.scope.key !== current.scope.key || telemetry.watermark !== position) throw new WorkbenchResetRequired();
    next = telemetry;
  }
  if (position === batch.watermark && next.watermark !== position) throw new WorkbenchResetRequired();
  return { snapshot: next, cursor: position };
}

type WorkbenchState = { snapshot?: WorkbenchSnapshot; error?: unknown; loading: boolean; stale: boolean; unauthorized: boolean };
const initial: WorkbenchState = { loading: true, stale: false, unauthorized: false };

/** scope 改变会取消旧请求并清空可见数据；失权同样清除水位与快照。 */
export function useProjectWorkbench(input: WorkbenchScopeInput & { enabled?: boolean }) {
  const enabled = input.enabled !== false;
  const [state, setState] = useState<WorkbenchState & { scope: string }>({ ...initial, scope: "" });
  const currentState = useRef(state);
  currentState.current = state;
  const inheritedClient = useContext(QueryClientContext);
  const [localClient] = useState(() => new QueryClient({ defaultOptions: { queries: { gcTime: 0, retry: false } } }));
  const client = inheritedClient ?? localClient;
  useEffect(() => () => { if (!inheritedClient) localClient.clear(); }, [inheritedClient, localClient]);
  const topic = useConsoleStateTopicMode("chat.threads");
  const [refreshKey, setRefreshKey] = useState(0);
  const handledRefresh = useRef(0);
  const environmentKey = executionEnvironmentKey(input.environment);
  const scope = JSON.stringify([input.workspaceId, environmentKey, input.projectId, input.parentConversationId]);
  const queryKey = ["chat-project-workbench", input.workspaceId, environmentKey, input.projectId, input.parentConversationId] as const;
  const notification = useConsoleStateQuery<WorkbenchSnapshot | null>({
    queryKey,
    queryFn: async ({ signal, client, queryKey }) => {
      try {
        return await readWorkbenchSnapshot(input, signal, client.getQueryData(queryKey) === null);
      } catch (error) {
        if (!signal.aborted && workbenchMustReset(error)) discardWorkbenchSnapshot(client, queryKey);
        throw error;
      }
    },
    enabled: enabled && topic.enabled && topic.mode !== "legacy",
    staleTime: Infinity, retry: false,
  }, client);
  useEffect(() => {
    if (!enabled) return;
    if (topic.status === "unauthorized") {
      setState({ scope, error: notification.error ?? undefined, loading: false, stale: false, unauthorized: true });
      return;
    }
    if (topic.mode === "legacy") return;
    if (workbenchMustReset(notification.error) || notification.data === null && notification.isError) setState({ scope, error: notification.error, loading: false, stale: false, unauthorized: workbenchAccessLost(notification.error) });
    else if (notification.data) setState({ scope, snapshot: notification.data, loading: false, stale: notification.data.stale || notification.isError, error: notification.error ?? undefined, unauthorized: false });
    else if (notification.isError) setState(previous => ({ scope, snapshot: previous.scope === scope ? previous.snapshot : undefined, loading: false, stale: previous.scope === scope && Boolean(previous.snapshot), error: notification.error, unauthorized: false }));
  }, [enabled, topic.mode, topic.status, notification.data, notification.error, notification.isError, scope]);
  const legacyActive = enabled && topic.enabled && topic.mode === "legacy";
  useEffect(() => {
    if (!legacyActive) return;
    let stopped = false;
    let timer: number | undefined;
    let snapshot = currentState.current.scope === scope && client.getQueryData(queryKey) !== null ? currentState.current.snapshot : undefined;
    let cursor = snapshot?.watermark ?? 0;
    let forceSnapshot = handledRefresh.current !== refreshKey;
    handledRefresh.current = refreshKey;
    const abort = new AbortController();
    if (!snapshot) setState({ ...initial, scope });
    const clearSnapshot = () => {
      snapshot = undefined;
      cursor = 0;
      void client.cancelQueries({ queryKey, exact: true });
      discardWorkbenchSnapshot(client, queryKey);
    };
    const handleError = (error: unknown) => {
      if (stopped) return;
      if (workbenchMustReset(error)) clearSnapshot();
      setState({ scope, snapshot, error, loading: false, stale: Boolean(snapshot), unauthorized: workbenchAccessLost(error) });
    };
    const loadSnapshot = async () => {
      const next = await readWorkbenchSnapshot(input, abort.signal, client.getQueryData(queryKey) === null);
      if (stopped) return;
      if (client.getQueryData(queryKey) === null) client.setQueryData(queryKey, next);
      snapshot = next;
      cursor = next.watermark;
      setState({ scope, snapshot: next, loading: false, stale: next.stale, unauthorized: false });
    };
    const poll = async () => {
      if (stopped) return;
      try {
        if (snapshot && client.getQueryData(queryKey) === null) {
          snapshot = undefined;
          cursor = 0;
          setState({ ...initial, scope });
        }
        if (!snapshot || forceSnapshot) { await loadSnapshot(); forceSnapshot = false; }
        else {
          const batch = await getProjectWorkbenchEvents(input, cursor, abort.signal);
          if (stopped) return;
          try {
            const applied = applyWorkbenchEvents(snapshot, cursor, batch, input);
            cursor = applied.cursor;
            // 中间页只推进读取游标，历史快照不能覆盖已显示的完整状态和过期标记。
            if (cursor < batch.watermark) {
              setState(previous => previous.scope === scope ? { ...previous, loading: true } : previous);
            } else {
              snapshot = applied.snapshot;
              setState({ scope, snapshot, loading: false, stale: snapshot.stale, unauthorized: false });
            }
          } catch (error) {
            if (!(error instanceof WorkbenchResetRequired)) throw error;
            clearSnapshot();
            setState({ ...initial, scope });
            await loadSnapshot();
          }
        }
        if (!stopped) timer = window.setTimeout(() => void poll(), 1000);
      } catch (error) {
        if (stopped || error instanceof DOMException && error.name === "AbortError") return;
        handleError(error);
        if (!workbenchAccessLost(error)) timer = window.setTimeout(() => void poll(), 3000);
      }
    };
    void poll();
    return () => { stopped = true; abort.abort(); if (timer) window.clearTimeout(timer); };
  }, [client, input.workspaceId, input.projectId, input.parentConversationId, environmentKey, refreshKey, legacyActive, scope]);
  const notificationRejected = topic.mode !== "legacy" && workbenchMustReset(notification.error);
  let visibleState: WorkbenchState = !enabled || state.scope !== scope ? initial : state;
  if (enabled && (topic.status === "unauthorized" || notificationRejected)) {
    visibleState = { loading: false, stale: false, unauthorized: topic.status === "unauthorized" || workbenchAccessLost(notification.error), error: notification.error ?? undefined };
  } else if (notification.data === null) visibleState = { ...visibleState, snapshot: undefined, stale: false };
  return { ...visibleState, refresh: () => {
    if (!enabled) return;
    if (topic.status === "unauthorized") { topic.recheckAccess?.(); return; }
    if (topic.mode !== "legacy") void notification.refetch();
    else setRefreshKey(value => value + 1);
  } };
}

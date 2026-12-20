// Fusion Agents 的查询定义：每个键的 queryOptions 工厂、轮询规则、写入后的失效规则和 HTTP 实现使用的缓存。
import { queryOptions, type QueryClient } from "@tanstack/react-query";
import { adaptivePollInterval } from "../query-feedback";
import type { Capability, FusionAgentsApi, RunDetail, RunSummary, WaitItem } from "./contract";
import { GC_MS, isRunFinished, STALE_MS, type DataChange, type ReadCache } from "./query-keys";

/** 查询键以工作区开头，切换工作区后不显示上一个工作区的缓存。 */
export type AgentsRoot = readonly ["fusion-agents", string];

/** 工作区的查询键前缀。页面查询和 HTTP 实现的内部缓存都用它，两者的键一致。 */
export function agentsRoot(scope: string): AgentsRoot {
  return ["fusion-agents", scope];
}

/** 查询需要的上下文。live 为 true 时（运行页和待办页）运行和待办会轮询。 */
export interface QueryScope {
  api: FusionAgentsApi;
  root: AgentsRoot;
  live: boolean;
}

/** 有进行中的运行或待处理的待办时的轮询间隔。页面不可见时不轮询。 */
export const POLL_MS = 4000;
/** 没有进行中的数据时的轮询间隔：定时和 Webhook 会发起新的运行和审批，列表需要显示它们。 */
export const IDLE_POLL_MS = 30_000;

/** 每个键的 queryOptions。staleTime 见 STALE_MS。 */
export const agentsQuery = {
  environments: ({ api, root }: QueryScope, capabilities: Capability[] = []) => queryOptions({ queryKey: [...root, "environments", ...capabilities.map((c) => c.id).sort()], queryFn: () => api.listEnvironments(capabilities), staleTime: STALE_MS.environments }),
  imGroups: ({ api, root }: QueryScope) => queryOptions({ queryKey: [...root, "im-groups"], queryFn: () => api.listGroups(), staleTime: STALE_MS["im-groups"] }),
  deliveryTargets: ({ api, root }: QueryScope) => queryOptions({ queryKey: [...root, "delivery-targets"], queryFn: () => api.listDeliveryTargets(), staleTime: STALE_MS["delivery-targets"] }),
  members: ({ api, root }: QueryScope) => queryOptions({ queryKey: [...root, "members"], queryFn: () => api.listMembers(), staleTime: STALE_MS.members }),
  /** 可以作为事件触发来源的 Git Connector。 */
  eventConnectors: ({ api, root }: QueryScope) => queryOptions({ queryKey: [...root, "event-connectors"], queryFn: () => api.listEventConnectors(), staleTime: STALE_MS["event-connectors"] }),
  /** Connector 事件目录。静态数据，同一工作区内复用。 */
  connectorEventCatalog: ({ api, root }: QueryScope) => queryOptions({ queryKey: [...root, "connector-event-catalog"], queryFn: () => api.getConnectorEventCatalog(), staleTime: STALE_MS["connector-event-catalog"] }),
  flows: ({ api, root }: QueryScope) => queryOptions({ queryKey: [...root, "flows"], queryFn: () => api.listFlows(), staleTime: STALE_MS.flows }),
  flow: ({ api, root }: QueryScope, id: string) => queryOptions({ queryKey: [...root, "flow", id], queryFn: () => api.getFlow(id), staleTime: STALE_MS.flow }),
  /** 已发布版本的触发入口。签名密钥只返回给工作区管理员。 */
  trigger: ({ api, root }: QueryScope, id: string) => queryOptions({ queryKey: [...root, "trigger", id], queryFn: () => api.getFlowTrigger(id), staleTime: STALE_MS.trigger }),
  /** 定时接下来的触发时间。键是 Cron 和时区；同一个键不重新计算。 */
  schedulePreview: ({ api, root }: QueryScope, cron: string, timezone: string) => queryOptions({ queryKey: [...root, "schedule-preview", cron, timezone], queryFn: () => api.previewSchedule(cron, timezone), staleTime: STALE_MS["schedule-preview"] }),
  runs: (scope: QueryScope) => queryOptions({ queryKey: [...scope.root, "runs"], queryFn: () => scope.api.listRuns(), staleTime: STALE_MS.runs, refetchInterval: adaptivePollInterval<RunSummary[]>({ baseMs: POLL_MS, maxMs: 30_000, idleMs: scope.live ? IDLE_POLL_MS : undefined, when: (query) => scope.live && (query.state.data ?? []).some((r) => !isRunFinished(r.status)) }), refetchIntervalInBackground: false }),
  run: (scope: QueryScope, id: string) => queryOptions({ queryKey: [...scope.root, "run", id], queryFn: () => scope.api.getRun(id), enabled: Boolean(id), staleTime: STALE_MS.run, refetchInterval: adaptivePollInterval<RunDetail>({ baseMs: POLL_MS, maxMs: 30_000, when: (query) => scope.live && query.state.data !== undefined && !isRunFinished(query.state.data.status) }), refetchIntervalInBackground: false }),
  waits: (scope: QueryScope, runWaiting?: boolean) => queryOptions({ queryKey: [...scope.root, "waits"], queryFn: () => scope.api.listWaits(), staleTime: STALE_MS.waits, refetchInterval: adaptivePollInterval<WaitItem[]>({ baseMs: POLL_MS, maxMs: 30_000, idleMs: scope.live && runWaiting === undefined ? IDLE_POLL_MS : undefined, when: (query) => scope.live && (Boolean(runWaiting) || (query.state.data?.length ?? 0) > 0) }), refetchIntervalInBackground: false }),
};

/**
 * 写入后的缓存处理：已删除的编排移除缓存；写入方已知的编排直接写入缓存；其余受影响的键失效。
 * 没有 change 时让全部数据失效。lazy 时只标记失效，下次使用时再读取；stale 中的键总是只标记失效。
 */
export function applyChange(client: QueryClient, root: AgentsRoot, change?: DataChange) {
  if (!change) return void client.invalidateQueries({ queryKey: root });
  if (change.removedFlowId) client.removeQueries({ queryKey: [...root, "flow", change.removedFlowId], exact: true });
  const known = change.flow;
  if (known) client.setQueryData([...root, "flow", known.id], known);
  const keys: readonly unknown[] = change.keys;
  void client.invalidateQueries({
    queryKey: root,
    refetchType: change.lazy ? "none" : "active",
    predicate: ({ queryKey }) => keys.includes(queryKey[2]) && !(known && queryKey[2] === "flow" && queryKey[3] === known.id),
  });
  const stale: readonly unknown[] = change.stale ?? [];
  if (stale.length) void client.invalidateQueries({ queryKey: root, refetchType: "none", predicate: ({ queryKey }) => stale.includes(queryKey[2]) });
}

/** HTTP 实现使用的缓存：staleTime 内复用查询缓存，同时进行的读取合并为一次。键的前缀与页面查询相同。 */
export function agentsReadCache(client: QueryClient, scope: string): ReadCache {
  return {
    read: (key, load, staleTime) => client.fetchQuery({ queryKey: [...agentsRoot(scope), ...key], queryFn: load, staleTime, gcTime: GC_MS[key[0]] }),
  };
}

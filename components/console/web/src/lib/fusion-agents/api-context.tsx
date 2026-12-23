import { createContext, useCallback, useContext, useEffect, useMemo, type ReactNode } from "react";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { Capability, FlowCommand, FlowDefinition, FusionAgentsApi } from "./contract";
import { agentsQuery, agentsRoot, applyChange, type AgentsRoot, type QueryScope } from "./queries";
import { STALE_MS } from "./query-keys";

export { POLL_MS } from "./queries";

const ApiContext = createContext<QueryScope | null>(null);

/**
 * 写入后只让受影响的数据失效。live 为 true 时（运行页和待办页），页面可见期间轮询：进行中的运行和待办每 4 秒；
 * 运行列表和待办页没有进行中的数据时每 30 秒，以便显示定时和 Webhook 发起的运行；运行详情在运行结束后停止。
 */
export function FusionAgentsApiProvider({ api, scope = "", live = false, children }: { api: FusionAgentsApi; scope?: string; live?: boolean; children: ReactNode }) {
  const client = useQueryClient();
  const root = useMemo<AgentsRoot>(() => agentsRoot(scope), [scope]);
  const value = useMemo(() => ({ api, root, live }), [api, root, live]);
  useEffect(() => api.subscribe((change) => applyChange(client, root, change)), [api, client, root]);
  return <ApiContext.Provider value={value}>{children}</ApiContext.Provider>;
}

function useScope() {
  const value = useContext(ApiContext);
  if (!value) throw new Error("useFusionAgentsApi must be used inside FusionAgentsApiProvider");
  return value;
}

/** 查询上下文：写操作的 hook 用它读取和写入同一份缓存。 */
export const useAgentsScope = useScope;

export function useFusionAgentsApi() {
  return useScope().api;
}

export const useEnvironments = (capabilities: Capability[] = []) => useQuery(agentsQuery.environments(useScope(), capabilities));
/** 只读取当前 Agent 使用的能力和已发布模板。 */
export const useCapabilities = (refs: string[]) => {
  const { api, root } = useScope();
  const selected = [...new Set(refs)].sort();
  return useQuery({ queryKey: [...root, "capabilities", ...selected], queryFn: () => api.listCapabilities(selected), staleTime: STALE_MS["capabilities"] });
};
export const useSettledCapabilities = (refs: string[]) => {
  const { api, root } = useScope();
  const selected = [...new Set(refs)].sort();
  return useQuery({
    queryKey: [...root, "capabilities-settled", ...selected],
    queryFn: () =>
      api.listCapabilitiesSettled
        ? api.listCapabilitiesSettled(selected)
        : api.listCapabilities(selected).then((capabilities) => ({ capabilities, unavailableRefs: [] })),
    staleTime: STALE_MS["capabilities"],
  });
};
export const useImGroups = () => useQuery(agentsQuery.imGroups(useScope()));
export const useDeliveryTargets = () => useQuery(agentsQuery.deliveryTargets(useScope()));
/** 工作区事件来源及服务端就绪状态；未就绪条目保留用于解释不可用原因。 */
export const useEventConnectors = () => useQuery(agentsQuery.eventConnectors(useScope()));
/** Connector 事件目录：选择就绪来源后读取，其他调用方默认启用。 */
export const useConnectorEventCatalog = (enabled = true) => useQuery({ ...agentsQuery.connectorEventCatalog(useScope()), enabled });
export const useFlows = () => useQuery(agentsQuery.flows(useScope()));
export const useFlow = (id: string, enabled = Boolean(id)) => useQuery({ ...agentsQuery.flow(useScope(), id), enabled });
/** 已发布版本的 Webhook 地址和签名密钥。只在启动方式是 Webhook 或事件时读取。 */
export const useFlowTrigger = (id: string, enabled: boolean) => useQuery({ ...agentsQuery.trigger(useScope(), id), enabled });
/** 定时接下来的触发时间。enabled 为 false 时（Cron 在本地检查中无效）不请求。改 Cron 时先显示上一次的结果，避免闪烁。 */
export const useSchedulePreview = (cron: string, timezone: string, enabled: boolean) => useQuery({ ...agentsQuery.schedulePreview(useScope(), cron, timezone), enabled, placeholderData: keepPreviousData });
export const useRuns = () => useQuery(agentsQuery.runs(useScope()));
export const useRun = (id: string) => useQuery(agentsQuery.run(useScope(), id));
/**
 * 待办。待办页不传参数。运行页传 runWaiting：只在当前运行等待时读取和轮询，以便及时显示它的问题；
 * 其他时候使用已有的缓存，不发请求。
 */
export const useWaits = (runWaiting?: boolean) => useQuery({ ...agentsQuery.waits(useScope(), runWaiting), enabled: runWaiting !== false });

/** 读取运行详情。重新运行时用它取得列表项没有的输入。 */
export function useLoadRun() {
  const scope = useScope();
  const client = useQueryClient();
  return useCallback((id: string) => client.fetchQuery(agentsQuery.run(scope, id)), [client, scope]);
}

/**
 * 状态转换。调用方没有给出编排时，只使用未过期、未失效的缓存，避免用旧编排推出转换后的编排；
 * 缓存不可用时不带编排，由写入通知让编排失效后重新读取。
 */
export function useTransitionFlow() {
  const scope = useScope();
  const client = useQueryClient();
  return useCallback((id: string, command: FlowCommand, current?: FlowDefinition) => {
    const cached = client.getQueryCache().find<FlowDefinition>({ queryKey: agentsQuery.flow(scope, id).queryKey, exact: true });
    const fresh = cached?.state.data !== undefined && !cached.isStaleByTime(STALE_MS.flow) ? cached.state.data : undefined;
    return scope.api.transitionFlow(id, command, current ?? fresh);
  }, [client, scope]);
}

/**
 * 保存前先写入草稿；成功后用服务端返回值覆盖，保证草稿版本号是最新的。
 * 失败时恢复写入前的缓存；保存期间其他写入（另一次保存、暂停、恢复运行）已经更新了缓存时不恢复，避免用旧值覆盖。
 * 失败原因由编辑页在保存状态处显示，不弹 toast。
 */
export function useSaveFlow() {
  const scope = useScope();
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ flow, draftOnly }: { flow: FlowDefinition; draftOnly: boolean }) => scope.api.saveFlow(flow, { draftOnly }),
    onMutate: ({ flow }) => {
      const key = agentsQuery.flow(scope, flow.id).queryKey;
      const previous = client.getQueryData(key);
      const optimistic = client.setQueryData(key, flow);
      return { previous, optimistic };
    },
    onError: (_error, { flow }, context) => {
      const key = agentsQuery.flow(scope, flow.id).queryKey;
      if (context && client.getQueryData(key) === context.optimistic) client.setQueryData(key, context.previous);
    },
    onSuccess: (saved) => { client.setQueryData(agentsQuery.flow(scope, saved.id).queryKey, saved); },
    meta: { feedback: { error: "inline" } },
  });
}

export function useConcurrencySettings() {
  const scope = useScope();
  return useQuery({ queryKey: ["automation-concurrency", scope.root[1]], queryFn: () => scope.api.getConcurrencySettings(), staleTime: STALE_MS.flow });
}

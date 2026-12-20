import { useI18n } from "./use-i18n";
import { createContext, useContext, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { useMutation, type UseMutationOptions, type UseMutationResult, useQuery, useQueryClient, type DefaultError, type QueryClient, type QueryKey, type UseQueryOptions, type UseQueryResult } from "@tanstack/react-query";
import { ConsoleStateConnection, type StateSnapshot } from "../lib/console-state/connection";
import { InvalidationCoordinator } from "../lib/console-state/invalidation-coordinator";
import { isInboxQuery, matchesScope, personalEnvironmentKey, queryTopic, type StateTopic } from "../lib/console-state/query-registry";
import { ClientDraftScope, ClientDraftScopeContext, registerClientDraftScope } from "../lib/client-draft-scope";
import { purgeLocalChatStore } from "../lib/local-chat-store/client";
import { registerChatModelStorage } from "./use-chat-model-selection";

const QueryVisibility = createContext(true);
export function ConsoleStateVisibility({ visible, children }: { visible: boolean; children: ReactNode }) {
  return <QueryVisibility.Provider value={visible}>{children}</QueryVisibility.Provider>;
}

const ConsoleStateContext = createContext<ConsoleStateConnection | undefined>(undefined);
const emptySnapshot: StateSnapshot = { status: "legacy", modes: {}, inboxIdentity: "verified" };
const emptySubscribe = () => () => undefined;
const getEmptySnapshot = () => emptySnapshot;

/** Shell 共享状态流，切换 Workspace 时取消旧分区读取；个人环境缓存仍按 User 隔离。 */
export function ConsoleStateProvider({ userId, workspaceId, children }: { userId: string; workspaceId: string; children: ReactNode }) {
  const client = useQueryClient();
  const [mountedIdentity, setMountedIdentity] = useState(userId);
  const currentScope = useRef({ userId, workspaceId });
  currentScope.current = { userId, workspaceId };
  const connection = useMemo(() => new ConsoleStateConnection(new InvalidationCoordinator(client, { userId, workspaceId })), [client, userId, workspaceId]);
  const draftScope = useMemo(() => new ClientDraftScope(userId, workspaceId), [userId, workspaceId]);
  useEffect(() => {
    registerClientDraftScope(draftScope);
    registerChatModelStorage(draftScope);
    const unsubscribe = connection.subscribe(() => {
      const { status } = connection.getSnapshot();
      if (status === "unauthorized") {
        draftScope.clear();
        void purgeLocalChatStore(userId);
      } else if (status === "live" && userId) { draftScope.activate(); registerChatModelStorage(draftScope); }
    });
    if (userId) connection.start();
    setMountedIdentity(userId);
    // 空身份从未拥有查询；其旧 effect 清理不能删除认证完成后刚创建的新 scope 缓存。
    return () => {
      unsubscribe(); draftScope.clear();
      connection.stop(currentScope.current.userId === userId && currentScope.current.workspaceId !== workspaceId, Boolean(userId));
    };
  }, [connection, draftScope, userId, workspaceId]);
  // 身份变化先卸载旧子树；旧 effect 完成清理后才挂载新身份，避免复用旧缓存或删掉新 Query。
  return <ConsoleStateContext.Provider value={connection}><ClientDraftScopeContext.Provider value={draftScope}>{mountedIdentity === userId ? children : null}</ClientDraftScopeContext.Provider></ConsoleStateContext.Provider>;
}

/** 通知覆盖的查询集中恢复；混合收件箱继续轮询并共用暂停及权限代次。 */
export function useConsoleStateQuery<TQueryFnData = unknown, TError = DefaultError, TData = TQueryFnData, TKey extends QueryKey = QueryKey>(options: UseQueryOptions<TQueryFnData, TError, TData, TKey>, queryClient?: QueryClient): UseQueryResult<TData, TError> {
  const connection = useContext(ConsoleStateContext);
  const snapshot = useSyncExternalStore(connection?.subscribe ?? emptySubscribe, connection?.getSnapshot ?? getEmptySnapshot);
  const visible = useContext(QueryVisibility);
  const originalKey = options.queryKey;
  const topic = queryTopic(originalKey);
  const inbox = isInboxQuery(originalKey);
  const inboxBlocked = inbox && snapshot.inboxIdentity !== "verified";
  const coordinator = topic || inbox ? connection?.coordinator : undefined;
  const inScope = !inbox || !coordinator || matchesScope(originalKey, coordinator.scope);
  const key = coordinator && topic === "environment.personal" ? personalEnvironmentKey(coordinator.scope.userId) : originalKey;
  const paused = ["suspended", "offline", "unauthorized"].includes(snapshot.status);
  const notification = topic && snapshot.modes[topic] === "notification";
  const ownsRecovery = Boolean(topic && connection?.covered(topic) && !["legacy", "incompatible"].includes(snapshot.status));
  // modes 清空表示租期/连接待校验，不能因此重启已迁移查询的短周期轮询。
  const centralized = coordinator && (notification || ownsRecovery);
  const queryFn = options.queryFn;
  const wrapped = coordinator && typeof queryFn === "function" ? async (context: Parameters<typeof queryFn>[0]) => coordinator.read(key, () => Promise.resolve(queryFn(context)), inbox ? context.signal : undefined) : queryFn;
  return useQuery({ ...options, ...(!visible ? { enabled: false } : {}), queryKey: key as TKey, queryFn: wrapped,
    ...(coordinator ? { ...(ownsRecovery ? { refetchOnWindowFocus: false, refetchOnReconnect: false } : {}), enabled: !coordinator.isActive || paused || inboxBlocked || !visible || !inScope ? false : options.enabled,
      ...(centralized ? { refetchInterval: false } : {}) } : {}),
  }, queryClient);
}

export function useConsoleInboxIdentity() {
  const connection = useContext(ConsoleStateContext);
  const visible = useContext(QueryVisibility);
  const snapshot = useSyncExternalStore(connection?.subscribe ?? emptySubscribe, connection?.getSnapshot ?? getEmptySnapshot);
  useEffect(() => {
    if (visible) return connection?.observeInbox();
  }, [connection, visible]);
  return {
    status: snapshot.inboxIdentity,
    retry: connection?.recheckInboxIdentity,
    canDisplay: (key: QueryKey) => snapshot.inboxIdentity === "verified" && (!connection || connection.coordinator.hasCurrentInboxData(key)),
  };
}

/** 写缓存的调用方可捕获 guard；旧 scope 回调必须在写入之前退出。 */
export function useConsoleStateGuard() {
  const connection = useContext(ConsoleStateContext);
  const coordinator = connection?.coordinator;
  const epoch = coordinator?.accessEpoch;
  return () => { if (coordinator) coordinator.assertCurrent(epoch!); };
}

/** 直接写缓存沿用同一 key；未挂载 Shell 的测试仍保留历史 query key。 */
export function usePersonalEnvironmentKey(fallback: QueryKey = ["personal-development-environment"]) {
  const connection = useContext(ConsoleStateContext);
  return connection ? personalEnvironmentKey(connection.coordinator.scope.userId) : fallback;
}

/** mutation 在发起时固定访问代次；撤权后的异步回调不能复活已删除的缓存。 */
export function useConsoleStateMutation<TData = unknown, TError = DefaultError, TVariables = void, TResult = unknown>(options: UseMutationOptions<TData, TError, TVariables, TResult>): UseMutationResult<TData, TError, TVariables, TResult> {
  const connection = useContext(ConsoleStateContext);
  type Context = { result: TResult | undefined; valid: () => boolean };
  const wrappedOptions: UseMutationOptions<TData, TError, TVariables, Context> = { ...options,
    mutationFn: options.mutationFn ? async (variables, context) => {
      const coordinator = connection?.coordinator, epoch = coordinator?.accessEpoch;
      const result = await options.mutationFn!(variables, context);
      if (coordinator) coordinator.assertCurrent(epoch!);
      return result;
    } : undefined,
    onMutate: async (variables, context) => {
      const coordinator = connection?.coordinator, epoch = coordinator?.accessEpoch;
      return { result: await options.onMutate?.(variables, context), valid: () => {
        try { if (coordinator) coordinator.assertCurrent(epoch!); return true; } catch { return false; }
      } };
    },
    onSuccess: (data, variables, context, mutationContext) => { if (context?.valid()) return options.onSuccess?.(data, variables, context.result as TResult, mutationContext); },
    onError: (error, variables, context, mutationContext) => { if (context?.valid()) return options.onError?.(error, variables, context.result, mutationContext); },
    onSettled: (data, error, variables, context, mutationContext) => { if (context?.valid()) return options.onSettled?.(data, error, variables, context.result, mutationContext); },
  };
  const mutation = useMutation<TData, TError, TVariables, Context>(connection ? wrappedOptions : options as unknown as UseMutationOptions<TData, TError, TVariables, Context>);
  return mutation as unknown as UseMutationResult<TData, TError, TVariables, TResult>;
}

/** 本地 Command 失效与远端通知共用合并窗；未迁移查询沿用 QueryClient 原行为。 */
export function useConsoleStateQueryClient() {
  const client = useQueryClient();
  const connection = useContext(ConsoleStateContext);
  return useMemo(() => {
    if (!connection) return client;
    return new Proxy(client, { get(target, property) {
      if (property === "invalidateQueries") return (filters: Parameters<typeof client.invalidateQueries>[0] = {}, options?: Parameters<typeof client.invalidateQueries>[1]) => {
        connection.coordinator.invalidate(filters);
        return target.invalidateQueries({ ...filters, predicate: query => !isInboxQuery(query.queryKey) && !matchesScope(query.queryKey, connection.coordinator.scope) && (!filters.predicate || filters.predicate(query)) }, options);
      };
      const value = Reflect.get(target, property, target);
      if (["setQueryData", "setQueriesData"].includes(String(property)) && typeof value === "function") return (...args: unknown[]) => {
        connection.coordinator.assertCurrent(connection.coordinator.accessEpoch);
        return value.apply(target, args);
      };
      return typeof value === "function" ? value.bind(target) : value;
    } });
  }, [client, connection]);
}

/** 同步异常只展示状态，业务详情仍由原有 Query 错误入口处理。 */
export function ConsoleStateNotice() {
  const { t } = useI18n();
  const connection = useContext(ConsoleStateContext);
  const snapshot = useSyncExternalStore(connection?.subscribe ?? emptySubscribe, connection?.getSnapshot ?? getEmptySnapshot);
  const key = snapshot.status === "degraded" ? "consoleState.delayed" : snapshot.status === "incompatible" ? "consoleState.incompatible" : snapshot.status === "legacy" ? "consoleState.legacy" : snapshot.status === "unauthorized" ? "consoleState.unauthorized" : undefined;
  return key ? <p role="status" className="shrink-0 border-b border-border px-7 py-2 text-xs text-muted-foreground">{t(key)}</p> : null;
}

/** 领域旧读取循环据此交还刷新所有权；recovering 仍由共享协调器恢复，不能恢复短周期轮询。 */
export function useConsoleStateTopicMode(topic: StateTopic) {
  const connection = useContext(ConsoleStateContext);
  const snapshot = useSyncExternalStore(connection?.subscribe ?? emptySubscribe, connection?.getSnapshot ?? getEmptySnapshot);
  const visible = useContext(QueryVisibility);
  const managed = Boolean(connection?.covered(topic) && !["legacy", "incompatible"].includes(snapshot.status));
  const mode = managed ? snapshot.modes[topic] === "notification" ? "notification" : "recovering" : "legacy";
  return { mode, status: snapshot.status, recheckAccess: connection?.recheckAccess, enabled: visible && (!connection || connection.coordinator.isActive) && !["suspended", "offline", "unauthorized"].includes(snapshot.status) } as const;
}

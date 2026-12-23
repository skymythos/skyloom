import { useEffect } from "react";
import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useClientDraftScope, type ClientDraftScope } from "../lib/client-draft-scope";
import { readNativeConfiguration } from "../lib/http-api";
import type { ChatConfiguration, NativeConfiguration } from "../lib/composer-types";
import { currentExecutionEnvironment, type ExecutionEnvironment } from "../lib/execution-environment";
import type { ModelRef } from "../lib/types";

const chatConfigurationCache = {
  staleTime: Infinity,
  gcTime: Infinity,
  retry: false,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
} as const;

const owners = new WeakMap<ClientDraftScope, WeakSet<QueryClient>>();
type ConfigurationInput = {
  workspaceId: string; runtimeId?: string; model?: ModelRef; environment?: ExecutionEnvironment;
  purpose?: "personal_skybot";
  enabled: boolean; reader?: () => Promise<NativeConfiguration>; readerScope?: string;
};

function selectConfiguration(snapshot: ChatConfiguration, input: ConfigurationInput) {
  if (input.reader) return { ...snapshot, configurationError: undefined };
  const runtime = snapshot.runtimeConfigurations?.find(item => item.runtimeId === input.runtimeId);
  const selected = runtime?.configurations.find(item => item.modelRef?.gatewayId === input.model?.gatewayId && item.modelRef?.model === input.model?.model);
  return { ...snapshot, ...selected?.configuration,
    availableModels: input.runtimeId ? runtime?.availableModels : snapshot.availableModels,
    configurationError: selected?.errorCode ?? (input.model && !selected?.configuration ? "chat.configuration_unavailable" : undefined),
  };
}

/** 用户、工作区和环境共享整份快照；CLI 与模型切换仅在快照内选择。 */
export function useChatConfiguration(input: ConfigurationInput) {
  const owner = useClientDraftScope(input.workspaceId);
  const client = useQueryClient();
  const workspaceId = input.workspaceId;
  const epoch = owner.getSnapshot();
  useEffect(() => {
    if (!owner.isActive) return;
    const clients = owners.get(owner) ?? new WeakSet<QueryClient>();
    owners.set(owner, clients);
    if (clients.has(client)) return;
    clients.add(client);
    // 页面卸载后仍需在退出或撤权时清除留存的配置。
    owner.onClear(() => {
      clients.delete(client);
      client.removeQueries({ predicate: query => query.queryKey[0] === "chat-configuration" && query.queryKey[2] === owner.userId });
    });
  }, [client, owner, epoch]);
  const environment = input.environment ?? currentExecutionEnvironment();
  const readerKey = input.reader ? ["reader", input.readerScope ?? "", input.runtimeId ?? "", input.model?.gatewayId ?? "", input.model?.model ?? ""] : ["snapshot"];
  const queryKey = ["chat-configuration", workspaceId, owner.userId, environment, ...readerKey, ...(input.purpose ? [input.purpose] : [])] as const;
  return useQuery({
    queryKey,
    queryFn: async (): Promise<ChatConfiguration> => {
      const valid = owner.capture();
      const cached = client.getQueryState(queryKey);
      const value = await (input.reader ? input.reader() : readNativeConfiguration({
        workspaceId, snapshot: true, refresh: Boolean(cached?.dataUpdatedAt || cached?.errorUpdatedAt),
        ...(input.purpose ? { purpose: input.purpose } : {}),
      }, environment));
      owner.assertCurrent(valid);
      return value;
    },
    select: snapshot => selectConfiguration(snapshot, input),
    enabled: input.enabled && Boolean(workspaceId) && owner.isActive,
    ...chatConfigurationCache,
  });
}

import { useEffect, useMemo, useState } from "react";
import type { QueryClient } from "@tanstack/react-query";
import {
  normalizeChatExecutionPreferences,
  type ChatExecutionPreferenceCatalog,
  type ChatExecutionPreferences,
  type ChatExecutionPreferencesUpdateRequest,
} from "../api/chat-execution-preferences";
import { useClientDraftScope, type ClientDraftScope } from "../lib/client-draft-scope";
import type { ChatConfiguration } from "../lib/composer-types";
import { chatModelStoragePrefix, registerChatModelStorage } from "./use-chat-model-selection";

const PREFERENCE_SUFFIX = "execution-preferences";

/** 项目主会话模型偏好的独立槽位键（与底层 Pi 运行器共享配置目录但互不覆盖）。 */
export const PROJECT_MAIN_PREFERENCE_KEY = "project_main";

function storageKey(owner: ClientDraftScope) {
  return chatModelStoragePrefix(owner) + PREFERENCE_SUFFIX;
}

function readStoredPreferences(key: string): ChatExecutionPreferences | undefined {
  try {
    return normalizeChatExecutionPreferences(JSON.parse(localStorage.getItem(key) ?? "null"));
  } catch {
    return undefined;
  }
}

function writeStoredPreferences(key: string, value: ChatExecutionPreferences) {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    /* 禁用浏览器存储时保留 QueryClient 与内存态。 */
  }
}

function removeStoredPreferences(key: string) {
  try {
    localStorage.removeItem(key);
  } catch {
    /* 禁用浏览器存储时保留 QueryClient 与内存态。 */
  }
}

/** 按与控制面一致的合并语义计算更新后的执行偏好快照（支持设置或清空默认运行器与槽位模型）。 */
export function mergeExecutionPreferences(
  base: ChatExecutionPreferences | undefined,
  patch: Omit<ChatExecutionPreferencesUpdateRequest, "workspaceId">,
): ChatExecutionPreferences {
  const runtimeModels = { ...(base?.runtimeModels ?? {}) };
  let defaultModelRef = base?.defaultModelRef;
  if (patch.clearRuntimeModel && patch.runtimeId) {
    delete runtimeModels[patch.runtimeId];
    if (patch.runtimeId !== PROJECT_MAIN_PREFERENCE_KEY) {
      defaultModelRef = undefined;
    }
  } else if (patch.modelRef && patch.runtimeId) {
    const cleanModel = { gatewayId: patch.modelRef.gatewayId.trim(), model: patch.modelRef.model.trim() };
    runtimeModels[patch.runtimeId] = cleanModel;
    if (patch.runtimeId !== PROJECT_MAIN_PREFERENCE_KEY || !defaultModelRef) {
      defaultModelRef = cleanModel;
    }
  }
  const defaultRuntimeId = patch.clearDefaultRuntime
    ? undefined
    : patch.defaultRuntimeId?.trim() || base?.defaultRuntimeId;
  return {
    revision: (base?.revision ?? 0) + 1,
    ...(defaultRuntimeId ? { defaultRuntimeId } : {}),
    ...(defaultModelRef ? { defaultModelRef } : {}),
    ...(Object.keys(runtimeModels).length ? { runtimeModels } : {}),
  };
}

/** 将个人执行偏好快照写入本地镜像并同步到所有相关工作区查询缓存。 */
export function persistExecutionPreferencesSnapshot(
  owner: ClientDraftScope,
  queryClient: QueryClient,
  workspaceId: string,
  next: ChatExecutionPreferences | undefined,
) {
  if (!owner.isActive || owner.workspaceId !== workspaceId || !workspaceId) return;
  const key = storageKey(owner);
  if (next) writeStoredPreferences(key, next);
  else removeStoredPreferences(key);
  queryClient.setQueriesData<ChatConfiguration>(
    {
      predicate: query =>
        query.queryKey[0] === "chat-configuration"
        && query.queryKey[1] === workspaceId
        && query.queryKey[2] === owner.userId,
    },
    current => (current ? { ...current, executionPreferences: next } : current),
  );
  queryClient.setQueriesData<ChatExecutionPreferenceCatalog>(
    {
      predicate: query =>
        query.queryKey[0] === "account-execution-preferences"
        && query.queryKey[1] === workspaceId
        && query.queryKey[2] === owner.userId,
    },
    current => (current ? { ...current, executionPreferences: next } : current),
  );
}

function pickPreferredSnapshot(
  server: ChatExecutionPreferences | undefined,
  local: ChatExecutionPreferences | undefined,
): ChatExecutionPreferences | undefined {
  if (server && local) {
    return server.revision >= local.revision ? server : local;
  }
  return server ?? local;
}

/** 只读消费用户在当前工作区的执行偏好并同步本地镜像；修改仅由个人偏好设置页发起。 */
export function useChatExecutionPreferences(
  workspaceId: string,
  serverPreferences?: ChatExecutionPreferences,
) {
  const owner = useClientDraftScope(workspaceId);
  const key = storageKey(owner);
  const epoch = owner.getSnapshot();
  const active = owner.isActive && owner.workspaceId === workspaceId;
  const [, setClearedRevision] = useState(0);

  useEffect(() => {
    const unsubscribe = owner.onClear(() => setClearedRevision(value => value + 1));
    registerChatModelStorage(owner);
    return unsubscribe;
  }, [owner, epoch]);

  const normalizedServer = useMemo(() => normalizeChatExecutionPreferences(serverPreferences), [serverPreferences]);
  const stored = useMemo(() => (active ? readStoredPreferences(key) : undefined), [active, key]);
  const preferences = useMemo(
    () => (active ? pickPreferredSnapshot(normalizedServer, stored) : undefined),
    [active, normalizedServer, stored],
  );

  useEffect(() => {
    if (!active || !normalizedServer || normalizedServer.revision === 0) return;
    if (!stored || normalizedServer.revision > stored.revision) {
      writeStoredPreferences(key, normalizedServer);
    }
  }, [active, key, normalizedServer, stored]);

  return { preferences };
}

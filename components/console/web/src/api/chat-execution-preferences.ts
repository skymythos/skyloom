import { chatConfiguration, chatExecutionPreferencesUpdate } from "./generated/chat/chat";
import type { ChatAvailableModels } from "./generated/models";
import type { ChatExecutionPreferences } from "./generated/models";
import type { ChatExecutionPreferencesUpdateRequest } from "./generated/models";
import type { ChatRuntimeOption } from "./generated/models";
import type { ModelRef } from "../lib/types";

export type { ChatExecutionPreferences, ChatExecutionPreferencesUpdateRequest };

export interface ChatExecutionPreferenceCatalog {
  runtimes: ChatRuntimeOption[];
  availableModels: ChatAvailableModels;
  executionPreferences?: ChatExecutionPreferences;
}

function validModelRef(value: unknown): value is ModelRef {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const candidate = value as Record<string, unknown>;
  return typeof candidate.gatewayId === "string" && Boolean(candidate.gatewayId.trim())
    && typeof candidate.model === "string" && Boolean(candidate.model.trim());
}

/** 归一化控制面或本地存储中的执行偏好快照，过滤不完整或损坏字段。 */
export function normalizeChatExecutionPreferences(raw: unknown): ChatExecutionPreferences | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const source = raw as Record<string, unknown>;
  const revision = typeof source.revision === "number" && Number.isInteger(source.revision) && source.revision >= 0 ? source.revision : 0;
  const defaultRuntimeId = typeof source.defaultRuntimeId === "string" && source.defaultRuntimeId.trim() ? source.defaultRuntimeId.trim() : undefined;
  const defaultModelRef = validModelRef(source.defaultModelRef)
    ? { gatewayId: source.defaultModelRef.gatewayId.trim(), model: source.defaultModelRef.model.trim() }
    : undefined;
  const runtimeModels: Record<string, ModelRef> = {};
  if (source.runtimeModels && typeof source.runtimeModels === "object" && !Array.isArray(source.runtimeModels)) {
    for (const [runtimeId, model] of Object.entries(source.runtimeModels as Record<string, unknown>)) {
      const cleanRuntime = runtimeId.trim();
      if (cleanRuntime && validModelRef(model)) {
        runtimeModels[cleanRuntime] = { gatewayId: model.gatewayId.trim(), model: model.model.trim() };
      }
    }
  }
  if (!defaultRuntimeId && !defaultModelRef && Object.keys(runtimeModels).length === 0 && revision === 0) return undefined;
  return {
    revision,
    ...(defaultRuntimeId ? { defaultRuntimeId } : {}),
    ...(defaultModelRef ? { defaultModelRef } : {}),
    ...(Object.keys(runtimeModels).length ? { runtimeModels } : {}),
  };
}

/** 持久化用户在当前工作区的 SkyBot 默认 CLI 与按 CLI 索引的模型偏好。 */
export async function updateChatExecutionPreferences(input: ChatExecutionPreferencesUpdateRequest): Promise<ChatExecutionPreferences> {
  const response = await chatExecutionPreferencesUpdate(input);
  return normalizeChatExecutionPreferences(response.data) ?? { revision: 0 };
}

/** 读取指定工作区与运行器的轻量配置目录及个人执行偏好（不触发云电脑唤醒）。 */
export async function readChatExecutionPreferenceCatalog(workspaceId: string, runtimeId: string): Promise<ChatExecutionPreferenceCatalog> {
  const response = await chatConfiguration({
    workspaceId,
    runtimeId,
    purpose: "personal_skybot",
  });
  return {
    runtimes: response.data.runtimes ?? [],
    availableModels: response.data.availableModels ?? { models: [] },
    executionPreferences: normalizeChatExecutionPreferences(response.data.executionPreferences),
  };
}

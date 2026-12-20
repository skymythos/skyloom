import { createRequestId } from "./request-id";
import { assistantRuntimeSettingsGet, assistantRuntimeSettingsSave } from "../api/generated/platform-config/platform-config";
import type { AssistantRuntimeSettings, AssistantRuntimeSettingsSaveRequest } from "../api/generated/models";

export type { AssistantRuntimeSettings, AssistantRuntimeSettingsSaveRequest };

export async function getAssistantRuntimeSettings(): Promise<AssistantRuntimeSettings> {
  return (await assistantRuntimeSettingsGet()).data;
}

export async function saveAssistantRuntimeSettings(input: AssistantRuntimeSettingsSaveRequest): Promise<AssistantRuntimeSettings> {
  return (await assistantRuntimeSettingsSave(input, {
    headers: { "Idempotency-Key": createRequestId() },
  })).data;
}

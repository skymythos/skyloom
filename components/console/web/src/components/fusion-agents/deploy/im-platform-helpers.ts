import type { AutopilotIMChannelBinding } from "../../../api/generated/models";
import type { EnterpriseProviderStatus } from "../../../lib/types";

export function compatOrigin() {
  return typeof window !== "undefined" && window.location?.origin ? window.location.origin : "https://harness.skymythos.ai";
}

export function persistedIMFieldValue(platformId: string, fieldKey: string, binding?: AutopilotIMChannelBinding): string {
  if (!binding) return "";
  if (platformId === "dingtalk") {
    if (fieldKey === "appKey") return binding.appId ?? "";
    if (fieldKey === "robotCode") return binding.externalBotId ?? "";
    return "";
  }
  if (platformId === "wecom") {
    return fieldKey === "botId" ? (binding.appId ?? "") : "";
  }
  return fieldKey === "appId" ? (binding.appId ?? "") : "";
}

export function isPrimaryIMIdField(platformId: string, fieldKey: string): boolean {
  if (platformId === "wecom") return fieldKey === "botId";
  if (platformId === "dingtalk") return fieldKey === "appKey";
  return fieldKey === "appId";
}

export function isEnterpriseIMEnabled(provider: EnterpriseProviderStatus): boolean {
  return Boolean(provider.enabled || (provider.active && (provider.id === "wecom" || provider.id === "dingtalk")));
}

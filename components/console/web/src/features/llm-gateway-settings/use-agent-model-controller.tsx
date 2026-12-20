import { useMemo, useState } from "react";
import { useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { ModelIcon } from "../../components/model-icon";
import { useI18n } from "../../components/use-i18n";
import { LocalizedError } from "../../lib/i18n-errors";
import { saveAssistantRuntimeSettings, type AssistantRuntimeSettings } from "../../lib/assistant-runtime-settings-api";
import { selectPlatformAgentModel } from "../../lib/http-api";
import type { LLMSettingsSection } from "../../lib/platform-model-settings";
import { useSettingsMutation } from "../../lib/settings-mutation";
import type { LLMGateway, PlatformAgentModelSelection } from "../../lib/types";
import { modelAgentSupportedProtocols, modelOptionsWithSelection } from "./gateway-model-helpers";

export const SMART_APPROVAL_FOLLOW_SESSION = "__follow_session_model__";

export function usePlatformAgentModelController({
  gateways,
  platformAgentModel,
  assistantRuntimeSettings,
  mode,
  section,
  suppressSuccessToast,
}: {
  gateways: LLMGateway[] | undefined;
  platformAgentModel: UseQueryResult<PlatformAgentModelSelection | null>;
  assistantRuntimeSettings: UseQueryResult<AssistantRuntimeSettings>;
  mode: "settings" | "onboarding";
  section: LLMSettingsSection;
  suppressSuccessToast: boolean;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const [turnTimeoutDraft, setTurnTimeoutDraft] = useState<string | null>(null);
  const [platformAgentModelDraft, setPlatformAgentModelDraft] = useState("");
  const [smartApprovalModelDraft, setSmartApprovalModelDraft] = useState<string | null>(null);

  const compatibleAgentModels = useMemo(() => (gateways ?? []).filter(gateway => gateway.enabled !== false).flatMap((gateway) => gateway.models
    .filter((model) => modelAgentSupportedProtocols(model).length > 0)
    .map((model) => ({ value: `${gateway.id}:${model.logicalName}`, label: `${model.logicalName} · ${gateway.name}`, icon: <ModelIcon modelId={model.modelId} iconBrand={model.iconBrand} /> }))), [gateways]);
  const selectedAgentModelKey = platformAgentModelDraft || (platformAgentModel.data ? `${platformAgentModel.data.gatewayId}:${platformAgentModel.data.model}` : "");
  const selectedAgentModelAvailable = compatibleAgentModels.some(value => value.value === selectedAgentModelKey);
  const agentModelOptions = modelOptionsWithSelection(t, compatibleAgentModels, selectedAgentModelKey, gateways ?? []);
  const savedAgentModelKey = platformAgentModel.data ? `${platformAgentModel.data.gatewayId}:${platformAgentModel.data.model}` : "";
  const agentModelDraftDirty = platformAgentModelDraft !== "" && platformAgentModelDraft !== savedAgentModelKey;

  const savedSmartApprovalModelKey = assistantRuntimeSettings.data?.smartApprovalModel
    ? `${assistantRuntimeSettings.data.smartApprovalModel.gatewayId}:${assistantRuntimeSettings.data.smartApprovalModel.model}`
    : SMART_APPROVAL_FOLLOW_SESSION;
  const selectedSmartApprovalModelKey = smartApprovalModelDraft ?? savedSmartApprovalModelKey;
  const smartApprovalModelOptions = useMemo(() => {
    const base = [{ value: SMART_APPROVAL_FOLLOW_SESSION, label: t("settings.modelSettings.smartApprovalModelFollowSession") }];
    const withSelected = selectedSmartApprovalModelKey !== SMART_APPROVAL_FOLLOW_SESSION
      ? modelOptionsWithSelection(t, compatibleAgentModels, selectedSmartApprovalModelKey, gateways ?? [])
      : compatibleAgentModels;
    return [...base, ...withSelected];
  }, [compatibleAgentModels, gateways, selectedSmartApprovalModelKey, t]);
  const selectedSmartApprovalAvailable = selectedSmartApprovalModelKey === SMART_APPROVAL_FOLLOW_SESSION
    || compatibleAgentModels.some(value => value.value === selectedSmartApprovalModelKey);
  const smartApprovalModelDirty = mode === "settings" && section === "chat-agent"
    && assistantRuntimeSettings.data !== undefined
    && smartApprovalModelDraft !== null
    && smartApprovalModelDraft !== savedSmartApprovalModelKey;

  const turnTimeoutMin = assistantRuntimeSettings.data?.minMinutes ?? 1;
  const turnTimeoutMax = assistantRuntimeSettings.data?.maxMinutes ?? 60;
  const turnTimeoutDefault = assistantRuntimeSettings.data?.defaultMinutes ?? 15;
  const savedTurnTimeout = assistantRuntimeSettings.data?.turnTimeoutMinutes;
  const turnTimeoutValue = turnTimeoutDraft ?? (savedTurnTimeout !== undefined ? String(savedTurnTimeout) : "");
  const trimmedTurnTimeout = turnTimeoutValue.trim();
  const parsedTurnTimeout = /^\d+$/.test(trimmedTurnTimeout) ? Number(trimmedTurnTimeout) : Number.NaN;
  const turnTimeoutValid = savedTurnTimeout !== undefined && Number.isInteger(parsedTurnTimeout) && parsedTurnTimeout >= turnTimeoutMin && parsedTurnTimeout <= turnTimeoutMax;
  const turnTimeoutDirty = mode === "settings" && section === "chat-agent" && savedTurnTimeout !== undefined && turnTimeoutDraft !== null && trimmedTurnTimeout !== String(savedTurnTimeout);
  const runtimeSettingsDirty = turnTimeoutDirty || smartApprovalModelDirty;
  const chatAgentDirty = agentModelDraftDirty || runtimeSettingsDirty;
  const chatAgentCanSave = chatAgentDirty
    && (!agentModelDraftDirty || selectedAgentModelAvailable)
    && (!runtimeSettingsDirty || (turnTimeoutValid && (!smartApprovalModelDirty || selectedSmartApprovalAvailable)));

  const savePlatformAgentModel = useSettingsMutation({
    meta: { feedback: { error: "inline", ...(suppressSuccessToast ? { success: false } : {}) } },
    mutationFn: async () => {
      if (agentModelDraftDirty) {
        if (!selectedAgentModelAvailable) throw new LocalizedError("settings.maas.selectedModelUnavailable");
        const [gatewayId, model] = selectedAgentModelKey.split(":", 2);
        const value: PlatformAgentModelSelection = await selectPlatformAgentModel({ gatewayId, model, expectedRevision: platformAgentModel.data?.revision ?? 0 });
        queryClient.setQueryData(["admin", "llm-agent-model"], value);
        void queryClient.invalidateQueries({ queryKey: ["admin", "developer-agent-cli-profiles"] });
        setPlatformAgentModelDraft("");
      }
      if (runtimeSettingsDirty) {
        if (!turnTimeoutValid) throw new LocalizedError("settings.modelSettings.turnTimeoutInvalid", { minMinutes: turnTimeoutMin, maxMinutes: turnTimeoutMax });
        if (smartApprovalModelDirty && !selectedSmartApprovalAvailable) {
          throw new LocalizedError("settings.maas.selectedModelUnavailable");
        }
        let smartApprovalModel: { gatewayId: string; model: string } | undefined;
        if (selectedSmartApprovalModelKey !== SMART_APPROVAL_FOLLOW_SESSION) {
          const [gatewayId, model] = selectedSmartApprovalModelKey.split(":", 2);
          smartApprovalModel = { gatewayId, model };
        }
        const saved = await saveAssistantRuntimeSettings({
          turnTimeoutMinutes: parsedTurnTimeout,
          ...(smartApprovalModel ? { smartApprovalModel } : {}),
          expectedRevision: assistantRuntimeSettings.data?.revision ?? 0,
        });
        queryClient.setQueryData(["admin", "assistant-runtime-settings"], saved);
        setTurnTimeoutDraft(null);
        setSmartApprovalModelDraft(null);
      }
    },
  });

  return {
    compatibleAgentModels,
    selectedAgentModelKey,
    selectedAgentModelAvailable,
    agentModelOptions,
    agentModelDraftDirty,
    selectedSmartApprovalModelKey,
    smartApprovalModelOptions,
    turnTimeoutMin,
    turnTimeoutMax,
    turnTimeoutDefault,
    turnTimeoutValue,
    turnTimeoutValid,
    turnTimeoutDirty,
    chatAgentDirty,
    chatAgentCanSave,
    savePlatformAgentModel,
    setPlatformAgentModelDraft,
    setSmartApprovalModelDraft,
    setTurnTimeoutDraft,
  };
}

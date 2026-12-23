import type { Dispatch, MutableRefObject, SetStateAction } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { discoverLLMGatewayModels, saveLLMGateway, setPlatformLLMCredential } from "../../lib/http-api";
import { LocalizedError } from "../../lib/i18n-errors";
import { writeBrowserStorage } from "../../lib/browser-storage";
import { invalidateLLMModelConsumers } from "../../lib/llm-gateway-cache";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { useI18n } from "../../components/use-i18n";
import type { LLMGateway, LLMGatewayDiscoveredModel } from "../../lib/types";
import { gatewaySourceNames } from "../../pages/llm-gateway-source-picker";
import {
  blankGateway,
  compatibilityModels,
  connectionDefaults,
  connectionKindForGateway,
  GatewayCredentialSaveError,
  gatewayForConnection,
  isHTTPURL,
  protocolsForModels,
  sameGatewayDraft,
  toDraft,
  uniqueDiscoveredModels,
  type GatewayConnectionKind,
  type GatewayDraft,
  type GatewayModelDraft,
  type ModelDiscoveryRequest,
  type ModelDiscoveryState,
  type OnboardingConnectionKind,
} from "./gateway-model-helpers";

export function useGatewaySaveAndDiscoveryActions({
  mode,
  owner,
  preferenceKey,
  displayedKind,
  initialGateway,
  gatewaysData,
  credentialRevision,
  draft,
  loadedGateway,
  loadedVersion,
  connectionKind,
  customBaseUrl,
  apiKey,
  credentialSaveFailed,
  needsConnectionKey,
  keySettings,
  maasGatewayId,
  maasDeploymentAvailable,
  maasSelected,
  suppressSuccessToast,
  bindCLISaveScope,
  gatewayDirtyRef,
  discoveryGeneration,
  connectionDrafts,
  removedModels,
  setDraft,
  setConnectionKind,
  setConnectionChoice,
  setCustomBaseUrl,
  setLoadedGateway,
  setLoadedVersion,
  setAPIKey,
  setCredentialSaveFailed,
  setSavedCredentialTarget,
  setDiscoveredModels,
  setDiscoveryState,
  setSearch,
  setSelectedCandidates,
  setEditingModel,
  setCatalogView,
  setBlockedModel,
}: {
  mode: "settings" | "onboarding";
  owner: string;
  preferenceKey: string;
  displayedKind: OnboardingConnectionKind;
  initialGateway?: LLMGateway;
  gatewaysData?: LLMGateway[];
  credentialRevision?: number;
  draft: GatewayDraft;
  loadedGateway: GatewayDraft | null;
  loadedVersion: string | null;
  connectionKind: GatewayConnectionKind;
  customBaseUrl: string;
  apiKey: string;
  credentialSaveFailed: boolean;
  needsConnectionKey: boolean;
  keySettings: { dirty: boolean; enabled: boolean; verify: () => Promise<unknown>; save: (gatewayId: string) => Promise<unknown> };
  maasGatewayId?: string;
  maasDeploymentAvailable?: boolean;
  maasSelected?: boolean;
  suppressSuccessToast: boolean;
  bindCLISaveScope: () => () => void;
  gatewayDirtyRef: MutableRefObject<boolean>;
  discoveryGeneration: MutableRefObject<number>;
  connectionDrafts: MutableRefObject<Map<string, { draft: GatewayDraft; loaded: GatewayDraft | null; version: string | null; credentialFailed: boolean }>>;
  removedModels: MutableRefObject<Map<string, GatewayModelDraft>>;
  setDraft: Dispatch<SetStateAction<GatewayDraft>>;
  setConnectionKind: Dispatch<SetStateAction<GatewayConnectionKind>>;
  setConnectionChoice: Dispatch<SetStateAction<{ owner: string; kind: OnboardingConnectionKind } | null>>;
  setCustomBaseUrl: Dispatch<SetStateAction<string>>;
  setLoadedGateway: Dispatch<SetStateAction<GatewayDraft | null>>;
  setLoadedVersion: Dispatch<SetStateAction<string | null>>;
  setAPIKey: Dispatch<SetStateAction<string>>;
  setCredentialSaveFailed: Dispatch<SetStateAction<boolean>>;
  setSavedCredentialTarget: Dispatch<SetStateAction<{ id: string; baseUrl: string; owner: string } | null>>;
  setDiscoveredModels: Dispatch<SetStateAction<LLMGatewayDiscoveredModel[]>>;
  setDiscoveryState: Dispatch<SetStateAction<ModelDiscoveryState>>;
  setSearch: Dispatch<SetStateAction<string>>;
  setSelectedCandidates: Dispatch<SetStateAction<string[]>>;
  setEditingModel: Dispatch<SetStateAction<string | null>>;
  setCatalogView: Dispatch<SetStateAction<"selected" | "candidates" | "usages">>;
  setBlockedModel: Dispatch<SetStateAction<string | null>>;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();

  const newConnectionDraft = (kind: GatewayConnectionKind): GatewayDraft => {
    let id = maasDeploymentAvailable || maasSelected || gatewaysData?.length ? `platform-${kind}` : "platform";
    for (let suffix = 2; gatewaysData?.some(value => value.id === id); suffix++) id = `platform-${kind}-${suffix}`;
    return { ...blankGateway(), id, name: gatewaySourceNames[kind], baseUrl: connectionDefaults[kind], catalogType: kind };
  };

  const acceptSavedGateway = (gateway: LLMGateway) => {
    gatewayDirtyRef.current = false;
    queryClient.setQueryData<LLMGateway[]>(["admin", "llm-gateways"], values => [...(values ?? []).filter(value => value.id !== gateway.id), gateway]);
    const nextDraft = toDraft(t, gateway);
    setDraft(nextDraft);
    setConnectionKind(connectionKindForGateway(nextDraft));
    setLoadedGateway(nextDraft);
    setLoadedVersion(`${gateway.id}@${gateway.revision}`);
    if (mode === "onboarding") {
      writeBrowserStorage("localStorage", preferenceKey, gateway.id);
      connectionDrafts.current.delete(`${owner}:${displayedKind}`);
    }
    invalidateLLMModelConsumers(queryClient);
  };

  const discover = useMutation({
    mutationFn: ({ input, isCurrent }: ModelDiscoveryRequest) => (isCurrent() ? discoverLLMGatewayModels(input) : Promise.resolve([])),
    onSuccess: (models, { isCurrent }) => {
      if (!isCurrent()) return;
      const discovered = uniqueDiscoveredModels(models);
      setDiscoveredModels(discovered);
      setSearch("");
      setSelectedCandidates([]);
      setDiscoveryState({ status: "success" });
    },
    onError: (error, { isCurrent }) => {
      if (isCurrent()) setDiscoveryState({ status: "error", error });
    },
  });

  const backToSelectedModels = () => {
    discoveryGeneration.current += 1;
    setCatalogView("selected");
    setDiscoveryState({ status: "idle" });
    setSelectedCandidates([]);
  };

  const invalidateDiscovery = () => {
    backToSelectedModels();
    setDiscoveredModels([]);
    removedModels.current.clear();
  };

  const save = useSettingsMutation({
    meta: { feedback: { error: "inline", ...(suppressSuccessToast ? { success: false } : {}) } },
    mutationFn: async () => {
      if (needsConnectionKey) throw new LocalizedError("settings.modelSettings.discoveryNeedsKey");
      if (keySettings.dirty && keySettings.enabled) await keySettings.verify();
      const models = compatibilityModels(t, draft.models);
      const unchanged = loadedGateway && draft.revision > 0 && sameGatewayDraft(draft, loadedGateway);
      const gateway = unchanged
        ? { ...draft, protocols: protocolsForModels(models), models }
        : await saveLLMGateway({ gateway: { id: draft.id, name: draft.name, baseUrl: draft.baseUrl.trim(), catalogType: draft.catalogType ?? connectionKind, ...(draft.enabled !== undefined ? { enabled: draft.enabled } : {}), protocols: protocolsForModels(models), models }, expectedRevision: draft.revision });
      if (apiKey.trim()) {
        try {
          const savedCredential = await setPlatformLLMCredential({ gatewayId: gateway.id, apiKey: apiKey.trim(), expectedRevision: credentialRevision ?? 0 });
          queryClient.setQueryData(["admin", "llm-credentials", gateway.id], [savedCredential]);
          setAPIKey("");
          setSavedCredentialTarget({ id: gateway.id, baseUrl: gateway.baseUrl, owner });
          setCredentialSaveFailed(false);
        } catch (error) {
          setCredentialSaveFailed(true);
          acceptSavedGateway(gateway);
          throw new GatewayCredentialSaveError(error);
        }
      }
      try {
        await keySettings.save(gateway.id);
      } catch (error) {
        acceptSavedGateway(gateway);
        throw error;
      }
      return gateway;
    },
    onSuccess: (gateway) => {
      acceptSavedGateway(gateway);
      setAPIKey("");
      setCredentialSaveFailed(false);
      void queryClient.invalidateQueries({ queryKey: ["admin", "llm-credentials", gateway.id] });
    },
  });

  const changeConnectionKind = (kind: GatewayConnectionKind) => {
    if (kind === connectionKind || save.isPending) return;
    invalidateDiscovery();
    if (connectionKind === "custom") setCustomBaseUrl(draft.baseUrl);
    setConnectionKind(kind);
    setDraft((current) => ({ ...current, baseUrl: kind === "custom" ? customBaseUrl : connectionDefaults[kind], catalogType: kind }));
    setAPIKey("");
    save.reset();
  };

  const changeOnboardingConnection = (kind: OnboardingConnectionKind) => {
    if (kind === displayedKind || save.isPending) return;
    connectionDrafts.current.set(`${owner}:${displayedKind}`, { draft, loaded: loadedGateway, version: loadedVersion, credentialFailed: credentialSaveFailed });
    invalidateDiscovery();
    setConnectionChoice({ owner, kind });
    const cached = connectionDrafts.current.get(`${owner}:${kind}`);
    const target = gatewayForConnection(gatewaysData, kind, maasGatewayId, initialGateway);
    const next = cached?.draft ?? (target ? toDraft(t, target) : kind === "builtin" ? blankGateway() : newConnectionDraft(kind));
    const loaded = cached?.loaded ?? (target ? toDraft(t, target) : next);
    gatewayDirtyRef.current = !sameGatewayDraft(next, loaded);
    setDraft(next);
    setLoadedGateway(loaded);
    setLoadedVersion(cached?.version ?? (target ? `${target.id}@${target.revision}` : `empty:${kind}`));
    setConnectionKind(kind === "builtin" ? connectionKindForGateway(next) : kind);
    setCustomBaseUrl(kind === "custom" ? next.baseUrl : "https://");
    setCredentialSaveFailed(cached?.credentialFailed ?? false);
    setDiscoveredModels(next.models.map(model => ({ modelId: model.modelId })));
    setAPIKey("");
    setEditingModel(null);
    setBlockedModel(null);
    save.reset();
    if (target) writeBrowserStorage("localStorage", preferenceKey, target.id);
  };

  const startModelAddition = () => {
    const generation = ++discoveryGeneration.current;
    const scopeGuard = bindCLISaveScope();
    setCatalogView("candidates");
    setDiscoveredModels([]);
    setSelectedCandidates([]);
    setSearch("");
    if (!isHTTPURL(draft.baseUrl.trim())) {
      setDiscoveryState({ status: "needs-url" });
      return;
    }
    if (needsConnectionKey) {
      setDiscoveryState({ status: "needs-key" });
      return;
    }
    setDiscoveryState({ status: "loading" });
    const isCurrent = () => {
      if (generation !== discoveryGeneration.current || queryClient.getQueryData<{ userId: string }>(["auth", "me"])?.userId !== owner) return false;
      try { scopeGuard(); return true; } catch { return false; }
    };
    discover.mutate({ input: { gatewayId: draft.revision > 0 ? draft.id : undefined, baseUrl: draft.baseUrl.trim(), apiKey: apiKey.trim() || undefined, catalogType: draft.catalogType ?? connectionKind }, isCurrent });
  };

  return { newConnectionDraft, backToSelectedModels, invalidateDiscovery, save, changeConnectionKind, changeOnboardingConnection, startModelAddition };
}

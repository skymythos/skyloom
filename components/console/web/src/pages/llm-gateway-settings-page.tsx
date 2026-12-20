import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { getDeveloperAgentCLIProfiles, getLLMGateways, getPlatformAgentModel, getPlatformLLMCredentials } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { getAssistantRuntimeSettings } from "../lib/assistant-runtime-settings-api";
import type { DeveloperAgentCLIProfile, LLMGatewayDiscoveredModel, ModelProtocol } from "../lib/types";
import { PageFrame, PageHeader } from "../components/product/page";
import { ModelIcon } from "../components/model-icon";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { useOnboardingScope } from "./use-onboarding-scope";
import { MemoryDistillationSettings } from "./memory-distillation-settings";
import { validGatewayModelID as validModelID } from "./gateway-manual-model-input";
import { useLLMGatewayKeySettings } from "./llm-gateway-key-settings";
import { gatewaySourceNames } from "./llm-gateway-source-picker";
import { useMaaSPlatformStatus } from "./maas-integration-section";
import type { OnboardingSaveAction } from "./onboarding-save-action";
import { compatibleModelRuntimes, modelSupportedProtocols } from "../lib/model-runtimes";
import { retainsMaaSSettingsDraft, retainsPlatformModelDraft, type LLMSettingsSection } from "../lib/platform-model-settings";
import { readBrowserStorage, writeBrowserStorage } from "../lib/browser-storage";
import { useI18n } from "../components/use-i18n";
import {
  adoptDiscoveredField,
  blankGateway,
  connectionDefaults,
  connectionKindForGateway,
  gatewayForConnection,
  isGatewayDraftValid,
  modelRequiresCapacity,
  modelUsageLabels,
  newModelDraft,
  sameGatewayDraft,
  sameGatewayURL,
  toDraft,
  type GatewayConnectionKind,
  type GatewayDraft,
  type GatewayModelDraft,
  type ModelDiscoveryState,
  type OnboardingConnectionKind,
} from "../features/llm-gateway-settings/gateway-model-helpers";
import { AccessDenied, SettingsLoading } from "../features/llm-gateway-settings/gateway-model-row";
import { DeveloperCLIProfilesView, PlatformAgentModelView } from "../features/llm-gateway-settings/gateway-agent-cli-sections";
import { GatewayEditorPanel } from "../features/llm-gateway-settings/gateway-editor-panel";
import { useDeveloperCLIProfilesController } from "../features/llm-gateway-settings/use-cli-profiles-controller";
import { usePlatformAgentModelController } from "../features/llm-gateway-settings/use-agent-model-controller";
import { useGatewaySaveAndDiscoveryActions } from "../features/llm-gateway-settings/use-gateway-save-actions";

export type LLMGatewaySettingsMode = "settings" | "onboarding";

export function LLMGatewaySettingsPage({ embedded = false, gatewayTabs = false, gatewayId, gatewayView: requestedGatewayView, allowEmptyModels = false, onGatewayDraftChange, mode = "settings", section = "gateway", onOnboardingActionChange }: { embedded?: boolean; gatewayTabs?: boolean; gatewayId?: string; gatewayView?: "connections" | "models"; allowEmptyModels?: boolean; onGatewayDraftChange?: (gatewayId: string, dirty: boolean, modelCount: number) => void; mode?: LLMGatewaySettingsMode; section?: LLMSettingsSection; onOnboardingActionChange?: (action: OnboardingSaveAction | null) => void } = {}) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const bindCLISaveScope = useOnboardingScope(JSON.stringify([identity.data?.userId ?? "", mode, section, gatewayId ?? ""]));
  const canManageModels = identity.data?.platformRole === "admin" || identity.data?.platformRole === "operations" || (!identity.data?.platformRole && (identity.data?.isAdmin || identity.data?.isSystemAdmin));
  const canManageMemory = identity.data?.platformRole === "admin" || (!identity.data?.platformRole && identity.data?.isAdmin === true);
  const memoryOnly = mode === "settings" && section === "memory";
  const maas = useMaaSPlatformStatus(identity.data?.userId ?? "", Boolean(canManageMemory && !memoryOnly && section === "gateway"));
  const retainsAccessibleModelDraft = useCallback((current: { pathname: string; search: string }, next: { pathname: string; search: string }) => {
    if (gatewayId && new URLSearchParams(current.search).get("gatewayId") !== new URLSearchParams(next.search).get("gatewayId")) return false;
    return gatewayTabs || gatewayId ? retainsMaaSSettingsDraft(current, next) : retainsPlatformModelDraft(current, next, canManageMemory);
  }, [canManageMemory, gatewayTabs, gatewayId]);
  const [gatewayTab, setGatewayTab] = useState("connections");
  const gateways = useQuery({ queryKey: ["admin", "llm-gateways"], queryFn: getLLMGateways, enabled: !!canManageModels && !memoryOnly, retry: false });
  const platformAgentModel = useQuery({ queryKey: ["admin", "llm-agent-model"], queryFn: getPlatformAgentModel, enabled: !!canManageModels && !memoryOnly, retry: false });
  const assistantRuntimeSettings = useQuery({ queryKey: ["admin", "assistant-runtime-settings"], queryFn: getAssistantRuntimeSettings, enabled: Boolean(canManageModels && mode === "settings" && section === "chat-agent"), retry: false });
  const developerAgentCLIProfiles = useQuery({ queryKey: ["admin", "developer-agent-cli-profiles"], queryFn: getDeveloperAgentCLIProfiles, enabled: !!canManageModels && !memoryOnly, retry: false });
  const [draft, setDraft] = useState<GatewayDraft>(blankGateway);
  const [connectionKind, setConnectionKind] = useState<GatewayConnectionKind>("apigo");
  const [connectionChoice, setConnectionChoice] = useState<{ owner: string; kind: OnboardingConnectionKind } | null>(null);
  const connectionDrafts = useRef(new Map<string, { draft: GatewayDraft; loaded: GatewayDraft | null; version: string | null; credentialFailed: boolean }>());
  const [customBaseUrl, setCustomBaseUrl] = useState("https://");
  const [loadedGateway, setLoadedGateway] = useState<GatewayDraft | null>(null);
  const [loadedVersion, setLoadedVersion] = useState<string | null>(null);
  const [apiKey, setAPIKey] = useState("");
  const [credentialSaveFailed, setCredentialSaveFailed] = useState(false);
  const [savedCredentialTarget, setSavedCredentialTarget] = useState<{ id: string; baseUrl: string; owner: string } | null>(null);
  const [discoveredModels, setDiscoveredModels] = useState<LLMGatewayDiscoveredModel[]>([]);
  const [discoveryState, setDiscoveryState] = useState<ModelDiscoveryState>({ status: "idle" });
  const [search, setSearch] = useState("");
  const [candidateLimit, setCandidateLimit] = useState(16);
  const [selectedCandidates, setSelectedCandidates] = useState<string[]>([]);
  const [editingModel, setEditingModel] = useState<string | null>(null);
  const [catalogView, setCatalogView] = useState<"selected" | "candidates" | "usages">("selected");
  const [blockedModel, setBlockedModel] = useState<string | null>(null);
  const [focusModel, setFocusModel] = useState<string | null>(null);
  const modelActionRefs = useRef(new Map<string, HTMLButtonElement>());
  const removedModels = useRef(new Map<string, GatewayModelDraft>());
  const searchRef = useRef<HTMLInputElement>(null);
  const { cliDrafts, cliErrors, cliSavedProfiles, cliProfilesDraftDirty, savePending: cliSavePending, saveCLIProfiles, editCLIProfile } = useDeveloperCLIProfilesController({
    profiles: developerAgentCLIProfiles.data,
    gateways: gateways.data,
    ownerId: identity.data?.userId,
    bindScope: bindCLISaveScope,
  });
  const [memoryMounted, setMemoryMounted] = useState(false);
  const gatewayDirtyRef = useRef(false);
  const discoveryGeneration = useRef(0);
  useEffect(() => { if (section === "memory" && mode === "settings") setMemoryMounted(true); }, [section, mode]);
  useEffect(() => {
    discoveryGeneration.current += 1;
    setCatalogView("selected");
    setDiscoveryState({ status: "idle" });
    setSelectedCandidates([]);
  }, [identity.data?.userId, mode, section]);

  const owner = identity.data?.userId ?? "";
  const preferenceKey = `fusion:onboarding:llm-gateway:${owner}`;
  const preferredId = readBrowserStorage("localStorage", preferenceKey);
  const preferredGateway = gateways.data?.find(value => value.id === preferredId);
  const initialGateway = preferredGateway ?? (maas.data?.selected ? gateways.data?.find(value => value.id === maas.data.gatewayId) : undefined) ?? gateways.data?.[0];
  const chosenKind = mode === "onboarding" && connectionChoice?.owner === owner ? connectionChoice.kind : undefined;
  const displayedKind = chosenKind ?? (maas.data?.selected && (!initialGateway || initialGateway.id === maas.data.gatewayId) ? "builtin" : initialGateway ? connectionKindForGateway(initialGateway) : "apigo");
  const displayedGateway = gatewayId ? gateways.data?.find(value => value.id === gatewayId)
    : mode === "onboarding" ? gatewayForConnection(gateways.data, displayedKind, maas.data?.gatewayId, initialGateway) : gateways.data?.[0];
  const newConnectionDraft = (kind: GatewayConnectionKind): GatewayDraft => {
    let id = maas.data?.deploymentAvailable || maas.data?.selected || gateways.data?.length ? `platform-${kind}` : "platform";
    for (let suffix = 2; gateways.data?.some(value => value.id === id); suffix++) id = `platform-${kind}-${suffix}`;
    return { ...blankGateway(), id, name: gatewaySourceNames[kind], baseUrl: connectionDefaults[kind], catalogType: kind };
  };

  useEffect(() => {
    if (!gateways.data) return;
    const gateway = displayedGateway;
    const version = gateway ? `${gateway.id}@${gateway.revision}` : `empty:${displayedKind}`;
    if (version === loadedVersion || gatewayDirtyRef.current) return;
    const nextDraft = gateway ? toDraft(t, gateway) : mode === "onboarding" && displayedKind !== "builtin" ? newConnectionDraft(displayedKind) : blankGateway();
    setDraft(nextDraft);
    setConnectionKind(connectionKindForGateway(nextDraft));
    setCustomBaseUrl(connectionKindForGateway(nextDraft) === "custom" ? nextDraft.baseUrl : "https://");
    setLoadedGateway(nextDraft);
    setDiscoveredModels(gateway ? gateway.models.map((model) => ({ modelId: model.modelId })) : []);
    setLoadedVersion(version);
  }, [gateways.data, loadedVersion, gatewayId, displayedGateway, displayedKind]);

  const credentials = useQuery({
    queryKey: ["admin", "llm-credentials", draft.id],
    queryFn: () => getPlatformLLMCredentials(draft.id),
    enabled: !!canManageModels && !memoryOnly && draft.revision > 0,
    retry: false,
  });
  const credential = credentials.data?.[0];
  const managedGateway = draft.id === "managed-maas" || Boolean(maas.data?.selected && maas.data.gatewayId === draft.id);
  const builtinAvailable = Boolean(canManageMemory && (maas.data?.deploymentAvailable || maas.data?.selected));
  const builtinConnection = mode === "onboarding" && builtinAvailable && displayedKind === "builtin";
  const builtinPending = Boolean(builtinConnection && !managedGateway);
  const keySettings = useLLMGatewayKeySettings({ gatewayId: draft.id, catalogType: managedGateway ? undefined : connectionKind, existing: draft.revision > 0, ownerId: owner });
  useEffect(() => {
    if (builtinConnection && maas.data?.selected && displayedGateway) writeBrowserStorage("localStorage", preferenceKey, displayedGateway.id);
  }, [builtinConnection, maas.data?.selected, displayedGateway, preferenceKey]);

  const connectionAddressChanged = loadedGateway !== null && loadedGateway.revision > 0 && !sameGatewayURL(draft.baseUrl, loadedGateway.baseUrl);
  const canReuseCredential = !credentialSaveFailed && ((!connectionAddressChanged && credential?.configured) || (savedCredentialTarget?.owner === owner && savedCredentialTarget.id === draft.id && sameGatewayURL(savedCredentialTarget.baseUrl, draft.baseUrl)));
  const needsConnectionKey = !apiKey.trim() && !canReuseCredential;
  const { backToSelectedModels, invalidateDiscovery, save, changeConnectionKind, changeOnboardingConnection, startModelAddition } = useGatewaySaveAndDiscoveryActions({
    mode, owner, preferenceKey, displayedKind, initialGateway, gatewaysData: gateways.data, credentialRevision: credential?.revision,
    draft, loadedGateway, loadedVersion, connectionKind, customBaseUrl, apiKey, credentialSaveFailed, needsConnectionKey, keySettings,
    maasGatewayId: maas.data?.gatewayId, maasDeploymentAvailable: maas.data?.deploymentAvailable, maasSelected: maas.data?.selected,
    suppressSuccessToast: Boolean(onOnboardingActionChange), bindCLISaveScope, gatewayDirtyRef, discoveryGeneration, connectionDrafts, removedModels,
    setDraft, setConnectionKind, setConnectionChoice, setCustomBaseUrl, setLoadedGateway, setLoadedVersion, setAPIKey, setCredentialSaveFailed,
    setSavedCredentialTarget, setDiscoveredModels, setDiscoveryState, setSearch, setSelectedCandidates, setEditingModel, setCatalogView, setBlockedModel,
  });

  const {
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
  } = usePlatformAgentModelController({
    gateways: gateways.data,
    platformAgentModel,
    assistantRuntimeSettings,
    mode,
    section,
    suppressSuccessToast: Boolean(onOnboardingActionChange),
  });

  const selectedIDs = draft.models.map((model) => model.modelId.trim());

  const selectedSignature = selectedIDs.join("\0");
  const catalogModels = useMemo(() => {
    const models = [...discoveredModels];
    const seen = new Set(models.map((model) => model.modelId));
    for (const modelId of selectedSignature ? selectedSignature.split("\0") : []) {
      if (seen.has(modelId)) continue;
      models.push({ modelId });
      seen.add(modelId);
    }
    return models;
  }, [discoveredModels, selectedSignature]);
  const filteredModels = useMemo(() => {
    const query = search.trim().toLocaleLowerCase();
    const selected = new Set(selectedSignature.split("\0"));
    return catalogModels.filter((model) => !selected.has(model.modelId) && (!query || model.modelId.toLocaleLowerCase().includes(query)));
  }, [catalogModels, selectedSignature, search]);
  const candidateCount = catalogModels.length - draft.models.length;
  const visibleCandidates = filteredModels.slice(0, candidateLimit);
  useEffect(() => { setCandidateLimit(16); }, [search, discoveredModels]);
  useEffect(() => {
    if (catalogView === "candidates" && discoveryState.status === "success" && discoveredModels.length > 0) searchRef.current?.focus();
  }, [catalogView, discoveryState.status, discoveredModels.length]);
  useEffect(() => {
    if (!focusModel) return;
    (modelActionRefs.current.get(focusModel) ?? searchRef.current)?.focus();
    setFocusModel(null);
  }, [focusModel]);
  const runtimeCatalogReady = !developerAgentCLIProfiles.isLoading && !developerAgentCLIProfiles.isError;
  const invalidPreferredRuntime = (model: GatewayModelDraft) => runtimeCatalogReady && Boolean(model.preferredRuntimeId) && !compatibleModelRuntimes(model, developerAgentCLIProfiles.data ?? []).some((profile) => profile.cliId === model.preferredRuntimeId);
  const requiresCapacity = (model: GatewayModelDraft) => modelRequiresCapacity(model, loadedGateway, connectionAddressChanged);
  const valid = isGatewayDraftValid(t, draft, selectedIDs, allowEmptyModels, validModelID, invalidPreferredRuntime, requiresCapacity);
  const savedGateway = gateways.data?.find(value => value.id === draft.id);
  const savedModelIDs = new Set(savedGateway?.models.map((model) => model.modelId) ?? []);
  const usageImpactKnown = !platformAgentModel.isLoading && !platformAgentModel.isError
    && !developerAgentCLIProfiles.isLoading && !developerAgentCLIProfiles.isError;
  const gatewayDraftDirty = loadedGateway !== null && (credentialSaveFailed || apiKey.trim() !== "" || keySettings.dirty || !sameGatewayDraft(draft, loadedGateway));
  gatewayDirtyRef.current = gatewayDraftDirty;
  useEffect(() => { if (gatewayId) onGatewayDraftChange?.(gatewayId, gatewayDraftDirty, draft.models.length); }, [gatewayId, gatewayDraftDirty, draft.models.length, onGatewayDraftChange]);
  const inactiveConnectionDirty = [...connectionDrafts.current].some(([key, value]) => key.startsWith(`${owner}:`) && key !== `${owner}:${displayedKind}` && (value.credentialFailed || value.loaded !== null && !sameGatewayDraft(value.draft, value.loaded)));
  useSettingsDraftNavigation(gatewayDraftDirty || inactiveConnectionDirty || chatAgentDirty || cliProfilesDraftDirty, save.isPending || savePlatformAgentModel.isPending || cliSavePending, undefined, retainsAccessibleModelDraft);

  useEffect(() => {
    if (mode !== "onboarding" || !onOnboardingActionChange || section !== "gateway" && section !== "chat-agent") return;
    const gateway = section === "gateway";
    const dirty = gateway ? gatewayDraftDirty : agentModelDraftDirty;
    const submit = gateway ? save.mutateAsync : savePlatformAgentModel.mutateAsync;
    onOnboardingActionChange({
      section,
      disabled: !canManageModels || gateways.isLoading || gateways.isError || loadedVersion === null || credentials.isError
        || (gateway ? builtinPending || !valid || !keySettings.valid || needsConnectionKey || discoveryState.status === "loading" : !selectedAgentModelAvailable)
        || save.isPending || savePlatformAgentModel.isPending,
      submit: async () => { const guard = bindCLISaveScope(); guard(); if (dirty) await submit(); guard(); },
    });
    return () => onOnboardingActionChange(null);
  }, [mode, section, onOnboardingActionChange, canManageModels, gateways.isLoading, gateways.isError, gateways.data?.length, loadedVersion, credentials.isError,
    valid, keySettings.valid, builtinPending, needsConnectionKey, discoveryState.status, selectedAgentModelAvailable, gatewayDraftDirty, agentModelDraftDirty, save.isPending, savePlatformAgentModel.isPending,
    save.mutateAsync, savePlatformAgentModel.mutateAsync, bindCLISaveScope]);

  const pageClassName = mode === "onboarding" ? "min-w-0" : embedded ? "flex h-full min-h-0 min-w-0 flex-1 flex-col" : "flex h-full min-h-0 min-w-0 flex-col";
  if (identity.isLoading) return <div className={pageClassName} data-slot="llm-gateway-settings"><SettingsLoading /></div>;
  if (!canManageModels) return <div className={pageClassName} data-slot="llm-gateway-settings"><AccessDenied /></div>;

  const toggleModel = (modelId: string) => {
    if (save.isPending) return;
    const selected = draft.models.find((model) => model.modelId.trim() === modelId);
    const saved = savedModelIDs.has(modelId);
    if (selected && saved && !usageImpactKnown) {
      setBlockedModel(modelId);
      if (mode === "settings") setCatalogView("usages");
      return;
    }
    const usages = selected ? modelUsageLabels(t, savedGateway, selected, platformAgentModel.data, developerAgentCLIProfiles.data ?? []) : [];
    if (selected && usages.length > 0) {
      setBlockedModel(modelId);
      if (mode === "settings") setCatalogView("usages");
      return;
    }
    if (selected) removedModels.current.set(modelId, selected);
    setDraft((current) => selected
      ? { ...current, models: current.models.filter((model) => model.clientKey !== selected.clientKey) }
      : { ...current, models: [...current.models, (removedModels.current.has(modelId) ? { ...removedModels.current.get(modelId)!, reimported: true } : newModelDraft(t, catalogModels.find((model) => model.modelId === modelId) ?? { modelId }))] });
    if (selected && editingModel === modelId) setEditingModel(null);
    if (!selected && mode !== "onboarding") setEditingModel(modelId);
    setFocusModel(modelId);
  };
  const toggleModelSupportedProtocol = (modelID: string, protocol: ModelProtocol) => setDraft((current) => ({ ...current, models: current.models.map((model) => {
    if (model.modelId !== modelID) return model;
    const supportedProtocols = modelSupportedProtocols(model);
    return { ...model, supportedProtocols: supportedProtocols.includes(protocol) ? supportedProtocols.filter((value) => value !== protocol) : [...supportedProtocols, protocol] };
  }) }));
  const developerAgentCLIModelOptions = (profile: DeveloperAgentCLIProfile) => (gateways.data ?? []).filter(gateway => gateway.enabled !== false).flatMap((gateway) => gateway.models
    .filter((model) => modelSupportedProtocols(model).some((protocol) => profile.supportedProtocols.includes(protocol)))
    .map((model) => ({ value: `${gateway.id}:${model.logicalName}`, label: `${model.logicalName} · ${gateway.name}`, icon: <ModelIcon modelId={model.modelId} iconBrand={model.iconBrand} /> })));
  const addSelectedCandidates = () => {
    if (save.isPending || selectedCandidates.length === 0) return;
    const additions = selectedCandidates.map((modelId) => removedModels.current.has(modelId) ? { ...removedModels.current.get(modelId)!, reimported: true }
      : newModelDraft(t, catalogModels.find((model) => model.modelId === modelId) ?? { modelId }));
    setDraft((current) => ({ ...current, models: [...current.models, ...additions] }));
    setEditingModel(additions[0]?.modelId ?? null);
    setFocusModel(additions[0]?.modelId ?? null);
    setSelectedCandidates([]);
    setCatalogView("selected");
  };
  const addManualModel = (modelId: string) => {
    if (save.isPending || !validModelID(modelId) || selectedIDs.includes(modelId)) return;
    const model = removedModels.current.has(modelId) ? { ...removedModels.current.get(modelId)!, reimported: true } : newModelDraft(t, { modelId });
    setDraft((current) => ({ ...current, models: [...current.models, model] }));
    setEditingModel(modelId);
    setFocusModel(modelId);
    backToSelectedModels();
  };
  const updateModel = (clientKey: string, change: Partial<GatewayModelDraft>) => setDraft((current) => ({
    ...current, models: current.models.map((model) => model.clientKey === clientKey ? { ...model, ...change } : model),
  }));
  const memoryVisible = mode === "settings" && section === "memory";
  const showGateway = section === "gateway";
  const showAgent = section === "chat-agent";
  const cancelGatewayDraft = () => {
    if (!loadedGateway || save.isPending || discoveryState.status === "loading") return;
    invalidateDiscovery();
    setDraft(loadedGateway);
    setConnectionKind(connectionKindForGateway(loadedGateway));
    setCustomBaseUrl(connectionKindForGateway(loadedGateway) === "custom" ? loadedGateway.baseUrl : "https://");
    setDiscoveredModels(loadedGateway.models.map(model => ({ modelId: model.modelId })));
    setAPIKey("");
    setCredentialSaveFailed(false);
    setEditingModel(null);
    setBlockedModel(null);
    save.reset();
  };
  const gatewayView = (
    <GatewayEditorPanel
      showGateway={showGateway}
      mode={mode}
      gatewayTabs={gatewayTabs}
      gatewayTab={gatewayTab}
      requestedGatewayView={requestedGatewayView}
      gatewayId={gatewayId}
      userId={owner}
      canManageMemory={Boolean(canManageMemory)}
      onOnboardingActionChange={Boolean(onOnboardingActionChange)}
      gatewaysIsError={gateways.isError}
      hasGatewaysData={Boolean(gateways.data?.length)}
      gatewaysIsLoading={gateways.isLoading}
      loadedVersion={loadedVersion}
      onRefetchGateways={() => void gateways.refetch()}
      displayedKind={displayedKind}
      builtinAvailable={builtinAvailable}
      managedGateway={managedGateway}
      builtinConnection={builtinConnection}
      builtinPending={builtinPending}
      maasErrorWithoutData={Boolean(maas.isError && !maas.data)}
      connectionKind={connectionKind}
      draft={draft}
      savedGateway={savedGateway}
      savedModelIDs={savedModelIDs}
      apiKey={apiKey}
      canReuseCredential={canReuseCredential}
      connectionAddressChanged={connectionAddressChanged}
      needsConnectionKey={needsConnectionKey}
      credentialsIsError={credentials.isError}
      keySettingsView={keySettings.view}
      keySettingsValid={keySettings.valid}
      discoveryState={discoveryState}
      discoveredModels={discoveredModels}
      catalogModels={catalogModels}
      filteredModels={filteredModels}
      visibleCandidates={visibleCandidates}
      candidateCount={candidateCount}
      selectedCandidates={selectedCandidates}
      selectedIDs={selectedIDs}
      catalogView={catalogView}
      blockedModel={blockedModel}
      usageImpactKnown={usageImpactKnown}
      editingModel={editingModel}
      search={search}
      searchRef={searchRef}
      gatewayDraftDirty={gatewayDraftDirty}
      valid={valid}
      savePending={save.isPending}
      saveError={save.error}
      cliProfiles={developerAgentCLIProfiles.data ?? []}
      cliProfilesLoading={developerAgentCLIProfiles.isLoading}
      cliProfilesError={developerAgentCLIProfiles.isError}
      platformAgentModel={platformAgentModel.data}
      requiresCapacity={requiresCapacity}
      setGatewayTab={setGatewayTab}
      onChangeOnboardingConnection={changeOnboardingConnection}
      onChangeConnectionKind={changeConnectionKind}
      onChangeBaseUrl={(baseUrl) => { invalidateDiscovery(); setDraft((current) => ({ ...current, baseUrl })); }}
      onChangeAPIKey={(nextKey) => { invalidateDiscovery(); setAPIKey(nextKey); }}
      onStartModelAddition={startModelAddition}
      onBackToSelectedModels={backToSelectedModels}
      onSetEditingModel={setEditingModel}
      onToggleModel={toggleModel}
      onToggleProtocol={toggleModelSupportedProtocol}
      onUpdateModel={updateModel}
      onAdoptSuggestion={(clientKey, field) => setDraft((current) => ({ ...current, models: current.models.map((item) => item.clientKey === clientKey ? adoptDiscoveredField(item, discoveredModels.find((candidate) => candidate.modelId === item.modelId), field) : item) }))}
      onSetModelActionRef={(modelId, el) => { if (el) modelActionRefs.current.set(modelId, el); else modelActionRefs.current.delete(modelId); }}
      onSearchChange={setSearch}
      onChangeSelectedCandidates={setSelectedCandidates}
      onLoadMoreCandidates={() => setCandidateLimit((limit) => limit + 16)}
      onAddSelectedCandidates={addSelectedCandidates}
      onAddManualModel={addManualModel}
      onCancelDraft={cancelGatewayDraft}
      onSave={() => save.mutate()}
    />
  );
  const agentView = (
    <PlatformAgentModelView
      showAgent={showAgent}
      embedded={embedded}
      mode={mode}
      onOnboardingActionChange={Boolean(onOnboardingActionChange)}
      gatewaysError={gateways.isError}
      runtimeSettingsError={assistantRuntimeSettings.isError}
      runtimeSettingsLoading={assistantRuntimeSettings.isLoading}
      selectedAgentModelKey={selectedAgentModelKey}
      agentModelOptions={agentModelOptions}
      selectedSmartApprovalModelKey={selectedSmartApprovalModelKey}
      smartApprovalModelOptions={smartApprovalModelOptions}
      compatibleAgentCount={compatibleAgentModels.length}
      savePending={savePlatformAgentModel.isPending}
      saveError={savePlatformAgentModel.error}
      turnTimeoutDefault={turnTimeoutDefault}
      turnTimeoutMin={turnTimeoutMin}
      turnTimeoutMax={turnTimeoutMax}
      turnTimeoutValue={turnTimeoutValue}
      turnTimeoutDirty={turnTimeoutDirty}
      turnTimeoutValid={turnTimeoutValid}
      chatAgentDirty={chatAgentDirty}
      chatAgentCanSave={chatAgentCanSave}
      onSelectModel={(value) => { setPlatformAgentModelDraft(value); savePlatformAgentModel.reset(); }}
      onSelectSmartApprovalModel={(value) => { setSmartApprovalModelDraft(value); savePlatformAgentModel.reset(); }}
      onChangeTurnTimeout={(value) => { setTurnTimeoutDraft(value); savePlatformAgentModel.reset(); }}
      onSave={() => savePlatformAgentModel.mutate()}
    />
  );
  const cliView = (
    <DeveloperCLIProfilesView
      visible={mode === "settings" && section === "agent-cli"}
      gatewaysError={gateways.isError}
      profilesError={developerAgentCLIProfiles.isError}
      profilesLoading={developerAgentCLIProfiles.isLoading}
      gatewaysLoading={gateways.isLoading}
      gatewaysData={gateways.data ?? []}
      cliDrafts={cliDrafts}
      cliErrors={cliErrors}
      cliSavedProfiles={cliSavedProfiles}
      cliProfilesDraftDirty={cliProfilesDraftDirty}
      savePending={cliSavePending}
      getModelOptions={developerAgentCLIModelOptions}
      onEditProfile={editCLIProfile}
      onSave={saveCLIProfiles}
    />
  );
  const content = <div className={pageClassName} data-slot="llm-gateway-settings">
    {!embedded && <PageHeader title={t("settings.modelSettings.gatewayTitle")} description={t("settings.modelSettings.gatewayDescription")} />}
    {(mode !== "onboarding" || showGateway) && gatewayView}
    {(mode !== "onboarding" || showAgent) && agentView}
    {mode === "settings" && cliView}
    {canManageMemory && memoryMounted && <div className={memoryVisible ? "min-h-0 flex-1 overflow-y-auto" : "hidden"} data-slot="memory-view"><MemoryDistillationSettings inline /></div>}
    {memoryVisible && !canManageMemory && <AccessDenied />}
  </div>;
  return embedded ? content : <PageFrame variant="workbench">{content}</PageFrame>;
}

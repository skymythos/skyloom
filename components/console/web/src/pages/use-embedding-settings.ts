import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  discoverLLMGatewayModels,
  getEmbeddingGatewayOptions,
  getEmbeddingGateways,
  getLLMGateways,
  getPlatformEmbeddingCredentials,
  getPlatformLLMCredentials,
  listPlatformKnowledgeModels,
} from "../lib/http-api";
import { getMaaSPlatformStatus, maasPlatformKey } from "../lib/maas-integration-api";
import { getPlatformKnowledgeOverview } from "../lib/platform-knowledge-api";
import type { MessageKey } from "../lib/i18n";
import type { EmbeddingGateway, LLMGateway, LLMGatewayDiscoveredModel, PlatformKnowledgeModel } from "../lib/types";
import { useSettingsDraftNavigation, type DraftNavigationRetention } from "../components/settings-draft-navigation";
import { validGatewayModelID } from "./gateway-manual-model-input";
import { useOnboardingScope } from "./use-onboarding-scope";
import { useEmbeddingOperations } from "./use-embedding-operations";

export type EmbeddingTierSource = "builtin" | "llm_gateway" | "standalone";
type FieldErrorTarget = "llmModelId" | "baseUrl" | "headerKey" | "headerValue" | "modelId";
export type EmbeddingFieldError = { field: FieldErrorTarget; key: MessageKey; params?: Record<string, string | number> };
export type PendingDimensionConfirmation = { from: number; to: number; articles: number };
export type DiscoveryFeedback = { kind: "single" | "multiple" | "unsupported"; count?: number; modelId?: string };

export const embeddingGatewayKey = (ownerId: string) => ["admin", "embedding-gateways", ownerId] as const;
export const embeddingKnowledgeKey = (ownerId: string) => ["admin", "platform-knowledge-models", ownerId] as const;
export const embeddingCredentialsKey = (ownerId: string, gatewayId: string) => ["admin", "embedding-credentials", ownerId, gatewayId] as const;
const embeddingModelKey = (gatewayId: string, modelId: string) => JSON.stringify([gatewayId, modelId]);
const embeddingModelCandidatePattern = /embed|bge|jina|voyage|m3|nomic|e5/i;

export function normalizeEmbeddingBaseURL(value: string): string {
  const trimmed = value.trim().replace(/\/+$/, "");
  return trimmed.endsWith("/v1/embeddings") ? trimmed.slice(0, -"/embeddings".length) : trimmed;
}

export function validEmbeddingURL(value: string): boolean {
  try {
    const parsed = new URL(normalizeEmbeddingBaseURL(value));
    return ["http:", "https:"].includes(parsed.protocol) && Boolean(parsed.hostname) && !parsed.username && !parsed.password;
  } catch {
    return false;
  }
}

export function validHeaderKeyName(value: string): boolean {
  return /^[A-Za-z0-9!#$%&'*+.^_`|~-]+$/.test(value.trim());
}

export function isMaaSGateway(gateway?: LLMGateway): boolean {
  return Boolean(gateway && (gateway.id === "managed-maas" || gateway.catalogType === "apigo"));
}

function initialTierState(
  builtin: { available: boolean; gatewayId?: string },
  custom: EmbeddingGateway | undefined,
  currentDefault: PlatformKnowledgeModel | undefined,
  availableLLMGateways: LLMGateway[],
) {
  const hasBuiltinDefault = builtin.available && (currentDefault?.gatewayId === builtin.gatewayId || (!currentDefault && !custom));
  const savedSourceGateway = custom?.sourceGatewayId
    ? availableLLMGateways.find(gateway => gateway.id === custom.sourceGatewayId)
    : undefined;
  if (hasBuiltinDefault) {
    return {
      tier: "builtin" as const,
      savedTier: currentDefault?.gatewayId === builtin.gatewayId ? ("builtin" as const) : null,
      llmGatewayId: availableLLMGateways[0]?.id ?? "",
      llmModelId: "",
      baseUrl: "",
      standaloneModelId: "",
    };
  }
  if (savedSourceGateway && custom) {
    const activeModel = currentDefault?.gatewayId === custom.id ? currentDefault.gatewayModel : custom.models[0]?.modelId ?? "";
    return {
      tier: "llm_gateway" as const,
      savedTier: currentDefault?.gatewayId === custom.id ? ("llm_gateway" as const) : null,
      llmGatewayId: savedSourceGateway.id,
      llmModelId: activeModel,
      baseUrl: "",
      standaloneModelId: "",
    };
  }
  if (custom && (custom.baseUrl || currentDefault?.gatewayId === custom.id)) {
    const activeModel = currentDefault?.gatewayId === custom.id ? currentDefault.gatewayModel : custom.models[0]?.modelId ?? "";
    return {
      tier: "standalone" as const,
      savedTier: currentDefault?.gatewayId === custom.id ? ("standalone" as const) : null,
      llmGatewayId: availableLLMGateways[0]?.id ?? "",
      llmModelId: "",
      baseUrl: custom.baseUrl,
      standaloneModelId: activeModel,
    };
  }
  if (availableLLMGateways.length > 0) {
    return {
      tier: "llm_gateway" as const,
      savedTier: null,
      llmGatewayId: availableLLMGateways[0].id,
      llmModelId: "",
      baseUrl: "",
      standaloneModelId: "",
    };
  }
  return {
    tier: "standalone" as const,
    savedTier: null,
    llmGatewayId: "",
    llmModelId: "",
    baseUrl: "",
    standaloneModelId: "",
  };
}

function buildLLMModelChoices(gateway: LLMGateway | undefined, discovered: LLMGatewayDiscoveredModel[]) {
  if (!gateway) return [];
  const merged = new Map<string, LLMGatewayDiscoveredModel>();
  for (const item of discovered) merged.set(item.modelId, item);
  for (const item of gateway.models) {
    if (!merged.has(item.modelId)) merged.set(item.modelId, { modelId: item.modelId });
  }
  const items = [...merged.values()];
  if (isMaaSGateway(gateway)) {
    return items.filter(item => item.supportsEmbeddings);
  }
  return items.sort((a, b) => {
    const scoreA = a.supportsEmbeddings ? 2 : embeddingModelCandidatePattern.test(a.modelId) ? 1 : 0;
    const scoreB = b.supportsEmbeddings ? 2 : embeddingModelCandidatePattern.test(b.modelId) ? 1 : 0;
    if (scoreA !== scoreB) return scoreB - scoreA;
    return a.modelId.localeCompare(b.modelId);
  });
}

export function useEmbeddingSettings(
  enabled: boolean,
  ownerId: string,
  mode: "settings" | "onboarding",
  visible = true,
  retainsDraft?: DraftNavigationRetention,
  notifySuccess = true,
) {
  const client = useQueryClient();
  const bindScope = useOnboardingScope(ownerId);
  const bind = () => {
    const guard = bindScope();
    return () => {
      guard();
      if (client.getQueryData<{ userId: string }>(["auth", "me"])?.userId !== ownerId) throw new Error("onboarding_scope_changed");
    };
  };

  const gateways = useQuery({ queryKey: embeddingGatewayKey(ownerId), queryFn: getEmbeddingGateways, enabled, retry: false });
  const options = useQuery({ queryKey: ["admin", "embedding-gateway-options", ownerId], queryFn: getEmbeddingGatewayOptions, enabled, retry: false });
  const knowledge = useQuery({ queryKey: embeddingKnowledgeKey(ownerId), queryFn: listPlatformKnowledgeModels, enabled, retry: false });
  const llmGatewaysQuery = useQuery({ queryKey: ["admin", "llm-gateways", ownerId], queryFn: getLLMGateways, enabled, retry: false });
  const llmCredentialsQuery = useQuery({ queryKey: ["admin", "platform-llm-credentials", ownerId], queryFn: () => getPlatformLLMCredentials(), enabled, retry: false });
  const overviewQuery = useQuery({
    queryKey: ["platform-knowledge", ownerId, "overview"],
    queryFn: ({ signal }) => getPlatformKnowledgeOverview(signal).catch(() => null),
    enabled: enabled && mode === "settings",
    retry: false,
  });

  const availableLLMGateways = useMemo(() => {
    const list = llmGatewaysQuery.data ?? [];
    const creds = llmCredentialsQuery.data ?? [];
    const usable = list.filter(gateway =>
      gateway.enabled !== false && creds.some(cred => cred.gatewayId === gateway.id && cred.configured && !cred.needsReauthorization),
    );
    return [...usable].sort((a, b) => {
      if (a.id === "managed-maas") return -1;
      if (b.id === "managed-maas") return 1;
      return 0;
    });
  }, [llmGatewaysQuery.data, llmCredentialsQuery.data]);

  const coreReady = gateways.isSuccess && options.isSuccess && knowledge.isSuccess
    && (llmGatewaysQuery.isSuccess || llmGatewaysQuery.isError)
    && (llmCredentialsQuery.isSuccess || llmCredentialsQuery.isError);

  const customGatewayId = options.data?.custom.gatewayId ?? "custom-embedding";
  const [customBaseline, setCustomBaseline] = useState<EmbeddingGateway | undefined>();
  const [currentDefault, setCurrentDefault] = useState<PlatformKnowledgeModel | undefined>();
  const [tier, setTier] = useState<EmbeddingTierSource>("standalone");
  const [savedTier, setSavedTier] = useState<EmbeddingTierSource | null>(null);
  const [llmGatewayId, setLLMGatewayId] = useState("");
  const [llmModelId, setLLMModelId] = useState("");
  const [baseUrl, setBaseUrl] = useState("");
  const [headerOverride, setHeaderOverride] = useState<string | undefined>();
  const [headerValue, setSecret] = useState("");
  const [keyRevision, setKeyRevision] = useState<number>();
  const [standaloneModelId, setStandaloneModelId] = useState("");
  const [revealSecret, setRevealSecret] = useState(false);
  const [standaloneCandidates, setStandaloneCandidates] = useState<string[]>([]);
  const [discoveryFeedback, setDiscoveryFeedback] = useState<DiscoveryFeedback | null>(null);
  const [fieldError, setFieldError] = useState<EmbeddingFieldError | null>(null);
  const [probedDimensions, setProbedDimensions] = useState<Record<string, number>>({});
  const [pendingConfirmation, setPendingConfirmation] = useState<PendingDimensionConfirmation | null>(null);
  const [loaded, setLoaded] = useState(false);
  const initialized = useRef(false);

  useEffect(() => {
    if (!visible) setRevealSecret(false);
  }, [visible]);

  useEffect(() => {
    if (initialized.current || !coreReady) return;
    const custom = gateways.data.find(item => item.id === options.data.custom.gatewayId);
    const defaultModel = knowledge.data.find(item => item.type === "embedding" && item.default);
    const init = initialTierState(options.data.builtin, custom, defaultModel, availableLLMGateways);
    initialized.current = true;
    setCustomBaseline(custom);
    setCurrentDefault(defaultModel);
    setTier(init.tier);
    setSavedTier(init.savedTier);
    setLLMGatewayId(init.llmGatewayId);
    setLLMModelId(init.llmModelId);
    setBaseUrl(init.baseUrl);
    setStandaloneModelId(init.standaloneModelId);
    setLoaded(true);
  }, [coreReady, gateways.data, options.data, knowledge.data, availableLLMGateways]);

  const customRevision = customBaseline?.revision ?? 0;
  const credentials = useQuery({
    queryKey: embeddingCredentialsKey(ownerId, customGatewayId),
    queryFn: () => getPlatformEmbeddingCredentials(customGatewayId),
    enabled: enabled && loaded && customRevision > 0,
    retry: false,
  });
  const credential = credentials.data?.find(item => item.gatewayId === customGatewayId);
  const savedHeaderKey = credential?.headerKey || "Authorization";
  const headerKey = headerOverride ?? savedHeaderKey;
  const setHeaderKey = (value: string) => { setHeaderOverride(value); setFieldError(null); };
  const setHeaderValue = (value: string) => {
    if (value) setHeaderOverride(current => current ?? headerKey);
    setSecret(value);
    setKeyRevision(current => value ? current ?? (credential?.revision ?? 0) : undefined);
    setFieldError(null);
  };

  const selectedLLMGateway = availableLLMGateways.find(gateway => gateway.id === llmGatewayId);
  const llmCatalog = useQuery({
    queryKey: ["admin", "embedding-llm-catalog", ownerId, selectedLLMGateway?.id ?? "", selectedLLMGateway?.baseUrl ?? "", selectedLLMGateway?.revision ?? 0],
    queryFn: () => discoverLLMGatewayModels({ gatewayId: selectedLLMGateway!.id, baseUrl: selectedLLMGateway!.baseUrl, catalogType: selectedLLMGateway!.catalogType }),
    enabled: enabled && loaded && tier === "llm_gateway" && Boolean(selectedLLMGateway),
    retry: false,
  });
  const llmModelChoices = useMemo(
    () => buildLLMModelChoices(selectedLLMGateway, llmCatalog.data ?? []),
    [selectedLLMGateway, llmCatalog.data],
  );
  const maasStatus = useQuery({
    queryKey: maasPlatformKey(ownerId),
    queryFn: () => getMaaSPlatformStatus().catch(() => null),
    enabled: enabled && loaded && tier === "llm_gateway" && isMaaSGateway(selectedLLMGateway) && selectedLLMGateway?.id === "managed-maas",
    retry: false,
  });

  useEffect(() => {
    if (tier !== "llm_gateway" || !isMaaSGateway(selectedLLMGateway) || llmModelId) return;
    if (llmModelChoices.length === 1) setLLMModelId(llmModelChoices[0].modelId);
  }, [tier, selectedLLMGateway, llmModelChoices, llmModelId]);

  const baselineStandaloneURL = customBaseline && !customBaseline.sourceGatewayId ? customBaseline.baseUrl : "";
  const canReuseStandaloneCredential = Boolean(
    credentials.isSuccess && credential?.configured && !credential.needsReauthorization &&
    customBaseline && !customBaseline.sourceGatewayId &&
    normalizeEmbeddingBaseURL(baseUrl) === normalizeEmbeddingBaseURL(customBaseline.baseUrl) &&
    headerKey.trim().toLowerCase() === savedHeaderKey.toLowerCase(),
  );
  const canAuthenticateStandalone = Boolean(headerValue.trim()) || canReuseStandaloneCredential;

  const builtin = options.data?.builtin;
  const builtinModel = builtin?.models[0];
  const savedStandaloneModel = currentDefault?.gatewayId === customGatewayId && !customBaseline?.sourceGatewayId ? currentDefault.gatewayModel : "";
  const savedLLMModel = currentDefault?.gatewayId === customGatewayId && customBaseline?.sourceGatewayId ? currentDefault.gatewayModel : "";

  const dirty = loaded && (() => {
    if (tier === "builtin") {
      return !builtin?.available || !builtinModel || currentDefault?.gatewayId !== builtin.gatewayId || currentDefault?.gatewayModel !== builtinModel.modelId || currentDefault?.parameters.embeddingDimension !== builtinModel.embeddingDimension;
    }
    if (tier === "llm_gateway") {
      return savedTier !== "llm_gateway" || customBaseline?.sourceGatewayId !== llmGatewayId || savedLLMModel !== llmModelId.trim();
    }
    return savedTier !== "standalone"
      || normalizeEmbeddingBaseURL(baseUrl) !== normalizeEmbeddingBaseURL(baselineStandaloneURL)
      || headerKey.trim() !== savedHeaderKey
      || Boolean(headerValue)
      || savedStandaloneModel !== standaloneModelId.trim();
  })();

  const probeCacheKey = (modelId: string) => JSON.stringify([
    tier, llmGatewayId, normalizeEmbeddingBaseURL(baseUrl), headerKey.trim(), Boolean(headerValue), modelId.trim(),
  ]);

  const knownDimension = (modelId: string): number | undefined => {
    const trimmed = modelId.trim();
    if (!trimmed) return undefined;
    const probed = probedDimensions[probeCacheKey(trimmed)];
    if (probed) return probed;
    if (!customBaseline) return undefined;
    if (tier === "llm_gateway" && customBaseline.sourceGatewayId === llmGatewayId) {
      return customBaseline.models.find(model => model.modelId === trimmed)?.embeddingDimension;
    }
    if (tier === "standalone" && !customBaseline.sourceGatewayId && !headerValue && normalizeEmbeddingBaseURL(baseUrl) === normalizeEmbeddingBaseURL(customBaseline.baseUrl) && headerKey.trim().toLowerCase() === savedHeaderKey.toLowerCase()) {
      return customBaseline.models.find(model => model.modelId === trimmed)?.embeddingDimension;
    }
    return undefined;
  };

  const operations = useEmbeddingOperations({
    mode,
    ownerId,
    loaded,
    dirty,
    tier,
    savedTier,
    builtin,
    builtinModel,
    customGatewayId,
    customBaseline,
    credential,
    credentialRevision: keyRevision ?? credential?.revision ?? 0,
    currentDefault,
    selectedLLMGateway,
    llmModelId,
    baseUrl,
    headerKey,
    headerValue,
    standaloneModelId,
    canReuseStandaloneCredential,
    canAuthenticateStandalone,
    articleCount: overviewQuery.data?.articleCount ?? 0,
    knownDimension,
    probeCacheKey,
    setProbedDimensions,
    setCustomBaseline,
    setCurrentDefault,
    setSavedTier,
    setStandaloneModelId,
    setStandaloneCandidates,
    setDiscoveryFeedback,
    setFieldError,
    setHeaderValue: (value: string) => { setSecret(value); if (!value) setKeyRevision(undefined); },
    setPendingConfirmation,
    setBaseUrl,
    setHeaderOverride,
    setTier,
    setLLMGatewayId,
    setLLMModelId,
    bind,
    client,
    canRunCredentialCheck: !customRevision || credentials.isSuccess,
  }, notifySuccess);

  const changeTier = (next: EmbeddingTierSource) => {
    setTier(next);
    setFieldError(null);
    setDiscoveryFeedback(null);
    operations.save.reset();
    operations.probe.reset();
    if (next === "llm_gateway" && !llmGatewayId && availableLLMGateways[0]) {
      setLLMGatewayId(availableLLMGateways[0].id);
    }
    if (next !== "standalone") {
      setSecret("");
      setKeyRevision(undefined);
      setRevealSecret(false);
    }
  };

  const changeLLMGateway = (id: string) => {
    setLLMGatewayId(id);
    setLLMModelId(customBaseline?.sourceGatewayId === id && currentDefault?.gatewayId === customGatewayId ? currentDefault.gatewayModel : "");
    setFieldError(null);
    operations.probe.reset();
    operations.save.reset();
  };

  const cancel = () => {
    if (operations.busy) return;
    const init = initialTierState(options.data?.builtin ?? { available: false }, customBaseline, currentDefault, availableLLMGateways);
    setTier(init.tier);
    setSavedTier(init.savedTier);
    setLLMGatewayId(init.llmGatewayId);
    setLLMModelId(init.llmModelId);
    setBaseUrl(init.baseUrl);
    setStandaloneModelId(init.standaloneModelId);
    setHeaderOverride(undefined);
    setSecret("");
    setKeyRevision(undefined);
    setRevealSecret(false);
    setFieldError(null);
    setDiscoveryFeedback(null);
    setPendingConfirmation(null);
    operations.save.reset();
    operations.probe.reset();
  };

  const activeModelId = tier === "builtin" ? (builtinModel?.modelId ?? "") : tier === "llm_gateway" ? llmModelId.trim() : standaloneModelId.trim();
  const activeDimension = tier === "builtin" ? builtinModel?.embeddingDimension : knownDimension(activeModelId);
  const canSubmitValidly = loaded && !gateways.isError && !options.isError && !knowledge.isError && (!customRevision || credentials.isSuccess)
    && (tier === "builtin"
      ? Boolean(builtin?.available && builtinModel)
      : tier === "llm_gateway"
        ? Boolean(selectedLLMGateway && validGatewayModelID(llmModelId.trim()))
        : validEmbeddingURL(baseUrl) && validHeaderKeyName(headerKey) && !/[\r\n]/.test(headerValue) && canAuthenticateStandalone && (!standaloneModelId.trim() || validGatewayModelID(standaloneModelId.trim())));

  useSettingsDraftNavigation(dirty, operations.busy, undefined, retainsDraft);

  return {
    loaded,
    gateways,
    options,
    knowledge,
    credentials,
    credential,
    customGatewayId,
    customRevision,
    availableLLMGateways,
    selectedLLMGateway,
    llmCatalog,
    llmModelChoices,
    maasStatus,
    tier,
    savedTier,
    changeTier,
    llmGatewayId,
    changeLLMGateway,
    llmModelId,
    setLLMModelId: (value: string) => { setLLMModelId(value); setFieldError(null); operations.probe.reset(); operations.save.reset(); },
    baseUrl,
    setBaseUrl: (value: string) => { setBaseUrl(value); setFieldError(null); operations.save.reset(); },
    headerKey,
    setHeaderKey,
    headerValue,
    setHeaderValue,
    revealSecret,
    setRevealSecret,
    standaloneModelId,
    setStandaloneModelId: (value: string) => { setStandaloneModelId(value); setFieldError(null); setDiscoveryFeedback(null); operations.save.reset(); },
    standaloneCandidates,
    discoveryFeedback,
    fieldError,
    setFieldError,
    canReuseStandaloneCredential,
    canAuthenticateStandalone,
    activeModelId,
    activeDimension,
    dirty,
    canSubmitValidly,
    pendingConfirmation,
    setPendingConfirmation,
    cancel,
    ...operations,
  };
}

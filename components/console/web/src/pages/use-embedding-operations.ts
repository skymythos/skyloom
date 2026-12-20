import { useMutation, type useQueryClient } from "@tanstack/react-query";
import {
  discoverEmbeddingGatewayModels,
  getEmbeddingGateways,
  getPlatformEmbeddingCredentials,
  listPlatformKnowledgeModels,
  probeEmbeddingGateway,
  saveEmbeddingConnection,
  savePlatformKnowledgeModel,
} from "../lib/http-api";
import { useSettingsMutation } from "../lib/settings-mutation";
import type {
  EmbeddingGateway,
  EmbeddingGatewayOptions,
  LLMGateway,
  PlatformEmbeddingCredentialStatus,
  PlatformKnowledgeModel,
} from "../lib/types";
import { LocalizedError } from "../lib/i18n-errors";
import { validGatewayModelID } from "./gateway-manual-model-input";
import {
  embeddingCredentialsKey,
  embeddingGatewayKey,
  embeddingKnowledgeKey,
  normalizeEmbeddingBaseURL,
  validEmbeddingURL,
  validHeaderKeyName,
  type DiscoveryFeedback,
  type EmbeddingFieldError,
  type EmbeddingTierSource,
  type PendingDimensionConfirmation,
} from "./use-embedding-settings";

export interface EmbeddingOperationInput {
  mode: "settings" | "onboarding";
  ownerId: string;
  loaded: boolean;
  dirty: boolean;
  tier: EmbeddingTierSource;
  savedTier: EmbeddingTierSource | null;
  builtin?: EmbeddingGatewayOptions["builtin"];
  builtinModel?: { modelId: string; embeddingDimension: number };
  customGatewayId: string;
  customBaseline?: EmbeddingGateway;
  credential?: PlatformEmbeddingCredentialStatus;
  credentialRevision: number;
  currentDefault?: PlatformKnowledgeModel;
  selectedLLMGateway?: LLMGateway;
  llmModelId: string;
  baseUrl: string;
  headerKey: string;
  headerValue: string;
  standaloneModelId: string;
  canReuseStandaloneCredential: boolean;
  canAuthenticateStandalone: boolean;
  articleCount: number;
  knownDimension: (modelId: string) => number | undefined;
  probeCacheKey: (modelId: string) => string;
  setProbedDimensions: React.Dispatch<React.SetStateAction<Record<string, number>>>;
  setCustomBaseline: React.Dispatch<React.SetStateAction<EmbeddingGateway | undefined>>;
  setCurrentDefault: React.Dispatch<React.SetStateAction<PlatformKnowledgeModel | undefined>>;
  setSavedTier: React.Dispatch<React.SetStateAction<EmbeddingTierSource | null>>;
  setStandaloneModelId: (value: string) => void;
  setStandaloneCandidates: React.Dispatch<React.SetStateAction<string[]>>;
  setDiscoveryFeedback: React.Dispatch<React.SetStateAction<DiscoveryFeedback | null>>;
  setFieldError: React.Dispatch<React.SetStateAction<EmbeddingFieldError | null>>;
  setHeaderValue: (value: string) => void;
  setPendingConfirmation: React.Dispatch<React.SetStateAction<PendingDimensionConfirmation | null>>;
  setBaseUrl: (value: string) => void;
  setHeaderOverride: React.Dispatch<React.SetStateAction<string | undefined>>;
  setTier: React.Dispatch<React.SetStateAction<EmbeddingTierSource>>;
  setLLMGatewayId: React.Dispatch<React.SetStateAction<string>>;
  setLLMModelId: (value: string) => void;
  bind: () => () => void;
  client: ReturnType<typeof useQueryClient>;
  canRunCredentialCheck: boolean;
}

export class ValidationAbortError extends Error {
  constructor() { super("validation_aborted"); }
}

function focusField(field: EmbeddingFieldError["field"]) {
  const selectors: Record<EmbeddingFieldError["field"], string> = {
    llmModelId: '#embedding-llm-model, [data-field="embedding-llm-model"] input',
    baseUrl: "#embedding-standalone-url",
    headerKey: "#embedding-header-key",
    headerValue: "#embedding-header-value",
    modelId: '#embedding-standalone-model, [data-field="embedding-standalone-model"] input',
  };
  document.querySelector<HTMLElement>(selectors[field])?.focus();
}

function validateStandaloneConnection(input: EmbeddingOperationInput): EmbeddingFieldError | null {
  if (!validEmbeddingURL(input.baseUrl)) return { field: "baseUrl", key: "knowledgeAdmin.invalidURL" };
  if (!validHeaderKeyName(input.headerKey)) return { field: "headerKey", key: "knowledgeAdmin.invalidKey" };
  if (!input.canAuthenticateStandalone) return { field: "headerValue", key: "knowledgeAdmin.newValueRequired" };
  if (/[\r\n]/.test(input.headerValue)) return { field: "headerValue", key: "knowledgeAdmin.invalidValue" };
  return null;
}

function isGatewayCredentialRejected(error: unknown): boolean {
  return typeof error === "object" && error !== null && "code" in error && error.code === "gateway.discovery_unauthorized";
}

export function useEmbeddingOperations(input: EmbeddingOperationInput, notifySuccess = true) {
  const discover = useMutation({
    mutationFn: async () => {
      const error = validateStandaloneConnection(input);
      if (error) {
        input.setFieldError(error);
        focusField(error.field);
        throw new ValidationAbortError();
      }
      const guard = input.bind();
      guard();
      const baseUrl = normalizeEmbeddingBaseURL(input.baseUrl);
      try {
        const models = await discoverEmbeddingGatewayModels({
          ...(input.customBaseline?.revision && !input.customBaseline.sourceGatewayId ? { gatewayId: input.customGatewayId } : {}),
          baseUrl,
          ...(input.headerValue ? { headerKey: input.headerKey.trim(), headerValue: input.headerValue } : {}),
        });
        guard();
        return models;
      } catch (error) {
        guard();
        if (isGatewayCredentialRejected(error)) {
          input.setDiscoveryFeedback(null);
          input.setFieldError({ field: "headerValue", key: "errors.gatewayCredentialRejected" });
          focusField("headerValue");
          return null;
        }
        input.setDiscoveryFeedback({ kind: "unsupported" });
        return null;
      }
    },
    onSuccess: (models) => {
      if (!models) return;
      input.setStandaloneCandidates(models);
      if (models.length === 1) {
        input.setStandaloneModelId(models[0]);
        input.setDiscoveryFeedback({ kind: "single", modelId: models[0] });
      } else if (models.length > 1) {
        input.setDiscoveryFeedback({ kind: "multiple", count: models.length });
      } else {
        input.setDiscoveryFeedback({ kind: "unsupported" });
      }
    },
  });

  const probe = useMutation({
    mutationFn: async (modelOverride?: string) => {
      const targetModel = (modelOverride ?? (input.tier === "llm_gateway" ? input.llmModelId : input.standaloneModelId)).trim();
      if (!validGatewayModelID(targetModel)) throw new LocalizedError("settings.embedding.modelIdRequired");
      const guard = input.bind();
      guard();
      if (input.tier === "llm_gateway") {
        if (!input.selectedLLMGateway) throw new LocalizedError("settings.embedding.unavailableDraft");
        const result = await probeEmbeddingGateway({ sourceGatewayId: input.selectedLLMGateway.id, baseUrl: input.selectedLLMGateway.baseUrl, modelId: targetModel });
        guard();
        return result;
      }
      const error = validateStandaloneConnection(input);
      if (error) {
        input.setFieldError(error);
        focusField(error.field);
        throw new ValidationAbortError();
      }
      const result = await probeEmbeddingGateway({
        ...(input.customBaseline?.revision && !input.customBaseline.sourceGatewayId ? { gatewayId: input.customGatewayId } : {}),
        baseUrl: normalizeEmbeddingBaseURL(input.baseUrl),
        modelId: targetModel,
        ...(input.headerValue ? { headerKey: input.headerKey.trim(), headerValue: input.headerValue } : {}),
      });
      guard();
      return result;
    },
    onSuccess: (result) => {
      input.setProbedDimensions(current => ({ ...current, [input.probeCacheKey(result.modelId)]: result.dimension }));
    },
  });

  const save = useSettingsMutation<void, Error, boolean>({
    meta: { feedback: { error: "inline", ...(!notifySuccess ? { success: false } : {}) } },
    mutationFn: async (confirmedDimensionChange = false) => {
      if (!input.loaded || !input.canRunCredentialCheck) throw new LocalizedError("settings.embedding.unavailableDraft");
      const guard = input.bind();
      guard();
      try {
        return await executeSave(input, guard, confirmedDimensionChange);
      } catch (error) {
        if (error instanceof ValidationAbortError) throw error;
        await refreshBaselinesOnError(input, guard);
        throw error;
      }
    },
  });

  return {
    save,
    discover,
    probe,
    busy: save.isPending || probe.isPending || discover.isPending,
  };
}

async function executeSave(input: EmbeddingOperationInput, guard: () => void, confirmedDimensionChange: boolean) {
  if (input.tier === "builtin") {
    if (!input.builtin?.available || !input.builtin.gatewayId || !input.builtinModel) {
      throw new LocalizedError("settings.embedding.unavailableDraft");
    }
    if (input.dirty) {
      await commitDefaultModel(input, input.builtin.gatewayId, input.builtinModel.modelId, input.builtinModel.embeddingDimension, guard);
    }
    input.setSavedTier("builtin");
    return;
  }

  const targetModel = await resolveTargetModel(input, guard);
  const dimension = await resolveDimensionForSave(input, targetModel, guard);

  const oldDim = input.currentDefault?.parameters.embeddingDimension ?? 0;
  if (input.mode === "settings" && input.articleCount > 0 && oldDim > 0 && dimension !== oldDim && !confirmedDimensionChange) {
    input.setPendingConfirmation({ from: oldDim, to: dimension, articles: input.articleCount });
    throw new ValidationAbortError();
  }
  input.setPendingConfirmation(null);

  await persistCustomGatewayAndDefault(input, targetModel, dimension, guard);
  input.setSavedTier(input.tier);
}

async function resolveTargetModel(input: EmbeddingOperationInput, guard: () => void): Promise<string> {
  if (input.tier === "llm_gateway") {
    const modelId = input.llmModelId.trim();
    if (!validGatewayModelID(modelId)) {
      input.setFieldError({ field: "llmModelId", key: "settings.embedding.modelIdRequired" });
      focusField("llmModelId");
      throw new ValidationAbortError();
    }
    return modelId;
  }
  const error = validateStandaloneConnection(input);
  if (error) {
    input.setFieldError(error);
    focusField(error.field);
    throw new ValidationAbortError();
  }
  const modelId = input.standaloneModelId.trim();
  if (modelId) {
    if (!validGatewayModelID(modelId)) {
      input.setFieldError({ field: "modelId", key: "settings.modelSettings.invalidModelId" });
      focusField("modelId");
      throw new ValidationAbortError();
    }
    return modelId;
  }
  const baseUrl = normalizeEmbeddingBaseURL(input.baseUrl);
  let candidates: string[] = [];
  try {
    candidates = await discoverEmbeddingGatewayModels({
      ...(input.customBaseline?.revision && !input.customBaseline.sourceGatewayId ? { gatewayId: input.customGatewayId } : {}),
      baseUrl,
      ...(input.headerValue ? { headerKey: input.headerKey.trim(), headerValue: input.headerValue } : {}),
    });
    guard();
  } catch (error) {
    guard();
    if (isGatewayCredentialRejected(error)) throw error;
    input.setFieldError({ field: "modelId", key: "settings.embedding.modelsEndpointUnsupported" });
    focusField("modelId");
    throw new ValidationAbortError();
  }
  input.setStandaloneCandidates(candidates);
  if (candidates.length === 1) {
    input.setStandaloneModelId(candidates[0]);
    return candidates[0];
  }
  input.setFieldError({
    field: "modelId",
    key: candidates.length > 1 ? "settings.embedding.selectSpecificModel" : "settings.embedding.modelsEndpointUnsupported",
    ...(candidates.length > 1 ? { params: { count: candidates.length } } : {}),
  });
  focusField("modelId");
  throw new ValidationAbortError();
}

async function resolveDimensionForSave(input: EmbeddingOperationInput, modelId: string, guard: () => void): Promise<number> {
  const existing = input.knownDimension(modelId);
  if (existing && existing > 0) return existing;
  if (input.tier === "llm_gateway") {
    if (!input.selectedLLMGateway) throw new LocalizedError("settings.embedding.unavailableDraft");
    const probed = await probeEmbeddingGateway({ sourceGatewayId: input.selectedLLMGateway.id, baseUrl: input.selectedLLMGateway.baseUrl, modelId });
    guard();
    input.setProbedDimensions(current => ({ ...current, [input.probeCacheKey(modelId)]: probed.dimension }));
    return probed.dimension;
  }
  const probed = await probeEmbeddingGateway({
    ...(input.customBaseline?.revision && !input.customBaseline.sourceGatewayId ? { gatewayId: input.customGatewayId } : {}),
    baseUrl: normalizeEmbeddingBaseURL(input.baseUrl),
    modelId,
    ...(input.headerValue ? { headerKey: input.headerKey.trim(), headerValue: input.headerValue } : {}),
  });
  guard();
  input.setProbedDimensions(current => ({ ...current, [input.probeCacheKey(modelId)]: probed.dimension }));
  return probed.dimension;
}

async function persistCustomGatewayAndDefault(input: EmbeddingOperationInput, modelId: string, dimension: number, guard: () => void) {
  const baseline = input.customBaseline;
  const previousDefaultModel = input.currentDefault?.gatewayId === input.customGatewayId
    ? baseline?.models.find(item => item.modelId === input.currentDefault?.gatewayModel)
    : undefined;
  const targetModelRow = { providerId: "openai", modelId, embeddingDimension: dimension };
  const retainPrevious = previousDefaultModel && previousDefaultModel.modelId !== modelId;
  const finalModels = [targetModelRow];
  const stagedModels = retainPrevious ? [targetModelRow, previousDefaultModel] : finalModels;

  const gatewayPayload = input.tier === "llm_gateway"
    ? { id: input.customGatewayId, source: "custom" as const, sourceGatewayId: input.selectedLLMGateway!.id, name: "Embedding Gateway", baseUrl: input.selectedLLMGateway!.baseUrl, models: stagedModels }
    : { id: input.customGatewayId, source: "custom" as const, name: "Embedding Gateway", baseUrl: normalizeEmbeddingBaseURL(input.baseUrl), models: stagedModels };

  let nextRevision = baseline?.revision ?? 0;
  let nextCredentialRevision = input.credentialRevision;
  const needsConnectionSave = !baseline
    || baseline.sourceGatewayId !== gatewayPayload.sourceGatewayId
    || normalizeEmbeddingBaseURL(baseline.baseUrl) !== normalizeEmbeddingBaseURL(gatewayPayload.baseUrl)
    || JSON.stringify(baseline.models) !== JSON.stringify(stagedModels)
    || (input.tier === "standalone" && Boolean(input.headerValue));

  if (needsConnectionSave) {
    guard();
    const saved = await saveEmbeddingConnection({
      gateway: gatewayPayload,
      ...(input.tier === "llm_gateway" ? { sourceGatewayId: input.selectedLLMGateway!.id } : {}),
      expectedRevision: nextRevision,
      ...(input.tier === "standalone" && input.headerValue
        ? { credential: { headerKey: input.headerKey.trim(), headerValue: input.headerValue, expectedRevision: nextCredentialRevision } }
        : input.tier === "llm_gateway"
          ? { credential: { expectedRevision: nextCredentialRevision } }
          : {}),
    });
    guard();
    nextRevision = saved.gateway.revision;
    nextCredentialRevision = saved.credential.revision;
    syncGatewayCaches(input, saved.gateway, saved.credential);
    if (input.tier === "standalone") {
      input.setBaseUrl(saved.gateway.baseUrl);
      if (saved.credential.headerKey) input.setHeaderOverride(saved.credential.headerKey);
      input.setHeaderValue("");
    }
  }

  await commitDefaultModel(input, input.customGatewayId, modelId, dimension, guard);

  if (retainPrevious) {
    guard();
    const cleaned = await saveEmbeddingConnection({
      gateway: { ...gatewayPayload, models: finalModels },
      ...(input.tier === "llm_gateway" ? { sourceGatewayId: input.selectedLLMGateway!.id } : {}),
      expectedRevision: nextRevision,
      credential: { expectedRevision: nextCredentialRevision },
    });
    guard();
    syncGatewayCaches(input, cleaned.gateway, cleaned.credential);
  }
}

async function commitDefaultModel(input: EmbeddingOperationInput, gatewayId: string, modelId: string, dimension: number, guard: () => void) {
  guard();
  const current = input.currentDefault;
  const saved = await savePlatformKnowledgeModel({
    id: current?.id,
    gatewayId,
    gatewayModel: modelId,
    displayName: modelId,
    type: "embedding",
    description: current?.description,
    default: true,
    parameters: { ...current?.parameters, embeddingDimension: dimension },
    expectedRevision: current?.revision ?? 0,
  });
  guard();
  input.setCurrentDefault(saved);
  input.client.setQueryData<PlatformKnowledgeModel[]>(embeddingKnowledgeKey(input.ownerId), values => [
    ...(values ?? []).filter(value => value.id !== saved.id).map(value => value.type === "embedding" ? { ...value, default: false } : value),
    saved,
  ]);
}

function syncGatewayCaches(input: EmbeddingOperationInput, gateway: EmbeddingGateway, credential: PlatformEmbeddingCredentialStatus) {
  input.setCustomBaseline(gateway);
  input.client.setQueryData<EmbeddingGateway[]>(embeddingGatewayKey(input.ownerId), values => [
    ...(values ?? []).filter(value => value.id !== gateway.id),
    gateway,
  ]);
  input.client.setQueryData(embeddingCredentialsKey(input.ownerId, gateway.id), [credential]);
}

async function refreshBaselinesOnError(input: EmbeddingOperationInput, guard: () => void) {
  try {
    const [freshGateways, freshModels, freshCredentials] = await Promise.all([
      getEmbeddingGateways().catch(() => null),
      listPlatformKnowledgeModels().catch(() => null),
      input.customGatewayId ? getPlatformEmbeddingCredentials(input.customGatewayId).catch(() => null) : Promise.resolve(null),
    ]);
    guard();
    if (freshGateways) {
      const freshCustom = freshGateways.find(item => item.id === input.customGatewayId);
      if (freshCustom) input.setCustomBaseline(freshCustom);
      input.client.setQueryData(embeddingGatewayKey(input.ownerId), freshGateways);
    }
    if (freshModels) {
      const freshDefault = freshModels.find(item => item.type === "embedding" && item.default);
      if (freshDefault) input.setCurrentDefault(freshDefault);
      input.client.setQueryData(embeddingKnowledgeKey(input.ownerId), freshModels);
    }
    if (freshCredentials && input.customGatewayId) {
      input.client.setQueryData(embeddingCredentialsKey(input.ownerId, input.customGatewayId), freshCredentials);
    }
  } catch {
    // 已切换账号由 guard 中断，不再覆盖新作用域状态。
  }
}

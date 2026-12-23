import {
  getEmbeddingGatewayOptions, getEmbeddingGateways, getLLMGateways, getPlatformEmbeddingCredentials, getPlatformLLMCredentials,
  getUserGitCredentials, getUserLLMCredentials, listAllAvailableModels, listGitConnectors,
  listAdminGitConnectors, getPlatformAgentModel, listPlatformKnowledgeModels,
} from "./http-api";
import { connectorEventsService } from "../api/generated/connector-events/connector-events";
import { getHiddenOnboardingConnectors, getOnboardingRequirements } from "./onboarding-api";
import type { AuthIdentity, DevelopmentEnvironment } from "./types";
import { agentEnvironmentState } from "./agent-environment-readiness";
import { modelSupportedProtocols } from "./model-runtimes";

export type SetupStep = "platform-llm" | "platform-chat-agent" | "platform-embedding" | "platform-git" | "platform-webhook" | "personal-git" | "personal-llm" | "sandbox";
export type SetupReadiness = Record<Exclude<SetupStep, "sandbox">, boolean> & { embeddingRequired: boolean };

export function operatesPlatform(identity: AuthIdentity): boolean {
  return identity.platformRole ? ["admin", "operations"].includes(identity.platformRole) : Boolean(identity.isAdmin || identity.isSystemAdmin);
}

export function setupSteps(platform: boolean, embeddingRequired = true): SetupStep[] {
  return [...(platform ? ["platform-llm", "platform-chat-agent", ...(embeddingRequired ? ["platform-embedding"] as const : []), "platform-git", "platform-webhook"] as const : []), "personal-git", "personal-llm", "sandbox"];
}

export async function loadSetupReadiness(platform: boolean, workspaceId: string): Promise<SetupReadiness> {
  const [git, gitKeys, models, modelKeys, policies, requirements] = await Promise.all([
    listGitConnectors(), getUserGitCredentials(), listAllAvailableModels(""), getUserLLMCredentials(undefined, workspaceId),
    getHiddenOnboardingConnectors(workspaceId),
    platform ? getOnboardingRequirements() : { embeddingRequired: false },
  ]);
  const hidden = new Set(policies.ids);
  const personal = {
    "personal-git": git.some(site => site.enabled && !hidden.has(`git-${site.id}`) && gitKeys.some(key => key.connectorId === site.id && key.configured && !key.needsReauthorization)),
    "personal-llm": models.some(model => !hidden.has(`llm-${model.gatewayId}`) && modelKeys.some(key => key.gatewayId === model.gatewayId && key.configured && !key.needsReauthorization)),
  };
  if (!platform) return { ...personal, embeddingRequired: false, "platform-llm": false, "platform-chat-agent": false, "platform-embedding": false, "platform-git": false, "platform-webhook": false };
  const [llm, llmKeys, agentModel, embeddingReady, , webhook] = await Promise.all([
    getLLMGateways(), getPlatformLLMCredentials(), getPlatformAgentModel(),
    requirements.embeddingRequired ? loadEmbeddingReadiness() : false, listAdminGitConnectors(), connectorEventsService(),
  ]);
  const credentialedLLMGateways = llm.filter(gateway =>
    llmKeys.some(key => key.gatewayId === gateway.id && key.configured && !key.needsReauthorization));
  return {
    ...personal,
    ...requirements,
    "platform-llm": credentialedLLMGateways.some(gateway => gateway.models.some(model => modelSupportedProtocols(model).length > 0)),
    "platform-chat-agent": credentialedLLMGateways.some(gateway => agentModel?.gatewayId === gateway.id && gateway.models.some(model => model.logicalName === agentModel.model && modelSupportedProtocols(model).length > 0)),
    "platform-embedding": embeddingReady,
    // Connector 为可选集成；目录读取成功后允许全部关闭，失败仍由上方 Promise 拒绝。
    "platform-git": true,
    "platform-webhook": webhook.data.revision > 0,
  };
}

async function loadEmbeddingReadiness(): Promise<boolean> {
  const [embedding, embeddingKeys, knowledgeModels, embeddingOptions] = await Promise.all([
    getEmbeddingGateways(), getPlatformEmbeddingCredentials(), listPlatformKnowledgeModels(), getEmbeddingGatewayOptions(),
  ]);
  return knowledgeModels.some(selection => selection.type === "embedding" && selection.default && embedding.some(gateway => gateway.id === selection.gatewayId && (gateway.source !== "builtin" || embeddingOptions.builtin.available && embeddingOptions.builtin.gatewayId === gateway.id) && gateway.models.some(model => model.modelId === selection.gatewayModel && model.embeddingDimension > 0 && model.embeddingDimension === selection.parameters.embeddingDimension) && embeddingKeys.some(key => key.gatewayId === gateway.id && key.configured && !key.needsReauthorization)));
}

/** 初次进入要求当前服务健康；已完成向导的休眠环境由正常页面处理。 */
export function sandboxInitialized(environment: DevelopmentEnvironment | undefined): boolean {
  return agentEnvironmentState(environment, false, false) === "ready";
}

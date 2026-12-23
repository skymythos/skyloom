import type { DeveloperAgentCLIProfile, GatewayModel, ModelProtocol } from "./types";

export type RuntimeModel = Pick<GatewayModel, "protocol" | "supportedProtocols" | "contextWindowTokens" | "maxOutputTokens"> & { modelId: string };

/** 模型必须声明支持集合；缺失或空集合不提供 runtime 候选。 */
export function modelSupportedProtocols(model: Pick<GatewayModel, "protocol" | "supportedProtocols">): ModelProtocol[] {
  const protocols: ModelProtocol[] = ["anthropic-messages", "openai-responses", "openai-chat-completions"];
  return [...new Set(model.supportedProtocols ?? [])].filter(protocol => protocols.includes(protocol));
}

function protocolCompatibleModelRuntimes<T extends Pick<DeveloperAgentCLIProfile, "cliId" | "supportedProtocols">>(model: RuntimeModel, profiles: T[]): T[] {
  const protocols = modelSupportedProtocols(model);
  return profiles.filter((profile) => profile.supportedProtocols.some((protocol) => protocols.includes(protocol)));
}

export function compatibleModelRuntimes<T extends Pick<DeveloperAgentCLIProfile, "cliId" | "supportedProtocols"> & { requiresTokenCapacities: boolean }>(model: RuntimeModel, profiles: T[]): T[] {
  return protocolCompatibleModelRuntimes(model, profiles).filter((profile) => !profile.requiresTokenCapacities
    || Boolean(model.contextWindowTokens && model.maxOutputTokens));
}

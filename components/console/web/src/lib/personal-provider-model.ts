import { skybotModelProviders } from "./skybot-personal-models";

const personalGatewayIds = new Set<string>(skybotModelProviders.flatMap(provider => [...provider.keys]));

export function isPersonalProviderGateway(gatewayId: string | undefined): boolean {
  return gatewayId !== undefined && personalGatewayIds.has(gatewayId);
}

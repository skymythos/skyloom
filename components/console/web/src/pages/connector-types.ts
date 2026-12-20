import type { CustomConnector, CustomConnectorAuthorizationStatus, EnterpriseContentConnection, EnterpriseProviderStatus, GitConnector, MarketplaceAsset, UserGitCredentialStatus, UserLLMCredentialStatus, Capability } from "../lib/types";
import type { TrackerConnector } from "../api/generated/models";
import type { TrackerCredentialStatus } from "../api/generated/models";
import type { TrackerOAuthGrantStatus } from "../api/generated/models";
import { readMCPAssetContent } from "../lib/mcp-assets-api";

export function connectorMCPContent(asset: MarketplaceAsset) {
  return readMCPAssetContent(asset.draft?.content ?? asset.releases.find(release => release.version === asset.latestVersion)?.content ?? asset.releases.at(-1)?.content);
}

export type ConnectorStatus = "connected" | "disconnected" | "loading" | "unknown" | "reauthorize" | "ready" | "runtime";
type ConnectorSummary = { id: string; name: string; description: string; status: ConnectorStatus };
export type OrdinaryConnector = ConnectorSummary & (
  | { kind: "git"; site: GitConnector; credential?: UserGitCredentialStatus }
  | { kind: "model"; gatewayId: string; models: string[]; credential?: UserLLMCredentialStatus }
  | { kind: "enterprise"; provider: EnterpriseProviderStatus; connection?: EnterpriseContentConnection }
  | { kind: "tracker"; site: TrackerConnector; credential?: TrackerCredentialStatus; oauth?: TrackerOAuthGrantStatus }
  | { kind: "custom"; definition: CustomConnector; authorization?: CustomConnectorAuthorizationStatus }
);
export type MCPConnector = ConnectorSummary & (
  | { kind: "mcp"; asset: MarketplaceAsset }
  | { kind: "registry"; capability: Capability }
);
export type ConnectorEntry = OrdinaryConnector | MCPConnector;

export const connectorKeys = {
  git: (userId: string) => ["user", userId, "git-credentials"] as const,
  model: (userId: string, workspaceId = "") => workspaceId ? (["user", userId, "llm-credentials", workspaceId] as const) : (["user", userId, "llm-credentials"] as const),
  enterprise: (workspaceId: string, userId: string) => ["enterprise-connectors", workspaceId, userId] as const,
  tracker: (userId: string) => ["user", userId, "tracker-credentials"] as const,
  trackerSites: () => ["tracker-connectors", "available"] as const,
  trackerOAuth: (workspaceId: string, connectorId: string) => ["tracker-oauth-status", workspaceId, connectorId] as const,
  custom: (workspaceId: string, userId: string) => ["user", userId, workspaceId, "custom-connector-authorizations"] as const,
  mcpStatus: (workspaceId: string, assetId: string, version: string, environmentId: string, userId: string) => ["mcp-oauth-status", workspaceId, assetId, version, environmentId, userId] as const,
};

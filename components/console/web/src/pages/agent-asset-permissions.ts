import { canDeleteWorkspaceResource, canMaintainWorkspaceResource } from "../lib/access";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";

export function canDeleteAgentAsset(identity: AuthIdentity | undefined, asset: MarketplaceAsset) {
  if (asset.builtin || asset.status !== "active" || !identity?.userId) return false;
  return canDeleteWorkspaceResource(identity, asset.maintenanceWorkspaceId || asset.originWorkspaceId, asset.authorUserId);
}

export function canMaintainAgentAsset(identity: AuthIdentity | undefined, asset: MarketplaceAsset) {
  if (asset.builtin || asset.status !== "active" || !identity?.userId) return false;
  const workspaceId = asset.maintenanceWorkspaceId || asset.originWorkspaceId;
  return canMaintainWorkspaceResource(identity, workspaceId, asset.authorUserId);
}

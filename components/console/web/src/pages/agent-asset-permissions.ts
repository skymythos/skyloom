import { canDeleteByOwnership, hasWorkspacePermission } from "../lib/permissions";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";

export function canDeleteAgentAsset(identity: AuthIdentity | undefined, asset: MarketplaceAsset) {
  if (asset.builtin || asset.status !== "active" || !identity?.userId) return false;
  return canDeleteByOwnership(identity, asset.maintenanceWorkspaceId || asset.originWorkspaceId, "agent.employee:delete_any", "agent.employee:delete_own", asset.authorUserId).allowed;
}

export function canMaintainAgentAsset(identity: AuthIdentity | undefined, asset: MarketplaceAsset) {
  if (asset.builtin || asset.status !== "active" || !identity?.userId) return false;
  const workspaceId = asset.maintenanceWorkspaceId || asset.originWorkspaceId;
  return hasWorkspacePermission(identity, workspaceId, "agent.employee:write");
}

import type { Capability, CapabilityManifest, MarketplaceAsset } from "./types";

/** Marketplace Skill 以精确资产快照进入会话，旧 Registry Skill 继续使用自身版本。 */
export function marketplaceSkillCandidate(asset: MarketplaceAsset): Capability[] {
  if (asset.kind !== "skill" || asset.status !== "active" || asset.registryCapabilityId) return [];
  const release = asset.releases.find(row => row.version === asset.latestVersion);
  if (!release) return [];
  const content = release.content as { description?: string; size?: number } | undefined;
  const owner = asset.authorDisplayName ?? "";
  const manifest: CapabilityManifest = {
    apiVersion: "marketplace/v1", kind: "skill", name: asset.name, owner,
    version: release.version, raw: typeof content?.description === "string" ? `description: ${content.description}` : "",
  };
  return [{
    id: asset.id, scope: asset.scope === "workspace" ? "workspace_private" : asset.scope, workspaceId: asset.maintenanceWorkspaceId, kind: "skill", name: asset.name, displayName: asset.displayName, owner,
    ownerUserId: asset.authorUserId, tags: { latest: release.version }, tagRevision: asset.tagRevision,
    releases: [{ version: release.version, sha256: release.digest, manifest, manifestSha256: release.digest, size: content?.size ?? 0, publishedAt: release.publishedAt }],
  }];
}

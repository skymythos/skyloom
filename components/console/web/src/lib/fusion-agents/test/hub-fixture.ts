import type { MarketplaceAsset } from "../../types";
import { hubReleases } from "../hub-agents";

export const HUB_ASSET: MarketplaceAsset = {
  id: "hub-agent", kind: "agent", name: "engineer", displayName: "工程师", scope: "workspace", status: "active", authorUserId: "u1", maintainerUserIds: [], tagRevision: 1, revision: 1, createdAt: "2026-10-27T01:00:00Z", updatedAt: "2026-10-27T01:00:00Z", latestVersion: "1.0.0",
  releases: [{ id: "hub-release", assetId: "hub-agent", version: "1.0.0", scope: "workspace", digest: "a".repeat(64), notes: "", publishedBy: "u1", publishedAt: "2026-10-27T01:00:00Z", content: {
    agentKind: "fusion_managed_role", schemaVersion: "v1", name: "engineer", version: "1.0.0", description: "完成工程任务并验证结果", instructions: "先核对需求，再验证结果。", defaultModel: { gatewayId: "gw", model: "model-1" }, capabilityRefs: [],
  } }],
};
export const HUB_AGENT = hubReleases(HUB_ASSET)[0];

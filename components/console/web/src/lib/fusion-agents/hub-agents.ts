import type { MarketplaceAsset, MarketplaceAssetScope } from "../types";
import { getMarketplaceAsset, listMarketplaceAssets } from "../http-api";
import { readFusionManagedRole } from "../../pages/fusion-managed-role";
import type { AgentReference, HubAgent, FlowStep } from "./contract";

/** 解析保存后生成的运行快照。历史运行另由冻结的 Run 数据读取。 */
function agentSnapshots(asset: MarketplaceAsset): HubAgent[] {
  if (asset.status !== "active" || asset.kind !== "agent") return [];
  return asset.releases.flatMap((release) => {
    const role = readFusionManagedRole(release.content);
    const binding = role?.defaultModel;
    if (!role || !binding || role.capabilityRefs.some((ref) => !ref.assetId)) return [];
    const digest = release.digest.replace(/^sha256:/i, "");
    if (!/^[a-f0-9]{64}$/i.test(digest)) return [];
    return [{
      agentRef: { assetId: asset.id, releaseId: release.id, version: release.version, digest },
      name: asset.displayName || role.displayName || role.name, description: role.description,
      instructions: role.instructions, model: `${binding.gatewayId}::${binding.model}`,
      capabilities: role.capabilityRefs.map((ref) => `${ref.kind}/${ref.assetId}@${ref.version}`),
    }];
  });
}

/** 用户只选择资源；使用最新保存生成的可运行快照。 */
export function hubReleases(asset: MarketplaceAsset): HubAgent[] {
  const snapshots = agentSnapshots(asset);
  const latest = snapshots.find(agent => agent.agentRef.version === asset.latestVersion) ?? snapshots.at(-1);
  return latest ? [latest] : [];
}

export async function listHubAgents(workspaceId: string, scope: MarketplaceAssetScope): Promise<HubAgent[]> {
  return (await listMarketplaceAssets({ scope, workspaceId, kind: "agent" })).flatMap(hubReleases);
}

export async function getHubAgent(ref: AgentReference): Promise<HubAgent | null> {
  return ref.assetId ? hubReleases(await getMarketplaceAsset(ref.assetId))[0] ?? null : null;
}

/** Hub 的角色名称是只读摘要，不能覆盖任务节点的名称或任务正文。 */
export function agentStepFields(agent: HubAgent): Pick<FlowStep, "agentRef" | "agentName" | "model" | "capabilities"> {
  return { agentRef: agent.agentRef, agentName: agent.name, model: agent.model, capabilities: agent.capabilities };
}

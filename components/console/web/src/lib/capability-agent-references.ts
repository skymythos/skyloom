import { useCallback, useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { listMarketplaceAssets } from "./http-api";
import type { MarketplaceAsset } from "./types";
import { managedAgentAssetContent } from "../pages/fusion-managed-role";

export interface CapabilityReferenceTarget {
  kind: "mcp" | "skill";
  ids: string[];
  names: string[];
}

/** 筛选引用了指定 MCP / Skill 的活跃托管数字员工资产并按 id 去重。 */
export function matchReferencingAgents(
  agentAssets: readonly MarketplaceAsset[],
  target: CapabilityReferenceTarget,
): MarketplaceAsset[] {
  const idSet = new Set(target.ids.filter(Boolean));
  const nameSet = new Set(target.names.filter(Boolean));
  const matches: MarketplaceAsset[] = [];
  const seen = new Set<string>();

  for (const asset of agentAssets) {
    if (asset.kind !== "agent" || asset.status !== "active" || seen.has(asset.id)) continue;
    const role = managedAgentAssetContent(asset);
    if (!role) continue;
    const referenced = role.capabilityRefs.some((ref) => {
      if (ref.kind !== target.kind) return false;
      return ref.assetId ? idSet.has(ref.assetId) : nameSet.has(ref.name);
    });
    if (!referenced) continue;
    seen.add(asset.id);
    matches.push(asset);
  }
  return matches;
}

async function safeListAgentAssets(scope: "workspace" | "public", workspaceId?: string): Promise<MarketplaceAsset[]> {
  try {
    const result = await listMarketplaceAssets({ scope, kind: "agent", ...(workspaceId ? { workspaceId } : {}) });
    return Array.isArray(result) ? result : [];
  } catch {
    return [];
  }
}

/** 读取当前工作区可见的 Agent 资产，容错聚合以防止辅助引用查询阻塞主目录渲染。 */
export function useCapabilityAgentReferences(workspaceId: string) {
  const query = useQuery({
    queryKey: ["capability-agent-references", workspaceId],
    queryFn: async () => {
      const [workspaceAgents, publicAgents] = await Promise.all([
        workspaceId ? safeListAgentAssets("workspace", workspaceId) : Promise.resolve([]),
        safeListAgentAssets("public"),
      ]);
      const deduped = new Map<string, MarketplaceAsset>();
      for (const asset of [...workspaceAgents, ...publicAgents]) deduped.set(asset.id, asset);
      return [...deduped.values()];
    },
    retry: false,
    staleTime: 30_000,
  });

  const agentAssets = useMemo(() => query.data ?? [], [query.data]);
  const forCapability = useCallback(
    (target: CapabilityReferenceTarget) => matchReferencingAgents(agentAssets, target),
    [agentAssets],
  );

  return { agentAssets, forCapability, isLoading: query.isLoading };
}

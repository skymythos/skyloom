import { useEffect } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { getMarketplaceAsset } from "../lib/http-api";
import { personalMCPRequirement, personalMCPRequirements } from "../lib/personal-environment-requirements";
import { useMCPCatalog } from "./connector-catalog";
import type { MCPConnector } from "./connector-types";

export function usePersonalMCPRequirements(workspaceId: string, userId: string, mcpId: string) {
  const client = useQueryClient();
  const catalog = useMCPCatalog(workspaceId, userId);
  const selected = useQuery({ queryKey: ["marketplace-asset", mcpId, userId], queryFn: () => getMarketplaceAsset(mcpId), enabled: Boolean(mcpId && userId), retry: false });
  const assets = (catalog.data ?? []).flatMap(entry => entry.kind === "mcp" && (entry.asset.id !== mcpId || !selected.data) ? [entry.asset] : []);
  if (selected.data) assets.push(selected.data);
  useEffect(() => {
    if (!selected.data) return;
    const asset = selected.data;
    client.setQueryData<MCPConnector[]>(["connector-mcp-catalog", workspaceId, userId], current => current?.map(entry => entry.kind === "mcp" && entry.asset.id === asset.id ? { ...entry, asset, name: asset.displayName || asset.name } : entry));
  }, [client, selected.data, workspaceId, userId]);
  const groups = personalMCPRequirements(assets);
  const requirement = selected.data ? personalMCPRequirement(selected.data) : groups.find(group => group.id === mcpId);
  return { catalog, selected, groups, active: requirement?.variables.length ? requirement : undefined };
}

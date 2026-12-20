import { readMCPAssetContent } from "./mcp-assets-api";
import type { MCPParameterBindings, MCPValueBinding } from "./mcp-value-bindings";
import type { MarketplaceAsset } from "./types";

export interface PersonalMCPVariable { key: string; secret: boolean; locations: string[] }
export interface PersonalMCPRequirement { id: string; name: string; variables: PersonalMCPVariable[] }

export function personalEnvironmentPath(workspaceId: string, mcpId?: string) {
  const query = mcpId ? `?${new URLSearchParams({ mcp: mcpId })}` : "";
  return `/w/${encodeURIComponent(workspaceId)}/personal-environment${query}`;
}
export function personalMCPConnectorPath(workspaceId: string, mcpId: string) {
  return `/w/${encodeURIComponent(workspaceId)}/connectors?${new URLSearchParams({ connector: `mcp:${mcpId}` })}`;
}

/** 使用方来自当前结构化 envRef，固定值即使长得像变量也不产生关联。 */
export function personalMCPRequirement(asset: MarketplaceAsset): PersonalMCPRequirement | undefined {
  if (asset.kind !== "mcp" || asset.status !== "active") return undefined;
  const content = readMCPAssetContent(asset.draft?.content ?? asset.releases.find(release => release.version === asset.latestVersion)?.content ?? asset.releases.at(-1)?.content);
  if (!content) return undefined;
  const variables = new Map<string, PersonalMCPVariable>();
  const add = (binding: MCPValueBinding, location: string) => {
    if (binding.kind !== "envRef") return;
    const previous = variables.get(binding.key);
    variables.set(binding.key, { key: binding.key, secret: previous?.secret || binding.secret !== false, locations: [...(previous?.locations ?? []), location] });
  };
  for (const server of Object.values(content.mcpServers)) {
    for (const { binding, location } of requirementBindings(server.parameterBindings)) add(binding, location);
  }
  return { id: asset.id, name: asset.displayName || asset.name, variables: [...variables.values()].sort((left, right) => left.key.localeCompare(right.key)) };
}

function requirementBindings(bindings?: MCPParameterBindings) {
  const named = (values: Record<string, MCPValueBinding> | undefined, prefix: string) => Object.entries(values ?? {}).map(([name, binding]) => ({ binding, location: `${prefix} · ${name}` }));
  const args = bindings?.args?.map((binding, index) => ({ binding, location: `Arg · ${index + 1}` })) ?? [];
  return [...named(bindings?.headers, "Header"), ...named(bindings?.query, "Query"), ...named(bindings?.env, "Env"), ...args];
}

export function personalMCPRequirements(assets: MarketplaceAsset[]) {
  return [...new Map(assets.map(asset => [asset.id, asset])).values()].flatMap(asset => {
    const requirement = personalMCPRequirement(asset);
    return requirement?.variables.length ? [requirement] : [];
  });
}

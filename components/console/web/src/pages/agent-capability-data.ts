import { useQuery } from "@tanstack/react-query";
import { parseDocument } from "yaml";
import { useI18n } from "../components/use-i18n";
import { useCurrentIdentity } from "../lib/auth-api";
import { officialMCPDescription } from "../lib/builtin-mcp-descriptions";
import { listCapabilities, listMarketplaceAssets, listSkillDrafts } from "../lib/http-api";
import { isEmployeeInternalSkill, isEmployeeInternalSkillName } from "../lib/marketplace-catalog-helpers";
import type { Capability, CapabilityKind, MarketplaceAsset, MarketplaceAssetScope, SkillDraftSummaryView } from "../lib/types";
import { useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import { referenceFor, type FusionManagedCapabilityRef } from "./fusion-managed-role";

/** 选择器只消费已按当前用户授权的目录；原始引用随表单保存。 */
export interface AgentCapabilityOption {
  key: string;
  kind: CapabilityKind;
  scope: MarketplaceAssetScope;
  workspaceId?: string;
  name: string;
  displayName: string;
  description: string;
  owner: string;
  reference?: FusionManagedCapabilityRef;
  unavailableReason?: "unsupported" | "unavailable" | "draft" | "shadowed";
  personalParametersRequired?: boolean;
  builtin?: boolean;
  authType?: string;
  projectedAssetId?: string;
}

export function useAgentCapabilityCatalog(workspaceId: string) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  return useQuery({
    queryKey: ["agent-capability-catalog", workspaceId],
    queryFn: () => listAgentCapabilityCatalog(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
    select: (options) =>
      options.map((option) => {
        const owner = option.builtin
          ? t("catalog.marketplacePublisher.builtin")
          : resolveActor(option.owner) ?? option.owner;
        return option.kind === "mcp"
          ? { ...option, owner, description: officialMCPDescription(t, option.name, option.description, { builtin: option.builtin }) }
          : { ...option, owner };
      }),
  });
}

export async function listAgentCapabilityCatalog(workspaceId: string): Promise<AgentCapabilityOption[]> {
  const safe = <T,>(call: Promise<T[] | undefined> | undefined): Promise<T[]> =>
    call ? call.then(rows => rows ?? []) : Promise.resolve([]);
  const [skills, mcp, drafts, ...assets] = await Promise.all([
    typeof listCapabilities === "function" ? safe(listCapabilities({ workspaceId, kind: "skill" })) : Promise.resolve([]),
    typeof listCapabilities === "function" ? safe(listCapabilities({ workspaceId, kind: "mcp" })) : Promise.resolve([]),
    typeof listSkillDrafts === "function" ? safe(listSkillDrafts({ workspaceId })) : Promise.resolve([]),
    ...(["workspace", "public"] as const).flatMap(scope =>
      (["skill", "mcp"] as const).map(kind =>
        typeof listMarketplaceAssets === "function" ? safe(listMarketplaceAssets({ scope, workspaceId, kind })) : Promise.resolve([]),
      ),
    ),
  ]);
  return agentCapabilityOptions([...skills, ...mcp], assets.flat(), drafts);
}

/** 旧目录按服务端同名优先级处理；新资产始终携带精确 UUID。 */
export function agentCapabilityOptions(registry: Capability[], assets: MarketplaceAsset[], drafts: SkillDraftSummaryView[] = []): AgentCapabilityOption[] {
  const projectedIds = new Map(assets.filter(a => a.registryCapabilityId).map(a => [a.registryCapabilityId!, a.id]));
  const legacy = registry.filter(item => !isEmployeeInternalSkill(item)).map(item => capabilityOption(item, projectedIds.get(item.id)));
  const order = { workspace: 0, public: 1 };
  for (const option of legacy) {
    const shadowed = legacy.some(other => other.kind === option.kind && other.name === option.name && order[other.scope] < order[option.scope]);
    if (shadowed) { option.reference = undefined; option.unavailableReason = "shadowed"; }
  }
  const current = assets.filter(asset => !asset.registryCapabilityId && !(asset.kind === "skill" && isEmployeeInternalSkillName(asset.name))).map(assetOption);
  const missingDrafts = drafts.filter(draft => !isEmployeeInternalSkillName(draft.name) && !registry.some(item => item.id === draft.capabilityId)).map(draftOption);
  return [...current, ...legacy, ...missingDrafts];
}

function capabilityOption(capability: Capability, projectedAssetId?: string): AgentCapabilityOption {
  const releases = capability.releases.filter(release => !release.deprecatedAt && !release.yankedAt);
  const release = releases.find(item => item.version === capability.tags.latest) ?? releases[0];
  const support = release && legacyMCPSupport(capability, release.manifest.raw);
  return {
    key: capability.id, kind: capability.kind, scope: capability.scope === "workspace_private" ? "workspace" : capability.scope,
    workspaceId: capability.workspaceId, name: capability.name, displayName: capability.displayName || capability.name,
    description: capability.tags.description || capability.tags.summary || "", owner: capability.ownerDisplayName || capability.owner,
    personalParametersRequired: Boolean(support?.parameters), ...(projectedAssetId ? { projectedAssetId } : {}),
    ...(release && support?.supported ? { reference: referenceFor(capability, release) } : { unavailableReason: release ? "unsupported" : "draft" }),
  };
}

function legacyMCPSupport(capability: Capability, raw: string): { supported: boolean; parameters: boolean } {
  if (capability.kind === "skill") return { supported: true, parameters: false };
  try {
    const manifest = parseDocument(raw).toJS() as { spec?: { type?: string; url?: string; connectorSlots?: unknown[]; credentialHeaders?: Record<string, string> } };
    const spec = manifest.spec;
    const url = new URL(spec?.url ?? "");
    return { supported: spec?.type === "remote" && ["https:", "http:"].includes(url.protocol) && !url.username && !url.password, parameters: Boolean(spec?.connectorSlots?.length || Object.keys(spec?.credentialHeaders ?? {}).length) };
  } catch { return { supported: false, parameters: false }; }
}

function assetOption(asset: MarketplaceAsset): AgentCapabilityOption {
  const kind = asset.kind as CapabilityKind;
  const release = asset.releases.find(item => item.version === asset.latestVersion);
  const content = release?.content as { description?: string; mcpServers?: Record<string, { type?: string; url?: string; headers?: Record<string, string>; auth?: { type?: string }; allowedTools?: unknown[] }> } | undefined;
  const remote = content?.mcpServers ? Object.values(content.mcpServers) : [];
  const supported = kind === "skill" || remote.length === 1 && typeof remote[0].url === "string" && remote[0].type !== "builtin_mcp";
  const available = asset.status === "active" && release && supported;
  const authType = remote.find(server => typeof server.auth?.type === "string")?.auth?.type;
  return {
    key: `${kind}/${asset.id}`, kind, scope: asset.scope, workspaceId: asset.maintenanceWorkspaceId,
    name: asset.name, displayName: asset.displayName || asset.name, description: typeof content?.description === "string" ? content.description : "", owner: asset.builtin ? "builtin" : asset.authorDisplayName || asset.authorUserId, builtin: asset.builtin, authType,
    personalParametersRequired: remote.some(server => Object.values(server.headers ?? {}).some(value => /\{\{artifact\./.test(value))),
    ...(available ? { reference: { kind, assetId: asset.id, name: asset.name, version: release.version, digest: release.digest.startsWith("sha256:") ? release.digest : `sha256:${release.digest}` } } : { unavailableReason: !release ? "draft" : !supported ? "unsupported" : "unavailable" }),
  };
}

function draftOption(draft: SkillDraftSummaryView): AgentCapabilityOption {
  return { key: `draft/${draft.capabilityId}`, kind: "skill", scope: draft.scope === "workspace_private" ? "workspace" : draft.scope, workspaceId: draft.workspaceId, name: draft.name, displayName: draft.displayName || draft.name, description: "", owner: draft.ownerDisplayName || draft.owner, unavailableReason: "draft" };
}

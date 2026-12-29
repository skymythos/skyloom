import { isEmployeeAvatarPreset, type EmployeeAvatarPreset } from "../components/employee/employee-avatar-presets";
import type { CapabilityKind, MarketplaceAsset, ModelRef } from "../lib/types";
import { validAgentRoles, type BuiltinAgentRoleID } from "../lib/agent-roles";

const fusionManagedRoleKind = "fusion_managed_role" as const;

export interface FusionManagedCapabilityRef {
  toolPolicies?: Record<string, "allow" | "ask" | "deny">;
  credentialMode?: "workspace" | "obo" | "bot";
  kind: CapabilityKind;
  name: string;
  version: string;
  digest: string;
  assetId?: string;
}

export interface FusionManagedRole {
  agentKind: typeof fusionManagedRoleKind;
  schemaVersion: "v1";
  name: string;
  description: string;
  version: string;
  instructions: string;
  avatarPreset?: EmployeeAvatarPreset;
  displayName?: string;
  roles?: BuiltinAgentRoleID[];
  defaultModel?: ModelRef;
  capabilityRefs: FusionManagedCapabilityRef[];
  mcpToolPolicies?: Record<string, Record<string, "allow" | "ask" | "deny">>;
}

export function emptyFusionManagedRole(): FusionManagedRole {
  return {
    agentKind: fusionManagedRoleKind,
    schemaVersion: "v1",
    name: "",
    description: "",
    version: "1.0.0",
    instructions: "",
    roles: [],
    capabilityRefs: [],
  };
}

function validReferencePart(value: unknown): value is string {
  return typeof value === "string" && value.length > 0 && value.trim() === value;
}

function validModelReference(value: unknown): value is ModelRef {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const ref = value as Partial<ModelRef>;
  return validReferencePart(ref.gatewayId) && validReferencePart(ref.model);
}

export function readFusionManagedRole(value: unknown): FusionManagedRole | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) return undefined;
  const role = value as Partial<FusionManagedRole>;
  if (
    role.agentKind !== fusionManagedRoleKind
    || role.schemaVersion !== "v1"
    || typeof role.name !== "string"
    || typeof role.description !== "string"
    || typeof role.version !== "string"
    || typeof role.instructions !== "string"
  ) return undefined;
  if (role.displayName !== undefined && typeof role.displayName !== "string") return undefined;
  if (role.avatarPreset !== undefined && !isEmployeeAvatarPreset(role.avatarPreset)) return undefined;
  if (role.defaultModel !== undefined && !validModelReference(role.defaultModel)) return undefined;
  if ("agentBot" in role || "agentBotOptions" in role) return undefined;
  if (role.roles !== undefined && !validAgentRoles(role.roles)) return undefined;
  const capabilityRefs = role.capabilityRefs === undefined ? [] : role.capabilityRefs;
  if (
    !Array.isArray(capabilityRefs)
    || !capabilityRefs.every((ref) =>
      ref
      && (ref.kind === "skill" || ref.kind === "mcp")
      && typeof ref.name === "string"
      && typeof ref.version === "string"
      && typeof ref.digest === "string"
      && (ref.assetId === undefined || typeof ref.assetId === "string"),
    )
  ) return undefined;
  return { ...role, capabilityRefs } as FusionManagedRole;
}

/** 资源保存即生效；历史快照仅供已经绑定的运行与员工读取。 */
export function managedAgentAssetContent(asset: MarketplaceAsset): FusionManagedRole | undefined {
  const release = asset.releases.find(item => item.version === asset.latestVersion);
  return readFusionManagedRole(asset.draft?.content ?? release?.content);
}

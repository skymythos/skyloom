import { LocalizedError, formatTranslatedError } from "../lib/i18n-errors";
import type { Translator } from "../lib/i18n";
import type { Capability, CapabilityRelease } from "../lib/types";
import { parseAgentDefinition } from "../lib/agent-definition-format";
import {
  emptyFusionManagedRole,
  managedAgentAssetContent,
  readFusionManagedRole,
  type FusionManagedCapabilityRef,
  type FusionManagedRole,
} from "./fusion-managed-role-schema";

export {
  emptyFusionManagedRole,
  managedAgentAssetContent,
  readFusionManagedRole,
  type FusionManagedCapabilityRef,
  type FusionManagedRole,
};

export function fusionManagedRoleIssue(value: string): LocalizedError | undefined {
  let role: FusionManagedRole | undefined;
  try { role = readFusionManagedRole(parseAgentDefinition(value)); } catch { return new LocalizedError("catalog.fusionManagedRole.invalidManagedRoleYaml"); }
  if (!role) return new LocalizedError("catalog.fusionManagedRole.managedRolesMustUseTheFusionManagedRoleV1");
  for (const [field, key] of [[role.name, "agent.validation.name"], [role.version, "agent.validation.version"], [role.instructions, "agent.validation.instructions"]] as const) if (!field.trim() || field.trim() !== field) return new LocalizedError(key);
  if (role.displayName !== undefined && (!role.displayName.trim() || role.displayName.trim() !== role.displayName)) return new LocalizedError("agent.validation.name");
  if (!/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(role.version)) return new LocalizedError("catalog.fusionManagedRole.theManagedRoleVersionMustBeSemver");
  const seenAssets = new Set<string>();
  const seenNames = new Set<string>();
  for (const ref of role.capabilityRefs) {
    if (ref.assetId !== undefined && !/^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/.test(ref.assetId)) return new LocalizedError("catalog.fusionManagedRole.capabilityReferencesRequireANamePublishedSemverVersionAnd");
    if (!/^[a-z0-9](?:[a-z0-9._-]{0,126}[a-z0-9])?$/.test(ref.name) || !/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(ref.version) || !/^sha256:[a-f0-9]{64}$/i.test(ref.digest)) return new LocalizedError("catalog.fusionManagedRole.capabilityReferencesRequireANamePublishedSemverVersionAnd");
    if (ref.assetId) {
      if (seenAssets.has(ref.assetId)) return new LocalizedError("catalog.fusionManagedRole.duplicateCapabilityReference", { value0: ref.assetId });
      seenAssets.add(ref.assetId);
    }
    const nameKey = `${ref.kind}:${ref.name}`;
    if (seenNames.has(nameKey)) return new LocalizedError("catalog.fusionManagedRole.duplicateCapabilityReference", { value0: nameKey });
    if (!ref.assetId || ref.kind === "skill") seenNames.add(nameKey);
  }
  return undefined;
}

export function validateFusionManagedRole(t: Translator, value: string): string | undefined { const issue = fusionManagedRoleIssue(value); return issue ? formatTranslatedError(t, issue) : undefined; }

export function referenceFor(capability: Capability, release: CapabilityRelease): FusionManagedCapabilityRef {
  return { kind: capability.kind, name: capability.name, version: release.version, digest: release.sha256.startsWith("sha256:") ? release.sha256 : `sha256:${release.sha256}` };
}

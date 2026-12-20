import { emptyFusionManagedRole, readFusionManagedRole, type FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";

export function proposalCapabilityRefs(value: unknown): FusionManagedCapabilityRef[] | undefined {
  if (!Array.isArray(value)) return undefined;
  return readFusionManagedRole({ ...emptyFusionManagedRole(), capabilityRefs: value })?.capabilityRefs;
}

/** 自动建议只补充能力；用户已选的同名能力或版本继续由用户维护。 */
export function mergeEmployeeCapabilities(current: FusionManagedCapabilityRef[], suggested: FusionManagedCapabilityRef[]) {
  const merged = [...current];
  for (const ref of suggested) {
    if (!merged.some(item => item.kind === ref.kind && (item.name === ref.name || ref.assetId && item.assetId === ref.assetId))) merged.push(ref);
  }
  return merged;
}

import type { EmployeeConfiguration } from "../../api/generated/models";
import type { FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";

type Policies = NonNullable<EmployeeConfiguration["mcpToolPolicies"]>;

function bindingKey(ref: FusionManagedCapabilityRef) {
  return `mcp/${ref.assetId || ref.name}@${ref.version}`;
}

export function withToolPolicies(refs: FusionManagedCapabilityRef[], policies?: Policies) {
  return refs.map((ref) => {
    const rules = ref.kind === "mcp" && policies?.[bindingKey(ref)];
    return rules ? { ...ref, toolPolicies: rules } : ref;
  });
}

export function splitToolPolicies(refs: FusionManagedCapabilityRef[], previous?: Policies) {
  const policies: Policies = {};
  const capabilities = refs.map(({ toolPolicies, ...ref }) => {
    if (ref.kind === "mcp" && toolPolicies && Object.keys(toolPolicies).length) {
      policies[bindingKey(ref)] = toolPolicies;
    }
    return ref;
  });
  return { capabilities, ...(previous || Object.keys(policies).length ? { mcpToolPolicies: policies } : {}) };
}

export function readToolPolicies(raw: unknown): Policies | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const result: Policies = {};
  for (const [key, rules] of Object.entries(raw)) {
    if (!key.startsWith("mcp/") || !rules || typeof rules !== "object" || Array.isArray(rules)) continue;
    result[key] = Object.fromEntries(
      Object.entries(rules).filter(
        (entry): entry is [string, "allow" | "ask" | "deny"] => entry[1] === "allow" || entry[1] === "ask" || entry[1] === "deny",
      ),
    );
  }
  return result;
}

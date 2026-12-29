import type { Translator } from "../../lib/i18n";
import type { MarketplaceAssetScope } from "../../lib/types";
import type { AgentCapabilityOption } from "../../pages/agent-capability-data";
import type { FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";

type Kind = FusionManagedCapabilityRef["kind"];
export type CapabilityRefFormat = "automation" | "worknode";

export function capabilityReferenceKey(ref: FusionManagedCapabilityRef): string {
  return JSON.stringify([ref.kind, ref.name, ref.version, ref.digest, "assetId" in ref ? ref.assetId : undefined]);
}

export function sameCapabilityReference(a: FusionManagedCapabilityRef, b: FusionManagedCapabilityRef): boolean {
  if (capabilityReferenceKey(a) === capabilityReferenceKey(b)) return true;
  if (a.kind !== b.kind || a.version !== b.version) return false;
  if (a.assetId && b.assetId) {
    if (a.assetId !== b.assetId) return false;
    return !a.digest || !b.digest || a.digest === b.digest;
  }
  if (!a.assetId && !b.assetId && a.name === b.name) {
    return !a.digest || !b.digest || a.digest === b.digest;
  }
  return false;
}

export function resolveCapabilityOptionMatch(
  options: readonly AgentCapabilityOption[],
  ref: FusionManagedCapabilityRef,
): { option: AgentCapabilityOption; outdated: boolean } | undefined {
  for (const option of options) {
    if (option.reference && sameCapabilityReference(option.reference, ref)) {
      return { option, outdated: false };
    }
    if (option.availableReferences?.some((candidate) => sameCapabilityReference(candidate, ref))) {
      return { option, outdated: Boolean(option.reference && !sameCapabilityReference(option.reference, ref)) };
    }
  }
  return undefined;
}

export function scopeLabel(t: Translator, scope: "all" | MarketplaceAssetScope): string {
  const keys = { all: "agentCreate.scopeAll", workspace: "agentCreate.scopeTeam", public: "agentCreate.scopePublic" } as const;
  return t(keys[scope]);
}

export function formatCapabilityRefString(ref: FusionManagedCapabilityRef, format: CapabilityRefFormat): string {
  if (format === "automation") {
    return `${ref.kind}/${ref.assetId ?? ref.name}@${ref.version}`;
  }
  if (ref.kind === "mcp" && ref.assetId) {
    return `${ref.assetId}@${ref.version}`;
  }
  return `${ref.name}@${ref.version}`;
}

function parseFallbackRef(raw: string, fallbackKind: Kind, format: CapabilityRefFormat): FusionManagedCapabilityRef {
  if (format === "automation") {
    const slash = raw.indexOf("/");
    const kind = slash > 0 && (raw.slice(0, slash) === "skill" || raw.slice(0, slash) === "mcp")
      ? (raw.slice(0, slash) as Kind)
      : fallbackKind;
    const body = slash > 0 ? raw.slice(slash + 1) : raw;
    const at = body.lastIndexOf("@");
    const id = at > 0 ? body.slice(0, at) : body;
    const version = at > 0 ? body.slice(at + 1) : "0.0.0";
    return { kind, assetId: id, name: id, version, digest: `sha256:${"0".repeat(64)}` };
  }
  const at = raw.lastIndexOf("@");
  const id = at > 0 ? raw.slice(0, at) : raw;
  const version = at > 0 ? raw.slice(at + 1) : "latest";
  const isUuid = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/i.test(id);
  return { kind: fallbackKind, ...(fallbackKind === "mcp" && isUuid ? { assetId: id } : {}), name: id, version, digest: `sha256:${"0".repeat(64)}` };
}

export function stringRefsToCapabilityRefs(
  values: readonly string[] | undefined,
  kind: Kind,
  options: readonly AgentCapabilityOption[],
  format: CapabilityRefFormat,
): FusionManagedCapabilityRef[] {
  return (values ?? []).map((raw) => {
    for (const option of options) {
      if (option.kind !== kind) continue;
      const candidates = option.availableReferences?.length
        ? option.availableReferences
        : option.reference
          ? [option.reference]
          : [];
      for (const candidate of candidates) {
        if (format === "worknode" && kind === "mcp") {
          if (
            formatCapabilityRefString(candidate, "worknode") === raw ||
            `${option.name}@${candidate.version}` === raw ||
            `${candidate.assetId ?? option.name}@latest` === raw ||
            option.name === raw
          ) {
            return candidate;
          }
          continue;
        }
        if (formatCapabilityRefString(candidate, format) === raw) {
          return candidate;
        }
      }
    }
    return parseFallbackRef(raw, kind, format);
  });
}

export function capabilityRefsToStringRefs(refs: readonly FusionManagedCapabilityRef[], format: CapabilityRefFormat): string[] {
  return [...new Set(refs.map((ref) => formatCapabilityRefString(ref, format)))];
}

export type DirectCapabilityRef = FusionManagedCapabilityRef & { originalRef?: string; allowedTools?: string[] };

export function directCapabilityRefs(
  values: readonly string[],
  kind: Kind,
  options: readonly AgentCapabilityOption[],
  format: CapabilityRefFormat,
  allowed: Record<string, string[] | undefined> | undefined,
): DirectCapabilityRef[] {
  return stringRefsToCapabilityRefs(values, kind, options, format).map((reference, index) => ({
    ...reference,
    originalRef: values[index],
    ...(allowed?.[values[index]] !== undefined ? { allowedTools: allowed[values[index]] } : {}),
  }));
}

export function directCapabilityValues(refs: readonly DirectCapabilityRef[], format: CapabilityRefFormat) {
  const allowed: Record<string, string[]> = {};
  const strings = refs.map((ref) => {
    const raw = ref.originalRef ?? formatCapabilityRefString(ref, format);
    if (ref.kind === "mcp" && ref.allowedTools !== undefined) allowed[raw] = ref.allowedTools;
    return raw;
  });
  return { strings: [...new Set(strings)], allowed: Object.keys(allowed).length ? allowed : undefined };
}

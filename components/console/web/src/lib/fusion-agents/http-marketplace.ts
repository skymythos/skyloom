// 按 Agent 的固定能力引用读取配置要求，包括资源保存生成的内部快照。
import { getMarketplaceAsset } from "../http-api";
import { listArtifactEnvironmentTemplateReleases } from "../environment-config-api";
import { mcpPlaintextCredentialWarning, parseCapabilityRef } from "./capability-ref";
import type { Capability } from "./contract";

export type SettledCapabilities = {
  capabilities: Capability[];
  unavailableRefs: string[];
};

async function resolveOneCapability(
  workspaceId: string,
  raw: string,
  assets: Map<string, ReturnType<typeof getMarketplaceAsset>>,
): Promise<Capability> {
  const ref = parseCapabilityRef(raw);
  if (!ref) throw new Error(`Invalid capability reference: ${raw}`);
  if (!assets.has(ref.assetId)) assets.set(ref.assetId, getMarketplaceAsset(ref.assetId));
  const asset = await assets.get(ref.assetId)!;
  const release = asset.releases.find((r) => r.version === ref.version);
  if (asset.status !== "active" || (asset.kind as string) !== ref.kind || !release) throw new Error(`Capability release unavailable: ${raw}`);
  const capability: Capability = { id: raw, ref: raw, kind: ref.kind, version: ref.version, name: asset.displayName || asset.name, workspaceId };
  if (ref.kind === "mcp" && mcpPlaintextCredentialWarning(release.content)) capability.plaintextCredential = true;
  if (ref.kind !== "cli") {
    try {
      const releases = await listArtifactEnvironmentTemplateReleases({ artifactKind: ref.kind, artifactId: ref.assetId, artifactVersion: ref.version, workspaceId });
      const template = releases.find((r) => r.version === ref.version);
      if (template) capability.template = { platformKeys: template.platformKeys ?? [], ownKeys: template.ownKeys ?? [] };
    } catch (error) {
      const status = (error as { status?: unknown } | null | undefined)?.status;
      if (status !== 404) throw error;
    }
  }
  return capability;
}

function isUnavailableCapabilityError(reason: unknown): boolean {
  const status = (reason as { status?: unknown } | null | undefined)?.status;
  if (status === 404 || status === 403) return true;
  return reason instanceof Error
    && (reason.message.startsWith("Capability release unavailable:") || reason.message.startsWith("Invalid capability reference:"));
}

/** 能力来自 Agent 的固定引用；模板取相同的快照版本，与运行时一致。 */
export async function resolveCapabilities(workspaceId: string, refs: string[]): Promise<Capability[]> {
  const assets = new Map<string, ReturnType<typeof getMarketplaceAsset>>();
  return Promise.all([...new Set(refs)].map((raw) => resolveOneCapability(workspaceId, raw, assets)));
}

/** 容忍单个已保存能力被删除或无权限，将其归入 unavailableRefs，仍对网络/5xx 报错。 */
export async function resolveCapabilitiesSettled(workspaceId: string, refs: string[]): Promise<SettledCapabilities> {
  const unique = [...new Set(refs)];
  const assets = new Map<string, ReturnType<typeof getMarketplaceAsset>>();
  const settled = await Promise.allSettled(unique.map((raw) => resolveOneCapability(workspaceId, raw, assets)));
  const capabilities: Capability[] = [];
  const unavailableRefs: string[] = [];
  for (let i = 0; i < settled.length; i++) {
    const result = settled[i]!;
    if (result.status === "fulfilled") {
      capabilities.push(result.value);
      continue;
    }
    if (isUnavailableCapabilityError(result.reason)) {
      unavailableRefs.push(unique[i]!);
      continue;
    }
    throw result.reason;
  }
  return { capabilities, unavailableRefs };
}

import { capabilitySkillDraftPublish } from "../../api/generated/capability/capability";
import type { Capability, CapabilityScope, SkillDraftView } from "../types";

export type RawSkillDraft = {
  createdAt?: string;
  updatedAt?: string;
  updatedBy?: string;
  owner?: string;
  ownerDisplayName?: string;
  updatedByDisplayName?: string;
  ownerUserId?: string;
  workspaceId?: string;
  id: string;
  name: string;
  displayName: string;
  scope: CapabilityScope;
  revision: number;
  sourceKind: "platform" | "zip";
  files: Array<{ path: string; data: string; mode: number; mediaType?: string }>;
  validation?: { valid: boolean; version?: string; requiredSecrets?: string[]; errors?: string[]; warnings?: string[]; sha256?: string; size?: number };
};

export type RawSkillDraftSummary = {
  createdAt?: string;
  updatedBy?: string;
  updatedByDisplayName?: string;
  ownerDisplayName?: string;
  ownerUserId?: string;
  id: string;
  name: string;
  displayName: string;
  owner: string;
  scope: CapabilityScope;
  workspaceId?: string;
  revision: number;
  sourceKind: "platform" | "zip";
  updatedAt: string;
  unpublished?: boolean;
  validation?: { version?: string; requiredSecrets?: string[] };
};

export function mapSkillDraft(value: RawSkillDraft): SkillDraftView {
  return {
    createdAt: value.createdAt,
    updatedBy: value.updatedBy,
    updatedByDisplayName: value.updatedByDisplayName,
    updatedAt: value.updatedAt,
    capabilityId: value.id,
    name: value.name,
    displayName: value.displayName,
    owner: value.owner,
    ownerDisplayName: value.ownerDisplayName,
    scope: value.scope,
    workspaceId: value.workspaceId,
    ownerUserId: value.ownerUserId,
    revision: value.revision,
    source: { type: value.sourceKind },
    files: value.files.map((file) => {
      if (file.path.endsWith("/") || ((file.mode >>> 0) & 0x80000000) !== 0) {
        return { path: file.path.endsWith("/") ? file.path : `${file.path}/`, kind: "directory" as const, size: 0, executable: false };
      }
      const bytes = Uint8Array.from(atob(file.data || ""), (character) => character.charCodeAt(0));
      const text = !file.mediaType || file.mediaType.startsWith("text/");
      return {
        path: file.path,
        kind: text ? "text" : "binary",
        content: text ? new TextDecoder().decode(bytes) : undefined,
        size: bytes.length,
        executable: (file.mode & 0o111) !== 0,
      };
    }),
    validation: value.validation
      ? {
          valid: value.validation.valid,
          version: value.validation.version,
          requiredSecrets: value.validation.requiredSecrets,
          errors: value.validation.errors ?? [],
          warnings: value.validation.warnings ?? [],
          bundleSha256: value.validation.sha256,
          size: value.validation.size,
        }
      : undefined,
  };
}

export async function publishSkillDraft(input: {
  workspaceId: string;
  capabilityId: string;
  expectedRevision: number;
  version: string;
}): Promise<{ draft: SkillDraftView; capability: Capability }> {
  const data = (await capabilitySkillDraftPublish(input)).data as unknown as { draft: RawSkillDraft; capability: Capability };
  return { draft: mapSkillDraft(data.draft), capability: data.capability };
}

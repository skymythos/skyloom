import { stringify } from "yaml";
import { resourceDate } from "./resource-date";
import type { WorkNodeDefinition } from "./types";
import { specFromValues, valuesFromSpec, type WorkNodeValues } from "../pages/worknode-definition-form";
import { hasUnpublishedWorkNodeSpec } from "./workflow-resource-display";

export interface WorkNodeRelease extends WorkNodeValues {
  version: string;
  digest: string;
  publishedAt: string;
  notes: string;
}

export interface WorkNodeRecord {
  createdBy?: string;
  createdAt?: string;
  updatedBy?: string;
  workspaceId: string;
  id: string;
  name: string;
  draft?: WorkNodeValues;
  hasUnpublishedDraft: boolean;
  latest?: string;
  releases: WorkNodeRelease[];
  draftRevision: number;
  draftBaseVersion?: string;
  draftSuggestedVersion?: string;
  tagRevision: number;
  updatedAt: string;
  scope: "workspace_private" | "public";
}

export function workNodeRecordFromRPC(
  definition: WorkNodeDefinition,
  locale: string,
  fallbackWorkspaceId = "",
): WorkNodeRecord {
  const draft = definition.draft ? valuesFromSpec(definition.name, definition.draft.spec) : undefined;
  const releases = definition.releases.map((release) => ({
    ...valuesFromSpec(definition.name, release.spec),
    version: release.version,
    digest: release.digest,
    publishedAt: resourceDate(release.publishedAt, locale),
    notes: release.notes,
  }));
  const latest = definition.tags.latest;
  const latestRelease = releases.find((item) => item.version === latest) ?? releases[0];
  return {
    createdBy: definition.createdBy,
    createdAt: definition.createdAt,
    updatedBy: definition.updatedBy,
    workspaceId: definition.workspaceId || fallbackWorkspaceId,
    id: `${definition.workspaceId || fallbackWorkspaceId}:${definition.name}`,
    scope: definition.scope === "public" ? "public" : "workspace_private",
    name: definition.name,
    draft,
    hasUnpublishedDraft: hasUnpublishedWorkNodeSpec(draft, latestRelease),
    latest,
    releases,
    draftRevision: definition.draft?.revision ?? 0,
    draftBaseVersion: definition.draft?.baseVersion,
    draftSuggestedVersion: definition.draft?.suggestedVersion,
    tagRevision: definition.tagRevision,
    updatedAt: definition.updatedAt ?? definition.draft?.updatedAt ?? definition.releases[0]?.publishedAt ?? "",
  };
}

export function workNodeRecordYAML(
  name: string,
  values: WorkNodeValues | WorkNodeRelease,
  _scope?: "workspace_private" | "public",
): string {
  const { version: _v, digest: _d, publishedAt: _p, notes: _n, ...rawValues } = values as WorkNodeRelease;
  const spec = specFromValues(rawValues);
  return stringify(
    {
      apiVersion: "fusion.io/v1alpha1",
      kind: "WorkNode",
      metadata: { name },
      spec,
    },
    { lineWidth: 0 },
  );
}

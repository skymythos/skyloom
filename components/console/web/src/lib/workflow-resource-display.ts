import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { useI18n } from "../components/use-i18n";
import { specFromValues, type WorkNodeValues } from "../pages/worknode-definition-form";
import { selectedFlowRelease } from "./flow-registry-definition";
import type { FlowDefinitionView } from "./http-api";
import type { AuthIdentity } from "./types";
import type { WorkNodeRelease } from "./worknode-records";
import { listWorkspaceMemberDirectory } from "./workspace-access";

const AUTO_SNAPSHOT_VERSION_RE = /^0\.0\.0-save(?:d)?\./;
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function isAutoSavedSnapshotVersion(version?: string): boolean {
  return Boolean(version && AUTO_SNAPSHOT_VERSION_RE.test(version));
}

export function displayReleaseVersion(version?: string): string | undefined {
  const trimmed = version?.trim();
  if (!trimmed || isAutoSavedSnapshotVersion(trimmed)) return undefined;
  return trimmed;
}

export function snapshotShortDigest(version: string, digest?: string): string {
  const raw = (digest?.trim() || version.replace(AUTO_SNAPSHOT_VERSION_RE, "").replace(/^h/, "")).trim();
  return (raw || version).slice(0, 8);
}

function canonicalSpecJSON(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(canonicalSpecJSON).join(",")}]`;
  if (value && typeof value === "object") {
    const entries = Object.entries(value as Record<string, unknown>)
      .filter(([, item]) => item !== undefined)
      .sort(([a], [b]) => a.localeCompare(b));
    return `{${entries.map(([key, item]) => `${JSON.stringify(key)}:${canonicalSpecJSON(item)}`).join(",")}}`;
  }
  return JSON.stringify(value) ?? "null";
}

export function hasUnpublishedFlowDraft(definition: FlowDefinitionView): boolean {
  if (!definition.draft) return false;
  const latest = selectedFlowRelease(definition);
  if (!latest) return true;
  return canonicalSpecJSON(definition.draft.spec) !== canonicalSpecJSON(latest.spec);
}

export function hasUnpublishedWorkNodeSpec(draft?: WorkNodeValues, latestRelease?: WorkNodeRelease): boolean {
  if (!draft) return false;
  if (!latestRelease) return true;
  const { version: _v, digest: _d, publishedAt: _p, notes: _n, ...latestValues } = latestRelease;
  return canonicalSpecJSON(specFromValues(draft)) !== canonicalSpecJSON(specFromValues(latestValues));
}

export function useWorkspaceActorResolver(
  workspaceId: string,
  identity?: AuthIdentity,
): (actor?: string) => string | undefined {
  const { t } = useI18n();
  const directoryQuery = useQuery({
    queryKey: ["workspace-member-directory", workspaceId],
    queryFn: async () => {
      try {
        return (await listWorkspaceMemberDirectory(workspaceId)) ?? [];
      } catch {
        return [];
      }
    },
    enabled: Boolean(workspaceId && identity),
    staleTime: 60_000,
    retry: false,
  });

  const directoryNames = useMemo(() => {
    const map = new Map<string, string>();
    for (const member of directoryQuery.data ?? []) {
      const displayName = member.displayName?.trim();
      if (member.userId && displayName) map.set(member.userId, displayName);
    }
    return map;
  }, [directoryQuery.data]);

  return useMemo(
    () => (actor?: string) => {
      const value = actor?.trim();
      if (!value) return undefined;
      if (identity?.userId === value && identity.displayName?.trim()) return identity.displayName.trim();
      const matched = directoryNames.get(value);
      if (matched) return matched;
      if (UUID_RE.test(value)) return t("catalog.marketplacePublisher.unknownUser");
      return value;
    },
    [directoryNames, identity?.displayName, identity?.userId, t],
  );
}

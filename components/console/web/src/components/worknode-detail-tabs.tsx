import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { copyTextToClipboard } from "../lib/clipboard";
import { useCurrentIdentity } from "../lib/auth-api";
import { isAutoSavedSnapshotVersion, snapshotShortDigest, useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import type { FlowReferenceMatch } from "../lib/worknode-flow-references";
import type { WorkNodeRecord } from "../lib/worknode-records";
import { CATALOG_CARD_GRID_CLASS, FlowCatalogCard, toFlowCatalogRecord } from "./flow-catalog-card";
import { PageState } from "./product/page";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "./ui/table";
import { useI18n } from "./use-i18n";

export function WorkNodeReferencingFlowsPanel({
  workspaceId,
  matches,
  isLoading,
  isError,
  onRetry,
}: {
  workspaceId: string;
  matches: FlowReferenceMatch[];
  isLoading: boolean;
  isError: boolean;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);

  if (isLoading) {
    return (
      <div className="min-h-0 flex-1 overflow-y-auto py-5">
        <PageState kind="loading" size="compact" title={t("common.loading")} />
      </div>
    );
  }
  if (isError) {
    return (
      <div className="min-h-0 flex-1 overflow-y-auto py-5">
        <PageState
          kind="error"
          size="compact"
          title={t("feedback.loadFailed.title")}
          action={<Button variant="outline" size="sm" onClick={onRetry}>{t("common.retry")}</Button>}
        />
      </div>
    );
  }
  if (matches.length === 0) {
    return (
      <div className="min-h-0 flex-1 overflow-y-auto py-5">
        <PageState kind="empty" size="compact" title={t("workflow.worknodesPage.noVisibleReferences")} />
      </div>
    );
  }

  return (
    <div className="min-h-0 flex-1 overflow-y-auto py-5" aria-label={t("workflow.worknodesPage.referencingFlows")}>
      <p className="mb-4 text-xs text-muted-foreground">{t("workflow.worknodesPage.visibleReferencesHint")}</p>
      <div className="@container min-w-0">
        <div className={CATALOG_CARD_GRID_CLASS}>
          {matches.map((match) => {
            const flowWorkspaceId = match.definition.workspaceId || workspaceId;
            const search = flowWorkspaceId !== workspaceId
              ? `?${new URLSearchParams({ sourceWorkspaceId: flowWorkspaceId })}`
              : "";
            const matchedNodeIds = new Set(match.occurrences.flatMap((occurrence) => occurrence.nodeIds));
            const firstNodeId = [...matchedNodeIds][0];
            const nodeQuery = firstNodeId ? `${search ? "&" : "?"}node=${encodeURIComponent(firstNodeId)}` : "";
            const detailHref = `/w/${encodeURIComponent(workspaceId)}/flows/${encodeURIComponent(match.definition.name)}${search}${nodeQuery}`;
            return (
              <FlowCatalogCard
                key={`${flowWorkspaceId}:${match.definition.name}`}
                flow={toFlowCatalogRecord(match.definition, workspaceId)}
                currentWorkspaceId={workspaceId}
                detailHref={detailHref}
                resolveActor={resolveActor}
                matchedNodeIds={matchedNodeIds}
              />
            );
          })}
        </div>
      </div>
    </div>
  );
}

export function WorkNodeReleasesPanel({ selected }: { selected: WorkNodeRecord }) {
  const { t } = useI18n();
  const [copiedVersion, setCopiedVersion] = useState<string>();

  const copyPinnedReference = (version: string) => {
    const snippet = `- id: ${selected.name}\n  kind: template\n  template:\n    name: ${selected.name}\n    version: ${version}`;
    void copyTextToClipboard(snippet);
    setCopiedVersion(version);
    window.setTimeout(() => setCopiedVersion((current) => (current === version ? undefined : current)), 1800);
  };

  return (
    <div className="min-h-0 flex-1 overflow-y-auto py-5">
      {selected.hasUnpublishedDraft && (
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-warning bg-warning-soft px-4 py-2.5 text-xs text-warning">
          <span>
            {t("resourceLifecycle.unpublishedDraftBanner", {
              revision: selected.draftRevision,
              version: selected.draftSuggestedVersion || "—",
            })}
          </span>
        </div>
      )}

      {selected.releases.length === 0 ? (
        <PageState kind="empty" size="compact" title={t("resourceLifecycle.noReleasesYet")} />
      ) : (
        <Table aria-label={t("resourceLifecycle.releasesTab")} className="min-w-160 table-fixed text-xs">
          <TableHeader>
            <TableRow>
              <TableHead className="w-36">{t("workflow.flowsPage.version")}</TableHead>
              <TableHead className="w-36">{t("resourceLifecycle.releaseDigestColumn")}</TableHead>
              <TableHead>{t("resourceLifecycle.releaseNotesColumn")}</TableHead>
              <TableHead className="w-40">{t("resourceLifecycle.publishedAtColumn")}</TableHead>
              <TableHead className="w-40 text-right">{t("cowork.agentCoworkPage.actions")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {selected.releases.map((release) => (
              <TableRow key={release.version}>
                <TableCell className="font-mono font-semibold text-foreground">
                  <span className="inline-flex items-center gap-2">
                    <span>
                      {isAutoSavedSnapshotVersion(release.version)
                        ? t("resourceLifecycle.snapshotVersionLabel", { digest: snapshotShortDigest(release.version, release.digest) })
                        : t("taskQueue.version", { version: release.version })}
                    </span>
                    {selected.latest === release.version && (
                      <Badge tone="success">{t("resourceLifecycle.latestReleaseBadge")}</Badge>
                    )}
                  </span>
                </TableCell>
                <TableCell className="font-mono text-muted-foreground">
                  {release.digest ? release.digest.slice(0, 12) : "—"}
                </TableCell>
                <TableCell className="whitespace-normal text-muted-foreground">
                  {release.notes || "—"}
                </TableCell>
                <TableCell className="text-muted-foreground">{release.publishedAt}</TableCell>
                <TableCell className="text-right">
                  <TableActions>
                    <TableActionButton
                      onClick={() => copyPinnedReference(release.version)}
                    >
                      {copiedVersion === release.version ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
                      {t(
                        copiedVersion === release.version
                          ? "resourceLifecycle.copiedValue"
                          : "resourceLifecycle.copyPinnedReference",
                      )}
                    </TableActionButton>
                  </TableActions>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </div>
  );
}

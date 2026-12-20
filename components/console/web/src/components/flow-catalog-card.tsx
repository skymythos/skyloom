import { ArrowRight, ArrowUpRight, Copy, GitBranch, MoreHorizontal, Pencil, Play, Trash2 } from "lucide-react";
import { Link } from "react-router-dom";
import type { FlowDefinitionView, FlowWorkNodeDefinition } from "../lib/http-api";
import { selectedFlowRelease } from "../lib/flow-registry-definition";
import { resourceDate } from "../lib/resource-date";
import { taskFlowSelectionState } from "../lib/task-request-navigation";
import { cn } from "../lib/utils";
import { displayReleaseVersion, hasUnpublishedFlowDraft } from "../lib/workflow-resource-display";
import {
  ResourceCardBadges,
  ResourceCardBody,
  ResourceCardDescription,
  ResourceCardFooter,
  ResourceCardTitleRow,
  ResourceCatalogCard,
} from "./resource-catalog-card";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./ui/dropdown-menu";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";
import { useI18n } from "./use-i18n";

export const CATALOG_CARD_GRID_CLASS =
  "grid gap-4 grid-cols-[repeat(auto-fill,minmax(min(100%,max(20.75rem,calc((100%-3rem)/4))),1fr))]";

export type FlowCatalogRecord = {
  workspaceId: string;
  id: string;
  name: string;
  worknodes: number;
  utime: string;
  description: string;
  definition: FlowDefinitionView;
  registry: { draftRevision?: number; tagRevision: number };
};

export function toFlowCatalogRecord(definition: FlowDefinitionView, fallbackWorkspaceId: string): FlowCatalogRecord {
  const release = selectedFlowRelease(definition);
  const spec = definition.draft?.spec ?? release?.spec;
  return {
    workspaceId: definition.workspaceId || fallbackWorkspaceId,
    id: definition.name,
    name: spec?.title ?? definition.name,
    worknodes: spec?.worknodes.length ?? 0,
    utime: definition.updatedAt ?? definition.draft?.updatedAt ?? release?.publishedAt ?? "—",
    description: spec?.description ?? "",
    definition,
    registry: { draftRevision: definition.draft?.revision, tagRevision: definition.tagRevision },
  };
}

function appendNodeQuery(href: string, nodeId: string): string {
  const separator = href.includes("?") ? "&" : "?";
  return `${href}${separator}node=${encodeURIComponent(nodeId)}`;
}

export function FlowCatalogCard({
  flow,
  currentWorkspaceId,
  marketplaceContext = false,
  detailHref,
  editHref,
  canManage = false,
  canDelete = false,
  resolveActor,
  onCopy,
  onDelete,
  matchedNodeIds,
}: {
  flow: FlowCatalogRecord;
  currentWorkspaceId: string;
  marketplaceContext?: boolean;
  detailHref: string;
  editHref?: string;
  canManage?: boolean;
  canDelete?: boolean;
  resolveActor?: (actor?: string) => string | undefined;
  onCopy?: () => void;
  onDelete?: () => void;
  matchedNodeIds?: ReadonlySet<string>;
}) {
  const { t, locale } = useI18n();
  const latestRelease = selectedFlowRelease(flow.definition);
  const displayVersion = displayReleaseVersion(latestRelease?.version);
  const showDraftBadge = hasUnpublishedFlowDraft(flow.definition);
  const rawActor = flow.definition.updatedBy || flow.definition.createdBy;
  const actor = resolveActor ? resolveActor(rawActor) : rawActor;
  const spec = flow.definition.draft?.spec ?? latestRelease?.spec;
  const stages = spec?.worknodes ?? [];
  const visibleStages = stages.slice(0, 4);
  const remainingCount = Math.max(0, stages.length - visibleStages.length);
  const referenceMode = Boolean(matchedNodeIds);
  const hasMenuActions = Boolean(canManage && (editHref || onCopy || onDelete));

  return (
    <ResourceCatalogCard aria-label={flow.name} data-slot="flow-catalog-card">
      <ResourceCardTitleRow
        kind="flow"
        title={flow.name}
        href={detailHref}
        linkAriaLabel={t("workflow.flowsPage.viewValueDetailsByName", { value1: flow.name })}
      />

      <ResourceCardBadges>
        <Badge tone={flow.definition.scope === "public" ? "info" : "default"}>
          {t(flow.definition.scope === "public" ? "template.lifecycle.public" : "template.lifecycle.workspace")}
        </Badge>
        {displayVersion && (
          <Badge tone="muted" className="max-w-36 truncate">
            {t("taskQueue.version", { version: displayVersion })}
          </Badge>
        )}
        {showDraftBadge && <Badge tone="warning">{t("workflow.flowsPage.draft")}</Badge>}
        <Badge tone="muted">{t("resourceLifecycle.nodeCountPill", { count: flow.worknodes })}</Badge>
      </ResourceCardBadges>

      <ResourceCardBody>
        <ResourceCardDescription>
          {flow.description || t("workflow.flowsPage.valueWorknodes", { value1: flow.worknodes, count: Number(flow.worknodes) })}
        </ResourceCardDescription>
        <FlowPipelineStrip
          stages={visibleStages}
          remainingCount={remainingCount}
          detailHref={detailHref}
          matchedNodeIds={matchedNodeIds}
        />
      </ResourceCardBody>

      <ResourceCardFooter
        meta={
          <>
            <code className="max-w-36 truncate font-mono text-muted-foreground" title={flow.id}>
              {flow.id}
            </code>
            {actor && (
              <>
                <span aria-hidden="true">·</span>
                <span className="max-w-28 truncate" title={actor}>{actor}</span>
              </>
            )}
            <span aria-hidden="true">·</span>
            <span className="shrink-0">{resourceDate(flow.utime, locale)}</span>
          </>
        }
        actions={
          <>
            {referenceMode ? (
              <Button asChild size="xs" variant="outline">
                <Link to={detailHref}>
                  {t("resourceLifecycle.openInFlow")}
                  <ArrowUpRight className="size-3" aria-hidden="true" />
                </Link>
              </Button>
            ) : (
              <>
                {!marketplaceContext && latestRelease && (
                  <Button asChild size="xs" variant="outline">
                    <Link
                      to={`/w/${encodeURIComponent(currentWorkspaceId)}/tasks/new?flowId=${encodeURIComponent(flow.id)}`}
                      state={taskFlowSelectionState(currentWorkspaceId, flow.id)}
                    >
                      <Play className="size-3" aria-hidden="true" />
                      {t("resourceLifecycle.runTask")}
                    </Link>
                  </Button>
                )}
                {hasMenuActions && (
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon"
                        className="size-7 shrink-0"
                        aria-label={t("environment.developmentEnvironmentsPage.moreActionsForValue", { value1: flow.name })}
                      >
                        <MoreHorizontal size={15} aria-hidden="true" />
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      {editHref && (
                        <DropdownMenuItem asChild>
                          <Link
                            aria-label={t("environment.environmentManagementPage.editValue", { value1: flow.name })}
                            to={editHref}
                          >
                            <Pencil className="size-3.5" aria-hidden="true" />
                            {t("environment.environmentManagementPage.edit")}
                          </Link>
                        </DropdownMenuItem>
                      )}
                      {onCopy && (
                        <DropdownMenuItem onSelect={onCopy}>
                          <Copy className="size-3.5" aria-hidden="true" />
                          {t("template.lifecycle.copy")}
                        </DropdownMenuItem>
                      )}
                      {onDelete && (editHref || onCopy) && <DropdownMenuSeparator />}
                      {onDelete && (
                        canDelete ? (
                          <DropdownMenuItem
                            variant="destructive"
                            aria-label={t("workflow.flowsPage.deleteFlow", { name: flow.name })}
                            onSelect={onDelete}
                          >
                            <Trash2 className="size-3.5" aria-hidden="true" />
                            {t("workflow.detail.delete")}
                          </DropdownMenuItem>
                        ) : (
                          <TooltipProvider>
                            <Tooltip>
                              <TooltipTrigger asChild>
                                <DropdownMenuItem
                                  variant="destructive"
                                  aria-disabled="true"
                                  aria-label={t("workflow.flowsPage.deleteFlow", { name: flow.name })}
                                  className="opacity-50"
                                  onSelect={(event) => event.preventDefault()}
                                >
                                  <Trash2 className="size-3.5" aria-hidden="true" />
                                  {t("workflow.detail.delete")}
                                </DropdownMenuItem>
                              </TooltipTrigger>
                              <TooltipContent>
                                {t(
                                  flow.definition.createdBy
                                    ? "resourceLifecycle.deletePermission"
                                    : "resourceLifecycle.unknownCreatorDeletePermission",
                                )}
                              </TooltipContent>
                            </Tooltip>
                          </TooltipProvider>
                        )
                      )}
                    </DropdownMenuContent>
                  </DropdownMenu>
                )}
              </>
            )}
          </>
        }
      />
    </ResourceCatalogCard>
  );
}

function FlowPipelineStrip({
  stages,
  remainingCount,
  detailHref,
  matchedNodeIds,
}: {
  stages: FlowWorkNodeDefinition[];
  remainingCount: number;
  detailHref: string;
  matchedNodeIds?: ReadonlySet<string>;
}) {
  const { t } = useI18n();
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1">
      {stages.length === 0 ? (
        <span className="inline-flex items-center gap-1.5 text-2xs text-muted-foreground">
          <GitBranch className="size-3" aria-hidden="true" />
          {t("resourceLifecycle.noPipelineStages")}
        </span>
      ) : (
        <>
          {stages.map((stage, index) => {
            const matched = Boolean(matchedNodeIds?.has(stage.id));
            const referenced = Boolean(stage.template);
            return (
              <span key={stage.id} className="inline-flex min-w-0 items-center gap-1">
                {index > 0 && <ArrowRight className="size-3 shrink-0 text-muted-foreground" aria-hidden="true" />}
                <Link
                  to={appendNodeQuery(detailHref, stage.id)}
                  title={`${stage.title || stage.id} (#${stage.id})`}
                  className={cn(
                    "inline-flex max-w-28 items-center gap-1 rounded-sm border px-1.5 py-0.5 text-2xs transition-colors outline-none focus-visible:ring-3 focus-visible:ring-focus-soft",
                    matched
                      ? "border-console-action bg-accent-soft font-semibold text-console-action"
                      : referenced
                        ? "border-info/30 bg-info-soft/40 text-info hover:border-info"
                        : "border-border bg-surface-subtle text-console-secondary hover:border-border-strong hover:text-foreground",
                  )}
                >
                  <span className="truncate">{stage.title || stage.id}</span>
                </Link>
              </span>
            );
          })}
          {remainingCount > 0 && (
            <span className="rounded-sm bg-muted px-1.5 py-0.5 text-2xs text-muted-foreground">
              {t("resourceLifecycle.moreStagesCount", { count: remainingCount })}
            </span>
          )}
        </>
      )}
    </div>
  );
}

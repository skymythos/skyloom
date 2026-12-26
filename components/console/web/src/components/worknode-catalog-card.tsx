import { useQuery } from "@tanstack/react-query";
import { Bot, Eye, GitFork, MoreHorizontal, Pencil, ShieldCheck, Timer, Trash2 } from "lucide-react";
import { Link } from "react-router-dom";
import { getEmployeeWorkNodeDefinition } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { resourceDate } from "../lib/resource-date";
import type { WorkNodeDefinition } from "../lib/types";
import { displayReleaseVersion } from "../lib/workflow-resource-display";
import type { WorkNodeRecord } from "../lib/worknode-records";
import { ResourceAudit } from "./resource-audit";
import {
  ResourceCardBadges,
  ResourceCardBody,
  ResourceCardDescription,
  ResourceCardFooter,
  ResourceCardTitleRow,
  ResourceCatalogCard,
} from "./resource-catalog-card";
import { ResourceDeleteAction } from "./resource-delete-action";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./ui/dropdown-menu";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "./ui/table";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";
import { useI18n } from "./use-i18n";
import { WorkNodeFlowReferences } from "./worknode-flow-references";

export function WorkNodeCatalogCard({
  workspaceId,
  item,
  referenceCount,
  detailHref,
  canManage,
  canDelete,
  resolveActor,
  employeeCanResolve,
  fallbackEmployeePurpose,
  onDelete,
}: {
  workspaceId: string;
  item: WorkNodeRecord;
  referenceCount: number;
  detailHref: string;
  canManage: boolean;
  canDelete: boolean;
  resolveActor?: (actor?: string) => string | undefined;
  employeeCanResolve?: boolean;
  fallbackEmployeePurpose?: string;
  onDelete: () => void;
}) {
  const { t, locale } = useI18n();
  const spec = item.draft ?? item.releases[0];
  const title = spec?.title || item.name;
  const employeeId = spec?.employee?.id;
  const identity = useCurrentIdentity();
  const employee = useQuery({
    queryKey: ["worknode-employee-definition", identity.data?.userId, workspaceId, employeeId],
    queryFn: () => getEmployeeWorkNodeDefinition(workspaceId, employeeId!),
    enabled: Boolean(employeeId && !spec?.prompt && identity.data && (employeeCanResolve ?? true)),
    retry: false,
  });
  const purpose = spec?.prompt || employee.data?.spec.prompt || fallbackEmployeePurpose || t("workflow.worknodesPage.noPurposeProvided");
  const displayVersion = displayReleaseVersion(item.latest);
  const rawActor = item.updatedBy || item.createdBy;
  const actor = resolveActor ? resolveActor(rawActor) : rawActor;
  const flowsTabHref = `${detailHref}${detailHref.includes("?") ? "&" : "?"}tab=flows`;
  const editHref = `${detailHref}${detailHref.includes("?") ? "&" : "?"}mode=edit`;

  return (
    <ResourceCatalogCard aria-label={title} data-slot="worknode-catalog-card">
      <ResourceCardTitleRow
        kind="worknode"
        title={title}
        href={detailHref}
        linkAriaLabel={t("workflow.flowsPage.viewValueDetails", { value1: title })}
      />

      <ResourceCardBadges>
        <Badge tone={item.scope === "public" ? "info" : "default"}>
          {t(item.scope === "public" ? "template.lifecycle.public" : "template.lifecycle.workspace")}
        </Badge>
        {displayVersion && (
          <Badge tone="muted" className="max-w-36 truncate">
            {t("taskQueue.version", { version: displayVersion })}
          </Badge>
        )}
        {item.hasUnpublishedDraft && <Badge tone="warning">{t("workflow.flowsPage.draft")}</Badge>}
      </ResourceCardBadges>

      <ResourceCardBody>
        <ResourceCardDescription>{purpose}</ResourceCardDescription>
        <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 text-2xs text-muted-foreground">
          <span className="inline-flex min-w-0 items-center gap-1.5 font-medium text-console-secondary">
            <Bot className="size-3 shrink-0 text-muted-foreground" aria-hidden="true" />
            <span className="truncate">
              {employeeId
                ? employee.data?.displayName || employeeId
                : spec?.agentRuntime || t("resourceLifecycle.nodeNotSelectedEmployee")}
            </span>
          </span>
          {spec?.unitGate && (
            <span className="inline-flex shrink-0 items-center gap-1">
              <ShieldCheck className="size-3 text-muted-foreground" aria-hidden="true" />
              <code className="font-mono">{spec.unitGate}</code>
            </span>
          )}
          {spec?.timeout && (
            <span className="inline-flex shrink-0 items-center gap-1">
              <Timer className="size-3 text-muted-foreground" aria-hidden="true" />
              <span>{spec.timeout}</span>
            </span>
          )}
        </div>
      </ResourceCardBody>

      <ResourceCardFooter
        meta={
          <>
            <code className="max-w-36 truncate font-mono text-muted-foreground" title={item.name}>
              {item.name}
            </code>
            {actor && (
              <>
                <span aria-hidden="true">·</span>
                <span className="max-w-28 truncate" title={actor}>{actor}</span>
              </>
            )}
            <span aria-hidden="true">·</span>
            <span className="shrink-0">{resourceDate(item.updatedAt, locale)}</span>
          </>
        }
        actions={
          <>
            <Button asChild variant="outline" size="xs" className="shrink-0">
              <Link to={flowsTabHref}>
                <GitFork className="size-3" aria-hidden="true" />
                {referenceCount > 0
                  ? t("resourceLifecycle.referencedByFlowsCount", { count: referenceCount })
                  : t("resourceLifecycle.unreferencedNode")}
              </Link>
            </Button>
            {canManage && (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    className="size-7 shrink-0"
                    aria-label={t("environment.developmentEnvironmentsPage.moreActionsForValue", { value1: title })}
                  >
                    <MoreHorizontal size={15} aria-hidden="true" />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem asChild>
                    <Link aria-label={t("environment.environmentManagementPage.editValue", { value1: title })} to={editHref}>
                      <Pencil className="size-3.5" aria-hidden="true" />
                      {t("environment.environmentManagementPage.edit")}
                    </Link>
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  {canDelete ? (
                    <DropdownMenuItem
                      variant="destructive"
                      aria-label={t("workflow.worknodesPage.deleteWorknodeValue", { value1: title })}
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
                            aria-label={t("workflow.worknodesPage.deleteWorknodeValue", { value1: title })}
                            className="opacity-50"
                            onSelect={(event) => event.preventDefault()}
                          >
                            <Trash2 className="size-3.5" aria-hidden="true" />
                            {t("workflow.detail.delete")}
                          </DropdownMenuItem>
                        </TooltipTrigger>
                        <TooltipContent>
                          {t(
                            item.createdBy
                              ? "resourceLifecycle.deletePermission"
                              : "resourceLifecycle.unknownCreatorDeletePermission",
                          )}
                        </TooltipContent>
                      </Tooltip>
                    </TooltipProvider>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </>
        }
      />
    </ResourceCatalogCard>
  );
}

/** WorkNode 定义表格：保留给列表切换视图。 */
export function WorkNodeTable({
  workspaceId,
  definitions,
  items,
  canManage,
  canDelete,
  resolveActor,
  detailHref,
  onDelete,
}: {
  workspaceId: string;
  definitions: WorkNodeDefinition[];
  items: WorkNodeRecord[];
  canManage: (item: WorkNodeRecord) => boolean;
  canDelete: (item: WorkNodeRecord) => boolean;
  resolveActor?: (actor?: string) => string | undefined;
  detailHref: (name: string, sourceWorkspaceId?: string) => string;
  onDelete: (item: WorkNodeRecord) => void;
}) {
  const { t, locale } = useI18n();
  return (
    <Table aria-label={t("workflow.worknodesPage.worknodeDefinition")} className="min-w-224 table-fixed text-xs">
      <TableHeader>
        <TableRow>
          <TableHead>{t("workflow.flowsPage.nameAndPurpose")}</TableHead>
          <TableHead className="w-24">{t("workflow.flowsPage.scope")}</TableHead>
          <TableHead className="w-44">{t("resourceLifecycle.audit")}</TableHead>
          <TableHead className="w-28">{t("workflow.flowsPage.updated")}</TableHead>
          <TableHead className="w-56 text-right">{t("cowork.agentCoworkPage.actions")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => {
          const href = detailHref(item.name, item.workspaceId);
          const title = item.draft?.title ?? item.releases[0]?.title ?? item.name;
          const purpose = item.draft?.prompt ?? item.releases[0]?.prompt ?? "";
          return (
            <TableRow key={item.id}>
              <TableCell className="whitespace-normal">
                <Link className="block min-w-0 break-words font-semibold text-foreground hover:underline" to={href}>
                  {title}
                </Link>
                <p className="mt-1 line-clamp-1 max-w-xl text-muted-foreground">
                  {purpose || t("workflow.worknodesPage.noPurposeProvided")}
                </p>
                <code className="block break-all text-xs text-muted-foreground">{item.name}</code>
                <div className="mt-1">
                  <WorkNodeFlowReferences
                    workspaceId={workspaceId}
                    name={item.name}
                    sourceWorkspaceId={item.workspaceId}
                    definitions={definitions}
                  />
                </div>
              </TableCell>
              <TableCell className="text-muted-foreground">
                {t(item.scope === "public" ? "template.lifecycle.public" : "template.lifecycle.workspace")}
              </TableCell>
              <TableCell>
                <ResourceAudit
                  variant="list"
                  createdBy={resolveActor ? resolveActor(item.createdBy) : item.createdBy}
                  updatedBy={resolveActor ? resolveActor(item.updatedBy) : item.updatedBy}
                />
              </TableCell>
              <TableCell className="text-muted-foreground">{resourceDate(item.updatedAt, locale)}</TableCell>
              <TableCell className="text-right">
                <TableActions>
                  <TableActionButton asChild>
                    <Link aria-label={t("workflow.flowsPage.viewValueDetails", { value1: title })} to={href}>
                      <Eye aria-hidden="true" />
                      {t("workflow.flowsPage.details")}
                    </Link>
                  </TableActionButton>
                  {canManage(item) && (
                    <>
                      <TableActionButton asChild>
                        <Link
                          aria-label={t("environment.environmentManagementPage.editValue", { value1: title })}
                          to={`${href}${href.includes("?") ? "&" : "?"}mode=edit`}
                        >
                          <Pencil aria-hidden="true" />
                          {t("environment.environmentManagementPage.edit")}
                        </Link>
                      </TableActionButton>
                      <ResourceDeleteAction
                        allowed={canDelete(item)}
                        creatorKnown={Boolean(item.createdBy)}
                        label={t("workflow.worknodesPage.deleteWorknodeValue", { value1: title })}
                        onDelete={() => onDelete(item)}
                      />
                    </>
                  )}
                </TableActions>
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

import { formatTranslatedError } from "../lib/i18n-errors";
import type { Translator } from "../lib/i18n";
import { useI18n } from "../components/use-i18n";
import { useRef, useState, type ReactNode, type RefObject } from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Eye, MoreHorizontal, Pencil, Trash2 } from "lucide-react";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { ResourceActionLink, ResourceActions } from "../components/resource-actions";
import { deleteMarketplaceAssetDraft } from "../lib/http-api";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { readFusionManagedRole } from "./fusion-managed-role";
import { canDeleteAgentAsset, canMaintainAgentAsset } from "./agent-asset-permissions";
import { cn } from "../lib/utils";
import { employeeListKeys, listNavigationState, listReturnSearch } from "../lib/list-navigation";
import { employeeMarketPath } from "../lib/employee-market-location";

export function AgentAssetManagement({ asset, identity, workspaceId, onSaved, compact = false, detail = false, menuActions, inline = false, fallbackFocusRef, onEdit, editLabel }: { onEdit?: () => void; editLabel?: string; inline?: boolean; fallbackFocusRef?: RefObject<HTMLElement | null>; menuActions?: ReactNode; compact?: boolean; detail?: boolean; asset: MarketplaceAsset; identity?: AuthIdentity; workspaceId: string; onSaved: () => void }) { const { t } = useI18n();
  const client = useQueryClient();
  const moreRef = useRef<HTMLButtonElement>(null);
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();
  const location = useLocation();
  const [confirming, setConfirming] = useState(false);
  const remove = useMutation({
    mutationFn: async () => {
      const input = { assetId: asset.id, scope: asset.scope, expectedRevision: asset.revision };
      return deleteMarketplaceAssetDraft(input);
    },
    onSuccess: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey: ["marketplace-assets"] }),
        client.invalidateQueries({ queryKey: ["marketplace-asset", asset.id] }),
      ]);
      setConfirming(false);
      onSaved();
      if (!compact || detail) navigate(`/w/${encodeURIComponent(workspaceId)}/my-ai?section=creations`);
    },
  });
  const detailHref = `/w/${encodeURIComponent(workspaceId)}/my-ai/agents/${encodeURIComponent(asset.id)}`;
  const canMaintain = canMaintainAgentAsset(identity, asset);
  const canDelete = canDeleteAgentAsset(identity, asset);
  const requestedFrom = detail ? searchParams.get("from") : null;
  const from = requestedFrom === "market" || requestedFrom === "creations" ? requestedFrom : canMaintain ? "creations" : "market";
  const context = new URLSearchParams({ from: inline ? "market" : from });
  if (detail && searchParams.get("employee")) context.set("employee", searchParams.get("employee")!);
  // 编辑当前内容并保留返回来源；员工内部快照不带入资源编辑。
  const editParams = new URLSearchParams({ edit: "1", ...Object.fromEntries(context) });
  const listPath = `/w/${encodeURIComponent(workspaceId)}/my-ai`;
  const returnState = listNavigationState(listPath, listReturnSearch(location.state, listPath, ["section", ...employeeListKeys], employeeMarketPath(workspaceId, searchParams).split("?")[1]), ["section", ...employeeListKeys]);
  const viewAction = compact && !detail ? <ResourceActionLink to={`${detailHref}?${context}`} state={returnState} aria-label={t("agent.agentAssetManagement.view", { value0: asset.displayName })}><Eye size={14} />{t("agent.agentAssetManagement.details")}</ResourceActionLink> : null;
  const canManage = asset.status === "active" && Boolean(readFusionManagedRole(asset.draft?.content ?? asset.releases.find(release => release.version === asset.latestVersion)?.content));
  if (!inline && (!canMaintain || !canManage && !(detail && menuActions))) return viewAction;
  return <div className={cn("grid min-w-0 gap-2 justify-items-end", detail || inline ? "w-auto" : "w-full")} data-slot="agent-asset-management">
    {inline ? <div className="flex items-center gap-1">
      {canMaintain && canManage && asset.draft ? (onEdit ? <Button variant="ghost" size="sm" data-action="edit-agent" onClick={onEdit}>{editLabel ?? t("agent.agentAssetManagement.editText")}</Button> : <Button asChild variant="ghost" size="sm"><Link data-action="edit-agent" to={`${detailHref}?${editParams}`} state={returnState} aria-label={t("agent.agentAssetManagement.edit", { value0: asset.displayName })}>{t("agent.agentAssetManagement.editText")}</Link></Button>) : <Button variant="ghost" size="sm" disabled title={t("employee.catalog.maintainerOnly")}>{t("agent.agentAssetManagement.editText")}</Button>}
      <Button ref={moreRef} variant="ghost" size="sm" disabled={!canDelete || !canManage} title={!canDelete ? t("employee.catalog.maintainerOnly") : undefined} className="enabled:text-destructive enabled:hover:bg-destructive-soft" onClick={() => { remove.reset(); setConfirming(true); }}>{t("catalog.marketplacePage.delete")}</Button>
    </div> : <ResourceActions compact={compact}>
      {viewAction}
      {canManage && asset.draft && (onEdit ? <Button variant="ghost" size={detail ? "default" : "sm"} data-action="edit-agent" onClick={onEdit}>{editLabel ?? t("agent.agentAssetManagement.editText")}</Button> : <ResourceActionLink data-action="edit-agent" to={`${detailHref}?${editParams}`} state={returnState} aria-label={t("agent.agentAssetManagement.edit", { value0: asset.displayName })}><Pencil size={14} />{t("agent.agentAssetManagement.editText")}</ResourceActionLink>)}
      {(canDelete && canManage || detail && menuActions) && <DropdownMenu><DropdownMenuTrigger asChild><Button ref={moreRef} data-action="more-agent" type="button" variant="ghost" size={detail ? "default" : "sm"} aria-label={t("agent.agentAssetManagement.moreActionsFor", { value0: asset.displayName })}><MoreHorizontal size={14} />{t("agent.agentAssetManagement.more")}</Button></DropdownMenuTrigger><DropdownMenuContent align="end">
        {detail && menuActions}
        {detail && menuActions && canManage && canDelete && <DropdownMenuSeparator />}
        {canManage && canDelete && <DropdownMenuItem variant="destructive" onSelect={() => { remove.reset(); setConfirming(true); }}><Trash2 size={14} />{t("catalog.marketplacePage.delete")}</DropdownMenuItem>}
      </DropdownMenuContent></DropdownMenu>}
    </ResourceActions>}
    <Dialog fallbackFocusRef={fallbackFocusRef ?? moreRef} open={confirming} title={t("catalog.marketplacePage.deleteResource", { value0: asset.displayName })} busy={remove.isPending} closeDisabled={remove.isPending} onClose={() => { if (!remove.isPending) setConfirming(false); }} footer={<><Button variant="ghost" disabled={remove.isPending} onClick={() => setConfirming(false)}>{t("agent.agentAssetManagement.cancel")}</Button><Button variant="destructive" disabled={remove.isPending} onClick={() => remove.mutate()}>{remove.isPending ? t("agent.agentAssetManagement.processing") : t("catalog.marketplacePage.confirmDelete")}</Button></>}>
      <div className="grid min-w-0 gap-3">
        <p className="m-0 text-sm leading-6">{t("catalog.marketplacePage.deleteResourceBody")}</p>
        {remove.isError && <p role="alert" className="m-0 text-xs text-destructive">{errorMessage(t, remove.error, t("agent.agentAssetManagement.operationFailedRefreshTheResourceAndTryAgain"))}</p>}
      </div>
    </Dialog>
  </div>;
}

function errorMessage(t: Translator, error: unknown, fallback: string) { return `${fallback} ${formatTranslatedError(t, error)}`; }

function canonicalContent(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(canonicalContent).join(",")}]`;
  if (value && typeof value === "object") return `{${Object.entries(value).sort(([a], [b]) => a.localeCompare(b)).map(([key, item]) => `${JSON.stringify(key)}:${canonicalContent(item)}`).join(",")}}`;
  return JSON.stringify(value) ?? "null";
}
export function hasAgentDraftChanges(asset: MarketplaceAsset): boolean {
  if (!asset.draft) return false;
  const release = asset.releases.find(item => item.version === asset.latestVersion);
  return !release || canonicalContent(asset.draft.content) !== canonicalContent(release.content);
}

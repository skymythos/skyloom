import { useI18n } from "../components/use-i18n";
import { useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate, Link } from "react-router-dom";
import { ChevronDown, Eye, MoreHorizontal, Pencil, Trash2 } from "lucide-react";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { ResourceActionLink, ResourceActions } from "../components/resource-actions";
import { TableActionButton, TableActions, TableMoreButton } from "../components/ui/table";
import { deleteMarketplaceAssetDraft } from "../lib/http-api";
import { MCPAssetError, mcpAssetErrorMessage } from "../lib/mcp-assets-api";
import { canDeleteByOwnership, hasWorkspacePermission } from "../lib/permissions";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";

export function canDeleteMCPAsset(asset: MarketplaceAsset, identity?: AuthIdentity) {
  if (asset.builtin || !identity || asset.status !== "active") return false;
  return canDeleteByOwnership(identity, asset.maintenanceWorkspaceId || asset.originWorkspaceId, "connector.capability:delete_any", "connector.capability:delete_own", asset.authorUserId).allowed;
}

export function canMaintainMCPAsset(asset: MarketplaceAsset, identity?: AuthIdentity) {
  if (asset.builtin || !identity || asset.status !== "active") return false;
  return hasWorkspacePermission(identity, asset.maintenanceWorkspaceId || asset.originWorkspaceId, "connector.capability:write");
}

export function MarketplaceAssetActions({ asset, identity, workspaceId, compact = false, inTable = false, hideEditLink = false }: { asset: MarketplaceAsset; identity?: AuthIdentity; workspaceId: string; compact?: boolean; inTable?: boolean; hideEditLink?: boolean }) { const { t, formatError } = useI18n();
  const queryClient = useQueryClient();
  const moreRef = useRef<HTMLButtonElement>(null);
  const navigate = useNavigate();
  const [confirming, setConfirming] = useState(false);
  const detail = `/w/${encodeURIComponent(workspaceId)}/marketplace/${asset.kind === "skill" ? "skills" : "mcps"}/${encodeURIComponent(asset.id)}`;
  const mutation = useMutation({ mutationFn: async () => {
    const input = { assetId: asset.id, scope: asset.scope, expectedRevision: asset.revision };
    return deleteMarketplaceAssetDraft(input);
  }, onSuccess: () => { setConfirming(false); void queryClient.invalidateQueries({ queryKey: ["marketplace-assets"] }); void queryClient.invalidateQueries({ queryKey: ["marketplace-asset", asset.id] }); if (!compact) navigate(`/w/${workspaceId}/marketplace?type=${asset.kind}&scope=${asset.scope}`); } });
  const canManage = !hideEditLink && asset.kind === "mcp" && canMaintainMCPAsset(asset, identity);
  const canDelete = canDeleteMCPAsset(asset, identity);
  const actionsNode = inTable ? (
    <TableActions>
      <TableActionButton asChild>
        <Link to={detail}>
          <Eye aria-hidden="true" />
          {t("mcp.mcpAssetActions.details")}
        </Link>
      </TableActionButton>
      {canManage && (
        <TableActionButton asChild>
          <Link aria-label={t("mcp.mcpAssetActions.edit", { value0: asset.displayName })} to={`${detail}?edit=1`}>
            <Pencil aria-hidden="true" />
            {t("mcp.mcpAssetActions.editText")}
          </Link>
        </TableActionButton>
      )}
      {canDelete && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <TableMoreButton
              ref={moreRef}
              aria-label={t("mcp.mcpAssetActions.moreActionsFor", { value0: asset.displayName })}
            />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem variant="destructive" onSelect={() => { mutation.reset(); setConfirming(true); }}>
              <Trash2 size={14} aria-hidden="true" />
              {t("catalog.marketplacePage.delete")}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </TableActions>
  ) : compact ? (
    <div className="flex shrink-0 items-center gap-1">
      <Button asChild variant="ghost" size="xs">
        <Link to={detail}>{t("mcp.mcpAssetActions.details")}</Link>
      </Button>
      {canManage && (
        <Button asChild variant="ghost" size="xs">
          <Link aria-label={t("mcp.mcpAssetActions.edit", { value0: asset.displayName })} to={`${detail}?edit=1`}>
            {t("mcp.mcpAssetActions.editText")}
          </Link>
        </Button>
      )}
      {canDelete && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              ref={moreRef}
              variant="ghost"
              size="icon"
              className="size-7"
              aria-label={t("mcp.mcpAssetActions.moreActionsFor", { value0: asset.displayName })}
            >
              <MoreHorizontal size={15} aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem variant="destructive" onSelect={() => { mutation.reset(); setConfirming(true); }}>
              <Trash2 size={14} aria-hidden="true" />
              {t("catalog.marketplacePage.delete")}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </div>
  ) : (
    <ResourceActions>
      {canManage && <ResourceActionLink aria-label={t("mcp.mcpAssetActions.edit", { value0: asset.displayName })} to={`${detail}?edit=1`}>{t("mcp.mcpAssetActions.editText")}</ResourceActionLink>}
      {canDelete && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button ref={moreRef} variant="outline" aria-label={t("mcp.mcpAssetActions.moreActionsFor", { value0: asset.displayName })}>
              {t("mcp.mcpAssetActions.more")}
              <ChevronDown size={12} aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem variant="destructive" onSelect={() => { mutation.reset(); setConfirming(true); }}>
              <Trash2 size={14} aria-hidden="true" />
              {t("catalog.marketplacePage.delete")}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </ResourceActions>
  );
  return <>
    {actionsNode}
    <Dialog
      fallbackFocusRef={moreRef}
      open={confirming}
      tone="danger"
      title={t("catalog.marketplacePage.deleteResource", { value0: asset.displayName })}
      busy={mutation.isPending}
      closeDisabled={mutation.isPending}
      onClose={() => !mutation.isPending && setConfirming(false)}
      footer={
        <>
          <Button variant="outline" data-dialog-cancel="" disabled={mutation.isPending} onClick={() => setConfirming(false)}>
            {t("mcp.mcpAssetActions.cancel")}
          </Button>
          <Button variant="destructive" disabled={mutation.isPending} onClick={() => mutation.mutate()}>
            {mutation.isPending ? t("mcp.mcpAssetActions.processing") : t("catalog.marketplacePage.confirmDelete")}
          </Button>
        </>
      }
    >
      <div className="grid gap-3 text-xs leading-6">
        <p className="text-muted-foreground">{t("catalog.marketplacePage.deleteResourceBody")}</p>
        {mutation.isError && <p role="alert" className="text-destructive">{mutation.error instanceof MCPAssetError ? mcpAssetErrorMessage(t, mutation.error.code) : formatError(mutation.error, "mcp.mcpAssetActions.operationFailedRefreshStatusAndTryAgain")}</p>}
      </div>
    </Dialog>
  </>;
}

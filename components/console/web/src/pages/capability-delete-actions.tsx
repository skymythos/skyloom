import { useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { ChevronDown, Trash2 } from "lucide-react";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { useI18n } from "../components/use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import type { CapabilityKind, CapabilityScope } from "../lib/types";

export interface CapabilityDeleteTarget {
  scope: CapabilityScope;
  workspaceId?: string;
  kind: CapabilityKind;
  name: string;
  draft?: { revision: number };
  tagRevision: number;
}

/** 构造 Registry Capability 删除载荷；公开 MCP 按后端身份合同不传 workspaceId。 */
export function capabilityDeletePayload(item: CapabilityDeleteTarget) {
  const includeWorkspace = Boolean(item.workspaceId) && !(item.kind === "mcp" && item.scope === "public");
  return {
    scope: item.scope,
    ...(includeWorkspace ? { workspaceId: item.workspaceId } : {}),
    kind: item.kind,
    name: item.name,
    expectedDraftRevision: item.draft?.revision ?? 0,
    expectedTagRevision: item.tagRevision,
  };
}

/** 详情页与编辑工作台共用的 Capability 删除菜单与危险确认弹窗。 */
export function CapabilityDeleteActions({
  resourceName,
  resourceId,
  disabled = false,
  onConfirmDelete,
  onDeleted,
}: {
  resourceName: string;
  resourceId: string;
  disabled?: boolean;
  onConfirmDelete: () => Promise<unknown>;
  onDeleted: () => void;
}) {
  const { t, formatError } = useI18n();
  const moreRef = useRef<HTMLButtonElement>(null);
  const [confirming, setConfirming] = useState(false);
  const [deleteError, setDeleteError] = useState<unknown>("");

  const remove = useMutation({
    mutationFn: onConfirmDelete,
    onSuccess: () => {
      setConfirming(false);
      setDeleteError("");
      onDeleted();
    },
    onError: () => setDeleteError(new LocalizedError("catalog.marketplacePage.operationFailedTheResourceMayHaveChangedOrYou")),
  });

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            ref={moreRef}
            type="button"
            variant="outline"
            size="sm"
            disabled={disabled}
            aria-label={t("mcp.mcpAssetActions.moreActionsFor", { value0: resourceName })}
          >
            {t("mcp.mcpAssetActions.more")}
            <ChevronDown size={12} aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem
            variant="destructive"
            onSelect={() => {
              remove.reset();
              setDeleteError("");
              setConfirming(true);
            }}
          >
            <Trash2 size={14} aria-hidden="true" />
            {t("catalog.marketplacePage.delete")}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <Dialog
        fallbackFocusRef={moreRef}
        open={confirming}
        tone="danger"
        title={t("catalog.marketplacePage.deleteResource", { value0: resourceName })}
        busy={remove.isPending}
        closeDisabled={remove.isPending}
        onClose={() => !remove.isPending && setConfirming(false)}
        footer={
          <>
            <Button type="button" variant="outline" data-dialog-cancel="" disabled={remove.isPending} onClick={() => setConfirming(false)}>
              {t("catalog.marketplacePage.cancel")}
            </Button>
            <Button type="button" variant="destructive" disabled={remove.isPending} onClick={() => remove.mutate()}>
              <Trash2 size={14} aria-hidden="true" />
              {remove.isPending ? t("catalog.marketplacePage.processing") : t("catalog.marketplacePage.confirmDelete")}
            </Button>
          </>
        }
      >
        <p className="m-0 text-xs leading-6 text-muted-foreground">{t("catalog.marketplacePage.deleteResourceBody")}</p>
        <p className="mt-2.5 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
          <span>{t("catalog.marketplacePage.resourceId")}</span>
          <code className="rounded-sm bg-surface-subtle px-1.5 py-0.5 font-mono text-xs text-foreground">{resourceId}</code>
        </p>
        {Boolean(deleteError) && (
          <div role="alert" className="mt-3 border-l-2 border-destructive pl-2.5 text-xs text-destructive">
            {formatError(deleteError)}
          </div>
        )}
      </Dialog>
    </>
  );
}

import { Trash2 } from "lucide-react";
import { TableActionButton } from "./ui/table";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";
import { useI18n } from "./use-i18n";

/** 可编辑资源仍显示删除入口，并解释独立的删除权限，避免把无权限误认成不支持。 */
export function ResourceDeleteAction({ allowed, creatorKnown, label, onDelete }: {
  allowed: boolean;
  creatorKnown: boolean;
  label: string;
  onDelete: () => void;
}) {
  const { t } = useI18n();
  const button = (
    <TableActionButton
      variant="destructive-ghost"
      aria-disabled={!allowed || undefined}
      aria-label={label}
      onClick={allowed ? onDelete : event => { event.preventDefault(); event.stopPropagation(); }}
    >
      <Trash2 aria-hidden="true" />
      {t("workflow.detail.delete")}
    </TableActionButton>
  );
  if (allowed) return button;
  return <TooltipProvider><Tooltip><TooltipTrigger asChild>{button}</TooltipTrigger><TooltipContent>{t(creatorKnown ? "resourceLifecycle.deletePermission" : "resourceLifecycle.unknownCreatorDeletePermission")}</TooltipContent></Tooltip></TooltipProvider>;
}

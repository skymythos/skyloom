import { Download, Pencil, Trash2 } from "lucide-react";
import type { ReactElement } from "react";
import { useI18n } from "./use-i18n";
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuLabel, ContextMenuTrigger } from "./ui/context-menu";

export function SessionFileContextMenu({ name, onTarget, onDownload, onOperation, children }: {
  name: string;
  onTarget: () => void;
  onDownload?: () => void;
  onOperation?: (action: "rename" | "delete") => void;
  children: ReactElement;
}) {
  const { t } = useI18n();
  return <ContextMenu onOpenChange={(open) => { if (open) onTarget(); }}>
    <ContextMenuTrigger asChild disabled={!onOperation && !onDownload}>{children}</ContextMenuTrigger>
    <ContextMenuContent aria-label={name}>
      <ContextMenuLabel className="max-w-72 truncate">{name}</ContextMenuLabel>
      {onDownload && <ContextMenuItem onSelect={onDownload}><Download className="size-3.5" />{t("chat.sessionFilesPanel.downloadCurrentFile")}</ContextMenuItem>}
      {onOperation && <>
        <ContextMenuItem onSelect={() => onOperation("rename")}><Pencil className="size-3.5" />{t("chat.sessionFilesPanel.renameSelectedItem")}</ContextMenuItem>
        <ContextMenuItem variant="destructive" onSelect={() => onOperation("delete")}><Trash2 className="size-3.5" />{t("chat.sessionFilesPanel.deleteSelectedItems")}</ContextMenuItem>
      </>}
    </ContextMenuContent>
  </ContextMenu>;
}

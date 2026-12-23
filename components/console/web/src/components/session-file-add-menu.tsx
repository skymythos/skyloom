import { ChevronDown, FilePlus, FolderPlus, Plus, Upload } from "lucide-react";
import { useI18n } from "./use-i18n";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Button } from "./ui/button";
import { Tooltip, TooltipContent, TooltipTrigger } from "./ui/tooltip";

export function SessionFileAddMenu({ onUploadFile, onUploadFolder, onCreateFile, onCreateFolder, disabled, showUpload = true }: {
 onUploadFile: () => void; onUploadFolder: () => void; onCreateFile: () => void; onCreateFolder: () => void; disabled?: boolean; showUpload?: boolean;
}) {
 const { t } = useI18n();
 return <DropdownMenu><Tooltip><TooltipTrigger asChild><DropdownMenuTrigger asChild><Button type="button" variant="outline" size="sm" disabled={disabled} aria-label={t("chat.sessionFilesPanel.addFileOrFolder")}><Plus size={14} />{t("agents.action.add")}<ChevronDown size={14} /></Button></DropdownMenuTrigger></TooltipTrigger><TooltipContent>{t("chat.sessionFilesPanel.addFileOrFolder")}</TooltipContent></Tooltip>
  <DropdownMenuContent align="start">
   {showUpload && <><DropdownMenuItem onSelect={onUploadFile}><Upload size={14} />{t("chat.sessionFilesPanel.uploadFile")}</DropdownMenuItem>
   <DropdownMenuItem onSelect={onUploadFolder}><Upload size={14} />{t("chat.sessionFilesPanel.uploadFolder")}</DropdownMenuItem>
   <DropdownMenuSeparator /></>}
   <DropdownMenuItem onSelect={onCreateFile}><FilePlus size={14} />{t("chat.sessionFilesPanel.createNewFile")}</DropdownMenuItem>
   <DropdownMenuItem onSelect={onCreateFolder}><FolderPlus size={14} />{t("chat.sessionFilesPanel.createNewFolder")}</DropdownMenuItem>
  </DropdownMenuContent>
 </DropdownMenu>;
}

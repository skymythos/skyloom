import { useReducer, useRef, type ReactNode, type RefObject } from "react";
import { MoreHorizontal } from "lucide-react";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";

function sourceDialogReducer(_open: boolean, nextOpen: boolean): boolean {
  return nextOpen;
}

/** 日常操作一致，低频能力由各记忆域按实际权限提供。 */
export function MemoryEntryActions({ title, disabled, onEdit, onForget, onToggle, paused, onHistory, onDetails, source }: {
  title: string;
  disabled?: boolean;
  onEdit?: () => void;
  onForget?: () => void;
  onToggle?: () => void;
  paused?: boolean;
  onHistory?: () => void;
  onDetails?: () => void;
  source?: ReactNode;
}) {
  const { t } = useI18n();
  const trigger = useRef<HTMLButtonElement>(null);
  const afterMenuClose = useRef<(() => void) | null>(null);
  const [showSource, setShowSource] = useReducer(sourceDialogReducer, false);
  return <div className="flex shrink-0 items-center gap-1">
    {onEdit && <Button variant="ghost" size="sm" disabled={disabled} aria-label={t("memory.actions.editNamed", { name: title })} onClick={onEdit}>{t("memory.actions.edit")}</Button>}
    {onForget && <Button variant="ghost" size="sm" disabled={disabled} aria-label={t("memory.actions.forgetNamed", { name: title })} onClick={onForget}>{t("memory.actions.forget")}</Button>}
    {(onToggle || onHistory || onDetails || source) && <DropdownMenu>
      <DropdownMenuTrigger asChild><Button ref={trigger} variant="ghost" size="icon" disabled={disabled} aria-label={t("memory.actions.moreNamed", { name: title })}><MoreHorizontal size={16} /></Button></DropdownMenuTrigger>
      <DropdownMenuContent align="end" onCloseAutoFocus={event => {
        const action = afterMenuClose.current;
        if (!action) return;
        afterMenuClose.current = null;
        event.preventDefault();
        trigger.current?.focus();
        action();
      }}>
        {source && <DropdownMenuItem onSelect={() => { afterMenuClose.current = () => setShowSource(true); }}>{t("memory.actions.source")}</DropdownMenuItem>}
        {onHistory && <DropdownMenuItem onSelect={() => { afterMenuClose.current = onHistory; }}>{t("memory.actions.history")}</DropdownMenuItem>}
        {onDetails && <DropdownMenuItem onSelect={() => { afterMenuClose.current = onDetails; }}>{t("memory.actions.details")}</DropdownMenuItem>}
        {onToggle && <DropdownMenuItem onSelect={onToggle}>{t(paused ? "memory.actions.resume" : "memory.actions.pause")}</DropdownMenuItem>}
      </DropdownMenuContent>
    </DropdownMenu>}
    {showSource && <Dialog layer="nested" open title={t("memory.actions.source")} eyebrow={title} onClose={() => setShowSource(false)} fallbackFocusRef={trigger}>{source}</Dialog>}
  </div>;
}

export function MemoryForgetDialog({ title, busy, error, onClose, onConfirm, fallbackFocusRef }: {
  title: string;
  busy: boolean;
  error?: ReactNode;
  onClose: () => void;
  onConfirm: () => void;
  fallbackFocusRef?: RefObject<HTMLElement | null>;
}) {
  const { t } = useI18n();
  return <Dialog layer="nested" open title={t("memory.actions.confirmTitle")} onClose={onClose} closeDisabled={busy} busy={busy} fallbackFocusRef={fallbackFocusRef} initialFocusSelector="[data-memory-cancel]" footer={<>
    <Button data-memory-cancel variant="ghost" disabled={busy} onClick={onClose}>{t("memory.memoryEntryDialogs.cancel")}</Button>
    <Button variant="destructive" disabled={busy} onClick={onConfirm}>{t("memory.actions.confirmForget")}</Button>
  </>}>
    <p className="break-words text-sm font-semibold">{title}</p>
    <p className="mt-2 text-sm text-muted-foreground">{t("memory.actions.forgetNotice")}</p>
    {error && <p role="alert" className="mt-3 text-sm text-destructive">{error}</p>}
  </Dialog>;
}

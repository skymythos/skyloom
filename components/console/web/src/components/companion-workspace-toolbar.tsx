import type { ReactNode } from "react";
import { Code2, ExternalLink, FolderOpen, Globe, Laptop, MoreHorizontal, RefreshCw, X } from "lucide-react";
import type { LocalConnectorDirectory } from "../lib/local-connector-api";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Input } from "./ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./ui/select";

export const DEFAULT_FALLBACK_DIR = "__default__";

export function CompanionOfflineNotice({ onRefresh }: { onRefresh: () => void }) {
  const { t } = useI18n();
  return (
    <div role="status" className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
      <Laptop className="size-8 text-muted-foreground" aria-hidden="true" />
      <div className="max-w-sm space-y-1">
        <p className="text-sm font-semibold">{t("skybot.localConnector.connectorOfflineTitle")}</p>
        <p className="text-xs leading-5 text-muted-foreground">{t("skybot.localConnector.connectorOfflineDesc")}</p>
      </div>
      <Button type="button" size="sm" variant="outline" onClick={onRefresh}>
        <RefreshCw className="size-3.5" aria-hidden="true" />
        {t("skybot.localConnector.recheck")}
      </Button>
    </div>
  );
}

export function CompanionInstallDialog({
  open,
  busy,
  onClose,
  onUseBuiltin,
  onInstallAndOpen,
}: {
  open: boolean;
  busy: boolean;
  onClose: () => void;
  onUseBuiltin: () => void;
  onInstallAndOpen: () => void;
}) {
  const { t } = useI18n();
  return (
    <Dialog
      open={open}
      title={t("skybot.localConnector.prepareVSCodeWebTitle")}
      busy={busy}
      closeDisabled={busy}
      onClose={onClose}
      footer={
        <>
          <Button type="button" variant="ghost" disabled={busy} onClick={onUseBuiltin}>
            {t("skybot.localConnector.useBuiltinWorkbenchInstead")}
          </Button>
          <Button type="button" disabled={busy} onClick={onInstallAndOpen}>
            {t("skybot.localConnector.prepareAndOpenVSCodeWeb")}
          </Button>
        </>
      }
    >
      <p className="text-sm leading-6 text-muted-foreground">{t("skybot.localConnector.prepareVSCodeWebDesc")}</p>
    </Dialog>
  );
}

export function CompanionPreviewDialog({
  open,
  busy,
  url,
  onUrlChange,
  onClose,
  onSubmit,
}: {
  open: boolean;
  busy: boolean;
  url: string;
  onUrlChange: (url: string) => void;
  onClose: () => void;
  onSubmit: () => void;
}) {
  const { t } = useI18n();
  return (
    <Dialog
      open={open}
      title={t("skybot.localConnector.previewUrlTitle")}
      busy={busy}
      closeDisabled={busy}
      onClose={onClose}
      footer={
        <>
          <Button type="button" variant="ghost" disabled={busy} onClick={onClose}>
            {t("skybot.localConnector.cancelAction")}
          </Button>
          <Button type="button" disabled={busy || !url.trim()} onClick={onSubmit}>
            {t("skybot.localConnector.openPreviewUrlAction")}
          </Button>
        </>
      }
    >
      <Input
        aria-label={t("skybot.localConnector.previewUrlTitle")}
        placeholder={t("skybot.localConnector.previewUrlPlaceholder")}
        value={url}
        onChange={(event) => onUrlChange(event.target.value)}
      />
    </Dialog>
  );
}

export interface CompanionWorkspaceToolbarProps {
  online: boolean;
  fullscreen: boolean;
  desktopVSCodeAvailable: boolean;
  vscodeWebAvailable: boolean;
  vscodeWebSource?: string;
  directories: LocalConnectorDirectory[];
  activeDirId: string;
  onSelectDir: (id: string) => void;
  onRefresh: () => void;
  onPrimaryOpen: () => void;
  onOpenVSCodeWeb: () => void;
  onOpenBuiltinWorkbench: () => void;
  onOpenBrowserPreview: () => void;
  onOpenDesktopVSCode?: () => void;
  layoutActions?: ReactNode;
  onClose?: () => void;
}

export function CompanionWorkspaceToolbar({
  online,
  fullscreen,
  desktopVSCodeAvailable,
  vscodeWebAvailable,
  vscodeWebSource,
  directories,
  activeDirId,
  onSelectDir,
  onRefresh,
  onPrimaryOpen,
  onOpenVSCodeWeb,
  onOpenBuiltinWorkbench,
  onOpenBrowserPreview,
  onOpenDesktopVSCode,
  layoutActions,
  onClose,
}: CompanionWorkspaceToolbarProps) {
  const { t } = useI18n();
  const options = directories.length > 0
    ? directories.map((dir) => ({ id: dir.id, label: dir.label || dir.path }))
    : [{ id: DEFAULT_FALLBACK_DIR, label: t("skybot.localConnector.defaultFallbackWorkspaceLabel") }];
  const webIdeLabel = vscodeWebSource === "bundled_code_server"
    ? t("skybot.localConnector.openInBundledWebIDE")
    : t("skybot.localConnector.openInVSCodeWeb");
  const primaryLabel = desktopVSCodeAvailable
    ? t("skybot.localConnector.openInLocalVSCode")
    : vscodeWebAvailable
      ? webIdeLabel
      : t("skybot.localConnector.openInNewTab");

  return (
    <header className="flex min-h-11 shrink-0 flex-wrap items-center gap-1.5 border-b border-border px-3 py-1.5">
      <div className="flex min-w-0 items-center gap-1.5">
        <FolderOpen className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <Select value={activeDirId} onValueChange={onSelectDir} disabled={!online}>
          <SelectTrigger aria-label={t("skybot.localConnector.selectLocalDirectory")} className="h-7 min-h-7 w-44 max-w-full text-xs">
            <SelectValue placeholder={t("skybot.localConnector.selectLocalDirectory")} />
          </SelectTrigger>
          <SelectContent>
            {options.map((item) => (
              <SelectItem key={item.id} value={item.id}>
                {item.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <Button type="button" size="xs" variant="ghost" aria-label={t("skybot.localConnector.recheck")} title={t("skybot.localConnector.recheck")} onClick={onRefresh}>
        <RefreshCw className="size-3.5" aria-hidden="true" />
      </Button>

      <div className="ml-auto flex min-w-0 items-center gap-1">
        {!fullscreen && (
          <Button type="button" size="xs" variant="outline" disabled={!online} onClick={onPrimaryOpen}>
            <ExternalLink className="size-3.5" aria-hidden="true" />
            <span>{primaryLabel}</span>
          </Button>
        )}

        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button type="button" size="xs" variant="ghost" className="size-6 px-0" disabled={!online} aria-label={t("skybot.localConnector.moreIdeActions")} title={t("skybot.localConnector.moreIdeActions")}>
              <MoreHorizontal className="size-4" aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            {fullscreen && desktopVSCodeAvailable && onOpenDesktopVSCode && (
              <DropdownMenuItem onSelect={onOpenDesktopVSCode}>
                <Laptop className="size-4" aria-hidden="true" />
                {t("skybot.localConnector.openInLocalVSCode")}
              </DropdownMenuItem>
            )}
            <DropdownMenuItem onSelect={onOpenVSCodeWeb}>
              <Code2 className="size-4" aria-hidden="true" />
              {webIdeLabel}
            </DropdownMenuItem>
            {!fullscreen && (desktopVSCodeAvailable || vscodeWebAvailable) && (
              <DropdownMenuItem onSelect={onOpenBuiltinWorkbench}>
                <ExternalLink className="size-4" aria-hidden="true" />
                {t("skybot.localConnector.openBuiltinWorkbenchInNewTab")}
              </DropdownMenuItem>
            )}
            <DropdownMenuItem onSelect={onOpenBrowserPreview}>
              <Globe className="size-4" aria-hidden="true" />
              {t("skybot.localConnector.openBrowserPreview")}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>

        {!fullscreen && layoutActions}
        {onClose && (
          <Button
            type="button"
            size="xs"
            variant="ghost"
            className="size-6 px-0"
            aria-label={fullscreen ? t("skybot.localConnector.exitFullscreenWorkbench") : t("skybot.localConnector.close")}
            title={fullscreen ? t("skybot.localConnector.exitFullscreenWorkbench") : t("skybot.localConnector.close")}
            onClick={onClose}
          >
            <X className="size-4" aria-hidden="true" />
          </Button>
        )}
      </div>
    </header>
  );
}

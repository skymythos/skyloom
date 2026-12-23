import { Download, Expand, ImageOff } from "lucide-react";
import { useRef, useState } from "react";
import { readChatSessionFile } from "../lib/http-api";
import { formatImageFileSize } from "../lib/session-image-preview";
import type { ConversationFileChunk, ConversationFileScope } from "../lib/types";
import { SessionImageLightbox, useSessionImagePreview } from "./session-image-preview";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

/** 在会话文件右侧面板展示可放大、可下载的图片预览。 */
export function SessionImagePanelViewer({
  workspaceId,
  conversationId,
  scope,
  path,
  mediaType,
  revision,
  initialChunk,
  readFile,
  onDownload,
}: {
  workspaceId: string;
  conversationId: string;
  scope: ConversationFileScope;
  path: string;
  mediaType?: string;
  revision?: string;
  initialChunk?: ConversationFileChunk;
  readFile?: typeof readChatSessionFile;
  onDownload: () => void;
}) {
  const { t } = useI18n();
  const [lightboxOpen, setLightboxOpen] = useState(false);
  const zoomButtonRef = useRef<HTMLButtonElement>(null);
  const preview = useSessionImagePreview({
    workspaceId,
    conversationId,
    scope,
    path,
    mediaType,
    revision,
    initialChunk,
    enabled: true,
    lazy: false,
    readFile,
  });

  if (preview.status === "idle" || preview.status === "loading") {
    return (
      <div className="flex min-h-44 flex-1 items-center justify-center px-5 text-xs text-muted-foreground" role="status">
        {t("chat.imagePreview.loadingImage")}
      </div>
    );
  }

  if (preview.status === "error" || !preview.url) {
    return (
      <div className="flex min-h-44 flex-1 flex-col items-center justify-center px-5 text-center">
        <ImageOff className="mb-3 text-muted-foreground" size={24} aria-hidden="true" />
        <strong className="text-xs font-semibold">
          {t(preview.errorReason === "too_large" ? "chat.imagePreview.imageTooLargeToPreview" : "chat.imagePreview.unableToPreviewImage")}
        </strong>
        <div className="mt-3">
          <Button type="button" variant="outline" size="sm" onClick={onDownload}>
            <Download size={14} aria-hidden="true" />
            {t("chat.sessionFilesPanel.downloadCurrentFile")}
          </Button>
        </div>
      </div>
    );
  }

  const metadataParts: string[] = [];
  if (preview.dimensions) metadataParts.push(`${preview.dimensions.width} × ${preview.dimensions.height}`);
  if (typeof preview.size === "number" && preview.size > 0) metadataParts.push(formatImageFileSize(preview.size));

  return (
    <div className="flex min-h-0 flex-1 flex-col" data-slot="session-image-viewer">
      <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto bg-surface-subtle/60 p-4">
        <Button
          type="button"
          variant="ghost"
          size="inline"
          aria-label={t("chat.imagePreview.previewImage", { value1: preview.name })}
          onClick={() => setLightboxOpen(true)}
          className="h-auto max-h-full max-w-full rounded-lg p-1 hover:bg-surface-hover"
        >
          <img
            src={preview.url}
            alt={preview.name}
            className="max-h-full max-w-full rounded object-contain"
            onLoad={(event) => {
              const img = event.currentTarget;
              if (img.naturalWidth > 0 && img.naturalHeight > 0) {
                preview.setDimensions({ width: img.naturalWidth, height: img.naturalHeight });
              }
            }}
            onError={preview.markBroken}
          />
        </Button>
      </div>
      <div className="flex shrink-0 items-center justify-between gap-3 border-t border-border bg-surface-raised px-3 py-2 text-xs text-muted-foreground">
        <span className="truncate font-mono">{metadataParts.join(" · ") || preview.name}</span>
        <div className="flex shrink-0 items-center gap-2">
          <Button
            ref={zoomButtonRef}
            type="button"
            variant="outline"
            size="xs"
            onClick={() => setLightboxOpen(true)}
          >
            <Expand size={13} aria-hidden="true" />
            {t("chat.imagePreview.zoomImage", { value1: preview.name })}
          </Button>
          <Button type="button" variant="outline" size="xs" onClick={onDownload}>
            <Download size={13} aria-hidden="true" />
            {t("chat.sessionFilesPanel.downloadCurrentFile")}
          </Button>
        </div>
      </div>
      <SessionImageLightbox
        open={lightboxOpen}
        src={preview.url}
        name={preview.name}
        path={path}
        size={preview.size}
        dimensions={preview.dimensions}
        layer="nested"
        fallbackFocusRef={zoomButtonRef}
        onDownload={preview.download}
        onClose={() => setLightboxOpen(false)}
      />
    </div>
  );
}

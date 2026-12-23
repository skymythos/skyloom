import { Download, Expand, ExternalLink, ImageOff } from "lucide-react";
import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import { readChatSessionFile } from "../lib/http-api";
import {
  formatImageFileSize,
  isPreviewableImagePath,
  readSessionImageBlob,
  SessionImagePreviewError,
  type SessionImageBlobResult,
} from "../lib/session-image-preview";
import type { ConversationFileChunk, ConversationFileScope } from "../lib/types";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import type { OverlayLayer } from "./ui/overlay-layer-context";
import { useI18n } from "./use-i18n";

type SessionImagePreviewStatus = "idle" | "loading" | "ready" | "error";

export interface SessionImagePreviewState {
  containerRef: (node: HTMLElement | null) => void;
  status: SessionImagePreviewStatus;
  url?: string;
  size?: number;
  name: string;
  errorReason?: "unsupported" | "too_large" | "load_failed";
  dimensions?: { width: number; height: number };
  setDimensions: (dimensions: { width: number; height: number } | undefined) => void;
  markBroken: () => void;
  download: () => void;
}

function triggerBlobDownload(blob: Blob, filename: string) {
  if (typeof URL.createObjectURL !== "function") return;
  const href = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = href;
  link.download = filename;
  link.click();
  if (typeof URL.revokeObjectURL === "function") {
    URL.revokeObjectURL(href);
  }
}

export function useSessionImagePreview({
  workspaceId,
  conversationId,
  scope,
  path,
  mediaType,
  revision,
  initialChunk,
  enabled = true,
  lazy = true,
  readFile = readChatSessionFile,
}: {
  workspaceId: string;
  conversationId: string;
  scope?: ConversationFileScope;
  path: string;
  mediaType?: string;
  revision?: string;
  initialChunk?: ConversationFileChunk;
  enabled?: boolean;
  lazy?: boolean;
  readFile?: typeof readChatSessionFile;
}): SessionImagePreviewState {
  const canPreview = Boolean(enabled && workspaceId && conversationId && scope && path && isPreviewableImagePath(path, mediaType));
  const [visible, setVisible] = useState(() => !lazy || typeof IntersectionObserver === "undefined");
  const [element, setElement] = useState<HTMLElement | null>(null);
  const containerRef = useCallback((node: HTMLElement | null) => {
    setElement(node);
  }, []);

  useEffect(() => {
    if (!lazy || typeof IntersectionObserver === "undefined") {
      setVisible(true);
      return;
    }
    if (visible || !canPreview || !element) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setVisible(true);
          observer.disconnect();
        }
      },
      { rootMargin: "200px" },
    );
    observer.observe(element);
    return () => observer.disconnect();
  }, [lazy, visible, canPreview, element]);

  const fallbackName = path.split("/").pop() || path;
  const [status, setStatus] = useState<SessionImagePreviewStatus>("idle");
  const [url, setUrl] = useState<string | undefined>();
  const [size, setSize] = useState<number | undefined>();
  const [name, setName] = useState(fallbackName);
  const [errorReason, setErrorReason] = useState<"unsupported" | "too_large" | "load_failed" | undefined>();
  const [dimensions, setDimensions] = useState<{ width: number; height: number } | undefined>();
  const resultRef = useRef<SessionImageBlobResult | undefined>(undefined);
  const initialChunkRef = useRef<ConversationFileChunk | undefined>(initialChunk);
  initialChunkRef.current = initialChunk;

  useEffect(() => {
    setDimensions(undefined);
    setName(fallbackName);
  }, [fallbackName, scope, path, revision]);

  useEffect(() => {
    if (!canPreview || !scope) {
      resultRef.current = undefined;
      setUrl(undefined);
      setSize(undefined);
      setErrorReason(undefined);
      setStatus("idle");
      return;
    }
    if (!visible) {
      return;
    }

    const controller = new AbortController();
    let createdUrl: string | undefined;
    let active = true;
    resultRef.current = undefined;
    setUrl(undefined);
    setErrorReason(undefined);
    setStatus("loading");

    void readSessionImageBlob({
      workspaceId,
      conversationId,
      scope,
      path,
      readFile,
      revision,
      initialChunk: initialChunkRef.current,
      signal: controller.signal,
    })
      .then((result) => {
        if (!active || controller.signal.aborted) return;
        if (typeof URL.createObjectURL !== "function") {
          throw new SessionImagePreviewError("load_failed");
        }
        createdUrl = URL.createObjectURL(result.blob);
        resultRef.current = result;
        setUrl(createdUrl);
        setSize(result.size);
        setName(result.name || fallbackName);
        setErrorReason(undefined);
        setStatus("ready");
      })
      .catch((error) => {
        if (!active || controller.signal.aborted) return;
        if (error instanceof DOMException && error.name === "AbortError") return;
        resultRef.current = undefined;
        setUrl(undefined);
        setSize(undefined);
        setErrorReason(error instanceof SessionImagePreviewError ? error.reason : "load_failed");
        setStatus("error");
      });

    return () => {
      active = false;
      controller.abort();
      if (createdUrl && typeof URL.revokeObjectURL === "function") {
        URL.revokeObjectURL(createdUrl);
      }
    };
  }, [canPreview, visible, workspaceId, conversationId, scope, path, revision, readFile, fallbackName]);

  const markBroken = useCallback(() => {
    setErrorReason("load_failed");
    setStatus("error");
  }, []);

  const download = useCallback(() => {
    const result = resultRef.current;
    if (!result) return;
    triggerBlobDownload(result.blob, result.name || fallbackName);
  }, [fallbackName]);

  return {
    containerRef,
    status,
    url,
    size,
    name,
    errorReason,
    dimensions,
    setDimensions,
    markBroken,
    download,
  };
}

export function SessionImageLightbox({
  open,
  src,
  name,
  path,
  size,
  dimensions,
  layer = "default",
  fallbackFocusRef,
  onDownload,
  onOpenInFiles,
  onClose,
}: {
  open: boolean;
  src?: string;
  name: string;
  path?: string;
  size?: number;
  dimensions?: { width: number; height: number };
  layer?: OverlayLayer;
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  onDownload?: () => void;
  onOpenInFiles?: () => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [measured, setMeasured] = useState<{ width: number; height: number } | undefined>(dimensions);
  useEffect(() => {
    setMeasured(dimensions);
  }, [dimensions, src]);

  const metadataParts: string[] = [];
  if (measured) metadataParts.push(`${measured.width} × ${measured.height}`);
  if (typeof size === "number" && size > 0) metadataParts.push(formatImageFileSize(size));

  return (
    <Dialog
      open={open && Boolean(src)}
      title={name}
      eyebrow={path && path !== name ? path : undefined}
      className="w-[min(64rem,calc(100vw-2rem))]"
      layer={layer}
      fallbackFocusRef={fallbackFocusRef}
      onClose={onClose}
      footer={
        <div className="flex w-full min-w-0 items-center justify-between gap-3">
          <span className="truncate font-mono text-xs text-muted-foreground">
            {metadataParts.join(" · ")}
          </span>
          <div className="flex shrink-0 items-center gap-2">
            {onOpenInFiles && (
              <Button type="button" variant="outline" size="sm" onClick={() => { onOpenInFiles(); onClose(); }}>
                <ExternalLink size={14} aria-hidden="true" />
                {t("chat.imagePreview.openInFiles")}
              </Button>
            )}
            {onDownload && (
              <Button type="button" variant="outline" size="sm" onClick={onDownload}>
                <Download size={14} aria-hidden="true" />
                {t("chat.imagePreview.downloadImage")}
              </Button>
            )}
            <Button type="button" variant="ghost" size="sm" data-dialog-cancel onClick={onClose}>
              {t("chat.imagePreview.close")}
            </Button>
          </div>
        </div>
      }
    >
      <div className="flex min-h-48 items-center justify-center rounded-lg border border-border bg-surface-subtle p-3">
        {src && (
          <img
            src={src}
            alt={name}
            className="max-h-[70dvh] max-w-full rounded object-contain"
            onLoad={(event) => {
              const img = event.currentTarget;
              if (img.naturalWidth > 0 && img.naturalHeight > 0) {
                setMeasured({ width: img.naturalWidth, height: img.naturalHeight });
              }
            }}
          />
        )}
      </div>
    </Dialog>
  );
}

export function ChatImageAttachment({
  workspaceId,
  conversationId,
  scope,
  path,
  label,
  alt,
  enabled = true,
  fallbackMode = "label",
  inline = false,
  readFile,
  onOpenInFiles,
}: {
  workspaceId: string;
  conversationId: string;
  scope?: ConversationFileScope;
  path: string;
  label?: string;
  alt?: string;
  enabled?: boolean;
  fallbackMode?: "label" | "hide";
  inline?: boolean;
  readFile?: typeof readChatSessionFile;
  onOpenInFiles?: () => void;
}) {
  const { t } = useI18n();
  const [lightboxOpen, setLightboxOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const preview = useSessionImagePreview({
    workspaceId,
    conversationId,
    scope,
    path,
    enabled,
    readFile,
  });
  const displayAlt = alt || preview.name;
  const fallbackText = label ?? path;

  if (!enabled || !isPreviewableImagePath(path)) {
    if (fallbackMode === "hide") return null;
    if (inline && onOpenInFiles) {
      return (
        <Button type="button" variant="link" size="inline" className="inline whitespace-normal break-all text-chat font-normal text-info" onClick={onOpenInFiles}>
          {fallbackText}
        </Button>
      );
    }
    return <span className="break-all">{fallbackText}</span>;
  }

  if (preview.status === "idle" || (fallbackMode === "hide" && preview.status === "loading")) {
    if (fallbackMode === "hide") {
      return <span ref={preview.containerRef} className="inline-block size-0 overflow-hidden" aria-hidden="true" />;
    }
    return <span ref={preview.containerRef} className="break-all">{fallbackText}</span>;
  }

  if (preview.status === "loading") {
    return (
      <span
        ref={preview.containerRef}
        role="status"
        aria-label={t("chat.imagePreview.loadingImage")}
        className={cn(
          "inline-flex h-24 w-36 items-center justify-center rounded-lg border border-border bg-surface-subtle px-2 text-xs text-muted-foreground",
          inline ? "my-1.5 align-middle" : "",
        )}
      >
        <span className="truncate">{preview.name}</span>
      </span>
    );
  }

  if (preview.status === "error" || !preview.url) {
    if (fallbackMode === "hide") return null;
    if (inline && onOpenInFiles) {
      return (
        <Button type="button" variant="link" size="inline" className="inline whitespace-normal break-all text-chat font-normal text-info" onClick={onOpenInFiles}>
          {fallbackText}
        </Button>
      );
    }
    return <span className="break-all">{fallbackText}</span>;
  }

  const card = (
    <Button
      ref={triggerRef}
      type="button"
      variant="ghost"
      size="inline"
      aria-label={t("chat.imagePreview.previewImage", { value1: displayAlt })}
      title={path}
      onClick={() => setLightboxOpen(true)}
      className="h-auto w-auto max-w-60 flex-col items-stretch gap-0 overflow-hidden rounded-lg border border-border bg-surface-raised p-0 text-left hover:bg-surface-hover"
    >
      <img
        src={preview.url}
        alt={displayAlt}
        className="max-h-40 w-full bg-surface-subtle object-contain"
        onLoad={(event) => {
          const img = event.currentTarget;
          if (img.naturalWidth > 0 && img.naturalHeight > 0) {
            preview.setDimensions({ width: img.naturalWidth, height: img.naturalHeight });
          }
        }}
        onError={preview.markBroken}
      />
      <span className="flex w-full min-w-0 items-center justify-between gap-2 px-2 py-1 text-xs text-muted-foreground">
        <span className="min-w-0 truncate">{preview.name}</span>
        {typeof preview.size === "number" && preview.size > 0 && (
          <span className="shrink-0 font-mono text-3xs">{formatImageFileSize(preview.size)}</span>
        )}
      </span>
    </Button>
  );

  return (
    <span ref={preview.containerRef} className={inline ? "my-2 inline-block max-w-full align-top" : "inline-block max-w-full"}>
      {card}
      <SessionImageLightbox
        open={lightboxOpen}
        src={preview.url}
        name={displayAlt}
        path={path}
        size={preview.size}
        dimensions={preview.dimensions}
        fallbackFocusRef={triggerRef}
        onDownload={preview.download}
        onOpenInFiles={onOpenInFiles}
        onClose={() => setLightboxOpen(false)}
      />
    </span>
  );
}


import { readChatSessionFile } from "./http-api";
import type { ConversationFileChunk, ConversationFileScope } from "./types";

export const MAX_IMAGE_PREVIEW_BYTES = 8 << 20;
const IMAGE_READ_CHUNK_BYTES = 256 << 10;

const IMAGE_EXTENSION_MIME: Record<string, string> = {
  png: "image/png",
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  webp: "image/webp",
  gif: "image/gif",
  bmp: "image/bmp",
  avif: "image/avif",
};

const ALLOWED_IMAGE_MIMES = new Set(Object.values(IMAGE_EXTENSION_MIME));
const EXPLICIT_SCOPES: readonly ConversationFileScope[] = ["inputs", "artifacts", "repositories", "project"];

export type SessionImagePreviewErrorReason = "unsupported" | "too_large" | "load_failed";

export class SessionImagePreviewError extends Error {
  readonly reason: SessionImagePreviewErrorReason;

  constructor(reason: SessionImagePreviewErrorReason, message?: string) {
    super(message ?? reason);
    this.name = "SessionImagePreviewError";
    this.reason = reason;
  }
}

function normalizeMime(mediaType?: string): string {
  return mediaType?.split(";")[0]?.trim().toLowerCase() ?? "";
}

function extensionForPath(path: string): string {
  const clean = path.split(/[?#]/)[0] ?? "";
  const base = clean.split("/").pop() ?? "";
  const dot = base.lastIndexOf(".");
  if (dot <= 0 || dot === base.length - 1) return "";
  return base.slice(dot + 1).toLowerCase();
}

/** 仅允许安全位图格式，明确排除 SVG 以防主动内容注入。 */
export function imageMimeTypeForPath(path: string, mediaType?: string): string | undefined {
  const normalizedMedia = normalizeMime(mediaType);
  if (normalizedMedia === "image/svg+xml") return undefined;
  const ext = extensionForPath(path);
  if (ext === "svg" || ext === "svgz") return undefined;
  const fromExt = IMAGE_EXTENSION_MIME[ext];
  if (normalizedMedia) {
    if (ALLOWED_IMAGE_MIMES.has(normalizedMedia)) return normalizedMedia;
    if (normalizedMedia.startsWith("image/")) return undefined;
  }
  return fromExt;
}

export function isPreviewableImagePath(path: string, mediaType?: string): boolean {
  return imageMimeTypeForPath(path, mediaType) !== undefined;
}

function decodeBase64Bytes(value: string): Uint8Array<ArrayBuffer> {
  const binary = window.atob(value);
  const bytes = new Uint8Array(new ArrayBuffer(binary.length));
  for (let index = 0; index < binary.length; index += 1) {
    bytes[index] = binary.charCodeAt(index);
  }
  return bytes;
}

export function formatImageFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

export function resolveExplicitImageScope(path: string): { scope: ConversationFileScope; path: string } | undefined {
  const clean = path.replace(/^\.\//, "");
  for (const scope of EXPLICIT_SCOPES) {
    const prefix = `${scope}/`;
    if (clean.startsWith(prefix) && clean.length > prefix.length) {
      return { scope, path: clean.slice(prefix.length) };
    }
  }
  return undefined;
}

export interface SessionImageBlobResult {
  blob: Blob;
  mimeType: string;
  size: number;
  name: string;
}

interface CacheEntry {
  result: SessionImageBlobResult;
  bytes: number;
}

const MAX_CACHE_ENTRIES = 24;
const MAX_CACHE_TOTAL_BYTES = 32 << 20;
const imageBlobCache = new Map<string, CacheEntry>();
let imageBlobCacheTotalBytes = 0;

export function clearSessionImagePreviewCache() {
  imageBlobCache.clear();
  imageBlobCacheTotalBytes = 0;
}

function getCachedImage(key: string): SessionImageBlobResult | undefined {
  const entry = imageBlobCache.get(key);
  if (!entry) return undefined;
  imageBlobCache.delete(key);
  imageBlobCache.set(key, entry);
  return entry.result;
}

function setCachedImage(key: string, result: SessionImageBlobResult) {
  if (result.size > MAX_CACHE_TOTAL_BYTES) return;
  const existing = imageBlobCache.get(key);
  if (existing) {
    imageBlobCacheTotalBytes -= existing.bytes;
    imageBlobCache.delete(key);
  }
  imageBlobCache.set(key, { result, bytes: result.size });
  imageBlobCacheTotalBytes += result.size;
  while (imageBlobCache.size > MAX_CACHE_ENTRIES || imageBlobCacheTotalBytes > MAX_CACHE_TOTAL_BYTES) {
    const oldestKey = imageBlobCache.keys().next().value;
    if (oldestKey === undefined) break;
    const oldest = imageBlobCache.get(oldestKey)!;
    imageBlobCache.delete(oldestKey);
    imageBlobCacheTotalBytes -= oldest.bytes;
  }
}

function throwIfAborted(signal?: AbortSignal) {
  if (signal?.aborted) {
    throw new DOMException("Aborted", "AbortError");
  }
}

export async function readSessionImageBlob({
  workspaceId,
  conversationId,
  scope,
  path,
  readFile = readChatSessionFile,
  maxBytes = MAX_IMAGE_PREVIEW_BYTES,
  revision,
  initialChunk,
  signal,
  useCache = true,
}: {
  workspaceId: string;
  conversationId: string;
  scope: ConversationFileScope;
  path: string;
  readFile?: typeof readChatSessionFile;
  maxBytes?: number;
  revision?: string;
  initialChunk?: ConversationFileChunk;
  signal?: AbortSignal;
  useCache?: boolean;
}): Promise<SessionImageBlobResult> {
  throwIfAborted(signal);
  if (!imageMimeTypeForPath(path)) {
    throw new SessionImagePreviewError("unsupported");
  }
  const cacheEnabled = useCache && readFile === readChatSessionFile;
  const cacheKey = `${workspaceId}\0${conversationId}\0${scope}\0${path}\0${revision ?? ""}`;
  if (cacheEnabled) {
    const cached = getCachedImage(cacheKey);
    if (cached) return cached;
  }

  const parts: Uint8Array<ArrayBuffer>[] = [];
  let totalBytes = 0;
  let offset = 0;
  let eof = false;
  let firstChunk = initialChunk;
  let finalPath = path;
  let finalMediaType: string | undefined;
  let finalName = path.split("/").pop() || path;

  while (!eof) {
    throwIfAborted(signal);
    const chunk = firstChunk
      ? firstChunk
      : await readFile(workspaceId, conversationId, scope, path, offset, IMAGE_READ_CHUNK_BYTES);
    firstChunk = undefined;
    throwIfAborted(signal);
    if (!chunk || typeof chunk !== "object" || typeof chunk.contentBase64 !== "string" || !chunk.file) {
      throw new SessionImagePreviewError("load_failed");
    }
    if (typeof chunk.file.size === "number" && chunk.file.size > maxBytes) {
      throw new SessionImagePreviewError("too_large");
    }
    finalPath = chunk.file.path || finalPath;
    finalMediaType = chunk.file.mediaType ?? finalMediaType;
    finalName = chunk.file.name || finalName;
    if (!imageMimeTypeForPath(finalPath, finalMediaType)) {
      throw new SessionImagePreviewError("unsupported");
    }

    const bytes = decodeBase64Bytes(chunk.contentBase64);
    totalBytes += bytes.byteLength;
    if (totalBytes > maxBytes) {
      throw new SessionImagePreviewError("too_large");
    }
    parts.push(bytes);

    if (chunk.eof) {
      eof = true;
    } else {
      if (typeof chunk.nextOffset !== "number" || chunk.nextOffset <= offset) {
        throw new SessionImagePreviewError("load_failed");
      }
      offset = chunk.nextOffset;
      if (offset > maxBytes) {
        throw new SessionImagePreviewError("too_large");
      }
    }
  }

  const mimeType = imageMimeTypeForPath(finalPath, finalMediaType);
  if (!mimeType) {
    throw new SessionImagePreviewError("unsupported");
  }
  const blob = new Blob(parts, { type: mimeType });
  const result: SessionImageBlobResult = {
    blob,
    mimeType,
    size: blob.size || totalBytes,
    name: finalName,
  };
  if (cacheEnabled) {
    setCachedImage(cacheKey, result);
  }
  return result;
}

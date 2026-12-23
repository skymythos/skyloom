// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from "vitest";
import {
  clearSessionImagePreviewCache,
  imageMimeTypeForPath,
  isPreviewableImagePath,
  MAX_IMAGE_PREVIEW_BYTES,
  readSessionImageBlob,
  resolveExplicitImageScope,
  SessionImagePreviewError,
} from "./session-image-preview";

afterEach(() => {
  clearSessionImagePreviewCache();
  vi.restoreAllMocks();
});

describe("session-image-preview", () => {
  it("允许常见安全位图格式并拒绝 SVG 等非位图类型", () => {
    expect(imageMimeTypeForPath("inputs/photo.PNG")).toBe("image/png");
    expect(imageMimeTypeForPath("artifacts/chart.jpeg")).toBe("image/jpeg");
    expect(imageMimeTypeForPath("cover.webp")).toBe("image/webp");
    expect(isPreviewableImagePath("anim.gif")).toBe(true);
    expect(isPreviewableImagePath("icon.svg")).toBe(false);
    expect(imageMimeTypeForPath("icon.png", "image/svg+xml")).toBeUndefined();
    expect(isPreviewableImagePath("report.pdf", "application/pdf")).toBe(false);
    expect(resolveExplicitImageScope("./inputs/a/b.png")).toEqual({ scope: "inputs", path: "a/b.png" });
    expect(resolveExplicitImageScope("outputs/chart.png")).toBeUndefined();
  });

  it("支持多分片顺序拼接并复用 initialChunk 且零额外请求", async () => {
    const readFile = vi.fn()
      .mockResolvedValueOnce({
        file: { path: "pic.png", name: "pic.png", kind: "file", size: 6, modifiedAt: "", mediaType: "image/png", text: false },
        contentBase64: btoa("ABC"),
        nextOffset: 3,
        eof: false,
      })
      .mockResolvedValueOnce({
        file: { path: "pic.png", name: "pic.png", kind: "file", size: 6, modifiedAt: "", mediaType: "image/png", text: false },
        contentBase64: btoa("DEF"),
        nextOffset: 6,
        eof: true,
      });

    const multi = await readSessionImageBlob({
      workspaceId: "w1",
      conversationId: "c1",
      scope: "inputs",
      path: "pic.png",
      readFile,
    });
    expect(readFile).toHaveBeenCalledTimes(2);
    expect(multi.mimeType).toBe("image/png");
    expect(multi.size).toBe(6);

    const noExtraRead = vi.fn();
    const initial = await readSessionImageBlob({
      workspaceId: "w1",
      conversationId: "c1",
      scope: "artifacts",
      path: "tiny.jpg",
      readFile: noExtraRead,
      initialChunk: {
        file: { path: "tiny.jpg", name: "tiny.jpg", kind: "file", size: 3, modifiedAt: "", mediaType: "image/jpeg", text: false },
        contentBase64: btoa("JPG"),
        nextOffset: 3,
        eof: true,
      },
    });
    expect(noExtraRead).not.toHaveBeenCalled();
    expect(initial.mimeType).toBe("image/jpeg");
    expect(initial.size).toBe(3);
  });

  it("超过 8 MB 预览上限立即拒绝，并支持 AbortSignal 中断", async () => {
    const oversizedRead = vi.fn().mockResolvedValueOnce({
      file: { path: "huge.png", name: "huge.png", kind: "file", size: MAX_IMAGE_PREVIEW_BYTES + 1, modifiedAt: "", mediaType: "image/png", text: false },
      contentBase64: btoa("A"),
      nextOffset: 1,
      eof: false,
    });
    await expect(readSessionImageBlob({
      workspaceId: "w1",
      conversationId: "c1",
      scope: "inputs",
      path: "huge.png",
      readFile: oversizedRead,
    })).rejects.toMatchObject({ name: "SessionImagePreviewError", reason: "too_large" } satisfies Partial<SessionImagePreviewError>);
    expect(oversizedRead).toHaveBeenCalledTimes(1);

    const controller = new AbortController();
    controller.abort();
    await expect(readSessionImageBlob({
      workspaceId: "w1",
      conversationId: "c1",
      scope: "inputs",
      path: "aborted.png",
      signal: controller.signal,
    })).rejects.toMatchObject({ name: "AbortError" });
  });
});

// @vitest-environment jsdom
import { cleanup } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { copyTextOrThrow, copyTextToClipboard } from "./clipboard";

describe("clipboard helpers", () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    document.body.innerHTML = "";
    delete (document as { execCommand?: unknown }).execCommand;
  });

  it("优先使用 navigator.clipboard.writeText", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    await expect(copyTextToClipboard("hello")).resolves.toBe(true);
    expect(writeText).toHaveBeenCalledWith("hello");
  });

  it("HTTP 非安全上下文无 navigator.clipboard 时在活动 dialog 内降级 execCommand 并恢复焦点", async () => {
    vi.stubGlobal("navigator", {});
    const dialog = document.createElement("div");
    dialog.setAttribute("role", "dialog");
    const button = document.createElement("button");
    button.textContent = "复制登录信息";
    dialog.appendChild(button);
    document.body.appendChild(dialog);
    button.focus();

    let copiedSelection = "";
    let mountedInsideDialog = false;
    document.execCommand = vi.fn((command: string) => {
      if (command !== "copy") return false;
      const active = document.activeElement as HTMLTextAreaElement | null;
      mountedInsideDialog = Boolean(active && dialog.contains(active));
      copiedSelection = active?.value ?? "";
      return true;
    });

    await expect(copyTextToClipboard("账号：a@b.com\n初始密码：secret")).resolves.toBe(true);
    expect(mountedInsideDialog).toBe(true);
    expect(copiedSelection).toBe("账号：a@b.com\n初始密码：secret");
    expect(document.activeElement).toBe(button);
    expect(dialog.querySelector("textarea")).toBeNull();
  });

  it("writeText 拒绝时继续尝试 execCommand 降级", async () => {
    const writeText = vi.fn().mockRejectedValue(new Error("NotAllowedError"));
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    document.execCommand = vi.fn(() => true);

    await expect(copyTextOrThrow("token-123")).resolves.toBeUndefined();
    expect(document.execCommand).toHaveBeenCalledWith("copy");
  });

  it("Clipboard API 与 execCommand 均不可用时返回 false / copyTextOrThrow 抛错", async () => {
    vi.stubGlobal("navigator", {});
    await expect(copyTextToClipboard("token-123")).resolves.toBe(false);
    await expect(copyTextOrThrow("token-123")).rejects.toThrow("clipboard_unavailable");
  });
});

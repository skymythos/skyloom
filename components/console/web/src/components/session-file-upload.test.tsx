// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { extractClipboardFiles } from "../lib/clipboard-files";
import { HTTPClientError } from "../lib/http-error";
import { SessionFileCommands } from "../lib/session-file-commands";
import { SessionFileUploadDialog } from "./session-file-upload";
import type { SessionFilesAccess } from "./session-files-panel";

afterEach(() => {
  cleanup();
});

function stubAccess(uploadError?: unknown): SessionFilesAccess {
  return {
    enabled: true,
    list: vi.fn(async () => ({ files: [], total: 0 })),
    read: vi.fn(),
    commands: {
      execute: vi.fn(async (intent) => {
        if (intent.action === "upload" && uploadError) throw uploadError;
        return {} as never;
      }),
    },
  } as unknown as SessionFilesAccess;
}

describe("SessionFileUploadDialog", () => {
  it("shows exact file size when exceeding 8 MiB without duplicating a generic 上传失败 line", async () => {
    const oversized = new File(["x"], "paper.pdf", { type: "application/pdf" });
    Object.defineProperty(oversized, "size", { value: 9 * 1024 * 1024 });

    render(
      <SessionFileUploadDialog
        workspaceId="ws-1"
        conversationId="conv-1"
        files={[oversized]}
        access={stubAccess()}
        hasDraft={() => false}
        onUploaded={async () => undefined}
        onClose={vi.fn()}
      />,
    );

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("超过单文件 8 MiB 限制（当前 9.0 MiB）");
    expect(screen.queryByText("上传失败")).toBeNull();
  });

  it("explains HTTP 413 gateway body-size rejection clearly without duplicating 上传失败", async () => {
    const pdf = new File(["%PDF-1.4"], "report.pdf", { type: "application/pdf" });
    const access = stubAccess(new HTTPClientError(413, "", "Request Entity Too Large"));

    render(
      <SessionFileUploadDialog
        workspaceId="ws-1"
        conversationId="conv-1"
        files={[pdf]}
        access={access}
        hasDraft={() => false}
        onUploaded={async () => undefined}
        onClose={vi.fn()}
      />,
    );

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("HTTP 413");
    expect(screen.queryByText("上传失败")).toBeNull();
  });

  it("preserves HTTP 413 rejection through SessionFileCommands and clears pending lock for retry", async () => {
    const edit = vi.fn().mockRejectedValueOnce(new HTTPClientError(413, "", "Request Entity Too Large"));
    const commands = new SessionFileCommands("ws-413", "conv-413", {
      getControl: vi.fn(async () => ({ state: "ready", resourceId: "res-1", sourceFence: "fence-1", generation: 1 } as never)),
      edit,
      status: vi.fn(),
      reconcile: vi.fn(),
    });
    const access = {
      enabled: true,
      list: vi.fn(async () => ({ files: [], total: 0 })),
      read: vi.fn(),
      commands,
    } as unknown as SessionFilesAccess;
    const files = extractClipboardFiles({
      files: [new File([new Uint8Array([137, 80, 78, 71])], "image.png", { type: "image/png" })],
      items: [],
    } as unknown as DataTransfer);

    render(
      <SessionFileUploadDialog
        workspaceId="ws-413"
        conversationId="conv-413"
        files={files}
        access={access}
        hasDraft={() => false}
        onUploaded={async () => undefined}
        onClose={vi.fn()}
      />,
    );

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("HTTP 413");
    expect(window.sessionStorage.getItem("fusion.file-command:ws-413/conv-413")).toBeNull();
  });
});

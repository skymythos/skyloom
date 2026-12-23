// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ProjectIDEWorkspace } from "./project-ide-workspace";
import { clearSessionEditorState } from "./session-editor-state";
import { SessionFileCommands } from "../lib/session-file-commands";
import type { ProjectIDEAPI } from "../lib/project-ide-api";
import type { SessionFilesAccess } from "./session-files-panel";

afterEach(() => { cleanup(); clearSessionEditorState(); vi.restoreAllMocks(); });

it("HTML 文件从真实文件面板进入当前会话的预览并保留文件页签", async () => {
  const file = { path: "site/index.html", name: "index.html", kind: "file" as const, size: 15, modifiedAt: "", mediaType: "text/html", text: true };
  const access = {
    list: vi.fn().mockResolvedValue({ files: [file] }),
    read: vi.fn().mockResolvedValue({ file, contentBase64: btoa("<h1>Saved</h1>"), nextOffset: 14, eof: true, revision: "v1" }),
    commands: new SessionFileCommands("workspace-1", "conversation-1"),
  } as SessionFilesAccess;
  const api = {
    status: vi.fn().mockResolvedValue({ running: false, generation: 1, previewAvailable: false }),
    open: vi.fn(), command: vi.fn(), events: vi.fn(), listPreviews: vi.fn().mockResolvedValue([]), registerPreview: vi.fn(), revokePreview: vi.fn(),
  } as ProjectIDEAPI;
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><ProjectIDEWorkspace workspaceId="workspace-1" conversationId="conversation-1" projectId="project-1" active readOnly filesAccess={access} api={api} /></QueryClientProvider>);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "打开文件 index.html" }));
  await user.click(await screen.findByRole("button", { name: "预览 HTML" }));
  const frame = await screen.findByTitle("HTML 文件预览");
  expect(frame.getAttribute("src")).toBe("/__fusion_preview/workspaces/workspace-1/conversations/conversation-1/files/project/site/index.html");
  expect(api.registerPreview).not.toHaveBeenCalled();
  const openWindow = vi.spyOn(window, "open").mockReturnValue(null);
  await user.click(screen.getByRole("button", { name: "在新窗口打开预览" }));
  expect(openWindow).toHaveBeenCalledWith(frame.getAttribute("src"), "_blank", "noopener,noreferrer");
  await user.click(screen.getByRole("button", { name: "关闭文件预览" }));
  await user.click(screen.getByRole("tab", { name: "代码" }));
  expect(screen.getByRole("tab", { name: "index.html" })).toBeTruthy();
  client.clear();
});

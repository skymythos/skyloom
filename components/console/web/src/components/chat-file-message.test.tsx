// @vitest-environment jsdom

import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { promptWithWorkspaceFiles } from "./composer-files";
import { ChatImagePreview } from "./chat-file-navigation";
import { ChatFileMessage, parseChatFileMessage } from "./chat-file-message";
import { clearSessionImagePreviewCache } from "../lib/session-image-preview";
import { promptWithReferences, workspaceFilesMarker, type FileReference } from "./session-editor-state";

afterEach(() => {
  cleanup();
  clearSessionImagePreviewCache();
  vi.restoreAllMocks();
});

describe("ChatFileMessage", () => {
 it("依次解析引用快照与工作文件上下文，并在消息中以 chips 展示", () => {
  const reference: FileReference = { workspaceId: "workspace-1", conversationId: "conversation-1", scope: "inputs", path: "brief/spec.md", content: "需求快照", unsaved: false, revision: "r1" };
  const text = promptWithWorkspaceFiles(promptWithReferences("请审查这份资料", [reference]), "project-a", ["brief/spec.md", "evidence/run.log"]);

  const parsed = parseChatFileMessage(text, "workspace-1", "conversation-1");
  expect(parsed.body).toBe("请审查这份资料");
  expect(parsed.references).toEqual([reference]);
  expect(parsed.fileContext).toEqual({ repository: "project-a", paths: ["brief/spec.md", "evidence/run.log"] });

  const view = render(<ChatFileMessage text={text} workspaceId="workspace-1" conversationId="conversation-1" onReference={vi.fn()} />);
  expect(screen.getByText("请审查这份资料")).toBeTruthy();
  expect(screen.getByLabelText("任务文件上下文").textContent).toContain("仓库 · project-a");
  expect(screen.getByLabelText("任务文件上下文").textContent).toContain("资料 · brief/spec.md");
  expect(view.container.textContent).not.toContain("workingRepository");
  expect(view.container.textContent).not.toContain("materials");
  expect(view.container.textContent).not.toContain(workspaceFilesMarker.trim());
 });

 it("工作文件后缀不是受控 JSON 时保持原消息，不误拆引用快照", () => {
  const original = `用户原文${workspaceFilesMarker}{"workingRepository":"outside/project","materials":["inputs/brief.md"]}`;
  const parsed = parseChatFileMessage(original, "workspace-1", "conversation-1");

  expect(parsed.body).toBe(original);
  expect(parsed.fileContext).toBeUndefined();
  expect(parsed.references).toEqual([]);
 });

 it("启用图片预览时渲染缩略图与灯箱弹窗、支持下载并在卸载时回收 Blob URL；离线或失败时平滑回退文本标签", async () => {
  const user = userEvent.setup();
  const createObjectURL = vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:chat-img-1");
  const revokeObjectURL = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
  const anchorClick = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  const readFile = vi.fn().mockResolvedValue({
    file: { path: "photo.png", name: "photo.png", kind: "file", size: 4, modifiedAt: "", mediaType: "image/png", text: false },
    contentBase64: btoa("PNG!"),
    nextOffset: 4,
    eof: true,
  });
  const text = promptWithWorkspaceFiles("请分析这张图片", undefined, ["photo.png", "notes.md"]);

  // 未启用预览（例如云电脑未就绪）不发请求，保留文本标签
  const disabledView = render(
    <ChatImagePreview.Provider value={{ workspaceId: "workspace-1", conversationId: "conversation-1", enabled: false, readFile }}>
      <ChatFileMessage text={text} workspaceId="workspace-1" conversationId="conversation-1" onReference={vi.fn()} />
    </ChatImagePreview.Provider>,
  );
  expect(readFile).not.toHaveBeenCalled();
  expect(screen.getByText("资料 · photo.png")).toBeTruthy();
  expect(screen.getByText("资料 · notes.md")).toBeTruthy();
  disabledView.unmount();

  // 启用预览时加载缩略图、打开灯箱并支持关闭回焦与下载
  const view = render(
    <ChatImagePreview.Provider value={{ workspaceId: "workspace-1", conversationId: "conversation-1", enabled: true, readFile }}>
      <ChatFileMessage text={text} workspaceId="workspace-1" conversationId="conversation-1" onReference={vi.fn()} />
    </ChatImagePreview.Provider>,
  );
  const trigger = await screen.findByRole("button", { name: "预览图片 photo.png" });
  expect(readFile).toHaveBeenCalledWith("workspace-1", "conversation-1", "inputs", "photo.png", 0, 262144);
  expect(screen.getByText("资料 · notes.md")).toBeTruthy();

  await user.click(trigger);
  const dialog = await screen.findByRole("dialog", { name: "photo.png" });
  expect(within(dialog).getByRole("img", { name: "photo.png" })).toHaveProperty("src", "blob:chat-img-1");
  await user.click(within(dialog).getByRole("button", { name: "下载图片" }));
  expect(anchorClick).toHaveBeenCalledTimes(1);

  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(document.activeElement).toBe(trigger);

  view.unmount();
  expect(revokeObjectURL).toHaveBeenCalledWith("blob:chat-img-1");
  expect(createObjectURL).toHaveBeenCalled();

  // 读取失败时回退为文本标签
  const failedRead = vi.fn().mockRejectedValue(new Error("404"));
  render(
    <ChatImagePreview.Provider value={{ workspaceId: "workspace-1", conversationId: "conversation-1", enabled: true, readFile: failedRead }}>
      <ChatFileMessage text={promptWithWorkspaceFiles("图片缺失", undefined, ["missing.png"])} workspaceId="workspace-1" conversationId="conversation-1" onReference={vi.fn()} />
    </ChatImagePreview.Provider>,
  );
  expect(await screen.findByText("资料 · missing.png")).toBeTruthy();
 });
});

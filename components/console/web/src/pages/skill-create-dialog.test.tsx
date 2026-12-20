// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createPlatformSkillDraft, listGitConnectors, publishSkillDraft, saveSkillDraftFile, uploadSkillZip } from "../lib/http-api";
import { tryAutoInstallSkybotSkill } from "../lib/skybot-capabilities-api";
import { SkillCreateDialog } from "./skill-create-dialog";

vi.mock("../lib/http-api", () => ({
  createPlatformSkillDraft: vi.fn(),
  listGitConnectors: vi.fn().mockResolvedValue([]),
  publishSkillDraft: vi.fn(),
  saveSkillDraftFile: vi.fn(),
  saveSkillSource: vi.fn(),
  syncSkillSources: vi.fn(),
  uploadSkillZip: vi.fn(),
}));
vi.mock("../lib/skybot-capabilities-api", async (original) => ({
  ...(await original<typeof import("../lib/skybot-capabilities-api")>()),
  tryAutoInstallSkybotSkill: vi.fn().mockResolvedValue(true),
}));

async function cleanupDialog() {
  cleanup();
  // Radix 在零延迟宏任务中完成卸载回焦，须在 jsdom 恢复全局事件构造器前执行。
  await new Promise<void>((resolve) => setTimeout(resolve, 0));
}

afterEach(async () => { await cleanupDialog(); vi.resetAllMocks(); });
beforeEach(() => { vi.mocked(listGitConnectors).mockResolvedValue([]); });

const draft = { capabilityId: "skill-review", name: "review", displayName: "Review", scope: "workspace_private" as const, revision: 1, files: [] };

function renderDialog(onDraft = vi.fn()) {
  render(<QueryClientProvider client={new QueryClient()}><SkillCreateDialog workspaceId="workspace-1" owner="Owner" initialScope="workspace_private" canPublishPrivate canPublishPublic onClose={vi.fn()} onDraft={onDraft} onCatalogChanged={vi.fn()} onSynced={vi.fn()} /></QueryClientProvider>);
}

describe("Skill 创建对话框", () => {
  it.each([false, true])("清理完成前派发真实浮层的异步卸载事件（下拉框打开：%s）", async (selectOpen) => {
    const user = userEvent.setup();
    renderDialog();
    const scopes = [screen.getByRole("dialog", { name: "导入 / 同步" })];
    if (selectOpen) {
      await user.click(screen.getByRole("combobox", { name: "Skill 资源归属" }));
      scopes.push(screen.getByRole("listbox"));
    }
    const onUnmount = scopes.map((scope) => {
      const listener = vi.fn();
      scope.addEventListener("focusScope.autoFocusOnUnmount", listener, { once: true });
      return listener;
    });

    await cleanupDialog();

    for (const listener of onUnmount) expect(listener).toHaveBeenCalledOnce();
  });

  it("使用居中 44rem 对话框与资源归属下拉框", async () => {
    const user = userEvent.setup();
    renderDialog();
    const dialog = screen.getByRole("dialog", { name: "导入 / 同步" });
    expect(dialog.className).toContain("44rem");
    expect(dialog.parentElement?.className).toContain("place-items-center");
    await user.click(screen.getByRole("combobox", { name: "Skill 资源归属" }));
    expect(screen.getByRole("option", { name: "工作区" })).toBeTruthy();
    expect(screen.queryByRole("radio", { name: "个人 Skill" })).toBeNull();
  });

  it("选择 ZIP 只加入队列，点击导入后才上传", async () => {
    const user = userEvent.setup();
    renderDialog();
    await user.click(screen.getByRole("tab", { name: "ZIP 导入" }));

    const file = new File(["zip"], "review.zip", { type: "application/zip" });
    await user.upload(screen.getByLabelText("Skill ZIP 文件"), file);
    expect(uploadSkillZip).not.toHaveBeenCalled();
    expect(screen.getByText("review.zip")).toBeTruthy();
    expect(screen.getByRole("button", { name: "导入所选 ZIP" })).toBeTruthy();
  });

  it("支持从 Finder 拖拽 ZIP 文件追加导入并忽略非 ZIP 文件", async () => {
    renderDialog();
    await userEvent.setup().click(screen.getByRole("tab", { name: "ZIP 导入" }));
    const dropzone = screen.getByLabelText("Skill ZIP 文件").closest('[data-slot="file-upload"]')!;
    const zipFile = new File(["zip"], "dragged.zip", { type: "application/zip" });
    const txtFile = new File(["txt"], "notes.txt", { type: "text/plain" });
    fireEvent.dragEnter(dropzone, { dataTransfer: { files: [zipFile], dropEffect: "copy" } });
    expect(dropzone.getAttribute("data-dragging")).toBe("true");
    fireEvent.drop(dropzone, { dataTransfer: { files: [txtFile, zipFile] } });
    expect(dropzone.getAttribute("data-dragging")).toBeNull();
    expect(await screen.findByText("dragged.zip")).toBeTruthy();
    expect(screen.queryByText("notes.txt")).toBeNull();
  });

  it("可追加并移除待导入 ZIP，成功项不会在重试时重复上传", async () => {
    const user = userEvent.setup();
    vi.mocked(uploadSkillZip).mockResolvedValueOnce(draft).mockRejectedValueOnce(Object.assign(new Error("private diagnostic"), { code: "skill.import_invalid_bundle" })).mockResolvedValueOnce({ ...draft, name: "retry" });
    renderDialog();
    await user.click(screen.getByRole("tab", { name: "ZIP 导入" }));
    const input = screen.getByLabelText("Skill ZIP 文件");
    await user.upload(input, new File(["remove"], "remove.zip"));
    await user.click(screen.getByRole("button", { name: "移除 remove.zip" }));
    await user.upload(input, new File(["good"], "good.zip"));
    await user.upload(input, new File(["bad"], "bad.zip"));
    expect(uploadSkillZip).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: "导入所选 ZIP" }));
    await waitFor(() => expect(uploadSkillZip).toHaveBeenCalledTimes(2));
    expect(vi.mocked(uploadSkillZip).mock.calls.map(([request]) => request.file.name)).toEqual(["good.zip", "bad.zip"]);
    expect(await screen.findByText(/ZIP 内容不符合 Skill Bundle 规范/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "导入所选 ZIP" }));
    await waitFor(() => expect(uploadSkillZip).toHaveBeenCalledTimes(3));
    expect(vi.mocked(uploadSkillZip).mock.calls[2][0].file.name).toBe("bad.zip");
  });

  it("单文件成功仍保留结果，用户点击编辑草稿才回调", async () => {
    const user = userEvent.setup();
    const onDraft = vi.fn();
    vi.mocked(uploadSkillZip).mockResolvedValue(draft);
    renderDialog(onDraft);
    await user.click(screen.getByRole("tab", { name: "ZIP 导入" }));

    await user.upload(screen.getByLabelText("Skill ZIP 文件"), new File(["zip"], "review.zip"));
    await user.click(screen.getByRole("button", { name: "导入所选 ZIP" }));
    expect(await screen.findByRole("button", { name: "编辑" })).toBeTruthy();
    expect(onDraft).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "编辑" }));
    expect(onDraft.mock.calls[0][0]).toEqual(draft);
  });

  it("仅保留 Git 同步与 ZIP 导入页签，支持指定默认页签且不提前写入", () => {
    renderDialog();

    expect(screen.getAllByRole("tab").map(tab => tab.textContent)).toEqual(["Git 同步", "ZIP 导入"]);
    expect(screen.getByRole("tab", { name: "Git 同步" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByLabelText("Skill 显示名称")).toBeNull();
    expect(screen.queryByRole("button", { name: "打开 Assistant 创建" })).toBeNull();
    expect(createPlatformSkillDraft).not.toHaveBeenCalled();
    expect(saveSkillDraftFile).not.toHaveBeenCalled();
    expect(uploadSkillZip).not.toHaveBeenCalled();
  });

  it("Git 包含与排除路径默认折叠，按需展开且切页后保留输入", async () => {
    const user = userEvent.setup();
    renderDialog();
    expect(screen.queryByLabelText("包含路径")).toBeNull();
    await user.click(screen.getByRole("button", { name: "包含与排除路径" }));
    expect(screen.getByLabelText("包含路径")).toBeTruthy();
    expect(screen.getByLabelText("排除规则")).toBeTruthy();
    await user.type(screen.getByLabelText("包含路径"), "skills/review");
    await user.click(screen.getByRole("tab", { name: "ZIP 导入" }));
    expect(screen.getByLabelText("Skill ZIP 文件")).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "Git 同步" }));
    await user.click(screen.getByRole("button", { name: "包含与排除路径" }));
    expect((screen.getByLabelText("包含路径") as HTMLTextAreaElement).value).toBe("skills/review");
  });

  it("ZIP 导入成功后自动安装到 SkyBot，且自动安装失败不阻断导入成功状态", async () => {
    const user = userEvent.setup();
    vi.mocked(uploadSkillZip).mockResolvedValue(draft);
    vi.mocked(tryAutoInstallSkybotSkill).mockResolvedValueOnce(false);
    renderDialog();
    await user.click(screen.getByRole("tab", { name: "ZIP 导入" }));
    await user.upload(screen.getByLabelText("Skill ZIP 文件"), new File(["zip"], "review.zip"));
    await user.click(screen.getByRole("button", { name: "导入所选 ZIP" }));

    await waitFor(() => expect(tryAutoInstallSkybotSkill).toHaveBeenCalledWith("workspace-1", "skill-review"));
    expect(await screen.findByText(/1 成功 · 0 失败/)).toBeTruthy();
  });

  it("拖入文件夹或非 .zip 文件被过滤为空时显示明确错误提示", async () => {
    renderDialog();
    await userEvent.setup().click(screen.getByRole("tab", { name: "ZIP 导入" }));
    const dropzone = screen.getByLabelText("Skill ZIP 文件").closest('[data-slot="file-upload"]')!;
    fireEvent.drop(dropzone, { dataTransfer: { files: [new File(["txt"], "notes.txt", { type: "text/plain" })] } });
    expect((await screen.findByRole("alert")).textContent).toContain("仅支持 .zip 压缩包");
  });

  it("ZIP 校验通过且含版本号时自动调用 publishSkillDraft 发布正式版本", async () => {
    const user = userEvent.setup();
    const validatedDraft = { ...draft, validation: { valid: true, version: "1.2.0", errors: [], warnings: [] } };
    const publishedDraft = { ...validatedDraft, revision: 2 };
    vi.mocked(uploadSkillZip).mockResolvedValue(validatedDraft);
    vi.mocked(publishSkillDraft).mockResolvedValue({ draft: publishedDraft, capability: {} as never });
    renderDialog();
    await user.click(screen.getByRole("tab", { name: "ZIP 导入" }));
    await user.upload(screen.getByLabelText("Skill ZIP 文件"), new File(["zip"], "review.zip"));
    await user.click(screen.getByRole("button", { name: "导入所选 ZIP" }));

    await waitFor(() => expect(publishSkillDraft).toHaveBeenCalledWith({
      workspaceId: "workspace-1",
      capabilityId: "skill-review",
      expectedRevision: 1,
      version: "1.2.0",
    }));
    await waitFor(() => expect(tryAutoInstallSkybotSkill).toHaveBeenCalledWith("workspace-1", "skill-review"));
    expect(await screen.findByText(/1 成功 · 0 失败/)).toBeTruthy();
  });
});

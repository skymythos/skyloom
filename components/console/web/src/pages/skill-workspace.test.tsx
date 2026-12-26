// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { deleteSkillDraftFile, getSkillDraft, publishSkillDraft, saveSkillDraftFile, saveSkillDraft } from "../lib/http-api";
import { tryAutoInstallSkybotSkill } from "../lib/skybot-capabilities-api";
import { SkillWorkspace } from "./skill-workspace";
import type { SkillDraftView } from "../lib/types";
vi.mock("../lib/http-api", async original => ({ ...await original<typeof import("../lib/http-api")>(), getSkillDraft: vi.fn(), saveSkillDraftFile: vi.fn(), deleteSkillDraftFile: vi.fn(), saveSkillDraft: vi.fn(), publishSkillDraft: vi.fn() }));
vi.mock("../lib/skybot-capabilities-api", async original => ({ ...await original<typeof import("../lib/skybot-capabilities-api")>(), tryAutoInstallSkybotSkill: vi.fn().mockResolvedValue(true) }));
afterEach(async () => { cleanup(); await new Promise(resolve => setTimeout(resolve, 0)); vi.resetAllMocks(); });
const draft: SkillDraftView = { capabilityId: "stable-skill-id", workspaceId: "origin", name: "verification", displayName: "Verification", scope: "workspace_private", revision: 1, source: { type: "zip" }, files: [{ path: "SKILL.md", kind: "text", content: "# Verification" }] };
function setup(initialDraft = draft) {
  const onClose = vi.fn();
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false } } })}><SkillWorkspace workspaceId="viewing-workspace" initialDraft={initialDraft} onClose={onClose} /></QueryClientProvider>);
  return { user: userEvent.setup(), onClose };
}
async function makePublic(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("combobox", { name: "可见性" }));
  expect(screen.queryByRole("option", { name: /个人|私有/ })).toBeNull();
  await user.click(screen.getByRole("option", { name: "公开" }));
}
it("可见性切换只更新本地；保存时按稳定身份和来源工作区 CAS 生效", async () => {
  vi.mocked(saveSkillDraft).mockResolvedValue({ ...draft, scope: "public", revision: 2 });
  const { user } = setup();
  await makePublic(user);
  expect(saveSkillDraft).not.toHaveBeenCalled();
  expect(screen.getByRole("status").textContent).toContain("未保存");
  expect(screen.queryByRole("button", { name: /检查内容/ })).toBeNull();
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveSkillDraft).toHaveBeenCalledWith({ workspaceId: "origin", capabilityId: "stable-skill-id", expectedRevision: 1, scope: "public" }));
  expect(await screen.findByText("已保存，立即生效")).toBeTruthy();
});
it("保存失败保留可见性和文件内容，重试使用同一 CAS 且不误报成功", async () => {
  vi.mocked(saveSkillDraft).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ ...draft, scope: "public", revision: 2 });
  const { user, onClose } = setup();
  await makePublic(user);
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect((await screen.findByRole("alert")).textContent).toContain("本地更改已保留");
  expect(screen.queryByText("已保存，立即生效")).toBeNull();
  expect(screen.getByRole("combobox", { name: "可见性" }).textContent).toContain("公开");
  expect(screen.getByRole<HTMLButtonElement>("button", { name: "关闭" }).disabled).toBe(true);
  expect(onClose).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByText("已保存，立即生效")).toBeTruthy();
  expect(vi.mocked(saveSkillDraft).mock.calls.map(([request]) => request.expectedRevision)).toEqual([1, 1]);
});
it("文件新增与删除在保存时串行提交，最后修改可见性，部分失败重试延续 revision", async () => {
  const initial = { ...draft, files: [...draft.files, { path: "old.md", kind: "text" as const, content: "old" }] };
  const added = { ...initial, revision: 2, files: [...initial.files, { path: "new.md", kind: "text" as const, content: "" }] };
  const removed = { ...added, revision: 3, files: added.files.filter(file => file.path !== "old.md") };
  vi.mocked(saveSkillDraftFile).mockResolvedValue(added);
  vi.mocked(deleteSkillDraftFile).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(removed);
  vi.mocked(saveSkillDraft).mockResolvedValue({ ...removed, scope: "public", revision: 4 });
  const { user } = setup(initial);
  await user.click(screen.getByRole("button", { name: "新建文件或文件夹" }));
  await user.type(screen.getByRole("textbox", { name: "新文件路径" }), "new.md");
  await user.click(screen.getByRole("button", { name: "添加" }));
  await user.click(screen.getByRole("button", { name: "删除 old.md" }));
  await makePublic(user);
  expect(saveSkillDraftFile).not.toHaveBeenCalled(); expect(deleteSkillDraftFile).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存" }));
  await screen.findByRole("alert");
  expect(saveSkillDraftFile).toHaveBeenCalledWith(expect.objectContaining({ capabilityId: draft.capabilityId, path: "new.md", expectedRevision: 1 }));
  expect(deleteSkillDraftFile).toHaveBeenCalledWith(expect.objectContaining({ path: "old.md", expectedRevision: 2 }));
  expect(saveSkillDraft).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByText("已保存，立即生效")).toBeTruthy();
  expect(saveSkillDraftFile).toHaveBeenCalledTimes(1);
  expect(saveSkillDraft).toHaveBeenCalledWith(expect.objectContaining({ scope: "public", expectedRevision: 3 }));
});
it("文件写入成功但最终整包校验失败时不误报成功，原可见性也必须最终保存", async () => {
  const added = { ...draft, revision: 2, files: [...draft.files, { path: "new.md", kind: "text" as const, content: "" }] };
  vi.mocked(saveSkillDraftFile).mockResolvedValue(added);
  vi.mocked(saveSkillDraft).mockRejectedValueOnce(new Error("bundle invalid")).mockResolvedValueOnce({ ...added, revision: 3 });
  const { user } = setup();
  await user.click(screen.getByRole("button", { name: "新建文件或文件夹" }));
  await user.type(screen.getByRole("textbox", { name: "新文件路径" }), "new.md");
  await user.click(screen.getByRole("button", { name: "添加" }));
  await user.click(screen.getByRole("button", { name: "保存" }));
  await screen.findByRole("alert");
  expect(saveSkillDraft).toHaveBeenCalledWith({ workspaceId: "origin", capabilityId: draft.capabilityId, expectedRevision: 2, scope: "workspace_private" });
  expect(screen.queryByText("已保存，立即生效")).toBeNull();
  expect(screen.getByRole("status").textContent).toContain("未保存");
  expect(screen.getByRole<HTMLButtonElement>("button", { name: "保存" }).disabled).toBe(false);
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByText("已保存，立即生效")).toBeTruthy();
  expect(saveSkillDraftFile).toHaveBeenCalledTimes(1);
  expect(vi.mocked(saveSkillDraft).mock.calls.map(([request]) => request.expectedRevision)).toEqual([2, 2]);
});
it("二进制文件保留原始字节，保存前不请求 API", async () => {
  const file = { path: "asset.bin", kind: "binary" as const, size: 3 };
  vi.mocked(saveSkillDraftFile).mockResolvedValue({ ...draft, revision: 2, files: [...draft.files, file] });
  vi.mocked(saveSkillDraft).mockResolvedValue({ ...draft, revision: 3, files: [...draft.files, file] });
  const { user } = setup();
  await user.upload(screen.getByLabelText("上传二进制"), new File([new Uint8Array([0, 128, 255])], "asset.bin"));
  await waitFor(() => expect(screen.getByRole<HTMLButtonElement>("button", { name: "保存" }).disabled).toBe(false));
  expect(saveSkillDraftFile).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveSkillDraftFile).toHaveBeenCalledWith(expect.objectContaining({ path: "asset.bin", dataBase64: "AID/", expectedRevision: 1 })));
});
it("刷新失败不会清空未保存的可见性", async () => {
  vi.mocked(getSkillDraft).mockRejectedValue(new Error("offline"));
  const { user } = setup(); await makePublic(user);
  await user.click(screen.getByRole("button", { name: "放弃更改并刷新" }));
  expect((await screen.findByRole("alert")).textContent).toContain("刷新失败");
  expect(screen.getByRole("combobox", { name: "可见性" }).textContent).toContain("公开");
});
it.each(["/outside.md", "references\\outside.md", "../outside.md", "./outside.md", "references//outside.md", "references/../outside.md", ".git/config", "references/.git/config", "   "])("拒绝新增路径 %j，保留输入且不写入网络", async path => {
  const { user } = setup();
  await user.click(screen.getByRole("button", { name: "新建文件或文件夹" }));
  const input = screen.getByRole<HTMLInputElement>("textbox", { name: "新文件路径" });
  await user.type(input, path);
  await user.click(screen.getByRole("button", { name: "添加" }));
  expect(input.value).toBe(path);
  expect(screen.getByRole<HTMLButtonElement>("button", { name: "保存" }).disabled).toBe(true);
  expect(screen.getByRole("status").textContent).toContain("已保存，立即生效");
  expect(saveSkillDraftFile).not.toHaveBeenCalled();
  expect(deleteSkillDraftFile).not.toHaveBeenCalled();
  expect(saveSkillDraft).not.toHaveBeenCalled();
});

it("合法目录创建 .keep，显式保存时先写文件再最终整包保存", async () => {
  const added = { ...draft, revision: 2, files: [...draft.files, { path: "references/.keep", kind: "text" as const, content: "" }] };
  vi.mocked(saveSkillDraftFile).mockResolvedValue(added);
  vi.mocked(saveSkillDraft).mockResolvedValue({ ...added, revision: 3 });
  const { user } = setup();
  await user.click(screen.getByRole("button", { name: "新建文件夹" }));
  await user.type(screen.getByRole("textbox", { name: "新文件夹路径" }), " references/// ");
  await user.click(screen.getByRole("button", { name: "添加" }));
  expect(screen.getByRole("button", { name: "删除 references/.keep" })).toBeTruthy();
  expect(saveSkillDraftFile).not.toHaveBeenCalled();
  expect(saveSkillDraft).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByText("已保存，立即生效")).toBeTruthy();
  expect(saveSkillDraftFile).toHaveBeenCalledWith({ workspaceId: "origin", capabilityId: draft.capabilityId, path: "references/.keep", dataBase64: "", expectedRevision: 1 });
  expect(saveSkillDraft).toHaveBeenCalledWith({ workspaceId: "origin", capabilityId: draft.capabilityId, scope: "workspace_private", expectedRevision: 2 });
  expect(vi.mocked(saveSkillDraftFile).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(saveSkillDraft).mock.invocationCallOrder[0]);
  expect(deleteSkillDraftFile).not.toHaveBeenCalled();
});

it("二进制读取失败保留路径和可见性输入，清理读取状态后可重试保存", async () => {
  const file = new File([new Uint8Array([0, 128, 255])], "asset.bin");
  const added = { ...draft, revision: 2, files: [...draft.files, { path: "asset.bin", kind: "binary" as const, size: 3 }] };
  vi.mocked(saveSkillDraftFile).mockResolvedValue(added);
  vi.mocked(saveSkillDraft).mockResolvedValue({ ...added, scope: "public", revision: 3 });
  const read = vi.spyOn(FileReader.prototype, "readAsDataURL").mockImplementationOnce(function (this: FileReader) {
    this.dispatchEvent(new ProgressEvent("error"));
  });
  try {
    const { user } = setup();
    await makePublic(user);
    await user.click(screen.getByRole("button", { name: "新建文件或文件夹" }));
    const path = screen.getByRole<HTMLInputElement>("textbox", { name: "新文件路径" });
    await user.type(path, "notes/draft.md");
    const upload = screen.getByLabelText<HTMLInputElement>("上传二进制");
    await user.upload(upload, file);
    expect((await screen.findByRole("alert")).textContent).toContain("本地更改已保留");
    expect(path.value).toBe("notes/draft.md");
    expect(screen.getByRole("combobox", { name: "可见性" }).textContent).toContain("公开");
    expect(upload.value).toBe("");
    expect(upload.disabled).toBe(false);
    expect(screen.queryByRole("button", { name: "删除 asset.bin" })).toBeNull();
    expect(saveSkillDraftFile).not.toHaveBeenCalled();
    expect(saveSkillDraft).not.toHaveBeenCalled();
    await user.upload(upload, file);
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    expect(await screen.findByRole("button", { name: "删除 asset.bin" })).toBeTruthy();
    expect(path.value).toBe("notes/draft.md");
    expect(saveSkillDraftFile).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "保存" }));
    expect(await screen.findByText("已保存，立即生效")).toBeTruthy();
    expect(saveSkillDraftFile).toHaveBeenCalledWith({ workspaceId: "origin", capabilityId: draft.capabilityId, path: "asset.bin", dataBase64: "AID/", expectedRevision: 1 });
    expect(saveSkillDraft).toHaveBeenCalledWith({ workspaceId: "origin", capabilityId: draft.capabilityId, scope: "public", expectedRevision: 2 });
  } finally {
    read.mockRestore();
  }
});

it("Git 来源保持只读，不提供保存与文件修改", () => {
  setup({ ...draft, source: { type: "git", readonly: true } });
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect(screen.queryByRole("button", { name: "新建文件或文件夹" })).toBeNull();
  expect(screen.getByRole<HTMLButtonElement>("combobox", { name: "可见性" }).disabled).toBe(true);
});

it("存量目录条目不渲染空名文件行，删除目录仅提交一次目录删除请求", async () => {
  const withDirectory: SkillDraftView = {
    ...draft,
    files: [
      { path: "references/", kind: "directory", size: 0, executable: false },
      { path: "references/guide.md", kind: "text", content: "# Guide" },
      { path: "SKILL.md", kind: "text", content: "# Verification" },
    ],
  };
  const removed = { ...draft, revision: 2, files: [{ path: "SKILL.md", kind: "text" as const, content: "# Verification" }] };
  vi.mocked(deleteSkillDraftFile).mockResolvedValue(removed);
  vi.mocked(saveSkillDraft).mockResolvedValue({ ...removed, revision: 3 });

  const { user } = setup(withDirectory);
  expect(screen.queryByTitle("references/")).toBeNull();
  expect(screen.getByRole("code").textContent).toBe("references/guide.md");

  await user.click(screen.getByRole("button", { name: "删除 references/" }));
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByText("已保存，立即生效")).toBeTruthy();
  expect(deleteSkillDraftFile).toHaveBeenCalledTimes(1);
  expect(deleteSkillDraftFile).toHaveBeenCalledWith({
    workspaceId: "origin",
    capabilityId: draft.capabilityId,
    path: "references/",
    expectedRevision: 1,
  });
  expect(saveSkillDraft).toHaveBeenCalledWith({
    workspaceId: "origin",
    capabilityId: draft.capabilityId,
    scope: "workspace_private",
    expectedRevision: 2,
  });
});

it("新建文件输入末尾斜杠时归一为目录 .keep", async () => {
  const added = { ...draft, revision: 2, files: [...draft.files, { path: "references/.keep", kind: "text" as const, content: "" }] };
  vi.mocked(saveSkillDraftFile).mockResolvedValue(added);
  vi.mocked(saveSkillDraft).mockResolvedValue({ ...added, revision: 3 });
  const { user } = setup();
  await user.click(screen.getByRole("button", { name: "新建文件或文件夹" }));
  await user.type(screen.getByRole("textbox", { name: "新文件路径" }), "references/");
  await user.click(screen.getByRole("button", { name: "添加" }));
  expect(screen.getByRole("button", { name: "删除 references/.keep" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByText("已保存，立即生效")).toBeTruthy();
  expect(saveSkillDraftFile).toHaveBeenCalledWith({
    workspaceId: "origin",
    capabilityId: draft.capabilityId,
    path: "references/.keep",
    dataBase64: "",
    expectedRevision: 1,
  });
});

it("getSkillDraft 将服务端目录 mode 与末尾斜杠映射为 directory 类型", async () => {
  const actual = await vi.importActual<typeof import("../lib/http-api")>("../lib/http-api");
  const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(
      JSON.stringify({
        code: "ok",
        info: "ok",
        data: {
          id: "workspace_private:origin:skill:security-best-practices",
          name: "security-best-practices",
          displayName: "Security Best Practices",
          scope: "workspace_private",
          workspaceId: "origin",
          revision: 1,
          sourceKind: "zip",
          files: [
            { path: "references/", data: "", mode: 0x800001ed },
            { path: "SKILL.md", data: btoa("# Skill"), mode: 0o644, mediaType: "text/markdown" },
          ],
        },
      }),
      { status: 200, headers: { "Content-Type": "application/json" } },
    ),
  );
  try {
    const view = await actual.getSkillDraft({
      workspaceId: "origin",
      capabilityId: "workspace_private:origin:skill:security-best-practices",
    });
    expect(view.files).toEqual([
      { path: "references/", kind: "directory", size: 0, executable: false },
      { path: "SKILL.md", kind: "text", content: "# Skill", size: 7, executable: false },
    ]);
  } finally {
    fetchSpy.mockRestore();
  }
});

it("支持从快照版本发布正式 SemVer 版本并自动同步 SKILL.md frontmatter version", async () => {
  const initialDraft: SkillDraftView = {
    ...draft,
    files: [{ path: "SKILL.md", kind: "text", content: "---\nname: verification\ndescription: Verify\nversion: 1.0.0\n---\n# Verification" }],
  };
  const updatedFileDraft: SkillDraftView = {
    ...initialDraft,
    revision: 2,
    files: [{ path: "SKILL.md", kind: "text", content: "---\nname: verification\ndescription: Verify\nversion: 1.2.0\n---\n# Verification" }],
  };
  const savedDraft: SkillDraftView = { ...updatedFileDraft, revision: 3 };
  vi.mocked(saveSkillDraftFile).mockResolvedValue(updatedFileDraft);
  vi.mocked(saveSkillDraft).mockResolvedValue(savedDraft);
  vi.mocked(publishSkillDraft).mockResolvedValue({
    draft: savedDraft,
    capability: { id: "stable-skill-id", scope: "workspace_private", kind: "skill", name: "verification", displayName: "Verification", owner: "Owner", releases: [], tags: { latest: "1.2.0" }, tagRevision: 2 },
  });
  const onPublished = vi.fn();
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false } } })}>
      <SkillWorkspace workspaceId="viewing-workspace" initialDraft={initialDraft} currentVersion="0.0.0-saved.4ac6870b899a" onPublished={onPublished} onClose={vi.fn()} />
    </QueryClientProvider>,
  );

  expect(screen.queryByText("0.0.0-saved.4ac6870b899a")).toBeNull();
  await user.click(screen.getByRole("button", { name: "发布版本" }));
  const versionInput = await screen.findByLabelText<HTMLInputElement>("目标版本号");
  expect(versionInput.value).toBe("1.0.1");

  await user.clear(versionInput);
  await user.type(versionInput, "invalid");
  expect(await screen.findByText("版本号格式无效，请使用 SemVer 格式（例如 1.0.0）。")).toBeTruthy();
  expect(screen.getByRole<HTMLButtonElement>("button", { name: "确认发布" }).disabled).toBe(true);

  await user.clear(versionInput);
  await user.type(versionInput, "1.2.0");
  await user.click(screen.getByRole("button", { name: "确认发布" }));
  await waitFor(() => expect(saveSkillDraftFile).toHaveBeenCalledWith(expect.objectContaining({ path: "SKILL.md", expectedRevision: 1 })));
  await waitFor(() => expect(saveSkillDraft).toHaveBeenCalledWith({ workspaceId: "origin", capabilityId: "stable-skill-id", expectedRevision: 2, scope: "workspace_private" }));
  await waitFor(() => expect(publishSkillDraft).toHaveBeenCalledWith({ workspaceId: "origin", capabilityId: "stable-skill-id", expectedRevision: 3, version: "1.2.0" }));
  expect(onPublished).toHaveBeenCalledWith("1.2.0");
  expect(await screen.findByText("已发布版本 1.2.0")).toBeTruthy();
  await waitFor(() => expect(tryAutoInstallSkybotSkill).toHaveBeenCalledWith("viewing-workspace", "stable-skill-id"));
});

it("无 frontmatter version 时保存后自动递增已发布版本号，并精准展示 409 冲突错误", async () => {
  const noVersionDraft: SkillDraftView = {
    ...draft,
    files: [{ path: "SKILL.md", kind: "text", content: "---\nname: verification\ndescription: Verify\n---\n# Verification" }],
  };
  const savedV1: SkillDraftView = {
    ...noVersionDraft,
    revision: 2,
    files: [{ path: "SKILL.md", kind: "text", content: "---\nname: verification\ndescription: Verify\n---\n# Verification v2" }],
  };
  const savedV2: SkillDraftView = {
    ...savedV1,
    revision: 3,
    files: [{ path: "SKILL.md", kind: "text", content: "---\nname: verification\ndescription: Verify\n---\n# Verification v3" }],
  };
  vi.mocked(saveSkillDraftFile).mockResolvedValueOnce(savedV1).mockResolvedValueOnce(savedV2);
  vi.mocked(saveSkillDraft).mockResolvedValueOnce(savedV1).mockResolvedValueOnce(savedV2);
  vi.mocked(publishSkillDraft)
    .mockRejectedValueOnce(Object.assign(new Error("exists"), { code: "capability.version_exists", status: 409 }))
    .mockResolvedValueOnce({
      draft: savedV1,
      capability: { id: "stable-skill-id", scope: "workspace_private", kind: "skill", name: "verification", displayName: "Verification", owner: "Owner", releases: [], tags: { latest: "1.0.1" }, tagRevision: 2 },
    });

  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false } } })}>
      <SkillWorkspace
        workspaceId="viewing-workspace"
        initialDraft={noVersionDraft}
        currentVersion="1.0.0"
        publishedVersions={["1.0.0"]}
        onClose={vi.fn()}
      />
    </QueryClientProvider>,
  );

  await user.click(screen.getByRole("button", { name: "新建文件或文件夹" }));
  await user.type(screen.getByRole("textbox", { name: "新文件路径" }), "v2.md");
  await user.click(screen.getByRole("button", { name: "添加" }));
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByRole("button", { name: "发布正式版本" })).toBeTruthy();

  await user.click(screen.getByRole("button", { name: "发布正式版本" }));
  const versionInput = await screen.findByLabelText<HTMLInputElement>("目标版本号");
  expect(versionInput.value).toBe("1.0.1");

  await user.click(screen.getByRole("button", { name: "确认发布" }));
  expect(await screen.findByText("该版本号已存在，请输入更高的语义化版本号（例如 1.0.1）。")).toBeTruthy();

  await user.click(screen.getByRole("button", { name: "确认发布" }));
  expect(await screen.findByText("已发布版本 1.0.1")).toBeTruthy();

  await user.click(screen.getByRole("button", { name: "新建文件或文件夹" }));
  await user.type(screen.getByRole("textbox", { name: "新文件路径" }), "v3.md");
  await user.click(screen.getByRole("button", { name: "添加" }));
  await user.click(screen.getByRole("button", { name: "保存" }));
  await user.click(await screen.findByRole("button", { name: "发布正式版本" }));
  expect((await screen.findByLabelText<HTMLInputElement>("目标版本号")).value).toBe("1.0.2");
});

it("已有正式版本且存在 tags.preview 草稿快照时保留正式版本号并展示含未发布修改提示", async () => {
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false } } })}>
      <SkillWorkspace
        workspaceId="viewing-workspace"
        initialDraft={draft}
        currentVersion="0.0.0-saved.abc123def456"
        publishedVersions={["1.0.0"]}
        onClose={vi.fn()}
      />
    </QueryClientProvider>,
  );
  expect(screen.getByText("1.0.0")).toBeTruthy();
  expect(screen.getByText("含未发布修改")).toBeTruthy();
  expect(screen.getByText(/线上正式版本为 1\.0\.0/)).toBeTruthy();
  expect(screen.queryByText("草稿快照 · 未发布")).toBeNull();
  await user.click(screen.getByRole("button", { name: "发布正式版本" }));
  expect((await screen.findByLabelText<HTMLInputElement>("目标版本号")).value).toBe("1.0.1");
});

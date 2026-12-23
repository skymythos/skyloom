import { beforeEach, describe, expect, it, vi } from "vitest";
import { createFromAssistant } from "./marketplace-creation-api";
import { createMarketplaceAssetDraft, createPlatformSkillDraft, getSkillDraft, saveSkillDraft, saveSkillDraftFile } from "./http-api";
import type { SkillDraftView } from "./types";
vi.mock("./http-api", () => ({ createMarketplaceAssetDraft: vi.fn(), createPlatformSkillDraft: vi.fn(), getSkillDraft: vi.fn(), saveSkillDraft: vi.fn(), saveSkillDraftFile: vi.fn() }));
const source = '---\nname: review\ndescription: 检查代码\n---\n\n# 审查\n保留中文。';
const input = { kind: "skill" as const, scope: "workspace" as const, workspaceId: "ws", id: "request-1", source };
const draft: SkillDraftView = { capabilityId: "cap-1", name: "review", displayName: "review", revision: 1, scope: "workspace_private", files: [] };
beforeEach(() => { vi.resetAllMocks(); vi.mocked(createPlatformSkillDraft).mockResolvedValue(draft); vi.mocked(getSkillDraft).mockResolvedValue(draft); vi.mocked(saveSkillDraftFile).mockResolvedValue({ ...draft, revision: 2 });vi.mocked(saveSkillDraft).mockResolvedValue({ ...draft, revision: 3 }); });
describe("Marketplace assistant real API boundary", () => {
  it("创建后保存完整 Skill 文件，再走既有正式保存，不将草稿回执冒充完成", async () => {
    const accept = vi.fn();const result = await createFromAssistant(input, "用户", undefined, accept);
    expect(createPlatformSkillDraft).toHaveBeenCalledWith({ workspaceId: "ws", scope: "workspace_private", name: "review", displayName: "review", owner: "用户", idempotencyKey: "request-1" });
    const call = vi.mocked(saveSkillDraftFile).mock.calls[0][0];
    expect(new TextDecoder().decode(Uint8Array.from(atob(call.dataBase64), value => value.charCodeAt(0)))).toBe(source);
    expect(call.expectedRevision).toBe(1);expect(saveSkillDraft).toHaveBeenCalledWith({ workspaceId: "ws", capabilityId: "cap-1", expectedRevision: 2, scope: "workspace_private" });
    expect(result.href).toBe("/w/ws/marketplace/skills/cap-1?edit=1");expect(accept).toHaveBeenCalledTimes(3);
  });
  it("文件保存失败保留真实回执，重试不创建第二个 Skill", async () => {
    vi.mocked(saveSkillDraftFile).mockRejectedValueOnce(new Error("file failed"));let retained: SkillDraftView | undefined;
    const accept = (value: SkillDraftView) => { retained = value; };
    await expect(createFromAssistant(input, "用户", undefined, accept)).rejects.toThrow("file failed");
    expect(retained).toBe(draft);expect(saveSkillDraft).not.toHaveBeenCalled();
    await createFromAssistant(input, "用户", retained, accept);expect(createPlatformSkillDraft).toHaveBeenCalledTimes(1);
  });
  it("分步保存重试不能改写已建立 Skill 的名称和范围", async () => {
    await expect(createFromAssistant({ ...input, scope: "public" }, "用户", draft, vi.fn())).rejects.toThrow("marketCreate.locked");
    expect(saveSkillDraftFile).not.toHaveBeenCalled();
  });
  it.each(["flow", "worknode"] as const)("%s 使用市场权威创建接口与稳定幂等键，保留用户选定范围", async kind => {
    const content = { apiVersion: "fusion.io/v1alpha1", kind: kind === "flow" ? "Flow" : "WorkNode", metadata: { name: "review" }, spec: kind === "flow" ? { title: "审查", worknodes: [] } : { title: "审查", prompt: "核对变更" } };
    vi.mocked(createMarketplaceAssetDraft).mockResolvedValue({ id: "asset-1", name: "review" } as never);
    const result = await createFromAssistant({ ...input, kind, scope: "public", source: JSON.stringify(content) }, "用户", undefined, vi.fn());
    expect(createMarketplaceAssetDraft).toHaveBeenCalledWith({ kind, name: "review", displayName: "审查", content, scope: "public", workspaceId: "ws", idempotencyKey: "request-1" });
    expect(result.href).toBe("/w/ws/marketplace/templates/asset-1?edit=1");expect(createPlatformSkillDraft).not.toHaveBeenCalled();
  });
  it("保存结果未知但服务器已有相同正文时，重读版本并继续最终保存，不重复写文件", async () => {
    const latest = { ...draft, revision: 2, files: [{ path: "SKILL.md", kind: "text" as const, content: source }] };
    vi.mocked(getSkillDraft).mockResolvedValue(latest);
    await createFromAssistant(input, "用户", draft, vi.fn());
    expect(saveSkillDraftFile).not.toHaveBeenCalled();expect(createPlatformSkillDraft).not.toHaveBeenCalled();
    expect(saveSkillDraft).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 2 }));
  });
  it("发现其他人的并发修改时不覆盖，保留 CAS 冲突", async () => {
    vi.mocked(getSkillDraft).mockResolvedValue({ ...draft, revision: 2, files: [{ path: "SKILL.md", kind: "text", content: "其他编辑" }] });
    await expect(createFromAssistant(input, "用户", draft, vi.fn())).rejects.toThrow("marketCreate.retryConflict");
    expect(saveSkillDraftFile).not.toHaveBeenCalled();expect(saveSkillDraft).not.toHaveBeenCalled();
  });
  it("非法内容在任何写请求之前失败", async () => {
    await expect(createFromAssistant({ ...input, source: "invalid" }, "用户", undefined, vi.fn())).rejects.toThrow();expect(createPlatformSkillDraft).not.toHaveBeenCalled();expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  });
  it("大块中文正文编码不触发参数栈溢出", async () => { const long = source + "汉字".repeat(80000);await createFromAssistant({ ...input, source: long }, "用户", undefined, vi.fn());expect(vi.mocked(saveSkillDraftFile).mock.calls[0][0].dataBase64.length).toBeGreaterThan(300000); });
});

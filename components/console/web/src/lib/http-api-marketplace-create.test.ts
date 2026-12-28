import { afterEach, expect, it, vi } from "vitest";
import { createPlatformSkillDraft, createMarketplaceAssetDraft, deleteFlowDefinition, listSkillDrafts, saveMarketplaceAssetDraft, saveSkillDraft, uploadSkillDraftArchive } from "./http-api";

afterEach(() => vi.unstubAllGlobals());

function respond(data: unknown, extra: Record<string, unknown> = {}) {
  const fetch = vi.fn().mockImplementation(async () => new Response(JSON.stringify({ code: "ok", info: "", data, ...extra }), { status: 200, headers: { "Content-Type": "application/json" } }));
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

it("生成协议保留当前范围、目标范围、来源工作区与保存 CAS", async () => {
  const fetch = respond({ id: "asset", scope: "public" });
  const input = { assetId: "asset", scope: "workspace" as const, targetScope: "public" as const, workspaceId: "origin", expectedRevision: 3, content: { description: "Saved content" } };
  await saveMarketplaceAssetDraft(input);
  expect(fetch.mock.calls[0][0]).toBe("/api/v1/marketplace/asset-save-draft");
  expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual(input);
});

it("Skill 最终保存传递两级范围且保留稳定来源和作者身份", async () => {
  const audit = { createdAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-05T00:00:00Z", updatedBy: "last-editor" };
  const draft = { ...audit, id: "stable-skill", workspaceId: "origin", ownerUserId: "author", scope: "public", name: "review", displayName: "Review", revision: 8, sourceKind: "platform", files: [] };
  const fetch = respond(draft);
  const input = { workspaceId: "origin", capabilityId: draft.id, expectedRevision: 7, scope: "public" as const };
  expect(await saveSkillDraft(input)).toMatchObject({ ...audit, capabilityId: draft.id, workspaceId: "origin", ownerUserId: "author", revision: 8 });
  expect(fetch.mock.calls[0][0]).toBe("/api/v1/capability/skill-draft-save");
  expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual(input);
  respond([{ ...draft, owner: "Author", updatedAt: "2026-11-05T00:00:00Z" }], { total: 1 });
  expect(await listSkillDrafts({ workspaceId: "consumer" })).toEqual([expect.objectContaining({ ...audit, workspaceId: "origin", ownerUserId: "author" })]);
});

it("Flow 统一删除使用两个真实修订并通过生成操作映射", async () => {
  const fetch = respond({ deleted: true });
  const input = { workspaceId: "origin", name: "review", expectedDraftRevision: 4, expectedTagRevision: 6 };
  await deleteFlowDefinition(input);
  expect(fetch.mock.calls[0][0]).toBe("/api/v1/flow/delete");
  expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual(input);
});

it("createMarketplaceAssetDraft 将调用方提供的幂等键写入真实 HTTP 请求头", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "ok", info: "", data: { id: "asset" } }), { status: 200, headers: { "Content-Type": "application/json" } }));
  vi.stubGlobal("fetch", fetch);
  await createMarketplaceAssetDraft({ kind: "agent", name: "fusion-reviewer", displayName: "Fusion 审查员", content: {}, scope: "workspace", workspaceId: "workspace-a", idempotencyKey: "retry-key" });
  expect(fetch).toHaveBeenCalledWith("/api/v1/marketplace/asset-create", expect.objectContaining({ method: "POST", headers: expect.objectContaining({ "Idempotency-Key": "retry-key" }) }));
});

it("创建工作区资源时传递维护 Workspace，保留同一个创建合同", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "ok", info: "", data: { id: "asset", scope: "workspace", releases: [] } }), { status: 201, headers: { "Content-Type": "application/json" } }));
  vi.stubGlobal("fetch", fetch);
  await createMarketplaceAssetDraft({ kind: "agent", name: "fusion-reviewer", displayName: "Fusion 审查员", content: {}, scope: "workspace", workspaceId: "workspace-a", idempotencyKey: "draft-key" });
  expect(fetch).toHaveBeenCalledWith("/api/v1/marketplace/asset-create", expect.objectContaining({ method: "POST", body: JSON.stringify({ kind: "agent", name: "fusion-reviewer", displayName: "Fusion 审查员", content: {}, scope: "workspace", workspaceId: "workspace-a" }) }));
});


it("Assistant Skill 创建重试复用调用方的 HTTP 幂等键且不写入请求正文", async () => {
  const fetch = respond({ id: "skill", name: "review", scope: "workspace_private", revision: 1, files: [] });
  await createPlatformSkillDraft({ workspaceId: "ws", scope: "workspace_private", name: "review", displayName: "review", owner: "Member", idempotencyKey: "skill-create-stable" });
  expect(fetch.mock.calls[0][1].headers["Idempotency-Key"]).toBe("skill-create-stable");
  expect(JSON.parse(fetch.mock.calls[0][1].body)).not.toHaveProperty("idempotencyKey");
});

it("uploadSkillDraftArchive 将幂等键写入请求头并映射返回的 Skill 草稿", async () => {
  const fetch = respond({
    id: "workspace_private:ws:skill:review",
    name: "review",
    displayName: "review",
    scope: "workspace_private",
    workspaceId: "ws",
    revision: 1,
    sourceKind: "zip",
    files: [{ path: "SKILL.md", data: btoa("# Review"), mode: 0o644, mediaType: "text/markdown" }],
  });
  const result = await uploadSkillDraftArchive({
    workspaceId: "ws",
    scope: "workspace_private",
    name: "review",
    displayName: "review",
    owner: "Alice",
    filename: "review.zip",
    archiveBase64: "c2tpbGw=",
    idempotencyKey: "skill-upload-stable",
  });
  expect(fetch.mock.calls[0][0]).toBe("/api/v1/capability/skill-draft-upload-zip");
  expect(fetch.mock.calls[0][1].headers["Idempotency-Key"]).toBe("skill-upload-stable");
  expect(JSON.parse(fetch.mock.calls[0][1].body)).not.toHaveProperty("idempotencyKey");
  expect(result).toMatchObject({
    capabilityId: "workspace_private:ws:skill:review",
    name: "review",
    scope: "workspace_private",
    files: [{ path: "SKILL.md", kind: "text", content: "# Review" }],
  });
});

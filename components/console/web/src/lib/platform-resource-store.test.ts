// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ClientDraftScope } from "./client-draft-scope";
import { PlatformResourceStore, platformResourceStore } from "./platform-resource-store";
import type { ChatActionProposal } from "./types";

export const resourceProposal = (patch: Partial<ChatActionProposal> = {}): ChatActionProposal => ({
  id: "origin", kind: "resource.create", workspaceId: "ws", userId: "owner", conversationId: "conversation", turnId: "turn", summary: "Create Skill", revision: 1, status: "pending", payload: { resourceKind: "skill", draftId: "origin", baseRevision: 0, scope: "workspace", source: "initial" }, createdAt: "2026-11-17T00:00:00Z", updatedAt: "2026-11-17T00:00:00Z", ...patch,
});

beforeEach(() => sessionStorage.clear());
describe("平台资源草稿存储", () => {
  it("关闭侧栏保留正文，重开和刷新恢复；本地完成不冒充服务端核验", () => {
    const scope = new ClientDraftScope("owner", "ws");
    const store = new PlatformResourceStore(scope, "draft", sessionStorage);
    store.sync([resourceProposal()]);
    store.edit("origin", "manual"); store.close();
    expect(store.getSnapshot()).toMatchObject({ activeId: undefined, drafts: [{ source: "manual", revision: 2 }] });
    store.open("origin");
    store.created("origin", { resourceKind: "skill", resourceId: "real" });
    expect(new PlatformResourceStore(scope, "draft", sessionStorage).getSnapshot().drafts[0]).toMatchObject({ status: "receipt_pending", result: { resourceId: "real" } });
    store.sync([resourceProposal({ status: "applied", revision: 2, result: { resourceKind: "skill", resourceId: "real", link: "/w/ws/marketplace" } })]);
    expect(store.getSnapshot().drafts[0].status).toBe("complete");
    expect(new PlatformResourceStore(scope, "draft", sessionStorage).getSnapshot().drafts[0].status).toBe("receipt_pending");
  });
  it("保存期间冻结新候选，结束后接收；表单解锁不解开仍在请求的回执", () => {
    const store = new PlatformResourceStore(new ClientDraftScope("owner", "ws"), "draft", sessionStorage);
    store.sync([resourceProposal()]); store.busy("origin", true);
    const candidate = resourceProposal({ id: "next", payload: { ...resourceProposal().payload, baseRevision: 1, source: "suggested" } });
    store.sync([candidate]);
    store.close(); store.open("other");
    expect(store.getSnapshot().activeId).toBe("origin");
    expect(store.getSnapshot().drafts[0].source).toBe("initial");
    store.busy("origin", true, "receipt"); store.busy("origin", false);
    expect(store.getSnapshot().busy).toEqual(["origin"]);
    store.busy("origin", false, "receipt"); store.sync([candidate]);
    expect(store.getSnapshot().drafts[0].source).toBe("suggested");
  });
  it("服务端乱序返回时先恢复首个草稿，再应用后续建议", () => {
    const store = new PlatformResourceStore(new ClientDraftScope("owner", "ws"), "draft", sessionStorage);
    store.sync([resourceProposal({ id: "next", payload: { ...resourceProposal().payload, baseRevision: 1, source: "later" } }), resourceProposal()]);
    expect(store.getSnapshot().drafts[0]).toMatchObject({ source: "later", revision: 2 });
  });
  it("切换用户/会话隔离，访问失效清掉同一作用域的历史草稿并阻断迟到回调", () => {
    const scope = new ClientDraftScope("owner", "ws");
    const store = platformResourceStore(scope, "owner", "conversation");
    store.sync([resourceProposal()]);
    expect(platformResourceStore(scope, "owner", "other").getSnapshot().drafts).toEqual([]);
    sessionStorage.setItem("fusion-platform-resource:owner:ws:unopened", "private");
    scope.clear(); store.created("origin", { resourceKind: "skill", resourceId: "late" });
    expect(store.getSnapshot().drafts).toEqual([]);
    expect(sessionStorage.getItem("fusion-platform-resource:owner:ws:unopened")).toBeNull();
    scope.activate();
    const renewed = platformResourceStore(scope, "owner", "conversation");
    expect(renewed).not.toBe(store);
    renewed.sync([resourceProposal()]);
    expect(renewed.getSnapshot().drafts).toHaveLength(1);
  });
  it("存储故障保留内存草稿并报告，普通轮询不重新打开已关闭侧栏", () => {
    const storage = { getItem: () => "broken", setItem: vi.fn(() => { throw new Error("quota"); }) } as unknown as Storage;
    const store = new PlatformResourceStore(new ClientDraftScope("owner", "ws"), "draft", storage);
    store.sync([resourceProposal()]); store.close(); store.sync([resourceProposal()]);
    expect(store.getSnapshot()).toMatchObject({ activeId: undefined, storageFailed: true });
    expect(store.getSnapshot().drafts).toHaveLength(1);
  });
});

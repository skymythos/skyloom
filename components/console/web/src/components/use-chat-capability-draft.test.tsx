// @vitest-environment jsdom
import type { PropsWithChildren } from "react";
import { act, cleanup, render, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { promptReferenceKey } from "../lib/prompt-capability-reference";
import { useChatCapabilityDraft } from "./use-chat-capability-draft";
import { WorkspaceChatDraftProvider, useWorkspaceChatDraftStore } from "./workspace-chat-draft-provider";

afterEach(cleanup);

const firstSkill = { capabilityId: "skill-1", releaseVersion: "1.0.0" };
const secondSkill = { capabilityId: "skill-2", releaseVersion: "2.0.0" };
const mcp = {
  environmentId: "environment-1",
  artifacts: [{ kind: "mcp" as const, id: "mcp-1", version: "1.0.0", templateVersion: "1.0.0" }],
};

function wrapper({ children }: PropsWithChildren) {
  return <WorkspaceChatDraftProvider>{children}</WorkspaceChatDraftProvider>;
}

function useSharedDraft(key: string) {
  const store = useWorkspaceChatDraftStore();
  return { ...useChatCapabilityDraft(key, store), store };
}

describe("useChatCapabilityDraft", () => {
  it.each([false, true])("作用域立即隔离且切回恢复（共享 Store：%s）", (shared) => {
    const { result, rerender } = renderHook(({ scope }) => {
      const store = useWorkspaceChatDraftStore();
      return useChatCapabilityDraft(scope, shared ? store : undefined);
    }, { initialProps: { scope: "owner-1/workspace-1/conversation-1" }, wrapper });
    act(() => { result.current.setSkills([firstSkill]); result.current.setMCP(mcp); });
    rerender({ scope: "owner-2/workspace-1/conversation-1" });
    expect(result.current.skills).toEqual([]);
    expect(result.current.mcp).toBeUndefined();
    act(() => result.current.setSkills([secondSkill]));
    rerender({ scope: "owner-1/workspace-1/conversation-1" });
    expect(result.current.skills).toEqual([firstSkill]);
    expect(result.current.mcp).toEqual(mcp);
    rerender({ scope: "owner-2/workspace-1/conversation-1" });
    expect(result.current.skills).toEqual([secondSkill]);
    expect(result.current.mcp).toBeUndefined();
  });

  it("同一批次连续函数式更新保留两个字段，清空二者删除 key", () => {
    const { result } = renderHook(() => useSharedDraft("scope"), { wrapper });
    act(() => {
      result.current.setSkills(previous => [...previous, firstSkill]);
      result.current.setSkills(previous => [...previous, secondSkill]);
      result.current.setMCP(() => ({ ...mcp, artifacts: [] }));
      result.current.setMCP(previous => previous && { ...previous, artifacts: mcp.artifacts });
    });
    expect(result.current.skills).toEqual([firstSkill, secondSkill]);
    expect(result.current.mcp).toEqual(mcp);
    act(() => result.current.setSkills([]));
    expect(result.current.store?.capabilityDrafts.scope).toEqual({ skills: [], mcp });
    act(() => result.current.setMCP(undefined));
    expect(result.current.store?.capabilityDrafts).toEqual({});
  });

  it("切换目标合并已有 Skill 与同环境 MCP 引用，来源清理且目标原选择保留", () => {
    const page = renderHook(({ scope }) => useSharedDraft(scope), { initialProps: { scope: "source" }, wrapper });
    const otherArtifact = { ...mcp.artifacts[0], id: "mcp-2" };
    act(() => page.result.current.store!.setCapabilityDrafts(() => ({
      source: { skills: [firstSkill], mcp },
      target: { skills: [secondSkill], mcp: { ...mcp, artifacts: [otherArtifact] } },
    })));
    act(() => page.result.current.move("target"));
    page.rerender({ scope: "target" });
    expect(page.result.current.skills).toEqual([secondSkill, firstSkill]);
    expect(page.result.current.mcp).toEqual({ ...mcp, artifacts: [otherArtifact, ...mcp.artifacts] });
    expect(page.result.current.store!.capabilityDrafts.source).toBeUndefined();
  });

  it("目标已选同一 Skill 的其他版本时不覆盖，来源版本仍可恢复", () => {
    const page = renderHook(({ scope }) => useSharedDraft(scope), { initialProps: { scope: "source" }, wrapper });
    const targetSkill = { ...firstSkill, releaseVersion: "2.0.0" };
    act(() => page.result.current.store!.setCapabilityDrafts(() => ({ source: { skills: [firstSkill] }, target: { skills: [targetSkill] } })));
    act(() => page.result.current.move("target"));
    page.rerender({ scope: "target" });
    expect(page.result.current.skills).toEqual([targetSkill]);
    page.rerender({ scope: "source" });
    expect(page.result.current.skills).toEqual([firstSkill]);
  });

  it("不同 MCP 环境不合并，并保留来源选择供返回原草稿", () => {
    const page = renderHook(({ scope }) => useSharedDraft(scope), { initialProps: { scope: "source" }, wrapper });
    act(() => page.result.current.store!.setCapabilityDrafts(() => ({
      source: { skills: [firstSkill], mcp },
      target: { skills: [], mcp: { ...mcp, environmentId: "environment-2" } },
    })));
    act(() => page.result.current.move("target"));
    page.rerender({ scope: "target" });
    expect(page.result.current.skills).toEqual([firstSkill]);
    expect(page.result.current.mcp?.environmentId).toBe("environment-2");
    page.rerender({ scope: "source" });
    expect(page.result.current.mcp).toEqual(mcp);
  });

  it("清理另一作用域不会丢失现有草稿", () => {
    const { result, rerender } = renderHook(({ scope }) => useSharedDraft(scope), { initialProps: { scope: "a" }, wrapper });
    act(() => result.current.setSkills([firstSkill]));
    rerender({ scope: "b" });
    act(() => { result.current.setSkills([]); result.current.setMCP(undefined); });
    expect(result.current.store?.capabilityDrafts).toEqual({ a: { skills: [firstSkill] } });
  });

  it("删除已授权 Skill 后按稳定 key 恢复，重复恢复不重复添加", () => {
    const { result } = renderHook(() => useSharedDraft("scope"), { wrapper });
    const identity = promptReferenceKey({ kind: "skill", id: firstSkill.capabilityId, version: firstSkill.releaseVersion });
    act(() => result.current.setSkills([firstSkill]));
    act(() => result.current.setSkills([]));
    expect(result.current.skills).toEqual([]);
    act(() => { result.current.restore([identity]); result.current.restore([identity]); });
    expect(result.current.skills).toEqual([firstSkill]);
  });

  it("同环境恢复已授权 MCP，保留固定版本、templateVersion 与其他选择", () => {
    const { result } = renderHook(() => useSharedDraft("scope"), { wrapper });
    const approved = { ...mcp, artifacts: [{ ...mcp.artifacts[0], templateVersion: "template-2026-10" }] };
    const other = { kind: "mcp" as const, id: "other-mcp", version: "3.0.0", templateVersion: "other-template" };
    const identity = promptReferenceKey({ kind: "mcp", id: approved.artifacts[0].id, version: approved.artifacts[0].version });
    act(() => result.current.setMCP(approved));
    act(() => result.current.setMCP({ environmentId: approved.environmentId, artifacts: [other] }));
    act(() => { result.current.restore([identity]); result.current.restore([identity]); });
    expect(result.current.mcp).toEqual({ environmentId: approved.environmentId, artifacts: [other, approved.artifacts[0]] });
  });

  it("切换环境后不能通过旧 MCP 回执恢复之前环境的引用", () => {
    const { result } = renderHook(() => useSharedDraft("scope"), { wrapper });
    const identity = promptReferenceKey({ kind: "mcp", id: mcp.artifacts[0].id, version: mcp.artifacts[0].version });
    act(() => result.current.setMCP(mcp));
    act(() => result.current.setMCP({ environmentId: "environment-2", artifacts: [] }));
    act(() => result.current.restore([identity]));
    expect(result.current.mcp).toEqual({ environmentId: "environment-2", artifacts: [] });
  });

  it("切换作用域清空回执历史，当前与旧 restore 都不能带入其他作用域引用", () => {
    const { result, rerender } = renderHook(({ scope }) => useSharedDraft(scope), { initialProps: { scope: "a" }, wrapper });
    const identities = [
      promptReferenceKey({ kind: "skill", id: firstSkill.capabilityId, version: firstSkill.releaseVersion }),
      promptReferenceKey({ kind: "mcp", id: mcp.artifacts[0].id, version: mcp.artifacts[0].version }),
    ];
    act(() => { result.current.setSkills([firstSkill]); result.current.setMCP(mcp); });
    act(() => { result.current.setSkills([]); result.current.setMCP(undefined); });
    const staleRestore = result.current.restore;
    rerender({ scope: "b" });
    act(() => { result.current.restore(identities); staleRestore(identities); });
    expect(result.current.skills).toEqual([]);
    expect(result.current.mcp).toBeUndefined();
    rerender({ scope: "a" });
    act(() => result.current.restore(identities));
    expect(result.current.skills).toEqual([]);
    expect(result.current.mcp).toBeUndefined();
  });

  it("未知 key 与未经授权的版本不添加引用", () => {
    const { result } = renderHook(() => useSharedDraft("scope"), { wrapper });
    act(() => { result.current.setSkills([firstSkill]); result.current.setMCP(mcp); });
    act(() => { result.current.setSkills([]); result.current.setMCP(undefined); });
    act(() => result.current.restore([
      "unknown",
      promptReferenceKey({ kind: "skill", id: firstSkill.capabilityId, version: "unapproved" }),
      promptReferenceKey({ kind: "mcp", id: mcp.artifacts[0].id, version: "unapproved" }),
    ]));
    expect(result.current.skills).toEqual([]);
    expect(result.current.mcp).toBeUndefined();
    expect(result.current.store?.capabilityDrafts).toEqual({});
  });

  it("子组件重挂载仍从同一 Provider 恢复草稿", () => {
    let latest: ReturnType<typeof useSharedDraft> | undefined;
    function Probe() { latest = useSharedDraft("scope"); return null; }
    const { rerender } = render(<WorkspaceChatDraftProvider><Probe key="first" /></WorkspaceChatDraftProvider>);
    act(() => { latest?.setSkills([firstSkill]); latest?.setMCP(mcp); });
    rerender(<WorkspaceChatDraftProvider><Probe key="second" /></WorkspaceChatDraftProvider>);
    expect(latest?.skills).toEqual([firstSkill]);
    expect(latest?.mcp).toEqual(mcp);
  });

  it("Provider 重挂载清空且正文 Store 兼容", () => {
    const useDrafts = () => {
      const store = useWorkspaceChatDraftStore();
      return { first: useChatCapabilityDraft("scope", store), second: useChatCapabilityDraft("scope", store), store };
    };
    const first = renderHook(useDrafts, { wrapper });
    act(() => {
      first.result.current.first.setSkills([firstSkill]);
      first.result.current.first.setMCP(mcp);
      first.result.current.store?.setDrafts(previous => ({ ...previous, scope: "正文" }));
    });
    expect(first.result.current.second.skills).toEqual([firstSkill]);
    expect(first.result.current.store?.drafts).toEqual({ scope: "正文" });
    first.unmount();
    const second = renderHook(useDrafts, { wrapper });
    expect(second.result.current.first.skills).toEqual([]);
    expect(second.result.current.first.mcp).toBeUndefined();
    expect(second.result.current.store?.drafts).toEqual({});
  });
});

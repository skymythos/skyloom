// @vitest-environment jsdom
import { act, cleanup, render, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import {
  WorkspaceChatDraftProvider,
  useChatDraftMetadata,
  useWorkspaceChatDraftStore,
  useWorkspaceChatNonTextDraftStore,
  useWorkspaceChatTextDraftChannel,
} from "./workspace-chat-draft-provider";

const candidate = { assetId: "reviewer", releaseVersion: "1.2.0", displayName: "审查员" };
const mention = { employeeId: "employee", agentAssetId: "", releaseVersion: "", displayName: "员工", description: "检查", scope: "已雇佣" };
afterEach(cleanup);

describe("聊天草稿的未发送选择", () => {
  it.each([false, true])("作用域隔离、切回恢复和移除选择均保留正文（共享：%s）", shared => {
    const page = renderHook(({ key }) => {
      const store = useWorkspaceChatDraftStore();
      return { ...useChatDraftMetadata(key, shared ? store : undefined), store };
    }, { initialProps: { key: "workspace-a/new" }, wrapper: WorkspaceChatDraftProvider });
    act(() => {
      page.result.current.update(() => ({ employeeId: "employee", agentCandidate: candidate, mention }));
      page.result.current.store!.setDrafts(() => ({ "workspace-a/new": "未发送正文" }));
    });
    page.rerender({ key: "workspace-b/new" });
    expect(page.result.current.metadata).toEqual({});
    page.rerender({ key: "workspace-a/new" });
    expect(page.result.current.metadata).toEqual({ employeeId: "employee", agentCandidate: candidate, mention });
    act(() => page.result.current.update(() => ({})));
    expect(page.result.current.metadata).toEqual({});
    expect(page.result.current.store!.drafts["workspace-a/new"]).toBe("未发送正文");
  });

  it("独立点名草稿在会话切换后恢复，取消后清除", () => {
    const page = renderHook(({ key }) => useChatDraftMetadata(key), { initialProps: { key: "chat-a" } });
    act(() => page.result.current.update(() => ({ mention })));
    page.rerender({ key: "chat-b" });
    expect(page.result.current.metadata.mention).toBeUndefined();
    page.rerender({ key: "chat-a" });
    expect(page.result.current.metadata.mention).toEqual(mention);
    act(() => page.result.current.update(current => ({ ...current, mention: undefined })));
    expect(page.result.current.metadata).toEqual({});
  });

  it("切换协作目标合并来源和目标选择，不清除其他草稿", () => {
    const page = renderHook(({ key }) => {
      const store = useWorkspaceChatDraftStore();
      return { ...useChatDraftMetadata(key, store), store };
    }, { initialProps: { key: "source" }, wrapper: WorkspaceChatDraftProvider });
    act(() => page.result.current.store!.setMetadataDrafts(() => ({ source: { employeeId: "employee" }, target: { agentCandidate: candidate }, other: { employeeId: "other" } })));
    act(() => page.result.current.move("target"));
    page.rerender({ key: "target" });
    expect(page.result.current.metadata).toEqual({ employeeId: "employee", agentCandidate: candidate });
    expect(page.result.current.store!.metadataDrafts.source).toBeUndefined();
    expect(page.result.current.store!.metadataDrafts.other).toEqual({ employeeId: "other" });
  });

  it("Provider 生命周期结束后不恢复其他账号的未发送选择", () => {
    const first = renderHook(() => useChatDraftMetadata("scope", useWorkspaceChatDraftStore()), { wrapper: WorkspaceChatDraftProvider });
    act(() => first.result.current.update(() => ({ employeeId: "employee", agentCandidate: candidate, mention })));
    first.unmount();
    const second = renderHook(() => useChatDraftMetadata("scope", useWorkspaceChatDraftStore()), { wrapper: WorkspaceChatDraftProvider });
    expect(second.result.current.metadata).toEqual({});
  });

  it("更新输入草稿通道时，仅订阅非文本草稿的消费者与外层 Shell 保持零重渲染", () => {
    let nonTextRenderCount = 0;
    let compatRenderCount = 0;
    let triggerDraft!: (text: string) => void;
    function NonTextConsumer() {
      nonTextRenderCount++;
      useWorkspaceChatNonTextDraftStore();
      const channel = useWorkspaceChatTextDraftChannel()!;
      triggerDraft = (text) => channel.setDrafts((current) => ({ ...current, "w/new": text }));
      return null;
    }
    function CompatConsumer() {
      compatRenderCount++;
      const store = useWorkspaceChatDraftStore();
      return <output data-testid="compat-draft">{store?.drafts["w/new"] ?? ""}</output>;
    }
    const { getByTestId } = render(
      <WorkspaceChatDraftProvider>
        <NonTextConsumer />
        <CompatConsumer />
      </WorkspaceChatDraftProvider>,
    );
    expect(nonTextRenderCount).toBe(1);
    expect(compatRenderCount).toBe(1);
    act(() => { triggerDraft("a"); });
    act(() => { triggerDraft("ab"); });
    act(() => { triggerDraft("abc"); });
    expect(nonTextRenderCount).toBe(1);
    expect(compatRenderCount).toBe(4);
    expect(getByTestId("compat-draft").textContent).toBe("abc");
  });
});

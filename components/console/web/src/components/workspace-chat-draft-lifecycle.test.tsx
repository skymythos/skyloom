// @vitest-environment jsdom
import { StrictMode, useEffect } from "react";
import { act, cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConsoleStateProvider, useConsoleStateTopicMode } from "./console-state-provider";
import { WorkspaceChatDraftProvider, useChatDraftMetadata, useWorkspaceChatDraftStore, type WorkspaceChatDraftStore } from "./workspace-chat-draft-provider";
import { useChatCapabilityDraft } from "./use-chat-capability-draft";
import { useChatMessageReference } from "./use-chat-message-reference";

let client: QueryClient;
let streams: ReadableStreamDefaultController<Uint8Array>[];
let store: WorkspaceChatDraftStore;
let metadata: ReturnType<typeof useChatDraftMetadata>;
let capabilities: ReturnType<typeof useChatCapabilityDraft>;
let messages: ReturnType<typeof useChatMessageReference>;
let recheckAccess: (() => void) | undefined;
const candidate = { assetId: "reviewer", releaseVersion: "1.2.0", displayName: "审查员" };
const repositories = [{ id: "repo", connectorId: "github", repository: "https://github.com/fixture/repo.git", directoryName: "custom-name" }];
const message = { conversationId: "conversation", messageId: "message", role: "assistant" as const, text: "private reference", truncated: false };
function Probe({ draftKey = "conversation", noOpEffect = false }: { draftKey?: string; noOpEffect?: boolean }) {
  store = useWorkspaceChatDraftStore()!;
  metadata = useChatDraftMetadata(draftKey, store);
  capabilities = useChatCapabilityDraft(draftKey, store);
  messages = useChatMessageReference(draftKey, store);
  recheckAccess = useConsoleStateTopicMode("chat.conversations").recheckAccess;
  // 与兼容入口导入相同：依赖 setter 的 effect 允许空操作，不能持续引发 Provider 更新。
  useEffect(() => { if (noOpEffect) store.setDrafts(current => current); }, [noOpEffect, store]);
  return <output data-testid="drafts">{JSON.stringify({ drafts: store.drafts, capabilities: store.capabilityDrafts, references: store.messageReferenceDrafts, metadata: store.metadataDrafts, quickChatDrafts: store.quickChatDrafts, repositoryDrafts: store.repositoryDrafts })}</output>;
}
function Shell({ userId = "A", workspaceId = "w", draftKey = "conversation", visible = true, noOpEffect = false }: { userId?: string; workspaceId?: string; draftKey?: string; visible?: boolean; noOpEffect?: boolean }) {
  return <QueryClientProvider client={client}><ConsoleStateProvider userId={userId} workspaceId={workspaceId}><WorkspaceChatDraftProvider>{visible && <Probe draftKey={draftKey} noOpEffect={noOpEffect} />}</WorkspaceChatDraftProvider></ConsoleStateProvider></QueryClientProvider>;
}
function seed() {
  act(() => {
    store.setDrafts(current => ({ ...current, conversation: "private body" }));
    store.setQuickChatDrafts(() => ({ cloud: "quick-token" }));
    store.setRepositoryDrafts(() => ({ "quick-token": repositories }));
    capabilities.setSkills([{ capabilityId: "skill", releaseVersion: "1.0.0" }]);
    messages.setReference(message);
    metadata.update(() => ({ employeeId: "unsent-employee", agentCandidate: candidate }));
  });
}
function expectEmpty() {
  expect(JSON.parse(screen.getByTestId("drafts").textContent!)).toEqual({ drafts: {}, capabilities: {}, references: {}, metadata: {}, quickChatDrafts: {}, repositoryDrafts: {} });
}
function lateWrites(oldStore: WorkspaceChatDraftStore, oldMetadata: typeof metadata, oldCapabilities: typeof capabilities, oldMessages: typeof messages) {
  act(() => {
    oldStore.setDrafts(() => ({ conversation: "late private body" }));
    oldStore.setQuickChatDrafts(() => ({ cloud: "late-token" }));
    oldStore.setRepositoryDrafts(() => ({ "late-token": repositories }));
    oldStore.setMetadataDrafts(() => ({ conversation: { employeeId: "late-employee", agentCandidate: candidate } }));
    oldMetadata.update(() => ({ employeeId: "late-employee" }));
    oldMetadata.move("another");
    oldCapabilities.setSkills([{ capabilityId: "late-skill", releaseVersion: "1.0.0" }]);
    oldMessages.setReference(message);
  });
}
async function frame(type: string, payload: Record<string, unknown>) {
  await act(async () => {
    streams.at(-1)!.enqueue(new TextEncoder().encode(`event: ${type}\ndata: ${JSON.stringify({ eventId: "event", type, resourceId: "", revision: "1", payload })}\n\n`));
  });
}
beforeEach(() => {
  streams = [];
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  vi.stubGlobal("fetch", vi.fn().mockImplementation(() => Promise.resolve(new Response(new ReadableStream<Uint8Array>({ start(controller) { streams.push(controller); } }), { headers: { "Content-Type": "text/event-stream" } }))));
});
afterEach(() => { cleanup(); client.clear(); vi.unstubAllGlobals(); });

it("真实祖先 owner 在撤权时清聊天草稿和仓库选择，恢复访问后旧 setter 和 metadata 回调仍失效", async () => {
  render(<Shell />);
  seed();
  const oldStore = store, oldMetadata = metadata, oldCapabilities = capabilities, oldMessages = messages;
  await frame("state.access-revoked", { scope: "workspace" });
  expectEmpty();
  lateWrites(oldStore, oldMetadata, oldCapabilities, oldMessages);
  seed();
  expectEmpty();
  await act(async () => { recheckAccess?.(); });
  await frame("state.ready", { modes: {}, versions: {} });
  seed();
  const recovered = screen.getByTestId("drafts").textContent;
  expect(store.drafts.conversation).toBe("private body");
  expect(store.metadataDrafts.conversation).toEqual({ employeeId: "unsent-employee", agentCandidate: candidate });
  lateWrites(oldStore, oldMetadata, oldCapabilities, oldMessages);
  expect(screen.getByTestId("drafts").textContent).toBe(recovered);
});

it.each(["workspace", "identity"])("切换 %s 清未发送内容且旧回调不能写入新 owner", async kind => {
  const view = render(<Shell />);
  seed();
  const oldStore = store, oldMetadata = metadata, oldCapabilities = capabilities, oldMessages = messages;
  view.rerender(<Shell workspaceId={kind === "workspace" ? "other" : "w"} userId={kind === "identity" ? "B" : "A"} />);
  expectEmpty();
  lateWrites(oldStore, oldMetadata, oldCapabilities, oldMessages);
  expectEmpty();
  seed();
  expect(store.drafts.conversation).toBe("private body");
  view.rerender(<Shell />);
  expectEmpty();
});

it("StrictMode 中 setter 稳定，切页和切会话保留内容，空更新 effect 不持续重渲染", () => {
  const view = render(<StrictMode><Shell noOpEffect /></StrictMode>);
  seed();
  const oldSetter = store.setDrafts, oldMetadataSetter = store.setMetadataDrafts;
  const values = screen.getByTestId("drafts").textContent;
  view.rerender(<StrictMode><Shell draftKey="other" noOpEffect /></StrictMode>);
  expect(metadata.metadata).toEqual({});
  expect(store.setDrafts).toBe(oldSetter);
  expect(store.setMetadataDrafts).toBe(oldMetadataSetter);
  view.rerender(<StrictMode><Shell visible={false} noOpEffect /></StrictMode>);
  view.rerender(<StrictMode><Shell noOpEffect /></StrictMode>);
  expect(screen.getByTestId("drafts").textContent).toBe(values);
  act(() => oldSetter(current => ({ ...current, other: "still active" })));
  expect(store.drafts.other).toBe("still active");
});

it("退出卸载后原 Provider 内容不再恢复，旧回调不能影响重新登录的 Provider", () => {
  const first = render(<Shell />);
  seed();
  const oldStore = store, oldMetadata = metadata, oldCapabilities = capabilities, oldMessages = messages;
  first.unmount();
  render(<Shell />);
  lateWrites(oldStore, oldMetadata, oldCapabilities, oldMessages);
  expectEmpty();
});

import { expect, it } from "vitest";
import { ClientDraftScope } from "./client-draft-scope";
import { skybotImportReturn, skybotImportStore } from "./skybot-import-draft";

it("返回只接受当前用户与工作区中成功导入的 MCP，清理后失效", () => {
  const scope = new ClientDraftScope("alice", "ws");
  const store = skybotImportStore(scope, "alice");
  store.update({ source: { items: [
    { id: "one", source: "codex", kind: "mcp", name: "one", mcp: { transport: "http" } },
    { id: "failed", source: "codex", kind: "mcp", name: "failed", mcp: { transport: "http" } },
    { id: "skill", source: "codex", kind: "skill", name: "skill", archiveBase64: "YQ==" },
  ] }, results: { one: { assetId: "mcp-1" }, failed: { assetId: "mcp-2", error: new Error("failed") }, skill: { assetId: "skill-1" } } });
  const params = new URLSearchParams({ connector: "mcp:mcp-1", from: "skybot-import" });
  const draft = store.snapshot();
  expect(skybotImportReturn(scope, "alice", "ws", params)).toBe("/w/ws/my-ai?section=skybot&tab=import&importKind=mcp&importStatus=imported");
  expect(store.snapshot()).toBe(draft);
  expect(skybotImportReturn(scope, "bob", "ws", params)).toBeUndefined();
  expect(skybotImportReturn(scope, "alice", "other", params)).toBeUndefined();
  expect(skybotImportReturn(scope, "alice", "ws", new URLSearchParams({ connector: "mcp:mcp-2", from: "skybot-import" }))).toBeUndefined();
  expect(skybotImportReturn(scope, "alice", "ws", new URLSearchParams({ connector: "mcp:skill-1", from: "skybot-import" }))).toBeUndefined();
  expect(skybotImportReturn(scope, "alice", "ws", new URLSearchParams({ connector: "mcp:mcp-1", from: "other" }))).toBeUndefined();
  const capture = scope.capture();
  scope.clear();
  expect(capture()).toBe(false);
  expect(store.state.source).toBeUndefined();
  expect(Object.keys(store.state.results)).toHaveLength(0);
  expect(skybotImportReturn(scope, "alice", "ws", params)).toBeUndefined();
});

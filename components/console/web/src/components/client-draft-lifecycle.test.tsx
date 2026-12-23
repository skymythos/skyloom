// @vitest-environment jsdom
import { webcrypto } from "node:crypto";
import { StrictMode } from "react";
import { act, cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConsoleStateProvider, useConsoleStateTopicMode } from "./console-state-provider";
import { useSessionEditor, type EditorDocument } from "./session-editor-state";
import { addTaskWorkspaceReference, useTaskWorkspaceReferences, validateTaskWorkspaceReferences } from "../lib/task-workspace-references";
import type { TaskWorkspaceTarget } from "../lib/task-workspace-api";

const request = vi.hoisted(() => vi.fn());
vi.mock("../lib/task-workspace-api", () => ({
  taskWorkspaceRequest: request,
  taskTargetKey: (target: TaskWorkspaceTarget) => JSON.stringify(target),
}));
let client: QueryClient;
let streams: ReadableStreamDefaultController<Uint8Array>[];
let editor: ReturnType<typeof useSessionEditor>;
let references: ReturnType<typeof useTaskWorkspaceReferences>;
let recheckAccess: (() => void) | undefined;
const file = { path: "main.ts", name: "main.ts", kind: "file" as const, size: 4, modifiedAt: "2026-09-08T00:00:00Z", text: true };
const selection = { workspaceId: "w", conversationId: "c", scope: "project" as const, path: "main.ts", content: "selected private text", revision: "v1", unsaved: true };
const targetFor = (workspaceId = "w", sessionId = "c"): TaskWorkspaceTarget => ({ workspaceId, taskId: "task", workNodeId: "stage", attempt: 1, executionGeneration: 1, runtimeGeneration: 1, sessionId });
function document(text: string): EditorDocument {
  return { instance: {}, key: "project/main.ts", scope: "project", file, text, base: "base", editable: true, revision: "v1" };
}
function Probe({ workspaceId, conversationId }: { workspaceId: string; conversationId: string }) {
  editor = useSessionEditor(workspaceId, conversationId);
  references = useTaskWorkspaceReferences(targetFor(workspaceId, conversationId));
  recheckAccess = useConsoleStateTopicMode("chat.conversations").recheckAccess;
  return <><output data-testid="editor">{editor.documents.map(doc => doc.text).join(",")}</output><output data-testid="references">{references.references.map(row => row.content).join(",")}</output></>;
}
function Shell({ userId = "A", workspaceId = "w", conversationId = "c", visible = true }: { userId?: string; workspaceId?: string; conversationId?: string; visible?: boolean }) {
  return <QueryClientProvider client={client}><ConsoleStateProvider userId={userId} workspaceId={workspaceId}>{visible && <Probe workspaceId={workspaceId} conversationId={conversationId} />}</ConsoleStateProvider></QueryClientProvider>;
}
function write(text: string) { act(() => { editor.update(() => ({ documents: [document(text)], active: "project/main.ts" })); }); }
async function seed() {
  write("private draft");
  await act(async () => { await addTaskWorkspaceReference(targetFor(), "code", selection); });
}
function expectEmpty() {
  expect(screen.getByTestId("editor").textContent).toBe("");
  expect(screen.getByTestId("references").textContent).toBe("");
}
function unloadPrevented() {
  const event = new Event("beforeunload", { cancelable: true });
  window.dispatchEvent(event);
  return event.defaultPrevented;
}
async function frame(type: string, payload: Record<string, unknown>) {
  await act(async () => {
    streams.at(-1)!.enqueue(new TextEncoder().encode(`event: ${type}\ndata: ${JSON.stringify({ eventId: "event", type, resourceId: "", revision: "1", payload })}\n\n`));
  });
}
beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  streams = [];
  vi.stubGlobal("crypto", webcrypto);
  vi.stubGlobal("fetch", vi.fn().mockImplementation(() => Promise.resolve(new Response(new ReadableStream<Uint8Array>({ start(controller) { streams.push(controller); } }), { headers: { "Content-Type": "text/event-stream" } }))));
});
afterEach(() => { cleanup(); client.clear(); vi.unstubAllGlobals(); vi.clearAllMocks(); });

it("StrictMode 重建 effect 后仍能编辑；同身份切页与切会话保留两类草稿", async () => {
  const view = render(<StrictMode><Shell /></StrictMode>);
  await seed();
  expect(unloadPrevented()).toBe(true);
  view.rerender(<StrictMode><Shell conversationId="other" /></StrictMode>);
  expectEmpty();
  write("other draft");
  view.rerender(<StrictMode><Shell visible={false} /></StrictMode>);
  view.rerender(<StrictMode><Shell /></StrictMode>);
  expect(screen.getByTestId("editor").textContent).toBe("private draft");
  expect(screen.getByTestId("references").textContent).toBe(selection.content);
  view.rerender(<StrictMode><Shell conversationId="other" /></StrictMode>);
  expect(screen.getByTestId("editor").textContent).toBe("other draft");
});

it("身份变化清内容并拒绝旧回调；回到原身份也不能复活旧草稿", async () => {
  const view = render(<Shell />);
  await seed();
  const oldEditor = editor, oldReferences = references, oldRows = references.references;
  view.rerender(<Shell userId="B" />);
  expectEmpty();
  expect(unloadPrevented()).toBe(false);
  act(() => {
    oldEditor.update(() => ({ documents: [document("late old-user read")], active: "project/main.ts" }));
    oldReferences.useSnapshot(0, true);
    oldReferences.remove(0);
    oldReferences.clearSent(oldRows);
  });
  expectEmpty();
  await expect(validateTaskWorkspaceReferences(oldRows)).rejects.toMatchObject({ silent: true });
  write("new user draft");
  view.rerender(<Shell userId="A" />);
  expectEmpty();
});

it("Workspace 变化只结束旧草稿作用域，偏好保留", async () => {
  window.localStorage.setItem("fusion-theme", "dark");
  const view = render(<Shell />);
  await seed();
  view.rerender(<Shell workspaceId="other" />);
  expectEmpty();
  write("new workspace draft");
  view.rerender(<Shell />);
  expectEmpty();
  expect(window.localStorage.getItem("fusion-theme")).toBe("dark");
});

it("Shell 卸载清理生产内存和卸载提醒，旧编辑响应不能重新写回", async () => {
  const view = render(<Shell />);
  await seed();
  const old = editor;
  view.unmount();
  expect(unloadPrevented()).toBe(false);
  act(() => { old.update(() => ({ documents: [document("late response")], active: "project/main.ts" })); });
  render(<Shell />);
  expectEmpty();
});

it("撤权立即清内容并禁写，显式重新鉴权后可产生新草稿但旧回调仍失效", async () => {
  render(<Shell />);
  await seed();
  const old = editor;
  await frame("state.access-revoked", { scope: "workspace" });
  expectEmpty();
  expect(unloadPrevented()).toBe(false);
  write("unauthorized draft");
  await expect(addTaskWorkspaceReference(targetFor(), "code", selection)).rejects.toMatchObject({ silent: true });
  expectEmpty();
  await act(async () => { recheckAccess?.(); });
  await frame("state.ready", { modes: {}, versions: {} });
  write("authorized again");
  await act(async () => { await addTaskWorkspaceReference(targetFor(), "code", selection); });
  act(() => { old.update(() => ({ documents: [document("stale")], active: "project/main.ts" })); });
  expect(screen.getByTestId("editor").textContent).toBe("authorized again");
  expect(screen.getByTestId("references").textContent).toBe(selection.content);
});

it("选区摘要在身份变化后才返回时，不得把旧正文加入新用户引用", async () => {
  let finish!: (hash: ArrayBuffer) => void;
  vi.stubGlobal("crypto", { subtle: { digest: () => new Promise<ArrayBuffer>(resolve => { finish = resolve; }) } });
  const view = render(<Shell />);
  const adding = addTaskWorkspaceReference(targetFor(), "code", selection);
  const rejected = expect(adding).rejects.toMatchObject({ silent: true });
  view.rerender(<Shell userId="B" />);
  await act(async () => { finish(new ArrayBuffer(32)); await rejected; });
  expectEmpty();
});

it("发送前文件版本读取遇到撤权时拒绝完成，即使响应版本相符", async () => {
  render(<Shell />);
  await seed();
  let finish!: (value: unknown) => void;
  request.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  const validating = validateTaskWorkspaceReferences(references.references);
  const rejected = expect(validating).rejects.toMatchObject({ silent: true });
  await frame("state.access-revoked", { scope: "workspace" });
  await act(async () => { finish({ payload: { revision: "v1" } }); await rejected; });
  expectEmpty();
});

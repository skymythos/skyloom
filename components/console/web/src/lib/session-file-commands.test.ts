// @vitest-environment jsdom
import { webcrypto } from "node:crypto";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "./http-api";
import { FileCommandError, SessionFileCommands, type SessionFileIntent } from "./session-file-commands";
import type { ChatSessionFileEditControl, ChatSessionFileEditResult } from "../api/generated/models";

const editingRights = vi.hoisted(() => ({ acquire: vi.fn(), release: vi.fn(), renew: vi.fn() }));
vi.mock("./http-api", () => ({ acquireSessionFileEditControl: editingRights.acquire, editChatSessionFile: vi.fn(), getSessionFileEditControl: vi.fn(), getSessionFileEditStatus: vi.fn(), reconcileSessionFileEdit: vi.fn(), releaseSessionFileEditControl: editingRights.release, renewSessionFileEditControl: editingRights.renew }));
const idle: ChatSessionFileEditControl = { resourceId: "resource", sourceFence: "source", generation: 7, fence: 0, state: "ready" };
const result = (phase: ChatSessionFileEditResult["phase"] = "completed"):ChatSessionFileEditResult => ({ resourceId: "resource", requestId: "request", phase, path: "a.ts", revision: "next", updatedAt: new Date().toISOString() });
let commands: SessionFileCommands;
let intent: SessionFileIntent;
let detach: (() => void) | undefined;
let count = 0;
beforeEach(() => {
  vi.clearAllMocks(); sessionStorage.clear(); vi.stubGlobal("crypto", webcrypto);
  vi.spyOn(navigator, "onLine", "get").mockReturnValue(true);
  intent = { workspaceId: `w-${++count}`, conversationId: "conversation", scope: "inputs", action: "write", path: "a.ts", revision: "before", contentBase64: "ZHJhZnQ=" };
  commands = new SessionFileCommands(intent.workspaceId, intent.conversationId);
  vi.mocked(api.getSessionFileEditControl).mockResolvedValue(idle);
  vi.mocked(api.editChatSessionFile).mockResolvedValue(result());
});
afterEach(async () => { detach?.(); detach = undefined; await Promise.resolve(); vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

it("使用当前工作区版本发送文件命令，双击只发一个原请求", async () => {
  let finish!: (value: ReturnType<typeof result>) => void;
  vi.mocked(api.editChatSessionFile).mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }));
  const first = commands.execute(intent);
  const second = commands.execute(intent);
  expect(second).toBe(first);
  await vi.waitFor(() => expect(api.editChatSessionFile).toHaveBeenCalledTimes(1));
  expect(api.editChatSessionFile).toHaveBeenCalledWith(expect.objectContaining({ ...intent, generation: 7, sourceFence: "source", requestId: expect.any(String) }));
  expect(vi.mocked(api.editChatSessionFile).mock.calls[0][0]).not.toHaveProperty("grantId");
  expect(vi.mocked(api.editChatSessionFile).mock.calls[0][0]).not.toHaveProperty("fence");
  expect(editingRights.acquire).not.toHaveBeenCalled();
  finish(result()); await first;
});

it("POST响应丢失只查询原requestId，不重放磁盘动作", async () => {
  vi.mocked(api.editChatSessionFile).mockRejectedValueOnce(new Error("lost response"));
  vi.mocked(api.getSessionFileEditStatus).mockResolvedValue(result());
  await expect(commands.execute(intent)).resolves.toMatchObject({ phase: "completed" });
  const sent = vi.mocked(api.editChatSessionFile).mock.calls[0][0];
  expect(api.getSessionFileEditStatus).toHaveBeenCalledWith(expect.objectContaining({ requestId: sent.requestId }));
  expect(api.editChatSessionFile).toHaveBeenCalledTimes(1);
});

it("自动核对匹配后使用已核实版本确认保存，保留unknown历史且不重放", async () => {
  vi.mocked(api.editChatSessionFile).mockRejectedValueOnce(new Error("lost response"));
  vi.mocked(api.getSessionFileEditStatus).mockResolvedValue(result("unknown"));
  vi.mocked(api.reconcileSessionFileEdit).mockResolvedValue({ ...result("unknown"), reconciliation: "matched", revision: "verified" });
  await expect(commands.execute(intent)).resolves.toMatchObject({ phase: "unknown", reconciliation: "matched", revision: "verified" });
  expect(api.editChatSessionFile).toHaveBeenCalledTimes(1);
  expect(sessionStorage.getItem(`fusion.file-command:${intent.workspaceId}/${intent.conversationId}`)).toBeNull();
});

it("断线保留原ID；页面恢复与用户重试均先核对，不生成第二个POST", async () => {
  vi.mocked(api.editChatSessionFile).mockRejectedValue(new Error("offline"));
  vi.mocked(api.getSessionFileEditStatus).mockRejectedValue(new Error("offline"));
  await expect(commands.execute(intent)).rejects.toBeInstanceOf(FileCommandError);
  const original = vi.mocked(api.editChatSessionFile).mock.calls[0][0].requestId;
  const persisted = sessionStorage.getItem(`fusion.file-command:${intent.workspaceId}/${intent.conversationId}`)!;
  expect(persisted).toContain(original);
  expect(persisted).not.toContain(intent.contentBase64);
  vi.mocked(api.getSessionFileEditStatus).mockResolvedValue(result());
  await commands.refresh();
  await expect(commands.execute(intent)).resolves.toMatchObject({ phase: "completed" });
  expect(api.editChatSessionFile).toHaveBeenCalledTimes(1);
});

it("status404通过服务端封存未受理请求并保留原工作区版本", async () => {
  vi.mocked(api.editChatSessionFile).mockRejectedValueOnce(Object.assign(new Error("stale"), { status: 409, code: "workspace.grant_stale" }));
  vi.mocked(api.getSessionFileEditStatus).mockRejectedValue(Object.assign(new Error("missing"), { status: 404 }));
  vi.mocked(api.reconcileSessionFileEdit).mockResolvedValue({ ...result("rejected"), code: "not_started" });
  await expect(commands.execute(intent)).rejects.toMatchObject({ code: "workspace.not_started" });
  expect(api.reconcileSessionFileEdit).toHaveBeenCalledWith(expect.objectContaining({ resourceId: idle.resourceId, generation: idle.generation, sourceFence: idle.sourceFence }));
  expect(api.editChatSessionFile).toHaveBeenCalledTimes(1);
  expect(sessionStorage.getItem(`fusion.file-command:${intent.workspaceId}/${intent.conversationId}`)).toBeNull();
});

it("未受理结果已告知调用者后，下一次显式保存可发起新命令", async () => {
  vi.mocked(api.editChatSessionFile).mockRejectedValueOnce(new Error("lost before acceptance"));
  vi.mocked(api.getSessionFileEditStatus).mockRejectedValueOnce(Object.assign(new Error("missing"), { status: 404 }));
  vi.mocked(api.reconcileSessionFileEdit).mockResolvedValueOnce({ ...result("rejected"), code: "not_started" });
  await expect(commands.execute(intent)).rejects.toMatchObject({ code: "workspace.not_started" });
  await expect(commands.execute(intent)).resolves.toMatchObject({ phase: "completed" });
  const sent = vi.mocked(api.editChatSessionFile).mock.calls;
  expect(sent).toHaveLength(2);
  expect(sent[1][0].requestId).not.toBe(sent[0][0].requestId);
});

it("每10秒只读核对工作区，离线不发新写，恢复重新核对", async () => {
  await commands.execute(intent);
  vi.useFakeTimers(); detach = commands.attach();
  await vi.advanceTimersByTimeAsync(10_000);
  expect(editingRights.renew).not.toHaveBeenCalled();
  vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
  window.dispatchEvent(new Event("offline"));
  await expect(commands.execute({ ...intent, contentBase64: "bmV3" })).rejects.toMatchObject({ code: "workspace.offline" });
  expect(api.editChatSessionFile).toHaveBeenCalledTimes(1);
  vi.spyOn(navigator, "onLine", "get").mockReturnValue(true);
  window.dispatchEvent(new Event("online"));
  await vi.advanceTimersByTimeAsync(0);
  expect(commands.snapshot().connected).toBe(true);
});

it("unknown自动核对；用户明确接纳后仍保留unknown结果", async () => {
  vi.mocked(api.editChatSessionFile).mockResolvedValue(result("unknown"));
  await expect(commands.execute(intent)).rejects.toMatchObject({ receipt: { phase: "unknown" } });
  vi.mocked(api.getSessionFileEditStatus).mockResolvedValue(result("unknown"));
  vi.mocked(api.reconcileSessionFileEdit).mockResolvedValue({ ...result("unknown"), reconciliation: "conflict" });
  await commands.refresh();
  expect(commands.snapshot().pending?.reconciliation).toBe("conflict");
  vi.mocked(api.reconcileSessionFileEdit).mockResolvedValue({ ...result("unknown"), reconciliation: "adopted" });
  await commands.adoptCurrent();
  expect(api.reconcileSessionFileEdit).toHaveBeenLastCalledWith(expect.objectContaining({ resolution: "adopt_current" }));
  expect(commands.snapshot().pending).toMatchObject({ phase: "unknown", reconciliation: "adopted" });
});

it("工作区不可用时拒绝保存，不调用编辑权接口", async () => {
  vi.mocked(api.getSessionFileEditControl).mockResolvedValue({ ...idle, state: "unavailable" });
  await expect(commands.execute(intent)).rejects.toBeInstanceOf(FileCommandError);
  expect(api.editChatSessionFile).not.toHaveBeenCalled();
  expect(editingRights.acquire).not.toHaveBeenCalled();
});

it("卸载面板只停止观察，保留pending且不影响其他工作区动作", async () => {
  vi.mocked(api.editChatSessionFile).mockRejectedValue(new Error("lost"));
  vi.mocked(api.getSessionFileEditStatus).mockRejectedValue(new Error("offline"));
  await expect(commands.execute(intent)).rejects.toBeInstanceOf(FileCommandError);
  const persisted = sessionStorage.getItem(`fusion.file-command:${intent.workspaceId}/${intent.conversationId}`);
  commands.attach()();
  expect(sessionStorage.getItem(`fusion.file-command:${intent.workspaceId}/${intent.conversationId}`)).toBe(persisted);
  expect(editingRights.release).not.toHaveBeenCalled();
});

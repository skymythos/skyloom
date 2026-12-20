// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TaskWorkspaceScope } from "../api/generated/models";
import { resumeTaskWorkspace, ResumePendingError } from "./task-workspace-resume";

const scope: TaskWorkspaceScope = { workspaceId: "ws", taskId: "resume-task", workNodeId: "review", attempt: 2, executionGeneration: 9, runtimeGeneration: 3, sessionId: "session-2" };
const checkpoint = { id: "checkpoint-9", sha256: "a".repeat(64) };
const response = (data: unknown, status = 200) => new Response(JSON.stringify(status >= 400 ? { code: "not_found", info: "missing" } : { code: "ok", info: "", data }), { status });
const targetEnvelope = { target: scope, area: "code", payload: {} };

afterEach(() => { vi.unstubAllGlobals(); sessionStorage.clear(); });

function setup(options: { statuses?: unknown[]; firstStatus?: unknown; laterStatus?: unknown; failPost?: boolean; scope?: TaskWorkspaceScope } = {}) {
  const calls: Array<{ url: string; init?: RequestInit; body?: Record<string, unknown> }> = [];
  let statusCount = 0;
  const fetchMock = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
    const parsed = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ url: String(url), init, body: parsed });
    if (String(url).startsWith("/api/v1/task/workspace")) return response({ ...targetEnvelope, target: options.scope ?? scope });
    if (String(url).startsWith("/api/v1/worknode/resume")) {
      if (options.failPost) throw new TypeError("response lost after acceptance");
      return response({ accepted: true, commandId: init?.headers && new Headers(init.headers).get("Idempotency-Key") });
    }
    if (String(url).startsWith("/api/v1/task/recovery-get")) {
      const statusValue = options.statuses?.[statusCount] ?? (statusCount === 0 ? options.firstStatus ?? options.laterStatus : options.laterStatus);
      statusCount++;
      if (!statusValue) throw new Error("unexpected recovery status request");
      const commandId = new URL(String(url), "http://console.test").searchParams.get("commandId");
      const taskId = new URL(String(url), "http://console.test").searchParams.get("taskId");
      return response({ ...(statusValue as Record<string, unknown>), commandId, taskId });
    }
    throw new Error(`unexpected URL ${String(url)}`);
  });
  vi.stubGlobal("fetch", fetchMock);
  return { fetchMock, calls };
}

const applied = (commandId: string, taskId = scope.taskId, receipt?: unknown) => ({ commandId, taskId, status: "applied", expectedGeneration: 9, receipt: receipt ?? { generation: 10, checkpoint } });
const pending = (commandId: string) => ({ commandId, taskId: scope.taskId, status: "pending", expectedGeneration: 9 });
const input = (overrides: Record<string, unknown> = {}) => ({ workspaceId: scope.workspaceId, taskId: scope.taskId, workNodeId: scope.workNodeId, text: "Continue", expectedAttempt: scope.attempt, expectedExecutionGeneration: scope.executionGeneration, expectedRuntimeGeneration: scope.runtimeGeneration, expectedSessionId: scope.sessionId, ...overrides });

function isolated(taskId: string) {
  const taskScope = { ...scope, taskId, workspaceId: `ws-${taskId}` };
  const taskInput = { workspaceId: taskScope.workspaceId, taskId: taskScope.taskId, workNodeId: taskScope.workNodeId, expectedAttempt: taskScope.attempt, expectedExecutionGeneration: taskScope.executionGeneration, expectedRuntimeGeneration: taskScope.runtimeGeneration, expectedSessionId: taskScope.sessionId, text: "Continue" };
  return { taskScope, taskInput };
}

describe("Task workspace resume facade", () => {
  it("resolves the exact scope, persists a stable command key, and returns only after a checkpoint receipt", async () => {
    const { taskScope, taskInput } = isolated("resolved");
    const { calls } = setup({ laterStatus: applied("unused"), scope: taskScope });
    await resumeTaskWorkspace(taskInput);

    const resolveCall = calls.find(call => call.body?.operation === "resolve");
    const resumeCall = calls.find(call => call.url.startsWith("/api/v1/worknode/resume"));
    const statusCall = calls.find(call => call.url.startsWith("/api/v1/task/recovery-get"));
    expect(resolveCall?.body).toMatchObject({ target: { workspaceId: taskInput.workspaceId, taskId: taskInput.taskId, workNodeId: taskInput.workNodeId }, area: "code", operation: "resolve" });
    expect(resumeCall?.body).toMatchObject({ workspaceId: taskInput.workspaceId, taskId: taskInput.taskId, workNodeId: taskInput.workNodeId, expectedAttempt: scope.attempt, expectedExecutionGeneration: scope.executionGeneration, expectedRuntimeGeneration: scope.runtimeGeneration, expectedSessionId: scope.sessionId });
    expect(resumeCall?.body).not.toHaveProperty("conversationId");
    expect(resumeCall?.body).not.toHaveProperty("rootPath");
    expect(resumeCall?.body).not.toHaveProperty("actor");
    const key = new Headers(resumeCall?.init?.headers).get("Idempotency-Key");
    expect(key).toMatch(/^[0-9a-f-]{36}$/i);
    expect(statusCall?.url).toContain(`commandId=${key}`);
  });

  it("recovers a timed out POST through status using the same key", async () => {
    const { taskScope, taskInput } = isolated("timeout");
    const { calls } = setup({ failPost: true, laterStatus: applied("unused"), scope: taskScope });
    await expect(resumeTaskWorkspace(taskInput)).resolves.toBeUndefined();
    const posts = calls.filter(call => call.url.startsWith("/api/v1/worknode/resume"));
    const gets = calls.filter(call => call.url.startsWith("/api/v1/task/recovery-get"));
    expect(posts, calls.map(call => call.url).join(" | ")).toHaveLength(1);
    expect(gets).toHaveLength(1);
    expect(new Headers(posts[0].init?.headers).get("Idempotency-Key")).toBe(new URL(gets[0].url, "http://console.test").searchParams.get("commandId"));
  });

  it("retries a pending command with the original key and frozen scope without resolving a newer attempt", async () => {
    const { taskScope, taskInput } = isolated("retry-pending");
    const { calls } = setup({ statuses: [pending("first"), pending("first"), applied("first")], scope: taskScope });
    await expect(resumeTaskWorkspace(taskInput)).rejects.toBeInstanceOf(ResumePendingError);
    const firstPost = calls.find(call => call.url.startsWith("/api/v1/worknode/resume"));
    const firstKey = new Headers(firstPost?.init?.headers).get("Idempotency-Key");
    expect(firstKey).toBeTruthy();

    await expect(resumeTaskWorkspace(taskInput)).resolves.toBeUndefined();
    const posts = calls.filter(call => call.url.startsWith("/api/v1/worknode/resume"));
    const resolves = calls.filter(call => call.body?.operation === "resolve");
    expect(resolves).toHaveLength(1);
    expect(posts).toHaveLength(2);
    expect(posts.map(call => new Headers(call.init?.headers).get("Idempotency-Key"))).toEqual([firstKey, firstKey]);
    expect(posts.map(call => call.body)).toEqual([posts[0].body, posts[0].body]);
    expect(posts[1].body).toMatchObject({ expectedAttempt: scope.attempt, expectedExecutionGeneration: scope.executionGeneration, expectedRuntimeGeneration: scope.runtimeGeneration, expectedSessionId: scope.sessionId });
  });

  it("does not treat a rejected receipt as successful", async () => {
    const { taskScope, taskInput } = isolated("rejected");
    const rejected = { commandId: "first", taskId: taskScope.taskId, status: "rejected", expectedGeneration: 9, failure: "stage rejected" };
    const { calls } = setup({ statuses: [pending("first"), rejected, applied("first")], scope: taskScope });
    await expect(resumeTaskWorkspace(taskInput)).rejects.toBeInstanceOf(ResumePendingError);
    await expect(resumeTaskWorkspace(taskInput)).rejects.toMatchObject({ messageKey: "taskWorkspace.resumeRejected" });
    expect(calls.filter(call => call.url.startsWith("/api/v1/worknode/resume"))).toHaveLength(1);
  });

  it("keeps an applied operation pending when its checkpoint receipt is missing", async () => {
    const { taskScope, taskInput } = isolated("missing-checkpoint");
    const { calls } = setup({ laterStatus: applied("unused", taskScope.taskId, { generation: 10 }), scope: taskScope });
    await expect(resumeTaskWorkspace(taskInput)).rejects.toBeInstanceOf(ResumePendingError);
    const post = calls.find(call => call.url.startsWith("/api/v1/worknode/resume"));
    expect(post).toBeTruthy();
  });

  it("does not allocate a new command when the input changes while an earlier command is pending", async () => {
    const { taskScope, taskInput } = isolated("changed-input");
    const { calls } = setup({ statuses: [pending("first"), pending("first")], scope: taskScope });
    await expect(resumeTaskWorkspace(taskInput)).rejects.toBeInstanceOf(ResumePendingError);
    const firstPost = calls.find(call => call.url.startsWith("/api/v1/worknode/resume"));
    const key = new Headers(firstPost?.init?.headers).get("Idempotency-Key");
    await expect(resumeTaskWorkspace({ ...taskInput, text: "Different instruction" })).rejects.toBeInstanceOf(ResumePendingError);
    expect(calls.filter(call => call.url.startsWith("/api/v1/worknode/resume"))).toHaveLength(1);
    expect(calls.filter(call => call.body?.operation === "resolve")).toHaveLength(1);
    expect(key).toBeTruthy();
  });
});

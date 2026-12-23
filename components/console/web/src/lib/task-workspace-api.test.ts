// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TaskWorkspaceScope } from "../api/generated/models";
import { resolveTaskWorkspace, taskWorkspaceAccess, taskWorkspaceRequest } from "./task-workspace-api";

const target: TaskWorkspaceScope = { workspaceId: "ws", taskId: "task", workNodeId: "stage", attempt: 2, executionGeneration: 5, runtimeGeneration: 8, sessionId: "session-2" };
const response = (data: unknown, status = 200) => new Response(JSON.stringify(status === 200 ? { code: "ok", info: "", data } : { code: "task_workspace.not_found", info: "missing" }), { status });
const envelope = (area: string, payload: unknown, scope = target) => ({ target: scope, area, payload });

afterEach(() => { vi.unstubAllGlobals(); sessionStorage.clear(); });

describe("Task workspace HTTP facade", () => {
  it("posts the complete scope, area, and typed operation payload without caller identity or fake chat fields", async () => {
    const fetchMock = vi.fn().mockResolvedValue(response(envelope("code", { entries: [] })));
    vi.stubGlobal("fetch", fetchMock);
    const payload = { path: "src/main.go", offset: 0, limit: 100 };

    await taskWorkspaceRequest(target, "code", "read", payload);

    expect(fetchMock).toHaveBeenCalledOnce();
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/v1/task/workspace");
    expect(init.method).toBe("POST");
    expect(JSON.parse(init.body)).toEqual({ target, area: "code", operation: "read", payload });
    expect(init.headers).not.toHaveProperty("Idempotency-Key");
    expect(init.body).not.toMatch(/conversationId|rootPath|actor|requestedByUserId/);
  });

  it("routes list/read and each control, edit, status, and reconcile operation through its bound scope", async () => {
    const fetchMock = vi.fn().mockImplementation(async (_url: string, init: RequestInit) => {
      const request = JSON.parse(String(init.body));
      const payload = request.operation === "control"
        ? { resourceId: "resource", generation: 3, sourceFence: "sf", state: "ready", fence: 0 }
        : request.operation === "edit" || request.operation === "status" || request.operation === "reconcile"
          ? { requestId: request.payload.requestId ?? "request-1", resourceId: "resource", phase: "completed", path: "src/a.ts", updatedAt: "2026-10-15T00:00:00Z", reconciliation: "matched" }
          : {};
      return response(envelope(request.area, payload));
    });
    vi.stubGlobal("fetch", fetchMock);
    const api = taskWorkspaceAccess(target, "code");

    await api.list("ignored-ws", "ignored-conversation", "project");
    await api.read("ignored-ws", "ignored-conversation", "project", "src/a.ts", 0, 10);
    for (const operation of ["control", "edit", "status", "reconcile"] as const) {
      await taskWorkspaceRequest(target, "code", operation, { path: "src/a.ts", clientId: "client", requestId: "request-1" });
    }

    const bodies = fetchMock.mock.calls.map(([, init]) => JSON.parse(String(init.body)) as { target: TaskWorkspaceScope; area: string; operation: string; payload: Record<string, unknown> });
    expect(bodies.map(({ operation }) => operation)).toEqual(["list", "read", "control", "edit", "status", "reconcile"]);
    expect(bodies.every(({ target: scope, area }) => JSON.stringify(scope) === JSON.stringify(target) && area === "code")).toBe(true);
    expect(bodies[1].payload).toEqual({ path: "src/a.ts", offset: 0, limit: 10 });
    expect(bodies[3].payload).toEqual({ path: "src/a.ts", clientId: "client", requestId: "request-1" });
  });

  it("rejects a response that crosses its task, stage, attempt, or area boundary", async () => {
    const foreign = { ...target, workNodeId: "other-stage" };
    const fetchMock = vi.fn().mockResolvedValue(response(envelope("code", {}, foreign)));
    vi.stubGlobal("fetch", fetchMock);
    await expect(taskWorkspaceRequest(target, "code", "list", {})).rejects.toThrow("task_workspace.target_changed");
  });

  it("accepts resolve only for the same workspace, task, and stage and requires a complete valid scope", async () => {
    const fetchMock = vi.fn().mockResolvedValue(response(envelope("code", {}, target)));
    vi.stubGlobal("fetch", fetchMock);
    await expect(resolveTaskWorkspace("ws", "task", "stage")).resolves.toEqual(target);

    fetchMock.mockResolvedValueOnce(response(envelope("code", {}, { ...target, taskId: "other-task" })));
    await expect(resolveTaskWorkspace("ws", "task", "stage")).rejects.toThrow("task_workspace.target_changed");
    fetchMock.mockResolvedValueOnce(response(envelope("code", {}, { ...target, attempt: 0 })));
    await expect(resolveTaskWorkspace("ws", "task", "stage")).rejects.toThrow("task_workspace.target_changed");
  });

  it("recovers a lost edit response by status and reconcile for the same request ID without a second edit POST", async () => {
    const operations: string[] = [];
    let editRequestId = "";
    const fetchMock = vi.fn().mockImplementation(async (_url: string, init: RequestInit) => {
      const request = JSON.parse(String(init.body));
      operations.push(request.operation);
      if (request.operation === "control") return response(envelope(request.area, { resourceId: "resource", generation: 3, sourceFence: "sf", state: "ready", fence: 0 }));
      if (request.operation === "edit") { editRequestId = request.payload.requestId; throw new TypeError("connection lost after POST"); }
      if (request.operation === "status") return response({}, 404);
      if (request.operation === "reconcile") return response(envelope(request.area, { requestId: editRequestId, resourceId: "resource", phase: "completed", path: "src/a.ts", updatedAt: "2026-10-15T00:00:00Z", reconciliation: "matched" }));
      throw new Error(`unexpected operation: ${request.operation}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    const api = taskWorkspaceAccess(target, "code");

    const result = await api.commands.execute({ workspaceId: "ws", conversationId: "legacy", scope: "project", action: "write", path: "src/a.ts", contentBase64: "eA==" });

    expect(result.phase).toBe("completed");
    const sent = JSON.parse(String(fetchMock.mock.calls.find(([, init]) => JSON.parse(String(init.body)).operation === "edit")![1].body)).payload;
    expect(sent).not.toHaveProperty("grantId");
    expect(sent).not.toHaveProperty("fence");
    expect(operations).toEqual(["control", "edit", "status", "reconcile"]);
    expect(operations.filter(operation => operation === "edit")).toHaveLength(1);
    const ids = fetchMock.mock.calls.map(([, init]) => JSON.parse(String(init.body)).payload.requestId).filter(Boolean);
    expect(ids).toEqual([editRequestId, editRequestId, editRequestId]);
  });
});

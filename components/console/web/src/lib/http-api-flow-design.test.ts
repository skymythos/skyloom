// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from "vitest";
import { applyFlowDesignChanges, applyWorkNodeDesignChanges, extractFlowWorkNode, listStageFiles, resumeWorkNode } from "./http-api";

afterEach(() => vi.unstubAllGlobals());

describe("Flow design browser HTTP attribution", () => {
  it("leaves direct Flow change attribution to the authenticated server principal", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", info: "", data: { changeSetId: "change-1" } }) });
    vi.stubGlobal("fetch", fetchMock);

    await applyFlowDesignChanges({ workspaceId: "payments", name: "delivery", baseRevision: 2, idempotencyKey: "change-1", operations: [{ op: "flow.setMetadata", title: "Delivery" }] });

    const body = JSON.parse(fetchMock.mock.calls[0]?.[1]?.body);
    expect(body).toMatchObject({ workspaceId: "payments" });
    expect(body).not.toHaveProperty("source");
    expect(body).not.toHaveProperty("idempotencyKey");
    expect(fetchMock.mock.calls[0]?.[1]?.headers).toMatchObject({ "Idempotency-Key": "change-1" });
  });

  it("rejects undeclared request fields locally before issuing a network request", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);

    await expect(applyFlowDesignChanges({ workspaceId: "payments", name: "delivery", baseRevision: 2, idempotencyKey: "change-1", operations: [{ op: "flow.setMetadata", title: "Delivery" }], source: "human" } as Parameters<typeof applyFlowDesignChanges>[0] & { source: string })).rejects.toMatchObject({ code: "request.contract_mismatch" });

    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("leaves direct WorkNode change attribution to the authenticated server principal", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", info: "", data: { changeSetId: "change-1" } }) });
    vi.stubGlobal("fetch", fetchMock);

    await applyWorkNodeDesignChanges({ workspaceId: "payments", name: "review", baseRevision: 2, idempotencyKey: "change-1", operations: [{ op: "worknode.setInstructions", title: "Review" }] });

    const body = JSON.parse(fetchMock.mock.calls[0]?.[1]?.body);
    expect(body).toMatchObject({ workspaceId: "payments", name: "review" });
    expect(body).not.toHaveProperty("source");
  });

  it("leaves WorkNode extraction attribution to the authenticated server principal", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: "ok", info: "", data: { extractionId: "extract-1" } }) });
    vi.stubGlobal("fetch", fetchMock);

    await extractFlowWorkNode({ workspaceId: "payments", flowName: "delivery", baseRevision: 2, nodeId: "review", worknodeName: "reusable-review", idempotencyKey: "extract-1" });

    const body = JSON.parse(fetchMock.mock.calls[0]?.[1]?.body);
    expect(body).toMatchObject({ nodeId: "review" });
    expect(body).not.toHaveProperty("source");
  });

  it("sends workNodeId for WorkNode actions and file reads", async () => {
    const target = { workspaceId: "payments", taskId: "task-1", workNodeId: "review", attempt: 2, executionGeneration: 3, runtimeGeneration: 4, sessionId: "session-2" };
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ ok: true, json: async () => ({ code: "ok", info: "", data: { target, area: "code", payload: {} } }) })
      .mockResolvedValueOnce({ ok: true, json: async () => ({ code: "ok", info: "", data: { accepted: true } }) })
      .mockImplementationOnce(async (url: string) => {
        const commandId = new URL(url, "https://console.test").searchParams.get("commandId");
        return { ok: true, json: async () => ({ code: "ok", info: "", data: { commandId, taskId: "task-1", status: "applied", expectedGeneration: 3, receipt: { generation: 4, checkpoint: { id: "cp-4", sha256: "a".repeat(64) } } } }) };
      })
      .mockResolvedValueOnce({ ok: true, json: async () => ({ code: "ok", info: "", data: [], total: 0 }) });
    vi.stubGlobal("fetch", fetchMock);

    await resumeWorkNode({ workspaceId: "payments", taskId: "task-1", workNodeId: "review", text: "Continue" });
    await listStageFiles("payments", "task-1", "review", "code");

    const resumeBody = JSON.parse(fetchMock.mock.calls[1]?.[1]?.body);
    expect(resumeBody).toMatchObject({ workspaceId: "payments", taskId: "task-1", workNodeId: "review" });
    expect(resumeBody).not.toHaveProperty("stageId");
    expect(resumeBody).toMatchObject({ expectedAttempt: 2, expectedExecutionGeneration: 3, expectedRuntimeGeneration: 4, expectedSessionId: "session-2" });

    const fileReadURL = new URL(fetchMock.mock.calls[3]?.[0], "https://console.test");
    expect(fileReadURL.searchParams.get("workNodeId")).toBe("review");
    expect(fileReadURL.searchParams.has("stageId")).toBe(false);
  });
});

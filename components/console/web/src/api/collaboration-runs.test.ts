import { beforeEach, expect, it, vi } from "vitest";
import { activeCollaborationRun, listCollaborationRuns } from "./collaboration-runs";
import { getRoleRuns } from "./role-runs";

vi.mock("./role-runs", () => ({ getRoleRuns: vi.fn() }));

beforeEach(() => vi.resetAllMocks());

it("returns the active or cancelling collaboration run", () => {
  const runs = [
    { id: "done", state: "completed", revision: 3 },
    { id: "pending-cancel", state: "cancelling", revision: 4 },
    { id: "other", state: "failed", revision: 5 },
  ];
  expect(activeCollaborationRun(runs)?.id).toBe("pending-cancel");
  expect(activeCollaborationRun([{ id: "live", state: "active", revision: 1 }])?.id).toBe("live");
  expect(activeCollaborationRun([{ id: "done", state: "completed", revision: 1 }])).toBeUndefined();
});

it("lists runs for the selected conversation and treats non-list responses as empty", async () => {
  const runs = [{ id: "live", state: "active", revision: 1 }];
  vi.mocked(getRoleRuns).mockResolvedValueOnce(runs as never).mockResolvedValueOnce(null as never);
  await expect(listCollaborationRuns("ws", "conv")).resolves.toEqual(runs);
  expect(getRoleRuns).toHaveBeenCalledWith({ workspaceId: "ws", conversationId: "conv" });
  await expect(listCollaborationRuns("ws", "conv")).resolves.toEqual([]);
});

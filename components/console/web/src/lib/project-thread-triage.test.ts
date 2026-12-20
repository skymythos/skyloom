import { describe, expect, it } from "vitest";
import type { ChatProject, ChatProjectThread } from "../api/chat-projects";
import type { ProjectWorkItem } from "../api/project-workbench";
import {
  computeTriageCounts,
  formatRelativeThreadTime,
  matchesTriageFilters,
  resolveThreadDependencies,
  shortenDigest,
  triageGroupOf,
} from "./project-thread-triage";

const project: ChatProject = {
  id: "proj-1",
  userId: "user-1",
  workspaceId: "ws-1",
  name: "fusion-gateway",
  rootPath: "/projects/proj-1",
  archived: false,
  revision: 1,
  createdAt: "2026-10-01T00:00:00Z",
  updatedAt: "2026-10-01T00:00:00Z",
};

function makeThread(id: string, extra: Partial<ChatProjectThread> = {}): ChatProjectThread {
  return {
    id,
    workspaceId: "ws-1",
    projectId: "proj-1",
    parentConversationId: "main-1",
    name: `name-${id}`,
    title: id,
    objective: `${id} objective`,
    kind: "execution",
    source: "agent",
    state: "active",
    context: { project, memories: [] },
    repositories: [],
    rootPath: `/wt/${id}`,
    revision: 1,
    activeTurnCount: 0,
    createdAt: "2026-11-22T00:00:00Z",
    updatedAt: "2026-11-22T00:00:00Z",
    ...extra,
  };
}

describe("project-thread-triage", () => {
  it("computes counts across all B1 triage filter chips including orphan dispatches", () => {
    const threads = [
      makeThread("th-q", { overview: { boardColumn: "blocked", executionState: "waiting_input" } }),
      makeThread("th-ap", { overview: { boardColumn: "todo", executionState: "idle" } }),
      makeThread("th-fail", { state: "failed", overview: { boardColumn: "blocked", executionState: "failed" } }),
      makeThread("th-rev", { overview: { boardColumn: "review", reviewState: "pending" } }),
      makeThread("th-run", { activeTurnCount: 1, overview: { boardColumn: "progress", executionState: "running" } }),
      makeThread("th-disc", { kind: "discussion", source: "user" }),
      makeThread("th-done", { overview: { boardColumn: "done", reviewState: "accepted" } }),
      makeThread("th-arch", { archived: true, overview: { boardColumn: "done" } }),
    ];
    const pendingApprovals = new Set(["th-ap"]);
    const counts = computeTriageCounts(threads, pendingApprovals, 1);

    expect(counts).toEqual({
      all: 7,
      action: 5,
      running: 1,
      review: 1,
      blocked: 4,
      discussion: 1,
      archived: 1,
    });
  });

  it("maps threads into B1 groups with attention prioritized by approval/input/failure", () => {
    const pending = new Set(["th-ap"]);
    expect(triageGroupOf(makeThread("th-ap"), pending)).toBe("attention");
    expect(triageGroupOf(makeThread("th-q", { overview: { executionState: "waiting_input", boardColumn: "blocked" } }), pending)).toBe("attention");
    expect(triageGroupOf(makeThread("th-rev", { overview: { boardColumn: "review" } }), pending)).toBe("review");
    expect(triageGroupOf(makeThread("th-run", { overview: { boardColumn: "progress", executionState: "running" } }), pending)).toBe("working");
    expect(triageGroupOf(makeThread("th-disc", { kind: "discussion" }), pending)).toBe("discussion");
    expect(triageGroupOf(makeThread("th-done", { overview: { boardColumn: "done" } }), pending)).toBe("resolved");
    expect(triageGroupOf(makeThread("th-cancel", { overview: { boardColumn: "cancelled" } }), pending)).toBe("cancelled");
    expect(triageGroupOf(makeThread("th-arch", { archived: true }), pending)).toBe("archived");
  });

  it("filters by chip, repository, and search across title, objective, progress, and blocker", () => {
    const target = makeThread("th-1", {
      title: "Messages 流式转换",
      repositories: [{ path: "gw", name: "fusion-gateway", worktreePath: "/wt/gw" }],
      overview: {
        boardColumn: "review",
        reviewState: "pending",
        progress: { summary: "已完成 event_mapper.go 实现", kind: "execution", occurredAt: "2026-11-22T00:00:00Z", sourceRef: "go test" },
      },
    });
    const pending = new Set<string>();
    expect(matchesTriageFilters(target, { chip: "action", search: "event_mapper", repository: "gw" }, pending)).toBe(true);
    expect(matchesTriageFilters(target, { chip: "review", search: "fusion-gateway", repository: "gw" }, pending)).toBe(true);
    expect(matchesTriageFilters(target, { chip: "running", search: "", repository: "all" }, pending)).toBe(false);
    expect(matchesTriageFilters(target, { chip: "all", search: "", repository: "console" }, pending)).toBe(false);
  });

  it("resolves upstream and downstream dependencies from workItems", () => {
    const upstream = makeThread("th-1", { title: "上游接口", workItemId: "wi-1", overview: { boardColumn: "review", reviewState: "pending" } });
    const downstream = makeThread("th-2", { title: "下游联调", workItemId: "wi-2", overview: { boardColumn: "todo", executionState: "queued" } });
    const workItems: ProjectWorkItem[] = [
      { id: "wi-1", operationId: "op-1", operationRevision: 1, requirementsRevision: 1, threadId: "th-1", title: "上游接口", phase: "running", priority: 1, dependencies: [], createdAt: "", updatedAt: "" },
      {
        id: "wi-2",
        operationId: "op-1",
        operationRevision: 1,
        requirementsRevision: 1,
        threadId: "th-2",
        title: "下游联调",
        phase: "queued",
        priority: 1,
        dependencies: [{
          workItemId: "wi-1",
          threadId: "th-1",
          operationRevision: 1,
          requirementsRevision: 1,
          condition: "review_accepted",
          downstreamWorkItemId: "wi-2",
          state: "waiting",
        }],
        createdAt: "",
        updatedAt: "",
      },
    ];
    const upDeps = resolveThreadDependencies("th-1", workItems, [upstream, downstream]);
    expect(upDeps.upstream).toEqual([]);
    expect(upDeps.downstream).toEqual([{ id: "th-2", title: "下游联调" }]);

    const downDeps = resolveThreadDependencies("th-2", workItems, [upstream, downstream]);
    expect(downDeps.upstream).toEqual([{ id: "th-1", thread: upstream, title: "上游接口", satisfied: false }]);
  });

  it("formats relative times and shortens long SHA-256 digests", () => {
    const now = Date.parse("2026-11-23T02:00:00Z");
    const fmt = (val: string | number | Date) => `DATE(${String(val)})`;
    const mockT = (key: string, values?: { count?: number }) => {
      if (key === "chat.threadHub.triage.timeJustNow") return "刚刚";
      if (key === "chat.threadHub.triage.timeMinutes") return `${values?.count} 分钟前`;
      if (key === "chat.threadHub.triage.timeHours") return `${values?.count}h ago`;
      return `${values?.count} 天前`;
    };
    expect(formatRelativeThreadTime("2026-11-23T01:59:40Z", mockT, fmt, now)).toBe("刚刚");
    expect(formatRelativeThreadTime("2026-11-23T01:52:00Z", mockT, fmt, now)).toBe("8 分钟前");
    expect(formatRelativeThreadTime("2026-11-22T23:00:00Z", mockT, fmt, now)).toBe("3h ago");
    expect(formatRelativeThreadTime("2026-11-20T02:00:00Z", mockT, fmt, now)).toBe("3 天前");
    expect(formatRelativeThreadTime("2026-11-01T02:00:00Z", mockT, fmt, now)).toBe("DATE(2026-11-01T02:00:00Z)");
    expect(formatRelativeThreadTime("invalid", mockT, fmt, now)).toBe("—");

    expect(shortenDigest("sha256:9f4c2b81e7a031d61111222233334444555566667777888899990000aaaab38f")).toBe("sha256:9f4c2b81…b38f");
    expect(shortenDigest("short-digest")).toBe("short-digest");
  });
});

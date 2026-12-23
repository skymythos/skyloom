import { describe, expect, it } from "vitest";
import type { RunStepSummary } from "./contract";
import { runTimeline } from "./run-timeline";

const step = (id: string, startedAt?: string, finishedAt?: string): RunStepSummary => ({ id, name: id, status: "running", label: "agents.runs.step.running", attempt: 1, startedAt, finishedAt });

describe("recorded run timeline", () => {
  it("includes the recorded input time before the first node", () => {
    const timeline = runTimeline([step("a", "2026-10-27T01:00:05Z", "2026-10-27T01:00:10Z")], "2026-10-27T01:00:00Z")!;
    expect(timeline.duration).toBe(10000);
    expect(timeline.spans.get("a")).toEqual({ offset: 50, width: 50 });
  });
  it("preserves actual overlap and idle gaps on one common scale", () => {
    const timeline = runTimeline([
      step("a", "2026-10-27T01:00:00Z", "2026-10-27T01:00:04Z"),
      step("b", "2026-10-27T01:00:02Z", "2026-10-27T01:00:06Z"),
      step("c", "2026-10-27T01:00:08Z", "2026-10-27T01:00:10Z"),
    ])!;
    expect(timeline.duration).toBe(10000);
    expect(timeline.spans.get("a")).toEqual({ offset: 0, width: 40 });
    expect(timeline.spans.get("b")).toEqual({ offset: 20, width: 40 });
    expect(timeline.spans.get("c")).toEqual({ offset: 80, width: 20 });
  });

  it("leaves unknown starts absent and unfinished, reversed or invalid ends as markers", () => {
    expect(runTimeline([step("pending"), step("invalid", "bad")])).toBeNull();
    const timeline = runTimeline([
      step("live", "2026-10-27T01:00:00Z"),
      step("reversed", "2026-10-27T01:00:00Z", "2026-10-27T00:00:00Z"),
      step("invalid", "2026-10-27T01:00:00Z", "bad"),
      step("pending"),
    ])!;
    expect(timeline.duration).toBe(0);
    expect([...timeline.spans.values()]).toEqual(Array(3).fill({ offset: 0, width: 0 }));
    expect(timeline.spans.has("pending")).toBe(false);
  });
});

import { expect, it } from "vitest";
import { projectACPTimeline } from "./agent-acp-timeline";
import type { ChatConversationEvent } from "../lib/types";

const event = (cursor: number, data: Record<string, unknown>): ChatConversationEvent => ({ cursor, sequence: cursor, turnId: "one", type: "agent.acp", occurredAt: "2026-01-01T00:00:00Z", data });
it("preserves validated diffs across updates and accepts explicit clearing", () => {
  const frame = (data: unknown) => ({ kind: "tool", toolId: "edit", data });
  const initial = event(1, frame({ diffs: [{ path: "a", oldText: "before", newText: "after" }, { path: "invalid" }] }));
  const update = event(2, { kind: "tool", toolId: "edit", status: "completed" });
  expect(projectACPTimeline([initial, update])[0]?.tools[0]?.diffs).toEqual([{ path: "a", oldText: "before", newText: "after" }]);
  expect(projectACPTimeline([initial, update, event(3, frame({ diffs: [] }))])[0]?.tools[0]?.diffs).toEqual([]);
});

it("bounds diff text and excludes unknown fields", () => {
  const projection = projectACPTimeline([event(1, { kind: "tool", toolId: "edit", data: { diffs: [{ path: "a", oldText: "x".repeat(4097), newText: "ok", privateValue: "secret" }] } })]);
  expect(projection[0]?.tools[0]?.diffs).toEqual([{ path: "a", oldText: "x".repeat(4096), newText: "ok", truncated: true }]);
});

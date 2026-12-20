import { describe, expect, it } from "vitest";
import { readableToolContent, toolDuration } from "./tool-trace";
import type { RunToolCall } from "./contract";

describe("tool trace presentation", () => {
  it("keeps text line breaks, JSON values and all ACP content blocks", () => {
    expect(readableToolContent('"line1\\nline2"')).toBe("line1\nline2");
    expect(readableToolContent('{"content":[],"output":false}')).toContain('"output": false');
    expect(readableToolContent('{"content":[],"output":false}', true)).toBe("false");
    expect(readableToolContent('{"content":[],"output":0}', true)).toBe("0");
    expect(readableToolContent('{"content":[],"output":null}', true)).toContain('"output": null');
    const wrapper = JSON.stringify({ content: [{ type: "content", content: { type: "text", text: "line1\nline2" } }, { type: "diff", path: "a.ts", newText: "new" }], output: { exitCode: 0 } });
    const result = readableToolContent(wrapper, true);
    expect(result).toContain("line1\nline2");
    expect(result).toContain('"newText": "new"');
    expect(result).toContain('"exitCode": 0');
    expect(readableToolContent("{ truncated")).toBe("{ truncated");
  });

  it("uses recorded bounds and leaves missing or reversed timing unknown", () => {
    const call = { startedAt: "2026-10-27T01:00:00Z", finishedAt: "2026-10-27T01:00:01Z" } as RunToolCall;
    expect(toolDuration(call)).toBe(1000);
    expect(toolDuration({ ...call, finishedAt: undefined })).toBeUndefined();
    expect(toolDuration({ ...call, startedAt: undefined })).toBeUndefined();
    expect(toolDuration({ ...call, startedAt: "2026-10-27T01:00:02Z" })).toBeUndefined();
  });
});

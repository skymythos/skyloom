import { describe, expect, it } from "vitest";
import type { RunStepSummary } from "./contract";
import { runTraceRecords, tracePreview } from "./run-trace-records";
import { translate } from "../i18n";

const t = (key: Parameters<typeof translate>[1], values?: Parameters<typeof translate>[2]) => translate("zh-CN", key, values);
const at = (seconds: number) => `2026-10-27T01:00:${String(seconds).padStart(2, "0")}Z`;
const step = (id: string, start: number, finish: number): RunStepSummary => ({ id, name: id, status: "succeeded", label: "agents.runs.step.succeeded", attempt: 1, startedAt: at(start), finishedAt: at(finish), output: { result: id } });

describe("Automation trace records", () => {
  it("interleaves parallel nodes by recorded time and retains node identity", () => {
    const a = step("a", 1, 30), b = step("b", 2, 20);
    a.attempts = [{ number: 1, status: "failed", error: "timeout", atIso: at(10) }];
    const records = runTraceRecords({ inputs: { count: 0 }, createdAtIso: at(0), steps: [a, b], flowSteps: [] }, t);
    expect(records.map((record) => record.id)).toEqual(["input", "attempt:a:1", "step:b", "step:a"]);
    expect(records[1]).toMatchObject({ selection: { stepId: "a", kind: "attempt", attempt: 1 }, error: true });
    expect(records[2].selection?.stepId).toBe("b");
  });

  it("keeps unknown timing after known records and preserves original values", () => {
    const pending: RunStepSummary = { id: "pending", name: "pending", status: "waiting", label: "agents.runs.step.waiting", attempt: 0 };
    const records = runTraceRecords({ inputs: { enabled: false }, steps: [pending, step("done", 1, 2)], flowSteps: [] }, t);
    expect(records.map((record) => record.id)).toEqual(["input", "step:done", "step:pending"]);
    expect(records[2].at).toBeUndefined();
    expect(records[2].text).toBe("等待恢复");
    expect(tracePreview(0)).toBe("0");
    expect(tracePreview(false)).toBe("false");
    expect(tracePreview({})).toBe("{}");
  });
});

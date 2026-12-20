// @vitest-environment jsdom

import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { RunStepSummary } from "../../lib/fusion-agents/contract";
import { RunStepAttempts } from "./run-step-attempts";

const step = (patch: Partial<RunStepSummary> = {}): RunStepSummary => ({
  id: "s1", name: "汇总", status: "failed", label: "agents.runs.step.failed", attempt: 2,
  attempts: [
    { number: 1, status: "failed", model: "m1", error: "e1", at: "01:00:08" },
    { number: 2, status: "failed", model: "m-fb", error: "e2" },
  ],
  ...patch,
});

describe("RunStepAttempts", () => {
  it("lists execution attempts", () => {
    render(<RunStepAttempts step={step()} />);
    const block = screen.getByText("尝试记录").parentElement!;
    expect(within(block).getByText("#1")).toBeTruthy();
    expect(within(block).getByText("01:00:08")).toBeTruthy();
    expect(within(block).getByText("#2")).toBeTruthy();
    expect(within(block).queryByText("使用了备用模型")).toBeNull();
    expect(within(block).getByText("e2")).toBeTruthy();
  });

  it("renders nothing without attempts", () => {
    const { container } = render(<RunStepAttempts step={step({ attempts: [] })} />);
    expect(container.textContent).toBe("");
  });
});

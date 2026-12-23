// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { RunStepSummary } from "../../lib/fusion-agents/contract";
import { ReadableDocument, RunResultText } from "./run-output-view";
import { RunStepsSection } from "./run-steps-section";

const documentText = '{"headline": "ACCEPT_JSON_HEADLINE", "items": 3}';

afterEach(() => cleanup());

const step = (output: RunStepSummary["output"]): RunStepSummary => ({
  id: "write", name: "写出结果", status: "succeeded", label: "agents.runs.step.succeeded", attempt: 1, output,
});

describe("readable step output", () => {
  it("renders a JSON document as fields and keeps the headline value", () => {
    const { container } = render(<ReadableDocument value={{ headline: "ACCEPT_JSON_HEADLINE", items: 3 }} />);
    expect(screen.getByText("headline")).toBeTruthy();
    expect(screen.getByText("ACCEPT_JSON_HEADLINE")).toBeTruthy();
    expect(screen.getByText("3")).toBeTruthy();
    expect(container.textContent).not.toContain('"headline"');
  });

  it("parses a JSON string result inside step details", () => {
    const { container } = render(<RunStepsSection steps={[step({ result: documentText })]} />);
    expect(screen.getAllByText("ACCEPT_JSON_HEADLINE").length).toBeGreaterThan(0);
    expect(screen.getAllByText("headline").length).toBeGreaterThan(0);
    expect(container.textContent).not.toContain('"headline"');
    expect(container.textContent).not.toContain(documentText);
  });

  it("keeps plain text results unchanged", () => {
    render(<RunStepsSection steps={[step({ result: "ok output" })]} />);
    expect(screen.getByText("ok output")).toBeTruthy();
  });

  it("renders a succeeded conclusion from a JSON string without quoted keys", () => {
    const { container } = render(<RunResultText text={documentText} prominent />);
    expect(screen.getAllByText("ACCEPT_JSON_HEADLINE")[0].className).toContain("font-semibold");
    expect(container.textContent).not.toContain('"headline"');
  });
});

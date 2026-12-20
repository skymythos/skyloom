// @vitest-environment jsdom

import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { RunTriggerSourceCard } from "./run-trigger-source-card";

afterEach(() => cleanup());

describe("RunTriggerSourceCard", () => {
  it("shows API kind and token id", () => {
    render(<RunTriggerSourceCard source={{ kind: "api", tokenId: "fsk_demo", eventId: "evt-1" }} />);
    const card = screen.getByRole("heading", { name: "触发来源" }).closest("section")!;
    expect(within(card).getByText("API")).toBeTruthy();
    expect(within(card).getByText("fsk_demo")).toBeTruthy();
  });

  it("shows schedule with event id", () => {
    render(<RunTriggerSourceCard source={{ kind: "schedule", eventId: "sched-evt" }} />);
    const card = screen.getByRole("heading", { name: "触发来源" }).closest("section")!;
    expect(within(card).getByText("定时")).toBeTruthy();
    expect(within(card).getByText("sched-evt")).toBeTruthy();
  });
});

// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it } from "vitest";
import type { RunStateLoad } from "../../lib/fusion-agents/contract";
import { RunStateSource } from "./run-state-source";

function renderState(state: RunStateLoad) {
  render(
    <MemoryRouter initialEntries={["/w/w1/agents/runs/r2"]}>
      <Routes><Route path="/w/:workspaceId/agents/*" element={<RunStateSource state={state} />} /></Routes>
    </MemoryRouter>,
  );
}

describe("RunStateSource", () => {
  afterEach(cleanup);

  it("links to the run the state came from", () => {
    renderState({ fromRunId: "r1", status: "loaded" });
    expect(screen.getByRole("heading", { name: "跨运行状态" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "r1" }).getAttribute("href")).toBe("/w/w1/agents/runs/r1");
    expect(screen.getByText("已载入")).toBeTruthy();
  });
  it.each([
    [{ status: "empty" }, "没有可载入的状态，本次从空状态开始", false],
    [{ fromRunId: "r1", status: "empty" }, "没有可载入的状态，本次从空状态开始", true],
    [{ fromRunId: "r1", status: "dropped_type" }, "已忽略：来源输出的类型与目标参数不符", true],
    [{ fromRunId: "r1", status: "dropped_too_large" }, "已忽略：状态超过 64 KiB", true],
  ] as [RunStateLoad, string, boolean][])("explains %j", (state, text, linked) => {
    renderState(state);
    expect(screen.getByText(text)).toBeTruthy();
    expect(screen.queryByRole("link") !== null).toBe(linked);
  });
});

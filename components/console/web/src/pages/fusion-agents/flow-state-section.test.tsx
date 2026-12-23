// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, describe, expect, it } from "vitest";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { FusionAgentsRoutes } from "./routes";

beforeAll(async () => {
  await Promise.all([import("./flows-page"), import("./flow-editor-page"), import("./flow-run-page")]);
}, 30_000);

/** 每日发布巡检加上跨运行状态：巡检步骤输出 state，带入参数 previous_state。 */
async function apiWithState() {
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  const flow = await api.getFlow("daily-release");
  const [step] = flow.steps;
  await api.saveFlow({
    ...flow,
    steps: [{ ...step, task: `${step.task}\n已报道：{{previous_state}}`, outputs: [{ name: "state", type: "object" }] }],
    stateBinding: { from: "worknode:inspect:state", input: "previous_state" },
  });
  return api;
}

function renderAt(path: string, api: MockFusionAgentsApi) {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[`/w/w1/agents/${path}`]}>
        <Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("flow state binding pages", () => {
  afterEach(cleanup);

  it("shows the binding read-only on the editor", async () => {
    renderAt("flows/daily-release", await apiWithState());
    const section = (await screen.findByRole("heading", { name: "跨运行状态" })).closest("section")!;
    expect(within(section).getByText("巡检 · state")).toBeTruthy();
    expect(within(section).getByText("previous_state")).toBeTruthy();
    expect(within(section).queryByRole("textbox")).toBeNull();
    expect(within(section).queryByRole("button")).toBeNull();
    await userEvent.setup().click(screen.getByRole("button", { name: "API 调用与令牌" }));
    expect(screen.getByLabelText("API 调用示例").textContent).not.toContain("previous_state");
  });
  it("does not render the section for a flow without a binding", async () => {
    renderAt("flows/daily-release", new MockFusionAgentsApi({ stepMs: 0 }));
    await screen.findByDisplayValue("每日发布巡检");
    expect(screen.queryByRole("heading", { name: "跨运行状态" })).toBeNull();
  });
  it("hides the state parameter from the published run workbench", async () => {
    const user = userEvent.setup();
    const api = await apiWithState();
    await api.transitionFlow("daily-release", "publish");
    renderAt("flows", api);
    await user.click(await screen.findByRole("button", { name: "运行 每日发布巡检" }));
    expect(await screen.findByLabelText("text")).toBeTruthy();
    expect(screen.queryByLabelText("previous_state")).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});

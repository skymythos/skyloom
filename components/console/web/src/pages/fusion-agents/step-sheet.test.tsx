// @vitest-environment jsdom

import { useState } from "react";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Capability, FlowStep } from "../../lib/fusion-agents/contract";
import { SEED_CAPABILITIES, SEED_ENVIRONMENTS, SEED_FLOWS } from "../../lib/fusion-agents/test/mock-seed";
import { StepSheet } from "./step-sheet";

function Host({ index = 1, patch = {}, capabilities, onClose = () => {}, onPatch = () => {} }: { index?: number; patch?: Partial<FlowStep>; capabilities?: Capability[]; onClose?: () => void; onPatch?: (patch: Partial<FlowStep>) => void } = {}) {
  const [flow, setFlow] = useState(() => {
    const seed = SEED_FLOWS.find((f) => f.id === "alert-fix")!;
    return { ...seed, steps: seed.steps.map((s, i) => (i === index ? { ...s, ...patch } : s)) };
  });
  const step = flow.steps[index];
  const onChange = (patch: Partial<FlowStep>) => {
    onPatch(patch);
    setFlow({ ...flow, steps: flow.steps.map((s) => (s.id === step.id ? { ...s, ...patch } : s)) });
  };
  const [client] = useState(() => new QueryClient());
  const [api] = useState(() => new MockFusionAgentsApi());
  return (
    <QueryClientProvider client={client}>
      <FusionAgentsApiProvider api={api}>
        <MemoryRouter><StepSheet step={step} flow={flow} environments={capabilities ? SEED_ENVIRONMENTS.map(env => ({ ...env, capabilities })) : SEED_ENVIRONMENTS} catalog={capabilities ?? SEED_CAPABILITIES} canRemove onChange={onChange} onRemove={() => {}} onClose={onClose} /></MemoryRouter>
      </FusionAgentsApiProvider>
    </QueryClientProvider>
  );
}

describe("StepSheet environment", () => {
  afterEach(cleanup);

  it("shows environment gaps and opens variable repair without changing legacy mappings", async () => {
    const user = userEvent.setup();
    const onPatch = vi.fn();
    const step = SEED_FLOWS.find(flow => flow.id === "alert-fix")!.steps[1];
    const mappings = step.environment.map(value => ({ ...value }));
    render(<Host onPatch={onPatch} />);
    expect(screen.getByText("“定位”在生产运行，结果会带到开发。")).toBeTruthy();
    const environment = screen.getByRole("combobox", { name: "这一步的环境" });
    const field = environment.closest('[data-slot="page-form-field"]') as HTMLElement;
    expect(within(field).getByRole("button", { name: "编辑环境变量" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "环境变量" })).toBeNull();
    expect(screen.queryByRole("tablist", { name: "运行前审批" })).toBeNull();
    expect(screen.queryByRole("combobox", { name: "Lark / 飞书连接" })).toBeNull();
    await user.click(screen.getByRole("combobox", { name: "这一步的环境" }));
    expect(screen.getByRole("option", { name: "开发" })).toBeTruthy();
    const prod = await screen.findByRole("option", { name: "生产" });
    expect(prod.getAttribute("aria-describedby") && document.getElementById(prod.getAttribute("aria-describedby")!)?.textContent).toBe("缺少 GITHUB_TOKEN");
    await user.click(prod);
    expect(screen.getByText("生产缺少变量 GITHUB_TOKEN")).toBeTruthy();
    expect(screen.getByRole("button", { name: "在生产中补充" })).toBeTruthy();
    expect(screen.queryByText(/结果会带到/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "在生产中补充" }));
    const repair = await screen.findByRole("dialog", { name: "“生产”的变量" });
    expect(within(repair).getByLabelText("GITHUB_TOKEN的值")).toBeTruthy();
    expect(onPatch).toHaveBeenCalledTimes(1);
    expect(onPatch).toHaveBeenLastCalledWith({ environmentId: "prod" });
    expect(step.environment).toEqual(mappings);
    expect(screen.queryByRole("button", { name: "移除 GITHUB_TOKEN" })).toBeNull();
  });

  it("keeps cross-environment context without approval controls", () => {
    render(<Host />);
    expect(screen.getByText("“定位”在生产运行，结果会带到开发。")).toBeTruthy();
    expect(screen.queryByText(/建议打开运行前审批/)).toBeNull();
    expect(screen.queryByRole("tablist", { name: "运行前审批" })).toBeNull();
    expect(screen.queryByRole("combobox", { name: "Lark / 飞书连接" })).toBeNull();
    expect(screen.queryByLabelText("这一步的审批人")).toBeNull();
  });
});

describe("StepSheet Hub assignment", () => {
  afterEach(cleanup);
  it("shows the pinned release and keeps model and capabilities read only", async () => {
    render(<Host index={0} />);
    expect(await screen.findByRole("button", { name: "详情" })).toBeTruthy();
    expect(screen.getByLabelText("Prompt")).toBeTruthy();
    expect(screen.queryByRole("combobox", { name: "模型" })).toBeNull();
    expect(screen.queryByRole("button", { name: "添加" })).toBeNull();
    expect(screen.queryByRole("tab", { name: "员工" })).toBeNull();
  });
});

// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { ConsolePreferencesProvider } from "../../components/console-preferences";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import type { FlowDefinition } from "../../lib/fusion-agents/contract";
import { toDefinition } from "../../lib/fusion-agents/kernel-mapping";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { SEED_FLOWS } from "../../lib/fusion-agents/test/mock-seed";
import { LimitsSection } from "./flow-sections";

afterEach(() => {
  cleanup();
  window.localStorage.removeItem("fusion-language");
});

let latest: FlowDefinition;

function Host({ budgetUsd }: { budgetUsd: number }) {
  const [flow, setFlow] = useState<FlowDefinition>(() => ({ ...SEED_FLOWS[0], policy: { ...SEED_FLOWS[0].policy, budgetUsd } }));
  latest = flow;
  const [client] = useState(() => new QueryClient({ defaultOptions: { queries: { retry: false } } }));
  const [api] = useState(() => new MockFusionAgentsApi({ stepMs: 0 }));
  return (
    <ConsolePreferencesProvider>
      <QueryClientProvider client={client}>
        <FusionAgentsApiProvider api={api}>
          <LimitsSection flow={flow} update={(patch) => setFlow((current) => ({ ...current, ...patch }))} />
        </FusionAgentsApiProvider>
      </QueryClientProvider>
    </ConsolePreferencesProvider>
  );
}

async function openBudget(budgetUsd: number) {
  const user = userEvent.setup();
  render(<Host budgetUsd={budgetUsd} />);
  const budget = screen.getByRole("combobox", { name: "预算（美元）" });
  return { user, budget };
}

describe("flow budget limit", () => {
  it("offers an unlimited budget first and saves it as 0", async () => {
    const { user, budget } = await openBudget(3);
    expect(budget.textContent).toContain("每次 $3");
    await user.click(budget);
    const options = await screen.findAllByRole("option");
    expect(options.map((option) => option.textContent)).toEqual(["不限预算", "每次 $1", "每次 $3", "每次 $10", "自定义"]);
    await user.click(screen.getByRole("option", { name: "不限预算" }));
    expect(latest.policy.budgetUsd).toBe(0);
    expect(budget.textContent).toContain("不限预算");
    expect(toDefinition(latest).policy?.budgetUsd ?? 0).toBe(0);
  });

  it("shows an unlimited budget from saved data and lets the user set a limit again", async () => {
    const { user, budget } = await openBudget(0);
    expect(budget.textContent).toContain("不限预算");
    await user.click(budget);
    await user.click(await screen.findByRole("option", { name: "每次 $1" }));
    expect(latest.policy.budgetUsd).toBe(1);
  });

  it("uses clear single-flow concurrency wording without the 3-number hint", async () => {
    const user = userEvent.setup();
    render(<Host budgetUsd={0} />);
    const concurrency = await screen.findByRole("combobox", { name: "流程并发度" });
    await waitFor(() => expect(concurrency.textContent).toMatch(/跟随工作区默认（单流程最多同时运行 \d+ 次）/));
    expect(screen.queryByText(/Workspace 上限/)).toBeNull();
    await user.click(concurrency);
    await user.click(await screen.findByRole("option", { name: "自定义并发上限" }));
    expect(screen.getByLabelText("自定义并发上限")).toBeTruthy();
    expect(screen.getByText(/限制本流程同时运行的实例数（最高不超过工作区上限/)).toBeTruthy();
  });
});

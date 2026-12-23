// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { MemoryRouter } from "react-router-dom";
import type { ObservabilityRun } from "../lib/types";
import { SessionHeatRow, type SessionHeatField } from "./observability-runs-page";
import { compact, money } from "../components/observability/analytics";

afterEach(cleanup);

const run: ObservabilityRun = {
  runId: "run-1", workspaceId: "workspace-1", taskId: "task-1", title: "分析告警", workloadId: "conversation-1",
  status: "completed", availability: "available", startedAt: "2026-09-13T00:00:00Z", detailExpiresAt: "2026-10-13T00:00:00Z", indexExpiresAt: "2026-12-13T00:00:00Z",
  durationMillis: 800, turns: 1, toolCalls: 3, usageKnown: true, costKnown: true, inputTokens: 120, outputTokens: 30, estimatedCostUsd: 0.0182,
};

const fields: SessionHeatField[] = [
  { label: "Cost", value: (item) => item.estimatedCostUsd, known: (item) => item.costKnown === true, format: money, tab: "cost" },
  { label: "Tool", value: (item) => item.toolCalls, known: () => true, format: compact, tab: "trace" },
];

it("保留小额真实成本、展示 Tool，并生成可辨识的热力等级", () => {
  render(<MemoryRouter><div className="grid"><SessionHeatRow workspaceId="workspace-1" run={run} row={0} fields={fields} maxes={[0.0182, 3]} /></div></MemoryRouter>);
  expect(screen.getByRole("link", { name: /Cost \$0\.0182/ }).textContent).toBe("$0.0182");
  expect(screen.getByRole("link", { name: /Tool 3/ }).getAttribute("href")).toContain("tab=trace");
  const cells = document.querySelectorAll('[data-slot="session-heat-cell"]');
  expect(cells).toHaveLength(2);
  expect(cells[0]?.getAttribute("data-level")).toBe("4");
  expect(cells[0]?.className).toContain("bg-success");
});

it("成本未知时不把零显示为真实零成本", () => {
  render(<MemoryRouter><div className="grid"><SessionHeatRow workspaceId="workspace-1" run={{ ...run, costKnown: false, estimatedCostUsd: 0 }} row={0} fields={fields} maxes={[1, 3]} /></div></MemoryRouter>);
  expect(screen.getByRole("link", { name: /Cost 未知/ }).textContent).toBe("未知");
});

// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { preloadMatchedRouteModules } from "../app";
import { EnvironmentVariableEditor } from "../components/fusion-agents/environment-variable-editor";
import { ExecutionRow } from "../features/observability/observability-runs-sections";
import { newEnvironmentVariable } from "../lib/environment-variable-draft";
import { workModeDestinationVisible } from "../lib/work-mode";
import type { ObservabilityRun } from "../lib/types";
import { ceEdition } from "./ce";
import { activeEdition, resolveRuntimeEdition } from "./index";

describe("Console edition plugin boundary", () => {
  afterEach(() => {
    cleanup();
    delete window.__FUSION_CONFIG__;
  });

  it("enables Managed Agents, Automations, and Environments in CE while isolating Zero-Plaintext Gateway & EE modules", () => {
    window.__FUSION_CONFIG__ = { workMode: "all", edition: "ce" };
    expect(resolveRuntimeEdition()).toBe("ce");
    expect(activeEdition().id).toBe("ce");

    expect(activeEdition().capabilities.autopilot).toBe(true);
    expect(activeEdition().capabilities.zeroPlaintextGateway).toBe(false);
    expect(activeEdition().capabilities.groupCollaboration).toBe(false);
    expect(activeEdition().capabilities.deepObservability).toBe(false);
    expect(activeEdition().capabilities.customRbac).toBe(false);

    expect(activeEdition().isPrimaryDestinationVisible("chat") && workModeDestinationVisible("chat")).toBe(true);
    expect(activeEdition().isPrimaryDestinationVisible("workflow") && workModeDestinationVisible("workflow")).toBe(true);
    expect(activeEdition().isPrimaryDestinationVisible("observability") && workModeDestinationVisible("observability")).toBe(true);
    expect(activeEdition().isPrimaryDestinationVisible("marketplace") && workModeDestinationVisible("marketplace")).toBe(true);
    expect(activeEdition().isPrimaryDestinationVisible("connectors") && workModeDestinationVisible("connectors")).toBe(true);
    expect(activeEdition().isPrimaryDestinationVisible("managedAgents")).toBe(true);
    expect(activeEdition().isPrimaryDestinationVisible("automations")).toBe(true);
    expect(activeEdition().isPrimaryDestinationVisible("environments")).toBe(true);

    expect(ceEdition.isContextNavItemVisible("platform-sandbox-automations")).toBe(true);
    expect(ceEdition.isContextNavItemVisible("observe-overview")).toBe(true);
    expect(ceEdition.isContextNavItemVisible("observe-runs")).toBe(true);
    expect(ceEdition.isContextNavItemVisible("observe-cost")).toBe(true);
    expect(ceEdition.isContextNavItemVisible("observe-collection")).toBe(false);
    expect(ceEdition.isContextNavItemVisible("group-sandboxes")).toBe(false);
    expect(ceEdition.isContextNavItemVisible("knowledge-sync")).toBe(false);
    expect(ceEdition.isContextNavItemVisible("knowledge-quality")).toBe(false);
    expect(ceEdition.isContextNavItemVisible("team-cost")).toBe(false);
    expect(ceEdition.isContextNavItemVisible("workspace-roles")).toBe(false);
    expect(ceEdition.isContextNavItemVisible("platform-roles")).toBe(false);

    expect(preloadMatchedRouteModules("/w/ws/observability")).toBe(2);
    expect(preloadMatchedRouteModules("/w/ws/observability/r1")).toBe(0);
    expect(preloadMatchedRouteModules("/w/ws/agents/managed")).toBe(2);
    expect(preloadMatchedRouteModules("/w/ws/agents/flows")).toBe(2);

    render(
      <EnvironmentVariableEditor
        variables={[newEnvironmentVariable("API_SECRET")]}
        onChange={() => undefined}
      />,
    );
    expect(screen.queryByLabelText(/允许出网域名/)).toBeNull();
  });

  it("renders PostgreSQL lightweight run summary trigger and OTel Trace ID copy action in CE without EE drill-down links", () => {
    window.__FUSION_CONFIG__ = { workMode: "all", edition: "ce" };
    const onSummary = vi.fn();
    const sampleRun: ObservabilityRun = {
      runId: "run-ce-1",
      taskId: "task-ce-1",
      workspaceId: "ws-1",
      title: "Fix repository lint",
      workloadKind: "workflow",
      modelId: "deepseek-chat",
      status: "completed",
      availability: "available",
      traceId: "4bf92f3577b34da6a3ce929d0e0e4736",
      startedAt: "2026-12-19T10:00:00Z",
      detailExpiresAt: "2026-12-26T10:00:00Z",
      indexExpiresAt: "2027-03-19T10:00:00Z",
      durationMillis: 4200,
      turns: 2,
      toolCalls: 3,
      inputTokens: 1200,
      outputTokens: 450,
      unclassifiedTokens: 0,
      reasoningTokens: 0,
      cacheReadTokens: 300,
      cacheWriteTokens: 0,
      estimatedCostUsd: 0.012,
      usageKnown: true,
      costKnown: true,
    };

    render(
      <MemoryRouter>
        <table>
          <tbody>
            <ExecutionRow
              run={sampleRun}
              workspaceId="ws-1"
              returnSearch=""
              selected={false}
              onSummary={onSummary}
            />
          </tbody>
        </table>
      </MemoryRouter>,
    );

    expect(document.querySelector('a[href*="/observability/run-ce-1"]')).toBeNull();
    const titleButton = screen.getByRole("button", { name: "Fix repository lint" });
    titleButton.click();
    expect(onSummary).toHaveBeenCalledTimes(1);
    expect(screen.getAllByRole("button").length).toBe(3);
  });
});

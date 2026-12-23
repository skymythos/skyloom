// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { AutomationRuntimeField } from "./automation-runtime-field";
import type { FlowStep } from "../../lib/fusion-agents/contract";

const mocks = vi.hoisted(() => ({
  listAgentRuntimeCatalog: vi.fn(),
  listAllAvailableModels: vi.fn(),
}));

vi.mock("../../lib/http-api", async (original) => ({
  ...(await original<typeof import("../../lib/http-api")>()),
  listAgentRuntimeCatalog: mocks.listAgentRuntimeCatalog,
  listAllAvailableModels: mocks.listAllAvailableModels,
}));

const step: FlowStep = {
  id: "s1",
  name: "step1",
  task: "hello",
  model: "",
  inputs: [],
  outputs: [],
  capabilities: [],
  environment: [],
  dependsOn: [],
  timeout: "60m",
  retries: "0",
};

describe("AutomationRuntimeField", () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it("offers Codex when model is automatic even if first model in catalog is Anthropic-only", async () => {
    mocks.listAgentRuntimeCatalog.mockResolvedValue([
      { runtimeId: "claude", displayName: "Claude Code", requiresTokenCapacities: false, modelProtocols: ["anthropic-messages"], workModes: [] },
      { runtimeId: "codex", displayName: "Codex CLI", requiresTokenCapacities: false, modelProtocols: ["openai-responses"], workModes: [] },
      { runtimeId: "pi", displayName: "Pi", requiresTokenCapacities: true, modelProtocols: ["anthropic-messages", "openai-responses"], workModes: [] },
    ]);
    mocks.listAllAvailableModels.mockResolvedValue([
      { gatewayId: "managed-maas", logicalName: "claude-haiku-5-5", protocol: "anthropic-messages", supportedProtocols: ["anthropic-messages"], contextWindowTokens: 1000000, maxOutputTokens: 16384 },
      { gatewayId: "managed-maas", logicalName: "gpt-6.1-terra", protocol: "openai-responses", supportedProtocols: ["openai-responses"], contextWindowTokens: 1050000, maxOutputTokens: 16384 },
    ]);

    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <FusionAgentsApiProvider api={new MockFusionAgentsApi()}>
          <MemoryRouter initialEntries={["/w/ws-1/agents/flows/new"]}>
            <Routes>
              <Route path="/w/:workspaceId/agents/flows/new" element={<AutomationRuntimeField step={step} onChange={vi.fn()} />} />
            </Routes>
          </MemoryRouter>
        </FusionAgentsApiProvider>
      </QueryClientProvider>,
    );

    const trigger = await screen.findByRole("combobox", { name: "Agent Runtime" });
    await waitFor(() => expect((trigger as HTMLButtonElement).disabled).toBe(false));
    await user.click(trigger);
    expect(await screen.findByText("Codex")).toBeTruthy();
    expect(screen.getByText("Claude")).toBeTruthy();
    expect(screen.getByText("Pi")).toBeTruthy();
  });
});

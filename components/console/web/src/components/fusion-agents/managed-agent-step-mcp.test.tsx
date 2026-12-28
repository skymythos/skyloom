// @vitest-environment jsdom

import { useState } from "react";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AutopilotManagedAgent } from "../../api/generated/models";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { discoverMCPTools, getMCPAssetPolicy, MCPAssetError } from "../../lib/mcp-assets-api";
import { ConsolePreferencesProvider } from "../console-preferences";
import { ManagedAgentStepMcp } from "./managed-agent-step-mcp";

vi.mock("../../lib/mcp-assets-api", async (original) => ({
  ...(await original<typeof import("../../lib/mcp-assets-api")>()),
  discoverMCPTools: vi.fn(),
  getMCPAssetPolicy: vi.fn(),
}));
vi.mock("../../pages/agent-capability-data", () => ({
  useAgentCapabilityCatalog: () => ({
    isPending: false,
    isError: false,
    refetch: vi.fn(),
    data: [{
      key: "mcp/asset-github",
      kind: "mcp",
      scope: "public",
      name: "github-mcp",
      displayName: "GitHub MCP",
      description: "GitHub tools",
      owner: "builtin",
      reference: { kind: "mcp", assetId: "asset-github", name: "github-mcp", version: "1.0.0", digest: "sha256:abc" },
    }],
  }),
}));

function Host({ onPatchSpy }: { onPatchSpy?: (patch: Partial<AutopilotManagedAgent>) => void }) {
  const [client] = useState(() => new QueryClient());
  const [api] = useState(() => new MockFusionAgentsApi());
  const [draft, setDraft] = useState<AutopilotManagedAgent>({
    id: "ma_1",
    workspaceId: "ws-1",
    slug: "triage",
    name: "Triage",
    sourceMode: "direct",
    revision: 1,
    hasDraftChanges: true,
    skills: [],
    knowledge: [],
    mcpBindings: [{ mcpId: "mcp/asset-github@1.0.0", credentialMode: "workspace", toolPolicies: {} }],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: { openApiEnabled: true },
    createdAt: "2026-12-08T00:00:00Z",
    updatedAt: "2026-12-08T00:00:00Z",
  });

  return (
    <ConsolePreferencesProvider>
      <QueryClientProvider client={client}>
        <FusionAgentsApiProvider api={api}>
          <MemoryRouter>
            <ManagedAgentStepMcp
              workspaceId="ws-1"
              draft={draft}
              selectedEnv={{ id: "env-1", workspaceId: "ws-1", scope: "workspace", name: "Prod", description: "", revision: 1, values: [], assetValues: [], usedBy: [] }}
              onPatch={(patch) => {
                setDraft((prev) => ({ ...prev, ...patch }));
                onPatchSpy?.(patch);
              }}
              onConfigureEnvironment={() => {}}
            />
          </MemoryRouter>
        </FusionAgentsApiProvider>
      </QueryClientProvider>
    </ConsolePreferencesProvider>
  );
}

describe("ManagedAgentStepMcp catalog & policy", () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it("keeps catalog collapsed initially and lazy-loads tools & Marketplace policy on expand", async () => {
    const user = userEvent.setup();
    vi.mocked(discoverMCPTools).mockResolvedValueOnce({
      version: "1.0.0",
      tools: [
        { name: "list_issues", description: "List issues", inputSchema: {} },
        { name: "delete_repo", description: "Delete repository", inputSchema: {} },
      ],
    });
    vi.mocked(getMCPAssetPolicy).mockResolvedValueOnce({
      assetId: "asset-github",
      builtin: false,
      enabled: true,
      defaultPolicy: "ask",
      toolPolicies: { delete_repo: "deny" },
      revision: 1,
    });

    const onPatchSpy = vi.fn();
    render(<Host onPatchSpy={onPatchSpy} />);

    expect(discoverMCPTools).not.toHaveBeenCalled();
    expect(getMCPAssetPolicy).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: "配置工具" }));

    await waitFor(() => {
      expect(discoverMCPTools).toHaveBeenCalledTimes(1);
      expect(getMCPAssetPolicy).toHaveBeenCalledWith("asset-github");
      expect(screen.getByText("delete_repo")).toBeTruthy();
    });

    // Marketplace deny tool is locked and has no override select
    expect(screen.getByText("市场已禁用（不可放宽）")).toBeTruthy();
    expect(screen.queryByRole("combobox", { name: "delete_repo" })).toBeNull();

    await user.click(screen.getByRole("combobox", { name: "list_issues" }));
    expect(screen.queryByRole("option", { name: "Allow（自动放行）" })).toBeNull();
    await user.click(await screen.findByRole("option", { name: "Deny（明确禁止）" }));
    expect(onPatchSpy).toHaveBeenLastCalledWith({
      mcpBindings: [{ mcpId: "mcp/asset-github@1.0.0", credentialMode: "workspace", toolPolicies: { list_issues: "deny" } }],
    });
  });

  it("matches deserialized mcpBindings in checkbox state, toggles cleanly, and supports catalog retry", async () => {
    const user = userEvent.setup();
    vi.mocked(discoverMCPTools)
      .mockRejectedValueOnce(new MCPAssetError("marketplace.mcp.upstream_timeout", "timeout"))
      .mockResolvedValueOnce({ version: "1.0.0", tools: [{ name: "list_issues", description: "List issues", inputSchema: {} }] });
    vi.mocked(getMCPAssetPolicy).mockResolvedValue({
      assetId: "asset-github",
      builtin: false,
      enabled: true,
      defaultPolicy: "ask",
      toolPolicies: {},
      revision: 1,
    });

    const onPatchSpy = vi.fn();
    render(<Host onPatchSpy={onPatchSpy} />);

    await user.click(screen.getByRole("button", { name: "配置工具" }));
    await waitFor(() => expect(screen.getByText(/超时/)).toBeTruthy());
    await user.click(screen.getByRole("button", { name: "重新获取" }));
    await waitFor(() => expect(screen.getByText("list_issues")).toBeTruthy());

    await user.click(screen.getByRole("button", { name: "扩展能力" }));
    const checkbox = screen.getByRole("checkbox", { name: "GitHub MCP" });
    expect(checkbox.getAttribute("data-state")).toBe("checked");
    await user.click(checkbox);
    await user.click(screen.getByRole("button", { name: "完成" }));
    expect(onPatchSpy).toHaveBeenLastCalledWith({ skills: [], mcpBindings: [] });
  });
  it("does not enable overrides when the marketplace policy cannot be loaded", async () => {
    const user = userEvent.setup();
    vi.mocked(discoverMCPTools).mockResolvedValueOnce({ version: "1.0.0", tools: [{ name: "list_issues", description: "List issues", inputSchema: {} }] });
    vi.mocked(getMCPAssetPolicy).mockRejectedValueOnce(new Error("unavailable"));
    render(<Host />);
    await user.click(screen.getByRole("button", { name: "配置工具" }));
    await screen.findByText(/无法读取市场策略/);
    expect(screen.queryByRole("combobox", { name: "list_issues" })).toBeNull();
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("does not warn about missing workspace environment variables when MCP bindings only use OBO mode", async () => {
    const client = new QueryClient();
    const api = new MockFusionAgentsApi();
    const listCapSpy = vi.spyOn(api, "listCapabilities").mockResolvedValue([
      {
        id: "mcp/asset-github@1.0.0",
        ref: "mcp/asset-github@1.0.0",
        kind: "mcp",
        name: "github-mcp",
        version: "1.0.0",
        template: { platformKeys: ["GITHUB_TOKEN"], ownKeys: [] },
      },
    ]);
    const oboDraft: AutopilotManagedAgent = {
      id: "ma_obo",
      workspaceId: "ws-1",
      slug: "obo-agent",
      name: "OBO Agent",
      sourceMode: "direct",
      revision: 1,
      hasDraftChanges: true,
      skills: [],
      knowledge: [],
      mcpBindings: [{ mcpId: "mcp/asset-github@1.0.0", credentialMode: "obo", toolPolicies: {} }],
      memory: { keepPerUserHistory: true, extractSharedInsights: false },
      channels: { openApiEnabled: true },
      createdAt: "2026-12-08T00:00:00Z",
      updatedAt: "2026-12-08T00:00:00Z",
    };
    render(
      <ConsolePreferencesProvider>
        <QueryClientProvider client={client}>
          <FusionAgentsApiProvider api={api}>
            <MemoryRouter>
              <ManagedAgentStepMcp workspaceId="ws-1" draft={oboDraft} selectedEnv={null} onPatch={() => {}} onConfigureEnvironment={() => {}} />
            </MemoryRouter>
          </FusionAgentsApiProvider>
        </QueryClientProvider>
      </ConsolePreferencesProvider>,
    );
    await waitFor(() => expect(screen.getAllByText("GitHub MCP").length).toBeGreaterThan(0));
    expect(listCapSpy).not.toHaveBeenCalledWith(["mcp/asset-github@1.0.0"]);
    expect(screen.queryByText(/GITHUB_TOKEN|缺失环境变量|缺少运行环境/)).toBeNull();
  });
});

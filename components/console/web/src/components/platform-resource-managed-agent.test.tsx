// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { PlatformResourceManagedAgent } from "./platform-resource-managed-agent";
import { autopilotAgentsSave } from "../api/generated/autopilot/autopilot";

vi.mock("../api/generated/autopilot/autopilot", async (orig) => ({
  ...(await orig<typeof import("../api/generated/autopilot/autopilot")>()),
  autopilotAgentsSave: vi.fn(),
}));
vi.mock("../lib/http-api", async (orig) => ({
  ...(await orig<typeof import("../lib/http-api")>()),
  listManagedRoleModels: vi.fn().mockResolvedValue({ models: [] }),
}));
vi.mock("../pages/agent-capability-data", async (orig) => ({
  ...(await orig<typeof import("../pages/agent-capability-data")>()),
  useAgentCapabilityCatalog: () => ({ data: [], isPending: false, isError: false, refetch: vi.fn() }),
}));

afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

describe("PlatformResourceManagedAgent legacy employee proposal", () => {
  it("normalizes sourceMode=employee without employeeRefId to direct and submits cleanly", async () => {
    vi.mocked(autopilotAgentsSave).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        id: "agent-1",
        workspaceId: "ws-1",
        slug: "legacy-bot",
        name: "Legacy Bot",
        sourceMode: "direct",
        revision: 1,
        hasDraftChanges: true,
        skills: [],
        mcpBindings: [],
        memory: { keepPerUserHistory: true, extractSharedInsights: false },
        channels: { openApiEnabled: true, imEnabled: false, imVersionMode: "follow_latest", imBindings: [] },
        createdAt: "2026-12-20T00:00:00Z",
        updatedAt: "2026-12-20T00:00:00Z",
      },
    });
    const onCreated = vi.fn();
    render(
      <MemoryRouter>
        <QueryClientProvider client={new QueryClient()}>
          <PlatformResourceManagedAgent
            draftId="draft-1"
            kind="managed_agent"
            scope="workspace"
            workspaceId="ws-1"
            revision={1}
            source={JSON.stringify({ name: "Legacy Bot", sourceMode: "employee", instructions: "Hello" })}
            onChange={vi.fn()}
            onBusyChange={vi.fn()}
            onCreated={onCreated}
            onCancel={vi.fn()}
          />
        </QueryClientProvider>
      </MemoryRouter>,
    );
    await userEvent.setup().click(screen.getByRole("button", { name: /保存|创建|Save|Create/ }));
    await waitFor(() => expect(autopilotAgentsSave).toHaveBeenCalledTimes(1));
    expect(vi.mocked(autopilotAgentsSave).mock.calls[0][0].agent.sourceMode).toBe("direct");
    expect(onCreated).toHaveBeenCalledOnce();
  });
});

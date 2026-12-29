// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { RegistryCapabilityCard } from "../components/marketplace-capability-card";
import { ComposerToolbarDismissContext } from "../components/ui/overlay-layer-context";
import { Popover, PopoverContent, PopoverTrigger } from "../components/ui/popover";
import { SelectControl } from "../components/ui/select";
import * as edition from "../edition";
import { useEmployeeEditorSections } from "../components/employee/employee-editor-layout";
import { ManagedAgentDetail } from "../components/fusion-agents/editor/managed-agent-detail";
import { ManagedAgentsPage } from "../pages/fusion-agents/managed-agents-page";
import * as autopilotQueries from "./autopilot/queries";
import * as fusionAgentsApiCtx from "./fusion-agents/api-context";
import * as authApi from "./auth-api";
import { colleagueApi } from "./colleague-api";
import { Route, Routes } from "react-router-dom";
import type { AutopilotManagedAgent } from "../api/generated/models";
import type { Capability } from "./types";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("Feishu feedback round 3 regressions", () => {
  it("shows formal version and unpublished changes badge when capability has tags.preview snapshot", () => {
    const item: Capability = {
      id: "cap-1",
      workspaceId: "ws-1",
      scope: "workspace_private",
      kind: "skill",
      name: "grafana-readonly",
      displayName: "Grafana Readonly",
      owner: "Alice",
      tags: { latest: "1.0.0", preview: "0.0.0-saved.abcdef123456" },
      tagRevision: 2,
      releases: [
        { version: "1.0.0", sha256: "sha256:1", manifestSha256: "sha256:1", size: 10, manifest: { apiVersion: "v1", kind: "skill", name: "grafana-readonly", owner: "Alice", version: "1.0.0", raw: "" }, publishedAt: "2026-12-20T00:00:00Z" },
      ],
    };
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <RegistryCapabilityCard
            workspaceId="ws-1"
            item={item}
            description=""
            tags={[]}
            canManage={false}
            canDelete={false}
            onEdit={() => {}}
            onDelete={() => {}}
            referencingAgentCount={0}
          />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(screen.getByText(/1\.0\.0/)).toBeTruthy();
    expect(screen.getByText("含未发布修改")).toBeTruthy();
    expect(screen.queryByText("草稿快照 · 未发布")).toBeNull();
  });

  it("closes nested Popover and SelectControl when toolbar dismiss signal increments", async () => {
    const user = userEvent.setup();
    const view = render(
      <ComposerToolbarDismissContext.Provider value={0}>
        <Popover>
          <PopoverTrigger asChild><button type="button">Open Pop</button></PopoverTrigger>
          <PopoverContent>Pop Body</PopoverContent>
        </Popover>
        <SelectControl
          ariaLabel="Mode"
          value="a"
          placeholder="Mode"
          options={[{ value: "a", label: "Alpha" }, { value: "b", label: "Beta" }]}
          onChange={() => {}}
        />
      </ComposerToolbarDismissContext.Provider>,
    );
    await user.click(screen.getByRole("button", { name: "Open Pop" }));
    expect(await screen.findByText("Pop Body")).toBeTruthy();
    view.rerender(
      <ComposerToolbarDismissContext.Provider value={1}>
        <Popover>
          <PopoverTrigger asChild><button type="button">Open Pop</button></PopoverTrigger>
          <PopoverContent>Pop Body</PopoverContent>
        </Popover>
        <SelectControl
          ariaLabel="Mode"
          value="a"
          placeholder="Mode"
          options={[{ value: "a", label: "Alpha" }, { value: "b", label: "Beta" }]}
          onChange={() => {}}
        />
      </ComposerToolbarDismissContext.Provider>,
    );
    expect(screen.queryByText("Pop Body")).toBeNull();

    await user.click(screen.getByRole("combobox", { name: "Mode" }));
    expect(await screen.findByRole("option", { name: "Beta" })).toBeTruthy();
    view.rerender(
      <ComposerToolbarDismissContext.Provider value={2}>
        <Popover>
          <PopoverTrigger asChild><button type="button">Open Pop</button></PopoverTrigger>
          <PopoverContent>Pop Body</PopoverContent>
        </Popover>
        <SelectControl
          ariaLabel="Mode"
          value="a"
          placeholder="Mode"
          options={[{ value: "a", label: "Alpha" }, { value: "b", label: "Beta" }]}
          onChange={() => {}}
        />
      </ComposerToolbarDismissContext.Provider>,
    );
    expect(screen.queryByRole("option", { name: "Beta" })).toBeNull();
  });

  it("hides training section when employeeAutonomousTraining capability is disabled", () => {
    const base = edition.activeEdition();
    vi.spyOn(edition, "activeEdition").mockReturnValue({
      ...base,
      capabilities: { ...base.capabilities, employeeAutonomousTraining: false },
    });
    function Probe() {
      const sections = useEmployeeEditorSections("detail");
      return <div>{sections.map((s) => s.id).join(",")}</div>;
    }
    const { container } = render(<Probe />);
    expect(container.textContent).toBe("teach,mcp");
  });

  it("echoes employee source name for both legacy employeeRefId and structured employeeSource drafts", async () => {
    vi.spyOn(authApi, "useCurrentIdentity").mockReturnValue({
      data: { userId: "user-1" },
      isSuccess: true,
    } as never);
    vi.spyOn(colleagueApi, "list").mockResolvedValue({
      items: [{ id: "emp-1", name: "MaaS Admin 问题分析专员" }],
      total: 1,
    } as never);
    const baseAgent: AutopilotManagedAgent = {
      id: "ma_1",
      workspaceId: "ws-1",
      slug: "ma_1",
      name: "MaaS Admin 问题分析助手",
      sourceMode: "employee",
      employeeRefId: "emp-1",
      revision: 1,
      hasDraftChanges: false,
      skills: [],
      mcpBindings: [],
      memory: {},
      channels: {},
      createdAt: "2026-12-20T00:00:00Z",
      updatedAt: "2026-12-20T00:00:00Z",
    };
    vi.spyOn(autopilotQueries, "useAutopilotSessions").mockReturnValue({ data: [], isSuccess: true, isPending: false, isError: false } as never);
    const noopSave = vi.fn().mockImplementation(async (next: Partial<AutopilotManagedAgent>) => ({ ...baseAgent, ...next }));
    const { rerender } = render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter>
          <ManagedAgentDetail
            draft={baseAgent}
            missingEnvKeys={[]}
            hasWorkspaceMcps={false}
            busy={false}
            tab="triggers"
            onTab={() => {}}
            feedback={null}
            onSavePatch={noopSave}
            onSaveTriggers={async () => baseAgent}
            onToggleIM={async () => {}}
            onAgentUpdated={() => {}}
            onOpenCredentials={() => {}}
            onDelete={() => {}}
          />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("@MaaS Admin 问题分析专员")).toBeTruthy();

    rerender(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter>
          <ManagedAgentDetail
            draft={{ ...baseAgent, employeeRefId: undefined, employeeSource: { employeeId: "emp-1", revision: 3, configurationDigest: "d" } }}
            missingEnvKeys={[]}
            hasWorkspaceMcps={false}
            busy={false}
            tab="triggers"
            onTab={() => {}}
            feedback={null}
            onSavePatch={noopSave}
            onSaveTriggers={async () => baseAgent}
            onToggleIM={async () => {}}
            onAgentUpdated={() => {}}
            onOpenCredentials={() => {}}
            onDelete={() => {}}
          />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("@MaaS Admin 问题分析专员")).toBeTruthy();
  });

  it("enforces delete_own vs delete_any in ManagedAgentsPage and ManagedAgentDetail for regular members", async () => {
    const user = userEvent.setup();
    vi.spyOn(authApi, "useCurrentIdentity").mockReturnValue({
      data: {
        userId: "u-member",
        platformRole: "user",
        platformPermissions: [],
        globalWorkspacePermissions: [],
        workspaceMemberships: [{
          workspaceId: "ws-1",
          role: "workspace_member",
          permissions: ["agent.managed:read", "agent.managed:write", "agent.managed:delete_own"],
        }],
      },
      isSuccess: true,
    } as never);
    const ownAgent: AutopilotManagedAgent = {
      id: "ma-own", workspaceId: "ws-1", slug: "ma-own", name: "Own Agent",
      sourceMode: "direct", revision: 1, hasDraftChanges: false, skills: [], mcpBindings: [],
      memory: {}, channels: {}, createdBy: "u-member",
      createdAt: "2026-12-20T00:00:00Z", updatedAt: "2026-12-20T00:00:00Z",
    };
    const otherAgent: AutopilotManagedAgent = { ...ownAgent, id: "ma-other", slug: "ma-other", name: "Other Agent", createdBy: "u-other" };
    vi.spyOn(autopilotQueries, "useAutopilotAgents").mockReturnValue({ data: [ownAgent, otherAgent], isSuccess: true, isPending: false, isError: false } as never);
    vi.spyOn(autopilotQueries, "useAutopilotSessions").mockReturnValue({ data: [], isSuccess: true, isPending: false, isError: false } as never);
    vi.spyOn(autopilotQueries, "usePublishedManagedAgents").mockReturnValue({ data: [], isSuccess: true, isPending: false, isError: false } as never);
    vi.spyOn(fusionAgentsApiCtx, "useEnvironments").mockReturnValue({ data: [], isSuccess: true, isPending: false, isError: false } as never);

    const listView = render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={["/w/ws-1/agents/managed"]}>
          <Routes><Route path="/w/:workspaceId/agents/managed" element={<ManagedAgentsPage />} /></Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await user.click(screen.getByRole("button", { name: "操作 Own Agent" }));
    const ownDelete = await screen.findByRole("menuitem", { name: "删除" });
    expect(ownDelete.getAttribute("aria-disabled")).not.toBe("true");
    await user.keyboard("{Escape}");

    await user.click(screen.getByRole("button", { name: "操作 Other Agent" }));
    const otherDelete = await screen.findByRole("menuitem", { name: "删除" });
    expect(otherDelete.getAttribute("aria-disabled")).toBe("true");
    listView.unmount();

    const detailOther = render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter>
          <ManagedAgentDetail
            draft={otherAgent} busy={false} tab="triggers"
            onTab={() => {}} onDelete={() => {}} feedback={null}
          />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(screen.queryByRole("button", { name: "删除" })).toBeNull();
    detailOther.unmount();

    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter>
          <ManagedAgentDetail
            draft={ownAgent} busy={false} tab="triggers"
            onTab={() => {}} onDelete={() => {}} feedback={null}
          />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(screen.getByRole("button", { name: "删除" })).toBeTruthy();
  });
});

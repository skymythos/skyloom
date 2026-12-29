// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as autopilotApi from "../api/generated/autopilot/autopilot";
import * as employeeApi from "../api/generated/employee/employee";
import { EmployeeMcpEditor } from "../components/employee/employee-mcp-editor";
import { IMChannelForm } from "../components/fusion-agents/deploy/im-channel-form";
import { IM_PLATFORMS } from "../components/fusion-agents/deploy/im-platforms";
import { AUTH_ME_QUERY_KEY } from "../lib/auth-api";
import { colleagueApi } from "../lib/colleague-api";
import * as envConfigApi from "../lib/environment-config-api";
import { MockFusionAgentsApi } from "../lib/fusion-agents/test/mock-api";
import * as httpApi from "../lib/http-api";
import * as mcpAssetsApi from "../lib/mcp-assets-api";
import * as workspaceSettingsApi from "../lib/workspace-settings-api";
import { ConnectorWorkspaceShared } from "../components/connectors/connector-workspace-shared";
import { FusionAgentsRoutes } from "./fusion-agents/routes";
import type { FusionManagedCapabilityRef } from "./fusion-managed-role";

vi.mock("../api/generated/employee/employee", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api/generated/employee/employee")>()),
  employeesList: vi.fn(),
}));

vi.mock("../api/generated/autopilot/autopilot", () => ({
  autopilotAgentsList: vi.fn(),
  autopilotAgentsGet: vi.fn(),
  autopilotAgentsSave: vi.fn(),
  autopilotAgentsBindIM: vi.fn(),
  autopilotAgentsSetIMState: vi.fn(),
  autopilotAgentsUnbindIM: vi.fn(),
  autopilotAgentsDelete: vi.fn(),
  autopilotAgentsPublish: vi.fn(),
  autopilotAgentsPublishPreview: vi.fn(),
  autopilotAgentUsageList: vi.fn(),
  autopilotPublishedAgentsList: vi.fn(),
  autopilotSessionsCreate: vi.fn(),
  autopilotSessionsList: vi.fn(),
  autopilotSessionsGet: vi.fn(),
  autopilotSessionsPostEvent: vi.fn(),
  getAutopilotSessionsStreamUrl: vi.fn((id: string) => `/api/v1/autopilot/sessions/${id}/stream`),
}));

vi.mock("../lib/environment-config-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/environment-config-api")>()),
  ensureWorkspaceDefaultEnvironment: vi.fn(),
  listEnvironmentVariables: vi.fn(),
  saveEnvironmentVariable: vi.fn(),
  getArtifactEnvironmentTemplate: vi.fn(),
}));

vi.mock("../lib/http-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/http-api")>()),
  listMarketplaceAssets: vi.fn(),
  listSkillDrafts: vi.fn(),
  listCapabilities: vi.fn(),
  listAvailableModels: vi.fn(),
  listGitConnectors: vi.fn(),
  listSkillSources: vi.fn(),
}));

vi.mock("../lib/mcp-assets-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/mcp-assets-api")>()),
  discoverMCPTools: vi.fn(),
  readMCPAssetContent: vi.fn(),
  getMCPAssetPolicy: vi.fn(),
}));

vi.mock("../lib/workspace-settings-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/workspace-settings-api")>()),
  getWorkspaceCredentials: vi.fn(),
}));

const adminIdentity = {
  userId: "u-admin",
  displayName: "Admin",
  isAdmin: true,
  platformRole: "admin",
  workspaceMemberships: [{ workspaceId: "ws-1", workspaceName: "财务运营", role: "workspace_admin" }],
};

class MockEventSource {
  onerror: (() => void) | null = null;
  addEventListener() {}
  close() {}
}

describe("Phase 2 onboarding & employee-scoped credential closed loop", () => {
  const originalEventSource = globalThis.EventSource;

  beforeEach(() => {
    vi.clearAllMocks();
    globalThis.EventSource = MockEventSource as unknown as typeof EventSource;
    vi.mocked(envConfigApi.ensureWorkspaceDefaultEnvironment).mockResolvedValue({
      id: "env-ws-1",
      workspaceId: "ws-1",
      scope: "workspace",
      name: "default",
      description: "",
      revision: 1,
      createdAt: "2026-12-06T00:00:00Z",
      updatedAt: "2026-12-06T00:00:00Z",
    });
    vi.mocked(httpApi.listCapabilities).mockResolvedValue([]);
    vi.mocked(httpApi.listMarketplaceAssets).mockResolvedValue([]);
    vi.mocked(httpApi.listSkillDrafts).mockResolvedValue([]);
    vi.mocked(httpApi.listAvailableModels).mockResolvedValue([]);
    vi.mocked(httpApi.listGitConnectors).mockResolvedValue([]);
    vi.mocked(httpApi.listSkillSources).mockResolvedValue([]);
    vi.mocked(workspaceSettingsApi.getWorkspaceCredentials).mockResolvedValue([]);
    vi.mocked(employeeApi.employeesList).mockResolvedValue({
      code: "ok",
      info: "",
      data: [
        { employeeId: "emp-audit", displayName: "财务查账专员", responsibility: "核对账单", kind: "professional", lifecycle: "active", revision: 1, readiness: { state: "ready", reasons: [] } },
        { employeeId: "emp-legal", displayName: "合同合规专员", responsibility: "审查合同", kind: "professional", lifecycle: "active", revision: 1, readiness: { state: "ready", reasons: [] } },
      ],
      total: 2,
      page: 1,
      size: 100,
    } as never);
  });

  afterEach(() => {
    cleanup();
    globalThis.EventSource = originalEventSource;
  });

  it("enforces single-mode employee allowlist checklist in ConnectorWorkspaceShared and supports 1-click employee grant", async () => {
    vi.mocked(httpApi.listSkillDrafts).mockResolvedValue([
      {
        name: "bill-reconcile",
        displayName: "账单分页核对技能",
        description: "分页拉取账单并核对税额",
        scope: "workspace_private",
        workspaceId: "ws-1",
        latestVersion: "0.0.0-saved.1",
        requiredSecrets: ["ERP_SIGN_SECRET"],
      } as never,
    ]);
    vi.mocked(envConfigApi.listEnvironmentVariables).mockResolvedValue([
      {
        key: "ERP_SIGN_SECRET",
        binding: { kind: "literal", value: "" },
        resolution: { status: "resolved" as const, secret: true, missingKeys: [] },
        secret: true,
        configured: true,
        allowedEmployeeIds: ["emp-legal"],
        employeeAllowlistSet: true,
        revision: 3,
      },
    ]);
    vi.mocked(envConfigApi.saveEnvironmentVariable).mockImplementation(async (input) => ({
      key: input.key,
      binding: input.binding,
      resolution: { status: "resolved" as const, secret: true, missingKeys: [] },
      secret: input.secret,
      configured: true,
      allowedEmployeeIds: input.allowedEmployeeIds,
      employeeAllowlistSet: true,
      revision: input.expectedRevision + 1,
    }));

    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(AUTH_ME_QUERY_KEY, adminIdentity);

    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/w/ws-1/connectors?scope=shared&employeeId=emp-audit"]}>
          <ConnectorWorkspaceShared workspaceId="ws-1" identity={adminIdentity as never} />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("账单分页核对技能")).toBeTruthy();
    const empLink = await screen.findByRole("link", { name: /@合同合规专员/ });
    expect(empLink.getAttribute("href")).toBe("/w/ws-1/my-ai?section=employees&employee=emp-legal&tab=mcp");

    const quickGrant = await screen.findByRole("button", { name: /放行 @财务查账专员/ });
    await user.click(quickGrant);

    await waitFor(() =>
      expect(envConfigApi.saveEnvironmentVariable).toHaveBeenCalledWith(
        expect.objectContaining({
          environmentId: "env-ws-1",
          key: "ERP_SIGN_SECRET",
          allowedEmployeeIds: ["emp-legal", "emp-audit"],
          expectedRevision: 3,
        }),
      ),
    );

    await user.click(screen.getByRole("button", { name: "密钥与授权" }));
    const dialog = await screen.findByRole("dialog", { name: "账单分页核对技能" });
    expect(within(dialog).getByText("可用数字员工")).toBeTruthy();
    expect(within(dialog).queryByText(/本工作区全部数字员工可用/)).toBeNull();
    expect(within(dialog).queryByText(/仅指定数字员工可用/)).toBeNull();
  });

  it("discovers MCP tools using workspace shared environment and employeeId in EmployeeMcpEditor and renders Skill requiredSecrets", async () => {
    const mcpContent = {
      mcpServers: {
        erp: {
          url: "https://erp.example.com/mcp",
          parameterBindings: [{ target: "header", name: "X-API-Key", envRef: "ERP_API_KEY" }],
        },
      },
    };
    vi.mocked(mcpAssetsApi.readMCPAssetContent).mockReturnValue(mcpContent as never);
    vi.mocked(httpApi.listMarketplaceAssets).mockImplementation(async (params) => {
      if (params.kind === "mcp" && params.scope === "workspace") {
        return [
          {
            id: "mcp-erp-1",
            kind: "mcp",
            scope: "workspace",
            status: "active",
            maintenanceWorkspaceId: "ws-1",
            name: "erp-billing",
            displayName: "ERP 账单查询服务",
            authorUserId: "u-admin",
            latestVersion: "1.0.0",
            releases: [
              {
                version: "1.0.0",
                digest: `sha256:${"b".repeat(64)}`,
                content: mcpContent,
              },
            ],
          } as never,
        ];
      }
      return [];
    });
    vi.mocked(httpApi.listSkillDrafts).mockResolvedValue([
      {
        capabilityId: "cap-bill-1",
        name: "bill-reconcile",
        displayName: "账单分页核对技能",
        description: "分页核对账单",
        scope: "workspace_private",
        workspaceId: "ws-1",
        owner: "u-admin",
        latestVersion: "0.0.0-saved.1",
        latestDigest: `sha256:${"c".repeat(64)}`,
        requiredSecrets: ["ERP_SIGN_SECRET"],
      } as never,
    ]);
    vi.mocked(envConfigApi.listEnvironmentVariables).mockResolvedValue([
      {
        key: "ERP_API_KEY",
        binding: { kind: "literal", value: "" },
        resolution: { status: "resolved" as const, secret: true, missingKeys: [] },
        secret: true,
        configured: true,
        allowedEmployeeIds: ["emp-audit"],
        employeeAllowlistSet: true,
        revision: 1,
      },
      {
        key: "ERP_SIGN_SECRET",
        binding: { kind: "literal", value: "" },
        resolution: { status: "resolved" as const, secret: true, missingKeys: [] },
        secret: true,
        configured: true,
        allowedEmployeeIds: ["emp-audit"],
        employeeAllowlistSet: true,
        revision: 1,
      },
    ]);
    vi.mocked(mcpAssetsApi.getMCPAssetPolicy).mockResolvedValue({
      assetId: "mcp-erp-1",
      builtin: false,
      enabled: true,
      defaultPolicy: "allow",
      toolPolicies: {},
      revision: 1,
    });
    vi.mocked(mcpAssetsApi.discoverMCPTools).mockResolvedValue({
      version: "1.0.0",
      tools: [{ name: "query_customer_bills", description: "按客户查询分页账单", inputSchema: {} }],
    });

    let currentRefs: FusionManagedCapabilityRef[] = [
      {
        kind: "mcp",
        assetId: "mcp-erp-1",
        name: "erp-billing",
        version: "1.0.0",
        digest: `sha256:${"b".repeat(64)}`,
        credentialMode: "workspace",
      },
      {
        kind: "skill",
        name: "bill-reconcile",
        version: "0.0.0-saved.1",
        digest: `sha256:${"c".repeat(64)}`,
      },
    ];

    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(AUTH_ME_QUERY_KEY, adminIdentity);

    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/w/ws-1/my-ai?section=employees&employee=emp-audit&tab=mcp"]}>
          <EmployeeMcpEditor
            workspaceId="ws-1"
            employeeId="emp-audit"
            capabilities={currentRefs}
            onChange={(next) => {
              currentRefs = next;
            }}
          />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("脚本凭据")).toBeTruthy();
    expect(screen.getByText("ERP_SIGN_SECRET")).toBeTruthy();

    await user.click(await screen.findByRole("button", { name: "配置工具" }));
    await waitFor(() =>
      expect(mcpAssetsApi.discoverMCPTools).toHaveBeenCalledWith(
        expect.any(Function),
        expect.objectContaining({
          assetId: "mcp-erp-1",
          workspaceId: "ws-1",
          environmentId: "env-ws-1",
          credentialMode: "workspace",
          employeeId: "emp-audit",
        }),
        expect.any(String),
      ),
    );
    expect(await screen.findByText("query_customer_bills")).toBeTruthy();
  });

  it("removes IM version controls from IMChannelForm and renders Feishu 3-step connectivity check + permissions copy", async () => {
    const feishu = IM_PLATFORMS.find((p) => p.id === "feishu")!;
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(AUTH_ME_QUERY_KEY, adminIdentity);

    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <IMChannelForm
            workspaceId="ws-1"
            draft={{
              id: "ma-1",
              workspaceId: "ws-1",
              slug: "ma-1",
              name: "财务查账服务",
              sourceMode: "employee",
              employeeRefId: "emp-audit",
              revision: 1,
              hasDraftChanges: false,
              channels: { openApiEnabled: true, imEnabled: true, imBindings: [] },
              memory: {},
              createdAt: "2026-12-06T00:00:00Z",
              updatedAt: "2026-12-06T00:00:00Z",
            }}
            platform={feishu}
            binding={{
              connectionId: "aim-1",
              provider: "feishu",
              enabled: true,
              botName: "@财务查账助手",
              maskedAppId: "cli_***8899",
              health: "ready",
              statusText: "已连接",
              updatedAt: "2026-12-06T00:00:00Z",
            }}
            orgEnabled
            orgLoading={false}
            orgError={false}
            onAgentUpdated={vi.fn()}
            onUnavailableUnbound={vi.fn()}
          />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(screen.queryByText("IM 生效版本模式")).toBeNull();
    expect(screen.queryByLabelText("锁定版本号")).toBeNull();
    expect(await screen.findByText("连通性自检")).toBeTruthy();
    expect(screen.getByText("1. 应用凭据已校验")).toBeTruthy();
    expect(screen.getByText("2. 事件连接已就绪")).toBeTruthy();
    expect(screen.getByRole("button", { name: "复制权限 JSON" })).toBeTruthy();
  });

  it("renders self-healing diagnosis card on failed session and creates Starter Kit skeleton in 1 click", async () => {
    vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotPublishedAgentsList).mockResolvedValue({ code: "ok", info: "", data: [] });
    vi.mocked(autopilotApi.autopilotAgentUsageList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    vi.mocked(autopilotApi.autopilotSessionsGet).mockResolvedValue({
      code: "ok",
      info: "",
      data: {
        session: {
          id: "sess-unauth-1",
          workspaceId: "ws-1",
          agentId: "ma-1",
          agentSlug: "ma-1",
          agentVersion: 1,
          managedRunId: "mr-1",
          channel: "im:feishu",
          status: "failed",
          turnCount: 1,
          errorMessage: "workspace secret denied (employee_unauthorized:emp-audit): ERP_API_KEY",
          createdAt: "2026-12-06T00:00:00Z",
          updatedAt: "2026-12-06T00:01:00Z",
        },
        events: [],
      },
    });

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(AUTH_ME_QUERY_KEY, adminIdentity);
    const api = new MockFusionAgentsApi({ stepMs: 0 });

    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/w/ws-1/agents/sessions/sess-unauth-1"]}>
          <Routes>
            <Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("故障诊断")).toBeTruthy();
    const fixLink = screen.getByRole("link", { name: /去连接器配置并放行/ });
    expect(fixLink.getAttribute("href")).toContain("/w/ws-1/connectors?scope=shared&employeeId=emp-audit");

    cleanup();

    const saveEmpSpy = vi.spyOn(colleagueApi, "save").mockResolvedValue({
      id: "emp-kit-1",
      name: "应收晨报专员",
      kind: "specialist",
      responsibility: "每日定时核对重点客户新增逾期与待结清账单并生成晨报。",
      revision: 1,
      lifecycle: "active",
      status: "ready",
      reasons: [],
    } as never);
    const createdAgent = {
      id: "ma-kit-1",
      workspaceId: "ws-1",
      slug: "ma-kit-1",
      name: "每日应收晨报服务",
      sourceMode: "employee" as const,
      employeeRefId: "emp-kit-1",
      revision: 1,
      hasDraftChanges: false,
      triggers: [
        {
          id: "trg_daily_brief",
          name: "每日逾期对账晨报",
          kind: "schedule" as const,
          enabled: true,
          cronExpr: "0 9 * * *",
          timezone: "Asia/Shanghai",
          prompt: "核对重点客户昨日新增逾期与待结清账单，输出晨报汇总表。",
        },
      ],
      channels: { openApiEnabled: true, imEnabled: false, imBindings: [] },
      memory: {},
      createdAt: "2026-12-06T00:00:00Z",
      updatedAt: "2026-12-06T00:00:00Z",
    };
    vi.mocked(autopilotApi.autopilotAgentsSave).mockResolvedValue({ code: "ok", info: "", data: createdAgent });
    vi.mocked(autopilotApi.autopilotAgentsGet).mockResolvedValue({ code: "ok", info: "", data: createdAgent });

    const user = userEvent.setup();
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={["/w/ws-1/agents/managed"]}>
          <Routes>
            <Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    const kitBtn = await screen.findByRole("button", { name: /一键生成样板 每日定时业务晨报推送/ });
    await user.click(kitBtn);

    await waitFor(() => expect(saveEmpSpy).toHaveBeenCalled());
    await waitFor(() =>
      expect(autopilotApi.autopilotAgentsSave).toHaveBeenCalledWith(
        expect.objectContaining({
          agent: expect.objectContaining({
            sourceMode: "employee",
            employeeRefId: "emp-kit-1",
            name: "每日应收晨报服务",
          }),
        }),
      ),
    );
    expect(await screen.findByText("每日逾期对账晨报")).toBeTruthy();
    saveEmpSpy.mockRestore();
  });
});

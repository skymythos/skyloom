// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { formatConsoleError } from "./i18n-errors";
import { classifySessionError } from "./autopilot/session-error";
import { isEmployeeInternalSkill } from "./marketplace-catalog-helpers";
import { applyCapabilitiesToDraft } from "../components/fusion-agents/managed-agent-step-define";
import type { AutopilotManagedAgent } from "../api/generated/models";

describe("Feishu feedback round 2 helpers", () => {
  it("renders occupying Managed Agent name and platform connector for IM app conflicts", () => {
    const agentErr = Object.assign(new Error('already bound to Managed Agent "账单查询助手"'), {
      status: 409,
      code: "autopilot.im_app_already_bound",
      data: { holderKind: "managed_agent", holderName: "账单查询助手", holderId: "agent-1" },
    });
    expect(formatConsoleError("zh-CN", agentErr)).toContain("账单查询助手");

    const tracedAgentErr = Object.assign(new Error("conflict"), {
      status: 409,
      code: "enterprise_connector.im_app_already_bound",
      data: { traceId: "tr-1", details: { holderKind: "managed_agent", holderName: "财务助手", holderId: "agent-2" } },
    });
    expect(formatConsoleError("zh-CN", tracedAgentErr)).toContain("财务助手");

    const platformErr = Object.assign(new Error("already bound to platform shared IM connector"), {
      status: 409,
      code: "autopilot.im_app_already_bound",
      data: { holderKind: "platform_bot" },
    });
    expect(formatConsoleError("zh-CN", platformErr)).toContain("平台全局共享 IM 连接器");
  });

  it("maps corrupted SkyBot skill bundle error to actionable message", () => {
    const err = Object.assign(new Error("corrupted"), {
      status: 422,
      code: "skybot_capabilities.invalid_skill_bundle",
    });
    expect(formatConsoleError("zh-CN", err)).toContain("重新保存并发布");
  });

  it("classifies e2bclient errors as sandbox infra", () => {
    expect(classifySessionError("e2bclient List status=405")?.headlineKey).toBe("autopilot.sessionDetail.errorSandboxInfra");
  });

  it("filters hyphenated cultivation skill names and employee: owner prefix", () => {
    expect(
      isEmployeeInternalSkill({
        kind: "skill",
        name: "employee-1234abcd-cultivation-aa11-bb22-cc",
        owner: "user-1",
        tags: {},
        releases: [],
      }),
    ).toBe(true);
    expect(
      isEmployeeInternalSkill({
        kind: "skill",
        name: "custom-skill",
        owner: "employee:9999",
        tags: {},
        releases: [],
      }),
    ).toBe(true);
  });

  it("defaults oauth and enterprise_connector MCP bindings to obo when options are provided", () => {
    const draft: AutopilotManagedAgent = {
      id: "agent-1",
      workspaceId: "ws-1",
      slug: "bot",
      name: "Bot",
      sourceMode: "direct",
      revision: 1,
      hasDraftChanges: true,
      skills: [],
      mcpBindings: [],
      memory: { keepPerUserHistory: true, extractSharedInsights: false },
      channels: { openApiEnabled: true, imEnabled: false, imVersionMode: "follow_latest", imBindings: [] },
      createdAt: "2026-12-20T00:00:00Z",
      updatedAt: "2026-12-20T00:00:00Z",
    };
    const next = applyCapabilitiesToDraft(
      draft,
      [
        { kind: "mcp", name: "crm", version: "1.0.0", digest: "sha256:aaa", assetId: "crm-id" },
        { kind: "mcp", name: "corp-feishu", version: "1.0.0", digest: "sha256:bbb", assetId: "feishu-id" },
      ],
      [
        { key: "mcp:crm", kind: "mcp", name: "crm", displayName: "CRM", description: "", scope: "workspace", owner: "ws-1", authType: "oauth", reference: { kind: "mcp", name: "crm", version: "1.0.0", digest: "sha256:aaa", assetId: "crm-id" } },
        { key: "mcp:corp-feishu", kind: "mcp", name: "corp-feishu", displayName: "Feishu", description: "", scope: "workspace", owner: "ws-1", authType: "enterprise_connector", reference: { kind: "mcp", name: "corp-feishu", version: "1.0.0", digest: "sha256:bbb", assetId: "feishu-id" } },
      ],
    );
    expect(next.mcpBindings?.map((item) => item.credentialMode)).toEqual(["obo", "obo"]);
  });
});

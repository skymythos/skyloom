// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { McpToolPolicyEditor } from "../mcp-governance/mcp-tool-policy-editor";
import { translate, type Translator } from "../../lib/i18n";
import { mcpAssetErrorMessage } from "../../lib/mcp-assets-api";
import type { AgentCapabilityOption } from "../../pages/agent-capability-data";
import type { AutopilotManagedAgent } from "../../api/generated/models";
import { normalizeManagedAgentSkillRefs, toManagedAgentCapabilities } from "./managed-agent-step-define";
import { formatPublishBlocker } from "./publication/publish-blockers";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const tZh: Translator = (key, values) => translate("zh-CN", key, values);

it("normalizes legacy bare skill names to projected marketplace references and preserves readable display names", () => {
  const projectedId = "9a9b9c9d-1111-5222-8333-444455556666";
  const options: AgentCapabilityOption[] = [
    {
      key: "public::skill:feishu-bill-query",
      kind: "skill",
      scope: "public",
      name: "feishu-bill-query",
      displayName: "飞书应收账单查询",
      description: "查询飞书应收账单",
      owner: "Platform",
      projectedAssetId: projectedId,
      reference: {
        kind: "skill",
        name: "feishu-bill-query",
        version: "0.0.0-saved.a9daf718aec0",
        digest: `sha256:${"a".repeat(64)}`,
      },
    },
  ];

  expect(normalizeManagedAgentSkillRefs(["feishu-bill-query"], options)).toEqual([
    `skill/${projectedId}@0.0.0-saved.a9daf718aec0`,
  ]);

  const draft = {
    skills: ["feishu-bill-query", `skill/${projectedId}@0.0.0-saved.older123456`],
    mcpBindings: [],
  } as unknown as AutopilotManagedAgent;

  const resolved = toManagedAgentCapabilities(draft, options);
  expect(resolved[0]).toEqual(options[0]!.reference);
  expect(resolved[1]?.name).toBe("feishu-bill-query");
});

it("formats named workspace_skill_unavailable publish blockers and workspace MCP discovery errors", () => {
  expect(formatPublishBlocker(tZh, "workspace_skill_unavailable:feishu-bill-query")).toContain("feishu-bill-query");
  expect(mcpAssetErrorMessage(tZh, "marketplace.mcp.discovery_failed", undefined, { credentialMode: "workspace" })).toBe(
    "未探测到工具，请检查 MCP 地址与共享连接密钥。",
  );
  expect(
    mcpAssetErrorMessage(tZh, "marketplace.mcp.missing_parameters", { missingKeys: ["Authorization"] }, { credentialMode: "workspace" }),
  ).toContain("Authorization");
  expect(
    mcpAssetErrorMessage(tZh, "marketplace.mcp.missing_parameters", { unauthorizedKeys: ["ERP_API_KEY"] }, { credentialMode: "workspace" }),
  ).toContain("ERP_API_KEY");
});

it("skips personal-default MCP discovery when workspace credential mode has no selected environment", async () => {
  const fetchSpy = vi.fn(async (input: string) => {
    const path = new URL(input, "http://console.test").pathname;
    if (path === "/api/v1/marketplace/mcp-asset-policy-get") {
      return new Response(
        JSON.stringify({
          code: "ok",
          info: "",
          data: { assetId: "mcp-1", builtin: false, enabled: true, defaultPolicy: "allow", toolPolicies: {}, revision: 1 },
        }),
        { headers: { "Content-Type": "application/json" } },
      );
    }
    throw new Error(`unexpected fetch: ${path}`);
  });
  vi.stubGlobal("fetch", fetchSpy);

  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <McpToolPolicyEditor
        workspaceId="ws-1"
        environmentId="default"
        credentialMode="workspace"
        environmentMissing
        reference={{ assetId: "mcp-1", version: "0.0.0-save.2", toolPolicies: {} }}
        onChange={vi.fn()}
      />
    </QueryClientProvider>,
  );

  await userEvent.setup().click(screen.getByRole("button", { name: "配置工具" }));
  expect(await screen.findByText("请先选择工作区运行环境后再自动加载工具目录，或在下方手动添加工具名规则。")).toBeTruthy();
  expect(fetchSpy).toHaveBeenCalledTimes(1);
});

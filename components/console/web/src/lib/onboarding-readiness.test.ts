import { beforeEach, describe, expect, it, vi } from "vitest";
import { connectorEventsService } from "../api/generated/connector-events/connector-events";
import * as api from "./http-api";
import { getHiddenOnboardingConnectors, getOnboardingRequirements } from "./onboarding-api";
import { loadSetupReadiness, operatesPlatform, sandboxInitialized, setupSteps } from "./onboarding-readiness";
import type { AuthIdentity, DevelopmentEnvironment } from "./types";

vi.mock("./http-api", () => ({
  listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listAllAvailableModels: vi.fn(), getUserLLMCredentials: vi.fn(),
  listWorkspaceConnectorDefinitions: vi.fn(), getLLMGateways: vi.fn(), getPlatformLLMCredentials: vi.fn(),
  listPlatformKnowledgeModels: vi.fn(), getEmbeddingGatewayOptions: vi.fn(), getEmbeddingGateways: vi.fn(), getPlatformEmbeddingCredentials: vi.fn(), listAdminGitConnectors: vi.fn(), getPlatformAgentModel: vi.fn(), getDeveloperAgentCLIProfiles: vi.fn(),
}));

vi.mock("../api/generated/connector-events/connector-events", () => ({ connectorEventsService: vi.fn() }));
vi.mock("./onboarding-api", () => ({ getHiddenOnboardingConnectors: vi.fn(), getOnboardingRequirements: vi.fn() }));

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(connectorEventsService).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 1 } });
  vi.mocked(api.listGitConnectors).mockResolvedValue([{ id: "git", enabled: true } as never]);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "git", configured: true, revision: 1 }]);
  vi.mocked(api.listAllAvailableModels).mockResolvedValue([{ gatewayId: "llm" } as never]);
  vi.mocked(api.getUserLLMCredentials).mockResolvedValue([{ gatewayId: "llm", configured: true, revision: 1 }]);
  vi.mocked(getHiddenOnboardingConnectors).mockResolvedValue({ ids: [] });
  vi.mocked(getOnboardingRequirements).mockResolvedValue({ embeddingRequired: true });
  vi.mocked(api.getLLMGateways).mockResolvedValue([{ id: "llm", models: [{ logicalName: "chat", protocol: "openai-responses", supportedProtocols: ["openai-responses"] }] } as never]);
  vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "llm", configured: true, revision: 1 }]);
  vi.mocked(api.getEmbeddingGateways).mockResolvedValue([]);
  vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: false, models: [] }, custom: { gatewayId: "custom-embedding" } });
  vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([]);
  vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([]);
  vi.mocked(api.listAdminGitConnectors).mockResolvedValue([]);
  vi.mocked(api.getPlatformAgentModel).mockResolvedValue({ gatewayId: "llm", model: "chat", revision: 1, updatedBy: "admin", updatedAt: "2026-10-16T00:00:00Z" });
  vi.mocked(api.getDeveloperAgentCLIProfiles).mockResolvedValue([{ cliId: "codex", requiresTokenCapacities: false, displayName: "Codex", supportedProtocols: ["openai-responses"], enabled: false, revision: 0, status: "disabled" }]);
});

describe("首次配置就绪边界", () => {
  it("未部署 LightRAG 时移除 Embedding 步骤，不读取其模型和凭据", async () => {
    vi.mocked(getOnboardingRequirements).mockResolvedValue({ embeddingRequired: false });
    vi.mocked(api.getEmbeddingGateways).mockRejectedValue(new Error("embedding_not_deployed"));
    const readiness = await loadSetupReadiness(true, "w");
    expect(readiness).toMatchObject({ embeddingRequired: false, "platform-embedding": false, "platform-llm": true, "platform-webhook": true });
    expect(setupSteps(true, readiness.embeddingRequired)).toEqual(["platform-llm", "platform-chat-agent", "platform-git", "platform-webhook", "personal-git", "personal-llm", "sandbox"]);
    for (const query of [api.getEmbeddingGateways, api.getPlatformEmbeddingCredentials, api.listPlatformKnowledgeModels, api.getEmbeddingGatewayOptions]) expect(query).not.toHaveBeenCalled();
  });
  it("LightRAG 已启用时仍要求 Embedding，配置读取失败不能跳过", async () => {
    const readiness = await loadSetupReadiness(true, "w");
    expect(readiness).toMatchObject({ embeddingRequired: true, "platform-embedding": false });
    expect(setupSteps(true, readiness.embeddingRequired)).toContain("platform-embedding");
    vi.mocked(api.getEmbeddingGateways).mockRejectedValueOnce(new Error("embedding_unavailable"));
    await expect(loadSetupReadiness(true, "w")).rejects.toThrow("embedding_unavailable");
  });
  it("部署要求读取失败保持错误，不推断为未部署", async () => {
    vi.mocked(getOnboardingRequirements).mockRejectedValueOnce(new Error("requirements_unavailable"));
    await expect(loadSetupReadiness(true, "w")).rejects.toThrow("requirements_unavailable");
    expect(api.getEmbeddingGateways).not.toHaveBeenCalled();
    expect(setupSteps(true)).toContain("platform-embedding");
  });
  it("Embedding 必须保存有效默认引用，目录或凭据存在不能替代默认选择", async () => {
    vi.mocked(api.getEmbeddingGateways).mockResolvedValue([{ id: "embedding", models: [{ modelId: "BAAI/bge-m3", embeddingDimension: 1024 }] } as never]);
    vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([{ gatewayId: "embedding", configured: true, revision: 1 }]);
    expect((await loadSetupReadiness(true, "w"))["platform-embedding"]).toBe(false);
    const selection = { type: "embedding", default: true, gatewayId: "embedding", gatewayModel: "BAAI/bge-m3", parameters: { embeddingDimension: 1024 } };
    vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([selection as never]);
    expect((await loadSetupReadiness(true, "w"))["platform-embedding"]).toBe(true);
    vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([{ ...selection, parameters: { embeddingDimension: 768 } } as never]);
    expect((await loadSetupReadiness(true, "w"))["platform-embedding"]).toBe(false);
    vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([{ ...selection, gatewayId: "missing" } as never]);
    expect((await loadSetupReadiness(true, "w"))["platform-embedding"]).toBe(false);
    vi.mocked(api.listPlatformKnowledgeModels).mockResolvedValue([selection as never]);
    vi.mocked(api.getEmbeddingGateways).mockResolvedValue([{ id: "embedding", source: "builtin", models: [{ modelId: "BAAI/bge-m3", embeddingDimension: 1024 }] } as never]);
    expect((await loadSetupReadiness(true, "w"))["platform-embedding"]).toBe(false);
    vi.mocked(api.getEmbeddingGatewayOptions).mockResolvedValue({ builtin: { available: true, gatewayId: "embedding", models: [{ modelId: "BAAI/bge-m3", embeddingDimension: 1024 }] }, custom: { gatewayId: "custom-embedding" } });
    expect((await loadSetupReadiness(true, "w"))["platform-embedding"]).toBe(true);
  });
  it("普通账号仅查询个人凭据，不读取平台密钥状态", async () => {
    expect(await loadSetupReadiness(false, "w")).toEqual({ embeddingRequired: false, "personal-git": true, "personal-llm": true, "platform-llm": false, "platform-chat-agent": false, "platform-embedding": false, "platform-git": false, "platform-webhook": false });
    expect(api.getPlatformLLMCredentials).not.toHaveBeenCalled();
    expect(api.getLLMGateways).not.toHaveBeenCalled();
    expect(getOnboardingRequirements).not.toHaveBeenCalled();
    expect(api.getPlatformAgentModel).not.toHaveBeenCalled();
    expect(setupSteps(false)).toEqual(["personal-git", "personal-llm", "sandbox"]);
  });
  it("Webhook 空地址按版本判断是否已处理", async () => {
    vi.mocked(connectorEventsService).mockResolvedValueOnce({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 0 } });
    expect((await loadSetupReadiness(true, "w"))["platform-webhook"]).toBe(false);
    expect((await loadSetupReadiness(true, "w"))["platform-webhook"]).toBe(true);
  });
  it("不部署 LightRAG 时仍检查 Webhook 配置和读取失败", async () => {
    vi.mocked(getOnboardingRequirements).mockResolvedValue({ embeddingRequired: false });
    vi.mocked(connectorEventsService).mockResolvedValueOnce({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 0 } });
    expect((await loadSetupReadiness(true, "w"))["platform-webhook"]).toBe(false);
    vi.mocked(connectorEventsService).mockRejectedValueOnce(new Error("webhook_unavailable"));
    await expect(loadSetupReadiness(true, "w")).rejects.toThrow("webhook_unavailable");
  });
  it("可选Connector允许全部关闭或空目录，读取失败仍阻断", async () => {
    for (const rows of [[], [{ enabled: false }]]) {
      vi.mocked(api.listAdminGitConnectors).mockResolvedValue(rows as never);
      expect((await loadSetupReadiness(true, "w"))["platform-git"]).toBe(true);
    }
    vi.mocked(api.listAdminGitConnectors).mockRejectedValueOnce(new Error("catalog_unavailable"));
    await expect(loadSetupReadiness(true, "w")).rejects.toThrow("catalog_unavailable");
  });
  it("平台管理员按七步顺序配置", () => {
    expect(setupSteps(true)).toEqual(["platform-llm", "platform-chat-agent", "platform-embedding", "platform-git", "platform-webhook", "personal-git", "personal-llm", "sandbox"]);
  });
  it("已撤销、需重新授权或未开放的 Connector 不算完成", async () => {
    vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "git", configured: true, needsReauthorization: true, revision: 2 }]);
    vi.mocked(getHiddenOnboardingConnectors).mockResolvedValue({ ids: ["llm-llm"] });
    expect(await loadSetupReadiness(false, "w")).toMatchObject({ "personal-git": false, "personal-llm": false });
  });
  it("平台配置不能替代个人凭据，Embedding 必须有维度", async () => {
    vi.mocked(api.getLLMGateways).mockResolvedValue([{ id: "llm", models: [{ logicalName: "chat", protocol: "openai-responses", supportedProtocols: ["openai-responses"] }] } as never]);
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "llm", configured: true, revision: 1 }]);
    vi.mocked(api.getEmbeddingGateways).mockResolvedValue([{ id: "embedding", models: [{ embeddingDimension: 0 }] } as never]);
    vi.mocked(api.getPlatformEmbeddingCredentials).mockResolvedValue([{ gatewayId: "embedding", configured: true, revision: 1 }]);
    vi.mocked(api.listAdminGitConnectors).mockResolvedValue([{ enabled: true } as never]);
    vi.mocked(api.getUserLLMCredentials).mockResolvedValue([]);
    expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": true, "platform-chat-agent": true, "platform-embedding": false, "platform-git": true, "personal-llm": false });
  });
  it("读取失败保留为错误，不能推断为空配置", async () => {
    vi.mocked(api.getUserGitCredentials).mockRejectedValue(new Error("offline"));
    await expect(loadSetupReadiness(false, "w")).rejects.toThrow("offline");
  });
  it("平台网关已就绪但默认助手模型尚未选择时，只完成网关步骤", async () => {
    vi.mocked(api.getPlatformAgentModel).mockResolvedValue(null);
    expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": true, "platform-chat-agent": false });
  });
  it("已删除的默认模型引用必须重新选择，读取失败不能当成可继续", async () => {
    vi.mocked(api.getPlatformAgentModel).mockResolvedValue({ gatewayId: "llm", model: "removed", revision: 1, updatedBy: "admin", updatedAt: "2026-10-16T00:00:00Z" });
    expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": true, "platform-chat-agent": false });
    vi.mocked(api.getPlatformAgentModel).mockRejectedValue(new Error("model_status_failed"));
    await expect(loadSetupReadiness(true, "w")).rejects.toThrow("model_status_failed");
  });
  it("平台服务按支持协议就绪，无需模型默认 CLI 或开发机 profile", async () => {
    vi.mocked(api.getDeveloperAgentCLIProfiles).mockResolvedValue([]);
    for (const protocol of ["openai-responses", "anthropic-messages", "openai-chat-completions"]) {
      vi.mocked(api.getLLMGateways).mockResolvedValue([{ id: "llm", models: [{ logicalName: "chat", supportedProtocols: [protocol] }] } as never]);
      expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": true, "platform-chat-agent": true });
    }
    expect(api.getDeveloperAgentCLIProfiles).not.toHaveBeenCalled();
  });
  it("容量未知不阻断平台服务，显式空支持集合不能回退旧协议", async () => {
    vi.mocked(api.getLLMGateways).mockResolvedValue([{ id: "llm", models: [{ logicalName: "chat", protocol: "openai-chat-completions", supportedProtocols: ["openai-chat-completions"], contextWindowTokens: 128_000 }] } as never]);
    expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": true, "platform-chat-agent": true });
    vi.mocked(api.getLLMGateways).mockResolvedValue([{ id: "llm", models: [{ logicalName: "chat", protocol: "openai-chat-completions", supportedProtocols: [] }] } as never]);
    expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": false, "platform-chat-agent": false });
  });
  it("平台凭据失效或网关没有模型时两个步骤都不就绪", async () => {
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "llm", configured: true, needsReauthorization: true, revision: 2 }]);
    expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": false, "platform-chat-agent": false });
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "llm", configured: false, revision: 3 }]);
    expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": false, "platform-chat-agent": false });
    vi.mocked(api.getPlatformLLMCredentials).mockResolvedValue([{ gatewayId: "llm", configured: true, revision: 4 }]);
    vi.mocked(api.getLLMGateways).mockResolvedValue([{ id: "llm", models: [] } as never]);
    expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": false, "platform-chat-agent": false });
  });
  it("其他模型可使网关就绪，但不能替代未知支持能力的助手模型", async () => {
    vi.mocked(api.getLLMGateways).mockResolvedValue([{ id: "llm", models: [
      { logicalName: "chat", supportedProtocols: [] },
      { logicalName: "other", protocol: "openai-responses", supportedProtocols: ["openai-responses"] },
    ] } as never]);
    expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": true, "platform-chat-agent": false });
  });
  it("开发机 CLI 目录失败不影响 direct 平台服务", async () => {
    vi.mocked(api.getDeveloperAgentCLIProfiles).mockRejectedValue(new Error("cli_catalog_failed"));
    expect(await loadSetupReadiness(true, "w")).toMatchObject({ "platform-llm": true, "platform-chat-agent": true });
    expect(api.getDeveloperAgentCLIProfiles).not.toHaveBeenCalled();
  });
  it("以精确平台角色区分权限，不将 workspace 管理员当平台管理员", () => {
    expect(operatesPlatform({ platformRole: "member", isAdmin: true } as AuthIdentity)).toBe(false);
    expect(operatesPlatform({ platformRole: "operations" } as AuthIdentity)).toBe(true);
    expect(operatesPlatform({ platformRole: "admin" } as AuthIdentity)).toBe(true);
  });
  it("创建受理、休眠和运行服务未健康均不算首次初始化完成", () => {
    const environment = { status: "running", desiredState: "running", ready: true, generation: 1, managedServices: [{ id: "workspace-api", health: { state: "healthy", checkedAt: new Date().toISOString() } }] } as DevelopmentEnvironment;
    expect(sandboxInitialized(environment)).toBe(true);
    expect(sandboxInitialized({ ...environment, status: "stopped", desiredState: "stopped" })).toBe(false);
    expect(sandboxInitialized({ ...environment, status: "pending" })).toBe(false);
    expect(sandboxInitialized({ ...environment, managedServices: [] })).toBe(false);
    expect(sandboxInitialized({ ...environment, deletedAt: "now" })).toBe(false);
  });
});

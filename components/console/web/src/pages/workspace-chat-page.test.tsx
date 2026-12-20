// @vitest-environment jsdom

import { useState } from "react";
import { webcrypto } from "node:crypto";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearSessionEditorState, encodeText, promptWithReferences } from "../components/session-editor-state";
import { promptWithWorkspaceFiles } from "../components/composer-files";
import { sameRoleAgentArtifactConfiguration, WorkspaceChatPage } from "./workspace-chat-page";
import { WorkspaceChatDraftProvider } from "../components/workspace-chat-draft-provider";
import { useEnvironmentRechecking } from "../components/use-environment-rechecking";
import { agentEnvironmentState } from "../lib/agent-environment-readiness";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { translate, type Translator } from "../lib/i18n";
import { GlobalAssistant } from "../components/global-assistant";
import { KnowledgeBasePage } from "./knowledge-base-page";
import { KnowledgeRetrievalPage } from "./knowledge-retrieval-page";
import { AssistantAuthoringProvider } from "../components/assistant-authoring-context";
import { AssistantTextarea } from "../components/assistant-textarea";
import { Drawer, DrawerContent, DrawerTitle } from "../components/ui/drawer";
import { ChatProjectNavigation } from "../components/chat-project-navigation";
import { SkybotConversationActions } from "../components/skybot-conversation-actions";
import type { ChatConversationDetail, ChatConversationEvent, ChatConversationTurn, DevelopmentEnvironment, RoleAgentConversationState } from "../lib/types";
import type { ChatProjectThread } from "../api/chat-projects";
import * as workbenchAPI from "../api/project-workbench";
import type { WorkbenchSnapshot } from "../api/project-workbench";
import { resolveAssistantPageContext } from "../lib/assistant-page-context";
import { readAssistantMessageContext, withAssistantMessageContext } from "../lib/assistant-message-context";
import * as preparationApi from "../api/chat-conversation-preparation";
import { ApiClientError } from "../api/errors";
import { skybotPersonalRunnerStatus } from "../api/generated/skybot-personal-runner/skybot-personal-runner";
import { HTTPClientError } from "../lib/http-error";
import { platformAssistantEmployeeId } from "../lib/platform-assistant-employee";
import { chatQueryKey } from "../lib/execution-environment";
import { LocalChatStoreClient, purgeLocalChatStore } from "../lib/local-chat-store/client";
import * as localConnectorApi from "../lib/local-connector-api";

vi.mock("../components/sandbox-terminal", () => ({ SandboxTerminal: ({ directWebSocketURL }: { directWebSocketURL: string }) => <div data-testid="claude-terminal" data-url={directWebSocketURL} /> }));
vi.mock("../components/session-code-editor", () => ({ SessionCodeEditor: ({ value, onChange, onAsk }: { value: string; onChange?: (value: string) => void; onAsk?: () => void }) => <div><textarea aria-label="文件编辑草稿" value={value} onChange={(event) => onChange?.(event.target.value)} /><button onClick={() => onAsk?.()}>菜单引用文件</button></div> }));


vi.mock("../api/generated/skybot-personal-runner/skybot-personal-runner", async original => ({
  ...await original<typeof import("../api/generated/skybot-personal-runner/skybot-personal-runner")>(),
  skybotPersonalRunnerStatus: vi.fn().mockResolvedValue({
    code: "ok", info: "", data: { enabled: false, paired: false, online: false, connected: false, pending: false, models: [] },
  }),
}));
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", () => ({
  getCurrentIdentity: vi.fn(),
  createPlatformSkillDraft: vi.fn(),
  getSkillDraft: vi.fn(),
  saveSkillDraft: vi.fn(),
  saveSkillDraftFile: vi.fn(),
  getKnowledgeBaseMetadata: vi.fn(),
  getManagedKnowledgeBase: vi.fn(),
  listWorkspaceKnowledgeBases: vi.fn(),
  listAccessibleKnowledgeBases: vi.fn(),
  listKnowledgeDocuments: vi.fn(),
  listKnowledgeFolders: vi.fn(),
  getKnowledgeDocument: vi.fn(),
  getKnowledgeDocumentRevision: vi.fn(),
  searchKnowledgeBase: vi.fn(),
  searchKnowledgeBases: vi.fn(),
  requestHTTPEnvelope: vi.fn(),
  getRoleIMIdentityStatus: vi.fn(),
  controlChatQueue: vi.fn(),
  readNativeConfiguration: vi.fn(),
  getMarketplaceAsset: vi.fn(),
  listChatModels: vi.fn(),
  listAgentRuntimeCatalog: vi.fn(),
  getUserGitCredentials: vi.fn(),
  listGitConnectors: vi.fn(),
  listWorkspaceConnectorDefinitions: vi.fn(),
  listGitRepositories: vi.fn(),
  startChatSessionRepositoryClone: vi.fn(),
  listDevelopmentEnvironments: vi.fn(),
  developmentEnvironmentTerminalURL: (workspaceId: string, id: string) => `/api/v1/workspaces/${workspaceId}/development-environments/${id}/terminal/`,
  listWorkspaceResourceStates: vi.fn(),
  listTasks: vi.fn(),
  listTaskQuestions: vi.fn(),
  respondTaskQuestion: vi.fn(),
  listServerlessFunctions: vi.fn(),
  listCapabilities: vi.fn(),
  listMarketplaceAssets: vi.fn(),
  prepareChatConversation: vi.fn(),
  listChatConversations: vi.fn(),
  getChatConversation: vi.fn(),
  getChatEventHistory: vi.fn(),
	getChatActionModeSettings: vi.fn(),
	updateChatActionMode: vi.fn(),
  getSessionFileEditControl: vi.fn(),
  editChatSessionFile: vi.fn(),
  getSessionFileEditStatus: vi.fn(),
  reconcileSessionFileEdit: vi.fn(),
  listChatSessionFiles: vi.fn(),
  listSessionRepositories: vi.fn(),
  getSessionRepositoryChanges: vi.fn(),
  getSessionRepositoryDiff: vi.fn(),
  listChatSessionRepositoryClones: vi.fn(),
  readChatSessionFile: vi.fn(),
	sendChatMessage: vi.fn(),
  dispatchRoleAgent: vi.fn(),
	resolveChatSessionPermission: vi.fn(),
	decideChatProposal: vi.fn(),
  completeChatActionForm: vi.fn(),
  createDevelopmentEnvironment: vi.fn(),
  startDevelopmentEnvironment: vi.fn(),
  recheckDevelopmentEnvironmentServices: vi.fn(),
  getSandboxRuntimeOptions: vi.fn(),
  cancelChatTurn: vi.fn(),
  stopProjectMainInput: vi.fn(),
  cleanChatContext: vi.fn(),
  forkChatConversation: vi.fn(),
  sendSidecarChat: vi.fn(),
  updateQueuedChatMessage: vi.fn(),
  getRoleAgentState: vi.fn(),
  recommendRoleAgent: vi.fn(),
  decideRoleAgent: vi.fn(),
  leaveRoleAgent: vi.fn(),
  listChatQuestions: vi.fn(),
  respondChatQuestion: vi.fn(),
  deliverChatQuestion: vi.fn(),
  subscribeToChat: vi.fn(() => () => {}),
}));
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { get: vi.fn() }, listEmployeeCandidates: vi.fn() }));
vi.mock("../api/chat-project-repositories", () => ({ listProjectRepositories: vi.fn(), listProjectRepositoryClones: vi.fn(), startProjectRepositoryClone: vi.fn() }));
vi.mock("../api/chat-conversation-preparation", () => ({ getChatConversationPreparation: vi.fn() }));
vi.mock("../api/chat-execution-preferences", async (original) => {
  const actual = await original<typeof import("../api/chat-execution-preferences")>();
  return {
    ...actual,
    updateChatExecutionPreferences: vi.fn(),
  };
});
vi.mock("../api/composer-prediction", () => ({ predictComposer: vi.fn() }));
vi.mock("../api/chat-projects", () => ({ listChatProjects: vi.fn(), bindChatProjectMain: vi.fn(), updateChatProject: vi.fn(), setProjectRepositoryAssociation: vi.fn(), getChatProjectThread: vi.fn(), listChatProjectDispatches: vi.fn(), decideChatProjectDispatch: vi.fn(), cancelChatProjectDispatch: vi.fn(), listChatProjectThreads: vi.fn(), createChatProjectThread: vi.fn(), createChatProject: vi.fn(), cleanupChatProjectThread: vi.fn(), reviewChatProjectThread: vi.fn(), captureChatProjectDelivery: vi.fn() }));
vi.mock("../api/project-workbench", async importOriginal => ({ ...(await importOriginal<typeof import("../api/project-workbench")>()), getProjectWorkbenchSnapshot: vi.fn(), getProjectWorkbenchEvents: vi.fn(), getProjectWorkbenchAnalytics: vi.fn() }));
vi.mock("../api/role-runs", () => ({ getRoleRuns: vi.fn(), controlRoleRun: vi.fn() }));
const roleRunsAPI = await import("../api/role-runs");
const { colleagueApi, listEmployeeCandidates } = await import("../lib/colleague-api");
const employeeFixture = { id: "employee-security-2", name: "员工", kind: "specialist" as const, responsibility: "检查", revision: 1, lifecycle: "active" as const, status: "ready" as const, reasons: [] };
const rpc = await import("../lib/http-api");
const projectAPI = await import("../api/chat-projects");
const executionPreferenceAPI = await import("../api/chat-execution-preferences");
const predictionAPI = await import("../api/composer-prediction");
function workbenchSnapshot(input: workbenchAPI.WorkbenchScopeInput, threads: ChatProjectThread[]): WorkbenchSnapshot {
  const zero = { milliseconds: 0, openSince: [], unknownIntervals: 0, status: "known" };
  const cost = { currency: "USD", status: "unknown" as const, knownAmountUsd: null, knownSamples: 0, unknownSamples: 0, source: "runtime_reported" };
  return { schemaVersion: 1, scope: { key: `${input.workspaceId}:${input.projectId}:${input.parentConversationId}`, workspaceId: input.workspaceId, projectId: input.projectId, parentConversationId: input.parentConversationId, runtimeGeneration: 1 }, watermark: 0, sourceCursor: 0, observedAt: "2026-10-20T00:00:00Z", stale: false, threads, workItems: [], capacity: { known: false, limit: 0, live: 0, busy: 0, starting: 0, waiting: 0, available: 0, projectBusy: 0, projectQueued: 0, source: "unknown", observedAt: "2026-10-20T00:00:00Z" }, analytics: { from: null, to: null, observedAt: "2026-10-20T00:00:00Z", cost, acceptedCost: cost, tokens: { inputTokens: 0, outputTokens: 0, reasoningTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, status: "unknown" }, cycle: { queued: zero, executing: zero, blocked: zero, awaitingReview: zero }, threads: [] } };
}
const repositoryAPI = await import("../api/chat-project-repositories");
const roleAgentLock = { workspaceId: "platform-engineering", assetId: "agent-asset-1", assetName: "security-reviewer", displayName: "Security Reviewer", releaseId: "release-1", releaseVersion: "1.4.0", releaseDigest: `sha256:${"f".repeat(64)}`, interfaceUrl: "https://agents.example.com/a2a", protocolBinding: "JSONRPC", protocolVersion: "1.0", streaming: true, securitySchemes: ["oauth2"] };

beforeEach(async () => {
  await purgeLocalChatStore("member");
  let preferenceState: {
    defaultRuntimeId?: string;
    defaultModelRef?: { gatewayId: string; model: string };
    runtimeModels?: Record<string, { gatewayId: string; model: string }>;
    revision: number;
  } = { revision: 0 };
  vi.mocked(executionPreferenceAPI.updateChatExecutionPreferences).mockImplementation(async (input) => {
    const runtimeModels = { ...(preferenceState.runtimeModels ?? {}) };
    let defaultModelRef = preferenceState.defaultModelRef;
    if (input.modelRef && input.runtimeId) {
      const nextModel = { gatewayId: input.modelRef.gatewayId, model: input.modelRef.model };
      runtimeModels[input.runtimeId] = nextModel;
      if (input.runtimeId !== "project_main" || !defaultModelRef) {
        defaultModelRef = nextModel;
      }
    }
    preferenceState = {
      revision: preferenceState.revision + 1,
      ...(input.defaultRuntimeId ? { defaultRuntimeId: input.defaultRuntimeId } : preferenceState.defaultRuntimeId ? { defaultRuntimeId: preferenceState.defaultRuntimeId } : {}),
      ...(defaultModelRef ? { defaultModelRef } : {}),
      ...(Object.keys(runtimeModels).length ? { runtimeModels } : {}),
    };
    return preferenceState;
  });
  vi.mocked(predictionAPI.predictComposer).mockResolvedValue({ turnId: "", revision: 0, text: "" });
  vi.mocked(rpc.getRoleIMIdentityStatus).mockResolvedValue({ bound: false });
  vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] });
  vi.mocked(colleagueApi.get).mockResolvedValue(employeeFixture);
  vi.mocked(listEmployeeCandidates).mockResolvedValue([]);
 vi.mocked(rpc.readNativeConfiguration).mockImplementation(async input => {
   const runtimes = await rpc.listAgentRuntimeCatalog(input.workspaceId);
   const runtimeConfigurations = await Promise.all(runtimes.map(async runtime => {
     const availableModels = await rpc.listChatModels(input.workspaceId, "agent_session", runtime.runtimeId);
     return { runtimeId: runtime.runtimeId, availableModels, configurations: availableModels.models.map(item => ({ modelRef: item.modelRef, configuration: { workModes: runtime.workModes ?? [], currentWorkMode: "default" } })) };
   }));
   return { runtimes, availableModels: runtimeConfigurations[0]?.availableModels ?? { models: [] }, runtimeConfigurations };
 });
 vi.mocked(rpc.controlChatQueue).mockImplementation(async input=>{const detail=await vi.mocked(rpc.getChatConversation).mock.results.at(-1)?.value;const state={...detail,queue:{revision:input.expectedQueueRevision+1,paused:input.action==="pause",editingTurnId:input.action==="begin_edit"?input.turnId:undefined}};vi.mocked(rpc.getChatConversation).mockResolvedValue(state);return state;});

  vi.mocked(roleRunsAPI.getRoleRuns).mockResolvedValue([]);
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input);
    if (url.includes("/api/v1/role-im/runs")) {
      return new Response(JSON.stringify({ code: "ok", info: "", data: [] }), { status: 200, headers: { "Content-Type": "application/json" } });
    }
    if (url.includes("/api/v1/skybot/capabilities/list")) {
      return new Response(JSON.stringify({
        code: "ok",
        info: "",
        data: {
          revision: 1,
          syncStatus: "synced",
          items: [
            { kind: "skill", id: "skill-review", sourceType: "capability", name: "deploy-review", displayName: "部署审查", description: "", scope: "workspace", enabled: true, status: "ready", installedAt: "2026-10-01T00:00:00Z", updatedAt: "2026-10-01T00:00:00Z" },
            { kind: "skill", id: "skill-1", sourceType: "capability", name: "release-review", displayName: "Release review", description: "", scope: "workspace", enabled: true, status: "ready", installedAt: "2026-10-01T00:00:00Z", updatedAt: "2026-10-01T00:00:00Z" },
            { kind: "skill", id: "public-skill", sourceType: "asset", name: "public-skill", displayName: "Public Skill", description: "", scope: "public", enabled: true, status: "ready", installedAt: "2026-10-01T00:00:00Z", updatedAt: "2026-10-01T00:00:00Z" },
            { kind: "skill", id: "imported-skill", sourceType: "asset", name: "imported-skill", displayName: "Imported Skill", description: "", scope: "workspace", enabled: true, status: "ready", installedAt: "2026-10-01T00:00:00Z", updatedAt: "2026-10-01T00:00:00Z" },
          ],
        },
      }), { status: 200, headers: { "Content-Type": "application/json" } });
    }
    throw new Error(`unexpected fetch ${url}`);
  }));
  vi.mocked(rpc.sendSidecarChat).mockResolvedValue({ text: "侧聊回答" });
  vi.mocked(repositoryAPI.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(repositoryAPI.listProjectRepositoryClones).mockResolvedValue({ jobs: [] });
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ id: "project-a", userId: "member", workspaceId: "platform-engineering", name: "Project A", rootPath: "/workspace/projects/a", instructions: "", revision: 1, archived: false, createdAt: "", updatedAt: "" }], total: 1 });
  vi.mocked(rpc.listChatConversations).mockResolvedValue([]);
  vi.mocked(rpc.prepareChatConversation).mockImplementation(async (workspaceId, _key, runtimeId, projectId) => ({ conversation: { id: "project-main", userId: "member", workspaceId, projectId, runtimeId, type: "agent_session", title: "新会话", createdAt: "", updatedAt: "" }, messages: [] }));
  vi.mocked(projectAPI.bindChatProjectMain).mockImplementation(async input => ({ id: input.projectId, workspaceId: input.workspaceId, userId: "member", name: "Project A", rootPath: "/workspace/projects/a", revision: 2, archived: false, createdAt: "", updatedAt: "", mainConversationId: input.conversationId }));
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [], total: 0 });
  vi.mocked(workbenchAPI.getProjectWorkbenchSnapshot).mockImplementation(async input => workbenchSnapshot(input, (await projectAPI.listChatProjectThreads(input.workspaceId, input.projectId, input.environment)).items));
  vi.mocked(workbenchAPI.getProjectWorkbenchEvents).mockImplementation(async input => ({ schemaVersion: 1, scope: workbenchSnapshot(input, []).scope, events: [], nextCursor: 0, watermark: 0, resetRequired: false }));
  vi.mocked(projectAPI.listChatProjectDispatches).mockResolvedValue([]);
  clearSessionEditorState();
  sessionStorage.clear();
  localStorage.clear();
  vi.mocked(rpc.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(rpc.getSessionRepositoryChanges).mockResolvedValue({ repository: { path: "app", name: "app", branch: "main", head: "abc" }, files: [], truncated: false });
  vi.mocked(rpc.getSessionRepositoryDiff).mockResolvedValue({ path: "README.md", status: "modified", binary: false, original: "", modified: "", truncated: false });
  vi.mocked(rpc.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [] });
  vi.mocked(rpc.listChatModels).mockResolvedValue({ models: [{ modelRef: { gatewayId: "gateway", model: "model-a" }, displayName: "模型 A" }, { modelRef: { gatewayId: "gateway", model: "model-b" }, displayName: "模型 B" }], defaultModelRef: { gatewayId: "gateway", model: "model-a" } });
  vi.mocked(rpc.listAgentRuntimeCatalog).mockResolvedValue([{ runtimeId: "codex", requiresTokenCapacities: false, displayName: "Codex", adapterPackage: "@agentclientprotocol/codex-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Codex", agentVersion: "1", modelProtocols: ["openai-responses"], workModes: [{ id: "default", name: "默认" }, { id: "plan", name: "规划" }] }, { runtimeId: "claude", requiresTokenCapacities: false, displayName: "Claude", adapterPackage: "@agentclientprotocol/claude-agent-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Claude", agentVersion: "1", modelProtocols: ["anthropic-messages"], workModes: [{ id: "default", name: "默认" }] }, { runtimeId: "pi", requiresTokenCapacities: true, displayName: "Pi + SoL-Pi", adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "0.84.2", modelProtocols: ["openai-responses", "anthropic-messages", "openai-chat-completions"], workModes: [{ id: "default", name: "执行" }, { id: "plan", name: "规划" }] }]);
  vi.mocked(rpc.resolveChatSessionPermission).mockResolvedValue(undefined);
  vi.mocked(rpc.listChatQuestions).mockResolvedValue([]);
  vi.mocked(rpc.listTaskQuestions).mockResolvedValue([]);
  vi.mocked(rpc.respondChatQuestion).mockResolvedValue(undefined);
  vi.mocked(rpc.deliverChatQuestion).mockResolvedValue(undefined);
  vi.spyOn(window, "matchMedia").mockImplementation((query) => ({ matches: query.includes("min-width: 1024px"), media: query, onchange: null, addListener: vi.fn(), removeListener: vi.fn(), addEventListener: vi.fn(), removeEventListener: vi.fn(), dispatchEvent: vi.fn() }));
  vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({ userId: "member", displayName: "Alex Chen", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] });
  vi.mocked(rpc.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(rpc.listGitConnectors).mockResolvedValue([]);
  vi.mocked(rpc.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
  vi.mocked(rpc.listGitRepositories).mockResolvedValue([]);
  vi.mocked(rpc.listWorkspaceResourceStates).mockResolvedValue([]);
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ id: "dev-1", ownerId: "member", name: "frontend-lab", size: "standard", imageTemplateId: "ubuntu-24.04", operatingSystem: "linux", cpuMillis: 1000, memoryMiB: 2048, storageGiB: 50, pvcName: "pvc-member", storageClassName: "local-path", status: "running", desiredState: "running", ready: true, generation: 2, managedServices: [{ id: "workspace-api", displayName: "会话服务", port: 8080, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }], createdAt: "2026-08-22T00:00:00Z", updatedAt: "2026-08-22T00:00:00Z", idleTimeoutMinutes: 60, lastActivityAt: "2026-08-22T00:00:00Z", backupStatus: "ready", legacyMigrationStatus: "not_applicable" }]);
  vi.mocked(rpc.listTasks).mockResolvedValue([{ taskId: "task-live", workspaceId: "platform-engineering", title: "修复登录回归", flowId: "backend-tdd", flowVersion: "2.0.0", repository: "fusion", baseBranch: "main", status: "running", context: { objective: "", flowInputs: {}, revision: 1, frozenAt: "2026-08-22T00:00:00Z", documents: [], workItems: [] }, model: { gatewayId: "gateway-1", gatewayRevision: 1, profile: "coding", providerId: "openai", modelId: "gpt-5" }, worknodes: [] }]);
  vi.mocked(rpc.listServerlessFunctions).mockResolvedValue([]);
  vi.mocked(rpc.listCapabilities).mockResolvedValue([]);
  vi.mocked(rpc.listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(rpc.getSandboxRuntimeOptions).mockResolvedValue({ revision: 1, development: { images: [{ id: "ubuntu-24.04", name: "Ubuntu", operatingSystem: "linux", image: "registry.example/dev@sha256:test" }], sizes: [{ id: "standard", name: "Standard", cpuRequestMillis: 1000, memoryRequestMiB: 2048, cpuLimitMillis: 2000, memoryLimitMiB: 4096 }], defaultImageId: "ubuntu-24.04", defaultSizeId: "standard" }, workflow: { image: "registry.example/workflow@sha256:test", resources: { id: "workflow", name: "Workflow", cpuRequestMillis: 500, memoryRequestMiB: 512, cpuLimitMillis: 1000, memoryLimitMiB: 1024 }, maxRetentionSeconds: 3600 }, serverless: { image: "registry.example/serverless@sha256:test", sizes: [], defaultSizeId: "", maxRetentionSeconds: 3600 }, updatedAt: "2026-08-23T00:00:00Z" });
  vi.mocked(rpc.createDevelopmentEnvironment).mockResolvedValue({ id: "dev-created-1", ownerId: "member", name: "frontend-lab", size: "standard", imageTemplateId: "ubuntu-24.04", operatingSystem: "linux", cpuMillis: 1000, memoryMiB: 2048, storageGiB: 50, pvcName: "pvc-member", storageClassName: "local-path", status: "pending", desiredState: "running", ready: false, generation: 1, managedServices: [], createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:00Z", idleTimeoutMinutes: 60, lastActivityAt: "2026-08-23T00:00:00Z", backupStatus: "pending", legacyMigrationStatus: "not_applicable" });
  vi.mocked(rpc.completeChatActionForm).mockResolvedValue({ id: "proposal-1", conversationId: "chat-1", turnId: "turn-1", workspaceId: "platform-engineering", userId: "member", kind: "development_environment.create", summary: "创建开发机", payload: {}, status: "applied", revision: 3, result: { resourceKind: "development_environment", resourceId: "dev-created-1", link: "/w/platform-engineering/development-environments" }, createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:01Z" });
  vi.mocked(rpc.decideChatProposal).mockResolvedValue({ id: "proposal-1", conversationId: "chat-1", turnId: "turn-1", workspaceId: "platform-engineering", userId: "member", kind: "task.create", summary: "创建修复 Task", payload: {}, status: "applied", revision: 3, result: { resourceKind: "task", resourceId: "task-1", link: "/w/platform-engineering/tasks/task-1" }, createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:01Z" });
  vi.mocked(rpc.cancelChatTurn).mockResolvedValue({ turn: {} as never, event: {} as never });
  vi.mocked(rpc.cleanChatContext).mockResolvedValue({ conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", title: "已清理", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" }, messages: [] });
  vi.mocked(rpc.forkChatConversation).mockResolvedValue({ conversation: { id: "chat-sidecar", userId: "member", workspaceId: "platform-engineering", title: "侧聊", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" }, messages: [] });
  vi.mocked(rpc.updateQueuedChatMessage).mockResolvedValue({} as never);
  vi.mocked(rpc.getRoleAgentState).mockResolvedValue({ recommendations: [], sessions: [], events: [] });
  vi.mocked(rpc.recommendRoleAgent).mockResolvedValue({ id: "recommendation-1", conversationId: "chat-1", workspaceId: "platform-engineering", userId: "member", source: "user", reason: "适合当前任务", agent: roleAgentLock, status: "pending", revision: 1, createdAt: "2026-09-04T00:00:00Z", updatedAt: "2026-09-04T00:00:00Z" });
  vi.mocked(rpc.decideRoleAgent).mockResolvedValue({ recommendation: { id: "recommendation-1", conversationId: "chat-1", workspaceId: "platform-engineering", userId: "member", source: "user", reason: "适合当前任务", agent: roleAgentLock, status: "confirmed", revision: 2, createdAt: "2026-09-04T00:00:00Z", updatedAt: "2026-09-04T00:00:01Z" }, session: { id: "session-1", recommendationId: "recommendation-1", conversationId: "chat-1", workspaceId: "platform-engineering", userId: "member", agent: roleAgentLock, status: "ready", revision: 1, createdAt: "2026-09-04T00:00:01Z", updatedAt: "2026-09-04T00:00:01Z" } });
  vi.mocked(rpc.leaveRoleAgent).mockResolvedValue({ id: "session-1", recommendationId: "recommendation-1", conversationId: "chat-1", workspaceId: "platform-engineering", userId: "member", agent: roleAgentLock, status: "left", revision: 2, createdAt: "2026-09-04T00:00:01Z", updatedAt: "2026-09-04T00:00:02Z", leftAt: "2026-09-04T00:00:02Z" });
  vi.mocked(rpc.getChatConversation).mockRejectedValue(new Error("cache is authoritative in this test"));
  vi.mocked(rpc.getChatActionModeSettings).mockResolvedValue({ userDefault: { mode: "smart_approval", revision: 1 }, workspaceMaximum: { mode: "automatic", revision: 1 }, requestedMode: "smart_approval", effectiveMode: "smart_approval", limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" });
  vi.mocked(rpc.updateChatActionMode).mockImplementation(async ({ mode }) => ({ userDefault: { mode: "smart_approval", revision: 1 }, conversation: { mode, revision: 2 }, workspaceMaximum: { mode: "automatic", revision: 1 }, requestedMode: mode, effectiveMode: mode, limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" }));
  vi.mocked(rpc.listChatSessionFiles).mockResolvedValue({ files: [] });
  vi.mocked(rpc.sendChatMessage).mockImplementation(async (workspaceId, text, _conversationId, _key, _design, _mode, conversationType) => { const action = /bug|写代码/.test(text) ? "machine" as const : "task" as const; return { conversation: { id: "chat-1", userId: "member", workspaceId, type: conversationType, title: text, createdAt: "2026-08-22T00:00:00Z", updatedAt: "2026-08-22T00:00:00Z" }, messages: [{ id: "message-user", conversationId: "chat-1", role: "user", text, createdAt: "2026-08-22T00:00:00Z" }, { id: "message-assistant", conversationId: "chat-1", role: "assistant", text: "已生成真实资源入口。", action, createdAt: "2026-08-22T00:00:01Z" }], contextUsage: { usedTokens: 60000, capacityTokens: 258000, estimated: false } }; });
  vi.mocked(rpc.dispatchRoleAgent).mockResolvedValue({ session: { id: "member-session-1", agent: roleAgentLock }, invocation: { invocationId: "invocation-1", sessionId: "member-session-1", status: "queued" }, acceptance: { message: { id: "message-dispatch", conversationId: "chat-1", role: "user", text: "", createdAt: "2026-09-15T00:00:00Z" }, turn: { id: "turn-dispatch" }, events: [] } } as never);
});
afterEach(() => { vi.useRealTimers(); cleanup(); vi.clearAllMocks(); window.localStorage.removeItem("fusion-chat-detail-mode"); });

function expectChatSend(...expected: unknown[]) {expect(vi.mocked(rpc.sendChatMessage).mock.calls.map(call => call.slice(0,expected.length))).toContainEqual(expected);}
async function clearInput(user: ReturnType<typeof userEvent.setup>, element: HTMLElement) {
  if (!element.hasAttribute("data-slate-editor")) { await user.clear(element); return; }
  await user.click(element);
  const range = document.createRange();
  const leaves = element.querySelectorAll("[data-slate-string], [data-slate-zero-width]");
  const first = leaves[0]?.firstChild; const last = leaves[leaves.length - 1]?.firstChild;
  if (!first || !last) return;
  range.setStart(first, 0); range.setEnd(last, last.textContent?.length ?? 0);
  const selection = window.getSelection(); selection?.removeAllRanges(); selection?.addRange(range);
  fireEvent(document, new Event("selectionchange"));
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 20)); });
  await user.keyboard("{Backspace}");
}
async function clearMentionBody(user: ReturnType<typeof userEvent.setup>, element: HTMLElement) {
  await user.click(element);
  const mention = element.querySelector('[data-slot="prompt-mention"]')!;
  const leaves = element.querySelectorAll("[data-slate-string], [data-slate-zero-width]");
  const last = leaves[leaves.length - 1].firstChild!;
  const range = document.createRange();
  range.setStartAfter(mention.closest("[data-slate-void]")!);
  range.setEnd(last, last.textContent?.length ?? 0);
  const selection = window.getSelection()!; selection.removeAllRanges(); selection.addRange(range);
  fireEvent.pointerUp(element);
  await user.keyboard("{Backspace} ");
}
function readInputText(element: HTMLElement) {
  if (element instanceof HTMLInputElement || element instanceof HTMLTextAreaElement) return element.value;
  const content = element.cloneNode(true) as HTMLElement;
  content.querySelectorAll("[data-slate-placeholder]").forEach(node => node.remove());
  return Array.from(content.children).map(block => (block.textContent ?? "").replace(/\uFEFF/g, "")).join("\n");
}
async function queueAction(name: string) {const user=userEvent.setup();await user.click(await screen.findByRole("button",{name:"第 1 条消息的更多操作"}));await user.click(await screen.findByRole("menuitem",{name}));}
function persistedThread(state: ChatProjectThread["state"] = "active"): ChatProjectThread {
  return {
    id: "thread-a", workspaceId: "platform-engineering", projectId: "project-a", parentConversationId: "project-main",
    name: "thread-a-worktree", title: "实现搜索", objective: "实现已约定的搜索范围", state,
    context: { project: { id: "project-a", workspaceId: "platform-engineering", userId: "member", name: "Project A", rootPath: "/workspace/projects/a", instructions: "冻结的项目约定", revision: 1, archived: false, createdAt: "", updatedAt: "" }, memories: [] },
    repositories: [], rootPath: "/workspace/threads/a", reviewStatus: "pending", revision: 1, activeTurnCount: 0, createdAt: "", updatedAt: "",
  };
}

function persistedThreadChat(thread: ChatProjectThread): ChatConversationDetail {
  return { conversation: { id: thread.id, userId: "member", workspaceId: thread.workspaceId, projectId: thread.projectId, threadId: thread.id, parentConversationId: thread.parentConversationId, runtimeId: "codex", type: "agent_session", title: thread.title, createdAt: "", updatedAt: "" }, messages: [] };
}

/** 项目与主会话提供真实独立记录，不能让任意 conversation-get 都返回子会话。 */
async function prepareThreadProjectFixture(thread: ChatProjectThread) {
  const project = (await projectAPI.listChatProjects(thread.workspaceId)).items[0];
  const mainId = thread.parentConversationId || "project-main";
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: mainId }], total: 1 });
  const readThread = vi.mocked(rpc.getChatConversation).getMockImplementation()!;
  const main: ChatConversationDetail = { conversation: { id: mainId, projectId: project.id, workspaceId: thread.workspaceId, userId: "member", type: "agent_session", runtimeId: "pi", title: "主会话", createdAt: "", updatedAt: "" }, messages: [] };
  vi.mocked(rpc.getChatConversation).mockImplementation(async (...args) => args[1] === thread.id ? readThread(...args) : main);
}

async function openThreadFromOverview(user: ReturnType<typeof userEvent.setup>, title: string) {
  await user.click(await screen.findByRole("tab", { name: "任务总览" }));
  const overview = await screen.findByRole("tabpanel", { name: "任务总览" });
  const card = await within(overview).findByRole("article", { name: title });
  await user.click(within(card).getByRole("button", { name: label => label.startsWith(title) }));
  const inspector = await within(overview).findByLabelText("Thread 信息");
  await within(inspector).findByRole("heading", { name: title });
  await user.click(within(inspector).getByRole("button", { name: /在标签页打开对话/ }));
}

describe("WorkspaceChatPage", { timeout: 20_000 }, () => {
  it.each((["agent_session", "assistant_chat"] as const).flatMap(type => ["none", "formal", "persisted"].map(history => ({ type, history }))))("真实聊天页从持久授权事件显示唯一操作，不依赖模型链接（$type/$history）", async ({ type, history }) => {
    const workspaceId = "platform-engineering", conversationId = "lark-chat", turnId = "lark-turn";
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: conversationId, userId: "member", workspaceId, type, runtimeId: "pi", title: "飞书授权", createdAt: "", updatedAt: "" },
      messages: [{ id: "lark-request", conversationId, role: "user", text: "创建飞书文档", createdAt: "2026-11-10T00:00:00Z" }, ...(history === "none" ? [] : [{ id: "lark-final", conversationId, turnId, role: "assistant" as const, text: "缺少权限，文档未创建。", createdAt: "2026-11-10T00:00:02Z", ...(history === "persisted" ? { nativeSequence: 1 } : {}) }])],
      turns: [{ id: turnId, conversationId, workspaceId, messageId: "lark-request", status: "succeeded", ...(history === "none" ? {} : { text: "缺少权限，文档未创建。" }) } as ChatConversationTurn],
      events: [{ cursor: 1, sequence: 1, turnId, type: "connector.authorization_required", occurredAt: "2026-11-10T00:00:01Z", data: { workspaceId, provider: "feishu", reason: "missing_scope", missingScopes: ["docx:document:create"] } }],
    });
    renderPage(`/w/${workspaceId}/chat?mode=${type === "agent_session" ? "agent" : "assistant"}&conversation=${conversationId}`);
    const link = await screen.findByRole("link", { name: "前往授权" });
    expect(link.getAttribute("href")).toBe(`/w/${workspaceId}/connectors?type=enterprise&connector=enterprise%3Afeishu`);
    expect(screen.getAllByRole("link", { name: "前往授权" })).toHaveLength(1);
    if (history !== "none") expect(screen.getAllByText("缺少权限，文档未创建。")).toHaveLength(1);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it.each(["zh-CN", "en"] as const)("真实全局助手关联来源与取消入口各显示一次（%s）", async language => {
    localStorage.setItem("fusion-language", language);
    const t: Translator = (key, values) => translate(language, key, values);
    const page = resolveAssistantPageContext("/w/platform-engineering/my-ai", "?create=experience", t);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const mounted = render(<QueryClientProvider client={client}><ConsolePreferencesProvider><MemoryRouter initialEntries={["/w/platform-engineering/my-ai?create=experience"]}><GlobalAssistant workspaceId="platform-engineering" onPinnedChange={() => undefined} /></MemoryRouter></ConsolePreferencesProvider></QueryClientProvider>);
    const user = userEvent.setup();
    try {
      await user.click(screen.getByRole("button", { name: t("chat.globalAssistant.openAssistant") }));
      const dialog = within(await screen.findByRole("dialog", { name: t("chat.globalAssistant.assistant") }));
      await dialog.findByRole("button", { name: t("chat.globalAssistant.detachPageContext") });
      expect(dialog.getAllByText(page.title, { exact: true })).toHaveLength(1);
      expect(dialog.getAllByRole("button", { name: t("chat.globalAssistant.detachPageContext") })).toHaveLength(1);
      expect(dialog.queryByText(page.description, { exact: true })).toBeNull();
      await user.click(dialog.getByRole("button", { name: t("chat.globalAssistant.detachPageContext") }));
      expect(dialog.queryByText(page.title, { exact: true })).toBeNull();
      expect(dialog.getByText(t("chat.globalAssistant.noPageContextAttached"))).toBeTruthy();
      await user.click(dialog.getByRole("button", { name: t("chat.globalAssistant.attachPageContext") }));
      expect(dialog.getAllByText(page.title, { exact: true })).toHaveLength(1);
      expect(dialog.getAllByRole("button", { name: t("chat.globalAssistant.detachPageContext") })).toHaveLength(1);
      await user.click(dialog.getByRole("button", { name: t("chat.globalAssistant.closeAssistant") }));
    } finally { mounted.unmount(); localStorage.removeItem("fusion-language"); }
  });
  function showAuthoring(modal = false, initialValue = "检查 {{input}} 的发布配置") {
    function Form() {
      const [value, setValue] = useState(initialValue);
      const [visible, setVisible] = useState(true);
      const field = <><label htmlFor="authoring-goal">员工职责</label>
        <AssistantTextarea id="authoring-goal" value={value} onValueChange={setValue} assistanceLabel="员工职责" purpose="responsibility" />
      </>;
      return <AssistantAuthoringProvider>{modal ? <Drawer open={visible} onOpenChange={setVisible}><DrawerContent aria-describedby={undefined}><DrawerTitle>创建员工</DrawerTitle>{field}<button onClick={() => setVisible(false)}>关闭父抽屉</button></DrawerContent></Drawer> : field}
        <GlobalAssistant workspaceId="platform-engineering" userId="member" onPinnedChange={() => undefined} />
      </AssistantAuthoringProvider>;
    }
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/my-ai?create=experience"]}><Routes><Route path="/w/:workspaceId/my-ai" element={<Form />} /></Routes></MemoryRouter></QueryClientProvider>);
  }
  function authoringReply(): ChatConversationDetail {
    return { conversation: { id: "polish-chat", type: "assistant_chat", userId: "member", workspaceId: "platform-engineering", title: "润色职责", createdAt: "", updatedAt: "" },
      turns: [{ id: "polish-turn", status: "succeeded", messageId: "request", createdAt: "2026-10-19T00:00:00Z" } as ChatConversationTurn],
      messages: [{ id: "answer", conversationId: "polish-chat", turnId: "polish-turn", role: "assistant", text: "```fusion-field-draft\n负责核对 {{input}} 的配置并输出发布检查结果。\n```", createdAt: "2026-10-19T00:00:01Z" }] };
  }
  it("市场创建候选在真实聊天中显示简短提示，完整定义与协议仍保留在原始消息", async () => {
    const reply = authoringReply();
    reply.messages[0].text = "```fusion-field-draft\napiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata: {name: review}\nspec: {worknodes: []}\n```";
    vi.mocked(rpc.getChatConversation).mockResolvedValue(reply);
    const page = resolveAssistantPageContext("/w/platform-engineering/marketplace", "?type=flow");
    page.view.operation = "create";
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/marketplace?type=flow"]}><Routes><Route path="/w/:workspaceId/marketplace" element={<WorkspaceChatPage assistant={{ workspaceId: "platform-engineering", params: new URLSearchParams({ mode: "assistant", conversation: "polish-chat" }), onParamsChange: () => undefined, draftStore: { drafts: {}, setDrafts: vi.fn(), messageReferenceDrafts: {}, setMessageReferenceDrafts: vi.fn() }, context: { title: "创建 Task Flow", feature: "marketplace", page } }} />} /></Routes></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText(translate("zh-CN", "marketCreate.replyReady"))).toBeTruthy();
    expect(screen.queryByText(/apiVersion: fusion.io/)).toBeNull();
    expect(reply.messages[0].text).toContain("fusion-field-draft");
  });
  it.each([false, true])("Automation创建聊天保留员工方案理由，候选协议仅留在原始消息与左侧表单（流式=%s）", async streaming => {
    const reply = authoringReply();
    const reason = "复核员工已具备检查输入的职责，建议先使用单员工方案。";
    const candidate = JSON.stringify({ stage: "automation", source: JSON.stringify({ name: "复核自动化", mode: "single", steps: [] }) });
    reply.messages[0].text = `${reason}\n\n\`\`\`fusion-field-draft\n${candidate}${streaming ? "" : "\n```"}`;
    if (streaming) reply.turns![0].status = "running";
    reply.messages[0].content = [{ type: "text", text: reply.messages[0].text }];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(reply);
    const page = resolveAssistantPageContext("/w/platform-engineering/agents/flows/automation", "?create=1");
    page.view = { ...page.view, operation: "create", type: "automation" };
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/agents/flows/automation?create=1"]}><Routes><Route path="/w/:workspaceId/agents/flows/:id" element={<WorkspaceChatPage assistant={{ workspaceId: "platform-engineering", params: new URLSearchParams({ mode: "assistant", conversation: "polish-chat" }), onParamsChange: () => undefined, draftStore: { drafts: {}, setDrafts: vi.fn(), messageReferenceDrafts: {}, setMessageReferenceDrafts: vi.fn() }, context: { title: "创建 Automation", feature: "workflow", page } }} />} /></Routes></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText(reason)).toBeTruthy();
    expect(screen.queryByText(/fusion-field-draft|"stage"|"source"/)).toBeNull();
    expect(reply.messages[0].text).toContain(candidate);
    expect(reply.messages[0].content[0]).toEqual({ type: "text", text: reply.messages[0].text });
  });
  it("字段按钮经真实全局助手自动发送一次，保持 assistant_chat 与模板引用，采用后只改草稿", async () => {
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(authoringReply());
    vi.mocked(rpc.getChatConversation).mockResolvedValue(authoringReply());
    showAuthoring(); const user = userEvent.setup();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "AI 润色：员工职责" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const request = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect(request[0]).toBe("platform-engineering"); expect(request[2]).toBeUndefined();
    expect(request[4]).toBeUndefined(); expect(request[6]).toBe("assistant_chat");
    expect(readAssistantMessageContext(request[1])?.context?.authoring?.instruction).toContain(JSON.stringify("检查 {{input}} 的发布配置"));
    expect(readAssistantMessageContext(request[1])?.context?.page?.pageId).toBe("employees.formation");
    const apply = await screen.findByRole("button", { name: "采用建议" });
    await waitFor(() => expect(apply.hasAttribute("disabled")).toBe(false));
    expect(readInputText(screen.getByRole("textbox", { name: "员工职责" }))).toBe("检查 {{input}} 的发布配置");
    await user.click(apply);
    expect(readInputText(screen.getByRole("textbox", { name: "员工职责" }))).toBe("负责核对 {{input}} 的配置并输出发布检查结果。");
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled(); expect(rpc.decideChatProposal).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog", { name: "助手" })).toBeNull();
  });
  it("自动续聊等待正在发送的请求入队完成后再消费且只发送一次", async () => {
    let resolveFirst!: (detail: ChatConversationDetail) => void;
    vi.mocked(rpc.sendChatMessage).mockImplementationOnce(() => new Promise(resolve => { resolveFirst = resolve; })).mockResolvedValue(authoringReply());
    vi.mocked(rpc.getChatConversation).mockResolvedValue(authoringReply());
    const consumed = vi.fn();
    function Embedded() {
      const [params, setParams] = useState(new URLSearchParams({ mode: "assistant", new: "1" }));
      const [drafts, setDrafts] = useState<Record<string, string>>({});
      const [request, setRequest] = useState<{ id: string; text: string }>();
      return <><button onClick={() => setRequest({ id: "dependency-ready", text: "依赖已完成，请继续" })}>依赖确认成功</button><WorkspaceChatPage assistant={{ workspaceId: "platform-engineering", params, onParamsChange: setParams, draftStore: { drafts, setDrafts }, initialRequest: request, onInitialRequestConsumed: id => { consumed(id); setRequest(undefined); } }} /></>;
    }
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/flows?create=1"]}><Embedded /></MemoryRouter></QueryClientProvider>);
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "询问助手" }), "请先分析");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    await user.click(screen.getByRole("button", { name: "依赖确认成功" }));
    expect(consumed).not.toHaveBeenCalled();
    await act(async () => resolveFirst(authoringReply()));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1][1]).toContain("依赖已完成，请继续");
    expect(consumed).toHaveBeenCalledExactlyOnceWith("dependency-ready");
  });
  it("自动续聊超限拒绝不循环，保留正文和错误供人工修正", async () => {
    const consumed = vi.fn();
    const text = "x".repeat((32 << 10) + 1);
    function Embedded() {
      const [params, setParams] = useState(new URLSearchParams({ mode: "assistant", new: "1" }));
      const [drafts, setDrafts] = useState<Record<string, string>>({});
      return <WorkspaceChatPage assistant={{ workspaceId: "platform-engineering", params, onParamsChange: setParams, draftStore: { drafts, setDrafts }, initialRequest: { id: "too-large", text }, onInitialRequestConsumed: consumed }} />;
    }
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/flows?create=1"]}><Embedded /></MemoryRouter></QueryClientProvider>);
    expect((await screen.findByRole("alert")).textContent).toContain("32");
    const input = screen.getByRole("textbox", { name: "询问助手" });
    expect(readInputText(input)).toBe(text);
    expect(consumed).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    fireEvent.change(input, { target: { value: "改为简短问题" } });
    await userEvent.setup().click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
  });
  it("超过32 KiB的编写草稿可通过真实助手发送，原字段和冻结正文不截断", async () => {
    const source = "保留 {{input}}、路径与执行步骤。\n".repeat(1800);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(authoringReply());
    vi.mocked(rpc.getChatConversation).mockResolvedValue(authoringReply());
    showAuthoring(false, source);
    await userEvent.setup().click(screen.getByRole("button", { name: "AI 润色：员工职责" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const request = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect(new TextEncoder().encode(request[1]).length).toBeGreaterThan(32 << 10);
    expect(readAssistantMessageContext(request[1])?.context?.authoring?.instruction).toContain(JSON.stringify(source));
    expect(request[6]).toBe("assistant_chat");
    expect(readInputText(screen.getByRole("textbox", { name: "员工职责" }))).toBe(source);
  });
  it("自动发送失败保留原字段，现有重试复用幂等标识", async () => {
    vi.mocked(rpc.sendChatMessage).mockRejectedValueOnce(new Error("temporary failure"));
    showAuthoring(); const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "AI 润色：员工职责" }));
    const retry = await screen.findByRole("button", { name: "重新发送" });
    const key = vi.mocked(rpc.sendChatMessage).mock.calls[0][3];
    expect(readInputText(screen.getByRole("textbox", { name: "员工职责" }))).toBe("检查 {{input}} 的发布配置");
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(authoringReply());
    vi.mocked(rpc.getChatConversation).mockResolvedValue(authoringReply());
    await user.click(retry); await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1][3]).toBe(key);
    await user.click(screen.getByRole("button", { name: "关闭助手" }));
  });
  it("首次请求进行中关闭重开不重复发送，完成后重开也不追加轮次", async () => {
    let accept!: (detail: ChatConversationDetail) => void;
    vi.mocked(rpc.sendChatMessage).mockImplementation(() => new Promise(resolve => { accept = resolve; }));
    showAuthoring(); const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "AI 润色：员工职责" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    await user.click(screen.getByRole("button", { name: "关闭助手" }));
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    expect(rpc.sendChatMessage).toHaveBeenCalledOnce();
    await act(async () => accept(authoringReply()));
    await user.click(screen.getByRole("button", { name: "关闭助手" }));
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    expect(rpc.sendChatMessage).toHaveBeenCalledOnce();
    await user.click(screen.getByRole("button", { name: "关闭助手" }));
  });
  it("真实抽屉内的助手保留输入与采用操作，关闭回到原字段", async () => {
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(authoringReply());
    vi.mocked(rpc.getChatConversation).mockResolvedValue(authoringReply());
    showAuthoring(true); const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "AI 润色：员工职责" }));
    const assistant = await screen.findByRole("dialog", { name: "助手" });
    expect(within(screen.getByRole("dialog", { name: "创建员工" })).getByRole("dialog", { name: "助手" })).toBe(assistant);
    const input = await within(assistant).findByRole("textbox", { name: "询问助手" });
    await user.type(input, "再简短一些"); expect(document.activeElement).toBe(input);
    expect(within(assistant).queryByRole("button", { name: "固定到侧边" })).toBeNull();
    await user.click(within(assistant).getByRole("button", { name: "关闭助手" }));
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "员工职责" })));
  });
  it.each(["采用建议", "结束本次填写", "关闭父抽屉"])("抽屉协作经%s结束后，助手不留在遮罩后或失效容器", async action => {
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(authoringReply());
    vi.mocked(rpc.getChatConversation).mockResolvedValue(authoringReply());
    showAuthoring(true); const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "AI 润色：员工职责" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "采用建议" }).hasAttribute("disabled")).toBe(false));
    await user.click(screen.getByRole("button", { name: action }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "助手" })).toBeNull());
    if (action !== "关闭父抽屉") {
      await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "员工职责" })));
      await user.click(screen.getByRole("button", { name: "关闭父抽屉" }));
    }
    await user.click(screen.getByRole("button", { name: "打开页面助手" }));
    expect(await screen.findByRole("dialog", { name: "助手" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "关闭助手" }));
  });
  it.each([false, true])("润色期间显式切换历史、新对话与页面指引浮层保持助手打开（抽屉=%s）", async modal => {
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(authoringReply());
    vi.mocked(rpc.getChatConversation).mockResolvedValue(authoringReply());
    vi.mocked(rpc.listChatConversations).mockResolvedValue([{ ...authoringReply().conversation, id: "history", title: "历史职责讨论" }]);
    showAuthoring(modal); const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "AI 润色：员工职责" }));
    const assistantDialog = await screen.findByRole("dialog", { name: "助手" });
    expect(within(assistantDialog).queryByRole("tab", { name: "待处理" })).toBeNull();
    expect(within(assistantDialog).queryByRole("tab", { name: "交付" })).toBeNull();
    expect(within(assistantDialog).getByRole("link", { name: "Inbox" }).getAttribute("href")).toBe("/w/platform-engineering/inbox");
    expect(within(assistantDialog).queryByRole("slider", { name: "会话消息导航" })).toBeNull();
    await user.click(within(assistantDialog).getByRole("button", { name: "历史对话" }));
    await user.click(await screen.findByRole("button", { name: /历史职责讨论/ }));
    expect(screen.getByRole("dialog", { name: "助手" })).toBeTruthy();
    if (modal) expect(within(screen.getByRole("dialog", { name: "创建员工" })).getByRole("dialog", { name: "助手" })).toBeTruthy();
    await user.click(within(assistantDialog).getByRole("button", { name: "历史对话" }));
    await user.click(within(assistantDialog).getByRole("button", { name: "新建助手对话" }));
    expect(screen.getByRole("dialog", { name: "助手" })).toBeTruthy();
    await user.click(within(assistantDialog).getByRole("button", { name: "查看当前页面使用指引" }));
    expect(screen.getByRole("list").textContent).toContain("描述一个清楚的职责");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("list")).toBeNull();
    expect(screen.getByRole("dialog", { name: "助手" })).toBeTruthy();
    if (modal) {
      await user.click(screen.getByRole("button", { name: "关闭助手" }));
      await user.click(screen.getByRole("button", { name: "关闭父抽屉" }));
      await user.click(screen.getByRole("button", { name: "打开页面助手" }));
      expect(screen.getByRole("dialog", { name: "助手" })).toBeTruthy();
    }
    await user.click(screen.getByRole("button", { name: "关闭助手" }));
  });
  it("抽屉 AI 润色返回长提示词时，操作按钮位于整段正文正下方且可复制完整文本", async () => {
    const longPrompt = Array.from({ length: 12 }, (_, index) => `${index + 1}. 核对第 ${index + 1} 项交付约束与输出格式要求`).join("\n");
    const reply: ChatConversationDetail = {
      conversation: { id: "polish-long-chat", type: "assistant_chat", userId: "member", workspaceId: "platform-engineering", title: "润色提示词", createdAt: "", updatedAt: "" },
      turns: [{ id: "polish-long-turn", status: "succeeded", messageId: "request", createdAt: "2026-10-19T00:00:00Z" } as ChatConversationTurn],
      messages: [{ id: "answer-long", conversationId: "polish-long-chat", turnId: "polish-long-turn", role: "assistant", text: `以下是润色后的提示词：\n\n${longPrompt}`, createdAt: "2026-10-19T00:00:01Z" }],
    };
    const write = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator.clipboard, "writeText", { configurable: true, value: write });
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(reply);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(reply);
    showAuthoring(true);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "AI 润色：员工职责" }));
    const assistant = await screen.findByRole("dialog", { name: "助手" });
    const message = await within(assistant).findByText("以下是润色后的提示词：");
    const body = message.closest('[data-slot="message-body-with-actions"]') as HTMLElement;
    const surface = body.querySelector('[data-slot="message-surface"]') as HTMLElement;
    const actions = body.querySelector('[data-slot="message-actions"]') as HTMLElement;
    expect(body.className).toContain("flex-col");
    expect(body.className).toContain("items-start");
    expect(body.className).not.toContain("items-center");
    expect(surface.className).toContain("w-full");
    expect(surface.nextElementSibling).toBe(actions);
    expect(surface.compareDocumentPosition(actions) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.click(within(body).getByRole("button", { name: "更多消息操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "复制 Markdown" }));
    expect(write).toHaveBeenCalledWith(reply.messages[0].text);
    await user.click(within(assistant).getByRole("button", { name: "关闭助手" }));
  });
  it("项目入口回到已绑定主会话，不准备第二条会话或发送消息", async () => {
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "project-main", projectId: project.id, userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "项目主会话", createdAt: "", updatedAt: "" }, messages: [] });
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a");
    await waitFor(() => expect(screen.getByLabelText("当前会话位置").textContent).toContain("Project A主会话"));
    expect(await screen.findByRole("tab", { name: "任务总览" })).toBeTruthy();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("系统通知使用共享消息行并保留系统身份", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "system-notice", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "系统通知", createdAt: "", updatedAt: "" },
      messages: [{ id: "system-context", conversationId: "system-notice", role: "system", text: "上下文记录已更新", createdAt: "2026-10-30T00:00:00Z" }],
    });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=system-notice");
    const notice = await screen.findByRole("article", { name: "系统" });
    expect(notice.getAttribute("data-chat-layout")).toBe("slack");
    expect(notice.querySelector("header")?.textContent).toContain("系统");
    expect(notice.querySelector("header time")).toBeTruthy();
    expect(await within(notice).findByText("上下文记录已更新")).toBeTruthy();
    expect(within(notice).queryByLabelText("Agent 已完成回复")).toBeNull();
  });

  it.each([
    { name: "Projects 主会话", kind: "project", conversationId: "project-main", bubble: true },
    { name: "旧仓库项目主会话", kind: "repository", conversationId: "repository-main", bubble: true },
    { name: "Quick Chat", kind: "quick", conversationId: "quick-chat", bubble: true },
    { name: "Project Thread", kind: "thread", conversationId: "thread-a", bubble: true },
  ] as const)("$name 使用对应主会话或独立讨论布局", async ({ kind, conversationId, bubble }) => {
    const user = userEvent.setup();
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    if (kind !== "quick") {
      vi.mocked(projectAPI.listChatProjects).mockResolvedValue({
        items: [{ ...project, kind: kind === "repository" ? "repository" : "project", mainConversationId: kind === "thread" ? "project-main" : conversationId }],
        total: 1,
      });
    }
    if (kind === "thread") vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(persistedThread());
    const conversation = kind === "thread" ? persistedThreadChat(persistedThread()).conversation : {
      id: conversationId, userId: "member", workspaceId: "platform-engineering", projectId: kind === "quick" ? undefined : project.id,
      type: "agent_session" as const, runtimeId: "codex", title: "布局回归会话", createdAt: "", updatedAt: "",
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation, messages: [
      { id: "layout-user", conversationId, role: "user", text: "用户问题保留", createdAt: "" },
      { id: "layout-assistant", conversationId, role: "assistant", text: "助手正文保留", createdAt: "" },
    ] });
    const projectQuery = kind === "quick" ? "" : `&project=${project.id}`;
    const view = renderPage(`/w/platform-engineering/chat?mode=agent${projectQuery}&conversation=${conversationId}`);
    const assistant = await waitFor(() => {
      const element = view.container.querySelector('[data-chat-message-id="layout-assistant"]');
      expect(element?.textContent).toContain("助手正文保留");
      return element!;
    });
    expect(screen.queryByRole("button", { name: "本轮 Prompt" })).toBeNull();
    expect(screen.getByRole("button", { name: "工作区" }).getAttribute("aria-expanded")).toBe("false");
    expect(screen.getByRole("button", { name: "打开 Agent 协作" })).toBeTruthy();
    if (kind === "quick") {
      const trigger = screen.getByRole("button", { name: "会话更多操作" });
      await user.click(trigger);
      expect(screen.getAllByRole("menuitem").map(item => item.textContent)).toEqual(["任务", "上下文"]);
      await user.keyboard("{Escape}");
      await waitFor(() => expect(document.activeElement).toBe(trigger));
    } else expect(screen.queryByRole("button", { name: "会话更多操作" })).toBeNull();
    const messageUser = view.container.querySelector('[data-chat-message-id="layout-user"]');
    expect(messageUser?.textContent).toContain("用户问题保留");
    expect(messageUser?.getAttribute("data-chat-layout")).toBeNull();
    const userBubble = messageUser?.querySelector('[data-slot="chat-user-message"]');
    expect(userBubble?.className.includes("bg-info")).toBe(bubble);
    expect(assistant.getAttribute("data-chat-layout")).toBe("slack");
    if (bubble) {
      const avatar = assistant.querySelector('[data-slot="chat-reply-avatar"]');
      const content = assistant.querySelector('[data-slot="chat-reply-content"]');
      expect(avatar).toBeTruthy();
      expect(content?.textContent).toContain("助手正文保留");
      expect(content?.contains(avatar)).toBe(false);
      expect(assistant.contains(avatar)).toBe(true);
      expect(assistant.querySelector('[data-slot="chat-reply-bubble"]')).toBeNull();
    } else {
      expect(assistant.querySelector('[data-slot="chat-reply-bubble"]')).toBeNull();
    }
  });

  async function projectTabFixture(initialEntry = "/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main") {
    const first = { ...persistedThread(), title: "搜索实现", lastTurnStatus: "running" as const };
    const second = { ...first, id: "thread-b", title: "接口检查", lastTurnStatus: "succeeded" as const };
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [first, second], total: 2 });
    vi.mocked(projectAPI.getChatProjectThread).mockImplementation(async (_ws, _project, id) => id === first.id ? first : second);
    const main: ChatConversationDetail = { conversation: { id: "project-main", projectId: project.id, userId: "member", workspaceId: project.workspaceId, type: "agent_session", runtimeId: "pi", title: "主会话", createdAt: "", updatedAt: "" }, messages: [{ id: "main-history", conversationId: "project-main", role: "assistant", text: "主会话历史", createdAt: "" }] };
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => {
      if (id === "project-main") return main;
      const thread = id === first.id ? first : second;
      return { ...persistedThreadChat(thread), messages: [{ id: `${id}-history`, conversationId: id, turnId: `${id}-turn`, role: "assistant", text: `${thread.title}历史`, createdAt: "" }], turns: [{ id: `${id}-turn`, conversationId: id, messageId: `${id}-request`, status: "succeeded" } as ChatConversationTurn] };
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[initialEntry]}><Routes><Route path="/w/:workspaceId/chat" element={<><WorkspaceChatPage /><LocationProbe /></>} /></Routes></MemoryRouter></QueryClientProvider>);
    return { first, second, client };
  }

  it("项目标签固定主会话并全宽切换，关闭运行中标签只关闭视图且重开保留草稿", async () => {
    const { first, second } = await projectTabFixture();
    const user = userEvent.setup();
    const list = within(await screen.findByRole("tablist", { name: "项目会话标签" }));
    expect(list.getAllByRole("tab").map(tab => tab.getAttribute("title"))).toEqual(["主会话", "任务总览"]);
    expect(list.queryByRole("button", { name: "关闭 主会话 标签" })).toBeNull();
    expect(list.queryByRole("button", { name: "关闭 任务总览 标签" })).toBeNull();
    const mainInput = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.click(mainInput); await user.keyboard("主会话草稿");
    const open = async (title: string) => {
      await openThreadFromOverview(user, title);
      await waitFor(() => expect(list.getByRole("tab", { name: title }).getAttribute("aria-selected")).toBe("true"));
    };
    await open(first.title);
    const firstInput = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.click(firstInput); await user.keyboard("搜索草稿");
    await open(second.title);
    const secondInput = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.click(secondInput); await user.keyboard("接口草稿");
    expect(list.getAllByRole("tab").map(tab => tab.getAttribute("title"))).toEqual(["主会话", "任务总览", first.title, second.title]);
    await user.click(list.getByRole("tab", { name: "主会话" }));
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(mainInput);
    expect(readInputText(mainInput)).toBe("主会话草稿");
    expect(screen.queryByRole("separator", { name: "调整会话与详情宽度" })).toBeNull();
    await user.click(list.getByRole("tab", { name: first.title }));
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(firstInput);
    expect(readInputText(firstInput)).toBe("搜索草稿");
    await user.click(list.getByRole("button", { name: `关闭 ${first.title} 标签` }));
    expect(list.queryByRole("tab", { name: first.title })).toBeNull();
    expect(list.getByRole("tab", { name: second.title }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(secondInput);
    expect(readInputText(secondInput)).toBe("接口草稿");
    await open(first.title);
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(firstInput);
    expect(readInputText(firstInput)).toBe("搜索草稿");
    expect(rpc.cancelChatTurn).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(projectAPI.cleanupChatProjectThread).not.toHaveBeenCalled();
    expect(screen.getByTestId("location").textContent).toContain("conversation=project-main");
    expect(screen.getByTestId("location").textContent).toContain(`thread=${first.id}`);
  });

  it("旧 Thread 深链归一到项目主会话并激活对应标签", async () => {
    const { first } = await projectTabFixture("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=thread-a");
    await screen.findByRole("tab", { name: first.title });
    expect(screen.getByRole("tab", { name: "主会话" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: first.title }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByTestId("location").textContent).toContain("conversation=project-main");
    expect(screen.getByTestId("location").textContent).toContain("thread=thread-a");
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it.each([
    "conversation=thread-a&message=thread-a-history",
    "conversation=thread-a&turn=thread-a-turn",
    "conversation=project-main&thread=thread-a&message=thread-a-history",
    "conversation=project-main&thread=thread-a&turn=thread-a-turn",
  ])("Thread 消息深链只交给目标标签，归一化和刷新地址均保留定位（%s）", async query => {
    await projectTabFixture(`/w/platform-engineering/chat?mode=agent&project=project-a&${query}`);
    await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("conversation=project-main"));
    await waitFor(() => expect(document.querySelector('[data-slot="thread-chat-pane"]')).toBeTruthy());
    const pane = document.querySelector('[data-slot="thread-chat-pane"]')!;
    await waitFor(() => expect(pane.querySelector('[data-chat-message-id="thread-a-history"]')?.getAttribute("aria-current")).toBe("location"));
    expect(screen.getAllByText("已定位到来源消息")).toHaveLength(1);
    expect(screen.queryByText("来源消息当前不可用，未定位到其他消息。")).toBeNull();
    const target = pane.querySelector('[data-chat-message-id="thread-a-history"]');
    await waitFor(() => expect(document.activeElement).toBe(target));
    await userEvent.setup().click(screen.getByRole("tab", { name: "主会话" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).not.toMatch(/(?:message|turn)=/));
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it.each(["conversation=thread-a", "conversation=project-main&thread=thread-a"])("Thread 的旧 files 参数只打开目标文件面板并消费一次（%s）", async query => {
    await projectTabFixture(`/w/platform-engineering/chat?mode=agent&project=project-a&${query}&files=inputs`);
    const panel = await screen.findByRole("tabpanel", { name: "搜索实现" });
    await within(panel).findByRole("button", { name: "关闭会话详情" }, { timeout: 5_000 });
    expect(screen.getByRole("button", { name: "工作区" }).getAttribute("aria-expanded")).toBe("true");
    await waitFor(() => expect(screen.getByTestId("location").textContent).not.toContain("files="));
    await waitFor(() => expect(rpc.listChatSessionFiles).toHaveBeenCalledWith("platform-engineering", "thread-a", "inputs"));
    expect(vi.mocked(rpc.listChatSessionFiles).mock.calls.some(call => call[1] === "project-main" && call[2] === "inputs")).toBe(false);
    const user = userEvent.setup();
    await user.click(within(panel).getByRole("button", { name: "关闭会话详情" }));
    await user.click(screen.getByRole("tab", { name: "主会话" }));
    expect(screen.queryByRole("button", { name: "关闭会话详情" })).toBeNull();
    await user.click(screen.getByRole("tab", { name: "搜索实现" }));
    expect(within(panel).queryByRole("button", { name: "关闭会话详情" })).toBeNull();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("空项目先打开独立讨论，首次绑定主会话保留讨论标签与完整聊天实例", async () => {
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    const thread = { ...persistedThread(), kind: "discussion" as const, parentConversationId: "", title: "先行讨论" };
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    const discussion = { ...persistedThreadChat(thread), conversation: { ...persistedThreadChat(thread).conversation, threadId: undefined, projectRole: "discussion" as const } };
    const main: ChatConversationDetail = { conversation: { id: "project-main", projectId: project.id, workspaceId: project.workspaceId, userId: "member", type: "agent_session", runtimeId: "pi", title: "主会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => id === thread.id ? discussion : main);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(main);
    vi.mocked(projectAPI.bindChatProjectMain).mockImplementation(async () => {
      const bound = { ...project, mainConversationId: main.conversation.id };
      vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [bound], total: 1 });
      return bound;
    });
    renderPage(`/w/platform-engineering/chat?mode=agent&project=${project.id}&thread=${thread.id}`, true);
    const user = userEvent.setup();
    await screen.findByRole("tab", { name: thread.title });
    const discussionInput = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.click(discussionInput); await user.keyboard("讨论草稿");
    await user.click(screen.getByRole("tab", { name: "主会话" }));
    const mainInput = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.click(mainInput); await user.keyboard("建立主会话");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(projectAPI.bindChatProjectMain).toHaveBeenCalledOnce());
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    await user.click(screen.getByRole("tab", { name: thread.title }));
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(discussionInput);
    expect(readInputText(discussionInput)).toBe("讨论草稿");
    expect(screen.getAllByRole("tab", { name: "主会话" })).toHaveLength(1);
  });

  it.each([false, true])("项目主会话连续输入跨快照刷新保留焦点、选区和草稿（空会话：%s）", async (empty) => {
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    const detail: ChatConversationDetail = {
      conversation: { id: "project-main", projectId: project.id, userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "项目主会话", createdAt: "", updatedAt: "" },
      messages: empty ? [] : [{ id: "existing", conversationId: "project-main", role: "user", text: "已有问题", createdAt: "" }],
      contextUsage: { usedTokens: 60000, capacityTokens: 258000, estimated: false },
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main", true);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    const user = userEvent.setup();
    await user.click(input);
    let text = "";
    for (const character of "持续输入abc123") {
      await user.keyboard(character);
      text += character;
      vi.mocked(rpc.getChatConversation).mockResolvedValue({ ...detail, contextUsage: { usedTokens: 60000 + text.length, capacityTokens: 258000, estimated: false } });
      await act(async () => { await client.invalidateQueries({ queryKey: ["chat"] }); });
      expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
      expect(document.activeElement).toBe(input);
      expect(readInputText(input)).toBe(text);
      expect(window.getSelection()?.anchorOffset).toBe(text.length);
    }
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("已就绪环境的健康时间过期只暂停执行，连续输入和焦点不被复查打断", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "健康复查", createdAt: "", updatedAt: "" }, messages: [{ id: "existing", conversationId: "chat-1", role: "user", text: "已有问题", createdAt: "" }] });
    const environment = (await rpc.listDevelopmentEnvironments())[0];
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-1", true);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    const user = userEvent.setup();
    await user.click(input);
    await user.keyboard("输入前半段");
    const staleEnvironment = { ...environment, managedServices: environment.managedServices.map(service => ({ ...service, health: { state: "healthy" as const, checkedAt: new Date(Date.now() - 46_000).toISOString() } })) };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([staleEnvironment]);
    await act(async () => { await client.invalidateQueries({ queryKey: ["personal-development-environment"] }); });
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
    expect(document.activeElement).toBe(input);
    await user.keyboard("继续输入{Enter}");
    expect(readInputText(input)).toBe("输入前半段继续输入");
    expect(screen.getByRole("button", { name: "发送给助手", hidden: true }).hasAttribute("disabled")).toBe(true);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    // 通过真实键盘让 Slate 同步全选；user.clear 会在节流的 selectionchange 前就触发删除。
    await user.keyboard("{Control>}a{/Control}{Backspace}");
    expect(readInputText(input)).toBe("");
    expect(document.activeElement).toBe(input);
    await user.keyboard("/clean");
    await user.keyboard("{Enter}");
    expect(rpc.cleanChatContext).not.toHaveBeenCalled();
    expect(readInputText(input)).toBe("/clean");
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...environment, managedServices: environment.managedServices.map(service => ({ ...service, health: { state: "healthy" as const, checkedAt: new Date().toISOString() } })) }]);
    await act(async () => { await client.invalidateQueries({ queryKey: ["personal-development-environment"] }); });
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
    expect(document.activeElement).toBe(input);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.cleanChatContext).not.toHaveBeenCalled();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...staleEnvironment, generation: environment.generation + 1 }]);
    await act(async () => { await client.invalidateQueries({ queryKey: ["personal-development-environment"] }); });
    await waitFor(() => expect(screen.queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull());
  });

  it("草稿复查显示只延续同一已就绪环境，首次检查和任何硬阻塞后均重新准入", async () => {
    const environment = (await rpc.listDevelopmentEnvironments())[0];
    const stale: DevelopmentEnvironment = { ...environment, managedServices: environment.managedServices.map(service => ({ ...service, health: { state: "healthy" as const, checkedAt: new Date(Date.now() - 46_000).toISOString() } })) };
    const cases = [
      { environment: stale, owner: "member", workspace: "other-workspace", failed: false },
      { environment: stale, owner: "other-owner", workspace: "platform-engineering", failed: false },
      { environment: { ...stale, id: "replacement" }, owner: "member", workspace: "platform-engineering", failed: false },
      { environment: { ...stale, generation: stale.generation + 1 }, owner: "member", workspace: "platform-engineering", failed: false },
      { environment: { ...stale, desiredState: "stopped" }, owner: "member", workspace: "platform-engineering", failed: false },
      { environment: { ...stale, managedServices: [] }, owner: "member", workspace: "platform-engineering", failed: false },
      { environment: { ...stale, managedServices: stale.managedServices.map(service => ({ ...service, health: { ...service.health!, state: "unhealthy" as const } })) }, owner: "member", workspace: "platform-engineering", failed: false },
      { environment: stale, owner: "member", workspace: "platform-engineering", failed: true },
    ];
    for (const hard of cases) {
      const initial = { environment: stale, owner: "member", workspace: "platform-engineering", failed: false };
      const hook = renderHook(props => useEnvironmentRechecking(props.owner, props.workspace, "cloud", agentEnvironmentState(props.environment, false, props.failed), props.environment), { initialProps: initial });
      expect(hook.result.current).toBe(false);
      hook.rerender({ ...initial, environment });
      hook.rerender(initial);
      expect(hook.result.current).toBe(true);
      hook.rerender(hard);
      expect(hook.result.current).toBe(false);
      hook.rerender(initial);
      expect(hook.result.current).toBe(false);
      hook.unmount();
    }
  });

  it("项目主会话显示当前 Context 用量与分类可视化", async () => {
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "project-main", projectId: project.id, userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "项目主会话", createdAt: "", updatedAt: "" },
      messages: [{ id: "existing", conversationId: "project-main", role: "user", text: "已有问题", createdAt: "" }],
      contextUsage: { usedTokens: 60000, capacityTokens: 258000, estimated: false, breakdownEstimated: false, breakdown: [{ category: "system_prompt", tokens: 10000 }, { category: "tool_results", tokens: 50000 }] },
    });
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main");
    await screen.findByText("已有问题");
    const trigger = screen.getByRole("button", { name: "上下文使用详情" });
    expect(trigger.textContent).toContain("23%");
    await userEvent.setup().click(trigger);
    const dialog = await screen.findByRole("dialog", { name: "上下文窗口" });
    expect(within(dialog).getByText("60,000 / 258,000 Token")).toBeTruthy();
    expect(within(dialog).getByRole("list", { name: "上下文占用明细" }).textContent).toContain("工具结果");
  });

  it("已就绪会话后台重查资源时不卸载正在输入的 Composer", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "持续输入", createdAt: "", updatedAt: "" }, messages: [{ id: "existing", conversationId: "chat-1", role: "user", text: "已有问题", createdAt: "" }] });
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-1", true);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    const user = userEvent.setup();
    await user.click(input);
    await user.keyboard("输入前半段");
    let finish!: (value: Awaited<ReturnType<typeof preparationApi.getChatConversationPreparation>>) => void;
    vi.mocked(preparationApi.getChatConversationPreparation).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
    await act(async () => { void client.invalidateQueries({ queryKey: ["chat-conversation-preparation"] }); await new Promise(resolve => setTimeout(resolve, 0)); });
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
    expect(document.activeElement).toBe(input);
    await user.keyboard("继续输入");
    expect(readInputText(input)).toBe("输入前半段继续输入");
    expect(screen.getByRole("button", { name: "发送给助手" }).hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Enter}");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(readInputText(input)).toBe("输入前半段继续输入");
    await act(async () => { finish({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] }); });
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
    expect(document.activeElement).toBe(input);
    await user.keyboard("完成");
    expect(readInputText(input)).toBe("输入前半段继续输入完成");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("已就绪空主会话资源重新准备时保持连续输入，但暂停发送", async () => {
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    const id = "chat-prepared-project-main";
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: id }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id, projectId: project.id, userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "空主会话", createdAt: "", updatedAt: "" }, messages: [] });
    const { client } = renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=${id}`, true);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    const user = userEvent.setup();
    await user.click(input);
    await user.keyboard("输入前半段");
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "preparing", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "running" }] });
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-conversation-preparation"] }); });
    expect(document.activeElement).toBe(input);
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
    await user.keyboard("继续输入{Enter}");
    expect(readInputText(input)).toBe("输入前半段继续输入");
    expect(screen.getByRole("button", { name: "发送给助手", hidden: true }).hasAttribute("disabled")).toBe(true);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] });
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-conversation-preparation"] }); });
    await waitFor(() => expect(screen.getByRole("button", { name: "发送给助手" }).hasAttribute("disabled")).toBe(false));
    expect(document.activeElement).toBe(input);
    expect(readInputText(input)).toBe("输入前半段继续输入");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("Thread 标签聊天隔离草稿、订阅与发送目标", async () => {
    const user = userEvent.setup();
    const thread = persistedThread();
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [thread], total: 1 });
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    const workspaceTask = (await rpc.listTasks("platform-engineering"))[0];
    vi.mocked(rpc.listTasks).mockResolvedValue([workspaceTask, { ...workspaceTask, taskId: "thread-task", title: "仅子会话任务" }]);
    const threadProposal = { id: "thread-task-proposal", conversationId: thread.id, workspaceId: thread.workspaceId, userId: "member", turnId: "thread-turn", kind: "task.create" as const, summary: "仅子会话任务", payload: {}, status: "applied" as const, revision: 1, createdAt: "", updatedAt: "", result: { resourceKind: "task", resourceId: "thread-task", link: "" } };
    const main: ChatConversationDetail = { conversation: { id: "project-main", projectId: project.id, userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "项目主会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_workspace, id) => id === thread.id ? { ...persistedThreadChat(thread), proposals: [threadProposal], messages: [{ id: "child-message", conversationId: thread.id, role: "assistant", text: "子 Thread 独立结果", createdAt: "" }] } : main);
    vi.mocked(rpc.getRoleAgentState).mockImplementation(async (_workspace, id) => ({ recommendations: id === thread.id ? [{ id: "thread-recommendation", conversationId: thread.id, workspaceId: thread.workspaceId, userId: "member", source: "main_agent" as const, reason: "审查当前变更", agent: roleAgentLock, status: "pending" as const, revision: 1, createdAt: "", updatedAt: "" }] : [], sessions: [], events: [] }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><WorkspaceChatDraftProvider><MemoryRouter initialEntries={["/w/platform-engineering/chat?project=project-a&conversation=project-main"]}><Routes><Route path="/w/:workspaceId/chat" element={<><WorkspaceChatPage /><LocationProbe /></>} /></Routes></MemoryRouter></WorkspaceChatDraftProvider></QueryClientProvider>);
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "保留在主会话的草稿");
    const mainSubscriptions = vi.mocked(rpc.subscribeToChat).mock.calls.filter(call => call[1] === "project-main").length;
    await openThreadFromOverview(user, thread.title);
    const panel = await screen.findByRole("tabpanel", { name: thread.title });
    await within(panel).findByRole("heading", { name: thread.title });
    const threadReply = await within(panel).findByText("子 Thread 独立结果");
    const assistantMessage = threadReply.closest('[data-message-id="message:child-message"]');
    expect(assistantMessage).toBeTruthy();
    const threadComposer = await within(panel).findByRole("textbox", { name: "描述要完成的工作" });
    // 只点击一次后连续敲键，不能用每段重新聚焦掩盖 Thread 输入失焦。
    await user.click(threadComposer);
    let threadDraft = "";
    for (const character of "持续abc") {
      await user.keyboard(character);
      threadDraft += character;
      await act(async () => { await client.invalidateQueries({ queryKey: ["chat"] }); await client.invalidateQueries({ queryKey: ["chat-project-thread"] }); });
      expect(within(panel).getByRole("textbox", { name: "描述要完成的工作" })).toBe(threadComposer);
      expect(document.activeElement).toBe(threadComposer);
      expect(readInputText(threadComposer)).toBe(threadDraft);
      expect(window.getSelection()?.anchorOffset).toBe(threadDraft.length);
    }
    vi.mocked(projectAPI.getChatProjectThread).mockRejectedValue(new ApiClientError(500, "temporary_outage", "temporary metadata outage", null));
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-project-thread"] }); });
    await waitFor(() => expect(client.getQueryState(["chat-project-thread", "platform-engineering", "cloud", "project-a", thread.id])?.status).toBe("error"));
    await within(panel).findByRole("button", { name: "重试" });
    expect(within(panel).getByRole("textbox", { name: "描述要完成的工作" })).toBe(threadComposer);
    expect(document.activeElement).toBe(threadComposer);
    expect(readInputText(threadComposer)).toBe(threadDraft);
    await user.keyboard("继续输入{Enter}");
    expect(readInputText(threadComposer)).toBe(`${threadDraft}继续输入`);
    expect(within(panel).getByRole("button", { name: "发送给助手" }).hasAttribute("disabled")).toBe(true);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-project-thread"] }); });
    await waitFor(() => expect(within(panel).queryByText("Thread 信息更新失败，已保留当前会话与草稿。请重试后再发送。")).toBeNull());
    expect(within(panel).getByRole("textbox", { name: "描述要完成的工作" })).toBe(threadComposer);
    expect(document.activeElement).toBe(threadComposer);
    expect(readInputText(threadComposer)).toBe(`${threadDraft}继续输入`);
    await user.keyboard("{Control>}a{/Control}{Backspace}");
    expect(screen.getAllByRole("textbox", { name: "描述要完成的工作" })).toEqual([threadComposer]);
    expect(readInputText(composer)).toBe("保留在主会话的草稿");
    expect(within(panel).queryByRole("tab")).toBeNull();
    expect(panel.querySelector('[data-slot="chat-header"]')).toBeNull();
    const toolbar = panel.querySelector('[data-slot="thread-toolbar"]') as HTMLElement;
    const workspaceButton = within(toolbar).getByRole("button", { name: "工作区" });
    expect(workspaceButton.getAttribute("aria-expanded")).toBe("false");
    await user.click(workspaceButton);
    await waitFor(() => expect(workspaceButton.getAttribute("aria-expanded")).toBe("true"));
    expect(await within(panel).findByRole("tab", { name: "仓库变更" })).toBeTruthy();
    await user.click(within(panel).getByRole("button", { name: "关闭会话详情" }));
    await waitFor(() => expect(workspaceButton.getAttribute("aria-expanded")).toBe("false"));
    expect(within(panel).getByRole("textbox", { name: "描述要完成的工作" })).toBe(threadComposer);
    for (const name of ["本轮 Prompt", "打开会话文件", "打开会话 Tasks", "打开本轮上下文"]) {
      expect(within(toolbar).queryByRole("button", { name })).toBeNull();
    }
    const threadCollabTrigger = within(toolbar).getByRole("button", { name: "打开 Agent 协作" });
    expect(threadCollabTrigger).toBeTruthy();
    expect(within(toolbar).getByRole("button", { name: "工作区" })).toBeTruthy();
    expect(toolbar.closest("header")?.querySelector("h3")).toBeTruthy();
    expect(within(panel).queryByText("此处只读查看；追加 Prompt 或处理审批请完整打开工作空间。")).toBeNull();
    // 顶栏协作入口可直接点击打开协作浮层并正确回焦。
    await user.click(threadCollabTrigger);
    expect(await screen.findByRole("dialog", { name: "协作" })).toBeTruthy();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(threadCollabTrigger));
    // 正文协作入口和顶部工具直接工作，不再打开信息卡。
    await user.click(within(panel).getByRole("button", { name: "查看成员并开始协作" }));
    expect(await screen.findByRole("dialog", { name: "协作" })).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: "Thread 信息" })).toBeNull();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(threadCollabTrigger));
    await user.type(threadComposer, "只发送给Thread");
    await user.click(within(panel).getByRole("button", { name: "Thread 信息" }));
    const info = screen.getByRole("dialog", { name: "Thread 信息" });
    expect(within(info).getByRole("tab", { name: "背景" })).toBeTruthy();
    expect(within(info).getByRole("tab", { name: "工作空间" })).toBeTruthy();
    for (const name of ["文件", "Diff", "交付与验收"]) expect(within(info).queryByRole("tab", { name })).toBeNull();
    for (const name of ["本轮 Prompt", "打开 Agent 协作", "打开会话 Tasks", "打开本轮上下文"]) expect(within(info).queryByRole("button", { name })).toBeNull();
    await user.keyboard("{Escape}");
    const liveTrigger = within(toolbar).getByRole("button", { name: /运行实况/ });
    await user.click(liveTrigger);
    const live = await screen.findByRole("dialog", { name: "运行实况" });
    expect(live.querySelector('[data-slot="thread-runtime-summary"]')).toBeTruthy();
    await user.click(within(live).getByRole("button", { name: /^任务/ }));
    expect(live.querySelector('[data-slot="project-thread-runtime"]')).toBeNull();
    expect(within(live).getByRole("button", { name: /仅子会话任务/ })).toBeTruthy();
    expect(within(live).queryByText("修复登录回归")).toBeNull();
    expect(liveTrigger.textContent).toContain("1");
    expect(within(live).queryByText("协作成员")).toBeNull();
    expect(within(live).queryByText("AI 任务")).toBeNull();
    await user.click(within(live).getByRole("button", { name: "Subagents" }));
    await user.click(within(live).getByRole("button", { name: "打开 Agent 协作" }));
    expect(await screen.findByRole("dialog", { name: "协作" })).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: "运行实况" })).toBeNull();
    await user.keyboard("{Escape}");
    await user.click(liveTrigger);
    await user.click(within(await screen.findByRole("dialog", { name: "运行实况" })).getByRole("button", { name: "上下文" }));
    expect(await screen.findByRole("dialog", { name: "上下文" })).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: "运行实况" })).toBeNull();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(liveTrigger));
    expect(readInputText(threadComposer)).toBe("只发送给Thread");
    expect(panel.querySelector('[data-message-id="message:child-message"]')).toBe(assistantMessage);
    expect(within(panel).getByRole("textbox", { name: "描述要完成的工作" })).toBe(threadComposer);
    expect(screen.getByTestId("location").textContent).toContain("conversation=project-main");
    expect(screen.getByTestId("location").textContent).toContain("thread=thread-a");
    expect(vi.mocked(rpc.subscribeToChat).mock.calls.filter(call => call[1] === "project-main")).toHaveLength(mainSubscriptions);
    expect(rpc.subscribeToChat).toHaveBeenCalledWith("platform-engineering", thread.id, expect.any(Number), expect.any(Function), expect.any(Function), expect.any(Function));
    vi.mocked(rpc.sendChatMessage).mockResolvedValue({ ...persistedThreadChat(thread), proposals: [threadProposal], messages: [{ id: "sent-thread", conversationId: thread.id, role: "user", text: "只发送给Thread", createdAt: "" }] });
    await user.click(within(panel).getByRole("button", { name: /^(发送给助手|开始执行)$/ }));
    await waitFor(() => expectChatSend("platform-engineering", "只发送给Thread", thread.id));
    expect(readInputText(composer)).toBe("保留在主会话的草稿");
    expect(screen.getByTestId("location").textContent).toContain("conversation=project-main");
    await user.type(threadComposer, "保留Thread未发送的草稿");
    await user.click(screen.getByRole("button", { name: `关闭 ${thread.title} 标签` }));
    expect(screen.queryByRole("tabpanel", { name: thread.title })).toBeNull();
    expect(readInputText(composer)).toBe("保留在主会话的草稿");
    expect(vi.mocked(rpc.subscribeToChat).mock.calls.filter(call => call[1] === "project-main")).toHaveLength(mainSubscriptions);
    await openThreadFromOverview(user, thread.title);
    expect(readInputText(await within(await screen.findByRole("tabpanel", { name: thread.title })).findByRole("textbox", { name: "描述要完成的工作" }))).toBe("保留Thread未发送的草稿");
    expect(readInputText(composer)).toBe("保留在主会话的草稿");
  });

  it("独立 Thread 元数据重查失败仍可输入，但不能恢复暂停队列", async () => {
    const user = userEvent.setup();
    const thread = persistedThread();
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    const turn = { ...failedTurnDetail(thread.id, "thread-user", "已有 Thread 消息", []).turns[0], status: "running" as const };
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ ...persistedThreadChat(thread), messages: [{ id: "thread-user", conversationId: thread.id, role: "user", text: "已有 Thread 消息", createdAt: "" }], turns: [turn], queue: { revision: 1, paused: true }, events: [{ cursor: 1, turnId: turn.id, sequence: 1, type: "agent.acp", data: { kind: "permission", permission: { id: "permission", title: "允许读取？", options: [{ id: "allow-once", name: "允许一次", kind: "allow_once" }] } }, occurredAt: "" }] });
    await prepareThreadProjectFixture(thread);
    const { client } = renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=${thread.id}`, true);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.click(input);
    await user.keyboard("保留草稿");
    vi.mocked(projectAPI.getChatProjectThread).mockRejectedValue(new ApiClientError(500, "temporary_outage", "temporary outage", null));
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-project-thread"] }); });
    await screen.findByText("Thread 信息更新失败，已保留当前会话与草稿。请重试后再发送。");
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
    expect(document.activeElement).toBe(input);
    await user.keyboard("继续");
    expect(readInputText(input)).toBe("保留草稿继续");
    const resume = screen.getByRole("button", { name: "继续队列" });
    expect(resume.hasAttribute("disabled")).toBe(true);
    await user.click(resume);
    expect(rpc.controlChatQueue).not.toHaveBeenCalled();
    // 持续显示权限请求供查看，但失去新鲜元信息时不能恢复工具执行。
    await user.click(screen.getByRole("button", { name: "允许一次" }));
    await screen.findByText("提交权限选择失败，请重试。");
    expect(rpc.resolveChatSessionPermission).not.toHaveBeenCalled();
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-project-thread"] }); });
    await waitFor(() => expect(resume.hasAttribute("disabled")).toBe(false));
    await user.click(resume);
    await waitFor(() => expect(rpc.controlChatQueue).toHaveBeenCalledWith(expect.objectContaining({ conversationId: thread.id, action: "resume" }), undefined));
    expect(readInputText(input)).toBe("保留草稿继续");
  });

  it("Thread 元数据故障期间拦截失败派发重试，恢复后继续使用原命令", async () => {
    const user = userEvent.setup();
    const thread = persistedThread();
    const failed = failedTurnDetail(thread.id, "failed-member", "复查变更", []);
    failed.conversation = persistedThreadChat(thread).conversation;
    failed.messages[0].recipient = { kind: "role_agent", agentAssetId: roleAgentLock.assetId, sessionId: "member-retry", displayName: "Security Reviewer" };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(failed);
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getRoleAgentState).mockResolvedValue({ recommendations: [], sessions: [{ id: "member-retry", recommendationId: "rec", conversationId: thread.id, workspaceId: thread.workspaceId, userId: "member", agent: { ...roleAgentLock, executionKind: "fusion_managed_role" }, status: "failed", revision: 1, createdAt: "", updatedAt: "" }], events: [] } as never);
    vi.mocked(rpc.dispatchRoleAgent).mockRejectedValue(new Error("response lost"));
    await prepareThreadProjectFixture(thread);
    const { client } = renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=${thread.id}`, true);
    await screen.findByRole("tabpanel", { name: thread.title });
    await waitFor(() => expect(client.getQueryState(["chat-role-agents", "platform-engineering", thread.id])?.status).toBe("success"));
    await user.click(await screen.findByRole("button", { name: "重试" }));
    const retry = await screen.findByRole("button", { name: "重新发送" });
    expect(rpc.dispatchRoleAgent).toHaveBeenCalledTimes(1);
    vi.mocked(projectAPI.getChatProjectThread).mockRejectedValue(new ApiClientError(500, "temporary_outage", "outage", null));
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-project-thread"] }); });
    await screen.findByText("Thread 信息更新失败，已保留当前会话与草稿。请重试后再发送。");
    expect(retry.hasAttribute("disabled")).toBe(true);
    await user.click(retry);
    expect(rpc.dispatchRoleAgent).toHaveBeenCalledTimes(1);
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-project-thread"] }); });
    await waitFor(() => expect(retry.hasAttribute("disabled")).toBe(false));
    await user.click(retry);
    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.dispatchRoleAgent).mock.calls[1][0]).toEqual(vi.mocked(rpc.dispatchRoleAgent).mock.calls[0][0]);
  });

  it("缓存 Thread 的旧 diff 回执与入口参数清理同轮提交时都保留", async () => {
    const thread = persistedThread();
    const project = { ...(await projectAPI.listChatProjects(thread.workspaceId)).items[0], mainConversationId: thread.parentConversationId };
    const main: ChatConversationDetail = { conversation: { ...persistedThreadChat(thread).conversation, id: thread.parentConversationId, threadId: undefined, parentConversationId: undefined }, messages: [] };
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_workspace, id) => id === thread.id ? persistedThreadChat(thread) : main);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    // 缓存命中让子 Thread 的回执和父页面的入口清理在同一轮 Effect 执行。
    client.setQueryData(["auth", "me"], await rpc.getCurrentIdentity());
    client.setQueryData(["personal-development-environment"], await rpc.listDevelopmentEnvironments());
    client.setQueryData(["chat-projects", thread.workspaceId, "cloud"], { items: [project], total: 1 });
    client.setQueryData(["chat-project-thread", thread.workspaceId, "cloud", thread.projectId, thread.id], thread);
    client.setQueryData(["chat", thread.workspaceId, thread.parentConversationId], main);
    client.setQueryData(["chat", thread.workspaceId, thread.id], persistedThreadChat(thread));
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[
      `/w/${thread.workspaceId}/chat?project=${thread.projectId}&conversation=${thread.parentConversationId}&thread=${thread.id}&threadView=diff&seed=保留入口草稿&files=artifacts`,
    ]}><Routes><Route path="/w/:workspaceId/chat" element={<><WorkspaceChatPage /><LocationProbe /></>} /></Routes></MemoryRouter></QueryClientProvider>);
    const panel = await screen.findByRole("tabpanel", { name: thread.title });
    await within(panel).findByRole("heading", { name: thread.title });
    await waitFor(() => {
      const params = new URLSearchParams(screen.getByTestId("location").textContent!.split("?")[1]);
      expect(params.get("conversation")).toBe(thread.parentConversationId);
      expect(params.get("project")).toBe(thread.projectId);
      expect(params.has("seed")).toBe(false);
      expect(params.has("files")).toBe(false);
      expect(params.get("threadView")).toBe("chat");
    });
  });

  it.each(["delivery", "files", "diff"] as const)("旧 Thread %s 链接转到对应工具，保持主会话目标", async view => {
    const thread = persistedThread();
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_workspace, id) => id === thread.id ? persistedThreadChat(thread) : {
      conversation: { ...persistedThreadChat(thread).conversation, id: "project-main", threadId: undefined, parentConversationId: undefined }, messages: [],
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    function Back() { const navigate = useNavigate(); return <button onClick={() => navigate(-1)}>浏览器返回</button>; }
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/previous", `/w/platform-engineering/chat?project=project-a&conversation=project-main&panel=threads&thread=thread-a&threadView=${view}`]} initialIndex={1}><Routes>
      <Route path="/previous" element={<h1>深链前的页面</h1>} />
      <Route path="/w/:workspaceId/chat" element={<><WorkspaceChatPage /><LocationProbe /><Back /></>} />
    </Routes></MemoryRouter></QueryClientProvider>);
    const panel = await screen.findByRole("tabpanel", { name: thread.title });
    await within(panel).findByRole("heading", { name: thread.title });
    await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("threadView=chat"));
    expect(screen.getByTestId("location").textContent).toContain("conversation=project-main");
    expect(screen.queryByRole("dialog", { name: "Thread 信息" })).toBeNull();
    if (view === "delivery") {
      const live = await screen.findByRole("dialog", { name: "运行实况" });
      expect(live.querySelector('[data-slot="thread-runtime-summary"]')).toBeTruthy();
      await userEvent.click(within(live).getByRole("button", { name: /^任务/ }));
      expect(live.querySelector('[data-slot="project-thread-runtime"]')).toBeNull();
      await userEvent.click(within(live).getByRole("button", { name: /^Changes/ }));
      expect(await within(panel).findByRole("tab", { name: "仓库变更", selected: true })).toBeTruthy();
      expect(screen.queryByRole("dialog", { name: "运行实况" })).toBeNull();
    } else if (view === "diff") {
      expect(await within(panel).findByRole("tab", { name: "仓库变更", selected: true })).toBeTruthy();
    } else {
      await waitFor(() => expect(rpc.listChatSessionFiles).toHaveBeenCalledWith("platform-engineering", thread.id, "repositories"));
      expect(await within(panel).findByRole("button", { name: "关闭会话详情" })).toBeTruthy();
    }
    await userEvent.setup().click(screen.getByRole("button", { name: "浏览器返回" }));
    expect(await screen.findByRole("heading", { name: "深链前的页面" })).toBeTruthy();
  });

  it("Thread 发送回包身份失配不能覆盖主会话缓存或丢失草稿", async () => {
    const user = userEvent.setup();
    const thread = persistedThread();
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    const main: ChatConversationDetail = { conversation: { ...persistedThreadChat(thread).conversation, id: "project-main", threadId: undefined, parentConversationId: undefined }, messages: [{ id: "main-message", conversationId: "project-main", role: "assistant", text: "主会话原始内容", createdAt: "" }] };
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_workspace, id) => id === thread.id ? persistedThreadChat(thread) : main);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue({ ...main, messages: [{ id: "bad-response", conversationId: "project-main", role: "assistant", text: "错目标回包", createdAt: "" }] });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><WorkspaceChatDraftProvider><MemoryRouter initialEntries={["/w/platform-engineering/chat?project=project-a&conversation=project-main&panel=threads&thread=thread-a"]}><Routes><Route path="/w/:workspaceId/chat" element={<WorkspaceChatPage />} /></Routes></MemoryRouter></WorkspaceChatDraftProvider></QueryClientProvider>);
    const panel = await screen.findByRole("tabpanel", { name: thread.title });
    const input = await within(panel).findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "不能丢失的指令");
    await user.click(within(panel).getByRole("button", { name: /^(发送给助手|开始执行)$/ }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    await waitFor(() => expect(readInputText(input)).toBe("不能丢失的指令"));
    expect(client.getQueryData(["chat", "platform-engineering", "project-main"])).toEqual(main);
    expect(screen.queryByText("错目标回包")).toBeNull();
  });

  it("Thread 身份失配隐藏消息和发送入口，主会话标签继续可用", async () => {
    const thread = persistedThread();
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_workspace, id) => id === thread.id
      ? { ...persistedThreadChat(thread), conversation: { ...persistedThreadChat(thread).conversation, parentConversationId: "other-main" }, messages: [{ id: "foreign", conversationId: thread.id, role: "assistant", text: "不能泄漏的跨父会话消息", createdAt: "" }] }
      : { conversation: { ...persistedThreadChat(thread).conversation, id: "project-main", threadId: undefined, parentConversationId: undefined }, messages: [] });
    renderPage("/w/platform-engineering/chat?project=project-a&conversation=project-main&panel=threads&thread=thread-a");
    const panel = await screen.findByRole("tabpanel", { name: thread.title });
    expect(await within(panel).findByText("无法载入会话")).toBeTruthy();
    expect(screen.queryByText("不能泄漏的跨父会话消息")).toBeNull();
    expect(within(panel).queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull();
    await userEvent.click(screen.getByRole("tab", { name: "主会话" }));
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBeTruthy();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("新SkyBot主会话默认Pi，显式CLI选择仍进入实际发送", async () => {
    const user = userEvent.setup();
    renderPage();
    const picker = await screen.findByRole("button", { name: "模型设置" });
    await waitFor(() => expect(picker.textContent).toContain("Pi"));
    await user.click(picker);
    expect(screen.getByRole("button", { name: "Pi" }).getAttribute("aria-pressed")).toBe("true");
    await user.click(screen.getByRole("button", { name: "Codex" }));
    await user.keyboard("{Escape}");
    expect(picker.textContent).toContain("Codex");
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "显式选择执行器");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][11]).toBe("codex");
  });

  it.each(["root", "specialist"] as const)("带员工ID的%s会话由SkyBot协调并保留已授权员工身份", async kind => {
    vi.mocked(colleagueApi.get).mockResolvedValue({ ...employeeFixture, kind });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&new=1&employeeId=employee-security-2");
    await screen.findByRole("button", { name: "移除协作员工" });
    await waitFor(() => expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Pi"));
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "检查员工入口");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][11]).toBe("pi");
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][16]).toBe(employeeFixture.id);
    expect(colleagueApi.get).toHaveBeenCalledWith({ ownerId: "member", workspaceId: "platform-engineering", employeeId: employeeFixture.id }, expect.any(AbortSignal));
  });

  it("旧员工和候选入口消费到草稿，离开资源页后用干净地址恢复且不创建或发送", async () => {
    const page = renderEntryPage("/w/platform-engineering/chat?mode=agent&new=1&employeeId=employee-security-2&agentCandidate=agent-asset-1&agentVersion=1.4.0&agentName=Security%20Reviewer&seed=初始目标");
    await screen.findByRole("button", { name: "移除协作员工" });
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/platform-engineering/chat?mode=agent&new=1"));
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("初始目标");
    expect(screen.getByText(/已选择 Security Reviewer/)).toBeTruthy();
    await page.navigate("/w/platform-engineering/tasks");
    await page.navigate("/w/platform-engineering/chat?mode=agent&new=1");
    expect(await screen.findByRole("button", { name: "移除协作员工" })).toBeTruthy();
    expect(screen.queryByRole("combobox", { name: "协作会话" })).toBeNull();
    expect(screen.getByText(/已选择 Security Reviewer/)).toBeTruthy();
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("初始目标");
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.recommendRoleAgent).not.toHaveBeenCalled();
  });

  it("旧 seed 只初始化空草稿，重复进入与后续地址变化不覆盖已有输入", async () => {
    const page = renderEntryPage("/w/platform-engineering/chat?mode=agent&new=1");
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "已经编辑的草稿");
    await page.navigate("/w/platform-engineering/chat?mode=agent&new=1&seed=旧入口正文");
    await waitFor(() => expect(screen.getByTestId("location").textContent).not.toContain("seed="));
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("已经编辑的草稿");
    await page.navigate("/w/platform-engineering/chat?mode=agent&new=1&focus=1");
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("已经编辑的草稿");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("旧 files 深链消费后清理，关闭文件面板并刷新干净地址不再打开", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "files-chat", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "文件入口", createdAt: "", updatedAt: "" }, messages: [] });
    const page = renderEntryPage("/w/platform-engineering/chat?mode=agent&conversation=files-chat&files=inputs");
    await screen.findByRole("button", { name: "关闭会话详情" });
    await waitFor(() => expect(screen.getByTestId("location").textContent).not.toContain("files="));
    await userEvent.setup().click(screen.getByRole("button", { name: "关闭会话详情" }));
    const cleanAddress = screen.getByTestId("location").textContent!;
    expect(screen.queryByRole("button", { name: "关闭会话详情" })).toBeNull();
    page.unmount();
    renderEntryPage(cleanAddress);
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(screen.queryByRole("button", { name: "关闭会话详情" })).toBeNull();
    expect(screen.getByTestId("location").textContent).not.toContain("files=");
  });

  it("已有SkyBot会话中选择员工不发送，点名发送后留在原会话并展开成员实况", async () => {
    const user = userEvent.setup();
    const existing: ChatConversationDetail = { conversation: { id: "existing-skybot", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "发布跟进", createdAt: "", updatedAt: "" }, messages: [{ id: "existing-result", conversationId: "existing-skybot", role: "assistant", text: "保留原会话交付", createdAt: "" }] };
    const acceptedTurn: ChatConversationTurn = { id: "employee-turn", conversationId: existing.conversation.id, workspaceId: "platform-engineering", userId: "member", messageId: "message-dispatch", personalMemorySnapshotId: "snapshot", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "", updatedAt: "" };
    const member = { id: "employee-member", recommendationId: "", conversationId: existing.conversation.id, workspaceId: "platform-engineering", userId: "member", agent: { ...roleAgentLock, assetId: employeeFixture.id, displayName: employeeFixture.name }, status: "working" as const, revision: 1, createdAt: "", updatedAt: "" };
    const otherMember = { ...member, id: "other-member", agent: { ...roleAgentLock, displayName: "其他成员" }, status: "ready" as const };
    let finishMemberRefresh!: (value: RoleAgentConversationState) => void;
    const memberRefresh = new Promise<RoleAgentConversationState>(resolve => { finishMemberRefresh = resolve; });
    vi.mocked(rpc.dispatchRoleAgent).mockImplementation(async () => {
      vi.mocked(rpc.getRoleAgentState).mockReturnValue(memberRefresh);
      return { session: member, invocation: { invocationId: "employee-invocation", sessionId: member.id, status: "queued" }, acceptance: { message: { id: acceptedTurn.messageId, conversationId: existing.conversation.id, role: "user", text: "已有会话草稿", createdAt: "" }, turn: acceptedTurn, events: [] } };
    });
    vi.mocked(listEmployeeCandidates).mockResolvedValue([employeeFixture]);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(existing);
    const { client } = renderEntryPage("/w/platform-engineering/chat?mode=agent&conversation=existing-skybot");
    await screen.findByText("保留原会话交付");
    const input = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "已有会话草稿 @员工");
    await screen.findByRole("option", { name: /员工/ });
    const listCalls = vi.mocked(rpc.listChatConversations).mock.calls.length;
    await user.keyboard("{Enter}");
    await screen.findByText("@员工", { selector: '[data-slot="prompt-mention"]' });
    expect(readInputText(input)).toBe("已有会话草稿 @员工 ");
    expect(screen.getByTestId("location").textContent).toBe("/w/platform-engineering/chat?mode=agent&conversation=existing-skybot");
    expect(screen.queryByRole("combobox", { name: "协作会话" })).toBeNull();
    expect(rpc.listChatConversations).toHaveBeenCalledTimes(listCalls);
    expect(screen.getByText("保留原会话交付")).toBeTruthy();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.recommendRoleAgent).not.toHaveBeenCalled();
    expect(rpc.decideRoleAgent).not.toHaveBeenCalled();
    const memberKey = ["chat-role-agents", "platform-engineering", existing.conversation.id];
    await act(async () => { client.setQueryData<RoleAgentConversationState>(memberKey, { recommendations: [], sessions: [{ ...member, revision: 0, status: "ready" }, otherMember], events: [] }); });
    await user.click(screen.getByRole("button", { name: "发送给 员工" }));
    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledOnce());
    expect(rpc.dispatchRoleAgent).toHaveBeenCalledWith(expect.objectContaining({ conversationId: "existing-skybot", employeeId: employeeFixture.id, instruction: "已有会话草稿 @员工" }));
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(await screen.findByText("@员工", { selector: '[data-slot="prompt-mention"]' })).toBeTruthy();
    expect(screen.getByRole("button", { name: "切回 SkyBot" })).toBeTruthy();
    const live = within(await screen.findByRole("dialog", { name: "运行实况" }));
    expect(within(live.getByRole("region", { name: "协作成员" })).getByText(employeeFixture.name)).toBeTruthy();
    expect(client.getQueryData<RoleAgentConversationState>(memberKey)?.sessions).toEqual([otherMember, member]);
    await act(async () => { finishMemberRefresh({ recommendations: [], sessions: [otherMember, member], events: [] }); });
    expect(screen.getByTestId("location").textContent).toBe("/w/platform-engineering/chat?mode=agent&conversation=existing-skybot");
    expect(screen.getByText("保留原会话交付")).toBeTruthy();
  });

  it.each(["mode=agent&new=1", "mode=agent&conversation=existing"])("移除员工保留当前会话与正文，新会话还保留其他候选草稿（%s）", async query => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "existing", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "已有会话", createdAt: "", updatedAt: "" }, messages: [] });
    const candidate = query.includes("new=1") ? "&agentCandidate=agent-asset-1&agentName=Security%20Reviewer" : "";
    renderEntryPage(`/w/platform-engineering/chat?${query}&employeeId=employee-security-2${candidate}`);
    await screen.findByRole("button", { name: "移除协作员工" });
    expect(screen.queryByRole("combobox", { name: "协作会话" })).toBeNull();
    await waitFor(() => expect(screen.getByTestId("location").textContent).not.toContain("employeeId="));
    const address = screen.getByTestId("location").textContent;
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "尚未发送的目标");
    await user.click(screen.getByRole("button", { name: "移除协作员工" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "移除协作员工" })).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "描述要完成的工作" }));
    expect(screen.getByTestId("location").textContent).toBe(address);
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("尚未发送的目标");
    if (query.includes("new=1")) expect(screen.getByText(/已选择 Security Reviewer/)).toBeTruthy();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.recommendRoleAgent).not.toHaveBeenCalled();
  });

  it.each(["message=source-result", "turn=source-turn"])("员工来源深链进入真实会话并聚焦相关消息（%s）", async query => {
    const detail: ChatConversationDetail = { conversation: { id: "source-chat", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "来源会话", createdAt: "", updatedAt: "" }, messages: [{ id: "source-request", conversationId: "source-chat", role: "user", text: "原始任务", createdAt: "" }, { id: "source-result", conversationId: "source-chat", turnId: "source-turn", role: "assistant", text: "对应交付消息", createdAt: "" }], turns: [{ id: "source-turn", conversationId: "source-chat", messageId: "source-request", status: "succeeded" } as ChatConversationTurn] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const view = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=source-chat&${query}`);
    await screen.findByText("已定位到来源消息");
    const target = view.container.querySelector('[data-chat-message-id="source-result"]');
    expect(target?.getAttribute("aria-current")).toBe("location");
    await waitFor(() => expect(document.activeElement).toBe(target));
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("来源消息失效时保留真实会话但不高亮其他消息", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "source-chat", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "来源会话", createdAt: "", updatedAt: "" }, messages: [{ id: "unrelated", conversationId: "source-chat", role: "assistant", text: "其他消息", createdAt: "" }] });
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=source-chat&message=missing");
    await screen.findByText("来源消息当前不可用，未定位到其他消息。");
    expect(await screen.findByText("其他消息")).toBeTruthy();
    expect(view.container.querySelector('[aria-current="location"]')).toBeNull();
  });

  it("员工身份加载与失败均保留草稿且不发送，重试成功后才允许用户发送", async () => {
    let rejectEmployee!: (error: Error) => void;
    vi.mocked(colleagueApi.get).mockReturnValueOnce(new Promise((_, reject) => { rejectEmployee = reject; }));
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&new=1&employeeId=employee-security-2");
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "身份未确认的草稿");
    const submit = screen.getByRole("button", { name: "开始执行" });
    expect(submit.hasAttribute("disabled")).toBe(true);
    fireEvent.submit(input.closest("form")!);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await act(async () => rejectEmployee(new Error("employee unavailable")));
    expect(await screen.findByText("无法确认员工身份，请重试；草稿已保留")).toBeTruthy();
    expect(submit.hasAttribute("disabled")).toBe(true);
    expect(readInputText(input)).toBe("身份未确认的草稿");
    fireEvent.submit(input.closest("form")!);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    vi.mocked(colleagueApi.get).mockResolvedValue({ ...employeeFixture, kind: "root" });
    await user.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "开始执行" }).hasAttribute("disabled")).toBe(false));
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("身份未确认的草稿");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][11]).toBe("pi");
  });

  it("Thread首次聊天沿用独立选择的模型，不使用主会话或目录默认模型", async () => {
    const user = userEvent.setup();
    const thread = { ...persistedThread(), runtimeId: "claude" as const, modelRef: { gatewayId: "gateway", model: "model-b" } };
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ ...persistedThreadChat(thread), conversation: { ...persistedThreadChat(thread).conversation, runtimeId: "claude" } });
    await prepareThreadProjectFixture(thread);
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=thread-a");
    const panel = within(await screen.findByRole("tabpanel", { name: thread.title }));
    const picker = await panel.findByRole("button", { name: "模型设置" });
    await waitFor(() => {
      expect(picker.textContent).toContain("Claude");
      expect(picker.textContent).toContain("模型 B");
    });
    expect(screen.queryByRole("combobox", { name: "选择 Agent 运行时" })).toBeNull();
    await user.click(picker);
    expect((await screen.findByLabelText("已冻结运行时")).textContent).toContain("会话开始后不可更换");
    expect(screen.getByRole("button", { name: "Claude" })).toHaveProperty("disabled", true);
    await user.keyboard("{Escape}");
  });

  it("已清理Thread保留历史与工作空间入口，不渲染发送控件", async () => {
    const thread = persistedThread("cleaned");
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(persistedThreadChat(thread));
    await prepareThreadProjectFixture(thread);
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=thread-a");
    await screen.findByRole("tab", { name: thread.title });
    expect(screen.getByRole("tab", { name: "主会话" })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Thread 信息" }));
    expect(screen.getByRole("button", { name: "完整打开工作空间" })).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    expect(await screen.findByText("该 Thread 已停止执行。工作空间保留只读快照，不能继续发送。")).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it.each(["打开 Agent 协作", "打开会话 Tasks"])("工作空间聊天的%s返回完整面板并保留草稿，不显示重复会话标题", async action => {
    const runtimes = await rpc.listAgentRuntimeCatalog("platform-engineering");
    vi.mocked(rpc.listAgentRuntimeCatalog).mockResolvedValue(runtimes.map(runtime => ({ ...runtime, displayName: `目录中的 ${runtime.runtimeId}` })));
    const thread = persistedThread();
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(persistedThreadChat(thread));
    const user = userEvent.setup();
    await prepareThreadProjectFixture(thread);
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=thread-a&workspace=1");
    await user.click(await screen.findByRole("button", { name: "显示 Thread 聊天" }));
    const panel = within(await screen.findByRole("tabpanel", { name: thread.title }));
    expect(panel.queryByLabelText("当前会话位置")).toBeNull();
    expect(screen.queryByRole("button", { name: "返回主会话" })).toBeNull();
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "保留工作空间草稿");
    await user.click(screen.getByRole("button", { name: /运行实况/ }));
    const live = await screen.findByRole("dialog", { name: "运行实况" });
    if (action === "打开 Agent 协作") {
      await user.click(within(live).getByRole("button", { name: "Subagents" }));
      await user.click(within(live).getByRole("button", { name: "打开 Agent 协作" }));
      expect(await screen.findByRole("dialog", { name: "协作" })).toBeTruthy();
      expect(await screen.findByText("SkyBot · 目录中的 codex")).toBeTruthy();
    } else {
      await user.click(within(live).getByRole("button", { name: /^任务/ }));
      expect(screen.getByRole("dialog", { name: "运行实况" })).toBe(live);
    }
    expect(panel.queryByLabelText("当前会话位置")).toBeNull();
    expect(panel.getByRole("textbox", { name: "描述要完成的工作" }).textContent).toContain("保留工作空间草稿");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("工作空间聊天的成员推荐打开确认面板并保留草稿，不自动确认", async () => {
    const thread = persistedThread();
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(persistedThreadChat(thread));
    vi.mocked(rpc.getRoleAgentState).mockResolvedValue({ recommendations: [{ id: "thread-recommendation", conversationId: thread.id, workspaceId: thread.workspaceId, userId: "member", source: "main_agent", reason: "审查当前变更", agent: roleAgentLock, status: "pending", revision: 1, createdAt: "", updatedAt: "" }], sessions: [], events: [] });
    const user = userEvent.setup();
    await prepareThreadProjectFixture(thread);
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=thread-a&workspace=1");
    await user.click(await screen.findByRole("button", { name: "显示 Thread 聊天" }));
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "成员确认前的草稿");
    await user.click(await screen.findByRole("button", { name: "查看成员并开始协作" }));
    expect(await screen.findByRole("region", { name: "Agent 协作" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "确认 1 位成员并开始协作" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "显示 Thread 聊天" })).toBeNull();
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" }).textContent).toContain("成员确认前的草稿");
    expect(rpc.decideRoleAgent).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("工作空间聊天的任务卡打开对应任务面板并保留草稿", async () => {
    const thread = persistedThread();
    const detail = persistedThreadChat(thread);
    detail.messages = [{ id: "thread-task-message", conversationId: thread.id, role: "assistant", turnId: "thread-task-turn", text: "任务已创建", createdAt: "2026-10-16T00:00:00Z" }];
    detail.proposals = [{ id: "thread-task-proposal", conversationId: thread.id, turnId: "thread-task-turn", workspaceId: thread.workspaceId, userId: "member", kind: "task.create", summary: "修复登录回归", payload: {}, status: "applied", revision: 2, result: { resourceKind: "task", resourceId: "task-live", link: "/w/platform-engineering/tasks/task-live" }, createdAt: "2026-10-16T00:00:00Z", updatedAt: "2026-10-16T00:00:01Z" }];
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const user = userEvent.setup();
    await prepareThreadProjectFixture(thread);
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=thread-a&workspace=1");
    await user.click(await screen.findByRole("button", { name: "显示 Thread 聊天" }));
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "任务卡操作前的草稿");
    await user.click(await screen.findByRole("button", { name: /修复登录回归/ }));
    expect(await screen.findByRole("heading", { name: "当前会话 Tasks" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "显示 Thread 聊天" })).toBeNull();
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" }).textContent).toContain("任务卡操作前的草稿");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("Thread元数据失败暂停发送，显式重试后恢复成熟聊天", async () => {
    const thread = persistedThread();
    vi.mocked(projectAPI.getChatProjectThread).mockRejectedValueOnce(new Error("unavailable")).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(persistedThreadChat(thread));
    const user = userEvent.setup();
    await prepareThreadProjectFixture(thread);
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=thread-a");
    await screen.findByText("无法读取 Thread，已暂停发送。");
    expect(screen.queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByRole("textbox", { name: "描述要完成的工作" })).toBeTruthy();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });
  it("六轮会话刷新和切换会话后只保留一个本轮指令入口与弹窗", async () => {
    const user = userEvent.setup();
    const consoleError = vi.spyOn(console, "error");
    try {
      const detailFor = (id: string, title: string): ChatConversationDetail => ({
        conversation: { id, userId: "member", workspaceId: "platform-engineering", type: "agent_session", title, createdAt: "2026-10-03T00:00:00Z", updatedAt: "2026-10-03T00:00:00Z" },
        messages: [],
        turns: Array.from({ length: 6 }, (_, index) => ({ id: `${id}-turn-${index + 1}`, conversationId: id, workspaceId: "platform-engineering", userId: "member", messageId: `${id}-message-${index + 1}`, status: "succeeded", revision: 1, nextEventSequence: 1, createdAt: `2026-10-03T00:00:0${index}Z`, updatedAt: `2026-10-03T00:00:0${index}Z` } as ChatConversationTurn)),
      });
      const first = detailFor("instructions-a", "第一段会话");
      const second = detailFor("instructions-b", "第二段会话");
      vi.mocked(rpc.getChatConversation).mockImplementation(async (_workspaceId, conversationId) => conversationId === first.conversation.id ? first : second);
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      let navigate: ReturnType<typeof useNavigate>;
      function ChatRoute() { navigate = useNavigate(); return <WorkspaceChatPage />; }
      render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&conversation=instructions-a"]}><Routes><Route path="/w/:workspaceId/chat" element={<ChatRoute />} /></Routes></MemoryRouter></QueryClientProvider>);
      await screen.findByText("Agent 会话 · 第一段会话");
      for (let revision = 2; revision <= 4; revision++) {
        await act(async () => { client.setQueryData(["chat", "platform-engineering", first.conversation.id], { ...first, turns: first.turns!.map((turn) => ({ ...turn, revision })) }); });
        expect(screen.queryByRole("button", { name: "本轮 Prompt" })).toBeNull();
        expect(screen.getAllByRole("button", { name: "会话更多操作" })).toHaveLength(1);
      }
      for (const detail of [second, first, second, first]) {
        await act(async () => { navigate!(`/w/platform-engineering/chat?mode=agent&conversation=${detail.conversation.id}`); });
        await screen.findByText(`Agent 会话 · ${detail.conversation.title}`);
        expect(screen.queryByRole("button", { name: "本轮 Prompt" })).toBeNull();
        const trigger = screen.getByRole("button", { name: "会话更多操作" });
        await user.click(trigger);
        expect(screen.getByRole("menuitem", { name: "任务" })).toBeTruthy();
        expect(screen.queryByRole("menuitem", { name: "协作" })).toBeNull();
        expect(screen.queryByRole("menuitem", { name: "文件" })).toBeNull();
        await user.keyboard("{Escape}");
        await waitFor(() => expect(document.activeElement).toBe(trigger));
      }
      expect(consoleError.mock.calls.flat().join(" ")).not.toContain("same key");
    } finally { consoleError.mockRestore(); }
  });

  it("新用户直接进入输入区，不提前建环境；展开自定义云电脑规格可主动创建且不自动发消息", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
    renderPage();
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(rpc.createDevelopmentEnvironment).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "自定义云电脑规格…" }));
    await screen.findByRole("heading", { name: "启用你的 SkyBot" });
    await waitFor(() => expect(screen.getByRole("button", { name: "启用 SkyBot" }).hasAttribute("disabled")).toBe(false));
    await user.click(screen.getByRole("button", { name: "启用 SkyBot" }));
    await waitFor(() => expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledTimes(1));
    expect(vi.mocked(rpc.createDevelopmentEnvironment).mock.calls[0][0]).toMatchObject({ name: "我的云电脑", imageTemplateId: "ubuntu-24.04", size: "standard", idleTimeoutMinutes: 60, actionId: expect.stringMatching(/^onboarding-/) });
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("启用你的 SkyBot 页和修改配置弹窗展示规格上限而非请求量", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
    vi.mocked(rpc.getSandboxRuntimeOptions).mockResolvedValue({
      revision: 1,
      development: {
        images: [{ id: "ubuntu-24.04", name: "Ubuntu 24.04", operatingSystem: "linux", image: "registry.example/dev@sha256:test" }],
        sizes: [{ id: "standard", name: "标准型", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 4000, memoryLimitMiB: 16384 }],
        defaultImageId: "ubuntu-24.04",
        defaultSizeId: "standard",
      },
      workflow: { image: "registry.example/workflow@sha256:test", resources: { id: "workflow", name: "Workflow", cpuRequestMillis: 500, memoryRequestMiB: 512, cpuLimitMillis: 1000, memoryLimitMiB: 1024 }, maxRetentionSeconds: 3600 },
      serverless: { image: "registry.example/serverless@sha256:test", sizes: [], defaultSizeId: "", maxRetentionSeconds: 3600 },
      updatedAt: "2026-08-23T00:00:00Z",
    });
    renderPage();
    await user.click(await screen.findByRole("button", { name: "自定义云电脑规格…" }));
    await screen.findByRole("heading", { name: "启用你的 SkyBot" });
    expect(await screen.findByText(/Ubuntu 24\.04 · 4 核 \/ 16 GiB · 50 GiB 存储/)).toBeTruthy();
    expect(screen.queryByText(/2 核 \/ 4 GiB/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "修改配置" }));
    const sizeSelect = await screen.findByRole("combobox", { name: "运行规格" });
    await waitFor(() => expect(sizeSelect.hasAttribute("disabled")).toBe(false));
    await user.click(sizeSelect);
    expect(await screen.findByRole("option", { name: "标准型 · 4 vCPU / 16 GiB" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /2 vCPU \/ 4 GiB/ })).toBeNull();
  });

  it("启用你的 SkyBot 页和修改配置弹窗展示平台默认磁盘容量", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
    vi.mocked(rpc.getSandboxRuntimeOptions).mockResolvedValue({
      revision: 1,
      development: {
        images: [{ id: "ubuntu-24.04", name: "Ubuntu 24.04", operatingSystem: "linux", image: "registry.example/dev@sha256:test" }],
        sizes: [{ id: "standard", name: "标准型", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 4000, memoryLimitMiB: 16384 }],
        defaultImageId: "ubuntu-24.04",
        defaultSizeId: "standard",
        disks: [{ id: "disk-100", name: "大盘", capacityGiB: 100 }],
        defaultDiskId: "disk-100",
      },
      workflow: { image: "registry.example/workflow@sha256:test", resources: { id: "workflow", name: "Workflow", cpuRequestMillis: 500, memoryRequestMiB: 512, cpuLimitMillis: 1000, memoryLimitMiB: 1024 }, maxRetentionSeconds: 3600 },
      serverless: { image: "registry.example/serverless@sha256:test", sizes: [], defaultSizeId: "", maxRetentionSeconds: 3600 },
      updatedAt: "2026-08-23T00:00:00Z",
    });
    renderPage();
    await user.click(await screen.findByRole("button", { name: "自定义云电脑规格…" }));
    await screen.findByRole("heading", { name: "启用你的 SkyBot" });
    expect(await screen.findByText(/Ubuntu 24\.04 · 4 核 \/ 16 GiB · 100 GiB 存储/)).toBeTruthy();
    expect(screen.queryByText(/50 GiB 存储/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "修改配置" }));
    expect(await screen.findByText("100 GiB 持久卷")).toBeTruthy();
    expect(screen.queryByText("50 GiB 持久卷")).toBeNull();
  });

  it("已有环境摘要优先展示规格上限并在缺省时回退请求量", async () => {
    const [base] = await rpc.listDevelopmentEnvironments();
    const failed = { ...base, status: "failed" as const, desiredState: "running" as const, ready: false, cpuMillis: 2000, memoryMiB: 4096 };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...failed, cpuLimitMillis: 4000, memoryLimitMiB: 16384 }]);
    const first = renderPage();
    expect(await screen.findByText(/frontend-lab · 4 核 \/ 16 GiB · 50 GiB 存储/)).toBeTruthy();
    expect(screen.queryByText(/2 核 \/ 4 GiB/)).toBeNull();
    first.unmount();

    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([failed]);
    renderPage();
    expect(await screen.findByText(/frontend-lab · 2 核 \/ 4 GiB · 50 GiB 存储/)).toBeTruthy();
  });

  it("旧初始化草稿的 SSH 字段不会进入创建请求或再次保存", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
    const config = { name: "旧开发机草稿", imageTemplateId: "ubuntu-24.04", size: "standard", idleTimeoutMinutes: 60, sshPublicKeyId: "legacy-key" };
    sessionStorage.setItem("fusion:agent-setup:member", JSON.stringify({ config, intent: { actionId: "onboarding-00000000-0000-4000-8000-000000000001", config } }));
    renderPage();
    await user.click(await screen.findByRole("button", { name: "自定义云电脑规格…" }));
    await screen.findByText("旧开发机草稿");
    await user.click(await screen.findByRole("button", { name: "重试准备" }));
    await waitFor(() => expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledTimes(1));
    expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledWith({ name: "旧开发机草稿", imageTemplateId: "ubuntu-24.04", size: "standard", idleTimeoutMinutes: 60, actionId: "onboarding-00000000-0000-4000-8000-000000000001" });
    expect(sessionStorage.getItem("fusion:agent-setup:member")).not.toContain("sshPublicKeyId");
  });

  it("应用配置只存草稿，重载保留，自定义参数随启用提交", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
    const view = renderPage();
    await user.click(await screen.findByRole("button", { name: "自定义云电脑规格…" }));
    await user.click(await screen.findByRole("button", { name: "修改配置" }));
    await clearInput(user, screen.getByRole("textbox", { name: "环境名称" }));
    await user.type(screen.getByRole("textbox", { name: "环境名称" }), "自定义实验室");
    await user.click(screen.getByRole("button", { name: "应用配置" }));
    expect(rpc.createDevelopmentEnvironment).not.toHaveBeenCalled();
    view.unmount();
    renderPage();
    await user.click(await screen.findByRole("button", { name: "自定义云电脑规格…" }));
    await screen.findByText("自定义实验室");
    await waitFor(() => expect(screen.getByRole("button", { name: "启用 SkyBot" }).hasAttribute("disabled")).toBe(false));
    await user.click(screen.getByRole("button", { name: "启用 SkyBot" }));
    await waitFor(() => expect(rpc.createDevelopmentEnvironment).toHaveBeenCalled());
    expect(vi.mocked(rpc.createDevelopmentEnvironment).mock.calls[0][0].name).toBe("自定义实验室");
  });

  it("网络失败后刷新重试复用action和参数，明确配置错误允许修改", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
    vi.mocked(rpc.createDevelopmentEnvironment).mockRejectedValueOnce(new Error("offline")).mockRejectedValueOnce(Object.assign(new Error("invalid"), { status: 400 }));
    const view = renderPage();
    await user.click(await screen.findByRole("button", { name: "自定义云电脑规格…" }));
    await screen.findByRole("heading", { name: "启用你的 SkyBot" });
    await waitFor(() => expect(screen.getByRole("button", { name: "启用 SkyBot" }).hasAttribute("disabled")).toBe(false));
    await user.click(screen.getByRole("button", { name: "启用 SkyBot" }));
    await screen.findByRole("alert");
    const first = vi.mocked(rpc.createDevelopmentEnvironment).mock.calls[0][0];
    view.unmount();
    renderPage();
    await user.click(await screen.findByRole("button", { name: "自定义云电脑规格…" }));
    await user.click(await screen.findByRole("button", { name: "重试准备" }));
    await waitFor(() => expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.createDevelopmentEnvironment).mock.calls[1][0]).toEqual(first);
    await screen.findByText(/所选配置已不可用或不符合平台要求/);
    expect(screen.getByRole("button", { name: "修改配置" }).hasAttribute("disabled")).toBe(false);
  });

  it("另一标签页已创建时回读复用，健康后原地进入composer且不自动发送", async () => {
    const user = userEvent.setup();
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
    renderPage();
    await user.click(await screen.findByRole("button", { name: "自定义云电脑规格…" }));
    await screen.findByRole("heading", { name: "启用你的 SkyBot" });
    await waitFor(() => expect(screen.getByRole("button", { name: "启用 SkyBot" }).hasAttribute("disabled")).toBe(false));
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([ready]);
    await user.click(screen.getByRole("button", { name: "启用 SkyBot" }));
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(rpc.createDevelopmentEnvironment).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(screen.queryByRole("heading", { name: "启用你的 SkyBot" })).toBeNull();
    expect(composer).toBeTruthy();
  });

  it("创建已成功但响应丢失时回读恢复，不重复提交", async () => {
    const user = userEvent.setup();
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
    vi.mocked(rpc.createDevelopmentEnvironment).mockImplementationOnce(async () => {
      vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([ready]);
      throw new Error("response lost");
    });
    renderPage();
    await user.click(await screen.findByRole("button", { name: "自定义云电脑规格…" }));
    await screen.findByRole("heading", { name: "启用你的 SkyBot" });
    await waitFor(() => expect(screen.getByRole("button", { name: "启用 SkyBot" }).hasAttribute("disabled")).toBe(false));
    await user.click(screen.getByRole("button", { name: "启用 SkyBot" }));
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await waitFor(() => expect(screen.queryByRole("heading", { name: "启用你的 SkyBot" })).toBeNull());
    expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledTimes(1);
    expect(JSON.parse(sessionStorage.getItem("fusion:agent-setup:member")!).intent).toBeUndefined();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("环境已运行但模型目录为空时保留输入区与运行时选择，不重新创建", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listChatModels).mockResolvedValue({ models: [] });
    renderPage();
    await screen.findByText("当前运行时没有可用模型，请选择其他运行时或重试。");
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBeTruthy();
    const picker = screen.getByRole("button", { name: "模型设置" });
    expect(picker).toHaveProperty("disabled", false);
    await user.click(picker);
    expect(screen.getByRole("group", { name: "选择 Agent 运行时" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Claude" })).toHaveProperty("disabled", false);
    expect(rpc.createDevelopmentEnvironment).not.toHaveBeenCalled();
  });

  it("切换运行时直接复用完整快照，整体刷新失败保留模型与草稿并能重试", async () => {
    const user = userEvent.setup();
    renderPage();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "切换时保留这份草稿");
    const picker = screen.getByRole("button", { name: "模型设置" });
    await waitFor(() => expect(picker.textContent).toContain("模型 A"));
    expect(picker.textContent).toContain("Pi");
    expect(picker.querySelector("[data-slot=runtime-icon]")).toBeTruthy();
    const loaded = vi.mocked(rpc.readNativeConfiguration).mock.calls.length;
    await user.click(picker);
    const claude = await screen.findByRole("button", { name: "Claude" });
    expect(claude.querySelector('[data-brand="claude"]')).toBeTruthy();
    await user.click(claude);
    expect(rpc.readNativeConfiguration).toHaveBeenCalledTimes(loaded);
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
    expect(readInputText(input)).toBe("切换时保留这份草稿");
    expect(picker).toHaveProperty("disabled", false);
    let fail!: (error: Error) => void;
    vi.mocked(rpc.readNativeConfiguration).mockReturnValueOnce(new Promise((_resolve, reject) => { fail = reject; }));
    await user.click(screen.getByRole("button", { name: "刷新配置" }));
    expect(screen.getByRole("button", { name: "正在刷新配置…" })).toHaveProperty("disabled", true);
    await act(async () => fail(new Error("configuration unavailable")));
    await screen.findByText("配置读取失败，已保留原配置，请点击“刷新配置”重试。");
    expect(screen.getByRole("radio", { name: /^模型 A/ })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "启用你的 SkyBot" })).toBeNull();
    expect(rpc.createDevelopmentEnvironment).not.toHaveBeenCalled();
    expect(rpc.startDevelopmentEnvironment).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "刷新配置" }));
    await waitFor(() => expect(screen.queryByText("配置读取失败，已保留原配置，请点击“刷新配置”重试。")).toBeNull());
    await user.keyboard("{Escape}");
    expect(readInputText(input)).toBe("切换时保留这份草稿");
  });

  it("输入区选择项目进入固定主会话，返回 Quick Chat 恢复独立草稿", async () => {
    const user = userEvent.setup();
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "existing-main" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "existing-main", userId: "member", workspaceId: "platform-engineering", projectId: project.id, runtimeId: "pi", type: "agent_session", title: "项目固定主会话", createdAt: "", updatedAt: "" }, messages: [] });
    const view = renderEntryPage("/w/platform-engineering/chat?mode=agent&new=1");
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "Quick Chat 独立草稿");
    await user.click(await screen.findByRole("combobox", { name: "选择项目" }));
    await user.click(await screen.findByRole("option", { name: "Project A" }));
    await waitFor(() => expect(rpc.getChatConversation).toHaveBeenCalledWith("platform-engineering", "existing-main", { kind: "cloud" }, { limit: 50 }, expect.any(AbortSignal)));
    await waitFor(() => expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBeTruthy());
    expect(screen.queryByRole("combobox", { name: "选择项目" })).toBeNull();
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("");
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    await view.navigate("/w/platform-engineering/chat?mode=agent&new=1");
    await screen.findByRole("combobox", { name: "选择项目" });
    await waitFor(() => expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("Quick Chat 独立草稿"));
  });

  it.each(["pending", "loaded", "failed"] as const)("已有 Quick Chat 在详情%s时不显示项目选择，新建会话恢复选择", async state => {
    const detail: ChatConversationDetail = { conversation: { id: "existing-quick", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "已有 Quick Chat", createdAt: "", updatedAt: "" }, messages: [] };
    if (state === "pending") vi.mocked(rpc.getChatConversation).mockImplementation(() => new Promise(() => {}));
    else if (state === "failed") vi.mocked(rpc.getChatConversation).mockRejectedValue(new Error("offline"));
    else vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const view = renderEntryPage("/w/platform-engineering/chat?mode=agent&conversation=existing-quick");
    await waitFor(() => expect(rpc.getChatConversation).toHaveBeenCalledWith("platform-engineering", "existing-quick", { kind: "cloud" }, { limit: 50 }, expect.any(AbortSignal)));
    expect(screen.queryByRole("combobox", { name: "选择项目" })).toBeNull();
    expect(view.container.querySelector('[data-slot="composer-project-picker"]')).toBeNull();
    await view.navigate("/w/platform-engineering/chat?mode=agent&new=1");
    expect(await screen.findByRole("combobox", { name: "选择项目" })).toBeTruthy();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it.each([0, 2])("Quick Chat 关联 %i 个仓库，经真实准备流程后提交首条消息", async count => {
    const user = userEvent.setup();
    vi.mocked(rpc.listGitConnectors).mockResolvedValue([{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.test", apiBaseUrl: "https://api.github.test", enabled: true, revision: 1 }]);
    vi.mocked(rpc.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }]);
    vi.mocked(rpc.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
    vi.mocked(rpc.listGitRepositories).mockResolvedValue(["Frontend", "backend"].map(name => ({ connectorId: "github", provider: "github" as const, fullName: `Owner/${name}`, cloneUrl: `https://github.test/Owner/${name}.git`, webUrl: `https://github.test/Owner/${name}`, defaultBranch: "main", private: true })));
    renderPage();
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "检查关联的工作范围");
    if (count) {
      await user.click(screen.getByRole("button", { name: "关联代码仓库" }));
      await user.click(await screen.findByRole("checkbox", { name: /Owner\/Frontend/ }));
      await user.click(screen.getByRole("checkbox", { name: /Owner\/backend/ }));
      await user.keyboard("{Escape}");
    }
    await waitFor(() => expect(screen.getByRole("button", { name: "开始执行" })).toHaveProperty("disabled", false));
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    await waitFor(() => expect(screen.queryByRole("combobox", { name: "选择项目" })).toBeNull());
    const prepared = vi.mocked(rpc.prepareChatConversation).mock.calls[0];
    expect(prepared[3]).toBeUndefined();
    expect(prepared[5] ?? []).toEqual(count ? ["Frontend", "backend"].map(name => ({ connectorId: "github", repositoryUrl: `https://github.test/Owner/${name}.git` })) : []);
    expect(preparationApi.getChatConversationPreparation).toHaveBeenCalledWith("platform-engineering", "project-main", "cloud", expect.any(AbortSignal));
    expect(rpc.startChatSessionRepositoryClone).not.toHaveBeenCalled();
  });

  it("环境未知阻断创建，已停止与缺失环境可无感直连发消息且不触发预准备", async () => {
    const user = userEvent.setup();
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockRejectedValue(new Error("offline"));
    const view = renderPage();
    await screen.findByRole("heading", { name: "暂时无法确认云电脑状态" });
    expect(screen.queryByRole("button", { name: "启用 SkyBot" })).toBeNull();
    view.unmount();

    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...ready, ready: false, status: "stopped", desiredState: "stopped" }]);
    vi.mocked(rpc.prepareChatConversation).mockClear();
    vi.mocked(rpc.startDevelopmentEnvironment).mockClear();
    vi.mocked(rpc.sendChatMessage).mockResolvedValueOnce({
      conversation: { id: "chat-wake-1", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "冷态提问", createdAt: "2026-09-24T00:00:00Z", updatedAt: "2026-09-24T00:00:00Z" },
      messages: [{ id: "m-wake-1", conversationId: "chat-wake-1", role: "user", text: "直接帮我分析日志", createdAt: "2026-09-24T00:00:00Z" }],
      turns: [{ id: "turn-wake-1", conversationId: "chat-wake-1", workspaceId: "platform-engineering", userId: "member", messageId: "m-wake-1", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha256:wake", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-09-24T00:00:00Z", updatedAt: "2026-09-24T00:00:00Z" }],
    });
    renderPage("/w/platform-engineering/chat?mode=agent&new=1");
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "直接帮我分析日志");
    await new Promise((resolve) => setTimeout(resolve, 350));
    expect(rpc.startDevelopmentEnvironment).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "云端工作站 · 已休眠" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const wakingPill = await screen.findByRole("button", { name: "云端工作站 · 唤醒中" });
    expect(wakingPill).toBeTruthy();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.createDevelopmentEnvironment).not.toHaveBeenCalled();
    expect(screen.queryByText(/当前显示本地历史记录/)).toBeNull();
    expect(screen.queryByText(/消息已接收，正在后台无感唤醒个人云电脑/)).toBeNull();
    await user.click(wakingPill);
    expect(await screen.findByText("正在后台无感唤醒个人云电脑，就绪后将自动开始执行。")).toBeTruthy();
    expect((screen.getByRole("button", { name: "正在唤醒…" }) as HTMLButtonElement).disabled).toBe(true);
    cleanup();

    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
    vi.mocked(rpc.sendChatMessage).mockResolvedValueOnce({
      conversation: { id: "chat-wake-missing", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "首次冷态提问", createdAt: "2026-09-24T00:01:00Z", updatedAt: "2026-09-24T00:01:00Z" },
      messages: [{ id: "m-wake-missing", conversationId: "chat-wake-missing", role: "user", text: "首次冷态提问", createdAt: "2026-09-24T00:01:00Z" }],
      turns: [{ id: "turn-wake-missing", conversationId: "chat-wake-missing", workspaceId: "platform-engineering", userId: "member", messageId: "m-wake-missing", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha256:wake-missing", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-09-24T00:01:00Z", updatedAt: "2026-09-24T00:01:00Z" }],
    });
    renderPage("/w/platform-engineering/chat?mode=agent&new=1");
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "首次冷态提问");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(await screen.findByText("个人云电脑 · 唤醒中")).toBeTruthy();
    expect(screen.queryByText(/消息已接收，正在后台无感唤醒个人云电脑/)).toBeNull();
    expect(rpc.createDevelopmentEnvironment).not.toHaveBeenCalled();
  });

  async function renderThreadEnvironmentPage() {
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    const thread = persistedThread();
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    const main: ChatConversationDetail = { conversation: { ...persistedThreadChat(thread).conversation, id: "project-main", threadId: undefined, parentConversationId: undefined }, messages: [] };
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_workspace, id) => id === thread.id ? persistedThreadChat(thread) : main);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><WorkspaceChatDraftProvider><MemoryRouter initialEntries={["/w/platform-engineering/chat?project=project-a&conversation=project-main&panel=threads&thread=thread-a"]}><Routes><Route path="/w/:workspaceId/chat" element={<WorkspaceChatPage />} /></Routes></MemoryRouter></WorkspaceChatDraftProvider></QueryClientProvider>);
    const panel = await screen.findByRole("tabpanel", { name: thread.title });
    await within(panel).findByRole("textbox", { name: "描述要完成的工作" });
    return { ready, client, panel };
  }

  it.each([
    { title: "会话服务暂不可用", buildChanges: () => ({ managedServices: [{ id: "workspace-api", displayName: "Workspace API", port: 8081, protocol: "http", exposure: "internal", userVisible: true, health: { state: "unhealthy" as const, checkedAt: new Date().toISOString() } }] }) },
    { title: "云电脑暂时无法运行", buildChanges: () => ({ status: "failed" as const, ready: false }) },
    { title: "暂时无法确认云电脑状态", buildChanges: () => ({ generation: 0 }) },
  ])("Sandbox 异常前置状态统一覆盖主会话与 Thread：$title", async ({ title, buildChanges }) => {
    const { ready, client } = await renderThreadEnvironmentPage();
    await act(async () => { client.setQueryData(["personal-development-environment"], [{ ...ready, ...buildChanges() }]); });
    expect(await screen.findAllByRole("heading", { name: title })).toHaveLength(1);
    expect(screen.queryByRole("region", { name: "Project A 的 Threads" })).toBeNull();
    expect(screen.queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Thread 信息" })).toBeNull();
    expect(screen.queryByRole("separator")).toBeNull();
  });

  it("已就绪 Thread 重新准备时禁用执行 Portal，当前标签仍可输入且不自动发送", async () => {
    const { client, panel } = await renderThreadEnvironmentPage();
    expect(within(panel).getByRole("button", { name: /运行实况/ })).toBeTruthy();
    const input = within(panel).getByRole("textbox", { name: "描述要完成的工作" });
    const user = userEvent.setup();
    await user.click(input);
    await user.keyboard("Thread 草稿");
    const preparing = { state: "preparing", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "running" }] } as const;
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ ...preparing, resources: [...preparing.resources] });
    await act(async () => { client.setQueryData(["chat-conversation-preparation", "member", "platform-engineering", "cloud", "thread-a"], preparing); });
    await waitFor(() => expect(within(panel).queryByRole("button", { name: /运行实况/ })).toBeNull());
    expect(screen.getAllByRole("textbox", { name: "描述要完成的工作" })).toHaveLength(1);
    expect(document.activeElement).toBe(input);
    await user.keyboard("继续输入{Enter}");
    expect(readInputText(input)).toBe("Thread 草稿继续输入");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("Sandbox 恢复后回到原 Thread 并保留两侧正文草稿，不自动发送", async () => {
    const user = userEvent.setup();
    const { ready, client, panel } = await renderThreadEnvironmentPage();
    await user.click(screen.getByRole("tab", { name: "主会话" }));
    const mainInput = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(mainInput, "主会话未发送正文");
    await user.click(screen.getByRole("tab", { name: "实现搜索" }));
    await user.type(within(panel).getByRole("textbox", { name: "描述要完成的工作" }), "Thread 未发送正文");
    await user.click(within(panel).getByRole("button", { name: "Thread 信息" }));
    await screen.findByRole("dialog", { name: "Thread 信息" });
    await act(async () => { client.setQueryData(["personal-development-environment"], [{ ...ready, status: "failed", ready: false }]); });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Thread 信息" })).toBeNull());
    await act(async () => { client.setQueryData(["personal-development-environment"], [ready]); });
    const restoredPanel = await screen.findByRole("tabpanel", { name: "实现搜索" });
    expect(readInputText(await within(restoredPanel).findByRole("textbox", { name: "描述要完成的工作" }))).toBe("Thread 未发送正文");
    await user.click(screen.getByRole("tab", { name: "主会话" }));
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("主会话未发送正文");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("过期健康检查触发 draftOnly 重检冻结发送，保留草稿与焦点并在就绪后恢复", async () => {
    const user = userEvent.setup();
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    const { client } = renderPage();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.click(input);
    await user.type(input, "保留这份重检草稿");
    const staleAt = new Date(Date.now() - 60_000).toISOString();
    await act(async () => {
      client.setQueryData(["personal-development-environment"], [{
        ...ready,
        managedServices: [
          { id: "workspace-api", displayName: "Workspace API", port: 8081, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: staleAt } },
        ],
      }]);
    });
    expect(readInputText(input)).toBe("保留这份重检草稿");
    expect(document.activeElement).toBe(input);
    await user.keyboard("{Enter}");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await act(async () => { client.setQueryData(["personal-development-environment"], [ready]); });
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("保留这份重检草稿");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("已停止 Sandbox 的历史深链返回 sandbox_waking 时温和展示唤醒提示，就绪后恢复会话", async () => {
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...ready, ready: false, status: "stopped", desiredState: "stopped" }]);
    vi.mocked(preparationApi.getChatConversationPreparation).mockRejectedValue(new Error("sandbox stopped"));
    vi.mocked(rpc.getChatConversation).mockRejectedValueOnce(Object.assign(new Error("sandbox is waking"), { status: 503, code: "chat.sandbox_waking" }));
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-paused");
    await screen.findByRole("heading", { name: "正在唤醒个人云电脑" });
    expect(preparationApi.getChatConversationPreparation).not.toHaveBeenCalled();

    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] });
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-paused", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "已有会话", createdAt: "", updatedAt: "" }, messages: [] });
    await act(async () => {
      client.setQueryData(["personal-development-environment"], [ready]);
      await client.invalidateQueries({ queryKey: ["chat-conversation"] });
    });
    expect(await screen.findByRole("textbox", { name: "描述要完成的工作" })).toBeTruthy();
  });

  it("已停止 Sandbox 进入新建与历史会话仍保留完整输入能力与草稿", async () => {
    const user = userEvent.setup();
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-paused", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "已有会话", createdAt: "", updatedAt: "" }, messages: [] });
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-paused");
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "冷态恢复编辑草稿");
    await act(async () => { client.setQueryData(["personal-development-environment"], [{ ...ready, ready: false, status: "stopped", desiredState: "stopped" }]); });
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("冷态恢复编辑草稿");
    await new Promise((resolve) => setTimeout(resolve, 400));
    expect(rpc.startDevelopmentEnvironment).not.toHaveBeenCalled();
    await act(async () => { client.setQueryData(["personal-development-environment"], [ready]); });
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("冷态恢复编辑草稿");
    expect(rpc.createDevelopmentEnvironment).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("已停止 Sandbox 的历史深链返回 agent_server_unavailable 时不自动唤醒，点击唤醒后加载会话", async () => {
    const user = userEvent.setup();
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    const stopped = { ...ready, ready: false, status: "stopped" as const, desiredState: "stopped" as const };
    const starting = { ...ready, ready: false, status: "starting" as const, desiredState: "running" as const };
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
    vi.mocked(rpc.startDevelopmentEnvironment).mockImplementation(async () => {
      vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([starting]);
      return starting;
    });
    vi.mocked(rpc.getChatConversation).mockRejectedValue(Object.assign(new Error("agent server unavailable"), { status: 503, code: "chat.agent_server_unavailable" }));
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-paused");
    await screen.findByRole("heading", { name: "个人云电脑已停止" });
    expect(rpc.startDevelopmentEnvironment).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: "唤醒并加载会话" }));
    await waitFor(() => expect(rpc.startDevelopmentEnvironment).toHaveBeenCalledWith(ready.id));
    await screen.findByRole("heading", { name: "正在唤醒个人云电脑" });

    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([ready]);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-paused", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "已有会话", createdAt: "", updatedAt: "" }, messages: [] });
    await act(async () => {
      client.setQueryData(["personal-development-environment"], [ready]);
    });
    expect(await screen.findByRole("textbox", { name: "描述要完成的工作" })).toBeTruthy();
  });

  it("首条消息准备中 Sandbox 故障阻断会中止轮询，恢复并核对 ready 后只续发一次", async () => {
    const user = userEvent.setup();
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    const signals: AbortSignal[] = [];
    vi.mocked(preparationApi.getChatConversationPreparation).mockImplementation((_workspace, _conversation, _environment, signal) => new Promise((_resolve, reject) => {
      signals.push(signal!);
      signal!.addEventListener("abort", () => reject(new DOMException("Cancelled", "AbortError")), { once: true });
    }));
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&new=1");
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "准备恢复后发送");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await screen.findByLabelText("准备会话资源");
    await waitFor(() => expect(signals.length).toBeGreaterThan(0));
    await act(async () => { client.setQueryData(["personal-development-environment"], [{ ...ready, ready: false, status: "failed" }]); });
    await waitFor(() => expect(signals.every(signal => signal.aborted)).toBe(true));
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] });
    await act(async () => { client.setQueryData(["personal-development-environment"], [ready]); });
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(rpc.prepareChatConversation).toHaveBeenCalledTimes(2);
    expect(vi.mocked(rpc.prepareChatConversation).mock.calls[1]).toEqual(vi.mocked(rpc.prepareChatConversation).mock.calls[0]);
  });

  it("首条会话创建尚未返回时 Sandbox 故障阻断，旧响应不能继续准备或发送", async () => {
    const user = userEvent.setup();
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    const detail: ChatConversationDetail = { conversation: { id: "delayed-first", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "延迟创建", createdAt: "", updatedAt: "" }, messages: [] };
    let finish!: (value: ChatConversationDetail) => void;
    vi.mocked(rpc.prepareChatConversation).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; })).mockResolvedValue(detail);
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&new=1");
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "创建后继续");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(rpc.prepareChatConversation).toHaveBeenCalledOnce());
    await act(async () => { client.setQueryData(["personal-development-environment"], [{ ...ready, ready: false, status: "failed" }]); });
    await screen.findByRole("heading", { name: "云电脑暂时无法运行" });
    await act(async () => { finish(detail); });
    expect(preparationApi.getChatConversationPreparation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await act(async () => { client.setQueryData(["personal-development-environment"], [ready]); });
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.prepareChatConversation).mock.calls[1]).toEqual(vi.mocked(rpc.prepareChatConversation).mock.calls[0]);
  });

  it("页面帮助发送具体资源，跨页网络重试保留原快照，取消关联不携带新页面", async () => {
    const user = userEvent.setup();
    const taskPage = resolveAssistantPageContext("/w/platform-engineering/tasks/task-a", "");
    const knowledgePage = resolveAssistantPageContext("/w/platform-engineering/knowledge/bases/kb-b", "?tab=graph");
    function Embedded() {
      const [page, setPage] = useState<typeof taskPage | undefined>(taskPage);
      const [params, setParams] = useState(new URLSearchParams({ mode: "assistant" }));
      const [drafts, setDrafts] = useState<Record<string, string>>({});
      return <><button onClick={() => setPage(knowledgePage)}>换知识库页面</button><button onClick={() => setPage(undefined)}>取消页面关联</button><WorkspaceChatPage assistant={{ workspaceId: "platform-engineering", params, onParamsChange: setParams, draftStore: { drafts, setDrafts }, context: page ? { title: page.title, feature: page.feature, page } : undefined }} /></>;
    }
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/account/ai-work-preferences"]}><Embedded /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByRole("button", { name: taskPage.suggestions[0] })).toBeTruthy();
    vi.mocked(rpc.sendChatMessage).mockRejectedValueOnce(new Error("offline"));
    await user.type(screen.getByRole("textbox", { name: "询问助手" }), "检查这个任务");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await screen.findByRole("button", { name: "重新发送" });
    const first = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect(first[0]).toBe("platform-engineering");
    expect(readAssistantMessageContext(first[1])?.context?.page?.resources).toContainEqual({ kind: "task", id: "task-a" });
    await user.click(screen.getByRole("button", { name: "换知识库页面" }));
    await user.click(screen.getByRole("button", { name: "重新发送" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1][1]).toBe(first[1]);
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1][3]).toBe(first[3]);
    expect(screen.queryByText(/fusion-assistant-page-context/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "取消页面关联" }));
    const input = screen.getByRole("textbox", { name: "询问助手" });
    await clearInput(user, input);
    await user.type(input, "一般应该怎么用？");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(3));
    const detached = vi.mocked(rpc.sendChatMessage).mock.calls[2];
    expect(detached[1]).toContain('"association":"none"');
    expect(detached[1]).not.toContain("kb-b");
    expect(detached[4]).toBeUndefined();
  });

  it("知识库检索工作台支持双模式切换、作用域隔离、引用分栏预览与上下文冻结", async () => {
    const user = userEvent.setup();
    const detail = (id: string) => ({ knowledgeBase: { id, organizationId: "org", ownerWorkspaceId: "platform-engineering", scope: "workspace" as const, name: `知识库 ${id}`, description: "资料", status: "active" as const, revision: 1, createdBy: "member", createdAt: "", updatedAt: "" }, grants: [], canManage: true });
    vi.mocked(rpc.getKnowledgeBaseMetadata).mockImplementation(async id => detail(id));
    vi.mocked(rpc.getManagedKnowledgeBase).mockImplementation(async id => detail(id));
    vi.mocked(rpc.listWorkspaceKnowledgeBases).mockResolvedValue([detail("base-a").knowledgeBase, detail("base-b").knowledgeBase]);
    vi.mocked(rpc.listAccessibleKnowledgeBases).mockResolvedValue([]);
    vi.mocked(rpc.listKnowledgeDocuments).mockResolvedValue([]);
    vi.mocked(rpc.listKnowledgeFolders).mockResolvedValue([]);
    vi.mocked(rpc.searchKnowledgeBases).mockResolvedValue([{ knowledgeBaseId: "base-a", documentId: "doc-a", documentRevisionId: "rev-a", chunkId: "chk-1", title: "权限边界指南", content: "跨工作区授权在服务端校验", score: 0.91 }]);
    vi.mocked(rpc.searchKnowledgeBase).mockResolvedValue([{ knowledgeBaseId: "base-a", documentId: "doc-a", documentRevisionId: "rev-a", chunkId: "chk-1", title: "权限边界指南", content: "跨工作区授权在服务端校验", score: 0.91 }]);
    vi.mocked(rpc.getKnowledgeDocument).mockResolvedValue({ id: "doc-a", knowledgeBaseId: "base-a", path: "authz/boundary.md", title: "权限边界指南", kind: "document", contentType: "text/markdown", revision: 2, draftRevision: 2, publishedRevisionId: "rev-a", draftDirty: false, indexStatus: "ready", updatedBy: "member", updatedAt: "", content: "正文：服务端校验跨工作区授权", canManage: true });
    vi.mocked(rpc.getKnowledgeDocumentRevision).mockResolvedValue({ id: "rev-a", documentId: "doc-a", revisionNumber: 2, title: "权限边界指南", path: "authz/boundary.md", content: "正文：服务端校验跨工作区授权", contentType: "text/markdown", status: "ready", createdBy: "member", createdAt: "" });
    const stamp = "2026-09-21T00:00:00Z";
    vi.mocked(rpc.sendChatMessage)
      .mockResolvedValueOnce({
        conversation: { id: "ret-chat-1", type: "assistant_chat", userId: "member", workspaceId: "platform-engineering", title: "知识检索", createdAt: stamp, updatedAt: stamp },
        messages: [
          { id: "m1", conversationId: "ret-chat-1", role: "user", text: "权限边界", createdAt: stamp },
          { id: "m2", conversationId: "ret-chat-1", role: "assistant", text: "参考 [权限边界原文](/w/platform-engineering/knowledge/bases/base-a/documents/doc-a?revision=rev-a)。", createdAt: stamp },
        ],
      })
      .mockResolvedValueOnce({
        conversation: { id: "ret-chat-2", type: "assistant_chat", userId: "member", workspaceId: "platform-engineering", title: "全库检索", createdAt: stamp, updatedAt: stamp },
        messages: [],
      });
    function Shell() {
      const navigate = useNavigate();
      return (
        <>
          <button type="button" onClick={() => navigate("/w/platform-engineering/knowledge/search?knowledgeBaseId=base-a")}>切库 A</button>
          <button type="button" onClick={() => navigate("/w/platform-engineering/knowledge/search?knowledgeBaseId=base-b")}>切库 B</button>
          <button type="button" onClick={() => navigate("/w/platform-engineering/knowledge/search")}>全库检索</button>
          <Routes>
            <Route path="/w/:workspaceId/knowledge/bases/:knowledgeBaseId" element={<KnowledgeBasePage />} />
            <Route path="/w/:workspaceId/knowledge/search" element={<KnowledgeRetrievalPage />} />
          </Routes>
        </>
      );
    }
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    render(<QueryClientProvider client={client}><ConsolePreferencesProvider><MemoryRouter initialEntries={["/w/platform-engineering/knowledge/bases/base-a"]}><Shell /></MemoryRouter></ConsolePreferencesProvider></QueryClientProvider>);
    await user.click(await screen.findByRole("button", { name: "测试检索" }));
    const workbench = await screen.findByRole("region", { name: "知识库检索" });
    expect(workbench.querySelector('[data-avatar-identity="assistant"]')).not.toBeNull();
    expect(within(workbench).getByRole("tablist", { name: "知识检索模式切换" })).toBeTruthy();
    let input = await within(workbench).findByRole("textbox", { name: "询问助手" });
    await user.type(input, "权限边界");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.searchKnowledgeBase).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "切库 B" }));
    input = await within(workbench).findByRole("textbox", { name: "询问助手" });
    expect(readInputText(input)).toBe("");
    await user.type(input, "库 B 草稿");
    await user.click(screen.getByRole("button", { name: "切库 A" }));
    input = await within(workbench).findByRole("textbox", { name: "询问助手" });
    expect(readInputText(input)).toBe("权限边界");
    await user.click(within(workbench).getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const singleScope = readAssistantMessageContext(vi.mocked(rpc.sendChatMessage).mock.calls[0][1])?.context?.page;
    expect(singleScope?.pageId).toBe("knowledge.search");
    expect(singleScope?.resources).toEqual([{ kind: "knowledge_base", id: "base-a" }]);
    const citation = await within(workbench).findByRole("link", { name: "权限边界原文" });
    await user.click(citation);
    const splitPane = await within(workbench).findByRole("complementary", { name: "引用来源原文预览" });
    await waitFor(() => expect(rpc.getKnowledgeDocumentRevision).toHaveBeenCalledWith("base-a", "doc-a", "rev-a"));
    expect(await within(splitPane).findByText(/正文：服务端校验跨工作区授权/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "全库检索" }));
    input = await within(workbench).findByRole("textbox", { name: "询问助手" });
    await user.type(input, "所有库规则");
    await user.click(within(workbench).getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    const allScope = readAssistantMessageContext(vi.mocked(rpc.sendChatMessage).mock.calls[1][1])?.context?.page;
    expect(allScope?.pageId).toBe("knowledge.search");
    expect(allScope?.resources).toEqual([]);
    await user.click(within(workbench).getByRole("tab", { name: "直接片段检索" }));
    const directInput = await within(workbench).findByPlaceholderText(/直调混合检索接口/);
    await user.type(directInput, "授权校验");
    await user.click(within(workbench).getByRole("button", { name: "检索" }));
    await waitFor(() => expect(rpc.searchKnowledgeBases).toHaveBeenCalledWith("授权校验", 10));
    expect(await within(workbench).findByText("权限边界指南")).toBeTruthy();
    await user.click(within(workbench).getByRole("button", { name: "用当前词发起 Assistant 问答" }));
    input = await within(workbench).findByRole("textbox", { name: "询问助手" });
    expect(readInputText(input)).toBe("授权校验");
  });

  it("已落库设计失败重试使用源 Turn 绑定而不是当前页面", async () => {
    const user = userEvent.setup();
    const page = resolveAssistantPageContext("/w/platform-engineering/flows/flow-a", "");
    const text = withAssistantMessageContext("解释执行路径", { title: page.title, feature: page.feature, page });
    const stamp = "2026-09-21T00:00:00Z";
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "assistant-failed", workspaceId: "platform-engineering", userId: "member", type: "assistant_chat", title: "设计帮助", createdAt: stamp, updatedAt: stamp },
      messages: [{ id: "question", conversationId: "assistant-failed", role: "user", text, createdAt: stamp }],
      turns: [{ id: "failed-design", conversationId: "assistant-failed", workspaceId: "platform-engineering", userId: "member", messageId: "question", personalMemorySnapshotId: "snapshot", personalMemorySnapshotSha256: "hash", requestSha256: "hash", status: "failed", revision: 2, nextEventSequence: 2, createdAt: stamp, updatedAt: stamp, designSession: { id: "trusted-session-id", assetKind: "flow", assetName: "flow-a", baseRevision: 7 } }],
    });
    function Embedded() {
      const [params, setParams] = useState(new URLSearchParams({ mode: "assistant", conversation: "assistant-failed" }));
      const [drafts, setDrafts] = useState<Record<string, string>>({});
      return <WorkspaceChatPage assistant={{ workspaceId: "platform-engineering", params, onParamsChange: setParams, draftStore: { drafts, setDrafts }, context: { title: "另一资产", feature: "workflow", designSession: { assetKind: "flow", assetName: "flow-b", baseRevision: 9 } } }} />;
    }
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter><Embedded /></MemoryRouter></QueryClientProvider>);
    await user.click(await screen.findByRole("button", { name: "重试" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalled());
    const request = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect(request[1]).toBe(text);
    expect(request[4]).toEqual({ assetKind: "flow", assetName: "flow-a", baseRevision: 7 });
    expect(request[10]).toBe("failed-design");
  });

  it("以 Project 隔离新会话草稿，并把 projectId 传给首条发送", async () => {
    const user = userEvent.setup();
    vi.mocked(repositoryAPI.listProjectRepositories).mockResolvedValue({ repositories: [{ path: "easy-filebeat", name: "easy-filebeat", branch: "main", head: "abc" }], truncated: false });
    const prepared: ChatConversationDetail = { conversation: { id: "project-main", projectId: "project-a", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "新会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue(prepared);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(prepared);
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&new=1");
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await waitFor(() => expect(screen.getByLabelText("当前会话位置").textContent).toContain("Project A主会话"));
    await user.click(screen.getByRole("combobox", { name: "切换代码仓库" }));
    await user.click(await screen.findByRole("option", { name: "easy-filebeat · main" }));
    await user.type(composer, "项目内任务");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalled());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls.at(-1)?.[14]).toBe("project-a");
    expect(vi.mocked(rpc.sendChatMessage).mock.calls.at(-1)?.[1]).toContain('"workingRepository":"repositories/easy-filebeat"');
  });
  it("精确员工 ID 从协作 deepLink 穿过原 Chat 提交，并保留原 Project 参数", async () => {
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&new=1&employeeId=employee-security-2");
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(screen.queryByRole("combobox", { name: "选择 Agent 运行时" })).toBeNull();
    await user.type(composer, "检查安全边界");
    await waitFor(() => expect((screen.getByRole("button", { name: "开始执行" }) as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalled());
    const request = vi.mocked(rpc.sendChatMessage).mock.calls.at(-1)!;
    expect(request[16]).toBe("employee-security-2");
    expect(request[14]).toBe("project-a");
    expect(request[6]).toBe("agent_session");
  });
  it("全局助手关闭重开保留草稿，冻结功能和设计上下文且不改变功能页面 URL", async () => {
    const user = userEvent.setup();
    const changed = vi.fn();
    function Embedded() {
      const [open, setOpen] = useState(true);
      const [params, setParams] = useState(new URLSearchParams({mode:"assistant"}));
      const [drafts,setDrafts] = useState<Record<string,string>>({});
      return <><button onClick={()=>setOpen(!open)}>切换面板</button><LocationProbe />{open && <WorkspaceChatPage assistant={{params,onParamsChange:(next)=>{changed(next);setParams(next);},draftStore:{drafts,setDrafts},context:{title:"Flow 编辑",feature:"workflow",designSession:{assetKind:"flow",assetName:"demo",baseRevision:2}}}}/>}</>;
    }
    const client=new QueryClient({defaultOptions:{queries:{retry:false}}});
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/tasks?environment=machine%3Amachine-a"]}><Routes><Route path="/w/:workspaceId/tasks" element={<Embedded/>}/></Routes></MemoryRouter></QueryClientProvider>);
    await user.type(await screen.findByRole("textbox",{name:"询问助手"}),"解释当前页面");
    await user.click(screen.getByRole("button",{name:"切换面板"}));
    await user.click(screen.getByRole("button",{name:"切换面板"}));
    expect(readInputText(screen.getByRole("textbox",{name:"询问助手"}))).toBe("解释当前页面");
    await user.click(screen.getByRole("button",{name:"发送给助手"}));
    await waitFor(()=>expect(rpc.sendChatMessage).toHaveBeenCalled());
    const call=vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect(call[1]).toBe("我正在「Flow 编辑」页面。解释当前页面");
    expect(call[4]).toEqual({assetKind:"flow",assetName:"demo",baseRevision:2});
    expect(call[6]).toBe("assistant_chat");expect(call[13]).toBe("workflow");
    await waitFor(()=>expect(changed).toHaveBeenCalled());
    expect(screen.getByTestId("location").textContent).toContain("/tasks");
  });

  it("发送后才显示真实上下文比例，+ 菜单保留 Skill 和文件入口", async () => {
    const user = userEvent.setup();
    renderPage();
    const code = await screen.findByRole("button", { name: "关联代码仓库" });
    const composer = (await screen.findByRole("textbox", { name: "描述要完成的工作" })).closest("form")!;
    const scopeBar = code.closest('[data-slot="composer-scope-bar"]');
    expect(scopeBar).not.toBeNull();
    expect(code.closest("form")).toBeNull();
    expect(scopeBar!.compareDocumentPosition(composer) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(code.getAttribute("type")).toBe("button");
    expect(screen.queryByRole("button", { name: "上下文使用详情" })).toBeNull();
    await user.click(await screen.findByRole("button", { name: "添加上下文" }));
    expect(screen.getByRole("button", { name: "上传文件" })).toBeTruthy();
    const attachments = screen.getByRole("dialog", { name: "添加能力和资料" });
    expect(attachments.textContent).not.toContain("凭据属于当前账号");
    const uploadFiles = within(attachments).getByRole("button", { name: "上传文件" });
    const uploadFolder = within(attachments).getByRole("button", { name: "上传文件夹" });
    expect(uploadFiles.querySelector("svg")).toBeTruthy();
    expect(uploadFolder.querySelector("svg")).toBeTruthy();
    expect(within(attachments).queryByRole("button", { name: "添加文本文件" })).toBeNull();
    expect(within(attachments).getByRole("button", { name: /引用 Skill/ })).toBeTruthy();
    expect(within(attachments).getByRole("button", { name: /连接 MCP/ })).toBeTruthy();
    expect(within(attachments).getByRole("button", { name: /点名 Agent/ })).toBeTruthy();
    expect(within(attachments).queryByRole("button", { name: /代码|仓库/ })).toBeNull();
    await user.keyboard("{Escape}");
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "测试上下文");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1));
    expect((await screen.findByRole("button", { name: "上下文使用详情" }, {timeout: 5000})).textContent).toContain("23%");
  });

  it("已关联仓库可搜索切换，搜索无结果仍可新增关联并保留当前选择与草稿", async () => {
    const user = userEvent.setup();
    const prepared: ChatConversationDetail = { conversation: { id: "multi-code", workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "多仓库协作", createdAt: "", updatedAt: "" }, messages: [] };
    let associated = [{ name: "api", path: "api", branch: "main", head: "api-head" }, { name: "console", path: "console", branch: "develop", head: "console-head" }];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(prepared);
    vi.mocked(rpc.listSessionRepositories).mockImplementation(async () => ({ repositories: associated, truncated: false }));
    vi.mocked(rpc.startChatSessionRepositoryClone).mockImplementation(async () => {
      associated = [...associated, { name: "worker", path: "worker", branch: "main", head: "worker-head" }];
      return { id: "clone-worker", path: "repositories/worker", state: "succeeded", createdAt: "", updatedAt: "" };
    });
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(prepared);
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=multi-code");
    const picker = await screen.findByRole("combobox", { name: "切换代码仓库" });
    await user.click(picker);
    await user.click(await screen.findByRole("option", { name: "api · main" }));
    const draft = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(draft, "检查关联代码");
    await user.click(picker);
    await user.type(screen.getByRole("combobox", { name: "搜索切换代码仓库" }), "不存在的仓库");
    expect(await screen.findByText("没有匹配的已关联仓库")).toBeTruthy();
    expect(screen.queryByRole("option", { name: "api · main" })).toBeNull();
    const add = screen.getByRole("button", { name: "新增关联仓库" });
    expect(add.closest('[role="listbox"]')).toBeNull();
    await user.click(add);
    await user.click(await screen.findByRole("button", { name: /^取消$/ }));
    await waitFor(() => expect(document.activeElement).toBe(picker));
    expect(picker.textContent).toContain("api · main");
    expect(readInputText(draft)).toBe("检查关联代码");
    await user.click(picker);
    await user.click(screen.getByRole("button", { name: "新增关联仓库" }));
    await user.click(await screen.findByRole("tab", { name: "输入 URL" }));
    await user.type(screen.getByRole("textbox", { name: "Git URL" }), "https://github.com/org/worker.git");
    await user.click(screen.getByRole("button", { name: "开始克隆" }));
    await waitFor(() => expect(rpc.startChatSessionRepositoryClone).toHaveBeenCalledOnce());
    expect(picker.textContent).toContain("api · main");
    await user.click(picker);
    for (const name of ["api · main", "console · develop", "worker · main"]) expect(await screen.findByRole("option", { name })).toBeTruthy();
    await user.click(screen.getByRole("option", { name: "console · develop" }));
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const request = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect(request[1]).toContain('"workingRepository":"repositories/console"');
    expect(request[14]).toBeUndefined();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
  });

  it.each(["existing", "create"] as const)("%s 项目关联仓库后进入主会话准备，完成前不显示可发送入口", async entry => {
    const original = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    const project = { ...original, repositories: [{ connectorId: "github", repositoryUrl: "https://github.com/org/MaaS-SSO.git" }] };
    const prepared: ChatConversationDetail = { conversation: { id: "project-main", projectId: project.id, workspaceId: project.workspaceId, userId: "member", type: "agent_session", runtimeId: "pi", title: "主会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: entry === "existing" ? [project] : [], total: entry === "existing" ? 1 : 0 });
    vi.mocked(projectAPI.createChatProject).mockImplementation(async () => {
      vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
      return project;
    });
    vi.mocked(rpc.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
    vi.mocked(rpc.listGitConnectors).mockResolvedValue([{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]);
    vi.mocked(rpc.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }]);
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue(prepared);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(prepared);
    const base = [{ id: "environment", kind: "environment" as const, name: "environment", state: "ready" as const }, { id: "workspace", kind: "workspace" as const, name: "workspace", state: "ready" as const }];
    const repository = { id: "repository:app", kind: "repository" as const, name: "MaaS-SSO", state: "running" as const, progress: { id: "clone-project", path: "repositories/MaaS-SSO", stage: "receiving" as const, percent: 42 } };
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "preparing", resources: [...base, repository] });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const user = userEvent.setup();
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/platform-engineering/chat?mode=agent${entry === "existing" ? "&project=project-a" : "&new=1"}`]}><Routes><Route path="/w/:workspaceId/chat" element={<QuickChatWithNavigation />} /></Routes></MemoryRouter></QueryClientProvider>);
    if (entry === "create") {
      await user.click(await screen.findByRole("button", { name: "新建项目" }));
      await user.type(await screen.findByRole("textbox", { name: "项目名称" }), "MaaS-SSO");
      await user.click(await screen.findByRole("button", { name: "添加仓库" }));
      await user.type(screen.getByRole("combobox", { name: "仓库 1" }), "https://github.com/org/MaaS-SSO.git");
      await user.click(screen.getByRole("button", { name: "创建项目" }));
    }
    await screen.findByRole("heading", { name: "准备会话资源" });
    expect(screen.getByTestId("location").textContent).toContain("conversation=project-main");
    expect((await screen.findByRole("progressbar", { name: "MaaS-SSO" })).getAttribute("value")).toBe("42");
    expect(screen.queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.prepareChatConversation).toHaveBeenCalledOnce();
    expect(projectAPI.bindChatProjectMain).toHaveBeenCalledOnce();
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [...base, { ...repository, state: "ready" }] });
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-conversation-preparation"] }); });
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(screen.queryByRole("heading", { name: "准备会话资源" })).toBeNull();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it.each(["quick", "project"] as const)("%s 本地文件先等资源就绪，再逐项上传，期间禁止发送并保留草稿", async kind => {
    vi.stubGlobal("crypto", webcrypto);
    const prepared: ChatConversationDetail = { conversation: { id: `upload-steps-${kind}`, projectId: kind === "project" ? "project-a" : undefined, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "pi", title: "上传准备", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue(prepared);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(prepared);
    vi.mocked(rpc.getSessionFileEditControl).mockResolvedValue({ resourceId: `resource-${kind}`, sourceFence: "source", generation: 1, fence: 0, state: "ready" });
    let finishUpload!: (value: Awaited<ReturnType<typeof rpc.editChatSessionFile>>) => void;
    vi.mocked(rpc.editChatSessionFile).mockImplementationOnce(() => new Promise(resolve => { finishUpload = resolve; })).mockResolvedValue({ resourceId: `resource-${kind}`, requestId: "upload", phase: "completed", path: "second.txt", revision: "v1", updatedAt: "" });
    const { client } = renderPage(`/w/platform-engineering/chat?mode=agent${kind === "project" ? "&project=project-a" : "&new=1"}`, true);
    const user = userEvent.setup();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "保留上传前草稿");
    const base = [{ id: "environment", kind: "environment" as const, name: "environment", state: "ready" as const }, { id: "workspace", kind: "workspace" as const, name: "workspace", state: "ready" as const }];
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "preparing", resources: [base[0], { ...base[1], state: "running" }] });
    fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["brief"], "brief.md"), new File(["second"], "second.txt")] } });
    await screen.findByRole("heading", { name: "准备会话资源" });
    expect(rpc.editChatSessionFile).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: base });
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-conversation-preparation"] }); });
    const dialog = await screen.findByRole("dialog", { name: "上传资料" });
    await waitFor(() => expect(rpc.editChatSessionFile).toHaveBeenCalledOnce());
    expect(within(dialog).getByRole("progressbar").getAttribute("value")).toBe("0");
    expect(screen.getByRole("button", { name: "发送给助手", hidden: true })).toHaveProperty("disabled", true);
    expect(within(dialog).getByRole("button", { name: "完成" })).toHaveProperty("disabled", true);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    let finishRecheck!: (value: Awaited<ReturnType<typeof preparationApi.getChatConversationPreparation>>) => void;
    vi.mocked(preparationApi.getChatConversationPreparation).mockImplementationOnce(() => new Promise(resolve => { finishRecheck = resolve; }));
    await act(async () => { void client.invalidateQueries({ queryKey: ["chat-conversation-preparation"] }); await Promise.resolve(); });
    expect(screen.getByRole("dialog", { name: "上传资料" })).toBe(dialog);
    await act(async () => { finishUpload({ resourceId: `resource-${kind}`, requestId: "upload-1", phase: "completed", path: "brief.md", revision: "v1", updatedAt: "" }); });
    await waitFor(() => expect(within(dialog).getByRole("progressbar").getAttribute("value")).toBe("2"));
    await act(async () => { finishRecheck({ state: "ready", resources: base }); });
    await user.click(within(dialog).getByRole("button", { name: "完成" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "发送给助手" })).toHaveProperty("disabled", false));
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("保留上传前草稿");
    expect(screen.getByLabelText("已上传的任务资料").textContent).toContain("brief.md");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    vi.unstubAllGlobals();
  });

  it("快速会话追加慢仓库立即撤销发送许可，就绪后保留草稿", async () => {
    const prepared: ChatConversationDetail = { conversation: { id: "quick-slow-clone", workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "快速会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(prepared);
    const base = [{ id: "environment", kind: "environment" as const, name: "environment", state: "ready" as const }, { id: "workspace", kind: "workspace" as const, name: "workspace", state: "ready" as const }];
    vi.mocked(rpc.startChatSessionRepositoryClone).mockImplementation(async () => {
      vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "preparing", resources: [...base, { id: "repository:slow", kind: "repository", name: "MaaS-SSO", state: "running", progress: { id: "clone-slow", path: "repositories/MaaS-SSO", stage: "receiving", percent: 21 } }] });
      return { id: "clone-slow", path: "repositories/MaaS-SSO", state: "running", createdAt: "", updatedAt: "" };
    });
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&conversation=quick-slow-clone", true);
    const user = userEvent.setup();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "等待仓库的草稿");
    await user.click(screen.getByRole("button", { name: "关联代码仓库" }));
    await user.click(await screen.findByRole("tab", { name: "输入 URL" }));
    await user.type(screen.getByRole("textbox", { name: "Git URL" }), "https://github.com/org/MaaS-SSO.git");
    await user.click(screen.getByRole("button", { name: "开始克隆" }));
    await screen.findByRole("progressbar", { name: "MaaS-SSO" });
    expect(screen.getByRole("button", { name: "发送给助手", hidden: true })).toHaveProperty("disabled", true);
    expect(readInputText(input)).toBe("等待仓库的草稿");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: base });
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-conversation-preparation"] }); });
    await waitFor(() => expect(screen.getByRole("button", { name: "发送给助手" })).toHaveProperty("disabled", false));
    expect(readInputText(input)).toBe("等待仓库的草稿");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("已有快速会话通过代码胶囊克隆、选择仓库后仍归快速会话，发送不携带项目", async () => {
    const user = userEvent.setup();
    const prepared: ChatConversationDetail = { conversation: { id: "quick-code", workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "快速代码会话", createdAt: "", updatedAt: "" }, messages: [] };
    const group = { id: "repo-group", workspaceId: "platform-engineering", userId: "member", kind: "repository" as const, name: "常用仓库", rootPath: "/repos", revision: 1, archived: false, createdAt: "", updatedAt: "" };
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [group], total: 1 });
    vi.mocked(rpc.listChatConversations).mockResolvedValue([prepared.conversation]);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(prepared);
    let finishRepositories!: (value: Awaited<ReturnType<typeof rpc.listSessionRepositories>>) => void;
    vi.mocked(rpc.listSessionRepositories).mockImplementationOnce(() => new Promise(resolve => { finishRepositories = resolve; }));
    vi.mocked(rpc.startChatSessionRepositoryClone).mockImplementation(async () => {
      vi.mocked(rpc.listSessionRepositories).mockResolvedValue({ repositories: [{ name: "api", path: "api", branch: "main", head: "abc" }], truncated: false });
      return { id: "clone-1", path: "repositories/api", state: "succeeded", createdAt: "", updatedAt: "" };
    });
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(prepared);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&conversation=quick-code"]}><Routes><Route path="/w/:workspaceId/chat" element={<QuickChatWithNavigation />} /></Routes></MemoryRouter></QueryClientProvider>);
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "检查代码");
    await user.click(screen.getByRole("button", { name: "关联代码仓库" }));
    await screen.findByRole("dialog", { name: "添加代码仓库" });
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "关联代码仓库" })));
    await act(async () => finishRepositories({ repositories: [], truncated: false }));
    await user.click(screen.getByRole("button", { name: "关联代码仓库" }));
    await user.click(await screen.findByRole("tab", { name: "输入 URL" }));
    await user.type(screen.getByRole("textbox", { name: "Git URL" }), "https://github.com/org/api.git");
    await user.click(screen.getByRole("button", { name: "开始克隆" }));
    await waitFor(() => expect(rpc.startChatSessionRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ conversationId: "quick-code", directory: "api" })));
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    const link = await screen.findByRole("link", { name: "快速代码会话" });
    expect(link.closest('[data-slot="chat-navigation-quick-chats"]')).toBeTruthy();
    expect(link.closest('[data-slot="chat-navigation-repositories"]')).toBeNull();
    await user.click(screen.getByRole("combobox", { name: "切换代码仓库" }));
    await user.click(await screen.findByRole("option", { name: "api · main" }));
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("检查代码");
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const request = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect(request[1]).toContain('"workingRepository":"repositories/api"');
    expect(request[14]).toBeUndefined();
    expect(screen.getByTestId("location").textContent).not.toContain("project=");
    expect(projectAPI.bindChatProjectMain).not.toHaveBeenCalled();
  });

  it("Project 主会话通过单层项目设置弹窗添加并关联代码仓库，关闭回归焦点，发送携带所选仓库", async () => {
    const user = userEvent.setup();
    const project = { id: "project-a", userId: "member", workspaceId: "platform-engineering", name: "Project A", rootPath: "/workspace/projects/a", instructions: "", detachedRepositories: ["docs"], revision: 1, archived: false, createdAt: "", updatedAt: "" };
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
    vi.mocked(repositoryAPI.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: false });
    vi.mocked(repositoryAPI.startProjectRepositoryClone).mockImplementation(async () => {
      vi.mocked(repositoryAPI.listProjectRepositories).mockResolvedValue({ repositories: [{ path: "api", name: "api", branch: "main", head: "abc" }, { path: "docs", name: "docs", branch: "main", head: "def" }], detachedRepositories: ["docs"], truncated: false });
      return { id: "clone-project-1", path: "repositories/api", state: "succeeded", createdAt: "", updatedAt: "" };
    });
    const prepared: ChatConversationDetail = { conversation: { id: "project-main", userId: "member", workspaceId: "platform-engineering", projectId: "project-a", runtimeId: "codex", type: "agent_session", title: "新会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue(prepared);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(prepared);
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a", true);

    const connectButton = await screen.findByRole("button", { name: "关联代码仓库" });
    await user.click(connectButton);
    const firstDialog = await screen.findByRole("dialog", { name: "Project A 设置" });
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(screen.queryByRole("dialog", { name: "添加代码仓库" })).toBeNull();
    expect(within(firstDialog).getByRole("tab", { name: "Git 仓库" }).getAttribute("aria-selected")).toBe("true");

    await user.click(within(firstDialog).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Project A 设置" })).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "关联代码仓库" })));

    await user.click(screen.getByRole("button", { name: "关联代码仓库" }));
    const settingsDialog = await screen.findByRole("dialog", { name: "Project A 设置" });
    await user.click(within(settingsDialog).getByRole("button", { name: "添加仓库" }));
    await user.click(await within(settingsDialog).findByRole("tab", { name: "输入 URL" }));
    await user.type(within(settingsDialog).getByPlaceholderText(/https:\/\/github\.com\/org\/frontend\.git/), "https://github.com/org/api.git");
    await user.click(within(settingsDialog).getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await waitFor(() => expect(repositoryAPI.startProjectRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "platform-engineering", projectId: "project-a", url: "https://github.com/org/api.git", directory: "api" }), "cloud"));
    expect(rpc.startChatSessionRepositoryClone).not.toHaveBeenCalled();
    await waitFor(() => expect(projectAPI.bindChatProjectMain).toHaveBeenCalledWith(expect.objectContaining({ projectId: "project-a", conversationId: "project-main" })));

    await user.click(within(settingsDialog).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Project A 设置" })).toBeNull());
    await waitFor(() => expect(screen.getByRole("button", { name: "工作区" })).toBeTruthy());
    expect(screen.getByRole("button", { name: "搜索消息" })).toBeTruthy();
    const repoCombobox = await screen.findByRole("combobox", { name: "切换代码仓库" });
    await waitFor(() => expect(document.activeElement).toBe(repoCombobox));

    expect(screen.getByRole("heading", { name: "你想完成什么？" })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" }).closest('[data-slot="workspace-chat-empty-composer"]')).toBeTruthy();

    await user.click(repoCombobox);
    expect(await screen.findByRole("option", { name: "api · main" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: "docs · main" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "新增关联仓库" }));
    const reopenedDialog = await screen.findByRole("dialog", { name: "Project A 设置" });
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(within(reopenedDialog).getByRole("tab", { name: "Git 仓库" }).getAttribute("aria-selected")).toBe("true");
    await user.click(within(reopenedDialog).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("combobox", { name: "切换代码仓库" })));

    await user.click(screen.getByRole("combobox", { name: "切换代码仓库" }));
    await user.click(await screen.findByRole("option", { name: "api · main" }));
    await user.keyboard("{Escape}");
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "检查项目仓库代码");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][1]).toContain('"workingRepository":"repositories/api"');
    expect(rpc.startChatSessionRepositoryClone).not.toHaveBeenCalled();
  });

  it("Discussion Thread 读取项目关联仓库而 Execution Thread 保留冻结会话仓库，且均通过单层项目设置弹窗管理", async () => {
    const user = userEvent.setup();
    const project = { id: "project-a", userId: "member", workspaceId: "platform-engineering", name: "Project A", rootPath: "/workspace/projects/a", instructions: "", detachedRepositories: ["docs"], mainConversationId: "project-main", revision: 1, archived: false, createdAt: "", updatedAt: "" };
    const discussionThread = { ...persistedThread(), id: "thread-discussion", kind: "discussion" as const, parentConversationId: "project-main", title: "方案讨论" };
    const executionThread = persistedThread("active");
    const mainChat: ChatConversationDetail = { conversation: { id: "project-main", userId: "member", workspaceId: "platform-engineering", projectId: "project-a", runtimeId: "pi", type: "agent_session", title: "主会话", createdAt: "", updatedAt: "" }, messages: [] };
    const discussionChat: ChatConversationDetail = { conversation: { ...persistedThreadChat(discussionThread).conversation, threadId: undefined, projectRole: "discussion" as const }, messages: [] };
    const executionChat = persistedThreadChat(executionThread);

    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
    vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [discussionThread, executionThread], total: 2 });
    vi.mocked(projectAPI.getChatProjectThread).mockImplementation(async (_ws, _pid, id) => id === discussionThread.id ? discussionThread : executionThread);
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => {
      if (id === discussionThread.id) return discussionChat;
      if (id === executionThread.id) return executionChat;
      return mainChat;
    });
    vi.mocked(repositoryAPI.listProjectRepositories).mockResolvedValue({ repositories: [{ path: "api", name: "api", branch: "main", head: "abc" }, { path: "docs", name: "docs", branch: "main", head: "def" }], detachedRepositories: ["docs"], truncated: false });
    vi.mocked(rpc.listSessionRepositories).mockResolvedValue({ repositories: [{ path: "api", name: "api", branch: "main", head: "abc" }, { path: "docs", name: "docs", branch: "main", head: "def" }, { path: "frozen-extra", name: "frozen-extra", branch: "main", head: "ghi" }], truncated: false });

    const { unmount } = renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=${discussionThread.id}`, true);
    const discussionPanel = await screen.findByRole("tabpanel", { name: discussionThread.title });
    const discussionCombo = await within(discussionPanel).findByRole("combobox", { name: "切换代码仓库" });
    await user.click(discussionCombo);
    expect(await screen.findByRole("option", { name: "api · main" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: "docs · main" })).toBeNull();
    expect(screen.queryByRole("option", { name: "frozen-extra · main" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "新增关联仓库" }));
    const discussionDialog = await screen.findByRole("dialog", { name: "Project A 设置" });
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(screen.queryByRole("dialog", { name: "添加代码仓库" })).toBeNull();
    expect(within(discussionDialog).getByRole("tab", { name: "Git 仓库" }).getAttribute("aria-selected")).toBe("true");
    await user.click(within(discussionDialog).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(document.activeElement).toBe(within(discussionPanel).getByRole("combobox", { name: "切换代码仓库" })));
    unmount();

    renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=${executionThread.id}`, true);
    const executionPanel = await screen.findByRole("tabpanel", { name: executionThread.title });
    const executionCombo = await within(executionPanel).findByRole("combobox", { name: "切换代码仓库" });
    await user.click(executionCombo);
    expect(await screen.findByRole("option", { name: "api · main" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "docs · main" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "frozen-extra · main" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "新增关联仓库" }));
    const executionDialog = await screen.findByRole("dialog", { name: "Project A 设置" });
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(screen.queryByRole("dialog", { name: "添加代码仓库" })).toBeNull();
    expect(within(executionDialog).getByRole("tab", { name: "Git 仓库" }).getAttribute("aria-selected")).toBe("true");
    await user.click(within(executionDialog).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(document.activeElement).toBe(within(executionPanel).getByRole("combobox", { name: "切换代码仓库" })));
    expect(rpc.startChatSessionRepositoryClone).not.toHaveBeenCalled();
  });

  it("内置平台助手不依赖员工目录，选择与行内续写不创建会话或发送", async () => {
    vi.mocked(listEmployeeCandidates).mockRejectedValue(new Error("employees offline"));
    vi.mocked(rpc.listMarketplaceAssets).mockRejectedValue(new Error("market offline"));
    const user = userEvent.setup();
    renderPage();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.click(screen.getByRole("button", { name: "@平台助手" }));
    await waitFor(() => expect(readInputText(input)).toContain("@平台助手"));
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await clearInput(user, input);
    await user.type(input, "@平台");
    const candidate = await screen.findByRole("option", { name: /平台助手/ });
    for (const kind of ["Task Flow", "Task Node", "Employee", "Automations", "Knowledge", "能力市场"]) expect(candidate.textContent).toContain(kind);
    await user.keyboard("{Enter}");
    await waitFor(() => expect(document.activeElement).toBe(input));
    await user.keyboard("创建知识库");
    expect(readInputText(input)).toContain("@平台助手 创建知识库");
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("资源表单手改后在同一native会话附带冻结草稿继续联系平台助手", async () => {
    const user = userEvent.setup();
    const result = platformAssistantChatDetail("succeeded", "resource-authoring-test");
    const source = "---\nname: incident-review\ndescription: Review incidents\n---\n\nInspect evidence.\n";
    result.proposals = [{ id: "resource-draft", kind: "resource.create", workspaceId: "platform-engineering", userId: "member", conversationId: result.conversation.id, turnId: result.turns[0].id, revision: 1, status: "pending", summary: "Incident reviewer", payload: { resourceKind: "skill", draftId: "resource-draft", baseRevision: 0, source, scope: "workspace" }, createdAt: "2026-11-17T00:00:00Z", updatedAt: "2026-11-17T00:00:00Z" }];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(result);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(result);
    await import("../components/platform-resource-form");
    renderPage(`/w/platform-engineering/chat?conversation=${result.conversation.id}`);
    // 等待真实表单模块加载，避免首次转换耗时占用字段查找的等待窗口。
    await screen.findByRole("complementary", { name: "平台资源表单" });
    await act(() => vi.dynamicImportSettled());
    const sourceInput = await screen.findByLabelText("SKILL.md");
    fireEvent.change(sourceInput, { target: { value: source + "Keep my edits." } });
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "请完善中文输出要求");
    await user.click(screen.getByRole("button", { name: "发送给 平台助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const call = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect(call[2]).toBe(result.conversation.id);
    expect(call[6]).toBe("agent_session");
    expect(call[16]).toBe(platformAssistantEmployeeId);
    const frozen = readAssistantMessageContext(call[1]);
    expect(frozen?.body).toBe("请完善中文输出要求");
    expect(JSON.parse(frozen!.context!.page!.view.resourceDraft)).toMatchObject({ draftId: "resource-draft", revision: 2, source: source + "Keep my edits." });
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
    expect((screen.getByLabelText("SKILL.md") as HTMLTextAreaElement).value).toContain("Keep my edits.");
    fireEvent.click(screen.getByRole("button", { name: "停止附带资源草稿" }));
    await user.type(input, "普通消息");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1][16]).toBeUndefined();
  });

  it("资源快照计入32KiB总预算，超限不发送且保留表单与输入", async () => {
    const result = platformAssistantChatDetail("succeeded", "resource-budget-test");
    const source = '"'.repeat(18000);
    result.proposals = [{ id: "large-resource", kind: "resource.create", workspaceId: "platform-engineering", userId: "member", conversationId: result.conversation.id, turnId: result.turns[0].id, revision: 1, status: "pending", summary: "Large draft", payload: { resourceKind: "skill", draftId: "large-resource", baseRevision: 0, source, scope: "workspace" }, createdAt: "2026-11-17T00:00:00Z", updatedAt: "2026-11-17T00:00:00Z" }];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(result);
    await import("../components/platform-resource-form");
    renderPage(`/w/platform-engineering/chat?conversation=${result.conversation.id}`);
    await screen.findByLabelText("SKILL.md");
    const user = userEvent.setup();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "请继续");
    await user.click(screen.getByRole("button", { name: "发送给 平台助手" }));
    await screen.findByText("当前草稿与消息合计超过 32 KiB，尚未发送。请精简内容，或停止附带草稿后单独聊天；表单内容已保留。");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(readInputText(input)).toBe("请继续");
    expect((screen.getByLabelText("SKILL.md") as HTMLTextAreaElement).value).toBe(source);
  });

  it("@平台助手在当前会话直接发送，具名回复后清理点名，下一条交给SkyBot", async () => {
    const user = userEvent.setup();
    const result = platformAssistantChatDetail();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(result);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(result);
    renderPage(`/w/platform-engineering/chat?conversation=${result.conversation.id}`);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(await screen.findByRole("article", { name: "平台助手 的结果" })).toBeTruthy();
    await user.type(input, "@平台");
    await user.click(await screen.findByRole("option", { name: /平台助手/ }));
    await user.keyboard("创建知识库");
    await user.click(screen.getByRole("button", { name: "发送给 平台助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][2]).toBe(result.conversation.id);
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][16]).toBe(platformAssistantEmployeeId);
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
    await waitFor(() => expect(readInputText(input)).toBe(""));
    expect(screen.queryByText("@平台助手", { selector: '[data-slot="prompt-mention"]' })).toBeNull();
    await user.click(screen.getByRole("button", { name: /运行实况/ }));
    const members = await screen.findByRole("region", { name: "协作成员" });
    expect(within(members).getByText("平台助手")).toBeTruthy();
    await user.type(input, "继续分析");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1][16]).toBeUndefined();
  });

  it("新会话首次@平台助手发送后迁移草稿，不把已发送点名插回下一条正文", async () => {
    const user = userEvent.setup();
    const result = platformAssistantChatDetail();
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue({ conversation: result.conversation, messages: [] });
    vi.mocked(rpc.getChatConversation).mockResolvedValue(result);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(result);
    renderPage("/w/platform-engineering/chat?mode=agent", true);
    await user.click(await screen.findByRole("button", { name: "@平台助手" }));
    await user.keyboard("创建知识库");
    await user.click(screen.getByRole("button", { name: "发送给 平台助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    await screen.findByRole("article", { name: "平台助手 的结果" });
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await waitFor(() => expect(readInputText(input)).toBe(""));
    await user.type(input, "普通消息");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1][1]).toBe("普通消息");
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1][16]).toBeUndefined();
  });

  it("平台助手发送期间新写的下一条点名草稿不被成功回执清空", async () => {
    const user = userEvent.setup();
    const result = platformAssistantChatDetail();
    let complete!: (detail: ChatConversationDetail) => void;
    vi.mocked(rpc.getChatConversation).mockResolvedValue(result);
    vi.mocked(rpc.sendChatMessage).mockImplementationOnce(() => new Promise(resolve => { complete = resolve; }));
    renderPage(`/w/platform-engineering/chat?conversation=${result.conversation.id}`, true);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "@平台");
    await user.click(await screen.findByRole("option", { name: /平台助手/ }));
    await user.keyboard("创建知识库");
    await user.click(screen.getByRole("button", { name: "发送给 平台助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    await user.type(input, "@平台");
    await user.click(await screen.findByRole("option", { name: /平台助手/ }));
    await user.keyboard("再创建流程");
    await act(async () => complete(result));
    expect(readInputText(input)).toContain("@平台助手 再创建流程");
    expect(screen.getByRole("button", { name: "发送给 平台助手" })).toBeTruthy();
  });

  it("平台助手发送失败保留草稿和目标，重试沿用幂等键", async () => {
    const user = userEvent.setup();
    const result = platformAssistantChatDetail();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(result);
    vi.mocked(rpc.sendChatMessage).mockRejectedValueOnce(new Error("response lost")).mockResolvedValue(result);
    renderPage(`/w/platform-engineering/chat?conversation=${result.conversation.id}`);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "@平台");
    await user.click(await screen.findByRole("option", { name: /平台助手/ }));
    await user.keyboard("创建知识库");
    await user.click(screen.getByRole("button", { name: "发送给 平台助手" }));
    await waitFor(() => expect(readInputText(input)).toContain("@平台助手 创建知识库"));
    await user.click(screen.getByRole("button", { name: "发送给 平台助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    const [first, second] = vi.mocked(rpc.sendChatMessage).mock.calls;
    expect(second[3]).toBe(first[3]);
    expect(second[16]).toBe(platformAssistantEmployeeId);
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
  });

  it("刷新最新页仍显示平台助手参与，加载更早失败轮次不回退状态", async () => {
    const result = platformAssistantChatDetail();
    const original = result.turns[0];
    const page: ChatConversationDetail = { ...result, turns: [], messages: [], builtinEmployees: [{ employeeId: platformAssistantEmployeeId, turnId: original.id, status: "succeeded", createdAt: "2026-11-16T00:00:00Z", updatedAt: "2026-11-16T00:00:01Z" }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(page);
    const { client } = renderPage(`/w/platform-engineering/chat?conversation=${result.conversation.id}`);
    const members = await screen.findByRole("region", { name: "协作成员" });
    expect(within(members).getByText("平台助手")).toBeTruthy();
    expect(within(members).getByText("已就绪")).toBeTruthy();
    act(() => client.setQueryData(["chat", "platform-engineering", result.conversation.id], { ...page, turns: [{ ...original, id: "older-platform-turn", status: "failed", createdAt: "2026-11-01T00:00:00Z" }] }));
    expect(within(members).getByText("已就绪")).toBeTruthy();
    expect(within(members).queryByText("失败")).toBeNull();
  });

  it("已持久化的平台助手失败消息恢复编辑时仍点名原助手", async () => {
    const result = platformAssistantChatDetail("failed");
    vi.mocked(rpc.getChatConversation).mockResolvedValue(result);
    renderPage(`/w/platform-engineering/chat?conversation=${result.conversation.id}`);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "编辑后重新发送" }));
    expect(screen.getByText("@平台助手", { selector: '[data-slot="prompt-mention"]' })).toBeTruthy();
    expect(screen.getByRole("button", { name: "发送给 平台助手" })).toBeTruthy();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it.each([false, true])("@ 已创建员工使用真实员工身份发送，市场不可用也保留员工候选：%s", async marketUnavailable => {
    vi.mocked(listEmployeeCandidates).mockResolvedValue([{ ...employeeFixture, name: "天气助手", templateId: undefined }]);
    if (marketUnavailable) vi.mocked(rpc.listMarketplaceAssets).mockRejectedValue(new Error("market offline"));
    const user = userEvent.setup();
    renderPage();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "@天气");
    const candidate = await screen.findByRole("option", { name: /天气助手/ });
    expect(candidate.textContent).toContain("已雇佣");
    await user.keyboard("{Enter}");
    await screen.findByText("@天气助手", { selector: '[data-slot="prompt-mention"]' });
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
    await act(async () => { await new Promise<void>(resolve => requestAnimationFrame(() => resolve())); });
    await user.type(input, "查询北京天气");
    await user.click(screen.getByRole("button", { name: "发送给 天气助手" }));
    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledOnce());
    expect(rpc.dispatchRoleAgent).toHaveBeenCalledWith(expect.objectContaining({ employeeId: employeeFixture.id, instruction: "@天气助手 查询北京天气" }));
    expect(rpc.dispatchRoleAgent).toHaveBeenCalledWith(expect.not.objectContaining({ agentAssetId: expect.anything() }));
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("切换为员工点名后不沿用市场成员的工作用途与需求校验", async () => {
    const user = userEvent.setup();
    const detail = failedTurnDetail("chat-employee-switch", "message-market-switch", "原成员输入", []);
    detail.messages[0] = { ...detail.messages[0]!, recipient: { kind: "role_agent", agentAssetId: roleAgentLock.assetId, sessionId: "market-member", displayName: "Security Reviewer" } };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.getRoleAgentState).mockResolvedValue({ recommendations: [], sessions: [{ id: "market-member", conversationId: detail.conversation.id, workspaceId: "platform-engineering", userId: "member", agent: { ...roleAgentLock, executionKind: "fusion_managed_role" }, status: "ready", revision: 2 }], events: [] } as never);
    vi.mocked(roleRunsAPI.getRoleRuns).mockResolvedValue([{ id: "current-work", state: "active", revision: 7, contractVersion: 2, requirementRevision: 2 }] as never);
    vi.mocked(listEmployeeCandidates).mockResolvedValue([{ ...employeeFixture, name: "天气助手" }]);
    const { client } = renderPage("/w/platform-engineering/chat?conversation=chat-employee-switch");
    await user.click(await screen.findByRole("button", { name: "编辑后重新发送" }));
    await waitFor(() => expect(roleRunsAPI.getRoleRuns).toHaveBeenCalled());
    await user.click(screen.getByRole("combobox", { name: "成员输入用途" }));
    await waitFor(() => expect(screen.getByRole("option", { name: "修改当前工作需求" }).getAttribute("aria-disabled")).not.toBe("true"));
    await user.click(screen.getByRole("option", { name: "修改当前工作需求" }));
    const input = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await clearInput(user, input);
    await user.type(input, "@天气");
    await user.click(await screen.findByRole("option", { name: /天气助手/ }));
    act(() => client.setQueryData(["chat-work", "platform-engineering", "chat-employee-switch"], []));
    expect(screen.queryByRole("combobox", { name: "成员输入用途" })).toBeNull();
    await user.type(input, "查询北京天气");
    await user.click(screen.getByRole("button", { name: "发送给 天气助手" }));
    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.dispatchRoleAgent).mock.calls[0][0]).toMatchObject({ employeeId: employeeFixture.id, instruction: "@天气助手 查询北京天气" });
    expect(vi.mocked(rpc.dispatchRoleAgent).mock.calls[0][0].workIntent).toBeUndefined();
  });

  it("员工点名在计划模式保留草稿，失败重试保持身份，成功后持续与该员工对话直至切回 SkyBot", async () => {
    vi.mocked(listEmployeeCandidates).mockResolvedValue([{ ...employeeFixture, name: "天气助手" }]);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "天气", createdAt: "2026-09-15T00:00:00Z", updatedAt: "2026-09-15T00:00:00Z" }, messages: [], turns: [], events: [] });
    vi.mocked(rpc.dispatchRoleAgent).mockRejectedValueOnce(new Error("暂时不可用"));
    const user = userEvent.setup();
    renderPage();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "@天气");
    await user.click(await screen.findByRole("option", { name: /天气助手/ }));
    await user.click(screen.getByRole("button", { name: "原生工作模式：默认模式" }));
    await user.click(screen.getByText("规划"));
    await act(async () => input.focus());
    const leaf = input.querySelectorAll("[data-slate-string]");
    const end = leaf[leaf.length - 1].firstChild!;
    const range = document.createRange(); range.setStart(end, end.textContent?.length ?? 0); range.collapse(true);
    const selection = window.getSelection()!; selection.removeAllRanges(); selection.addRange(range); fireEvent.pointerUp(input);
    await user.keyboard("查询北京天气");
    await user.click(screen.getByRole("button", { name: "发送给 天气助手" }));
    expect(await screen.findByText("计划模式暂不支持直接点名执行，请切换到默认模式后发送；草稿与成员选择已保留。")).toBeTruthy();
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: /原生工作模式：/ }));
    await user.click(screen.getByRole("radio", { name: /默认模式/ }));
    await user.click(screen.getByRole("button", { name: "发送给 天气助手" }));
    await screen.findByText(/点名派发失败/);
    expect(readInputText(input)).toBe("@天气助手 查询北京天气");
    expect(screen.getByText("@天气助手", { selector: '[data-slot="prompt-mention"]' })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "重新发送" }));
    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.dispatchRoleAgent).mock.calls[1][0]).toEqual(vi.mocked(rpc.dispatchRoleAgent).mock.calls[0][0]);
    expect(await screen.findByText("@天气助手", { selector: '[data-slot="prompt-mention"]' })).toBeTruthy();
    expect(screen.getByRole("button", { name: "切回 SkyBot" })).toBeTruthy();
    const followUpInput = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await act(async () => followUpInput.focus());
    const followUpLeaves = followUpInput.querySelectorAll("[data-slate-string], [data-slate-zero-width]");
    const followUpEnd = followUpLeaves[followUpLeaves.length - 1].firstChild!;
    const followUpRange = document.createRange();
    followUpRange.setStart(followUpEnd, followUpEnd.textContent?.length ?? 0);
    followUpRange.collapse(true);
    const followUpSel = window.getSelection()!;
    followUpSel.removeAllRanges();
    followUpSel.addRange(followUpRange);
    fireEvent.pointerUp(followUpInput);
    await user.keyboard("明天呢");
    await user.click(screen.getByRole("button", { name: "发送给 天气助手" }));
    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledTimes(3));
    expect(vi.mocked(rpc.dispatchRoleAgent).mock.calls[2][0]).toMatchObject({ employeeId: employeeFixture.id, sessionId: "member-session-1", instruction: "@天气助手 明天呢" });
    await user.click(screen.getByRole("button", { name: "切回 SkyBot" }));
    await waitFor(() => expect(screen.queryByText("@天气助手", { selector: '[data-slot="prompt-mention"]' })).toBeNull());
    const clearedInput = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await waitFor(() => expect(readInputText(clearedInput)).toBe(""));
    await user.keyboard("{Escape}");
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "谢谢");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][16]).toBeUndefined();
  });

  it.each(["templateId", "shareAssetId"] as const)("已雇佣员工优先于同来源市场定义，多个无模板员工保持独立身份：%s", async source => {
    vi.mocked(listEmployeeCandidates).mockResolvedValue([
      { ...employeeFixture, name: "审查成员", [source]: "review-agent" },
      { ...employeeFixture, id: "weather-one", name: "天气助手一" },
      { ...employeeFixture, id: "weather-two", name: "天气助手二" },
    ]);
    vi.mocked(rpc.listMarketplaceAssets).mockResolvedValue([{ id: "review-agent", name: "review", displayName: "审查成员", kind: "agent", status: "active", scope: "public", latestVersion: "1", releases: [{ version: "1", content: { agentKind: "fusion_managed_role" } }] }] as never);
    const user = userEvent.setup();
    renderPage();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "@");
    await screen.findByRole("option", { name: /天气助手二/ });
    expect(screen.getAllByRole("option", { name: /审查成员/ })).toHaveLength(1);
    await user.click(screen.getByRole("option", { name: /天气助手二/ }));
    expect(await screen.findByText("@天气助手二", { selector: '[data-slot="prompt-mention"]' })).toBeTruthy();
    expect(colleagueApi.get).not.toHaveBeenCalledWith(expect.objectContaining({ employeeId: "weather-two" }), expect.anything());
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
  });

  it("员工候选查询失败可重试，尚未确认的员工不会被当作市场资产发送", async () => {
    vi.mocked(listEmployeeCandidates).mockRejectedValueOnce(new Error("employees offline")).mockResolvedValue([{ ...employeeFixture, name: "天气助手" }]);
    const user = userEvent.setup();
    renderPage();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "@天气");
    const popup = await screen.findByRole("dialog", { name: "Agent 候选" });
    await user.click(within(popup).getByRole("button", { name: "重试" }));
    await screen.findByRole("option", { name: /天气助手/ });
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
  });

  it("切换工作区后迟到的员工候选不会进入新草稿", async () => {
    let resolveCandidates!: (employees: typeof employeeFixture[]) => void;
    vi.mocked(listEmployeeCandidates).mockImplementation(scope => scope.workspaceId === "platform-engineering"
      ? new Promise(resolve => { resolveCandidates = resolve; }) : Promise.resolve([]));
    const page = renderEntryPage("/w/platform-engineering/chat?mode=agent&new=1");
    await waitFor(() => expect(listEmployeeCandidates).toHaveBeenCalled());
    await page.navigate("/w/other-workspace/chat?mode=agent&new=1");
    await act(async () => resolveCandidates([{ ...employeeFixture, name: "旧空间员工" }]));
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "@");
    await waitFor(() => expect(screen.queryByRole("option", { name: /旧空间员工/ })).toBeNull());
    expect(vi.mocked(listEmployeeCandidates).mock.calls.some(([scope]) => scope.workspaceId === "other-workspace")).toBe(true);
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("@ 选择只保留草稿；首次发送准备会话并直接派发，不交给 Agent Bot", async () => {
    const user = userEvent.setup();
    const content = { agentKind: "fusion_managed_role", schemaVersion: "v1", name: "fusion-code-reviewer", description: "审查代码", version: "1.0.0", instructions: "独立审查代码", capabilityRefs: [] };
    vi.mocked(rpc.listMarketplaceAssets).mockResolvedValue([
      { id: "review-agent", name: "fusion-code-reviewer", displayName: "审查成员", kind: "agent", status: "active", scope: "public", latestVersion: "1.0.0", releases: [{ version: "1.0.0", content }] },
      { id: "external-a2a", name: "external-reviewer", displayName: "外部审查成员", kind: "agent", status: "active", scope: "public", latestVersion: "1.0.0", releases: [{ version: "1.0.0", content: { ...content, agentKind: "external_a2a" } }] },
    ] as never);
    vi.mocked(rpc.listCapabilities).mockResolvedValue([{ id: "skill-review", kind: "skill", scope: "workspace_private", name: "deploy-review", displayName: "部署审查", owner: "member", releases: [{ version: "1.0.0", sha256: "sha", manifestSha256: "manifest", size: 1, publishedAt: "2026-09-15T00:00:00Z", manifest: { apiVersion: "v1", kind: "skill", name: "deploy-review", owner: "member", version: "1.0.0", raw: "description: 发布前审查" } }], tags: { latest: "1.0.0" }, tagRevision: 1 }] as never);
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue({ conversation: { id: "prepared-chat", workspaceId: "platform-engineering", type: "agent_session" }, messages: [] } as never);
    vi.mocked(rpc.dispatchRoleAgent).mockRejectedValueOnce(Object.assign(new Error("缺少默认执行绑定。"), { code: "role_agent.execution_binding_missing" }));
    renderPage();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "@审查");
    await screen.findByRole("option", { name: /审查成员/ });
    expect(screen.queryByRole("option", { name: /外部审查成员/ })).toBeNull();
    await user.keyboard("{Enter}");
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
    expect(screen.getByText("@审查成员", { selector: '[data-slot="prompt-mention"]' })).toBeTruthy();
    await user.type(input, " /部");
    await user.click(await screen.findByRole("option", { name: /部署审查/ }));
    // 补全通过动画帧恢复光标；先完成该帧，再模拟下一次真实输入。
    await act(async () => { await new Promise<void>(resolve => requestAnimationFrame(() => resolve())); });
    await waitFor(() => { expect(readInputText(input)).toBe("@审查成员  部署审查"); expect(document.activeElement).toBe(input); });
    await user.type(input, "审查变更");
    expect(screen.getByRole("button", { name: "发送给 审查成员" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "发送给 审查成员" }));
    await screen.findByText("点名任务使用该 Agent 已配置的能力，请移除额外 Skill 后发送。");
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
    expect(readInputText(input)).toBe("@审查成员  部署审查审查变更");
    await clearInput(user, input);
    await user.type(input, "@审查");
    await user.click(await screen.findByRole("option", { name: /审查成员/ }));
    await user.paste("x".repeat(16_001));
    await user.click(screen.getByRole("button", { name: "发送给 审查成员" }));
    await screen.findByText("点名任务和引用合计超过 16 KB，请缩小引用内容。");
    expect(rpc.dispatchRoleAgent).not.toHaveBeenCalled();
    await clearInput(user, input);
    await user.type(input, "@审查");
    await user.click(await screen.findByRole("option", { name: /审查成员/ }));
    await user.paste("审查变更");
    expect(readInputText(input)).toBe("@审查成员 审查变更");
    await user.click(screen.getByRole("button", { name: "发送给 审查成员" }));
    await screen.findByText(/点名派发失败：.*请先在 Agent 配置中配置模型后发布.*草稿与目标已保留。/);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.prepareChatConversation).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("button", { name: "重新发送" }));
    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.dispatchRoleAgent).mock.calls[1][0]).toMatchObject({ conversationId: "prepared-chat", agentAssetId: "review-agent", releaseVersion: "1.0.0", instruction: "@审查成员 审查变更" });
    expect(rpc.prepareChatConversation).toHaveBeenCalledTimes(1);
    expect(vi.mocked(rpc.dispatchRoleAgent).mock.calls[1][0].idempotencyKey).toBe(vi.mocked(rpc.dispatchRoleAgent).mock.calls[0][0].idempotencyKey);
  });

  it("全自动模式下点名派发将 actionMode 传入 prepareChatConversation 与 dispatchRoleAgent", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatActionModeSettings).mockResolvedValue({
      userDefault: { mode: "automatic", revision: 1 },
      workspaceMaximum: { mode: "automatic", revision: 1 },
      requestedMode: "automatic",
      effectiveMode: "automatic",
      limitedByWorkspace: false,
      policyRevision: "agent-action-policy.v1",
    });
    const content = { agentKind: "fusion_managed_role", schemaVersion: "v1", name: "fusion-ops-query", description: "运营查询", version: "1.0.0", instructions: "查询运营数据", capabilityRefs: [] };
    vi.mocked(rpc.listMarketplaceAssets).mockResolvedValue([
      { id: "ops-agent", name: "fusion-ops-query", displayName: "运营查询助手", kind: "agent", status: "active", scope: "public", latestVersion: "1.0.0", releases: [{ version: "1.0.0", content }] },
    ] as never);
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue({ conversation: { id: "prepared-auto-chat", workspaceId: "platform-engineering", type: "agent_session", actionMode: "automatic" }, messages: [] } as never);
    renderPage();
    expect(await screen.findByRole("button", { name: "操作授权：全自动" })).toBeTruthy();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "@运营");
    await user.click(await screen.findByRole("option", { name: /运营查询助手/ }));
    await user.paste("现在有几个用户？");
    await user.click(screen.getByRole("button", { name: "发送给 运营查询助手" }));
    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledOnce());
    expect(rpc.prepareChatConversation).toHaveBeenCalledWith(
      "platform-engineering",
      expect.any(String),
      expect.any(String),
      undefined,
      expect.anything(),
      undefined,
      undefined,
      undefined,
      "automatic",
    );
    expect(rpc.dispatchRoleAgent).toHaveBeenCalledWith(expect.objectContaining({
      conversationId: "prepared-auto-chat",
      agentAssetId: "ops-agent",
      instruction: "@运营查询助手 现在有几个用户？",
      actionMode: "automatic",
    }));
  });

  it("仅接受语义一致的嵌套 Agent 环境配置", () => {
    const expected = { environmentId: "env-1", artifacts: [{ kind: "agent" as const, id: "agent-1", version: "1.0.0", templateVersion: "3" }, { kind: "mcp" as const, id: "mcp-1", version: "2.0.0", templateVersion: "4" }] };
    expect(sameRoleAgentArtifactConfiguration({ environmentId: "env-1", artifacts: [...expected.artifacts].reverse() }, expected)).toBe(true);
    expect(sameRoleAgentArtifactConfiguration({ environmentId: "env-1", artifacts: [{ ...expected.artifacts[0], templateVersion: "5" }, expected.artifacts[1]] }, expected)).toBe(false);
  });
  it("将 legacy Messages 会话推断为冻结的 Claude 运行时，并按 runtimeId 请求模型", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "legacy-messages", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "", title: "旧 Messages", createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:00Z" },
      messages: [],
      turns: [{ id: "turn-legacy", conversationId: "legacy-messages", workspaceId: "platform-engineering", userId: "member", messageId: "message-legacy", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "succeeded", revision: 1, nextEventSequence: 1, createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:00Z", model: { gatewayId: "gateway", logicalModel: "claude-model", protocol: "anthropic-messages" } }],
    });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=legacy-messages");
    const picker = await screen.findByRole("button", { name: "模型设置" });
    await waitFor(() => expect(picker.textContent).toContain("Claude"));
    expect(screen.queryByRole("combobox", { name: "选择 Agent 运行时" })).toBeNull();
    await user.click(picker);
    expect((await screen.findByLabelText("已冻结运行时")).textContent).toContain("会话开始后不可更换");
    expect(screen.getByRole("button", { name: "Claude" })).toHaveProperty("disabled", true);
    await waitFor(() => expect(rpc.readNativeConfiguration).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "platform-engineering", snapshot: true }), expect.anything()));
  });

  it("按 Workspace、会话和新会话模式隔离草稿，发送后只清空当前草稿", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockImplementation(async (workspaceId, conversationId) => ({
      conversation: { id: conversationId, userId: "member", workspaceId, type: "agent_session", runtimeId: "codex", title: "草稿隔离", createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:00Z" },
      messages: [],
    }));
    renderDraftPage();
    const composer = () => screen.getByRole("textbox", { name: "描述要完成的工作" }) as HTMLTextAreaElement;

    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer(), "工作区 A 的会话草稿");
    await user.click(screen.getByRole("button", { name: "切到工作区 B 会话" }));
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("");
    await user.type(composer(), "工作区 B 的会话草稿");

    await user.click(screen.getByRole("button", { name: "切到工作区 A 会话" }));
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("工作区 A 的会话草稿");
    await user.click(screen.getByRole("button", { name: "切到工作区 B 会话" }));
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("工作区 B 的会话草稿");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expectChatSend("workspace-b", "工作区 B 的会话草稿", "chat-1", expect.any(String), undefined, "smart_approval", "agent_session", undefined, undefined, { gatewayId: "gateway", model: "model-a" }, undefined, "codex"));
    expect(readInputText(composer())).toBe("");

    await user.click(screen.getByRole("button", { name: "切到 Agent 新会话" }));
    await user.type(composer(), "Agent 新会话草稿");
    await user.click(screen.getByRole("button", { name: "切到 Assistant 新会话" }));
    expect(readInputText(screen.getByRole("textbox", { name: "询问助手" }))).toBe("");
    fireEvent.change(screen.getByRole("textbox", { name: "询问助手" }), {target: {value: "Assistant 新会话草稿"}});
    await user.click(screen.getByRole("button", { name: "切到 Agent 新会话" }));
    expect(readInputText(composer())).toBe("Agent 新会话草稿");
    await user.click(screen.getByRole("button", { name: "切到 Assistant 新会话" }));
    expect(readInputText(screen.getByRole("textbox", { name: "询问助手" }))).toBe("Assistant 新会话草稿");
  });

  it("新建 Quick Chat 的身份不会切换普通 Assistant 的未发送草稿", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockImplementation(async (workspaceId, id) => ({ conversation: { id, workspaceId, userId: "member", type: "agent_session", runtimeId: "pi", title: "会话", createdAt: "", updatedAt: "" }, messages: [] }));
    renderDraftPage();
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.click(screen.getByRole("button", { name: "切到 Assistant 新会话" }));
    fireEvent.change(await screen.findByRole("textbox", { name: "询问助手" }), { target: { value: "独立助手草稿" } });
    await user.click(screen.getByRole("button", { name: "切到带标识的 Quick Chat" }));
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "新的 Quick 草稿");
    await user.click(screen.getByRole("button", { name: "切到 Assistant 新会话" }));
    expect(readInputText(await screen.findByRole("textbox", { name: "询问助手" }))).toBe("独立助手草稿");
    await user.click(screen.getByRole("button", { name: "切到 Agent 新会话" }));
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("新的 Quick 草稿");
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
  });

  it("通过 WorkspaceChatDraftProvider 在 Chat 路由卸载后保留当前会话草稿", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "草稿恢复", createdAt: "2026-09-16T00:00:00Z", updatedAt: "2026-09-16T00:00:00Z" },
      messages: [],
    });
    renderRoutedDraftPage();

    const composer = await routedChatComposer();
    await user.type(composer, "切换 Cowork 二级导航前的草稿");
    await user.click(screen.getByRole("button", { name: "切到 Workflow" }));
    expect(document.querySelector("[data-slate-editor]")).toBeNull();
    await user.click(screen.getByRole("button", { name: "切回 Chat" }));
    expect(readInputText(await routedChatComposer())).toBe("切换 Cowork 二级导航前的草稿");
  });

  it("新会话首次发送切换到服务端会话后保持空草稿", async () => {
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&new=1");
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "创建后的下一条不应复用首条草稿");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expectChatSend("platform-engineering", "创建后的下一条不应复用首条草稿", "project-main", expect.any(String), undefined, "smart_approval", "agent_session", undefined, undefined, { gatewayId: "gateway", model: "model-a" }, undefined, "pi"));
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("");
  });

  it.each(["quick", "discussion"] as const)("%s 新入口直接进入草稿，首次发送等待真实准备并原位重查", async mode => {
    const detail: ChatConversationDetail = { conversation: { id: "immersive-chat", userId: "member", workspaceId: "platform-engineering", projectId: mode === "discussion" ? "project-a" : undefined, projectRole: mode === "discussion" ? "discussion" : undefined, type: "agent_session", runtimeId: "pi", title: "新会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(detail);
    vi.mocked(preparationApi.getChatConversationPreparation).mockRejectedValue(new Error("temporary network failure"));
    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&new=1"]}><Routes><Route path="/w/:workspaceId/chat" element={<WorkspaceChatDraftProvider><QuickChatWithNavigation /></WorkspaceChatDraftProvider>} /></Routes></MemoryRouter></QueryClientProvider>);
    if (mode === "quick") await user.click(await screen.findByRole("button", { name: "新建会话" }));
    else {
      await user.click(await screen.findByRole("button", { name: "更多操作: Project A" }));
      await user.click(screen.getByRole("menuitem", { name: "新建子讨论" }));
    }
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "首次发送保留");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await screen.findByText("无法读取资源准备状态。请重试，当前会话会保留。");
    expect(screen.getAllByRole("heading", { name: "准备会话资源" })).toHaveLength(1);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.prepareChatConversation).toHaveBeenCalledOnce();
    if (mode === "discussion") expect(rpc.prepareChatConversation).toHaveBeenCalledWith("platform-engineering", expect.any(String), "pi", "project-a", { kind: "cloud" }, undefined, "discussion");
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] });
    await user.click(screen.getByRole("button", { name: "重新检查" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][2]).toBe("immersive-chat");
    if (mode === "discussion") expect(vi.mocked(rpc.sendChatMessage).mock.calls[0].at(-1)).toBe("discussion");
    expect(projectAPI.bindChatProjectMain).not.toHaveBeenCalled();
  });

  it("输入区创建项目进入新项目，返回 Quick Chat 保留原草稿", async () => {
    vi.mocked(rpc.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
    const project = { id: "created-project", workspaceId: "platform-engineering", userId: "member", name: "独立项目", rootPath: "/projects/created", kind: "project" as const, revision: 1, archived: false, createdAt: "", updatedAt: "" };
    vi.mocked(projectAPI.createChatProject).mockImplementation(async () => {
      vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
      return project;
    });
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient()}><MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&new=1"]}><Routes><Route path="/w/:workspaceId/chat" element={<WorkspaceChatDraftProvider><QuickChatWithNavigation /></WorkspaceChatDraftProvider>} /></Routes></MemoryRouter></QueryClientProvider>);
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "保留Quick草稿");
    await user.click(screen.getByRole("combobox", { name: "选择项目" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "创建项目" }));
    await user.type(await screen.findByRole("textbox", { name: "项目名称" }), "独立项目");
    await user.click(screen.getByRole("button", { name: "创建项目" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/platform-engineering/chat?mode=agent&project=created-project"));
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("");
    expect(projectAPI.createChatProject).toHaveBeenCalledOnce();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(projectAPI.bindChatProjectMain).not.toHaveBeenCalled();
    await user.click(screen.getByRole("combobox", { name: "选择项目" }));
    await user.click(screen.getByRole("option", { name: "不在项目中工作" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/platform-engineering/chat?mode=agent&new=1"));
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("保留Quick草稿");
  });

  it.each([
    ["loaded", "pi"], ["pending", "pi"], ["failed", "pi"], ["loaded", "codex"],
  ] as const)("项目主协作隐藏协调者运行器，保留成员绑定（目录%s，主运行器%s）", async (catalogState, runtimeId) => {
    const runtimes = await rpc.listAgentRuntimeCatalog("platform-engineering");
    const catalog = runtimes.map(runtime => ({ ...runtime, displayName: `目录中的 ${runtime.runtimeId}` }));
    if (catalogState === "pending") vi.mocked(rpc.listAgentRuntimeCatalog).mockImplementation(() => new Promise(() => {}));
    else if (catalogState === "failed") vi.mocked(rpc.listAgentRuntimeCatalog).mockRejectedValue(new Error("catalog unavailable"));
    else vi.mocked(rpc.listAgentRuntimeCatalog).mockResolvedValue(catalog);
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "project-main", projectId: project.id, userId: "member", workspaceId: project.workspaceId, type: "agent_session", runtimeId, title: "项目主会话", createdAt: "", updatedAt: "" }, messages: [] });
    vi.mocked(rpc.getRoleAgentState).mockResolvedValue({ recommendations: [], events: [], sessions: [{ id: "independent-member", recommendationId: "member-recommendation", conversationId: "project-main", workspaceId: project.workspaceId, userId: "member", agent: { ...roleAgentLock, executionKind: "fusion_managed_role" }, executionBinding: { runtimeId: "pi", gatewayId: "gateway", model: "model-a" }, status: "ready", revision: 1, createdAt: "", updatedAt: "" }] });
    const user = userEvent.setup();
    renderPage(`/w/platform-engineering/chat?mode=agent&project=${project.id}&conversation=project-main`);
    await screen.findByRole("tab", { name: "任务总览" });
    const collaborationTrigger = await screen.findByRole("button", { name: "打开 Agent 协作" });
    const workspaceTrigger = screen.getByRole("button", { name: "工作区" });
    expect(workspaceTrigger.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByRole("button", { name: "会话更多操作" })).toBeNull();
    await user.click(collaborationTrigger);
    const collaboration = within(await screen.findByRole("dialog", { name: "协作" }));
    expect(screen.getByRole("button", { name: "工作区" })).toBe(workspaceTrigger);
    const mainAgent = within(await collaboration.findByRole("region", { name: "主 Agent" }, { timeout: 5000 }));
    expect(mainAgent.getByText("SkyBot", { exact: true })).toBeTruthy();
    expect(mainAgent.queryByText(/Pi|pi|codex|Codex/)).toBeNull();
    expect(collaboration.getByText(`security-reviewer · ${catalogState === "loaded" ? "目录中的 pi" : "pi"} · model-a`)).toBeTruthy();
    expect(collaboration.queryByText(/v1\.4\.0/)).toBeNull();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("普通项目讨论的主协作身份仍展示目录运行器名称", async () => {
    const runtimes = await rpc.listAgentRuntimeCatalog("platform-engineering");
    vi.mocked(rpc.listAgentRuntimeCatalog).mockResolvedValue(runtimes.map(runtime => ({ ...runtime, displayName: `目录中的 ${runtime.runtimeId}` })));
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "project-discussion", projectId: project.id, projectRole: "discussion", userId: "member", workspaceId: project.workspaceId, type: "agent_session", runtimeId: "codex", title: "项目讨论", createdAt: "", updatedAt: "" }, messages: [] });
    const user = userEvent.setup();
    renderPage(`/w/platform-engineering/chat?mode=agent&project=${project.id}&conversation=project-discussion`);
    await user.click(await screen.findByRole("button", { name: "打开 Agent 协作" }));
    const collaboration = within(await screen.findByRole("dialog", { name: "协作" }));
    expect(within(await collaboration.findByRole("region", { name: "主 Agent" })).getByText("SkyBot · 目录中的 codex")).toBeTruthy();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("再次进入当前 Project 主会话时重新检查资源，不能沿用旧 ready 缓存", async () => {
    const project = { id: "project-a", userId: "member", workspaceId: "platform-engineering", name: "Project A", kind: "project" as const, mainConversationId: "project-main", rootPath: "/workspace/projects/a", revision: 1, archived: false, createdAt: "", updatedAt: "" };
    const detail: ChatConversationDetail = { conversation: { id: "project-main", userId: "member", workspaceId: project.workspaceId, projectId: project.id, type: "agent_session", runtimeId: "pi", title: "主会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const user = userEvent.setup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main"]}><Routes><Route path="/w/:workspaceId/chat" element={<QuickChatWithNavigation />} /></Routes></MemoryRouter></QueryClientProvider>);
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    vi.mocked(preparationApi.getChatConversationPreparation).mockRejectedValue(new Error("workspace unavailable"));
    await user.click(screen.getByRole("button", { name: "新建会话" }));
    await user.click(screen.getByRole("link", { name: "Project A" }));
    await screen.findByText("无法读取资源准备状态。请重试，当前会话会保留。");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("深链资源读取失败时禁用聊天，重新核对后保留原草稿", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-ready", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "已有会话", createdAt: "", updatedAt: "" }, messages: [] });
    const page = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-ready");
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "保留的草稿");
    vi.mocked(preparationApi.getChatConversationPreparation).mockRejectedValue(new Error("offline"));
    await act(async () => { await page.client.invalidateQueries({ queryKey: ["chat-conversation-preparation"] }); });
    await screen.findByText("无法读取资源准备状态。请重试，当前会话会保留。");
    expect(screen.queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] });
    await user.click(screen.getByRole("button", { name: "重新检查" }));
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("保留的草稿");
  });

  it("快速首条消息等待真实准备，离开页面后旧响应不能提交", async () => {
    const finishes: Array<(value: Awaited<ReturnType<typeof preparationApi.getChatConversationPreparation>>) => void> = [];
    vi.mocked(preparationApi.getChatConversationPreparation).mockImplementation(() => new Promise(resolve => { finishes.push(resolve); }));
    const user = userEvent.setup();
    const page = renderPage("/w/platform-engineering/chat?mode=agent&new=1");
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "等待仓库完成");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await screen.findByLabelText("准备会话资源");
    await waitFor(() => expect(finishes.length).toBeGreaterThan(0));
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    page.unmount();
    await act(async () => { finishes.forEach(finish => finish({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] })); });
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("首次准备轮询瞬时失败后，准备查询就绪时只续发一次", async () => {
    vi.mocked(preparationApi.getChatConversationPreparation)
      .mockRejectedValueOnce(new Error("temporary network failure"))
      .mockResolvedValue({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&new=1");
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "恢复首次发送");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expectChatSend("platform-engineering", "恢复首次发送", "project-main", expect.any(String), undefined, "smart_approval", "agent_session", undefined, undefined, { gatewayId: "gateway", model: "model-a" }, undefined, "pi"));
    expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1);
  });

  it("已交付输入在自动重试等待期间保留历史气泡", async () => {
    const detail = queuedInputDetail();
    detail.messages[1].deliveredAt = detail.messages[1].createdAt;
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    expect((await screen.findByText("第二条输入", { selector: "p" })).textContent).toBe("第二条输入");
    expect(screen.queryByRole("region", { name: "消息队列" })).toBeNull();
    expect(screen.queryByRole("button", { name: "第 1 条消息的更多操作" })).toBeNull();
  });

  it("空 Turn 正文回退原消息并用于队列展示和编辑", async () => {
    const detail = queuedInputDetail();
    detail.turns![1]!.text = "";
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    const queue = await screen.findByRole("region", { name: "消息队列" });
    expect(within(queue).getByText("第二条输入")).toBeTruthy();
    await queueAction("编辑消息");
    expect(readInputText(screen.getByRole("textbox", { name: "排队消息内容" }))).toBe("第二条输入");
  });

  it("编辑无版本的排队消息后，队列和投递历史都显示新正文", async () => {
    const user = userEvent.setup();
    let server = queuedInputDetail();
    server = { ...server, messages: server.messages.map(message => message.id === "message-second" ? { ...message, contentRevision: 0, content: [{ type: "text", text: "第二条输入" }] } : message), turns: server.turns!.map(turn => turn.id === "turn-second" ? { ...turn, text: "" } : turn), queue: { revision: 1, paused: false } };
    vi.mocked(rpc.getChatConversation).mockImplementation(async () => server);
    vi.mocked(rpc.controlChatQueue).mockImplementation(async input => {
      server = { ...server, queue: { revision: input.expectedQueueRevision + 1, paused: false, editingTurnId: input.action === "begin_edit" ? input.turnId : undefined } };
      return server;
    });
    vi.mocked(rpc.updateQueuedChatMessage).mockImplementation(async (_workspace, _conversation, _turn, text) => {
      server = { ...server, messages: server.messages.map(message => message.id === "message-second" ? { ...message, text, contentRevision: 0, content: [{ type: "text", text }] } : message), turns: server.turns!.map(turn => turn.id === "turn-second" ? { ...turn, revision: 2, text: "" } : turn) };
      return server.turns![1]!;
    });
    const page = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    expect(await screen.findByText("第二条输入")).toBeTruthy();
    await queueAction("编辑消息");
    const editor = screen.getByRole("textbox", { name: "排队消息内容" });
    await clearInput(user, editor);
    await user.type(editor, "编辑后的排队输入");
    await user.click(screen.getByRole("button", { name: "保存修改" }));
    await waitFor(() => expect(within(screen.getByRole("region", { name: "消息队列" })).getByText("编辑后的排队输入")).toBeTruthy());
    expect(rpc.updateQueuedChatMessage).toHaveBeenCalledWith("platform-engineering", "chat-serial", "turn-second", "编辑后的排队输入", 1, undefined);
    server = { ...server, messages: server.messages.map(message => message.id === "message-second" ? { ...message, deliveredAt: message.createdAt } : message), turns: server.turns!.map(turn => turn.id === "turn-first" ? { ...turn, status: "succeeded" } : { ...turn, status: "running" }) };
    await act(async () => { await page.client.invalidateQueries({ queryKey: ["chat", "platform-engineering", "chat-serial"] }); });
    await waitFor(() => expect(document.querySelector('[data-chat-message-id="message-second"]')?.textContent).toContain("编辑后的排队输入"));
    expect(page.client.getQueryData<ChatConversationDetail>(["chat", "platform-engineering", "chat-serial"])?.messages[1]).toMatchObject({ text: "编辑后的排队输入", content: [{ type: "text", text: "编辑后的排队输入" }] });
  });

  it("前一轮执行中，排队输入只出现在队列且侧聊入口不出现在历史消息", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue(queuedInputDetail());
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    expect(await screen.findByText("第一条输入")).toBeTruthy();
    expect(document.querySelector("[data-chat-message-id=message-second]")).toBeNull();
    expect(document.querySelectorAll("[data-chat-message-id]")).toHaveLength(1);
    expect(screen.queryByRole("slider", { name: "会话消息导航" })).toBeNull();
    const queue = screen.getByRole("region", { name: "消息队列" });
    expect(within(queue).getByText(/第二条输入/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "从此消息侧聊" })).toBeNull();
    expect(within(queue).getByRole("button", { name: "第 1 条消息的更多操作" })).toBeTruthy();
  });

  it("取消未发送的排队消息后不把正文移入已发送历史，也不触发主会话或侧聊发送", async () => {
    const initial = queuedInputDetail();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(initial);
    vi.mocked(rpc.cancelChatTurn).mockImplementationOnce(async () => {
      const turn = { ...initial.turns![1], status: "canceled" as const, revision: 2 };
      vi.mocked(rpc.getChatConversation).mockResolvedValue({ ...initial, turns: [initial.turns![0], turn] });
      return { turn, event: { cursor: 1, turnId: turn.id, sequence: 1, type: "turn.canceled", data: { status: "canceled" }, occurredAt: "2026-09-10T00:00:02Z" } };
    });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    const queue = await screen.findByRole("region", { name: "消息队列" });
    await userEvent.click(within(queue).getByRole("button", { name: "撤销第 1 条消息" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "消息队列" })).toBeNull());
    expect(document.querySelector("[data-chat-message-id=message-second]")).toBeNull();
    expect(screen.queryByText("第二条输入")).toBeNull();
    expect(rpc.cancelChatTurn).toHaveBeenCalledExactlyOnceWith("platform-engineering", "chat-serial", "turn-second", 1);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.sendSidecarChat).not.toHaveBeenCalled();
    expect(screen.getByText("第一条输入")).toBeTruthy();
  });

  it.each(["deliveredAt", "running-event", "retry"])("已执行后取消或取消重试仍保留原始消息历史（%s）", async (evidence) => {
    const detail = queuedInputDetail();
    detail.turns![1] = { ...detail.turns![1], status: "canceled", revision: 3 };
    if (evidence === "deliveredAt") detail.messages[1].deliveredAt = "2026-09-10T00:00:02Z";
    if (evidence === "running-event") detail.events = [{ cursor: 1, turnId: "turn-second", sequence: 2, type: "turn.running", data: {}, occurredAt: "2026-09-10T00:00:02Z" }];
    if (evidence === "retry") detail.turns![1].retrySourceTurnId = "original-failed-turn";
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    expect(await screen.findByText("第二条输入")).toBeTruthy();
    expect(document.querySelector("[data-chat-message-id=message-second]")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "消息队列" })).toBeNull();
  });

  it("停止操作收进输入表单，只取消运行中的 Turn 并保留排队控制", async () => {
    const user = userEvent.setup();
    const detail = queuedInputDetail();
    detail.turns![0]!.revision = 7;
    detail.turns![1]!.revision = 3;
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");

    const queue = await screen.findByRole("region", { name: "消息队列" });
    const composer = screen.getByRole("textbox", { name: "描述要完成的工作" });
    const form = composer.closest("form")!;
    expect(document.querySelector("[data-slot=chat-turn-status]")).toBeNull();
    expect(queue.compareDocumentPosition(form) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const stop = within(form).getByRole("button", { name: "停止" });
    expect(stop.getAttribute("type")).toBe("button");
    await user.click(composer);
    await user.keyboard("{Enter}");
    expect(rpc.cancelChatTurn).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await user.click(stop);
    await waitFor(() => expect(rpc.cancelChatTurn).toHaveBeenCalledWith("platform-engineering", "chat-serial", "turn-first", 7, undefined, undefined));
    expect(rpc.cancelChatTurn).toHaveBeenCalledTimes(1);
    const retainedQueue = screen.getByRole("region", { name: "消息队列" });
    expect(within(retainedQueue).getByRole("button", { name: "第 1 条消息的更多操作" })).toBeTruthy();
    expect(within(retainedQueue).getByRole("button", { name: "撤销第 1 条消息" })).toBeTruthy();
    await queueAction("编辑消息");
    expect(readInputText(screen.getByRole("textbox", { name: "排队消息内容" }))).toBe("第二条输入");

    await user.type(composer, "第三条输入");
    await user.click(screen.getByRole("button", { name: "加入待发送队列" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1));
  });

  it("运行中输入切换为排队，连续鼠标和 Enter 提交后恢复停止，完成后恢复发送", async () => {
    const user = userEvent.setup();
    let detail = queuedInputDetail();
    vi.mocked(rpc.getChatConversation).mockImplementation(async () => detail);
    vi.mocked(rpc.sendChatMessage).mockImplementation(async (_workspace, text) => {
      const index = detail.messages.length;
      detail = { ...detail, messages: [...detail.messages, { ...detail.messages[1], id: `message-${index}`, text }], turns: [...detail.turns!, { ...detail.turns![1], id: `turn-${index}`, messageId: `message-${index}`, text }] };
      return detail;
    });
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    await screen.findByRole("button", { name: "停止" });
    const composer = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "第三条输入");
    expect(screen.getByRole("button", { name: "停止" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "加入待发送队列" }));
    await screen.findByRole("button", { name: "停止" });
    await user.type(composer, "第四条输入{Enter}");
    await screen.findByRole("button", { name: "停止" });
    expect(vi.mocked(rpc.sendChatMessage).mock.calls.map(call => call[1])).toEqual(["第三条输入", "第四条输入"]);
    expect(rpc.cancelChatTurn).not.toHaveBeenCalled();
    const queue = screen.getByRole("region", { name: "消息队列" });
    await user.click(screen.getByRole("button",{name:"展开消息队列"}));
    for (const text of ["第二条输入", "第三条输入", "第四条输入"]) expect(within(queue).getByText(text)).toBeTruthy();
    detail = { ...detail, turns: detail.turns!.map(turn => ({ ...turn, status: "succeeded", revision: turn.revision + 1 })) };
    await act(async () => { client.setQueryData(["chat", "platform-engineering", "chat-serial"], detail); });
    await waitFor(() => expect(screen.queryByRole("button", { name: "停止" })).toBeNull());
    expect(screen.getByRole("button", { name: "发送给助手" })).toHaveProperty("disabled", true);
    await user.type(composer, "继续");
    expect(screen.getByRole("button", { name: "发送给助手" })).toHaveProperty("disabled", false);
  });

  it("键盘停止显示等待并防止重复取消，失败可重试且保留队列和草稿输入能力", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(queuedInputDetail());
    let rejectCancel!: (reason: Error) => void;
    vi.mocked(rpc.cancelChatTurn).mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectCancel = reject; }));
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    const stop = await screen.findByRole("button", { name: "停止" });
    stop.focus();
    await user.keyboard("{Enter}");
    const pending = await screen.findByRole("button", { name: "正在停止" });
    expect(pending).toHaveProperty("disabled", true);
    await user.click(pending);
    expect(rpc.cancelChatTurn).toHaveBeenCalledTimes(1);
    const composer = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "停止期间的新草稿");
    expect(screen.getByRole("button", { name: "加入待发送队列" })).toHaveProperty("disabled", false);
    await act(async () => { rejectCancel(new Error("offline")); });
    expect(await screen.findByText("停止请求失败，请重试。")).toBeTruthy();
    expect(readInputText(composer)).toBe("停止期间的新草稿");
    expect(screen.getByRole("region", { name: "消息队列" })).toBeTruthy();
    await clearInput(user, composer);
    expect(screen.getByRole("button", { name: "停止" })).toHaveProperty("disabled", false);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it.each([
    ["received", "已接收，待处理"], ["accepted", "主会话已接收，待处理"],
    ["delivered", "已交给主会话"], ["unknown", "是否处理尚未确认，请勿重复发送"],
    ["cancelled", "已停止，未处理"], ["failed", "未处理，请编辑后重发"],
  ] as const)("项目主会话回读%s状态，保留用户输入且不自动重发", async (state, label) => {
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "main-input" }], total: 1 });
    const message = { id: "input-message", conversationId: "main-input", role: "user" as const, action: "main_input" as const, turnId: "internal", text: "持久补充要求", createdAt: "", mainInput: { id: "input", messageId: "input-message", turnId: "internal", state, createdAt: "", updatedAt: "" } };
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "main-input", userId: "member", workspaceId: project.workspaceId, projectId: project.id, runtimeId: "codex", type: "agent_session", title: "主会话", createdAt: "", updatedAt: "" }, messages: [
      { id: "coordination", conversationId: "main-input", role: "system", action: "project_thread_coordination", turnId: "internal", text: "内部协调", createdAt: "" }, message,
      { id: "public-reply", conversationId: "main-input", role: "assistant", action: "main_input_reply", turnId: "internal", text: "这是补充输入的公开回复", createdAt: "" },
      { id: "hidden-reply", conversationId: "main-input", role: "assistant", turnId: "internal", text: "原内部回复不能解禁", createdAt: "" },
    ], events: [{ cursor: 1, turnId: "internal", sequence: 1, type: "agent.acp", data: { kind: "message", text: "内部ACP正文仍隐藏" }, occurredAt: "" }] });
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=main-input");
    expect(await screen.findByText(label)).toBeTruthy();
    expect(screen.getByText("持久补充要求")).toBeTruthy();
    expect(screen.queryByText("内部协调")).toBeNull();
    expect(await screen.findByText("这是补充输入的公开回复")).toBeTruthy();
    expect(screen.queryByText("原内部回复不能解禁")).toBeNull();
    expect(screen.queryByText("内部ACP正文仍隐藏")).toBeNull();
    expect(screen.queryByLabelText("已冻结运行时")).toBeNull();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "重试" })).toBeNull();
    if (state === "failed" || state === "cancelled") {
      await userEvent.setup().click(screen.getByRole("button", { name: "编辑后重新发送" }));
      expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("持久补充要求");
      expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    } else expect(screen.queryByRole("button", { name: "编辑后重新发送" })).toBeNull();
  });

  it.each(["paused", "editing", "both"])("存量主会话%s仅显式恢复历史输入，按最新修订结束编辑再恢复且保留草稿", async kind => {
    const base = queuedInputDetail(), user = userEvent.setup();
    let detail: ChatConversationDetail = { ...base, conversation: { ...base.conversation, projectId: "project-a", runtimeId: "pi" }, queue: { revision: 9, paused: kind !== "editing", editingTurnId: kind !== "paused" ? "turn-second" : undefined } };
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "chat-serial" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockImplementation(async () => detail);
    vi.mocked(rpc.controlChatQueue).mockImplementation(async request => {
      detail = { ...detail, queue: { revision: request.expectedQueueRevision + 2, paused: request.action === "resume" ? false : detail.queue!.paused, editingTurnId: undefined } };
      return detail;
    });
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=chat-serial");
    expect(await screen.findByText("此会话有暂停的历史输入")).toBeTruthy();
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "恢复前独立草稿");
    expect(rpc.controlChatQueue).not.toHaveBeenCalled();
    expect(screen.queryByRole("region", { name: "消息队列" })).toBeNull();
    expect(screen.queryByRole("button", { name: "继续发送" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "恢复处理" }));
    await waitFor(() => expect(screen.queryByText("此会话有暂停的历史输入")).toBeNull());
    const calls = vi.mocked(rpc.controlChatQueue).mock.calls.map(([request]) => request);
    expect(calls.map(request => [request.action, request.expectedQueueRevision])).toEqual(kind === "paused" ? [["resume", 9]] : [["end_edit", 9], ["resume", 11]]);
    expect(readInputText(composer)).toBe("恢复前独立草稿");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.cancelChatTurn).not.toHaveBeenCalled();
  });

  it.each(["failure", "unmount"])("历史恢复%s不继续resume，不覆盖或发送草稿", async scenario => {
    const base = queuedInputDetail(), user = userEvent.setup();
    const detail: ChatConversationDetail = { ...base, conversation: { ...base.conversation, projectId: "project-a", runtimeId: "pi" }, queue: { revision: 9, paused: true, editingTurnId: "turn-second" } };
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "chat-serial" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    let resolve!: (detail: ChatConversationDetail) => void, reject!: (error: Error) => void;
    vi.mocked(rpc.controlChatQueue).mockImplementation(() => new Promise((yes, no) => { resolve = yes; reject = no; }));
    vi.mocked(rpc.sendChatMessage).mockRejectedValue(new HTTPClientError(409, "chat.conflict", "paused"));
    const { unmount } = renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=chat-serial");
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "暂停期间保留的输入{Enter}");
    expect(await screen.findByText("历史输入尚未恢复，当前输入已保留。请先恢复处理后再发送。")).toBeTruthy();
    expect(readInputText(composer)).toBe("暂停期间保留的输入");
    await user.click(screen.getByRole("button", { name: "恢复处理" }));
    await waitFor(() => expect(rpc.controlChatQueue).toHaveBeenCalledOnce());
    if (scenario === "failure") {
      await act(async () => reject(new Error("revision conflict")));
      expect(await screen.findByText("历史输入尚未恢复，请重试。")).toBeTruthy();
      expect(readInputText(composer)).toBe("暂停期间保留的输入");
    } else {
      unmount();
      await act(async () => resolve({ ...detail, queue: { ...detail.queue!, revision: 11, editingTurnId: undefined } }));
    }
    expect(vi.mocked(rpc.controlChatQueue).mock.calls.map(([request]) => request.action)).toEqual(["end_edit"]);
    expect(rpc.sendChatMessage).toHaveBeenCalledOnce();
  });

  it("普通主会话按持久分段显示一次，实时尾段跟随已消费输入且不跨过待处理输入", async () => {
    const base = queuedInputDetail(), project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "chat-serial" }], total: 1 });
    const pending = { id: "pending-input", conversationId: "chat-serial", turnId: "turn-first", role: "user" as const, action: "main_input" as const, text: "尚未消费的新要求", mainInput: { id: "pending-input", messageId: "pending-input", turnId: "turn-first", state: "received" as const, createdAt: "", updatedAt: "" }, createdAt: "" };
    let detail: ChatConversationDetail = { ...base, conversation: { ...base.conversation, projectId: project.id, runtimeId: "pi" }, turns: [{ ...base.turns![0], text: "整轮聚合绝不能盖回" }], messages: [base.messages[0],
      { id: "saved-first", conversationId: "chat-serial", turnId: "turn-first", role: "assistant", action: "main_input_reply", text: "已保存第一段", nativeSequence: 3, createdAt: "" },
      { id: "consumed-input", conversationId: "chat-serial", turnId: "turn-first", role: "user", action: "main_input", text: "已消费的新要求", mainInput: { ...pending.mainInput, id: "consumed-input", messageId: "consumed-input", state: "delivered" }, createdAt: "" },
      { id: "saved-second", conversationId: "chat-serial", turnId: "turn-first", role: "assistant", action: "main_input_reply", inputId: "consumed-input", text: "已保存第二段", nativeSequence: 7, createdAt: "" }, pending,
    ], events: [2, 6, 8, 9].map(sequence => ({ cursor: sequence, sequence, turnId: "turn-first", type: "agent.acp", data: { kind: sequence === 9 ? "completed" : "message", sequence, text: sequence === 8 ? "当前未保存尾段" : "重复原生聚合不能显示" }, occurredAt: "" })) };
    vi.mocked(rpc.getChatConversation).mockImplementation(async () => detail);
    const { client, container } = renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=chat-serial");
    expect(await screen.findByText("已保存第一段")).toBeTruthy();
    expect(screen.getAllByText("已保存第二段")).toHaveLength(1);
    expect(await screen.findByText("当前未保存尾段")).toBeTruthy();
    expect(screen.queryByText("重复原生聚合不能显示")).toBeNull();
    const ids = [...container.querySelectorAll("[data-chat-message-id]")].map(element => element.getAttribute("data-chat-message-id"));
    expect(ids.indexOf("acp:turn-first")).toBeGreaterThan(ids.indexOf("saved-second"));
    expect(ids.indexOf("acp:turn-first")).toBeLessThan(ids.indexOf("pending-input"));
    detail = { ...detail, turns: detail.turns!.map(turn => ({ ...turn, status: "succeeded" })), messages: [...detail.messages.slice(0, -1), { id: "saved-final", conversationId: "chat-serial", turnId: "turn-first", role: "assistant", action: "main_input_reply", text: "当前未保存尾段", nativeSequence: 9, inputId: "consumed-input", createdAt: "" }, pending] };
    await act(async () => { client.setQueryData(["chat", "platform-engineering", "chat-serial"], detail); });
    await waitFor(() => expect(container.querySelector('[data-chat-message-id="saved-final"]')).toBeTruthy());
    expect(screen.getAllByText("当前未保存尾段")).toHaveLength(1);
    expect(container.querySelector('[data-chat-message-id="acp:turn-first"]')).toBeNull();
    expect(screen.queryByText("整轮聚合绝不能盖回")).toBeNull();
  });

  it.each([
    { originalPersisted: false, retryPersisted: true, finished: true },
    { originalPersisted: false, retryPersisted: true, finished: false },
    { originalPersisted: false, retryPersisted: false, finished: false },
    { originalPersisted: true, retryPersisted: false, finished: false },
    { originalPersisted: true, retryPersisted: true, finished: false },
  ])("重试共用输入时 ACP 锚点唯一且保留历史分段（$originalPersisted/$retryPersisted/$finished）", async ({ originalPersisted, retryPersisted, finished }) => {
    const base = failedTurnDetail("chat-retry-anchor", "retry-request", "原始请求", []);
    const original = base.turns[0], retryId = "turn-retry-2", stamp = original.createdAt;
    const reply = (turnId: string, text: string, nativeSequence: number) => ({ id: `${turnId}-reply`, conversationId: base.conversation.id, turnId, role: "assistant" as const, text, nativeSequence, createdAt: stamp });
    const frame = (turnId: string, sequence: number, text: string): ChatConversationEvent => ({ cursor: sequence, sequence, turnId, type: "agent.acp", data: { kind: "message", sequence, text }, occurredAt: stamp });
    const detail: ChatConversationDetail = {
      ...base,
      messages: [{ ...base.messages[0], turnId: original.id, deliveredAt: stamp },
        ...(originalPersisted ? [reply(original.id, "原轮持久分段", 3)] : []),
        ...(retryPersisted ? [reply(retryId, "重试持久分段", 463)] : [])],
      turns: [original, { ...original, id: "turn-retry-1", retrySourceTurnId: original.id },
        { ...original, id: retryId, retrySourceTurnId: "turn-retry-1", status: finished ? "succeeded" : "running", failureCode: undefined }],
      events: [...(originalPersisted ? [frame(original.id, 4, "原轮历史尾段")] : []), finished
        ? { ...frame(retryId, 465, ""), data: { kind: "completed", sequence: 465, status: "end_turn" } }
        : frame(retryId, 464, "重试实时尾段")],
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const expectOriginal = () => {
      if (!originalPersisted) return;
      expect(screen.getAllByText("原轮持久分段")).toHaveLength(1);
      expect(screen.getAllByText("原轮历史尾段")).toHaveLength(1);
      expect(document.querySelectorAll(`[data-chat-message-id="acp:${original.id}"]`)).toHaveLength(1);
    };
    const path = "/w/platform-engineering/chat?mode=agent&conversation=chat-retry-anchor";
    const view = renderPage(path);
    expect(await screen.findByText(finished ? "重试持久分段" : "重试实时尾段")).toBeTruthy();
    expect(document.querySelectorAll(`[data-chat-message-id="acp:${retryId}"]`)).toHaveLength(1);
    expect(screen.getAllByText("原始请求")).toHaveLength(1);
    expectOriginal();
    if (retryPersisted) {
      expect(screen.getAllByText("重试持久分段")).toHaveLength(1);
      const ids = [...view.container.querySelectorAll("[data-chat-message-id]")].map(element => element.getAttribute("data-chat-message-id"));
      expect(ids.indexOf(`acp:${retryId}`)).toBeGreaterThan(ids.indexOf(`${retryId}-reply`));
    }
    const finalReply = { ...reply(retryId, "重试完成正文", 465), id: "retry-final-reply" };
    const completed = { ...detail, messages: [...detail.messages, finalReply], turns: detail.turns!.map(turn => turn.id === retryId ? { ...turn, status: "succeeded" as const } : turn) };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(completed);
    await act(async () => { view.client.setQueryData(["chat", "platform-engineering", "chat-retry-anchor"], completed); });
    expect(await screen.findByText("重试完成正文")).toBeTruthy();
    expect(document.querySelector(`[data-chat-message-id="acp:${retryId}"]`)).toBeNull();
    expect(screen.queryByText("重试实时尾段")).toBeNull();
    expectOriginal();
    view.unmount();
    renderPage(path);
    expect(await screen.findByText("重试完成正文")).toBeTruthy();
    expect(screen.getAllByText("原始请求")).toHaveLength(1);
    expect(document.querySelector(`[data-chat-message-id="acp:${retryId}"]`)).toBeNull();
    expectOriginal();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("普通主会话失败Turn仍可显式重试并保留main身份与原Turn来源", async () => {
    const base = failedTurnDetail("main-failed", "failed-user", "请恢复失败任务", []);
    const detail: ChatConversationDetail = { ...base, conversation: { ...base.conversation, projectId: "project-a", projectRole: "main" } };
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "main-failed" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=main-failed");
    await userEvent.setup().click(await screen.findByRole("button", { name: "重试" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const request = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect(request[1]).toBe("请恢复失败任务");
    expect(request[2]).toBe("main-failed");
    expect(request[10]).toBe("turn-failed");
    expect(request[19]).toBe("main");
  });

  it("旧非Pi主会话执行中明确失败并保留草稿，不假迁移或自动重发", async () => {
    const base = queuedInputDetail();
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "chat-serial" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ ...base, conversation: { ...base.conversation, projectId: project.id, runtimeId: "codex" }, turns: base.turns?.slice(0, 1), messages: base.messages.slice(0, 1) });
    vi.mocked(rpc.sendChatMessage).mockRejectedValue(new HTTPClientError(409, "chat.main_input.unsupported", "unsupported"));
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=chat-serial");
    const user = userEvent.setup(), composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "兼容主会话的补充{Enter}");
    expect(await screen.findByText("当前主会话暂不支持执行中补充。输入已保留，请等待本轮结束后发送。")).toBeTruthy();
    expect(readInputText(composer)).toBe("兼容主会话的补充");
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][11]).toBe("codex");
    expect(rpc.sendChatMessage).toHaveBeenCalledOnce();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
  });

  it("项目主会话执行中持续接收输入，显示权威处理状态且独立停止", async () => {
    const user = userEvent.setup();
    const base = queuedInputDetail();
    let detail: ChatConversationDetail = { ...base, conversation: { ...base.conversation, projectId: "project-a", projectRole: "main", runtimeId: "pi" }, turns: base.turns?.slice(0, 1), messages: base.messages.slice(0, 1) };
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "chat-serial" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockImplementation(async () => detail);
    vi.mocked(rpc.sendChatMessage).mockImplementation(async (_ws, text) => {
      detail = { ...detail, messages: [...detail.messages, { id: "new-input", conversationId: "chat-serial", role: "user", action: "main_input", text, turnId: "turn-first", createdAt: "", mainInput: { id: "input", messageId: "new-input", turnId: "turn-first", state: "received", createdAt: "", updatedAt: "" } }] };
      return detail;
    });
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=chat-serial");
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await screen.findByRole("button", { name: "停止" });
    expect(screen.queryByLabelText("已冻结运行时")).toBeNull();
    expect(screen.queryByRole("combobox", { name: "选择 Agent 运行时" })).toBeNull();
    expect(screen.queryByRole("region", { name: "消息队列" })).toBeNull();
    expect(screen.queryByText("此会话有暂停的历史输入")).toBeNull();
    expect(screen.getByRole("button", { name: "模型设置" })).toHaveProperty("disabled", true);
    await user.type(composer, "执行期间的新要求{Enter}");
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][19]).toBe("main");
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][9]).toBeUndefined();
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][12]).toBeUndefined();
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][17]).toBeUndefined();
    expect(await screen.findByText("已接收，待处理")).toBeTruthy();
    expect(readInputText(composer)).toBe("");
    expect(screen.getByText("执行期间的新要求")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "加入待发送队列" })).toBeNull();
    detail = { ...detail, messages: detail.messages.map(message => message.mainInput ? { ...message, mainInput: { ...message.mainInput, state: "delivered" } } : message) };
    const subscription = vi.mocked(rpc.subscribeToChat).mock.calls.find(call => call[1] === "chat-serial")!;
    await act(async () => { subscription[3]({ cursor: 1, sequence: 1, turnId: "turn-first", type: "agent.acp", data: { kind: "input", inputId: "input", inputState: "delivered" }, occurredAt: "2026-11-02T00:00:00Z" }); });
    expect(await screen.findByText("已交给主会话")).toBeTruthy();
    expect(client.getQueryData<ChatConversationDetail>(["chat", "platform-engineering", "chat-serial"])?.messages.at(-1)?.mainInput?.state).toBe("delivered");
    await user.click(screen.getByRole("button", { name: "停止" }));
    await waitFor(() => expect(rpc.stopProjectMainInput).toHaveBeenCalledWith("platform-engineering", "chat-serial", "turn-first", 1, undefined));
    expect(rpc.cancelChatTurn).not.toHaveBeenCalled();
    expect(rpc.controlChatQueue).not.toHaveBeenCalled();
    expect(rpc.forkChatConversation).not.toHaveBeenCalled();
  });

  it("项目主会话的消息先于发送响应到达时只显示一个用户气泡", async () => {
    const initial: ChatConversationDetail = { conversation: { id: "chat-pending", userId: "member", workspaceId: "platform-engineering", projectId: "project-a", projectRole: "main", type: "agent_session", title: "项目主会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ id: "project-a", userId: "member", workspaceId: "platform-engineering", name: "Project A", rootPath: "/workspace/projects/a", instructions: "", revision: 1, archived: false, mainConversationId: "chat-pending", createdAt: "", updatedAt: "" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue(initial);
    let accept!: (detail: ChatConversationDetail) => void;
    vi.mocked(rpc.sendChatMessage).mockImplementationOnce(() => new Promise(resolve => { accept = resolve; }));
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=chat-pending");
    const user = userEvent.setup();
    const text = "只发送一次的项目调研请求";
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), text);
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const accepted: ChatConversationDetail = { ...initial, messages: [{ id: "accepted-message", conversationId: "chat-pending", role: "user", text, createdAt: "2026-11-01T10:29:00Z" }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(accepted);
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat", "platform-engineering", "chat-pending"] }); });
    await waitFor(() => expect(document.querySelector("[data-chat-message-id=accepted-message]")).toBeTruthy());
    expect(screen.getAllByText(text, { exact: true })).toHaveLength(1);
    await act(async () => { accept(accepted); });
    expect(screen.getAllByText(text, { exact: true })).toHaveLength(1);
    expect(rpc.sendChatMessage).toHaveBeenCalledOnce();
    const repeated: ChatConversationDetail = { ...accepted, messages: [...accepted.messages, { ...accepted.messages[0], id: "another-real-message", createdAt: "2026-11-01T10:30:00Z" }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(repeated);
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat", "platform-engineering", "chat-pending"] }); });
    await waitFor(() => expect(screen.getAllByText(text, { exact: true })).toHaveLength(2));
  });

  it("当前 Agent 执行中提交输入，受理等待期间也不会插入已发送气泡", async () => {
    const user = userEvent.setup();
    const detail = queuedInputDetail();
    detail.turns = detail.turns?.slice(0, 1);
    detail.messages = detail.messages.slice(0, 1);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    let accept!: (value: ChatConversationDetail) => void;
    vi.mocked(rpc.sendChatMessage).mockImplementation(() => new Promise(resolve => { accept = resolve; }));
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "第二条输入");
    await user.click(screen.getByRole("button", { name: "加入待发送队列" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1));
    expect(document.querySelector("[data-chat-message-id=message-second]")).toBeNull();
    expect(screen.getByRole("button", { name: "正在提交消息" })).toHaveProperty("disabled", true);
    expect(screen.getByRole("button", { name: "停止" })).toBeTruthy();
    expect(within(screen.getByRole("region", { name: "消息队列" })).getByText(/第二条输入/)).toBeTruthy();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(queuedInputDetail());
    await act(async () => { accept(queuedInputDetail()); });
    expect(document.querySelector("[data-chat-message-id=message-second]")).toBeNull();
  });

  it("中间回复不释放队列，下一条被领取后才出现在上一轮最终回复之后", async () => {
    const initial = queuedInputDetail();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(initial);
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    await screen.findByText("第一条输入");
    const publish = async (detail: ChatConversationDetail) => {
      vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
      await act(async () => { client.setQueryData(["chat", "platform-engineering", "chat-serial"], detail); });
    };
    const answer = { id: "answer-first", conversationId: "chat-serial", role: "assistant" as const, text: "第一轮仍在处理工具调用", createdAt: "2026-09-10T00:00:02Z" };
    await publish({ ...initial, messages: [initial.messages[0], answer] });
    await screen.findByText("第一轮仍在处理工具调用");
    expect(document.querySelector("[data-chat-message-id=message-second]")).toBeNull();
    expect(screen.getByRole("button", { name: "第 1 条消息的更多操作" })).toBeTruthy();
    const done = { ...initial, messages: [initial.messages[0], { ...answer, text: "第一轮已彻底回复完毕" }], turns: [{ ...initial.turns![0], status: "succeeded" as const }, initial.turns![1]] };
    await publish(done);
    await screen.findByText("第一轮已彻底回复完毕");
    expect(document.querySelector("[data-chat-message-id=message-second]")).toBeNull();
    await publish({ ...done, messages: [...done.messages, { ...initial.messages[1], createdAt: "2026-09-10T00:00:03Z" }], turns: [done.turns[0], { ...done.turns[1], status: "running" }] });
    const second = await screen.findByText("第二条输入", { exact: true });
    expect(screen.getByText("第一轮已彻底回复完毕").compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByRole("region", { name: "消息队列" })).toBeNull();
    expect(screen.queryByRole("button", { name: "第 1 条消息的更多操作" })).toBeNull();
  });

  it("发送 /clean 后保留历史并在末尾显示上下文清理横线", async () => {
    const original = { conversation: { id: "chat-clean", userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, title: "清理测试", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" }, messages: [{ id: "old", conversationId: "chat-clean", role: "user" as const, text: "清理前的历史正文", createdAt: "2026-09-09T00:00:00Z" }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(original);
    vi.mocked(rpc.cleanChatContext).mockResolvedValue({ ...original, conversation: { ...original.conversation, contextStartAt: "2026-09-09T00:01:00Z" } });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-clean");
    expect(await screen.findByText("清理前的历史正文")).toBeTruthy();
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), " /clean ");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.cleanChatContext).toHaveBeenCalledWith("platform-engineering", "chat-clean", expect.any(String)));
    const divider = await screen.findByRole("separator", { name: "Agent Context 已清理" });
    expect(screen.getByText("清理前的历史正文")).toBeTruthy();
    expect(screen.getByText("清理前的历史正文").compareDocumentPosition(divider) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("");
    expect(screen.getAllByRole("separator", { name: "Agent Context 已清理" })).toHaveLength(1);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("重新打开已清理会话保留历史，横线位于旧消息与新消息之间", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-clean", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "清理测试", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:01:00Z", contextStartAt: "2026-09-09T00:01:00Z" }, messages: [
      { id: "old", conversationId: "chat-clean", role: "user", text: "清理前的历史正文", createdAt: "2026-09-09T00:00:00Z" },
      { id: "new", conversationId: "chat-clean", role: "user", text: "清理后的新正文", createdAt: "2026-09-09T00:01:00Z" },
    ] });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-clean");
    expect(await screen.findByText("清理后的新正文")).toBeTruthy();
    const divider = screen.getByRole("separator", { name: "Agent Context 已清理" });
    expect(screen.getByText("清理前的历史正文").compareDocumentPosition(divider) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(divider.compareDocumentPosition(screen.getByText("清理后的新正文")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("清理后发送新消息仍保留历史横线，新增消息位于横线后", async () => {
    const detail = { conversation: { id: "chat-clean", userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, title: "清理测试", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:01:00Z", contextStartAt: "2026-09-09T00:01:00Z" }, messages: [{ id: "old", conversationId: "chat-clean", role: "user" as const, text: "清理前的历史正文", createdAt: "2026-09-09T00:00:00Z" }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue({ ...detail, messages: [...detail.messages, { id: "new", conversationId: "chat-clean", role: "user", text: "清理后继续", createdAt: "2026-09-09T00:02:00Z" }] });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-clean");
    await screen.findByRole("separator", { name: "Agent Context 已清理" });
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "清理后继续");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalled());
    await waitFor(() => expect(screen.getAllByText("清理后继续")).toHaveLength(1));
    const divider = screen.getByRole("separator", { name: "Agent Context 已清理" });
    expect(screen.getByText("清理前的历史正文").compareDocumentPosition(divider) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(divider.compareDocumentPosition(screen.getByText("清理后继续")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("清理失败保留历史和草稿，重试成功移除错误反馈", async () => {
    const original = { conversation: { id: "chat-clean", userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, title: "清理测试", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" }, messages: [{ id: "old", conversationId: "chat-clean", role: "user" as const, text: "清理前的历史正文", createdAt: "2026-09-09T00:00:00Z" }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(original);
    vi.mocked(rpc.cleanChatContext).mockRejectedValueOnce(new Error("offline")).mockResolvedValue({ ...original, conversation: { ...original.conversation, contextStartAt: "2026-09-09T00:01:00Z" } });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-clean");
    await screen.findByText("清理前的历史正文");
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "/clean");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    expect(await screen.findByText("清理上下文失败，草稿已保留。")).toBeTruthy();
    expect(screen.getByText("清理前的历史正文")).toBeTruthy();
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("/clean");
    expect(screen.queryByRole("separator", { name: "Agent Context 已清理" })).toBeNull();
    const key = vi.mocked(rpc.cleanChatContext).mock.calls[0][2];
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    const divider = await screen.findByRole("separator", { name: "Agent Context 已清理" });
    expect(screen.getByText("清理前的历史正文")).toBeTruthy();
    expect(screen.getByText("清理前的历史正文").compareDocumentPosition(divider) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByText("清理上下文失败，草稿已保留。")).toBeNull();
    expect(vi.mocked(rpc.cleanChatContext).mock.calls[1][2]).toBe(key);
  });

  it("个人新会话欢迎页保留输入和模型设置，移除原生终端快捷入口", async () => {
    renderPage("/w/platform-engineering/chat?mode=agent");
    await screen.findByRole("heading", { name: "你想完成什么？" });
    expect(await screen.findByRole("textbox", { name: "描述要完成的工作" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "模型设置" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Claude Code" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Codex" })).toBeNull();
  });

  it("个人新会话深链打开 Claude Code 终端，关闭后卸载", async () => {
    const env = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...env, managedServices: [...env.managedServices, { id: "terminal", displayName: "Terminal", port: 17681, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }] }]);
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&claudeCode=1");
    const terminal = await screen.findByTestId("claude-terminal");
    expect(terminal.getAttribute("data-url")).toBe("/api/v1/workspaces/platform-engineering/development-environments/dev-1/terminal/claude-code/ws");
    await user.click(within(screen.getByRole("dialog", { name: "Claude Code" })).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByTestId("claude-terminal")).toBeNull());
  });

  it("个人新会话打开 Codex 并关闭后卸载", async () => {
    const env = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...env, managedServices: [...env.managedServices, { id: "terminal", displayName: "Terminal", port: 17681, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }] }]);
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&codex=1&claudeCode=1");
    expect((await screen.findByTestId("claude-terminal")).getAttribute("data-url")).toBe("/api/v1/workspaces/platform-engineering/development-environments/dev-1/terminal/codex/ws");
    await user.click(within(screen.getByRole("dialog", { name: "Codex" })).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByTestId("claude-terminal")).toBeNull());
  });

  it("个人新会话打开 Qwen Code 并关闭后卸载，项目会话不接受 Qwen Code 深链", async () => {
    const env = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...env, managedServices: [...env.managedServices, { id: "terminal", displayName: "Terminal", port: 17681, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }] }]);
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&qwenCode=1");
    expect((await screen.findByTestId("claude-terminal")).getAttribute("data-url")).toBe("/api/v1/workspaces/platform-engineering/development-environments/dev-1/terminal/qwen-code/ws");
    await user.click(within(screen.getByRole("dialog", { name: "Qwen Code" })).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByTestId("claude-terminal")).toBeNull());
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&qwenCode=1");
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(screen.queryByRole("dialog", { name: "Qwen Code" })).toBeNull();
  });

  it("个人新会话打开 Antigravity 并关闭后卸载，项目会话不接受 Antigravity 深链", async () => {
    const env = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...env, managedServices: [...env.managedServices, { id: "terminal", displayName: "Terminal", port: 17681, protocol: "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: new Date().toISOString() } }] }]);
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&agy=1");
    expect((await screen.findByTestId("claude-terminal")).getAttribute("data-url")).toBe("/api/v1/workspaces/platform-engineering/development-environments/dev-1/terminal/agy/ws");
    await user.click(within(screen.getByRole("dialog", { name: "Antigravity" })).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByTestId("claude-terminal")).toBeNull());
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&agy=1");
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(screen.queryByRole("dialog", { name: "Antigravity" })).toBeNull();
  });

  it("项目会话不接受 Codex 深链", async () => {
    renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&codex=1");
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(screen.queryByRole("dialog", { name: "Codex" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Codex" })).toBeNull();
  });

  it("个人 API Key 和平台模型在同一 Sandbox 会话内显式切换", async () => {
    const platform = { gatewayId: "gateway", model: "model-a" };
    const personal = { gatewayId: "personal-openai", model: "gpt-example" };
    vi.mocked(rpc.listChatModels).mockResolvedValue({
      models: [{ modelRef: platform, displayName: "模型 A" }, { modelRef: personal, displayName: "个人 OpenAI" }],
      defaultModelRef: platform,
    });
    const detail: ChatConversationDetail = {
      conversation: { id: "personal-chat", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "现有会话", createdAt: "", updatedAt: "" },
      messages: [], turns: [],
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(detail);
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=personal-chat");
    const picker = await screen.findByRole("button", { name: "模型设置" });
    await waitFor(() => expect(picker.textContent).toContain("模型 A"));
    await user.click(picker);
    await user.click(await screen.findByRole("radio", { name: "个人 OpenAI · API Key" }));
    await user.keyboard("{Escape}");
    const draft = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(draft, "个人模型消息");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const first = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect([first[1], first[2], first[9], first[11], first[15], first[21]]).toEqual(["个人模型消息", "personal-chat", personal, "pi", { kind: "cloud" }, undefined]);

    const modelSettings = () => screen.getByRole("button", { name: "模型设置" });
    await waitFor(() => expect(modelSettings()).toHaveProperty("disabled", false));
    const nextDraft = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(nextDraft, "切换后保留");
    await user.click(modelSettings());
    await user.click(await screen.findByRole("radio", { name: "模型 A" }));
    await user.keyboard("{Escape}");
    expect(readInputText(nextDraft)).toBe("切换后保留");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    const second = vi.mocked(rpc.sendChatMessage).mock.calls[1];
    expect([second[1], second[2], second[9], second[11], second[15], second[21]]).toEqual(["切换后保留", "personal-chat", platform, "pi", { kind: "cloud" }, undefined]);
    expect(skybotPersonalRunnerStatus).not.toHaveBeenCalled();
  });

  it("历史本机订阅会话保留内容并要求主动选择 Sandbox 模型", async () => {
    const conversationId = "legacy-skybot-subscription";
    const detail: ChatConversationDetail = {
      conversation: { id: conversationId, userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "既有会话", createdAt: "", updatedAt: "" },
      messages: [{ id: "old-reply", conversationId, role: "assistant", text: "之前的订阅回答", createdAt: "2026-11-18T00:00:00Z" }],
      turns: [{ id: "old-turn", model: { source: "subscription", gatewayId: "", logicalModel: "old-model" }, status: "succeeded", createdAt: "2026-11-18T00:00:00Z" }] as ChatConversationTurn[],
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.sendChatMessage).mockResolvedValue(detail);
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=" + conversationId);
    await screen.findByText("之前的订阅回答");
    await screen.findByText("此会话此前使用本机订阅。请选择可在云电脑中使用的模型。");
    const draft = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(draft, "在 Sandbox 继续");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(readInputText(draft)).toBe("在 Sandbox 继续");

    await user.click(screen.getByRole("button", { name: "模型设置" }));
    await user.click(await screen.findByRole("radio", { name: "模型 B" }));
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const call = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect([call[2], call[9], call[11], call[15], call[21]]).toEqual([conversationId, { gatewayId: "gateway", model: "model-b" }, "pi", { kind: "cloud" }, undefined]);
    expect(skybotPersonalRunnerStatus).not.toHaveBeenCalled();
  });

  it("Agent Session 的用户模型选择进入发送请求，Assistant 只有平台固定模型", async () => {
    const user = userEvent.setup();
    renderPage();
    const picker = await screen.findByRole("button", { name: "模型设置" });
    await waitFor(() => expect(picker.textContent).toContain("模型 A"));
    const composerForm = screen.getByRole("textbox", { name: "描述要完成的工作" }).closest("form");
    expect(picker.closest("form")).toBe(composerForm);
    expect(screen.queryByRole("button", { name: "上下文使用详情" })).toBeNull();
    await user.click(picker);
    await user.click(screen.getByRole("radio", { name: "模型 B" }));
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "用所选模型执行");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    expectChatSend("platform-engineering", "用所选模型执行", "project-main", expect.any(String), undefined, "smart_approval", "agent_session", undefined, undefined, { gatewayId: "gateway", model: "model-b" }, undefined, "pi");
    cleanup();
    renderPage("/w/platform-engineering/chat?mode=assistant&new=1");
    expect(screen.getByLabelText("平台固定模型").tagName).toBe("SPAN");
    expect(screen.queryByRole("button",{name:"模型设置"})).toBeNull();
    expect(screen.queryByRole("combobox", { name: "选择会话模型" })).toBeNull();
  });

  it("assistant-ui 新会话受理后，发送期间输入的后续草稿随正式会话作用域迁移", async () => {
    let finish!: (detail: ChatConversationDetail) => void;
    const accepted: ChatConversationDetail = { conversation: { id: "accepted-assistant", userId: "member", workspaceId: "platform-engineering", type: "assistant_chat", title: "新助手会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(rpc.sendChatMessage).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
    vi.mocked(rpc.getChatConversation).mockResolvedValue(accepted);
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=assistant&new=1");
    const input = await screen.findByRole("textbox", { name: "询问助手" });
    await user.type(input, "第一条");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    await user.type(screen.getByRole("textbox", { name: "询问助手" }), "继续输入的草稿");
    await act(async () => { finish(accepted); });
    await waitFor(() => expect(readInputText(screen.getByRole("textbox", { name: "询问助手" }))).toBe("继续输入的草稿"));
    expect(rpc.sendChatMessage).toHaveBeenCalledOnce();
  });

  it("Agent Session 仅使用运行时目录提供的 Pi，并将 Pi 冻结到发送请求", async () => {
    const user = userEvent.setup();
    renderPage();
    const picker = await screen.findByRole("button", { name: "模型设置" });
    await user.click(picker);
    await user.click(await screen.findByRole("button", { name: "Pi" }));
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(rpc.readNativeConfiguration).toHaveBeenCalledWith(
        expect.objectContaining({ workspaceId: "platform-engineering", snapshot: true }),
        expect.anything(),
      ),
    );
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "用 Pi 执行");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    expectChatSend(
      "platform-engineering",
      "用 Pi 执行",
      "project-main",
      expect.any(String),
      undefined,
      "smart_approval",
      "agent_session",
      undefined,
      undefined,
      { gatewayId: "gateway", model: "model-a" },
      undefined,
      "pi",
    );
  });

  it.each([
    undefined,
    { gatewayId: "", logicalModel: "" },
    { gatewayId: "gateway", logicalModel: "" },
    { gatewayId: "", logicalModel: "model-a" },
  ])("刷新历史时跳过未冻结模型的轮次，恢复上一次有效模型并可继续发送：%j", async lastModel => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "chat-model-reload", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "模型恢复", createdAt: "", updatedAt: "" }, messages: [],
      turns: [
        { id: "turn-valid", model: { gatewayId: "gateway", logicalModel: "model-b" }, status: "succeeded", createdAt: "2026-11-11T00:00:00Z" },
        { id: "turn-dispatch", model: lastModel, status: "succeeded", createdAt: "2026-11-11T00:01:00Z" },
      ] as ChatConversationTurn[],
    });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-model-reload");
    await waitFor(() => expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("模型 B"));
    await user.click(screen.getByRole("button", { name: "模型设置" }));
    expect(screen.getByRole("radio", { name: "模型 B" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.queryByText("配置读取失败，已保留原配置，请点击“刷新配置”重试。")).toBeNull();
    await user.keyboard("{Escape}");
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "继续工作");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expectChatSend("platform-engineering", "继续工作", "chat-model-reload", expect.any(String), undefined, "smart_approval", "agent_session", undefined, undefined, { gatewayId: "gateway", model: "model-b" }));
  });

  it("显式选择模型后重建页面和 QueryClient 仍恢复该会话选择，不被历史模型覆盖", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "chat-choice-reload", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "保留模型选择", createdAt: "", updatedAt: "" }, messages: [],
      turns: [{ id: "previous", model: { gatewayId: "gateway", logicalModel: "model-a" }, status: "succeeded", createdAt: "2026-11-11T00:00:00Z" }] as ChatConversationTurn[],
    });
    const user = userEvent.setup();
    const first = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-choice-reload");
    await user.click(await screen.findByRole("button", { name: "模型设置" }));
    await user.click(await screen.findByRole("radio", { name: "模型 B" }));
    first.unmount(); first.client.clear();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-choice-reload");
    await waitFor(() => expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("模型 B"));
    await user.click(screen.getByRole("button", { name: "模型设置" }));
    expect(screen.getByRole("radio", { name: "模型 B" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.queryByRole("alert")).toBeNull();
    await user.keyboard("{Escape}");
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "用选择的模型继续");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expectChatSend("platform-engineering", "用选择的模型继续", "chat-choice-reload", expect.any(String), undefined, "smart_approval", "agent_session", undefined, undefined, { gatewayId: "gateway", model: "model-b" }));
  });

  it("恢复已接受轮次的模型，不可用时保留选择并禁止静默回退", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-model", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "模型恢复", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" }, messages: [], turns: [{ id: "turn-model", model: { gatewayId: "old", logicalModel: "retired" }, status: "succeeded", createdAt: "2026-09-09T00:00:00Z" } as import("../lib/types").ChatConversationTurn] });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-model");
    expect(await screen.findByText("retired（不可用）")).toBeTruthy();
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "继续");
    expect(screen.getByRole("button", { name: "发送给助手" })).toHaveProperty("disabled", true);
    await user.keyboard("{Enter}");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "模型设置" }));
    await user.click(screen.getByRole("radio", { name: "模型 A" }));
    expect(screen.getByRole("button", { name: "发送给助手" })).toHaveProperty("disabled", false);
  });

  it("新建 Quick Chat 继承个人偏好设定的 CLI 与分 CLI 模型，对话内临时切换不覆写个人偏好也不改变历史会话", async () => {
    const user = userEvent.setup();
    const savedPrefs = {
      defaultRuntimeId: "claude",
      defaultModelRef: { gatewayId: "gateway", model: "model-b" },
      runtimeModels: {
        claude: { gatewayId: "gateway", model: "model-b" },
        codex: { gatewayId: "gateway", model: "model-a" },
      },
      revision: 2,
    };
    const originalNative = vi.mocked(rpc.readNativeConfiguration).getMockImplementation()!;
    vi.mocked(rpc.readNativeConfiguration).mockImplementation(async (input, env) => ({
      ...(await originalNative(input, env)),
      executionPreferences: savedPrefs,
    }));

    const first = renderPage("/w/platform-engineering/chat?mode=agent&new=1&draft=pref-seed");
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Claude");
      expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("模型 B");
    });

    // 在当前会话草稿临时切到 Codex 并选 模型 B，不回写个人偏好。
    await user.click(screen.getByRole("button", { name: "模型设置" }));
    await user.click(await screen.findByRole("button", { name: "Codex" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("模型 A"));
    await user.click(await screen.findByRole("radio", { name: "模型 B" }));
    await user.keyboard("{Escape}");
    expect(executionPreferenceAPI.updateChatExecutionPreferences).not.toHaveBeenCalled();

    // 另一条全新草稿仍恢复个人偏好设定的 Claude + 模型 B（及 Codex 对应预设 模型 A）。
    first.unmount();
    first.client.clear();
    localStorage.clear();
    const second = renderPage("/w/platform-engineering/chat?mode=agent&new=1&draft=fresh-after-temp");
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Claude");
      expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("模型 B");
    });

    // 已有历史会话（turns 为 模型 A、runtimeId 为 pi）仍保留历史模型，不被个人偏好覆盖。
    second.unmount();
    second.client.clear();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "legacy-pi-chat", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "旧会话", createdAt: "", updatedAt: "" },
      messages: [],
      turns: [{ id: "t1", model: { gatewayId: "gateway", logicalModel: "model-a" }, status: "succeeded", createdAt: "2026-11-11T00:00:00Z" }] as ChatConversationTurn[],
    });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=legacy-pi-chat");
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Pi");
      expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("模型 A");
    });
    await user.click(screen.getByRole("button", { name: "模型设置" }));
    expect((await screen.findByLabelText("已冻结运行时")).textContent).toContain("会话开始后不可更换");
    expect(screen.getByRole("button", { name: "Pi" })).toHaveProperty("disabled", true);
  });

  it("在草稿选定 Claude 与非默认模型后通过 @员工 派发（无主 turns），切换到正式会话仍保持该 CLI 与模型", async () => {
    vi.mocked(listEmployeeCandidates).mockResolvedValue([
      { id: "employee-upstream", name: "上游资源稳定性分析师", kind: "specialist", responsibility: "资源分析", revision: 1, lifecycle: "active", status: "ready", reasons: [] },
    ]);
    vi.mocked(rpc.prepareChatConversation).mockImplementation(async (workspaceId, _key, runtimeId) => ({
      conversation: { id: "mention-chat-1", userId: "member", workspaceId, runtimeId: runtimeId || "claude", type: "agent_session", title: "新会话", createdAt: "", updatedAt: "" },
      messages: [],
      turns: [],
    }));
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "mention-chat-1", userId: "member", workspaceId: "platform-engineering", runtimeId: "claude", type: "agent_session", title: "新会话", createdAt: "", updatedAt: "" },
      messages: [{ id: "message-dispatch", conversationId: "mention-chat-1", role: "user", text: "出一下上周的资源汇总情况", createdAt: "2026-11-30T00:00:00Z" }],
      turns: [],
    });
    vi.mocked(rpc.dispatchRoleAgent).mockResolvedValue({
      session: { id: "member-session-1", agent: roleAgentLock },
      invocation: { invocationId: "invocation-1", sessionId: "member-session-1", status: "queued" },
      acceptance: { message: { id: "message-dispatch", conversationId: "mention-chat-1", role: "user", text: "", createdAt: "2026-11-30T00:00:00Z" }, turn: { id: "turn-dispatch" }, events: [] },
    } as never);

    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&new=1&draft=mention-preserve", false, true);
    await user.click(await screen.findByRole("button", { name: "模型设置" }));
    await user.click(await screen.findByRole("button", { name: "Claude" }));
    await user.click(await screen.findByRole("radio", { name: "模型 B" }));
    await user.keyboard("{Escape}");

    const input = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "@");
    await user.click(await screen.findByRole("option", { name: /上游资源稳定性分析师/ }));
    await screen.findByText("@上游资源稳定性分析师", { selector: '[data-slot="prompt-mention"]' });
    await user.type(input, "出一下上周的资源汇总情况");
    await user.click(screen.getByRole("button", { name: "发送给 上游资源稳定性分析师" }));

    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledWith(expect.objectContaining({
      workspaceId: "platform-engineering",
      conversationId: "mention-chat-1",
      employeeId: "employee-upstream",
    })));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("conversation=mention-chat-1"));
    const persistedSettings = await screen.findByRole("button", { name: "模型设置" });
    await waitFor(() => {
      expect(persistedSettings.textContent).toContain("Claude");
      expect(persistedSettings.textContent).toContain("模型 B");
    });
    await user.click(persistedSettings);
    expect((await screen.findByLabelText("已冻结运行时")).textContent).toContain("会话开始后不可更换");
    expect(screen.getByRole("button", { name: "Claude" })).toHaveProperty("disabled", true);
  });

  it("Project Main Chat 仅读取 project_main 模型偏好并隐藏 CLI 选择器，临时切换不回写偏好", async () => {
    const user = userEvent.setup();
    const originalNative = vi.mocked(rpc.readNativeConfiguration).getMockImplementation()!;
    vi.mocked(rpc.readNativeConfiguration).mockImplementation(async (input, env) => ({
      ...(await originalNative(input, env)),
      executionPreferences: {
        defaultRuntimeId: "claude",
        defaultModelRef: { gatewayId: "gateway", model: "model-a" },
        runtimeModels: {
          claude: { gatewayId: "gateway", model: "model-a" },
          project_main: { gatewayId: "gateway", model: "model-b" },
        },
        revision: 2,
      },
    }));

    const first = renderPage("/w/platform-engineering/chat?mode=agent&project=project-a");
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("模型 B");
    });
    expect(screen.queryByRole("combobox", { name: "选择 Agent 运行时" })).toBeNull();

    // 在 Main Chat 临时改选 模型 A，只作用于当前会话草稿，不调用 updateChatExecutionPreferences，也不影响 Quick Chat。
    await user.click(screen.getByRole("button", { name: "模型设置" }));
    expect(screen.queryByRole("group", { name: "选择 Agent 运行时" })).toBeNull();
    await user.click(await screen.findByRole("radio", { name: "模型 A" }));
    await user.keyboard("{Escape}");
    expect(executionPreferenceAPI.updateChatExecutionPreferences).not.toHaveBeenCalled();

    first.unmount();
    first.client.clear();

    renderPage("/w/platform-engineering/chat?mode=agent&new=1&draft=quick-after-main");
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Claude");
      expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("模型 A");
    });
  });

  it("Project 新建子讨论继承个人默认 CLI 与模型偏好且不回写偏好，执行子 Thread 切换不回写偏好", async () => {
    const user = userEvent.setup();
    const originalNative = vi.mocked(rpc.readNativeConfiguration).getMockImplementation()!;
    vi.mocked(rpc.readNativeConfiguration).mockImplementation(async (input, env) => ({
      ...(await originalNative(input, env)),
      executionPreferences: {
        defaultRuntimeId: "claude",
        defaultModelRef: { gatewayId: "gateway", model: "model-b" },
        runtimeModels: { claude: { gatewayId: "gateway", model: "model-b" } },
        revision: 2,
      },
    }));

    // 1. 新建子讨论：继承个人默认 CLI（Claude）与对应模型（模型 B），在其中切换 CLI 与模型不回写偏好。
    const discussionView = renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&new=1&projectRole=discussion");
    await waitFor(() => {
      const triggerText = screen.getByRole("button", { name: "模型设置" }).textContent ?? "";
      expect(triggerText).toContain("Claude");
      expect(triggerText).toContain("模型 B");
    });
    await user.click(screen.getByRole("button", { name: "模型设置" }));
    await user.click(await screen.findByRole("button", { name: "Codex" }));
    await user.click(await screen.findByRole("radio", { name: "模型 B" }));
    await user.keyboard("{Escape}");
    expect(executionPreferenceAPI.updateChatExecutionPreferences).not.toHaveBeenCalled();
    discussionView.unmount();
    discussionView.client.clear();

    // 2. 执行子 Thread：切模型不回写偏好。
    const thread = { ...persistedThread(), id: "thread-exec-1", title: "执行子Thread", modelRef: { gatewayId: "gateway", model: "model-a" } };
    const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
    vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [thread], total: 1 });
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => {
      if (id === "project-main") {
        return { conversation: { id: "project-main", projectId: project.id, userId: "member", workspaceId: project.workspaceId, type: "agent_session", runtimeId: "pi", title: "主会话", createdAt: "", updatedAt: "" }, messages: [] };
      }
      return persistedThreadChat(thread);
    });
    renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main&panel=threads&thread=${thread.id}&threadView=chat`);
    const tabpanel = await screen.findByRole("tabpanel", { name: thread.title });
    await user.click(await within(tabpanel).findByRole("button", { name: "模型设置" }));
    await user.click(await screen.findByRole("radio", { name: "模型 B" }));
    expect(executionPreferenceAPI.updateChatExecutionPreferences).not.toHaveBeenCalled();
  });

  it("Quick Chat 仅切换 Claude CLI（网关默认模型不兼容时自动选中兼容模型）后 @员工 派发，跳转空 turns 会话仍保持该兼容模型", async () => {
    const modelA = { gatewayId: "gateway", model: "model-a" };
    const modelB = { gatewayId: "gateway", model: "model-b" };
    vi.mocked(rpc.readNativeConfiguration).mockImplementation(async input => {
      const runtimes = await rpc.listAgentRuntimeCatalog(input.workspaceId);
      const piModels = { models: [{ modelRef: modelA, displayName: "模型 A" }, { modelRef: modelB, displayName: "模型 B" }], defaultModelRef: modelA };
      const claudeModels = { models: [{ modelRef: modelB, displayName: "模型 B" }], defaultModelRef: modelA };
      return {
        runtimes,
        availableModels: piModels,
        runtimeConfigurations: runtimes.map(runtime => {
          const catalog = runtime.runtimeId === "claude" ? claudeModels : piModels;
          return {
            runtimeId: runtime.runtimeId,
            availableModels: catalog,
            configurations: catalog.models.map(item => ({ modelRef: item.modelRef, configuration: { workModes: runtime.workModes ?? [], currentWorkMode: "default" } })),
          };
        }),
      };
    });
    vi.mocked(listEmployeeCandidates).mockResolvedValue([
      { id: "employee-upstream", name: "上游资源稳定性分析师", kind: "specialist", responsibility: "资源分析", revision: 1, lifecycle: "active", status: "ready", reasons: [] },
    ]);
    vi.mocked(rpc.prepareChatConversation).mockImplementation(async (workspaceId, _key, runtimeId) => ({
      conversation: { id: "mention-chat-compat", userId: "member", workspaceId, runtimeId: runtimeId || "claude", type: "agent_session", title: "新会话", createdAt: "", updatedAt: "" },
      messages: [],
      turns: [],
    }));
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "mention-chat-compat", userId: "member", workspaceId: "platform-engineering", runtimeId: "claude", type: "agent_session", title: "新会话", createdAt: "", updatedAt: "" },
      messages: [{ id: "message-dispatch", conversationId: "mention-chat-compat", role: "user", text: "出一下上周的资源汇总情况", createdAt: "2026-11-30T00:00:00Z" }],
      turns: [],
    });
    vi.mocked(rpc.dispatchRoleAgent).mockResolvedValue({
      session: { id: "member-session-compat", agent: roleAgentLock },
      invocation: { invocationId: "invocation-compat", sessionId: "member-session-compat", status: "queued" },
      acceptance: { message: { id: "message-dispatch", conversationId: "mention-chat-compat", role: "user", text: "", createdAt: "2026-11-30T00:00:00Z" }, turn: { id: "turn-dispatch" }, events: [] },
    } as never);

    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&new=1&draft=mention-compat", false, true);
    await user.click(await screen.findByRole("button", { name: "模型设置" }));
    await user.click(await screen.findByRole("button", { name: "Claude" }));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("模型 B"));

    const input = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "@");
    await user.click(await screen.findByRole("option", { name: /上游资源稳定性分析师/ }));
    await screen.findByText("@上游资源稳定性分析师", { selector: '[data-slot="prompt-mention"]' });
    await user.type(input, "出一下上周的资源汇总情况");
    await user.click(screen.getByRole("button", { name: "发送给 上游资源稳定性分析师" }));

    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledWith(expect.objectContaining({
      conversationId: "mention-chat-compat",
    })));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("conversation=mention-chat-compat"));
    const persistedSettings = await screen.findByRole("button", { name: "模型设置" });
    await waitFor(() => {
      expect(persistedSettings.textContent).toContain("Claude");
      expect(persistedSettings.textContent).toContain("模型 B");
    });
    await user.click(persistedSettings);
    expect((await screen.findByLabelText("已冻结运行时")).textContent).toContain("会话开始后不可更换");
    expect(screen.getByRole("button", { name: "Claude" })).toHaveProperty("disabled", true);
  });

  it("keeps Platform Assistant conversations separate from Agent session files", async () => {
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=assistant&new=1");
    expect(await screen.findByText("助手 · 新会话")).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "询问助手" })).toBeTruthy();
    expect(screen.getByLabelText("快捷入口")).toBeTruthy();
    expect(screen.getByRole("button", { name: "这个页面能做什么？" })).toBeTruthy();
    expect(screen.getByText("了解页面功能、查询空间状态，或找到下一步该做什么。")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /会话文件/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /运行实况/ })).toBeNull();
    expect(rpc.listDevelopmentEnvironments).not.toHaveBeenCalled();
    expect(rpc.listTasks).not.toHaveBeenCalled();
    expect(rpc.listServerlessFunctions).not.toHaveBeenCalled();
    expect(rpc.getRoleAgentState).not.toHaveBeenCalled();
    await user.type(screen.getByRole("textbox", { name: "询问助手" }), "解释当前页面");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    expectChatSend("platform-engineering", "解释当前页面", undefined, expect.any(String), undefined, "smart_approval", "assistant_chat");
  });

  it("turns an Agent Hub candidate into a recommendation only after the first task message", async () => {
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&new=1&agentCandidate=agent-asset-1&agentVersion=1.4.0&agentName=Security%20Reviewer");

    expect(await screen.findByText(/已选择 Security Reviewer/)).toBeTruthy();
    expect(rpc.recommendRoleAgent).not.toHaveBeenCalled();
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "审查登录接口");
    await user.click(screen.getByRole("button", { name: "开始执行" }));

    await waitFor(() => expect(rpc.recommendRoleAgent).toHaveBeenCalledWith("platform-engineering", "chat-1", "agent-asset-1", "1.4.0", expect.stringContaining("Security Reviewer"), "agent-hub:chat-1:agent-asset-1:1.4.0"));
    expect(rpc.decideRoleAgent).not.toHaveBeenCalled();
  });

  it("requires an explicit confirmation before creating a temporary Role Agent Session", async () => {
    const recommendation = { id: "recommendation-1", conversationId: "chat-role", workspaceId: "platform-engineering", userId: "member", source: "main_agent" as const, reason: "适合审查当前变更", agent: roleAgentLock, status: "pending" as const, revision: 1, createdAt: "2026-09-04T00:00:00Z", updatedAt: "2026-09-04T00:00:00Z" };
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-role", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "安全审查", createdAt: "2026-09-04T00:00:00Z", updatedAt: "2026-09-04T00:00:00Z" }, messages: [] });
    vi.mocked(rpc.getRoleAgentState).mockResolvedValue({ recommendations: [recommendation], sessions: [], events: [] });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-role");

    expect(await screen.findByRole("region", { name: "待确认协作成员" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "查看成员并开始协作" }));
    expect(await screen.findByRole("region", { name: "Agent 协作" })).toBeTruthy();
    expect(rpc.decideRoleAgent).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "确认 1 位成员并开始协作" }));
    expect(rpc.decideRoleAgent).toHaveBeenCalledWith("platform-engineering", "chat-role", "recommendation-1", "confirmed", 1);
  });

  it("一次确认所有待加入成员后发送明确的协作继续指令", async () => {
    const recommendations = ["开发", "测试"].map((displayName, index) => ({
      id: `recommendation-${index + 1}`,
      conversationId: "chat-role-batch",
      workspaceId: "platform-engineering",
      userId: "member",
      source: "main_agent" as const,
      reason: `${displayName}职责`,
      agent: { ...roleAgentLock, assetId: `agent-${index + 1}`, displayName },
      status: "pending" as const,
      revision: 1,
      createdAt: "2026-09-12T00:00:00Z",
      updatedAt: "2026-09-12T00:00:00Z",
    }));
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "chat-role-batch", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "修复登录", createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:00Z" },
      messages: [],
    });
    vi.mocked(rpc.getRoleAgentState).mockResolvedValue({ recommendations, sessions: [], events: [] });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-role-batch");

    await user.click(await screen.findByRole("button", { name: "查看成员并开始协作" }));
    await user.click(await screen.findByRole("button", { name: "确认 2 位成员并开始协作" }));

    await waitFor(() => expect(rpc.decideRoleAgent).toHaveBeenCalledTimes(2));
    expect(rpc.decideRoleAgent).toHaveBeenNthCalledWith(1, "platform-engineering", "chat-role-batch", "recommendation-1", "confirmed", 1);
    expect(rpc.decideRoleAgent).toHaveBeenNthCalledWith(2, "platform-engineering", "chat-role-batch", "recommendation-2", "confirmed", 1);
    await waitFor(() => expectChatSend(
      "platform-engineering",
      expect.stringContaining("继续处理触发这些成员推荐的当前任务"),
      "chat-role-batch",
      expect.any(String),
      undefined,
      "smart_approval",
      "agent_session",
      undefined,
      undefined,
      { gatewayId: "gateway", model: "model-a" },
      undefined,
      "codex",
      "default",
    ));
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("");
  });

  it("部分确认成功后只重试仍待确认的成员", async () => {
    const recommendations = ["开发", "测试"].map((displayName, index) => ({
      id: `partial-${index + 1}`, conversationId: "chat-partial", workspaceId: "platform-engineering", userId: "member", source: "main_agent" as const, reason: `${displayName}职责`, agent: { ...roleAgentLock, assetId: `partial-agent-${index + 1}`, displayName }, status: "pending" as const, revision: 1, createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:00Z",
    }));
    const roleState = { recommendations, sessions: [], events: [] } as any;
    let failSecond = true;
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-partial", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "部分确认", createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:00Z" }, messages: [] });
    vi.mocked(rpc.getRoleAgentState).mockImplementation(async () => roleState);
    vi.mocked(rpc.decideRoleAgent).mockImplementation(async (_workspace, _conversation, id) => {
      if (id === "partial-2" && failSecond) throw new Error("network lost response");
      const recommendation = roleState.recommendations.find((item: any) => item.id === id);
      recommendation.status = "confirmed";
      roleState.sessions.push({ id: `session-${id}`, recommendationId: id, conversationId: "chat-partial", workspaceId: "platform-engineering", userId: "member", agent: recommendation.agent, status: "ready", revision: 1, createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:00Z" });
      return { recommendation, session: roleState.sessions.at(-1) } as any;
    });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-partial");
    await user.click(await screen.findByRole("button", { name: "查看成员并开始协作" }));
    await user.click(await screen.findByRole("button", { name: "确认 2 位成员并开始协作" }));
    await waitFor(() => expect(rpc.decideRoleAgent).toHaveBeenCalledTimes(2));
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    failSecond = false;
    await user.click(await screen.findByRole("button", { name: "确认 1 位成员并开始协作" }));
    await waitFor(() => expect(rpc.decideRoleAgent).toHaveBeenCalledTimes(3));
    expect(rpc.decideRoleAgent).toHaveBeenLastCalledWith("platform-engineering", "chat-partial", "partial-2", "confirmed", 1);
  });

  it("继续协作发送失败时复用幂等键重试，且不重复确认或清除草稿", async () => {
    const recommendation = { id: "continue-retry", conversationId: "chat-continue-retry", workspaceId: "platform-engineering", userId: "member", source: "main_agent" as const, reason: "审查职责", agent: roleAgentLock, status: "pending" as const, revision: 1, createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:00Z" };
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-continue-retry", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "继续失败", createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:00Z" }, messages: [] });
    vi.mocked(rpc.getRoleAgentState).mockResolvedValue({ recommendations: [recommendation], sessions: [], events: [] });
    vi.mocked(rpc.sendChatMessage).mockRejectedValueOnce(new Error("temporary failure"));
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-continue-retry");
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "保留这条草稿");
    await user.click(await screen.findByRole("button", { name: "查看成员并开始协作" }));
    await user.click(await screen.findByRole("button", { name: "确认 1 位成员并开始协作" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "重试开始协作" })).toBeTruthy());
    expect(rpc.decideRoleAgent).toHaveBeenCalledTimes(1);
    const idempotencyKey = vi.mocked(rpc.sendChatMessage).mock.calls[0]?.[3];
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("保留这条草稿");
    await user.click(screen.getByRole("button", { name: "重试开始协作" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1]?.[3]).toBe(idempotencyKey);
    expect(rpc.decideRoleAgent).toHaveBeenCalledTimes(1);
  });

  it("独立会话文件区保留历史仓库关联，连接已移除时显示不可用", async () => {
    vi.mocked(rpc.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
    vi.mocked(rpc.listGitConnectors).mockResolvedValue([]);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-bindings", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "独立仓库", createdAt: "2026-10-19T00:00:00Z", updatedAt: "2026-10-19T00:00:00Z", repositories: [{ connectorId: "removed", repositoryUrl: "https://git.company.test/team/app.git", fullName: "team/app", directory: "repo-app" }] }, messages: [] });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-bindings&files=repositories");
    const summary = await screen.findByRole("list", { name: "关联仓库" });
    expect(within(summary).getByText("team/app")).toBeTruthy();
    expect(await within(summary).findByText("连接不可用")).toBeTruthy();
  });

  it.each([false, true].flatMap(streamed => [false, true].map(nested => ({ streamed, nested }))))("SkyBot 回复文件默认左右布局且手动全宽不丢草稿（流式：$streamed，Thread：$nested）", async ({ streamed, nested }) => {
    const user = userEvent.setup();
    const thread = persistedThread();
    const conversation = nested ? persistedThreadChat(thread).conversation : { id: "chat-reply-files", userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, title: "交付文件", createdAt: "", updatedAt: "" };
    const text = '已生成 `artifacts/report.md`，并修改 [入口](src/main.ts:12)。';
    const stamp = "2026-11-12T00:00:00Z";
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation, messages: [
      { id: "file-request", conversationId: conversation.id, role: "user", text: "检查并生成报告", createdAt: stamp },
      { id: "reply-files", conversationId: conversation.id, turnId: streamed ? "file-turn" : undefined, role: "assistant", text, createdAt: stamp },
    ],
      ...(streamed ? {
        turns: [{ id: "file-turn", conversationId: conversation.id, workspaceId: conversation.workspaceId, userId: "member", messageId: "file-request", status: "succeeded", revision: 1, nextEventSequence: 2, createdAt: stamp, updatedAt: stamp } as ChatConversationTurn],
        events: [{ cursor: 1, turnId: "file-turn", sequence: 1, type: "agent.acp", data: { sequence: 1, kind: "message", text }, occurredAt: stamp }],
      } : {}),
    });
    const file = (path: string) => ({ path, name: path.split("/").at(-1)!, kind: "file" as const, size: 8, modifiedAt: "", text: true });
    vi.mocked(rpc.listSessionRepositories).mockResolvedValue({ repositories: [{ path: "app", name: "app", branch: "main", head: "abc" }], truncated: false });
    vi.mocked(rpc.listChatSessionFiles).mockImplementation(async (_workspaceId, _conversationId, scope) => ({ files: scope === "repositories" ? [file("app/src/main.ts")] : scope === "artifacts" ? [file("report.md")] : [] }));
    vi.mocked(rpc.readChatSessionFile).mockImplementation(async (_workspaceId, _conversationId, scope, path) => ({ file: file(path), contentBase64: encodeText(scope === "artifacts" ? "# 新报告" : "const changed = true"), revision: "v1", eof: true, nextOffset: 8 }));
    if (nested) {
      vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
      await prepareThreadProjectFixture(thread);
    }
    renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${nested ? `${thread.parentConversationId}&project=${thread.projectId}&thread=${thread.id}` : conversation.id}`);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "保留聊天草稿");
    const report = await screen.findByRole("link", { name: "artifacts/report.md" });
    await user.click(report);
    await screen.findByRole("separator", { name: "调整主会话宽度" });
    expect(screen.getByRole("button", { name: "工作区" }).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
    await waitFor(() => expect((screen.getByRole("textbox", { name: "文件编辑草稿" }) as HTMLTextAreaElement).value).toBe("# 新报告"));
    expect(rpc.readChatSessionFile).toHaveBeenCalledWith("platform-engineering", conversation.id, "artifacts", "report.md", 0, 256 << 10);
    const editor = screen.getByRole("textbox", { name: "文件编辑草稿" });
    await user.type(editor, "未保存");
    const expand = screen.getByRole("button", { name: "全宽展开文件工作区" });
    expand.focus(); await user.keyboard("{Enter}");
    expect(screen.queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull();
    expect(screen.queryByRole("separator", { name: "调整主会话宽度" })).toBeNull();
    expect(input.isConnected).toBe(true);
    const restore = screen.getByRole("button", { name: "恢复左右布局", pressed: true });
    expect(restore).toBe(expand);
    await user.click(restore);
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
    expect(screen.getByRole("textbox", { name: "文件编辑草稿" })).toBe(editor);
    await user.click(expand);
    await user.click(screen.getByRole("button", { name: "关闭会话详情" }));
    const workspaceTrigger = screen.getByRole("button", { name: "工作区" });
    await waitFor(() => {
      expect(workspaceTrigger.getAttribute("aria-expanded")).toBe("false");
      expect(report.isConnected).toBe(true);
      expect(document.activeElement).toBe(report);
    });
    const source = screen.getByRole("link", { name: "入口" });
    source.focus(); await user.keyboard("{Enter}");
    await screen.findByRole("separator", { name: "调整主会话宽度" });
    await waitFor(() => expect(rpc.readChatSessionFile).toHaveBeenCalledWith("platform-engineering", conversation.id, "repositories", "app/src/main.ts", 0, 256 << 10));
    await user.click(report);
    await waitFor(() => expect((screen.getByRole("textbox", { name: "文件编辑草稿" }) as HTMLTextAreaElement).value).toBe("# 新报告未保存"));
    expect(readInputText(input)).toBe("保留聊天草稿");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("文件引用进入既有输入框，只有用户发送后才创建消息", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-files", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "文件提问", createdAt: "2026-09-08T00:00:00Z", updatedAt: "2026-09-08T00:00:00Z" }, messages: [] });
    const file = { path: "main.ts", name: "main.ts", kind: "file" as const, size: 4, modifiedAt: "2026-09-08T00:00:00Z", text: true };
    vi.mocked(rpc.listChatSessionFiles).mockResolvedValue({ files: [file] });
    vi.mocked(rpc.readChatSessionFile).mockResolvedValue({ file, contentBase64: encodeText("code"), revision: "v1", eof: true, nextOffset: 4 });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-files&files=inputs");
    await user.click(await screen.findByRole("button", { name: "打开文件 main.ts" }));
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "已有草稿：");
    await user.click(await screen.findByRole("button", { name: "菜单引用文件" }));
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("已有草稿：");
    expect(screen.getByLabelText("提问文件引用")).toBeTruthy();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "描述要完成的工作" }));
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "解释文件");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expectChatSend("platform-engineering", expect.stringContaining('"content": "code"'), "chat-files", expect.any(String), undefined, "smart_approval", "agent_session", undefined, undefined, { gatewayId: "gateway", model: "model-a" }, undefined, "codex"));
  });

  it("会话工具使用非模态浮卡，切换与关闭保持主会话可操作", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-split", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "浮卡工具", createdAt: "2026-09-04T00:00:00Z", updatedAt: "2026-09-04T00:00:00Z" }, messages: [] });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-split");
    const trigger = await screen.findByRole("button", { name: "打开 Agent 协作" });
    const workspace = screen.getByRole("button", { name: "工作区" });
    expect(workspace.getAttribute("aria-expanded")).toBe("false");
    await user.click(trigger);
    expect(await screen.findByRole("dialog", { name: "协作" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "工作区" })).toBe(workspace);
    expect(screen.queryByRole("separator", { name: "调整主会话宽度" })).toBeNull();
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" }).getAttribute("aria-hidden")).toBeNull();
    const menuTrigger = screen.getByRole("button", { name: "会话更多操作" });
    await user.click(menuTrigger);
    expect(screen.getByRole("menuitem", { name: "任务" })).toBeTruthy();
    expect(screen.queryByRole("menuitem", { name: "协作" })).toBeNull();
    expect(screen.queryByRole("menuitem", { name: "文件" })).toBeNull();
    await user.click(screen.getByRole("menuitem", { name: "任务" }));
    expect(screen.queryByRole("dialog", { name: "协作" })).toBeNull();
    expect(await screen.findByRole("dialog", { name: "任务" })).toBeTruthy();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(menuTrigger));
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "协作" });
    const input = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.click(input);
    expect(screen.queryByRole("dialog", { name: "协作" })).toBeNull();
    expect(document.activeElement).toBe(input);
  });

  it("文件在右侧分栏打开，正文点击不关闭，调整宽度后关闭重开仍保留比例", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-files", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "分栏", createdAt: "", updatedAt: "" }, messages: [] });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-files");
    const trigger = await screen.findByRole("button", { name: "工作区" });
    const openFiles = async () => { if (trigger.getAttribute("aria-expanded") !== "true") await user.click(trigger); await screen.findByRole("separator", { name: "调整主会话宽度" }); };
    await openFiles();
    expect(screen.queryByRole("dialog", { name: "文件" })).toBeNull();
    const separator = await screen.findByRole("separator", { name: "调整主会话宽度" });
    expect(separator.className).not.toContain("hidden");
    const panel = document.querySelector('[data-slot="chat-workspace-inspector"]')!;
    expect(within(panel as HTMLElement).getByRole("region", { name: "项目工作区" })).toBeTruthy();
    const initial = Number(separator.getAttribute("aria-valuenow"));
    separator.focus();
    await user.keyboard("{ArrowLeft}");
    expect(Number(separator.getAttribute("aria-valuenow"))).toBe(initial - 2);
    const input = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "保留主会话草稿");
    await user.click(screen.getByRole("button", { name: "关闭会话详情" }));
    expect(panel.className).toContain("hidden");
    await openFiles();
    expect(separator.className).not.toContain("hidden");
    expect(Number(separator.getAttribute("aria-valuenow"))).toBe(initial - 2);
    expect(readInputText(input)).toBe("保留主会话草稿");
    expect(JSON.parse(localStorage.getItem("fusion-chat-workspace-sizes")!).singleMain).toBe(initial - 2);
    await user.click(screen.getByRole("button", { name: "全宽展开文件工作区" }));
    await user.click(screen.getByRole("button", { name: "关闭会话详情" }));
    await waitFor(() => {
      expect(trigger.getAttribute("aria-expanded")).toBe("false");
      expect(document.activeElement).toBe(trigger);
    });
    expect(panel.className).toContain("hidden");
  });

  it("selects the authorization mode for a new conversation", async () => {
    const user = userEvent.setup();
    renderPage();
    await user.click(await screen.findByRole("button", { name: "操作授权：智能审批" }));
    await user.click(screen.getByText("每次确认"));
    expect(await screen.findByRole("button", { name: "操作授权：每次确认" })).toBeTruthy();
    expect(rpc.updateChatActionMode).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "修改 Flow");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    expectChatSend("platform-engineering", "修改 Flow", "project-main", expect.any(String), undefined, "confirm_each", "agent_session", undefined, undefined, { gatewayId: "gateway", model: "model-a" }, undefined, "pi");
    expect(rpc.updateChatActionMode).not.toHaveBeenCalled();
  });

  it.each(["agent", "assistant"])("已有 %s 会话的授权选择随消息提交，失败重试保持模式和幂等键", async mode => {
    const user = userEvent.setup();
    const kind = mode === "agent" ? "agent_session" : "assistant_chat";
    const detail: ChatConversationDetail = { conversation: { id: "chat-mode", userId: "member", workspaceId: "platform-engineering", type: kind, title: "授权草稿", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.getChatActionModeSettings).mockResolvedValue({ userDefault: { mode: "smart_approval", revision: 1 }, conversation: { mode: "smart_approval", revision: 2 }, workspaceMaximum: { mode: "automatic", revision: 1 }, requestedMode: "smart_approval", effectiveMode: "smart_approval", limitedByWorkspace: false, policyRevision: "agent-action-policy.v1" });
    vi.mocked(rpc.sendChatMessage).mockReset().mockRejectedValueOnce(new HTTPClientError(503, "service.unavailable", "暂不可用")).mockResolvedValueOnce(detail);
    renderPage(`/w/platform-engineering/chat?mode=${mode}&conversation=chat-mode`);
    await user.click(await screen.findByRole("button", { name: "操作授权：智能审批" }));
    await user.click(screen.getByRole("radio", { name: /每次确认/ }));
    await user.click(screen.getByRole("radio", { name: /^(全自动|自动执行)/ }));
    await user.click(screen.getByRole("radio", { name: /每次确认/ }));
    await user.keyboard("{Escape}");
    expect(rpc.updateChatActionMode).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    const inputName = mode === "agent" ? "描述要完成的工作" : "询问助手";
    const input = screen.getByRole("textbox", { name: inputName });
    await user.type(input, "按选中的授权继续");
    fireEvent.submit(input.closest("form")!);
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(readInputText(screen.getByRole("textbox", { name: inputName }))).toBe("按选中的授权继续"));
    expect(screen.getByRole("button", { name: "操作授权：每次确认" })).toBeTruthy();
    fireEvent.submit(screen.getByRole("textbox", { name: inputName }).closest("form")!);
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    const calls = vi.mocked(rpc.sendChatMessage).mock.calls;
    expect(calls[0].slice(0, 7)).toEqual(["platform-engineering", "按选中的授权继续", "chat-mode", expect.any(String), undefined, "confirm_each", kind]);
    expect(calls[1][3]).toBe(calls[0][3]);
    expect(calls[1][5]).toBe("confirm_each");
    expect(rpc.updateChatActionMode).not.toHaveBeenCalled();
  });
  it.each(["chat-prepared-empty", "chat-existing-empty"])("Agent 空会话 %s 使用居中目标入口且不恢复旧引导", async (id) => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id, userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "新会话", createdAt: "2026-09-16T00:00:00Z", updatedAt: "2026-09-16T00:00:00Z" }, messages: [], turns: [] });
    const view = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${id}`);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(screen.getByRole("heading", { level: 1, name: "你想完成什么？" })).toBeTruthy();
    expect(input.closest('[data-slot="workspace-chat-empty-composer"]')).toBeTruthy();
    expect(view.container.querySelector('[data-slot="chat-composer-viewport"]')).toBeNull();
    expect(screen.queryByText(/告诉我你想做什么/)).toBeNull();
    expect(screen.queryByLabelText("快捷入口")).toBeNull();
    expect(screen.queryByText(/第一次来？点右上角/)).toBeNull();
  });

  it.each(["static", "disk", "empty"] as const)("项目主会话（%s 仓库状态）零消息时布局一致，仅有关联仓库时自动准备主会话", async (variant) => {
    const baseProject = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    const project = variant === "static"
      ? { ...baseProject, repositories: [{ connectorId: "github", repositoryUrl: "https://github.com/org/skills.git", directory: "skills" }] }
      : baseProject;
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [project], total: 1 });
    if (variant === "disk") {
      vi.mocked(repositoryAPI.listProjectRepositories).mockResolvedValue({ repositories: [{ path: "fusion-harness", name: "fusion-harness", branch: "main", head: "abc123" }], truncated: false });
    }
    const prepared: ChatConversationDetail = { conversation: { id: "chat-prepared-main", userId: "member", workspaceId: "platform-engineering", projectId: project.id, runtimeId: "pi", type: "agent_session", title: "新会话", createdAt: "", updatedAt: "" }, messages: [] };
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue(prepared);
    vi.mocked(projectAPI.bindChatProjectMain).mockImplementation(async input => ({ ...project, mainConversationId: input.conversationId, revision: project.revision + 1 }));
    vi.mocked(rpc.getChatConversation).mockResolvedValue(prepared);

    const view = renderPage(`/w/platform-engineering/chat?mode=agent&project=${project.id}`);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(screen.getByRole("heading", { level: 1, name: "你想完成什么？" })).toBeTruthy();
    expect(input.closest('[data-slot="workspace-chat-empty-composer"]')).toBeTruthy();
    expect(view.container.querySelector('[data-slot="chat-composer-viewport"]')).toBeNull();

    if (variant === "empty") {
      expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
      expect(screen.queryByRole("button", { name: "搜索消息" })).toBeNull();
      expect(screen.queryByRole("button", { name: "工作区" })).toBeNull();
      return;
    }

    await waitFor(() => expect(rpc.prepareChatConversation).toHaveBeenCalledWith("platform-engineering", `project-main:${project.id}`, "pi", project.id, { kind: "cloud" }, undefined, "main"));
    await waitFor(() => expect(screen.getByRole("button", { name: "搜索消息" })).toBeTruthy());
    expect(screen.getByRole("button", { name: "工作区" })).toBeTruthy();
    expect(screen.getByRole("heading", { level: 1, name: "你想完成什么？" })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" }).closest('[data-slot="workspace-chat-empty-composer"]')).toBeTruthy();
  });

  it("Agent 新会话只保留目标输入，并把运行状态和既有资源明细收进运行实况", async () => {
    const user = userEvent.setup();
    renderPage();
    expect(await screen.findByRole("heading", { name: "你想完成什么？" })).toBeTruthy();
    expect(screen.queryByText("描述你的目标，Agent Bot 会按需安排协作、跟进执行并汇总结果。")).toBeNull();
    expect(screen.queryByText("直接输入目标开始；也可输入 / 选择可复用的 Skill")).toBeNull();
    expect(screen.queryByLabelText("快捷入口")).toBeNull();
    expect(screen.queryByText(/第一次来？点右上角/)).toBeNull();
    expect(screen.queryByRole("region", { name: "第一次使用 Agent Bot？" })).toBeNull();
    expect(screen.getByText("Agent 会话 · 新会话")).toBeTruthy();
    expect(screen.getByRole("img", { name: "助手空闲" }).closest("[data-animation]")?.getAttribute("data-animation")).toBe("idle");
    const emptyComposer = screen.getByRole("textbox", { name: "描述要完成的工作" }).closest('[data-slot="workspace-chat-empty-composer"]');
    expect(emptyComposer).toBeTruthy();
    expect(emptyComposer?.closest('[data-slot="workspace-chat-empty-content"]')).toBeTruthy();
    const live = await screen.findByRole("button", { name: /运行实况.*1/ });
    await user.click(live);
    expect(await screen.findByRole("dialog", { name: "运行实况" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /^开发机/ })).toBeNull();
    expect(screen.getByRole("button", { name: "AI 任务" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "协作成员" })).toBeNull();
    expect(screen.queryByText("全部开发机")).toBeNull();
    expect(screen.queryByText("全部任务")).toBeNull();
    expect(screen.getByRole("dialog", { name: "运行实况" }).textContent).not.toContain("frontend-lab");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "运行实况" })).toBeNull();
    expect(document.activeElement).toBe(live);
    await user.click(live);
    await user.click(screen.getByRole("button", { name: /修复登录回归/ }));
    expect(await screen.findByRole("heading", { name: "Task detail" })).toBeTruthy();
  });

  it("运行实况不展示个人 sandbox，并保留 Task 详情原路由", async () => {
    const user = userEvent.setup();
    renderPage();
    await user.click(await screen.findByRole("button", { name: /运行实况.*1/ }));
    expect(screen.queryByRole("button", { name: /^开发机/ })).toBeNull();
    expect(screen.queryByText("没有运行中的开发机")).toBeNull();
    expect(screen.getByRole("dialog", { name: "运行实况" }).textContent).not.toContain("frontend-lab");
    await user.click(screen.getByRole("button", { name: /修复登录回归/ }));
    expect(await screen.findByRole("heading", { name: "Task detail" })).toBeTruthy();
  });

  it("会话实际使用历史在空闲后仍显示，配置或草稿不冒充使用", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listTasks).mockResolvedValue([]);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "usage-1", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "检查发布", createdAt: "2026-10-02T00:00:00Z", updatedAt: "2026-10-02T00:00:00Z" },
      messages: [{ id: "user-1", conversationId: "usage-1", role: "user", text: "检查发布", recipient: { kind: "role_agent", agentAssetId: "review", sessionId: "member-1", displayName: "审查成员" }, skillReferences: [{ capabilityId: "unused", releaseVersion: "1.0.0", name: "仅引用的 Skill" }], createdAt: "2026-10-02T00:00:00Z" }],
      turns: [],
      runtimeUsage: { employeeId: "employee-1", skills: [{ id: "used", name: "已执行 Skill", releaseVersion: "2.0.0" }], mcp: [{ id: "server-1", name: "检查 MCP", callCount: 2, activeCalls: 0 }], processes: [{ id: "process-1", name: "构建进程", state: "ended" }] },
    } as ChatConversationDetail);
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=usage-1");
    const live = await screen.findByRole("dialog", { name: "运行实况" });
    const trigger = screen.getByRole("button", { name: /运行实况.*4/ });
    expect(trigger.querySelector("i")?.className).toContain("bg-muted-foreground");
    expect(within(live).getByText("审查成员")).toBeTruthy();
    expect(within(live).getByRole("button", { name: "Skills" }).getAttribute("aria-expanded")).toBe("true");
    expect(within(live).getByRole("button", { name: "MCP" }).getAttribute("aria-expanded")).toBe("true");
    expect(within(live).getByText("检查 MCP")).toBeTruthy();
    expect(within(live).getByText("构建进程")).toBeTruthy();
    expect(screen.queryByText("仅引用的 Skill")).toBeNull();
    expect(within(live).getByText("已执行 Skill")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: /经验沉淀查看员工经验/ }));
    expect((await screen.findByTestId("location")).textContent).toContain("/my-ai?employee=employee-1&tab=memory");
  });

  it("keeps Chat on its own Claude-style message and multiline composer contract", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValueOnce({
      conversation: { id: "chat-claude", userId: "member", workspaceId: "platform-engineering", runtimeId: "codex", title: "独立 Chat", createdAt: "2026-08-29T00:00:00Z", updatedAt: "2026-08-29T00:00:00Z" },
      messages: [
        { id: "message-user", conversationId: "chat-claude", role: "user", text: "检查发布流程", createdAt: "2026-08-29T00:00:00Z" },
        { id: "message-assistant", conversationId: "chat-claude", role: "assistant", text: "## 运行状态\n\n我先核对运行状态。", createdAt: "2026-08-29T00:00:01Z" },
      ],
    });
    renderPage("/w/platform-engineering/chat?conversation=chat-claude");

    const userMessage = await screen.findByText("检查发布流程");
    const assistantMessage = await screen.findByText("我先核对运行状态。");
    expect(userMessage.closest("[data-slot=chat-user-message]")?.className).toContain("bg-info");
    expect(assistantMessage.closest("article")).toBeTruthy();
    expect(assistantMessage.className).not.toContain("bg-[var(--surface-subtle)]");
    expect(await screen.findByRole("heading", { name: "运行状态" })).toBeTruthy();
    const messageNavigation = screen.getByRole("slider", { name: "会话消息导航" });
    expect(messageNavigation.getAttribute("aria-valuemax")).toBe("1");
    expect(userMessage.closest("[data-chat-message-id]")?.getAttribute("data-chat-message-id")).toBe("message-user");
    expect(assistantMessage.closest("[data-chat-message-id]")?.getAttribute("data-chat-message-id")).toBe("message-assistant");

    const composer = screen.getByRole("textbox", { name: "描述要完成的工作" });
    expect(composer.getAttribute("contenteditable")).toBe("true");
    await user.type(composer, "第一行{shift>}{enter}{/shift}第二行");
    expect(readInputText(composer)).toBe("第一行\n第二行");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    expectChatSend("platform-engineering", "第一行\n第二行", "chat-claude", expect.any(String), undefined, "smart_approval", "agent_session", undefined, undefined, { gatewayId: "gateway", model: "model-a" }, undefined, "codex");
  });

  it("+ 打开级联菜单，展开 Skill 搜索并 Escape 回到消息草稿", async () => {
    const user = userEvent.setup(); renderPage();
    await user.click(await screen.findByRole("button", { name: "添加上下文" }));
    await user.click(await screen.findByRole("button", { name: /引用 Skill/ }));
    const search = await screen.findByRole("textbox", { name: "搜索 Skill" });
    await waitFor(() => expect(document.activeElement).toBe(search));
    await user.keyboard("部署");
    expect((search as HTMLInputElement).value).toBe("部署");
    expect(screen.queryByRole("tab", { name: "个人" })).toBeNull();
    expect(screen.getByRole("button", { name: "上传文件" })).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "添加能力和资料" })).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "描述要完成的工作" })));
  });

  it("发送开发机不可用时显示可恢复说明，并保留草稿和幂等重试", async () => {
    vi.mocked(rpc.sendChatMessage).mockRejectedValueOnce(Object.assign(
      new Error("开发机内部连接详情不应展示"),
      { code: "chat.agent_server_unavailable" },
    ));
    const user = userEvent.setup();
    renderPage();

    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(input, "诊断 Chat 点击发送请求");
    await user.click(screen.getByRole("button", { name: "开始执行" }));

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("云电脑暂不可用");
    expect(alert.textContent).toContain("Agent 会话保存在你的云电脑中");
    expect(alert.textContent).not.toContain("开发机内部连接详情不应展示");
    expect(readInputText(input)).toBe("诊断 Chat 点击发送请求");
    const idempotencyKey = vi.mocked(rpc.sendChatMessage).mock.calls[0]?.[3];
    vi.mocked(rpc.sendChatMessage).mockResolvedValueOnce({ conversation: { id: "chat-retried", userId: "member", workspaceId: "platform-engineering", title: "诊断 Chat 点击发送请求", createdAt: "2026-08-29T00:00:00Z", updatedAt: "2026-08-29T00:00:01Z" }, messages: [] });
    await user.click(screen.getByRole("button", { name: "重新发送" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1]?.[3]).toBe(idempotencyKey);
  });

  it("发送未知失败时不展示后端原始内容", async () => {
    vi.mocked(rpc.sendChatMessage).mockRejectedValueOnce(new Error("credential=secret-value"));
    const user = userEvent.setup();
    renderPage();

    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "诊断 Chat 点击发送请求");
    await user.click(screen.getByRole("button", { name: "开始执行" }));

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("发送失败，请稍后重试。");
    expect(alert.textContent).not.toContain("credential=secret-value");
  });

  it("发送返回结构化错误与 Trace ID 时展示具体原因与可复制错误编号", async () => {
    vi.mocked(rpc.sendChatMessage).mockRejectedValueOnce(
      new HTTPClientError(500, "chat.operation_failed", "internal sql details", { traceId: "trace-chat-500" }),
    );
    const user = userEvent.setup();
    renderPage();

    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "排查发送失败原因");
    await user.click(screen.getByRole("button", { name: "开始执行" }));

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("会话消息发送失败，请稍后重试；若持续失败，请复制错误编号联系管理员排查。");
    expect(alert.textContent).not.toContain("internal sql details");
    expect(within(alert).getByRole("button", { name: /trace-chat-500/ })).toBeTruthy();
  });

  it("offers an explicit retry when a persisted conversation cannot load", async () => {
    vi.mocked(rpc.getChatConversation)
      .mockRejectedValueOnce(new Error("temporary unavailable"))
      .mockResolvedValueOnce({ conversation: { id: "chat-retry", userId: "member", workspaceId: "platform-engineering", title: "恢复的会话", createdAt: "2026-08-29T00:00:00Z", updatedAt: "2026-08-29T00:00:01Z" }, messages: [{ id: "message-1", conversationId: "chat-retry", role: "assistant", text: "会话已恢复。", createdAt: "2026-08-29T00:00:01Z" }] });
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?conversation=chat-retry");
    expect(await screen.findByRole("heading", { name: "无法载入会话" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "重新载入" }));
    expect(await screen.findByRole("heading", { name: "恢复的会话" })).toBeTruthy();
    expect(await screen.findByText("会话已恢复。")).toBeTruthy();
  });

  it("keeps the persisted conversation title as the page heading", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValueOnce({ conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", title: "完整路由审计", createdAt: "2026-08-22T00:00:00Z", updatedAt: "2026-08-22T00:00:00Z" }, messages: [{ id: "message-1", conversationId: "chat-1", role: "assistant", text: "已完成。", createdAt: "2026-08-22T00:00:00Z" }] });
    renderPage("/w/platform-engineering/chat?conversation=chat-1");
    expect(await screen.findByRole("heading", { name: "完整路由审计" })).toBeTruthy();
    expect(screen.getByRole("img", { name: "Agent 已完成回复" }).closest("[data-animation]")?.getAttribute("data-animation")).toBe("happy");
  });

  it("maps running and failed Turns to working and error Orb states", async () => {
    const detail = (status: "running" | "failed") => ({ conversation: { id: `chat-${status}`, userId: "member", workspaceId: "platform-engineering", title: `Agent ${status}`, createdAt: "2026-08-22T00:00:00Z", updatedAt: "2026-08-22T00:00:00Z" }, messages: [{ id: "message-user", conversationId: `chat-${status}`, role: "user" as const, text: "检查状态", createdAt: "2026-08-22T00:00:00Z" }], turns: [{ id: `turn-${status}`, conversationId: `chat-${status}`, workspaceId: "platform-engineering", userId: "member", messageId: "message-user", personalMemorySnapshotId: "snapshot-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64), status, failureCode: status === "failed" ? "runtime_failed" : undefined, revision: 2, nextEventSequence: 2, createdAt: "2026-08-22T00:00:00Z", updatedAt: "2026-08-22T00:00:00Z" }] });
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail("running"));
    renderPage("/w/platform-engineering/chat?conversation=chat-running");
    expect((await screen.findAllByRole("img", { name: "SkyBot 正在工作" })).every((avatar) => avatar.closest("[data-animation]")?.getAttribute("data-animation") === "working")).toBe(true);
    cleanup();

    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail("failed"));
    renderPage("/w/platform-engineering/chat?conversation=chat-failed");
    expect((await screen.findByRole("img", { name: "Agent 执行失败" })).closest("[data-animation]")?.getAttribute("data-animation")).toBe("sad");
    expect(screen.getByText(/runtime_failed/)).toBeTruthy();
  });

  it.each(["tool", "body", "plain", "acp"] as const)("同一失败 Turn 的 %s 内容与失败详情只使用一个助手消息外壳", async kind => {
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const user = userEvent.setup();
    const detail = failedTurnDetail(`chat-single-${kind}`, "message-user", "检查状态", []);
    if (kind !== "acp") detail.conversation.type = "assistant_chat";
    detail.turns[0].failureMessage = "执行到此处遇到限制，请调整后重试。";
    detail.events = [{ cursor: 2, turnId: "turn-failed", type: "turn.failed", sequence: 2, occurredAt: "2026-09-11T00:00:02Z", data: { presentation: { reasoning: kind === "plain" ? undefined : "先确认现有状态再执行操作。", traceIds: ["trace-single-failure"] } } }];
    if (kind === "tool" || kind === "body") detail.events.unshift({ cursor: 1, turnId: "turn-failed", type: "tool.activity", sequence: 1, occurredAt: "2026-09-11T00:00:01Z", data: { callId: "call-failed", toolName: "get_workspace_status", status: "failed" } });
    if (kind === "body") detail.messages.push({ id: "partial-answer", conversationId: detail.conversation.id, turnId: "turn-failed", role: "assistant", text: "已经完成前置检查。", createdAt: "2026-09-11T00:00:01Z" });
    if (kind === "acp") detail.events.unshift({ cursor: 1, turnId: "turn-failed", type: "agent.acp", sequence: 1, occurredAt: "2026-09-11T00:00:01Z", data: { kind: "message", text: "已经完成前置检查。" } });
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage(`/w/platform-engineering/chat?mode=${kind === "acp" ? "agent" : "assistant"}&conversation=${detail.conversation.id}`);
    const alert = await screen.findByRole("alert");
    const reply = alert.closest("article")!;
    expect(document.querySelectorAll('article[data-chat-layout="slack"]')).toHaveLength(1);
    expect(reply.getAttribute("data-chat-layout")).toBe("slack");
    expect(reply.querySelectorAll('[data-slot="chat-reply-avatar"]')).toHaveLength(1);
    expect(reply.querySelectorAll("header time")).toHaveLength(1);
    expect(reply.querySelectorAll("header")).toHaveLength(1);
    const trigger = within(reply).getByRole("button", { name: "失败详情" });
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    await user.click(trigger);
    expect(within(reply).getByRole("region", { name: "失败原因" }).textContent).toContain(detail.turns[0].failureMessage);
    expect(within(reply).getByRole("button", { name: "复制 trace-id" })).toBeTruthy();
    if (kind === "body" || kind === "acp") expect(await within(reply).findByText("已经完成前置检查。")).toBeTruthy();
    if (kind === "tool" || kind === "body") {
      await user.click(within(reply).getByRole("button", { name: "执行详情" }));
      const execution = await screen.findByRole("complementary", { name: "执行详情" });
      expect(within(execution).getByRole("button", { name: "get_workspace_status · 执行失败" })).toBeTruthy();
      expect(within(execution).getByRole("button", { name: /思考过程/ })).toBeTruthy();
    }
  });

  it("四次重试共用一条用户消息时，最新失败 Turn 的三项工具活动和错误只有一个助手外壳", async () => {
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const user = userEvent.setup();
    const detail = failedTurnDetail("chat-shared-retry-message", "shared-message", "诊断当前执行环境", []);
    detail.conversation.type = "assistant_chat";
    detail.turns = Array.from({ length: 4 }, (_, index) => ({ ...detail.turns[0], id: `attempt-${index + 1}`, retrySourceTurnId: index ? `attempt-${index}` : undefined, failureMessage: `第 ${index + 1} 次执行失败。`, createdAt: `2026-09-11T00:0${index}:00Z` }));
    detail.events = detail.turns.flatMap((turn, index) => [
      { cursor: index * 3 + 1, turnId: turn.id, type: "tool.activity" as const, sequence: 1, occurredAt: turn.createdAt, data: { callId: `${turn.id}-read`, toolName: "get_workspace_status", status: "completed", durationMs: 12 } },
      { cursor: index * 3 + 2, turnId: turn.id, type: "tool.activity" as const, sequence: 2, occurredAt: turn.createdAt, data: { callId: `${turn.id}-check`, toolName: "list_workspace_files", status: "completed", durationMs: 25 } },
      { cursor: index * 3 + 3, turnId: turn.id, type: "tool.activity" as const, sequence: 3, occurredAt: turn.createdAt, data: { callId: `${turn.id}-diagnostic`, toolName: "sandbox_diagnostic_delegate__v1", status: "failed", durationMs: 100000 } },
    ]);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?mode=assistant&conversation=chat-shared-retry-message");
    await screen.findByRole("button", { name: "重试" });
    expect(screen.getAllByText("诊断当前执行环境")).toHaveLength(1);
    expect(document.querySelectorAll('article[data-chat-layout="slack"]')).toHaveLength(4);
    expect(screen.getAllByRole("alert")).toHaveLength(4);
    for (const turn of detail.turns) {
      const reply = document.querySelector<HTMLElement>(`[data-chat-message-id="assistant-tool:${turn.id}"]`)!;
      expect(reply.querySelectorAll('[data-slot="chat-reply-avatar"]')).toHaveLength(1);
      expect(reply.querySelectorAll("header time")).toHaveLength(1);
      expect(within(reply).getAllByRole("alert")).toHaveLength(1);
      expect(within(reply).getAllByRole("button", { name: "执行详情" })).toHaveLength(1);
      expect(within(reply).getAllByRole("button", { name: "失败详情" })).toHaveLength(1);
    }
    const latest = document.querySelector<HTMLElement>('[data-chat-message-id="assistant-tool:attempt-4"]')!;
    await user.click(within(latest).getByRole("button", { name: "失败详情" }));
    expect(within(latest).getByRole("region", { name: "失败原因" }).textContent).toBe("第 4 次执行失败。");
    await user.click(within(latest).getByRole("button", { name: "执行详情" }));
    const execution = await screen.findByRole("complementary", { name: "执行详情" });
    expect(within(execution).getByRole("button", { name: "get_workspace_status · 已完成" })).toBeTruthy();
    expect(within(execution).getByRole("button", { name: "list_workspace_files · 已完成" })).toBeTruthy();
    expect(within(execution).getByRole("button", { name: "sandbox_diagnostic_delegate__v1 · 执行失败" }).getAttribute("aria-expanded")).toBe("true");
    expect(within(execution).getByText("100.0s")).toBeTruthy();
    expect(within(execution).getByText("调用 ID：attempt-4-diagnostic")).toBeTruthy();
  });

  it("Assistant 重试和后续轮次保留历史失败的同一消息、工具详情及展开状态", async () => {
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const detail = failedTurnDetail("chat-failed-history", "message-user", "检查状态", []);
    detail.conversation.type = "assistant_chat";
    detail.turns[0].failureMessage = "历史执行失败的具体原因。";
    detail.events = [{ cursor: 1, turnId: "turn-failed", type: "tool.activity", sequence: 1, occurredAt: "2026-09-11T00:00:01Z", data: { callId: "history-call", toolName: "get_workspace_status", status: "failed" } }];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const { client } = renderPage("/w/platform-engineering/chat?mode=assistant&conversation=chat-failed-history");
    const trigger = await screen.findByRole("button", { name: "失败详情" });
    fireEvent.click(trigger);
    const reply = trigger.closest("article");
    const retried = { ...detail, turns: [...detail.turns, { ...detail.turns[0], id: "turn-retry", retrySourceTurnId: "turn-failed", status: "running" as const, failureCode: undefined, failureMessage: undefined }] };
    act(() => client.setQueryData(["chat", "platform-engineering", "chat-failed-history"], retried));
    await waitFor(() => expect(screen.queryByRole("button", { name: "重试" })).toBeNull());
    expect(screen.getByRole("alert").closest("article")).toBe(reply);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    const completed = { ...retried, turns: [detail.turns[0], { ...retried.turns[1], status: "succeeded" as const }], messages: [...detail.messages, { id: "retry-result", conversationId: detail.conversation.id, turnId: "turn-retry", role: "assistant" as const, text: "重试成功。", createdAt: "2026-09-11T00:00:03Z" }] };
    act(() => client.setQueryData(["chat", "platform-engineering", "chat-failed-history"], completed));
    await screen.findByText("重试成功。");
    expect(screen.getAllByRole("alert")).toHaveLength(1);
    expect(screen.getByRole("alert").closest("article")).toBe(reply);
    expect(within(reply!).getByRole("region", { name: "失败原因" }).textContent).toBe("历史执行失败的具体原因。");
    expect(document.querySelectorAll('article[data-chat-layout="slack"]')).toHaveLength(2);
    fireEvent.click(within(reply!).getByRole("button", { name: "执行详情" }));
    expect(await screen.findByRole("button", { name: "get_workspace_status · 执行失败" })).toBeTruthy();
  });

  it("当前轮次失败详情默认收起，支持键盘展开和再次收起", async () => {
    const user = userEvent.setup();
    const detail: ChatConversationDetail = failedTurnDetail("chat-details", "message-failed", "检查状态", []);
    detail.turns![0].failureMessage = "模型服务返回 429：请求过于频繁。\nrequest-id: example-request\n<script>不可执行</script>";
    detail.turns!.unshift({ ...detail.turns![0], id: "old-failure", failureMessage: "旧轮次失败原因", createdAt: "2026-09-09T00:00:00Z" });
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const { client } = renderPage("/w/platform-engineering/chat?conversation=chat-details");
    const trigger = await screen.findByRole("button", { name: "失败详情" });
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(screen.getByRole("alert").textContent).toContain("runtime_failed");
    expect(screen.queryByText("旧轮次失败原因")).toBeNull();
    trigger.focus();
    await user.keyboard("{Enter}");
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    const reason = screen.getByLabelText("失败原因");
    expect(reason.textContent).toBe(detail.turns![1].failureMessage);
    expect(reason.querySelector("script")).toBeNull();
    await user.keyboard(" ");
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(trigger);
    await user.click(trigger);
    const nextDetail = { ...detail, turns: [...detail.turns!, { ...detail.turns![1], id: "next-failure", failureMessage: "下一轮模型响应超时。" }] };
    act(() => client.setQueryData(["chat", "platform-engineering", "chat-details"], nextDetail));
    await waitFor(() => expect(screen.getByLabelText("失败原因").textContent).toBe("下一轮模型响应超时。"));
    expect(screen.getByRole("button", { name: "失败详情" }).getAttribute("aria-expanded")).toBe("false");
  });

  it("旧失败记录没有具体原因时保留摘要和可展开的定位详情", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue(failedTurnDetail("chat-legacy", "message-failed", "检查状态", []));
    renderPage("/w/platform-engineering/chat?conversation=chat-legacy");
    expect((await screen.findByRole("alert")).textContent).toContain("runtime_failed");
    const trigger = screen.getByRole("button", { name: "失败详情" });
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    await userEvent.setup().click(trigger);
    expect(screen.getByLabelText("失败原因").textContent).toContain("历史记录未保存具体原因");
    expect(screen.getByText("turn-failed")).toBeTruthy();
  });

  it("失败展示出错环节、安全原因、协议状态与可复制的定位标识", async () => {
    const detail = failedTurnDetail("chat-stage", "message-failed", "检查状态", []);
    detail.turns![0].model = { gatewayId: "gateway-platform", logicalModel: "agent-default", modelId: "gpt-test" };
    detail.events = [{
      cursor: 1,
      turnId: "turn-failed",
      type: "turn.failed",
      sequence: 2,
      occurredAt: "2026-09-11T00:00:00Z",
      data: { presentation: { failureStage: "model_request", failureStatusCode: 429, failureReason: "rate_limited", failureMessage: "模型服务限流，请稍后重试。", traceIds: ["trace-model-429"] } },
    }];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?conversation=chat-stage");
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("大模型请求");
    expect(alert.textContent).toContain("runtime_failed");
    expect(alert.textContent).not.toContain("模型服务限流，请稍后重试。");
    const detailTrigger = screen.getByRole("button", { name: "失败详情" });
    expect(detailTrigger.getAttribute("aria-expanded")).toBe("false");
    await userEvent.setup().click(detailTrigger);
    expect(screen.getByLabelText("失败原因").textContent).toContain("模型服务限流，请稍后重试。");
    expect(screen.getByText("429")).toBeTruthy();
    expect(screen.getByText("turn-failed")).toBeTruthy();
    expect(screen.getByText("agent-default / gpt-test")).toBeTruthy();
    expect(screen.getByText("gateway-platform")).toBeTruthy();
    expect(screen.getByText("trace-model-429")).toBeTruthy();
    expect(screen.getByRole("button", { name: "复制 trace-id" })).toBeTruthy();
  });

  it("失败详情显示经验证的工具参数元数据，不展示原始参数或错误", async () => {
    const detail = failedTurnDetail("chat-tool-arguments", "message-failed", "检查工具调用", []);
    detail.events = [{
      cursor: 1,
      turnId: "turn-failed",
      type: "turn.failed",
      sequence: 2,
      occurredAt: "2026-09-11T00:00:00Z",
      data: { presentation: { toolArgumentFailure: { toolName: "read_workspace_file", issue: "invalid_json", argumentBytes: 0, jsonOffset: 0, rawArguments: "{token: secret}", err: "parse failed" } } },
    }];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?conversation=chat-tool-arguments");
    await userEvent.setup().click(await screen.findByRole("button", { name: "失败详情" }));
    expect(screen.getByText("read_workspace_file")).toBeTruthy();
    expect(screen.getByText("JSON 格式错误")).toBeTruthy();
    expect(screen.getByText("参数字节数").parentElement?.textContent).toContain("0");
    expect(screen.getByText("JSON 错误字节位置").parentElement?.textContent).toContain("0");
    expect(screen.queryByText("{token: secret}")).toBeNull();
    expect(screen.queryByText("parse failed")).toBeNull();
  });

  it("Assistant 仅将已验证的工具参数失败投影为共享活动行", async () => {
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const user = userEvent.setup();
    const detail = failedTurnDetail("chat-assistant-tool", "message-failed", "检查工具调用", []);
    detail.conversation.type = "assistant_chat";
    detail.events = [{
      cursor: 1,
      turnId: "turn-failed",
      type: "turn.failed",
      sequence: 2,
      occurredAt: "2026-09-11T00:00:00Z",
      data: { presentation: { toolArgumentFailure: { toolName: "read_workspace_file", issue: "invalid_json", argumentBytes: 0, jsonOffset: 0, rawArguments: "{token: secret}", err: "parse failed" } } },
    }];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?mode=assistant&conversation=chat-assistant-tool");
    await user.click(await screen.findByRole("button", { name: "执行详情" }));
    const execution = await screen.findByRole("complementary", { name: "执行详情" });
    const activity = within(execution).getByRole("button", { name: "工具参数校验失败：read_workspace_file · 执行失败" });
    expect(activity.textContent).toContain("执行失败");
    expect(activity.getAttribute("aria-expanded")).toBe("true");
    expect(screen.queryByText("{token: secret}")).toBeNull();
    expect(screen.queryByText("parse failed")).toBeNull();
    expect(screen.getByLabelText("输出内容").textContent).toContain("JSON 格式错误");
    expect(screen.getByLabelText("输出内容").textContent).toContain("JSON 错误字节位置：0");
    expect(screen.queryByText("参数字节数")).toBeNull();
  });

  it("Assistant 按 Turn 与调用 ID 合并公开工具状态，不冒充输入输出", async () => {
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const user = userEvent.setup();
    const detail = failedTurnDetail("chat-assistant-activity", "message-failed", "检查工具调用", []);
    detail.conversation.type = "assistant_chat";
    detail.events = [
      { cursor: 4, turnId: "turn-failed", type: "tool.activity", sequence: 4, occurredAt: "2026-09-11T00:00:04Z", data: { callId: "call-1", toolName: "read_workspace_file", status: "completed", durationMs: 25, output: "private" } },
      { cursor: 2, turnId: "turn-failed", type: "tool.activity", sequence: 2, occurredAt: "2026-09-11T00:00:02Z", data: { callId: "call-1", toolName: "read_workspace_file", status: "running" } },
      { cursor: 3, turnId: "other-turn", type: "tool.activity", sequence: 3, occurredAt: "2026-09-11T00:00:03Z", data: { callId: "call-2", toolName: "write_workspace_file", status: "failed" } },
    ];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?mode=assistant&conversation=chat-assistant-activity");
    await user.click(await screen.findByRole("button", { name: "执行详情" }));
    const execution = await screen.findByRole("complementary", { name: "执行详情" });
    const activity = within(execution).getByRole("button", { name: "read_workspace_file · 已完成" });
    expect(screen.queryByRole("button", { name: "write_workspace_file · 执行失败" })).toBeNull();
    await user.click(activity);
    expect(screen.getByText("调用 ID：call-1")).toBeTruthy();
    expect(screen.getByText("25ms")).toBeTruthy();
    expect(screen.getByText("此调用未提供执行详情。")).toBeTruthy();
    expect(screen.queryByText("private")).toBeNull();
  });

  it("Assistant 在运行中工具活动与成功回复之间只保留该 Turn 的一个活动入口", async () => {
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const running = {
      conversation: { id: "chat-assistant-running", userId: "member", workspaceId: "platform-engineering", type: "assistant_chat" as const, title: "运行中", createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z" },
      messages: [{ id: "message-user", conversationId: "chat-assistant-running", role: "user" as const, text: "检查状态", createdAt: "2026-09-11T00:00:00Z", deliveredAt: "2026-09-11T00:00:00Z" }],
      turns: [{ id: "turn-running", conversationId: "chat-assistant-running", workspaceId: "platform-engineering", userId: "member", messageId: "message-user", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "running" as const, revision: 1, nextEventSequence: 3, createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z" }],
      events: [{ cursor: 2, turnId: "turn-running", type: "tool.activity" as const, sequence: 2, occurredAt: "2026-09-11T00:00:01Z", data: { callId: "call-status", toolName: "get_workspace_status", status: "running" } }],
    };
    const completed = {
      ...running,
      messages: [...running.messages, { id: "message-assistant", conversationId: "chat-assistant-running", turnId: "turn-running", role: "assistant" as const, text: "状态已确认。", createdAt: "2026-09-11T00:00:02Z" }],
      turns: [{ ...running.turns[0], status: "succeeded" as const, updatedAt: "2026-09-11T00:00:02Z" }],
      events: [{ cursor: 3, turnId: "turn-running", type: "tool.activity" as const, sequence: 3, occurredAt: "2026-09-11T00:00:02Z", data: { callId: "call-status", toolName: "get_workspace_status", status: "completed", durationMs: 15 } }],
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(running);
    const { client } = renderPage("/w/platform-engineering/chat?mode=assistant&conversation=chat-assistant-running");
    const summary = await screen.findByRole("button", { name: "执行详情" });
    expect(screen.getAllByRole("button", { name: "执行详情" })).toHaveLength(1);
    fireEvent.click(summary);
    const runningDetail = await screen.findByRole("complementary", { name: "执行详情" });
    expect(within(runningDetail).getByRole("button", { name: "get_workspace_status · 执行中" })).toBeTruthy();
    const executionQuery = within(runningDetail).getByRole("textbox", { name: "搜索当前回复的执行详情" });
    fireEvent.change(executionQuery, { target: { value: "get_workspace" } });
    expect(screen.queryByText("状态已确认。")).toBeNull();
    act(() => client.setQueryData(["chat", "platform-engineering", "chat-assistant-running"], completed));
    const execution = await screen.findByRole("complementary", { name: "执行详情" });
    expect(await within(execution).findByRole("button", { name: "get_workspace_status · 已完成" })).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "执行详情" })).toHaveLength(1);
    expect(within(execution).getByRole("textbox", { name: "搜索当前回复的执行详情" })).toBe(executionQuery);
    expect((executionQuery as HTMLInputElement).value).toBe("get_workspace");
    fireEvent.change(executionQuery, { target: { value: "" } });
    expect(within(execution).getByText("状态已确认。")).toBeTruthy();
    fireEvent.click(within(execution).getByRole("button", { name: "关闭执行详情" }));
    expect(screen.getByText("状态已确认。")).toBeTruthy();
  });

  it("Assistant 运行中的工具活动只占一个回复块，不再叠加输入气泡", async () => {
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const detail = {
      conversation: { id: "chat-assistant-typing", userId: "member", workspaceId: "platform-engineering", type: "assistant_chat" as const, title: "克隆失败排查", createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z" },
      messages: [{ id: "message-user", conversationId: "chat-assistant-typing", role: "user" as const, text: "为什么 Git Clone 一直失败？", createdAt: "2026-09-11T00:00:00Z", deliveredAt: "2026-09-11T00:00:00Z" }],
      turns: [{ id: "turn-running", conversationId: "chat-assistant-typing", workspaceId: "platform-engineering", userId: "member", messageId: "message-user", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "running" as const, revision: 1, nextEventSequence: 5, createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z" }],
      events: [1, 2, 3, 4].map((index) => ({ cursor: index, turnId: "turn-running", type: "tool.activity" as const, sequence: index, occurredAt: `2026-09-11T00:00:0${index}Z`, data: { callId: `call-${index}`, toolName: "run_command", status: "running" } })),
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?mode=assistant&conversation=chat-assistant-typing");
    expect(await screen.findByRole("button", { name: "执行详情" })).toBeTruthy();
    expect(screen.getByText("4 项工具活动")).toBeTruthy();
    expect(screen.queryByLabelText("SkyBot 正在工作")).toBeNull();
  });

  it("失败的成员派发恢复目标并以新键重试，不会交给 Agent Bot", async () => {
    const user = userEvent.setup();
    const detail = failedTurnDetail("chat-direct-failed", "message-direct-failed", "请复查这个变更", []);
    detail.messages[0] = {
      ...detail.messages[0]!,
      recipient: { kind: "role_agent", agentAssetId: roleAgentLock.assetId, sessionId: "member-session-retry", displayName: "Security Reviewer" },
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.getRoleAgentState).mockResolvedValue({
      recommendations: [],
      sessions: [{ id: "member-session-retry", recommendationId: "recommendation-retry", conversationId: "chat-direct-failed", workspaceId: "platform-engineering", userId: "member", agent: { ...roleAgentLock, executionKind: "fusion_managed_role" }, status: "failed", revision: 2, createdAt: "2026-09-15T00:00:00Z", updatedAt: "2026-09-15T00:01:00Z" }],
      events: [],
    } as never);

    renderPage("/w/platform-engineering/chat?conversation=chat-direct-failed");
    await screen.findByText("已派发给 @Security Reviewer");
    await user.click(screen.getByRole("button", { name: "编辑后重新发送" }));
    expect(screen.getByText("@Security Reviewer", { selector: '[data-slot="prompt-mention"]' })).toBeTruthy();
    const composer = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await clearInput(user, composer);
    await user.click(screen.getByRole("button", { name: "重试" }));

    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledTimes(1));
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(vi.mocked(rpc.dispatchRoleAgent).mock.calls[0]![0]).toMatchObject({
      workspaceId: "platform-engineering",
      conversationId: "chat-direct-failed",
      agentAssetId: roleAgentLock.assetId,
      releaseVersion: roleAgentLock.releaseVersion,
      instruction: "请复查这个变更",
      sessionId: "member-session-retry",
      idempotencyKey: expect.any(String),
    });
  });

  it("明确变更携带服务器需求版本，响应丢失后的重试保留原版本与命令", async () => {
    const user = userEvent.setup();
    const detail = failedTurnDetail("chat-work-change", "message-direct-change", "原成员输入", []);
    detail.messages[0] = { ...detail.messages[0]!, recipient: { kind: "role_agent", agentAssetId: roleAgentLock.assetId, sessionId: "member-change", displayName: "Security Reviewer" } };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.getRoleAgentState).mockResolvedValue({ recommendations: [], sessions: [{ id: "member-change", recommendationId: "recommendation-change", conversationId: detail.conversation.id, workspaceId: "platform-engineering", userId: "member", agent: { ...roleAgentLock, executionKind: "fusion_managed_role" }, status: "ready", revision: 2 }], events: [] } as never);
    const run = { id: "current-work", state: "active", revision: 7, contractVersion: 2, requirementRevision: 2 };
    vi.mocked(roleRunsAPI.getRoleRuns).mockResolvedValue([run] as never);
    vi.mocked(rpc.dispatchRoleAgent).mockRejectedValueOnce(new Error("response lost"));
    const { client } = renderPage("/w/platform-engineering/chat?conversation=chat-work-change");
    await screen.findByText("已派发给 @Security Reviewer");
    await user.click(screen.getByRole("button", { name: "编辑后重新发送" }));
    const composer = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await clearMentionBody(user, composer);
    await user.type(composer, "增加金额字段");
    await waitFor(() => expect(roleRunsAPI.getRoleRuns).toHaveBeenCalled());
    await user.click(screen.getByRole("combobox", { name: "成员输入用途" }));
    await user.click(screen.getByRole("option", { name: "修改当前工作需求" }));
    await user.click(screen.getByRole("button", { name: "发送给 Security Reviewer" }));
    await screen.findByText(/点名派发失败/);
    const first = vi.mocked(rpc.dispatchRoleAgent).mock.calls[0]![0];
    expect(first).toMatchObject({ workIntent: "change", expectedRequirementRevision: 2, instruction: "@Security Reviewer 增加金额字段", sessionId: "member-change" });
    // 服务端可能已完成版本变更；原命令重放不能再提一次新变更。
    act(() => client.setQueryData(["chat-work", "platform-engineering", "chat-work-change"], [{ ...run, requirementRevision: 3 }]));
    await user.click(screen.getByRole("button", { name: "发送给 Security Reviewer" }));
    await waitFor(() => expect(rpc.dispatchRoleAgent).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.dispatchRoleAgent).mock.calls[1]![0]).toMatchObject({ idempotencyKey: first.idempotencyKey, workIntent: "change", expectedRequirementRevision: 2 });
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("重试关联失败轮次并复用原消息，传输重发复用幂等键", async () => {
    const user = userEvent.setup();
    const reference = { workspaceId: "platform-engineering", conversationId: "chat-failed-retry", scope: "inputs" as const, path: "src/app.ts", startLine: 3, endLine: 4, content: "export const broken = true", revision: "v1", unsaved: false };
    const rawText = "修复这个文件中的问题";
    const originalText = promptWithReferences(rawText, [reference]);
    const skills = [{ capabilityId: "skill-review", releaseVersion: "2.1.0", name: "Release review" }];
    const initial = failedTurnDetail("chat-failed-retry", "message-failed", originalText, skills);
    const retried = { ...initial, turns: [...initial.turns, { ...initial.turns[0]!, id: "turn-retried" }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(initial);
    vi.mocked(rpc.sendChatMessage)
      .mockRejectedValueOnce(new Error("temporary failure"))
      .mockResolvedValueOnce(retried)
      .mockResolvedValue(failedTurnDetail("chat-failed-retry", "message-failed", originalText, skills));

    renderPage("/w/platform-engineering/chat?conversation=chat-failed-retry");
    await user.click(await screen.findByRole("button", { name: "重试" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1));
    const first = vi.mocked(rpc.sendChatMessage).mock.calls[0]!;
    expect(first.slice(0, 9)).toEqual(["platform-engineering", originalText, "chat-failed-retry", expect.any(String), undefined, "smart_approval", "agent_session", skills.map(({ capabilityId, releaseVersion }) => ({ capabilityId, releaseVersion })), undefined]);

    expect(first[10]).toBe("turn-failed");
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("");
    await user.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1]![3]).toBe(first[3]);

    await user.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(3));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[2]![3]).not.toBe(first[3]);
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[2]![10]).toBe("turn-retried");
    expect(screen.getAllByText(rawText)).toHaveLength(1);
  });

  it("重试遭遇 chat.conflict 时刷新会话快照，不重放过期 retryTurnId", async () => {
    const user = userEvent.setup();
    const initial = failedTurnDetail("chat-conflict-retry", "message-failed", "本地构建", []);
    const refreshed = {
      ...initial,
      turns: [
        initial.turns[0]!,
        { ...initial.turns[0]!, id: "turn-retry-latest", retrySourceTurnId: "turn-failed", createdAt: "2026-09-10T00:01:00Z", updatedAt: "2026-09-10T00:01:00Z" },
      ],
    };
    const succeeded = {
      ...refreshed,
      turns: [
        ...refreshed.turns,
        { ...refreshed.turns[1]!, id: "turn-retry-2", retrySourceTurnId: "turn-retry-latest", status: "queued" as const, failureCode: undefined },
      ],
    };
    vi.mocked(rpc.getChatConversation)
      .mockResolvedValueOnce(initial)
      .mockResolvedValue(refreshed);
    vi.mocked(rpc.sendChatMessage)
      .mockRejectedValueOnce(new HTTPClientError(409, "chat.conflict", "The Chat resource changed; refresh and retry."))
      .mockResolvedValueOnce(succeeded);

    renderPage("/w/platform-engineering/chat?conversation=chat-conflict-retry");
    await user.click(await screen.findByRole("button", { name: "重试" }));

    expect(await screen.findByText("操作与当前状态冲突，请刷新后核对。")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "重新发送" })).toBeNull();
    await waitFor(() => expect(rpc.getChatConversation).toHaveBeenCalledTimes(2));

    const firstKey = vi.mocked(rpc.sendChatMessage).mock.calls[0]![3];
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0]![10]).toBe("turn-failed");

    await user.click(await screen.findByRole("button", { name: "重试" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1]![3]).not.toBe(firstKey);
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1]![10]).toBe("turn-retry-latest");
  });

  it("清理上下文后不再提供旧失败消息的执行重试", async () => {
    const original = failedTurnDetail("chat-clean-failed", "message-failed", "旧失败消息", []);
    const detail = { ...original, conversation: { ...original.conversation, contextStartAt: "2026-09-11T00:00:00Z" } };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    renderPage("/w/platform-engineering/chat?conversation=chat-clean-failed");
    await screen.findByText("旧失败消息");
    expect(screen.queryByRole("button", { name: "重试" })).toBeNull();
  });

  it("编辑失败轮次会解析文件和 Skill 回填 Composer、聚焦并按普通发送", async () => {
    const user = userEvent.setup();
    const reference = { workspaceId: "platform-engineering", conversationId: "chat-failed-edit", scope: "inputs" as const, path: "src/app.ts", startLine: 3, endLine: 4, content: "export const broken = true", revision: "v1", unsaved: false };
    const rawText = "修复这个文件中的问题";
    const originalText = promptWithReferences(rawText, [reference]);
    const skills = [{ capabilityId: "skill-review", releaseVersion: "2.1.0", name: "Release review" }];
    vi.mocked(rpc.listCapabilities).mockResolvedValue([{ id: "skill-review", scope: "workspace_private", workspaceId: "platform-engineering", kind: "skill", name: "release-review", displayName: "Release review", owner: "member", releases: [{ version: "2.1.0", sha256: "a", manifestSha256: "b", size: 1, publishedAt: "2026-09-10T00:00:00Z", manifest: { apiVersion: "v1", kind: "skill", name: "release-review", owner: "member", version: "2.1.0", raw: "name: release-review" } }], tags: {}, tagRevision: 1 }]);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(failedTurnDetail("chat-failed-edit", "message-failed", originalText, skills));

    renderPage("/w/platform-engineering/chat?conversation=chat-failed-edit");
    await user.click(await screen.findByRole("button", { name: "编辑后重新发送" }));
    const composer = screen.getByRole("textbox", { name: "描述要完成的工作" }) as HTMLTextAreaElement;
    expect(readInputText(composer)).toBe(`${rawText} Release review`);
    expect(document.activeElement).toBe(composer);
    expect(screen.getByText("src/app.ts:3–4")).toBeTruthy();
    expect(within(composer).getByText("Release review")).toBeTruthy();

    const editedText = "修复这个文件中的问题，并补充测试";
    await clearInput(user, composer);
    await user.type(composer, editedText);
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1));
    const call = vi.mocked(rpc.sendChatMessage).mock.calls[0]!;
    expect(call[1]).toBe(promptWithReferences(editedText, [reference]));
    expect(call[3]).toEqual(expect.any(String));
    expect(call[10]).toBeUndefined();
    expect(call[11]).toBe("codex");
    expect(call[7]).toBeUndefined();
  });

  it("重试保留已有草稿，编辑不覆盖草稿，发送中阻止重复重试", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(failedTurnDetail("chat-draft", "message-failed", "失败消息", []));
    vi.mocked(rpc.sendChatMessage).mockImplementationOnce(() => new Promise(() => {}));
    renderPage("/w/platform-engineering/chat?conversation=chat-draft");
    const edit = await screen.findByRole("button", { name: "编辑后重新发送" });
    const composer = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "保留我的新草稿");
    expect(edit).toHaveProperty("disabled", true);
    await user.click(edit);
    expect(readInputText(composer)).toBe("保留我的新草稿");
    const retry = screen.getByRole("button", { name: "重试" });
    await user.click(retry);
    expect(retry).toHaveProperty("disabled", true);
    expect(screen.getAllByText("失败消息")).toHaveLength(1);
    await user.click(retry);
    expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1);
    expect(readInputText(composer)).toBe("保留我的新草稿");
  });

  it("较早失败轮次或仍有活动轮次时不显示失败重试入口", async () => {
    const oldFailure = failedTurnDetail("chat-old-failure", "message-old", "较早失败消息", []);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ ...oldFailure, turns: [...oldFailure.turns!, { ...oldFailure.turns![0], id: "turn-current", messageId: "message-current", status: "succeeded" as const }], messages: [...oldFailure.messages, { id: "message-current", conversationId: "chat-old-failure", role: "user" as const, text: "后续成功消息", createdAt: "2026-09-10T00:01:00Z" }] });
    renderPage("/w/platform-engineering/chat?conversation=chat-old-failure");
    await screen.findByText("后续成功消息");
    expect(screen.queryByRole("button", { name: "重试" })).toBeNull();
    expect(screen.queryByRole("button", { name: "编辑后重新发送" })).toBeNull();
    cleanup();

    const activeFailure = failedTurnDetail("chat-active", "message-failed", "失败但仍有运行", []);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ ...activeFailure, turns: [{ ...activeFailure.turns![0], id: "turn-running", status: "running" as const }, activeFailure.turns![0]!] });
    renderPage("/w/platform-engineering/chat?conversation=chat-active");
    await screen.findByText(/runtime_failed/);
    expect(screen.queryByRole("button", { name: "重试" })).toBeNull();
    expect(screen.queryByRole("button", { name: "编辑后重新发送" })).toBeNull();
  });

  it("将协作系统回执显示为成员汇报，并与主 Agent 下一轮 ACP 共存", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "chat-collaboration-receipt", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "协作续跑", createdAt: "2026-09-13T00:00:00Z", updatedAt: "2026-09-13T00:00:02Z" },
      messages: [
        { id: "message-user", conversationId: "chat-collaboration-receipt", turnId: "turn-source", role: "user", text: "并行检查实现", createdAt: "2026-09-13T00:00:00Z", deliveredAt: "2026-09-13T00:00:00Z" },
        { id: "message-source-answer", conversationId: "chat-collaboration-receipt", turnId: "turn-source", role: "assistant", text: "主 Agent 原始持久回复", createdAt: "2026-09-13T00:00:00Z" },
        { id: "message-receipt", conversationId: "chat-collaboration-receipt", turnId: "turn-continuation", role: "system", action: "collaboration_receipt", text: "代码审查成员 @主 Agent：已完成\n\n发现一处竞态", createdAt: "2026-09-13T00:00:01Z", deliveredAt: "2026-09-13T00:00:01Z" },
        { id: "message-continuation", conversationId: "chat-collaboration-receipt", turnId: "turn-continuation", role: "assistant", text: "主 Agent 持久回复", createdAt: "2026-09-13T00:00:02Z", deliveredAt: "2026-09-13T00:00:02Z" },
      ],
      turns: [
        { id: "turn-source", conversationId: "chat-collaboration-receipt", workspaceId: "platform-engineering", userId: "member", messageId: "message-user", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "succeeded", revision: 1, nextEventSequence: 2, createdAt: "2026-09-13T00:00:00Z", updatedAt: "2026-09-13T00:00:00Z" },
        { id: "turn-continuation", conversationId: "chat-collaboration-receipt", workspaceId: "platform-engineering", userId: "member", messageId: "message-receipt", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "c", status: "succeeded", revision: 1, nextEventSequence: 2, createdAt: "2026-09-13T00:00:01Z", updatedAt: "2026-09-13T00:00:02Z" },
      ],
      events: [{ cursor: 1, turnId: "turn-continuation", sequence: 1, type: "agent.acp", data: { kind: "message", text: "主 Agent 正在核对成员结果" }, occurredAt: "2026-09-13T00:00:02Z" }],
    });

    renderPage("/w/platform-engineering/chat?conversation=chat-collaboration-receipt");

    const report = await screen.findByRole("article", { name: "协作成员汇报" });
    expect(report.getAttribute("data-chat-layout")).toBe("slack");
    expect(report.querySelector('[data-slot="chat-reply-avatar"]')?.children.length).toBeGreaterThan(0);
    expect(report.querySelector('[data-slot="chat-reply-content"]')?.textContent).toContain("发现一处竞态");
    expect(report.querySelector("header time")).toBeTruthy();
    expect(within(report).getByText("成员汇报")).toBeTruthy();
    expect(within(report).getByText(/发现一处竞态/)).toBeTruthy();
    expect(within(report).queryByText("Agent Bot")).toBeNull();
    expect(within(report).queryByLabelText("Agent 已完成回复")).toBeNull();
    expect(within(report).getByRole("button", { name: "复制 Markdown" })).toBeTruthy();
    expect(within(report).queryByRole("button", { name: "重试" })).toBeNull();
    expect((await screen.findByText("主 Agent 正在核对成员结果")).closest("[data-chat-message-id]")?.getAttribute("data-chat-message-id")).toBe("acp:turn-continuation");
    expect(screen.queryByText("主 Agent 持久回复")).toBeNull();
    expect(screen.getAllByText("SkyBot").length).toBeGreaterThan(0);
    expect(document.querySelector("[data-chat-message-id=message-receipt]")?.classList.contains("items-end")).toBe(false);
  });

  it("将规划模式冻结到新 Agent Turn，并以单一 ACP 锚点承载流式正文", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "chat-acp-anchor", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "ACP", createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:01Z" },
      messages: [{ id: "message-user", conversationId: "chat-acp-anchor", role: "user", text: "检查锚点", createdAt: "2026-09-12T00:00:00Z" }, { id: "message-final", conversationId: "chat-acp-anchor", turnId: "turn-acp", role: "assistant", text: "最终持久正文", createdAt: "2026-09-12T00:00:01Z" }],
      turns: [{ id: "turn-acp", conversationId: "chat-acp-anchor", workspaceId: "platform-engineering", userId: "member", messageId: "message-user", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "succeeded", revision: 1, nextEventSequence: 3, createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:01Z" }],
      events: [{ cursor: 1, turnId: "turn-acp", sequence: 1, type: "agent.acp", data: { kind: "message", text: "流式正文" }, occurredAt: "2026-09-12T00:00:01Z" }],
    });
    renderPage("/w/platform-engineering/chat?conversation=chat-acp-anchor&message=message-final");
    expect((await screen.findByText("流式正文")).closest("[data-chat-message-id]")?.getAttribute("data-chat-message-id")).toBe("acp:turn-acp");
    expect(screen.queryByText("最终持久正文")).toBeNull();
    await screen.findByText("已定位到来源消息");
    const sourceAnchor = document.querySelector('[data-chat-message-id="acp:turn-acp"]');
    expect(sourceAnchor?.getAttribute("aria-current")).toBe("location");
    await waitFor(() => expect(document.activeElement).toBe(sourceAnchor));
    expect(screen.getByRole("slider", { name: "会话消息导航" }).getAttribute("aria-valuemax")).toBe("1");
    const composer = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.click(within(sourceAnchor as HTMLElement).getByRole("button", { name: "引用消息" }));
    const pendingReference = document.querySelector('[data-slot="pending-message-reference"]') as HTMLElement;
    expect(pendingReference.textContent).toContain("最终持久正文");
    const locateReference = within(pendingReference).getByRole("button", { name: "定位来源消息" });
    expect(locateReference.hasAttribute("disabled")).toBe(false);
    await user.click(locateReference);
    expect(sourceAnchor?.getAttribute("aria-current")).toBe("location");
    await user.click(screen.getByRole("button", { name: "原生工作模式：默认模式" }));
    await user.click(screen.getByText("规划"));
    await user.type(composer, "先规划");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalled());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls.at(-1)?.[12]).toBe("plan");
    expect(vi.mocked(rpc.sendChatMessage).mock.calls.at(-1)?.[20]).toBe("message-final");
  });

  it("在首个 ACP 正文前仍显示权限卡，但不把工具或权限加入消息导航", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "chat-acp-permission", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "ACP permission", createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:01Z" },
      messages: [{ id: "message-user", conversationId: "chat-acp-permission", role: "user", text: "请先确认", createdAt: "2026-09-12T00:00:00Z" }],
      turns: [{ id: "turn-acp-permission", conversationId: "chat-acp-permission", workspaceId: "platform-engineering", userId: "member", messageId: "message-user", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "running", revision: 1, nextEventSequence: 2, createdAt: "2026-09-12T00:00:00Z", updatedAt: "2026-09-12T00:00:01Z" }],
      events: [{ cursor: 1, turnId: "turn-acp-permission", sequence: 1, type: "agent.acp", data: { kind: "permission", permission: { id: "permission-first", title: "允许读取？", options: [{ id: "allow-once", name: "允许一次", kind: "allow_once" }] } }, occurredAt: "2026-09-12T00:00:01Z" }],
    });
    renderPage("/w/platform-engineering/chat?conversation=chat-acp-permission");
    expect((await screen.findByRole("button", { name: "允许一次" }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.getByLabelText("Agent 实时执行").getAttribute("data-chat-message-id")).toBe("acp:turn-acp-permission");
    expect(screen.queryByRole("slider", { name: "会话消息导航" })).toBeNull();
    expect(screen.queryByLabelText("Agent 正在思考")).toBeNull();
  });

  it("正式分段内容在各自回复内有序展示，刷新不重放或重复", async () => {
    const stamp = "2026-11-13T00:00:00Z";
    const card = (text: string) => ({ schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "summary", props: { title: "分段结果", text } }] } });
    const user = { id: "segmented-user", conversationId: "segmented-chat", role: "user" as const, text: "生成两段结果", createdAt: stamp };
    const replies = ["一", "二"].map((part, index) => ({ id: `segment-${index + 1}`, conversationId: "segmented-chat", turnId: "segmented-turn", role: "assistant" as const, action: "main_input_reply" as const, text: "旧正文", nativeSequence: index * 4 + 3, createdAt: stamp, contentRevision: index + 1, content: [{ type: "text" as const, text: `第${part}段解释` }, { type: "ui" as const, id: `card-${index}`, format: "fusion.ui/1", candidate: card(`第${part}段卡片`) }] }));
    const snapshot = { conversation: { id: "segmented-chat", userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, title: "分段卡片", createdAt: stamp, updatedAt: stamp }, messages: [user, ...replies], turns: [{ id: "segmented-turn", conversationId: "segmented-chat", workspaceId: "platform-engineering", userId: "member", messageId: user.id, status: "succeeded" as const, createdAt: stamp, updatedAt: stamp } as ChatConversationTurn], events: [{ cursor: 1, sequence: 1, turnId: "segmented-turn", type: "agent.acp" as const, occurredAt: stamp, data: { kind: "tool", toolId: "raw", status: "completed", data: { uiArtifact: card("旧工具卡") } } }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(snapshot);
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=segmented-chat");
    expect(await screen.findAllByTestId("generative-ui-artifact")).toHaveLength(2);
    for (const [index, part] of ["一", "二"].entries()) {
      const result = screen.getByText(`第${part}段卡片`);
      expect(result.closest("[data-chat-message-id]")?.getAttribute("data-chat-message-id")).toBe(`segment-${index + 1}`);
      expect(result.closest('[data-slot="chat-reply-content"]')).toBeTruthy();
      expect(screen.getAllByText(`第${part}段解释`)).toHaveLength(1);
    }
    expect(screen.queryByText("旧工具卡")).toBeNull();
    expect(screen.queryByText("旧正文")).toBeNull();
    view.unmount();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=segmented-chat");
    expect(await screen.findAllByTestId("generative-ui-artifact")).toHaveLength(2);
  });

  it("内部协调只展示公开消息内容，不从私有过程工具提取卡片", async () => {
    const stamp = "2026-11-13T00:00:00Z";
    const card = (text: string) => ({ schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "summary", props: { title: "产物", text } }] } });
    const detail = { conversation: { id: "internal-ui", userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, title: "公开卡片", createdAt: stamp, updatedAt: stamp }, messages: [{ id: "coordination", conversationId: "internal-ui", role: "system" as const, action: "project_thread_coordination" as const, text: "隐藏协调", createdAt: stamp }, { id: "public-message", conversationId: "internal-ui", turnId: "internal-turn", role: "user" as const, action: "main_input" as const, text: "公开请求", mainInput: { id: "public-input", messageId: "public-message", turnId: "internal-turn", state: "delivered" as const, createdAt: stamp, updatedAt: stamp }, createdAt: stamp }, { id: "public-result", conversationId: "internal-ui", turnId: "internal-turn", role: "assistant" as const, action: "main_input_reply" as const, inputId: "public-input", nativeSequence: 5, text: "公开结果", createdAt: stamp, content: [{ type: "text" as const, text: "公开结果" }, { type: "ui" as const, id: "public-card", format: "fusion.ui/1", candidate: card("公开可视化") }] }], turns: [{ id: "internal-turn", conversationId: "internal-ui", workspaceId: "platform-engineering", userId: "member", messageId: "coordination", status: "running" as const, createdAt: stamp, updatedAt: stamp } as ChatConversationTurn], events: [{ cursor: 1, sequence: 1, turnId: "internal-turn", type: "agent.acp" as const, occurredAt: stamp, data: { kind: "tool", toolId: "private", status: "completed", data: { uiArtifact: card("内部私有卡片") } } }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=internal-ui");
    expect((await screen.findByText("公开可视化")).closest("[data-chat-message-id]")?.getAttribute("data-chat-message-id")).toBe("public-result");
    expect(screen.queryByText("内部私有卡片")).toBeNull();
    expect(screen.queryByText("隐藏协调")).toBeNull();
    vi.mocked(rpc.getChatConversation).mockRejectedValueOnce(new ApiClientError(403, "forbidden", "forbidden", null));
    await act(async () => { await view.client.refetchQueries({ queryKey: ["chat", "platform-engineering", "internal-ui"] }); });
    await waitFor(() => expect(screen.queryByTestId("generative-ui-artifact")).toBeNull());
  });

  it("成员结果的正式消息只显示一张卡，工具过程不重复", async () => {
    const stamp = "2026-11-13T00:00:00Z";
    const candidate = { schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "summary", props: { title: "成员产物", text: "成员可视化正文" } }] } };
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "member-ui", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "成员卡片", createdAt: stamp, updatedAt: stamp }, messages: [{ id: "member-request", conversationId: "member-ui", role: "user", text: "请员工生成卡片", createdAt: stamp }, { id: "member-result", conversationId: "member-ui", turnId: "member-turn", role: "assistant", action: "role_agent_result", sender: { kind: "role_agent", agentAssetId: "drawing-agent", sessionId: "member-session", displayName: "绘图员工" }, text: "成员结果解释", content: [{ type: "text", text: "成员结果解释" }, { type: "ui", id: "member-card", format: "fusion.ui/1", candidate }], createdAt: stamp }], turns: [{ id: "member-turn", conversationId: "member-ui", workspaceId: "platform-engineering", userId: "member", messageId: "member-request", status: "succeeded", createdAt: stamp, updatedAt: stamp } as ChatConversationTurn], events: [{ cursor: 1, sequence: 1, turnId: "member-turn", type: "agent.acp", occurredAt: stamp, data: { kind: "tool", toolId: "member-card", title: "展示成员卡片", status: "completed", data: { content: "工具原文", uiArtifact: candidate } } }] });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=member-ui");
    const card = await screen.findByTestId("generative-ui-artifact");
    expect(card.closest("[data-chat-message-id]")?.getAttribute("data-chat-message-id")).toBe("member-result");
    expect(card.closest('[data-slot="chat-reply-content"]')).toBeTruthy();
    const process = document.querySelector('[data-chat-message-id="acp:member-turn"]') as HTMLElement;
    await userEvent.click(within(process).getByRole("button", { name: /绘图员工/ }));
    expect(screen.getAllByTestId("generative-ui-artifact")).toEqual([card]);
  });

  it("message.updated 实时携带 UI-only 正式消息，重复事件只呈现一次并支持历史回放", async () => {
    const stamp = "2026-11-13T00:00:00Z";
    const candidate = { schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "summary", props: { title: "结果", text: "实时卡片" } }] } };
    const base = { conversation: { id: "agent-ui", userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, title: "实时", createdAt: stamp, updatedAt: stamp }, messages: [{ id: "request", conversationId: "agent-ui", role: "user" as const, text: "请求", createdAt: stamp }], turns: [{ id: "turn-ui", conversationId: "agent-ui", workspaceId: "platform-engineering", userId: "member", messageId: "request", status: "running" as const, createdAt: stamp, updatedAt: stamp } as ChatConversationTurn], events: [] as ChatConversationEvent[] };
    const message = { id: "answer", conversationId: "agent-ui", turnId: "turn-ui", role: "assistant" as const, contentRevision: 2, content: [{ type: "ui" as const, id: "card", format: "fusion.ui/1", candidate }], createdAt: stamp };
    const update: ChatConversationEvent = { cursor: 2, sequence: 2, turnId: "turn-ui", type: "message.updated", occurredAt: stamp, data: { message } };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(base);
    let receive: ((event: ChatConversationEvent) => void) | undefined;
    vi.mocked(rpc.subscribeToChat).mockImplementation((_w, _c, _cursor, onEvent) => { receive = onEvent; return () => {}; });
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=agent-ui");
    await screen.findByText("请求");
    await waitFor(() => expect(receive).toBeDefined());
    await act(async () => { receive?.(update); receive?.(update); });
    const card = await screen.findByTestId("generative-ui-artifact");
    expect(card.closest("[data-chat-message-id]")?.getAttribute("data-chat-message-id")).toBe("answer");
    expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
    view.unmount();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ ...base, messages: [...base.messages, { ...message, text: "" }] });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=agent-ui");
    expect(await screen.findByText("实时卡片")).toBeTruthy();
  });

  it("正式消息显式空内容不回退旧文本，而缺失内容仍兼容旧消息", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "empty-content", userId: "member", workspaceId: "platform-engineering", type: "assistant_chat", title: "空正文", createdAt: "", updatedAt: "" }, messages: [{ id: "empty", conversationId: "empty-content", role: "assistant", text: "不可回退", content: [], createdAt: "" }, { id: "legacy", conversationId: "empty-content", role: "assistant", text: "历史正文", createdAt: "" }], turns: [], events: [] });
    renderPage("/w/platform-engineering/chat?conversation=empty-content");
    expect(await screen.findByText("历史正文")).toBeTruthy();
    expect(screen.queryByText("不可回退")).toBeNull();
  });

  it("助手成功事件可立即展示正式消息，迟到的旧快照不能让正文消失", async () => {
    const candidate = { schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "s", props: { title: "结果", text: "助手成功卡片" } }] } };
    const base = { conversation: { id: "assistant-success", userId: "member", workspaceId: "platform-engineering", type: "assistant_chat" as const, title: "助手", createdAt: "", updatedAt: "" }, messages: [{ id: "request", conversationId: "assistant-success", role: "user" as const, text: "请求", createdAt: "" }], turns: [{ id: "turn", conversationId: "assistant-success", workspaceId: "platform-engineering", userId: "member", messageId: "request", status: "running" as const, createdAt: "", updatedAt: "" } as ChatConversationTurn], events: [] as ChatConversationEvent[] };
    const message = { id: "reply", conversationId: "assistant-success", turnId: "turn", role: "assistant" as const, contentRevision: 1, content: [{ type: "ui" as const, id: "ui", format: "fusion.ui/1", candidate }], createdAt: "" };
    let receive: ((event: ChatConversationEvent) => void) | undefined;
    vi.mocked(rpc.getChatConversation).mockResolvedValue(base);
    vi.mocked(rpc.subscribeToChat).mockImplementation((_w, _c, _cursor, onEvent) => { receive = onEvent; return () => {}; });
    renderPage("/w/platform-engineering/chat?conversation=assistant-success");
    await screen.findByText("请求");
    await waitFor(() => expect(receive).toBeDefined());
    await act(async () => { receive?.({ cursor: 2, sequence: 2, type: "turn.succeeded", turnId: "turn", data: { message }, occurredAt: "" }); });
    expect(await screen.findByText("助手成功卡片")).toBeTruthy();
    expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
  });

  it("主助手切换 workspace 和会话时不保留上一个范围的正式 UI", async () => {
    const candidate = { schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "s", props: { title: "结果", text: "范围专属卡" } }] } };
    const detail = { conversation: { id: "scope-a", userId: "member", workspaceId: "platform-engineering", type: "assistant_chat" as const, title: "助手", createdAt: "", updatedAt: "" }, messages: [{ id: "answer", conversationId: "scope-a", turnId: "turn", role: "assistant" as const, text: "首个范围", createdAt: "", content: [{ type: "text" as const, text: "首个范围" }, { type: "ui" as const, id: "call", format: "fusion.ui/1", candidate }] }], turns: [{ id: "turn", status: "succeeded" as const } as ChatConversationTurn], events: [] as ChatConversationEvent[] };
    vi.mocked(rpc.getChatConversation).mockImplementation(async (workspace, id) => id === "scope-a" ? detail : { ...detail, conversation: { ...detail.conversation, id, workspaceId: workspace }, messages: [{ ...detail.messages[0], id: "other-answer", conversationId: id, text: "第二范围", content: [{ type: "text" as const, text: "第二范围" }] }] });
    function RouteWithNavigation() { const navigate = useNavigate(); return <><button onClick={() => navigate("/w/other-workspace/chat?conversation=scope-b")}>切换范围</button><WorkspaceChatPage /></>; }
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/chat?conversation=scope-a"]}><Routes><Route path="/w/:workspaceId/chat" element={<RouteWithNavigation />} /></Routes></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("范围专属卡")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "切换范围" }));
    await screen.findByText("第二范围");
    await waitFor(() => expect(screen.queryByText("范围专属卡")).toBeNull());
  });

  it("projects durable Agent events into the conversation without waiting for polling", async () => {
    const queued = { conversation: { id: "chat-live", userId: "member", workspaceId: "platform-engineering", title: "实时 Agent", createdAt: "2026-08-22T00:00:00Z", updatedAt: "2026-08-22T00:00:00Z" }, messages: [{ id: "message-user", conversationId: "chat-live", role: "user" as const, text: "查询状态", createdAt: "2026-08-22T00:00:00Z" }], turns: [{ id: "turn-live", conversationId: "chat-live", workspaceId: "platform-engineering", userId: "member", messageId: "message-user", personalMemorySnapshotId: "snapshot-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64), status: "queued" as const, revision: 1, nextEventSequence: 1, createdAt: "2026-08-22T00:00:00Z", updatedAt: "2026-08-22T00:00:00Z" }], events: [{ cursor: 7, turnId: "turn-live", sequence: 1, type: "turn.accepted" as const, data: {}, occurredAt: "2026-08-22T00:00:00Z" }] };
    const completed = { ...queued, messages: [...queued.messages, { id: "message-assistant", conversationId: "chat-live", role: "assistant" as const, text: "这是实时结果。", createdAt: "2026-08-22T00:00:01Z" }], turns: [{ ...queued.turns[0], status: "succeeded" as const, revision: 3, nextEventSequence: 3 }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValueOnce(queued).mockResolvedValue(completed);
    let receive: ((event: ChatConversationEvent) => void) | undefined;
    const subscribeToChat = (rpc as unknown as { subscribeToChat: ReturnType<typeof vi.fn> }).subscribeToChat;
    subscribeToChat.mockImplementation((_workspace: string, _conversation: string, _cursor: number, onEvent: (event: ChatConversationEvent) => void) => { receive = onEvent; return () => {}; });
    renderPage("/w/platform-engineering/chat?conversation=chat-live");
    expect(await screen.findByText("查询状态")).toBeTruthy();
    expect(screen.getByRole("button", { name: "停止" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "停止" }).getAttribute("title")).toContain("等待执行");
    await waitFor(() => expect(subscribeToChat).toHaveBeenCalledWith("platform-engineering", "chat-live", 7, expect.any(Function), expect.any(Function), expect.any(Function)));
    await act(async () => { receive?.({ cursor: 8, turnId: "turn-live", sequence: 2, type: "turn.succeeded", data: { status: "succeeded" }, occurredAt: "2026-08-22T00:00:01Z" }); });
    expect(await screen.findByText("这是实时结果。")).toBeTruthy();
		expect(screen.getByRole("img", { name: "Agent 已完成回复" }).closest("[data-animation]")?.getAttribute("data-animation")).toBe("happy");
	});

  it("首次进入空平台保留无会话URL，不预先创建或选择会话", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [], total: 0 });
    render(<QueryClientProvider client={client}><WorkspaceChatDraftProvider><MemoryRouter initialEntries={["/w/platform-engineering/chat"]}><Routes>
      <Route path="/w/:workspaceId/chat" element={<QuickChatWithNavigation />} />
    </Routes></MemoryRouter></WorkspaceChatDraftProvider></QueryClientProvider>);
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(screen.getByTestId("location").textContent).toBe("/w/platform-engineering/chat");
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.getChatConversation).not.toHaveBeenCalled();
    expect(preparationApi.getChatConversationPreparation).not.toHaveBeenCalled();
    expect(rpc.listSessionRepositories).not.toHaveBeenCalled();
  });

  it.each(["agent", "assistant"])("失效 %s 会话自动返回新会话，停止轮询且不创建会话", async (mode) => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"] });
    vi.mocked(rpc.getChatConversation).mockRejectedValue(new HTTPClientError(404, "chat.not_found", "Not found"));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    function Back() { const navigate = useNavigate(); return <button onClick={() => navigate(-1)}>浏览器返回</button>; }
    render(<QueryClientProvider client={client}><WorkspaceChatDraftProvider><MemoryRouter initialEntries={["/before-chat", `/w/platform-engineering/chat?mode=${mode}&conversation=chat-prepared-missing&files=session&message=missing`]} initialIndex={1}><Routes>
      <Route path="/before-chat" element={<h1>聊天前的页面</h1>} />
      <Route path="/w/:workspaceId/chat" element={<><WorkspaceChatPage /><LocationProbe /><Back /></>} />
    </Routes></MemoryRouter></WorkspaceChatDraftProvider></QueryClientProvider>);
    await act(async () => { await vi.advanceTimersByTimeAsync(100); });
    expect(screen.getByTestId("location").textContent).toBe(`/w/platform-engineering/chat?mode=${mode}`);
    expect(screen.getByRole("textbox", { name: mode === "agent" ? "描述要完成的工作" : "询问助手" })).toBeTruthy();
    expect(screen.queryByText("会话不存在")).toBeNull();
    expect(preparationApi.getChatConversationPreparation).not.toHaveBeenCalled();
    expect(rpc.listSessionRepositories).not.toHaveBeenCalled();
    expect(rpc.getRoleAgentState).not.toHaveBeenCalled();
    expect(rpc.listChatQuestions).not.toHaveBeenCalled();
    await act(async () => { await vi.advanceTimersByTimeAsync(16_000); });
    expect(rpc.getChatConversation).toHaveBeenCalledTimes(1);
    expect(rpc.listSessionRepositories).not.toHaveBeenCalled();
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    vi.useRealTimers();
    await userEvent.setup().click(screen.getByRole("button", { name: "浏览器返回" }));
    expect(await screen.findByRole("heading", { name: "聊天前的页面" })).toBeTruthy();
  });

  it("会话无权限时保留原链接与重试入口", async () => {
    vi.mocked(rpc.getChatConversation).mockRejectedValue(new HTTPClientError(403, "chat.forbidden", "Forbidden"));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&conversation=chat-forbidden"]}><Routes>
      <Route path="/w/:workspaceId/chat" element={<><WorkspaceChatPage /><LocationProbe /></>} />
    </Routes></MemoryRouter></QueryClientProvider>);
    await screen.findByRole("button", { name: "重新载入" });
    expect(screen.getByTestId("location").textContent).toBe("/w/platform-engineering/chat?mode=agent&conversation=chat-forbidden");
    expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
  });

  it("读取会话完成前不查询准备状态和仓库，确认后再加载", async () => {
    let resolve!: (detail: ChatConversationDetail) => void;
    vi.mocked(rpc.getChatConversation).mockImplementation(() => new Promise(done => { resolve = done; }));
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-confirming");
    await screen.findByText("正在载入会话");
    expect(preparationApi.getChatConversationPreparation).not.toHaveBeenCalled();
    expect(rpc.listSessionRepositories).not.toHaveBeenCalled();
    await act(async () => resolve({ conversation: { id: "chat-confirming", workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "pi", title: "已确认会话", createdAt: "", updatedAt: "" }, messages: [] }));
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    expect(preparationApi.getChatConversationPreparation).toHaveBeenCalled();
    expect(rpc.listSessionRepositories).toHaveBeenCalled();
  });

  it("会话读取暂时失败仍能自动恢复，并保留手动重试入口", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"] });
    vi.mocked(rpc.getChatConversation).mockRejectedValue(new HTTPClientError(503, "service.unavailable", "Unavailable"));
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-recovering");
    await act(async () => { await vi.advanceTimersByTimeAsync(100); });
    expect(screen.getByRole("button", { name: "重新载入" })).toBeTruthy();
    expect(screen.queryByText("会话不存在")).toBeNull();
    expect(preparationApi.getChatConversationPreparation).not.toHaveBeenCalled();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-recovering", workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "pi", title: "已恢复", createdAt: "", updatedAt: "" }, messages: [] });
    await act(async () => { await vi.advanceTimersByTimeAsync(5_000); });
    vi.useRealTimers();
    expect(await screen.findByRole("textbox", { name: "描述要完成的工作" })).toBeTruthy();
    expect(rpc.getChatConversation).toHaveBeenCalledTimes(2);
  });

  it("健康 SSE 增量不再轮询，断线启用快照且恢复后停止", async () => {
    const detail = {
      conversation: { id: "chat-stream", type: "agent_session", workspaceId: "platform-engineering", userId: "member", title: "流式会话", createdAt: "2026-09-14T00:00:00Z", updatedAt: "2026-09-14T00:00:00Z" },
      messages: [{ id: "user", conversationId: "chat-stream", role: "user", text: "流式测试", createdAt: "2026-09-14T00:00:00Z" }],
      turns: [{ id: "turn-stream", status: "running", revision: 2 }], events: [],
    } as unknown as ChatConversationDetail;
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    let receive!: (event: ChatConversationEvent) => void;
    let connection!: (connected: boolean) => void;
    vi.mocked(rpc.subscribeToChat).mockImplementation((_w, _c, _cursor, onEvent, _error, onConnection) => {
      receive = onEvent;
      connection = onConnection!;
      return () => {};
    });
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-stream");
    await screen.findByText("流式测试");
    await waitFor(() => expect(connection).toBeDefined());
    // 只替换轮询用的定时器；页面的 requestAnimationFrame 动画不受影响，否则推进 17 秒虚拟时间会渲染上千帧。
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"] });
    try {
      await act(async () => {
        connection(true);
        receive({ cursor: 1, sequence: 1, turnId: "turn-stream", type: "plan.updated", data: { entries: [{ content: "事件直接更新计划", priority: "high", status: "in_progress" }] }, occurredAt: "2026-09-14T00:00:01Z" });
      });
      act(() => { vi.advanceTimersByTime(1); });
      expect(client.getQueryData<ChatConversationDetail>(["chat", "platform-engineering", "chat-stream"])?.events).toHaveLength(1);
      expect(screen.getByTitle("事件直接更新计划")).toBeTruthy();
      act(() => { vi.advanceTimersByTime(6_000); });
      expect(rpc.getChatConversation).toHaveBeenCalledTimes(1);
      await act(async () => { connection(false); });
      act(() => { vi.advanceTimersByTime(5_000); });
      expect(rpc.getChatConversation).toHaveBeenCalledTimes(2);
      expect(screen.getByTitle("事件直接更新计划")).toBeTruthy();
      await act(async () => { connection(true); });
      act(() => { vi.advanceTimersByTime(6_000); });
      expect(rpc.getChatConversation).toHaveBeenCalledTimes(2);
    } finally { vi.useRealTimers(); }
  });

  it("keeps an Ask User draft visible after a failed request and retries it with the same key", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "chat-question", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "补充信息", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" },
      messages: [{ id: "message-question", conversationId: "chat-question", role: "assistant", text: "请补充部署信息。", createdAt: "2026-09-09T00:00:00Z" }],
      turns: [{ id: "turn-question", conversationId: "chat-question", workspaceId: "platform-engineering", userId: "member", messageId: "message-question", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "succeeded", revision: 1, nextEventSequence: 2, createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:01Z" }],
      events: [{ cursor: 1, turnId: "turn-question", sequence: 1, type: "question.requested", data: { id: "question-1", message: "请选择部署方式", options: ["灰度发布"] }, occurredAt: "2026-09-09T00:00:01Z" }],
    });
    vi.mocked(rpc.sendChatMessage).mockRejectedValueOnce(new Error("temporary failure"));
    renderPage("/w/platform-engineering/chat?conversation=chat-question");
    await user.click(await screen.findByRole("button", { name: "灰度发布" }));
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect((await screen.findByRole("alert")).textContent).toContain("提交失败，草稿已保留，请重试。");
    expect(readInputText(screen.getByRole("textbox", { name: "你的回答" }))).toBe("灰度发布");
    const key = vi.mocked(rpc.sendChatMessage).mock.calls[0]?.[3];
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    await waitFor(() => expect(vi.mocked(rpc.sendChatMessage).mock.calls).toHaveLength(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1]?.[3]).toBe(key);
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1]?.[8]).toMatchObject({ turnId: "turn-question", questionId: "question-1", action: "accept", answer: "灰度发布" });
  });

  it("已回答问题留在同轮前后输出之间，后续轮次不会把它推到流末尾", async () => {
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const stamp = (second: number) => `2026-09-16T00:00:0${second}Z`;
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "question-timeline", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "顺序", createdAt: stamp(0), updatedAt: stamp(6) },
      messages: [{ id: "u1", conversationId: "question-timeline", role: "user", text: "第一轮目标", createdAt: stamp(0) }, { id: "u2", conversationId: "question-timeline", role: "user", text: "后续轮次目标", createdAt: stamp(5) }],
      turns: [{ id: "t1", messageId: "u1", status: "succeeded" }, { id: "t2", messageId: "u2", status: "succeeded" }] as import("../lib/types").ChatConversationTurn[],
      events: [
        { cursor: 1, turnId: "t1", sequence: 1, type: "agent.acp", data: { kind: "message", text: "提问前输出" }, occurredAt: stamp(1) },
        { cursor: 2, turnId: "t1", sequence: 2, type: "question.updated", data: { id: "q-position", revision: 1, state: "pending" }, occurredAt: stamp(2) },
        { cursor: 3, turnId: "t1", sequence: 3, type: "agent.acp", data: { kind: "message", text: "回答后继续输出" }, occurredAt: stamp(3) },
        { cursor: 4, turnId: "t1", sequence: 4, type: "question.updated", data: { id: "q-position", revision: 3, state: "answered" }, occurredAt: stamp(4) },
        { cursor: 5, turnId: "t2", sequence: 1, type: "agent.acp", data: { kind: "message", text: "下一轮输出" }, occurredAt: stamp(6) },
      ],
    });
    vi.mocked(rpc.listChatQuestions).mockResolvedValue([{ id: "q-position", userId: "member", workspaceId: "platform-engineering", conversationId: "question-timeline", turnId: "t1", message: "仓库路径在哪里", schema: { type: "object", properties: { repo: { type: "string" } } }, state: "answered", waitState: "returned", deliveryState: "accepted", revision: 3, createdAt: stamp(2), expiresAt: "", answers: { repo: "repo-a" } }]);
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=question-timeline");
    await screen.findByText("回答后继续输出");
    expect(screen.queryByText("提问前输出")).toBeNull();
    expect(screen.getAllByRole("region", { name: "Agent 结构化提问" })).toHaveLength(1);
    const reply = document.querySelector('[data-chat-message-id="acp:t1"]') as HTMLElement;
    fireEvent.click(within(reply).getByRole("button", { name: "执行详情" }));
    const detail = await screen.findByRole("complementary", { name: "执行详情" });
    const before = await within(detail).findByText("提问前输出");
    const question = within(detail).getByRole("button", { name: /问题 · 已回答/ });
    const after = within(detail).getByText("回答后继续输出");
    expect(before.compareDocumentPosition(question) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(question.compareDocumentPosition(after) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(detail).queryByText("下一轮输出")).toBeNull();
    expect(screen.getByText("下一轮输出")).toBeTruthy();
    fireEvent.click(within(detail).getByRole("button", { name: "关闭执行详情" }));
    expect(screen.getAllByRole("region", { name: "Agent 结构化提问" })).toHaveLength(1);
  });

  it("mode=assistant 下历史缺页时仍按创建时间把追问锚定在对应轮次位置并保留交互表单", async () => {
    const user = userEvent.setup();
    const stamp = (second: number) => `2026-11-22T12:00:${String(second).padStart(2, "0")}Z`;
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "assistant-missing-user", userId: "member", workspaceId: "platform-engineering", type: "assistant_chat", title: "缺页恢复", createdAt: stamp(0), updatedAt: stamp(8) },
      // 缺页：第 1 轮与第 3 轮用户消息不在当前页 messages 中，仅保留第 2 轮消息
      messages: [
        { id: "msg-u2", conversationId: "assistant-missing-user", role: "user", text: "后续轮次输入", createdAt: stamp(4) },
        { id: "msg-a2", conversationId: "assistant-missing-user", role: "assistant", text: "后续轮次助手回复", turnId: "t2", createdAt: stamp(5) },
      ],
      turns: [
        { id: "t1", conversationId: "assistant-missing-user", workspaceId: "platform-engineering", userId: "member", messageId: "msg-missing-u1", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "succeeded", revision: 1, nextEventSequence: 2, createdAt: stamp(1), updatedAt: stamp(2) },
        { id: "t2", conversationId: "assistant-missing-user", workspaceId: "platform-engineering", userId: "member", messageId: "msg-u2", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "succeeded", revision: 1, nextEventSequence: 1, createdAt: stamp(4), updatedAt: stamp(5) },
        { id: "t3", conversationId: "assistant-missing-user", workspaceId: "platform-engineering", userId: "member", messageId: "msg-missing-u3", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "succeeded", revision: 1, nextEventSequence: 2, createdAt: stamp(7), updatedAt: stamp(8) },
      ],
      events: [
        { cursor: 1, turnId: "t1", sequence: 1, type: "question.requested", occurredAt: stamp(2), data: { id: "q-missing-1", message: "早期缺页轮次问题" } },
        { cursor: 2, turnId: "t2", sequence: 1, type: "turn.accepted", occurredAt: stamp(4), data: { questionResponse: { turnId: "t1", questionId: "q-missing-1", action: "accept", answer: "早期回答" } } },
        { cursor: 3, turnId: "t3", sequence: 1, type: "question.requested", occurredAt: stamp(8), data: { id: "q-missing-3", message: "缺页轮次的待回答问题", options: ["选项一"] } },
      ],
    });
    renderPage("/w/platform-engineering/chat?mode=assistant&conversation=assistant-missing-user");
    const q1 = await screen.findByRole("button", { name: /问题 · 已回答/ });
    const u2 = await screen.findByText("后续轮次输入");
    const a2 = await screen.findByText("后续轮次助手回复");
    const q3 = await screen.findByText("缺页轮次的待回答问题");
    expect(q1.compareDocumentPosition(u2) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(u2.compareDocumentPosition(a2) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(a2.compareDocumentPosition(q3) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByRole("checkbox", { name: "选项一" })).toBeTruthy();
    await user.click(q1);
    expect(screen.getByText("早期缺页轮次问题")).toBeTruthy();
  });

  it("在运行中的 question.requested 与 question.updated 事件后刷新结构化问题", async () => {
    const detail = { conversation: { id: "chat-structured-live", userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, title: "实时提问", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" }, messages: [], turns: [{ id: "turn-live", conversationId: "chat-structured-live", workspaceId: "platform-engineering", userId: "member", messageId: "m", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "running" as const, revision: 1, nextEventSequence: 2, createdAt: "", updatedAt: "" }], events: [] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.listChatQuestions).mockResolvedValue([{ id: "q-live", userId: "member", workspaceId: "platform-engineering", conversationId: "chat-structured-live", turnId: "turn-live", message: "选择发布范围", schema: { type: "object", properties: { mode: { type: "string", enum: ["灰度"] } } }, state: "pending", waitState: "waiting", deliveryState: "pending", revision: 1, createdAt: "", expiresAt: "" }]);
    let receive!: (event: ChatConversationEvent) => void;
    vi.mocked(rpc.subscribeToChat).mockImplementation((_w, _c, _cursor, onEvent) => { receive = onEvent; return () => {}; });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-structured-live");
    expect(await screen.findByText("选择发布范围")).toBeTruthy();
    const calls = vi.mocked(rpc.listChatQuestions).mock.calls.length;
    await act(async () => { receive({ cursor: 1, turnId: "turn-live", sequence: 1, type: "question.updated", data: {}, occurredAt: "2026-09-09T00:00:01Z" }); });
    await waitFor(() => expect(vi.mocked(rpc.listChatQuestions).mock.calls.length).toBeGreaterThan(calls));
  });

  it("Skybot A2UI 按原问题提交，失败保留答案并以同一幂等身份重试", async () => {
    const user = userEvent.setup();
    const stamp = "2026-11-13T00:00:00Z";
    const detail: ChatConversationDetail = {
      conversation: { id: "a2ui-chat", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "选择实施方案", createdAt: stamp, updatedAt: stamp },
      messages: [{ id: "a2ui-user", conversationId: "a2ui-chat", role: "user", text: "比较方案并等待我确认", createdAt: stamp }],
      turns: [{ id: "a2ui-turn", conversationId: "a2ui-chat", workspaceId: "platform-engineering", userId: "member", messageId: "a2ui-user", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "running", revision: 1, nextEventSequence: 1, createdAt: stamp, updatedAt: stamp }],
      events: [],
    };
    const pendingQuestion = {
      id: "a2ui-decision", userId: "member", workspaceId: "platform-engineering", conversationId: "a2ui-chat", turnId: "a2ui-turn", message: "请选择本次实施方案", revision: 7,
      schema: { type: "object", required: ["plan"], properties: { plan: { type: "string", title: "实施方案", enum: ["基础版", "完整方案"] }, note: { type: "string", title: "补充说明" } } },
      state: "pending" as const, waitState: "waiting" as const, deliveryState: "pending" as const, createdAt: stamp, expiresAt: "",
    };
    let saved: typeof pendingQuestion | { state: "answered"; answers: Record<string, unknown>; revision: number } & Omit<typeof pendingQuestion, "state" | "revision"> = pendingQuestion;
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.listChatQuestions).mockImplementation(async () => [saved]);
    vi.mocked(rpc.respondChatQuestion).mockRejectedValueOnce(new Error("fixture unavailable")).mockImplementationOnce(async input => {
      saved = { ...pendingQuestion, state: "answered", revision: 8, answers: input.answers ?? {} };
    });
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=a2ui-chat", true);
    await waitFor(() => expect(view.container.querySelector('[data-slot="a2ui-question-surface"]')).not.toBeNull());
    await user.click(screen.getByRole("radio", { name: "完整方案" }));
    await user.click(screen.getByRole("button", { name: "补充 / 自定义" }));
    await user.type(screen.getByRole("textbox", { name: "补充说明" }), "保留已有草稿");
    expect(rpc.respondChatQuestion).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    await screen.findByText("提交失败，草稿已保留，请重试。");
    expect((screen.getByRole("textbox", { name: "补充说明" }) as HTMLTextAreaElement).value).toBe("保留已有草稿");
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    await screen.findByRole("button", { name: "问题 · 已回答" });
    const calls = vi.mocked(rpc.respondChatQuestion).mock.calls;
    expect(calls).toHaveLength(2);
    expect(calls[0]![0]).toEqual(calls[1]![0]);
    expect(calls[1]![0]).toMatchObject({ workspaceId: "platform-engineering", conversationId: "a2ui-chat", questionId: "a2ui-decision", expectedRevision: 7, action: "accept", answers: { plan: "完整方案", note: "保留已有草稿" } });
    expect(calls[1]![0].idempotencyKey).toBeTruthy();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("将当前执行计划挂载在 Composer dock 中，而非消息流", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "chat-plan-dock", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "计划停靠", createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:00Z" },
      messages: [{ id: "message-plan", conversationId: "chat-plan-dock", role: "assistant", text: "正在执行计划。", createdAt: "2026-09-11T00:00:00Z" }],
      turns: [{ id: "turn-plan", conversationId: "chat-plan-dock", workspaceId: "platform-engineering", userId: "member", messageId: "message-plan", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "running", revision: 1, nextEventSequence: 2, createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z" }],
      events: [{ cursor: 1, turnId: "turn-plan", sequence: 1, type: "plan.updated", data: { entries: [{ content: "定位根因", priority: "high", status: "in_progress" }] }, occurredAt: "2026-09-11T00:00:01Z" }],
    });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-plan-dock");
    const plan = await screen.findByLabelText("当前执行计划");
    expect(plan.closest('[data-slot="chat-composer-dock"]')).toBeTruthy();
    expect(plan.closest('[data-slot="chat-message-stream"]')).toBeNull();
  });

	it("lets the user edit and explicitly submit a deterministic development environment form", async () => {
		const user = userEvent.setup();
		vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", title: "创建开发机", createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:00Z" }, messages: [{ id: "message-1", conversationId: "chat-1", role: "assistant", text: "我已生成一个待确认表单。", createdAt: "2026-08-23T00:00:00Z" }], proposals: [{ id: "proposal-1", conversationId: "chat-1", turnId: "turn-1", workspaceId: "platform-engineering", userId: "member", kind: "development_environment.create", summary: "创建开发机", payload: { name: "frontend-lab" }, status: "pending", revision: 1, createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:00Z" }] });
		renderPage("/w/platform-engineering/chat?conversation=chat-1");
		expect(await screen.findByText("AI 仅生成了请求表单；核对后由你发起确定性平台调用")).toBeTruthy();
    expect(rpc.createDevelopmentEnvironment).not.toHaveBeenCalled();
    await waitFor(() => expect((screen.getByRole("button", { name: "确认并创建云电脑" }) as HTMLButtonElement).disabled).toBe(false));
    await clearInput(user, screen.getByRole("textbox", { name: "云电脑名称" }));
    await user.type(screen.getByRole("textbox", { name: "云电脑名称" }), "review-lab");
    await user.click(screen.getByRole("button", { name: "确认并创建云电脑" }));
    await waitFor(() => expect(rpc.createDevelopmentEnvironment).toHaveBeenCalledWith({ actionId: "proposal-1", name: "review-lab", size: "standard", imageTemplateId: "ubuntu-24.04", idleTimeoutMinutes: 60 }));
    expect(rpc.completeChatActionForm).toHaveBeenCalledWith("platform-engineering", "proposal-1", 1, "action-form:proposal-1:receipt", { resourceKind: "development_environment", resourceId: "dev-created-1", link: "/w/platform-engineering/development-environments" });
	});

  it("助手起草的创建员工提案在聊天里显示为待确认卡片，提交前不创建员工", async () => {
    vi.mocked(rpc.requestHTTPEnvelope).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    const user = userEvent.setup();
    const reject = vi.mocked(rpc.decideChatProposal).mockResolvedValue({ id: "proposal-employee", status: "rejected" } as never);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", title: "创建调研员工", createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:00Z" }, messages: [{ id: "message-1", conversationId: "chat-1", role: "assistant", text: "我已起草好员工表单。", createdAt: "2026-08-23T00:00:00Z" }], proposals: [{ id: "proposal-employee", conversationId: "chat-1", turnId: "turn-1", workspaceId: "platform-engineering", userId: "member", kind: "employee.create", summary: "创建调研专员", payload: { workspaceId: "platform-engineering", assetName: "agent-0123456789ab", displayName: "调研专员", instructions: "先拆问题。" }, status: "pending", revision: 1, createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:00Z" }] });
    renderPage("/w/platform-engineering/chat?conversation=chat-1");
    expect(await screen.findByRole("button", { name: "审阅并创建" })).toBeTruthy();
    expect(screen.getByText("调研专员")).toBeTruthy();
    expect(screen.queryByText("旧提案不能直接执行，请重新发起请求生成确定性操作表单")).toBeNull();
    await waitFor(() => expect((screen.getByRole("button", { name: "拒绝" }) as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByRole("button", { name: "拒绝" }));
    await waitFor(() => expect(reject).toHaveBeenCalledOnce());
  });

  it("同一轮生成两份员工建议时真实聊天只显示最新卡片", async () => {
    vi.mocked(rpc.requestHTTPEnvelope).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
    const first = { id: "employee-first", conversationId: "chat-1", turnId: "turn-1", workspaceId: "platform-engineering", userId: "member", kind: "employee.create" as const, summary: "初版员工建议", payload: { workspaceId: "platform-engineering", assetName: "agent-first", displayName: "初版员工", instructions: "初版指令" }, status: "pending" as const, revision: 1, createdAt: "2026-11-09T00:00:00Z", updatedAt: "2026-11-09T00:00:00Z" };
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", type: "assistant_chat", title: "创建员工", createdAt: first.createdAt, updatedAt: first.updatedAt }, messages: [], proposals: [first, { ...first, id: "employee-final", summary: "完整员工建议", payload: { ...first.payload, displayName: "完整员工" } }] });
    renderPage("/w/platform-engineering/chat?mode=assistant&conversation=chat-1");
    expect(await screen.findByText("完整员工建议")).toBeTruthy();
    expect(screen.queryByText("初版员工建议")).toBeNull();
    expect(screen.getAllByRole("button", { name: "审阅并创建" })).toHaveLength(1);
  });

  it("Assistant 在对话内确认发布，参数与版本固定且重复点击只提交一次", async () => {
    const user = userEvent.setup();
    const proposal = { id: "publish-1", conversationId: "publish-chat", turnId: "publish-turn", workspaceId: "platform-engineering", userId: "member", kind: "asset.publish" as const, summary: "发布员工 1.0.0 到公开市场", payload: { operationId: "marketplaceAssetPromote", body: { assetId: "employee-definition", fromScope: "workspace", targetScope: "public", version: "1.0.0", expectedRevision: 7 } }, status: "pending" as const, revision: 1, createdAt: "2026-11-01T00:00:00Z", updatedAt: "2026-11-01T00:00:00Z" };
    let resolveDecision!: (value: typeof proposal) => void;
    vi.mocked(rpc.decideChatProposal).mockImplementation(() => new Promise(resolve => { resolveDecision = resolve; }) as never);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "publish-chat", userId: "member", workspaceId: "platform-engineering", type: "assistant_chat", title: "发布员工", createdAt: proposal.createdAt, updatedAt: proposal.updatedAt }, messages: [], proposals: [proposal] });
    renderPage("/w/platform-engineering/chat?mode=assistant&conversation=publish-chat");
    const confirmation = await screen.findByRole("region", { name: "资产发布确认" });
    expect(within(confirmation).getByText("此操作会发布到公开市场，请确认内容可以公开。")).toBeTruthy();
    expect(rpc.decideChatProposal).not.toHaveBeenCalled();
    const button = within(confirmation).getByRole("button", { name: "确认发布" });
    await user.click(button);
    await user.click(button);
    expect(rpc.decideChatProposal).toHaveBeenCalledOnce();
    expect(rpc.decideChatProposal).toHaveBeenCalledWith("platform-engineering", "publish-1", "approve", 1, "workflow-approve:publish-1");
    await act(async () => { resolveDecision(proposal); });
  });

  it("仅从当前会话 task proposal 映射 Workflow，并用稳定幂等键启动计划", async () => {
    const user = userEvent.setup();
    let resolveDecision: (proposal: unknown) => void;
    vi.mocked(rpc.decideChatProposal).mockImplementation(() => new Promise((resolve) => { resolveDecision = resolve; }) as never);
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", title: "登录修复", createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:00Z" }, messages: [], proposals: [{ id: "proposal-task", conversationId: "chat-1", turnId: "turn-1", workspaceId: "platform-engineering", userId: "member", kind: "task.create", summary: "修复登录回归", payload: { title: "登录回归修复", repository: "fusion", baseBranch: "main", steps: ["定位根因", "修复并验证"], Documents: [{ kind: "markdown", role: "primary", title: "Workflow goal and plan preview", source: "inline", version: 1, content: "# Goal\n修复登录回归" }] }, status: "pending", revision: 7, createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:00Z" }, { id: "proposal-other", conversationId: "chat-other", turnId: "turn-other", workspaceId: "platform-engineering", userId: "member", kind: "task.create", summary: "其他会话计划", payload: { title: "不应显示" }, status: "pending", revision: 1, createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:00Z" }] });
    vi.mocked(rpc.listTasks).mockResolvedValue([{ taskId: "unrelated-live-task", workspaceId: "platform-engineering", title: "不属于当前会话", flowId: "default", flowVersion: "1", repository: "fusion", baseBranch: "main", status: "running", context: { objective: "", flowInputs: {}, revision: 1, frozenAt: "2026-08-23T00:00:00Z", documents: [], workItems: [] }, model: { gatewayId: "gateway", gatewayRevision: 1, profile: "coding", providerId: "openai", modelId: "gpt" }, worknodes: [] }]);
    renderPage("/w/platform-engineering/chat?conversation=chat-1");
    await user.click(await screen.findByRole("button", { name: "会话更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "任务" }));
    expect(await screen.findByRole("heading", { name: "当前会话 Tasks" })).toBeTruthy();
    expect(screen.getByText("登录回归修复")).toBeTruthy();
    expect(screen.queryByText("不属于当前会话")).toBeNull();
    expect(screen.queryByText("不应显示")).toBeNull();
    await user.click(screen.getByRole("button", { name: "展开计划" }));
    expect(screen.getByText("定位根因")).toBeTruthy();
    expect(screen.getByRole("button", { name: "收起计划" })).toBeTruthy();
    expect(await screen.findByText("修复登录回归")).toBeTruthy();
    const start = screen.getByRole("button", { name: "开始实施" });
    await user.click(start);
    await user.click(start);
    expect(rpc.decideChatProposal).toHaveBeenCalledTimes(1);
    expect(rpc.decideChatProposal).toHaveBeenCalledWith("platform-engineering", "proposal-task", "approve", 7, "workflow-approve:proposal-task");
    resolveDecision!({ id: "proposal-task", conversationId: "chat-1", turnId: "turn-1", workspaceId: "platform-engineering", userId: "member", kind: "task.create", summary: "修复登录回归", payload: {}, status: "approved", revision: 8, createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:01Z" });
  });

  it("历史 Task 保留在创建轮次后，后续聊天和状态刷新不把它移到底部", async () => {
    const detail: ChatConversationDetail = {
      conversation: { id: "chat-anchor", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "任务位置", createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:00Z" },
      messages: [
        { id: "old-user", conversationId: "chat-anchor", role: "user", turnId: "turn-old", text: "修复登录", createdAt: "2026-08-23T00:00:00Z" },
        { id: "old-assistant", conversationId: "chat-anchor", role: "assistant", turnId: "turn-old", text: "已经创建任务", createdAt: "2026-08-23T00:00:02Z" },
        { id: "later-user", conversationId: "chat-anchor", role: "user", turnId: "turn-later", text: "现在讨论其他问题", createdAt: "2026-08-23T00:01:00Z" },
      ],
      proposals: [{ id: "proposal-anchor", conversationId: "chat-anchor", turnId: "turn-old", workspaceId: "platform-engineering", userId: "member", kind: "task.create", summary: "修复登录", payload: {}, status: "applied", revision: 2, result: { resourceKind: "task", resourceId: "task-live", link: "/w/platform-engineering/tasks/task-live" }, createdAt: "2026-08-23T00:00:01Z", updatedAt: "2026-08-23T00:02:00Z" }],
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const { client, container } = renderPage("/w/platform-engineering/chat?conversation=chat-anchor");
    const card = await screen.findByRole("button", { name: /修复登录回归/ });
    const later = container.querySelector('[data-chat-message-id="later-user"]')!;
    const original = container.querySelector('[data-chat-message-id="old-assistant"]')!;
    expect(original.compareDocumentPosition(card) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(card.compareDocumentPosition(later) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    act(() => client.setQueryData(["chat", "platform-engineering", "chat-anchor"], {
      ...detail,
      messages: [...detail.messages, { id: "latest", conversationId: "chat-anchor", role: "assistant", turnId: "turn-later", text: "后续回复", createdAt: "2026-08-23T00:03:00Z" }],
      proposals: detail.proposals!.map(proposal => ({ ...proposal, revision: 3, updatedAt: "2026-08-23T00:04:00Z" })),
    }));
    await screen.findByText("后续回复");
    expect(card.compareDocumentPosition(later) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getAllByRole("button", { name: /修复登录回归/ })).toHaveLength(1);
  });

  it("会话随后关联 Task 时，即使初始任务列表为空也会刷新快照", async () => {
    const detail = { conversation: { id: "chat-refresh", userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, title: "等待任务", createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:00Z" }, messages: [], proposals: [] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.listTasks).mockResolvedValue([]);
    const { client } = renderPage("/w/platform-engineering/chat?conversation=chat-refresh");
    await waitFor(() => expect(rpc.listTasks).toHaveBeenCalledTimes(1));
    client.setQueryData(["chat", "platform-engineering", "chat-refresh"], {
      ...detail,
      proposals: [{ id: "proposal-applied", conversationId: "chat-refresh", turnId: "turn-1", workspaceId: "platform-engineering", userId: "member", kind: "task.create", summary: "已创建任务", payload: {}, status: "applied", revision: 2, result: { resourceKind: "task", resourceId: "task-new", link: "/w/platform-engineering/tasks/task-new" }, createdAt: "2026-08-23T00:00:00Z", updatedAt: "2026-08-23T00:00:01Z" }],
    });
    await waitFor(() => expect(rpc.listTasks).toHaveBeenCalledTimes(2));
  });

  it("排队消息成功撤销后携带最新正文进入侧聊，保留主草稿和焦点", async () => {
    const detail = queuedInputDetail();
    detail.turns![1].text = "你觉得 pole-sidecar 还有哪些需要优化的";
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.sendSidecarChat).mockResolvedValue({ text: "侧聊优化建议" });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    const user = userEvent.setup();
    const main = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(main, "主草稿");
    let completeWithdrawal: ((result: Awaited<ReturnType<typeof rpc.cancelChatTurn>>) => void) | undefined;
    vi.mocked(rpc.cancelChatTurn).mockImplementationOnce(() => new Promise(resolve => { completeWithdrawal = resolve; }));
    await queueAction("在旁支继续");
    expect(screen.getByRole("button", { name: "第 1 条消息的更多操作" })).toHaveProperty("disabled", true);
    expect(rpc.sendSidecarChat).not.toHaveBeenCalled();
    expect(screen.queryByRole("complementary", { name: "临时侧聊" })).toBeNull();
    await act(async () => completeWithdrawal?.(withdrawQueuedInput(detail, "turn-second")));
    await waitFor(() => expect(rpc.sendSidecarChat).toHaveBeenCalledExactlyOnceWith({
      workspaceId: "platform-engineering", parentConversationId: "chat-serial", parentMessageId: "message-second",
      text: "你觉得 pole-sidecar 还有哪些需要优化的", messages: [], modelRef: { gatewayId: "gateway", model: "model-a" },
    }, expect.any(AbortSignal)));
    expect(await within(screen.getByRole("complementary", { name: "临时侧聊" })).findByText("侧聊优化建议")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "消息队列" })).toBeNull();
    expect(rpc.cancelChatTurn).toHaveBeenCalledExactlyOnceWith("platform-engineering", "chat-serial", "turn-second", 1);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(rpc.forkChatConversation).not.toHaveBeenCalled();
    expect(readInputText(main)).toBe("主草稿");
    await user.click(screen.getByRole("button", { name: "关闭侧聊" }));
    await waitFor(() => expect(document.activeElement).toBe(main));
  });

  it("Thread 在撤销排队消息等待期间元数据失败时，不自动启动侧聊", async () => {
    const thread = persistedThread();
    const queued = queuedInputDetail();
    const detail = { ...queued, conversation: persistedThreadChat(thread).conversation, messages: queued.messages.map(message => ({ ...message, conversationId: thread.id })), turns: queued.turns!.map(turn => ({ ...turn, conversationId: thread.id })) };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    let finish!: (result: Awaited<ReturnType<typeof rpc.cancelChatTurn>>) => void;
    vi.mocked(rpc.cancelChatTurn).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
    await prepareThreadProjectFixture(thread);
    const { client } = renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=${thread.id}`, true);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await userEvent.setup().type(input, "保留 Thread 草稿");
    await queueAction("在旁支继续");
    await waitFor(() => expect(finish).toBeTypeOf("function"));
    vi.mocked(projectAPI.getChatProjectThread).mockRejectedValue(new ApiClientError(500, "temporary_outage", "outage", null));
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-project-thread"] }); });
    await screen.findByText("Thread 信息更新失败，已保留当前会话与草稿。请重试后再发送。");
    await act(async () => finish(withdrawQueuedInput(detail, "turn-second")));
    await screen.findByText("队列操作未完成，请刷新后重试");
    expect(rpc.sendSidecarChat).not.toHaveBeenCalled();
    expect(screen.queryByRole("complementary", { name: "临时侧聊" })).toBeNull();
    expect(readInputText(input)).toBe("保留 Thread 草稿");
  });

  it("侧聊转移撤销失败时保留队列和主草稿，支持重新选择", async () => {
    const detail = queuedInputDetail();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.cancelChatTurn).mockRejectedValueOnce(new Error("conflict"));
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    const main = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(main, "主草稿");
    await queueAction("在旁支继续");
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.getByRole("region", { name: "消息队列" })).toBeTruthy();
    expect(readInputText(main)).toBe("主草稿");
    expect(rpc.sendSidecarChat).not.toHaveBeenCalled();
    vi.mocked(rpc.cancelChatTurn).mockImplementationOnce(async () => withdrawQueuedInput(detail, "turn-second"));
    await queueAction("在旁支继续");
    await screen.findByRole("complementary", { name: "临时侧聊" });
    expect(screen.queryByRole("region", { name: "消息队列" })).toBeNull();
    expect(rpc.cancelChatTurn).toHaveBeenCalledTimes(2);
  });

  it("转到侧聊只移除所选排队消息；侧聊失败保留正文供重试", async () => {
    const detail = queuedInputDetail();
    detail.turns!.push({ ...detail.turns![1], id: "turn-third", messageId: "message-third", text: "保留在队列的消息" });
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.cancelChatTurn).mockImplementationOnce(async () => withdrawQueuedInput(detail, "turn-second"));
    vi.mocked(rpc.sendSidecarChat).mockRejectedValueOnce(new Error("offline"));
    const user = userEvent.setup();
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-serial");
    await screen.findByRole("region", { name: "消息队列" });
    await queueAction("在旁支继续");
    const sidecar = await screen.findByRole("complementary", { name: "临时侧聊" });
    await within(sidecar).findByRole("alert");
    expect(within(screen.getByRole("region", { name: "消息队列" })).getByText("保留在队列的消息")).toBeTruthy();
    expect(within(screen.getByRole("region", { name: "消息队列" })).queryByText("第二条输入")).toBeNull();
    expect(readInputText(within(sidecar).getByRole("textbox", { name: "侧聊输入" }))).toBe("第二条输入");
    await user.click(within(sidecar).getByRole("button", { name: "发送侧聊" }));
    await within(sidecar).findByText("侧聊回答");
    expect(rpc.cancelChatTurn).toHaveBeenCalledTimes(1);
    expect(rpc.sendSidecarChat).toHaveBeenCalledTimes(2);
  });

  it("文件分栏关闭重开及侧聊切换保留编辑草稿和主草稿", async () => {
    const user = userEvent.setup();
    const detail: ChatConversationDetail = { conversation: { id: "chat-files", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "文件提问", createdAt: "2026-09-08T00:00:00Z", updatedAt: "2026-09-08T00:00:00Z" }, messages: [], turns: [{ ...queuedInputDetail().turns![1], id: "queued-source", messageId: "source", conversationId: "chat-files", text: "解释文件" }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.cancelChatTurn).mockImplementation(async (_ws, _chat, id) => withdrawQueuedInput(detail, id));
    const file = { path: "main.ts", name: "main.ts", kind: "file" as const, size: 4, modifiedAt: "2026-09-08T00:00:00Z", text: true };
    vi.mocked(rpc.listChatSessionFiles).mockResolvedValue({ files: [file] });
    vi.mocked(rpc.readChatSessionFile).mockResolvedValue({ file, contentBase64: encodeText("code"), revision: "v1", eof: true, nextOffset: 4 });
    const { client } = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-files&files=inputs");
    await user.click(await screen.findByRole("button", { name: "打开文件 main.ts" }));
    const editor = await screen.findByRole("textbox", { name: "文件编辑草稿" });
    expect(screen.getByRole("button", { name: "工作区" }).getAttribute("aria-expanded")).toBe("true");
    await user.type(editor, " unsaved");
    const ready = (await rpc.listDevelopmentEnvironments())[0];
    const readsBeforeStop = vi.mocked(preparationApi.getChatConversationPreparation).mock.calls.length;
    await act(async () => { client.setQueryData(["personal-development-environment"], [{ ...ready, status: "failed", ready: false }]); });
    await waitFor(() => expect(screen.queryByRole("textbox", { name: "文件编辑草稿" })).toBeNull());
    expect(preparationApi.getChatConversationPreparation).toHaveBeenCalledTimes(readsBeforeStop);
    await act(async () => { client.setQueryData(["personal-development-environment"], [ready]); });
    expect(await screen.findByRole("textbox", { name: "文件编辑草稿" })).toBe(editor);
    expect((editor as HTMLTextAreaElement).value).toBe("code unsaved");
    const information = screen.getByRole("button", { name: "工作区更多操作" });
    await user.click(information);
    await user.click(screen.getByRole("menuitem", { name: "工作区信息" }));
    expect(await screen.findByRole("dialog", { name: "工作区信息" })).toBeTruthy();
    expect(editor.closest('[data-slot="chat-workspace-inspector"]')).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "工作区信息" })).toBeNull();
    expect(screen.queryByRole("dialog", { name: "文件" })).toBeNull();
    expect(screen.getByRole("textbox", { name: "文件编辑草稿" })).toBe(editor);
    await waitFor(() => expect(document.activeElement).toBe(information));
    const main = screen.getByRole("textbox", { name: "描述要完成的工作" });
    await user.type(main, "主草稿");
    await queueAction("在旁支继续");
    const sidecar = await screen.findByRole("textbox", { name: "侧聊输入" });
    await waitFor(() => expect(readInputText(sidecar)).toBe(""));
    await user.type(sidecar, "临时草稿");
    for (const option of ["右侧堆叠", "左右三栏"]) {
      await user.click(screen.getByRole("combobox", { name: "工作区布局" }));
      await user.click(screen.getByRole("option", { name: option }));
      expect(screen.getByRole("textbox", { name: "文件编辑草稿" })).toBe(editor);
      expect(screen.getByRole("textbox", { name: "侧聊输入" })).toBe(sidecar);
      expect(readInputText(sidecar)).toBe("临时草稿");
    }
    expect(screen.queryByRole("tablist", { name: "会话详情" })).toBeNull();
    const collaborationTrigger = screen.getByRole("button", { name: "打开 Agent 协作" });
    const workspaceTrigger = screen.getByRole("button", { name: "工作区" });
    expect(workspaceTrigger.getAttribute("aria-expanded")).toBe("true");
    await user.click(collaborationTrigger);
    expect(await screen.findByRole("dialog", { name: "协作" })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "文件编辑草稿" })).toBe(editor);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(collaborationTrigger));
    expect(workspaceTrigger.getAttribute("aria-expanded")).toBe("true");
    await user.click(workspaceTrigger);
    await waitFor(() => expect(workspaceTrigger.getAttribute("aria-expanded")).toBe("false"));
    expect(screen.queryByRole("textbox", { name: "文件编辑草稿" })).toBeNull();
    expect(readInputText(main)).toBe("主草稿");
    await user.click(workspaceTrigger);
    await waitFor(() => expect(workspaceTrigger.getAttribute("aria-expanded")).toBe("true"));
    const reopenedEditor = await screen.findByRole("textbox", { name: "文件编辑草稿" });
    expect(reopenedEditor).toBe(editor);
    expect(readInputText(reopenedEditor)).toBe("code unsaved");
    await user.click(screen.getByRole("button", { name: "关闭侧聊" }));
    expect(screen.queryByRole("textbox", { name: "侧聊输入" })).toBeNull();
    expect(readInputText(main)).toBe("主草稿");
    await user.click(screen.getByRole("button", { name: "关闭会话详情" }));
    expect(screen.queryByRole("textbox", { name: "文件编辑草稿" })).toBeNull();
    await user.click(workspaceTrigger);
    const finalEditor = await screen.findByRole("textbox", { name: "文件编辑草稿" });
    expect(finalEditor).toBe(editor);
    expect(readInputText(finalEditor)).toBe("code unsaved");
  });

  it("聊天可引用工作区导入和公开 Skill 的精确版本", async () => {
    const user = userEvent.setup();
    const asset = (id: string, scope: "workspace" | "public", status = "active") => ({
      id, name: id, displayName: id, kind: "skill", scope, status, authorUserId: "member",
      maintenanceWorkspaceId: "platform-engineering", latestVersion: "2.1.0", tagRevision: 1,
      releases: [{ version: "2.1.0", digest: "sha256:abc", content: {}, publishedAt: "2026-11-20T00:00:00Z" }],
    });
    vi.mocked(rpc.listMarketplaceAssets).mockImplementation(async input => input.kind === "skill" ? [
      ...(input.scope === "workspace" ? [asset("imported-skill", "workspace"), asset("inactive-skill", "workspace", "unpublished"), { ...asset("registry-alias", "workspace"), registryCapabilityId: "workspace_private:ws:skill:review" }] : []),
      ...(input.scope === "public" ? [asset("public-skill", "public")] : []),
    ] as never : []);
    renderPage();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.click(screen.getByRole("button", { name: "添加上下文" }));
    await user.click(await screen.findByRole("button", { name: /引用 Skill/ }));
    expect(await screen.findByText("public-skill")).toBeTruthy();
    expect(screen.getByText("imported-skill")).toBeTruthy();
    expect(screen.queryByText("inactive-skill")).toBeNull();
    expect(screen.queryByText("registry-alias")).toBeNull();
    await user.keyboard("{Escape}");
    await user.type(input, "/imported");
    await user.click(await screen.findByRole("option", { name: /imported-skill/ }));
    await user.type(input, " /public");
    await user.click(await screen.findByRole("option", { name: /public-skill/ }));
    await user.type(input, " 请审查");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await waitFor(() => expect(vi.mocked(rpc.sendChatMessage).mock.calls[0]?.[7]).toEqual([
      { capabilityId: "imported-skill", releaseVersion: "2.1.0" },
      { capabilityId: "public-skill", releaseVersion: "2.1.0" },
    ]));
    for (const scope of ["workspace", "public"]) expect(rpc.listMarketplaceAssets).toHaveBeenCalledWith({ kind: "skill", scope, workspaceId: "platform-engineering" });
  });

  it("references a saved Skill, permits FIFO queue editing, and opens an inherited sidecar", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.listCapabilities).mockResolvedValue([{ id: "skill-1", scope: "workspace_private", workspaceId: "platform-engineering", kind: "skill", name: "release-review", displayName: "Release review", owner: "member", releases: [{ version: "1.2.0", sha256: "a", manifestSha256: "b", size: 1, publishedAt: "2026-09-09T00:00:00Z", manifest: { apiVersion: "v1", kind: "skill", name: "release-review", owner: "member", version: "1.2.0", raw: "name: release-review" } }], tags: { latest: "1.2.0" }, tagRevision: 1 }]);
    const detail: ChatConversationDetail = { conversation: { id: "chat-queue", userId: "member", workspaceId: "platform-engineering", title: "队列", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" }, messages: [{ id: "message-1", conversationId: "chat-queue", role: "user", text: "先前请求", createdAt: "2026-09-09T00:00:00Z" }], turns: [{ id: "turn-q", conversationId: "chat-queue", workspaceId: "platform-engineering", userId: "member", messageId: "message-1", personalMemorySnapshotId: "m", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "queued", revision: 4, nextEventSequence: 1, text: "排队内容", createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" }] };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(rpc.cancelChatTurn).mockImplementation(async (_ws, _chat, id) => withdrawQueuedInput(detail, id));
    renderPage("/w/platform-engineering/chat?conversation=chat-queue");
    await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "/release");
    await user.click(await screen.findByRole("option", { name: /Release review/ }));
    expect(await screen.findByText("Release review", { selector: "[data-slot=prompt-capability] span" })).toBeTruthy();
    await queueAction("编辑消息");
    await clearInput(user, screen.getByRole("textbox", { name: "排队消息内容" }));
    await user.type(screen.getByRole("textbox", { name: "排队消息内容" }), "已修改");
    await user.click(screen.getByRole("button", { name: "保存修改" }));
    await waitFor(() => expect(rpc.updateQueuedChatMessage).toHaveBeenCalledWith("platform-engineering", "chat-queue", "turn-q", "已修改", 4, undefined));
    await queueAction("在旁支继续");
    expect(rpc.forkChatConversation).not.toHaveBeenCalled();
    expect(await screen.findByRole("complementary", { name: "临时侧聊" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBeTruthy();
    await waitFor(() => expect(readInputText(screen.getByRole("textbox", { name: "侧聊输入" }))).toBe(""));
    await user.type(screen.getByRole("textbox", { name: "侧聊输入" }), "临时草稿");
    await user.click(screen.getByRole("button", { name: "关闭侧聊" }));
    expect(screen.queryByRole("region", { name: "消息队列" })).toBeNull();
    expect(rpc.cancelChatTurn).toHaveBeenCalledTimes(1);
  });

  it("/side 把问题放进独立侧聊草稿且不发送主会话，重复命令保留已有草稿", async () => {
    const user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue({ conversation: { id: "chat-side", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "主会话", createdAt: "2026-09-25T00:00:00Z", updatedAt: "2026-09-25T00:00:00Z" }, messages: [{ id: "source-message", conversationId: "chat-side", role: "assistant", text: "已有主会话回复", createdAt: "2026-09-25T00:00:00Z" }] });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-side");
    const main = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(main, "/side 请解释这一点{Enter}");
    const sidecar = await screen.findByRole("textbox", { name: "侧聊输入" });
    expect(readInputText(sidecar)).toBe("请解释这一点");
    expect(readInputText(main)).toBe("");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    await user.type(sidecar, " 补充问题");
    await user.type(main, "/side 第二个问题{Enter}");
    expect(readInputText(sidecar)).toBe("请解释这一点 补充问题");
    expect(readInputText(main)).toBe("/side 第二个问题");
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });
});

describe("正式聊天消息引用", () => {
  function referenceDetail(): ChatConversationDetail {
    return { conversation: { id: "chat-1", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "引用测试", createdAt: "", updatedAt: "" }, messages: [
      { id: "reference-user", conversationId: "chat-1", role: "user", text: "用户原始要求", createdAt: "2026-11-03T02:07:00Z" },
      { id: "reference-assistant", conversationId: "chat-1", role: "assistant", text: "聊天字号方案", createdAt: "2026-11-03T02:08:00Z" },
    ] };
  }
  async function quote(view: { container: HTMLElement }, id = "reference-assistant") {
    const row = view.container.querySelector<HTMLElement>(`[data-chat-message-id="${id}"]`)!;
    await userEvent.setup().click(within(row).getByRole("button", { name: "引用消息" }));
    await waitFor(() => expect(document.activeElement?.getAttribute("role") === "textbox" || document.activeElement?.tagName === "TEXTAREA").toBe(true));
    return view.container.querySelector('[data-slot="pending-message-reference"]')!;
  }
  it.each(["user", "assistant"])("引用%s消息保留草稿、定位原文，发送来源标识并保存快照", async role => {
    const detail = referenceDetail(), user = userEvent.setup();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const source = detail.messages.find(message => message.role === role)!;
    const reference = { conversationId: "chat-1", messageId: source.id, role: source.role, text: source.text, createdAt: source.createdAt, truncated: false };
    vi.mocked(rpc.sendChatMessage).mockImplementation(async (_ws, text) => ({ ...detail, messages: [...detail.messages, { ...detail.messages[0], id: "sent", text, messageReference: reference }] }));
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-1", true);
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "继续细化这个方案");
    const pending = await quote(view, source.id);
    expect(pending.textContent).toContain(source.text);
    expect(readInputText(composer)).toBe("继续细化这个方案");
    await user.click(within(pending as HTMLElement).getByRole("button", { name: /定位/ }));
    await waitFor(() => expect(view.container.querySelector('[aria-current="location"]')?.getAttribute("data-chat-message-id")).toBe(source.id));
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][20]).toBe(source.id);
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][1]).toBe("继续细化这个方案");
    await waitFor(() => expect(view.container.querySelector('[data-slot="pending-message-reference"]')).toBeNull());
    expect(view.container.querySelector('[data-slot="sent-message-reference"]')?.textContent).toContain(source.text);
    expect(readInputText(composer)).toBe("");
  });
  it.each([[503, "unavailable"], [400, "chat.message_reference_invalid"]] as const)("取消与替换引用不丢正文，发送失败保留引用并复用幂等键（%s %s）", async (status, code) => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue(referenceDetail());
    vi.mocked(rpc.sendChatMessage).mockRejectedValue(new HTTPClientError(status, code, "diagnostic"));
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-1", true), user = userEvent.setup();
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "保留正文");
    await quote(view);
    await user.click(screen.getByRole("button", { name: "取消引用" }));
    expect(readInputText(composer)).toBe("保留正文");
    await quote(view, "reference-user");
    expect((await quote(view)).textContent).toContain("聊天字号方案");
    expect(view.container.querySelectorAll('[data-slot="pending-message-reference"]')).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(readInputText(composer)).toBe("保留正文"));
    if (code === "chat.message_reference_invalid") expect(await screen.findByText("引用消息不可用，请取消引用后重新选择")).toBeTruthy();
    expect(view.container.querySelector('[data-slot="pending-message-reference"]')?.textContent).toContain("聊天字号方案");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    const [first, second] = vi.mocked(rpc.sendChatMessage).mock.calls;
    expect(first[3]).toBe(second[3]); expect(second[20]).toBe("reference-assistant");
    await quote(view);
    vi.mocked(rpc.sendChatMessage).mockResolvedValueOnce(referenceDetail());
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(view.container.querySelector('[data-slot="pending-message-reference"]')).toBeNull());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[2][3]).toBe(first[3]);
  });
  it("发送期间取消引用后，旧失败响应不会恢复已取消的引用", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue(referenceDetail());
    let reject!: (error: Error) => void;
    vi.mocked(rpc.sendChatMessage).mockImplementation(() => new Promise((_resolve, failure) => { reject = failure; }));
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-1", true), user = userEvent.setup();
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await quote(view); await user.type(composer, "失败后保留正文");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    await user.click(screen.getByRole("button", { name: "取消引用" }));
    await act(async () => reject(new Error("offline")));
    await waitFor(() => expect(readInputText(composer)).toBe("失败后保留正文"));
    expect(view.container.querySelector('[data-slot="pending-message-reference"]')).toBeNull();
  });
  it.each([false, true])("切换工作区后旧发送失败只恢复原作用域且不覆盖新草稿（已有草稿=%s）", async existingDraft => {
    vi.mocked(rpc.getChatConversation).mockImplementation(async workspaceId => {
      const detail = referenceDetail(); return { ...detail, conversation: { ...detail.conversation, workspaceId } };
    });
    let reject!: (error: Error) => void;
    vi.mocked(rpc.sendChatMessage).mockImplementation(() => new Promise((_resolve, failure) => { reject = failure; }));
    const view = renderDraftPage(), user = userEvent.setup();
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await quote(view); await user.type(composer, "A原始草稿");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    await user.click(screen.getByRole("button", { name: "切到工作区 B 会话" }));
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "B独立草稿");
    if (existingDraft) {
      await user.click(screen.getByRole("button", { name: "切到工作区 A 会话" }));
      await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "A后来的草稿");
      await user.click(screen.getByRole("button", { name: "切到工作区 B 会话" }));
    }
    await act(async () => reject(new Error("offline")));
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("B独立草稿");
    expect(view.container.querySelector('[data-slot="pending-message-reference"]')).toBeNull();
    await user.click(screen.getByRole("button", { name: "切到工作区 A 会话" }));
    await waitFor(() => expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe(existingDraft ? "A后来的草稿" : "A原始草稿"));
    expect(view.container.querySelector('[data-slot="pending-message-reference"]')?.textContent).toContain("聊天字号方案");
  });
  it("离开聊天再返回仍保留当前会话的正文与引用", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue(referenceDetail());
    const view = renderRoutedDraftPage(), user = userEvent.setup();
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.type(composer, "跨页面草稿"); await quote(view);
    await user.click(screen.getByRole("button", { name: "切到 Workflow" }));
    expect(view.container.querySelector('[data-slot="pending-message-reference"]')).toBeNull();
    await user.click(screen.getByRole("button", { name: "切回 Chat" }));
    expect(readInputText(await screen.findByRole("textbox", { name: "描述要完成的工作" }))).toBe("跨页面草稿");
    expect(view.container.querySelector('[data-slot="pending-message-reference"]')?.textContent).toContain("聊天字号方案");
  });
  it("来源失效后保留引用和草稿，拒绝静默发送", async () => {
    const detail = failedTurnDetail("chat-1", "failed-user", "引用不能丢失", []);
    detail.messages[0].messageReference = { conversationId: "chat-1", messageId: "missing", role: "assistant", text: "已冻结的旧来源", truncated: false };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-1", true), user = userEvent.setup();
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await user.click(await screen.findByRole("button", { name: "编辑后重新发送" }));
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(readInputText(composer)).toBe("引用不能丢失");
    expect(view.container.querySelector('[data-slot="pending-message-reference"]')).toBeTruthy();
    expect(await screen.findByText("引用消息不可用，请取消引用后重新选择")).toBeTruthy();
  });
  it("运行中的项目主会话补充输入携带引用且不覆盖运行配置", async () => {
    const base = queuedInputDetail(), project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
    const detail: ChatConversationDetail = { ...base, conversation: { ...base.conversation, runtimeId: "pi", projectId: project.id, projectRole: "main" }, messages: base.messages.slice(0, 1), turns: base.turns?.slice(0, 1) };
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "chat-serial" }], total: 1 });
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail); vi.mocked(rpc.sendChatMessage).mockResolvedValue(detail);
    const view = renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=chat-serial"), user = userEvent.setup();
    const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await quote(view, "message-first"); await user.type(composer, "补充这条要求{Enter}");
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    const request = vi.mocked(rpc.sendChatMessage).mock.calls[0];
    expect(request[19]).toBe("main"); expect(request[20]).toBe("message-first"); expect(request[9]).toBeUndefined(); expect(request[17]).toBeUndefined();
  });
  it("已落库失败执行重试携带原引用，编辑重发恢复引用快照", async () => {
    const detail = failedTurnDetail("chat-1", "failed-user", "继续失败任务", []), source = referenceDetail().messages[1];
    const reference = { conversationId: "chat-1", messageId: source.id, role: source.role, text: source.text, createdAt: source.createdAt, truncated: false };
    detail.messages = [source, { ...detail.messages[0], messageReference: reference }];
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail); vi.mocked(rpc.sendChatMessage).mockResolvedValue(detail);
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-1"), user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "重试" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledOnce());
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][10]).toBe("turn-failed"); expect(vi.mocked(rpc.sendChatMessage).mock.calls[0][20]).toBe(source.id);
    await user.click(screen.getByRole("button", { name: "编辑后重新发送" }));
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("继续失败任务");
    expect(view.container.querySelector('[data-slot="pending-message-reference"]')?.textContent).toContain(source.text);
  });
});

describe("Skybot composer predictions", () => {
  function completedPredictionChat(): ChatConversationDetail {
    const stamp = "2026-11-17T00:00:00Z";
    return {
      conversation: { id: "prediction-chat", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "检查登录", createdAt: stamp, updatedAt: stamp },
      messages: [
        { id: "prediction-user", conversationId: "prediction-chat", turnId: "prediction-turn", role: "user", text: "请检查登录流程", createdAt: stamp },
        { id: "prediction-result", conversationId: "prediction-chat", turnId: "prediction-turn", role: "assistant", text: "检查完成，需要补充回归测试。", createdAt: stamp },
      ],
      turns: [{ id: "prediction-turn", conversationId: "prediction-chat", workspaceId: "platform-engineering", userId: "member", messageId: "prediction-user", personalMemorySnapshotId: "snapshot", personalMemorySnapshotSha256: "snapshot-sha", requestSha256: "request-sha", status: "succeeded", revision: 4, nextEventSequence: 1, createdAt: stamp, updatedAt: stamp }],
    };
  }

  it("predicts after the real page receives a completed turn and accepts only into the draft", async () => {
    const completed = completedPredictionChat();
    const running = { ...completed, turns: completed.turns!.map(turn => ({ ...turn, status: "running" as const })) };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(running);
    vi.mocked(predictionAPI.predictComposer).mockResolvedValue({ turnId: "prediction-turn", revision: 4, text: "请补充回归测试" });
    const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=prediction-chat", true);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await act(async () => { await new Promise(done => setTimeout(done, 350)); });
    expect(predictionAPI.predictComposer).not.toHaveBeenCalled();
    vi.mocked(rpc.getChatConversation).mockResolvedValue(completed);
    act(() => view.client.setQueryData(chatQueryKey("platform-engineering", "prediction-chat", "cloud"), completed));
    await screen.findByText("Tab 接受 · Esc 忽略");
    expect(predictionAPI.predictComposer).toHaveBeenCalledWith({ workspaceId: "platform-engineering", conversationId: "prediction-chat", turnId: "prediction-turn", revision: 4 }, expect.any(AbortSignal));
    const completedInput = screen.getByRole("textbox", { name: "描述要完成的工作" });
    expect(readInputText(completedInput)).toBe("");
    expect((screen.getByRole("button", { name: "发送给助手" }) as HTMLButtonElement).disabled).toBe(true);
    const user = userEvent.setup();
    await user.click(completedInput);
    await user.keyboard("{Tab}");
    await waitFor(() => expect(readInputText(completedInput)).toBe("请补充回归测试"));
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(screen.queryByText("Tab 接受 · Esc 忽略")).toBeNull();
  });

  it("ignores a forecast without changing the real page draft or sending a message", async () => {
    vi.mocked(rpc.getChatConversation).mockResolvedValue(completedPredictionChat());
    vi.mocked(predictionAPI.predictComposer).mockResolvedValue({ turnId: "prediction-turn", revision: 4, text: "请补充回归测试" });
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=prediction-chat", true);
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await screen.findByText("Tab 接受 · Esc 忽略");
    const completedInput = screen.getByRole("textbox", { name: "描述要完成的工作" });
    const user = userEvent.setup();
    await user.click(completedInput);
    await user.keyboard("{Escape}");
    expect(readInputText(completedInput)).toBe("");
    await waitFor(() => expect(screen.queryByText("Tab 接受 · Esc 忽略")).toBeNull());
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });

  it("does not predict while a paused queue still contains work", async () => {
    const value = completedPredictionChat();
    value.turns!.unshift({ ...value.turns![0], id: "pending", status: "queued" });
    value.queue = { revision: 1, paused: true };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(value);
    renderPage("/w/platform-engineering/chat?mode=agent&conversation=prediction-chat", true);
    await screen.findByRole("textbox", { name: "描述要完成的工作" });
    await act(async () => { await new Promise(done => setTimeout(done, 350)); });
    expect(predictionAPI.predictComposer).not.toHaveBeenCalled();
  });
});

function renderEntryPage(initialEntry: string) {
  let navigate!: ReturnType<typeof useNavigate>;
  function EntryNavigation() { navigate = useNavigate(); return <LocationProbe />; }
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(<QueryClientProvider client={client}><WorkspaceChatDraftProvider><MemoryRouter initialEntries={[initialEntry]}>
    <EntryNavigation /><Routes>
      <Route path="/w/:workspaceId/chat" element={<WorkspaceChatPage />} />
      <Route path="/w/:workspaceId/tasks" element={<h1>资源页面</h1>} />
    </Routes>
  </MemoryRouter></WorkspaceChatDraftProvider></QueryClientProvider>);
  return { ...view, client, navigate: (to: string) => act(async () => { await navigate(to); }) };
}

function renderPage(initialEntry = "/w/platform-engineering/chat", withDraftStore = false, withLocationProbe = false) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[initialEntry]}><Routes>
    <Route path="/w/:workspaceId/chat" element={<>{withDraftStore ? <WorkspaceChatDraftProvider><WorkspaceChatPage /></WorkspaceChatDraftProvider> : <WorkspaceChatPage />}{withLocationProbe && <LocationProbe />}</>} />
    <Route path="/w/:workspaceId/development-environments" element={<h1>Development environments</h1>} />
    <Route path="/w/:workspaceId/tasks" element={<LocationProbe />} />
    <Route path="/w/:workspaceId/tasks/:taskId" element={<h1>Task detail</h1>} />
    <Route path="/w/:workspaceId/tasks/new" element={<LocationProbe />} />
    <Route path="/w/:workspaceId/agent-runs" element={<LocationProbe />} />
    <Route path="/w/:workspaceId/my-ai" element={<LocationProbe />} />
  </Routes></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return { ...view, client };
}

function QuickChatWithNavigation() {
  const location = useLocation();
  return <><SkybotConversationActions workspaceId="platform-engineering" search={location.search} action="create" /><ChatProjectNavigation workspaceId="platform-engineering" userId="member" en={false} search={location.search} /><WorkspaceChatPage /><LocationProbe /></>;
}

function renderDraftPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/chat?mode=agent&conversation=chat-1"]}><Routes>
    <Route path="/w/:workspaceId/chat" element={<><WorkspaceChatPage /><DraftNavigation /></>} />
  </Routes></MemoryRouter></QueryClientProvider>);
}

function renderRoutedDraftPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&conversation=chat-1"]}><WorkspaceChatDraftProvider><RoutedDraftNavigation /></WorkspaceChatDraftProvider></MemoryRouter></QueryClientProvider>);
}

function RoutedDraftNavigation() {
  const navigate = useNavigate();
  return <>
    <button type="button" onClick={() => navigate("/w/platform-engineering/tasks")}>切到 Workflow</button>
    <button type="button" onClick={() => navigate("/w/platform-engineering/chat?mode=agent&conversation=chat-1")}>切回 Chat</button>
    <Routes>
      <Route path="/w/:workspaceId/chat" element={<WorkspaceChatPage />} />
      <Route path="/w/:workspaceId/tasks" element={<h1>Workflow</h1>} />
    </Routes>
  </>;
}

async function routedChatComposer() {
  await waitFor(() => expect(document.querySelector<HTMLElement>("[data-slate-editor]")).toBeTruthy());
  return document.querySelector<HTMLElement>("[data-slate-editor]")!;
}

function DraftNavigation() {
  const navigate = useNavigate();
  return <>
    <button type="button" onClick={() => navigate("/w/workspace-a/chat?mode=agent&conversation=chat-1")}>切到工作区 A 会话</button>
    <button type="button" onClick={() => navigate("/w/workspace-b/chat?mode=agent&conversation=chat-1")}>切到工作区 B 会话</button>
    <button type="button" onClick={() => navigate("/w/workspace-a/chat?mode=agent")}>切到 Agent 新会话</button>
    <button type="button" onClick={() => navigate("/w/workspace-a/chat?mode=agent&new=1&draft=quick-second")}>切到带标识的 Quick Chat</button>
    <button type="button" onClick={() => navigate("/w/workspace-a/chat?mode=assistant")}>切到 Assistant 新会话</button>
  </>;
}

function withdrawQueuedInput(detail: ChatConversationDetail, id: string): Awaited<ReturnType<typeof rpc.cancelChatTurn>> {
  const original = detail.turns!.find(turn => turn.id === id)!;
  const turn = { ...original, status: "canceled" as const, revision: original.revision + 1 };
  vi.mocked(rpc.getChatConversation).mockResolvedValue({ ...detail, turns: detail.turns!.map(item => item.id === id ? turn : item) });
  return { turn, event: { cursor: 1, turnId: id, sequence: 1, type: "turn.canceled", data: { status: "canceled" }, occurredAt: "2026-10-14T00:00:00Z" } };
}

function queuedInputDetail(): ChatConversationDetail {
  const turn = (id: string, messageId: string, status: ChatConversationTurn["status"], text: string): ChatConversationTurn => ({
    id, messageId, status, text, conversationId: "chat-serial", workspaceId: "platform-engineering", userId: "member", personalMemorySnapshotId: "snapshot", personalMemorySnapshotSha256: "a", requestSha256: "b", revision: 1, nextEventSequence: 1, createdAt: "2026-09-10T00:00:00Z", updatedAt: "2026-09-10T00:00:00Z",
  });
  return {
    conversation: { id: "chat-serial", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "串行会话", createdAt: "2026-09-10T00:00:00Z", updatedAt: "2026-09-10T00:00:00Z" },
    // 兼容旧服务返回的排队 Message；它不应被展示为已经发送。
    messages: [{ id: "message-first", conversationId: "chat-serial", role: "user", text: "第一条输入", createdAt: "2026-09-10T00:00:00Z" }, { id: "message-second", conversationId: "chat-serial", role: "user", text: "第二条输入", createdAt: "2026-09-10T00:00:01Z" }],
    turns: [turn("turn-first", "message-first", "running", "第一条输入"), turn("turn-second", "message-second", "queued", "第二条输入")],
  };
}

function platformAssistantChatDetail(status: ChatConversationTurn["status"] = "succeeded", conversationId = "platform-assistant-chat") {
  const detail = failedTurnDetail(conversationId, "platform-request", "@平台助手 创建知识库", []);
  const turn = detail.turns[0];
  turn.status = status;
  turn.instructions = { capturedAt: turn.createdAt, sources: [{ kind: "employee_assignment", id: platformAssistantEmployeeId, name: "平台助手", version: "1", enabled: true, content: "平台资源任务" }] };
  if (status === "succeeded") detail.messages.push({ id: "platform-reply", conversationId: detail.conversation.id, turnId: turn.id, role: "assistant", text: "知识库已创建。", createdAt: turn.createdAt });
  return detail;
}

function failedTurnDetail(conversationId: string, messageId: string, text: string, skillReferences: Array<{ capabilityId: string; releaseVersion: string; name?: string }>): ChatConversationDetail & { turns: ChatConversationTurn[] } {
  return {
    conversation: { id: conversationId, userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, runtimeId: "codex", title: "失败会话", createdAt: "2026-09-10T00:00:00Z", updatedAt: "2026-09-10T00:00:00Z" },
    messages: [{ id: messageId, conversationId, role: "user" as const, text, skillReferences, createdAt: "2026-09-10T00:00:00Z" }],
    turns: [{ id: "turn-failed", conversationId, workspaceId: "platform-engineering", userId: "member", messageId, personalMemorySnapshotId: "snapshot-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64), status: "failed" as const, failureCode: "runtime_failed", revision: 2, nextEventSequence: 2, text, createdAt: "2026-09-10T00:00:00Z", updatedAt: "2026-09-10T00:00:00Z" }],
  };
}

function LocationProbe() { const location = useLocation(); return <div data-testid="location">{location.pathname}{location.search}</div>; }

it.each([false, true])("协作成员执行期间保留派发身份（已有进度=%s）", async (withProgress) => {
  const stamp = "2026-09-18T03:05:20Z";
  vi.mocked(rpc.getChatConversation).mockResolvedValue({
    conversation: { id: "member-progress", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "成员审查", createdAt: stamp, updatedAt: stamp },
    messages: [{ id: "member-question", conversationId: "member-progress", turnId: "member-turn", role: "user", text: "请审查仓库", recipient: { kind: "role_agent", agentAssetId: "reviewer", sessionId: "reviewer-session", displayName: "代码审查员" }, createdAt: stamp }],
    turns: [{ id: "member-turn", conversationId: "member-progress", workspaceId: "platform-engineering", userId: "member", messageId: "member-question", status: "running", revision: 1, nextEventSequence: 3, createdAt: stamp, updatedAt: stamp } as ChatConversationTurn],
    events: withProgress ? [{ cursor: 1, turnId: "member-turn", sequence: 2, type: "agent.acp", data: { sequence: 1, kind: "message", text: "正在检查连接重试逻辑" }, occurredAt: stamp }] : [],
  });
  renderPage("/w/platform-engineering/chat?mode=agent&conversation=member-progress");
  expect((await screen.findByRole("button", { name: "停止" })).getAttribute("title")).toBe("代码审查员 正在执行，点击停止");
  if (withProgress) {
    const timeline = await screen.findByRole("article", { name: "代码审查员 实时执行" });
    expect(within(timeline).getByText("代码审查员")).toBeTruthy();
    expect(within(timeline).queryByText("正在检查连接重试逻辑")).toBeNull();
    const toggle = within(timeline).getByRole("button", { name: /成员过程/ });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    await userEvent.setup().click(toggle);
    expect(await within(timeline).findByText("正在检查连接重试逻辑")).toBeTruthy();
    expect(within(timeline).queryByText("Agent Bot")).toBeNull();
  } else {
    expect(screen.getAllByText("代码审查员").length).toBeGreaterThan(0);
  }
});

it("成员进度存在时仍保留最终具名回执与继续追问入口", async () => {
  const stamp = "2026-09-18T03:05:20Z";
  const identity = { kind: "role_agent" as const, agentAssetId: "reviewer", sessionId: "reviewer-session", displayName: "代码审查员" };
  vi.mocked(rpc.listMarketplaceAssets).mockResolvedValue([
    { id: "reviewer", name: "reviewer", displayName: "代码审查员", kind: "agent", status: "active", scope: "public", latestVersion: "1.0.0", releases: [{ version: "1.0.0", content: { agentKind: "fusion_managed_role", description: "", avatarPreset: "sphere-violet" } }] },
  ] as never);
  vi.mocked(rpc.getChatConversation).mockResolvedValue({
    conversation: { id: "member-done", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "成员审查", createdAt: stamp, updatedAt: stamp },
    messages: [
      { id: "member-question", conversationId: "member-done", turnId: "member-turn", role: "user", text: "请审查仓库", recipient: identity, createdAt: stamp },
      { id: "member-reply", conversationId: "member-done", turnId: "member-turn", role: "assistant", action: "role_agent_result", sender: identity, text: "最终审查结论", createdAt: stamp },
    ],
    turns: [{ id: "member-turn", conversationId: "member-done", workspaceId: "platform-engineering", userId: "member", messageId: "member-question", status: "succeeded", revision: 2, nextEventSequence: 4, createdAt: stamp, updatedAt: stamp } as ChatConversationTurn],
    events: [
      { cursor: 1, turnId: "member-turn", sequence: 1, type: "agent.acp", data: { kind: "tool", toolId: "review", title: "读取审查范围", status: "completed" }, occurredAt: stamp },
      { cursor: 2, turnId: "member-turn", sequence: 2, type: "agent.acp", data: { sequence: 1, kind: "message", text: "最终审查结论" }, occurredAt: stamp },
    ],
  });
  renderPage("/w/platform-engineering/chat?mode=agent&conversation=member-done");
  const result = await screen.findByRole("article", { name: "代码审查员 的结果" });
  expect(result.getAttribute("data-chat-layout")).toBe("slack");
  expect(result.querySelector('[data-slot="chat-reply-avatar"]')?.textContent).toBeDefined();
  expect(result.querySelector("header")?.textContent).toContain("代码审查员");
  expect(result.className).not.toContain("p-5");
  expect(await within(result).findByText("最终审查结论")).toBeTruthy();
  expect(screen.getAllByText("最终审查结论")).toHaveLength(1);
  await waitFor(() => expect(result.querySelector('[data-slot="chat-reply-avatar"] [data-avatar-preset]')?.getAttribute("data-avatar-preset")).toBe("sphere-violet"));
  const process = screen.getByRole("button", { name: /成员过程.*已完成/ });
  await userEvent.setup().click(process);
  expect(process.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("读取审查范围")).toBeTruthy();
  expect(screen.getAllByText("最终审查结论")).toHaveLength(1);
  expect(within(result).getByRole("button", { name: "继续追问" })).toBeTruthy();
  expect(screen.queryByText("代码审查员 正在执行此轮请求")).toBeNull();
});

it("成员结果已返回且过程无详情时不再保留过程外壳", async () => {
  const stamp = "2026-09-18T03:05:20Z";
  const identity = { kind: "role_agent" as const, agentAssetId: "reviewer", sessionId: "reviewer-session", displayName: "代码审查员" };
  vi.mocked(rpc.getChatConversation).mockResolvedValue({
    conversation: { id: "member-simple", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "成员答复", createdAt: stamp, updatedAt: stamp },
    messages: [
      { id: "member-question", conversationId: "member-simple", turnId: "member-turn", role: "user", text: "请审查仓库", recipient: identity, createdAt: stamp },
      { id: "member-reply", conversationId: "member-simple", turnId: "member-turn", role: "assistant", action: "role_agent_result", sender: identity, text: "直接结论", createdAt: stamp },
    ],
    turns: [{ id: "member-turn", conversationId: "member-simple", workspaceId: "platform-engineering", userId: "member", messageId: "member-question", status: "succeeded", revision: 2, nextEventSequence: 3, createdAt: stamp, updatedAt: stamp } as ChatConversationTurn],
    events: [{ cursor: 1, turnId: "member-turn", sequence: 1, type: "agent.acp", data: { kind: "message", text: "直接结论" }, occurredAt: stamp }],
  });
  renderPage("/w/platform-engineering/chat?mode=agent&conversation=member-simple");
  const result = await screen.findByRole("article", { name: "代码审查员 的结果" });
  expect(await within(result).findByText("直接结论")).toBeTruthy();
  expect(screen.queryByRole("button", { name: /成员过程/ })).toBeNull();
  expect(screen.getAllByText("直接结论")).toHaveLength(1);
});

it("成员过程默认收起但待处理权限自动可见", async () => {
  const stamp = "2026-09-18T03:05:20Z";
  vi.mocked(rpc.getChatConversation).mockResolvedValue({
    conversation: { id: "member-permission", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "成员权限", createdAt: stamp, updatedAt: stamp },
    messages: [{ id: "member-question", conversationId: "member-permission", role: "user", text: "请检查仓库", recipient: { kind: "role_agent", agentAssetId: "reviewer", sessionId: "reviewer-session", displayName: "代码审查员" }, createdAt: stamp }],
    turns: [{ id: "member-turn", conversationId: "member-permission", workspaceId: "platform-engineering", userId: "member", messageId: "member-question", status: "running", revision: 1, nextEventSequence: 2, createdAt: stamp, updatedAt: stamp } as ChatConversationTurn],
    events: [{ cursor: 1, turnId: "member-turn", sequence: 1, type: "agent.acp", data: { kind: "permission", permission: { id: "read-permission", title: "允许读取源码？", options: [{ id: "allow", name: "允许读取", kind: "allow_once" }] } }, occurredAt: stamp }],
  });
  renderPage("/w/platform-engineering/chat?mode=agent&conversation=member-permission");
  expect(await screen.findByRole("button", { name: "允许读取" })).toBeTruthy();
  expect(screen.getByRole("button", { name: /成员过程.*等待处理/ }).getAttribute("aria-expanded")).toBe("true");
});


describe("仅云端执行环境", () => {
  it.each(["", "&conversation=existing-machine"])("旧本机链接 %s 不加载会话或机器，不挂载输入框", async (suffix) => {
    renderPage(`/w/platform-engineering/chat?environment=machine:machine-a${suffix}`);
    expect(await screen.findByRole("alert")).toHaveProperty("textContent", expect.stringContaining("本地机器接入已停用"));
    expect(screen.getByRole("link", { name: "使用个人云电脑" }).getAttribute("href")).toBe("/w/platform-engineering/chat");
    expect(screen.queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull();
    expect(rpc.getChatConversation).not.toHaveBeenCalled();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  });
});

it("newDiscussion草稿与未创建主会话隔离，切换后分别恢复且不准备会话", async () => {
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient()}><MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&project=project-a&new=1"]}><Routes><Route path="/w/:workspaceId/chat" element={<WorkspaceChatDraftProvider><QuickChatWithNavigation /></WorkspaceChatDraftProvider>} /></Routes></MemoryRouter></QueryClientProvider>);
  await user.type(await screen.findByRole("textbox", { name: "描述要完成的工作" }), "主会话草稿");
  await user.click(screen.getByRole("button", { name: "更多操作: Project A" }));
  await user.click(screen.getByRole("menuitem", { name: "新建子讨论" }));
  const discussion = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  expect(readInputText(discussion)).toBe("");
  await user.type(discussion, "独立讨论草稿");
  await user.click(screen.getByRole("link", { name: "Project A" }));
  await waitFor(() => expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("主会话草稿"));
  await user.click(screen.getByRole("button", { name: "更多操作: Project A" }));
  await user.click(screen.getByRole("menuitem", { name: "新建子讨论" }));
  await waitFor(() => expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("独立讨论草稿"));
  expect(rpc.prepareChatConversation).not.toHaveBeenCalled();
  expect(rpc.sendChatMessage).not.toHaveBeenCalled();
});

it("普通讨论标签空ThreadID且fork谱系不同仍可聊，保留主草稿且不显示主会话标识", async () => {
  const user = userEvent.setup();
  const thread = { ...persistedThread(), kind: "discussion" as const, source: "user" as const, reviewStatus: undefined, objective: "" };
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [thread], total: 1 });
  vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => id === thread.id ? { ...persistedThreadChat(thread), conversation: { ...persistedThreadChat(thread).conversation, threadId: undefined, parentConversationId: "fork-source-discussion", projectRole: "discussion" }, messages: [{ id: "discussion-history", conversationId: thread.id, role: "assistant", text: "讨论历史保留", createdAt: "" }] } : { conversation: { id: "project-main", projectId: project.id, workspaceId: "platform-engineering", userId: "member", type: "agent_session", title: "主会话", createdAt: "", updatedAt: "" }, messages: [] });
  renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main", true);
  const main = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  await user.type(main, "保留主会话草稿");
  await openThreadFromOverview(user, thread.title);
  const panel = await screen.findByRole("tabpanel", { name: thread.title });
  await within(panel).findByText("讨论历史保留");
  await within(panel).findByRole("textbox", { name: "描述要完成的工作" });
  expect(readInputText(main)).toBe("保留主会话草稿");
  expect(within(panel).queryByText("主会话", { exact: true })).toBeNull();
  await user.click(screen.getByRole("tab", { name: "主会话" }));
  expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(main);
});

it("archived普通讨论没有ThreadID仍只读，不能发送或恢复队列", async () => {
  const user = userEvent.setup();
  const thread = { ...persistedThread(), kind: "discussion" as const, source: "user" as const, archived: true, reviewStatus: undefined };
  vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
  vi.mocked(rpc.getChatConversation).mockResolvedValue({ ...persistedThreadChat(thread), conversation: { ...persistedThreadChat(thread).conversation, threadId: undefined, projectRole: "discussion" }, messages: [{ id: "archived-history", conversationId: thread.id, role: "assistant", text: "已关闭讨论历史", createdAt: "" }], queue: { paused: true, revision: 1 } });
  renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=${thread.id}`, true);
  await screen.findByText("已关闭讨论历史");
  await waitFor(() => expect(projectAPI.getChatProjectThread).toHaveBeenCalledWith("platform-engineering", "project-a", thread.id, { kind: "cloud" }));
  const input = screen.queryByRole("textbox", { name: "描述要完成的工作" });
  if (input) await waitFor(() => expect(input.getAttribute("contenteditable") === "false" || input.hasAttribute("disabled") || input.getAttribute("aria-disabled") === "true").toBe(true));
  const resume = screen.queryByRole("button", { name: "继续队列" });
  if (resume) { expect(resume.hasAttribute("disabled")).toBe(true); await user.click(resume); }
  const send = screen.queryByRole("button", { name: /^(发送给助手|开始执行)$/ });
  if (send) expect(send.hasAttribute("disabled")).toBe(true);
  expect(rpc.sendChatMessage).not.toHaveBeenCalled();
  expect(rpc.controlChatQueue).not.toHaveBeenCalled();
});

it("主会话按每条历史消息的显式Thread关联打开标签，早期消息不误开最新Thread且保留主草稿", async () => {
  const user = userEvent.setup();
  const early = { ...persistedThread(), id: "early-discussion", title: "早期方案讨论", kind: "discussion" as const, source: "agent" as const, reviewStatus: undefined };
  const closed = { ...early, id: "closed-discussion", title: "已关闭验收讨论", archived: true };
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [early, closed], total: 2 });
  vi.mocked(projectAPI.getChatProjectThread).mockImplementation(async (_ws, _project, id) => id === early.id ? early : closed);
  const main: ChatConversationDetail = { conversation: { id: "project-main", projectId: project.id, workspaceId: project.workspaceId, userId: "member", type: "agent_session", runtimeId: "codex", title: "主会话", createdAt: "", updatedAt: "" }, messages: [
    { id: "early-result", conversationId: "project-main", role: "assistant", text: "早期方案已经派发", createdAt: "2026-10-20T00:00:01Z", threadReferences: [{ projectId: project.id, conversationId: early.id, relation: "dispatch", title: early.title }] },
    { id: "later-receipt", conversationId: "project-main", role: "system", action: "collaboration_receipt", text: "后来成员已完成汇报", createdAt: "2026-10-20T00:00:02Z", threadReferences: [{ projectId: project.id, conversationId: closed.id, relation: "receipt", title: closed.title }] },
    { id: "foreign-reference", conversationId: "project-main", role: "assistant", text: "不可信跨项目关联", createdAt: "2026-10-20T00:00:03Z", threadReferences: [{ projectId: "another-project", conversationId: "foreign-thread", relation: "dispatch", title: "错误项目Thread" }] },
    { id: "plain-result", conversationId: "project-main", role: "assistant", text: "文本提到 early-discussion 不代表关联", createdAt: "2026-10-20T00:00:04Z" },
  ] };
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => {
    if (id === "project-main") return main;
    const target = id === early.id ? early : closed;
    return { ...persistedThreadChat(target), conversation: { ...persistedThreadChat(target).conversation, threadId: undefined, projectRole: "discussion" }, messages: [{ id: `${target.id}-history`, conversationId: target.id, role: "assistant", text: `${target.title}历史正文`, createdAt: "" }] };
  });
  render(<QueryClientProvider client={new QueryClient()}><WorkspaceChatDraftProvider><MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main"]}><Routes><Route path="/w/:workspaceId/chat" element={<><WorkspaceChatPage /><LocationProbe /></>} /></Routes></MemoryRouter></WorkspaceChatDraftProvider></QueryClientProvider>);
  const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  await user.type(composer, "点击历史关联保留主草稿");
  const earlyButton = await screen.findByRole("button", { name: "查看 Thread：早期方案讨论" });
  expect(screen.getByRole("button", { name: "查看 Thread：已关闭验收讨论" }).closest('[data-chat-message-id="later-receipt"]')).toBeTruthy();
  expect(screen.queryByRole("button", { name: "查看 Thread：错误项目Thread" })).toBeNull();
  expect(screen.getAllByRole("button", { name: /^查看 Thread：/ })).toHaveLength(2);
  await user.click(earlyButton);
  const panel = await screen.findByRole("tabpanel", { name: early.title });
  await within(panel).findByText("早期方案讨论历史正文");
  expect(screen.getByTestId("location").textContent).toContain("conversation=project-main");
  expect(screen.getByTestId("location").textContent).toContain("thread=early-discussion");
  expect(readInputText(composer)).toBe("点击历史关联保留主草稿");
  await user.click(screen.getByRole("tab", { name: "主会话" }));
  await user.click(screen.getByRole("button", { name: "查看 Thread：已关闭验收讨论" }));
  const closedPanel = await screen.findByRole("tabpanel", { name: closed.title });
  await within(closedPanel).findByText("已关闭验收讨论历史正文");
  expect(screen.getByTestId("location").textContent).toContain("thread=closed-discussion");
  expect(screen.getByTestId("location").textContent).toContain("conversation=project-main");
  expect(within(closedPanel).queryByRole("textbox", { name: "描述要完成的工作" })).toBeNull();
  expect(readInputText(composer)).toBe("点击历史关联保留主草稿");
  expect(rpc.sendChatMessage).not.toHaveBeenCalled();
});

it("主会话ACP折叠同轮持久消息后仍读取显式Thread关联，缺标题时使用ID", async () => {
  const user = userEvent.setup();
  const thread = { ...persistedThread(), id: "acp-linked-discussion", title: "流式派发讨论", kind: "discussion" as const, source: "agent" as const, reviewStatus: undefined };
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [thread], total: 1 });
  vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
  const main: ChatConversationDetail = { conversation: { id: "project-main", projectId: project.id, workspaceId: project.workspaceId, userId: "member", type: "agent_session", runtimeId: "codex", title: "主会话", createdAt: "", updatedAt: "" }, messages: [
    { id: "acp-request", conversationId: "project-main", role: "user", text: "派发流式任务", createdAt: "2026-10-20T00:00:00Z" },
    { id: "acp-persisted-result", conversationId: "project-main", turnId: "linked-turn", role: "assistant", text: "被ACP折叠的持久正文", createdAt: "2026-10-20T00:00:01Z", threadReferences: [{ projectId: project.id, conversationId: thread.id, relation: "dispatch" }] },
  ], turns: [{ id: "linked-turn", conversationId: "project-main", workspaceId: project.workspaceId, userId: "member", messageId: "acp-request", personalMemorySnapshotId: "snapshot", personalMemorySnapshotSha256: "a", requestSha256: "b", status: "succeeded", revision: 1, nextEventSequence: 2, createdAt: "2026-10-20T00:00:00Z", updatedAt: "2026-10-20T00:00:01Z" }], events: [{ cursor: 1, turnId: "linked-turn", sequence: 1, type: "agent.acp", data: { kind: "message", text: "主Agent流式派发说明" }, occurredAt: "2026-10-20T00:00:01Z" }] };
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => id === "project-main" ? main : { ...persistedThreadChat(thread), conversation: { ...persistedThreadChat(thread).conversation, threadId: undefined, projectRole: "discussion" }, messages: [{ id: "acp-thread-reply", conversationId: thread.id, role: "assistant", text: "流式关联的真实讨论历史", createdAt: "" }] });
  render(<QueryClientProvider client={new QueryClient()}><WorkspaceChatDraftProvider><MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main"]}><Routes><Route path="/w/:workspaceId/chat" element={<><WorkspaceChatPage /><LocationProbe /></>} /></Routes></MemoryRouter></WorkspaceChatDraftProvider></QueryClientProvider>);
  const stream = await screen.findByText("主Agent流式派发说明");
  expect(screen.queryByText("被ACP折叠的持久正文")).toBeNull();
  const anchor = stream.closest<HTMLElement>('[data-chat-message-id="acp:linked-turn"]')!;
  await user.click(within(anchor).getByRole("button", { name: "查看 Thread：acp-linked-discussion" }));
  const panel = await screen.findByRole("tabpanel", { name: thread.title });
  await within(panel).findByText("流式关联的真实讨论历史");
  expect(screen.getByTestId("location").textContent).toContain("conversation=project-main");
  expect(screen.getByTestId("location").textContent).toContain("thread=acp-linked-discussion");
  expect(rpc.sendChatMessage).not.toHaveBeenCalled();
});

it.each([
  ...(["queued", "running", "succeeded", "failed"] as const).map(status => ({ status, action: "project_thread_failed" as const, text: "Thread 执行失败，请查看对应 Thread 的错误与完整记录。" })),
  { status: "succeeded" as const, action: "project_thread_reviewed" as const, text: "Thread 验收通过。" },
  { status: "running" as const, action: "project_thread_attention" as const, text: "较长时间未观察到 Thread 的新进展。执行仍在运行，建议人工检查对应 Thread。" },
])("主会话内部协调$status不转播过程、排队和计划，$action以助手身份保留真实Thread入口", async ({ status, action, text }) => {
  const user = userEvent.setup();
  const thread = persistedThread();
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [thread], total: 1 });
  vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
  const main: ChatConversationDetail = {
    conversation: { id: "project-main", projectId: project.id, workspaceId: project.workspaceId, userId: "member", type: "agent_session", runtimeId: "codex", title: "主会话", createdAt: "", updatedAt: "" },
    messages: [
      { id: "internal", conversationId: "project-main", role: "system", action: "project_thread_coordination", text: "长期未见进展的内部回执", createdAt: "2026-11-01T00:00:00Z" },
      { id: "internal-final", conversationId: "project-main", turnId: "coordination", role: "assistant", action: "project_thread_coordination", text: "检查后确认正常无需干预", createdAt: "2026-11-01T00:00:01Z" },
      { id: "attention", conversationId: "project-main", role: "system", action, text, createdAt: "2026-11-01T00:00:02Z", threadReferences: [{ projectId: project.id, conversationId: thread.id, relation: "receipt", title: thread.title }] },
    ],
    turns: [{ id: "coordination", conversationId: "project-main", workspaceId: project.workspaceId, userId: "member", messageId: "internal", status, revision: 1, nextEventSequence: 2, createdAt: "", updatedAt: "", text: "隐藏的执行提示" } as ChatConversationTurn],
    events: [
      { cursor: 1, turnId: "coordination", sequence: 1, type: "agent.acp", data: { kind: "message", text: "主Agent正在检查长任务" }, occurredAt: "2026-11-01T00:00:01Z" },
      { cursor: 2, turnId: "coordination", sequence: 2, type: "agent.acp", data: { kind: "plan", data: { entries: [{ content: "内部协调计划不可见", priority: "high", status: "in_progress" }] } }, occurredAt: "2026-11-01T00:00:01Z" },
      { cursor: 3, turnId: "coordination", sequence: 3, type: "turn.failed", data: { presentation: { reasoning: "内部失败思考不可见" } }, occurredAt: "2026-11-01T00:00:01Z" },
    ],
  };
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => id === "project-main" ? main : { ...persistedThreadChat(thread), messages: [{ id: "full-detail", conversationId: thread.id, role: "assistant", text: "Thread完整过程及错误证据", createdAt: "" }] });
  renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main", true);
  expect(await screen.findAllByText(text)).toHaveLength(1);
  for (const text of ["长期未见进展的内部回执", "检查后确认正常无需干预", "主Agent正在检查长任务", "隐藏的执行提示", "内部协调计划不可见", "内部失败思考不可见"]) expect(screen.queryByText(text)).toBeNull();
  expect(document.querySelector('[data-slot="chat-plan-dock"]')).toBeNull();
  expect(document.querySelector('[data-chat-message-id="internal"]')).toBeNull();
  expect(document.querySelector('[data-chat-message-id="acp:coordination"]')).toBeNull();
  const link = screen.getByRole("button", { name: `查看 Thread：${thread.title}` });
  const attentionRow = link.closest<HTMLElement>('[data-chat-message-id="attention"]');
  expect(attentionRow).toBeTruthy();
  expect(within(attentionRow!).getByText("SkyBot")).toBeTruthy();
  expect(within(attentionRow!).getByText("主会话")).toBeTruthy();
  expect(within(attentionRow!).queryByText("系统")).toBeNull();
  expect(attentionRow!.getAttribute("aria-label")).toBeNull();
  await user.click(link);
  const panel = await screen.findByRole("tabpanel", { name: thread.title });
  await within(panel).findByText("Thread完整过程及错误证据");
});

it("内部协调隐藏过程但保留真实权限选择与结构化决策，历史提问不泄漏执行提示", async () => {
  const user = userEvent.setup();
  const stamp = "2026-11-01T00:00:00Z";
  const turn = { id: "internal-turn", conversationId: "attention-main", workspaceId: "platform-engineering", userId: "member", messageId: "internal", status: "running", revision: 1, nextEventSequence: 4, createdAt: stamp, updatedAt: stamp, text: "内部执行提示不可见" } as ChatConversationTurn;
  vi.mocked(rpc.getChatConversation).mockResolvedValue({
    conversation: { id: "attention-main", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "主会话", createdAt: stamp, updatedAt: stamp },
    messages: [{ id: "internal", conversationId: "attention-main", role: "system", action: "project_thread_coordination", text: "普通诊断不用汇报", createdAt: stamp }],
    turns: [turn], events: [
      { cursor: 1, turnId: turn.id, sequence: 1, type: "agent.acp", data: { kind: "message", text: "检查后无需干预的长解释" }, occurredAt: stamp },
      { cursor: 2, turnId: turn.id, sequence: 2, type: "agent.acp", data: { kind: "permission", permission: { id: "allow-read", title: "授权读取验收证据？", options: [{ id: "allow-once", name: "允许一次", kind: "allow_once" }] } }, occurredAt: stamp },
      { cursor: 3, turnId: turn.id, sequence: 3, type: "question.updated", data: { id: "decision", revision: 1, state: "pending" }, occurredAt: stamp },
    ],
  });
  vi.mocked(rpc.listChatQuestions).mockResolvedValue([{ id: "decision", userId: "member", workspaceId: "platform-engineering", conversationId: "attention-main", turnId: turn.id, message: "需要你确定验收范围", schema: { type: "object", properties: { scope: { type: "string" } } }, state: "pending", waitState: "waiting", deliveryState: "pending", revision: 1, createdAt: stamp, expiresAt: "" }]);
  renderPage("/w/platform-engineering/chat?mode=agent&conversation=attention-main", true);
  await screen.findByText("需要你确定验收范围");
  await screen.findByText("授权读取验收证据？");
  for (const text of ["内部执行提示不可见", "普通诊断不用汇报", "检查后无需干预的长解释"]) expect(screen.queryByText(text)).toBeNull();
  await user.click(screen.getByRole("button", { name: "允许一次" }));
  await waitFor(() => expect(rpc.resolveChatSessionPermission).toHaveBeenCalled());
});


it("关闭保活讨论暂停正文Effect，重开保留同一编辑器、草稿并恢复订阅", async () => {
  const user = userEvent.setup();
  const thread = { ...persistedThread(), kind: "discussion" as const, source: "user" as const, reviewStatus: undefined, objective: "" };
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [thread], total: 1 });
  vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => id === thread.id ? { ...persistedThreadChat(thread), conversation: { ...persistedThreadChat(thread).conversation, threadId: undefined, projectRole: "discussion" } } : { conversation: { id: "project-main", projectId: project.id, workspaceId: "platform-engineering", userId: "member", type: "agent_session", title: "主会话", createdAt: "", updatedAt: "" }, messages: [] });
  const stops: Array<{ id: string; stopped: ReturnType<typeof vi.fn> }> = [];
  vi.mocked(rpc.subscribeToChat).mockImplementation((_ws, id) => { const stopped = vi.fn(); stops.push({ id, stopped }); return stopped; });
  renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main", true);
  const main = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  await user.type(main, "主草稿");
  const open = async () => {
    await openThreadFromOverview(user, thread.title);
  };
  await open();
  const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  await user.type(input, "讨论草稿");
  const stop = stops.filter(item => item.id === thread.id).at(-1)!;
  await user.click(screen.getByRole("button", { name: `关闭 ${thread.title} 标签` }));
  await waitFor(() => expect(stop.stopped).toHaveBeenCalledOnce());
  expect(input.isConnected).toBe(true);
  expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(main);
  expect(readInputText(main)).toBe("主草稿");
  const count = stops.filter(item => item.id === thread.id).length;
  await open();
  const restored = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  expect(restored).toBe(input);
  expect(readInputText(restored)).toBe("讨论草稿");
  await waitFor(() => expect(stops.filter(item => item.id === thread.id).length).toBeGreaterThan(count));
  expect(rpc.sendChatMessage).not.toHaveBeenCalled();
});


it("分页真实入口使用50条预算，来源历史与最近页隔离且返回保留编辑器草稿", async () => {
  const conversation = { id: "paged-chat", userId: "member", workspaceId: "platform-engineering", type: "agent_session" as const, runtimeId: "pi", title: "分页会话", createdAt: "", updatedAt: "" };
  const message = (id: string, text: string) => ({ id, conversationId: conversation.id, role: "user" as const, text, createdAt: "" });
  const metadata = { version: 1 as const, snapshotCursor: 100, pageMessageIds: ["recent"], hasOlderMessages: true, hasNewerMessages: false, nextBefore: { ordinal: 50, id: "recent" }, eventsComplete: true };
  const recent = { conversation, messages: [message("recent", "最近页正文")], turns: [], events: [], history: metadata };
  const source = { ...recent, messages: [message("source", "来源历史正文"), message("context", "活跃执行补充上下文")], history: { ...metadata, snapshotCursor: 150, pageMessageIds: ["source"], hasNewerMessages: true } };
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, _id, _env, query) => query?.messageId ? source : recent);
  const view = renderPage("/w/platform-engineering/chat?mode=agent&conversation=paged-chat&message=source", true);
  await screen.findByText("来源历史正文");
  expect(screen.queryByText("最近页正文")).toBeNull();
  expect(screen.getByRole("note").textContent).toBe("当前执行上下文");
  expect(rpc.getChatConversation).toHaveBeenCalledWith("platform-engineering", "paged-chat", { kind: "cloud" }, { limit: 50 }, expect.any(AbortSignal));
  expect(rpc.getChatConversation).toHaveBeenCalledWith("platform-engineering", "paged-chat", { kind: "cloud" }, { limit: 50, messageId: "source" }, expect.any(AbortSignal));
  expect(vi.mocked(rpc.subscribeToChat).mock.calls[0][2]).toBe(100);
  const subscription = vi.mocked(rpc.subscribeToChat).mock.calls[0];
  act(() => subscription[3]({ cursor: 101, sequence: 1, turnId: "live-turn", type: "agent.acp", data: { kind: "message", text: "实时正文" }, occurredAt: "" }));
  const cached = view.client.getQueriesData<ChatConversationDetail>({ queryKey: ["chat"] }).find(([, data]) => data?.conversation.id === "paged-chat")?.[1];
  expect(cached?.history?.liveCursor).toBe(101);
  const user = userEvent.setup();
  const input = screen.getByRole("textbox", { name: "描述要完成的工作" });
  await user.click(input); await user.keyboard("未发送分页草稿");
  await user.click(screen.getByRole("button", { name: "返回最新消息" }));
  await screen.findByText("最近页正文");
  expect(screen.queryByText("来源历史正文")).toBeNull();
  expect(screen.getByRole("textbox", { name: "描述要完成的工作" })).toBe(input);
  expect(readInputText(input)).toBe("未发送分页草稿");
  expect(rpc.sendChatMessage).not.toHaveBeenCalled();
});

it("连续在输入草稿通道输入第2..N字符时，消息流正文不发生重渲染或DOM改写", async () => {
  vi.mocked(rpc.getChatConversation).mockResolvedValue({
    conversation: { id: "chat-typing-isolation", userId: "member", workspaceId: "platform-engineering", type: "agent_session", title: "输入隔离", createdAt: "2026-09-16T00:00:00Z", updatedAt: "2026-09-16T00:00:00Z" },
    messages: [{ id: "m-1", conversationId: "chat-typing-isolation", role: "assistant", text: "稳定消息流正文", createdAt: "2026-09-16T00:00:01Z" }],
  });
  let renderedSiblings = 0;
  function SiblingRenderProbe() {
    renderedSiblings++;
    return null;
  }
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const user = userEvent.setup();
  const view = render(
    <QueryClientProvider client={client}>
      <WorkspaceChatDraftProvider>
        <MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&conversation=chat-typing-isolation"]}>
          <Routes>
            <Route
              path="/w/:workspaceId/chat"
              element={<><WorkspaceChatPage /><SiblingRenderProbe /></>}
            />
          </Routes>
        </MemoryRouter>
      </WorkspaceChatDraftProvider>
    </QueryClientProvider>,
  );

  await screen.findByText("稳定消息流正文");
  await waitFor(() => expect(view.container.querySelector('[data-slot="chat-markdown"]')).toBeTruthy());
  const messageNode = view.container.querySelector('[data-chat-message-id="m-1"]');
  expect(messageNode).toBeTruthy();
  const streamContent = view.container.querySelector('[data-slot="chat-message-content"]')!;
  let streamMutations = 0;
  const observer = new MutationObserver((records) => { streamMutations += records.length; });
  observer.observe(streamContent, { childList: true, subtree: true, characterData: true });

  const composer = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  const beforeTyping = renderedSiblings;
  await user.type(composer, "abcdef");
  expect(readInputText(composer)).toBe("abcdef");
  expect(renderedSiblings).toBe(beforeTyping);
  expect(view.container.querySelector('[data-chat-message-id="m-1"]')).toBe(messageNode);
  expect(streamMutations).toBe(0);
  observer.disconnect();
});

it("项目主会话存在待办时渲染单张聚合 A2UI 卡片并可切换任务总览，无待办时不渲染", async () => {
  const user = userEvent.setup();
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
  vi.mocked(rpc.getChatConversation).mockResolvedValue({
    conversation: { id: "project-main", projectId: project.id, userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "项目主会话", createdAt: "", updatedAt: "" },
    messages: [{ id: "main-req", conversationId: "project-main", role: "user", text: "推进网关任务", createdAt: "" }],
  });

  // 无待办时不渲染卡片
  const emptyView = renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main", true);
  await screen.findByRole("tab", { name: "任务总览" });
  expect(emptyView.container.querySelector('[data-slot="project-main-a2ui-card"]')).toBeNull();
  emptyView.unmount();

  // 存在待审批与待验收 Thread 时主会话流内出现聚合 A2UI 卡片，并可直达任务总览
  const reviewThread = { ...persistedThread(), id: "th-review", title: "网关限流单测", reviewStatus: "pending" as const, overview: { boardColumn: "review" as const, reviewState: "pending" as const } };
  const approvalThread = { ...persistedThread(), id: "th-approval", title: "连接池监控埋点", reviewStatus: undefined };
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [approvalThread, reviewThread], total: 2 });
  vi.mocked(projectAPI.listChatProjectDispatches).mockResolvedValue([
    { id: "op-1", workspaceId: "platform-engineering", projectId: project.id, parentConversationId: "project-main", threadId: approvalThread.id, workItemId: "wi-1", operationRevision: 1, revision: 2, requestSha256: "a".repeat(64), phase: "awaiting_approval", title: "连接池监控埋点", objective: "新增监控指标", runtimeId: "codex" },
  ]);

  const view = renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main", true);
  const card = await waitFor(() => {
    const node = view.container.querySelector('[data-slot="project-main-a2ui-card"]') as HTMLElement | null;
    expect(node).toBeTruthy();
    return node!;
  });
  expect(within(card).getByText("待你处理 · 剩余 2 项")).toBeTruthy();
  await user.click(within(card).getByRole("button", { name: "任务总览" }));
  const overviewTab = screen.getByRole("tab", { name: "任务总览" });
  expect(overviewTab.getAttribute("aria-selected")).toBe("true");
  expect(await screen.findByRole("tabpanel", { name: "任务总览" })).toBeTruthy();
});

it("休眠时打开已缓存会话秒开历史且零自动唤醒，直接发送通过 Outbox 入队唤醒", async () => {
  const user = userEvent.setup();
  const ready = (await rpc.listDevelopmentEnvironments())[0];
  const cachedDetail: ChatConversationDetail = {
    conversation: { id: "chat-cold-hit", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "冷态秒开会话", createdAt: "2026-11-24T00:00:00Z", updatedAt: "2026-11-24T00:01:00Z" },
    messages: [
      { id: "m-old-u", conversationId: "chat-cold-hit", role: "user", text: "上次排查到哪里了？", createdAt: "2026-11-24T00:00:00Z" },
      { id: "m-old-a", conversationId: "chat-cold-hit", role: "assistant", text: "上次已定位到数据库连接池上限。", turnId: "t-old", createdAt: "2026-11-24T00:00:10Z" },
    ],
    turns: [
      { id: "t-old", conversationId: "chat-cold-hit", workspaceId: "platform-engineering", userId: "member", messageId: "m-old-u", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha256:old", status: "succeeded", revision: 2, nextEventSequence: 1, createdAt: "2026-11-24T00:00:00Z", updatedAt: "2026-11-24T00:00:10Z" },
    ],
    history: { version: 1, hasOlderMessages: false, hasNewerMessages: false, pageMessageIds: ["m-old-u", "m-old-a"], eventsComplete: true, snapshotCursor: 5, liveCursor: 5, sourceEpoch: "epoch-cold-1" },
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValueOnce(cachedDetail);
  const first = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-cold-hit");
  await screen.findByText("上次已定位到数据库连接池上限。");
  await new Promise((resolve) => setTimeout(resolve, 40));
  first.unmount();

  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...ready, ready: false, status: "stopped", desiredState: "stopped" }]);
  vi.mocked(rpc.startDevelopmentEnvironment).mockClear();
  vi.mocked(rpc.getChatConversation).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));
  vi.mocked(rpc.sendChatMessage).mockResolvedValueOnce({
    conversation: { id: "chat-cold-hit", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "", createdAt: "2026-11-24T00:02:00Z", updatedAt: "2026-11-24T00:02:00Z" },
    messages: [
      { id: "m-new-u", conversationId: "chat-cold-hit", role: "user", text: "把上限调到 50", turnId: "t-new", createdAt: "2026-11-24T00:02:00Z", deliveredAt: "2026-11-24T00:02:00Z" },
    ],
    turns: [
      { id: "t-new", conversationId: "chat-cold-hit", workspaceId: "platform-engineering", userId: "member", messageId: "m-new-u", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha256:new", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-24T00:02:00Z", updatedAt: "2026-11-24T00:02:00Z" },
    ],
    events: [{ cursor: 1, sequence: 1, turnId: "t-new", type: "turn.accepted", data: { status: "queued" }, occurredAt: "2026-11-24T00:02:00Z" }],
  });

  renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-cold-hit");
  expect(await screen.findByText("上次已定位到数据库连接池上限。")).toBeTruthy();
  expect(await screen.findByRole("button", { name: "云端工作站 · 已休眠" })).toBeTruthy();
  expect(screen.queryByText(/当前显示本地历史记录/)).toBeNull();
  expect(screen.queryByText(/个人云电脑已休眠/)).toBeNull();
  expect(rpc.startDevelopmentEnvironment).not.toHaveBeenCalled();

  const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  await user.type(input, "把上限调到 50");
  await user.click(screen.getByRole("button", { name: "发送给助手" }));
  await screen.findByText("把上限调到 50");
  await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalled());
  expect(vi.mocked(rpc.sendChatMessage).mock.calls[0]?.[1]).toBe("把上限调到 50");
});

it("休眠时本地缓存会话即使未补齐历史事件也不阻塞发送，发出后左下角即时显示唤醒中", async () => {
  const user = userEvent.setup();
  const ready = (await rpc.listDevelopmentEnvironments())[0];
  const incompleteCachedDetail: ChatConversationDetail = {
    conversation: { id: "chat-cold-incomplete", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "未补齐事件会话", createdAt: "2026-11-25T00:00:00Z", updatedAt: "2026-11-25T00:01:00Z" },
    messages: [
      { id: "m-inc-u", conversationId: "chat-cold-incomplete", role: "user", text: "上次上下文还在吗？", createdAt: "2026-11-25T00:00:00Z" },
      { id: "m-inc-a", conversationId: "chat-cold-incomplete", role: "assistant", text: "已在等待后续指令。", turnId: "t-inc", createdAt: "2026-11-25T00:00:10Z" },
    ],
    turns: [
      { id: "t-inc", conversationId: "chat-cold-incomplete", workspaceId: "platform-engineering", userId: "member", messageId: "m-inc-u", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha256:inc", status: "succeeded", revision: 2, nextEventSequence: 4, createdAt: "2026-11-25T00:00:00Z", updatedAt: "2026-11-25T00:00:10Z" },
    ],
    events: [],
    history: { version: 1, hasOlderMessages: false, hasNewerMessages: false, pageMessageIds: ["m-inc-u", "m-inc-a"], eventsComplete: false, snapshotCursor: 5, liveCursor: 5, sourceEpoch: "epoch-inc-1" },
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValueOnce(incompleteCachedDetail);
  vi.mocked(rpc.getChatEventHistory).mockRejectedValueOnce(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));
  const first = renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-cold-incomplete");
  await screen.findByText("已在等待后续指令。");
  await new Promise((resolve) => setTimeout(resolve, 40));
  first.unmount();

  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...ready, ready: false, status: "stopped", desiredState: "stopped" }]);
  vi.mocked(rpc.startDevelopmentEnvironment).mockClear();
  vi.mocked(rpc.getChatEventHistory).mockClear();
  vi.mocked(rpc.getChatEventHistory).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));
  vi.mocked(rpc.getChatConversation).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));
  vi.mocked(rpc.sendChatMessage).mockResolvedValueOnce({
    conversation: { id: "chat-cold-incomplete", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "", createdAt: "2026-11-25T00:02:00Z", updatedAt: "2026-11-25T00:02:00Z" },
    messages: [
      { id: "m-inc-new", conversationId: "chat-cold-incomplete", role: "user", text: "优化 skills", turnId: "t-inc-new", createdAt: "2026-11-25T00:02:00Z", deliveredAt: "2026-11-25T00:02:00Z" },
    ],
    turns: [
      { id: "t-inc-new", conversationId: "chat-cold-incomplete", workspaceId: "platform-engineering", userId: "member", messageId: "m-inc-new", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha256:inc-new", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-25T00:02:00Z", updatedAt: "2026-11-25T00:02:00Z" },
    ],
    events: [{ cursor: 1, sequence: 1, turnId: "t-inc-new", type: "turn.accepted", data: { status: "queued" }, occurredAt: "2026-11-25T00:02:00Z" }],
  });

  renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-cold-incomplete");
  expect(await screen.findByText("已在等待后续指令。")).toBeTruthy();
  const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  await user.type(input, "优化 skills");
  await new Promise((resolve) => setTimeout(resolve, 350));
  expect(rpc.startDevelopmentEnvironment).not.toHaveBeenCalled();
  expect(rpc.getChatEventHistory).not.toHaveBeenCalled();
  expect(screen.queryByText(/事件同步失败/)).toBeNull();
  expect(screen.getByRole("button", { name: "云端工作站 · 已休眠" })).toBeTruthy();

  const sendButton = screen.getByRole("button", { name: "发送给助手" }) as HTMLButtonElement;
  expect(sendButton.disabled).toBe(false);
  const envCallsBeforeSend = vi.mocked(rpc.listDevelopmentEnvironments).mock.calls.length;
  await user.click(sendButton);
  await screen.findByText("优化 skills");
  await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalled());
  expect(await screen.findByRole("button", { name: "云端工作站 · 唤醒中" })).toBeTruthy();
  await waitFor(() => expect(vi.mocked(rpc.listDevelopmentEnvironments).mock.calls.length).toBeGreaterThan(envCallsBeforeSend));
}, 15_000);

it("SSE 热路径流式增量期间零触发本地写盘，仅在 Turn 终态落盘检查点", async () => {
  const saveSpy = vi.spyOn(LocalChatStoreClient.prototype, "saveConversationSnapshot");
  let pushEvent: ((event: ChatConversationEvent) => void) | undefined;
  vi.mocked(rpc.subscribeToChat).mockImplementation((_w, _c, _cursor, onEvent) => {
    pushEvent = onEvent;
    return () => {};
  });
  const baseDetail: ChatConversationDetail = {
    conversation: { id: "chat-stream-1", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "流式性能测试", createdAt: "2026-11-24T00:00:00Z", updatedAt: "2026-11-24T00:00:00Z" },
    messages: [{ id: "m-s-1", conversationId: "chat-stream-1", role: "user", text: "输出长日志", createdAt: "2026-11-24T00:00:00Z", deliveredAt: "2026-11-24T00:00:00Z" }],
    turns: [{ id: "t-s-1", conversationId: "chat-stream-1", workspaceId: "platform-engineering", userId: "member", messageId: "m-s-1", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha256:s", status: "running", revision: 1, nextEventSequence: 2, createdAt: "2026-11-24T00:00:00Z", updatedAt: "2026-11-24T00:00:00Z" }],
    events: [{ turnId: "t-s-1", sequence: 1, cursor: 1, type: "turn.running", data: {}, occurredAt: "2026-11-24T00:00:00Z" }],
    history: { version: 1, hasOlderMessages: false, hasNewerMessages: false, pageMessageIds: ["m-s-1"], eventsComplete: true, snapshotCursor: 1, liveCursor: 1, sourceEpoch: "epoch-stream-1" },
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValue(baseDetail);

  renderPage("/w/platform-engineering/chat?mode=agent&conversation=chat-stream-1");
  await screen.findByText("输出长日志");
  await waitFor(() => expect(saveSpy).toHaveBeenCalledTimes(1));
  saveSpy.mockClear();

  await act(async () => {
    for (let i = 2; i <= 21; i++) {
      pushEvent?.({
        turnId: "t-s-1",
        sequence: i,
        cursor: i,
        type: "agent.acp",
        data: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: `chunk-${i} ` } },
        occurredAt: "2026-11-24T00:00:01Z",
      });
    }
    await new Promise((resolve) => setTimeout(resolve, 60));
  });
  expect(saveSpy).toHaveBeenCalledTimes(0);

  vi.mocked(rpc.getChatConversation).mockResolvedValue({
    ...baseDetail,
    messages: [
      ...baseDetail.messages,
      { id: "m-s-2", conversationId: "chat-stream-1", role: "assistant", text: "流式输出完成", turnId: "t-s-1", createdAt: "2026-11-24T00:00:02Z" },
    ],
    turns: [{ ...baseDetail.turns![0]!, status: "succeeded", revision: 2, nextEventSequence: 23, updatedAt: "2026-11-24T00:00:02Z" }],
    history: { version: 1, hasOlderMessages: false, hasNewerMessages: false, pageMessageIds: ["m-s-1", "m-s-2"], eventsComplete: true, snapshotCursor: 22, liveCursor: 22, sourceEpoch: "epoch-stream-1" },
  });
  await act(async () => {
    pushEvent?.({
      turnId: "t-s-1",
      sequence: 22,
      cursor: 22,
      type: "turn.succeeded",
      data: {},
      occurredAt: "2026-11-24T00:00:02Z",
    });
  });
  await waitFor(() => expect(saveSpy).toHaveBeenCalledTimes(1));
});

it("主会话公开渲染 project_thread_summary，并以共享 workbench 升级内联交接状态卡与跳转", async () => {
  const user = userEvent.setup();
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
  const runningThread: ChatProjectThread = {
    ...persistedThread(),
    id: "thread-run",
    title: "重构流式解析器",
    activeTurnCount: 1,
    lastTurnStatus: "running",
    overview: {
      executionState: "running",
      boardColumn: "progress",
      progress: { summary: "正在补充单元测试", sourceRef: "execution/1", kind: "execution", occurredAt: "2026-11-24T00:00:00Z" },
    },
  };
  const doneThread: ChatProjectThread = {
    ...persistedThread(),
    id: "thread-done",
    title: "梳理架构文档",
    reviewStatus: "accepted",
    overview: {
      executionState: "succeeded",
      reviewState: "accepted",
      boardColumn: "done",
      progress: { summary: "交付已形成，等待核验", sourceRef: "delivery/1", kind: "delivery", occurredAt: "2026-11-24T00:00:00Z" },
      latestDelivery: {
        id: "del-done",
        digest: "sha-done",
        threadId: "thread-done",
        turnId: "turn-done",
        summary: "已补齐架构文档与关键边界说明。",
        hasRepositoryChanges: false,
        executionStatus: "succeeded",
        executionGeneration: 1,
        requirementsRevision: 1,
        verification: [{ name: "execution", status: "passed" }],
        createdAt: "2026-11-24T00:00:00Z",
      },
    },
  };
  vi.mocked(workbenchAPI.getProjectWorkbenchSnapshot).mockResolvedValue(
    workbenchSnapshot(
      { workspaceId: "platform-engineering", projectId: project.id, parentConversationId: "project-main", environment: { kind: "cloud" } },
      [runningThread, doneThread],
    ),
  );
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [runningThread, doneThread], total: 2 });
  vi.mocked(projectAPI.getChatProjectThread).mockImplementation(async (_ws, _proj, id) => (id === doneThread.id ? doneThread : runningThread));
  const main: ChatConversationDetail = {
    conversation: { id: "project-main", projectId: project.id, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "主会话", createdAt: "", updatedAt: "" },
    messages: [
      { id: "coord-src", conversationId: "project-main", turnId: "coord-turn", role: "system", action: "project_thread_coordination", text: "内部协调触发消息", createdAt: "2026-11-24T00:00:00Z" },
      { id: "coord-hidden", conversationId: "project-main", turnId: "coord-turn", role: "assistant", action: "project_thread_coordination", text: "内部协调草稿结论", createdAt: "2026-11-24T00:00:01Z" },
      {
        id: "summary-public",
        conversationId: "project-main",
        turnId: "coord-turn",
        role: "assistant",
        action: "project_thread_summary",
        text: "只读调研已自动完成，流式解析器正在补充单测。",
        createdAt: "2026-11-24T00:00:02Z",
        threadReferences: [
          { projectId: project.id, conversationId: runningThread.id, relation: "dispatch", title: runningThread.title },
          { projectId: project.id, conversationId: doneThread.id, relation: "receipt", title: doneThread.title },
        ],
      },
    ],
    turns: [{ id: "coord-turn", conversationId: "project-main", workspaceId: "platform-engineering", userId: "member", messageId: "coord-src", status: "succeeded", revision: 1, nextEventSequence: 2, createdAt: "", updatedAt: "" } as ChatConversationTurn],
    events: [{ cursor: 1, turnId: "coord-turn", sequence: 1, type: "agent.acp", data: { kind: "message", text: "内部协调思考过程" }, occurredAt: "2026-11-24T00:00:01Z" }],
  };
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) =>
    id === "project-main"
      ? main
      : { ...persistedThreadChat(runningThread), messages: [{ id: "child-msg", conversationId: runningThread.id, role: "assistant", text: "子 Thread 实时输出", createdAt: "" }] },
  );

  renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main", true);
  expect(await screen.findByText("只读调研已自动完成，流式解析器正在补充单测。")).toBeTruthy();
  expect(screen.queryByText("内部协调触发消息")).toBeNull();
  expect(screen.queryByText("内部协调草稿结论")).toBeNull();
  expect(screen.queryByText("内部协调思考过程")).toBeNull();

  const runCard = await screen.findByRole("button", { name: "查看 Thread：重构流式解析器" });
  expect(within(runCard).getByText("正在补充单元测试")).toBeTruthy();
  expect(within(runCard).getByText("运行中")).toBeTruthy();

  const doneCard = screen.getByRole("button", { name: "查看 Thread：梳理架构文档" });
  expect(within(doneCard).queryByText("交付已形成，等待核验")).toBeNull();
  expect(within(doneCard).getByText("已补齐架构文档与关键边界说明。")).toBeTruthy();
  expect(within(doneCard).getByText("已完成")).toBeTruthy();

  await user.click(runCard);
  const threadPanel = await screen.findByRole("tabpanel", { name: runningThread.title });
  await within(threadPanel).findByText("子 Thread 实时输出");
});

it("方案A去重：待办Thread降为紧凑跳转胶囊并折叠重复失败通知，已总结Thread折叠验收通过气泡", async () => {
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: "project-main" }], total: 1 });
  const failedThread: ChatProjectThread = {
    ...persistedThread("failed"),
    id: "thread-fail-a",
    title: "评估 skills 项目优化方向",
    lastTurnStatus: "failed",
    overview: {
      executionState: "failed",
      boardColumn: "blocked",
      progress: { summary: "等待核对", sourceRef: "turn:agent-turn-caeb746b/event:5", kind: "execution", occurredAt: "2026-11-26T02:49:00Z" },
      blocker: { owner: "user", reason: "执行结果需要核对", nextAction: "检查执行证据并安排后续处理" },
    },
  };
  const doneThread: ChatProjectThread = {
    ...persistedThread(),
    id: "thread-done-a",
    title: "独立全面审查 skills 仓库优化点",
    reviewStatus: "accepted",
    overview: {
      executionState: "succeeded",
      reviewState: "accepted",
      boardColumn: "done",
      latestDelivery: {
        id: "del-done-a",
        digest: "sha-done-a",
        threadId: "thread-done-a",
        turnId: "turn-done-a",
        summary: "已输出只读优化建议清单。",
        hasRepositoryChanges: false,
        executionStatus: "succeeded",
        executionGeneration: 1,
        requirementsRevision: 1,
        verification: [{ name: "execution", status: "passed" }],
        createdAt: "2026-11-26T02:38:00Z",
      },
    },
  };
  vi.mocked(workbenchAPI.getProjectWorkbenchSnapshot).mockResolvedValue(
    workbenchSnapshot(
      { workspaceId: "platform-engineering", projectId: project.id, parentConversationId: "project-main", environment: { kind: "cloud" } },
      [failedThread, doneThread],
    ),
  );
  vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [failedThread, doneThread], total: 2 });
  vi.mocked(projectAPI.getChatProjectThread).mockImplementation(async (_ws, _proj, id) => (id === doneThread.id ? doneThread : failedThread));
  const main: ChatConversationDetail = {
    conversation: { id: "project-main", projectId: project.id, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "主会话", createdAt: "", updatedAt: "" },
    messages: [
      {
        id: "dispatch-fail",
        conversationId: "project-main",
        role: "assistant",
        text: "已安排整体检查，正在等待调查结果。",
        createdAt: "2026-11-26T02:49:00Z",
        threadReferences: [{ projectId: project.id, conversationId: failedThread.id, relation: "dispatch", title: failedThread.title }],
      },
      {
        id: "failed-notice-dup",
        conversationId: "project-main",
        role: "system",
        action: "project_thread_failed",
        text: "Thread 执行失败，请查看对应 Thread 的错误与完整记录。",
        createdAt: "2026-11-26T02:51:00Z",
        threadReferences: [{ projectId: project.id, conversationId: failedThread.id, relation: "receipt", title: failedThread.title }],
      },
      {
        id: "dispatch-done",
        conversationId: "project-main",
        role: "assistant",
        text: "已新建独立子 Thread 做只读审查。",
        createdAt: "2026-11-26T02:35:00Z",
        threadReferences: [{ projectId: project.id, conversationId: doneThread.id, relation: "dispatch", title: doneThread.title }],
      },
      {
        id: "reviewed-notice-dup",
        conversationId: "project-main",
        role: "system",
        action: "project_thread_reviewed",
        text: "Thread 验收通过。",
        createdAt: "2026-11-26T02:38:00Z",
        threadReferences: [{ projectId: project.id, conversationId: doneThread.id, relation: "receipt", title: doneThread.title }],
      },
      {
        id: "summary-done",
        conversationId: "project-main",
        role: "assistant",
        action: "project_thread_summary",
        text: "只读审查已完成总结，请查阅优先建议。",
        createdAt: "2026-11-26T02:38:05Z",
        threadReferences: [{ projectId: project.id, conversationId: doneThread.id, relation: "receipt", title: doneThread.title }],
      },
    ],
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValue(main);

  renderPage("/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main", true);

  await screen.findByText("只读审查已完成总结，请查阅优先建议。");
  // 聊天记录和工作台派发分别加载，待办就绪后再核对整页的去重结果。
  await waitFor(() => expect(document.querySelector('[data-slot="project-main-a2ui-card"]')).toBeTruthy());
  // 冗余单行失败与验收通知已被折叠，不再重复出现
  expect(screen.queryByText("Thread 执行失败，请查看对应 Thread 的错误与完整记录。")).toBeNull();
  expect(screen.queryByText("Thread 验收通过。")).toBeNull();

  // 失败 Thread 的上方派发处降噪为紧凑跳转胶囊（无红色「执行失败」徽章）
  const dispatchFailMsg = document.querySelector<HTMLElement>('[data-chat-message-id="dispatch-fail"]')!;
  const compactFailLink = within(dispatchFailMsg).getByRole("button", { name: `查看 Thread：${failedThread.title}` });
  expect(compactFailLink.dataset.threadLinkCompact).toBe("true");
  expect(within(compactFailLink).queryByText("执行失败")).toBeNull();

  // 已完成 Thread 在派发处降为紧凑胶囊，而在总结消息下保留唯一一张完整「已完成」卡片
  const dispatchDoneMsg = document.querySelector<HTMLElement>('[data-chat-message-id="dispatch-done"]')!;
  const compactDoneLink = within(dispatchDoneMsg).getByRole("button", { name: `查看 Thread：${doneThread.title}` });
  expect(compactDoneLink.dataset.threadLinkCompact).toBe("true");
  expect(within(compactDoneLink).queryByText("已完成")).toBeNull();

  const summaryDoneMsg = document.querySelector<HTMLElement>('[data-chat-message-id="summary-done"]')!;
  const fullDoneCard = within(summaryDoneMsg).getByRole("button", { name: `查看 Thread：${doneThread.title}` });
  expect(fullDoneCard.dataset.threadLinkCompact).toBeUndefined();
  expect(within(fullDoneCard).getByText("已完成")).toBeTruthy();
  expect(within(fullDoneCard).getByText("已输出只读优化建议清单。")).toBeTruthy();

  // 底部待办卡片使用「待办」徽章，独占展示失败详情且不外露 turn:.../event:...
  const a2uiCard = document.querySelector<HTMLElement>('[data-slot="project-main-a2ui-card"]')!;
  expect(a2uiCard).toBeTruthy();
  expect(within(a2uiCard).getByText("执行结果需要核对")).toBeTruthy();
  expect(within(a2uiCard).getByText("检查执行证据并安排后续处理")).toBeTruthy();
  expect(screen.queryByText(/turn:agent-turn-caeb746b/)).toBeNull();
  expect(screen.getAllByText("待办").length).toBeGreaterThanOrEqual(1);
  expect(screen.queryByText("A2UI")).toBeNull();
});

it.each(["quick", "project_main"] as const)("休眠态发送消息全程保留历史助手消息同一 DOM 实例且不闪出准备遮罩（%s）", async (mode) => {
  const user = userEvent.setup();
  const ready = (await rpc.listDevelopmentEnvironments())[0];
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0];
  const convId = mode === "project_main" ? "project-main" : "chat-quick-cold";
  if (mode === "project_main") {
    vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: convId }], total: 1 });
  }
  const initialHistory: ChatConversationDetail = {
    conversation: {
      id: convId,
      userId: "member",
      workspaceId: "platform-engineering",
      ...(mode === "project_main" ? { projectId: project.id, projectRole: "main" as const } : {}),
      type: "agent_session",
      runtimeId: "pi",
      title: "项目分析对话",
      createdAt: "2026-11-28T10:00:00Z",
      updatedAt: "2026-11-28T10:40:00Z",
    },
    messages: [
      { id: "m-hist-u", conversationId: convId, role: "user", text: "你分析下这个项目主要是做什么", createdAt: "2026-11-28T10:40:00Z" },
      { id: "m-hist-a", conversationId: convId, role: "assistant", text: "这个项目 LoopForge 是一个 AI 软件交付工作台。", turnId: "t-hist-1", contentRevision: 1, createdAt: "2026-11-28T10:40:10Z" },
    ],
    turns: [
      { id: "t-hist-1", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-hist-u", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha-hist-1", status: "succeeded", revision: 2, nextEventSequence: 4, createdAt: "2026-11-28T10:40:00Z", updatedAt: "2026-11-28T10:40:10Z" },
    ],
    events: [{ cursor: 40, sequence: 4, turnId: "t-hist-1", type: "turn.succeeded", data: { status: "succeeded" }, occurredAt: "2026-11-28T10:40:10Z" }],
    history: { version: 1, hasOlderMessages: false, hasNewerMessages: false, pageMessageIds: ["m-hist-u", "m-hist-a"], eventsComplete: true, snapshotCursor: 40, liveCursor: 40, sourceEpoch: "epoch-seam-1" },
  };

  vi.mocked(rpc.getChatConversation).mockResolvedValueOnce(initialHistory);
  const first = renderPage(
    mode === "project_main"
      ? `/w/platform-engineering/chat?mode=agent&project=${project.id}&conversation=${convId}`
      : `/w/platform-engineering/chat?mode=agent&conversation=${convId}`,
  );
  await screen.findByText("这个项目 LoopForge 是一个 AI 软件交付工作台。");
  await new Promise((resolve) => setTimeout(resolve, 40));
  first.unmount();

  const coldSynthetic: ChatConversationDetail = {
    conversation: {
      id: convId,
      userId: "member",
      workspaceId: "platform-engineering",
      ...(mode === "project_main" ? { projectId: project.id, projectRole: "main" as const } : {}),
      type: "agent_session",
      runtimeId: "pi",
      title: "",
      createdAt: "2026-11-28T11:40:00Z",
      updatedAt: "2026-11-28T11:40:00Z",
    },
    messages: [
      {
        id: "m-wake-u",
        conversationId: convId,
        role: "user",
        text: "他有什么特别好的点吗？",
        turnId: "t-wake-2",
        ...(mode === "project_main"
          ? { action: "main_input" as const, mainInput: { id: "mi-2", messageId: "m-wake-u", turnId: "t-wake-2", state: "received" as const, createdAt: "2026-11-28T11:40:00Z", updatedAt: "2026-11-28T11:40:00Z" } }
          : {}),
        createdAt: "2026-11-28T11:40:00Z",
        deliveredAt: "2026-11-28T11:40:00Z",
      },
    ],
    turns: [
      { id: "t-wake-2", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-wake-u", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha-wake-2", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-28T11:40:00Z", updatedAt: "2026-11-28T11:40:00Z" },
    ],
    events: [{ cursor: 1, sequence: 1, turnId: "t-wake-2", type: "turn.accepted", data: { status: "queued" }, occurredAt: "2026-11-28T11:40:00Z" }],
  };

  const stopped = { ...ready, ready: false, status: "stopped" as const, desiredState: "stopped" as const };
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
  vi.mocked(rpc.getChatConversation).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));
  let resolveSend!: (detail: ChatConversationDetail) => void;
  vi.mocked(rpc.sendChatMessage).mockImplementationOnce(() => new Promise((resolve) => { resolveSend = resolve; }));

  const page = renderPage(
    mode === "project_main"
      ? `/w/platform-engineering/chat?mode=agent&project=${project.id}&conversation=${convId}`
      : `/w/platform-engineering/chat?mode=agent&conversation=${convId}`,
  );

  const previousAssistantText = await screen.findByText("这个项目 LoopForge 是一个 AI 软件交付工作台。");
  const previousAssistantNode = previousAssistantText.closest("[data-chat-message-id]")!;
  expect(previousAssistantNode).toBeTruthy();

  const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  await user.type(input, "他有什么特别好的点吗？");
  await user.click(screen.getByRole("button", { name: "发送给助手" }));

  // 1. Outbox 乐观上屏：历史助手消息保留，新消息进入流中。
  await screen.findByText("他有什么特别好的点吗？");
  expect(previousAssistantNode.isConnected).toBe(true);
  expect(screen.queryByRole("region", { name: "待发送队列" })).toBeNull();

  // 2. 服务端返回真实冷态单消息 202 快照，并伴随唤醒期 getChatConversation 轮询返回同一单消息快照。
  vi.mocked(rpc.getChatConversation).mockResolvedValue(coldSynthetic);
  await act(async () => { resolveSend(coldSynthetic); });
  await act(async () => { await page.client.invalidateQueries({ queryKey: ["chat", "platform-engineering", convId] }); });

  expect(previousAssistantNode.isConnected).toBe(true);
  expect(screen.getByText("这个项目 LoopForge 是一个 AI 软件交付工作台。")).toBeTruthy();
  expect(screen.getByText("他有什么特别好的点吗？")).toBeTruthy();
  expect(screen.queryByRole("region", { name: "待发送队列" })).toBeNull();

  // 3. 沙箱切换 ready 且 getChatConversationPreparation 处于首次 pending：不应闪出「准备会话资源」遮罩，原 DOM 实例保持连接。
  let resolvePrep: ((value: Awaited<ReturnType<typeof preparationApi.getChatConversationPreparation>>) => void) | undefined;
  vi.mocked(preparationApi.getChatConversationPreparation).mockImplementationOnce(() => new Promise((resolve) => { resolvePrep = resolve; }));
  await act(async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([ready]);
    page.client.setQueryData(["personal-development-environment"], [ready]);
  });
  await waitFor(() => expect(resolvePrep).toBeTypeOf("function"));
  expect(screen.queryByRole("heading", { name: "准备会话资源" })).toBeNull();
  expect(previousAssistantNode.isConnected).toBe(true);

  // 4. 准备完成且真实分页快照返回最终助手回答：历史消息与新回答平滑共存。
  const finalPaged: ChatConversationDetail = {
    ...initialHistory,
    messages: [
      ...initialHistory.messages,
      coldSynthetic.messages[0]!,
      { id: "m-wake-a", conversationId: convId, role: "assistant", text: "它有规范驱动和隔离审查两个突出亮点。", turnId: "t-wake-2", contentRevision: 1, createdAt: "2026-11-28T11:40:08Z" },
    ],
    turns: [
      ...initialHistory.turns!,
      { ...coldSynthetic.turns![0]!, status: "succeeded", revision: 3 },
    ],
    events: [],
    history: { version: 1, hasOlderMessages: false, hasNewerMessages: false, pageMessageIds: ["m-hist-u", "m-hist-a", "m-wake-u", "m-wake-a"], eventsComplete: true, snapshotCursor: 45, liveCursor: 45, sourceEpoch: "epoch-seam-1" },
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValue(finalPaged);
  await act(async () => {
    resolvePrep!({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] });
    await page.client.invalidateQueries({ queryKey: ["chat", "platform-engineering", convId] });
  });

  await screen.findByText("它有规范驱动和隔离审查两个突出亮点。");
  expect(previousAssistantNode.isConnected).toBe(true);
  expect(screen.getByText("这个项目 LoopForge 是一个 AI 软件交付工作台。")).toBeTruthy();
});

it("休眠会话本地缓存残留未完结 queued Turn 且服务端返回 503 时展示冷态横幅，不显示假唤醒或停止按钮", async () => {
  const ready = (await rpc.listDevelopmentEnvironments())[0];
  const convId = "chat-dormant-turn";
  const dormantDetail: ChatConversationDetail = {
    conversation: {
      id: convId,
      userId: "member",
      workspaceId: "platform-engineering",
      type: "agent_session",
      runtimeId: "pi",
      title: "休眠残留 Turn 会话",
      createdAt: "2026-11-28T10:00:00Z",
      updatedAt: "2026-11-28T11:48:10Z",
    },
    messages: [
      { id: "m-d-a0", conversationId: convId, role: "assistant", text: "仓库概览已整理完成。", turnId: "t-d-0", createdAt: "2026-11-28T10:00:05Z" },
      { id: "m-d-u1", conversationId: convId, role: "user", text: "他有什么特别好的点吗？", turnId: "t-d-1", createdAt: "2026-11-28T11:48:09Z", deliveredAt: "2026-11-28T11:48:09Z" },
    ],
    turns: [
      { id: "t-d-0", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-d-u0", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha-0", status: "succeeded", revision: 2, nextEventSequence: 2, createdAt: "2026-11-28T10:00:00Z", updatedAt: "2026-11-28T10:00:05Z" },
      { id: "t-d-1", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-d-u1", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha-1", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-28T11:48:09Z", updatedAt: "2026-11-28T11:48:09Z" },
    ],
    history: {
      version: 1,
      hasOlderMessages: false,
      hasNewerMessages: false,
      pageMessageIds: ["m-d-a0", "m-d-u1"],
      eventsComplete: true,
      snapshotCursor: 20,
      liveCursor: 20,
      sourceEpoch: "epoch-dormant-1",
    },
  };

  vi.mocked(rpc.getChatConversation).mockResolvedValueOnce(dormantDetail);
  const first = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  await screen.findByText("仓库概览已整理完成。");
  await new Promise((resolve) => setTimeout(resolve, 40));
  first.unmount();

  const stopped = { ...ready, ready: false, status: "stopped" as const, desiredState: "stopped" as const };
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
  vi.mocked(rpc.getChatConversation).mockClear();
  vi.mocked(rpc.getChatConversation).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));

  renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  await screen.findByText("仓库概览已整理完成。");
  expect(await screen.findByRole("button", { name: "云端工作站 · 已休眠" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "云端工作站 · 唤醒中" })).toBeNull();
  expect(screen.queryByText(/当前显示本地历史记录/)).toBeNull();
  expect(screen.queryByText(/正在后台无感唤醒个人云电脑/)).toBeNull();
  expect(screen.queryByRole("button", { name: "停止" })).toBeNull();
  expect(screen.getByRole("button", { name: "发送给助手" })).toBeTruthy();
  const callsAfterHydration = vi.mocked(rpc.getChatConversation).mock.calls.length;
  await new Promise((resolve) => setTimeout(resolve, 1_700));
  expect(vi.mocked(rpc.getChatConversation).mock.calls.length).toBe(callsAfterHydration);
});

it("generation 递增不清空同云电脑本地缓存，且 503 先于 >80ms 本地水合返回时不闪烁停止空态", async () => {
  const baseEnv = (await rpc.listDevelopmentEnvironments())[0]!;
  const envGen27 = { ...baseEnv, id: "env-stable-1", generation: 27 };
  const envGen28 = { ...baseEnv, id: "env-stable-1", generation: 28 };
  const convA = "chat-cold-gen-keep";
  const convB = "chat-cold-gen-other";

  const makeCached = (id: string, text: string): ChatConversationDetail => ({
    conversation: {
      id,
      userId: "member",
      workspaceId: "platform-engineering",
      type: "agent_session",
      runtimeId: "pi",
      title: id,
      createdAt: "2026-11-28T10:00:00Z",
      updatedAt: "2026-11-28T11:48:10Z",
    },
    messages: [
      { id: `${id}-u1`, conversationId: id, role: "user", text: "之前问的问题", turnId: `${id}-t1`, createdAt: "2026-11-28T10:00:00Z" },
      { id: `${id}-a1`, conversationId: id, role: "assistant", text, turnId: `${id}-t1`, createdAt: "2026-11-28T10:00:05Z" },
    ],
    turns: [
      { id: `${id}-t1`, conversationId: id, workspaceId: "platform-engineering", userId: "member", messageId: `${id}-u1`, personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha-1", status: "succeeded", revision: 2, nextEventSequence: 2, createdAt: "2026-11-28T10:00:00Z", updatedAt: "2026-11-28T10:00:05Z" },
    ],
    history: {
      version: 1,
      hasOlderMessages: false,
      hasNewerMessages: false,
      pageMessageIds: [`${id}-u1`, `${id}-a1`],
      eventsComplete: true,
      snapshotCursor: 20,
      liveCursor: 20,
      sourceEpoch: "epoch-stable-1",
    },
  });

  // 1. 在 generation=27 时缓存会话 A；随后在同 id 的 generation=28 下保存会话 B，不应清空会话 A。
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([envGen27]);
  vi.mocked(rpc.getChatConversation).mockResolvedValueOnce(makeCached(convA, "会话 A 缓存正文仍然保留。"));
  const first = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convA}`);
  await screen.findByText("会话 A 缓存正文仍然保留。");
  await new Promise((resolve) => setTimeout(resolve, 40));
  first.unmount();

  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([envGen28]);
  vi.mocked(rpc.getChatConversation).mockResolvedValueOnce(makeCached(convB, "会话 B 最新正文。"));
  const second = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convB}`);
  await screen.findByText("会话 B 最新正文。");
  await new Promise((resolve) => setTimeout(resolve, 40));
  second.unmount();

  // 2. 休眠后 hard refresh 回到会话 A：服务端立即返回 503，而本地水合延迟 120ms (> 80ms)。
  const stoppedEnv = { ...envGen28, ready: false, status: "stopped" as const, desiredState: "stopped" as const };
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stoppedEnv]);
  vi.mocked(rpc.getChatConversation).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));
  const origHydrate = LocalChatStoreClient.prototype.hydrateConversation;
  const hydrateSpy = vi.spyOn(LocalChatStoreClient.prototype, "hydrateConversation").mockImplementation(async function (this: LocalChatStoreClient, ...args) {
    await new Promise((resolve) => setTimeout(resolve, 120));
    return origHydrate.apply(this, args);
  });

  try {
    renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convA}`);
    await new Promise((resolve) => setTimeout(resolve, 40));
    expect(screen.queryByText("个人云电脑已停止")).toBeNull();
    await screen.findByText("会话 A 缓存正文仍然保留。");
    expect(await screen.findByRole("button", { name: "云端工作站 · 已休眠" })).toBeTruthy();
    expect(screen.queryByText(/个人云电脑已休眠/)).toBeNull();
    expect(screen.queryByText(/当前显示本地历史记录/)).toBeNull();
  } finally {
    hydrateSpy.mockRestore();
  }
});

it("冷态唤醒就绪后交接期 preparation 返回 environment/workspace preparing 时不闪出准备遮罩且轮询就绪", async () => {
  const ready = (await rpc.listDevelopmentEnvironments())[0]!;
  const stopped = { ...ready, ready: false, status: "stopped" as const, desiredState: "stopped" as const };
  const convId = "chat-cold-handoff-preparing";
  const initialHistory: ChatConversationDetail = {
    conversation: {
      id: convId,
      userId: "member",
      workspaceId: "platform-engineering",
      type: "agent_session",
      runtimeId: "pi",
      title: "冷唤醒交接测试",
      createdAt: "2026-11-29T06:00:00Z",
      updatedAt: "2026-11-29T06:00:10Z",
    },
    messages: [
      { id: "m-h0-u", conversationId: convId, role: "user", text: "之前的问题", turnId: "t-h0", createdAt: "2026-11-29T06:00:00Z" },
      { id: "m-h0-a", conversationId: convId, role: "assistant", text: "冷态历史消息始终保持可见。", turnId: "t-h0", createdAt: "2026-11-29T06:00:05Z" },
    ],
    turns: [
      { id: "t-h0", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-h0-u", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha-h0", status: "succeeded", revision: 2, nextEventSequence: 2, createdAt: "2026-11-29T06:00:00Z", updatedAt: "2026-11-29T06:00:05Z" },
    ],
    history: {
      version: 1,
      hasOlderMessages: false,
      hasNewerMessages: false,
      pageMessageIds: ["m-h0-u", "m-h0-a"],
      eventsComplete: true,
      snapshotCursor: 10,
      liveCursor: 10,
      sourceEpoch: "epoch-handoff-1",
    },
  };
  const baseResources = [
    { id: "environment", kind: "environment" as const, name: "environment", state: "ready" as const },
    { id: "workspace", kind: "workspace" as const, name: "workspace", state: "ready" as const },
  ];

  // 先挂载一次就绪会话以写入本地历史，再切回休眠态模拟冷态重开。
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([ready]);
  vi.mocked(rpc.getChatConversation).mockResolvedValue(initialHistory);
  const first = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  const firstAssistant = await screen.findByText("冷态历史消息始终保持可见。");
  expect(firstAssistant).toBeTruthy();
  await new Promise((resolve) => setTimeout(resolve, 40));
  first.unmount();

  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
  vi.mocked(rpc.getChatConversation).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "unavailable", null));
  const page = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  const coldMsg = await screen.findByText("冷态历史消息始终保持可见。");
  const coldMsgNode = coldMsg.closest("[data-chat-message-id]")!;
  expect(coldMsgNode).toBeTruthy();

  // 沙箱刚就绪但后端仍处于唤醒交接窗口（state=preparing, environment=ready, workspace=running）
  vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({
    state: "preparing",
    resources: [baseResources[0]!, { ...baseResources[1]!, state: "running" }],
  });
  vi.mocked(rpc.getChatConversation).mockResolvedValue(initialHistory);
  await act(async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([ready]);
    page.client.setQueryData(["personal-development-environment"], [ready]);
  });
  await waitFor(() => expect(preparationApi.getChatConversationPreparation).toHaveBeenCalled());
  expect(screen.queryByRole("heading", { name: "准备会话资源" })).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(coldMsgNode.isConnected).toBe(true);

  // 转交完成后轮询转为 ready
  vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({
    state: "ready",
    resources: baseResources,
  });
  await act(async () => {
    await page.client.invalidateQueries({ queryKey: ["chat-conversation-preparation"] });
  });
  await waitFor(() => expect(screen.queryByRole("heading", { name: "准备会话资源" })).toBeNull());
  expect(coldMsgNode.isConnected).toBe(true);
});

it("休眠缓存会话在不刷新页面的情况下手动唤醒并就绪后，自动连接 subscribeToChat 实时接收审批事件", async () => {
  const ready = (await rpc.listDevelopmentEnvironments())[0]!;
  const stopped = { ...ready, ready: false, status: "stopped" as const, desiredState: "stopped" as const };
  const convId = "chat-cold-manual-wake-sse";
  const initialHistory: ChatConversationDetail = {
    conversation: {
      id: convId,
      userId: "member",
      workspaceId: "platform-engineering",
      type: "agent_session",
      runtimeId: "pi",
      title: "手动唤醒 SSE 回归测试",
      createdAt: "2026-11-29T07:00:00Z",
      updatedAt: "2026-11-29T07:00:10Z",
    },
    messages: [
      { id: "m-mw-u0", conversationId: convId, role: "user", text: "第一轮消息", turnId: "t-mw-0", createdAt: "2026-11-29T07:00:00Z" },
      { id: "m-mw-a0", conversationId: convId, role: "assistant", text: "第一轮已完成，可随时唤醒继续。", turnId: "t-mw-0", createdAt: "2026-11-29T07:00:05Z" },
    ],
    turns: [
      { id: "t-mw-0", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-mw-u0", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha-mw-0", status: "succeeded", revision: 2, nextEventSequence: 2, createdAt: "2026-11-29T07:00:00Z", updatedAt: "2026-11-29T07:00:05Z" },
    ],
    history: {
      version: 1,
      hasOlderMessages: false,
      hasNewerMessages: false,
      pageMessageIds: ["m-mw-u0", "m-mw-a0"],
      eventsComplete: true,
      snapshotCursor: 10,
      liveCursor: 10,
      sourceEpoch: "epoch-mw-1",
    },
  };

  // 先挂载一次以写入本地 IndexedDB 历史缓存，再卸载并回到休眠态打开同一会话。
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([ready]);
  vi.mocked(rpc.getChatConversation).mockResolvedValue(initialHistory);
  const first = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  await screen.findByText("第一轮已完成，可随时唤醒继续。");
  await new Promise((resolve) => setTimeout(resolve, 40));
  first.unmount();

  vi.mocked(rpc.subscribeToChat).mockClear();
  let pushLiveEvent: ((event: ChatConversationEvent) => void) | undefined;
  vi.mocked(rpc.subscribeToChat).mockImplementation((_w, id, _cursor, onEvent) => {
    if (id === convId) pushLiveEvent = onEvent;
    return () => {};
  });
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
  vi.mocked(rpc.getChatConversation).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "unavailable", null));

  const page = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  await screen.findByText("第一轮已完成，可随时唤醒继续。");
  expect(await screen.findByRole("button", { name: "云端工作站 · 已休眠" })).toBeTruthy();
  expect(vi.mocked(rpc.subscribeToChat).mock.calls.filter((call) => call[1] === convId)).toHaveLength(0);

  // 不刷新页面直接手动唤醒并就绪：应自动建立 subscribeToChat SSE 订阅。
  const nextTurn = {
    id: "t-mw-1",
    conversationId: convId,
    workspaceId: "platform-engineering",
    userId: "member",
    messageId: "m-mw-u1",
    personalMemorySnapshotId: "",
    personalMemorySnapshotSha256: "",
    requestSha256: "sha-mw-1",
    status: "running" as const,
    revision: 1,
    nextEventSequence: 2,
    createdAt: "2026-11-29T07:05:00Z",
    updatedAt: "2026-11-29T07:05:00Z",
  };
  const nextSnapshot: ChatConversationDetail = {
    ...initialHistory,
    messages: [
      ...initialHistory.messages,
      { id: "m-mw-u1", conversationId: convId, role: "user", text: "删除临时文件", turnId: nextTurn.id, createdAt: "2026-11-29T07:05:00Z" },
    ],
    turns: [...initialHistory.turns!, nextTurn],
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValue(nextSnapshot);
  await act(async () => {
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([ready]);
    page.client.setQueryData(["personal-development-environment"], [ready]);
  });
  await waitFor(() => expect(pushLiveEvent).toBeTypeOf("function"));

  await act(async () => {
    await page.client.invalidateQueries({ queryKey: ["chat", "platform-engineering", convId] });
  });
  await screen.findByText("删除临时文件");

  await act(async () => {
    pushLiveEvent!({
      cursor: 11,
      turnId: nextTurn.id,
      sequence: 1,
      type: "agent.acp",
      data: {
        kind: "permission",
        permission: {
          id: "perm-mw-1",
          title: "允许删除文件？",
          options: [{ id: "allow-once", name: "Allow once", kind: "allow_once" }],
        },
      },
      occurredAt: "2026-11-29T07:05:01Z",
    });
  });
  expect(await screen.findByRole("button", { name: "允许一次" })).toBeTruthy();
});

it("agent_session 已完成轮次带 nativeSequence 仍保留唯一执行详情，运行中 local_connector_exec__v1 注入实时 stdoutTail", { timeout: 20_000 }, async () => {
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const user = userEvent.setup();
    const baseEnv = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...baseEnv, tier: "companion" }]);

    const statusSpy = vi.spyOn(localConnectorApi, "getLocalConnectorStatus").mockResolvedValue({
      environmentTier: "companion",
      state: "online",
      paired: true,
      online: true,
      revision: 1,
      dispatchedDirectories: [{ id: "dir-loop", path: "/Users/alice/Github/LoopForge", label: "LoopForge", branch: "main" }],
    });
    const jobsSpy = vi.spyOn(localConnectorApi, "listLocalConnectorJobs").mockResolvedValue({
      jobs: [
        {
          jobId: "job-live-1",
          workspaceId: "platform-engineering",
          conversationId: "chat-live-local-exec",
          turnId: "turn-live",
          command: "go",
          args: ["test", "./cmd/agentflow"],
          directoryId: "dir-loop",
          state: "running",
          exitCode: 0,
          stdoutTail: "ok\tgithub.com/apigo/loopforge/cmd/agentflow\t0.42s",
          stderrTail: "",
          errorMessage: "",
          createdAt: "2026-11-29T10:00:00Z",
          updatedAt: "2026-11-29T10:00:02Z",
        },
      ],
    });

    try {
      const convCompleted = "chat-native-seq-detail";
      vi.mocked(rpc.getChatConversation).mockResolvedValue({
        conversation: {
          id: convCompleted,
          userId: "member",
          workspaceId: "platform-engineering",
          type: "agent_session",
          runtimeId: "pi",
          title: "nativeSequence 执行详情",
          createdAt: "2026-11-29T09:00:00Z",
          updatedAt: "2026-11-29T09:00:05Z",
        },
        messages: [
          { id: "m-ns-u", conversationId: convCompleted, role: "user", text: "运行编译", turnId: "turn-done", createdAt: "2026-11-29T09:00:00Z" },
          { id: "m-ns-a", conversationId: convCompleted, role: "assistant", text: "编译已完成。", turnId: "turn-done", nativeSequence: 10, createdAt: "2026-11-29T09:00:05Z" },
        ],
        turns: [
          { id: "turn-done", conversationId: convCompleted, workspaceId: "platform-engineering", userId: "member", messageId: "m-ns-u", status: "succeeded", createdAt: "2026-11-29T09:00:00Z", updatedAt: "2026-11-29T09:00:05Z" } as ChatConversationTurn,
        ],
        events: [
          {
            cursor: 1,
            sequence: 1,
            turnId: "turn-done",
            type: "agent.acp",
            occurredAt: "2026-11-29T09:00:01Z",
            data: {
              kind: "tool",
              toolId: "tool-exec-done",
              title: "local_connector_exec__v1",
              status: "completed",
              data: { input: JSON.stringify({ command: "make", args: ["build"] }), content: "built 7 binaries" },
            },
          },
        ],
      });

      const first = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convCompleted}`);
      await screen.findByText("编译已完成。");
      expect(screen.getAllByRole("button", { name: "执行详情" })).toHaveLength(1);
      await user.click(screen.getByRole("button", { name: "执行详情" }));
      const drawer = await screen.findByRole("complementary", { name: "执行详情" });
      await user.click(within(drawer).getByRole("button", { name: "local_connector_exec__v1 · 已完成" }));
      expect(drawer.textContent).toMatch(/"command"\s*:\s*"make"/);
      expect(within(drawer).getByText("built 7 binaries")).toBeTruthy();
      first.unmount();

      const convRunning = "chat-live-local-exec";
      vi.mocked(rpc.getChatConversation).mockResolvedValue({
        conversation: {
          id: convRunning,
          userId: "member",
          workspaceId: "platform-engineering",
          type: "agent_session",
          runtimeId: "pi",
          title: "运行中实时输出",
          createdAt: "2026-11-29T10:00:00Z",
          updatedAt: "2026-11-29T10:00:01Z",
        },
        messages: [
          { id: "m-live-u", conversationId: convRunning, role: "user", text: "运行单测", turnId: "turn-live", createdAt: "2026-11-29T10:00:00Z" },
        ],
        turns: [
          { id: "turn-live", conversationId: convRunning, workspaceId: "platform-engineering", userId: "member", messageId: "m-live-u", status: "running", createdAt: "2026-11-29T10:00:00Z", updatedAt: "2026-11-29T10:00:01Z" } as ChatConversationTurn,
        ],
        events: [
          {
            cursor: 1,
            sequence: 1,
            turnId: "turn-live",
            type: "agent.acp",
            occurredAt: "2026-11-29T10:00:01Z",
            data: {
              kind: "tool",
              toolId: "tool-exec-live",
              title: "local_connector_exec__v1",
              status: "running",
              data: { input: JSON.stringify({ command: "go", args: ["test", "./cmd/agentflow"] }) },
            },
          },
        ],
      });

      renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convRunning}`);
      await user.click(await screen.findByRole("button", { name: "执行详情" }));
      const liveDrawer = await screen.findByRole("complementary", { name: "执行详情" });
      await user.click(within(liveDrawer).getByRole("button", { name: "local_connector_exec__v1 · 执行中" }));
      expect(await within(liveDrawer).findByText(/ok\s+github\.com\/apigo\/loopforge\/cmd\/agentflow\s+0\.42s/)).toBeTruthy();
      expect(within(liveDrawer).queryByText("等待工具输出")).toBeNull();
    } finally {
      statusSpy.mockRestore();
      jobsSpy.mockRestore();
    }
  });

  it("执行详情打开时点击顶部工作区按钮一次切换为本机工作区", { timeout: 20_000 }, async () => {
    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const user = userEvent.setup();
    const baseEnv = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...baseEnv, tier: "companion" }]);

    const statusSpy = vi.spyOn(localConnectorApi, "getLocalConnectorStatus").mockResolvedValue({
      environmentTier: "companion",
      state: "online",
      paired: true,
      online: true,
      revision: 1,
      dispatchedDirectories: [{ id: "dir-loop", path: "/Users/alice/Github/LoopForge", label: "LoopForge", branch: "main" }],
    });
    const filesSpy = vi.spyOn(localConnectorApi, "listLocalConnectorFiles").mockResolvedValue({
      directoryId: "dir-loop",
      path: "",
      truncated: false,
      files: [{ path: "go.mod", name: "go.mod", kind: "file", size: 64, updatedAt: "2026-11-29T09:00:00Z" }],
    });

    try {
      const convId = "chat-switch-detail-workspace";
      vi.mocked(rpc.getChatConversation).mockResolvedValue({
        conversation: {
          id: convId,
          userId: "member",
          workspaceId: "platform-engineering",
          type: "agent_session",
          runtimeId: "pi",
          title: "切换工作区测试",
          createdAt: "2026-11-29T09:00:00Z",
          updatedAt: "2026-11-29T09:00:05Z",
        },
        messages: [
          { id: "m-sw-u", conversationId: convId, role: "user", text: "检查状态", turnId: "turn-sw", createdAt: "2026-11-29T09:00:00Z" },
          { id: "m-sw-a", conversationId: convId, role: "assistant", text: "完成检查。", turnId: "turn-sw", nativeSequence: 3, createdAt: "2026-11-29T09:00:05Z" },
        ],
        turns: [
          { id: "turn-sw", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-sw-u", status: "succeeded", createdAt: "2026-11-29T09:00:00Z", updatedAt: "2026-11-29T09:00:05Z" } as ChatConversationTurn,
        ],
        events: [
          {
            cursor: 1,
            sequence: 1,
            turnId: "turn-sw",
            type: "agent.acp",
            occurredAt: "2026-11-29T09:00:01Z",
            data: { kind: "tool", toolId: "tool-sw", title: "local_connector_exec__v1", status: "completed" },
          },
        ],
      });

      renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
      await user.click(await screen.findByRole("button", { name: "执行详情" }));
      expect(await screen.findByRole("complementary", { name: "执行详情" })).toBeTruthy();

      await user.click(screen.getByRole("button", { name: "工作区" }));
      expect(await screen.findByLabelText("本机工作区")).toBeTruthy();
      expect(await screen.findByText("go.mod")).toBeTruthy();
      expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
    } finally {
      statusSpy.mockRestore();
      filesSpy.mockRestore();
    }
  });

  it("Companion 模式子讨论打开运行实况时通过本机连接器查询 Changes，不调用云端 listSessionRepositories", { timeout: 20_000 }, async () => {
    const user = userEvent.setup();
    const baseEnv = (await rpc.listDevelopmentEnvironments())[0];
    vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...baseEnv, tier: "companion" }]);

    const statusSpy = vi.spyOn(localConnectorApi, "getLocalConnectorStatus").mockResolvedValue({
      environmentTier: "companion",
      state: "online",
      paired: true,
      online: true,
      revision: 1,
      dispatchedDirectories: [{ id: "dir-loop", path: "/Users/alice/Github/LoopForge", label: "LoopForge", branch: "main" }],
    });
    const changesSpy = vi.spyOn(localConnectorApi, "getLocalConnectorGitChanges").mockResolvedValue({
      isGitRepository: true,
      branch: "main",
      head: "abcdef12",
      truncated: false,
      files: [{ path: "cmd/agentflow/cli.go", status: "modified" }],
    });

    try {
      const thread = persistedThread();
      vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [thread], total: 1 });
      vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
      vi.mocked(rpc.getChatConversation).mockResolvedValue(persistedThreadChat(thread));
      await prepareThreadProjectFixture(thread);

      renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=${thread.id}`);
      await user.click(await screen.findByRole("button", { name: /运行实况/ }));
      const live = await screen.findByRole("dialog", { name: "运行实况" });
      await waitFor(() => expect(changesSpy).toHaveBeenCalledWith("dir-loop"));
      expect(await within(live).findByText("1 个文件")).toBeTruthy();
      expect(rpc.listSessionRepositories).not.toHaveBeenCalled();
    } finally {
      statusSpy.mockRestore();
      changesSpy.mockRestore();
    }
  });

it("冷态（stopped）直开子 Thread 展示立即唤醒入口且不自动唤醒、不调用 getRoleAgentState；点击立即唤醒并在就绪后自动恢复", { timeout: 20_000 }, async () => {
  const user = userEvent.setup();
  const ready = (await rpc.listDevelopmentEnvironments())[0]!;
  const stopped = { ...ready, ready: false, status: "stopped" as const, desiredState: "stopped" as const };
  const starting = { ...stopped, status: "starting" as const, desiredState: "running" as const };
  const thread = persistedThread();

  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([stopped]);
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({
    items: [{
      id: "project-a", userId: "member", workspaceId: "platform-engineering",
      name: "Project A", rootPath: "/workspace/projects/a", instructions: "",
      mainConversationId: "project-main", revision: 1, archived: false, createdAt: "", updatedAt: "",
    }],
    total: 1,
  });
  vi.mocked(projectAPI.getChatProjectThread).mockRejectedValue(
    new ApiClientError(503, "chat.agent_server_unavailable", "开发机暂不可用", null),
  );
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_w, id) => {
    if (id === thread.id) throw new ApiClientError(503, "chat.agent_server_unavailable", "开发机暂不可用", null);
    return {
      conversation: { id: "project-main", projectId: "project-a", workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "pi", title: "主会话", createdAt: "", updatedAt: "" },
      messages: [],
    };
  });
  vi.mocked(rpc.startDevelopmentEnvironment).mockResolvedValue(starting);

  const { client } = renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=project-main&panel=threads&thread=${thread.id}`);
  const wakeBtn = await screen.findByRole("button", { name: "立即唤醒" });
  expect(wakeBtn).toBeTruthy();
  expect(rpc.startDevelopmentEnvironment).not.toHaveBeenCalled();
  expect(rpc.getRoleAgentState).not.toHaveBeenCalled();

  await user.click(wakeBtn);
  await waitFor(() => expect(rpc.startDevelopmentEnvironment).toHaveBeenCalledWith(stopped.id));

  vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
  vi.mocked(rpc.getChatConversation).mockResolvedValue(persistedThreadChat(thread));
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([ready]);
  await act(async () => {
    client.setQueryData(["personal-development-environment"], [ready]);
  });

  expect(await screen.findByRole("button", { name: /运行实况/ })).toBeTruthy();
});

it("Companion 模式下在任务总览变更 Diff 与子 Thread 间切换仅读取本机连接器，不请求云端 getSessionRepositoryChanges", { timeout: 20_000 }, async () => {
  const user = userEvent.setup();
  const ready = (await rpc.listDevelopmentEnvironments())[0]!;
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...ready, tier: "companion" }]);

  const statusSpy = vi.spyOn(localConnectorApi, "getLocalConnectorStatus").mockResolvedValue({
    environmentTier: "companion",
    state: "online",
    paired: true,
    online: true,
    revision: 1,
    dispatchedDirectories: [{ id: "dir-loop", path: "/Users/alice/Github/LoopForge", label: "LoopForge", branch: "main" }],
  });
  const changesSpy = vi.spyOn(localConnectorApi, "getLocalConnectorGitChanges").mockResolvedValue({
    isGitRepository: true,
    branch: "main",
    head: "abcdef12",
    truncated: false,
    files: [{ path: "cmd/agentflow/cli.go", status: "modified" }],
  });
  const diffSpy = vi.spyOn(localConnectorApi, "getLocalConnectorGitDiff").mockResolvedValue({
    path: "cmd/agentflow/cli.go",
    status: "modified",
    binary: false,
    original: "old",
    modified: "new",
    truncated: false,
  });

  try {
    const thread = persistedThread();
    vi.mocked(projectAPI.listChatProjectThreads).mockResolvedValue({ items: [thread], total: 1 });
    vi.mocked(projectAPI.getChatProjectThread).mockResolvedValue(thread);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(persistedThreadChat(thread));
    await prepareThreadProjectFixture(thread);

    renderPage(`/w/platform-engineering/chat?mode=agent&project=project-a&conversation=${thread.id}`);
    await user.click(await screen.findByRole("tab", { name: "任务总览" }));
    const overview = await screen.findByRole("tabpanel", { name: "任务总览" });
    const card = await within(overview).findByRole("article", { name: thread.title });
    await user.click(within(card).getByRole("button", { name: label => label.startsWith(thread.title) }));
    const inspector = await within(overview).findByLabelText("Thread 信息");
    await user.click(within(inspector).getByRole("tab", { name: "变更 Diff" }));

    await waitFor(() => expect(changesSpy).toHaveBeenCalled());
    expect(await within(inspector).findByText("cmd/agentflow/cli.go")).toBeTruthy();

    await user.click(within(inspector).getByRole("button", { name: /在标签页打开对话/ }));
    await user.click(await screen.findByRole("button", { name: /运行实况/ }));
    const live = await screen.findByRole("dialog", { name: "运行实况" });
    expect(await within(live).findByText("1 个文件")).toBeTruthy();
    expect(rpc.getSessionRepositoryChanges).not.toHaveBeenCalled();
    expect(rpc.listSessionRepositories).not.toHaveBeenCalled();
  } finally {
    statusSpy.mockRestore();
    changesSpy.mockRestore();
    diffSpy.mockRestore();
  }
});

it("default 模式下 MCP 工具失败直接在聊天中告知，verbose 模式内联全部过程并关闭执行详情", async () => {
  const user = userEvent.setup();
  const convId = "chat-mcp-fail-modes";
  const detail: ChatConversationDetail = {
    conversation: {
      id: convId,
      userId: "member",
      workspaceId: "platform-engineering",
      type: "agent_session",
      runtimeId: "pi",
      title: "MCP 周报查询",
      createdAt: "2026-11-30T09:00:00Z",
      updatedAt: "2026-11-30T09:00:05Z",
    },
    messages: [
      { id: "m-u", conversationId: convId, role: "user", text: "汇总上周资源情况", turnId: "turn-mcp", createdAt: "2026-11-30T09:00:00Z" },
      { id: "m-a", conversationId: convId, role: "assistant", text: "已完成汇总。", turnId: "turn-mcp", nativeSequence: 10, createdAt: "2026-11-30T09:00:05Z" },
    ],
    turns: [
      { id: "turn-mcp", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-u", status: "succeeded", createdAt: "2026-11-30T09:00:00Z", updatedAt: "2026-11-30T09:00:05Z" } as ChatConversationTurn,
    ],
    events: [
      { cursor: 1, sequence: 1, turnId: "turn-mcp", type: "agent.acp", occurredAt: "2026-11-30T09:00:01Z", data: { kind: "thought", text: "先调用 MCP 获取周报" } },
      { cursor: 2, sequence: 2, turnId: "turn-mcp", type: "agent.acp", occurredAt: "2026-11-30T09:00:02Z", data: { kind: "tool", toolId: "mcp-1", title: "mcp__selected-ef93__getUpstreamWeekly", status: "failed", data: { kind: "other", input: '{"view":"incidents"}', content: '{"error":"缺少周版本","status":400}' } } },
      { cursor: 3, sequence: 3, turnId: "turn-mcp", type: "agent.acp", occurredAt: "2026-11-30T09:00:03Z", data: { kind: "tool", toolId: "mcp-2", title: "mcp__selected-ef93__getUpstreamWeekly_retry", status: "completed", data: { kind: "other", content: '{"ok":true}' } } },
    ],
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);

  const renderWithPreferences = (entry: string) => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    return render(
      <ConsolePreferencesProvider>
        <QueryClientProvider client={client}>
          <MemoryRouter initialEntries={[entry]}>
            <Routes><Route path="/w/:workspaceId/chat" element={<WorkspaceChatPage />} /></Routes>
          </MemoryRouter>
        </QueryClientProvider>
      </ConsolePreferencesProvider>,
    );
  };

  try {
    // 默认（未设置偏好）：按 verbose 模式内联全部思考与工具组，没有执行详情按钮与面板
    window.localStorage.removeItem("fusion-chat-detail-mode");
    const initialView = renderWithPreferences(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
    await screen.findByText("已完成汇总。");
    expect(screen.queryByRole("button", { name: "执行详情" })).toBeNull();
    expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
    expect(screen.getByText("推理过程")).toBeTruthy();
    expect(screen.getByRole("button", { name: "2 项工具执行 · 1 执行失败 · 1 已完成" })).toBeTruthy();
    initialView.unmount();

    window.localStorage.setItem("fusion-chat-detail-mode", "default");
    const view = renderWithPreferences(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
    await screen.findByText("已完成汇总。");

    // default 模式：只露出失败 MCP 调用、摘要失败计数，且单个失败卡片默认展开报错明细
    expect(screen.queryByRole("button", { name: /getUpstreamWeekly_retry/ })).toBeNull();
    expect(screen.getByText("1 项执行失败")).toBeTruthy();
    expect(screen.getByRole("button", { name: "mcp__selected-ef93__getUpstreamWeekly · 执行失败" }).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText('{"error":"缺少周版本","status":400}')).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "执行详情" }));
    const panel = await screen.findByRole("complementary", { name: "执行详情" });
    expect(within(panel).getByRole("button", { name: "2 项工具执行 · 1 执行失败 · 1 已完成" }).getAttribute("aria-expanded")).toBe("true");
    const panelFailed = within(panel).getByRole("button", { name: "mcp__selected-ef93__getUpstreamWeekly · 执行失败" });
    expect(panelFailed.getAttribute("aria-expanded")).toBe("true");
    expect(within(panel).getByText('{"error":"缺少周版本","status":400}')).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "mcp__selected-ef93__getUpstreamWeekly · 执行失败" })).toHaveLength(1);
    view.unmount();

    // verbose 模式：直接内联全部思考与工具组，没有执行详情按钮与面板
    window.localStorage.setItem("fusion-chat-detail-mode", "verbose");
    renderWithPreferences(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
    await screen.findByText("已完成汇总。");
    expect(screen.queryByRole("button", { name: "执行详情" })).toBeNull();
    expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
    expect(screen.getByText("推理过程")).toBeTruthy();
    expect(screen.getByRole("button", { name: "2 项工具执行 · 1 执行失败 · 1 已完成" })).toBeTruthy();
  } finally {
    window.localStorage.removeItem("fusion-chat-detail-mode");
  }
});

it("SkyBot 会话在中英文界面显示主 Agent 名称为 SkyBot，同时保留员工、平台助手与全局 Assistant 身份区分", async () => {
  const user = userEvent.setup();
  const stamp = "2026-12-01T00:00:00Z";
  const agentTurn = { id: "turn-skybot", conversationId: "skybot-thread", workspaceId: "platform-engineering", userId: "member", messageId: "u-1", status: "succeeded", revision: 1, nextEventSequence: 1, createdAt: stamp, updatedAt: stamp } as ChatConversationTurn;
  const platformTurn = {
    id: "turn-platform", conversationId: "skybot-thread", workspaceId: "platform-engineering", userId: "member", messageId: "u-2", status: "succeeded", revision: 1, nextEventSequence: 1, createdAt: stamp, updatedAt: stamp,
    instructions: { capturedAt: stamp, sources: [{ kind: "employee_assignment", id: platformAssistantEmployeeId, name: "Platform Assistant", version: "1", enabled: true, content: "platform" }] },
  } as ChatConversationTurn;
  const roleTurn = { id: "turn-role", conversationId: "skybot-thread", workspaceId: "platform-engineering", userId: "member", messageId: "u-3", status: "succeeded", revision: 1, nextEventSequence: 1, createdAt: stamp, updatedAt: stamp } as ChatConversationTurn;
  const skybotDetail: ChatConversationDetail = {
    conversation: { id: "skybot-thread", userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "codex", title: "SkyBot Identity Check", createdAt: stamp, updatedAt: stamp },
    messages: [
      { id: "u-1", conversationId: "skybot-thread", role: "user", text: "Check repo", createdAt: stamp },
      { id: "a-skybot", conversationId: "skybot-thread", turnId: "turn-skybot", role: "assistant", text: "SkyBot reply body", createdAt: stamp },
      { id: "u-2", conversationId: "skybot-thread", role: "user", text: "@Platform Assistant help", createdAt: stamp, messageReference: { conversationId: "skybot-thread", messageId: "a-skybot", role: "assistant", text: "Quoted SkyBot snapshot", createdAt: stamp, truncated: false } },
      { id: "a-platform", conversationId: "skybot-thread", turnId: "turn-platform", role: "assistant", text: "Platform reply body", createdAt: stamp },
      { id: "u-3", conversationId: "skybot-thread", role: "user", text: "@Reviewer check", createdAt: stamp },
      { id: "a-role", conversationId: "skybot-thread", turnId: "turn-role", role: "assistant", action: "role_agent_result", sender: { kind: "role_agent", agentAssetId: "reviewer", sessionId: "role-session-1", displayName: "Code Reviewer" }, text: "Reviewer reply body", createdAt: stamp },
    ],
    turns: [agentTurn, platformTurn, roleTurn],
    events: [],
  };

  localStorage.setItem("fusion-language", "en");
  try {
    vi.mocked(rpc.getChatConversation).mockResolvedValue(skybotDetail);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const mounted = render(
      <QueryClientProvider client={client}>
        <ConsolePreferencesProvider>
          <MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=agent&conversation=skybot-thread"]}>
            <Routes>
              <Route path="/w/:workspaceId/chat" element={<WorkspaceChatDraftProvider><WorkspaceChatPage /></WorkspaceChatDraftProvider>} />
            </Routes>
          </MemoryRouter>
        </ConsolePreferencesProvider>
      </QueryClientProvider>,
    );

    const skybotRow = (await screen.findByText("SkyBot reply body")).closest<HTMLElement>('[data-chat-message-id="a-skybot"]')!;
    expect(within(skybotRow).getByText("SkyBot")).toBeTruthy();
    expect(within(skybotRow).queryByText("Assistant")).toBeNull();
    const sentRef = document.querySelector<HTMLElement>('[data-slot="sent-message-reference"]')!;
    expect(within(sentRef).getByText("SkyBot")).toBeTruthy();

    const platformRow = screen.getByText("Platform reply body").closest<HTMLElement>('[data-chat-message-id="a-platform"]')!;
    expect(within(platformRow).getByText("Platform Assistant")).toBeTruthy();

    const roleRow = screen.getByText("Reviewer reply body").closest<HTMLElement>('[data-chat-message-id="a-role"]')!;
    expect(within(roleRow).getByText("Code Reviewer")).toBeTruthy();

    await user.click(within(platformRow).getByRole("button", { name: "Quote message" }));
    const pendingPlatformRef = document.querySelector<HTMLElement>('[data-slot="pending-message-reference"]')!;
    expect(within(pendingPlatformRef).getByText("Platform Assistant")).toBeTruthy();

    await user.click(within(roleRow).getByRole("button", { name: "Quote message" }));
    const pendingRoleRef = document.querySelector<HTMLElement>('[data-slot="pending-message-reference"]')!;
    expect(within(pendingRoleRef).getByText("Code Reviewer")).toBeTruthy();

    await user.click(within(skybotRow).getByRole("button", { name: "Quote message" }));
    const pendingSkybotRef = document.querySelector<HTMLElement>('[data-slot="pending-message-reference"]')!;
    expect(within(pendingSkybotRef).getByText("SkyBot")).toBeTruthy();
    mounted.unmount();

    vi.mocked(rpc.getChatConversation).mockResolvedValue({
      conversation: { id: "assistant-only", userId: "member", workspaceId: "platform-engineering", type: "assistant_chat", title: "Platform Assistant", createdAt: stamp, updatedAt: stamp },
      messages: [
        { id: "u-a", conversationId: "assistant-only", role: "user", text: "Hello", createdAt: stamp },
        { id: "a-a", conversationId: "assistant-only", role: "assistant", text: "Assistant chat reply", createdAt: stamp },
      ],
      turns: [],
      events: [],
    });
    const assistantMounted = render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ConsolePreferencesProvider>
          <MemoryRouter initialEntries={["/w/platform-engineering/chat?mode=assistant&conversation=assistant-only"]}>
            <Routes>
              <Route path="/w/:workspaceId/chat" element={<WorkspaceChatPage />} />
            </Routes>
          </MemoryRouter>
        </ConsolePreferencesProvider>
      </QueryClientProvider>,
    );
    const assistantRow = (await screen.findByText("Assistant chat reply")).closest<HTMLElement>('[data-chat-message-id="a-a"]')!;
    expect(within(assistantRow).getByText("Assistant")).toBeTruthy();
    expect(within(assistantRow).queryByText("SkyBot")).toBeNull();
    assistantMounted.unmount();
  } finally {
    localStorage.removeItem("fusion-language");
  }
});

it("草稿首条发送遇到已就绪会话时不闪出准备遮罩且不断开对话树节点", async () => {
  const user = userEvent.setup();
  const createdId = "chat-no-flash-1";
  const createdDetail: ChatConversationDetail = {
    conversation: { id: createdId, userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "首轮不断开", createdAt: "2026-12-01T00:00:00Z", updatedAt: "2026-12-01T00:00:00Z" },
    messages: [{ id: "m-nf-1", conversationId: createdId, role: "user", text: "你好 SkyBot", turnId: "t-nf-1", createdAt: "2026-12-01T00:00:00Z" }],
    turns: [{ id: "t-nf-1", conversationId: createdId, workspaceId: "platform-engineering", userId: "member", messageId: "m-nf-1", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha-nf", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-12-01T00:00:00Z", updatedAt: "2026-12-01T00:00:00Z" }],
    events: [],
  };
  vi.mocked(rpc.prepareChatConversation).mockResolvedValue({ ...createdDetail, messages: [], turns: [] });
  vi.mocked(rpc.getChatConversation).mockResolvedValue(createdDetail);
  vi.mocked(rpc.sendChatMessage).mockResolvedValue(createdDetail);
  vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({
    state: "ready",
    resources: [
      { id: "environment", kind: "environment", name: "environment", state: "ready" },
      { id: "workspace", kind: "workspace", name: "workspace", state: "ready" },
    ],
  });

  renderPage("/w/platform-engineering/chat?mode=agent", true);
  const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  const paneBeforeSend = document.querySelector('[data-slot="message-stream"], [data-slot="workspace-chat-pane"]') ?? input.closest("section, div");
  expect(paneBeforeSend).toBeTruthy();

  await user.type(input, "你好 SkyBot");
  await user.click(screen.getByRole("button", { name: "开始执行" }));

  expect(await screen.findByText("你好 SkyBot")).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "准备会话资源" })).toBeNull();
  expect(paneBeforeSend?.isConnected).toBe(true);
});

it("云电脑休眠时打开带 mainConversationId 的项目自动定位主会话并展示本地缓存历史", async () => {
  const ready = (await rpc.listDevelopmentEnvironments())[0]!;
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0]!;
  const mainId = "chat-cold-project-main";
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: mainId }], total: 1 });
  const cachedMain: ChatConversationDetail = {
    conversation: { id: mainId, projectId: project.id, userId: "member", workspaceId: "platform-engineering", type: "agent_session", runtimeId: "pi", title: "项目主会话", createdAt: "2026-12-01T00:00:00Z", updatedAt: "2026-12-01T00:00:05Z" },
    messages: [
      { id: "m-pm-u", conversationId: mainId, role: "user", text: "检查项目进度", turnId: "t-pm-1", createdAt: "2026-12-01T00:00:00Z" },
      { id: "m-pm-a", conversationId: mainId, role: "assistant", text: "项目主会话本地历史已就绪。", turnId: "t-pm-1", createdAt: "2026-12-01T00:00:05Z" },
    ],
    turns: [{ id: "t-pm-1", conversationId: mainId, workspaceId: "platform-engineering", userId: "member", messageId: "m-pm-u", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha-pm", status: "succeeded", revision: 2, nextEventSequence: 2, createdAt: "2026-12-01T00:00:00Z", updatedAt: "2026-12-01T00:00:05Z" }],
    events: [],
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValueOnce(cachedMain);
  const seedView = renderPage(`/w/platform-engineering/chat?mode=agent&project=${project.id}&conversation=${mainId}`);
  await screen.findByText("项目主会话本地历史已就绪。");
  await new Promise((resolve) => setTimeout(resolve, 40));
  seedView.unmount();

  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...ready, ready: false, status: "stopped", desiredState: "stopped" }]);
  vi.mocked(rpc.getChatConversation).mockRejectedValue(new ApiClientError(503, "chat.agent_server_unavailable", "agent server unavailable", null));

  renderPage(`/w/platform-engineering/chat?mode=agent&project=${project.id}`);
  expect(await screen.findByText("项目主会话本地历史已就绪。")).toBeTruthy();
});

it("项目主会话在 SSE 抢跑与迟到 IndexedDB 水合竞态下始终保持稳定问答顺序", async () => {
  const project = (await projectAPI.listChatProjects("platform-engineering")).items[0]!;
  const convId = "chat-prepared-order-race";
  vi.mocked(projectAPI.listChatProjects).mockResolvedValue({ items: [{ ...project, mainConversationId: convId }], total: 1 });

  const u1 = { id: "m-ord-u1", ordinal: 2, conversationId: convId, role: "user" as const, text: "11:11 提问", turnId: "t-ord-1", createdAt: "2026-12-03T11:11:00Z", deliveredAt: "2026-12-03T11:11:00Z" };
  const a1 = { id: "m-ord-a1", ordinal: 3, conversationId: convId, role: "assistant" as const, text: "11:11 回复", turnId: "t-ord-1", contentRevision: 2, createdAt: "2026-12-03T11:11:10Z", deliveredAt: "2026-12-03T11:11:10Z" };
  const u2 = { id: "m-ord-u2", ordinal: 4, conversationId: convId, role: "user" as const, text: "11:58 提问", turnId: "t-ord-2", action: "main_input" as const, createdAt: "2026-12-03T11:58:00Z", deliveredAt: "2026-12-03T11:58:00Z" };
  const a2 = { id: "m-ord-a2", ordinal: 5, conversationId: convId, role: "assistant" as const, text: "11:58 回复", turnId: "t-ord-2", inputId: "m-ord-u2", action: "main_input_reply" as const, contentRevision: 2, createdAt: "2026-12-03T11:58:20Z", deliveredAt: "2026-12-03T11:58:20Z" };

  const baseConversation = {
    id: convId,
    projectId: project.id,
    projectRole: "main" as const,
    userId: "member",
    workspaceId: "platform-engineering",
    type: "agent_session" as const,
    runtimeId: "pi",
    title: "排序稳定性",
    createdAt: "2026-12-03T11:11:00Z",
    updatedAt: "2026-12-03T11:58:20Z",
  };
  const turns = [
    { id: "t-ord-1", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: u1.id, personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha1", status: "succeeded" as const, revision: 2, nextEventSequence: 3, createdAt: u1.createdAt, updatedAt: a1.createdAt },
    { id: "t-ord-2", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: u2.id, personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha2", status: "running" as const, revision: 2, nextEventSequence: 3, createdAt: u2.createdAt, updatedAt: a2.createdAt },
  ];

  // 先写入一段仅含尾部 [u2, a2] 的裁剪本地快照，模拟 512KB 裁剪后重新打开。
  const truncatedSnapshot: ChatConversationDetail = {
    conversation: baseConversation,
    messages: [u2, a2],
    turns: [turns[1]!],
    events: [],
    history: {
      version: 1,
      snapshotCursor: 20,
      liveCursor: 20,
      hasOlderMessages: true,
      hasNewerMessages: false,
      nextBefore: { ordinal: 4, id: u2.id },
      pageMessageIds: [u2.id, a2.id],
      eventsComplete: true,
      sourceEpoch: "epoch-ord-1",
    },
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValueOnce(truncatedSnapshot);
  const seed = renderPage(`/w/platform-engineering/chat?mode=agent&project=${project.id}&conversation=${convId}`);
  await screen.findByText("11:58 回复");
  await new Promise((resolve) => setTimeout(resolve, 40));
  seed.unmount();

  // 再次打开：服务端返回 [u1, a1] 先于迟到的 IndexedDB 水合，随后 SSE 先推来 a2 再推来 u2。
  let pushLiveEvent: ((event: ChatConversationEvent) => void) | undefined;
  vi.mocked(rpc.subscribeToChat).mockImplementation((_w, id, _cursor, onEvent) => {
    if (id === convId) pushLiveEvent = onEvent;
    return () => {};
  });
  const serverInitial: ChatConversationDetail = {
    conversation: baseConversation,
    messages: [u1, a1],
    turns,
    events: [],
    history: {
      version: 1,
      snapshotCursor: 30,
      hasOlderMessages: false,
      hasNewerMessages: false,
      pageMessageIds: [u1.id, a1.id],
      eventsComplete: true,
      sourceEpoch: "epoch-ord-1",
    },
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValue(serverInitial);
  const origHydrate = LocalChatStoreClient.prototype.hydrateConversation;
  const hydrateSpy = vi.spyOn(LocalChatStoreClient.prototype, "hydrateConversation").mockImplementation(async function (this: LocalChatStoreClient, ...args) {
    await new Promise((resolve) => setTimeout(resolve, 40));
    return origHydrate.apply(this, args);
  });

  try {
    renderPage(`/w/platform-engineering/chat?mode=agent&project=${project.id}&conversation=${convId}`);
    await screen.findByText("11:11 回复");
    await new Promise((resolve) => setTimeout(resolve, 60));

    act(() => {
      pushLiveEvent?.({ cursor: 31, sequence: 3, turnId: "t-ord-2", type: "message.updated", data: { message: a2 }, occurredAt: a2.createdAt });
      pushLiveEvent?.({ cursor: 32, sequence: 4, turnId: "t-ord-2", type: "main.input.received", data: { id: u2.id, messageId: u2.id, turnId: "t-ord-2", state: "received", message: u2 }, occurredAt: u2.createdAt });
    });

    await screen.findByText("11:58 提问");
    const renderedIds = [...document.querySelectorAll<HTMLElement>("[data-chat-message-id]")].map((el) => el.dataset.chatMessageId);
    expect(renderedIds).toEqual([u1.id, a1.id, u2.id, a2.id]);
  } finally {
    hydrateSpy.mockRestore();
  }
});

it("后续轮次已完成回复后，历史轮次残留的权限请求卡片锁定为只读不再可点", async () => {
  const convId = "conv-superseded-perm";
  const detail: ChatConversationDetail = {
    conversation: { id: convId, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "旧权限锁定", createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:02:00Z" },
    messages: [
      { id: "m-u1", conversationId: convId, turnId: "turn-1", role: "user", text: "第一轮提问", createdAt: "2026-12-04T01:00:00Z", ordinal: 1 },
      { id: "m-u2", conversationId: convId, turnId: "turn-2", role: "user", text: "第二轮提问", createdAt: "2026-12-04T01:01:00Z", ordinal: 2 },
      { id: "m-a2", conversationId: convId, turnId: "turn-2", role: "assistant", text: "第二轮已经完成回复", createdAt: "2026-12-04T01:02:00Z", ordinal: 3 },
    ],
    turns: [
      { id: "turn-1", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-u1", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-1", nextEventSequence: 2, status: "failed", failureCode: "permission_interrupted", revision: 2, createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:00:30Z" },
      { id: "turn-2", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-u2", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-2", nextEventSequence: 3, status: "succeeded", revision: 2, createdAt: "2026-12-04T01:01:00Z", updatedAt: "2026-12-04T01:02:00Z" },
    ],
    events: [
      { cursor: 1, sequence: 1, turnId: "turn-1", type: "agent.acp", data: { kind: "permission", permission: { id: "stale-perm-1", title: "允许执行旧命令？", options: [{ id: "allow-once", name: "允许一次", kind: "allow_once" }] } }, occurredAt: "2026-12-04T01:00:10Z" },
      { cursor: 2, sequence: 2, turnId: "turn-2", type: "turn.succeeded", data: { status: "succeeded" }, occurredAt: "2026-12-04T01:02:00Z" },
    ],
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);

  renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  await screen.findByText("第二轮已经完成回复");
  expect(screen.queryByRole("button", { name: "允许一次" })).toBeNull();
});

it("权限审批提交成功后立即关闭卡片不可重复点击，且失败仅在对应卡片展示错误", async () => {
  const user = userEvent.setup();
  const convId = "conv-perm-optimistic";
  const detail: ChatConversationDetail = {
    conversation: { id: convId, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "权限即时关闭", createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:02:00Z" },
    messages: [
      { id: "m-u1", conversationId: convId, turnId: "turn-1", role: "user", text: "执行命令", createdAt: "2026-12-04T01:00:00Z", ordinal: 1 },
    ],
    turns: [
      { id: "turn-1", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-u1", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-1", nextEventSequence: 3, status: "running", revision: 1, createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:00:10Z" },
    ],
    events: [
      { cursor: 1, sequence: 1, turnId: "turn-1", type: "agent.acp", data: { kind: "permission", permission: { id: "perm-ok", title: "命令 A", options: [{ id: "allow-ok", name: "允许 A", kind: "allow_once" }] } }, occurredAt: "2026-12-04T01:00:10Z" },
      { cursor: 2, sequence: 2, turnId: "turn-1", type: "agent.acp", data: { kind: "permission", permission: { id: "perm-fail", title: "命令 B", options: [{ id: "allow-fail", name: "允许 B", kind: "allow_once" }] } }, occurredAt: "2026-12-04T01:00:11Z" },
    ],
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
  vi.mocked(rpc.resolveChatSessionPermission).mockImplementation(async (input) => {
    if (input.requestId === "perm-fail") throw new Error("already resolved");
  });

  renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  const allowA = await screen.findByRole("button", { name: "允许 A" });
  const allowB = screen.getByRole("button", { name: "允许 B" });

  await user.click(allowB);
  expect(await screen.findByText("提交权限选择失败，请重试。")).toBeTruthy();
  expect(screen.getAllByRole("alert")).toHaveLength(1);

  await user.click(allowA);
  await waitFor(() => expect(screen.queryByRole("button", { name: "允许 A" })).toBeNull());
  expect(screen.getByRole("button", { name: "允许 B" })).toBeTruthy();
});

it("空队列残留暂停态下发送新消息时自动先恢复队列再发送", async () => {
  const user = userEvent.setup();
  const convId = "conv-paused-empty-send";
  const pausedDetail: ChatConversationDetail = {
    conversation: { id: convId, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "空队列暂停恢复", createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:02:00Z" },
    messages: [
      { id: "m-u1", conversationId: convId, turnId: "turn-1", role: "user", text: "旧任务", createdAt: "2026-12-04T01:00:00Z", ordinal: 1 },
    ],
    turns: [
      { id: "turn-1", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-u1", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-1", nextEventSequence: 2, status: "canceled", revision: 2, createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:00:30Z" },
    ],
    events: [],
    queue: { paused: true, revision: 3 },
  };
  const resumedDetail: ChatConversationDetail = { ...pausedDetail, queue: { paused: false, revision: 4 } };
  const sentDetail: ChatConversationDetail = {
    ...resumedDetail,
    messages: [...resumedDetail.messages, { id: "m-u2", conversationId: convId, turnId: "turn-2", role: "user", text: "新的对话", createdAt: "2026-12-04T01:03:00Z", ordinal: 2 }],
    turns: [...(resumedDetail.turns ?? []), { id: "turn-2", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-u2", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-2", nextEventSequence: 1, status: "running", revision: 1, createdAt: "2026-12-04T01:03:00Z", updatedAt: "2026-12-04T01:03:00Z" }],
  };
  vi.mocked(rpc.getChatConversation).mockResolvedValue(pausedDetail);
  vi.mocked(rpc.controlChatQueue).mockResolvedValue(resumedDetail);
  vi.mocked(rpc.sendChatMessage).mockResolvedValue(sentDetail);

  renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });
  await user.type(input, "新的对话");
  await user.click(screen.getByRole("button", { name: /^(发送给助手|开始执行|加入队列)$/ }));

  await waitFor(() => expect(rpc.controlChatQueue).toHaveBeenCalledWith(
    { workspaceId: "platform-engineering", conversationId: convId, action: "resume", expectedQueueRevision: 3 },
    { kind: "cloud" },
  ));
  await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalled());
});

it("历史已回复用户消息支持原地编辑并基于 excludeTarget 分叉重发", async () => {
  const user = userEvent.setup();
  const convId = "conv-edit-history";
  const detail: ChatConversationDetail = {
    conversation: { id: convId, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "历史编辑", createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:02:00Z" },
    messages: [
      { id: "m-u1", conversationId: convId, turnId: "turn-1", role: "user", text: "旧问题", createdAt: "2026-12-04T01:00:00Z", ordinal: 1 },
      { id: "m-a1", conversationId: convId, turnId: "turn-1", role: "assistant", text: "旧回答", createdAt: "2026-12-04T01:00:05Z", ordinal: 2 },
    ],
    turns: [
      { id: "turn-1", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-u1", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-1", nextEventSequence: 2, status: "succeeded", revision: 2, createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:00:05Z" },
    ],
    events: [],
  };
  const forkedDetail: ChatConversationDetail = {
    conversation: { ...detail.conversation, id: "conv-forked-1", parentConversationId: convId, parentMessageId: "m-u1" },
    messages: [],
    turns: [],
    events: [],
  };
  const resentDetail: ChatConversationDetail = {
    ...forkedDetail,
    messages: [{ id: "m-u2", conversationId: "conv-forked-1", turnId: "turn-2", role: "user", text: "改写后的新问题", createdAt: "2026-12-04T01:03:00Z", ordinal: 1 }],
    turns: [{ id: "turn-2", conversationId: "conv-forked-1", workspaceId: "platform-engineering", userId: "member", messageId: "m-u2", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-2", nextEventSequence: 1, status: "running", revision: 1, createdAt: "2026-12-04T01:03:00Z", updatedAt: "2026-12-04T01:03:00Z" }],
  };
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => id === "conv-forked-1" ? resentDetail : detail);
  vi.mocked(rpc.forkChatConversation).mockResolvedValue(forkedDetail);
  vi.mocked(rpc.sendChatMessage).mockResolvedValue(resentDetail);

  const view = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  const userRow = await waitFor(() => {
    const el = view.container.querySelector<HTMLElement>('[data-chat-message-id="m-u1"]');
    expect(el).toBeTruthy();
    return el!;
  });
  await user.click(within(userRow).getByRole("button", { name: "编辑并重发" }));
  const editor = within(userRow).getByRole("textbox", { name: "编辑并重发" });
  await user.clear(editor);
  await user.type(editor, "改写后的新问题");
  await user.click(within(userRow).getByRole("button", { name: "重新发送" }));

  await waitFor(() => expect(rpc.forkChatConversation).toHaveBeenCalledWith(
    "platform-engineering",
    convId,
    "m-u1",
    expect.any(String),
    { excludeTarget: true },
  ));
  await waitFor(() => expectChatSend("platform-engineering", "改写后的新问题", "conv-forked-1"));
  const sendCall = vi.mocked(rpc.sendChatMessage).mock.calls[0];
  expect(sendCall?.[6]).toBe("agent_session");
  expect(sendCall?.[15]).toEqual({ kind: "cloud" });
});

it("编辑并重发历史消息时保留文件上下文、Skill 与 MCP 选择，并支持移除单个附件", async () => {
  const user = userEvent.setup();
  const convId = "conv-edit-attachments";
  const originalBody = "请基于附件分析接口";
  const originalText = promptWithWorkspaceFiles(
    promptWithReferences(originalBody, [
      {
        workspaceId: "platform-engineering",
        conversationId: convId,
        scope: "repositories",
        path: "notes.txt",
        startLine: 1,
        endLine: 3,
        content: "hello",
        unsaved: false,
      },
    ]),
    "repo-a",
    ["brief/spec.md"],
  );
  const detail: ChatConversationDetail = {
    conversation: { id: convId, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "附件编辑", createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:02:00Z" },
    messages: [
      {
        id: "m-u1",
        conversationId: convId,
        turnId: "turn-1",
        role: "user",
        text: originalText,
        skillReferences: [{ capabilityId: "cap-skill-1", releaseVersion: "1.0.0", name: "API Audit" }],
        createdAt: "2026-12-04T01:00:00Z",
        ordinal: 1,
      },
      { id: "m-a1", conversationId: convId, turnId: "turn-1", role: "assistant", text: "旧回答", createdAt: "2026-12-04T01:00:05Z", ordinal: 2 },
    ],
    turns: [
      {
        id: "turn-1",
        conversationId: convId,
        workspaceId: "platform-engineering",
        userId: "member",
        messageId: "m-u1",
        personalMemorySnapshotId: "snap-1",
        personalMemorySnapshotSha256: "sha-1",
        requestSha256: "req-1",
        nextEventSequence: 2,
        status: "succeeded",
        revision: 2,
        mcpSelection: {
          environmentId: "env-1",
          artifacts: [{ kind: "mcp", id: "mcp-1", version: "1.0.0", templateVersion: "1.0.0" }],
        },
        createdAt: "2026-12-04T01:00:00Z",
        updatedAt: "2026-12-04T01:00:05Z",
      },
    ],
    events: [],
  };
  const forkedDetail: ChatConversationDetail = {
    conversation: { ...detail.conversation, id: "conv-forked-att", parentConversationId: convId, parentMessageId: "m-u1" },
    messages: [],
    turns: [],
    events: [],
  };
  const resentDetail: ChatConversationDetail = {
    ...forkedDetail,
    messages: [{ id: "m-u2", conversationId: "conv-forked-att", turnId: "turn-2", role: "user", text: "补充约束后重试", createdAt: "2026-12-04T01:03:00Z", ordinal: 1 }],
    turns: [{ id: "turn-2", conversationId: "conv-forked-att", workspaceId: "platform-engineering", userId: "member", messageId: "m-u2", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-2", nextEventSequence: 1, status: "running", revision: 1, createdAt: "2026-12-04T01:03:00Z", updatedAt: "2026-12-04T01:03:00Z" }],
  };
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => id === "conv-forked-att" ? resentDetail : detail);
  vi.mocked(rpc.forkChatConversation).mockResolvedValue(forkedDetail);
  vi.mocked(rpc.sendChatMessage).mockResolvedValue(resentDetail);

  const view = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  const userRow = await waitFor(() => {
    const el = view.container.querySelector<HTMLElement>('[data-chat-message-id="m-u1"]');
    expect(el).toBeTruthy();
    return el!;
  });
  await user.click(within(userRow).getByRole("button", { name: "编辑并重发" }));

  const contextBox = within(userRow).getByLabelText("随消息重发的上下文");
  expect(contextBox.textContent).toContain("仓库 · repo-a");
  expect(contextBox.textContent).toContain("brief/spec.md");
  expect(contextBox.textContent).toContain("notes.txt:1–3");
  expect(contextBox.textContent).toContain("API Audit @1.0.0");
  expect(contextBox.textContent).toContain("MCP · 1 项");

  await user.click(within(userRow).getByRole("button", { name: "移除 notes.txt:1–3" }));
  const editor = within(userRow).getByRole("textbox", { name: "编辑并重发" });
  await user.clear(editor);
  await user.type(editor, "补充约束后重试");
  await user.click(within(userRow).getByRole("button", { name: "重新发送" }));

  await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1));
  const sendCall = vi.mocked(rpc.sendChatMessage).mock.calls[0];
  expect(sendCall?.[1]).toContain("补充约束后重试");
  expect(sendCall?.[1]).toContain('"workingRepository":"repositories/repo-a"');
  expect(sendCall?.[1]).toContain('"materials":["inputs/brief/spec.md"]');
  expect(sendCall?.[1]).not.toContain("notes.txt");
  expect(sendCall?.[7]).toEqual([{ capabilityId: "cap-skill-1", releaseVersion: "1.0.0" }]);
  expect(sendCall?.[18]).toEqual({
    environmentId: "env-1",
    artifacts: [{ kind: "mcp", id: "mcp-1", version: "1.0.0", templateVersion: "1.0.0" }],
  });
});

it("Project 主会话支持编辑并重发并分叉为讨论会话", async () => {
  const user = userEvent.setup();
  const convId = "conv-project-main-edit";
  const detail: ChatConversationDetail = {
    conversation: { id: convId, workspaceId: "platform-engineering", userId: "member", projectId: "proj-1", projectRole: "main", type: "agent_session", runtimeId: "codex", title: "项目主会话", createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:02:00Z" },
    messages: [
      { id: "m-u1", conversationId: convId, turnId: "turn-1", role: "user", text: "主会话旧需求", createdAt: "2026-12-04T01:00:00Z", ordinal: 1 },
      { id: "m-a1", conversationId: convId, turnId: "turn-1", role: "assistant", text: "主会话旧回复", createdAt: "2026-12-04T01:00:05Z", ordinal: 2 },
    ],
    turns: [
      { id: "turn-1", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-u1", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-1", nextEventSequence: 2, status: "succeeded", revision: 2, createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:00:05Z" },
    ],
    events: [],
  };
  const forkedDetail: ChatConversationDetail = {
    conversation: { ...detail.conversation, id: "conv-forked-proj", projectRole: "discussion", parentConversationId: convId, parentMessageId: "m-u1" },
    messages: [],
    turns: [],
    events: [],
  };
  const resentDetail: ChatConversationDetail = {
    ...forkedDetail,
    messages: [{ id: "m-u2", conversationId: "conv-forked-proj", turnId: "turn-2", role: "user", text: "分叉后新需求", createdAt: "2026-12-04T01:03:00Z", ordinal: 1 }],
    turns: [{ id: "turn-2", conversationId: "conv-forked-proj", workspaceId: "platform-engineering", userId: "member", messageId: "m-u2", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-2", nextEventSequence: 1, status: "running", revision: 1, createdAt: "2026-12-04T01:03:00Z", updatedAt: "2026-12-04T01:03:00Z" }],
  };
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => id === "conv-forked-proj" ? resentDetail : detail);
  vi.mocked(rpc.forkChatConversation).mockResolvedValue(forkedDetail);
  vi.mocked(rpc.sendChatMessage).mockResolvedValue(resentDetail);

  const view = renderPage(`/w/platform-engineering/chat?mode=agent&project=proj-1&conversation=${convId}`);
  const userRow = await waitFor(() => {
    const el = view.container.querySelector<HTMLElement>('[data-chat-message-id="m-u1"]');
    expect(el).toBeTruthy();
    return el!;
  });
  await user.click(within(userRow).getByRole("button", { name: "编辑并重发" }));
  const editor = within(userRow).getByRole("textbox", { name: "编辑并重发" });
  await user.clear(editor);
  await user.type(editor, "分叉后新需求");
  await user.click(within(userRow).getByRole("button", { name: "重新发送" }));

  await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1));
  const sendCall = vi.mocked(rpc.sendChatMessage).mock.calls[0];
  expect(sendCall?.[2]).toBe("conv-forked-proj");
  expect(sendCall?.[14]).toBe("proj-1");
  expect(sendCall?.[19]).toBe("discussion");
});

it("停止请求进行中发送新消息会等待取消与恢复队列完成再提交", async () => {
  const user = userEvent.setup();
  const convId = "conv-cancel-race";
  const runningDetail: ChatConversationDetail = {
    conversation: { id: convId, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "codex", title: "取消竞态", createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:02:00Z" },
    messages: [{ id: "m-u1", conversationId: convId, turnId: "turn-1", role: "user", text: "第一条", createdAt: "2026-12-04T01:00:00Z", ordinal: 1 }],
    turns: [{ id: "turn-1", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-u1", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-1", nextEventSequence: 1, status: "running", revision: 1, createdAt: "2026-12-04T01:00:00Z", updatedAt: "2026-12-04T01:00:00Z" }],
    events: [],
    queue: { paused: false, revision: 1 },
  };
  const pausedDetail: ChatConversationDetail = { ...runningDetail, queue: { paused: true, revision: 2 } };
  const canceledTurn = { ...runningDetail.turns![0], status: "canceled" as const, revision: 2 };
  const resumedDetail: ChatConversationDetail = { ...pausedDetail, turns: [canceledTurn], queue: { paused: false, revision: 3 } };
  const sentDetail: ChatConversationDetail = {
    ...resumedDetail,
    messages: [...resumedDetail.messages, { id: "m-u2", conversationId: convId, turnId: "turn-2", role: "user", text: "立即新发", createdAt: "2026-12-04T01:03:00Z", ordinal: 2 }],
    turns: [...(resumedDetail.turns ?? []), { id: "turn-2", conversationId: convId, workspaceId: "platform-engineering", userId: "member", messageId: "m-u2", personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "sha-1", requestSha256: "req-2", nextEventSequence: 1, status: "running", revision: 1, createdAt: "2026-12-04T01:03:00Z", updatedAt: "2026-12-04T01:03:00Z" }],
  };
  let releaseCancel!: (value: Awaited<ReturnType<typeof rpc.cancelChatTurn>>) => void;
  let currentDetail = runningDetail;
  vi.mocked(rpc.getChatConversation).mockImplementation(async () => currentDetail);
  vi.mocked(rpc.controlChatQueue).mockImplementation(async ({ action }) => {
    currentDetail = action === "pause" ? pausedDetail : resumedDetail;
    return currentDetail;
  });
  vi.mocked(rpc.cancelChatTurn).mockImplementationOnce(() => new Promise(resolve => { releaseCancel = resolve; }));
  vi.mocked(rpc.sendChatMessage).mockImplementation(async () => {
    currentDetail = sentDetail;
    return sentDetail;
  });

  renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`);
  const stop = await screen.findByRole("button", { name: "停止" });
  await user.click(stop);
  await screen.findByRole("button", { name: "正在停止" });

  const composer = screen.getByRole("textbox", { name: "描述要完成的工作" });
  await user.type(composer, "立即新发");
  await user.click(screen.getByRole("button", { name: "加入待发送队列" }));
  await waitFor(() => expect(rpc.cancelChatTurn).toHaveBeenCalledTimes(1));
  expect(rpc.sendChatMessage).not.toHaveBeenCalled();

  await act(async () => {
    currentDetail = { ...pausedDetail, turns: [canceledTurn] };
    releaseCancel({ turn: canceledTurn, event: {} as never });
  });

  await waitFor(() => expect(rpc.controlChatQueue).toHaveBeenCalledWith(
    { workspaceId: "platform-engineering", conversationId: convId, action: "resume", expectedQueueRevision: 2 },
    undefined,
  ));
  await waitFor(() => expectChatSend("platform-engineering", "立即新发", convId));
  expect(rpc.controlChatQueue).toHaveBeenCalledTimes(2);
});

it("发送消息后自动清理已上传的任务资料且不带入下一条，发送失败时恢复重试", async () => {
  vi.stubGlobal("crypto", webcrypto);
  try {
    const convId = "conv-upload-clear";
    const baseDetail: ChatConversationDetail = {
      conversation: { id: convId, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "pi", title: "上传清理验证", createdAt: "2026-12-06T00:00:00Z", updatedAt: "2026-12-06T00:00:00Z" },
      messages: [],
    };
    const readyResources = [{ id: "environment", kind: "environment" as const, name: "environment", state: "ready" as const }, { id: "workspace", kind: "workspace" as const, name: "workspace", state: "ready" as const }];
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: readyResources });
    vi.mocked(rpc.getSessionFileEditControl).mockResolvedValue({ resourceId: "resource-clear", sourceFence: "source", generation: 1, fence: 0, state: "ready" });
    vi.mocked(rpc.editChatSessionFile)
      .mockResolvedValueOnce({ resourceId: "resource-clear", requestId: "upload-1", phase: "completed", path: "brief.md", revision: "v1", updatedAt: "" })
      .mockResolvedValueOnce({ resourceId: "resource-clear", requestId: "upload-2", phase: "completed", path: "retry.md", revision: "v2", updatedAt: "" });
    let currentDetail = baseDetail;
    vi.mocked(rpc.getChatConversation).mockImplementation(async () => currentDetail);
    vi.mocked(rpc.sendChatMessage)
      .mockImplementationOnce(async (_ws, text) => {
        currentDetail = {
          ...baseDetail,
          messages: [{ id: "m-1", conversationId: convId, role: "user", text, createdAt: "2026-12-06T00:01:00Z", ordinal: 1 }],
        };
        return currentDetail;
      })
      .mockImplementationOnce(async (_ws, text) => {
        currentDetail = {
          ...currentDetail,
          messages: [...currentDetail.messages, { id: "m-2", conversationId: convId, role: "user", text, createdAt: "2026-12-06T00:02:00Z", ordinal: 2 }],
        };
        return currentDetail;
      })
      .mockRejectedValueOnce(new Error("network failed"));

    renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`, true);
    const user = userEvent.setup();
    await screen.findByRole("textbox", { name: "描述要完成的工作" });

    // 1. 上传 brief.md 并发送首条消息
    fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["brief"], "brief.md")] } });
    const dialog1 = await screen.findByRole("dialog", { name: "上传资料" });
    await waitFor(() => expect(within(dialog1).getByRole("button", { name: "完成" })).toHaveProperty("disabled", false));
    await user.click(within(dialog1).getByRole("button", { name: "完成" }));
    expect(screen.getByLabelText("已上传的任务资料").textContent).toContain("brief.md");

    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "分析上传文件");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));

    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0]?.[1]).toContain('"materials":["inputs/brief.md"]');
    await waitFor(() => expect(screen.queryByLabelText("已上传的任务资料")).toBeNull());

    // 2. 同一会话继续发送第二条消息，不再携带 inputs/brief.md
    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "继续追问");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(2));
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[1]?.[1]).toBe("继续追问");

    // 3. 上传 retry.md 后发送失败，草稿与已上传资料均恢复以便重试
    fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["retry"], "retry.md")] } });
    const dialog2 = await screen.findByRole("dialog", { name: "上传资料" });
    await waitFor(() => expect(within(dialog2).getByRole("button", { name: "完成" })).toHaveProperty("disabled", false));
    await user.click(within(dialog2).getByRole("button", { name: "完成" }));
    expect(screen.getByLabelText("已上传的任务资料").textContent).toContain("retry.md");

    await user.type(screen.getByRole("textbox", { name: "描述要完成的工作" }), "失败重发");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(3));
    await waitFor(() => expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("失败重发"));
    expect((await screen.findByLabelText("已上传的任务资料")).textContent).toContain("retry.md");
  } finally {
    vi.unstubAllGlobals();
  }
}, 15_000);

it("聊天记录图片按云电脑就绪状态展示缩略图与灯箱，停机时不主动读取文件", async () => {
  const createObjectURL = vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:page-chat-img");
  const revokeObjectURL = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
  const readyConvId = "conv-image-preview-ready";
  const stoppedConvId = "conv-image-preview-stopped";
  const userMessageText = `请分析截图\n\n本次任务使用的会话文件路径（JSON 数据）：\n{"materials":["inputs/screen.png"]}`;
  vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({
    state: "ready",
    resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }],
  });
  vi.mocked(rpc.getChatConversation).mockImplementation(async (_ws, id) => ({
    conversation: { id, workspaceId: "platform-engineering", userId: "member", type: "agent_session", runtimeId: "pi", title: "图片预览测试", createdAt: "2026-12-06T00:00:00Z", updatedAt: "2026-12-06T00:00:00Z" },
    messages: [{ id: "m-img-1", conversationId: id, role: "user", text: userMessageText, createdAt: "2026-12-06T00:01:00Z", ordinal: 1 }],
  }));
  vi.mocked(rpc.readChatSessionFile).mockResolvedValue({
    file: { path: "screen.png", name: "screen.png", kind: "file", size: 4, modifiedAt: "", mediaType: "image/png", text: false },
    contentBase64: btoa("PNG!"),
    nextOffset: 4,
    eof: true,
  });

  // 1. 云电脑就绪时渲染缩略图并可点开灯箱
  const readyView = renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${readyConvId}`, true);
  const thumb = await screen.findByRole("button", { name: "预览图片 screen.png" });
  expect(rpc.readChatSessionFile).toHaveBeenCalledWith("platform-engineering", readyConvId, "inputs", "screen.png", 0, 262144);
  const user = userEvent.setup();
  await user.click(thumb);
  expect(await screen.findByRole("dialog", { name: "screen.png" })).toBeTruthy();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  readyView.unmount();

  // 2. 云电脑已停止时不请求文件读取，平滑退化为文本标签
  vi.mocked(rpc.readChatSessionFile).mockClear();
  const existingReady = await rpc.listDevelopmentEnvironments();
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([{ ...existingReady[0], ready: false, status: "stopped", desiredState: "stopped" }]);
  renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${stoppedConvId}`, true);
  expect(await screen.findByText("资料 · screen.png")).toBeTruthy();
  expect(rpc.readChatSessionFile).not.toHaveBeenCalled();

  createObjectURL.mockRestore();
  revokeObjectURL.mockRestore();
}, 15_000);

it("云电脑休眠时粘贴文件自动唤醒，并在上传完成后自动发送等待中的消息", async () => {
  vi.stubGlobal("crypto", webcrypto);
  const ready = (await rpc.listDevelopmentEnvironments())[0];
  let resolveStart: ((value: DevelopmentEnvironment) => void) | undefined;
  try {
    const stopped: DevelopmentEnvironment = { ...ready, ready: false, status: "stopped", desiredState: "stopped", managedServices: [] };
    const starting: DevelopmentEnvironment = { ...ready, ready: false, status: "starting", desiredState: "running", managedServices: [] };
    let envState: DevelopmentEnvironment = stopped;
    vi.mocked(rpc.listDevelopmentEnvironments).mockImplementation(async () => [envState]);
    vi.mocked(rpc.startDevelopmentEnvironment).mockImplementation(
      () => new Promise<DevelopmentEnvironment>((resolve) => {
        resolveStart = (started) => {
          envState = started;
          resolve(started);
        };
      }),
    );

    const convId = "conv-cold-paste-send";
    const preparedDetail: ChatConversationDetail = {
      conversation: {
        id: convId,
        workspaceId: "platform-engineering",
        userId: "member",
        type: "agent_session",
        runtimeId: "pi",
        title: "新会话",
        createdAt: "2026-12-07T00:00:00Z",
        updatedAt: "2026-12-07T00:00:00Z",
      },
      messages: [],
    };
    vi.mocked(rpc.prepareChatConversation).mockResolvedValue(preparedDetail);
    vi.mocked(rpc.getChatConversation).mockResolvedValue(preparedDetail);
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({
      state: "ready",
      resources: [
        { id: "environment", kind: "environment", name: "environment", state: "ready" },
        { id: "workspace", kind: "workspace", name: "workspace", state: "ready" },
      ],
    });
    vi.mocked(rpc.listChatSessionFiles).mockResolvedValue({ files: [] });
    vi.mocked(rpc.getSessionFileEditControl).mockResolvedValue({
      resourceId: "resource-cold-paste",
      sourceFence: "source-cold-paste",
      generation: 1,
      fence: 0,
      state: "ready",
    });
    vi.mocked(rpc.editChatSessionFile).mockResolvedValue({
      resourceId: "resource-cold-paste",
      requestId: "upload-cold-1",
      phase: "completed",
      path: "shot.png",
      revision: "v1",
      updatedAt: "",
    });
    vi.mocked(rpc.sendChatMessage).mockResolvedValue({
      ...preparedDetail,
      messages: [{ id: "msg-1", conversationId: convId, role: "user", text: "请分析截图", createdAt: "2026-12-07T00:01:00Z", ordinal: 1 }],
    });

    renderPage("/w/platform-engineering/chat?mode=agent&new=1", true);
    const user = userEvent.setup();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });

    // 1. 休眠态直接粘贴文件：触发非阻塞暂存芯片与自动开机
    const pastedFile = new File([new Uint8Array([137, 80, 78, 71])], "shot.png", { type: "image/png" });
    fireEvent.paste(input, {
      clipboardData: {
        files: [pastedFile],
        items: [],
        getData: () => "",
      },
    });

    expect(screen.queryByRole("dialog", { name: "上传资料" })).toBeNull();
    const pendingBox = await screen.findByLabelText("待上传的任务资料");
    expect(pendingBox.textContent).toContain("shot.png");
    expect(pendingBox.textContent).toContain("正在唤醒云电脑…");
    await waitFor(() => expect(rpc.startDevelopmentEnvironment).toHaveBeenCalledWith(ready.id));

    // 2. 唤醒期间用户继续输入并点击发送：进入等待状态，不提前提交消息
    await user.type(input, "请分析截图");
    await user.click(screen.getByRole("button", { name: "开始执行" }));
    await screen.findByText(/等待 1 个文件上传完成后自动发送/);
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();

    // 3. 唤醒并就绪后，自动完成准备、上传并自动提交携带 inputs/shot.png 的消息
    await act(async () => {
      resolveStart?.(starting);
      envState = ready;
    });

    await waitFor(() => expect(rpc.prepareChatConversation).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(rpc.editChatSessionFile).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(rpc.sendChatMessage).toHaveBeenCalledTimes(1), { timeout: 5_000 });
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0]?.[1]).toContain("请分析截图");
    expect(vi.mocked(rpc.sendChatMessage).mock.calls[0]?.[1]).toContain('"materials":["inputs/shot.png"]');
  } finally {
    resolveStart?.(ready);
    vi.unstubAllGlobals();
  }
}, 15_000);

it("休眠态粘贴文件遇同名冲突时取消自动发送，提示处理冲突并保留输入草稿", async () => {
  vi.stubGlobal("crypto", webcrypto);
  const ready = (await rpc.listDevelopmentEnvironments())[0];
  let resolveStart: ((value: DevelopmentEnvironment) => void) | undefined;
  try {
    const stopped: DevelopmentEnvironment = { ...ready, ready: false, status: "stopped", desiredState: "stopped", managedServices: [] };
    let envState: DevelopmentEnvironment = stopped;
    vi.mocked(rpc.listDevelopmentEnvironments).mockImplementation(async () => [envState]);
    vi.mocked(rpc.startDevelopmentEnvironment).mockImplementation(
      () => new Promise<DevelopmentEnvironment>((resolve) => {
        resolveStart = (started) => {
          envState = started;
          resolve(started);
        };
      }),
    );

    const convId = "conv-cold-conflict";
    const detail: ChatConversationDetail = {
      conversation: {
        id: convId,
        workspaceId: "platform-engineering",
        userId: "member",
        type: "agent_session",
        runtimeId: "pi",
        title: "已有会话",
        createdAt: "2026-12-07T00:00:00Z",
        updatedAt: "2026-12-07T00:00:00Z",
      },
      messages: [],
    };
    vi.mocked(rpc.getChatConversation).mockResolvedValue(detail);
    vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({
      state: "ready",
      resources: [
        { id: "environment", kind: "environment", name: "environment", state: "ready" },
        { id: "workspace", kind: "workspace", name: "workspace", state: "ready" },
      ],
    });
    vi.mocked(rpc.listChatSessionFiles).mockResolvedValue({
      files: [{ path: "dup.png", name: "dup.png", kind: "file", size: 4, modifiedAt: "", text: false }],
    });
    vi.mocked(rpc.readChatSessionFile).mockResolvedValue({
      revision: "rev-dup",
      file: { path: "dup.png", name: "dup.png", kind: "file", size: 4, modifiedAt: "", text: false },
      contentBase64: "",
      nextOffset: 1,
      eof: true,
    });

    renderPage(`/w/platform-engineering/chat?mode=agent&conversation=${convId}`, true);
    const user = userEvent.setup();
    const input = await screen.findByRole("textbox", { name: "描述要完成的工作" });

    fireEvent.paste(input, {
      clipboardData: {
        files: [new File([new Uint8Array([1, 2, 3, 4])], "dup.png", { type: "image/png" })],
        items: [],
        getData: () => "",
      },
    });

    await screen.findByLabelText("待上传的任务资料");
    await waitFor(() => expect(rpc.startDevelopmentEnvironment).toHaveBeenCalledWith(ready.id));
    await user.type(input, "帮我看下");
    await user.click(screen.getByRole("button", { name: "发送给助手" }));
    await screen.findByText(/等待 1 个文件上传完成后自动发送/);

    await act(async () => {
      resolveStart?.(ready);
      envState = ready;
    });

    await screen.findByText("请先处理失败或重名冲突的文件，或移除后再发送。");
    expect(screen.queryByText(/等待 .* 个文件上传完成后自动发送/)).toBeNull();
    expect(rpc.sendChatMessage).not.toHaveBeenCalled();
    expect(readInputText(screen.getByRole("textbox", { name: "描述要完成的工作" }))).toBe("帮我看下");
  } finally {
    resolveStart?.(ready);
    vi.unstubAllGlobals();
  }
}, 15_000);

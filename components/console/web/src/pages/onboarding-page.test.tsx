// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { useEffect } from "react";
import type { OnboardingSaveAction } from "./onboarding-save-action";
import { connectorEventsService, connectorEventsServiceSave } from "../api/generated/connector-events/connector-events";
import { getCurrentIdentity, listDevelopmentEnvironments } from "../lib/http-api";
import { getOnboardingState, saveOnboardingState } from "../lib/onboarding-api";
import { loadSetupReadiness } from "../lib/onboarding-readiness";
import { OnboardingPage, setupDestination } from "./onboarding-page";

vi.mock("../api/generated/connector-events/connector-events", () => ({ connectorEventsService: vi.fn(), connectorEventsServiceSave: vi.fn() }));
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    onboardingKey: (id: string) => ["account", "onboarding", id] as const,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({
        queryKey: ["auth", "me"],
        queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
        staleTime: 60_000,
        retry: false,
        ...options,
      }),
  };
});
vi.mock("../lib/http-api", () => ({ getCurrentIdentity: vi.fn(), listDevelopmentEnvironments: vi.fn() }));
vi.mock("../lib/onboarding-api", () => ({ getOnboardingState: vi.fn(), saveOnboardingState: vi.fn(), onboardingKey: (id: string) => ["account", "onboarding", id] }));
vi.mock("../lib/onboarding-readiness", async importOriginal => ({ ...await importOriginal<typeof import("../lib/onboarding-readiness")>(), loadSetupReadiness: vi.fn() }));
vi.mock("./personal-onboarding-page", () => ({ PersonalOnboardingPage: () => <div>可选个人配置</div> }));
vi.mock("./onboarding-personal-connectors", () => ({ OnboardingPersonalConnectors: ({ kind }: { kind: string }) => <div>Connector {kind}</div> }));
vi.mock("./llm-gateway-settings-page", () => ({ LLMGatewaySettingsPage: ({ mode, section, onOnboardingActionChange }: { mode?: string; section: "gateway" | "chat-agent"; onOnboardingActionChange: (action: OnboardingSaveAction | null) => void }) => {
  useEffect(() => { onOnboardingActionChange({ section, disabled: false, submit: async () => {} }); return () => onOnboardingActionChange(null); }, [section, onOnboardingActionChange]);
  return <div data-mode={mode} data-section={section}>{section === "chat-agent" ? "平台助手配置" : "平台 LLM 配置"}</div>;
} }));
vi.mock("./embedding-gateway-settings-page", () => ({ EmbeddingGatewaySettingsPage: () => <div>平台 Embedding 配置</div> }));
vi.mock("./onboarding-connectors", () => ({ OnboardingConnectors: ({ onOnboardingActionChange }: { onOnboardingActionChange: (action: OnboardingSaveAction | null) => void }) => {
  useEffect(() => { onOnboardingActionChange({ section: "connectors", disabled: false, submit: async () => {} }); return () => onOnboardingActionChange(null); }, [onOnboardingActionChange]);
  return <div>平台 Connector 配置</div>;
} }));
vi.mock("./onboarding-sandbox-setup", () => ({ OnboardingSandboxSetup: () => <div>Sandbox 配置</div> }));
vi.mock("./sandbox-runtime-settings-page", () => ({ SandboxRuntimeSettingsPage: () => <div>平台 Sandbox 默认值</div> }));
afterEach(cleanup);
const ready = { embeddingRequired: true, "personal-git": true, "personal-llm": true, "platform-llm": true, "platform-chat-agent": true, "platform-embedding": true, "platform-git": true, "platform-webhook": true };
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(connectorEventsService).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 0 } });
  vi.mocked(connectorEventsServiceSave).mockResolvedValue({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: 1 } });
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "member", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  vi.mocked(getOnboardingState).mockResolvedValue({ version: 1, revision: 3, setupCompleted: false, tourCompleted: false, tourDismissed: false });
  vi.mocked(loadSetupReadiness).mockResolvedValue(ready);
  vi.mocked(listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(saveOnboardingState).mockResolvedValue({ version: 1, revision: 4, setupCompleted: true, tourCompleted: false, tourDismissed: false });
});
function mount(step: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/w/onboarding?step=${step}&next=%2Fw%2Fw%2Ftasks`]}><Routes>
    <Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} />
    <Route path="/w/w/tasks" element={<div>正式任务页面</div>} />
  </Routes></MemoryRouter></QueryClientProvider>);
  return client;
}
it("管理员先配置四项平台服务，Gateway 单独显示第一步", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  mount("platform-llm");
  expect((await screen.findByText("平台 LLM 配置")).dataset.mode).toBe("onboarding");
  expect(screen.getByText("平台 LLM 配置").dataset.section).toBe("gateway");
  expect(screen.getByRole("list", { name: "初始化步骤" }).children).toHaveLength(6);
  expect(screen.getByText("第 1 步，共 6 步")).toBeTruthy();
});
it("Gateway 保存后进入独立助手步骤，保存默认模型后才进入 Embedding", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  vi.mocked(loadSetupReadiness).mockResolvedValue({ ...ready, "platform-chat-agent": false });
  mount("platform-llm");
  await screen.findByText("平台 LLM 配置");
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  expect((await screen.findByText("平台助手配置")).dataset.section).toBe("chat-agent");
  expect(screen.getByText("第 2 步，共 6 步")).toBeTruthy();
  expect(screen.queryByText("平台 LLM 配置")).toBeNull();
  await waitFor(() => expect(screen.getByRole("button", { name: "保存并继续" }).hasAttribute("disabled")).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  await screen.findByText("请先完成并保存当前步骤的配置。");
  vi.mocked(loadSetupReadiness).mockResolvedValue(ready);
  await waitFor(() => expect(screen.getByRole("button", { name: "保存并继续" }).hasAttribute("disabled")).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  await screen.findByText("平台 Embedding 配置");
  expect(screen.getByText("第 3 步，共 6 步")).toBeTruthy();
  expect(saveOnboardingState).not.toHaveBeenCalled();
});
it("未部署 LightRAG 时，助手保存后直接进入 Connector 且进度不包含 Embedding", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  vi.mocked(loadSetupReadiness).mockResolvedValue({ ...ready, embeddingRequired: false, "platform-embedding": false });
  mount("platform-chat-agent");
  await screen.findByText("平台助手配置");
  expect(screen.getByRole("list", { name: "初始化步骤" }).children).toHaveLength(5);
  expect(screen.queryByText("Embedding Gateway")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  await screen.findByText("平台 Connector 配置");
  expect(screen.getByText("第 3 步，共 5 步")).toBeTruthy();
  expect(screen.queryByText("平台 Embedding 配置")).toBeNull();
});
it("保存期间启用 LightRAG 后，不能跳过新出现的 Embedding 前置", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  vi.mocked(loadSetupReadiness).mockResolvedValue({ ...ready, embeddingRequired: false, "platform-embedding": false });
  mount("platform-git");
  await screen.findByText("平台 Connector 配置");
  vi.mocked(loadSetupReadiness).mockResolvedValue({ ...ready, "platform-embedding": false });
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  await screen.findByText("平台 Embedding 配置");
  expect(saveOnboardingState).not.toHaveBeenCalled();
});
it("保存期间关闭 LightRAG 不绕过未就绪的 Webhook", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  mount("platform-webhook");
  await screen.findByLabelText("Webhook 公网地址");
  vi.mocked(loadSetupReadiness).mockResolvedValue({ ...ready, embeddingRequired: false, "platform-embedding": false, "platform-webhook": false });
  await waitFor(() => expect(screen.getByRole("button", { name: "保存并继续" }).hasAttribute("disabled")).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  await screen.findByText("请先完成并保存当前步骤的配置。");
  expect(screen.getByLabelText("Webhook 公网地址")).toBeTruthy();
  expect(saveOnboardingState).not.toHaveBeenCalled();
});
it("刷新助手步骤仍保持第二步，返回可继续配置 Gateway", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  mount("platform-chat-agent");
  await screen.findByText("平台助手配置");
  expect(screen.getByText("第 2 步，共 6 步")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "上一步" }));
  await screen.findByText("平台 LLM 配置");
  expect(screen.getByText("第 1 步，共 6 步")).toBeTruthy();
});
it("普通用户直接进入可选配置页，不能进入平台配置步骤", async () => {
  mount("platform-chat-agent");
  await screen.findByText("可选个人配置");
  expect(screen.queryByRole("list", { name: "初始化步骤" })).toBeNull();
  expect(screen.queryByText("Assistant Agent")).toBeNull();
});
it("管理员的个人配置也不再要求三步强制初始化", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  mount("personal-git");
  await screen.findByText("可选个人配置");
  expect(screen.queryByText("Sandbox 配置")).toBeNull();
});
it("管理员完成 Git 平台配置后进入统一的个人配置页", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  mount("platform-git");
  await screen.findByText("平台 Connector 配置");
  await waitFor(() => expect(screen.getByRole("button", { name: "保存并继续" }).hasAttribute("disabled")).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  await screen.findByLabelText("Webhook 公网地址");
  await waitFor(() => expect(screen.getByRole("button", { name: "保存并继续" }).hasAttribute("disabled")).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  await screen.findByText("可选个人配置");
  expect(connectorEventsServiceSave).toHaveBeenCalledWith({ publicBaseUrl: "", consolePublicBaseUrl: "", expectedRevision: 0 });
  expect(saveOnboardingState).not.toHaveBeenCalled();
});
it.each([
  [Object.assign(new Error("private upstream details"), { code: "gateway.remote_unauthorized", status: 401 }), "凭据无效或已过期，请重新授权。"],
  [Object.assign(new Error("private upstream details"), { code: "gateway.forbidden", status: 403 }), "当前账号没有执行此操作的权限。"],
  [Object.assign(new Error("private upstream details"), { code: "gateway.unavailable", status: 503 }), "服务暂不可用，请稍后重试。"],
  [Object.assign(new Error("private upstream details"), { name: "TimeoutError" }), "请求超时，操作结果待确认；请先核对当前状态。"],
  [new Error("private upstream details"), "请求失败，请稍后重试。"],
])("平台检查失败显示原因并保留当前步骤：%s", async (error, message) => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  mount("platform-llm");
  await screen.findByText("平台 LLM 配置");
  vi.mocked(loadSetupReadiness).mockRejectedValue(error);
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  const feedback = await screen.findByRole("alert");
  expect(feedback.textContent).toContain(message);
  expect(feedback.textContent).toContain("当前步骤已保留");
  expect(feedback.textContent).not.toContain("private upstream details");
  expect(screen.getByText("平台 LLM 配置")).toBeTruthy();
  vi.mocked(loadSetupReadiness).mockResolvedValue(ready);
  await waitFor(() => expect(screen.getByRole("button", { name: "保存并继续" }).hasAttribute("disabled")).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  await screen.findByText("平台助手配置");
  expect(screen.queryByRole("alert")).toBeNull();
});
it("next 保留当前工作区目标，拒绝外部地址与路径穿越", () => {
  expect(setupDestination("w", "/w/w/tasks?status=open")).toBe("/w/w/tasks?status=open");
  for (const value of ["https://evil.test", "/w/other/tasks", "/w/w/onboarding?step=sandbox", "/w/w/../../account/profile", "/w/w/%2e%2e/%2e%2e/account/profile"]) {
    expect(setupDestination("w", value)).toBe("/w/w/chat");
  }
});

it("未完成的管理员即使review=1也必须保留平台配置门禁", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  mount("platform-llm&review=1");
  expect(await screen.findByText("平台 LLM 配置")).toBeTruthy();
  expect(screen.queryByText("可选个人配置")).toBeNull();
});

it.each(["personal-git", "personal-llm", "sandbox"])("管理员不能通过step=%s跳过缺失的平台前置", async step => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", platformRole: "admin", workspaceMemberships: [{ workspaceId: "w" }] } as never);
  vi.mocked(loadSetupReadiness).mockResolvedValue({ ...ready, "platform-embedding": false });
  mount(`${step}&review=1`);
  expect(await screen.findByText("平台 Embedding 配置")).toBeTruthy();
  expect(screen.queryByText("可选个人配置")).toBeNull();
  expect(saveOnboardingState).not.toHaveBeenCalled();
});

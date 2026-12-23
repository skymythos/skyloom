// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { operationMap } from "../api/operation-map";
import { OnboardingPage } from "./onboarding-page";

let embeddingRequired = false;
let requirements: (() => Promise<{ embeddingRequired: boolean }>) | undefined;
let completed = false;
let webhookRevision = 1;
const requests: string[] = [];

beforeEach(() => {
  embeddingRequired = false;
  requirements = undefined;
  completed = false;
  webhookRevision = 1;
  requests.length = 0;
  const handlers: Record<string, () => unknown> = {
    "auth.me": () => ({ userId: "u", displayName: "管理员", platformRole: "admin", isAdmin: true, workspaceMemberships: [{ workspaceId: "w" }] }),
    "account.onboarding.get": () => ({ version: 1, revision: 1, setupCompleted: completed, tourCompleted: false, tourDismissed: false }),
    "account.onboarding.save": () => ({ version: 1, revision: 2, setupCompleted: completed = true, tourCompleted: false, tourDismissed: false }),
    "account.onboarding.requirements": () => requirements ? requirements() : { embeddingRequired },
    "account.onboarding.hiddenConnectors": () => ({ ids: [] }),
    "admin.llmGateway.get": () => [{ id: "llm", models: [{ logicalName: "chat", modelId: "chat", supportedProtocols: ["openai-responses"] }] }],
    "admin.llmGateway.discoverModels": () => [],
    "admin.llmCredential.status": () => [{ gatewayId: "llm", configured: true, revision: 1 }],
    "admin.llmAgentModel.get": () => ({ gatewayId: "llm", model: "chat", revision: 1 }),
    "admin.embeddingGateway.get": () => [],
    "admin.embeddingCredential.status": () => [],
    "admin.embeddingGateway.options": () => ({ builtin: { available: false, models: [] }, custom: { gatewayId: "custom-embedding" } }),
    "admin.platformKnowledgeModel.list": () => [],
    "developmentEnvironment.list": () => [],
    "gitConnector.listAvailable": () => [],
    "user.gitCredential.status": () => [],
    "model.listAvailable": () => [],
    "user.llmCredential.status": () => [],
    "admin.gitConnector.list": () => [],
    "admin.trackerConnector.list": () => [],
  };
  // 渲染正式向导和子页面，只在 HTTP 边界替换部署及目录数据。
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(typeof input === "string" ? input : input instanceof URL ? input.href : input.url, "http://localhost").pathname;
    const alias = Object.keys(handlers).find(key => operationMap[key as keyof typeof operationMap]?.path === path);
    if (path === "/api/v1/connector-events/service") {
      const method = init?.method ?? (input instanceof Request ? input.method : "GET");
      if (method === "POST") webhookRevision = 1;
      requests.push("connector.events.service");
      return new Response(JSON.stringify({ code: "ok", info: "", data: { listenAddress: ":8081", consolePublicBaseUrl: "", publicBaseUrl: "", revision: webhookRevision } }));
    }
    if (path === "/api/v1/account/maas-get") return new Response(JSON.stringify({ code: "ok", info: "", data: { state: "unavailable", canRetry: false } }));
    if (!alias) throw new Error(`unexpected_request:${path}`);
    requests.push(alias);
    const data = await handlers[alias]();
    return new Response(JSON.stringify({ code: "ok", info: "", data, total: Array.isArray(data) ? data.length : 0 }));
  }));
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

function mount(step = "platform-git") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/w/onboarding?step=${step}`]}><Routes>
    <Route path="/w/:workspaceId/onboarding" element={<OnboardingPage />} />
    <Route path="/w/w/chat" element={<div>正式对话页面</div>} />
  </Routes></MemoryRouter></QueryClientProvider>);
}

it("未部署 LightRAG 且没有任何 Embedding 配置时，可以经过真实 Connector 页面完成初始化", async () => {
  mount();
  await screen.findByRole("heading", { name: "启用 Connector" });
  expect(screen.getByRole("list", { name: "初始化步骤" }).children).toHaveLength(5);
  expect(screen.queryByText("Embedding Gateway")).toBeNull();
  await waitFor(() => expect(screen.getByRole("button", { name: "保存并继续" }).hasAttribute("disabled")).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  await screen.findByLabelText("Webhook 公网地址");
  await waitFor(() => expect(screen.getByRole("button", { name: "保存并继续" }).hasAttribute("disabled")).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "保存并继续" }));
  await screen.findByRole("heading", { name: "从这里开始" });
  fireEvent.click(screen.getByRole("button", { name: "开始使用 SkyBot" }));
  await screen.findByText("正式对话页面");
  expect(requests).toContain("account.onboarding.save");
  expect(requests.some(name => name.startsWith("admin.embedding") || name === "admin.platformKnowledgeModel.list")).toBe(false);
});

it("LightRAG 已启用且 Embedding 缺失时，真实向导仍停在 Embedding 配置，不能跳到 Connector", async () => {
  embeddingRequired = true;
  mount();
  await screen.findByRole("heading", { name: "Embedding Gateway" });
  expect(screen.getByRole("list", { name: "初始化步骤" }).children).toHaveLength(6);
  expect(await screen.findByRole("combobox", { name: "选择模型网关" })).toBeTruthy();
  fireEvent.click(screen.getByRole("radio", { name: /配置独立 Embedding 服务/ }));
  expect(await screen.findByLabelText("服务地址")).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "启用 Connector" })).toBeNull();
  expect(requests).not.toContain("account.onboarding.save");
});

it("关闭 LightRAG 后重开旧 Embedding 链接，也不会再次要求配置", async () => {
  mount("platform-embedding");
  await screen.findByRole("heading", { name: "从这里开始" });
  expect(screen.queryByText("Embedding Gateway")).toBeNull();
  expect(requests.some(name => name.startsWith("admin.embedding"))).toBe(false);
});

it("部署要求尚未加载时先等待，不提前展示或跳过 Embedding", async () => {
  let resolve!: (value: { embeddingRequired: boolean }) => void;
  requirements = () => new Promise(value => { resolve = value; });
  mount();
  await waitFor(() => expect(requests).toContain("account.onboarding.requirements"));
  expect(screen.queryByRole("list", { name: "初始化步骤" })).toBeNull();
  expect(requests.some(name => name.startsWith("admin.embedding"))).toBe(false);
  resolve({ embeddingRequired: false });
  await screen.findByRole("heading", { name: "启用 Connector" });
  expect(screen.queryByText("Embedding Gateway")).toBeNull();
});

it("未部署 LightRAG 时，未配置 Webhook 仍阻止进入个人初始化", async () => {
  webhookRevision = 0;
  mount("personal-git");
  await screen.findByLabelText("Webhook 公网地址");
  expect(screen.queryByRole("heading", { name: "从这里开始" })).toBeNull();
  expect(requests).not.toContain("account.onboarding.save");
});

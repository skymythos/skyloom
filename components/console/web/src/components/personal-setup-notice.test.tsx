// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { listDevelopmentEnvironments } from "../lib/http-api";
import { loadSetupReadiness } from "../lib/onboarding-readiness";
import { PersonalSetupNotice } from "./personal-setup-notice";
vi.mock("../lib/http-api", () => ({ listDevelopmentEnvironments: vi.fn() }));
vi.mock("../lib/onboarding-readiness", () => ({ loadSetupReadiness: vi.fn() }));
afterEach(cleanup);
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(loadSetupReadiness).mockResolvedValue({ "personal-git": false, "personal-llm": false } as never);
});
function mount() { render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter><PersonalSetupNotice userId="u" workspaceId="w" /></MemoryRouter></QueryClientProvider>); }
it("未配置状态提供对应类型的深链，不要求再次确认", async () => {
  mount();
  expect((await screen.findByRole("link", { name: "Git Connector：访问私有仓库" })).getAttribute("href")).toBe("/w/w/connectors?connector=git");
  expect(screen.getByRole("link", { name: "模型 Connector：个人 Agent 执行" }).getAttribute("href")).toBe("/w/w/connectors?connector=model");
  expect(screen.getByRole("link", { name: "个人云电脑：运行代码与任务" }).getAttribute("href")).toBe("/w/w/development-environments");
  expect(screen.queryByRole("button")).toBeNull();
});
it("读取失败显示未知状态，不误报缺少 Git 或模型", async () => {
  vi.mocked(loadSetupReadiness).mockRejectedValue(new Error("offline"));
  mount();
  await screen.findByRole("status");
  expect(screen.queryByRole("link", { name: /Git Connector/ })).toBeNull();
  expect(screen.queryByRole("link", { name: /模型 Connector/ })).toBeNull();
});
it("就绪后不再显示提示", async () => {
  vi.mocked(loadSetupReadiness).mockResolvedValue({ "personal-git": true, "personal-llm": true } as never);
  vi.mocked(listDevelopmentEnvironments).mockResolvedValue([{ status: "running", desiredState: "running", ready: true, generation: 1, managedServices: [{ id: "workspace-api", health: { state: "healthy", checkedAt: new Date().toISOString() } }] }] as never);
  mount();
  await vi.waitFor(() => expect(listDevelopmentEnvironments).toHaveBeenCalled());
  expect(screen.queryByRole("complementary")).toBeNull();
});
it("从 Connector 返回时刷新尚未过期的就绪缓存，不继续误报缺项", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["onboarding", "readiness", "u", "w", false], { "personal-git": false, "personal-llm": false });
  vi.mocked(loadSetupReadiness).mockResolvedValue({ "personal-git": true, "personal-llm": true } as never);
  render(<QueryClientProvider client={client}><MemoryRouter><PersonalSetupNotice userId="u" workspaceId="w" /></MemoryRouter></QueryClientProvider>);
  await waitFor(() => expect(loadSetupReadiness).toHaveBeenCalledExactlyOnceWith(false, "w"));
  await waitFor(() => expect(screen.queryByRole("link", { name: /Git Connector/ })).toBeNull());
  expect(screen.queryByRole("link", { name: /模型 Connector/ })).toBeNull();
});

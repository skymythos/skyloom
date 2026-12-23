// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { AgentEnvironmentOnboarding } from "./agent-environment-onboarding";

afterEach(cleanup);

it.each([
  ["model-loading", "正在读取可用模型配置。"],
  ["model-error", "请重试读取模型配置，已有环境不会重新创建。"],
  ["model-unavailable", "请联系管理员为此会话配置可用模型。"],
] as const)("固定主会话%s状态不要求切换隐藏运行器", (state, copy) => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const { container } = render(<QueryClientProvider client={client}><MemoryRouter><AgentEnvironmentOnboarding userId="qa-user" workspaceId="qa-workspace" state={state} runtimeId="pi" onRetryModels={vi.fn(async () => {})} /></MemoryRouter></QueryClientProvider>);
  expect(screen.getByText(copy)).toBeTruthy();
  expect(container.textContent).not.toMatch(/运行器|运行时|Pi/);
  expect(screen.queryByRole("combobox", { name: "选择 Agent 运行时" })).toBeNull();
  client.clear();
});

it("其他会话保留运行器切换与原配置提示", () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter><AgentEnvironmentOnboarding userId="qa-user" workspaceId="qa-workspace" state="model-unavailable" runtimeId="pi" onRuntimeChange={vi.fn()} onRetryModels={vi.fn(async () => {})} /></MemoryRouter></QueryClientProvider>);
  expect(screen.getByText("可以切换运行时后重新检查，或联系管理员配置可用的模型。")).toBeTruthy();
  expect(screen.getByRole("combobox", { name: "选择 Agent 运行时" })).toBeTruthy();
  client.clear();
});

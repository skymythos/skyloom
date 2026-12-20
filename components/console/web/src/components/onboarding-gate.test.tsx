// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { getCurrentIdentity, getOnboardingState } from "../lib/auth-api";
import { OnboardingGate } from "./onboarding-gate";

vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  const getCurrentIdentity = vi.fn();
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity,
    getOnboardingState: vi.fn(),
    onboardingKey: (id: string) => ["account", "onboarding", id],
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: getCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
afterEach(cleanup);
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "u", workspaceMemberships: [{ workspaceId: "w" }] } as never);
});
function Destination() { const location = useLocation(); return <div>{location.pathname}{location.search}</div>; }
function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/w/tasks?status=open"]}><Routes>
    <Route path="/w/:workspaceId/tasks" element={<OnboardingGate><div>正式工作台</div></OnboardingGate>} />
    <Route path="/w/:workspaceId/onboarding" element={<Destination />} />
    <Route path="/login" element={<Destination />} />
  </Routes></MemoryRouter></QueryClientProvider>);
}
it("身份及首次状态读取完成前不渲染正式页面，保留目标路径", async () => {
  vi.mocked(getOnboardingState).mockResolvedValue({ setupCompleted: false } as never);
  mount();
  expect(screen.queryByText("正式工作台")).toBeNull();
  await screen.findByText("/w/w/onboarding?next=%2Fw%2Fw%2Ftasks%3Fstatus%3Dopen");
});
it("已完成配置允许 Sandbox 休眠时正常进入", async () => {
  vi.mocked(getOnboardingState).mockResolvedValue({ setupCompleted: true } as never);
  mount();
  await screen.findByText("正式工作台");
});
it("状态读取失败显示恢复操作，不放行也不伪装新用户", async () => {
  vi.mocked(getOnboardingState).mockRejectedValue(new Error("offline"));
  mount();
  await screen.findByRole("alert");
  expect(screen.queryByText("正式工作台")).toBeNull();
  expect(screen.getByRole("button", { name: "重试" })).toBeTruthy();
  await waitFor(() => expect(getOnboardingState).toHaveBeenCalledTimes(1));
});

it("未登录只读取一次身份并跳到登录，保留目标路径", async () => {
  vi.mocked(getCurrentIdentity).mockRejectedValue(Object.assign(new Error("unauthenticated"), { status: 401 }));
  mount();
  await screen.findByText("/login?next=%2Fw%2Fw%2Ftasks%3Fstatus%3Dopen");
  expect(screen.queryByText("正式工作台")).toBeNull();
  expect(getCurrentIdentity).toHaveBeenCalledTimes(1);
  expect(getOnboardingState).not.toHaveBeenCalled();
});
it("身份读取失败显示可重试错误而不挂载会重新读取身份的工作台", async () => {
  vi.mocked(getCurrentIdentity).mockRejectedValueOnce(Object.assign(new Error("unavailable"), { status: 503 }));
  vi.mocked(getOnboardingState).mockResolvedValue({ setupCompleted: true } as never);
  mount();
  await screen.findByRole("alert");
  expect(screen.queryByText("正式工作台")).toBeNull();
  expect(getCurrentIdentity).toHaveBeenCalledTimes(1);
  screen.getByRole("button", { name: "重试" }).click();
  await screen.findByText("正式工作台");
  expect(getCurrentIdentity).toHaveBeenCalledTimes(2);
});

// @vitest-environment jsdom
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { WorkNodeAgentEditor, hiredAgentPatch, type WorkNodeAgentValue } from "./worknode-agent-editor";
import { ConsolePreferencesProvider } from "./console-preferences";
import { HTTPClientError, getCurrentIdentity, getEmployeeWorkNodeDefinition } from "../lib/http-api";
import { colleagueApi } from "../lib/colleague-api";
vi.mock("../lib/http-api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/http-api")>();
  return { ...actual, getCurrentIdentity: vi.fn(), getEmployeeWorkNodeDefinition: vi.fn() };
});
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
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn() } }));
const spec = {
  title: "代码实现",
  prompt: "旧内嵌指令",
  model: "gateway/model",
  agentRuntime: "claude",
  skills: ["tdd@1"],
  mcp: [],
  allowSubagents: false,
  subagents: [],
  unitGate: "test",
  timeout: "20m",
};
const staff = {
  id: "employee-a",
  ownerUserId: "owner",
  name: "林序",
  kind: "specialist" as const,
  responsibility: "实现服务",
  revision: 1,
  lifecycle: "active" as const,
  status: "ready" as const,
  reasons: [],
  configuration: { responsibility: "实现服务", instructions: "检查结果", capabilities: [] },
};
function Harness({ hired = true, disabled = false }: { hired?: boolean; disabled?: boolean }) {
  const [value, setValue] = useState<WorkNodeAgentValue>(hired ? { ...spec, ...hiredAgentPatch(staff.id) } : spec);
  const location = useLocation();
  return (
    <>
      <WorkNodeAgentEditor
        workspaceId="ws"
        value={value}
        disabled={disabled}
        onChange={(patch) => setValue((current) => ({ ...current, ...patch }))}
      />
      <output data-testid="value">{JSON.stringify(value)}</output>
      <output data-testid="location">{location.pathname + location.search}</output>
    </>
  );
}
function mount(props?: Parameters<typeof Harness>[0], entry = "/w/ws/worknodes?create=1") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  return render(
    <MemoryRouter initialEntries={[entry]}>
      <ConsolePreferencesProvider>
        <QueryClientProvider client={client}>
          <Harness {...props} />
        </QueryClientProvider>
      </ConsolePreferencesProvider>
    </MemoryRouter>,
  );
}
const value = () => JSON.parse(screen.getByTestId("value").textContent ?? "{}");
beforeEach(() => {
  vi.resetAllMocks();
  localStorage.clear();
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner" } as Awaited<ReturnType<typeof getCurrentIdentity>>);
  vi.mocked(getEmployeeWorkNodeDefinition).mockResolvedValue({ employeeId: staff.id, displayName: staff.name, spec });
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [staff], page: 1, size: 20, total: 1 });
});
afterEach(cleanup);
describe("WorkNode 支持直接配置（默认）与雇佣 Employee 二选一互斥", () => {
  it("已雇佣员工为只读摘要，切到雇佣员工模式不展示本地 Prompt 或技能配置", async () => {
    mount();
    await screen.findByText(staff.name);
    expect(screen.queryByRole("radiogroup", { name: "Agent 来源" })).toBeNull();
    expect(screen.queryByRole("textbox", { name: "Prompt" })).toBeNull();
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(screen.getByRole("button", { name: "新建 Agent" })).toBeTruthy();
  });
  it("默认进入直接配置模式可编辑 Prompt、模型与 CLI，切换雇佣员工并选择员工后清空全部直配字段", async () => {
    const user = userEvent.setup();
    mount({ hired: false });
    expect(screen.getByRole("tab", { name: "直接配置" }).getAttribute("aria-selected")).toBe("true");
    expect((screen.getByRole("textbox", { name: "Prompt" }) as HTMLTextAreaElement).value).toBe(spec.prompt);
    await user.click(screen.getByRole("tab", { name: "雇佣员工" }));
    await user.click(screen.getByRole("button", { name: "选择 Agent" }));
    await user.click(await screen.findByRole("radio", { name: staff.name }));
    expect(screen.queryByRole("tab", { name: "AgentHub" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "分配到节点" }));
    await waitFor(() => expect(value().employee).toEqual({ id: staff.id }));
    expect(value()).toMatchObject({ prompt: "", model: "", skills: [], mcp: [], subagents: [], allowSubagents: false });
  });
  it("从雇佣员工切回直接配置清空 employee，取消选择员工保留原有配置", async () => {
    const user = userEvent.setup();
    mount({ hired: false });
    await user.click(screen.getByRole("tab", { name: "雇佣员工" }));
    await user.click(screen.getByRole("button", { name: "选择 Agent" }));
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(value().employee).toBeUndefined();
    expect(value().prompt).toBe(spec.prompt);
    await user.click(screen.getByRole("tab", { name: "直接配置" }));
    expect(screen.getByRole("textbox", { name: "Prompt" })).toBeTruthy();
  });
  it("目录不显示其他人的员工或退休员工", async () => {
    vi.mocked(colleagueApi.list).mockResolvedValue({
      items: [
        staff,
        { ...staff, id: "other", ownerUserId: "another", name: "他人员工" },
        { ...staff, id: "retired", name: "已退休", lifecycle: "retired" },
      ],
      page: 1,
      size: 20,
      total: 3,
    });
    const user = userEvent.setup();
    mount({ hired: false });
    await user.click(screen.getByRole("tab", { name: "雇佣员工" }));
    await user.click(screen.getByRole("button", { name: "选择 Agent" }));
    await screen.findByRole("radio", { name: staff.name });
    expect(screen.queryByRole("radio", { name: "他人员工" })).toBeNull();
    expect(screen.queryByRole("radio", { name: "已退休" })).toBeNull();
  });
  it("新建进入正式员工页并携带准确来源", async () => {
    const user = userEvent.setup();
    mount({ hired: false });
    await user.click(screen.getByRole("tab", { name: "雇佣员工" }));
    await user.click(screen.getByRole("button", { name: "新建 Agent" }));
    const path = screen.getByTestId("location").textContent!;
    expect(path).toContain("/w/ws/my-ai/agents/new?");
    expect(new URL(path, "https://fusion.invalid").searchParams.get("returnTo")).toBe("/w/ws/worknodes?create=1&employeeTarget=worknode");
    expect(value().prompt).toBe(spec.prompt);
  });
  it("创建成功返回只应用到来源并清理一次性参数", async () => {
    mount({ hired: false }, "/w/ws/worknodes?create=1&employeeTarget=worknode&createdEmployee=new-employee&createdEmployeeRevision=2");
    await waitFor(() => expect(value().employee).toEqual({ id: "new-employee" }));
    expect(screen.getByTestId("location").textContent).toBe("/w/ws/worknodes?create=1");
  });
  it("非当前来源的完成参数不会覆盖当前节点", async () => {
    mount({ hired: false }, "/w/ws/worknodes?create=1&employeeTarget=another&createdEmployee=new-employee&createdEmployeeRevision=2");
    await waitFor(() => expect(getCurrentIdentity).toHaveBeenCalled());
    expect(value().employee).toBeUndefined();
  });
  it("只读状态不提供新建或更换", async () => {
    mount({ disabled: true });
    await screen.findByText(staff.name);
    expect(screen.queryByRole("button", { name: "新建 Agent" })).toBeNull();
    expect(screen.queryByRole("button", { name: "更换" })).toBeNull();
  });
  it("历史节点引用的员工返回 409/404 时提示更换 Agent，瞬时错误仍允许重试", async () => {
    vi.mocked(getEmployeeWorkNodeDefinition).mockRejectedValueOnce(new HTTPClientError(409, "employee.not_ready", "employee.not_ready"));
    const user = userEvent.setup();
    mount();
    expect(await screen.findByText("当前绑定的执行员工不可用")).toBeTruthy();
    expect(screen.getByText(/该员工可能已删除、停用、未就绪或无权访问/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "重试" })).toBeNull();
    await user.click(screen.getAllByRole("button", { name: "更换" }).at(-1)!);
    expect(await screen.findByRole("dialog")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "取消" }));

    cleanup();
    vi.mocked(getEmployeeWorkNodeDefinition).mockRejectedValueOnce(new Error("network"));
    mount();
    expect(await screen.findByText("无法读取 Agent 配置，请重试。")).toBeTruthy();
    expect(screen.getByRole("button", { name: "重试" })).toBeTruthy();
  });
});

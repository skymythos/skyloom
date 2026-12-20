// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import type { ColleagueApi, Employee } from "../store/colleague-store";
import { StaffNavigation } from "./my-ai-navigation";
import { EmployeeRetireAction } from "./employee/employee-lifecycle-actions";

afterEach(cleanup);
const employee: Employee = { id: "worker", name: "审查员", kind: "specialist", responsibility: "审查文档", revision: 7, lifecycle: "active", status: "ready", reasons: [] };
const retained: Employee = { ...employee, id: "other", name: "保留员工" };
function setup(location = "/w/ws/my-ai?section=employees&employee=worker") {
  const list = vi.fn<ColleagueApi["list"]>().mockResolvedValue({ items: [employee, retained, { ...employee, id: "root", kind: "root" }, { ...employee, id: "retired", lifecycle: "retired", name: "已解雇员工" }], page: 1, size: 50, total: 4 });
  const retire = vi.fn<ColleagueApi["retire"]>();
  const api = { list, retire } as unknown as ColleagueApi;
  function Scene() { const location = useLocation(); return <><StaffNavigation ownerId="viewer" workspaceId="ws" search={location.search} api={api} /><output aria-label="当前路径">{location.search}</output></>; }
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={[location]}><Scene /></MemoryRouter></QueryClientProvider>);
  return { list, retire };
}
it("只给在职协作员工提供快捷解雇，取消和 Escape 不提交并回焦", async () => {
  const user = userEvent.setup();
  const { retire } = setup();
  await screen.findByRole("link", { name: /审查员/ });
  expect(screen.queryByRole("link", { name: /已解雇员工/ })).toBeNull();
  expect(screen.getAllByRole("button", { name: "解雇 审查员" })).toHaveLength(1);
  const trigger = screen.getByRole("button", { name: "解雇 审查员" });
  expect(trigger.className).toContain("group-focus-within:opacity-100");
  expect(trigger.className).toContain("opacity-100");
  expect(trigger.classList.contains("pointer-events-none")).toBe(false);
  expect(trigger.textContent).toBe("解雇");
  await user.click(trigger);
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "取消" }));
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(retire).not.toHaveBeenCalled();
  await user.click(trigger); await user.click(screen.getByRole("button", { name: "取消" }));
  expect(retire).not.toHaveBeenCalled();
});
it("解雇失败保留员工和上下文，重试使用同一幂等键，成功刷新侧栏并回 SkyBot", async () => {
  const user = userEvent.setup();
  const { list, retire } = setup();
  retire.mockRejectedValueOnce(new Error("offline")).mockImplementationOnce(async () => { list.mockResolvedValue({ items: [{ ...employee, lifecycle: "retired" }], page: 1, size: 50, total: 1 }); });
  await user.click(await screen.findByRole("button", { name: "解雇 审查员" }));
  await user.click(screen.getByRole("button", { name: "确认解雇" }));
  await screen.findByRole("alert");
  expect(screen.getByLabelText("当前路径").textContent).toContain("employee=worker");
  expect(screen.getByText("审查员")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "确认解雇" }));
  await waitFor(() => expect(screen.queryByRole("link", { name: /审查员/ })).toBeNull());
  expect(retire.mock.calls[0][0]).toMatchObject({ employeeId: "worker", expectedRevision: 7 });
  expect(retire.mock.calls[1][0].idempotencyKey).toBe(retire.mock.calls[0][0].idempotencyKey);
  await waitFor(() => expect(screen.getByLabelText("当前路径").textContent).toBe("?section=skybot"));
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("link", { name: /SkyBot/ })));
});
it("请求进行中禁止重复确认和 Escape，成功后只提交一次", async () => {
  const user = userEvent.setup();
  const { list, retire } = setup();
  let done!: () => void;
  retire.mockImplementation(() => new Promise<void>(resolve => { done = resolve; }));
  await user.click(await screen.findByRole("button", { name: "解雇 审查员" }));
  await user.click(screen.getByRole("button", { name: "确认解雇" }));
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).getByRole("button", { name: "取消" })).toHaveProperty("disabled", true);
  await user.keyboard("{Escape}"); expect(screen.getByRole("dialog")).toBeTruthy();
  list.mockResolvedValue({ items: [], page: 1, size: 50, total: 0 }); done();
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(retire).toHaveBeenCalledTimes(1);
});
it("解雇未选中的员工保留当前员工和页签上下文", async () => {
  const user = userEvent.setup();
  const { list, retire } = setup("/w/ws/my-ai?section=employees&employee=other&tab=experience");
  retire.mockImplementationOnce(async () => { list.mockResolvedValue({ items: [retained], page: 1, size: 50, total: 1 }); });
  await user.click(await screen.findByRole("button", { name: "解雇 审查员" }));
  await user.click(screen.getByRole("button", { name: "确认解雇" }));
  await waitFor(() => expect(screen.queryByRole("link", { name: /审查员/ })).toBeNull());
  expect(screen.getByRole("link", { name: /保留员工/ }).getAttribute("aria-current")).toBe("page");
  expect(screen.getByLabelText("当前路径").textContent).toBe("?section=employees&employee=other&tab=experience");
  expect(retire).toHaveBeenCalledTimes(1);
});
it.each([{ ...employee, kind: "root" as const }, { ...employee, lifecycle: "retired" as const }])("根员工或已解雇员工没有快捷解雇入口：$kind/$lifecycle", value => {
  const retire = vi.fn<ColleagueApi["retire"]>();
  render(<QueryClientProvider client={new QueryClient()}><EmployeeRetireAction employee={value} scope={{ ownerId: "viewer", workspaceId: "ws" }} api={{ retire } as unknown as ColleagueApi} fallbackFocusRef={{ current: null }} onRetired={vi.fn()} /></QueryClientProvider>);
  expect(screen.queryByRole("button", { name: /解雇/ })).toBeNull();
  expect(retire).not.toHaveBeenCalled();
});

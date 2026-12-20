// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import type { ColleagueApi, Employee } from "../../store/colleague-store";
import { ConsolePreferencesProvider } from "../console-preferences";
import { EmployeeHeader } from "./employee-components";

const employee: Employee = { id: "legacy", name: "天气员工", kind: "specialist", canTrain: true, responsibility: "", revision: 3, lifecycle: "active", status: "ready", reasons: [], configuration: { instructions: "核对天气来源。", capabilities: [], responsibility: "" } };
afterEach(cleanup);
function setup(value = employee) {
  const save = vi.fn<ColleagueApi["save"]>().mockResolvedValue({ ...value, revision: 4, shareAssetId: "definition" });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  client.setQueryData(["marketplace-assets", "workspace", "ws", "agent"], []);
  client.setQueryData(["marketplace-asset", "definition"], { scope: "workspace" });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter><EmployeeHeader employee={value} onStart={() => undefined} workspaceId="ws" scope={{ ownerId: "owner", workspaceId: "ws" }} api={{ save } as unknown as ColleagueApi} /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return { user: userEvent.setup(), save, client };
}
it("存量工作区员工原样保存补齐定义，失败以同一幂等键重试且刷新市场", async () => {
  const { user, save, client } = setup();
  save.mockRejectedValueOnce(new Error("offline"));
  await user.click(screen.getByRole("button", { name: "基本信息" }));
  const dialog = screen.getByRole("dialog");
  const submit = within(dialog).getByRole("button", { name: "保存基本信息" });
  expect(submit).toHaveProperty("disabled", false);
  await user.click(submit);
  await within(dialog).findByRole("alert");
  await user.click(submit);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  const first = save.mock.calls[0][0];
  expect(first).toMatchObject({ employeeId: "legacy", expectedRevision: 3, workspaceId: "ws", displayName: "天气员工", configuration: employee.configuration });
  expect(save.mock.calls[1][0].idempotencyKey).toBe(first.idempotencyKey);
  expect(client.getQueryData(["colleagues", "owner", "ws", "employee", "legacy"])).toMatchObject({ shareAssetId: "definition" });
  expect(client.getQueryState(["marketplace-assets", "workspace", "ws", "agent"])?.isInvalidated).toBe(true);
  expect(client.getQueryState(["marketplace-asset", "definition"])?.isInvalidated).toBe(true);
});
it.each([{ shareAssetId: "definition" }, { templateId: "template" }])("已有定义或雇佣模板无变更不重复保存：%j", async association => {
  const { user, save } = setup({ ...employee, ...association });
  await user.click(screen.getByRole("button", { name: "基本信息" }));
  expect(within(screen.getByRole("dialog")).getByRole("button", { name: "保存基本信息" })).toHaveProperty("disabled", true);
  expect(save).not.toHaveBeenCalled();
});

// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getMarketplaceAsset } from "../../lib/http-api";
import type { MarketplaceAsset } from "../../lib/types";
import { EmployeeShareDialog } from "./employee-share-dialog";
import { ApiClientError } from "../../api/errors";
import type { ColleagueApi, Employee } from "../../store/colleague-store";
import { ConsolePreferencesProvider } from "../console-preferences";
import { EmployeeHeader } from "./employee-components";

vi.mock("../../lib/http-api", async importOriginal => ({ ...await importOriginal<typeof import("../../lib/http-api")>(), getMarketplaceAsset: vi.fn() }));
beforeEach(() => vi.mocked(getMarketplaceAsset).mockReset());
afterEach(cleanup);
const employee: Employee = { id: "employee-1", name: "发布员工", kind: "specialist", canTrain: true, responsibility: "核对发布证据", revision: 5, lifecycle: "active", status: "ready", reasons: [], configuration: { responsibility: "核对发布证据", instructions: "先核对。", capabilities: [] } };
const scope = { ownerId: "owner", workspaceId: "ws" };

function setupVisibility() {
  const onShare = vi.fn().mockResolvedValue(undefined);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><EmployeeShareDialog assetId="definition-1" onShare={onShare} onClose={() => undefined} /></QueryClientProvider></ConsolePreferencesProvider>);
  return { user: userEvent.setup(), onShare };
}

it("读取当前公开范围，直接保存不会降回工作区", async () => {
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ id: "definition-1", scope: "public" } as MarketplaceAsset);
  const { user, onShare } = setupVisibility();
  await waitFor(() => expect(screen.getByRole("combobox", { name: "员工定义可见范围" }).textContent).toContain("公开市场"));
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(onShare).toHaveBeenCalledWith("public");
});

it("读取失败阻止保存，可原位重试并保留用户选择", async () => {
  vi.mocked(getMarketplaceAsset).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ id: "definition-1", scope: "public" } as MarketplaceAsset);
  const { user, onShare } = setupVisibility();
  await screen.findByRole("alert");
  expect(screen.getByRole("button", { name: "保存" })).toHaveProperty("disabled", true);
  expect(onShare).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "重试" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "保存" })).toHaveProperty("disabled", false));
  await user.click(screen.getByRole("combobox", { name: "员工定义可见范围" }));
  await user.click(screen.getByRole("option", { name: "当前 Workspace" }));
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(onShare).toHaveBeenCalledWith("workspace");
});


function setup(share: ColleagueApi["share"]) {
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  const api = { share } as unknown as ColleagueApi;
  const view = render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter><EmployeeHeader employee={employee} onStart={() => undefined} workspaceId="ws" scope={scope} api={api} /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return { user: userEvent.setup(), client, view };
}

it("共享提交员工身份、当前修订与范围，成功关闭并刷新员工", async () => {
  const share = vi.fn<NonNullable<ColleagueApi["share"]>>().mockResolvedValue({ employee: { ...employee, revision: 6 }, assetId: "asset-1", releaseId: "release-1", version: "1.2.0" });
  const { user, client } = setup(share);
  await user.click(screen.getByRole("button", { name: "可见范围" }));
  await user.click(within(screen.getByRole("dialog", { name: "可见范围" })).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(share).toHaveBeenCalledOnce());
  expect(share.mock.calls[0][0]).toMatchObject({ ...scope, employeeId: "employee-1", expectedRevision: 5, scope: "workspace", idempotencyKey: expect.any(String) });
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "可见范围" })).toBeNull());
  expect(client.getQueryData(["colleagues", "owner", "ws", "employee", "employee-1"])).toMatchObject({ id: "employee-1", revision: 6 });
});

it("共享失败保留对话框并在原位重试同一请求；服务端冲突后重新读取修订", async () => {
  const share = vi.fn<NonNullable<ColleagueApi["share"]>>().mockRejectedValueOnce(new Error("offline")).mockRejectedValueOnce(new ApiClientError(409, "revision_conflict", "changed", {})).mockResolvedValueOnce({ employee: { ...employee, revision: 7 }, assetId: "asset-1", releaseId: "release-1", version: "1.2.0" });
  const { user, client, view } = setup(share);
  await user.click(screen.getByRole("button", { name: "可见范围" }));
  const dialog = screen.getByRole("dialog", { name: "可见范围" });
  await user.click(within(dialog).getByRole("button", { name: "保存" }));
  expect(await within(dialog).findByRole("alert")).toBeTruthy();
  expect(screen.getByRole("dialog", { name: "可见范围" })).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(share).toHaveBeenCalledTimes(2));
  expect(share.mock.calls[1][0].idempotencyKey).toBe(share.mock.calls[0][0].idempotencyKey);
  expect(share.mock.calls[1][0].expectedRevision).toBe(5);
  const conflictKey = share.mock.calls[1][0].idempotencyKey;
  view.rerender(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter><EmployeeHeader employee={{ ...employee, revision: 6 }} onStart={() => undefined} workspaceId="ws" scope={scope} api={{ share } as unknown as ColleagueApi} /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  await user.click(within(screen.getByRole("dialog", { name: "可见范围" })).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(share).toHaveBeenCalledTimes(3));
  expect(share.mock.calls[2][0]).toMatchObject({ expectedRevision: 6 });
  expect(share.mock.calls[2][0].idempotencyKey).not.toBe(conflictKey);
});

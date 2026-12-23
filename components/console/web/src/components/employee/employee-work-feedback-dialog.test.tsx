// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ApiClientError } from "../../api/errors";
import type { ColleagueApi, Employee, EmployeeFeedback, EmployeeWorkRecord, Page } from "../../store/colleague-store";
import { ConsolePreferencesProvider } from "../console-preferences";
import { EmployeeWorkFeedbackDialog } from "./employee-work-feedback-dialog";

const employee: Employee = { id: "employee-1", name: "发布员工", kind: "specialist", canTrain: true, responsibility: "核对发布证据", revision: 5, lifecycle: "active", status: "ready", reasons: [], configuration: { responsibility: "核对发布证据", instructions: "先核对。", capabilities: [] } };
const scope = { ownerId: "owner", workspaceId: "ws" };
const record: EmployeeWorkRecord = { id: "record-1", evidenceId: "ev-1", goal: "核对发布", status: "completed", contribution: "", details: [] };
const feedbackItem: EmployeeFeedback = { id: "feedback-1", employeeId: "employee-1", authorUserId: "owner", workspaceId: "ws", content: "结果准确", workRecordId: "ev-1", createdAt: "2026-01-02T03:04:00Z" };
const records = (items: EmployeeWorkRecord[] = [record]): Page<EmployeeWorkRecord> => ({ items, page: 1, size: 10, total: items.length });
const feedbackPage = (items: EmployeeFeedback[]): Page<EmployeeFeedback> => ({ items, page: 1, size: 20, total: items.length });
afterEach(() => cleanup());

function setup(target = employee) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const api = {
    records: vi.fn().mockResolvedValue(records()),
    experience: vi.fn().mockResolvedValue({ items: [], nextCursor: "" }),
    listFeedback: vi.fn().mockResolvedValue(feedbackPage([])),
    submitFeedback: vi.fn(),
  } as unknown as ColleagueApi;
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter><EmployeeWorkFeedbackDialog employee={target} scope={scope} api={api} onClose={() => undefined} /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return { user: userEvent.setup(), api, client };
}

async function chooseRecord(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("combobox", { name: "关联工作记录" }));
  await user.click(await screen.findByRole("option", { name: "核对发布" }));
}

it("列出真实反馈，提交时只带证据记录并刷新列表", async () => {
  const { user, api } = setup();
  vi.mocked(api.submitFeedback!).mockImplementation(async () => { vi.mocked(api.listFeedback!).mockResolvedValue(feedbackPage([feedbackItem])); return feedbackItem; });
  expect(await screen.findByText("暂无反馈。")).toBeTruthy();
  await user.type(screen.getByLabelText("反馈内容"), "结果准确");
  await chooseRecord(user);
  await user.click(screen.getByRole("button", { name: "提交反馈" }));
  await waitFor(() => expect(api.submitFeedback).toHaveBeenCalledOnce());
  expect(vi.mocked(api.submitFeedback!).mock.calls[0][0]).toMatchObject({ ...scope, employeeId: "employee-1", content: "结果准确", workRecordId: "ev-1", idempotencyKey: expect.any(String) });
  expect(await screen.findByText("结果准确")).toBeTruthy();
  expect(screen.getByText("提交人 owner")).toBeTruthy();
  expect(screen.getByText("已关联工作记录")).toBeTruthy();
  expect(screen.getByLabelText("反馈内容")).toHaveProperty("value", "");
  expect(api.listFeedback).toHaveBeenCalledTimes(2);
});

it("反馈失败原位保留内容并复用幂等键；改内容后换新键", async () => {
  const { user, api } = setup();
  vi.mocked(api.submitFeedback!).mockRejectedValueOnce(new Error("offline")).mockResolvedValue(feedbackItem);
  await user.type(screen.getByLabelText("反馈内容"), "结果准确");
  await user.click(screen.getByRole("button", { name: "提交反馈" }));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.getByLabelText("反馈内容")).toHaveProperty("value", "结果准确");
  await user.click(screen.getByRole("button", { name: "提交反馈" }));
  await waitFor(() => expect(api.submitFeedback).toHaveBeenCalledTimes(2));
  expect(vi.mocked(api.submitFeedback!).mock.calls[1][0].idempotencyKey).toBe(vi.mocked(api.submitFeedback!).mock.calls[0][0].idempotencyKey);
  await user.type(screen.getByLabelText("反馈内容"), "补充");
  await user.click(screen.getByRole("button", { name: "提交反馈" }));
  await waitFor(() => expect(api.submitFeedback).toHaveBeenCalledTimes(3));
  expect(vi.mocked(api.submitFeedback!).mock.calls[2][0].idempotencyKey).not.toBe(vi.mocked(api.submitFeedback!).mock.calls[0][0].idempotencyKey);
});

it("只读员工也能提交反馈，服务端拒绝时显示真实原因", async () => {
  const { user, api } = setup({ ...employee, canTrain: false, lifecycle: "retired" });
  vi.mocked(api.submitFeedback!).mockRejectedValue(new ApiClientError(403, "forbidden", "forbidden", {}));
  await user.type(screen.getByLabelText("反馈内容"), "需要更多上下文");
  await user.click(screen.getByRole("button", { name: "提交反馈" }));
  const dialog = screen.getByRole("dialog", { name: "工作与反馈" });
  expect(await within(dialog).findByRole("alert")).toHaveProperty("textContent", "当前账号没有执行此操作的权限。");
  expect(screen.getByLabelText("反馈内容")).toHaveProperty("value", "需要更多上下文");
});

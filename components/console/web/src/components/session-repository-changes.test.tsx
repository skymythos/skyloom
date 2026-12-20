// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { SessionRepositoryChanges, type SessionRepositoryAccess } from "./session-repository-changes";

vi.mock("../lib/http-api", () => ({ listSessionRepositories: vi.fn(), getSessionRepositoryChanges: vi.fn(), getSessionRepositoryDiff: vi.fn() }));
vi.mock("./session-code-editor", () => ({ SessionCodeEditor: ({ original, value, readOnly }: { original: string; value: string; readOnly: boolean }) => <div data-testid="diff" data-readonly={readOnly}><pre>{original}</pre><pre>{value}</pre></div> }));
const repository = { path: "skills", name: "skills", branch: "main", head: "1234567890" };
const file = { path: "src/app.ts", status: "modified" as const };
const clients: QueryClient[] = [];
function show(access?: SessionRepositoryAccess) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } }); clients.push(client);
  render(<QueryClientProvider client={client}><SessionRepositoryChanges workspaceId="w" conversationId="c" access={access} /></QueryClientProvider>);
  return client;
}
afterEach(() => { cleanup(); clients.splice(0).forEach(client => client.clear()); });
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [repository], truncated: false });
  vi.mocked(api.getSessionRepositoryChanges).mockResolvedValue({ repository, files: [file], truncated: false });
  vi.mocked(api.getSessionRepositoryDiff).mockResolvedValue({ ...file, original: "before", modified: "after", binary: false, truncated: false });
});

it("仓库、变更和 diff 全部使用注入访问层且不回退真实接口", async () => {
  const access: SessionRepositoryAccess = {
    list: vi.fn<typeof api.listSessionRepositories>().mockResolvedValue({ repositories: [repository], truncated: false }),
    changes: vi.fn<typeof api.getSessionRepositoryChanges>().mockResolvedValue({ repository, files: [file], truncated: false }),
    diff: vi.fn<typeof api.getSessionRepositoryDiff>().mockResolvedValue({ ...file, original: "thread base", modified: "thread change", binary: false, truncated: false }),
  };
  show(access);
  expect(await screen.findByText("thread change")).toBeTruthy();
  expect(access.list).toHaveBeenCalledWith("w", "c");
  expect(access.changes).toHaveBeenCalledWith("w", "c", "skills");
  expect(access.diff).toHaveBeenCalledWith("w", "c", "skills", "src/app.ts");
  await userEvent.click(screen.getByRole("button", { name: "刷新仓库变更" }));
  await waitFor(() => expect(access.diff).toHaveBeenCalledTimes(2));
  expect(api.listSessionRepositories).not.toHaveBeenCalled();
  expect(api.getSessionRepositoryChanges).not.toHaveBeenCalled();
  expect(api.getSessionRepositoryDiff).not.toHaveBeenCalled();
});

it("按仓库查询 HEAD 与磁盘内容，刷新后读取新 diff", async () => {
  const user = userEvent.setup(); show();
  expect((await screen.findByTestId("diff")).dataset.readonly).toBe("true");
  expect(screen.getByText("before")).toBeTruthy(); expect(screen.getByText("after")).toBeTruthy();
  expect(api.getSessionRepositoryChanges).toHaveBeenCalledWith("w", "c", "skills");
  expect(api.getSessionRepositoryDiff).toHaveBeenCalledWith("w", "c", "skills", "src/app.ts");
  expect(screen.getByText("HEAD 12345678 → 工作区")).toBeTruthy();
  vi.mocked(api.getSessionRepositoryDiff).mockResolvedValue({ ...file, original: "before", modified: "agent saved again", binary: false, truncated: false });
  await user.click(screen.getByRole("button", { name: "刷新仓库变更" }));
  expect(await screen.findByText("agent saved again")).toBeTruthy();
});

it("键盘选择删除文件，基线保持原文而修改侧为空", async () => {
  const user = userEvent.setup();
  vi.mocked(api.getSessionRepositoryChanges).mockResolvedValue({ repository, files: [file, { path: "removed.ts", status: "deleted" }], truncated: false });
  vi.mocked(api.getSessionRepositoryDiff).mockImplementation(async (_w, _c, _r, path) => ({ path, status: path === "removed.ts" ? "deleted" : "modified", original: path === "removed.ts" ? "removed content" : "before", modified: path === "removed.ts" ? "" : "after", binary: false, truncated: false }));
  show(); await screen.findByTestId("diff");
  await user.click(screen.getByRole("tab", { name: "src/app.ts 修改" })); await user.keyboard("{ArrowDown}");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("tab", { name: "removed.ts 删除" })));
  expect(await screen.findByText("removed content")).toBeTruthy();
  expect(screen.queryByText("before")).toBeNull();
});

it("仓库切换不闪现上个仓库的相同文件内容", async () => {
  const user = userEvent.setup();
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [repository, { ...repository, path: "other", name: "other" }], truncated: false });
  let resolveOther!: (value: Awaited<ReturnType<typeof api.getSessionRepositoryChanges>>) => void;
  vi.mocked(api.getSessionRepositoryChanges).mockImplementation(async (_w, _c, repo) => repo === "skills" ? { repository, files: [file], truncated: false } : new Promise(resolve => { resolveOther = resolve; }));
  show(); await screen.findByText("after");
  await user.click(screen.getByRole("combobox", { name: "选择仓库" }));
  await user.click(screen.getByRole("option", { name: "other" }));
  expect(screen.queryByTestId("diff")).toBeNull();
  expect(await screen.findByText("正在读取变更")).toBeTruthy();
  resolveOther({ repository: { ...repository, path: "other" }, files: [], truncated: false });
  expect(await screen.findByText("工作区没有变更")).toBeTruthy();
});

it.each([
  [{ binary: true, truncated: false }, "二进制文件已变化"],
  [{ binary: false, truncated: true }, "文件过大，无法完整展示差异"],
])("特殊文件明确状态且不展示误导性部分 diff", async (flags, title) => {
  vi.mocked(api.getSessionRepositoryDiff).mockResolvedValue({ ...file, original: "partial", modified: "partial2", ...flags });
  show(); expect(await screen.findByText(title)).toBeTruthy(); expect(screen.queryByTestId("diff")).toBeNull();
});

it("区分仓库读取失败与没有仓库，支持重试", async () => {
  const user = userEvent.setup(); vi.mocked(api.listSessionRepositories).mockRejectedValueOnce(new Error("unavailable")); show();
  expect(await screen.findByText("无法读取仓库")).toBeTruthy(); expect(screen.queryByText("尚无 Git 仓库")).toBeNull();
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false });
  await user.click(screen.getByRole("button", { name: "重试" })); expect(await screen.findByText("尚无 Git 仓库")).toBeTruthy();
});

it("后台读取失败时隐藏旧 diff 并明确失败", async () => {
  const user = userEvent.setup(); show(); await screen.findByTestId("diff");
  vi.mocked(api.getSessionRepositoryDiff).mockRejectedValue(new Error("file removed"));
  await user.click(screen.getByRole("button", { name: "刷新仓库变更" }));
  expect(await screen.findByText("无法读取文件差异")).toBeTruthy(); expect(screen.queryByTestId("diff")).toBeNull();
});

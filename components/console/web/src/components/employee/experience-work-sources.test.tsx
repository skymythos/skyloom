// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ColleagueApi, EvidenceVersion, Experience } from "../../store/colleague-store";
import { EmployeeExperienceList } from "./employee-components";

afterEach(async () => {
  cleanup();
  // Radix 卸载后延迟回焦，须在 jsdom 环境销毁前完成。
  await new Promise<void>((resolve) => setTimeout(resolve, 0));
});
const entry: Experience = {
  id: "experience1", employeeId: "root1", title: "发布检查", content: "先检查回滚路径", kind: "accumulated",
  scope: "本人通用", status: "effective", revision: 2, gaps: [], evidenceRefs: ["e1", "e2"],
};
const failed = { id: "e1", goal: "工作 task1", status: "failure", contribution: "", deliveredAt: "2026-10-18T07:30:00Z", href: "/w/ws1/tasks/task1", details: ["执行记录 attempt1"] };
const succeeded = { ...failed, id: "e2", status: "success", details: ["执行记录 attempt2"] };
function setup(result: EvidenceVersion[] | Error, currentSources = [] as typeof failed[], value = entry) {
  const history = result instanceof Error ? vi.fn().mockRejectedValue(result) : vi.fn().mockResolvedValue({ items: result, nextCursor: "", currentSources });
  const api = { history } as unknown as ColleagueApi;
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
    <MemoryRouter><EmployeeExperienceList items={[value]} scope={{ ownerId: "alice", workspaceId: "ws1" }} api={api} onChanged={vi.fn()} /></MemoryRouter>
  </QueryClientProvider>);
  return { history, user: userEvent.setup() };
}
const version = { revision: 2, title: entry.title, content: entry.content, evidenceRefs: [] };

describe("经验来源中的工作证据", () => {
  it("已忘记的员工记忆只读，不提供后端禁止的修改和重复忘记", () => {
    setup([version], [], { ...entry, status: "excluded" });
    expect(screen.getByText(entry.content!)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "修改 发布检查" })).toBeNull();
    expect(screen.queryByRole("button", { name: "忘记 发布检查" })).toBeNull();
    expect(screen.getByRole("button", { name: "更多 发布检查" })).toBeTruthy();
  });
  it("从真实来源按钮直接查看执行结果，跨版本去重但保留同工作的两次尝试", async () => {
    const { history, user } = setup([version, { ...version, revision: 1 }], [failed, succeeded]);
    const trigger = screen.getByRole("button", { name: "更多 发布检查" });
    await user.click(trigger);
    await user.click(screen.getByRole("menuitem", { name: "来源与历史" }));
    const sources = await screen.findByRole("region", { name: "关联工作" });
    expect(within(sources).getAllByRole("article")).toHaveLength(2);
    expect(within(sources).getByText("执行失败")).toBeTruthy();
    expect(within(sources).getByText("执行成功")).toBeTruthy();
    expect(within(sources).getAllByText(/^采集于/)).toHaveLength(2);
    expect(within(sources).getAllByRole("link", { name: "查看原工作" }).map(link => link.getAttribute("href"))).toEqual(["/w/ws1/tasks/task1", "/w/ws1/tasks/task1"]);
    expect(history).toHaveBeenCalledWith({ ownerId: "alice", workspaceId: "ws1", employeeId: "root1", entryId: "experience1", cursor: "", evidenceRefs: entry.evidenceRefs }, expect.any(AbortSignal));
    await user.click(screen.getByRole("button", { name: "历史记录 2" }));
    expect(screen.getByRole("heading", { name: "版本历史" })).toBeTruthy();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(trigger);
  });

  it("当前没有可读证据时保留原生正文历史，不给旧版本补造来源", async () => {
    const { user } = setup([version]);
    await user.click(screen.getByRole("button", { name: "更多 发布检查" }));
    await user.click(screen.getByRole("menuitem", { name: "来源与历史" }));
    const sources = await screen.findByRole("region", { name: "关联工作" });
    expect(within(sources).getByText("暂无可查看的工作证据。")).toBeTruthy();
    expect(within(sources).queryByRole("article")).toBeNull();
    await user.click(screen.getByRole("button", { name: "历史记录 1" }));
    expect(screen.getAllByText("先检查回滚路径")).toHaveLength(2);
    expect(screen.queryByText("e1")).toBeNull();
  });

  it("版本读取失败仍显示错误，不显示空证据成功态", async () => {
    const { user } = setup(new Error("unavailable"));
    await user.click(screen.getByRole("button", { name: "更多 发布检查" }));
    await user.click(screen.getByRole("menuitem", { name: "来源与历史" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "关联工作" })).toBeNull();
  });
});

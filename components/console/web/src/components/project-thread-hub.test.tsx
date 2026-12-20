// @vitest-environment jsdom
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ChatProjectThread } from "../api/chat-projects";
import { ProjectThreadHub, threadHubGroup } from "./project-thread-hub";
const thread = (id: string, extra: Partial<ChatProjectThread> = {}) => ({ id, title: id, objective: `${id} objective`, state: "active", activeTurnCount: 0, updatedAt: "2026-10-29T00:00:00Z", ...extra }) as ChatProjectThread;
afterEach(cleanup);
describe("compact thread overview", () => {
  it("groups only current authoritative accepted work as resolved", () => {
    expect(threadHubGroup(thread("legacy", { lastTurnStatus: "succeeded", reviewStatus: "accepted" }))).toBe("review");
    expect(threadHubGroup(thread("accepted", { overview: { boardColumn: "done" } }))).toBe("resolved");
    expect(threadHubGroup(thread("archived", { archived: true, overview: { boardColumn: "done" } }))).toBe("archived");
    expect(threadHubGroup(thread("discussion", { kind: "discussion" }))).toBe("discussion");
    expect(threadHubGroup(thread("archived-discussion", { archived: true, kind: "discussion" }))).toBe("archived");
    expect(threadHubGroup(thread("review", { overview: { boardColumn: "review" } }))).toBe("review");
    expect(threadHubGroup(thread("working", { lastTurnStatus: "running" }))).toBe("working");
  });
  it("keeps empty groups compact, shows five rows then more, and opens conversation directly", async () => {
    const user = userEvent.setup();
    const onOpen = vi.fn();
    const items = Array.from({ length: 7 }, (_, index) => thread(`thread-${index}`));
    render(<ProjectThreadHub items={items} onOpen={onOpen} onCleanup={vi.fn()} dispatchFor={() => null} />);
    const working = screen.getByRole("region", { name: "进行中" });
    expect(within(working).getAllByRole("article")).toHaveLength(5);
    expect(screen.queryByRole("region", { name: "已完成" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "显示更多（2）" }));
    expect(within(working).getAllByRole("article")).toHaveLength(7);
    await user.click(within(screen.getByRole("article", { name: "thread-0" })).getByRole("button", { name: /thread-0 objective/ }));
    expect(onOpen).toHaveBeenCalledWith(items[0], false);
    await user.click(within(working).getByRole("button", { name: "进行中7" }));
    expect(within(working).queryByRole("article")).toBeNull();
  });
  it("支持审批状态识别、selectedId 高亮及 onInspect 原位选中", async () => {
    const user = userEvent.setup();
    const onOpen = vi.fn();
    const onInspect = vi.fn();
    const item = thread("ap-1", { overview: { boardColumn: "blocked" } });
    render(<ProjectThreadHub items={[item]} selectedId="ap-1" pendingApprovalThreadIds={new Set(["ap-1"])} onInspect={onInspect} onOpen={onOpen} onCleanup={vi.fn()} dispatchFor={() => null} />);
    const article = screen.getByRole("article", { name: "ap-1" });
    expect(article.getAttribute("data-selected")).toBe("true");
    expect(within(article).getByText("待批准")).toBeTruthy();
    await user.click(within(article).getByRole("button", { name: /ap-1 objective/ }));
    expect(onInspect).toHaveBeenCalledExactlyOnceWith(item);
    expect(onOpen).not.toHaveBeenCalled();
  });
});

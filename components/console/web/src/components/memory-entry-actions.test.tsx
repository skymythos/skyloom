// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { MemoryEntryCard } from "./memory-entry-card";
import { MemoryEntryActions } from "./memory-entry-actions";

afterEach(cleanup);

it("正文直接可读，主要操作一致；更多菜单支持键盘和来源关闭回焦", async () => {
  const edit = vi.fn(), forget = vi.fn(), toggle = vi.fn(), history = vi.fn();
  render(<MemoryEntryCard id="one" title="交付约定" actions={<MemoryEntryActions title="交付约定" onEdit={edit} onForget={forget} onToggle={toggle} onHistory={history} source={<p>来自本人的交付要求</p>} />}><p>发布前核对回滚路径。</p></MemoryEntryCard>);
  const user = userEvent.setup();
  expect(screen.getByText("发布前核对回滚路径。")).toBeTruthy();
  expect(screen.queryByText("来自本人的交付要求")).toBeNull();
  expect(screen.queryByRole("menuitem")).toBeNull();
  await user.click(screen.getByRole("button", { name: "修改 交付约定" }));
  await user.click(screen.getByRole("button", { name: "忘记 交付约定" }));
  expect(edit).toHaveBeenCalledOnce();
  expect(forget).toHaveBeenCalledOnce();
  const more = screen.getByRole("button", { name: "更多 交付约定" });
  more.focus();
  await user.keyboard("{Enter}");
  await user.click(screen.getByRole("menuitem", { name: "查看来源" }));
  await screen.findByRole("dialog", { name: "查看来源" });
  expect(screen.getByText("来自本人的交付要求")).toBeTruthy();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(more));
  await user.keyboard("{Enter}");
  await user.click(screen.getByRole("menuitem", { name: "历史记录" }));
  await waitFor(() => expect(history).toHaveBeenCalledOnce());
  expect(document.activeElement).toBe(more);
});

it("缺少权限或能力时不补造修改、忘记和历史入口", () => {
  render(<MemoryEntryActions title="受限来源" onDetails={vi.fn()} />);
  expect(screen.queryByRole("button", { name: "修改 受限来源" })).toBeNull();
  expect(screen.queryByRole("button", { name: "忘记 受限来源" })).toBeNull();
  expect(screen.getAllByRole("button")).toHaveLength(1);
});

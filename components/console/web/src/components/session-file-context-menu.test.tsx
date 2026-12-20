// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { SessionFileContextMenu } from "./session-file-context-menu";

afterEach(cleanup);

it.each(["rename", "delete"] as const)("右键打开时固定目标，选择 %s 后回调领域动作", async (action) => {
  const user = userEvent.setup();
  const onTarget = vi.fn();
  const onOperation = vi.fn();
  const onClick = vi.fn();
  render(<SessionFileContextMenu name="notes.md" onTarget={onTarget} onOperation={onOperation}><button type="button" onClick={onClick}>打开 notes.md</button></SessionFileContextMenu>);
  const trigger = screen.getByRole("button", { name: "打开 notes.md" });
  await user.click(trigger);
  expect(onClick).toHaveBeenCalledOnce();
  expect(onTarget).not.toHaveBeenCalled();
  fireEvent.contextMenu(trigger);
  const menu = await screen.findByRole("menu", { name: "notes.md" });
  expect(menu.textContent).toContain("notes.md");
  expect(onTarget).toHaveBeenCalledOnce();
  expect(onOperation).not.toHaveBeenCalled();
  await user.click(screen.getByRole("menuitem", { name: action === "rename" ? "重命名选中项" : "删除选中项" }));
  expect(onOperation).toHaveBeenCalledExactlyOnceWith(action);
  expect(onTarget).toHaveBeenCalledOnce();
  expect(onTarget.mock.invocationCallOrder[0]).toBeLessThan(onOperation.mock.invocationCallOrder[0]!);
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
});

it("键盘可选择管理动作且 Escape 取消不调用操作", async () => {
  const user = userEvent.setup();
  const onTarget = vi.fn();
  const onOperation = vi.fn();
  render(<SessionFileContextMenu name="src" onTarget={onTarget} onOperation={onOperation}><button type="button">展开 src</button></SessionFileContextMenu>);
  const trigger = screen.getByRole("button", { name: "展开 src" });
  trigger.focus();
  fireEvent.contextMenu(trigger);
  await screen.findByRole("menu");
  await user.keyboard("{ArrowDown}{Escape}");
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
  expect(document.activeElement).toBe(trigger);
  expect(onOperation).not.toHaveBeenCalled();
  fireEvent.contextMenu(trigger);
  await screen.findByRole("menu");
  await user.keyboard("{End}{Enter}");
  expect(onOperation).toHaveBeenCalledExactlyOnceWith("delete");
  expect(onTarget).toHaveBeenCalledTimes(2);
});

it("只读文件不打开管理菜单，也不改变目标或干扰原行点击", async () => {
  const user = userEvent.setup();
  const onTarget = vi.fn();
  const onClick = vi.fn();
  const { container } = render(<SessionFileContextMenu name="readme.md" onTarget={onTarget}><button type="button" onClick={onClick}>打开 readme.md</button></SessionFileContextMenu>);
  const trigger = screen.getByRole("button", { name: "打开 readme.md" });
  expect(container.firstElementChild).toBe(trigger);
  fireEvent.contextMenu(trigger);
  expect(screen.queryByRole("menu")).toBeNull();
  expect(onTarget).not.toHaveBeenCalled();
  await user.click(trigger);
  expect(onClick).toHaveBeenCalledOnce();
});

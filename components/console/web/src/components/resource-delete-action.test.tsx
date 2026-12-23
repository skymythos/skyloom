// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ResourceDeleteAction } from "./resource-delete-action";

afterEach(cleanup);

it("explains the missing historical creator to keyboard users without allowing deletion", async () => {
  const onDelete = vi.fn();
  const user = userEvent.setup();
  render(<ResourceDeleteAction allowed={false} creatorKnown={false} label="删除历史流程" onDelete={onDelete} />);
  const button = screen.getByRole("button", { name: "删除历史流程" }) as HTMLButtonElement;
  expect(button.getAttribute("aria-disabled")).toBe("true");
  expect(button.classList.contains("t-is-disabled")).toBe(true);
  await user.tab();
  expect((await screen.findByRole("tooltip")).textContent).toContain("此历史资源未记录创建者");
  await user.keyboard("{Enter}");
  expect(onDelete).not.toHaveBeenCalled();
});

it("explains independent deletion permission for another creator's resource", async () => {
  const user = userEvent.setup();
  render(<ResourceDeleteAction allowed={false} creatorKnown label="删除他人的流程" onDelete={vi.fn()} />);
  await user.tab();
  expect((await screen.findByRole("tooltip")).textContent).toContain("仅创建者、工作区管理员或平台管理员可删除");
});

it("offers an enabled text action to a permitted user", async () => {
  const onDelete = vi.fn();
  render(<ResourceDeleteAction allowed creatorKnown={false} label="删除历史流程" onDelete={onDelete} />);
  await userEvent.click(screen.getByRole("button", { name: "删除历史流程" }));
  expect(onDelete).toHaveBeenCalledOnce();
});

// @vitest-environment jsdom
import { useState } from "react";
import { render, screen, cleanup } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { RoleWorkIntentControl, type RoleWorkIntent } from "./role-work-intent";

afterEach(cleanup);
it("没有已核对的工作时仅允许交流，pending 时禁用受控选择", async () => {
  const user = userEvent.setup();
  const view = render(<RoleWorkIntentControl value="discussion" onChange={() => {}} busy={false} />);
  await user.click(screen.getByRole("combobox", {name:"成员输入用途"}));
  expect(screen.getByRole("option", {name:"修改当前工作需求"}).getAttribute("aria-disabled")).toBe("true");
  await user.keyboard("{Escape}");
  view.rerender(<RoleWorkIntentControl value="discussion" onChange={() => {}} busy={true} requirementRevision={2} />);
  expect(screen.getByRole("combobox", {name:"成员输入用途"}).hasAttribute("disabled")).toBe(true);
});
it("键盘选择变更并恢复触发器焦点，显示冻结所需的当前版本", async () => {
  function Fixture() { const [value,setValue]=useState<RoleWorkIntent>("discussion");return <RoleWorkIntentControl value={value} onChange={setValue} busy={false} requirementRevision={1000} />; }
  const user = userEvent.setup();
  render(<Fixture />);
  const trigger=screen.getByRole("combobox", {name:"成员输入用途"});
  trigger.focus();
  await user.keyboard("{Enter}{End}{Enter}");
  expect(trigger.textContent).toContain("修改当前工作需求");
  expect(document.activeElement).toBe(trigger);
  expect(screen.getByText("将更新当前需求版本 1000，并通知 SkyBot。")).toBeTruthy();
});

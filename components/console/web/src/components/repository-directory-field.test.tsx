// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, expect, it } from "vitest";
import { RepositoryDirectoryField } from "./repository-directory-field";

afterEach(cleanup);
function mount(defaultName = ".github") {
  function Parent() {
    const [value, setValue] = useState<string>();
    return <><RepositoryDirectoryField defaultName={defaultName} value={value} onChange={setValue} /><output>{value === undefined ? "default" : value}</output></>;
  }
  render(<Parent />); return userEvent.setup();
}
it("默认保持原名；开启重写、错误关联、修正和关闭重写共用父草稿", async () => {
  const user = mount();
  expect(screen.getByText("默认目录：.github")).toBeTruthy();
  expect(screen.queryByRole("textbox")).toBeNull();
  await user.click(screen.getByRole("checkbox", { name: "重写仓库目录名" }));
  const input = screen.getByRole("textbox", { name: "仓库目录名" });
  expect(input).toHaveProperty("value", ".github");
  await user.clear(input); await user.type(input, "../bad");
  expect(input.getAttribute("aria-invalid")).toBe("true");
  const error = screen.getByRole("alert"); expect(input.getAttribute("aria-describedby")).toContain(error.id);
  await user.clear(input); expect(screen.getByRole("alert").textContent).toContain("不能为空");
  await user.type(input, "MyDocs"); expect(input.getAttribute("aria-invalid")).toBe("false");
  expect(document.activeElement).toBe(input);
  await user.click(screen.getByRole("checkbox", { name: "重写仓库目录名" }));
  expect(screen.queryByRole("textbox")).toBeNull(); expect(screen.getByRole("status").textContent).toBe("default");
  expect(screen.getByText("默认目录：.github")).toBeTruthy();
});
it("非法默认名不静默重写，提示用户选择别名", async () => {
  const user = mount(".git");
  expect(screen.getByRole("alert").textContent).toContain("不能为");
  await user.click(screen.getByRole("checkbox", { name: "重写仓库目录名" }));
  expect(screen.getByRole("textbox")).toHaveProperty("value", ".git");
  await user.clear(screen.getByRole("textbox")); await user.type(screen.getByRole("textbox"), "git-config");
  expect(screen.queryByRole("alert")).toBeNull();
});

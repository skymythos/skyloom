// @vitest-environment jsdom
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { TaskDiffView } from "./task-diff-view";
import { ConsolePreferencesProvider } from "./console-preferences";

afterEach(() => { cleanup(); localStorage.clear(); });
const patch = [
  "diff --git a/src/app.ts b/src/app.ts", "--- a/src/app.ts", "+++ b/src/app.ts", "@@ -39,2 +39,3 @@",
  " unchanged", "-before", "+after", "+新增行", "@@ -80 +81 @@", "-last", "+end", "\\ No newline at end of file",
  "diff --git a/old.md b/new.md", "similarity index 100%", "rename from old.md", "rename to new.md",
  "diff --git a/image.png b/image.png", "Binary files a/image.png and b/image.png differ", "",
].join("\n");

it("文件显示数量并用键盘独立折叠，正文包含旧新行号与增删语义", async () => {
  const user = userEvent.setup(); render(<TaskDiffView content={patch} />);
  const first = screen.getByRole("button", { name: "src/app.ts · 修改 · +3 -2" });
  expect(first.getAttribute("aria-expanded")).toBe("false");
  await user.tab(); expect(document.activeElement).toBe(first);
  await user.keyboard("{Enter}");
  expect(screen.getByText("已省略 38 行未变更内容")).toBeTruthy();
  const before = screen.getByText("before").closest("tr")!;
  expect(before.dataset.diffKind).toBe("deletion");
  expect(within(before).getAllByRole("cell").map((cell) => cell.textContent)).toEqual(["40", "", "-", "before"]);
  const after = screen.getByText("after").closest("tr")!;
  expect(after.dataset.diffKind).toBe("addition");
  expect(within(after).getAllByRole("cell").map((cell) => cell.textContent)).toEqual(["", "40", "+", "after"]);
  await user.keyboard("{Enter}");
  expect(first.getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByText("before")).toBeNull();
  expect(document.activeElement).toBe(first);
  await user.tab(); await user.keyboard(" ");
  expect(screen.getByText("文件属性或路径已变更，没有文本差异。")).toBeTruthy();
  expect(screen.getByRole("button", { name: "old.md → new.md · 重命名 · +0 -0" }).getAttribute("aria-expanded")).toBe("true");
  await user.click(first);
  expect(screen.getByText("before")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "image.png · 修改 · +0 -0" }));
  expect(screen.getByText("二进制文件已变更，无法显示文本差异。")).toBeTruthy();
});

it("空补丁与无法解析的补丁使用不同反馈，原文以文本展示", () => {
  const { rerender } = render(<TaskDiffView content="" />);
  expect(screen.getByText(/没有代码差异/)).toBeTruthy();
  rerender(<TaskDiffView content="<script>unsupported patch</script>" />);
  expect(screen.getByText("无法解析此补丁，显示原始内容。")).toBeTruthy();
  expect(document.querySelector("pre")?.textContent).toBe("<script>unsupported patch</script>");
  expect(document.querySelector("script")).toBeNull();
});

it("英文标签与只读差异区域遵循 Console 语言设置", async () => {
  localStorage.setItem("fusion-language", "en");
  render(<ConsolePreferencesProvider><TaskDiffView content={patch} /></ConsolePreferencesProvider>);
  expect(screen.getByRole("button", { name: "src/app.ts · Modified · +3 -2" })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "src/app.ts · Modified · +3 -2" }));
  expect(screen.getByRole("region", { name: "File differences for src/app.ts" }).getAttribute("tabindex")).toBe("0");
  expect(screen.getByText("38 unchanged lines omitted")).toBeTruthy();
});

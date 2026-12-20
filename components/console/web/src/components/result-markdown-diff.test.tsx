// @vitest-environment jsdom
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { ResultMarkdown } from "./result-markdown";
afterEach(cleanup);
it("结果中的 diff 默认收起并可展开", async () => {
  const { container } = render(<ResultMarkdown content={'正文\n\n```diff\n-old\n+new\n```'} />);
  expect(screen.getByText("正文")).toBeTruthy();
  const block = container.querySelector('[data-slot="chat-code-block"]') as HTMLElement;
  expect(within(block).getByText("+1")).toBeTruthy();
  expect(block.querySelector("pre")).toBeNull();
  await userEvent.click(within(block).getByRole("button", { name: "展开代码块" }));
  expect(block.querySelector("pre code")?.textContent).toBe("-old\n+new");
});

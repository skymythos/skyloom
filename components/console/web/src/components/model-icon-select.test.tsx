// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ModelIconSelect } from "./model-icon-select";

afterEach(cleanup);
it("未知自定义 ID 可指定品牌、通用图标并恢复自动，选择仅回调草稿", async () => {
  const onChange = vi.fn();
  const user = userEvent.setup();
  const { rerender } = render(<ModelIconSelect modelId="private-model" onChange={onChange} />);
  const trigger = screen.getByRole("combobox", { name: "模型 private-model 图标" });
  expect(trigger.textContent).toContain("自动识别");
  await user.click(trigger);
  await user.click(screen.getByRole("option", { name: "Claude" }));
  expect(onChange).toHaveBeenLastCalledWith("claude");
  rerender(<ModelIconSelect modelId="private-model" value="claude" onChange={onChange} />);
  expect(trigger.querySelector("svg[data-brand=claude]")).not.toBeNull();
  await user.click(trigger);
  await user.click(screen.getByRole("option", { name: "通用图标" }));
  expect(onChange).toHaveBeenLastCalledWith("generic");
  rerender(<ModelIconSelect modelId="private-model" value="generic" onChange={onChange} />);
  await user.click(trigger);
  await user.click(screen.getByRole("option", { name: "自动识别" }));
  expect(onChange).toHaveBeenLastCalledWith(undefined);
});

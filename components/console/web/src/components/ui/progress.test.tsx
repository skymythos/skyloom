// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { Progress } from "./progress";

afterEach(cleanup);

it("保留原生进度值、上限和可访问名称", () => {
  render(<Progress aria-label="资源准备" value={2} max={3} />);
  const progress = screen.getByRole("progressbar", { name: "资源准备" }) as HTMLProgressElement;
  expect(progress.value).toBe(2);
  expect(progress.max).toBe(3);
  expect(progress.position).toBeCloseTo(2 / 3);
});

it("不确定进度不生成 value，零进度仍有确定值", () => {
  const view = render(<Progress aria-label="仓库下载" />);
  const progress = screen.getByRole("progressbar", { name: "仓库下载" }) as HTMLProgressElement;
  expect(progress.hasAttribute("value")).toBe(false);
  expect(progress.position).toBe(-1);
  view.rerender(<Progress aria-label="仓库下载" value={0} max={100} />);
  expect(progress.getAttribute("value")).toBe("0");
  expect(progress.position).toBe(0);
});

it("支持 tone 与 size 语义变体", () => {
  render(<Progress aria-label="云盘用量" value={84} max={100} size="md" tone="warning" />);
  const progress = screen.getByRole("progressbar", { name: "云盘用量" });
  expect(progress.getAttribute("data-tone")).toBe("warning");
  expect(progress.className).toContain("h-2");
});

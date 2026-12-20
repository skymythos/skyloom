// @vitest-environment jsdom

import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "./alert";
import { Empty, EmptyAvatar, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "./empty";
import { Skeleton } from "./skeleton";
import { Toaster, toast } from "./sonner";

afterEach(() => {
  act(() => { toast.dismiss(); });
  cleanup();
});

describe("Skeleton", () => {
  it("是对辅助技术隐藏的装饰占位，按 shape 提供尺寸", () => {
    const { container } = render(<><Skeleton /><Skeleton shape="block" /><Skeleton shape="circle" className="size-8" /></>);
    const [line, block, circle] = Array.from(container.querySelectorAll("[data-slot=skeleton]"));
    expect(line.getAttribute("aria-hidden")).toBe("true");
    expect(line.getAttribute("data-shape")).toBe("line");
    expect(line.className).toContain("animate-pulse");
    expect(block.className).toContain("h-24");
    expect(circle.className).toContain("rounded-full");
    expect(circle.className).toContain("size-8");
    expect(circle.className).not.toContain("size-10");
  });
});

describe("Alert", () => {
  it("destructive 是 alert，default 与 warning 是 status，并提供 variant 样式", () => {
    render(<>
      <Alert aria-label="提示">默认</Alert>
      <Alert variant="destructive" aria-label="错误">失败</Alert>
      <Alert variant="warning" aria-label="警告">注意</Alert>
    </>);
    expect(screen.getByRole("status", { name: "提示" }).getAttribute("data-variant")).toBe("default");
    const destructive = screen.getByRole("alert", { name: "错误" });
    expect(destructive.getAttribute("data-variant")).toBe("destructive");
    expect(destructive.className).toContain("bg-destructive-soft");
    const warning = screen.getByRole("status", { name: "警告" });
    expect(warning.getAttribute("aria-live")).toBeNull();
    expect(warning.className).toContain("bg-warning-soft");
  });

  it("标题、描述与操作槽各占固定列", () => {
    render(<Alert variant="warning"><svg aria-hidden="true" /><AlertTitle>刷新失败</AlertTitle><AlertDescription>稍后重试</AlertDescription><AlertAction><button type="button">重试</button></AlertAction></Alert>);
    expect(screen.getByText("刷新失败").getAttribute("data-slot")).toBe("alert-title");
    expect(screen.getByText("稍后重试").getAttribute("data-slot")).toBe("alert-description");
    const action = screen.getByRole("button", { name: "重试" }).parentElement!;
    expect(action.getAttribute("data-slot")).toBe("alert-action");
    expect(action.className).toContain("col-start-3");
  });
});

describe("Empty", () => {
  it("提供 shadcn Empty 的全部分区", () => {
    render(<Empty><EmptyHeader><EmptyMedia variant="icon" data-testid="media"><svg aria-hidden="true" /></EmptyMedia><EmptyTitle>还没有流程</EmptyTitle><EmptyDescription>创建第一个流程</EmptyDescription></EmptyHeader><EmptyContent><button type="button">创建</button></EmptyContent></Empty>);
    expect(screen.getByText("还没有流程").getAttribute("data-slot")).toBe("empty-title");
    expect(screen.getByText("创建第一个流程").getAttribute("data-slot")).toBe("empty-description");
    expect(screen.getByTestId("media").getAttribute("data-variant")).toBe("icon");
    expect(screen.getByTestId("media").className).toContain("bg-muted");
    expect(screen.getByRole("button", { name: "创建" }).parentElement!.getAttribute("data-slot")).toBe("empty-content");
  });

  it("avatar 变体是 surface-subtle 圆形底，内放 Cloudee 助手头像", () => {
    const { container } = render(<><EmptyAvatar /><EmptyAvatar state="error" /></>);
    const media = Array.from(container.querySelectorAll("[data-slot=empty-media]"));
    expect(media).toHaveLength(2);
    for (const item of media) {
      expect(item.getAttribute("data-variant")).toBe("avatar");
      expect(item.className).toContain("rounded-full");
      expect(item.className).toContain("bg-surface-subtle");
    }
    const avatars = Array.from(container.querySelectorAll("[data-avatar-identity]"));
    expect(avatars.map((avatar) => avatar.getAttribute("data-avatar-identity"))).toEqual(["assistant", "assistant"]);
    expect(avatars.map((avatar) => avatar.getAttribute("data-state"))).toEqual(["idle", "error"]);
    expect(avatars[0].getAttribute("aria-hidden")).toBe("true");
  });
});

describe("Toaster", () => {
  it("在通知区域显示 toast，按类型标记并保留操作按钮", async () => {
    let clicked = false;
    render(<Toaster />);
    act(() => { toast.error("保存失败", { description: "错误编号：trace-1", action: { label: "复制错误编号", onClick: () => { clicked = true; } } }); });
    const title = await screen.findByText("保存失败");
    const item = title.closest("[data-sonner-toast]")!;
    expect(item.getAttribute("data-type")).toBe("error");
    expect(item.className).toContain("data-[type=error]:border-destructive/40");
    expect(item.getAttribute("data-styled")).toBe("false");
    expect(screen.getByText("错误编号：trace-1")).toBeTruthy();
    act(() => { screen.getByRole("button", { name: "复制错误编号" }).click(); });
    expect(clicked).toBe(true);
    expect(screen.getByRole("button", { name: "关闭提示" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "通知" })).toBeTruthy();
  });

  it("成功 toast 显示消息", async () => {
    render(<Toaster />);
    act(() => { toast.success("已保存"); });
    expect((await screen.findByText("已保存")).closest("[data-sonner-toast]")!.getAttribute("data-type")).toBe("success");
  });
});

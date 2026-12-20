// @vitest-environment jsdom

import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { HTTPClientError } from "../lib/http-api";
import { QueryState, resolveQueryState, type QueryStateSource } from "./query-state";

afterEach(cleanup);

function source(overrides: Partial<QueryStateSource>): QueryStateSource {
  return { status: "success", error: null, data: [], refetch: vi.fn(), ...overrides };
}

const empty = { title: "还没有流程", description: "创建第一个流程", action: <button type="button">创建流程</button> };

describe("QueryState", () => {
  it("首次加载显示 Skeleton，不显示内容", () => {
    const { container } = render(<QueryState query={source({ status: "pending", data: undefined })} isEmpty={false} empty={empty}>内容</QueryState>);
    const status = screen.getByRole("status");
    expect(status.getAttribute("aria-busy")).toBe("true");
    expect(status.textContent).toContain("正在加载");
    expect(container.querySelectorAll("[data-slot=skeleton]").length).toBeGreaterThan(0);
    expect(screen.queryByText("内容")).toBeNull();
    expect(container.querySelector("[data-avatar-identity]")).toBeNull();
  });

  it("可以替换成页面自己的 Skeleton", () => {
    render(<QueryState query={source({ status: "pending", data: undefined })} isEmpty={false} empty={empty} skeleton={<p>表格占位</p>}>内容</QueryState>);
    expect(screen.getByText("表格占位")).toBeTruthy();
  });

  it("首次失败显示 Cloudee 错误头像、原因、重试和可复制的错误编号", async () => {
    const user = userEvent.setup();
    const refetch = vi.fn();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    const error = new HTTPClientError(403, "actor_not_authorized", "denied", { traceId: "trace-77" });
    const { container } = render(<QueryState query={source({ status: "error", error, data: undefined, refetch })} isEmpty={false} empty={empty}>内容</QueryState>);
    expect(screen.getByRole("alert").textContent).toContain("无法加载内容");
    expect(screen.getByText("当前账号没有执行此操作的权限。")).toBeTruthy();
    const avatar = container.querySelector("[data-avatar-identity=assistant]")!;
    expect(avatar.getAttribute("data-state")).toBe("error");
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(refetch).toHaveBeenCalledTimes(1);
    const copy = screen.getByRole("button", { name: "错误编号：trace-77" });
    expect(copy.hasAttribute("aria-label")).toBe(false);
    expect(copy.getAttribute("title")).toBe("复制错误编号");
    await user.click(copy);
    expect(writeText).toHaveBeenCalledWith("trace-77");
    expect(screen.queryByText("内容")).toBeNull();
  });

  it("重试成功后按钮卸载，焦点移到列表的搜索框，不落回 body", async () => {
    const user = userEvent.setup();
    const failed = source({ status: "error", error: new HTTPClientError(503, "x", "x"), data: undefined });
    const page = (query: QueryStateSource) => <main><section data-slot="resource-list-workspace"><input aria-label="搜索" data-focus-fallback="" /><QueryState query={query} isEmpty={false} empty={empty}>内容</QueryState></section></main>;
    const { rerender } = render(page(failed));
    await user.click(screen.getByRole("button", { name: "重试" }));
    rerender(page(source({ data: [1] })));
    expect(screen.getByText("内容")).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByLabelText("搜索"));
  });

  it("不在列表中时，焦点移到页面主区域中标记的返回链接", async () => {
    const user = userEvent.setup();
    const page = (query: QueryStateSource) => <main><a href="#back" data-focus-fallback="">返回</a><QueryState query={query} isEmpty={false} empty={empty}>内容</QueryState></main>;
    const { rerender } = render(page(source({ status: "error", error: new HTTPClientError(503, "x", "x"), data: [1] })));
    await user.click(screen.getByRole("button", { name: "重试" }));
    rerender(page(source({ data: [1] })));
    expect(document.activeElement).toBe(screen.getByRole("link", { name: "返回" }));
  });

  it("焦点已经移到别处时不移动焦点", async () => {
    const user = userEvent.setup();
    const page = (isEmpty: boolean) => <main><a href="#back" data-focus-fallback="">返回</a><button type="button">其他</button><QueryState query={source({ data: [1] })} isEmpty={isEmpty} filteredEmpty={{ onClear: () => undefined }} empty={empty}>内容</QueryState></main>;
    const { rerender } = render(page(true));
    await user.click(screen.getByRole("button", { name: "清除筛选" }));
    screen.getByRole("button", { name: "其他" }).focus();
    rerender(page(false));
    expect(screen.getByText("内容")).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "其他" }));
  });

  it("离线而请求在等待网络时显示离线说明和重试，不显示 Skeleton", async () => {
    const user = userEvent.setup();
    const refetch = vi.fn();
    const { container } = render(<QueryState query={source({ status: "pending", data: undefined, fetchStatus: "paused", refetch })} isEmpty={false} empty={empty}>内容</QueryState>);
    const view = screen.getByRole("status");
    expect(view.getAttribute("data-view")).toBe("offline");
    expect(view.textContent).toContain("没有网络连接");
    expect(view.textContent).toContain("网络已断开或无法连接服务，请检查网络后重试。");
    expect(container.querySelector("[data-slot=skeleton]")).toBeNull();
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(refetch).toHaveBeenCalledTimes(1);
  });

  it("没有错误编号时不显示复制按钮", () => {
    render(<QueryState query={source({ status: "error", error: new HTTPClientError(500, "x.failed", "x"), data: undefined })} isEmpty={false} empty={empty}>内容</QueryState>);
    expect(screen.queryByRole("button", { name: /错误编号/ })).toBeNull();
  });

  it("空状态显示 Cloudee idle 头像和引导操作", () => {
    const { container } = render(<QueryState query={source({})} isEmpty empty={empty}>内容</QueryState>);
    expect(screen.getByText("还没有流程")).toBeTruthy();
    expect(screen.getByText("创建第一个流程")).toBeTruthy();
    expect(screen.getByRole("button", { name: "创建流程" })).toBeTruthy();
    expect(container.querySelector("[data-avatar-identity=assistant]")!.getAttribute("data-state")).toBe("idle");
    expect(screen.queryByText("内容")).toBeNull();
  });

  it("hideAvatar 时仅显示空态标题且不渲染头像或重复操作", () => {
    const { container } = render(<QueryState query={source({})} isEmpty empty={{ title: "还没有条目", hideAvatar: true }}>内容</QueryState>);
    expect(screen.getByText("还没有条目")).toBeTruthy();
    expect(container.querySelector("[data-avatar-identity]")).toBeNull();
    expect(container.querySelector("button")).toBeNull();
  });

  it("筛选后无结果显示小图标和清除筛选，不显示 Cloudee", async () => {
    const user = userEvent.setup();
    const onClear = vi.fn();
    const { container } = render(<QueryState query={source({})} isEmpty empty={empty} filteredEmpty={{ onClear }}>内容</QueryState>);
    expect(screen.getByText("没有符合条件的结果")).toBeTruthy();
    expect(screen.queryByText("还没有流程")).toBeNull();
    expect(container.querySelector("[data-avatar-identity]")).toBeNull();
    await user.click(screen.getByRole("button", { name: "清除筛选" }));
    expect(onClear).toHaveBeenCalledTimes(1);
  });

  it("有数据时渲染内容", () => {
    render(<QueryState query={source({ data: [1] })} isEmpty={false} empty={empty}>内容</QueryState>);
    expect(screen.getByText("内容")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("有数据但后台刷新失败时，内容上方显示警告和重试，内容照常显示", async () => {
    const user = userEvent.setup();
    const refetch = vi.fn();
    const error = new HTTPClientError(503, "x.unavailable", "x", { traceId: "trace-5" });
    const { container } = render(<QueryState query={source({ status: "error", error, data: [1], refetch })} isEmpty={false} empty={empty}><p>内容</p></QueryState>);
    expect(screen.queryByRole("alert")).toBeNull();
    const alert = screen.getByRole("status");
    expect(alert.getAttribute("data-variant")).toBe("warning");
    expect(alert.textContent).toContain("刷新失败");
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    await user.click(within(alert).getByRole("button", { name: "错误编号：trace-5" }));
    expect(writeText).toHaveBeenCalledWith("trace-5");
    expect(screen.getByText("内容")).toBeTruthy();
    expect(alert.compareDocumentPosition(screen.getByText("内容")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(container.querySelector("[data-avatar-identity]")).toBeNull();
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(refetch).toHaveBeenCalledTimes(1);
  });

  it("重试期间禁用按钮，避免重复请求", () => {
    render(<QueryState query={source({ status: "error", error: new HTTPClientError(500, "x", "x"), data: undefined, isFetching: true })} isEmpty={false} empty={empty}>内容</QueryState>);
    expect((screen.getByRole("button", { name: "重试" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("enabled:false（pending 且 idle）不显示 Skeleton，渲染调用方的 idle 内容", () => {
    const disabled = source({ status: "pending", data: undefined, fetchStatus: "idle" });
    const { container, rerender } = render(<QueryState query={disabled} isEmpty={false} empty={empty}>内容</QueryState>);
    expect(container.innerHTML).toBe("");
    rerender(<QueryState query={disabled} isEmpty={false} empty={empty} idle={<p>先选择工作区</p>}>内容</QueryState>);
    expect(screen.getByText("先选择工作区")).toBeTruthy();
    expect(screen.queryByRole("status")).toBeNull();
    expect(container.querySelector("[data-slot=skeleton]")).toBeNull();
    rerender(<QueryState query={source({ status: "pending", data: undefined, fetchStatus: "fetching" })} isEmpty={false} empty={empty}>内容</QueryState>);
    expect(screen.getByRole("status").getAttribute("aria-busy")).toBe("true");
  });

  it("首次加载被取消不显示错误页；重新请求时显示加载", () => {
    const abort = Object.assign(new Error("aborted"), { name: "AbortError" });
    const { rerender } = render(<QueryState query={source({ status: "error", error: abort, data: undefined, fetchStatus: "idle" })} isEmpty={false} empty={empty} idle={<p>已取消</p>}>内容</QueryState>);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByText("已取消")).toBeTruthy();
    rerender(<QueryState query={source({ status: "error", error: abort, data: undefined, fetchStatus: "fetching" })} isEmpty={false} empty={empty}>内容</QueryState>);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("status")).toBeTruthy();
  });

  it("后台刷新被取消不显示刷新失败警告", () => {
    const abort = Object.assign(new Error("aborted"), { name: "AbortError" });
    render(<QueryState query={source({ status: "error", error: abort, data: [1], fetchStatus: "idle" })} isEmpty={false} empty={empty}>内容</QueryState>);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByText("内容")).toBeTruthy();
  });

  it("从组件文件导出 resolveQueryState", () => {
    expect(resolveQueryState({ status: "pending", data: undefined, isEmpty: false }).view).toBe("loading");
  });
});

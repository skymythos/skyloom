// @vitest-environment jsdom

import { act, cleanup, render, renderHook, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import { ResourceTable, RowActions, usePagination } from "./resource-table";

describe("resource table", () => {
  afterEach(cleanup);

  it("pages items and returns to the first page when the filter changes", () => {
    const items = Array.from({ length: 45 }, (_, i) => i);
    const { result, rerender } = renderHook(({ key }) => usePagination(items, key), { initialProps: { key: "a" } });
    expect(result.current).toMatchObject({ page: 1, pages: 3, total: 45 });
    act(() => result.current.setPage(3));
    expect(result.current.rows).toEqual([40, 41, 42, 43, 44]);
    rerender({ key: "b" });
    expect(result.current.page).toBe(1);
  });

  it("moves between pages, changes the page size and shows the empty state", async () => {
    const user = userEvent.setup();
    let page = 1;
    let size = 20;
    const pager = { page: 1, pageSize: 20, total: 30, setPage: (p: number) => { page = p; }, setPageSize: (s: number) => { size = s; } };
    const { rerender } = render(<ResourceTable label="编排" search="" onSearch={() => {}} searchPlaceholder="搜索" pager={pager}><p>行</p></ResourceTable>);
    expect(screen.getByRole("textbox", { name: "搜索编排" })).toBeTruthy();
    expect((screen.getByRole("button", { name: "上一页" }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(screen.getByRole("button", { name: "下一页" }));
    expect(page).toBe(2);
    expect(screen.getByRole("navigation", { name: "资源分页" }).textContent).toContain("共 30 条 · 1–20 条");
    await user.click(screen.getByRole("combobox", { name: "每页条数" }));
    await user.click(await screen.findByRole("option", { name: "50 条 / 页" }));
    expect(size).toBe(50);
    rerender(<ResourceTable label="编排" search="x" onSearch={() => {}} searchPlaceholder="搜索" pager={{ ...pager, total: 0 }} state={{ kind: "empty", message: "没有匹配的编排" }}><p>行</p></ResourceTable>);
    expect(screen.getByRole("status").textContent).toBe("没有匹配的编排");
    expect(screen.queryByText("行")).toBeNull();
    expect(screen.queryByRole("navigation", { name: "资源分页" })).toBeNull();
  });

  it("returns to the first page when the page size changes", () => {
    const items = Array.from({ length: 45 }, (_, i) => i);
    const { result } = renderHook(() => usePagination(items, "a"));
    act(() => result.current.setPage(3));
    act(() => result.current.setPageSize(10));
    expect(result.current).toMatchObject({ page: 1, pages: 5, pageSize: 10 });
    expect(result.current.rows).toHaveLength(10);
  });
});

describe("resource table state action", () => {
  afterEach(cleanup);

  it("lets a list page put retry or clear-filter buttons under the state text", async () => {
    const user = userEvent.setup();
    let clicks = 0;
    const pager = { page: 1, pageSize: 20, total: 0, setPage: () => {}, setPageSize: () => {} };
    const state = { kind: "error" as const, message: "加载失败", action: <button type="button" onClick={() => { clicks += 1; }}>重试</button> };
    render(<ResourceTable label="运行" search="" onSearch={() => {}} searchPlaceholder="搜索" pager={pager} state={state}><p>行</p></ResourceTable>);
    expect(screen.getByRole("alert").textContent).toContain("加载失败");
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(clicks).toBe(1);
  });
});

describe("RowActions", () => {
  afterEach(cleanup);
  it("uses equal compact slots for icon actions", () => {
    const { container } = render(<RowActions variant="icon" primary={<button aria-label="运行" />} menu={<button aria-label="更多" />} />);
    const grid = container.firstElementChild as HTMLElement;
    expect(grid.className).toContain("grid-cols-[2.25rem_2.25rem]");
    expect(within(grid).getByRole("button", { name: "运行" }).textContent).toBe("");
  });
  it("lays out multiple primary icons side-by-side without overlapping the menu slot", () => {
    const { container } = render(<RowActions variant="icon-group" primary={<><button aria-label="会话" /><button aria-label="用量" /><button aria-label="编辑" /></>} menu={<button aria-label="更多" />} />);
    const grid = container.firstElementChild as HTMLElement;
    expect(grid.className).toContain("grid-cols-[auto_2rem]");
    expect(grid.children[0].className).toContain("flex");
    expect(within(grid).getAllByRole("button")).toHaveLength(4);
  });
  it("gives the primary action a fixed slot so rows line up", () => {
    const { container } = render(<RowActions primary={<button type="button">继续编辑</button>} menu={<button type="button">更多</button>} />);
    const grid = container.firstElementChild as HTMLElement;
    expect(grid.className).toContain("grid-cols-[6rem_2.25rem]");
    expect(grid.children[0].textContent).toBe("继续编辑");
    const empty = render(<RowActions menu={<button type="button">更多</button>} />).container.firstElementChild as HTMLElement;
    expect(empty.children[0].childElementCount).toBe(0);
    expect(empty.children[1].textContent).toBe("更多");
  });
});

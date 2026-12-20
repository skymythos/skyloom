// @vitest-environment jsdom
import { Suspense, lazy, useEffect, useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { Link, MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConsoleErrorBoundary, ConsoleErrorFallback, ConsoleRouteBoundary } from "./console-error-boundary";

beforeEach(() => { vi.spyOn(console, "error").mockImplementation(() => undefined); });
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

function Broken(): never { throw new Error("private response content"); }
function BrokenEffect() { useEffect(() => { throw new Error("effect failed"); }, []); return <p>Effect content</p>; }

it.each([Broken, BrokenEffect])("隔离渲染和 effect 异常，保留相邻编辑区且不显示原始错误", BrokenChild => {
  render(<><label>未受影响的草稿<input defaultValue="保留内容" /></label><ConsoleErrorBoundary><BrokenChild /></ConsoleErrorBoundary></>);
  expect(screen.getByRole("alert").textContent).toContain("当前页面暂时无法显示");
  expect(screen.queryByText("private response content")).toBeNull();
  expect((screen.getByRole("textbox") as HTMLInputElement).value).toBe("保留内容");
  expect(screen.getByRole("button", { name: "重新加载页面" })).toBeTruthy();
});

it("重试只重挂失败区域，不提交外层表单或重置相邻草稿", () => {
  let broken = true;
  const submit = vi.fn();
  function Content() { if (broken) return <Broken />; return <p>恢复成功</p>; }
  render(<form onSubmit={event => { event.preventDefault(); submit(); }}><input aria-label="草稿" defaultValue="original" /><ConsoleErrorBoundary><Content /></ConsoleErrorBoundary></form>);
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "draft" } });
  broken = false; fireEvent.click(screen.getByRole("button", { name: "重试" }));
  expect(screen.getByText("恢复成功")).toBeTruthy();
  expect((screen.getByRole("textbox") as HTMLInputElement).value).toBe("draft");
  expect(submit).not.toHaveBeenCalled();
});

it("路由与查询参数改变后解除旧失败，正常更新保留组件状态", () => {
  function Content() { const location = useLocation(); const [draft, setDraft] = useState("draft"); if (!location.search) return <Broken />; return <input aria-label="新页面" value={draft} onChange={event => setDraft(event.target.value)} />; }
  render(<MemoryRouter initialEntries={["/broken"]}><Link to="/broken?view=recovered">切换页面</Link><Link to="/broken?view=next">改变筛选</Link><ConsoleRouteBoundary><Routes><Route path="*" element={<Content />} /></Routes></ConsoleRouteBoundary></MemoryRouter>);
  expect(screen.getByRole("alert")).toBeTruthy();
  fireEvent.click(screen.getByRole("link", { name: "切换页面" }));
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "edited" } });
  fireEvent.click(screen.getByRole("link", { name: "改变筛选" }));
  expect((screen.getByRole("textbox") as HTMLInputElement).value).toBe("edited");
  expect(screen.queryByRole("alert")).toBeNull();
});

it("加载失败的懒模块进入恢复界面，不留下永久加载状态", async () => {
  const LazyPage = lazy(() => Promise.reject(new Error("chunk unavailable")));
  render(<ConsoleErrorBoundary><Suspense fallback={<p>Loading</p>}><LazyPage /></Suspense></ConsoleErrorBoundary>);
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.queryByText("Loading")).toBeNull();
});

it("根级恢复不依赖路由或偏好 Provider，浮层错误不占用产品网格", () => {
  const root = render(<ConsoleErrorFallback level="application" />);
  expect(screen.getByRole("link", { name: "返回首页" }).getAttribute("href")).toBe("/");
  root.unmount();
  render(<ConsoleErrorBoundary level="panel" floating><Broken /></ConsoleErrorBoundary>);
  expect(screen.getByRole("alert").className).toContain("fixed");
  expect(screen.getByText("当前区域暂时无法显示")).toBeTruthy();
});

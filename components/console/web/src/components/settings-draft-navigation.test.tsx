// @vitest-environment jsdom

import { act, cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import { createMemoryRouter, MemoryRouter, Outlet, RouterProvider, useLocation, useNavigate } from "react-router-dom";
import { useState } from "react";
import { SettingsDraftNavigationProvider, useSettingsDraftNavigation } from "./settings-draft-navigation";
import { retainsPlatformModelDraft } from "../lib/platform-model-settings";

let finishPendingSave: (() => void) | undefined;

function DraftSettings({ initialDirty = true, initialPending = false, copy, retainModelDraft = false }: { initialDirty?: boolean; initialPending?: boolean; copy?: { title: string; description: string; leaveLabel: string }; retainModelDraft?: boolean }) {
  const [dirty, setDirty] = useState(initialDirty);
  const [pending, setPending] = useState(initialPending);
  const navigate = useNavigate();
  const location = useLocation();
  const { allowNavigation } = useSettingsDraftNavigation(dirty, pending, copy, retainModelDraft ? retainsPlatformModelDraft : undefined);
  finishPendingSave = () => { setPending(false); setDirty(false); };
  return <div>
    <output aria-label="当前位置">{location.pathname}{location.search}</output>
    <button onClick={() => navigate("/other")}>离开设置</button>
    <button onClick={() => navigate(`${location.pathname}?section=ai-gateway&runtimeTab=models`)}>切换内部标签</button>
    <button onClick={() => allowNavigation(() => navigate("/other"))}>明确放弃并离开</button>
    <button onClick={() => setDirty(false)}>保存成功</button>
  </div>;
}

function TestRoot() { return <SettingsDraftNavigationProvider><Outlet /></SettingsDraftNavigationProvider>; }
function OtherPage() { return <div>其他页面</div>; }

function createRouter({ initialEntries = ["/settings?section=ai-gateway"], initialIndex, dirty = true, pending = false }: { initialEntries?: string[]; initialIndex?: number; dirty?: boolean; pending?: boolean } = {}) {
  return createMemoryRouter([{ element: <TestRoot />, children: [
    { path: "/settings", element: <DraftSettings initialDirty={dirty} initialPending={pending} /> },
    { path: "/other", element: <OtherPage /> },
  ] }], { initialEntries, initialIndex });
}

afterEach(() => { cleanup(); finishPendingSave = undefined; });

describe("SettingsDraftNavigationProvider", () => {
  it("内部保活不取消刷新保护，卸载后清除 beforeunload 监听", () => {
    const router = createMemoryRouter([{ element: <TestRoot />, children: [
      { path: "/w/one/settings", element: <DraftSettings retainModelDraft /> },
    ] }], { initialEntries: ["/w/one/settings?section=platform-ai-gateway"] });
    const view = render(<RouterProvider router={router} />);
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(true);
    view.unmount();
    const afterUnmount = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(afterUnmount);
    expect(afterUnmount.defaultPrevented).toBe(false);
  });

  it("Assistant 与 Memory 设置组切换不丢草稿，离开该组仍提示", async () => {
    const router = createMemoryRouter([{ element: <TestRoot />, children: [
      { path: "/w/one/settings", element: <DraftSettings retainModelDraft /> },
      { path: "/other", element: <OtherPage /> },
    ] }], { initialEntries: ["/w/one/settings?section=platform-chat-agent"] });
    render(<RouterProvider router={router} />);
    await act(async () => { await router.navigate("/w/one/settings?section=platform-memory"); });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByLabelText("当前位置").textContent).toContain("platform-memory");
    await act(async () => { await router.navigate("/other"); });
    expect(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).toBeTruthy();
  });

  it("其他编辑器的草稿不会被模型设置的保活规则绕过", async () => {
    function MultipleDrafts() { return <><DraftSettings retainModelDraft /><DraftSettings /></>; }
    const router = createMemoryRouter([{ element: <TestRoot />, children: [
      { path: "/w/one/settings", element: <MultipleDrafts /> },
    ] }], { initialEntries: ["/w/one/settings?section=platform-ai-gateway"] });
    render(<RouterProvider router={router} />);
    await act(async () => { await router.navigate("/w/one/settings?section=platform-agent-cli"); });
    expect(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).toBeTruthy();
  });

  it.each([false, true])("模型设置切到组织作用域时保护草稿或保存请求 pending=%s", async (pending) => {
    const router = createMemoryRouter([{ element: <TestRoot />, children: [
      { path: "/w/one/settings", element: <DraftSettings initialDirty={!pending} initialPending={pending} retainModelDraft /> },
    ] }], { initialEntries: ["/w/one/settings?section=gateways"] });
    render(<RouterProvider router={router} />);
    await act(async () => { await router.navigate("/w/one/settings?section=gateways&organization=one"); });
    expect(await screen.findByRole("dialog", { name: pending ? "正在保存设置" : "放弃未保存的设置？" })).toBeTruthy();
    expect(router.state.location.search).toBe("?section=gateways");
  });

  it("未保存设置离开时支持继续编辑或确认放弃", async () => {
    const user = userEvent.setup();
    const router = createRouter();
    render(<RouterProvider router={router} />);
    await user.click(screen.getByRole("button", { name: "离开设置" }));
    expect(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).toBeTruthy();
    expect(router.state.location.pathname).toBe("/settings");
    await user.click(screen.getByRole("button", { name: "继续编辑" }));
    expect(router.state.location.pathname).toBe("/settings");
    await user.click(screen.getByRole("button", { name: "离开设置" }));
    await user.click(await screen.findByRole("button", { name: "放弃修改并离开" }));
    expect(await screen.findByText("其他页面")).toBeTruthy();
  });

  it("保存进行中禁止离开，成功变干净后继续原导航", async () => {
    const user = userEvent.setup();
    const router = createRouter({ pending: true });
    render(<RouterProvider router={router} />);
    await user.click(screen.getByRole("button", { name: "离开设置" }));
    expect(await screen.findByRole("dialog", { name: "正在保存设置" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "放弃修改并离开" })).toBeNull();
    expect(router.state.location.pathname).toBe("/settings");
    await act(async () => finishPendingSave?.());
    expect(await screen.findByText("其他页面")).toBeTruthy();
  });

  it("干净状态不拦截，脏态切换 runtimeTab 会提示", async () => {
    const user = userEvent.setup();
    const cleanRouter = createRouter({ dirty: false });
    const view = render(<RouterProvider router={cleanRouter} />);
    await user.click(screen.getByRole("button", { name: "离开设置" }));
    expect(await screen.findByText("其他页面")).toBeTruthy();
    view.unmount();

    const dirtyRouter = createRouter();
    render(<RouterProvider router={dirtyRouter} />);
    await user.click(screen.getByRole("button", { name: "切换内部标签" }));
    expect(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).toBeTruthy();
    expect(dirtyRouter.state.location.search).not.toContain("runtimeTab=models");
    await user.click(screen.getByRole("button", { name: "放弃修改并离开" }));
    expect((await screen.findByLabelText("当前位置")).textContent).toContain("runtimeTab=models");
  });

  it.each([
    ["后退", ["/other", "/settings?section=ai-gateway"], 1, -1],
    ["前进", ["/settings?section=ai-gateway", "/other"], 0, 1],
  ])("拦截浏览器%s导航", async (_label, entries, initialIndex, delta) => {
    const router = createRouter({ initialEntries: entries, initialIndex });
    render(<RouterProvider router={router} />);
    await act(async () => { await router.navigate(delta); });
    expect(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).toBeTruthy();
    expect(router.state.location.pathname).toBe("/settings");
  });

  it.each(["section", "gateway", "organization", "targetWorkspace", "environment", "runtimeTab", "step"])("关键查询参数 %s 变化时拦截", async (key) => {
    const router = createRouter({ initialEntries: [`/settings?${key}=one`] });
    render(<RouterProvider router={router} />);
    await act(async () => { await router.navigate(`/settings?${key}=two`); });
    expect(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).toBeTruthy();
  });

  it("allowNavigation 允许明确放弃流程执行一次导航", async () => {
    const user = userEvent.setup();
    const router = createRouter();
    render(<RouterProvider router={router} />);
    await user.click(screen.getByRole("button", { name: "明确放弃并离开" }));
    expect(await screen.findByText("其他页面")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("编辑器草稿在切换会话时显示专用确认文案", async () => {
    const copy = { title: "离开前确认代码已保存", description: "编辑器可能有未保存修改。继续离开会关闭当前会话的编辑视图。", leaveLabel: "继续离开" };
    const router = createMemoryRouter([{ element: <TestRoot />, children: [
      { path: "/settings", element: <DraftSettings copy={copy} /> },
      { path: "/other", element: <OtherPage /> },
    ] }], { initialEntries: ["/settings?conversation=one"] });
    render(<RouterProvider router={router} />);
    await act(async () => { await router.navigate("/settings?conversation=two"); });
    expect(await screen.findByRole("dialog", { name: copy.title })).toBeTruthy();
    expect(screen.getByText(copy.description)).toBeTruthy();
  });

  it("缺少 Provider 时 hook 保持 no-op 兼容普通 MemoryRouter 测试", async () => {
    const user = userEvent.setup();
    render(<MemoryRouter initialEntries={["/settings"]}><DraftSettings /></MemoryRouter>);
    await user.click(screen.getByRole("button", { name: "明确放弃并离开" }));
    expect(screen.getByLabelText("当前位置").textContent).toBe("/other");
  });
});

it("离开 Automation 并发策略前保护未保存的设置", async () => {
  const router = createRouter({ initialEntries: ["/settings?section=platform-sandbox&runtimeTab=agents&automationTab=concurrency"] });
  render(<RouterProvider router={router} />);
  await act(async () => { await router.navigate("/settings?section=platform-sandbox&runtimeTab=agents"); });
  expect(await screen.findByRole("dialog", { name: "放弃未保存的设置？" })).toBeTruthy();
  expect(router.state.location.search).toContain("automationTab=concurrency");
});

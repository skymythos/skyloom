// @vitest-environment jsdom
import { useState } from "react";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { TabsContent } from "./ui/tabs";
import { ProjectConversationTabs } from "./project-conversation-tabs";

afterEach(cleanup);
const labels = { a: "运行中的 Thread", b: "另一个 Thread" };
function setup(active = "main") {
  const select = vi.fn(); const close = vi.fn(); const manage = vi.fn();
  function Fixture() {
    const [ids, setIds] = useState(["a", "b"]);
    const [selected, setSelected] = useState(active);
    return <ProjectConversationTabs mainId="main" mainLabel="主会话" threadIds={ids} activeId={selected} threadLabels={labels}
      listLabel="项目会话" closeLabel={title => `关闭 ${title} 标签页`} onSelect={id => { select(id); setSelected(id); }}
      onClose={id => { close(id); const index = ids.indexOf(id); setIds(ids.filter(value => value !== id)); if (selected === id) setSelected(ids[index + 1] ?? ids[index - 1] ?? "main"); }}
      actions={<button onClick={manage}>Threads 管理</button>}>
      {["main", ...ids].map(id => <TabsContent key={id} value={id}>{id === "main" ? "主聊天区域" : `聊天 ${id}`}</TabsContent>)}
    </ProjectConversationTabs>;
  }
  render(<Fixture />);
  return { select, close, manage };
}

function setupPendingRoute() {
  const select = vi.fn();
  let commit!: (id: string) => void;
  function RouteFixture() {
    const [active, setActive] = useState("main");
    commit = setActive;
    return <ProjectConversationTabs mainId="main" mainLabel="主会话" threadIds={["a", "b"]} activeId={active} threadLabels={labels}
      listLabel="项目会话" closeLabel={title => `关闭 ${title} 标签页`} onSelect={select} onClose={vi.fn()}>
      {["main", "a", "b"].map(id => <TabsContent key={id} value={id}>{id}</TabsContent>)}
    </ProjectConversationTabs>;
  }
  render(<RouteFixture />);
  return { select, commit: (id: string) => act(() => commit(id)) };
}

it("父级路由尚未提交时，一次鼠标选择只请求一次，受控标签仍由父级确认", async () => {
  const { select, commit } = setupPendingRoute(); const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "运行中的 Thread" }));
  expect(select).toHaveBeenCalledExactlyOnceWith("a");
  expect(screen.getByRole("tab", { name: "主会话" }).getAttribute("aria-selected")).toBe("true");
  commit("a");
  expect(screen.getByRole("tab", { name: "运行中的 Thread" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("tab", { name: "运行中的 Thread" }).tabIndex).toBe(0);
});

it("父级拒绝选择后再次点击仍可重试，Escape不阻断后续选择", async () => {
  const { select } = setupPendingRoute(); const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "运行中的 Thread" }));
  await user.keyboard("{Escape}");
  await user.click(screen.getByRole("tab", { name: "运行中的 Thread" }));
  expect(select.mock.calls.map(([id]) => id)).toEqual(["a", "a"]);
});

it("路由延迟期间快速A到B再到A，各次选择独立；外部返回后可再次打开", async () => {
  const { select, commit } = setupPendingRoute(); const user = userEvent.setup();
  for (const name of ["运行中的 Thread", "另一个 Thread", "运行中的 Thread"]) await user.click(screen.getByRole("tab", { name }));
  expect(select.mock.calls.map(([id]) => id)).toEqual(["a", "b", "a"]);
  commit("a"); commit("main"); select.mockClear();
  await user.click(screen.getByRole("tab", { name: "运行中的 Thread" }));
  expect(select).toHaveBeenCalledExactlyOnceWith("a");
});

it("异步受控路由仍支持键盘自动激活，已选标签的Enter和Space不重复选择", async () => {
  const { select, commit } = setupPendingRoute(); const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "主会话" }));
  await user.keyboard("{ArrowRight}");
  await waitFor(() => expect(select).toHaveBeenCalledExactlyOnceWith("a"));
  commit("a"); select.mockClear();
  await user.keyboard("{Enter} ");
  expect(select).not.toHaveBeenCalled();
  await user.keyboard("{Home}");
  await waitFor(() => expect(select).toHaveBeenCalledExactlyOnceWith("main"));
  commit("main"); select.mockClear();
  await user.keyboard("{End}");
  await waitFor(() => expect(select).toHaveBeenCalledExactlyOnceWith("b"));
});

it("再次点击已聚焦标签不会残留指针标记吞掉下一次键盘焦点", async () => {
  const { select } = setupPendingRoute(); const user = userEvent.setup();
  const target = screen.getByRole("tab", { name: "运行中的 Thread" });
  await user.click(target); await user.click(target);
  expect(select.mock.calls.map(([id]) => id)).toEqual(["a", "a"]);
  await user.keyboard("{Home}{ArrowRight}");
  await waitFor(() => expect(select.mock.calls.map(([id]) => id)).toEqual(["a", "a", "a"]));
});

it("右键和Ctrl点击不激活标签，随后正常键盘选择仍可用", async () => {
  const { select } = setupPendingRoute(); const user = userEvent.setup();
  const target = screen.getByRole("tab", { name: "运行中的 Thread" });
  await user.pointer({ target, keys: "[MouseRight]" });
  await user.keyboard("{Control>}"); await user.click(target); await user.keyboard("{/Control}");
  expect(select).not.toHaveBeenCalled();
  act(() => screen.getByRole("tab", { name: "主会话" }).focus());
  await user.keyboard("{ArrowRight}");
  await waitFor(() => expect(select).toHaveBeenCalledExactlyOnceWith("a"));
});

it("真实 Tabs 首位是不可关闭的主会话，每个 Thread 使用独立关闭按钮", () => {
  setup();
  expect(screen.getAllByRole("tab").map(tab => tab.textContent)).toEqual(["主会话", "运行中的 Thread", "另一个 Thread"]);
  const tabs = screen.getByRole("tablist", { name: "项目会话" });
  expect(within(tabs).getAllByRole("button")).toHaveLength(2);
  expect(screen.queryByRole("button", { name: "关闭 主会话 标签页" })).toBeNull();
  expect(document.querySelector("button button")).toBeNull();
  expect(screen.getByRole("tabpanel").textContent).toBe("主聊天区域");
});

it("恢复的 Thread ID 不会把字典原型字段作为标签内容", () => {
  render(<ProjectConversationTabs mainId="main" mainLabel="主会话" threadIds={["__proto__"]} activeId="main" threadLabels={{}} onSelect={vi.fn()} onClose={vi.fn()} listLabel="项目会话" closeLabel={name => `关闭 ${name}`}><TabsContent value="main">主聊天区域</TabsContent></ProjectConversationTabs>);
  expect(screen.getByRole("tab", { name: "__proto__" })).toBeTruthy();
});

it("点击后台 Thread 的关闭按钮不激活它，也不调用选择回调", async () => {
  const { select, close } = setup(); const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "关闭 运行中的 Thread 标签页" }));
  expect(close).toHaveBeenCalledExactlyOnceWith("a");
  expect(select).not.toHaveBeenCalled();
  expect(screen.getByRole("tab", { name: "主会话" }).getAttribute("aria-selected")).toBe("true");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("tab", { name: "主会话" })));
});

it("切换使用共享 Tabs 的 Arrow、Home、End 行为，Delete 关闭后焦点交给邻近标签", async () => {
  const { select, close } = setup(); const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "主会话" }));
  await user.keyboard("{ArrowRight}");
  await waitFor(() => expect(screen.getByRole("tab", { name: "运行中的 Thread" }).getAttribute("aria-selected")).toBe("true"));
  await user.keyboard("{End}");
  await waitFor(() => expect(screen.getByRole("tab", { name: "另一个 Thread" }).getAttribute("aria-selected")).toBe("true"));
  await user.keyboard("{Home}");
  await waitFor(() => expect(screen.getByRole("tab", { name: "主会话" }).getAttribute("aria-selected")).toBe("true"));
  await user.keyboard("{Delete}"); expect(close).not.toHaveBeenCalled();
  await user.keyboard("{ArrowRight}");
  await waitFor(() => expect(screen.getByRole("tab", { name: "运行中的 Thread" }).getAttribute("aria-selected")).toBe("true"));
  select.mockClear();
  await user.keyboard("{Delete}");
  expect(close).toHaveBeenCalledExactlyOnceWith("a");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("tab", { name: "另一个 Thread" })));
  expect(select).not.toHaveBeenCalled();
});

it("关闭活动标签只调用关闭入口，按相邻标签回焦；管理动作不改变激活", async () => {
  const { select, close, manage } = setup("b"); const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "关闭 另一个 Thread 标签页" }));
  expect(close).toHaveBeenCalledExactlyOnceWith("b");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("tab", { name: "运行中的 Thread" })));
  expect(select).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "Threads 管理" }));
  expect(manage).toHaveBeenCalledOnce();
  expect(screen.getByRole("tab", { name: "运行中的 Thread" }).getAttribute("aria-selected")).toBe("true");
});

it("固定任务总览第二标签不可关闭，并按 threadStatuses 渲染语义状态指示", async () => {
  const select = vi.fn();
  const close = vi.fn();
  const user = userEvent.setup();
  render(
    <ProjectConversationTabs
      mainId="main"
      mainLabel="主会话"
      overviewId="overview"
      overviewLabel="任务总览"
      overviewBadge={<span>2</span>}
      threadIds={["a", "b"]}
      activeId="main"
      threadLabels={labels}
      threadStatuses={{ a: "running", b: "failed" }}
      listLabel="项目会话"
      closeLabel={(title) => `关闭 ${title} 标签页`}
      onSelect={select}
      onClose={close}
    >
      {["main", "overview", "a", "b"].map((id) => <TabsContent key={id} value={id}>{id}</TabsContent>)}
    </ProjectConversationTabs>,
  );
  const overviewTab = screen.getByRole("tab", { name: /任务总览/ });
  expect(screen.getAllByRole("tab").slice(0, 2).map((el) => el.getAttribute("data-state"))).toEqual(["active", "inactive"]);
  expect(screen.queryByRole("button", { name: /关闭 任务总览/ })).toBeNull();
  overviewTab.focus();
  await user.keyboard("{Delete}");
  expect(close).not.toHaveBeenCalled();
  await user.click(overviewTab);
  expect(select).toHaveBeenCalledWith("overview");
});

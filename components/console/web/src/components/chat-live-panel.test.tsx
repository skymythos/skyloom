// @vitest-environment jsdom
import { useRef, useState } from "react";
import { act, cleanup, render, screen, within, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChatContextIndicator } from "./chat-context-indicator";
import { ChatLivePanel, LIVE_PANEL_MIN_UNOBSTRUCTED_WIDTH, type ChatLivePanelProps } from "./chat-live-panel";
import type { ChatConversationTurn, TaskSnapshot } from "../lib/types";
const task: TaskSnapshot = {
  taskId: "task-1", workspaceId: "ws", title: "当前线程任务", status: "running", flowId: "flow-1", flowVersion: "1", repository: "repo", baseBranch: "main",
  context: { objective: "只读当前线程", flowInputs: {}, revision: 1, frozenAt: "", documents: [], workItems: [] },
  model: { gatewayId: "g", gatewayRevision: 1, profile: "coding", providerId: "p", modelId: "m" }, worknodes: [],
};
const turn = (status: ChatConversationTurn["status"] = "running", id = "turn-1"): ChatConversationTurn => ({ id, conversationId: "chat-1", workspaceId: "ws", userId: "user-1", messageId: "message-1", personalMemorySnapshotId: "memory", personalMemorySnapshotSha256: "a", requestSha256: "b", status, revision: 1, nextEventSequence: 1, createdAt: "2026-10-17T00:00:00Z", updatedAt: "2026-10-17T00:00:00Z" });
const usage: ChatLivePanelProps["usage"] = {
  employeeId: "role/a & b",
  skills: [{ id: "skill-1", name: "代码检查", releaseVersion: "v2" }, { id: "skill-2", name: "范围核对" }],
  mcp: [{ id: "mcp-1", name: "资料服务", callCount: 4, activeCalls: 0 }, { id: "mcp-2", name: "仓库服务", callCount: 3, activeCalls: 2 }],
  processes: [{ id: "process-1", name: "验证进程", state: "running" }, { id: "process-2", name: "扫描进程", state: "ended" }],
};

function Harness(props: Partial<ChatLivePanelProps>) {
  const [open, setOpen] = useState(false);
  const [tasksOpen, setTasksOpen] = useState(true);
  return <ChatLivePanel autoReveal count={2} tasks={[task]} turns={[turn()]} members={[{ id: "member-1", name: "需求分析", status: "已返回", avatarPreset: "cloud-rose" }]} usage={usage} onNavigate={vi.fn()} {...props} open={open} onOpenChange={next => { setOpen(next); props.onOpenChange?.(next); }} tasksOpen={tasksOpen} onTasksToggle={setTasksOpen} />;
}
async function openPanel(props: Partial<ChatLivePanelProps> = {}) {
  const user = userEvent.setup();
  const onNavigate = vi.fn();
  render(<Harness onNavigate={onNavigate} {...props} />);
  const trigger = screen.getByRole("button", { name: /^运行实况/ });
  if (trigger.getAttribute("aria-expanded") !== "true") await user.click(trigger);
  const dialog = await screen.findByRole("dialog", { name: "运行实况" });
  return { user, trigger, dialog, onNavigate, panel: within(dialog) };
}

afterEach(cleanup);

describe("共享运行实况浮卡", () => {
  it("未启用自动展示的调用方保留手动打开合同", async () => {
    const user = userEvent.setup();
    render(<Harness autoReveal={undefined} />);
    expect(screen.queryByRole("dialog")).toBeNull();
    await user.click(screen.getByRole("button", { name: /^运行实况/ }));
    expect(await screen.findByRole("dialog", { name: "运行实况" })).toBeTruthy();
  });

  it("无参与事实时保持收起，支持键盘打开、关闭与回焦", async () => {
    const user = userEvent.setup();
    render(<Harness members={[]} usage={undefined} />);
    const trigger = screen.getByRole("button", { name: /^运行实况/ });
    expect(trigger.className).toContain("rounded-full");
    expect(trigger.querySelector("small")?.textContent).toBe("2");
    expect(trigger.querySelector("i")?.className).toContain("before:animate-ping");
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    trigger.focus();
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("dialog", { name: "运行实况" })).toBeTruthy();
    expect(trigger.querySelector("svg")?.getAttribute("class")).toContain("rotate-180");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("发送回调直接打开实况时不把焦点移入成员分组", async () => {
    const props: ChatLivePanelProps = { open: false, autoReveal: true, onOpenChange: vi.fn(), count: 0, tasks: [], turns: [], members: [], tasksOpen: true, onTasksToggle: vi.fn(), onNavigate: vi.fn() };
    const composer = <input role="textbox" aria-label="下一条消息" />;
    const view = render(<>{composer}<ChatLivePanel {...props} /></>);
    view.rerender(<>{composer}<ChatLivePanel {...props} open count={1} members={[{ id: "member-1", name: "需求分析", status: "已返回" }]} /></>);
    const panel = within(await screen.findByRole("dialog", { name: "运行实况" }));
    expect(panel.getByText("需求分析")).toBeTruthy();
    expect(document.activeElement).toBe(document.body);
    screen.getByRole("textbox", { name: "下一条消息" }).focus();
    await waitFor(() => expect(props.onOpenChange).not.toHaveBeenCalled());
    expect(screen.getByRole("dialog", { name: "运行实况" })).toBeTruthy();
  });

  it("成员到达后自动展开头像与名称，手动收起不会被状态刷新重开", async () => {
    const user = userEvent.setup();
    const draft = <input role="textbox" aria-label="消息草稿" />;
    const view = render(<>{draft}<Harness members={[]} usage={undefined} /></>);
    const input = screen.getByRole("textbox", { name: "消息草稿" });
    input.focus();
    expect(screen.queryByRole("dialog")).toBeNull();
    view.rerender(<>{draft}<Harness usage={undefined} /></>);
    const panel = within(await screen.findByRole("dialog", { name: "运行实况" }));
    expect(document.activeElement).toBe(input);
    const members = within(panel.getByRole("region", { name: "协作成员" }));
    expect(members.getByText("需求分析")).toBeTruthy();
    expect(members.getByText("已返回")).toBeTruthy();
    expect(members.getByRole("button", { name: "协作成员" }).getAttribute("aria-expanded")).toBe("true");
    expect(panel.getByRole("region", { name: "协作成员" }).querySelector('[data-avatar-preset="cloud-rose"]')).toBeTruthy();
    await user.keyboard("{Escape}");
    view.rerender(<>{draft}<Harness usage={undefined} members={[{ id: "member-1", name: "需求分析", status: "运行中" }]} /></>);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await user.click(screen.getByRole("button", { name: /^运行实况/ }));
    expect(screen.getByText("需求分析")).toBeTruthy();
    expect(within(screen.getByRole("region", { name: "协作成员" })).getByText("运行中")).toBeTruthy();
  });

  it("MCP 首次使用自动展开名称，不显示 tools 或未用能力", async () => {
    const view = render(<Harness members={[]} usage={undefined} />);
    view.rerender(<Harness members={[]} usage={{ skills: [], processes: [], mcp: usage!.mcp }} />);
    const panel = within(await screen.findByRole("dialog", { name: "运行实况" }));
    expect(panel.getByText("资料服务")).toBeTruthy();
    expect(panel.getByText("仓库服务")).toBeTruthy();
    expect(panel.queryByRole("region", { name: "协作成员" })).toBeNull();
    expect(panel.queryByRole("region", { name: "Skills" })).toBeNull();
    expect(panel.queryByText(/tools/i)).toBeNull();
  });

  it("结束态使用灰点且不播放运行脉冲", async () => {
    const { trigger } = await openPanel({ running: false, count: 0 });
    expect(trigger.querySelector("small")?.textContent).toBe("0");
    expect(trigger.querySelector("i")?.className).toContain("bg-muted-foreground");
    expect(trigger.querySelector("i")?.className).not.toContain("animate-ping");
  });

  it("保留 AI 任务与成员分组的键盘折叠行为", async () => {
    const { user, panel } = await openPanel();
    for (const name of ["AI 任务", "协作成员"]) {
      const group = panel.getByRole("button", { name });
      expect(group.getAttribute("aria-expanded")).toBe("true");
      group.focus();
      await user.keyboard(" ");
      expect(group.getAttribute("aria-expanded")).toBe("false");
      await user.keyboard("{Enter}");
      expect(group.getAttribute("aria-expanded")).toBe("true");
    }
  });

  it("空范围不显示空分组、全局资源或未使用的能力", async () => {
    const { panel } = await openPanel({ tasks: [], turns: [], members: [], usage: undefined });
    expect(panel.getByText("尚未开始")).toBeTruthy();
    for (const name of [/^AI 任务/, /^协作成员/, /^Skills/, /^MCP/, /^后台进程/]) expect(panel.queryByRole("button", { name })).toBeNull();
    expect(panel.queryByText("没有运行中的开发机")).toBeNull();
  });

  it("Skills 默认展开实际使用名称，隐藏内部版本", async () => {
    const { panel } = await openPanel();
    expect(within(panel.getByRole("region", { name: "Skills" })).getAllByRole("listitem").map(row => row.textContent)).toEqual(["代码检查已使用", "范围核对已使用"]);
    expect(panel.queryByText("v2")).toBeNull();
  });

  it("MCP 保留实际调用、失败与取消事实，不罗列工具", async () => {
    const { panel } = await openPanel({ usage: { skills: [], processes: [], mcp: [{ id: "actual", name: "实际外接服务", releaseVersion: "v3", callCount: 4, activeCalls: 0, failedCalls: 2, cancelledCalls: 1, lastStatus: "canceled" }] } });
    expect(within(panel.getByRole("region", { name: "MCP" })).getAllByRole("listitem").map(row => row.textContent)).toEqual(["实际外接服务4 次调用 · 2 次失败 · 1 次取消"]);
    expect(panel.queryByText(/成功/)).toBeNull();
    expect(panel.queryByText("v3")).toBeNull();
  });

  it("同一 MCP 的冻结版本保持独立，未知终态不冒充取消", async () => {
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    try {
      const { panel } = await openPanel({ usage: { skills: [], processes: [], mcp: [
        { id: "same", name: "版本服务", releaseVersion: "v1", callCount: 1, activeCalls: 0, lastStatus: "unknown" },
        { id: "same", name: "版本服务", releaseVersion: "v2", callCount: 2, activeCalls: 0, lastStatus: "succeeded" },
      ] } });
      expect(within(panel.getByRole("region", { name: "MCP" })).getAllByRole("listitem").map(row => row.textContent)).toEqual(["版本服务1 次调用", "版本服务2 次调用"]);
      expect(errors).not.toHaveBeenCalled();
    } finally { errors.mockRestore(); }
  });

  it("后台进程默认展示真实运行和已结束状态", async () => {
    const { panel } = await openPanel();
    expect(within(panel.getByRole("region", { name: "后台进程" })).getAllByRole("listitem").map(row => row.textContent)).toEqual(["验证进程运行中", "扫描进程已结束"]);
  });

  it("保留 Task 和员工经验导航回调", async () => {
    const { user, panel, onNavigate } = await openPanel();
    await user.click(panel.getByRole("button", { name: /当前线程任务/ }));
    expect(onNavigate).toHaveBeenLastCalledWith("tasks/task-1");
    await user.click(panel.getByRole("button", { name: /经验沉淀/ }));
    expect(onNavigate).toHaveBeenLastCalledWith("my-ai?employee=role%2Fa%20%26%20b&tab=memory");
  });

  it.each([["paused", "已暂停"], ["creating", "创建中"], ["running", "运行中"], ["completed", "已完成"], ["failed", "失败"], ["canceled", "已取消"]] as const)("保留 Task 的 %s 状态", async (status, label) => {
    const { panel } = await openPanel({ tasks: [{ ...task, status }] });
    expect(panel.getAllByText(label).length).toBeGreaterThan(0);
  });

  it("Agent 会话计数包含排队与运行中的 Turn", async () => {
    const { panel } = await openPanel({ turns: [turn("queued"), turn("running", "turn-2"), turn("succeeded", "turn-3")] });
    expect(panel.getByText("2 个运行中")).toBeTruthy();
  });

  it("自定义详情保留返回焦点与关闭后重置，页脚和精确导航正常", async () => {
    const { user, panel, trigger, onNavigate } = await openPanel({ title: "当前 Thread 运行实况", description: <p>仅此 Thread</p>, overviewFooter: <p>本线程上下文用量</p>, details: [
      { id: "task", label: "执行详情", meta: "1 个任务", content: <p>模拟节点进度</p>, paths: ["tasks/task-1"] },
    ] });
    await user.click(panel.getByRole("button", { name: /当前线程任务/ }));
    expect(panel.getByText("模拟节点进度")).toBeTruthy();
    expect(onNavigate).not.toHaveBeenCalled();
    await user.click(panel.getByRole("button", { name: "返回运行实况" }));
    expect(document.activeElement).toBe(panel.getByRole("button", { name: "执行详情 1 个任务" }));
    expect(panel.getByText("本线程上下文用量")).toBeTruthy();
    await user.click(panel.getByRole("button", { name: "执行详情 1 个任务" }));
    await user.keyboard("{Escape}");
    await user.click(trigger);
    expect(screen.getByText("当前 Thread 运行实况")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "返回运行实况" })).toBeNull();
  });

  it("显式业务正文替换默认分组，保留页脚", async () => {
    const { panel } = await openPanel({ overviewBody: <section aria-label="Thread 执行现场">唯一业务正文</section>, overviewFooter: <p>独立页脚</p> });
    expect(panel.getByRole("region", { name: "Thread 执行现场" }).textContent).toBe("唯一业务正文");
    expect(panel.queryByText("当前线程任务")).toBeNull();
    expect(panel.queryByRole("region", { name: "协作成员" })).toBeNull();
    expect(panel.getByText("独立页脚")).toBeTruthy();
  });

  it("可访问名称不改变视觉文案，内嵌浮卡按层关闭", async () => {
    const user = userEvent.setup();
    const onKeyDown = vi.fn();
    render(<div onKeyDown={onKeyDown}><Harness triggerAriaLabel="Thread 运行现场" dialogAriaLabel="Thread 运行现场详情" overviewFooter={<ChatContextIndicator usage={{ usedTokens: 1000, capacityTokens: 10000, estimated: true }} />} /></div>);
    const trigger = screen.getByRole("button", { name: "Thread 运行现场" });
    expect(trigger.textContent).toContain("运行实况");
    await screen.findByRole("dialog", { name: "Thread 运行现场详情" });
    await user.click(screen.getByRole("button", { name: "上下文使用详情" }));
    expect(await screen.findByRole("dialog", { name: "上下文窗口" })).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "上下文窗口" })).toBeNull();
    expect(screen.getByRole("dialog", { name: "Thread 运行现场详情" })).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(trigger);
    expect(onKeyDown).not.toHaveBeenCalled();
  });

  it("全屏留白充足时自动展开紧凑浮卡，压窄收起且恢复后重开，手动关闭后不再自动弹出", async () => {
    const user = userEvent.setup();
    const observers: Array<{ cb: ResizeObserverCallback; targets: Element[] }> = [];
    const observe = vi.fn();
    vi.stubGlobal("ResizeObserver", class {
      private entry: { cb: ResizeObserverCallback; targets: Element[] };
      constructor(cb: ResizeObserverCallback) {
        this.entry = { cb, targets: [] };
        observers.push(this.entry);
      }
      observe = (target: Element) => { observe(target); this.entry.targets.push(target); };
      unobserve = vi.fn();
      disconnect = vi.fn();
    });
    const triggerResize = () => {
      for (const observer of [...observers]) {
        observer.cb(observer.targets.map(target => ({ target } as ResizeObserverEntry)), {} as ResizeObserver);
      }
    };
    let hostWidth = LIVE_PANEL_MIN_UNOBSTRUCTED_WIDTH + 100;
    let hostHeight = 900;
    function ResponsiveHarness(props: Partial<ChatLivePanelProps>) {
      const hostRef = useRef<HTMLDivElement>(null);
      const anchorRef = useRef<HTMLDivElement>(null);
      const bindHost = (node: HTMLDivElement | null) => {
        hostRef.current = node;
        if (node) {
          node.getBoundingClientRect = () => ({ width: hostWidth, height: hostHeight, top: 0, left: 0, right: hostWidth, bottom: hostHeight, x: 0, y: 0, toJSON: () => ({}) });
        }
      };
      return <div ref={bindHost}><div ref={anchorRef} /><Harness hostContainerRef={hostRef} anchorRef={anchorRef} {...props} /></div>;
    }
    try {
      const view = render(<ResponsiveHarness />);
      const dialog = await screen.findByRole("dialog", { name: "运行实况" });
      expect(dialog.className).toContain("w-80");
      expect(observe).toHaveBeenCalled();

      hostWidth = 1400;
      act(triggerResize);
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

      hostWidth = LIVE_PANEL_MIN_UNOBSTRUCTED_WIDTH + 100;
      act(triggerResize);
      expect(await screen.findByRole("dialog", { name: "运行实况" })).toBeTruthy();

      await user.keyboard("{Escape}");
      expect(screen.queryByRole("dialog")).toBeNull();

      hostWidth = 1400;
      act(triggerResize);
      hostWidth = LIVE_PANEL_MIN_UNOBSTRUCTED_WIDTH + 100;
      act(triggerResize);
      view.rerender(<ResponsiveHarness members={[{ id: "member-1", name: "需求分析", status: "运行中" }]} />);
      expect(screen.queryByRole("dialog")).toBeNull();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("窄屏下保持收起不自动遮挡，手动点击打开后仅在宽度进一步压窄时收起", async () => {
    const user = userEvent.setup();
    const observers: Array<{ cb: ResizeObserverCallback; targets: Element[] }> = [];
    vi.stubGlobal("ResizeObserver", class {
      private entry: { cb: ResizeObserverCallback; targets: Element[] };
      constructor(cb: ResizeObserverCallback) {
        this.entry = { cb, targets: [] };
        observers.push(this.entry);
      }
      observe = (target: Element) => { this.entry.targets.push(target); };
      unobserve = vi.fn();
      disconnect = vi.fn();
    });
    const triggerResize = () => {
      for (const observer of [...observers]) {
        observer.cb(observer.targets.map(target => ({ target } as ResizeObserverEntry)), {} as ResizeObserver);
      }
    };
    let hostWidth = 1400;
    let hostHeight = 900;
    function NarrowHarness() {
      const hostRef = useRef<HTMLDivElement>(null);
      const bindHost = (node: HTMLDivElement | null) => {
        hostRef.current = node;
        if (node) {
          node.getBoundingClientRect = () => ({ width: hostWidth, height: hostHeight, top: 0, left: 0, right: hostWidth, bottom: hostHeight, x: 0, y: 0, toJSON: () => ({}) });
        }
      };
      return <div ref={bindHost}><Harness hostContainerRef={hostRef} /></div>;
    }
    try {
      render(<NarrowHarness />);
      expect(screen.queryByRole("dialog")).toBeNull();

      await user.click(screen.getByRole("button", { name: /^运行实况/ }));
      expect(await screen.findByRole("dialog", { name: "运行实况" })).toBeTruthy();

      hostHeight = 760;
      act(triggerResize);
      expect(screen.getByRole("dialog", { name: "运行实况" })).toBeTruthy();

      hostWidth = 1024;
      act(triggerResize);
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

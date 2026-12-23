
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createHash, webcrypto } from "node:crypto";
import type { ReactElement } from "react";
// @vitest-environment jsdom

import { act, cleanup, fireEvent, render as renderBase, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import type { EventContentChunk, StageSnapshot, TaskEvent } from "../lib/types";
import { generativePartLoader } from "./assistant-ui/generative-ui/part-loader";
import { buildExecutionDetailGroups, currentSessionContextUsage, EventContentPager, SessionTimeline } from "./session-timeline";

const virtualizerProbe = vi.hoisted(() => ({ enabled: false, scroll: vi.fn() }));
vi.mock("@tanstack/react-virtual", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@tanstack/react-virtual")>();
  return { ...actual, useVirtualizer: (...args: Parameters<typeof actual.useVirtualizer>) => {
    const instance = actual.useVirtualizer(...args);
    if (virtualizerProbe.enabled) instance.scrollToIndex = virtualizerProbe.scroll;
    return instance;
  } };
});
function render(ui: ReactElement) {const client = new QueryClient({defaultOptions:{queries:{retry:false},mutations:{retry:false}}});return renderBase(ui,{wrapper:({children})=><QueryClientProvider client={client}>{children}</QueryClientProvider>});}
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

describe("SessionTimeline", () => {
  it("启动前失败仍展示失败和历史尝试；无 Session 时不能普通续聊", async () => {
    const failure = 'Stage "gray-select-function" Agent Runtime lock is not installed';
    const stage: StageSnapshot = { id: "gray-select-function", title: "抽取统一灰度选择纯函数", status: "failed", attempt: 4, failure, attempts: [1, 2, 3].map(attempt => ({ attempt, status: "failed", failure })) };
    const props = { stage, activeStages: [], events: [], connected: false, runtimeAvailable: true, followsActiveStage: true, sending: false, onSelectStage: vi.fn(), onFollowActive: vi.fn(), onLoadEventContent: vi.fn(), onSend: vi.fn(), onResume: vi.fn() };
    const view = render(<SessionTimeline {...props} />);
    expect(screen.getByRole("alert").textContent).toBe(failure);
    expect(screen.getByText(/当前未读取到此 Attempt 的 Session 记录/)).toBeTruthy();
    expect(screen.queryByText("Agent Session 正在准备")).toBeNull();
    expect(screen.getByRole("textbox", { name: "发送 Agent Session 消息" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "SkyMythos Resume" })).toBeTruthy();
    const history = screen.getByRole("button", { name: /历史尝试记录/ });
    fireEvent.click(history);
    expect(history.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("第 1 次尝试 · 失败")).toBeTruthy();
    expect(screen.getByText("第 3 次尝试 · 失败")).toBeTruthy();
    const events: TaskEvent[] = [{ seq: 1, taskId: "task-failed", workNodeId: stage.id, attempt: 4, sessionId: "session", type: "session.started", at: "2026-09-30T05:13:40Z" }, { seq: 2, taskId: "task-failed", workNodeId: stage.id, attempt: 4, sessionId: "session", type: "session.assistant_message", message: "失败前已有回复", at: "2026-09-30T05:13:41Z" }];
    view.rerender(<SessionTimeline {...props} events={events} />);
    expect(await screen.findByText("失败前已有回复")).toBeTruthy();
    expect(screen.getByRole("alert").textContent).toBe(failure);
    expect(screen.queryByText(/当前未读取到此 Attempt 的 Session 记录/)).toBeNull();
    expect(screen.getByRole("textbox", { name: "发送 Agent Session 消息" }).hasAttribute("disabled")).toBe(false);
  });

  it("pending 节点明确显示尚未执行，不伪装成 Session 正在准备", () => {
    render(<SessionTimeline stage={{ id: "pending", title: "后续节点", status: "pending" }} activeStages={[]} events={[]} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);
    expect(screen.getByText("WorkNode 尚未执行")).toBeTruthy();
    expect(screen.queryByText("Agent Session 正在准备")).toBeNull();
  });

  it("keeps the shared Chat Composer and transcript aligned inside the available width", () => {
    const stage: StageSnapshot = { id: "code", title: "实现一个很长但必须自适应的 WorkNode 标题", status: "running", attempt: 1 };
    render(<SessionTimeline stage={stage} activeStages={[]} events={[]} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);

    const surface = document.querySelector('[data-slot="session-timeline"]') as HTMLElement;
    const streamShell = document.querySelector('[data-slot="session-stream-shell"]') as HTMLElement;
    const composer = document.querySelector('[data-slot="session-composer"]') as HTMLElement;
    const composerDock = document.querySelector('[data-slot="session-composer-dock"]') as HTMLElement;
    const agentBotSlot = document.querySelector('[data-slot="contextual-agent-slot"]') as HTMLElement;
    const textarea = screen.getByRole("textbox", { name: "发送 Agent Session 消息" });
    const actions = document.querySelector('[data-slot="composer-send-settings"]') as HTMLElement;
    expect(surface.className).toContain("overflow-hidden");
    expect(surface.className).toContain("h-full");
    expect(streamShell.className).toContain("min-w-0");
    expect(streamShell.className).toContain("flex");
    expect(composer.className).toContain("border");
    expect(composerDock.className).toContain("shrink-0");
    expect(agentBotSlot.className).toContain("size-12");
    expect(agentBotSlot.className).toContain("absolute");
    expect(composer.closest('[data-slot="session-composer-layout"]')?.className).toContain("max-w-192");
    expect(textarea.className).toContain("w-full");
    expect(actions.className).toContain("flex");
  });

  it("保留失败草稿，普通发送不强制介入，中文组词与 Shift+Enter 不提交", async () => {
    const onSend = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValue(undefined);
    const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
    render(<SessionTimeline stage={stage} activeStages={[]} events={[]} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={onSend} />);
    const input = screen.getByRole("textbox", { name: "发送 Agent Session 消息" }) as HTMLTextAreaElement;
    fireEvent.change(input, { target: { value: "补齐测试" } });
    fireEvent.keyDown(input, { key: "Enter", isComposing: true });
    fireEvent.keyDown(input, { key: "Enter", shiftKey: true });
    expect(onSend).not.toHaveBeenCalled();
    fireEvent.keyDown(input, { key: "Enter" });
    await vi.waitFor(() => expect(onSend).toHaveBeenCalledWith("补齐测试", false));
    await vi.waitFor(() => expect(input.value).toBe("补齐测试"));
    fireEvent.click(screen.getByRole("button", { name: "加入队列" }));
    await vi.waitFor(() => expect(input.value).toBe(""));
    expect(onSend).toHaveBeenCalledTimes(2);
  });

  it("发送等待期间继续输入，完成后保留新的草稿", async () => {
    let resolve!: () => void;
    const onSend = vi.fn(() => new Promise<void>(done => {resolve=done;}));
    const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
    render(<SessionTimeline stage={stage} activeStages={[]} events={[]} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={onSend} />);
    const input=screen.getByRole("textbox",{name:"发送 Agent Session 消息"}) as HTMLTextAreaElement;
    fireEvent.change(input,{target:{value:"第一条"}});fireEvent.keyDown(input,{key:"Enter"});
    await vi.waitFor(()=>expect(onSend).toHaveBeenCalledWith("第一条",false));
    fireEvent.change(input,{target:{value:"继续补充"}});resolve();
    await vi.waitFor(()=>expect(input.value).toBe("继续补充"));
  });

  it("loads externalized event content one bounded page at a time", async () => {
    const event: TaskEvent = {
      seq: 1, taskId: "task-large", workNodeId: "code", type: "session.tool.completed", at: "2026-08-10T00:00:00Z",
      message: "preview", toolName: "bash", content: { id: "a".repeat(64), size: 2 << 20, sha256: "a".repeat(64), previewBytes: 7 },
    };
    const load = vi.fn().mockResolvedValue({ id: "a".repeat(64), offset: 0, data: "first page", nextOffset: 10, size: 2 << 20, done: false });
    render(<EventContentPager event={event} onLoad={load} />);

    fireEvent.click(await screen.findByRole("button", { name: "读取首段正文" }));
    expect(await screen.findByText("first page")).toBeTruthy();
    expect(load).toHaveBeenCalledWith("a".repeat(64), 0);
    expect(screen.getByRole("button", { name: "继续读取" })).toBeTruthy();
  });

  it("shows only the selected WorkNode latest Attempt", async () => {
    const stage: StageSnapshot = { id: "code", title: "实现", status: "completed", attempt: 2, attempts: [{ attempt: 1, status: "failed" }, { attempt: 2, status: "completed" }] };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-retry", workNodeId: "code", attempt: 1, type: "session.assistant_message", message: "旧 Attempt", at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-retry", workNodeId: "code", attempt: 2, type: "session.assistant_message", message: "最后 Attempt", at: "2026-08-10T00:01:00Z" },
    ];
    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected={false} followsActiveStage={false} sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);

    expect(await screen.findByText("最后 Attempt")).toBeTruthy();
    expect(screen.queryByText("旧 Attempt")).toBeNull();
  });

  it("binds visible rows to assistant-ui while keeping a long transcript virtualized", async () => {
    const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
    const events: TaskEvent[] = Array.from({ length: 120 }, (_, index) => ({
      seq: index + 1, taskId: "task-long", workNodeId: "code", sessionId: "session-1", attempt: 1,
      type: "session.assistant_message", message: `消息 ${index + 1}`, at: "2026-08-10T00:00:00Z",
      data: { kind: "message", role: "assistant", contentType: "text", messageId: `message-${index + 1}` },
    }));
    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);

    await vi.waitFor(() => expect(document.querySelectorAll('[data-slot="virtual-event"] .contents').length).toBeGreaterThan(0));
    expect(document.querySelectorAll('[data-slot="virtual-event"]').length).toBeLessThan(60);
    expect(document.querySelector('[data-slot="transcript"]')?.getAttribute("style")).toContain("height:");
  });

  it("isolates assistant message scope when the selected WorkNode changes", async () => {
    const first: TaskEvent = { seq: 1, taskId: "task-scope", workNodeId: "code", sessionId: "session-1", attempt: 1, type: "session.assistant_message", message: "代码节点回复", at: "2026-08-10T00:00:00Z" };
    const second: TaskEvent = { ...first, workNodeId: "review", sessionId: "session-2", message: "复核节点回复" };
    const props = { activeStages: [], connected: true, followsActiveStage: false, sending: false, onSelectStage: vi.fn(), onFollowActive: vi.fn(), onLoadEventContent: vi.fn(), onSend: vi.fn() };
    const view = render(<SessionTimeline {...props} stage={{ id: "code", title: "实现", status: "running", attempt: 1 }} events={[first, second]} />);
    expect(await screen.findByText("代码节点回复")).toBeTruthy();

    view.rerender(<SessionTimeline {...props} stage={{ id: "review", title: "复核", status: "running", attempt: 1 }} events={[first, second]} />);
    expect(await screen.findByText("复核节点回复")).toBeTruthy();
    expect(screen.queryByText("代码节点回复")).toBeNull();
    expect(document.querySelectorAll('[data-slot="virtual-event"] .contents')).toHaveLength(1);
  });

  it.each(["completed", "failed"] as const)("keeps normal chat separate from explicit Resume for a %s WorkNode", async (status) => {
    const stage: StageSnapshot = { id: "code", title: "实现", status, attempt: 2 };
    const onSend = vi.fn();
    const onResume = vi.fn();
    const events: TaskEvent[] = [{ seq: 1, taskId: "task-chat", workNodeId: "code", attempt: 2, sessionId: "existing-session", type: "session.started", at: "2026-09-30T05:13:40Z" }];
    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected={false} runtimeAvailable followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={onSend} onResume={onResume} />);

    const composer = screen.getByRole("textbox", { name: "发送 Agent Session 消息" });
    expect(composer.hasAttribute("disabled")).toBe(false);
    expect(composer.getAttribute("placeholder")).toBe("继续当前 WorkNode 的对话…");
    fireEvent.change(composer, { target: { value: "补齐并发测试后继续" } });
    fireEvent.keyDown(composer, { key: "Enter" });

    await vi.waitFor(() => expect(onSend).toHaveBeenCalledWith("补齐并发测试后继续", false));
    expect(onResume).not.toHaveBeenCalled();
    await vi.waitFor(() => expect((composer as HTMLTextAreaElement).value).toBe(""));
    fireEvent.change(composer, { target: { value: "显式重跑指令" } });
    fireEvent.click(screen.getByRole("button", { name: "SkyMythos Resume" }));
    expect(onResume).toHaveBeenCalledWith("显式重跑指令");
    expect(onSend).toHaveBeenCalledTimes(1);
    expect((composer as HTMLTextAreaElement).value).toBe("显式重跑指令");
  });

  it("keeps a terminal WorkNode read-only after its Runtime is gone", () => {
    const stage: StageSnapshot = { id: "code", title: "实现", status: "failed", attempt: 2 };
    render(<SessionTimeline stage={stage} activeStages={[]} events={[]} connected={false} runtimeAvailable={false} followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} onResume={vi.fn()} />);

    const composer = screen.getByRole("textbox", { name: "发送 Agent Session 消息" });
    expect(composer.hasAttribute("disabled")).toBe(true);
    expect(composer.getAttribute("placeholder")).toContain("Runtime 不可用");
  });

  it("renders consecutive ACP text chunks as one assistant message", async () => {
    const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
    const messageData = { kind: "message", role: "assistant", contentType: "text" };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-stream", workNodeId: "code", sessionId: "session-1", attempt: 1, type: "session.assistant_message", message: "backend", data: messageData, at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-stream", workNodeId: "code", sessionId: "session-1", attempt: 1, type: "session.assistant_message", message: " change", data: messageData, at: "2026-08-10T00:00:01Z" },
      { seq: 3, taskId: "task-stream", workNodeId: "code", sessionId: "session-1", attempt: 1, type: "session.assistant_message", message: " consistent", data: messageData, at: "2026-08-10T00:00:02Z" },
    ];

    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);

    expect(await screen.findByText("backend change consistent")).toBeTruthy();
    expect(document.querySelectorAll('[data-slot="assistant-event"]')).toHaveLength(1);
    expect(screen.queryByText("ACP event profile")).toBeNull();
  });

  it("renders only the latest ACP Plan snapshot and does not gate the Session composer", async () => {
    const stage: StageSnapshot = { id: "plan", title: "实现", status: "running", attempt: 1 };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-plan", workNodeId: "plan", attempt: 1, type: "session.plan.updated", data: { entries: [{ id: "discover", content: "确认协议能力", status: "completed" }, { id: "old", content: "旧计划", status: "pending" }] }, at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-plan", workNodeId: "plan", attempt: 1, type: "session.plan.updated", data: { entries: [{ id: "render", content: "渲染收到的 Plan", status: "in_progress" }] }, at: "2026-08-10T00:00:01Z" },
    ];

    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);

    const plan = await screen.findByLabelText("当前执行计划");
    expect(plan.textContent).toContain("渲染收到的 Plan");
    expect(plan.textContent).not.toContain("确认协议能力");
    expect(plan.textContent).not.toContain("旧计划");
    expect(screen.getByRole("textbox", { name: "发送 Agent Session 消息" }).hasAttribute("disabled")).toBe(false);
  });

  it("clears the rendered ACP Plan when the Agent sends an empty snapshot or removes it", async () => {
    const stage: StageSnapshot = { id: "plan", title: "实现", status: "running", attempt: 1 };
    const baseEvent: TaskEvent = { seq: 1, taskId: "task-plan", workNodeId: "plan", attempt: 1, type: "session.plan.updated", data: { entries: [{ id: "render", content: "渲染收到的 Plan", status: "pending" }] }, at: "2026-08-10T00:00:00Z" };
    const props = { stage, activeStages: [], connected: true, followsActiveStage: false, sending: false, onSelectStage: vi.fn(), onFollowActive: vi.fn(), onLoadEventContent: vi.fn(), onSend: vi.fn() };
    const view = render(<SessionTimeline {...props} events={[baseEvent]} />);

    expect(await screen.findByLabelText("当前执行计划")).toBeTruthy();
    view.rerender(<SessionTimeline {...props} events={[baseEvent, { ...baseEvent, seq: 2, type: "session.plan.removed", data: undefined }]} />);
    expect(screen.queryByLabelText("当前执行计划")).toBeNull();
    view.rerender(<SessionTimeline {...props} events={[baseEvent, { ...baseEvent, seq: 3, data: { entries: [] } }]} />);
    expect(screen.queryByLabelText("当前执行计划")).toBeNull();
  });

  it("resets the Plan at a new Session boundary and ignores late updates from the prior Session", async () => {
    const stage: StageSnapshot = { id: "plan", title: "实现", status: "running", attempt: 1 };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-plan", workNodeId: "plan", attempt: 1, sessionId: "session-old", type: "session.started", at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-plan", workNodeId: "plan", attempt: 1, sessionId: "session-old", type: "session.plan.updated", data: { entries: [{ content: "旧 Session 的计划", priority: "high", status: "pending" }] }, at: "2026-08-10T00:00:01Z" },
      { seq: 3, taskId: "task-plan", workNodeId: "plan", attempt: 1, sessionId: "session-current", type: "session.started", at: "2026-08-10T00:00:02Z" },
      { seq: 4, taskId: "task-plan", workNodeId: "plan", attempt: 1, sessionId: "session-old", type: "session.plan.updated", data: { entries: [{ content: "迟到的旧计划", priority: "high", status: "completed" }] }, at: "2026-08-10T00:00:03Z" },
      { seq: 5, taskId: "task-plan", workNodeId: "plan", attempt: 1, sessionId: "session-current", type: "session.plan.updated", data: { entries: [{ content: "当前 Session 的计划", priority: "medium", status: "in_progress" }] }, at: "2026-08-10T00:00:04Z" },
    ];

    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);

    const plan = await screen.findByLabelText("当前执行计划");
    expect(plan.textContent).toContain("当前 Session 的计划");
    expect(plan.textContent).toContain("进行中");
    expect(plan.textContent).toContain("中优先级");
    expect(plan.textContent).not.toContain("旧 Session 的计划");
    expect(plan.textContent).not.toContain("迟到的旧计划");
  });

  it("keeps a long Plan inside a bounded scrollable region and maps unknown ACP labels safely", async () => {
    const stage: StageSnapshot = { id: "plan", title: "实现", status: "running", attempt: 1 };
    const events: TaskEvent[] = [{ seq: 1, taskId: "task-plan", workNodeId: "plan", attempt: 1, type: "session.plan.updated", data: { entries: [{ content: "未知标签", priority: "urgent", status: "blocked" }] }, at: "2026-08-10T00:00:00Z" }];

    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);

    const plan = await screen.findByLabelText("当前执行计划");
    expect(plan.className).toContain("max-h-48");
    expect(plan.className).toContain("overflow-y-auto");
    expect(plan.textContent).toContain("状态未知");
    expect(plan.textContent).toContain("优先级未知");
    expect(plan.className).not.toContain("blocked");
  });

  it("does not merge ACP text chunks across message or tool boundaries", async () => {
    const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-stream", workNodeId: "code", sessionId: "session-1", attempt: 1, type: "session.assistant_message", message: "first", data: { kind: "message", role: "assistant", contentType: "text", messageId: "msg-1" }, at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-stream", workNodeId: "code", sessionId: "session-1", attempt: 1, type: "session.assistant_message", message: "second", data: { kind: "message", role: "assistant", contentType: "text", messageId: "msg-2" }, at: "2026-08-10T00:00:01Z" },
      { seq: 3, taskId: "task-stream", workNodeId: "code", sessionId: "session-1", attempt: 1, type: "session.tool.completed", toolCallId: "tool-1", toolName: "bash", summary: "检查仓库", at: "2026-08-10T00:00:02Z" },
      { seq: 4, taskId: "task-stream", workNodeId: "code", sessionId: "session-1", attempt: 1, type: "session.assistant_message", message: "third", data: { kind: "message", role: "assistant", contentType: "text", messageId: "msg-2" }, at: "2026-08-10T00:00:03Z" },
    ];

    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);

    expect(await screen.findByText("first")).toBeTruthy();
    expect(screen.getByText("second")).toBeTruthy();
    expect(screen.getByText("third")).toBeTruthy();
    expect(document.querySelectorAll('[data-slot="assistant-event"]')).toHaveLength(3);
    expect(screen.queryByText("ACP event profile")).toBeNull();
  });

  it("groups consecutive execution events into one compact activity timeline", async () => {
    const stage: StageSnapshot = { id: "verify", title: "执行 E2E 测试", status: "running", attempt: 1 };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-activity", workNodeId: "verify", attempt: 1, type: "session.usage", inputTokens: 197, outputTokens: 251, at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-activity", workNodeId: "verify", attempt: 1, type: "session.tool.completed", toolCallId: "tool:exec-1", toolName: "bash", summary: "运行容器测试", durationMs: 4200, at: "2026-08-10T00:00:01Z" },
      { seq: 3, taskId: "task-activity", workNodeId: "verify", attempt: 1, type: "session.reasoning", message: "检查测试输出。", at: "2026-08-10T00:00:02Z" },
    ];

    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);
    fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[0]!);

    const activity = await screen.findByRole("region", { name: "执行活动" });
    expect(document.querySelectorAll('[data-slot="session-activity-group"]')).toHaveLength(1);
    expect(activity.querySelectorAll('[data-slot="session-activity-row"]')).toHaveLength(2);
    expect(screen.getByText("运行详情 · 1 条系统更新")).toBeTruthy();
    expect(screen.queryByText("上下文用量已更新 · 197 input / 251 output")).toBeNull();
    expect(screen.getByText("运行容器测试")).toBeTruthy();
    expect(screen.getByText("思考过程")).toBeTruthy();
  });

  it("retains the first tool summary when later lifecycle events omit it", async () => {
    const stage: StageSnapshot = { id: "inspect", title: "检查实现", status: "completed", attempt: 1 };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-tool", workNodeId: "inspect", attempt: 1, type: "session.tool.started", toolCallId: "tool:read-1", toolName: "read_file", summary: "读取 session-timeline.tsx", message: "components/console/web/src/components/session-timeline.tsx", at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-tool", workNodeId: "inspect", attempt: 1, type: "session.tool.updated", toolCallId: "tool:read-1", message: "已读取首段", at: "2026-08-10T00:00:01Z" },
      { seq: 3, taskId: "task-tool", workNodeId: "inspect", attempt: 1, type: "session.tool.completed", toolCallId: "tool:read-1", durationMs: 421, at: "2026-08-10T00:00:02Z" },
    ];

    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected={false} followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);
    fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[0]!);

    expect(await screen.findByText("读取 session-timeline.tsx")).toBeTruthy();
    expect(document.querySelectorAll('[data-slot="session-activity-row"]')).toHaveLength(1);
  });

  it("keeps an expanded tool detail open when its lifecycle reaches completion", async () => {
    const stage: StageSnapshot = { id: "inspect", title: "检查实现", status: "running", attempt: 1 };
    const started: TaskEvent = { seq: 1, taskId: "task-tool", workNodeId: "inspect", sessionId: "session-1", attempt: 1, type: "session.tool.started", toolCallId: "tool:read-1", toolName: "read_file", summary: "读取 session-timeline.tsx", message: "首段输出", at: "2026-08-10T00:00:00Z" };
    const props = { stage, activeStages: [], connected: true, followsActiveStage: false, sending: false, onSelectStage: vi.fn(), onFollowActive: vi.fn(), onLoadEventContent: vi.fn(), onSend: vi.fn() };
    const view = render(<SessionTimeline {...props} events={[started]} />);
    fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[0]!);

    fireEvent.click(await screen.findByRole("button", { name: /读取 session-timeline\.tsx · 执行中/ }));
    expect(screen.getByLabelText("输出内容").textContent).toContain("首段输出");
    view.rerender(<SessionTimeline {...props} events={[started, { ...started, seq: 2, type: "session.tool.completed", summary: undefined, durationMs: 421, at: "2026-08-10T00:00:01Z" }]} />);

    expect(screen.getByLabelText("输出内容").textContent).toContain("首段输出");
    expect(screen.getByRole("button", { name: /读取 session-timeline\.tsx · 已完成/ })).toBeTruthy();
  });

  it("keeps an expanded tool detail open when later activity events arrive", async () => {
    const stage: StageSnapshot = { id: "inspect", title: "检查实现", status: "running", attempt: 1 };
    const started: TaskEvent = { seq: 1, taskId: "task-tool", workNodeId: "inspect", sessionId: "session-1", attempt: 1, type: "session.tool.started", toolCallId: "tool:read-1", toolName: "read_file", summary: "读取 session-timeline.tsx", message: "首段输出", at: "2026-08-10T00:00:00Z" };
    const props = { stage, activeStages: [], connected: true, followsActiveStage: false, sending: false, onSelectStage: vi.fn(), onFollowActive: vi.fn(), onLoadEventContent: vi.fn(), onSend: vi.fn() };
    const view = render(<SessionTimeline {...props} events={[started]} />);
    fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[0]!);

    fireEvent.click(await screen.findByRole("button", { name: /读取 session-timeline\.tsx · 执行中/ }));
    view.rerender(<SessionTimeline {...props} events={[started, { seq: 2, taskId: "task-tool", workNodeId: "inspect", sessionId: "session-1", attempt: 1, type: "session.usage", inputTokens: 20, outputTokens: 8, at: "2026-08-10T00:00:01Z" }, { seq: 3, taskId: "task-tool", workNodeId: "inspect", sessionId: "session-1", attempt: 1, type: "session.tool.started", toolCallId: "tool:search-2", summary: "搜索测试", at: "2026-08-10T00:00:02Z" }]} />);

    expect(screen.getByLabelText("输出内容").textContent).toContain("首段输出");
    expect(screen.getByText("搜索测试")).toBeTruthy();
    expect(screen.getByText("运行详情 · 1 条系统更新")).toBeTruthy();
  });

  it("keeps a merged tool before an intervening assistant message", async () => {
    const stage: StageSnapshot = { id: "inspect", title: "检查实现", status: "completed", attempt: 1 };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-tool", workNodeId: "inspect", sessionId: "session-1", attempt: 1, type: "session.tool.started", toolCallId: "tool:read-1", summary: "读取仓库", at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-tool", workNodeId: "inspect", sessionId: "session-1", attempt: 1, type: "session.assistant_message", message: "继续分析", data: { kind: "message", role: "assistant", contentType: "text", messageId: "message-1" }, at: "2026-08-10T00:00:01Z" },
      { seq: 3, taskId: "task-tool", workNodeId: "inspect", sessionId: "session-1", attempt: 1, type: "session.tool.completed", toolCallId: "tool:read-1", durationMs: 40, at: "2026-08-10T00:00:02Z" },
    ];

    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected={false} followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);
    fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[0]!);

    const tool = await screen.findByText("读取仓库");
    expect(tool).toBeTruthy();
    expect(screen.getByText("继续分析")).toBeTruthy();
  });

  it("does not merge matching tool call IDs across Session boundaries", async () => {
    const stage: StageSnapshot = { id: "inspect", title: "检查实现", status: "completed", attempt: 1 };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-tool", workNodeId: "inspect", sessionId: "session-1", attempt: 1, type: "session.tool.started", toolCallId: "tool:read-1", summary: "旧 Session 读取", at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-tool", workNodeId: "inspect", sessionId: "session-2", attempt: 1, type: "session.tool.completed", toolCallId: "tool:read-1", summary: "新 Session 读取", at: "2026-08-10T00:00:01Z" },
    ];

    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected={false} followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);
    fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[0]!);

    expect(await screen.findByText("旧 Session 读取")).toBeTruthy();
    fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[1]!);
    expect(screen.getByText("新 Session 读取")).toBeTruthy();
    expect(screen.queryByText("旧 Session 读取")).toBeNull();
  });

  it("keeps failed system events visible while completed events move into runtime details", async () => {
    const stage: StageSnapshot = { id: "recover", title: "恢复执行", status: "failed", attempt: 1 };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-failure", workNodeId: "recover", attempt: 1, type: "session.started", at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-failure", workNodeId: "recover", attempt: 1, type: "session.turn.failed", summary: "Sandbox 不可用", at: "2026-08-10T00:00:01Z" },
    ];

    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected={false} followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);
    const failure = await screen.findByText("Turn 失败：Sandbox 不可用");
    expect(failure.closest("article")?.getAttribute("data-chat-layout")).toBe("slack");
    expect(within(failure.closest("article")!).getByText("Agent")).toBeTruthy();
    expect(failure.closest("article")?.querySelector("time")).toBeTruthy();
    expect(screen.queryByRole("complementary", { name: "执行详情" })).toBeNull();
    fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[0]!);
    expect(await screen.findByText("运行详情 · 1 条系统更新")).toBeTruthy();
  });

  it("renders pending and dropped user messages in the user message shell", () => {
    const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task", workNodeId: "code", type: "session.message.pending", message: "等待发送", at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task", workNodeId: "code", type: "session.message.dropped", message: "未送达内容", at: "2026-08-10T00:00:01Z" },
    ];
    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);
    for (const [message, state] of [["等待发送", "pending"], ["未送达内容", "dropped"]]) {
      const article = screen.getByText(message).closest("article")!;
      expect(article.getAttribute("data-slot")).toBe("pending-event");
      expect(article.getAttribute("data-message-state")).toBe(state);
      expect(article.classList.contains("justify-end")).toBe(true);
      expect(article.querySelector("time")).toBeTruthy();
    }
    expect(screen.getByText("未投递")).toBeTruthy();
  });

  it("provides a semantic content minimap with keyboard navigation", async () => {
    const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
    const events: TaskEvent[] = [
      { seq: 1, taskId: "task-map", workNodeId: "code", attempt: 1, type: "session.user_message", message: "实现调用链", at: "2026-08-10T00:00:00Z" },
      { seq: 2, taskId: "task-map", workNodeId: "code", attempt: 1, type: "session.tool.completed", toolName: "bash", summary: "运行测试", at: "2026-08-10T00:00:01Z" },
      { seq: 3, taskId: "task-map", workNodeId: "code", attempt: 1, type: "session.assistant_message", message: "已经完成", at: "2026-08-10T00:00:02Z" },
    ];
    render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={vi.fn()} />);

    const minimap = await screen.findByRole("slider", { name: "Agent Session 内容导航" });
    const minimapWrap = document.querySelector('[data-slot="session-content-minimap-wrap"]') as HTMLElement;
    expect(minimapWrap.className).toContain("left-1.5");
    expect(minimapWrap.className).not.toContain("right-1.5");
    fireEvent.pointerMove(minimap, { buttons: 0, clientY: 10 });
    const preview = document.querySelector('[data-slot="session-minimap-preview"]') as HTMLElement;
    expect(preview.className).toContain("left-6");
    expect(preview.className).toContain("hidden");
    expect(preview.className).toContain("xl:grid");
    expect(preview.className).not.toContain("right-6");
    expect(minimap.getAttribute("aria-valuenow")).toBe("0");
    fireEvent.keyDown(minimap, { key: "End" });
    expect(minimap.getAttribute("aria-valuenow")).toBe("100");
  });

});


describe("WorkNode 上下文窗口", () => {
  const event = (seq: number, type: string, sessionId: string, data?: Record<string, unknown>): TaskEvent => ({ seq, type, sessionId, data, taskId: "task", workNodeId: "code", at: "2026-09-27T00:00:00Z" });
  it("读取最后一次真实占用，允许压缩后降低，不累计计费 token", () => {
    expect(currentSessionContextUsage([
      event(1, "session.started", "one"),
      event(2, "session.usage", "one", { used: 120000, size: 200000 }),
      event(3, "session.context.updated", "one", { used: 40000, size: 200000 }),
    ])).toEqual({ usedTokens: 40000, capacityTokens: 200000, estimated: false, observedAt: "2026-09-27T00:00:00Z" });
    expect(currentSessionContextUsage([{ ...event(1, "session.usage", "one"), inputTokens: 9000 }])).toBeUndefined();
  });
  it("透传最新快照的上下文分项，丢弃格式不符的分段", () => {
    expect(currentSessionContextUsage([
      event(1, "session.started", "one"),
      event(2, "session.context.updated", "one", { used: 100, size: 1000, breakdown: [{ category: "messages", tokens: 60 }, { category: "agents", tokens: 40 }, { category: "tools" }] }),
    ])).toEqual({ usedTokens: 100, capacityTokens: 1000, estimated: false, observedAt: "2026-09-27T00:00:00Z", breakdown: [{ category: "messages", tokens: 60 }, { category: "agents", tokens: 40 }] });
  });
  it("保留旧明细的独立统计元数据，新协议容量未知仍显示真实 Token", () => {
    const snapshot = { usedTokens: 120, capacityTokens: 0, estimated: false, observedAt: "2026-10-10T16:01:00Z", breakdownStatus: "stale", breakdownUsedTokens: 100, breakdownObservedAt: "2026-10-10T16:00:00Z", breakdownEstimated: true, breakdown: [{ category: "skills", tokens: 30 }, { category: "mcp_tools", tokens: 70 }] };
    expect(currentSessionContextUsage([event(1, "session.context.updated", "one", { contextUsage: snapshot })])).toEqual(snapshot);
    expect(currentSessionContextUsage([event(1, "session.context.updated", "one", { contextUsage: { ...snapshot, usedTokens: -1 } })])).toBeUndefined();
  });
  it("新 Session 不借用旧 Session 的窗口占用，忽略迟到的旧事件", () => {
    expect(currentSessionContextUsage([
      event(1, "session.started", "old"),
      event(2, "session.context.updated", "old", { used: 90000, size: 100000 }),
      event(3, "session.started", "new"),
      event(4, "session.context.updated", "old", { used: 91000, size: 100000 }),
    ])).toBeUndefined();
  });
  it("切换模型后不显示旧模型的窗口容量", () => {
    expect(currentSessionContextUsage([
      event(1, "session.started", "one"),
      event(2, "session.context.updated", "one", { used: 40000, size: 200000, modelId: "old" }),
      event(3, "session.turn.started", "one", { model: { modelId: "new" } }),
    ])).toBeUndefined();
  });
  it("无容量或无效值显示未知，不沿用旧的统计", () => {
    for (const data of [{ used: 1, size: 0 }, { used: -1, size: 100 }, { used: 1, size: NaN }, { used: "1", size: 100 }]) {
      expect(currentSessionContextUsage([event(1, "session.context.updated", "one", { used: 4, size: 100 }), event(2, "session.context.updated", "one", data)])).toBeUndefined();
    }
  });
});


describe("Session 正式消息内容", () => {
  beforeAll(async () => { await generativePartLoader.load(); });
  const candidate = (text: string) => ({ schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", summary: "回放", spec: { root: [{ component: "Summary", key: "summary", props: { title: "结果", text } }] } });
  const message = (text: string, card: string, revision = 1) => ({ id: "answer", contentRevision: revision, content: [{ type: "text", text }, { type: "ui", id: "part", format: "fusion.ui/1", candidate: candidate(card) }] });
  const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
  const props = { workspaceId: "ws", taskId: "task", stage, activeStages: [], connected: false, followsActiveStage: false, sending: false, onSelectStage: vi.fn(), onFollowActive: vi.fn(), onLoadEventContent: vi.fn(), onSend: vi.fn() };
  const event: TaskEvent = { seq: 1, taskId: "task", workNodeId: "code", attempt: 1, sessionId: "session", toolCallId: "call", type: "session.tool.completed", summary: "生成结果", message: "原始工具输出", at: "2026-10-29T00:00:00Z" };
  const external = (text: string, revision: number) => {
    const raw = JSON.stringify({ id: "answer", role: "assistant", contentRevision: revision, content: [{ type: "ui", id: "part", format: "fusion.ui/1", candidate: candidate(text) }] });
    const sha256 = createHash("sha256").update(raw).digest("hex");
    const size = Buffer.byteLength(raw);
    return { message: { id: "answer", role: "assistant", contentRevision: revision, contentRef: { id: sha256, sha256, size, previewBytes: 0 } }, chunk: { id: sha256, offset: 0, data: raw, nextOffset: size, size, done: true } satisfies EventContentChunk };
  };

  it("工具事件携带的正式快照进入所属正文，详情只保留工具过程", async () => {
    const events: TaskEvent[] = [
      { ...event, seq: 1, type: "session.turn.started", toolCallId: undefined, message: undefined },
      { ...event, seq: 2, type: "session.assistant_message", toolCallId: undefined, message: "正文", data: { kind: "message", messageId: "answer", contentType: "text" } },
      { ...event, seq: 3, data: { message: message("正文", "Session完整卡片"), uiArtifact: candidate("原始事件不能展示") } },
      { ...event, seq: 4, type: "session.turn.completed", toolCallId: undefined, message: undefined },
    ];
    render(<SessionTimeline {...props} events={events} />);
    const card = await screen.findByText("Session完整卡片");
    expect(card.closest('[data-slot="chat-reply-content"]')).toBeTruthy();
    expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
    expect(screen.queryByText("原始事件不能展示")).toBeNull();
    fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[0]!);
    const panel = screen.getByRole("complementary", { name: "执行详情" });
    expect(within(panel).queryByTestId("generative-ui-artifact")).toBeNull();
    fireEvent.click(within(panel).getByRole("button", { name: /生成结果 · 已完成/ }));
    expect(within(panel).getByText("原始工具输出")).toBeTruthy();
    expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
  });

  it("重复与迟到旧快照不覆盖最新消息，并隔离 Session、attempt 和 Workspace", async () => {
    const first = { ...event, data: { message: message("正文", "第一版", 1) } };
    const next = { ...event, seq: 2, data: { message: message("正文", "第二版", 2) } };
    const old = { ...event, seq: 3, data: { message: message("旧正文", "迟到旧版", 1) } };
    const view = render(<SessionTimeline {...props} events={[first, next, old]} />);
    expect(await screen.findByText("第二版")).toBeTruthy();
    expect(screen.queryByText("迟到旧版")).toBeNull();
    expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
    const retry = { ...event, attempt: 2, data: { message: message("再次执行", "第二次尝试") } };
    view.rerender(<SessionTimeline {...props} stage={{ ...stage, attempt: 2 }} events={[first, next, retry]} />);
    expect(await screen.findByText("第二次尝试")).toBeTruthy();
    expect(screen.queryByText("第二版")).toBeNull();
    view.rerender(<SessionTimeline {...props} workspaceId="ws-2" stage={{ ...stage, attempt: 2 }} events={[{ ...retry, data: { message: message("范围正文", "另一 Workspace") } }]} />);
    expect(await screen.findByText("另一 Workspace")).toBeTruthy();
    expect(screen.queryByText("第二次尝试")).toBeNull();
  });

  it("不会从工具事件或普通 JSON 猜测正文卡片", () => {
    render(<SessionTimeline {...props} events={[{ ...event, data: { uiArtifact: candidate("不应显示") }, message: JSON.stringify(candidate("普通 JSON")) }]} />);
    expect(screen.queryByTestId("generative-ui-artifact")).toBeNull();
    expect(screen.queryByTestId("generative-ui-fallback")).toBeNull();
  });

  it("无效消息 UI 只降级该正文 part，工具过程仍可查看", () => {
    const invalid = { ...message("正文", "不会渲染"), content: [{ type: "ui", id: "part", format: "fusion.ui/1", candidate: { ...candidate("不会渲染"), summary: "产物摘要", spec: { root: [{ component: "Unknown", key: "x", props: {} }] } } }] };
    render(<SessionTimeline {...props} events={[{ ...event, data: { message: invalid } }]} />);
    expect(screen.getByTestId("generative-ui-fallback").getAttribute("data-diagnostic-code")).toBe("unknown_component");
    expect(screen.getByText("产物摘要")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "执行详情" }));
    const panel = screen.getByRole("complementary", { name: "执行详情" });
    expect(within(panel).queryByTestId("generative-ui-fallback")).toBeNull();
  });

  it("外置快照加载后进入正文，旧版本迟到不能覆盖新版本", async () => {
    vi.stubGlobal("crypto", webcrypto);
    const first = external("旧快照", 1);
    const second = external("新快照", 2);
    let resolveOld!: (chunk: EventContentChunk) => void;
    const load = vi.fn((id: string) => id === first.chunk.id ? new Promise<EventContentChunk>(resolve => { resolveOld = resolve; }) : Promise.resolve(second.chunk));
    const firstEvent = { ...event, type: "session.assistant_message", toolCallId: undefined, data: { message: first.message } };
    const view = render(<SessionTimeline {...props} onLoadEventContent={load} events={[firstEvent]} />);
    await waitFor(() => expect(resolveOld).toBeTypeOf("function"));
    view.rerender(<SessionTimeline {...props} onLoadEventContent={load} events={[firstEvent, { ...event, seq: 2, data: { message: second.message } }]} />);
    const card = await screen.findByText("新快照");
    expect(card.closest('[data-slot="chat-reply-content"]')).toBeTruthy();
    await act(async () => resolveOld(first.chunk));
    expect(screen.queryByText("旧快照")).toBeNull();
    expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
  });

  it("外置快照读取失败显示错误并支持重试", async () => {
    vi.stubGlobal("crypto", webcrypto);
    const snapshot = external("重试后正文", 1);
    const load = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(snapshot.chunk);
    render(<SessionTimeline {...props} onLoadEventContent={load} events={[{ ...event, data: { message: snapshot.message } }]} />);
    expect((await screen.findByRole("alert")).textContent).toContain("正文读取失败");
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByText("重试后正文")).toBeTruthy();
    expect(load).toHaveBeenCalledTimes(2);
  });

  it("切换工作区后旧作用域的外置请求不能回填", async () => {
    vi.stubGlobal("crypto", webcrypto);
    const snapshot = external("当前范围内容", 1);
    const pending: Array<(chunk: EventContentChunk) => void> = [];
    const load = vi.fn(() => new Promise<EventContentChunk>(resolve => pending.push(resolve)));
    const events = [{ ...event, data: { message: snapshot.message } }];
    const view = render(<SessionTimeline {...props} onLoadEventContent={load} events={events} />);
    await waitFor(() => expect(pending).toHaveLength(1));
    view.rerender(<SessionTimeline {...props} workspaceId="ws-2" onLoadEventContent={load} events={events} />);
    await waitFor(() => expect(pending).toHaveLength(2));
    await act(async () => pending[0]!(snapshot.chunk));
    expect(screen.queryByText("当前范围内容")).toBeNull();
    await act(async () => pending[1]!(snapshot.chunk));
    expect(await screen.findByText("当前范围内容")).toBeTruthy();
    expect(load).toHaveBeenCalledTimes(2);
  });
});

it("搜索已加载消息并按事件定位，切换 attempt 清理搜索", () => {
  const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
  const events: TaskEvent[] = [
    { seq: 1, taskId: "task", workNodeId: "code", attempt: 1, type: "session.user_message", message: "Alpha 关键词", at: "2026-01-01T00:00:00Z" },
    { seq: 2, taskId: "task", workNodeId: "code", attempt: 1, type: "session.tool.completed", message: "关键词 tool", at: "2026-01-01T00:00:01Z" },
    { seq: 3, taskId: "task", workNodeId: "code", attempt: 1, type: "session.assistant_message", message: "beta 关键词", at: "2026-01-01T00:00:02Z" },
  ];
  const props = { stage, activeStages: [], events, connected: true, followsActiveStage: true, sending: false, onSelectStage: vi.fn(), onFollowActive: vi.fn(), onLoadEventContent: vi.fn(), onSend: vi.fn() };
  const view = render(<SessionTimeline {...props} />);
  fireEvent.click(screen.getByRole("button", { name: "搜索消息" }));
  const input = screen.getByRole("textbox", { name: "搜索消息" });
  fireEvent.change(input, { target: { value: " 关键词 " } });
  expect(document.activeElement).toBe(input);
  fireEvent.keyDown(input, { key: "Enter", isComposing: true });
  expect(view.container.querySelector('[data-search-current="true"]')).toBeNull();
  fireEvent.keyDown(input, { key: "Enter" });
  expect(view.container.querySelector('[data-search-current="true"]')?.textContent).toContain("Alpha");
  expect(screen.getByText("1/2")).toBeTruthy();
  fireEvent.keyDown(input, { key: "Enter", shiftKey: true });
  expect(view.container.querySelector('[data-search-current="true"]')?.textContent).toContain("beta");
  view.rerender(<SessionTimeline {...props} stage={{ ...stage, attempt: 2 }} />);
  expect(screen.queryByRole("textbox", { name: "搜索消息" })).toBeNull();
});

it("搜索历史后新事件不抢位置，回到最新后恢复跟随", () => {
  virtualizerProbe.enabled = true;
  const spy = virtualizerProbe.scroll; spy.mockClear();
  const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
  const events: TaskEvent[] = [{ seq: 1, taskId: "task", workNodeId: "code", type: "session.user_message", message: "历史", at: "2026-01-01T00:00:00Z" }];
  const props = { stage, activeStages: [], events, connected: true, followsActiveStage: true, sending: false, onSelectStage: vi.fn(), onFollowActive: vi.fn(), onLoadEventContent: vi.fn(), onSend: vi.fn() };
  const view = render(<SessionTimeline {...props} />);
  fireEvent.click(screen.getByRole("button", { name: "搜索消息" }));
  const input = screen.getByRole("textbox", { name: "搜索消息" });
  fireEvent.change(input, { target: { value: "历史" } });
  fireEvent.keyDown(input, { key: "Enter" });
  spy.mockClear();
  const next = [...events, { seq: 2, taskId: "task", workNodeId: "code", type: "session.assistant_message", message: "新消息", at: "2026-01-01T00:00:01Z" }];
  view.rerender(<SessionTimeline {...props} events={next} />);
  expect(spy).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "回到最新消息" }));
  expect(spy).toHaveBeenCalledWith(1, { align: "end" });
  virtualizerProbe.enabled = false;
});


it("保留有 turn 边界的正文和工具顺序，并隔离无边界活动", () => {
  const event = (seq: number, type: string): TaskEvent => ({ seq, type, taskId: "task", sessionId: "s", attempt: 1, at: "2026-01-01T00:00:00Z" });
  const groups = buildExecutionDetailGroups([
    { kind: "activity", events: [event(1, "session.tool.completed")] },
    { kind: "activity", events: [event(2, "session.turn.started")] },
    { kind: "event", events: [event(3, "session.assistant_message")] },
    { kind: "activity", events: [event(4, "session.tool.completed"), event(5, "session.turn.completed")] },
  ]);
  expect(groups.map(group => group.events.map(item => item.seq))).toEqual([[1], [2, 3, 4, 5]]);
  expect(groups.map(group => group.isTurn)).toEqual([false, true]);
});


it("真实 turn 详情保留正文与工具顺序、分页及聊天草稿", async () => {
  const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
  const base = { taskId: "task", workNodeId: "code", sessionId: "s", attempt: 1, at: "2026-01-01T00:00:00Z" };
  const events: TaskEvent[] = [
    { ...base, seq: 1, type: "session.turn.started" },
    { ...base, seq: 2, type: "session.assistant_message", message: "正文先于工具" },
    { ...base, seq: 3, type: "session.tool.completed", toolCallId: "call", summary: "执行工具", content: { id: "a".repeat(64), size: 20, sha256: "a".repeat(64), previewBytes: 7 } },
    { ...base, seq: 4, type: "session.turn.completed" },
  ];
  const load = vi.fn().mockResolvedValue({ id: "a".repeat(64), offset: 0, data: "分页正文", nextOffset: 20, size: 20, done: true });
  render(<SessionTimeline stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={load} onSend={vi.fn()} />);
  const draft = screen.getByRole("textbox", { name: "发送 Agent Session 消息" }) as HTMLTextAreaElement;
  fireEvent.change(draft, { target: { value: "未发送草稿" } });
  fireEvent.click(screen.getAllByRole("button", { name: "执行详情" })[0]!);
  const panel = screen.getByRole("complementary", { name: "执行详情" });
  const message = await within(panel).findByText("正文先于工具");
  const tool = within(panel).getByText("执行工具");
  expect(message.compareDocumentPosition(tool) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  fireEvent.click(within(panel).getByRole("button", { name: /执行工具/ }));
  fireEvent.click(within(panel).getByRole("button", { name: "读取首段正文" }));
  expect(await within(panel).findByText("分页正文")).toBeTruthy();
  expect(load).toHaveBeenCalledWith("a".repeat(64), 0);
  fireEvent.click(within(panel).getByRole("button", { name: "关闭执行详情" }));
  expect(draft.value).toBe("未发送草稿");
});

it("搜索栏默认收起，展开后隐藏触发按钮并支持按钮切换匹配项与焦点回退", () => {
  const stage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
  const events: TaskEvent[] = [
    { seq: 1, taskId: "task", workNodeId: "code", attempt: 1, type: "session.user_message", message: "Alpha 关键词", at: "2026-01-01T00:00:00Z" },
    { seq: 2, taskId: "task", workNodeId: "code", attempt: 1, type: "session.assistant_message", message: "beta 关键词", at: "2026-01-01T00:00:01Z" },
  ];
  const view = render(
    <SessionTimeline
      stage={stage}
      activeStages={[]}
      events={events}
      connected
      followsActiveStage
      sending={false}
      onSelectStage={vi.fn()}
      onFollowActive={vi.fn()}
      onLoadEventContent={vi.fn()}
      onSend={vi.fn()}
    />,
  );
  expect(screen.queryByRole("textbox", { name: "搜索消息" })).toBeNull();
  const trigger = screen.getByRole("button", { name: "搜索消息" });
  fireEvent.click(trigger);

  expect(screen.queryByRole("button", { name: "搜索消息" })).toBeNull();
  const input = screen.getByRole("textbox", { name: "搜索消息" });
  expect(document.activeElement).toBe(input);

  fireEvent.change(input, { target: { value: "关键词" } });
  fireEvent.click(screen.getByRole("button", { name: "下一条结果" }));
  expect(screen.getByText("1/2")).toBeTruthy();
  expect(view.container.querySelector('[data-search-current="true"]')?.textContent).toContain("Alpha");

  fireEvent.click(screen.getByRole("button", { name: "下一条结果" }));
  expect(screen.getByText("2/2")).toBeTruthy();
  expect(view.container.querySelector('[data-search-current="true"]')?.textContent).toContain("beta");

  fireEvent.click(screen.getByRole("button", { name: "上一条结果" }));
  expect(screen.getByText("1/2")).toBeTruthy();
  expect(view.container.querySelector('[data-search-current="true"]')?.textContent).toContain("Alpha");

  fireEvent.click(screen.getByRole("button", { name: "关闭搜索" }));
  expect(screen.queryByRole("textbox", { name: "搜索消息" })).toBeNull();
  const reopenedTrigger = screen.getByRole("button", { name: "搜索消息" });
  expect(document.activeElement).toBe(reopenedTrigger);
});

it("仅在存在其他运行中节点时才在节点栏展示跟随当前运行按钮", () => {
  const stage: StageSnapshot = { id: "understand", title: "理解需求", status: "completed", attempt: 1 };
  const activeStage: StageSnapshot = { id: "code", title: "实现代码", status: "running", attempt: 1 };
  const onFollowActive = vi.fn();
  const baseProps = {
    stage,
    events: [],
    connected: false,
    followsActiveStage: false,
    sending: false,
    onSelectStage: vi.fn(),
    onFollowActive,
    onLoadEventContent: vi.fn(),
    onSend: vi.fn(),
  };

  const view = render(<SessionTimeline {...baseProps} activeStages={[]} />);
  expect(document.querySelector(".session-follow-strip")).toBeNull();
  expect(screen.queryByRole("button", { name: "跟随当前运行" })).toBeNull();

  view.rerender(<SessionTimeline {...baseProps} stage={activeStage} activeStages={[activeStage]} />);
  expect(screen.queryByRole("button", { name: "跟随当前运行" })).toBeNull();

  view.rerender(<SessionTimeline {...baseProps} stage={stage} activeStages={[activeStage]} />);
  const followButton = screen.getByRole("button", { name: "跟随当前运行" });
  expect(followButton.closest('[data-slot="session-node-header"]')).toBeTruthy();
  fireEvent.click(followButton);
  expect(onFollowActive).toHaveBeenCalledTimes(1);
});

it("Task stage 运行中在工具间隙展示思考中，工具运行中或等待输入/终态时不重复展示", () => {
  const runningStage: StageSnapshot = { id: "code", title: "实现", status: "running", attempt: 1 };
  const base = { taskId: "task", workNodeId: "code", sessionId: "s", attempt: 1, at: "2026-01-01T00:00:00Z" };
  const completedTool: TaskEvent = { ...base, seq: 1, type: "session.tool.completed", toolCallId: "call-1", summary: "读取代码" };
  const baseProps = {
    activeStages: [runningStage],
    connected: true,
    followsActiveStage: true,
    sending: false,
    onSelectStage: vi.fn(),
    onFollowActive: vi.fn(),
    onLoadEventContent: vi.fn(),
    onSend: vi.fn(),
  };

  const view = render(<SessionTimeline {...baseProps} stage={runningStage} events={[completedTool]} />);
  expect(screen.getByRole("status").textContent).toBe("正在思考…");

  // 工具运行中 -> ExecutionDetailSummary 显示“执行中”且不重复展示思考中
  const runningTool: TaskEvent = { ...base, seq: 2, type: "session.tool.started", toolCallId: "call-2", summary: "运行测试" };
  view.rerender(<SessionTimeline {...baseProps} stage={runningStage} events={[completedTool, runningTool]} />);
  expect(screen.getByText("执行中")).toBeTruthy();
  expect(screen.queryByText("正在思考…")).toBeNull();

  // awaitingInput 时不展示思考中
  view.rerender(<SessionTimeline {...baseProps} stage={runningStage} events={[completedTool]} awaitingInput />);
  expect(screen.queryByText("正在思考…")).toBeNull();

  // 终态时不展示思考中
  view.rerender(<SessionTimeline {...baseProps} stage={{ ...runningStage, status: "completed" }} events={[completedTool]} />);
  expect(screen.queryByText("正在思考…")).toBeNull();
});

it("Task SessionTimeline 支持对历史用户指令进行编辑并重发", async () => {
  const user = userEvent.setup();
  const stage: StageSnapshot = { id: "code", title: "实现", status: "completed", attempt: 1 };
  const onSend = vi.fn().mockResolvedValue(undefined);
  const onResume = vi.fn().mockResolvedValue(undefined);
  const events: TaskEvent[] = [
    { seq: 1, taskId: "task-1", workNodeId: "code", sessionId: "s-1", attempt: 1, type: "session.started", at: "2026-01-01T00:00:00Z" },
    { seq: 2, taskId: "task-1", workNodeId: "code", sessionId: "s-1", attempt: 1, type: "session.user_message", message: "旧任务指令", at: "2026-01-01T00:00:01Z" },
  ];

  render(
    <SessionTimeline
      stage={stage}
      activeStages={[]}
      events={events}
      connected={false}
      runtimeAvailable
      followsActiveStage
      sending={false}
      onSelectStage={vi.fn()}
      onFollowActive={vi.fn()}
      onLoadEventContent={vi.fn()}
      onSend={onSend}
      onResume={onResume}
    />,
  );

  await user.click(screen.getByRole("button", { name: "重新编辑并追加发送" }));
  const editor = screen.getByRole("textbox", { name: "重新编辑并追加发送" });
  expect((editor as HTMLTextAreaElement).value).toBe("旧任务指令");
  await user.clear(editor);
  await user.type(editor, "修正后的任务指令");
  await user.click(screen.getByRole("button", { name: "追加发送" }));

  expect(onSend).toHaveBeenCalledWith("修正后的任务指令", false);
  expect(onResume).not.toHaveBeenCalled();
});

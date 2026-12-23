// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { AgentToolActivity, toolCardLoader } from "./agent-tool-activity";
import { projectAssistantToolActivities } from "./assistant-tool-activity";
import { AgentACPTimeline } from "./agent-acp-timeline";

beforeAll(async () => { await toolCardLoader.load(); });
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("共享工具执行行", () => {
  it("键盘原位展开，详情隔离 ID，流式更新不丢失展开状态，复制实际输出", async () => {
    const user = userEvent.setup();
    const copy = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    const { rerender } = render(<AgentToolActivity title="运行 git status" toolName="Shell" callId="call-1" status="running" output="first" />);
    expect(screen.queryByText("调用 ID：call-1")).toBeNull();
    await user.tab();
    await user.keyboard("{Enter}");
    expect(screen.getByText("调用 ID：call-1")).toBeTruthy();
    rerender(<AgentToolActivity title="运行 git status" toolName="Shell" callId="call-1" status="completed" output="second" durationMs={1234} />);
    expect(screen.getByRole("button", { name: "运行 git status · 已完成" }).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("second")).toBeTruthy();
    expect(screen.getByText("1.2s")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "复制输出" }));
    expect(copy).toHaveBeenCalledWith("second");
    await user.click(screen.getByRole("button", { name: "运行 git status · 已完成" }));
    expect(screen.queryByText("second")).toBeNull();
  });
  it("登记工具保留唯一原始详情与等待/取消状态，不重复呈现摘要", () => {
    const { rerender, container } = render(<AgentToolActivity title="资源查询" toolName="assistant_page_resource" callId="resource-1" status="pending" input='{"kind":"project"}' output='{"outcome":"found"}' />);
    fireEvent.click(screen.getByRole("button", { name: "资源查询 · 等待执行" }));
    expect(container.querySelectorAll('[data-testid="tool-card"]')).toHaveLength(1);
    expect(screen.getAllByText('{"outcome":"found"}')).toHaveLength(1);
    expect(screen.getAllByText("调用 ID：resource-1")).toHaveLength(1);
    rerender(<AgentToolActivity title="资源查询" toolName="assistant_page_resource" callId="resource-1" status="cancelled" output="raw text" />);
    expect(screen.getByRole("button", { name: "资源查询 · 已取消" }).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getAllByText("raw text")).toHaveLength(1);
  });
  it("未知状态不伪造成功，失败默认可见并可检查，长输出限定内部滚动", () => {
    const { rerender, container } = render(<AgentToolActivity title="外部工具" status="future_state" />);
    expect(screen.getByRole("button", { name: "外部工具 · 状态未知" })).toBeTruthy();
    rerender(<AgentToolActivity title="外部工具" status="failed" output={'x'.repeat(2000)} />);
    const failedButton = screen.getByRole("button", { name: "外部工具 · 执行失败" });
    expect(failedButton.getAttribute("aria-expanded")).toBe("true");
    expect(container.querySelector('pre')?.className).toContain("overflow-auto");
    expect(screen.queryByText("已完成")).toBeNull();
    fireEvent.click(failedButton);
    expect(failedButton.getAttribute("aria-expanded")).toBe("false");
  });
  it("ACP 正文与工具保持原始顺序，完成帧仍能展开此前输出", async () => {
    const events = [
      { kind: "tool", toolId: "shell-1", title: "运行测试", status: "running", data: { kind: "Shell", content: "passed" } },
      { kind: "tool", toolId: "shell-1", status: "completed" },
    ].map((data, cursor) => ({ cursor, sequence: cursor, turnId: "t", type: "agent.acp" as const, occurredAt: "2026-09-13T00:00:00Z", data }));
    render(<AgentACPTimeline events={events} turns={[]} onPermission={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: "运行测试 · 已完成" }));
    expect(screen.getByText("passed")).toBeTruthy();
    expect(screen.getByText("passed").closest(".t-card")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "运行测试 · 已完成" })).toHaveLength(1);
  });

  it("ACP 失败详情保留输入和最终错误，状态更新后仍可分别复制", async () => {
    const user = userEvent.setup();
    const copy = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    const frames = [
      { kind: "tool", toolId: "read-1", title: "read", status: "in_progress", data: { kind: "read", input: '{"path":"missing.go"}' } },
      { kind: "tool", toolId: "read-1", status: "failed", data: { kind: "read", input: '{"path":"missing.go"}', content: "ENOENT: no such file or directory", truncated: true } },
      { kind: "tool", toolId: "read-1", status: "failed" },
    ];
    render(<AgentACPTimeline events={toolEvents(frames)} turns={[]} onPermission={() => {}} />);
    expect(screen.getByRole("button", { name: "read · 执行失败" }).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("region", { name: "输入" }).textContent).toContain('"path":"missing.go"');
    expect(screen.getByText("ENOENT: no such file or directory")).toBeTruthy();
    expect(screen.queryByText("此调用未提供执行详情。")).toBeNull();
    expect(screen.getByText("当前为输出预览，内容已截断。")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "复制输入" }));
    expect(copy).toHaveBeenLastCalledWith('{"path":"missing.go"}');
    await user.click(screen.getByRole("button", { name: "复制输出" }));
    expect(copy).toHaveBeenLastCalledWith("ENOENT: no such file or directory");
  });
});

 it("Assistant 终态后缺少工具完成回执时保留未知，不继续显示运行或伪造成功", () => {
   const base = { cursor: 1, sequence: 1, turnId: "t", occurredAt: "2026-09-13T00:00:00Z" };
   expect(projectAssistantToolActivities([
     { ...base, type: "tool.activity", data: { callId: "call", toolName: "query", status: "running" } },
     { ...base, cursor: 2, sequence: 2, type: "turn.succeeded", data: {} },
   ], "t")).toEqual([{ callId: "call", toolName: "query", status: "unknown" }]);
 });

const toolEvents = (frames: Record<string, unknown>[]) => frames.map((data, cursor) => ({ cursor, sequence: cursor, turnId: "group-turn", type: "agent.acp" as const, occurredAt: "2026-09-16T00:00:00Z", data }));

it("连续工具先展开列表再展开子项，更新及父层开合保留子项状态", async () => {
  const user = userEvent.setup();
  const frames = [
    { kind: "tool", toolId: "a", title: "读取 A", status: "completed", data: { content: "A 的输出" } },
    { kind: "tool", toolId: "b", title: "读取 B", status: "running", data: { content: "B 的输出" } },
  ];
  const { rerender } = render(<AgentACPTimeline events={toolEvents(frames)} turns={[]} onPermission={() => {}} />);
  const group = screen.getByRole("button", { name: "2 项工具执行 · 1 执行中 · 1 已完成" });
  expect(group.getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByRole("button", { name: "读取 A · 已完成" })).toBeNull();
  await user.tab();
  await user.keyboard("{Enter}");
  expect(group.getAttribute("aria-expanded")).toBe("true");
  expect(screen.queryByText("A 的输出")).toBeNull();
  await user.tab();
  await user.keyboard(" ");
  expect(screen.getByText("A 的输出")).toBeTruthy();
  expect(screen.queryByText("B 的输出")).toBeNull();
  rerender(<AgentACPTimeline events={toolEvents([...frames, { kind: "tool", toolId: "b", status: "failed" }, { kind: "tool", toolId: "c", title: "读取 C", status: "future" }])} turns={[]} onPermission={() => {}} />);
  const updated = screen.getByRole("button", { name: "3 项工具执行 · 1 执行失败 · 1 状态未知 · 1 已完成" });
  expect(updated.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("A 的输出")).toBeTruthy();
  await user.click(updated);
  expect(screen.queryByRole("button", { name: "读取 A · 已完成" })).toBeNull();
  await user.click(updated);
  expect(screen.getByRole("button", { name: "读取 A · 已完成" }).getAttribute("aria-expanded")).toBe("true");
});

it("分组不跨越正文、提问、权限或轮次，单条保持直接展开", async () => {
  // 先加载真实正文渲染器，避免冷转译耗时占用正文可见性断言的等待预算。
  await import("./chat-markdown");
  const events = toolEvents([
    { kind: "tool", toolId: "a", title: "读取 A" },
    { kind: "message", text: "中间说明" },
    { kind: "tool", toolId: "b", title: "读取 B" },
    { kind: "permission", permission: { id: "p", title: "确认执行", options: [{ id: "yes", name: "允许", kind: "allow_once" }] } },
    { kind: "tool", toolId: "c", title: "读取 C" },
    { kind: "tool", toolId: "d", title: "读取 D" },
  ]);
  events.splice(5, 0, { ...events[0]!, cursor: 4.1, type: "question.updated" as typeof events[number]["type"], data: { id: "q", revision: 1, state: "pending" } });
  events.push({ ...events[0]!, cursor: 7, turnId: "next-turn", data: { kind: "tool", toolId: "e", title: "下一轮" } });
  render(<AgentACPTimeline events={events} turns={[]} onPermission={() => {}} questions={[{ id: "q", turnId: "group-turn", createdAt: "2026-09-16T00:00:00Z" }]} renderQuestion={() => <p>待回答问题</p>} />);
  expect(screen.queryByRole("button", { name: /项工具执行/ })).toBeNull();
  expect(screen.getAllByRole("button", { name: /状态未知/ })).toHaveLength(5);
  expect(await screen.findByText("中间说明")).toBeTruthy();
  expect(screen.getByText("待回答问题")).toBeTruthy();
  expect(screen.getByRole("button", { name: "允许" })).toBeTruthy();
});

it("单个执行扩展为分组后，全部结束自动收起；手动重开保留输出且不被刷新打断", async () => {
  const user = userEvent.setup();
  const frames: Record<string, unknown>[] = [{ kind: "tool", toolId: "a", title: "读取 A", status: "running", data: { content: "A 的输出" } }];
  const timeline = () => <AgentACPTimeline events={toolEvents(frames)} turns={[]} onPermission={() => {}} />;
  const { rerender } = render(timeline());
  await user.click(screen.getByRole("button", { name: "读取 A · 执行中" }));
  frames.push({ kind: "tool", toolId: "a", status: "completed" }, { kind: "tool", toolId: "b", title: "读取 B", status: "running" });
  rerender(timeline());
  const group = screen.getByRole("button", { name: /2 项工具执行/ });
  expect(group.getAttribute("aria-expanded")).toBe("true");
  frames.push({ kind: "tool", toolId: "b", status: "completed" });
  rerender(timeline());
  expect(group.getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByRole("button", { name: "读取 A · 已完成" })).toBeNull();
  await user.click(group);
  expect(screen.getByRole("button", { name: "读取 A · 已完成" }).getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("A 的输出")).toBeTruthy();
  frames.push({ kind: "completed" });
  rerender(timeline());
  expect(group.getAttribute("aria-expanded")).toBe("true");
  frames.push({ kind: "tool", toolId: "c", title: "读取 C", status: "running" });
  rerender(timeline());
  expect(group.getAttribute("aria-expanded")).toBe("true");
  frames.push({ kind: "tool", toolId: "c", status: "failed" });
  rerender(timeline());
  expect(group.getAttribute("aria-expanded")).toBe("true");
});

it.each(["completed", "succeeded", "canceled", "cancelled"])("最后一个工具进入 %s 后收起，保留汇总状态", async status => {
  const user = userEvent.setup();
  const frames = [{ kind: "tool", toolId: "a", title: "读取 A", status: "completed" }, { kind: "tool", toolId: "b", title: "执行 B", status: "running" }];
  const { rerender } = render(<AgentACPTimeline events={toolEvents(frames)} turns={[]} onPermission={() => {}} />);
  const group = screen.getByRole("button", { name: /2 项工具执行/ });
  await user.click(group);
  rerender(<AgentACPTimeline events={toolEvents([...frames, { kind: "tool", toolId: "b", status }])} turns={[]} onPermission={() => {}} />);
  expect(group.getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByRole("button", { name: /^执行 B ·/ })).toBeNull();
  expect(group.textContent).toContain("已完成");
});

it.each(["failed", "error"])("工具进入 %s 终态时保持展开以直接展示失败明细", async status => {
  const user = userEvent.setup();
  const frames = [{ kind: "tool", toolId: "a", title: "读取 A", status: "completed" }, { kind: "tool", toolId: "b", title: "调用 MCP", status: "running", data: { content: "connection refused" } }];
  const { rerender } = render(<AgentACPTimeline events={toolEvents(frames)} turns={[]} onPermission={() => {}} />);
  const group = screen.getByRole("button", { name: /2 项工具执行/ });
  await user.click(group);
  rerender(<AgentACPTimeline events={toolEvents([...frames, { kind: "tool", toolId: "b", status }])} turns={[]} onPermission={() => {}} />);
  expect(group.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByRole("button", { name: "调用 MCP · 执行失败" })).toBeTruthy();
});

it("已完成的历史分组默认折叠，重复投影不打断手动展开", async () => {
  const user = userEvent.setup();
  const frames = [{ kind: "tool", toolId: "a", title: "A", status: "completed" }, { kind: "tool", toolId: "b", title: "B", status: "completed" }];
  const timeline = () => <AgentACPTimeline events={toolEvents(frames)} turns={[]} onPermission={() => {}} />;
  const { rerender } = render(timeline());
  const group = screen.getByRole("button", { name: "2 项工具执行 · 2 已完成" });
  expect(group.getAttribute("aria-expanded")).toBe("false");
  await user.click(group);
  rerender(timeline());
  expect(group.getAttribute("aria-expanded")).toBe("true");
});

it("折叠态不加载 tool-cards 模块，首次展开按需加载且立即可见工具输出", async () => {
  const realModule = await import("./assistant-ui/tool-cards");
  let resolveLoad!: (value: {
    DEFAULT_TOOL_CARD_REGISTRY: typeof realModule.DEFAULT_TOOL_CARD_REGISTRY;
    resolveToolCard: typeof realModule.resolveToolCard;
  }) => void;
  vi.spyOn(toolCardLoader, "ready").mockReturnValue(undefined);
  const loadSpy = vi.spyOn(toolCardLoader, "load").mockImplementation(
    () => new Promise((resolve) => { resolveLoad = resolve; }),
  );
  const user = userEvent.setup();
  render(<AgentToolActivity title="读取配置" toolName="Shell" callId="lazy-1" status="completed" output="lazy output" />);
  expect(loadSpy).not.toHaveBeenCalled();

  await user.click(screen.getByRole("button", { name: "读取配置 · 已完成" }));
  expect(loadSpy).toHaveBeenCalledTimes(1);
  expect(screen.getByText("lazy output")).toBeTruthy();

  resolveLoad({
    DEFAULT_TOOL_CARD_REGISTRY: realModule.DEFAULT_TOOL_CARD_REGISTRY,
    resolveToolCard: realModule.resolveToolCard,
  });
  expect(await screen.findByText("lazy output")).toBeTruthy();
  expect(screen.getByText("lazy output").closest(".t-card")).toBeTruthy();
});

it("初始渲染即为失败状态的单个工具卡片默认展开报错详情且允许手动收起", async () => {
  const user = userEvent.setup();
  const { rerender } = render(<AgentToolActivity title="MCP 未生效：Notion" toolName="mcp" callId="warn-1" status="failed" output="服务地址未通过安全策略校验" />);
  const trigger = screen.getByRole("button", { name: "MCP 未生效：Notion · 执行失败" });
  expect(trigger.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("服务地址未通过安全策略校验")).toBeTruthy();

  await user.click(trigger);
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
  rerender(<AgentToolActivity title="MCP 未生效：Notion" toolName="mcp" callId="warn-1" status="failed" output="服务地址未通过安全策略校验" />);
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
});

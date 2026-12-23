import { listPersonalMemoryRecalls } from "../../lib/http-api";
// @vitest-environment jsdom
import { createElement, type ComponentType } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { EmployeeRecallPanel } from "./employee-recall-panel";
import { listEmployeeRecalls, type EmployeeRecallEvent } from "../../lib/employee-recalls";
import type { ColleagueScope } from "../../store/colleague-store";

vi.mock("../../lib/employee-recalls", () => ({ listEmployeeRecalls: vi.fn() }));
vi.mock("../../lib/http-api", async importOriginal => ({ ...await importOriginal<typeof import("../../lib/http-api")>(), listPersonalMemoryRecalls: vi.fn() }));
// 只替换画布测量边界，Panel、真实节点、Radix 选择器/弹窗与来源内容全部保留。
vi.mock("@xyflow/react", async importOriginal => ({
  ...await importOriginal<typeof import("@xyflow/react")>(), Handle: () => null,
  ReactFlow: ({ nodes, nodeTypes }: {
    nodes: Array<{ id: string; data: Record<string, unknown> }>;
    nodeTypes: Record<string, ComponentType<{ data: Record<string, unknown> }>>;
  }) => createElement("div", null, nodes.map(node => createElement(nodeTypes.recall, { key: node.id, data: node.data }))),
}));

const scope = { ownerId: "alice", workspaceId: "ws1" };
const recalled: EmployeeRecallEvent = {
  id: "event1", employeeId: "root1", workspaceId: "ws1", conversationId: "conversation1", turnId: "turn1",
  query: "检查历史召回", createdAt: "2026-10-18T00:00:00Z", memoryStatus: "recorded", experienceStatus: "recorded",
  selected: [
    { kind: "memory", id: "memory1", revision: 2, title: "中文交付", content: "旧版中文要求" },
    { kind: "experience", id: "experience1", revision: 3, title: "发布前验证", content: "先确认回滚路径", reason: "explicit_method", sourceState: "available", verification: { state: "validated", validationWorkIds: ["work1"] }, sources: [
      { id: "evidence1", role: "validation", workId: "work1", outcome: "failure", testsExecuted: false, source: { workspaceId: "ws1", taskId: "task1" } },
    ] },
  ],
};
function LocationProbe() {
  const location = useLocation();
  const navigate = useNavigate();
  return <><output aria-label="URL">{location.pathname}{location.search}</output><button onClick={() => navigate(-1)}>返回测试页面</button></>;
}
function surface(client: QueryClient, currentScope: ColleagueScope = scope, employeeId = "root1", url = "/?tab=recalls&other=keep") {
  return <QueryClientProvider client={client}><MemoryRouter initialEntries={[url]}><LocationProbe /><Routes>
    <Route path="/" element={<EmployeeRecallPanel scope={currentScope} employeeId={employeeId} />} />
    <Route path="/w/:workspace/tasks/:task" element={<p>工作页面</p>} />
  </Routes></MemoryRouter></QueryClientProvider>;
}
function setup(url?: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const rendered = render(surface(client, scope, "root1", url));
  return { client, rendered, user: userEvent.setup() };
}

beforeEach(() => {
  vi.mocked(listEmployeeRecalls).mockResolvedValue({ items: [recalled], hasMore: false });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.clearAllMocks(); });

describe("正式员工召回面板", () => {
  it("从可继续的空过滤页翻页，真实来源弹窗返回后恢复该页与选择且保留其他URL参数", async () => {
    vi.mocked(listEmployeeRecalls).mockImplementation(async input => input.cursor ? { items: [recalled], hasMore: false } : { items: [], hasMore: true, nextCursor: "cursor2" });
    const { user } = setup();
    await screen.findByText("本页没有可读取的记录，可继续读取下一页。");
    expect(vi.mocked(listEmployeeRecalls).mock.calls[0][0]).toEqual({ workspaceId: "ws1", employeeId: "root1", cursor: undefined, size: 10 });
    await user.click(screen.getByRole("button", { name: "下一页记录" }));
    await screen.findByRole("button", { name: "查看历史经验：发布前验证" });
    expect(screen.getByLabelText("URL").textContent).toContain("recallCursor=cursor2");
    await waitFor(() => expect(screen.getByLabelText("URL").textContent).toContain("recallId=event1"));
    expect(screen.getByLabelText("URL").textContent).toContain("other=keep");
    await user.click(screen.getByRole("button", { name: "查看历史经验：发布前验证" }));
    const dialog = await screen.findByRole("dialog", { name: "历史经验快照" });
    expect(within(dialog).getByText("先确认回滚路径")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "来源与验证 · 1 条证据" }));
    expect(within(dialog).getByText("执行失败")).toBeTruthy();
    expect(within(dialog).getByText("记录未执行测试")).toBeTruthy();
    await user.click(within(dialog).getByRole("link", { name: "查看原工作" }));
    await screen.findByText("工作页面");
    await user.click(screen.getByRole("button", { name: "返回测试页面" }));
    await screen.findByRole("button", { name: "查看历史经验：发布前验证" });
    expect(screen.getByLabelText("URL").textContent).toContain("recallCursor=cursor2");
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(screen.getByRole("button", { name: new RegExp(recalled.query), expanded: true })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "上一页记录" }));
    await screen.findByText("本页没有可读取的记录，可继续读取下一页。");
    expect(screen.getByLabelText("URL").textContent).not.toContain("recallCursor");
  });

  it("用事件列表切换并收起召回记录，保留深链，并由键盘打开节点历史弹窗", async () => {
    const second = { ...recalled, id: "event2", query: "第二次协作" };
    vi.mocked(listEmployeeRecalls).mockResolvedValue({ items: [recalled, second], hasMore: false });
    const { user } = setup("/?tab=recalls&recallId=event2&other=keep");
    const secondTrigger = await screen.findByRole("button", { name: /第二次协作/, expanded: true });
    expect(secondTrigger).toBeTruthy();
    expect(screen.queryByRole("combobox")).toBeNull();
    const firstTrigger = screen.getByRole("button", { name: new RegExp(recalled.query), expanded: false });
    await user.click(firstTrigger);
    await waitFor(() => expect(screen.getByLabelText("URL").textContent).toContain("recallId=event1"));
    expect(screen.getByLabelText("URL").textContent).toContain("other=keep");
    expect(screen.getByRole("button", { name: new RegExp(recalled.query), expanded: true })).toBeTruthy();
    expect(screen.getByRole("button", { name: /第二次协作/, expanded: false })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: new RegExp(recalled.query), expanded: true }));
    await waitFor(() => expect(screen.getByRole("button", { name: new RegExp(recalled.query), expanded: false })).toBeTruthy());
    expect(screen.queryByRole("button", { name: "查看历史记忆：中文交付" })).toBeNull();
    expect(screen.getByLabelText("URL").textContent).not.toContain("recallId=");
    await user.click(screen.getByRole("button", { name: new RegExp(recalled.query), expanded: false }));
    const memory = await screen.findByRole("button", { name: "查看历史记忆：中文交付" });
    memory.focus();
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("dialog", { name: "历史记忆快照" })).toBeTruthy();
    expect(screen.getByText("旧版中文要求")).toBeTruthy();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(memory);
  });

  it("显式显示未记录与暂停说明，不把缺失记录说成零召回", async () => {
    vi.mocked(listEmployeeRecalls).mockResolvedValue({ items: [{ ...recalled, selected: [], memoryStatus: "paused", experienceStatus: "not_recorded" }], hasMore: false });
    setup();
    await screen.findByText("该轮个人记忆已暂停。");
    expect(screen.getByText("该轮经验快照未记录，不能视为零召回。")).toBeTruthy();
    expect(screen.getByText("本次没有已记录的选中项")).toBeTruthy();
    expect(screen.queryByText("此次没有选中记忆或经验")).toBeNull();
    expect(
      screen.getByText(
        "这些内容已作为参考资料加入本次执行输入；是否实际采纳以工作结果和验证记录为准。",
      ),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: /查看历史经验/ })).toBeNull();
  });

  it("受限经验仅呈现占位与原因，缺失个人快照有独立提示", async () => {
    const experience = recalled.selected[1];
    if (experience.kind !== "experience") throw new Error("fixture");
    vi.mocked(listEmployeeRecalls).mockResolvedValue({ items: [{ ...recalled, memoryStatus: "not_recorded", experienceStatus: "unavailable", selected: [{ ...experience, sourceState: "unavailable", title: "隐藏标题", content: "隐藏正文" }] }], hasMore: false });
    const { user } = setup();
    await screen.findByText("该轮个人记忆快照未记录或已不可读取。");
    expect(screen.getByText("部分经验来源当前不可读取，图中保留受限占位。")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "受限经验: 查看受限原因" }));
    const dialog = await screen.findByRole("dialog", { name: "历史经验快照" });
    expect(within(dialog).getByText("来源已删除或当前无权读取，历史正文与来源详情已隐藏。")).toBeTruthy();
    expect(screen.queryByText("隐藏标题")).toBeNull();
    expect(screen.queryByText("隐藏正文")).toBeNull();
  });

  it("加载与读取失败分开，重试仍访问真实Panel查询边界", async () => {
    let rejectRequest: (error: Error) => void = () => {};
    vi.mocked(listEmployeeRecalls).mockImplementationOnce(() => new Promise((_, reject) => { rejectRequest = reject; }));
    const { user } = setup();
    expect(screen.getByText("正在读取召回记录…")).toBeTruthy();
    await act(async () => rejectRequest(new Error("unavailable")));
    await screen.findByRole("alert");
    expect(screen.queryByText("还没有可读取的召回记录")).toBeNull();
    await user.click(screen.getByRole("button", { name: "重试读取" }));
    await screen.findByRole("button", { name: "查看历史记忆：中文交付" });
    expect(listEmployeeRecalls).toHaveBeenCalledTimes(2);
  });

  it("切换owner/workspace/employee即取消旧请求并移除缓存，旧响应不覆盖新范围", async () => {
    let resolveOld: (page: { items: EmployeeRecallEvent[]; hasMore: boolean }) => void = () => {};
    vi.mocked(listEmployeeRecalls).mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve; }));
    const { client, rendered } = setup();
    const oldSignal = vi.mocked(listEmployeeRecalls).mock.calls[0][1];
    const nextEvent = { ...recalled, employeeId: "other-employee", workspaceId: "ws2", query: "新范围的问题" };
    vi.mocked(listEmployeeRecalls).mockResolvedValue({ items: [nextEvent], hasMore: false });
    rendered.rerender(surface(client, { ownerId: "bob", workspaceId: "ws2" }, "other-employee"));
    await waitFor(() => expect(oldSignal?.aborted).toBe(true));
    await waitFor(() => expect(screen.getByRole("button", { name: /新范围的问题/, expanded: true })).toBeTruthy());
    expect(client.getQueriesData({ queryKey: ["employee-recalls", "alice", "ws1", "root1"] })).toEqual([]);
    expect(vi.mocked(listEmployeeRecalls).mock.calls.at(-1)?.[0]).toMatchObject({ workspaceId: "ws2", employeeId: "other-employee" });
    await act(async () => resolveOld({ items: [recalled], hasMore: false }));
    expect(screen.queryByText(recalled.query)).toBeNull();
    rendered.unmount();
    expect(client.getQueriesData({ queryKey: ["employee-recalls"] })).toEqual([]);
  });

  it("刷新同一事件后详情只读取新授权响应，撤权失败立即隐藏旧图与正文", async () => {
    const { user, client } = setup();
    await user.click(await screen.findByRole("button", { name: "查看历史经验：发布前验证" }));
    expect(await screen.findByText("先确认回滚路径")).toBeTruthy();
    const experience = recalled.selected[1];
    if (experience.kind !== "experience") throw new Error("fixture");
    vi.mocked(listEmployeeRecalls).mockResolvedValue({ items: [{ ...recalled, experienceStatus: "unavailable", selected: [recalled.selected[0], { ...experience, sourceState: "unavailable", content: undefined, sources: [] }] }], hasMore: false });
    await act(async () => { await client.refetchQueries({ queryKey: ["employee-recalls"] }); });
    await screen.findByText("来源已删除或当前无权读取，历史正文与来源详情已隐藏。");
    expect(screen.queryByText("先确认回滚路径")).toBeNull();
    vi.mocked(listEmployeeRecalls).mockRejectedValue(new Error("403 denied"));
    await act(async () => { await client.refetchQueries({ queryKey: ["employee-recalls"] }); });
    await screen.findByRole("alert");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("button", { name: /查看历史记忆/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /查看受限原因/ })).toBeNull();
  });

  it("按执行快照直接展示关系，不提供模拟回放", async () => {
    setup();
    await screen.findByRole("button", { name: "查看历史记忆：中文交付" });
    expect(screen.queryByRole("button", { name: "回放关系" })).toBeNull();
  });

  it("个人全局召回未切入时不挂载请求，切换页签后仅保留单刷新按钮并在切回时清理缓存", async () => {
    const { user, client } = setup();
    await screen.findByRole("button", { name: "查看历史记忆：中文交付" });
    expect(screen.getAllByRole("button", { name: "刷新记录" })).toHaveLength(1);
    expect(listPersonalMemoryRecalls).not.toHaveBeenCalled();
    await user.click(screen.getByRole("tab", { name: "个人全局召回日志（跨工作区）" }));
    await waitFor(() => expect(listPersonalMemoryRecalls).toHaveBeenCalledTimes(1));
    expect(screen.getAllByRole("button", { name: "刷新记录" })).toHaveLength(1);
    expect(screen.getByText("以下为用户级日志；未建立精确关联的记录不归属于某个员工，经验未记录。")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "刷新记录" }));
    await waitFor(() => expect(listPersonalMemoryRecalls).toHaveBeenCalledTimes(2));
    await user.click(screen.getByRole("tab", { name: "工作区协作召回（当前工作区）" }));
    expect(client.getQueriesData({ queryKey: ["root-personal-memory"] })).toEqual([]);
  });

  it("清洗能力协议 URI 并支持超长提问展开与收起", async () => {
    const longText = "请完成以下多步骤检查任务：" + "验证文件读取、多模态附件与带空格和圆括号的 Markdown 链接输出；".repeat(4);
    vi.mocked(listEmployeeRecalls).mockResolvedValue({
      items: [
        { ...recalled, id: "event-cap", query: "[E2E Echo API](fusion-capability://mcp/e2e-r6-openapi-mcp) Reply only OK" },
        { ...recalled, id: "event-long", query: longText },
      ],
      hasMore: false,
    });
    const { user } = setup();
    const capRow = await screen.findByRole("button", { name: /Reply only OK/, expanded: true });
    expect(within(capRow).getByText("MCP · E2E Echo API")).toBeTruthy();
    expect(document.body.textContent).not.toContain("fusion-capability://");
    const longRow = screen.getByRole("button", { name: new RegExp(longText.slice(0, 20)), expanded: false });
    await user.click(longRow);
    const expandBtn = await screen.findByRole("button", { name: "展开完整提问" });
    await user.click(expandBtn);
    expect(screen.getByRole("button", { name: "收起完整提问" })).toBeTruthy();
  });
});

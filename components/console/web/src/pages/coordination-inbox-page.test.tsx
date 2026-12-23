// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { CoordinationInboxPage } from "./coordination-inbox-page";
import { ConsoleStateProvider } from "../components/console-state-provider";
import { WorkCoordinationNavigation } from "../components/work-coordination-navigation";

afterEach(() => { cleanup(); localStorage.clear(); delete window.__FUSION_CONFIG__; vi.unstubAllGlobals(); });
const stamp = "2026-10-27T00:00:00Z";
const approval = { itemId: "approval-version-1", workspaceId: "ws", sourceKind: "task_completion_approval", sourceRef: { resourceId: "task-a", requestId: "approval-a", workNodeId: "final", executionGeneration: 1, artifactDigest: "digest" }, requestVersion: "version-1", viewRevision: "revision-1", title: "验收调研报告", state: "pending", requestedAt: stamp, observedAt: stamp, freshness: "fresh", actions: [{ actionId: "approve", label: "批准", requiresReason: false }, { actionId: "request_changes", label: "要求修改", requiresReason: true }], evidence: { name: "调研报告", path: "report.md", digest: "digest" } };
const question = { id: "question-a", userId: "owner", workspaceId: "ws", conversationId: "conversation-a", turnId: "turn-a", message: "请选择发布窗口", schema: { type: "object", required: ["window"], properties: { window: { type: "string", title: "发布窗口" } } }, state: "pending", waitState: "waiting", deliveryState: "pending", revision: 3, createdAt: stamp };
const native = { id: "skybot-question:question-a", source: "skybot", kind: "question", state: "pending", title: "发布方案需要补充", summary: question.message, createdAt: stamp, sourceStatus: "running", sourceRef: { resourceId: question.id, conversationId: question.conversationId, turnId: question.turnId }, question, followup: { turnId: "turn-a", status: "running", revision: 1 } };
const secondQuestion = { id: "question-b", userId: "owner", workspaceId: "ws", conversationId: "conversation-b", turnId: "turn-b", message: "只分析本周吗？", schema: { type: "object", required: ["range"], properties: { range: { type: "string", title: "统计范围" } } }, state: "pending", waitState: "waiting", deliveryState: "pending", revision: 1, createdAt: stamp };
const skybotSecond = { id: "skybot-question:question-b", source: "skybot", kind: "question", state: "pending", title: "SkyBot 需要选择范围", summary: "只分析本周吗？", createdAt: stamp, sourceStatus: "succeeded", sourceRef: { resourceId: secondQuestion.id, conversationId: secondQuestion.conversationId, turnId: secondQuestion.turnId }, question: secondQuestion, followup: { turnId: "turn-b", status: "succeeded", revision: 1 } };
const permission = { ...native, id: "skybot-permission:42", kind: "authorization", title: "授权运行检查", question: undefined, sourceRef: { ...native.sourceRef, resourceId: "permission-a" }, permission: { id: "permission-a", title: "bash: pnpm test", kind: "execute", toolName: "bash", input: JSON.stringify({ command: "pnpm test", cwd: "/workspace/repo" }), reason: "运行单元测试", options: [{ id: "once", name: "允许本次", kind: "allow_once" }, { id: "deny", name: "拒绝", kind: "reject_once" }] } };
const wait = { id: "run:step", workspaceId: "ws", runId: "run", nodeId: "step", definitionId: "flow", definitionName: "生产巡检", stepName: "确认执行", status: "open", createdAt: stamp, approvers: ["owner"] };
const page = (items: unknown[]) => ({ items, count: null, coverage: "partial", asOf: stamp, sources: [{ source: "skybot", status: "ready", hasMore: false }], missingItemIds: [] });
function mount(path = "/w/ws/inbox", withState = false) {
  const route = <><WorkCoordinationNavigation workspaceId="ws" inbox /><CoordinationInboxPage /></>;
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}><MemoryRouter initialEntries={[path]}><Routes><Route path="/w/:workspaceId/inbox" element={withState ? <ConsoleStateProvider userId="owner" workspaceId="ws">{route}</ConsoleStateProvider> : route} /></Routes></MemoryRouter></QueryClientProvider>);
}
function fixtures(options: { failNative?: boolean; moreAcceptance?: boolean } = {}) {
  let answered = false;
  let accepted = false;
  const fetch = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://fixture");
    const envelope = (data: unknown, extra = {}) => ({ ok: true, status: 200, json: async () => ({ code: "ok", info: "", data, ...extra }) });
    if (url.pathname.endsWith("/auth/me")) return envelope({ userId: "owner", workspaceMemberships: [] });
    if (url.pathname.endsWith("/chat/inbox-list")) {
      if (options.failNative) return { ok: false, status: 503, json: async () => ({ code: "chat.inbox_unavailable", data: null }) };
      const values = [answered ? { ...native, state: "resolved", question: { ...question, state: "answered" } } : native, skybotSecond, permission];
      const ids = url.searchParams.get("itemIds")?.split(",");
      return envelope(page(values.filter(item => ids ? ids.includes(item.id) : item.state === "pending" && (!url.searchParams.has("source") || item.source === url.searchParams.get("source")) && (!url.searchParams.has("kind") || item.kind === url.searchParams.get("kind")))));
    }
    if (url.pathname.endsWith("/chat/question-respond")) { answered = true; return envelope(null); }
    if (url.pathname.endsWith("/chat/send")) return envelope({ conversation: { id: "conversation-b" }, messages: [], turns: [], events: [] });
    if (url.pathname.endsWith("/chat/session-permission")) return envelope(null);
    if (url.pathname.endsWith("/interactions/item-list")) return envelope({ items: accepted ? [] : [{ ...approval, ...(url.searchParams.has("cursor") ? { itemId: "approval-second", title: "第二页验收" } : {}) }], coverage: "partial", count: null, knownCount: 1, asOf: stamp, ...(options.moreAcceptance && !url.searchParams.has("cursor") ? { nextCursor: "page-two" } : {}) });
    if (url.pathname.endsWith("/interactions/item-get")) return envelope({ ...approval, state: accepted ? "resolved" : "pending" });
    if (url.pathname.endsWith("/interactions/action-submit")) { accepted = true; return envelope({ operationId: "operation-a", itemId: approval.itemId, requestVersion: "version-1", actionId: "approve", state: "confirmed", domainOutcome: { decision: "approve" }, acceptedAt: stamp }); }
    if (url.pathname.endsWith("/cowork/wait-list")) return envelope([wait]);
    if (url.pathname.endsWith("/cowork/wait-resolve")) return envelope(null);
    if (url.pathname.endsWith("/cowork/run-get")) return envelope({ id: "run", workspaceId: "ws", definitionId: "flow", status: "running", updatedAt: stamp });
    if (url.pathname.endsWith("/skybot/schedules/triage")) return envelope({ items: [], unreadCount: 0 });
    if (url.pathname.endsWith("/task/queue-list")) return envelope([], { total: 0 });
    if (url.pathname.endsWith("/task/followup-list")) {
      const body = JSON.parse(String(init?.body)) as { items: { taskId: string; questionId?: string }[] };
      return envelope({ workspaceId: "ws", userId: "owner", items: body.items.map(item => ({ ...item, state: "known", status: "running", questionState: item.questionId ? "answered" : undefined })) });
    }
    if (url.pathname.endsWith("/task/get-snapshot")) return envelope({ taskId: "task-a", workspaceId: "ws", title: "报告", status: "running", worknodes: [] });
    return envelope({});
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}
const writes = (fetch: ReturnType<typeof fixtures>) => fetch.mock.calls.filter(([url, init]) => init?.method === "POST" && !String(url).endsWith("/task/followup-list"));

describe("coordination inbox workbench", () => {
  it("collects actionable items without exceptions, legacy assistant or duplicate navigation", async () => {
    const fetch = fixtures(); mount();
    await screen.findByRole("button", { name: /发布方案需要补充/ });
    expect(screen.getByRole("button", { name: /SkyBot 需要选择范围/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /验收调研报告/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /生产巡检/ })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "异常接管" })).toBeNull();
    expect(screen.getAllByRole("table")).toHaveLength(1);
    expect(screen.getAllByRole("link", { name: "待验收" })).toHaveLength(1);
    expect(screen.queryByRole("tablist")).toBeNull();
    expect(writes(fetch)).toHaveLength(0);
  });
  it("handles versioned Task acceptance in the detail pane and retains a source follow-up", async () => {
    const fetch = fixtures(); mount("/w/ws/inbox?view=acceptance");
    await userEvent.click(await screen.findByRole("button", { name: /验收调研报告/ }));
    const detail = screen.getByRole("region", { name: "事项详情" });
    await userEvent.click(await within(detail).findByRole("button", { name: "批准" }));
    await waitFor(() => expect(writes(fetch)).toHaveLength(1));
    const [, request] = writes(fetch)[0];
    expect(JSON.parse(String(request?.body))).toMatchObject({ workspaceId: "ws", itemId: approval.itemId, expectedRequestVersion: "version-1", actionId: "approve" });
    expect(new Headers(request?.headers).get("Idempotency-Key")).toBeTruthy();
    await waitFor(() => expect(localStorage.getItem("fusion.inbox-following:owner:ws")).toContain("task-a"));
    expect(sessionStorage.getItem("fusion-interaction-intent:owner:ws")).toBeNull();
    expect(writes(fetch).some(([url]) => String(url).includes("notification"))).toBe(false);
  });
  it("submits a SkyBot question to its original conversation and preserves drafts when switching items", async () => {
    const fetch = fixtures(); mount("/w/ws/inbox?view=questions");
    await userEvent.click(await screen.findByRole("button", { name: /发布方案需要补充/ }));
    const input = await screen.findByRole("textbox", { name: "发布窗口" });
    await userEvent.type(input, "周五晚间");
    await userEvent.click(screen.getByRole("button", { name: /SkyBot 需要选择范围/ }));
    await userEvent.click(screen.getByRole("button", { name: /发布方案需要补充/ }));
    expect((await screen.findByRole("textbox", { name: "发布窗口" }) as HTMLTextAreaElement).value).toBe("周五晚间");
    await userEvent.click(screen.getByRole("button", { name: "提交回答" }));
    await waitFor(() => expect(writes(fetch)).toHaveLength(1));
    expect(JSON.parse(String(writes(fetch)[0][1]?.body))).toMatchObject({ workspaceId: "ws", conversationId: "conversation-a", questionId: "question-a", expectedRevision: 3, answers: { window: "周五晚间" } });
  });
  it("resolves actual ACP tool permission with the original request and option", async () => {
    const fetch = fixtures(); mount("/w/ws/inbox?view=authorization");
    await userEvent.click(await screen.findByRole("button", { name: /授权运行检查/ }));
    const detail = screen.getByRole("region", { name: "事项详情" });
    expect(within(detail).getByText("请求执行命令 · bash")).toBeTruthy();
    expect(within(detail).getByText("pnpm test")).toBeTruthy();
    expect(within(detail).getByText("工作目录：/workspace/repo")).toBeTruthy();
    expect(within(detail).getByText("运行单元测试")).toBeTruthy();
    await userEvent.click(await screen.findByRole("button", { name: "允许本次" }));
    await waitFor(() => expect(writes(fetch)).toHaveLength(1));
    expect(JSON.parse(String(writes(fetch)[0][1]?.body))).toMatchObject({ workspaceId: "ws", conversationId: "conversation-a", turnId: "turn-a", requestId: "permission-a", optionId: "once" });
  });
  it("approves Automation and follows its running source rather than declaring completion", async () => {
    const fetch = fixtures(); mount("/w/ws/inbox?view=authorization");
    await userEvent.click(await screen.findByRole("button", { name: /生产巡检/ }));
    await userEvent.click(await screen.findByRole("button", { name: "批准" }));
    await waitFor(() => expect(writes(fetch)).toHaveLength(1));
    expect(JSON.parse(String(writes(fetch)[0][1]?.body))).toEqual({ workspaceId: "ws", waitId: "run:step", decision: "approve" });
    await userEvent.click(screen.getByRole("link", { name: "我在跟进" }));
    expect(await screen.findByText("执行中")).toBeTruthy();
    expect(screen.queryByText("已完成")).toBeNull();
  });
  it("keeps other sources usable when native sources fail and never presents failure as empty", async () => {
    fixtures({ failNative: true }); mount();
    expect(await screen.findByText("部分来源暂不可用（SkyBot），已显示其余事项。")).toBeTruthy();
    expect(screen.getAllByRole("alert")).toHaveLength(1);
    expect(screen.getByRole("button", { name: /验收调研报告/ })).toBeTruthy();
    expect(screen.queryByText("已加载范围内没有待处理事项")).toBeNull();
  });
  it("extends a source cursor without presenting a fabricated global total", async () => {
    const fetch = fixtures({ moreAcceptance: true });
    vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
      const reply = await fetch(url, init);
      return url.includes("/interactions/item-list") ? { ...reply, headers: new Headers({ "X-Fusion-Inbox-Revision": "acceptance-version" }) } : reply;
    });
    mount("/w/ws/inbox?view=acceptance");
    await userEvent.click(await screen.findByRole("button", { name: "继续收集 · Task 验收" }));
    await screen.findByRole("button", { name: /第二页验收/ });
    expect(screen.getByRole("button", { name: /验收调研报告/ })).toBeTruthy();
    const cursors = () => fetch.mock.calls.filter(([url]) => url.includes("/interactions/item-list")).map(([url]) => new URL(url, "http://fixture").searchParams.get("cursor"));
    expect(cursors()).toEqual([null, "page-two"]);
    await userEvent.click(screen.getByRole("link", { name: "待回答" }));
    await screen.findByRole("button", { name: /发布方案需要补充/ });
    await userEvent.click(screen.getByRole("link", { name: "待验收" }));
    await screen.findByRole("button", { name: "继续收集 · Task 验收" });
    expect(screen.queryByRole("button", { name: /第二页验收/ })).toBeNull();
    expect(cursors()).toEqual([null, "page-two", null]);
    expect(writes(fetch)).toHaveLength(0);
  });
  it("filters loaded text without affecting the source records", async () => {
    const fetch = fixtures(); mount(); await screen.findByRole("button", { name: /发布方案需要补充/ });
    await userEvent.type(screen.getByRole("textbox", { name: "搜索已加载的事项" }), "不存在的事项");
    expect(screen.getByText("没有匹配的已加载事项")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "清除筛选" }));
    expect(screen.getByRole("button", { name: /发布方案需要补充/ })).toBeTruthy();
    expect(writes(fetch)).toHaveLength(0);
  });
  it("keeps acceptance reasons after switching items and closing the detail", async () => {
    fixtures(); mount();
    await userEvent.click(await screen.findByRole("button", { name: /验收调研报告/ }));
    await userEvent.click(await screen.findByRole("button", { name: "要求修改" }));
    await userEvent.type(screen.getByRole("textbox", { name: "处理原因" }), "补充失败路径证据");
    await userEvent.click(screen.getByRole("button", { name: "取消" }));
    await userEvent.click(screen.getByRole("button", { name: /生产巡检/ }));
    await userEvent.click(screen.getByRole("button", { name: /验收调研报告/ }));
    await userEvent.click(await screen.findByRole("button", { name: "要求修改" }));
    expect((screen.getByRole("textbox", { name: "处理原因" }) as HTMLTextAreaElement).value).toBe("补充失败路径证据");
    await userEvent.click(screen.getByRole("button", { name: "取消" }));
    await userEvent.click(screen.getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: /验收调研报告/ })));
    await userEvent.click(screen.getByRole("button", { name: /验收调研报告/ }));
    await userEvent.click(await screen.findByRole("button", { name: "要求修改" }));
    expect((screen.getByRole("textbox", { name: "处理原因" }) as HTMLTextAreaElement).value).toBe("补充失败路径证据");
  });
  it("keeps an unhandled native item pending even when its source turn already succeeded", async () => {
    fixtures(); mount("/w/ws/inbox?view=questions");
    await userEvent.click(await screen.findByRole("button", { name: /SkyBot 需要选择范围/ }));
    await userEvent.click(screen.getByRole("button", { name: "跟进此事项" }));
    await userEvent.click(screen.getByRole("link", { name: "我在跟进" }));
    await userEvent.click(await screen.findByRole("button", { name: /SkyBot 需要选择范围/ }));
    const detail = screen.getByRole("region", { name: "事项详情" });
    expect(await within(detail).findByText("等待处理")).toBeTruthy();
    expect(within(detail).getByText("来源会话的最新轮次")).toBeTruthy();
    expect(within(detail).getByText("本轮已完成")).toBeTruthy();
  });
  it("does not mistake a filtered empty source page for absence of all pending questions", async () => {
    const baseline = fixtures();
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => url.includes("task/queue-list") ? { ok: true, json: async () => ({ code: "ok", data: [], total: 21 }) } : baseline(url, init)));
    mount("/w/ws/inbox?view=questions&source=task");
    expect(await screen.findByText("已加载的事项中没有匹配项")).toBeTruthy();
    expect(screen.getByRole("button", { name: "继续收集 · Task 提问" })).toBeTruthy();
    expect(screen.queryByText("已加载范围内没有待处理事项")).toBeNull();
  });

  it("attributes a delayed acceptance receipt to its source after switching to another item", async () => {
    const baseline = fixtures();
    let release: () => void = () => {};
    const gate = new Promise<void>(resolve => { release = resolve; });
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      if (url.includes("interactions/action-submit")) {
        const receipt = await baseline(url, init);
        await gate;
        return receipt;
      }
      return baseline(url, init);
    }));
    mount();
    await userEvent.click(await screen.findByRole("button", { name: /验收调研报告/ }));
    await userEvent.click(await screen.findByRole("button", { name: "批准" }));
    await userEvent.click(screen.getByRole("button", { name: /生产巡检/ }));
    await userEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: /验收调研报告/ })).toBeNull());
    await act(async () => { release(); });
    await waitFor(() => expect(localStorage.getItem("fusion.inbox-following:owner:ws")).toContain("acceptance:approval-version-1"));
    expect(localStorage.getItem("fusion.inbox-following:owner:ws")).not.toContain("wait:run:step");
  });
  it("rechecks an uncertain answer and does not allow a resolved question to be answered again", async () => {
    const baseline = fixtures();
    const fetch = vi.fn(async (url: string, init?: RequestInit) => {
      const response = await baseline(url, init);
      if (url.includes("chat/question-respond")) throw new Error("response lost after save");
      return response;
    });
    vi.stubGlobal("fetch", fetch); mount("/w/ws/inbox?view=questions");
    await userEvent.click(await screen.findByRole("button", { name: /发布方案需要补充/ }));
    await userEvent.type(await screen.findByRole("textbox", { name: "发布窗口" }), "周五");
    await userEvent.click(screen.getByRole("button", { name: "提交回答" }));
    await screen.findByText("问题 · 已回答");
    expect(screen.queryByRole("button", { name: "提交回答" })).toBeNull();
    expect(fetch.mock.calls.filter(([url, init]) => init?.method === "POST" && !String(url).endsWith("/task/followup-list"))).toHaveLength(1);
  });

  it("follows the original acceptance when its background receipt settles while another review is selected", async () => {
    const baseline = fixtures();
    const second = { ...approval, itemId: "approval-b", title: "验收第二份报告", sourceRef: { ...approval.sourceRef, resourceId: "task-b" } };
    let release: () => void = () => {};
    const gate = new Promise<void>(resolve => { release = resolve; });
    const receipt = { operationId: "operation-a", itemId: approval.itemId, requestVersion: "version-1", actionId: "approve", acceptedAt: stamp };
    const fetch = vi.fn(async (url: string, init?: RequestInit) => {
      const response = (data: unknown) => ({ ok: true, json: async () => ({ code: "ok", data }) });
      if (url.includes("interactions/item-list")) return response({ items: [approval, second], coverage: "partial", count: null, asOf: stamp });
      if (url.includes("interactions/item-get")) return response(url.includes("itemId=approval-b") ? second : approval);
      if (url.includes("interactions/action-submit")) return response({ ...receipt, state: "accepted" });
      if (url.includes("interactions/operation-get")) { await gate; return response({ ...receipt, state: "confirmed", domainOutcome: { decision: "approve" } }); }
      return baseline(url, init);
    });
    vi.stubGlobal("fetch", fetch); mount("/w/ws/inbox?view=acceptance");
    await userEvent.click(await screen.findByRole("button", { name: /验收调研报告/ }));
    await userEvent.click(await screen.findByRole("button", { name: "批准" }));
    await waitFor(() => expect(fetch.mock.calls.some(([url]) => url.includes("operation-get"))).toBe(true));
    await userEvent.click(screen.getByRole("button", { name: /验收第二份报告/ }));
    await waitFor(() => expect(fetch.mock.calls.some(([url]) => url.includes("itemId=approval-b"))).toBe(true));
    await act(async () => { release(); });
    await waitFor(() => expect(localStorage.getItem("fusion.inbox-following:owner:ws")).toContain("acceptance:approval-version-1"));
    expect(localStorage.getItem("fusion.inbox-following:owner:ws")).not.toContain("acceptance:approval-b");
  });
  it("removes deleted source items from following automatically while keeping transient errors", async () => {
    const baseline = fixtures();
    localStorage.setItem("fusion.inbox-following:owner:ws", JSON.stringify([
      { id: "native:skybot-question:gone", source: "skybot", kind: "questions", title: "已删除会话提问", href: "/w/ws/chat?conversation=gone", resourceId: "gone", nativeId: "skybot-question:gone", conversationId: "gone" },
      { id: "native:skybot-question:question-b", source: "skybot", kind: "questions", title: "SkyBot 需要选择范围", href: "/w/ws/chat?conversation=conversation-b", resourceId: "question-b", nativeId: "skybot-question:question-b", conversationId: "conversation-b" },
    ]));
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => url.includes("itemIds=")
      ? { ok: true, json: async () => ({ code: "ok", data: { ...page([skybotSecond]), missingItemIds: ["skybot-question:gone"] } }) }
      : baseline(url, init)));
    mount("/w/ws/inbox?view=following");
    await screen.findByRole("button", { name: /SkyBot 需要选择范围/ });
    await waitFor(() => expect(screen.queryByRole("button", { name: /已删除会话提问/ })).toBeNull());
    expect(localStorage.getItem("fusion.inbox-following:owner:ws")).not.toContain("skybot-question:gone");
  });

  it("hides Task source and acceptance view in cowork mode", async () => {
    window.__FUSION_CONFIG__ = { workMode: "cowork" };
    const fetch = fixtures(); mount();
    await screen.findByRole("button", { name: /发布方案需要补充/ });
    expect(screen.queryByRole("link", { name: "待验收" })).toBeNull();
    expect(screen.queryByRole("button", { name: /验收调研报告/ })).toBeNull();
    expect(fetch.mock.calls.some(([url]) => String(url).includes("interactions/item-list") || String(url).includes("task/queue-list"))).toBe(false);
  });

  it("answers the original Task WorkNode question with its attempt and execution generation", async () => {
    const baseline = fixtures();
    const taskQuestion = { ...question, id: "task-question", message: "确认 Task 范围", schema: { type: "object", required: ["scope"], properties: { scope: { type: "string", title: "任务范围" } } }, taskScope: { taskId: "task-question-owner", workNodeId: "node-a", attempt: 2, executionGeneration: 4 } };
    const snapshot = { taskId: "task-question-owner", workspaceId: "ws", title: "Task 调研等待回答", status: "paused", questions: [taskQuestion], worknodes: [] };
    const fetch = vi.fn(async (url: string, init?: RequestInit) => {
      const response = (data: unknown, total?: number) => ({ ok: true, json: async () => ({ code: "ok", data, ...(total === undefined ? {} : { total }) }) });
      if (url.includes("task/queue-list")) return response([{ source: "task", id: snapshot.taskId, title: snapshot.title, status: "paused", createdAt: stamp, task: snapshot }], 1);
      if (url.includes("task/get-snapshot")) return response(snapshot);
      if (url.includes("task/question-list")) return response([taskQuestion]);
      if (url.includes("task/question-respond")) return response({ ...taskQuestion, state: "answered", revision: 4 });
      return baseline(url, init);
    });
    vi.stubGlobal("fetch", fetch); mount("/w/ws/inbox?view=questions&source=task");
    await userEvent.click(await screen.findByRole("button", { name: /Task 调研等待回答/ }));
    await userEvent.type(await screen.findByRole("textbox", { name: "任务范围" }), "国内客户");
    await userEvent.click(screen.getByRole("button", { name: "提交回答" }));
    await waitFor(() => expect(fetch.mock.calls.filter(([url, init]) => init?.method === "POST" && !String(url).endsWith("/task/followup-list"))).toHaveLength(1));
    expect(JSON.parse(String(fetch.mock.calls.find(([url]) => url.includes("task/question-respond"))?.[1]?.body))).toMatchObject({ taskId: snapshot.taskId, questionId: "task-question", workNodeId: "node-a", attempt: 2, expectedExecutionGeneration: 4, expectedRevision: 3, answers: { scope: "国内客户" } });
  });
  it("shows and responds to each owned question on one Task independently", async () => {
    const baseline = fixtures();
    const taskId = "task-with-two-questions";
    const nodeQuestion = (id: string, userId: string, message: string, title: string, attempt: number) => ({
      ...question, id, userId, message, taskScope: { taskId, workNodeId: `node-${id}`, attempt, executionGeneration: 4 },
      schema: { type: "object", required: ["answer"], properties: { answer: { type: "string", title } } },
    });
    const first = nodeQuestion("first", "owner", "先确认范围", "范围回答", 2);
    const second = nodeQuestion("second", "owner", "再确认日期", "日期回答", 3);
    const foreign = nodeQuestion("foreign", "another-user", "不可查看的问题", "不可填写", 4);
    let records = [first, second, foreign];
    const fetch = vi.fn(async (url: string, init?: RequestInit) => {
      const response = (data: unknown, total?: number) => ({ ok: true, json: async () => ({ code: "ok", data, ...(total === undefined ? {} : { total }) }) });
      const snapshot = { taskId, workspaceId: "ws", title: "多问题 Task", status: "paused", questions: records, worknodes: [] };
      if (url.includes("task/queue-list")) return response([{ source: "task", id: taskId, title: snapshot.title, status: "paused", createdAt: stamp, task: snapshot }], 1);
      if (url.includes("task/get-snapshot")) return response(snapshot);
      if (url.includes("task/question-list")) return response(records);
      if (url.includes("task/question-respond")) {
        const request = JSON.parse(String(init?.body));
        const answered = { ...records.find(item => item.id === request.questionId)!, state: "answered", revision: 4 };
        records = records.map(item => item.id === answered.id ? answered : item);
        return response(answered);
      }
      return baseline(url, init);
    });
    vi.stubGlobal("fetch", fetch);
    mount("/w/ws/inbox?view=questions&source=task");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /再确认日期/ }));
    expect(screen.getByRole("button", { name: /先确认范围/ })).toBeTruthy();
    expect(screen.queryByText("不可查看的问题")).toBeNull();
    const detail = screen.getByRole("region", { name: "事项详情" });
    await user.type(await within(detail).findByRole("textbox", { name: "日期回答" }), "周五");
    expect(within(detail).queryByRole("textbox", { name: "范围回答" })).toBeNull();
    await user.click(within(detail).getByRole("button", { name: "提交回答" }));
    await waitFor(() => expect(fetch.mock.calls.filter(([url]) => url.includes("task/question-respond"))).toHaveLength(1));
    expect(JSON.parse(String(fetch.mock.calls.find(([url]) => url.includes("task/question-respond"))?.[1]?.body))).toMatchObject({
      taskId, questionId: "second", workNodeId: "node-second", attempt: 3, expectedExecutionGeneration: 4, expectedRevision: 3, answers: { answer: "周五" },
    });
    await waitFor(() => expect(screen.queryByRole("button", { name: /再确认日期/ })).toBeNull());
    expect(screen.getByRole("button", { name: /先确认范围/ })).toBeTruthy();
    await waitFor(() => expect(localStorage.getItem("fusion.inbox-following:owner:ws")).toContain('"questionId":"second"'));
    expect(localStorage.getItem("fusion.inbox-following:owner:ws")).not.toContain('"questionId":"first"');
  });

  it("withholds a Task answer form when the authoritative question read denies access", async () => {
    const baseline = fixtures();
    const taskId = "revoked-question-task";
    const persisted = { ...question, taskScope: { taskId, workNodeId: "node", attempt: 1, executionGeneration: 1 } };
    const fetch = vi.fn(async (url: string, init?: RequestInit) => {
      if (url.includes("task/queue-list")) return { ok: true, json: async () => ({ code: "ok", total: 1, data: [
        { source: "task", id: taskId, title: "任务访问已撤销", status: "paused", createdAt: stamp, task: { taskId, title: "任务访问已撤销", status: "paused", questions: [persisted] } },
      ] }) };
      if (url.includes("task/question-list")) return { ok: false, status: 403, json: async () => ({ code: "task.forbidden", data: null }) };
      return baseline(url, init);
    });
    vi.stubGlobal("fetch", fetch);
    mount("/w/ws/inbox?view=questions&source=task");
    await userEvent.click(await screen.findByRole("button", { name: /任务访问已撤销/ }));
    const detail = screen.getByRole("region", { name: "事项详情" });
    await within(detail).findByRole("button", { name: "重试" });
    expect(within(detail).queryByText("任务访问已撤销")).toBeNull();
    expect(within(detail).queryByRole("button", { name: "提交回答" })).toBeNull();
    expect(within(detail).queryByRole("button", { name: "跟进此事项" })).toBeNull();
  });

  it("rejects a pending proposal through its original revisioned command", async () => {
    const baseline = fixtures();
    const proposal = { id: "proposal-a", workspaceId: "ws", userId: "owner", conversationId: "conversation-b", turnId: "turn-b", kind: "development_environment.create", summary: "启动开发环境", payload: {}, status: "pending", revision: 2, createdAt: stamp, updatedAt: stamp };
    const item = { ...skybotSecond, id: "skybot-proposal:proposal-a", kind: "authorization", title: "启动开发环境", question: undefined, proposal, sourceRef: { ...skybotSecond.sourceRef, resourceId: proposal.id } };
    const fetch = vi.fn(async (url: string, init?: RequestInit) => url.includes("chat/inbox-list") ? { ok: true, json: async () => ({ code: "ok", data: page([item]) }) } : baseline(url, init));
    vi.stubGlobal("fetch", fetch); mount("/w/ws/inbox?view=authorization&source=skybot");
    await userEvent.click(await screen.findByRole("button", { name: /启动开发环境/ }));
    await userEvent.click(await screen.findByRole("button", { name: "拒绝" }));
    await waitFor(() => expect(fetch.mock.calls.some(([url]) => url.includes("chat/proposal-decide"))).toBe(true));
    expect(JSON.parse(String(fetch.mock.calls.find(([url]) => url.includes("chat/proposal-decide"))?.[1]?.body))).toMatchObject({ workspaceId: "ws", proposalId: "proposal-a", expectedRevision: 2, decision: "reject" });
  });

});

it("closes a selected acceptance and discards its actions when the source denies a refresh", async () => {
  const base = fixtures();
  let denied = false;
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (denied && url.includes("/interactions/item-list")) return new Response(JSON.stringify({ code: "forbidden", data: null }), { status: 403 });
    return base(url, init);
  });
  mount("/w/ws/inbox?view=acceptance");
  await userEvent.click(await screen.findByRole("button", { name: /验收调研报告/ }));
  await screen.findByRole("button", { name: "批准" });
  denied = true;
  await userEvent.click(screen.getByRole("button", { name: "刷新" }));
  await waitFor(() => expect(screen.queryByRole("region", { name: "事项详情" })).toBeNull());
  expect(screen.queryByText("验收调研报告")).toBeNull();
  expect(screen.getByText("来源暂不可用，不能判断是否还有待办。")).toBeTruthy();
  expect(screen.getByText("暂不可用来源：Task 验收。请稍后重试，或先处理其他工作。")).toBeTruthy();
  expect(screen.queryByText("部分来源暂不可用，已显示其余事项。")).toBeNull();
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(writes(base)).toHaveLength(0);
});

it.each(["acceptance", "following"])("keeps the old %s title and detail hidden after identity recovery until sources respond", async view => {
  const followingView = view === "following";
  const title = followingView ? native.title : approval.title;
  if (followingView) localStorage.setItem("fusion.inbox-following:owner:ws", JSON.stringify([{ id: `native:${native.id}`, source: "skybot", kind: "questions", title: native.title, href: "/w/ws/chat?conversation=conversation-a", resourceId: question.id, nativeId: native.id, conversationId: question.conversationId }]));
  const base = fixtures();
  let recovering = false;
  let finish: (response: Response) => void = () => undefined;
  const recoveryResponse = new Promise<Response>(resolve => { finish = resolve; });
  const sourceRead = vi.fn(() => recoveryResponse);
  const fetch = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.includes("console/state-events")) return new Response(null, { status: 404 });
    if (recovering && (followingView ? url.includes("chat/inbox-list") && url.includes("itemIds") : url.includes("/interactions/item-list"))) return sourceRead();
    return base(url, init);
  });
  vi.stubGlobal("fetch", fetch);
  mount(`/w/ws/inbox?view=${view}`, true);
  await userEvent.click(await screen.findByRole("button", { name: new RegExp(title) }));
  await screen.findByRole("region", { name: "事项详情" });
  recovering = true;
  act(() => { window.dispatchEvent(new Event("offline")); });
  act(() => { window.dispatchEvent(new Event("online")); });
  await waitFor(() => expect(sourceRead).toHaveBeenCalledTimes(1));
  expect(fetch.mock.calls.filter(([url]) => url.endsWith("/auth/me"))).toHaveLength(2);
  expect(screen.queryByText(title)).toBeNull();
  expect(screen.queryByRole("region", { name: "事项详情" })).toBeNull();
  expect(screen.queryByRole("button", { name: "批准" })).toBeNull();
  await act(async () => finish(Response.json({ code: "forbidden", data: null }, { status: 403 })));
  if (followingView) await waitFor(() => expect(localStorage.getItem("fusion.inbox-following:owner:ws")).toBe("[]"));
  else {
    await screen.findByText("来源暂不可用，不能判断是否还有待办。");
    expect(screen.getByText("暂不可用来源：Task 验收。请稍后重试，或先处理其他工作。")).toBeTruthy();
    expect(screen.getAllByRole("alert")).toHaveLength(1);
  }
  expect(screen.queryByText(title)).toBeNull();
  expect(screen.queryByRole("region", { name: "事项详情" })).toBeNull();
});

it("restores a question draft only after the source confirms the item remains visible", async () => {
  const base = fixtures();
  let recovering = false;
  let finish: () => void = () => undefined;
  const recovery = new Promise<void>(resolve => { finish = resolve; });
  const sourceRead = vi.fn(() => recovery);
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url.includes("console/state-events")) return new Response(null, { status: 404 });
    if (recovering && url.includes("chat/inbox-list")) await sourceRead();
    return base(url, init);
  });
  mount("/w/ws/inbox?view=questions&source=skybot", true);
  await userEvent.click(await screen.findByRole("button", { name: /发布方案需要补充/ }));
  await userEvent.type(await screen.findByRole("textbox", { name: "发布窗口" }), "周五晚间");
  recovering = true;
  act(() => { window.dispatchEvent(new Event("offline")); });
  act(() => { window.dispatchEvent(new Event("online")); });
  await waitFor(() => expect(sourceRead).toHaveBeenCalledTimes(1));
  expect(screen.queryByRole("textbox", { name: "发布窗口" })).toBeNull();
  await act(async () => finish());
  expect((await screen.findByRole("textbox", { name: "发布窗口" }) as HTMLTextAreaElement).value).toBe("周五晚间");
});


it("hides a selected follow-up on transient failure and removes it on revoked access", async () => {
  const stored = { id: `native:${native.id}`, source: "skybot", kind: "questions", title: native.title, href: "/w/ws/chat?conversation=conversation-a", resourceId: question.id, nativeId: native.id, conversationId: question.conversationId };
  localStorage.setItem("fusion.inbox-following:owner:ws", JSON.stringify([stored]));
  const base = fixtures();
  let status = 200;
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url.includes("chat/inbox-list") && url.includes("itemIds") && status !== 200) return new Response(JSON.stringify({ code: "error", data: null }), { status });
    return base(url, init);
  });
  mount("/w/ws/inbox?view=following");
  await userEvent.click(await screen.findByRole("button", { name: /发布方案需要补充/ }));
  expect(screen.getByRole("region", { name: "事项详情" })).toBeTruthy();
  status = 503;
  await userEvent.click(screen.getByRole("button", { name: "刷新" }));
  await waitFor(() => expect(screen.queryByText(native.title)).toBeNull());
  expect(screen.queryByRole("region", { name: "事项详情" })).toBeNull();
  expect(localStorage.getItem("fusion.inbox-following:owner:ws")).toContain(native.id);
  status = 403;
  await userEvent.click(screen.getByRole("button", { name: "刷新" }));
  await waitFor(() => expect(localStorage.getItem("fusion.inbox-following:owner:ws")).toBe("[]"));
});

it("treats an uncreated Cloud Computer as empty and explains hibernated or starting states without red alerts", async () => {
  window.__FUSION_CONFIG__ = { workMode: "cowork" };
  const base = fixtures();
  let skybotSource: { source: string; status: string; reason?: string; hasMore: boolean } = { source: "skybot", status: "ready", hasMore: false };
  let waits: unknown[] = [];
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url.includes("chat/inbox-list")) return Response.json({ code: "ok", data: { items: [], count: null, coverage: "partial", asOf: stamp, sources: [skybotSource], missingItemIds: [] } });
    if (url.includes("cowork/wait-list")) return Response.json({ code: "ok", data: waits });
    return base(url, init);
  });
  mount();
  expect(await screen.findByText("已加载范围内没有待处理事项")).toBeTruthy();
  expect(screen.queryAllByRole("alert")).toHaveLength(0);

  skybotSource = { source: "skybot", status: "unavailable", reason: "sandbox_starting", hasMore: false };
  await userEvent.click(screen.getByRole("button", { name: "刷新" }));
  expect(await screen.findByText("云电脑正在启动或检查中，稍后自动同步 SkyBot 待办")).toBeTruthy();
  expect(screen.getByText("其他来源暂无待处理事项；云电脑服务就绪后会自动刷新。")).toBeTruthy();
  expect(screen.getByRole("link", { name: "前往云电脑" }).getAttribute("href")).toBe("/w/ws/development-environments");
  expect(screen.queryAllByRole("alert")).toHaveLength(0);
  await userEvent.click(screen.getByRole("button", { name: "来源状态" }));
  expect(await screen.findByText("云电脑准备中")).toBeTruthy();

  skybotSource = { source: "skybot", status: "unavailable", reason: "sandbox_stopped", hasMore: false };
  waits = [wait];
  await userEvent.click(screen.getByRole("button", { name: "刷新" }));
  expect(await screen.findByRole("button", { name: /生产巡检/ })).toBeTruthy();
  expect(screen.getByText("云电脑当前已休眠，启动后可同步 SkyBot 待办；已显示其余来源事项。")).toBeTruthy();
  expect(screen.queryAllByRole("alert")).toHaveLength(0);
});

it("explains hibernated Cloud Computer state on followed SkyBot items without dropping them", async () => {
  const stored = { id: `native:${native.id}`, source: "skybot", kind: "questions", title: native.title, href: "/w/ws/chat?conversation=conversation-a", resourceId: question.id, nativeId: native.id, conversationId: question.conversationId };
  localStorage.setItem("fusion.inbox-following:owner:ws", JSON.stringify([stored]));
  const base = fixtures();
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (url.includes("chat/inbox-list") && url.includes("itemIds")) {
      return Response.json({ code: "ok", data: { items: [], count: null, coverage: "partial", asOf: stamp, sources: [{ source: "skybot", status: "unavailable", reason: "sandbox_stopped", hasMore: false }], missingItemIds: [] } });
    }
    return base(url, init);
  });
  mount("/w/ws/inbox?view=following");
  expect(await screen.findByText("云电脑当前已休眠，启动后可查看最新进展。")).toBeTruthy();
  expect(screen.queryByText(native.title)).toBeNull();
  expect(localStorage.getItem("fusion.inbox-following:owner:ws")).toContain(native.id);
});

it("converges unread SkyBot scheduled task findings into global inbox with read, archive, chat, rule links and batch actions", async () => {
  window.__FUSION_CONFIG__ = { workMode: "cowork" };
  const base = fixtures();
  let triageItems = [
    {
      run: {
        id: "sched-run-1", scheduleId: "sched-daily", userId: "owner", workspaceId: "ws", generation: 1,
        idempotencyKey: "k1", scheduledFor: stamp, collapsedCount: 0, status: "completed",
        conversationId: "conv-sched-1", turnId: "turn-sched-1", outcome: "finding", triageState: "pending_review",
        inboxTitle: "发现 2 个阻塞 PR", inboxSummary: "PR #108 单测失败，需要优先跟进。", startedAt: stamp, finishedAt: stamp,
      },
      scheduleName: "每日晨报",
      sessionMode: "fresh",
    },
    {
      run: {
        id: "sched-run-failed", scheduleId: "sched-patrol", userId: "owner", workspaceId: "ws", generation: 1,
        idempotencyKey: "k2", scheduledFor: stamp, collapsedCount: 0, status: "failed",
        outcome: "failed", triageState: "pending_review", inboxTitle: "发布巡检异常",
        errorMessage: "目标探针连接超时", startedAt: stamp, finishedAt: stamp,
      },
      scheduleName: "发布巡检",
      sessionMode: "thread",
    },
  ];
  const fetch = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.includes("chat/inbox-list")) {
      return Response.json({ code: "ok", data: { items: [], count: null, coverage: "partial", asOf: stamp, sources: [{ source: "skybot", status: "unavailable", reason: "sandbox_stopped", hasMore: false }], missingItemIds: [] } });
    }
    if (url.includes("cowork/wait-list")) return Response.json({ code: "ok", data: [] });
    if (url.endsWith("/skybot/schedules/triage?filter=unread&limit=20")) {
      return Response.json({ code: "ok", data: { items: triageItems, unreadCount: triageItems.length } });
    }
    if (url.endsWith("/skybot/schedules/runs/sched-run-1/read") && init?.method === "POST") {
      triageItems = triageItems.filter(entry => entry.run.id !== "sched-run-1");
      return Response.json({ code: "ok", data: { id: "sched-run-1", triageState: "read" } });
    }
    if (url.endsWith("/skybot/schedules/triage/batch") && init?.method === "POST") {
      triageItems = [];
      return Response.json({ code: "ok", data: { updated: 1 } });
    }
    return base(url, init);
  });
  vi.stubGlobal("fetch", fetch);
  mount("/w/ws/inbox");

  expect(await screen.findByRole("link", { name: "待审阅" })).toBeTruthy();
  expect(await screen.findByRole("button", { name: /发现 2 个阻塞 PR/ })).toBeTruthy();
  expect(screen.getByRole("button", { name: /发布巡检异常/ })).toBeTruthy();
  expect(screen.getByText("云电脑当前已休眠，启动后可同步 SkyBot 待办；已显示其余来源事项。")).toBeTruthy();

  await userEvent.click(screen.getByRole("button", { name: /发现 2 个阻塞 PR/ }));
  const detail = screen.getByRole("region", { name: "事项详情" });
  expect(within(detail).getByText("有新结果")).toBeTruthy();
  expect(within(detail).getByText("每日晨报")).toBeTruthy();
  expect(within(detail).getByRole("link", { name: "打开会话" }).getAttribute("href")).toBe("/w/ws/chat?mode=agent&conversation=conv-sched-1&turn=turn-sched-1");
  expect(within(detail).getByRole("link", { name: "查看规则" }).getAttribute("href")).toBe("/w/ws/skybot/schedules?schedule=sched-daily");
  expect(within(detail).getByRole("button", { name: "归档" })).toBeTruthy();

  await userEvent.click(within(detail).getByRole("button", { name: "标为已读" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: /发现 2 个阻塞 PR/ })).toBeNull());
  expect(localStorage.getItem("fusion.inbox-following:owner:ws")).toBe("[]");

  await userEvent.click(screen.getByRole("link", { name: "待审阅" }));
  expect(await screen.findByRole("button", { name: /发布巡检异常/ })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "全部归档" })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "全部标为已读" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: /发布巡检异常/ })).toBeNull());
  expect(await screen.findByText("已加载范围内没有待处理事项")).toBeTruthy();
});

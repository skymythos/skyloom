// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AgentUserQuestionCard, type AgentUserQuestion } from "./agent-user-question-card";

const question = (): AgentUserQuestion => ({
  id: "decision-1", revision: 7, message: "请选择实施方案并补充执行要求", status: "pending",
  source: { turnId: "turn-1", memberId: "reviewer" },
  schema: { type: "object", required: ["plan", "count", "notify"], properties: {
    plan: { type: "string", title: "实施方案", oneOf: [{ const: "small", title: "基础版" }, { const: "full", title: "完整方案" }] },
    count: { type: "integer", title: "并行数量", minimum: 1, maximum: 5 },
    notify: { type: "boolean", title: "通知成员" },
    note: { type: "string", title: "补充说明", maxLength: 100 },
  } },
});

async function surface(container: HTMLElement) {
  await waitFor(() => expect(container.querySelector('[data-slot="a2ui-question-surface"]')).not.toBeNull());
}

afterEach(() => { cleanup(); vi.restoreAllMocks(); });

describe("Skybot 的 A2UI 决策表单", () => {
  it("本地编辑不提交，显式确认将当前值与原问题版本一起交回宿主", async () => {
    const user = userEvent.setup();
    const onRespond = vi.fn();
    const { container } = render(<AgentUserQuestionCard question={question()} a2uiScopeKey="owner/ws/chat-a" onRespond={onRespond} />);
    await surface(container);
    const supplement = screen.getByRole("button", { name: "补充 / 自定义" });
    const submit = screen.getByRole("button", { name: "提交回答" });
    expect(supplement.closest('[data-slot="question-actions"]')).toBe(submit.closest('[data-slot="question-actions"]'));
    await user.click(screen.getByRole("radio", { name: "完整方案" }));
    fireEvent.change(screen.getByRole("spinbutton", { name: "并行数量" }), { target: { value: "3" } });
    await user.click(screen.getByRole("radio", { name: "否" }));
    await user.click(screen.getByRole("button", { name: "补充 / 自定义" }));
    await user.type(screen.getByRole("textbox", { name: "补充说明" }), "保留原工作目录");
    expect(onRespond).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onRespond).toHaveBeenCalledExactlyOnceWith({
      questionId: "decision-1", expectedRevision: 7, action: "accept",
      answers: { plan: "full", count: 3, notify: false, note: "保留原工作目录" },
    });
  });

  it("提交校验定位字段，编辑后清除错误；轮询和提交失败保留选择与草稿", async () => {
    const user = userEvent.setup();
    const onRespond = vi.fn();
    const initial = question();
    const view = render(<AgentUserQuestionCard question={initial} a2uiScopeKey="owner/ws/chat-a" onRespond={onRespond} />);
    await surface(view.container);
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onRespond).not.toHaveBeenCalled();
    expect(screen.getByRole("radiogroup", { name: "实施方案" }).getAttribute("aria-invalid")).toBe("true");
    expect(document.activeElement?.getAttribute("role")).toBe("radio");
    await user.click(screen.getByRole("radio", { name: "基础版" }));
    expect(screen.getByRole("radiogroup", { name: "实施方案" }).getAttribute("aria-invalid")).toBe("false");
    fireEvent.change(screen.getByRole("spinbutton", { name: "并行数量" }), { target: { value: "2" } });
    await user.click(screen.getByRole("radio", { name: "是" }));
    view.rerender(<AgentUserQuestionCard question={{ ...initial, answers: {} }} a2uiScopeKey="owner/ws/chat-a" error="提交失败，输入已保留。" onRespond={onRespond} />);
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onRespond).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ answers: { plan: "small", count: 2, notify: true } }));
    expect(screen.getByRole("alert").textContent).toContain("输入已保留");
  });

  it("越界数值仍使用原字段校验，修正输入后可提交", async () => {
    const user = userEvent.setup();
    const onRespond = vi.fn();
    const initial = { ...question(), schema: { type: "object", required: ["count"], properties: { count: { type: "integer", title: "并行数量", minimum: 1, maximum: 5 } } } };
    const view = render(<AgentUserQuestionCard question={initial} a2uiScopeKey="owner/ws/chat-a" onRespond={onRespond} />);
    await surface(view.container);
    const input = screen.getByRole("spinbutton", { name: "并行数量" });
    fireEvent.change(input, { target: { value: "6" } });
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onRespond).not.toHaveBeenCalled();
    expect(screen.getByRole("alert").textContent).toContain("范围");
    expect(document.activeElement).toBe(input);
    fireEvent.change(input, { target: { value: "3" } });
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onRespond).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ answers: { count: 3 } }));
  });

  it.each([undefined, "owner/ws/chat-a"])("校验后连续输入不跳到下一个无效字段（%s）", async a2uiScopeKey => {
    const user = userEvent.setup();
    const initial = { ...question(), schema: { type: "object", required: ["goal", "note"], properties: { goal: { type: "string", title: "工作目标" }, note: { type: "string", title: "验收要求" } } } };
    const view = render(<AgentUserQuestionCard question={initial} a2uiScopeKey={a2uiScopeKey} onRespond={vi.fn()} />);
    if (a2uiScopeKey) await surface(view.container);
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    const input = screen.getByRole("textbox", { name: "工作目标" }) as HTMLTextAreaElement;
    expect(document.activeElement).toBe(input);
    await user.keyboard("完整填写工作目标");
    expect(input.value).toBe("完整填写工作目标");
    expect((screen.getByRole("textbox", { name: "验收要求" }) as HTMLTextAreaElement).value).toBe("");
    expect(document.activeElement).toBe(input);
  });

  it("提交中拒绝重复动作，权威回答到达后使用原摘要回放", async () => {
    const user = userEvent.setup();
    const initial = { ...question(), answers: { plan: "small", count: 1, notify: false } };
    const onRespond = vi.fn();
    const view = render(<AgentUserQuestionCard question={initial} a2uiScopeKey="owner/ws/chat-a" pending onRespond={onRespond} />);
    await surface(view.container);
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    fireEvent.submit(view.container.querySelector("form")!);
    expect(onRespond).not.toHaveBeenCalled();
    view.rerender(<AgentUserQuestionCard question={{ ...initial, status: "answered", revision: 8, wait: { status: "returned" }, delivery: { status: "accepted" } }} a2uiScopeKey="owner/ws/chat-a" onRespond={onRespond} />);
    expect(view.container.querySelector('[data-slot="a2ui-question-surface"]')).toBeNull();
    await user.click(screen.getByRole("button", { name: "问题 · 已回答" }));
    expect(screen.getByText("基础版")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "提交回答" })).toBeNull();
  });

  it("SDK 不支持的历史字段降级为原表单，保持宿主问题身份", async () => {
    const user = userEvent.setup();
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const initial = { ...question(), schema: { type: "object", properties: { constructor: { type: "string", title: "历史参数" } } } };
    const onRespond = vi.fn();
    await import("./assistant-ui/a2ui");
    const view = render(<AgentUserQuestionCard question={initial} a2uiScopeKey="owner/ws/legacy" onRespond={onRespond} />);
    await user.type(await screen.findByRole("textbox", { name: "历史参数" }), "保留兼容");
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(view.container.querySelector('[data-slot="a2ui-question-surface"]')).toBeNull();
    expect(onRespond).toHaveBeenCalledExactlyOnceWith({ questionId: initial.id, expectedRevision: 7, action: "accept", answers: { constructor: "保留兼容" } });
  });
});

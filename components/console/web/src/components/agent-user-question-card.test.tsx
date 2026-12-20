// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AgentUserQuestionCard, type AgentUserQuestion } from "./agent-user-question-card";

const question = (schema: AgentUserQuestion["schema"]): AgentUserQuestion => ({ id: "q-1", revision: 3, message: "请补充发布参数", schema, status: "pending", source: { turnId: "turn-1", memberId: "reviewer" }, wait: { status: "waiting" } });
afterEach(cleanup);

describe("AgentUserQuestionCard", () => {
  it("提交单选、多选、文本、数值和布尔字段的一次结构化回答", async () => {
    const user = userEvent.setup(); const onRespond = vi.fn();
    render(<AgentUserQuestionCard question={question({ type: "object", required: ["mode", "regions", "note", "replicas", "notify"], properties: { mode: { type: "string", enum: ["灰度", "全量"] }, regions: { type: "array", items: { type: "string", enum: ["cn", "us"] } }, note: { type: "string", title: "说明" }, replicas: { type: "number", minimum: 1 }, notify: { type: "boolean" } } })} onRespond={onRespond} onDeliver={vi.fn()} />);
    await user.click(screen.getByRole("radio", { name: "灰度" })); await user.click(screen.getByRole("checkbox", { name: "cn" }));
    await user.type(screen.getByRole("textbox", { name: "说明" }), "先观察"); await user.type(screen.getByRole("spinbutton"), "2"); await user.click(screen.getByRole("radio", { name: "是" })); await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onRespond).toHaveBeenCalledWith({ questionId: "q-1", expectedRevision: 3, action: "accept", answers: { mode: "灰度", regions: ["cn"], note: "先观察", replicas: 2, notify: true } });
  });
  it("保留校验错误和中断后显式交付入口", async () => {
    const user = userEvent.setup(); const onRespond = vi.fn(); const onDeliver = vi.fn();
    const { rerender } = render(<AgentUserQuestionCard question={question({ type: "object", required: ["note"], properties: { note: { type: "string", title: "说明" } } })} onRespond={onRespond} onDeliver={onDeliver} />);
    await user.click(screen.getByRole("button", { name: "提交回答" })); expect(screen.getByRole("alert").textContent).toContain("必填");
    rerender(<AgentUserQuestionCard question={{ ...question({ type: "object" }), status: "answered", wait: { status: "interrupted" }, delivery: { status: "pending" } }} onRespond={onRespond} onDeliver={onDeliver} />);
    await user.click(screen.getByRole("button", { name: "交付结果" })); expect(onDeliver).toHaveBeenCalledWith({ questionId: "q-1", expectedRevision: 3 });
  });
  it("允许必填布尔字段选择否，并为超时结果提供显式交付", async () => {
    const user = userEvent.setup(); const onRespond = vi.fn(); const onDeliver = vi.fn();
    const { rerender } = render(<AgentUserQuestionCard question={question({ type: "object", required: ["notify"], properties: { notify: { type: "boolean", title: "通知" } } })} onRespond={onRespond} onDeliver={onDeliver} />);
    await user.click(screen.getByRole("radio", { name: "否" })); await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onRespond).toHaveBeenCalledWith(expect.objectContaining({ answers: { notify: false } }));
    rerender(<AgentUserQuestionCard question={{ ...question({ type: "object" }), status: "timed_out", wait: { status: "interrupted" }, delivery: { status: "pending" } }} onRespond={onRespond} onDeliver={onDeliver} />);
    expect(screen.getByRole("button", { name: /已超时/ })).toBeTruthy(); await user.click(screen.getByRole("button", { name: "交付结果" })); expect(onDeliver).toHaveBeenCalled();
  });
  it("将已回答问题收为可键盘展开的一行摘要，交付和错误不随详情隐藏", async () => {
    const user = userEvent.setup(); const onDeliver = vi.fn();
    render(<AgentUserQuestionCard question={{ ...question({ type: "object" }), message: "这是一个很长的问题说明，用于确认摘要在窄宽度下会截断而不溢出", status: "answered", answers: { note: "这是很长的回答内容" }, wait: { status: "interrupted" }, delivery: { status: "pending" } }} error="交付失败，请重试。" onRespond={vi.fn()} onDeliver={onDeliver} />);
    const trigger = screen.getByRole("button", { name: /已回答/ });
    expect(trigger.getAttribute("data-state")).toBe("closed"); expect(trigger.className).toContain("h-8"); expect(screen.queryByRole("heading", { name: "Agent 需要你补充信息" })).toBeNull(); expect(screen.getByRole("button", { name: "交付结果" })).toBeTruthy(); expect(screen.getByRole("alert").textContent).toContain("交付失败");
    trigger.focus(); await user.keyboard("{Enter}"); expect(trigger.getAttribute("data-state")).toBe("open"); expect(screen.getByText("这是很长的回答内容")).toBeTruthy();
    await user.keyboard(" "); expect(trigger.getAttribute("data-state")).toBe("closed");
  });
  it("待回答转为已回答时自动收起，摘要文本不会导致横向最小宽度", async () => {
    const { rerender } = render(<AgentUserQuestionCard question={question({ type: "object", properties: { note: { type: "string", title: "说明" } } })} onRespond={vi.fn()} onDeliver={vi.fn()} />);
    expect(screen.getByRole("textbox", { name: "说明" })).toBeTruthy();
    rerender(<AgentUserQuestionCard question={{ ...question({ type: "object" }), status: "answered", message: "x".repeat(600), answers: { note: "y".repeat(600) } }} onRespond={vi.fn()} onDeliver={vi.fn()} />);
    const trigger = screen.getByRole("button", { name: /已回答/ }); expect(trigger.getAttribute("data-state")).toBe("closed"); expect(trigger.className).toContain("w-fit"); expect(trigger.textContent).toBe("问题 · 已回答");
  });
});

it("超长多字节回答保留草稿并阻止发送，缩短后可以提交", async () => {
 const user=userEvent.setup();const onRespond=vi.fn();
 render(<AgentUserQuestionCard question={question({type:"object",properties:{note:{type:"string",title:"备注"}}})} onRespond={onRespond} onDeliver={vi.fn()} />);
 const input=screen.getByRole("textbox",{name:"备注"});
 fireEvent.change(input,{target:{value:"中文".repeat(3000)}});
 await user.click(screen.getByRole("button",{name:"提交回答"}));
 expect(onRespond).not.toHaveBeenCalled();expect(screen.getByRole("alert").textContent).toContain("16 KiB");expect((input as HTMLTextAreaElement).value).toBe("中文".repeat(3000));
 fireEvent.change(input,{target:{value:"已缩短"}});await user.click(screen.getByRole("button",{name:"提交回答"}));
 expect(onRespond).toHaveBeenCalledWith(expect.objectContaining({answers:{note:"已缩短"}}));
});

it("选项并排且按需展开补充文字，轮询同一待回答问题不清空草稿", async () => {
  const user = userEvent.setup();
  const original = question({ type: "object", required: ["choice"], properties: { choice: { type: "string", enum: ["相关性", "更新时间"] }, note: { type: "string", title: "补充说明" } } });
  const { rerender } = render(<AgentUserQuestionCard question={original} onRespond={vi.fn()} />);
  expect(screen.getByRole("radiogroup").className).toContain("flex");
  expect(screen.queryByRole("textbox", { name: "补充说明" })).toBeNull();
  await user.click(screen.getByRole("radio", { name: "相关性" }));
  await user.click(screen.getByRole("button", { name: "补充 / 自定义" }));
  await user.type(screen.getByRole("textbox", { name: "补充说明" }), "优先最近点击");
  rerender(<AgentUserQuestionCard question={{ ...original, answers: {} }} onRespond={vi.fn()} />);
  expect((screen.getByRole("textbox", { name: "补充说明" }) as HTMLTextAreaElement).value).toBe("优先最近点击");
  expect(screen.getByRole("radio", { name: "相关性" }).getAttribute("data-state")).toBe("checked");
});

it("多选 array 枚举也支持折叠补充输入和自定义拒绝文案", async () => {
  const user = userEvent.setup();
  const onRespond = vi.fn();
  render(<AgentUserQuestionCard declineLabel="跳过并先出初稿" question={question({ type: "object", properties: { selected: { type: "array", title: "适用项", items: { type: "string", enum: ["只读检查", "人工确认"] } }, custom: { type: "string", title: "补充说明" } } })} onRespond={onRespond} />);
  expect(screen.queryByRole("textbox", { name: "补充说明" })).toBeNull();
  await user.click(screen.getByRole("checkbox", { name: "只读检查" }));
  await user.click(screen.getByRole("button", { name: "补充 / 自定义" }));
  await user.type(screen.getByRole("textbox", { name: "补充说明" }), "上线前复核");
  await user.click(screen.getByRole("button", { name: "跳过并先出初稿" }));
  expect(onRespond).toHaveBeenCalledWith({ questionId: "q-1", expectedRevision: 3, action: "decline" });
  await user.click(screen.getByRole("button", { name: "提交回答" }));
  expect(onRespond).toHaveBeenCalledWith({ questionId: "q-1", expectedRevision: 3, action: "accept", answers: { selected: ["只读检查"], custom: "上线前复核" } });
});

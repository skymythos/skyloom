// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ComponentProps } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChatNativeInteractions, ChatPlanDock } from "./chat-native-interactions";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";

const turn = (id = "turn-1", status: ChatConversationTurn["status"] = "succeeded") => ({ id, conversationId: "chat-1", workspaceId: "workspace-1", userId: "user-1", messageId: "message-1", personalMemorySnapshotId: "memory", personalMemorySnapshotSha256: "a", requestSha256: "b", status, revision: 1, nextEventSequence: 1, createdAt: "2026-09-09T00:00:00Z", updatedAt: "2026-09-09T00:00:00Z" }) satisfies ChatConversationTurn;
const event = (cursor: number, turnId: string, type: ChatConversationEvent["type"], data: unknown): ChatConversationEvent => ({ cursor, turnId, sequence: cursor, type, data, occurredAt: "2026-09-09T00:00:00Z" });

afterEach(cleanup);

function renderInteractions(events: ChatConversationEvent[], turns = [turn()], overrides: Partial<ComponentProps<typeof ChatNativeInteractions>> = {}) {
  return render(<ChatNativeInteractions events={events} turns={turns} running={false} pending={false} onRespond={vi.fn()} {...overrides} />);
}

function renderPlanDock(events: ChatConversationEvent[], turns = [turn()]) {
  return render(<ChatPlanDock events={events} turns={turns} />);
}

describe("ChatNativeInteractions", () => {
  it("只保留最新 Turn 的最新计划快照，默认收起并在空快照时隐藏", async () => {
    const user = userEvent.setup();
    const view = renderPlanDock([
      event(1, "turn-1", "plan.updated", { entries: [{ content: "旧计划", priority: "low", status: "pending" }] }),
      event(2, "turn-1", "plan.updated", { entries: [{ content: "当前计划", priority: "high", status: "in_progress" }] }),
    ]);
    const trigger = screen.getByRole("button", { name: /执行计划/ });
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(trigger.textContent).toContain("0 / 1");
    await user.click(trigger);
    expect(screen.getByText("当前计划")).toBeTruthy();
    expect(screen.queryByText("旧计划")).toBeNull();
    view.rerender(<ChatPlanDock events={[event(3, "turn-1", "plan.updated", { entries: [] })]} turns={[turn()]} />);
    expect(screen.queryByLabelText("当前执行计划")).toBeNull();
  });

  it("不会把旧 Turn 的计划混入新 Turn", () => {
    renderPlanDock([event(1, "turn-1", "plan.updated", { entries: [{ content: "旧轮计划", priority: "medium", status: "pending" }] })], [turn("turn-1"), turn("turn-2")]);
    expect(screen.queryByText("旧轮计划")).toBeNull();
  });

  it("后续排队输入不会遮住仍在执行 Turn 的计划", () => {
    renderPlanDock(
      [event(1, "turn-running", "agent.acp", { kind: "plan", data: { entries: [{ content: "执行中的 ACP 计划", priority: "high", status: "in_progress" }] } })],
      [turn("turn-running", "running"), turn("turn-queued", "queued")],
    );
    expect(screen.getByRole("button", { name: /执行计划/ }).textContent).toContain("执行中的 ACP 计划");
  });

  it("将 ACP plan 帧投影到 Composer 上方的既有计划面板", async () => {
    const user = userEvent.setup();
    renderPlanDock([{ ...event(1, "turn-1", "agent.acp", { kind: "plan", data: { entries: [{ content: "ACP 当前步骤", priority: "high", status: "in_progress" }] } }) }]);
    await user.click(screen.getByRole("button", { name: /执行计划/ }));
    expect(screen.getByText("ACP 当前步骤")).toBeTruthy();
  });

  it("支持键盘展开计划步骤，并把进行中步骤标记为当前步骤", async () => {
    const user = userEvent.setup();
    renderPlanDock([event(1, "turn-1", "plan.updated", { entries: [
      { content: "收集上下文", priority: "medium", status: "completed" },
      { content: "实现改动", priority: "high", status: "in_progress" },
    ] })]);
    const trigger = screen.getByRole("button", { name: /执行计划/ });
    trigger.focus();
    await user.keyboard("{Enter}");
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    const steps = screen.getByLabelText("计划步骤");
    expect(steps.querySelector("ol")).toBeTruthy();
    expect(screen.getByText("实现改动").closest("li")?.getAttribute("aria-current")).toBe("step");
    await user.keyboard(" ");
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
  });

  it("同一 Turn 的未完成更新保持展开，完成后自动收起且允许再次展开", async () => {
    const user = userEvent.setup();
    const view = renderPlanDock([event(1, "turn-1", "plan.updated", { entries: [{ content: "执行中步骤", priority: "high", status: "in_progress" }] })]);
    const trigger = screen.getByRole("button", { name: /执行计划/ });
    await user.click(trigger);
    view.rerender(<ChatPlanDock events={[event(2, "turn-1", "plan.updated", { entries: [{ content: "仍在执行", priority: "high", status: "in_progress" }] })]} turns={[turn()]} />);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("仍在执行")).toBeTruthy();
    screen.getByLabelText("计划步骤").focus();
    view.rerender(<ChatPlanDock events={[event(3, "turn-1", "plan.updated", { entries: [{ content: "已完成步骤", priority: "high", status: "completed" }] })]} turns={[turn()]} />);
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(trigger);
    await user.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("已完成步骤")).toBeTruthy();
  });

  it("新 Turn 的计划重置为收起，不能继承上一轮的展开状态", async () => {
    const user = userEvent.setup();
    const view = renderPlanDock([event(1, "turn-1", "plan.updated", { entries: [{ content: "上一轮计划", priority: "low", status: "pending" }] })]);
    const trigger = screen.getByRole("button", { name: /执行计划/ });
    await user.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    view.rerender(<ChatPlanDock events={[
      event(1, "turn-1", "plan.updated", { entries: [{ content: "上一轮计划", priority: "low", status: "pending" }] }),
      event(2, "turn-2", "plan.updated", { entries: [{ content: "新一轮计划", priority: "medium", status: "pending" }] }),
    ]} turns={[turn("turn-1"), turn("turn-2")]} />);
    const newTurnTrigger = screen.getByRole("button", { name: /执行计划/ });
    expect(newTurnTrigger.getAttribute("aria-expanded")).toBe("false");
    expect(newTurnTrigger.textContent).toContain("待处理 · 新一轮计划");
    await user.click(newTurnTrigger);
    expect(screen.getByText("新一轮计划")).toBeTruthy();
    expect(screen.queryByText("上一轮计划")).toBeNull();
  });

  it("计划面板与提问表单分离，提问仍可独立提交", async () => {
    const user = userEvent.setup();
    const onRespond = vi.fn();
    const events = [
      event(1, "turn-1", "plan.updated", { entries: [{ content: "独立计划", priority: "medium", status: "pending" }] }),
      event(2, "turn-1", "question.requested", { id: "question-1", message: "需要确认吗？", options: ["确认"] }),
    ];
    render(<><ChatPlanDock events={events} turns={[turn()]} /><ChatNativeInteractions events={events} turns={[turn()]} running={false} pending={false} onRespond={onRespond} /></>);
    expect(screen.getByLabelText("当前执行计划")).toBeTruthy();
    expect(screen.getByText("需要确认吗？")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "确认" }));
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onRespond).toHaveBeenCalledWith({ turnId: "turn-1", questionId: "question-1", action: "accept", answer: "确认" });
  });

  it("fills the editable draft from an option and sends all three explicit actions", async () => {
    const user = userEvent.setup();
    const onRespond = vi.fn();
    renderInteractions([event(1, "turn-1", "question.requested", { id: "question-1", message: "选择部署方式", options: ["灰度发布"] })], [turn()], { onRespond });
    await user.click(screen.getByRole("button", { name: "灰度发布" }));
    expect((screen.getByRole("textbox", { name: "你的回答" }) as HTMLTextAreaElement).value).toBe("灰度发布");
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    await user.click(screen.getByRole("button", { name: "拒绝" }));
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(onRespond).toHaveBeenNthCalledWith(1, { turnId: "turn-1", questionId: "question-1", action: "accept", answer: "灰度发布" });
    expect(onRespond).toHaveBeenNthCalledWith(2, { turnId: "turn-1", questionId: "question-1", action: "decline" });
    expect(onRespond).toHaveBeenNthCalledWith(3, { turnId: "turn-1", questionId: "question-1", action: "cancel" });
  });

  it("keeps the draft and shows an inline error after a failed response, then waits while the Turn runs", async () => {
    const user = userEvent.setup();
    const view = renderInteractions([event(1, "turn-1", "question.requested", { id: "question-1", message: "提供版本" })], [turn()]);
    await user.type(screen.getByRole("textbox", { name: "你的回答" }), "v1.2.0");
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect((screen.getByRole("textbox", { name: "你的回答" }) as HTMLTextAreaElement).value).toBe("v1.2.0");
    view.rerender(<ChatNativeInteractions events={[event(1, "turn-1", "question.requested", { id: "question-1", message: "提供版本" })]} turns={[turn()]} running={false} pending={false} error="提交失败，草稿已保留，请重试。" onRespond={vi.fn()} />);
    expect(screen.getByRole("alert").textContent).toContain("提交失败，草稿已保留，请重试。");
    expect((screen.getByRole("textbox", { name: "你的回答" }) as HTMLTextAreaElement).value).toBe("v1.2.0");
    view.rerender(<ChatNativeInteractions events={[event(1, "turn-1", "question.requested", { id: "question-1", message: "提供版本" })]} turns={[turn("turn-1", "running")]} running pending={false} onRespond={vi.fn()} />);
    expect((screen.getByRole("button", { name: "提交回答" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText("等待 Agent 完成本轮请求后再回应。")).toBeTruthy();
  });

  it("removes a question after its response is recorded or a later Turn starts", () => {
    const question = event(1, "turn-1", "question.requested", { id: "question-1", message: "继续吗？" });
    const response = event(2, "turn-2", "turn.accepted", { questionResponse: { turnId: "turn-1", questionId: "question-1", action: "accept", answer: "继续" } });
    const view = renderInteractions([question, response], [turn("turn-1"), turn("turn-2", "queued")]);
    expect(screen.queryByText("继续吗？")).toBeNull();
    view.rerender(<ChatNativeInteractions events={[question, event(2, "turn-1", "turn.accepted", { questionResponse: { turnId: "turn-1", questionId: "question-1", action: "cancel" } })]} turns={[turn()]} running={false} pending={false} onRespond={vi.fn()} />);
    expect(screen.queryByText("继续吗？")).toBeNull();
  });
});

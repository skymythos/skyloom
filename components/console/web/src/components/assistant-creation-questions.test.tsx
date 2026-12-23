// @vitest-environment jsdom

import { useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AssistantCreationQuestions, assistantSettledQuestionResponseTurnIds, isQuestionResponseEchoText } from "./assistant-creation-questions";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";

afterEach(cleanup);

function makeTurn(id: string, status: ChatConversationTurn["status"] = "succeeded"): ChatConversationTurn {
  return {
    id,
    conversationId: "conv-1",
    workspaceId: "ws-1",
    userId: "user-1",
    messageId: `msg-${id}`,
    personalMemorySnapshotId: "snap-1",
    personalMemorySnapshotSha256: "sha256",
    requestSha256: `req-${id}`,
    status,
    revision: 1,
    nextEventSequence: 1,
    createdAt: "2026-11-22T12:00:00Z",
    updatedAt: "2026-11-22T12:00:01Z",
  };
}

describe("AssistantCreationQuestions", () => {
  it("将历史追问收起为摘要胶囊，并在当前追问卡片支持多选复选框、折叠补充与跳过先出初稿", async () => {
    const user = userEvent.setup();
    const onRespond = vi.fn();
    const turns: ChatConversationTurn[] = [
      makeTurn("turn-1"),
      makeTurn("turn-2"),
    ];
    const events: ChatConversationEvent[] = [
      {
        cursor: 1,
        turnId: "turn-1",
        sequence: 1,
        type: "question.requested",
        occurredAt: "2026-11-22T12:00:00Z",
        data: { id: "q-1", message: "是否允许外部写入？", options: ["仅只读", "写前确认"] },
      },
      {
        cursor: 2,
        turnId: "turn-2",
        sequence: 1,
        type: "turn.accepted",
        occurredAt: "2026-11-22T12:00:05Z",
        data: { questionResponse: { turnId: "turn-1", questionId: "q-1", action: "accept", answer: "写前确认" } },
      },
      {
        cursor: 3,
        turnId: "turn-2",
        sequence: 2,
        type: "question.requested",
        occurredAt: "2026-11-22T12:00:06Z",
        data: { id: "q-2", message: "需要绑定哪些工具来源？", options: ["工作区知识库", "发布检查脚本"] },
      },
    ];

    render(
      <AssistantCreationQuestions
        events={events}
        turns={turns}
        running={false}
        pending={false}
        onRespond={onRespond}
      />,
    );

    const summary = screen.getByRole("button", { name: /问题 · 已回答/ });
    expect(summary.getAttribute("data-state")).toBe("closed");

    await user.click(screen.getByRole("checkbox", { name: "工作区知识库" }));
    await user.click(screen.getByRole("checkbox", { name: "发布检查脚本" }));
    await user.click(screen.getByRole("button", { name: "补充 / 自定义" }));
    await user.type(screen.getByRole("textbox", { name: "补充说明" }), "只输出 Markdown 清单");
    await user.click(screen.getByRole("button", { name: "提交回答" }));

    expect(onRespond).toHaveBeenCalledWith({
      turnId: "turn-2",
      questionId: "q-2",
      action: "accept",
      answer: "工作区知识库；发布检查脚本；补充：只输出 Markdown 清单",
    });

    await user.click(screen.getByRole("button", { name: "跳过并先出初稿" }));
    expect(onRespond).toHaveBeenCalledWith({
      turnId: "turn-2",
      questionId: "q-2",
      action: "decline",
    });

    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(onRespond).toHaveBeenCalledWith({
      turnId: "turn-2",
      questionId: "q-2",
      action: "cancel",
    });
  });

  it("当多选题未选且未填补充说明时阻止提交并给出提示", async () => {
    const user = userEvent.setup();
    const onRespond = vi.fn();
    render(
      <AssistantCreationQuestions
        events={[{
          cursor: 1,
          turnId: "turn-1",
          sequence: 1,
          type: "question.requested",
          occurredAt: "2026-11-22T12:00:00Z",
          data: { id: "q-1", message: "请选择巡检范围", options: ["配置检查", "安全扫描"] },
        }]}
        turns={[makeTurn("turn-1")]}
        running={false}
        pending={false}
        onRespond={onRespond}
      />,
    );

    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onRespond).not.toHaveBeenCalled();
    expect(screen.getByRole("alert").textContent).toContain("请至少选择一项");
  });

  it("按 turnId 隔离渲染多轮已回答、已拒绝与待回答问题，且跨轮状态投影保持准确", () => {
    const turns: ChatConversationTurn[] = [makeTurn("turn-1"), makeTurn("turn-2"), makeTurn("turn-3")];
    const events: ChatConversationEvent[] = [
      {
        cursor: 1,
        turnId: "turn-1",
        sequence: 1,
        type: "question.requested",
        occurredAt: "2026-11-22T12:00:00Z",
        data: { id: "q-1", message: "第一步范围？", options: ["只读"] },
      },
      {
        cursor: 2,
        turnId: "turn-2",
        sequence: 1,
        type: "turn.accepted",
        occurredAt: "2026-11-22T12:00:05Z",
        data: { questionResponse: { turnId: "turn-1", questionId: "q-1", action: "accept", answer: "只读" } },
      },
      {
        cursor: 3,
        turnId: "turn-2",
        sequence: 2,
        type: "question.requested",
        occurredAt: "2026-11-22T12:00:06Z",
        data: { id: "q-2", message: "第二步是否暴露接口？", options: ["全部暴露", "仅只读"] },
      },
      {
        cursor: 4,
        turnId: "turn-3",
        sequence: 1,
        type: "turn.accepted",
        occurredAt: "2026-11-22T12:00:10Z",
        data: { questionResponse: { turnId: "turn-2", questionId: "q-2", action: "decline" } },
      },
      {
        cursor: 5,
        turnId: "turn-3",
        sequence: 2,
        type: "question.requested",
        occurredAt: "2026-11-22T12:00:11Z",
        data: { id: "q-3", message: "第三步提供规范地址？" },
      },
    ];

    const { rerender } = render(
      <AssistantCreationQuestions events={events} turns={turns} turnId="turn-1" running={false} pending={false} onRespond={vi.fn()} />,
    );
    expect(screen.getByRole("button", { name: /问题 · 已回答/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /问题 · 已拒绝/ })).toBeNull();
    expect(screen.queryByText("第三步提供规范地址？")).toBeNull();

    rerender(
      <AssistantCreationQuestions events={events} turns={turns} turnId="turn-2" running={false} pending={false} onRespond={vi.fn()} />,
    );
    expect(screen.getByRole("button", { name: /问题 · 已拒绝/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /问题 · 已回答/ })).toBeNull();
    expect(screen.queryByText("第三步提供规范地址？")).toBeNull();

    rerender(
      <AssistantCreationQuestions events={events} turns={turns} turnId="turn-3" running={false} pending={false} onRespond={vi.fn()} />,
    );
    expect(screen.getByText("第三步提供规范地址？")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /问题 · 已回答/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /问题 · 已拒绝/ })).toBeNull();
  });

  it("支持 draftScope 受控草稿跨重挂载保留，以及 readOnly 模式禁止提交但允许展开历史摘要胶囊", async () => {
    const user = userEvent.setup();
    const onRespond = vi.fn();
    const turns: ChatConversationTurn[] = [makeTurn("turn-1"), makeTurn("turn-2")];
    const events: ChatConversationEvent[] = [
      {
        cursor: 1,
        turnId: "turn-1",
        sequence: 1,
        type: "question.requested",
        occurredAt: "2026-11-22T12:00:00Z",
        data: { id: "q-1", message: "历史问题内容" },
      },
      {
        cursor: 2,
        turnId: "turn-2",
        sequence: 1,
        type: "turn.accepted",
        occurredAt: "2026-11-22T12:00:05Z",
        data: { questionResponse: { turnId: "turn-1", questionId: "q-1", action: "accept", answer: "历史回答" } },
      },
      {
        cursor: 3,
        turnId: "turn-2",
        sequence: 2,
        type: "question.requested",
        occurredAt: "2026-11-22T12:00:06Z",
        data: { id: "q-2", message: "当前待回答问题" },
      },
    ];

    function ControlledHarness({ readOnly = false, targetTurnId = "turn-2" }: { readOnly?: boolean; targetTurnId?: string }) {
      const [drafts, setDrafts] = useState<Record<string, Record<string, unknown>>>({});
      return (
        <AssistantCreationQuestions
          events={events}
          turns={turns}
          turnId={targetTurnId}
          draftScope="conv-1"
          drafts={drafts}
          onDraftChange={(key, next) => setDrafts((current) => ({ ...current, [key]: next }))}
          running={false}
          pending={false}
          readOnly={readOnly}
          onRespond={onRespond}
        />
      );
    }

    const view = render(<ControlledHarness />);
    await user.type(screen.getByRole("textbox", { name: "你的回答" }), "草稿保留文本");
    expect((screen.getByRole("textbox", { name: "你的回答" }) as HTMLTextAreaElement).value).toBe("草稿保留文本");

    view.rerender(<ControlledHarness readOnly />);
    expect((screen.getByRole("textbox", { name: "你的回答" }) as HTMLTextAreaElement).value).toBe("草稿保留文本");
    expect((screen.getByRole("button", { name: "提交回答" }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    expect(onRespond).not.toHaveBeenCalled();

    view.rerender(<ControlledHarness readOnly targetTurnId="turn-1" />);
    const summary = screen.getByRole("button", { name: /问题 · 已回答/ });
    expect(summary.textContent).toContain("历史回答");
    await user.click(summary);
    expect(screen.getByText("历史问题内容")).toBeTruthy();
    expect(screen.getByText("历史回答")).toBeTruthy();
  });

  it("仅当原 question.requested 与 turn.accepted.questionResponse 同时在事件窗口时才标记为可收敛回执", () => {
    const events: ChatConversationEvent[] = [
      { cursor: 1, turnId: "turn-1", sequence: 1, type: "question.requested", occurredAt: "2026-11-22T12:00:00Z", data: { id: "q-1", message: "问题一" } },
      { cursor: 2, turnId: "turn-2", sequence: 1, type: "turn.accepted", occurredAt: "2026-11-22T12:00:05Z", data: { questionResponse: { turnId: "turn-1", questionId: "q-1", action: "decline" } } },
      // 缺页：q-missing 不在当前已加载事件窗口中
      { cursor: 3, turnId: "turn-3", sequence: 1, type: "turn.accepted", occurredAt: "2026-11-22T12:00:10Z", data: { questionResponse: { turnId: "turn-0", questionId: "q-missing", action: "accept", answer: "答案" } } },
    ];
    const settled = assistantSettledQuestionResponseTurnIds(events);
    expect(settled.has("turn-2")).toBe(true);
    expect(settled.has("turn-3")).toBe(false);
    expect(isQuestionResponseEchoText("针对问题“请提供地址”，用户拒绝回答。")).toBe(true);
    expect(isQuestionResponseEchoText("我拒绝回答此问题。")).toBe(true);
    expect(isQuestionResponseEchoText("回答：OpenAPI 规范对比")).toBe(true);
    expect(isQuestionResponseEchoText("后续轮次输入")).toBe(false);
  });
});

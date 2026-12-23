// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ChatTurnFailure } from "./chat-turn-failure";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";

afterEach(() => {
  cleanup();
});

function makeFailedTurn(overrides: Partial<ChatConversationTurn> = {}): ChatConversationTurn {
  return {
    id: "turn-1",
    conversationId: "conv-1",
    workspaceId: "ws-1",
    userId: "user-1",
    messageId: "msg-1",
    status: "failed",
    failureCode: "runtime_failed",
    failureMessage: "模型调用次数已达到本轮上限，请简化问题或分步提问后重试。",
    personalMemorySnapshotId: "snap-1",
    personalMemorySnapshotSha256: "a".repeat(64),
    requestSha256: "b".repeat(64),
    revision: 2,
    nextEventSequence: 3,
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-01T00:00:01Z",
    ...overrides,
  };
}

describe("ChatTurnFailure", () => {
  it("surfaces specific failure explanation directly in the failure card without expanding Disclosure and omits Eino jargon", () => {
    const events: ChatConversationEvent[] = [
      {
        cursor: 1,
        turnId: "turn-1",
        sequence: 2,
        type: "turn.failed",
        data: {
          status: "failed",
          code: "runtime_failed",
          presentation: {
            failureStage: "runtime_loop",
            failureReason: "model_budget_exhausted",
            failureMessage: "模型调用次数已达到本轮上限",
          },
        },
        occurredAt: "2026-12-01T00:00:01Z",
      },
    ];

    const { container } = render(<ChatTurnFailure turn={makeFailedTurn()} events={events} />);

    const alert = screen.getByRole("alert");
    expect(alert.textContent).toContain("Agent 执行循环");
    expect(alert.textContent).not.toContain("Eino");
    expect(alert.textContent).not.toContain("模型调用次数已达到本轮上限");
    expect(screen.getByRole("button", { name: "失败详情" }).getAttribute("aria-expanded")).toBe("false");
    const reason = container.querySelector('[data-slot="chat-turn-failure-reason"]');
    expect(reason?.textContent).toContain("模型调用次数已达到本轮上限");
  });

  it("omits generic placeholder failureMessage from the visible reason summary", () => {
    const { container } = render(
      <ChatTurnFailure
        turn={makeFailedTurn({ failureMessage: "运行执行失败，请重试。" })}
        events={[]}
      />,
    );

    const alert = screen.getByRole("alert");
    expect(alert.textContent).not.toContain("Eino");
    expect(container.querySelector('[data-slot="chat-turn-failure-reason"]')).toBeNull();
  });
});

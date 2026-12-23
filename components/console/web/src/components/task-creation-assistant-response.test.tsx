// @vitest-environment jsdom
import { cleanup, render, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { withAssistantMessageContext } from "../lib/assistant-message-context";
import type { ChatConversationDetail, ChatConversationTurn } from "../lib/types";
import { TaskCreationAssistantResponse } from "./task-creation-assistant-response";
import type { TaskCreationBinding } from "./task-creation-context";

afterEach(cleanup);
const source = JSON.stringify({ stage: "automation", source: JSON.stringify({ name: "检查", mode: "single", steps: [] }) });
function detail(requestId = "draft"): ChatConversationDetail {
  const text = withAssistantMessageContext("检查代码变更", {
    title: "创建 Automation", feature: "cowork", authoring: { requestId, instruction: "创建" },
    page: { pageId: "automation.create", title: "创建", feature: "cowork", description: "创建", suggestions: [], help: [], resources: [], links: [], view: { operation: "create", type: "automation", creationDraftId: requestId, creationRevision: "4" } },
  });
  return { conversation: { id: "conversation", workspaceId: "ws", userId: "owner", title: "创建", createdAt: "", updatedAt: "" },
    turns: [{ id: "turn", messageId: "request", status: "succeeded" } as ChatConversationTurn], messages: [
      { id: "request", conversationId: "conversation", turnId: "turn", role: "user", text, createdAt: "" },
      { id: "answer", conversationId: "conversation", turnId: "turn", role: "assistant", text: `现有审查员可独立完成，因此采用单员工方案。\n\n\`\`\`fusion-field-draft\n${source}\n\`\`\``, createdAt: "" },
    ] };
}
function binding(kind: TaskCreationBinding["kind"] = "automation"): TaskCreationBinding {
  return { id: "draft", kind, workspaceId: "ws", read: () => ({ revision: 4, source: "", status: "editing", scope: "workspace_private", inventory: {}, receipts: [] }), receive: vi.fn(), consume: vi.fn(), conversation: vi.fn(), finish: vi.fn() };
}
it("Automation的说明与唯一候选进入当前草稿，重复回执仅消费一次", async () => {
  const target = binding();
  const view = render(<TaskCreationAssistantResponse binding={target} detail={detail()} />);
  await waitFor(() => expect(target.receive).toHaveBeenCalledWith(source, 4, "turn"));
  view.rerender(<TaskCreationAssistantResponse binding={target} detail={detail()} />);
  expect(target.receive).toHaveBeenCalledOnce();
});
it.each(["flow", "worknode"] as const)("%s 的旧严格候选格式不放宽", kind => {
  const target = binding(kind);
  render(<TaskCreationAssistantResponse binding={target} detail={detail()} />);
  expect(target.receive).not.toHaveBeenCalled();
});
it("其他草稿的成功消息不能回填当前Automation", () => {
  const target = binding();
  render(<TaskCreationAssistantResponse binding={target} detail={detail("other-draft")} />);
  expect(target.receive).not.toHaveBeenCalled();
});

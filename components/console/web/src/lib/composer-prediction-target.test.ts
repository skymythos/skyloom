import { describe, expect, it } from "vitest";
import { composerPredictionContext, composerPredictionTurn } from "./composer-prediction-target";
import type { ChatConversationDetail } from "./types";

const detail = (): ChatConversationDetail => ({
  conversation: { id: "chat", workspaceId: "workspace", userId: "user", type: "agent_session", title: "检查登录", createdAt: "", updatedAt: "" },
  messages: [{ id: "result", conversationId: "chat", turnId: "turn", role: "assistant", text: "检查完成", createdAt: "" }],
  turns: [{ id: "turn", conversationId: "chat", workspaceId: "workspace", userId: "user", messageId: "input", personalMemorySnapshotId: "snapshot", personalMemorySnapshotSha256: "snapshot-sha", requestSha256: "request-sha", status: "succeeded", revision: 4, nextEventSequence: 1, createdAt: "", updatedAt: "" }],
});

describe("composer prediction boundary", () => {
  it("selects the latest completed turn and rejects missing or failed history", () => {
    expect(composerPredictionTurn(detail())?.id).toBe("turn");
    expect(composerPredictionTurn()).toBeUndefined();
    const value = detail();
    value.turns![0].status = "failed";
    expect(composerPredictionTurn(value)).toBeUndefined();
    value.turns![0].status = "succeeded";
    value.turns![0].revision = 0;
    expect(composerPredictionTurn(value)).toBeUndefined();
  });

  it.each(["running", "queued"] as const)("waits for %s work, including a paused queued turn", status => {
    const value = detail();
    value.turns!.unshift({ ...value.turns![0], id: "pending", status });
    expect(composerPredictionTurn(value)).toBeUndefined();
    value.queue = { paused: true, revision: 1 };
    expect(composerPredictionTurn(value)).toBeUndefined();
  });

  it.each(["received", "accepted", "unknown"] as const)("waits for %s supplemental input", state => {
    const value = detail();
    value.messages.push({ id: "main", conversationId: "chat", role: "user", text: "补充", createdAt: "",
      mainInput: { id: "main", messageId: "main", turnId: "turn", state, createdAt: "", updatedAt: "" } });
    expect(composerPredictionTurn(value)).toBeUndefined();
  });

  it("excludes platform assistant, active conversation and queue editing", () => {
    const value = detail();
    value.conversation.type = "assistant_chat";
    expect(composerPredictionTurn(value)).toBeUndefined();
    value.conversation.type = "agent_session";
    value.conversation.runningTurnCount = 1;
    expect(composerPredictionTurn(value)).toBeUndefined();
    value.conversation.runningTurnCount = 0;
    value.queue = { paused: false, revision: 1, editingTurnId: "turn" };
    expect(composerPredictionTurn(value)).toBeUndefined();
  });

  it("invalidates a prediction on message, content revision or context boundary changes", () => {
    const value = detail(), original = composerPredictionContext(value);
    value.messages[0].contentRevision = 2;
    expect(composerPredictionContext(value)).not.toBe(original);
    const amended = composerPredictionContext(value);
    value.messages[0].text = "检查完成并更新";
    expect(composerPredictionContext(value)).not.toBe(amended);
    const resized = composerPredictionContext(value);
    value.messages[0].mainInput = { id: "main", messageId: "result", turnId: "turn", state: "delivered", createdAt: "", updatedAt: "" };
    expect(composerPredictionContext(value)).not.toBe(resized);
    const withInput = composerPredictionContext(value);
    value.messages.push({ ...value.messages[0], id: "new" });
    expect(composerPredictionContext(value)).not.toBe(withInput);
    const added = composerPredictionContext(value);
    value.turns!.push({ ...value.turns![0], id: "turn-2" });
    expect(composerPredictionContext(value)).not.toBe(added);
    const latest = composerPredictionContext(value);
    value.conversation.contextStartAt = "2026-11-17T00:00:00Z";
    expect(composerPredictionContext(value)).not.toBe(latest);
    expect(composerPredictionContext(value)).not.toContain("检查完成");
  });
});

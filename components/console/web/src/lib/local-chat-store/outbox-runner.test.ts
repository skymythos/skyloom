import { describe, expect, it, vi } from "vitest";
import { HTTPClientError } from "../http-error";
import type { ChatConversationDetail } from "../types";
import { LocalChatStoreClient } from "./client";
import { MemoryStoreBackend } from "./idb-backend";
import { createOutboxMutation } from "./outbox-projection";
import { OutboxRunner } from "./outbox-runner";
import { buildScopeKey } from "./protocol";
import { LocalChatStoreCore } from "./storage-core";

function acceptedDetail(conversationId: string, text: string, key: string): ChatConversationDetail {
  return {
    conversation: {
      id: conversationId,
      userId: "user-1",
      workspaceId: "ws-1",
      type: "agent_session",
      title: text,
      createdAt: "2026-11-24T00:00:00Z",
      updatedAt: "2026-11-24T00:00:01Z",
    },
    messages: [
      { id: `srv-msg-${key}`, conversationId, role: "user", text, turnId: `srv-turn-${key}`, createdAt: "2026-11-24T00:00:01Z" },
    ],
    turns: [
      {
        id: `srv-turn-${key}`,
        conversationId,
        workspaceId: "ws-1",
        userId: "user-1",
        messageId: `srv-msg-${key}`,
        text,
        status: "queued",
        revision: 1,
        nextEventSequence: 1,
        personalMemorySnapshotId: "",
        personalMemorySnapshotSha256: "",
        requestSha256: "",
        createdAt: "2026-11-24T00:00:01Z",
        updatedAt: "2026-11-24T00:00:01Z",
      },
    ],
    events: [],
  };
}

describe("OutboxRunner FIFO, recovery, and failure handling", () => {
  it("retries transient 503 failures, survives remount, and preserves FIFO ordering per conversation", async () => {
    let now = 1_000;
    const core = new LocalChatStoreCore(new MemoryStoreBackend(), () => now);
    const client = new LocalChatStoreClient("user-1", core);
    const scopeKey = buildScopeKey("ws-1", "cloud");

    const m1 = createOutboxMutation({
      userId: "user-1",
      workspaceId: "ws-1",
      environmentKey: "cloud",
      conversationId: "conv-1",
      kind: "turn",
      displayText: "first",
      now: 1_000,
      request: {
        workspaceId: "ws-1",
        conversationId: "conv-1",
        text: "first",
        idempotencyKey: "k-1",
        conversationType: "agent_session",
        environment: { kind: "cloud" },
      },
    });
    const m2 = createOutboxMutation({
      userId: "user-1",
      workspaceId: "ws-1",
      environmentKey: "cloud",
      conversationId: "conv-1",
      kind: "turn",
      displayText: "second",
      now: 1_001,
      request: {
        workspaceId: "ws-1",
        conversationId: "conv-1",
        text: "second",
        idempotencyKey: "k-2",
        conversationType: "agent_session",
        environment: { kind: "cloud" },
      },
    });
    await client.putOutbox(m1);
    await client.putOutbox(m2);

    const sent: string[] = [];
    let failFirst = true;
    const dispatch = vi.fn(async (req: { idempotencyKey: string; text: string }) => {
      sent.push(req.idempotencyKey);
      if (req.idempotencyKey === "k-1" && failFirst) {
        failFirst = false;
        throw new HTTPClientError(503, "network.retry", "gateway unavailable");
      }
      return acceptedDetail("conv-1", req.text, req.idempotencyKey);
    });

    const runner1 = new OutboxRunner(client, scopeKey, dispatch, {}, () => now);
    await runner1.flush();
    runner1.dispose();

    // First failed transiently -> second was blocked to preserve FIFO
    expect(sent).toEqual(["k-1"]);
    const afterFirst = await client.listOutbox(scopeKey, "conv-1");
    expect(afterFirst.map((item) => item.status)).toEqual(["retry_scheduled", "local_pending"]);

    // Simulate reload with a fresh OutboxRunner reading the same store once backoff elapses
    now += 1_000;
    const acceptedKeys: string[] = [];
    const runner2 = new OutboxRunner(
      client,
      scopeKey,
      dispatch,
      {
        onServerAccepted: async (item, detail) => {
          acceptedKeys.push(item.idempotencyKey);
          await client.saveConversationSnapshot(scopeKey, detail, "env-1");
        },
      },
      () => now,
    );
    await runner2.flush();
    runner2.dispose();

    expect(sent).toEqual(["k-1", "k-1", "k-2"]);
    expect(acceptedKeys).toEqual(["k-1", "k-2"]);
    expect(await client.listOutbox(scopeKey, "conv-1")).toEqual([]);
    const saved = await client.hydrateConversation(scopeKey, "ws-1", "conv-1");
    expect(saved?.detail.messages[0]?.id).toBe("srv-msg-k-2");
  });

  it("marks non-retryable 403 or recovery_required errors as failed without looping", async () => {
    const core = new LocalChatStoreCore(new MemoryStoreBackend());
    const client = new LocalChatStoreClient("user-1", core);
    const scopeKey = buildScopeKey("ws-1", "cloud");
    await client.putOutbox(
      createOutboxMutation({
        userId: "user-1",
        workspaceId: "ws-1",
        environmentKey: "cloud",
        conversationId: "conv-1",
        kind: "turn",
        displayText: "forbidden",
        request: {
          workspaceId: "ws-1",
          conversationId: "conv-1",
          text: "forbidden",
          idempotencyKey: "k-403",
          conversationType: "agent_session",
          environment: { kind: "cloud" },
        },
      }),
    );

    const runner = new OutboxRunner(client, scopeKey, async () => {
      throw new HTTPClientError(403, "chat.forbidden", "Access denied");
    });
    await runner.flush();
    runner.dispose();

    const [failed] = await client.listOutbox(scopeKey, "conv-1");
    expect(failed?.status).toBe("failed");
    expect(failed?.failureCode).toBe("chat.forbidden");
  });
});

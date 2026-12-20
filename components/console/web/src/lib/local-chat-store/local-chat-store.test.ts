import { describe, expect, it, vi } from "vitest";
import type { ChatConversationDetail, ChatConversationEvent, ChatConversationMessage, ChatConversationTurn } from "../types";
import { LocalChatStoreClient } from "./client";
import { compactSnapshotForStorage, isValidConversationDetail } from "./compaction";
import { MemoryStoreBackend } from "./idb-backend";
import { createOutboxMutation, overlayOutboxOnSnapshot } from "./outbox-projection";
import {
  buildDirectoryKey,
  buildScopeKey,
  buildSnapshotKey,
  MAX_CACHED_CONVERSATIONS,
  MAX_WINDOW_MESSAGES,
  PROJECTION_SCHEMA_VERSION,
  STORE_CONVERSATION_SNAPSHOTS,
  STORE_DIRECTORIES,
  STORE_SYNC_SCOPES,
} from "./protocol";
import { LocalChatStoreCore } from "./storage-core";

function makeDetail(options: {
  id?: string;
  workspaceId?: string;
  messageCount?: number;
  snapshotCursor?: number;
  sourceEpoch?: string;
  events?: ChatConversationEvent[];
  turns?: ChatConversationTurn[];
  messages?: ChatConversationMessage[];
}): ChatConversationDetail {
  const id = options.id ?? "conv-1";
  const workspaceId = options.workspaceId ?? "ws-1";
  const count = options.messageCount ?? 2;
  const messages: ChatConversationMessage[] =
    options.messages ??
    Array.from({ length: count }, (_, idx) => ({
      id: `msg-${idx}`,
      conversationId: id,
      role: idx % 2 === 0 ? "user" : "assistant",
      text: `message-${idx}`,
      turnId: `turn-${Math.floor(idx / 2)}`,
      contentRevision: 1,
      createdAt: new Date(1_700_000_000_000 + idx * 1000).toISOString(),
    }));
  const turns: ChatConversationTurn[] = options.turns ?? [
    {
      id: "turn-0",
      conversationId: id,
      workspaceId,
      userId: "user-1",
      messageId: messages[0]?.id ?? "msg-0",
      text: messages[0]?.text ?? "hi",
      status: "succeeded",
      revision: 2,
      nextEventSequence: 5,
      personalMemorySnapshotId: "",
      personalMemorySnapshotSha256: "",
      requestSha256: "",
      createdAt: new Date(1_700_000_000_000).toISOString(),
      updatedAt: new Date(1_700_000_002_000).toISOString(),
    },
  ];
  return {
    conversation: {
      id,
      userId: "user-1",
      workspaceId,
      type: "agent_session",
      title: `Title ${id}`,
      createdAt: new Date(1_700_000_000_000).toISOString(),
      updatedAt: new Date(1_700_000_002_000).toISOString(),
    },
    messages,
    turns,
    events: options.events ?? [],
    history: {
      version: 1,
      snapshotCursor: options.snapshotCursor ?? 10,
      hasOlderMessages: false,
      hasNewerMessages: false,
      pageMessageIds: messages.map((m) => m.id),
      eventsComplete: true,
      ...(options.sourceEpoch ? { sourceEpoch: options.sourceEpoch } : {}),
    },
  };
}

describe("local-chat-store compaction and core guarantees", () => {
  it("trims snapshots to 50 messages, folds settled ACP text deltas, and shrinks oversized payloads", () => {
    const events: ChatConversationEvent[] = [
      { cursor: 1, turnId: "turn-39", sequence: 1, type: "agent.acp", data: { kind: "text", text: "chunk-1" }, occurredAt: "2026-11-24T00:00:01Z" },
      { cursor: 2, turnId: "turn-39", sequence: 2, type: "tool.activity", data: { name: "read" }, occurredAt: "2026-11-24T00:00:02Z" },
      { cursor: 3, turnId: "turn-39", sequence: 3, type: "agent.acp", data: { kind: "input", inputId: "in-1", inputState: "delivered" }, occurredAt: "2026-11-24T00:00:03Z" },
    ];
    const large = makeDetail({
      messageCount: 80,
      snapshotCursor: 3,
      events,
      turns: [
        {
          id: "turn-39",
          conversationId: "conv-1",
          workspaceId: "ws-1",
          userId: "user-1",
          messageId: "msg-78",
          text: "latest",
          status: "succeeded",
          revision: 2,
          nextEventSequence: 4,
          personalMemorySnapshotId: "",
          personalMemorySnapshotSha256: "",
          requestSha256: "",
          createdAt: "2026-11-24T00:00:00Z",
          updatedAt: "2026-11-24T00:00:03Z",
        },
      ],
    });
    const compacted = compactSnapshotForStorage(large);
    expect(compacted.detail.messages).toHaveLength(MAX_WINDOW_MESSAGES);
    expect(compacted.detail.messages[0]?.id).toBe("msg-30");
    expect(compacted.detail.history?.hasOlderMessages).toBe(true);
    expect(compacted.detail.events?.map((e) => e.cursor)).toEqual([2, 3]);

    const huge = makeDetail({
      messages: Array.from({ length: 20 }, (_, i) => ({
        id: `huge-${i}`,
        conversationId: "conv-1",
        role: "assistant",
        text: "x".repeat(30_000),
        createdAt: new Date(1_700_000_000_000 + i * 1000).toISOString(),
      })),
    });
    const shrunk = compactSnapshotForStorage(huge);
    expect(shrunk.detail.messages.length).toBeLessThanOrEqual(10);
  });

  it("enforces four monotonic barriers: cursor, contentRevision, terminal turn, and sourceEpoch wipe", async () => {
    const backend = new MemoryStoreBackend();
    const core = new LocalChatStoreCore(backend);
    const scopeKey = buildScopeKey("ws-1", "cloud");

    const newerSSE = makeDetail({
      snapshotCursor: 10,
      sourceEpoch: "epoch-a",
      messages: [
        { id: "m-1", conversationId: "conv-1", role: "assistant", text: "v2-text", contentRevision: 2, createdAt: "2026-11-24T00:00:01Z" },
      ],
      events: [
        { cursor: 15, turnId: "turn-0", sequence: 4, type: "message.updated", data: { message: { id: "m-1", conversationId: "conv-1", role: "assistant", text: "v2-text", contentRevision: 2, createdAt: "2026-11-24T00:00:01Z" } }, occurredAt: "2026-11-24T00:00:05Z" },
      ],
    });
    await core.saveConversationSnapshot(scopeKey, newerSSE, "env-1");

    const staleHTTP = makeDetail({
      snapshotCursor: 8,
      sourceEpoch: "epoch-a",
      messages: [
        { id: "m-1", conversationId: "conv-1", role: "assistant", text: "stale-v1", contentRevision: 1, createdAt: "2026-11-24T00:00:01Z" },
      ],
      turns: [
        { id: "turn-0", conversationId: "conv-1", workspaceId: "ws-1", userId: "user-1", messageId: "m-1", text: "hi", status: "running", revision: 1, nextEventSequence: 2, personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "", createdAt: "2026-11-24T00:00:00Z", updatedAt: "2026-11-24T00:00:01Z" },
      ],
    });
    await core.saveConversationSnapshot(scopeKey, staleHTTP, "env-1");

    const hydrated = await core.hydrateConversation(scopeKey, "ws-1", "conv-1");
    expect(hydrated?.detail.messages[0]?.text).toBe("v2-text");
    expect(hydrated?.detail.turns?.[0]?.status).toBe("succeeded");

    // Change sourceEpoch -> wipes old scope projections completely
    const nextEpoch = makeDetail({
      id: "conv-new",
      snapshotCursor: 1,
      sourceEpoch: "epoch-b",
      messages: [{ id: "m-new", conversationId: "conv-new", role: "user", text: "fresh", createdAt: "2026-11-24T00:01:00Z" }],
    });
    await core.saveConversationSnapshot(scopeKey, nextEpoch, "env-2");
    expect(await core.hydrateConversation(scopeKey, "ws-1", "conv-1")).toBeUndefined();
    expect((await core.hydrateConversation(scopeKey, "ws-1", "conv-new"))?.detail.messages[0]?.text).toBe("fresh");
  });

  it("evicts LRU snapshots above 100 while protecting conversations with pending outbox, and drops corrupt entries", async () => {
    let nowMs = 1_000;
    const backend = new MemoryStoreBackend();
    const core = new LocalChatStoreCore(backend, () => nowMs);
    const scopeKey = buildScopeKey("ws-1", "cloud");

    const protectedMutation = createOutboxMutation({
      userId: "user-1",
      workspaceId: "ws-1",
      environmentKey: "cloud",
      conversationId: "conv-0",
      kind: "turn",
      displayText: "keep me",
      request: {
        workspaceId: "ws-1",
        conversationId: "conv-0",
        text: "keep me",
        idempotencyKey: "idem-keep",
        conversationType: "agent_session",
        environment: { kind: "cloud" },
      },
    });
    await core.putOutbox(protectedMutation);

    for (let i = 0; i < MAX_CACHED_CONVERSATIONS + 5; i++) {
      nowMs += 10;
      await core.saveConversationSnapshot(scopeKey, makeDetail({ id: `conv-${i}` }), "env-1");
    }

    expect(await core.hydrateConversation(scopeKey, "ws-1", "conv-0")).toBeDefined();
    expect(await core.hydrateConversation(scopeKey, "ws-1", "conv-1")).toBeUndefined();

    // Corrupt entry self-healing
    await backend.put(STORE_CONVERSATION_SNAPSHOTS, {
      snapshotKey: buildSnapshotKey(scopeKey, "conv-bad"),
      scopeKey,
      workspaceId: "ws-1",
      environmentKey: "cloud",
      conversationId: "conv-bad",
      projectionSchemaVersion: PROJECTION_SCHEMA_VERSION,
      watermarkCursor: 1,
      detail: { conversation: { id: "wrong-id", workspaceId: "ws-1" }, messages: [] },
      approxBytes: 10,
      lastAccessedAt: nowMs,
      updatedAt: nowMs,
    });
    expect(isValidConversationDetail({ conversation: { id: "wrong-id", workspaceId: "ws-1" }, messages: [] }, "ws-1", "conv-bad")).toBe(false);
    expect(await core.hydrateConversation(scopeKey, "ws-1", "conv-bad")).toBeUndefined();
    expect(await backend.get(STORE_CONVERSATION_SNAPSHOTS, buildSnapshotKey(scopeKey, "conv-bad"))).toBeUndefined();
  });

  it("clears projections on schema version mismatch while preserving outbox, and blocks late writes on unauthorized purge", async () => {
    const backend = new MemoryStoreBackend();
    const core = new LocalChatStoreCore(backend);
    const scopeKey = buildScopeKey("ws-1", "cloud");
    await backend.put(STORE_SYNC_SCOPES, {
      scopeKey,
      workspaceId: "ws-1",
      environmentKey: "cloud",
      projectionSchemaVersion: 999,
      updatedAt: 1,
    });
    await backend.put(STORE_DIRECTORIES, {
      directoryKey: buildDirectoryKey(scopeKey, "conversations"),
      scopeKey,
      kind: "conversations",
      projectionSchemaVersion: 999,
      payload: [],
      updatedAt: 1,
    });
    await core.putOutbox(createOutboxMutation({
      userId: "user-1",
      workspaceId: "ws-1",
      environmentKey: "cloud",
      conversationId: "conv-1",
      kind: "turn",
      displayText: "survive upgrade",
      request: {
        workspaceId: "ws-1",
        conversationId: "conv-1",
        text: "survive upgrade",
        idempotencyKey: "idem-upgrade",
        conversationType: "agent_session",
        environment: { kind: "cloud" },
      },
    }));

    expect(await core.hydrateDirectory(scopeKey, "conversations")).toBeUndefined();
    expect(await core.listOutbox(scopeKey)).toHaveLength(1);

    const client = new LocalChatStoreClient("user-1", core);
    const staleEpoch = client.currentEpoch;
    await client.purgeOnUnauthorized();
    await client.saveConversationSnapshot(scopeKey, makeDetail({ id: "conv-late" }), "env-1", staleEpoch);
    expect(await core.hydrateConversation(scopeKey, "ws-1", "conv-late")).toBeUndefined();
  });

  it("overlays outbox mutations cleanly without duplicating once server snapshot includes matching turn", () => {
    const mutation = createOutboxMutation({
      userId: "user-1",
      workspaceId: "ws-1",
      environmentKey: "cloud",
      conversationId: "conv-1",
      kind: "turn",
      displayText: "hello cold",
      request: {
        workspaceId: "ws-1",
        conversationId: "conv-1",
        text: "hello cold",
        idempotencyKey: "idem-1",
        conversationType: "agent_session",
        environment: { kind: "cloud" },
      },
    });
    const base = makeDetail({ id: "conv-1", messageCount: 1 });
    const pendingView = overlayOutboxOnSnapshot(base, [mutation], { cloudStopped: true });
    expect(pendingView.detail?.messages.map((m) => m.text)).toEqual(["message-0", "hello cold"]);
    expect(pendingView.ackedKeys).toEqual([]);
    expect(pendingView.renderKeyByMessageId.get(mutation.optimisticMessage.id)).toBe(mutation.clientRenderKey);

    const acceptedMutation = { ...mutation, acceptedMessageId: "srv-msg-1", expectedTurnId: "srv-turn-1" };
    const serverBase: ChatConversationDetail = {
      ...base,
      messages: [
        ...base.messages,
        { id: "srv-msg-1", conversationId: "conv-1", role: "user", text: "hello cold", turnId: "srv-turn-1", createdAt: "2026-11-24T00:00:02Z" },
      ],
      turns: [
        ...(base.turns ?? []),
        { id: "srv-turn-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "user-1", messageId: "srv-msg-1", text: "hello cold", status: "queued", revision: 1, nextEventSequence: 1, personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "", createdAt: "2026-11-24T00:00:02Z", updatedAt: "2026-11-24T00:00:02Z" },
      ],
    };
    const ackedView = overlayOutboxOnSnapshot(serverBase, [acceptedMutation], { cloudStopped: false });
    expect(ackedView.detail?.messages).toHaveLength(2);
    expect(ackedView.ackedKeys).toEqual(["idem-1"]);
    expect(ackedView.renderKeyByMessageId.get("srv-msg-1")).toBe(mutation.clientRenderKey);
  });

  it("preserves persisted historical assistant messages when saving an unpaged cold wake intake detail", async () => {
    const backend = new MemoryStoreBackend();
    const core = new LocalChatStoreCore(backend);
    const scopeKey = buildScopeKey("ws-1", "cloud");

    const historical = makeDetail({
      id: "conv-wake",
      messageCount: 2,
      snapshotCursor: 30,
      sourceEpoch: "epoch-wake",
    });
    await core.saveConversationSnapshot(scopeKey, historical, "env-1");

    const coldWakeOnly: ChatConversationDetail = {
      conversation: {
        id: "conv-wake",
        userId: "user-1",
        workspaceId: "ws-1",
        type: "agent_session",
        title: "",
        createdAt: "2026-11-28T00:00:00Z",
        updatedAt: "2026-11-28T00:01:00Z",
      },
      messages: [
        { id: "msg-wake-u", conversationId: "conv-wake", role: "user", text: "wake follow-up", turnId: "turn-wake", createdAt: "2026-11-28T00:01:00Z", deliveredAt: "2026-11-28T00:01:00Z" },
      ],
      turns: [
        { id: "turn-wake", conversationId: "conv-wake", workspaceId: "ws-1", userId: "user-1", messageId: "msg-wake-u", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha-wake", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-28T00:01:00Z", updatedAt: "2026-11-28T00:01:00Z" },
      ],
      events: [{ cursor: 1, sequence: 1, turnId: "turn-wake", type: "turn.accepted", data: { status: "queued" }, occurredAt: "2026-11-28T00:01:00Z" }],
    };
    await core.saveConversationSnapshot(scopeKey, coldWakeOnly, "env-1");

    const hydrated = await core.hydrateConversation(scopeKey, "ws-1", "conv-wake");
    expect(hydrated?.detail.messages.map((m) => m.id)).toEqual(["msg-0", "msg-1", "msg-wake-u"]);
    expect(hydrated?.detail.messages[1]?.text).toBe("message-1");
    expect(hydrated?.detail.conversation.title).toBe("Title conv-wake");
    expect(hydrated?.detail.history?.snapshotCursor).toBe(30);
    expect(hydrated?.detail.history?.pageMessageIds).toEqual(["msg-0", "msg-1", "msg-wake-u"]);
  });

  it("heals legacy out-of-order unpaged IndexedDB snapshots on hydrateConversation", async () => {
    const backend = new MemoryStoreBackend();
    const core = new LocalChatStoreCore(backend);
    const scopeKey = buildScopeKey("ws-1", "cloud");

    await backend.put(STORE_CONVERSATION_SNAPSHOTS, {
      snapshotKey: buildSnapshotKey(scopeKey, "conv-legacy"),
      scopeKey,
      workspaceId: "ws-1",
      environmentKey: "cloud",
      conversationId: "conv-legacy",
      projectionSchemaVersion: PROJECTION_SCHEMA_VERSION,
      watermarkCursor: 10,
      detail: {
        conversation: {
          id: "conv-legacy",
          userId: "user-1",
          workspaceId: "ws-1",
          type: "agent_session",
          title: "Legacy",
          createdAt: "2026-11-28T06:00:00Z",
          updatedAt: "2026-11-28T19:00:00Z",
        },
        messages: [
          { id: "m-u1", conversationId: "conv-legacy", role: "user", text: "first Q", turnId: "t-1", createdAt: "2026-11-28T18:43:00Z" },
          { id: "m-u2", conversationId: "conv-legacy", role: "user", text: "second Q", turnId: "t-2", createdAt: "2026-11-28T19:48:00Z" },
          { id: "m-a0", conversationId: "conv-legacy", role: "assistant", text: "init A", turnId: "t-0", createdAt: "2026-11-28T06:11:00Z" },
          { id: "m-a1", conversationId: "conv-legacy", role: "assistant", text: "first A", turnId: "t-1", createdAt: "2026-11-28T18:43:15Z" },
        ],
        turns: [
          { id: "t-1", conversationId: "conv-legacy", workspaceId: "ws-1", userId: "user-1", messageId: "m-u1", personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha1", status: "queued", revision: 1, nextEventSequence: 1, createdAt: "2026-11-28T18:43:00Z", updatedAt: "2026-11-28T18:43:15Z" },
        ],
        events: [],
      } satisfies ChatConversationDetail,
      approxBytes: 1024,
      lastAccessedAt: 1000,
      updatedAt: 1000,
    });

    const hydrated = await core.hydrateConversation(scopeKey, "ws-1", "conv-legacy");
    expect(hydrated?.detail.messages.map((m) => m.id)).toEqual(["m-a0", "m-u1", "m-a1", "m-u2"]);
    expect(hydrated?.detail.turns?.[0]?.status).toBe("succeeded");
  });

  it("keeps cached snapshots across repeated saves on the same environmentId and only clears on environmentId change", async () => {
    const core = new LocalChatStoreCore(new MemoryStoreBackend(), () => 1000);
    const scopeKey = "ws-1\0cloud";
    await core.saveConversationSnapshot(scopeKey, makeDetail({ id: "conv-a" }), "env-stable");
    await core.saveConversationSnapshot(scopeKey, makeDetail({ id: "conv-b" }), "env-stable");
    expect(await core.hydrateConversation(scopeKey, "ws-1", "conv-a")).toBeDefined();
    expect(await core.hydrateConversation(scopeKey, "ws-1", "conv-b")).toBeDefined();

    await core.saveConversationSnapshot(scopeKey, makeDetail({ id: "conv-c" }), "env-rebuilt");
    expect(await core.hydrateConversation(scopeKey, "ws-1", "conv-a")).toBeUndefined();
    expect(await core.hydrateConversation(scopeKey, "ws-1", "conv-b")).toBeUndefined();
    expect(await core.hydrateConversation(scopeKey, "ws-1", "conv-c")).toBeDefined();
  });

  it("hydrates snapshots even when cold read takes longer than 80ms", async () => {
    const core = new LocalChatStoreCore(new MemoryStoreBackend(), () => 1000);
    const scopeKey = "ws-1\0cloud";
    await core.saveConversationSnapshot(scopeKey, makeDetail({ id: "conv-slow" }), "env-1");
    const origHydrate = core.hydrateConversation.bind(core);
    vi.spyOn(core, "hydrateConversation").mockImplementation(async (...args) => {
      await new Promise((resolve) => setTimeout(resolve, 150));
      return origHydrate(...args);
    });
    const client = new LocalChatStoreClient("user-1", core);
    const hydrated = await client.hydrateConversation(scopeKey, "ws-1", "conv-slow");
    expect(hydrated?.detail.conversation.id).toBe("conv-slow");
  });

  it("retains the latest failed retry turn and its source user message under extreme fallback compaction", () => {
    const oversizedDetail = makeDetail({
      snapshotCursor: 20,
      messages: [
        { id: "m-old", conversationId: "conv-1", role: "user", text: "老问题", turnId: "t-old", createdAt: "2026-11-28T09:00:00Z" },
        { id: "m-u-retry", conversationId: "conv-1", role: "user", text: "触发重试的问题", turnId: "t-fail-1", createdAt: "2026-11-28T10:00:00Z" },
        { id: "m-sys-tail", conversationId: "conv-1", role: "system", text: "x".repeat(300_000), createdAt: "2026-11-28T10:00:05Z" },
      ],
      turns: [
        {
          id: "t-old", conversationId: "conv-1", workspaceId: "ws-1", userId: "user-1", messageId: "m-old",
          status: "succeeded", revision: 2, nextEventSequence: 3, personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha0",
          createdAt: "2026-11-28T09:00:00Z", updatedAt: "2026-11-28T09:00:10Z",
        },
        {
          id: "t-fail-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "user-1", messageId: "m-u-retry",
          status: "failed", revision: 2, nextEventSequence: 2, personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha1",
          createdAt: "2026-11-28T10:00:00Z", updatedAt: "2026-11-28T10:00:02Z",
        },
        {
          id: "t-fail-2", conversationId: "conv-1", workspaceId: "ws-1", userId: "user-1", messageId: "m-u-retry", retrySourceTurnId: "t-fail-1",
          status: "failed", revision: 2, nextEventSequence: 2, personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha2",
          createdAt: "2026-11-28T10:00:03Z", updatedAt: "2026-11-28T10:00:04Z",
        },
      ],
    });
    const compacted = compactSnapshotForStorage(oversizedDetail);
    expect(compacted.detail.turns?.at(-1)?.id).toBe("t-fail-2");
    expect(compacted.detail.messages.some((m) => m.id === "m-u-retry")).toBe(true);
    expect(compacted.detail.history?.pageMessageIds).toEqual(["m-u-retry", "m-sys-tail"]);
  });

  it("updates nextBefore to the retained window head on compaction and heals poisoned paged IndexedDB snapshots", async () => {
    const withOrdinals = makeDetail({
      id: "conv-ordinal-compact",
      messages: Array.from({ length: 80 }, (_, idx) => ({
        id: `m-${idx}`,
        ordinal: idx + 1,
        conversationId: "conv-ordinal-compact",
        role: idx % 2 === 0 ? "user" : "assistant",
        text: `text-${idx}`,
        createdAt: new Date(1_700_000_000_000 + idx * 1000).toISOString(),
      })),
    });
    const compacted = compactSnapshotForStorage(withOrdinals);
    expect(compacted.detail.history?.pageMessageIds[0]).toBe("m-30");
    expect(compacted.detail.history?.nextBefore).toEqual({ ordinal: 31, id: "m-30" });

    const backend = new MemoryStoreBackend();
    const core = new LocalChatStoreCore(backend);
    const scopeKey = buildScopeKey("ws-1", "cloud");
    await backend.put(STORE_CONVERSATION_SNAPSHOTS, {
      snapshotKey: buildSnapshotKey(scopeKey, "conv-poisoned-paged"),
      scopeKey,
      workspaceId: "ws-1",
      environmentKey: "cloud",
      conversationId: "conv-poisoned-paged",
      projectionSchemaVersion: PROJECTION_SCHEMA_VERSION,
      watermarkCursor: 20,
      detail: {
        conversation: {
          id: "conv-poisoned-paged",
          userId: "user-1",
          workspaceId: "ws-1",
          type: "agent_session",
          title: "Poisoned",
          createdAt: "2026-12-03T11:11:00Z",
          updatedAt: "2026-12-03T11:58:20Z",
        },
        messages: [
          { id: "u1", ordinal: 2, conversationId: "conv-poisoned-paged", role: "user", text: "11:11 Q", turnId: "t1", createdAt: "2026-12-03T11:11:00Z" },
          { id: "a1", ordinal: 3, conversationId: "conv-poisoned-paged", role: "assistant", text: "11:11 A", turnId: "t1", createdAt: "2026-12-03T11:11:10Z" },
          { id: "a2", ordinal: 5, conversationId: "conv-poisoned-paged", role: "assistant", text: "11:58 A", turnId: "t2", createdAt: "2026-12-03T11:58:20Z" },
          { id: "u2", ordinal: 4, conversationId: "conv-poisoned-paged", role: "user", text: "11:58 Q", turnId: "t2", createdAt: "2026-12-03T11:58:00Z" },
        ],
        turns: [
          {
            id: "t2", conversationId: "conv-poisoned-paged", workspaceId: "ws-1", userId: "user-1", messageId: "u2",
            status: "queued", revision: 1, nextEventSequence: 1, personalMemorySnapshotId: "", personalMemorySnapshotSha256: "", requestSha256: "sha2",
            createdAt: "2026-12-03T11:58:00Z", updatedAt: "2026-12-03T11:58:20Z",
          },
        ],
        events: [],
        history: {
          version: 1,
          snapshotCursor: 20,
          hasOlderMessages: false,
          hasNewerMessages: false,
          pageMessageIds: ["u1", "a1", "a2", "u2"],
          eventsComplete: true,
        },
      } satisfies ChatConversationDetail,
      approxBytes: 1024,
      lastAccessedAt: 1000,
      updatedAt: 1000,
    });
    const hydrated = await core.hydrateConversation(scopeKey, "ws-1", "conv-poisoned-paged");
    expect(hydrated?.detail.messages.map((m) => m.id)).toEqual(["u1", "a1", "u2", "a2"]);
    expect(hydrated?.detail.history?.pageMessageIds).toEqual(["u1", "a1", "u2", "a2"]);
    expect(hydrated?.detail.turns?.[0]?.status).toBe("succeeded");
  });

  it("deduplicates outbox optimistic message when SSE injects server message before turns list updates", () => {
    const mutation = createOutboxMutation({
      userId: "user-1",
      workspaceId: "ws-1",
      environmentKey: "cloud",
      conversationId: "conv-sse-outbox",
      kind: "turn",
      displayText: "sse race prompt",
      request: {
        workspaceId: "ws-1",
        conversationId: "conv-sse-outbox",
        text: "sse race prompt",
        idempotencyKey: "idem-sse",
        conversationType: "agent_session",
        environment: { kind: "cloud" },
      },
    });
    const base = makeDetail({ id: "conv-sse-outbox", messageCount: 1 });
    const sseInjectedBase: ChatConversationDetail = {
      ...base,
      messages: [
        ...base.messages,
        {
          id: "srv-sse-msg",
          conversationId: "conv-sse-outbox",
          role: "user",
          text: "sse race prompt",
          turnId: mutation.expectedTurnId,
          ordinal: 4,
          createdAt: "2026-12-03T12:00:00Z",
        },
      ],
      history: {
        ...base.history!,
        pageMessageIds: [...base.history!.pageMessageIds, "srv-sse-msg"],
      },
    };
    const result = overlayOutboxOnSnapshot(sseInjectedBase, [mutation], { cloudStopped: false });
    expect(result.detail?.messages.map((m) => m.id)).toEqual(["msg-0", "srv-sse-msg"]);
    expect(result.ackedKeys).toEqual(["idem-sse"]);
    expect(result.renderKeyByMessageId.get("srv-sse-msg")).toBe(mutation.clientRenderKey);
  });

  it("preserves permission_resolved events during snapshot compaction so resolved permissions never reappear", () => {
    const base = makeDetail({ id: "conv-perm-compact", messageCount: 2 });
    const detail: ChatConversationDetail = {
      ...base,
      turns: [
        {
          id: "turn-done",
          conversationId: "conv-perm-compact",
          workspaceId: "ws-1",
          userId: "user-1",
          messageId: "msg-0",
          personalMemorySnapshotId: "snap-1",
          personalMemorySnapshotSha256: "a".repeat(64),
          requestSha256: "b".repeat(64),
          status: "succeeded",
          revision: 2,
          nextEventSequence: 3,
          createdAt: "2026-12-03T12:00:00Z",
          updatedAt: "2026-12-03T12:00:05Z",
        },
      ],
      messages: [
        { ...base.messages[0]!, role: "user", turnId: "turn-done" },
        { ...base.messages[1]!, role: "assistant", turnId: "turn-done" },
      ],
      events: [
        {
          cursor: 1,
          sequence: 1,
          turnId: "turn-done",
          type: "agent.acp",
          occurredAt: "2026-12-03T12:00:01Z",
          data: { kind: "permission", permission: { id: "perm-1", title: "bash", options: [{ id: "allow", name: "Allow", kind: "allow_once" }] } },
        },
        {
          cursor: 2,
          sequence: 2,
          turnId: "turn-done",
          type: "agent.acp",
          occurredAt: "2026-12-03T12:00:02Z",
          data: { kind: "permission_resolved", status: "selected", permission: { id: "perm-1" } },
        },
      ],
    };
    const compacted = compactSnapshotForStorage(detail);
    const kinds = (compacted.detail.events ?? []).map((item) => (item.data as { kind?: string }).kind);
    expect(kinds).toEqual(["permission", "permission_resolved"]);
  });

  it("keeps the latest user prompt paired with a huge succeeded reply when compacting under byte limits", () => {
    const bigReply = "y".repeat(300_000);
    const detail = makeDetail({
      id: "conv-huge-pair",
      messages: [
        { id: "u-old", conversationId: "conv-huge-pair", role: "user", text: "old q", turnId: "turn-old", ordinal: 1, createdAt: "2026-12-03T12:00:00Z" },
        { id: "a-old", conversationId: "conv-huge-pair", role: "assistant", text: "old a", turnId: "turn-old", ordinal: 2, createdAt: "2026-12-03T12:00:01Z" },
        { id: "u-last", conversationId: "conv-huge-pair", role: "user", text: "用户最新提问", turnId: "turn-last", ordinal: 3, createdAt: "2026-12-03T12:00:02Z" },
        { id: "a-last", conversationId: "conv-huge-pair", role: "assistant", text: bigReply, turnId: "turn-last", ordinal: 4, createdAt: "2026-12-03T12:00:03Z" },
      ],
      turns: [
        {
          id: "turn-old",
          conversationId: "conv-huge-pair",
          workspaceId: "ws-1",
          userId: "user-1",
          messageId: "u-old",
          personalMemorySnapshotId: "",
          personalMemorySnapshotSha256: "",
          requestSha256: "",
          status: "succeeded",
          revision: 2,
          nextEventSequence: 2,
          createdAt: "2026-12-03T12:00:00Z",
          updatedAt: "2026-12-03T12:00:01Z",
        },
        {
          id: "turn-last",
          conversationId: "conv-huge-pair",
          workspaceId: "ws-1",
          userId: "user-1",
          messageId: "u-last",
          personalMemorySnapshotId: "",
          personalMemorySnapshotSha256: "",
          requestSha256: "",
          status: "succeeded",
          revision: 2,
          nextEventSequence: 2,
          createdAt: "2026-12-03T12:00:02Z",
          updatedAt: "2026-12-03T12:00:03Z",
        },
      ],
      events: [
        { cursor: 1, sequence: 1, turnId: "turn-last", type: "tool.activity", data: { big: "z".repeat(200_000) }, occurredAt: "2026-12-03T12:00:02Z" },
      ],
    });
    const compacted = compactSnapshotForStorage(detail);
    expect(compacted.detail.messages.map((m) => m.id)).toEqual(["u-last", "a-last"]);
    expect(compacted.detail.history?.pageMessageIds).toEqual(["u-last", "a-last"]);
  });
});

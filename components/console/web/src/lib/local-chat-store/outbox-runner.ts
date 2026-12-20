import { ApiClientError } from "../../api/errors";
import { HTTPClientError } from "../http-error";
import type { ChatConversationDetail } from "../types";
import type { LocalChatStoreClient } from "./client";
import type { SerializedSendRequest, StoredOutboxMutation } from "./protocol";

const RETRY_BACKOFF_MS = [500, 1_000, 2_000, 5_000];

export type OutboxDispatchFn = (request: SerializedSendRequest) => Promise<ChatConversationDetail>;

export interface OutboxRunnerCallbacks {
  onMutationUpdated?: (item: StoredOutboxMutation) => void;
  onServerAccepted?: (item: StoredOutboxMutation, detail: ChatConversationDetail) => Promise<void> | void;
}

function errorStatusAndCode(error: unknown): { status?: number; code?: string; message: string } {
  if (error instanceof HTTPClientError || error instanceof ApiClientError) {
    return { status: error.status, code: error.code, message: error.message };
  }
  if (error && typeof error === "object") {
    const record = error as { status?: unknown; code?: unknown; message?: unknown };
    return {
      status: typeof record.status === "number" ? record.status : undefined,
      code: typeof record.code === "string" ? record.code : undefined,
      message: typeof record.message === "string" ? record.message : "Request failed",
    };
  }
  return { message: error instanceof Error ? error.message : String(error) };
}

function isRetryableSendError(error: unknown): boolean {
  const { status, code } = errorStatusAndCode(error);
  if (code === "chat.sandbox_recovery_required") return false;
  if (status === undefined || status === 0) return true;
  if (status === 408 || status === 429 || status === 502 || status === 503 || status === 504) {
    return code !== "chat.sandbox_recovery_required";
  }
  return false;
}

function computeBackoffMs(attempt: number): number {
  const index = Math.min(Math.max(attempt - 1, 0), RETRY_BACKOFF_MS.length - 1);
  return RETRY_BACKOFF_MS[index]!;
}

export class OutboxRunner {
  private flushing = false;
  private rerunRequested = false;
  private retryTimer: ReturnType<typeof setTimeout> | undefined;
  private disposed = false;

  constructor(
    private readonly store: LocalChatStoreClient,
    private readonly scopeKey: string,
    private readonly dispatchFn: OutboxDispatchFn,
    private readonly callbacks: OutboxRunnerCallbacks = {},
    private readonly now: () => number = Date.now,
  ) {
    if (typeof window !== "undefined") {
      window.addEventListener("online", this.handleOnline);
    }
  }

  private handleOnline = () => {
    void this.flush();
  };

  dispose(): void {
    this.disposed = true;
    if (this.retryTimer !== undefined) {
      clearTimeout(this.retryTimer);
      this.retryTimer = undefined;
    }
    if (typeof window !== "undefined") {
      window.removeEventListener("online", this.handleOnline);
    }
  }

  async flush(): Promise<void> {
    if (this.disposed) return;
    if (this.flushing) {
      this.rerunRequested = true;
      return;
    }
    this.flushing = true;
    try {
      const nav = typeof navigator !== "undefined" ? navigator : undefined;
      if (nav?.locks?.request) {
        await nav.locks.request(`fusion-skybot-outbox:${this.scopeKey}`, () => this.flushLoop());
      } else {
        await this.flushLoop();
      }
    } finally {
      this.flushing = false;
      if (this.rerunRequested && !this.disposed) {
        this.rerunRequested = false;
        void this.flush();
      }
    }
  }

  private async flushLoop(): Promise<void> {
    const items = await this.store.listOutbox(this.scopeKey);
    if (!items.length || this.disposed) return;

    const blockedConversations = new Set<string>();
    let earliestRetryAt: number | undefined;
    const currentNow = this.now();

    for (const item of items) {
      if (this.disposed) return;
      if (blockedConversations.has(item.conversationId)) continue;

      if (item.status === "failed" || item.status === "server_waking") {
        blockedConversations.add(item.conversationId);
        continue;
      }
      if (item.status === "retry_scheduled" && item.nextRetryAt > currentNow) {
        blockedConversations.add(item.conversationId);
        earliestRetryAt = earliestRetryAt === undefined ? item.nextRetryAt : Math.min(earliestRetryAt, item.nextRetryAt);
        continue;
      }

      const delivered = await this.processItem(item);
      if (!delivered) {
        blockedConversations.add(item.conversationId);
        const updated = (await this.store.listOutbox(this.scopeKey, item.conversationId)).find(
          (candidate) => candidate.idempotencyKey === item.idempotencyKey,
        );
        if (updated?.status === "retry_scheduled") {
          earliestRetryAt = earliestRetryAt === undefined ? updated.nextRetryAt : Math.min(earliestRetryAt, updated.nextRetryAt);
        }
      }
    }

    if (earliestRetryAt !== undefined && !this.disposed) {
      const delay = Math.max(50, earliestRetryAt - this.now());
      if (this.retryTimer !== undefined) clearTimeout(this.retryTimer);
      this.retryTimer = setTimeout(() => {
        this.retryTimer = undefined;
        void this.flush();
      }, delay);
    }
  }

  private async processItem(item: StoredOutboxMutation): Promise<boolean> {
    const submitting: StoredOutboxMutation = {
      ...item,
      status: "submitting",
      updatedAt: this.now(),
    };
    await this.store.putOutbox(submitting);
    this.callbacks.onMutationUpdated?.(submitting);

    try {
      const detail = await this.dispatchFn(item.request);
      const acceptedTurnId = detail.turns?.at(-1)?.id ?? item.expectedTurnId;
      const acceptedMsgId = detail.messages?.at(-1)?.id;
      const accepted: StoredOutboxMutation = {
        ...submitting,
        conversationId: detail.conversation.id,
        expectedTurnId: acceptedTurnId,
        acceptedMessageId: acceptedMsgId,
        status: "server_waking",
        updatedAt: this.now(),
      };
      await this.store.ackOutbox(this.scopeKey, item.conversationId, [item.idempotencyKey]);
      await this.callbacks.onServerAccepted?.(accepted, detail);
      return true;
    } catch (error) {
      const info = errorStatusAndCode(error);
      const now = this.now();
      if (isRetryableSendError(error)) {
        const attempts = item.attemptCount + 1;
        const retryAt = now + computeBackoffMs(attempts);
        const scheduled: StoredOutboxMutation = {
          ...submitting,
          status: "retry_scheduled",
          attemptCount: attempts,
          nextRetryAt: retryAt,
          failureCode: info.code,
          failureMessage: info.message,
          updatedAt: now,
        };
        await this.store.putOutbox(scheduled);
        this.callbacks.onMutationUpdated?.(scheduled);
        return false;
      }
      const failed: StoredOutboxMutation = {
        ...submitting,
        status: "failed",
        failureCode: info.code,
        failureMessage: info.message,
        updatedAt: now,
      };
      await this.store.putOutbox(failed);
      this.callbacks.onMutationUpdated?.(failed);
      return false;
    }
  }
}

import { describe, expect, it } from "vitest";
import {
  classifyMainInputErrorCode,
  deriveColdConversationGate,
  evaluatePendingUploadTransition,
  reduceQueueEditState,
  reduceWorkModeState,
  type WorkModeEvent,
  type WorkModeMachineState,
} from "./workspace-chat-state-machine";

function createLCG(seed: number) {
  let s = seed >>> 0;
  return () => {
    s = (Math.imul(1664525, s) + 1013904223) >>> 0;
    return s;
  };
}

describe("workspace-chat-state-machine DST", () => {
  it("preserves cold hydration gating invariants across randomized inputs", () => {
    const rand = createLCG(20261208);
    for (let i = 0; i < 200; i++) {
      const assistant = (rand() & 1) === 1;
      const threadChat = (rand() & 1) === 1;
      const requestedConversationType = (rand() & 1) === 1 ? "agent_session" : "assistant_chat";
      const executionEnvironmentKind = (rand() & 1) === 1 ? "cloud" : "local";
      const conversationId = (rand() & 1) === 1 ? "conv-1" : "";
      const hasEffectiveDetail = (rand() & 1) === 1;
      const viewingPast = (rand() & 1) === 1;
      const identityPending = (rand() & 1) === 1;
      const localSyncHydrating = (rand() & 1) === 1;
      const queryPending = (rand() & 1) === 1;
      const queryError = (rand() & 1) === 1;
      const coldRecoverableError = (rand() & 1) === 1;
      const resourceAccessError = (rand() & 1) === 1;
      const conversationNotFound = (rand() & 1) === 1;
      const invalidThreadConversation = (rand() & 1) === 1;

      const gate = deriveColdConversationGate({
        assistant,
        threadChat,
        requestedConversationType,
        executionEnvironmentKind,
        conversationId,
        hasEffectiveDetail,
        viewingPast,
        identityPending,
        localSyncHydrating,
        queryPending,
        queryError,
        coldRecoverableError,
        resourceAccessError,
        conversationNotFound,
        invalidThreadConversation,
      });

      if (gate.coldHydrationPending) {
        expect(gate.isPending).toBe(true);
        expect(gate.localSyncExpected).toBe(true);
        expect(hasEffectiveDetail).toBe(false);
        if (!conversationNotFound && !invalidThreadConversation) {
          expect(gate.isError).toBe(false);
        }
      }
      if (conversationNotFound || invalidThreadConversation) {
        expect(gate.isError).toBe(true);
      }
    }
  });

  it("drives pending upload state machine cleanly across scope shifts and readiness", () => {
    expect(evaluatePendingUploadTransition({
      pendingUploadSend: undefined,
      currentScope: "s1",
      pendingUploadCount: 0,
      blockedUploadCount: 0,
      cloudEnvironmentReady: true,
      conversationId: "c1",
      conversationConfirmed: true,
      preparationVerifiedReady: true,
    })).toBe("noop");

    expect(evaluatePendingUploadTransition({
      pendingUploadSend: { scope: "s1", fallbackScope: "s2" },
      currentScope: "s2",
      pendingUploadCount: 1,
      blockedUploadCount: 0,
      cloudEnvironmentReady: false,
      conversationId: "",
      conversationConfirmed: false,
      preparationVerifiedReady: false,
    })).toBe("noop");

    expect(evaluatePendingUploadTransition({
      pendingUploadSend: { scope: "s1", fallbackScope: "s2" },
      currentScope: "s3",
      pendingUploadCount: 0,
      blockedUploadCount: 0,
      cloudEnvironmentReady: true,
      conversationId: "",
      conversationConfirmed: false,
      preparationVerifiedReady: false,
    })).toBe("clear_scope_mismatch");

    expect(evaluatePendingUploadTransition({
      pendingUploadSend: { scope: "s1" },
      currentScope: "s1",
      pendingUploadCount: 0,
      blockedUploadCount: 1,
      cloudEnvironmentReady: true,
      conversationId: "",
      conversationConfirmed: false,
      preparationVerifiedReady: false,
    })).toBe("clear_blocked_upload");

    expect(evaluatePendingUploadTransition({
      pendingUploadSend: { scope: "s1" },
      currentScope: "s1",
      pendingUploadCount: 0,
      blockedUploadCount: 0,
      cloudEnvironmentReady: true,
      conversationId: "c1",
      conversationConfirmed: true,
      preparationVerifiedReady: false,
    })).toBe("wait_environment");

    expect(evaluatePendingUploadTransition({
      pendingUploadSend: { scope: "s1" },
      currentScope: "s1",
      pendingUploadCount: 0,
      blockedUploadCount: 0,
      cloudEnvironmentReady: true,
      conversationId: "c1",
      conversationConfirmed: true,
      preparationVerifiedReady: true,
    })).toBe("dispatch_send");
  });

  it("simulates randomized workMode transition sequences while preserving dirty lock", () => {
    const rand = createLCG(991122);
    const scopes = ["ws1\u0000c1\u0000r1", "ws1\u0000c2\u0000r1"];
    const modes: Array<"default" | "plan"> = ["default", "plan"];
    let state: WorkModeMachineState = { scope: scopes[0], dirty: false, mode: "default" };

    for (let step = 0; step < 250; step++) {
      const kind = rand() % 3;
      const scopeBefore = state.scope;
      const dirtyBefore = state.dirty;
      const modeBefore = state.mode;
      let event: WorkModeEvent;
      if (kind === 0) {
        event = { type: "sync_from_server", scope: scopes[rand() % scopes.length], recoveredMode: modes[rand() % 2] };
      } else if (kind === 1) {
        event = { type: "user_select", mode: modes[rand() % 2] };
      } else {
        event = { type: "capability_disabled" };
      }
      state = reduceWorkModeState(state, event);

      if (event.type === "sync_from_server" && event.scope === scopeBefore && dirtyBefore) {
        expect(state.mode).toBe(modeBefore);
        expect(state.dirty).toBe(true);
      }
      if (event.type === "sync_from_server" && event.scope !== scopeBefore) {
        expect(state.dirty).toBe(false);
        expect(state.mode).toBe(event.recoveredMode);
      }
      if (event.type === "capability_disabled") {
        expect(state.mode).toBe("default");
      }
    }
  });

  it("handles queue edit reducer and main-input error classification", () => {
    let q = reduceQueueEditState(
      { scopeKey: "", editingTurnId: "", editingTurnText: "" },
      { type: "sync_server", scopeKey: "s1/t1", editingTurnId: "t1", text: "draft" },
    );
    expect(q.editingTurnId).toBe("t1");
    q = reduceQueueEditState(q, { type: "text_change", text: "edited" });
    expect(q.editingTurnText).toBe("edited");
    q = reduceQueueEditState(q, { type: "clear" });
    expect(q.editingTurnId).toBe("");

    expect(classifyMainInputErrorCode("chat.conflict", true)).toBe("chat.mainInput.historyPending");
    expect(classifyMainInputErrorCode("chat.conflict", false)).toBeUndefined();
    expect(classifyMainInputErrorCode("chat.main_input.unsupported", false)).toBe("chat.mainInput.unsupported");
  });

  it("prioritizes mainInputError over generic chat.conflict in deriveSendErrorPresentation", async () => {
    const { deriveSendErrorPresentation } = await import("./workspace-chat-recovery");
    const { HTTPClientError } = await import("../../lib/http-error");
    const presented = deriveSendErrorPresentation({
      sendError: new HTTPClientError(409, "chat.conflict", "paused"),
      dispatchError: null,
      mainHistoryPaused: true,
      hasTeamSelection: false,
      t: ((key: string) => key) as never,
    });
    expect(presented.message).toBe("chat.mainInput.historyPending");
  });
});

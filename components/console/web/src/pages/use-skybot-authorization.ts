import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useConsoleStateGuard } from "../components/console-state-provider";
import { personalEnvironmentKey } from "../lib/console-state/query-registry";
import type { SkybotSubscriptionStatus } from "../api/generated/models";
import { LocalizedError } from "../lib/i18n-errors";
import {
  type CallbackSubscriptionProvider, publishSubscriptionState, readyAuthorizationEnvironment, requestSubscription,
  submitSubscriptionCallback, subscriptionAuthorizationURL, type SubscriptionProvider, validSubscriptionCallbackURL,
  waitForAuthorizationPoll,
} from "../lib/skybot-subscriptions";

export type AuthorizationState = {
  provider: SubscriptionProvider;
  phase: "sandbox" | "login" | "waiting" | "submitting" | "canceling";
  authorizationUrl?: string;
  userCode?: string;
};

type Attempt = {
  provider: SubscriptionProvider;
  controller: AbortController;
  cancelRequested?: boolean;
  submitting?: boolean;
  finish?: (value: SkybotSubscriptionStatus) => void;
};

const signInTimeout = 15 * 60_000;

function openExternalAuthorization(url: string) {
  window.open(url, "_blank", "noopener,noreferrer");
}

function waitForCallbackCompletion(operation: Attempt, signal: AbortSignal, timeoutMs: number): Promise<SkybotSubscriptionStatus> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) {
      reject(signal.reason);
      return;
    }
    const timer = window.setTimeout(() => {
      cleanup();
      reject(new LocalizedError("connectors.skybot.authorizationFailed"));
    }, timeoutMs);
    function onAbort() {
      cleanup();
      reject(signal.reason);
    }
    function cleanup() {
      window.clearTimeout(timer);
      signal.removeEventListener("abort", onAbort);
      operation.finish = undefined;
    }
    operation.finish = value => {
      cleanup();
      resolve(value);
    };
    signal.addEventListener("abort", onAbort, { once: true });
  });
}

async function startProviderAuthorization(
  operation: Attempt,
  workspaceId: string,
  signal: AbortSignal,
  update: (state: AuthorizationState) => void,
) {
  const { provider } = operation;
  const deadline = Date.now() + signInTimeout;
  const status = () => requestSubscription(workspaceId, provider, "status", signal);
  let value = await requestSubscription(workspaceId, provider, "login", AbortSignal.timeout(30_000));
  let opened = false;
  while (value.state === "pending" && Date.now() < deadline) {
    signal.throwIfAborted();
    if (!opened && value.authorizationUrl) {
      const url = subscriptionAuthorizationURL(provider, value.authorizationUrl);
      if (!url) throw new LocalizedError("connectors.skybot.authorizationInvalidPage");
      opened = true;
      update({ provider, phase: "waiting", authorizationUrl: url, userCode: value.userCode });
      openExternalAuthorization(url);
      if (provider !== "qwen") return waitForCallbackCompletion(operation, signal, Math.max(1, deadline - Date.now()));
    }
    await waitForAuthorizationPoll(signal, 2_000);
    value = await status();
  }
  if (value.state !== "connected") throw new LocalizedError("connectors.skybot.authorizationFailed");
  return value;
}

export function useSkybotAuthorization(workspaceId: string, userId: string) {
  const client = useQueryClient();
  const assertCurrent = useConsoleStateGuard();
  const attempt = useRef<Attempt>(undefined);
  const [state, setState] = useState<AuthorizationState>();
  const [failure, setFailure] = useState<{ provider: SubscriptionProvider; error: unknown }>();
  const [callbackError, setCallbackError] = useState<unknown>();

  useEffect(() => () => {
    const current = attempt.current;
    attempt.current = undefined;
    current?.controller.abort();
  }, []);

  const publish = (value: SkybotSubscriptionStatus) => publishSubscriptionState(client, workspaceId, userId, value, assertCurrent);
  const disconnect = useMutation({
    mutationFn: (provider: SubscriptionProvider) => requestSubscription(workspaceId, provider, "logout", AbortSignal.timeout(30_000)),
    onSuccess: publish,
    retry: false,
  });

  async function run(provider: SubscriptionProvider) {
    if (attempt.current) return;
    disconnect.reset();
    setFailure(undefined);
    setCallbackError(undefined);
    const operation: Attempt = { provider, controller: new AbortController() };
    attempt.current = operation;
    const { signal } = operation.controller;
    const owned = () => attempt.current === operation;
    const update = (next: AuthorizationState) => { if (owned() && !signal.aborted) setState(next); };
    let loginStarted = false;
    let error: unknown;
    try {
      update({ provider, phase: "sandbox" });
      await readyAuthorizationEnvironment(userId, signal);
      update({ provider, phase: "login" });
      assertCurrent();
      signal.throwIfAborted();
      loginStarted = true;
      const connected = await startProviderAuthorization(operation, workspaceId, signal, update);
      if (owned()) await publish(connected);
    } catch (cause) {
      if (!signal.aborted) error = cause;
      if (loginStarted && owned()) {
        try {
          assertCurrent();
          const value = await requestSubscription(workspaceId, provider, "cancel", AbortSignal.timeout(15_000));
          if (owned()) await publish(value);
          if (value.state === "connected") error = undefined;
        } catch (cancelError) {
          if (operation.cancelRequested) error = cancelError;
        }
      }
    } finally {
      if (owned()) {
        attempt.current = undefined;
        void client.invalidateQueries({ queryKey: personalEnvironmentKey(userId) });
        setState(undefined);
        setCallbackError(undefined);
        if (error) setFailure({ provider, error });
      }
    }
  }

  async function submitCallback(rawUrl: string): Promise<boolean> {
    const current = attempt.current;
    if (!current || current.provider === "qwen" || current.controller.signal.aborted || current.submitting) return false;
    const provider: CallbackSubscriptionProvider = current.provider;
    const validUrl = validSubscriptionCallbackURL(provider, rawUrl);
    if (!validUrl) {
      setCallbackError(new LocalizedError("connectors.skybot.callbackInvalid"));
      return false;
    }
    current.submitting = true;
    setCallbackError(undefined);
    setState(previous => previous && { ...previous, phase: "submitting" });
    try {
      assertCurrent();
      const value = await submitSubscriptionCallback(workspaceId, provider, validUrl, current.controller.signal);
      if (attempt.current !== current || current.controller.signal.aborted) return false;
      if (value.state !== "connected") throw new LocalizedError("connectors.skybot.authorizationFailed");
      current.finish?.(value);
      return true;
    } catch (cause) {
      if (attempt.current === current && !current.controller.signal.aborted) {
        setState(previous => previous && { ...previous, phase: "waiting" });
        setCallbackError(cause);
      }
      return false;
    } finally {
      current.submitting = false;
    }
  }

  function clearCallbackError() {
    setCallbackError(undefined);
  }

  function cancel() {
    const current = attempt.current;
    if (!current) return;
    current.cancelRequested = true;
    setCallbackError(undefined);
    current.controller.abort();
    setState(previous => previous && { provider: previous.provider, phase: "canceling" });
  }

  return { state, failure, callbackError, run, cancel, submitCallback, clearCallbackError, disconnect };
}

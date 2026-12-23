import { useEffect, useSyncExternalStore } from "react";
import type { QueryClient } from "@tanstack/react-query";
import { agentEnvironmentState } from "./agent-environment-readiness";
import { currentExecutionEnvironment, type ExecutionEnvironment } from "./execution-environment";
import type { DevelopmentEnvironment, SandboxRuntimeCatalog } from "./types";

const SANDBOX_WAIT_TIMEOUT_MS = 120_000;
const SANDBOX_POLL_INTERVAL_MS = 500;
const POST_WAKE_RETRY_DELAYS_MS = [250, 500, 1000] as const;

export type SandboxWakeTransport = {
  listDevelopmentEnvironments: () => Promise<DevelopmentEnvironment[]>;
  createDevelopmentEnvironment: (input: {
    name: string;
    size: string;
    imageTemplateId: string;
    idleTimeoutMinutes: number | null;
    configurationWorkspaceId?: string;
  }) => Promise<DevelopmentEnvironment>;
  startDevelopmentEnvironment: (id: string) => Promise<DevelopmentEnvironment>;
  getSandboxRuntimeOptions: () => Promise<SandboxRuntimeCatalog>;
};

class SandboxRecoveryBlockedError extends Error {
  constructor() {
    super("Personal sandbox requires recovery");
  }
}

let activeWakeCount = 0;
let inFlightWake: Promise<DevelopmentEnvironment | undefined> | null = null;
const wakeListeners = new Set<() => void>();
const environmentListeners = new Set<(environments: DevelopmentEnvironment[]) => void>();

function notifyWakeListeners() {
  for (const listener of wakeListeners) listener();
}

function notifyEnvironmentListeners(environments: DevelopmentEnvironment[]) {
  for (const listener of environmentListeners) listener(environments);
}

function subscribeWakeActive(listener: () => void) {
  wakeListeners.add(listener);
  return () => {
    wakeListeners.delete(listener);
  };
}

function getWakeActiveSnapshot() {
  return activeWakeCount > 0;
}

/** 订阅自动拉起状态，并在唤醒/轮询期间实时同步个人云电脑缓存快照。 */
export function useCloudSandboxWakeActive(queryClient?: QueryClient): boolean {
  const active = useSyncExternalStore(subscribeWakeActive, getWakeActiveSnapshot, getWakeActiveSnapshot);
  useEffect(() => {
    if (!queryClient) return undefined;
    const listener = (environments: DevelopmentEnvironment[]) => {
      try {
        queryClient.setQueriesData<DevelopmentEnvironment[]>(
          { queryKey: ["personal-development-environment"] },
          environments,
        );
      } catch {
        /* 作用域已失效时忽略缓存更新 */
      }
    };
    environmentListeners.add(listener);
    return () => {
      environmentListeners.delete(listener);
    };
  }, [queryClient]);
  return active;
}

function isSleepingCloudSandboxError(error: unknown): boolean {
  if (!error || typeof error !== "object" || !("code" in error)) return false;
  const code = (error as { code?: unknown }).code;
  return (
    code === "chat.agent_server_unavailable"
    || code === "chat.sandbox_waking"
    || code === "chat.session_files_unavailable"
  );
}

function isRecoveringEnvironment(environment: DevelopmentEnvironment | undefined): boolean {
  return Boolean(
    environment
      && (environment.deletedAt
        || ["deleted", "recovery_failed", "legacy_unrecoverable"].includes(environment.status)),
  );
}

function pickPrimaryEnvironment(list: DevelopmentEnvironment[]): DevelopmentEnvironment | undefined {
  return list.find((item) => !item.deletedAt && item.status !== "deleted") ?? list[0];
}

function needsStart(env: DevelopmentEnvironment): boolean {
  return env.desiredState === "stopped" || env.status === "stopped" || ["failed", "succeeded"].includes(env.status);
}

function waitMs(ms: number, signal?: AbortSignal): Promise<void> {
  if (signal?.aborted) {
    return Promise.reject(new DOMException("Aborted", "AbortError"));
  }
  return new Promise<void>((resolve, reject) => {
    const onAbort = () => {
      clearTimeout(timer);
      reject(new DOMException("Aborted", "AbortError"));
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}

function raceWithAbort<T>(promise: Promise<T>, signal?: AbortSignal): Promise<T> {
  if (!signal) return promise;
  if (signal.aborted) {
    return Promise.reject(new DOMException("Aborted", "AbortError"));
  }
  return new Promise<T>((resolve, reject) => {
    const onAbort = () => reject(new DOMException("Aborted", "AbortError"));
    signal.addEventListener("abort", onAbort, { once: true });
    promise.then(
      (value) => {
        signal.removeEventListener("abort", onAbort);
        resolve(value);
      },
      (err) => {
        signal.removeEventListener("abort", onAbort);
        reject(err);
      },
    );
  });
}

async function ensureCloudSandboxReadyWithTransport(
  transport: SandboxWakeTransport,
  options: {
    current?: DevelopmentEnvironment;
    hasCurrent?: boolean;
    onUpdated?: () => Promise<unknown> | void;
    signal?: AbortSignal;
    workspaceId?: string;
  } = {},
): Promise<DevelopmentEnvironment | undefined> {
  const { onUpdated, signal, workspaceId } = options;
  let initial = options.current;
  if (!options.hasCurrent) {
    const initialList = await transport.listDevelopmentEnvironments();
    notifyEnvironmentListeners(initialList);
    initial = pickPrimaryEnvironment(initialList);
  }
  if (isRecoveringEnvironment(initial)) {
    throw new SandboxRecoveryBlockedError();
  }
  if (agentEnvironmentState(initial, false, false) === "ready") {
    return initial;
  }

  let triggeredWake = false;
  if (!initial) {
    const catalog = await transport.getSandboxRuntimeOptions();
    const imageTemplateId = catalog.development.defaultImageId || catalog.development.images[0]?.id || "";
    const size = catalog.development.defaultSizeId || catalog.development.sizes[0]?.id || "";
    const created = await transport.createDevelopmentEnvironment({
      name: "Personal Agent Sandbox",
      size,
      imageTemplateId,
      idleTimeoutMinutes: 60,
      ...(workspaceId ? { configurationWorkspaceId: workspaceId } : {}),
    });
    notifyEnvironmentListeners([created]);
    triggeredWake = true;
  } else if (needsStart(initial)) {
    const started = await transport.startDevelopmentEnvironment(initial.id);
    notifyEnvironmentListeners([started]);
    triggeredWake = true;
  }

  await onUpdated?.();
  const deadline = Date.now() + SANDBOX_WAIT_TIMEOUT_MS;
  while (Date.now() < deadline) {
    if (signal?.aborted) {
      throw new DOMException("Aborted", "AbortError");
    }
    const list = await transport.listDevelopmentEnvironments();
    notifyEnvironmentListeners(list);
    const env = pickPrimaryEnvironment(list);
    if (isRecoveringEnvironment(env)) {
      throw new SandboxRecoveryBlockedError();
    }
    if (agentEnvironmentState(env, false, false) === "ready") {
      await onUpdated?.();
      return env;
    }
    if (env && !triggeredWake && needsStart(env)) {
      const started = await transport.startDevelopmentEnvironment(env.id);
      notifyEnvironmentListeners([started]);
      triggeredWake = true;
      await onUpdated?.();
    } else if (triggeredWake && (!env || env.desiredState === "stopped" || env.status === "stopped" || env.status === "failed")) {
      throw new Error("Personal sandbox stopped or failed before becoming ready");
    }
    await waitMs(SANDBOX_POLL_INTERVAL_MS, signal);
  }
  throw new Error("Personal sandbox did not become ready in time");
}

function getOrStartSharedWake(
  transport: SandboxWakeTransport,
  options: { current?: DevelopmentEnvironment; hasCurrent?: boolean; workspaceId?: string } = {},
): Promise<DevelopmentEnvironment | undefined> {
  if (!inFlightWake) {
    inFlightWake = ensureCloudSandboxReadyWithTransport(transport, {
      current: options.current,
      hasCurrent: options.hasCurrent,
      workspaceId: options.workspaceId,
    }).finally(() => {
      inFlightWake = null;
    });
  }
  return inFlightWake;
}

/** 共享单飞唤醒个人云电脑，按调用方 signal 支持独立取消，并同步活跃唤醒状态。 */
export async function ensureCloudSandboxReadySharedWithTransport(
  transport: SandboxWakeTransport,
  options: {
    current?: DevelopmentEnvironment;
    hasCurrent?: boolean;
    onUpdated?: () => Promise<unknown> | void;
    signal?: AbortSignal;
    workspaceId?: string;
  } = {},
): Promise<DevelopmentEnvironment | undefined> {
  if (options.signal?.aborted) {
    throw new DOMException("Aborted", "AbortError");
  }
  if (options.hasCurrent && isRecoveringEnvironment(options.current)) {
    throw new SandboxRecoveryBlockedError();
  }
  if (options.hasCurrent && agentEnvironmentState(options.current, false, false) === "ready") {
    return options.current;
  }

  activeWakeCount += 1;
  notifyWakeListeners();
  try {
    const env = await raceWithAbort(
      getOrStartSharedWake(transport, {
        current: options.current,
        hasCurrent: options.hasCurrent,
        workspaceId: options.workspaceId,
      }),
      options.signal,
    );
    await options.onUpdated?.();
    return env;
  } finally {
    activeWakeCount = Math.max(0, activeWakeCount - 1);
    notifyWakeListeners();
  }
}

/** 仅在遇到休眠/唤醒瞬态错误时做短退避重试，适用于只读查询与幂等前置控制。 */
export async function retryOnSleepingCloudSandboxError<T>(
  run: () => Promise<T>,
  signal?: AbortSignal,
): Promise<T> {
  let lastErr: unknown;
  for (let attempt = 0; attempt <= POST_WAKE_RETRY_DELAYS_MS.length; attempt += 1) {
    try {
      return await run();
    } catch (err) {
      lastErr = err;
      if (signal?.aborted || !isSleepingCloudSandboxError(err) || attempt === POST_WAKE_RETRY_DELAYS_MS.length) {
        throw err;
      }
      await waitMs(POST_WAKE_RETRY_DELAYS_MS[attempt], signal);
    }
  }
  throw lastErr;
}

/**
 * 在云端环境执行显式写操作时，若遇到沙箱休眠/唤醒中错误则自动拉起并等待就绪后重试；
 * 仅作用于用户显式写请求，绝不用于只读查询或被动挂载。
 */
export async function withCloudSandboxAutoWakeCore<T>(
  run: () => Promise<T>,
  transport: SandboxWakeTransport,
  options: { environment?: ExecutionEnvironment; workspaceId?: string; signal?: AbortSignal } = {},
): Promise<T> {
  const target = options.environment ?? currentExecutionEnvironment();
  if (target.kind !== "cloud") {
    return run();
  }
  let initialError: unknown;
  try {
    return await run();
  } catch (err) {
    if (options.signal?.aborted || !isSleepingCloudSandboxError(err)) {
      throw err;
    }
    initialError = err;
  }

  try {
    await ensureCloudSandboxReadySharedWithTransport(transport, {
      workspaceId: options.workspaceId,
      signal: options.signal,
    });
  } catch (wakeErr) {
    if (wakeErr instanceof SandboxRecoveryBlockedError) {
      throw initialError;
    }
    throw wakeErr;
  }

  return retryOnSleepingCloudSandboxError(run, options.signal);
}

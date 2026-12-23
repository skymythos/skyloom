import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "../components/console-state-provider";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  createDevelopmentEnvironment, getSandboxRuntimeOptions, listDevelopmentEnvironments,
  recheckDevelopmentEnvironmentServices, startDevelopmentEnvironment,
} from "../lib/http-api";
import { agentEnvironmentState } from "../lib/agent-environment-readiness";
import { createRequestId } from "../lib/request-id";
import { LocalizedError } from "../lib/i18n-errors";
import {
  defaultPersonalEnvironmentConfig, resolvePersonalEnvironmentConfig,
  validatePersonalEnvironmentConfig, type PersonalEnvironmentConfigValue,
} from "../components/personal-environment-config";
import { useI18n } from "../components/use-i18n";
import { adaptivePollInterval } from "../lib/query-feedback";
import type { DevelopmentEnvironment } from "../lib/types";
import { useOnboardingScope } from "./use-onboarding-scope";

type Intent = { actionId: string; config: PersonalEnvironmentConfigValue };
type Draft = { config: PersonalEnvironmentConfigValue; intent?: Intent };
type Guard = () => void;

function storedConfig(value: unknown): PersonalEnvironmentConfigValue | undefined {
  if (!value || typeof value !== "object") return;
  const config = value as Record<string, unknown>;
  if (typeof config.name !== "string" || typeof config.imageTemplateId !== "string" || typeof config.size !== "string") return;
  if (config.idleTimeoutMinutes !== null && (typeof config.idleTimeoutMinutes !== "number" || !Number.isSafeInteger(config.idleTimeoutMinutes))) return;
  const tier = config.tier === "companion" || config.tier === "workstation" ? config.tier : undefined;
  return { name: config.name, imageTemplateId: config.imageTemplateId, size: config.size, tier, idleTimeoutMinutes: config.idleTimeoutMinutes };
}

function loadDraft(key: string, fallback: PersonalEnvironmentConfigValue): Draft {
  try {
    const value: unknown = JSON.parse(sessionStorage.getItem(key) ?? "null");
    if (!value || typeof value !== "object") return { config: fallback };
    const saved = value as Record<string, unknown>;
    const config = storedConfig(saved.config);
    if (!config) return { config: fallback };
    const rawIntent = saved.intent;
    const intent = rawIntent && typeof rawIntent === "object" ? rawIntent as Record<string, unknown> : undefined;
    const frozen = storedConfig(intent?.config);
    if (frozen && typeof intent?.actionId === "string" && /^onboarding-[0-9a-f-]{36}$/i.test(intent.actionId)) {
      return { config: frozen, intent: { actionId: intent.actionId, config: frozen } };
    }
    return { config };
  } catch { return { config: fallback }; }
}

async function createOrRecover(intent: Intent, refresh: () => Promise<DevelopmentEnvironment | undefined>, remember: (value: Draft) => void, guard: Guard) {
  try {
    guard();
    const value = await createDevelopmentEnvironment({ ...intent.config, actionId: intent.actionId });
    guard();
    return value;
  } catch (error) {
    guard();
    // 创建响应可能丢失，且登记容量失败时资源也可能已存在。先回读，保留同一创建意图。
    const recovered = await refresh();
    guard();
    if (recovered) return recovered;
    const status = error && typeof error === "object" && "status" in error ? error.status : undefined;
    if ([400, 403, 404, 422].includes(Number(status))) remember({ config: intent.config });
    throw error;
  }
}

function needsRecovery(value: DevelopmentEnvironment) {
  return Boolean(value.deletedAt || ["deleted", "recovery_failed", "legacy_unrecoverable"].includes(value.status));
}

function useInitializationPrepare({ draft, config, refresh, remember, accept }: {
  draft: Draft; config: PersonalEnvironmentConfigValue | null; refresh: (guard: Guard) => Promise<DevelopmentEnvironment | undefined>;
  remember: (value: Draft) => void; accept: (value: DevelopmentEnvironment, guard: Guard) => void;
}) {
  return useMutation({
    mutationFn: async (guard: Guard) => {
      const current = await refresh(guard);
      guard();
      if (current) {
        if (needsRecovery(current)) throw new LocalizedError("onboarding.sandboxRecovery");
        // creating 也可能是容量登记未完成；同一意图继续创建，或 Start 复用原实例补齐登记。
        if (current.status === "creating" && !current.ready && draft.intent) return createOrRecover(draft.intent, () => refresh(guard), remember, guard);
        if (["creating", "stopped", "failed", "succeeded"].includes(current.status) || current.desiredState === "stopped") {
          guard();
          const started = await startDevelopmentEnvironment(current.id);
          guard();
          return started;
        }
        return current;
      }
      if (!config && !draft.intent) throw new LocalizedError("onboarding.sandboxInvalidConfig");
      const intent = draft.intent ?? { actionId: `onboarding-${createRequestId()}`, config: { ...config! } };
      remember({ config: intent.config, intent });
      return createOrRecover(intent, () => refresh(guard), remember, guard);
    },
    onSuccess: accept,
  });
}

export function useOnboardingSandbox(userId: string) {
  const { t } = useI18n();
  const client = useQueryClient();
  const storageKey = `fusion:first-login-sandbox:${userId}`;
  const [draft, setDraft] = useState(() => loadDraft(storageKey, defaultPersonalEnvironmentConfig(t)));
  const submission = useRef(false);
  const probedGeneration = useRef("");
  const bind = useOnboardingScope(userId);
  const environmentKey = ["personal-development-environment", userId] as const;
  const environment = useQuery({ queryKey: environmentKey, queryFn: () => listDevelopmentEnvironments(), retry: false, refetchInterval: adaptivePollInterval({ baseMs: 2_000, maxMs: 20_000 }) });
  const value = environment.data?.[0];
  const state = agentEnvironmentState(value, environment.isPending, environment.isError);
  const catalog = useQuery({ queryKey: ["sandbox-runtime-options"], queryFn: () => getSandboxRuntimeOptions(), enabled: state === "missing", retry: false });
  const resolved = catalog.data ? resolvePersonalEnvironmentConfig(draft.config, catalog.data) : null;
  const config = !catalog.isError && resolved && !validatePersonalEnvironmentConfig(resolved, catalog.data, t) ? resolved : null;
  const remember = useCallback((next: Draft) => {
    setDraft(next);
    try { sessionStorage.setItem(storageKey, JSON.stringify(next)); } catch { /* 内存仍保留本次意图，不记录凭据。 */ }
  }, [storageKey]);
  const refresh = async (guard: Guard) => {
    guard();
    const values = await listDevelopmentEnvironments();
    guard();
    client.setQueryData(environmentKey, values);
    return values[0];
  };
  const prepare = useInitializationPrepare({ draft, config, refresh, remember, accept: (next, guard) => { guard(); client.setQueryData(environmentKey, [next]); void client.invalidateQueries({ queryKey: environmentKey }); } });
  const check = useMutation({
    mutationFn: async (guard: Guard) => {
      const current = await refresh(guard);
      guard();
      if (current?.ready && !needsRecovery(current)) {
        const checked = await recheckDevelopmentEnvironmentServices(current.id);
        guard();
        client.setQueryData(environmentKey, [checked]);
      }
      if (!current) { await catalog.refetch({ throwOnError: true }); guard(); }
    },
  });
  useEffect(() => {
    if (state === "ready" && draft.intent) remember({ config: draft.config });
  }, [draft, remember, state]);
  useEffect(() => () => { probedGeneration.current = ""; }, [userId]);
  useEffect(() => {
    const generation = value ? `${value.id}:${value.generation}` : "";
    if (!environment.isError && value?.ready && !needsRecovery(value) && state !== "ready" && generation !== probedGeneration.current) {
      probedGeneration.current = generation;
      check.mutate(bind());
    }
  }, [bind, check.mutate, environment.isError, state, value?.id, value?.generation, value?.ready, value?.deletedAt, value?.status]);
  const start = () => {
    if (submission.current || prepare.isPending || check.isPending) return;
    submission.current = true;
    void prepare.mutateAsync(bind()).catch(() => {}).finally(() => { submission.current = false; });
  };
  return { environment, value, state, catalog, config, draft, remember, prepare, check, start, recheck: () => check.mutate(bind()), pending: prepare.isPending || check.isPending };
}

import { useQueries, type QueryClient } from "@tanstack/react-query";
import { developmentEnvironmentList } from "../api/generated/runtime-admin/runtime-admin";
import {
  skybotSubscriptionCallback, skybotSubscriptionCancel, skybotSubscriptionLogin, skybotSubscriptionLogout, skybotSubscriptionStatus,
} from "../api/generated/skybot-subscriptions/skybot-subscriptions";
import type { DevelopmentEnvironmentDef, SkybotSubscriptionStatus } from "../api/generated/models";
import { startDevelopmentEnvironment } from "./http-api";
import { LocalizedError } from "./i18n-errors";

export const subscriptionProviders = ["openai", "claude", "qwen", "agy"] as const;
export type SubscriptionProvider = typeof subscriptionProviders[number];
export type CallbackSubscriptionProvider = "openai" | "claude" | "agy";
type State = SkybotSubscriptionStatus["state"];
const states = new Set<State>(["unavailable", "signed_out", "pending", "connected", "failed"]);
const queryKey = (workspaceId: string, userId: string, provider: SubscriptionProvider) => ["skybot-subscription", workspaceId, userId, provider] as const;
const operations = { status: skybotSubscriptionStatus, login: skybotSubscriptionLogin, cancel: skybotSubscriptionCancel, logout: skybotSubscriptionLogout };

function assertSubscriptionStatus(provider: SubscriptionProvider, data?: SkybotSubscriptionStatus) {
  if (!data || data.provider !== provider || !states.has(data.state)) throw new Error("Invalid subscription status");
  return data;
}

export async function requestSubscription(workspaceId: string, provider: SubscriptionProvider, action: keyof typeof operations, signal?: AbortSignal) {
  const { data } = await operations[action](encodeURIComponent(workspaceId), provider, { signal });
  return assertSubscriptionStatus(provider, data);
}

export async function submitSubscriptionCallback(workspaceId: string, provider: CallbackSubscriptionProvider, callbackUrl: string, signal?: AbortSignal) {
  const { data } = await skybotSubscriptionCallback(encodeURIComponent(workspaceId), provider, { callbackUrl }, { signal });
  return assertSubscriptionStatus(provider, data);
}

export function useSkybotSubscriptions(workspaceId: string, userId: string) {
  return useQueries({ queries: subscriptionProviders.map(provider => ({
    queryKey: queryKey(workspaceId, userId, provider),
    enabled: Boolean(workspaceId && userId),
    retry: false,
    refetchOnMount: "always" as const,
    queryFn: async ({ signal }: { signal: AbortSignal }) => (await requestSubscription(workspaceId, provider, "status", signal)).state,
  })) });
}

export async function publishSubscriptionState(client: QueryClient, workspaceId: string, userId: string, value: SkybotSubscriptionStatus, assertCurrent: () => void) {
  const key = queryKey(workspaceId, userId, value.provider);
  await client.cancelQueries({ queryKey: key, exact: true });
  assertCurrent();
  client.setQueryData(key, value.state);
  void client.invalidateQueries({ predicate: item => {
    const [family, workspace, user, provider] = item.queryKey;
    return family === "skybot-subscription" && user === userId && provider === value.provider && workspace !== workspaceId ||
      family === "chat-configuration" && user === userId && item.queryKey.includes("personal_skybot");
  } });
}

const officialPages = {
  openai: { host: "auth.openai.com", paths: ["/api/accounts/authorize"] },
  claude: { host: "claude.com", paths: ["/cai/oauth/authorize"] },
  qwen: { host: "chat.qwen.ai", paths: undefined },
  agy: { host: "accounts.google.com", paths: ["/o/oauth2/v2/auth", "/o/oauth2/auth"] },
} satisfies Record<SubscriptionProvider, { host: string; paths?: readonly string[] }>;

const callbackEndpoints = {
  openai: { hosts: ["127.0.0.1"], paths: ["/auth/callback"] },
  claude: { hosts: ["localhost", "127.0.0.1"], paths: ["/callback"] },
  agy: { hosts: ["localhost", "127.0.0.1"], paths: ["/oauth2callback", "/callback"] },
} satisfies Record<CallbackSubscriptionProvider, { hosts: readonly string[]; paths: readonly string[] }>;

export function subscriptionAuthorizationURL(provider: SubscriptionProvider, value: string): string | undefined {
  if (!value || value.length > 4096 || /[\r\n\t]/.test(value)) return undefined;
  try {
    const url = new URL(value);
    const page = officialPages[provider];
    if (url.protocol !== "https:" || url.hostname !== page.host || url.port || url.username || url.password || url.hash ||
        (page.paths && !page.paths.includes(url.pathname))) return undefined;
    return url.href;
  } catch { return undefined; }
}

export function validSubscriptionCallbackURL(provider: CallbackSubscriptionProvider, value: string): string | undefined {
  const trimmed = value.trim();
  if (!trimmed || trimmed.length > 4096 || /[\r\n\t\0]/.test(trimmed)) return undefined;
  try {
    const url = new URL(trimmed);
    const endpoint = callbackEndpoints[provider];
    const port = Number(url.port);
    if (url.protocol !== "http:" || url.username || url.password || url.hash || !endpoint.hosts.includes(url.hostname) ||
        !endpoint.paths.includes(url.pathname) || !/^\d+$/.test(url.port) || port < 1024 || port > 65535) return undefined;
    const statesParam = url.searchParams.getAll("state");
    if (statesParam.length !== 1 || !statesParam[0]) return undefined;
    if (!url.searchParams.get("code") && !url.searchParams.get("error")) return undefined;
    return trimmed;
  } catch { return undefined; }
}

const startupTimeout = 120_000;
const pollInterval = 1_500;

export function waitForAuthorizationPoll(signal: AbortSignal, interval = pollInterval): Promise<void> {
  return new Promise((resolve, reject) => {
    signal.throwIfAborted();
    const timer = window.setTimeout(() => {
      signal.removeEventListener("abort", interrupt);
      resolve();
    }, interval);
    function interrupt() {
      window.clearTimeout(timer);
      reject(signal.reason);
    }
    signal.addEventListener("abort", interrupt, { once: true });
  });
}

function usableEnvironment(environment?: DevelopmentEnvironmentDef): environment is DevelopmentEnvironmentDef {
  return Boolean(environment && !environment.deletedAt &&
    !["deleted", "failed", "legacy_unrecoverable", "recovery_failed"].includes(environment.status));
}

export async function readyAuthorizationEnvironment(userId: string, signal: AbortSignal) {
  const owned = async (id?: string) => {
    const { data: environments } = await developmentEnvironmentList(undefined, { signal });
    signal.throwIfAborted();
    return environments.find(environment => environment.ownerId === userId && (!id || environment.id === id));
  };
  let environment = await owned();
  if (!environment) throw new LocalizedError("connectors.skybot.authorizationSandboxMissing");
  const id = environment.id;
  const deadline = Date.now() + startupTimeout;
  let starting = false;
  while (usableEnvironment(environment) && Date.now() < deadline) {
    if (environment.status === "running" && environment.desiredState !== "stopped" &&
        environment.ready && Number.isSafeInteger(environment.generation) && environment.generation > 0) return environment;
    if (!starting && environment.status === "stopped" && environment.desiredState === "stopped") {
      starting = true;
      await startDevelopmentEnvironment(id);
      signal.throwIfAborted();
    }
    await waitForAuthorizationPoll(signal);
    environment = await owned(id);
  }
  throw new LocalizedError("connectors.skybot.authorizationSandboxUnavailable");
}

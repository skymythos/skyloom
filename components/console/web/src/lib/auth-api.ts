import { useQuery, type DefaultError, type UseQueryOptions } from "@tanstack/react-query";
import type { ApiEnvelope } from "../api/errors";
import { isAPIEnvelope } from "../api/envelope";
import { HTTPClientError, withTraceId } from "./http-error";
import type { AuthIdentity, EnterpriseProviderStatus, Organization } from "./types";

export const AUTH_ME_QUERY_KEY = ["auth", "me"] as const;

export type UseCurrentIdentityOptions<TData = AuthIdentity> = Omit<
  UseQueryOptions<AuthIdentity, DefaultError, TData, typeof AUTH_ME_QUERY_KEY>,
  "queryKey" | "queryFn"
>;

export type LoginChallenge = {
  id: string;
  authorizationUrl?: string;
  state?: "pending" | "authorized" | "canceled" | "completed" | "expired";
  expiresAt: string;
};

export interface OnboardingState {
  version: 1;
  revision: number;
  setupCompleted: boolean;
  tourCompleted: boolean;
  tourDismissed: boolean;
}

export const onboardingKey = (userId: string) => ["account", "onboarding", userId] as const;

async function authEnvelopeGet<T>(url: string, bootPrefetchKey?: string): Promise<T> {
  let prefetched: Promise<Response> | undefined;
  if (bootPrefetchKey) {
    const store = (globalThis as { __FUSION_BOOT_FETCH__?: Record<string, Promise<Response>> }).__FUSION_BOOT_FETCH__;
    prefetched = store?.[bootPrefetchKey];
    if (prefetched && store) delete store[bootPrefetchKey];
  }
  const response = await (prefetched ?? fetch(url, {
    method: "GET",
    headers: { Accept: "application/json" },
  }));
  let envelope: ApiEnvelope<T> | undefined;
  try {
    const payload: unknown = await response.json();
    if (!isAPIEnvelope(payload)) throw new TypeError("API envelope is invalid");
    envelope = payload as ApiEnvelope<T>;
  } catch (cause) {
    if (cause instanceof Error && ["AbortError", "TimeoutError"].includes(cause.name)) throw cause;
    throw withTraceId(
      new HTTPClientError(
        response.status,
        response.ok ? "response.invalid" : `http.${response.status}`,
        `HTTP request failed with status ${response.status}`,
        undefined,
        { cause },
      ),
      response,
    );
  }
  if (!response.ok || envelope.code !== "ok") {
    throw withTraceId(
      new HTTPClientError(
        response.status,
        envelope.code || `http.${response.status}`,
        envelope.info || `HTTP request failed with status ${response.status}`,
        envelope.data,
      ),
      response,
    );
  }
  return envelope.data;
}

export function getCurrentIdentity(): Promise<AuthIdentity> {
  return authEnvelopeGet<AuthIdentity>("/api/v1/auth/me", "auth.me");
}

/** 统一读取当前登录身份，全仓共享 ["auth", "me"] 缓存键与 60s 保鲜期。 */
export function useCurrentIdentity<TData = AuthIdentity>(
  options?: UseCurrentIdentityOptions<TData>,
) {
  return useQuery({
    queryKey: AUTH_ME_QUERY_KEY,
    queryFn: getCurrentIdentity,
    staleTime: 60_000,
    retry: false,
    ...options,
  });
}

export function getOnboardingState(): Promise<OnboardingState> {
  return authEnvelopeGet<OnboardingState>("/api/v1/account/onboarding-get");
}

export async function listLoginOrganizations(): Promise<Organization[]> {
  const response = await fetch("/auth/enterprise/organizations", { credentials: "same-origin" });
  if (!response.ok) {
    throw new HTTPClientError(response.status, `http.${response.status}`, `Organization status failed with HTTP ${response.status}`);
  }
  const value = await response.json() as { organizations?: Organization[] };
  return value.organizations ?? [];
}

export async function listEnterpriseProviders(organizationId = ""): Promise<EnterpriseProviderStatus[]> {
  const response = await fetch(
    `/auth/enterprise/providers${organizationId ? `?organizationId=${encodeURIComponent(organizationId)}` : ""}`,
    { credentials: "same-origin" },
  );
  if (!response.ok) {
    throw new HTTPClientError(response.status, `http.${response.status}`, `Provider status failed with HTTP ${response.status}`);
  }
  const value = await response.json() as { providers?: EnterpriseProviderStatus[] };
  return value.providers ?? [];
}

async function larkJSON<T>(url: string, method: string, body?: unknown): Promise<T> {
  const response = await fetch(url, {
    method,
    credentials: "same-origin",
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!response.ok) {
    throw new HTTPClientError(response.status, `http.${response.status}`, `Lark integration failed with HTTP ${response.status}`);
  }
  return response.json() as Promise<T>;
}

export function createLarkLoginChallenge(input: {
  browserNonce: string;
  organizationId: string;
  provider: string;
  returnTo: string;
}): Promise<LoginChallenge> {
  return larkJSON("/auth/enterprise/login-challenges", "POST", input);
}

export function getLarkLoginChallenge(id: string, browserNonce: string): Promise<LoginChallenge> {
  return larkJSON(`/auth/enterprise/login-challenges/${encodeURIComponent(id)}/status`, "POST", { browserNonce });
}

export function completeLarkLoginChallenge(id: string, browserNonce: string): Promise<{ returnTo: string }> {
  return larkJSON(`/auth/enterprise/login-challenges/${encodeURIComponent(id)}/complete`, "POST", { browserNonce });
}

export function cancelLarkLoginChallenge(id: string, browserNonce: string): Promise<LoginChallenge> {
  return larkJSON(`/auth/enterprise/login-challenges/${encodeURIComponent(id)}/cancel`, "POST", { browserNonce });
}

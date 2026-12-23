import { notifySessionUnauthorized } from "./session-expiration";

interface IdentityLinkProvider {
  id: string;
  name: string;
}

interface LinkedIdentityInfo {
  provider: string;
  providerName: string;
  createdAt: string;
}

export interface AccountIdentityLinkStatus {
  hasPassword: boolean;
  canUnbind: boolean;
  activeProvider: IdentityLinkProvider | null;
  linked: LinkedIdentityInfo | null;
}

export class AccountIdentityLinkError extends Error {
  constructor(public code: string, public readonly status?: number) {
    super(code);
  }
}

export const accountIdentityLinkNavigation = {
  assign(url: string) {
    window.location.assign(url);
  },
};

export async function getAccountIdentityLink(): Promise<AccountIdentityLinkStatus> {
  const response = await fetch("/auth/identity-link", {
    method: "GET",
    credentials: "same-origin",
    cache: "no-store",
  });
  if (!response.ok) {
    if (response.status === 401) notifySessionUnauthorized("/auth/identity-link");
    const value = await response.json().catch(() => ({})) as { code?: string };
    throw new AccountIdentityLinkError(value.code ?? "unavailable", response.status);
  }
  return await response.json() as AccountIdentityLinkStatus;
}

export async function beginAccountIdentityLink(provider: string): Promise<{ url: string }> {
  const response = await fetch("/auth/identity-link/begin", {
    method: "POST",
    credentials: "same-origin",
    cache: "no-store",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ provider }),
  });
  if (!response.ok) {
    if (response.status === 401) notifySessionUnauthorized("/auth/identity-link/begin");
    const value = await response.json().catch(() => ({})) as { code?: string };
    throw new AccountIdentityLinkError(value.code ?? "unavailable", response.status);
  }
  return await response.json() as { url: string };
}

export async function unbindAccountIdentityLink(): Promise<void> {
  const response = await fetch("/auth/identity-link/unbind", {
    method: "POST",
    credentials: "same-origin",
    cache: "no-store",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({}),
  });
  if (!response.ok) {
    if (response.status === 401) notifySessionUnauthorized("/auth/identity-link/unbind");
    const value = await response.json().catch(() => ({})) as { code?: string };
    throw new AccountIdentityLinkError(value.code ?? "unavailable", response.status);
  }
}

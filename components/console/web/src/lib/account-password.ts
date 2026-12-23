import { notifySessionUnauthorized } from "./session-expiration";

export class AccountPasswordError extends Error {
  constructor(public code: string, public readonly status?: number) { super(code); }
}
async function request(input?: { currentPassword: string; newPassword: string }) {
  const response = await fetch("/auth/password", {
    method: input ? "POST" : "GET", credentials: "same-origin", cache: "no-store",
    headers: input ? { "Content-Type": "application/json" } : {},
    body: input ? JSON.stringify(input) : undefined,
  });
  if (!response.ok) {
    if (response.status === 401) notifySessionUnauthorized("/auth/password");
    const value = await response.json().catch(() => ({})) as { code?: string };
    throw new AccountPasswordError(value.code ?? "unavailable", response.status);
  }
  return response.status === 204 ? { hasPassword: true } : await response.json() as { hasPassword: boolean };
}
export const getAccountPassword = () => request();
export const setAccountPassword = (input: { currentPassword: string; newPassword: string }) => request(input);

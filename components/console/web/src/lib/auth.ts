import { HTTPClientError } from "./http-api";
export async function logoutCurrentSession(): Promise<void> {
  const response = await fetch("/auth/logout", {
    method: "POST",
    credentials: "same-origin",
  });
  if (!response.ok) {
    throw new HTTPClientError(response.status, "auth.logout_failed", `Logout failed with HTTP ${response.status}`);
  }
}

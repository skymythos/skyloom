import type { AgentIDERequest } from "./http-api";

export interface IDESession { url: string; expiresAt: number }

/** 只将一次性凭据发送给签发的网关；Cookie 始终保持 HttpOnly 和 Attempt 路径约束。 */
export async function connectIDESession(launchPath: string, scope: AgentIDERequest, signal?: AbortSignal): Promise<IDESession> {
  const launch = new URL(launchPath, window.location.href);
  const fragment = new URLSearchParams(launch.hash.slice(1));
  const target = `g/${scope.runtimeGeneration}/worknodes/${scope.workNodeId}/attempts/${scope.attempt}/`;
  const path = `/sandboxes/${encodeURIComponent(scope.workspaceId)}/${encodeURIComponent(scope.taskId)}/agent/${target}`;
  if (!/^https?:$/.test(launch.protocol) || launch.username || launch.password || launch.pathname !== "/_auth" || !fragment.get("token") || fragment.get("app") !== "agent" || fragment.get("target") !== target) {
    throw new Error("Invalid IDE launch scope");
  }
  const options: RequestInit = { method: "POST", credentials: "include", signal, headers: { "Content-Type": "application/json" }, body: JSON.stringify({ token: fragment.get("token"), app: "agent", target }) };
  // 先续用当前会话。休眠导致 Cookie 过期时，同一未消费的凭据可以重新交换。
  let response = await fetch(new URL(`${path}__fusion/session`, launch.origin), options);
  if (response.status === 401) response = await fetch(new URL("/_session", launch.origin), options);
  if (!response.ok) throw new Error("IDE session unavailable");
  const data: { path?: string; expiresAt?: string } = await response.json();
  const expiresAt = Date.parse(data.expiresAt ?? "");
  if (data.path !== path || !Number.isFinite(expiresAt) || expiresAt <= Date.now()) throw new Error("Invalid IDE session deadline");
  return { url: new URL(path, launch.origin).href, expiresAt };
}

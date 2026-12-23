export type ExecutionEnvironment = { kind: "cloud" } | { kind: "machine"; machineId: string };

export function parseExecutionEnvironment(value: string | null): ExecutionEnvironment {
  if (!value?.startsWith("machine:")) return { kind: "cloud" };
  const machineId = value.slice("machine:".length).trim();
  return machineId ? { kind: "machine", machineId } : { kind: "cloud" };
}

export function executionEnvironmentKey(environment: ExecutionEnvironment): string {
  return environment.kind === "machine" ? `machine:${environment.machineId}` : "cloud";
}

// 项目、会话和文件调用沿用当前 Workspace 路由；每次请求读取定位信息，
// 避免引入可被另一会话修改的全局环境状态。
export function currentExecutionEnvironment(): ExecutionEnvironment {
  if (typeof window === "undefined") return { kind: "cloud" };
  return parseExecutionEnvironment(new URLSearchParams(window.location.search).get("environment"));
}

export function chatQueryKey(workspaceId: string, conversationId: string, scope: string) {
  return scope === "cloud" ? ["chat", workspaceId, conversationId] : ["chat", workspaceId, conversationId, scope];
}

import type { DevelopmentEnvironment } from "./types";

export type AgentEnvironmentState = "loading" | "unknown" | "missing" | "starting" | "stopped" | "failed" | "recovering" | "service-unavailable" | "checking" | "ready";
export const agentEnvironmentHealthMaxAgeMs = 45_000;

/** Bot 依赖会话服务；终端及全局 Developer CLI 预配置不阻断 ACP 对话。
 * 模型和运行时目录由聊天页另行校验，真实二进制由每轮会话启动检查。
 * 读取失败优先于缓存，例如旧 ready 数据 + failed=true → unknown。
 */
export function agentEnvironmentState(environment: DevelopmentEnvironment | undefined, pending: boolean, failed: boolean, now = Date.now()): AgentEnvironmentState {
  if (failed) return "unknown";
  if (pending && !environment) return "loading";
  if (!environment) return "missing";
  if (environment.deletedAt || ["deleted", "recovery_failed", "legacy_unrecoverable"].includes(environment.status)) return "recovering";
  if (environment.desiredState === "stopped" || environment.status === "stopped") return "stopped";
  if (["failed", "succeeded"].includes(environment.status)) return "failed";
  if (["pending", "creating", "starting", "upgrading", "stopping"].includes(environment.status)) return "starting";
  if (!environment.ready || environment.generation < 1) return "unknown";
  const health = environment.managedServices?.find(service => service.id === "workspace-api")?.health;
  const checkedAt = Date.parse(health?.checkedAt ?? "");
  if (!health || !Number.isFinite(checkedAt) || now - checkedAt > agentEnvironmentHealthMaxAgeMs) return "checking";
  if (health.state === "unhealthy") return "service-unavailable";
  if (health.state !== "healthy") return "checking";
  return "ready";
}

/** 个人沙箱未就绪前是否仍允许直接进入 SkyBot 对话与消息投递队列。
 * 已有历史健康时间戳过期而进入重新检查时返回 false，以保留失活保护状态。
 */
export function isSeamlessChatEnvironmentState(state: AgentEnvironmentState, environment?: DevelopmentEnvironment): boolean {
  if (state === "ready" || state === "missing" || state === "stopped" || state === "starting") {
    return true;
  }
  if (state === "checking") {
    const health = environment?.managedServices?.find(service => service.id === "workspace-api")?.health;
    return !health?.checkedAt;
  }
  return false;
}

import { describe, expect, it } from "vitest";
import { agentEnvironmentState, isSeamlessChatEnvironmentState } from "./agent-environment-readiness";
import type { DevelopmentEnvironment } from "./types";
const now = Date.parse("2026-09-24T10:00:00Z");
const ready = { ready: true, generation: 1, status: "running", desiredState: "running", managedServices: [{ id: "workspace-api", health: { state: "healthy", checkedAt: new Date(now).toISOString() } }], agentCliProvisioning: "legacy" } as DevelopmentEnvironment;
describe("Fusion Bot 环境准入", () => {
  it("列表读取失败不能被旧健康缓存或空列表覆盖", () => {
    expect(agentEnvironmentState(ready, false, true, now)).toBe("unknown");
    expect(agentEnvironmentState(undefined, false, true, now)).toBe("unknown");
    expect(agentEnvironmentState(undefined, true, false, now)).toBe("loading");
    expect(agentEnvironmentState(undefined, false, false, now)).toBe("missing");
  });
  it("恢复与停止优先，不用ready标记绕过生命周期", () => {
    expect(agentEnvironmentState({ ...ready, deletedAt: new Date(now).toISOString() }, false, false, now)).toBe("recovering");
    expect(agentEnvironmentState({ ...ready, status: "upgrading" }, false, false, now)).toBe("starting");
    expect(agentEnvironmentState({ ...ready, desiredState: "stopped" }, false, false, now)).toBe("stopped");
    expect(agentEnvironmentState({ ...ready, ready: false, status: "failed" }, false, false, now)).toBe("failed");
  });
  it("会话服务独立于SSH和终端，过期健康信息不放行", () => {
    expect(agentEnvironmentState(ready, false, false, now)).toBe("ready");
    expect(agentEnvironmentState(ready, false, false, now - 5_000)).toBe("ready");
    expect(agentEnvironmentState({ ...ready, agentCliProvisioning: "configured", agentClis: [{ cliId: "codex", state: "unavailable" }] }, false, false, now)).toBe("ready");
    expect(agentEnvironmentState(ready, false, false, now + 46_000)).toBe("checking");
    expect(agentEnvironmentState({ ...ready, managedServices: [] }, false, false, now)).toBe("checking");
  });
  it("冷态及初次检查允许无感进入对话与队列，过期重检与异常状态保持阻断", () => {
    expect(isSeamlessChatEnvironmentState("ready")).toBe(true);
    expect(isSeamlessChatEnvironmentState("loading")).toBe(false);
    expect(isSeamlessChatEnvironmentState("missing")).toBe(true);
    expect(isSeamlessChatEnvironmentState("stopped")).toBe(true);
    expect(isSeamlessChatEnvironmentState("starting")).toBe(true);
    expect(isSeamlessChatEnvironmentState("checking", { ...ready, managedServices: [] })).toBe(true);
    expect(isSeamlessChatEnvironmentState("checking", ready)).toBe(false);
    expect(isSeamlessChatEnvironmentState("unknown")).toBe(false);
    expect(isSeamlessChatEnvironmentState("failed")).toBe(false);
    expect(isSeamlessChatEnvironmentState("recovering")).toBe(false);
    expect(isSeamlessChatEnvironmentState("service-unavailable")).toBe(false);
  });
});

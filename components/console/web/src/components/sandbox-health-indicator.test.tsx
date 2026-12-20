// @vitest-environment jsdom

import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { DevelopmentEnvironment } from "../lib/types";
import { resolveSandboxHealth, SandboxHealthIndicator } from "./sandbox-health-indicator";

const now = Date.parse("2026-09-07T09:00:00Z");
const fresh = new Date(now - 10_000).toISOString();
const stale = new Date(now - 46_000).toISOString();
const renderFresh = new Date(Date.now() - 10_000).toISOString();

function environment(overrides: Partial<DevelopmentEnvironment> = {}): DevelopmentEnvironment {
  return {
    id: "env-1", ownerId: "user-1", name: "sandbox", size: "standard", imageTemplateId: "ubuntu", operatingSystem: "linux", cpuMillis: 1000, memoryMiB: 2048, storageGiB: 20, pvcName: "pvc-1", storageClassName: "local-path", status: "running", desiredState: "running", ready: true,
    managedServices: ["workspace-api", "terminal"].map((id) => ({ id: id as "workspace-api" | "terminal", displayName: id, port: 1, protocol: id === "terminal" ? "websocket" : "http", exposure: "internal", userVisible: true, health: { state: "healthy", checkedAt: fresh } })),
    createdAt: fresh, updatedAt: fresh, generation: 1, idleTimeoutMinutes: 60, lastActivityAt: fresh, backupStatus: "ready", legacyMigrationStatus: "not_applicable",
    ...overrides,
  };
}

describe("SandboxHealthIndicator", () => {
  it("applies query failure before a cached healthy environment", () => {
    expect(resolveSandboxHealth(environment(), false, true, now)).toBe("unknown");
    render(<SandboxHealthIndicator environment={environment()} pending={false} failed en={false} />);
    expect(screen.getByRole("img", { name: "云电脑状态未知" }).getAttribute("title")).toBe("云电脑状态未知");
  });

  it("uses lifecycle states before service health", () => {
    expect(resolveSandboxHealth(undefined, true, false, now)).toBe("checking");
    expect(resolveSandboxHealth(undefined, false, false, now)).toBe("uncreated");
    expect(resolveSandboxHealth(environment({ status: "deleted" }), false, false, now)).toBe("recovering");
    expect(resolveSandboxHealth(environment({ status: "recovery_failed" }), false, false, now)).toBe("abnormal");
    expect(resolveSandboxHealth(environment({ desiredState: "stopped" }), false, false, now)).toBe("stopped");
    expect(resolveSandboxHealth(environment({ ready: false, status: "starting" }), false, false, now)).toBe("checking");
  });

  it("only reports healthy with both required fresh healthy services", () => {
    expect(resolveSandboxHealth(environment(), false, false, now)).toBe("healthy");
    for (const checkedAt of [undefined, "invalid", stale]) {
      expect(resolveSandboxHealth(environment({ managedServices: environment().managedServices.map((service) => ({ ...service, health: { state: "healthy", checkedAt } })) }), false, false, now)).toBe("unknown");
    }
    expect(resolveSandboxHealth(environment({ managedServices: environment().managedServices.slice(0, 2) }), false, false, now)).toBe("healthy");
  });

  it("keeps fresh unhealthy services abnormal and checks in-progress probes", () => {
    expect(resolveSandboxHealth(environment({ managedServices: environment().managedServices.map((service) => service.id === "terminal" ? { ...service, health: { state: "unhealthy", checkedAt: fresh } } : service) }), false, false, now)).toBe("abnormal");
    expect(resolveSandboxHealth(environment({ managedServices: environment().managedServices.map((service) => service.id === "terminal" ? { ...service, health: { state: "checking", checkedAt: fresh } } : service) }), false, false, now)).toBe("checking");
    expect(resolveSandboxHealth(environment({ managedServices: environment().managedServices.map((service) => service.id === "terminal" ? { ...service, health: { state: "unhealthy", checkedAt: stale } } : service) }), false, false, now)).toBe("unknown");
  });

  it("renders localized compact status with the complete accessible label", () => {
    render(<SandboxHealthIndicator environment={environment({ managedServices: environment().managedServices.map((service) => ({ ...service, health: { state: "healthy", checkedAt: renderFresh } })) })} pending={false} failed={false} en />);
    expect(screen.getByRole("img", { name: "Sandbox is healthy" }).textContent).toContain("Healthy");
  });
});

import { describe, expect, it } from "vitest";
import type { RunDetail } from "./contract";
import { deliveryFailureCopy, resolveImDeliveryView, truncateDeliveryError } from "./run-im-delivery";

const base = (patch: Partial<RunDetail>): RunDetail => ({
  id: "r1",
  flowId: "f1",
  flowName: "f",
  revision: 1,
  environmentId: "e",
  source: "",
  trial: false,
  status: "succeeded",
  conclusion: "",
  deliverTo: "oc_1",
  inputs: {},
  effects: [],
  artifacts: [],
  events: [],
  createdAt: "",
  steps: [],
  usage: null,
  activeMillis: 0,
  budgetUsd: 0,
  delivery: null,
  triggerSource: { kind: "manual" },
  ...patch,
  flowSteps: patch.flowSteps ?? [],
  environments: patch.environments ?? [],
  models: patch.models ?? [],
});

describe("resolveImDeliveryView", () => {

  it("shows an explicitly silent completion as skipped", () => {
    expect(resolveImDeliveryView(base({ delivery: { status: "skipped", attempts: 0, updatedAt: "t" } }))).toEqual({
      status: "skipped", attempts: 0, lastError: undefined,
    });
  });
  it("returns null without a frozen deliver target", () => {
    expect(resolveImDeliveryView(base({ deliverTo: null }))).toBeNull();
  });

  it("marks trial runs as skipped", () => {
    expect(resolveImDeliveryView(base({ trial: true }))).toEqual({ status: "skipped" });
  });

  it("shows pending while the run is still active", () => {
    expect(resolveImDeliveryView(base({ status: "running" }))).toEqual({ status: "pending", attempts: 0 });
  });

  it("maps backend delivery statuses", () => {
    expect(resolveImDeliveryView(base({ delivery: { status: "sent", attempts: 1, updatedAt: "t" } }))).toEqual({
      status: "sent",
      attempts: 1,
      lastError: undefined,
    });
    expect(resolveImDeliveryView(base({
      status: "failed",
      delivery: { status: "pending", attempts: 2, lastError: "delivery failed: timeout", updatedAt: "t" },
    }))).toEqual({ status: "pending", attempts: 2, lastError: "delivery failed: timeout" });
    expect(resolveImDeliveryView(base({
      delivery: { status: "failed", attempts: 8, lastError: "delivery failed: forbidden", updatedAt: "t" },
    }))).toEqual({ status: "failed", attempts: 8, lastError: "delivery failed: forbidden" });
  });
});

describe("deliveryFailureCopy", () => {
  it("maps known binding errors and falls back to generic headline with technical detail", () => {
    expect(deliveryFailureCopy("deliverTo is not an enabled group binding of the workspace")).toEqual({
      headlineKey: "agents.runs.delivery.errorTargetUnavailable",
      technical: "deliverTo is not an enabled group binding of the workspace",
    });
    expect(deliveryFailureCopy("deliverTo is not a known user in the workspace").headlineKey).toBe("agents.runs.delivery.errorUserUnavailable");
    expect(deliveryFailureCopy("delivery failed: feishu 230013: 收件人不在机器人可用范围内").headlineKey).toBe("agents.runs.delivery.errorRecipientScope");
    expect(deliveryFailureCopy("feishu 230053: 收件人已屏蔽机器人").headlineKey).toBe("agents.runs.delivery.errorRecipientBlocked");
    expect(deliveryFailureCopy("feishu 230038: 收件人与机器人不在同一企业").headlineKey).toBe("agents.runs.delivery.errorCrossTenant");
    expect(deliveryFailureCopy("delivery failed: forbidden")).toEqual({
      headlineKey: "agents.runs.delivery.errorGeneric",
      technical: "delivery failed: forbidden",
    });
    expect(deliveryFailureCopy(undefined)).toEqual({ headlineKey: "agents.runs.delivery.errorGeneric" });
  });

  it("truncates long technical errors for preview", () => {
    const long = "x".repeat(120);
    const cut = truncateDeliveryError(long, 40);
    expect(cut.display).toHaveLength(40);
    expect(cut.title).toBe(long);
  });
});

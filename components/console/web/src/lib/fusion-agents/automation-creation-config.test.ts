import { describe, expect, it } from "vitest";
import { parseAutomationConfiguration, validateAutomationConfiguration, type AutomationConfigurationInventory } from "./automation-creation-config";
import { newSchedule } from "./schedule";

const inventory: AutomationConfigurationInventory = {
  environments: [{ id: "dev", name: "开发", scope: "workspace", workspaceId: "ws", description: "", revision: 1, values: [], assetValues: [], usedBy: [] }],
  deliveryTargets: [{ kind: "platformDirect", label: "平台 IM 私聊", value: "platform:bot:me" }],
  eventConnectors: [{ id: "github-com", name: "GitHub", provider: "github", ready: true }],
};

describe("Automation创建中的可选运行配置", () => {
  it("每天9点与平台私信采用真实目录、页面时区，并生成对应Cron", () => {
    const plan = parseAutomationConfiguration({ environmentId: "dev", deliverTo: "platform:bot:me", trigger: newSchedule("Asia/Shanghai") });
    validateAutomationConfiguration(plan, inventory);
    expect(plan.trigger).toMatchObject({ kind: "schedule", cron: "0 9 * * *", timezone: "Asia/Shanghai" });
    expect(plan.deliverTo).toBe("platform:bot:me");
    expect(parseAutomationConfiguration({})).toEqual({});
    expect(parseAutomationConfiguration({ deliverTo: null })).toEqual({ deliverTo: null });
  });
  it.each([
    { environmentId: "other-workspace" }, { deliverTo: "user:invented" },
    { trigger: { kind: "event" as const, connectorId: "github-com", eventTypes: ["invented"] } },
  ])("不接受目录以外的配置：%j", plan => {
    expect(() => validateAutomationConfiguration(plan, inventory)).toThrow();
  });
  it.each([
    { trigger: { kind: "webhook", secret: "generated" } },
    { trigger: { kind: "unsupported", raw: {} } },
    { trigger: { ...newSchedule("Asia/Shanghai"), timezone: "not-a-timezone" } },
    { trigger: { ...newSchedule("Asia/Shanghai"), time: "25:99" } },
    { trigger: { ...newSchedule("Asia/Shanghai"), frequency: ["daily"] } },
    { trigger: { ...newSchedule("Asia/Shanghai"), frequency: "custom", cron: "invalid" } },
    { trigger: { kind: "event", connectorId: "github-com", eventTypes: ["a", "a"] } },
  ])("拒绝未知触发合同与畸形定时：%j", input => {
    expect(() => parseAutomationConfiguration(input)).toThrow();
  });
  it("事件来源需已就绪，事件类型与映射字段必须属于真实目录", () => {
    const plan = parseAutomationConfiguration({ trigger: { kind: "event", connectorId: "github-com", eventTypes: ["github.issues.opened"], subject: "org/repo", mapping: { text: "title" } } });
    const eventCatalog = { providers: [{ provider: "github", events: [{ type: "github.issues.opened", description: "Issue opened", fields: [{ name: "title", type: "string", description: "标题" }] }] }] };
    expect(() => validateAutomationConfiguration(plan, { ...inventory, eventCatalog })).not.toThrow();
    expect(() => validateAutomationConfiguration(plan, { ...inventory, eventConnectors: [{ ...inventory.eventConnectors[0], ready: false }], eventCatalog })).toThrow();
    expect(() => validateAutomationConfiguration(plan, { ...inventory, eventCatalog: { providers: [{ provider: "github", events: [{ type: "github.issues.opened", description: "Issue opened", fields: [] }] }] } })).toThrow();
  });
});

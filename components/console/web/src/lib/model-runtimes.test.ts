import { expect, it } from "vitest";
import type { DeveloperAgentCLIProfile, GatewayModel } from "./types";
import { compatibleModelRuntimes, modelSupportedProtocols } from "./model-runtimes";

const profiles: DeveloperAgentCLIProfile[] = [
  { cliId: "codex", requiresTokenCapacities: false, displayName: "Codex", supportedProtocols: ["openai-responses"], enabled: false, revision: 0, status: "disabled" },
  { cliId: "claude", requiresTokenCapacities: false, displayName: "Claude Code", supportedProtocols: ["anthropic-messages"], enabled: true, revision: 1, status: "available" },
  { cliId: "pi", requiresTokenCapacities: true, displayName: "Pi", supportedProtocols: ["openai-chat-completions", "openai-responses", "anthropic-messages"], enabled: false, revision: 0, status: "disabled" },
];
const model: GatewayModel = { logicalName: "coding", providerId: "openai", modelId: "coding", protocol: "anthropic-messages", supportedProtocols: ["openai-responses", "anthropic-messages"], pricing: {} };

it("只读取支持集合，缺失或空集合不会回退到单协议", () => {
  expect(modelSupportedProtocols({ protocol: "anthropic-messages", supportedProtocols: ["openai-responses"] })).toEqual(["openai-responses"]);
  expect(modelSupportedProtocols({ protocol: "anthropic-messages", supportedProtocols: [] })).toEqual([]);
  expect(modelSupportedProtocols({ protocol: "anthropic-messages" })).toEqual([]);
  expect(modelSupportedProtocols({})).toEqual([]);
});
it("按声明的协议与容量筛选 runtime", () => {
  expect(compatibleModelRuntimes(model, profiles).map(profile => profile.cliId)).toEqual(["codex", "claude"]);
  expect(compatibleModelRuntimes({ ...model, contextWindowTokens: 128000, maxOutputTokens: 16000 }, profiles)).toHaveLength(3);
  expect(compatibleModelRuntimes({ ...model, protocol: "openai-responses" }, profiles).map(profile => profile.cliId)).toEqual(["codex", "claude"]);
});
it("容量要求从 runtime 目录读取，不把新增执行器当成无容量限制", () => {
 const runtimes = [{ cliId: "new-runtime", supportedProtocols: ["openai-responses" as const], requiresTokenCapacities: true }];
 expect(compatibleModelRuntimes(model, runtimes)).toEqual([]);
 expect(compatibleModelRuntimes({ ...model, contextWindowTokens: 100000, maxOutputTokens: 10000 }, runtimes)).toEqual(runtimes);
});

it("不根据 runtime 名称猜测容量要求", () => {
 const runtime = { ...profiles[2], requiresTokenCapacities: false };
 expect(compatibleModelRuntimes(model, [runtime])).toEqual([runtime]);
 expect(compatibleModelRuntimes({ ...model, supportedProtocols: undefined }, profiles)).toEqual([]);
});
